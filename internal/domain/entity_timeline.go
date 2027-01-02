package domain

import (
	"hash/fnv"
	"strings"
)

const (
	EntityTypeLocation        = "location"
	EntityTypeLocationWeather = "location_weather"
	EntityTypeLocationTenancy = "location_tenancy"
	EntityTypeMountCooldown   = "mount_cooldown"
	EntityTypeObject          = "object"
	EntityTypeItem            = "item"
	EntityTypeNPC             = "npc"
	EntityTypeNPCIdentity     = "npc_identity"
	EntityTypeNPCAppearance   = "npc_appearance"
	EntityTypeNPCRelation     = "npc_relation"
	EntityTypeActorTraining        = "actor_training"
	EntityTypeActorExternalBonus   = "actor_external_bonus"
	EntityTypeActorAppearanceState = "actor_appearance_state"
	EntityTypeFaction              = "faction"

	EntityStatusIntact            = "intact"
	EntityStatusUnderConstruction = "under_construction"
	EntityStatusNotBuilt          = "not_built"
	EntityStatusBurning           = "burning"
	EntityStatusRuins             = "ruins"
	EntityStatusRebuilding        = "rebuilding"
	EntityStatusRebuilt           = "rebuilt"
	EntityStatusDestroyed         = "destroyed"
	EntityStatusActive            = "active"
	EntityStatusGoalUpdated       = "goal_updated"
	EntityStatusNamed             = "named"
	EntityStatusAppearanceUpdated = "appearance_updated"
	EntityStatusRelationUpdated   = "relation_updated"
	EntityStatusDead              = "dead"
	EntityStatusAlive       = "alive"
	EntityStatusPresent     = "present"
	EntityStatusTraveling   = "traveling"
	EntityStatusAbsent      = "absent"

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

// WeatherPreset defines a canonical WorldPack weather type with 11-locale labels,
// outdoor item degradation weighting, and Star Calendar duration bounds [min, max] in minutes.
type WeatherPreset struct {
	Key                    string            `json:"key"`
	Label                  string            `json:"label"`
	Category               string            `json:"category"`
	Translations           map[string]string `json:"translations,omitempty"`
	Keywords               []string          `json:"keywords,omitempty"`
	DegradationMultiplier  float64           `json:"degradation_multiplier"`
	MinDurationMinutes     int               `json:"min_duration_minutes"`
	MaxDurationMinutes     int               `json:"max_duration_minutes"`
	DefaultDurationMinutes int               `json:"default_duration_minutes"`
}

// DisplayLabel returns the localized weather label for locale with zh-TW/en fallback.
func (w WeatherPreset) DisplayLabel(locale string) string {
	norm := NormalizeLocale(locale)
	if v := strings.TrimSpace(w.Translations[norm]); v != "" {
		return v
	}
	if strings.TrimSpace(w.Label) != "" {
		return w.Label
	}
	return w.Key
}

// DefaultMedievalWeatherCatalog returns the 13 canonical Taleweaving weather presets with
// 11-locale translations, outdoor degradation multipliers, and duration bounds.
func DefaultMedievalWeatherCatalog() []WeatherPreset {
	return []WeatherPreset{
		{
			Key: "clear_breeze", Label: "晴朗微風", Category: "clear",
			Translations: map[string]string{
				"en": "Clear & Breezy", "zh-TW": "晴朗微風", "zh-CN": "晴朗微风",
				"ja": "晴れ・微風", "ko": "맑고 산들바람", "es": "Despejado y con brisa",
				"pt-BR": "Limpo e com brisa", "fr": "Clair et venteux", "de": "Klar und leicht windig",
				"ru": "Ясно и лёгкий ветер", "id": "Cerah Berangin",
			},
			Keywords:               []string{"晴朗微風", "晴朗", "放晴", "晴天", "clear", "sunny", "fair weather"},
			DegradationMultiplier:  1.0,
			MinDurationMinutes:     120,
			MaxDurationMinutes:     720,
			DefaultDurationMinutes: 360,
		},
		{
			Key: "overcast", Label: "陰雲密佈", Category: "clear",
			Translations: map[string]string{
				"en": "Overcast Skies", "zh-TW": "陰雲密佈", "zh-CN": "阴云密布",
				"ja": "曇り空", "ko": "짙은 구름", "es": "Cielo nublado",
				"pt-BR": "Céu nublado", "fr": "Ciel couvert", "de": "Bedeckter Himmel",
				"ru": "Пасмурно", "id": "Mendung Tebal",
			},
			Keywords:               []string{"陰雲密佈", "陰雲", "陰天", "烏雲", "overcast", "cloudy"},
			DegradationMultiplier:  1.1,
			MinDurationMinutes:     120,
			MaxDurationMinutes:     720,
			DefaultDurationMinutes: 300,
		},
		{
			Key: "cool_breeze", Label: "微風轉涼", Category: "wind",
			Translations: map[string]string{
				"en": "Chilly Breeze", "zh-TW": "微風轉涼", "zh-CN": "微风转凉",
				"ja": "涼風", "ko": "서늘한 바람", "es": "Brisa fresca",
				"pt-BR": "Brisa fria", "fr": "Brise fraîche", "de": "Kühle Brise",
				"ru": "Прохладный ветер", "id": "Angin Sejuk",
			},
			Keywords:               []string{"微風轉涼", "涼風", "寒風", "breeze", "chilly wind"},
			DegradationMultiplier:  1.2,
			MinDurationMinutes:     60,
			MaxDurationMinutes:     360,
			DefaultDurationMinutes: 180,
		},
		{
			Key: "fierce_gale", Label: "狂風呼嘯", Category: "wind",
			Translations: map[string]string{
				"en": "Howling Gale", "zh-TW": "狂風呼嘯", "zh-CN": "狂风呼啸",
				"ja": "吹き荒れる強風", "ko": "거센 강풍", "es": "Vendaval aullante",
				"pt-BR": "Vendaval uivante", "fr": "Vent violent", "de": "Heulender Sturmwind",
				"ru": "Шквальный ветер", "id": "Angin Kencang",
			},
			Keywords:               []string{"狂風呼嘯", "狂風", "強風", "大風", "刮風", "gale", "fierce wind", "howling wind", "windy"},
			DegradationMultiplier:  1.5,
			MinDurationMinutes:     60,
			MaxDurationMinutes:     480,
			DefaultDurationMinutes: 180,
		},
		{
			Key: "light_rain", Label: "細雨綿綿", Category: "rain",
			Translations: map[string]string{
				"en": "Steady Drizzle", "zh-TW": "細雨綿綿", "zh-CN": "细雨绵绵",
				"ja": "しとしとと降る小雨", "ko": "부슬비", "es": "Llovizna persistente",
				"pt-BR": "Chuvisco contínuo", "fr": "Bruine fine", "de": "Leichter Nieselregen",
				"ru": "Моросящий дождь", "id": "Gerimis Halus",
			},
			Keywords:               []string{"細雨綿綿", "細雨", "小雨", "毛毛雨", "drizzle", "light rain"},
			DegradationMultiplier:  1.8,
			MinDurationMinutes:     10,
			MaxDurationMinutes:     180,
			DefaultDurationMinutes: 90,
		},
		{
			Key: "heavy_rain", Label: "傾盆大雨", Category: "rain",
			Translations: map[string]string{
				"en": "Torrential Downpour", "zh-TW": "傾盆大雨", "zh-CN": "倾盆大雨",
				"ja": "土砂降りの大雨", "ko": "폭우", "es": "Aguacero torrencial",
				"pt-BR": "Chuva torrencial", "fr": "Pluie torrentielle", "de": "Sintflutartiger Regen",
				"ru": "Проливной ливень", "id": "Hujan Deras",
			},
			Keywords:               []string{"傾盆大雨", "大雨", "豪雨", "下雨", "落雨", "heavy rain", "downpour", "rain"},
			DegradationMultiplier:  2.8,
			MinDurationMinutes:     1440,
			MaxDurationMinutes:     4320,
			DefaultDurationMinutes: 2880,
		},
		{
			Key: "thunderstorm", Label: "雷鳴暴雨", Category: "rain",
			Translations: map[string]string{
				"en": "Thunderstorm", "zh-TW": "雷鳴暴雨", "zh-CN": "雷鸣暴雨",
				"ja": "雷雨", "ko": "뇌우", "es": "Tormenta eléctrica",
				"pt-BR": "Tempestade com trovões", "fr": "Orage violent", "de": "Gewittersturm",
				"ru": "Гроза с ливнем", "id": "Badai Petir",
			},
			Keywords:               []string{"雷鳴暴雨", "雷雨", "雷陣雨", "暴雨", "thunderstorm", "lightning storm"},
			DegradationMultiplier:  3.2,
			MinDurationMinutes:     60,
			MaxDurationMinutes:     360,
			DefaultDurationMinutes: 180,
		},
		{
			Key: "squall_storm", Label: "暴風驟雨", Category: "rain",
			Translations: map[string]string{
				"en": "Fierce Squall", "zh-TW": "暴風驟雨", "zh-CN": "暴风骤雨",
				"ja": "暴風雨", "ko": "폭풍우", "es": "Tempestad furiosa",
				"pt-BR": "Tempestade violenta", "fr": "Tempête battante", "de": "Heftiger Unwettersturm",
				"ru": "Буря с ливнем", "id": "Badai Angin Hujan",
			},
			Keywords:               []string{"暴風驟雨", "暴風雨", "暴風", "squall", "tempest", "storm"},
			DegradationMultiplier:  3.5,
			MinDurationMinutes:     180,
			MaxDurationMinutes:     1440,
			DefaultDurationMinutes: 480,
		},
		{
			Key: "light_mist", Label: "薄霧瀰漫", Category: "fog",
			Translations: map[string]string{
				"en": "Drifting Mist", "zh-TW": "薄霧瀰漫", "zh-CN": "薄雾弥漫",
				"ja": "淡い霧", "ko": "옅은 안개", "es": "Neblina ligera",
				"pt-BR": "Névoa leve", "fr": "Brume légère", "de": "Leichter Nebel",
				"ru": "Лёгкий туман", "id": "Kabut Tipis",
			},
			Keywords:               []string{"薄霧瀰漫", "薄霧", "起霧", "迷霧", "mist", "light fog"},
			DegradationMultiplier:  1.2,
			MinDurationMinutes:     60,
			MaxDurationMinutes:     240,
			DefaultDurationMinutes: 120,
		},
		{
			Key: "dense_fog", Label: "濃霧瀰漫", Category: "fog",
			Translations: map[string]string{
				"en": "Thick Fog", "zh-TW": "濃霧瀰漫", "zh-CN": "浓雾弥漫",
				"ja": "濃霧", "ko": "짙은 안개", "es": "Niebla espesa",
				"pt-BR": "Nevoeiro denso", "fr": "Brouillard épais", "de": "Dichter Nebel",
				"ru": "Густой туман", "id": "Kabut Tebal",
			},
			Keywords:               []string{"濃霧瀰漫", "濃霧", "大霧", "dense fog", "thick fog", "fog"},
			DegradationMultiplier:  1.4,
			MinDurationMinutes:     120,
			MaxDurationMinutes:     480,
			DefaultDurationMinutes: 240,
		},
		{
			Key: "light_snow", Label: "初雪飄落", Category: "snow",
			Translations: map[string]string{
				"en": "Falling First Snow", "zh-TW": "初雪飄落", "zh-CN": "初雪飘落",
				"ja": "舞う初雪", "ko": "흩날리는 첫눈", "es": "Nevada ligera",
				"pt-BR": "Neve leve caindo", "fr": "Première neige", "de": "Leichter Schneefall",
				"ru": "Лёгкий снегопад", "id": "Salju Turun Ringan",
			},
			Keywords:               []string{"初雪飄落", "初雪", "飄雪", "下雪", "小雪", "light snow", "snowfall", "snow"},
			DegradationMultiplier:  1.8,
			MinDurationMinutes:     60,
			MaxDurationMinutes:     360,
			DefaultDurationMinutes: 180,
		},
		{
			Key: "heavy_snow", Label: "大雪紛飛", Category: "snow",
			Translations: map[string]string{
				"en": "Heavy Snowfall", "zh-TW": "大雪紛飛", "zh-CN": "大雪纷飞",
				"ja": "降りしきる大雪", "ko": "함박눈", "es": "Fuerte nevada",
				"pt-BR": "Nevasca intensa", "fr": "Fortes chutes de neige", "de": "Starker Schneefall",
				"ru": "Сильный снегопад", "id": "Hujan Salju Lebat",
			},
			Keywords:               []string{"大雪紛飛", "大雪", "積雪", "heavy snow"},
			DegradationMultiplier:  2.4,
			MinDurationMinutes:     720,
			MaxDurationMinutes:     2880,
			DefaultDurationMinutes: 1440,
		},
		{
			Key: "blizzard", Label: "狂風暴雪", Category: "snow",
			Translations: map[string]string{
				"en": "Raging Blizzard", "zh-TW": "狂風暴雪", "zh-CN": "狂风暴雪",
				"ja": "猛吹雪", "ko": "거센 눈보라", "es": "Ventisca feroz",
				"pt-BR": "Nevasca furiosa", "fr": "Blizzard déchaîné", "de": "Tobender Schneesturm",
				"ru": "Свирепая метель", "id": "Badai Salju",
			},
			Keywords:               []string{"狂風暴雪", "暴風雪", "暴雪", "blizzard", "snowstorm"},
			DegradationMultiplier:  3.2,
			MinDurationMinutes:     360,
			MaxDurationMinutes:     1440,
			DefaultDurationMinutes: 720,
		},
	}
}

// Location represents a canonical or dynamically discovered place in a WorldPack.
type Location struct {
	ID                             string            `json:"id"`
	WorldID                        string            `json:"world_id"`
	RegionID                       string            `json:"region_id,omitempty"`
	CanonicalName                  string            `json:"canonical_name"`
	Name                           string            `json:"name"`
	Subtitle                       string            `json:"subtitle,omitempty"`
	SubtitleTranslations           map[string]string `json:"subtitle_translations,omitempty"`
	Translations                   map[string]string `json:"translations,omitempty"`
	Aliases                        []string          `json:"aliases,omitempty"`
	Description                    string            `json:"description,omitempty"`
	SecurityLevel                  string            `json:"security_level"`
	TrafficLevel                   string            `json:"traffic_level"`
	EnvironmentType                string            `json:"environment_type"`
	LocationKind                   string            `json:"location_kind,omitempty"`
	BuildingSize                   string            `json:"building_size,omitempty"`
	ConstructionStartStarTimestamp int64             `json:"construction_start_star_timestamp,omitempty"`
	BuiltAtStarTimestamp           int64             `json:"built_at_star_timestamp,omitempty"`
	MapIcon                        string            `json:"map_icon,omitempty"`
	CenterX                        int64             `json:"center_x"`
	CenterY                        int64             `json:"center_y"`
	CenterZ                        int64             `json:"center_z"`
	MinX                           int64             `json:"min_x"`
	MaxX                           int64             `json:"max_x"`
	MinY                           int64             `json:"min_y"`
	MaxY                           int64             `json:"max_y"`
	MinZ                           int64             `json:"min_z"`
	MaxZ                           int64             `json:"max_z"`
	ChunkX                         int               `json:"chunk_x"`
	ChunkY                         int               `json:"chunk_y"`
	DefaultStatus                  string            `json:"default_status"`
	VisualSeed                     int64             `json:"visual_seed,omitempty"`
	VisualSeedPrompt               string            `json:"visual_seed_prompt,omitempty"`
	IsDynamic                      bool              `json:"is_dynamic,omitempty"`
	CreatedByUserSub               string            `json:"-"`
	CreatedByCharacterID           string            `json:"-"`
	CanEdit                        bool              `json:"can_edit,omitempty"`
	CreatedStarTimestamp           int64             `json:"created_star_timestamp,omitempty"`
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
	tsBuiltTower := StarTime{Year: 1005, Month: 1, Day: 1, Hour: 0, Minute: 0}.ToTimestamp()
	tsBuiltTavern := StarTime{Year: 1050, Month: 1, Day: 1, Hour: 0, Minute: 0}.ToTimestamp()
	tsBuiltForge := StarTime{Year: 1062, Month: 1, Day: 1, Hour: 0, Minute: 0}.ToTimestamp()
	tsBuiltFarm := StarTime{Year: 1085, Month: 1, Day: 1, Hour: 0, Minute: 0}.ToTimestamp()

	return []Location{
		{
			ID: "loc-harbor-tavern", WorldID: DefaultWorldID, RegionID: "region-port",
			CanonicalName: "Harbor Tavern", Name: "港邊酒館",
			Subtitle: "1F 大廳",
			SubtitleTranslations: map[string]string{"en": "1F Main Hall", "zh-TW": "1F 大廳", "zh-CN": "1F 大厅", "ja": "1F ホール"},
			Translations: map[string]string{
				"en": "Harbor Tavern", "zh-TW": "港邊酒館", "zh-CN": "港边酒馆",
				"ja": "港の酒場", "ko": "항구 선술집", "es": "Taberna del Puerto",
				"pt-BR": "Taverna do Porto", "fr": "Taverne du Port", "de": "Hafentaverne",
				"ru": "Портовая таверна", "id": "Kedai Pelabuhan",
			},
			Aliases:                        []string{"港邊酒館", "酒館", "星錨酒館", "Harbor Tavern", "Tavern", "Star Anchor Tavern"},
			SecurityLevel:                  SecuritySafe,
			TrafficLevel:                   TrafficHigh,
			EnvironmentType:                EnvIndoor,
			LocationKind:                   LocationKindIndoorFloor,
			BuildingSize:                   "medium",
			ConstructionStartStarTimestamp: tsBuiltTavern - 2*SeasonMinutes,
			BuiltAtStarTimestamp:           tsBuiltTavern,
			MapIcon:                        "🍺",
			CenterX:                        0, CenterY: 0, CenterZ: 0,
			MinX: -10, MaxX: 10, MinY: -10, MaxY: 10, MinZ: 0, MaxZ: 4,
			ChunkX: 0, ChunkY: 0,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       301101,
			VisualSeedPrompt: "wide establishing architectural photograph of a medieval coastal timber and stone tavern by a cobblestone harbor, weathered oak beams, arched doorway, lantern brackets",
		},
		{
			ID: "loc-misty-forest", WorldID: DefaultWorldID, RegionID: "region-frontier",
			CanonicalName: "Misty Forest", Name: "迷霧森林",
			Subtitle: "外圍 1 區",
			SubtitleTranslations: map[string]string{"en": "Outskirts Sector 1", "zh-TW": "外圍 1 區", "zh-CN": "外围 1 区", "ja": "外縁 1 区"},
			Translations: map[string]string{
				"en": "Misty Forest", "zh-TW": "迷霧森林", "zh-CN": "迷雾森林",
				"ja": "霧の森", "ko": "안개 숲", "es": "Bosque Brumoso",
				"pt-BR": "Floresta Nebulosa", "fr": "Forêt Brumeuse", "de": "Nebelwald",
				"ru": "Туманный лес", "id": "Hutan Berkabut",
			},
			Aliases:         []string{"迷霧森林", "森林", "Misty Forest"},
			SecurityLevel:   SecurityDangerous,
			TrafficLevel:    TrafficLow,
			EnvironmentType: EnvHarsh,
			LocationKind:    LocationKindOutskirts,
			MapIcon:         "🌲",
			CenterX:         1800, CenterY: 2400, CenterZ: 20,
			MinX: 1300, MaxX: 2300, MinY: 1900, MaxY: 2900, MinZ: 0, MaxZ: 100,
			ChunkX: 1, ChunkY: 2,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       302202,
			VisualSeedPrompt: "wide establishing photograph of an ancient misty medieval woodland trail, towering mossy oak trees, gnarled roots, creeping ground fog",
		},
		{
			ID: "loc-misty-elven-woods", WorldID: DefaultWorldID, RegionID: "region-elven",
			CanonicalName: "Misty Elven Woods", Name: "迷霧精靈林",
			Subtitle: "古林深處",
			SubtitleTranslations: map[string]string{"en": "Deep Ancient Grove", "zh-TW": "古林深處", "zh-CN": "古林深处", "ja": "古林の奥地"},
			Translations: map[string]string{
				"en": "Misty Elven Woods", "zh-TW": "迷霧精靈林", "zh-CN": "迷雾精灵林",
				"ja": "霧のエルフの森", "ko": "안개 엘프 숲", "es": "Bosque Élfico Brumoso",
				"pt-BR": "Bosque Élfico Nebuloso", "fr": "Bois Elfique Brumeux", "de": "Nebeliger Elfenwald",
				"ru": "Туманный эльфийский лес", "id": "Hutan Peri Berkabut",
			},
			Aliases:         []string{"迷霧精靈林", "精靈林", "Misty Elven Woods", "Elven Woods"},
			SecurityLevel:   SecurityNormal,
			TrafficLevel:    TrafficLow,
			EnvironmentType: EnvOutdoorMild,
			LocationKind:    LocationKindSector,
			MapIcon:         "🌿",
			CenterX:         3800, CenterY: 4800, CenterZ: 60,
			MinX: 2800, MaxX: 4800, MinY: 3800, MaxY: 5800, MinZ: 10, MaxZ: 180,
			ChunkX: 3, ChunkY: 4,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       303303,
			VisualSeedPrompt: "wide establishing photograph of an ancient silver-barked elven grove, moss-covered carved boundary stones, soft drifting forest mist",
		},
		{
			ID: "loc-royal-magic-tower", WorldID: DefaultWorldID, RegionID: "region-capital",
			CanonicalName: "Royal Magic Tower", Name: "王都魔法塔",
			Subtitle: "高塔廣場",
			SubtitleTranslations: map[string]string{"en": "Spire Courtyard", "zh-TW": "高塔廣場", "zh-CN": "高塔广场", "ja": "尖塔の中庭"},
			Translations: map[string]string{
				"en": "Royal Magic Tower", "zh-TW": "王都魔法塔", "zh-CN": "王都魔法塔",
				"ja": "王都の魔法塔", "ko": "왕도 마법탑", "es": "Torre Mágica Real",
				"pt-BR": "Torre Mágica Real", "fr": "Tour de Magie Royale", "de": "Königlicher Magieturm",
				"ru": "Королевская башня магии", "id": "Menara Sihir Kerajaan",
			},
			Aliases:                        []string{"王都魔法塔", "魔法塔", "Royal Magic Tower", "Magic Tower"},
			SecurityLevel:                  SecuritySafe,
			TrafficLevel:                   TrafficMedium,
			EnvironmentType:                EnvIndoor,
			LocationKind:                   LocationKindLandmark,
			BuildingSize:                   "monumental",
			ConstructionStartStarTimestamp: tsBuiltTower - 8*SeasonMinutes,
			BuiltAtStarTimestamp:           tsBuiltTower,
			MapIcon:                        "🗼",
			CenterX:                        45000, CenterY: 18000, CenterZ: 0,
			MinX: 44900, MaxX: 45100, MinY: 17900, MaxY: 18100, MinZ: 0, MaxZ: 80,
			ChunkX: 45, ChunkY: 18,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       304404,
			VisualSeedPrompt: "wide establishing photograph of a tall weathered medieval limestone spire tower, carved stone archways, cobblestone courtyard",
		},
		{
			ID: "loc-new-farmstead", WorldID: DefaultWorldID, RegionID: "region-port",
			CanonicalName: "New Farmstead", Name: "新農場",
			Subtitle: "麥田農舍",
			SubtitleTranslations: map[string]string{"en": "Wheatfield Barn", "zh-TW": "麥田農舍", "zh-CN": "麦田农舍", "ja": "麦畑の農舎"},
			Translations: map[string]string{
				"en": "New Farmstead", "zh-TW": "新農場", "zh-CN": "新农场",
				"ja": "新しい農場", "ko": "새 농장", "es": "Granja Nueva",
				"pt-BR": "Fazenda Nova", "fr": "Nouvelle Ferme", "de": "Neuer Bauernhof",
				"ru": "Новая ферма", "id": "Ladang Baru",
			},
			Aliases:                        []string{"新農場", "農場", "New Farmstead", "Farmstead"},
			SecurityLevel:                  SecurityNormal,
			TrafficLevel:                   TrafficLow,
			EnvironmentType:                EnvOutdoorMild,
			LocationKind:                   LocationKindLandmark,
			BuildingSize:                   "medium",
			ConstructionStartStarTimestamp: tsBuiltFarm - 2*SeasonMinutes,
			BuiltAtStarTimestamp:           tsBuiltFarm,
			MapIcon:                        "🌾",
			CenterX:                        -1400, CenterY: 600, CenterZ: 0,
			MinX: -1550, MaxX: -1250, MinY: 450, MaxY: 750, MinZ: 0, MaxZ: 15,
			ChunkX: -2, ChunkY: 0,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       305505,
			VisualSeedPrompt: "wide establishing photograph of a rustic medieval countryside farmstead, weathered timber barn, dry-stone fence, golden wheat fields",
		},
		{
			ID: "loc-blacksmith-forge", WorldID: DefaultWorldID, RegionID: "region-port",
			CanonicalName: "Blacksmith Forge", Name: "鐵匠鋪",
			Subtitle: "港邊街區",
			SubtitleTranslations: map[string]string{"en": "Harbor Street", "zh-TW": "港邊街區", "zh-CN": "港边街区", "ja": "港通り"},
			Translations: map[string]string{
				"en": "Blacksmith Forge", "zh-TW": "鐵匠鋪", "zh-CN": "铁匠铺",
				"ja": "鍛冶屋", "ko": "대장간", "es": "Herrería",
				"pt-BR": "Forja do Ferreiro", "fr": "Forge du Forgeron", "de": "Schmiede",
				"ru": "Кузница", "id": "Pandai Besi",
			},
			Aliases:                        []string{"鐵匠鋪", "鐵匠舖", "打鐵鋪", "Blacksmith Forge", "Forge"},
			SecurityLevel:                  SecuritySafe,
			TrafficLevel:                   TrafficMedium,
			EnvironmentType:                EnvIndoor,
			LocationKind:                   LocationKindIndoorFloor,
			BuildingSize:                   "small",
			ConstructionStartStarTimestamp: tsBuiltForge - SeasonMinutes,
			BuiltAtStarTimestamp:           tsBuiltForge,
			MapIcon:                        "⚒️",
			CenterX:                        120, CenterY: -40, CenterZ: 0,
			MinX: 110, MaxX: 130, MinY: -50, MaxY: -30, MinZ: 0, MaxZ: 5,
			ChunkX: 0, ChunkY: -1,
			DefaultStatus:    EntityStatusIntact,
			VisualSeed:       306606,
			VisualSeedPrompt: "wide establishing photograph of a medieval stone blacksmith forge, glowing charcoal hearth, heavy iron anvil, hanging tongs and hammers",
		},
	}
}
