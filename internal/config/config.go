package config

import (
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Port               string
	LogLevel           string
	AppEnv             string
	RedisSentinelHosts []string
	RedisMasterName    string
	RedisPassword      string
	TiDBHost           string
	TiDBPort           string
	TiDBUser           string
	TiDBPassword       string
	TiDBDatabase       string
	TiDBTLS            bool
	LLMProvider        string
	LLMBaseURL         string
	LLMAPIKey          string
	LLMModel           string
	GeminiAPIKey       string
	GeminiModel        string
	MaxTurnsPerRound   int
	NewRelicLicenseKey string
	OtelEndpoint       string
	ServiceName        string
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

	return Config{
		Port:               getEnv("PORT", "8083"),
		LogLevel:           getEnv("LOG_LEVEL", "info"),
		AppEnv:             getEnv("APP_ENV", "production"),
		RedisSentinelHosts: sentinels,
		RedisMasterName:    getEnv("REDIS_MASTER_NAME", "mymaster"),
		RedisPassword:      os.Getenv("REDIS_PASSWORD"),
		TiDBHost:           os.Getenv("TIDB_HOST"),
		TiDBPort:           getEnv("TIDB_PORT", "4000"),
		TiDBUser:           os.Getenv("TIDB_USER"),
		TiDBPassword:       os.Getenv("TIDB_PASSWORD"),
		TiDBDatabase:       getEnv("TIDB_DATABASE", "azurlane"),
		TiDBTLS:            getEnv("TIDB_TLS", "true") == "true",
		LLMProvider:        getEnv("LLM_PROVIDER", "auto"),
		LLMBaseURL:         strings.TrimRight(strings.TrimSpace(os.Getenv("LLM_BASE_URL")), "/"),
		LLMAPIKey:          strings.TrimSpace(os.Getenv("LLM_API_KEY")),
		LLMModel:           getEnv("LLM_MODEL", "qwen2.5:7b"),
		GeminiAPIKey:       strings.TrimSpace(os.Getenv("GEMINI_API_KEY")),
		GeminiModel:        getEnv("GEMINI_MODEL", "gemini-2.5-flash"),
		MaxTurnsPerRound:   maxTurns,
		NewRelicLicenseKey: strings.TrimSpace(os.Getenv("NEW_RELIC_LICENSE_KEY")),
		OtelEndpoint:       strings.TrimRight(getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "https://otlp.nr-data.net"), "/"),
		ServiceName:        getEnv("NEW_RELIC_APP_NAME", "azurlanebob-go-chat"),
	}
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
