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
	mu       sync.RWMutex
	messages map[string][]domain.Message
}

func NewMemoryMessageRepository() *MemoryMessageRepository {
	return &MemoryMessageRepository{
		messages: make(map[string][]domain.Message),
	}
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
