package director

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/azurlanebob/go-chat/internal/domain"
)

const fallbackActorLabel = "無名旅人"

type ExtractedAddition struct {
	Target       string `json:"target"` // visible_equipment, appearance_notes, race, body_type, origins, titles, skills, passives, items, backstory
	Value        string `json:"value"`
	Status       string `json:"status"` // confirmed | suspected
	Note         string `json:"note"`
	FactCategory string `json:"fact_category"` // identity, skill, passive, equipment, story
}

type ExtractedTransition struct {
	Section  string `json:"section"` // titles, origins, visible_equipment, items, skills, passives
	OldValue string `json:"old_value"`
	NewValue string `json:"new_value"`
	Action   string `json:"action"` // replace | remove
	Note     string `json:"note"`
}

type ExtractedSuspicion struct {
	FactContent string `json:"fact_content"`
	CardTarget  string `json:"card_target"`
	CardValue   string `json:"card_value"`
	Note        string `json:"note"`
}

type ExtractionDelta struct {
	Skip        bool                  `json:"skip"`
	ClaimedName string                `json:"claimed_name"`
	Additions   []ExtractedAddition   `json:"additions"`
	Transitions []ExtractedTransition `json:"transitions"`
	Suspicions  []ExtractedSuspicion  `json:"suspicions"`
}

var trivialGreetings = map[string]bool{
	"早安": true, "午安": true, "晚安": true, "你好": true, "您好": true,
	"嗨": true, "哈囉": true, "嗯": true, "嗯嗯": true, "好": true,
	"好的": true, "了解": true, "謝謝": true, "感謝": true, "沒事": true,
	"走吧": true, "出發": true, "出發吧": true, "一群人出發了": true,
	"大家出發吧": true, "我們出發吧": true, "hi": true, "hello": true,
	"ok": true, "okay": true, "thanks": true,
}

// ShouldSkipExtraction applies a lightweight pre-filter to protect free LLM quotas
// from trivial greetings, fillers, and pure party-transition lines without self-assertions.
func ShouldSkipExtraction(content string) bool {
	cleaned := strings.TrimSpace(content)
	cleaned = strings.Trim(cleaned, "！!？?。.~～、，, ")
	if cleaned == "" {
		return true
	}
	lower := strings.ToLower(cleaned)
	if trivialGreetings[lower] {
		return true
	}
	if utf8.RuneCountInString(cleaned) < 4 {
		return true
	}
	// Pure party movement / scene transition without personal identity disclosures
	if (strings.Contains(cleaned, "一群人") || strings.Contains(cleaned, "大家一起")) &&
		!strings.Contains(cleaned, "我是") &&
		!strings.Contains(cleaned, "我叫") &&
		!strings.Contains(cleaned, "我有") &&
		!strings.Contains(cleaned, "我會") &&
		!strings.Contains(cleaned, "其實我") {
		return true
	}
	return false
}

func BuildExtractionPrompts(
	char *domain.PlayerCharacterContext,
	room domain.RoomContext,
	history []domain.Message,
	latestContent string,
	inRoomKnowledge map[string][]domain.NPCKnowledgeFact,
) (string, string) {
	return BuildExtractionPromptsWithWorld(char, room, history, latestContent, inRoomKnowledge, nil)
}

func BuildExtractionPromptsWithWorld(
	char *domain.PlayerCharacterContext,
	room domain.RoomContext,
	history []domain.Message,
	latestContent string,
	inRoomKnowledge map[string][]domain.NPCKnowledgeFact,
	wp *domain.WorldPack,
) (string, string) {
	worldLabel := "多題材動態敘事世界"
	if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		worldLabel = fmt.Sprintf("「%s」世界", wp.DisplayName)
	}
	worldContext := ""
	if wp != nil && strings.TrimSpace(wp.GenreRules.WorldPrompt) != "" {
		worldContext = "\n世界觀基準：" + strings.TrimSpace(wp.GenreRules.WorldPrompt)
	}
	actorLabel := fallbackActorLabel
	appearanceFallback := "一般長相"
	if wp != nil {
		actorLabel = wp.ActorFallbackLabel()
		appearanceFallback = wp.AppearanceNotesFallback()
	}

	systemPrompt := fmt.Sprintf(`你是%s的背景語意抽取引擎。%s
請閱讀「最近對話上下文」「玩家當前身份卡」與「玩家最新發言」，判斷玩家是否揭露了明確的自身新設定、姓名、外顯裝備、能力、經歷，或發生了實際轉職／物品轉交，或是與既定外觀／NPC 舊認知產生明顯矛盾。

【嚴格過濾鐵則】
1. 假設、玩笑、疑問、轉述他人、模糊未定（例如「要是我會某種絕技就好了」「你覺得我像不像…」「聽說某處有個…」）一律不可改卡！請回傳 {"skip": true}。
2. 主角 vs 他人嚴格隔離：僅抽取「玩家操控主角本人」明確獲得、穿戴、自稱或發生的設定；絕對禁止把場景旁白、其他在場 NPC（例如被害人、路人、護衛、同伴）的外觀、穿著／裸露狀態、受傷或遭遇抽進主角的身份卡或外顯裝備。
3. 支援上下文接續確認（例如 NPC 剛問「你會某項技能？」、玩家答「對，以前在學院／組織學過」➔ 可抽取對應 skill 與 origin）。
4. 不可刪除舊項目：身分轉變或送出／丟棄物品請填入 transitions，系統會自動標記為 historical 保留歷史。
5. 不可臆測未提及的設定；若設定有矛盾（例如外觀與自稱身分明顯反差，或與先前記憶衝突），請同時列入 suspicions。
6. titles 僅能填入正式稱號、頭銜、封號或外號（如「聖騎士」「屠龍者」）；嚴禁將衣著或裸露狀態（如「沒有穿衣服」「坦露的胸膛」）、身體特徵、人名或遭遇事件句填入 titles。
7. visible_equipment 與 items 僅能填入「單一」具體穿戴、手持或隨身攜帶的實體裝備／道具名稱（多件物品請拆成多筆獨立 additions，嚴禁用頓號「、」或逗號「，,」串接，也禁止寫成描述整句）；嚴禁將人物／NPC／護衛同伴（如「兩名女戰士護衛」）填入 items 或 visible_equipment。
8. 嚴禁將純身體部位、膚色、髮型、體態或裸露／未著衣物狀態（如「坦露的胸膛」「未著衣物」「沒有穿衣服」「小麥色皮膚」「傷疤」）填入 visible_equipment 或 items；僅屬主角本人的純身體外觀描述一律歸入 appearance_notes。
9. suspicions 僅能針對玩家身份卡或外顯裝備上「已存在」的條目標記疑點（或透過 fact_content 記錄在場 NPC 的觀察疑點），嚴禁藉 suspicions 憑空新增原本不存在的新稱號或物品。
10. 只輸出純 JSON，不要附加任何 Markdown 說明文字，格式如下：
{
  "skip": false,
  "claimed_name": "",
  "additions": [
    {"target": "titles|origins|skills|passives|items|visible_equipment|appearance_notes|race|body_type|backstory", "value": "...", "status": "confirmed|suspected", "note": "簡短脈絡", "fact_category": "identity|skill|passive|equipment|story"}
  ],
  "transitions": [
    {"section": "titles|origins|visible_equipment|items|skills|passives", "old_value": "舊項目", "new_value": "新項目或空字串", "action": "replace|remove", "note": "轉變或轉交脈絡"}
  ],
  "suspicions": [
    {"fact_content": "對在場 NPC 的觀察疑點描述", "card_target": "titles|origins|skills|items|visible_equipment", "card_value": "引起懷疑的設定值", "note": "矛盾點說明"}
  ]
}`, worldLabel, worldContext)

	var ub strings.Builder
	ub.WriteString(fmt.Sprintf("當前場景：%s（%s）\n", room.Scene.Location, room.Scene.Atmosphere))
	ub.WriteString("【玩家當前身份卡】\n")
	ub.WriteString(fmt.Sprintf("- 當前名稱快照：%s\n", fallbackStr(char.Name, actorLabel)))
	ub.WriteString(fmt.Sprintf("- 已知稱呼清單：%s\n", strings.Join(char.IdentityCard.Names.AllValues(), "、")))
	ub.WriteString(fmt.Sprintf("- 公開外觀：種族=%s；體形=%s；描述=%s；外顯裝備=%s\n",
		char.VisibilityProfile.Race,
		char.VisibilityProfile.BodyType,
		fallbackStr(char.VisibilityProfile.AppearanceNotes, appearanceFallback),
		strings.Join(char.VisibilityProfile.VisibleEquipment.ActiveValues(), "、"),
	))
	ub.WriteString(fmt.Sprintf("- 身分/出身：%s\n- 稱號：%s\n- 武技/魔法：%s\n- 被動特質：%s\n- 行囊：%s\n",
		strings.Join(char.IdentityCard.Origins.ActiveValues(), "、"),
		strings.Join(char.IdentityCard.Titles.ActiveValues(), "、"),
		strings.Join(char.IdentityCard.Skills.ActiveValues(), "、"),
		strings.Join(char.IdentityCard.Passives.ActiveValues(), "、"),
		strings.Join(char.IdentityCard.Items.ActiveValues(), "、"),
	))

	if len(inRoomKnowledge) > 0 {
		ub.WriteString("\n【在場 NPC 既有認知】\n")
		for _, npc := range room.NPCs {
			facts := inRoomKnowledge[npc.ID]
			if len(facts) == 0 {
				ub.WriteString(fmt.Sprintf("- %s：尚無私人認知\n", npc.Name))
				continue
			}
			selected := domain.SelectTieredNPCKnowledge(facts, 8, 8)
			snippets := make([]string, 0, len(selected))
			for _, f := range selected {
				snippets = append(snippets, fmt.Sprintf("[%s]%s", f.FactCategory, f.FactContent))
			}
			ub.WriteString(fmt.Sprintf("- %s：%s\n", npc.Name, strings.Join(snippets, "；")))
		}
	}

	ub.WriteString("\n【最近對話上下文】\n")
	start := 0
	if len(history) > 6 {
		start = len(history) - 6
	}
	for _, m := range history[start:] {
		ub.WriteString(fmt.Sprintf("[%s]: %s\n", m.SenderType, m.EffectiveText()))
	}
	ub.WriteString(fmt.Sprintf("\n【本輪玩家最新發言】\n%s\n", latestContent))

	return systemPrompt, ub.String()
}

func ParseExtractionDelta(raw string) (*ExtractionDelta, error) {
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
	// Tolerate leading/trailing commentary around a JSON object
	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			cleaned = cleaned[start : end+1]
		}
	}
	var delta ExtractionDelta
	if err := json.Unmarshal([]byte(cleaned), &delta); err != nil {
		return nil, err
	}
	return &delta, nil
}

// ApplyExtractionDelta applies extracted story changes to the character card (append-only with timestamps
// and suspected/historical states) and generates per-NPC knowledge records for active in-room NPCs.
func ApplyExtractionDelta(
	char *domain.PlayerCharacterContext,
	delta *ExtractionDelta,
	room domain.RoomContext,
	senderID string,
	nowRFC3339 string,
) (*domain.PlayerCharacterContext, []domain.CharacterCardChange, []domain.NPCKnowledgeFact, bool) {
	return ApplyExtractionDeltaWithWorld(char, delta, room, senderID, nowRFC3339, nil)
}

func ApplyExtractionDeltaWithWorld(
	char *domain.PlayerCharacterContext,
	delta *ExtractionDelta,
	room domain.RoomContext,
	senderID string,
	nowRFC3339 string,
	wp *domain.WorldPack,
) (*domain.PlayerCharacterContext, []domain.CharacterCardChange, []domain.NPCKnowledgeFact, bool) {
	return ApplyExtractionDeltaWithKnowledge(char, delta, room, senderID, nowRFC3339, wp, nil)
}

func ApplyExtractionDeltaWithKnowledge(
	char *domain.PlayerCharacterContext,
	delta *ExtractionDelta,
	room domain.RoomContext,
	senderID string,
	nowRFC3339 string,
	wp *domain.WorldPack,
	inRoomKnowledge map[string][]domain.NPCKnowledgeFact,
) (*domain.PlayerCharacterContext, []domain.CharacterCardChange, []domain.NPCKnowledgeFact, bool) {
	if char == nil || delta == nil || delta.Skip {
		return char, nil, nil, false
	}

	actorFallback := fallbackActorLabel
	if wp != nil {
		actorFallback = wp.ActorFallbackLabel()
	}

	updated := char.Clone()
	if updated.Name == "" {
		updated.Name = actorFallback
	}
	var changes []domain.CharacterCardChange
	var facts []domain.NPCKnowledgeFact
	cardChanged := false

	var starTimePtr *domain.StarTime
	var starTs int64
	if room.Scene.StarTime != nil {
		norm := room.Scene.StarTime.Normalize()
		starTimePtr = &norm
		starTs = norm.ToTimestamp()
	} else if updated.CurrentStarTime != nil {
		norm := updated.CurrentStarTime.Normalize()
		starTimePtr = &norm
		starTs = norm.ToTimestamp()
	}

	actorDisplayForKnowledge := resolveKnownActorLabel(updated, delta.ClaimedName, actorFallback)

	// 1. Handle claimed name (append-only; conflicting names become suspected)
	claimedName := strings.TrimSpace(delta.ClaimedName)
	if claimedName != "" && claimedName != actorFallback {
		changed, nameChanges, nameFacts := applyClaimedName(updated, claimedName, actorFallback, room, senderID, nowRFC3339, starTimePtr, starTs, inRoomKnowledge)
		if changed {
			cardChanged = true
		}
		changes = append(changes, nameChanges...)
		facts = append(facts, nameFacts...)
	}

	// 2. Handle additions (append-only, preserving history)
	for _, add := range delta.Additions {
		val := strings.TrimSpace(add.Value)
		if val == "" {
			continue
		}
		status := domain.CardStatusConfirmed
		if add.Status == domain.CardStatusSuspected {
			status = domain.CardStatusSuspected
		}

		if add.Target == "visible_equipment" {
			for _, itemVal := range splitVisibleEquipmentValues(val) {
				if isEventOrAssailantNarrative(itemVal) {
					continue
				}
				targetSection := "visible_equipment"
				if isAppearanceOnlyDescriptor(itemVal) {
					if status != domain.CardStatusConfirmed {
						continue
					}
					targetSection = "appearance_notes"
				}
				entry := domain.CardEntry{
					Value:            itemVal,
					Status:           status,
					RecordedAt:       nowRFC3339,
					RecordedStarTime: starTimePtr,
					Note:             strings.TrimSpace(add.Note),
				}
				addedToCard, secName := appendToSection(updated, targetSection, entry)
				if addedToCard {
					cardChanged = true
					changes = append(changes, domain.CharacterCardChange{
						Section: secName,
						Value:   itemVal,
						Action:  "added",
						Status:  status,
					})
					facts = append(facts, buildRoomNPCFacts(
						room,
						updated.ID,
						normalizeFactCategory(add.FactCategory, secName),
						formatFactContent(secName, itemVal),
						factSourceForSection(secName),
						senderID,
						actorDisplayForKnowledge,
						nowRFC3339,
						starTimePtr,
						starTs,
						status == domain.CardStatusSuspected,
					)...)
				}
			}
			continue
		}

		if add.Target == "items" {
			if isInvalidItemDescriptor(val) {
				continue
			}
			for _, itemVal := range splitVisibleEquipmentValues(val) {
				if isInvalidItemDescriptor(itemVal) {
					continue
				}
				entry := domain.CardEntry{
					Value:            itemVal,
					Status:           status,
					RecordedAt:       nowRFC3339,
					RecordedStarTime: starTimePtr,
					Note:             strings.TrimSpace(add.Note),
				}
				addedToCard, secName := appendToSection(updated, "items", entry)
				if addedToCard {
					cardChanged = true
					changes = append(changes, domain.CharacterCardChange{
						Section: secName,
						Value:   itemVal,
						Action:  "added",
						Status:  status,
					})
					facts = append(facts, buildRoomNPCFacts(
						room,
						updated.ID,
						normalizeFactCategory(add.FactCategory, secName),
						formatFactContent(secName, itemVal),
						factSourceForSection(secName),
						senderID,
						actorDisplayForKnowledge,
						nowRFC3339,
						starTimePtr,
						starTs,
						status == domain.CardStatusSuspected,
					)...)
				}
			}
			continue
		}

		if add.Target == "titles" && (isInvalidTitleDescriptor(val) || isCharacterOwnName(updated, claimedName, val)) {
			continue
		}

		if (add.Target == "origins" || add.Target == "skills" || add.Target == "passives") && isEventOrAssailantNarrative(val) {
			continue
		}

		if add.Target == "appearance_notes" && isEventOrAssailantNarrative(val) {
			continue
		}

		entry := domain.CardEntry{
			Value:            val,
			Status:           status,
			RecordedAt:       nowRFC3339,
			RecordedStarTime: starTimePtr,
			Note:             strings.TrimSpace(add.Note),
		}

		addedToCard, secName := appendToSection(updated, add.Target, entry)
		if addedToCard {
			cardChanged = true
			changes = append(changes, domain.CharacterCardChange{
				Section: secName,
				Value:   val,
				Action:  "added",
				Status:  status,
			})
			facts = append(facts, buildRoomNPCFacts(
				room,
				updated.ID,
				normalizeFactCategory(add.FactCategory, secName),
				formatFactContent(secName, val),
				factSourceForSection(secName),
				senderID,
				actorDisplayForKnowledge,
				nowRFC3339,
				starTimePtr,
				starTs,
				status == domain.CardStatusSuspected,
			)...)
		}
	}

	// 3. Handle transitions (never delete old entries — mark historical and append replacement)
	for _, tr := range delta.Transitions {
		oldVal := strings.TrimSpace(tr.OldValue)
		newVal := strings.TrimSpace(tr.NewValue)
		if oldVal == "" {
			continue
		}
		if tr.Section == "visible_equipment" {
			oldCandidates := []string{oldVal}
			for _, tok := range splitVisibleEquipmentValues(oldVal) {
				if !strings.EqualFold(tok, oldVal) {
					oldCandidates = append(oldCandidates, tok)
				}
			}
			anyMarked := false
			for _, candidate := range oldCandidates {
				if markSectionEntryHistorical(updated, tr.Section, candidate) {
					anyMarked = true
					cardChanged = true
					changes = append(changes, domain.CharacterCardChange{
						Section: tr.Section,
						Value:   candidate,
						Action:  "historical",
						Status:  domain.CardStatusHistorical,
					})
					if tr.Action != "replace" || newVal == "" {
						facts = append(facts, buildRoomNPCFacts(
							room,
							updated.ID,
							normalizeFactCategory("", tr.Section),
							fmt.Sprintf("不再持有／卸下「%s」（%s）", candidate, fallbackStr(tr.Note, "現場見證")),
							"observed",
							senderID,
							actorDisplayForKnowledge,
							nowRFC3339,
							starTimePtr,
							starTs,
							false,
						)...)
					}
				}
			}
			if anyMarked && tr.Action == "replace" && newVal != "" {
				for _, tok := range splitVisibleEquipmentValues(newVal) {
					targetSec := tr.Section
					if isAppearanceOnlyDescriptor(tok) {
						targetSec = "appearance_notes"
					}
					entry := domain.CardEntry{
						Value:            tok,
						Status:           domain.CardStatusConfirmed,
						RecordedAt:       nowRFC3339,
						RecordedStarTime: starTimePtr,
						Note:             fallbackStr(strings.TrimSpace(tr.Note), "由「"+oldVal+"」轉變"),
					}
					if appended, secName := appendToSection(updated, targetSec, entry); appended {
						changes = append(changes, domain.CharacterCardChange{
							Section: secName,
							Value:   tok,
							Action:  "added",
							Status:  domain.CardStatusConfirmed,
						})
					}
					if targetSec == "visible_equipment" {
						facts = append(facts, buildRoomNPCFacts(
							room,
							updated.ID,
							normalizeFactCategory("", tr.Section),
							fmt.Sprintf("由「%s」轉為「%s」（%s）", oldVal, tok, fallbackStr(tr.Note, "現場見證")),
							"observed",
							senderID,
							actorDisplayForKnowledge,
							nowRFC3339,
							starTimePtr,
							starTs,
							false,
						)...)
					}
				}
			}
			continue
		}
		if markSectionEntryHistorical(updated, tr.Section, oldVal) {
			cardChanged = true
			changes = append(changes, domain.CharacterCardChange{
				Section: tr.Section,
				Value:   oldVal,
				Action:  "historical",
				Status:  domain.CardStatusHistorical,
			})
			if tr.Action == "replace" && newVal != "" {
				entry := domain.CardEntry{
					Value:            newVal,
					Status:           domain.CardStatusConfirmed,
					RecordedAt:       nowRFC3339,
					RecordedStarTime: starTimePtr,
					Note:             fallbackStr(strings.TrimSpace(tr.Note), "由「"+oldVal+"」轉變"),
				}
				if appended, secName := appendToSection(updated, tr.Section, entry); appended {
					changes = append(changes, domain.CharacterCardChange{
						Section: secName,
						Value:   newVal,
						Action:  "added",
						Status:  domain.CardStatusConfirmed,
					})
				}
				facts = append(facts, buildRoomNPCFacts(
					room,
					updated.ID,
					normalizeFactCategory("", tr.Section),
					fmt.Sprintf("由「%s」轉為「%s」（%s）", oldVal, newVal, fallbackStr(tr.Note, "現場見證")),
					"observed",
					senderID,
					actorDisplayForKnowledge,
					nowRFC3339,
					starTimePtr,
					starTs,
					false,
				)...)
			} else {
				facts = append(facts, buildRoomNPCFacts(
					room,
					updated.ID,
					normalizeFactCategory("", tr.Section),
					fmt.Sprintf("不再持有／卸下「%s」（%s）", oldVal, fallbackStr(tr.Note, "現場見證")),
					"observed",
					senderID,
					actorDisplayForKnowledge,
					nowRFC3339,
					starTimePtr,
					starTs,
					false,
				)...)
			}
		}
	}

	// 4. Handle suspicions (mark ONLY existing card entries suspected + write suspicion to skeptical NPCs)
	for _, susp := range delta.Suspicions {
		factText := strings.TrimSpace(susp.FactContent)
		targetVal := strings.TrimSpace(susp.CardValue)
		if targetVal != "" {
			if susp.CardTarget == "visible_equipment" || susp.CardTarget == "items" {
				for _, tok := range splitVisibleEquipmentValues(targetVal) {
					if isEventOrAssailantNarrative(tok) || isAppearanceOnlyDescriptor(tok) {
						continue
					}
					if markExistingEntrySuspected(updated, susp.CardTarget, tok, susp.Note) {
						cardChanged = true
						changes = append(changes, domain.CharacterCardChange{
							Section: susp.CardTarget,
							Value:   tok,
							Action:  "suspected",
							Status:  domain.CardStatusSuspected,
						})
					}
				}
			} else if markExistingEntrySuspected(updated, susp.CardTarget, targetVal, susp.Note) {
				cardChanged = true
				changes = append(changes, domain.CharacterCardChange{
					Section: susp.CardTarget,
					Value:   targetVal,
					Action:  "suspected",
					Status:  domain.CardStatusSuspected,
				})
			}
		}
		if factText != "" {
			for _, npc := range room.NPCs {
				if !npc.IsPresentInScene() {
					continue
				}
				suspLevel := npc.PersonalityProfile.EffectiveSuspicion()
				if suspLevel < 30 {
					// Naive/low-suspicion NPCs (e.g. young children) do not register suspicion records
					continue
				}
				facts = append(facts, domain.NPCKnowledgeFact{
					ID:                   domain.NewULID(),
					WorldID:              room.WorldID,
					NPCID:                npc.ID,
					TargetCharID:         updated.ID,
					FactCategory:         "suspicion",
					FactContent:          truncateRunes(factText, 240),
					SourceType:           "observed",
					SourceActorID:        npc.ID,
					SourceActorName:      npc.Name,
					RoomID:               room.RoomID,
					LearnedAt:            nowRFC3339,
					LearnedStarTime:      starTimePtr,
					LearnedStarTimestamp: starTs,
					IsSuspected:          true,
				})
			}
		}
	}

	facts = filterDeduplicatedNPCFacts(facts, inRoomKnowledge)

	return updated, changes, facts, cardChanged || len(facts) > 0
}

func resolveKnownActorLabel(char *domain.PlayerCharacterContext, claimedName, actorFallback string) string {
	if strings.TrimSpace(claimedName) != "" {
		return strings.TrimSpace(claimedName)
	}
	if len(char.IdentityCard.Names) > 0 {
		for _, n := range char.IdentityCard.Names {
			if n.Status == domain.CardStatusConfirmed && n.Value != "" {
				return n.Value
			}
		}
	}
	if char.Name != "" {
		return char.Name
	}
	return actorFallback
}

func applyClaimedName(
	char *domain.PlayerCharacterContext,
	claimedName, actorFallback string,
	room domain.RoomContext,
	senderID, nowRFC3339 string,
	starTime *domain.StarTime,
	starTs int64,
	inRoomKnowledge map[string][]domain.NPCKnowledgeFact,
) (bool, []domain.CharacterCardChange, []domain.NPCKnowledgeFact) {
	var changes []domain.CharacterCardChange
	var facts []domain.NPCKnowledgeFact

	for _, existing := range char.IdentityCard.Names {
		if strings.EqualFold(existing.Value, claimedName) {
			// Same name already recorded on card (including hidden self-chosen birth name from creation);
			// let uninformed present NPCs learn it now, without spamming NPCs who already know it.
			isSusp := existing.Status == domain.CardStatusSuspected
			for _, npc := range room.NPCs {
				if !npc.IsPresentInScene() {
					continue
				}
				if inRoomKnowledge != nil && domain.HasDisclosedNameFact(inRoomKnowledge[npc.ID], claimedName, isSusp) {
					continue
				}
				facts = append(facts, domain.NPCKnowledgeFact{
					ID:                   domain.NewULID(),
					WorldID:              room.WorldID,
					NPCID:                npc.ID,
					TargetCharID:         char.ID,
					FactCategory:         "identity",
					FactContent:          fmt.Sprintf("自稱名為「%s」", claimedName),
					SourceType:           "self_disclosed",
					SourceActorID:        senderID,
					SourceActorName:      claimedName,
					RoomID:               room.RoomID,
					LearnedAt:            nowRFC3339,
					LearnedStarTime:      starTime,
					LearnedStarTimestamp: starTs,
					IsSuspected:          isSusp,
				})
			}
			return false, nil, facts
		}
	}

	if len(char.IdentityCard.Names) == 0 {
		char.IdentityCard.Names = append(char.IdentityCard.Names, domain.CardEntry{
			Value:            claimedName,
			Status:           domain.CardStatusConfirmed,
			RecordedAt:       nowRFC3339,
			RecordedStarTime: starTime,
			Note:             fmt.Sprintf("於%s自報姓名", fallbackStr(room.Scene.Location, "旅途中")),
		})
		if char.Name == "" || char.Name == actorFallback {
			char.Name = claimedName
		}
		changes = append(changes, domain.CharacterCardChange{
			Section: "names",
			Value:   claimedName,
			Action:  "added",
			Status:  domain.CardStatusConfirmed,
		})
		facts = append(facts, buildRoomNPCFacts(
			room,
			char.ID,
			"identity",
			fmt.Sprintf("親口告知自己名為「%s」", claimedName),
			"self_disclosed",
			senderID,
			claimedName,
			nowRFC3339,
			starTime,
			starTs,
			false,
		)...)
		return true, changes, facts
	}

	// Conflicting name claimed on character card! Keep ALL names and mark ambiguous ones as suspected.
	for i := range char.IdentityCard.Names {
		if char.IdentityCard.Names[i].Status == domain.CardStatusConfirmed {
			char.IdentityCard.Names[i].Status = domain.CardStatusSuspected
			changes = append(changes, domain.CharacterCardChange{
				Section: "names",
				Value:   char.IdentityCard.Names[i].Value,
				Action:  "suspected",
				Status:  domain.CardStatusSuspected,
			})
		}
	}
	char.IdentityCard.Names = append(char.IdentityCard.Names, domain.CardEntry{
		Value:            claimedName,
		Status:           domain.CardStatusSuspected,
		RecordedAt:       nowRFC3339,
		RecordedStarTime: starTime,
		Note:             fmt.Sprintf("於%s改口自稱新名字，真實姓名待確認", fallbackStr(room.Scene.Location, "旅途中")),
	})
	changes = append(changes, domain.CharacterCardChange{
		Section: "names",
		Value:   claimedName,
		Action:  "suspected",
		Status:  domain.CardStatusSuspected,
	})

	// Per-NPC isolation: an NPC only suspects a contradiction if THAT NPC already knew a different name!
	// If the prior name was a hidden self-chosen birth name from character creation, uninformed NPCs
	// treat the claimed name as the first name they ever heard (not a contradiction).
	hasPriorCardNameDisclosed := func(npcID string) bool {
		if inRoomKnowledge == nil {
			// When called without per-NPC knowledge context (legacy helper), preserve prior behavior
			// unless the only recorded name is explicitly marked as hidden from character creation.
			for _, existing := range char.IdentityCard.Names {
				if !strings.EqualFold(existing.Value, claimedName) && !strings.Contains(existing.Note, "隱藏") {
					return true
				}
			}
			return false
		}
		for _, f := range inRoomKnowledge[npcID] {
			if f.FactCategory == "identity" && (strings.Contains(f.FactContent, "名") || strings.Contains(f.FactContent, "自稱")) {
				return true
			}
		}
		return false
	}

	for _, npc := range room.NPCs {
		if !npc.IsPresentInScene() {
			continue
		}
		npcKnowsConflict := hasPriorCardNameDisclosed(npc.ID)
		facts = append(facts, domain.NPCKnowledgeFact{
			ID:                   domain.NewULID(),
			WorldID:              room.WorldID,
			NPCID:                npc.ID,
			TargetCharID:         char.ID,
			FactCategory:         "identity",
			FactContent:          fmt.Sprintf("對在場眾人自稱名為「%s」", claimedName),
			SourceType:           "self_disclosed",
			SourceActorID:        senderID,
			SourceActorName:      claimedName,
			RoomID:               room.RoomID,
			LearnedAt:            nowRFC3339,
			LearnedStarTime:      starTime,
			LearnedStarTimestamp: starTs,
			IsSuspected:          npcKnowsConflict,
		})
		if npcKnowsConflict {
			suspLevel := npc.PersonalityProfile.EffectiveSuspicion()
			if suspLevel >= 30 {
				facts = append(facts, domain.NPCKnowledgeFact{
					ID:                   domain.NewULID(),
					WorldID:              room.WorldID,
					NPCID:                npc.ID,
					TargetCharID:         char.ID,
					FactCategory:         "suspicion",
					FactContent:          fmt.Sprintf("角色報出與過往不同的稱呼「%s」，真實身分存疑", claimedName),
					SourceType:           "observed",
					SourceActorID:        npc.ID,
					SourceActorName:      npc.Name,
					RoomID:               room.RoomID,
					LearnedAt:            nowRFC3339,
					LearnedStarTime:      starTime,
					LearnedStarTimestamp: starTs,
					IsSuspected:          true,
				})
			}
		}
	}
	return true, changes, facts
}

func appendToSection(char *domain.PlayerCharacterContext, target string, entry domain.CardEntry) (bool, string) {
	switch target {
	case "visible_equipment":
		if hasActiveEntry(char.VisibilityProfile.VisibleEquipment, entry.Value) {
			return false, target
		}
		char.VisibilityProfile.VisibleEquipment = append(char.VisibilityProfile.VisibleEquipment, entry)
		return true, target
	case "origins":
		if hasActiveEntry(char.IdentityCard.Origins, entry.Value) {
			return false, target
		}
		char.IdentityCard.Origins = append(char.IdentityCard.Origins, entry)
		return true, target
	case "titles":
		if hasActiveEntry(char.IdentityCard.Titles, entry.Value) {
			return false, target
		}
		char.IdentityCard.Titles = append(char.IdentityCard.Titles, entry)
		return true, target
	case "skills":
		if hasActiveEntry(char.IdentityCard.Skills, entry.Value) {
			return false, target
		}
		char.IdentityCard.Skills = append(char.IdentityCard.Skills, entry)
		return true, target
	case "passives":
		if hasActiveEntry(char.IdentityCard.Passives, entry.Value) {
			return false, target
		}
		char.IdentityCard.Passives = append(char.IdentityCard.Passives, entry)
		return true, target
	case "items":
		if hasActiveEntry(char.IdentityCard.Items, entry.Value) {
			return false, target
		}
		char.IdentityCard.Items = append(char.IdentityCard.Items, entry)
		return true, target
	case "appearance_notes":
		if entry.Value == "" || char.VisibilityProfile.AppearanceNotes == entry.Value {
			return false, target
		}
		if char.VisibilityProfile.AppearanceNotes == "" || char.VisibilityProfile.AppearanceNotes == "一般長相" {
			char.VisibilityProfile.AppearanceNotes = entry.Value
		} else if !strings.Contains(char.VisibilityProfile.AppearanceNotes, entry.Value) {
			char.VisibilityProfile.AppearanceNotes += "；" + entry.Value
		} else {
			return false, target
		}
		return true, target
	case "race":
		if entry.Value == "" || char.VisibilityProfile.Race == entry.Value {
			return false, target
		}
		char.VisibilityProfile.Race = entry.Value
		return true, target
	case "body_type":
		if entry.Value == "" || char.VisibilityProfile.BodyType == entry.Value {
			return false, target
		}
		char.VisibilityProfile.BodyType = entry.Value
		return true, target
	case "backstory":
		if entry.Value == "" || strings.Contains(char.IdentityCard.Backstory, entry.Value) {
			return false, target
		}
		if char.IdentityCard.Backstory == "" {
			char.IdentityCard.Backstory = entry.Value
		} else {
			char.IdentityCard.Backstory += " " + entry.Value
		}
		return true, target
	default:
		return false, target
	}
}

func hasActiveEntry(list domain.CardEntryList, value string) bool {
	for _, e := range list {
		if strings.EqualFold(e.Value, value) && e.Status != domain.CardStatusHistorical {
			return true
		}
	}
	return false
}

func markSectionEntryHistorical(char *domain.PlayerCharacterContext, section, oldValue string) bool {
	var target *domain.CardEntryList
	switch section {
	case "visible_equipment":
		target = &char.VisibilityProfile.VisibleEquipment
	case "origins":
		target = &char.IdentityCard.Origins
	case "titles":
		target = &char.IdentityCard.Titles
	case "skills":
		target = &char.IdentityCard.Skills
	case "passives":
		target = &char.IdentityCard.Passives
	case "items":
		target = &char.IdentityCard.Items
	default:
		return false
	}

	changed := false
	for i := range *target {
		if strings.EqualFold((*target)[i].Value, oldValue) && (*target)[i].Status != domain.CardStatusHistorical {
			(*target)[i].Status = domain.CardStatusHistorical
			changed = true
		}
	}
	return changed
}

// markExistingEntrySuspected marks an already-recorded non-historical card entry as suspected.
// It never invents new entries on the card and rejects unrecognized target sections.
func markExistingEntrySuspected(char *domain.PlayerCharacterContext, section, value, note string) bool {
	var target *domain.CardEntryList
	switch section {
	case "visible_equipment":
		target = &char.VisibilityProfile.VisibleEquipment
	case "origins":
		target = &char.IdentityCard.Origins
	case "titles":
		target = &char.IdentityCard.Titles
	case "skills":
		target = &char.IdentityCard.Skills
	case "passives":
		target = &char.IdentityCard.Passives
	case "items":
		target = &char.IdentityCard.Items
	case "names":
		target = &char.IdentityCard.Names
	default:
		return false
	}

	for i := range *target {
		if strings.EqualFold((*target)[i].Value, value) && (*target)[i].Status != domain.CardStatusHistorical {
			if (*target)[i].Status == domain.CardStatusSuspected {
				return false
			}
			(*target)[i].Status = domain.CardStatusSuspected
			if note != "" {
				(*target)[i].Note = note
			}
			return true
		}
	}
	return false
}

func filterDeduplicatedNPCFacts(
	candidates []domain.NPCKnowledgeFact,
	inRoomKnowledge map[string][]domain.NPCKnowledgeFact,
) []domain.NPCKnowledgeFact {
	if len(candidates) == 0 {
		return nil
	}
	working := make(map[string][]domain.NPCKnowledgeFact, len(inRoomKnowledge))
	for npcID, list := range inRoomKnowledge {
		copied := make([]domain.NPCKnowledgeFact, len(list))
		copy(copied, list)
		working[npcID] = copied
	}
	out := make([]domain.NPCKnowledgeFact, 0, len(candidates))
	for _, f := range candidates {
		existing := working[f.NPCID]
		if domain.IsDuplicateNPCKnowledgeFact(existing, f) {
			continue
		}
		if strings.EqualFold(f.FactCategory, "identity") && strings.EqualFold(f.SourceType, "self_disclosed") {
			if name := domain.ExtractDisclosedNameFromFact(f); name != "" && domain.HasDisclosedNameFact(existing, name, f.IsSuspected) {
				continue
			}
		}
		working[f.NPCID] = append(existing, f)
		out = append(out, f)
	}
	return out
}

func buildRoomNPCFacts(
	room domain.RoomContext,
	charID, category, content, sourceType, sourceActorID, sourceActorName, nowRFC3339 string,
	starTime *domain.StarTime,
	starTs int64,
	isSuspected bool,
) []domain.NPCKnowledgeFact {
	facts := make([]domain.NPCKnowledgeFact, 0, len(room.NPCs))
	for _, npc := range room.NPCs {
		if !npc.IsPresentInScene() {
			continue
		}
		facts = append(facts, domain.NPCKnowledgeFact{
			ID:                   domain.NewULID(),
			WorldID:              room.WorldID,
			NPCID:                npc.ID,
			TargetCharID:         charID,
			FactCategory:         category,
			FactContent:          truncateRunes(content, 240),
			SourceType:           sourceType,
			SourceActorID:        sourceActorID,
			SourceActorName:      fallbackStr(sourceActorName, fallbackActorLabel),
			RoomID:               room.RoomID,
			LearnedAt:            nowRFC3339,
			LearnedStarTime:      starTime,
			LearnedStarTimestamp: starTs,
			IsSuspected:          isSuspected,
		})
	}
	return facts
}

func normalizeFactCategory(cat, section string) string {
	switch cat {
	case "identity", "skill", "passive", "equipment", "story", "suspicion":
		return cat
	}
	switch section {
	case "skills":
		return "skill"
	case "passives":
		return "passive"
	case "visible_equipment", "items":
		return "equipment"
	case "backstory":
		return "story"
	default:
		return "identity"
	}
}

func factSourceForSection(section string) string {
	if section == "visible_equipment" || section == "appearance_notes" {
		return "observed"
	}
	return "self_disclosed"
}

func formatFactContent(section, value string) string {
	switch section {
	case "visible_equipment":
		return "目擊配戴／持有「" + value + "」"
	case "titles":
		return "自稱頭銜／身分為「" + value + "」"
	case "origins":
		return "提及出身背景為「" + value + "」"
	case "skills":
		return "表示掌握能力「" + value + "」"
	case "passives":
		return "流露特質「" + value + "」"
	case "items":
		return "提及隨身攜帶「" + value + "」"
	default:
		return value
	}
}

func splitVisibleEquipmentValues(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case '、', '，', ',', '；', ';':
			return true
		default:
			return false
		}
	})
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		tok = strings.Trim(tok, "「」『』\"' ")
		if tok == "" {
			continue
		}
		key := strings.ToLower(tok)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, tok)
	}
	return out
}

func isAppearanceOnlyDescriptor(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)

	nudityOrUnclothedIndicators := []string{
		"未著", "沒穿", "沒有穿", "未穿", "不穿", "無衣", "赤裸", "赤身", "裸露", "裸體",
		"坦露", "袒露", "不著寸縷", "衣不蔽體", "自然狀態", "unclothed", "without cloth",
		"no cloth", "naked", "nude", "bare chest", "bare-chest", "exposed chest", "topless",
	}
	for _, kw := range nudityOrUnclothedIndicators {
		if strings.Contains(lower, kw) {
			return true
		}
	}

	equipmentOrGarmentIndicators := []string{
		"甲", "鎧", "袍", "衣", "裙", "褲", "靴", "鞋", "帽", "盔", "盾",
		"劍", "刀", "弓", "箭", "槍", "矛", "戟", "斧", "錘", "杖", "匕首",
		"包", "袋", "囊", "帶", "環", "鍊", "戒", "符", "書", "卷軸", "藥",
		"斗篷", "披風", "手套", "護手", "護腕", "護腿", "護肩", "護胸",
		"面具", "面紗", "燈", "火把", "器", "具", "裝", "飾", "服", "裳", "衫",
		"巾", "帕", "扇", "琴", "笛", "鏡", "鑰匙", "徽章", "令牌",
		"sword", "blade", "bow", "dagger", "axe", "spear", "staff", "wand",
		"shield", "armor", "armour", "mail", "plate", "robe", "cloak", "cape",
		"hood", "coat", "tunic", "shirt", "boots", "gloves", "helm", "helmet",
		"pouch", "bag", "satchel", "belt", "ring", "necklace", "amulet",
		"lantern", "torch", "weapon", "gear",
	}
	for _, kw := range equipmentOrGarmentIndicators {
		if strings.Contains(lower, kw) {
			return false
		}
	}

	bodyOrAppearanceIndicators := []string{
		"胸膛", "胸口", "上圍", "皮膚", "肌膚", "膚色", "身材", "體態", "體格", "體型",
		"五官", "臉頰", "臉龐", "面容", "眉眼", "眉心", "髮", "瞳", "雙眼", "眼眸",
		"耳朵", "尖耳", "犬齒", "龍鱗", "鱗片", "鱗紋", "尾", "羽翼", "翅膀",
		"傷疤", "刀疤", "疤痕", "胎記", "紋身", "刺青", "神情", "神態", "氣質",
		"chest", "skin", "complexion", "hair", "eye", "ear", "tail", "wing",
		"horn", "scale", "scar", "tattoo", "build", "physique", "figure", "demeanor",
	}
	for _, kw := range bodyOrAppearanceIndicators {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// isEventOrAssailantNarrative rejects incident/assault/crime clauses that belong to scene narration or NPCs.
func isEventOrAssailantNarrative(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	eventIndicators := []string{
		"強暴", "性侵", "侵犯", "強姦", "猥褻", "虐待", "毆打", "受傷", "昏迷",
		"rape", "raped", "assault", "assaulted", "molest", "abused",
	}
	for _, kw := range eventIndicators {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// isCharacterOwnName prevents a character's personal name or alias from leaking into titles.
func isCharacterOwnName(char *domain.PlayerCharacterContext, claimedName, val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return false
	}
	if claimedName != "" && strings.EqualFold(trimmed, strings.TrimSpace(claimedName)) {
		return true
	}
	if char == nil {
		return false
	}
	if char.Name != "" && strings.EqualFold(trimmed, strings.TrimSpace(char.Name)) {
		return true
	}
	for _, n := range char.IdentityCard.Names {
		if strings.TrimSpace(n.Value) != "" && strings.EqualFold(trimmed, strings.TrimSpace(n.Value)) {
			return true
		}
	}
	return false
}

// isInvalidTitleDescriptor prevents nudity/body descriptors, events, or descriptive sentences from entering titles.
func isInvalidTitleDescriptor(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return true
	}
	if isEventOrAssailantNarrative(trimmed) || isAppearanceOnlyDescriptor(trimmed) {
		return true
	}
	if strings.HasSuffix(trimmed, "。") || strings.HasSuffix(trimmed, ".") {
		return true
	}
	runes := utf8.RuneCountInString(trimmed)
	if runes > 24 && (strings.ContainsAny(trimmed, "，,。；;而卻但")) {
		return true
	}
	return false
}

// isInvalidItemDescriptor prevents NPCs/companions, nudity/body phrases, and descriptive sentences from entering items.
func isInvalidItemDescriptor(val string) bool {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return true
	}
	if strings.Count(trimmed, "（") != strings.Count(trimmed, "）") || strings.Count(trimmed, "(") != strings.Count(trimmed, ")") {
		return true
	}
	if isEventOrAssailantNarrative(trimmed) || isAppearanceOnlyDescriptor(trimmed) {
		return true
	}
	if strings.HasSuffix(trimmed, "。") || strings.HasSuffix(trimmed, ".") {
		return true
	}
	lower := strings.ToLower(trimmed)
	sentenceIndicators := []string{
		"包含", "未指定", "具體金額", "裝有基本", "內裝有", "待確認", "not specified", "contains basic",
	}
	for _, kw := range sentenceIndicators {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	if utf8.RuneCountInString(trimmed) > 24 && strings.ContainsAny(trimmed, "，,。；;") {
		return true
	}
	// Reject people/NPCs/bodyguards accidentally extracted into items
	personIndicators := []string{
		"護衛", "保鑣", "侍衛", "隨從", "僕人", "女戰士", "戰士", "士兵", "騎士",
		"女孩", "少女", "男孩", "少年", "男子", "女子", "同伴", "夥伴", "旅伴",
		"兩名", "一名", "幾名", "幾位", "數名", "bodyguard", "escort", "guard", "companion",
	}
	for _, kw := range personIndicators {
		if strings.Contains(lower, kw) {
			// Allow obvious inanimate armor/weapon items that might include "騎士" e.g. "騎士長劍" / "騎士鎧甲"
			if strings.Contains(lower, "劍") || strings.Contains(lower, "甲") || strings.Contains(lower, "盾") ||
				strings.Contains(lower, "袍") || strings.Contains(lower, "徽") || strings.Contains(lower, "令") ||
				strings.Contains(lower, "書") || strings.Contains(lower, "人偶") || strings.Contains(lower, "雕像") {
				continue
			}
			return true
		}
	}
	return false
}
