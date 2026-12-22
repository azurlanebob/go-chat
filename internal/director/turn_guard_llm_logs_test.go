package director

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

type blockingTurnStreamer struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (b *blockingTurnStreamer) StreamTurn(ctx context.Context, _ domain.RoomContext, _ []domain.Message, _ TurnSpec, _ string, onChunk func(string) error) (string, error) {
	b.once.Do(func() {
		close(b.started)
	})
	select {
	case <-b.release:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	_ = onChunk("Steady response.")
	return "Steady response.", nil
}

func (b *blockingTurnStreamer) Complete(_ context.Context, _, _ string) (string, error) {
	return `{"has_changes":false}`, nil
}

func TestTurnStatusEventsAndConcurrentTurnGuardrailAndLLMLogs(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	cacheBroker := repository.NewMemoryCacheAndBroker()
	streamer := &blockingTurnStreamer{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}

	dir := NewSceneDirector(repo, cacheBroker, cacheBroker, streamer, 3, nil)
	dir.SetDecisionClassifier(nil)

	eventsCh, cleanup, err := cacheBroker.Subscribe(context.Background(), "tavern-1")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer cleanup()

	var (
		turnStates []string
		mu         sync.Mutex
	)
	doneCollect := make(chan struct{})
	go func() {
		defer close(doneCollect)
		for evt := range eventsCh {
			if evt.Type == "turn.status" {
				mu.Lock()
				turnStates = append(turnStates, evt.TurnState)
				mu.Unlock()
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() {
		_, hErr := dir.HandleUserMessageWithLocale(context.Background(), "tavern-1", "player-1", "旅人", "char-1", nil, "老闆娘，你好！", "zh-TW")
		errCh <- hErr
	}()

	<-streamer.started

	// Concurrent turn for the same (room_id, character_id) must be rejected with ErrTurnInProgress
	_, dupErr := dir.HandleUserMessageWithLocale(context.Background(), "tavern-1", "player-1", "旅人", "char-1", nil, "連點測試", "zh-TW")
	if !errors.Is(dupErr, ErrTurnInProgress) {
		t.Fatalf("expected ErrTurnInProgress for concurrent turn, got %v", dupErr)
	}

	close(streamer.release)
	if firstErr := <-errCh; firstErr != nil {
		t.Fatalf("first turn failed: %v", firstErr)
	}

	dir.WaitBackgroundTasks()
	time.Sleep(30 * time.Millisecond)
	cleanup()
	<-doneCollect

	mu.Lock()
	statesCopy := append([]string(nil), turnStates...)
	mu.Unlock()
	if len(statesCopy) < 2 || statesCopy[0] != domain.TurnStateThinking || statesCopy[len(statesCopy)-1] != domain.TurnStateIdle {
		t.Fatalf("expected turn.status lifecycle thinking -> idle, got %v", statesCopy)
	}

	logs := repo.ListLLMLogs()
	if len(logs) == 0 {
		t.Fatalf("expected llm_logs entries to be persisted asynchronously")
	}
	foundTurnLog := false
	for _, l := range logs {
		if l.RoleType == "npc" || l.RoleType == "narrator" {
			foundTurnLog = true
			if l.ParseStatus != "ok" {
				t.Fatalf("expected parse_status=ok, got %q", l.ParseStatus)
			}
		}
	}
	if !foundTurnLog {
		t.Fatalf("expected at least one npc/narrator entry in llm_logs, got %+v", logs)
	}
}

func TestLLMLogUTF8Truncation(t *testing.T) {
	longText := strings.Repeat("劍", 30000) // 90,000 bytes > 64KB
	truncated := truncateUTF8Bytes(longText, maxLLMLogTextBytes)
	if len(truncated) > maxLLMLogTextBytes {
		t.Fatalf("expected truncated length <= %d, got %d", maxLLMLogTextBytes, len(truncated))
	}
	if !strings.HasSuffix(truncated, "...[truncated]") {
		t.Fatalf("expected truncation suffix")
	}
}
