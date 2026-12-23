package repository

import (
	"fmt"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func buildItemOwnerRef(ownerType, ownerID string) map[string]any {
	return map[string]any{
		"owner_type": strings.TrimSpace(ownerType),
		"owner_id":   strings.TrimSpace(ownerID),
	}
}

func resolveStarTimePtr(ts int64) *domain.StarTime {
	if ts <= 0 {
		return nil
	}
	st := domain.StarTimeFromTimestamp(ts)
	return &st
}

func buildItemAcquisitionTimelineEntry(item domain.InventoryItem, parentInventoryID string, splitQty int, fromOwnerType, fromOwnerID string) domain.WorldEntityState {
	ts := item.AcquiredStarTimestamp
	payload := map[string]any{
		"to_owner":        buildItemOwnerRef(item.OwnerType, item.OwnerID),
		"quantity":        item.Quantity,
		"item_status":     item.ItemStatus,
		"condition_score": item.ConditionScore,
		"template_code":   item.TemplateCode,
		"canonical_name":  item.CanonicalName,
	}
	if fromOwnerID != "" {
		payload["from_owner"] = buildItemOwnerRef(fromOwnerType, fromOwnerID)
	}
	if parentInventoryID != "" {
		payload["parent_inventory_id"] = parentInventoryID
		payload["split_quantity"] = splitQty
		payload["source_items"] = []map[string]any{
			{"inventory_id": parentInventoryID, "quantity": splitQty},
		}
	}
	if item.OwnerType == domain.OwnerTypeLocation {
		payload["location_id"] = item.OwnerID
		if item.PlacementState != "" {
			payload["placement_state"] = item.PlacementState
		}
		if item.PlacementNote != "" {
			payload["placement_note"] = item.PlacementNote
		}
	}

	nameEN := fallbackItemLabel(item.CanonicalName, item.TemplateCode)
	summaryEN := fmt.Sprintf("%s was acquired.", nameEN)
	summaryZH := fmt.Sprintf("取得「%s」。", fallbackItemLabel(item.Translations["zh-TW"], nameEN))
	if parentInventoryID != "" {
		summaryEN = fmt.Sprintf("A batch of %d %s was split off and acquired.", splitQty, nameEN)
		summaryZH = fmt.Sprintf("拆分取得 %d 份「%s」。", splitQty, fallbackItemLabel(item.Translations["zh-TW"], nameEN))
	}

	return domain.WorldEntityState{
		ID:                     domain.NewULID(),
		WorldID:                fallbackStrRepo(item.WorldID, domain.DefaultWorldID),
		EntityType:             domain.EntityTypeItem,
		EntityID:               item.ID,
		Status:                 domain.ItemEventAcquired,
		PrerequisiteStatus:     "",
		StatePayload:           payload,
		SummaryEN:              summaryEN,
		SummaryOriginal:        summaryZH,
		SummaryTranslations:    map[string]string{"en": summaryEN, "zh-TW": summaryZH},
		SourceLocale:           domain.DefaultLocale,
		EffectiveStarTime:      resolveStarTimePtr(ts),
		EffectiveStarTimestamp: ts,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	}
}

func buildItemTransferTimelineEntry(item domain.InventoryItem, req ItemTransferRequest, qty int, pastStatus string) domain.WorldEntityState {
	status := strings.TrimSpace(req.EventStatus)
	if status == "" {
		switch {
		case req.ToOwnerType == domain.OwnerTypeLocation:
			if req.PlacementState == "" || req.PlacementState == domain.PlacementOnGround {
				status = domain.ItemEventDropped
			} else {
				status = domain.ItemEventPlaced
			}
		case req.FromOwnerType == domain.OwnerTypeLocation && req.ToOwnerType == domain.OwnerTypeCharacter:
			status = domain.ItemEventPickedUp
		case req.FromOwnerType == domain.OwnerTypeLocation && req.ToOwnerType == domain.OwnerTypeNPC && req.AuthorizationSource == AuthSourceNPCIntent:
			status = domain.ItemEventStolen
		default:
			status = domain.ItemEventTransferred
		}
	}

	payload := map[string]any{
		"from_owner":      buildItemOwnerRef(req.FromOwnerType, req.FromOwnerID),
		"to_owner":        buildItemOwnerRef(req.ToOwnerType, req.ToOwnerID),
		"quantity":        qty,
		"item_status":     item.ItemStatus,
		"condition_score": item.ConditionScore,
		"template_code":   item.TemplateCode,
		"canonical_name":  item.CanonicalName,
	}
	if req.ToOwnerType == domain.OwnerTypeLocation {
		locID := fallbackStrRepo(req.LocationID, req.ToOwnerID)
		payload["location_id"] = locID
		if req.LocationName != "" {
			payload["location_name"] = req.LocationName
		}
		payload["placement_state"] = fallbackStrRepo(item.PlacementState, domain.PlacementOnGround)
		if item.PlacementNote != "" {
			payload["placement_note"] = item.PlacementNote
		}
	} else if req.FromOwnerType == domain.OwnerTypeLocation {
		locID := fallbackStrRepo(req.LocationID, req.FromOwnerID)
		payload["location_id"] = locID
		if req.LocationName != "" {
			payload["location_name"] = req.LocationName
		}
	}

	nameEN := fallbackItemLabel(item.CanonicalName, item.TemplateCode)
	nameZH := fallbackItemLabel(item.Translations["zh-TW"], nameEN)
	summaryEN := strings.TrimSpace(req.SummaryEN)
	summaryOrig := strings.TrimSpace(req.SummaryOriginal)
	if summaryEN == "" {
		switch status {
		case domain.ItemEventDropped:
			summaryEN = fmt.Sprintf("%s was dropped on the ground.", nameEN)
		case domain.ItemEventPlaced:
			summaryEN = fmt.Sprintf("%s was placed (%s).", nameEN, fallbackStrRepo(item.PlacementState, domain.PlacementOnSurface))
		case domain.ItemEventPickedUp:
			summaryEN = fmt.Sprintf("%s was picked back up.", nameEN)
		case domain.ItemEventStolen:
			summaryEN = fmt.Sprintf("%s was snatched by an opportunistic thief.", nameEN)
		default:
			summaryEN = fmt.Sprintf("%s changed hands.", nameEN)
		}
	}
	if summaryOrig == "" {
		switch status {
		case domain.ItemEventDropped:
			summaryOrig = fmt.Sprintf("「%s」被遺落在地上。", nameZH)
		case domain.ItemEventPlaced:
			summaryOrig = fmt.Sprintf("「%s」被放置在現場。", nameZH)
		case domain.ItemEventPickedUp:
			summaryOrig = fmt.Sprintf("「%s」被重新拾起。", nameZH)
		case domain.ItemEventStolen:
			summaryOrig = fmt.Sprintf("「%s」被暗處伸出的手奪走。", nameZH)
		default:
			summaryOrig = fmt.Sprintf("「%s」易主轉交。", nameZH)
		}
	}

	sumTrans := map[string]string{
		"en":    summaryEN,
		"zh-TW": summaryOrig,
	}
	for k, v := range req.SummaryTranslations {
		if strings.TrimSpace(v) != "" {
			sumTrans[k] = v
		}
	}

	return domain.WorldEntityState{
		ID:                     domain.NewULID(),
		WorldID:                fallbackStrRepo(req.WorldID, domain.DefaultWorldID),
		EntityType:             domain.EntityTypeItem,
		EntityID:               item.ID,
		Status:                 status,
		PrerequisiteStatus:     pastStatus,
		StatePayload:           payload,
		SummaryEN:              summaryEN,
		SummaryOriginal:        summaryOrig,
		SummaryTranslations:    sumTrans,
		SourceLocale:           fallbackStrRepo(req.SourceLocale, domain.DefaultLocale),
		EffectiveStarTime:      resolveStarTimePtr(req.StarTimestamp),
		EffectiveStarTimestamp: req.StarTimestamp,
		CausalCharacterID:      req.CausalCharacterID,
		SourceMessageID:        req.SourceMessageID,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	}
}

func buildItemSplitOutTimelineEntry(parent domain.InventoryItem, child domain.InventoryItem, req ItemTransferRequest, splitQty int, pastStatus string) domain.WorldEntityState {
	nameEN := fallbackItemLabel(parent.CanonicalName, parent.TemplateCode)
	nameZH := fallbackItemLabel(parent.Translations["zh-TW"], nameEN)
	summaryEN := fmt.Sprintf("%d x %s split out from batch (remaining: %d).", splitQty, nameEN, parent.Quantity)
	summaryZH := fmt.Sprintf("從批次中拆分出 %d 份「%s」（原批剩餘 %d）。", splitQty, nameZH, parent.Quantity)
	return domain.WorldEntityState{
		ID:                 domain.NewULID(),
		WorldID:            fallbackStrRepo(req.WorldID, domain.DefaultWorldID),
		EntityType:         domain.EntityTypeItem,
		EntityID:           parent.ID,
		Status:             domain.ItemEventSplitOut,
		PrerequisiteStatus: pastStatus,
		StatePayload: map[string]any{
			"split_quantity":     splitQty,
			"remaining_quantity": parent.Quantity,
			"child_inventory_id": child.ID,
			"from_owner":         buildItemOwnerRef(req.FromOwnerType, req.FromOwnerID),
			"to_owner":           buildItemOwnerRef(req.ToOwnerType, req.ToOwnerID),
		},
		SummaryEN:              summaryEN,
		SummaryOriginal:        summaryZH,
		SummaryTranslations:    map[string]string{"en": summaryEN, "zh-TW": summaryZH},
		SourceLocale:           domain.DefaultLocale,
		EffectiveStarTime:      resolveStarTimePtr(req.StarTimestamp),
		EffectiveStarTimestamp: req.StarTimestamp,
		CausalCharacterID:      req.CausalCharacterID,
		SourceMessageID:        req.SourceMessageID,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	}
}

func buildItemUseTimelineEntry(item domain.InventoryItem, req ItemUseRequest, consumed bool, qtyUsed int) domain.WorldEntityState {
	status := domain.ItemEventUsed
	if consumed {
		status = domain.ItemEventConsumed
	}
	nameEN := fallbackItemLabel(item.CanonicalName, item.TemplateCode)
	nameZH := fallbackItemLabel(item.Translations["zh-TW"], nameEN)
	summaryEN := fmt.Sprintf("%s was used (%s).", nameEN, item.ItemStatus)
	summaryZH := fmt.Sprintf("使用了「%s」。", nameZH)
	if consumed {
		summaryEN = fmt.Sprintf("%d x %s consumed (remaining: %d).", qtyUsed, nameEN, item.Quantity)
		summaryZH = fmt.Sprintf("消耗了 %d 份「%s」（剩餘 %d）。", qtyUsed, nameZH, item.Quantity)
	}
	return domain.WorldEntityState{
		ID:         domain.NewULID(),
		WorldID:    fallbackStrRepo(req.WorldID, domain.DefaultWorldID),
		EntityType: domain.EntityTypeItem,
		EntityID:   item.ID,
		Status:     status,
		StatePayload: map[string]any{
			"owner":              buildItemOwnerRef(req.OwnerType, req.OwnerID),
			"consumed":           consumed,
			"used_quantity":      qtyUsed,
			"remaining_quantity": item.Quantity,
			"item_status":        item.ItemStatus,
			"condition_score":    item.ConditionScore,
		},
		SummaryEN:              summaryEN,
		SummaryOriginal:        summaryZH,
		SummaryTranslations:    map[string]string{"en": summaryEN, "zh-TW": summaryZH},
		SourceLocale:           domain.DefaultLocale,
		EffectiveStarTime:      resolveStarTimePtr(req.StarTimestamp),
		EffectiveStarTimestamp: req.StarTimestamp,
		CausalCharacterID:      req.CausalCharacterID,
		SourceMessageID:        req.SourceMessageID,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	}
}

func checkItemFutureCausality(existingStates []domain.WorldEntityState, item domain.InventoryItem, targetStatus string, starTs int64) *ItemCausalityError {
	if item.TerminatedStarTimestamp != nil && *item.TerminatedStarTimestamp > 0 {
		if starTs == 0 || starTs >= *item.TerminatedStarTimestamp {
			return &ItemCausalityError{
				InventoryID:    item.ID,
				ItemName:       fallbackItemLabel(item.CanonicalName, item.TemplateCode),
				ConflictStatus: fallbackStrRepo(item.ItemStatus, domain.ItemEventMelted),
				ConflictStarTs: *item.TerminatedStarTimestamp,
			}
		}
	}
	if starTs <= 0 || len(existingStates) == 0 {
		return nil
	}
	var past *domain.WorldEntityState
	var future []domain.WorldEntityState
	for i := range existingStates {
		st := existingStates[i]
		if st.EffectiveStarTimestamp <= starTs {
			cp := st
			past = &cp
		} else {
			future = append(future, st)
		}
	}
	if past != nil && isTerminalItemStatus(past.Status) {
		return &ItemCausalityError{
			InventoryID:    item.ID,
			ItemName:       fallbackItemLabel(item.CanonicalName, item.TemplateCode),
			ConflictStatus: past.Status,
			ConflictStarTs: past.EffectiveStarTimestamp,
		}
	}
	if len(future) > 0 {
		res := EvaluateBidirectionalTransition(past, future, EntityStateTransitionRequest{
			WorldID:                item.WorldID,
			EntityType:             domain.EntityTypeItem,
			EntityID:               item.ID,
			TargetStatus:           targetStatus,
			EffectiveStarTimestamp: starTs,
		})
		if !res.Approved && res.CausalityIntervention && res.ConflictingFutureState != nil {
			return &ItemCausalityError{
				InventoryID:    item.ID,
				ItemName:       fallbackItemLabel(item.CanonicalName, item.TemplateCode),
				ConflictStatus: res.ConflictingFutureState.Status,
				ConflictStarTs: res.ConflictingFutureState.EffectiveStarTimestamp,
			}
		}
	}
	return nil
}

func isLocationMatch(ownerID, locationID, locationName, canonicalName string) bool {
	oid := strings.TrimSpace(ownerID)
	if oid == "" {
		return false
	}
	if locationID != "" && strings.EqualFold(oid, strings.TrimSpace(locationID)) {
		return true
	}
	if locationName != "" && strings.EqualFold(oid, strings.TrimSpace(locationName)) {
		return true
	}
	if canonicalName != "" && strings.EqualFold(oid, strings.TrimSpace(canonicalName)) {
		return true
	}
	return false
}

func extractOwnerFromPayload(payload map[string]any, key string) (ownerType, ownerID string) {
	if payload == nil {
		return "", ""
	}
	raw, ok := payload[key].(map[string]any)
	if !ok || raw == nil {
		return "", ""
	}
	if v, ok := raw["owner_type"].(string); ok {
		ownerType = strings.TrimSpace(v)
	}
	if v, ok := raw["owner_id"].(string); ok {
		ownerID = strings.TrimSpace(v)
	}
	return ownerType, ownerID
}

func payloadString(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	if v, ok := payload[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

// resolveLocationObjectAtFromTimeline projects whether an item was visibly present at locationID
// at Star Calendar timestamp asOfStarTs (enforcing <= T isolation and hiding hidden/terminated items).
func resolveLocationObjectAtFromTimeline(
	inv domain.InventoryItem,
	states []domain.WorldEntityState,
	locationID, locationName, canonicalName string,
	asOfStarTs int64,
) (domain.VisibleLocationObject, bool) {
	name := inv.CanonicalName
	if name == "" {
		name = inv.OriginalName
	}

	if asOfStarTs <= 0 || len(states) == 0 {
		if inv.OwnerType != domain.OwnerTypeLocation {
			return domain.VisibleLocationObject{}, false
		}
		itemStatus := inv.ItemStatus
		if asOfStarTs <= 0 {
			if inv.Quantity <= 0 || inv.TerminatedStarTimestamp != nil {
				return domain.VisibleLocationObject{}, false
			}
		} else if inv.TerminatedStarTimestamp != nil {
			if asOfStarTs >= *inv.TerminatedStarTimestamp {
				return domain.VisibleLocationObject{}, false
			}
			// Before future termination/decay, avoid leaking future "destroyed" status.
			if itemStatus == domain.ItemStatusDestroyed || itemStatus == domain.ItemEventMelted || itemStatus == domain.ItemEventConsumed {
				itemStatus = domain.ItemStatusIntact
			}
		} else if inv.Quantity <= 0 {
			return domain.VisibleLocationObject{}, false
		}
		if !isLocationMatch(inv.OwnerID, locationID, locationName, canonicalName) {
			return domain.VisibleLocationObject{}, false
		}
		if strings.EqualFold(inv.PlacementState, domain.PlacementHidden) {
			return domain.VisibleLocationObject{}, false
		}
		effTs := inv.AcquiredStarTimestamp
		if inv.DroppedAtStarTimestamp != nil && *inv.DroppedAtStarTimestamp > 0 {
			effTs = *inv.DroppedAtStarTimestamp
		}
		if asOfStarTs > 0 && effTs > asOfStarTs {
			return domain.VisibleLocationObject{}, false
		}
		return domain.VisibleLocationObject{
			ID:                     inv.ID,
			EntityType:             domain.EntityTypeItem,
			Name:                   name,
			Translations:           inv.Translations,
			Status:                 itemStatus,
			PlacementState:         inv.PlacementState,
			EffectiveStarTimestamp: effTs,
		}, true
	}

	var latest *domain.WorldEntityState
	for i := range states {
		st := states[i]
		if st.EffectiveStarTimestamp > asOfStarTs {
			continue
		}
		if latest == nil ||
			st.EffectiveStarTimestamp > latest.EffectiveStarTimestamp ||
			(st.EffectiveStarTimestamp == latest.EffectiveStarTimestamp && st.ID > latest.ID) {
			cp := st
			latest = &cp
		}
	}
	if latest == nil {
		return domain.VisibleLocationObject{}, false
	}
	if isTerminalItemStatus(latest.Status) {
		return domain.VisibleLocationObject{}, false
	}

	toType, toID := extractOwnerFromPayload(latest.StatePayload, "to_owner")
	locPayloadID := payloadString(latest.StatePayload, "location_id")
	locPayloadName := payloadString(latest.StatePayload, "location_name")
	placement := payloadString(latest.StatePayload, "placement_state")
	itemStatus := payloadString(latest.StatePayload, "item_status")
	if itemStatus == "" {
		itemStatus = latest.Status
	}

	atThisLocation := false
	switch latest.Status {
	case domain.ItemEventDropped, domain.ItemEventPlaced, domain.ItemEventWeathered, domain.ItemEventRusty, domain.ItemEventSafekeeping:
		if toType == domain.OwnerTypeLocation && isLocationMatch(toID, locationID, locationName, canonicalName) {
			atThisLocation = true
		} else if isLocationMatch(locPayloadID, locationID, locationName, canonicalName) || isLocationMatch(locPayloadName, locationID, locationName, canonicalName) {
			atThisLocation = true
		}
	case domain.ItemEventAcquired:
		if toType == domain.OwnerTypeLocation && isLocationMatch(toID, locationID, locationName, canonicalName) {
			atThisLocation = true
		}
	}

	if !atThisLocation {
		return domain.VisibleLocationObject{}, false
	}
	if strings.EqualFold(placement, domain.PlacementHidden) {
		return domain.VisibleLocationObject{}, false
	}
	return domain.VisibleLocationObject{
		ID:                     inv.ID,
		EntityType:             domain.EntityTypeItem,
		Name:                   name,
		Translations:           inv.Translations,
		Status:                 itemStatus,
		PlacementState:         placement,
		EffectiveStarTimestamp: latest.EffectiveStarTimestamp,
	}, true
}
