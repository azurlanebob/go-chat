package repository

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPingWithRetrySucceedsAfterTransientFailures(t *testing.T) {
	t.Parallel()

	attempts := 0
	err := pingWithRetry(context.Background(), 4, 200*time.Millisecond, 5*time.Millisecond, func(_ context.Context) error {
		attempts++
		if attempts < 3 {
			return errors.New("context deadline exceeded")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("expected nil error after retries, got %v", err)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestPingWithRetryReturnsErrorAfterExhaustingAttempts(t *testing.T) {
	t.Parallel()

	attempts := 0
	err := pingWithRetry(context.Background(), 3, 100*time.Millisecond, 5*time.Millisecond, func(_ context.Context) error {
		attempts++
		return errors.New("tidb unreachable")
	})
	if err == nil {
		t.Fatal("expected error when all attempts fail")
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}
}

func TestPingWithRetryStopsOnCanceledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	attempts := 0
	err := pingWithRetry(ctx, 5, 100*time.Millisecond, 50*time.Millisecond, func(_ context.Context) error {
		attempts++
		cancel()
		return errors.New("temporary failure")
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if attempts != 1 {
		t.Fatalf("expected 1 attempt before cancel, got %d", attempts)
	}
}
