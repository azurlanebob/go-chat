package director

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// SceneBeatOutput represents a single rendered beat returned by Layer 3 JSON scene_beats.
type SceneBeatOutput struct {
	BeatType                BeatType `json:"beat_type"`
	SpeakerID               string   `json:"speaker_id"`
	Action                  string   `json:"action,omitempty"`
	Dialogue                *string  `json:"dialogue"`
	InternalThought         string   `json:"internal_thought,omitempty"`
	AffinityDelta           int      `json:"affinity_delta,omitempty"`
	TrustDelta              int      `json:"trust_delta,omitempty"`
	EvaluationSummaryUpdate string   `json:"evaluation_summary_update,omitempty"`
	ActivityStateUpdate     string   `json:"activity_state_update,omitempty"`
	ShortTermAgendaUpdate   string   `json:"short_term_agenda_update,omitempty"`
	PendingHookUpdate       string   `json:"pending_hook_update,omitempty"`
	ExitIntent              string   `json:"exit_intent,omitempty"`
	ExitDestination         string   `json:"exit_destination,omitempty"`
	CompanionRelease        bool     `json:"companion_release,omitempty"`
	ImpressionTags          []string `json:"impression_tags,omitempty"`
	AcquaintanceStatus      string   `json:"acquaintance_status,omitempty"`
}

// SceneBeatsPayload wraps the structured Layer 3 multi-beat JSON array.
type SceneBeatsPayload struct {
	Beats []SceneBeatOutput `json:"beats"`
}

// KnowledgeGroup partitions beats by identical secret-knowledge signature so asymmetric
// secrets never leak across NPCs in a shared LLM prompt.
type KnowledgeGroup struct {
	Signature string
	Beats     []BeatPlan
	KnownIDs  map[string]bool
	Facts     []domain.NPCKnowledgeFact
}

// groupBeatsByKnowledgeAsymmetry analyzes whether participating NPCs have asymmetric
// knowledge of the player's secrets (name, age/birth, origin, skills, passives, suspicion).
// Returns partitioned groups and whether physical isolation (Track B) is required.
func groupBeatsByKnowledgeAsymmetry(
	beats []BeatPlan,
	npcFacts map[string][]domain.NPCKnowledgeFact,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) ([]KnowledgeGroup, bool) {
	if len(beats) == 0 {
		return nil, false
	}

	sigs := make(map[string]struct{})
	beatSigs := make([]string, len(beats))
	for i, b := range beats {
		if b.BeatType == BeatTypeNarrator {
			beatSigs[i] = "__narrator__"
			continue
		}
		sig := knowledgeSignature(npcFacts[b.SpeakerID], speaker, wp)
		beatSigs[i] = sig
		sigs[sig] = struct{}{}
	}

	asymmetric := len(sigs) > 1
	if !asymmetric {
		var sharedFacts []domain.NPCKnowledgeFact
		for _, b := range beats {
			if b.BeatType != BeatTypeNarrator {
				sharedFacts = npcFacts[b.SpeakerID]
				break
			}
		}
		return []KnowledgeGroup{{
			Signature: "shared",
			Beats:     beats,
			Facts:     sharedFacts,
		}}, false
	}

	// Preserve beat execution order while grouping contiguous or same-signature NPCs
	groups := make([]KnowledgeGroup, 0, len(beats))
	for i, b := range beats {
		sig := beatSigs[i]
		if len(groups) > 0 && groups[len(groups)-1].Signature == sig {
			groups[len(groups)-1].Beats = append(groups[len(groups)-1].Beats, b)
			continue
		}
		var facts []domain.NPCKnowledgeFact
		if b.BeatType != BeatTypeNarrator {
			facts = npcFacts[b.SpeakerID]
		}
		groups = append(groups, KnowledgeGroup{
			Signature: sig,
			Beats:     []BeatPlan{b},
			Facts:     facts,
		})
	}
	return groups, true
}

func knowledgeSignature(facts []domain.NPCKnowledgeFact, speaker *domain.PlayerCharacterContext, wp *domain.WorldPack) string {
	if speaker == nil {
		return "none"
	}
	fallbackActor := "無名旅人"
	defaultOrigin := "旅人"
	defaultOriginEN := "traveler"
	if wp != nil {
		fallbackActor = wp.ActorFallbackLabel()
		defaultOrigin = wp.OriginFallbackLabel()
		if strings.TrimSpace(wp.DefaultOriginLabelEN) != "" {
			defaultOriginEN = strings.TrimSpace(wp.DefaultOriginLabelEN)
		}
	}
	var tokens []string
	for _, f := range facts {
		tokens = append(tokens, strings.ToLower(strings.TrimSpace(f.FactCategory))+":"+strings.ToLower(strings.TrimSpace(f.FactContent)))
	}
	sort.Strings(tokens)

	hasFactFor := func(val string) bool {
		needle := strings.ToLower(strings.TrimSpace(val))
		if needle == "" {
			return false
		}
		for _, f := range facts {
			if strings.Contains(strings.ToLower(f.FactContent), needle) {
				return true
			}
		}
		return false
	}

	// Distinguish NPCs who know any hidden name, skill, passive, title, or non-default origin
	var secretMatches []string
	if speaker.Name != "" && speaker.Name != fallbackActor {
		secretMatches = append(secretMatches, fmt.Sprintf("name=%v", hasFactFor(speaker.Name)))
	}
	for _, n := range speaker.IdentityCard.Names {
		if n.Value != "" && n.Value != fallbackActor {
			secretMatches = append(secretMatches, fmt.Sprintf("cname:%s=%v", strings.ToLower(n.Value), hasFactFor(n.Value)))
		}
	}
	for _, s := range speaker.IdentityCard.Skills {
		if s.Value != "" {
			secretMatches = append(secretMatches, fmt.Sprintf("skill:%s=%v", strings.ToLower(s.Value), hasFactFor(s.Value)))
		}
	}
	for _, p := range speaker.IdentityCard.Passives {
		if p.Value != "" {
			secretMatches = append(secretMatches, fmt.Sprintf("passive:%s=%v", strings.ToLower(p.Value), hasFactFor(p.Value)))
		}
	}
	for _, t := range speaker.IdentityCard.Titles {
		if t.Value != "" {
			secretMatches = append(secretMatches, fmt.Sprintf("title:%s=%v", strings.ToLower(t.Value), hasFactFor(t.Value)))
		}
	}
	for _, o := range speaker.IdentityCard.Origins {
		val := strings.TrimSpace(o.Value)
		if val != "" && val != defaultOrigin && !strings.EqualFold(val, defaultOriginEN) {
			secretMatches = append(secretMatches, fmt.Sprintf("origin:%s=%v", strings.ToLower(val), hasFactFor(val)))
		}
	}
	sort.Strings(secretMatches)
	return strings.Join(secretMatches, ",") + "|" + strings.Join(tokens, ";")
}

// buildPublicBeatContext formats already-performed beats using ONLY public action/dialogue
// (strictly stripping internal_thought and private knowledge).
func buildPublicBeatContext(prior []SceneBeatOutput, beatNames map[string]string) string {
	if len(prior) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("Earlier public beats ALREADY performed in this same round (do NOT repeat or re-narrate them; continue forward with ONLY your own assigned beat):\n")
	for _, b := range prior {
		name := beatNames[b.SpeakerID]
		if name == "" {
			name = b.SpeakerID
		}
		content := formatBeatCanonicalContent(b)
		sb.WriteString(fmt.Sprintf("- [%s / %s]: %s\n", b.BeatType, name, content))
	}
	return sb.String()
}

func formatBeatCanonicalContent(b SceneBeatOutput) string {
	return formatBeatContentForLocale(b, domain.DefaultLocale)
}

// StripWrappingAsterisks removes paired outer or inline *...* action markers
// so action beats store clean prose without raw markdown asterisks.
func StripWrappingAsterisks(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	for len(trimmed) >= 2 && strings.HasPrefix(trimmed, "*") && strings.HasSuffix(trimmed, "*") {
		inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "*"), "*"))
		if inner == trimmed {
			break
		}
		trimmed = inner
	}
	trimmed = strings.TrimLeft(trimmed, "*")
	trimmed = strings.TrimRight(trimmed, "*")
	return strings.TrimSpace(trimmed)
}

func formatBeatActionText(b SceneBeatOutput, targetLocale string) string {
	action := StripWrappingAsterisks(b.Action)
	if action != "" {
		return action
	}
	if b.BeatType != BeatTypeActionOnly {
		return ""
	}
	switch domain.NormalizeLocale(targetLocale) {
	case "zh-TW":
		return "靜靜注視著現場"
	case "zh-CN":
		return "静静注视着现场"
	case "ja":
		return "静かに様子を見つめている"
	case "ko":
		return "조용히 상황을 지켜본다"
	default:
		return "watches silently"
	}
}

func formatBeatDialogueText(b SceneBeatOutput) string {
	if b.Dialogue == nil {
		return ""
	}
	return strings.TrimSpace(*b.Dialogue)
}

func formatBeatContentForLocale(b SceneBeatOutput, targetLocale string) string {
	action := formatBeatActionText(b, targetLocale)
	dialogue := formatBeatDialogueText(b)
	if b.BeatType == BeatTypeActionOnly || dialogue == "" {
		return action
	}
	if action != "" {
		return action + " " + dialogue
	}
	return dialogue
}

// sanitizeSecretLeakage ensures an uninformed NPC never outputs the player's unrevealed
// real name, unrevealed aliases, or unrevealed hidden origin/titles/skills/passives.
func sanitizeSecretLeakage(
	text string,
	facts []domain.NPCKnowledgeFact,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) (string, bool) {
	return sanitizeSecretLeakageForLocale(text, facts, speaker, wp, domain.DefaultLocale)
}

func localizedActorReplacement(targetLocale string, wp *domain.WorldPack) string {
	loc := domain.NormalizeLocale(targetLocale)
	switch loc {
	case "zh-TW", "zh-CN":
		if wp != nil && strings.TrimSpace(wp.ActorFallbackLabel()) != "" {
			return wp.ActorFallbackLabel()
		}
		if loc == "zh-CN" {
			return "无名旅人"
		}
		return "無名旅人"
	case "ja":
		return "旅人"
	case "ko":
		return "나그네"
	default:
		if wp != nil && strings.TrimSpace(wp.DefaultOriginLabelEN) != "" {
			return strings.ToLower(wp.DefaultOriginLabelEN)
		}
		return "traveler"
	}
}

func localizedCraftReplacement(targetLocale string) string {
	switch domain.NormalizeLocale(targetLocale) {
	case "zh-TW":
		return "某項不為人知的技藝"
	case "zh-CN":
		return "某项不为人知的技艺"
	case "ja":
		return "秘めた技"
	case "ko":
		return "숨겨진 재주"
	default:
		return "a hidden craft"
	}
}

func localizedTraitReplacement(targetLocale string) string {
	switch domain.NormalizeLocale(targetLocale) {
	case "zh-TW":
		return "某種隱密的特質"
	case "zh-CN":
		return "某种隐秘的特质"
	case "ja":
		return "秘めた気質"
	case "ko":
		return "숨겨진 기질"
	default:
		return "a quiet trait"
	}
}

func sanitizeSecretLeakageForLocale(
	text string,
	facts []domain.NPCKnowledgeFact,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
	targetLocale string,
) (string, bool) {
	if speaker == nil || strings.TrimSpace(text) == "" {
		return text, false
	}
	fallbackActor := "無名旅人"
	actorLabelEN := "traveler"
	defaultOrigin := "旅人"
	defaultOriginEN := "traveler"
	if wp != nil {
		fallbackActor = wp.ActorFallbackLabel()
		defaultOrigin = wp.OriginFallbackLabel()
		if strings.TrimSpace(wp.DefaultOriginLabelEN) != "" {
			actorLabelEN = strings.ToLower(wp.DefaultOriginLabelEN)
			defaultOriginEN = strings.ToLower(wp.DefaultOriginLabelEN)
		}
	}
	actorReplacement := actorLabelEN
	if domain.NormalizeLocale(targetLocale) != domain.DefaultLocale {
		actorReplacement = localizedActorReplacement(targetLocale, wp)
	}
	craftReplacement := localizedCraftReplacement(targetLocale)
	traitReplacement := localizedTraitReplacement(targetLocale)

	out := text
	leaked := false

	isKnown := func(term string) bool {
		needle := strings.ToLower(strings.TrimSpace(term))
		if needle == "" {
			return false
		}
		for _, f := range facts {
			if strings.Contains(strings.ToLower(f.FactContent), needle) {
				return true
			}
		}
		return false
	}

	// 1. Protect hidden real name & unrevealed self-chosen names
	nameCandidates := make([]string, 0, 1+len(speaker.IdentityCard.Names))
	if n := strings.TrimSpace(speaker.Name); n != "" && n != fallbackActor {
		nameCandidates = append(nameCandidates, n)
	}
	for _, entry := range speaker.IdentityCard.Names {
		if v := strings.TrimSpace(entry.Value); v != "" && v != fallbackActor {
			nameCandidates = append(nameCandidates, v)
		}
	}
	for _, candidate := range nameCandidates {
		if len([]rune(candidate)) < 2 {
			continue
		}
		if !isKnown(candidate) && containsTermSafe(strings.ToLower(out), strings.ToLower(candidate)) {
			leaked = true
			out = replaceCaseInsensitive(out, candidate, actorReplacement)
		}
	}

	// 2. Protect unrevealed skills, passives, titles, and non-default origins
	maskSecrets := func(entries domain.CardEntryList, replacement string, skipDefault bool) {
		for _, entry := range entries {
			val := strings.TrimSpace(entry.Value)
			if len([]rune(val)) < 2 {
				continue
			}
			if skipDefault && (val == defaultOrigin || strings.EqualFold(val, defaultOriginEN) || val == fallbackActor) {
				continue
			}
			if !isKnown(val) && containsTermSafe(strings.ToLower(out), strings.ToLower(val)) {
				leaked = true
				out = replaceCaseInsensitive(out, val, replacement)
			}
		}
	}
	maskSecrets(speaker.IdentityCard.Skills, craftReplacement, false)
	maskSecrets(speaker.IdentityCard.Passives, traitReplacement, false)
	maskSecrets(speaker.IdentityCard.Titles, actorReplacement, false)
	maskSecrets(speaker.IdentityCard.Origins, actorReplacement, true)

	return out, leaked
}

func replaceCaseInsensitive(text, target, replacement string) string {
	return replaceTermSafeCaseInsensitive(text, target, replacement)
}

func replaceTermSafeCaseInsensitive(text, target, replacement string) string {
	if target == "" || text == "" {
		return text
	}
	lowerText := strings.ToLower(text)
	lowerTarget := strings.ToLower(target)
	asciiTarget := isPureASCII(lowerTarget)

	var sb strings.Builder
	idx := 0
	for {
		pos := strings.Index(lowerText[idx:], lowerTarget)
		if pos < 0 {
			sb.WriteString(text[idx:])
			break
		}
		matchStart := idx + pos
		matchEnd := matchStart + len(target)
		if asciiTarget && !isASCIIWordBoundary(lowerText, matchStart, matchEnd) {
			sb.WriteString(text[idx : matchStart+1])
			idx = matchStart + 1
			continue
		}
		sb.WriteString(text[idx:matchStart])
		sb.WriteString(replacement)
		idx = matchEnd
	}
	return sb.String()
}

func isASCIIWordBoundary(s string, start, end int) bool {
	if start > 0 && isASCIIAlphaNumByte(s[start-1]) {
		return false
	}
	if end < len(s) && isASCIIAlphaNumByte(s[end]) {
		return false
	}
	return true
}

func isASCIIAlphaNumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

var rePersonaHiddenTrueName = regexp.MustCompile(`你的真實名字是「([^」\n]{1,40})」`)

// CollectUndisclosedNPCTrueNames returns hidden true names (and multi-part short names)
// for an NPC whose true identity is not yet known by the current viewer.
func CollectUndisclosedNPCTrueNames(npc domain.NPC) []string {
	if npc.KnownByViewer && len(npc.HiddenTrueNames) == 0 {
		return nil
	}
	visibleSet := map[string]bool{
		strings.ToLower(strings.TrimSpace(npc.Name)):          true,
		strings.ToLower(strings.TrimSpace(npc.CanonicalName)): true,
	}
	for _, tr := range npc.Translations {
		if clean := strings.ToLower(strings.TrimSpace(tr)); clean != "" {
			visibleSet[clean] = true
		}
	}

	seen := make(map[string]bool)
	var out []string
	addCandidate := func(raw string) {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			return
		}
		low := strings.ToLower(clean)
		if visibleSet[low] || seen[low] {
			return
		}
		if isPureASCII(clean) {
			if len(clean) < 3 {
				return
			}
		} else if len([]rune(clean)) < 2 {
			return
		}
		seen[low] = true
		out = append(out, clean)
	}
	addWithShortParts := func(raw string) {
		addCandidate(raw)
		for _, sep := range []string{"・", "·"} {
			if strings.Contains(raw, sep) {
				for _, part := range strings.Split(raw, sep) {
					addCandidate(part)
				}
			}
		}
	}

	for _, h := range npc.HiddenTrueNames {
		addWithShortParts(h)
	}
	if !npc.KnownByViewer {
		addWithShortParts(npc.TrueName)
		addWithShortParts(npc.TrueCanonicalName)
		if m := rePersonaHiddenTrueName.FindStringSubmatch(npc.PersonaPrompt); len(m) >= 2 {
			addWithShortParts(m[1])
		}
	}
	return out
}

// SanitizeUndisclosedNPCNamesForLocale masks undisclosed NPC true names in third-person
// action and narrator text so viewers who do not yet know an NPC's name only see their
// projected appearance callout.
func SanitizeUndisclosedNPCNamesForLocale(text string, npcs []domain.NPC, targetLocale string) (string, bool) {
	if strings.TrimSpace(text) == "" || len(npcs) == 0 {
		return text, false
	}
	type maskPair struct {
		hidden      string
		replacement string
	}
	var pairs []maskPair
	loc := domain.NormalizeLocale(targetLocale)
	for _, npc := range npcs {
		hidden := CollectUndisclosedNPCTrueNames(npc)
		if len(hidden) == 0 {
			continue
		}
		rep := strings.TrimSpace(npc.LocalizedName(loc))
		if rep == "" {
			rep = fallbackStr(npc.DisplayCanonicalName(), npc.Name)
		}
		if rep == "" {
			continue
		}
		for _, h := range hidden {
			pairs = append(pairs, maskPair{hidden: h, replacement: rep})
		}
	}
	if len(pairs) == 0 {
		return text, false
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		return len([]rune(pairs[i].hidden)) > len([]rune(pairs[j].hidden))
	})
	out := text
	masked := false
	lowerOut := strings.ToLower(out)
	for _, p := range pairs {
		if containsTermSafe(lowerOut, strings.ToLower(p.hidden)) {
			next := replaceTermSafeCaseInsensitive(out, p.hidden, p.replacement)
			if next != out {
				out = next
				lowerOut = strings.ToLower(out)
				masked = true
			}
		}
	}
	return out, masked
}

func (d *SceneDirector) generateSceneBeatsJSON(
	ctx context.Context,
	rc domain.RoomContext,
	history []domain.Message,
	beats []BeatPlan,
	speaker *domain.PlayerCharacterContext,
	npcFacts map[string][]domain.NPCKnowledgeFact,
	npcRels map[string]*domain.NPCPlayerRelationship,
	npcMems map[string]*domain.NPCMemorySummary,
	playerInv []domain.InventoryItem,
	layer1 Layer1Outcome,
	priorPublic []SceneBeatOutput,
	triggerReason string,
	wp *domain.WorldPack,
) ([]SceneBeatOutput, error) {
	if d.completer == nil {
		return nil, fmt.Errorf("completer unavailable")
	}

	targetLoc := TurnTargetLocaleFromContext(ctx)
	beatNames := make(map[string]string, len(rc.NPCs)+1)
	beatNames["narrator"] = "Narrator"
	for _, npc := range rc.NPCs {
		beatNames[npc.ID] = npcPromptDisplayName(npc, targetLoc)
	}

	sysPrompt, userPrompt := d.buildLayer3SceneBeatsPrompts(ctx, rc, history, beats, speaker, npcFacts, npcRels, npcMems, playerInv, layer1, priorPublic, beatNames, triggerReason, wp)

	var lastErr error
	attemptPrompt := userPrompt
	baseCtx := WithOllamaRepeatPenalty(WithOllamaTemperature(ctx, 0.45), 1.15)
	callCtx := WithOllamaFormat(baseCtx, buildSceneBeatsJSONSchema(beats))
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			// Escalate temperature & repeat_penalty on retries so local models break out of repetition/parse loops.
			retryCtx := WithOllamaRepeatPenalty(WithOllamaTemperature(ctx, 0.78), 1.25)
			callCtx = WithOllamaFormat(retryCtx, buildSceneBeatsJSONSchema(beats))
		}
		meta := &LLMCallMeta{}
		attemptCtx := WithLLMCallMeta(callCtx, meta)
		started := time.Now()
		raw, err := d.completer.Complete(attemptCtx, sysPrompt, attemptPrompt)
		elapsedMs := time.Since(started).Milliseconds()
		if err != nil {
			d.recordLLMLogFromMeta(wp.ID, rc.RoomID, "gm_scene_beats", "", meta, sysPrompt+"\n\n"+attemptPrompt, "", "error", err, elapsedMs)
			return nil, err
		}
		parsed, err := parseAndValidateSceneBeats(raw, beats)
		if err != nil {
			d.recordLLMLogFromMeta(wp.ID, rc.RoomID, "gm_scene_beats", "", meta, sysPrompt+"\n\n"+attemptPrompt, raw, "parse_error", err, elapsedMs)
			lastErr = err
			attemptPrompt = fmt.Sprintf("%s\n\n[Validation Error on previous JSON — fix and output ONLY valid JSON]: %s", userPrompt, err.Error())
			continue
		}
		if repNPCName, repeated := detectRepetitiveSceneBeats(parsed, history, rc.NPCs); repeated && attempt < 2 {
			d.recordLLMLogFromMeta(wp.ID, rc.RoomID, "gm_scene_beats", "", meta, sysPrompt+"\n\n"+attemptPrompt, raw, "repetition_retry", fmt.Errorf("repeated dialogue for %s", repNPCName), elapsedMs)
			lastErr = fmt.Errorf("repeated dialogue for %s", repNPCName)
			attemptPrompt = fmt.Sprintf("%s\n\n[ANTI-REPETITION ERROR: Your previous response for %s repeated an earlier turn almost word-for-word. Write a FRESH action and FRESH dialogue that directly responds to the player's latest message and advances the scene!]", userPrompt, repNPCName)
			continue
		}
		d.recordLLMLogFromMeta(wp.ID, rc.RoomID, "gm_scene_beats", "", meta, sysPrompt+"\n\n"+attemptPrompt, raw, "ok", nil, elapsedMs)
		return parsed, nil
	}
	return nil, lastErr
}

func buildSceneBeatsJSONSchema(planned []BeatPlan) map[string]any {
	speakerSeen := make(map[string]bool, len(planned)+1)
	speakerIDs := make([]string, 0, len(planned)+1)
	beatTypeSeen := make(map[string]bool, len(planned)+1)
	beatTypes := make([]string, 0, len(planned)+1)
	for _, b := range planned {
		id := strings.TrimSpace(b.SpeakerID)
		if b.BeatType == BeatTypeNarrator {
			id = "narrator"
		}
		if id != "" && !speakerSeen[id] {
			speakerSeen[id] = true
			speakerIDs = append(speakerIDs, id)
		}
		bt := string(b.BeatType)
		if bt != "" && !beatTypeSeen[bt] {
			beatTypeSeen[bt] = true
			beatTypes = append(beatTypes, bt)
		}
	}
	speakerProp := map[string]any{"type": "string"}
	if len(speakerIDs) > 0 {
		speakerProp["enum"] = speakerIDs
	}
	if len(beatTypes) == 0 {
		beatTypes = []string{
			string(BeatTypeNarrator),
			string(BeatTypeDialogue),
			string(BeatTypeActionOnly),
			string(BeatTypeInterrupt),
		}
	}

	beatsArraySchema := map[string]any{
		"type": "array",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"beat_type": map[string]any{
					"type": "string",
					"enum": beatTypes,
				},
				"speaker_id":       speakerProp,
				"action":           map[string]any{"type": "string"},
				"dialogue":                  map[string]any{"type": []string{"string", "null"}},
				"internal_thought":          map[string]any{"type": "string"},
				"affinity_delta":            map[string]any{"type": "integer"},
				"trust_delta":               map[string]any{"type": "integer"},
				"evaluation_summary_update": map[string]any{"type": "string"},
				"activity_state_update":     map[string]any{"type": "string"},
				"short_term_agenda_update":  map[string]any{"type": "string"},
				"pending_hook_update":       map[string]any{"type": "string"},
				"exit_intent": map[string]any{
					"type": "string",
					"enum": []string{"none", "leave_scene", "move_to_location"},
				},
				"exit_destination":    map[string]any{"type": "string"},
				"companion_release":   map[string]any{"type": "boolean"},
				"acquaintance_status": map[string]any{"type": "string"},
				"impression_tags": map[string]any{
					"type":  "array",
					"items": map[string]any{"type": "string"},
				},
			},
			"required": []string{"beat_type", "speaker_id", "action", "dialogue"},
		},
	}
	if len(planned) > 0 {
		beatsArraySchema["minItems"] = len(planned)
		beatsArraySchema["maxItems"] = len(planned)
	}

	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"beats": beatsArraySchema,
		},
		"required": []string{"beats"},
	}
}

func parseAndValidateSceneBeats(raw string, planned []BeatPlan) ([]SceneBeatOutput, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty scene_beats json")
	}
	var payload SceneBeatsPayload
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return nil, err
	}
	if len(payload.Beats) == 0 {
		return nil, fmt.Errorf("scene_beats returned 0 beats")
	}
	if len(planned) > 0 && len(payload.Beats) != len(planned) {
		return nil, fmt.Errorf("scene_beats returned %d beats, expected strictly %d matching planned beats", len(payload.Beats), len(planned))
	}

	expectedSpeakers := make(map[string]int, len(planned))
	expectedPairs := make(map[string]int, len(planned))
	for _, p := range planned {
		sid := strings.TrimSpace(p.SpeakerID)
		if p.BeatType == BeatTypeNarrator {
			sid = "narrator"
		}
		expectedSpeakers[sid]++
		expectedPairs[sid+"|"+string(p.BeatType)]++
	}

	out := make([]SceneBeatOutput, 0, len(payload.Beats))
	for i, b := range payload.Beats {
		if !b.BeatType.IsValid() {
			return nil, fmt.Errorf("beat[%d] invalid beat_type %q", i, b.BeatType)
		}
		if b.BeatType == BeatTypeNarrator {
			b.SpeakerID = "narrator"
		}
		if len(planned) > 0 {
			if expectedSpeakers[b.SpeakerID] <= 0 {
				return nil, fmt.Errorf("beat[%d] unauthorized or duplicate speaker_id %q", i, b.SpeakerID)
			}
			pairKey := b.SpeakerID + "|" + string(b.BeatType)
			if expectedPairs[pairKey] <= 0 {
				return nil, fmt.Errorf("beat[%d] beat_type %q does not match planned beat for speaker_id %q", i, b.BeatType, b.SpeakerID)
			}
			expectedSpeakers[b.SpeakerID]--
			expectedPairs[pairKey]--
		}
		if b.BeatType == BeatTypeActionOnly {
			b.Dialogue = nil
			if strings.TrimSpace(b.Action) == "" {
				return nil, fmt.Errorf("beat[%d] action_only requires non-empty action", i)
			}
		} else {
			if (b.Dialogue == nil || strings.TrimSpace(*b.Dialogue) == "") && strings.TrimSpace(b.Action) == "" {
				return nil, fmt.Errorf("beat[%d] requires dialogue or action", i)
			}
		}
		switch strings.TrimSpace(b.AcquaintanceStatus) {
		case domain.AcquaintanceStranger, domain.AcquaintanceAcquainted, domain.AcquaintanceFamiliar, domain.AcquaintanceTrusted, domain.AcquaintanceHostile:
			b.AcquaintanceStatus = strings.TrimSpace(b.AcquaintanceStatus)
		default:
			b.AcquaintanceStatus = ""
		}
		b.AffinityDelta = domain.ClampAffinityDelta(b.AffinityDelta)
		b.TrustDelta = domain.ClampTrustDelta(b.TrustDelta)
		b.EvaluationSummaryUpdate = strings.TrimSpace(b.EvaluationSummaryUpdate)
		b.ActivityStateUpdate = strings.TrimSpace(b.ActivityStateUpdate)
		b.ShortTermAgendaUpdate = strings.TrimSpace(b.ShortTermAgendaUpdate)
		b.PendingHookUpdate = strings.TrimSpace(b.PendingHookUpdate)
		b.ExitDestination = strings.TrimSpace(b.ExitDestination)
		switch strings.TrimSpace(b.ExitIntent) {
		case "leave_scene", "move_to_location":
			b.ExitIntent = strings.TrimSpace(b.ExitIntent)
		default:
			b.ExitIntent = "none"
		}
		out = append(out, b)
	}
	return out, nil
}

func (d *SceneDirector) buildLayer3SceneBeatsPrompts(
	ctx context.Context,
	rc domain.RoomContext,
	history []domain.Message,
	beats []BeatPlan,
	speaker *domain.PlayerCharacterContext,
	npcFacts map[string][]domain.NPCKnowledgeFact,
	npcRels map[string]*domain.NPCPlayerRelationship,
	npcMems map[string]*domain.NPCMemorySummary,
	playerInv []domain.InventoryItem,
	layer1 Layer1Outcome,
	priorPublic []SceneBeatOutput,
	beatNames map[string]string,
	triggerReason string,
	wp *domain.WorldPack,
) (string, string) {
	pack := resolveWorldPackPtr(wp)
	sceneDesc := formatSceneDescWithWorld(rc.Scene, &pack)
	actorLabel := pack.ActorFallbackLabel()
	eraLabel := pack.CanonicalEraLabel()
	charID := ""
	if speaker != nil {
		charID = speaker.ID
	}

	var npcToNPCRels []domain.NPCPlayerRelationship
	presentNPCIDs := make([]string, 0, len(rc.NPCs))
	presentByID := make(map[string]domain.NPC, len(rc.NPCs))
	for _, n := range rc.NPCs {
		if n.IsPresentInScene() {
			presentNPCIDs = append(presentNPCIDs, n.ID)
			presentByID[n.ID] = n
		}
	}
	if len(presentNPCIDs) >= 2 {
		npcToNPCRels = d.listNPCToNPCRelationshipsAt(ctx, pack.ID, presentNPCIDs, rc.Scene.StarTimestamp)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("You are the Layer 3 Multi-Character Scene Performer for %s.\n", fallbackStr(pack.DisplayName, "Taleweaving")))
	if strings.TrimSpace(pack.GenreRules.WorldPrompt) != "" {
		sb.WriteString(fmt.Sprintf("World Lore: %s\n", strings.TrimSpace(pack.GenreRules.WorldPrompt)))
	}
	sb.WriteString(fmt.Sprintf("Current Scene (%s): %s\n", triggerReason, sceneDesc))

	if len(layer1.FactNotes) > 0 {
		sb.WriteString("\n[Layer 1 Deterministic Hard Rules — MUST OBEY]\n")
		for _, note := range layer1.FactNotes {
			sb.WriteString("- " + note + "\n")
		}
	}
	targetLoc := TurnTargetLocaleFromContext(ctx)
	latestUserText := extractLatestUserTurnText(history)
	isProvokedTurn := HasPhysicalProvocationCue(latestUserText)
	asOfTs := rc.Scene.StarTimestamp
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		asOfTs = speaker.CurrentStarTimestamp
	}
	absentAnalysis := d.analyzeMentionedAbsentNPCs(ctx, rc, history, beats, priorPublic, asOfTs, targetLoc, &pack)
	if notPresent := CollectNotPresentMentionedNPCsScoped(rc, history, npcMems, absentAnalysis.acquaintedAbsentIDs); len(notPresent) > 0 {
		sb.WriteString(FormatNotPresentConstraintBlock(rc.Scene.Location, notPresent))
	}

	if speaker != nil {
		sb.WriteString("\n[Player Public Appearance ONLY — hidden name, age, class, and secrets MUST NOT be guessed or leaked]\n")
		sb.WriteString(formatVisibilityProfileWithWorld(speaker, &pack) + "\n")
	}

	roleplayStyle := "寫實中世紀黑暗奇幻風格"
	if pack.Genre != "" && pack.Genre != "medieval_fantasy" {
		roleplayStyle = "寫實沉浸式世界觀風格"
	}
	langRule := buildOutputLanguageRule(targetLoc)
	if targetLoc == domain.DefaultLocale {
		sb.WriteString(fmt.Sprintf("\n[風格鐵則]\n依%s扮演角色，不進行道德說教；以自然英文撰寫 action 與 dialogue。\n[Show, Don't Tell — STRICT SEPARATION]\n- Put ONLY externally observable physical expressions, gaze, posture, gestures, or audible sounds in \"action\". NEVER put inner thoughts, hidden motives, suspicions, or mental calculations inside \"action\" or \"dialogue\".\n- Put spoken words ONLY in \"dialogue\" (or null for action_only).\n- Put 1 brief private sentence of inner motive/thought (for sentient NPCs) or 1 short non-anthropomorphic animal instinct phrase (for creatures) in \"internal_thought\". It stays strictly backend-only and is NEVER shown to players or storybooks.\n", roleplayStyle))
	} else {
		sb.WriteString(fmt.Sprintf("\n[風格與原生語系直出鐵則]\n依%s扮演角色，不進行道德說教；請直接以「%s」撰寫 \"action\" 與 \"dialogue\"（完整保留該語系自然語感、語氣與敘事韻味，禁止先翻寫英文）。\n[Show, Don't Tell — STRICT SEPARATION]\n- Put ONLY externally observable physical expressions, gaze, posture, gestures, or audible sounds in \"action\". NEVER put inner thoughts, hidden motives, suspicions, or mental calculations inside \"action\" or \"dialogue\".\n- Put spoken words ONLY in \"dialogue\" (or null for action_only).\n- Put 1 brief private sentence of inner motive/thought (for sentient NPCs) or 1 short non-anthropomorphic animal instinct phrase (for creatures) in \"internal_thought\" (concise English or %s). It stays strictly backend-only and is NEVER shown to players or storybooks.\n", roleplayStyle, langRule, targetLoc))
	}
	if len(beats) == 1 {
		sb.WriteString("\n[STRICT BEAT COUNT]\nOutput EXACTLY 1 beat in the \"beats\" array matching Planned Beat #1 (exact speaker_id and beat_type). Do NOT add extra beats, do NOT write actions or dialogue for the player or any other character, and do NOT repeat events already performed in earlier beats.\n")
	} else {
		sb.WriteString(fmt.Sprintf("\n[STRICT BEAT COUNT]\nOutput EXACTLY %d beats in the \"beats\" array — strictly 1-to-1 matching the Planned Beats below (exact speaker_id and beat_type). Do NOT invent extra beats, do NOT duplicate any speaker, do NOT write actions or dialogue for the player or unscheduled characters, and do NOT repeat events already performed in earlier beats.\n", len(beats)))
	}
	sb.WriteString("\n[Planned Beats & Per-Character Constraints]\n")
	for i, b := range beats {
		if b.BeatType == BeatTypeNarrator {
			if targetLoc == domain.DefaultLocale {
				sb.WriteString(fmt.Sprintf("%d. beat_type=%q speaker_id=\"narrator\" cue=%q (Write 1-2 sentences of concise evocative English environment/atmosphere narration ONLY in %s without moral lecturing; NEVER speak dialogue for any character, NEVER narrate multi-turn NPC exchanges or player reactions, and NEVER leak hidden player names/traits.)\n",
					i+1, b.BeatType, b.Cue, roleplayStyle))
			} else {
				sb.WriteString(fmt.Sprintf("%d. beat_type=%q speaker_id=\"narrator\" cue=%q (直接以「%s」撰寫 1-2 句具臨場感的環境／氛圍旁白，依%s表現，不進行道德說教；嚴禁替任何角色說台詞、嚴禁包辦多輪對話或玩家反應，亦嚴禁洩漏玩家未公開的姓名或隱藏設定。)\n",
					i+1, b.BeatType, b.Cue, langRule, roleplayStyle))
			}
			for _, pn := range rc.ActiveNPCs() {
				if hidden := CollectUndisclosedNPCTrueNames(pn); len(hidden) > 0 {
					sb.WriteString(fmt.Sprintf("   [Undisclosed NPC Identity Guard]: Refer to %q ONLY by their visible callout %q—NEVER reveal or write their undisclosed true name (%s) in narration.\n",
						npcPromptDisplayName(pn, targetLoc), pn.LocalizedName(targetLoc), strings.Join(hidden, " / ")))
				}
			}
			continue
		}
		npc := b.NPC
		if npc == nil {
			continue
		}
		displayName := npcPromptDisplayName(*npc, targetLoc)
		shortName := npc.ShortCanonicalName()
		nameLabel := fmt.Sprintf("%q", displayName)
		if shortName != "" && shortName != displayName && targetLoc == domain.DefaultLocale {
			nameLabel = fmt.Sprintf("%q (short_name=%q)", displayName, shortName)
		}
		isCreature := !npc.CanSpeakDialogue()
		if isCreature {
			sb.WriteString(fmt.Sprintf("%d. beat_type=%q speaker_id=%q name=%s entity_kind=\"creature\" can_speak=false size_tier=%q\n",
				i+1, b.BeatType, npc.ID, nameLabel, domain.NormalizeSizeTier(npc.SizeTier)))
			if strings.TrimSpace(npc.OutwardDemeanor) != "" {
				sb.WriteString("   Outward sensory demeanor (visible/audible habits ONLY): " + npc.OutwardDemeanor + "\n")
			}
			if strings.TrimSpace(npc.InnerMotivation) != "" {
				sb.WriteString("   Hidden animal instinct drive (backend-only, NEVER expose in action): " + npc.InnerMotivation + "\n")
			}
		} else {
			sb.WriteString(fmt.Sprintf("%d. beat_type=%q speaker_id=%q name=%s gender=%q body_type=%q size_tier=%q persona=%q style=%q goal=%q\n",
				i+1, b.BeatType, npc.ID, nameLabel, npc.Gender, npc.BodyType, domain.NormalizeSizeTier(npc.SizeTier), npc.PersonaPrompt, npc.SpeakingStyle, npc.LifeGoal))
			if hidden := CollectUndisclosedNPCTrueNames(*npc); len(hidden) > 0 {
				sb.WriteString(fmt.Sprintf("   [Undisclosed Identity Isolation]: The traveler does NOT yet know your true name (%s). In third-person \"action\", NEVER write your undisclosed true name—describe movements using third-person pronouns or your visible callout (%q). Only speak your true name in \"dialogue\" if you deliberately choose to introduce yourself aloud.\n",
					strings.Join(hidden, " / "), npc.LocalizedName(targetLoc)))
			}
			if strings.TrimSpace(npc.OutwardDemeanor) != "" {
				sb.WriteString("   Outward demeanor (observable habits/mannerisms): " + npc.OutwardDemeanor + "\n")
			}
			if strings.TrimSpace(npc.InnerMotivation) != "" {
				sb.WriteString("   Hidden inner motivation (keep private in internal_thought, NEVER state directly in action): " + npc.InnerMotivation + "\n")
			}
			if strings.TrimSpace(npc.ShortTermGoal) != "" {
				sb.WriteString("   Short-term goal: " + npc.ShortTermGoal + "\n")
			}
			if selfBlock := d.formatNPCSelfAwarenessBlock(ctx, rc, *npc, speaker, npcRels[npc.ID], npcToNPCRels, presentByID, &pack); selfBlock != "" {
				sb.WriteString(selfBlock)
			}
			if npc.PersonalityProfile != nil {
				prof := *npc.PersonalityProfile
				if npc.SurfacePersona != "" && prof.SurfacePersona == "" {
					prof.SurfacePersona = npc.SurfacePersona
				}
				sb.WriteString("   Personality: " + formatNPCPersonality(&prof) + "\n")
			} else if strings.TrimSpace(npc.SurfacePersona) != "" {
				sb.WriteString("   Surface mask (maintain aloud, hide true motives in internal_thought): " + npc.SurfacePersona + "\n")
			}
			if len(npc.Anomalies) > 0 {
				var anchors []string
				for _, a := range npc.Anomalies {
					if strings.TrimSpace(a.BackstoryEN) != "" {
						anchors = append(anchors, fmt.Sprintf("%s=%d (%s)", a.Dimension, a.Value, a.BackstoryEN))
					}
				}
				if len(anchors) > 0 {
					sb.WriteString("   Backstory anchors: " + strings.Join(anchors, "; ") + "\n")
				}
			}
			for _, line := range absentAnalysis.perSpeakerGuidance[npc.ID] {
				sb.WriteString("   " + line + "\n")
			}
		}
		if rel := npcRels[npc.ID]; rel != nil {
			sb.WriteString("   " + formatNPCRelationshipPromptNote(rel) + "\n")
		}
		if mem := npcMems[npc.ID]; mem != nil && strings.TrimSpace(mem.Summary) != "" {
			sb.WriteString("   " + formatNPCMemoryPromptNote(mem) + "\n")
		}
		if thoughts := d.recentInternalThoughtsScoped(ctx, pack.ID, rc.RoomID, npc.ID, charID); len(thoughts) > 0 {
			sb.WriteString("   Recent outward & private inner motive continuity (backend-only, NEVER expose motives aloud): " + strings.Join(thoughts, " | ") + "\n")
		}
		if speaker != nil {
			facts := domain.SelectTieredNPCKnowledge(npcFacts[npc.ID], 10, 8)
			if len(facts) == 0 {
				sb.WriteString(fmt.Sprintf("   Known facts about %s (%s): NONE — do NOT reveal unknown real name, exact age, or hidden abilities.\n", actorLabel, eraLabel))
			} else {
				var factStrs []string
				for _, f := range facts {
					factStrs = append(factStrs, f.FactContent)
				}
				sb.WriteString(fmt.Sprintf("   Known facts about %s: %s\n", actorLabel, strings.Join(factStrs, "; ")))
			}
			assess := EvaluatePairwiseInfluence(speaker, *npc, npcFacts[npc.ID], npcRels[npc.ID], playerInv, rc.Scene, &pack)
			var dirs []string
			dirs = append(dirs, assess.PromptDirectives...)
			if isProvokedTurn {
				dirs = append(dirs, EvaluatePhysicalProvocationReaction(*npc, assess))
			}
			if len(dirs) > 0 {
				sb.WriteString("   Situational Influence & Behavioral Guidance (NEVER output numbers/stats/jargon; act naturally in-world):\n")
				for _, dirNote := range dirs {
					sb.WriteString("     - " + dirNote + "\n")
				}
			}
		} else if isProvokedTurn {
			assess := EvaluatePairwiseInfluence(nil, *npc, npcFacts[npc.ID], npcRels[npc.ID], playerInv, rc.Scene, &pack)
			sb.WriteString("   Situational Influence & Behavioral Guidance (NEVER output numbers/stats/jargon; act naturally in-world):\n")
			sb.WriteString("     - " + EvaluatePhysicalProvocationReaction(*npc, assess) + "\n")
		}
		if isCreature {
			sb.WriteString("   Constraint: NON-SPEAKING CREATURE (entity_kind=\"creature\", can_speak=false) -> set \"beat_type\": \"action_only\", \"dialogue\": null. Write \"action\" STRICTLY in third-person pure external sensory observation ONLY (visible posture, fur/ears/tail/eyes, movement, and natural animal sounds like low bark, growl, whine, hiss). ABSOLUTELY FORBIDDEN in \"action\": first-person pronouns (\"I\", \"me\", \"my\", \"mine\", \"myself\"), human speech, or anthropomorphized thoughts/guesses (\"unsure whether\", \"wondering\", \"deciding\", \"suspecting\", \"thinking\"). Put ONLY 1 concise non-anthropomorphic animal instinct/vigilance phrase (e.g. \"guarded of unfamiliar scent; seeks food\") in \"internal_thought\".\n")
		} else if b.BeatType == BeatTypeActionOnly {
			sb.WriteString("   Constraint: beat_type is \"action_only\" -> set \"dialogue\": null and write ONLY a vivid observable physical action in \"action\" (no spoken words, no inner monologue in \"action\").\n")
		} else if b.BeatType == BeatTypeInterrupt {
			sb.WriteString("   Constraint: beat_type is \"interrupt\" -> sharp immediate observable reaction/interruption grounded in character motivation.\n")
		}
	}

	if targetLoc == domain.DefaultLocale {
		sb.WriteString(`
[Output Format — Strict JSON ONLY, Canonical English]
Output ONLY valid JSON:
{
  "beats": [
    {
      "beat_type": "narrator" | "dialogue" | "action_only" | "interrupt",
      "speaker_id": "narrator" | "<exact npc speaker_id>",
      "action": "optional brief English externally observable physical action without asterisks (for creatures: strict third-person sensory observation ONLY)",
      "dialogue": "spoken English dialogue (1-3 sentences), OR null when beat_type is action_only",
      "internal_thought": "1 concise backend-only sentence of private inner motive (or non-anthropomorphic animal instinct drive for creatures; NEVER shown to players)",
      "affinity_delta": 0,
      "trust_delta": 0,
      "evaluation_summary_update": "optional 1-sentence updated subjective opinion of the speaker (only when opinion shifts)",
      "activity_state_update": "optional updated physical pose/activity when continuing or shifting task",
      "short_term_agenda_update": "Concrete Anchor Rule: when proposing ANY test, wager, quest, errand, or rendezvous, record the concrete target + next condition here",
      "pending_hook_update": "optional unresolved social hook/favor owed",
      "exit_intent": "none | leave_scene | move_to_location (NEVER exit mid-question when politely addressed!)",
      "exit_destination": "target location name only when exit_intent=move_to_location",
      "companion_release": false,
      "acquaintance_status": "optional: stranger|acquainted|familiar|trusted|hostile",
      "impression_tags": ["optional concise English impression tags"]
    }
  ]
}
All "action" and "dialogue" text MUST be in natural, evocative Canonical English. Keep affinity_delta and trust_delta in [-20, 20].`)
	} else {
		sb.WriteString(fmt.Sprintf(`
[Output Format — Strict JSON ONLY, Native %s]
Output ONLY valid JSON:
{
  "beats": [
    {
      "beat_type": "narrator" | "dialogue" | "action_only" | "interrupt",
      "speaker_id": "narrator" | "<exact npc speaker_id>",
      "action": "以「%s」撰寫的簡短外在可見肢體動作（不加星號；非智慧生物僅限第三人稱純感官觀察）",
      "dialogue": "以「%s」撰寫的角色口語台詞（1-3 句），若 beat_type 為 action_only 則填 null",
      "internal_thought": "1 concise backend-only sentence of private inner motive (or non-anthropomorphic animal instinct drive for creatures; NEVER shown to players)",
      "affinity_delta": 0,
      "trust_delta": 0,
      "evaluation_summary_update": "optional 1-sentence updated subjective opinion of the speaker (only when opinion shifts)",
      "activity_state_update": "optional updated physical pose/activity when continuing or shifting task",
      "short_term_agenda_update": "Concrete Anchor Rule: when proposing ANY test, wager, quest, errand, or rendezvous, record the concrete target + next condition here",
      "pending_hook_update": "optional unresolved social hook/favor owed",
      "exit_intent": "none | leave_scene | move_to_location (NEVER exit mid-question when politely addressed!)",
      "exit_destination": "target location name only when exit_intent=move_to_location",
      "companion_release": false,
      "acquaintance_status": "optional: stranger|acquainted|familiar|trusted|hostile",
      "impression_tags": ["optional concise English impression tags"]
    }
  ]
}
All "action" and "dialogue" text MUST be written directly in %s (NEVER translate through English first). Keep JSON keys and enum values exact, and keep affinity_delta and trust_delta in [-20, 20].`, targetLoc, langRule, langRule, langRule))
	}

	var ub strings.Builder
	if len(history) > 0 {
		ub.WriteString(buildHistoryPromptForLocale(history, &pack, rc.NPCs, targetLoc, TurnHistoryTranslationsFromContext(ctx)))
	}
	if pub := buildPublicBeatContext(priorPublic, beatNames); pub != "" {
		ub.WriteString("\n" + pub)
	}
	return sb.String(), ub.String()
}

// Legacy wrappers preserved for compatibility; delegates to scoped (world_id, npc_id, character_id) storage.
func (d *SceneDirector) recordInternalThought(roomID, npcID, thought string) {
	d.recordInternalThoughtScoped(context.Background(), domain.DefaultWorldID, roomID, npcID, "", thought, 0, nil, "", 0)
}

func (d *SceneDirector) recentInternalThoughts(roomID, npcID string) []string {
	return d.recentInternalThoughtsScoped(context.Background(), domain.DefaultWorldID, roomID, npcID, "")
}

var (
	creatureFirstPersonMyRE = regexp.MustCompile(`(?i)\bmy\b`)
	creatureFirstPersonIRE  = regexp.MustCompile(`(?i)\b(?:i|me|myself)\b`)
	creatureInnerVerbRE     = regexp.MustCompile(`(?i)(?:,\s*|\s+)(?:unsure whether|not sure whether|wondering (?:if|whether)|suspecting|deciding whether|thinking about)\b[^.!?]*[.!?]?`)
)

// sanitizeCreatureAction enforces strict third-person sensory observation on non-speaking
// creature outputs, stripping accidental first-person pronouns or anthropomorphized inner guesses.
func sanitizeCreatureAction(action, displayName string) string {
	cleaned := strings.TrimSpace(action)
	if cleaned == "" {
		return ""
	}
	cleaned = strings.TrimSpace(strings.Trim(cleaned, "*"))
	cleaned = creatureInnerVerbRE.ReplaceAllString(cleaned, "")
	cleaned = creatureFirstPersonMyRE.ReplaceAllString(cleaned, "its")
	subject := strings.TrimSpace(displayName)
	if subject == "" {
		subject = "the creature"
	}
	cleaned = creatureFirstPersonIRE.ReplaceAllString(cleaned, subject)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	cleaned = strings.TrimSpace(strings.TrimRight(cleaned, ",;"))
	if cleaned != "" && !strings.HasSuffix(cleaned, ".") && !strings.HasSuffix(cleaned, "!") && !strings.HasSuffix(cleaned, "?") {
		cleaned += "."
	}
	return cleaned
}

func extractLatestUserTurnText(history []domain.Message) string {
	if len(history) == 0 {
		return ""
	}
	var parts []string
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.SenderType != domain.SenderUser && m.EntryType != domain.EntryTypeAction {
			if len(parts) > 0 {
				break
			}
			continue
		}
		if txt := strings.TrimSpace(m.EffectiveText()); txt != "" {
			parts = append(parts, txt)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	for i, j := 0, len(parts)-1; i < j; i, j = i+1, j-1 {
		parts[i], parts[j] = parts[j], parts[i]
	}
	return strings.Join(parts, "\n")
}

// formatDualTrackThoughtEntry pairs the NPC/creature's outward expression with its private
// inner motive for backend-only AI context continuity across 1-3 rounds.
func formatDualTrackThoughtEntry(outward, thought string) string {
	t := strings.TrimSpace(thought)
	if t == "" {
		return ""
	}
	o := strings.TrimSpace(outward)
	if o == "" {
		return t
	}
	return fmt.Sprintf("[Outward: %s] -> [Inner motive: %s]", truncateRunes(o, 140), truncateRunes(t, 160))
}

// scopeHistoryForLayer3Beats isolates non-companion local/newly-spawned NPCs from reading
// cross-location conversation history or turns prior to their arrival at the current scene.
func scopeHistoryForLayer3Beats(rc domain.RoomContext, history []domain.Message, beats []BeatPlan) []domain.Message {
	if len(history) == 0 {
		return history
	}
	hasLocalNonCompanion := false
	var earliestNonCompanionSpawnTs int64
	for _, b := range beats {
		if b.BeatType == BeatTypeNarrator || b.NPC == nil {
			continue
		}
		if b.NPC.EffectiveMobility() != domain.NPCMobilityCompanion {
			hasLocalNonCompanion = true
			if b.NPC.IsDynamic && b.NPC.DiscoveredStarTimestamp > 0 {
				if earliestNonCompanionSpawnTs == 0 || b.NPC.DiscoveredStarTimestamp < earliestNonCompanionSpawnTs {
					earliestNonCompanionSpawnTs = b.NPC.DiscoveredStarTimestamp
				}
			}
		}
	}
	if !hasLocalNonCompanion {
		return history
	}

	curLoc := strings.TrimSpace(rc.Scene.Location)
	if curLoc == "" {
		return history
	}

	// Walk backwards while messages belong to the current contiguous visit at curLoc.
	// Always keep the latest user message (last element if SenderUser) so the triggering line is preserved.
	startIdx := len(history) - 1
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.SceneSnapshot != nil && strings.TrimSpace(m.SceneSnapshot.Location) != "" && !LocationsMatch(m.SceneSnapshot.Location, curLoc) {
			break
		}
		startIdx = i
	}
	locSlice := history[startIdx:]
	if len(locSlice) == 0 {
		return history[len(history)-1:]
	}
	if earliestNonCompanionSpawnTs <= 0 {
		return locSlice
	}
	filtered := make([]domain.Message, 0, len(locSlice))
	for i, m := range locSlice {
		isTriggeringLatest := i == len(locSlice)-1 && m.SenderType == domain.SenderUser
		if isTriggeringLatest || m.StarTimestamp <= 0 || m.StarTimestamp >= earliestNonCompanionSpawnTs {
			filtered = append(filtered, m)
		}
	}
	if len(filtered) == 0 {
		return locSlice[len(locSlice)-1:]
	}
	return filtered
}

type absentNPCAnalysisResult struct {
	acquaintedAbsentIDs map[string]bool
	perSpeakerGuidance  map[string][]string
}

func (d *SceneDirector) analyzeMentionedAbsentNPCs(
	ctx context.Context,
	rc domain.RoomContext,
	history []domain.Message,
	beats []BeatPlan,
	priorPublic []SceneBeatOutput,
	asOfStarTs int64,
	targetLocale string,
	wp *domain.WorldPack,
) absentNPCAnalysisResult {
	res := absentNPCAnalysisResult{
		acquaintedAbsentIDs: make(map[string]bool),
		perSpeakerGuidance:  make(map[string][]string),
	}

	var texts []string
	for _, m := range history {
		if txt := strings.TrimSpace(m.EffectiveText()); txt != "" {
			texts = append(texts, txt)
		}
	}
	for _, pb := range priorPublic {
		if strings.TrimSpace(pb.Action) != "" {
			texts = append(texts, pb.Action)
		}
		if pb.Dialogue != nil && strings.TrimSpace(*pb.Dialogue) != "" {
			texts = append(texts, *pb.Dialogue)
		}
	}
	joinedLower := strings.ToLower(strings.Join(texts, "\n"))
	if joinedLower == "" {
		return res
	}

	presentIDs := make(map[string]bool, len(rc.NPCs))
	seenAbsent := make(map[string]bool)
	var absentPool []domain.NPC
	for _, n := range rc.NPCs {
		if n.IsPresentInScene() {
			presentIDs[n.ID] = true
		} else if n.ID != "" {
			seenAbsent[n.ID] = true
			absentPool = append(absentPool, n)
		}
	}
	for _, wn := range d.listWorldNPCsForScene(ctx, wp.ID) {
		if wn.ID == "" || presentIDs[wn.ID] || seenAbsent[wn.ID] {
			continue
		}
		if asOfStarTs > 0 && wn.IsDynamic && wn.DiscoveredStarTimestamp > asOfStarTs {
			continue
		}
		seenAbsent[wn.ID] = true
		absentPool = append(absentPool, wn)
	}

	var mentionedAbsent []domain.NPC
	for _, abs := range absentPool {
		if isNPCMentionedInText(abs, joinedLower) {
			mentionedAbsent = append(mentionedAbsent, abs)
		}
	}
	if len(mentionedAbsent) == 0 {
		return res
	}

	var speakingSentientIDs []string
	for _, b := range beats {
		if b.BeatType != BeatTypeNarrator && b.NPC != nil && b.NPC.CanSpeakDialogue() {
			speakingSentientIDs = append(speakingSentientIDs, b.NPC.ID)
		}
	}
	if len(speakingSentientIDs) == 0 {
		return res
	}

	queryIDs := make([]string, 0, len(speakingSentientIDs)+len(mentionedAbsent))
	queryIDs = append(queryIDs, speakingSentientIDs...)
	for _, abs := range mentionedAbsent {
		queryIDs = append(queryIDs, abs.ID)
	}
	rels := d.listNPCToNPCRelationshipsAt(ctx, wp.ID, queryIDs, asOfStarTs)
	relByPair := make(map[string]domain.NPCPlayerRelationship, len(rels))
	for _, r := range rels {
		relByPair[npcRelationEntityID(r.NPCID, r.TargetCharacterID)] = r
	}

	for _, spID := range speakingSentientIDs {
		for _, abs := range mentionedAbsent {
			absDisplay := abs.LocalizedName(targetLocale)
			if absDisplay == "" {
				absDisplay = abs.DisplayCanonicalName()
			}
			rel, hasRel := relByPair[npcRelationEntityID(spID, abs.ID)]
			if hasRel && strings.ToLower(strings.TrimSpace(rel.AcquaintanceStatus)) != domain.AcquaintanceStranger {
				res.acquaintedAbsentIDs[abs.ID] = true
				statusLabel := "alive"
				if !abs.IsAliveAt(asOfStarTs) {
					statusLabel = "publicly deceased prior to this time"
				}
				usualHaunt := fallbackStr(abs.HomeLocation, "unknown")
				roleDesc := fallbackStr(abs.RPGClass, "traveler")
				evalNote := strings.TrimSpace(rel.EvaluationSummary)
				if evalNote == "" {
					evalNote = fmt.Sprintf("acquaintance status: %s", rel.AcquaintanceStatus)
				}
				res.perSpeakerGuidance[spID] = append(res.perSpeakerGuidance[spID], fmt.Sprintf(
					"Known Absent Acquaintance %q (%s): relationship=%s (%s); public profile: race=%s, role=%s, appearance=%q, usual haunt=%q, status=%s. ISOLATION RULE: You know ONLY your bond and their public profile — NEVER claim to know their exact real-time whereabouts right now or any private conversations they had elsewhere unless told here; they are NOT standing in this scene.",
					absDisplay, abs.DisplayCanonicalName(), rel.AcquaintanceStatus, evalNote,
					fallbackStr(abs.Race, "human"), roleDesc, abs.AppearanceSummary, usualHaunt, statusLabel,
				))
			} else {
				res.perSpeakerGuidance[spID] = append(res.perSpeakerGuidance[spID], fmt.Sprintf(
					"STRICT STRANGER ISOLATION (%q): You have NEVER met and do NOT know %q. Do NOT pretend to know them, do NOT call the traveler %q, and do NOT assume they were here earlier.",
					absDisplay, absDisplay, absDisplay,
				))
			}
		}
	}
	return res
}

func detectRepetitiveSceneBeats(beats []SceneBeatOutput, history []domain.Message, npcs []domain.NPC) (string, bool) {
	if len(beats) == 0 || len(history) == 0 {
		return "", false
	}
	npcNames := make(map[string]string, len(npcs))
	for _, n := range npcs {
		npcNames[n.ID] = n.Name
	}

	recentByNPC := make(map[string][]string)
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		if m.SenderType != domain.SenderNPC || m.SenderID == "" {
			continue
		}
		if len(recentByNPC[m.SenderID]) >= 3 {
			continue
		}
		if txt := strings.TrimSpace(m.EffectiveText()); txt != "" {
			recentByNPC[m.SenderID] = append(recentByNPC[m.SenderID], txt)
		}
	}

	for _, b := range beats {
		if b.BeatType == BeatTypeNarrator || b.SpeakerID == "" {
			continue
		}
		priors := recentByNPC[b.SpeakerID]
		if len(priors) == 0 {
			continue
		}
		curDialogue := ""
		if b.Dialogue != nil {
			curDialogue = strings.TrimSpace(*b.Dialogue)
		}
		curFull := strings.TrimSpace(b.Action + " " + curDialogue)
		for _, prev := range priors {
			if curDialogue != "" && runeLen(curDialogue) >= 8 && strings.Contains(normalizeRepeatText(prev), normalizeRepeatText(curDialogue)) {
				return fallbackStr(npcNames[b.SpeakerID], b.SpeakerID), true
			}
			if bigramJaccard(curFull, prev) >= 0.72 {
				return fallbackStr(npcNames[b.SpeakerID], b.SpeakerID), true
			}
		}
	}
	return "", false
}

func normalizeRepeatText(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if r == '*' || r == ' ' || r == '\t' || r == '\n' || r == '。' || r == '！' || r == '？' || r == '，' || r == '.' || r == '!' || r == '?' || r == ',' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func runeLen(s string) int {
	return len([]rune(normalizeRepeatText(s)))
}

func bigramJaccard(a, b string) float64 {
	ra := []rune(normalizeRepeatText(a))
	rb := []rune(normalizeRepeatText(b))
	if len(ra) < 6 || len(rb) < 6 {
		return 0
	}
	setA := make(map[string]bool, len(ra))
	for i := 0; i+1 < len(ra); i++ {
		setA[string(ra[i:i+2])] = true
	}
	setB := make(map[string]bool, len(rb))
	for i := 0; i+1 < len(rb); i++ {
		setB[string(rb[i:i+2])] = true
	}
	inter := 0
	for k := range setA {
		if setB[k] {
			inter++
		}
	}
	union := len(setA) + len(setB) - inter
	if union <= 0 {
		return 0
	}
	return float64(inter) / float64(union)
}
