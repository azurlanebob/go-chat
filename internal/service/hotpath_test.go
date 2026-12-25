package service

import (
	"context"
	"testing"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestListMessagesDoesNotCacheEmptyRows(t *testing.T) {
	t.Parallel()

	repo := repository.NewMemoryMessageRepository()
	cache := repository.NewMemoryCacheAndBroker()
	svc := NewHotPathService(repo, cache, nil)

	resp, err := svc.ListMessagesForViewerCharacter(context.Background(), "tavern-1", "", 50, "zh-TW", 570799594, "char-1")
	if err != nil {
		t.Fatalf("first ListMessages failed: %v", err)
	}
	if len(resp.Data) != 0 {
		t.Fatalf("expected 0 messages initially, got %d", len(resp.Data))
	}

	// Simulate an existing persisted message becoming visible in the repository;
	// because empty responses are not cached, the next read must return it immediately.
	if err := repo.SaveMessage(context.Background(), domain.Message{
		ID:            "01JTESTMSG0000000000000001",
		RoomID:        "tavern-1",
		SenderType:    domain.SenderUser,
		SenderID:      "char:char-1",
		CharacterID:   "char-1",
		SourceLocale:  "zh-TW",
		Content:       "Hello tavern",
		StarTimestamp: 570799594,
	}); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	resp2, err := svc.ListMessagesForViewerCharacter(context.Background(), "tavern-1", "", 50, "zh-TW", 570799594, "char-1")
	if err != nil {
		t.Fatalf("second ListMessages failed: %v", err)
	}
	if resp2.Meta.CacheHit {
		t.Fatal("expected empty result not to be served from cache")
	}
	if len(resp2.Data) != 1 || resp2.Data[0].ID != "01JTESTMSG0000000000000001" {
		t.Fatalf("expected 1 message after save, got %+v", resp2.Data)
	}
}
