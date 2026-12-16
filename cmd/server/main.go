package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/azurlanebob/go-chat/internal/config"
	"github.com/azurlanebob/go-chat/internal/director"
	httpapi "github.com/azurlanebob/go-chat/internal/http"
	"github.com/azurlanebob/go-chat/internal/repository"
	"github.com/azurlanebob/go-chat/internal/service"
	"github.com/azurlanebob/go-chat/internal/telemetry"
)

func main() {
	cfg := config.Load()

	// Structured JSON logging to stderr for New Relic ingestion
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	// 0. OpenTelemetry Distributed Tracing (OTLP -> New Relic / Grafana Tempo)
	shutdownTracer, err := telemetry.InitTracer(context.Background(), cfg.ServiceName, cfg.AppEnv, cfg.OtelEndpoint, cfg.NewRelicLicenseKey, logger)
	if err != nil {
		logger.Warn("otel.init_failed", "error", err.Error())
	} else {
		defer func() {
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = shutdownTracer(shutCtx)
		}()
	}

	// 1. Redis Sentinel (Hot Cache + Cross-Pod Pub/Sub) with graceful in-memory fallback
	var (
		cache  repository.HotCache
		broker repository.PubSubBroker
	)
	if len(cfg.RedisSentinelHosts) > 0 {
		store, err := repository.NewRedisSentinelStore(cfg.RedisMasterName, cfg.RedisSentinelHosts, cfg.RedisPassword, logger)
		if err != nil {
			logger.Warn("redis_sentinel.connect_failed_using_memory_fallback", "error", err.Error())
			mem := repository.NewMemoryCacheAndBroker()
			cache, broker = mem, mem
		} else {
			defer store.Close()
			logger.Info("redis_sentinel.connected", "master", cfg.RedisMasterName, "sentinels", cfg.RedisSentinelHosts)
			cache, broker = store, store
		}
	} else {
		mem := repository.NewMemoryCacheAndBroker()
		cache, broker = mem, mem
		logger.Info("redis_sentinel.not_configured_using_memory")
	}

	// 2. TiDB Repository (with in-memory fallback before TiDB credentials are injected)
	var repo repository.MessageRepository
	if cfg.TiDBHost != "" {
		tlsParam := "false"
		if cfg.TiDBTLS {
			tlsParam = "true"
		}
		dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&tls=%s",
			cfg.TiDBUser, cfg.TiDBPassword, cfg.TiDBHost, cfg.TiDBPort, cfg.TiDBDatabase, tlsParam)
		tidbRepo, err := repository.NewTiDBMessageRepository(dsn)
		if err != nil {
			logger.Error("tidb.connect_failed_using_memory_fallback", "error", err.Error())
			repo = repository.NewMemoryMessageRepository()
		} else {
			defer tidbRepo.Close()
			logger.Info("tidb.connected", "host", cfg.TiDBHost, "database", cfg.TiDBDatabase)
			repo = tidbRepo
		}
	} else {
		repo = repository.NewMemoryMessageRepository()
		logger.Info("tidb.not_configured_using_memory")
	}

	// 3. Multi-Provider LLM Streamer (OpenAI-compatible Ollama/Groq/OpenRouter, Gemini, or Stub)
	var streamer director.LLMStreamer
	switch cfg.LLMProvider {
	case "openai_compatible":
		streamer = director.NewOpenAICompatibleStreamer(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel)
		logger.Info("llm.openai_compatible_enabled", "base_url", cfg.LLMBaseURL, "model", cfg.LLMModel)
	case "gemini":
		streamer = director.NewGeminiStreamer(cfg.GeminiAPIKey, cfg.GeminiModel)
		logger.Info("llm.gemini_streaming_enabled", "model", cfg.GeminiModel)
	case "stub":
		streamer = &director.StubStreamer{ChunkDelay: 35 * time.Millisecond}
		logger.Info("llm.stub_streamer_enabled")
	default:
		// auto selection priority: OpenAI-compatible (LLM_BASE_URL) -> Gemini (GEMINI_API_KEY) -> Stub
		if cfg.LLMBaseURL != "" {
			streamer = director.NewOpenAICompatibleStreamer(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel)
			logger.Info("llm.openai_compatible_enabled", "base_url", cfg.LLMBaseURL, "model", cfg.LLMModel)
		} else if cfg.GeminiAPIKey != "" {
			streamer = director.NewGeminiStreamer(cfg.GeminiAPIKey, cfg.GeminiModel)
			logger.Info("llm.gemini_streaming_enabled", "model", cfg.GeminiModel)
		} else {
			streamer = &director.StubStreamer{ChunkDelay: 35 * time.Millisecond}
			logger.Info("llm.stub_streamer_enabled")
		}
	}

	// 4. Dependency Injection & HTTP/WS Server
	hotPathSvc := service.NewHotPathService(repo, cache, logger)
	sceneDirector := director.NewSceneDirector(repo, cache, broker, streamer, cfg.MaxTurnsPerRound, logger)
	handler := httpapi.NewHandler(hotPathSvc, sceneDirector, broker, logger)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           handler.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("server.starting", "addr", srv.Addr, "engine", "go")
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server.listen_failed", "error", err.Error())
			os.Exit(1)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	logger.Info("server.shutting_down")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}
