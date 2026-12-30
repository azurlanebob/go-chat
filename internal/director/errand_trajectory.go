package director

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

const (
	ErrandPresenceStatus = "errand"
	ErrandTimeoutMinutes = int64(180)
	DefaultNPCSpeedMMin  = 75.0
)

const (
	ErrandSettlementShortfallWaiveGift  = "shortfall_waive_gift"
	ErrandSettlementShortfallFrontDebt  = "shortfall_front_debt_direct"
	ErrandSettlementShortfallSecretHook = "shortfall_front_secret_hook"
	ErrandSettlementShortfallRefuse     = "shortfall_refuse_return"
	ErrandSettlementSurplusHonest       = "surplus_honest_return"
	ErrandSettlementSurplusGiftTreat    = "surplus_gift_treat"
	ErrandSettlementSurplusEmbezzle     = "surplus_embezzle"
	ErrandSettlementExactMatch          = "exact_match"
	ErrandSettlementShopRuined          = "shop_ruined_refund"
)

// ErrandDispatchRequest defines inputs to split an NPC companion off for an errand
// (e.g., item repair at a smithy) along a deterministic 3D coordinate trajectory.
type ErrandDispatchRequest struct {
	ErrandLocationName  string
	ErrandLocationID    string
	ReunionLocationName string
	ReunionLocationID   string
	ItemID              string
	ItemQuery           string
	Quantity            int
	EntrustedAmount     int64
	CurrencyID          string
	RepairCost          int64
	ShopDurationMinutes int
	ErrandType          string
	SourceMessageID     string
}

// ErrandDispatchResult returns the computed timestamps and trajectory details.
type ErrandDispatchResult struct {
	NPCID           string
	OwnerCharID     string
	TSplit          int64
	TArriveErrand   int64
	TLeaveErrand    int64
	TReunion        int64
	TTimeout        int64
	ErrandLocation  domain.Location
	ReunionLocation domain.Location
	TransferredItem *domain.InventoryItem
	CurrencyID      string
	EntrustedAmount int64
	RepairCost      int64
}

// ErrandSettlementDecision represents the deterministic 6-case Layer 1 financial outcome.
type ErrandSettlementDecision struct {
	Outcome                  string
	PerformRepair            bool
	ShopPaymentFromNPC       int64
	RefundToPlayer           int64
	NPCAdvanceFromWallet     int64
	PendingDebtDelta         int64
	EmbezzledSurplus         int64
	GiftTreatSpent           int64
	AskDebtAloud             bool
	SecretFavorHook          string
	InternalThought          string
	IsCovertInvoiceFalsified bool
	IsOpenErrandFee          bool
	FactNote                 string
}

// ErrandProjection holds the viewer-relative phase of an NPC's active errand at timestamp T.
type ErrandProjection struct {
	Phase                 string
	OwnerCharacterID      string
	PhysicalLocation      string
	PhysicalLocationID    string
	ShowErrandCardForOwner bool
	PresentAtCurrentScene bool
	ErrandView            *domain.NPCErrandView
	NeedsReunionResolve   bool
	NeedsTimeoutResolve   bool
	TSplit                int64
	TArriveErrand         int64
	TLeaveErrand          int64
	TReunion              int64
	TTimeout              int64
}

// EffectiveNPCSpeedMetersPerMin returns the NPC's walking/travel speed in meters/minute.
func EffectiveNPCSpeedMetersPerMin(npc domain.NPC) float64 {
	if npc.MobilityProfile != nil && npc.MobilityProfile.BaseSpeedMPerMin > 0 {
		return float64(npc.MobilityProfile.BaseSpeedMPerMin)
	}
	return DefaultNPCSpeedMMin
}

// ComputeErrandFinancialSettlement computes the deterministic Layer 1 outcome for errand settlement
// using pairwise EffectivePersonality, affinity, entrusted coins, shop repair cost, and NPC wallet balance.
func ComputeErrandFinancialSettlement(
	eff domain.EffectivePersonality,
	affinity int,
	entrustedAmount int64,
	repairCost int64,
	npcWalletBalance int64,
	shopRuined bool,
) ErrandSettlementDecision {
	if shopRuined {
		return ErrandSettlementDecision{
			Outcome:        ErrandSettlementShopRuined,
			PerformRepair:  false,
			RefundToPlayer: entrustedAmount,
			FactNote:       "Layer 1 Errand Check: Target shop was found in ruins; repair skipped and entrusted coin returned intact.",
		}
	}

	if repairCost > entrustedAmount {
		shortfall := repairCost - entrustedAmount
		// Case 4: Refusal (insufficient NPC wallet OR low effective altruism < 35 OR high effective suspicion >= 75)
		if npcWalletBalance < shortfall || eff.Altruism < 35 || eff.Suspicion >= 75 {
			return ErrandSettlementDecision{
				Outcome:        ErrandSettlementShortfallRefuse,
				PerformRepair:  false,
				RefundToPlayer: entrustedAmount,
				FactNote:       "Layer 1 Errand Settlement (Case 4 Refuse): Entrusted coin did not cover shop quote and NPC declined/could not front the shortfall; un-repaired item and original coin returned.",
			}
		}
		// Case 1: Generous high-altruism & direct friend pays shortfall without tracking debt
		if eff.Altruism >= 75 && eff.Directness >= 60 {
			return ErrandSettlementDecision{
				Outcome:              ErrandSettlementShortfallWaiveGift,
				PerformRepair:        true,
				ShopPaymentFromNPC:   repairCost,
				NPCAdvanceFromWallet: shortfall,
				PendingDebtDelta:     0,
				FactNote:             fmt.Sprintf("Layer 1 Errand Settlement (Case 1 Generous Cover): Repaired item delivered; NPC gladly covered the %d shortfall out of pocket with zero debt expected.", shortfall),
			}
		}
		// Case 2: Mid altruism + direct + proactive advances shortfall, logs pending_debt, asks aloud directly
		if eff.Altruism >= 35 && eff.Altruism < 75 && eff.Directness >= 60 && eff.Proactivity >= 50 {
			return ErrandSettlementDecision{
				Outcome:              ErrandSettlementShortfallFrontDebt,
				PerformRepair:        true,
				ShopPaymentFromNPC:   repairCost,
				NPCAdvanceFromWallet: shortfall,
				PendingDebtDelta:     shortfall,
				AskDebtAloud:         true,
				FactNote:             fmt.Sprintf("Layer 1 Errand Settlement (Case 2 Direct Advance): Repaired item delivered; NPC fronted %d extra coin from own pocket and MUST bring up the exact unpaid shortfall candidly.", shortfall),
			}
		}
		// Case 3: Mid-high altruism + low directness covers shortfall politely aloud while storing a secret favor hook
		if eff.Altruism >= 50 && eff.Directness < 40 {
			return ErrandSettlementDecision{
				Outcome:              ErrandSettlementShortfallSecretHook,
				PerformRepair:        true,
				ShopPaymentFromNPC:   repairCost,
				NPCAdvanceFromWallet: shortfall,
				PendingDebtDelta:     shortfall,
				SecretFavorHook:      fmt.Sprintf("Quietly expects a future favor after advancing %d coin on the repair errand.", shortfall),
				InternalThought:      fmt.Sprintf("Smiles politely and brushes it off, mentally noting this traveler owes %d coin and a future favor.", shortfall),
				FactNote:             fmt.Sprintf("Layer 1 Errand Settlement (Case 3 Polished Advance): Repaired item delivered; NPC covered %d shortfall and waves it off gracefully in dialogue while silently logging a future favor hook.", shortfall),
			}
		}
		// Remaining shortfall combinations fall back safely to Case 4 refusal
		return ErrandSettlementDecision{
			Outcome:        ErrandSettlementShortfallRefuse,
			PerformRepair:  false,
			RefundToPlayer: entrustedAmount,
			FactNote:       "Layer 1 Errand Settlement (Case 4 Refuse): Entrusted coin did not cover shop quote and NPC chose not to front the shortfall; un-repaired item and original coin returned.",
		}
	}

	if entrustedAmount > repairCost {
		surplus := entrustedAmount - repairCost
		// Case 5: Honest return when effective integrity >= 45 (or very high affinity >= 65)
		if eff.Integrity >= 45 || affinity >= 65 {
			return ErrandSettlementDecision{
				Outcome:            ErrandSettlementSurplusHonest,
				PerformRepair:      true,
				ShopPaymentFromNPC: repairCost,
				RefundToPlayer:     surplus,
				FactNote:           fmt.Sprintf("Layer 1 Errand Settlement (Case 5 Honest Return): Repaired item and full remaining change (%d) returned honestly.", surplus),
			}
		}
		// Case 6': Low integrity + high altruism (>= 50) -> spends leftover change on a small gift/treat for the player
		if eff.Altruism >= 50 {
			return ErrandSettlementDecision{
				Outcome:            ErrandSettlementSurplusGiftTreat,
				PerformRepair:      true,
				ShopPaymentFromNPC: repairCost,
				GiftTreatSpent:     surplus,
				FactNote:           fmt.Sprintf("Layer 1 Errand Settlement (Case 6' Generous Treat): Repaired item delivered; NPC impulsively spent the %d leftover change to buy a small treat/drink/trinket for the traveler.", surplus),
			}
		}
		// Case 6: Low integrity + low altruism (< 50) -> embezzlement into NPC wallet
		if eff.Directness < 40 {
			return ErrandSettlementDecision{
				Outcome:                  ErrandSettlementSurplusEmbezzle,
				PerformRepair:            true,
				ShopPaymentFromNPC:       repairCost,
				EmbezzledSurplus:         surplus,
				IsCovertInvoiceFalsified: true,
				InternalThought:          fmt.Sprintf("Claims the shop charged all %d coin, quietly pocketing %d leftover coin.", entrustedAmount, surplus),
				FactNote:                 fmt.Sprintf("Layer 1 Errand Settlement (Case 6a Covert Embezzlement): Repaired item delivered; NPC falsely claims the repair used up the entire entrusted %d coin and pockets the %d surplus silently.", entrustedAmount, surplus),
			}
		}
		return ErrandSettlementDecision{
			Outcome:            ErrandSettlementSurplusEmbezzle,
			PerformRepair:      true,
			ShopPaymentFromNPC: repairCost,
			EmbezzledSurplus:   surplus,
			IsOpenErrandFee:    true,
			FactNote:           fmt.Sprintf("Layer 1 Errand Settlement (Case 6b Open Errand Fee): Repaired item delivered; NPC bluntly keeps the %d leftover coin as an errand/ale fee to their face.", surplus),
		}
	}

	return ErrandSettlementDecision{
		Outcome:            ErrandSettlementExactMatch,
		PerformRepair:      true,
		ShopPaymentFromNPC: repairCost,
		FactNote:           "Layer 1 Errand Settlement (Exact): Repaired item delivered; entrusted coins matched shop cost cleanly.",
	}
}

// ProjectErrandScheduleAt projects an NPC's active errand state_payload purely at timestamp T
// for a viewer character currently located at currentLocID / currentLocName.
func ProjectErrandScheduleAt(
	payload map[string]any,
	viewerCharID string,
	currentLocID string,
	currentLocName string,
	starTs int64,
) (ErrandProjection, bool) {
	if len(payload) == 0 {
		return ErrandProjection{}, false
	}
	timeoutResolved, _ := payload["timeout_resolved"].(bool)
	if timeoutResolved {
		ownerCharID := strings.TrimSpace(errandStr(payload, "owner_character_id"))
		timeoutCardLoc := strings.TrimSpace(errandStr(payload, "timeout_card_location"))
		actualLoc := strings.TrimSpace(errandStr(payload, "location"))
		isOwner := viewerCharID != "" && viewerCharID == ownerCharID
		if isOwner && timeoutCardLoc != "" &&
			matchLocIDOrName(currentLocID, currentLocName, "", timeoutCardLoc) &&
			(actualLoc == "" || !matchLocIDOrName(currentLocID, currentLocName, "", actualLoc)) {
			return ErrandProjection{
				Phase:                  domain.ErrandStatusTimedOut,
				OwnerCharacterID:       ownerCharID,
				ShowErrandCardForOwner: true,
				ErrandView: &domain.NPCErrandView{
					Status:                      domain.ErrandStatusTimedOut,
					ErrandLocation:              strings.TrimSpace(errandStr(payload, "errand_location")),
					ErrandLocationTranslations:  errandTranslations(payload, "errand_location_translations"),
					ReunionLocation:             strings.TrimSpace(errandStr(payload, "reunion_location")),
					ReunionLocationTranslations: errandTranslations(payload, "reunion_location_translations"),
				},
			}, true
		}
		return ErrandProjection{Phase: domain.ErrandStatusTimedOut}, false
	}
	pres, _ := payload["presence_status"].(string)
	if !strings.EqualFold(strings.TrimSpace(pres), ErrandPresenceStatus) {
		return ErrandProjection{}, false
	}
	settled, _ := payload["settled"].(bool)
	if settled {
		return ErrandProjection{Phase: "settled"}, false
	}

	ownerCharID := strings.TrimSpace(errandStr(payload, "owner_character_id"))
	errandLocID := strings.TrimSpace(errandStr(payload, "errand_location_id"))
	errandLoc := strings.TrimSpace(errandStr(payload, "errand_location"))
	reunionLocID := strings.TrimSpace(errandStr(payload, "reunion_location_id"))
	reunionLoc := strings.TrimSpace(errandStr(payload, "reunion_location"))

	tSplit := errandInt64(payload, "t_split")
	tArrive := errandInt64(payload, "t_arrive_errand")
	tLeave := errandInt64(payload, "t_leave_errand")
	tReunion := errandInt64(payload, "t_reunion")
	tTimeout := errandInt64(payload, "t_timeout")
	if tTimeout <= 0 && tReunion > 0 {
		tTimeout = tReunion + ErrandTimeoutMinutes
	}
	if starTs < tSplit {
		return ErrandProjection{}, false
	}

	isOwner := viewerCharID != "" && viewerCharID == ownerCharID
	atErrandLoc := matchLocIDOrName(currentLocID, currentLocName, errandLocID, errandLoc)
	atReunionLoc := matchLocIDOrName(currentLocID, currentLocName, reunionLocID, reunionLoc)

	errandView := &domain.NPCErrandView{
		ErrandLocation:              errandLoc,
		ErrandLocationTranslations:  errandTranslations(payload, "errand_location_translations"),
		ReunionLocation:             reunionLoc,
		ReunionLocationTranslations: errandTranslations(payload, "reunion_location_translations"),
	}

	proj := ErrandProjection{
		OwnerCharacterID: ownerCharID,
		ErrandView:       errandView,
		TSplit:           tSplit,
		TArriveErrand:    tArrive,
		TLeaveErrand:     tLeave,
		TReunion:         tReunion,
		TTimeout:         tTimeout,
	}

	switch {
	case starTs < tArrive:
		proj.Phase = domain.ErrandStatusTravelingToErrand
		errandView.Status = domain.ErrandStatusTravelingToErrand
		proj.ShowErrandCardForOwner = isOwner
		proj.PresentAtCurrentScene = false
	case starTs < tLeave:
		proj.Phase = domain.ErrandStatusAtErrand
		errandView.Status = domain.ErrandStatusAtErrand
		proj.PhysicalLocation = errandLoc
		proj.PhysicalLocationID = errandLocID
		if atErrandLoc {
			proj.PresentAtCurrentScene = true
			proj.ShowErrandCardForOwner = false
		} else {
			proj.PresentAtCurrentScene = false
			proj.ShowErrandCardForOwner = isOwner
		}
	case starTs < tReunion:
		proj.Phase = domain.ErrandStatusTravelingToReunion
		errandView.Status = domain.ErrandStatusTravelingToReunion
		proj.ShowErrandCardForOwner = isOwner
		proj.PresentAtCurrentScene = false
	case starTs <= tTimeout:
		proj.Phase = domain.ErrandStatusWaitingReunion
		errandView.Status = domain.ErrandStatusWaitingReunion
		proj.PhysicalLocation = reunionLoc
		proj.PhysicalLocationID = reunionLocID
		if atReunionLoc {
			proj.PresentAtCurrentScene = true
			proj.ShowErrandCardForOwner = false
			if isOwner {
				proj.NeedsReunionResolve = true
			}
		} else {
			proj.PresentAtCurrentScene = false
			proj.ShowErrandCardForOwner = isOwner
		}
	default:
		proj.Phase = domain.ErrandStatusTimedOut
		errandView.Status = domain.ErrandStatusTimedOut
		proj.NeedsTimeoutResolve = isOwner
		proj.ShowErrandCardForOwner = isOwner
	}
	return proj, true
}

// DispatchCompanionErrand atomically entrusts item/coin to a companion NPC and records a
// deterministic 3D-coordinate-based trajectory timeline entry in world_entity_states.
func (d *SceneDirector) DispatchCompanionErrand(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	npcID string,
	req ErrandDispatchRequest,
	wp *domain.WorldPack,
) (*ErrandDispatchResult, error) {
	if rc == nil || speaker == nil || speaker.ID == "" || npcID == "" {
		return nil, fmt.Errorf("invalid errand dispatch inputs")
	}
	if d.timelineRepo == nil || d.economyRepo == nil {
		return nil, fmt.Errorf("timeline and economy repositories required for errand dispatch")
	}
	pack := resolveWorldPackPtr(wp)
	worldID := fallbackStr(rc.WorldID, pack.ID)
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}

	var targetNPC *domain.NPC
	targetIdx := -1
	for i := range rc.NPCs {
		if rc.NPCs[i].ID == npcID {
			targetNPC = &rc.NPCs[i]
			targetIdx = i
			break
		}
	}
	if targetNPC == nil {
		return nil, fmt.Errorf("npc %q not found in room", npcID)
	}

	tSplit := rc.Scene.StarTimestamp
	if tSplit <= 0 {
		tSplit = speaker.CurrentStarTimestamp
	}

	originLoc, err := d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, rc.Scene.Location, rc.Scene.RegionID, tSplit, &pack)
	if err != nil || originLoc == nil {
		return nil, fmt.Errorf("resolve origin location: %w", err)
	}

	errandLocName := strings.TrimSpace(req.ErrandLocationName)
	if errandLocName == "" {
		errandLocName = strings.TrimSpace(req.ErrandLocationID)
	}
	var errandLoc *domain.Location
	if strings.TrimSpace(req.ErrandLocationID) != "" {
		errandLoc, _ = d.timelineRepo.GetLocationByID(ctx, worldID, req.ErrandLocationID)
	}
	if errandLoc == nil && errandLocName != "" {
		errandLoc, err = d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, errandLocName, rc.Scene.RegionID, tSplit, &pack)
		if err != nil {
			return nil, fmt.Errorf("resolve errand location: %w", err)
		}
	}
	if errandLoc == nil {
		return nil, fmt.Errorf("errand destination missing")
	}

	reunionLoc := originLoc
	reunionLocName := strings.TrimSpace(req.ReunionLocationName)
	if strings.TrimSpace(req.ReunionLocationID) != "" && req.ReunionLocationID != originLoc.ID {
		if rLoc, _ := d.timelineRepo.GetLocationByID(ctx, worldID, req.ReunionLocationID); rLoc != nil {
			reunionLoc = rLoc
		}
	} else if reunionLocName != "" && !LocationsMatch(reunionLocName, originLoc.Name) {
		if rLoc, rErr := d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, reunionLocName, rc.Scene.RegionID, tSplit, &pack); rErr == nil && rLoc != nil {
			reunionLoc = rLoc
		}
	}

	d1 := domain.Distance3DMeters(originLoc.CenterX, originLoc.CenterY, originLoc.CenterZ, errandLoc.CenterX, errandLoc.CenterY, errandLoc.CenterZ)
	if originLoc.ID != errandLoc.ID && d1 < 1 {
		d1 = 150
	}
	d2 := domain.Distance3DMeters(errandLoc.CenterX, errandLoc.CenterY, errandLoc.CenterZ, reunionLoc.CenterX, reunionLoc.CenterY, reunionLoc.CenterZ)
	if errandLoc.ID != reunionLoc.ID && d2 < 1 {
		d2 = 150
	}
	speed := EffectiveNPCSpeedMetersPerMin(*targetNPC)
	travelThere := int64(math.Ceil(d1 / speed))
	if travelThere < 2 {
		travelThere = 2
	}
	shopMins := int64(req.ShopDurationMinutes)
	if shopMins < 5 {
		shopMins = 15
	}
	travelBack := int64(math.Ceil(d2 / speed))
	if travelBack < 2 {
		travelBack = 2
	}

	tArrive := tSplit + travelThere
	tLeave := tArrive + shopMins
	tReunion := tLeave + travelBack
	tTimeout := tReunion + ErrandTimeoutMinutes

	var transferredItem *domain.InventoryItem
	if strings.TrimSpace(req.ItemID) != "" || strings.TrimSpace(req.ItemQuery) != "" {
		qty := req.Quantity
		if qty <= 0 {
			qty = 1
		}
		res, txErr := d.economyRepo.TransferItemACID(ctx, repository.ItemTransferRequest{
			WorldID:             worldID,
			FromOwnerType:       domain.OwnerTypeCharacter,
			FromOwnerID:         speaker.ID,
			ToOwnerType:         domain.OwnerTypeNPC,
			ToOwnerID:           targetNPC.ID,
			InventoryID:         strings.TrimSpace(req.ItemID),
			ItemQuery:           strings.TrimSpace(req.ItemQuery),
			Quantity:            qty,
			EventStatus:         domain.ItemEventTransferred,
			SummaryEN:           fmt.Sprintf("Entrusted to %s for errand at %s", targetNPC.DisplayCanonicalName(), errandLoc.Name),
			CausalCharacterID:   speaker.ID,
			SourceMessageID:     req.SourceMessageID,
			StarTimestamp:       tSplit,
			AuthorizationSource: repository.AuthSourcePlayerSelf,
		})
		if txErr != nil {
			return nil, fmt.Errorf("entrust item transfer: %w", txErr)
		}
		transferredItem = &res.Item
	}

	currencyID := strings.TrimSpace(req.CurrencyID)
	if req.EntrustedAmount > 0 || req.RepairCost > 0 {
		if currencyID == "" {
			if cur, cErr := d.economyRepo.GetDefaultCurrency(ctx, worldID); cErr == nil && cur != nil {
				currencyID = cur.ID
			}
		}
	}
	if req.EntrustedAmount > 0 && currencyID != "" {
		if _, cErr := d.economyRepo.TransferCurrencyACID(ctx, repository.CurrencyTransferRequest{
			WorldID:             worldID,
			FromOwnerType:       domain.OwnerTypeCharacter,
			FromOwnerID:         speaker.ID,
			ToOwnerType:         domain.OwnerTypeNPC,
			ToOwnerID:           targetNPC.ID,
			CurrencyID:          currencyID,
			AmountBaseUnits:     req.EntrustedAmount,
			StarTimestamp:       tSplit,
			AuthorizationSource: repository.AuthSourcePlayerSelf,
		}); cErr != nil {
			return nil, fmt.Errorf("entrust coin transfer: %w", cErr)
		}
	}

	itemID := ""
	itemName := ""
	if transferredItem != nil {
		itemID = transferredItem.ID
		itemName = fallbackStr(transferredItem.CanonicalName, transferredItem.TemplateCode)
	}
	payload := map[string]any{
		"presence_status":               ErrandPresenceStatus,
		"owner_character_id":            speaker.ID,
		"errand_type":                   fallbackStr(req.ErrandType, "repair"),
		"errand_location_id":            errandLoc.ID,
		"errand_location":               errandLoc.Name,
		"errand_location_translations":  errandLoc.Translations,
		"reunion_location_id":           reunionLoc.ID,
		"reunion_location":              reunionLoc.Name,
		"reunion_location_translations": reunionLoc.Translations,
		"t_split":                       tSplit,
		"t_arrive_errand":               tArrive,
		"t_leave_errand":                tLeave,
		"t_reunion":                     tReunion,
		"t_timeout":                     tTimeout,
		"item_id":                       itemID,
		"item_name":                     itemName,
		"entrusted_amount":              req.EntrustedAmount,
		"currency_id":                   currencyID,
		"repair_cost":                   req.RepairCost,
		"companion_tier":                targetNPC.CompanionTier,
		"companion_purpose":             targetNPC.CompanionPurpose,
		"settled":                       false,
		"timeout_resolved":              false,
	}

	var stPtr *domain.StarTime
	if rc.Scene.StarTime != nil {
		norm := rc.Scene.StarTime.Normalize()
		stPtr = &norm
	}
	if _, eErr := d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                worldID,
		EntityType:             domain.EntityTypeNPC,
		EntityID:               targetNPC.ID,
		TargetStatus:           domain.EntityStatusAbsent,
		StatePayload:           payload,
		SummaryEN:              fmt.Sprintf("%s set out for %s on an errand (reunion at %s)", targetNPC.DisplayCanonicalName(), errandLoc.Name, reunionLoc.Name),
		EffectiveStarTime:      stPtr,
		EffectiveStarTimestamp: tSplit,
		CausalCharacterID:      speaker.ID,
		SourceMessageID:        req.SourceMessageID,
	}); eErr != nil {
		return nil, fmt.Errorf("record errand timeline state: %w", eErr)
	}

	if targetIdx >= 0 {
		rc.NPCs[targetIdx].IsActive = false
		rc.NPCs[targetIdx].IsEngaged = false
		rc.NPCs[targetIdx].SceneTier = domain.NPCSceneTierErrand
		rc.NPCs[targetIdx].Errand = &domain.NPCErrandView{
			Status:                      domain.ErrandStatusTravelingToErrand,
			ErrandLocation:              errandLoc.Name,
			ErrandLocationTranslations:  errandLoc.Translations,
			ReunionLocation:             reunionLoc.Name,
			ReunionLocationTranslations: reunionLoc.Translations,
		}
	}

	return &ErrandDispatchResult{
		NPCID:           targetNPC.ID,
		OwnerCharID:     speaker.ID,
		TSplit:          tSplit,
		TArriveErrand:   tArrive,
		TLeaveErrand:    tLeave,
		TReunion:        tReunion,
		TTimeout:        tTimeout,
		ErrandLocation:  *errandLoc,
		ReunionLocation: *reunionLoc,
		TransferredItem: transferredItem,
		CurrencyID:      currencyID,
		EntrustedAmount: req.EntrustedAmount,
		RepairCost:      req.RepairCost,
	}, nil
}

// ResolveDueCompanionErrands executes lazy repair, timeout fallback, or reunion 6-case settlement
// for any companion NPC whose errand trajectory crossed T_reunion or T_timeout for viewer speaker.
func (d *SceneDirector) ResolveDueCompanionErrands(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) ([]string, bool) {
	if d == nil || rc == nil || speaker == nil || speaker.ID == "" || d.timelineRepo == nil || len(rc.NPCs) == 0 {
		return nil, false
	}
	pack := resolveWorldPackPtr(wp)
	worldID := fallbackStr(rc.WorldID, pack.ID)
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	starTs := rc.Scene.StarTimestamp
	if starTs <= 0 {
		starTs = speaker.CurrentStarTimestamp
	}
	if starTs <= 0 {
		return nil, false
	}

	npcIDs := make([]string, 0, len(rc.NPCs))
	npcIdxByID := make(map[string]int, len(rc.NPCs))
	for i, n := range rc.NPCs {
		npcIDs = append(npcIDs, n.ID)
		npcIdxByID[n.ID] = i
	}
	states, err := d.timelineRepo.ListNPCTimelineStatesAt(ctx, worldID, npcIDs, starTs)
	if err != nil || len(states) == 0 {
		return nil, false
	}

	var factNotes []string
	changed := false
	for npcID, gst := range states {
		proj, ok := ProjectErrandScheduleAt(gst.StatePayload, speaker.ID, rc.Scene.LocationID, rc.Scene.Location, starTs)
		if !ok || (!proj.NeedsReunionResolve && !proj.NeedsTimeoutResolve) {
			continue
		}
		idx, okIdx := npcIdxByID[npcID]
		if !okIdx {
			continue
		}
		npc := &rc.NPCs[idx]

		errandLocID := errandStr(gst.StatePayload, "errand_location_id")
		errandLocName := errandStr(gst.StatePayload, "errand_location")
		reunionLocName := errandStr(gst.StatePayload, "reunion_location")
		itemID := errandStr(gst.StatePayload, "item_id")
		currencyID := errandStr(gst.StatePayload, "currency_id")
		entrustedAmount := errandInt64(gst.StatePayload, "entrusted_amount")
		repairCost := errandInt64(gst.StatePayload, "repair_cost")

		shopRuined := false
		if errandLocID != "" && proj.TLeaveErrand > 0 {
			if shopSt, sErr := d.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocation, errandLocID, proj.TLeaveErrand); sErr == nil && shopSt != nil {
				if strings.EqualFold(shopSt.Status, domain.EntityStatusRuins) || strings.EqualFold(shopSt.Status, "destroyed") {
					shopRuined = true
				}
			}
		}

		var rel *domain.NPCPlayerRelationship
		if d.relRepo != nil {
			rel, _ = d.relRepo.GetRelationshipByTarget(ctx, worldID, npc.ID, domain.RelTargetCharacter, speaker.ID)
		}
		aff, trust := 0, 0
		if rel != nil {
			aff, trust = rel.Affinity, rel.Trust
		}
		eff := ComputeEffectivePersonality(npc.PersonalityProfile, aff, trust)

		var npcWalletBal int64
		if d.economyRepo != nil && currencyID != "" {
			if w, wErr := d.economyRepo.GetWallet(ctx, worldID, domain.OwnerTypeNPC, npc.ID, currencyID); wErr == nil && w != nil {
				npcWalletBal = w.Balance
			}
		}
		// Compute NPC wallet balance BEFORE counting player's temporary entrustedAmount
		npcOwnBal := npcWalletBal - entrustedAmount
		if npcOwnBal < 0 {
			npcOwnBal = 0
		}

		decision := ComputeErrandFinancialSettlement(eff, aff, entrustedAmount, repairCost, npcOwnBal, shopRuined)

		// Perform lazy shop repair if applicable (for BOTH timely reunion and post-leave timeout)
		if decision.PerformRepair && itemID != "" && d.economyRepo != nil && starTs >= proj.TLeaveErrand {
			if curItem, iErr := d.economyRepo.GetInventoryItemByID(ctx, worldID, itemID); iErr == nil && curItem != nil && curItem.TerminatedStarTimestamp == nil {
				newScore := curItem.ConditionScore + 40
				if newScore > 100 || newScore <= curItem.ConditionScore {
					newScore = 100
				}
				repairTs := proj.TLeaveErrand
				if repairTs <= 0 || repairTs > starTs {
					repairTs = starTs
				}
				_, _ = d.economyRepo.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
					WorldID:                worldID,
					InventoryID:            itemID,
					NewItemStatus:          domain.ItemStatusMaintained,
					NewConditionScore:      newScore,
					EvaluatedStarTimestamp: repairTs,
					EventStatus:            domain.ItemEventMaintained,
					StatePayload: map[string]any{
						"errand_location_id": errandLocID,
						"errand_location":    errandLocName,
						"repaired_by_npc":    npc.ID,
					},
					SummaryEN:         fmt.Sprintf("%s had the item serviced/repaired at %s.", npc.DisplayCanonicalName(), errandLocName),
					CausalCharacterID: speaker.ID,
				})
			}
		}

		// Execute currency transfers
		if d.economyRepo != nil && currencyID != "" {
			if decision.ShopPaymentFromNPC > 0 && errandLocID != "" {
				_, _ = d.economyRepo.TransferCurrencyACID(ctx, repository.CurrencyTransferRequest{
					WorldID:             worldID,
					FromOwnerType:       domain.OwnerTypeNPC,
					FromOwnerID:         npc.ID,
					ToOwnerType:         domain.OwnerTypeLocation,
					ToOwnerID:           errandLocID,
					CurrencyID:          currencyID,
					AmountBaseUnits:     decision.ShopPaymentFromNPC,
					StarTimestamp:       minInt64(starTs, maxInt64Val(proj.TLeaveErrand, starTs)),
					AuthorizationSource: repository.AuthSourceNPCIntent,
				})
			}
			// Case 6': Spend leftover change on a small treat/gift at the errand/reunion venue
			if proj.NeedsReunionResolve && decision.GiftTreatSpent > 0 {
				treatDestID := fallbackStr(errandLocID, rc.Scene.LocationID)
				if treatDestID != "" {
					_, _ = d.economyRepo.TransferCurrencyACID(ctx, repository.CurrencyTransferRequest{
						WorldID:             worldID,
						FromOwnerType:       domain.OwnerTypeNPC,
						FromOwnerID:         npc.ID,
						ToOwnerType:         domain.OwnerTypeLocation,
						ToOwnerID:           treatDestID,
						CurrencyID:          currencyID,
						AmountBaseUnits:     decision.GiftTreatSpent,
						StarTimestamp:       starTs,
						AuthorizationSource: repository.AuthSourceNPCIntent,
					})
				}
			}
			// Refund leftover/returned coin on timely reunion (kept by NPC on timeout until player finds them)
			if proj.NeedsReunionResolve && decision.RefundToPlayer > 0 {
				_, _ = d.economyRepo.TransferCurrencyACID(ctx, repository.CurrencyTransferRequest{
					WorldID:             worldID,
					FromOwnerType:       domain.OwnerTypeNPC,
					FromOwnerID:         npc.ID,
					ToOwnerType:         domain.OwnerTypeCharacter,
					ToOwnerID:           speaker.ID,
					CurrencyID:          currencyID,
					AmountBaseUnits:     decision.RefundToPlayer,
					StarTimestamp:       starTs,
					AuthorizationSource: repository.AuthSourceNPCIntent,
				})
			}
		}

		// Transfer item back to player ONLY on timely reunion (timeout retains item in NPC inventory!)
		if proj.NeedsReunionResolve && itemID != "" && d.economyRepo != nil {
			_, _ = d.economyRepo.TransferItemACID(ctx, repository.ItemTransferRequest{
				WorldID:             worldID,
				FromOwnerType:       domain.OwnerTypeNPC,
				FromOwnerID:         npc.ID,
				ToOwnerType:         domain.OwnerTypeCharacter,
				ToOwnerID:           speaker.ID,
				InventoryID:         itemID,
				Quantity:            1,
				EventStatus:         domain.ItemEventTransferred,
				SummaryEN:           fmt.Sprintf("%s returned the item upon reunion at %s.", npc.DisplayCanonicalName(), reunionLocName),
				CausalCharacterID:   speaker.ID,
				StarTimestamp:       starTs,
				AuthorizationSource: repository.AuthSourceNPCIntent,
			})
		}

		// Record debt / hook / covert private memory in npcs/relationships
		if d.relRepo != nil && (decision.PendingDebtDelta != 0 || decision.SecretFavorHook != "" || decision.InternalThought != "") {
			var hookPtr *string
			if decision.SecretFavorHook != "" {
				h := decision.SecretFavorHook
				hookPtr = &h
			}
			_, _ = d.relRepo.ApplyRelationshipEvaluation(ctx, repository.RelationshipEvaluationUpdate{
				WorldID:               worldID,
				NPCID:                 npc.ID,
				TargetType:            domain.RelTargetCharacter,
				TargetID:              speaker.ID,
				PendingDebtDelta:      decision.PendingDebtDelta,
				PendingDebtCurrencyID: currencyID,
				PendingHook:           hookPtr,
				Thought:               decision.InternalThought,
				StarTimestamp:         starTs,
			})
		}

		// Record timeline state closing the errand trajectory
		newPayload := clonePayloadMap(gst.StatePayload)
		newPayload["settled"] = proj.NeedsReunionResolve
		newPayload["timeout_resolved"] = proj.NeedsTimeoutResolve
		newPayload["settlement_outcome"] = decision.Outcome
		newPayload["shop_ruined"] = shopRuined

		stPtr := rc.Scene.StarTime
		if proj.NeedsTimeoutResolve {
			newPayload["presence_status"] = fallbackStr(npc.Mobility, domain.NPCMobilityAnchored)
			newPayload["location"] = fallbackStr(npc.HomeLocation, errandLocName)
			newPayload["timeout_card_location"] = rc.Scene.Location
			_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
				WorldID:                worldID,
				EntityType:             domain.EntityTypeNPC,
				EntityID:               npc.ID,
				TargetStatus:           "present",
				StatePayload:           newPayload,
				SummaryEN:              fmt.Sprintf("%s waited 3 hours past reunion at %s before returning to routine (still holding entrusted items).", npc.DisplayCanonicalName(), reunionLocName),
				EffectiveStarTime:      stPtr,
				EffectiveStarTimestamp: starTs,
				CausalCharacterID:      speaker.ID,
			})
			npc.Mobility = domain.NPCMobilityAnchored
			npc.IsActive = false
			npc.IsEngaged = false
			if proj.ErrandView != nil {
				ev := *proj.ErrandView
				ev.Status = domain.ErrandStatusTimedOut
				npc.Errand = &ev
				npc.SceneTier = domain.NPCSceneTierErrand
			} else {
				npc.Errand = &domain.NPCErrandView{
					Status:          domain.ErrandStatusTimedOut,
					ErrandLocation:  errandLocName,
					ReunionLocation: reunionLocName,
				}
				npc.SceneTier = domain.NPCSceneTierErrand
			}
			factNotes = append(factNotes, fmt.Sprintf("Errand Timeout Notice: %s waited past the 3-hour window at %s and returned to %s while still safeguarding the entrusted item/coins.", npc.DisplayCanonicalName(), reunionLocName, fallbackStr(npc.HomeLocation, errandLocName)))
		} else {
			newPayload["presence_status"] = domain.NPCMobilityCompanion
			newPayload["companion_character_id"] = speaker.ID
			newPayload["location"] = rc.Scene.Location
			_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
				WorldID:                worldID,
				EntityType:             domain.EntityTypeNPC,
				EntityID:               npc.ID,
				TargetStatus:           "present",
				StatePayload:           newPayload,
				SummaryEN:              fmt.Sprintf("%s reunited with traveler at %s (%s).", npc.DisplayCanonicalName(), reunionLocName, decision.Outcome),
				EffectiveStarTime:      stPtr,
				EffectiveStarTimestamp: starTs,
				CausalCharacterID:      speaker.ID,
			})
			npc.ClearDepartureState()
			npc.Mobility = domain.NPCMobilityCompanion
			npc.IsActive = true
			npc.IsEngaged = true
			npc.EngagedOrder = nextNPCEngagedOrder()
			npc.Location = rc.Scene.Location
			npc.Errand = nil
			npc.SceneTier = domain.NPCSceneTierFocus
			factNotes = append(factNotes, fmt.Sprintf("%s has returned from %s and reunited here with you. %s", npc.DisplayCanonicalName(), errandLocName, decision.FactNote))
		}
		if d.roomNPCRepo != nil {
			if err := d.roomNPCRepo.UpsertRoomNPC(ctx, rc.RoomID, *npc); err != nil && d.logger != nil {
				d.logger.Error("director.upsert_room_npc_failed",
					"context", "errand_reunion",
					"room_id", rc.RoomID,
					"npc_id", npc.ID,
					"error", err.Error(),
				)
			}
		}
		changed = true
	}
	return factNotes, changed
}

func clonePayloadMap(src map[string]any) map[string]any {
	out := make(map[string]any, len(src)+4)
	for k, v := range src {
		out[k] = v
	}
	return out
}

func errandStr(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

func errandInt64(m map[string]any, key string) int64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case int64:
		return t
	case int:
		return int64(t)
	case float64:
		return int64(t)
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return n
		}
	}
	return 0
}

func errandTranslations(m map[string]any, key string) map[string]string {
	v, ok := m[key]
	if !ok || v == nil {
		return nil
	}
	switch t := v.(type) {
	case map[string]string:
		if len(t) == 0 {
			return nil
		}
		cp := make(map[string]string, len(t))
		for k, val := range t {
			cp[k] = val
		}
		return cp
	case map[string]any:
		if len(t) == 0 {
			return nil
		}
		cp := make(map[string]string, len(t))
		for k, val := range t {
			if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
				cp[k] = s
			}
		}
		return cp
	}
	return nil
}

func matchLocIDOrName(curID, curName, targetID, targetName string) bool {
	if targetID != "" && curID != "" && curID == targetID {
		return true
	}
	if targetName != "" && curName != "" && LocationsMatch(curName, targetName) {
		return true
	}
	return false
}

func maxInt64Val(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

var (
	reErrandCoinHint        = regexp.MustCompile(`(?i)(\d+)\s*(?:枚|個|塊)?\s*(銅幣|銀幣|金幣|copper|silver|gold|coins?)`)
	reErrandDestPattern     = regexp.MustCompile(`(?:去|前往|跑一趟|送到)\s*([\p{Han}A-Za-z0-9・]{2,14}(?:鋪|店|坊|行|攤|堂|館|市場|市集|碼頭|神殿))`)
	reErrandDestEnglish     = regexp.MustCompile(`(?i)\b(?:to|at)\s+(?:the\s+)?([a-z][a-z\s]{1,24}(?:smithy|forge|blacksmith|market|shop|tavern|inn|guild|temple))\b`)
	reErrandReunionPattern  = regexp.MustCompile(`(?:在|於|到|去)\s*([\p{Han}A-Za-z0-9・]{2,14}(?:酒館|旅店|旅館|客棧|廣場|碼頭|市場|市集|神殿|鋪|店|堂|館))\s*(?:等你|會合|匯合|碰面|見面)`)
	reErrandReunionEnglish  = regexp.MustCompile(`(?i)\bmeet\s+(?:me\s+)?(?:back\s+)?(?:at|in)\s+(?:the\s+)?([a-z][a-z\s]{1,24}(?:tavern|inn|square|dock|harbor|market|smithy|temple))\b`)
)

// MaybeDispatchCompanionErrandFromMessage detects an explicit player instruction sending an addressed
// companion off on an errand to another named location with an item and/or coins, and dispatches
// the 3D trajectory atomically in Layer 1.
func (d *SceneDirector) MaybeDispatchCompanionErrandFromMessage(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	content, canonicalContent string,
	wp *domain.WorldPack,
) (string, bool) {
	if d == nil || rc == nil || speaker == nil || speaker.ID == "" || d.timelineRepo == nil || d.economyRepo == nil {
		return "", false
	}
	combined := strings.TrimSpace(content + " " + canonicalContent)
	if combined == "" {
		return "", false
	}
	lower := strings.ToLower(combined)

	hasErrandCue := false
	for _, kw := range []string{"幫我", "拿去修", "去修", "跑腿", "去買", "去送", "先去", "等你", "匯合", "go repair", "take this", "on an errand", "meet me back"} {
		if strings.Contains(lower, kw) {
			hasErrandCue = true
			break
		}
	}
	if !hasErrandCue {
		return "", false
	}

	destName := ""
	if m := reErrandDestPattern.FindStringSubmatch(combined); len(m) > 1 {
		destName = strings.TrimSpace(m[1])
	} else if m := reErrandDestEnglish.FindStringSubmatch(combined); len(m) > 1 {
		destName = strings.TrimSpace(m[1])
	}
	if destName == "" || LocationsMatch(destName, rc.Scene.Location) {
		return "", false
	}

	pack := resolveWorldPackPtr(wp)
	var candidate *domain.NPC
	for i := range rc.NPCs {
		n := &rc.NPCs[i]
		if !n.IsPresentInScene() || !n.CanSpeakDialogue() || n.Errand != nil {
			continue
		}
		if isNPCAddressedInMessageWithWorld(*n, content, &pack) || (canonicalContent != "" && isNPCAddressedInMessageWithWorld(*n, canonicalContent, &pack)) {
			candidate = n
			break
		}
		if candidate == nil && n.EffectiveMobility() == domain.NPCMobilityCompanion {
			candidate = n
		}
	}
	if candidate == nil {
		return "", false
	}

	var entrustedAmount int64
	if m := reErrandCoinHint.FindStringSubmatch(combined); len(m) > 2 {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil && n > 0 {
			unit := strings.ToLower(strings.TrimSpace(m[2]))
			switch unit {
			case "銀幣", "silver":
				entrustedAmount = n * 100
			case "金幣", "gold":
				entrustedAmount = n * 10000
			default:
				entrustedAmount = n
			}
		}
	}
	var itemID, itemName, itemTemplateCode string
	var itemCondition int
	worldID := fallbackStr(rc.WorldID, pack.ID)
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if inv, err := d.economyRepo.ListInventories(ctx, worldID, domain.OwnerTypeCharacter, speaker.ID); err == nil {
		for _, it := range inv {
			if it.Quantity <= 0 || it.TerminatedStarTimestamp != nil {
				continue
			}
			cn := strings.ToLower(strings.TrimSpace(it.CanonicalName))
			on := strings.ToLower(strings.TrimSpace(it.OriginalName))
			if (cn != "" && strings.Contains(lower, cn)) || (on != "" && strings.Contains(lower, on)) {
				itemID = it.ID
				itemName = fallbackStr(it.CanonicalName, it.TemplateCode)
				itemTemplateCode = it.TemplateCode
				itemCondition = it.ConditionScore
				break
			}
		}
	}
	if entrustedAmount == 0 && itemID == "" {
		return "", false
	}

	reunionName := rc.Scene.Location
	if m := reErrandReunionPattern.FindStringSubmatch(combined); len(m) > 1 {
		if cand := strings.TrimSpace(m[1]); cand != "" && !LocationsMatch(cand, destName) {
			reunionName = cand
		}
	} else if m := reErrandReunionEnglish.FindStringSubmatch(combined); len(m) > 1 {
		if cand := strings.TrimSpace(m[1]); cand != "" && !LocationsMatch(cand, destName) {
			reunionName = cand
		}
	}

	var repairCost int64
	if itemID != "" {
		var baseVal int64
		if itemTemplateCode != "" {
			if tpl, tErr := d.economyRepo.GetItemTemplateByCode(ctx, worldID, itemTemplateCode); tErr == nil && tpl != nil && tpl.BaseValue > 0 {
				baseVal = tpl.BaseValue
			}
		}
		repairCost = pack.EstimateRepairCostCopper(baseVal, itemCondition)
	}

	res, err := d.DispatchCompanionErrand(ctx, rc, speaker, candidate.ID, ErrandDispatchRequest{
		ErrandLocationName:  destName,
		ReunionLocationName: reunionName,
		ItemID:              itemID,
		Quantity:            1,
		EntrustedAmount:     entrustedAmount,
		RepairCost:          repairCost,
	}, &pack)
	if err != nil {
		return "", false
	}
	itemDesc := "the errand pouch"
	if itemName != "" {
		itemDesc = itemName
	}
	return fmt.Sprintf(
		"Layer 1 Errand Dispatched: %s took %s (%d coin entrusted) and set out toward %s; reunion planned at %s. Narrate their departure naturally without immediately completing the errand.",
		candidate.DisplayCanonicalName(), itemDesc, res.EntrustedAmount, res.ErrandLocation.Name, res.ReunionLocation.Name,
	), true
}
