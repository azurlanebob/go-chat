package httpapi

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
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
	hotPath       *service.HotPathService
	director      *director.SceneDirector
	broker        repository.PubSubBroker
	logger        *slog.Logger
	internalToken string
	authVerifier  *AppSessionVerifier
	upgrader      websocket.Upgrader
}

func (h *Handler) SetInternalToken(token string) {
	h.internalToken = strings.TrimSpace(token)
}

func (h *Handler) SetAuthVerifier(v *AppSessionVerifier) {
	h.authVerifier = v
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
				origin := strings.TrimSpace(r.Header.Get("Origin"))
				if origin == "" {
					return true
				}
				return IsAllowedOrigin(origin)
			},
		},
	}
}

func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", h.handleHealthz)
	mux.HandleFunc("GET /v1/rooms/{roomId}/messages", h.handleListMessages)
	mux.HandleFunc("GET /v1/actors/{actorType}/{actorId}/avatars", h.handleListActorAvatars)
	mux.HandleFunc("GET /v1/npcs/{npcId}/avatars", h.handleListNPCAvatars)
	mux.HandleFunc("POST /v1/internal/characters/parse-creation", h.handleInternalParseCreation)
	mux.HandleFunc("GET /v1/locations/{locationId}/visuals", h.handleListLocationVisuals)
	mux.HandleFunc("GET /v1/locations/{locationId}/state", h.handleGetLocationState)
	mux.HandleFunc("GET /v1/worlds/{worldId}/map", h.handleGetWorldMap)
	mux.HandleFunc("POST /v1/worlds/{worldId}/travel-estimate", h.handleEstimateTravel)
	mux.HandleFunc("POST /v1/worlds/{worldId}/npcs/preview", h.handlePreviewNPCCreation)
	mux.HandleFunc("POST /v1/worlds/{worldId}/npcs", h.handleCreateConfirmedNPC)
	mux.HandleFunc("GET /v1/worlds/{worldId}/npcs/{npcId}/detail", h.handleGetNPCDetail)
	mux.HandleFunc("PATCH /v1/worlds/{worldId}/npcs/{npcId}", h.handleEditCreatorNPC)
	mux.HandleFunc("POST /v1/worlds/{worldId}/locations/preview", h.handlePreviewLocationCreation)
	mux.HandleFunc("POST /v1/worlds/{worldId}/locations", h.handleCreateConfirmedLocation)
	mux.HandleFunc("GET /v1/worlds/{worldId}/locations/{locationId}/detail", h.handleGetLocationDetail)
	mux.HandleFunc("PATCH /v1/worlds/{worldId}/locations/{locationId}", h.handleEditCreatorLocation)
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if IsAllowedOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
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
		Version:   domain.AppVersion,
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

	locale := domain.DefaultLocale
	if rawLocale := r.URL.Query().Get("locale"); rawLocale != "" {
		locale = domain.NormalizeLocale(rawLocale)
	} else if acceptLang := r.Header.Get("Accept-Language"); acceptLang != "" {
		locale = domain.ParseAcceptLanguage(acceptLang)
	}

	var viewerStarTs int64
	if rawTs := r.URL.Query().Get("viewer_star_timestamp"); rawTs != "" {
		parsed, err := strconv.ParseInt(rawTs, 10, 64)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "The viewer_star_timestamp field must be a non-negative integer.",
				"errors": map[string][]string{
					"viewer_star_timestamp": {"The viewer_star_timestamp field must be a non-negative integer."},
				},
			})
			return
		}
		viewerStarTs = parsed
	}

	characterID := strings.TrimSpace(r.URL.Query().Get("character_id"))

	resp, err := h.hotPath.ListMessagesForViewerCharacter(r.Context(), roomID, beforeID, limit, locale, viewerStarTs, characterID)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("http.list_messages_failed", "room_id", roomID, "error", err.Error())
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}

	if h.director != nil {
		h.director.EnsureTranslationsAsync(roomID, resp.Data, locale)
	}

	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleListActorAvatars(w http.ResponseWriter, r *http.Request) {
	actorType := strings.TrimSpace(r.PathValue("actorType"))
	actorID := strings.TrimSpace(r.PathValue("actorId"))
	if actorType != domain.ActorTypeNPC && actorType != domain.ActorTypeCharacter {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"message": "The actorType must be npc or character.",
		})
		return
	}
	h.serveActorAvatars(w, r, actorType, actorID)
}

func (h *Handler) handleListNPCAvatars(w http.ResponseWriter, r *http.Request) {
	npcID := r.PathValue("npcId")
	h.serveActorAvatars(w, r, domain.ActorTypeNPC, npcID)
}

func (h *Handler) serveActorAvatars(w http.ResponseWriter, r *http.Request, actorType, actorID string) {
	var asOfTs int64
	if rawTs := r.URL.Query().Get("as_of_star_timestamp"); rawTs != "" {
		parsed, err := strconv.ParseInt(rawTs, 10, 64)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "The as_of_star_timestamp field must be a non-negative integer.",
			})
			return
		}
		asOfTs = parsed
	}

	avatars, err := h.hotPath.ListActorAvatars(r.Context(), actorType, actorID, asOfTs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	if avatars == nil {
		avatars = []domain.ActorAvatar{}
	}
	var activeURL *string
	if len(avatars) > 0 {
		u := avatars[len(avatars)-1].ImageURL
		activeURL = &u
	}
	meta := map[string]any{
		"actor_type":           actorType,
		"actor_id":             actorID,
		"as_of_star_timestamp": asOfTs,
		"active_avatar_url":    activeURL,
	}
	if actorType == domain.ActorTypeNPC {
		meta["npc_id"] = actorID
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": avatars,
		"meta": meta,
	})
}

func (h *Handler) authorizeInternal(r *http.Request) bool {
	if h.internalToken == "" {
		return false
	}
	provided := strings.TrimSpace(r.Header.Get("X-Internal-Token"))
	if provided == "" {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
			provided = strings.TrimSpace(auth[7:])
		}
	}
	if provided == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(h.internalToken), []byte(provided)) == 1
}

func (h *Handler) handleInternalParseCreation(w http.ResponseWriter, r *http.Request) {
	if !h.authorizeInternal(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"message": "Internal API authorization required.",
			"code":    "INTERNAL_AUTH_REQUIRED",
		})
		return
	}

	var req director.CharacterCreationParseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"message": "Invalid creation parse payload.",
			"code":    "INVALID_PAYLOAD",
		})
		return
	}

	if strings.TrimSpace(req.Description) == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"message": "Description is required.",
			"code":    "DESCRIPTION_REQUIRED",
		})
		return
	}

	res, err := h.director.ParseCharacterCreation(r.Context(), req)
	if err != nil {
		if errors.Is(err, director.ErrLLMUnavailable) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"message": "吟遊詩人暫時失神，請稍後再試或改用快速白名單創角。",
				"code":    "LLM_UNAVAILABLE",
			})
			return
		}
		if h.logger != nil {
			h.logger.Warn("internal.parse_creation_failed", "error", err.Error())
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"message": err.Error(),
			"code":    "PARSE_CREATION_FAILED",
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"data": res,
	})
}

func (h *Handler) handleListLocationVisuals(w http.ResponseWriter, r *http.Request) {
	locationID := r.PathValue("locationId")
	worldID := strings.TrimSpace(r.URL.Query().Get("world_id"))
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var asOfTs int64
	if rawTs := r.URL.Query().Get("as_of_star_timestamp"); rawTs != "" {
		parsed, err := strconv.ParseInt(rawTs, 10, 64)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "The as_of_star_timestamp field must be a non-negative integer.",
			})
			return
		}
		asOfTs = parsed
	}

	visuals, err := h.hotPath.ListLocationVisuals(r.Context(), worldID, locationID, asOfTs)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	if visuals == nil {
		visuals = []domain.LocationVisual{}
	}
	var activeURL *string
	if len(visuals) > 0 {
		u := visuals[len(visuals)-1].ImageURL
		activeURL = &u
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": visuals,
		"meta": map[string]any{
			"world_id":             worldID,
			"location_id":          locationID,
			"as_of_star_timestamp": asOfTs,
			"active_visual_url":    activeURL,
		},
	})
}

func (h *Handler) handleGetLocationState(w http.ResponseWriter, r *http.Request) {
	locationID := r.PathValue("locationId")
	worldID := strings.TrimSpace(r.URL.Query().Get("world_id"))
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	locale := domain.NormalizeLocale(r.URL.Query().Get("locale"))
	if r.URL.Query().Get("locale") == "" {
		locale = domain.DefaultLocale
	}
	var asOfTs int64
	if rawTs := r.URL.Query().Get("as_of_star_timestamp"); rawTs != "" {
		parsed, err := strconv.ParseInt(rawTs, 10, 64)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "The as_of_star_timestamp field must be a non-negative integer.",
			})
			return
		}
		asOfTs = parsed
	}

	loc, status, summary, visualURL, objs, err := h.hotPath.GetLocationState(r.Context(), worldID, locationID, asOfTs, locale)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	if loc == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Location not found.", "code": "LOCATION_NOT_FOUND"})
		return
	}
	if objs == nil {
		objs = []domain.VisibleLocationObject{}
	}
	var visPtr *string
	if visualURL != "" {
		visPtr = &visualURL
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"location":        loc,
			"status":          status,
			"summary":         summary,
			"visual_url":      visPtr,
			"visible_objects": objs,
		},
		"meta": map[string]any{
			"world_id":             worldID,
			"location_id":          locationID,
			"as_of_star_timestamp": asOfTs,
			"locale":               locale,
		},
	})
}

func (h *Handler) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	roomID := r.PathValue("roomId")

	var authClaims *AppTokenClaims
	if h.authVerifier != nil && h.authVerifier.Configured() {
		claims, authErr := h.authVerifier.AuthenticateRequest(r)
		if authErr != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"message": "Authentication required.",
				"code":    "UNAUTHENTICATED",
			})
			return
		}
		authClaims = claims

		initialCharID := strings.TrimSpace(r.URL.Query().Get("character_id"))
		if initialCharID != "" && !h.director.VerifyCharacterOwner(r.Context(), initialCharID, authClaims.Sub) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"message": "Character ownership mismatch.",
				"code":    "CHARACTER_FORBIDDEN",
			})
			return
		}
	}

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

	initialLocale := domain.DefaultLocale
	if rawLocale := r.URL.Query().Get("locale"); rawLocale != "" {
		initialLocale = domain.NormalizeLocale(rawLocale)
	} else if acceptLang := r.Header.Get("Accept-Language"); acceptLang != "" {
		initialLocale = domain.ParseAcceptLanguage(acceptLang)
	}

	var localeMu sync.RWMutex
	connLocale := initialLocale
	connCharID := strings.TrimSpace(r.URL.Query().Get("character_id"))
	subscribedChars := make(map[string]int64)
	var connStarTs int64
	if connCharID != "" {
		connStarTs = h.director.ResolveCharacterStarTimestamp(ctx, connCharID)
		subscribedChars[connCharID] = connStarTs
	}

	getConnLocale := func() string {
		localeMu.RLock()
		l := connLocale
		localeMu.RUnlock()
		return l
	}
	setConnLocale := func(next string) string {
		norm := domain.NormalizeLocale(next)
		localeMu.Lock()
		connLocale = norm
		localeMu.Unlock()
		return norm
	}
	getConnTimeline := func() (string, int64) {
		localeMu.RLock()
		cid := connCharID
		ts := connStarTs
		localeMu.RUnlock()
		return cid, ts
	}
	subscribeConnCharacter := func(charID string, starTs int64, makeActive bool) int64 {
		cid := strings.TrimSpace(charID)
		if cid == "" {
			return 0
		}
		localeMu.RLock()
		existingTs, already := subscribedChars[cid]
		localeMu.RUnlock()
		if starTs <= 0 {
			if already && existingTs > 0 {
				starTs = existingTs
			} else {
				starTs = h.director.ResolveCharacterStarTimestamp(ctx, cid)
			}
		}
		localeMu.Lock()
		subscribedChars[cid] = starTs
		if makeActive || connCharID == "" {
			connCharID = cid
			if starTs > 0 {
				connStarTs = starTs
			}
		}
		localeMu.Unlock()
		return starTs
	}
	unsubscribeConnCharacter := func(charID string) {
		cid := strings.TrimSpace(charID)
		if cid == "" {
			return
		}
		localeMu.Lock()
		delete(subscribedChars, cid)
		if connCharID == cid {
			connCharID = ""
			connStarTs = 0
		}
		localeMu.Unlock()
	}
	resolveViewerForEvent := func(evt domain.WSEvent) (int64, bool) {
		localeMu.RLock()
		defer localeMu.RUnlock()
		if evt.Type == "character.avatar.updated" && evt.CharacterID != "" {
			if len(subscribedChars) > 0 {
				if ts, ok := subscribedChars[evt.CharacterID]; ok {
					return ts, true
				}
				var bestCoLocatedTs int64 = -1
				for subCharID, ts := range subscribedChars {
					if h.director != nil && h.director.AreCharactersCoLocated(roomID, subCharID, evt.CharacterID) {
						if ts > bestCoLocatedTs {
							bestCoLocatedTs = ts
						}
					}
				}
				if bestCoLocatedTs >= 0 {
					return bestCoLocatedTs, true
				}
				return 0, false
			}
			return connStarTs, true
		}
		if evt.CharacterID != "" {
			if len(subscribedChars) > 0 {
				ts, ok := subscribedChars[evt.CharacterID]
				if !ok {
					return 0, false
				}
				return ts, true
			}
			return connStarTs, true
		}
		// Unscoped events (e.g., npc.avatar.updated, npc.appearance.updated, location.visual.updated, or legacy tests)
		if evt.Type == "assets_updated" {
			return 0, false
		}
		if evt.Type == "npc.identity.updated" && len(evt.WitnessCharacterIDs) > 0 {
			if len(subscribedChars) > 0 {
				var bestTs int64 = -1
				for _, wid := range evt.WitnessCharacterIDs {
					if ts, ok := subscribedChars[wid]; ok && ts > bestTs {
						bestTs = ts
					}
				}
				if bestTs >= 0 {
					return bestTs, true
				}
				return 0, false
			}
			for _, wid := range evt.WitnessCharacterIDs {
				if connCharID != "" && wid == connCharID {
					return connStarTs, true
				}
			}
			return 0, false
		}
		if len(subscribedChars) > 0 && (evt.Type == "npc.avatar.updated" || evt.Type == "npc.appearance.updated" || evt.Type == "location.visual.updated") {
			var maxTs int64
			for _, ts := range subscribedChars {
				if ts > maxTs {
					maxTs = ts
				}
			}
			return maxTs, true
		}
		return connStarTs, true
	}
	updateSubscribedStarTs := func(charID string, starTs int64) {
		if charID == "" || starTs <= 0 {
			return
		}
		localeMu.Lock()
		if _, ok := subscribedChars[charID]; ok {
			subscribedChars[charID] = starTs
		}
		if connCharID == charID {
			connStarTs = starTs
		}
		localeMu.Unlock()
	}

	connID := domain.NewULID()
	h.director.RegisterConnectionLocale(ctx, roomID, connID, initialLocale)
	defer h.director.UnregisterConnectionLocale(context.Background(), roomID, connID)
	defer h.director.UnregisterPresenceConnection(context.Background(), roomID, connID)

	events, cleanup, err := h.broker.Subscribe(ctx, roomID)
	if err != nil {
		if h.logger != nil {
			h.logger.Error("ws.subscribe_failed", "room_id", roomID, "error", err.Error())
		}
		return
	}
	defer cleanup()

	// Send initial room scene, active NPC roster (sanitized & causality-filtered), chapter footprints & live LLM status snapshot on connect
	worldID := strings.TrimSpace(r.URL.Query().Get("world_id"))
	rc := h.director.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, connCharID)
	sceneCopy := rc.Scene
	_, initViewerTs := getConnTimeline()
	if initViewerTs <= 0 {
		initViewerTs = sceneCopy.StarTimestamp
	}
	connSub := ""
	if authClaims != nil {
		connSub = authClaims.Sub
	}
	initNPCs := h.director.FilterNPCsCanEditForUser(ctx, rc.WorldID, h.director.ProjectSidebarNPCs(ctx, rc, initViewerTs), connSub)
	_ = conn.WriteJSON(domain.WSEvent{
		Type:            "scene.snapshot",
		RoomID:          roomID,
		Locale:          initialLocale,
		CharacterID:     connCharID,
		Scene:           func() *domain.SceneSnapshot { s := h.director.HydrateSceneForViewer(ctx, sceneCopy, initViewerTs, initialLocale); return &s }(),
		NPCs:            initNPCs,
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		LLM:             h.director.LLMStatus(),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
	if connCharID != "" {
		h.director.RegisterPresence(ctx, roomID, connID, connCharID)
		h.director.EnsureCharacterAvatarAsync(ctx, roomID, connCharID)
	}

	// Writer goroutine forwarding Pub/Sub room events customized for this connection's subscribed characters, locale & timeline causality
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for evt := range events {
			viewerTs, allowed := resolveViewerForEvent(evt)
			if !allowed {
				continue
			}
			if evt.Type == "scene.updated" && evt.Scene != nil && evt.Scene.StarTimestamp > 0 && evt.CharacterID != "" {
				updateSubscribedStarTs(evt.CharacterID, evt.Scene.StarTimestamp)
				viewerTs = evt.Scene.StarTimestamp
			}
			filtered, send := filterCausalityWSEvent(ctx, h.director, evt, viewerTs, getConnLocale())
			if !send {
				continue
			}
			if (filtered.Type == "scene.snapshot" || filtered.Type == "scene.updated") && len(filtered.NPCs) > 0 {
				wID := worldID
				if filtered.Scene != nil && filtered.Scene.WorldID != "" {
					wID = filtered.Scene.WorldID
				}
				filtered.NPCs = h.director.FilterNPCsCanEditForUser(ctx, wID, filtered.NPCs, connSub)
			}
			localized, send := localizeWSEvent(filtered, getConnLocale())
			if !send {
				continue
			}
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteJSON(localized); err != nil {
				cancel()
				return
			}
		}
	}()

	// Reader loop handling inbound user.message, session.locale, messages.translate, scene.update, and multiplexed character commands
	for {
		var incoming domain.WSEvent
		if err := conn.ReadJSON(&incoming); err != nil {
			break
		}

		// Dispatch asynchronously so the WebSocket read loop stays non-blocking
		go func(evt domain.WSEvent) {
			if authClaims != nil {
				if evt.CharacterID != "" && !h.director.VerifyCharacterOwner(ctx, evt.CharacterID, authClaims.Sub) {
					if h.logger != nil {
						h.logger.Warn("ws.character_ownership_rejected", "room_id", roomID, "character_id", evt.CharacterID, "sub", authClaims.Sub)
					}
					return
				}
				evt.SenderID = authClaims.Sub
			}
			switch evt.Type {
			case "session.locale":
				nextLoc := setConnLocale(evt.Locale)
				h.director.RegisterConnectionLocale(ctx, roomID, connID, nextLoc)
			case "messages.translate":
				targetLoc := evt.Locale
				if targetLoc == "" {
					targetLoc = getConnLocale()
				}
				h.director.EnsureTranslationsByIDsAsync(roomID, evt.MessageIDs, targetLoc)
			case "character.subscribe":
				if evt.CharacterID == "" {
					return
				}
				subscribeConnCharacter(evt.CharacterID, evt.StarTimestamp, false)
				h.director.RegisterPresence(ctx, roomID, connID, evt.CharacterID)
				h.director.SyncCharacterTimeline(ctx, roomID, evt.CharacterID)
			case "character.unsubscribe":
				unsubscribeConnCharacter(evt.CharacterID)
				h.director.UnregisterPresenceCharacter(ctx, roomID, connID, evt.CharacterID)
			case "circle.invite":
				if evt.CharacterID == "" || evt.TargetCharacterID == "" {
					return
				}
				msgLoc := evt.Locale
				if msgLoc == "" {
					msgLoc = getConnLocale()
				}
				if _, err := h.director.SendCircleInvite(ctx, roomID, evt.CharacterID, evt.TargetCharacterID, evt.KnockMessage, msgLoc); err != nil {
					_ = h.broker.Publish(ctx, roomID, domain.WSEvent{
						Type:        "circle.notice",
						RoomID:      roomID,
						CharacterID: evt.CharacterID,
						Notice:      "對方此刻尚未到場或時辰相距過遠，暫時無法搭話。",
						CreatedAt:   time.Now().UTC().Format(time.RFC3339),
					})
				}
			case "circle.invite.note":
				h.director.AttachKnockMessage(ctx, roomID, evt.CharacterID, evt.InviteID, evt.KnockMessage, evt.Locale)
			case "circle.invite.accept":
				_, _ = h.director.AcceptCircleInvite(ctx, roomID, evt.CharacterID, evt.InviteID)
			case "circle.invite.decline":
				h.director.DeclineCircleInvite(ctx, roomID, evt.CharacterID, evt.InviteID)
			case "circle.invite.cancel":
				h.director.CancelCircleInvite(ctx, roomID, evt.CharacterID, evt.InviteID)
			case "circle.leave":
				h.director.LeaveCircle(ctx, roomID, evt.CharacterID)
			case "user.message":
				if evt.Content == "" && len(evt.Segments) == 0 {
					return
				}
				if evt.CharacterID != "" {
					subscribeConnCharacter(evt.CharacterID, 0, true)
				}
				msgLocale := evt.Locale
				if msgLocale == "" {
					msgLocale = getConnLocale()
				}
				// Detach turn execution from single WS connection lifetime so transient network/proxy
				// drops (e.g. Cloudflare Tunnel 100s idle timeout while local Ollama generates) do not
				// abort in-flight narration; reconnected clients receive events via Redis Pub/Sub.
				turnCtx, turnCancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer turnCancel()
				turnCtx = director.WithUserSub(turnCtx, evt.SenderID)
				if _, err := h.director.HandleUserMessageWithComposite(turnCtx, roomID, evt.SenderID, evt.SenderName, evt.CharacterID, evt.VisibilityProfile, evt.Content, msgLocale, evt.Scene, evt.Segments, evt.SilentMode); err != nil && h.logger != nil {
					if errors.Is(err, director.ErrTurnInProgress) {
						h.logger.Warn("ws.user_message_ignored_turn_in_progress", "room_id", roomID, "character_id", evt.CharacterID)
					} else {
						h.logger.Error("ws.handle_user_message_failed", "room_id", roomID, "error", err.Error())
					}
				}
			case "scene.update":
				if evt.Scene == nil {
					return
				}
				if evt.CharacterID != "" {
					subscribeConnCharacter(evt.CharacterID, 0, true)
				}
				if _, err := h.director.UpdateScene(ctx, roomID, *evt.Scene, evt.CharacterID); err != nil && h.logger != nil {
					if errors.Is(err, director.ErrTurnInProgress) {
						h.logger.Warn("ws.update_scene_ignored_turn_in_progress", "room_id", roomID, "character_id", evt.CharacterID)
					} else {
						h.logger.Error("ws.update_scene_failed", "room_id", roomID, "error", err.Error())
					}
				}
			case "character.sync":
				subscribeConnCharacter(evt.CharacterID, 0, true)
				h.director.SyncCharacterTimeline(ctx, roomID, evt.CharacterID)
			case "npc.engage":
				if evt.NPCID != "" {
					h.director.EngageNPC(ctx, roomID, evt.NPCID, evt.CharacterID)
				}
			case "time.advance.confirm":
				if evt.TimeConfirmation == nil {
					return
				}
				confirmCtx := director.WithUserSub(ctx, evt.SenderID)
				if _, err := h.director.ConfirmTimeAdvance(confirmCtx, roomID, *evt.TimeConfirmation); err != nil && h.logger != nil {
					if errors.Is(err, director.ErrTurnInProgress) {
						h.logger.Warn("ws.confirm_time_advance_ignored_turn_in_progress", "room_id", roomID)
					} else {
						h.logger.Error("ws.confirm_time_advance_failed", "room_id", roomID, "error", err.Error())
					}
				}
			case "creation.prompt.resolve":
				if evt.CreationResolution == nil {
					return
				}
				turnCtx, turnCancel := context.WithTimeout(context.Background(), 10*time.Minute)
				defer turnCancel()
				turnCtx = director.WithUserSub(turnCtx, evt.SenderID)
				if _, err := h.director.ResolveCreationPrompt(turnCtx, roomID, *evt.CreationResolution); err != nil && h.logger != nil {
					if errors.Is(err, director.ErrTurnInProgress) {
						h.logger.Warn("ws.resolve_creation_prompt_ignored_turn_in_progress", "room_id", roomID)
					} else {
						h.logger.Error("ws.resolve_creation_prompt_failed", "room_id", roomID, "error", err.Error())
					}
				}
			}
		}(incoming)
	}

	cancel()
	cleanup()
	<-writerDone
}

func filterCausalityWSEvent(ctx context.Context, d *director.SceneDirector, evt domain.WSEvent, viewerStarTs int64, viewerLocale ...string) (domain.WSEvent, bool) {
	loc := domain.DefaultLocale
	if len(viewerLocale) > 0 && viewerLocale[0] != "" {
		loc = viewerLocale[0]
	}
	out := evt
	switch evt.Type {
	case "npc.avatar.updated", "character.avatar.updated":
		if viewerStarTs > 0 && evt.EffectiveStarTimestamp > viewerStarTs {
			return out, false
		}
		if evt.Avatar != nil {
			avCopy := *evt.Avatar
			avCopy.VisualPrompt = ""
			out.Avatar = &avCopy
		}
		return out, true

	case "npc.identity.updated", "npc.appearance.updated":
		if viewerStarTs > 0 && evt.EffectiveStarTimestamp > viewerStarTs {
			return out, false
		}
		return out, true

	case "location.visual.updated":
		if viewerStarTs > 0 && evt.EffectiveStarTimestamp > viewerStarTs {
			return out, false
		}
		if evt.LocationVisual != nil {
			visCopy := *evt.LocationVisual
			visCopy.VisualPrompt = ""
			visCopy.VisualSeed = 0
			out.LocationVisual = &visCopy
		}
		return out, true

	case "scene.snapshot", "scene.updated":
		effectiveTs := viewerStarTs
		if effectiveTs <= 0 && evt.Scene != nil && evt.Scene.StarTimestamp > 0 {
			effectiveTs = evt.Scene.StarTimestamp
		}
		if d != nil {
			if evt.Scene != nil {
				hydrated := d.HydrateSceneForViewer(ctx, *evt.Scene, effectiveTs, loc)
				out.Scene = &hydrated
			}
			if len(evt.NPCs) > 0 {
				worldForProj := domain.DefaultWorldID
				if out.Scene != nil && out.Scene.WorldID != "" {
					worldForProj = out.Scene.WorldID
				}
				out.NPCs = d.ProjectRoomNPCsForViewerAt(ctx, worldForProj, evt.CharacterID, evt.NPCs, effectiveTs, loc)
			}
		}
		return out, true

	case "message.stream.start", "message.stream.end", "message.created":
		if viewerStarTs > 0 && evt.StarTimestamp > viewerStarTs {
			out.SenderAvatarURL = ""
		}
		return out, true

	default:
		return out, true
	}
}

func localizeWSEvent(evt domain.WSEvent, connLocale string) (domain.WSEvent, bool) {
	viewer := domain.NormalizeLocale(connLocale)
	out := evt

	switch evt.Type {
	case "message.stream.delta":
		// Translated sentence-level chunk for non-source-locale connections
		if evt.ChunkTranslations != nil {
			src := domain.DefaultLocale
			if evt.SourceLocale != "" {
				src = domain.NormalizeLocale(evt.SourceLocale)
			}
			if viewer == src {
				return out, false
			}
			tr, ok := evt.ChunkTranslations[viewer]
			if !ok || tr == "" {
				return out, false
			}
			out.Chunk = tr
			out.Locale = viewer
			out.IsTranslated = true
			out.ChunkTranslations = nil
			return out, true
		}
		// Raw streamed chunk: forward ONLY to connections whose viewer locale matches the stream's native locale
		if evt.Locale != "" && domain.NormalizeLocale(evt.Locale) != viewer {
			return out, false
		}
		out.ChunkTranslations = nil
		return out, true

	case "message.created", "message.stream.end":
		src := domain.NormalizeLocale(evt.SourceLocale)
		if evt.SourceLocale == "" {
			src = domain.DefaultLocale
		}
		canonical := evt.CanonicalContent
		if canonical == "" && evt.Content != "" && src == domain.DefaultLocale {
			canonical = evt.Content
		}
		out.SourceLocale = src
		out.CanonicalContent = canonical
		out.Translations = nil
		out.ChunkTranslations = nil
		out.TranslationPending = false

		switch {
		case src == viewer && evt.OriginalContent != "":
			out.Content = evt.OriginalContent
			out.Locale = viewer
			out.IsTranslated = false
		case src == viewer && canonical != "":
			out.Content = canonical
			out.Locale = viewer
			out.IsTranslated = false
		case viewer == domain.DefaultLocale:
			if canonical != "" {
				out.Content = canonical
				out.Locale = domain.DefaultLocale
				out.IsTranslated = src != domain.DefaultLocale
			} else if evt.Translations != nil && evt.Translations[domain.DefaultLocale] != "" {
				out.Content = evt.Translations[domain.DefaultLocale]
				out.CanonicalContent = out.Content
				out.Locale = domain.DefaultLocale
				out.IsTranslated = true
			} else {
				out.Content = evt.OriginalContent
				out.Locale = src
				out.IsTranslated = false
				out.TranslationPending = evt.OriginalContent != ""
			}
		case evt.Translations != nil && evt.Translations[viewer] != "":
			out.Content = evt.Translations[viewer]
			out.Locale = viewer
			out.IsTranslated = true
		default:
			if canonical != "" {
				out.Content = canonical
				out.Locale = domain.DefaultLocale
				out.IsTranslated = false
			} else {
				out.Content = evt.OriginalContent
				out.Locale = src
				out.IsTranslated = false
			}
			out.TranslationPending = out.Content != ""
		}
		return out, true

	case "message.translation.ready":
		if evt.Locale != "" && domain.NormalizeLocale(evt.Locale) != viewer {
			return out, false
		}
		return out, true

	default:
		return out, true
	}
}

func (h *Handler) handleGetWorldMap(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	locale := domain.DefaultLocale
	if rawLocale := r.URL.Query().Get("locale"); rawLocale != "" {
		locale = domain.NormalizeLocale(rawLocale)
	}
	asOfTs := domain.DefaultStarTime().ToTimestamp()
	if rawTs := r.URL.Query().Get("as_of_star_timestamp"); rawTs != "" {
		parsed, err := strconv.ParseInt(rawTs, 10, 64)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"message": "The as_of_star_timestamp field must be a non-negative integer.",
			})
			return
		}
		asOfTs = parsed
	}

	var chunkXPtr, chunkYPtr *int
	radius := 5
	if rawCX := r.URL.Query().Get("chunk_x"); rawCX != "" {
		if rawCY := r.URL.Query().Get("chunk_y"); rawCY != "" {
			cx, errX := strconv.Atoi(rawCX)
			cy, errY := strconv.Atoi(rawCY)
			if errX == nil && errY == nil {
				chunkXPtr = &cx
				chunkYPtr = &cy
			}
		}
	}
	if rawRad := r.URL.Query().Get("radius_chunks"); rawRad != "" {
		if parsedRad, err := strconv.Atoi(rawRad); err == nil && parsedRad >= 0 && parsedRad <= 100 {
			radius = parsedRad
		}
	}

	locations, err := h.director.GetWorldMap(r.Context(), worldID, asOfTs, locale, chunkXPtr, chunkYPtr, radius)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	if locations == nil {
		locations = []director.WorldMapLocationEntry{}
	}
	regions := h.director.ListMacroRegionsForMap(r.Context(), worldID, asOfTs)
	if regions == nil {
		regions = []domain.MacroRegionFootprint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"locations": locations,
			"regions":   regions,
		},
		"meta": map[string]any{
			"world_id":             worldID,
			"as_of_star_timestamp": asOfTs,
			"locale":               locale,
			"total_locations":      len(locations),
			"total_regions":        len(regions),
		},
	})
}

func (h *Handler) handleEstimateTravel(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	var authClaims *AppTokenClaims
	if h.authVerifier != nil && h.authVerifier.Configured() {
		claims, authErr := h.authVerifier.AuthenticateRequest(r)
		if authErr != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"message": "Authentication required.",
				"code":    "UNAUTHENTICATED",
			})
			return
		}
		authClaims = claims
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var req director.TravelEstimateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	if authClaims != nil && strings.TrimSpace(req.CharacterID) != "" && !h.director.VerifyCharacterOwner(r.Context(), req.CharacterID, authClaims.Sub) {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"message": "Character ownership mismatch.",
			"code":    "CHARACTER_FORBIDDEN",
		})
		return
	}
	if strings.TrimSpace(req.Locale) == "" {
		req.Locale = domain.DefaultLocale
	}
	res, err := h.director.EstimateRemoteTravel(r.Context(), worldID, req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

func (h *Handler) resolveViewerAuthUserSub(w http.ResponseWriter, r *http.Request, charID string) (string, bool) {
	if h.authVerifier != nil && h.authVerifier.Configured() {
		claims, authErr := h.authVerifier.AuthenticateRequest(r)
		if authErr != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{
				"message": "Authentication required.",
				"code":    "UNAUTHENTICATED",
			})
			return "", false
		}
		if charID != "" && !h.director.VerifyCharacterOwner(r.Context(), charID, claims.Sub) {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"message": "Character ownership mismatch.",
				"code":    "CHARACTER_FORBIDDEN",
			})
			return "", false
		}
		return claims.Sub, true
	}
	return strings.TrimSpace(r.Header.Get("X-User-Sub")), true
}

func (h *Handler) handlePreviewNPCCreation(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	var req director.ManualNPCCreationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	req.WorldID = worldID
	userSub, ok := h.resolveViewerAuthUserSub(w, r, req.CharacterID)
	if !ok {
		return
	}
	req.UserSub = userSub
	res, err := h.director.PreviewNPCCreation(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

func (h *Handler) handleCreateConfirmedNPC(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	var req director.ManualNPCCreationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	req.WorldID = worldID
	userSub, ok := h.resolveViewerAuthUserSub(w, r, req.CharacterID)
	if !ok {
		return
	}
	req.UserSub = userSub
	npc, err := h.director.CreateConfirmedNPC(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, director.ErrOutOfWorldCreation):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error(), "code": "OUT_OF_WORLD_CONCEPT"})
		case errors.Is(err, director.ErrDuplicateTrueName):
			writeJSON(w, http.StatusConflict, map[string]string{"message": err.Error(), "code": "DUPLICATE_NPC_TRUE_NAME"})
		default:
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": npc})
}

func (h *Handler) handleGetNPCDetail(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	npcID := strings.TrimSpace(r.PathValue("npcId"))
	charID := strings.TrimSpace(r.URL.Query().Get("character_id"))
	locale := domain.NormalizeLocale(r.URL.Query().Get("locale"))
	if r.URL.Query().Get("locale") == "" {
		locale = domain.DefaultLocale
	}
	var asOfTs int64
	if rawTs := r.URL.Query().Get("as_of_star_timestamp"); rawTs != "" {
		if parsed, err := strconv.ParseInt(rawTs, 10, 64); err == nil && parsed >= 0 {
			asOfTs = parsed
		}
	}
	userSub, ok := h.resolveViewerAuthUserSub(w, r, charID)
	if !ok {
		return
	}
	view, err := h.director.GetNPCDetailForViewer(r.Context(), worldID, npcID, charID, userSub, asOfTs, locale)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	if view == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "NPC not found.", "code": "NPC_NOT_FOUND"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": view})
}

func (h *Handler) handleEditCreatorNPC(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	npcID := strings.TrimSpace(r.PathValue("npcId"))
	var req director.EditCreatorNPCRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	req.WorldID = worldID
	req.NPCID = npcID
	userSub, ok := h.resolveViewerAuthUserSub(w, r, req.CharacterID)
	if !ok {
		return
	}
	req.UserSub = userSub
	view, err := h.director.EditCreatorNPC(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, director.ErrCreationForbidden):
			writeJSON(w, http.StatusForbidden, map[string]string{"message": err.Error(), "code": "CREATION_FORBIDDEN"})
		case errors.Is(err, director.ErrImmutableCreationAttr):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error(), "code": "IMMUTABLE_ATTRIBUTE"})
		case errors.Is(err, director.ErrOutOfWorldCreation):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error(), "code": "OUT_OF_WORLD_CONCEPT"})
		default:
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": view})
}

func (h *Handler) handlePreviewLocationCreation(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	var req director.ManualSceneCreationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	req.WorldID = worldID
	userSub, ok := h.resolveViewerAuthUserSub(w, r, req.CharacterID)
	if !ok {
		return
	}
	req.UserSub = userSub
	res, err := h.director.PreviewSceneCreation(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

func (h *Handler) handleCreateConfirmedLocation(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	var req director.ManualSceneCreationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	req.WorldID = worldID
	userSub, ok := h.resolveViewerAuthUserSub(w, r, req.CharacterID)
	if !ok {
		return
	}
	req.UserSub = userSub
	loc, macroReg, err := h.director.CreateConfirmedLocation(r.Context(), req)
	if err != nil {
		if errors.Is(err, director.ErrOutOfWorldCreation) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error(), "code": "OUT_OF_WORLD_CONCEPT"})
			return
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"data": map[string]any{
			"location":     loc,
			"macro_region": macroReg,
		},
	})
}

func (h *Handler) handleGetLocationDetail(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	locID := strings.TrimSpace(r.PathValue("locationId"))
	charID := strings.TrimSpace(r.URL.Query().Get("character_id"))
	locale := domain.NormalizeLocale(r.URL.Query().Get("locale"))
	if r.URL.Query().Get("locale") == "" {
		locale = domain.DefaultLocale
	}
	var asOfTs int64
	if rawTs := r.URL.Query().Get("as_of_star_timestamp"); rawTs != "" {
		if parsed, err := strconv.ParseInt(rawTs, 10, 64); err == nil && parsed >= 0 {
			asOfTs = parsed
		}
	}
	userSub, ok := h.resolveViewerAuthUserSub(w, r, charID)
	if !ok {
		return
	}
	view, err := h.director.GetLocationDetailForViewer(r.Context(), worldID, locID, userSub, asOfTs, locale)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"message": "internal server error"})
		return
	}
	if view == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"message": "Location not found.", "code": "LOCATION_NOT_FOUND"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": view})
}

func (h *Handler) handleEditCreatorLocation(w http.ResponseWriter, r *http.Request) {
	if h.director == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"message": "director unavailable"})
		return
	}
	worldID := strings.TrimSpace(r.PathValue("worldId"))
	locID := strings.TrimSpace(r.PathValue("locationId"))
	var req director.EditCreatorLocationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": "invalid JSON payload"})
		return
	}
	req.WorldID = worldID
	req.LocationID = locID
	userSub, ok := h.resolveViewerAuthUserSub(w, r, req.CharacterID)
	if !ok {
		return
	}
	req.UserSub = userSub
	view, err := h.director.EditCreatorLocation(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, director.ErrCreationForbidden):
			writeJSON(w, http.StatusForbidden, map[string]string{"message": err.Error(), "code": "CREATION_FORBIDDEN"})
		case errors.Is(err, director.ErrOutOfWorldCreation):
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error(), "code": "OUT_OF_WORLD_CONCEPT"})
		default:
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": err.Error()})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": view})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
