package domain

import (
	"sort"
	"strings"
)

const (
	OwnerTypeCharacter = "character"
	OwnerTypeNPC       = "npc"
	OwnerTypeLocation  = "location"
)

const (
	ItemStatusIntact      = "intact"
	ItemStatusEquipped    = "equipped"
	ItemStatusWeathered   = "weathered"
	ItemStatusDamaged     = "damaged"
	ItemStatusRusty       = "rusty"
	ItemStatusMaintained  = "maintained"
	ItemStatusSafekeeping = "safekeeping"
	ItemStatusBroken      = "broken"
	ItemStatusDestroyed   = "destroyed"
	ItemStatusMelted      = "melted"
)

const (
	ItemEventAcquired    = "acquired"
	ItemEventTransferred = "transferred"
	ItemEventUsed        = "used"
	ItemEventConsumed    = "consumed"
	ItemEventSplitOut    = "split_out"
	ItemEventDropped     = "dropped"
	ItemEventPlaced      = "placed"
	ItemEventPickedUp    = "picked_up"
	ItemEventWeathered   = "weathered"
	ItemEventRusty       = "rusty"
	ItemEventSafekeeping = "safekeeping"
	ItemEventStolen      = "stolen"
	ItemEventMaintained  = "maintained"
	ItemEventMelted      = "melted"
	ItemEventDestroyed   = "destroyed"
)

// EffectiveItemValue returns the estimated copper value of an inventory item for theft/risk checks.
func EffectiveItemValue(item InventoryItem) int64 {
	val := item.BaseValue
	if item.InstanceStats != nil {
		for _, statKey := range []string{"face_value_copper", "base_value_copper"} {
			if raw, ok := item.InstanceStats[statKey]; ok {
				switch v := raw.(type) {
				case float64:
					if int64(v) > val {
						val = int64(v)
					}
				case int64:
					if v > val {
						val = v
					}
				case int:
					if int64(v) > val {
						val = int64(v)
					}
				}
			}
		}
	}
	if item.TemplateCode == "gold_bar" && val < 1000000 {
		val = 1000000
	}
	if val <= 0 && item.RarityTier >= 2 {
		val = int64(item.RarityTier) * 500
	}
	qty := int64(item.Quantity)
	if qty <= 0 {
		qty = 1
	}
	return val * qty
}

const (
	PlacementOnGround  = "on_ground"
	PlacementOnSurface = "on_surface"
	PlacementEmbedded  = "embedded"
	PlacementHidden    = "hidden"
	PlacementStored    = "stored"
	PlacementSubmerged = "submerged"
)

// CurrencyDenomination defines one coin/unit tier (e.g., gold=10000, silver=100, copper=1).
type CurrencyDenomination struct {
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Multiplier   int64             `json:"multiplier"`
	Translations map[string]string `json:"translations,omitempty"`
}

// Currency defines a world/kingdom monetary system and its multi-tier conversion units.
type Currency struct {
	ID                 string                 `json:"id"`
	WorldID            string                 `json:"world_id"`
	Code               string                 `json:"code"`
	Name               string                 `json:"name"`
	BaseUnitName       string                 `json:"base_unit_name"`
	Denominations      []CurrencyDenomination `json:"denominations"`
	ExchangeRateToBase float64                `json:"exchange_rate_to_base"`
	IsDefault          bool                   `json:"is_default"`
	IsActive           bool                   `json:"is_active"`
	Translations       map[string]string      `json:"translations,omitempty"`
}

// DenominationAmount represents a decomposed quantity of one currency tier.
type DenominationAmount struct {
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Multiplier   int64             `json:"multiplier"`
	Amount       int64             `json:"amount"`
	Translations map[string]string `json:"translations,omitempty"`
}

// BreakdownBalance decomposes a smallest-unit balance into descending denomination tiers.
func (c Currency) BreakdownBalance(balance int64) []DenominationAmount {
	denoms := append([]CurrencyDenomination(nil), c.Denominations...)
	sort.SliceStable(denoms, func(i, j int) bool {
		return denoms[i].Multiplier > denoms[j].Multiplier
	})
	rem := balance
	if rem < 0 {
		rem = 0
	}
	out := make([]DenominationAmount, 0, len(denoms))
	for _, d := range denoms {
		mult := d.Multiplier
		if mult <= 0 {
			mult = 1
		}
		amt := rem / mult
		rem %= mult
		out = append(out, DenominationAmount{
			Key:          d.Key,
			Label:        d.Label,
			Multiplier:   mult,
			Amount:       amt,
			Translations: d.Translations,
		})
	}
	return out
}

// DisplayLabel returns the localized currency name for a given locale.
func (c Currency) DisplayLabel(locale string) string {
	norm := NormalizeLocale(locale)
	if v := strings.TrimSpace(c.Translations[norm]); v != "" {
		return v
	}
	if strings.TrimSpace(c.Name) != "" {
		return c.Name
	}
	return c.Code
}

// Wallet stores a single owner's balance for a specific currency in smallest base units (BIGINT).
type Wallet struct {
	ID                   string `json:"id"`
	WorldID              string `json:"world_id"`
	OwnerType            string `json:"owner_type"`
	OwnerID              string `json:"owner_id"`
	CurrencyID           string `json:"currency_id"`
	Balance              int64  `json:"balance"`
	UpdatedStarTimestamp int64  `json:"updated_star_timestamp"`
}

// WalletView enriches a Wallet with currency metadata and denomination breakdown for player display.
type WalletView struct {
	ID                   string                 `json:"id"`
	WorldID              string                 `json:"world_id"`
	CurrencyID           string                 `json:"currency_id"`
	CurrencyCode         string                 `json:"currency_code"`
	CurrencyName         string                 `json:"currency_name"`
	CurrencyTranslations map[string]string      `json:"currency_translations,omitempty"`
	Denominations        []CurrencyDenomination `json:"denominations,omitempty"`
	Balance              int64                  `json:"balance"`
	Breakdown            []DenominationAmount   `json:"breakdown"`
	UpdatedStarTimestamp int64                  `json:"updated_star_timestamp"`
}

// ItemTemplate defines a standard world item or equipment blueprint (including gold_bar).
type ItemTemplate struct {
	ID              string            `json:"id"`
	WorldID         string            `json:"world_id"`
	Code            string            `json:"code"`
	Category        string            `json:"category"`
	CanonicalName   string            `json:"canonical_name"`
	Translations    map[string]string `json:"translations,omitempty"`
	Description     string            `json:"description,omitempty"`
	RarityTier      int               `json:"rarity_tier"`
	IsStackable     bool              `json:"is_stackable"`
	IsTrackable     bool              `json:"is_trackable"`
	BaseValue       int64             `json:"base_value"`
	ValueCurrencyID string            `json:"value_currency_id,omitempty"`
	BaseStats       map[string]any    `json:"base_stats,omitempty"`
}

// InventoryItem represents an owned or scene-placed item instance with Star Calendar state and fate fields.
type InventoryItem struct {
	ID                        string            `json:"id"`
	WorldID                   string            `json:"world_id"`
	OwnerType                 string            `json:"owner_type,omitempty"`
	OwnerID                   string            `json:"owner_id,omitempty"`
	TemplateID                string            `json:"template_id,omitempty"`
	TemplateCode              string            `json:"template_code,omitempty"`
	CanonicalName             string            `json:"canonical_name"`
	OriginalName              string            `json:"original_name,omitempty"`
	SourceLocale              string            `json:"source_locale,omitempty"`
	Translations              map[string]string `json:"translations,omitempty"`
	Category                  string            `json:"category"`
	RarityTier                int               `json:"rarity_tier"`
	IsStackable               bool              `json:"is_stackable"`
	Quantity                  int               `json:"quantity"`
	ItemStatus                string            `json:"item_status"`
	InstanceStats             map[string]any    `json:"instance_stats,omitempty"`
	BaseStats                 map[string]any    `json:"base_stats,omitempty"`
	BaseValue                 int64             `json:"base_value,omitempty"`
	AcquiredStarTimestamp     int64             `json:"acquired_star_timestamp"`
	AcquiredStarTime          *StarTime         `json:"acquired_star_time,omitempty"`
	UpdatedStarTimestamp      int64             `json:"updated_star_timestamp"`
	IsTrackable               bool              `json:"is_trackable"`
	ConditionScore            int               `json:"condition_score"`
	PlacementState            string            `json:"placement_state,omitempty"`
	PlacementNote             string            `json:"placement_note,omitempty"`
	DroppedAtStarTimestamp    *int64            `json:"dropped_at_star_timestamp,omitempty"`
	LastEvaluatedStarTimestamp *int64           `json:"last_evaluated_star_timestamp,omitempty"`
	TerminatedStarTimestamp   *int64            `json:"terminated_star_timestamp,omitempty"`
}

// CharacterAssetsPayload holds a player character's read-only wallets and inventories for WS sync.
type CharacterAssetsPayload struct {
	CharacterID string          `json:"character_id"`
	WorldID     string          `json:"world_id"`
	Currencies  []Currency      `json:"currencies,omitempty"`
	Wallets     []WalletView    `json:"wallets"`
	Inventories []InventoryItem `json:"inventories"`
}
