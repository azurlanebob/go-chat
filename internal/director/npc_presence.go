package director

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"

	"github.com/azurlanebob/go-chat/internal/domain"
)

var engagedOrderSeq atomic.Int64

func nextNPCEngagedOrder() int64 {
	return engagedOrderSeq.Add(1)
}

var (
	companionRecruitmentCues = []string{
		"帶著", "帶上", "帶走", "一起走", "一起離開", "一起上路", "同行", "結伴",
		"跟著我", "跟我們", "跟我走", "一起去", "一起前往",
		"travel with", "come with", "bring along", "accompany", "join us", "walk with",
	}
	explicitDepartureCues = []string{
		"道別", "告別", "分道揚鑣", "不必跟", "不用跟", "別跟", "不要跟",
		"你走吧", "你快去", "各自離開", "留在此處", "留在這裡", "回去吧",
		"farewell", "goodbye", "part ways", "stop following", "go your own way",
	}
	companionExclusiveMarkers = []string{
		"只帶著", "只帶", "只要帶", "唯獨帶", "only bring", "just bring", "only take",
	}
	npcDescriptorTokens = []string{
		"小女孩", "小男孩", "女孩", "男孩", "少女", "少年", "女子", "女人", "男子", "男人",
		"老者", "老人", "老婆婆", "老奶奶", "老爺爺", "箭匠學徒", "學徒", "箭匠", "工匠", "匠人",
		"little girl", "young girl", "girl", "boy", "woman", "man", "elder", "apprentice", "fletcher", "artisan", "craftsman",
	}
)

// HasDeepNPCEngagement reports whether an NPC has an established bond with the character
// (companion, acquainted/familiar/trusted, or positive affinity >= 15) and should not be
// treated as an unacquainted stranger for auto-neglect or routine rotation.
func HasDeepNPCEngagement(npc domain.NPC, rel *domain.NPCPlayerRelationship) bool {
	if npc.EffectiveMobility() == domain.NPCMobilityCompanion {
		return true
	}
	if rel == nil {
		return false
	}
	if rel.Affinity >= 15 {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(rel.AcquaintanceStatus)) {
	case domain.AcquaintanceAcquainted, domain.AcquaintanceFamiliar, domain.AcquaintanceTrusted:
		return true
	default:
		return false
	}
}

func matchesNPCMentionOrDescriptor(npc domain.NPC, text string, wp *domain.WorldPack) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return false
	}
	if isNPCAddressedInMessageWithWorld(npc, trimmed, wp) {
		return true
	}
	lower := strings.ToLower(trimmed)
	for _, alias := range npc.AllNames() {
		a := strings.TrimSpace(alias)
		if a == "" {
			continue
		}
		if containsTermSafe(lower, strings.ToLower(a)) {
			return true
		}
		if short := shortNPCAlias(a); short != "" && containsTermSafe(lower, strings.ToLower(short)) {
			return true
		}
	}
	npcText := strings.ToLower(npc.Name + " " + npc.AppearanceSummary + " " + npc.PersonaPrompt)
	for _, tok := range npcDescriptorTokens {
		if strings.Contains(lower, tok) && strings.Contains(npcText, tok) {
			return true
		}
	}
	return false
}

func containsAnyCue(lowerText string, cues []string) bool {
	for _, cue := range cues {
		if strings.Contains(lowerText, cue) {
			return true
		}
	}
	return false
}

func detectCompanionAndDepartureHeuristics(content string, current domain.RoomContext, delta *SceneTransitionDelta, wp *domain.WorldPack) {
	if delta == nil || strings.TrimSpace(content) == "" {
		return
	}
	lower := strings.ToLower(content)
	hasCompCue := containsAnyCue(lower, companionRecruitmentCues)
	hasDepCue := containsAnyCue(lower, explicitDepartureCues)
	if !hasCompCue && !hasDepCue {
		return
	}

	isExclusiveComp := hasCompCue && containsAnyCue(lower, companionExclusiveMarkers)
	existingComp := make(map[string]bool, len(delta.CompanionNPCIDs))
	for _, id := range delta.CompanionNPCIDs {
		existingComp[strings.TrimSpace(id)] = true
	}
	existingDep := make(map[string]bool, len(delta.DepartedNPCIDs))
	for _, id := range delta.DepartedNPCIDs {
		existingDep[strings.TrimSpace(id)] = true
	}

	for _, npc := range current.NPCs {
		if !npc.IsPresentInScene() {
			continue
		}
		matched := matchesNPCMentionOrDescriptor(npc, content, wp)
		if hasDepCue && matched && !hasCompCue {
			if !existingDep[npc.ID] {
				delta.DepartedNPCIDs = append(delta.DepartedNPCIDs, npc.ID)
				existingDep[npc.ID] = true
			}
			continue
		}
		if hasCompCue {
			if matched {
				if !existingComp[npc.ID] {
					delta.CompanionNPCIDs = append(delta.CompanionNPCIDs, npc.ID)
					existingComp[npc.ID] = true
				}
			} else if isExclusiveComp && npc.EffectiveMobility() == domain.NPCMobilityCompanion && !existingDep[npc.ID] {
				delta.DepartedNPCIDs = append(delta.DepartedNPCIDs, npc.ID)
				existingDep[npc.ID] = true
			}
		}
	}
}

// PromoteAddressedNearbyNPCs promotes any present in-scene NPC directly addressed or @-mentioned
// in the player's message into engaged Focus state before Layer 2 classification.
func PromoteAddressedNearbyNPCs(rc *domain.RoomContext, content, canonicalContent string, wp *domain.WorldPack) bool {
	if rc == nil || len(rc.NPCs) == 0 {
		return false
	}
	changed := false
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if !npc.IsPresentInScene() {
			continue
		}
		addressed := matchesNPCMentionOrDescriptor(*npc, content, wp) ||
			(canonicalContent != "" && canonicalContent != content && matchesNPCMentionOrDescriptor(*npc, canonicalContent, wp))
		if !addressed {
			continue
		}
		if isMereObservationOnly(content) && !strings.Contains(content, "@") {
			continue
		}
		npc.NeglectRounds = 0
		if !npc.IsEngaged {
			npc.IsEngaged = true
			changed = true
		}
		npc.EngagedOrder = nextNPCEngagedOrder()
	}
	return changed
}

func computeRecentMentionSets(npcs []domain.NPC, history []domain.Message) (recent3, recent5 map[string]bool) {
	recent3 = make(map[string]bool)
	recent5 = make(map[string]bool)
	if len(history) == 0 {
		return recent3, recent5
	}
	userRounds := 0
	for i := len(history) - 1; i >= 0; i-- {
		m := history[i]
		in3 := userRounds < 3
		in5 := userRounds < 5
		if !in5 {
			break
		}
		if m.SenderType == domain.SenderNPC && m.SenderID != "" {
			recent5[m.SenderID] = true
			if in3 {
				recent3[m.SenderID] = true
			}
		}
		if txt := m.EffectiveText(); txt != "" {
			for _, npc := range npcs {
				if isNPCMentionedInText(npc, txt) {
					recent5[npc.ID] = true
					if in3 {
						recent3[npc.ID] = true
					}
				}
			}
		}
		if m.SenderType == domain.SenderUser {
			userRounds++
		}
	}
	return recent3, recent5
}

func isNPCMentionedInText(npc domain.NPC, text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	for _, alias := range npc.AllNames() {
		a := strings.TrimSpace(alias)
		if len([]rune(a)) >= 2 && containsTermSafe(lower, strings.ToLower(a)) {
			return true
		}
		if short := shortNPCAlias(a); len([]rune(short)) >= 2 && containsTermSafe(lower, strings.ToLower(short)) {
			return true
		}
	}
	return false
}

// partitionFocusAndNearby splits currently present NPCs into Focus (max focusCap with elastic
// protection for companions + last 1-3 rounds active/mentioned) and Nearby (collapsed in sidebar).
func partitionFocusAndNearby(
	rc domain.RoomContext,
	history []domain.Message,
	priorityIDs map[string]bool,
	focusCap int,
) (focus []domain.NPC, nearby []domain.NPC) {
	if focusCap <= 0 {
		focusCap = domain.DefaultFocusNPCsCap
	}
	present := rc.ActiveNPCs()
	if len(present) == 0 {
		return nil, nil
	}
	recent3, recent5 := computeRecentMentionSets(present, history)

	var protected []domain.NPC
	var rest []domain.NPC
	for _, npc := range present {
		if npc.EffectiveMobility() == domain.NPCMobilityCompanion || priorityIDs[npc.ID] || recent3[npc.ID] {
			npc.SceneTier = domain.NPCSceneTierFocus
			protected = append(protected, npc)
		} else {
			rest = append(rest, npc)
		}
	}

	sort.SliceStable(rest, func(i, j int) bool {
		a, b := rest[i], rest[j]
		if a.IsEngaged != b.IsEngaged {
			return a.IsEngaged
		}
		if a.IsEngaged && b.IsEngaged && a.EngagedOrder != b.EngagedOrder {
			return a.EngagedOrder > b.EngagedOrder
		}
		a5, b5 := recent5[a.ID], recent5[b.ID]
		if a5 != b5 {
			return a5
		}
		aAnchor := a.EffectiveMobility() == domain.NPCMobilityAnchored
		bAnchor := b.EffectiveMobility() == domain.NPCMobilityAnchored
		if aAnchor != bAnchor {
			return aAnchor
		}
		return false
	})

	focus = append(focus, protected...)
	for _, npc := range rest {
		if len(focus) < focusCap {
			npc.SceneTier = domain.NPCSceneTierFocus
			focus = append(focus, npc)
		} else {
			npc.SceneTier = domain.NPCSceneTierNearby
			nearby = append(nearby, npc)
		}
	}
	return focus, nearby
}

// FocusNPCsFromRoster returns only the Focus-tier present NPCs sent to Layer 2 choreography.
func FocusNPCsFromRoster(rc domain.RoomContext, history []domain.Message, priorityIDs map[string]bool, focusCap int) []domain.NPC {
	focus, _ := partitionFocusAndNearby(rc, history, priorityIDs, focusCap)
	return focus
}

// ProjectSidebarNPCList builds the sidebar projection for a viewer:
// Focus (active interactive) -> Nearby (active collapsed) -> Recently Departed (max 5) -> Errand Companions (Option B).
func ProjectSidebarNPCList(rc domain.RoomContext, history []domain.Message, focusCap int) []domain.NPC {
	focus, nearby := partitionFocusAndNearby(rc, history, nil, focusCap)

	curLoc := strings.TrimSpace(rc.Scene.Location)
	asOfTs := rc.Scene.StarTimestamp
	var departed []domain.NPC
	var errand []domain.NPC
	for _, npc := range rc.NPCs {
		if npc.Errand != nil || npc.SceneTier == domain.NPCSceneTierErrand {
			if asOfTs > 0 && !npc.IsAliveAt(asOfTs) {
				continue
			}
			npc.SceneTier = domain.NPCSceneTierErrand
			npc.IsActive = false
			npc.IsEngaged = false
			errand = append(errand, npc)
			continue
		}
		if npc.IsPresentInScene() {
			continue
		}
		if npc.DepartedStarTimestamp <= 0 {
			continue
		}
		// Rule: if NPC explicitly moved to another scene, they MUST NOT appear anywhere in this scene's sidebar.
		if strings.TrimSpace(npc.DepartedToLocation) != "" {
			continue
		}
		if curLoc != "" && strings.TrimSpace(npc.DepartedFromLocation) != "" && !LocationsMatch(npc.DepartedFromLocation, curLoc) {
			continue
		}
		if asOfTs > 0 && !npc.IsAliveAt(asOfTs) {
			continue
		}
		npc.SceneTier = domain.NPCSceneTierDeparted
		npc.IsActive = false
		npc.IsEngaged = false
		departed = append(departed, npc)
	}
	sort.SliceStable(departed, func(i, j int) bool {
		if departed[i].DepartedStarTimestamp != departed[j].DepartedStarTimestamp {
			return departed[i].DepartedStarTimestamp > departed[j].DepartedStarTimestamp
		}
		return departed[i].ID < departed[j].ID
	})
	if len(departed) > domain.MaxRecentlyDeparted {
		departed = departed[:domain.MaxRecentlyDeparted]
	}

	out := make([]domain.NPC, 0, len(focus)+len(nearby)+len(departed)+len(errand))
	out = append(out, focus...)
	out = append(out, nearby...)
	out = append(out, departed...)
	out = append(out, errand...)
	return out
}

// CollectNotPresentMentionedNPCs gathers non-present NPCs who recently departed this scene
// or still appear in recent conversation history / NPC memory summaries so Layer 2/3 can
// enforce anti-ghost constraints.
func CollectNotPresentMentionedNPCs(
	rc domain.RoomContext,
	history []domain.Message,
	npcMems map[string]*domain.NPCMemorySummary,
) []domain.NPC {
	if len(rc.NPCs) == 0 {
		return nil
	}
	var textPool []string
	start := 0
	if len(history) > 10 {
		start = len(history) - 10
	}
	for _, m := range history[start:] {
		if txt := strings.TrimSpace(m.EffectiveText()); txt != "" {
			textPool = append(textPool, txt)
		}
	}
	for _, mem := range npcMems {
		if mem == nil {
			continue
		}
		if strings.TrimSpace(mem.Summary) != "" {
			textPool = append(textPool, mem.Summary)
		}
		for _, ev := range mem.RecentEvents {
			if strings.TrimSpace(ev.Content) != "" {
				textPool = append(textPool, ev.Content)
			}
		}
	}
	joined := strings.ToLower(strings.Join(textPool, "\n"))

	curLoc := strings.TrimSpace(rc.Scene.Location)
	var out []domain.NPC
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() {
			continue
		}
		recentlyDepartedHere := npc.DepartedStarTimestamp > 0 &&
			(curLoc == "" || npc.DepartedFromLocation == "" || LocationsMatch(npc.DepartedFromLocation, curLoc))
		mentionedInMemoryOrHistory := joined != "" && isNPCMentionedInText(npc, joined)
		if !recentlyDepartedHere && !mentionedInMemoryOrHistory {
			continue
		}
		out = append(out, npc)
	}
	return out
}

// CollectNotPresentMentionedNPCsScoped gathers non-present NPCs for Layer 3 anti-ghosting
// while avoiding leaking real-time elsewhere locations or misleading unfamiliar local NPCs
// into thinking a distant stranger just stepped out of this scene.
func CollectNotPresentMentionedNPCsScoped(
	rc domain.RoomContext,
	history []domain.Message,
	npcMems map[string]*domain.NPCMemorySummary,
	acquaintedAbsentIDs map[string]bool,
) []domain.NPC {
	raw := CollectNotPresentMentionedNPCs(rc, history, npcMems)
	if len(raw) == 0 {
		return nil
	}
	curLoc := strings.TrimSpace(rc.Scene.Location)
	var out []domain.NPC
	for _, npc := range raw {
		recentlyDepartedHere := npc.DepartedStarTimestamp > 0 &&
			(curLoc == "" || npc.DepartedFromLocation == "" || LocationsMatch(npc.DepartedFromLocation, curLoc))
		if recentlyDepartedHere || acquaintedAbsentIDs[npc.ID] {
			out = append(out, npc)
		}
	}
	return out
}

// FormatNotPresentConstraintBlock builds the explicit anti-ghost prompt constraint block for Layer 2/3.
func FormatNotPresentConstraintBlock(location string, notPresent []domain.NPC) string {
	if len(notPresent) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("\n[Not Present / Departed Characters — STRICT ANTI-GHOST CONSTRAINT]\nThe following characters are NOT present at %s right now (they have left, moved elsewhere, are traveling with someone else, or are deceased):\n",
		fallbackStr(location, "this scene")))
	for _, npc := range notPresent {
		reason := "departed / no longer at this location"
		if npc.DeathStarTimestamp > 0 {
			reason = "deceased"
		} else if strings.TrimSpace(npc.DepartedToLocation) != "" {
			reason = fmt.Sprintf("moved elsewhere to %s", npc.DepartedToLocation)
		} else if npc.Location != "" && location != "" && !LocationsMatch(npc.Location, location) {
			reason = fmt.Sprintf("currently elsewhere (%s)", npc.Location)
		}
		sb.WriteString(fmt.Sprintf("- %s (%s)\n", npc.DisplayCanonicalName(), reason))
	}
	sb.WriteString("CRITICAL RULE: Do NOT describe any of these absent characters as standing here, shielding anyone, speaking, or acting beside you! Never interact with them as if they are physically present.\n")
	return sb.String()
}

// ApplyContextualRoutineDepartures triggers contextual in-scene departure when time_of_day shifts
// outside an unacquainted transient NPC's active_time_slots, returning the newly departed NPCs
// so the caller MUST narrate their departure (never silent evaporation).
func ApplyContextualRoutineDepartures(
	rc *domain.RoomContext,
	starTs int64,
	rels map[string]*domain.NPCPlayerRelationship,
	protectedIDs map[string]bool,
) []domain.NPC {
	if rc == nil || len(rc.NPCs) == 0 {
		return nil
	}
	slot := normalizeTransitionTimeOfDay(rc.Scene.TimeOfDay)
	if slot == "" && rc.Scene.StarTime != nil {
		slot = normalizeTransitionTimeOfDay(rc.Scene.StarTime.TimeOfDay())
	}
	if slot == "" {
		return nil
	}
	var departed []domain.NPC
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if !npc.IsPresentInScene() || protectedIDs[npc.ID] {
			continue
		}
		if HasDeepNPCEngagement(*npc, rels[npc.ID]) {
			continue
		}
		if npc.HasRoutineSlotExpired(slot) {
			npc.MarkDepartedInScene(rc.Scene.Location, "", starTs)
			departed = append(departed, *npc)
		}
	}
	return departed
}

// EvaluateTransientNeglectDepartures updates neglect counters for unacquainted transient NPCs on
// non-narrator rounds and triggers contextual departure when neglected for 5 consecutive rounds.
func EvaluateTransientNeglectDepartures(
	rc *domain.RoomContext,
	isPureNarrator bool,
	interactedIDs map[string]bool,
	rels map[string]*domain.NPCPlayerRelationship,
	starTs int64,
) []domain.NPC {
	if rc == nil || len(rc.NPCs) == 0 || isPureNarrator {
		return nil
	}
	var departed []domain.NPC
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if !npc.IsPresentInScene() {
			continue
		}
		if interactedIDs[npc.ID] {
			npc.NeglectRounds = 0
			continue
		}
		if npc.EffectiveMobility() != domain.NPCMobilityTransient || HasDeepNPCEngagement(*npc, rels[npc.ID]) {
			continue
		}
		npc.NeglectRounds++
		if npc.NeglectRounds >= domain.TransientNeglectLimit {
			npc.MarkDepartedInScene(rc.Scene.Location, "", starTs)
			departed = append(departed, *npc)
		}
	}
	return departed
}

func (d *SceneDirector) loadNPCRelationshipsMap(
	ctx context.Context,
	worldID string,
	npcs []domain.NPC,
	speaker *domain.PlayerCharacterContext,
) map[string]*domain.NPCPlayerRelationship {
	if d.relRepo == nil || speaker == nil || strings.TrimSpace(speaker.ID) == "" || len(npcs) == 0 {
		return nil
	}
	out := make(map[string]*domain.NPCPlayerRelationship, len(npcs))
	for _, npc := range npcs {
		if rel, err := d.relRepo.GetRelationship(ctx, worldID, npc.ID, speaker.ID); err == nil && rel != nil {
			out[npc.ID] = rel
		}
	}
	return out
}

func hasSpatialMoveIntentHint(content, canonicalContent string, wp *domain.WorldPack) bool {
	for _, txt := range []string{content, canonicalContent} {
		if strings.TrimSpace(txt) == "" {
			continue
		}
		ti := ParseTravelDistanceIntent(txt, wp)
		if ti.HasDistanceIntent || ti.FuzzyMacroRegion != "" {
			return true
		}
		timeInt := ParseTimeIntent(txt)
		if timeInt.Kind == TimeIntentExplicit {
			lower := strings.ToLower(txt)
			for _, kw := range []string{"走", "趕路", "騎", "飛", "walk", "rode", "travel"} {
				if strings.Contains(lower, kw) {
					return true
				}
			}
		}
	}
	return false
}

func (d *SceneDirector) applyCompanionAndDepartureCuesBeforeMove(
	rc *domain.RoomContext,
	content, canonicalContent string,
	wp *domain.WorldPack,
) (changed bool, notes []string) {
	if rc == nil {
		return false, nil
	}
	compSet := make(map[string]bool)
	depSet := make(map[string]bool)
	depDest := make(map[string]string)

	for _, txt := range []string{content, canonicalContent} {
		if strings.TrimSpace(txt) == "" {
			continue
		}
		h := DetectSceneTransitionHeuristicWithWorld(txt, *rc, wp)
		for _, id := range h.CompanionNPCIDs {
			if s := strings.TrimSpace(id); s != "" {
				compSet[s] = true
			}
		}
		for _, id := range h.DepartedNPCIDs {
			if s := strings.TrimSpace(id); s != "" {
				depSet[s] = true
			}
		}
		for k, v := range h.DepartedDestinations {
			if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
				depDest[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
	}
	if len(compSet) == 0 && len(depSet) == 0 {
		return false, nil
	}
	starTs := rc.Scene.StarTimestamp
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if !npc.IsPresentInScene() || !npc.IsAliveAt(starTs) {
			continue
		}
		if compSet[npc.ID] {
			npc.ClearDepartureState()
			npc.Mobility = domain.NPCMobilityCompanion
			npc.IsActive = true
			npc.IsEngaged = true
			npc.EngagedOrder = nextNPCEngagedOrder()
			changed = true
		} else if depSet[npc.ID] {
			if npc.EffectiveMobility() == domain.NPCMobilityCompanion {
				npc.Mobility = domain.NPCMobilityAnchored
				if npc.HomeLocation == "" {
					npc.HomeLocation = rc.Scene.Location
				}
			}
			dest := depDest[npc.ID]
			npc.MarkDepartedInScene(rc.Scene.Location, dest, starTs)
			changed = true
			if dest != "" {
				notes = append(notes, fmt.Sprintf(
					"Contextual Departure (MUST narrate naturally in 1 brief sentence, zero system jargon): %s parts ways and heads toward %s.",
					npc.DisplayCanonicalName(), dest,
				))
			} else {
				notes = append(notes, fmt.Sprintf(
					"Contextual Departure (MUST narrate naturally in 1 brief sentence, zero system jargon): %s parts ways and leaves %s.",
					npc.DisplayCanonicalName(), fallbackStr(rc.Scene.Location, "this place"),
				))
			}
		}
	}
	return changed, notes
}

func collectTurnInteractedNPCIDs(
	rc domain.RoomContext,
	newlyEngaged map[string]bool,
	newlySpawned []domain.NPC,
	respondingNames []string,
	storySegs []domain.ComposerSegment,
	content, canonicalContent string,
	wp *domain.WorldPack,
) map[string]bool {
	out := make(map[string]bool, len(rc.NPCs))
	for id, ok := range newlyEngaged {
		if ok {
			out[id] = true
		}
	}
	for _, sp := range newlySpawned {
		out[sp.ID] = true
	}
	for _, seg := range storySegs {
		if seg.Kind == SegmentKindNPC && strings.TrimSpace(seg.SpeakerID) != "" {
			out[strings.TrimSpace(seg.SpeakerID)] = true
		}
	}
	for _, npc := range rc.NPCs {
		if !npc.IsPresentInScene() {
			continue
		}
		if len(respondingNames) > 0 && isNPCAliasInList(npc, respondingNames) {
			out[npc.ID] = true
			continue
		}
		if matchesNPCMentionOrDescriptor(npc, content, wp) ||
			(canonicalContent != "" && canonicalContent != content && matchesNPCMentionOrDescriptor(npc, canonicalContent, wp)) {
			out[npc.ID] = true
		}
	}
	return out
}

func isPureNarratorCompositeTurn(parsed CompositeTurnInput, fastPlan *ChoreographyPlan, decision *DecisionResult) bool {
	if parsed.ForceSilent {
		return true
	}
	if fastPlan != nil && (fastPlan.RoundMode == RoundModeNarratorOnly || fastPlan.RoundMode == RoundModeNoReply) {
		return true
	}
	if decision != nil && (decision.RoundMode == RoundModeNarratorOnly || decision.RoundMode == RoundModeNoReply) {
		return true
	}
	if len(parsed.StorySegments) > 0 {
		allNarrator := true
		for _, seg := range parsed.StorySegments {
			if seg.Kind != SegmentKindNarrator {
				allNarrator = false
				break
			}
		}
		if allNarrator {
			return true
		}
	}
	return false
}

func collectExplicitDepartureFactNotes(prevNPCs []domain.NPC, rc domain.RoomContext) []string {
	prevPresent := make(map[string]bool, len(prevNPCs))
	for _, p := range prevNPCs {
		if p.IsPresentInScene() {
			prevPresent[p.ID] = true
		}
	}
	var notes []string
	for _, cur := range rc.NPCs {
		if !prevPresent[cur.ID] || cur.IsPresentInScene() || cur.DepartedStarTimestamp <= 0 {
			continue
		}
		if strings.TrimSpace(cur.DepartedToLocation) != "" {
			notes = append(notes, fmt.Sprintf(
				"Contextual Departure (MUST narrate naturally in 1 brief sentence, zero system jargon): %s departs from %s and heads to %s.",
				cur.DisplayCanonicalName(), fallbackStr(rc.Scene.Location, "this place"), cur.DepartedToLocation,
			))
		} else {
			notes = append(notes, fmt.Sprintf(
				"Contextual Departure (MUST narrate naturally in 1 brief sentence, zero system jargon): %s leaves %s during this exchange.",
				cur.DisplayCanonicalName(), fallbackStr(rc.Scene.Location, "this place"),
			))
		}
	}
	return notes
}
