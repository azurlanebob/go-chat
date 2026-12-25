package repository

import (
	"errors"
	"fmt"

	"github.com/azurlanebob/go-chat/internal/domain"
)

var (
	ErrInsufficientFunds    = errors.New("insufficient wallet balance")
	ErrInsufficientItem     = errors.New("insufficient or missing inventory item")
	ErrInvalidAssetTransfer = errors.New("invalid asset transfer request")
	ErrUnauthorizedAssetOp  = errors.New("unauthorized asset operation")
	ErrCurrencyNotFound     = errors.New("currency not found for world")
)

// InsufficientFundsError carries exact wallet balance details for Layer 3 failure narration.
type InsufficientFundsError struct {
	CurrencyID string
	Required   int64
	Available  int64
}

func (e *InsufficientFundsError) Error() string {
	return fmt.Sprintf("insufficient funds for currency %s: required %d, available %d", e.CurrencyID, e.Required, e.Available)
}

func (e *InsufficientFundsError) Unwrap() error {
	return ErrInsufficientFunds
}

// InsufficientItemError carries missing/shortfall item details for Layer 3 failure narration.
type InsufficientItemError struct {
	ItemQuery string
	Required  int
	Available int
}

func (e *InsufficientItemError) Error() string {
	return fmt.Sprintf("insufficient item %q: required %d, available %d", e.ItemQuery, e.Required, e.Available)
}

func (e *InsufficientItemError) Unwrap() error {
	return ErrInsufficientItem
}

// ItemCausalityError indicates an item mutation would violate established future Star Calendar history
// or act on an already-terminated item.
type ItemCausalityError struct {
	InventoryID    string
	ItemName       string
	ConflictStatus string
	ConflictStarTs int64
}

func (e *ItemCausalityError) Error() string {
	return fmt.Sprintf("item causality intervention on %s (%s): future/terminal status=%s at %d",
		e.ItemName, e.InventoryID, e.ConflictStatus, e.ConflictStarTs)
}

func (e *ItemCausalityError) Unwrap() error {
	return ErrCausalityIntervention
}

const (
	AuthSourcePlayerSelf     = "player_self"
	AuthSourceSameTurnChange = "same_turn_change"
	AuthSourceNPCIntent      = "npc_intent"
	AuthSourceStoryCoopGrant = "story_coop_grant"
)

// ItemProvenanceRecord summarizes whether an NPC currently holds or previously held & transferred/lost an item.
type ItemProvenanceRecord struct {
	InventoryID        string
	CanonicalName      string
	OriginalName       string
	TemplateCode       string
	CurrentOwnerType   string
	CurrentOwnerID     string
	GivenAtStarTs      int64
	RecipientOwnerType string
	RecipientOwnerID   string
	WasGivenByNPC      bool
	WasConsumedOrLost  bool
}

// CurrencyTransferRequest specifies an atomic currency transfer between two actors in the same world.
type CurrencyTransferRequest struct {
	WorldID             string
	FromOwnerType       string
	FromOwnerID         string
	ToOwnerType         string
	ToOwnerID           string
	CurrencyID          string
	AmountBaseUnits     int64
	StarTimestamp       int64
	AuthorizationSource string
}

// CurrencyTransferResult returns post-commit balances for both sides.
type CurrencyTransferResult struct {
	CurrencyID       string
	AmountBaseUnits  int64
	FromBalanceAfter int64
	ToBalanceAfter   int64
}

// ItemTransferRequest specifies an atomic item ownership transfer (give, drop to location, pick up, steal).
type ItemTransferRequest struct {
	WorldID                  string
	FromOwnerType            string
	FromOwnerID              string
	ToOwnerType              string
	ToOwnerID                string
	InventoryID              string
	TemplateCode             string
	ItemQuery                string
	Quantity                 int
	PlacementState           string
	PlacementNote            string
	LocationID               string
	LocationName             string
	EventStatus              string
	SummaryEN                string
	SummaryOriginal          string
	SummaryTranslations      map[string]string
	SourceLocale             string
	CausalCharacterID        string
	SourceMessageID          string
	StarTimestamp            int64
	AuthorizationSource      string
	AllowBypassDropCooldown  bool
}

// ItemTransferResult returns the resulting transferred item record.
type ItemTransferResult struct {
	Item     domain.InventoryItem
	Quantity int
}

// ItemUseRequest specifies consuming or equipping/altering an owned item instance.
type ItemUseRequest struct {
	WorldID           string
	OwnerType         string
	OwnerID           string
	InventoryID       string
	TemplateCode      string
	ItemQuery         string
	Quantity          int
	Consume           bool
	TargetStatus      string
	StarTimestamp     int64
	CausalCharacterID string
	SourceMessageID   string
}

// ItemUseResult returns the updated item state after atomic use/consumption.
type ItemUseResult struct {
	Item              domain.InventoryItem
	Consumed          bool
	RemainingQuantity int
}

// ItemFateUpdateRequest atomically records a lazy-resolved item fate transition
// (weathering, rusting, safekeeping, theft to NPC, NPC maintenance, or melting termination).
type ItemFateUpdateRequest struct {
	WorldID                   string
	InventoryID               string
	NewOwnerType              string
	NewOwnerID                string
	NewItemStatus             string
	NewConditionScore         int
	NewPlacementState         string
	NewPlacementNote          string
	ClearPlacement            bool
	Terminate                 bool
	TerminatedStarTimestamp   int64
	EvaluatedStarTimestamp    int64
	EventStatus               string
	PrerequisiteStatus        string
	StatePayload              map[string]any
	SummaryEN                 string
	SummaryOriginal           string
	SummaryTranslations       map[string]string
	SourceLocale              string
	CausalCharacterID         string
	SourceMessageID           string
	SkipEntityTimelineWrite   bool
}

// ItemFateUpdateResult returns the updated item and appended timeline state (if trackable).
type ItemFateUpdateResult struct {
	Applied bool
	Item    domain.InventoryItem
	State   *domain.WorldEntityState
}
