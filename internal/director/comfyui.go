package director

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

//go:embed workflows/rpg_base_api.json
var embeddedRPGBaseAPIJSON []byte

const (
	defaultComfyClientID     = "taleweaving-worker"
	defaultComfyPollInterval = 1 * time.Second
	defaultComfyTimeout      = 180 * time.Second
	defaultComfyMaxRetries   = 2
	defaultComfyVRAMLockTTL  = 210 * time.Second

	defaultPositiveNodeID   = "104064316569516"
	defaultNegativeNodeID   = "3780610945182051"
	defaultDimensionsNodeID = "2329191132348737"
	defaultSeedNodeID       = "1251745347406346"
	defaultOutputNodeID     = "3780610945182053"
)

// VisualPresetDimensions defines standard 64-multiple dimensions for avatars, portraits, and scenes.
const (
	VisualPresetAvatar   = "avatar"
	VisualPresetItem     = "item"
	VisualPresetPortrait = "portrait"
	VisualPresetFullBody = "full_body"
	VisualPresetScene    = "scene"
)

// VRAMLock coordinates exclusive GPU/VRAM usage between local ComfyUI image generation
// and local Ollama LLM inference on a single 16GB VRAM host.
type VRAMLock interface {
	AcquireVRAMLock(ctx context.Context, owner string, ttl time.Duration) (release func(context.Context) error, err error)
}

// OllamaUnloader evicts a loaded LLM from 16GB VRAM before ComfyUI renders an image.
type OllamaUnloader interface {
	UnloadModel(ctx context.Context) error
}

// ComfyUINodeIDs identifies the dynamic override node IDs inside a ComfyUI API workflow JSON.
type ComfyUINodeIDs struct {
	PositiveNodeID   string
	NegativeNodeID   string
	DimensionsNodeID string
	SeedNodeID       string
	OutputNodeID     string
}

// ComfyUIGenerator submits API workflows to a LAN ComfyUI instance, polls /history/{prompt_id},
// fetches image bytes via /view without touching container disk, and releases VRAM via /free.
type ComfyUIGenerator struct {
	baseURL      string
	clientID     string
	pollInterval time.Duration
	timeout      time.Duration
	maxRetries   int
	vramLockTTL  time.Duration
	httpClient     *http.Client
	vramLock       VRAMLock
	ollamaUnloader OllamaUnloader
	logger         *slog.Logger
}

func NewComfyUIGenerator(
	baseURL string,
	clientID string,
	timeout time.Duration,
	pollInterval time.Duration,
	maxRetries int,
	logger *slog.Logger,
) *ComfyUIGenerator {
	cleanURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	cleanClient := strings.TrimSpace(clientID)
	if cleanClient == "" {
		cleanClient = defaultComfyClientID
	}
	if timeout <= 0 {
		timeout = defaultComfyTimeout
	}
	if pollInterval <= 0 {
		pollInterval = defaultComfyPollInterval
	}
	if maxRetries < 0 {
		maxRetries = defaultComfyMaxRetries
	}
	return &ComfyUIGenerator{
		baseURL:      cleanURL,
		clientID:     cleanClient,
		pollInterval: pollInterval,
		timeout:      timeout,
		maxRetries:   maxRetries,
		vramLockTTL:  timeout + 30*time.Second,
		httpClient:   &http.Client{Timeout: 30 * time.Second},
		logger:       logger,
	}
}

func (g *ComfyUIGenerator) Configured() bool {
	return g.baseURL != ""
}

func (g *ComfyUIGenerator) SetVRAMLock(lock VRAMLock, ttl time.Duration) {
	g.vramLock = lock
	if ttl > 0 {
		g.vramLockTTL = ttl
	}
}

func (g *ComfyUIGenerator) SetOllamaUnloader(unloader OllamaUnloader) {
	g.ollamaUnloader = unloader
}

func (g *ComfyUIGenerator) SetHTTPClientForTest(client *http.Client) {
	if client != nil {
		g.httpClient = client
	}
}

func (g *ComfyUIGenerator) SetBaseURLForTest(raw string) {
	g.baseURL = strings.TrimRight(strings.TrimSpace(raw), "/")
}

// ResolveVisualDimensions resolves preset or custom dimensions constrained to multiples of 64.
func ResolveVisualDimensions(preset string, width, height int) (int, int) {
	if width > 0 && height > 0 {
		return clampToMultipleOf64(width, 256, 2048), clampToMultipleOf64(height, 256, 2048)
	}
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case VisualPresetFullBody, "full-body", "tall":
		return 768, 1344
	case VisualPresetPortrait, "vertical":
		return 832, 1216
	case VisualPresetScene, "landscape":
		return 1216, 832
	default:
		return 1024, 1024
	}
}

func clampToMultipleOf64(v, minV, maxV int) int {
	if v < minV {
		v = minV
	}
	if v > maxV {
		v = maxV
	}
	rounded := ((v + 32) / 64) * 64
	if rounded < minV {
		return minV
	}
	if rounded > maxV {
		return maxV
	}
	return rounded
}

func resolveNodeIDs(vp *domain.VisualPipelineConfig) ComfyUINodeIDs {
	ids := ComfyUINodeIDs{
		PositiveNodeID:   defaultPositiveNodeID,
		NegativeNodeID:   defaultNegativeNodeID,
		DimensionsNodeID: defaultDimensionsNodeID,
		SeedNodeID:       defaultSeedNodeID,
		OutputNodeID:     defaultOutputNodeID,
	}
	if vp == nil || vp.ComfyUINodes == nil {
		return ids
	}
	n := vp.ComfyUINodes
	if v := strings.TrimSpace(n.PositiveNodeID); v != "" {
		ids.PositiveNodeID = v
	}
	if v := strings.TrimSpace(n.NegativeNodeID); v != "" {
		ids.NegativeNodeID = v
	}
	if v := strings.TrimSpace(n.DimensionsNodeID); v != "" {
		ids.DimensionsNodeID = v
	}
	if v := strings.TrimSpace(n.SeedNodeID); v != "" {
		ids.SeedNodeID = v
	}
	if v := strings.TrimSpace(n.OutputNodeID); v != "" {
		ids.OutputNodeID = v
	}
	return ids
}

func cloneWorkflowMap(vp *domain.VisualPipelineConfig) (map[string]any, error) {
	if vp != nil && len(vp.WorkflowAPIJSON) > 0 {
		raw, err := json.Marshal(vp.WorkflowAPIJSON)
		if err != nil {
			return nil, fmt.Errorf("marshal worldpack workflow_api_json: %w", err)
		}
		var cloned map[string]any
		if err := json.Unmarshal(raw, &cloned); err != nil {
			return nil, fmt.Errorf("deep-clone worldpack workflow_api_json: %w", err)
		}
		return cloned, nil
	}
	var cloned map[string]any
	if err := json.Unmarshal(embeddedRPGBaseAPIJSON, &cloned); err != nil {
		return nil, fmt.Errorf("parse embedded rpg_base_api.json: %w", err)
	}
	return cloned, nil
}

// BuildWorkflowPrompt deep-clones the ComfyUI API workflow template bound to VisualPipeline
// and injects layered positive/negative prompts, 64-multiple dimensions, and deterministic visual_seed.
func BuildWorkflowPrompt(req AvatarGenerateRequest) (map[string]any, ComfyUINodeIDs, error) {
	var wp *domain.WorldPack
	if req.VisualPipeline != nil {
		wp = &domain.WorldPack{VisualPipeline: *req.VisualPipeline}
	} else {
		def := domain.DefaultMedievalWorldPack()
		wp = &def
	}

	workflow, err := cloneWorkflowMap(&wp.VisualPipeline)
	if err != nil {
		return nil, ComfyUINodeIDs{}, err
	}
	nodes := resolveNodeIDs(&wp.VisualPipeline)

	finalPositive, finalNegative := BuildLayeredVisualPromptsWithWorld(req.Prompt, req.NegativePrompt, wp)
	width, height := ResolveVisualDimensions(req.Preset, req.Width, req.Height)
	seed := req.Seed
	if seed <= 0 {
		if req.NPCID != "" {
			seed = DeriveVisualSeed(req.NPCID)
		} else {
			seed = 104729
		}
	}

	if err := setNodeInput(workflow, nodes.PositiveNodeID, map[string]any{
		"text": finalPositive,
	}); err != nil {
		return nil, nodes, err
	}
	if err := setNodeInput(workflow, nodes.NegativeNodeID, map[string]any{
		"text": finalNegative,
	}); err != nil {
		return nil, nodes, err
	}
	if err := setNodeInput(workflow, nodes.DimensionsNodeID, map[string]any{
		"width":  width,
		"height": height,
	}); err != nil {
		return nil, nodes, err
	}
	if err := setNodeInput(workflow, nodes.SeedNodeID, map[string]any{
		"seed": seed,
	}); err != nil {
		return nil, nodes, err
	}
	return workflow, nodes, nil
}

func setNodeInput(workflow map[string]any, nodeID string, updates map[string]any) error {
	rawNode, ok := workflow[nodeID]
	if !ok {
		return fmt.Errorf("comfyui workflow missing node %s", nodeID)
	}
	nodeMap, ok := rawNode.(map[string]any)
	if !ok {
		return fmt.Errorf("comfyui workflow node %s has invalid shape", nodeID)
	}
	inputs, ok := nodeMap["inputs"].(map[string]any)
	if !ok {
		inputs = make(map[string]any)
		nodeMap["inputs"] = inputs
	}
	for k, v := range updates {
		inputs[k] = v
	}
	return nil
}

func (g *ComfyUIGenerator) GenerateAvatar(ctx context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error) {
	if !g.Configured() {
		return AvatarGenerateResult{}, fmt.Errorf("comfyui base url is not configured")
	}

	workflow, nodes, err := BuildWorkflowPrompt(req)
	if err != nil {
		return AvatarGenerateResult{}, err
	}

	if g.vramLock != nil {
		ttl := g.vramLockTTL
		if ttl <= 0 {
			ttl = defaultComfyVRAMLockTTL
		}
		owner := g.clientID
		if req.NPCID != "" {
			owner = owner + ":" + req.NPCID
		}
		release, lockErr := g.vramLock.AcquireVRAMLock(ctx, owner, ttl)
		if lockErr != nil {
			return AvatarGenerateResult{}, fmt.Errorf("acquire vram lock: %w", lockErr)
		}
		defer func() {
			if release != nil {
				relCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = release(relCtx)
			}
		}()
		if g.ollamaUnloader != nil {
			unloadCtx, unloadCancel := context.WithTimeout(ctx, 3*time.Second)
			if uErr := g.ollamaUnloader.UnloadModel(unloadCtx); uErr != nil && g.logger != nil {
				g.logger.Warn("comfyui.ollama_unload_failed_continuing", "error", uErr.Error())
			}
			unloadCancel()
		}
	}

	var lastErr error
	for attempt := 0; attempt <= g.maxRetries; attempt++ {
		if ctx.Err() != nil {
			return AvatarGenerateResult{}, ctx.Err()
		}
		res, err := g.executeOnce(ctx, workflow, nodes.OutputNodeID)
		if err == nil {
			return res, nil
		}
		lastErr = err
		if g.logger != nil {
			g.logger.Warn("comfyui.attempt_failed",
				"attempt", attempt+1,
				"max_attempts", g.maxRetries+1,
				"npc_id", req.NPCID,
				"error", err.Error(),
			)
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			break
		}
	}
	return AvatarGenerateResult{}, lastErr
}

func (g *ComfyUIGenerator) executeOnce(ctx context.Context, workflow map[string]any, outputNodeID string) (AvatarGenerateResult, error) {
	runCtx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()

	promptID, err := g.submitPrompt(runCtx, workflow)
	if err != nil {
		return AvatarGenerateResult{}, err
	}
	// Always release ComfyUI VRAM models after /prompt submission (even on poll/view failure)
	// so Ollama fallback can reload cleanly onto 16GB VRAM.
	defer func() {
		freeCtx, freeCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = g.FreeVRAM(freeCtx)
		freeCancel()
	}()

	imgRef, err := g.pollHistoryForImage(runCtx, promptID, outputNodeID)
	if err != nil {
		return AvatarGenerateResult{}, err
	}

	imgBytes, err := g.fetchViewImage(runCtx, imgRef)
	if err != nil {
		return AvatarGenerateResult{}, err
	}
	if !isValidImageBytes(imgBytes) {
		return AvatarGenerateResult{}, fmt.Errorf("comfyui returned invalid or empty image payload (%d bytes)", len(imgBytes))
	}

	return AvatarGenerateResult{
		ImageBytes:  imgBytes,
		ContentType: detectImageContentType(imgBytes),
	}, nil
}

func (g *ComfyUIGenerator) submitPrompt(ctx context.Context, workflow map[string]any) (string, error) {
	payload := map[string]any{
		"prompt":    workflow,
		"client_id": g.clientID,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/prompt", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("comfyui post /prompt: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("comfyui read /prompt response: %w", err)
	}
	if resp.StatusCode >= 400 {
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("comfyui /prompt status %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes))),
		}
	}

	var parsed struct {
		PromptID   string         `json:"prompt_id"`
		Error      any            `json:"error"`
		NodeErrors map[string]any `json:"node_errors"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("comfyui decode /prompt response: %w", err)
	}
	if len(parsed.NodeErrors) > 0 {
		return "", fmt.Errorf("comfyui node validation errors: %v", parsed.NodeErrors)
	}
	if parsed.Error != nil {
		return "", fmt.Errorf("comfyui prompt error: %v", parsed.Error)
	}
	if strings.TrimSpace(parsed.PromptID) == "" {
		return "", fmt.Errorf("comfyui /prompt returned empty prompt_id")
	}
	return parsed.PromptID, nil
}

type comfyImageRef struct {
	Filename  string `json:"filename"`
	Subfolder string `json:"subfolder"`
	Type      string `json:"type"`
}

type comfyHistoryEntry struct {
	Outputs map[string]struct {
		Images []comfyImageRef `json:"images"`
	} `json:"outputs"`
	Status struct {
		StatusStr string `json:"status_str"`
		Completed bool   `json:"completed"`
	} `json:"status"`
}

func (g *ComfyUIGenerator) pollHistoryForImage(ctx context.Context, promptID, outputNodeID string) (comfyImageRef, error) {
	ticker := time.NewTicker(g.pollInterval)
	defer ticker.Stop()

	for {
		ref, done, err := g.checkHistoryOnce(ctx, promptID, outputNodeID)
		if err != nil {
			return comfyImageRef{}, err
		}
		if done {
			return ref, nil
		}
		select {
		case <-ctx.Done():
			return comfyImageRef{}, fmt.Errorf("comfyui history poll timeout for %s: %w", promptID, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (g *ComfyUIGenerator) checkHistoryOnce(ctx context.Context, promptID, outputNodeID string) (comfyImageRef, bool, error) {
	endpoint := fmt.Sprintf("%s/history/%s", g.baseURL, url.PathEscape(promptID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return comfyImageRef{}, false, err
	}
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return comfyImageRef{}, false, fmt.Errorf("comfyui get /history: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return comfyImageRef{}, false, &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("comfyui /history status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody))),
		}
	}

	var raw map[string]comfyHistoryEntry
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return comfyImageRef{}, false, fmt.Errorf("comfyui decode /history: %w", err)
	}
	entry, ok := raw[promptID]
	if !ok {
		return comfyImageRef{}, false, nil
	}
	if strings.EqualFold(entry.Status.StatusStr, "error") {
		return comfyImageRef{}, false, fmt.Errorf("comfyui execution failed for prompt %s", promptID)
	}
	if out, exists := entry.Outputs[outputNodeID]; exists && len(out.Images) > 0 {
		return out.Images[0], true, nil
	}
	for _, out := range entry.Outputs {
		if len(out.Images) > 0 {
			return out.Images[0], true, nil
		}
	}
	if entry.Status.Completed {
		return comfyImageRef{}, false, fmt.Errorf("comfyui completed prompt %s with no output images", promptID)
	}
	return comfyImageRef{}, false, nil
}

func (g *ComfyUIGenerator) fetchViewImage(ctx context.Context, ref comfyImageRef) ([]byte, error) {
	if strings.TrimSpace(ref.Filename) == "" {
		return nil, fmt.Errorf("comfyui output image missing filename")
	}
	q := url.Values{}
	q.Set("filename", ref.Filename)
	if ref.Subfolder != "" {
		q.Set("subfolder", ref.Subfolder)
	}
	imgType := ref.Type
	if imgType == "" {
		imgType = "output"
	}
	q.Set("type", imgType)

	endpoint := fmt.Sprintf("%s/view?%s", g.baseURL, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("comfyui get /view: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("comfyui /view status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, fmt.Errorf("comfyui read /view image: %w", err)
	}
	return data, nil
}

// FreeVRAM asks ComfyUI to unload models and release CUDA memory (POST /free).
func (g *ComfyUIGenerator) FreeVRAM(ctx context.Context) error {
	if !g.Configured() {
		return nil
	}
	body := []byte(`{"unload_models":true,"free_memory":true}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/free", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("comfyui /free returned status %d", resp.StatusCode)
	}
	return nil
}

func isValidImageBytes(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	// PNG
	if bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		return true
	}
	// JPEG
	if bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		return true
	}
	// WEBP
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return true
	}
	// GIF
	if bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")) {
		return true
	}
	return false
}

// FallbackAvatarGenerator coordinates primary (ComfyUI) and fallback (Cloudflare Workers AI)
// image generation without exposing provider differences to SceneDirector.
type FallbackAvatarGenerator struct {
	provider string
	primary  AvatarGenerator
	fallback AvatarGenerator
	logger   *slog.Logger
}

func NewFallbackAvatarGenerator(provider string, primary, fallback AvatarGenerator, logger *slog.Logger) *FallbackAvatarGenerator {
	mode := strings.ToLower(strings.TrimSpace(provider))
	if mode == "" {
		mode = "comfyui"
	}
	return &FallbackAvatarGenerator{
		provider: mode,
		primary:  primary,
		fallback: fallback,
		logger:   logger,
	}
}

func (f *FallbackAvatarGenerator) GenerateAvatar(ctx context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error) {
	if f.provider == "workers_ai" || f.provider == "cloudflare" {
		if f.fallback != nil {
			return f.fallback.GenerateAvatar(ctx, withLayeredPromptFallback(req))
		}
		return AvatarGenerateResult{}, fmt.Errorf("workers_ai avatar provider selected but not configured")
	}

	if f.primary != nil {
		res, err := f.primary.GenerateAvatar(ctx, req)
		if err == nil {
			return res, nil
		}
		if f.logger != nil {
			f.logger.Warn("avatar.primary_provider_failed_falling_back",
				"provider", f.provider,
				"npc_id", req.NPCID,
				"error", err.Error(),
			)
		}
		if f.fallback != nil {
			return f.fallback.GenerateAvatar(ctx, withLayeredPromptFallback(req))
		}
		return AvatarGenerateResult{}, err
	}

	if f.fallback != nil {
		return f.fallback.GenerateAvatar(ctx, withLayeredPromptFallback(req))
	}
	return AvatarGenerateResult{}, fmt.Errorf("no avatar provider configured")
}

func withLayeredPromptFallback(req AvatarGenerateRequest) AvatarGenerateRequest {
	var wp *domain.WorldPack
	if req.VisualPipeline != nil {
		wp = &domain.WorldPack{VisualPipeline: *req.VisualPipeline}
	} else {
		def := domain.DefaultMedievalWorldPack()
		wp = &def
	}
	pos, neg := BuildLayeredVisualPromptsWithWorld(req.Prompt, req.NegativePrompt, wp)
	req.Prompt = pos
	req.NegativePrompt = neg
	return req
}
