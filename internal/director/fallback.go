package director

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"

	"github.com/azurlanebob/go-chat/internal/domain"
)

var llmRouterTracer = otel.Tracer("azurlanebob/go-chat/llm-router")

// ProviderRefusalError indicates a cloud LLM returned a safety/content policy refusal
// instead of an in-character narrative response, triggering automatic fallback (e.g. to local Ollama).
type ProviderRefusalError struct {
	Provider string
	Snippet  string
}

func (e *ProviderRefusalError) Error() string {
	return fmt.Sprintf("llm provider %s refused request: %s", e.Provider, e.Snippet)
}

func isLLMRefusalResponse(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	markers := []string{
		"i cannot fulfill this request",
		"i can't fulfill this request",
		"i am unable to fulfill",
		"i'm sorry, but i can't",
		"i'm sorry, i cannot",
		"i apologize, but i cannot",
		"as an ai, i cannot",
		"as an ai language model",
		"cannot generate sexually explicit",
		"cannot produce sexually explicit",
		"explicit sexual content",
		"violates my safety guidelines",
		"against my safety guidelines",
		"content safety policy",
		"抱歉，我無法生成",
		"抱歉，我無法提供",
		"我無法生成成人",
		"我無法撰寫色情",
		"違反安全準則",
	}
	for _, m := range markers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	return false
}

// ProviderHTTPError preserves HTTP status and Retry-After hints so the fallback router
// can distinguish quota/rate-limit (429/402) from transient server errors (5xx).
type ProviderHTTPError struct {
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *ProviderHTTPError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("llm provider status %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("llm provider returned status %d", e.StatusCode)
}

func parseRetryAfterHeader(h http.Header) time.Duration {
	if raw := strings.TrimSpace(h.Get("Retry-After")); raw != "" {
		if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
			return time.Duration(secs) * time.Second
		}
	}
	if raw := strings.TrimSpace(h.Get("x-ratelimit-reset-requests")); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return 0
}

// LLMStatusReporter exposes the current active LLM provider and fallback chain health.
type LLMStatusReporter interface {
	StatusSnapshot() domain.LLMStatusSnapshot
}

// LLMCallStats holds inference response and hardware metrics captured during a provider call.
type LLMCallStats struct {
	RawResponse           string
	DurationMs            int64
	TotalDurationNs       int64
	LoadDurationNs        int64
	PromptEvalDurationNs  int64
	PromptEvalCachedCount int
	PromptEvalCount       int
	EvalCount             int
	Think                 bool
}

// LLMCallMeta carries the resolved provider/model, prompt, and metrics for a single StreamTurn or Complete call via context.
type LLMCallMeta struct {
	Provider     string
	Model        string
	FallbackUsed bool
	PromptText   string
	Stats        LLMCallStats
}

type llmCallMetaKey struct{}

func WithLLMCallMeta(ctx context.Context, meta *LLMCallMeta) context.Context {
	return context.WithValue(ctx, llmCallMetaKey{}, meta)
}

func LLMCallMetaFromContext(ctx context.Context) *LLMCallMeta {
	if ctx == nil {
		return nil
	}
	meta, _ := ctx.Value(llmCallMetaKey{}).(*LLMCallMeta)
	return meta
}

func recordLLMCallMeta(ctx context.Context, provider, model string, fallbackUsed bool) {
	if meta := LLMCallMetaFromContext(ctx); meta != nil {
		meta.Provider = provider
		meta.Model = model
		meta.FallbackUsed = fallbackUsed
	}
}

func recordLLMCallPrompt(ctx context.Context, prompt string) {
	if meta := LLMCallMetaFromContext(ctx); meta != nil {
		meta.PromptText = prompt
	}
}

func recordLLMCallStats(ctx context.Context, stats LLMCallStats) {
	if meta := LLMCallMetaFromContext(ctx); meta != nil {
		meta.Stats = stats
	}
}

// NamedStreamer binds a human-readable provider name & model to an LLMStreamer implementation.
// Key uniquely identifies a routing entry (e.g. provider_key) for cooldown tracking so two nodes
// sharing the same display Name do not lock each other out.
type NamedStreamer struct {
	Key      string
	Name     string
	Model    string
	Cooldown time.Duration
	Streamer LLMStreamer
}

func (p NamedStreamer) cooldownKey() string {
	if p.Key != "" {
		return p.Key
	}
	return p.Name
}

// FallbackStreamer routes LLM streaming and completion turns across an ordered list of providers.
// When a provider fails (e.g. HTTP 429 quota exhausted, 402 credits depleted, 5xx, timeout),
// it marks that provider in cooldown and seamlessly fails over to the next healthy provider.
type FallbackStreamer struct {
	providers       []NamedStreamer
	defaultCooldown time.Duration
	logger          *slog.Logger

	mu            sync.Mutex
	cooldownUntil map[string]time.Time
	nowFunc       func() time.Time
}

func NewFallbackStreamer(providers []NamedStreamer, defaultCooldown time.Duration, logger *slog.Logger) *FallbackStreamer {
	if defaultCooldown <= 0 {
		defaultCooldown = 5 * time.Minute
	}
	return &FallbackStreamer{
		providers:       providers,
		defaultCooldown: defaultCooldown,
		logger:          logger,
		cooldownUntil:   make(map[string]time.Time, len(providers)),
		nowFunc:         time.Now,
	}
}

func (f *FallbackStreamer) isPrimary(p NamedStreamer) bool {
	return len(f.providers) > 0 && p.cooldownKey() == f.providers[0].cooldownKey()
}

func (f *FallbackStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(chunk string) error) (string, error) {
	if len(f.providers) == 0 {
		return "", fmt.Errorf("no llm providers configured")
	}

	ctx, span := llmRouterTracer.Start(ctx, "LLM.FallbackStreamTurn")
	defer span.End()

	candidates := f.orderedCandidates()
	var lastErr error

	for idx, p := range candidates {
		emittedAny := false
		isFallback := idx > 0 || !f.isPrimary(p)
		canRefusalFailover := idx < len(candidates)-1 && !strings.EqualFold(strings.TrimSpace(p.Name), "ollama")
		var prefixBuf strings.Builder
		prefixFlushed := !canRefusalFailover

		wrappedOnChunk := func(chunk string) error {
			if !prefixFlushed {
				prefixBuf.WriteString(chunk)
				if prefixBuf.Len() >= 180 {
					if isLLMRefusalResponse(prefixBuf.String()) {
						return &ProviderRefusalError{Provider: p.Name, Snippet: prefixBuf.String()}
					}
					prefixFlushed = true
					recordLLMCallMeta(ctx, p.Name, p.Model, isFallback)
					emittedAny = true
					return onChunk(prefixBuf.String())
				}
				return nil
			}
			if !emittedAny {
				recordLLMCallMeta(ctx, p.Name, p.Model, isFallback)
			}
			emittedAny = true
			return onChunk(chunk)
		}

		full, err := p.Streamer.StreamTurn(ctx, room, history, turn, triggerReason, wrappedOnChunk)
		if err == nil && !prefixFlushed && prefixBuf.Len() > 0 {
			if isLLMRefusalResponse(prefixBuf.String()) {
				err = &ProviderRefusalError{Provider: p.Name, Snippet: prefixBuf.String()}
			} else {
				prefixFlushed = true
				recordLLMCallMeta(ctx, p.Name, p.Model, isFallback)
				emittedAny = true
				if flushErr := onChunk(prefixBuf.String()); flushErr != nil {
					return full, flushErr
				}
			}
		}
		if err == nil && canRefusalFailover && !emittedAny && isLLMRefusalResponse(full) {
			err = &ProviderRefusalError{Provider: p.Name, Snippet: full}
		}
		if err == nil && strings.TrimSpace(full) != "" {
			recordLLMCallMeta(ctx, p.Name, p.Model, isFallback)
			span.SetAttributes(
				attribute.String("llm.provider", p.Name),
				attribute.String("llm.model", p.Model),
				attribute.Bool("llm.fallback_used", isFallback),
			)
			return full, nil
		}

		if err == nil {
			err = fmt.Errorf("provider %s returned empty content", p.Name)
		}
		lastErr = err

		// Do not stitch partial output from two different providers if chunks already streamed to client.
		if emittedAny || ctx.Err() != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return full, err
		}

		f.handleProviderFailure(p, err)
		span.AddEvent("llm.provider_failed")
	}

	if lastErr != nil {
		span.RecordError(lastErr)
		span.SetStatus(codes.Error, lastErr.Error())
	}
	return "", fmt.Errorf("all %d llm providers failed (last error: %w)", len(candidates), lastErr)
}

func (f *FallbackStreamer) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if len(f.providers) == 0 {
		return "", fmt.Errorf("no llm providers configured")
	}

	ctx, span := llmRouterTracer.Start(ctx, "LLM.FallbackComplete")
	defer span.End()

	candidates := f.orderedCandidates()
	var lastErr error

	for idx, p := range candidates {
		if shouldSkipLocalOllama(ctx) && strings.EqualFold(strings.TrimSpace(p.Name), "ollama") {
			continue
		}
		completer, ok := p.Streamer.(LLMCompleter)
		if !ok {
			continue
		}
		isFallback := idx > 0 || !f.isPrimary(p)
		canRefusalFailover := idx < len(candidates)-1 && !strings.EqualFold(strings.TrimSpace(p.Name), "ollama")
		out, err := completer.Complete(ctx, systemPrompt, userPrompt)
		if err == nil && canRefusalFailover && isLLMRefusalResponse(out) {
			err = &ProviderRefusalError{Provider: p.Name, Snippet: out}
		}
		if err == nil && strings.TrimSpace(out) != "" {
			recordLLMCallMeta(ctx, p.Name, p.Model, isFallback)
			span.SetAttributes(
				attribute.String("llm.provider", p.Name),
				attribute.String("llm.model", p.Model),
				attribute.Bool("llm.fallback_used", isFallback),
			)
			return out, nil
		}
		if err == nil {
			err = fmt.Errorf("provider %s returned empty completion", p.Name)
		}
		lastErr = err
		if ctx.Err() != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return "", err
		}
		f.handleProviderFailure(p, err)
	}

	if lastErr == nil {
		return "", fmt.Errorf("no llm completer providers available")
	}
	span.RecordError(lastErr)
	span.SetStatus(codes.Error, lastErr.Error())
	return "", fmt.Errorf("all %d llm completers failed (last error: %w)", len(candidates), lastErr)
}

func (f *FallbackStreamer) handleProviderFailure(p NamedStreamer, err error) {
	cooldown := f.computeCooldown(p, err)
	f.markCooldown(p.cooldownKey(), cooldown)
	if f.logger != nil {
		f.logger.Warn("llm.provider_fallback",
			"failed_provider", p.Name,
			"provider_key", p.cooldownKey(),
			"model", p.Model,
			"cooldown_sec", int(cooldown.Seconds()),
			"error", err.Error(),
		)
	}
}

func (f *FallbackStreamer) orderedCandidates() []NamedStreamer {
	f.mu.Lock()
	defer f.mu.Unlock()

	now := f.nowFunc()
	healthy := make([]NamedStreamer, 0, len(f.providers))
	cooling := make([]NamedStreamer, 0, len(f.providers))

	for _, p := range f.providers {
		ck := p.cooldownKey()
		until, ok := f.cooldownUntil[ck]
		if !ok || !now.Before(until) {
			delete(f.cooldownUntil, ck)
			healthy = append(healthy, p)
		} else {
			cooling = append(cooling, p)
		}
	}

	// Always try healthy providers first; if all fail, still attempt cooling providers as a last resort.
	return append(healthy, cooling...)
}

// AllProvidersCooling reports whether every configured provider is currently in cooldown.
func (f *FallbackStreamer) AllProvidersCooling() bool {
	if len(f.providers) == 0 {
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.nowFunc()
	for _, p := range f.providers {
		until, ok := f.cooldownUntil[p.cooldownKey()]
		if !ok || !now.Before(until) {
			return false
		}
	}
	return true
}

func (f *FallbackStreamer) StatusSnapshot() domain.LLMStatusSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()

	now := f.nowFunc()
	chain := make([]domain.LLMProviderHealth, 0, len(f.providers))
	activeProvider := ""
	activeModel := ""
	activeKey := ""

	for _, p := range f.providers {
		ck := p.cooldownKey()
		until, ok := f.cooldownUntil[ck]
		healthy := !ok || !now.Before(until)
		rem := 0
		if !healthy {
			rem = int(time.Until(until).Seconds())
			if rem < 1 {
				rem = 1
			}
		} else {
			delete(f.cooldownUntil, ck)
			if activeProvider == "" {
				activeProvider = p.Name
				activeModel = p.Model
				activeKey = ck
			}
		}
		chain = append(chain, domain.LLMProviderHealth{
			Name:               p.Name,
			Model:              p.Model,
			Healthy:            healthy,
			CooldownRemainingS: rem,
		})
	}

	if activeProvider == "" && len(f.providers) > 0 {
		activeProvider = f.providers[0].Name
		activeModel = f.providers[0].Model
		activeKey = f.providers[0].cooldownKey()
	}

	fallbackActive := len(f.providers) > 0 && activeKey != f.providers[0].cooldownKey()
	return domain.LLMStatusSnapshot{
		ActiveProvider: activeProvider,
		ActiveModel:    activeModel,
		FallbackActive: fallbackActive,
		Chain:          chain,
	}
}

func (f *FallbackStreamer) markCooldown(key string, d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cooldownUntil[key] = f.nowFunc().Add(d)
}

func (f *FallbackStreamer) computeCooldown(p NamedStreamer, err error) time.Duration {
	fallbackCD := f.defaultCooldown
	if p.Cooldown > 0 {
		fallbackCD = p.Cooldown
	}
	var refErr *ProviderRefusalError
	if errors.As(err, &refErr) {
		return 1 * time.Minute
	}
	var httpErr *ProviderHTTPError
	if errors.As(err, &httpErr) {
		switch {
		case httpErr.StatusCode == http.StatusTooManyRequests:
			if httpErr.RetryAfter > 0 {
				if httpErr.RetryAfter < 30*time.Second {
					return 30 * time.Second
				}
				if httpErr.RetryAfter > 30*time.Minute {
					return 30 * time.Minute
				}
				return httpErr.RetryAfter
			}
			return fallbackCD
		case httpErr.StatusCode == http.StatusPaymentRequired:
			return 15 * time.Minute
		case httpErr.StatusCode >= 500:
			return 2 * time.Minute
		}
	}
	return 2 * time.Minute
}
