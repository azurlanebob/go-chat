package director

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// AvatarGenerateRequest encapsulates the visible-only portrait generation parameters.
// ReferenceImageURL is reserved for future image-conditioned models while keeping
// the AvatarGenerator interface stable.
type AvatarGenerateRequest struct {
	NPCID             string
	Prompt            string
	Seed              int64
	Steps             int
	ReferenceImageURL string
}

type AvatarGenerateResult struct {
	ImageBytes  []byte
	ContentType string
}

// AvatarGenerator isolates third-party text-to-image providers behind an interface.
type AvatarGenerator interface {
	GenerateAvatar(ctx context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error)
}

// CloudflareWorkersAIGenerator calls Cloudflare Workers AI (@cf/black-forest-labs/flux-1-schnell).
type CloudflareWorkersAIGenerator struct {
	accountID  string
	apiToken   string
	model      string
	baseURL    string
	httpClient *http.Client
}

func NewCloudflareWorkersAIGenerator(accountID, apiToken, model string) *CloudflareWorkersAIGenerator {
	cleanModel := strings.TrimSpace(model)
	if cleanModel == "" {
		cleanModel = "@cf/black-forest-labs/flux-1-schnell"
	}
	return &CloudflareWorkersAIGenerator{
		accountID:  strings.TrimSpace(accountID),
		apiToken:   strings.TrimSpace(apiToken),
		model:      cleanModel,
		baseURL:    "https://api.cloudflare.com/client/v4",
		httpClient: &http.Client{Timeout: 45 * time.Second},
	}
}

// SetBaseURLForTest overrides the Cloudflare API base URL for httptest unit tests.
func (g *CloudflareWorkersAIGenerator) SetBaseURLForTest(raw string) {
	g.baseURL = strings.TrimRight(strings.TrimSpace(raw), "/")
}

func (g *CloudflareWorkersAIGenerator) Configured() bool {
	return g.accountID != "" && g.apiToken != "" && g.model != ""
}

func (g *CloudflareWorkersAIGenerator) GenerateAvatar(ctx context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error) {
	if !g.Configured() {
		return AvatarGenerateResult{}, fmt.Errorf("cloudflare workers ai credentials are not configured")
	}
	steps := req.Steps
	if steps <= 0 || steps > 8 {
		steps = 4
	}
	prompt := strings.TrimSpace(req.Prompt)
	if len(prompt) > 2000 {
		prompt = prompt[:2000]
	}

	payload := map[string]any{
		"prompt": prompt,
		"steps":  steps,
	}
	// Cloudflare Workers AI @cf/black-forest-labs/flux-1-schnell enforces
	// additionalProperties=false (only "prompt" and "steps") and rejects "seed" with HTTP 400 (code 5006).
	if !strings.Contains(strings.ToLower(g.model), "flux-1-schnell") && req.Seed > 0 {
		payload["seed"] = req.Seed
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return AvatarGenerateResult{}, err
	}

	endpoint := fmt.Sprintf("%s/accounts/%s/ai/run/%s", g.baseURL, g.accountID, g.model)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return AvatarGenerateResult{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+g.apiToken)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(httpReq)
	if err != nil {
		return AvatarGenerateResult{}, fmt.Errorf("workers ai request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return AvatarGenerateResult{}, &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    fmt.Sprintf("workers ai status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody))),
		}
	}

	var parsed struct {
		Success bool `json:"success"`
		Result  struct {
			Image string `json:"image"`
		} `json:"result"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return AvatarGenerateResult{}, fmt.Errorf("workers ai decode response: %w", err)
	}
	if parsed.Result.Image == "" {
		msg := "empty image in workers ai response"
		if len(parsed.Errors) > 0 && parsed.Errors[0].Message != "" {
			msg = parsed.Errors[0].Message
		}
		return AvatarGenerateResult{}, fmt.Errorf("%s", msg)
	}

	b64 := strings.TrimSpace(parsed.Result.Image)
	if idx := strings.Index(b64, "base64,"); idx >= 0 {
		b64 = b64[idx+len("base64,"):]
	}
	imgBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		imgBytes, err = base64.RawStdEncoding.DecodeString(b64)
		if err != nil {
			return AvatarGenerateResult{}, fmt.Errorf("decode workers ai base64 image: %w", err)
		}
	}

	contentType := detectImageContentType(imgBytes)
	return AvatarGenerateResult{
		ImageBytes:  imgBytes,
		ContentType: contentType,
	}, nil
}

func detectImageContentType(data []byte) string {
	if len(data) >= 8 && bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "image/png"
	}
	if len(data) >= 3 && bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		return "image/jpeg"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	ct := http.DetectContentType(data)
	if strings.HasPrefix(ct, "image/") {
		return ct
	}
	return "image/png"
}

func ImageExtensionForContentType(ct string) string {
	switch strings.ToLower(strings.TrimSpace(ct)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	default:
		return "png"
	}
}

// DeriveVisualSeed computes a deterministic positive 31-bit seed from an NPC ID
// so cross-timeline regenerations preserve consistent framing and facial structure.
func DeriveVisualSeed(npcID string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(npcID))
	val := int64(h.Sum32() & 0x7fffffff)
	if val == 0 {
		val = 104729
	}
	return val
}

// BuildDefaultAppearanceSeedPrompt builds a strictly visible-only English core portrait
// description using the legacy default WorldPack when none is explicitly provided.
func BuildDefaultAppearanceSeedPrompt(npc domain.NPC) string {
	wp := domain.DefaultMedievalWorldPack()
	return BuildDefaultAppearanceSeedPromptWithWorld(npc, &wp)
}

// BuildDefaultAppearanceSeedPromptWithWorld builds a strictly visible-only English core portrait
// description from WorldPack race mappings, appearance traits, and visual pipeline templates—never
// exposing hidden rpg_class, life_goal, persona_prompt, exact age, or secret identity.
func BuildDefaultAppearanceSeedPromptWithWorld(npc domain.NPC, wp *domain.WorldPack) string {
	if strings.TrimSpace(npc.AppearanceSeedPrompt) != "" {
		return strings.TrimSpace(npc.AppearanceSeedPrompt)
	}

	raceDesc := "humanoid"
	prefix := "realistic portrait of a"
	defaultAttire := "practical traveler attire, natural expression"
	var traitPairs []domain.VisualKeywordPair
	if wp != nil {
		raceDesc = wp.RaceVisualPromptEN(npc.Race)
		if p := strings.TrimSpace(wp.VisualPipeline.PortraitPrefixEN); p != "" {
			prefix = p
		}
		if a := strings.TrimSpace(wp.VisualPipeline.DefaultAttireEN); a != "" {
			defaultAttire = a
		}
		traitPairs = wp.VisualPipeline.AppearanceTraitKeywords
	}

	combined := npc.Name + " " + npc.AppearanceSummary
	genderCue := ""
	switch {
	case strings.Contains(combined, "女") || strings.Contains(combined, "小姐") || strings.Contains(combined, "老闆娘") || strings.Contains(strings.ToLower(combined), "female") || strings.Contains(strings.ToLower(combined), "woman"):
		genderCue = "female"
	case strings.Contains(combined, "男") || strings.Contains(combined, "漢") || strings.Contains(strings.ToLower(combined), "male") || strings.Contains(strings.ToLower(combined), "man"):
		genderCue = "male"
	}

	var traits []string
	if genderCue != "" {
		traits = append(traits, genderCue+" "+raceDesc)
	} else {
		traits = append(traits, raceDesc)
	}

	for _, pair := range traitPairs {
		if pair.Keyword != "" && strings.Contains(combined, pair.Keyword) {
			traits = append(traits, pair.English)
		}
	}

	if len(traits) == 1 {
		traits = append(traits, defaultAttire)
	}

	return prefix + " " + strings.Join(traits, ", ")
}

// BuildAvatarVisualPrompt composes the final portrait generation prompt using the legacy default WorldPack.
func BuildAvatarVisualPrompt(seedPrompt, appearanceDelta string) string {
	wp := domain.DefaultMedievalWorldPack()
	return BuildAvatarVisualPromptWithWorld(seedPrompt, appearanceDelta, &wp)
}

// BuildAvatarVisualPromptWithWorld composes the final portrait generation prompt using the WorldPack's
// visual_pipeline base_positive template plus immutable core visual seed and appearance delta.
func BuildAvatarVisualPromptWithWorld(seedPrompt, appearanceDelta string, wp *domain.WorldPack) string {
	fallbackSubject := "realistic photograph portrait of a character"
	basePositive := "realistic photography portrait, natural lighting, upper body portrait, detailed face, no text, no watermark"
	if wp != nil {
		if fb := strings.TrimSpace(wp.VisualPipeline.DefaultFallbackSubjectEN); fb != "" {
			fallbackSubject = fb
		}
		if bp := strings.TrimSpace(wp.VisualPipeline.BasePositive); bp != "" {
			basePositive = bp
		}
	}

	base := strings.TrimSpace(seedPrompt)
	if base == "" {
		base = fallbackSubject
	}
	parts := []string{base}
	if delta := strings.TrimSpace(appearanceDelta); delta != "" {
		parts = append(parts, delta)
	}
	parts = append(parts, basePositive)
	out := strings.Join(parts, ", ")
	if len(out) > 1800 {
		out = out[:1800]
	}
	return out
}

type AvatarChangeDelta struct {
	HasChange       bool   `json:"has_change"`
	NPCName         string `json:"npc_name"`
	TriggerReason   string `json:"trigger_reason"`   // equipment_changed | appearance_changed
	AppearanceDelta string `json:"appearance_delta"` // strictly visible English description
}

var genericAvatarChangeVerbs = []string{
	"換上", "換成", "穿上", "脫下", "披上", "拔出", "抽出", "拿起", "改拿", "改用", "手握", "握著",
	"背著", "背上", "戴上", "摘下", "卸下", "遞給", "交給", "收下", "接過",
	"傷疤", "刀疤", "疤痕", "受傷", "流血", "劃傷", "繃帶", "斷臂", "眼罩",
	"equip", "equipped", "wield", "wielding", "put on", "changed into", "took off",
	"scar", "bandage", "eyepatch",
}

// ShouldEvaluateAvatarChange applies a zero-cost pre-filter using generic verbs and WorldPack clues.
func ShouldEvaluateAvatarChange(roundText string) bool {
	wp := domain.DefaultMedievalWorldPack()
	return ShouldEvaluateAvatarChangeWithWorld(roundText, &wp)
}

func ShouldEvaluateAvatarChangeWithWorld(roundText string, wp *domain.WorldPack) bool {
	trimmed := strings.TrimSpace(roundText)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, clue := range genericAvatarChangeVerbs {
		if strings.Contains(lower, clue) {
			return true
		}
	}
	if wp != nil {
		for _, clue := range wp.VisualPipeline.AvatarChangeClues {
			c := strings.ToLower(strings.TrimSpace(clue))
			if c != "" && strings.Contains(lower, c) {
				return true
			}
		}
	}
	return false
}

func BuildAvatarChangePrompts(rc domain.RoomContext, roundText string) (string, string) {
	return BuildAvatarChangePromptsWithWorld(rc, roundText, nil)
}

func BuildAvatarChangePromptsWithWorld(rc domain.RoomContext, roundText string, wp *domain.WorldPack) (string, string) {
	worldLabel := "此敘事世界"
	if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		worldLabel = fmt.Sprintf("「%s」世界", wp.DisplayName)
	}

	systemPrompt := fmt.Sprintf(`你是%s的角色外顯造型變化偵測器。
請閱讀「在場 NPC 名單」與「本輪對話與旁白」，判斷是否有某位「既有 NPC」在本輪發生了**持續性的肉眼可見外觀或裝備變化**（例如：換穿新服飾／裝備、改拿新道具、臉上或身體留下新傷疤或繃帶）。

【嚴格規則】
1. 日常動作（舉杯、點頭、微笑、坐下、揮手）一律不算變化，必須回傳 {"has_change": false}！
2. 不可包含任何肉眼看不出來的資訊（姓名、真實年齡、隱藏職業、秘密能力、內心故事）。
3. 每輪最多只回報 1 位最明顯的 NPC 變化。
4. appearance_delta 必須用簡潔英文撰寫肉眼可見特徵。
5. 只輸出純 JSON：
{
  "has_change": false,
  "npc_name": "",
  "trigger_reason": "equipment_changed",
  "appearance_delta": ""
}`, worldLabel)

	var ub strings.Builder
	ub.WriteString("【在場 NPC 名單】\n")
	for _, npc := range rc.ActiveNPCs() {
		ub.WriteString(fmt.Sprintf("- %s（種族=%s，外觀=%s）\n", npc.Name, npc.Race, npc.AppearanceSummary))
	}
	ub.WriteString("\n【本輪對話與旁白】\n")
	ub.WriteString(roundText)
	return systemPrompt, ub.String()
}

func ParseAvatarChangeDelta(raw string) (*AvatarChangeDelta, error) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		cleaned = strings.TrimPrefix(cleaned, "```json")
		cleaned = strings.TrimPrefix(cleaned, "```JSON")
		cleaned = strings.TrimPrefix(cleaned, "```")
		if idx := strings.LastIndex(cleaned, "```"); idx >= 0 {
			cleaned = cleaned[:idx]
		}
		cleaned = strings.TrimSpace(cleaned)
	}
	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			cleaned = cleaned[start : end+1]
		}
	}
	var delta AvatarChangeDelta
	if err := json.Unmarshal([]byte(cleaned), &delta); err != nil {
		return nil, err
	}
	delta.NPCName = strings.TrimSpace(delta.NPCName)
	delta.AppearanceDelta = strings.TrimSpace(delta.AppearanceDelta)
	switch strings.TrimSpace(delta.TriggerReason) {
	case domain.AvatarTriggerEquipmentChanged, domain.AvatarTriggerAppearanceChanged:
		delta.TriggerReason = strings.TrimSpace(delta.TriggerReason)
	default:
		delta.TriggerReason = domain.AvatarTriggerEquipmentChanged
	}
	if !delta.HasChange || delta.NPCName == "" || delta.AppearanceDelta == "" {
		delta.HasChange = false
	}
	return &delta, nil
}

// DetectAvatarChangeHeuristic provides deterministic fallback when no LLMCompleter is attached.
func DetectAvatarChangeHeuristic(rc domain.RoomContext, roundText string) *AvatarChangeDelta {
	wp := domain.DefaultMedievalWorldPack()
	return DetectAvatarChangeHeuristicWithWorld(rc, roundText, &wp)
}

func DetectAvatarChangeHeuristicWithWorld(rc domain.RoomContext, roundText string, wp *domain.WorldPack) *AvatarChangeDelta {
	if !ShouldEvaluateAvatarChangeWithWorld(roundText, wp) {
		return &AvatarChangeDelta{HasChange: false}
	}
	lower := strings.ToLower(roundText)
	hasChangeVerb := false
	for _, verb := range []string{"換上", "換成", "改拿", "改用", "穿上", "披上", "戴上", "留下", "傷疤", "刀疤", "繃帶", "equip", "switched to", "put on", "scar", "bandage"} {
		if strings.Contains(lower, verb) {
			hasChangeVerb = true
			break
		}
	}
	if !hasChangeVerb {
		return &AvatarChangeDelta{HasChange: false}
	}

	var matchedNPC *domain.NPC
	active := rc.ActiveNPCs()
	for i := range active {
		npc := &active[i]
		short := shortNPCAlias(npc.Name)
		if strings.Contains(roundText, npc.Name) || (short != "" && strings.Contains(roundText, short)) {
			matchedNPC = npc
			break
		}
	}
	if matchedNPC == nil {
		return &AvatarChangeDelta{HasChange: false}
	}

	reason := domain.AvatarTriggerEquipmentChanged
	var deltas []string
	var pairs []domain.VisualKeywordPair
	if wp != nil {
		pairs = wp.VisualPipeline.AvatarChangeDeltas
	}
	for _, pair := range pairs {
		kw := strings.ToLower(strings.TrimSpace(pair.Keyword))
		if kw != "" && strings.Contains(lower, kw) {
			deltas = append(deltas, pair.English)
			if pair.Reason == domain.AvatarTriggerAppearanceChanged {
				reason = domain.AvatarTriggerAppearanceChanged
			}
		}
	}
	if len(deltas) == 0 {
		return &AvatarChangeDelta{HasChange: false}
	}

	return &AvatarChangeDelta{
		HasChange:       true,
		NPCName:         matchedNPC.Name,
		TriggerReason:   reason,
		AppearanceDelta: strings.Join(deltas, ", "),
	}
}
