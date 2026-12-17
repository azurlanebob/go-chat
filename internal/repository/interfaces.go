package repository

import (
	"context"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// MessageRepository persists and queries chat messages using cursor pagination (never OFFSET).
type MessageRepository interface {
	FetchCursorPage(ctx context.Context, roomID string, beforeID string, limit int) ([]domain.Message, error)
	SaveMessage(ctx context.Context, msg domain.Message) error
}

// CharacterKnowledgeRepository retrieves and persists a character's public appearance, identity card,
// timeline state, per-NPC isolated knowledge, and causality-filtered room traces.
type CharacterKnowledgeRepository interface {
	GetCharacterVisibility(ctx context.Context, characterID string) (*domain.PlayerCharacterContext, error)
	UpdateCharacterCard(ctx context.Context, characterID, name string, vis domain.VisibilityProfile, card domain.IdentityCard) error
	ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error)
	SaveNPCKnowledge(ctx context.Context, fact domain.NPCKnowledgeFact) error
	AdvanceCharacterStarTime(ctx context.Context, characterID string, nextTime domain.StarTime) (*domain.PlayerCharacterContext, error)
	AppendCharacterStoryFact(ctx context.Context, characterID, field, value string, starTime domain.StarTime, suspected bool) error
	GetRoomScene(ctx context.Context, roomID string) (*domain.SceneSnapshot, error)
	SaveRoomScene(ctx context.Context, roomID string, scene domain.SceneSnapshot) error
	FetchMessagesByCausality(ctx context.Context, roomID string, maxStarTimestamp int64, limit int) ([]domain.Message, error)
}

// RoomNPCRepository persists and queries NPC rosters and room presence states (anchored vs companion).
type RoomNPCRepository interface {
	ListRoomNPCs(ctx context.Context, roomID string) ([]domain.NPC, error)
	UpsertRoomNPC(ctx context.Context, roomID string, npc domain.NPC) error
	SaveRoomNPCStates(ctx context.Context, roomID string, npcs []domain.NPC) error
}

// HotCache caches the newest messages per room to absorb frequent room-open reads.
type HotCache interface {
	GetLatest(ctx context.Context, roomID string, limit int) ([]domain.Message, bool, error)
	PutLatest(ctx context.Context, roomID string, limit int, messages []domain.Message, ttl time.Duration) error
	InvalidateRoom(ctx context.Context, roomID string) error
}

// RoomStateCache caches live room scene & NPC roster snapshots in Redis Sentinel across Pods.
type RoomStateCache interface {
	GetRoomState(ctx context.Context, roomID string) (*domain.RoomContext, bool, error)
	PutRoomState(ctx context.Context, roomID string, rc domain.RoomContext, ttl time.Duration) error
}

// PubSubBroker distributes real-time room events across stateless WebSocket Pods.
type PubSubBroker interface {
	Publish(ctx context.Context, roomID string, event domain.WSEvent) error
	Subscribe(ctx context.Context, roomID string) (<-chan domain.WSEvent, func(), error)
}
