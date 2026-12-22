package domain

import (
	"hash/fnv"
	"strings"
)

const (
	EntityTypeLocation = "location"
	EntityTypeObject   = "object"
	EntityTypeItem     = "item"
	EntityTypeNPC      = "npc"
	EntityTypeFaction  = "faction"

	EntityStatusIntact      = "intact"
	EntityStatusBurning     = "burning"
	EntityStatusRuins       = "ruins"
	EntityStatusRebuilding  = "rebuilding"
	EntityStatusRebuilt     = "rebuilt"
	EntityStatusDestroyed   = "destroyed"
	EntityStatusActive      = "active"
	EntityStatusGoalUpdated = "goal_updated"

	SecuritySafe      = "safe"
	SecurityNormal    = "normal"
	SecurityDangerous = "dangerous"

	TrafficHigh   = "high"
	TrafficMedium = "medium"
	TrafficLow    = "low"

	EnvIndoor      = "indoor"
	EnvOutdoorMild = "outdoor_mild"
	EnvHarsh       = "harsh"
)

// Location represents a canonical or dynamically discovered place in a WorldPack.
type Location struct {
	ID                   string            `json:"id"`
	WorldID              string            `json:"world_id"`
	RegionID             string            `json:"region_id,omitempty"`
	CanonicalName        string            `json:"canonical_name"`
	Name                 string            `json:"name"`
	Translations         map[string]string `json:"translations,omitempty"`
	Aliases              []string          `json:"aliases,omitempty"`
	SecurityLevel        string            `json:"security_level"`
	TrafficLevel         string            `json:"traffic_level"`
	EnvironmentType      string            `json:"environment_type"`
	DefaultStatus        string            `json:"default_status"`
	VisualSeed           int64             `json:"visual_seed,omitempty"`
	VisualSeedPrompt     string            `json:"visual_seed_prompt,omitempty"`
	IsDynamic            bool              `json:"is_dynamic,omitempty"`
	CreatedStarTimestamp int64             `json:"created_star_timestamp,omitempty"`
}

// WorldEntityState represents an append-only Star Calendar state transition for a shared world entity.
type WorldEntityState struct {
	ID                     string            `json:"id"`
	WorldID                string            `json:"world_id"`
	EntityType             string            `json:"entity_type"`
	EntityID               string            `json:"entity_id"`
	Status                 string            `json:"status"`
	PrerequisiteStatus     string            `json:"prerequisite_status,omitempty"`
	StatePayload           map[string]any    `json:"state_payload,omitempty"`
	SummaryEN              string            `json:"summary_en,omitempty"`
	SummaryOriginal        string            `json:"summary_original,omitempty"`
	SummaryTranslations    map[string]string `json:"summary_translations,omitempty"`
	SourceLocale           string            `json:"source_locale,omitempty"`
	IsMajorEvent           bool              `json:"is_major_event,omitempty"`
	EffectiveStarTime      *StarTime         `json:"effective_star_time,omitempty"`
	EffectiveStarTimestamp int64             `json:"effective_star_timestamp"`
	CausalCharacterID      string            `json:"causal_character_id,omitempty"`
	SourceMessageID        string            `json:"source_message_id,omitempty"`
	CreatedAt              string            `json:"created_at,omitempty"`
}

// ResolveSummaryForLocale returns the localized public summary with English fallback.
func (s WorldEntityState) ResolveSummaryForLocale(locale string) string {
	norm := NormalizeLocale(locale)
	if v := strings.TrimSpace(s.SummaryTranslations[norm]); v != "" {
		return v
	}
	if s.SourceLocale != "" && NormalizeLocale(s.SourceLocale) == norm && strings.TrimSpace(s.SummaryOriginal) != "" {
		return strings.TrimSpace(s.SummaryOriginal)
	}
	if strings.TrimSpace(s.SummaryEN) != "" {
		return strings.TrimSpace(s.SummaryEN)
	}
	return strings.TrimSpace(s.SummaryOriginal)
}

// LocationVisual represents an append-only Star Calendar scenic image for a location.
type LocationVisual struct {
	ID                     string    `json:"id"`
	WorldID                string    `json:"world_id,omitempty"`
	LocationID             string    `json:"location_id"`
	EntityStateID          string    `json:"entity_state_id,omitempty"`
	Status                 string    `json:"status"`
	VisualSeed             int64     `json:"visual_seed,omitempty"`
	ImageURL               string    `json:"image_url"`
	VisualPrompt           string    `json:"visual_prompt,omitempty"`
	EffectiveStarTime      *StarTime `json:"effective_star_time,omitempty"`
	EffectiveStarTimestamp int64     `json:"effective_star_timestamp"`
	SourceMessageID        string    `json:"source_message_id,omitempty"`
	CreatedAt              string    `json:"created_at,omitempty"`
}

// VisibleLocationObject describes a non-hidden object/item present at a location at <= T.
type VisibleLocationObject struct {
	ID                     string            `json:"id"`
	EntityType             string            `json:"entity_type"`
	Name                   string            `json:"name"`
	Translations           map[string]string `json:"translations,omitempty"`
	Status                 string            `json:"status"`
	PlacementState         string            `json:"placement_state,omitempty"`
	EffectiveStarTimestamp int64             `json:"effective_star_timestamp,omitempty"`
}

// ResolveLocationVisualAt filters location visuals strictly to effective_star_timestamp <= asOfStarTimestamp
// (when asOfStarTimestamp >= 0) and strips internal visual_prompt before returning to clients.
func ResolveLocationVisualAt(visuals []LocationVisual, asOfStarTimestamp int64) (string, []LocationVisual) {
	if len(visuals) == 0 {
		return "", nil
	}
	filtered := make([]LocationVisual, 0, len(visuals))
	for _, vis := range visuals {
		if asOfStarTimestamp >= 0 && vis.EffectiveStarTimestamp > asOfStarTimestamp {
			continue
		}
		clean := vis
		clean.VisualPrompt = ""
		clean.VisualSeed = 0
		filtered = append(filtered, clean)
	}
	if len(filtered) == 0 {
		return "", nil
	}
	best := filtered[0]
	for _, vis := range filtered[1:] {
		if vis.EffectiveStarTimestamp > best.EffectiveStarTimestamp ||
			(vis.EffectiveStarTimestamp == best.EffectiveStarTimestamp && vis.ID > best.ID) {
			best = vis
		}
	}
	return best.ImageURL, filtered
}

// DeriveLocationVisualSeed computes a deterministic positive 31-bit seed from a location ID
// so intact and ruined states share the same architectural composition.
func DeriveLocationVisualSeed(locationID string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte("loc:" + locationID))
	val := int64(h.Sum32() & 0x7fffffff)
	if val == 0 {
		val = 301101
	}
	return val
}

// DefaultMedievalLocations returns the canonical seeded locations matching LocationTimelineSeeder.php.
func DefaultMedievalLocations() []Location {
	return []Location{
		{
			ID: "loc-harbor-tavern", WorldID: DefaultWorldID, RegionID: "region-port",
			CanonicalName: "Harbor Tavern", Name: "港邊酒館",
			Translations: map[string]string{
				"en": "Harbor Tavern", "zh-TW": "港邊酒館", "zh-CN": "港边酒馆",
				"ja": "港の酒場", "ko": "항구 선술집", "es": "Taberna del Puerto",
				"pt-BR": "Taverna do Porto", "fr": "Taverne du Port", "de": "Hafentaverne",
				"ru": "Портовая таверна", "id": "Kedai Pelabuhan",
			},
			Aliases:          []string{"港邊酒館", "酒館", "星錨酒館", "Harbor Tavern", "Tavern", "Star Anchor Tavern"},
			SecurityLevel:    SecuritySafe,
			TrafficLevel:     TrafficHigh,
			EnvironmentType:  EnvIndoor,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       301101,
			VisualSeedPrompt: "wide establishing architectural photograph of a medieval coastal timber and stone tavern by a cobblestone harbor, weathered oak beams, arched doorway, lantern brackets",
		},
		{
			ID: "loc-misty-forest", WorldID: DefaultWorldID, RegionID: "region-frontier",
			CanonicalName: "Misty Forest", Name: "迷霧森林",
			Translations: map[string]string{
				"en": "Misty Forest", "zh-TW": "迷霧森林", "zh-CN": "迷雾森林",
				"ja": "霧の森", "ko": "안개 숲", "es": "Bosque Brumoso",
				"pt-BR": "Floresta Nebulosa", "fr": "Forêt Brumeuse", "de": "Nebelwald",
				"ru": "Туманный лес", "id": "Hutan Berkabut",
			},
			Aliases:          []string{"迷霧森林", "森林", "Misty Forest"},
			SecurityLevel:    SecurityDangerous,
			TrafficLevel:     TrafficLow,
			EnvironmentType:  EnvHarsh,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       302202,
			VisualSeedPrompt: "wide establishing photograph of an ancient misty medieval woodland trail, towering mossy oak trees, gnarled roots, creeping ground fog",
		},
		{
			ID: "loc-misty-elven-woods", WorldID: DefaultWorldID, RegionID: "region-elven",
			CanonicalName: "Misty Elven Woods", Name: "迷霧精靈林",
			Translations: map[string]string{
				"en": "Misty Elven Woods", "zh-TW": "迷霧精靈林", "zh-CN": "迷雾精灵林",
				"ja": "霧のエルフの森", "ko": "안개 엘프 숲", "es": "Bosque Élfico Brumoso",
				"pt-BR": "Bosque Élfico Nebuloso", "fr": "Bois Elfique Brumeux", "de": "Nebeliger Elfenwald",
				"ru": "Туманный эльфийский лес", "id": "Hutan Peri Berkabut",
			},
			Aliases:          []string{"迷霧精靈林", "精靈林", "Misty Elven Woods", "Elven Woods"},
			SecurityLevel:    SecurityNormal,
			TrafficLevel:     TrafficLow,
			EnvironmentType:  EnvOutdoorMild,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       303303,
			VisualSeedPrompt: "wide establishing photograph of an ancient silver-barked elven grove, moss-covered carved boundary stones, soft drifting forest mist",
		},
		{
			ID: "loc-royal-magic-tower", WorldID: DefaultWorldID, RegionID: "region-capital",
			CanonicalName: "Royal Magic Tower", Name: "王都魔法塔",
			Translations: map[string]string{
				"en": "Royal Magic Tower", "zh-TW": "王都魔法塔", "zh-CN": "王都魔法塔",
				"ja": "王都の魔法塔", "ko": "왕도 마법탑", "es": "Torre Mágica Real",
				"pt-BR": "Torre Mágica Real", "fr": "Tour de Magie Royale", "de": "Königlicher Magieturm",
				"ru": "Королевская башня магии", "id": "Menara Sihir Kerajaan",
			},
			Aliases:          []string{"王都魔法塔", "魔法塔", "Royal Magic Tower", "Magic Tower"},
			SecurityLevel:    SecuritySafe,
			TrafficLevel:     TrafficMedium,
			EnvironmentType:  EnvIndoor,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       304404,
			VisualSeedPrompt: "wide establishing photograph of a tall weathered medieval limestone spire tower, carved stone archways, cobblestone courtyard",
		},
		{
			ID: "loc-new-farmstead", WorldID: DefaultWorldID, RegionID: "region-port",
			CanonicalName: "New Farmstead", Name: "新農場",
			Translations: map[string]string{
				"en": "New Farmstead", "zh-TW": "新農場", "zh-CN": "新农场",
				"ja": "新しい農場", "ko": "새 농장", "es": "Granja Nueva",
				"pt-BR": "Fazenda Nova", "fr": "Nouvelle Ferme", "de": "Neuer Bauernhof",
				"ru": "Новая ферма", "id": "Ladang Baru",
			},
			Aliases:          []string{"新農場", "農場", "New Farmstead", "Farmstead"},
			SecurityLevel:    SecurityNormal,
			TrafficLevel:     TrafficLow,
			EnvironmentType:  EnvOutdoorMild,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       305505,
			VisualSeedPrompt: "wide establishing photograph of a rustic medieval countryside farmstead, weathered timber barn, dry-stone fence, golden wheat fields",
		},
		{
			ID: "loc-blacksmith-forge", WorldID: DefaultWorldID, RegionID: "region-port",
			CanonicalName: "Blacksmith Forge", Name: "鐵匠鋪",
			Translations: map[string]string{
				"en": "Blacksmith Forge", "zh-TW": "鐵匠鋪", "zh-CN": "铁匠铺",
				"ja": "鍛冶屋", "ko": "대장간", "es": "Herrería",
				"pt-BR": "Forja do Ferreiro", "fr": "Forge du Forgeron", "de": "Schmiede",
				"ru": "Кузница", "id": "Pandai Besi",
			},
			Aliases:          []string{"鐵匠鋪", "鐵匠舖", "打鐵鋪", "Blacksmith Forge", "Forge"},
			SecurityLevel:    SecuritySafe,
			TrafficLevel:     TrafficMedium,
			EnvironmentType:  EnvIndoor,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       306606,
			VisualSeedPrompt: "wide establishing photograph of a medieval stone blacksmith forge, glowing charcoal hearth, heavy iron anvil, hanging tongs and hammers",
		},
	}
}
