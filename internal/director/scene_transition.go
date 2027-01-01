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
	Name                      string            `json:"name"`
	CanonicalName             string            `json:"canonical_name,omitempty"`
	Translations              map[string]string `json:"translations,omitempty"`
	Race                      string            `json:"race"`
	Gender                    string            `json:"gender,omitempty"`
	BodyType                  string            `json:"body_type,omitempty"`
	SizeTier                  string            `json:"size_tier,omitempty"`
	EntityKind                string            `json:"entity_kind,omitempty"`
	CanSpeak                  *bool             `json:"can_speak,omitempty"`
	Mobility                  string            `json:"mobility,omitempty"`
	ActiveTimeSlots           []string          `json:"active_time_slots,omitempty"`
	Age                       int               `json:"age,omitempty"`
	RPGClass                  string            `json:"rpg_class"`
	AppearanceSummary         string            `json:"appearance_summary"`
	AppearanceSeedEN          string            `json:"appearance_seed_en"`
	InitialAttireEN           string            `json:"initial_attire_en,omitempty"`
	PersonaPrompt             string            `json:"persona_prompt"`
	SpeakingStyle             string            `json:"speaking_style"`
	OutwardDemeanor           string            `json:"outward_demeanor,omitempty"`
	InnerMotivation           string            `json:"inner_motivation,omitempty"`
	LifeGoal                  string            `json:"life_goal"`
	CurrentActivity           string            `json:"current_activity,omitempty"`
	ShortTermGoal             string            `json:"short_term_goal,omitempty"`
	ActivityState             string            `json:"activity_state,omitempty"`
	CompanionTier             string            `json:"companion_tier,omitempty"`
	CompanionPurpose          string            `json:"companion_purpose,omitempty"`
	SuspicionLevel            int               `json:"suspicion_level"`
	BaseAllure                int               `json:"base_allure,omitempty"`
	BasePresence              int               `json:"base_presence,omitempty"`
	BaseThreat                int               `json:"base_threat,omitempty"`
	InitialAcquaintanceStatus string                          `json:"initial_acquaintance_status,omitempty"`
	InitialAffinity           *int                            `json:"initial_affinity,omitempty"`
	InitialRelationshipFact   string                          `json:"initial_relationship_fact,omitempty"`
	InitialNPCRelations       []domain.InitialNPCRelationSeed `json:"initial_npc_relations,omitempty"`
	Aliases                   []string                        `json:"aliases,omitempty"`
	Traits                    []string                        `json:"traits"`
}

type SceneTransitionDelta struct {
	IsTransition           bool             `json:"is_transition"`
	Reason                 string           `json:"reason"`
	Location               string           `json:"location"`
	Weather                string           `json:"weather"`
	WeatherDurationMinutes int              `json:"weather_duration_minutes,omitempty"`
	TimeOfDay              string           `json:"time_of_day"`
	Atmosphere             string           `json:"atmosphere"`
	ReactivatedNPCIDs      []string          `json:"reactivated_npc_ids,omitempty"`
	CompanionNPCIDs        []string          `json:"companion_npc_ids,omitempty"`
	CompanionPurposes      map[string]string `json:"companion_purposes,omitempty"`
	DepartedNPCIDs         []string          `json:"departed_npc_ids,omitempty"`
	DepartedDestinations   map[string]string `json:"departed_destinations,omitempty"`
	EngagedNPCNames        []string          `json:"engaged_npc_names"`
	RespondingNPCNames     []string         `json:"responding_npc_names"`
	SpawnedNPCs            []SpawnedNPCSpec `json:"spawned_npcs"`
}

var (
	sceneActionClues = []string{
		"離開", "走出", "走進", "踏入", "踏進", "前往", "出發", "抵達", "來到", "回到", "返回",
		"穿過", "到達", "走到", "跑向", "奔向", "趕往", "搬到", "遷往", "推開", "跨過",
		"進到", "進入", "走上", "走下", "登上", "潛入", "走過去", "走向", "去了", "請你喝", "請她喝", "請他喝",
		"細雨", "大雨", "暴雨", "雷雨", "下雨", "落雨", "起霧", "大霧", "迷霧", "濃霧",
		"下雪", "暴雪", "飄雪", "放晴", "晴朗", "晴天", "萬里無雲", "烏雲", "陰雲", "陰天", "狂風", "寒風", "微風", "刮風", "強風", "大風", "暴風",
		"清晨", "黎明", "天亮", "正午", "中午", "黃昏", "傍晚", "入夜", "深夜", "夜晚", "半夜",
		"營火", "火光", "氣氛", "氛圍", "寂靜", "陰森", "騷動",
		"注意到", "看見", "看到", "看了看", "周圍", "遇見", "遇到", "發現", "出現", "迎面", "身旁", "面前",
		"角落", "有一桌", "有一個", "有一位", "有一名",
		"打招呼", "打聲招呼", "搭話", "等待回應", "哈囉", "嗨", "你好", "您好", "說話", "聊聊", "談談", "問道", "對著",
		"陌生", "女戰士", "男戰士", "戰士", "女子", "男子", "老者", "老人", "少女", "少年",
		"道別", "告別", "分開", "分道揚鑣", "不必跟", "不用跟", "別跟", "不要跟", "各自", "快去", "反方向",
		"leave", "walk into", "step into", "enter", "head to", "arrive", "return to",
		"farewell", "goodbye", "part ways", "stop following", "go your own way",
		"walked over", "went to", "approached", "looked around", "spotted", "noticed", "saw",
		"there is", "there are", "corner", "table", "sitting", "drinking", "dining",
		"greet", "say hello", "talk to", "speak to", "stranger", "someone", "woman", "man",
		"rain", "drizzle", "thunderstorm", "snow", "fog", "mist", "overcast", "cloudy", "gale", "windy", "blizzard", "squall", "storm", "campfire", "dawn", "dusk", "midnight",
	}
	reWeatherHours = regexp.MustCompile(`(?i)(\d+)\s*(?:小時|個小時|hours?|hrs?)`)
	reWeatherDays  = regexp.MustCompile(`(?i)(\d+)\s*(?:天|日|days?)`)
	reWeatherMins  = regexp.MustCompile(`(?i)(\d+)\s*(?:分鐘|分|minutes?|mins?)`)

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
		"哈囉", "嗨", "你好", "您好", "說話", "聊聊", "談談",
		"looked around", "spotted", "noticed", "walked over", "approached", "greet", "say hello",
	}

	reMoveToLocation = regexp.MustCompile(`(?:走進|踏入|踏進|進入|進到|來到|抵達|到達|回到|返回|前往|走上|走到)\s*[「『"']?([\p{Han}A-Za-z0-9・]{2,18})[」』"']?`)
	reMoveTowardLoc  = regexp.MustCompile(`(?:往|朝)\s*[「『"']?([\p{Han}A-Za-z0-9・]{2,18}?)[」』"']?\s*(?:走|行去|前進|移動)`)
	reLeaveLocation  = regexp.MustCompile(`(?:離開|走出)\s*[「『"']?([\p{Han}A-Za-z0-9・]{2,14})[」』"']?`)
	reNoticeNPC      = regexp.MustCompile(`(?:注意到|看見|看到|遇見|遇到|發現)(?:了)?(?:有)?(?:幾位|一群|一位|一名|一個|兩位)?([\p{Han}]{2,12})`)
	reAddressNPC     = regexp.MustCompile(`(?:對|向|跟|與|和|朝|請|問|給|去了|哈囉[,，\s]*|嗨[,，\s]*|嘿[,，\s]*|你好[,，\s]*|您好[,，\s]*|喂[,，\s]*|找)(?:那位|那個|角落的|吧台旁的|一位|一名)?([\p{Han}]{2,10})`)
	reAddressNPCEng  = regexp.MustCompile(`(?i)\b(?:greet|hello|hi|hey|talk to|speak to|approach(?:ed)?|noticed|saw|spotted)\s+(?:the\s+|a\s+)?([a-z]+(?:\s+[a-z]+)?)\b`)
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

// ShouldEvaluateSceneTransition applies a zero-cost pre-filter using generic linguistic cues
// and WorldPack scene clues.
func ShouldEvaluateSceneTransition(content string, hasPassiveNPCs bool) bool {
	wp := domain.DefaultMedievalWorldPack()
	return ShouldEvaluateSceneTransitionWithWorld(content, hasPassiveNPCs, &wp)
}

func ShouldEvaluateSceneTransitionWithWorld(content string, hasPassiveNPCs bool, wp *domain.WorldPack) bool {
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
	if wp != nil {
		for _, clue := range wp.GenreRules.SceneClues {
			c := strings.ToLower(strings.TrimSpace(clue))
			if c != "" && strings.Contains(lower, c) {
				return true
			}
		}
		for _, kl := range wp.GenreRules.KnownLocations {
			if kl.Keyword != "" && strings.Contains(lower, strings.ToLower(kl.Keyword)) {
				return true
			}
		}
		for _, r := range wp.Races {
			if r.Label != "" && strings.Contains(lower, strings.ToLower(r.Label)) {
				return true
			}
		}
	}
	if hasPassiveNPCs && hasDialogueAddressCue(content) {
		return true
	}
	return false
}

func BuildSceneTransitionPrompts(
	rc domain.RoomContext,
	history []domain.Message,
	latestContent string,
) (string, string) {
	wp := domain.DefaultMedievalWorldPack()
	return BuildSceneTransitionPromptsWithWorldAndRoster(rc, history, latestContent, nil, &wp)
}

func BuildSceneTransitionPromptsWithWorld(
	rc domain.RoomContext,
	history []domain.Message,
	latestContent string,
	wp *domain.WorldPack,
) (string, string) {
	return BuildSceneTransitionPromptsWithWorldAndRoster(rc, history, latestContent, nil, wp)
}

func BuildSceneTransitionPromptsWithWorldAndRoster(
	rc domain.RoomContext,
	history []domain.Message,
	latestContent string,
	worldNPCs []domain.NPC,
	wp *domain.WorldPack,
) (string, string) {
	worldLabel := "多題材動態敘事世界"
	worldRules := ""
	forbiddenHint := "必須嚴格遵守當前世界觀設定，拒絕不相容的跨時代或違禁詞彙"
	defaultLoc := "起始據點"
	sampleRace := "人類"
	sampleClass := "旅人"
	if wp != nil {
		if strings.TrimSpace(wp.DisplayName) != "" {
			worldLabel = fmt.Sprintf("「%s」世界", wp.DisplayName)
		}
		if strings.TrimSpace(wp.GenreRules.WorldPrompt) != "" {
			worldRules = "\n世界觀基準：" + strings.TrimSpace(wp.GenreRules.WorldPrompt)
		}
		if len(wp.GenreRules.ForbiddenConcepts) > 0 {
			limit := len(wp.GenreRules.ForbiddenConcepts)
			if limit > 8 {
				limit = 8
			}
			forbiddenHint = fmt.Sprintf("必須嚴格遵守「%s」世界觀（嚴格拒絕違禁概念：%s）", wp.DisplayName, strings.Join(wp.GenreRules.ForbiddenConcepts[:limit], "、"))
		}
		if strings.TrimSpace(wp.GenreRules.DefaultScene.Location) != "" {
			defaultLoc = wp.GenreRules.DefaultScene.Location
		}
		sampleRace = wp.DefaultRaceLabel()
		sampleClass = wp.OriginFallbackLabel()
	}

	systemPrompt := fmt.Sprintf(`你是%s的場景導演與在場人物判定引擎。%s
請閱讀「當前場景快照」、「在場與駐留 NPC 名單」、「最近對話」與「本輪玩家最新發言」，判斷是否發生了實際的場景變化、玩家主動與未互動 NPC 搭話，或故事中明確登場了新 NPC。

【嚴格判定規則】
1. 嚴格區分「提議／計畫／假設／轉述」與「實際行動／定案轉場」。
   - 若僅是提議、疑問、假設或轉述，is_transition 必須為 false，location/weather/time_of_day/atmosphere 全部留空！
2. 只有在實際發生移動、天候變化、時辰推進或氛圍劇變時才設 is_transition = true，並只填入「實際改變」的欄位，未改變的欄位請留空字串 ""。
   - weather 若有變化，優先使用標準天候：「晴朗微風」、「陰雲密佈」、「微風轉涼」、「狂風呼嘯」、「細雨綿綿」、「傾盆大雨」、「雷鳴暴雨」、「暴風驟雨」、「薄霧瀰漫」、「濃霧瀰漫」、「初雪飄落」、「大雪紛飛」、「狂風暴雪」（或留空 ""）；如有明確持續長度可填入 weather_duration_minutes（否則填 0）。
3. time_of_day 僅允許使用：「清晨」、「正午」、「黃昏」、「深夜」或 ""。
4. 動態建立與跨場景指代（spawned_npcs / reactivated_npc_ids）：
   - **禁止使用「無名旅人」或「旅人」作為 NPC 名稱**：嚴禁將任何 NPC 命名為「無名旅人」、「Nameless Traveler」或單純「旅人」（這些是玩家匿名專用標籤）。當新登場的智慧 NPC 尚未自報真名時，必須依據「當前場景＋肉眼可見外貌／當下行為」推測出一個具區辨度的稱呼（例如在造箭場遇到剛停下手邊工作的裸身女子 ➔「疑似箭匠學徒的裸身女子」，canonical_name 填 "Bare-bodied Woman Suspected to Be a Fletcher's Apprentice"），同時不要把未揭露的隱藏職業寫成確定事實；並可於 aliases 附上 2–4 個自然口語簡稱（例如 ["箭匠學徒", "裸身女子", "學徒"]），方便玩家直接對話或 @ 點名。
   - **口頭提及／打聽不在場人物 ≠ 人物到場（嚴禁瞬移或建出分身）**：
     - 檢查「本場景近期互動或暫時離場的 NPC」名單：唯有故事明確寫出該名原屬本場景的人物實際回到現場／重新現身時，才將其 id 填入 reactivated_npc_ids。
     - 檢查「世界其他地點已知人物」名單：如果玩家只是在對話中**口頭呼喊、打聽、回憶或轉述**不在本場景的人物（例如在造箭場喊「馬拉你在這嗎？」、「你知道馬拉在哪裡嗎？」、「剛馬拉給了我一把弓」），**嚴禁**將該不在場 NPC 填入 reactivated_npc_ids 瞬移過來，也**嚴禁**在 spawned_npcs 建出同名分身！唯有玩家或旁白明確描寫對方真的走進或抵達本場景時才處理到場。
   - 只有在確認該人物／生物尚未存在於「目前在場」、「本場景離場」與「世界其他地點已知人物」名單時，才建立新項目填入 spawned_npcs！
   - **重要補建規則**：即使某位新登場人物在前幾輪「最近對話」中已經被提及過、但尚未建檔於任何已知 NPC 名單中，只要本輪玩家對其打招呼、搭話、互動或等待回應，都**必須**立即為其建立 spawned_npcs，並將其名稱填入 engaged_npc_names！
   - **智慧能力 vs 外觀形態（徹底解耦）**：
     - **凡俗非智慧生物／動物（creature）**：若登場對象是無智慧的普通動物、寵物、坐騎或野獸（如狗、馬、普通野狼），必須設 entity_kind="creature"、can_speak=false、race 填入對應生物種族（「狗」／「馬」／「野獸」），rpg_class 留空 ""，絕不可填「人類」！outward_demeanor 填純感官外在習性（如「豎耳低鳴、夾尾警戒」），inner_motivation 填極簡非擬人化動物本能（如 "guarded of unfamiliar scent; seeks food"）。
     - **非人形智慧存在（sentient + can_speak=true）**：若登場對象外貌非人形（如狼形風精靈、會說話的元素靈體或奇幻異獸），但具備智慧與說話能力，必須設 entity_kind="sentient"、can_speak=true、race 填入其真實奇幻種族（如「風精靈」），不可誤設為啞巴 creature，且 appearance_seed_en 與 initial_attire_en 必須忠實描寫其非人形／靈體形態，嚴禁硬塞 "humanoid"、"woman/man" 或人類服飾！
   - **常駐居民 vs 流動過客（mobility）**：動態登場的酒客、路人、旅人、街頭動物一律設 mobility="transient"（僅表示臨時相遇、非固定駐點或未同行，不會憑空倒數消失），並依情境填入 active_time_slots（例如酒客主要活躍於 ["黃昏","深夜"]，日常路人或動物可填 ["清晨","正午","黃昏","深夜"]）；僅與特定據點永久綁定的核心店主／鐵匠等設 "anchored"。
   - **體型結構與外顯氣場（gender / body_type / size_tier / base_*）**：填入正確性別（人類／類人優先 "female" / "male"，非二元或動物可填 "neutral"）、外觀體格 body_type（如 "slender" / "muscular" / "heavy" / "stocky"）與體型尺度 size_tier（僅限 "tiny" / "small" / "medium" / "large" / "huge" / "colossal"；熊、獅子、重型戰馬等大型猛獸設 "large" 以上，飛龍／巨龍／古龍設 "huge" 或 "colossal"）。可選填 base_allure、base_presence、base_threat (0-100)；無關或預設時填 0 交由系統依種族基準推算。
   - **故事專屬關係初始化（玩家關係 initial_* ＋ NPC 之間關係 initial_npc_relations）**：
     - 若故事或玩家脈絡明確新登場了與玩家本就認識的「親人、摯友、昔日恩師、家族世仇、青梅竹馬」等既有關係人物（例如重病的父親、多年不見的姊妹、誓死追殺的宿敵），必須依脈絡填入 initial_acquaintance_status（"stranger" / "met" / "familiar" / "trusted"）、initial_affinity (-100..100，親近家人可填 50..85、宿敵可填 -80..-40）與簡短事實（例如「是對方的親生父親，多年相依為命」）；無關新陌生人則留空 "" / 0 / null。
     - 若玩家發言或旁白在該新角登場時**明確交代**其與「世界其他地點已知人物」原本就相識（例如「造箭場的女子其實是馬拉的學徒／妹妹」、「她笑著問我是不是馬拉派來的」），請在 initial_npc_relations 填入目標既有 NPC 的 target_npc_id、acquaintance_status（"acquainted" / "familiar" / "trusted" / "hostile"）、initial_affinity 與 1 句關係摘要。**嚴格防錯規則**：若玩家只是問「馬拉你在這嗎？」、「妳有見過馬拉嗎？」而故事**沒有交代**新角認識馬拉，initial_npc_relations 必須留空 []！
   - **複數群體描述預設建立 1 位代表性 NPC**，唯有玩家明確分別描寫不同個體時才各自建檔。
   - %s，且不可預先填入玩家秘密姓名、年齡或隱藏能力（即使建立親人，也只能記彼此關係定位，不可在未知名字時泄露未公開本名）。
5. engaged_npc_names：若玩家本輪發言明確向目前未互動（passive）的現場 NPC 或剛登場的新 NPC 主動搭話、走過去遞東西、問候或互動，請將該 NPC 名稱填入 engaged_npc_names；若玩家只是「注意到／看了看」或僅向其他人打聽對方而尚未直接與對方交談，則不要填入（讓旁白帶過即可）。
6. companion_npc_ids：若玩家或旁白明確描述帶著某位（或多位）目前在場的 NPC 一起同行、繼續上路或跟隨離開（例如「帶著拉哈和小女孩一起走」、「跟我們一起前往森林」、「與她結伴上路」），**必須**將這些 NPC 的 id 填入 companion_npc_ids（系統會將其升級為 companion 隨行夥伴）；嚴禁將已明確被拒絕或填入 departed_npc_ids 者同時列入。
7. departed_npc_ids 與 departed_destinations：若玩家或劇情明確要求某位隨行（companion）或在場 NPC 離隊、道別、分道揚鑣、受驚逃離、作息散場或各自離開（例如「你快去碼頭吧」、「不必跟著我」、「我們往反方向走」、「在此道別」、「無趣地起身離開」），或是說「我只帶著 A 和 B 前往某地」（排除其他未點名的隨行者），請將離場／被排除的 NPC id 填入 departed_npc_ids；若其明確移動前往另一個指定場景（例如「先回港邊酒館」、「前往鐵匠鋪」），請同時於 departed_destinations 填入 {"<npc_id>": "<目標場景名稱>"}（單純於本場景走開未指定目的地則不填）。
8. responding_npc_names：從「目前在場與相關 NPC」或本輪新互動/新登場的 NPC 中，挑選本輪「真正需要開口或做出動作回應」的 NPC 名稱（0 到 2 位）。不要每輪都讓所有在場 NPC 強制講話！
9. 只輸出純 JSON，不要附加 Markdown 或多餘文字：
{
  "is_transition": false,
  "reason": "簡短敘事轉場說明（繁體中文，不含工程術語）",
  "location": "",
  "weather": "",
  "weather_duration_minutes": 0,
  "time_of_day": "",
  "atmosphere": "",
  "reactivated_npc_ids": [],
  "companion_npc_ids": [],
  "companion_purposes": {},
  "departed_npc_ids": [],
  "departed_destinations": {},
  "engaged_npc_names": [],
  "responding_npc_names": [],
  "spawned_npcs": [
    {
      "name": "場景觀察稱呼或真名（嚴禁填 無名旅人／旅人；未報真名請填如「疑似箭匠學徒的裸身女子」）",
      "canonical_name": "English canonical name or inferred descriptor (NEVER 'Nameless Traveler' or 'Traveler')",
      "aliases": ["選填自然口語別名，如 箭匠學徒、裸身女子"],
      "race": "%s",
      "gender": "female|male|neutral",
      "body_type": "slender|average|athletic|muscular|heavy",
      "size_tier": "tiny|small|medium|large|huge|colossal",
      "entity_kind": "sentient",
      "can_speak": true,
      "mobility": "transient",
      "active_time_slots": ["黃昏", "深夜"],
      "age": 28,
      "rpg_class": "%s",
      "appearance_summary": "肉眼可見外觀簡述（含膚色／毛色、體格、服飾或非人形形態、隨身武器與族群風格）",
      "appearance_seed_en": "TEXT-TO-IMAGE PHOTOGRAPHY PROMPT — IMMUTABLE physical body traits ONLY for face/body consistency: for humanoid characters begin with explicit gender and race (e.g. 'female human woman' or 'male half-elf man'); for non-humanoid sentient beings or animals describe ONLY their actual creature/elemental form (NEVER force 'humanoid', 'woman/man', or human clothes). Include height/build, skin/fur/scale tone, facial/muzzle features, eye color, hair/mane, permanent scars/markings. STRICTLY NO age numbers or age phrases, and STRICTLY NO mutable clothing/armor/weapons (those belong in initial_attire_en)!",
      "initial_attire_en": "TEXT-TO-IMAGE PHOTOGRAPHY PROMPT — MUTABLE current attire, carried weapons/gear, or natural aura/collar ONLY (leave empty string for bare wild animals/spirits without gear). STRICTLY NO age numbers/phrases, and NEVER invent unmentioned armor or clothing!",
      "persona_prompt": "角色背景與當下情境",
      "speaking_style": "說話語氣（非智慧生物留空）",
      "outward_demeanor": "外在習慣表現與肉眼可見／可聽見的感官特徵（例如「總是微笑擦杯、眼神微眯」或動物「低鳴警告、夾尾警戒、毛髮易豎」）",
      "inner_motivation": "深層內在動機或動物本能驅力（後端專用，嚴格隱藏不對玩家顯示；如「打探北境密信下落」或「guarded of unfamiliar scent; seeks food」）",
      "life_goal": "短期或人生目標（非智慧生物留空）",
      "current_activity": "當下正在進行中的生活目標或現階段行動（必填，如「在港口替商隊清點木材」；動物填棲息/覓食狀態）",
      "short_term_goal": "對眼前對象的具體短期打算（可留空）",
      "activity_state": "此刻當下的肢體／動作狀態（簡短英文動作描寫，如 'sorting crates beside the harbor crane'）",
      "companion_tier": "quest_companion|bonded_companion（僅在該角成為旅伴時填寫；一般臨時委託同行填 quest_companion，親人／摯友／誓約主僕／馴服坐騎填 bonded_companion）",
      "companion_purpose": "若是 quest_companion，填寫具體同行目的（例：護送旅人穿過迷霧森林）",
      "suspicion_level": 40,
      "base_allure": 0,
      "base_presence": 0,
      "base_threat": 0,
      "initial_acquaintance_status": "",
      "initial_affinity": 0,
      "initial_relationship_fact": "",
      "initial_npc_relations": [],
      "traits": ["沉穩", "謹慎"]
    }
  ]
}`, worldLabel, worldRules, forbiddenHint, sampleRace, sampleClass)

	var ub strings.Builder
	curLoc := fallbackStr(rc.Scene.Location, defaultLoc)
	ub.WriteString(fmt.Sprintf("【當前場景快照】地點=%s；天氣=%s；時辰=%s；氛圍=%s\n",
		curLoc,
		fallbackStr(rc.Scene.Weather, "晴朗微風"),
		fallbackStr(rc.Scene.TimeOfDay, "黃昏"),
		fallbackStr(rc.Scene.Atmosphere, "平靜"),
	))
	ub.WriteString("【目前在場 NPC】\n")
	presentCount := 0
	var sameLocDeparted []domain.NPC
	var elsewhereKnown []domain.NPC
	seenWorldID := make(map[string]bool, len(rc.NPCs)+len(worldNPCs))
	for _, npc := range rc.NPCs {
		seenWorldID[npc.ID] = true
		if !npc.IsAliveAt(rc.Scene.StarTimestamp) {
			continue
		}
		if npc.IsPresentInScene() {
			presentCount++
			stateLabel := "在場未搭話(passive)"
			if npc.IsEngaged {
				stateLabel = "在場互動中"
			}
			mob := fallbackStr(npc.Mobility, domain.NPCMobilityAnchored)
			ub.WriteString(fmt.Sprintf("- id=%q name=%q canonical_name=%q kind=%s race=%s mobility=%s home=%s state=%s appearance=%q\n",
				npc.ID, npc.Name, npc.DisplayCanonicalName(), npc.EffectiveEntityKind(), npc.Race, mob, fallbackStr(npc.HomeLocation, curLoc), stateLabel, npc.AppearanceSummary))
		} else {
			lastLoc := fallbackStr(npc.DepartedFromLocation, fallbackStr(npc.Location, npc.HomeLocation))
			if lastLoc == "" || LocationsMatch(lastLoc, curLoc) {
				sameLocDeparted = append(sameLocDeparted, npc)
			} else {
				elsewhereKnown = append(elsewhereKnown, npc)
			}
		}
	}
	for _, wn := range worldNPCs {
		if wn.ID == "" || seenWorldID[wn.ID] || !wn.IsAliveAt(rc.Scene.StarTimestamp) {
			continue
		}
		if rc.Scene.StarTimestamp > 0 && wn.IsDynamic && wn.DiscoveredStarTimestamp > rc.Scene.StarTimestamp {
			continue
		}
		seenWorldID[wn.ID] = true
		elsewhereKnown = append(elsewhereKnown, wn)
	}
	if presentCount == 0 {
		ub.WriteString("- （無）\n")
	}
	if len(sameLocDeparted) > 0 {
		ub.WriteString("【本場景近期互動或暫時離場的 NPC（僅當對方實際重新現身本場景時才填入 reactivated_npc_ids；僅口頭提及請勿喚醒）】\n")
		for _, npc := range sameLocDeparted {
			lastLoc := fallbackStr(npc.Location, fallbackStr(npc.HomeLocation, curLoc))
			ub.WriteString(fmt.Sprintf("- id=%q name=%q canonical_name=%q kind=%s race=%s last_location=%s appearance=%q\n",
				npc.ID, npc.Name, npc.DisplayCanonicalName(), npc.EffectiveEntityKind(), npc.Race, lastLoc, npc.AppearanceSummary))
		}
	}
	if len(elsewhereKnown) > 0 {
		ub.WriteString("【世界其他地點已知人物（目前不在本場景！嚴禁因口頭詢問/提及而填入 reactivated_npc_ids 或重複建檔；唯有明確交代新角原本就認識對方時才可於 initial_npc_relations 關聯 ID）】\n")
		for _, npc := range elsewhereKnown {
			lastLoc := fallbackStr(npc.Location, npc.HomeLocation)
			ub.WriteString(fmt.Sprintf("- id=%q name=%q canonical_name=%q kind=%s race=%s class=%q location=%s appearance=%q\n",
				npc.ID, npc.Name, npc.DisplayCanonicalName(), npc.EffectiveEntityKind(), npc.Race, npc.RPGClass, lastLoc, npc.AppearanceSummary))
		}
	}

	if len(history) > 0 {
		ub.WriteString("\n【最近對話】\n")
		start := 0
		if len(history) > 6 {
			start = len(history) - 6
		}
		for _, m := range history[start:] {
			locTag := ""
			if m.SceneSnapshot != nil && strings.TrimSpace(m.SceneSnapshot.Location) != "" {
				locTag = "@" + strings.TrimSpace(m.SceneSnapshot.Location) + " "
			}
			ub.WriteString(fmt.Sprintf("[%s%s]: %s\n", locTag, m.SenderType, truncateRunes(m.EffectiveText(), 120)))
		}
	}
	ub.WriteString(fmt.Sprintf("\n【本輪玩家最新發言】\n%s\n", latestContent))

	return systemPrompt, ub.String()
}

func ParseSceneTransitionDelta(raw string) (*SceneTransitionDelta, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty scene transition json")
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
	for i := range delta.ReactivatedNPCIDs {
		delta.ReactivatedNPCIDs[i] = strings.TrimSpace(delta.ReactivatedNPCIDs[i])
	}
	for i := range delta.CompanionNPCIDs {
		delta.CompanionNPCIDs[i] = strings.TrimSpace(delta.CompanionNPCIDs[i])
	}
	for i := range delta.DepartedNPCIDs {
		delta.DepartedNPCIDs[i] = strings.TrimSpace(delta.DepartedNPCIDs[i])
	}
	if len(delta.DepartedDestinations) > 0 {
		cleanedDest := make(map[string]string, len(delta.DepartedDestinations))
		for k, v := range delta.DepartedDestinations {
			ck := strings.TrimSpace(k)
			cv := strings.TrimSpace(v)
			if ck != "" && cv != "" {
				cleanedDest[ck] = cv
			}
		}
		delta.DepartedDestinations = cleanedDest
	}
	for i := range delta.EngagedNPCNames {
		delta.EngagedNPCNames[i] = strings.TrimSpace(delta.EngagedNPCNames[i])
	}
	for i := range delta.RespondingNPCNames {
		delta.RespondingNPCNames[i] = strings.TrimSpace(delta.RespondingNPCNames[i])
	}
	return &delta, nil
}

// DetectSceneTransitionHeuristic provides deterministic fallback when no LLMCompleter is attached.
func DetectSceneTransitionHeuristic(content string, current domain.RoomContext) *SceneTransitionDelta {
	wp := domain.DefaultMedievalWorldPack()
	return DetectSceneTransitionHeuristicWithWorld(content, current, &wp)
}

func DetectSceneTransitionHeuristicWithWorld(content string, current domain.RoomContext, wp *domain.WorldPack) *SceneTransitionDelta {
	if IsSpeculativeOrHearsay(content) {
		return &SceneTransitionDelta{IsTransition: false}
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return &SceneTransitionDelta{IsTransition: false}
	}

	delta := &SceneTransitionDelta{}

	// 1. Detect destination location (prefer explicit movement phrases & longest sub-location match)
	if matches := reMoveToLocation.FindAllStringSubmatch(trimmed, -1); len(matches) > 0 {
		last := matches[len(matches)-1]
		cand := cleanLocationCandidateWithWorld(last[1], wp)
		if cand != "" && !LocationsMatch(cand, current.Scene.Location) {
			delta.Location = normalizeSubLocationWithWorld(cand)
			delta.IsTransition = true
		}
	}
	if delta.Location == "" {
		if matches := reMoveTowardLoc.FindAllStringSubmatch(trimmed, -1); len(matches) > 0 {
			last := matches[len(matches)-1]
			cand := cleanLocationCandidateWithWorld(last[1], wp)
			if cand != "" && !LocationsMatch(cand, current.Scene.Location) {
				delta.Location = normalizeSubLocationWithWorld(cand)
				delta.IsTransition = true
			}
		}
	}
	if delta.Location == "" && wp != nil {
		bestLoc := ""
		bestLen := 0
		for _, known := range wp.GenreRules.KnownLocations {
			if known.Keyword != "" && strings.Contains(trimmed, known.Keyword) && len(known.Keyword) > bestLen && !LocationsMatch(known.Location, current.Scene.Location) {
				if m := reLeaveLocation.FindStringSubmatch(trimmed); len(m) == 2 && strings.Contains(known.Location, m[1]) {
					continue
				}
				bestLen = len(known.Keyword)
				bestLoc = known.Location
			}
		}
		if bestLoc != "" {
			delta.Location = bestLoc
			delta.IsTransition = true
		}
	}

	// 2. Detect weather changes from WorldPack catalog (longest keyword first)
	if wp != nil {
		if preset, ok := wp.FindWeatherPreset(trimmed); ok && preset.Label != current.Scene.Weather {
			delta.Weather = preset.Label
			delta.WeatherDurationMinutes = parseWeatherDurationHint(trimmed)
			delta.IsTransition = true
		}
	}
	if delta.Weather == "" {
		for _, pair := range []struct {
			kw      string
			weather string
		}{
			{"暴風雪", "狂風暴雪"},
			{"狂風暴雪", "狂風暴雪"},
			{"暴風驟雨", "暴風驟雨"},
			{"暴風雨", "暴風驟雨"},
			{"雷鳴暴雨", "雷鳴暴雨"},
			{"暴雨", "雷鳴暴雨"},
			{"雷雨", "雷鳴暴雨"},
			{"傾盆大雨", "傾盆大雨"},
			{"大雨", "傾盆大雨"},
			{"細雨綿綿", "細雨綿綿"},
			{"細雨", "細雨綿綿"},
			{"小雨", "細雨綿綿"},
			{"下雨", "細雨綿綿"},
			{"狂風呼嘯", "狂風呼嘯"},
			{"狂風", "狂風呼嘯"},
			{"刮風", "狂風呼嘯"},
			{"強風", "狂風呼嘯"},
			{"微風轉涼", "微風轉涼"},
			{"陰雲密佈", "陰雲密佈"},
			{"陰雲", "陰雲密佈"},
			{"陰天", "陰雲密佈"},
			{"濃霧", "濃霧瀰漫"},
			{"起霧", "薄霧瀰漫"},
			{"大雪", "大雪紛飛"},
			{"飄雪", "初雪飄落"},
			{"下雪", "初雪飄落"},
			{"放晴", "晴朗微風"},
		} {
			if strings.Contains(trimmed, pair.kw) && pair.weather != current.Scene.Weather {
				delta.Weather = pair.weather
				delta.WeatherDurationMinutes = parseWeatherDurationHint(trimmed)
				delta.IsTransition = true
				break
			}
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
		if role != "" && utf8.RuneCountInString(role) >= 2 && !isNarrativeClauseNotNPCName(role) && !isOutOfWorldTextWithWorld(role, wp) {
			loc := fallbackStr(delta.Location, current.Scene.Location)
			spec := buildHeuristicSpawnedNPCWithWorld(role, loc, wp)
			if idx := findCoreferentNPCIndex(current.NPCs, spec.Name, spec, loc, wp); idx >= 0 {
				if !current.NPCs[idx].IsActive {
					delta.ReactivatedNPCIDs = append(delta.ReactivatedNPCIDs, current.NPCs[idx].ID)
				}
			} else if findMatchingNPCIndex(current.NPCs, spec.Name, loc, spec.RPGClass) < 0 {
				delta.SpawnedNPCs = append(delta.SpawnedNPCs, spec)
				if hasDialogueAddressCue(trimmed) && !isMereObservationOnly(trimmed) {
					delta.EngagedNPCNames = append(delta.EngagedNPCNames, spec.Name)
				}
			}
		}
	}
	if len(delta.SpawnedNPCs) == 0 && len(delta.ReactivatedNPCIDs) == 0 {
		role := matchHeuristicRoleFromWorld(trimmed, wp)
		if role != "" && !isNarrativeClauseNotNPCName(role) && !isOutOfWorldTextWithWorld(role, wp) {
			loc := fallbackStr(delta.Location, current.Scene.Location)
			spec := buildHeuristicSpawnedNPCWithWorld(role, loc, wp)
			if idx := findCoreferentNPCIndex(current.NPCs, spec.Name, spec, loc, wp); idx >= 0 {
				if !current.NPCs[idx].IsActive {
					delta.ReactivatedNPCIDs = append(delta.ReactivatedNPCIDs, current.NPCs[idx].ID)
				}
			} else if findMatchingNPCIndex(current.NPCs, spec.Name, loc, spec.RPGClass) < 0 && !hasMatchingRoleInNPCsWithWorld(current.NPCs, spec, wp) {
				delta.SpawnedNPCs = append(delta.SpawnedNPCs, spec)
				if hasDialogueAddressCue(trimmed) {
					delta.EngagedNPCNames = append(delta.EngagedNPCNames, spec.Name)
				}
			}
		}
	}

	detectCompanionAndDepartureHeuristics(trimmed, current, delta, wp)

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

func parseWeatherDurationHint(text string) int {
	lower := strings.ToLower(strings.TrimSpace(text))
	if strings.Contains(lower, "三天兩夜") || strings.Contains(lower, "三天两夜") {
		return 4320
	}
	if strings.Contains(lower, "兩天一夜") || strings.Contains(lower, "两天一夜") {
		return 2880
	}
	if m := reWeatherDays.FindStringSubmatch(lower); len(m) == 2 {
		var days int
		_, _ = fmt.Sscanf(m[1], "%d", &days)
		if days > 0 {
			return days * 1440
		}
	}
	if m := reWeatherHours.FindStringSubmatch(lower); len(m) == 2 {
		var hrs int
		_, _ = fmt.Sscanf(m[1], "%d", &hrs)
		if hrs > 0 {
			return hrs * 60
		}
	}
	if m := reWeatherMins.FindStringSubmatch(lower); len(m) == 2 {
		var mins int
		_, _ = fmt.Sscanf(m[1], "%d", &mins)
		if mins > 0 {
			return mins
		}
	}
	return 0
}

func matchHeuristicRoleFromWorld(trimmed string, wp *domain.WorldPack) string {
	if wp != nil {
		// Check WorldPack role aliases (longer keywords first for specificity like "female elf"/"女精靈" before "elf"/"精靈")
		bestRole := ""
		bestLen := 0
		lower := strings.ToLower(trimmed)
		for _, alias := range wp.GenreRules.RoleAliases {
			kw := strings.ToLower(strings.TrimSpace(alias.Keyword))
			if kw == "" {
				continue
			}
			if containsTermSafe(lower, kw) && len(kw) > bestLen {
				bestLen = len(kw)
				bestRole = alias.Role
			}
		}
		if bestRole != "" && hasDialogueAddressCue(trimmed) {
			return bestRole
		}
	}
	if m := reAddressNPC.FindStringSubmatch(trimmed); len(m) == 2 {
		cand := strings.TrimSpace(m[1])
		if wp != nil {
			bestRole := ""
			bestLen := 0
			lowerCand := strings.ToLower(cand)
			for _, alias := range wp.GenreRules.RoleAliases {
				kw := strings.ToLower(strings.TrimSpace(alias.Keyword))
				if kw != "" && containsTermSafe(lowerCand, kw) && len(kw) > bestLen {
					bestLen = len(kw)
					bestRole = alias.Role
				}
				if alias.Role != "" && strings.Contains(lowerCand, strings.ToLower(alias.Role)) && len(alias.Role) > bestLen {
					bestLen = len(alias.Role)
					bestRole = alias.Role
				}
			}
			if bestRole != "" {
				return bestRole
			}
			for _, r := range wp.Races {
				if r.Label != "" && strings.Contains(cand, r.Label) {
					return r.Label
				}
			}
		}
	}
	if m := reAddressNPCEng.FindStringSubmatch(trimmed); len(m) == 2 && wp != nil {
		cand := strings.ToLower(strings.TrimSpace(m[1]))
		for _, alias := range wp.GenreRules.RoleAliases {
			if strings.EqualFold(alias.Keyword, cand) {
				return alias.Role
			}
		}
	}
	return ""
}

func cleanLocationCandidateWithWorld(raw string, wp *domain.WorldPack) string {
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
	if norm := normalizeSubLocationWithWorld(s); strings.HasPrefix(canonicalLocationKey(norm), "loc:") {
		return norm
	}
	if isOutOfWorldTextWithWorld(s, wp) {
		return ""
	}
	if wp != nil && wp.IsNonLocationNoun(s) {
		return ""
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

func isOutOfWorldTextWithWorld(text string, wp *domain.WorldPack) bool {
	if wp == nil {
		return false
	}
	return wp.IsOutOfWorldText(text)
}

func normalizeSubLocationWithWorld(loc string) string {
	s := strings.TrimSpace(loc)
	switch s {
	case "酒館門口", "酒館的門口", "酒館門外", "港邊酒館門外", "港邊酒館的門口":
		return "港邊酒館門口"
	case "酒館二樓", "酒館的二樓":
		return "港邊酒館二樓"
	default:
		return s
	}
}

func isNarrativeClauseNotNPCName(role string) bool {
	trimmed := strings.TrimSpace(role)
	if trimmed == "" {
		return true
	}
	for _, marker := range []string{
		"依然", "正在", "還在", "已經", "一直", "似乎", "好像", "睡著", "醒來",
		"在門口", "在等", "等待", "離開", "站著", "坐著", "看著", "望著",
		"說話", "問道", "告訴", "沒有", "不會", "不是", "因為", "所以", "什麼", "怎麼",
		"這裡", "那裡", "門口等", "門口站",
	} {
		if strings.Contains(trimmed, marker) {
			return true
		}
	}
	if strings.HasSuffix(trimmed, "等") && utf8.RuneCountInString(trimmed) >= 3 {
		return true
	}
	return false
}

func stripLocationParenthetical(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexAny(s, "（("); idx > 0 {
		return strings.TrimSpace(s[:idx])
	}
	return s
}

func canonicalLocationKey(raw string) string {
	s := strings.ToLower(stripLocationParenthetical(raw))
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	switch s {
	case "港邊酒館", "星錨酒館", "酒館", "harbor tavern", "star anchor tavern", "tavern", "loc-harbor-tavern":
		return "loc:harbor_tavern"
	case "港邊酒館門口", "酒館門口", "港邊酒館門外", "酒館門外", "酒館的門口", "harbor tavern entrance", "tavern entrance":
		return "loc:harbor_tavern_entrance"
	case "港邊酒館二樓", "酒館二樓", "tavern upstairs":
		return "loc:harbor_tavern_upstairs"
	case "馬廄", "酒館馬廄", "stables", "tavern stables":
		return "loc:stables"
	case "迷霧森林", "misty forest", "loc-misty-forest":
		return "loc:misty_forest"
	case "迷霧精靈林", "精靈林", "misty elf woods", "loc-elf-woods":
		return "loc:misty_elf_woods"
	case "王都魔法塔", "魔法塔", "royal magic tower", "loc-magic-tower":
		return "loc:magic_tower"
	case "新農場", "new farm", "loc-new-farm":
		return "loc:new_farm"
	case "鐵匠鋪", "blacksmith", "loc-blacksmith":
		return "loc:blacksmith"
	default:
		return s
	}
}

// LocationsMatch compares two location names strictly using normalized canonical location keys
// and explicit aliases, isolating indoor hubs from adjacent sub-locations (e.g. "港邊酒館" vs "港邊酒館門口").
func LocationsMatch(a, b string) bool {
	ka := canonicalLocationKey(a)
	kb := canonicalLocationKey(b)
	if ka == "" || kb == "" {
		return false
	}
	return ka == kb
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
	wp := domain.DefaultMedievalWorldPack()
	return ApplySceneTransitionToRoomWithWorldAndRoster(rc, delta, content, starTs, cal, advanceClock, nil, &wp)
}

func ApplySceneTransitionToRoomWithWorld(
	rc *domain.RoomContext,
	delta *SceneTransitionDelta,
	content string,
	starTs int64,
	cal domain.CalendarConfig,
	advanceClock bool,
	wp *domain.WorldPack,
) (sceneChanged bool, newlySpawned []domain.NPC, npcChanged bool) {
	return ApplySceneTransitionToRoomWithWorldAndRoster(rc, delta, content, starTs, cal, advanceClock, nil, wp)
}

func ApplySceneTransitionToRoomWithWorldAndRoster(
	rc *domain.RoomContext,
	delta *SceneTransitionDelta,
	content string,
	starTs int64,
	cal domain.CalendarConfig,
	advanceClock bool,
	worldNPCs []domain.NPC,
	wp *domain.WorldPack,
) (sceneChanged bool, newlySpawned []domain.NPC, npcChanged bool) {
	if rc == nil || delta == nil {
		return false, nil, false
	}

	worldID := rc.WorldID
	if worldID == "" && wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	defaultRace := "人類"
	defaultOrigin := "旅人"
	if wp != nil {
		defaultRace = wp.DefaultRaceLabel()
		defaultOrigin = wp.OriginFallbackLabel()
	}

	prevLoc := rc.Scene.Location
	locationChanged := false

	if delta.IsTransition {
		if delta.Location != "" && !isOutOfWorldTextWithWorld(delta.Location, wp) && !LocationsMatch(delta.Location, rc.Scene.Location) {
			rc.Scene.Location = delta.Location
			rc.Scene.LocationID = ""
			rc.Scene.LocationSubtitle = ""
			rc.Scene.LocationSubtitleTranslations = nil
			rc.Scene.LocationTranslations = nil
			rc.Scene.LocationVisualURL = ""
			rc.Scene.LocationStatus = ""
			rc.Scene.LocationStatusLabel = ""
			rc.Scene.LocationSummary = ""
			rc.Scene.MapIcon = ""
			locationChanged = true
			sceneChanged = true
		}
		if delta.Weather != "" && !isOutOfWorldTextWithWorld(delta.Weather, wp) && delta.Weather != rc.Scene.Weather {
			rc.Scene.Weather = delta.Weather
			sceneChanged = true
		}
		if delta.Atmosphere != "" && !isOutOfWorldTextWithWorld(delta.Atmosphere, wp) && delta.Atmosphere != rc.Scene.Atmosphere {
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

	// Process explicit companion recruitment (before mobility) and dismissal / parting ways
	compAssigned := make(map[string]bool, len(delta.CompanionNPCIDs))
	if len(delta.CompanionNPCIDs) > 0 {
		compSet := make(map[string]bool, len(delta.CompanionNPCIDs))
		for _, id := range delta.CompanionNPCIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" {
				compSet[trimmed] = true
			}
		}
		for i := range rc.NPCs {
			npc := &rc.NPCs[i]
			if !compSet[npc.ID] && !isNPCAliasInList(*npc, delta.CompanionNPCIDs) {
				continue
			}
			if !npc.IsAliveAt(starTs) {
				continue
			}
			npc.ClearDepartureState()
			npc.Mobility = domain.NPCMobilityCompanion
			if npc.CompanionTier == "" {
				if npc.EffectiveEntityKind() == domain.NPCEntityKindCreature || npc.InitialAcquaintanceStatus == domain.AcquaintanceTrusted {
					npc.CompanionTier = domain.CompanionTierBonded
				} else {
					npc.CompanionTier = domain.CompanionTierQuest
				}
			}
			if purpose := strings.TrimSpace(delta.CompanionPurposes[npc.ID]); purpose != "" {
				npc.CompanionPurpose = purpose
			} else if purpose := strings.TrimSpace(delta.CompanionPurposes[npc.Name]); purpose != "" {
				npc.CompanionPurpose = purpose
			}
			npc.IsActive = true
			npc.IsEngaged = true
			npc.EngagedOrder = nextNPCEngagedOrder()
			npc.Location = rc.Scene.Location
			compAssigned[npc.ID] = true
			npcChanged = true
		}
	}
	if len(delta.DepartedNPCIDs) > 0 {
		depSet := make(map[string]bool, len(delta.DepartedNPCIDs))
		for _, id := range delta.DepartedNPCIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" {
				depSet[trimmed] = true
			}
		}
		for i := range rc.NPCs {
			npc := &rc.NPCs[i]
			if compAssigned[npc.ID] {
				continue
			}
			if !depSet[npc.ID] && !depSet[npc.Name] && !isNPCAliasInList(*npc, delta.DepartedNPCIDs) {
				continue
			}
			if npc.EffectiveMobility() == domain.NPCMobilityCompanion {
				npc.Mobility = domain.NPCMobilityAnchored
				if npc.HomeLocation == "" {
					npc.HomeLocation = prevLoc
				}
			}
			dest := strings.TrimSpace(delta.DepartedDestinations[npc.ID])
			if dest == "" {
				dest = strings.TrimSpace(delta.DepartedDestinations[npc.Name])
			}
			if dest != "" && (isOutOfWorldTextWithWorld(dest, wp) || LocationsMatch(dest, rc.Scene.Location)) {
				dest = ""
			}
			npc.MarkDepartedInScene(fallbackStr(prevLoc, rc.Scene.Location), dest, starTs)
			npcChanged = true
		}
	}

	if locationChanged {
		rc.LocationHistory = appendLocationHistory(rc.LocationHistory, rc.Scene.Location)
		if applyLocationMobilityToNPCs(rc, prevLoc, rc.Scene.Location, delta.EngagedNPCNames) {
			npcChanged = true
		}
	}

	targetLoc := rc.Scene.Location
	if delta.Location != "" && !isOutOfWorldTextWithWorld(delta.Location, wp) {
		targetLoc = delta.Location
	}

	// Cross-scene coreference reactivation: move existing NPCs referenced by delta.ReactivatedNPCIDs
	// ONLY when they belong to this scene or explicitly arrived/appeared here (never teleport absent NPCs on mere inquiry/mention).
	if len(delta.ReactivatedNPCIDs) > 0 {
		reactSet := make(map[string]bool, len(delta.ReactivatedNPCIDs))
		for _, id := range delta.ReactivatedNPCIDs {
			if id != "" {
				reactSet[id] = true
			}
		}
		for i := range rc.NPCs {
			npc := &rc.NPCs[i]
			if !reactSet[npc.ID] || !npc.IsAliveAt(starTs) {
				continue
			}
			lastLoc := fallbackStr(npc.Location, npc.HomeLocation)
			if npc.EffectiveMobility() == domain.NPCMobilityAnchored && npc.HomeLocation != "" {
				lastLoc = npc.HomeLocation
			}
			remoteLocMismatch := lastLoc != "" && targetLoc != "" && !LocationsMatch(lastLoc, targetLoc)
			if remoteLocMismatch && !hasExplicitArrivalCueForNPC(content, *npc) {
				continue
			}
			if npc.EffectiveMobility() == domain.NPCMobilityAnchored && npc.HomeLocation != "" && !LocationsMatch(npc.HomeLocation, targetLoc) && !locationChanged {
				continue
			}
			npc.ClearDepartureState()
			npc.IsActive = true
			npc.Location = targetLoc
			if npc.IsDynamic && npc.EffectiveMobility() != domain.NPCMobilityAnchored {
				npc.HomeLocation = targetLoc
			}
			if npc.EffectiveMobility() == domain.NPCMobilityTransient && starTs > 0 {
				if npc.ActiveUntilStarTimestamp < starTs+12*60 {
					npc.ActiveUntilStarTimestamp = starTs + 12*60
				}
			}
			if isNPCAliasInList(*npc, delta.EngagedNPCNames) || isNPCAliasInList(*npc, delta.RespondingNPCNames) {
				npc.IsEngaged = true
				npc.EngagedOrder = nextNPCEngagedOrder()
			}
			npcChanged = true
		}
	}

	newlySpawnedIDs := make(map[string]bool)
	// Dynamic NPC Spawning (worldview-guarded, deduplicated, strictly cognitively isolated)
	if len(delta.SpawnedNPCs) > 0 {
		added := 0
		for _, spec := range delta.SpawnedNPCs {
			if added >= 3 {
				break
			}
			name := strings.TrimSpace(spec.Name)
			if isReservedPlayerOrGenericNPCName(name, wp) {
				synthZH, synthEN := synthesizeContextualNPCName(spec, targetLoc, wp)
				if synthZH != "" {
					name = synthZH
					spec.Name = synthZH
				}
				if isReservedPlayerOrGenericNPCName(spec.CanonicalName, wp) || strings.TrimSpace(spec.CanonicalName) == "" {
					spec.CanonicalName = synthEN
				}
			} else if isReservedPlayerOrGenericNPCName(spec.CanonicalName, wp) {
				_, synthEN := synthesizeContextualNPCName(spec, targetLoc, wp)
				spec.CanonicalName = synthEN
			}
			if name == "" || isReservedPlayerOrGenericNPCName(name, wp) || isNarrativeClauseNotNPCName(name) || isOutOfWorldTextWithWorld(name, wp) || isOutOfWorldTextWithWorld(spec.RPGClass, wp) || isOutOfWorldTextWithWorld(spec.Race, wp) || isOutOfWorldTextWithWorld(spec.PersonaPrompt, wp) || isOutOfWorldTextWithWorld(spec.AppearanceSummary, wp) {
				continue
			}
			// Check exact/class match AND cross-scene coreference against ALL room NPCs (including departed/inactive)
			if idx := findMatchingNPCIndex(rc.NPCs, name, targetLoc, spec.RPGClass); idx >= 0 {
				ex := &rc.NPCs[idx]
				exLoc := fallbackStr(ex.Location, ex.HomeLocation)
				if ex.EffectiveMobility() == domain.NPCMobilityAnchored && ex.HomeLocation != "" {
					exLoc = ex.HomeLocation
				}
				remoteMismatch := exLoc != "" && targetLoc != "" && !LocationsMatch(exLoc, targetLoc)
				if ex.IsAliveAt(starTs) && (!remoteMismatch || hasExplicitArrivalCueForNPC(content, *ex)) {
					if !ex.IsActive || !LocationsMatch(ex.Location, targetLoc) {
						ex.ClearDepartureState()
						ex.IsActive = true
						ex.Location = targetLoc
						if ex.IsDynamic && ex.EffectiveMobility() != domain.NPCMobilityAnchored {
							ex.HomeLocation = targetLoc
						}
						npcChanged = true
					}
				}
				continue
			}
			if idx := findCoreferentNPCIndex(rc.NPCs, name, spec, targetLoc, wp); idx >= 0 {
				ex := &rc.NPCs[idx]
				exLoc := fallbackStr(ex.Location, ex.HomeLocation)
				if ex.EffectiveMobility() == domain.NPCMobilityAnchored && ex.HomeLocation != "" {
					exLoc = ex.HomeLocation
				}
				remoteMismatch := exLoc != "" && targetLoc != "" && !LocationsMatch(exLoc, targetLoc)
				if ex.IsAliveAt(starTs) && (!remoteMismatch || hasExplicitArrivalCueForNPC(content, *ex)) {
					ex.ClearDepartureState()
					ex.IsActive = true
					ex.Location = targetLoc
					if ex.IsDynamic && ex.EffectiveMobility() != domain.NPCMobilityAnchored {
						ex.HomeLocation = targetLoc
					}
					if isNPCAliasInList(*ex, delta.EngagedNPCNames) {
						ex.IsEngaged = true
						ex.EngagedOrder = nextNPCEngagedOrder()
					}
					npcChanged = true
				}
				continue
			}
			// World-wide deduplication across all rooms in world_id to prevent clone spawns
			if len(worldNPCs) > 0 {
				if wIdx := findMatchingNPCIndex(worldNPCs, name, targetLoc, spec.RPGClass); wIdx >= 0 {
					wn := worldNPCs[wIdx]
					wnLoc := fallbackStr(wn.Location, wn.HomeLocation)
					remoteMismatch := wnLoc != "" && targetLoc != "" && !LocationsMatch(wnLoc, targetLoc)
					if remoteMismatch && !hasExplicitArrivalCueForNPC(content, wn) {
						continue
					}
					if wn.IsAliveAt(starTs) && (wn.DiscoveredStarTimestamp == 0 || wn.DiscoveredStarTimestamp <= starTs) {
						attached := wn.Clone()
						attached.ClearDepartureState()
						attached.IsActive = true
						attached.Location = targetLoc
						if isNPCAliasInList(attached, delta.EngagedNPCNames) || isNPCAliasInList(attached, delta.RespondingNPCNames) {
							attached.IsEngaged = true
							attached.EngagedOrder = nextNPCEngagedOrder()
						}
						rc.NPCs = append(rc.NPCs, attached)
						npcChanged = true
					}
					continue
				}
			}

			npcID := "npc-dyn-" + strings.ToLower(domain.NewULID())
			isCreature, resolvedRace := resolveCreatureSpecWithWorld(name, spec, wp)
			if resolvedRace == "" {
				resolvedRace = fallbackStr(spec.Race, defaultRace)
			}

			var (
				rpgClass        string
				prof            *domain.NPCPersonalityProfile
				anomalies       []domain.NPCAnomaly
				surfacePersona  string
				lifeGoal        string
				speakingStyle   string
				outwardDemeanor string
				innerMotivation string
				entityKind      = domain.NPCEntityKindSentient
				canSpeak        = true
				personalitySeed = DerivePersonalitySeed(npcID)
			)

			if isCreature {
				entityKind = domain.NPCEntityKindCreature
				canSpeak = false
				rpgClass = ""
				speakingStyle = ""
				outwardDemeanor = fallbackStr(strings.TrimSpace(spec.OutwardDemeanor), fallbackStr(strings.TrimSpace(spec.AppearanceSummary), "警戒時毛髮微豎、夾尾低鳴，透過肢體與聲音反應"))
				innerMotivation = fallbackStr(strings.TrimSpace(spec.InnerMotivation), "guarded around unfamiliar scents; seeks safety or food")
				prof = &domain.NPCPersonalityProfile{
					Courage: 45, Suspicion: 50, Proactivity: 55, Altruism: 50, Extroversion: 40, Directness: 90,
					SuspicionLevel: 50, Warmth: 45, Curiosity: 60,
				}
			} else {
				rpgClass = fallbackStr(spec.RPGClass, defaultOrigin)
				prof, anomalies = RollNPCPersonality(wp, rpgClass+" "+name, personalitySeed)
				if len(spec.Traits) > 0 {
					prof.Traits = append([]string(nil), spec.Traits...)
				}
				surfacePersona = prof.SurfacePersona
				lifeGoal = strings.TrimSpace(spec.LifeGoal)
				speakingStyle = fallbackStr(spec.SpeakingStyle, "自然親切")
				outwardDemeanor = strings.TrimSpace(spec.OutwardDemeanor)
				innerMotivation = fallbackStr(strings.TrimSpace(spec.InnerMotivation), lifeGoal)
			}

			mobility := resolveSpawnedMobility(spec.Mobility)
			activeSlots := normalizeTimeSlots(spec.ActiveTimeSlots)
			var activeUntilTs int64
			if mobility == domain.NPCMobilityTransient {
				if len(activeSlots) == 0 {
					activeSlots = inferTransientTimeSlots(rc.Scene.TimeOfDay, name, rpgClass, isCreature)
				}
				if starTs > 0 {
					activeUntilTs = starTs + 18*60
				}
			}

			canonicalName := strings.TrimSpace(spec.CanonicalName)
			if canonicalName == "" && isPureASCII(name) {
				canonicalName = name
			}
			var npcTranslations map[string]string
			if len(spec.Translations) > 0 {
				npcTranslations = make(map[string]string, len(spec.Translations)+2)
				for k, v := range spec.Translations {
					if trimmedV := strings.TrimSpace(v); trimmedV != "" {
						npcTranslations[domain.NormalizeLocale(k)] = trimmedV
					}
				}
			}
			if canonicalName != "" {
				if npcTranslations == nil {
					npcTranslations = make(map[string]string, 2)
				}
				if _, ok := npcTranslations[domain.DefaultLocale]; !ok {
					npcTranslations[domain.DefaultLocale] = canonicalName
				}
			}

			resolvedGender, resolvedBodyType, resolvedSizeTier, charmProf := ResolveSpawnedNPCPhysicalAndCharm(spec, resolvedRace, entityKind, rpgClass, personalitySeed, wp)
			initAcq, initAff, initRelFact := ResolveSpawnedNPCInitialRelationship(spec)
			var mobProfile *domain.MobilityProfile
			if entityKind == domain.NPCEntityKindCreature {
				mobProfile = domain.RollCreatureMobilityProfile(resolvedRace, name+" "+spec.AppearanceSummary, npcID, wp)
			}

			rawSeedEN := strings.TrimSpace(spec.AppearanceSeedEN)
			initAttireEN := strings.TrimSpace(spec.InitialAttireEN)
			if initAttireEN == "" && rawSeedEN != "" {
				initAttireEN = ExtractMutableVisualCues(rawSeedEN)
			}
			cleanSeedEN := SanitizeImmutableSeedPrompt(rawSeedEN)

			var raceRec domain.WorldRace
			if wp != nil {
				if r, ok := wp.FindRace(resolvedRace); ok {
					raceRec = r
				}
			}
			adultH, adultW, baseAttrs := domain.RollAttributesAndPhysical(raceRec, entityKind, rpgClass, resolvedBodyType, npcID, nil)
			appProf, mutApp := domain.RollAppearanceProfile(raceRec, entityKind, resolvedGender, resolvedBodyType, spec.AppearanceSummary, adultH, npcID, nil, nil)
			if mutCues := domain.BuildMutableAppearanceTraitsEN(&mutApp); len(mutCues) > 0 && initAttireEN == "" {
				initAttireEN = strings.Join(mutCues, ", ")
			}

			initNPCRels := resolveSpawnedInitialNPCRelations(spec.InitialNPCRelations, npcID, rc.NPCs, worldNPCs, starTs)
			autoAliases := buildCombinedSpawnAliases(name, canonicalName, spec.Aliases)

			newNPC := domain.NPC{
				ID:                        npcID,
				WorldID:                   worldID,
				CanonicalName:             canonicalName,
				Name:                      name,
				Translations:              npcTranslations,
				Aliases:                   autoAliases,
				Race:                      resolvedRace,
				Gender:                    resolvedGender,
				BodyType:                  resolvedBodyType,
				SizeTier:                  resolvedSizeTier,
				AdultHeightCM:             adultH,
				AdultWeightKG:             adultW,
				BaseAttributes:            &baseAttrs,
				AppearanceProfile:         &appProf,
				InitialMutableAppearance:  &mutApp,
				EntityKind:                entityKind,
				CanSpeak:                  domain.BoolPtr(canSpeak),
				RPGClass:                  rpgClass,
				PersonaPrompt:             fallbackStr(spec.PersonaPrompt, fmt.Sprintf("在%s活動的%s。", targetLoc, name)),
				SpeakingStyle:             speakingStyle,
				OutwardDemeanor:           outwardDemeanor,
				InnerMotivation:           innerMotivation,
				LifeGoal:                  lifeGoal,
				CurrentActivity:           fallbackStr(strings.TrimSpace(spec.CurrentActivity), defaultDynamicNPCActivity(name, rpgClass, targetLoc, canSpeak)),
				ShortTermGoal:             strings.TrimSpace(spec.ShortTermGoal),
				ActivityState:             strings.TrimSpace(spec.ActivityState),
				SurfacePersona:            surfacePersona,
				Anomalies:                 anomalies,
				Mobility:                  mobility,
				CompanionTier:             normalizeCompanionTier(spec.CompanionTier, mobility, entityKind, initAcq),
				CompanionPurpose:          strings.TrimSpace(spec.CompanionPurpose),
				MobilityProfile:           mobProfile,
				ActiveTimeSlots:           activeSlots,
				ActiveUntilStarTimestamp:  activeUntilTs,
				HomeLocation:              targetLoc,
				AppearanceSummary:         fallbackStr(spec.AppearanceSummary, fmt.Sprintf("出現在%s的%s", targetLoc, name)),
				AppearanceSeedPrompt:      cleanSeedEN,
				InitialAttireEN:           initAttireEN,
				VisualSeed:                DeriveVisualSeed(npcID),
				IsDynamic:                 true,
				SpawnedRoomID:             rc.RoomID,
				Location:                  targetLoc,
				IsActive:                  true,
				IsEngaged:                 isSpawnedNPCEngagedWithWorld(name, spec, delta.EngagedNPCNames, content, wp),
				Mood:                      "平靜",
				DiscoveredStarTimestamp:   starTs,
				PersonalityProfile:        prof,
				CharmProfile:              charmProf,
				InitialAcquaintanceStatus: initAcq,
				InitialAffinity:           initAff,
				InitialRelationshipFact:   initRelFact,
				InitialNPCRelations:       initNPCRels,
			}
			AssignNPCAgeAndLifespan(&newNPC, spec.Age, starTs, personalitySeed, wp)
			for i := range newNPC.Anomalies {
				if strings.TrimSpace(newNPC.Anomalies[i].BackstoryEN) == "" {
					newNPC.Anomalies[i].BackstoryEN = BuildFallbackAnomalyBackstoryEN(newNPC, newNPC.Anomalies[i], wp)
				}
			}
			if newNPC.AppearanceSeedPrompt == "" {
				newNPC.AppearanceSeedPrompt = BuildDefaultAppearanceSeedPromptWithWorld(newNPC, wp)
			} else {
				newNPC.AppearanceSeedPrompt = BuildDefaultAppearanceSeedPromptWithWorld(newNPC, wp)
			}
			rc.NPCs = append(rc.NPCs, newNPC)
			newlySpawned = append(newlySpawned, newNPC)
			newlySpawnedIDs[newNPC.ID] = true
			npcChanged = true
			added++
		}
	}

	if markEngagedNPCsExcludingWithWorld(rc, content, delta.EngagedNPCNames, newlySpawnedIDs, wp) {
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
		mob := npc.EffectiveMobility()
		if mob == domain.NPCMobilityCompanion {
			if !npc.IsActive || npc.Location != nextLoc || !npc.IsEngaged {
				npc.IsActive = true
				npc.Location = nextLoc
				npc.IsEngaged = true
				changed = true
			}
			continue
		}

		anchorLoc := fallbackStr(npc.HomeLocation, prevLoc)
		if mob == domain.NPCMobilityTransient {
			anchorLoc = fallbackStr(npc.Location, npc.HomeLocation)
		}
		movedElsewhere := npc.DepartedToLocation != "" && !LocationsMatch(npc.DepartedToLocation, nextLoc)
		if LocationsMatch(anchorLoc, nextLoc) && !movedElsewhere && npc.IsScheduledActiveAt(rc.Scene.StarTimestamp, rc.Scene.TimeOfDay, false) {
			wasInactive := !npc.IsActive
			// If a transient NPC had already explicitly departed earlier (or their routine window rotated out while player was away),
			// do not silently pop them back in unless explicitly addressed on re-entry.
			if mob == domain.NPCMobilityTransient && wasInactive &&
				(npc.DepartedStarTimestamp > 0 || npc.HasRoutineSlotExpired(rc.Scene.TimeOfDay)) &&
				!isNPCAliasInList(*npc, engagedNames) {
				if npc.DepartedFromLocation != "" && !LocationsMatch(npc.DepartedFromLocation, nextLoc) {
					npc.DepartedFromLocation = ""
				}
				continue
			}
			npc.ClearDepartureState()
			npc.IsActive = true
			npc.Location = nextLoc
			if wasInactive {
				// Upon returning to an anchored/present NPC's location, narrator introduces them unless directly addressed
				npc.IsEngaged = isNPCAliasInList(*npc, engagedNames)
				if npc.IsEngaged {
					npc.EngagedOrder = nextNPCEngagedOrder()
				}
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

// ApplyNPCScheduleAndLocationFilter updates in-memory NPC presence strictly for the viewer's
// current location, StarTimestamp T, TimeOfDay, and per-character relationships (zero DB mutation).
func ApplyNPCScheduleAndLocationFilter(
	rc *domain.RoomContext,
	asOfStarTs int64,
	timeOfDay string,
	rels map[string]*domain.NPCPlayerRelationship,
	wp *domain.WorldPack,
) bool {
	return ApplyNPCScheduleAndLocationFilterWithTimeline(rc, asOfStarTs, timeOfDay, rels, wp, nil, nil)
}

// ApplyNPCScheduleAndLocationFilterWithTimeline applies schedule, location, and single-world
// NPC timeline overrides (e.g. NPCs currently traveling with another character at <= T).
func ApplyNPCScheduleAndLocationFilterWithTimeline(
	rc *domain.RoomContext,
	asOfStarTs int64,
	timeOfDay string,
	rels map[string]*domain.NPCPlayerRelationship,
	wp *domain.WorldPack,
	travelingElsewhere map[string]bool,
	locationOverrides map[string]string,
) bool {
	if rc == nil || len(rc.NPCs) == 0 {
		return false
	}
	changed := false
	curLoc := strings.TrimSpace(rc.Scene.Location)
	slot := normalizeTransitionTimeOfDay(timeOfDay)
	if slot == "" && rc.Scene.StarTime != nil {
		slot = normalizeTransitionTimeOfDay(rc.Scene.StarTime.TimeOfDay())
	}

	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		// Normalize legacy dynamic creature records (e.g. "小白狗" with race="犬類" / entity_kind="" or mis-tagged sentient)
		if npc.IsDynamic {
			rawRace := strings.TrimSpace(npc.Race)
			rawKind := strings.TrimSpace(npc.EntityKind)
			if rawKind == "" {
				if isCreature, cRace := inferCreatureFromText(npc.Name+" "+rawRace+" "+npc.AppearanceSummary, wp); isCreature {
					npc.EntityKind = domain.NPCEntityKindCreature
					npc.CanSpeak = domain.BoolPtr(false)
					if cRace != "" {
						npc.Race = cRace
					}
					npc.RPGClass = ""
				}
			} else if strings.EqualFold(rawRace, "犬類") || strings.EqualFold(rawRace, "canine") ||
				(wp != nil && wp.IsCreatureRace(rawRace) && npc.EffectiveEntityKind() != domain.NPCEntityKindCreature) {
				npc.EntityKind = domain.NPCEntityKindCreature
				npc.CanSpeak = domain.BoolPtr(false)
				if _, cRace := inferCreatureFromText(npc.Name+" "+rawRace+" "+npc.AppearanceSummary, wp); cRace != "" {
					npc.Race = cRace
				}
				npc.RPGClass = ""
			}
		}

		mob := npc.EffectiveMobility()
		hasDeepEngagement := false
		if rel := rels[npc.ID]; rel != nil {
			if rel.Affinity >= 25 || rel.AcquaintanceStatus == domain.AcquaintanceFamiliar || rel.AcquaintanceStatus == domain.AcquaintanceTrusted {
				hasDeepEngagement = true
			}
		}

		if travelingElsewhere[npc.ID] {
			if npc.IsActive || npc.IsEngaged {
				npc.IsActive = false
				npc.IsEngaged = false
				changed = true
			}
			continue
		}

		if asOfStarTs > 0 && !npc.IsAliveAt(asOfStarTs) {
			if npc.IsActive || npc.IsEngaged {
				npc.IsActive = false
				npc.IsEngaged = false
				changed = true
			}
			continue
		}
		if asOfStarTs > 0 && npc.IsDynamic && npc.DiscoveredStarTimestamp > asOfStarTs {
			if npc.IsActive || npc.IsEngaged {
				npc.IsActive = false
				npc.IsEngaged = false
				changed = true
			}
			continue
		}

		if mob == domain.NPCMobilityCompanion {
			if curLoc != "" && (!npc.IsActive || npc.Location != curLoc) {
				npc.IsActive = true
				npc.Location = curLoc
				changed = true
			}
			continue
		}

		targetLoc := fallbackStr(npc.HomeLocation, npc.Location)
		if overrideLoc := strings.TrimSpace(locationOverrides[npc.ID]); overrideLoc != "" {
			targetLoc = overrideLoc
		} else if mob == domain.NPCMobilityTransient {
			targetLoc = fallbackStr(npc.Location, npc.HomeLocation)
		}
		locMatches := curLoc == "" || targetLoc == "" || LocationsMatch(targetLoc, curLoc)
		scheduleOK := npc.IsScheduledActiveAt(asOfStarTs, slot, hasDeepEngagement)
		alreadyDeparted := npc.DepartedStarTimestamp > 0
		shouldBeActive := locMatches && scheduleOK && !alreadyDeparted

		if shouldBeActive {
			if !npc.IsActive {
				npc.IsActive = true
				if curLoc != "" {
					npc.Location = curLoc
				}
				changed = true
			}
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
		for _, alias := range n.AllNames() {
			if strings.EqualFold(alias, normName) {
				return i
			}
		}
		if n.HomeLocation != "" && LocationsMatch(n.HomeLocation, location) {
			if rpgClass != "" && strings.EqualFold(n.RPGClass, rpgClass) && strings.Contains(n.Name, normName) {
				return i
			}
		}
	}
	return -1
}

func isNPCAliasInList(npc domain.NPC, candidates []string) bool {
	for _, alias := range npc.AllNames() {
		if isNPCNameInList(alias, candidates) {
			return true
		}
	}
	return false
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
	return markEngagedNPCsExcludingWithWorld(rc, content, llmEngaged, nil, nil)
}

func markEngagedNPCsWithWorld(rc *domain.RoomContext, content string, llmEngaged []string, wp *domain.WorldPack) bool {
	return markEngagedNPCsExcludingWithWorld(rc, content, llmEngaged, nil, wp)
}

func markEngagedNPCsExcludingWithWorld(rc *domain.RoomContext, content string, llmEngaged []string, excludeIDs map[string]bool, wp *domain.WorldPack) bool {
	changed := false
	trimmed := strings.TrimSpace(content)
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if !npc.IsPresentInScene() || npc.IsEngaged || excludeIDs[npc.ID] {
			continue
		}
		if isNPCAliasInList(*npc, llmEngaged) {
			npc.IsEngaged = true
			npc.NeglectRounds = 0
			npc.EngagedOrder = nextNPCEngagedOrder()
			changed = true
			continue
		}
		// Direct address check (skip if player merely "noticed" them without talking to them)
		if trimmed != "" && !isMereObservationOnly(trimmed) {
			shortMatched := false
			for _, alias := range npc.AllNames() {
				short := shortNPCAlias(alias)
				if short != "" && containsTermSafe(strings.ToLower(trimmed), strings.ToLower(short)) && !isCompoundRaceShadowed(trimmed, short, npc.Race, wp) {
					shortMatched = true
					break
				}
			}
			if shortMatched ||
				(isNPCAddressedInMessageWithWorld(*npc, trimmed, wp) && hasDialogueAddressCue(trimmed)) {
				npc.IsEngaged = true
				npc.NeglectRounds = 0
				npc.EngagedOrder = nextNPCEngagedOrder()
				changed = true
			}
		}
	}
	return changed
}

func isCompoundRaceShadowed(content, shortAlias, npcRace string, wp *domain.WorldPack) bool {
	if strings.TrimSpace(shortAlias) == "" {
		return false
	}
	pack := resolveWorldPackPtr(wp)
	allTerms := collectWorldRaceTerms(pack)
	lowerContent := strings.ToLower(content)
	if strings.TrimSpace(npcRace) != "" {
		// If content matches shortAlias directly once longer compound race names are stripped, it's NOT shadowed
		return !containsTermGuarded(lowerContent, shortAlias, allTerms)
	}
	return !containsTermGuarded(lowerContent, shortAlias, allTerms)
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
	for _, sep := range []string{"・", " · ", "·"} {
		if idx := strings.LastIndex(alias, sep); idx >= 0 {
			part := strings.TrimSpace(alias[idx+len(sep):])
			if part != "" {
				alias = part
				break
			}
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

func buildHeuristicSpawnedNPCWithWorld(role, loc string, wp *domain.WorldPack) SpawnedNPCSpec {
	role = strings.TrimSpace(role)
	race := "人類"
	defaultOrigin := "旅人"
	worldLabel := "當前世界"
	if wp != nil {
		race = wp.DefaultRaceLabel()
		defaultOrigin = wp.OriginFallbackLabel()
		if strings.TrimSpace(wp.DisplayName) != "" {
			worldLabel = wp.DisplayName
		}
	}
	rpgClass := role

	if wp != nil {
		// Prefer longer race labels first (e.g. 半精靈 before 精靈)
		bestLen := 0
		for _, r := range wp.Races {
			if r.Label != "" && strings.Contains(role, r.Label) && len(r.Label) > bestLen {
				bestLen = len(r.Label)
				race = r.Label
				rpgClass = defaultOrigin
			}
		}
		if bestLen == 0 {
			for _, alias := range wp.GenreRules.RoleAliases {
				if alias.Role != "" && strings.Contains(role, alias.Role) && alias.Race != "" {
					race = alias.Race
					break
				}
			}
		}
	}

	isCreature, cRace := inferCreatureFromText(role, wp)
	if !isCreature && wp != nil && wp.IsCreatureRace(race) {
		isCreature = true
	}
	if isCreature {
		if cRace != "" {
			race = cRace
		}
		return SpawnedNPCSpec{
			Name:              role,
			Race:              race,
			EntityKind:        domain.NPCEntityKindCreature,
			CanSpeak:          domain.BoolPtr(false),
			Mobility:          domain.NPCMobilityTransient,
			RPGClass:          "",
			AppearanceSummary: fmt.Sprintf("出現在%s的%s", loc, role),
			PersonaPrompt:     fmt.Sprintf("在%s活動的動物%s，依動物本能與周遭互動，不通人語。", loc, role),
			SpeakingStyle:     "",
			OutwardDemeanor:   "豎耳嗅聞、以肢體姿態與低鳴吠聲反應",
			InnerMotivation:   "guarded around unfamiliar scents; seeks safety or food",
			SuspicionLevel:    50,
		}
	}

	return SpawnedNPCSpec{
		Name:              role,
		Race:              race,
		EntityKind:        domain.NPCEntityKindSentient,
		CanSpeak:          domain.BoolPtr(true),
		Mobility:          domain.NPCMobilityTransient,
		RPGClass:          rpgClass,
		AppearanceSummary: fmt.Sprintf("出現在%s的%s", loc, role),
		PersonaPrompt:     fmt.Sprintf("在%s活動的%s，依「%s」世界觀與在場角色互動。", loc, role, worldLabel),
		SpeakingStyle:     "自然符合角色性格",
		LifeGoal:          fmt.Sprintf("在%s完成自己的目標", loc),
		SuspicionLevel:    50,
	}
}

func resolveSpawnedMobility(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case domain.NPCMobilityCompanion:
		return domain.NPCMobilityCompanion
	case domain.NPCMobilityAnchored, domain.NPCMobilityAnchoredResident:
		return domain.NPCMobilityAnchored
	default:
		return domain.NPCMobilityTransient
	}
}

func normalizeTimeSlots(slots []string) []string {
	var out []string
	seen := make(map[string]bool, len(slots))
	for _, s := range slots {
		norm := normalizeTransitionTimeOfDay(s)
		if norm != "" && !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

func inferTransientTimeSlots(currentTimeOfDay, name, rpgClass string, isCreature bool) []string {
	if isCreature {
		return []string{"清晨", "正午", "黃昏", "深夜"}
	}
	combined := name + " " + rpgClass
	if strings.Contains(combined, "酒客") || strings.Contains(combined, "醉漢") || strings.Contains(combined, "吟遊") {
		return []string{"黃昏", "深夜"}
	}
	cur := normalizeTransitionTimeOfDay(currentTimeOfDay)
	switch cur {
	case "清晨":
		return []string{"清晨", "正午"}
	case "正午":
		return []string{"正午", "黃昏"}
	case "黃昏":
		return []string{"黃昏", "深夜"}
	case "深夜":
		return []string{"黃昏", "深夜"}
	default:
		return []string{"清晨", "正午", "黃昏", "深夜"}
	}
}

func inferCreatureFromText(text string, wp *domain.WorldPack) (bool, string) {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false, ""
	}
	dogLabel := "狗"
	horseLabel := "馬"
	beastLabel := "野獸"
	if wp != nil {
		if r, ok := wp.FindRace("dog"); ok {
			dogLabel = r.Label
		}
		if r, ok := wp.FindRace("horse"); ok {
			horseLabel = r.Label
		}
		if r, ok := wp.FindRace("beast"); ok {
			beastLabel = r.Label
		}
	}
	for _, kw := range []string{"小白狗", "白狗", "黑狗", "黃狗", "小狗", "獵犬", "牧羊犬", "犬類", "狗", "hound", "puppy", "dog", "canine"} {
		if strings.Contains(lower, kw) {
			return true, dogLabel
		}
	}
	for _, kw := range []string{"戰馬", "馬匹", "白馬", "黑馬", "駿馬", "小馬", "horse", "steed", "mare", "stallion", "pony", "馬"} {
		// Avoid matching "馬廄" (stables) as a horse!
		cleaned := strings.ReplaceAll(lower, "馬廄", "")
		if strings.Contains(cleaned, kw) {
			return true, horseLabel
		}
	}
	for _, kw := range []string{"野獸", "野狼", "灰狼", "豺狼", "猛獸", "黑熊", "狐狸", "烏鴉", "老鷹", "wolf", "beast", "bear", "fox", "raven", "hawk", "boar"} {
		if strings.Contains(lower, kw) {
			return true, beastLabel
		}
	}
	return false, ""
}

func resolveCreatureSpecWithWorld(name string, spec SpawnedNPCSpec, wp *domain.WorldPack) (bool, string) {
	if strings.EqualFold(strings.TrimSpace(spec.EntityKind), domain.NPCEntityKindCreature) || (spec.CanSpeak != nil && !*spec.CanSpeak) {
		if wp != nil && wp.IsCreatureRace(spec.Race) {
			if r, ok := wp.FindRace(spec.Race); ok {
				return true, r.Label
			}
		}
		if _, cRace := inferCreatureFromText(name+" "+spec.Race+" "+spec.AppearanceSummary, wp); cRace != "" {
			return true, cRace
		}
		if wp != nil {
			if r, ok := wp.FindRace("beast"); ok {
				return true, r.Label
			}
		}
		return true, "野獸"
	}
	// Respect explicit sentient + speaking designations (e.g. a talking wolf-form wind spirit)
	// so animal-appearance keywords never strip their intelligence or speech capability.
	if strings.EqualFold(strings.TrimSpace(spec.EntityKind), domain.NPCEntityKindSentient) && spec.CanSpeak != nil && *spec.CanSpeak {
		return false, strings.TrimSpace(spec.Race)
	}
	if wp != nil && wp.IsCreatureRace(spec.Race) {
		if r, ok := wp.FindRace(spec.Race); ok {
			return true, r.Label
		}
	}
	return inferCreatureFromText(name+" "+spec.Race+" "+spec.AppearanceSummary, wp)
}

func findCoreferentNPCIndex(npcs []domain.NPC, name string, spec SpawnedNPCSpec, targetLoc string, wp *domain.WorldPack) int {
	normName := strings.TrimSpace(name)
	defaultRace := "人類"
	if wp != nil {
		defaultRace = wp.DefaultRaceLabel()
	}
	specRace := strings.TrimSpace(spec.Race)
	if specRace == "" {
		if _, inferred := inferCreatureFromText(normName, wp); inferred != "" {
			specRace = inferred
		}
	}
	isCreature := (wp != nil && wp.IsCreatureRace(specRace)) || strings.EqualFold(spec.EntityKind, domain.NPCEntityKindCreature)
	for i, n := range npcs {
		if npcGenderMismatch(n.Name, normName) {
			continue
		}
		if hasConflictingVisualDescriptor(n.Name+" "+n.AppearanceSummary, normName+" "+spec.AppearanceSummary) {
			continue
		}
		for _, alias := range n.AllNames() {
			if strings.EqualFold(alias, normName) {
				return i
			}
			short := shortNPCAlias(alias)
			if short != "" && (strings.Contains(strings.ToLower(normName), strings.ToLower(short)) || strings.Contains(strings.ToLower(alias), strings.ToLower(normName))) {
				// Prevent distinct animals (e.g. "棕馬" vs "黑馬" / "馬2") from colliding on short suffix "馬"
				if isCreature && hasDistinctAnimalQualifier(n.Name, normName) {
					continue
				}
				return i
			}
		}
		// Generic race/species coreference (e.g. "精靈" -> "美麗的精靈", "白狗" -> "小白狗")
		// For creatures/mounts (e.g. two horses), do NOT merge if the new mention has distinct qualifiers or distinct descriptors.
		if n.Race != "" && n.Race != defaultRace && (strings.EqualFold(n.Race, specRace) || strings.Contains(normName, n.Race)) {
			if isCreature && hasDistinctAnimalQualifier(n.Name, normName) {
				continue
			}
			if n.IsPresentInScene() || LocationsMatch(n.Location, targetLoc) || LocationsMatch(n.HomeLocation, targetLoc) || n.IsDynamic {
				return i
			}
		}
	}
	return -1
}

func hasConflictingVisualDescriptor(a, b string) bool {
	la := strings.ToLower(a)
	lb := strings.ToLower(b)
	colorGroups := [][]string{
		{"黑", "black", "dark", "ebony"},
		{"白", "white", "snow", "ivory"},
		{"棕", "褐", "栗", "brown", "chestnut", "bay"},
		{"紅", "赤", "red", "crimson"},
		{"灰", "銀", "grey", "gray", "silver"},
		{"金", "黃", "gold", "golden", "blonde"},
	}
	groupOf := func(s string) int {
		for idx, g := range colorGroups {
			for _, kw := range g {
				if strings.Contains(s, kw) {
					return idx
				}
			}
		}
		return -1
	}
	ga := groupOf(la)
	gb := groupOf(lb)
	return ga >= 0 && gb >= 0 && ga != gb
}

func hasDistinctAnimalQualifier(existingName, newName string) bool {
	ea := strings.ToLower(strings.TrimSpace(existingName))
	eb := strings.ToLower(strings.TrimSpace(newName))
	if ea == "" || eb == "" || ea == eb {
		return false
	}
	if hasConflictingVisualDescriptor(ea, eb) {
		return true
	}
	// If newName contains "另一" / "second" / "another" / "戰馬" vs "挽馬", it explicitly denotes a separate animal
	for _, marker := range []string{"另一", "第二", "another", "second", "other", "戰馬", "挽馬", "小馬", "老馬"} {
		if strings.Contains(eb, marker) && !strings.Contains(ea, marker) {
			return true
		}
	}
	// If both have explicit non-generic prefixes (e.g. "棕馬" vs "棗馬")
	if len([]rune(ea)) >= 2 && len([]rune(eb)) >= 2 && !strings.Contains(ea, eb) && !strings.Contains(eb, ea) {
		return true
	}
	return false
}

func npcGenderMismatch(a, b string) bool {
	aFemale := strings.Contains(a, "女")
	aMale := strings.Contains(a, "男")
	bFemale := strings.Contains(b, "女")
	bMale := strings.Contains(b, "男")
	return (aFemale && bMale) || (aMale && bFemale)
}

func hasMatchingRoleInNPCsWithWorld(npcs []domain.NPC, spec SpawnedNPCSpec, wp *domain.WorldPack) bool {
	defaultRace := "人類"
	if wp != nil {
		defaultRace = wp.DefaultRaceLabel()
	}
	isCreature := (wp != nil && wp.IsCreatureRace(spec.Race)) || strings.EqualFold(spec.EntityKind, domain.NPCEntityKindCreature)
	for _, n := range npcs {
		if npcGenderMismatch(n.Name, spec.Name) {
			continue
		}
		if hasConflictingVisualDescriptor(n.Name+" "+n.AppearanceSummary, spec.Name+" "+spec.AppearanceSummary) {
			continue
		}
		matchedName := false
		for _, alias := range n.AllNames() {
			short := shortNPCAlias(alias)
			if strings.Contains(strings.ToLower(alias), strings.ToLower(spec.Name)) ||
				(short != "" && strings.Contains(strings.ToLower(spec.Name), strings.ToLower(short))) {
				if isCreature && hasDistinctAnimalQualifier(n.Name, spec.Name) {
					continue
				}
				matchedName = true
				break
			}
		}
		if matchedName {
			return true
		}
		if spec.Race != "" && spec.Race != defaultRace && strings.EqualFold(n.Race, spec.Race) {
			if isCreature && hasDistinctAnimalQualifier(n.Name, spec.Name) {
				continue
			}
			if n.IsPresentInScene() || n.IsDynamic {
				return true
			}
		}
	}
	return false
}

func isDirectlyAddressingNPCWithWorld(content, name string, spec SpawnedNPCSpec, wp *domain.WorldPack) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	defaultRace := "人類"
	defaultOrigin := "旅人"
	if wp != nil {
		defaultRace = wp.DefaultRaceLabel()
		defaultOrigin = wp.OriginFallbackLabel()
	}
	candidates := []string{}
	if short := shortNPCAlias(name); short != "" {
		candidates = append(candidates, short)
	}
	if name != "" && name != shortNPCAlias(name) {
		candidates = append(candidates, name)
	}
	if spec.Race != "" && spec.Race != defaultRace {
		candidates = append(candidates, spec.Race, "女"+spec.Race, "男"+spec.Race)
	}
	if spec.RPGClass != "" && spec.RPGClass != defaultOrigin {
		candidates = append(candidates, spec.RPGClass)
	}
	if wp != nil {
		for _, alias := range wp.GenreRules.RoleAliases {
			kw := strings.TrimSpace(alias.Keyword)
			if kw != "" && (alias.Role == name || (spec.Race != "" && alias.Race == spec.Race)) {
				candidates = append(candidates, kw)
			}
		}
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
		for _, engVerb := range []string{"greet ", "hello ", "hi ", "hey ", "talk to ", "speak to ", "approach ", "approached ", "walked over to "} {
			if strings.Contains(lower, engVerb+tLower) ||
				strings.Contains(lower, engVerb+"the "+tLower) ||
				strings.Contains(lower, engVerb+"the female "+tLower) {
				return true
			}
		}
	}
	return false
}

func isSpawnedNPCEngagedWithWorld(name string, spec SpawnedNPCSpec, engagedNames []string, content string, wp *domain.WorldPack) bool {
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
	if len(engagedNames) == 0 && !isMereObservationOnly(content) && isDirectlyAddressingNPCWithWorld(content, name, spec, wp) {
		return true
	}
	return false
}

// ResolveSpawnedNPCPhysicalAndCharm resolves persisted gender, body_type, size_tier, and base
// tri-axis charm/presence/threat values for a newly spawned NPC without exposing formulas.
func ResolveSpawnedNPCPhysicalAndCharm(
	spec SpawnedNPCSpec,
	resolvedRace string,
	entityKind string,
	rpgClass string,
	seed int64,
	wp *domain.WorldPack,
) (gender, bodyType, sizeTier string, charm *domain.NPCCharmProfile) {
	isCreature := entityKind == domain.NPCEntityKindCreature
	combinedText := strings.TrimSpace(spec.Name + " " + resolvedRace + " " + spec.AppearanceSummary + " " + spec.AppearanceSeedEN + " " + spec.InitialAttireEN + " " + spec.PersonaPrompt)
	lowerText := strings.ToLower(combinedText)

	rawGenderTrimmed := strings.ToLower(strings.TrimSpace(spec.Gender))
	gender = NormalizeBinaryGender(spec.Gender)
	if rawGenderTrimmed == "neutral" || rawGenderTrimmed == "中性" || rawGenderTrimmed == "非二元" || rawGenderTrimmed == "androgynous" {
		gender = "neutral"
	} else if gender == "" && !isCreature {
		gender = NormalizeBinaryGender(InferGenderFromText(combinedText))
	}

	bodyType = strings.TrimSpace(spec.BodyType)
	if bodyType == "" {
		switch {
		case strings.Contains(lowerText, "muscular") || strings.Contains(combinedText, "魁梧") || strings.Contains(combinedText, "壯碩"):
			bodyType = "muscular"
		case strings.Contains(lowerText, "slender") || strings.Contains(combinedText, "纖細") || strings.Contains(combinedText, "修長") || strings.Contains(combinedText, "窈窕"):
			bodyType = "slender"
		case strings.Contains(lowerText, "heavy") || strings.Contains(combinedText, "龐大") || strings.Contains(combinedText, "厚重") || strings.Contains(combinedText, "發福"):
			bodyType = "heavy"
		default:
			bodyType = "average"
		}
	}

	var raceRec domain.WorldRace
	hasRaceRec := false
	if wp != nil && resolvedRace != "" {
		raceRec, hasRaceRec = wp.FindRace(resolvedRace)
	}
	sizeTier = domain.NormalizeSizeTier(spec.SizeTier)
	if strings.TrimSpace(spec.SizeTier) == "" {
		switch {
		case strings.Contains(lowerText, "ancient dragon") || strings.Contains(lowerText, "elder dragon") || strings.Contains(combinedText, "古龍") || strings.Contains(combinedText, "巨型海怪"):
			sizeTier = domain.SizeTierColossal
		case strings.Contains(lowerText, "wyvern") || strings.Contains(lowerText, "dragon") || strings.Contains(combinedText, "巨龍") || strings.Contains(combinedText, "飛龍"):
			sizeTier = domain.SizeTierHuge
		case strings.Contains(lowerText, "bear") || strings.Contains(lowerText, "lion") || strings.Contains(lowerText, "tiger") || strings.Contains(lowerText, "warhorse") || strings.Contains(lowerText, "giant wolf") ||
			strings.Contains(combinedText, "熊") || strings.Contains(combinedText, "獅") || strings.Contains(combinedText, "虎") || strings.Contains(combinedText, "戰馬") || strings.Contains(combinedText, "巨狼"):
			sizeTier = domain.SizeTierLarge
		case isCreature && (strings.Contains(lowerText, "mouse") || strings.Contains(lowerText, "sparrow") || strings.Contains(lowerText, "rat") || strings.Contains(combinedText, "麻雀") || strings.Contains(combinedText, "松鼠") || strings.Contains(combinedText, "老鼠")):
			sizeTier = domain.SizeTierTiny
		case isCreature && (strings.Contains(lowerText, "cat") || strings.Contains(lowerText, "puppy") || strings.Contains(combinedText, "小狗") || strings.Contains(combinedText, "貓") || strings.Contains(combinedText, "狐")):
			sizeTier = domain.SizeTierSmall
		case hasRaceRec && strings.TrimSpace(raceRec.SizeTier) != "":
			sizeTier = domain.NormalizeSizeTier(raceRec.SizeTier)
		default:
			sizeTier = domain.SizeTierMedium
		}
	}

	baseAllure := 40
	basePresence := 35
	baseThreat := 25
	if hasRaceRec {
		if raceRec.BaseAllure > 0 {
			baseAllure = raceRec.BaseAllure
		}
		if raceRec.BasePresence > 0 {
			basePresence = raceRec.BasePresence
		}
		if raceRec.BaseThreat > 0 {
			baseThreat = raceRec.BaseThreat
		}
	}

	// Deterministic variance (+/- 6) from spawn seed so identical templates do not clone values
	if seed != 0 {
		s := int(seed % 100000)
		if s < 0 {
			s = -s
		}
		baseAllure += (s % 13) - 6
		basePresence += ((s / 3) % 13) - 6
		baseThreat += ((s / 7) % 13) - 6
	}

	// Narrative & species adjustments
	if strings.Contains(lowerText, "stunning") || strings.Contains(lowerText, "ethereal") || strings.Contains(lowerText, "beauty") ||
		strings.Contains(combinedText, "絕美") || strings.Contains(combinedText, "美麗") || strings.Contains(combinedText, "英俊") || strings.Contains(combinedText, "優雅") {
		baseAllure += 22
		basePresence += 8
	}
	if strings.Contains(lowerText, "knight") || strings.Contains(lowerText, "captain") || strings.Contains(lowerText, "noble") || strings.Contains(lowerText, "duke") ||
		strings.Contains(combinedText, "騎士") || strings.Contains(combinedText, "領主") || strings.Contains(combinedText, "隊長") || strings.Contains(combinedText, "長老") {
		basePresence += 20
		baseThreat += 16
	}
	if strings.Contains(lowerText, "mercenary") || strings.Contains(lowerText, "assassin") || strings.Contains(lowerText, "bandit") || strings.Contains(lowerText, "warrior") ||
		strings.Contains(combinedText, "傭兵") || strings.Contains(combinedText, "戰士") || strings.Contains(combinedText, "盜賊") || strings.Contains(combinedText, "刺客") {
		baseThreat += 24
	}
	if isCreature {
		baseAllure = 0
		switch sizeTier {
		case domain.SizeTierColossal:
			baseThreat = 95
			basePresence = 88
		case domain.SizeTierHuge:
			baseThreat = 85
			basePresence = 75
		case domain.SizeTierLarge:
			baseThreat = 70
			basePresence = 48
		case domain.SizeTierMedium:
			if strings.Contains(lowerText, "wolf") || strings.Contains(lowerText, "boar") || strings.Contains(combinedText, "狼") || strings.Contains(combinedText, "野豬") {
				baseThreat = 48
			} else {
				baseThreat = 22
			}
			basePresence = 25
		case domain.SizeTierSmall:
			baseThreat = 12
			basePresence = 15
		case domain.SizeTierTiny:
			baseThreat = 4
			basePresence = 8
		}
	}

	if spec.BaseAllure > 0 {
		baseAllure = spec.BaseAllure
	}
	if spec.BasePresence > 0 {
		basePresence = spec.BasePresence
	}
	if spec.BaseThreat > 0 {
		baseThreat = spec.BaseThreat
	}
	if isCreature {
		baseAllure = 0
	}

	charm = &domain.NPCCharmProfile{
		BaseAllure:   domain.ClampScore0To100(baseAllure),
		BasePresence: domain.ClampScore0To100(basePresence),
		BaseThreat:   domain.ClampScore0To100(baseThreat),
	}
	return gender, bodyType, sizeTier, charm
}

// ResolveSpawnedNPCInitialRelationship extracts and validates story-driven initial relationship state
// for newly introduced family, friend, mentor, or arch-nemesis NPCs without guessing when unspecified.
func ResolveSpawnedNPCInitialRelationship(spec SpawnedNPCSpec) (acqStatus string, affinity *int, fact string) {
	rawStatus := strings.ToLower(strings.TrimSpace(spec.InitialAcquaintanceStatus))
	switch rawStatus {
	case domain.AcquaintanceStranger, domain.AcquaintanceAcquainted, domain.AcquaintanceFamiliar, domain.AcquaintanceTrusted, domain.AcquaintanceHostile:
		acqStatus = rawStatus
	case "met":
		acqStatus = domain.AcquaintanceAcquainted
	}

	if spec.InitialAffinity != nil {
		clamped := *spec.InitialAffinity
		if clamped > 100 {
			clamped = 100
		} else if clamped < -100 {
			clamped = -100
		}
		if clamped != 0 || acqStatus != "" || strings.TrimSpace(spec.InitialRelationshipFact) != "" {
			val := clamped
			affinity = &val
		}
	}

	fact = strings.TrimSpace(spec.InitialRelationshipFact)
	if fact != "" && acqStatus == "" {
		if affinity != nil && *affinity >= 45 {
			acqStatus = domain.AcquaintanceTrusted
		} else if affinity != nil && *affinity <= -35 {
			acqStatus = domain.AcquaintanceFamiliar
		} else {
			acqStatus = domain.AcquaintanceFamiliar
		}
	}
	return acqStatus, affinity, fact
}

func defaultDynamicNPCActivity(name, rpgClass, loc string, canSpeak bool) string {
	if !canSpeak {
		if loc != "" {
			return fmt.Sprintf("在%s一帶徘徊、警戒與覓食", loc)
		}
		return "在周圍環境中警戒與活動"
	}
	if rpgClass != "" && loc != "" {
		return fmt.Sprintf("以%s的身份在%s一帶忙碌與留意往來人潮", rpgClass, loc)
	}
	if loc != "" {
		return fmt.Sprintf("在%s處理手邊事務並觀察周遭動靜", loc)
	}
	return fmt.Sprintf("專注於手邊的日常事務（%s）", fallbackStr(name, "路人"))
}

func normalizeCompanionTier(raw, mobility, entityKind, acqStatus string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if clean == domain.CompanionTierBonded {
		return domain.CompanionTierBonded
	}
	if clean == domain.CompanionTierQuest {
		return domain.CompanionTierQuest
	}
	if mobility != domain.NPCMobilityCompanion {
		return ""
	}
	if entityKind == domain.NPCEntityKindCreature || acqStatus == domain.AcquaintanceTrusted {
		return domain.CompanionTierBonded
	}
	return domain.CompanionTierQuest
}

func isReservedPlayerOrGenericNPCName(raw string, wp *domain.WorldPack) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	switch lower {
	case "無名旅人", "nameless_traveler", "nameless traveler", "nameless", "旅人", "traveler", "traveller", "stranger", "路人", "unknown":
		return true
	}
	if wp != nil {
		for _, lbl := range []string{wp.DefaultActorLabel, wp.DefaultActorLabelEN, wp.DefaultOriginLabel, wp.DefaultOriginLabelEN} {
			t := strings.TrimSpace(lbl)
			if t != "" && strings.EqualFold(s, t) {
				return true
			}
		}
	}
	return false
}

func synthesizeContextualNPCName(spec SpawnedNPCSpec, targetLoc string, wp *domain.WorldPack) (string, string) {
	loc := strings.TrimSpace(targetLoc)
	app := strings.TrimSpace(spec.AppearanceSummary)
	rpgClass := strings.TrimSpace(spec.RPGClass)
	combined := strings.ToLower(app + " " + spec.AppearanceSeedEN + " " + spec.PersonaPrompt + " " + spec.Gender)

	noun := "身影"
	nounEN := "Figure"
	isFemale := strings.Contains(combined, "女") || strings.Contains(combined, "female") || strings.Contains(combined, "woman") || strings.Contains(combined, "girl")
	isMale := !isFemale && (strings.Contains(combined, "男") || strings.Contains(combined, "male") || strings.Contains(combined, "man") || strings.Contains(combined, "boy"))
	if isFemale {
		noun = "女子"
		nounEN = "Woman"
	} else if isMale {
		noun = "男子"
		nounEN = "Man"
	}

	appMod := ""
	appModEN := ""
	if strings.Contains(combined, "未穿") || strings.Contains(combined, "裸") || strings.Contains(combined, "赤裸") || strings.Contains(combined, "naked") || strings.Contains(combined, "nude") {
		appMod = "裸身"
		appModEN = "Bare-bodied "
	} else if strings.Contains(combined, "斗篷") || strings.Contains(combined, "cloak") {
		appMod = "披斗篷的"
		appModEN = "Cloaked "
	} else if strings.Contains(combined, "圍裙") || strings.Contains(combined, "apron") {
		appMod = "繫圍裙的"
		appModEN = "Aproned "
	} else if strings.Contains(combined, "傷") || strings.Contains(combined, "血") {
		appMod = "帶傷的"
		appModEN = "Wounded "
	}

	if rpgClass != "" && !isReservedPlayerOrGenericNPCName(rpgClass, wp) {
		zh := fmt.Sprintf("疑似%s的%s%s", rpgClass, appMod, noun)
		en := fmt.Sprintf("%s%s Suspected to Be a %s", appModEN, nounEN, rpgClass)
		if isPureASCII(rpgClass) {
			en = fmt.Sprintf("%s%s (%s?)", appModEN, nounEN, rpgClass)
		}
		return zh, strings.TrimSpace(en)
	}
	if loc != "" {
		zh := fmt.Sprintf("%s的%s%s", loc, fallbackStr(appMod, "陌生"), noun)
		en := fmt.Sprintf("%s%s at %s", fallbackStr(appModEN, "Unfamiliar "), nounEN, loc)
		return zh, strings.TrimSpace(en)
	}
	return fmt.Sprintf("陌生的%s%s", appMod, noun), strings.TrimSpace(fmt.Sprintf("Unfamiliar %s%s", appModEN, nounEN))
}

func hasExplicitArrivalCueForNPC(content string, npc domain.NPC) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	// Reject pure questions/searches like "馬拉你在這嗎？" or "你知道馬拉在哪嗎？"
	isInquiryOnly := (strings.Contains(lower, "嗎") || strings.Contains(lower, "在哪") || strings.Contains(lower, "where is") || strings.Contains(lower, "have you seen") || strings.Contains(lower, "is ") && strings.Contains(lower, " here")) &&
		!strings.Contains(lower, "走進") && !strings.Contains(lower, "進來") && !strings.Contains(lower, "出現") && !strings.Contains(lower, "依然在") && !strings.Contains(lower, "看到")
	if isInquiryOnly {
		return false
	}
	arrivalCues := []string{
		"走進", "走來", "走過來", "進來", "推門", "出現", "趕來", "抵達", "來到", "站出來", "依然在", "還在門口", "在門口等", "看到",
		"walked in", "walked over", "came in", "arrived", "appeared", "stepped in", "still waiting",
	}
	hasCue := false
	for _, cue := range arrivalCues {
		if strings.Contains(lower, cue) {
			hasCue = true
			break
		}
	}
	if !hasCue {
		return false
	}
	for _, alias := range npc.AllNames() {
		a := strings.ToLower(strings.TrimSpace(alias))
		if a != "" && strings.Contains(lower, a) {
			return true
		}
	}
	if npc.Race != "" && strings.Contains(lower, strings.ToLower(npc.Race)) {
		return true
	}
	return false
}

func buildCombinedSpawnAliases(name, canonicalName string, specAliases []string) []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		v := strings.TrimSpace(raw)
		if v == "" || isReservedPlayerOrGenericNPCName(v, nil) {
			return
		}
		k := strings.ToLower(v)
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		out = append(out, v)
	}
	for _, a := range specAliases {
		add(a)
	}
	for _, a := range domain.ExtractAutoSpokenAliases(name, canonicalName) {
		add(a)
	}
	return out
}

func resolveSpawnedInitialNPCRelations(
	specs []domain.InitialNPCRelationSeed,
	selfNPCID string,
	roomNPCs []domain.NPC,
	worldNPCs []domain.NPC,
	starTs int64,
) []domain.InitialNPCRelationSeed {
	if len(specs) == 0 {
		return nil
	}
	byID := make(map[string]domain.NPC, len(roomNPCs)+len(worldNPCs))
	all := make([]domain.NPC, 0, len(roomNPCs)+len(worldNPCs))
	for _, list := range [][]domain.NPC{roomNPCs, worldNPCs} {
		for _, n := range list {
			if n.ID == "" || n.ID == selfNPCID {
				continue
			}
			if _, ok := byID[n.ID]; !ok {
				byID[n.ID] = n
				all = append(all, n)
			}
		}
	}

	seenTarget := make(map[string]bool, len(specs))
	var out []domain.InitialNPCRelationSeed
	for _, sp := range specs {
		targetID := strings.TrimSpace(sp.TargetNPCID)
		targetName := strings.TrimSpace(sp.TargetNPCName)
		var targetNPC domain.NPC
		found := false
		if targetID != "" {
			if n, ok := byID[targetID]; ok {
				targetNPC = n
				found = true
			}
		}
		if !found && targetName != "" {
			var matches []domain.NPC
			for _, cand := range all {
				for _, al := range cand.AllNames() {
					if strings.EqualFold(strings.TrimSpace(al), targetName) {
						matches = append(matches, cand)
						break
					}
				}
			}
			// Only bind by name when unambiguous (exactly 1 match)
			if len(matches) == 1 {
				targetNPC = matches[0]
				targetID = targetNPC.ID
				found = true
			}
		}
		if !found || targetID == "" || targetID == selfNPCID || seenTarget[targetID] {
			continue
		}
		if starTs > 0 && !targetNPC.IsAliveAt(starTs) {
			continue
		}
		seenTarget[targetID] = true

		acq := strings.ToLower(strings.TrimSpace(sp.AcquaintanceStatus))
		switch acq {
		case domain.AcquaintanceAcquainted, domain.AcquaintanceFamiliar, domain.AcquaintanceTrusted, domain.AcquaintanceHostile:
		case "met", "friendly":
			acq = domain.AcquaintanceFamiliar
		case "close":
			acq = domain.AcquaintanceTrusted
		default:
			acq = domain.AcquaintanceAcquainted
		}
		var affPtr, trustPtr *int
		if sp.InitialAffinity != nil {
			v := domain.ClampAffinity(*sp.InitialAffinity)
			affPtr = &v
		}
		if sp.InitialTrust != nil {
			v := domain.ClampTrust(*sp.InitialTrust)
			trustPtr = &v
		}
		out = append(out, domain.InitialNPCRelationSeed{
			TargetNPCID:         targetID,
			TargetNPCName:       targetNPC.Name,
			AcquaintanceStatus:  acq,
			InitialAffinity:     affPtr,
			InitialTrust:        trustPtr,
			RelationshipSummary: strings.TrimSpace(sp.RelationshipSummary),
		})
	}
	return out
}
