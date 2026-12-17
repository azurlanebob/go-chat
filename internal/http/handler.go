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
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var httpTracer = otel.Tracer("azurlanebob/go-chat/http")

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
	return corsMiddleware(otelHTTPMiddleware(mux))
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func otelHTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Skip hijacked WebSocket upgrade so ResponseWriter keeps http.Hijacker intact
		if r.Header.Get("Upgrade") == "websocket" {
			next.ServeHTTP(w, r)
			return
		}
		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := httpTracer.Start(ctx, r.Method+" "+r.URL.Path, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()

		if sc := span.SpanContext(); sc.HasTraceID() {
			w.Header().Set("X-Trace-Id", sc.TraceID().String())
		}

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))

		span.SetAttributes(
			attribute.String("http.method", r.Method),
			attribute.String("http.target", r.URL.Path),
			attribute.Int("http.status_code", rec.status),
			attribute.String("engine", domain.EngineName),
		)
	})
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
	var llmStatus *domain.LLMStatusSnapshot
	if h.director != nil {
		llmStatus = h.director.LLMStatus()
	}
	writeJSON(w, http.StatusOK, domain.HealthResponse{
		Status:    "ok",
		Service:   "chat-hotpath",
		Engine:    domain.EngineName,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		LLM:       llmStatus,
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

	// Send initial room scene, active NPC roster, chapter footprints & live LLM status snapshot on connect
	rc := h.director.GetOrDefaultRoom(roomID)
	sceneCopy := rc.Scene
	_ = conn.WriteJSON(domain.WSEvent{
		Type:            "scene.snapshot",
		RoomID:          roomID,
		Scene:           &sceneCopy,
		NPCs:            rc.ActiveNPCs(),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		LLM:             h.director.LLMStatus(),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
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
				if _, err := h.director.HandleUserMessageWithCharacter(ctx, roomID, evt.SenderID, evt.SenderName, evt.CharacterID, evt.VisibilityProfile, evt.Content); err != nil && h.logger != nil {
					h.logger.Error("ws.handle_user_message_failed", "room_id", roomID, "error", err.Error())
				}
			case "scene.update":
				if evt.Scene == nil {
					return
				}
				if _, err := h.director.UpdateScene(ctx, roomID, *evt.Scene, evt.CharacterID); err != nil && h.logger != nil {
					h.logger.Error("ws.update_scene_failed", "room_id", roomID, "error", err.Error())
				}
			case "character.sync":
				h.director.SyncCharacterTimeline(ctx, roomID, evt.CharacterID)
			case "time.advance.confirm":
				if evt.TimeConfirmation == nil {
					return
				}
				if _, err := h.director.ConfirmTimeAdvance(ctx, roomID, *evt.TimeConfirmation); err != nil && h.logger != nil {
					h.logger.Error("ws.confirm_time_advance_failed", "room_id", roomID, "error", err.Error())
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
