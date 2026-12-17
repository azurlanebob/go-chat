package director

import (
	"context"
	"fmt"
	"log/slog"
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

type pendingTimeTurn struct {
	RoomID       string
	SenderID     string
	SenderName   string
	Speaker      *domain.PlayerCharacterContext
	UserMsg      domain.Message
	OriginalText string
	Confirmation domain.TimeAdvanceConfirmation
}

type avatarJob struct {
	RoomID                 string
	NPC                    domain.NPC
	TriggerReason          string
	AppearanceDelta        string
	EffectiveStarTime      domain.StarTime
	EffectiveStarTimestamp int64
	SourceMessageID        string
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
	cache              repository.HotCache
	localeCache        repository.LocaleHotCache
	roomStateCache     repository.RoomStateCache
	broker             repository.PubSubBroker
	streamer           LLMStreamer
	completer          LLMCompleter
	translator         Translator
	avatarGen          AvatarGenerator
	uploader           repository.ObjectUploader
	maxTurnsPerRound   int
	transitionCooldown time.Duration
	transitionTimeout  time.Duration
	avatarDailyLimit   int
	avatarCooldown     time.Duration
	logger             *slog.Logger

	mu                 sync.RWMutex
	rooms              map[string]domain.RoomContext
	roomLocales        map[string]map[string]string
	pending            map[string]pendingTimeTurn
	lastAutoTransition map[string]time.Time
	inFlightBackfill   map[string]bool
	inFlightAvatar     map[string]bool
	npcAvatarCooldown  map[string]time.Time
	avatarDailyDate    string
	avatarDailyCount   int
	avatarQueue        chan avatarJob
	avatarWorkerOnce   sync.Once
	bgWg               sync.WaitGroup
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
	var localeCache repository.LocaleHotCache
	if lc, ok := cache.(repository.LocaleHotCache); ok {
		localeCache = lc
	}
	var roomStateCache repository.RoomStateCache
	if rc, ok := cache.(repository.RoomStateCache); ok {
		roomStateCache = rc
	}
	var completer LLMCompleter
	if c, ok := streamer.(LLMCompleter); ok {
		completer = c
	}
	var translator Translator
	if completer != nil {
		translator = NewLLMTranslator(completer, logger)
	}
	return &SceneDirector{
		repo:               repo,
		transRepo:          transRepo,
		knowledgeRepo:      knowledgeRepo,
		roomNPCRepo:        roomNPCRepo,
		avatarRepo:         avatarRepo,
		cache:              cache,
		localeCache:        localeCache,
		roomStateCache:     roomStateCache,
		broker:             broker,
		streamer:           streamer,
		completer:          completer,
		translator:         translator,
		maxTurnsPerRound:   maxTurns,
		transitionCooldown: 30 * time.Second,
		transitionTimeout:  10 * time.Second,
		avatarDailyLimit:   40,
		avatarCooldown:     60 * time.Second,
		logger:             logger,
		rooms:              make(map[string]domain.RoomContext),
		roomLocales:        make(map[string]map[string]string),
		pending:            make(map[string]pendingTimeTurn),
		lastAutoTransition: make(map[string]time.Time),
		inFlightBackfill:   make(map[string]bool),
		inFlightAvatar:     make(map[string]bool),
		npcAvatarCooldown:  make(map[string]time.Time),
		avatarQueue:        make(chan avatarJob, 64),
	}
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
	d.completer = c
	if c != nil && d.getTranslator() == nil {
		d.SetTranslator(NewLLMTranslator(c, d.logger))
	}
}

// WaitBackgroundTasks blocks until all asynchronous extraction goroutines finish (primarily for tests).
func (d *SceneDirector) WaitBackgroundTasks() {
	d.bgWg.Wait()
}

// LLMStatus returns the active LLM provider and fallback chain health snapshot, if supported.
func (d *SceneDirector) LLMStatus() *domain.LLMStatusSnapshot {
	if reporter, ok := d.streamer.(LLMStatusReporter); ok {
		snap := reporter.StatusSnapshot()
		return &snap
	}
	return nil
}

// GetOrDefaultRoom returns the active scene (loading Redis/TiDB state if available) and NPC roster for a room.
func (d *SceneDirector) GetOrDefaultRoom(roomID string) domain.RoomContext {
	d.mu.RLock()
	rc, ok := d.rooms[roomID]
	d.mu.RUnlock()
	if ok {
		return rc.Clone()
	}

	if d.roomStateCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		cached, hit, err := d.roomStateCache.GetRoomState(ctx, roomID)
		cancel()
		if err == nil && hit && cached != nil {
			cloned := cached.Clone()
			d.mu.Lock()
			d.rooms[roomID] = cloned.Clone()
			d.mu.Unlock()
			return cloned
		}
	}

	baseline := domain.DefaultRoomBaseline(roomID)
	snap := domain.SceneSnapshot{
		Location:   baseline.Location,
		Weather:    baseline.Weather,
		TimeOfDay:  "黃昏",
		Atmosphere: baseline.Atmosphere,
		RegionID:   baseline.RegionID,
		RegionName: baseline.RegionName,
	}
	domain.SyncSceneCalendar(&snap, domain.DefaultStarTime(), baseline.Calendar)

	if d.knowledgeRepo != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		loaded, err := d.knowledgeRepo.GetRoomScene(ctx, roomID)
		cancel()
		if err == nil && loaded != nil {
			snap = *loaded
		}
	}

	npcs := []domain.NPC{
		{
			ID:                   "npc-innkeeper",
			Name:                 "老闆娘・艾琳",
			Race:                 "人類",
			RPGClass:             "酒館掌櫃",
			AvatarURL:            "https://cdn.azurlane.uk/npcs/npc-innkeeper/0_initial.jpg",
			PersonaPrompt:        "熱情爽朗的港邊酒館老闆娘，總會關心旅人冷暖並提供熱湯。",
			SpeakingStyle:        "親切自然、偶爾帶點打趣",
			LifeGoal:             "把星錨酒館經營成港邊最溫暖的旅人避風港，收集各地冒險故事與食譜",
			Mobility:             domain.NPCMobilityAnchored,
			HomeLocation:         "港邊酒館",
			AppearanceSummary:    "繫著亞麻圍裙、神色溫暖幹練的酒館女主人",
			AppearanceSeedPrompt: "medieval fantasy portrait of a warm-hearted human female tavern innkeeper in her thirties, chestnut hair tied back, warm amber eyes, linen apron over practical tavern dress, soft candlelight, painterly oil RPG character portrait",
			VisualSeed:           101101,
			Location:             "港邊酒館",
			IsActive:             LocationsMatch("港邊酒館", snap.Location),
			IsEngaged:            LocationsMatch("港邊酒館", snap.Location),
			Mood:                 "熱情",
			PersonalityProfile: &domain.NPCPersonalityProfile{
				SuspicionLevel: 40,
				Directness:     65,
				Warmth:         90,
				Curiosity:      75,
				Traits:         []string{"世故圓融", "熱情好客", "愛聽故事"},
			},
		},
		{
			ID:                   "npc-knight",
			Name:                 "流浪劍士・雷恩",
			Race:                 "半精靈",
			RPGClass:             "符文劍士",
			AvatarURL:            "https://cdn.azurlane.uk/npcs/npc-knight/0_initial.jpg",
			PersonaPrompt:        "冷靜敏銳的流浪劍士，話不多但觀察力極強，對天氣與異象格外警覺。",
			SpeakingStyle:        "簡短沉穩、略帶防備",
			LifeGoal:             "追尋失落的符文劍術傳承並守護無辜旅人免受暗影侵擾",
			Mobility:             domain.NPCMobilityCompanion,
			HomeLocation:         "港邊酒館",
			AppearanceSummary:    "身披深藍旅袍、腰佩微光符文長劍的半精靈劍士",
			AppearanceSeedPrompt: "medieval fantasy portrait of a stoic half-elf male wandering swordsman, slightly pointed ears, dark tousled hair, sharp grey eyes, deep blue traveling cloak over leather armor, rune-etched longsword hilt visible, moody painterly oil RPG character portrait",
			VisualSeed:           202202,
			Location:             snap.Location,
			IsActive:             true,
			IsEngaged:            true,
			Mood:                 "警覺",
			PersonalityProfile: &domain.NPCPersonalityProfile{
				SuspicionLevel: 85,
				Directness:     75,
				Warmth:         35,
				Curiosity:      55,
				Traits:         []string{"高度戒備", "觀察入微", "重諾守信"},
			},
		},
	}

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

	defaultRoom := domain.RoomContext{
		RoomID:          roomID,
		Scene:           snap,
		NPCs:            npcs,
		LocationHistory: []string{snap.Location},
	}

	d.mu.Lock()
	d.rooms[roomID] = defaultRoom.Clone()
	d.mu.Unlock()
	if d.roomStateCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = d.roomStateCache.PutRoomState(ctx, roomID, defaultRoom.Clone(), 6*time.Hour)
		cancel()
	}
	return defaultRoom.Clone()
}

// SetRoomContext updates a room's NPCs and scene (useful for rooms with custom NPC personalities).
func (d *SceneDirector) SetRoomContext(rc domain.RoomContext) {
	d.mu.Lock()
	d.rooms[rc.RoomID] = rc.Clone()
	d.mu.Unlock()
}

// ResolveCharacterStarTimestamp returns the character's current Star Calendar timestamp, or 0 if unavailable.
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

// ProjectRoomNPCsForViewer strips internal hidden fields and strictly truncates each NPC's
// avatar timeline to effective_star_timestamp <= asOfStarTimestamp (causality isolation).
func (d *SceneDirector) ProjectRoomNPCsForViewer(ctx context.Context, npcs []domain.NPC, asOfStarTimestamp int64) []domain.NPC {
	if len(npcs) == 0 {
		return nil
	}
	var avatarMap map[string][]domain.NPCAvatar
	if d.avatarRepo != nil {
		ids := make([]string, 0, len(npcs))
		for _, n := range npcs {
			ids = append(ids, n.ID)
		}
		if loaded, err := d.avatarRepo.ListNPCAvatarsBatch(ctx, ids, -1); err == nil {
			avatarMap = loaded
		}
	}

	out := make([]domain.NPC, 0, len(npcs))
	for _, npc := range npcs {
		if asOfStarTimestamp > 0 && npc.IsDynamic && npc.DiscoveredStarTimestamp > asOfStarTimestamp {
			continue
		}
		timeline := avatarMap[npc.ID]
		if len(timeline) == 0 {
			timeline = npc.Avatars
		}
		out = append(out, domain.SanitizeNPCForViewer(npc, timeline, asOfStarTimestamp))
	}
	return out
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
	rc := d.GetOrDefaultRoom(roomID)
	if characterID != "" && d.knowledgeRepo != nil {
		if charCtx, err := d.knowledgeRepo.GetCharacterVisibility(ctx, characterID); err == nil && charCtx != nil && charCtx.CurrentStarTime != nil {
			cal := calendarForScene(rc.Scene)
			domain.SyncSceneCalendar(&rc.Scene, *charCtx.CurrentStarTime, cal)
			d.mu.Lock()
			d.rooms[roomID] = rc
			d.mu.Unlock()
		}
	}
	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     characterID,
		Scene:           &sceneCopy,
		NPCs:            d.ProjectRoomNPCsForViewer(ctx, rc.ActiveNPCs(), sceneCopy.StarTimestamp),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})
	return sceneCopy
}

// UpdateScene mutates room/character scene state (location/weather/star_time/calendar/atmosphere),
// updates anchored vs companion NPC presence, persists to TiDB/Redis, broadcasts scene.updated,
// and triggers narrator + NPC reactions.
func (d *SceneDirector) UpdateScene(ctx context.Context, roomID string, next domain.SceneSnapshot, characterID string) ([]domain.Message, error) {
	ctx, span := directorTracer.Start(ctx, "ws.scene_update", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("scene.weather", next.Weather),
		attribute.String("scene.location", next.Location),
	)

	rc := d.GetOrDefaultRoom(roomID)
	prevLoc := rc.Scene.Location
	if next.Location != "" {
		rc.Scene.Location = next.Location
	}
	if next.Weather != "" {
		rc.Scene.Weather = next.Weather
	}
	if next.Atmosphere != "" {
		rc.Scene.Atmosphere = next.Atmosphere
	}

	cal := calendarForScene(rc.Scene)
	if next.CalendarID != "" {
		if c, ok := domain.DefaultCalendars()[next.CalendarID]; ok {
			cal = c
		}
	}

	currentST := domain.DefaultStarTime()
	if rc.Scene.StarTime != nil {
		currentST = *rc.Scene.StarTime
	}

	if next.StarTime != nil {
		currentST = next.StarTime.Normalize()
	} else if next.TimeOfDay != "" && next.TimeOfDay != rc.Scene.TimeOfDay {
		h, m := domain.TimeOfDayToHourMinute(next.TimeOfDay)
		currentST = currentST.AdvanceToTimeOfDay(h, m, false)
	}

	domain.SyncSceneCalendar(&rc.Scene, currentST, cal)

	if next.Location != "" && !LocationsMatch(prevLoc, rc.Scene.Location) {
		rc.LocationHistory = appendLocationHistory(rc.LocationHistory, rc.Scene.Location)
		applyLocationMobilityToNPCs(&rc, prevLoc, rc.Scene.Location, nil)
	}

	d.mu.Lock()
	d.rooms[roomID] = rc.Clone()
	d.mu.Unlock()

	var speaker *domain.PlayerCharacterContext
	if characterID != "" && d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, currentST); err == nil && updated != nil {
			speaker = updated
		}
	}
	d.enrichLocationTranslations(ctx, &rc.Scene, d.ActiveRoomLocales(ctx, roomID))
	d.persistRoomContext(ctx, rc.Clone(), nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     characterID,
		Scene:           &sceneCopy,
		NPCs:            rc.ActiveNPCs(),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})

	return d.runRoundWithSpeaker(ctx, rc, true, "場景環境變化", speaker)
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
	srcLocale := domain.NormalizeLocale(sourceLocale)
	ctx, span := directorTracer.Start(ctx, "ws.user_message", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("chat.character_id", characterID),
		attribute.String("chat.source_locale", srcLocale),
		attribute.Int("chat.content_chars", len([]rune(content))),
	)

	rc := d.GetOrDefaultRoom(roomID)
	if senderID == "" {
		senderID = "player-1"
	}
	if senderName == "" {
		senderName = defaultNamelessActor
	}

	speaker := d.resolveSpeakerContext(ctx, characterID, senderName, visibility)

	// Bind scene StarTime to the active character's personal timeline if available
	cal := calendarForScene(rc.Scene)
	activeStarTime := domain.DefaultStarTime()
	if rc.Scene.StarTime != nil {
		activeStarTime = rc.Scene.StarTime.Normalize()
	}
	if speaker != nil && speaker.CurrentStarTime != nil {
		activeStarTime = speaker.CurrentStarTime.Normalize()
	}
	domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)

	canonicalContent := content
	var originalPtr *string
	if srcLocale != domain.DefaultLocale {
		originalPtr = domain.StrPtr(content)
		canonicalContent = d.translateWithFallback(ctx, content, srcLocale, domain.DefaultLocale)
	}

	intent := ParseTimeIntent(content)
	if intent.Kind == TimeIntentNone && canonicalContent != content {
		intent = ParseTimeIntent(canonicalContent)
	}

	// Fuzzy time description: save user message, emit confirmation card, and pause narrator/NPC responses!
	if intent.Kind == TimeIntentFuzzy {
		sceneCopy := rc.Scene
		userMsg := domain.Message{
			ID:              domain.NewULID(),
			RoomID:          roomID,
			SenderType:      domain.SenderUser,
			SenderID:        senderID,
			SenderName:      domain.StrPtr(senderName),
			CharacterID:     characterID,
			SourceLocale:    srcLocale,
			Content:         canonicalContent,
			OriginalContent: originalPtr,
			SceneSnapshot:   &sceneCopy,
			StarTimestamp:   sceneCopy.StarTimestamp,
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		}
		if err := d.repo.SaveMessage(ctx, userMsg); err != nil {
			return nil, err
		}
		userTranslations := d.translateAndPersistForActiveLocales(ctx, roomID, userMsg.ID, canonicalContent, srcLocale, content)
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "message.created",
			RoomID:           roomID,
			MessageID:        userMsg.ID,
			SenderType:       userMsg.SenderType,
			SenderID:         userMsg.SenderID,
			SenderName:       senderName,
			CharacterID:      characterID,
			SourceLocale:     srcLocale,
			Content:          canonicalContent,
			CanonicalContent: canonicalContent,
			OriginalContent:  content,
			Translations:     userTranslations,
			Scene:            &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        userMsg.CreatedAt,
		})

		confirm := buildFuzzyTimeConfirmation(characterID, senderID, senderName, content, intent.Description, activeStarTime)
		d.mu.Lock()
		d.pending[confirm.PendingID] = pendingTimeTurn{
			RoomID:       roomID,
			SenderID:     senderID,
			SenderName:   senderName,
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
	if intent.Kind != TimeIntentNone {
		nextStarTime, majorShift := ApplyTimeIntent(activeStarTime, intent)
		activeStarTime = nextStarTime
		domain.SyncSceneCalendar(&rc.Scene, activeStarTime, cal)
		includeNarrator = majorShift
		triggerReason = intent.Description
		timeUpdated = true

		if characterID != "" && d.knowledgeRepo != nil {
			if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, activeStarTime); err == nil && updated != nil {
				speaker = updated
			}
		}
	}

	// Same-round pre-filtered narrative scene transition & dynamic NPC spawning
	beforeEngaged := engagedNPCIDSet(rc)
	transInput := content
	if !ShouldEvaluateSceneTransition(transInput, false) && canonicalContent != content {
		transInput = canonicalContent
	}
	sceneChanged, npcChanged, transReason, newlySpawned, respondingNames := d.evaluateNarrativeSceneTransition(ctx, &rc, transInput, canonicalContent, cal, !timeUpdated)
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
	newlyEngaged := newlyEngagedNPCIDs(rc, beforeEngaged)

	if timeUpdated || sceneChanged || npcChanged {
		d.enrichLocationTranslations(ctx, &rc.Scene, d.ActiveRoomLocales(ctx, roomID))
		d.mu.Lock()
		d.rooms[roomID] = rc.Clone()
		d.mu.Unlock()
		d.persistRoomContext(ctx, rc.Clone(), newlySpawned)

		updatedScene := rc.Scene
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "scene.updated",
			RoomID:           roomID,
			CharacterID:      characterID,
			Scene:            &updatedScene,
			NPCs:             rc.ActiveNPCs(),
			LocationHistory:  append([]string(nil), rc.LocationHistory...),
			TransitionReason: transReason,
			CreatedAt:        time.Now().UTC().Format(time.RFC3339),
		})
	}

	// If no async LLM completer is attached, fall back to deterministic regex self-disclosure extraction
	if d.completer == nil {
		d.recordSelfDisclosures(ctx, rc, speaker, senderName, content, activeStarTime)
		if canonicalContent != content {
			d.recordSelfDisclosures(ctx, rc, speaker, senderName, canonicalContent, activeStarTime)
		}
	}

	sceneCopy := rc.Scene
	userMsg := domain.Message{
		ID:              domain.NewULID(),
		RoomID:          roomID,
		SenderType:      domain.SenderUser,
		SenderID:        senderID,
		SenderName:      domain.StrPtr(senderName),
		CharacterID:     characterID,
		SourceLocale:    srcLocale,
		Content:         canonicalContent,
		OriginalContent: originalPtr,
		SceneSnapshot:   &sceneCopy,
		StarTimestamp:   sceneCopy.StarTimestamp,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	}

	if err := d.repo.SaveMessage(ctx, userMsg); err != nil {
		return nil, err
	}
	speaker, _ = d.incrementConversationTick(ctx, &rc, speaker, cal, timeUpdated)

	userTranslations := d.translateAndPersistForActiveLocales(ctx, roomID, userMsg.ID, canonicalContent, srcLocale, content)
	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, roomID)
	}
	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:             "message.created",
		RoomID:           roomID,
		MessageID:        userMsg.ID,
		SenderType:       userMsg.SenderType,
		SenderID:         userMsg.SenderID,
		SenderName:       senderName,
		CharacterID:      characterID,
		SourceLocale:     srcLocale,
		Content:          canonicalContent,
		CanonicalContent: canonicalContent,
		OriginalContent:  content,
		Translations:     userTranslations,
		Scene:            &sceneCopy,
		StarTimestamp:    sceneCopy.StarTimestamp,
		CreatedAt:        userMsg.CreatedAt,
	})

	d.scheduleBackgroundExtraction(ctx, rc, userMsg, speaker)

	return d.runRoundWithSpeakerSelective(ctx, rc, includeNarrator, triggerReason, speaker, newlyEngaged, content, canonicalContent, respondingNames)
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
	d.bgWg.Add(1)
	go func() {
		defer d.bgWg.Done()
		timeoutCtx, cancel := context.WithTimeout(extractCtx, 20*time.Second)
		defer cancel()
		d.runBackgroundExtraction(timeoutCtx, rc, userMsg, speakerCopy)
	}()
}

// ConfirmTimeAdvance resolves a paused fuzzy-time confirmation, advances the Star Calendar,
// broadcasts scene.updated, and resumes narrator + NPC responses at the confirmed Star Time.
func (d *SceneDirector) ConfirmTimeAdvance(
	ctx context.Context,
	roomID string,
	confirm domain.TimeAdvanceConfirmation,
) ([]domain.Message, error) {
	d.mu.Lock()
	pending, ok := d.pending[confirm.PendingID]
	if ok {
		delete(d.pending, confirm.PendingID)
	}
	d.mu.Unlock()

	if !ok {
		return nil, fmt.Errorf("pending time confirmation %q not found", confirm.PendingID)
	}

	rc := d.GetOrDefaultRoom(roomID)
	cal := calendarForScene(rc.Scene)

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
	sceneChanged, _, transReason, newlySpawned, respondingNames := d.evaluateNarrativeSceneTransition(ctx, &rc, pending.OriginalText, pending.UserMsg.Content, cal, false)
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

	d.mu.Lock()
	d.rooms[roomID] = rc.Clone()
	d.mu.Unlock()

	speaker := pending.Speaker
	if speaker != nil && speaker.ID != "" && d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, speaker.ID, chosen); err == nil && updated != nil {
			speaker = updated
		}
	}
	d.persistRoomContext(ctx, rc.Clone(), newlySpawned)

	if d.completer == nil {
		d.recordSelfDisclosures(ctx, rc, speaker, pending.SenderName, pending.OriginalText, chosen)
	} else {
		d.scheduleBackgroundExtraction(ctx, rc, pending.UserMsg, speaker)
	}

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           roomID,
		CharacterID:      pending.Confirmation.CharacterID,
		Scene:            &sceneCopy,
		NPCs:             rc.ActiveNPCs(),
		LocationHistory:  append([]string(nil), rc.LocationHistory...),
		TransitionReason: transReason,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	})

	return d.runRoundWithSpeakerSelective(ctx, rc, includeNarrator, reason, speaker, nil, pending.OriginalText, pending.UserMsg.Content, respondingNames)
}

func buildFuzzyTimeConfirmation(characterID, senderID, senderName, originalText, reason string, current domain.StarTime) domain.TimeAdvanceConfirmation {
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
				Label:       fmt.Sprintf("隔天清晨（%s）", domain.FormatStarTimeShort(nextMorning)),
				StarTime:    nextMorning,
				NextMorning: true,
			},
			{
				ID:       "plus_3_days",
				Label:    fmt.Sprintf("+3 天（%s）", domain.FormatStarTimeShort(plus3Days)),
				StarTime: plus3Days,
				Days:     3,
			},
			{
				ID:       "plus_1_month",
				Label:    fmt.Sprintf("+1 個月（%s）", domain.FormatStarTimeShort(plus1Month)),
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
	if speaker == nil || speaker.ID == "" || d.knowledgeRepo == nil {
		return
	}
	disclosures := ExtractSelfDisclosures(content)
	if len(disclosures) == 0 {
		return
	}
	norm := starTime.Normalize()
	ts := norm.ToTimestamp()

	for _, disc := range disclosures {
		suspected := false
		if disc.Field == "name" && speaker.Name != "" && speaker.Name != defaultNamelessActor && speaker.Name != disc.CardValue {
			suspected = true
		}
		_ = d.knowledgeRepo.AppendCharacterStoryFact(ctx, speaker.ID, disc.Field, disc.CardValue, norm, suspected)
		for _, npc := range rc.NPCs {
			_ = d.knowledgeRepo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
				ID:                   domain.NewULID(),
				NPCID:                npc.ID,
				TargetCharID:         speaker.ID,
				FactCategory:         disc.FactCategory,
				FactContent:          disc.FactContent,
				SourceType:           "self_disclosed",
				SourceActorName:      fallbackStr(senderName, defaultNamelessActor),
				RoomID:               rc.RoomID,
				LearnedAt:            time.Now().UTC().Format(time.RFC3339),
				LearnedStarTime:      &norm,
				LearnedStarTimestamp: ts,
				IsSuspected:          suspected,
			})
		}
	}
}

func calendarForScene(sc domain.SceneSnapshot) domain.CalendarConfig {
	cals := domain.DefaultCalendars()
	if sc.CalendarID != "" {
		if cal, ok := cals[sc.CalendarID]; ok {
			return cal
		}
	}
	return cals["orion"]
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
	for _, npc := range rc.NPCs {
		facts, err := d.knowledgeRepo.ListNPCKnowledge(ctx, npc.ID, speaker.ID, asOfStarTs)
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

	sysPrompt, userPrompt := BuildExtractionPrompts(speaker, rc, history, userMsg.Content, inRoomKnowledge)
	rawJSON, err := d.completer.Complete(ctx, sysPrompt, userPrompt)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		if d.logger != nil {
			d.logger.Warn("director.extraction_llm_failed", "character_id", speaker.ID, "error", err.Error())
		}
		return
	}

	delta, err := ParseExtractionDelta(rawJSON)
	if err != nil {
		span.RecordError(err)
		if d.logger != nil {
			d.logger.Warn("director.extraction_parse_failed", "character_id", speaker.ID, "error", err.Error())
		}
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	updated, changes, addedFacts, hasChanges := ApplyExtractionDelta(speaker, delta, rc, userMsg.SenderID, now)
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
	var asOfStarTs int64
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		asOfStarTs = speaker.CurrentStarTimestamp
	} else if rc.Scene.StarTimestamp > 0 {
		asOfStarTs = rc.Scene.StarTimestamp
	}

	// Load short-term context filtered strictly by causality (star_timestamp <= character's current timeline)
	var (
		recentDesc []domain.Message
		err        error
	)
	if d.knowledgeRepo != nil && asOfStarTs > 0 {
		recentDesc, err = d.knowledgeRepo.FetchMessagesByCausality(ctx, rc.RoomID, asOfStarTs, 20)
	} else {
		recentDesc, err = d.repo.FetchCursorPage(ctx, rc.RoomID, "", 20)
	}
	if err != nil {
		return nil, err
	}
	history := reverseMessages(recentDesc)

	turns := d.planTurnsSelective(rc, includeNarrator, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, history)
	for i := range turns {
		if turns[i].SenderType == domain.SenderNarrator && speaker != nil {
			turns[i].Speaker = speaker
		}
		if turns[i].SenderType == domain.SenderNPC && speaker != nil {
			turns[i].Speaker = speaker
			if speaker.ID != "" && d.knowledgeRepo != nil {
				facts, err := d.knowledgeRepo.ListNPCKnowledge(ctx, turns[i].SenderID, speaker.ID, asOfStarTs)
				if err != nil {
					if d.logger != nil {
						d.logger.Warn("director.load_npc_knowledge_failed", "npc_id", turns[i].SenderID, "character_id", speaker.ID, "error", err.Error())
					}
				} else {
					turns[i].KnownFacts = facts
				}
			}
		}
	}

	generated := make([]domain.Message, 0, len(turns))
	cal := calendarForScene(rc.Scene)
	translator := d.getTranslator()
	activeNonEn := filterNonEnglishLocales(d.ActiveRoomLocales(ctx, rc.RoomID))
	spokenNPCIDs := make(map[string]bool, len(turns)+1)
	npcHandoffs := 0
	const maxNPCHandoffsPerRound = 1

	for turnIdx := 0; turnIdx < len(turns); turnIdx++ {
		turn := turns[turnIdx]
		if turn.SenderType == domain.SenderNPC && turn.SenderID != "" {
			spokenNPCIDs[turn.SenderID] = true
		}
		msgID := domain.NewULID()
		sceneCopy := rc.Scene
		senderAvatarURL := ""
		if turn.SenderType == domain.SenderNPC {
			senderAvatarURL = d.resolveNPCAvatarAt(ctx, turn.SenderID, sceneCopy.StarTimestamp)
		}

		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:            "message.stream.start",
			RoomID:          rc.RoomID,
			MessageID:       msgID,
			SenderType:      turn.SenderType,
			SenderID:        turn.SenderID,
			SenderName:      turn.SenderName,
			SenderAvatarURL: senderAvatarURL,
			StarTimestamp:   sceneCopy.StarTimestamp,
			SourceLocale:    domain.DefaultLocale,
			Scene:           &sceneCopy,
		})

		turnMeta := &LLMCallMeta{}
		turnCtx, turnSpan := directorTracer.Start(WithLLMCallMeta(ctx, turnMeta), "llm.stream_turn", trace.WithSpanKind(trace.SpanKindClient))
		turnSpan.SetAttributes(
			attribute.String("chat.room_id", rc.RoomID),
			attribute.String("speaker.type", string(turn.SenderType)),
			attribute.String("speaker.id", turn.SenderID),
			attribute.String("speaker.name", turn.SenderName),
			attribute.String("scene.weather", rc.Scene.Weather),
			attribute.String("scene.location", rc.Scene.Location),
		)

		translateStreaming := translator != nil && len(activeNonEn) > 0
		var splitter *SentenceSplitter
		translatedBuf := make(map[string]*strings.Builder, len(activeNonEn))
		droppedSentence := make(map[string]bool, len(activeNonEn))
		if translateStreaming {
			splitter = &SentenceSplitter{}
			for _, loc := range activeNonEn {
				translatedBuf[loc] = &strings.Builder{}
			}
		}

		firstChunk := true
		fullContent, err := d.streamer.StreamTurn(turnCtx, rc, history, turn, reason, func(chunk string) error {
			evt := domain.WSEvent{
				Type:        "message.stream.delta",
				RoomID:      rc.RoomID,
				MessageID:   msgID,
				SenderType:  turn.SenderType,
				SenderID:    turn.SenderID,
				SenderName:  turn.SenderName,
				Chunk:       chunk,
				LLMProvider: turnMeta.Provider,
				LLMModel:    turnMeta.Model,
				LLMFallback: turnMeta.FallbackUsed,
			}
			if translateStreaming {
				evt.Locale = domain.DefaultLocale
			}
			if firstChunk {
				firstChunk = false
				evt.LLM = d.LLMStatus()
			}
			if err := d.broker.Publish(turnCtx, rc.RoomID, evt); err != nil {
				return err
			}

			if translateStreaming && splitter != nil {
				for _, sentence := range splitter.Push(chunk) {
					sentMap := d.translateToLocales(turnCtx, translator, sentence, domain.DefaultLocale, activeNonEn)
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
							MessageID:         msgID,
							SenderType:        turn.SenderType,
							SenderID:          turn.SenderID,
							SenderName:        turn.SenderName,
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
			turnSpan.RecordError(err)
			turnSpan.SetStatus(codes.Error, err.Error())
			turnSpan.End()
			if d.logger != nil {
				d.logger.Error("director.stream_turn_failed", "room_id", rc.RoomID, "speaker", turn.SenderID, "error", err.Error())
			}
			_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
				Type:      "message.stream.error",
				RoomID:    rc.RoomID,
				MessageID: msgID,
				Error:     err.Error(),
			})
			return generated, err
		}
		turnSpan.SetAttributes(attribute.Int("llm.response_chars", len([]rune(fullContent))))
		turnSpan.End()

		if translateStreaming && splitter != nil {
			for _, sentence := range splitter.Flush() {
				sentMap := d.translateToLocales(ctx, translator, sentence, domain.DefaultLocale, activeNonEn)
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
						MessageID:         msgID,
						SenderType:        turn.SenderType,
						SenderID:          turn.SenderID,
						SenderName:        turn.SenderName,
						ChunkTranslations: sentMap,
						LLMProvider:       turnMeta.Provider,
						LLMModel:          turnMeta.Model,
						LLMFallback:       turnMeta.FallbackUsed,
					})
				}
			}
		}

		finalTranslations := make(map[string]string, len(activeNonEn))
		if translateStreaming {
			var missing []string
			for _, loc := range activeNonEn {
				if b := translatedBuf[loc]; b != nil && !droppedSentence[loc] && strings.TrimSpace(b.String()) != "" {
					finalTranslations[loc] = strings.TrimSpace(b.String())
				} else {
					missing = append(missing, loc)
				}
			}
			if len(missing) > 0 && strings.TrimSpace(fullContent) != "" {
				for loc, tr := range d.translateToLocales(ctx, translator, fullContent, domain.DefaultLocale, missing) {
					if tr != "" {
						finalTranslations[loc] = tr
					}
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
		charID := ""
		if speaker != nil {
			charID = speaker.ID
		}
		var senderAvatarPtr *string
		if senderAvatarURL != "" {
			senderAvatarPtr = domain.StrPtr(senderAvatarURL)
		}
		completed := domain.Message{
			ID:               msgID,
			RoomID:           rc.RoomID,
			SenderType:       turn.SenderType,
			SenderID:         turn.SenderID,
			SenderName:       domain.StrPtr(turn.SenderName),
			CharacterID:      charID,
			SourceLocale:     domain.DefaultLocale,
			Content:          fullContent,
			CanonicalContent: fullContent,
			SenderAvatarURL:  senderAvatarPtr,
			SceneSnapshot:    &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        now,
		}

		saveCtx, saveSpan := directorTracer.Start(ctx, "tidb.save_message")
		saveSpan.SetAttributes(attribute.String("db.system", "mysql"), attribute.String("db.operation", "INSERT"), attribute.String("db.sql.table", "chat_messages"))
		if err := d.repo.SaveMessage(saveCtx, completed); err != nil {
			saveSpan.RecordError(err)
			saveSpan.SetStatus(codes.Error, err.Error())
			saveSpan.End()
			return generated, err
		}
		saveSpan.End()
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
			MessageID:        completed.ID,
			SenderType:       completed.SenderType,
			SenderID:         completed.SenderID,
			SenderName:       turn.SenderName,
			SenderAvatarURL:  senderAvatarURL,
			StarTimestamp:    sceneCopy.StarTimestamp,
			SourceLocale:     domain.DefaultLocale,
			Content:          completed.Content,
			CanonicalContent: completed.Content,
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
		if completed.SenderType == domain.SenderNPC {
			speaker, _ = d.incrementConversationTick(ctx, &rc, speaker, cal, false)

			// NPC-to-NPC handoff: if an NPC directly asks/addresses another present NPC,
			// schedule that target NPC to reply immediately (capped at 1 handoff per round).
			if npcHandoffs < maxNPCHandoffsPerRound {
				if nextNPC := findNPCAddressedByNPCReply(rc.NPCs, completed.SenderID, completed.Content, finalTranslations, spokenNPCIDs, turns[turnIdx+1:]); nextNPC != nil {
					if !nextNPC.IsEngaged {
						for idx := range rc.NPCs {
							if rc.NPCs[idx].ID == nextNPC.ID {
								rc.NPCs[idx].IsEngaged = true
								nextNPC.IsEngaged = true
								break
							}
						}
						d.persistRoomContext(ctx, rc, nil)
					}
					npcCopy := *nextNPC
					handoffTurn := TurnSpec{
						SenderType: domain.SenderNPC,
						SenderID:   npcCopy.ID,
						SenderName: npcCopy.Name,
						NPC:        &npcCopy,
						Speaker:    speaker,
					}
					if speaker != nil && speaker.ID != "" && d.knowledgeRepo != nil {
						if facts, kErr := d.knowledgeRepo.ListNPCKnowledge(ctx, handoffTurn.SenderID, speaker.ID, asOfStarTs); kErr == nil {
							handoffTurn.KnownFacts = facts
						}
					}
					turns = append(turns, handoffTurn)
					npcHandoffs++
				}
			}
		}
	}

	d.scheduleRoundAvatarCheck(ctx, rc, userContent, canonicalContent, generated)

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
	engaged := make([]domain.NPC, 0, len(rc.NPCs))
	passive := make([]domain.NPC, 0, len(rc.NPCs))
	for _, npc := range rc.NPCs {
		if !npc.IsPresentInScene() {
			continue
		}
		if npc.CanRespondInRound() {
			engaged = append(engaged, npc)
		} else {
			passive = append(passive, npc)
		}
	}

	selectedNPCs := d.selectEngagedNPCsForRound(engaged, includeNarrator, priorityNPCIDs, userContent, canonicalContent, llmRespondingNames, history)

	if !includeNarrator && len(selectedNPCs) == 0 {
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
		turns = append(turns, TurnSpec{
			SenderType: domain.SenderNPC,
			SenderID:   npc.ID,
			SenderName: npc.Name,
			NPC:        &npc,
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
	if len(engaged) == 0 {
		return nil
	}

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
		if isNPCAddressedInMessage(npc, userContent) || (canonicalContent != "" && canonicalContent != userContent && isNPCAddressedInMessage(npc, canonicalContent)) {
			targeted = append(targeted, npc)
			seen[npc.ID] = true
		}
	}

	if len(targeted) > 1 && !isGroupAddress {
		filtered := filterOutNegatedNPCs(targeted, userContent, canonicalContent)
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
			if isNPCNameInList(npc.Name, llmRespondingNames) {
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
	var kept []domain.NPC
	for _, npc := range targeted {
		if isNPCNegatedInMessage(npc, userContent) || (canonicalContent != "" && isNPCNegatedInMessage(npc, canonicalContent)) {
			continue
		}
		kept = append(kept, npc)
	}
	return kept
}

func isNPCNegatedInMessage(npc domain.NPC, content string) bool {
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
		if hasNeg && isNPCAddressedInMessage(npc, posSplit) {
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
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, strings.ToLower(npc.Name)) {
		return true
	}
	if short := shortNPCAlias(npc.Name); short != "" && strings.Contains(lower, strings.ToLower(short)) {
		// Prevent "精靈" suffix matching when only "半精靈" is mentioned
		if short == "精靈" {
			if strings.Contains(strings.ReplaceAll(lower, "半精靈", ""), "精靈") {
				return true
			}
		} else {
			return true
		}
	}
	if idx := strings.Index(npc.Name, "・"); idx > 0 {
		prefix := strings.TrimSpace(npc.Name[:idx])
		if prefix != "" && strings.Contains(lower, strings.ToLower(prefix)) {
			return true
		}
	}
	if npc.RPGClass != "" && npc.RPGClass != "旅人" && strings.Contains(lower, strings.ToLower(npc.RPGClass)) {
		return true
	}
	if npc.ID == "npc-innkeeper" && (strings.Contains(lower, "老闆娘") || containsEnglishWord(lower, "innkeeper") || strings.Contains(lower, "女将")) {
		return true
	}
	if npc.ID == "npc-knight" && (strings.Contains(lower, "劍士") || containsEnglishWord(lower, "swordsman") || containsEnglishWord(lower, "knight")) &&
		!strings.Contains(lower, "女精靈") && !strings.Contains(strings.ReplaceAll(lower, "半精靈", ""), "精靈") {
		return true
	}
	if matchesNPCRaceInMessage(npc.Race, lower) {
		return true
	}
	return false
}

func matchesNPCRaceInMessage(race, lowerContent string) bool {
	switch strings.TrimSpace(race) {
	case "精靈":
		strippedZh := strings.ReplaceAll(lowerContent, "半精靈", "")
		for _, kw := range []string{"精靈", "女精靈", "男精靈"} {
			if strings.Contains(strippedZh, kw) {
				return true
			}
		}
		strippedEn := strings.ReplaceAll(strings.ReplaceAll(lowerContent, "half-elf", ""), "half elf", "")
		for _, kw := range []string{"elf", "elven", "elvish"} {
			if containsEnglishWord(strippedEn, kw) {
				return true
			}
		}
	case "半精靈":
		if strings.Contains(lowerContent, "半精靈") || strings.Contains(lowerContent, "half-elf") || strings.Contains(lowerContent, "half elf") {
			return true
		}
	case "矮人":
		if strings.Contains(lowerContent, "矮人") {
			return true
		}
		for _, kw := range []string{"dwarf", "dwarven", "dwarves"} {
			if containsEnglishWord(lowerContent, kw) {
				return true
			}
		}
	case "獸人":
		if strings.Contains(lowerContent, "獸人") || containsEnglishWord(lowerContent, "orc") || containsEnglishWord(lowerContent, "orcish") {
			return true
		}
	case "龍裔":
		if strings.Contains(lowerContent, "龍裔") || containsEnglishWord(lowerContent, "dragonborn") {
			return true
		}
	case "星詠混血":
		if strings.Contains(lowerContent, "星詠混血") || strings.Contains(lowerContent, "starborn") || strings.Contains(lowerContent, "star-touched") {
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
				if isNPCAddressedInMessage(npc, txt) {
					matched := npc
					return &matched
				}
			}
		}
	}
	return nil
}

const autoTickMessageInterval = 6

func (d *SceneDirector) incrementConversationTick(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	cal domain.CalendarConfig,
	skipAdvance bool,
) (*domain.PlayerCharacterContext, bool) {
	if rc == nil {
		return speaker, false
	}
	if skipAdvance {
		rc.MessageCountSinceTick = 0
		snapshot := rc.Clone()
		d.mu.Lock()
		d.rooms[rc.RoomID] = snapshot
		d.mu.Unlock()
		if d.roomStateCache != nil {
			_ = d.roomStateCache.PutRoomState(ctx, rc.RoomID, snapshot.Clone(), 6*time.Hour)
		}
		return speaker, false
	}

	rc.MessageCountSinceTick++
	if rc.MessageCountSinceTick < autoTickMessageInterval {
		snapshot := rc.Clone()
		d.mu.Lock()
		d.rooms[rc.RoomID] = snapshot
		d.mu.Unlock()
		if d.roomStateCache != nil {
			_ = d.roomStateCache.PutRoomState(ctx, rc.RoomID, snapshot.Clone(), 6*time.Hour)
		}
		return speaker, false
	}

	rc.MessageCountSinceTick -= autoTickMessageInterval
	base := domain.DefaultStarTime()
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
	d.rooms[rc.RoomID] = snapshot
	d.mu.Unlock()
	d.persistRoomContext(ctx, snapshot.Clone(), nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           rc.RoomID,
		CharacterID:      charID,
		Scene:            &sceneCopy,
		NPCs:             rc.ActiveNPCs(),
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
	if rc == nil {
		return false, false, "", nil, nil
	}

	hasPassive := false
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && !npc.CanRespondInRound() {
			hasPassive = true
			break
		}
	}

	heuristicNPCFallback := func() *SceneTransitionDelta {
		h := DetectSceneTransitionHeuristic(content, *rc)
		if len(h.SpawnedNPCs) == 0 && canonicalContent != "" && canonicalContent != content {
			h = DetectSceneTransitionHeuristic(canonicalContent, *rc)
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
					prev := DetectSceneTransitionHeuristic(probeText, *rc)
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
		// Keep scene location/weather unchanged on LLM timeout/error; only preserve NPC spawning/engagement.
		h.IsTransition = false
		h.Location = ""
		h.Weather = ""
		h.TimeOfDay = ""
		h.Atmosphere = ""
		h.Reason = ""
		return h
	}

	if !ShouldEvaluateSceneTransition(content, hasPassive) {
		if isWaitingForReplyMessage(content) {
			if fb := heuristicNPCFallback(); fb != nil && len(fb.SpawnedNPCs) > 0 {
				sceneChanged, newlySpawned, npcChanged = ApplySceneTransitionToRoom(rc, fb, content, rc.Scene.StarTimestamp, cal, advanceClock)
				return sceneChanged, npcChanged, "", newlySpawned, fb.EngagedNPCNames
			}
		}
		return false, false, "", nil, nil
	}

	// Room-level debounce cooldown protects free LLM quotas from rapid back-to-back transitions
	d.mu.RLock()
	lastAt := d.lastAutoTransition[rc.RoomID]
	cooldown := d.transitionCooldown
	timeout := d.transitionTimeout
	d.mu.RUnlock()

	inCooldown := cooldown > 0 && !lastAt.IsZero() && time.Since(lastAt) < cooldown
	if inCooldown {
		if fb := heuristicNPCFallback(); fb != nil && len(fb.SpawnedNPCs) > 0 {
			sceneChanged, newlySpawned, npcChanged = ApplySceneTransitionToRoom(rc, fb, content, rc.Scene.StarTimestamp, cal, advanceClock)
			return sceneChanged, npcChanged, "", newlySpawned, fb.EngagedNPCNames
		}
		if markEngagedNPCs(rc, content, nil) {
			return false, true, "", nil, nil
		}
		return false, false, "", nil, nil
	}

	var delta *SceneTransitionDelta
	if d.completer == nil {
		delta = DetectSceneTransitionHeuristic(content, *rc)
	} else {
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

		sysPrompt, userPrompt := BuildSceneTransitionPrompts(*rc, history, content)
		if timeout <= 0 {
			timeout = 2 * time.Second
		}
		tCtx, cancel := context.WithTimeout(ctx, timeout)
		rawJSON, err := d.completer.Complete(tCtx, sysPrompt, userPrompt)
		cancel()
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("director.scene_transition_llm_fallback", "room_id", rc.RoomID, "error", err.Error())
			}
			if fb := heuristicNPCFallback(); fb != nil {
				delta = fb
			} else {
				if markEngagedNPCs(rc, content, nil) {
					return false, true, "", nil, nil
				}
				return false, false, "", nil, nil
			}
		} else {
			parsed, err := ParseSceneTransitionDelta(rawJSON)
			if err != nil {
				if d.logger != nil {
					d.logger.Warn("director.scene_transition_parse_failed", "room_id", rc.RoomID, "error", err.Error())
				}
				if fb := heuristicNPCFallback(); fb != nil {
					delta = fb
				} else {
					if markEngagedNPCs(rc, content, nil) {
						return false, true, "", nil, nil
					}
					return false, false, "", nil, nil
				}
			} else {
				delta = parsed
				// Safety net: if LLM omitted spawned_npcs despite explicit player address to a new NPC, recover via heuristic.
				if len(delta.SpawnedNPCs) == 0 {
					if fb := heuristicNPCFallback(); fb != nil && len(fb.SpawnedNPCs) > 0 {
						delta.SpawnedNPCs = fb.SpawnedNPCs
						delta.EngagedNPCNames = append(delta.EngagedNPCNames, fb.EngagedNPCNames...)
					}
				}
			}
		}
	}

	sceneChanged, newlySpawned, npcChanged = ApplySceneTransitionToRoom(rc, delta, content, rc.Scene.StarTimestamp, cal, advanceClock)
	if sceneChanged {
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

func (d *SceneDirector) persistRoomContext(ctx context.Context, rc domain.RoomContext, newlySpawned []domain.NPC) {
	if d.knowledgeRepo != nil {
		_ = d.knowledgeRepo.SaveRoomScene(ctx, rc.RoomID, rc.Scene)
	}
	if d.roomNPCRepo != nil {
		for _, n := range newlySpawned {
			_ = d.roomNPCRepo.UpsertRoomNPC(ctx, rc.RoomID, n)
		}
		_ = d.roomNPCRepo.SaveRoomNPCStates(ctx, rc.RoomID, rc.NPCs)
	}
	if d.roomStateCache != nil {
		_ = d.roomStateCache.PutRoomState(ctx, rc.RoomID, rc, 6*time.Hour)
	}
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

func (d *SceneDirector) translateWithFallback(ctx context.Context, text, srcLocale, dstLocale string) string {
	t := d.getTranslator()
	if t == nil || strings.TrimSpace(text) == "" {
		return text
	}
	tCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	translated, err := t.Translate(tCtx, text, srcLocale, dstLocale)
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
			tCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			tr, err := t.Translate(tCtx, text, srcLocale, target)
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
		translated := d.translateToLocales(ctx, t, sourceForTrans, transSrcLocale, targets)
		for loc, tr := range translated {
			out[loc] = tr
			if d.transRepo != nil {
				_ = d.transRepo.SaveTranslation(ctx, messageID, loc, tr)
			}
		}
	}
	return out
}

func (d *SceneDirector) enrichLocationTranslations(ctx context.Context, scene *domain.SceneSnapshot, activeLocales []string) {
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
	translated := d.translateToLocales(ctx, t, scene.Location, "", toTranslate)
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

	d.bgWg.Add(1)
	go func() {
		defer d.bgWg.Done()
		defer d.releaseBackfillBatch(roomID, locale, pending)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		d.backfillTranslations(ctx, roomID, pending, locale)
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
	d.bgWg.Add(1)
	go func() {
		defer d.bgWg.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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
				missing = append(missing, resolved)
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
		if strings.TrimSpace(canonical) == "" {
			continue
		}
		srcForTrans := domain.DefaultLocale
		if locale == domain.DefaultLocale {
			// Legacy pre-i18n non-English message stored in content: auto-detect source language
			srcForTrans = "auto"
		}
		tCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		tr, err := t.Translate(tCtx, canonical, srcForTrans, locale)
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
		}
		updatedAny = true
		orig := ""
		if m.OriginalContent != nil {
			orig = *m.OriginalContent
		}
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
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	if gen == nil || up == nil || d.avatarRepo == nil {
		return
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
		roundBuf.WriteString(fmt.Sprintf("[%s:%s]: %s\n", m.SenderType, m.SenderID, m.Content))
		if m.OriginalContent != nil && *m.OriginalContent != "" && *m.OriginalContent != m.Content {
			roundBuf.WriteString(fmt.Sprintf("[%s_orig]: %s\n", m.SenderType, *m.OriginalContent))
		}
	}
	roundText := roundBuf.String()

	checkCtx := context.WithoutCancel(ctx)
	rcCopy := rc.Clone()

	d.bgWg.Add(1)
	go func() {
		defer d.bgWg.Done()
		tCtx, cancel := context.WithTimeout(checkCtx, 15*time.Second)
		defer cancel()

		// 1. Check all present NPCs for missing initial avatars (initial_spawn / lazy backfill)
		active := rcCopy.ActiveNPCs()
		initialQueued := make(map[string]bool)
		for _, npc := range active {
			existing, err := d.avatarRepo.ListNPCAvatars(tCtx, npc.ID, -1)
			if err == nil && len(existing) == 0 {
				effTs := npc.DiscoveredStarTimestamp
				if effTs == 0 {
					effTs = rcCopy.Scene.StarTimestamp
				}
				effST := domain.StarTimeFromTimestamp(effTs)
				if d.enqueueAvatarJob(avatarJob{
					RoomID:                 rcCopy.RoomID,
					NPC:                    npc,
					TriggerReason:          domain.AvatarTriggerInitialSpawn,
					AppearanceDelta:        strings.TrimSpace(npc.AppearanceSummary),
					EffectiveStarTime:      effST,
					EffectiveStarTimestamp: effTs,
					SourceMessageID:        lastMsgID,
				}) {
					initialQueued[npc.ID] = true
				}
			}
		}

		// 2. Check at most 1 persistent external appearance/equipment change per round
		if !ShouldEvaluateAvatarChange(roundText) {
			return
		}

		var delta *AvatarChangeDelta
		if d.completer == nil {
			delta = DetectAvatarChangeHeuristic(rcCopy, roundText)
		} else {
			sysPrompt, userPrompt := BuildAvatarChangePrompts(rcCopy, roundText)
			llmCtx, llmCancel := context.WithTimeout(tCtx, 8*time.Second)
			rawJSON, err := d.completer.Complete(llmCtx, sysPrompt, userPrompt)
			llmCancel()
			if err == nil {
				if parsed, pErr := ParseAvatarChangeDelta(rawJSON); pErr == nil {
					delta = parsed
				}
			}
			if delta == nil {
				delta = DetectAvatarChangeHeuristic(rcCopy, roundText)
			}
		}

		if delta == nil || !delta.HasChange || delta.NPCName == "" || delta.AppearanceDelta == "" {
			return
		}

		var matched *domain.NPC
		for i := range active {
			if isNPCNameInList(active[i].Name, []string{delta.NPCName}) {
				matched = &active[i]
				break
			}
		}
		if matched == nil || initialQueued[matched.ID] {
			return
		}

		effTs := rcCopy.Scene.StarTimestamp
		effST := domain.DefaultStarTime()
		if rcCopy.Scene.StarTime != nil {
			effST = rcCopy.Scene.StarTime.Normalize()
			if effTs == 0 {
				effTs = effST.ToTimestamp()
			}
		} else if effTs > 0 {
			effST = domain.StarTimeFromTimestamp(effTs)
		}

		d.enqueueAvatarJob(avatarJob{
			RoomID:                 rcCopy.RoomID,
			NPC:                    *matched,
			TriggerReason:          delta.TriggerReason,
			AppearanceDelta:        delta.AppearanceDelta,
			EffectiveStarTime:      effST,
			EffectiveStarTimestamp: effTs,
			SourceMessageID:        lastMsgID,
		})
	}()
}

func (d *SceneDirector) enqueueAvatarJob(job avatarJob) bool {
	if job.NPC.ID == "" {
		return false
	}
	flightKey := fmt.Sprintf("%s|%s|%d", job.NPC.ID, job.TriggerReason, job.EffectiveStarTimestamp)

	d.mu.Lock()
	if d.inFlightAvatar == nil {
		d.inFlightAvatar = make(map[string]bool)
	}
	if d.inFlightAvatar[flightKey] {
		d.mu.Unlock()
		return false
	}
	if job.TriggerReason != domain.AvatarTriggerInitialSpawn && d.avatarCooldown > 0 {
		if lastAt, ok := d.npcAvatarCooldown[job.NPC.ID]; ok && time.Since(lastAt) < d.avatarCooldown {
			d.mu.Unlock()
			return false
		}
	}
	if !d.hasDailyAvatarQuotaLocked() {
		d.mu.Unlock()
		if d.logger != nil {
			d.logger.Warn("avatar.daily_limit_reached", "npc_id", job.NPC.ID, "limit", d.avatarDailyLimit)
		}
		return false
	}
	d.inFlightAvatar[flightKey] = true
	d.mu.Unlock()

	d.bgWg.Add(1)
	select {
	case d.avatarQueue <- job:
		return true
	default:
		d.mu.Lock()
		delete(d.inFlightAvatar, flightKey)
		d.mu.Unlock()
		d.bgWg.Done()
		if d.logger != nil {
			d.logger.Warn("avatar.queue_full_dropped", "npc_id", job.NPC.ID)
		}
		return false
	}
}

// runAvatarWorker processes queued avatar jobs strictly sequentially (concurrency = 1)
// to protect Cloudflare Workers AI quotas while keeping chat streaming non-blocking.
func (d *SceneDirector) runAvatarWorker() {
	for job := range d.avatarQueue {
		d.processAvatarJob(job)
	}
}

func (d *SceneDirector) processAvatarJob(job avatarJob) {
	defer d.bgWg.Done()

	flightKey := fmt.Sprintf("%s|%s|%d", job.NPC.ID, job.TriggerReason, job.EffectiveStarTimestamp)
	defer func() {
		d.mu.Lock()
		delete(d.inFlightAvatar, flightKey)
		d.mu.Unlock()
	}()

	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	if gen == nil || up == nil || d.avatarRepo == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// Avoid duplicate initial_spawn or identical timestamp+delta entry
	existing, err := d.avatarRepo.ListNPCAvatars(ctx, job.NPC.ID, -1)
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

	if !d.tryConsumeDailyAvatarQuota() {
		if d.logger != nil {
			d.logger.Warn("avatar.daily_limit_reached", "npc_id", job.NPC.ID, "limit", d.avatarDailyLimit)
		}
		return
	}

	seedPrompt := strings.TrimSpace(job.NPC.AppearanceSeedPrompt)
	if seedPrompt == "" {
		seedPrompt = BuildDefaultAppearanceSeedPrompt(job.NPC)
	}
	visualSeed := job.NPC.VisualSeed
	if visualSeed <= 0 {
		visualSeed = DeriveVisualSeed(job.NPC.ID)
	}
	_ = d.avatarRepo.UpdateNPCVisualSeed(ctx, job.NPC.ID, seedPrompt, visualSeed)

	deltaForPrompt := job.AppearanceDelta
	if job.TriggerReason == domain.AvatarTriggerInitialSpawn {
		// Seed prompt already encodes initial appearance; avoid duplicating Chinese summary
		deltaForPrompt = ""
	}
	visualPrompt := BuildAvatarVisualPrompt(seedPrompt, deltaForPrompt)

	res, err := gen.GenerateAvatar(ctx, AvatarGenerateRequest{
		NPCID:  job.NPC.ID,
		Prompt: visualPrompt,
		Seed:   visualSeed,
		Steps:  4,
	})
	if err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("avatar.generate_failed", "npc_id", job.NPC.ID, "reason", job.TriggerReason, "error", err.Error())
		}
		return
	}

	avatarID := domain.NewULID()
	ext := ImageExtensionForContentType(res.ContentType)
	objectKey := fmt.Sprintf("npcs/%s/%d_%s.%s", job.NPC.ID, job.EffectiveStarTimestamp, avatarID, ext)
	publicURL, err := up.PutObject(ctx, objectKey, res.ContentType, res.ImageBytes)
	if err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("avatar.r2_upload_failed", "npc_id", job.NPC.ID, "object_key", objectKey, "error", err.Error())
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

	record := domain.NPCAvatar{
		ID:                     avatarID,
		NPCID:                  job.NPC.ID,
		EffectiveStarTime:      &effST,
		EffectiveStarTimestamp: job.EffectiveStarTimestamp,
		ImageURL:               publicURL,
		VisualPrompt:           visualPrompt,
		AppearanceDelta:        job.AppearanceDelta,
		TriggerReason:          job.TriggerReason,
		SourceMessageID:        job.SourceMessageID,
		CreatedAt:              now,
	}
	if err := d.avatarRepo.AppendNPCAvatar(ctx, record); err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("avatar.persist_failed", "npc_id", job.NPC.ID, "error", err.Error())
		}
		return
	}

	d.mu.Lock()
	d.npcAvatarCooldown[job.NPC.ID] = time.Now()
	if rc, ok := d.rooms[job.RoomID]; ok {
		for i := range rc.NPCs {
			if rc.NPCs[i].ID == job.NPC.ID {
				rc.NPCs[i].AvatarURL = publicURL
				rc.NPCs[i].AppearanceSeedPrompt = seedPrompt
				rc.NPCs[i].VisualSeed = visualSeed
				rc.NPCs[i].Avatars = append(rc.NPCs[i].Avatars, record)
			}
		}
		d.rooms[job.RoomID] = rc
		if d.roomStateCache != nil {
			_ = d.roomStateCache.PutRoomState(ctx, job.RoomID, rc.Clone(), 6*time.Hour)
		}
	}
	d.mu.Unlock()

	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, job.RoomID)
	}

	publicRecord := record
	publicRecord.VisualPrompt = ""
	_ = d.broker.Publish(ctx, job.RoomID, domain.WSEvent{
		Type:                   "npc.avatar.updated",
		RoomID:                 job.RoomID,
		NPCID:                  job.NPC.ID,
		SenderID:               job.NPC.ID,
		SenderName:             job.NPC.Name,
		Avatar:                 &publicRecord,
		AvatarURL:              publicURL,
		EffectiveStarTimestamp: record.EffectiveStarTimestamp,
		CreatedAt:              now,
	})
}

func (d *SceneDirector) hasDailyAvatarQuotaLocked() bool {
	if d.avatarDailyLimit <= 0 {
		return true
	}
	today := time.Now().UTC().Format("2006-01-02")
	if d.avatarDailyDate != today {
		d.avatarDailyDate = today
		d.avatarDailyCount = 0
	}
	return d.avatarDailyCount < d.avatarDailyLimit
}

func (d *SceneDirector) tryConsumeDailyAvatarQuota() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.hasDailyAvatarQuotaLocked() {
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
