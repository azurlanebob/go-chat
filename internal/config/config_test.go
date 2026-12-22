package config

import "testing"

func TestLoadOllamaAndVRAMDefaults(t *testing.T) {
	t.Setenv("OLLAMA_BASE_URL", "http://192.168.0.118:11434/api/chat")
	t.Setenv("OLLAMA_MODEL", "")
	t.Setenv("OLLAMA_TIMEOUT_SEC", "")
	t.Setenv("VRAM_LOCK_KEY", "")
	t.Setenv("VRAM_LOCK_ACQUIRE_TIMEOUT_SEC", "")
	t.Setenv("VRAM_LOCK_TTL_SEC", "")
	t.Setenv("LLM_BASE_URL", "https://api.groq.com/openai/v1")
	t.Setenv("LLM_FALLBACK_1_BASE_URL", "https://openrouter.ai/api/v1")

	cfg := Load()

	if cfg.OllamaBaseURL != "http://192.168.0.118:11434" {
		t.Fatalf("expected normalized OllamaBaseURL, got %q", cfg.OllamaBaseURL)
	}
	if cfg.OllamaModel != "qwen3:14b" {
		t.Fatalf("expected default OllamaModel qwen3:14b, got %q", cfg.OllamaModel)
	}
	if cfg.OllamaTimeoutSec != 150 {
		t.Fatalf("expected default OllamaTimeoutSec 150, got %d", cfg.OllamaTimeoutSec)
	}
	if cfg.VRAMLockKey != "lock:gpu:win11" {
		t.Fatalf("expected default VRAMLockKey lock:gpu:win11, got %q", cfg.VRAMLockKey)
	}
	if cfg.VRAMLockAcquireTimeoutSec != 180 {
		t.Fatalf("expected default VRAMLockAcquireTimeoutSec 180, got %d", cfg.VRAMLockAcquireTimeoutSec)
	}
	if cfg.VRAMLockTTLSec != 210 {
		t.Fatalf("expected default VRAMLockTTLSec 210, got %d", cfg.VRAMLockTTLSec)
	}
	if len(cfg.LLMEndpoints) != 2 || cfg.LLMEndpoints[0].Name != "groq" || cfg.LLMEndpoints[1].Name != "openrouter" {
		t.Fatalf("expected groq -> openrouter priority order, got %+v", cfg.LLMEndpoints)
	}
}
