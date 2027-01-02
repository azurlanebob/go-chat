package domain

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/oklog/ulid/v2"
)

const EngineName = "go"

// AppVersion holds the deployed SemVer tag injected at build time via ldflags.
var AppVersion = "dev"

type SenderType string

const (
	SenderUser     SenderType = "user"
	SenderNPC      SenderType = "npc"
	SenderNarrator SenderType = "narrator"
)

const (
	BeatNarrator   = "narrator"
	BeatDialogue   = "dialogue"
	BeatActionOnly = "action_only"
	BeatInterrupt  = "interrupt"
)

const (
	CardStatusConfirmed  = "confirmed"
	CardStatusSuspected  = "suspected"
	CardStatusHistorical = "historical"
)

type SceneSnapshot struct {
	WorldID                      string                  `json:"world_id,omitempty"`
	LocationID                   string                  `json:"location_id,omitempty"`
	Location                     string                  `json:"location,omitempty"`
	LocationSubtitle             string                  `json:"location_subtitle,omitempty"`
	LocationSubtitleTranslations map[string]string       `json:"location_subtitle_translations,omitempty"`
	LocationTranslations         map[string]string       `json:"location_translations,omitempty"`
	LocationStatus               string                  `json:"location_status,omitempty"`
	LocationStatusLabel          string                  `json:"location_status_label,omitempty"`
	LocationSummary              string                  `json:"location_summary,omitempty"`
	LocationVisualURL            string                  `json:"location_visual_url,omitempty"`
	MapIcon                      string                  `json:"map_icon,omitempty"`
	PosX                         int64                   `json:"pos_x"`
	PosY                         int64                   `json:"pos_y"`
	PosZ                         int64                   `json:"pos_z"`
	LastHeading                  string                  `json:"last_heading,omitempty"`
	TravelMode                   string                  `json:"travel_mode,omitempty"`
	LocationDescription          string                  `json:"location_description,omitempty"`
	VisibleObjects               []VisibleLocationObject `json:"visible_objects,omitempty"`
	Weather                    string                  `json:"weather,omitempty"`
	WeatherTranslations        map[string]string       `json:"weather_translations,omitempty"`
	WeatherEndsAtStarTimestamp int64                   `json:"weather_ends_at_star_timestamp,omitempty"`
	TimeOfDay            string                  `json:"time_of_day,omitempty"`
	Atmosphere           string                  `json:"atmosphere,omitempty"`
	StarTime             *StarTime               `json:"star_time,omitempty"`
	StarTimestamp        int64                   `json:"star_timestamp,omitempty"`
	Season               string                  `json:"season,omitempty"`
	RegionID             string                  `json:"region_id,omitempty"`
	RegionName           string                  `json:"region_name,omitempty"`
	CalendarID           string                  `json:"calendar_id,omitempty"`
	CalendarName         string                  `json:"calendar_name,omitempty"`
	CalendarYearOffset   int                     `json:"calendar_year_offset,omitempty"`
	LocalYear            int                     `json:"local_year,omitempty"`
	BeatType             string                  `json:"beat_type,omitempty"`
}

type Message struct {
	ID                 string         `json:"id"`
	WorldID            string         `json:"world_id,omitempty"`
	RoomID             string         `json:"room_id"`
	ChapterID          string         `json:"chapter_id,omitempty"`
	SenderType         SenderType     `json:"sender_type"`
	EntryType          string         `json:"entry_type,omitempty"`
	BeatType           string         `json:"beat_type,omitempty"`
	SenderID           string         `json:"sender_id"`
	SenderName         *string        `json:"sender_name"`
	CharacterID        string         `json:"character_id,omitempty"`
	SourceLocale       string         `json:"source_locale,omitempty"`
	Content            string         `json:"content"`
	OriginalContent    *string        `json:"original_content,omitempty"`
	CanonicalContent   string         `json:"canonical_content,omitempty"`
	Locale             string         `json:"locale,omitempty"`
	IsTranslated       bool           `json:"is_translated,omitempty"`
	TranslationPending bool           `json:"translation_pending,omitempty"`
	AttachmentURL      *string        `json:"attachment_url"`
	SenderAvatarURL    *string        `json:"sender_avatar_url,omitempty"`
	SceneSnapshot      *SceneSnapshot `json:"scene_snapshot"`
	StarTimestamp      int64          `json:"star_timestamp,omitempty"`
	CreatedAt          string         `json:"created_at"`
}

// EffectiveText returns Content when populated, falling back to OriginalContent
// for native non-English messages whose async Canonical English backfill is pending.
func (m Message) EffectiveText() string {
	if strings.TrimSpace(m.Content) != "" {
		return m.Content
	}
	if m.OriginalContent != nil {
		return *m.OriginalContent
	}
	return ""
}

// DisplayContentForLocale returns the best available text for targetLocale without
// triggering a remote translation call.
func (m Message) DisplayContentForLocale(targetLocale string) string {
	target := NormalizeLocale(targetLocale)
	source := NormalizeLocale(m.SourceLocale)
	if m.SourceLocale == "" {
		source = DefaultLocale
	}
	if source == target && m.OriginalContent != nil && strings.TrimSpace(*m.OriginalContent) != "" {
		return *m.OriginalContent
	}
	if strings.TrimSpace(m.Content) != "" {
		return m.Content
	}
	if m.OriginalContent != nil {
		return *m.OriginalContent
	}
	return ""
}

// ResolveMessageForLocale projects a stored Message (Canonical English and/or original_content)
// into the viewer's target locale without mutating the underlying DB record.
func ResolveMessageForLocale(msg Message, viewerLocale, translatedContent string) Message {
	viewer := NormalizeLocale(viewerLocale)
	source := NormalizeLocale(msg.SourceLocale)
	if msg.SourceLocale == "" {
		source = DefaultLocale
	}
	canonical := msg.Content
	if msg.CanonicalContent != "" {
		canonical = msg.CanonicalContent
	}
	orig := ""
	if msg.OriginalContent != nil {
		orig = *msg.OriginalContent
	}

	resolved := msg
	resolved.SourceLocale = source
	resolved.CanonicalContent = canonical
	resolved.IsTranslated = false
	resolved.TranslationPending = false

	switch {
	case source == viewer && orig != "":
		resolved.Content = orig
		resolved.Locale = viewer
	case viewer == DefaultLocale:
		if source == DefaultLocale && orig == "" && ContainsNonEnglishScript(canonical) {
			resolved.OriginalContent = StrPtr(canonical)
			if translatedContent != "" {
				resolved.Content = translatedContent
				resolved.Locale = DefaultLocale
				resolved.IsTranslated = true
			} else {
				resolved.Content = canonical
				resolved.Locale = DefaultLocale
				resolved.TranslationPending = true
			}
		} else if canonical == "" && orig != "" && source != DefaultLocale {
			if translatedContent != "" {
				resolved.Content = translatedContent
				resolved.CanonicalContent = translatedContent
				resolved.Locale = DefaultLocale
				resolved.IsTranslated = true
			} else {
				resolved.Content = orig
				resolved.Locale = source
				resolved.TranslationPending = true
			}
		} else {
			resolved.Content = canonical
			resolved.Locale = DefaultLocale
			resolved.IsTranslated = source != DefaultLocale
		}
	case translatedContent != "":
		resolved.Content = translatedContent
		resolved.Locale = viewer
		resolved.IsTranslated = true
	case source == viewer:
		resolved.Content = canonical
		resolved.Locale = viewer
	default:
		if canonical != "" {
			resolved.Content = canonical
			resolved.Locale = DefaultLocale
		} else {
			resolved.Content = orig
			resolved.Locale = source
		}
		resolved.TranslationPending = true
	}

	return resolved
}

// ContainsNonEnglishScript reports whether text contains CJK/Hangul/Cyrillic characters,
// used to detect legacy pre-i18n non-English rows whose source_locale defaulted to "en".
func ContainsNonEnglishScript(s string) bool {
	for _, r := range s {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Cyrillic) {
			return true
		}
	}
	return false
}

type MessagesMeta struct {
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
	CacheHit   bool    `json:"cache_hit"`
	Engine     string  `json:"engine"`
}

type MessagesResponse struct {
	Data []Message    `json:"data"`
	Meta MessagesMeta `json:"meta"`
}

type LLMProviderHealth struct {
	Name               string `json:"name"`
	Model              string `json:"model"`
	Healthy            bool   `json:"healthy"`
	CooldownRemainingS int    `json:"cooldown_remaining_sec,omitempty"`
}

// LLMProviderConfig represents a dynamic LLM routing entry loaded from TiDB llm_providers.
// Secret tokens and internal tunnel URLs are never stored in DB; only Infisical env key names are stored.
type LLMProviderConfig struct {
	ID          string         `json:"id"`
	ProviderKey string         `json:"provider_key"`
	DisplayName string         `json:"display_name"`
	Tier        string         `json:"tier"`   // cloud_free | local
	Driver      string         `json:"driver"` // openai_compatible | ollama | gemini
	BaseURL     string         `json:"base_url,omitempty"`
	BaseURLEnv  string         `json:"base_url_env,omitempty"`
	APIKeyEnv   string         `json:"api_key_env,omitempty"`
	Model       string         `json:"model"`
	SortOrder   int            `json:"sort_order"`
	IsEnabled   bool           `json:"is_enabled"`
	TimeoutSec  int            `json:"timeout_sec,omitempty"`
	CooldownSec int            `json:"cooldown_sec,omitempty"`
	Options     map[string]any `json:"options,omitempty"`
}

type LLMStatusSnapshot struct {
	ActiveProvider string              `json:"active_provider"`
	ActiveModel    string              `json:"active_model"`
	FallbackActive bool                `json:"fallback_active"`
	Chain          []LLMProviderHealth `json:"chain"`
}

type HealthResponse struct {
	Status    string             `json:"status"`
	Service   string             `json:"service"`
	Engine    string             `json:"engine"`
	Version   string             `json:"version,omitempty"`
	Timestamp string             `json:"timestamp"`
	LLM       *LLMStatusSnapshot `json:"llm,omitempty"`
}

const (
	KnowledgeVisibilityCharacter = "character"
	KnowledgeVisibilityWorld     = "world"
)

type NPCAnomaly struct {
	Dimension      string `json:"dimension"`
	Direction      string `json:"direction"`
	Offset         int    `json:"offset"`
	BaselineRange  [2]int `json:"baseline_range"`
	Value          int    `json:"value"`
	BackstoryEN    string `json:"backstory_en"`
	BackstoryLocal string `json:"backstory_local,omitempty"`
}

type NPCPersonalityProfile struct {
	Courage        int      `json:"courage,omitempty"`
	Suspicion      int      `json:"suspicion,omitempty"`
	Proactivity    int      `json:"proactivity,omitempty"`
	Altruism       int      `json:"altruism,omitempty"`
	Extroversion   int      `json:"extroversion,omitempty"`
	Directness     int      `json:"directness"`
	Integrity      int      `json:"integrity"`
	HasIntegrity   bool     `json:"-"`
	SuspicionLevel int      `json:"suspicion_level,omitempty"`
	Warmth         int      `json:"warmth,omitempty"`
	Curiosity      int      `json:"curiosity,omitempty"`
	SurfacePersona string   `json:"surface_persona,omitempty"`
	Traits         []string `json:"traits,omitempty"`
}

// EffectivePersonality holds target-adjusted 7-dimension traits computed at runtime
// without mutating the NPC's baseline stranger personality profile.
type EffectivePersonality struct {
	Courage      int `json:"courage"`
	Suspicion    int `json:"suspicion"`
	Proactivity  int `json:"proactivity"`
	Altruism     int `json:"altruism"`
	Extroversion int `json:"extroversion"`
	Directness   int `json:"directness"`
	Integrity    int `json:"integrity"`
	AffinityMod  int `json:"affinity_mod"`
}

// EffectiveSuspicion returns the canonical 0-100 suspicion score, supporting both 6-dim and legacy 4-dim profiles.
func (p *NPCPersonalityProfile) EffectiveSuspicion() int {
	if p == nil {
		return 50
	}
	if p.Suspicion > 0 {
		return p.Suspicion
	}
	if p.SuspicionLevel > 0 {
		return p.SuspicionLevel
	}
	return 50
}

// NormalizeDimensions ensures legacy 4-dimension and canonical 6-dimension personality fields are populated consistently.
func (p *NPCPersonalityProfile) NormalizeDimensions() {
	if p == nil {
		return
	}
	if p.Suspicion == 0 && p.SuspicionLevel > 0 {
		p.Suspicion = p.SuspicionLevel
	}
	if p.SuspicionLevel == 0 && p.Suspicion > 0 {
		p.SuspicionLevel = p.Suspicion
	}
	if p.Altruism == 0 && p.Warmth > 0 {
		p.Altruism = p.Warmth
	}
	if p.Extroversion == 0 && p.Warmth > 0 {
		p.Extroversion = p.Warmth
	}
	if p.Proactivity == 0 && p.Curiosity > 0 {
		p.Proactivity = p.Curiosity
	}
	if p.Courage == 0 {
		p.Courage = 50
	}
	if !p.HasIntegrity && p.Integrity == 0 {
		p.Integrity = 55
	}
	p.Integrity = ClampScore0To100(p.Integrity)
	if p.Directness < 40 && strings.TrimSpace(p.SurfacePersona) == "" &&
		(p.Directness > 0 || p.Courage > 0 || p.Suspicion > 0 || p.Altruism > 0 || p.Extroversion > 0 || p.Proactivity > 0 || p.Integrity > 0) {
		p.SurfacePersona = "面具圓滑、言詞保留"
	}
}

// UnmarshalJSON tracks whether "integrity" was explicitly serialized so explicit 0 values are preserved
// while legacy 6-dimension JSON payloads automatically backfill integrity to 55.
func (p *NPCPersonalityProfile) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	type rawNPCPersonalityProfile NPCPersonalityProfile
	var raw rawNPCPersonalityProfile
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err == nil {
		if _, ok := fields["integrity"]; ok {
			raw.HasIntegrity = true
		}
	}
	*p = NPCPersonalityProfile(raw)
	return nil
}

const (
	ActorTypeNPC       = "npc"
	ActorTypeCharacter = "character"

	AvatarTriggerInitialSpawn      = "initial_spawn"
	AvatarTriggerEquipmentChanged  = "equipment_changed"
	AvatarTriggerAppearanceChanged = "appearance_changed"
)

type ActorAvatar struct {
	ID                     string    `json:"id"`
	WorldID                string    `json:"world_id,omitempty"`
	ActorType              string    `json:"actor_type,omitempty"`
	ActorID                string    `json:"actor_id,omitempty"`
	NPCID                  string    `json:"npc_id,omitempty"`
	EffectiveStarTime      *StarTime `json:"effective_star_time,omitempty"`
	EffectiveStarTimestamp int64     `json:"effective_star_timestamp"`
	ImageURL               string    `json:"image_url"`
	VisualPrompt           string    `json:"visual_prompt,omitempty"`
	AppearanceDelta        string    `json:"appearance_delta,omitempty"`
	TriggerReason          string    `json:"trigger_reason"`
	SourceMessageID        string    `json:"source_message_id,omitempty"`
	CreatedAt              string    `json:"created_at,omitempty"`
}

// NPCAvatar is an alias to the unified ActorAvatar timeline model.
type NPCAvatar = ActorAvatar

type NPCCharmProfile struct {
	BaseAllure   int `json:"base_allure"`
	BasePresence int `json:"base_presence"`
	BaseThreat   int `json:"base_threat"`
}

const (
	SizeTierTiny     = "tiny"
	SizeTierSmall    = "small"
	SizeTierMedium   = "medium"
	SizeTierLarge    = "large"
	SizeTierHuge     = "huge"
	SizeTierColossal = "colossal"
)

// ClampScore0To100 clamps any 0..100 attribute score into valid bounds.
func ClampScore0To100(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// NormalizeSizeTier normalizes a size tier into the locked enum set (tiny..colossal), defaulting to medium.
func NormalizeSizeTier(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SizeTierTiny, "微型":
		return SizeTierTiny
	case SizeTierSmall, "小型":
		return SizeTierSmall
	case SizeTierMedium, "中型":
		return SizeTierMedium
	case SizeTierLarge, "大型":
		return SizeTierLarge
	case SizeTierHuge, "巨型":
		return SizeTierHuge
	case SizeTierColossal, "超巨型":
		return SizeTierColossal
	default:
		return SizeTierMedium
	}
}

type NPCIdentityTimelineEntry struct {
	EffectiveStarTimestamp int64             `json:"effective_star_timestamp"`
	Name                   string            `json:"name"`
	CanonicalName          string            `json:"canonical_name,omitempty"`
	Translations           map[string]string `json:"translations,omitempty"`
	Aliases                []string          `json:"aliases,omitempty"`
	SourceMessageID        string            `json:"source_message_id,omitempty"`
}

const (
	CompanionTierQuest  = "quest_companion"
	CompanionTierBonded = "bonded_companion"

	ErrandStatusTravelingToErrand  = "traveling_to_errand"
	ErrandStatusAtErrand           = "at_errand"
	ErrandStatusTravelingToReunion = "traveling_to_reunion"
	ErrandStatusWaitingReunion     = "waiting_reunion"
	ErrandStatusTimedOut           = "timed_out"
)

// NPCErrandView holds the safe, zero-jargon frontend projection for a split-up companion errand (UI Option B).
type NPCErrandView struct {
	Status                    string            `json:"status"`
	ErrandLocation            string            `json:"errand_location,omitempty"`
	ErrandLocationTranslations map[string]string `json:"errand_location_translations,omitempty"`
	ReunionLocation           string            `json:"reunion_location,omitempty"`
	ReunionLocationTranslations map[string]string `json:"reunion_location_translations,omitempty"`
}

// InitialNPCRelationSeed captures story-explicit initial NPC-to-NPC acquaintance seeded at spawn.
type InitialNPCRelationSeed struct {
	TargetNPCID         string `json:"target_npc_id"`
	TargetNPCName       string `json:"target_npc_name,omitempty"`
	AcquaintanceStatus  string `json:"acquaintance_status,omitempty"`
	InitialAffinity     *int   `json:"initial_affinity,omitempty"`
	InitialTrust        *int   `json:"initial_trust,omitempty"`
	RelationshipSummary string `json:"relationship_summary,omitempty"`
}

type NPC struct {
	ID                         string                     `json:"id"`
	WorldID                    string                     `json:"world_id,omitempty"`
	CanonicalName              string                     `json:"canonical_name,omitempty"`
	Name                       string                     `json:"name"`
	Translations               map[string]string          `json:"translations,omitempty"`
	Aliases                    []string                   `json:"aliases,omitempty"`
	NameTimeline               []NPCIdentityTimelineEntry `json:"name_timeline,omitempty"`
	Race                       string                     `json:"race,omitempty"`
	Gender                     string                 `json:"gender,omitempty"`
	BodyType                   string                 `json:"body_type,omitempty"`
	SizeTier                   string                 `json:"size_tier,omitempty"`
	AdultHeightCM              int                    `json:"-"`
	AdultWeightKG              int                    `json:"-"`
	BaseAttributes             *CoreAttributes        `json:"-"`
	AppearanceProfile          *AppearanceProfile     `json:"-"`
	EntityKind                 string                 `json:"entity_kind,omitempty"` // "sentient" | "creature"
	CanSpeak                   *bool                  `json:"can_speak,omitempty"`
	AgeAtSpawn                 int                    `json:"age_at_spawn,omitempty"`
	BirthStarTimestamp         int64                  `json:"birth_star_timestamp,omitempty"`
	NaturalLifespanYears       int                    `json:"natural_lifespan_years,omitempty"`
	ExpectedDeathStarTimestamp int64                  `json:"expected_death_star_timestamp,omitempty"`
	DeathStarTimestamp         int64                  `json:"death_star_timestamp,omitempty"`
	RPGClass                   string                 `json:"rpg_class,omitempty"`
	AvatarURL                  string                 `json:"avatar_url,omitempty"`
	Avatars                    []NPCAvatar            `json:"avatars,omitempty"`
	PersonaPrompt              string                 `json:"persona_prompt,omitempty"`
	SpeakingStyle              string                 `json:"speaking_style,omitempty"`
	OutwardDemeanor            string                 `json:"outward_demeanor,omitempty"`
	InnerMotivation            string                 `json:"inner_motivation,omitempty"`
	LifeGoal                   string                 `json:"life_goal,omitempty"`
	CurrentActivity            string                 `json:"current_activity,omitempty"`
	ShortTermGoal              string                 `json:"short_term_goal,omitempty"`
	ActivityState              string                 `json:"activity_state,omitempty"`
	SurfacePersona             string                 `json:"surface_persona,omitempty"`
	Anomalies                  []NPCAnomaly           `json:"anomalies,omitempty"`
	PersonalityProfile         *NPCPersonalityProfile `json:"personality_profile,omitempty"`
	CharmProfile               *NPCCharmProfile       `json:"charm_profile,omitempty"`
	Mobility                   string                 `json:"mobility,omitempty"` // "anchored" | "companion" | "transient"
	CompanionTier              string                 `json:"companion_tier,omitempty"`
	CompanionPurpose           string                 `json:"companion_purpose,omitempty"`
	MobilityProfile            *MobilityProfile       `json:"mobility_profile,omitempty"`
	ActiveTimeSlots            []string               `json:"active_time_slots,omitempty"`
	ActiveUntilStarTimestamp   int64                  `json:"active_until_star_timestamp,omitempty"`
	HomeLocation               string                 `json:"home_location,omitempty"`
	AppearanceSummary          string                 `json:"appearance_summary,omitempty"`
	AppearanceTranslations     map[string]string      `json:"appearance_translations,omitempty"`
	AppearanceSeedPrompt       string                 `json:"appearance_seed_prompt,omitempty"`
	InitialAttireEN            string                 `json:"initial_attire_en,omitempty"`
	VisualSeed                 int64                  `json:"visual_seed,omitempty"`
	IsDynamic                  bool                   `json:"is_dynamic,omitempty"`
	SpawnedRoomID              string                 `json:"spawned_room_id,omitempty"`
	CreatedByUserSub           string                 `json:"-"`
	CreatedByCharacterID       string                 `json:"-"`
	CanEdit                    bool                   `json:"can_edit,omitempty"`
	KnownByViewer              bool                   `json:"known_by_viewer,omitempty"`
	TrueName                   string                 `json:"-"`
	TrueCanonicalName          string                 `json:"-"`
	HiddenTrueNames            []string               `json:"-"`
	Location                   string                 `json:"location,omitempty"`
	IsActive                   bool                   `json:"is_active"`
	IsEngaged                  bool                   `json:"is_engaged"`
	SceneTier                  string                 `json:"scene_tier,omitempty"` // "focus" | "nearby" | "departed" | "errand"
	Errand                     *NPCErrandView         `json:"errand,omitempty"`
	Mood                       string                 `json:"mood,omitempty"`
	DiscoveredStarTimestamp    int64                  `json:"discovered_star_timestamp,omitempty"`
	DepartedStarTimestamp      int64                  `json:"departed_star_timestamp,omitempty"`

	// Backend-only transient fields populated on dynamic spawn or in-scene tracking.
	InitialAcquaintanceStatus string                   `json:"-"`
	InitialAffinity           *int                     `json:"-"`
	InitialRelationshipFact   string                   `json:"-"`
	InitialNPCRelations       []InitialNPCRelationSeed `json:"-"`
	InitialMutableAppearance  *MutableAppearanceState  `json:"-"`
	NeglectRounds             int                     `json:"-"`
	EngagedOrder              int64  `json:"-"`
	DepartedFromLocation      string `json:"-"`
	DepartedToLocation        string `json:"-"`

	// Immutable baseline snapshot captured prior to <= T timeline projection so re-projection
	// across different viewer timestamps/locales never mutates or leaks future identity/appearance.
	BaseIdentityCaptured  bool              `json:"-"`
	BaseName              string            `json:"-"`
	BaseCanonicalName     string            `json:"-"`
	BaseTranslations      map[string]string `json:"-"`
	BaseAppearanceSummary string            `json:"-"`
}

// CaptureBaseIdentity freezes the NPC's immutable initial identity and appearance baseline once
// before any <= T projection overrides are applied.
func (n *NPC) CaptureBaseIdentity() {
	if n == nil || n.BaseIdentityCaptured {
		return
	}
	n.BaseIdentityCaptured = true
	if len(n.NameTimeline) > 0 && n.NameTimeline[0].EffectiveStarTimestamp == 0 && strings.TrimSpace(n.NameTimeline[0].Name) != "" {
		n.BaseName = n.NameTimeline[0].Name
		n.BaseCanonicalName = n.NameTimeline[0].CanonicalName
		n.BaseAppearanceSummary = n.AppearanceSummary
		if len(n.NameTimeline[0].Translations) > 0 {
			n.BaseTranslations = make(map[string]string, len(n.NameTimeline[0].Translations))
			for k, v := range n.NameTimeline[0].Translations {
				n.BaseTranslations[k] = v
			}
		}
		return
	}
	n.BaseName = n.Name
	n.BaseCanonicalName = n.CanonicalName
	n.BaseAppearanceSummary = n.AppearanceSummary
	if len(n.Translations) > 0 {
		n.BaseTranslations = make(map[string]string, len(n.Translations))
		for k, v := range n.Translations {
			n.BaseTranslations[k] = v
		}
	}
}

// ResolveAvatarAt filters an actor's append-only avatar timeline strictly to
// effective_star_timestamp <= asOfStarTimestamp (when asOfStarTimestamp >= 0) and
// returns the active URL plus the causally safe slice.
func ResolveAvatarAt(avatars []ActorAvatar, asOfStarTimestamp int64) (string, []ActorAvatar) {
	if len(avatars) == 0 {
		return "", nil
	}
	filtered := make([]ActorAvatar, 0, len(avatars))
	for _, av := range avatars {
		if asOfStarTimestamp >= 0 && av.EffectiveStarTimestamp > asOfStarTimestamp {
			continue
		}
		// Strip internal prompt engineering before sending to client payloads
		clean := av
		clean.VisualPrompt = ""
		filtered = append(filtered, clean)
	}
	if len(filtered) == 0 {
		return "", nil
	}
	best := filtered[0]
	for _, av := range filtered[1:] {
		if av.EffectiveStarTimestamp > best.EffectiveStarTimestamp ||
			(av.EffectiveStarTimestamp == best.EffectiveStarTimestamp && av.ID > best.ID) {
			best = av
		}
	}
	return best.ImageURL, filtered
}

// ResolveNPCAvatarAt delegates to ResolveAvatarAt for NPC timelines.
func ResolveNPCAvatarAt(avatars []ActorAvatar, asOfStarTimestamp int64) (string, []ActorAvatar) {
	return ResolveAvatarAt(avatars, asOfStarTimestamp)
}

// SanitizeNPCForViewer strips unrevealed internal attributes (rpg_class, persona_prompt,
// life_goal, short_term_goal, surface_persona, anomalies, 6D personality scores, visual_seed)
// and enforces Star Calendar causality on avatars.
func SanitizeNPCForViewer(npc NPC, timeline []NPCAvatar, asOfStarTimestamp int64) NPC {
	out := npc
	out.EntityKind = npc.EffectiveEntityKind()
	canSpeak := npc.CanSpeakDialogue()
	out.CanSpeak = &canSpeak
	out.RPGClass = ""
	out.PersonaPrompt = ""
	out.SpeakingStyle = ""
	out.OutwardDemeanor = ""
	out.InnerMotivation = ""
	out.LifeGoal = ""
	out.CurrentActivity = ""
	out.ShortTermGoal = ""
	out.ActivityState = ""
	out.CompanionTier = ""
	out.CompanionPurpose = ""
	out.SurfacePersona = ""
	out.Anomalies = nil
	out.PersonalityProfile = nil
	out.CharmProfile = nil
	out.MobilityProfile = nil
	out.InitialAcquaintanceStatus = ""
	out.InitialAffinity = nil
	out.InitialRelationshipFact = ""
	out.AppearanceSeedPrompt = ""
	out.InitialAttireEN = ""
	out.VisualSeed = 0
	out.AdultHeightCM = 0
	out.AdultWeightKG = 0
	out.BaseAttributes = nil
	out.AppearanceProfile = nil
	out.AgeAtSpawn = 0
	out.BirthStarTimestamp = 0
	out.NaturalLifespanYears = 0
	out.ExpectedDeathStarTimestamp = 0
	out.DeathStarTimestamp = 0
	out.CreatedByUserSub = ""
	out.CreatedByCharacterID = ""
	out.CanEdit = false
	out.TrueName = ""
	out.TrueCanonicalName = ""
	out.HiddenTrueNames = nil

	source := timeline
	if len(source) == 0 {
		source = npc.Avatars
	}
	if len(source) > 0 {
		resolvedURL, filtered := ResolveNPCAvatarAt(source, asOfStarTimestamp)
		out.AvatarURL = resolvedURL
		out.Avatars = filtered
	} else {
		out.AvatarURL = ""
		out.Avatars = nil
	}
	return out
}

// InsightUnlockChecker reserves future RPG skill hooks (such as "Insight" / 洞察)
// to conditionally reveal hidden NPC attributes while keeping them strictly hidden by default.
type InsightUnlockChecker interface {
	CanRevealNPCInsights(characterID, npcID string) bool
}

// DefaultInsightUnlockChecker always hides internal NPC attributes (default behavior before skill system).
type DefaultInsightUnlockChecker struct{}

func (DefaultInsightUnlockChecker) CanRevealNPCInsights(_, _ string) bool {
	return false
}

// NPCInsightProjection represents the optional conditional insight view returned when
// InsightUnlockChecker authorizes revealing selected hidden traits to a specific character.
type NPCInsightProjection struct {
	Unlocked       bool         `json:"unlocked"`
	SurfacePersona string       `json:"surface_persona,omitempty"`
	ShortTermGoal  string       `json:"short_term_goal,omitempty"`
	Anomalies      []NPCAnomaly `json:"anomalies,omitempty"`
	Affinity       *int         `json:"affinity,omitempty"`
	ImpressionTags []string     `json:"impression_tags,omitempty"`
}

// BuildNPCInsightProjection returns an empty locked projection unless checker returns true.
func BuildNPCInsightProjection(npc NPC, rel *NPCPlayerRelationship, characterID string, checker InsightUnlockChecker) NPCInsightProjection {
	if checker == nil || !checker.CanRevealNPCInsights(characterID, npc.ID) {
		return NPCInsightProjection{Unlocked: false}
	}
	proj := NPCInsightProjection{
		Unlocked:       true,
		SurfacePersona: npc.SurfacePersona,
		ShortTermGoal:  npc.ShortTermGoal,
		Anomalies:      append([]NPCAnomaly(nil), npc.Anomalies...),
	}
	if rel != nil {
		aff := rel.Affinity
		proj.Affinity = &aff
		proj.ImpressionTags = append([]string(nil), rel.ImpressionTags...)
	}
	return proj
}

const (
	AcquaintanceStranger   = "stranger"
	AcquaintanceAcquainted = "acquainted"
	AcquaintanceFamiliar   = "familiar"
	AcquaintanceTrusted    = "trusted"
	AcquaintanceHostile    = "hostile"

	RelTargetCharacter = "character"
	RelTargetNPC       = "npc"

	MinAffinity         = -100
	MaxAffinity         = 100
	MaxAffinityDelta    = 20
	MinTrust            = -100
	MaxTrust            = 100
	MaxTrustDelta       = 20
	MaxRecentThoughts   = 3
	MinRecentEvents     = 5
	MaxRecentEvents     = 10
	DefaultRecentEvents = 8
)

// NPCPlayerRelationship tracks isolated per-(world, npc, target_type, target_id) familiarity,
// affinity, trust, subjective evaluation, agenda/hooks/debts, impression tags, and 1-3 round thoughts.
type NPCPlayerRelationship struct {
	ID                           string   `json:"id"`
	WorldID                      string   `json:"world_id"`
	NPCID                        string   `json:"npc_id"`
	TargetType                   string   `json:"target_type,omitempty"` // "character" | "npc"
	TargetCharacterID            string   `json:"target_character_id"`
	AcquaintanceStatus           string   `json:"acquaintance_status"`
	Affinity                     int      `json:"affinity"`
	Trust                        int      `json:"trust"`
	EvaluationSummary            string   `json:"evaluation_summary,omitempty"`
	ShortTermAgenda              string   `json:"short_term_agenda,omitempty"`
	PendingHook                  string   `json:"pending_hook,omitempty"`
	PendingDebt                  int64    `json:"pending_debt,omitempty"`
	PendingDebtCurrencyID        string   `json:"pending_debt_currency_id,omitempty"`
	ImpressionTags               []string `json:"impression_tags,omitempty"`
	RecentThoughts               []string `json:"recent_thoughts,omitempty"`
	LastInteractionStarTimestamp int64    `json:"last_interaction_star_timestamp,omitempty"`
}

// ClampTrustDelta enforces the per-turn [-20, +20] trust delta guardrail.
func ClampTrustDelta(delta int) int {
	if delta > MaxTrustDelta {
		return MaxTrustDelta
	}
	if delta < -MaxTrustDelta {
		return -MaxTrustDelta
	}
	return delta
}

// ClampTrust enforces the [-100, +100] total trust bounds.
func ClampTrust(val int) int {
	if val > MaxTrust {
		return MaxTrust
	}
	if val < MinTrust {
		return MinTrust
	}
	return val
}

// ClampAffinityDelta enforces the per-turn [-20, +20] affinity delta guardrail.
func ClampAffinityDelta(delta int) int {
	if delta > MaxAffinityDelta {
		return MaxAffinityDelta
	}
	if delta < -MaxAffinityDelta {
		return -MaxAffinityDelta
	}
	return delta
}

// ClampAffinity enforces the [-100, +100] total affinity bounds.
func ClampAffinity(val int) int {
	if val > MaxAffinity {
		return MaxAffinity
	}
	if val < MinAffinity {
		return MinAffinity
	}
	return val
}

// AppendRecentThought appends a non-empty thought and retains only the latest 1-3 rounds.
func AppendRecentThought(existing []string, thought string) []string {
	t := strings.TrimSpace(thought)
	if t == "" {
		return append([]string(nil), existing...)
	}
	out := append(append([]string(nil), existing...), t)
	if len(out) > MaxRecentThoughts {
		out = out[len(out)-MaxRecentThoughts:]
	}
	return out
}

// DeriveAcquaintanceStatus computes a natural status label from affinity and existing state.
func DeriveAcquaintanceStatus(current string, affinity int) string {
	if affinity <= -40 {
		return AcquaintanceHostile
	}
	if affinity >= 60 {
		return AcquaintanceTrusted
	}
	if affinity >= 25 {
		return AcquaintanceFamiliar
	}
	if current == "" || current == AcquaintanceStranger {
		return AcquaintanceAcquainted
	}
	return current
}

// NPCMemoryEvent represents a compact message event inside the rolling short-term window.
type NPCMemoryEvent struct {
	MessageID     string `json:"message_id"`
	SenderType    string `json:"sender_type"`
	SenderName    string `json:"sender_name,omitempty"`
	Content       string `json:"content"`
	StarTimestamp int64  `json:"star_timestamp,omitempty"`
}

// NPCMemorySummary stores per-(world, npc, character) compressed short-term dialogue history.
type NPCMemorySummary struct {
	ID                          string           `json:"id"`
	WorldID                     string           `json:"world_id"`
	NPCID                       string           `json:"npc_id"`
	TargetCharacterID           string           `json:"target_character_id"`
	Summary                     string           `json:"summary"`
	RecentEvents                []NPCMemoryEvent `json:"recent_events,omitempty"`
	RecentWindowSize            int              `json:"recent_window_size"`
	SummarizedUpToMessageID     string           `json:"summarized_up_to_message_id,omitempty"`
	SummarizedUpToStarTimestamp int64            `json:"summarized_up_to_star_timestamp,omitempty"`
}

// NormalizeRecentWindowSize clamps the sliding window size between 5 and 10 (default 8).
func NormalizeRecentWindowSize(size int) int {
	if size <= 0 {
		return DefaultRecentEvents
	}
	if size < MinRecentEvents {
		return MinRecentEvents
	}
	if size > MaxRecentEvents {
		return MaxRecentEvents
	}
	return size
}

const (
	NPCMobilityAnchored         = "anchored"
	NPCMobilityAnchoredResident = "anchored_resident"
	NPCMobilityCompanion        = "companion"
	NPCMobilityTransient        = "transient"

	NPCEntityKindSentient = "sentient"
	NPCEntityKindCreature = "creature"

	NPCSceneTierFocus    = "focus"
	NPCSceneTierNearby   = "nearby"
	NPCSceneTierDeparted = "departed"
	NPCSceneTierErrand   = "errand"

	DefaultFocusNPCsCap   = 6
	MaxRecentlyDeparted   = 5
	TransientNeglectLimit = 5
)

// BoolPtr returns a pointer to b.
func BoolPtr(b bool) *bool {
	return &b
}

// EffectiveEntityKind returns "creature" for non-sentient animals/beasts or "sentient" otherwise.
func (n NPC) EffectiveEntityKind() string {
	if strings.EqualFold(strings.TrimSpace(n.EntityKind), NPCEntityKindCreature) {
		return NPCEntityKindCreature
	}
	return NPCEntityKindSentient
}

// CanSpeakDialogue reports whether this NPC is capable of spoken dialogue/interrupts.
func (n NPC) CanSpeakDialogue() bool {
	if n.EffectiveEntityKind() == NPCEntityKindCreature {
		return false
	}
	if n.CanSpeak != nil && !*n.CanSpeak {
		return false
	}
	return true
}

// EffectiveMobility normalizes anchored_resident -> anchored and defaults empty to anchored.
func (n NPC) EffectiveMobility() string {
	m := strings.ToLower(strings.TrimSpace(n.Mobility))
	switch m {
	case NPCMobilityCompanion:
		return NPCMobilityCompanion
	case NPCMobilityTransient:
		return NPCMobilityTransient
	case NPCMobilityAnchored, NPCMobilityAnchoredResident, "":
		return NPCMobilityAnchored
	default:
		return m
	}
}

// IsScheduledActiveAt checks whether an NPC is eligible to be present at starTs.
// Per BOB-47: transient NPCs do NOT evaporate in the same scene on fixed timers or time-slot cutoffs;
// departures happen contextually with narrative acknowledgment or upon leaving/re-entering.
func (n NPC) IsScheduledActiveAt(starTs int64, timeOfDay string, hasDeepEngagement bool) bool {
	if !n.IsAliveAt(starTs) {
		return false
	}
	if starTs > 0 && n.IsDynamic && n.DiscoveredStarTimestamp > starTs {
		return false
	}
	_ = timeOfDay
	_ = hasDeepEngagement
	return true
}

// HasRoutineSlotExpired reports whether a transient NPC with explicit active_time_slots
// is outside their active routine window at timeOfDay (used for contextual departure / return rotation).
func (n NPC) HasRoutineSlotExpired(timeOfDay string) bool {
	if n.EffectiveMobility() != NPCMobilityTransient || len(n.ActiveTimeSlots) == 0 {
		return false
	}
	slot := strings.TrimSpace(timeOfDay)
	if slot == "" {
		return false
	}
	for _, allowed := range n.ActiveTimeSlots {
		if strings.EqualFold(strings.TrimSpace(allowed), slot) {
			return false
		}
	}
	return true
}

// MarkDepartedInScene marks an NPC as having left the current scene (either staying off-stage
// in the same area when toLoc == "" or explicitly moving to another scene when toLoc != "").
func (n *NPC) MarkDepartedInScene(fromLoc, toLoc string, starTs int64) {
	if n == nil {
		return
	}
	n.IsActive = false
	n.IsEngaged = false
	n.NeglectRounds = 0
	if starTs <= 0 {
		starTs = 1
	}
	n.DepartedStarTimestamp = starTs
	cleanTo := strings.TrimSpace(toLoc)
	if cleanTo != "" {
		n.DepartedToLocation = cleanTo
		n.DepartedFromLocation = ""
		n.Location = cleanTo
		n.SceneTier = ""
	} else {
		n.DepartedToLocation = ""
		n.DepartedFromLocation = strings.TrimSpace(fromLoc)
		n.SceneTier = NPCSceneTierDeparted
	}
}

// ClearDepartureState clears in-scene / cross-scene departure markers when an NPC returns to active play.
func (n *NPC) ClearDepartureState() {
	if n == nil {
		return
	}
	n.DepartedStarTimestamp = 0
	n.DepartedFromLocation = ""
	n.DepartedToLocation = ""
	n.NeglectRounds = 0
	if n.SceneTier == NPCSceneTierDeparted {
		n.SceneTier = ""
	}
}

// DisplayCanonicalName returns the English canonical name when available, falling back to Name.
func (n NPC) DisplayCanonicalName() string {
	if c := strings.TrimSpace(n.CanonicalName); c != "" {
		return c
	}
	return strings.TrimSpace(n.Name)
}

// ShortCanonicalName extracts the given/short name from CanonicalName (e.g. "Wandering Blade · Raine" -> "Raine").
func (n NPC) ShortCanonicalName() string {
	return extractShortNPCName(n.DisplayCanonicalName())
}

// LocalizedName resolves the NPC display name for a viewer locale using Translations -> CanonicalName -> Name.
func (n NPC) LocalizedName(locale string) string {
	norm := NormalizeLocale(locale)
	if v := strings.TrimSpace(n.Translations[norm]); v != "" {
		return v
	}
	if norm == DefaultLocale {
		if c := strings.TrimSpace(n.CanonicalName); c != "" {
			return c
		}
	}
	if s := strings.TrimSpace(n.Name); s != "" {
		return s
	}
	return strings.TrimSpace(n.CanonicalName)
}

// AllNames returns deduplicated full and short name variants across Name, CanonicalName, and Translations.
func (n NPC) AllNames() []string {
	seen := make(map[string]struct{})
	var out []string
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	add(n.Name)
	add(extractShortNPCName(n.Name))
	add(n.CanonicalName)
	add(extractShortNPCName(n.CanonicalName))
	for _, tr := range n.Translations {
		add(tr)
		add(extractShortNPCName(tr))
	}
	for _, al := range n.Aliases {
		add(al)
		add(extractShortNPCName(al))
	}
	for _, autoAl := range ExtractAutoSpokenAliases(n.Name, n.CanonicalName) {
		add(autoAl)
	}
	return out
}

// ExtractAutoSpokenAliases extracts natural colloquial address aliases from descriptive
// un-named NPC labels (e.g. "疑似箭匠學徒的裸身女子" -> ["箭匠學徒", "裸身女子", "學徒", "女子"])
// while strictly excluding reserved anonymous player placeholders.
func ExtractAutoSpokenAliases(names ...string) []string {
	seen := make(map[string]struct{})
	var out []string
	reserved := map[string]bool{
		"無名旅人": true, "nameless_traveler": true, "nameless traveler": true,
		"旅人": true, "traveler": true, "traveller": true, "stranger": true, "路人": true,
	}
	add := func(raw string) {
		v := strings.TrimSpace(raw)
		if len([]rune(v)) < 2 {
			return
		}
		k := strings.ToLower(v)
		if reserved[k] {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		out = append(out, v)
	}
	roleSuffixes := []string{
		"箭匠學徒", "學徒", "箭匠", "鐵匠", "工匠", "匠人", "掌櫃", "老闆娘", "老闆",
		"劍士", "戰士", "女戰士", "男戰士", "衛兵", "守衛", "騎士", "法師", "魔法師", "牧師",
		"商人", "吟遊詩人", "詩人", "獵人", "傭兵", "農夫", "盜賊", "小偷", "拾荒者",
		"女精靈", "男精靈", "半精靈", "精靈", "矮人", "獸人", "龍裔",
		"小女孩", "小男孩", "女孩", "男孩", "少女", "少年", "女子", "女人", "男子", "男人", "老者", "老人", "老婆婆", "老奶奶", "老爺爺",
		"apprentice", "fletcher", "blacksmith", "artisan", "craftsman", "merchant", "guard", "knight", "woman", "man", "girl", "boy",
	}
	for _, raw := range names {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		short := extractShortNPCName(s)
		if short != "" && short != s {
			add(short)
		}
		cleaned := s
		for _, pfx := range []string{"疑似", "好像是", "似乎是", "像是"} {
			cleaned = strings.TrimPrefix(cleaned, pfx)
		}
		cleaned = strings.TrimSpace(cleaned)
		if cleaned != "" && cleaned != s {
			add(cleaned)
		}
		if idx := strings.Index(cleaned, "的"); idx > 0 {
			left := strings.TrimSpace(cleaned[:idx])
			right := strings.TrimSpace(cleaned[idx+len("的"):])
			if left != "" {
				add(left)
			}
			if right != "" {
				add(right)
			}
		}
		lowerClean := strings.ToLower(cleaned)
		for _, suf := range roleSuffixes {
			if strings.Contains(lowerClean, strings.ToLower(suf)) {
				add(suf)
			}
		}
	}
	return out
}

func extractShortNPCName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, sep := range []string{"・", " · ", "·"} {
		if idx := strings.LastIndex(trimmed, sep); idx >= 0 {
			part := strings.TrimSpace(trimmed[idx+len(sep):])
			if part != "" {
				return part
			}
		}
	}
	return trimmed
}

// IsPresentInScene reports whether the NPC is currently active in the room's scene.
func (n NPC) IsPresentInScene() bool {
	if n.IsActive {
		return true
	}
	return n.Mobility == "" && n.HomeLocation == "" && n.Location == "" && !n.IsDynamic
}

// IsAliveAt reports whether the NPC has not reached natural lifespan or accidental death by asOfStarTs.
func (n NPC) IsAliveAt(asOfStarTs int64) bool {
	if asOfStarTs <= 0 {
		return n.DeathStarTimestamp == 0
	}
	if n.DeathStarTimestamp > 0 && asOfStarTs >= n.DeathStarTimestamp {
		return false
	}
	if n.ExpectedDeathStarTimestamp > 0 && asOfStarTs >= n.ExpectedDeathStarTimestamp {
		return false
	}
	return true
}

// CanRespondInRound reports whether the NPC is active and engaged for dialogue turns.
func (n NPC) CanRespondInRound() bool {
	if !n.IsPresentInScene() {
		return false
	}
	if n.IsEngaged {
		return true
	}
	return n.Mobility == "" && n.HomeLocation == "" && n.Location == "" && !n.IsDynamic
}

// CardEntry represents an append-only, timestamped identity or equipment entry.
type CardEntry struct {
	Value            string    `json:"value"`
	Status           string    `json:"status"`
	RecordedAt       string    `json:"recorded_at,omitempty"`
	RecordedStarTime *StarTime `json:"recorded_star_time,omitempty"`
	Note             string    `json:"note,omitempty"`
}

// UnmarshalJSON supports both legacy BOB-5 plain string tags and structured BOB-6/BOB-9 CardEntry objects.
func (e *CardEntry) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		e.Value = strings.TrimSpace(s)
		e.Status = CardStatusConfirmed
		return nil
	}

	type rawEntry struct {
		Value            string    `json:"value"`
		Status           string    `json:"status"`
		RecordedAt       string    `json:"recorded_at"`
		RecordedStarTime *StarTime `json:"recorded_star_time"`
		Note             string    `json:"note"`
	}
	var raw rawEntry
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	e.Value = strings.TrimSpace(raw.Value)
	e.Status = normalizeCardStatus(raw.Status)
	e.RecordedAt = strings.TrimSpace(raw.RecordedAt)
	if raw.RecordedStarTime != nil {
		norm := raw.RecordedStarTime.Normalize()
		e.RecordedStarTime = &norm
	}
	e.Note = strings.TrimSpace(raw.Note)
	return nil
}

func normalizeCardStatus(s string) string {
	switch strings.TrimSpace(s) {
	case CardStatusSuspected, CardStatusHistorical, CardStatusConfirmed:
		return strings.TrimSpace(s)
	default:
		return CardStatusConfirmed
	}
}

type CardEntryList []CardEntry

// ActiveValues returns entry values excluding historical/retired items.
func (l CardEntryList) ActiveValues() []string {
	out := make([]string, 0, len(l))
	for _, entry := range l {
		if entry.Value == "" || entry.Status == CardStatusHistorical {
			continue
		}
		out = append(out, entry.Value)
	}
	return out
}

// AllValues returns all non-empty values in the entry list.
func (l CardEntryList) AllValues() []string {
	out := make([]string, 0, len(l))
	for _, entry := range l {
		if entry.Value == "" {
			continue
		}
		out = append(out, entry.Value)
	}
	return out
}

func (l CardEntryList) Clone() CardEntryList {
	if l == nil {
		return nil
	}
	out := make(CardEntryList, len(l))
	copy(out, l)
	return out
}

type VisibilityProfile struct {
	Race                   string            `json:"race,omitempty"`
	Gender                 string            `json:"gender,omitempty"`
	BodyType               string            `json:"body_type,omitempty"`
	AppearanceTemplate     string            `json:"appearance_template,omitempty"`
	AppearanceNotes        string            `json:"appearance_notes,omitempty"`
	AppearanceNotesEN      string            `json:"appearance_notes_en,omitempty"`
	AppearanceTranslations map[string]string `json:"appearance_translations,omitempty"`
	VisibleEquipment       CardEntryList     `json:"visible_equipment,omitempty"`
}

func (v VisibilityProfile) Clone() VisibilityProfile {
	v.VisibleEquipment = v.VisibleEquipment.Clone()
	if v.AppearanceTranslations != nil {
		tr := make(map[string]string, len(v.AppearanceTranslations))
		for k, val := range v.AppearanceTranslations {
			tr[k] = val
		}
		v.AppearanceTranslations = tr
	}
	return v
}

type IdentityCard struct {
	Names     CardEntryList `json:"names"`
	Origins   CardEntryList `json:"origins"`
	Titles    CardEntryList `json:"titles"`
	Skills    CardEntryList `json:"skills"`
	Passives  CardEntryList `json:"passives"`
	Items     CardEntryList `json:"items"`
	Backstory string        `json:"backstory"`
}

func (c IdentityCard) Clone() IdentityCard {
	c.Names = c.Names.Clone()
	c.Origins = c.Origins.Clone()
	c.Titles = c.Titles.Clone()
	c.Skills = c.Skills.Clone()
	c.Passives = c.Passives.Clone()
	c.Items = c.Items.Clone()
	return c
}

type PlayerCharacterContext struct {
	ID                   string            `json:"id,omitempty"`
	UserSub              string            `json:"-"`
	WorldID              string            `json:"world_id,omitempty"`
	StartingLocation     string            `json:"starting_location,omitempty"`
	PosX                 int64             `json:"pos_x"`
	PosY                 int64             `json:"pos_y"`
	PosZ                 int64             `json:"pos_z"`
	LastHeading          string            `json:"last_heading,omitempty"`
	TravelMode           string            `json:"travel_mode,omitempty"`
	Name                 string            `json:"name,omitempty"`
	AppearanceTemplate   string            `json:"appearance_template,omitempty"`
	AppearanceSeedPrompt string            `json:"-"`
	VisualSeed           int64             `json:"-"`
	AvatarURL            string            `json:"avatar_url,omitempty"`
	Avatars              []ActorAvatar     `json:"avatars,omitempty"`
	Age                  int               `json:"age,omitempty"`
	AdultHeightCM        int               `json:"-"`
	AdultWeightKG        int               `json:"-"`
	NaturalLifespanYears int               `json:"-"`
	BaseAttributes       *CoreAttributes   `json:"-"`
	AppearanceProfile    *AppearanceProfile `json:"-"`
	BirthStarYear        int               `json:"birth_star_year,omitempty"`
	BirthStarTimestamp   int64             `json:"birth_star_timestamp,omitempty"`
	StartingStarTime     *StarTime         `json:"starting_star_time,omitempty"`
	CurrentStarTime      *StarTime         `json:"current_star_time,omitempty"`
	CurrentStarTimestamp int64             `json:"current_star_timestamp,omitempty"`
	VisibilityProfile    VisibilityProfile `json:"visibility_profile,omitempty"`
	IdentityCard         IdentityCard      `json:"identity_card,omitempty"`
}

func (p *PlayerCharacterContext) Clone() *PlayerCharacterContext {
	if p == nil {
		return nil
	}
	var startCopy, currCopy *StarTime
	if p.StartingStarTime != nil {
		s := *p.StartingStarTime
		startCopy = &s
	}
	if p.CurrentStarTime != nil {
		c := *p.CurrentStarTime
		currCopy = &c
	}
	var avatarsCopy []ActorAvatar
	if len(p.Avatars) > 0 {
		avatarsCopy = append([]ActorAvatar(nil), p.Avatars...)
	}
	return &PlayerCharacterContext{
		ID:                   p.ID,
		UserSub:              p.UserSub,
		WorldID:              p.WorldID,
		StartingLocation:     p.StartingLocation,
		PosX:                 p.PosX,
		PosY:                 p.PosY,
		PosZ:                 p.PosZ,
		LastHeading:          p.LastHeading,
		TravelMode:           p.TravelMode,
		Name:                 p.Name,
		AppearanceTemplate:   p.AppearanceTemplate,
		AppearanceSeedPrompt: p.AppearanceSeedPrompt,
		VisualSeed:           p.VisualSeed,
		AvatarURL:            p.AvatarURL,
		Avatars:              avatarsCopy,
		Age:                  p.Age,
		AdultHeightCM:        p.AdultHeightCM,
		AdultWeightKG:        p.AdultWeightKG,
		NaturalLifespanYears: p.NaturalLifespanYears,
		BaseAttributes:       cloneCoreAttributes(p.BaseAttributes),
		AppearanceProfile:    cloneAppearanceProfile(p.AppearanceProfile),
		BirthStarYear:        p.BirthStarYear,
		BirthStarTimestamp:   p.BirthStarTimestamp,
		StartingStarTime:     startCopy,
		CurrentStarTime:      currCopy,
		CurrentStarTimestamp: p.CurrentStarTimestamp,
		VisibilityProfile:    p.VisibilityProfile.Clone(),
		IdentityCard:         p.IdentityCard.Clone(),
	}
}

type NPCKnowledgeFact struct {
	ID                   string    `json:"id"`
	WorldID              string    `json:"world_id,omitempty"`
	NPCID                string    `json:"npc_id"`
	TargetCharID         string    `json:"target_character_id"`
	Visibility           string    `json:"visibility,omitempty"`
	FactCategory         string    `json:"fact_category"`
	FactContent          string    `json:"fact_content"`
	SourceType           string    `json:"source_type"`
	SourceActorID        string    `json:"source_actor_id,omitempty"`
	SourceActorName      string    `json:"source_actor_name"`
	RoomID               string    `json:"room_id,omitempty"`
	LearnedAt            string    `json:"learned_at"`
	LearnedStarTime      *StarTime `json:"learned_star_time,omitempty"`
	LearnedStarTimestamp int64     `json:"learned_star_timestamp,omitempty"`
	IsSuspected          bool      `json:"is_suspected,omitempty"`
}

type TimeAdvanceOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	StarTime    StarTime `json:"star_time"`
	Months      int      `json:"months,omitempty"`
	Days        int      `json:"days,omitempty"`
	Hours       int      `json:"hours,omitempty"`
	NextMorning bool     `json:"next_morning,omitempty"`
	KeepCurrent bool     `json:"keep_current,omitempty"`
}

type TimeAdvanceConfirmation struct {
	PendingID      string              `json:"pending_id"`
	CharacterID    string              `json:"character_id,omitempty"`
	SenderID       string              `json:"sender_id,omitempty"`
	SenderName     string              `json:"sender_name,omitempty"`
	OriginalText   string              `json:"original_text"`
	Reason         string              `json:"reason"`
	CurrentTime    StarTime            `json:"current_time"`
	SuggestedTime  StarTime            `json:"suggested_time"`
	Options        []TimeAdvanceOption `json:"options"`
	ChosenOptionID string              `json:"chosen_option_id,omitempty"`
}

type ExistingNPCOption struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	DisplayName       string `json:"display_name,omitempty"`
	Race              string `json:"race,omitempty"`
	AppearanceSummary string `json:"appearance_summary,omitempty"`
	Location          string `json:"location,omitempty"`
	SceneTier         string `json:"scene_tier,omitempty"`
}

type PendingNPCCreationDraft struct {
	DraftID                   string              `json:"draft_id"`
	Name                      string              `json:"name,omitempty"`
	AppearanceCallout         string              `json:"appearance_callout,omitempty"`
	CanonicalName             string              `json:"canonical_name,omitempty"`
	EntityKind                string              `json:"entity_kind"`
	Race                      string              `json:"race"`
	Gender                    string              `json:"gender"`
	BodyType                  string              `json:"body_type"`
	SizeTier                  string              `json:"size_tier"`
	Mobility                  string              `json:"mobility"`
	InitialAcquaintanceStatus string              `json:"initial_acquaintance_status"`
	KnownByPlayer             bool                `json:"known_by_player"`
	Description               string              `json:"description"`
	SourceQuote               string              `json:"source_quote,omitempty"`
	IsGroupRepresentative     bool                `json:"is_group_representative,omitempty"`
	CoopSegmentSpeaker        string              `json:"coop_segment_speaker,omitempty"`
	JoinFocus                 bool                `json:"join_focus"`
	ExistingNPCs              []ExistingNPCOption `json:"existing_npcs,omitempty"`
}

type ExistingLocationOption struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	DisplayName     string `json:"display_name,omitempty"`
	Subtitle        string `json:"subtitle,omitempty"`
	MapIcon         string `json:"map_icon,omitempty"`
	EnvironmentType string `json:"environment_type,omitempty"`
	LocationKind    string `json:"location_kind,omitempty"`
}

type PendingSceneCreationDraft struct {
	DraftID           string                   `json:"draft_id"`
	LocationName      string                   `json:"location_name"`
	Subtitle          string                   `json:"subtitle,omitempty"`
	EnvironmentType   string                   `json:"environment_type"`
	ScaleTier         string                   `json:"scale_tier"`
	MacroTerrain      string                   `json:"macro_terrain,omitempty"`
	SecurityLevel     string                   `json:"security_level"`
	TrafficLevel      string                   `json:"traffic_level"`
	Description       string                   `json:"description"`
	SourceQuote       string                   `json:"source_quote,omitempty"`
	MoveImmediately   bool                     `json:"move_immediately"`
	FromExplicitMove  bool                     `json:"from_explicit_move,omitempty"`
	ParentMacroRegion *MacroRegionFootprint    `json:"parent_macro_region,omitempty"`
	ExistingLocations []ExistingLocationOption `json:"existing_locations,omitempty"`
}

type CreationPromptConfirmation struct {
	PendingID    string                     `json:"pending_id"`
	CharacterID  string                     `json:"character_id,omitempty"`
	OriginalText string                     `json:"original_text,omitempty"`
	TotalSteps   int                        `json:"total_steps"`
	Steps        []string                   `json:"steps,omitempty"`
	Reason       string                     `json:"reason,omitempty"`
	NPCDrafts    []PendingNPCCreationDraft  `json:"npc_drafts,omitempty"`
	SceneDraft   *PendingSceneCreationDraft `json:"scene_draft,omitempty"`
}

type NPCCreationAction struct {
	DraftID                   string `json:"draft_id,omitempty"`
	Action                    string `json:"action"` // "create" | "bind_existing" | "cancel"
	ExistingNPCID             string `json:"existing_npc_id,omitempty"`
	AliasToAdd                string `json:"alias_to_add,omitempty"`
	EntityKind                string `json:"entity_kind,omitempty"`
	Race                      string `json:"race,omitempty"`
	Gender                    string `json:"gender,omitempty"`
	BodyType                  string `json:"body_type,omitempty"`
	SizeTier                  string `json:"size_tier,omitempty"`
	Name                      string `json:"name,omitempty"`
	KnownByPlayer             *bool  `json:"known_by_player,omitempty"`
	Mobility                  string `json:"mobility,omitempty"`
	InitialAcquaintanceStatus string `json:"initial_acquaintance_status,omitempty"`
	Description               string `json:"description,omitempty"`
	JoinFocus                 *bool  `json:"join_focus,omitempty"`
}

type SceneCreationAction struct {
	DraftID           string `json:"draft_id,omitempty"`
	Action            string `json:"action"` // "create" | "create_default" | "bind_existing" | "stay"
	ExistingLocID     string `json:"existing_location_id,omitempty"`
	AliasToAdd        string `json:"alias_to_add,omitempty"`
	LocationName      string `json:"location_name,omitempty"`
	Subtitle          string `json:"subtitle,omitempty"`
	EnvironmentType   string `json:"environment_type,omitempty"`
	ScaleTier         string `json:"scale_tier,omitempty"`
	MacroTerrain      string `json:"macro_terrain,omitempty"`
	SecurityLevel     string `json:"security_level,omitempty"`
	TrafficLevel      string `json:"traffic_level,omitempty"`
	Description       string `json:"description,omitempty"`
	MoveImmediately   *bool  `json:"move_immediately,omitempty"`
	IndependentCoords bool   `json:"independent_coords,omitempty"`
}

type CreationPromptResolution struct {
	PendingID   string               `json:"pending_id"`
	CharacterID string               `json:"character_id,omitempty"`
	NPCActions  []NPCCreationAction  `json:"npc_actions,omitempty"`
	SceneAction *SceneCreationAction `json:"scene_action,omitempty"`
}

type CharacterCardChange struct {
	Section string `json:"section"`
	Value   string `json:"value"`
	Action  string `json:"action"`
	Status  string `json:"status"`
}

type RoomContext struct {
	RoomID                string        `json:"room_id"`
	CharacterID           string        `json:"character_id,omitempty"`
	WorldID               string        `json:"world_id,omitempty"`
	Scene                 SceneSnapshot `json:"scene"`
	NPCs                  []NPC         `json:"npcs"`
	LocationHistory       []string      `json:"location_history,omitempty"`
	MessageCountSinceTick int           `json:"message_count_since_tick,omitempty"`
}

// Clone returns a deep copy of RoomContext so concurrent goroutines never share slice backing arrays.
func (rc RoomContext) Clone() RoomContext {
	out := rc
	if rc.Scene.StarTime != nil {
		st := *rc.Scene.StarTime
		out.Scene.StarTime = &st
	}
	if rc.Scene.LocationTranslations != nil {
		locTr := make(map[string]string, len(rc.Scene.LocationTranslations))
		for k, v := range rc.Scene.LocationTranslations {
			locTr[k] = v
		}
		out.Scene.LocationTranslations = locTr
	}
	if rc.Scene.LocationSubtitleTranslations != nil {
		subTr := make(map[string]string, len(rc.Scene.LocationSubtitleTranslations))
		for k, v := range rc.Scene.LocationSubtitleTranslations {
			subTr[k] = v
		}
		out.Scene.LocationSubtitleTranslations = subTr
	}
	if len(rc.Scene.VisibleObjects) > 0 {
		objs := make([]VisibleLocationObject, len(rc.Scene.VisibleObjects))
		copy(objs, rc.Scene.VisibleObjects)
		out.Scene.VisibleObjects = objs
	}
	out.NPCs = make([]NPC, len(rc.NPCs))
	for i, npc := range rc.NPCs {
		out.NPCs[i] = npc.Clone()
	}
	out.LocationHistory = append([]string(nil), rc.LocationHistory...)
	return out
}

// Clone returns a deep copy of an NPC so callers never share slice/map backing state.
func (npc NPC) Clone() NPC {
	copied := npc
	if len(npc.Translations) > 0 {
		trCopy := make(map[string]string, len(npc.Translations))
		for k, v := range npc.Translations {
			trCopy[k] = v
		}
		copied.Translations = trCopy
	}
	if len(npc.BaseTranslations) > 0 {
		btrCopy := make(map[string]string, len(npc.BaseTranslations))
		for k, v := range npc.BaseTranslations {
			btrCopy[k] = v
		}
		copied.BaseTranslations = btrCopy
	}
	if len(npc.AppearanceTranslations) > 0 {
		atrCopy := make(map[string]string, len(npc.AppearanceTranslations))
		for k, v := range npc.AppearanceTranslations {
			atrCopy[k] = v
		}
		copied.AppearanceTranslations = atrCopy
	}
	if len(npc.Aliases) > 0 {
		copied.Aliases = append([]string(nil), npc.Aliases...)
	}
	if len(npc.InitialNPCRelations) > 0 {
		copied.InitialNPCRelations = append([]InitialNPCRelationSeed(nil), npc.InitialNPCRelations...)
	}
	if len(npc.NameTimeline) > 0 {
		ntCopy := make([]NPCIdentityTimelineEntry, len(npc.NameTimeline))
		for idx, ent := range npc.NameTimeline {
			ntCopy[idx] = ent
			if len(ent.Translations) > 0 {
				tCopy := make(map[string]string, len(ent.Translations))
				for k, v := range ent.Translations {
					tCopy[k] = v
				}
				ntCopy[idx].Translations = tCopy
			}
			if len(ent.Aliases) > 0 {
				ntCopy[idx].Aliases = append([]string(nil), ent.Aliases...)
			}
		}
		copied.NameTimeline = ntCopy
	}
	if len(npc.Avatars) > 0 {
		copied.Avatars = append([]NPCAvatar(nil), npc.Avatars...)
	}
	if len(npc.Anomalies) > 0 {
		copied.Anomalies = append([]NPCAnomaly(nil), npc.Anomalies...)
	}
	if npc.PersonalityProfile != nil {
		profCopy := *npc.PersonalityProfile
		if len(npc.PersonalityProfile.Traits) > 0 {
			profCopy.Traits = append([]string(nil), npc.PersonalityProfile.Traits...)
		}
		copied.PersonalityProfile = &profCopy
	}
	if npc.CharmProfile != nil {
		charmCopy := *npc.CharmProfile
		copied.CharmProfile = &charmCopy
	}
	if npc.MobilityProfile != nil {
		mobCopy := *npc.MobilityProfile
		copied.MobilityProfile = &mobCopy
	}
	copied.BaseAttributes = cloneCoreAttributes(npc.BaseAttributes)
	copied.AppearanceProfile = cloneAppearanceProfile(npc.AppearanceProfile)
	if npc.InitialAffinity != nil {
		affCopy := *npc.InitialAffinity
		copied.InitialAffinity = &affCopy
	}
	return copied
}

// ActiveNPCs returns a copy of NPCs currently present in the active scene location.
func (rc RoomContext) ActiveNPCs() []NPC {
	out := make([]NPC, 0, len(rc.NPCs))
	for _, npc := range rc.NPCs {
		if npc.IsPresentInScene() {
			out = append(out, npc)
		}
	}
	return out
}

type CoLocatedTraveler struct {
	CharacterID       string        `json:"character_id"`
	DisplayLabel      string        `json:"display_label"`
	KnownName         string        `json:"known_name,omitempty"`
	Race              string        `json:"race"`
	Gender            string        `json:"gender,omitempty"`
	BodyType          string        `json:"body_type,omitempty"`
	AppearanceSummary string        `json:"appearance_summary"`
	AvatarURL         string        `json:"avatar_url,omitempty"`
	Avatars           []ActorAvatar `json:"avatars,omitempty"`
	StarTimestamp     int64         `json:"star_timestamp"`
	StarTime          *StarTime     `json:"star_time,omitempty"`
	Location          string        `json:"location"`
	LocationID        string        `json:"location_id,omitempty"`
	CircleID          string        `json:"circle_id,omitempty"`
	Status            string        `json:"status"` // "in_your_circle" | "knocking_you" | "outgoing_knock" | "in_other_circle" | "solo"
	InviteID          string        `json:"invite_id,omitempty"`
	PendingApprovals  int           `json:"pending_approvals,omitempty"`
	TotalApprovals    int           `json:"total_approvals,omitempty"`
}

type CircleMember struct {
	CharacterID  string `json:"character_id"`
	DisplayLabel string `json:"display_label"`
	AvatarURL    string `json:"avatar_url,omitempty"`
}

type ConversationCircle struct {
	ID           string   `json:"id"`
	RoomID       string   `json:"room_id"`
	WorldID      string   `json:"world_id"`
	LocationID   string   `json:"location_id,omitempty"`
	Location     string   `json:"location"`
	MemberIDs    []string `json:"member_ids"`
	SyncStarTs   int64    `json:"sync_star_timestamp"`
	SyncStarTime StarTime `json:"sync_star_time"`
	UpdatedAt    string   `json:"updated_at,omitempty"`
}

type CircleKnockInvite struct {
	ID              string          `json:"id"`
	RoomID          string          `json:"room_id"`
	WorldID         string          `json:"world_id"`
	LocationID      string          `json:"location_id,omitempty"`
	Location        string          `json:"location"`
	InitiatorID     string          `json:"initiator_id"`
	InitiatorLabel  string          `json:"initiator_label,omitempty"`
	TargetID        string          `json:"target_id"`
	TargetCircleID  string          `json:"target_circle_id,omitempty"`
	ApproverIDs     []string        `json:"approver_ids"`
	ApprovedBy      map[string]bool `json:"approved_by"`
	KnockMessage    string          `json:"knock_message,omitempty"`
	KnockLocale     string          `json:"knock_locale,omitempty"`
	InitiatorStarTs int64           `json:"initiator_star_timestamp"`
	CreatedAt       string          `json:"created_at"`
}

type ComposerSegment struct {
	Kind        string `json:"kind"` // "me" | "action" | "narrator" | "npc" | "gm"
	SpeakerID   string `json:"speaker_id,omitempty"`
	SpeakerName string `json:"speaker_name,omitempty"`
	Content     string `json:"content"`
}

type WSEvent struct {
	Type                   string                   `json:"type"`
	RoomID                 string                   `json:"room_id,omitempty"`
	MessageID              string                   `json:"message_id,omitempty"`
	MessageIDs             []string                 `json:"message_ids,omitempty"`
	SenderType             SenderType               `json:"sender_type,omitempty"`
	EntryType              string                   `json:"entry_type,omitempty"`
	BeatType               string                   `json:"beat_type,omitempty"`
	Segments               []ComposerSegment        `json:"segments,omitempty"`
	SilentMode             bool                     `json:"silent_mode,omitempty"`
	SenderID               string                   `json:"sender_id,omitempty"`
	SenderName             string                   `json:"sender_name,omitempty"`
	SenderAvatarURL        string                   `json:"sender_avatar_url,omitempty"`
	ActorType              string                   `json:"actor_type,omitempty"`
	ActorID                string                   `json:"actor_id,omitempty"`
	NPCID                  string                     `json:"npc_id,omitempty"`
	CanonicalName          string                     `json:"canonical_name,omitempty"`
	Aliases                []string                   `json:"aliases,omitempty"`
	NameTimeline           []NPCIdentityTimelineEntry `json:"name_timeline,omitempty"`
	AppearanceSummary      string                     `json:"appearance_summary,omitempty"`
	AppearanceTranslations map[string]string          `json:"appearance_translations,omitempty"`
	WitnessCharacterIDs    []string                   `json:"witness_character_ids,omitempty"`
	Avatar                 *ActorAvatar               `json:"avatar,omitempty"`
	AvatarURL              string                   `json:"avatar_url,omitempty"`
	LocationID             string                   `json:"location_id,omitempty"`
	LocationVisual         *LocationVisual          `json:"location_visual,omitempty"`
	ImageURL               string                   `json:"image_url,omitempty"`
	EffectiveStarTimestamp int64                    `json:"effective_star_timestamp,omitempty"`
	StarTimestamp          int64                    `json:"star_timestamp,omitempty"`
	CharacterID            string                   `json:"character_id,omitempty"`
	TargetCharacterID      string                   `json:"target_character_id,omitempty"`
	InviteID               string                   `json:"invite_id,omitempty"`
	KnockMessage           string                   `json:"knock_message,omitempty"`
	Notice                 string                   `json:"notice,omitempty"`
	Travelers              []CoLocatedTraveler      `json:"travelers,omitempty"`
	Circle                 *ConversationCircle      `json:"circle,omitempty"`
	CircleMembers          []CircleMember           `json:"circle_members,omitempty"`
	PendingInvites         []CircleKnockInvite      `json:"pending_invites,omitempty"`
	OutgoingInvite         *CircleKnockInvite       `json:"outgoing_invite,omitempty"`
	CharacterName     string                   `json:"character_name,omitempty"`
	VisibilityProfile *VisibilityProfile       `json:"visibility_profile,omitempty"`
	IdentityCard      *IdentityCard            `json:"identity_card,omitempty"`
	Assets            *CharacterAssetsPayload  `json:"assets,omitempty"`
	Changes           []CharacterCardChange    `json:"changes,omitempty"`
	NPCKnowledgeAdded []NPCKnowledgeFact       `json:"npc_knowledge_added,omitempty"`
	Content           string                   `json:"content,omitempty"`
	OriginalContent   string                   `json:"original_content,omitempty"`
	CanonicalContent  string                   `json:"canonical_content,omitempty"`
	SourceLocale       string                   `json:"source_locale,omitempty"`
	Locale             string                   `json:"locale,omitempty"`
	IsTranslated       bool                     `json:"is_translated,omitempty"`
	TranslationPending bool                     `json:"translation_pending,omitempty"`
	Translations       map[string]string        `json:"translations,omitempty"`
	Chunk             string                   `json:"chunk,omitempty"`
	ChunkTranslations map[string]string        `json:"chunk_translations,omitempty"`
	Scene             *SceneSnapshot           `json:"scene,omitempty"`
	NPCs              []NPC                    `json:"npcs,omitempty"`
	LocationHistory      []string                    `json:"location_history,omitempty"`
	TransitionReason     string                      `json:"transition_reason,omitempty"`
	TimeConfirmation     *TimeAdvanceConfirmation    `json:"time_confirmation,omitempty"`
	CreationConfirmation *CreationPromptConfirmation `json:"creation_confirmation,omitempty"`
	CreationResolution   *CreationPromptResolution   `json:"creation_resolution,omitempty"`
	CalendarID        string                   `json:"calendar_id,omitempty"`
	LLM               *LLMStatusSnapshot       `json:"llm,omitempty"`
	LLMProvider       string                   `json:"llm_provider,omitempty"`
	LLMModel          string                   `json:"llm_model,omitempty"`
	LLMFallback       bool                     `json:"llm_fallback,omitempty"`
	TurnState         string                   `json:"turn_state,omitempty"`
	TurnReason        string                   `json:"turn_reason,omitempty"`
	CreatedAt         string                   `json:"created_at,omitempty"`
	Error             string                   `json:"error,omitempty"`
}

const (
	TurnStateThinking   = "thinking"
	TurnStateWaitingGPU = "waiting_gpu"
	TurnStateIdle       = "idle"
)

// LLMLogEntry stores a debug black-box trace for an LLM inference call.
// Retained for 7 days in TiDB and never exposed via player-facing APIs.
type LLMLogEntry struct {
	ID           string         `json:"id"`
	WorldID      string         `json:"world_id"`
	RoomID       string         `json:"room_id,omitempty"`
	RoleType     string         `json:"role_type"`
	EntityID     string         `json:"entity_id,omitempty"`
	Provider     string         `json:"provider"`
	Model        string         `json:"model"`
	PromptText   string         `json:"prompt_text,omitempty"`
	RawResponse  string         `json:"raw_response,omitempty"`
	ParseStatus  string         `json:"parse_status"`
	ErrorMessage string         `json:"error_message,omitempty"`
	DurationMs   int64          `json:"duration_ms"`
	Meta         map[string]any `json:"meta,omitempty"`
	CreatedAt    string         `json:"created_at"`
}

var (
	ulidMu      sync.Mutex
	ulidEntropy = ulid.Monotonic(rand.Reader, 0)
)

func NewULID() string {
	ulidMu.Lock()
	defer ulidMu.Unlock()
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), ulidEntropy).String()
}

func StrPtr(s string) *string {
	return &s
}

func cloneCoreAttributes(in *CoreAttributes) *CoreAttributes {
	if in == nil {
		return nil
	}
	cp := *in
	return &cp
}

func cloneAppearanceProfile(in *AppearanceProfile) *AppearanceProfile {
	if in == nil {
		return nil
	}
	cp := *in
	if in.FacialFeatures != nil {
		f := *in.FacialFeatures
		cp.FacialFeatures = &f
	}
	if in.BodyFeatures != nil {
		b := *in.BodyFeatures
		cp.BodyFeatures = &b
	}
	if in.CreatureFeatures != nil {
		c := *in.CreatureFeatures
		cp.CreatureFeatures = &c
	}
	if len(in.CustomTraitsEN) > 0 {
		cp.CustomTraitsEN = append([]string(nil), in.CustomTraitsEN...)
	}
	return &cp
}
