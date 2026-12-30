package domain

import (
	"fmt"
	"math"
	"strings"
)

const DefaultWorldID = "world_medieval"

// WorldRace defines an allowed race/species in a WorldPack with English baseline and localized descriptions.
type WorldRace struct {
	Key                     string            `json:"key"`
	Label                   string            `json:"label"`
	Playable                *bool             `json:"playable,omitempty"`
	EntityKind              string            `json:"entity_kind,omitempty"` // "sentient" (default) | "creature"
	SizeTier                string            `json:"size_tier,omitempty"`   // "tiny" | "small" | "medium" | "large" | "huge" | "colossal"
	BaseAllure              int               `json:"base_allure,omitempty"`
	BasePresence            int               `json:"base_presence,omitempty"`
	BaseThreat              int               `json:"base_threat,omitempty"`
	HeightRangeCM           [2]int            `json:"height_range_cm,omitempty"`
	WeightRangeKG           [2]int            `json:"weight_range_kg,omitempty"`
	AttributeRanges         map[string][2]int `json:"attribute_ranges,omitempty"`
	MandatoryVisualTraitsEN string            `json:"mandatory_visual_traits_en,omitempty"`
	SkinToneRange           []string          `json:"skin_tone_range,omitempty"`
	AllowedEyeColors        []string          `json:"allowed_eye_colors,omitempty"`
	AllowedHairColors       []string          `json:"allowed_hair_colors,omitempty"`
	Translations            map[string]string `json:"translations,omitempty"`
	PublicDescription       string            `json:"public_description,omitempty"`
	VisualTraits            string            `json:"visual_traits,omitempty"`
	VisualPromptEN          string            `json:"visual_prompt_en,omitempty"`
	NaturalLifespanYears    int               `json:"natural_lifespan_years,omitempty"`
	LifespanVariancePct     int               `json:"lifespan_variance_pct,omitempty"`
	MobilityDefaults        *MobilityProfile  `json:"mobility_defaults,omitempty"`
}

// IsPlayable reports whether players can select this race during character creation.
func (r WorldRace) IsPlayable() bool {
	if r.Playable != nil && !*r.Playable {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(r.EntityKind), NPCEntityKindCreature)
}

// IsCreature reports whether this race represents a non-sentient creature/animal.
func (r WorldRace) IsCreature() bool {
	return strings.EqualFold(strings.TrimSpace(r.EntityKind), NPCEntityKindCreature)
}

// DisplayName returns the localized label if available, falling back to Label or Key.
func (r WorldRace) DisplayName(locale string) string {
	norm := NormalizeLocale(locale)
	if v := strings.TrimSpace(r.Translations[norm]); v != "" {
		return v
	}
	if strings.TrimSpace(r.Label) != "" {
		return r.Label
	}
	return r.Key
}

// OccupationBaseline holds the 6-dimension personality baseline ranges for an NPC occupation.
type OccupationBaseline struct {
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Translations map[string]string `json:"translations,omitempty"`
	Dimensions   map[string][2]int `json:"dimensions"`
}

// KnownLocationRule maps a keyword clue in narrative input to a canonical location name.
type KnownLocationRule struct {
	Keyword  string `json:"kw"`
	Location string `json:"loc"`
}

// RoleAliasRule maps an English or localized role keyword to a canonical role and race.
type RoleAliasRule struct {
	Keyword string `json:"kw"`
	Role    string `json:"role"`
	Race    string `json:"race"`
}

// WorldDefaultScene defines the initial scene snapshot for a new room in this world.
type WorldDefaultScene struct {
	Location   string `json:"location"`
	Weather    string `json:"weather"`
	TimeOfDay  string `json:"time_of_day"`
	Atmosphere string `json:"atmosphere"`
	RegionID   string `json:"region_id"`
	RegionName string `json:"region_name"`
	CalendarID string `json:"calendar_id"`
}

// WorldDefaultNPC defines a baseline NPC seeded for a world when DB room_npcs is empty.
type WorldDefaultNPC struct {
	ID                   string                  `json:"id"`
	CanonicalName        string                  `json:"canonical_name,omitempty"`
	Name                 string                  `json:"name"`
	Translations         map[string]string       `json:"translations,omitempty"`
	Race                 string                  `json:"race"`
	Gender               string                  `json:"gender,omitempty"`
	BodyType             string                  `json:"body_type,omitempty"`
	SizeTier             string                  `json:"size_tier,omitempty"`
	AgeAtSpawn           int                     `json:"age_at_spawn,omitempty"`
	NaturalLifespanYears int                     `json:"natural_lifespan_years,omitempty"`
	RPGClass             string                  `json:"rpg_class"`
	AvatarURL            string                  `json:"avatar_url"`
	PersonaPrompt        string                  `json:"persona_prompt"`
	SpeakingStyle        string                  `json:"speaking_style"`
	OutwardDemeanor      string                  `json:"outward_demeanor,omitempty"`
	InnerMotivation      string                  `json:"inner_motivation,omitempty"`
	LifeGoal             string                  `json:"life_goal"`
	CurrentActivity      string                  `json:"current_activity,omitempty"`
	ActivityState        string                  `json:"activity_state,omitempty"`
	Mobility             string                  `json:"mobility"`
	HomeLocation         string                  `json:"home_location"`
	AppearanceSummary        string                  `json:"appearance_summary"`
	AppearanceSeedPrompt     string                  `json:"appearance_seed_prompt"`
	InitialAttireEN          string                  `json:"initial_attire_en,omitempty"`
	VisualSeed               int64                   `json:"visual_seed"`
	AdultHeightCM            int                     `json:"adult_height_cm,omitempty"`
	AdultWeightKG            int                     `json:"adult_weight_kg,omitempty"`
	BaseAttributes           *CoreAttributes         `json:"base_attributes,omitempty"`
	AppearanceProfile        *AppearanceProfile      `json:"appearance_profile,omitempty"`
	InitialMutableAppearance *MutableAppearanceState `json:"initial_mutable_appearance,omitempty"`
	Mood                     string                  `json:"mood"`
	PersonalityProfile       *NPCPersonalityProfile  `json:"personality_profile,omitempty"`
	CharmProfile             *NPCCharmProfile        `json:"charm_profile,omitempty"`
}

// RepairPricingPolicy externalizes deterministic item repair quotes per WorldPack (BOB-54).
type RepairPricingPolicy struct {
	MinFeeCopper         int64   `json:"min_fee_copper"`
	BaseValueMultiplier  float64 `json:"base_value_multiplier"`
	DefaultItemBaseValue int64   `json:"default_item_base_value"`
	TargetConditionScore int     `json:"target_condition_score"`
}

// WorldGenreRules holds genre-specific storytelling rules, guardrails, and baseline scene/NPCs.
type WorldGenreRules struct {
	WorldPrompt                string               `json:"world_prompt"`
	NarratorStyle              string               `json:"narrator_style"`
	ForbiddenConcepts          []string             `json:"forbidden_concepts"`
	NonLocationNouns           []string             `json:"non_location_nouns"`
	CausalityInterventionStyle string               `json:"causality_intervention_style"`
	SceneClues                 []string             `json:"scene_clues"`
	KnownLocations             []KnownLocationRule  `json:"known_locations"`
	RoleAliases                []RoleAliasRule      `json:"role_aliases"`
	WeatherCatalog             []WeatherPreset      `json:"weather_catalog,omitempty"`
	DefaultScene               WorldDefaultScene    `json:"default_scene"`
	SpatialConfig              *SpatialConfig       `json:"spatial_config,omitempty"`
	RepairPricing              *RepairPricingPolicy `json:"repair_pricing,omitempty"`
	InitialResidents           []WorldDefaultNPC    `json:"initial_residents,omitempty"`
	DefaultNPCs                []WorldDefaultNPC    `json:"default_npcs,omitempty"`
}

// WorldCalendarSeason defines a seasonal month grouping.
type WorldCalendarSeason struct {
	Months  []int  `json:"months"`
	Label   string `json:"label"`
	LabelEN string `json:"label_en"`
}

// WorldCalendarConfig defines the canonical and faction eras of a WorldPack.
type WorldCalendarConfig struct {
	CanonicalID       string                `json:"canonical_id"`
	CanonicalName     string                `json:"canonical_name"`
	CanonicalEraLabel string                `json:"canonical_era_label"`
	CanonicalEraEN    string                `json:"canonical_era_en"`
	MonthsPerYear     int                   `json:"months_per_year"`
	DaysPerMonth      int                   `json:"days_per_month"`
	DefaultStartTime  StarTime              `json:"default_start_time"`
	Seasons           []WorldCalendarSeason `json:"seasons"`
	Eras              []CalendarConfig      `json:"eras"`
}

// WorldPolicyOption represents a whitelisted option with English key, label, and translations.
type WorldPolicyOption struct {
	Key          string            `json:"key"`
	Label        string            `json:"label"`
	Tier         int               `json:"tier,omitempty"`
	Translations map[string]string `json:"translations,omitempty"`
}

// StartingCharacterPolicy constrains free-text and template character creation per world.
type StartingCharacterPolicy struct {
	AllowUnlimitedStartingWealth bool                `json:"allow_unlimited_starting_wealth"`
	MaxStartingEquipmentTier     int                 `json:"max_starting_equipment_tier"`
	MaxStartingTraits            int                 `json:"max_starting_traits"`
	DefaultAge                   int                 `json:"default_age"`
	DefaultCurrencyID            string              `json:"default_currency_id,omitempty"`
	DefaultStartingBalance       int64               `json:"default_starting_balance,omitempty"`
	DefaultAppearanceTemplate    string              `json:"default_appearance_template"`
	DefaultAppearanceNotes       string              `json:"default_appearance_notes"`
	AppearanceTemplates          []WorldPolicyOption `json:"appearance_templates"`
	Genders                      []WorldPolicyOption `json:"genders"`
	BodyTypes                    []WorldPolicyOption `json:"body_types"`
	VisibleEquipmentWhitelist    []WorldPolicyOption `json:"visible_equipment_whitelist"`
}

// VisualKeywordPair maps a localized appearance keyword to an English visual prompt phrase.
type VisualKeywordPair struct {
	Keyword string `json:"kw"`
	English string `json:"en"`
	Reason  string `json:"reason,omitempty"`
}

// ComfyUINodeConfig maps logical prompt/dimension/seed/output slots to ComfyUI API workflow node IDs.
type ComfyUINodeConfig struct {
	PositiveNodeID   string `json:"positive_node_id,omitempty"`
	NegativeNodeID   string `json:"negative_node_id,omitempty"`
	DimensionsNodeID string `json:"dimensions_node_id,omitempty"`
	SeedNodeID       string `json:"seed_node_id,omitempty"`
	OutputNodeID     string `json:"output_node_id,omitempty"`
}

// WorldVisualPipeline holds ComfyUI / Workers AI portrait prompt templates and style guardrails.
type VisualPipelineConfig struct {
	WorkflowTemplate         string              `json:"workflow_template"`
	WorkflowAPIJSON          map[string]any      `json:"workflow_api_json,omitempty"`
	ComfyUINodes             *ComfyUINodeConfig  `json:"comfyui_nodes,omitempty"`
	StyleLabel               string              `json:"style_label"`
	BasePositive             string              `json:"base_positive"`
	BaseNegative             string              `json:"base_negative"`
	PortraitPrefixEN         string              `json:"portrait_prefix_en"`
	DefaultFallbackSubjectEN string              `json:"default_fallback_subject_en"`
	DefaultAttireEN          string              `json:"default_attire_en"`
	AppearanceTraitKeywords  []VisualKeywordPair `json:"appearance_trait_keywords"`
	SceneTraitKeywords       []VisualKeywordPair `json:"scene_trait_keywords,omitempty"`
	AvatarChangeClues        []string            `json:"avatar_change_clues"`
	AvatarChangeDeltas       []VisualKeywordPair `json:"avatar_change_deltas"`
}

// WorldPack is the complete, genre-agnostic configuration bundle for a game world.
type WorldPack struct {
	ID                     string                        `json:"id"`
	Name                   string                        `json:"name"`
	DisplayName            string                        `json:"display_name"`
	Slug                   string                        `json:"slug"`
	Genre                  string                        `json:"genre"`
	Description            string                        `json:"description,omitempty"`
	IsActive               bool                          `json:"is_active"`
	DefaultLocale          string                        `json:"default_locale"`
	LocalizationTonePrompt string                        `json:"localization_tone_prompt"`
	DefaultActorLabel      string                        `json:"default_actor_label"`
	DefaultActorLabelEN    string                        `json:"default_actor_label_en"`
	DefaultOriginLabel     string                        `json:"default_origin_label"`
	DefaultOriginLabelEN   string                        `json:"default_origin_label_en"`
	DefaultRoomID          string                        `json:"default_room_id"`
	GenreRules             WorldGenreRules               `json:"genre_rules"`
	CalendarConfig         WorldCalendarConfig           `json:"calendar_config"`
	Races                  []WorldRace                   `json:"races"`
	OccupationBaselines    map[string]OccupationBaseline `json:"occupation_baselines"`
	StartingCharacterPolicy StartingCharacterPolicy      `json:"starting_character_policy"`
	VisualPipeline         VisualPipelineConfig          `json:"visual_pipeline"`
}

// FindRace looks up a race by key, label, or localized translation.
func (w WorldPack) FindRace(race string) (WorldRace, bool) {
	needle := strings.TrimSpace(race)
	if needle == "" {
		return WorldRace{}, false
	}
	for _, r := range w.Races {
		if strings.EqualFold(strings.TrimSpace(r.Key), needle) || strings.EqualFold(strings.TrimSpace(r.Label), needle) {
			return r, true
		}
		for _, tr := range r.Translations {
			if strings.EqualFold(strings.TrimSpace(tr), needle) {
				return r, true
			}
		}
	}
	return WorldRace{}, false
}

// IsCreatureRace reports whether the named race is configured as a non-sentient creature.
func (w WorldPack) IsCreatureRace(race string) bool {
	if r, ok := w.FindRace(race); ok {
		return r.IsCreature()
	}
	return false
}

// LifespanRangeForRace returns the configured base lifespan and ±variance min/max years for a race.
func (w WorldPack) LifespanRangeForRace(race string) (baseYears int, minYears int, maxYears int) {
	baseYears = 100
	variancePct := 20
	isCreature := false
	if r, ok := w.FindRace(race); ok {
		isCreature = r.IsCreature()
		if r.NaturalLifespanYears > 0 {
			baseYears = r.NaturalLifespanYears
		}
		if r.LifespanVariancePct > 0 {
			variancePct = r.LifespanVariancePct
		}
	}
	delta := (baseYears * variancePct) / 100
	if delta < 1 {
		delta = 1
	}
	minFloor := 20
	if isCreature || baseYears < 25 {
		minFloor = 1
	}
	minYears = baseYears - delta
	if minYears < minFloor {
		minYears = minFloor
	}
	maxYears = baseYears + delta
	if maxYears < minYears {
		maxYears = minYears
	}
	return baseYears, minYears, maxYears
}

// RaceVisualTraits returns the world-configured visual description for a race.
func (w WorldPack) RaceVisualTraits(race string) string {
	if r, ok := w.FindRace(race); ok {
		if strings.TrimSpace(r.VisualTraits) != "" {
			return r.VisualTraits
		}
		if strings.TrimSpace(r.PublicDescription) != "" {
			return r.PublicDescription
		}
	}
	return ""
}

// RaceVisualPromptEN returns the English image-generation description for a race.
func (w WorldPack) RaceVisualPromptEN(race string) string {
	if r, ok := w.FindRace(race); ok && strings.TrimSpace(r.VisualPromptEN) != "" {
		return r.VisualPromptEN
	}
	if len(w.Races) > 0 && strings.TrimSpace(w.Races[0].VisualPromptEN) != "" {
		return w.Races[0].VisualPromptEN
	}
	return "humanoid"
}

// DefaultRaceLabel returns the world's primary default race label.
func (w WorldPack) DefaultRaceLabel() string {
	if len(w.Races) > 0 && strings.TrimSpace(w.Races[0].Label) != "" {
		return w.Races[0].Label
	}
	return "人類"
}

// CanonicalEraLabel returns the world's canonical calendar era label (e.g., 星歷 / 銀河曆).
func (w WorldPack) CanonicalEraLabel() string {
	if strings.TrimSpace(w.CalendarConfig.CanonicalEraLabel) != "" {
		return strings.TrimSpace(w.CalendarConfig.CanonicalEraLabel)
	}
	for _, era := range w.CalendarConfig.Eras {
		if era.IsCanonical && strings.TrimSpace(era.EraLabel) != "" {
			return strings.TrimSpace(era.EraLabel)
		}
	}
	return "星歷"
}

// CalendarMap returns all eras indexed by ID.
func (w WorldPack) CalendarMap() map[string]CalendarConfig {
	out := make(map[string]CalendarConfig, len(w.CalendarConfig.Eras))
	for _, era := range w.CalendarConfig.Eras {
		if era.ID != "" {
			out[era.ID] = era
		}
	}
	return out
}

// CalendarByID resolves a calendar configuration by ID, falling back to default scene or canonical era.
func (w WorldPack) CalendarByID(calID string) CalendarConfig {
	cals := w.CalendarMap()
	if calID != "" {
		if c, ok := cals[calID]; ok {
			return c
		}
	}
	if w.GenreRules.DefaultScene.CalendarID != "" {
		if c, ok := cals[w.GenreRules.DefaultScene.CalendarID]; ok {
			return c
		}
	}
	for _, era := range w.CalendarConfig.Eras {
		if era.IsCanonical {
			return era
		}
	}
	return CalendarConfig{
		ID:          fallbackNonEmpty(w.CalendarConfig.CanonicalID, "canonical"),
		Name:        fallbackNonEmpty(w.CalendarConfig.CanonicalName, w.CanonicalEraLabel()),
		EraLabel:    w.CanonicalEraLabel(),
		YearOffset:  0,
		IsCanonical: true,
	}
}

// DefaultStartTime returns the world's configured starting calendar time.
func (w WorldPack) DefaultStartTime() StarTime {
	st := w.CalendarConfig.DefaultStartTime
	if st.Year == 0 && st.Month == 0 && st.Day == 0 {
		return DefaultStarTime()
	}
	return st.Normalize()
}

// ActorFallbackLabel returns the default anonymous actor label for this world.
func (w WorldPack) ActorFallbackLabel() string {
	return fallbackNonEmpty(w.DefaultActorLabel, "無名旅人")
}

// OriginFallbackLabel returns the default starting origin/role label for this world.
func (w WorldPack) OriginFallbackLabel() string {
	return fallbackNonEmpty(w.DefaultOriginLabel, "旅人")
}

// AppearanceNotesFallback returns the default appearance notes for this world.
func (w WorldPack) AppearanceNotesFallback() string {
	return fallbackNonEmpty(w.StartingCharacterPolicy.DefaultAppearanceNotes, "一般長相")
}

// EffectiveWeatherCatalog returns the WorldPack's weather presets or the medieval default catalog.
func (w WorldPack) EffectiveWeatherCatalog() []WeatherPreset {
	if len(w.GenreRules.WeatherCatalog) > 0 {
		return w.GenreRules.WeatherCatalog
	}
	return DefaultMedievalWeatherCatalog()
}

// FindWeatherPreset resolves a canonical weather preset from a key, label, translation, or keyword.
func (w WorldPack) FindWeatherPreset(raw string) (WeatherPreset, bool) {
	needle := strings.ToLower(strings.TrimSpace(raw))
	if needle == "" {
		return WeatherPreset{}, false
	}
	cat := w.EffectiveWeatherCatalog()
	for _, p := range cat {
		if strings.EqualFold(p.Key, needle) || strings.EqualFold(p.Label, needle) {
			return p, true
		}
		for _, tr := range p.Translations {
			if strings.EqualFold(strings.TrimSpace(tr), needle) {
				return p, true
			}
		}
	}
	// Keyword substring match (longest keyword first to prefer specific variants like 狂風暴雪 over 狂風)
	var best *WeatherPreset
	bestLen := 0
	for i := range cat {
		p := &cat[i]
		for _, kw := range p.Keywords {
			k := strings.ToLower(strings.TrimSpace(kw))
			if k != "" && strings.Contains(needle, k) && len(k) > bestLen {
				best = p
				bestLen = len(k)
			}
		}
	}
	if best != nil {
		return *best, true
	}
	return WeatherPreset{}, false
}

// ResolveWeatherDuration resolves a Star Calendar weather duration in minutes clamped within [Min, Max].
func (w WorldPack) ResolveWeatherDuration(preset WeatherPreset, requestedMinutes int, seed int64) int {
	minDur := preset.MinDurationMinutes
	maxDur := preset.MaxDurationMinutes
	if minDur <= 0 {
		minDur = 60
	}
	if maxDur < minDur {
		maxDur = minDur
	}
	if requestedMinutes > 0 {
		if requestedMinutes < minDur {
			return minDur
		}
		if requestedMinutes > maxDur {
			return maxDur
		}
		return requestedMinutes
	}
	if seed != 0 && maxDur > minDur {
		absSeed := seed
		if absSeed < 0 {
			absSeed = -absSeed
		}
		return minDur + int(absSeed%int64(maxDur-minDur+1))
	}
	if preset.DefaultDurationMinutes >= minDur && preset.DefaultDurationMinutes <= maxDur {
		return preset.DefaultDurationMinutes
	}
	return (minDur + maxDur) / 2
}

// IsOutOfWorldText reports whether text violates the WorldPack's forbidden concepts list.
func (w WorldPack) IsOutOfWorldText(text string) bool {
	if len(w.GenreRules.ForbiddenConcepts) == 0 {
		return false
	}
	lower := strings.ToLower(text)
	for _, kw := range w.GenreRules.ForbiddenConcepts {
		trimmed := strings.ToLower(strings.TrimSpace(kw))
		if trimmed != "" && strings.Contains(lower, trimmed) {
			return true
		}
	}
	return false
}

// IsNonLocationNoun reports whether a candidate phrase is a furniture/prop noun rather than a location.
func (w WorldPack) IsNonLocationNoun(candidate string) bool {
	for _, nonLoc := range w.GenreRules.NonLocationNouns {
		if nonLoc != "" && (candidate == nonLoc || strings.Contains(candidate, nonLoc)) {
			return true
		}
	}
	return false
}

// BuildDefaultRoomBaseline derives a RoomBaseline for a room in this WorldPack.
func (w WorldPack) BuildDefaultRoomBaseline(roomID string) RoomBaseline {
	// Keep existing Taleweaving sub-room presets when running world_medieval and no DB room row exists yet
	if w.ID == DefaultWorldID {
		switch roomID {
		case "forest-1", "tower-1":
			return DefaultRoomBaseline(roomID)
		}
	}
	ds := w.GenreRules.DefaultScene
	cal := w.CalendarByID(ds.CalendarID)
	return RoomBaseline{
		Location:   fallbackNonEmpty(ds.Location, "起始據點"),
		Weather:    fallbackNonEmpty(ds.Weather, "平靜"),
		Atmosphere: fallbackNonEmpty(ds.Atmosphere, "安靜沉穩"),
		RegionID:   ds.RegionID,
		RegionName: ds.RegionName,
		Calendar:   cal,
	}
}

// EffectiveInitialResidents returns the world's initial resident NPCs, supporting both initial_residents and legacy default_npcs payloads.
func (w WorldPack) EffectiveInitialResidents() []WorldDefaultNPC {
	if len(w.GenreRules.InitialResidents) > 0 {
		return w.GenreRules.InitialResidents
	}
	return w.GenreRules.DefaultNPCs
}

// BuildInitialNPCs instantiates domain.NPC slices from the WorldPack's initial residents template.
// There is no privileged "shared default NPC" special case: initial residents are regular single-timeline
// world individuals whose location-time presence is governed by world_entity_states.
func (w WorldPack) BuildInitialNPCs(sceneLocation string) []NPC {
	residents := w.EffectiveInitialResidents()
	out := make([]NPC, 0, len(residents))
	defaultStartTs := w.DefaultStartTime().ToTimestamp()
	for _, tpl := range residents {
		var prof *NPCPersonalityProfile
		if tpl.PersonalityProfile != nil {
			cp := *tpl.PersonalityProfile
			cp.Traits = append([]string(nil), tpl.PersonalityProfile.Traits...)
			cp.NormalizeDimensions()
			prof = &cp
		}
		home := fallbackNonEmpty(tpl.HomeLocation, sceneLocation)
		loc := home
		isCompanion := tpl.Mobility == NPCMobilityCompanion
		present := isCompanion || strings.EqualFold(strings.TrimSpace(home), strings.TrimSpace(sceneLocation))
		if isCompanion {
			loc = sceneLocation
		}
		race := fallbackNonEmpty(tpl.Race, w.DefaultRaceLabel())
		baseLifespan, _, _ := w.LifespanRangeForRace(race)
		lifespan := tpl.NaturalLifespanYears
		if lifespan <= 0 {
			lifespan = baseLifespan
		}
		age := tpl.AgeAtSpawn
		if age <= 0 {
			age = 30
		}
		birthTs := defaultStartTs - int64(age)*MinutesPerYear
		expectedDeathTs := birthTs + int64(lifespan)*MinutesPerYear

		var trMap map[string]string
		if len(tpl.Translations) > 0 {
			trMap = make(map[string]string, len(tpl.Translations))
			for k, v := range tpl.Translations {
				trMap[k] = v
			}
		}
		var charm *NPCCharmProfile
		if tpl.CharmProfile != nil {
			cp := *tpl.CharmProfile
			charm = &cp
		} else if matchedRace, ok := w.FindRace(race); ok {
			charm = &NPCCharmProfile{
				BaseAllure:   ClampScore0To100(matchedRace.BaseAllure),
				BasePresence: ClampScore0To100(matchedRace.BasePresence),
				BaseThreat:   ClampScore0To100(matchedRace.BaseThreat),
			}
		}
		sizeTier := NormalizeSizeTier(tpl.SizeTier)
		var raceRec WorldRace
		hasRace := false
		if matchedRace, ok := w.FindRace(race); ok {
			raceRec = matchedRace
			hasRace = true
			if strings.TrimSpace(tpl.SizeTier) == "" && strings.TrimSpace(matchedRace.SizeTier) != "" {
				sizeTier = NormalizeSizeTier(matchedRace.SizeTier)
			}
		}
		entityKind := NPCEntityKindSentient
		if hasRace && raceRec.IsCreature() {
			entityKind = NPCEntityKindCreature
		}
		adultH := tpl.AdultHeightCM
		adultW := tpl.AdultWeightKG
		var baseAttrs *CoreAttributes
		if tpl.BaseAttributes != nil {
			cp := *tpl.BaseAttributes
			baseAttrs = &cp
		}
		if adultH <= 0 || adultW <= 0 || baseAttrs == nil {
			rH, rW, rAttrs := RollAttributesAndPhysical(raceRec, entityKind, tpl.RPGClass, tpl.BodyType, tpl.ID, nil)
			if adultH <= 0 {
				adultH = rH
			}
			if adultW <= 0 {
				adultW = rW
			}
			if baseAttrs == nil {
				baseAttrs = &rAttrs
			}
		}
		var appProf *AppearanceProfile
		if tpl.AppearanceProfile != nil {
			appProf = cloneAppearanceProfile(tpl.AppearanceProfile)
		} else {
			p, _ := RollAppearanceProfile(raceRec, entityKind, tpl.Gender, tpl.BodyType, tpl.AppearanceSummary, adultH, tpl.ID, nil, tpl.InitialMutableAppearance)
			appProf = &p
		}
		var initMut *MutableAppearanceState
		if tpl.InitialMutableAppearance != nil {
			cp := *tpl.InitialMutableAppearance
			initMut = &cp
		}
		out = append(out, NPC{
			ID:                         tpl.ID,
			WorldID:                    w.ID,
			CanonicalName:              tpl.CanonicalName,
			Name:                       tpl.Name,
			Translations:               trMap,
			Race:                       race,
			Gender:                     tpl.Gender,
			BodyType:                   tpl.BodyType,
			SizeTier:                   sizeTier,
			AdultHeightCM:              adultH,
			AdultWeightKG:              adultW,
			BaseAttributes:             baseAttrs,
			AppearanceProfile:          appProf,
			EntityKind:                 entityKind,
			CanSpeak:                   BoolPtr(entityKind != NPCEntityKindCreature),
			AgeAtSpawn:                 age,
			BirthStarTimestamp:         birthTs,
			NaturalLifespanYears:       lifespan,
			ExpectedDeathStarTimestamp: expectedDeathTs,
			RPGClass:                   fallbackNonEmpty(tpl.RPGClass, w.OriginFallbackLabel()),
			AvatarURL:                  tpl.AvatarURL,
			PersonaPrompt:              tpl.PersonaPrompt,
			SpeakingStyle:              tpl.SpeakingStyle,
			OutwardDemeanor:            tpl.OutwardDemeanor,
			InnerMotivation:            tpl.InnerMotivation,
			LifeGoal:                   tpl.LifeGoal,
			CurrentActivity:            tpl.CurrentActivity,
			ActivityState:              tpl.ActivityState,
			Mobility:                   fallbackNonEmpty(tpl.Mobility, NPCMobilityAnchored),
			HomeLocation:               home,
			AppearanceSummary:          tpl.AppearanceSummary,
			AppearanceSeedPrompt:       tpl.AppearanceSeedPrompt,
			InitialAttireEN:            tpl.InitialAttireEN,
			InitialMutableAppearance:   initMut,
			VisualSeed:                 tpl.VisualSeed,
			Location:                   loc,
			IsActive:                   present,
			IsEngaged:                  present,
			Mood:                       fallbackNonEmpty(tpl.Mood, "平靜"),
			PersonalityProfile:         prof,
			CharmProfile:               charm,
		})
	}
	return out
}

// BuildDefaultNPCs is a compatibility alias for BuildInitialNPCs.
func (w WorldPack) BuildDefaultNPCs(sceneLocation string) []NPC {
	return w.BuildInitialNPCs(sceneLocation)
}

// EstimateRepairCostCopper computes a deterministic repair quote in base copper units
// from WorldPack.GenreRules.RepairPricing, item base value, and current condition score.
func (w WorldPack) EstimateRepairCostCopper(itemBaseValue int64, currentCondition int) int64 {
	minFee := int64(5)
	mult := 0.5
	defaultBase := int64(60)
	targetCond := 100
	if p := w.GenreRules.RepairPricing; p != nil {
		if p.MinFeeCopper > 0 {
			minFee = p.MinFeeCopper
		}
		if p.BaseValueMultiplier > 0 {
			mult = p.BaseValueMultiplier
		}
		if p.DefaultItemBaseValue > 0 {
			defaultBase = p.DefaultItemBaseValue
		}
		if p.TargetConditionScore > 0 && p.TargetConditionScore <= 100 {
			targetCond = p.TargetConditionScore
		}
	}
	baseVal := itemBaseValue
	if baseVal <= 0 {
		baseVal = defaultBase
	}
	cond := currentCondition
	if cond < 0 {
		cond = 0
	}
	if cond >= targetCond {
		return minFee
	}
	damageRatio := float64(targetCond-cond) / 100.0
	cost := int64(math.Ceil(float64(baseVal) * damageRatio * mult))
	if cost < minFee {
		cost = minFee
	}
	return cost
}

// SeasonForMonth resolves a season label using the WorldPack's calendar_config.seasons.
func (w WorldPack) SeasonForMonth(month int) string {
	for _, s := range w.CalendarConfig.Seasons {
		for _, m := range s.Months {
			if m == month && s.Label != "" {
				return s.Label
			}
		}
	}
	return StarTime{Year: 1, Month: month, Day: 1}.Season()
}

// FormatStarTime formats a StarTime using this WorldPack's canonical era label and optional local calendar.
func (w WorldPack) FormatStarTime(st StarTime, cal *CalendarConfig) string {
	return FormatStarTimeWithEra(st, w.CanonicalEraLabel(), cal)
}

// FormatStarTimeShort formats a StarTime without local era suffix using this WorldPack's canonical era label.
func (w WorldPack) FormatStarTimeShort(st StarTime) string {
	norm := st.Normalize()
	return fmt.Sprintf("%s %d 月 %d 日 %02d:%02d",
		FormatCanonicalYear(norm.Year, w.CanonicalEraLabel()),
		norm.Month, norm.Day, norm.Hour, norm.Minute)
}

func fallbackNonEmpty(v, fb string) string {
	if strings.TrimSpace(v) == "" {
		return fb
	}
	return v
}
