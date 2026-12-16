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

// CharacterKnowledgeRepository retrieves and persists a character's identity card and per-NPC isolated knowledge.
type CharacterKnowledgeRepository interface {
	GetCharacterVisibility(ctx context.Context, characterID string) (*domain.PlayerCharacterContext, error)
	UpdateCharacterCard(ctx context.Context, characterID, name string, vis domain.VisibilityProfile, card domain.IdentityCard) error
	ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string) ([]domain.NPCKnowledgeFact, error)
	SaveNPCKnowledge(ctx context.Context, fact domain.NPCKnowledgeFact) error
}

// HotCache caches the newest messages per room to absorb frequent room-open reads.
type HotCache interface {
	GetLatest(ctx context.Context, roomID string, limit int) ([]domain.Message, bool, error)
	PutLatest(ctx context.Context, roomID string, limit int, messages []domain.Message, ttl time.Duration) error
	InvalidateRoom(ctx context.Context, roomID string) error
}

// PubSubBroker distributes real-time room events across stateless WebSocket Pods.
type PubSubBroker interface {
	Publish(ctx context.Context, roomID string, event domain.WSEvent) error
	Subscribe(ctx context.Context, roomID string) (<-chan domain.WSEvent, func(), error)
}
