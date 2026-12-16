package director_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
)

func TestOpenAICompatibleStreamerParsesSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("expected Bearer auth header, got %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`data: {"choices":[{"delta":{"content":"海風"}}]}`,
			`data: {"choices":[{"delta":{"content":"轉涼了，"}}]}`,
			`data: {"choices":[{"delta":{"content":"喝碗熱湯吧！"}}]}`,
			`data: [DONE]`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "%s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	streamer := director.NewOpenAICompatibleStreamer(srv.URL, "test-key", "qwen2.5:7b")
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "微風轉涼"},
	}
	turn := director.TurnSpec{
		SenderType: domain.SenderNarrator,
		SenderID:   "narrator",
		SenderName: "場景旁白",
	}

	var received []string
	full, err := streamer.StreamTurn(context.Background(), room, nil, turn, "天氣變化", func(chunk string) error {
		received = append(received, chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamTurn failed: %v", err)
	}
	if full != "海風轉涼了，喝碗熱湯吧！" {
		t.Fatalf("unexpected full output: %q", full)
	}
	if strings.Join(received, "|") != "海風|轉涼了，|喝碗熱湯吧！" {
		t.Fatalf("unexpected chunks: %+v", received)
	}
}
