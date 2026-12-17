package director

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/azurlanebob/go-chat/internal/domain"
)

type SpawnedNPCSpec struct {
	Name              string   `json:"name"`
	Race              string   `json:"race"`
	RPGClass          string   `json:"rpg_class"`
	AppearanceSummary string   `json:"appearance_summary"`
	AppearanceSeedEN  string   `json:"appearance_seed_en"`
	PersonaPrompt     string   `json:"persona_prompt"`
	SpeakingStyle     string   `json:"speaking_style"`
	LifeGoal          string   `json:"life_goal"`
	SuspicionLevel    int      `json:"suspicion_level"`
	Traits            []string `json:"traits"`
}

type SceneTransitionDelta struct {
	IsTransition       bool             `json:"is_transition"`
	Reason             string           `json:"reason"`
	Location           string           `json:"location"`
	Weather            string           `json:"weather"`
	TimeOfDay          string           `json:"time_of_day"`
	Atmosphere         string           `json:"atmosphere"`
	EngagedNPCNames    []string         `json:"engaged_npc_names"`
	RespondingNPCNames []string         `json:"responding_npc_names"`
	SpawnedNPCs        []SpawnedNPCSpec `json:"spawned_npcs"`
}

var (
	sceneActionClues = []string{
		"離開", "走出", "走進", "踏入", "踏進", "前往", "出發", "抵達", "來到", "回到", "返回",
		"穿過", "來到", "到達", "走到", "跑向", "奔向", "趕往", "搬到", "遷往", "推開", "跨過",
		"進到", "進入", "走上", "走下", "登上", "潛入", "走過去", "走向", "去了", "請你喝", "請她喝", "請他喝",
		"細雨", "大雨", "暴雨", "雷雨", "下雨", "落雨", "起霧", "大霧", "迷霧", "濃霧",
		"下雪", "暴雪", "飄雪", "放晴", "烏雲", "狂風", "寒風", "微風",
		"清晨", "黎明", "天亮", "正午", "中午", "黃昏", "傍晚", "入夜", "深夜", "夜晚", "半夜",
		"營火", "火光", "氣氛", "氛圍", "寂靜", "陰森", "騷動",
		"注意到", "看見", "看到", "看了看", "周圍", "遇見", "遇到", "發現", "出現", "迎面", "身旁", "面前",
		"角落", "有一桌", "有一個", "有一位", "有一名", "女精靈", "男精靈", "精靈", "矮人",
		"打招呼", "打聲招呼", "搭話", "等待回應", "哈囉", "嗨", "你好", "您好", "說話", "聊聊", "談談",
		"吟遊詩人", "鐵匠", "商人", "守衛", "衛兵", "法師", "牧師", "盜賊",
		"leave", "walk into", "step into", "enter", "head to", "arrive", "return to",
		"walked over", "went to", "approached", "looked around", "spotted", "noticed", "saw",
		"there is", "there are", "corner", "table", "sitting", "drinking", "dining",
		"greet", "say hello", "talk to", "speak to", "blacksmith", "bard",
		"elf", "dwarf", "stranger", "someone", "woman", "man", "bartender", "merchant", "guard",
		"rain", "drizzle", "thunderstorm", "snow", "fog", "mist", "campfire", "dawn", "dusk", "midnight",
	}

	hearsayOrHypotheticalPrefixes = []string{
		"聽說", "據說", "傳聞", "傳說", "聽講", "如果", "假設", "要是", "假如", "萬一",
		"what if", "i heard", "rumor has it",
	}

	proposalOnlyMarkers = []string{
		"好嗎", "好不好", "可以嗎", "行嗎", "要不要", "想不想", "不如明天", "明天去", "明天我們去", "改天去",
	}

	settledActionOverrides = []string{
		"走吧", "出發吧", "動身吧", "推開", "起身離開", "走進", "踏入", "踏進", "抵達", "來到", "回到",
		"看了看", "注意到", "看見", "看到", "遇見", "遇到", "發現", "有一桌", "有一個", "有一位", "有一名",
		"去了", "走過去", "走向", "打招呼", "打聲招呼", "搭話",
		"哈囉", "嗨", "你好", "您好", "說話", "聊聊", "談談", "女精靈", "男精靈",
		"looked around", "spotted", "noticed", "walked over", "approached", "greet", "say hello",
	}

	outOfWorldKeywords = []string{
		"機器人", "機械人", "賽博", "手機", "電腦", "駭客", "外星人", "太空船", "宇宙飛船",
		"雷射槍", "衝鋒槍", "手槍", "汽車", "飛機", "電視", "網路", "程式",
		"robot", "cyborg", "smartphone", "computer", "spaceship", "laser gun", "alien",
	}

	reMoveToLocation = regexp.MustCompile(`(?:走進|踏入|踏進|進入|進到|來到|抵達|到達|回到|返回|前往|走上|走到)\s*[「『"']?([\p{Han}A-Za-z0-9・]{2,18})[」』"']?`)
	reLeaveLocation  = regexp.MustCompile(`(?:離開|走出)\s*[「『"']?([\p{Han}A-Za-z0-9・]{2,14})[」』"']?`)
	reNoticeNPC      = regexp.MustCompile(`(?:注意到|看見|看到|遇見|遇到|發現)(?:了)?(?:有)?(?:幾位|一群|一位|一名|一個|兩位)?([\p{Han}]{2,12})`)
	reAddressNPC     = regexp.MustCompile(`(?:對|向|跟|與|和|朝|請|問|給|去了|哈囉[,，\s]*|嗨[,，\s]*|嘿[,，\s]*|你好[,，\s]*|您好[,，\s]*|喂[,，\s]*|找)(?:那位|那個|角落的|吧台旁的|一位|一名)?(女精靈|男精靈|年輕的?農夫|精靈|矮人|獸人|龍裔|吟遊詩人|神秘旅人|鐵匠|商人|守衛|衛兵)`)
	reAddressNPCEng  = regexp.MustCompile(`(?i)\b(?:greet|hello|hi|hey|talk to|speak to|approach(?:ed)?|noticed|saw|spotted)\s+(?:the\s+|a\s+)?(female elf|male elf|elf|dwarf|orc|dragonborn|bard|blacksmith|merchant|guard|stranger)\b`)
)

// IsSpeculativeOrHearsay reports whether text is purely hypothetical, hearsay, or an unconfirmed proposal.
func IsSpeculativeOrHearsay(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return true
	}
	lower := strings.ToLower(trimmed)

	hasOverride := false
	for _, ov := range settledActionOverrides {
		if strings.Contains(lower, ov) {
			hasOverride = true
			break
		}
	}

	for _, prefix := range hearsayOrHypotheticalPrefixes {
		if strings.HasPrefix(lower, prefix) && !hasOverride {
			return true
		}
		if strings.Contains(lower, prefix) && !hasOverride {
			return true
		}
	}

	if !hasOverride {
		for _, prop := range proposalOnlyMarkers {
			if strings.Contains(lower, prop) {
				return true
			}
		}
		if (strings.HasSuffix(trimmed, "嗎？") || strings.HasSuffix(trimmed, "嗎?") || strings.HasSuffix(trimmed, "嗎")) &&
			!strings.Contains(trimmed, "走吧") {
			return true
		}
	}
	return false
}

// ShouldEvaluateSceneTransition applies a zero-cost pre-filter so ordinary tavern chat
// skips extra LLM calls, while movement/weather/time/atmosphere/new-NPC clues proceed.
func ShouldEvaluateSceneTransition(content string, hasPassiveNPCs bool) bool {
	cleaned := strings.TrimSpace(content)
	cleaned = strings.Trim(cleaned, "！!？?。.~～、，, ")
	if cleaned == "" || utf8.RuneCountInString(cleaned) < 4 {
		return false
	}
	lower := strings.ToLower(cleaned)
	if trivialGreetings[lower] {
		return false
	}
	if IsSpeculativeOrHearsay(content) {
		return false
	}
	for _, clue := range sceneActionClues {
		if strings.Contains(lower, clue) {
			return true
		}
	}
	if hasPassiveNPCs {
		return true
	}
	return false
}

func BuildSceneTransitionPrompts(
	rc domain.RoomContext,
	history []domain.Message,
	latestContent string,
) (string, string) {
	systemPrompt := `你是中世紀劍與魔法 RPG「Storing」的場景導演與在場人物判定引擎。
請閱讀「當前場景快照」、「在場與駐留 NPC 名單」、「最近對話」與「本輪玩家最新發言」，判斷是否發生了實際的場景變化、玩家主動與未互動 NPC 搭話，或故事中明確登場了新 NPC。

【嚴格判定規則】
1. 嚴格區分「提議／計畫／假設／轉述」（例如「明天我們去森林好嗎？」「聽說森林常起霧」「如果下雨的話」）與「實際行動／定案轉場」（例如「走吧，我們推開酒館大門走進雨夜的森林」「大家在營火旁聊到深夜了」）。
   - 若僅是提議、疑問、假設或轉述，is_transition 必須為 false，location/weather/time_of_day/atmosphere 全部留空！
2. 只有在實際發生移動、天候變化、時辰推進或氛圍劇變時才設 is_transition = true，並只填入「實際改變」的欄位，未改變的欄位請留空字串 ""。
3. time_of_day 僅允許使用：「清晨」、「正午」、「黃昏」、「深夜」或 ""。
4. 動態建立新 NPC（spawned_npcs）：
   - 無論是否切換地點，只要玩家在敘事中明確描述場景內出現或遇見尚未列於「目前在場與相關 NPC」的新人物或其外顯特徵（例如「我到了新農場，注意到有幾位年輕的農夫」、或同一酒館內「角落有一個看似女精靈在用餐」「有一桌矮人在喝酒」），都應建立新 NPC 填入 spawned_npcs！
   - **重要補建規則**：即使某位人物（例如「女精靈」、「矮人」、「鐵匠」等）在前幾輪「最近對話」中已經被提及過、但尚未列於「目前在場與相關 NPC」名單中，只要本輪玩家對其打招呼、搭話、互動或等待回應（例如「我對女精靈打聲招呼並等待他的回應」），都**必須**立即為其建立 spawned_npcs（不可遺漏），並將其名稱填入 engaged_npc_names！
   - **複數群體描述預設建立 1 位代表性 NPC**（例如「幾位年輕的農夫」或「一群矮人」➔ 只建 1 位代表 NPC，並在 persona_prompt 註記其與同伴一同活動），唯有玩家明確分別描寫不同個體（例如同時單獨描寫「角落的女精靈」與「那桌矮人」）時才各自建檔。
   - 必須嚴格遵守中世紀劍與魔法世界觀（拒絕現代科技、科幻詞彙），且不可預先填入玩家秘密姓名、年齡或隱藏能力。
   - 若名單中已有相同或可對應的既有 NPC，不可重複建立。
5. engaged_npc_names：若玩家本輪發言明確向目前未互動（passive）的現場 NPC 或剛登場的新 NPC 主動搭話、走過去遞東西、問候或互動（例如「去了女精靈。小姐一個人嗎？這杯熱紅茶請你喝」或「我對女精靈打聲招呼並等待他的回應」或「哈囉女精靈，妳能跟我說話嗎？」），請將該 NPC 名稱填入 engaged_npc_names；若玩家只是「注意到／看了看」或僅向其他人（如向老闆娘）打聽對方而尚未直接與對方交談，則不要填入（讓旁白帶過即可）。
6. responding_npc_names：從「目前在場與相關 NPC」或本輪新互動/新登場的 NPC 中，挑選本輪「真正需要開口回應」的 NPC 名稱（0 到 2 位）。不要每輪都讓所有在場 NPC 強制講話！若玩家只對特定對象說話（例如只跟女精靈或只跟老闆娘說話），只需填入該對象；若玩家一般發言，依語境挑 0 到 1 位最合適的 NPC 回應即可；若純屬旁白觀察且無 NPC 須插話，可留空 []。
7. 只輸出純 JSON，不要附加 Markdown 或多餘文字：
{
  "is_transition": false,
  "reason": "簡短敘事轉場說明（繁體中文，不含工程術語）",
  "location": "",
  "weather": "",
  "time_of_day": "",
  "atmosphere": "",
  "engaged_npc_names": [],
  "responding_npc_names": [],
  "spawned_npcs": [
    {
      "name": "稱呼（例：年輕的農夫）",
      "race": "人類",
      "rpg_class": "農夫",
      "appearance_summary": "肉眼可見外觀簡述",
      "appearance_seed_en": "Strictly visible English physical traits for portrait consistency (e.g. youthful human male farmer, weathered tan skin, short brown hair, woven straw hat, simple linen tunic; NO hidden class, age number, or secret)",
      "persona_prompt": "角色背景與當下情境",
      "speaking_style": "說話語氣",
      "life_goal": "短期或人生目標",
      "suspicion_level": 40,
      "traits": ["樸實", "勤勞"]
    }
  ]
}`

	var ub strings.Builder
	ub.WriteString(fmt.Sprintf("【當前場景快照】地點=%s；天氣=%s；時辰=%s；氛圍=%s\n",
		fallbackStr(rc.Scene.Location, "港邊酒館"),
		fallbackStr(rc.Scene.Weather, "晴朗微風"),
		fallbackStr(rc.Scene.TimeOfDay, "黃昏"),
		fallbackStr(rc.Scene.Atmosphere, "溫暖熱鬧"),
	))
	ub.WriteString("【目前在場與相關 NPC】\n")
	for _, npc := range rc.NPCs {
		stateLabel := "離開原地"
		if npc.IsPresentInScene() {
			if npc.IsEngaged {
				stateLabel = "在場互動中"
			} else {
				stateLabel = "在場未搭話(passive)"
			}
		}
		mob := fallbackStr(npc.Mobility, domain.NPCMobilityAnchored)
		ub.WriteString(fmt.Sprintf("- %s（%s, home=%s, %s）\n", npc.Name, mob, fallbackStr(npc.HomeLocation, rc.Scene.Location), stateLabel))
	}

	if len(history) > 0 {
		ub.WriteString("\n【最近對話】\n")
		start := 0
		if len(history) > 6 {
			start = len(history) - 6
		}
		for _, m := range history[start:] {
			ub.WriteString(fmt.Sprintf("[%s]: %s\n", m.SenderType, truncateRunes(m.Content, 120)))
		}
	}
	ub.WriteString(fmt.Sprintf("\n【本輪玩家最新發言】\n%s\n", latestContent))

	return systemPrompt, ub.String()
}

func ParseSceneTransitionDelta(raw string) (*SceneTransitionDelta, error) {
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
	var delta SceneTransitionDelta
	if err := json.Unmarshal([]byte(cleaned), &delta); err != nil {
		return nil, err
	}
	delta.Location = strings.TrimSpace(delta.Location)
	delta.Weather = strings.TrimSpace(delta.Weather)
	delta.TimeOfDay = normalizeTransitionTimeOfDay(delta.TimeOfDay)
	delta.Atmosphere = strings.TrimSpace(delta.Atmosphere)
	delta.Reason = strings.TrimSpace(delta.Reason)
	for i := range delta.EngagedNPCNames {
		delta.EngagedNPCNames[i] = strings.TrimSpace(delta.EngagedNPCNames[i])
	}
	for i := range delta.RespondingNPCNames {
		delta.RespondingNPCNames[i] = strings.TrimSpace(delta.RespondingNPCNames[i])
	}
	return &delta, nil
}

// DetectSceneTransitionHeuristic provides deterministic fallback when no LLMCompleter is attached
// (e.g. StubStreamer dev mode or unit tests without an API key).
func DetectSceneTransitionHeuristic(content string, current domain.RoomContext) *SceneTransitionDelta {
	if IsSpeculativeOrHearsay(content) {
		return &SceneTransitionDelta{IsTransition: false}
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return &SceneTransitionDelta{IsTransition: false}
	}

	delta := &SceneTransitionDelta{}

	// 1. Detect destination location
	if matches := reMoveToLocation.FindAllStringSubmatch(trimmed, -1); len(matches) > 0 {
		last := matches[len(matches)-1]
		cand := cleanLocationCandidate(last[1])
		if cand != "" && !LocationsMatch(cand, current.Scene.Location) {
			delta.Location = cand
			delta.IsTransition = true
		}
	}
	if delta.Location == "" {
		for _, known := range []struct {
			kw  string
			loc string
		}{
			{"迷霧森林", "迷霧森林"},
			{"迷霧精靈林", "迷霧精靈林"},
			{"精靈林", "迷霧精靈林"},
			{"魔法塔", "王都魔法塔"},
			{"港邊酒館", "港邊酒館"},
			{"新農場", "新農場"},
			{"鐵匠鋪", "鐵匠鋪"},
		} {
			if strings.Contains(trimmed, known.kw) && !LocationsMatch(known.loc, current.Scene.Location) {
				// Ensure we're moving/arriving/leaving toward it rather than merely leaving it
				if m := reLeaveLocation.FindStringSubmatch(trimmed); len(m) == 2 && strings.Contains(known.loc, m[1]) {
					continue
				}
				delta.Location = known.loc
				delta.IsTransition = true
				break
			}
		}
	}

	// 2. Detect weather changes
	for _, pair := range []struct {
		kw      string
		weather string
	}{
		{"暴雨", "雷鳴暴雨"},
		{"雷雨", "雷鳴暴雨"},
		{"大雨", "傾盆大雨"},
		{"細雨", "細雨綿綿"},
		{"下雨", "細雨綿綿"},
		{"濃霧", "濃霧瀰漫"},
		{"起霧", "薄霧瀰漫"},
		{"大雪", "大雪紛飛"},
		{"飄雪", "初雪飄落"},
		{"放晴", "晴朗微風"},
	} {
		if strings.Contains(trimmed, pair.kw) && pair.weather != current.Scene.Weather {
			delta.Weather = pair.weather
			delta.IsTransition = true
			break
		}
	}

	// 3. Detect time of day shifts
	for _, pair := range []struct {
		kw  string
		tod string
	}{
		{"深夜", "深夜"},
		{"入夜", "深夜"},
		{"半夜", "深夜"},
		{"清晨", "清晨"},
		{"天亮", "清晨"},
		{"正午", "正午"},
		{"黃昏", "黃昏"},
		{"傍晚", "黃昏"},
	} {
		if strings.Contains(trimmed, pair.kw) && pair.tod != current.Scene.TimeOfDay {
			delta.TimeOfDay = pair.tod
			delta.IsTransition = true
			break
		}
	}

	// 4. Detect atmosphere & dynamic NPC clues
	if strings.Contains(trimmed, "營火") {
		delta.Atmosphere = "營火搖曳、夜色深沉"
		delta.IsTransition = true
	} else if delta.Location != "" || delta.Weather != "" {
		delta.Atmosphere = buildNarrativeAtmosphere(delta.Location, delta.Weather, delta.TimeOfDay)
	}

	if m := reNoticeNPC.FindStringSubmatch(trimmed); len(m) == 2 {
		role := strings.TrimRight(strings.TrimSpace(m[1]), "在旁忙碌")
		if role != "" && utf8.RuneCountInString(role) >= 2 && !isOutOfWorldText(role) {
			loc := fallbackStr(delta.Location, current.Scene.Location)
			spec := buildHeuristicSpawnedNPC(role, loc)
			if findMatchingNPCIndex(current.NPCs, spec.Name, loc, spec.RPGClass) < 0 {
				delta.SpawnedNPCs = append(delta.SpawnedNPCs, spec)
				if hasDialogueAddressCue(trimmed) && !isMereObservationOnly(trimmed) {
					delta.EngagedNPCNames = append(delta.EngagedNPCNames, spec.Name)
				}
			}
		}
	}
	if len(delta.SpawnedNPCs) == 0 {
		role := ""
		if m := reAddressNPC.FindStringSubmatch(trimmed); len(m) == 2 {
			role = strings.TrimSpace(m[1])
		} else if m := reAddressNPCEng.FindStringSubmatch(trimmed); len(m) == 2 {
			role = normalizeEnglishNPCRole(m[1])
		}
		if role != "" && !isOutOfWorldText(role) {
			loc := fallbackStr(delta.Location, current.Scene.Location)
			spec := buildHeuristicSpawnedNPC(role, loc)
			if findMatchingNPCIndex(current.NPCs, spec.Name, loc, spec.RPGClass) < 0 && !hasMatchingRoleInNPCs(current.NPCs, spec) {
				delta.SpawnedNPCs = append(delta.SpawnedNPCs, spec)
				if hasDialogueAddressCue(trimmed) {
					delta.EngagedNPCNames = append(delta.EngagedNPCNames, spec.Name)
				}
			}
		}
	}

	if delta.IsTransition && delta.Reason == "" {
		if delta.Location != "" && delta.Weather != "" {
			delta.Reason = fmt.Sprintf("前往%s（%s）", delta.Location, delta.Weather)
		} else if delta.Location != "" {
			delta.Reason = fmt.Sprintf("移動至%s", delta.Location)
		} else if delta.Weather != "" {
			delta.Reason = fmt.Sprintf("天候轉為%s", delta.Weather)
		} else if delta.TimeOfDay != "" {
			delta.Reason = fmt.Sprintf("時辰進入%s", delta.TimeOfDay)
		} else {
			delta.Reason = "場景氛圍變化"
		}
	}
	return delta
}

func cleanLocationCandidate(raw string) string {
	s := strings.TrimSpace(raw)
	for _, prefix := range []string{"雨夜的", "陰暗的", "陌生的", "那片", "這片", "這座", "那座", "這間", "那間", "這家", "那家", "這處", "那處"} {
		s = strings.TrimPrefix(s, prefix)
	}
	for _, suffix := range []string{"吧", "了", "裡", "中", "內", "旁", "前", "後", "邊", "側"} {
		if utf8.RuneCountInString(s) > 2 {
			s = strings.TrimSuffix(s, suffix)
		}
	}
	s = strings.TrimSpace(s)
	if isOutOfWorldText(s) {
		return ""
	}
	for _, nonLoc := range []string{"櫃台", "櫃檯", "吧台", "吧檯", "座位", "桌子", "餐桌", "窗", "門", "角落", "壁爐", "樓梯", "二樓"} {
		if s == nonLoc || strings.Contains(s, nonLoc) {
			return ""
		}
	}
	return s
}

func buildNarrativeAtmosphere(loc, weather, tod string) string {
	var parts []string
	if loc != "" {
		parts = append(parts, "踏入"+loc)
	}
	if weather != "" {
		parts = append(parts, weather)
	}
	if tod != "" {
		parts = append(parts, tod+"時分")
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "・")
}

func normalizeTransitionTimeOfDay(raw string) string {
	switch strings.TrimSpace(raw) {
	case "清晨", "早上":
		return "清晨"
	case "正午", "中午":
		return "正午"
	case "黃昏", "傍晚":
		return "黃昏"
	case "深夜", "夜晚", "晚上":
		return "深夜"
	default:
		return ""
	}
}

func isOutOfWorldText(text string) bool {
	lower := strings.ToLower(text)
	for _, kw := range outOfWorldKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// LocationsMatch compares two location names loosely (handling partial overlaps like "酒館" vs "港邊酒館").
func LocationsMatch(a, b string) bool {
	na := strings.TrimSpace(a)
	nb := strings.TrimSpace(b)
	if na == "" || nb == "" {
		return false
	}
	if strings.EqualFold(na, nb) {
		return true
	}
	if utf8.RuneCountInString(na) >= 2 && utf8.RuneCountInString(nb) >= 2 {
		if strings.Contains(na, nb) || strings.Contains(nb, na) {
			return true
		}
	}
	return false
}

// ApplySceneTransitionToRoom mutates rc.Scene, rc.LocationHistory, and rc.NPCs (anchored vs companion + dynamic spawning).
// Returns whether the scene snapshot changed, newly spawned NPCs, and whether any NPC roster state changed.
func ApplySceneTransitionToRoom(
	rc *domain.RoomContext,
	delta *SceneTransitionDelta,
	content string,
	starTs int64,
	cal domain.CalendarConfig,
	advanceClock bool,
) (sceneChanged bool, newlySpawned []domain.NPC, npcChanged bool) {
	if rc == nil || delta == nil {
		return false, nil, false
	}

	prevLoc := rc.Scene.Location
	locationChanged := false

	if delta.IsTransition {
		if delta.Location != "" && !LocationsMatch(delta.Location, rc.Scene.Location) {
			rc.Scene.Location = delta.Location
			locationChanged = true
			sceneChanged = true
		}
		if delta.Weather != "" && delta.Weather != rc.Scene.Weather {
			rc.Scene.Weather = delta.Weather
			sceneChanged = true
		}
		if delta.Atmosphere != "" && delta.Atmosphere != rc.Scene.Atmosphere {
			rc.Scene.Atmosphere = delta.Atmosphere
			sceneChanged = true
		}
		if delta.TimeOfDay != "" && delta.TimeOfDay != rc.Scene.TimeOfDay {
			if advanceClock && rc.Scene.StarTime != nil {
				h, m := domain.TimeOfDayToHourMinute(delta.TimeOfDay)
				nextST := rc.Scene.StarTime.AdvanceToTimeOfDay(h, m, false)
				domain.SyncSceneCalendar(&rc.Scene, nextST, cal)
			} else {
				rc.Scene.TimeOfDay = delta.TimeOfDay
			}
			sceneChanged = true
		}
	}

	if locationChanged {
		rc.LocationHistory = appendLocationHistory(rc.LocationHistory, rc.Scene.Location)
		if applyLocationMobilityToNPCs(rc, prevLoc, rc.Scene.Location, delta.EngagedNPCNames) {
			npcChanged = true
		}
	}

	newlySpawnedIDs := make(map[string]bool)
	// Dynamic NPC Spawning (worldview-guarded, deduplicated, strictly cognitively isolated)
	if len(delta.SpawnedNPCs) > 0 {
		targetLoc := fallbackStr(delta.Location, rc.Scene.Location)
		added := 0
		for _, spec := range delta.SpawnedNPCs {
			if added >= 3 {
				break
			}
			name := strings.TrimSpace(spec.Name)
			if name == "" || isOutOfWorldText(name) || isOutOfWorldText(spec.PersonaPrompt) || isOutOfWorldText(spec.AppearanceSummary) {
				continue
			}
			if idx := findMatchingNPCIndex(rc.NPCs, name, targetLoc, spec.RPGClass); idx >= 0 {
				if !rc.NPCs[idx].IsActive {
					rc.NPCs[idx].IsActive = true
					rc.NPCs[idx].Location = targetLoc
					npcChanged = true
				}
				continue
			}

			susp := spec.SuspicionLevel
			if susp <= 0 || susp > 100 {
				susp = 40
			}
			npcID := "npc-dyn-" + strings.ToLower(domain.NewULID())
			newNPC := domain.NPC{
				ID:                      npcID,
				Name:                    name,
				Race:                    fallbackStr(spec.Race, "人類"),
				RPGClass:                fallbackStr(spec.RPGClass, "旅人"),
				PersonaPrompt:           fallbackStr(spec.PersonaPrompt, fmt.Sprintf("在%s活動的%s。", targetLoc, name)),
				SpeakingStyle:           fallbackStr(spec.SpeakingStyle, "自然親切"),
				LifeGoal:                strings.TrimSpace(spec.LifeGoal),
				Mobility:                domain.NPCMobilityAnchored,
				HomeLocation:            targetLoc,
				AppearanceSummary:       fallbackStr(spec.AppearanceSummary, fmt.Sprintf("出現在%s的%s", targetLoc, name)),
				AppearanceSeedPrompt:    strings.TrimSpace(spec.AppearanceSeedEN),
				VisualSeed:              DeriveVisualSeed(npcID),
				IsDynamic:               true,
				SpawnedRoomID:           rc.RoomID,
				Location:                targetLoc,
				IsActive:                true,
				IsEngaged:               isSpawnedNPCEngaged(name, spec, delta.EngagedNPCNames, content),
				Mood:                    "平靜",
				DiscoveredStarTimestamp: starTs,
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: susp,
					Directness:     60,
					Warmth:         60,
					Curiosity:      65,
					Traits:         spec.Traits,
				},
			}
			if newNPC.AppearanceSeedPrompt == "" {
				newNPC.AppearanceSeedPrompt = BuildDefaultAppearanceSeedPrompt(newNPC)
			}
			rc.NPCs = append(rc.NPCs, newNPC)
			newlySpawned = append(newlySpawned, newNPC)
			newlySpawnedIDs[newNPC.ID] = true
			npcChanged = true
			added++
		}
	}

	if markEngagedNPCsExcluding(rc, content, delta.EngagedNPCNames, newlySpawnedIDs) {
		npcChanged = true
	}

	return sceneChanged, newlySpawned, npcChanged
}

func appendLocationHistory(history []string, loc string) []string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return history
	}
	if len(history) > 0 && LocationsMatch(history[len(history)-1], loc) {
		return history
	}
	out := append(append([]string(nil), history...), loc)
	if len(out) > 20 {
		out = out[len(out)-20:]
	}
	return out
}

func applyLocationMobilityToNPCs(rc *domain.RoomContext, prevLoc, nextLoc string, engagedNames []string) bool {
	changed := false
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		mob := fallbackStr(npc.Mobility, domain.NPCMobilityAnchored)
		if mob == domain.NPCMobilityCompanion {
			if !npc.IsActive || npc.Location != nextLoc || !npc.IsEngaged {
				npc.IsActive = true
				npc.Location = nextLoc
				npc.IsEngaged = true
				changed = true
			}
			continue
		}

		home := fallbackStr(npc.HomeLocation, prevLoc)
		if LocationsMatch(home, nextLoc) {
			wasInactive := !npc.IsActive
			npc.IsActive = true
			npc.Location = nextLoc
			if wasInactive {
				// Upon returning to an anchored NPC's home location, narrator introduces them unless directly addressed
				npc.IsEngaged = isNPCNameInList(npc.Name, engagedNames)
			}
			changed = true
		} else if npc.IsActive || npc.IsEngaged {
			npc.IsActive = false
			npc.IsEngaged = false
			changed = true
		}
	}
	return changed
}

func findMatchingNPCIndex(npcs []domain.NPC, name, location, rpgClass string) int {
	normName := strings.TrimSpace(name)
	for i, n := range npcs {
		if strings.EqualFold(strings.TrimSpace(n.Name), normName) {
			return i
		}
		if n.HomeLocation != "" && LocationsMatch(n.HomeLocation, location) {
			if rpgClass != "" && strings.EqualFold(n.RPGClass, rpgClass) && strings.Contains(n.Name, normName) {
				return i
			}
		}
	}
	return -1
}

func isNPCNameInList(npcName string, candidates []string) bool {
	short := shortNPCAlias(npcName)
	for _, c := range candidates {
		cc := strings.TrimSpace(c)
		if cc == "" {
			continue
		}
		if strings.EqualFold(cc, npcName) || (short != "" && strings.Contains(cc, short)) || strings.Contains(npcName, cc) {
			return true
		}
	}
	return false
}

func markEngagedNPCs(rc *domain.RoomContext, content string, llmEngaged []string) bool {
	return markEngagedNPCsExcluding(rc, content, llmEngaged, nil)
}

func markEngagedNPCsExcluding(rc *domain.RoomContext, content string, llmEngaged []string, excludeIDs map[string]bool) bool {
	changed := false
	trimmed := strings.TrimSpace(content)
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if !npc.IsPresentInScene() || npc.IsEngaged || excludeIDs[npc.ID] {
			continue
		}
		if isNPCNameInList(npc.Name, llmEngaged) {
			npc.IsEngaged = true
			changed = true
			continue
		}
		// Direct address check (skip if player merely "noticed" them without talking to them)
		if trimmed != "" && !isMereObservationOnly(trimmed) {
			short := shortNPCAlias(npc.Name)
			if (short != "" && strings.Contains(trimmed, short) && !(short == "精靈" && !strings.Contains(strings.ReplaceAll(trimmed, "半精靈", ""), "精靈"))) ||
				(isNPCAddressedInMessage(*npc, trimmed) && hasDialogueAddressCue(trimmed)) {
				npc.IsEngaged = true
				changed = true
			}
		}
	}
	return changed
}

func isMereObservationOnly(content string) bool {
	hasNotice := strings.Contains(content, "注意到") || strings.Contains(content, "看見") || strings.Contains(content, "看到") || strings.Contains(content, "看了看")
	return hasNotice && !hasDialogueAddressCue(content)
}

func hasDialogueAddressCue(content string) bool {
	lower := strings.ToLower(content)
	for _, cue := range []string{
		"你好", "您好", "哈囉", "嗨", "嘿", "喂", "請問", "向", "對", "問", "搭話", "打招呼", "打聲招呼", "交談", "說話", "聊聊", "談談",
		"請你", "請喝", "去了", "走過去", "走向", "遞", "小姐", "先生", "閣下", "說明", "同行",
		"「", "『", "？", "?", "hello", "hi", "hey", "dear", "greet", "excuse me", "ask", "offer", "approached", "walked over", "talk to", "speak to", "would you", "would like",
	} {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func shortNPCAlias(name string) string {
	alias := strings.TrimSpace(name)
	if idx := strings.LastIndex(alias, "・"); idx >= 0 {
		part := strings.TrimSpace(alias[idx+len("・"):])
		if part != "" {
			alias = part
		}
	}
	for _, prefix := range []string{"角落的", "吧台旁的", "年輕的", "飲酒的", "沉默的", "神秘的"} {
		if strings.HasPrefix(alias, prefix) && utf8.RuneCountInString(alias) > utf8.RuneCountInString(prefix)+1 {
			alias = strings.TrimPrefix(alias, prefix)
		}
	}
	if idx := strings.LastIndex(alias, "的"); idx >= 0 {
		suffix := strings.TrimSpace(alias[idx+len("的"):])
		if utf8.RuneCountInString(suffix) >= 2 {
			alias = suffix
		}
	}
	return strings.TrimSpace(alias)
}

func buildHeuristicSpawnedNPC(role, loc string) SpawnedNPCSpec {
	role = strings.TrimSpace(role)
	race := "人類"
	rpgClass := role
	switch {
	case strings.Contains(role, "半精靈"):
		race = "半精靈"
		rpgClass = "旅人"
	case strings.Contains(role, "精靈"):
		race = "精靈"
		rpgClass = "旅人"
	case strings.Contains(role, "矮人"):
		race = "矮人"
		rpgClass = "旅人"
	case strings.Contains(role, "獸人"):
		race = "獸人"
		rpgClass = "旅人"
	case strings.Contains(role, "龍裔"):
		race = "龍裔"
		rpgClass = "旅人"
	}
	return SpawnedNPCSpec{
		Name:              role,
		Race:              race,
		RPGClass:          rpgClass,
		AppearanceSummary: fmt.Sprintf("出現在%s的%s", loc, role),
		PersonaPrompt:     fmt.Sprintf("在%s活動的%s，依中世紀奇幻世界觀與旅人互動。", loc, role),
		SpeakingStyle:     "自然符合角色性格",
		LifeGoal:          fmt.Sprintf("在%s完成自己的目標", loc),
		SuspicionLevel:    50,
	}
}

func normalizeEnglishNPCRole(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "female elf":
		return "女精靈"
	case "male elf":
		return "男精靈"
	case "elf":
		return "精靈"
	case "dwarf":
		return "矮人"
	case "orc":
		return "獸人"
	case "dragonborn":
		return "龍裔"
	case "bard":
		return "吟遊詩人"
	case "blacksmith":
		return "鐵匠"
	case "merchant":
		return "商人"
	case "guard":
		return "守衛"
	case "stranger":
		return "神秘旅人"
	default:
		return strings.TrimSpace(raw)
	}
}

func npcGenderMismatch(a, b string) bool {
	aFemale := strings.Contains(a, "女")
	aMale := strings.Contains(a, "男")
	bFemale := strings.Contains(b, "女")
	bMale := strings.Contains(b, "男")
	return (aFemale && bMale) || (aMale && bFemale)
}

func hasMatchingRoleInNPCs(npcs []domain.NPC, spec SpawnedNPCSpec) bool {
	for _, n := range npcs {
		if !n.IsPresentInScene() {
			continue
		}
		if npcGenderMismatch(n.Name, spec.Name) {
			continue
		}
		if strings.Contains(n.Name, spec.Name) || strings.Contains(spec.Name, shortNPCAlias(n.Name)) {
			return true
		}
		if spec.Race != "" && spec.Race != "人類" && strings.EqualFold(n.Race, spec.Race) {
			return true
		}
	}
	return false
}

func isDirectlyAddressingNPC(content, name string, spec SpawnedNPCSpec) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	candidates := []string{}
	if short := shortNPCAlias(name); short != "" {
		candidates = append(candidates, short)
	}
	if name != "" && name != shortNPCAlias(name) {
		candidates = append(candidates, name)
	}
	if spec.Race != "" && spec.Race != "人類" {
		candidates = append(candidates, spec.Race, "女"+spec.Race, "男"+spec.Race)
	}
	if spec.RPGClass != "" && spec.RPGClass != "旅人" {
		candidates = append(candidates, spec.RPGClass)
	}
	lower := strings.ToLower(trimmed)
	for _, target := range candidates {
		t := strings.TrimSpace(target)
		if t == "" {
			continue
		}
		for _, prefix := range []string{"對", "向", "跟", "與", "和", "朝", "去了", "走過去", "走向", "請", "哈囉", "嗨", "嘿", "你好", "您好", "喂"} {
			if strings.Contains(trimmed, prefix+t) ||
				strings.Contains(trimmed, prefix+"那位"+t) ||
				strings.Contains(trimmed, prefix+"那個"+t) ||
				strings.Contains(trimmed, prefix+"角落的"+t) ||
				strings.Contains(trimmed, prefix+"吧台旁的"+t) {
				return true
			}
		}
		tLower := strings.ToLower(t)
		for _, engVerb := range []string{"greet ", "hello ", "talk to ", "speak to ", "approach ", "approached "} {
			if strings.Contains(lower, engVerb+tLower) ||
				strings.Contains(lower, engVerb+"the "+tLower) ||
				strings.Contains(lower, engVerb+"the female "+tLower) {
				return true
			}
		}
	}
	if strings.Contains(lower, "greet the female elf") || strings.Contains(lower, "talk to the female elf") || strings.Contains(lower, "speak to the female elf") {
		return true
	}
	return false
}

func isSpawnedNPCEngaged(name string, spec SpawnedNPCSpec, engagedNames []string, content string) bool {
	if isNPCNameInList(name, engagedNames) {
		return true
	}
	for _, cand := range engagedNames {
		c := strings.TrimSpace(cand)
		if c == "" {
			continue
		}
		if (spec.AppearanceSummary != "" && strings.Contains(spec.AppearanceSummary, c)) ||
			(spec.Race != "" && strings.Contains(c, spec.Race)) ||
			(spec.RPGClass != "" && strings.Contains(c, spec.RPGClass)) {
			return true
		}
	}
	if len(engagedNames) == 0 && !isMereObservationOnly(content) && isDirectlyAddressingNPC(content, name, spec) {
		return true
	}
	return false
}
