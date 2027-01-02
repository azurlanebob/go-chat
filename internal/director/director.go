package director

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

var directorTracer = otel.Tracer("azurlanebob/go-chat/director")

type userSubCtxKeyType struct{}

var userSubCtxKey = userSubCtxKeyType{}

// WithUserSub attaches the authenticated viewer's user_sub to context for creator ownership tracking.
func WithUserSub(ctx context.Context, userSub string) context.Context {
	clean := strings.TrimSpace(userSub)
	if clean == "" {
		return ctx
	}
	return context.WithValue(ctx, userSubCtxKey, clean)
}

func userSubFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if v, ok := ctx.Value(userSubCtxKey).(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

type pendingTimeTurn struct {
	RoomID       string
	SenderID     string
	SenderName   string
	UserSub      string
	Speaker      *domain.PlayerCharacterContext
	UserMsg      domain.Message
	OriginalText string
	Confirmation domain.TimeAdvanceConfirmation
}

type avatarJob struct {
	Kind                   string // "actor_avatar" (default) | "npc_avatar" (legacy) | "location_visual"
	ActorType              string // "npc" | "character"
	ActorID                string
	PriorityHigh           bool
	RoomID                 string
	WorldID                string
	NPC                    domain.NPC
	Character              domain.PlayerCharacterContext
	TriggerReason          string
	AppearanceDelta        string
	Location               domain.Location
	LocationStatus         string
	EntityStateID          string
	SceneSnapshot          domain.SceneSnapshot
	EffectiveStarTime      domain.StarTime
	EffectiveStarTimestamp int64
	SourceMessageID        string
}

type cachedWorldPackEntry struct {
	pack      domain.WorldPack
	expiresAt time.Time
}

// SceneDirector orchestrates narrator scene descriptions, Star Calendar timeline progression,
// narrative-driven scene transitions, causality isolation, sequential multi-NPC replies,
// real-time multi-locale translation, async story-driven extraction, and sequential NPC avatar generation.
type SceneDirector struct {
	repo               repository.MessageRepository
	transRepo          repository.MessageTranslationRepository
	knowledgeRepo      repository.CharacterKnowledgeRepository
	roomNPCRepo        repository.RoomNPCRepository
	avatarRepo         repository.NPCAvatarRepository
	worldPackRepo      repository.WorldPackRepository
	relRepo            repository.NPCRelationshipRepository
	memRepo            repository.NPCMemoryRepository
	economyRepo        repository.EconomyRepository
	timelineRepo       repository.WorldTimelineRepository
	llmLogRepo         repository.LLMLogRepository
	storybookRepo      repository.StorybookRepository
	cache              repository.HotCache
	localeCache        repository.LocaleHotCache
	roomStateCache     repository.RoomStateCache
	worldPackCache     repository.WorldPackCache
	broker             repository.PubSubBroker
	streamer           LLMStreamer
	completer          LLMCompleter
	decisionClassifier DecisionClassifier
	gatekeeper         Layer1Gatekeeper
	insightChecker     domain.InsightUnlockChecker
	translator         Translator
	avatarGen          AvatarGenerator
	uploader           repository.ObjectUploader
	maxTurnsPerRound   int
	transitionCooldown time.Duration
	transitionTimeout  time.Duration
	avatarDailyLimit       int
	avatarCooldown         time.Duration
	locationVisualsEnabled bool
	logger                 *slog.Logger

	mu                 sync.RWMutex
	rooms              map[string]domain.RoomContext
	worldPacks         map[string]cachedWorldPackEntry
	worldFlight        map[string]chan struct{}
	roomLocales        map[string]map[string]string
	pending              map[string]pendingTimeTurn
	pendingCreations     map[string]pendingCreationTurn
	dismissedPromptTerms map[string]time.Time
	lastAutoTransition   map[string]time.Time
	activeTurns        map[string]bool
	inFlightBackfill   map[string]bool
	inFlightAvatar     map[string]bool
	npcAvatarCooldown  map[string]time.Time
	internalThoughts   map[string][]string
	presence           map[string]map[string]*roomPresenceEntry
	circleStates       map[string]*roomCircleState
	avatarDailyDate    string
	avatarDailyCount   int
	highAvatarQueue    chan avatarJob
	avatarQueue        chan avatarJob
	avatarWorkerOnce   sync.Once
	llmLogQueue        chan domain.LLMLogEntry
	llmLogWorkerOnce   sync.Once
	bgMu               sync.Mutex
	bgCond             *sync.Cond
	bgActive           int
}

func NewSceneDirector(
	repo repository.MessageRepository,
	cache repository.HotCache,
	broker repository.PubSubBroker,
	streamer LLMStreamer,
	maxTurns int,
	logger *slog.Logger,
) *SceneDirector {
	if maxTurns <= 0 {
		maxTurns = 3
	}
	var transRepo repository.MessageTranslationRepository
	if tr, ok := repo.(repository.MessageTranslationRepository); ok {
		transRepo = tr
	}
	var knowledgeRepo repository.CharacterKnowledgeRepository
	if kr, ok := repo.(repository.CharacterKnowledgeRepository); ok {
		knowledgeRepo = kr
	}
	var roomNPCRepo repository.RoomNPCRepository
	if nr, ok := repo.(repository.RoomNPCRepository); ok {
		roomNPCRepo = nr
	}
	var avatarRepo repository.NPCAvatarRepository
	if ar, ok := repo.(repository.NPCAvatarRepository); ok {
		avatarRepo = ar
	}
	var worldPackRepo repository.WorldPackRepository
	if wr, ok := repo.(repository.WorldPackRepository); ok {
		worldPackRepo = wr
	}
	var relRepo repository.NPCRelationshipRepository
	if rr, ok := repo.(repository.NPCRelationshipRepository); ok {
		relRepo = rr
	}
	var memRepo repository.NPCMemoryRepository
	if mr, ok := repo.(repository.NPCMemoryRepository); ok {
		memRepo = mr
	}
	var economyRepo repository.EconomyRepository
	if er, ok := repo.(repository.EconomyRepository); ok {
		economyRepo = er
	}
	var timelineRepo repository.WorldTimelineRepository
	if tlr, ok := repo.(repository.WorldTimelineRepository); ok {
		timelineRepo = tlr
	}
	var llmLogRepo repository.LLMLogRepository
	if lr, ok := repo.(repository.LLMLogRepository); ok {
		llmLogRepo = lr
	}
	var storybookRepo repository.StorybookRepository
	if sr, ok := repo.(repository.StorybookRepository); ok {
		storybookRepo = sr
	}
	var localeCache repository.LocaleHotCache
	if lc, ok := cache.(repository.LocaleHotCache); ok {
		localeCache = lc
	}
	var roomStateCache repository.RoomStateCache
	if rc, ok := cache.(repository.RoomStateCache); ok {
		roomStateCache = rc
	}
	var worldPackCache repository.WorldPackCache
	if wc, ok := cache.(repository.WorldPackCache); ok {
		worldPackCache = wc
	}
	var completer LLMCompleter
	if c, ok := streamer.(LLMCompleter); ok {
		completer = c
	}
	var translator Translator
	if completer != nil {
		translator = NewLLMTranslator(completer, logger)
	}
	d := &SceneDirector{
		repo:               repo,
		transRepo:          transRepo,
		knowledgeRepo:      knowledgeRepo,
		roomNPCRepo:        roomNPCRepo,
		avatarRepo:         avatarRepo,
		worldPackRepo:      worldPackRepo,
		relRepo:            relRepo,
		memRepo:            memRepo,
		economyRepo:        economyRepo,
		timelineRepo:       timelineRepo,
		llmLogRepo:         llmLogRepo,
		storybookRepo:      storybookRepo,
		cache:              cache,
		localeCache:        localeCache,
		roomStateCache:     roomStateCache,
		worldPackCache:     worldPackCache,
		broker:             broker,
		streamer:           streamer,
		completer:          completer,
		gatekeeper:         NewDefaultLayer1GatekeeperFull(economyRepo, &DefaultAssetActionExtractor{Completer: completer}, timelineRepo, &DefaultWorldActionExtractor{Completer: completer}, roomNPCRepo, memRepo),
		insightChecker:     domain.DefaultInsightUnlockChecker{},
		translator:         translator,
		maxTurnsPerRound:   maxTurns,
		transitionCooldown: 30 * time.Second,
		transitionTimeout:  10 * time.Second,
		avatarDailyLimit:   40,
		avatarCooldown:     60 * time.Second,
		logger:             logger,
		rooms:              make(map[string]domain.RoomContext),
		worldPacks:         make(map[string]cachedWorldPackEntry),
		worldFlight:        make(map[string]chan struct{}),
		roomLocales:        make(map[string]map[string]string),
		pending:              make(map[string]pendingTimeTurn),
		pendingCreations:     make(map[string]pendingCreationTurn),
		dismissedPromptTerms: make(map[string]time.Time),
		lastAutoTransition:   make(map[string]time.Time),
		activeTurns:        make(map[string]bool),
		inFlightBackfill:   make(map[string]bool),
		inFlightAvatar:     make(map[string]bool),
		npcAvatarCooldown:  make(map[string]time.Time),
		internalThoughts:   make(map[string][]string),
		presence:           make(map[string]map[string]*roomPresenceEntry),
		circleStates:       make(map[string]*roomCircleState),
		highAvatarQueue:    make(chan avatarJob, 32),
		avatarQueue:        make(chan avatarJob, 64),
		llmLogQueue:        make(chan domain.LLMLogEntry, 256),
	}
	d.bgCond = sync.NewCond(&d.bgMu)
	return d
}

// SetTranslator overrides the Translator implementation (e.g. for unit tests).
func (d *SceneDirector) SetTranslator(t Translator) {
	d.mu.Lock()
	d.translator = t
	d.mu.Unlock()
}

// SetAvatarPipeline configures the sequential single-worker avatar generator and R2 uploader.
func (d *SceneDirector) SetAvatarPipeline(gen AvatarGenerator, uploader repository.ObjectUploader, dailyLimit int, cooldown time.Duration) {
	d.mu.Lock()
	d.avatarGen = gen
	d.uploader = uploader
	if dailyLimit > 0 {
		d.avatarDailyLimit = dailyLimit
	}
	if cooldown >= 0 {
		d.avatarCooldown = cooldown
	}
	d.mu.Unlock()

	if gen != nil && uploader != nil {
		d.avatarWorkerOnce.Do(func() {
			go d.runAvatarWorker()
		})
	}
}

// SetLocationVisualsEnabled toggles Layer 4 append-only location_visuals image generation.
func (d *SceneDirector) SetLocationVisualsEnabled(enabled bool) {
	d.mu.Lock()
	d.locationVisualsEnabled = enabled
	d.mu.Unlock()
}

// RegisterConnectionLocale records a WebSocket client's active locale in both memory and Redis.
func (d *SceneDirector) RegisterConnectionLocale(ctx context.Context, roomID, connID, locale string) {
	if roomID == "" || connID == "" {
		return
	}
	norm := domain.NormalizeLocale(locale)
	d.mu.Lock()
	if d.roomLocales[roomID] == nil {
		d.roomLocales[roomID] = make(map[string]string)
	}
	d.roomLocales[roomID][connID] = norm
	d.mu.Unlock()
	if d.localeCache != nil {
		_ = d.localeCache.TrackRoomLocale(ctx, roomID, connID, norm)
	}
}

// UnregisterConnectionLocale removes a disconnected WebSocket client's locale entry.
func (d *SceneDirector) UnregisterConnectionLocale(ctx context.Context, roomID, connID string) {
	if roomID == "" || connID == "" {
		return
	}
	d.mu.Lock()
	if d.roomLocales[roomID] != nil {
		delete(d.roomLocales[roomID], connID)
		if len(d.roomLocales[roomID]) == 0 {
			delete(d.roomLocales, roomID)
		}
	}
	d.mu.Unlock()
	if d.localeCache != nil {
		_ = d.localeCache.UntrackRoomLocale(ctx, roomID, connID)
	}
}

// ActiveRoomLocales returns the deduplicated list of locales currently connected to a room.
func (d *SceneDirector) ActiveRoomLocales(ctx context.Context, roomID string) []string {
	seen := make(map[string]struct{})
	d.mu.RLock()
	for _, loc := range d.roomLocales[roomID] {
		seen[domain.NormalizeLocale(loc)] = struct{}{}
	}
	d.mu.RUnlock()

	if d.localeCache != nil {
		if remote, err := d.localeCache.ActiveRoomLocales(ctx, roomID); err == nil {
			for _, loc := range remote {
				seen[domain.NormalizeLocale(loc)] = struct{}{}
			}
		}
	}

	out := make([]string, 0, len(seen))
	for loc := range seen {
		out = append(out, loc)
	}
	return out
}

func (d *SceneDirector) getTranslator() Translator {
	d.mu.RLock()
	t := d.translator
	d.mu.RUnlock()
	return t
}

// SetTransitionCooldown overrides the per-room debounce duration for narrative-driven transitions.
func (d *SceneDirector) SetTransitionCooldown(cd time.Duration) {
	d.mu.Lock()
	d.transitionCooldown = cd
	d.mu.Unlock()
}

// SetTransitionTimeout overrides the timeout for the lightweight scene transition LLM call.
func (d *SceneDirector) SetTransitionTimeout(t time.Duration) {
	if t > 0 {
		d.mu.Lock()
		d.transitionTimeout = t
		d.mu.Unlock()
	}
}

// SetCompleter overrides the non-streaming LLM completer used for background character extraction.
func (d *SceneDirector) SetCompleter(c LLMCompleter) {
	d.mu.Lock()
	d.completer = c
	d.mu.Unlock()
	if c != nil && d.getTranslator() == nil {
		d.SetTranslator(NewLLMTranslator(c, d.logger))
	}
}

func (d *SceneDirector) getCompleter() LLMCompleter {
	d.mu.RLock()
	c := d.completer
	d.mu.RUnlock()
	return c
}

// SetDecisionClassifier configures the fast discrete round classifier (e.g., Gemini Decision 2).
func (d *SceneDirector) SetDecisionClassifier(dc DecisionClassifier) {
	d.mu.Lock()
	d.decisionClassifier = dc
	d.mu.Unlock()
}

// SetLayer1Gatekeeper overrides the Layer 1 deterministic guardrails (primarily for tests/extensions).
func (d *SceneDirector) SetLayer1Gatekeeper(gk Layer1Gatekeeper) {
	if gk == nil {
		return
	}
	d.mu.Lock()
	d.gatekeeper = gk
	d.mu.Unlock()
}

// SetInsightUnlockChecker configures conditional unlocking of hidden NPC insights (default: always locked).
func (d *SceneDirector) SetInsightUnlockChecker(checker domain.InsightUnlockChecker) {
	if checker == nil {
		return
	}
	d.mu.Lock()
	d.insightChecker = checker
	d.mu.Unlock()
}

// GetInsightUnlockChecker returns the active InsightUnlockChecker (never nil).
func (d *SceneDirector) GetInsightUnlockChecker() domain.InsightUnlockChecker {
	d.mu.RLock()
	c := d.insightChecker
	d.mu.RUnlock()
	if c == nil {
		return domain.DefaultInsightUnlockChecker{}
	}
	return c
}

func (d *SceneDirector) getDecisionClassifier() DecisionClassifier {
	d.mu.RLock()
	dc := d.decisionClassifier
	d.mu.RUnlock()
	return dc
}

func (d *SceneDirector) getGatekeeper() Layer1Gatekeeper {
	d.mu.RLock()
	gk := d.gatekeeper
	d.mu.RUnlock()
	if gk == nil {
		return &DefaultLayer1Gatekeeper{}
	}
	return gk
}

func (d *SceneDirector) startBgTask() {
	d.bgMu.Lock()
	d.bgActive++
	d.bgMu.Unlock()
}

func (d *SceneDirector) finishBgTask() {
	d.bgMu.Lock()
	d.bgActive--
	if d.bgActive <= 0 {
		d.bgActive = 0
		if d.bgCond != nil {
			d.bgCond.Broadcast()
		}
	}
	d.bgMu.Unlock()
}

// WaitBackgroundTasks blocks until all asynchronous background goroutines finish (primarily for tests).
// Uses a mutex+cond counter so concurrent Wait() and new background task launches never race.
func (d *SceneDirector) WaitBackgroundTasks() {
	d.bgMu.Lock()
	if d.bgCond == nil {
		d.bgCond = sync.NewCond(&d.bgMu)
	}
	for d.bgActive > 0 {
		d.bgCond.Wait()
	}
	d.bgMu.Unlock()
}

// LLMStatus returns the active LLM provider and fallback chain health snapshot, if supported.
func (d *SceneDirector) LLMStatus() *domain.LLMStatusSnapshot {
	if reporter, ok := d.streamer.(LLMStatusReporter); ok {
		snap := reporter.StatusSnapshot()
		return &snap
	}
	return nil
}

// resolveWorldPack loads the active WorldPack using process cache (with singleflight dedup) -> Redis Sentinel -> TiDB.
func (d *SceneDirector) resolveWorldPack(ctx context.Context, worldID string) *domain.WorldPack {
	cleanID := strings.TrimSpace(worldID)
	if cleanID == "" {
		cleanID = domain.DefaultWorldID
	}

	now := time.Now()
	d.mu.RLock()
	if entry, ok := d.worldPacks[cleanID]; ok && now.Before(entry.expiresAt) {
		cp := entry.pack
		d.mu.RUnlock()
		return &cp
	}
	d.mu.RUnlock()

	// Singleflight guard per world_id to prevent cache-stampede on cold starts
	d.mu.Lock()
	if entry, ok := d.worldPacks[cleanID]; ok && now.Before(entry.expiresAt) {
		cp := entry.pack
		d.mu.Unlock()
		return &cp
	}
	if ch, waiting := d.worldFlight[cleanID]; waiting {
		d.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
		}
		d.mu.RLock()
		if entry, ok := d.worldPacks[cleanID]; ok {
			cp := entry.pack
			d.mu.RUnlock()
			return &cp
		}
		d.mu.RUnlock()
		fb := domain.DefaultMedievalWorldPack()
		return &fb
	}
	flightCh := make(chan struct{})
	d.worldFlight[cleanID] = flightCh
	d.mu.Unlock()

	defer func() {
		d.mu.Lock()
		delete(d.worldFlight, cleanID)
		close(flightCh)
		d.mu.Unlock()
	}()

	var resolved *domain.WorldPack
	if d.worldPackCache != nil {
		cCtx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		cached, hit, err := d.worldPackCache.GetWorldPack(cCtx, cleanID)
		cancel()
		if err == nil && hit && cached != nil && cached.ID != "" {
			resolved = cached
		}
	}

	if resolved == nil && d.worldPackRepo != nil {
		rCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		loaded, err := d.worldPackRepo.GetWorldPack(rCtx, cleanID)
		cancel()
		if err == nil && loaded != nil && loaded.ID != "" {
			resolved = loaded
			if d.worldPackCache != nil {
				wCtx, wCancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
				_ = d.worldPackCache.PutWorldPack(wCtx, cleanID, *loaded, 5*time.Minute)
				wCancel()
			}
		}
	}

	if resolved == nil {
		fb := domain.DefaultMedievalWorldPack()
		resolved = &fb
	}

	d.mu.Lock()
	d.worldPacks[cleanID] = cachedWorldPackEntry{
		pack:      *resolved,
		expiresAt: time.Now().Add(30 * time.Second),
	}
	d.mu.Unlock()

	cp := *resolved
	return &cp
}

// InvalidateWorldPackCache clears the process-local and Redis caches for worldID.
func (d *SceneDirector) InvalidateWorldPackCache(ctx context.Context, worldID string) {
	cleanID := strings.TrimSpace(worldID)
	if cleanID == "" {
		cleanID = domain.DefaultWorldID
	}
	d.mu.Lock()
	delete(d.worldPacks, cleanID)
	d.mu.Unlock()
	if d.worldPackCache != nil {
		_ = d.worldPackCache.InvalidateWorldPack(ctx, cleanID)
	}
}

func roomSessionKey(roomID, characterID string) string {
	cid := strings.TrimSpace(characterID)
	if cid == "" {
		return roomID
	}
	return roomID + "::" + cid
}

func (d *SceneDirector) updateRoomSessionsLocked(roomID string, fn func(*domain.RoomContext)) {
	prefix := roomID + "::"
	for k, rc := range d.rooms {
		if k == roomID || strings.HasPrefix(k, prefix) {
			cloned := rc.Clone()
			fn(&cloned)
			d.rooms[k] = cloned
			if d.roomStateCache != nil {
				_ = d.roomStateCache.PutRoomState(context.Background(), k, cloned.Clone(), 6*time.Hour)
			}
		}
	}
}

// GetOrDefaultRoom returns the active scene (loading Redis/TiDB state if available) and NPC roster for a room.
func (d *SceneDirector) GetOrDefaultRoom(roomID string) domain.RoomContext {
	return d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", "")
}

// GetOrDefaultRoomForWorld loads or initializes a room bound to a specific world_id (without hardcoded genre defaults).
func (d *SceneDirector) GetOrDefaultRoomForWorld(roomID, worldID string) domain.RoomContext {
	return d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, "")
}

// GetOrDefaultRoomForWorldAndCharacter loads or initializes an isolated (room_id, character_id) scene session.
func (d *SceneDirector) GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, characterID string) domain.RoomContext {
	charID := strings.TrimSpace(characterID)
	stateKey := roomSessionKey(roomID, charID)

	d.mu.RLock()
	rc, ok := d.rooms[stateKey]
	if ok {
		cloned := rc.Clone()
		d.mu.RUnlock()
		return cloned
	}
	var baseMem *domain.RoomContext
	if charID != "" {
		if base, baseOk := d.rooms[roomID]; baseOk {
			copied := base.Clone()
			baseMem = &copied
		}
	}
	d.mu.RUnlock()

	if d.roomStateCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		cached, hit, err := d.roomStateCache.GetRoomState(ctx, stateKey)
		cancel()
		if err == nil && hit && cached != nil {
			cloned := cached.Clone()
			if cloned.CharacterID == "" {
				cloned.CharacterID = charID
			}
			if cloned.WorldID == "" {
				cloned.WorldID = fallbackStr(cloned.Scene.WorldID, domain.DefaultWorldID)
			}
			d.mu.Lock()
			d.rooms[stateKey] = cloned.Clone()
			d.mu.Unlock()
			return cloned
		}
	}

	var charCtx *domain.PlayerCharacterContext
	if charID != "" && d.knowledgeRepo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		loadedChar, err := d.knowledgeRepo.GetCharacterVisibility(ctx, charID)
		cancel()
		if err == nil && loadedChar != nil {
			charCtx = loadedChar
		}
	}

	var latestMsgScene *domain.SceneSnapshot
	var restoredHistory []string
	if charID != "" {
		latestMsgScene, restoredHistory = d.restoreCharacterSceneFromHistory(roomID, charID, charCtx)
	}

	if baseMem != nil {
		baseMem.CharacterID = charID
		resolvedWorld := fallbackStr(worldID, baseMem.WorldID)
		if latestMsgScene != nil && strings.TrimSpace(latestMsgScene.WorldID) != "" && strings.TrimSpace(worldID) == "" {
			resolvedWorld = strings.TrimSpace(latestMsgScene.WorldID)
		} else if charCtx != nil && strings.TrimSpace(charCtx.WorldID) != "" && strings.TrimSpace(worldID) == "" {
			resolvedWorld = strings.TrimSpace(charCtx.WorldID)
		}
		wp := d.resolveWorldPack(context.Background(), resolvedWorld)
		baseline := wp.BuildDefaultRoomBaseline(roomID)

		if latestMsgScene != nil {
			baseMem.Scene = *latestMsgScene
			if baseMem.Scene.WorldID == "" {
				baseMem.Scene.WorldID = wp.ID
			}
			if len(restoredHistory) > 0 {
				baseMem.LocationHistory = restoredHistory
			} else if strings.TrimSpace(baseMem.Scene.Location) != "" {
				baseMem.LocationHistory = []string{baseMem.Scene.Location}
			}
		} else if charCtx != nil && strings.TrimSpace(charCtx.StartingLocation) != "" {
			startLoc := strings.TrimSpace(charCtx.StartingLocation)
			if !LocationsMatch(baseMem.Scene.Location, startLoc) {
				baseMem.Scene.Location = startLoc
				baseMem.Scene.LocationID = ""
				baseMem.Scene.LocationTranslations = nil
				baseMem.Scene.LocationStatus = ""
				baseMem.Scene.LocationStatusLabel = ""
				baseMem.Scene.LocationSummary = ""
				baseMem.Scene.LocationVisualURL = ""
				baseMem.Scene.VisibleObjects = nil
				if !LocationsMatch(startLoc, baseline.Location) {
					baseMem.Scene.Atmosphere = "靜謐微涼"
				}
				baseMem.LocationHistory = []string{startLoc}
			}
		}
		if charCtx != nil && charCtx.CurrentStarTime != nil {
			cal := calendarForSceneWithWorld(baseMem.Scene, wp)
			domain.SyncSceneCalendar(&baseMem.Scene, *charCtx.CurrentStarTime, cal)
		}
		if d.roomNPCRepo != nil {
			ctxNPC, cancelNPC := context.WithTimeout(context.Background(), 2*time.Second)
			loadedNPCs, err := d.roomNPCRepo.ListRoomNPCs(ctxNPC, roomID)
			cancelNPC()
			if err == nil && len(loadedNPCs) > 0 {
				baseMem.NPCs = mergeRoomNPCs(baseMem.NPCs, loadedNPCs)
			}
		}
		ctxInit, cancelInit := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		if d.timelineRepo != nil {
			d.hydrateSceneTimelineForViewer(ctxInit, baseMem, baseMem.Scene.StarTimestamp, domain.DefaultLocale, wp)
		}
		d.applyCharacterScheduleAndLocationFilter(ctxInit, baseMem, charCtx, wp)
		cancelInit()
		d.mu.Lock()
		d.rooms[stateKey] = baseMem.Clone()
		d.mu.Unlock()
		if d.roomStateCache != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			_ = d.roomStateCache.PutRoomState(ctx, stateKey, baseMem.Clone(), 6*time.Hour)
			cancel()
		}
		return baseMem.Clone()
	}

	var dbScene *domain.SceneSnapshot
	if charID == "" && d.knowledgeRepo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		loaded, err := d.knowledgeRepo.GetRoomScene(ctx, roomID)
		cancel()
		if err == nil && loaded != nil {
			dbScene = loaded
		}
	}

	resolvedWorldID := strings.TrimSpace(worldID)
	if resolvedWorldID == "" && charCtx != nil && strings.TrimSpace(charCtx.WorldID) != "" {
		resolvedWorldID = strings.TrimSpace(charCtx.WorldID)
	}
	if resolvedWorldID == "" && latestMsgScene != nil && strings.TrimSpace(latestMsgScene.WorldID) != "" {
		resolvedWorldID = strings.TrimSpace(latestMsgScene.WorldID)
	}
	if resolvedWorldID == "" && dbScene != nil && strings.TrimSpace(dbScene.WorldID) != "" {
		resolvedWorldID = strings.TrimSpace(dbScene.WorldID)
	}
	if resolvedWorldID == "" {
		resolvedWorldID = domain.DefaultWorldID
	}

	wp := d.resolveWorldPack(context.Background(), resolvedWorldID)
	baseline := wp.BuildDefaultRoomBaseline(roomID)
	initialLocation := baseline.Location
	initialAtmosphere := baseline.Atmosphere
	if charCtx != nil && strings.TrimSpace(charCtx.StartingLocation) != "" {
		initialLocation = strings.TrimSpace(charCtx.StartingLocation)
		if !LocationsMatch(initialLocation, baseline.Location) {
			initialAtmosphere = "靜謐微涼"
		}
	}
	snap := domain.SceneSnapshot{
		WorldID:    wp.ID,
		Location:   initialLocation,
		Weather:    baseline.Weather,
		TimeOfDay:  fallbackStr(wp.GenreRules.DefaultScene.TimeOfDay, "黃昏"),
		Atmosphere: initialAtmosphere,
		RegionID:   baseline.RegionID,
		RegionName: baseline.RegionName,
	}
	if latestMsgScene != nil {
		snap = *latestMsgScene
		if snap.WorldID == "" {
			snap.WorldID = wp.ID
		}
		if snap.Weather == "" {
			snap.Weather = baseline.Weather
		}
		if snap.RegionID == "" {
			snap.RegionID = baseline.RegionID
			snap.RegionName = baseline.RegionName
		}
	}
	startTime := wp.DefaultStartTime()
	if snap.StarTime != nil {
		startTime = snap.StarTime.Normalize()
	}
	if charCtx != nil && charCtx.CurrentStarTime != nil {
		startTime = charCtx.CurrentStarTime.Normalize()
	}
	if charCtx != nil {
		if snap.PosX == 0 && snap.PosY == 0 && snap.PosZ == 0 && (charCtx.PosX != 0 || charCtx.PosY != 0 || charCtx.PosZ != 0) {
			snap.PosX = charCtx.PosX
			snap.PosY = charCtx.PosY
			snap.PosZ = charCtx.PosZ
		}
		if snap.LastHeading == "" {
			snap.LastHeading = charCtx.LastHeading
		}
		if snap.TravelMode == "" {
			snap.TravelMode = charCtx.TravelMode
		}
	}
	cal := calendarForSceneWithWorld(snap, wp)
	domain.SyncSceneCalendar(&snap, startTime, cal)
	if dbScene != nil {
		snap = *dbScene
		if snap.WorldID == "" {
			snap.WorldID = wp.ID
		}
	}

	npcs := wp.BuildInitialNPCs(snap.Location)
	if d.roomNPCRepo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		loadedNPCs, err := d.roomNPCRepo.ListRoomNPCs(ctx, roomID)
		cancel()
		if err == nil && len(loadedNPCs) > 0 {
			npcs = loadedNPCs
		}
	}

	if d.avatarRepo != nil && len(npcs) > 0 {
		ids := make([]string, 0, len(npcs))
		for _, n := range npcs {
			if len(n.Avatars) == 0 {
				ids = append(ids, n.ID)
			}
		}
		if len(ids) > 0 {
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			avMap, err := d.avatarRepo.ListNPCAvatarsBatch(ctx, ids, -1)
			cancel()
			if err == nil {
				for i := range npcs {
					if len(npcs[i].Avatars) == 0 && len(avMap[npcs[i].ID]) > 0 {
						npcs[i].Avatars = avMap[npcs[i].ID]
					}
				}
			}
		}
	}

	locationHistory := restoredHistory
	if len(locationHistory) == 0 {
		locationHistory = []string{snap.Location}
	}

	defaultRoom := domain.RoomContext{
		RoomID:          roomID,
		CharacterID:     charID,
		WorldID:         wp.ID,
		Scene:           snap,
		NPCs:            npcs,
		LocationHistory: locationHistory,
	}
	ctxInit, cancelInit := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	if d.timelineRepo != nil {
		d.hydrateSceneTimelineForViewer(ctxInit, &defaultRoom, defaultRoom.Scene.StarTimestamp, domain.DefaultLocale, wp)
	}
	d.applyCharacterScheduleAndLocationFilter(ctxInit, &defaultRoom, charCtx, wp)
	cancelInit()

	d.mu.Lock()
	d.rooms[stateKey] = defaultRoom.Clone()
	d.mu.Unlock()
	if d.roomStateCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = d.roomStateCache.PutRoomState(ctx, stateKey, defaultRoom.Clone(), 6*time.Hour)
		cancel()
	}
	return defaultRoom.Clone()
}

// restoreCharacterSceneFromHistory reconstructs a character's latest persisted SceneSnapshot
// and location footprints from TiDB chat history when in-memory and Redis caches miss.
func (d *SceneDirector) restoreCharacterSceneFromHistory(
	roomID, charID string,
	charCtx *domain.PlayerCharacterContext,
) (*domain.SceneSnapshot, []string) {
	charRepo, ok := d.repo.(repository.CharacterMessageRepository)
	if !ok || strings.TrimSpace(charID) == "" {
		return nil, nil
	}
	var maxTs int64
	if charCtx != nil && charCtx.CurrentStarTimestamp > 0 {
		maxTs = charCtx.CurrentStarTimestamp
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	recentDesc, err := charRepo.FetchCursorPageForCharacter(ctx, roomID, charID, "", 50, maxTs)
	cancel()
	if err != nil || len(recentDesc) == 0 {
		return nil, nil
	}

	var latestScene *domain.SceneSnapshot
	for _, msg := range recentDesc {
		if msg.SceneSnapshot != nil && strings.TrimSpace(msg.SceneSnapshot.Location) != "" {
			cp := *msg.SceneSnapshot
			latestScene = &cp
			break
		}
	}

	var history []string
	if charCtx != nil && strings.TrimSpace(charCtx.StartingLocation) != "" {
		history = appendLocationHistory(history, strings.TrimSpace(charCtx.StartingLocation))
	}
	for i := len(recentDesc) - 1; i >= 0; i-- {
		snap := recentDesc[i].SceneSnapshot
		if snap != nil && strings.TrimSpace(snap.Location) != "" {
			history = appendLocationHistory(history, strings.TrimSpace(snap.Location))
		}
	}
	return latestScene, history
}

func mergeRoomNPCs(existing, loaded []domain.NPC) []domain.NPC {
	if len(loaded) == 0 {
		return existing
	}
	seen := make(map[string]struct{}, len(existing))
	out := make([]domain.NPC, 0, len(existing)+len(loaded))
	for _, npc := range existing {
		seen[npc.ID] = struct{}{}
		out = append(out, npc)
	}
	for _, npc := range loaded {
		if _, ok := seen[npc.ID]; !ok {
			seen[npc.ID] = struct{}{}
			out = append(out, npc)
		}
	}
	return out
}

// SetRoomContext updates a room's NPCs and scene (useful for rooms with custom NPC personalities).
func (d *SceneDirector) SetRoomContext(rc domain.RoomContext) {
	if rc.WorldID == "" {
		rc.WorldID = fallbackStr(rc.Scene.WorldID, domain.DefaultWorldID)
	}
	if rc.Scene.WorldID == "" {
		rc.Scene.WorldID = rc.WorldID
	}
	stateKey := roomSessionKey(rc.RoomID, rc.CharacterID)
	d.mu.Lock()
	d.rooms[stateKey] = rc.Clone()
	d.mu.Unlock()
}

// ResolveCharacterStarTimestamp returns the character's current Star Calendar timestamp, or 0 if unavailable.
// VerifyCharacterOwner verifies that characterID belongs to userSub when ownership metadata is present.
func (d *SceneDirector) VerifyCharacterOwner(ctx context.Context, characterID, userSub string) bool {
	cid := strings.TrimSpace(characterID)
	sub := strings.TrimSpace(userSub)
	if cid == "" || d == nil || d.knowledgeRepo == nil {
		return true
	}
	charCtx, err := d.knowledgeRepo.GetCharacterVisibility(ctx, cid)
	if err != nil || charCtx == nil {
		return true
	}
	owner := strings.TrimSpace(charCtx.UserSub)
	if owner == "" {
		return true
	}
	return owner == sub
}

func (d *SceneDirector) ResolveCharacterStarTimestamp(ctx context.Context, characterID string) int64 {
	if characterID == "" || d.knowledgeRepo == nil {
		return 0
	}
	charCtx, err := d.knowledgeRepo.GetCharacterVisibility(ctx, characterID)
	if err != nil || charCtx == nil {
		return 0
	}
	if charCtx.CurrentStarTimestamp > 0 {
		return charCtx.CurrentStarTimestamp
	}
	if charCtx.CurrentStarTime != nil {
		return charCtx.CurrentStarTime.ToTimestamp()
	}
	return 0
}

// ProjectSidebarNPCs builds the 3-tier sidebar NPC projection (Focus, Nearby, Recently Departed)
// and sanitizes/truncates avatar timelines to effective_star_timestamp <= asOfStarTimestamp.
func (d *SceneDirector) ProjectSidebarNPCs(ctx context.Context, rc domain.RoomContext, asOfStarTimestamp int64) []domain.NPC {
	history := d.loadCausalityHistoryForCharacter(ctx, rc.RoomID, rc.CharacterID, asOfStarTimestamp, 15)
	projected := ProjectSidebarNPCList(rc, history, domain.DefaultFocusNPCsCap)
	viewNPCs := d.ProjectRoomNPCsForViewerAt(ctx, rc.WorldID, rc.CharacterID, projected, asOfStarTimestamp, d.primaryRoomLocale(rc.RoomID))
	return disambiguateDuplicateDisplayNPCs(viewNPCs)
}

// EngageNPC promotes an in-scene Nearby NPC to Focus immediately when selected from the
// collapsed sidebar section or @-mention, persisting state and broadcasting scene.updated.
func (d *SceneDirector) EngageNPC(ctx context.Context, roomID, npcID, characterID string) bool {
	cleanID := strings.TrimSpace(npcID)
	if cleanID == "" {
		return false
	}
	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", characterID)
	rc.CharacterID = strings.TrimSpace(characterID)
	found := false
	for i := range rc.NPCs {
		if rc.NPCs[i].ID == cleanID && rc.NPCs[i].IsPresentInScene() {
			rc.NPCs[i].IsEngaged = true
			rc.NPCs[i].NeglectRounds = 0
			rc.NPCs[i].EngagedOrder = nextNPCEngagedOrder()
			found = true
			break
		}
	}
	if !found {
		return false
	}
	stateKey := roomSessionKey(roomID, rc.CharacterID)
	d.mu.Lock()
	d.rooms[stateKey] = rc.Clone()
	d.mu.Unlock()
	d.persistRoomContext(ctx, rc.Clone(), nil)
	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     rc.CharacterID,
		Scene:           &sceneCopy,
		NPCs:            d.ProjectSidebarNPCs(ctx, rc, sceneCopy.StarTimestamp),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
	return true
}

// ProjectRoomNPCsForViewer strips internal hidden fields and strictly truncates each NPC's
// avatar timeline to effective_star_timestamp <= asOfStarTimestamp (causality isolation).
func (d *SceneDirector) ProjectRoomNPCsForViewer(ctx context.Context, npcs []domain.NPC, asOfStarTimestamp int64) []domain.NPC {
	return d.ProjectRoomNPCsForViewerAt(ctx, domain.DefaultWorldID, "", npcs, asOfStarTimestamp, domain.DefaultLocale)
}

// ProjectRoomNPCsForViewerAt projects <= T witnessed npc_identity and <= T npc_appearance
// timelines for a specific viewer character & locale, strips hidden fields, and truncates
// actor_avatars strictly to effective_star_timestamp <= asOfStarTimestamp.
func (d *SceneDirector) ProjectRoomNPCsForViewerAt(
	ctx context.Context,
	worldID string,
	viewerCharID string,
	npcs []domain.NPC,
	asOfStarTimestamp int64,
	viewerLocale string,
) []domain.NPC {
	if len(npcs) == 0 {
		return nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	ids := make([]string, 0, len(npcs))
	for _, n := range npcs {
		ids = append(ids, n.ID)
	}
	var (
		avatarMap     map[string][]domain.NPCAvatar
		identityMap   map[string][]domain.WorldEntityState
		appearanceMap map[string][]domain.WorldEntityState
		wg            sync.WaitGroup
	)
	if d.avatarRepo != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if loaded, err := d.avatarRepo.ListNPCAvatarsBatch(ctx, ids, -1); err == nil {
				avatarMap = loaded
			}
		}()
	}
	if d.timelineRepo != nil {
		wg.Add(2)
		go func() {
			defer wg.Done()
			identityMap, _ = d.timelineRepo.ListEntityTimelineStates(ctx, worldID, domain.EntityTypeNPCIdentity, ids, asOfStarTimestamp)
		}()
		go func() {
			defer wg.Done()
			appearanceMap, _ = d.timelineRepo.ListEntityTimelineStates(ctx, worldID, domain.EntityTypeNPCAppearance, ids, asOfStarTimestamp)
		}()
	}
	wg.Wait()

	out := make([]domain.NPC, 0, len(npcs))
	for _, npc := range npcs {
		if asOfStarTimestamp > 0 && npc.IsDynamic && npc.DiscoveredStarTimestamp > asOfStarTimestamp {
			continue
		}
		if d.timelineRepo != nil {
			npc.CaptureBaseIdentity()
			ApplyNPCIdentityAndAppearanceProjection(&npc, identityMap[npc.ID], appearanceMap[npc.ID], viewerCharID, viewerLocale)
		}
		timeline := avatarMap[npc.ID]
		if len(timeline) == 0 {
			timeline = npc.Avatars
		}
		out = append(out, domain.SanitizeNPCForViewer(npc, timeline, asOfStarTimestamp))
	}
	return out
}

func (d *SceneDirector) buildUnrevealedNPCMasks(
	ctx context.Context,
	rc domain.RoomContext,
	asOfStarTs int64,
	viewerLocale string,
) []unrevealedNPCMask {
	if len(rc.NPCs) == 0 {
		return nil
	}
	worldID := fallbackStr(strings.TrimSpace(rc.WorldID), domain.DefaultWorldID)
	charID := strings.TrimSpace(rc.CharacterID)
	normLocale := domain.NormalizeLocale(viewerLocale)

	ids := make([]string, 0, len(rc.NPCs))
	rawByID := make(map[string]domain.NPC, len(rc.NPCs))
	for _, n := range rc.NPCs {
		if n.ID == "" {
			continue
		}
		ids = append(ids, n.ID)
		rawByID[n.ID] = n
	}

	projected := disambiguateDuplicateDisplayNPCs(
		d.ProjectRoomNPCsForViewerAt(ctx, worldID, charID, rc.NPCs, asOfStarTs, viewerLocale),
	)
	var identityMap map[string][]domain.WorldEntityState
	if d.timelineRepo != nil && len(ids) > 0 {
		identityMap, _ = d.timelineRepo.ListEntityTimelineStates(ctx, worldID, domain.EntityTypeNPCIdentity, ids, asOfStarTs)
	}

	var masks []unrevealedNPCMask
	for _, proj := range projected {
		if proj.KnownByViewer {
			continue
		}
		raw, ok := rawByID[proj.ID]
		if !ok || !raw.IsDynamic {
			continue
		}
		displayCallout := strings.TrimSpace(proj.Name)
		if v := strings.TrimSpace(proj.Translations[normLocale]); v != "" {
			displayCallout = v
		}
		if displayCallout == "" {
			continue
		}

		hiddenSeen := make(map[string]bool)
		var hiddenNames []string
		addHidden := func(cand string) {
			c := strings.TrimSpace(cand)
			if c == "" {
				return
			}
			cl := strings.ToLower(c)
			if hiddenSeen[cl] {
				return
			}
			if strings.Contains(strings.ToLower(displayCallout), cl) ||
				strings.Contains(strings.ToLower(raw.BaseName), cl) ||
				strings.Contains(strings.ToLower(raw.Name), cl) {
				return
			}
			hiddenSeen[cl] = true
			hiddenNames = append(hiddenNames, c)
		}

		addHidden(raw.TrueName)
		addHidden(raw.TrueCanonicalName)
		if fromPersona := extractHiddenTrueNameFromPersona(raw.PersonaPrompt); fromPersona != "" {
			addHidden(fromPersona)
		}
		for _, st := range identityMap[proj.ID] {
			witnesses := extractStringSliceFromPayload(st.StatePayload, "witness_character_ids")
			if isViewerInWitnesses(charID, witnesses) {
				continue
			}
			addHidden(payloadStrAny(st.StatePayload, "name"))
			addHidden(payloadStrAny(st.StatePayload, "canonical_name"))
			for _, trVal := range extractStringMapFromPayload(st.StatePayload, "translations") {
				addHidden(trVal)
			}
		}
		if len(hiddenNames) == 0 {
			continue
		}
		sort.SliceStable(hiddenNames, func(i, j int) bool {
			return len(hiddenNames[i]) > len(hiddenNames[j])
		})
		masks = append(masks, unrevealedNPCMask{
			NPCID:           proj.ID,
			DisplayCallout:  displayCallout,
			HiddenTrueNames: hiddenNames,
		})
	}
	return masks
}

func (d *SceneDirector) resolveNPCAvatarAt(ctx context.Context, npcID string, starTs int64) string {
	if npcID == "" || d.avatarRepo == nil {
		return ""
	}
	list, err := d.avatarRepo.ListNPCAvatars(ctx, npcID, starTs)
	if err != nil || len(list) == 0 {
		return ""
	}
	url, _ := domain.ResolveNPCAvatarAt(list, starTs)
	return url
}

// SyncCharacterTimeline binds the room's displayed Star Calendar clock to the active character's timeline
// and publishes a scene.updated event without triggering NPC turns.
func (d *SceneDirector) SyncCharacterTimeline(ctx context.Context, roomID, characterID string) domain.SceneSnapshot {
	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", characterID)
	rc.CharacterID = strings.TrimSpace(characterID)
	wp := d.resolveWorldPack(ctx, rc.WorldID)
	if rc.WorldID == "" {
		rc.WorldID = wp.ID
		rc.Scene.WorldID = wp.ID
	}
	if characterID != "" && d.knowledgeRepo != nil {
		if charCtx, err := d.knowledgeRepo.GetCharacterVisibility(ctx, characterID); err == nil && charCtx != nil && charCtx.CurrentStarTime != nil {
			cal := calendarForSceneWithWorld(rc.Scene, wp)
			domain.SyncSceneCalendar(&rc.Scene, *charCtx.CurrentStarTime, cal)
			stateKey := roomSessionKey(roomID, characterID)
			d.mu.Lock()
			d.rooms[stateKey] = rc.Clone()
			d.mu.Unlock()
			if d.roomStateCache != nil {
				_ = d.roomStateCache.PutRoomState(ctx, stateKey, rc.Clone(), 6*time.Hour)
			}
		}
	}
	d.hydrateSceneTimelineForViewer(ctx, &rc, rc.Scene.StarTimestamp, d.primaryRoomLocale(roomID), wp)
	d.applyCharacterScheduleAndLocationFilter(ctx, &rc, nil, wp)
	d.scheduleLocationVisualCheck(ctx, rc, rc.Scene.LocationStatus, "", "", false, wp)
	d.EnsureCharacterAvatarAsync(ctx, roomID, characterID)
	d.BroadcastRoomPresence(ctx, roomID)
	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     characterID,
		Scene:           &sceneCopy,
		NPCs:            d.ProjectSidebarNPCs(ctx, rc, sceneCopy.StarTimestamp),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
	return sceneCopy
}

func (d *SceneDirector) primaryRoomLocale(roomID string) string {
	locales := d.ActiveRoomLocales(context.Background(), roomID)
	for _, loc := range locales {
		if loc != "" {
			return loc
		}
	}
	return "zh-TW"
}

// HydrateSceneForViewer returns a causality-safe copy of SceneSnapshot hydrated for viewerStarTs and viewerLocale.
func (d *SceneDirector) HydrateSceneForViewer(ctx context.Context, scene domain.SceneSnapshot, viewerStarTs int64, viewerLocale string) domain.SceneSnapshot {
	if d.timelineRepo == nil {
		return scene
	}
	rc := domain.RoomContext{
		WorldID: fallbackStr(scene.WorldID, domain.DefaultWorldID),
		Scene:   scene,
	}
	wp := d.resolveWorldPack(ctx, rc.WorldID)
	d.hydrateSceneTimelineForViewer(ctx, &rc, viewerStarTs, viewerLocale, wp)
	return rc.Scene
}

// UpdateScene mutates room/character scene state (location/weather/star_time/calendar/atmosphere),
// updates anchored vs companion NPC presence, persists to TiDB/Redis, broadcasts scene.updated,
// and triggers narrator + NPC reactions.
func (d *SceneDirector) UpdateScene(ctx context.Context, roomID string, next domain.SceneSnapshot, characterID string) ([]domain.Message, error) {
	ctx, _, releaseTurn, ok := d.tryAcquireTurn(ctx, roomID, characterID)
	if !ok {
		return nil, ErrTurnInProgress
	}
	defer releaseTurn()

	ctx, span := directorTracer.Start(ctx, "ws.scene_update", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("scene.weather", next.Weather),
		attribute.String("scene.location", next.Location),
	)

	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, next.WorldID, characterID)
	rc.CharacterID = strings.TrimSpace(characterID)
	wp := d.resolveWorldPack(ctx, fallbackStr(next.WorldID, rc.WorldID))
	if rc.WorldID == "" {
		rc.WorldID = wp.ID
		rc.Scene.WorldID = wp.ID
	}
	originRC := rc.Clone()
	prevLoc := rc.Scene.Location
	prevTimeOfDay := rc.Scene.TimeOfDay
	prevLocationID := rc.Scene.LocationID
	prevStarTs := rc.Scene.StarTimestamp
	if next.TravelMode != "" {
		rc.Scene.TravelMode = next.TravelMode
	}
	locationChanged := (strings.TrimSpace(next.LocationID) != "" && next.LocationID != prevLocationID) ||
		(next.Location != "" && !LocationsMatch(prevLoc, next.Location))
	if locationChanged {
		rc.Scene.LocationID = ""
		rc.Scene.LocationSubtitle = ""
		rc.Scene.LocationSubtitleTranslations = nil
		rc.Scene.LocationTranslations = nil
		rc.Scene.LocationVisualURL = ""
		rc.Scene.LocationStatus = ""
		rc.Scene.LocationStatusLabel = ""
		rc.Scene.LocationSummary = ""
		rc.Scene.MapIcon = ""
		if next.Location != "" {
			rc.Scene.Location = next.Location
		}
		if strings.TrimSpace(next.LocationDescription) != "" && d.timelineRepo != nil {
			if entryLoc, _, err := d.CreateMultiZoneFromDescription(ctx, wp.ID, next.Location, next.LocationDescription, rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ, rc.Scene.StarTimestamp, wp); err == nil && entryLoc != nil {
				rc.Scene.Location = entryLoc.Name
				rc.Scene.LocationID = entryLoc.ID
				rc.Scene.LocationSubtitle = entryLoc.Subtitle
				rc.Scene.LocationSubtitleTranslations = entryLoc.SubtitleTranslations
				rc.Scene.LocationTranslations = entryLoc.Translations
				rc.Scene.MapIcon = entryLoc.MapIcon
				rc.Scene.PosX = entryLoc.CenterX
				rc.Scene.PosY = entryLoc.CenterY
				rc.Scene.PosZ = entryLoc.CenterZ
			}
		} else if d.timelineRepo != nil {
			if destLoc, lErr := d.resolveDestinationLocationWithID(ctx, wp.ID, next.LocationID, next.Location, rc.Scene.RegionID, rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ, rc.Scene.StarTimestamp, wp); lErr == nil && destLoc != nil {
				rc.Scene.Location = destLoc.Name
				rc.Scene.LocationID = destLoc.ID
				rc.Scene.PosX = destLoc.CenterX
				rc.Scene.PosY = destLoc.CenterY
				rc.Scene.PosZ = destLoc.CenterZ
				rc.Scene.LocationSubtitle = destLoc.Subtitle
				rc.Scene.LocationSubtitleTranslations = destLoc.SubtitleTranslations
				rc.Scene.LocationTranslations = destLoc.Translations
				rc.Scene.MapIcon = destLoc.MapIcon
			}
		}
	}
	if next.Atmosphere != "" {
		rc.Scene.Atmosphere = next.Atmosphere
	}

	cal := calendarForSceneWithWorld(rc.Scene, wp)
	if next.CalendarID != "" {
		cal = wp.CalendarByID(next.CalendarID)
	}

	currentST := wp.DefaultStartTime()
	if rc.Scene.StarTime != nil {
		currentST = *rc.Scene.StarTime
	}

	roundReason := "場景環境變化"
	explicitStarTimeOverride := next.StarTime != nil && next.StarTime.Normalize().ToTimestamp() != prevStarTs
	if explicitStarTimeOverride {
		currentST = next.StarTime.Normalize()
	} else if next.TimeOfDay != "" && next.TimeOfDay != rc.Scene.TimeOfDay {
		h, m := domain.TimeOfDayToHourMinute(next.TimeOfDay)
		currentST = currentST.AdvanceToTimeOfDay(h, m, false)
	} else if locationChanged {
		travelMins, camps, heading := d.applyDestinationTravelTime(ctx, originRC, &rc, characterID, next.TravelMode, false, &currentST, wp)
		if travelMins > 0 {
			dirLabel := domain.HeadingDisplayLabel(heading, "zh-TW")
			if camps > 0 {
				roundReason = fmt.Sprintf("順著%s長途跋涉、途中歇腳並於夜幕低垂時紮營過夜，抵達%s", dirLabel, rc.Scene.Location)
			} else {
				roundReason = fmt.Sprintf("順著%s動身前往並抵達%s", dirLabel, rc.Scene.Location)
			}
		} else {
			roundReason = "抵達" + rc.Scene.Location
		}
	}

	domain.SyncSceneCalendar(&rc.Scene, currentST, cal)
	if next.Weather != "" {
		if d.timelineRepo != nil {
			loc, _ := d.timelineRepo.ResolveOrCreateLocation(ctx, wp.ID, rc.Scene.Location, rc.Scene.RegionID, rc.Scene.StarTimestamp, wp)
			wOut := CommitWeatherTransitionWithCausality(ctx, d.timelineRepo, wp, loc, next.Weather, 0, rc.Scene.StarTimestamp, characterID, "")
			if wOut.EstablishedWeather != "" {
				rc.Scene.Weather = wOut.EstablishedWeather
				rc.Scene.WeatherEndsAtStarTimestamp = wOut.EstablishedEndsAt
				rc.Scene.WeatherTranslations = wOut.WeatherTranslations
			} else {
				rc.Scene.Weather = next.Weather
			}
			if wOut.CausalityIntervention {
				roundReason = "天象已於此星歷時段鎖定，世界規則維持既定天候（" + rc.Scene.Weather + "）"
			}
		} else {
			rc.Scene.Weather = next.Weather
		}
	}

	prevNPCs := append([]domain.NPC(nil), rc.NPCs...)
	if next.Location != "" && !LocationsMatch(prevLoc, rc.Scene.Location) {
		rc.LocationHistory = appendLocationHistory(rc.LocationHistory, rc.Scene.Location)
		applyLocationMobilityToNPCs(&rc, prevLoc, rc.Scene.Location, nil)
		if characterID != "" {
			d.LeaveCircle(ctx, roomID, characterID)
		}
	}
	if characterID != "" && prevStarTs > 0 && absInt64(rc.Scene.StarTimestamp-prevStarTs) > coLocatedMaxStarDiffMinutes {
		d.LeaveCircle(ctx, roomID, characterID)
	}

	d.mu.Lock()
	d.rooms[roomSessionKey(roomID, characterID)] = rc.Clone()
	d.mu.Unlock()

	var speaker *domain.PlayerCharacterContext
	if characterID != "" && d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, currentST); err == nil && updated != nil {
			speaker = updated
		}
		_ = d.knowledgeRepo.UpdateCharacterPosition(ctx, characterID, rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ, rc.Scene.LastHeading, rc.Scene.TravelMode)
	}
	d.enrichLocationTranslationsWithWorld(ctx, &rc.Scene, d.ActiveRoomLocales(ctx, roomID), wp)
	if rc.Scene.TimeOfDay != "" && prevTimeOfDay != "" && rc.Scene.TimeOfDay != prevTimeOfDay {
		rels := d.loadNPCRelationshipsMap(ctx, wp.ID, rc.NPCs, speaker)
		if routineDep := ApplyContextualRoutineDepartures(&rc, rc.Scene.StarTimestamp, rels, nil); len(routineDep) > 0 {
			var depNames []string
			for _, dn := range routineDep {
				depNames = append(depNames, dn.DisplayCanonicalName())
			}
			roundReason = fallbackStr(roundReason, "時辰變化") + "（" + strings.Join(depNames, "、") + "離去）"
		}
	}
	d.persistNPCTimelineTransitions(ctx, &rc, prevNPCs, nil, speaker, wp, "")
	d.hydrateSceneTimelineForViewer(ctx, &rc, rc.Scene.StarTimestamp, d.primaryRoomLocale(roomID), wp)
	d.applyCharacterScheduleAndLocationFilter(ctx, &rc, speaker, wp)
	d.scheduleLocationVisualCheck(ctx, rc, rc.Scene.LocationStatus, "", "", false, wp)
	d.persistRoomContext(ctx, rc.Clone(), nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     characterID,
		Scene:           &sceneCopy,
		NPCs:            d.ProjectSidebarNPCs(ctx, rc, sceneCopy.StarTimestamp),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})

	if characterID != "" {
		if rc.Scene.StarTime != nil {
			d.syncCircleStarTime(ctx, roomID, characterID, *rc.Scene.StarTime, wp, roundReason)
		}
		d.BroadcastRoomPresence(ctx, roomID)
	}

	return d.runRoundWithSpeaker(ctx, rc, true, roundReason, speaker)
}

// HandleUserMessage persists the player's message, broadcasts it, and runs a multi-NPC response round.
func (d *SceneDirector) HandleUserMessage(ctx context.Context, roomID, senderID, senderName, content string) ([]domain.Message, error) {
	return d.HandleUserMessageWithLocale(ctx, roomID, senderID, senderName, "", nil, content, domain.DefaultLocale)
}

// HandleUserMessageWithCharacter handles Star Calendar time intent, cognitive isolation,
// async background semantic extraction, causality filtering, and multi-NPC responses.
func (d *SceneDirector) HandleUserMessageWithCharacter(
	ctx context.Context,
	roomID, senderID, senderName, characterID string,
	visibility *domain.VisibilityProfile,
	content string,
) ([]domain.Message, error) {
	return d.HandleUserMessageWithLocale(ctx, roomID, senderID, senderName, characterID, visibility, content, domain.DefaultLocale)
}

// HandleUserMessageWithLocale translates non-English player messages to Canonical English for TiDB storage
// and NPC context, translates for other active room locales in parallel, and runs multi-NPC responses.
func (d *SceneDirector) HandleUserMessageWithLocale(
	ctx context.Context,
	roomID, senderID, senderName, characterID string,
	visibility *domain.VisibilityProfile,
	content string,
	sourceLocale string,
) ([]domain.Message, error) {
	return d.HandleUserMessageWithScene(ctx, roomID, senderID, senderName, characterID, visibility, content, sourceLocale, nil)
}

func (d *SceneDirector) HandleUserMessageWithScene(
	ctx context.Context,
	roomID, senderID, senderName, characterID string,
	visibility *domain.VisibilityProfile,
	content string,
	sourceLocale string,
	stagedScene *domain.SceneSnapshot,
) ([]domain.Message, error) {
	return d.HandleUserMessageWithComposite(ctx, roomID, senderID, senderName, characterID, visibility, content, sourceLocale, stagedScene, nil, false)
}

func (d *SceneDirector) HandleUserMessageWithComposite(
	ctx context.Context,
	roomID, senderID, senderName, characterID string,
	visibility *domain.VisibilityProfile,
	content string,
	sourceLocale string,
	stagedScene *domain.SceneSnapshot,
	segments []domain.ComposerSegment,
	silentMode bool,
) ([]domain.Message, error) {
	ctx, _, releaseTurn, ok := d.tryAcquireTurn(ctx, roomID, characterID)
	if !ok {
		return nil, ErrTurnInProgress
	}
	defer releaseTurn()

	srcLocale := domain.NormalizeLocale(sourceLocale)
	ctx, span := directorTracer.Start(ctx, "ws.user_message", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("chat.character_id", characterID),
		attribute.String("chat.source_locale", srcLocale),
		attribute.Int("chat.content_chars", len([]rune(content))),
	)

	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", characterID)
	rc.CharacterID = strings.TrimSpace(characterID)
	speaker := d.resolveSpeakerContext(ctx, characterID, senderName, visibility)
	worldID := rc.WorldID
	if worldID == "" && speaker != nil && speaker.WorldID != "" {
		worldID = speaker.WorldID
	}
	wp := d.resolveWorldPack(ctx, worldID)
	if rc.WorldID == "" {
		rc.WorldID = wp.ID
		rc.Scene.WorldID = wp.ID
	}

	if senderID == "" {
		senderID = "player-1"
	}
	if senderName == "" {
		senderName = wp.ActorFallbackLabel()
	}
	// Canonical Rule §2.1 & §3.1: self-chosen personal names remain 100% hidden until disclosed to NPCs.
	if speaker != nil && speaker.ID != "" {
		senderName = d.resolvePublicSenderLabel(ctx, rc, speaker, senderName, wp)
	}

	// Bind scene StarTime to the active character's personal timeline if available
	cal := calendarForSceneWithWorld(rc.Scene, wp)
	activeStarTime := wp.DefaultStartTime()
	if rc.Scene.StarTime != nil {
		activeStarTime = rc.Scene.StarTime.Normalize()
	}
	if speaker != nil && speaker.CurrentStarTime != nil {
		activeStarTime = speaker.CurrentStarTime.Normalize()
	}
	domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)
	if d.timelineRepo != nil {
		d.hydrateSceneTimelineForViewer(ctx, &rc, rc.Scene.StarTimestamp, srcLocale, wp)
	}
	d.applyCharacterScheduleAndLocationFilter(ctx, &rc, speaker, wp)

	parsedComposite := ParseCompositeUserInput(content, segments, silentMode, senderName, rc.ActiveNPCs())
	if len(parsedComposite.StorySegments) == 0 && stagedScene == nil {
		// /gm or /silent with no story text: never write /gm to chat_messages or storybook.
		return nil, nil
	}
	effectiveStoryContent := strings.TrimSpace(parsedComposite.CombinedStoryText)
	if effectiveStoryContent == "" {
		effectiveStoryContent = content
	}

	canonicalContent := effectiveStoryContent
	intent := ParseTimeIntent(effectiveStoryContent)

	// Fuzzy time description: save user message, emit confirmation card, and pause narrator/NPC responses!
	if intent.Kind == TimeIntentFuzzy {
		var originalPtr *string
		storedContent := effectiveStoryContent
		if srcLocale != domain.DefaultLocale {
			originalPtr = domain.StrPtr(effectiveStoryContent)
			storedContent = ""
		}
		sceneCopy := rc.Scene
		fuzzyChapter := d.ResolveAndTrackChapter(ctx, rc, speaker, false, wp)
		fuzzyChapterID := ""
		if fuzzyChapter != nil {
			fuzzyChapterID = fuzzyChapter.ID
		}
		userMsg := domain.Message{
			ID:              domain.NewULID(),
			WorldID:         wp.ID,
			RoomID:          roomID,
			ChapterID:       fuzzyChapterID,
			SenderType:      domain.SenderUser,
			EntryType:       domain.EntryTypeDialogue,
			SenderID:        senderID,
			SenderName:      domain.StrPtr(senderName),
			CharacterID:     characterID,
			SourceLocale:    srcLocale,
			Content:         storedContent,
			OriginalContent: originalPtr,
			SceneSnapshot:   &sceneCopy,
			StarTimestamp:   sceneCopy.StarTimestamp,
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		}
		if err := d.repo.SaveMessage(ctx, userMsg); err != nil {
			return nil, err
		}
		d.recordMessageParticipants(ctx, userMsg, rc, speaker, false)
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "message.created",
			RoomID:           roomID,
			MessageID:        userMsg.ID,
			SenderType:       userMsg.SenderType,
			EntryType:        userMsg.EntryType,
			SenderID:         userMsg.SenderID,
			SenderName:       senderName,
			CharacterID:      characterID,
			SourceLocale:     srcLocale,
			Content:          storedContent,
			CanonicalContent: storedContent,
			OriginalContent:  effectiveStoryContent,
			Scene:            &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        userMsg.CreatedAt,
		})
		d.EnsureMessageBackfillAsync(roomID, []string{userMsg.ID}, srcLocale, d.otherActiveRoomLocales(ctx, roomID, srcLocale))

		confirm := buildFuzzyTimeConfirmationWithWorld(characterID, senderID, senderName, effectiveStoryContent, intent.Description, activeStarTime, wp)
		d.mu.Lock()
		d.pending[confirm.PendingID] = pendingTimeTurn{
			RoomID:       roomID,
			SenderID:     senderID,
			SenderName:   senderName,
			UserSub:      userSubFromContext(ctx),
			Speaker:      speaker,
			UserMsg:      userMsg,
			OriginalText: content,
			Confirmation: confirm,
		}
		d.mu.Unlock()

		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "time.advance.confirm_required",
			RoomID:           roomID,
			CharacterID:      characterID,
			Scene:            &sceneCopy,
			TimeConfirmation: &confirm,
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		})
		return nil, nil
	}

	includeNarrator := false
	triggerReason := "玩家發言"
	timeUpdated := false

	prevTurnTimeOfDay := rc.Scene.TimeOfDay
	prevNPCsBeforeMove := append([]domain.NPC(nil), rc.NPCs...)
	companionPreUpgraded := false
	preDepartureNotes := make([]string, 0)
	if (stagedScene != nil && stagedScene.Location != "" && !LocationsMatch(rc.Scene.Location, stagedScene.Location)) ||
		hasSpatialMoveIntentHint(effectiveStoryContent, canonicalContent, wp) {
		var depNotes []string
		var upgraded bool
		upgraded, depNotes = d.applyCompanionAndDepartureCuesBeforeMove(&rc, effectiveStoryContent, canonicalContent, wp)
		if upgraded {
			companionPreUpgraded = true
		}
		preDepartureNotes = append(preDepartureNotes, depNotes...)
	}

	// Apply explicit player-staged scene changes (weather, time jump, time of day, location)
	// atomically alongside this user message so everything is persisted and narrated in one turn.
	if stagedScene != nil {
		stagedChanged := false
		prevLoc := rc.Scene.Location
		prevStagedTs := rc.Scene.StarTimestamp
		prevStagedNPCs := append([]domain.NPC(nil), rc.NPCs...)
		var reasons []string
		stagedOriginRC := rc.Clone()
		stagedLocationChanged := (strings.TrimSpace(stagedScene.LocationID) != "" && stagedScene.LocationID != rc.Scene.LocationID) ||
			(stagedScene.Location != "" && !isOutOfWorldTextWithWorld(stagedScene.Location, wp) && !LocationsMatch(prevLoc, stagedScene.Location))

		if stagedLocationChanged {
			existingStagedLoc := d.resolveExistingLocationOnly(ctx, wp.ID, stagedScene.LocationID, stagedScene.Location, rc.Scene.StarTimestamp)
			if existingStagedLoc != nil {
				if characterID != "" {
					d.LeaveCircle(ctx, roomID, characterID)
				}
				rc.Scene.Location = existingStagedLoc.Name
				rc.Scene.LocationID = existingStagedLoc.ID
				rc.Scene.PosX = existingStagedLoc.CenterX
				rc.Scene.PosY = existingStagedLoc.CenterY
				rc.Scene.PosZ = existingStagedLoc.CenterZ
				rc.Scene.LocationSubtitle = existingStagedLoc.Subtitle
				rc.Scene.LocationSubtitleTranslations = existingStagedLoc.SubtitleTranslations
				rc.Scene.LocationTranslations = existingStagedLoc.Translations
				rc.Scene.MapIcon = existingStagedLoc.MapIcon
				rc.Scene.LocationVisualURL = ""
				rc.Scene.LocationStatus = ""
				rc.Scene.LocationStatusLabel = ""
				rc.Scene.LocationSummary = existingStagedLoc.Description
				if stagedScene.TravelMode != "" {
					rc.Scene.TravelMode = stagedScene.TravelMode
				}
				stagedStarOverride := stagedScene.StarTime != nil && stagedScene.StarTime.Normalize().ToTimestamp() != activeStarTime.ToTimestamp()
				if !stagedStarOverride && (stagedScene.TimeOfDay == "" || stagedScene.TimeOfDay == rc.Scene.TimeOfDay) {
					travelMins, _, _ := d.applyDestinationTravelTime(ctx, stagedOriginRC, &rc, characterID, stagedScene.TravelMode, false, &activeStarTime, wp)
					if travelMins > 0 {
						domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)
						timeUpdated = true
					}
				}
				if characterID != "" && d.knowledgeRepo != nil {
					_ = d.knowledgeRepo.UpdateCharacterPosition(ctx, characterID, rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ, rc.Scene.LastHeading, rc.Scene.TravelMode)
				}
				rc.LocationHistory = appendLocationHistory(rc.LocationHistory, rc.Scene.Location)
				applyLocationMobilityToNPCs(&rc, prevLoc, rc.Scene.Location, nil)
				stagedChanged = true
				includeNarrator = true
				reasons = append(reasons, "前往"+rc.Scene.Location)
			}
		}
		if stagedScene.Atmosphere != "" && !isOutOfWorldTextWithWorld(stagedScene.Atmosphere, wp) {
			rc.Scene.Atmosphere = stagedScene.Atmosphere
		}
		if stagedScene.StarTime != nil {
			nextST := stagedScene.StarTime.Normalize()
			if nextST.ToTimestamp() != activeStarTime.ToTimestamp() {
				activeStarTime = nextST
				domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)
				timeUpdated = true
				stagedChanged = true
				includeNarrator = true
				reasons = append(reasons, "時間推進")
			}
		} else if stagedScene.TimeOfDay != "" && stagedScene.TimeOfDay != rc.Scene.TimeOfDay {
			h, m := domain.TimeOfDayToHourMinute(stagedScene.TimeOfDay)
			activeStarTime = activeStarTime.AdvanceToTimeOfDay(h, m, false)
			domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)
			timeUpdated = true
			stagedChanged = true
			includeNarrator = true
			reasons = append(reasons, "時辰轉為"+stagedScene.TimeOfDay)
		}
		if stagedScene.Weather != "" && !isOutOfWorldTextWithWorld(stagedScene.Weather, wp) && stagedScene.Weather != rc.Scene.Weather {
			if d.timelineRepo != nil {
				loc, _ := d.timelineRepo.ResolveOrCreateLocation(ctx, wp.ID, rc.Scene.Location, rc.Scene.RegionID, rc.Scene.StarTimestamp, wp)
				wOut := CommitWeatherTransitionWithCausality(ctx, d.timelineRepo, wp, loc, stagedScene.Weather, 0, rc.Scene.StarTimestamp, characterID, "")
				if wOut.EstablishedWeather != "" {
					rc.Scene.Weather = wOut.EstablishedWeather
					rc.Scene.WeatherEndsAtStarTimestamp = wOut.EstablishedEndsAt
					rc.Scene.WeatherTranslations = wOut.WeatherTranslations
				} else {
					rc.Scene.Weather = stagedScene.Weather
				}
				if wOut.CausalityIntervention {
					reasons = append(reasons, "天象鎖定維持"+rc.Scene.Weather)
				} else {
					reasons = append(reasons, "天候轉為"+rc.Scene.Weather)
				}
			} else {
				rc.Scene.Weather = stagedScene.Weather
				reasons = append(reasons, "天候轉為"+rc.Scene.Weather)
			}
			stagedChanged = true
			includeNarrator = true
		}

		if stagedChanged {
			if len(reasons) > 0 {
				triggerReason = strings.Join(reasons, "、")
			}
			if timeUpdated && characterID != "" && absInt64(rc.Scene.StarTimestamp-prevStagedTs) > coLocatedMaxStarDiffMinutes {
				d.LeaveCircle(ctx, roomID, characterID)
			}
			if timeUpdated && characterID != "" && d.knowledgeRepo != nil {
				if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, activeStarTime); err == nil && updated != nil {
					speaker = updated
				}
			}
			d.enrichLocationTranslationsWithWorld(ctx, &rc.Scene, d.ActiveRoomLocales(ctx, roomID), wp)
			d.persistNPCTimelineTransitions(ctx, &rc, prevStagedNPCs, nil, speaker, wp, "")
			d.hydrateSceneTimelineForViewer(ctx, &rc, rc.Scene.StarTimestamp, d.primaryRoomLocale(roomID), wp)
			d.applyCharacterScheduleAndLocationFilter(ctx, &rc, speaker, wp)
			d.scheduleLocationVisualCheck(ctx, rc, rc.Scene.LocationStatus, "", "", false, wp)
			d.mu.Lock()
			d.rooms[roomSessionKey(roomID, characterID)] = rc.Clone()
			d.mu.Unlock()
			d.persistRoomContext(ctx, rc.Clone(), nil)
			stagedCopy := rc.Scene
			_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
				Type:            "scene.updated",
				RoomID:          roomID,
				CharacterID:     characterID,
				Scene:           &stagedCopy,
				NPCs:            d.ProjectSidebarNPCs(ctx, rc, stagedCopy.StarTimestamp),
				LocationHistory: append([]string(nil), rc.LocationHistory...),
				TransitionReason: triggerReason,
				CreatedAt:       time.Now().UTC().Format(time.RFC3339),
			})
		}
	}

	if intent.Kind != TimeIntentNone && !timeUpdated {
		prevIntentTs := rc.Scene.StarTimestamp
		nextStarTime, majorShift := ApplyTimeIntent(activeStarTime, intent)
		activeStarTime = nextStarTime
		domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)
		includeNarrator = majorShift
		triggerReason = intent.Description
		timeUpdated = true
		if characterID != "" && (majorShift || absInt64(rc.Scene.StarTimestamp-prevIntentTs) > coLocatedMaxStarDiffMinutes) {
			d.LeaveCircle(ctx, roomID, characterID)
		}

		if characterID != "" && d.knowledgeRepo != nil {
			if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, activeStarTime); err == nil && updated != nil {
				speaker = updated
			}
		}
	}

	spatialTravel := d.processNarrativeSpatialTravel(ctx, &rc, speaker, effectiveStoryContent, intent, wp, false)
	if spatialTravel.Moved || spatialTravel.TimeUpdated {
		includeNarrator = true
		if spatialTravel.TimeUpdated {
			timeUpdated = true
			if characterID != "" && d.knowledgeRepo != nil && rc.Scene.StarTime != nil {
				if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, *rc.Scene.StarTime); err == nil && updated != nil {
					speaker = updated
				}
			}
		}
		if spatialTravel.Moved {
			d.LeaveCircle(ctx, roomID, characterID)
			triggerReason = "長途跋涉抵達" + rc.Scene.Location
		}
		if spatialTravel.NarrativeHint != "" {
			triggerReason = spatialTravel.NarrativeHint
		}
	}

	beforeEngaged := engagedNPCIDSet(rc)

	// Promote any @-mentioned or directly addressed Nearby NPC into Focus before Layer 2 runs
	promotedNearby := PromoteAddressedNearbyNPCs(&rc, effectiveStoryContent, canonicalContent, wp)
	recentHistory := d.loadCausalityHistoryForCharacter(ctx, rc.RoomID, characterID, rc.Scene.StarTimestamp, 15)
	focusForLayer2 := FocusNPCsFromRoster(rc, recentHistory, nil, domain.DefaultFocusNPCsCap)

	// Layer 2 pre-filter: zero-cost rule fast-path -> Gemini Decision 2 -> transition/spawn extraction if needed
	hasPassive := false
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && !npc.CanRespondInRound() {
			hasPassive = true
			break
		}
	}
	transInput := effectiveStoryContent
	if !ShouldEvaluateSceneTransitionWithWorld(transInput, hasPassive, wp) && canonicalContent != effectiveStoryContent {
		transInput = canonicalContent
	}
	hasTransitionClue := ShouldEvaluateSceneTransitionWithWorld(transInput, hasPassive, wp)

	var (
		fastPlan *ChoreographyPlan
		decision *DecisionResult
	)
	if parsedComposite.ForceSilent || (ShouldAutoSilenceComposite(rc, parsedComposite, wp) && !includeNarrator && !hasTransitionClue) {
		fastPlan = buildNoReplyChoreographyPlan(rc)
	} else if fp, ok := tryRuleFastPath(rc, effectiveStoryContent, canonicalContent, includeNarrator, nil, hasTransitionClue, wp); ok && len(parsedComposite.GMDirectives) == 0 {
		fastPlan = fp
	} else if dc := d.getDecisionClassifier(); dc != nil {
		histForDec := recentHistory
		if len(histForDec) > 6 {
			histForDec = histForDec[len(histForDec)-6:]
		}
		dCtx, dCancel := context.WithTimeout(ctx, 2500*time.Millisecond)
		res, err := dc.ClassifyRound(dCtx, DecisionRequest{
			Room:             rc,
			UserContent:      effectiveStoryContent,
			CanonicalContent: canonicalContent,
			History:          histForDec,
			PresentNPCs:      focusForLayer2,
			WorldPack:        wp,
		})
		dCancel()
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("director.decision_classifier_fallback", "room_id", rc.RoomID, "error", err.Error())
			}
		} else {
			decision = res
		}
	}

	prevNPCsSnapshot := prevNPCsBeforeMove
	if !companionPreUpgraded && len(preDepartureNotes) == 0 {
		prevNPCsSnapshot = append([]domain.NPC(nil), rc.NPCs...)
	}
	prevWeather := rc.Scene.Weather
	var (
		sceneChanged    bool
		npcChanged      bool
		transReason     string
		newlySpawned    []domain.NPC
		respondingNames []string
	)
	if promotedNearby || companionPreUpgraded || len(preDepartureNotes) > 0 {
		npcChanged = true
	}
	var (
		transDelta      *SceneTransitionDelta
		worldNPCs       []domain.NPC
		inCooldown      bool
	)
	if fastPlan == nil {
		forceTrans := decision != nil && (decision.NeedsDetailExtract || decision.IsSceneTransition || decision.HasNewNPCMention)
		if !spatialTravel.Moved && (hasTransitionClue || forceTrans || isWaitingForReplyMessage(transInput)) {
			transDelta, worldNPCs, inCooldown = d.evaluateSceneTransitionDeltaOnlyWithForce(ctx, &rc, transInput, canonicalContent, forceTrans, wp)
		}
	}
	if worldNPCs == nil {
		worldNPCs = d.listWorldNPCsForScene(ctx, wp.ID)
	}
	tIntent := ParseTravelDistanceIntent(effectiveStoryContent, wp)
	npcDrafts, sceneDraft := d.detectPendingCreationDrafts(ctx, rc, speaker, effectiveStoryContent, stagedScene, parsedComposite, &tIntent, intent, transDelta, worldNPCs, wp, srcLocale)
	if len(npcDrafts) > 0 || sceneDraft != nil {
		hasUnresolvedCoop := false
		for _, nd := range npcDrafts {
			if nd.CoopSegmentSpeaker != "" {
				hasUnresolvedCoop = true
				break
			}
		}
		userMsgsSaved := false
		if !hasUnresolvedCoop {
			if err := d.saveCompositeUserSegmentsAndBroadcast(ctx, &rc, speaker, senderID, senderName, srcLocale, canonicalContent, parsedComposite, timeUpdated, cal, wp); err != nil {
				return nil, err
			}
			userMsgsSaved = true
		}
		var steps []string
		if len(npcDrafts) > 0 {
			steps = append(steps, "npc")
		}
		if sceneDraft != nil {
			steps = append(steps, "scene")
		}
		pendingID := "cre-" + strings.ToLower(domain.NewULID())
		conf := domain.CreationPromptConfirmation{
			PendingID:    pendingID,
			CharacterID:  characterID,
			OriginalText: content,
			TotalSteps:   len(steps),
			Steps:        steps,
			NPCDrafts:    npcDrafts,
			SceneDraft:   sceneDraft,
			Reason:       "劇情中出現新人物或新地點，請確認是否建立",
		}
		d.mu.Lock()
		if d.pendingCreations == nil {
			d.pendingCreations = make(map[string]pendingCreationTurn)
		}
		d.pendingCreations[pendingID] = pendingCreationTurn{
			PendingID:             pendingID,
			RoomID:                roomID,
			CharacterID:           characterID,
			SenderID:              senderID,
			SenderName:            senderName,
			UserSub:               userSubFromContext(ctx),
			Speaker:               speaker,
			OriginalContent:       content,
			EffectiveStoryContent: effectiveStoryContent,
			CanonicalContent:      canonicalContent,
			SourceLocale:          srcLocale,
			StagedScene:           stagedScene,
			ParsedComposite:       parsedComposite,
			TimeUpdated:           timeUpdated,
			TriggerReason:         triggerReason,
			IncludeNarrator:       includeNarrator,
			PrevNPCsSnapshot:      prevNPCsSnapshot,
			DetectedDelta:         transDelta,
			SpatialTravelIntent:   &tIntent,
			Confirmation:          conf,
			UserMsgsSaved:         userMsgsSaved,
		}
		d.mu.Unlock()
		sceneCopy := rc.Scene
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:                 "creation.prompt_required",
			RoomID:               roomID,
			CharacterID:          characterID,
			Scene:                &sceneCopy,
			CreationConfirmation: &conf,
			CreatedAt:            time.Now().UTC().Format(time.RFC3339),
		})
		return nil, nil
	}

	if transDelta != nil {
		cleanDelta := *transDelta
		cleanDelta.SpawnedNPCs = nil
		if cleanDelta.Location != "" && d.resolveExistingLocationOnly(ctx, wp.ID, "", cleanDelta.Location, rc.Scene.StarTimestamp) == nil {
			cleanDelta.Location = ""
			if cleanDelta.Weather == "" && cleanDelta.TimeOfDay == "" && cleanDelta.Atmosphere == "" {
				cleanDelta.IsTransition = false
			}
		}
		evalSceneChanged, _, evalNPCChanged := ApplySceneTransitionToRoomWithWorldAndRoster(&rc, &cleanDelta, transInput, rc.Scene.StarTimestamp, cal, !timeUpdated, worldNPCs, wp)
		sceneChanged = sceneChanged || evalSceneChanged
		npcChanged = npcChanged || evalNPCChanged
		if evalSceneChanged && !inCooldown {
			d.mu.Lock()
			d.lastAutoTransition[rc.RoomID] = time.Now()
			d.mu.Unlock()
			transReason = fallbackStr(cleanDelta.Reason, "場景環境隨劇情變化")
		}
		respondingNames = cleanDelta.RespondingNPCNames
	} else if inCooldown {
		if markEngagedNPCsWithWorld(&rc, transInput, nil, wp) {
			npcChanged = true
		}
	}
	if spatialTravel.Moved {
		sceneChanged = true
		d.hydrateSceneTimelineForViewer(ctx, &rc, rc.Scene.StarTimestamp, d.primaryRoomLocale(roomID), wp)
		d.applyCharacterScheduleAndLocationFilter(ctx, &rc, speaker, wp)
		d.scheduleLocationVisualCheck(ctx, rc, rc.Scene.LocationStatus, "", "", false, wp)
		d.persistRoomContext(ctx, rc.Clone(), nil)
		movedCopy := rc.Scene
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "scene.updated",
			RoomID:           roomID,
			CharacterID:      characterID,
			Scene:            &movedCopy,
			NPCs:             d.ProjectSidebarNPCs(ctx, rc, movedCopy.StarTimestamp),
			LocationHistory:  append([]string(nil), rc.LocationHistory...),
			TransitionReason: triggerReason,
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		})
	}
	if sceneChanged || len(newlySpawned) > 0 {
		includeNarrator = true
		if transReason != "" {
			triggerReason = transReason
		}
		if sceneChanged && characterID != "" && d.knowledgeRepo != nil && rc.Scene.StarTime != nil && !timeUpdated {
			if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, *rc.Scene.StarTime); err == nil && updated != nil {
				speaker = updated
			}
		}
	}
	if sceneChanged && d.timelineRepo != nil && rc.Scene.Weather != "" && rc.Scene.Weather != prevWeather {
		loc, _ := d.timelineRepo.ResolveOrCreateLocation(ctx, wp.ID, rc.Scene.Location, rc.Scene.RegionID, rc.Scene.StarTimestamp, wp)
		reqDur := parseWeatherDurationHint(content + " " + canonicalContent)
		wOut := CommitWeatherTransitionWithCausality(ctx, d.timelineRepo, wp, loc, rc.Scene.Weather, reqDur, rc.Scene.StarTimestamp, characterID, "")
		if wOut.EstablishedWeather != "" {
			rc.Scene.Weather = wOut.EstablishedWeather
			rc.Scene.WeatherEndsAtStarTimestamp = wOut.EstablishedEndsAt
			rc.Scene.WeatherTranslations = wOut.WeatherTranslations
		}
		if wOut.CausalityIntervention {
			includeNarrator = true
			transReason = "天候早已在既定時間線中鎖定，維持" + rc.Scene.Weather
			triggerReason = transReason
		}
	}
	newlyEngaged := newlyEngagedNPCIDs(rc, beforeEngaged)

	// Priority 2 Star Calendar progression: Gemini Decision 2 estimated_elapsed_bucket (when no explicit jump ran)
	decisionElapsedApplied := false
	if !timeUpdated && decision != nil {
		if mins := decision.ElapsedBucket.Minutes(); mins > 0 {
			baseST := activeStarTime
			if rc.Scene.StarTime != nil {
				baseST = rc.Scene.StarTime.Normalize()
			}
			nextST := baseST.Advance(0, 0, 0, mins)
			domain.SyncSceneCalendar(&rc.Scene, nextST, cal)
			rc.MessageCountSinceTick = 0
			timeUpdated = true
			decisionElapsedApplied = true
			if transReason == "" {
				transReason = fmt.Sprintf("互動自然推進 %d 分鐘", mins)
			}
			if characterID != "" && d.knowledgeRepo != nil {
				if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, nextST); err == nil && updated != nil {
					speaker = updated
				}
			}
		}
	}

	// Contextual routine departure when TimeOfDay shifts, and 5-round neglect departure (excluding pure narrator turns)
	relsMap := d.loadNPCRelationshipsMap(ctx, wp.ID, rc.NPCs, speaker)
	interactedIDs := collectTurnInteractedNPCIDs(rc, newlyEngaged, newlySpawned, respondingNames, parsedComposite.StorySegments, effectiveStoryContent, canonicalContent, wp)
	var departureFactNotes []string
	departureFactNotes = append(departureFactNotes, preDepartureNotes...)
	if rc.Scene.TimeOfDay != "" && prevTurnTimeOfDay != "" && rc.Scene.TimeOfDay != prevTurnTimeOfDay {
		if routineDep := ApplyContextualRoutineDepartures(&rc, rc.Scene.StarTimestamp, relsMap, interactedIDs); len(routineDep) > 0 {
			npcChanged = true
			includeNarrator = true
			for _, dn := range routineDep {
				departureFactNotes = append(departureFactNotes, fmt.Sprintf(
					"Contextual Departure (MUST narrate naturally in 1 brief sentence, zero system jargon): As %s settles over %s, %s finishes up and departs from the scene.",
					rc.Scene.TimeOfDay, fallbackStr(rc.Scene.Location, "this place"), dn.DisplayCanonicalName(),
				))
			}
		}
	}
	isPureNarratorTurn := isPureNarratorCompositeTurn(parsedComposite, fastPlan, decision)
	if neglectDep := EvaluateTransientNeglectDepartures(&rc, isPureNarratorTurn, interactedIDs, relsMap, rc.Scene.StarTimestamp); len(neglectDep) > 0 {
		npcChanged = true
		includeNarrator = true
		if fastPlan != nil && fastPlan.RoundMode == RoundModeNoReply {
			fastPlan = nil
		}
		if decision != nil && decision.RoundMode == RoundModeNoReply {
			decision.RoundMode = RoundModeNarratorOnly
			decision.IncludeNarrator = true
		}
		for _, dn := range neglectDep {
			departureFactNotes = append(departureFactNotes, fmt.Sprintf(
				"Contextual Departure (MUST narrate naturally in 1 brief sentence, zero system jargon): Left unnoticed for several exchanges, %s loses interest and quietly leaves %s.",
				dn.DisplayCanonicalName(), fallbackStr(rc.Scene.Location, "this place"),
			))
		}
	}
	if explicitDepNotes := collectExplicitDepartureFactNotes(prevNPCsSnapshot, rc); len(explicitDepNotes) > 0 {
		includeNarrator = true
		if fastPlan != nil && fastPlan.RoundMode == RoundModeNoReply {
			fastPlan = nil
		}
		if decision != nil && decision.RoundMode == RoundModeNoReply {
			decision.RoundMode = RoundModeNarratorOnly
			decision.IncludeNarrator = true
		}
		departureFactNotes = append(departureFactNotes, explicitDepNotes...)
	}

	if sceneChanged || npcChanged || len(newlySpawned) > 0 {
		if len(newlySpawned) > 0 {
			failedIDs := d.persistRoomContextInPlace(ctx, &rc, newlySpawned)
			if len(failedIDs) > 0 {
				var survived []domain.NPC
				for _, sp := range newlySpawned {
					if _, failed := failedIDs[sp.ID]; !failed {
						survived = append(survived, sp)
					}
				}
				newlySpawned = survived
			}
		}
		if len(newlySpawned) > 0 {
			d.seedInitialRelationshipsForSpawnedNPCs(ctx, wp, rc.RoomID, newlySpawned, speaker, rc.Scene.StarTime, rc.Scene.StarTimestamp)
		}
		if blocked, notes := d.persistNPCTimelineTransitions(ctx, &rc, prevNPCsSnapshot, newlySpawned, speaker, wp, ""); blocked && len(notes) > 0 {
			includeNarrator = true
			if transReason == "" {
				transReason = notes[0]
			}
		}
	}
	// Persist updated NeglectRounds / EngagedOrder in session cache even on turns without sceneChanged
	if !isPureNarratorTurn && len(rc.NPCs) > 0 {
		sessKey := roomSessionKey(roomID, characterID)
		d.mu.Lock()
		d.rooms[sessKey] = rc.Clone()
		d.mu.Unlock()
		if d.roomStateCache != nil {
			_ = d.roomStateCache.PutRoomState(ctx, sessKey, rc.Clone(), 6*time.Hour)
		}
	}

	if errandNotes, errandChanged := d.ResolveDueCompanionErrands(ctx, &rc, speaker, wp); errandChanged || len(errandNotes) > 0 {
		if errandChanged {
			npcChanged = true
		}
		if len(errandNotes) > 0 {
			departureFactNotes = append(departureFactNotes, errandNotes...)
			includeNarrator = true
			if fastPlan != nil && fastPlan.RoundMode == RoundModeNoReply {
				fastPlan = nil
			}
			if decision != nil && decision.RoundMode == RoundModeNoReply {
				decision.RoundMode = RoundModeNarratorOnly
				decision.IncludeNarrator = true
			}
		}
	}
	if dispatchNote, dispatched := d.MaybeDispatchCompanionErrandFromMessage(ctx, &rc, speaker, effectiveStoryContent, canonicalContent, wp); dispatched {
		npcChanged = true
		includeNarrator = true
		departureFactNotes = append(departureFactNotes, dispatchNote)
		if fastPlan != nil && fastPlan.RoundMode == RoundModeNoReply {
			fastPlan = nil
		}
		if decision != nil && decision.RoundMode == RoundModeNoReply {
			decision.RoundMode = RoundModeNarratorOnly
			decision.IncludeNarrator = true
		}
	}

	if timeUpdated || sceneChanged || npcChanged {
		d.applyCharacterScheduleAndLocationFilter(ctx, &rc, speaker, wp)
		d.enrichLocationTranslationsWithWorld(ctx, &rc.Scene, d.ActiveRoomLocales(ctx, roomID), wp)
		d.mu.Lock()
		d.rooms[roomSessionKey(roomID, characterID)] = rc.Clone()
		d.mu.Unlock()
		d.persistRoomContextInPlace(ctx, &rc, nil)
		if len(newlySpawned) > 0 && speaker != nil && speaker.ID != "" {
			d.scheduleAnomalyBackstoryGeneration(ctx, rc, newlySpawned, wp)
		}

		updatedScene := rc.Scene
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "scene.updated",
			RoomID:           roomID,
			CharacterID:      characterID,
			Scene:            &updatedScene,
			NPCs:             d.ProjectSidebarNPCs(ctx, rc, updatedScene.StarTimestamp),
			LocationHistory:  append([]string(nil), rc.LocationHistory...),
			TransitionReason: transReason,
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		})
	}

	// Match any co-op NPC speakers against projected (numbered) room NPCs (never auto-spawn)
	projectedActive := disambiguateDuplicateDisplayNPCs(
		d.ProjectRoomNPCsForViewerAt(ctx, rc.WorldID, rc.CharacterID, rc.ActiveNPCs(), rc.Scene.StarTimestamp, srcLocale),
	)
	for i := range parsedComposite.StorySegments {
		seg := &parsedComposite.StorySegments[i]
		if seg.Kind != SegmentKindNPC || seg.SpeakerID != "" {
			continue
		}
		if spID, spName := resolveCoopNPCSpeaker("", seg.SpeakerName, projectedActive); spID != "" {
			seg.SpeakerID = spID
			seg.SpeakerName = spName
		}
	}

	// If no async LLM completer is attached, fall back to deterministic regex self-disclosure extraction
	if d.completer == nil {
		recorded := d.recordSelfDisclosuresWithWorld(ctx, rc, speaker, senderName, effectiveStoryContent, activeStarTime, wp)
		if !recorded && canonicalContent != effectiveStoryContent {
			d.recordSelfDisclosuresWithWorld(ctx, rc, speaker, senderName, canonicalContent, activeStarTime, wp)
		}
	}

	sceneCopy := rc.Scene
	activeChapter := d.ResolveAndTrackChapter(ctx, rc, speaker, false, wp)
	activeChapterID := ""
	if activeChapter != nil {
		activeChapterID = activeChapter.ID
	}

	var speakerAvatarURL string
	if characterID != "" && d.avatarRepo != nil {
		if list, err := d.avatarRepo.ListActorAvatars(ctx, domain.ActorTypeCharacter, characterID, sceneCopy.StarTimestamp); err == nil {
			speakerAvatarURL, _ = domain.ResolveAvatarAt(list, sceneCopy.StarTimestamp)
		}
	}

	var (
		savedMsgs      []domain.Message
		backfillMsgIDs []string
		lastUserMsg    *domain.Message
		ticked         bool
		coopCoWritten  []string
	)
	segsToSave := parsedComposite.StorySegments
	if len(segsToSave) == 0 && strings.TrimSpace(effectiveStoryContent) != "" {
		segsToSave = []domain.ComposerSegment{{Kind: SegmentKindMe, Content: effectiveStoryContent}}
	}

	for _, seg := range segsToSave {
		segOrig := strings.TrimSpace(seg.Content)
		if segOrig == "" {
			continue
		}
		storedContent := segOrig
		var segOrigPtr *string
		if srcLocale != domain.DefaultLocale {
			segOrigPtr = domain.StrPtr(segOrig)
			storedContent = ""
		}

		msgSenderType := domain.SenderUser
		msgEntryType := domain.EntryTypeDialogue
		msgBeatType := ""
		msgSenderID := senderID
		msgSenderName := senderName
		var msgAvatarPtr *string
		msgAvatarURL := speakerAvatarURL

		switch seg.Kind {
		case SegmentKindNarrator:
			msgSenderType = domain.SenderNarrator
			msgEntryType = domain.EntryTypeNarration
			msgBeatType = domain.BeatNarrator
			msgSenderID = "narrator"
			msgSenderName = "場景旁白"
			msgAvatarURL = ""
		case SegmentKindAction:
			msgSenderType = domain.SenderUser
			msgEntryType = domain.EntryTypeAction
			msgBeatType = domain.BeatActionOnly
		case SegmentKindNPC:
			msgSenderType = domain.SenderNPC
			msgEntryType = domain.EntryTypeDialogue
			msgBeatType = domain.BeatDialogue
			msgSenderID = fallbackStr(seg.SpeakerID, "npc-coop-"+strings.ToLower(domain.NewULID()))
			msgSenderName = fallbackStr(seg.SpeakerName, "旅人")
			var isCoopCreature bool
			for _, candidate := range rc.NPCs {
				if candidate.ID == msgSenderID && !candidate.CanSpeakDialogue() {
					isCoopCreature = true
					break
				}
			}
			if isCoopCreature || isWrappedActionLine(segOrig) {
				msgEntryType = domain.EntryTypeAction
				msgBeatType = domain.BeatActionOnly
				strippedOrig := StripWrappingAsterisks(segOrig)
				if isCoopCreature {
					strippedOrig = strings.TrimSpace(strings.Trim(strippedOrig, "「」\"'“”"))
					strippedOrig = StripWrappingAsterisks(strippedOrig)
				}
				if strippedOrig != "" {
					segOrig = strippedOrig
					if srcLocale != domain.DefaultLocale {
						segOrigPtr = domain.StrPtr(segOrig)
					} else {
						storedContent = segOrig
					}
				}
			}
			msgAvatarURL = d.resolveNPCAvatarAt(ctx, msgSenderID, sceneCopy.StarTimestamp)
			coopCoWritten = append(coopCoWritten, msgSenderName)
		default:
			msgSenderType = domain.SenderUser
			msgEntryType = domain.EntryTypeDialogue
		}
		if msgAvatarURL != "" {
			msgAvatarPtr = domain.StrPtr(msgAvatarURL)
		}

		msg := domain.Message{
			ID:              domain.NewULID(),
			WorldID:         wp.ID,
			RoomID:          roomID,
			ChapterID:       activeChapterID,
			SenderType:      msgSenderType,
			EntryType:       msgEntryType,
			BeatType:        msgBeatType,
			SenderID:        msgSenderID,
			SenderName:      domain.StrPtr(msgSenderName),
			CharacterID:     characterID,
			SourceLocale:    srcLocale,
			Content:         storedContent,
			OriginalContent: segOrigPtr,
			SenderAvatarURL: msgAvatarPtr,
			SceneSnapshot:   &sceneCopy,
			StarTimestamp:   sceneCopy.StarTimestamp,
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		}
		if err := d.repo.SaveMessage(ctx, msg); err != nil {
			return nil, err
		}
		savedMsgs = append(savedMsgs, msg)
		backfillMsgIDs = append(backfillMsgIDs, msg.ID)
		if msgSenderType == domain.SenderUser {
			cp := msg
			lastUserMsg = &cp
		}
		d.recordMessageParticipants(ctx, msg, rc, speaker, false)
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:             "message.created",
			RoomID:           roomID,
			MessageID:        msg.ID,
			SenderType:       msg.SenderType,
			EntryType:        msg.EntryType,
			BeatType:         msg.BeatType,
			SenderID:         msg.SenderID,
			SenderName:       msgSenderName,
			SenderAvatarURL:  msgAvatarURL,
			CharacterID:      characterID,
			SourceLocale:     srcLocale,
			Content:          storedContent,
			CanonicalContent: storedContent,
			OriginalContent:  segOrig,
			Scene:            &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        msg.CreatedAt,
		})
	}
	if len(backfillMsgIDs) > 0 {
		d.EnsureMessageBackfillAsync(roomID, backfillMsgIDs, srcLocale, d.otherActiveRoomLocales(ctx, roomID, srcLocale))
	}

	if len(savedMsgs) > 0 {
		speaker, ticked = d.incrementConversationTickWithWorld(ctx, &rc, speaker, cal, timeUpdated, wp)
		targetForExtract := savedMsgs[len(savedMsgs)-1]
		if lastUserMsg != nil {
			targetForExtract = *lastUserMsg
		}
		targetForExtract.Content = canonicalContent
		d.scheduleBackgroundExtraction(ctx, rc, targetForExtract, speaker)
	}

	if characterID != "" && (timeUpdated || ticked) && rc.Scene.StarTime != nil {
		d.syncCircleStarTime(ctx, roomID, characterID, *rc.Scene.StarTime, wp, triggerReason)
	}
	if characterID != "" && (timeUpdated || ticked || sceneChanged) {
		d.BroadcastRoomPresence(ctx, roomID)
	}

	_, circleMembers := d.getCircleMembers(roomID, characterID)
	if len(circleMembers) >= 2 && len(savedMsgs) > 0 {
		for _, sm := range savedMsgs {
			origText := sm.Content
			if sm.OriginalContent != nil && *sm.OriginalContent != "" {
				origText = *sm.OriginalContent
			}
			d.mirrorCircleUserMessageToPeers(ctx, roomID, characterID, sm, sm.Content, origText, srcLocale, nil, circleMembers, wp)
		}
		if !isExplicitlyAddressingNPC(rc, effectiveStoryContent, canonicalContent) && !sceneChanged && !includeNarrator {
			// In a multi-player circle, NPCs default to silent_observe unless directly addressed or scene changes.
			d.scheduleRoundAvatarCheckWithWorld(ctx, rc, effectiveStoryContent, canonicalContent, nil, wp)
			return savedMsgs, nil
		}
	}

	var extraNotes []string
	if len(departureFactNotes) > 0 {
		extraNotes = append(extraNotes, departureFactNotes...)
	}
	if len(coopCoWritten) > 0 {
		extraNotes = append(extraNotes, fmt.Sprintf(
			"Player co-wrote established lines/actions in this turn for: %s. Treat those as already-performed scene events and do NOT repeat, contradict, or add redundant inner thoughts for them.",
			strings.Join(coopCoWritten, ", "),
		))
	}
	roundCtx := WithTurnTargetLocale(ctx, srcLocale)
	if len(parsedComposite.GMDirectives) > 0 || len(extraNotes) > 0 {
		roundCtx = WithTurnGuidance(roundCtx, TurnGuidance{
			GMDirectives: parsedComposite.GMDirectives,
			ExtraNotes:   extraNotes,
		})
	}

	generated, runErr := d.runRoundWithChoreography(roundCtx, rc, includeNarrator, triggerReason, speaker, newlyEngaged, effectiveStoryContent, canonicalContent, respondingNames, fastPlan, decision, decisionElapsedApplied || timeUpdated)
	if runErr == nil && len(circleMembers) >= 2 && len(generated) > 0 {
		d.mirrorGeneratedMessagesToCirclePeers(ctx, roomID, characterID, generated, circleMembers, wp)
	}
	return generated, runErr
}

func (d *SceneDirector) scheduleBackgroundExtraction(
	ctx context.Context,
	rc domain.RoomContext,
	userMsg domain.Message,
	speaker *domain.PlayerCharacterContext,
) {
	if d.completer == nil || d.knowledgeRepo == nil || speaker == nil || speaker.ID == "" || ShouldSkipExtraction(userMsg.Content) {
		return
	}
	extractCtx := context.WithoutCancel(ctx)
	speakerCopy := speaker.Clone()
	rcCopy := rc
	if len(rc.NPCs) > 0 {
		rcCopy.NPCs = append([]domain.NPC(nil), rc.NPCs...)
	}
	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		timeoutCtx, cancel := context.WithTimeout(extractCtx, d.effectiveLLMTimeout(20*time.Second))
		defer cancel()
		d.runBackgroundExtraction(timeoutCtx, rcCopy, userMsg, speakerCopy)
	}()
}

// ConfirmTimeAdvance resolves a paused fuzzy-time confirmation, advances the Star Calendar,
// broadcasts scene.updated, and resumes narrator + NPC responses at the confirmed Star Time.
func (d *SceneDirector) ConfirmTimeAdvance(
	ctx context.Context,
	roomID string,
	confirm domain.TimeAdvanceConfirmation,
) ([]domain.Message, error) {
	charID := confirm.CharacterID
	d.mu.RLock()
	if pendingPeek, exists := d.pending[confirm.PendingID]; exists && charID == "" {
		charID = pendingPeek.Confirmation.CharacterID
	}
	d.mu.RUnlock()

	ctx, _, releaseTurn, ok := d.tryAcquireTurn(ctx, roomID, charID)
	if !ok {
		return nil, ErrTurnInProgress
	}
	defer releaseTurn()

	d.mu.Lock()
	pending, ok := d.pending[confirm.PendingID]
	if ok {
		delete(d.pending, confirm.PendingID)
	}
	d.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("pending time confirmation %q not found", confirm.PendingID)
	}

	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", charID)
	rc.CharacterID = strings.TrimSpace(charID)
	wp := d.resolveWorldPack(ctx, rc.WorldID)
	cal := calendarForSceneWithWorld(rc.Scene, wp)

	chosen := pending.Confirmation.SuggestedTime
	chosenID := confirm.ChosenOptionID
	if chosenID == "" {
		chosenID = "next_morning"
	}
	includeNarrator := chosenID != "keep_current"
	reason := "時間推進至隔天清晨"
	for _, opt := range pending.Confirmation.Options {
		if opt.ID == chosenID {
			chosen = opt.StarTime.Normalize()
			reason = opt.Label
			break
		}
	}

	domain.SyncSceneCalendar(&rc.Scene, chosen, cal)
	if chosenID != "keep_current" && charID != "" {
		d.LeaveCircle(ctx, roomID, charID)
	}
	transDelta, worldNPCs, _ := d.evaluateSceneTransitionDeltaOnlyWithForce(ctx, &rc, pending.OriginalText, pending.UserMsg.EffectiveText(), false, wp)
	if worldNPCs == nil {
		worldNPCs = d.listWorldNPCsForScene(ctx, wp.ID)
	}
	tIntent := ParseTravelDistanceIntent(pending.OriginalText, wp)
	npcDrafts, sceneDraft := d.detectPendingCreationDrafts(ctx, rc, pending.Speaker, pending.OriginalText, nil, CompositeTurnInput{}, &tIntent, TimeIntent{}, transDelta, worldNPCs, wp, pending.UserMsg.SourceLocale)
	if len(npcDrafts) > 0 || sceneDraft != nil {
		var steps []string
		if len(npcDrafts) > 0 {
			steps = append(steps, "npc")
		}
		if sceneDraft != nil {
			steps = append(steps, "scene")
		}
		pendingID := "cre-" + strings.ToLower(domain.NewULID())
		conf := domain.CreationPromptConfirmation{
			PendingID:    pendingID,
			CharacterID:  charID,
			OriginalText: pending.OriginalText,
			TotalSteps:   len(steps),
			Steps:        steps,
			NPCDrafts:    npcDrafts,
			SceneDraft:   sceneDraft,
			Reason:       "劇情中出現新人物或新地點，請確認是否建立",
		}
		d.mu.Lock()
		if d.pendingCreations == nil {
			d.pendingCreations = make(map[string]pendingCreationTurn)
		}
		d.pendingCreations[pendingID] = pendingCreationTurn{
			PendingID:             pendingID,
			RoomID:                roomID,
			CharacterID:           charID,
			SenderID:              pending.SenderID,
			SenderName:            pending.SenderName,
			UserSub:               fallbackStr(pending.UserSub, userSubFromContext(ctx)),
			Speaker:               pending.Speaker,
			OriginalContent:       pending.OriginalText,
			EffectiveStoryContent: pending.OriginalText,
			CanonicalContent:      pending.UserMsg.EffectiveText(),
			SourceLocale:          pending.UserMsg.SourceLocale,
			TimeUpdated:           chosenID != "keep_current",
			TriggerReason:         reason,
			IncludeNarrator:       includeNarrator,
			PrevNPCsSnapshot:      append([]domain.NPC(nil), rc.NPCs...),
			DetectedDelta:         transDelta,
			SpatialTravelIntent:   &tIntent,
			Confirmation:          conf,
			UserMsgsSaved:         true,
		}
		d.mu.Unlock()
		sceneCopy := rc.Scene
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:                 "creation.prompt_required",
			RoomID:               roomID,
			CharacterID:          charID,
			Scene:                &sceneCopy,
			CreationConfirmation: &conf,
			CreatedAt:            time.Now().UTC().Format(time.RFC3339),
		})
		return nil, nil
	}
	var (
		sceneChanged    bool
		transReason     string
		newlySpawned    []domain.NPC
		respondingNames []string
	)
	if transDelta != nil {
		cleanDelta := *transDelta
		cleanDelta.SpawnedNPCs = nil
		if cleanDelta.Location != "" && d.resolveExistingLocationOnly(ctx, wp.ID, "", cleanDelta.Location, rc.Scene.StarTimestamp) == nil {
			cleanDelta.Location = ""
			if cleanDelta.Weather == "" && cleanDelta.TimeOfDay == "" && cleanDelta.Atmosphere == "" {
				cleanDelta.IsTransition = false
			}
		}
		sceneChanged, _, _ = ApplySceneTransitionToRoomWithWorldAndRoster(&rc, &cleanDelta, pending.OriginalText, rc.Scene.StarTimestamp, cal, false, worldNPCs, wp)
		if sceneChanged {
			transReason = fallbackStr(cleanDelta.Reason, "場景環境隨劇情變化")
		}
		respondingNames = cleanDelta.RespondingNPCNames
	}
	if chosenID != "keep_current" {
		rc.MessageCountSinceTick = 0
	} else {
		rc.MessageCountSinceTick++
	}
	if sceneChanged {
		includeNarrator = true
		if transReason != "" {
			reason = transReason
		}
	}

	if chosenID != "keep_current" || sceneChanged {
		d.applyCharacterScheduleAndLocationFilter(ctx, &rc, pending.Speaker, wp)
		d.enrichLocationTranslationsWithWorld(ctx, &rc.Scene, d.ActiveRoomLocales(ctx, roomID), wp)
	}
	d.mu.Lock()
	d.rooms[roomSessionKey(roomID, charID)] = rc.Clone()
	d.mu.Unlock()

	speaker := pending.Speaker
	if speaker != nil && speaker.ID != "" && d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, speaker.ID, chosen); err == nil && updated != nil {
			speaker = updated
		}
	}
	if len(newlySpawned) > 0 {
		d.seedInitialRelationshipsForSpawnedNPCs(ctx, wp, roomID, newlySpawned, speaker, rc.Scene.StarTime, rc.Scene.StarTimestamp)
	}
	d.persistRoomContext(ctx, rc.Clone(), newlySpawned)

	if d.completer == nil {
		d.recordSelfDisclosuresWithWorld(ctx, rc, speaker, pending.SenderName, pending.OriginalText, chosen, wp)
	} else {
		d.scheduleBackgroundExtraction(ctx, rc, pending.UserMsg, speaker)
	}

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           roomID,
		CharacterID:      pending.Confirmation.CharacterID,
		Scene:            &sceneCopy,
		NPCs:             d.ProjectSidebarNPCs(ctx, rc, sceneCopy.StarTimestamp),
		LocationHistory:  append([]string(nil), rc.LocationHistory...),
		TransitionReason: transReason,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	})

	turnCtx := WithTurnTargetLocale(ctx, pending.UserMsg.SourceLocale)
	return d.runRoundWithChoreography(turnCtx, rc, includeNarrator, reason, speaker, nil, pending.OriginalText, pending.UserMsg.EffectiveText(), respondingNames, nil, nil, chosenID != "keep_current")
}

func buildFuzzyTimeConfirmation(characterID, senderID, senderName, originalText, reason string, current domain.StarTime) domain.TimeAdvanceConfirmation {
	return buildFuzzyTimeConfirmationWithWorld(characterID, senderID, senderName, originalText, reason, current, nil)
}

func buildFuzzyTimeConfirmationWithWorld(characterID, senderID, senderName, originalText, reason string, current domain.StarTime, wp *domain.WorldPack) domain.TimeAdvanceConfirmation {
	pack := resolveWorldPackPtr(wp)
	norm := current.Normalize()
	nextMorning := norm.AdvanceToNextMorning()
	plus3Days := norm.Advance(0, 3, 0, 0)
	plus1Month := norm.Advance(1, 0, 0, 0)

	return domain.TimeAdvanceConfirmation{
		PendingID:     domain.NewULID(),
		CharacterID:   characterID,
		SenderID:      senderID,
		SenderName:    senderName,
		OriginalText:  originalText,
		Reason:        reason,
		CurrentTime:   norm,
		SuggestedTime: nextMorning,
		Options: []domain.TimeAdvanceOption{
			{
				ID:          "next_morning",
				Label:       fmt.Sprintf("隔天清晨（%s）", pack.FormatStarTimeShort(nextMorning)),
				StarTime:    nextMorning,
				NextMorning: true,
			},
			{
				ID:       "plus_3_days",
				Label:    fmt.Sprintf("+3 天（%s）", pack.FormatStarTimeShort(plus3Days)),
				StarTime: plus3Days,
				Days:     3,
			},
			{
				ID:       "plus_1_month",
				Label:    fmt.Sprintf("+1 個月（%s）", pack.FormatStarTimeShort(plus1Month)),
				StarTime: plus1Month,
				Months:   1,
			},
			{
				ID:          "keep_current",
				Label:       "維持現在時間",
				StarTime:    norm,
				KeepCurrent: true,
			},
		},
	}
}

func (d *SceneDirector) recordSelfDisclosures(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	senderName, content string,
	starTime domain.StarTime,
) {
	d.recordSelfDisclosuresWithWorld(ctx, rc, speaker, senderName, content, starTime, nil)
}

func (d *SceneDirector) recordSelfDisclosuresWithWorld(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	senderName, content string,
	starTime domain.StarTime,
	wp *domain.WorldPack,
) bool {
	if speaker == nil || speaker.ID == "" || d.knowledgeRepo == nil {
		return false
	}
	pack := resolveWorldPackPtr(wp)
	disclosures := ExtractSelfDisclosures(content)
	if len(disclosures) == 0 {
		return false
	}
	norm := starTime.Normalize()
	ts := norm.ToTimestamp()
	fallbackActor := pack.ActorFallbackLabel()

	for _, disc := range disclosures {
		suspected := false
		if disc.Field == "name" && speaker.Name != "" && speaker.Name != fallbackActor && speaker.Name != disc.CardValue {
			suspected = true
		}
		_ = d.knowledgeRepo.AppendCharacterStoryFact(ctx, speaker.ID, disc.Field, disc.CardValue, norm, suspected)
		for _, npc := range rc.NPCs {
			if !npc.IsPresentInScene() {
				continue
			}
			existingFacts, _ := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, pack.ID, npc.ID, speaker.ID, ts)
			if disc.Field == "name" && domain.HasDisclosedNameFact(existingFacts, disc.CardValue, suspected) {
				continue
			}
			candidate := domain.NPCKnowledgeFact{
				ID:                   domain.NewULID(),
				WorldID:              pack.ID,
				NPCID:                npc.ID,
				TargetCharID:         speaker.ID,
				FactCategory:         disc.FactCategory,
				FactContent:          disc.FactContent,
				SourceType:           "self_disclosed",
				SourceActorName:      fallbackStr(senderName, fallbackActor),
				RoomID:               rc.RoomID,
				LearnedAt:            time.Now().UTC().Format(time.RFC3339),
				LearnedStarTime:      &norm,
				LearnedStarTimestamp: ts,
				IsSuspected:          suspected,
			}
			if domain.IsDuplicateNPCKnowledgeFact(existingFacts, candidate) {
				continue
			}
			_ = d.knowledgeRepo.SaveNPCKnowledge(ctx, candidate)
		}
	}
	return true
}

func resolveWorldPackPtr(wp *domain.WorldPack) domain.WorldPack {
	if wp != nil && wp.ID != "" {
		return *wp
	}
	return domain.DefaultMedievalWorldPack()
}

func calendarForScene(sc domain.SceneSnapshot) domain.CalendarConfig {
	return calendarForSceneWithWorld(sc, nil)
}

func calendarForSceneWithWorld(sc domain.SceneSnapshot, wp *domain.WorldPack) domain.CalendarConfig {
	return resolveWorldPackPtr(wp).CalendarByID(sc.CalendarID)
}

func (d *SceneDirector) runBackgroundExtraction(
	ctx context.Context,
	rc domain.RoomContext,
	userMsg domain.Message,
	speaker *domain.PlayerCharacterContext,
) {
	ctx, span := directorTracer.Start(ctx, "director.extract_character_state", trace.WithSpanKind(trace.SpanKindInternal))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", rc.RoomID),
		attribute.String("chat.character_id", speaker.ID),
	)

	// Reload freshest character state so concurrent messages don't clobber card entries
	if loaded, err := d.knowledgeRepo.GetCharacterVisibility(ctx, speaker.ID); err == nil && loaded != nil {
		speaker = loaded
	}

	var asOfStarTs int64
	if rc.Scene.StarTimestamp > 0 {
		asOfStarTs = rc.Scene.StarTimestamp
	} else if speaker.CurrentStarTimestamp > 0 {
		asOfStarTs = speaker.CurrentStarTimestamp
	}

	inRoomKnowledge := make(map[string][]domain.NPCKnowledgeFact, len(rc.NPCs))
	worldForKnowledge := fallbackStr(rc.WorldID, speaker.WorldID)
	for _, npc := range rc.NPCs {
		facts, err := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, worldForKnowledge, npc.ID, speaker.ID, asOfStarTs)
		if err == nil {
			inRoomKnowledge[npc.ID] = facts
		}
	}

	var recentDesc []domain.Message
	var err error
	if asOfStarTs > 0 {
		recentDesc, err = d.knowledgeRepo.FetchMessagesByCausality(ctx, rc.RoomID, asOfStarTs, 8)
	} else {
		recentDesc, err = d.repo.FetchCursorPage(ctx, rc.RoomID, "", 8)
	}
	if err != nil {
		span.RecordError(err)
		return
	}
	history := reverseMessages(recentDesc)

	worldID := rc.WorldID
	if worldID == "" {
		worldID = speaker.WorldID
	}
	if worldID == "" {
		worldID = userMsg.WorldID
	}
	wp := d.resolveWorldPack(ctx, worldID)

	sysPrompt, userPrompt := BuildExtractionPromptsWithWorld(speaker, rc, history, userMsg.Content, inRoomKnowledge, wp)
	meta := &LLMCallMeta{}
	llmCtx := WithLLMCallMeta(WithOllamaFormat(ctx, "json"), meta)
	d.mu.RLock()
	comp := d.completer
	d.mu.RUnlock()
	if comp == nil {
		return
	}
	started := time.Now()
	rawJSON, err := comp.Complete(llmCtx, sysPrompt, userPrompt)
	elapsedMs := time.Since(started).Milliseconds()
	if err != nil {
		d.recordLLMLogFromMeta(worldID, rc.RoomID, "extractor", speaker.ID, meta, sysPrompt+"\n\n"+userPrompt, "", "error", err, elapsedMs)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		if d.logger != nil {
			d.logger.Warn("director.extraction_llm_failed", "character_id", speaker.ID, "error", err.Error())
		}
		return
	}

	delta, err := ParseExtractionDelta(rawJSON)
	if err != nil {
		d.recordLLMLogFromMeta(worldID, rc.RoomID, "extractor", speaker.ID, meta, sysPrompt+"\n\n"+userPrompt, rawJSON, "parse_error", err, elapsedMs)
		span.RecordError(err)
		if d.logger != nil {
			d.logger.Warn("director.extraction_parse_failed", "character_id", speaker.ID, "error", err.Error())
		}
		return
	}
	d.recordLLMLogFromMeta(worldID, rc.RoomID, "extractor", speaker.ID, meta, sysPrompt+"\n\n"+userPrompt, rawJSON, "ok", nil, elapsedMs)

	now := time.Now().UTC().Format(time.RFC3339)
	updated, changes, addedFacts, hasChanges := ApplyExtractionDeltaWithKnowledge(speaker, delta, rc, userMsg.SenderID, now, wp, inRoomKnowledge)
	if !hasChanges {
		return
	}

	if len(changes) > 0 {
		if err := d.knowledgeRepo.UpdateCharacterCard(ctx, updated.ID, updated.Name, updated.VisibilityProfile, updated.IdentityCard); err != nil {
			span.RecordError(err)
			if d.logger != nil {
				d.logger.Error("director.update_character_card_failed", "character_id", updated.ID, "error", err.Error())
			}
			return
		}
	}

	persistedFacts := make([]domain.NPCKnowledgeFact, 0, len(addedFacts))
	for _, fact := range addedFacts {
		if err := d.knowledgeRepo.SaveNPCKnowledge(ctx, fact); err != nil {
			if d.logger != nil {
				d.logger.Warn("director.save_npc_knowledge_failed", "npc_id", fact.NPCID, "character_id", fact.TargetCharID, "error", err.Error())
			}
			continue
		}
		persistedFacts = append(persistedFacts, fact)
	}

	visCopy := updated.VisibilityProfile.Clone()
	cardCopy := updated.IdentityCard.Clone()
	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:              "character.card.updated",
		RoomID:            rc.RoomID,
		CharacterID:       updated.ID,
		CharacterName:     updated.Name,
		VisibilityProfile: &visCopy,
		IdentityCard:      &cardCopy,
		Changes:           changes,
		NPCKnowledgeAdded: persistedFacts,
		CreatedAt:         now,
	})

	if hasCharacterVisualChange(changes) {
		reason := domain.AvatarTriggerEquipmentChanged
		for _, ch := range changes {
			if ch.Section == "appearance_notes" || ch.Section == "race" || ch.Section == "body_type" {
				reason = domain.AvatarTriggerAppearanceChanged
				break
			}
		}
		d.enqueueCharacterAvatarUpdate(ctx, rc, updated, reason, userMsg.ID, wp)
	}
}

func (d *SceneDirector) resolvePublicSenderLabel(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	requestedName string,
	wp *domain.WorldPack,
) string {
	fallback := wp.ActorFallbackLabel()
	if speaker == nil || speaker.ID == "" {
		return fallbackStr(requestedName, fallback)
	}
	trimmed := strings.TrimSpace(requestedName)
	if trimmed == "" || trimmed == fallback {
		return fallback
	}
	// Only expose a personal name as public sender_name if at least one active NPC in the room has learned it
	if d.knowledgeRepo != nil {
		asOfTs := rc.Scene.StarTimestamp
		if asOfTs <= 0 && speaker.CurrentStarTimestamp > 0 {
			asOfTs = speaker.CurrentStarTimestamp
		}
		for _, npc := range rc.ActiveNPCs() {
			facts, err := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, wp.ID, npc.ID, speaker.ID, asOfTs)
			if err != nil {
				continue
			}
			for _, f := range facts {
				if strings.Contains(strings.ToLower(f.FactContent), strings.ToLower(trimmed)) {
					return trimmed
				}
			}
		}
	}
	return fallback
}

func (d *SceneDirector) resolveSpeakerContext(
	ctx context.Context,
	characterID, senderName string,
	clientVisibility *domain.VisibilityProfile,
) *domain.PlayerCharacterContext {
	if characterID != "" && d.knowledgeRepo != nil {
		loaded, err := d.knowledgeRepo.GetCharacterVisibility(ctx, characterID)
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("director.load_character_visibility_failed", "character_id", characterID, "error", err.Error())
			}
		} else if loaded != nil {
			if loaded.Name == "" {
				loaded.Name = senderName
			}
			// Prefer latest client visibility snapshot if provided
			if clientVisibility != nil {
				loaded.VisibilityProfile = *clientVisibility
			}
			return loaded
		}
	}

	if characterID == "" && clientVisibility == nil {
		return nil
	}

	vis := domain.VisibilityProfile{}
	if clientVisibility != nil {
		vis = *clientVisibility
	}
	defaultST := domain.DefaultStarTime()
	return &domain.PlayerCharacterContext{
		ID:                   characterID,
		Name:                 senderName,
		CurrentStarTime:      &defaultST,
		CurrentStarTimestamp: defaultST.ToTimestamp(),
		VisibilityProfile:    vis,
	}
}

// RunRound plans and executes sequential narrator + multi-NPC turns capped by maxTurnsPerRound.
func (d *SceneDirector) RunRound(ctx context.Context, rc domain.RoomContext, includeNarrator bool, reason string) ([]domain.Message, error) {
	return d.runRoundWithSpeaker(ctx, rc, includeNarrator, reason, nil)
}

func (d *SceneDirector) runRoundWithSpeaker(
	ctx context.Context,
	rc domain.RoomContext,
	includeNarrator bool,
	reason string,
	speaker *domain.PlayerCharacterContext,
) ([]domain.Message, error) {
	return d.runRoundWithSpeakerPriority(ctx, rc, includeNarrator, reason, speaker, nil)
}

func (d *SceneDirector) runRoundWithSpeakerPriority(
	ctx context.Context,
	rc domain.RoomContext,
	includeNarrator bool,
	reason string,
	speaker *domain.PlayerCharacterContext,
	priorityNPCIDs map[string]bool,
) ([]domain.Message, error) {
	return d.runRoundWithSpeakerSelective(ctx, rc, includeNarrator, reason, speaker, priorityNPCIDs, "", "", nil)
}

func (d *SceneDirector) runRoundWithSpeakerSelective(
	ctx context.Context,
	rc domain.RoomContext,
	includeNarrator bool,
	reason string,
	speaker *domain.PlayerCharacterContext,
	priorityNPCIDs map[string]bool,
	userContent string,
	canonicalContent string,
	llmRespondingNames []string,
) ([]domain.Message, error) {
	return d.runRoundWithChoreography(ctx, rc, includeNarrator, reason, speaker, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, nil, nil, false)
}

func (d *SceneDirector) loadCausalityHistory(ctx context.Context, roomID string, asOfStarTs int64, limit int) []domain.Message {
	return d.loadCausalityHistoryForCharacter(ctx, roomID, "", asOfStarTs, limit)
}

func (d *SceneDirector) loadCausalityHistoryForCharacter(ctx context.Context, roomID, characterID string, asOfStarTs int64, limit int) []domain.Message {
	var (
		recentDesc []domain.Message
		err        error
	)
	if characterID != "" {
		if charRepo, ok := d.repo.(repository.CharacterMessageRepository); ok {
			recentDesc, err = charRepo.FetchCursorPageForCharacter(ctx, roomID, characterID, "", limit, asOfStarTs)
			if err != nil {
				return nil
			}
			return reverseMessages(recentDesc)
		}
	}
	if d.knowledgeRepo != nil && asOfStarTs > 0 {
		recentDesc, err = d.knowledgeRepo.FetchMessagesByCausality(ctx, roomID, asOfStarTs, limit)
	} else {
		recentDesc, err = d.repo.FetchCursorPage(ctx, roomID, "", limit)
	}
	if err != nil {
		return nil
	}
	return reverseMessages(recentDesc)
}

func (d *SceneDirector) runRoundWithChoreography(
	ctx context.Context,
	rc domain.RoomContext,
	includeNarrator bool,
	reason string,
	speaker *domain.PlayerCharacterContext,
	priorityNPCIDs map[string]bool,
	userContent string,
	canonicalContent string,
	llmRespondingNames []string,
	fastPlan *ChoreographyPlan,
	decision *DecisionResult,
	skipAutoTick bool,
) ([]domain.Message, error) {
	worldID := rc.WorldID
	if worldID == "" && speaker != nil && speaker.WorldID != "" {
		worldID = speaker.WorldID
	}
	wp := d.resolveWorldPack(ctx, worldID)
	if rc.WorldID == "" {
		rc.WorldID = wp.ID
		rc.Scene.WorldID = wp.ID
	}

	var asOfStarTs int64
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		asOfStarTs = speaker.CurrentStarTimestamp
	} else if rc.Scene.StarTimestamp > 0 {
		asOfStarTs = rc.Scene.StarTimestamp
	}
	timelineNotes := d.hydrateSceneTimelineForViewer(ctx, &rc, asOfStarTs, d.primaryRoomLocale(rc.RoomID), wp)
	d.scheduleLocationVisualCheck(ctx, rc, rc.Scene.LocationStatus, "", "", false, wp)

	var (
		recentDesc []domain.Message
		err        error
	)
	speakerCharID := ""
	if speaker != nil {
		speakerCharID = strings.TrimSpace(speaker.ID)
	}
	if speakerCharID == "" {
		speakerCharID = strings.TrimSpace(rc.CharacterID)
	}
	if speakerCharID != "" {
		if charRepo, ok := d.repo.(repository.CharacterMessageRepository); ok {
			recentDesc, err = charRepo.FetchCursorPageForCharacter(ctx, rc.RoomID, speakerCharID, "", 20, asOfStarTs)
		}
	}
	if len(recentDesc) == 0 && err == nil && speakerCharID == "" {
		if d.knowledgeRepo != nil && asOfStarTs > 0 {
			recentDesc, err = d.knowledgeRepo.FetchMessagesByCausality(ctx, rc.RoomID, asOfStarTs, 20)
		} else {
			recentDesc, err = d.repo.FetchCursorPage(ctx, rc.RoomID, "", 20)
		}
	}
	if err != nil {
		return nil, err
	}
	history := reverseMessages(recentDesc)

	// Resolve Layer 2 ChoreographyPlan
	var plan ChoreographyPlan
	switch {
	case fastPlan != nil:
		plan = *fastPlan
	case decision != nil:
		plan = d.buildChoreographyFromDecision(rc, decision, includeNarrator, priorityNPCIDs, userContent, canonicalContent, history, speaker, wp)
	default:
		usedLLMChoreo := false
		if !includeNarrator && len(priorityNPCIDs) == 0 && len(llmRespondingNames) == 0 && d.completer != nil && strings.TrimSpace(userContent) != "" {
			if fp, ok := tryRuleFastPath(rc, userContent, canonicalContent, includeNarrator, priorityNPCIDs, false, wp); ok {
				plan = *fp
				usedLLMChoreo = true
			} else if d.shouldInvokeFallbackChoreographer(rc, userContent, canonicalContent, wp) {
				if llmPlan, ok := d.choreographWithCompleter(ctx, rc, userContent, canonicalContent, includeNarrator, history, speaker, wp); ok {
					plan = *llmPlan
					usedLLMChoreo = true
				}
			}
		}
		if !usedLLMChoreo {
			turns := d.planTurnsSelectiveWithWorld(rc, includeNarrator, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, history, wp)
			plan = choreographyPlanFromTurnSpecs(turns, includeNarrator)
			if op := inferAssetOpHeuristic(userContent, canonicalContent); op != AssetOpNone {
				plan.IntentType = IntentAssetAction
				plan.AssetOp = op
			}
		}
	}
	if includeNarrator {
		hasNarratorBeat := false
		for _, b := range plan.Beats {
			if b.BeatType == BeatTypeNarrator || b.SpeakerID == "narrator" {
				hasNarratorBeat = true
				break
			}
		}
		if !hasNarratorBeat {
			if plan.RoundMode == RoundModeNoReply {
				plan.RoundMode = RoundModeNarratorOnly
				plan.NarratorOnly = true
			}
			plan.Beats = append([]BeatPlan{{
				BeatType:    BeatTypeNarrator,
				SpeakerID:   "narrator",
				SpeakerName: "場景旁白",
				Cue:         "Scene & departure state update narration",
			}}, plan.Beats...)
		}
	}
	if plan.IntentType == IntentAssetAction && (plan.AssetOp == "" || plan.AssetOp == AssetOpNone) {
		plan.AssetOp = inferAssetOpHeuristic(userContent, canonicalContent)
	}

	// Run Layer 1 deterministic validation & causality/ownership guardrails
	layer1 := d.getGatekeeper().ValidateRound(ctx, plan, decision, rc, speaker, wp, userContent, canonicalContent)
	if len(timelineNotes) > 0 {
		layer1.FactNotes = append(timelineNotes, layer1.FactNotes...)
	}
	guidance := turnGuidanceFromContext(ctx)
	for _, g := range guidance.GMDirectives {
		layer1.FactNotes = append(layer1.FactNotes, fmt.Sprintf("Private /gm Director Note (do NOT quote verbatim; honor only within Layer 1 world & causality rules): %s", g))
	}
	if len(guidance.ExtraNotes) > 0 {
		layer1.FactNotes = append(layer1.FactNotes, guidance.ExtraNotes...)
	}
	if len(layer1.SpawnedNPCs) > 0 {
		for _, sp := range layer1.SpawnedNPCs {
			exists := false
			for _, ex := range rc.NPCs {
				if ex.ID == sp.ID {
					exists = true
					break
				}
			}
			if !exists {
				rc.NPCs = append(rc.NPCs, sp)
			}
		}
		failedIDs := d.persistRoomContextInPlace(ctx, &rc, layer1.SpawnedNPCs)
		var survived []domain.NPC
		for _, sp := range layer1.SpawnedNPCs {
			if _, failed := failedIDs[sp.ID]; !failed {
				survived = append(survived, sp)
			}
		}
		if len(survived) > 0 {
			d.seedInitialRelationshipsForSpawnedNPCs(ctx, wp, rc.RoomID, survived, speaker, rc.Scene.StarTime, asOfStarTs)
			d.scheduleAnomalyBackstoryGeneration(ctx, rc, survived, wp)
		}
		sceneCopy := rc.Scene
		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:            "scene.updated",
			RoomID:          rc.RoomID,
			CharacterID:     speakerIDOrEmpty(speaker),
			Scene:           &sceneCopy,
			NPCs:            d.ProjectSidebarNPCs(ctx, rc, asOfStarTs),
			LocationHistory: append([]string(nil), rc.LocationHistory...),
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		})
	}
	isMajorWorldEvent := layer1.WorldStateUpdated && layer1.UpdatedEntityState != nil && layer1.UpdatedEntityState.IsMajorEvent
	isNoReply := len(layer1.AllowedBeats) == 0
	activeChapter := d.ResolveAndTrackChapter(ctx, rc, speaker, isMajorWorldEvent, wp)
	if len(history) > 0 && history[len(history)-1].SenderType == domain.SenderUser {
		d.recordMessageParticipants(ctx, history[len(history)-1], rc, speaker, isNoReply)
	}
	if layer1.NotifyAssetsUpdated && d.economyRepo != nil && speaker != nil && speaker.ID != "" {
		if assetsPayload, aErr := BuildCharacterAssetsPayload(ctx, d.economyRepo, wp.ID, speaker.ID); aErr == nil && assetsPayload != nil {
			_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
				Type:          "assets_updated",
				RoomID:        rc.RoomID,
				CharacterID:   speaker.ID,
				Assets:        assetsPayload,
				StarTimestamp: rc.Scene.StarTimestamp,
				CreatedAt:     time.Now().UTC().Format(time.RFC3339),
			})
		}
		d.hydrateSceneTimelineForViewer(ctx, &rc, asOfStarTs, d.primaryRoomLocale(rc.RoomID), wp)
	}
	if layer1.WorldStateUpdated {
		d.hydrateSceneTimelineForViewer(ctx, &rc, asOfStarTs, d.primaryRoomLocale(rc.RoomID), wp)
		d.mu.Lock()
		d.rooms[roomSessionKey(rc.RoomID, speakerIDOrEmpty(speaker))] = rc.Clone()
		d.mu.Unlock()
		sceneCopy := rc.Scene
		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:            "scene.updated",
			RoomID:          rc.RoomID,
			CharacterID:     speakerIDOrEmpty(speaker),
			Scene:           &sceneCopy,
			NPCs:            d.ProjectSidebarNPCs(ctx, rc, asOfStarTs),
			LocationHistory: append([]string(nil), rc.LocationHistory...),
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		})
		if layer1.UpdatedEntityState != nil {
			if layer1.UpdatedEntityState.IsMajorEvent {
				d.scheduleMajorEventNPCLazyEval(ctx, rc, layer1.ResolvedLocation, layer1.UpdatedEntityState, wp)
			}
			if IsMajorVisualStatusChange(layer1.UpdatedEntityState.Status) {
				d.scheduleLocationVisualCheck(ctx, rc, layer1.UpdatedEntityState.Status, layer1.UpdatedEntityState.ID, layer1.UpdatedEntityState.SourceMessageID, true, wp)
			}
		}
	}
	if len(layer1.AllowedBeats) == 0 {
		// Valid 0-NPC / no_reply turn: still run Layer 4 appearance/identity checks without blocking user input
		d.scheduleRoundAvatarCheckWithWorld(ctx, rc, userContent, canonicalContent, nil, wp)
		return nil, nil
	}

	// Load per-NPC causality-filtered knowledge, relationships, and short-term memory summaries
	npcFacts := make(map[string][]domain.NPCKnowledgeFact)
	npcRels := make(map[string]*domain.NPCPlayerRelationship)
	npcMems := make(map[string]*domain.NPCMemorySummary)
	if speaker != nil && speaker.ID != "" {
		for _, beat := range layer1.AllowedBeats {
			if beat.BeatType == BeatTypeNarrator || beat.SpeakerID == "" {
				continue
			}
			if _, seen := npcFacts[beat.SpeakerID]; seen {
				continue
			}
			if d.knowledgeRepo != nil {
				facts, kErr := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, wp.ID, beat.SpeakerID, speaker.ID, asOfStarTs)
				if kErr != nil {
					if d.logger != nil {
						d.logger.Warn("director.load_npc_knowledge_failed", "npc_id", beat.SpeakerID, "character_id", speaker.ID, "error", kErr.Error())
					}
				} else {
					npcFacts[beat.SpeakerID] = facts
				}
			}
			rel, mem := d.loadNPCRelationshipAndMemory(ctx, wp.ID, beat.SpeakerID, speaker.ID)
			if rel != nil {
				npcRels[beat.SpeakerID] = rel
			}
			if mem != nil {
				npcMems[beat.SpeakerID] = mem
			}
			if d.economyRepo != nil {
				if givenList, pErr := d.economyRepo.ListNPCGivenItemProvenance(ctx, wp.ID, beat.SpeakerID, asOfStarTs); pErr == nil && len(givenList) > 0 {
					for _, prov := range givenList {
						itemName := fallbackStr(prov.CanonicalName, prov.TemplateCode)
						whenStr := wp.FormatStarTimeShort(domain.StarTimeFromTimestamp(prov.GivenAtStarTs))
						recipLabel := d.resolveRecipientLabelForNPC(ctx, wp.ID, beat.SpeakerID, prov.RecipientOwnerID, asOfStarTs, wp)
						layer1.FactNotes = append(layer1.FactNotes, fmt.Sprintf(
							"Item Provenance Memory for %s: you previously gave %q away at %s to %s. If asked about it, answer strictly according to your 6D personality (directness, suspicion, altruism, surface_persona) and do NOT duplicate it.",
							beat.SpeakerID, itemName, whenStr, recipLabel,
						))
					}
				}
			}
		}
	}

	// Trim prompt history to the active sliding window when a compressed summary already covers older turns
	effectiveHistory := history
	maxWindow := 0
	hasSummary := false
	for _, mem := range npcMems {
		if mem != nil && strings.TrimSpace(mem.Summary) != "" {
			hasSummary = true
			w := domain.NormalizeRecentWindowSize(mem.RecentWindowSize)
			if w > maxWindow {
				maxWindow = w
			}
		}
	}
	if hasSummary && maxWindow > 0 && len(effectiveHistory) > maxWindow {
		effectiveHistory = effectiveHistory[len(effectiveHistory)-maxWindow:]
	}

	passive := make([]domain.NPC, 0, len(rc.NPCs))
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && !npc.CanRespondInRound() {
			passive = append(passive, npc)
		}
	}

	var playerInv []domain.InventoryItem
	if d.economyRepo != nil && speaker != nil && speaker.ID != "" {
		playerInv, _ = d.economyRepo.ListInventories(ctx, wp.ID, domain.OwnerTypeCharacter, speaker.ID)
	}

	groups, asymmetric := groupBeatsByKnowledgeAsymmetry(layer1.AllowedBeats, npcFacts, speaker, wp)
	npcBeatCount := 0
	hasChoreoBeatType := false
	for _, b := range layer1.AllowedBeats {
		if b.BeatType != BeatTypeNarrator {
			npcBeatCount++
		}
		if b.BeatType == BeatTypeActionOnly || b.BeatType == BeatTypeInterrupt {
			hasChoreoBeatType = true
		}
	}

	cal := calendarForSceneWithWorld(rc.Scene, wp)
	targetLoc := TurnTargetLocaleFromContext(ctx)
	npcNameMasks := d.buildUnrevealedNPCMasks(ctx, rc, asOfStarTs, targetLoc)
	if targetLoc != domain.DefaultLocale && d.transRepo != nil && len(effectiveHistory) > 0 {
		var needIDs []string
		for _, hm := range effectiveHistory {
			hmSrc := domain.NormalizeLocale(hm.SourceLocale)
			if hm.SourceLocale == "" {
				hmSrc = domain.DefaultLocale
			}
			if hmSrc != targetLoc && hm.ID != "" {
				needIDs = append(needIDs, hm.ID)
			}
		}
		if len(needIDs) > 0 {
			if preloaded, tErr := d.transRepo.GetTranslations(ctx, needIDs, targetLoc); tErr == nil && len(preloaded) > 0 {
				ctx = WithTurnHistoryTranslations(ctx, preloaded)
			}
		}
	}
	useSceneBeatsJSON := d.completer != nil && (asymmetric || npcBeatCount >= 1 || hasChoreoBeatType)

	var generated []domain.Message
	if useSceneBeatsJSON {
		var priorPublic []SceneBeatOutput
		allOK := true
		for _, grp := range groups {
			groupHistory := scopeHistoryForLayer3Beats(rc, effectiveHistory, grp.Beats)
			beatsOut, gErr := d.generateSceneBeatsJSON(ctx, rc, groupHistory, grp.Beats, speaker, npcFacts, npcRels, npcMems, playerInv, layer1, priorPublic, reason, wp)
			if gErr != nil {
				if d.logger != nil {
					d.logger.Warn("director.scene_beats_json_fallback", "room_id", rc.RoomID, "group", grp.Signature, "error", gErr.Error())
				}
				allOK = false
				// Degrade remaining beats safely to sequential StreamTurn
				remTurns := d.buildTurnSpecsWithContext(ctx, rc, grp.Beats, speaker, npcFacts, npcRels, npcMems, playerInv, passive, layer1.FactNotes, wp.ID)
				seqMsgs, seqErr := d.executeSequentialTurns(ctx, &rc, groupHistory, remTurns, reason, speaker, asOfStarTs, cal, skipAutoTick, activeChapter, isMajorWorldEvent, wp)
				if seqErr != nil {
					return append(generated, seqMsgs...), seqErr
				}
				generated = append(generated, seqMsgs...)
				for _, m := range seqMsgs {
					effectiveHistory = append(effectiveHistory, m)
					txt := m.EffectiveText()
					priorPublic = append(priorPublic, SceneBeatOutput{
						BeatType:  BeatType(fallbackStr(m.BeatType, string(BeatTypeDialogue))),
						SpeakerID: m.SenderID,
						Dialogue:  &txt,
					})
				}
				continue
			}

			beatByID := make(map[string]BeatPlan, len(grp.Beats))
			for _, bp := range grp.Beats {
				beatByID[bp.SpeakerID] = bp
			}

			npcByID := make(map[string]domain.NPC, len(rc.NPCs))
			for _, n := range rc.NPCs {
				npcByID[n.ID] = n
			}
			for _, bo := range beatsOut {
				// Apply leakage sanitizer for uninformed NPCs & unrevealed NPC true names BEFORE formatting/storing
				if bo.SpeakerID == "narrator" || bo.BeatType == BeatTypeNarrator {
					if bo.Action != "" {
						bo.Action = StripWrappingAsterisks(bo.Action)
						bo.Action = maskUnrevealedNPCNamesInText(bo.Action, "narrator", true, npcNameMasks)
					}
					if bo.Dialogue != nil {
						cleaned := maskUnrevealedNPCNamesInText(*bo.Dialogue, "narrator", true, npcNameMasks)
						bo.Dialogue = &cleaned
					}
				} else {
					facts := npcFacts[bo.SpeakerID]
					if bo.Action != "" {
						bo.Action = StripWrappingAsterisks(bo.Action)
						bo.Action, _ = sanitizeSecretLeakageForLocale(bo.Action, facts, speaker, wp, targetLoc)
						bo.Action = maskUnrevealedNPCNamesInText(bo.Action, bo.SpeakerID, true, npcNameMasks)
					}
					if bo.Dialogue != nil {
						cleaned, _ := sanitizeSecretLeakageForLocale(*bo.Dialogue, facts, speaker, wp, targetLoc)
						cleaned = maskUnrevealedNPCNamesInText(cleaned, bo.SpeakerID, false, npcNameMasks)
						bo.Dialogue = &cleaned
					}
				}
				if bo.SpeakerID != "narrator" {
					if sn, ok := npcByID[bo.SpeakerID]; ok && !sn.CanSpeakDialogue() {
						bo.BeatType = BeatTypeActionOnly
						bo.Dialogue = nil
						if cleanedAct := sanitizeCreatureAction(bo.Action, sn.DisplayCanonicalName()); cleanedAct != "" {
							bo.Action = cleanedAct
						}
					}
				}
				bp := beatByID[bo.SpeakerID]
				if bo.BeatType == BeatTypeNarrator {
					bp = BeatPlan{BeatType: BeatTypeNarrator, SpeakerID: "narrator", SpeakerName: "場景旁白"}
				}
				outwardText := formatBeatContentForLocale(bo, targetLoc)
				if bo.SpeakerID != "narrator" {
					d.applyBeatPersonalityAndExitUpdates(ctx, &rc, speaker, bo, outwardText, canonicalContent, npcRels, wp)
				}
				type beatPublishSpec struct {
					beatType BeatType
					text     string
				}
				var toPublish []beatPublishSpec
				if bo.SpeakerID == "narrator" || bo.BeatType == BeatTypeNarrator {
					toPublish = append(toPublish, beatPublishSpec{beatType: BeatTypeNarrator, text: outwardText})
				} else {
					actionText := formatBeatActionText(bo, targetLoc)
					dialogueText := formatBeatDialogueText(bo)
					switch {
					case bo.BeatType == BeatTypeActionOnly:
						toPublish = append(toPublish, beatPublishSpec{beatType: BeatTypeActionOnly, text: actionText})
					case actionText != "" && dialogueText != "":
						toPublish = append(toPublish,
							beatPublishSpec{beatType: BeatTypeActionOnly, text: actionText},
							beatPublishSpec{beatType: bo.BeatType, text: dialogueText},
						)
					case actionText != "" && dialogueText == "":
						toPublish = append(toPublish, beatPublishSpec{beatType: BeatTypeActionOnly, text: actionText})
					default:
						toPublish = append(toPublish, beatPublishSpec{beatType: bo.BeatType, text: dialogueText})
					}
				}
				for _, pub := range toPublish {
					msg, pErr := d.publishPrecomputedBeat(ctx, &rc, bp, pub.beatType, pub.text, speaker, cal, skipAutoTick, activeChapter, isMajorWorldEvent, wp)
					if pErr != nil {
						return generated, pErr
					}
					generated = append(generated, msg)
					effectiveHistory = append(effectiveHistory, msg)
				}
				priorPublic = append(priorPublic, bo)
			}
		}
		if allOK || len(generated) > 0 {
			d.scheduleMemoryCompressionForRound(ctx, rc, history, generated, speaker, wp)
			d.scheduleRoundAvatarCheckWithWorld(ctx, rc, userContent, canonicalContent, generated, wp)
			d.scheduleNPCToNPCEvaluationUpdate(ctx, rc, generated, wp)
			return generated, nil
		}
	}

	turns := d.buildTurnSpecsWithContext(ctx, rc, layer1.AllowedBeats, speaker, npcFacts, npcRels, npcMems, playerInv, passive, layer1.FactNotes, wp.ID)
	scopedSeqHistory := scopeHistoryForLayer3Beats(rc, effectiveHistory, layer1.AllowedBeats)
	generated, err = d.executeSequentialTurns(ctx, &rc, scopedSeqHistory, turns, reason, speaker, asOfStarTs, cal, skipAutoTick, activeChapter, isMajorWorldEvent, wp)
	if err != nil {
		return generated, err
	}
	d.scheduleMemoryCompressionForRound(ctx, rc, history, generated, speaker, wp)
	d.scheduleRoundAvatarCheckWithWorld(ctx, rc, userContent, canonicalContent, generated, wp)
	return generated, nil
}

func (d *SceneDirector) shouldInvokeFallbackChoreographer(rc domain.RoomContext, userContent, canonicalContent string, wp *domain.WorldPack) bool {
	present := rc.ActiveNPCs()
	engagedCount := 0
	for _, npc := range present {
		if npc.CanRespondInRound() {
			engagedCount++
		}
	}
	if engagedCount < 2 {
		return false
	}
	if hasCommotionOrCombatCue(userContent) || hasCommotionOrCombatCue(canonicalContent) || looksLikeAssetOrWorldAction(userContent) {
		return true
	}
	pack := resolveWorldPackPtr(wp)
	for _, npc := range present {
		if isNPCAddressedInMessageWithWorld(npc, userContent, &pack) || (canonicalContent != "" && isNPCAddressedInMessageWithWorld(npc, canonicalContent, &pack)) {
			return false
		}
	}
	return false
}

func choreographyPlanFromTurnSpecs(turns []TurnSpec, includeNarrator bool) ChoreographyPlan {
	plan := ChoreographyPlan{
		IntentType:      IntentChat,
		RoundMode:       RoundModeNPCBeats,
		ElapsedBucket:   ElapsedInstant,
		SpeakersDecided: true,
		DecisionSource:  "selective_turns",
	}
	hasNPC := false
	for _, t := range turns {
		bt := t.BeatType
		if bt == "" {
			if t.SenderType == domain.SenderNarrator {
				bt = BeatTypeNarrator
			} else {
				bt = BeatTypeDialogue
			}
		}
		if t.SenderType != domain.SenderNarrator {
			hasNPC = true
		}
		plan.Beats = append(plan.Beats, BeatPlan{
			BeatType:    bt,
			SpeakerID:   t.SenderID,
			SpeakerName: t.SenderName,
			NPC:         t.NPC,
		})
	}
	if !hasNPC {
		if len(plan.Beats) == 0 && !includeNarrator {
			plan.RoundMode = RoundModeNoReply
		} else {
			plan.RoundMode = RoundModeNarratorOnly
			plan.NarratorOnly = true
		}
	}
	return plan
}

func (d *SceneDirector) buildTurnSpecsWithContext(
	ctx context.Context,
	rc domain.RoomContext,
	beats []BeatPlan,
	speaker *domain.PlayerCharacterContext,
	npcFacts map[string][]domain.NPCKnowledgeFact,
	npcRels map[string]*domain.NPCPlayerRelationship,
	npcMems map[string]*domain.NPCMemorySummary,
	playerInv []domain.InventoryItem,
	passive []domain.NPC,
	factNotes []string,
	worldID string,
) []TurnSpec {
	specs := turnSpecsFromBeats(beats, speaker, npcFacts, passive, factNotes)
	charID := ""
	if speaker != nil {
		charID = speaker.ID
	}
	targetLoc := TurnTargetLocaleFromContext(ctx)
	for i := range specs {
		specs[i].TargetLocale = targetLoc
		if specs[i].SenderType != domain.SenderNPC {
			continue
		}
		specs[i].Relationship = npcRels[specs[i].SenderID]
		specs[i].MemorySummary = npcMems[specs[i].SenderID]
		specs[i].PlayerInventory = playerInv
		specs[i].RecentThoughts = d.recentInternalThoughtsScoped(ctx, worldID, rc.RoomID, specs[i].SenderID, charID)
	}
	return specs
}

func (d *SceneDirector) scheduleMemoryCompressionForRound(
	ctx context.Context,
	rc domain.RoomContext,
	history []domain.Message,
	generated []domain.Message,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) {
	if d.memRepo == nil || speaker == nil || speaker.ID == "" || len(generated) == 0 {
		return
	}
	var roundMsgs []domain.Message
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].SenderType == domain.SenderUser {
			roundMsgs = append(roundMsgs, history[i])
			break
		}
	}
	roundMsgs = append(roundMsgs, generated...)
	d.scheduleMemoryCompression(ctx, rc, roundMsgs, speaker, wp)
}

func turnSpecsFromBeats(
	beats []BeatPlan,
	speaker *domain.PlayerCharacterContext,
	npcFacts map[string][]domain.NPCKnowledgeFact,
	passive []domain.NPC,
	factNotes []string,
) []TurnSpec {
	out := make([]TurnSpec, 0, len(beats))
	for _, b := range beats {
		if b.BeatType == BeatTypeNarrator {
			out = append(out, TurnSpec{
				SenderType:  domain.SenderNarrator,
				BeatType:    BeatTypeNarrator,
				SenderID:    "narrator",
				SenderName:  fallbackStr(b.SpeakerName, "場景旁白"),
				Speaker:     speaker,
				PassiveNPCs: passive,
				FactNotes:   factNotes,
			})
			continue
		}
		out = append(out, TurnSpec{
			SenderType: domain.SenderNPC,
			BeatType:   b.BeatType,
			SenderID:   b.SpeakerID,
			SenderName: b.SpeakerName,
			NPC:        b.NPC,
			Speaker:    speaker,
			KnownFacts: npcFacts[b.SpeakerID],
			FactNotes:  factNotes,
		})
	}
	return out
}

func (d *SceneDirector) publishPrecomputedBeat(
	ctx context.Context,
	rc *domain.RoomContext,
	bp BeatPlan,
	beatType BeatType,
	beatText string,
	speaker *domain.PlayerCharacterContext,
	cal domain.CalendarConfig,
	skipAutoTick bool,
	activeChapter *domain.Chapter,
	isMajorWorldEvent bool,
	wp *domain.WorldPack,
) (domain.Message, error) {
	targetLoc := TurnTargetLocaleFromContext(ctx)
	msgID := domain.NewULID()
	sceneCopy := rc.Scene
	senderType := domain.SenderNPC
	senderID := bp.SpeakerID
	senderName := bp.SpeakerName
	if beatType == BeatTypeNarrator || senderID == "narrator" {
		senderType = domain.SenderNarrator
		senderID = "narrator"
		senderName = fallbackStr(senderName, "場景旁白")
	}
	senderAvatarURL := ""
	if senderType == domain.SenderNPC {
		senderAvatarURL = d.resolveNPCAvatarAt(ctx, senderID, sceneCopy.StarTimestamp)
	}

	charID := ""
	if speaker != nil {
		charID = speaker.ID
	} else if rc != nil {
		charID = rc.CharacterID
	}

	entryType := domain.ResolveEntryType(domain.Message{
		SenderType: senderType,
		BeatType:   string(beatType),
	}, isMajorWorldEvent)

	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:            "message.stream.start",
		RoomID:          rc.RoomID,
		CharacterID:     charID,
		MessageID:       msgID,
		SenderType:      senderType,
		EntryType:       entryType,
		BeatType:        string(beatType),
		SenderID:        senderID,
		SenderName:      senderName,
		SenderAvatarURL: senderAvatarURL,
		StarTimestamp:   sceneCopy.StarTimestamp,
		SourceLocale:    targetLoc,
		Locale:          targetLoc,
		Scene:           &sceneCopy,
	})

	var finalTranslations map[string]string
	if targetLoc == domain.DefaultLocale {
		translator := d.getTranslator()
		activeNonEn := filterNonEnglishLocales(d.ActiveRoomLocales(ctx, rc.RoomID))
		if translator != nil && len(activeNonEn) > 0 && strings.TrimSpace(beatText) != "" {
			glossary := d.buildRoomGlossary(ctx, *rc, speaker, wp)
			finalTranslations = d.translateToLocalesWithWorldAndGlossary(ctx, translator, beatText, domain.DefaultLocale, activeNonEn, wp, glossary)
			if d.transRepo != nil {
				for loc, tr := range finalTranslations {
					if tr != "" {
						_ = d.transRepo.SaveTranslation(ctx, msgID, loc, tr)
					}
				}
			}
		}
	}

	llmMeta := d.LLMStatus()
	provider := ""
	model := ""
	fallbackUsed := false
	if llmMeta != nil {
		provider = llmMeta.ActiveProvider
		model = llmMeta.ActiveModel
		fallbackUsed = llmMeta.FallbackActive
	}

	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:         "message.stream.delta",
		RoomID:       rc.RoomID,
		CharacterID:  charID,
		MessageID:    msgID,
		SenderType:   senderType,
		EntryType:    entryType,
		BeatType:     string(beatType),
		SenderID:     senderID,
		SenderName:   senderName,
		SourceLocale: targetLoc,
		Chunk:        beatText,
		Locale:       targetLoc,
		LLM:          llmMeta,
		LLMProvider:  provider,
		LLMModel:     model,
		LLMFallback:  fallbackUsed,
	})
	if len(finalTranslations) > 0 {
		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:              "message.stream.delta",
			RoomID:            rc.RoomID,
			CharacterID:       charID,
			MessageID:         msgID,
			SenderType:        senderType,
			EntryType:         entryType,
			BeatType:          string(beatType),
			SenderID:          senderID,
			SenderName:        senderName,
			SourceLocale:      targetLoc,
			ChunkTranslations: finalTranslations,
			LLMProvider:       provider,
			LLMModel:          model,
			LLMFallback:       fallbackUsed,
		})
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var senderAvatarPtr *string
	if senderAvatarURL != "" {
		senderAvatarPtr = domain.StrPtr(senderAvatarURL)
	}
	chapID := ""
	if activeChapter != nil {
		chapID = activeChapter.ID
	}
	storedContent := beatText
	var origPtr *string
	origStr := ""
	if targetLoc != domain.DefaultLocale {
		storedContent = ""
		origPtr = domain.StrPtr(beatText)
		origStr = beatText
	}
	completed := domain.Message{
		ID:               msgID,
		WorldID:          wp.ID,
		RoomID:           rc.RoomID,
		ChapterID:        chapID,
		SenderType:       senderType,
		BeatType:         string(beatType),
		SenderID:         senderID,
		SenderName:       domain.StrPtr(senderName),
		CharacterID:      charID,
		SourceLocale:     targetLoc,
		Content:          storedContent,
		OriginalContent:  origPtr,
		CanonicalContent: storedContent,
		SenderAvatarURL:  senderAvatarPtr,
		SceneSnapshot:    &sceneCopy,
		StarTimestamp:    sceneCopy.StarTimestamp,
		CreatedAt:        now,
	}
	completed.EntryType = domain.ResolveEntryType(completed, isMajorWorldEvent)

	if err := d.repo.SaveMessage(ctx, completed); err != nil {
		errCtx, errCancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = d.broker.Publish(errCtx, rc.RoomID, domain.WSEvent{
			Type:        "message.stream.error",
			RoomID:      rc.RoomID,
			CharacterID: charID,
			MessageID:   msgID,
			Error:       err.Error(),
		})
		errCancel()
		return domain.Message{}, err
	}
	d.recordMessageParticipants(ctx, completed, *rc, speaker, false)
	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, rc.RoomID)
	}
	if targetLoc != domain.DefaultLocale {
		d.EnsureMessageBackfillAsync(rc.RoomID, []string{completed.ID}, targetLoc, d.otherActiveRoomLocales(ctx, rc.RoomID, targetLoc))
	}

	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:             "message.stream.end",
		RoomID:           rc.RoomID,
		CharacterID:      charID,
		MessageID:        completed.ID,
		SenderType:       completed.SenderType,
		EntryType:        completed.EntryType,
		BeatType:         completed.BeatType,
		SenderID:         completed.SenderID,
		SenderName:       senderName,
		SenderAvatarURL:  senderAvatarURL,
		StarTimestamp:    sceneCopy.StarTimestamp,
		SourceLocale:     targetLoc,
		Content:          completed.Content,
		CanonicalContent: completed.Content,
		OriginalContent:  origStr,
		Translations:     finalTranslations,
		Scene:            &sceneCopy,
		LLM:              llmMeta,
		LLMProvider:      provider,
		LLMModel:         model,
		LLMFallback:      fallbackUsed,
		CreatedAt:        completed.CreatedAt,
	})

	if !skipAutoTick {
		_, _ = d.incrementConversationTickWithWorld(ctx, rc, speaker, cal, false, wp)
	}
	return completed, nil
}

func (d *SceneDirector) executeSequentialTurns(
	ctx context.Context,
	rc *domain.RoomContext,
	history []domain.Message,
	turns []TurnSpec,
	reason string,
	speaker *domain.PlayerCharacterContext,
	asOfStarTs int64,
	cal domain.CalendarConfig,
	skipAutoTick bool,
	activeChapter *domain.Chapter,
	isMajorWorldEvent bool,
	wp *domain.WorldPack,
) ([]domain.Message, error) {
	targetLoc := TurnTargetLocaleFromContext(ctx)
	generated := make([]domain.Message, 0, len(turns))
	translator := d.getTranslator()
	npcNameMasks := d.buildUnrevealedNPCMasks(ctx, *rc, asOfStarTs, d.primaryRoomLocale(rc.RoomID))
	activeNonEn := filterNonEnglishLocales(d.ActiveRoomLocales(ctx, rc.RoomID))
	var roundGlossary []GlossaryEntry
	if targetLoc == domain.DefaultLocale && translator != nil && len(activeNonEn) > 0 {
		roundGlossary = d.buildRoomGlossary(ctx, *rc, speaker, wp)
	}
	spokenNPCIDs := make(map[string]bool, len(turns)+1)
	npcHandoffs := 0
	const maxNPCHandoffsPerRound = 1

	for turnIdx := 0; turnIdx < len(turns); turnIdx++ {
		turn := turns[turnIdx]
		if strings.TrimSpace(turn.TargetLocale) == "" {
			turn.TargetLocale = targetLoc
		}
		turnTargetLoc := domain.NormalizeLocale(turn.TargetLocale)
		if turn.BeatType == "" {
			if turn.SenderType == domain.SenderNarrator {
				turn.BeatType = BeatTypeNarrator
			} else {
				turn.BeatType = BeatTypeDialogue
			}
		}
		if turn.SenderType == domain.SenderNPC && turn.SenderID != "" {
			spokenNPCIDs[turn.SenderID] = true
		}
		msgID := domain.NewULID()
		sceneCopy := rc.Scene
		charID := ""
		if speaker != nil {
			charID = speaker.ID
		} else if rc != nil {
			charID = rc.CharacterID
		}
		senderAvatarURL := ""
		if turn.SenderType == domain.SenderNPC {
			senderAvatarURL = d.resolveNPCAvatarAt(ctx, turn.SenderID, sceneCopy.StarTimestamp)
		}

		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:            "message.stream.start",
			RoomID:          rc.RoomID,
			CharacterID:     charID,
			MessageID:       msgID,
			SenderType:      turn.SenderType,
			BeatType:        string(turn.BeatType),
			SenderID:        turn.SenderID,
			SenderName:      turn.SenderName,
			SenderAvatarURL: senderAvatarURL,
			StarTimestamp:   sceneCopy.StarTimestamp,
			SourceLocale:    turnTargetLoc,
			Locale:          turnTargetLoc,
			Scene:           &sceneCopy,
		})

		turnMeta := &LLMCallMeta{}
		turnCtx, turnSpan := directorTracer.Start(WithWorldPack(WithLLMCallMeta(ctx, turnMeta), wp), "llm.stream_turn", trace.WithSpanKind(trace.SpanKindClient))
		turnSpan.SetAttributes(
			attribute.String("chat.room_id", rc.RoomID),
			attribute.String("speaker.type", string(turn.SenderType)),
			attribute.String("speaker.id", turn.SenderID),
			attribute.String("speaker.name", turn.SenderName),
			attribute.String("scene.weather", rc.Scene.Weather),
			attribute.String("scene.location", rc.Scene.Location),
		)

		translateStreaming := turnTargetLoc == domain.DefaultLocale && translator != nil && len(activeNonEn) > 0
		var splitter *SentenceSplitter
		translatedBuf := make(map[string]*strings.Builder, len(activeNonEn))
		droppedSentence := make(map[string]bool, len(activeNonEn))
		if translateStreaming {
			splitter = &SentenceSplitter{}
			for _, loc := range activeNonEn {
				translatedBuf[loc] = &strings.Builder{}
			}
		}

		if d.streamer == nil {
			continue
		}
		if turn.SenderType == domain.SenderNPC && !turn.PhysicalProvoked {
			turn.PhysicalProvoked = HasPhysicalProvocationCue(extractLatestUserTurnText(history))
		}
		firstChunk := true
		turnStarted := time.Now()
		fullContent, err := d.streamer.StreamTurn(turnCtx, *rc, history, turn, reason, func(chunk string) error {
			evt := domain.WSEvent{
				Type:         "message.stream.delta",
				RoomID:       rc.RoomID,
				CharacterID:  charID,
				MessageID:    msgID,
				SenderType:   turn.SenderType,
				BeatType:     string(turn.BeatType),
				SenderID:     turn.SenderID,
				SenderName:   turn.SenderName,
				SourceLocale: turnTargetLoc,
				Locale:       turnTargetLoc,
				Chunk:        chunk,
				LLMProvider:  turnMeta.Provider,
				LLMModel:     turnMeta.Model,
				LLMFallback:  turnMeta.FallbackUsed,
			}
			if firstChunk {
				firstChunk = false
				evt.LLM = d.LLMStatus()
			}
			if err := d.broker.Publish(turnCtx, rc.RoomID, evt); err != nil {
				return err
			}

			if translateStreaming && splitter != nil {
				// Skip local Ollama during inline streaming translation to prevent re-entrant
				// VRAM lock self-deadlock when Ollama is the active StreamTurn provider.
				inlineTransCtx := WithSkipLocalOllama(turnCtx)
				for _, sentence := range splitter.Push(chunk) {
					sentMap := d.translateToLocalesWithWorldAndGlossary(inlineTransCtx, translator, sentence, domain.DefaultLocale, activeNonEn, wp, roundGlossary)
					for _, loc := range activeNonEn {
						if strings.TrimSpace(sentMap[loc]) == "" {
							droppedSentence[loc] = true
						}
					}
					if len(sentMap) > 0 {
						for loc, tr := range sentMap {
							if b := translatedBuf[loc]; b != nil && tr != "" {
								if b.Len() > 0 {
									b.WriteString(" ")
								}
								b.WriteString(tr)
							}
						}
						_ = d.broker.Publish(turnCtx, rc.RoomID, domain.WSEvent{
							Type:              "message.stream.delta",
							RoomID:            rc.RoomID,
							CharacterID:       charID,
							MessageID:         msgID,
							SenderType:        turn.SenderType,
							BeatType:          string(turn.BeatType),
							SenderID:          turn.SenderID,
							SenderName:        turn.SenderName,
							SourceLocale:      turnTargetLoc,
							ChunkTranslations: sentMap,
							LLMProvider:       turnMeta.Provider,
							LLMModel:          turnMeta.Model,
							LLMFallback:       turnMeta.FallbackUsed,
						})
					}
				}
			}
			return nil
		})
		if err != nil {
			d.recordLLMLogFromMeta(wp.ID, rc.RoomID, string(turn.SenderType), turn.SenderID, turnMeta, "", fullContent, "error", err, time.Since(turnStarted).Milliseconds())
			turnSpan.RecordError(err)
			turnSpan.SetStatus(codes.Error, err.Error())
			turnSpan.End()
			if d.logger != nil {
				d.logger.Error("director.stream_turn_failed", "room_id", rc.RoomID, "speaker", turn.SenderID, "error", err.Error())
			}
			errCtx, errCancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = d.broker.Publish(errCtx, rc.RoomID, domain.WSEvent{
				Type:        "message.stream.error",
				RoomID:      rc.RoomID,
				CharacterID: charID,
				MessageID:   msgID,
				Error:       err.Error(),
			})
			errCancel()
			return generated, err
		}
		if turn.SenderType == domain.SenderNPC {
			fullContent, _ = sanitizeSecretLeakageForLocale(fullContent, turn.KnownFacts, speaker, wp, turnTargetLoc)
			fullContent = maskSequentialNPCContent(fullContent, turn.SenderID, turn.BeatType, npcNameMasks)
			if turn.BeatType == BeatTypeActionOnly {
				fullContent = StripWrappingAsterisks(fullContent)
			}
		} else if turn.SenderType == domain.SenderNarrator {
			fullContent = maskUnrevealedNPCNamesInText(fullContent, "narrator", true, npcNameMasks)
		}
		d.recordLLMLogFromMeta(wp.ID, rc.RoomID, string(turn.SenderType), turn.SenderID, turnMeta, "", fullContent, "ok", nil, time.Since(turnStarted).Milliseconds())
		turnSpan.SetAttributes(attribute.Int("llm.response_chars", len([]rune(fullContent))))
		turnSpan.End()

		usedLocalOllama := strings.EqualFold(strings.TrimSpace(turnMeta.Provider), "ollama") || d.isLocalOllamaActive()
		if translateStreaming && splitter != nil && !usedLocalOllama {
			for _, sentence := range splitter.Flush() {
				sentMap := d.translateToLocalesWithWorldAndGlossary(ctx, translator, sentence, domain.DefaultLocale, activeNonEn, wp, roundGlossary)
				for _, loc := range activeNonEn {
					if strings.TrimSpace(sentMap[loc]) == "" {
						droppedSentence[loc] = true
					}
				}
				if len(sentMap) > 0 {
					for loc, tr := range sentMap {
						if b := translatedBuf[loc]; b != nil && tr != "" {
							if b.Len() > 0 {
								b.WriteString(" ")
							}
							b.WriteString(tr)
						}
					}
					_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
						Type:              "message.stream.delta",
						RoomID:            rc.RoomID,
						CharacterID:       charID,
						MessageID:         msgID,
						SenderType:        turn.SenderType,
						BeatType:          string(turn.BeatType),
						SenderID:          turn.SenderID,
						SenderName:        turn.SenderName,
						SourceLocale:      turnTargetLoc,
						ChunkTranslations: sentMap,
						LLMProvider:       turnMeta.Provider,
						LLMModel:          turnMeta.Model,
						LLMFallback:       turnMeta.FallbackUsed,
					})
				}
			}
		}

		finalTranslations := make(map[string]string, len(activeNonEn))
		var missingAsyncLocales []string
		if translateStreaming {
			var missing []string
			for _, loc := range activeNonEn {
				if b := translatedBuf[loc]; b != nil && !droppedSentence[loc] && strings.TrimSpace(b.String()) != "" {
					finalTranslations[loc] = strings.TrimSpace(b.String())
				} else {
					missing = append(missing, loc)
				}
			}
			// When local Ollama is handling generation, do NOT block persistence & message.stream.end
			// on another synchronous Ollama translation call; persist immediately and translate async.
			if len(missing) > 0 && strings.TrimSpace(fullContent) != "" && !usedLocalOllama {
				for loc, tr := range d.translateToLocalesWithWorldAndGlossary(ctx, translator, fullContent, domain.DefaultLocale, missing, wp, roundGlossary) {
					if tr != "" {
						finalTranslations[loc] = tr
					}
				}
			}
			for _, loc := range activeNonEn {
				if strings.TrimSpace(finalTranslations[loc]) == "" {
					missingAsyncLocales = append(missingAsyncLocales, loc)
				}
			}
			if d.transRepo != nil {
				for loc, tr := range finalTranslations {
					if tr != "" {
						_ = d.transRepo.SaveTranslation(ctx, msgID, loc, tr)
					}
				}
			}
		}

		now := time.Now().UTC().Format(time.RFC3339)
		var senderAvatarPtr *string
		if senderAvatarURL != "" {
			senderAvatarPtr = domain.StrPtr(senderAvatarURL)
		}
		chapID := ""
		if activeChapter != nil {
			chapID = activeChapter.ID
		}
		storedContent := fullContent
		var origPtr *string
		origStr := ""
		if turnTargetLoc != domain.DefaultLocale {
			storedContent = ""
			origPtr = domain.StrPtr(fullContent)
			origStr = fullContent
		}
		completed := domain.Message{
			ID:               msgID,
			WorldID:          wp.ID,
			RoomID:           rc.RoomID,
			ChapterID:        chapID,
			SenderType:       turn.SenderType,
			BeatType:         string(turn.BeatType),
			SenderID:         turn.SenderID,
			SenderName:       domain.StrPtr(turn.SenderName),
			CharacterID:      charID,
			SourceLocale:     turnTargetLoc,
			Content:          storedContent,
			OriginalContent:  origPtr,
			CanonicalContent: storedContent,
			SenderAvatarURL:  senderAvatarPtr,
			SceneSnapshot:    &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        now,
		}
		completed.EntryType = domain.ResolveEntryType(completed, isMajorWorldEvent)

		saveCtx, saveSpan := directorTracer.Start(ctx, "tidb.save_message")
		saveSpan.SetAttributes(attribute.String("db.system", "mysql"), attribute.String("db.operation", "INSERT"), attribute.String("db.sql.table", "chat_messages"))
		if err := d.repo.SaveMessage(saveCtx, completed); err != nil {
			saveSpan.RecordError(err)
			saveSpan.SetStatus(codes.Error, err.Error())
			saveSpan.End()
			errCtx, errCancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = d.broker.Publish(errCtx, rc.RoomID, domain.WSEvent{
				Type:        "message.stream.error",
				RoomID:      rc.RoomID,
				CharacterID: charID,
				MessageID:   msgID,
				Error:       err.Error(),
			})
			errCancel()
			return generated, err
		}
		saveSpan.End()
		if turnTargetLoc != domain.DefaultLocale {
			d.EnsureMessageBackfillAsync(rc.RoomID, []string{completed.ID}, turnTargetLoc, d.otherActiveRoomLocales(ctx, rc.RoomID, turnTargetLoc))
		} else {
			for _, missingLoc := range missingAsyncLocales {
				d.EnsureTranslationsByIDsAsync(rc.RoomID, []string{completed.ID}, missingLoc)
			}
		}
		d.recordMessageParticipants(ctx, completed, *rc, speaker, false)
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, rc.RoomID)
		}

		if turnMeta.Provider == "" {
			if st := d.LLMStatus(); st != nil {
				turnMeta.Provider = st.ActiveProvider
				turnMeta.Model = st.ActiveModel
				turnMeta.FallbackUsed = st.FallbackActive
			}
		}

		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:             "message.stream.end",
			RoomID:           rc.RoomID,
			CharacterID:      charID,
			MessageID:        completed.ID,
			SenderType:       completed.SenderType,
			BeatType:         completed.BeatType,
			SenderID:         completed.SenderID,
			SenderName:       turn.SenderName,
			SenderAvatarURL:  senderAvatarURL,
			StarTimestamp:    sceneCopy.StarTimestamp,
			SourceLocale:     turnTargetLoc,
			Content:          completed.Content,
			CanonicalContent: completed.Content,
			OriginalContent:  origStr,
			Translations:     finalTranslations,
			Scene:            &sceneCopy,
			LLM:              d.LLMStatus(),
			LLMProvider:      turnMeta.Provider,
			LLMModel:         turnMeta.Model,
			LLMFallback:      turnMeta.FallbackUsed,
			CreatedAt:        completed.CreatedAt,
		})

		history = append(history, completed)
		generated = append(generated, completed)
		if completed.SenderType == domain.SenderNPC && turn.NPC != nil && !turn.NPC.CanSpeakDialogue() {
			// Creatures do not generate human internal thoughts or spoken NPC handoffs
		} else if completed.SenderType == domain.SenderNPC && speaker != nil && speaker.ID != "" {
			latestUserText := ""
			for i := len(history) - 1; i >= 0; i-- {
				if history[i].SenderType == domain.SenderUser {
					latestUserText = history[i].EffectiveText()
					break
				}
			}
			d.scheduleTurnSettlement(ctx, *rc, turn, latestUserText, fullContent, speaker, wp)
		}
		if !skipAutoTick {
			speaker, _ = d.incrementConversationTickWithWorld(ctx, rc, speaker, cal, false, wp)
		}
		if completed.SenderType == domain.SenderNPC && turn.BeatType != BeatTypeActionOnly {
			// NPC-to-NPC handoff: if an NPC directly asks/addresses another present NPC,
			// schedule that target NPC to reply immediately (capped at 1 handoff per round).
			if npcHandoffs < maxNPCHandoffsPerRound {
				if nextNPC := findNPCAddressedByNPCReplyWithWorld(rc.NPCs, completed.SenderID, completed.EffectiveText(), finalTranslations, spokenNPCIDs, turns[turnIdx+1:], wp); nextNPC != nil && nextNPC.CanSpeakDialogue() {
					if !nextNPC.IsEngaged {
						for idx := range rc.NPCs {
							if rc.NPCs[idx].ID == nextNPC.ID {
								rc.NPCs[idx].IsEngaged = true
								nextNPC.IsEngaged = true
								break
							}
						}
						d.persistRoomContext(ctx, *rc, nil)
					}
					npcCopy := *nextNPC
					handoffTurn := TurnSpec{
						SenderType: domain.SenderNPC,
						BeatType:   BeatTypeDialogue,
						SenderID:   npcCopy.ID,
						SenderName: npcCopy.Name,
						NPC:        &npcCopy,
						Speaker:    speaker,
					}
					if speaker != nil && speaker.ID != "" && d.knowledgeRepo != nil {
						if facts, kErr := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, wp.ID, handoffTurn.SenderID, speaker.ID, asOfStarTs); kErr == nil {
							handoffTurn.KnownFacts = facts
						}
						rel, mem := d.loadNPCRelationshipAndMemory(ctx, wp.ID, handoffTurn.SenderID, speaker.ID)
						handoffTurn.Relationship = rel
						handoffTurn.MemorySummary = mem
						handoffTurn.RecentThoughts = d.recentInternalThoughtsScoped(ctx, wp.ID, rc.RoomID, handoffTurn.SenderID, speaker.ID)
					}
					turns = append(turns, handoffTurn)
					npcHandoffs++
				}
			}
		}
	}

	return generated, nil
}

func (d *SceneDirector) planTurns(rc domain.RoomContext, includeNarrator bool) []TurnSpec {
	return d.planTurnsWithPriority(rc, includeNarrator, nil)
}

func (d *SceneDirector) planTurnsWithPriority(rc domain.RoomContext, includeNarrator bool, priorityNPCIDs map[string]bool) []TurnSpec {
	return d.planTurnsSelective(rc, includeNarrator, priorityNPCIDs, "", "", nil, nil)
}

func (d *SceneDirector) planTurnsSelective(
	rc domain.RoomContext,
	includeNarrator bool,
	priorityNPCIDs map[string]bool,
	userContent string,
	canonicalContent string,
	llmRespondingNames []string,
	history []domain.Message,
) []TurnSpec {
	return d.planTurnsSelectiveWithWorld(rc, includeNarrator, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, history, nil)
}

func (d *SceneDirector) planTurnsSelectiveWithWorld(
	rc domain.RoomContext,
	includeNarrator bool,
	priorityNPCIDs map[string]bool,
	userContent string,
	canonicalContent string,
	llmRespondingNames []string,
	history []domain.Message,
	wp *domain.WorldPack,
) []TurnSpec {
	focusNPCs := FocusNPCsFromRoster(rc, history, priorityNPCIDs, domain.DefaultFocusNPCsCap)
	focusSet := make(map[string]bool, len(focusNPCs))
	for _, fn := range focusNPCs {
		focusSet[fn.ID] = true
	}
	engaged := make([]domain.NPC, 0, len(rc.NPCs))
	passive := make([]domain.NPC, 0, len(rc.NPCs))
	for _, npc := range rc.NPCs {
		if !npc.IsPresentInScene() {
			continue
		}
		if npc.CanRespondInRound() && focusSet[npc.ID] {
			engaged = append(engaged, npc)
		} else if !npc.CanRespondInRound() && focusSet[npc.ID] {
			passive = append(passive, npc)
		}
	}

	selectedNPCs := d.selectEngagedNPCsForRoundWithWorld(engaged, includeNarrator, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, history, wp)
	isProvoked := HasPhysicalProvocationCue(userContent) || HasPhysicalProvocationCue(canonicalContent)

	if !includeNarrator && (len(selectedNPCs) == 0 || (isProvoked && len(rc.ActiveNPCs()) >= 2 && d.maxTurnsPerRound >= 2)) {
		includeNarrator = true
	}

	turns := make([]TurnSpec, 0, d.maxTurnsPerRound)
	if includeNarrator {
		turns = append(turns, TurnSpec{
			SenderType:  domain.SenderNarrator,
			SenderID:    "narrator",
			SenderName:  "場景旁白",
			PassiveNPCs: passive,
		})
	}
	for i := range selectedNPCs {
		if len(turns) >= d.maxTurnsPerRound {
			break
		}
		npc := selectedNPCs[i]
		bt := BeatTypeDialogue
		if !npc.CanSpeakDialogue() {
			bt = BeatTypeActionOnly
		} else if isProvoked {
			bt = BeatTypeInterrupt
		}
		turns = append(turns, TurnSpec{
			SenderType:       domain.SenderNPC,
			BeatType:         bt,
			SenderID:         npc.ID,
			SenderName:       npc.Name,
			NPC:              &npc,
			PhysicalProvoked: isProvoked,
		})
	}
	return turns
}

func (d *SceneDirector) selectEngagedNPCsForRound(
	engaged []domain.NPC,
	includeNarrator bool,
	priorityNPCIDs map[string]bool,
	userContent string,
	canonicalContent string,
	llmRespondingNames []string,
	history []domain.Message,
) []domain.NPC {
	return d.selectEngagedNPCsForRoundWithWorld(engaged, includeNarrator, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, history, nil)
}

func (d *SceneDirector) selectEngagedNPCsForRoundWithWorld(
	engaged []domain.NPC,
	includeNarrator bool,
	priorityNPCIDs map[string]bool,
	userContent string,
	canonicalContent string,
	llmRespondingNames []string,
	history []domain.Message,
	wp *domain.WorldPack,
) []domain.NPC {
	if len(engaged) == 0 {
		return nil
	}
	pack := resolveWorldPackPtr(wp)

	isGroupAddress := hasGroupAddressCue(userContent) || hasGroupAddressCue(canonicalContent)
	targeted := make([]domain.NPC, 0, len(engaged))
	seen := make(map[string]bool, len(engaged))

	// 1. Newly spawned or newly engaged NPCs in this round always get priority
	for _, npc := range engaged {
		if priorityNPCIDs[npc.ID] {
			targeted = append(targeted, npc)
			seen[npc.ID] = true
		}
	}

	// 2. Directly addressed NPCs in user message
	for _, npc := range engaged {
		if seen[npc.ID] {
			continue
		}
		if isNPCAddressedInMessageWithWorld(npc, userContent, &pack) || (canonicalContent != "" && canonicalContent != userContent && isNPCAddressedInMessageWithWorld(npc, canonicalContent, &pack)) {
			targeted = append(targeted, npc)
			seen[npc.ID] = true
		}
	}

	if len(targeted) > 1 && !isGroupAddress {
		filtered := filterOutNegatedNPCsWithWorld(targeted, userContent, canonicalContent, &pack)
		if len(filtered) > 0 {
			targeted = filtered
		}
	}

	if len(targeted) > 0 && !isGroupAddress {
		return targeted
	}

	// 3. Group address ("各位", "大家", "everyone"): allow up to 2 NPCs
	if isGroupAddress {
		out := append([]domain.NPC(nil), targeted...)
		capCount := d.maxTurnsPerRound
		if capCount > 2 {
			capCount = 2
		}
		if capCount < len(out) {
			capCount = len(out)
		}
		for _, npc := range engaged {
			if len(out) >= capCount {
				break
			}
			if seen[npc.ID] {
				continue
			}
			out = append(out, npc)
			seen[npc.ID] = true
		}
		return out
	}

	// 4. LLM-selected speakers (0 to 2) when no specific target was matched
	if len(llmRespondingNames) > 0 {
		var out []domain.NPC
		for _, npc := range engaged {
			if isNPCAliasInList(npc, llmRespondingNames) {
				out = append(out, npc)
				if len(out) >= 2 {
					return out
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// 5. Major scene/time transition with no single target: allow up to 2 NPCs to react
	if includeNarrator && len(llmRespondingNames) == 0 {
		capCount := d.maxTurnsPerRound
		if capCount > 2 {
			capCount = 2
		}
		if len(engaged) <= capCount {
			return engaged
		}
		return engaged[:capCount]
	}

	// 6. General unaddressed follow-up: stay with the NPC currently conversing with the player
	// so multi-turn 1-on-1 dialogue flows naturally instead of forcing random bystanders to interrupt.
	lastNPCID := ""
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].SenderType == domain.SenderNPC && history[i].SenderID != "" {
			lastNPCID = history[i].SenderID
			break
		}
	}
	if lastNPCID != "" {
		for _, npc := range engaged {
			if npc.ID == lastNPCID {
				return []domain.NPC{npc}
			}
		}
	}
	return []domain.NPC{engaged[0]}
}

func filterOutNegatedNPCs(targeted []domain.NPC, userContent, canonicalContent string) []domain.NPC {
	return filterOutNegatedNPCsWithWorld(targeted, userContent, canonicalContent, nil)
}

func filterOutNegatedNPCsWithWorld(targeted []domain.NPC, userContent, canonicalContent string, wp *domain.WorldPack) []domain.NPC {
	var kept []domain.NPC
	for _, npc := range targeted {
		if isNPCNegatedInMessageWithWorld(npc, userContent, wp) || (canonicalContent != "" && isNPCNegatedInMessageWithWorld(npc, canonicalContent, wp)) {
			continue
		}
		kept = append(kept, npc)
	}
	return kept
}

func isNPCNegatedInMessage(npc domain.NPC, content string) bool {
	return isNPCNegatedInMessageWithWorld(npc, content, nil)
}

func isNPCNegatedInMessageWithWorld(npc domain.NPC, content string, wp *domain.WorldPack) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	// Split on clause boundaries so "不是問你，流浪劍士，我在問精靈" only negates the clause containing 流浪劍士
	clauses := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '。' || r == '！' || r == '？' || r == '!' || r == '?' || r == ';' || r == '；' || r == '\n'
	})
	negMarkers := []string{
		"不是問你", "不是在問你", "沒問你", "不是跟你說", "不是叫你", "別插嘴", "不要插嘴",
		"not asking you", "wasn't asking you", "didn't ask you", "not talking to you",
	}
	for _, clause := range clauses {
		// Further split around positive redirection ("我在問" / "I am asking" / "I'm asking")
		posSplit := clause
		lowerClause := strings.ToLower(clause)
		for _, redir := range []string{"我在問", "我問的是", "i am asking", "i'm asking", "i was asking"} {
			if idx := strings.Index(lowerClause, redir); idx > 0 {
				posSplit = clause[:idx]
				break
			}
		}
		lowerNeg := strings.ToLower(posSplit)
		hasNeg := false
		for _, m := range negMarkers {
			if strings.Contains(lowerNeg, m) {
				hasNeg = true
				break
			}
		}
		if hasNeg && isNPCAddressedInMessageWithWorld(npc, posSplit, wp) {
			return true
		}
	}
	return false
}

func hasGroupAddressCue(content string) bool {
	lower := strings.ToLower(strings.TrimSpace(content))
	if lower == "" {
		return false
	}
	for _, cue := range []string{"各位", "大家", "你們", "諸位", "所有人", "everyone", "everybody", "all of you", "皆さん", "みなさん"} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func isNPCAddressedInMessage(npc domain.NPC, content string) bool {
	return isNPCAddressedInMessageWithWorld(npc, content, nil)
}

func isNPCAddressedInMessageWithWorld(npc domain.NPC, content string, wp *domain.WorldPack) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	pack := resolveWorldPackPtr(wp)
	lower := strings.ToLower(trimmed)
	allRaceTerms := collectWorldRaceTerms(pack)
	for _, alias := range npc.AllNames() {
		lowerAlias := strings.ToLower(alias)
		if isPureASCII(alias) {
			if containsTermGuarded(lower, alias, allRaceTerms) {
				return true
			}
		} else if strings.Contains(lower, lowerAlias) {
			return true
		}
		if short := shortNPCAlias(alias); short != "" {
			if containsTermGuarded(lower, short, allRaceTerms) {
				return true
			}
		}
		for _, sep := range []string{"・", " · "} {
			if idx := strings.Index(alias, sep); idx > 0 {
				prefix := strings.TrimSpace(alias[:idx])
				if prefix != "" && containsTermSafe(lower, strings.ToLower(prefix)) {
					return true
				}
			}
		}
	}
	originFallback := pack.OriginFallbackLabel()
	if npc.RPGClass != "" && npc.RPGClass != originFallback && containsTermSafe(lower, strings.ToLower(npc.RPGClass)) {
		return true
	}

	// Match WorldPack role aliases & occupation baselines generically without hardcoding NPC IDs.
	for _, rule := range pack.GenreRules.RoleAliases {
		if rule.Keyword == "" {
			continue
		}
		matchesRole := (npc.RPGClass != "" && npc.RPGClass != originFallback && strings.EqualFold(rule.Role, npc.RPGClass)) ||
			(rule.Role != "" && strings.Contains(strings.ToLower(npc.Name), strings.ToLower(rule.Role)))
		if !matchesRole {
			continue
		}
		if rule.Race != "" && npc.Race != "" && !strings.EqualFold(rule.Race, npc.Race) && anyOtherRaceMentionedInMessage(npc.Race, lower, pack) {
			continue
		}
		if containsTermSafe(lower, strings.ToLower(rule.Keyword)) {
			return true
		}
	}
	for _, bas := range pack.OccupationBaselines {
		if npc.RPGClass == "" || npc.RPGClass == originFallback {
			continue
		}
		if !strings.EqualFold(bas.Label, npc.RPGClass) && !strings.EqualFold(bas.Key, npc.RPGClass) {
			continue
		}
		if bas.Key != "" && containsTermSafe(lower, strings.ToLower(bas.Key)) {
			return true
		}
		for _, tr := range bas.Translations {
			if tr != "" && containsTermSafe(lower, strings.ToLower(tr)) {
				return true
			}
		}
	}

	if matchesNPCRaceInMessageWithWorld(npc.Race, lower, &pack) {
		return true
	}
	return false
}

func collectWorldRaceTerms(pack domain.WorldPack) []string {
	var out []string
	seen := make(map[string]struct{})
	add := func(s string) {
		s = strings.ToLower(strings.TrimSpace(s))
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	for _, r := range pack.Races {
		add(r.Label)
		add(strings.ReplaceAll(r.Key, "_", "-"))
		add(strings.ReplaceAll(r.Key, "_", " "))
		for _, tr := range r.Translations {
			add(tr)
		}
	}
	return out
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return len(s) > 0
}

func containsTermSafe(lowerText, lowerTerm string) bool {
	if lowerTerm == "" || lowerText == "" {
		return false
	}
	if isPureASCII(lowerTerm) {
		return containsEnglishWord(lowerText, lowerTerm)
	}
	return strings.Contains(lowerText, lowerTerm)
}

func containsTermGuarded(lowerText, term string, allTerms []string) bool {
	lowerTerm := strings.ToLower(strings.TrimSpace(term))
	if lowerTerm == "" {
		return false
	}
	stripped := lowerText
	for _, other := range allTerms {
		if other != lowerTerm && len(other) > len(lowerTerm) && strings.Contains(other, lowerTerm) {
			stripped = strings.ReplaceAll(stripped, other, "")
		}
	}
	return containsTermSafe(stripped, lowerTerm)
}

func anyOtherRaceMentionedInMessage(npcRace, lowerText string, pack domain.WorldPack) bool {
	defaultRace := pack.DefaultRaceLabel()
	allTerms := collectWorldRaceTerms(pack)
	for _, r := range pack.Races {
		if strings.EqualFold(r.Label, npcRace) || strings.EqualFold(r.Key, npcRace) || strings.EqualFold(r.Label, defaultRace) {
			continue
		}
		candidates := []string{r.Label, strings.ReplaceAll(r.Key, "_", "-"), strings.ReplaceAll(r.Key, "_", " ")}
		for _, tr := range r.Translations {
			candidates = append(candidates, tr)
		}
		for _, cand := range candidates {
			if containsTermGuarded(lowerText, cand, allTerms) {
				return true
			}
		}
	}
	return false
}

func matchesNPCRaceInMessage(race, lowerContent string) bool {
	return matchesNPCRaceInMessageWithWorld(race, lowerContent, nil)
}

func matchesNPCRaceInMessageWithWorld(race, lowerContent string, wp *domain.WorldPack) bool {
	trimmedRace := strings.TrimSpace(race)
	if trimmedRace == "" {
		return false
	}
	pack := resolveWorldPackPtr(wp)
	if strings.EqualFold(trimmedRace, pack.DefaultRaceLabel()) {
		return false
	}
	r, ok := pack.FindRace(trimmedRace)
	if !ok {
		return containsTermSafe(lowerContent, strings.ToLower(trimmedRace))
	}
	if strings.EqualFold(r.Label, pack.DefaultRaceLabel()) {
		return false
	}
	allTerms := collectWorldRaceTerms(pack)
	candidates := []string{trimmedRace, r.Label, strings.ReplaceAll(r.Key, "_", "-"), strings.ReplaceAll(r.Key, "_", " ")}
	for _, tr := range r.Translations {
		candidates = append(candidates, tr)
	}
	for _, rule := range pack.GenreRules.RoleAliases {
		if rule.Keyword != "" && (strings.EqualFold(rule.Race, r.Label) || strings.EqualFold(rule.Race, r.Key)) {
			// Include race-specific aliases such as "female elf" / "male elf" when Role matches a race variant
			if rule.Role == "" || strings.Contains(strings.ToLower(rule.Role), strings.ToLower(r.Label)) {
				candidates = append(candidates, rule.Keyword)
			}
		}
	}
	for _, cand := range candidates {
		if containsTermGuarded(lowerContent, cand, allTerms) {
			return true
		}
	}
	return false
}

func containsEnglishWord(lowerText, word string) bool {
	if word == "" || lowerText == "" {
		return false
	}
	offset := 0
	for {
		idx := strings.Index(lowerText[offset:], word)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(word)
		leftOK := start == 0 || !isASCIIAlphaNum(lowerText[start-1])
		rightOK := end == len(lowerText) || !isASCIIAlphaNum(lowerText[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

func isASCIIAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func hasNPCHandoffCue(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, cue := range []string{
		"?", "？", "嗎", "呢", "如何", "覺得", "推薦", "怎麼看", "怎麼說", "說說", "告訴",
		"what do you", "would you", "could you", "do you have", "how about", "tell us", "recommend", "right?",
	} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func findNPCAddressedByNPCReply(
	npcs []domain.NPC,
	senderID string,
	canonicalContent string,
	translations map[string]string,
	spokenNPCIDs map[string]bool,
	remainingTurns []TurnSpec,
) *domain.NPC {
	return findNPCAddressedByNPCReplyWithWorld(npcs, senderID, canonicalContent, translations, spokenNPCIDs, remainingTurns, nil)
}

func findNPCAddressedByNPCReplyWithWorld(
	npcs []domain.NPC,
	senderID string,
	canonicalContent string,
	translations map[string]string,
	spokenNPCIDs map[string]bool,
	remainingTurns []TurnSpec,
	wp *domain.WorldPack,
) *domain.NPC {
	candidates := []string{canonicalContent}
	for _, tr := range translations {
		if strings.TrimSpace(tr) != "" {
			candidates = append(candidates, tr)
		}
	}
	hasCue := false
	for _, txt := range candidates {
		if hasNPCHandoffCue(txt) {
			hasCue = true
			break
		}
	}
	if !hasCue {
		return nil
	}

	alreadyQueued := make(map[string]bool, len(remainingTurns))
	for _, rt := range remainingTurns {
		if rt.SenderType == domain.SenderNPC && rt.SenderID != "" {
			alreadyQueued[rt.SenderID] = true
		}
	}

	// Prefer engaged NPCs first, then passive present NPCs
	for _, preferEngaged := range []bool{true, false} {
		for i := range npcs {
			npc := npcs[i]
			if npc.ID == senderID || spokenNPCIDs[npc.ID] || alreadyQueued[npc.ID] || !npc.IsPresentInScene() {
				continue
			}
			if npc.IsEngaged != preferEngaged {
				continue
			}
			for _, txt := range candidates {
				if isNPCAddressedInMessageWithWorld(npc, txt, wp) {
					matched := npc
					return &matched
				}
			}
		}
	}
	return nil
}

const autoTickMessageInterval = 3

func (d *SceneDirector) incrementConversationTick(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	cal domain.CalendarConfig,
	skipAdvance bool,
) (*domain.PlayerCharacterContext, bool) {
	return d.incrementConversationTickWithWorld(ctx, rc, speaker, cal, skipAdvance, nil)
}

func (d *SceneDirector) incrementConversationTickWithWorld(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	cal domain.CalendarConfig,
	skipAdvance bool,
	wp *domain.WorldPack,
) (*domain.PlayerCharacterContext, bool) {
	if rc == nil {
		return speaker, false
	}
	pack := resolveWorldPackPtr(wp)
	if wp == nil && rc.WorldID != "" {
		pack = resolveWorldPackPtr(d.resolveWorldPack(ctx, rc.WorldID))
	}
	sessionKey := roomSessionKey(rc.RoomID, rc.CharacterID)
	if skipAdvance {
		rc.MessageCountSinceTick = 0
		snapshot := rc.Clone()
		d.mu.Lock()
		d.rooms[sessionKey] = snapshot
		d.mu.Unlock()
		if d.roomStateCache != nil {
			_ = d.roomStateCache.PutRoomState(ctx, sessionKey, snapshot.Clone(), 6*time.Hour)
		}
		return speaker, false
	}

	rc.MessageCountSinceTick++
	if rc.MessageCountSinceTick < autoTickMessageInterval {
		snapshot := rc.Clone()
		d.mu.Lock()
		d.rooms[sessionKey] = snapshot
		d.mu.Unlock()
		if d.roomStateCache != nil {
			_ = d.roomStateCache.PutRoomState(ctx, sessionKey, snapshot.Clone(), 6*time.Hour)
		}
		return speaker, false
	}

	rc.MessageCountSinceTick -= autoTickMessageInterval
	base := pack.DefaultStartTime()
	if rc.Scene.StarTime != nil {
		base = rc.Scene.StarTime.Normalize()
	}
	nextST := base.Advance(0, 0, 0, 1)
	domain.SyncSceneCalendar(&rc.Scene, nextST, cal)

	charID := ""
	if speaker != nil && speaker.ID != "" {
		charID = speaker.ID
		if d.knowledgeRepo != nil {
			if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, speaker.ID, nextST); err == nil && updated != nil {
				speaker = updated
			}
		}
	}

	snapshot := rc.Clone()
	d.mu.Lock()
	d.rooms[roomSessionKey(rc.RoomID, charID)] = snapshot
	d.mu.Unlock()
	d.persistRoomContext(ctx, snapshot.Clone(), nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           rc.RoomID,
		CharacterID:      charID,
		Scene:            &sceneCopy,
		NPCs:             d.ProjectSidebarNPCs(ctx, *rc, sceneCopy.StarTimestamp),
		LocationHistory:  append([]string(nil), rc.LocationHistory...),
		TransitionReason: "對話自然推進 1 分鐘",
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	})
	return speaker, true
}

func engagedNPCIDSet(rc domain.RoomContext) map[string]bool {
	out := make(map[string]bool, len(rc.NPCs))
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && npc.CanRespondInRound() {
			out[npc.ID] = true
		}
	}
	return out
}

func newlyEngagedNPCIDs(rc domain.RoomContext, before map[string]bool) map[string]bool {
	out := make(map[string]bool)
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && npc.CanRespondInRound() && !before[npc.ID] {
			out[npc.ID] = true
		}
	}
	return out
}

func (d *SceneDirector) evaluateNarrativeSceneTransition(
	ctx context.Context,
	rc *domain.RoomContext,
	content string,
	canonicalContent string,
	cal domain.CalendarConfig,
	advanceClock bool,
) (sceneChanged bool, npcChanged bool, reason string, newlySpawned []domain.NPC, respondingNames []string) {
	return d.evaluateNarrativeSceneTransitionWithWorld(ctx, rc, content, canonicalContent, cal, advanceClock, nil)
}

func (d *SceneDirector) evaluateNarrativeSceneTransitionWithWorld(
	ctx context.Context,
	rc *domain.RoomContext,
	content string,
	canonicalContent string,
	cal domain.CalendarConfig,
	advanceClock bool,
	wp *domain.WorldPack,
) (sceneChanged bool, npcChanged bool, reason string, newlySpawned []domain.NPC, respondingNames []string) {
	return d.evaluateNarrativeSceneTransitionWithWorldAndForce(ctx, rc, content, canonicalContent, cal, advanceClock, false, wp)
}

func (d *SceneDirector) evaluateSceneTransitionDeltaOnlyWithForce(
	ctx context.Context,
	rc *domain.RoomContext,
	content string,
	canonicalContent string,
	forceEvaluate bool,
	wp *domain.WorldPack,
) (delta *SceneTransitionDelta, worldNPCs []domain.NPC, inCooldown bool) {
	if rc == nil {
		return nil, nil, false
	}
	pack := resolveWorldPackPtr(wp)
	if wp == nil && rc.WorldID != "" {
		pack = resolveWorldPackPtr(d.resolveWorldPack(ctx, rc.WorldID))
	}

	hasPassive := false
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && !npc.CanRespondInRound() {
			hasPassive = true
			break
		}
	}

	heuristicNPCFallback := func() *SceneTransitionDelta {
		h := DetectSceneTransitionHeuristicWithWorld(content, *rc, &pack)
		if len(h.SpawnedNPCs) == 0 && canonicalContent != "" && canonicalContent != content {
			h = DetectSceneTransitionHeuristicWithWorld(canonicalContent, *rc, &pack)
		}
		if len(h.SpawnedNPCs) == 0 && isWaitingForReplyMessage(content) {
			if recent, err := d.repo.FetchCursorPage(ctx, rc.RoomID, "", 6); err == nil {
				for _, m := range recent {
					if m.SenderType != domain.SenderUser {
						continue
					}
					probeText := m.Content
					if m.OriginalContent != nil && *m.OriginalContent != "" {
						probeText = *m.OriginalContent
					}
					prev := DetectSceneTransitionHeuristicWithWorld(probeText, *rc, &pack)
					if len(prev.SpawnedNPCs) > 0 {
						h.SpawnedNPCs = prev.SpawnedNPCs
						for _, sp := range prev.SpawnedNPCs {
							h.EngagedNPCNames = append(h.EngagedNPCNames, sp.Name)
						}
						break
					}
				}
			}
		}
		if len(h.SpawnedNPCs) == 0 && len(h.EngagedNPCNames) == 0 {
			return nil
		}
		h.IsTransition = false
		h.Location = ""
		h.Weather = ""
		h.TimeOfDay = ""
		h.Atmosphere = ""
		h.Reason = ""
		return h
	}

	worldNPCs = d.listWorldNPCsForScene(ctx, pack.ID)

	if !forceEvaluate && !ShouldEvaluateSceneTransitionWithWorld(content, hasPassive, &pack) {
		if isWaitingForReplyMessage(content) {
			if fb := heuristicNPCFallback(); fb != nil {
				return fb, worldNPCs, false
			}
		}
		return nil, worldNPCs, false
	}

	d.mu.RLock()
	lastAt := d.lastAutoTransition[rc.RoomID]
	cooldown := d.transitionCooldown
	timeout := d.transitionTimeout
	d.mu.RUnlock()

	if cooldown > 0 && !lastAt.IsZero() && time.Since(lastAt) < cooldown {
		return heuristicNPCFallback(), worldNPCs, true
	}

	if d.completer == nil {
		return DetectSceneTransitionHeuristicWithWorld(content, *rc, &pack), worldNPCs, false
	}
	var recentDesc []domain.Message
	var err error
	if d.knowledgeRepo != nil && rc.Scene.StarTimestamp > 0 {
		recentDesc, err = d.knowledgeRepo.FetchMessagesByCausality(ctx, rc.RoomID, rc.Scene.StarTimestamp, 6)
	} else {
		recentDesc, err = d.repo.FetchCursorPage(ctx, rc.RoomID, "", 6)
	}
	var history []domain.Message
	if err == nil {
		history = reverseMessages(recentDesc)
	}

	sysPrompt, userPrompt := BuildSceneTransitionPromptsWithWorldAndRoster(*rc, history, content, worldNPCs, &pack)
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	if timeout >= 2*time.Second {
		timeout = d.effectiveLLMTimeout(timeout)
	}
	tCtx, cancel := context.WithTimeout(ctx, timeout)
	rawJSON, err := d.completer.Complete(WithOllamaFormat(tCtx, "json"), sysPrompt, userPrompt)
	cancel()
	if err != nil {
		if d.logger != nil {
			d.logger.Warn("director.scene_transition_llm_fallback", "room_id", rc.RoomID, "error", err.Error())
		}
		return heuristicNPCFallback(), worldNPCs, false
	}
	parsed, err := ParseSceneTransitionDelta(rawJSON)
	if err != nil {
		if d.logger != nil {
			d.logger.Warn("director.scene_transition_parse_failed", "room_id", rc.RoomID, "error", err.Error())
		}
		return heuristicNPCFallback(), worldNPCs, false
	}
	return parsed, worldNPCs, false
}

func (d *SceneDirector) evaluateNarrativeSceneTransitionWithWorldAndForce(
	ctx context.Context,
	rc *domain.RoomContext,
	content string,
	canonicalContent string,
	cal domain.CalendarConfig,
	advanceClock bool,
	forceEvaluate bool,
	wp *domain.WorldPack,
) (sceneChanged bool, npcChanged bool, reason string, newlySpawned []domain.NPC, respondingNames []string) {
	if rc == nil {
		return false, false, "", nil, nil
	}
	pack := resolveWorldPackPtr(wp)
	if wp == nil && rc.WorldID != "" {
		pack = resolveWorldPackPtr(d.resolveWorldPack(ctx, rc.WorldID))
	}
	delta, worldNPCs, inCooldown := d.evaluateSceneTransitionDeltaOnlyWithForce(ctx, rc, content, canonicalContent, forceEvaluate, &pack)
	if delta == nil {
		if markEngagedNPCsWithWorld(rc, content, nil, &pack) {
			return false, true, "", nil, nil
		}
		return false, false, "", nil, nil
	}
	sceneChanged, newlySpawned, npcChanged = ApplySceneTransitionToRoomWithWorldAndRoster(rc, delta, content, rc.Scene.StarTimestamp, cal, advanceClock, worldNPCs, &pack)
	if len(newlySpawned) > 0 {
		d.enrichSpawnedNPCNames(ctx, rc, newlySpawned, &pack)
	}
	if sceneChanged && !inCooldown {
		d.mu.Lock()
		d.lastAutoTransition[rc.RoomID] = time.Now()
		d.mu.Unlock()
		reason = fallbackStr(delta.Reason, "場景環境隨劇情變化")
	}
	return sceneChanged, npcChanged, reason, newlySpawned, delta.RespondingNPCNames
}

func isWaitingForReplyMessage(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	for _, kw := range []string{"等待", "等等", "等她", "等他", "回復", "回覆", "回應", "不放棄"} {
		if strings.Contains(trimmed, kw) {
			return true
		}
	}
	return false
}

func (d *SceneDirector) applyCharacterScheduleAndLocationFilter(ctx context.Context, rc *domain.RoomContext, speaker *domain.PlayerCharacterContext, wp *domain.WorldPack) bool {
	if rc == nil || len(rc.NPCs) == 0 {
		return false
	}
	charID := strings.TrimSpace(rc.CharacterID)
	if charID == "" && speaker != nil {
		charID = strings.TrimSpace(speaker.ID)
	}
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	var rels map[string]*domain.NPCPlayerRelationship
	if charID != "" && d.relRepo != nil {
		rels = make(map[string]*domain.NPCPlayerRelationship, len(rc.NPCs))
		for _, n := range rc.NPCs {
			if rel, err := d.relRepo.GetRelationship(ctx, worldID, n.ID, charID); err == nil && rel != nil {
				rels[n.ID] = rel
			}
		}
	}
	asOfTs := rc.Scene.StarTimestamp
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		asOfTs = speaker.CurrentStarTimestamp
	}
	return d.applyNPCTimelineAndSchedule(ctx, rc, worldID, asOfTs, rels, wp)
}

func (d *SceneDirector) listWorldNPCsForScene(ctx context.Context, worldID string) []domain.NPC {
	if d == nil || d.timelineRepo == nil {
		return nil
	}
	if lookup, ok := d.timelineRepo.(repository.WorldNPCLookupRepository); ok {
		list, err := lookup.ListWorldNPCs(ctx, fallbackStr(worldID, domain.DefaultWorldID))
		if err == nil {
			return list
		}
	}
	return nil
}

func (d *SceneDirector) persistRoomContext(ctx context.Context, rc domain.RoomContext, newlySpawned []domain.NPC) {
	_ = d.persistRoomContextInPlace(ctx, &rc, newlySpawned)
}

func (d *SceneDirector) persistRoomContextInPlace(ctx context.Context, rc *domain.RoomContext, newlySpawned []domain.NPC) map[string]struct{} {
	if rc == nil {
		return nil
	}
	if d.knowledgeRepo != nil && rc.CharacterID == "" {
		_ = d.knowledgeRepo.SaveRoomScene(ctx, rc.RoomID, rc.Scene)
	}
	failedSpawnIDs := make(map[string]struct{})
	if d.roomNPCRepo != nil {
		for _, n := range newlySpawned {
			if err := d.roomNPCRepo.UpsertRoomNPC(ctx, rc.RoomID, n); err != nil {
				failedSpawnIDs[n.ID] = struct{}{}
				if d.logger != nil {
					d.logger.Error("director.upsert_room_npc_failed",
						"context", "newly_spawned",
						"room_id", rc.RoomID,
						"npc_id", n.ID,
						"npc_name", n.Name,
						"error", err.Error(),
					)
				}
				continue
			}
			if n.InitialMutableAppearance != nil && d.timelineRepo != nil {
				effTs := n.DiscoveredStarTimestamp
				if effTs <= 0 {
					effTs = rc.Scene.StarTimestamp
				}
				effST := domain.StarTimeFromTimestamp(effTs)
				var payloadMap map[string]any
				if b, mErr := json.Marshal(n.InitialMutableAppearance); mErr == nil {
					_ = json.Unmarshal(b, &payloadMap)
				}
				if len(payloadMap) > 0 {
					if _, tErr := d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
						WorldID:                fallbackStr(n.WorldID, fallbackStr(rc.WorldID, domain.DefaultWorldID)),
						EntityType:             domain.EntityTypeActorAppearanceState,
						EntityID:               n.ID,
						TargetStatus:           domain.EntityStatusActive,
						StatePayload:           payloadMap,
						SummaryEN:              "Initial appearance traits",
						SummaryOriginal:        "初始外觀特徵",
						SourceLocale:           "zh-TW",
						EffectiveStarTime:      &effST,
						EffectiveStarTimestamp: effTs,
					}); tErr != nil && d.logger != nil {
						d.logger.Warn("director.persist_initial_appearance_failed",
							"room_id", rc.RoomID,
							"npc_id", n.ID,
							"error", tErr.Error(),
						)
					}
				}
			}
		}
		if len(failedSpawnIDs) > 0 && len(rc.NPCs) > 0 {
			filtered := make([]domain.NPC, 0, len(rc.NPCs))
			for _, n := range rc.NPCs {
				if _, failed := failedSpawnIDs[n.ID]; !failed {
					filtered = append(filtered, n)
				}
			}
			rc.NPCs = filtered
		}
		if rc.CharacterID == "" {
			if err := d.roomNPCRepo.SaveRoomNPCStates(ctx, rc.RoomID, rc.NPCs); err != nil && d.logger != nil {
				d.logger.Warn("director.save_room_npc_states_failed",
					"room_id", rc.RoomID,
					"npc_count", len(rc.NPCs),
					"error", err.Error(),
				)
			}
		}
	}
	sessKey := roomSessionKey(rc.RoomID, rc.CharacterID)
	d.mu.Lock()
	if d.rooms == nil {
		d.rooms = make(map[string]domain.RoomContext)
	}
	d.rooms[sessKey] = rc.Clone()
	d.mu.Unlock()
	if d.roomStateCache != nil {
		_ = d.roomStateCache.PutRoomState(ctx, sessKey, rc.Clone(), 6*time.Hour)
	}
	return failedSpawnIDs
}

func reverseMessages(in []domain.Message) []domain.Message {
	out := make([]domain.Message, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}

func filterNonEnglishLocales(locales []string) []string {
	seen := make(map[string]struct{}, len(locales))
	var out []string
	for _, raw := range locales {
		loc := domain.NormalizeLocale(raw)
		if loc == domain.DefaultLocale {
			continue
		}
		if _, ok := seen[loc]; ok {
			continue
		}
		seen[loc] = struct{}{}
		out = append(out, loc)
	}
	return out
}

func translateTextWithWorld(ctx context.Context, t Translator, text, srcLocale, dstLocale string, wp *domain.WorldPack) (string, error) {
	return translateTextWithWorldAndGlossary(ctx, t, text, srcLocale, dstLocale, wp, nil)
}

func translateTextWithWorldAndGlossary(ctx context.Context, t Translator, text, srcLocale, dstLocale string, wp *domain.WorldPack, glossary []GlossaryEntry) (string, error) {
	if gat, ok := t.(GlossaryAwareTranslator); ok && (wp != nil || len(glossary) > 0) {
		return gat.TranslateWithWorldAndGlossary(ctx, text, srcLocale, dstLocale, wp, glossary)
	}
	if wat, ok := t.(WorldAwareTranslator); ok && wp != nil {
		return wat.TranslateWithWorld(ctx, text, srcLocale, dstLocale, wp)
	}
	return t.Translate(ctx, text, srcLocale, dstLocale)
}

func (d *SceneDirector) translateWithFallback(ctx context.Context, text, srcLocale, dstLocale string) string {
	return d.translateWithFallbackWorldAndGlossary(ctx, text, srcLocale, dstLocale, nil, nil)
}

func (d *SceneDirector) translateWithFallbackWorld(ctx context.Context, text, srcLocale, dstLocale string, wp *domain.WorldPack) string {
	return d.translateWithFallbackWorldAndGlossary(ctx, text, srcLocale, dstLocale, wp, nil)
}

func (d *SceneDirector) translateWithFallbackWorldAndGlossary(ctx context.Context, text, srcLocale, dstLocale string, wp *domain.WorldPack, glossary []GlossaryEntry) string {
	t := d.getTranslator()
	if t == nil || strings.TrimSpace(text) == "" {
		return text
	}
	tCtx, cancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(15*time.Second))
	defer cancel()
	translated, err := translateTextWithWorldAndGlossary(tCtx, t, text, srcLocale, dstLocale, wp, glossary)
	if err != nil {
		if d.logger != nil {
			d.logger.Warn("director.translate_failed", "src", srcLocale, "dst", dstLocale, "error", err.Error())
		}
		return text
	}
	if strings.TrimSpace(translated) == "" {
		return text
	}
	return translated
}

func (d *SceneDirector) translateToLocales(
	ctx context.Context,
	t Translator,
	text, srcLocale string,
	targets []string,
) map[string]string {
	return d.translateToLocalesWithWorldAndGlossary(ctx, t, text, srcLocale, targets, nil, nil)
}

func (d *SceneDirector) translateToLocalesWithWorld(
	ctx context.Context,
	t Translator,
	text, srcLocale string,
	targets []string,
	wp *domain.WorldPack,
) map[string]string {
	return d.translateToLocalesWithWorldAndGlossary(ctx, t, text, srcLocale, targets, wp, nil)
}

func (d *SceneDirector) translateToLocalesWithWorldAndGlossary(
	ctx context.Context,
	t Translator,
	text, srcLocale string,
	targets []string,
	wp *domain.WorldPack,
	glossary []GlossaryEntry,
) map[string]string {
	if t == nil || strings.TrimSpace(text) == "" || len(targets) == 0 {
		return nil
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out = make(map[string]string, len(targets))
	)
	for _, loc := range targets {
		norm := domain.NormalizeLocale(loc)
		if norm == srcLocale || norm == "" {
			continue
		}
		wg.Add(1)
		go func(target string) {
			defer wg.Done()
			tCtx, cancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(15*time.Second))
			defer cancel()
			tr, err := translateTextWithWorldAndGlossary(tCtx, t, text, srcLocale, target, wp, glossary)
			if err != nil {
				if d.logger != nil {
					d.logger.Warn("director.translate_target_failed", "dst", target, "error", err.Error())
				}
				return
			}
			if strings.TrimSpace(tr) != "" {
				mu.Lock()
				out[target] = strings.TrimSpace(tr)
				mu.Unlock()
			}
		}(norm)
	}
	wg.Wait()
	return out
}

func (d *SceneDirector) translateAndPersistForActiveLocales(
	ctx context.Context,
	roomID, messageID, canonicalText, srcLocale, originalText string,
) map[string]string {
	return d.translateAndPersistForActiveLocalesWithWorldAndGlossary(ctx, roomID, messageID, canonicalText, srcLocale, originalText, nil, nil)
}

func (d *SceneDirector) translateAndPersistForActiveLocalesWithWorld(
	ctx context.Context,
	roomID, messageID, canonicalText, srcLocale, originalText string,
	wp *domain.WorldPack,
) map[string]string {
	return d.translateAndPersistForActiveLocalesWithWorldAndGlossary(ctx, roomID, messageID, canonicalText, srcLocale, originalText, wp, nil)
}

func (d *SceneDirector) translateAndPersistForActiveLocalesWithWorldAndGlossary(
	ctx context.Context,
	roomID, messageID, canonicalText, srcLocale, originalText string,
	wp *domain.WorldPack,
	glossary []GlossaryEntry,
) map[string]string {
	t := d.getTranslator()
	activeNonEn := filterNonEnglishLocales(d.ActiveRoomLocales(ctx, roomID))
	if len(activeNonEn) == 0 && srcLocale == domain.DefaultLocale {
		return nil
	}

	out := make(map[string]string, len(activeNonEn))
	var targets []string
	for _, loc := range activeNonEn {
		if loc == srcLocale {
			if originalText != "" {
				out[loc] = originalText
			}
			continue
		}
		targets = append(targets, loc)
	}

	if t != nil && len(targets) > 0 {
		sourceForTrans := canonicalText
		transSrcLocale := domain.DefaultLocale
		if strings.TrimSpace(sourceForTrans) == "" {
			sourceForTrans = originalText
			transSrcLocale = srcLocale
		}
		translated := d.translateToLocalesWithWorldAndGlossary(ctx, t, sourceForTrans, transSrcLocale, targets, wp, glossary)
		for loc, tr := range translated {
			out[loc] = tr
			if d.transRepo != nil {
				_ = d.transRepo.SaveTranslation(ctx, messageID, loc, tr)
			}
		}
	}
	return out
}

func (d *SceneDirector) enrichSpawnedNPCNames(ctx context.Context, rc *domain.RoomContext, spawned []domain.NPC, wp *domain.WorldPack) {
	if rc == nil || len(spawned) == 0 {
		return
	}
	roomLoc := domain.NormalizeLocale(d.primaryRoomLocale(rc.RoomID))
	t := d.getTranslator()
	for i := range spawned {
		npc := &spawned[i]
		if npc.Translations == nil {
			npc.Translations = make(map[string]string, 2)
		}
		rawName := strings.TrimSpace(npc.Name)
		if rawName != "" && !isPureASCII(rawName) && roomLoc != "" && roomLoc != domain.DefaultLocale {
			if npc.Translations[roomLoc] == "" {
				npc.Translations[roomLoc] = rawName
			}
		}
		if strings.TrimSpace(npc.CanonicalName) == "" {
			if isPureASCII(rawName) {
				npc.CanonicalName = rawName
			} else if t != nil && rawName != "" {
				tCtx, cancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(8*time.Second))
				enName, err := translateTextWithWorldAndGlossary(tCtx, t, rawName, roomLoc, domain.DefaultLocale, wp, nil)
				cancel()
				if err == nil && strings.TrimSpace(enName) != "" {
					npc.CanonicalName = strings.TrimSpace(enName)
				}
			}
		}
		if strings.TrimSpace(npc.CanonicalName) != "" && npc.Translations[domain.DefaultLocale] == "" {
			npc.Translations[domain.DefaultLocale] = strings.TrimSpace(npc.CanonicalName)
		}
		if t != nil && strings.TrimSpace(npc.CanonicalName) != "" && roomLoc != "" && roomLoc != domain.DefaultLocale && npc.Translations[roomLoc] == "" {
			tCtx, cancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(8*time.Second))
			locName, err := translateTextWithWorldAndGlossary(tCtx, t, npc.CanonicalName, domain.DefaultLocale, roomLoc, wp, nil)
			cancel()
			if err == nil && strings.TrimSpace(locName) != "" {
				npc.Translations[roomLoc] = strings.TrimSpace(locName)
			}
		}
		for j := range rc.NPCs {
			if rc.NPCs[j].ID == npc.ID {
				rc.NPCs[j].CanonicalName = npc.CanonicalName
				rc.NPCs[j].Translations = npc.Translations
				break
			}
		}
	}
}

// buildRoomGlossary constructs a spoiler-free per-room proper-noun glossary covering
// present/resident NPCs, current location, visible (non-hidden) world objects/items,
// and ONLY player names already disclosed in npc_character_knowledge.
func (d *SceneDirector) buildRoomGlossary(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) []GlossaryEntry {
	pack := resolveWorldPackPtr(wp)
	asOfTs := rc.Scene.StarTimestamp
	entries := make([]GlossaryEntry, 0, len(rc.NPCs)+len(rc.Scene.VisibleObjects)+4)
	roomLoc := domain.NormalizeLocale(d.primaryRoomLocale(rc.RoomID))

	// 1. In-room & resident NPCs (respecting Star Calendar spawn causality)
	for _, npc := range rc.NPCs {
		if asOfTs > 0 && npc.IsDynamic && npc.DiscoveredStarTimestamp > asOfTs {
			continue
		}
		if asOfTs > 0 && !npc.IsAliveAt(asOfTs) {
			continue
		}
		canonical := npc.DisplayCanonicalName()
		trMap := make(map[string]string, len(npc.Translations)+2)
		for k, v := range npc.Translations {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				trMap[domain.NormalizeLocale(k)] = trimmed
			}
		}
		if rawName := strings.TrimSpace(npc.Name); rawName != "" {
			if isPureASCII(rawName) {
				if trMap[domain.DefaultLocale] == "" {
					trMap[domain.DefaultLocale] = rawName
				}
			} else {
				locKey := roomLoc
				if locKey == "" || locKey == domain.DefaultLocale {
					locKey = "zh-TW"
				}
				if trMap[locKey] == "" {
					trMap[locKey] = rawName
				}
			}
		}
		shortAliases := make(map[string]string, len(trMap))
		for loc, val := range trMap {
			if short := shortNPCAlias(val); short != "" && short != val {
				shortAliases[loc] = short
			}
		}
		entries = append(entries, GlossaryEntry{
			Category:       "npc",
			Canonical:      canonical,
			ShortCanonical: npc.ShortCanonicalName(),
			Translations:   trMap,
			ShortAliases:   shortAliases,
		})
	}

	// 2. Current location
	if locName := strings.TrimSpace(rc.Scene.Location); locName != "" {
		locTr := make(map[string]string, len(rc.Scene.LocationTranslations)+2)
		for k, v := range rc.Scene.LocationTranslations {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				locTr[domain.NormalizeLocale(k)] = trimmed
			}
		}
		locCanonical := strings.TrimSpace(locTr[domain.DefaultLocale])
		if locCanonical == "" && isPureASCII(locName) {
			locCanonical = locName
		}
		if !isPureASCII(locName) {
			locKey := roomLoc
			if locKey == "" || locKey == domain.DefaultLocale {
				locKey = "zh-TW"
			}
			if locTr[locKey] == "" {
				locTr[locKey] = locName
			}
		}
		if locCanonical != "" {
			entries = append(entries, GlossaryEntry{
				Category:     "location",
				Canonical:    locCanonical,
				Translations: locTr,
			})
		}
	}

	// 3. Visible non-hidden scene objects/items
	for _, obj := range rc.Scene.VisibleObjects {
		if strings.EqualFold(strings.TrimSpace(obj.PlacementState), domain.PlacementHidden) {
			continue
		}
		objCanonical := strings.TrimSpace(obj.Name)
		if objCanonical == "" {
			continue
		}
		entries = append(entries, GlossaryEntry{
			Category:     "object",
			Canonical:    objCanonical,
			Translations: obj.Translations,
		})
	}

	// 4. Disclosed player names ONLY (Rule §2.1 & §3.1: undisclosed names NEVER enter the glossary)
	for _, disclosed := range d.collectDisclosedSpeakerNames(ctx, rc, speaker, &pack) {
		if isPureASCII(disclosed) {
			entries = append(entries, GlossaryEntry{
				Category:     "character",
				Canonical:    disclosed,
				Translations: map[string]string{domain.DefaultLocale: disclosed},
			})
		}
	}

	return entries
}

func (d *SceneDirector) collectDisclosedSpeakerNames(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) []string {
	if speaker == nil || speaker.ID == "" || d.knowledgeRepo == nil {
		return nil
	}
	fallback := wp.ActorFallbackLabel()
	seenCand := make(map[string]struct{})
	var candidates []string
	addCand := func(raw string) {
		v := strings.TrimSpace(raw)
		if v == "" || strings.EqualFold(v, fallback) || strings.EqualFold(v, "nameless_traveler") {
			return
		}
		key := strings.ToLower(v)
		if _, ok := seenCand[key]; ok {
			return
		}
		seenCand[key] = struct{}{}
		candidates = append(candidates, v)
	}
	addCand(speaker.Name)
	for _, entry := range speaker.IdentityCard.Names {
		addCand(entry.Value)
	}
	if len(candidates) == 0 {
		return nil
	}

	asOfTs := rc.Scene.StarTimestamp
	if asOfTs <= 0 && speaker.CurrentStarTimestamp > 0 {
		asOfTs = speaker.CurrentStarTimestamp
	}
	var disclosed []string
	seenDisclosed := make(map[string]struct{})
	for _, npc := range rc.ActiveNPCs() {
		facts, err := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, wp.ID, npc.ID, speaker.ID, asOfTs)
		if err != nil {
			continue
		}
		for _, f := range facts {
			lowerFact := strings.ToLower(f.FactContent)
			for _, cand := range candidates {
				if strings.Contains(lowerFact, strings.ToLower(cand)) {
					k := strings.ToLower(cand)
					if _, ok := seenDisclosed[k]; !ok {
						seenDisclosed[k] = struct{}{}
						disclosed = append(disclosed, cand)
					}
				}
			}
		}
	}
	return disclosed
}

func (d *SceneDirector) enrichLocationTranslations(ctx context.Context, scene *domain.SceneSnapshot, activeLocales []string) {
	d.enrichLocationTranslationsWithWorld(ctx, scene, activeLocales, nil)
}

func (d *SceneDirector) enrichLocationTranslationsWithWorld(ctx context.Context, scene *domain.SceneSnapshot, activeLocales []string, wp *domain.WorldPack) {
	if scene == nil || strings.TrimSpace(scene.Location) == "" {
		return
	}
	t := d.getTranslator()
	targets := filterNonEnglishLocales(activeLocales)
	if len(targets) == 0 {
		return
	}
	if scene.LocationTranslations == nil {
		scene.LocationTranslations = make(map[string]string)
	}
	var toTranslate []string
	for _, loc := range targets {
		if scene.LocationTranslations[loc] != "" {
			continue
		}
		if d.localeCache != nil {
			if cached, hit, err := d.localeCache.GetTermTranslation(ctx, scene.Location, loc); err == nil && hit && cached != "" {
				scene.LocationTranslations[loc] = cached
				continue
			}
		}
		toTranslate = append(toTranslate, loc)
	}
	if t == nil || len(toTranslate) == 0 {
		return
	}
	translated := d.translateToLocalesWithWorld(ctx, t, scene.Location, "", toTranslate, wp)
	for loc, tr := range translated {
		scene.LocationTranslations[loc] = tr
		if d.localeCache != nil {
			_ = d.localeCache.PutTermTranslation(ctx, scene.Location, loc, tr, 7*24*time.Hour)
		}
	}
}

const maxBackfillBatch = 12

// EnsureTranslationsAsync backfills missing translations for historical messages in the background
// and pushes message.translation.ready WebSocket events once ready.
func (d *SceneDirector) EnsureTranslationsAsync(roomID string, msgs []domain.Message, targetLocale string) {
	locale := domain.NormalizeLocale(targetLocale)
	if d.getTranslator() == nil || len(msgs) == 0 || d.allProvidersCooling() {
		return
	}
	var pending []domain.Message
	for _, m := range msgs {
		if m.TranslationPending && m.ID != "" {
			pending = append(pending, m)
			if len(pending) >= maxBackfillBatch {
				break
			}
		}
	}
	pending = d.claimBackfillBatch(roomID, locale, pending)
	if len(pending) == 0 {
		return
	}

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		defer d.releaseBackfillBatch(roomID, locale, pending)
		ctx, cancel := context.WithTimeout(context.Background(), d.effectiveLLMTimeout(30*time.Second))
		defer cancel()
		d.backfillTranslations(ctx, roomID, pending, locale)
	}()
}

func (d *SceneDirector) otherActiveRoomLocales(ctx context.Context, roomID, excludeLocale string) []string {
	excl := domain.NormalizeLocale(excludeLocale)
	locales := d.ActiveRoomLocales(ctx, roomID)
	var out []string
	seen := make(map[string]bool, len(locales))
	for _, raw := range locales {
		norm := domain.NormalizeLocale(raw)
		if norm == "" || norm == excl || norm == domain.DefaultLocale || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	return out
}

// EnsureMessageBackfillAsync asynchronously generates the Canonical English baseline for native
// non-English messages (writing chat_message_translations['en'] and updating chat_messages.content)
// plus translations for any other active room locales. When local Ollama is active or cloud
// providers are cooling, it avoids stealing 16GB VRAM and leaves translation_pending for lazy backfill.
func (d *SceneDirector) EnsureMessageBackfillAsync(roomID string, msgIDs []string, srcLocale string, otherLocales []string) {
	src := domain.NormalizeLocale(srcLocale)
	if d.getTranslator() == nil || d.transRepo == nil || len(msgIDs) == 0 || d.allProvidersCooling() {
		return
	}
	if src == domain.DefaultLocale && len(otherLocales) == 0 {
		return
	}
	if d.isLocalOllamaActive() {
		return
	}

	var targetLocales []string
	if src != domain.DefaultLocale {
		targetLocales = append(targetLocales, domain.DefaultLocale)
	}
	for _, loc := range otherLocales {
		norm := domain.NormalizeLocale(loc)
		if norm != "" && norm != src && norm != domain.DefaultLocale {
			targetLocales = append(targetLocales, norm)
		}
	}
	if len(targetLocales) == 0 {
		return
	}

	idsCopy := append([]string(nil), msgIDs...)
	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		ctx, cancel := context.WithTimeout(context.Background(), d.effectiveLLMTimeout(45*time.Second))
		defer cancel()
		if d.isLocalOllamaActive() {
			ctx = WithSkipLocalOllama(ctx)
		}
		msgs, err := d.transRepo.GetMessagesByIDs(ctx, idsCopy)
		if err != nil || len(msgs) == 0 {
			return
		}
		for _, loc := range targetLocales {
			if ctx.Err() != nil || d.allProvidersCooling() {
				break
			}
			existing, _ := d.transRepo.GetTranslations(ctx, idsCopy, loc)
			var missing []domain.Message
			for _, m := range msgs {
				resolved := domain.ResolveMessageForLocale(m, loc, existing[m.ID])
				if resolved.TranslationPending {
					missing = append(missing, m)
				}
			}
			claimed := d.claimBackfillBatch(roomID, loc, missing)
			if len(claimed) > 0 {
				d.backfillTranslations(ctx, roomID, claimed, loc)
				d.releaseBackfillBatch(roomID, loc, claimed)
			}
			// Reload msgs after Canonical English backfill so subsequent locales can translate from English if needed
			if loc == domain.DefaultLocale {
				if refreshed, rErr := d.transRepo.GetMessagesByIDs(ctx, idsCopy); rErr == nil && len(refreshed) > 0 {
					msgs = refreshed
				}
			}
		}
	}()
}

// EnsureTranslationsByIDsAsync fetches messages by ID (e.g. requested via WS after switching locale
// while viewing Laravel Swoole hot-path results) and translates missing entries asynchronously.
func (d *SceneDirector) EnsureTranslationsByIDsAsync(roomID string, msgIDs []string, targetLocale string) {
	locale := domain.NormalizeLocale(targetLocale)
	if d.getTranslator() == nil || d.transRepo == nil || len(msgIDs) == 0 || d.allProvidersCooling() {
		return
	}
	if len(msgIDs) > maxBackfillBatch {
		// Prioritize newest messages (frontend sends chronological list; take tail first)
		msgIDs = msgIDs[len(msgIDs)-maxBackfillBatch:]
	}
	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		ctx, cancel := context.WithTimeout(context.Background(), d.effectiveLLMTimeout(30*time.Second))
		defer cancel()
		msgs, err := d.transRepo.GetMessagesByIDs(ctx, msgIDs)
		if err != nil || len(msgs) == 0 {
			return
		}
		existing, _ := d.transRepo.GetTranslations(ctx, msgIDs, locale)
		var missing []domain.Message
		for _, m := range msgs {
			resolved := domain.ResolveMessageForLocale(m, locale, existing[m.ID])
			if resolved.TranslationPending {
				missing = append(missing, m)
			}
		}
		claimed := d.claimBackfillBatch(roomID, locale, missing)
		if len(claimed) > 0 {
			defer d.releaseBackfillBatch(roomID, locale, claimed)
			d.backfillTranslations(ctx, roomID, claimed, locale)
		}
	}()
}

func (d *SceneDirector) allProvidersCooling() bool {
	if c, ok := d.streamer.(interface{ AllProvidersCooling() bool }); ok {
		return c.AllProvidersCooling()
	}
	return false
}

func (d *SceneDirector) claimBackfillBatch(roomID, locale string, msgs []domain.Message) []domain.Message {
	if len(msgs) == 0 {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.inFlightBackfill == nil {
		d.inFlightBackfill = make(map[string]bool)
	}
	out := make([]domain.Message, 0, len(msgs))
	for _, m := range msgs {
		key := roomID + "|" + locale + "|" + m.ID
		if d.inFlightBackfill[key] {
			continue
		}
		d.inFlightBackfill[key] = true
		out = append(out, m)
	}
	return out
}

func (d *SceneDirector) releaseBackfillBatch(roomID, locale string, msgs []domain.Message) {
	if len(msgs) == 0 {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range msgs {
		delete(d.inFlightBackfill, roomID+"|"+locale+"|"+m.ID)
	}
}

func (d *SceneDirector) backfillTranslations(ctx context.Context, roomID string, msgs []domain.Message, locale string) {
	t := d.getTranslator()
	if t == nil {
		return
	}
	roomCtx := d.GetOrDefaultRoom(roomID)
	roomWorldID := roomCtx.WorldID
	glossaryByChar := make(map[string][]GlossaryEntry)
	glossaryForMsg := func(m domain.Message, wp *domain.WorldPack) []GlossaryEntry {
		charKey := strings.TrimSpace(m.CharacterID)
		if g, ok := glossaryByChar[charKey]; ok {
			return g
		}
		var msgSpeaker *domain.PlayerCharacterContext
		if charKey != "" {
			msgSpeaker = d.resolveSpeakerContext(ctx, charKey, "", nil)
		}
		rcForMsg := roomCtx
		if wp != nil && wp.ID != "" {
			rcForMsg.WorldID = wp.ID
		}
		g := d.buildRoomGlossary(ctx, rcForMsg, msgSpeaker, wp)
		glossaryByChar[charKey] = g
		return g
	}
	updatedAny := false
	for idx, m := range msgs {
		if ctx.Err() != nil || d.allProvidersCooling() {
			break
		}
		if idx > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(120 * time.Millisecond):
			}
		}
		canonical := m.CanonicalContent
		if canonical == "" {
			canonical = m.Content
		}
		orig := ""
		if m.OriginalContent != nil {
			orig = *m.OriginalContent
		}

		sourceText := canonical
		srcForTrans := domain.DefaultLocale
		isNativeNonEnPending := m.SourceLocale != "" && m.SourceLocale != domain.DefaultLocale && strings.TrimSpace(canonical) == "" && strings.TrimSpace(orig) != ""
		if locale == domain.DefaultLocale {
			if isNativeNonEnPending {
				sourceText = orig
				srcForTrans = domain.NormalizeLocale(m.SourceLocale)
			} else {
				// Legacy pre-i18n non-English message stored in content: auto-detect source language
				srcForTrans = "auto"
			}
		} else if strings.TrimSpace(sourceText) == "" && strings.TrimSpace(orig) != "" {
			sourceText = orig
			srcForTrans = fallbackStr(m.SourceLocale, "auto")
		}
		if strings.TrimSpace(sourceText) == "" {
			continue
		}
		wp := d.resolveWorldPack(ctx, fallbackStr(m.WorldID, roomWorldID))
		backfillGlossary := glossaryForMsg(m, wp)
		tCtx, cancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(8*time.Second))
		tr, err := translateTextWithWorldAndGlossary(tCtx, t, sourceText, srcForTrans, locale, wp, backfillGlossary)
		cancel()
		if err != nil {
			if strings.Contains(err.Error(), "429") || strings.Contains(err.Error(), "all ") {
				break
			}
			continue
		}
		if strings.TrimSpace(tr) == "" {
			continue
		}
		tr = strings.TrimSpace(tr)
		if d.transRepo != nil {
			_ = d.transRepo.SaveTranslation(ctx, m.ID, locale, tr)
			if locale == domain.DefaultLocale && isNativeNonEnPending {
				if updater, ok := d.transRepo.(repository.CanonicalContentUpdater); ok {
					_ = updater.UpdateCanonicalContent(ctx, m.ID, tr)
				}
				canonical = tr
			}
		}
		updatedAny = true
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "message.translation.ready",
			RoomID:           roomID,
			MessageID:        m.ID,
			Locale:           locale,
			SourceLocale:     m.SourceLocale,
			Content:          tr,
			CanonicalContent: canonical,
			OriginalContent:  orig,
			IsTranslated:     true,
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		})
	}
	if updatedAny {
		if d.localeCache != nil {
			_ = d.localeCache.InvalidateRoomLocale(ctx, roomID, locale)
		} else if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
	}
}

func (d *SceneDirector) scheduleRoundAvatarCheck(
	ctx context.Context,
	rc domain.RoomContext,
	userContent string,
	canonicalContent string,
	generated []domain.Message,
) {
	d.scheduleRoundAvatarCheckWithWorld(ctx, rc, userContent, canonicalContent, generated, nil)
}

func (d *SceneDirector) scheduleRoundAvatarCheckWithWorld(
	ctx context.Context,
	rc domain.RoomContext,
	userContent string,
	canonicalContent string,
	generated []domain.Message,
	wp *domain.WorldPack,
) {
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	canGenerateImages := gen != nil && up != nil && d.avatarRepo != nil
	if !canGenerateImages && d.timelineRepo == nil {
		return
	}
	pack := resolveWorldPackPtr(wp)
	if wp == nil && rc.WorldID != "" {
		pack = resolveWorldPackPtr(d.resolveWorldPack(ctx, rc.WorldID))
	}

	var roundBuf strings.Builder
	if strings.TrimSpace(userContent) != "" {
		roundBuf.WriteString("[player]: ")
		roundBuf.WriteString(userContent)
		roundBuf.WriteString("\n")
	}
	if strings.TrimSpace(canonicalContent) != "" && canonicalContent != userContent {
		roundBuf.WriteString("[player_en]: ")
		roundBuf.WriteString(canonicalContent)
		roundBuf.WriteString("\n")
	}
	lastMsgID := ""
	for _, m := range generated {
		lastMsgID = m.ID
		roundBuf.WriteString(fmt.Sprintf("[%s:%s]: %s\n", m.SenderType, m.SenderID, m.EffectiveText()))
		if m.OriginalContent != nil && *m.OriginalContent != "" && *m.OriginalContent != m.Content && m.Content != "" {
			roundBuf.WriteString(fmt.Sprintf("[%s_orig]: %s\n", m.SenderType, *m.OriginalContent))
		}
	}
	roundText := roundBuf.String()

	checkCtx := context.WithoutCancel(ctx)
	rcCopy := rc.Clone()
	packCopy := pack

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(checkCtx, d.effectiveLLMTimeout(20*time.Second))
		defer cancel()

		effTs := rcCopy.Scene.StarTimestamp
		effST := packCopy.DefaultStartTime()
		if rcCopy.Scene.StarTime != nil {
			effST = rcCopy.Scene.StarTime.Normalize()
			if effTs == 0 {
				effTs = effST.ToTimestamp()
			}
		} else if effTs > 0 {
			effST = domain.StarTimeFromTimestamp(effTs)
		}

		// 0. Lazy backfill missing initial portrait for active player character (with high priority)
		if canGenerateImages && rcCopy.CharacterID != "" && d.knowledgeRepo != nil {
			if existingCharAvs, err := d.avatarRepo.ListActorAvatars(tCtx, domain.ActorTypeCharacter, rcCopy.CharacterID, -1); err == nil && len(existingCharAvs) == 0 {
				if charCtx, cErr := d.knowledgeRepo.GetCharacterVisibility(tCtx, rcCopy.CharacterID); cErr == nil && charCtx != nil {
					charEffTs := rcCopy.Scene.StarTimestamp
					if charEffTs <= 0 {
						charEffTs = charCtx.CurrentStarTimestamp
					}
					charEffST := domain.StarTimeFromTimestamp(charEffTs)
					if charCtx.StartingStarTime != nil {
						charEffST = charCtx.StartingStarTime.Normalize()
						if charEffTs <= 0 {
							charEffTs = charEffST.ToTimestamp()
						}
					}
					d.enqueueAvatarJob(avatarJob{
						Kind:                   "actor_avatar",
						ActorType:              domain.ActorTypeCharacter,
						ActorID:                charCtx.ID,
						PriorityHigh:           true,
						RoomID:                 rcCopy.RoomID,
						WorldID:                packCopy.ID,
						Character:              *charCtx,
						TriggerReason:          domain.AvatarTriggerInitialSpawn,
						AppearanceDelta:        BuildCharacterAppearanceDelta(*charCtx, &packCopy),
						EffectiveStarTime:      charEffST,
						EffectiveStarTimestamp: charEffTs,
						SourceMessageID:        lastMsgID,
						SceneSnapshot:          rcCopy.Scene,
					})
				}
			}
		}

		// 1. Check all present NPCs for missing initial avatars (initial_spawn / lazy backfill)
		active := rcCopy.ActiveNPCs()
		initialQueued := make(map[string]bool)
		if canGenerateImages {
			for _, npc := range active {
				existing, err := d.avatarRepo.ListNPCAvatars(tCtx, npc.ID, -1)
				if err == nil && len(existing) == 0 {
					initTs := npc.DiscoveredStarTimestamp
					if initTs == 0 {
						initTs = rcCopy.Scene.StarTimestamp
					}
					initST := domain.StarTimeFromTimestamp(initTs)
					initialDelta := strings.TrimSpace(npc.InitialAttireEN)
					if initialDelta == "" {
						initialDelta = strings.TrimSpace(npc.AppearanceSummary)
					}
					if d.enqueueAvatarJob(avatarJob{
						RoomID:                 rcCopy.RoomID,
						WorldID:                packCopy.ID,
						NPC:                    npc,
						TriggerReason:          domain.AvatarTriggerInitialSpawn,
						AppearanceDelta:        initialDelta,
						EffectiveStarTime:      initST,
						EffectiveStarTimestamp: initTs,
						SourceMessageID:        lastMsgID,
						SceneSnapshot:          rcCopy.Scene,
					}) {
						initialQueued[npc.ID] = true
					}
				}
			}
		}

		// 2. Check at most 1 persistent external appearance/equipment change per round
		if ShouldEvaluateAvatarChangeWithWorld(roundText, &packCopy) {
			var delta *AvatarChangeDelta
			if d.completer == nil {
				delta = DetectAvatarChangeHeuristicWithWorld(rcCopy, roundText, &packCopy)
			} else {
				sysPrompt, userPrompt := BuildAvatarChangePromptsWithWorld(rcCopy, roundText, &packCopy)
				llmCtx, llmCancel := context.WithTimeout(tCtx, d.effectiveLLMTimeout(8*time.Second))
				rawJSON, err := d.completer.Complete(WithOllamaFormat(llmCtx, "json"), sysPrompt, userPrompt)
				llmCancel()
				if err == nil {
					if parsed, pErr := ParseAvatarChangeDelta(rawJSON); pErr == nil {
						delta = parsed
					}
				}
				if delta == nil {
					delta = DetectAvatarChangeHeuristicWithWorld(rcCopy, roundText, &packCopy)
				}
			}

			if delta != nil && delta.HasChange && delta.NPCName != "" {
				var matched *domain.NPC
				for i := range active {
					if isNPCAliasInList(active[i], []string{delta.NPCName}) {
						matched = &active[i]
						break
					}
				}
				if matched != nil {
					// Immediately persist <= T npc_appearance summary & broadcast 0s update (decoupled from image queue/quota)
					d.persistAndBroadcastNPCAppearance(tCtx, rcCopy, *matched, delta, effST, effTs, lastMsgID, &packCopy)

					if canGenerateImages && !initialQueued[matched.ID] && delta.AppearanceDelta != "" {
						d.enqueueAvatarJob(avatarJob{
							RoomID:                 rcCopy.RoomID,
							WorldID:                packCopy.ID,
							NPC:                    *matched,
							TriggerReason:          delta.TriggerReason,
							AppearanceDelta:        delta.AppearanceDelta,
							EffectiveStarTime:      effST,
							EffectiveStarTimestamp: effTs,
							SourceMessageID:        lastMsgID,
							SceneSnapshot:          rcCopy.Scene,
						})
					}
				}
			}
		}

		// 3. Evaluate NPC dynamic naming / renaming / true-name revelation from full round context
		d.evaluateAndPersistNPCIdentityChange(tCtx, rcCopy, roundText, effST, effTs, lastMsgID, &packCopy)
	}()
}

func (d *SceneDirector) persistAndBroadcastNPCAppearance(
	ctx context.Context,
	rc domain.RoomContext,
	npc domain.NPC,
	delta *AvatarChangeDelta,
	effST domain.StarTime,
	effTs int64,
	lastMsgID string,
	wp *domain.WorldPack,
) {
	if delta == nil || !delta.HasChange {
		return
	}
	summaryEN := SanitizeVisualPositivePrompt(strings.TrimSpace(delta.AppearanceSummaryEN))
	if summaryEN == "" {
		summaryEN = SanitizeVisualPositivePrompt(strings.TrimSpace(delta.AppearanceDelta))
	}
	summaryZH := strings.TrimSpace(delta.AppearanceSummaryZH)
	if summaryEN == "" && summaryZH == "" {
		return
	}
	if summaryEN == "" && summaryZH != "" {
		if t := d.getTranslator(); t != nil {
			tCtx, tCancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(8*time.Second))
			if tr, err := t.Translate(tCtx, summaryZH, "zh-TW", domain.DefaultLocale); err == nil && strings.TrimSpace(tr) != "" {
				summaryEN = SanitizeVisualPositivePrompt(strings.TrimSpace(tr))
			}
			tCancel()
		}
		if summaryEN == "" {
			summaryEN = summaryZH
		}
	}

	translations := map[string]string{
		domain.DefaultLocale: summaryEN,
	}
	if summaryZH != "" {
		translations["zh-TW"] = summaryZH
	}
	activeLocales := filterNonEnglishLocales(d.ActiveRoomLocales(ctx, rc.RoomID))
	var toTranslate []string
	for _, loc := range activeLocales {
		if strings.TrimSpace(translations[loc]) == "" {
			toTranslate = append(toTranslate, loc)
		}
	}
	if t := d.getTranslator(); t != nil && len(toTranslate) > 0 && summaryEN != "" {
		glossary := d.buildRoomGlossary(ctx, rc, nil, wp)
		for loc, tr := range d.translateToLocalesWithWorldAndGlossary(ctx, t, summaryEN, domain.DefaultLocale, toTranslate, wp, glossary) {
			if strings.TrimSpace(tr) != "" {
				translations[loc] = strings.TrimSpace(tr)
			}
		}
	}

	srcLocale := domain.DefaultLocale
	summaryOrig := summaryEN
	if summaryZH != "" {
		srcLocale = "zh-TW"
		summaryOrig = summaryZH
	}

	worldID := fallbackStr(rc.WorldID, wp.ID)
	if d.timelineRepo != nil {
		_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
			WorldID:            worldID,
			EntityType:         domain.EntityTypeNPCAppearance,
			EntityID:           npc.ID,
			TargetStatus:       domain.EntityStatusAppearanceUpdated,
			PrerequisiteStatus: "",
			StatePayload: map[string]any{
				"appearance_summary_en": summaryEN,
				"appearance_summary":    summaryOrig,
				"translations":          translations,
				"appearance_delta":      delta.AppearanceDelta,
				"trigger_reason":        delta.TriggerReason,
			},
			SummaryEN:              summaryEN,
			SummaryOriginal:        summaryOrig,
			SummaryTranslations:    translations,
			SourceLocale:           srcLocale,
			IsMajorEvent:           false,
			EffectiveStarTime:      &effST,
			EffectiveStarTimestamp: effTs,
			CausalCharacterID:      rc.CharacterID,
			SourceMessageID:        lastMsgID,
		})
	}

	roomLoc := d.primaryRoomLocale(rc.RoomID)
	displaySummary := translations[domain.NormalizeLocale(roomLoc)]
	if displaySummary == "" {
		displaySummary = fallbackStr(summaryOrig, summaryEN)
	}

	d.mu.Lock()
	d.updateRoomSessionsLocked(rc.RoomID, func(sess *domain.RoomContext) {
		if sess.Scene.StarTimestamp > 0 && effTs > 0 && sess.Scene.StarTimestamp < effTs {
			return
		}
		for i := range sess.NPCs {
			if sess.NPCs[i].ID == npc.ID {
				sess.NPCs[i].CaptureBaseIdentity()
				sess.NPCs[i].AppearanceSummary = displaySummary
				sess.NPCs[i].AppearanceTranslations = cloneStringMap(translations)
			}
		}
	})
	d.mu.Unlock()

	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, rc.RoomID)
	}

	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:                   "npc.appearance.updated",
		RoomID:                 rc.RoomID,
		NPCID:                  npc.ID,
		SenderID:               npc.ID,
		AppearanceSummary:      displaySummary,
		AppearanceTranslations: translations,
		EffectiveStarTimestamp: effTs,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	})
}

func (d *SceneDirector) evaluateAndPersistNPCIdentityChange(
	ctx context.Context,
	rc domain.RoomContext,
	roundText string,
	effST domain.StarTime,
	effTs int64,
	lastMsgID string,
	wp *domain.WorldPack,
) {
	active := rc.ActiveNPCs()
	if !ShouldEvaluateNPCNaming(roundText, active) {
		return
	}

	var idDelta *NPCIdentityChangeDelta
	if d.completer == nil {
		idDelta = DetectNPCIdentityChangeHeuristicWithWorld(rc, roundText, wp)
	} else {
		sysPrompt, userPrompt := BuildNPCIdentityChangePromptsWithWorld(rc, roundText, wp)
		llmCtx, llmCancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(8*time.Second))
		rawJSON, err := d.completer.Complete(WithOllamaFormat(llmCtx, "json"), sysPrompt, userPrompt)
		llmCancel()
		if err == nil {
			if parsed, pErr := ParseNPCIdentityDelta(rawJSON); pErr == nil {
				idDelta = parsed
			}
		}
		if idDelta == nil {
			idDelta = DetectNPCIdentityChangeHeuristicWithWorld(rc, roundText, wp)
		}
	}

	if idDelta == nil || !idDelta.HasChange || !idDelta.Accepted || idDelta.NewName == "" {
		return
	}

	if IsOutOfWorldNPCName(idDelta.NewName, wp) || (idDelta.CanonicalName != "" && IsOutOfWorldNPCName(idDelta.CanonicalName, wp)) {
		return
	}

	var target *domain.NPC
	for i := range active {
		if idDelta.TargetNPCID != "" && active[i].ID == idDelta.TargetNPCID {
			target = &active[i]
			break
		}
	}
	if target == nil && idDelta.TargetNPCName != "" {
		for i := range active {
			if isNPCAliasInList(active[i], []string{idDelta.TargetNPCName}) {
				target = &active[i]
				break
			}
		}
	}
	if target == nil {
		return
	}

	newName := strings.TrimSpace(idDelta.NewName)
	if strings.EqualFold(newName, target.Name) {
		return
	}
	if cmRepo, okCM := d.repo.(repository.CreationManagementRepository); okCM && newName != "" {
		if conflict, _, err := cmRepo.CheckNPCTruenameConflict(ctx, fallbackStr(rc.WorldID, domain.DefaultWorldID), newName, target.ID); err == nil && conflict {
			return
		}
	}

	canonicalName := strings.TrimSpace(idDelta.CanonicalName)
	if canonicalName == "" {
		if isPureASCII(newName) {
			canonicalName = newName
		} else if t := d.getTranslator(); t != nil {
			tCtx, tCancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(8*time.Second))
			if tr, err := t.Translate(tCtx, newName, "zh-TW", domain.DefaultLocale); err == nil && strings.TrimSpace(tr) != "" {
				canonicalName = strings.TrimSpace(tr)
			}
			tCancel()
		}
		if canonicalName == "" {
			canonicalName = newName
		}
	}

	translations := make(map[string]string, 12)
	for k, v := range idDelta.Translations {
		if strings.TrimSpace(v) != "" {
			translations[domain.NormalizeLocale(k)] = strings.TrimSpace(v)
		}
	}
	translations[domain.DefaultLocale] = canonicalName
	roomLoc := domain.NormalizeLocale(d.primaryRoomLocale(rc.RoomID))
	if !isPureASCII(newName) {
		if roomLoc == "" || roomLoc == domain.DefaultLocale {
			translations["zh-TW"] = newName
		} else {
			translations[roomLoc] = newName
		}
	}
	activeLocales := filterNonEnglishLocales(d.ActiveRoomLocales(ctx, rc.RoomID))
	var toTranslate []string
	for _, loc := range activeLocales {
		if strings.TrimSpace(translations[loc]) == "" {
			toTranslate = append(toTranslate, loc)
		}
	}
	if t := d.getTranslator(); t != nil && len(toTranslate) > 0 && canonicalName != "" {
		for loc, tr := range d.translateToLocalesWithWorld(ctx, t, canonicalName, domain.DefaultLocale, toTranslate, wp) {
			if strings.TrimSpace(tr) != "" {
				translations[loc] = strings.TrimSpace(tr)
			}
		}
	}

	aliasSeen := make(map[string]struct{})
	var aliases []string
	addAlias := func(raw string) {
		v := strings.TrimSpace(raw)
		if v == "" {
			return
		}
		k := strings.ToLower(v)
		if _, ok := aliasSeen[k]; ok {
			return
		}
		aliasSeen[k] = struct{}{}
		aliases = append(aliases, v)
	}
	target.CaptureBaseIdentity()
	addAlias(target.BaseName)
	addAlias(target.BaseCanonicalName)
	for _, tr := range target.BaseTranslations {
		addAlias(tr)
	}
	addAlias(target.Name)
	addAlias(target.CanonicalName)
	for _, tr := range target.Translations {
		addAlias(tr)
	}
	for _, a := range target.Aliases {
		addAlias(a)
	}

	witnessSeen := make(map[string]struct{})
	var witnesses []string
	addWitness := func(cid string) {
		clean := strings.TrimSpace(cid)
		if clean == "" {
			return
		}
		if _, ok := witnessSeen[clean]; ok {
			return
		}
		witnessSeen[clean] = struct{}{}
		witnesses = append(witnesses, clean)
	}
	addWitness(rc.CharacterID)
	if rc.CharacterID != "" {
		if _, members := d.getCircleMembers(rc.RoomID, rc.CharacterID); len(members) > 0 {
			for _, mid := range members {
				addWitness(mid)
			}
		}
	}

	worldID := fallbackStr(rc.WorldID, wp.ID)
	if d.timelineRepo != nil {
		_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
			WorldID:            worldID,
			EntityType:         domain.EntityTypeNPCIdentity,
			EntityID:           target.ID,
			TargetStatus:       domain.EntityStatusNamed,
			PrerequisiteStatus: "",
			StatePayload: map[string]any{
				"name":                  newName,
				"canonical_name":        canonicalName,
				"translations":          translations,
				"aliases":               aliases,
				"naming_source":         idDelta.NamingSource,
				"witness_character_ids": witnesses,
			},
			SummaryEN:              fmt.Sprintf("%s became known as %s.", target.DisplayCanonicalName(), canonicalName),
			SummaryOriginal:        fmt.Sprintf("%s 被正式稱呼為「%s」。", target.Name, newName),
			SourceLocale:           fallbackStr(roomLoc, "zh-TW"),
			IsMajorEvent:           false,
			EffectiveStarTime:      &effST,
			EffectiveStarTimestamp: effTs,
			CausalCharacterID:      rc.CharacterID,
			SourceMessageID:        lastMsgID,
		})
	}

	var updatedNameTimeline []domain.NPCIdentityTimelineEntry
	d.mu.Lock()
	d.updateRoomSessionsLocked(rc.RoomID, func(sess *domain.RoomContext) {
		if len(witnesses) > 0 && !isViewerInWitnesses(sess.CharacterID, witnesses) {
			return
		}
		if sess.Scene.StarTimestamp > 0 && effTs > 0 && sess.Scene.StarTimestamp < effTs {
			return
		}
		for i := range sess.NPCs {
			if sess.NPCs[i].ID == target.ID {
				sess.NPCs[i].CaptureBaseIdentity()
				if len(sess.NPCs[i].NameTimeline) == 0 {
					sess.NPCs[i].NameTimeline = []domain.NPCIdentityTimelineEntry{
						{
							EffectiveStarTimestamp: 0,
							Name:                   sess.NPCs[i].BaseName,
							CanonicalName:          sess.NPCs[i].BaseCanonicalName,
							Translations:           cloneStringMap(sess.NPCs[i].BaseTranslations),
						},
					}
				}
				sess.NPCs[i].NameTimeline = append(sess.NPCs[i].NameTimeline, domain.NPCIdentityTimelineEntry{
					EffectiveStarTimestamp: effTs,
					Name:                   newName,
					CanonicalName:          canonicalName,
					Translations:           cloneStringMap(translations),
					Aliases:                append([]string(nil), aliases...),
					SourceMessageID:        lastMsgID,
				})
				sess.NPCs[i].Name = newName
				sess.NPCs[i].CanonicalName = canonicalName
				sess.NPCs[i].Translations = cloneStringMap(translations)
				sess.NPCs[i].Aliases = append([]string(nil), aliases...)
				updatedNameTimeline = append([]domain.NPCIdentityTimelineEntry(nil), sess.NPCs[i].NameTimeline...)
			}
		}
	})
	d.mu.Unlock()

	if len(updatedNameTimeline) == 0 {
		updatedNameTimeline = []domain.NPCIdentityTimelineEntry{
			{
				EffectiveStarTimestamp: 0,
				Name:                   target.BaseName,
				CanonicalName:          target.BaseCanonicalName,
				Translations:           cloneStringMap(target.BaseTranslations),
			},
			{
				EffectiveStarTimestamp: effTs,
				Name:                   newName,
				CanonicalName:          canonicalName,
				Translations:           cloneStringMap(translations),
				Aliases:                append([]string(nil), aliases...),
				SourceMessageID:        lastMsgID,
			},
		}
	}

	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, rc.RoomID)
	}

	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:                   "npc.identity.updated",
		RoomID:                 rc.RoomID,
		NPCID:                  target.ID,
		SenderID:               target.ID,
		SenderName:             newName,
		CanonicalName:          canonicalName,
		Translations:           translations,
		Aliases:                aliases,
		NameTimeline:           updatedNameTimeline,
		WitnessCharacterIDs:    witnesses,
		EffectiveStarTimestamp: effTs,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	})
}

func hasCharacterVisualChange(changes []domain.CharacterCardChange) bool {
	for _, ch := range changes {
		switch ch.Section {
		case "visible_equipment", "appearance_notes", "race", "body_type":
			return true
		}
	}
	return false
}

// EnsureCharacterAvatarAsync enqueues high-priority initial portrait generation when a player
// character enters a room and has no avatar timeline entries yet.
func (d *SceneDirector) EnsureCharacterAvatarAsync(ctx context.Context, roomID, characterID string) {
	if characterID == "" || d.avatarRepo == nil || d.knowledgeRepo == nil {
		return
	}
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	if gen == nil || up == nil {
		return
	}

	bgCtx := context.WithoutCancel(ctx)
	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, 15*time.Second)
		defer cancel()
		existing, err := d.avatarRepo.ListActorAvatars(tCtx, domain.ActorTypeCharacter, characterID, -1)
		if err != nil || len(existing) > 0 {
			return
		}
		charCtx, err := d.knowledgeRepo.GetCharacterVisibility(tCtx, characterID)
		if err != nil || charCtx == nil {
			return
		}
		rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, charCtx.WorldID, characterID)
		wp := d.resolveWorldPack(tCtx, fallbackStr(charCtx.WorldID, rc.WorldID))
		effST := wp.DefaultStartTime()
		if charCtx.StartingStarTime != nil {
			effST = charCtx.StartingStarTime.Normalize()
		} else if rc.Scene.StarTime != nil {
			effST = rc.Scene.StarTime.Normalize()
		}
		effTs := effST.ToTimestamp()
		if effTs <= 0 {
			effTs = charCtx.CurrentStarTimestamp
		}
		d.enqueueAvatarJob(avatarJob{
			Kind:                   "actor_avatar",
			ActorType:              domain.ActorTypeCharacter,
			ActorID:                charCtx.ID,
			PriorityHigh:           true,
			RoomID:                 roomID,
			WorldID:                wp.ID,
			Character:              *charCtx,
			TriggerReason:          domain.AvatarTriggerInitialSpawn,
			AppearanceDelta:        BuildCharacterAppearanceDelta(*charCtx, wp),
			EffectiveStarTime:      effST,
			EffectiveStarTimestamp: effTs,
			SceneSnapshot:          rc.Scene,
		})
	}()
}

func (d *SceneDirector) enqueueCharacterAvatarUpdate(
	ctx context.Context,
	rc domain.RoomContext,
	char *domain.PlayerCharacterContext,
	triggerReason, sourceMessageID string,
	wp *domain.WorldPack,
) {
	if char == nil || char.ID == "" {
		return
	}
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	if gen == nil || up == nil || d.avatarRepo == nil {
		return
	}
	effTs := rc.Scene.StarTimestamp
	effST := resolveWorldPackPtr(wp).DefaultStartTime()
	if rc.Scene.StarTime != nil {
		effST = rc.Scene.StarTime.Normalize()
		if effTs == 0 {
			effTs = effST.ToTimestamp()
		}
	} else if effTs > 0 {
		effST = domain.StarTimeFromTimestamp(effTs)
	}
	d.enqueueAvatarJob(avatarJob{
		Kind:                   "actor_avatar",
		ActorType:              domain.ActorTypeCharacter,
		ActorID:                char.ID,
		PriorityHigh:           true,
		RoomID:                 rc.RoomID,
		WorldID:                fallbackStr(rc.WorldID, char.WorldID),
		Character:              *char,
		TriggerReason:          triggerReason,
		AppearanceDelta:        BuildCharacterAppearanceDelta(*char, wp),
		EffectiveStarTime:      effST,
		EffectiveStarTimestamp: effTs,
		SourceMessageID:        sourceMessageID,
		SceneSnapshot:          rc.Scene,
	})
}

func (d *SceneDirector) mirrorGeneratedMessagesToCirclePeers(
	ctx context.Context,
	roomID, speakerCharID string,
	generated []domain.Message,
	members []string,
	wp *domain.WorldPack,
) {
	for _, m := range generated {
		var trMap map[string]string
		if d.transRepo != nil {
			for _, loc := range d.ActiveRoomLocales(ctx, roomID) {
				if loc == "" || loc == domain.DefaultLocale {
					continue
				}
				if loaded, err := d.transRepo.GetTranslations(ctx, []string{m.ID}, loc); err == nil && loaded[m.ID] != "" {
					if trMap == nil {
						trMap = make(map[string]string)
					}
					trMap[loc] = loaded[m.ID]
				}
			}
		}
		for _, mid := range members {
			if mid == speakerCharID {
				continue
			}
			peerMsg := m
			peerMsg.ID = domain.NewULID()
			peerMsg.CharacterID = mid
			_ = d.repo.SaveMessage(ctx, peerMsg)
			if d.transRepo != nil {
				for loc, tr := range trMap {
					_ = d.transRepo.SaveTranslation(ctx, peerMsg.ID, loc, tr)
				}
			}
			if d.cache != nil {
				_ = d.cache.InvalidateRoom(ctx, roomID)
			}
			if peerMsg.SourceLocale != "" && peerMsg.SourceLocale != domain.DefaultLocale && strings.TrimSpace(peerMsg.Content) == "" {
				d.EnsureMessageBackfillAsync(roomID, []string{peerMsg.ID}, peerMsg.SourceLocale, d.otherActiveRoomLocales(ctx, roomID, peerMsg.SourceLocale))
			}
			var avatarURL string
			if m.SenderAvatarURL != nil {
				avatarURL = *m.SenderAvatarURL
			}
			var orig string
			if m.OriginalContent != nil {
				orig = *m.OriginalContent
			}
			var senderName string
			if m.SenderName != nil {
				senderName = *m.SenderName
			}
			_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
				Type:             "message.created",
				RoomID:           roomID,
				MessageID:        peerMsg.ID,
				SenderType:       peerMsg.SenderType,
				BeatType:         peerMsg.BeatType,
				SenderID:         peerMsg.SenderID,
				SenderName:       senderName,
				SenderAvatarURL:  avatarURL,
				CharacterID:      mid,
				SourceLocale:     peerMsg.SourceLocale,
				Content:          peerMsg.Content,
				CanonicalContent: peerMsg.Content,
				OriginalContent:  orig,
				Translations:     trMap,
				Scene:            peerMsg.SceneSnapshot,
				StarTimestamp:    peerMsg.StarTimestamp,
				CreatedAt:        peerMsg.CreatedAt,
			})
		}
	}
}

func (d *SceneDirector) enqueueAvatarJob(job avatarJob) bool {
	if job.Kind == "location_visual" {
		if job.Location.ID == "" {
			return false
		}
		flightKey := fmt.Sprintf("loc|%s|%s|%d", job.Location.ID, job.LocationStatus, job.EffectiveStarTimestamp)
		d.mu.Lock()
		if d.inFlightAvatar == nil {
			d.inFlightAvatar = make(map[string]bool)
		}
		if d.inFlightAvatar[flightKey] {
			d.mu.Unlock()
			return false
		}
		if !d.hasDailyAvatarQuotaLocked(false) {
			d.mu.Unlock()
			return false
		}
		d.inFlightAvatar[flightKey] = true
		d.mu.Unlock()

		d.startBgTask()
		select {
		case d.avatarQueue <- job:
			return true
		default:
			d.mu.Lock()
			delete(d.inFlightAvatar, flightKey)
			d.mu.Unlock()
			d.finishBgTask()
			return false
		}
	}

	actorType := strings.TrimSpace(job.ActorType)
	if actorType == "" {
		actorType = domain.ActorTypeNPC
	}
	actorID := strings.TrimSpace(job.ActorID)
	if actorID == "" {
		if actorType == domain.ActorTypeCharacter {
			actorID = strings.TrimSpace(job.Character.ID)
		} else {
			actorID = strings.TrimSpace(job.NPC.ID)
		}
	}
	if actorID == "" {
		return false
	}
	job.ActorType = actorType
	job.ActorID = actorID

	flightKey := fmt.Sprintf("%s|%s|%s|%d", actorType, actorID, job.TriggerReason, job.EffectiveStarTimestamp)
	cooldownKey := actorType + ":" + actorID
	isCharPriority := actorType == domain.ActorTypeCharacter

	d.mu.Lock()
	if d.inFlightAvatar == nil {
		d.inFlightAvatar = make(map[string]bool)
	}
	if d.inFlightAvatar[flightKey] {
		d.mu.Unlock()
		return false
	}
	if job.TriggerReason != domain.AvatarTriggerInitialSpawn && d.avatarCooldown > 0 {
		if lastAt, ok := d.npcAvatarCooldown[cooldownKey]; ok && time.Since(lastAt) < d.avatarCooldown {
			d.mu.Unlock()
			return false
		}
	}
	if !d.hasDailyAvatarQuotaLocked(isCharPriority) {
		d.mu.Unlock()
		if d.logger != nil {
			d.logger.Warn("avatar.daily_limit_reached", "actor_type", actorType, "actor_id", actorID, "limit", d.avatarDailyLimit)
		}
		return false
	}
	d.inFlightAvatar[flightKey] = true
	d.mu.Unlock()

	targetQueue := d.avatarQueue
	if (job.PriorityHigh || isCharPriority) && d.highAvatarQueue != nil {
		targetQueue = d.highAvatarQueue
	}

	d.startBgTask()
	select {
	case targetQueue <- job:
		return true
	default:
		d.mu.Lock()
		delete(d.inFlightAvatar, flightKey)
		d.mu.Unlock()
		d.finishBgTask()
		if d.logger != nil {
			d.logger.Warn("avatar.queue_full_dropped", "actor_type", actorType, "actor_id", actorID)
		}
		return false
	}
}

// runAvatarWorker processes queued avatar jobs strictly sequentially (concurrency = 1),
// prioritizing high-priority player character portraits ahead of NPC/location jobs.
func (d *SceneDirector) runAvatarWorker() {
	for {
		if d.highAvatarQueue != nil {
			select {
			case job, ok := <-d.highAvatarQueue:
				if !ok {
					return
				}
				d.processAvatarJob(job)
				continue
			default:
			}
		}
		select {
		case job, ok := <-d.highAvatarQueue:
			if !ok {
				return
			}
			d.processAvatarJob(job)
		case job, ok := <-d.avatarQueue:
			if !ok {
				return
			}
			d.processAvatarJob(job)
		}
	}
}

func (d *SceneDirector) processAvatarJob(job avatarJob) {
	defer d.finishBgTask()

	if job.Kind == "location_visual" {
		flightKey := fmt.Sprintf("loc|%s|%s|%d", job.Location.ID, job.LocationStatus, job.EffectiveStarTimestamp)
		defer func() {
			d.mu.Lock()
			delete(d.inFlightAvatar, flightKey)
			d.mu.Unlock()
		}()
		d.processLocationVisualJob(job)
		return
	}

	actorType := strings.TrimSpace(job.ActorType)
	if actorType == "" {
		actorType = domain.ActorTypeNPC
	}
	actorID := strings.TrimSpace(job.ActorID)
	if actorID == "" {
		if actorType == domain.ActorTypeCharacter {
			actorID = strings.TrimSpace(job.Character.ID)
		} else {
			actorID = strings.TrimSpace(job.NPC.ID)
		}
	}
	flightKey := fmt.Sprintf("%s|%s|%s|%d", actorType, actorID, job.TriggerReason, job.EffectiveStarTimestamp)
	defer func() {
		d.mu.Lock()
		delete(d.inFlightAvatar, flightKey)
		d.mu.Unlock()
	}()

	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	if gen == nil || up == nil || d.avatarRepo == nil || actorID == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()

	// Avoid duplicate initial_spawn or identical timestamp+delta entry
	existing, err := d.avatarRepo.ListActorAvatars(ctx, actorType, actorID, -1)
	if err == nil {
		if job.TriggerReason == domain.AvatarTriggerInitialSpawn && len(existing) > 0 {
			return
		}
		for _, av := range existing {
			if av.EffectiveStarTimestamp == job.EffectiveStarTimestamp &&
				strings.EqualFold(strings.TrimSpace(av.AppearanceDelta), strings.TrimSpace(job.AppearanceDelta)) {
				return
			}
		}
	}

	isCharPriority := actorType == domain.ActorTypeCharacter
	if !d.tryConsumeDailyAvatarQuotaFor(isCharPriority) {
		if d.logger != nil {
			d.logger.Warn("avatar.daily_limit_reached", "actor_type", actorType, "actor_id", actorID, "limit", d.avatarDailyLimit)
		}
		return
	}

	worldHint := job.WorldID
	if worldHint == "" {
		if isCharPriority {
			worldHint = job.Character.WorldID
		} else {
			worldHint = job.NPC.WorldID
		}
	}
	wp := d.resolveWorldPack(ctx, worldHint)

	var seedPrompt string
	var visualSeed int64
	if isCharPriority {
		seedPrompt = BuildCharacterAppearanceSeedPromptWithWorld(job.Character, wp)
		visualSeed = job.Character.VisualSeed
	} else {
		seedPrompt = BuildDefaultAppearanceSeedPromptWithWorld(job.NPC, wp)
		visualSeed = job.NPC.VisualSeed
	}
	if visualSeed <= 0 {
		visualSeed = DeriveVisualSeed(actorID)
	}
	_ = d.avatarRepo.UpdateActorVisualSeed(ctx, actorType, actorID, seedPrompt, visualSeed)

	var actorRace string
	var actorProfile *domain.AppearanceProfile
	var actorGender string
	actorKind := domain.NPCEntityKindSentient
	if isCharPriority {
		actorRace = job.Character.VisibilityProfile.Race
		actorProfile = job.Character.AppearanceProfile
		actorGender = NormalizeBinaryGender(job.Character.VisibilityProfile.Gender)
	} else {
		actorRace = job.NPC.Race
		actorProfile = job.NPC.AppearanceProfile
		actorKind = job.NPC.EffectiveEntityKind()
		actorGender = NormalizeBinaryGender(job.NPC.Gender)
	}

	deltaForPrompt := strings.TrimSpace(job.AppearanceDelta)
	if deltaForPrompt != "" && containsNonASCII(deltaForPrompt) {
		if t := d.getTranslator(); t != nil {
			tCtx, tCancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(20*time.Second))
			translateInput := deltaForPrompt
			if actorKind != domain.NPCEntityKindCreature {
				switch actorGender {
				case "female":
					translateInput = "這是一位女性：" + deltaForPrompt
				case "male":
					translateInput = "這是一位男性：" + deltaForPrompt
				}
			}
			if tr, tErr := t.Translate(tCtx, translateInput, "zh-TW", domain.DefaultLocale); tErr == nil && strings.TrimSpace(tr) != "" {
				deltaForPrompt = strings.TrimSpace(tr)
			} else if job.TriggerReason == domain.AvatarTriggerInitialSpawn {
				deltaForPrompt = ""
			}
			tCancel()
		} else if job.TriggerReason == domain.AvatarTriggerInitialSpawn {
			deltaForPrompt = ""
		}
	}
	if actorKind != domain.NPCEntityKindCreature && actorGender != "" && deltaForPrompt != "" {
		deltaForPrompt = EnforceTranslatedDeltaGender(deltaForPrompt, actorGender)
	}
	// Resolve <= T mutable appearance traits (hair, facial hair, scars, tattoos) without polluting immutable seed
	var mutState *domain.MutableAppearanceState
	if d.timelineRepo != nil {
		if stMap, sErr := d.timelineRepo.ListEntityTimelineStates(ctx, wp.ID, domain.EntityTypeActorAppearanceState, []string{actorID}, job.EffectiveStarTimestamp); sErr == nil {
			if list := stMap[actorID]; len(list) > 0 {
				var merged domain.MutableAppearanceState
				for _, st := range list {
					if job.EffectiveStarTimestamp > 0 && st.EffectiveStarTimestamp > job.EffectiveStarTimestamp {
						continue
					}
					if b, mErr := json.Marshal(st.StatePayload); mErr == nil {
						var part domain.MutableAppearanceState
						if json.Unmarshal(b, &part) == nil {
							if part.HairColor != "" {
								merged.HairColor = part.HairColor
							}
							if part.HairLength != "" {
								merged.HairLength = part.HairLength
							}
							if part.HairTexture != "" {
								merged.HairTexture = part.HairTexture
							}
							if part.FacialHair != "" {
								merged.FacialHair = part.FacialHair
							}
							if len(part.Scars) > 0 {
								merged.Scars = part.Scars
							}
							if len(part.Tattoos) > 0 {
								merged.Tattoos = part.Tattoos
							}
							if len(part.CustomMutableTraitsEN) > 0 {
								merged.CustomMutableTraitsEN = part.CustomMutableTraitsEN
							}
						}
					}
				}
				mutState = &merged
			}
		}
	}
	if mutState == nil && !isCharPriority && job.NPC.InitialMutableAppearance != nil {
		mutState = job.NPC.InitialMutableAppearance
	}
	if mutCues := domain.BuildMutableAppearanceTraitsEN(mutState); len(mutCues) > 0 {
		lowDelta := strings.ToLower(deltaForPrompt)
		deltaHasHair := strings.Contains(lowDelta, "hair") || strings.Contains(lowDelta, "bald") || strings.Contains(lowDelta, "braid")
		var missing []string
		for _, cue := range mutCues {
			lowCue := strings.ToLower(cue)
			if deltaHasHair && (strings.Contains(lowCue, "hair") || strings.Contains(lowCue, "bald")) {
				continue
			}
			if !strings.Contains(lowDelta, lowCue) {
				missing = append(missing, cue)
			}
		}
		if len(missing) > 0 {
			if deltaForPrompt != "" {
				deltaForPrompt = strings.Join(missing, ", ") + ", " + deltaForPrompt
			} else {
				deltaForPrompt = strings.Join(missing, ", ")
			}
		}
	}

	// Resolve current live scene background context for this portrait generation/update
	locSeedPrompt := ""
	sceneSnap := job.SceneSnapshot
	if strings.TrimSpace(sceneSnap.Location) != "" {
		if d.timelineRepo != nil {
			if loc, lErr := d.timelineRepo.ResolveOrCreateLocation(ctx, wp.ID, sceneSnap.Location, sceneSnap.RegionID, job.EffectiveStarTimestamp, wp); lErr == nil && loc != nil {
				locSeedPrompt = strings.TrimSpace(loc.VisualSeedPrompt)
			}
		}
		if locSeedPrompt == "" && containsNonASCII(sceneSnap.Location) && len(LookupMedievalVisualTags(sceneSnap.Location, wp)) == 0 {
			if t := d.getTranslator(); t != nil {
				tCtx, tCancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(12*time.Second))
				if tr, tErr := t.Translate(tCtx, sceneSnap.Location, "zh-TW", domain.DefaultLocale); tErr == nil && strings.TrimSpace(tr) != "" {
					locSeedPrompt = strings.TrimSpace(tr)
				}
				tCancel()
			}
		}
	}
	var scenePtr *domain.SceneSnapshot
	if strings.TrimSpace(sceneSnap.Location) != "" || strings.TrimSpace(sceneSnap.Weather) != "" || strings.TrimSpace(sceneSnap.TimeOfDay) != "" {
		scenePtr = &sceneSnap
	}
	visualPrompt := BuildAvatarVisualPromptWithScene(seedPrompt, deltaForPrompt, scenePtr, locSeedPrompt, wp)

	negPrompt := strings.TrimSpace(wp.VisualPipeline.BaseNegative)
	if raceNeg := BuildRaceNegativePromptWithWorld(actorRace, actorProfile, actorKind, wp); raceNeg != "" {
		if negPrompt != "" {
			negPrompt = negPrompt + ", " + raceNeg
		} else {
			negPrompt = raceNeg
		}
	}
	if genderNeg := BuildGenderNegativePrompt(actorGender, actorKind); genderNeg != "" {
		if negPrompt != "" {
			negPrompt = negPrompt + ", " + genderNeg
		} else {
			negPrompt = genderNeg
		}
	}

	res, err := gen.GenerateAvatar(ctx, AvatarGenerateRequest{
		NPCID:            actorID,
		Prompt:           visualPrompt,
		NegativePrompt:   negPrompt,
		Preset:           VisualPresetFullBody,
		Seed:             visualSeed,
		Steps:            4,
		WorkflowTemplate: wp.VisualPipeline.WorkflowTemplate,
		VisualPipeline:   &wp.VisualPipeline,
	})
	if err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("avatar.generate_failed", "actor_type", actorType, "actor_id", actorID, "reason", job.TriggerReason, "error", err.Error())
		}
		return
	}

	avatarID := domain.NewULID()
	ext := ImageExtensionForContentType(res.ContentType)
	keyPrefix := "npcs"
	if isCharPriority {
		keyPrefix = "characters"
	}
	objectKey := fmt.Sprintf("%s/%s/%d_%s.%s", keyPrefix, actorID, job.EffectiveStarTimestamp, avatarID, ext)
	publicURL, err := up.PutObject(ctx, objectKey, res.ContentType, res.ImageBytes)
	if err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("avatar.r2_upload_failed", "actor_type", actorType, "actor_id", actorID, "object_key", objectKey, "error", err.Error())
		}
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	effST := job.EffectiveStarTime.Normalize()
	if job.EffectiveStarTimestamp == 0 && effST.Year == domain.DefaultStarYear {
		// Keep explicit 0_initial timestamp if caller requested 0
	} else {
		effST = domain.StarTimeFromTimestamp(job.EffectiveStarTimestamp)
	}

	record := domain.ActorAvatar{
		ID:                     avatarID,
		WorldID:                wp.ID,
		ActorType:              actorType,
		ActorID:                actorID,
		EffectiveStarTime:      &effST,
		EffectiveStarTimestamp: job.EffectiveStarTimestamp,
		ImageURL:               publicURL,
		VisualPrompt:           visualPrompt,
		AppearanceDelta:        job.AppearanceDelta,
		TriggerReason:          job.TriggerReason,
		SourceMessageID:        job.SourceMessageID,
		CreatedAt:              now,
	}
	if !isCharPriority {
		record.NPCID = actorID
	}
	if err := d.avatarRepo.AppendActorAvatar(ctx, record); err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("avatar.persist_failed", "actor_type", actorType, "actor_id", actorID, "error", err.Error())
		}
		return
	}

	d.mu.Lock()
	d.npcAvatarCooldown[actorType+":"+actorID] = time.Now()
	if !isCharPriority {
		d.updateRoomSessionsLocked(job.RoomID, func(rc *domain.RoomContext) {
			for i := range rc.NPCs {
				if rc.NPCs[i].ID == actorID {
					rc.NPCs[i].AvatarURL = publicURL
					rc.NPCs[i].AppearanceSeedPrompt = seedPrompt
					rc.NPCs[i].VisualSeed = visualSeed
					rc.NPCs[i].Avatars = append(rc.NPCs[i].Avatars, record)
				}
			}
		})
	}
	d.mu.Unlock()

	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, job.RoomID)
	}

	publicRecord := record
	publicRecord.VisualPrompt = ""
	if isCharPriority {
		_ = d.broker.Publish(ctx, job.RoomID, domain.WSEvent{
			Type:                   "character.avatar.updated",
			RoomID:                 job.RoomID,
			ActorType:              domain.ActorTypeCharacter,
			ActorID:                actorID,
			CharacterID:            actorID,
			Avatar:                 &publicRecord,
			AvatarURL:              publicURL,
			EffectiveStarTimestamp: record.EffectiveStarTimestamp,
			CreatedAt:              now,
		})
		d.BroadcastRoomPresence(ctx, job.RoomID)
	} else {
		_ = d.broker.Publish(ctx, job.RoomID, domain.WSEvent{
			Type:                   "npc.avatar.updated",
			RoomID:                 job.RoomID,
			ActorType:              domain.ActorTypeNPC,
			ActorID:                actorID,
			NPCID:                  actorID,
			SenderID:               actorID,
			SenderName:             job.NPC.Name,
			Avatar:                 &publicRecord,
			AvatarURL:              publicURL,
			EffectiveStarTimestamp: record.EffectiveStarTimestamp,
			CreatedAt:              now,
		})
	}
}

func (d *SceneDirector) hasDailyAvatarQuotaLocked(characterPriority bool) bool {
	if d.avatarDailyLimit <= 0 {
		return true
	}
	today := time.Now().UTC().Format("2006-01-02")
	if d.avatarDailyDate != today {
		d.avatarDailyDate = today
		d.avatarDailyCount = 0
	}
	limit := d.avatarDailyLimit
	if characterPriority {
		reserve := d.avatarDailyLimit / 2
		if reserve < 10 {
			reserve = 10
		}
		limit += reserve
	}
	return d.avatarDailyCount < limit
}

func (d *SceneDirector) tryConsumeDailyAvatarQuota() bool {
	return d.tryConsumeDailyAvatarQuotaFor(false)
}

func (d *SceneDirector) tryConsumeDailyAvatarQuotaFor(characterPriority bool) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.hasDailyAvatarQuotaLocked(characterPriority) {
		return false
	}
	d.avatarDailyCount++
	return true
}

func (d *SceneDirector) refundDailyAvatarQuota() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.avatarDailyCount > 0 {
		d.avatarDailyCount--
	}
}

func (d *SceneDirector) seedInitialRelationshipsForSpawnedNPCs(
	ctx context.Context,
	wp *domain.WorldPack,
	roomID string,
	spawned []domain.NPC,
	speaker *domain.PlayerCharacterContext,
	starTime *domain.StarTime,
	starTs int64,
) {
	if len(spawned) == 0 {
		return
	}
	worldID := domain.DefaultWorldID
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	for _, npc := range spawned {
		if npc.ID == "" {
			continue
		}
		hasRelSeed := npc.InitialAcquaintanceStatus != "" || npc.InitialAffinity != nil || strings.TrimSpace(npc.InitialRelationshipFact) != ""
		if hasRelSeed && speaker != nil && speaker.ID != "" {
			if d.relRepo != nil {
				existing, _ := d.relRepo.GetRelationship(ctx, worldID, npc.ID, speaker.ID)
				if existing == nil {
					acq := fallbackStr(npc.InitialAcquaintanceStatus, domain.AcquaintanceFamiliar)
					aff := 0
					if npc.InitialAffinity != nil {
						aff = domain.ClampAffinity(*npc.InitialAffinity)
					}
					_ = d.relRepo.UpsertRelationship(ctx, domain.NPCPlayerRelationship{
						ID:                           domain.NewULID(),
						WorldID:                      worldID,
						NPCID:                        npc.ID,
						TargetCharacterID:            speaker.ID,
						AcquaintanceStatus:           acq,
						Affinity:                     aff,
						LastInteractionStarTimestamp: starTs,
					})
				}
			}
			if d.knowledgeRepo != nil && strings.TrimSpace(npc.InitialRelationshipFact) != "" {
				factText := strings.TrimSpace(npc.InitialRelationshipFact)
				// Never leak unrevealed player personal name when seeding initial relationship fact
				if speaker.Name != "" && !strings.HasPrefix(speaker.Name, "無名旅人") {
					factText = stripHiddenName(factText, speaker.Name)
				}
				existingFacts, _ := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, worldID, npc.ID, speaker.ID, starTs)
				cand := domain.NPCKnowledgeFact{
					ID:                   domain.NewULID(),
					WorldID:              worldID,
					NPCID:                npc.ID,
					TargetCharID:         speaker.ID,
					FactCategory:         "story",
					FactContent:          factText,
					SourceType:           "story_initialized",
					SourceActorName:      npc.Name,
					RoomID:               roomID,
					LearnedAt:            time.Now().UTC().Format(time.RFC3339),
					LearnedStarTime:      starTime,
					LearnedStarTimestamp: starTs,
					IsSuspected:          false,
				}
				if !domain.IsDuplicateNPCKnowledgeFact(existingFacts, cand) {
					_ = d.knowledgeRepo.SaveNPCKnowledge(ctx, cand)
				}
			}
		}

		// Story-explicit bidirectional NPC <-> existing NPC initial relations (<= T_spawn, never mutates master npcs/memory/items)
		for _, nr := range npc.InitialNPCRelations {
			targetID := strings.TrimSpace(nr.TargetNPCID)
			if targetID == "" || targetID == npc.ID {
				continue
			}
			acq := fallbackStr(strings.TrimSpace(nr.AcquaintanceStatus), domain.AcquaintanceAcquainted)
			aff := 25
			if acq == domain.AcquaintanceTrusted {
				aff = 60
			} else if acq == domain.AcquaintanceFamiliar {
				aff = 40
			} else if acq == domain.AcquaintanceHostile {
				aff = -55
			}
			if nr.InitialAffinity != nil {
				aff = domain.ClampAffinity(*nr.InitialAffinity)
			}
			trust := aff / 2
			if nr.InitialTrust != nil {
				trust = domain.ClampTrust(*nr.InitialTrust)
			}
			summary := strings.TrimSpace(nr.RelationshipSummary)
			pairs := [2][2]string{
				{npc.ID, targetID},
				{targetID, npc.ID},
			}
			for _, pair := range pairs {
				srcID, dstID := pair[0], pair[1]
				if d.relRepo != nil {
					existing, _ := d.relRepo.GetRelationshipByTarget(ctx, worldID, srcID, domain.RelTargetNPC, dstID)
					if existing == nil {
						_ = d.relRepo.UpsertRelationship(ctx, domain.NPCPlayerRelationship{
							ID:                           domain.NewULID(),
							WorldID:                      worldID,
							NPCID:                        srcID,
							TargetType:                   domain.RelTargetNPC,
							TargetCharacterID:            dstID,
							AcquaintanceStatus:           acq,
							Affinity:                     aff,
							Trust:                        trust,
							EvaluationSummary:            summary,
							LastInteractionStarTimestamp: starTs,
						})
					}
				}
				if d.timelineRepo != nil && starTs > 0 {
					_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
						WorldID:                worldID,
						EntityType:             domain.EntityTypeNPCRelation,
						EntityID:               npcRelationEntityID(srcID, dstID),
						TargetStatus:           domain.EntityStatusRelationUpdated,
						EffectiveStarTime:      starTime,
						EffectiveStarTimestamp: starTs,
						StatePayload: map[string]any{
							"npc_id":              srcID,
							"target_npc_id":       dstID,
							"affinity":            aff,
							"trust":               trust,
							"acquaintance_status": acq,
							"evaluation_summary":  summary,
						},
						SummaryEN: fmt.Sprintf("Story-initialized acquaintance between %s and %s", srcID, dstID),
					})
				}
			}
		}
	}
}
