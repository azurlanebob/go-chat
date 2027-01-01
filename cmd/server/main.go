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
			store.SetVRAMLockKey(cfg.VRAMLockKey)
			logger.Info("redis_sentinel.connected", "master", cfg.RedisMasterName, "sentinels", cfg.RedisSentinelHosts, "vram_lock_key", cfg.VRAMLockKey)
			cache, broker = store, store
		}
	} else {
		mem := repository.NewMemoryCacheAndBroker()
		cache, broker = mem, mem
		logger.Info("redis_sentinel.not_configured_using_memory")
	}

	// 2. TiDB Repository (fail-fast when TIDB_HOST is configured so Kubernetes never routes traffic to an empty memory store)
	var repo repository.MessageRepository
	if cfg.TiDBHost != "" {
		tlsParam := "false"
		if cfg.TiDBTLS {
			tlsParam = "true"
		}
		dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&charset=utf8mb4&collation=utf8mb4_unicode_ci&tls=%s&timeout=10s&readTimeout=30s&writeTimeout=30s",
			cfg.TiDBUser, cfg.TiDBPassword, cfg.TiDBHost, cfg.TiDBPort, cfg.TiDBDatabase, tlsParam)
		tidbRepo, err := repository.NewTiDBMessageRepositoryWithRetry(context.Background(), dsn, 5, 10*time.Second, time.Second)
		if err != nil {
			logger.Error("tidb.connect_failed", "host", cfg.TiDBHost, "database", cfg.TiDBDatabase, "error", err.Error())
			os.Exit(1)
		}
		defer tidbRepo.Close()
		logger.Info("tidb.connected", "host", cfg.TiDBHost, "database", cfg.TiDBDatabase)
		repo = tidbRepo
	} else {
		repo = repository.NewMemoryMessageRepository()
		logger.Info("tidb.not_configured_using_memory")
	}

	// 3. Multi-Provider LLM Streamer with TiDB dynamic routing (llm_providers) & Env fallback
	var providerRepo repository.LLMProviderRepository
	if pr, ok := repo.(repository.LLMProviderRepository); ok {
		providerRepo = pr
	}
	var vramLock director.VRAMLock
	if vl, ok := cache.(director.VRAMLock); ok {
		vramLock = vl
	}
	streamer, ollamaUnloader, _ := director.BuildLLMRouter(context.Background(), cfg, providerRepo, vramLock, logger)

	// 4. Dependency Injection & HTTP/WS Server
	hotPathSvc := service.NewHotPathService(repo, cache, logger)
	sceneDirector := director.NewSceneDirector(repo, cache, broker, streamer, cfg.MaxTurnsPerRound, logger)
	if cfg.GeminiAPIKey != "" {
		dc := director.NewGeminiDecision2ClassifierWithBaseURL(cfg.GeminiAPIKey, cfg.GeminiDecisionModel, cfg.GeminiDecisionsBaseURL, logger)
		sceneDirector.SetDecisionClassifier(dc)
		logger.Info("director.decision_classifier_enabled", "provider", "gemini-decision-2", "model", cfg.GeminiDecisionModel)
	} else {
		logger.Info("director.decision_classifier_disabled_using_fallback")
	}

	comfyGen := director.NewComfyUIGenerator(
		cfg.ComfyUIBaseURL,
		cfg.ComfyUIClientID,
		time.Duration(cfg.ComfyUITimeoutSec)*time.Second,
		time.Second,
		2,
		logger,
	)
	if vramLocker, ok := cache.(director.VRAMLock); ok && comfyGen.Configured() {
		comfyGen.SetVRAMLock(vramLocker, time.Duration(cfg.VRAMLockTTLSec)*time.Second)
	}
	if ollamaUnloader != nil && comfyGen.Configured() {
		comfyGen.SetOllamaUnloader(ollamaUnloader)
	}
	workersGen := director.NewCloudflareWorkersAIGenerator(cfg.CloudflareAccountID, cfg.CloudflareAIToken, cfg.CloudflareAIModel)
	r2Uploader := repository.NewCloudflareR2Uploader(cfg.CloudflareAccountID, cfg.R2AccessKeyID, cfg.R2SecretAccessKey, cfg.R2BucketName, cfg.R2PublicURL)

	var primaryGen, fallbackGen director.AvatarGenerator
	if comfyGen.Configured() {
		primaryGen = comfyGen
	}
	if workersGen.Configured() {
		fallbackGen = workersGen
	}
	if (primaryGen != nil || fallbackGen != nil) && r2Uploader.Configured() {
		avatarGen := director.NewFallbackAvatarGenerator(cfg.AvatarProvider, primaryGen, fallbackGen, logger)
		sceneDirector.SetAvatarPipeline(avatarGen, r2Uploader, cfg.AvatarDailyLimit, time.Duration(cfg.AvatarCooldownSec)*time.Second)
		sceneDirector.SetLocationVisualsEnabled(true)
		logger.Info("avatar.pipeline_enabled",
			"provider", cfg.AvatarProvider,
			"comfyui_configured", comfyGen.Configured(),
			"workers_ai_configured", workersGen.Configured(),
			"workers_ai_model", cfg.CloudflareAIModel,
			"bucket", cfg.R2BucketName,
			"daily_limit", cfg.AvatarDailyLimit,
			"cooldown_sec", cfg.AvatarCooldownSec,
		)
	} else {
		logger.Info("avatar.pipeline_disabled_missing_credentials",
			"comfyui_configured", comfyGen.Configured(),
			"workers_ai_configured", workersGen.Configured(),
			"r2_configured", r2Uploader.Configured(),
		)
	}

	handler := httpapi.NewHandler(hotPathSvc, sceneDirector, broker, logger)
	handler.SetInternalToken(cfg.InternalAPIToken)
	if cfg.AuthJWTSecret != "" {
		var revoker httpapi.TokenRevocationChecker
		if rc, ok := cache.(httpapi.TokenRevocationChecker); ok {
			revoker = rc
		}
		handler.SetAuthVerifier(httpapi.NewAppSessionVerifier(cfg.AuthJWTSecret, cfg.AuthCookieName, cfg.AuthMaxLifetimeDays, revoker))
		logger.Info("auth.jwt_verifier_enabled", "cookie_name", cfg.AuthCookieName, "max_lifetime_days", cfg.AuthMaxLifetimeDays)
	} else {
		logger.Warn("auth.jwt_verifier_disabled_missing_secret")
	}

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
