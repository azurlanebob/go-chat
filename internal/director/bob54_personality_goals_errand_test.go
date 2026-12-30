package director

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestBOB54_7DPersonalityIntegrityAndDoubleStandard(t *testing.T) {
	t.Run("legacy 6D JSON backfills integrity=55 while explicit 0 is preserved", func(t *testing.T) {
		var legacy domain.NPCPersonalityProfile
		if err := json.Unmarshal([]byte(`{"courage":60,"suspicion":40,"proactivity":50,"altruism":55,"extroversion":70,"directness":65}`), &legacy); err != nil {
			t.Fatalf("unmarshal legacy: %v", err)
		}
		legacy.NormalizeDimensions()
		if legacy.Integrity != 55 {
			t.Fatalf("expected legacy integrity backfill=55, got %d", legacy.Integrity)
		}

		var corrupt domain.NPCPersonalityProfile
		if err := json.Unmarshal([]byte(`{"courage":40,"suspicion":80,"proactivity":50,"altruism":20,"extroversion":30,"directness":25,"integrity":0}`), &corrupt); err != nil {
			t.Fatalf("unmarshal corrupt: %v", err)
		}
		corrupt.NormalizeDimensions()
		if corrupt.Integrity != 0 {
			t.Fatalf("expected explicit integrity=0 preserved, got %d", corrupt.Integrity)
		}
	})

	t.Run("RollNPCPersonality rolls 7th dimension integrity", func(t *testing.T) {
		wp := domain.DefaultMedievalWorldPack()
		prof, _ := RollNPCPersonality(&wp, "swordsman", 123456)
		if !prof.HasIntegrity || prof.Integrity < 0 || prof.Integrity > 100 {
			t.Fatalf("expected rolled 7D integrity in [0,100], got %+v", prof)
		}
	})

	t.Run("ComputeEffectivePersonality applies double-standard modifier without mutating stranger baseline", func(t *testing.T) {
		base := &domain.NPCPersonalityProfile{
			Courage: 60, Suspicion: 70, Proactivity: 55, Altruism: 35, Extroversion: 50, Directness: 35, Integrity: 40, HasIntegrity: true,
		}
		strangerEff := ComputeEffectivePersonality(base, 0, 0)
		friendEff := ComputeEffectivePersonality(base, 80, 75)
		rivalEff := ComputeEffectivePersonality(base, -80, -70)

		if base.Altruism != 35 || base.Integrity != 40 || base.Suspicion != 70 {
			t.Fatalf("baseline profile must remain immutable, got %+v", base)
		}
		if strangerEff.AffinityMod != 0 || strangerEff.Integrity != 40 {
			t.Fatalf("expected zero modifier for stranger, got %+v", strangerEff)
		}
		if friendEff.Altruism <= base.Altruism || friendEff.Integrity <= base.Integrity || friendEff.Suspicion >= base.Suspicion {
			t.Fatalf("expected friend modifier to increase altruism/integrity & lower suspicion, got %+v", friendEff)
		}
		if rivalEff.Altruism >= base.Altruism || rivalEff.Integrity >= base.Integrity || rivalEff.Suspicion <= base.Suspicion {
			t.Fatalf("expected rival modifier to decrease altruism/integrity & raise suspicion, got %+v", rivalEff)
		}
	})
}

func TestBOB54_NPCToNPCEvaluationsAndPromptSelfAwareness(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()

	// Seed NPC->NPC subjective evaluation between innkeeper and knight
	_, err := repo.ApplyRelationshipEvaluation(ctx, repository.RelationshipEvaluationUpdate{
		WorldID:           wp.ID,
		NPCID:             "npc-innkeeper",
		TargetType:        domain.RelTargetNPC,
		TargetID:          "npc-knight",
		AffinityDelta:     15,
		TrustDelta:        20,
		EvaluationSummary: "Trusts Raine to keep troublemakers out of the tavern, though his gloom dampens business.",
		StarTimestamp:     570240000,
	})
	if err != nil {
		t.Fatalf("seed NPC->NPC eval: %v", err)
	}
	// Seed separate NPC->Character relationship (strictly isolated by target_type)
	agenda := "Test whether the newcomer has northern frontier news"
	_, err = repo.ApplyRelationshipEvaluation(ctx, repository.RelationshipEvaluationUpdate{
		WorldID:           wp.ID,
		NPCID:             "npc-innkeeper",
		TargetType:        domain.RelTargetCharacter,
		TargetID:          "char-1",
		AffinityDelta:     10,
		TrustDelta:        15,
		ShortTermAgenda:   &agenda,
		PendingDebtDelta:  8,
		PendingDebtCurrencyID: "orion_standard",
		EvaluationSummary: "Friendly enough, though watches their dusty travel boots.",
		StarTimestamp:     570240000,
	})
	if err != nil {
		t.Fatalf("seed NPC->Char eval: %v", err)
	}

	npcRel, err := repo.GetRelationshipByTarget(ctx, wp.ID, "npc-innkeeper", domain.RelTargetNPC, "npc-knight")
	if err != nil || npcRel == nil || !strings.Contains(npcRel.EvaluationSummary, "Raine") {
		t.Fatalf("expected isolated NPC->NPC evaluation, got %+v err=%v", npcRel, err)
	}
	charRel, err := repo.GetRelationship(ctx, wp.ID, "npc-innkeeper", "char-1")
	if err != nil || charRel == nil || charRel.PendingDebt != 8 {
		t.Fatalf("expected isolated NPC->Char relationship with pending_debt=8, got %+v err=%v", charRel, err)
	}

	// Give innkeeper EnsureWallet (seeded with 2500 in MemoryRepo) and check qualitative wealth tier ONLY (no raw coin numbers)
	_, _ = repo.EnsureWallet(ctx, wp.ID, domain.OwnerTypeNPC, "npc-innkeeper", "orion_standard", 500, 570240000)

	mem := repository.NewMemoryCacheAndBroker()
	dir := NewSceneDirector(repo, mem, mem, nil, 3, nil)
	rc := domain.RoomContext{
		RoomID:  "room-1",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			Location:      "港邊酒館",
			Weather:       "傾盆大雨",
			TimeOfDay:     "深夜",
			StarTimestamp: 570240000,
		},
		NPCs: wp.BuildInitialNPCs("港邊酒館"),
	}
	rc.NPCs[0].Mobility = domain.NPCMobilityCompanion
	rc.NPCs[0].CompanionTier = domain.CompanionTierQuest
	rc.NPCs[0].CompanionPurpose = "護送旅人前往碼頭"
	for i := range rc.NPCs {
		rc.NPCs[i].IsActive = true
		rc.NPCs[i].IsEngaged = true
	}

	speaker := &domain.PlayerCharacterContext{ID: "char-1", WorldID: wp.ID, CurrentStarTimestamp: 570240000}
	beats := []BeatPlan{{BeatType: BeatTypeDialogue, SpeakerID: "npc-innkeeper", SpeakerName: rc.NPCs[0].Name, NPC: &rc.NPCs[0]}}
	sysPrompt, _ := dir.buildLayer3SceneBeatsPrompts(
		ctx, rc, nil, beats, speaker,
		map[string][]domain.NPCKnowledgeFact{},
		map[string]*domain.NPCPlayerRelationship{"npc-innkeeper": charRel},
		map[string]*domain.NPCMemorySummary{},
		nil, Layer1Outcome{}, nil, map[string]string{"npc-innkeeper": rc.NPCs[0].Name}, "test", &wp,
	)

	for _, want := range []string{
		"Physical continuity",
		"Situational routine awareness",
		"Concrete Anchor Rule",
		"Self-assets awareness",
		"prosperous / deep-pocketed",
		"Private opinions of other NPCs present here",
		"Trusts Raine",
		"quest_companion",
		"short_term_agenda_update",
		"exit_intent",
	} {
		if !strings.Contains(sysPrompt, want) {
			t.Fatalf("expected Layer 3 prompt to include %q; got:\n%s", want, sysPrompt)
		}
	}
	if strings.Contains(sysPrompt, "2500") {
		t.Fatalf("must NOT expose exact NPC wallet figure 2500 in prompt")
	}

	// SanitizeNPCForViewer must strictly hide internal activity/goal/tier fields
	sanitized := domain.SanitizeNPCForViewer(rc.NPCs[0], nil, 570240000)
	if sanitized.CurrentActivity != "" || sanitized.ActivityState != "" || sanitized.CompanionPurpose != "" || sanitized.CompanionTier != "" {
		t.Fatalf("SanitizeNPCForViewer leaked internal fields: %+v", sanitized)
	}
}

func TestBOB54_AutonomousExitGuardrailAndQuestCompanionRelease(t *testing.T) {
	npcQuest := domain.NPC{
		ID:               "npc-escort",
		Name:             "護衛",
		Mobility:         domain.NPCMobilityCompanion,
		CompanionTier:    domain.CompanionTierQuest,
		CompanionPurpose: "護送至鐵匠鋪",
	}
	relNeutral := &domain.NPCPlayerRelationship{Affinity: 5, Trust: 5}
	relHostile := &domain.NPCPlayerRelationship{Affinity: -45, Trust: -50}

	// Direct polite question must NOT allow abrupt unprovoked walkout
	midQuestionExit := SceneBeatOutput{ExitIntent: "leave_scene"}
	if shouldAllowAutonomousExit(npcQuest, midQuestionExit, "請問鐵匠鋪往哪邊走？", relNeutral) {
		t.Fatalf("expected guardrail to block unprovoked exit mid-question")
	}
	// Completed quest_companion farewell IS allowed
	if !shouldAllowAutonomousExit(npcQuest, SceneBeatOutput{ExitIntent: "leave_scene", CompanionRelease: true}, "到門口了，感謝幫忙？", relNeutral) {
		t.Fatalf("expected completed quest_companion farewell exit to be allowed")
	}
	// Hostile break IS allowed even if question mark
	if !shouldAllowAutonomousExit(npcQuest, midQuestionExit, "你真的不肯讓步嗎？", relHostile) {
		t.Fatalf("expected hostile trust collapse exit to be allowed")
	}

	// Test persistence of CompanionRelease + autonomous exit to timeline
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()
	mem := repository.NewMemoryCacheAndBroker()
	dir := NewSceneDirector(repo, mem, mem, nil, 3, nil)
	st := domain.StarTime{Year: 1085, Month: 1, Day: 1, Hour: 14, Minute: 0}
	rc := domain.RoomContext{
		RoomID:  "room-exit",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			Location:      "鐵匠鋪門口",
			StarTime:      &st,
			StarTimestamp: st.ToTimestamp(),
		},
		NPCs: []domain.NPC{{
			ID:               "npc-escort",
			WorldID:          wp.ID,
			Name:             "老護衛",
			Mobility:         domain.NPCMobilityCompanion,
			CompanionTier:    domain.CompanionTierQuest,
			CompanionPurpose: "護送至鐵匠鋪門口",
			HomeLocation:     "港邊酒館",
			Location:         "鐵匠鋪門口",
			IsActive:         true,
			IsEngaged:        true,
		}},
	}
	speaker := &domain.PlayerCharacterContext{ID: "char-1", WorldID: wp.ID, CurrentStarTimestamp: st.ToTimestamp()}
	npcRels := map[string]*domain.NPCPlayerRelationship{}
	bo := SceneBeatOutput{
		BeatType:                BeatTypeDialogue,
		SpeakerID:               "npc-escort",
		Action:                  "nods toward the smithy sign",
		ActivityStateUpdate:     "slinging pack back over shoulder to return",
		ShortTermAgendaUpdate:   "Head back to harbor tavern",
		EvaluationSummaryUpdate: "Found the traveler courteous and reliable.",
		ExitIntent:              "move_to_location",
		ExitDestination:         "港邊酒館",
		CompanionRelease:        true,
	}
	dir.applyBeatPersonalityAndExitUpdates(ctx, &rc, speaker, bo, "*nods* Safely arrived.", "謝謝你帶我到這裡，我們各自去忙吧", npcRels, &wp)

	if rc.NPCs[0].Mobility != domain.NPCMobilityAnchored || rc.NPCs[0].CompanionTier != "" || rc.NPCs[0].DepartedToLocation != "港邊酒館" {
		t.Fatalf("expected released companion to depart to 港邊酒館 and downgrade mobility, got %+v", rc.NPCs[0])
	}
	if state, _ := repo.GetEntityStateAt(ctx, wp.ID, domain.EntityTypeNPC, "npc-escort", st.ToTimestamp()); state == nil || state.Status != "moved" {
		t.Fatalf("expected autonomous exit recorded in world_entity_states, got %+v", state)
	}
}

func TestBOB54_Errand6CaseFinancialSettlement(t *testing.T) {
	// Case 1: Generous friend (effective_altruism >= 75, affinity >= 40, has wallet) waives shortfall
	effGenerous := domain.EffectivePersonality{Altruism: 85, Directness: 70, Integrity: 85}
	d1 := ComputeErrandFinancialSettlement(effGenerous, 60, 20, 35, 50, false)
	if d1.Outcome != ErrandSettlementShortfallWaiveGift || !d1.PerformRepair || d1.PendingDebtDelta != 0 || d1.NPCAdvanceFromWallet != 15 {
		t.Fatalf("Case 1 mismatch: %+v", d1)
	}

	// Case 2: Direct acquaintance covers shortfall & logs debt + asks aloud
	effDirect := domain.EffectivePersonality{Altruism: 55, Directness: 70, Proactivity: 65, Integrity: 80}
	d2 := ComputeErrandFinancialSettlement(effDirect, 20, 20, 35, 50, false)
	if d2.Outcome != ErrandSettlementShortfallFrontDebt || d2.PendingDebtDelta != 15 || !d2.AskDebtAloud {
		t.Fatalf("Case 2 mismatch: %+v", d2)
	}

	// Case 3: Masked low-directness NPC covers shortfall & logs silent favor hook
	effMasked := domain.EffectivePersonality{Altruism: 55, Directness: 25, Integrity: 60}
	d3 := ComputeErrandFinancialSettlement(effMasked, 15, 20, 35, 50, false)
	if d3.Outcome != ErrandSettlementShortfallSecretHook || d3.PendingDebtDelta != 15 || d3.SecretFavorHook == "" || d3.AskDebtAloud {
		t.Fatalf("Case 3 mismatch: %+v", d3)
	}

	// Case 4: Insufficient wallet, high suspicion, low proactivity, or low altruism+low directness refuses
	d4 := ComputeErrandFinancialSettlement(effDirect, 10, 20, 35, 5, false)
	if d4.Outcome != ErrandSettlementShortfallRefuse || d4.PerformRepair || d4.RefundToPlayer != 20 {
		t.Fatalf("Case 4 wallet mismatch: %+v", d4)
	}
	d4Susp := ComputeErrandFinancialSettlement(domain.EffectivePersonality{Altruism: 80, Directness: 70, Suspicion: 80}, 50, 20, 35, 100, false)
	if d4Susp.Outcome != ErrandSettlementShortfallRefuse || d4Susp.PerformRepair {
		t.Fatalf("Case 4 high-suspicion mismatch: %+v", d4Susp)
	}
	d4LowProact := ComputeErrandFinancialSettlement(domain.EffectivePersonality{Altruism: 55, Directness: 70, Proactivity: 30}, 10, 20, 35, 100, false)
	if d4LowProact.Outcome != ErrandSettlementShortfallRefuse || d4LowProact.PerformRepair {
		t.Fatalf("Case 4 low-proactivity fallback mismatch: %+v", d4LowProact)
	}
	d4ColdMasked := ComputeErrandFinancialSettlement(domain.EffectivePersonality{Altruism: 40, Directness: 25}, 0, 20, 35, 100, false)
	if d4ColdMasked.Outcome != ErrandSettlementShortfallRefuse || d4ColdMasked.PerformRepair {
		t.Fatalf("Case 4 low-altruism masked fallback mismatch: %+v", d4ColdMasked)
	}

	// Case 5: Honest surplus return (effective_integrity >= 45)
	d5 := ComputeErrandFinancialSettlement(effDirect, 0, 50, 30, 100, false)
	if d5.Outcome != ErrandSettlementSurplusHonest || d5.RefundToPlayer != 20 || d5.EmbezzledSurplus != 0 {
		t.Fatalf("Case 5 mismatch: %+v", d5)
	}

	// Case 6': Low integrity + high altruism (>= 50) spends leftover change on a small treat/gift
	effGenerousRogue := domain.EffectivePersonality{Altruism: 60, Directness: 65, Integrity: 25}
	d6Prime := ComputeErrandFinancialSettlement(effGenerousRogue, 10, 50, 30, 0, false)
	if d6Prime.Outcome != ErrandSettlementSurplusGiftTreat || d6Prime.GiftTreatSpent != 20 || d6Prime.RefundToPlayer != 0 || d6Prime.EmbezzledSurplus != 0 {
		t.Fatalf("Case 6' mismatch: %+v", d6Prime)
	}

	// Case 6a: Low-integrity, low-directness covert embezzlement (falsified invoice)
	effCorruptCovert := domain.EffectivePersonality{Altruism: 25, Directness: 20, Integrity: 20}
	d6a := ComputeErrandFinancialSettlement(effCorruptCovert, 0, 50, 30, 0, false)
	if d6a.Outcome != ErrandSettlementSurplusEmbezzle || d6a.RefundToPlayer != 0 || d6a.EmbezzledSurplus != 20 || !d6a.IsCovertInvoiceFalsified {
		t.Fatalf("Case 6a mismatch: %+v", d6a)
	}

	// Case 6b: Low-integrity, high-directness blunt errand fee
	effCorruptOpen := domain.EffectivePersonality{Altruism: 25, Directness: 75, Integrity: 25}
	d6b := ComputeErrandFinancialSettlement(effCorruptOpen, 0, 50, 30, 0, false)
	if d6b.Outcome != ErrandSettlementSurplusEmbezzle || d6b.EmbezzledSurplus != 20 || !d6b.IsOpenErrandFee {
		t.Fatalf("Case 6b mismatch: %+v", d6b)
	}

	// Ruins check skips repair and refunds full entrusted coins
	dRuins := ComputeErrandFinancialSettlement(effDirect, 0, 50, 30, 100, true)
	if dRuins.Outcome != ErrandSettlementShopRuined || dRuins.PerformRepair || dRuins.RefundToPlayer != 50 {
		t.Fatalf("Ruins mismatch: %+v", dRuins)
	}
}

func TestBOB54_CompanionErrand3DTrajectoryPhasesAndTimeout(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()
	mem := repository.NewMemoryCacheAndBroker()
	dir := NewSceneDirector(repo, mem, mem, nil, 3, nil)

	st := domain.StarTime{Year: 1085, Month: 1, Day: 1, Hour: 10, Minute: 0}
	tSplit := st.ToTimestamp()

	tavern, err := repo.CreateSpatialLocation(ctx, domain.Location{
		ID: "loc-tavern", WorldID: wp.ID, Name: "港邊酒館", CanonicalName: "Harbor Tavern",
		Translations: map[string]string{"en": "Harbor Tavern", "zh-TW": "港邊酒館"},
		CenterX: 0, CenterY: 0, CenterZ: 0, CreatedStarTimestamp: tSplit,
	})
	if err != nil {
		t.Fatalf("create tavern: %v", err)
	}
	smithy, err := repo.CreateSpatialLocation(ctx, domain.Location{
		ID: "loc-smithy", WorldID: wp.ID, Name: "鐵匠鋪", CanonicalName: "Iron Forge",
		Translations: map[string]string{"en": "Iron Forge", "zh-TW": "鐵匠鋪"},
		CenterX: 900, CenterY: 0, CenterZ: 0, CreatedStarTimestamp: tSplit, // 900m / 75m/min = 12 min
	})
	if err != nil {
		t.Fatalf("create smithy: %v", err)
	}

	charID := "char-owner"
	otherID := "char-visitor"
	npcID := "npc-knight"
	_, _ = repo.EnsureWallet(ctx, wp.ID, domain.OwnerTypeCharacter, charID, "orion_standard", 100, tSplit)
	_, _ = repo.EnsureWallet(ctx, wp.ID, domain.OwnerTypeNPC, npcID, "orion_standard", 50, tSplit)
	if err := repo.UpsertInventoryItem(ctx, domain.InventoryItem{
		ID: "item-sword", WorldID: wp.ID, OwnerType: domain.OwnerTypeCharacter, OwnerID: charID,
		TemplateCode: "iron_sword", CanonicalName: "Old Iron Sword", Quantity: 1,
		ItemStatus: domain.ItemStatusDamaged, ConditionScore: 45, IsTrackable: true, AcquiredStarTimestamp: tSplit,
	}); err != nil {
		t.Fatalf("seed sword: %v", err)
	}

	npcs := wp.BuildInitialNPCs("港邊酒館")
	for i := range npcs {
		if npcs[i].ID == npcID {
			npcs[i].Mobility = domain.NPCMobilityCompanion
			npcs[i].CompanionTier = domain.CompanionTierQuest
			npcs[i].IsActive = true
			npcs[i].IsEngaged = true
		}
	}

	rc := domain.RoomContext{
		RoomID:      "room-errand",
		WorldID:     wp.ID,
		CharacterID: charID,
		Scene: domain.SceneSnapshot{
			LocationID:    tavern.ID,
			Location:      tavern.Name,
			StarTime:      &st,
			StarTimestamp: tSplit,
		},
		NPCs: npcs,
	}
	speaker := &domain.PlayerCharacterContext{ID: charID, WorldID: wp.ID, CurrentStarTimestamp: tSplit}

	dispatchRes, err := dir.DispatchCompanionErrand(ctx, &rc, speaker, npcID, ErrandDispatchRequest{
		ErrandLocationID:    smithy.ID,
		ErrandLocationName:  smithy.Name,
		ReunionLocationID:   tavern.ID,
		ReunionLocationName: tavern.Name,
		ItemID:              "item-sword",
		EntrustedAmount:     50,
		CurrencyID:          "orion_standard",
		RepairCost:          30,
		ShopDurationMinutes: 15,
	}, &wp)
	if err != nil {
		t.Fatalf("DispatchCompanionErrand failed: %v", err)
	}

	// 900m / 75m/min = 12 min there + 15 min shop + 12 min back = 39 min
	if dispatchRes.TArriveErrand-dispatchRes.TSplit != 12 || dispatchRes.TLeaveErrand-dispatchRes.TArriveErrand != 15 || dispatchRes.TReunion-dispatchRes.TLeaveErrand != 12 {
		t.Fatalf("unexpected 3D trajectory timings: %+v", dispatchRes)
	}

	// Phase 1: Traveling to errand -> Owner sees UI Option B card, excluded from ActiveNPCs()
	sidebarP1 := ProjectSidebarNPCList(rc, nil, domain.DefaultFocusNPCsCap)
	var errandCard *domain.NPC
	for i := range sidebarP1 {
		if sidebarP1[i].ID == npcID {
			errandCard = &sidebarP1[i]
		}
	}
	if errandCard == nil || errandCard.SceneTier != domain.NPCSceneTierErrand || errandCard.Errand == nil || errandCard.Errand.Status != domain.ErrandStatusTravelingToErrand {
		t.Fatalf("expected Option B traveling_to_errand card, got %+v", errandCard)
	}
	for _, act := range rc.ActiveNPCs() {
		if act.ID == npcID {
			t.Fatalf("errand NPC must not appear in ActiveNPCs()")
		}
	}

	// Phase 2: During [T_arrive, T_leave), another player AT smithy sees NPC physically there!
	visitorRC := domain.RoomContext{
		RoomID:      "room-visitor-smithy",
		WorldID:     wp.ID,
		CharacterID: otherID,
		Scene: domain.SceneSnapshot{
			LocationID:    smithy.ID,
			Location:      smithy.Name,
			StarTimestamp: dispatchRes.TArriveErrand + 5,
		},
		NPCs: wp.BuildInitialNPCs("鐵匠鋪"),
	}
	dir.applyNPCTimelineAndSchedule(ctx, &visitorRC, wp.ID, visitorRC.Scene.StarTimestamp, nil, &wp)
	foundVisitor := false
	for _, n := range visitorRC.NPCs {
		if n.ID == npcID && n.IsActive && n.Location == smithy.Name && n.Errand == nil {
			foundVisitor = true
		}
	}
	if !foundVisitor {
		t.Fatalf("expected other player inside smithy to see NPC physically during [T_arrive, T_leave), got %+v", visitorRC.NPCs)
	}

	// Phase 3: Returning [T_leave, T_reunion) -> Owner still sees returning card
	rcP3 := rc.Clone()
	rcP3.Scene.StarTimestamp = dispatchRes.TLeaveErrand + 3
	dir.applyNPCTimelineAndSchedule(ctx, &rcP3, wp.ID, rcP3.Scene.StarTimestamp, nil, &wp)
	var knightP3 *domain.NPC
	for i := range rcP3.NPCs {
		if rcP3.NPCs[i].ID == npcID {
			knightP3 = &rcP3.NPCs[i]
		}
	}
	if knightP3 == nil || knightP3.Errand == nil || knightP3.Errand.Status != domain.ErrandStatusTravelingToReunion {
		t.Fatalf("expected traveling_to_reunion card, got %+v", knightP3)
	}

	// Phase 4: Crossing T_reunion at tavern triggers lazy repair, honest 20-coin refund, sword return, & reunion!
	rcP4 := rc.Clone()
	rcP4.Scene.StarTimestamp = dispatchRes.TReunion
	reunionST := domain.StarTimeFromTimestamp(dispatchRes.TReunion)
	rcP4.Scene.StarTime = &reunionST
	notes, changed := dir.ResolveDueCompanionErrands(ctx, &rcP4, speaker, &wp)
	if !changed || len(notes) == 0 {
		t.Fatalf("expected reunion resolution on crossing T_reunion")
	}
	swordAfter, err := repo.GetInventoryItemByID(ctx, wp.ID, "item-sword")
	if err != nil || swordAfter == nil || swordAfter.OwnerType != domain.OwnerTypeCharacter || swordAfter.OwnerID != charID {
		t.Fatalf("expected sword returned to character after reunion, got %+v err=%v", swordAfter, err)
	}
	if swordAfter.ItemStatus != "maintained" || swordAfter.ConditionScore <= 45 {
		t.Fatalf("expected lazy shop repair applied, got status=%s score=%d", swordAfter.ItemStatus, swordAfter.ConditionScore)
	}
	ownerWalletAfter, _ := repo.GetWallet(ctx, wp.ID, domain.OwnerTypeCharacter, charID, "orion_standard")
	// Started 100, entrusted 50 -> 50, knight honestly returns 20 change (50-30=20) -> 70!
	if ownerWalletAfter == nil || ownerWalletAfter.Balance != 70 {
		t.Fatalf("expected honest 20-coin surplus returned (balance 70), got %+v", ownerWalletAfter)
	}

	// Verify timeout (> T_reunion + 180) keeps item in NPC's inventory and resets NPC to anchored routine
	charOtherSword := "item-sword-timeout"
	_ = repo.UpsertInventoryItem(ctx, domain.InventoryItem{
		ID: charOtherSword, WorldID: wp.ID, OwnerType: domain.OwnerTypeCharacter, OwnerID: charID,
		TemplateCode: "dagger", CanonicalName: "Dagger", Quantity: 1,
		ItemStatus: domain.ItemStatusDamaged, ConditionScore: 40, IsTrackable: true, AcquiredStarTimestamp: tSplit + 500,
	})
	rcTimeout := rc.Clone()
	rcTimeout.Scene.StarTimestamp = tSplit + 500
	stT := domain.StarTimeFromTimestamp(rcTimeout.Scene.StarTimestamp)
	rcTimeout.Scene.StarTime = &stT
	speaker.CurrentStarTimestamp = rcTimeout.Scene.StarTimestamp
	dTimeout, err := dir.DispatchCompanionErrand(ctx, &rcTimeout, speaker, "npc-innkeeper", ErrandDispatchRequest{
		ErrandLocationID:    smithy.ID,
		ErrandLocationName:  smithy.Name,
		ReunionLocationID:   tavern.ID,
		ReunionLocationName: tavern.Name,
		ItemID:              charOtherSword,
		RepairCost:          0,
		ShopDurationMinutes: 10,
	}, &wp)
	if err != nil {
		t.Fatalf("timeout errand dispatch failed: %v", err)
	}
	rcTimeout.Scene.StarTimestamp = dTimeout.TTimeout + 10
	stLate := domain.StarTimeFromTimestamp(rcTimeout.Scene.StarTimestamp)
	rcTimeout.Scene.StarTime = &stLate
	tNotes, tChanged := dir.ResolveDueCompanionErrands(ctx, &rcTimeout, speaker, &wp)
	if !tChanged || len(tNotes) == 0 {
		t.Fatalf("expected timeout resolution after T_reunion+180m")
	}
	heldByNPC, _ := repo.GetInventoryItemByID(ctx, wp.ID, charOtherSword)
	if heldByNPC == nil || heldByNPC.OwnerType != domain.OwnerTypeNPC || heldByNPC.OwnerID != "npc-innkeeper" || heldByNPC.ItemStatus != "maintained" {
		t.Fatalf("expected timed-out errand to repair item and retain it in NPC inventory, got %+v", heldByNPC)
	}
	// Timed-out errand card must remain visible in current scene until player moves away
	var timedOutNPC *domain.NPC
	for i := range rcTimeout.NPCs {
		if rcTimeout.NPCs[i].ID == "npc-innkeeper" {
			timedOutNPC = &rcTimeout.NPCs[i]
		}
	}
	if timedOutNPC == nil || timedOutNPC.Errand == nil || timedOutNPC.Errand.Status != domain.ErrandStatusTimedOut || timedOutNPC.SceneTier != domain.NPCSceneTierErrand {
		t.Fatalf("expected timed_out errand card retained in current scene, got %+v", timedOutNPC)
	}
	// Moving to another scene clears the timed_out card
	rcMoved := rcTimeout.Clone()
	rcMoved.Scene.LocationID = smithy.ID
	rcMoved.Scene.Location = smithy.Name
	dir.applyNPCTimelineAndSchedule(ctx, &rcMoved, wp.ID, rcMoved.Scene.StarTimestamp, nil, &wp)
	for _, n := range rcMoved.NPCs {
		if n.ID == "npc-innkeeper" && n.Errand != nil {
			t.Fatalf("expected timed_out card cleared after moving to another scene, got %+v", n.Errand)
		}
	}
}

func TestBOB54_CausalityIsolationRepairPricingAndExitResolver(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()
	mem := repository.NewMemoryCacheAndBroker()
	dir := NewSceneDirector(repo, mem, mem, nil, 3, nil)

	// 1. WorldPack repair pricing policy + min fee
	if cost := wp.EstimateRepairCostCopper(100, 40); cost != 30 {
		t.Fatalf("expected repair cost ceil(100*0.6*0.5)=30, got %d", cost)
	}
	if minCost := wp.EstimateRepairCostCopper(10, 95); minCost != 5 {
		t.Fatalf("expected min repair fee 5 copper, got %d", minCost)
	}

	// 2. NPC->NPC evaluation <= T causal isolation via world_entity_states (npc_relation)
	tEarly := int64(570240000)
	tLate := int64(570241000)
	_, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                wp.ID,
		EntityType:             domain.EntityTypeNPCRelation,
		EntityID:               npcRelationEntityID("npc-innkeeper", "npc-knight"),
		TargetStatus:           domain.EntityStatusRelationUpdated,
		EffectiveStarTimestamp: tLate,
		StatePayload: map[string]any{
			"npc_id":              "npc-innkeeper",
			"target_npc_id":       "npc-knight",
			"affinity":            -30,
			"trust":               -40,
			"acquaintance_status": domain.AcquaintanceHostile,
			"evaluation_summary":  "Future feud that has not happened yet at tEarly.",
		},
	})
	if err != nil {
		t.Fatalf("append npc_relation: %v", err)
	}
	earlyRels := dir.listNPCToNPCRelationshipsAt(ctx, wp.ID, []string{"npc-innkeeper", "npc-knight"}, tEarly)
	if len(earlyRels) != 0 {
		t.Fatalf("expected zero NPC->NPC relations before tLate, got %+v", earlyRels)
	}
	lateRels := dir.listNPCToNPCRelationshipsAt(ctx, wp.ID, []string{"npc-innkeeper", "npc-knight"}, tLate)
	if len(lateRels) != 1 || lateRels[0].Trust != -40 || !strings.Contains(lateRels[0].EvaluationSummary, "Future feud") {
		t.Fatalf("expected NPC->NPC relation projected at tLate, got %+v", lateRels)
	}

	// 3. Per-character short_term_agenda must NOT overwrite master npc.ShortTermGoal;
	//    hallucinated move_to_location degrades to leave_scene (departed)
	st := domain.StarTime{Year: 1085, Month: 1, Day: 1, Hour: 15, Minute: 0}
	rc := domain.RoomContext{
		RoomID:  "room-guard",
		WorldID: wp.ID,
		Scene:   domain.SceneSnapshot{Location: "港邊酒館", StarTime: &st, StarTimestamp: st.ToTimestamp()},
		NPCs: []domain.NPC{{
			ID:            "npc-guard-1",
			WorldID:       wp.ID,
			Name:          "老水手",
			ShortTermGoal: "原始全域目標",
			HomeLocation:  "港邊酒館",
			Location:      "港邊酒館",
			IsActive:      true,
			IsEngaged:     true,
		}},
	}
	speaker := &domain.PlayerCharacterContext{ID: "char-1", WorldID: wp.ID, CurrentStarTimestamp: st.ToTimestamp()}
	// Inquiry without question mark or directly addressing NPC must block abrupt exit
	if shouldAllowAutonomousExit(rc.NPCs[0], SceneBeatOutput{ExitIntent: "leave_scene"}, "老水手，告訴我昨晚發生的事。", nil, &wp) {
		t.Fatalf("expected guardrail to block exit when NPC is addressed with inquiry without question mark")
	}
	// Allowed exit with hallucinated destination must degrade to leave_scene (empty DepartedToLocation)
	npcRels := map[string]*domain.NPCPlayerRelationship{}
	dir.applyBeatPersonalityAndExitUpdates(ctx, &rc, speaker, SceneBeatOutput{
		BeatType:              BeatTypeDialogue,
		SpeakerID:             "npc-guard-1",
		ShortTermAgendaUpdate: "私人對角色1的短期盤算",
		ExitIntent:            "move_to_location",
		ExitDestination:       "不存在的幽靈星際塔",
	}, "Farewell.", "再見，你先去忙吧", npcRels, &wp)
	if rc.NPCs[0].ShortTermGoal != "原始全域目標" {
		t.Fatalf("master npc.ShortTermGoal must NOT be overwritten by per-character agenda, got %q", rc.NPCs[0].ShortTermGoal)
	}
	if rc.NPCs[0].DepartedToLocation != "" {
		t.Fatalf("hallucinated exit destination should degrade to leave_scene, got %q", rc.NPCs[0].DepartedToLocation)
	}
	if stOut, _ := repo.GetEntityStateAt(ctx, wp.ID, domain.EntityTypeNPC, "npc-guard-1", st.ToTimestamp()); stOut == nil || stOut.Status != "departed" {
		t.Fatalf("expected degraded exit status 'departed', got %+v", stOut)
	}
}
