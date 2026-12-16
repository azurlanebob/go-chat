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

// SceneDirector orchestrates narrator scene descriptions and sequential multi-NPC replies.
type SceneDirector struct {
	repo             repository.MessageRepository
	knowledgeRepo    repository.CharacterKnowledgeRepository
	cache            repository.HotCache
	broker           repository.PubSubBroker
	streamer         LLMStreamer
	maxTurnsPerRound int
	logger           *slog.Logger

	mu    sync.RWMutex
	rooms map[string]domain.RoomContext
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
	return &SceneDirector{
		repo:             repo,
		knowledgeRepo:    knowledgeRepo,
		cache:            cache,
		broker:           broker,
		streamer:         streamer,
		maxTurnsPerRound: maxTurns,
		logger:           logger,
		rooms:            make(map[string]domain.RoomContext),
	}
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
			},
			{
				ID:            "npc-knight",
				Name:          "流浪劍士・雷恩",
				PersonaPrompt: "冷靜敏銳的流浪劍士，話不多但觀察力極強，對天氣與異象格外警覺。",
				SpeakingStyle: "簡短沉穩、略帶防備",
			},
		},
	}

	d.mu.Lock()
	d.rooms[roomID] = defaultRoom
	d.mu.Unlock()
	return defaultRoom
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

// HandleUserMessageWithCharacter persists the player's message and runs a multi-NPC round
// injecting only the character's public visibility profile and per-NPC isolated knowledge.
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
		senderName = "旅人"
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

	return d.runRoundWithSpeaker(ctx, rc, false, "玩家發言", speaker)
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
			// Prefer latest client visibility snapshot if provided for immediate unsynced edits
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
