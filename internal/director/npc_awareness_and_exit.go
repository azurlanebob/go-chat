package director

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

// formatNPCSelfAwarenessBlock builds backend-only prompt guidance for:
// 1. Pairwise double-standard effective personality (stranger baseline + affinity/trust modifier)
// 2. Three-layer goal stack (life_goal, current_activity/activity_state, short_term_agenda/pending_hook/pending_debt) + Concrete Anchor Rule
// 3. All 4 self-awareness mechanisms (ongoing posture, TimeOfDay x Weather x indoor/outdoor routine, 7D patience/counter-proposal, self-assets without leaking numbers)
// 4. NPC->NPC interpersonal evaluations & Autonomous Exit / Dual-Layer Companion separation cues.
func (d *SceneDirector) formatNPCSelfAwarenessBlock(
	ctx context.Context,
	rc domain.RoomContext,
	npc domain.NPC,
	speaker *domain.PlayerCharacterContext,
	rel *domain.NPCPlayerRelationship,
	npcToNPCRels []domain.NPCPlayerRelationship,
	presentByID map[string]domain.NPC,
	wp *domain.WorldPack,
) string {
	var sb strings.Builder

	// 1. Pairwise double-standard modifier & subjective evaluation/debt/agenda
	if npc.PersonalityProfile != nil {
		aff, trust := 0, 0
		if rel != nil {
			aff, trust = rel.Affinity, rel.Trust
		}
		eff := ComputeEffectivePersonality(npc.PersonalityProfile, aff, trust)
		if eff.AffinityMod != 0 {
			sb.WriteString(fmt.Sprintf(
				"   Pairwise Double-Standard Attitude (%+d toward speaker; keep secret, never state numbers aloud): effective_altruism=%d/100, effective_integrity=%d/100, effective_suspicion=%d/100.\n",
				eff.AffinityMod, eff.Altruism, eff.Integrity, eff.Suspicion,
			))
		}
	}
	if rel != nil {
		if strings.TrimSpace(rel.EvaluationSummary) != "" {
			sb.WriteString("   Your private subjective opinion of speaker: " + strings.TrimSpace(rel.EvaluationSummary) + "\n")
		}
		if strings.TrimSpace(rel.ShortTermAgenda) != "" {
			sb.WriteString("   Active short-term agenda with speaker: " + strings.TrimSpace(rel.ShortTermAgenda) + "\n")
		}
		if strings.TrimSpace(rel.PendingHook) != "" {
			sb.WriteString("   Unresolved social hook / favor owed: " + strings.TrimSpace(rel.PendingHook) + "\n")
		}
		if rel.PendingDebt > 0 {
			sb.WriteString("   Private ledger memory: this traveler still owes you an unsettled debt from an earlier advance (remember this in attitude/speech without reciting raw database terms).\n")
		}
	}

	// 2. Self-awareness (a): Current life activity & continuous physical activity_state
	if strings.TrimSpace(npc.CurrentActivity) != "" {
		sb.WriteString("   Current ongoing activity: " + strings.TrimSpace(npc.CurrentActivity) + "\n")
	}
	if strings.TrimSpace(npc.ActivityState) != "" {
		sb.WriteString("   Physical continuity (what your hands/body are currently doing; transition naturally instead of resetting): " + strings.TrimSpace(npc.ActivityState) + "\n")
	}

	// 3. Self-awareness (b): TimeOfDay x Weather x indoor/outdoor situational routine
	indoor := isSceneIndoorForAwareness(ctx, d, rc)
	spaceLabel := "outdoors/open air"
	if indoor {
		spaceLabel = "indoors/sheltered"
	}
	tod := strings.TrimSpace(rc.Scene.TimeOfDay)
	weather := strings.TrimSpace(rc.Scene.Weather)
	if tod != "" || weather != "" {
		sb.WriteString(fmt.Sprintf("   Situational routine awareness: time=%q, weather=%q, setting=%s. React naturally to chill/rain/late hour or shift duties when appropriate.\n", tod, weather, spaceLabel))
	}

	// 4. Self-awareness (c): 7D Patience & Counter-Proposal authority
	sb.WriteString("   Agency & Concrete Anchor Rule: You have independent agency — if pressed repeatedly, insulted, or offered a bad deal, push back, counter-propose, refuse, or walk away based on your personality. Whenever you propose a test, wager, quest, errand, or meetup, record a concrete target + next condition in \"short_term_agenda_update\".\n")

	// 5. Self-awareness (d): Real owned inventories + qualitative wallet tier (ZERO raw coin numbers leaked)
	if d.economyRepo != nil && wp != nil && npc.ID != "" {
		var ownedNames []string
		if inv, err := d.economyRepo.ListInventories(ctx, wp.ID, domain.OwnerTypeNPC, npc.ID); err == nil && len(inv) > 0 {
			for _, it := range inv {
				if it.Quantity > 0 && it.ItemStatus != domain.ItemStatusDestroyed {
					ownedNames = append(ownedNames, fmt.Sprintf("%s x%d", fallbackStr(it.CanonicalName, it.TemplateCode), it.Quantity))
				}
				if len(ownedNames) >= 6 {
					break
				}
			}
		}
		wealthTier := "unspecified"
		if wallets, err := d.economyRepo.ListWallets(ctx, wp.ID, domain.OwnerTypeNPC, npc.ID); err == nil && len(wallets) > 0 {
			var total int64
			for _, w := range wallets {
				total += w.Balance
			}
			wealthTier = qualitativeWealthTier(total)
		}
		if len(ownedNames) > 0 || wealthTier != "unspecified" {
			itemDesc := "no notable items carried"
			if len(ownedNames) > 0 {
				itemDesc = strings.Join(ownedNames, ", ")
			}
			sb.WriteString(fmt.Sprintf("   Self-assets awareness (backend truth; never cite raw coin counts unless bargaining): financial standing=%s; carried items=[%s].\n", wealthTier, itemDesc))
		}
	}

	// 6. NPC -> NPC subjective evaluations among co-present NPCs
	if len(npcToNPCRels) > 0 {
		var notes []string
		for _, r := range npcToNPCRels {
			if r.NPCID != npc.ID || r.TargetCharacterID == npc.ID {
				continue
			}
			other, ok := presentByID[r.TargetCharacterID]
			if !ok {
				continue
			}
			otherName := fallbackStr(other.Name, r.TargetCharacterID)
			summary := strings.TrimSpace(r.EvaluationSummary)
			if summary == "" {
				summary = BuildSubjectiveEvaluationSummary(npc, otherName, r.Affinity, r.Trust, "")
			}
			notes = append(notes, fmt.Sprintf("%s (%s, trust=%+d): %s", otherName, r.AcquaintanceStatus, r.Trust, summary))
		}
		if len(notes) > 0 {
			sb.WriteString("   Private opinions of other NPCs present here (color your group banter or share rumors ONLY if your 7D personality fits when asked): " + strings.Join(notes, " | ") + "\n")
		}
	}

	// 7. Dual-layer companion & autonomous exit instructions
	if npc.EffectiveMobility() == domain.NPCMobilityCompanion {
		tier := npc.CompanionTier
		if tier == "" {
			tier = domain.CompanionTierQuest
		}
		if tier == domain.CompanionTierQuest {
			purpose := fallbackStr(strings.TrimSpace(npc.CompanionPurpose), "current shared errand/escort")
			sb.WriteString(fmt.Sprintf("   Companion status: quest_companion (purpose=%q). Stay until this purpose is fulfilled or settling down for rest; once fulfilled/settled, bid polite farewell and set companion_release=true with exit_intent=\"leave_scene\" or \"move_to_location\".\n", purpose))
		} else {
			sb.WriteString("   Companion status: bonded_companion. Stay loyally with your bond unless explicitly parting ways or deep trust breaks.\n")
		}
	}
	if speaker != nil {
		sb.WriteString("   Exit Guardrail: ONLY set exit_intent to \"leave_scene\" or \"move_to_location\" when business is finished, patience snaps, or leaving due to weather/duty — NEVER walk away mid-question if politely asked something.\n")
	}

	return sb.String()
}

func isSceneIndoorForAwareness(ctx context.Context, d *SceneDirector, rc domain.RoomContext) bool {
	if d != nil && d.timelineRepo != nil && strings.TrimSpace(rc.Scene.LocationID) != "" {
		worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
		if loc, err := d.timelineRepo.GetLocationByID(ctx, worldID, rc.Scene.LocationID); err == nil && loc != nil {
			if strings.Contains(strings.ToLower(loc.EnvironmentType), "indoor") ||
				loc.LocationKind == domain.LocationKindIndoorFloor {
				return true
			}
			if loc.EnvironmentType != "" {
				return false
			}
		}
	}
	return isWarmSocialLocation(rc.Scene.Location)
}

func qualitativeWealthTier(totalCoins int64) string {
	switch {
	case totalCoins <= 0:
		return "empty-pocketed / penny-pinched"
	case totalCoins < 25:
		return "tight on coin / scraping by"
	case totalCoins < 200:
		return "modest everyday means"
	case totalCoins < 2000:
		return "comfortable / well-supplied"
	default:
		return "prosperous / deep-pocketed"
	}
}

func hasFarewellOrDismissalCue(content string) bool {
	lower := strings.ToLower(strings.TrimSpace(content))
	for _, kw := range []string{
		"再見", "告辭", "道別", "離開吧", "快去", "走吧", "滾", "退下", "不必跟", "不用跟",
		"goodbye", "farewell", "leave me", "dismiss", "go away", "scram",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func hasInquiryOrConfrontationCue(content string) bool {
	lower := strings.ToLower(strings.TrimSpace(content))
	if strings.Contains(lower, "?") || strings.Contains(lower, "？") {
		return true
	}
	for _, kw := range []string{
		"請問", "告訴我", "為什麼", "怎麼", "哪裡", "什麼", "是誰", "解釋", "老實說", "說清楚", "別走", "站住",
		"tell me", "where ", "what ", "why ", "who ", "how ", "explain", "hold on", "wait a second",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

// shouldAllowAutonomousExit prevents an NPC from rudely vanishing mid-question, mid-confrontation,
// or while directly addressed unless dismissed, hostile/snapping, or concluding a quest_companion purpose.
func shouldAllowAutonomousExit(npc domain.NPC, beat SceneBeatOutput, userContent string, rel *domain.NPCPlayerRelationship, wp ...*domain.WorldPack) bool {
	if beat.ExitIntent != "leave_scene" && beat.ExitIntent != "move_to_location" {
		return false
	}
	if beat.CompanionRelease && npc.CompanionTier == domain.CompanionTierQuest {
		return true
	}
	aff := 0
	if rel != nil {
		aff = rel.Affinity
	}
	if hasFarewellOrDismissalCue(userContent) || aff <= -20 || beat.TrustDelta <= -10 {
		return true
	}
	var pack *domain.WorldPack
	if len(wp) > 0 {
		pack = wp[0]
	}
	if hasInquiryOrConfrontationCue(userContent) || isNPCAddressedInMessageWithWorld(npc, userContent, pack) {
		return false
	}
	return true
}

// resolveExistingExitDestination resolves an autonomous move_to_location destination against
// the NPC's home_location, WorldPack known locations, or existing persisted locations at <= asOfTs.
// Unresolved destinations return "" so move_to_location safely degrades to leave_scene without
// fabricating ghost locations.
func (d *SceneDirector) resolveExistingExitDestination(
	ctx context.Context,
	worldID, rawDest, currentLoc, npcHomeLoc string,
	asOfTs int64,
	wp *domain.WorldPack,
) string {
	clean := strings.TrimSpace(rawDest)
	if clean == "" || isOutOfWorldTextWithWorld(clean, wp) || LocationsMatch(clean, currentLoc) {
		return ""
	}
	if strings.TrimSpace(npcHomeLoc) != "" && LocationsMatch(clean, npcHomeLoc) {
		return strings.TrimSpace(npcHomeLoc)
	}
	if wp != nil {
		for _, kl := range wp.GenreRules.KnownLocations {
			if LocationsMatch(clean, kl.Location) {
				return kl.Location
			}
			if strings.TrimSpace(kl.Keyword) != "" && LocationsMatch(clean, kl.Keyword) {
				return kl.Location
			}
		}
	}
	if d != nil && d.timelineRepo != nil {
		if locs, _, _, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, asOfTs, nil, nil, 0); err == nil {
			for _, loc := range locs {
				if LocationsMatch(clean, loc.Name) || (loc.CanonicalName != "" && LocationsMatch(clean, loc.CanonicalName)) {
					return loc.Name
				}
				for _, alias := range loc.Aliases {
					if strings.TrimSpace(alias) != "" && LocationsMatch(clean, alias) {
						return loc.Name
					}
				}
			}
		}
	}
	return ""
}

func npcRelationEntityID(npcID, targetNPCID string) string {
	return strings.TrimSpace(npcID) + "->" + strings.TrimSpace(targetNPCID)
}

// listNPCToNPCRelationshipsAt projects NPC->NPC subjective evaluations strictly at <= asOfStarTs,
// preferring Append-Only world_entity_states (entity_type='npc_relation') with timestamp-guarded
// fallback to npc_player_relationships so earlier Star Calendar viewers never see future feuds.
func (d *SceneDirector) listNPCToNPCRelationshipsAt(
	ctx context.Context,
	worldID string,
	presentNPCIDs []string,
	asOfStarTs int64,
) []domain.NPCPlayerRelationship {
	if len(presentNPCIDs) < 2 {
		return nil
	}
	byPair := make(map[string]domain.NPCPlayerRelationship)

	if d.relRepo != nil {
		if list, err := d.relRepo.ListNPCToNPCRelationships(ctx, worldID, presentNPCIDs); err == nil {
			for _, r := range list {
				if asOfStarTs > 0 && r.LastInteractionStarTimestamp > asOfStarTs {
					continue
				}
				byPair[npcRelationEntityID(r.NPCID, r.TargetCharacterID)] = r
			}
		}
	}

	if d.timelineRepo != nil && asOfStarTs > 0 {
		pairIDs := make([]string, 0, len(presentNPCIDs)*(len(presentNPCIDs)-1))
		for _, a := range presentNPCIDs {
			for _, b := range presentNPCIDs {
				if a != b {
					pairIDs = append(pairIDs, npcRelationEntityID(a, b))
				}
			}
		}
		if statesMap, err := d.timelineRepo.ListEntityTimelineStates(ctx, worldID, domain.EntityTypeNPCRelation, pairIDs, asOfStarTs); err == nil {
			for pairID, states := range statesMap {
				if len(states) == 0 {
					continue
				}
				latest := states[len(states)-1]
				p := latest.StatePayload
				if len(p) == 0 {
					continue
				}
				npcID := strings.TrimSpace(errandStr(p, "npc_id"))
				targetID := strings.TrimSpace(errandStr(p, "target_npc_id"))
				if npcID == "" || targetID == "" {
					continue
				}
				byPair[pairID] = domain.NPCPlayerRelationship{
					WorldID:                      worldID,
					NPCID:                        npcID,
					TargetType:                   domain.RelTargetNPC,
					TargetCharacterID:            targetID,
					AcquaintanceStatus:           fallbackStr(strings.TrimSpace(errandStr(p, "acquaintance_status")), domain.AcquaintanceAcquainted),
					Affinity:                     int(errandInt64(p, "affinity")),
					Trust:                        int(errandInt64(p, "trust")),
					EvaluationSummary:            strings.TrimSpace(errandStr(p, "evaluation_summary")),
					LastInteractionStarTimestamp: latest.EffectiveStarTimestamp,
				}
			}
		}
	}

	if len(byPair) == 0 {
		return nil
	}
	out := make([]domain.NPCPlayerRelationship, 0, len(byPair))
	for _, r := range byPair {
		out = append(out, r)
	}
	return out
}

func (d *SceneDirector) applyBeatPersonalityAndExitUpdates(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	bo SceneBeatOutput,
	beatText string,
	userContent string,
	npcRels map[string]*domain.NPCPlayerRelationship,
	wp *domain.WorldPack,
) {
	if bo.SpeakerID == "" || bo.SpeakerID == "narrator" {
		return
	}
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	charID := ""
	if speaker != nil {
		charID = speaker.ID
	}
	thoughtEntry := formatDualTrackThoughtEntry(beatText, bo.InternalThought)

	// Persist Layer 3 trust/affinity/evaluation/agenda/hook/thought deltas
	var agendaPtr, hookPtr *string
	if bo.ShortTermAgendaUpdate != "" {
		v := bo.ShortTermAgendaUpdate
		agendaPtr = &v
	}
	if bo.PendingHookUpdate != "" {
		v := bo.PendingHookUpdate
		hookPtr = &v
	}
	if d.relRepo != nil && charID != "" {
		updatedRel, err := d.relRepo.ApplyRelationshipEvaluation(ctx, repository.RelationshipEvaluationUpdate{
			WorldID:            worldID,
			NPCID:              bo.SpeakerID,
			TargetType:         domain.RelTargetCharacter,
			TargetID:           charID,
			AffinityDelta:      bo.AffinityDelta,
			TrustDelta:         bo.TrustDelta,
			EvaluationSummary:  bo.EvaluationSummaryUpdate,
			ShortTermAgenda:    agendaPtr,
			PendingHook:        hookPtr,
			ImpressionTags:     bo.ImpressionTags,
			Thought:            thoughtEntry,
			AcquaintanceStatus: bo.AcquaintanceStatus,
			StarTimestamp:      rc.Scene.StarTimestamp,
		})
		if err == nil && updatedRel != nil {
			npcRels[bo.SpeakerID] = updatedRel
			key := thoughtScopeKey(worldID, rc.RoomID, bo.SpeakerID, charID)
			d.mu.Lock()
			if d.internalThoughts == nil {
				d.internalThoughts = make(map[string][]string)
			}
			d.internalThoughts[key] = append([]string(nil), updatedRel.RecentThoughts...)
			d.mu.Unlock()
		}
	} else {
		d.recordInternalThoughtScoped(ctx, worldID, rc.RoomID, bo.SpeakerID, charID, thoughtEntry, bo.AffinityDelta, bo.ImpressionTags, bo.AcquaintanceStatus, rc.Scene.StarTimestamp)
	}

	// Update NPC activity_state, short_term_goal, companion release, and autonomous exit in room & timeline
	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		if npc.ID != bo.SpeakerID {
			continue
		}
		npcDirty := false
		if bo.ActivityStateUpdate != "" && bo.ActivityStateUpdate != npc.ActivityState {
			npc.ActivityState = bo.ActivityStateUpdate
			npcDirty = true
		}
		// NOTE: Do NOT overwrite npc.ShortTermGoal master field with per-character bo.ShortTermAgendaUpdate
		// (SKILL.md §3.3 & §5.6: per-character agenda lives in npc_player_relationships, never mutating master row).
		if bo.CompanionRelease && npc.EffectiveMobility() == domain.NPCMobilityCompanion {
			npc.Mobility = domain.NPCMobilityAnchored
			if npc.HomeLocation == "" {
				npc.HomeLocation = rc.Scene.Location
			}
			npc.CompanionTier = ""
			npc.CompanionPurpose = ""
			npcDirty = true
		}
		if shouldAllowAutonomousExit(*npc, bo, userContent, npcRels[npc.ID], wp) {
			if npc.EffectiveMobility() == domain.NPCMobilityCompanion {
				npc.Mobility = domain.NPCMobilityAnchored
				if npc.HomeLocation == "" {
					npc.HomeLocation = rc.Scene.Location
				}
				npc.CompanionTier = ""
				npc.CompanionPurpose = ""
			}
			dest := ""
			if bo.ExitIntent == "move_to_location" && bo.ExitDestination != "" {
				dest = d.resolveExistingExitDestination(ctx, worldID, bo.ExitDestination, rc.Scene.Location, npc.HomeLocation, rc.Scene.StarTimestamp, wp)
			}
			npc.MarkDepartedInScene(rc.Scene.Location, dest, rc.Scene.StarTimestamp)
			npcDirty = true
			if d.timelineRepo != nil && rc.Scene.StarTimestamp > 0 {
				payload := map[string]any{
					"location":      dest,
					"departed_from": rc.Scene.Location,
					"reason":        "autonomous_exit",
					"exit_intent":   bo.ExitIntent,
				}
				targetStatus := "departed"
				if dest != "" {
					targetStatus = "moved"
				}
				_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
					WorldID:                worldID,
					EntityType:             domain.EntityTypeNPC,
					EntityID:               npc.ID,
					TargetStatus:           targetStatus,
					StatePayload:           payload,
					SummaryEN:              fmt.Sprintf("%s departed %s (%s)", npc.DisplayCanonicalName(), rc.Scene.Location, targetStatus),
					EffectiveStarTime:      rc.Scene.StarTime,
					EffectiveStarTimestamp: rc.Scene.StarTimestamp,
					CausalCharacterID:      charID,
				})
			}
		}
		if npcDirty && d.roomNPCRepo != nil {
			if err := d.roomNPCRepo.UpsertRoomNPC(ctx, rc.RoomID, *npc); err != nil && d.logger != nil {
				d.logger.Error("director.upsert_room_npc_failed",
					"context", "awareness_exit",
					"room_id", rc.RoomID,
					"npc_id", npc.ID,
					"error", err.Error(),
				)
			}
		}
		break
	}
}

// scheduleNPCToNPCEvaluationUpdate runs in Layer 4 asynchronously whenever 2+ sentient NPCs
// participate or remain together in a round, keeping NPC->NPC subjective evaluations fresh.
func (d *SceneDirector) scheduleNPCToNPCEvaluationUpdate(
	ctx context.Context,
	rc domain.RoomContext,
	generated []domain.Message,
	wp *domain.WorldPack,
) {
	completer := d.getCompleter()
	if d.relRepo == nil || completer == nil || d.allProvidersCooling() {
		return
	}
	var spokeNPCIDs []string
	var transcript []string
	seenNPC := make(map[string]bool)
	npcByID := make(map[string]domain.NPC, len(rc.NPCs))
	for _, n := range rc.NPCs {
		npcByID[n.ID] = n
	}
	for _, m := range generated {
		if m.SenderType == domain.SenderNPC && m.SenderID != "" {
			if n, ok := npcByID[m.SenderID]; ok && n.CanSpeakDialogue() {
				if !seenNPC[m.SenderID] {
					seenNPC[m.SenderID] = true
					spokeNPCIDs = append(spokeNPCIDs, m.SenderID)
				}
				transcript = append(transcript, fmt.Sprintf("%s (%s): %s", n.Name, n.ID, truncateRunes(m.EffectiveText(), 180)))
			}
		}
	}
	// Require at least 2 co-present sentient NPCs with at least 1 speaking
	if len(spokeNPCIDs) == 0 {
		return
	}
	var allPresentSentient []domain.NPC
	for _, n := range rc.NPCs {
		if n.IsPresentInScene() && n.CanSpeakDialogue() {
			allPresentSentient = append(allPresentSentient, n)
		}
	}
	if len(allPresentSentient) < 2 {
		return
	}

	bgCtx := context.WithoutCancel(ctx)
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	starTs := rc.Scene.StarTimestamp
	roomID := rc.RoomID

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, d.effectiveLLMTimeout(12*time.Second))
		defer cancel()

		var roster []string
		for _, n := range allPresentSentient {
			roster = append(roster, fmt.Sprintf("- id=%q name=%q class=%q", n.ID, n.Name, n.RPGClass))
		}
		sysPrompt := `You track private NPC-to-NPC interpersonal evaluations after a shared scene.
Output ONLY valid JSON: {"updates":[{"npc_id":"<id>","target_npc_id":"<id>","affinity_delta":0,"trust_delta":0,"evaluation_summary":"1 concise English sentence reflecting NPC's 7D personality"} or omit]}
Rules: max 2 entries, affinity_delta/trust_delta in [-10, 10], empty array {"updates":[]} if nothing notable changed between NPCs.`
		userPrompt := fmt.Sprintf("Present sentient NPCs:\n%s\n\nLatest round transcript:\n%s", strings.Join(roster, "\n"), strings.Join(transcript, "\n"))
		raw, err := completer.Complete(WithOllamaFormat(tCtx, "json"), sysPrompt, userPrompt)
		if err != nil {
			if d.logger != nil {
				d.logger.Debug("director.npc_to_npc_eval_skipped", "room_id", roomID, "error", err.Error())
			}
			return
		}
		cleaned := extractJSONObject(raw)
		if cleaned == "" {
			return
		}
		var parsed struct {
			Updates []struct {
				NPCID             string `json:"npc_id"`
				TargetNPCID       string `json:"target_npc_id"`
				AffinityDelta     int    `json:"affinity_delta"`
				TrustDelta        int    `json:"trust_delta"`
				EvaluationSummary string `json:"evaluation_summary"`
			} `json:"updates"`
		}
		if json.Unmarshal([]byte(cleaned), &parsed) != nil {
			return
		}
		for i, u := range parsed.Updates {
			if i >= 2 {
				break
			}
			if u.NPCID == "" || u.TargetNPCID == "" || u.NPCID == u.TargetNPCID {
				continue
			}
			if _, ok := npcByID[u.NPCID]; !ok {
				continue
			}
			if _, ok := npcByID[u.TargetNPCID]; !ok {
				continue
			}
			updated, err := d.relRepo.ApplyRelationshipEvaluation(tCtx, repository.RelationshipEvaluationUpdate{
				WorldID:           worldID,
				NPCID:             u.NPCID,
				TargetType:        domain.RelTargetNPC,
				TargetID:          u.TargetNPCID,
				AffinityDelta:     u.AffinityDelta,
				TrustDelta:        u.TrustDelta,
				EvaluationSummary: strings.TrimSpace(u.EvaluationSummary),
				StarTimestamp:     starTs,
			})
			if err == nil && updated != nil && d.timelineRepo != nil && starTs > 0 {
				_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(tCtx, repository.EntityStateTransitionRequest{
					WorldID:                worldID,
					EntityType:             domain.EntityTypeNPCRelation,
					EntityID:               npcRelationEntityID(u.NPCID, u.TargetNPCID),
					TargetStatus:           domain.EntityStatusRelationUpdated,
					EffectiveStarTimestamp: starTs,
					StatePayload: map[string]any{
						"npc_id":              u.NPCID,
						"target_npc_id":       u.TargetNPCID,
						"affinity":            updated.Affinity,
						"trust":               updated.Trust,
						"acquaintance_status": updated.AcquaintanceStatus,
						"evaluation_summary":  updated.EvaluationSummary,
					},
					SummaryEN: fmt.Sprintf("%s updated private opinion of %s", u.NPCID, u.TargetNPCID),
				})
			}
		}
	}()
}
