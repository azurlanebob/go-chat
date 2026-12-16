package director

import (
	"context"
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

// SceneDirector orchestrates narrator scene descriptions, sequential multi-NPC replies,
// and asynchronous story-driven identity card & NPC knowledge extraction.
type SceneDirector struct {
	repo             repository.MessageRepository
	knowledgeRepo    repository.CharacterKnowledgeRepository
	cache            repository.HotCache
	broker           repository.PubSubBroker
	streamer         LLMStreamer
	completer        LLMCompleter
	maxTurnsPerRound int
	logger           *slog.Logger

	mu    sync.RWMutex
	rooms map[string]domain.RoomContext
	bgWg  sync.WaitGroup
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
	var completer LLMCompleter
	if c, ok := streamer.(LLMCompleter); ok {
		completer = c
	}
	return &SceneDirector{
		repo:             repo,
		knowledgeRepo:    knowledgeRepo,
		cache:            cache,
		broker:           broker,
		streamer:         streamer,
		completer:        completer,
		maxTurnsPerRound: maxTurns,
		logger:           logger,
		rooms:            make(map[string]domain.RoomContext),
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

// GetOrDefaultRoom returns the active scene and NPC roster for a room.
func (d *SceneDirector) GetOrDefaultRoom(roomID string) domain.RoomContext {
	d.mu.RLock()
	rc, ok := d.rooms[roomID]
	d.mu.RUnlock()
	if ok {
		return rc
	}

	defaultRoom := domain.RoomContext{
		RoomID: roomID,
		Scene: domain.SceneSnapshot{
			Location:   "港邊酒館",
			Weather:    "晴朗微風",
			TimeOfDay:  "黃昏",
			Atmosphere: "溫暖熱鬧",
		},
		NPCs: []domain.NPC{
			{
				ID:            "npc-innkeeper",
				Name:          "老闆娘・艾琳",
				PersonaPrompt: "熱情爽朗的港邊酒館老闆娘，總會關心旅人冷暖並提供熱湯。",
				SpeakingStyle: "親切自然、偶爾帶點打趣",
				LifeGoal:      "把星錨酒館經營成港邊最溫暖的旅人避風港，收集各地冒險故事與食譜",
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: 40,
					Directness:     65,
					Warmth:         90,
					Curiosity:      75,
					Traits:         []string{"世故圓融", "熱情好客", "愛聽故事"},
				},
			},
			{
				ID:            "npc-knight",
				Name:          "流浪劍士・雷恩",
				PersonaPrompt: "冷靜敏銳的流浪劍士，話不多但觀察力極強，對天氣與異象格外警覺。",
				SpeakingStyle: "簡短沉穩、略帶防備",
				LifeGoal:      "追尋失落的符文劍術傳承並守護無辜旅人免受暗影侵擾",
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: 85,
					Directness:     75,
					Warmth:         35,
					Curiosity:      55,
					Traits:         []string{"高度戒備", "觀察入微", "重諾守信"},
				},
			},
		},
	}

	d.mu.Lock()
	d.rooms[roomID] = defaultRoom
	d.mu.Unlock()
	return defaultRoom
}

// SetRoomContext updates a room's NPCs and scene (useful for rooms with custom NPC personalities).
func (d *SceneDirector) SetRoomContext(rc domain.RoomContext) {
	d.mu.Lock()
	d.rooms[rc.RoomID] = rc
	d.mu.Unlock()
}

// UpdateScene mutates room scene state (location/weather/time/atmosphere), broadcasts scene.updated,
// and triggers a narrator description + NPC reactions.
func (d *SceneDirector) UpdateScene(ctx context.Context, roomID string, next domain.SceneSnapshot) ([]domain.Message, error) {
	ctx, span := directorTracer.Start(ctx, "ws.scene_update", trace.WithSpanKind(trace.SpanKindServer))
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("scene.weather", next.Weather),
		attribute.String("scene.location", next.Location),
	)

	rc := d.GetOrDefaultRoom(roomID)
	if next.Location != "" {
		rc.Scene.Location = next.Location
	}
	if next.Weather != "" {
		rc.Scene.Weather = next.Weather
	}
	if next.TimeOfDay != "" {
		rc.Scene.TimeOfDay = next.TimeOfDay
	}
	if next.Atmosphere != "" {
		rc.Scene.Atmosphere = next.Atmosphere
	}

	d.mu.Lock()
	d.rooms[roomID] = rc
	d.mu.Unlock()

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:      "scene.updated",
		RoomID:    roomID,
		Scene:     &sceneCopy,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	})

	return d.RunRound(ctx, rc, true, "場景環境變化")
}

// HandleUserMessage persists the player's message, broadcasts it, and runs a multi-NPC response round.
func (d *SceneDirector) HandleUserMessage(ctx context.Context, roomID, senderID, senderName, content string) ([]domain.Message, error) {
	return d.HandleUserMessageWithCharacter(ctx, roomID, senderID, senderName, "", nil, content)
}

// HandleUserMessageWithCharacter persists the player's message, schedules non-blocking background
// identity extraction, and runs a multi-NPC round injecting only public visibility & per-NPC knowledge.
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
		attribute.String("chat.sender_name", senderName),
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

	sceneCopy := rc.Scene
	userMsg := domain.Message{
		ID:            domain.NewULID(),
		RoomID:        roomID,
		SenderType:    domain.SenderUser,
		SenderID:      senderID,
		SenderName:    domain.StrPtr(senderName),
		Content:       content,
		SceneSnapshot: &sceneCopy,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}

	if err := d.repo.SaveMessage(ctx, userMsg); err != nil {
		return nil, err
	}
	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, roomID)
	}
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:       "message.created",
		RoomID:     roomID,
		MessageID:  userMsg.ID,
		SenderType: userMsg.SenderType,
		SenderID:   userMsg.SenderID,
		SenderName: senderName,
		Content:    userMsg.Content,
		Scene:      &sceneCopy,
		CreatedAt:  userMsg.CreatedAt,
	})

	// Launch non-blocking background semantic extraction (never blocks active NPC turns)
	if d.completer != nil && d.knowledgeRepo != nil && speaker != nil && speaker.ID != "" && !ShouldSkipExtraction(content) {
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

	return d.runRoundWithSpeaker(ctx, rc, false, "玩家發言", speaker)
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

	inRoomKnowledge := make(map[string][]domain.NPCKnowledgeFact, len(rc.NPCs))
	for _, npc := range rc.NPCs {
		facts, err := d.knowledgeRepo.ListNPCKnowledge(ctx, npc.ID, speaker.ID)
		if err == nil {
			inRoomKnowledge[npc.ID] = facts
		}
	}

	recentDesc, err := d.repo.FetchCursorPage(ctx, rc.RoomID, "", 8)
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
	return &domain.PlayerCharacterContext{
		ID:                characterID,
		Name:              senderName,
		VisibilityProfile: vis,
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
	turns := d.planTurns(rc, includeNarrator)
	for i := range turns {
		if turns[i].SenderType == domain.SenderNPC && speaker != nil {
			turns[i].Speaker = speaker
			if speaker.ID != "" && d.knowledgeRepo != nil {
				facts, err := d.knowledgeRepo.ListNPCKnowledge(ctx, turns[i].SenderID, speaker.ID)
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

	// Load short-term context (newest 20 messages, reversed into chronological order)
	recentDesc, err := d.repo.FetchCursorPage(ctx, rc.RoomID, "", 20)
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
		completed := domain.Message{
			ID:            msgID,
			RoomID:        rc.RoomID,
			SenderType:    turn.SenderType,
			SenderID:      turn.SenderID,
			SenderName:    domain.StrPtr(turn.SenderName),
			Content:       fullContent,
			SceneSnapshot: &sceneCopy,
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

		// Feed completed message into history so the next NPC reacts naturally to what was just said
		history = append(history, completed)
		generated = append(generated, completed)
	}

	return generated, nil
}

func (d *SceneDirector) planTurns(rc domain.RoomContext, includeNarrator bool) []TurnSpec {
	turns := make([]TurnSpec, 0, d.maxTurnsPerRound)
	if includeNarrator {
		turns = append(turns, TurnSpec{
			SenderType: domain.SenderNarrator,
			SenderID:   "narrator",
			SenderName: "場景旁白",
		})
	}
	for i := range rc.NPCs {
		if len(turns) >= d.maxTurnsPerRound {
			break
		}
		npc := rc.NPCs[i]
		turns = append(turns, TurnSpec{
			SenderType: domain.SenderNPC,
			SenderID:   npc.ID,
			SenderName: npc.Name,
			NPC:        &npc,
		})
	}
	return turns
}

func reverseMessages(in []domain.Message) []domain.Message {
	out := make([]domain.Message, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}
