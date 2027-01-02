package domain

import (
	"fmt"
	"hash/fnv"
	"math"
	"strings"
)

const (
	DefaultChunkSizeMeters int64 = 1000
	SeasonMinutes          int64 = 129600 // 3 months * 30 days * 1440 minutes
)

const (
	LocationKindIndoorFloor    = "indoor_floor"
	LocationKindLandmark       = "landmark"
	LocationKindMediumLandmark = "medium_landmark"
	LocationKindOutskirts      = "outskirts"
	LocationKindSector         = "sector"
	LocationKindRoad           = "road"
	LocationKindNatural        = "natural"

	MacroTerrainForest    = "forest"
	MacroTerrainMountain  = "mountain"
	MacroTerrainSea       = "sea"
	MacroTerrainSwamp     = "swamp"
	MacroTerrainWasteland = "wasteland"

	DefaultMacroFootprintMeters int64 = 6000
)

// MacroRegionFootprint defines a large natural terrain watermark region (e.g. 6km x 6km forest/mountain/sea)
// rendered on the parchment atlas while leaving its interior blank for gradual player exploration.
type MacroRegionFootprint struct {
	ID                   string            `json:"id"`
	WorldID              string            `json:"world_id"`
	Name                 string            `json:"name"`
	Translations         map[string]string `json:"translations,omitempty"`
	DefaultCalendarID    string            `json:"default_calendar_id,omitempty"`
	MacroTerrain         string            `json:"macro_terrain,omitempty"`
	MinX                 int64             `json:"min_x,omitempty"`
	MaxX                 int64             `json:"max_x,omitempty"`
	MinY                 int64             `json:"min_y,omitempty"`
	MaxY                 int64             `json:"max_y,omitempty"`
	CreatedByUserSub     string            `json:"-"`
	CreatedStarTimestamp int64             `json:"created_star_timestamp,omitempty"`
}

// Contains2D reports whether (x, y) lies within this macro region footprint.
func (m MacroRegionFootprint) Contains2D(x, y int64) bool {
	if m.MaxX <= m.MinX || m.MaxY <= m.MinY {
		return false
	}
	return x >= m.MinX && x <= m.MaxX && y >= m.MinY && y <= m.MaxY
}

const (
	TravelModeWalk      = "walk"
	TravelModeRun       = "run"
	TravelModeHorse     = "horse"
	TravelModeFastHorse = "fast_horse"
	TravelModeWarhorse  = "warhorse"
	TravelModeDraft     = "draft_horse"
	TravelModeCarriage  = "carriage"
	TravelModeWagon     = "wagon"
	TravelModeBoat      = "boat"
	TravelModeSled      = "sled"
	TravelModeFlight    = "flight"
)

const (
	LifecycleNotBuilt          = "not_built"
	LifecycleUnderConstruction = "under_construction"
	LifecycleBuilt             = "built"
	LifecycleNatural           = "natural"
)

type ScaleTierBounds struct {
	WidthM  int64 `json:"width_m"`
	DepthM  int64 `json:"depth_m"`
	HeightM int64 `json:"height_m"`
}

type TravelSpeedsConfig struct {
	WalkMPerMin            int                `json:"walk_m_per_min"`
	RunMPerMin             int                `json:"run_m_per_min"`
	FootSprintMPerMin      int                `json:"foot_sprint_m_per_min"`
	CarriageMPerMin        int                `json:"carriage_m_per_min"`
	HorseMPerMin           int                `json:"horse_m_per_min"`
	WarhorseMPerMin        int                `json:"warhorse_m_per_min"`
	DraftHorseMPerMin      int                `json:"draft_horse_m_per_min"`
	FlightMPerMin          int                `json:"flight_m_per_min"`
	SprintMultiplier       float64            `json:"sprint_multiplier"`
	SprintCooldownMinutes  int                `json:"sprint_cooldown_minutes"`
	CarriageHorseMaxRatio  float64            `json:"carriage_horse_max_ratio"`
	RestIntervalMinutes    int                `json:"rest_interval_minutes"`
	RestDurationMinutes    int                `json:"rest_duration_minutes"`
	DailyLimitKM           map[string]int     `json:"daily_limit_km,omitempty"`
	CampOvernightMinutes   int                `json:"camp_overnight_minutes"`
	TerrainMultipliers     map[string]float64 `json:"terrain_multipliers,omitempty"`
}

type SpatialConfig struct {
	Unit            string                     `json:"unit"`
	ChunkSizeM      int64                      `json:"chunk_size_m"`
	SeasonDays      int                        `json:"season_days"`
	SeasonMinutes   int64                      `json:"season_minutes"`
	MapUITheme      string                     `json:"map_ui_theme"`
	ScaleTiers      map[string]ScaleTierBounds `json:"scale_tiers,omitempty"`
	BuildingSeasons map[string]int             `json:"building_seasons,omitempty"`
	TravelSpeeds    TravelSpeedsConfig         `json:"travel_speeds"`
}

// MobilityProfile defines movement capabilities and speed variance for a creature NPC or mount.
type MobilityProfile struct {
	IsMountable              bool    `json:"is_mountable"`
	CanFly                   bool    `json:"can_fly"`
	BaseSpeedMPerMin         int     `json:"base_speed_m_per_min"`
	SprintMultiplier         float64 `json:"sprint_multiplier"`
	SprintMaxDurationMinutes int     `json:"sprint_max_duration_minutes"`
	SprintCooldownMinutes    int     `json:"sprint_cooldown_minutes"`
	SpeedVariancePct         int     `json:"speed_variance_pct,omitempty"`
}

func DefaultMedievalSpatialConfig() SpatialConfig {
	return SpatialConfig{
		Unit:          "meter",
		ChunkSizeM:    DefaultChunkSizeMeters,
		SeasonDays:    90,
		SeasonMinutes: SeasonMinutes,
		MapUITheme:    "parchment_compass",
		ScaleTiers: map[string]ScaleTierBounds{
			LocationKindIndoorFloor:    {WidthM: 20, DepthM: 20, HeightM: 4},
			LocationKindLandmark:       {WidthM: 200, DepthM: 200, HeightM: 25},
			LocationKindMediumLandmark: {WidthM: 600, DepthM: 600, HeightM: 40},
			LocationKindOutskirts:      {WidthM: 1000, DepthM: 1000, HeightM: 100},
			LocationKindSector:         {WidthM: 2000, DepthM: 2000, HeightM: 180},
			LocationKindRoad:           {WidthM: 1000, DepthM: 1000, HeightM: 50},
		},
		BuildingSeasons: map[string]int{
			"small":      1,
			"medium":     2,
			"large":      4,
			"monumental": 8,
		},
		TravelSpeeds: TravelSpeedsConfig{
			WalkMPerMin:           80,
			RunMPerMin:            180,
			FootSprintMPerMin:     330,
			CarriageMPerMin:       183,
			HorseMPerMin:          300,
			WarhorseMPerMin:       360,
			DraftHorseMPerMin:     220,
			FlightMPerMin:         1000,
			SprintMultiplier:      1.5,
			SprintCooldownMinutes: 1440,
			CarriageHorseMaxRatio: 0.75,
			RestIntervalMinutes:   120,
			RestDurationMinutes:   20,
			DailyLimitKM: map[string]int{
				TravelModeWalk:      35,
				TravelModeRun:       35,
				TravelModeCarriage:  65,
				TravelModeWagon:     65,
				TravelModeHorse:     70,
				TravelModeFastHorse: 70,
				TravelModeWarhorse:  75,
				TravelModeFlight:    400,
			},
			CampOvernightMinutes: 480,
			TerrainMultipliers: map[string]float64{
				"road":         1.0,
				EnvIndoor:      1.0,
				EnvOutdoorMild: 0.9,
				"forest":       0.55,
				EnvHarsh:       0.55,
				"uphill":       0.5,
				TravelModeFlight: 1.0,
			},
		},
	}
}

// EffectiveSpatialConfig returns the WorldPack's spatial config merged with safe defaults.
func (w WorldPack) EffectiveSpatialConfig() SpatialConfig {
	def := DefaultMedievalSpatialConfig()
	sc := w.GenreRules.SpatialConfig
	if sc == nil {
		return def
	}
	out := *sc
	if out.ChunkSizeM <= 0 {
		out.ChunkSizeM = def.ChunkSizeM
	}
	if out.SeasonMinutes <= 0 {
		out.SeasonMinutes = def.SeasonMinutes
	}
	if len(out.ScaleTiers) == 0 {
		out.ScaleTiers = def.ScaleTiers
	}
	if len(out.BuildingSeasons) == 0 {
		out.BuildingSeasons = def.BuildingSeasons
	}
	if out.TravelSpeeds.WalkMPerMin <= 0 {
		out.TravelSpeeds.WalkMPerMin = def.TravelSpeeds.WalkMPerMin
	}
	if out.TravelSpeeds.RunMPerMin <= 0 {
		out.TravelSpeeds.RunMPerMin = def.TravelSpeeds.RunMPerMin
	}
	if out.TravelSpeeds.CarriageMPerMin <= 0 {
		out.TravelSpeeds.CarriageMPerMin = def.TravelSpeeds.CarriageMPerMin
	}
	if out.TravelSpeeds.HorseMPerMin <= 0 {
		out.TravelSpeeds.HorseMPerMin = def.TravelSpeeds.HorseMPerMin
	}
	if out.TravelSpeeds.WarhorseMPerMin <= 0 {
		out.TravelSpeeds.WarhorseMPerMin = def.TravelSpeeds.WarhorseMPerMin
	}
	if out.TravelSpeeds.DraftHorseMPerMin <= 0 {
		out.TravelSpeeds.DraftHorseMPerMin = def.TravelSpeeds.DraftHorseMPerMin
	}
	if out.TravelSpeeds.FlightMPerMin <= 0 {
		out.TravelSpeeds.FlightMPerMin = def.TravelSpeeds.FlightMPerMin
	}
	if out.TravelSpeeds.SprintMultiplier <= 1.0 {
		out.TravelSpeeds.SprintMultiplier = def.TravelSpeeds.SprintMultiplier
	}
	if out.TravelSpeeds.SprintCooldownMinutes <= 0 {
		out.TravelSpeeds.SprintCooldownMinutes = def.TravelSpeeds.SprintCooldownMinutes
	}
	if out.TravelSpeeds.CarriageHorseMaxRatio <= 0 {
		out.TravelSpeeds.CarriageHorseMaxRatio = def.TravelSpeeds.CarriageHorseMaxRatio
	}
	if out.TravelSpeeds.RestIntervalMinutes <= 0 {
		out.TravelSpeeds.RestIntervalMinutes = def.TravelSpeeds.RestIntervalMinutes
	}
	if out.TravelSpeeds.RestDurationMinutes <= 0 {
		out.TravelSpeeds.RestDurationMinutes = def.TravelSpeeds.RestDurationMinutes
	}
	if out.TravelSpeeds.CampOvernightMinutes <= 0 {
		out.TravelSpeeds.CampOvernightMinutes = def.TravelSpeeds.CampOvernightMinutes
	}
	if len(out.TravelSpeeds.DailyLimitKM) == 0 {
		out.TravelSpeeds.DailyLimitKM = def.TravelSpeeds.DailyLimitKM
	}
	if len(out.TravelSpeeds.TerrainMultipliers) == 0 {
		out.TravelSpeeds.TerrainMultipliers = def.TravelSpeeds.TerrainMultipliers
	}
	return out
}

// ChunkForCoord computes the integer chunk coordinates (floor division) for a 1m coordinate.
func ChunkForCoord(x, y, chunkSize int64) (int, int) {
	if chunkSize <= 0 {
		chunkSize = DefaultChunkSizeMeters
	}
	floorDiv := func(v, d int64) int {
		if v >= 0 {
			return int(v / d)
		}
		return int((v - d + 1) / d)
	}
	return floorDiv(x, chunkSize), floorDiv(y, chunkSize)
}

// Distance3DMeters computes the Euclidean 3D distance in meters between two coordinates.
func Distance3DMeters(ax, ay, az, bx, by, bz int64) float64 {
	dx := float64(ax - bx)
	dy := float64(ay - by)
	dz := float64(az - bz)
	return math.Sqrt(dx*dx + dy*dy + dz*dz)
}

// ContainsPoint reports whether (x, y, z) lies inside this location's 3D AABB.
func (l Location) ContainsPoint(x, y, z int64) bool {
	if l.MaxX <= l.MinX && l.MaxY <= l.MinY {
		return false
	}
	if x < l.MinX || x > l.MaxX || y < l.MinY || y > l.MaxY {
		return false
	}
	if l.MaxZ > l.MinZ {
		return z >= l.MinZ && z <= l.MaxZ
	}
	return true
}

// LifecycleStatusAt resolves the building construction lifecycle strictly at StarTimestamp <= T.
func (l Location) LifecycleStatusAt(starTs int64) string {
	if l.BuiltAtStarTimestamp <= 0 {
		return LifecycleNatural
	}
	if l.ConstructionStartStarTimestamp > 0 && starTs < l.ConstructionStartStarTimestamp {
		return LifecycleNotBuilt
	}
	if starTs < l.BuiltAtStarTimestamp {
		return LifecycleUnderConstruction
	}
	return LifecycleBuilt
}

// RollCreatureMobilityProfile assigns deterministic speed with ±10% individual variance
// anchored on seed (analogous to AssignNPCAgeAndLifespan).
func RollCreatureMobilityProfile(race, roleHint, seed string, wp *WorldPack) *MobilityProfile {
	baseSpeed := 180
	isMountable := false
	canFly := false
	sprintMax := 20
	variancePct := 10
	cooldown := 1440

	if wp != nil {
		sc := wp.EffectiveSpatialConfig()
		cooldown = sc.TravelSpeeds.SprintCooldownMinutes
		if r, ok := wp.FindRace(race); ok && r.MobilityDefaults != nil {
			md := r.MobilityDefaults
			isMountable = md.IsMountable
			canFly = md.CanFly
			if md.BaseSpeedMPerMin > 0 {
				baseSpeed = md.BaseSpeedMPerMin
			}
			if md.SprintMaxDurationMinutes > 0 {
				sprintMax = md.SprintMaxDurationMinutes
			}
			if md.SpeedVariancePct > 0 {
				variancePct = md.SpeedVariancePct
			}
		}
	}

	hint := strings.ToLower(strings.TrimSpace(race + " " + roleHint))
	switch {
	case strings.Contains(hint, "獅鷲") || strings.Contains(hint, "griffin") || strings.Contains(hint, "飛龍") || strings.Contains(hint, "wyvern") || strings.Contains(hint, "pegasus") || strings.Contains(hint, "天馬"):
		isMountable = true
		canFly = true
		baseSpeed = 1000
		sprintMax = 30
	case strings.Contains(hint, "戰馬") || strings.Contains(hint, "良駒") || strings.Contains(hint, "warhorse") || strings.Contains(hint, "steed") || strings.Contains(hint, "destrier"):
		isMountable = true
		baseSpeed = 360
		sprintMax = 40
	case strings.Contains(hint, "挽馬") || strings.Contains(hint, "重馬") || strings.Contains(hint, "馱獸") || strings.Contains(hint, "驢") || strings.Contains(hint, "騾") || strings.Contains(hint, "draft") || strings.Contains(hint, "mule"):
		isMountable = true
		baseSpeed = 220
		sprintMax = 25
	case strings.Contains(hint, "馬") || strings.Contains(hint, "horse") || strings.Contains(hint, "pony") || strings.Contains(hint, "mare") || strings.Contains(hint, "stallion"):
		isMountable = true
		if baseSpeed < 220 {
			baseSpeed = 300
		}
		if sprintMax < 25 {
			sprintMax = 30
		}
	case strings.Contains(hint, "狼") || strings.Contains(hint, "wolf") || strings.Contains(hint, "熊") || strings.Contains(hint, "bear"):
		isMountable = false
		baseSpeed = 240
		sprintMax = 20
	case strings.Contains(hint, "狗") || strings.Contains(hint, "犬") || strings.Contains(hint, "dog") || strings.Contains(hint, "hound"):
		isMountable = false
		baseSpeed = 180
		sprintMax = 15
	}

	if variancePct <= 0 {
		variancePct = 10
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte("mob:" + seed))
	roll := int(h.Sum32() % uint32(variancePct*2+1))
	offsetPct := roll - variancePct // [-10, +10]
	finalSpeed := int(math.Round(float64(baseSpeed) * (1.0 + float64(offsetPct)/100.0)))
	if finalSpeed < 40 {
		finalSpeed = 40
	}

	return &MobilityProfile{
		IsMountable:              isMountable,
		CanFly:                   canFly,
		BaseSpeedMPerMin:         finalSpeed,
		SprintMultiplier:         1.5,
		SprintMaxDurationMinutes: sprintMax,
		SprintCooldownMinutes:    cooldown,
		SpeedVariancePct:         variancePct,
	}
}

// HeadingVector converts a cardinal/intercardinal heading string into a normalized 2D unit vector (+X=East, +Y=North).
func HeadingVector(heading string) (float64, float64) {
	s := strings.ToLower(strings.TrimSpace(heading))
	diag := 1.0 / math.Sqrt2
	switch s {
	case "east", "e", "東", "東方", "往東", "向東":
		return 1, 0
	case "west", "w", "西", "西方", "往西", "向西":
		return -1, 0
	case "north", "n", "北", "北方", "往北", "向北":
		return 0, 1
	case "south", "s", "南", "南方", "往南", "向南":
		return 0, -1
	case "northeast", "ne", "東北":
		return diag, diag
	case "northwest", "nw", "西北":
		return -diag, diag
	case "southeast", "se", "東南":
		return diag, -diag
	case "southwest", "sw", "西南":
		return -diag, -diag
	default:
		return 0, 1
	}
}

// NormalizeHeading returns a canonical English heading key ("north", "northeast", etc.).
func NormalizeHeading(dx, dy float64) string {
	if dx == 0 && dy == 0 {
		return "north"
	}
	angle := math.Atan2(dy, dx) * 180.0 / math.Pi // 0 = east, 90 = north
	switch {
	case angle >= -22.5 && angle < 22.5:
		return "east"
	case angle >= 22.5 && angle < 67.5:
		return "northeast"
	case angle >= 67.5 && angle < 112.5:
		return "north"
	case angle >= 112.5 && angle < 157.5:
		return "northwest"
	case angle >= 157.5 || angle < -157.5:
		return "west"
	case angle >= -157.5 && angle < -112.5:
		return "southwest"
	case angle >= -112.5 && angle < -67.5:
		return "south"
	default:
		return "southeast"
	}
}

func HeadingDisplayLabel(heading, locale string) string {
	norm := NormalizeLocale(locale)
	h := strings.ToLower(strings.TrimSpace(heading))
	zh := map[string]string{
		"north": "北方", "south": "南方", "east": "東方", "west": "西方",
		"northeast": "東北方", "northwest": "西北方", "southeast": "東南方", "southwest": "西南方",
	}
	en := map[string]string{
		"north": "north", "south": "south", "east": "east", "west": "west",
		"northeast": "northeast", "northwest": "northwest", "southeast": "southeast", "southwest": "southwest",
	}
	if norm == "en" {
		if v, ok := en[h]; ok {
			return v
		}
		return "north"
	}
	if v, ok := zh[h]; ok {
		return v
	}
	return "北方"
}

type TravelCalculationRequest struct {
	DistanceMeters         float64
	ExplicitMinutes        int64
	TravelMode             string
	BaseSpeedMPerMin       int
	VehicleMaxSafeMPerMin  int
	TerrainType            string
	SprintRequested        bool
	SprintCooldownActive   bool
	SprintMaxMinutes       int
	RequestedSprintMinutes int
	HasVehicle             bool
	WorldPack              *WorldPack
}

type TravelCalculationResult struct {
	TravelMode          string
	EffectiveCruiseRate float64
	SprintApplied       bool
	SprintMinutes       int64
	SprintDistanceM     float64
	TotalDistanceM      float64
	ActiveMoveMinutes   int64
	RestMinutes         int64
	OvernightCampCount  int
	TotalMinutes        int64
	BlockedSprint       bool
}

// CalculateTravelPlan computes realistic travel duration and distance including +50% sprint,
// vehicle speed limits, terrain multipliers, periodic rest breaks, and overnight camping.
func CalculateTravelPlan(req TravelCalculationRequest) TravelCalculationResult {
	var sc SpatialConfig
	if req.WorldPack != nil {
		sc = req.WorldPack.EffectiveSpatialConfig()
	} else {
		sc = DefaultMedievalSpatialConfig()
	}
	speeds := sc.TravelSpeeds

	mode := strings.TrimSpace(req.TravelMode)
	if mode == "" {
		mode = TravelModeWalk
	}

	baseSpeed := req.BaseSpeedMPerMin
	if baseSpeed <= 0 {
		switch mode {
		case TravelModeFlight:
			baseSpeed = speeds.FlightMPerMin
		case TravelModeFastHorse:
			baseSpeed = speeds.HorseMPerMin
		case TravelModeWarhorse:
			baseSpeed = speeds.WarhorseMPerMin
		case TravelModeHorse:
			baseSpeed = speeds.HorseMPerMin
		case TravelModeDraft:
			baseSpeed = speeds.DraftHorseMPerMin
		case TravelModeCarriage, TravelModeWagon:
			baseSpeed = speeds.CarriageMPerMin
		case TravelModeBoat:
			baseSpeed = 120
		case TravelModeSled:
			baseSpeed = 170
		case TravelModeRun:
			baseSpeed = speeds.RunMPerMin
		default:
			baseSpeed = speeds.WalkMPerMin
		}
	}

	terrainMult := 1.0
	if mode != TravelModeFlight {
		if m, ok := speeds.TerrainMultipliers[req.TerrainType]; ok && m > 0 {
			terrainMult = m
		} else if req.TerrainType == EnvHarsh {
			terrainMult = 0.55
		} else if req.TerrainType == EnvOutdoorMild {
			terrainMult = 0.9
		}
	}

	cruiseRate := float64(baseSpeed) * terrainMult
	if cruiseRate < 20 {
		cruiseRate = 20
	}

	dailyLimitKM := speeds.DailyLimitKM[mode]
	if dailyLimitKM <= 0 {
		switch {
		case mode == TravelModeFlight:
			dailyLimitKM = 400
		case mode == TravelModeCarriage || mode == TravelModeWagon || mode == TravelModeSled:
			dailyLimitKM = 65
		case mode == TravelModeHorse || mode == TravelModeFastHorse || mode == TravelModeWarhorse:
			dailyLimitKM = 70
		default:
			dailyLimitKM = 35
		}
	}

	sprintMax := req.SprintMaxMinutes
	if sprintMax <= 0 {
		switch mode {
		case TravelModeWarhorse:
			sprintMax = 40
		case TravelModeHorse, TravelModeFastHorse, TravelModeFlight:
			sprintMax = 30
		case TravelModeRun:
			sprintMax = 15
		default:
			sprintMax = 10
		}
	}

	sprintMult := speeds.SprintMultiplier
	if sprintMult <= 1.0 {
		sprintMult = 1.5
	}
	sprintRate := cruiseRate * sprintMult
	if req.HasVehicle || mode == TravelModeCarriage || mode == TravelModeWagon {
		ratio := speeds.CarriageHorseMaxRatio
		if ratio <= 0 {
			ratio = 0.75
		}
		capRate := float64(baseSpeed) * ratio * terrainMult
		if req.VehicleMaxSafeMPerMin > 0 && float64(req.VehicleMaxSafeMPerMin)*terrainMult < capRate {
			capRate = float64(req.VehicleMaxSafeMPerMin) * terrainMult
		}
		if capRate > 0 && sprintRate > capRate {
			sprintRate = capRate
		}
		if cruiseRate > capRate && capRate > 0 {
			cruiseRate = capRate
		}
	}

	res := TravelCalculationResult{
		TravelMode:          mode,
		EffectiveCruiseRate: cruiseRate,
	}

	// Case 1: Explicit time span given without explicit distance (e.g. "走了一天")
	if req.DistanceMeters <= 0 && req.ExplicitMinutes > 0 {
		days := float64(req.ExplicitMinutes) / 1440.0
		var distM float64
		if req.ExplicitMinutes >= 720 {
			// Multi-hour / full-day travel uses realistic daily travel limit (includes rest & camp)
			distM = days * float64(dailyLimitKM) * 1000.0
			if req.SprintRequested && !req.SprintCooldownActive {
				useSprint := sprintMax
				if req.RequestedSprintMinutes > 0 && req.RequestedSprintMinutes < useSprint {
					useSprint = req.RequestedSprintMinutes
				}
				bonusM := (sprintRate - cruiseRate) * float64(useSprint)
				if bonusM > 0 {
					distM += bonusM
					res.SprintApplied = true
					res.SprintMinutes = int64(useSprint)
					res.SprintDistanceM = sprintRate * float64(useSprint)
				}
			} else if req.SprintRequested && req.SprintCooldownActive {
				res.BlockedSprint = true
			}
		} else {
			// Short-to-medium explicit duration (e.g. "走了兩小時")
			activeMin := float64(req.ExplicitMinutes)
			if req.SprintRequested && !req.SprintCooldownActive {
				useSprint := sprintMax
				if req.RequestedSprintMinutes > 0 && req.RequestedSprintMinutes < useSprint {
					useSprint = req.RequestedSprintMinutes
				}
				if float64(useSprint) > activeMin {
					useSprint = int(activeMin)
				}
				sprintPart := float64(useSprint) * sprintRate
				restPart := (activeMin - float64(useSprint)) * cruiseRate
				distM = sprintPart + restPart
				res.SprintApplied = useSprint > 0
				res.SprintMinutes = int64(useSprint)
				res.SprintDistanceM = sprintPart
			} else {
				if req.SprintRequested && req.SprintCooldownActive {
					res.BlockedSprint = true
				}
				// Deduct rest interval for trips >= 2h
				restInterval := float64(speeds.RestIntervalMinutes)
				restDur := float64(speeds.RestDurationMinutes)
				if restInterval > 0 && activeMin > restInterval {
					breaks := math.Floor(activeMin / (restInterval + restDur))
					activeMin = math.Max(1, activeMin-breaks*restDur)
				}
				distM = activeMin * cruiseRate
			}
		}
		res.TotalDistanceM = math.Round(distM)
		res.TotalMinutes = req.ExplicitMinutes
		res.ActiveMoveMinutes = req.ExplicitMinutes
		return res
	}

	// Case 2: Distance known (e.g. "走了 50 公里" or remote /move target)
	totalDist := math.Max(0, req.DistanceMeters)
	res.TotalDistanceM = totalDist
	if totalDist <= 10 {
		return res
	}

	remDist := totalDist
	var activeMins int64
	if req.SprintRequested {
		if req.SprintCooldownActive {
			res.BlockedSprint = true
		} else {
			useSprint := sprintMax
			if req.RequestedSprintMinutes > 0 && req.RequestedSprintMinutes < useSprint {
				useSprint = req.RequestedSprintMinutes
			}
			maxSprintDist := sprintRate * float64(useSprint)
			if remDist <= maxSprintDist {
				mins := int64(math.Ceil(remDist / sprintRate))
				res.SprintApplied = true
				res.SprintMinutes = mins
				res.SprintDistanceM = remDist
				activeMins += mins
				remDist = 0
			} else {
				res.SprintApplied = true
				res.SprintMinutes = int64(useSprint)
				res.SprintDistanceM = maxSprintDist
				activeMins += int64(useSprint)
				remDist -= maxSprintDist
			}
		}
	}

	if remDist > 0 {
		activeMins += int64(math.Ceil(remDist / cruiseRate))
	}
	res.ActiveMoveMinutes = activeMins

	var restMins int64
	if speeds.RestIntervalMinutes > 0 && activeMins > int64(speeds.RestIntervalMinutes) {
		breaks := (activeMins - 1) / int64(speeds.RestIntervalMinutes)
		restMins = breaks * int64(speeds.RestDurationMinutes)
	}
	res.RestMinutes = restMins

	dailyLimitM := float64(dailyLimitKM) * 1000.0
	overnightCount := 0
	if dailyLimitM > 0 && totalDist > dailyLimitM {
		overnightCount = int(math.Floor((totalDist - 1.0) / dailyLimitM))
	}
	res.OvernightCampCount = overnightCount

	totalMins := activeMins + restMins + int64(overnightCount)*int64(speeds.CampOvernightMinutes)
	// If player stated BOTH distance and explicit time (e.g. "走了一天，走了50公里"), honour explicit time.
	if req.ExplicitMinutes > 0 {
		totalMins = req.ExplicitMinutes
	}
	res.TotalMinutes = totalMins
	return res
}

// FormatTravelDurationLabel formats minutes into a zero-jargon immersive narrative span across 11 locales.
func FormatTravelDurationLabel(minutes int64, locale string) string {
	norm := NormalizeLocale(locale)
	if minutes <= 0 {
		switch norm {
		case "en":
			return "a few steps away"
		case "ja":
			return "すぐ近く"
		case "ko":
			return "지척 거리"
		default:
			return "咫尺之間"
		}
	}
	days := minutes / 1440
	hours := (minutes % 1440) / 60
	mins := minutes % 60
	if norm == "en" {
		if days > 0 {
			if hours > 0 {
				return fmt.Sprintf("about %d d %d hr", days, hours)
			}
			return fmt.Sprintf("about %d day(s)", days)
		}
		if hours > 0 {
			if mins >= 15 {
				return fmt.Sprintf("about %d hr %d min", hours, mins)
			}
			return fmt.Sprintf("about %d hr", hours)
		}
		return fmt.Sprintf("about %d min", mins)
	}
	if days > 0 {
		if hours > 0 {
			return fmt.Sprintf("約 %d 天 %d 小時", days, hours)
		}
		return fmt.Sprintf("約 %d 天", days)
	}
	if hours > 0 {
		if mins >= 15 {
			return fmt.Sprintf("約 %d 小時 %d 分鐘", hours, mins)
		}
		return fmt.Sprintf("約 %d 小時", hours)
	}
	return fmt.Sprintf("約 %d 分鐘", mins)
}
