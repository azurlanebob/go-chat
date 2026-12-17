package director

import (
	"context"
	"fmt"
	"log/slog"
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

// SceneDirector orchestrates narrator scene descriptions, Star Calendar timeline progression,
// narrative-driven scene transitions, causality isolation, sequential multi-NPC replies, and async story-driven extraction.
type SceneDirector struct {
	repo               repository.MessageRepository
	knowledgeRepo      repository.CharacterKnowledgeRepository
	roomNPCRepo        repository.RoomNPCRepository
	cache              repository.HotCache
	roomStateCache     repository.RoomStateCache
	broker             repository.PubSubBroker
	streamer           LLMStreamer
	completer          LLMCompleter
	maxTurnsPerRound   int
	transitionCooldown time.Duration
	transitionTimeout  time.Duration
	logger             *slog.Logger

	mu                 sync.RWMutex
	rooms              map[string]domain.RoomContext
	pending            map[string]pendingTimeTurn
	lastAutoTransition map[string]time.Time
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
	var knowledgeRepo repository.CharacterKnowledgeRepository
	if kr, ok := repo.(repository.CharacterKnowledgeRepository); ok {
		knowledgeRepo = kr
	}
	var roomNPCRepo repository.RoomNPCRepository
	if nr, ok := repo.(repository.RoomNPCRepository); ok {
		roomNPCRepo = nr
	}
	var roomStateCache repository.RoomStateCache
	if rc, ok := cache.(repository.RoomStateCache); ok {
		roomStateCache = rc
	}
	var completer LLMCompleter
	if c, ok := streamer.(LLMCompleter); ok {
		completer = c
	}
	return &SceneDirector{
		repo:               repo,
		knowledgeRepo:      knowledgeRepo,
		roomNPCRepo:        roomNPCRepo,
		cache:              cache,
		roomStateCache:     roomStateCache,
		broker:             broker,
		streamer:           streamer,
		completer:          completer,
		maxTurnsPerRound:   maxTurns,
		transitionCooldown: 30 * time.Second,
		transitionTimeout:  2 * time.Second,
		logger:             logger,
		rooms:              make(map[string]domain.RoomContext),
		pending:            make(map[string]pendingTimeTurn),
		lastAutoTransition: make(map[string]time.Time),
	}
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
		return rc
	}

	if d.roomStateCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		cached, hit, err := d.roomStateCache.GetRoomState(ctx, roomID)
		cancel()
		if err == nil && hit && cached != nil {
			d.mu.Lock()
			d.rooms[roomID] = *cached
			d.mu.Unlock()
			return *cached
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
			ID:                "npc-innkeeper",
			Name:              "老闆娘・艾琳",
			Race:              "人類",
			RPGClass:          "酒館掌櫃",
			AvatarURL:         "/assets/npc-innkeeper.jpg",
			PersonaPrompt:     "熱情爽朗的港邊酒館老闆娘，總會關心旅人冷暖並提供熱湯。",
			SpeakingStyle:     "親切自然、偶爾帶點打趣",
			LifeGoal:          "把星錨酒館經營成港邊最溫暖的旅人避風港，收集各地冒險故事與食譜",
			Mobility:          domain.NPCMobilityAnchored,
			HomeLocation:      "港邊酒館",
			AppearanceSummary: "繫著亞麻圍裙、神色溫暖幹練的酒館女主人",
			Location:          "港邊酒館",
			IsActive:          LocationsMatch("港邊酒館", snap.Location),
			IsEngaged:         LocationsMatch("港邊酒館", snap.Location),
			Mood:              "熱情",
			PersonalityProfile: &domain.NPCPersonalityProfile{
				SuspicionLevel: 40,
				Directness:     65,
				Warmth:         90,
				Curiosity:      75,
				Traits:         []string{"世故圓融", "熱情好客", "愛聽故事"},
			},
		},
		{
			ID:                "npc-knight",
			Name:              "流浪劍士・雷恩",
			Race:              "半精靈",
			RPGClass:          "符文劍士",
			AvatarURL:         "/assets/npc-knight.jpg",
			PersonaPrompt:     "冷靜敏銳的流浪劍士，話不多但觀察力極強，對天氣與異象格外警覺。",
			SpeakingStyle:     "簡短沉穩、略帶防備",
			LifeGoal:          "追尋失落的符文劍術傳承並守護無辜旅人免受暗影侵擾",
			Mobility:          domain.NPCMobilityCompanion,
			HomeLocation:      "港邊酒館",
			AppearanceSummary: "身披深藍旅袍、腰佩微光符文長劍的半精靈劍士",
			Location:          snap.Location,
			IsActive:          true,
			IsEngaged:         true,
			Mood:              "警覺",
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

	defaultRoom := domain.RoomContext{
		RoomID:          roomID,
		Scene:           snap,
		NPCs:            npcs,
		LocationHistory: []string{snap.Location},
	}

	d.mu.Lock()
	d.rooms[roomID] = defaultRoom
	d.mu.Unlock()
	if d.roomStateCache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		_ = d.roomStateCache.PutRoomState(ctx, roomID, defaultRoom, 6*time.Hour)
		cancel()
	}
	return defaultRoom
}

// SetRoomContext updates a room's NPCs and scene (useful for rooms with custom NPC personalities).
func (d *SceneDirector) SetRoomContext(rc domain.RoomContext) {
	d.mu.Lock()
	d.rooms[rc.RoomID] = rc
	d.mu.Unlock()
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
		NPCs:            rc.ActiveNPCs(),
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
	d.rooms[roomID] = rc
	d.mu.Unlock()

	var speaker *domain.PlayerCharacterContext
	if characterID != "" && d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, currentST); err == nil && updated != nil {
			speaker = updated
		}
	}
	d.persistRoomContext(ctx, rc, nil)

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
	return d.HandleUserMessageWithCharacter(ctx, roomID, senderID, senderName, "", nil, content)
}

// HandleUserMessageWithCharacter handles Star Calendar time intent, cognitive isolation,
// async background semantic extraction, causality filtering, and multi-NPC responses.
func (d *SceneDirector) HandleUserMessageWithCharacter(
	ctx context.Context,
	roomID, senderID, senderName, characterID string,
	visibility *domain.VisibilityProfile,
	content string,
) ([]domain.Message, error) {
	ctx, span := directorTracer.Start(ctx, "ws.user_message", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("chat.character_id", characterID),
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

	intent := ParseTimeIntent(content)

	// Fuzzy time description: save user message, emit confirmation card, and pause narrator/NPC responses!
	if intent.Kind == TimeIntentFuzzy {
		sceneCopy := rc.Scene
		userMsg := domain.Message{
			ID:            domain.NewULID(),
			RoomID:        roomID,
			SenderType:    domain.SenderUser,
			SenderID:      senderID,
			SenderName:    domain.StrPtr(senderName),
			CharacterID:   characterID,
			Content:       content,
			SceneSnapshot: &sceneCopy,
			StarTimestamp: sceneCopy.StarTimestamp,
			CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		}
		if err := d.repo.SaveMessage(ctx, userMsg); err != nil {
			return nil, err
		}
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:        "message.created",
			RoomID:      roomID,
			MessageID:   userMsg.ID,
			SenderType:  userMsg.SenderType,
			SenderID:    userMsg.SenderID,
			SenderName:  senderName,
			CharacterID: characterID,
			Content:     userMsg.Content,
			Scene:       &sceneCopy,
			CreatedAt:   userMsg.CreatedAt,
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
	sceneChanged, npcChanged, transReason, newlySpawned := d.evaluateNarrativeSceneTransition(ctx, &rc, content, cal, !timeUpdated)
	if sceneChanged {
		includeNarrator = true
		if transReason != "" {
			triggerReason = transReason
		}
		if characterID != "" && d.knowledgeRepo != nil && rc.Scene.StarTime != nil && !timeUpdated {
			if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, *rc.Scene.StarTime); err == nil && updated != nil {
				speaker = updated
			}
		}
	}

	if timeUpdated || sceneChanged || npcChanged {
		d.mu.Lock()
		d.rooms[roomID] = rc
		d.mu.Unlock()
		d.persistRoomContext(ctx, rc, newlySpawned)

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
	}

	sceneCopy := rc.Scene
	userMsg := domain.Message{
		ID:            domain.NewULID(),
		RoomID:        roomID,
		SenderType:    domain.SenderUser,
		SenderID:      senderID,
		SenderName:    domain.StrPtr(senderName),
		CharacterID:   characterID,
		Content:       content,
		SceneSnapshot: &sceneCopy,
		StarTimestamp: sceneCopy.StarTimestamp,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}

	if err := d.repo.SaveMessage(ctx, userMsg); err != nil {
		return nil, err
	}
	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, roomID)
	}
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:        "message.created",
		RoomID:      roomID,
		MessageID:   userMsg.ID,
		SenderType:  userMsg.SenderType,
		SenderID:    userMsg.SenderID,
		SenderName:  senderName,
		CharacterID: characterID,
		Content:     userMsg.Content,
		Scene:       &sceneCopy,
		CreatedAt:   userMsg.CreatedAt,
	})

	d.scheduleBackgroundExtraction(ctx, rc, userMsg, speaker)

	return d.runRoundWithSpeaker(ctx, rc, includeNarrator, triggerReason, speaker)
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
	sceneChanged, _, transReason, newlySpawned := d.evaluateNarrativeSceneTransition(ctx, &rc, pending.OriginalText, cal, false)
	if sceneChanged {
		includeNarrator = true
		if transReason != "" {
			reason = transReason
		}
	}

	d.mu.Lock()
	d.rooms[roomID] = rc
	d.mu.Unlock()

	speaker := pending.Speaker
	if speaker != nil && speaker.ID != "" && d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, speaker.ID, chosen); err == nil && updated != nil {
			speaker = updated
		}
	}
	d.persistRoomContext(ctx, rc, newlySpawned)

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

	return d.runRoundWithSpeaker(ctx, rc, includeNarrator, reason, speaker)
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
	var asOfStarTs int64
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		asOfStarTs = speaker.CurrentStarTimestamp
	} else if rc.Scene.StarTimestamp > 0 {
		asOfStarTs = rc.Scene.StarTimestamp
	}

	turns := d.planTurns(rc, includeNarrator)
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

	generated := make([]domain.Message, 0, len(turns))
	for _, turn := range turns {
		msgID := domain.NewULID()
		sceneCopy := rc.Scene

		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:       "message.stream.start",
			RoomID:     rc.RoomID,
			MessageID:  msgID,
			SenderType: turn.SenderType,
			SenderID:   turn.SenderID,
			SenderName: turn.SenderName,
			Scene:      &sceneCopy,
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
			if firstChunk {
				firstChunk = false
				evt.LLM = d.LLMStatus()
			}
			return d.broker.Publish(turnCtx, rc.RoomID, evt)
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

		now := time.Now().UTC().Format(time.RFC3339)
		charID := ""
		if speaker != nil {
			charID = speaker.ID
		}
		completed := domain.Message{
			ID:            msgID,
			RoomID:        rc.RoomID,
			SenderType:    turn.SenderType,
			SenderID:      turn.SenderID,
			SenderName:    domain.StrPtr(turn.SenderName),
			CharacterID:   charID,
			Content:       fullContent,
			SceneSnapshot: &sceneCopy,
			StarTimestamp: sceneCopy.StarTimestamp,
			CreatedAt:     now,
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
			Type:        "message.stream.end",
			RoomID:      rc.RoomID,
			MessageID:   completed.ID,
			SenderType:  completed.SenderType,
			SenderID:    completed.SenderID,
			SenderName:  turn.SenderName,
			Content:     completed.Content,
			Scene:       &sceneCopy,
			LLM:         d.LLMStatus(),
			LLMProvider: turnMeta.Provider,
			LLMModel:    turnMeta.Model,
			LLMFallback: turnMeta.FallbackUsed,
			CreatedAt:   completed.CreatedAt,
		})

		history = append(history, completed)
		generated = append(generated, completed)
	}

	return generated, nil
}

func (d *SceneDirector) planTurns(rc domain.RoomContext, includeNarrator bool) []TurnSpec {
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

	if !includeNarrator && len(engaged) == 0 {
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
	for i := range engaged {
		if len(turns) >= d.maxTurnsPerRound {
			break
		}
		npc := engaged[i]
		turns = append(turns, TurnSpec{
			SenderType: domain.SenderNPC,
			SenderID:   npc.ID,
			SenderName: npc.Name,
			NPC:        &npc,
		})
	}
	return turns
}

func (d *SceneDirector) evaluateNarrativeSceneTransition(
	ctx context.Context,
	rc *domain.RoomContext,
	content string,
	cal domain.CalendarConfig,
	advanceClock bool,
) (sceneChanged bool, npcChanged bool, reason string, newlySpawned []domain.NPC) {
	if rc == nil {
		return false, false, "", nil
	}

	hasPassive := false
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() && !npc.CanRespondInRound() {
			hasPassive = true
			break
		}
	}

	if !ShouldEvaluateSceneTransition(content, hasPassive) {
		return false, false, "", nil
	}

	// Room-level debounce cooldown protects free LLM quotas from rapid back-to-back transitions
	d.mu.RLock()
	lastAt := d.lastAutoTransition[rc.RoomID]
	cooldown := d.transitionCooldown
	timeout := d.transitionTimeout
	d.mu.RUnlock()

	inCooldown := cooldown > 0 && !lastAt.IsZero() && time.Since(lastAt) < cooldown
	if inCooldown {
		if markEngagedNPCs(rc, content, nil) {
			return false, true, "", nil
		}
		return false, false, "", nil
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
			// Timeout/LLM failure silently degrades without blocking normal chat; still allow direct NPC engagement
			if markEngagedNPCs(rc, content, nil) {
				return false, true, "", nil
			}
			return false, false, "", nil
		}
		parsed, err := ParseSceneTransitionDelta(rawJSON)
		if err != nil {
			if d.logger != nil {
				d.logger.Warn("director.scene_transition_parse_failed", "room_id", rc.RoomID, "error", err.Error())
			}
			if markEngagedNPCs(rc, content, nil) {
				return false, true, "", nil
			}
			return false, false, "", nil
		}
		delta = parsed
	}

	sceneChanged, newlySpawned, npcChanged = ApplySceneTransitionToRoom(rc, delta, content, rc.Scene.StarTimestamp, cal, advanceClock)
	if sceneChanged {
		d.mu.Lock()
		d.lastAutoTransition[rc.RoomID] = time.Now()
		d.mu.Unlock()
		reason = fallbackStr(delta.Reason, "場景環境隨劇情變化")
	}
	return sceneChanged, npcChanged, reason, newlySpawned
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
