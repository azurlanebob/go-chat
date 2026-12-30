package repository

import (
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// IsDestructiveStatus reports whether a status represents damage/destruction of an intact entity.
func IsDestructiveStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.EntityStatusBurning, domain.EntityStatusRuins, domain.EntityStatusDestroyed,
		domain.ItemEventMelted, domain.EntityStatusDead:
		return true
	default:
		return false
	}
}

func isTerminalItemStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.ItemEventMelted, domain.ItemStatusDestroyed, domain.ItemEventConsumed:
		return true
	default:
		return false
	}
}

func payloadStrFromMap(payload map[string]any, key string) string {
	if payload == nil {
		return ""
	}
	v, ok := payload[key]
	if !ok || v == nil {
		return ""
	}
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func payloadInt64(payload map[string]any, key string) int64 {
	if payload == nil {
		return 0
	}
	v, ok := payload[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}

// IsValidEntityStateTransition checks whether transitioning from current to target is causally valid.
func IsValidEntityStateTransition(entityType, current, target string) bool {
	cur := strings.ToLower(strings.TrimSpace(current))
	tgt := strings.ToLower(strings.TrimSpace(target))
	if cur == "" {
		cur = domain.EntityStatusIntact
	}
	if tgt == "" {
		return false
	}
	if entityType == domain.EntityTypeLocationWeather ||
		entityType == domain.EntityTypeLocationTenancy ||
		entityType == domain.EntityTypeMountCooldown ||
		entityType == domain.EntityTypeNPCIdentity ||
		entityType == domain.EntityTypeNPCAppearance ||
		entityType == domain.EntityTypeNPCRelation ||
		entityType == domain.EntityTypeActorTraining ||
		entityType == domain.EntityTypeActorExternalBonus ||
		entityType == domain.EntityTypeActorAppearanceState {
		return true
	}
	if entityType == domain.EntityTypeNPC {
		if cur == domain.EntityStatusDead {
			return false
		}
		if tgt == domain.EntityStatusGoalUpdated || tgt == domain.EntityStatusDead || tgt == domain.EntityStatusAlive ||
			tgt == domain.EntityStatusPresent || tgt == domain.EntityStatusTraveling || tgt == domain.EntityStatusAbsent {
			return true
		}
		return cur != tgt
	}
	if entityType == domain.EntityTypeItem || entityType == domain.EntityTypeObject {
		// Once melted/destroyed/consumed, an item timeline is permanently terminated
		if isTerminalItemStatus(cur) {
			return false
		}
		return true
	}

	switch cur {
	case domain.EntityStatusIntact, domain.EntityStatusRebuilt, domain.EntityStatusActive:
		return tgt == domain.EntityStatusBurning ||
			tgt == domain.EntityStatusRuins ||
			tgt == domain.EntityStatusDestroyed
	case domain.EntityStatusBurning:
		return tgt == domain.EntityStatusRuins ||
			tgt == domain.EntityStatusDestroyed ||
			tgt == domain.EntityStatusRebuilding ||
			tgt == domain.EntityStatusIntact
	case domain.EntityStatusRuins, domain.EntityStatusDestroyed:
		return tgt == domain.EntityStatusRebuilding || tgt == domain.EntityStatusRebuilt
	case domain.EntityStatusRebuilding:
		return tgt == domain.EntityStatusRebuilt ||
			tgt == domain.EntityStatusBurning ||
			tgt == domain.EntityStatusRuins ||
			tgt == domain.EntityStatusDestroyed
	default:
		return cur != tgt
	}
}

func statusesCompatible(actual, required string) bool {
	a := strings.ToLower(strings.TrimSpace(actual))
	r := strings.ToLower(strings.TrimSpace(required))
	if r == "" {
		return true
	}
	if a == r {
		return true
	}
	if (a == domain.EntityStatusRebuilt || a == domain.EntityStatusActive) && r == domain.EntityStatusIntact {
		return true
	}
	if a == domain.EntityStatusIntact && r == domain.EntityStatusRebuilt {
		return true
	}
	if (a == domain.EntityStatusAlive || a == domain.EntityStatusGoalUpdated || a == domain.EntityStatusIntact ||
		a == domain.EntityStatusPresent || a == domain.EntityStatusTraveling || a == domain.EntityStatusAbsent) && r == domain.EntityStatusAlive {
		return true
	}
	return false
}

// EvaluateBidirectionalTransition enforces First-Write-Wins (<= T_B) and future dependency
// protection (> T_B -> causality_intervention) for world_entity_states.
func EvaluateBidirectionalTransition(
	pastState *domain.WorldEntityState,
	futureStates []domain.WorldEntityState,
	req EntityStateTransitionRequest,
) EntityStateTransitionResult {
	currentStatus := domain.EntityStatusIntact
	if req.EntityType == domain.EntityTypeNPC {
		currentStatus = domain.EntityStatusAlive
	}
	if pastState != nil && strings.TrimSpace(pastState.Status) != "" {
		currentStatus = strings.ToLower(strings.TrimSpace(pastState.Status))
	}
	targetStatus := strings.ToLower(strings.TrimSpace(req.TargetStatus))

	// Special handling for location_weather with bounded [effective_star_timestamp, ends_at_star_timestamp]
	if req.EntityType == domain.EntityTypeLocationWeather {
		if pastState != nil {
			endsAt := payloadInt64(pastState.StatePayload, "ends_at_star_timestamp")
			if endsAt <= 0 {
				dur := payloadInt64(pastState.StatePayload, "duration_minutes")
				if dur <= 0 {
					dur = 180
				}
				endsAt = pastState.EffectiveStarTimestamp + dur
			}
			if req.EffectiveStarTimestamp <= endsAt {
				if strings.EqualFold(pastState.Status, targetStatus) {
					return EntityStateTransitionResult{
						Approved:         true,
						NoOp:             true,
						CurrentStatusAtT: currentStatus,
					}
				}
				return EntityStateTransitionResult{
					Approved:              false,
					CausalityIntervention: true,
					CurrentStatusAtT:      currentStatus,
					ConflictingState:      pastState,
				}
			}
		}
		if req.AssertionOnly {
			return EntityStateTransitionResult{
				Approved:         true,
				NoOp:             true,
				CurrentStatusAtT: currentStatus,
			}
		}
		reqEnd := payloadInt64(req.StatePayload, "ends_at_star_timestamp")
		if reqEnd <= req.EffectiveStarTimestamp {
			reqDur := payloadInt64(req.StatePayload, "duration_minutes")
			if reqDur <= 0 {
				reqDur = 180
			}
			reqEnd = req.EffectiveStarTimestamp + reqDur
		}
		for i := range futureStates {
			fs := futureStates[i]
			if fs.EffectiveStarTimestamp <= reqEnd && !strings.EqualFold(fs.Status, targetStatus) {
				conflict := fs
				return EntityStateTransitionResult{
					Approved:               false,
					CausalityIntervention:  true,
					CurrentStatusAtT:       currentStatus,
					ConflictingFutureState: &conflict,
				}
			}
		}
		return EntityStateTransitionResult{
			Approved:         true,
			CurrentStatusAtT: currentStatus,
		}
	}

	// 1. Assertion-only check (e.g., player claims "the tavern is bustling/intact")
	if req.AssertionOnly {
		if statusesCompatible(currentStatus, targetStatus) {
			return EntityStateTransitionResult{
				Approved:         true,
				NoOp:             true,
				CurrentStatusAtT: currentStatus,
			}
		}
		return EntityStateTransitionResult{
			Approved:          false,
			PastContradiction: true,
			CurrentStatusAtT:  currentStatus,
			ConflictingState:  pastState,
		}
	}

	// 2. Backward check (<= T_B): validate prerequisite and legal state transitions
	if req.PrerequisiteStatus != "" && !statusesCompatible(currentStatus, req.PrerequisiteStatus) {
		return EntityStateTransitionResult{
			Approved:          false,
			PastContradiction: true,
			CurrentStatusAtT:  currentStatus,
			ConflictingState:  pastState,
		}
	}
	if !IsValidEntityStateTransition(req.EntityType, currentStatus, targetStatus) {
		return EntityStateTransitionResult{
			Approved:          false,
			PastContradiction: true,
			CurrentStatusAtT:  currentStatus,
			ConflictingState:  pastState,
		}
	}

	if req.EntityType == domain.EntityTypeNPCIdentity ||
		req.EntityType == domain.EntityTypeNPCAppearance ||
		req.EntityType == domain.EntityTypeNPCRelation ||
		req.EntityType == domain.EntityTypeActorTraining ||
		req.EntityType == domain.EntityTypeActorExternalBonus ||
		req.EntityType == domain.EntityTypeActorAppearanceState {
		return EntityStateTransitionResult{
			Approved:         true,
			CurrentStatusAtT: currentStatus,
		}
	}

	// 3. Forward check (> T_B): reject if changing state at T_B breaks any future historical prerequisite
	if req.EntityType == domain.EntityTypeNPC {
		if targetStatus == domain.EntityStatusDead && len(futureStates) > 0 {
			// Any future witness/goal/death at > T_B proves NPC was alive after T_B
			conflict := futureStates[0]
			return EntityStateTransitionResult{
				Approved:               false,
				CausalityIntervention:  true,
				CurrentStatusAtT:       currentStatus,
				ConflictingFutureState: &conflict,
			}
		}
		if targetStatus == domain.EntityStatusTraveling {
			reqComp := strings.TrimSpace(payloadStrFromMap(req.StatePayload, "companion_character_id"))
			if pastState != nil && strings.EqualFold(pastState.Status, domain.EntityStatusTraveling) {
				pastComp := strings.TrimSpace(payloadStrFromMap(pastState.StatePayload, "companion_character_id"))
				if pastComp != "" && reqComp != "" && pastComp != reqComp {
					return EntityStateTransitionResult{
						Approved:          false,
						PastContradiction: true,
						CurrentStatusAtT:  currentStatus,
						ConflictingState:  pastState,
					}
				}
			}
			for i := range futureStates {
				fs := futureStates[i]
				fsStatus := strings.ToLower(strings.TrimSpace(fs.Status))
				if fsStatus == domain.EntityStatusDead {
					conflict := fs
					return EntityStateTransitionResult{
						Approved:               false,
						CausalityIntervention:  true,
						CurrentStatusAtT:       currentStatus,
						ConflictingFutureState: &conflict,
					}
				}
				fsComp := strings.TrimSpace(payloadStrFromMap(fs.StatePayload, "companion_character_id"))
				if fsStatus == domain.EntityStatusTraveling && fsComp != "" && reqComp != "" && fsComp != reqComp {
					conflict := fs
					return EntityStateTransitionResult{
						Approved:               false,
						CausalityIntervention:  true,
						CurrentStatusAtT:       currentStatus,
						ConflictingFutureState: &conflict,
					}
				}
				if fsStatus == domain.EntityStatusPresent && reqComp != "" {
					conflict := fs
					return EntityStateTransitionResult{
						Approved:               false,
						CausalityIntervention:  true,
						CurrentStatusAtT:       currentStatus,
						ConflictingFutureState: &conflict,
					}
				}
			}
		}
		return EntityStateTransitionResult{
			Approved:         true,
			CurrentStatusAtT: currentStatus,
		}
	}

	if req.EntityType == domain.EntityTypeItem {
		// Any future item event (stolen, melted, transferred, picked_up, safekeeping, maintained, etc.)
		// depends on the item not being prematurely removed/destroyed at an earlier time.
		removesOrDestroys := isTerminalItemStatus(targetStatus) ||
			targetStatus == domain.ItemEventPickedUp ||
			targetStatus == domain.ItemEventTransferred ||
			targetStatus == domain.ItemEventStolen
		if removesOrDestroys && len(futureStates) > 0 {
			conflict := futureStates[0]
			return EntityStateTransitionResult{
				Approved:               false,
				CausalityIntervention:  true,
				CurrentStatusAtT:       currentStatus,
				ConflictingFutureState: &conflict,
			}
		}
		for i := range futureStates {
			fs := futureStates[i]
			reqPrereq := strings.ToLower(strings.TrimSpace(fs.PrerequisiteStatus))
			if reqPrereq != "" && !statusesCompatible(targetStatus, reqPrereq) {
				conflict := fs
				return EntityStateTransitionResult{
					Approved:               false,
					CausalityIntervention:  true,
					CurrentStatusAtT:       currentStatus,
					ConflictingFutureState: &conflict,
				}
			}
		}
		return EntityStateTransitionResult{
			Approved:         true,
			CurrentStatusAtT: currentStatus,
		}
	}

	for i := range futureStates {
		fs := futureStates[i]
		reqPrereq := strings.ToLower(strings.TrimSpace(fs.PrerequisiteStatus))
		if reqPrereq == "" && IsDestructiveStatus(fs.Status) {
			reqPrereq = domain.EntityStatusIntact
		}
		if reqPrereq != "" && !statusesCompatible(targetStatus, reqPrereq) {
			// Future event directly depends on a prerequisite status that targetStatus would destroy/violate
			conflict := fs
			return EntityStateTransitionResult{
				Approved:               false,
				CausalityIntervention:  true,
				CurrentStatusAtT:       currentStatus,
				ConflictingFutureState: &conflict,
			}
		}
		// If an intervening future state restores compatibility (e.g., rebuilt), later events after that are safe
		if statusesCompatible(fs.Status, domain.EntityStatusRebuilt) && reqPrereq == "" {
			break
		}
	}

	return EntityStateTransitionResult{
		Approved:         true,
		CurrentStatusAtT: currentStatus,
	}
}
