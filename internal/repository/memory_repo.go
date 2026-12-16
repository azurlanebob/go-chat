package repository

import (
	"context"
	"sort"
	"sync"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// MemoryMessageRepository is a thread-safe in-memory repository used for unit tests
// and local bootstrap before TiDB credentials are attached.
type MemoryMessageRepository struct {
	mu         sync.RWMutex
	messages   map[string][]domain.Message
	characters map[string]domain.PlayerCharacterContext
	knowledge  map[string][]domain.NPCKnowledgeFact
}

func NewMemoryMessageRepository() *MemoryMessageRepository {
	return &MemoryMessageRepository{
		messages:   make(map[string][]domain.Message),
		characters: make(map[string]domain.PlayerCharacterContext),
		knowledge:  make(map[string][]domain.NPCKnowledgeFact),
	}
}

func (r *MemoryMessageRepository) SaveCharacterVisibility(_ context.Context, char domain.PlayerCharacterContext) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.characters[char.ID] = *char.Clone()
	return nil
}

func (r *MemoryMessageRepository) GetCharacterVisibility(_ context.Context, characterID string) (*domain.PlayerCharacterContext, error) {
	if characterID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.characters[characterID]
	if !ok {
		return nil, nil
	}
	return c.Clone(), nil
}

func (r *MemoryMessageRepository) UpdateCharacterCard(_ context.Context, characterID, name string, vis domain.VisibilityProfile, card domain.IdentityCard) error {
	if characterID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing := r.characters[characterID]
	existing.ID = characterID
	if name != "" {
		existing.Name = name
	}
	existing.VisibilityProfile = vis.Clone()
	existing.IdentityCard = card.Clone()
	r.characters[characterID] = existing
	return nil
}

func (r *MemoryMessageRepository) SaveNPCKnowledge(_ context.Context, fact domain.NPCKnowledgeFact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := fact.NPCID + "|" + fact.TargetCharID
	r.knowledge[key] = append(r.knowledge[key], fact)
	return nil
}

func (r *MemoryMessageRepository) ListNPCKnowledge(_ context.Context, npcID, targetCharacterID string) ([]domain.NPCKnowledgeFact, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := npcID + "|" + targetCharacterID
	list := r.knowledge[key]
	out := make([]domain.NPCKnowledgeFact, len(list))
	copy(out, list)
	return out, nil
}

func (r *MemoryMessageRepository) SaveMessage(_ context.Context, msg domain.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages[msg.RoomID] = append(r.messages[msg.RoomID], msg)
	return nil
}

func (r *MemoryMessageRepository) FetchCursorPage(_ context.Context, roomID string, beforeID string, limit int) ([]domain.Message, error) {
	r.mu.RLock()
	list := append([]domain.Message(nil), r.messages[roomID]...)
	r.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		return list[i].ID > list[j].ID
	})

	filtered := make([]domain.Message, 0, limit+1)
	for _, msg := range list {
		if beforeID != "" && msg.ID >= beforeID {
			continue
		}
		filtered = append(filtered, msg)
		if len(filtered) >= limit+1 {
			break
		}
	}
	return filtered, nil
}
