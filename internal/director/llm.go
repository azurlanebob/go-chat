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
	SenderType      domain.SenderType
	BeatType        BeatType
	SenderID        string
	SenderName      string
	NPC             *domain.NPC
	Speaker         *domain.PlayerCharacterContext
	KnownFacts      []domain.NPCKnowledgeFact
	PassiveNPCs     []domain.NPC
	FactNotes       []string
	Relationship    *domain.NPCPlayerRelationship
	MemorySummary   *domain.NPCMemorySummary
	RecentThoughts  []string
	PlayerInventory []domain.InventoryItem
	TargetLocale    string
	PhysicalProvoked bool
}

type turnTargetLocaleContextKey struct{}
type turnHistoryTranslationsContextKey struct{}

// WithTurnTargetLocale attaches the round's native output locale to ctx.
func WithTurnTargetLocale(ctx context.Context, locale string) context.Context {
	norm := domain.NormalizeLocale(locale)
	return context.WithValue(ctx, turnTargetLocaleContextKey{}, norm)
}

// TurnTargetLocaleFromContext retrieves the round's target locale (defaults to "en").
func TurnTargetLocaleFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(turnTargetLocaleContextKey{}).(string); ok && v != "" {
		return domain.NormalizeLocale(v)
	}
	return domain.DefaultLocale
}

// WithTurnHistoryTranslations attaches preloaded message translations for the active target locale.
func WithTurnHistoryTranslations(ctx context.Context, translations map[string]string) context.Context {
	if len(translations) == 0 {
		return ctx
	}
	return context.WithValue(ctx, turnHistoryTranslationsContextKey{}, translations)
}

// TurnHistoryTranslationsFromContext retrieves preloaded history translations for the target locale.
func TurnHistoryTranslationsFromContext(ctx context.Context) map[string]string {
	if v, ok := ctx.Value(turnHistoryTranslationsContextKey{}).(map[string]string); ok {
		return v
	}
	return nil
}

func resolveTurnTargetLocale(ctx context.Context, turn TurnSpec) string {
	if strings.TrimSpace(turn.TargetLocale) != "" {
		return domain.NormalizeLocale(turn.TargetLocale)
	}
	return TurnTargetLocaleFromContext(ctx)
}

func buildOutputLanguageRule(targetLocale string) string {
	loc := domain.NormalizeLocale(targetLocale)
	switch loc {
	case "zh-TW":
		return "繁體中文（台灣正體漢字與「」『』標點；嚴禁混用簡體字或無故夾雜英文詞彙）"
	case "zh-CN":
		return "簡體中文（简体中文，避免混用繁體字）"
	case domain.DefaultLocale:
		return "natural, evocative English"
	default:
		return fmt.Sprintf("natural, evocative %s (%s)", domain.LocaleDisplayName(loc), loc)
	}
}

func npcPromptDisplayName(n domain.NPC, targetLocale string) string {
	loc := domain.NormalizeLocale(targetLocale)
	canonical := n.DisplayCanonicalName()
	if loc != domain.DefaultLocale {
		if localized := strings.TrimSpace(n.LocalizedName(loc)); localized != "" && !strings.EqualFold(localized, canonical) {
			if canonical != "" {
				return fmt.Sprintf("%s (%s)", localized, canonical)
			}
			return localized
		}
	}
	return canonical
}

type worldPackContextKey struct{}

// WithWorldPack attaches the active WorldPack to ctx so LLMStreamers can render genre-specific prompts
// without altering the LLMStreamer interface signature.
func WithWorldPack(ctx context.Context, wp *domain.WorldPack) context.Context {
	if wp == nil {
		return ctx
	}
	return context.WithValue(ctx, worldPackContextKey{}, wp)
}

// WorldPackFromContext retrieves the active WorldPack attached to ctx, or nil if absent.
func WorldPackFromContext(ctx context.Context) *domain.WorldPack {
	if ctx == nil {
		return nil
	}
	if wp, ok := ctx.Value(worldPackContextKey{}).(*domain.WorldPack); ok {
		return wp
	}
	return nil
}

// LLMStreamer isolates third-party LLM streaming providers behind an interface.
type LLMStreamer interface {
	StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(chunk string) error) (string, error)
}

// LLMCompleter isolates non-streaming structured completion calls (used for background extraction).
type LLMCompleter interface {
	Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

// GeminiStreamer calls the Gemini Streaming REST API (SSE) and GenerateContent API with context cancellation.
type GeminiStreamer struct {
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewGeminiStreamer(apiKey, model string) *GeminiStreamer {
	return NewGeminiStreamerWithTimeout(apiKey, model, 60*time.Second)
}

func NewGeminiStreamerWithTimeout(apiKey, model string, timeout time.Duration) *GeminiStreamer {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return &GeminiStreamer{
		apiKey: apiKey,
		model:  model,
		httpClient: &http.Client{
			Timeout: timeout,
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

func (g *GeminiStreamer) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	started := time.Now()
	recordLLMCallPrompt(ctx, systemPrompt+"\n\n"+userPrompt)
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
		"generationConfig": map[string]any{
			"temperature":      0.1,
			"responseMimeType": "application/json",
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s", g.model, g.apiKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("gemini complete request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    "gemini returned error",
		}
	}

	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", fmt.Errorf("gemini decode response: %w", err)
	}
	var out strings.Builder
	for _, c := range parsed.Candidates {
		for _, p := range c.Content.Parts {
			out.WriteString(p.Text)
		}
	}
	res := out.String()
	recordLLMCallStats(ctx, LLMCallStats{
		RawResponse: res,
		DurationMs:  time.Since(started).Milliseconds(),
	})
	return res, nil
}

func (g *GeminiStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(string) error) (string, error) {
	started := time.Now()
	wp := WorldPackFromContext(ctx)
	targetLoc := resolveTurnTargetLocale(ctx, turn)
	turn.TargetLocale = targetLoc
	systemPrompt := BuildSystemPromptWithWorld(room, turn, triggerReason, wp)
	userPrompt := buildHistoryPromptForLocale(history, wp, room.NPCs, targetLoc, TurnHistoryTranslationsFromContext(ctx))
	recordLLMCallPrompt(ctx, systemPrompt+"\n\n"+userPrompt)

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
	if err := scanner.Err(); err != nil {
		return full.String(), err
	}
	res := full.String()
	recordLLMCallStats(ctx, LLMCallStats{
		RawResponse: res,
		DurationMs:  time.Since(started).Milliseconds(),
	})
	return res, nil
}

// BuildSystemPrompt constructs the prompt using the legacy default WorldPack when none is attached.
func BuildSystemPrompt(room domain.RoomContext, turn TurnSpec, triggerReason string) string {
	wp := domain.DefaultMedievalWorldPack()
	return BuildSystemPromptWithWorld(room, turn, triggerReason, &wp)
}

// BuildSystemPromptWithWorld constructs the prompt for narrator or NPC turns dynamically from WorldPack,
// injecting only the player's public visibility profile (strictly isolating name and exact age),
// NPC 6-dimension personality/surface persona/life goal, and per-NPC causality-filtered knowledge.
func BuildSystemPromptWithWorld(room domain.RoomContext, turn TurnSpec, triggerReason string, wp *domain.WorldPack) string {
	sceneDesc := formatSceneDescWithWorld(room.Scene, wp)
	actorLabel := "旅人"
	eraLabel := "星歷"
	worldIntro := ""
	if wp != nil {
		actorLabel = wp.ActorFallbackLabel()
		eraLabel = wp.CanonicalEraLabel()
		if strings.TrimSpace(wp.GenreRules.WorldPrompt) != "" {
			worldIntro = fmt.Sprintf("世界觀設定（%s）：%s\n", fallbackStr(wp.DisplayName, wp.Name), wp.GenreRules.WorldPrompt)
		}
	}

	roleplayStyle := "寫實中世紀黑暗奇幻風格"
	if wp != nil && wp.Genre != "" && wp.Genre != "medieval_fantasy" {
		roleplayStyle = "寫實沉浸式世界觀風格"
	}
	targetLoc := domain.DefaultLocale
	if strings.TrimSpace(turn.TargetLocale) != "" {
		targetLoc = domain.NormalizeLocale(turn.TargetLocale)
	}
	langRule := buildOutputLanguageRule(targetLoc)

	if turn.SenderType == domain.SenderNarrator {
		var nsb strings.Builder
		narratorStyle := "簡潔優美的敘事"
		if wp != nil && strings.TrimSpace(wp.GenreRules.NarratorStyle) != "" {
			narratorStyle = wp.GenreRules.NarratorStyle
		}
		if worldIntro != "" {
			nsb.WriteString(worldIntro)
		}
		nsb.WriteString(fmt.Sprintf("你是沉浸式故事場景旁白。請以%s用 1 到 2 句描寫當前環境、季節感、移動轉場與氛圍變化（%s 觸發事件：%s）。嚴禁替任何角色說話，也嚴禁洩漏玩家尚未公開的名字、真實年齡或隱藏能力。", narratorStyle, sceneDesc, triggerReason))
		if len(turn.PassiveNPCs) > 0 {
			var pNames []string
			for _, p := range turn.PassiveNPCs {
				desc := npcPromptDisplayName(p, targetLoc)
				if p.AppearanceSummary != "" {
					desc += "（" + p.AppearanceSummary + "）"
				}
				pNames = append(pNames, desc)
			}
			nsb.WriteString(fmt.Sprintf("\n目前場景中尚有以下尚未主動搭話的在場人物：%s。請在旁白中自然帶過他們的存在與外顯反應（例如留意到%s的外觀或裝備），但不要強行替他們開口講台詞，讓玩家決定是否主動搭話。", strings.Join(pNames, "、"), actorLabel))
			if turn.Speaker != nil {
				nsb.WriteString(fmt.Sprintf("\n%s公開可見外觀：%s", actorLabel, formatVisibilityProfileWithWorld(turn.Speaker, wp)))
			}
		}
		if len(turn.FactNotes) > 0 {
			nsb.WriteString("\n【世界規則與硬邏輯事實（務必遵守）】\n- " + strings.Join(turn.FactNotes, "\n- "))
		}
		for _, pn := range room.ActiveNPCs() {
			if hidden := CollectUndisclosedNPCTrueNames(pn); len(hidden) > 0 {
				nsb.WriteString(fmt.Sprintf("\n【未公開 NPC 真名隔離】旅人尚未得知「%s」的真實姓名（%s），旁白嚴禁寫出其未公開真名，只能以外貌稱呼指代。",
					pn.LocalizedName(targetLoc), strings.Join(hidden, " / ")))
			}
		}
		if notPresent := CollectNotPresentMentionedNPCs(room, nil, nil); len(notPresent) > 0 {
			nsb.WriteString(FormatNotPresentConstraintBlock(room.Scene.Location, notPresent))
		}
		if targetLoc == domain.DefaultLocale {
			nsb.WriteString(fmt.Sprintf("\n\n【風格與輸出語言鐵則】依%s描寫場景與氛圍，不進行道德說教，嚴禁跳出旁白視角。\n【Output Language】Write the narration strictly in natural, evocative English (1 to 2 sentences), regardless of the language of the scene notes above.", roleplayStyle))
		} else {
			nsb.WriteString(fmt.Sprintf("\n\n【風格與輸出語言鐵則】依%s描寫場景與氛圍，不進行道德說教，嚴禁跳出旁白視角。\n【Output Language】請嚴格直接以「%s」撰寫 1 到 2 句自然且具臨場感的旁白，直接貼合該語系語感與文風（不先翻寫英文）。", roleplayStyle, langRule))
		}
		return nsb.String()
	}

	npcSpeakerName := turn.SenderName
	npcShortName := ""
	if turn.NPC != nil {
		if targetLoc != domain.DefaultLocale {
			if localized := strings.TrimSpace(turn.NPC.LocalizedName(targetLoc)); localized != "" {
				npcSpeakerName = localized
			} else if c := turn.NPC.DisplayCanonicalName(); c != "" {
				npcSpeakerName = c
			}
		} else if c := turn.NPC.DisplayCanonicalName(); c != "" {
			npcSpeakerName = c
		}
		if s := turn.NPC.ShortCanonicalName(); s != "" && s != npcSpeakerName {
			npcShortName = s
		}
	}
	speakerLabel := npcSpeakerName
	if npcShortName != "" {
		if targetLoc == domain.DefaultLocale {
			speakerLabel = fmt.Sprintf("%s (short name: %s)", npcSpeakerName, npcShortName)
		} else if can := turn.NPC.DisplayCanonicalName(); can != "" && can != npcSpeakerName {
			speakerLabel = fmt.Sprintf("%s (canonical: %s)", npcSpeakerName, can)
		}
	}

	var sb strings.Builder
	if worldIntro != "" {
		sb.WriteString(worldIntro)
	}
	isCreature := !turn.NPC.CanSpeakDialogue()
	if isCreature {
		sb.WriteString(fmt.Sprintf("你正在描寫一隻名為「%s」的非智慧生物／動物。背景特徵：%s。當前場景：%s",
			speakerLabel, turn.NPC.PersonaPrompt, sceneDesc))
		if strings.TrimSpace(turn.NPC.OutwardDemeanor) != "" {
			sb.WriteString(fmt.Sprintf("\n外在感官習性（僅寫肉眼可見與可聽見的反應）：%s。", turn.NPC.OutwardDemeanor))
		}
		if strings.TrimSpace(turn.NPC.InnerMotivation) != "" {
			sb.WriteString(fmt.Sprintf("\n隱藏動物本能驅力（100%% 隱藏於後端，嚴禁寫成心理獨白或內心推測）：%s。", turn.NPC.InnerMotivation))
		}
		sb.WriteString("\n【非智慧生物鐵則】你描寫的是不會說人話的動物／生物，嚴禁開口說任何人類語言，也絕對禁止出現第一人稱（「我／我的／I／my」）或任何擬人化心理活動（「不確定／懷疑／心想／盤算／決定／以為」）。只能用第三人稱客觀感官觀察描寫外在動作、姿態、毛髮耳朵尾巴與動物鳴叫（例如：*壓低身軀、毛髮微豎，發出低沉而戒備的吠聲，尾巴向下縮著直視旅人。*）。")
	} else {
		sb.WriteString(fmt.Sprintf("你正在扮演角色「%s」。人設：%s。說話風格：%s。當前場景：%s",
			speakerLabel, turn.NPC.PersonaPrompt, turn.NPC.SpeakingStyle, sceneDesc))
		if turn.NPC != nil {
			if hidden := CollectUndisclosedNPCTrueNames(*turn.NPC); len(hidden) > 0 {
				sb.WriteString(fmt.Sprintf("\n【未公開真名隔離鐵則】旅人目前尚未得知你的真實名字（%s）。在第三人稱動作描寫中嚴禁寫出自己的未公開真名，請改用外貌稱呼「%s」或第三人稱代詞（她／他）；僅在你刻意於台詞中自我介紹時才可說出。",
					strings.Join(hidden, " / "), npcSpeakerName))
			}
		}
		if strings.TrimSpace(turn.NPC.OutwardDemeanor) != "" {
			sb.WriteString(fmt.Sprintf("\n你的外在習慣表現（僅呈現肉眼可見的神情與肢體細節）：%s。", turn.NPC.OutwardDemeanor))
		}
		if strings.TrimSpace(turn.NPC.InnerMotivation) != "" {
			sb.WriteString(fmt.Sprintf("\n你的深層內在動機（藏在心裡指導行動，嚴禁直接說出口或寫成可見心理獨白）：%s。", turn.NPC.InnerMotivation))
		}
		if turn.NPC.EffectiveMobility() == domain.NPCMobilityAnchored && strings.TrimSpace(room.Scene.TimeOfDay) != "" {
			sb.WriteString(fmt.Sprintf("\n【時辰作息狀態】目前正值「%s」，請讓你的神態、手邊事務與對旅人的開場語氣自然貼合此時辰的據點日常。", room.Scene.TimeOfDay))
		}

		if strings.TrimSpace(turn.NPC.LifeGoal) != "" {
			sb.WriteString(fmt.Sprintf("\n你的人生目標：%s（若對話提及相關領域，請自然流露熱情或共鳴）。", turn.NPC.LifeGoal))
		}
		if strings.TrimSpace(turn.NPC.ShortTermGoal) != "" {
			sb.WriteString(fmt.Sprintf("\n你目前的短期目標：%s。", turn.NPC.ShortTermGoal))
		}
		if turn.NPC.PersonalityProfile != nil {
			prof := *turn.NPC.PersonalityProfile
			if turn.NPC.SurfacePersona != "" && prof.SurfacePersona == "" {
				prof.SurfacePersona = turn.NPC.SurfacePersona
			}
			sb.WriteString("\n" + formatNPCPersonality(&prof))
		} else if strings.TrimSpace(turn.NPC.SurfacePersona) != "" {
			sb.WriteString(fmt.Sprintf("\n外顯面具：對外維持「%s」形象，真實算計深藏心底。", turn.NPC.SurfacePersona))
		}
		if len(turn.NPC.Anomalies) > 0 {
			var anchors []string
			for _, a := range turn.NPC.Anomalies {
				if strings.TrimSpace(a.BackstoryEN) != "" {
					anchors = append(anchors, fmt.Sprintf("%s (%s): %s", a.Dimension, a.Direction, a.BackstoryEN))
				}
			}
			if len(anchors) > 0 {
				sb.WriteString("\n性格異常錨點與過往經歷（影響你潛意識反應，勿直接背誦）：" + strings.Join(anchors, " | "))
			}
		}
	}
	if relNote := formatNPCRelationshipPromptNote(turn.Relationship); relNote != "" {
		sb.WriteString("\n" + relNote)
	}
	if memNote := formatNPCMemoryPromptNote(turn.MemorySummary); memNote != "" {
		sb.WriteString("\n" + memNote)
	}
	if len(turn.RecentThoughts) > 0 {
		sb.WriteString("\n近期「外在表現＋隱藏內在動機」連續脈絡（僅供後端連貫行為，嚴禁說出口或寫進可見動作）：" + strings.Join(turn.RecentThoughts, " | "))
	}

	if turn.Speaker != nil {
		sb.WriteString("\n\n【當前對話玩家角色的公開外觀（僅肉眼可見特徵，不含未知姓名與真實年齡）】\n")
		sb.WriteString(formatVisibilityProfileWithWorld(turn.Speaker, wp))

		promptFacts := domain.SelectTieredNPCKnowledge(turn.KnownFacts, 10, 8)
		sb.WriteString(fmt.Sprintf("\n\n【你（%s）對該角色已知的情報（僅限你親耳聽聞、目擊或他人轉述，依%s時間記錄）】\n", npcSpeakerName, eraLabel))
		if len(promptFacts) == 0 {
			sb.WriteString(fmt.Sprintf("你目前尚未得知該角色任何姓名、確切歲數、秘密、出身或隱藏能力，只能稱呼對方為「%s／閣下」，並從上述肉眼可見外觀與現場對話判斷。", actorLabel))
		} else {
			for _, f := range promptFacts {
				prefix := ""
				if f.FactCategory == "suspicion" {
					prefix = "【懷疑／矛盾】"
				} else if f.IsSuspected {
					prefix = "[尚未證實／懷疑] "
				}
				sb.WriteString(fmt.Sprintf("- [%s · %s（%s）] %s%s\n",
					formatLearnedDateWithWorld(f, wp),
					translateSourceType(f.SourceType),
					fallbackStr(f.SourceActorName, "未知來源"),
					prefix,
					f.FactContent,
				))
			}
		}
		sb.WriteString(fmt.Sprintf("\n【認知與時間隔離鐵則】你只能根據「肉眼可見外觀」與「上述你已知的情報清單」與玩家互動；嚴禁猜測、劇透或提及任何未列於清單中的角色名字、真實年齡（尤其是長壽者或隱藏身份）、隱藏技能、出身、被動特質或秘密。一切時間感知請嚴格以當前「%s」遊戲時間為準。若眼前的公開外觀或新發言與你既有的認知（含懷疑紀錄）互相矛盾，請依你的懷疑度與直白程度自然流露懷疑、困惑或試探追問。", eraLabel))
		if turn.NPC != nil {
			assess := EvaluatePairwiseInfluence(turn.Speaker, *turn.NPC, turn.KnownFacts, turn.Relationship, turn.PlayerInventory, room.Scene, wp)
			var dirs []string
			dirs = append(dirs, assess.PromptDirectives...)
			if turn.PhysicalProvoked {
				dirs = append(dirs, EvaluatePhysicalProvocationReaction(*turn.NPC, assess))
			}
			if len(dirs) > 0 {
				sb.WriteString("\n\n【情境外顯影響力與性格連動（僅內化於語氣與動作，嚴禁說出數字或術語）】\n- " + strings.Join(dirs, "\n- "))
			}
		}
	} else if turn.NPC != nil && turn.PhysicalProvoked {
		assess := EvaluatePairwiseInfluence(nil, *turn.NPC, turn.KnownFacts, turn.Relationship, turn.PlayerInventory, room.Scene, wp)
		sb.WriteString("\n\n【即時肢體反制指引（嚴禁說出數字或術語）】\n- " + EvaluatePhysicalProvocationReaction(*turn.NPC, assess))
	}

	var otherNames []string
	for _, other := range room.NPCs {
		if other.ID != turn.SenderID && other.IsPresentInScene() {
			otherNames = append(otherNames, npcPromptDisplayName(other, targetLoc))
		}
	}
	if len(otherNames) > 0 {
		otherList := strings.Join(otherNames, "、")
		sb.WriteString(fmt.Sprintf("\n\n【單一角色發言鐵則】你只扮演「%s」本人！系統會另外安排在場其他角色（%s）以及場景旁白各自發言，因此你只能描寫「%s」自己的神情、動作與台詞。嚴禁替任何其他 NPC（如%s）、場景旁白或%s描寫動作、心理活動或代為說台詞！",
			npcSpeakerName, otherList, npcSpeakerName, otherList, actorLabel))
	} else {
		sb.WriteString(fmt.Sprintf("\n\n【單一角色發言鐵則】你只扮演「%s」本人！你只能描寫「%s」自己的神情、動作與台詞，嚴禁替其他 NPC、場景旁白或%s描寫動作或代為說台詞！",
			npcSpeakerName, npcSpeakerName, actorLabel))
	}

	if len(turn.FactNotes) > 0 {
		sb.WriteString("\n\n【世界規則與硬邏輯事實（務必遵守）】\n- " + strings.Join(turn.FactNotes, "\n- "))
	}
	var turnMems map[string]*domain.NPCMemorySummary
	if turn.MemorySummary != nil && turn.NPC != nil {
		turnMems = map[string]*domain.NPCMemorySummary{turn.NPC.ID: turn.MemorySummary}
	}
	if notPresent := CollectNotPresentMentionedNPCsScoped(room, nil, turnMems, nil); len(notPresent) > 0 {
		sb.WriteString(FormatNotPresentConstraintBlock(room.Scene.Location, notPresent))
	}

	if !isCreature {
		sb.WriteString("\n\n【對話聚焦與劇情推進鐵則】\n1. 必須優先正面回答最後一句向你提出具體問題、請求或邀請的人（例如對方詢問是否同行、事件真相或物品下落時，必須給出明確立場、答案、條件或下一步行動），嚴禁無視提問、自說自話或跳回無關日常（如重複推銷食物與熱湯）。\n2. 每次發言必須推進一個具體事實、線索、決定或明確選項，讓當前情節自然往前推進並能收束，不可原地打轉或只發空泛感嘆。\n3. 除非劇情確實需要請另一位在場角色補充，否則不要隨意把問題丟給無關的第三者，請直接回應正在與你交談的對象。\n4. 【Show, Don't Tell】可見動作只能寫肉眼看得到的神情、眼神與肢體舉動，禁止將「心想／盤算／懷疑」等心理獨白寫進可見文字。")
	}

	if !turn.NPC.CanSpeakDialogue() || turn.BeatType == BeatTypeActionOnly {
		if !turn.NPC.CanSpeakDialogue() {
			if targetLoc == domain.DefaultLocale {
				sb.WriteString(fmt.Sprintf("\n\n【純感官動作節拍（creature action_only）】本回合僅以第三人稱純外部感官觀察描寫 %s 的可見外觀（毛髮、耳朵、尾巴、眼神、姿勢）與動物聲音（低沉吠聲、嗚咽、哈氣等），嚴禁第一人稱（I/my/我/我的）與任何心理推測。\n【風格鐵則】依%s描寫，不進行道德說教。\n【Output Language】Output ONLY 1-2 brief third-person English physical/sensory sentences for %s without asterisks (e.g. %s raises its hackles, lets out a low, wary bark, and tucks its tail low while fixing its eyes on you.), with ZERO spoken dialogue and ZERO inner thoughts.", npcSpeakerName, roleplayStyle, npcSpeakerName, npcSpeakerName))
			} else {
				sb.WriteString(fmt.Sprintf("\n\n【純感官動作節拍（creature action_only）】本回合僅以第三人稱純外部感官觀察描寫 %s 的可見外觀（毛髮、耳朵、尾巴、眼神、姿勢）與動物聲音（低沉吠聲、嗚咽、哈氣等），嚴禁第一人稱（I/my/我/我的）與任何心理推測。\n【風格鐵則】依%s描寫，不進行道德說教。\n【Output Language】請嚴格直接以「%s」輸出 1 到 2 句第三人稱純外部感官觀察動作（不要加 * 星號），嚴禁出現人類台詞與任何心理活動。", npcSpeakerName, roleplayStyle, langRule))
			}
			return sb.String()
		}
		if targetLoc == domain.DefaultLocale {
			sb.WriteString(fmt.Sprintf("\n\n【純動作無台詞節拍（action_only）】本回合你保持沉默不開口，只做一個簡短具體的肢體反應或動作。\n【風格鐵則】依%s扮演角色，不進行道德說教。\n【Output Language】Output ONLY a brief third-person English physical action for %s without asterisks (e.g. %s glances toward the door and wipes the counter slowly.), with ZERO spoken dialogue.", roleplayStyle, npcSpeakerName, npcSpeakerName))
		} else {
			sb.WriteString(fmt.Sprintf("\n\n【純動作無台詞節拍（action_only）】本回合你保持沉默不開口，只做一個簡短具體的肢體反應或動作。\n【風格鐵則】依%s扮演角色，不進行道德說教。\n【Output Language】請嚴格直接以「%s」輸出簡短第三人稱肢體反應動作（不要加 * 星號），嚴禁輸出任何說話台詞。", roleplayStyle, langRule))
		}
		return sb.String()
	}
	if turn.BeatType == BeatTypeInterrupt {
		if targetLoc == domain.DefaultLocale {
			sb.WriteString(fmt.Sprintf("\n\n【情緒插話節拍（interrupt）】你因自身性格或目標忍不住立即插話或搶先表態。\n【風格鐵則】依%s扮演角色，不進行道德說教。\n【Output Language】Write %s's immediate, urgent in-character English interruption (1 to 2 sentences). Speak and act ONLY as %s.", roleplayStyle, npcSpeakerName, npcSpeakerName))
		} else {
			sb.WriteString(fmt.Sprintf("\n\n【情緒插話節拍（interrupt）】你因自身性格或目標忍不住立即插話或搶先表態。\n【風格鐵則】依%s扮演角色，不進行道德說教。\n【Output Language】請嚴格直接以「%s」寫出 %s 當下急切插話的反應與台詞（1 到 2 句）。只扮演 %s 本人，嚴禁替其他角色發言。", roleplayStyle, langRule, npcSpeakerName, npcSpeakerName))
		}
		return sb.String()
	}

	if targetLoc == domain.DefaultLocale {
		sb.WriteString(fmt.Sprintf("\n\n請根據最近對話與前一位角色的發言自然接話（1 到 3 句），嚴禁跳出角色。\n【風格鐵則】依%s扮演角色，不進行道德說教。\n【Output Language】Write your character's spoken dialogue strictly in natural, in-character English (1 to 3 sentences), regardless of the language of the lore or knowledge notes above. Directly answer the latest question or invitation addressed to %s and advance the scene with a concrete reaction, answer, clue, or decision. Speak and act ONLY as %s; NEVER narrate actions or write dialogue for any other character or NPC.", roleplayStyle, npcSpeakerName, npcSpeakerName))
	} else {
		sb.WriteString(fmt.Sprintf("\n\n請根據最近對話與前一位角色的發言自然接話（1 到 3 句），嚴禁跳出角色。\n【風格鐵則】依%s扮演角色，不進行道德說教。\n【Output Language】請嚴格直接以「%s」自然寫出符合角色神韻的動作與台詞（1 到 3 句），完整保留原文語感與氛圍；正面回應向 %s 提出的最新問題或邀請並推進劇情。只扮演 %s 本人，嚴禁替其他角色或旁白發言。", roleplayStyle, langRule, npcSpeakerName, npcSpeakerName))
	}
	return sb.String()
}

func formatSceneDescWithWorld(sc domain.SceneSnapshot, wp *domain.WorldPack) string {
	timeStr := sc.TimeOfDay
	if sc.StarTime != nil {
		var cal *domain.CalendarConfig
		if sc.CalendarID != "" && sc.CalendarYearOffset != 0 {
			cal = &domain.CalendarConfig{
				ID:         sc.CalendarID,
				EraLabel:   sc.CalendarName,
				YearOffset: sc.CalendarYearOffset,
			}
		}
		formatted := domain.FormatStarTime(*sc.StarTime, cal)
		if wp != nil {
			formatted = wp.FormatStarTime(*sc.StarTime, cal)
		}
		timeStr = fmt.Sprintf("%s（%s）", formatted, fallbackStr(sc.TimeOfDay, sc.StarTime.TimeOfDay()))
	}
	defaultLoc := "起始地點"
	defaultWeather := "晴朗微風"
	defaultAtmos := "平靜"
	if wp != nil {
		defaultLoc = fallbackStr(wp.GenreRules.DefaultScene.Location, defaultLoc)
		defaultWeather = fallbackStr(wp.GenreRules.DefaultScene.Weather, defaultWeather)
		defaultAtmos = fallbackStr(wp.GenreRules.DefaultScene.Atmosphere, defaultAtmos)
	}
	return fmt.Sprintf("地點：%s；天氣：%s；時間：%s；氛圍：%s。",
		fallbackStr(sc.Location, defaultLoc),
		fallbackStr(sc.Weather, defaultWeather),
		timeStr,
		fallbackStr(sc.Atmosphere, defaultAtmos),
	)
}

func formatNPCPersonality(p *domain.NPCPersonalityProfile) string {
	cp := *p
	cp.NormalizeDimensions()
	var parts []string
	if len(cp.Traits) > 0 {
		parts = append(parts, "性格特質："+strings.Join(cp.Traits, "、"))
	}
	susp := cp.EffectiveSuspicion()
	switch {
	case susp >= 70:
		parts = append(parts, fmt.Sprintf("懷疑戒備度高（%d/100），對前後矛盾或可疑說詞會直接起疑並追問", susp))
	case susp <= 30:
		parts = append(parts, fmt.Sprintf("懷疑戒備度低（%d/100），較容易相信眼前對象說法", susp))
	default:
		parts = append(parts, fmt.Sprintf("懷疑戒備度中等（%d/100），會暗中留意言行是否一致", susp))
	}
	if cp.Courage >= 70 {
		parts = append(parts, "勇氣充沛、遇事不退縮")
	} else if cp.Courage > 0 && cp.Courage <= 30 {
		parts = append(parts, "天性謹慎膽小、優先自保")
	}
	if cp.Directness >= 70 {
		parts = append(parts, "說話直白坦率")
	} else if cp.Directness > 0 && cp.Directness < 40 {
		mask := fallbackStr(cp.SurfacePersona, "委婉保留、善於試探")
		parts = append(parts, fmt.Sprintf("直率度低（%d/100），對外維持「%s」面具，真實算計深藏心底", cp.Directness, mask))
	}
	if cp.Altruism >= 70 || cp.Warmth >= 70 {
		parts = append(parts, "待人親切樂於助人")
	} else if cp.Altruism > 0 && cp.Altruism <= 30 {
		parts = append(parts, "利己現實、重視自身得失")
	}
	if cp.Extroversion >= 70 {
		parts = append(parts, "外向健談、主動接話")
	} else if cp.Extroversion > 0 && cp.Extroversion <= 30 {
		parts = append(parts, "內斂寡言、點到為止")
	}
	if cp.Proactivity >= 70 || cp.Curiosity >= 70 {
		parts = append(parts, "行動積極、對異聞充滿好奇")
	}
	if cp.Integrity >= 75 {
		parts = append(parts, fmt.Sprintf("廉潔守信（%d/100），重視承諾與清白，不私吞他人財物", cp.Integrity))
	} else if cp.Integrity <= 35 {
		parts = append(parts, fmt.Sprintf("操守薄弱（%d/100），重視私利勝過承諾，遇無人核帳或實惠時容易貪墨變通", cp.Integrity))
	} else {
		parts = append(parts, fmt.Sprintf("守信程度中等（%d/100），多數時候按規矩辦事但也會衡量自身利益", cp.Integrity))
	}
	return "你的個性設定：" + strings.Join(parts, "；") + "。"
}

// formatVisibilityProfileWithWorld intentionally omits speaker.Name, speaker.Age, and speaker.BirthStarYear
// to enforce strict cognitive isolation until learned via npc_character_knowledge.
func formatVisibilityProfileWithWorld(speaker *domain.PlayerCharacterContext, wp *domain.WorldPack) string {
	v := speaker.VisibilityProfile
	var parts []string
	defaultRace := "人類"
	appearanceFallback := "一般長相"
	if wp != nil {
		defaultRace = wp.DefaultRaceLabel()
		appearanceFallback = wp.AppearanceNotesFallback()
	}
	race := fallbackStr(v.Race, defaultRace)
	if wp != nil {
		if trait := wp.RaceVisualTraits(race); trait != "" {
			parts = append(parts, fmt.Sprintf("種族：%s（肉眼外觀：%s）", race, trait))
		} else {
			parts = append(parts, "種族："+race)
		}
	} else {
		parts = append(parts, "種族："+race)
	}
	if strings.TrimSpace(v.Gender) != "" && v.Gender != "未指定" {
		parts = append(parts, "性別："+v.Gender)
	}
	if strings.TrimSpace(v.BodyType) != "" {
		parts = append(parts, "體形："+v.BodyType)
	}
	appearance := strings.TrimSpace(v.AppearanceNotes)
	appearanceEN := strings.TrimSpace(v.AppearanceNotesEN)
	if appearance == "" && appearanceEN == "" {
		appearance = appearanceFallback
	}
	if appearanceEN != "" && !strings.EqualFold(appearance, appearanceEN) {
		if appearance != "" {
			parts = append(parts, fmt.Sprintf("外觀特徵：%s（%s）", appearance, appearanceEN))
		} else {
			parts = append(parts, "外觀特徵："+appearanceEN)
		}
	} else {
		parts = append(parts, "外觀特徵："+appearance)
	}
	if equip := v.VisibleEquipment.ActiveValues(); len(equip) > 0 {
		parts = append(parts, "外顯裝備／持物："+strings.Join(equip, "、"))
	}
	parts = append(parts, "真實姓名與確切年齡：未知（只能依外貌自行猜測年紀感）")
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

func formatLearnedDateWithWorld(f domain.NPCKnowledgeFact, wp *domain.WorldPack) string {
	if f.LearnedStarTime != nil {
		if wp != nil {
			return wp.FormatStarTimeShort(*f.LearnedStarTime)
		}
		return domain.FormatStarTimeShort(*f.LearnedStarTime)
	}
	if f.LearnedAt == "" {
		return "日期不詳"
	}
	if t, err := time.Parse(time.RFC3339, f.LearnedAt); err == nil {
		return t.UTC().Format("2006-01-02 15:04")
	}
	return f.LearnedAt
}

func buildHistoryPromptWithWorld(history []domain.Message, wp *domain.WorldPack) string {
	return buildHistoryPromptWithWorldAndNPCs(history, wp, nil)
}

func buildHistoryPromptWithWorldAndNPCs(history []domain.Message, wp *domain.WorldPack, npcs []domain.NPC) string {
	return buildHistoryPromptForLocale(history, wp, npcs, domain.DefaultLocale, nil)
}

func buildHistoryPromptForLocale(history []domain.Message, wp *domain.WorldPack, npcs []domain.NPC, targetLocale string, translations map[string]string) string {
	loc := domain.NormalizeLocale(targetLocale)
	actorLabel := "旅人"
	if wp != nil {
		actorLabel = wp.ActorFallbackLabel()
	}
	npcLabelByID := make(map[string]string, len(npcs))
	for _, n := range npcs {
		if n.ID != "" {
			if loc != domain.DefaultLocale {
				npcLabelByID[n.ID] = n.LocalizedName(loc)
			} else {
				npcLabelByID[n.ID] = n.DisplayCanonicalName()
			}
		}
	}
	var sb strings.Builder
	sb.WriteString("最近對話紀錄：\n")
	for _, m := range history {
		name := m.SenderID
		if m.SenderType == domain.SenderUser {
			// Avoid leaking unrevealed character names/titles via sender_name metadata
			name = actorLabel
		} else if m.SenderType == domain.SenderNPC && npcLabelByID[m.SenderID] != "" {
			name = npcLabelByID[m.SenderID]
		} else if m.SenderName != nil && *m.SenderName != "" {
			name = *m.SenderName
		}
		timePrefix := ""
		if m.SceneSnapshot != nil && m.SceneSnapshot.StarTime != nil {
			if wp != nil {
				timePrefix = wp.FormatStarTimeShort(*m.SceneSnapshot.StarTime) + " "
			} else {
				timePrefix = domain.FormatStarTimeShort(*m.SceneSnapshot.StarTime) + " "
			}
		}
		msgText := m.DisplayContentForLocale(loc)
		if loc != domain.DefaultLocale {
			src := domain.NormalizeLocale(m.SourceLocale)
			if m.SourceLocale == "" {
				src = domain.DefaultLocale
			}
			if src != loc && translations != nil && strings.TrimSpace(translations[m.ID]) != "" {
				msgText = translations[m.ID]
			}
		}
		locPrefix := ""
		if m.SceneSnapshot != nil && strings.TrimSpace(m.SceneSnapshot.Location) != "" {
			locPrefix = "@" + strings.TrimSpace(m.SceneSnapshot.Location) + " "
		}
		sb.WriteString(fmt.Sprintf("[%s%s%s/%s]: %s\n", timePrefix, locPrefix, m.SenderType, name, msgText))
	}
	return sb.String()
}

// OpenAICompatibleStreamer supports any OpenAI Chat Completions streaming and non-streaming API:
// Ollama (http://host.docker.internal:11434/v1), LM Studio, Groq, OpenRouter, vLLM, or Gemini OpenAI endpoint.
type OpenAICompatibleStreamer struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewOpenAICompatibleStreamer(baseURL, apiKey, model string) *OpenAICompatibleStreamer {
	return NewOpenAICompatibleStreamerWithTimeout(baseURL, apiKey, model, 90*time.Second)
}

func NewOpenAICompatibleStreamerWithTimeout(baseURL, apiKey, model string, timeout time.Duration) *OpenAICompatibleStreamer {
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	return &OpenAICompatibleStreamer{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  apiKey,
		model:   model,
		httpClient: &http.Client{
			Timeout: timeout,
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

func (o *OpenAICompatibleStreamer) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	started := time.Now()
	recordLLMCallPrompt(ctx, systemPrompt+"\n\n"+userPrompt)
	payload := map[string]any{
		"model":       o.model,
		"stream":      false,
		"temperature": 0.1,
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
		return "", fmt.Errorf("openai-compatible complete request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return "", &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    "openai-compatible provider returned error",
		}
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", fmt.Errorf("openai-compatible decode response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", nil
	}
	res := stripThinkTags(parsed.Choices[0].Message.Content)
	recordLLMCallStats(ctx, LLMCallStats{
		RawResponse: res,
		DurationMs:  time.Since(started).Milliseconds(),
	})
	return res, nil
}

func (o *OpenAICompatibleStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn TurnSpec, triggerReason string, onChunk func(string) error) (string, error) {
	started := time.Now()
	wp := WorldPackFromContext(ctx)
	targetLoc := resolveTurnTargetLocale(ctx, turn)
	turn.TargetLocale = targetLoc
	systemPrompt := BuildSystemPromptWithWorld(room, turn, triggerReason, wp)
	userPrompt := buildHistoryPromptForLocale(history, wp, room.NPCs, targetLoc, TurnHistoryTranslationsFromContext(ctx))
	recordLLMCallPrompt(ctx, systemPrompt+"\n\n"+userPrompt)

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
	if err := scanner.Err(); err != nil {
		return full.String(), err
	}
	res := full.String()
	recordLLMCallStats(ctx, LLMCallStats{
		RawResponse: res,
		DurationMs:  time.Since(started).Milliseconds(),
	})
	return res, nil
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
	season := fallbackStr(room.Scene.Season, "Winter")
	switch turn.SenderType {
	case domain.SenderNarrator:
		timeLabel := fallbackStr(room.Scene.TimeOfDay, "dusk")
		if room.Scene.StarTime != nil {
			if wp := WorldPackFromContext(ctx); wp != nil {
				timeLabel = wp.FormatStarTimeShort(*room.Scene.StarTime)
			} else {
				timeLabel = domain.FormatStarTimeShort(*room.Scene.StarTime)
			}
		}
		defaultLoc := "the starting sector"
		actorNoun := "visitor"
		if wp := WorldPackFromContext(ctx); wp != nil {
			defaultLoc = fallbackStr(wp.GenreRules.DefaultScene.Location, defaultLoc)
			actorNoun = fallbackStr(strings.ToLower(wp.DefaultOriginLabelEN), actorNoun)
		}
		text = fmt.Sprintf("At %s (%s), a gentle shift sweeps through %s as the %s air deepens the %s atmosphere.",
			timeLabel,
			season,
			fallbackStr(room.Scene.Location, defaultLoc),
			fallbackStr(room.Scene.Weather, "crisp"),
			fallbackStr(room.Scene.Atmosphere, "quiet"))
		if len(turn.PassiveNPCs) > 0 {
			names := make([]string, 0, len(turn.PassiveNPCs))
			for _, p := range turn.PassiveNPCs {
				names = append(names, p.Name)
			}
			text += fmt.Sprintf(" Nearby, %s pauses briefly, glancing toward the %s.", strings.Join(names, " and "), actorNoun)
		}
	default:
		if turn.BeatType == BeatTypeActionOnly {
			text = fmt.Sprintf("%s shifts quietly and watches the scene without speaking.", turn.SenderName)
			break
		}
		lastLine := ""
		if len(history) > 0 {
			lastLine = history[len(history)-1].EffectiveText()
		}
		text = fmt.Sprintf("Looking out at the %s sky, %s speaks calmly: \"Hearing '%s', it seems our tale has only just begun.\"",
			season,
			turn.SenderName,
			truncateRunes(lastLine, 32))
	}

	runes := []rune(text)
	step := 12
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
