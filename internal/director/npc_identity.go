package director

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/azurlanebob/go-chat/internal/domain"
)

type NPCIdentityChangeDelta struct {
	HasChange     bool              `json:"has_change"`
	TargetNPCID   string            `json:"target_npc_id"`
	TargetNPCName string            `json:"target_npc_name"`
	NewName       string            `json:"new_name"`
	CanonicalName string            `json:"canonical_name"`
	Translations  map[string]string `json:"translations,omitempty"`
	NamingSource  string            `json:"naming_source"` // named_by_player | self_revealed | third_party
	Accepted      bool              `json:"accepted"`
	Reason        string            `json:"reason,omitempty"`
}

var npcNamingClues = []string{
	"取名", "起名", "命名", "改名", "叫你", "叫她", "叫他", "就叫", "以後叫", "從今以後",
	"稱呼你", "稱呼她", "稱呼他", "稱為", "名字", "真名", "名叫", "叫我", "我是", "我叫",
	"接受了這個名字", "這個名字", "name you", "call you", "call her", "call him", "named ",
	"my name is", "real name", "true name", "call me", "rename", "accepts the name",
}

var (
	reModernModelNumberName = regexp.MustCompile(`(?i)(?:^|\s|-|_)(?:3000|5000|9000|mk[\s-]?\d+|v\d+\.\d+|x-\d+)(?:\s|$)`)
	reNamedByPlayerZH       = regexp.MustCompile(`(?:替|幫|為|給)([^「」『』"'\s，。！？]{1,16}?)(?:取名|起名|命名|改名)(?:為|叫|做)?\s*[「『"']([^「」『』"'\n]{1,24})[」』"']`)
	reCallYouZH             = regexp.MustCompile(`(?:以後|從今以後|今後|那就|就)?(?:叫你|叫她|叫他|稱呼你|稱呼她|稱呼他)(?:做|為)?\s*[「『"']([^「」『』"'\n]{1,24})[」』"']`)
	reSelfRevealZH          = regexp.MustCompile(`(?:我叫|我叫做|我的名字是|我的真名是|請叫我|叫我)\s*[「『"']?([\p{Han}A-Za-z0-9・·\s]{1,24}?)[」』"'，。！？\n]`)
	reSelfRevealEN          = regexp.MustCompile(`(?i)\b(?:my\s+(?:real\s+|true\s+)?name\s+is|call\s+me)\s+["']?([A-Za-z][A-Za-z'\-\s]{1,24})["']?`)
	reNamedByPlayerEN       = regexp.MustCompile(`(?i)\b(?:name|call)\s+(?:you|her|him)\s+["']([A-Za-z][A-Za-z'\-\s]{1,24})["']`)
)

// ShouldEvaluateNPCNaming applies a zero-cost pre-filter to decide whether a round might contain
// an NPC naming, renaming, or true-name revelation event.
func ShouldEvaluateNPCNaming(roundText string, npcs []domain.NPC) bool {
	if len(npcs) == 0 || strings.TrimSpace(roundText) == "" {
		return false
	}
	lower := strings.ToLower(roundText)
	for _, clue := range npcNamingClues {
		if strings.Contains(lower, clue) {
			return true
		}
	}
	return false
}

// IsOutOfWorldNPCName checks whether a proposed NPC name violates the active WorldPack genre
// rules, contains modern/sci-fi model numbers, or is actually a narrative clause rather than a name.
func IsOutOfWorldNPCName(name string, wp *domain.WorldPack) bool {
	clean := strings.TrimSpace(name)
	if clean == "" || utf8.RuneCountInString(clean) > 40 {
		return true
	}
	if isNarrativeClauseNotNPCName(clean) {
		return true
	}
	if isOutOfWorldTextWithWorld(clean, wp) {
		return true
	}
	if wp == nil || strings.Contains(wp.ID, "medieval") {
		if reModernModelNumberName.MatchString(clean) {
			return true
		}
	}
	return false
}

// BuildNPCIdentityChangePromptsWithWorld builds the Layer 4 structured extractor prompt
// that inspects the FULL round (player turn + narrator + NPC replies) to confirm whether
// an existing in-scene NPC received and accepted a new name or revealed their true name.
func BuildNPCIdentityChangePromptsWithWorld(rc domain.RoomContext, roundText string, wp *domain.WorldPack) (string, string) {
	worldLabel := "此敘事世界"
	forbiddenHint := "必須符合當前世界觀設定，拒絕現代科技、機甲或惡搞編號命名"
	if wp != nil {
		if strings.TrimSpace(wp.DisplayName) != "" {
			worldLabel = fmt.Sprintf("「%s」世界", wp.DisplayName)
		}
		if len(wp.GenreRules.ForbiddenConcepts) > 0 {
			limit := len(wp.GenreRules.ForbiddenConcepts)
			if limit > 10 {
				limit = 10
			}
			forbiddenHint = fmt.Sprintf("嚴格拒絕違禁／出戲現代名詞：%s", strings.Join(wp.GenreRules.ForbiddenConcepts[:limit], "、"))
		}
	}

	systemPrompt := fmt.Sprintf(`你是%s的 NPC 命名／改名／真名揭露判定引擎。
請閱讀「在場 NPC 名單」與「本輪完整對話與旁白（含玩家發言與 NPC 回應）」，判斷是否有某位「既有在場 NPC」在本輪被正式取名、改名，或親口／由他人口中揭露並確認真名。

【嚴格規則】
1. 僅限「既有在場 NPC」的命名、改名或真名揭露；玩家幫「自己」報名字一律忽略（has_change=false）。
2. 必須結合「本輪 NPC 回應與旁白」確認該名字已成立並被該 NPC 接受（accepted=true）：
   - 若玩家單方面幫對方取名，但該 NPC 明確拒絕、否認、生氣或表示不接受（例如「我才不叫安娜」「別亂幫我取名字」），或對方為出戲惡搞詞彙，accepted 必須為 false 且 has_change 必須為 false！
3. %s。
4. new_name 請填入當前劇情語系之簡潔稱呼（例如「安娜」），canonical_name 填入對應英文基準名（例如「Anna」）；不要把整個形容詞句子放進名字裡。
5. naming_source 僅限："named_by_player" | "self_revealed" | "third_party"。
6. 只輸出純 JSON，不要附加 Markdown 或多餘文字：
{
  "has_change": false,
  "target_npc_id": "",
  "target_npc_name": "",
  "new_name": "",
  "canonical_name": "",
  "naming_source": "named_by_player",
  "accepted": false,
  "reason": ""
}`, worldLabel, forbiddenHint)

	var ub strings.Builder
	ub.WriteString("【在場 NPC 名單】\n")
	for _, npc := range rc.ActiveNPCs() {
		ub.WriteString(fmt.Sprintf("- id=%q name=%q canonical_name=%q aliases=%q race=%s appearance=%q\n",
			npc.ID, npc.Name, npc.DisplayCanonicalName(), strings.Join(npc.Aliases, "、"), npc.Race, npc.AppearanceSummary))
	}
	ub.WriteString("\n【本輪完整回合內容】\n")
	ub.WriteString(roundText)
	return systemPrompt, ub.String()
}

// ParseNPCIdentityDelta parses and validates the JSON output of the NPC identity change extractor.
func ParseNPCIdentityDelta(raw string) (*NPCIdentityChangeDelta, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty npc identity json")
	}
	var delta NPCIdentityChangeDelta
	if err := json.Unmarshal([]byte(cleaned), &delta); err != nil {
		return nil, err
	}
	delta.TargetNPCID = strings.TrimSpace(delta.TargetNPCID)
	delta.TargetNPCName = strings.TrimSpace(delta.TargetNPCName)
	delta.NewName = strings.TrimSpace(delta.NewName)
	delta.CanonicalName = strings.TrimSpace(delta.CanonicalName)
	delta.Reason = strings.TrimSpace(delta.Reason)
	switch strings.TrimSpace(delta.NamingSource) {
	case "named_by_player", "self_revealed", "third_party":
		delta.NamingSource = strings.TrimSpace(delta.NamingSource)
	default:
		delta.NamingSource = "named_by_player"
	}
	if !delta.HasChange || !delta.Accepted || delta.NewName == "" || (delta.TargetNPCID == "" && delta.TargetNPCName == "") {
		delta.HasChange = false
	}
	return &delta, nil
}

// DetectNPCIdentityChangeHeuristicWithWorld provides deterministic fallback when no LLMCompleter
// is attached (used in unit tests or offline fallback).
func DetectNPCIdentityChangeHeuristicWithWorld(rc domain.RoomContext, roundText string, wp *domain.WorldPack) *NPCIdentityChangeDelta {
	active := rc.ActiveNPCs()
	if !ShouldEvaluateNPCNaming(roundText, active) {
		return &NPCIdentityChangeDelta{HasChange: false}
	}

	lower := strings.ToLower(roundText)
	for _, neg := range []string{"不叫", "別叫我", "才不叫", "拒絕", "不是我的名字", "not my name", "don't call me", "refuse"} {
		if strings.Contains(lower, neg) {
			return &NPCIdentityChangeDelta{HasChange: false, Accepted: false}
		}
	}

	var (
		matchedNPC   *domain.NPC
		newName      string
		namingSource = "named_by_player"
	)

	if m := reNamedByPlayerZH.FindStringSubmatch(roundText); len(m) >= 3 {
		targetHint := strings.TrimSpace(m[1])
		newName = strings.TrimSpace(m[2])
		for i := range active {
			if strings.Contains(targetHint, active[i].Name) || isNPCAliasInList(active[i], []string{targetHint}) {
				matchedNPC = &active[i]
				break
			}
		}
	}
	if matchedNPC == nil {
		if m := reCallYouZH.FindStringSubmatch(roundText); len(m) >= 2 {
			newName = strings.TrimSpace(m[1])
			matchedNPC = findSingleOrMentionedNPC(active, roundText)
		}
	}
	if matchedNPC == nil {
		if m := reNamedByPlayerEN.FindStringSubmatch(roundText); len(m) >= 2 {
			newName = strings.TrimSpace(m[1])
			matchedNPC = findSingleOrMentionedNPC(active, roundText)
		}
	}
	if matchedNPC == nil {
		// Check NPC dialogue lines for self-revelation ("[npc:id]: ... 我叫...")
		for _, line := range strings.Split(roundText, "\n") {
			if !strings.HasPrefix(line, "[npc:") {
				continue
			}
			endIdx := strings.Index(line, "]")
			if endIdx <= 5 {
				continue
			}
			npcID := strings.TrimSpace(line[5:endIdx])
			body := line[endIdx+1:]
			for i := range active {
				if active[i].ID == npcID {
					if m := reSelfRevealZH.FindStringSubmatch(body); len(m) >= 2 {
						matchedNPC = &active[i]
						newName = strings.TrimSpace(m[1])
						namingSource = "self_revealed"
						break
					}
					if m := reSelfRevealEN.FindStringSubmatch(body); len(m) >= 2 {
						matchedNPC = &active[i]
						newName = strings.TrimSpace(m[1])
						namingSource = "self_revealed"
						break
					}
				}
			}
			if matchedNPC != nil {
				break
			}
		}
	}

	if matchedNPC == nil || newName == "" || IsOutOfWorldNPCName(newName, wp) {
		return &NPCIdentityChangeDelta{HasChange: false}
	}
	if strings.EqualFold(newName, matchedNPC.Name) {
		return &NPCIdentityChangeDelta{HasChange: false}
	}

	// Heuristic acceptance requires NPC reply presence or explicit acceptance cue
	hasAcceptCue := strings.Contains(roundText, "[npc:"+matchedNPC.ID+"]")
	if !hasAcceptCue {
		for _, acc := range []string{"點頭", "接受", "輕聲應道", "謝謝", "好吧", "nodded", "accepted", "agreed"} {
			if strings.Contains(lower, acc) {
				hasAcceptCue = true
				break
			}
		}
	}
	if !hasAcceptCue {
		return &NPCIdentityChangeDelta{HasChange: false}
	}

	canon := ""
	if isPureASCII(newName) {
		canon = newName
	}
	return &NPCIdentityChangeDelta{
		HasChange:     true,
		TargetNPCID:   matchedNPC.ID,
		TargetNPCName: matchedNPC.Name,
		NewName:       newName,
		CanonicalName: canon,
		NamingSource:  namingSource,
		Accepted:      true,
	}
}

func findSingleOrMentionedNPC(active []domain.NPC, roundText string) *domain.NPC {
	for i := range active {
		if isNPCMentionedInText(active[i], roundText) {
			return &active[i]
		}
	}
	if len(active) == 1 {
		return &active[0]
	}
	return nil
}

// ApplyNPCIdentityAndAppearanceProjection applies <= T witnessed npc_identity and <= T
// npc_appearance timeline states onto an NPC without mutating the underlying master row.
func ApplyNPCIdentityAndAppearanceProjection(
	npc *domain.NPC,
	identityStates []domain.WorldEntityState,
	appearanceStates []domain.WorldEntityState,
	viewerCharID string,
	viewerLocale string,
) {
	if npc == nil {
		return
	}
	npc.CaptureBaseIdentity()

	// Restore immutable baseline before projecting <= T records
	npc.Name = npc.BaseName
	npc.CanonicalName = npc.BaseCanonicalName
	npc.Translations = cloneStringMap(npc.BaseTranslations)
	npc.AppearanceSummary = npc.BaseAppearanceSummary
	npc.AppearanceTranslations = nil
	npc.Aliases = nil
	npc.NameTimeline = nil
	npc.HiddenTrueNames = nil
	npc.KnownByViewer = !npc.IsDynamic

	normLocale := domain.NormalizeLocale(viewerLocale)
	aliasSeen := make(map[string]struct{})
	var aliases []string
	addAlias := func(raw string) {
		v := strings.TrimSpace(raw)
		if v == "" {
			return
		}
		k := strings.ToLower(v)
		if _, ok := aliasSeen[k]; ok {
			return
		}
		aliasSeen[k] = struct{}{}
		aliases = append(aliases, v)
	}
	addAlias(npc.BaseName)
	addAlias(npc.BaseCanonicalName)
	for _, tr := range npc.BaseTranslations {
		addAlias(tr)
	}

	timeline := []domain.NPCIdentityTimelineEntry{
		{
			EffectiveStarTimestamp: 0,
			Name:                   npc.BaseName,
			CanonicalName:          npc.BaseCanonicalName,
			Translations:           cloneStringMap(npc.BaseTranslations),
		},
	}

	witnessedCount := 0
	var unwitnessedNames []string
	for _, st := range identityStates {
		witnesses := extractStringSliceFromPayload(st.StatePayload, "witness_character_ids")
		newName := strings.TrimSpace(payloadStrAny(st.StatePayload, "name"))
		newCanon := strings.TrimSpace(payloadStrAny(st.StatePayload, "canonical_name"))
		newTrans := extractStringMapFromPayload(st.StatePayload, "translations")
		if !isViewerInWitnesses(viewerCharID, witnesses) {
			if newName != "" {
				unwitnessedNames = append(unwitnessedNames, newName)
			}
			if newCanon != "" {
				unwitnessedNames = append(unwitnessedNames, newCanon)
			}
			for _, tr := range newTrans {
				if strings.TrimSpace(tr) != "" {
					unwitnessedNames = append(unwitnessedNames, strings.TrimSpace(tr))
				}
			}
			continue
		}
		if newName == "" && newCanon != "" {
			newName = newCanon
		}
		if newName == "" {
			continue
		}
		if newCanon != "" {
			if newTrans == nil {
				newTrans = make(map[string]string, 2)
			}
			if _, ok := newTrans[domain.DefaultLocale]; !ok {
				newTrans[domain.DefaultLocale] = newCanon
			}
		}
		entryAliases := extractStringSliceFromPayload(st.StatePayload, "aliases")
		for _, a := range entryAliases {
			addAlias(a)
		}
		addAlias(newName)
		addAlias(newCanon)
		for _, tr := range newTrans {
			addAlias(tr)
		}

		npc.Name = newName
		if newCanon != "" {
			npc.CanonicalName = newCanon
		}
		if len(newTrans) > 0 {
			npc.Translations = newTrans
		}
		timeline = append(timeline, domain.NPCIdentityTimelineEntry{
			EffectiveStarTimestamp: st.EffectiveStarTimestamp,
			Name:                   newName,
			CanonicalName:          newCanon,
			Translations:           cloneStringMap(newTrans),
			Aliases:                append([]string(nil), entryAliases...),
			SourceMessageID:        st.SourceMessageID,
		})
		witnessedCount++
	}

	if witnessedCount > 0 {
		npc.KnownByViewer = true
		for _, autoAl := range domain.ExtractAutoSpokenAliases(npc.Name, npc.CanonicalName) {
			addAlias(autoAl)
		}
		npc.Aliases = aliases
		npc.NameTimeline = timeline
	} else if autoAl := domain.ExtractAutoSpokenAliases(npc.BaseName, npc.BaseCanonicalName); len(autoAl) > 0 {
		npc.Aliases = autoAl
	}

	if len(unwitnessedNames) > 0 && !npc.KnownByViewer {
		visibleSet := map[string]bool{
			strings.ToLower(strings.TrimSpace(npc.Name)):          true,
			strings.ToLower(strings.TrimSpace(npc.CanonicalName)): true,
		}
		for _, tr := range npc.Translations {
			if clean := strings.ToLower(strings.TrimSpace(tr)); clean != "" {
				visibleSet[clean] = true
			}
		}
		seenHidden := make(map[string]bool, len(unwitnessedNames))
		var hidden []string
		for _, candidate := range unwitnessedNames {
			clean := strings.TrimSpace(candidate)
			if clean == "" {
				continue
			}
			low := strings.ToLower(clean)
			if visibleSet[low] || seenHidden[low] {
				continue
			}
			seenHidden[low] = true
			hidden = append(hidden, clean)
		}
		npc.HiddenTrueNames = hidden
	}

	if len(appearanceStates) > 0 {
		latest := appearanceStates[len(appearanceStates)-1]
		appTrans := extractStringMapFromPayload(latest.StatePayload, "translations")
		for k, v := range latest.SummaryTranslations {
			if strings.TrimSpace(v) != "" {
				if appTrans == nil {
					appTrans = make(map[string]string)
				}
				appTrans[domain.NormalizeLocale(k)] = strings.TrimSpace(v)
			}
		}
		if sEN := strings.TrimSpace(payloadStrAny(latest.StatePayload, "appearance_summary_en")); sEN != "" {
			if appTrans == nil {
				appTrans = make(map[string]string)
			}
			if appTrans[domain.DefaultLocale] == "" {
				appTrans[domain.DefaultLocale] = sEN
			}
		}
		if sZH := strings.TrimSpace(payloadStrAny(latest.StatePayload, "appearance_summary")); sZH != "" {
			if appTrans == nil {
				appTrans = make(map[string]string)
			}
			if appTrans["zh-TW"] == "" {
				appTrans["zh-TW"] = sZH
			}
		}

		resolved := ""
		if len(appTrans) > 0 && strings.TrimSpace(appTrans[normLocale]) != "" {
			resolved = strings.TrimSpace(appTrans[normLocale])
		} else if s := strings.TrimSpace(latest.ResolveSummaryForLocale(normLocale)); s != "" {
			resolved = s
		} else if len(appTrans) > 0 && strings.TrimSpace(appTrans[domain.DefaultLocale]) != "" {
			resolved = strings.TrimSpace(appTrans[domain.DefaultLocale])
		} else if s := strings.TrimSpace(payloadStrAny(latest.StatePayload, "appearance_summary")); s != "" {
			resolved = s
		}
		if resolved != "" {
			npc.AppearanceSummary = resolved
			npc.AppearanceTranslations = appTrans
		}
	}
}

func isViewerInWitnesses(viewerCharID string, witnesses []string) bool {
	if len(witnesses) == 0 {
		// Unscoped global naming record (if any)
		return true
	}
	cleanViewer := strings.TrimSpace(viewerCharID)
	if cleanViewer == "" {
		return false
	}
	for _, w := range witnesses {
		if strings.TrimSpace(w) == cleanViewer {
			return true
		}
	}
	return false
}

func payloadStrAny(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	if s, ok := payload[key].(string); ok {
		return s
	}
	return ""
}

func extractStringSliceFromPayload(payload map[string]any, key string) []string {
	if payload == nil {
		return nil
	}
	raw, ok := payload[key]
	if !ok || raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case []string:
		out := make([]string, 0, len(typed))
		for _, s := range typed {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s, okS := item.(string); okS {
				if t := strings.TrimSpace(s); t != "" {
					out = append(out, t)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func extractStringMapFromPayload(payload map[string]any, key string) map[string]string {
	if payload == nil {
		return nil
	}
	raw, ok := payload[key]
	if !ok || raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case map[string]string:
		return cloneStringMap(typed)
	case map[string]any:
		out := make(map[string]string, len(typed))
		for k, val := range typed {
			if s, okS := val.(string); okS && strings.TrimSpace(s) != "" {
				out[domain.NormalizeLocale(k)] = strings.TrimSpace(s)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	default:
		return nil
	}
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
