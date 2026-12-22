package repository

import (
	"errors"

	"github.com/azurlanebob/go-chat/internal/domain"
)

var (
	ErrPastStateContradiction = errors.New("contradicts established world entity state")
	ErrCausalityIntervention  = errors.New("violates future historical prerequisite")
)

type EntityStateTransitionRequest struct {
	WorldID                string
	EntityType             string
	EntityID               string
	TargetStatus           string
	PrerequisiteStatus     string
	AssertionOnly          bool // true when player claims an existing state (e.g. "tavern is thriving") rather than causing a transition
	StatePayload           map[string]any
	SummaryEN              string
	SummaryOriginal        string
	SummaryTranslations    map[string]string
	SourceLocale           string
	IsMajorEvent           bool
	EffectiveStarTime      *domain.StarTime
	EffectiveStarTimestamp int64
	CausalCharacterID      string
	SourceMessageID        string
}

type EntityStateTransitionResult struct {
	Approved               bool
	NoOp                   bool
	PastContradiction      bool
	CausalityIntervention  bool
	CurrentStatusAtT       string
	State                  *domain.WorldEntityState
	ConflictingState       *domain.WorldEntityState
	ConflictingFutureState *domain.WorldEntityState
}
