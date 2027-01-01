package director

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

const (
	defaultOllamaModel              = "huihui_ai/qwen3-abliterated:8b"
	defaultOllamaTimeout            = 150 * time.Second
	defaultOllamaVRAMLockTTL        = 210 * time.Second
	defaultOllamaVRAMAcquireTimeout = 180 * time.Second
)

type ollamaThinkKey struct{}
type ollamaFormatKey struct{}
type ollamaTemperatureKey struct{}
type ollamaRepeatPenaltyKey struct{}
type gpuWaitNotifierKey struct{}

// WithOllamaThink controls whether Ollama reasoning (think: true) is enabled for complex GM choreography
// or timeline causal evaluation. Defaults to false for fast NPC dialogue, translation, and extraction.
func WithOllamaThink(ctx context.Context, think bool) context.Context {
	return context.WithValue(ctx, ollamaThinkKey{}, think)
}

// OllamaThinkFromContext reports whether Ollama thinking mode is requested on ctx.
func OllamaThinkFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(ollamaThinkKey{}).(bool)
	return v
}

// WithOllamaFormat attaches an Ollama structured output format ("json" or a JSON Schema map) to ctx.
func WithOllamaFormat(ctx context.Context, format any) context.Context {
	if format == nil {
		return ctx
	}
	return context.WithValue(ctx, ollamaFormatKey{}, format)
}

// OllamaFormatFromContext returns the structured output format attached to ctx, or nil if unset.
func OllamaFormatFromContext(ctx context.Context) any {
	if ctx == nil {
		return nil
	}
	return ctx.Value(ollamaFormatKey{})
}

// WithOllamaTemperature sets a sampling temperature override on ctx for Ollama Complete calls.
func WithOllamaTemperature(ctx context.Context, temp float64) context.Context {
	return context.WithValue(ctx, ollamaTemperatureKey{}, temp)
}

func ollamaTemperatureFromContext(ctx context.Context) float64 {
	if ctx == nil {
		return 0
	}
	if v, ok := ctx.Value(ollamaTemperatureKey{}).(float64); ok {
		return v
	}
	return 0
}

// WithOllamaRepeatPenalty sets a repeat_penalty override on ctx for Ollama Complete calls.
func WithOllamaRepeatPenalty(ctx context.Context, penalty float64) context.Context {
	return context.WithValue(ctx, ollamaRepeatPenaltyKey{}, penalty)
}

func ollamaRepeatPenaltyFromContext(ctx context.Context) float64 {
	if ctx == nil {
		return 0
	}
	if v, ok := ctx.Value(ollamaRepeatPenaltyKey{}).(float64); ok {
		return v
	}
	return 0
}

// WithGPUWaitNotifier attaches a callback invoked immediately before waiting on the distributed VRAM lock.
func WithGPUWaitNotifier(ctx context.Context, fn func()) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, gpuWaitNotifierKey{}, fn)
}

func notifyGPUWait(ctx context.Context) {
	if ctx == nil {
		return
	}
	if fn, ok := ctx.Value(gpuWaitNotifierKey{}).(func()); ok && fn != nil {
		fn()
	}
}

// OllamaProvider implements LLMStreamer, LLMCompleter, and OllamaUnloader for a local/LAN Ollama instance
// via native /api/chat with distributed Redis VRAM locking and observability metrics.
type OllamaProvider struct {
	baseURL            string
	model              string
	timeout            time.Duration
	defaultThink       bool
	vramLock           VRAMLock
	vramLockTTL        time.Duration
	vramAcquireTimeout time.Duration
	httpClient         *http.Client
	logger             *slog.Logger
}

func NewOllamaProvider(baseURL, model string, timeout time.Duration, logger *slog.Logger) *OllamaProvider {
	cleanURL := normalizeOllamaEndpointRoot(baseURL)
	cleanModel := strings.TrimSpace(model)
	if cleanModel == "" {
		cleanModel = defaultOllamaModel
	}
	if timeout <= 0 {
		timeout = defaultOllamaTimeout
	}
	return &OllamaProvider{
		baseURL:            cleanURL,
		model:              cleanModel,
		timeout:            timeout,
		vramLockTTL:        defaultOllamaVRAMLockTTL,
		vramAcquireTimeout: defaultOllamaVRAMAcquireTimeout,
		httpClient:         &http.Client{Timeout: timeout},
		logger:             logger,
	}
}

func normalizeOllamaEndpointRoot(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	trimmed = strings.TrimSuffix(trimmed, "/api/chat")
	trimmed = strings.TrimSuffix(trimmed, "/api")
	return strings.TrimRight(trimmed, "/")
}

func (o *OllamaProvider) Configured() bool {
	return o != nil && o.baseURL != ""
}

func (o *OllamaProvider) SetDefaultThink(think bool) {
	if o != nil {
		o.defaultThink = think
	}
}

func (o *OllamaProvider) effectiveThink(ctx context.Context) bool {
	if ctx != nil {
		if v, ok := ctx.Value(ollamaThinkKey{}).(bool); ok {
			return v
		}
	}
	return o.defaultThink
}

func (o *OllamaProvider) SetVRAMLock(lock VRAMLock, ttl, acquireTimeout time.Duration) {
	o.vramLock = lock
	if ttl > 0 {
		o.vramLockTTL = ttl
	}
	if acquireTimeout > 0 {
		o.vramAcquireTimeout = acquireTimeout
	}
}

func (o *OllamaProvider) SetHTTPClientForTest(client *http.Client) {
	if client != nil {
		o.httpClient = client
	}
}

func (o *OllamaProvider) StatusSnapshot() domain.LLMStatusSnapshot {
	return domain.LLMStatusSnapshot{
		ActiveProvider: "ollama",
		ActiveModel:    o.model,
		Chain:          []domain.LLMProviderHealth{{Name: "ollama", Model: o.model, Healthy: true}},
	}
}

// UnloadModel sends keep_alive: 0 to /api/chat so Ollama immediately evicts the model from 16GB VRAM
// before ComfyUI starts image generation. Intentionally does NOT acquire VRAMLock because callers
// (e.g. ComfyUIGenerator) already hold the lock.
func (o *OllamaProvider) UnloadModel(ctx context.Context) error {
	if !o.Configured() {
		return nil
	}
	reqCtx := ctx
	var cancel context.CancelFunc
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		reqCtx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}

	payload := map[string]any{
		"model":      o.model,
		"messages":   []any{},
		"stream":     false,
		"keep_alive": 0,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, o.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("ollama unload model: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ollama unload returned status %d", resp.StatusCode)
	}
	if o.logger != nil {
		o.logger.Info("ollama.model_unloaded", "model", o.model)
	}
	return nil
}

func (o *OllamaProvider) acquireVRAM(ctx context.Context) (func(context.Context) error, error) {
	if o.vramLock == nil {
		return func(context.Context) error { return nil }, nil
	}
	notifyGPUWait(ctx)
	acqTimeout := o.vramAcquireTimeout
	if acqTimeout <= 0 {
		acqTimeout = defaultOllamaVRAMAcquireTimeout
	}
	lockCtx, cancel := context.WithTimeout(ctx, acqTimeout)
	defer cancel()

	ttl := o.vramLockTTL
	if ttl <= 0 {
		ttl = defaultOllamaVRAMLockTTL
	}
	release, err := o.vramLock.AcquireVRAMLock(lockCtx, "ollama:"+o.model, ttl)
	if err != nil {
		return nil, fmt.Errorf("acquire vram lock for ollama: %w", err)
	}
	return release, nil
}

type ollamaChatResponse struct {
	Model   string `json:"model"`
	Message struct {
		Role     string `json:"role"`
		Content  string `json:"content"`
		Thinking string `json:"thinking,omitempty"`
	} `json:"message"`
	Done                  bool  `json:"done"`
	TotalDuration         int64 `json:"total_duration"`
	LoadDuration          int64 `json:"load_duration"`
	PromptEvalCount       int   `json:"prompt_eval_count"`
	PromptEvalCachedCount int   `json:"prompt_eval_cached_count"`
	PromptEvalDuration    int64 `json:"prompt_eval_duration"`
	EvalCount             int   `json:"eval_count"`
	EvalDuration          int64 `json:"eval_duration"`
	Error                 string `json:"error,omitempty"`
}

type skipLocalOllamaCtxKey struct{}

// WithSkipLocalOllama marks a context so local Ollama completion calls are skipped
// (used inside StreamTurn's onChunk callback to prevent re-entrant VRAM lock self-deadlock).
func WithSkipLocalOllama(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipLocalOllamaCtxKey{}, true)
}

func shouldSkipLocalOllama(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(skipLocalOllamaCtxKey{}).(bool)
	return v
}

func (o *OllamaProvider) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if shouldSkipLocalOllama(ctx) {
		return "", fmt.Errorf("ollama skipped during active stream to avoid vram lock deadlock")
	}
	if !o.Configured() {
		return "", fmt.Errorf("ollama base url is not configured")
	}

	started := time.Now()
	think := o.effectiveThink(ctx)
	recordLLMCallPrompt(ctx, systemPrompt+"\n\n"+userPrompt)

	release, err := o.acquireVRAM(ctx)
	if err != nil {
		return "", err
	}
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = release(relCtx)
		cancel()
	}()

	options := map[string]any{
		"temperature": ollamaTemperatureFromContext(ctx),
		"num_ctx":     8192,
		"num_predict": 768,
	}
	if rp := ollamaRepeatPenaltyFromContext(ctx); rp > 0 {
		options["repeat_penalty"] = rp
	}
	payload := map[string]any{
		"model":  o.model,
		"stream": false,
		"think":  think,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"options": options,
	}
	if format := OllamaFormatFromContext(ctx); format != nil {
		payload["format"] = format
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, o.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama complete request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    fmt.Sprintf("ollama returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody))),
		}
	}

	var parsed ollamaChatResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&parsed); err != nil {
		return "", fmt.Errorf("ollama decode response: %w", err)
	}
	if parsed.Error != "" {
		return "", fmt.Errorf("ollama error: %s", parsed.Error)
	}

	content := stripThinkTags(parsed.Message.Content)
	elapsedMs := time.Since(started).Milliseconds()
	o.recordStats(ctx, parsed, think, false, content, elapsedMs)
	return content, nil
}

func (o *OllamaProvider) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(chunk string) error) (string, error) {
	if !o.Configured() {
		return "", fmt.Errorf("ollama base url is not configured")
	}

	started := time.Now()
	think := o.effectiveThink(ctx)
	wp := WorldPackFromContext(ctx)
	targetLoc := resolveTurnTargetLocale(ctx, turn)
	turn.TargetLocale = targetLoc
	systemPrompt := BuildSystemPromptWithWorld(room, turn, triggerReason, wp)
	userPrompt := buildHistoryPromptForLocale(history, wp, room.NPCs, targetLoc, TurnHistoryTranslationsFromContext(ctx))
	recordLLMCallPrompt(ctx, systemPrompt+"\n\n"+userPrompt)

	release, err := o.acquireVRAM(ctx)
	if err != nil {
		return "", err
	}
	defer func() {
		relCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = release(relCtx)
		cancel()
	}()

	payload := map[string]any{
		"model":  o.model,
		"stream": true,
		"think":  think,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"options": map[string]any{
			"temperature":    0.6,
			"repeat_penalty": 1.15,
			"num_ctx":        8192,
			"num_predict":    512,
		},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, o.timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, o.baseURL+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("ollama stream request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    fmt.Sprintf("ollama returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody))),
		}
	}

	var (
		full      strings.Builder
		finalStat ollamaChatResponse
		thinkFilt streamThinkFilter
	)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var chunkResp ollamaChatResponse
		if err := json.Unmarshal([]byte(line), &chunkResp); err != nil {
			continue
		}
		if chunkResp.Error != "" {
			return full.String(), fmt.Errorf("ollama stream error: %s", chunkResp.Error)
		}
		if chunkResp.Message.Content != "" {
			visible := thinkFilt.Push(chunkResp.Message.Content)
			if visible != "" {
				full.WriteString(visible)
				if err := onChunk(visible); err != nil {
					return full.String(), err
				}
			}
		}
		if chunkResp.Done {
			finalStat = chunkResp
		}
	}
	if err := scanner.Err(); err != nil {
		return full.String(), err
	}
	if tail := thinkFilt.Flush(); tail != "" {
		full.WriteString(tail)
		if err := onChunk(tail); err != nil {
			return full.String(), err
		}
	}

	result := strings.TrimSpace(full.String())
	elapsedMs := time.Since(started).Milliseconds()
	o.recordStats(ctx, finalStat, think, true, result, elapsedMs)
	return result, nil
}

func (o *OllamaProvider) recordStats(ctx context.Context, stat ollamaChatResponse, think, stream bool, rawResp string, elapsedMs int64) {
	recordLLMCallStats(ctx, LLMCallStats{
		RawResponse:           rawResp,
		DurationMs:            elapsedMs,
		TotalDurationNs:       stat.TotalDuration,
		LoadDurationNs:        stat.LoadDuration,
		PromptEvalDurationNs:  stat.PromptEvalDuration,
		PromptEvalCachedCount: stat.PromptEvalCachedCount,
		PromptEvalCount:       stat.PromptEvalCount,
		EvalCount:             stat.EvalCount,
		Think:                 think,
	})
	if o.logger != nil {
		o.logger.Info("ollama.inference_completed",
			"model", o.model,
			"stream", stream,
			"think", think,
			"duration_ms", elapsedMs,
			"total_duration", stat.TotalDuration,
			"load_duration", stat.LoadDuration,
			"prompt_eval_duration", stat.PromptEvalDuration,
			"prompt_eval_cached_count", stat.PromptEvalCachedCount,
			"prompt_eval_count", stat.PromptEvalCount,
			"eval_count", stat.EvalCount,
		)
	}
}

func stripThinkTags(s string) string {
	out := s
	for {
		start := strings.Index(out, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(out[start:], "</think>")
		if end < 0 {
			out = out[:start]
			break
		}
		out = out[:start] + out[start+end+len("</think>"):]
	}
	return strings.TrimSpace(out)
}

type streamThinkFilter struct {
	inThink bool
	buf     strings.Builder
}

func (f *streamThinkFilter) Push(chunk string) string {
	f.buf.WriteString(chunk)
	var out strings.Builder
	for {
		s := f.buf.String()
		if s == "" {
			break
		}
		if f.inThink {
			idx := strings.Index(s, "</think>")
			if idx >= 0 {
				f.buf.Reset()
				f.buf.WriteString(s[idx+len("</think>"):])
				f.inThink = false
				continue
			}
			// Keep up to 7 bytes tail in case "</think>" is split across chunks
			if len(s) > 7 {
				f.buf.Reset()
				f.buf.WriteString(s[len(s)-7:])
			}
			break
		}
		idx := strings.Index(s, "<think>")
		if idx >= 0 {
			out.WriteString(s[:idx])
			f.buf.Reset()
			f.buf.WriteString(s[idx+len("<think>"):])
			f.inThink = true
			continue
		}
		// Keep up to 6 bytes tail in case "<think>" is split across chunks
		if len(s) > 6 {
			safeEnd := len(s) - 6
			// Avoid splitting inside a partial '<' tag prefix
			if lt := strings.LastIndexByte(s[safeEnd:], '<'); lt >= 0 {
				safeEnd += lt
			}
			out.WriteString(s[:safeEnd])
			f.buf.Reset()
			f.buf.WriteString(s[safeEnd:])
		}
		break
	}
	return out.String()
}

func (f *streamThinkFilter) Flush() string {
	if f.inThink {
		f.buf.Reset()
		return ""
	}
	s := f.buf.String()
	f.buf.Reset()
	return s
}
