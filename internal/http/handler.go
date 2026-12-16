package httpapi

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
	"github.com/azurlanebob/go-chat/internal/service"
	"github.com/gorilla/websocket"
)

type Handler struct {
	hotPath  *service.HotPathService
	director *director.SceneDirector
	broker   repository.PubSubBroker
	logger   *slog.Logger
	upgrader websocket.Upgrader
}

func NewHandler(
	hotPath *service.HotPathService,
	sceneDirector *director.SceneDirector,
	broker repository.PubSubBroker,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		hotPath:  hotPath,
		director: sceneDirector,
		broker:   broker,
		logger:   logger,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  4096,
			WriteBufferSize: 4096,
			CheckOrigin: func(r *http.Request) bool {
				return true
			},
		},
	}
}

func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.handleHealthz)
	mux.HandleFunc("GET /v1/rooms/{roomId}/messages", h.handleListMessages)
	mux.HandleFunc("GET /ws/{roomId}", h.handleWebSocket)
	return corsMiddleware(mux)
}

func corsMiddleware(next http.Handler) http.Handler {
	allowed := map[string]bool{
		"https://app-uat.azurlane.uk": true,
		"https://app.azurlane.uk":     true,
		"https://azurlane.uk":         true,
		"http://localhost:5173":       true,
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if allowed[origin] {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *Handler) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, domain.HealthResponse{
		Status:    "ok",
		Service:   "chat-hotpath",
		Engine:    domain.EngineName,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
}

func (h *Handler) handleListMessages(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("roomId")
	beforeID := r.URL.Query().Get("before_id")

	limit := 50
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed < 1 || parsed > 100 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "The limit field must be an integer between 1 and 100.",
				"errors": map[string][]string{
					"limit": {"The limit field must be an integer between 1 and 100."},
				},
			})
			return
		}
		limit = parsed
	}

	resp, err := h.hotPath.ListMessages(r.Context(), roomID, beforeID, limit)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("http.list_messages_failed", "room_id", roomID, "error", err.Error())
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("roomId")
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		if h.logger != nil {
			h.logger.Warn("ws.upgrade_failed", "room_id", roomID, "error", err.Error())
		}
		return
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	events, cleanup, err := h.broker.Subscribe(ctx, roomID)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("ws.subscribe_failed", "room_id", roomID, "error", err.Error())
		}
		return
	}
	defer cleanup()

	// Send initial room scene snapshot on connect
	rc := h.director.GetOrDefaultRoom(roomID)
	sceneCopy := rc.Scene
	_ = conn.WriteJSON(domain.WSEvent{
		Type:      "scene.snapshot",
		RoomID:    roomID,
		Scene:     &sceneCopy,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})

	// Writer goroutine forwarding Pub/Sub room events to this WebSocket client
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for evt := range events {
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(evt); err != nil {
				cancel()
				return
			}
		}
	}()

	// Reader loop handling inbound user.message and scene.update commands
	for {
		var incoming domain.WSEvent
		if err := conn.ReadJSON(&incoming); err != nil {
			break
		}

		// Dispatch asynchronously so the WebSocket read loop stays non-blocking
		go func(evt domain.WSEvent) {
			switch evt.Type {
			case "user.message":
				if evt.Content == "" {
					return
				}
				if _, err := h.director.HandleUserMessage(ctx, roomID, evt.SenderID, evt.SenderName, evt.Content); err != nil && h.logger != nil {
					h.logger.Error("ws.handle_user_message_failed", "room_id", roomID, "error", err.Error())
				}
			case "scene.update":
				if evt.Scene == nil {
					return
				}
				if _, err := h.director.UpdateScene(ctx, roomID, *evt.Scene); err != nil && h.logger != nil {
					h.logger.Error("ws.update_scene_failed", "room_id", roomID, "error", err.Error())
				}
			}
		}(incoming)
	}

	cancel()
	cleanup()
	<-writerDone
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
