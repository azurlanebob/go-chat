package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type LLMProviderEndpoint struct {
	Name    string
	BaseURL string
	APIKey  string
	Model   string
}

type Config struct {
	Port                string
	LogLevel            string
	AppEnv              string
	RedisSentinelHosts  []string
	RedisMasterName     string
	RedisPassword       string
	TiDBHost            string
	TiDBPort            string
	TiDBUser            string
	TiDBPassword        string
	TiDBDatabase        string
	TiDBTLS             bool
	LLMProvider         string
	LLMBaseURL          string
	LLMAPIKey           string
	LLMModel            string
	LLMEndpoints        []LLMProviderEndpoint
	LLMFallbackCooldown       time.Duration
	OllamaBaseURL             string
	OllamaModel               string
	OllamaTimeoutSec          int
	VRAMLockKey               string
	VRAMLockAcquireTimeoutSec int
	VRAMLockTTLSec            int
	GeminiAPIKey              string
	GeminiModel            string
	GeminiDecisionModel    string
	GeminiDecisionsBaseURL string
	MaxTurnsPerRound       int
	AvatarProvider      string
	ComfyUIBaseURL      string
	ComfyUIClientID     string
	ComfyUITimeoutSec   int
	CloudflareAccountID string
	CloudflareAIToken   string
	CloudflareAIModel   string
	R2AccessKeyID       string
	R2SecretAccessKey   string
	R2BucketName        string
	R2PublicURL         string
	AvatarDailyLimit    int
	AvatarCooldownSec   int
	NewRelicLicenseKey  string
	OtelEndpoint        string
	ServiceName         string
	InternalAPIToken    string
	AuthJWTSecret       string
	AuthCookieName      string
	AuthMaxLifetimeDays int
}

func Load() Config {
	maxTurns := 3
	if v := os.Getenv("MAX_TURNS_PER_ROUND"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 && parsed <= 5 {
			maxTurns = parsed
		}
	}

	var sentinels []string
	for _, raw := range strings.Split(os.Getenv("REDIS_SENTINEL_HOSTS"), ",") {
		host := strings.TrimSpace(raw)
		host = strings.TrimPrefix(host, "tcp://")
		if host != "" {
			sentinels = append(sentinels, host)
		}
	}

	cooldownSec := 300
	if v := strings.TrimSpace(os.Getenv("LLM_FALLBACK_COOLDOWN_SEC")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 10 && parsed <= 3600 {
			cooldownSec = parsed
		}
	}

	primaryBase := strings.TrimRight(strings.TrimSpace(os.Getenv("LLM_BASE_URL")), "/")
	primaryKey := strings.TrimSpace(os.Getenv("LLM_API_KEY"))
	primaryModel := getEnv("LLM_MODEL", "qwen2.5:7b")

	var endpoints []LLMProviderEndpoint
	hasName := make(map[string]bool)
	appendEndpoint := func(ep LLMProviderEndpoint) {
		if IsDeprecatedLLMProvider(ep.Name, ep.BaseURL) {
			return
		}
		endpoints = append(endpoints, ep)
		if name := strings.ToLower(strings.TrimSpace(ep.Name)); name != "" {
			hasName[name] = true
		}
	}

	if primaryBase != "" {
		appendEndpoint(LLMProviderEndpoint{
			Name:    getEnv("LLM_PROVIDER_NAME", inferProviderName(primaryBase, "primary")),
			BaseURL: primaryBase,
			APIKey:  primaryKey,
			Model:   primaryModel,
		})
	}
	for i := 1; i <= 5; i++ {
		prefix := fmt.Sprintf("LLM_FALLBACK_%d_", i)
		fbBase := strings.TrimRight(strings.TrimSpace(os.Getenv(prefix+"BASE_URL")), "/")
		if fbBase == "" {
			continue
		}
		fbModel := strings.TrimSpace(os.Getenv(prefix + "MODEL"))
		if fbModel == "" {
			fbModel = primaryModel
		}
		appendEndpoint(LLMProviderEndpoint{
			Name:    getEnv(prefix+"NAME", inferProviderName(fbBase, fmt.Sprintf("fallback-%d", i))),
			BaseURL: fbBase,
			APIKey:  strings.TrimSpace(os.Getenv(prefix + "API_KEY")),
			Model:   fbModel,
		})
	}

	// Semantic Env fallback (used when TiDB llm_providers table is unavailable or during Infisical migration).
	if groqKey := strings.TrimSpace(os.Getenv("GROQ_API_KEY")); groqKey != "" && !hasName["groq"] {
		appendEndpoint(LLMProviderEndpoint{
			Name:    "groq",
			BaseURL: strings.TrimRight(getEnv("GROQ_BASE_URL", "https://api.groq.com/openai/v1"), "/"),
			APIKey:  groqKey,
			Model:   getEnv("GROQ_MODEL", "qwen/qwen3.8-27b"),
		})
	}
	if orKey := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); orKey != "" && !hasName["openrouter"] {
		appendEndpoint(LLMProviderEndpoint{
			Name:    "openrouter",
			BaseURL: strings.TrimRight(getEnv("OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1"), "/"),
			APIKey:  orKey,
			Model:   getEnv("OPENROUTER_MODEL", "google/gemma-4-31b-it:free"),
		})
	}

	avatarDailyLimit := 40
	if v := strings.TrimSpace(os.Getenv("AVATAR_DAILY_LIMIT")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed > 0 && parsed <= 1000 {
			avatarDailyLimit = parsed
		}
	}
	avatarCooldownSec := 60
	if v := strings.TrimSpace(os.Getenv("AVATAR_COOLDOWN_SEC")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 0 && parsed <= 3600 {
			avatarCooldownSec = parsed
		}
	}
	comfyTimeoutSec := 180
	if v := strings.TrimSpace(os.Getenv("COMFYUI_TIMEOUT_SEC")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 15 && parsed <= 600 {
			comfyTimeoutSec = parsed
		}
	}
	cfAccountID := getEnv("CLOUDFLARE_R2_ACCOUNT_ID", strings.TrimSpace(os.Getenv("CLOUDFLARE_ACCOUNT_ID")))
	ollamaBase := normalizeOllamaBaseURL(os.Getenv("OLLAMA_BASE_URL"))
	ollamaModel := getEnv("OLLAMA_MODEL", "huihui_ai/qwen3-abliterated:8b")
	ollamaTimeoutSec := 150
	if v := strings.TrimSpace(os.Getenv("OLLAMA_TIMEOUT_SEC")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 30 && parsed <= 600 {
			ollamaTimeoutSec = parsed
		}
	}
	vramLockKey := getEnv("VRAM_LOCK_KEY", "lock:gpu:win11")
	vramAcquireSec := 180
	if v := strings.TrimSpace(os.Getenv("VRAM_LOCK_ACQUIRE_TIMEOUT_SEC")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 15 && parsed <= 600 {
			vramAcquireSec = parsed
		}
	}
	vramTTLSec := 210
	if v := strings.TrimSpace(os.Getenv("VRAM_LOCK_TTL_SEC")); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 30 && parsed <= 900 {
			vramTTLSec = parsed
		}
	}

	return Config{
		Port:                getEnv("PORT", "8083"),
		LogLevel:            getEnv("LOG_LEVEL", "info"),
		AppEnv:              getEnv("APP_ENV", "production"),
		RedisSentinelHosts:  sentinels,
		RedisMasterName:     getEnv("REDIS_MASTER_NAME", "mymaster"),
		RedisPassword:       os.Getenv("REDIS_PASSWORD"),
		TiDBHost:            os.Getenv("TIDB_HOST"),
		TiDBPort:            getEnv("TIDB_PORT", "4000"),
		TiDBUser:            os.Getenv("TIDB_USER"),
		TiDBPassword:        os.Getenv("TIDB_PASSWORD"),
		TiDBDatabase:        getEnv("TIDB_DATABASE", "azurlane"),
		TiDBTLS:             getEnv("TIDB_TLS", "true") == "true",
		LLMProvider:         getEnv("LLM_PROVIDER", "auto"),
		LLMBaseURL:          primaryBase,
		LLMAPIKey:           primaryKey,
		LLMModel:            primaryModel,
		LLMEndpoints:              endpoints,
		LLMFallbackCooldown:       time.Duration(cooldownSec) * time.Second,
		OllamaBaseURL:             ollamaBase,
		OllamaModel:               ollamaModel,
		OllamaTimeoutSec:          ollamaTimeoutSec,
		VRAMLockKey:               vramLockKey,
		VRAMLockAcquireTimeoutSec: vramAcquireSec,
		VRAMLockTTLSec:            vramTTLSec,
		GeminiAPIKey:              strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		GeminiModel:            getEnv("GEMINI_MODEL", "gemini-2.5-flash"),
		GeminiDecisionModel:    getEnv("GEMINI_DECISION_MODEL", "gemini-decision-2"),
		GeminiDecisionsBaseURL: strings.TrimRight(getEnv("GEMINI_DECISIONS_BASE_URL", "https://generativelanguage.googleapis.com/v1beta"), "/"),
		MaxTurnsPerRound:       maxTurns,
		AvatarProvider:      strings.ToLower(getEnv("AVATAR_PROVIDER", "comfyui")),
		ComfyUIBaseURL:      strings.TrimRight(strings.TrimSpace(os.Getenv("COMFYUI_BASE_URL")), "/"),
		ComfyUIClientID:     getEnv("COMFYUI_CLIENT_ID", "taleweaving-worker"),
		ComfyUITimeoutSec:   comfyTimeoutSec,
		CloudflareAccountID: cfAccountID,
		CloudflareAIToken:   strings.TrimSpace(os.Getenv("CLOUDFLARE_AI_API_TOKEN")),
		CloudflareAIModel:   getEnv("CLOUDFLARE_AI_IMAGE_MODEL", "@cf/black-forest-labs/flux-1-schnell"),
		R2AccessKeyID:       strings.TrimSpace(os.Getenv("CLOUDFLARE_R2_ACCESS_KEY_ID")),
		R2SecretAccessKey:   strings.TrimSpace(os.Getenv("CLOUDFLARE_R2_SECRET_ACCESS_KEY")),
		R2BucketName:        getEnv("CLOUDFLARE_R2_BUCKET_NAME", "azurlane-assets"),
		R2PublicURL:         strings.TrimRight(getEnv("CLOUDFLARE_R2_PUBLIC_URL", "https://cdn.azurlane.uk"), "/"),
		AvatarDailyLimit:    avatarDailyLimit,
		AvatarCooldownSec:   avatarCooldownSec,
		NewRelicLicenseKey:  strings.TrimSpace(os.Getenv("NEW_RELIC_LICENSE_KEY")),
		OtelEndpoint:        strings.TrimRight(getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "https://otlp.nr-data.net"), "/"),
		ServiceName:         getEnv("NEW_RELIC_APP_NAME", "azurlanebob-go-chat"),
		InternalAPIToken:    strings.TrimSpace(os.Getenv("INTERNAL_API_TOKEN")),
		AuthJWTSecret:       strings.TrimSpace(os.Getenv("APP_AUTH_JWT_SECRET")),
		AuthCookieName:      getEnv("APP_AUTH_COOKIE_NAME", "tw_session"),
		AuthMaxLifetimeDays: func() int {
			if v := strings.TrimSpace(os.Getenv("APP_AUTH_MAX_LIFETIME_DAYS")); v != "" {
				if parsed, err := strconv.Atoi(v); err == nil && parsed >= 1 && parsed <= 365 {
					return parsed
				}
			}
			return 30
		}(),
	}
}

// IsDeprecatedLLMProvider reports whether a provider name or URL refers to a retired paid provider (e.g. gptproto).
func IsDeprecatedLLMProvider(name, baseURL string) bool {
	return strings.Contains(strings.ToLower(name), "gptproto") ||
		strings.Contains(strings.ToLower(baseURL), "gptproto")
}

func inferProviderName(rawURL, fallback string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" {
		return fallback
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case strings.Contains(host, "groq"):
		return "groq"
	case strings.Contains(host, "openrouter"):
		return "openrouter"
	case strings.Contains(host, "cerebras"):
		return "cerebras"
	case strings.Contains(host, "github"):
		return "github-models"
	case strings.Contains(host, "googleapis"):
		return "gemini"
	case strings.Contains(host, "ollama") || u.Port() == "11434":
		return "ollama"
	default:
		return host
	}
}

func normalizeOllamaBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	trimmed = strings.TrimSuffix(trimmed, "/api/chat")
	trimmed = strings.TrimSuffix(trimmed, "/api")
	return strings.TrimRight(trimmed, "/")
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
