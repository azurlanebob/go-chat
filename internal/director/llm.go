package director

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// TurnSpec describes a single planned speaker turn (either scene narrator or an NPC).
type TurnSpec struct {
	SenderType domain.SenderType
	SenderID   string
	SenderName string
	NPC        *domain.NPC
	Speaker    *domain.PlayerCharacterContext
	KnownFacts []domain.NPCKnowledgeFact
}

// LLMStreamer isolates third-party LLM streaming providers behind an interface.
type LLMStreamer interface {
	StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(chunk string) error) (string, error)
}

// GeminiStreamer calls the Gemini Streaming REST API (SSE) with context cancellation.
type GeminiStreamer struct {
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewGeminiStreamer(apiKey, model string) *GeminiStreamer {
	return &GeminiStreamer{
		apiKey: apiKey,
		model:  model,
		httpClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

func (g *GeminiStreamer) StatusSnapshot() domain.LLMStatusSnapshot {
	return domain.LLMStatusSnapshot{
		ActiveProvider: "gemini",
		ActiveModel:    g.model,
		Chain:          []domain.LLMProviderHealth{{Name: "gemini", Model: g.model, Healthy: true}},
	}
}

func (g *GeminiStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(string) error) (string, error) {
	systemPrompt := BuildSystemPrompt(room, turn, triggerReason)
	userPrompt := buildHistoryPrompt(history)

	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:streamGenerateContent?alt=sse&key=%s", g.model, g.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("gemini stream request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    "gemini returned error",
		}
	}

	var full strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := strings.TrimPrefix(line, "data: ")
		var chunkResp struct {
			Candidates []struct {
				Content struct {
					Parts []struct {
						Text string `json:"text"`
					} `json:"parts"`
				} `json:"content"`
			} `json:"candidates"`
		}
		if err := json.Unmarshal([]byte(data), &chunkResp); err != nil {
			continue
		}
		for _, c := range chunkResp.Candidates {
			for _, p := range c.Content.Parts {
				if p.Text == "" {
					continue
				}
				full.WriteString(p.Text)
				if err := onChunk(p.Text); err != nil {
					return full.String(), err
				}
			}
		}
	}
	return full.String(), scanner.Err()
}

// BuildSystemPrompt constructs the prompt for narrator or NPC turns,
// injecting only the player's public visibility profile and per-NPC isolated knowledge.
func BuildSystemPrompt(room domain.RoomContext, turn TurnSpec, triggerReason string) string {
	sceneDesc := fmt.Sprintf("地點：%s；天氣：%s；時間：%s；氛圍：%s。",
		room.Scene.Location, room.Scene.Weather, room.Scene.TimeOfDay, room.Scene.Atmosphere)

	if turn.SenderType == domain.SenderNarrator {
		return fmt.Sprintf("你是沉浸式故事場景旁白。請用 1 到 2 句簡潔優美的繁體中文描寫當前環境與氛圍變化（%s 觸發事件：%s）。不要替任何角色說話。", sceneDesc, triggerReason)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("你正在扮演角色「%s」。人設：%s。說話風格：%s。當前場景：%s",
		turn.SenderName, turn.NPC.PersonaPrompt, turn.NPC.SpeakingStyle, sceneDesc))

	if turn.Speaker != nil {
		sb.WriteString("\n\n【當前對話玩家角色的公開外觀（肉眼可見）】\n")
		sb.WriteString(formatVisibilityProfile(turn.Speaker))

		sb.WriteString(fmt.Sprintf("\n\n【你（%s）對該角色已知的情報（僅限你親耳聽聞、目擊或他人轉述）】\n", turn.SenderName))
		if len(turn.KnownFacts) == 0 {
			sb.WriteString("你目前尚未得知該角色任何額外秘密、出身或隱藏能力，僅能從上述肉眼可見外觀與現場對話判斷。")
		} else {
			for _, f := range turn.KnownFacts {
				sb.WriteString(fmt.Sprintf("- [%s · %s（%s）] %s\n",
					formatLearnedDate(f.LearnedAt),
					translateSourceType(f.SourceType),
					fallbackStr(f.SourceActorName, "未知來源"),
					f.FactContent,
				))
			}
		}
		sb.WriteString("\n【認知隔離鐵則】你只能根據「肉眼可見外觀」與「上述你已知的情報清單」與玩家互動；嚴禁猜測、劇透或提及任何未列於清單中的隱藏技能、出身、被動特質或秘密。")
	}

	sb.WriteString("\n\n請根據最近對話與前一位角色的發言自然接話（1 到 3 句繁體中文），嚴禁跳出角色。")
	return sb.String()
}

func formatVisibilityProfile(speaker *domain.PlayerCharacterContext) string {
	var parts []string
	if strings.TrimSpace(speaker.Name) != "" {
		parts = append(parts, "稱呼："+speaker.Name)
	}
	v := speaker.VisibilityProfile
	if strings.TrimSpace(v.Race) != "" {
		parts = append(parts, "種族："+v.Race)
	}
	if strings.TrimSpace(v.BodyType) != "" {
		parts = append(parts, "體形："+v.BodyType)
	}
	if strings.TrimSpace(v.AppearanceNotes) != "" {
		parts = append(parts, "外觀特徵："+v.AppearanceNotes)
	}
	if len(v.VisibleEquipment) > 0 {
		parts = append(parts, "外顯裝備／持物："+strings.Join(v.VisibleEquipment, "、"))
	}
	if len(parts) == 0 {
		return "一位樣貌低調、尚無明顯外顯裝備的旅人。"
	}
	return strings.Join(parts, "；")
}

func translateSourceType(src string) string {
	switch src {
	case "self_disclosed":
		return "本人親口告知"
	case "heard_from_player":
		return "玩家轉述"
	case "heard_from_npc":
		return "NPC 轉述"
	case "observed":
		return "現場目擊"
	default:
		return fallbackStr(src, "聽聞")
	}
}

func formatLearnedDate(raw string) string {
	if raw == "" {
		return "日期不詳"
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format("2006-01-02 15:04")
	}
	return raw
}

func buildHistoryPrompt(history []domain.Message) string {
	var sb strings.Builder
	sb.WriteString("最近對話紀錄：\n")
	for _, m := range history {
		name := m.SenderID
		if m.SenderName != nil && *m.SenderName != "" {
			name = *m.SenderName
		}
		sb.WriteString(fmt.Sprintf("[%s/%s]: %s\n", m.SenderType, name, m.Content))
	}
	return sb.String()
}

// OpenAICompatibleStreamer supports any OpenAI Chat Completions streaming API:
// Ollama (http://host.docker.internal:11434/v1), LM Studio, Groq, OpenRouter, vLLM, or Gemini OpenAI endpoint.
type OpenAICompatibleStreamer struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewOpenAICompatibleStreamer(baseURL, apiKey, model string) *OpenAICompatibleStreamer {
	return &OpenAICompatibleStreamer{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		httpClient: &http.Client{
			Timeout: 90 * time.Second,
		},
	}
}

func (o *OpenAICompatibleStreamer) StatusSnapshot() domain.LLMStatusSnapshot {
	return domain.LLMStatusSnapshot{
		ActiveProvider: "openai-compatible",
		ActiveModel:    o.model,
		Chain:          []domain.LLMProviderHealth{{Name: "openai-compatible", Model: o.model, Healthy: true}},
	}
}

func (o *OpenAICompatibleStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(string) error) (string, error) {
	systemPrompt := BuildSystemPrompt(room, turn, triggerReason)
	userPrompt := buildHistoryPrompt(history)

	payload := map[string]any{
		"model":  o.model,
		"stream": true,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := o.baseURL + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if o.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.apiKey)
	}

	resp, err := o.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("openai-compatible stream request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    "openai-compatible provider returned error",
		}
	}

	var full strings.Builder
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunkResp struct {
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunkResp); err != nil {
			continue
		}
		for _, c := range chunkResp.Choices {
			if c.Delta.Content == "" {
				continue
			}
			full.WriteString(c.Delta.Content)
			if err := onChunk(c.Delta.Content); err != nil {
				return full.String(), err
			}
		}
	}
	return full.String(), scanner.Err()
}

// StubStreamer provides deterministic multi-NPC + narrator streaming when no LLM provider is configured.
type StubStreamer struct {
	ChunkDelay time.Duration
}

func (s *StubStreamer) StatusSnapshot() domain.LLMStatusSnapshot {
	return domain.LLMStatusSnapshot{
		ActiveProvider: "stub",
		ActiveModel:    "deterministic-stub",
		Chain:          []domain.LLMProviderHealth{{Name: "stub", Model: "deterministic-stub", Healthy: true}},
	}
}

func (s *StubStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(string) error) (string, error) {
	var text string
	switch turn.SenderType {
	case domain.SenderNarrator:
		text = fmt.Sprintf("一陣微風拂過%s，%s的空氣讓周圍更顯得%s。",
			fallbackStr(room.Scene.Location, "港邊酒館"),
			fallbackStr(room.Scene.Weather, "微涼"),
			fallbackStr(room.Scene.Atmosphere, "靜謐"))
	default:
		lastLine := ""
		if len(history) > 0 {
			lastLine = history[len(history)-1].Content
		}
		text = fmt.Sprintf("（%s看了看%s的天色）%s——剛才提到「%s」，看來今晚不會太無聊呢。",
			turn.SenderName,
			fallbackStr(room.Scene.Weather, "轉涼"),
			fallbackStr(turn.NPC.SpeakingStyle, "語氣從容"),
			truncateRunes(lastLine, 24))
	}

	runes := []rune(text)
	step := 6
	for i := 0; i < len(runes); i += step {
		select {
		case <-ctx.Done():
			return string(runes[:i]), ctx.Err()
		default:
		}
		end := i + step
		if end > len(runes) {
			end = len(runes)
		}
		if err := onChunk(string(runes[i:end])); err != nil {
			return string(runes[:i]), err
		}
		if s.ChunkDelay > 0 {
			time.Sleep(s.ChunkDelay)
		}
	}
	return text, nil
}

func fallbackStr(v, fb string) string {
	if strings.TrimSpace(v) == "" {
		return fb
	}
	return v
}

func truncateRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}
