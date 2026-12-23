package director_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/config"
	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestBuildLLMRouterUsesDBOrderAndEnvKeys(t *testing.T) {
	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer or-key-123" {
			t.Errorf("expected openrouter key, got %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"from openrouter\"}}]}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer orSrv.Close()

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":"from ollama"},"done":true}` + "\n"))
	}))
	defer ollamaSrv.Close()

	t.Setenv("OPENROUTER_API_KEY", "or-key-123")
	t.Setenv("OLLAMA_BASE_URL", ollamaSrv.URL)
	t.Setenv("GROQ_API_KEY", "") // Missing env key -> skipped gracefully

	repo := repository.NewMemoryMessageRepository()
	repo.SetLLMProviders([]domain.LLMProviderConfig{
		{
			ID:          "01JFLLMPROVIDER00000000002",
			ProviderKey: "openrouter_free",
			DisplayName: "openrouter",
			Tier:        "cloud_free",
			Driver:      "openai_compatible",
			BaseURL:     orSrv.URL,
			APIKeyEnv:   "OPENROUTER_API_KEY",
			Model:       "google/gemma-4-31b-it:free",
			SortOrder:   10,
			IsEnabled:   true,
			TimeoutSec:  45,
			CooldownSec: 120,
		},
		{
			ID:          "01JFLLMPROVIDER00000000001",
			ProviderKey: "groq_primary",
			DisplayName: "groq",
			Tier:        "cloud_free",
			Driver:      "openai_compatible",
			BaseURL:     "https://api.groq.com/openai/v1",
			APIKeyEnv:   "GROQ_API_KEY",
			Model:       "qwen/qwen3.8-27b",
			SortOrder:   20,
			IsEnabled:   true,
		},
		{
			ID:          "01JFLLMPROVIDER00000000003",
			ProviderKey: "win11_ollama",
			DisplayName: "ollama",
			Tier:        "local",
			Driver:      "ollama",
			BaseURLEnv:  "OLLAMA_BASE_URL",
			Model:       "qwen3:14b",
			SortOrder:   30,
			IsEnabled:   true,
			TimeoutSec:  150,
			Options:     map[string]any{"default_think": false},
		},
	})

	cfg := config.Config{
		LLMProvider:         "auto",
		LLMFallbackCooldown: 5 * time.Minute,
		OllamaModel:         "qwen3:14b",
		OllamaTimeoutSec:    150,
	}

	streamer, unloader, source := director.BuildLLMRouter(context.Background(), cfg, repo, nil, nil)
	if source != "tidb:llm_providers" {
		t.Fatalf("expected source tidb:llm_providers, got %q", source)
	}
	if unloader == nil {
		t.Fatalf("expected non-nil ollama unloader when ollama row is configured")
	}

	snap := streamer.(director.LLMStatusReporter).StatusSnapshot()
	if snap.ActiveProvider != "openrouter" || len(snap.Chain) != 2 {
		t.Fatalf("expected openrouter active and 2 chain nodes (groq skipped), got %+v", snap)
	}

	meta := &director.LLMCallMeta{}
	out, err := streamer.StreamTurn(
		director.WithLLMCallMeta(context.Background(), meta),
		domain.RoomContext{RoomID: "tavern-1"},
		nil,
		director.TurnSpec{SenderType: domain.SenderNarrator, SenderID: "narrator", SenderName: "旁白"},
		"chat",
		func(string) error { return nil },
	)
	if err != nil || out != "from openrouter" || meta.Provider != "openrouter" {
		t.Fatalf("unexpected stream output: out=%q err=%v meta=%+v", out, err, meta)
	}
}

func TestFallbackStreamerIsolatesCooldownByProviderKey(t *testing.T) {
	firstSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer firstSrv.Close()

	secondSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"second openrouter ok\"}}]}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer secondSrv.Close()

	router := director.NewFallbackStreamer([]director.NamedStreamer{
		{
			Key:      "openrouter_gemma",
			Name:     "openrouter",
			Model:    "google/gemma-4-31b-it:free",
			Cooldown: 60 * time.Second,
			Streamer: director.NewOpenAICompatibleStreamer(firstSrv.URL, "k1", "google/gemma-4-31b-it:free"),
		},
		{
			Key:      "openrouter_llama",
			Name:     "openrouter",
			Model:    "meta-llama/llama-3.3-70b-instruct:free",
			Cooldown: 60 * time.Second,
			Streamer: director.NewOpenAICompatibleStreamer(secondSrv.URL, "k2", "meta-llama/llama-3.3-70b-instruct:free"),
		},
	}, 5*time.Minute, nil)

	meta := &director.LLMCallMeta{}
	out, err := router.StreamTurn(
		director.WithLLMCallMeta(context.Background(), meta),
		domain.RoomContext{RoomID: "tavern-1"},
		nil,
		director.TurnSpec{SenderType: domain.SenderNarrator, SenderID: "narrator", SenderName: "旁白"},
		"chat",
		func(string) error { return nil },
	)
	if err != nil || out != "second openrouter ok" {
		t.Fatalf("expected failover to second openrouter model, got out=%q err=%v", out, err)
	}
	if !meta.FallbackUsed || meta.Model != "meta-llama/llama-3.3-70b-instruct:free" {
		t.Fatalf("expected FallbackUsed=true and second model, got %+v", meta)
	}
	snap := router.StatusSnapshot()
	if !snap.FallbackActive || snap.Chain[0].Healthy || !snap.Chain[1].Healthy {
		t.Fatalf("expected only first openrouter_gemma in cooldown, got %+v", snap)
	}
}
