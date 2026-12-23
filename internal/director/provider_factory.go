package director

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/config"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

// BuildLLMRouter constructs the ordered multi-provider LLM router at startup.
// Priority:
//  1. Explicit cfg.LLMProvider override ("gemini" / "stub")
//  2. TiDB llm_providers table (WHERE is_enabled = true ORDER BY sort_order ASC), resolving api_key_env/base_url_env via os.Getenv
//  3. Semantic & legacy environment variable fallback (skipping retired providers like gptproto)
func BuildLLMRouter(
	ctx context.Context,
	cfg config.Config,
	providerRepo repository.LLMProviderRepository,
	vramLock VRAMLock,
	logger *slog.Logger,
) (LLMStreamer, OllamaUnloader, string) {
	switch cfg.LLMProvider {
	case "gemini":
		if logger != nil {
			logger.Info("llm.gemini_streaming_enabled", "model", cfg.GeminiModel)
		}
		return NewGeminiStreamer(cfg.GeminiAPIKey, cfg.GeminiModel), nil, "env:gemini"
	case "stub":
		if logger != nil {
			logger.Info("llm.stub_streamer_enabled")
		}
		return &StubStreamer{ChunkDelay: 35 * time.Millisecond}, nil, "stub"
	}

	var ollamaUnloader OllamaUnloader
	ensureOllamaUnloader := func() {
		if ollamaUnloader == nil && cfg.OllamaBaseURL != "" {
			op := NewOllamaProvider(cfg.OllamaBaseURL, cfg.OllamaModel, time.Duration(cfg.OllamaTimeoutSec)*time.Second, logger)
			if vramLock != nil {
				op.SetVRAMLock(vramLock, time.Duration(cfg.VRAMLockTTLSec)*time.Second, time.Duration(cfg.VRAMLockAcquireTimeoutSec)*time.Second)
			}
			ollamaUnloader = op
		}
	}

	if providerRepo != nil {
		dbCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		rows, err := providerRepo.ListEnabledLLMProviders(dbCtx)
		cancel()
		if err != nil {
			if logger != nil {
				logger.Warn("llm.providers_db_load_failed_using_env_fallback", "error", err.Error())
			}
		} else if len(rows) > 0 {
			chain, names, builtUnloader := buildChainFromDBRows(rows, cfg, vramLock, logger)
			if builtUnloader != nil {
				ollamaUnloader = builtUnloader
			} else {
				ensureOllamaUnloader()
			}
			if len(chain) > 0 {
				if logger != nil {
					logger.Info("llm.fallback_router_enabled",
						"source", "tidb:llm_providers",
						"chain", names,
						"cooldown_sec", int(cfg.LLMFallbackCooldown.Seconds()),
					)
				}
				return NewFallbackStreamer(chain, cfg.LLMFallbackCooldown, logger), ollamaUnloader, "tidb:llm_providers"
			}
			if logger != nil {
				logger.Warn("llm.providers_db_all_skipped_missing_env_using_fallback")
			}
		}
	}

	// Fallback to semantic / legacy env config (e.g. In-Memory mode or rolling deploy before migration)
	var ollamaProvider *OllamaProvider
	if cfg.OllamaBaseURL != "" {
		ollamaProvider = NewOllamaProvider(
			cfg.OllamaBaseURL,
			cfg.OllamaModel,
			time.Duration(cfg.OllamaTimeoutSec)*time.Second,
			logger,
		)
		if vramLock != nil {
			ollamaProvider.SetVRAMLock(
				vramLock,
				time.Duration(cfg.VRAMLockTTLSec)*time.Second,
				time.Duration(cfg.VRAMLockAcquireTimeoutSec)*time.Second,
			)
		}
		ollamaUnloader = ollamaProvider
	}

	chain := make([]NamedStreamer, 0, len(cfg.LLMEndpoints)+1)
	names := make([]string, 0, len(cfg.LLMEndpoints)+1)
	hasOllamaInChain := false
	for _, ep := range cfg.LLMEndpoints {
		if config.IsDeprecatedLLMProvider(ep.Name, ep.BaseURL) {
			continue
		}
		if ep.Name == "ollama" && ollamaProvider != nil {
			chain = append(chain, NamedStreamer{
				Key:      "env_ollama",
				Name:     "ollama",
				Model:    cfg.OllamaModel,
				Streamer: ollamaProvider,
			})
			names = append(names, fmt.Sprintf("ollama(%s)", cfg.OllamaModel))
			hasOllamaInChain = true
			continue
		}
		chain = append(chain, NamedStreamer{
			Key:      "env_" + ep.Name,
			Name:     ep.Name,
			Model:    ep.Model,
			Streamer: NewOpenAICompatibleStreamer(ep.BaseURL, ep.APIKey, ep.Model),
		})
		names = append(names, fmt.Sprintf("%s(%s)", ep.Name, ep.Model))
	}
	if ollamaProvider != nil && !hasOllamaInChain {
		chain = append(chain, NamedStreamer{
			Key:      "env_ollama",
			Name:     "ollama",
			Model:    cfg.OllamaModel,
			Streamer: ollamaProvider,
		})
		names = append(names, fmt.Sprintf("ollama(%s)", cfg.OllamaModel))
	}

	if len(chain) > 0 {
		if logger != nil {
			logger.Info("llm.fallback_router_enabled",
				"source", "env:fallback",
				"chain", names,
				"cooldown_sec", int(cfg.LLMFallbackCooldown.Seconds()),
			)
		}
		return NewFallbackStreamer(chain, cfg.LLMFallbackCooldown, logger), ollamaUnloader, "env:fallback"
	}
	if cfg.GeminiAPIKey != "" {
		if logger != nil {
			logger.Info("llm.gemini_streaming_enabled", "model", cfg.GeminiModel)
		}
		return NewGeminiStreamer(cfg.GeminiAPIKey, cfg.GeminiModel), ollamaUnloader, "env:gemini"
	}
	if logger != nil {
		logger.Info("llm.stub_streamer_enabled")
	}
	return &StubStreamer{ChunkDelay: 35 * time.Millisecond}, ollamaUnloader, "stub"
}

func buildChainFromDBRows(
	rows []domain.LLMProviderConfig,
	cfg config.Config,
	vramLock VRAMLock,
	logger *slog.Logger,
) ([]NamedStreamer, []string, OllamaUnloader) {
	chain := make([]NamedStreamer, 0, len(rows))
	names := make([]string, 0, len(rows))
	var ollamaUnloader OllamaUnloader

	for _, row := range rows {
		if !row.IsEnabled {
			continue
		}
		if config.IsDeprecatedLLMProvider(row.ProviderKey, row.BaseURL) ||
			config.IsDeprecatedLLMProvider(row.DisplayName, row.BaseURL) {
			continue
		}

		displayName := strings.TrimSpace(row.DisplayName)
		if displayName == "" {
			displayName = row.ProviderKey
		}
		key := strings.TrimSpace(row.ProviderKey)
		if key == "" {
			key = displayName
		}

		baseURL := strings.TrimRight(strings.TrimSpace(row.BaseURL), "/")
		if envKey := strings.TrimSpace(row.BaseURLEnv); envKey != "" {
			baseURL = strings.TrimRight(strings.TrimSpace(os.Getenv(envKey)), "/")
		}
		apiKey := ""
		if envKey := strings.TrimSpace(row.APIKeyEnv); envKey != "" {
			apiKey = strings.TrimSpace(os.Getenv(envKey))
		}

		timeout := time.Duration(row.TimeoutSec) * time.Second
		cooldown := time.Duration(row.CooldownSec) * time.Second
		driver := strings.ToLower(strings.TrimSpace(row.Driver))

		switch driver {
		case "openai_compatible":
			if baseURL == "" || (strings.TrimSpace(row.APIKeyEnv) != "" && apiKey == "") {
				if logger != nil {
					logger.Info("llm.provider_skipped_missing_env", "provider_key", key, "api_key_env", row.APIKeyEnv, "base_url_env", row.BaseURLEnv)
				}
				continue
			}
			if timeout <= 0 {
				timeout = 90 * time.Second
			}
			chain = append(chain, NamedStreamer{
				Key:      key,
				Name:     displayName,
				Model:    row.Model,
				Cooldown: cooldown,
				Streamer: NewOpenAICompatibleStreamerWithTimeout(baseURL, apiKey, row.Model, timeout),
			})
			names = append(names, fmt.Sprintf("%s[%s](%s)", displayName, key, row.Model))

		case "ollama":
			if baseURL == "" {
				if logger != nil {
					logger.Info("llm.provider_skipped_missing_env", "provider_key", key, "base_url_env", row.BaseURLEnv)
				}
				continue
			}
			model := strings.TrimSpace(row.Model)
			if model == "" {
				model = cfg.OllamaModel
			}
			if timeout <= 0 {
				timeout = time.Duration(cfg.OllamaTimeoutSec) * time.Second
			}
			op := NewOllamaProvider(baseURL, model, timeout, logger)
			if vramLock != nil {
				op.SetVRAMLock(
					vramLock,
					time.Duration(cfg.VRAMLockTTLSec)*time.Second,
					time.Duration(cfg.VRAMLockAcquireTimeoutSec)*time.Second,
				)
			}
			if think, ok := row.Options["default_think"].(bool); ok {
				op.SetDefaultThink(think)
			}
			if ollamaUnloader == nil {
				ollamaUnloader = op
			}
			chain = append(chain, NamedStreamer{
				Key:      key,
				Name:     displayName,
				Model:    model,
				Cooldown: cooldown,
				Streamer: op,
			})
			names = append(names, fmt.Sprintf("%s[%s](%s)", displayName, key, model))

		case "gemini":
			if apiKey == "" && strings.TrimSpace(row.APIKeyEnv) == "" {
				apiKey = cfg.GeminiAPIKey
			}
			if apiKey == "" {
				if logger != nil {
					logger.Info("llm.provider_skipped_missing_env", "provider_key", key, "api_key_env", row.APIKeyEnv)
				}
				continue
			}
			model := strings.TrimSpace(row.Model)
			if model == "" {
				model = cfg.GeminiModel
			}
			if timeout <= 0 {
				timeout = 60 * time.Second
			}
			chain = append(chain, NamedStreamer{
				Key:      key,
				Name:     displayName,
				Model:    model,
				Cooldown: cooldown,
				Streamer: NewGeminiStreamerWithTimeout(apiKey, model, timeout),
			})
			names = append(names, fmt.Sprintf("%s[%s](%s)", displayName, key, model))

		default:
			if logger != nil {
				logger.Warn("llm.provider_unknown_driver", "provider_key", key, "driver", row.Driver)
			}
		}
	}

	return chain, names, ollamaUnloader
}
