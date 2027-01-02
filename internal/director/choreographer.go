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

// BeatPlan represents a single planned choreography beat within a round.
type BeatPlan struct {
	BeatType    BeatType    `json:"beat_type"`
	SpeakerID   string      `json:"speaker_id"`
	SpeakerName string      `json:"speaker_name"`
	Cue         string      `json:"cue,omitempty"`
	NPC         *domain.NPC `json:"-"`
}

// ChoreographyPlan is the validated Layer 2 output governing who acts, speaks, interrupts, or stays silent.
type ChoreographyPlan struct {
	IntentType       IntentType    `json:"intent_type"`
	RoundMode        RoundMode     `json:"round_mode"`
	ElapsedBucket    ElapsedBucket `json:"estimated_elapsed_bucket"`
	AssetOp          AssetOpType   `json:"asset_op,omitempty"`
	WorldOp          WorldOpType   `json:"world_op,omitempty"`
	NarratorOnly     bool          `json:"narrator_only"`
	SpeakersDecided  bool          `json:"speakers_decided"`
	Beats            []BeatPlan    `json:"beats"`
	SilentObserveIDs []string      `json:"silent_observe_ids,omitempty"`
	DecisionSource   string        `json:"-"`
}

// ValidateChoreographyPlan strictly verifies every enum field and speaker reference in a ChoreographyPlan.
func ValidateChoreographyPlan(plan *ChoreographyPlan, presentNPCs []domain.NPC) error {
	if plan == nil {
		return fmt.Errorf("choreography plan is nil")
	}
	if !plan.IntentType.IsValid() {
		return fmt.Errorf("invalid intent_type %q (allowed: chat, asset_action, world_action)", plan.IntentType)
	}
	if !plan.RoundMode.IsValid() {
		return fmt.Errorf("invalid round_mode %q (allowed: npc_beats, narrator_only, no_reply)", plan.RoundMode)
	}
	if plan.ElapsedBucket == "" {
		plan.ElapsedBucket = ElapsedInstant
	}
	if !plan.ElapsedBucket.IsValid() {
		return fmt.Errorf("invalid estimated_elapsed_bucket %q", plan.ElapsedBucket)
	}
	if plan.AssetOp == "" {
		plan.AssetOp = AssetOpNone
	}
	if !plan.AssetOp.IsValid() {
		return fmt.Errorf("invalid asset_op %q", plan.AssetOp)
	}
	if plan.WorldOp == "" {
		plan.WorldOp = WorldOpNone
	}
	if !plan.WorldOp.IsValid() {
		return fmt.Errorf("invalid world_op %q", plan.WorldOp)
	}

	byID := make(map[string]domain.NPC, len(presentNPCs))
	for _, npc := range presentNPCs {
		if npc.IsPresentInScene() {
			byID[npc.ID] = npc
		}
	}

	npcSpeakingBeats := 0
	for i := range plan.Beats {
		b := &plan.Beats[i]
		if !b.BeatType.IsValid() {
			return fmt.Errorf("beat[%d]: invalid beat_type %q (allowed: narrator, dialogue, action_only, interrupt)", i, b.BeatType)
		}
		if b.BeatType == BeatTypeNarrator {
			b.SpeakerID = "narrator"
			if strings.TrimSpace(b.SpeakerName) == "" {
				b.SpeakerName = "場景旁白"
			}
			continue
		}

		// Resolve NPC strictly among present in-scene NPCs
		var matched *domain.NPC
		if npc, ok := byID[strings.TrimSpace(b.SpeakerID)]; ok {
			cp := npc
			matched = &cp
		} else {
			for _, npc := range presentNPCs {
				if !npc.IsPresentInScene() {
					continue
				}
				if strings.EqualFold(npc.ID, strings.TrimSpace(b.SpeakerID)) ||
					isNPCAliasInList(npc, []string{b.SpeakerName}) {
					cp := npc
					matched = &cp
					break
				}
			}
		}
		if matched == nil {
			return fmt.Errorf("beat[%d]: speaker %q/%q is not present in scene", i, b.SpeakerID, b.SpeakerName)
		}
		b.SpeakerID = matched.ID
		b.SpeakerName = matched.Name
		b.NPC = matched
		if !matched.CanSpeakDialogue() && (b.BeatType == BeatTypeDialogue || b.BeatType == BeatTypeInterrupt) {
			return fmt.Errorf("beat[%d]: speaker %q is a non-speaking creature and only supports action_only", i, matched.Name)
		}
		if b.BeatType == BeatTypeDialogue || b.BeatType == BeatTypeInterrupt || b.BeatType == BeatTypeActionOnly {
			npcSpeakingBeats++
		}
	}

	switch plan.RoundMode {
	case RoundModeNoReply:
		if len(plan.Beats) > 0 {
			return fmt.Errorf("round_mode no_reply must have 0 beats, got %d", len(plan.Beats))
		}
	case RoundModeNarratorOnly:
		for i, b := range plan.Beats {
			if b.BeatType == BeatTypeDialogue || b.BeatType == BeatTypeInterrupt {
				return fmt.Errorf("round_mode narrator_only cannot include speaking beat[%d] (%s)", i, b.BeatType)
			}
		}
	case RoundModeNPCBeats:
		if npcSpeakingBeats == 0 {
			return fmt.Errorf("round_mode npc_beats requires at least 1 npc beat")
		}
	}

	return nil
}

// tryRuleFastPath handles deterministic zero-cost cases before calling Decision 2 or LLM choreography:
// 1. Pure inner monologue / self-talk -> no_reply (0 NPC, 0 narrator)
// 2. Solitary (0 present NPCs, no transition/new NPC) -> narrator_only (0 NPC, 1 narrator)
// 3. Quiet static observation / solo action (e.g. sipping tea, reading a notice) -> narrator_only (0 NPC, 1 narrator)
// 4. Unambiguous 1-on-1 direct address -> 1 targeted NPC dialogue beat
func tryRuleFastPath(
	rc domain.RoomContext,
	userContent, canonicalContent string,
	includeNarratorHint bool,
	priorityNPCIDs map[string]bool,
	hasTransitionOrSpawn bool,
	wp *domain.WorldPack,
) (*ChoreographyPlan, bool) {
	if includeNarratorHint || hasTransitionOrSpawn || len(priorityNPCIDs) > 0 {
		return nil, false
	}
	if looksLikeAssetOrWorldAction(userContent) || (canonicalContent != "" && looksLikeAssetOrWorldAction(canonicalContent)) {
		return nil, false
	}

	present := rc.ActiveNPCs()
	engaged := make([]domain.NPC, 0, len(present))
	passiveIDs := make([]string, 0, len(present))
	for _, npc := range present {
		if npc.CanRespondInRound() {
			engaged = append(engaged, npc)
		} else {
			passiveIDs = append(passiveIDs, npc.ID)
		}
	}

	// Check if any present NPC is addressed directly
	isGroup := hasGroupAddressCue(userContent) || hasGroupAddressCue(canonicalContent)
	pack := resolveWorldPackPtr(wp)
	var targeted []domain.NPC
	for _, npc := range engaged {
		if isNPCAddressedInMessageWithWorld(npc, userContent, &pack) ||
			(canonicalContent != "" && canonicalContent != userContent && isNPCAddressedInMessageWithWorld(npc, canonicalContent, &pack)) {
			targeted = append(targeted, npc)
		}
	}
	if len(targeted) > 1 && !isGroup {
		filtered := filterOutNegatedNPCsWithWorld(targeted, userContent, canonicalContent, &pack)
		if len(filtered) > 0 {
			targeted = filtered
		}
	}

	// 1. Pure inner monologue / self-talk (no NPC addressed, no group cue)
	if len(targeted) == 0 && !isGroup && (isPureSelfTalk(userContent) || (canonicalContent != "" && isPureSelfTalk(canonicalContent))) {
		silent := make([]string, 0, len(present))
		for _, npc := range present {
			silent = append(silent, npc.ID)
		}
		return &ChoreographyPlan{
			IntentType:       IntentChat,
			RoundMode:        RoundModeNoReply,
			ElapsedBucket:    ElapsedInstant,
			AssetOp:          AssetOpNone,
			WorldOp:          WorldOpNone,
			NarratorOnly:     false,
			SpeakersDecided:  true,
			Beats:            nil,
			SilentObserveIDs: silent,
			DecisionSource:   "rule_fast_path",
		}, true
	}

	// 2. Solitary room (0 engaged NPCs)
	if len(engaged) == 0 {
		return &ChoreographyPlan{
			IntentType:       IntentChat,
			RoundMode:        RoundModeNarratorOnly,
			ElapsedBucket:    ElapsedBrief,
			AssetOp:          AssetOpNone,
			WorldOp:          WorldOpNone,
			NarratorOnly:     true,
			SpeakersDecided:  true,
			SilentObserveIDs: passiveIDs,
			Beats: []BeatPlan{
				{
					BeatType:    BeatTypeNarrator,
					SpeakerID:   "narrator",
					SpeakerName: "場景旁白",
					Cue:         "0-NPC 獨處場景描寫與沉默旁觀者反應",
				},
			},
			DecisionSource: "rule_fast_path",
		}, true
	}

	// 3. Quiet static observation / solo physical action (e.g. sipping tea, reading notice, sitting by hearth)
	if len(targeted) == 0 && !isGroup &&
		(isQuietObservationOrSoloAction(userContent) || (canonicalContent != "" && isQuietObservationOrSoloAction(canonicalContent))) {
		silent := make([]string, 0, len(present))
		for _, npc := range present {
			silent = append(silent, npc.ID)
		}
		return &ChoreographyPlan{
			IntentType:       IntentChat,
			RoundMode:        RoundModeNarratorOnly,
			ElapsedBucket:    ElapsedBrief,
			AssetOp:          AssetOpNone,
			WorldOp:          WorldOpNone,
			NarratorOnly:     true,
			SpeakersDecided:  true,
			SilentObserveIDs: silent,
			Beats: []BeatPlan{
				{
					BeatType:    BeatTypeNarrator,
					SpeakerID:   "narrator",
					SpeakerName: "場景旁白",
					Cue:         "純動作／靜態觀察（0-NPC 旁白＋在場人物微表情）",
				},
			},
			DecisionSource: "rule_fast_path",
		}, true
	}

	// 4. Unambiguous 1-on-1 direct address (exact 1 targeted NPC, no commotion/combat cues)
	if len(targeted) == 1 && !isGroup && !hasCommotionOrCombatCue(userContent) && !hasCommotionOrCombatCue(canonicalContent) {
		npcCopy := targeted[0]
		silent := make([]string, 0, len(present))
		for _, npc := range present {
			if npc.ID != npcCopy.ID {
				silent = append(silent, npc.ID)
			}
		}
		bt := BeatTypeDialogue
		if !npcCopy.CanSpeakDialogue() {
			bt = BeatTypeActionOnly
		}
		return &ChoreographyPlan{
			IntentType:       IntentChat,
			RoundMode:        RoundModeNPCBeats,
			ElapsedBucket:    ElapsedInstant,
			AssetOp:          AssetOpNone,
			WorldOp:          WorldOpNone,
			NarratorOnly:     false,
			SpeakersDecided:  true,
			SilentObserveIDs: silent,
			Beats: []BeatPlan{
				{
					BeatType:    bt,
					SpeakerID:   npcCopy.ID,
					SpeakerName: npcCopy.Name,
					NPC:         &npcCopy,
				},
			},
			DecisionSource: "rule_fast_path",
		}, true
	}

	return nil, false
}

func (d *SceneDirector) buildChoreographyFromDecision(
	rc domain.RoomContext,
	dec *DecisionResult,
	includeNarratorHint bool,
	priorityNPCIDs map[string]bool,
	userContent, canonicalContent string,
	history []domain.Message,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) ChoreographyPlan {
	present := rc.ActiveNPCs()
	plan := ChoreographyPlan{
		IntentType:      dec.IntentType,
		RoundMode:       dec.RoundMode,
		ElapsedBucket:   dec.ElapsedBucket,
		AssetOp:         dec.AssetOp,
		WorldOp:         dec.WorldOp,
		SpeakersDecided: true,
		DecisionSource:  dec.Source,
	}

	isProvoked := HasPhysicalProvocationCue(userContent) || HasPhysicalProvocationCue(canonicalContent)
	if isProvoked && (dec.RoundMode == RoundModeNoReply || dec.RoundMode == RoundModeNarratorOnly) {
		for _, npc := range present {
			if npc.CanRespondInRound() && (isNPCAddressedInMessageWithWorld(npc, userContent, wp) || isNPCAddressedInMessageWithWorld(npc, canonicalContent, wp) || len(present) == 1) {
				dec.RoundMode = RoundModeNPCBeats
				break
			}
		}
	}

	if dec.RoundMode == RoundModeNoReply {
		for _, npc := range present {
			plan.SilentObserveIDs = append(plan.SilentObserveIDs, npc.ID)
		}
		return plan
	}

	needNarrator := includeNarratorHint || dec.IncludeNarrator || dec.RoundMode == RoundModeNarratorOnly || (isProvoked && len(present) >= 2)
	if needNarrator {
		plan.Beats = append(plan.Beats, BeatPlan{
			BeatType:    BeatTypeNarrator,
			SpeakerID:   "narrator",
			SpeakerName: "場景旁白",
		})
	}

	if dec.RoundMode == RoundModeNarratorOnly {
		plan.NarratorOnly = true
		for _, npc := range present {
			plan.SilentObserveIDs = append(plan.SilentObserveIDs, npc.ID)
		}
		if len(plan.Beats) == 0 {
			plan.Beats = append(plan.Beats, BeatPlan{
				BeatType:    BeatTypeNarrator,
				SpeakerID:   "narrator",
				SpeakerName: "場景旁白",
			})
		}
		return plan
	}

	focusPresent := FocusNPCsFromRoster(rc, history, priorityNPCIDs, domain.DefaultFocusNPCsCap)
	focusIDSet := make(map[string]bool, len(focusPresent))
	for _, fn := range focusPresent {
		focusIDSet[fn.ID] = true
	}
	for _, npc := range present {
		if !focusIDSet[npc.ID] {
			plan.SilentObserveIDs = append(plan.SilentObserveIDs, npc.ID)
		}
	}

	// Rank Focus NPCs using three-tier interaction weights (companion > engaged > passive),
	// direct priority, and personality/life_goal motivation.
	type scoredNPC struct {
		npc   domain.NPC
		part  NPCParticipation
		score int
	}
	var candidates []scoredNPC
	for _, npc := range focusPresent {
		part := dec.NPCParticipations[npc.ID]
		if !part.IsValid() {
			part = NPCSilentObserve
		}
		addressed := isNPCAddressedInMessageWithWorld(npc, userContent, wp) ||
			(canonicalContent != "" && canonicalContent != userContent && isNPCAddressedInMessageWithWorld(npc, canonicalContent, wp))
		if (priorityNPCIDs[npc.ID] || (isProvoked && (addressed || len(focusPresent) == 1))) && part == NPCSilentObserve {
			if npc.CanSpeakDialogue() {
				if isProvoked {
					part = NPCInterrupt
				} else {
					part = NPCDialogue
				}
			} else {
				part = NPCActionOnly
			}
		} else if isProvoked && part == NPCDialogue && npc.CanSpeakDialogue() && (addressed || len(focusPresent) == 1) {
			part = NPCInterrupt
		}
		if part == NPCSilentObserve {
			plan.SilentObserveIDs = append(plan.SilentObserveIDs, npc.ID)
			continue
		}
		score := npcTierWeight(npc) + npcMotivationScoreWithInfluence(npc, userContent, canonicalContent, speaker, rc.Scene, wp)
		if priorityNPCIDs[npc.ID] {
			score += 100
		}
		if part == NPCInterrupt {
			score += 25
		} else if part == NPCDialogue {
			score += 15
		}
		candidates = append(candidates, scoredNPC{npc: npc, part: part, score: score})
	}

	// If Decision 2 chose npc_beats but marked everyone silent_observe, fall back to top engaged NPC
	if len(candidates) == 0 {
		engaged := make([]domain.NPC, 0, len(present))
		for _, npc := range present {
			if npc.CanRespondInRound() {
				engaged = append(engaged, npc)
			}
		}
		selected := d.selectEngagedNPCsForRoundWithWorld(engaged, needNarrator, priorityNPCIDs, userContent, canonicalContent, nil, history, wp)
		for _, npc := range selected {
			npcCopy := npc
			bt := BeatTypeDialogue
			if !npcCopy.CanSpeakDialogue() {
				bt = BeatTypeActionOnly
			}
			plan.Beats = append(plan.Beats, BeatPlan{
				BeatType:    bt,
				SpeakerID:   npcCopy.ID,
				SpeakerName: npcCopy.Name,
				NPC:         &npcCopy,
			})
		}
		if len(selected) == 0 {
			plan.RoundMode = RoundModeNarratorOnly
			plan.NarratorOnly = true
			if len(plan.Beats) == 0 {
				plan.Beats = append(plan.Beats, BeatPlan{
					BeatType:    BeatTypeNarrator,
					SpeakerID:   "narrator",
					SpeakerName: "場景旁白",
				})
			}
		}
		return plan
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	maxNPCBeats := d.maxTurnsPerRound
	if maxNPCBeats <= 0 {
		maxNPCBeats = 3
	}
	if needNarrator && maxNPCBeats > 1 {
		// Reserve 1 slot for narrator while still allowing up to 2 NPCs
		if len(candidates) > maxNPCBeats-1 && maxNPCBeats >= 3 {
			// Allow up to 2 NPC beats + narrator
		}
	}

	addedDialogue := 0
	for _, c := range candidates {
		npcCopy := c.npc
		bt := BeatType(c.part)
		if !bt.IsValid() || bt == BeatTypeNarrator {
			bt = BeatTypeDialogue
		}
		if !npcCopy.CanSpeakDialogue() && (bt == BeatTypeDialogue || bt == BeatTypeInterrupt) {
			bt = BeatTypeActionOnly
		}
		if len(plan.Beats) >= maxNPCBeats && (bt == BeatTypeDialogue || bt == BeatTypeInterrupt) && addedDialogue >= 1 {
			plan.SilentObserveIDs = append(plan.SilentObserveIDs, npcCopy.ID)
			continue
		}
		if bt == BeatTypeDialogue || bt == BeatTypeInterrupt {
			addedDialogue++
		}
		plan.Beats = append(plan.Beats, BeatPlan{
			BeatType:    bt,
			SpeakerID:   npcCopy.ID,
			SpeakerName: npcCopy.Name,
			NPC:         &npcCopy,
		})
	}
	return plan
}

// choreographWithCompleter runs generative Layer 2 choreography via FallbackStreamer.Complete()
// with strict Enum validation and at most 1 retry on schema/enum failure, degrading safely on failure.
func (d *SceneDirector) choreographWithCompleter(
	ctx context.Context,
	rc domain.RoomContext,
	userContent, canonicalContent string,
	includeNarratorHint bool,
	history []domain.Message,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) (*ChoreographyPlan, bool) {
	if d.completer == nil {
		return nil, false
	}
	present := rc.ActiveNPCs()
	focusPresent := FocusNPCsFromRoster(rc, history, nil, domain.DefaultFocusNPCsCap)
	sysPrompt, userPrompt := buildLayer2ChoreographyPrompts(rc, focusPresent, history, userContent, canonicalContent, includeNarratorHint, speaker, wp)

	var lastErr error
	promptForAttempt := userPrompt
	callCtx := WithOllamaFormat(WithOllamaThink(ctx, true), "json")
	for attempt := 0; attempt < 2; attempt++ {
		meta := &LLMCallMeta{}
		attemptCtx := WithLLMCallMeta(callCtx, meta)
		started := time.Now()
		raw, err := d.completer.Complete(attemptCtx, sysPrompt, promptForAttempt)
		elapsedMs := time.Since(started).Milliseconds()
		if err != nil {
			d.recordLLMLogFromMeta(fallbackStr(wp.ID, rc.WorldID), rc.RoomID, "gm_choreography", "", meta, sysPrompt+"\n\n"+promptForAttempt, "", "error", err, elapsedMs)
			lastErr = err
			break
		}
		plan, parseErr := parseChoreographyPlanJSON(raw)
		if parseErr != nil {
			d.recordLLMLogFromMeta(fallbackStr(wp.ID, rc.WorldID), rc.RoomID, "gm_choreography", "", meta, sysPrompt+"\n\n"+promptForAttempt, raw, "parse_error", parseErr, elapsedMs)
			lastErr = parseErr
		} else if valErr := ValidateChoreographyPlan(plan, present); valErr != nil {
			d.recordLLMLogFromMeta(fallbackStr(wp.ID, rc.WorldID), rc.RoomID, "gm_choreography", "", meta, sysPrompt+"\n\n"+promptForAttempt, raw, "validation_error", valErr, elapsedMs)
			lastErr = valErr
		} else {
			d.recordLLMLogFromMeta(fallbackStr(wp.ID, rc.WorldID), rc.RoomID, "gm_choreography", "", meta, sysPrompt+"\n\n"+promptForAttempt, raw, "ok", nil, elapsedMs)
			plan.SpeakersDecided = true
			plan.DecisionSource = "llm_choreographer"
			return plan, true
		}

		// Retry at most 1 time with concrete validation error feedback
		promptForAttempt = fmt.Sprintf("%s\n\n[Validation Error on previous output — fix strictly and output ONLY valid JSON matching the enum schema]: %s", userPrompt, lastErr.Error())
	}

	if d.logger != nil && lastErr != nil {
		d.logger.Warn("director.choreography_degraded_safe", "room_id", rc.RoomID, "error", lastErr.Error())
	}
	return nil, false
}

func parseChoreographyPlanJSON(raw string) (*ChoreographyPlan, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty choreography json")
	}
	var plan ChoreographyPlan
	if err := json.Unmarshal([]byte(cleaned), &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

func extractJSONObject(raw string) string {
	cleaned := stripThinkTags(strings.TrimSpace(raw))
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
	return strings.TrimSpace(cleaned)
}

func buildLayer2ChoreographyPrompts(
	rc domain.RoomContext,
	present []domain.NPC,
	history []domain.Message,
	userContent, canonicalContent string,
	includeNarratorHint bool,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) (string, string) {
	worldLabel := "Taleweaving"
	if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		worldLabel = wp.DisplayName
	}

	sysPrompt := fmt.Sprintf(`You are the Layer 2 Scene Choreographer for %s. Output ONLY a valid JSON object matching the exact locked enum schema.
Allowed enums:
- intent_type: "chat" | "asset_action" | "world_action"
- round_mode: "npc_beats" | "narrator_only" | "no_reply"
- estimated_elapsed_bucket: "instant" | "brief" | "chat" | "activity" | "extended" | "long_activity"
- beat_type: "narrator" | "dialogue" | "action_only" | "interrupt"
- asset_op: "none" | "transfer_currency" | "give_item" | "drop_item" | "use_item" | "pick_up_item"
- world_op: "none" | "scene_transition" | "entity_state_change"

Rules:
1. Do NOT force every NPC to speak in turn. Uninvolved NPCs stay silent.
2. Support 0-NPC modes: "narrator_only" (pure observation/object inspection/solo action -> only "narrator" beat) or "no_reply" (pure inner monologue/self-talk -> beats: []).
3. During fights, arguments, or tension, include "action_only" (non-verbal physical reaction) and "interrupt" beats driven by NPC life_goal, tier (companion > engaged > passive), and 6-dim personality.
4. For "narrator" beat, speaker_id must be "narrator". For NPC beats, speaker_id must match one of the present NPC IDs below.
5. Non-speaking creatures (can_speak=false) can ONLY use "action_only" or stay silent; NEVER assign "dialogue" or "interrupt" to them.`, worldLabel)

	var ub strings.Builder
	ub.WriteString(fmt.Sprintf("Scene: location=%s, weather=%s, time=%s, narrator_hint=%v\n",
		fallbackStr(rc.Scene.Location, "starting location"),
		fallbackStr(rc.Scene.Weather, "clear"),
		fallbackStr(rc.Scene.TimeOfDay, "dusk"),
		includeNarratorHint,
	))
	ub.WriteString("Present NPCs:\n")
	for _, npc := range present {
		tier := "passive"
		if npc.Mobility == domain.NPCMobilityCompanion {
			tier = "companion"
		} else if npc.IsEngaged {
			tier = "engaged"
		}
		displayName := npc.DisplayCanonicalName()
		extraCue := ""
		if speaker != nil {
			assess := EvaluatePairwiseInfluence(speaker, npc, nil, nil, nil, rc.Scene, wp)
			if assess.IsCreature {
				extraCue = fmt.Sprintf(" species_threat=%d(creature; skip romance)", assess.NPC.Threat)
			} else if assess.ThreatDiff >= 15 {
				extraCue = " player_intimidating=true"
			} else if assess.Player.Allure >= 68 || assess.Player.Presence >= 68 {
				extraCue = " player_notable_impression=true"
			}
		}
		ub.WriteString(fmt.Sprintf("- id=%q name=%q kind=%s can_speak=%v tier=%s goal=%q%s\n",
			npc.ID, displayName, npc.EffectiveEntityKind(), npc.CanSpeakDialogue(), tier, npc.LifeGoal, extraCue))
	}
	if notPresent := CollectNotPresentMentionedNPCs(rc, history, nil); len(notPresent) > 0 {
		ub.WriteString(FormatNotPresentConstraintBlock(rc.Scene.Location, notPresent))
	}
	if len(history) > 0 {
		ub.WriteString("Recent history:\n")
		start := 0
		if len(history) > 5 {
			start = len(history) - 5
		}
		for _, m := range history[start:] {
			ub.WriteString(fmt.Sprintf("[%s/%s]: %s\n", m.SenderType, m.SenderID, truncateRunes(m.EffectiveText(), 100)))
		}
	}
	ub.WriteString(fmt.Sprintf("Player input: %s\n", userContent))
	if canonicalContent != "" && canonicalContent != userContent {
		ub.WriteString(fmt.Sprintf("Canonical English: %s\n", canonicalContent))
	}
	ub.WriteString(`Output JSON schema:
{"intent_type":"chat","round_mode":"npc_beats","estimated_elapsed_bucket":"brief","asset_op":"none","world_op":"none","narrator_only":false,"beats":[{"beat_type":"dialogue","speaker_id":"npc-id","speaker_name":"name","cue":"short note"}]}`)

	return sysPrompt, ub.String()
}

func npcTierWeight(npc domain.NPC) int {
	if npc.Mobility == domain.NPCMobilityCompanion {
		return 30
	}
	if npc.IsEngaged {
		return 20
	}
	return 5
}

func npcMotivationScore(npc domain.NPC, userContent, canonicalContent string) int {
	return npcMotivationScoreWithInfluence(npc, userContent, canonicalContent, nil, domain.SceneSnapshot{}, nil)
}

func npcMotivationScoreWithInfluence(
	npc domain.NPC,
	userContent, canonicalContent string,
	speaker *domain.PlayerCharacterContext,
	scene domain.SceneSnapshot,
	wp *domain.WorldPack,
) int {
	score := 0
	extroversion := 50
	proactivity := 50
	courage := 50
	if npc.PersonalityProfile != nil {
		cp := *npc.PersonalityProfile
		cp.NormalizeDimensions()
		extroversion = cp.Extroversion
		proactivity = cp.Proactivity
		courage = cp.Courage
		if cp.Proactivity >= 65 {
			score += 8
		}
		if cp.Extroversion >= 65 {
			score += 6
		}
		if cp.Courage >= 70 && hasCommotionOrCombatCue(userContent+" "+canonicalContent) {
			score += 10
		}
	}
	if speaker != nil {
		assess := EvaluatePairwiseInfluence(speaker, npc, nil, nil, nil, scene, wp)
		if !assess.IsCreature {
			if (assess.Player.Allure >= 68 || assess.Player.Presence >= 68) && (extroversion >= 60 || proactivity >= 60) {
				score += 10
			} else if (assess.Player.Allure >= 68 || assess.Player.Presence >= 68) && extroversion <= 40 {
				// Introverted NPCs notice silently rather than becoming chatty
				score -= 2
			}
			if assess.ThreatDiff >= 15 && courage <= 40 {
				score -= 6
			} else if assess.ThreatDiff >= 15 && courage >= 70 {
				score += 8
			}
		}
	}
	if goal := strings.TrimSpace(npc.LifeGoal); goal != "" {
		for _, token := range strings.Fields(strings.ToLower(goal)) {
			if len([]rune(token)) >= 2 && (strings.Contains(strings.ToLower(userContent), token) || strings.Contains(strings.ToLower(canonicalContent), token)) {
				score += 12
				break
			}
		}
	}
	return score
}

func isPureSelfTalk(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	markers := []string{
		"自言自語", "心想", "暗自想", "暗想", "內心默念", "默念", "心中暗道", "對自己說",
		"（內心", "(內心", "（心想", "(心想",
		"think to myself", "thinks to myself", "mutters to myself", "mutter to myself", "say to myself", "inner monologue",
	}
	for _, m := range markers {
		if strings.Contains(lower, m) {
			return !hasDialogueAddressCue(trimmed)
		}
	}
	return false
}

func isQuietObservationOrSoloAction(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	if hasDialogueAddressCue(trimmed) || hasGroupAddressCue(trimmed) || hasCommotionOrCombatCue(trimmed) {
		return false
	}
	lower := strings.ToLower(trimmed)
	// Do not swallow genuine questions
	if strings.Contains(lower, "?") || strings.Contains(lower, "？") {
		return false
	}
	cues := []string{
		"喝口茶", "喝了口茶", "喝一口茶", "啜飲", "品茶", "喝酒", "喝了口酒", "靠在壁爐", "烤火",
		"看通緝令", "看著通緝令", "翻看告示", "看牆上的", "環顧四周", "靜靜觀察", "閉目養神", "擦拭", "發呆", "嘆了口氣", "嘆氣",
		"看了看周圍", "安靜地坐", "坐下來休息",
		"sip tea", "sips tea", "drink tea", "take a sip", "wanted poster", "look around", "looks around", "sit quietly", "warm myself", "inspect the",
	}
	for _, c := range cues {
		if strings.Contains(lower, c) {
			return true
		}
	}
	return false
}

var (
	provocationZHRE = regexp.MustCompile(`(?:打|敲|拍|揍|踢|踹|潑|砸|捏|戳|抓|扯|揪)[^。，,\n]{0,8}(?:頭|臉|肩|胸|背|手|腳|腿|身|一拳|一掌|一巴掌|一下|一腳|一把|一身|衣領|水|酒)|(?:打了|揍了|踢了|踹了|推了|扇了|摑了)[^。，,\n]{1,12}`)
	provocationENRE = regexp.MustCompile(`(?i)\b(?:slap|slaps|slapped|smack|smacks|smacked|shove|shoves|shoved|kick|kicks|kicked|punch|punches|punched|bonk|bonks|bonked|elbow|elbowed|headbutt|headbutted|flicked)\b|\b(?:hit|hits|strike|struck|tap|tapped|flick|knock|knocked)\s+(?:the\s+|his\s+|her\s+|their\s+|[\w'·-]+\s+){0,3}(?:head|face|cheek|chest|shoulder|nose|chin|arm)\b|\b(?:grab|grabs|grabbed|yank|yanks|yanked|pull|pulls|pulled)\s+(?:his|her|their|the|[\w'·-]+\s+){0,2}(?:collar|shirt|cloak|arm|wrist|hair|throat)\b|\b(?:splash|splashes|splashed|throw|threw|throws|pour|poured|pours)\s+(?:water|ale|wine|beer|drink|liquid)\s+(?:at|on|over)\b|\bpush(?:es|ed)?\s+(?:him|her|them|the\s+\w+|[\w'·-]+)\s+(?:back|away|down|aside|hard)\b`)
)

// HasPhysicalProvocationCue detects mild-to-moderate physical contact or provocation
// (slapping, hitting the head, shoving, kicking, grabbing by the collar, splashing liquid, etc.)
// so fast-path dialogue lock is bypassed and NPCs react physically right away.
func HasPhysicalProvocationCue(content string) bool {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, c := range []string{
		"打頭", "打他頭", "打她頭", "敲頭", "拍頭", "拍打", "打耳光", "賞巴掌", "呼巴掌", "甩巴掌", "巴掌",
		"推擠", "猛推", "推倒", "推了一把", "踹了一腳", "踢了一腳", "揪住", "揪著", "扯住", "抓衣領", "揪衣領",
		"潑水", "潑酒", "潑向", "潑了一身", "揮拳", "出拳", "拳打", "打臉", "搧",
	} {
		if strings.Contains(lower, c) {
			return true
		}
	}
	if provocationZHRE.MatchString(trimmed) {
		return true
	}
	return provocationENRE.MatchString(trimmed)
}

func hasCommotionOrCombatCue(content string) bool {
	if HasPhysicalProvocationCue(content) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(content))
	if lower == "" {
		return false
	}
	for _, c := range []string{
		"拔劍", "拔刀", "攻擊", "出手", "動手", "打架", "群毆", "混戰", "翻桌", "砸", "大喊", "大吼", "插嘴", "吵起來", "拔出武器", "警戒", "戰鬥",
		"draw my sword", "draws sword", "attack", "brawl", "fight", "shout", "yell", "flip the table", "ambush", "combat",
	} {
		if strings.Contains(lower, c) {
			return true
		}
	}
	return false
}

func looksLikeAssetOrWorldAction(content string) bool {
	if looksLikeWorldTimelineAction(content) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(content))
	if lower == "" {
		return false
	}
	for _, c := range []string{
		"付錢", "付帳", "付給", "支付", "買單", "買下", "購買", "賣給", "交易", "金幣", "銀幣", "銅幣", "金塊", "錢包", "送給", "遞給", "交給", "摸出", "掏出", "丟掉", "扔掉", "藏起來", "撿起", "拾起",
		"燒毀", "點燃", "破壞", "拆毀", "修復", "重建",
		"pay ", "buy ", "sell ", "trade ", "give ", "gave ", "hand ", "handed ", "steal ", "gold coin", "silver coin", "copper", "gold bar", "drop ", "hide ", "pick up", "burn down", "destroy", "rebuild",
	} {
		if strings.Contains(lower, c) {
			return true
		}
	}
	return false
}
