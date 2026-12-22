package repository

import (
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// IsDestructiveStatus reports whether a status represents damage/destruction of an intact entity.
func IsDestructiveStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.EntityStatusBurning, domain.EntityStatusRuins, domain.EntityStatusDestroyed:
		return true
	default:
		return false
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
	if entityType == domain.EntityTypeNPC && tgt == domain.EntityStatusGoalUpdated {
		return true
	}
	if entityType == domain.EntityTypeItem || entityType == domain.EntityTypeObject {
		// Items/objects can move through intact/damaged/repaired/destroyed/dropped/picked_up
		if cur == domain.EntityStatusDestroyed && tgt != domain.EntityStatusDestroyed {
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
	if pastState != nil && strings.TrimSpace(pastState.Status) != "" {
		currentStatus = strings.ToLower(strings.TrimSpace(pastState.Status))
	}
	targetStatus := strings.ToLower(strings.TrimSpace(req.TargetStatus))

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

	// 3. Forward check (> T_B): reject if changing state at T_B breaks any future historical prerequisite
	if req.EntityType != domain.EntityTypeNPC {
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
	}

	return EntityStateTransitionResult{
		Approved:         true,
		CurrentStatusAtT: currentStatus,
	}
}
