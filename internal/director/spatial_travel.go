package director

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

var (
	reDistanceKM    = regexp.MustCompile(`(?i)(?:走了|前進了?|行進了?|趕路|騎馬走了?|騎了|飛了|奔跑了?|跑了|移動了?|walked|rode|traveled|travelled|flew)\s*(?:約|大約|將近)?\s*([一二兩三四五六七八九十百千萬0-9]+(?:\.[0-9]+)?)\s*(?:公里|千米|km)`)
	reDistanceLi    = regexp.MustCompile(`(?:走了|前進了?|行進了?|趕路|騎馬走了?|騎了)\s*(?:約|大約)?\s*([一二兩三四五六七八九十百0-9]+)\s*(?:華里|里)`)
	reDistanceMeter = regexp.MustCompile(`(?i)(?:走了|前進了?|行進了?|移動了?|walked|moved)\s*(?:約|大約)?\s*([0-9]+)\s*(?:公尺|米|m\b|meters?)`)
	reSprintMinutes = regexp.MustCompile(`(?:快馬加鞭|全速衝刺|衝刺|疾馳|狂奔)\s*(?:了)?\s*([一二兩三四五六七八九十0-9]+)\s*分鐘`)
)

type TravelDistanceIntent struct {
	HasDistanceIntent      bool
	DistanceMeters         float64
	ExplicitMode           string
	SprintRequested        bool
	RequestedSprintMinutes int
	Heading                string
	HasExplicitHeading     bool
	FuzzyMacroRegion       string
}

type SpatialTravelOutcome struct {
	Moved              bool
	TimeUpdated        bool
	NewLocation        *domain.Location
	PrevLocationName   string
	DistanceMeters     float64
	TravelMinutes      int64
	SprintApplied      bool
	SprintBlocked      bool
	OvernightCampCount int
	AutoCreatedRoad    bool
	AutoCreatedRegion  bool
	NarrativeHint      string
}

// ParseTravelDistanceIntent inspects narrative input for explicit distances, headings, travel modes, and sprint cues.
func ParseTravelDistanceIntent(text string, wp *domain.WorldPack) TravelDistanceIntent {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || IsSpeculativeOrHearsay(trimmed) {
		return TravelDistanceIntent{}
	}
	lower := strings.ToLower(trimmed)
	var out TravelDistanceIntent

	if m := reDistanceKM.FindStringSubmatch(trimmed); len(m) == 2 {
		if km := parseFlexibleFloat(m[1]); km > 0 {
			out.HasDistanceIntent = true
			out.DistanceMeters = km * 1000.0
		}
	} else if m := reDistanceLi.FindStringSubmatch(trimmed); len(m) == 2 {
		if li := parseFlexibleNumber(m[1]); li > 0 {
			out.HasDistanceIntent = true
			out.DistanceMeters = float64(li) * 500.0
		}
	} else if m := reDistanceMeter.FindStringSubmatch(trimmed); len(m) == 2 {
		if meters := parseFlexibleNumber(m[1]); meters > 0 {
			out.HasDistanceIntent = true
			out.DistanceMeters = float64(meters)
		}
	}

	// Heading detection
	for _, pair := range []struct {
		kw      string
		heading string
	}{
		{"往東北", "northeast"}, {"朝東北", "northeast"}, {"向東北", "northeast"}, {"northeast", "northeast"},
		{"往西北", "northwest"}, {"朝西北", "northwest"}, {"向西北", "northwest"}, {"northwest", "northwest"},
		{"往東南", "southeast"}, {"朝東南", "southeast"}, {"向東南", "southeast"}, {"southeast", "southeast"},
		{"往西南", "southwest"}, {"朝西南", "southwest"}, {"向西南", "southwest"}, {"southwest", "southwest"},
		{"往東", "east"}, {"朝東", "east"}, {"向東", "east"}, {"向東方", "east"}, {"eastward", "east"}, {" east", "east"},
		{"往西", "west"}, {"朝西", "west"}, {"向西", "west"}, {"向西方", "west"}, {"westward", "west"}, {" west", "west"},
		{"往北", "north"}, {"朝北", "north"}, {"向北", "north"}, {"向北方", "north"}, {"northward", "north"}, {" north", "north"},
		{"往南", "south"}, {"朝南", "south"}, {"向南", "south"}, {"向南方", "south"}, {"southward", "south"}, {" south", "south"},
	} {
		if strings.Contains(lower, pair.kw) {
			out.Heading = pair.heading
			out.HasExplicitHeading = true
			break
		}
	}

	// Sprint detection
	for _, kw := range []string{"快馬加鞭", "策馬狂奔", "全速衝刺", "加速行進", "加速趕路", "全速前進", "疾馳", "gallop", "full speed", "sprint"} {
		if strings.Contains(lower, kw) {
			out.SprintRequested = true
			break
		}
	}
	if m := reSprintMinutes.FindStringSubmatch(trimmed); len(m) == 2 {
		if mins := parseFlexibleNumber(m[1]); mins > 0 {
			out.SprintRequested = true
			out.RequestedSprintMinutes = mins
		}
	}

	// Travel mode detection
	switch {
	case strings.Contains(lower, "飛行") || strings.Contains(lower, "飛往") || strings.Contains(lower, "展翅") || strings.Contains(lower, "flying") || strings.Contains(lower, "flew"):
		out.ExplicitMode = domain.TravelModeFlight
	case strings.Contains(lower, "馬車") || strings.Contains(lower, "車隊") || strings.Contains(lower, "carriage") || strings.Contains(lower, "wagon"):
		out.ExplicitMode = domain.TravelModeCarriage
	case strings.Contains(lower, "小舟") || strings.Contains(lower, "乘船") || strings.Contains(lower, "划船") || strings.Contains(lower, "boat"):
		out.ExplicitMode = domain.TravelModeBoat
	case strings.Contains(lower, "雪橇") || strings.Contains(lower, "sled"):
		out.ExplicitMode = domain.TravelModeSled
	case strings.Contains(lower, "戰馬") || strings.Contains(lower, "良駒") || strings.Contains(lower, "warhorse"):
		out.ExplicitMode = domain.TravelModeWarhorse
	case strings.Contains(lower, "快馬") || strings.Contains(lower, "策馬"):
		out.ExplicitMode = domain.TravelModeFastHorse
	case strings.Contains(lower, "騎馬") || strings.Contains(lower, "騎乘") || strings.Contains(lower, "上馬") || strings.Contains(lower, "ride") || strings.Contains(lower, "rode"):
		out.ExplicitMode = domain.TravelModeHorse
	case strings.Contains(lower, "奔跑") || strings.Contains(lower, "跑步") || strings.Contains(lower, "快跑") || strings.Contains(lower, "run") || strings.Contains(lower, "running"):
		out.ExplicitMode = domain.TravelModeRun
	case strings.Contains(lower, "步行") || strings.Contains(lower, "走路") || strings.Contains(lower, "徒步") || strings.Contains(lower, "走了") || strings.Contains(lower, "walk"):
		out.ExplicitMode = domain.TravelModeWalk
	}

	// Fuzzy large-region detection (e.g. "來到黑暗森林", "去了黑暗森林", "抵達黑霧沼澤", "進入蒼翠山脈")
	if macro := detectFuzzyMacroRegion(lower); macro != "" {
		for _, verb := range []string{"去了", "去", "走到", "來到", "抵達", "到達", "到", "進入", "踏入", "前往", "arrived", "entered", "went", "visited"} {
			if strings.Contains(lower, verb) {
				out.FuzzyMacroRegion = macro
				break
			}
		}
	}

	_ = wp
	return out
}

func parseFlexibleFloat(raw string) float64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	var f float64
	if _, err := fmt.Sscanf(raw, "%f", &f); err == nil && f > 0 {
		return f
	}
	return float64(parseFlexibleNumber(raw))
}

// ResolveEffectiveTravelMode determines the active travel mode according to §11.3 priority:
// 1. Explicit narrative mode / active character travel_mode
// 2. Outdoor companion mountable creature or active vehicle
// 3. Default walk
func (d *SceneDirector) ResolveEffectiveTravelMode(
	ctx context.Context,
	rc domain.RoomContext,
	characterID string,
	explicitMode string,
	wp *domain.WorldPack,
) (mode string, mountNPC *domain.NPC, vehicleItem *domain.InventoryItem) {
	// Check active companion mounts in scene
	for i := range rc.NPCs {
		n := &rc.NPCs[i]
		if !n.IsPresentInScene() || n.EffectiveMobility() != domain.NPCMobilityCompanion {
			continue
		}
		if n.MobilityProfile == nil && n.EffectiveEntityKind() == domain.NPCEntityKindCreature {
			n.MobilityProfile = domain.RollCreatureMobilityProfile(n.Race, n.Name+" "+n.AppearanceSummary, n.ID, wp)
		}
		if n.MobilityProfile != nil && n.MobilityProfile.IsMountable {
			mountNPC = n
			break
		}
	}

	// Check player's active vehicle item in inventories if outdoor
	isIndoor := false
	if d.timelineRepo != nil && rc.Scene.LocationID != "" {
		if loc, err := d.timelineRepo.GetLocationByID(ctx, fallbackStr(rc.WorldID, domain.DefaultWorldID), rc.Scene.LocationID); err == nil && loc != nil {
			isIndoor = loc.EnvironmentType == domain.EnvIndoor || loc.LocationKind == domain.LocationKindIndoorFloor
		}
	}
	if !isIndoor && d.economyRepo != nil && characterID != "" {
		if items, err := d.economyRepo.ListInventories(ctx, fallbackStr(rc.WorldID, domain.DefaultWorldID), domain.OwnerTypeCharacter, characterID); err == nil {
			for i := range items {
				it := &items[i]
				if strings.EqualFold(it.Category, "vehicle") && it.TerminatedStarTimestamp == nil && it.Quantity > 0 {
					vehicleItem = it
					break
				}
			}
		}
	}

	if explicitMode != "" {
		if isIndoor && (explicitMode == domain.TravelModeHorse || explicitMode == domain.TravelModeFastHorse || explicitMode == domain.TravelModeCarriage) {
			return domain.TravelModeWalk, mountNPC, vehicleItem
		}
		return explicitMode, mountNPC, vehicleItem
	}

	if isIndoor {
		return domain.TravelModeWalk, mountNPC, vehicleItem
	}
	if rc.Scene.TravelMode != "" && rc.Scene.TravelMode != domain.TravelModeWalk {
		return rc.Scene.TravelMode, mountNPC, vehicleItem
	}
	if vehicleItem != nil {
		return domain.TravelModeCarriage, mountNPC, vehicleItem
	}
	if mountNPC != nil {
		if mountNPC.MobilityProfile != nil && mountNPC.MobilityProfile.CanFly {
			return domain.TravelModeFlight, mountNPC, vehicleItem
		}
		return domain.TravelModeHorse, mountNPC, vehicleItem
	}
	return domain.TravelModeWalk, nil, nil
}

// isMountSprintCooldownActive checks world_entity_states for active 1-day sprint cooldown at starTs.
func (d *SceneDirector) isMountSprintCooldownActive(ctx context.Context, worldID, entityID string, starTs int64) bool {
	if d.timelineRepo == nil || entityID == "" || starTs <= 0 {
		return false
	}
	st, err := d.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeMountCooldown, entityID, starTs)
	if err != nil || st == nil {
		return false
	}
	endsAt := payloadInt64FromAny(st.StatePayload["ends_at_star_timestamp"])
	return endsAt > starTs
}

func (d *SceneDirector) recordMountSprintCooldown(ctx context.Context, worldID, entityID string, startTs, cooldownMins int64, charID string) {
	if d.timelineRepo == nil || entityID == "" || startTs <= 0 {
		return
	}
	if cooldownMins <= 0 {
		cooldownMins = 1440
	}
	endsAt := startTs + cooldownMins
	stTime := domain.StarTimeFromTimestamp(startTs)
	_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                worldID,
		EntityType:             domain.EntityTypeMountCooldown,
		EntityID:               entityID,
		TargetStatus:           "cooling_down",
		StatePayload:           map[string]any{"ends_at_star_timestamp": endsAt, "cooldown_minutes": cooldownMins},
		SummaryEN:              "Mount entered sprint recovery period.",
		SummaryOriginal:        "坐騎進入快衝恢復期。",
		SourceLocale:           "zh-TW",
		EffectiveStarTime:      &stTime,
		EffectiveStarTimestamp: startTs,
		CausalCharacterID:      charID,
	})
}

// ProcessNarrativeSpatialTravel resolves distance/time movement, +50% sprint, fuzzy macro-region arrival,
// and landing-point auto scene generation (continuing adjacent region or creating Normal Road).
func (d *SceneDirector) ProcessNarrativeSpatialTravel(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	content string,
	timeIntent TimeIntent,
	wp *domain.WorldPack,
) SpatialTravelOutcome {
	return d.processNarrativeSpatialTravel(ctx, rc, speaker, content, timeIntent, wp, true)
}

func (d *SceneDirector) processNarrativeSpatialTravel(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	content string,
	timeIntent TimeIntent,
	wp *domain.WorldPack,
	allowAutoCreate bool,
) SpatialTravelOutcome {
	var outcome SpatialTravelOutcome
	if rc == nil || d.timelineRepo == nil {
		return outcome
	}
	origScene := rc.Scene
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	sc := domain.DefaultMedievalSpatialConfig()
	if wp != nil {
		sc = wp.EffectiveSpatialConfig()
	}

	tIntent := ParseTravelDistanceIntent(content, wp)

	// 1. Handle fuzzy macro region arrival (e.g. "我來到黑暗森林") -> enter outskirts sector 1 if already exists (or auto-create when allowAutoCreate)
	if tIntent.FuzzyMacroRegion != "" && !tIntent.HasDistanceIntent {
		var loc *domain.Location
		var created bool
		if allowAutoCreate {
			loc, created = d.resolveOrCreateMacroRegionOutskirts(ctx, worldID, tIntent.FuzzyMacroRegion, rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ, rc.Scene.StarTimestamp, wp)
		} else {
			loc = d.resolveExistingLocationOnly(ctx, worldID, "", tIntent.FuzzyMacroRegion, rc.Scene.StarTimestamp)
		}
		if loc != nil && loc.ID != rc.Scene.LocationID {
			outcome.Moved = true
			outcome.NewLocation = loc
			outcome.PrevLocationName = rc.Scene.Location
			outcome.AutoCreatedRegion = created
			d.applySpatialLocationToScene(ctx, rc, speaker, loc, loc.CenterX, loc.CenterY, loc.CenterZ, rc.Scene.LastHeading, rc.Scene.TravelMode, wp)
			return outcome
		}
	}

	// Determine if player is moving across distance (either explicit distance OR explicit travel time with motion verb)
	explicitMinutes := int64(0)
	if timeIntent.Kind == TimeIntentExplicit {
		explicitMinutes = int64(timeIntent.Months)*30*1440 + int64(timeIntent.Days)*1440 + int64(timeIntent.Hours)*60 + int64(timeIntent.Minutes)
	}
	hasWalkTimeVerb := explicitMinutes > 0 && (strings.Contains(content, "走") || strings.Contains(content, "趕路") || strings.Contains(content, "騎") || strings.Contains(content, "飛") || strings.Contains(strings.ToLower(content), "walk") || strings.Contains(strings.ToLower(content), "rode") || strings.Contains(strings.ToLower(content), "travel"))

	if !tIntent.HasDistanceIntent && !hasWalkTimeVerb {
		return outcome
	}

	charID := ""
	if speaker != nil {
		charID = speaker.ID
	}
	mode, mountNPC, vehicleItem := d.ResolveEffectiveTravelMode(ctx, *rc, charID, tIntent.ExplicitMode, wp)

	baseSpeed := 0
	sprintMax := 0
	cooldownEntityID := ""
	if mountNPC != nil {
		if mountNPC.MobilityProfile == nil {
			mountNPC.MobilityProfile = domain.RollCreatureMobilityProfile(mountNPC.Race, mountNPC.Name+" "+mountNPC.AppearanceSummary, mountNPC.ID, wp)
		}
		baseSpeed = mountNPC.MobilityProfile.BaseSpeedMPerMin
		sprintMax = mountNPC.MobilityProfile.SprintMaxDurationMinutes
		cooldownEntityID = mountNPC.ID
	} else if charID != "" {
		cooldownEntityID = "char:" + charID
	}
	vehicleMaxSafe := 0
	if vehicleItem != nil {
		if v, ok := vehicleItem.BaseStats["max_safe_speed_m_per_min"]; ok {
			vehicleMaxSafe = int(payloadInt64FromAny(v))
		}
		if baseSpeed == 0 {
			if v, ok := vehicleItem.BaseStats["cruise_speed_m_per_min"]; ok {
				baseSpeed = int(payloadInt64FromAny(v))
			}
		}
	}

	// Terrain from current location
	terrain := "road"
	var curLoc *domain.Location
	if rc.Scene.LocationID != "" {
		curLoc, _ = d.timelineRepo.GetLocationByID(ctx, worldID, rc.Scene.LocationID)
	}
	if curLoc != nil {
		if curLoc.EnvironmentType == domain.EnvHarsh || curLoc.LocationKind == domain.LocationKindOutskirts || curLoc.LocationKind == domain.LocationKindSector {
			terrain = "forest"
		} else {
			terrain = curLoc.EnvironmentType
		}
	}

	inCooldown := tIntent.SprintRequested && d.isMountSprintCooldownActive(ctx, worldID, cooldownEntityID, rc.Scene.StarTimestamp)

	plan := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters:         tIntent.DistanceMeters,
		ExplicitMinutes:        explicitMinutes,
		TravelMode:             mode,
		BaseSpeedMPerMin:       baseSpeed,
		VehicleMaxSafeMPerMin:  vehicleMaxSafe,
		TerrainType:            terrain,
		SprintRequested:        tIntent.SprintRequested,
		SprintCooldownActive:   inCooldown,
		SprintMaxMinutes:       sprintMax,
		RequestedSprintMinutes: tIntent.RequestedSprintMinutes,
		HasVehicle:             vehicleItem != nil,
		WorldPack:              wp,
	})

	if plan.TotalDistanceM <= 10 {
		return outcome
	}

	// Advance clock if we calculated distance-based minutes and timeIntent did not already advance
	if plan.TotalMinutes > 0 && timeIntent.Kind != TimeIntentExplicit && rc.Scene.StarTime != nil {
		nextST := rc.Scene.StarTime.Advance(0, 0, 0, int(plan.TotalMinutes))
		cal := calendarForSceneWithWorld(rc.Scene, wp)
		domain.SyncSceneCalendar(&rc.Scene, nextST, cal)
		outcome.TimeUpdated = true
	}

	if plan.SprintApplied && cooldownEntityID != "" {
		d.recordMountSprintCooldown(ctx, worldID, cooldownEntityID, rc.Scene.StarTimestamp, int64(sc.TravelSpeeds.SprintCooldownMinutes), charID)
	}

	// Resolve heading
	heading := fallbackStr(rc.Scene.LastHeading, "north")
	if tIntent.HasExplicitHeading {
		heading = tIntent.Heading
	} else if d.hasNamedDestinationHint(ctx, worldID, content, rc.Scene.PosX, rc.Scene.PosY) != "" {
		heading = d.hasNamedDestinationHint(ctx, worldID, content, rc.Scene.PosX, rc.Scene.PosY)
	}
	dx, dy := domain.HeadingVector(heading)
	newX := rc.Scene.PosX + int64(math.Round(dx*plan.TotalDistanceM))
	newY := rc.Scene.PosY + int64(math.Round(dy*plan.TotalDistanceM))
	newZ := rc.Scene.PosZ

	outcome.DistanceMeters = plan.TotalDistanceM
	outcome.TravelMinutes = plan.TotalMinutes
	outcome.SprintApplied = plan.SprintApplied
	outcome.SprintBlocked = plan.BlockedSprint
	outcome.OvernightCampCount = plan.OvernightCampCount

	// Check if new coordinate stays within current location AABB
	if curLoc != nil && curLoc.ContainsPoint(newX, newY, newZ) {
		rc.Scene.PosX = newX
		rc.Scene.PosY = newY
		rc.Scene.PosZ = newZ
		rc.Scene.LastHeading = heading
		rc.Scene.TravelMode = mode
		if d.knowledgeRepo != nil && charID != "" {
			_ = d.knowledgeRepo.UpdateCharacterPosition(ctx, charID, newX, newY, newZ, heading, mode)
		}
		return outcome
	}

	// Landed outside current AABB -> find existing location at landing point, or defer to prompt if !allowAutoCreate
	outcome.PrevLocationName = rc.Scene.Location
	arrivalTs := rc.Scene.StarTimestamp
	landed, _ := d.timelineRepo.FindLocationAtPoint(ctx, worldID, newX, newY, newZ, arrivalTs)
	if landed == nil {
		if !allowAutoCreate {
			rc.Scene = origScene
			return SpatialTravelOutcome{}
		}
		var autoRoad, autoReg bool
		landed, autoRoad, autoReg = d.createLandingLocation(ctx, worldID, curLoc, newX, newY, newZ, heading, arrivalTs, wp)
		outcome.AutoCreatedRoad = autoRoad
		outcome.AutoCreatedRegion = autoReg
	}

	if landed != nil {
		outcome.Moved = true
		outcome.NewLocation = landed
		d.applySpatialLocationToScene(ctx, rc, speaker, landed, newX, newY, newZ, heading, mode, wp)
	}

	if outcome.SprintBlocked {
		outcome.NarrativeHint = "坐騎或旅人仍處於疾馳後的喘息恢復期，此段路程改以穩定步伐前行。"
	} else if outcome.OvernightCampCount > 0 {
		outcome.NarrativeHint = fmt.Sprintf("長途跋涉橫跨數日，沿途曾短暫歇腳並於夜幕低垂時紮營過夜，順著%s前行抵達%s。",
			domain.HeadingDisplayLabel(heading, "zh-TW"), rc.Scene.Location)
	}
	return outcome
}

func (d *SceneDirector) hasNamedDestinationHint(ctx context.Context, worldID, content string, posX, posY int64) string {
	locs, _, _, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, -1, nil, nil, 0)
	if err != nil {
		return ""
	}
	low := strings.ToLower(content)
	for _, loc := range locs {
		if loc.Name != "" && strings.Contains(low, strings.ToLower(loc.Name)) {
			dx := float64(loc.CenterX - posX)
			dy := float64(loc.CenterY - posY)
			if dx != 0 || dy != 0 {
				return domain.NormalizeHeading(dx, dy)
			}
		}
	}
	return ""
}

func detectFuzzyMacroRegion(lowerText string) string {
	if strings.Contains(lowerText, "外圍") || strings.Contains(lowerText, "區") ||
		strings.Contains(lowerText, "sector") || strings.Contains(lowerText, "outskirts") ||
		strings.Contains(lowerText, "湖") || strings.Contains(lowerText, "遺跡") {
		return ""
	}
	for _, macro := range []string{"黑暗森林", "黑霧沼澤", "蒼翠山脈", "北境荒原", "枯骨荒漠", "dark forest", "shadow woods"} {
		if strings.Contains(lowerText, macro) {
			return macro
		}
	}
	return ""
}

// resolveDestinationLocationWithMacroCheck routes bare macro-region names (e.g. "黑暗森林")
// to an outskirts sector (e.g. "黑暗森林・幽暗林緣" / "外圍 1 區") per §11.2, and otherwise resolves or creates the location.
func (d *SceneDirector) resolveDestinationLocationWithMacroCheck(
	ctx context.Context,
	worldID, targetName, regionID string,
	curX, curY, curZ, starTs int64,
	wp *domain.WorldPack,
) (*domain.Location, error) {
	if d.timelineRepo == nil {
		return nil, nil
	}
	cleanName := strings.TrimSpace(targetName)
	if macro := detectFuzzyMacroRegion(strings.ToLower(cleanName)); macro != "" {
		if loc, _ := d.resolveOrCreateMacroRegionOutskirts(ctx, worldID, macro, curX, curY, curZ, starTs, wp); loc != nil {
			return loc, nil
		}
	}
	return d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, cleanName, regionID, starTs, wp)
}

func (d *SceneDirector) resolveDestinationLocationWithID(
	ctx context.Context,
	worldID, targetLocID, targetName, regionID string,
	curX, curY, curZ, starTs int64,
	wp *domain.WorldPack,
) (*domain.Location, error) {
	if d.timelineRepo == nil {
		return nil, nil
	}
	if id := strings.TrimSpace(targetLocID); id != "" {
		if loc, err := d.timelineRepo.GetLocationByID(ctx, worldID, id); err == nil && loc != nil {
			return loc, nil
		}
	}
	return d.resolveDestinationLocationWithMacroCheck(ctx, worldID, targetName, regionID, curX, curY, curZ, starTs, wp)
}

// applyDestinationTravelTime calculates 3D distance, effective speed, rest breaks, and overnight camping
// when jumping directly to a destination location (e.g. clicking a landmark on the World Atlas or /move),
// and advances currentST accordingly unless the caller explicitly specified a different star time.
func (d *SceneDirector) applyDestinationTravelTime(
	ctx context.Context,
	originRC domain.RoomContext,
	rc *domain.RoomContext,
	characterID string,
	explicitTravelMode string,
	explicitStarTimeOverride bool,
	currentST *domain.StarTime,
	wp *domain.WorldPack,
) (travelMinutes int64, overnightCamps int, heading string) {
	if rc == nil || currentST == nil {
		return 0, 0, ""
	}
	prevX, prevY, prevZ := originRC.Scene.PosX, originRC.Scene.PosY, originRC.Scene.PosZ
	if prevX == 0 && prevY == 0 && prevZ == 0 && originRC.Scene.LocationID != "" && d.timelineRepo != nil {
		if origLoc, err := d.timelineRepo.GetLocationByID(ctx, fallbackStr(rc.WorldID, domain.DefaultWorldID), originRC.Scene.LocationID); err == nil && origLoc != nil {
			prevX, prevY, prevZ = origLoc.CenterX, origLoc.CenterY, origLoc.CenterZ
		}
	}
	dist := domain.Distance3DMeters(prevX, prevY, prevZ, rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ)
	if dist <= 10 {
		return 0, 0, rc.Scene.LastHeading
	}
	heading = domain.NormalizeHeading(float64(rc.Scene.PosX-prevX), float64(rc.Scene.PosY-prevY))
	rc.Scene.LastHeading = heading
	if explicitStarTimeOverride {
		return 0, 0, heading
	}
	mode, mountNPC, vehicleItem := d.ResolveEffectiveTravelMode(ctx, originRC, characterID, explicitTravelMode, wp)
	baseSpeed := 0
	if mountNPC != nil && mountNPC.MobilityProfile != nil {
		baseSpeed = mountNPC.MobilityProfile.BaseSpeedMPerMin
	}
	vehicleMax := 0
	if vehicleItem != nil {
		if v, ok := vehicleItem.BaseStats["max_safe_speed_m_per_min"]; ok {
			vehicleMax = int(payloadInt64FromAny(v))
		}
	}
	plan := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters:        dist,
		TravelMode:            mode,
		BaseSpeedMPerMin:      baseSpeed,
		VehicleMaxSafeMPerMin: vehicleMax,
		TerrainType:           domain.EnvOutdoorMild,
		HasVehicle:            vehicleItem != nil,
		WorldPack:             wp,
	})
	if plan.TotalMinutes > 0 {
		*currentST = currentST.Advance(0, 0, 0, int(plan.TotalMinutes))
		rc.Scene.TravelMode = plan.TravelMode
	}
	return plan.TotalMinutes, plan.OvernightCampCount, heading
}

func (d *SceneDirector) resolveOrCreateMacroRegionOutskirts(
	ctx context.Context,
	worldID, macroRegion string,
	curX, curY, curZ, starTs int64,
	wp *domain.WorldPack,
) (*domain.Location, bool) {
	cleanRegion := strings.TrimSpace(macroRegion)
	if cleanRegion == "" {
		return nil, false
	}
	// Check if an outskirts/sector location for this macro region already exists
	locs, _, _, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, starTs, nil, nil, 0)
	if err == nil {
		for i := range locs {
			l := locs[i]
			if strings.Contains(l.Name, cleanRegion) && (l.LocationKind == domain.LocationKindOutskirts || l.LocationKind == domain.LocationKindSector) {
				cp := l
				return &cp, false
			}
		}
	}

	// Place outskirts sector 1 outside current position along north-east or clear chunk
	cx, cy := curX+2500, curY+2500
	if curX != 0 || curY != 0 {
		cx = curX + 1500
		cy = curY + 1500
	}
	// Check chunk collision and nudge if needed
	chX, chY := domain.ChunkForCoord(cx, cy, domain.DefaultChunkSizeMeters)
	nearby, _ := d.timelineRepo.ListLocationsInChunkRadius(ctx, worldID, chX, chY, 1, starTs)
	for step := 0; step < 16; step++ {
		x0, x1 := cx-500, cx+500
		y0, y1 := cy-500, cy+500
		clash := false
		for _, n := range nearby {
			if !(x1 <= n.MinX || x0 >= n.MaxX || y1 <= n.MinY || y0 >= n.MaxY) {
				clash = true
				break
			}
		}
		if !clash {
			break
		}
		cx += 1200
	}

	mainName := cleanRegion + "・幽暗林緣"
	if strings.EqualFold(cleanRegion, "dark forest") {
		mainName = "Dark Forest · Shadowed Edge"
	}
	sub := "外圍 1 區"
	regionSlug := "region-" + strings.ToLower(domain.NewULID())
	loc := domain.Location{
		ID:                   "loc-" + strings.ToLower(domain.NewULID()),
		WorldID:              worldID,
		RegionID:             regionSlug,
		CanonicalName:        mainName,
		Name:                 mainName,
		Subtitle:             sub,
		SubtitleTranslations: map[string]string{"en": "Outskirts Sector 1", "zh-TW": sub},
		Translations:         map[string]string{"en": mainName, "zh-TW": mainName},
		Aliases:              []string{mainName, cleanRegion + "外圍1區", cleanRegion + "外圍 1 區"},
		SecurityLevel:        domain.SecurityDangerous,
		TrafficLevel:         domain.TrafficLow,
		EnvironmentType:      domain.EnvHarsh,
		LocationKind:         domain.LocationKindOutskirts,
		MapIcon:              "🌲",
		CenterX:              cx, CenterY: cy, CenterZ: curZ,
		MinX: cx - 500, MaxX: cx + 500, MinY: cy - 500, MaxY: cy + 500, MinZ: curZ - 10, MaxZ: curZ + 90,
		DefaultStatus:        domain.EntityStatusIntact,
		IsDynamic:            true,
		CreatedStarTimestamp: starTs,
	}
	created, err := d.timelineRepo.CreateSpatialLocation(ctx, loc)
	if err != nil {
		return nil, false
	}
	_ = wp
	return created, true
}

func (d *SceneDirector) createLandingLocation(
	ctx context.Context,
	worldID string,
	prevLoc *domain.Location,
	x, y, z int64,
	heading string,
	arrivalTs int64,
	wp *domain.WorldPack,
) (loc *domain.Location, isRoad bool, isRegion bool) {
	chX, chY := domain.ChunkForCoord(x, y, domain.DefaultChunkSizeMeters)
	nearby, _ := d.timelineRepo.ListLocationsInChunkRadius(ctx, worldID, chX, chY, 3, arrivalTs)

	// Look for nearest wilderness/forest location within 3.5 km to continue its region
	var nearestWild *domain.Location
	bestDist := 3501.0
	for i := range nearby {
		cand := nearby[i]
		if cand.LocationKind == domain.LocationKindOutskirts || cand.LocationKind == domain.LocationKindSector || cand.EnvironmentType == domain.EnvHarsh {
			dist := domain.Distance3DMeters(x, y, z, cand.CenterX, cand.CenterY, cand.CenterZ)
			if dist < bestDist {
				bestDist = dist
				cp := cand
				nearestWild = &cp
			}
		}
	}

	// Snap bounding box to 1km x 1km centered around landing point without colliding existing AABBs
	minX, maxX := x-500, x+500
	minY, maxY := y-500, y+500
	minZ, maxZ := z-10, z+50

	if nearestWild != nil {
		// Continue the surrounding wilderness region (e.g. Outskirts 1 -> Outskirts 2 / Deep Sector)
		basePrefix := nearestWild.Name
		if idx := strings.Index(basePrefix, "・"); idx > 0 {
			basePrefix = basePrefix[:idx]
		}
		sectorIdx := 2
		for _, n := range nearby {
			if n.RegionID != "" && n.RegionID == nearestWild.RegionID {
				sectorIdx++
			}
		}
		sub := fmt.Sprintf("外圍 %d 區", sectorIdx)
		subEN := fmt.Sprintf("Outskirts Sector %d", sectorIdx)
		name := basePrefix + "・深幽古徑"
		if strings.Contains(nearestWild.Name, "外圍") || strings.Contains(nearestWild.Subtitle, "外圍 1") {
			name = basePrefix + "・林間小徑"
		}
		newLoc := domain.Location{
			ID:                   "loc-" + strings.ToLower(domain.NewULID()),
			WorldID:              worldID,
			RegionID:             nearestWild.RegionID,
			CanonicalName:        name,
			Name:                 name,
			Subtitle:             sub,
			SubtitleTranslations: map[string]string{"en": subEN, "zh-TW": sub},
			Translations:         map[string]string{"en": name, "zh-TW": name},
			Aliases:              []string{name, basePrefix + " " + sub},
			SecurityLevel:        nearestWild.SecurityLevel,
			TrafficLevel:         domain.TrafficLow,
			EnvironmentType:      nearestWild.EnvironmentType,
			LocationKind:         domain.LocationKindOutskirts,
			MapIcon:              fallbackStr(nearestWild.MapIcon, "🌲"),
			CenterX:              x, CenterY: y, CenterZ: z,
			MinX: minX, MaxX: maxX, MinY: minY, MaxY: maxY, MinZ: minZ, MaxZ: maxZ + 50,
			DefaultStatus:        domain.EntityStatusIntact,
			IsDynamic:            true,
			CreatedStarTimestamp: arrivalTs,
		}
		created, err := d.timelineRepo.CreateSpatialLocation(ctx, newLoc)
		if err == nil && created != nil {
			return created, false, true
		}
	}

	// Default fallback: Normal Road ("一般道路") with natural directional subtitle
	anchorName := "港邊"
	if prevLoc != nil && prevLoc.Name != "" {
		anchorName = prevLoc.Name
	}
	dirZH := domain.HeadingDisplayLabel(heading, "zh-TW")
	dirEN := domain.HeadingDisplayLabel(heading, "en")
	kmFromOrigin := int(math.Round(domain.Distance3DMeters(x, y, z, 0, 0, 0) / 1000.0))
	subZH := fmt.Sprintf("%s%s路段", anchorName, dirZH)
	subEN := fmt.Sprintf("%s Road (%dkm)", strings.Title(dirEN), kmFromOrigin)
	if kmFromOrigin <= 1 {
		subEN = fmt.Sprintf("%s Road", strings.Title(dirEN))
	}

	roadLoc := domain.Location{
		ID:                   "loc-" + strings.ToLower(domain.NewULID()),
		WorldID:              worldID,
		RegionID:             "region-port",
		CanonicalName:        "Normal Road",
		Name:                 "一般道路",
		Subtitle:             subZH,
		SubtitleTranslations: map[string]string{"en": subEN, "zh-TW": subZH},
		Translations:         map[string]string{"en": "Normal Road", "zh-TW": "一般道路", "zh-CN": "一般道路", "ja": "街道"},
		Aliases:              []string{"一般道路", subZH, "Normal Road"},
		SecurityLevel:        domain.SecurityNormal,
		TrafficLevel:         domain.TrafficLow,
		EnvironmentType:      domain.EnvOutdoorMild,
		LocationKind:         domain.LocationKindRoad,
		MapIcon:              "🛤️",
		CenterX:              x, CenterY: y, CenterZ: z,
		MinX: minX, MaxX: maxX, MinY: minY, MaxY: maxY, MinZ: minZ, MaxZ: maxZ,
		DefaultStatus:        domain.EntityStatusIntact,
		IsDynamic:            true,
		CreatedStarTimestamp: arrivalTs,
	}
	_ = wp
	created, err := d.timelineRepo.CreateSpatialLocation(ctx, roadLoc)
	if err == nil && created != nil {
		return created, true, false
	}
	return nil, false, false
}

// CreateMultiZoneFromDescription parses a natural-language scene description (from /move + description)
// into 1..N collision-free spatial locations (respecting WorldPack forbidden_concepts) and returns the entry zone.
func (d *SceneDirector) CreateMultiZoneFromDescription(
	ctx context.Context,
	worldID, targetName, description string,
	anchorX, anchorY, anchorZ, starTs int64,
	wp *domain.WorldPack,
) (*domain.Location, []domain.Location, error) {
	if d.timelineRepo == nil {
		return nil, nil, nil
	}
	cleanName := strings.TrimSpace(targetName)
	cleanDesc := strings.TrimSpace(description)
	if isOutOfWorldTextWithWorld(cleanName, wp) || isOutOfWorldTextWithWorld(cleanDesc, wp) {
		return nil, nil, fmt.Errorf("description violates worldpack genre rules")
	}

	// Detect named sub-zones in description (e.g. "1區、2區、黑暗湖、遺跡")
	var zones []string
	if cleanDesc != "" {
		for _, kw := range []string{"外圍 1 區", "外圍1區", "1 區", "1區", "2 區", "2區", "3 區", "3區", "黑暗湖", "遺跡", "湖泊", "神殿"} {
			if strings.Contains(cleanDesc, kw) {
				if strings.Contains(kw, "區") && cleanName != "" {
					zones = append(zones, cleanName+"・"+strings.ReplaceAll(kw, " ", ""))
				} else {
					zones = append(zones, kw)
				}
			}
		}
	}
	if len(zones) == 0 && cleanName != "" {
		zones = []string{cleanName}
	}

	regionID := "region-" + strings.ToLower(domain.NewULID())
	var created []*domain.Location
	var outList []domain.Location
	curX, curY := anchorX+1200, anchorY+1200
	if anchorX == 0 && anchorY == 0 {
		curX, curY = 2400, 1200
	}
	existing, _, _, _ := d.timelineRepo.ListWorldMapLocations(ctx, worldID, starTs, nil, nil, 0)

	for idx, zName := range zones {
		if idx >= 6 {
			break
		}
		hx, hy, hz := int64(500), int64(500), int64(80)
		kind := domain.LocationKindOutskirts
		icon := "🌲"
		if strings.Contains(zName, "湖") {
			hx, hy, hz = 300, 300, 40
			kind = domain.LocationKindMediumLandmark
			icon = "⚓"
		} else if strings.Contains(zName, "遺跡") || strings.Contains(zName, "神殿") {
			hx, hy, hz = 120, 120, 25
			kind = domain.LocationKindLandmark
			icon = "🏛️"
		}
		// Find collision-free slot
		for step := 0; step < 32; step++ {
			clash := false
			for _, ex := range existing {
				if !(curX+hx <= ex.MinX || curX-hx >= ex.MaxX || curY+hy <= ex.MinY || curY-hy >= ex.MaxY) {
					clash = true
					break
				}
			}
			if !clash {
				break
			}
			curX += hx*2 + 200
		}

		sub := ""
		if idx == 0 && len(zones) > 1 {
			sub = "入口區域"
		}
		loc := domain.Location{
			ID:                   "loc-" + strings.ToLower(domain.NewULID()),
			WorldID:              worldID,
			RegionID:             regionID,
			CanonicalName:        zName,
			Name:                 zName,
			Subtitle:             sub,
			Translations:         map[string]string{"en": zName, "zh-TW": zName},
			Aliases:              []string{zName},
			SecurityLevel:        domain.SecurityNormal,
			TrafficLevel:         domain.TrafficLow,
			EnvironmentType:      domain.EnvOutdoorMild,
			LocationKind:         kind,
			MapIcon:              icon,
			CenterX:              curX, CenterY: curY, CenterZ: anchorZ,
			MinX: curX - hx, MaxX: curX + hx, MinY: curY - hy, MaxY: curY + hy, MinZ: anchorZ - 10, MaxZ: anchorZ + hz,
			DefaultStatus:        domain.EntityStatusIntact,
			VisualSeedPrompt:     cleanDesc,
			IsDynamic:            true,
			CreatedStarTimestamp: starTs,
		}
		saved, err := d.timelineRepo.CreateSpatialLocation(ctx, loc)
		if err == nil && saved != nil {
			created = append(created, saved)
			outList = append(outList, *saved)
			existing = append(existing, *saved)
			curX += hx*2 + 200
		}
	}
	if len(created) == 0 {
		return nil, nil, nil
	}
	return created[0], outList, nil
}

func (d *SceneDirector) applySpatialLocationToScene(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	loc *domain.Location,
	x, y, z int64,
	heading, mode string,
	wp *domain.WorldPack,
) {
	if rc == nil || loc == nil {
		return
	}
	prevLoc := rc.Scene.Location
	rc.Scene.LocationID = loc.ID
	rc.Scene.Location = loc.Name
	rc.Scene.LocationSubtitle = loc.Subtitle
	rc.Scene.LocationSubtitleTranslations = loc.SubtitleTranslations
	rc.Scene.LocationTranslations = loc.Translations
	rc.Scene.MapIcon = loc.MapIcon
	rc.Scene.PosX = x
	rc.Scene.PosY = y
	rc.Scene.PosZ = z
	if heading != "" {
		rc.Scene.LastHeading = heading
	}
	if mode != "" {
		rc.Scene.TravelMode = mode
	}
	rc.Scene.LocationVisualURL = ""
	rc.Scene.LocationStatus = ""
	rc.Scene.LocationStatusLabel = ""
	rc.Scene.LocationSummary = ""
	if !LocationsMatch(prevLoc, loc.Name) {
		rc.LocationHistory = appendLocationHistory(rc.LocationHistory, loc.Name)
		applyLocationMobilityToNPCs(rc, prevLoc, loc.Name, nil)
	}
	if d.knowledgeRepo != nil && speaker != nil && speaker.ID != "" {
		_ = d.knowledgeRepo.UpdateCharacterPosition(ctx, speaker.ID, x, y, z, rc.Scene.LastHeading, rc.Scene.TravelMode)
	}
	_ = wp
}

// WorldMapLocationEntry represents a <= T projected location for the World Map / Compass API.
type WorldMapLocationEntry struct {
	ID                             string            `json:"id"`
	WorldID                        string            `json:"world_id"`
	RegionID                       string            `json:"region_id,omitempty"`
	CanonicalName                  string            `json:"canonical_name"`
	Name                           string            `json:"name"`
	DisplayName                    string            `json:"display_name"`
	Subtitle                       string            `json:"subtitle,omitempty"`
	DisplaySubtitle                string            `json:"display_subtitle,omitempty"`
	Translations                   map[string]string `json:"translations,omitempty"`
	SubtitleTranslations           map[string]string `json:"subtitle_translations,omitempty"`
	EnvironmentType                string            `json:"environment_type"`
	LocationKind                   string            `json:"location_kind"`
	BuildingSize                   string            `json:"building_size,omitempty"`
	LifecycleStatus                string            `json:"lifecycle_status"`
	Status                         string            `json:"status"`
	BusinessType                   string            `json:"business_type,omitempty"`
	MapIcon                        string            `json:"map_icon"`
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
	IsDynamic                      bool              `json:"is_dynamic"`
	ConstructionStartStarTimestamp int64             `json:"construction_start_star_timestamp,omitempty"`
	BuiltAtStarTimestamp           int64             `json:"built_at_star_timestamp,omitempty"`
	CreatedStarTimestamp           int64             `json:"created_star_timestamp"`
}

// GetWorldMap projects all <= asOfStarTs locations (with building lifecycle & tenancy era <= T).
func (d *SceneDirector) GetWorldMap(
	ctx context.Context,
	worldID string,
	asOfStarTs int64,
	locale string,
	chunkX, chunkY *int,
	radiusChunks int,
) ([]WorldMapLocationEntry, error) {
	if d.timelineRepo == nil {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	normLoc := domain.NormalizeLocale(locale)
	locs, statusMap, tenancyMap, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, asOfStarTs, chunkX, chunkY, radiusChunks)
	if err != nil {
		return nil, err
	}

	out := make([]WorldMapLocationEntry, 0, len(locs))
	for _, loc := range locs {
		lifecycle := loc.LifecycleStatusAt(asOfStarTs)
		if lifecycle == domain.LifecycleNotBuilt {
			continue
		}

		name := loc.Name
		canonical := loc.CanonicalName
		translations := loc.Translations
		icon := fallbackStr(loc.MapIcon, "📍")
		envType := loc.EnvironmentType
		businessType := ""
		status := fallbackStr(loc.DefaultStatus, domain.EntityStatusIntact)

		if lifecycle == domain.LifecycleUnderConstruction {
			status = domain.EntityStatusUnderConstruction
			icon = "🚧"
		} else {
			if st := statusMap[loc.ID]; st != nil {
				status = st.Status
			}
			if tn := tenancyMap[loc.ID]; tn != nil {
				hasCustomTranslations := false
				if trRaw, ok := tn.StatePayload["translations"].(map[string]any); ok && len(trRaw) > 0 {
					trMap := make(map[string]string, len(trRaw))
					for k, v := range trRaw {
						if s, okS := v.(string); okS {
							trMap[k] = s
						}
					}
					if len(trMap) > 0 {
						translations = trMap
						hasCustomTranslations = true
					}
				}
				if v, ok := tn.StatePayload["name"].(string); ok && strings.TrimSpace(v) != "" {
					name = strings.TrimSpace(v)
					if !hasCustomTranslations {
						translations = nil
					}
				}
				if v, ok := tn.StatePayload["canonical_name"].(string); ok && strings.TrimSpace(v) != "" {
					canonical = strings.TrimSpace(v)
				}
				if v, ok := tn.StatePayload["map_icon"].(string); ok && strings.TrimSpace(v) != "" {
					icon = strings.TrimSpace(v)
				}
				if v, ok := tn.StatePayload["business_type"].(string); ok && strings.TrimSpace(v) != "" {
					businessType = strings.TrimSpace(v)
				}
				if v, ok := tn.StatePayload["environment_type"].(string); ok && strings.TrimSpace(v) != "" {
					envType = strings.TrimSpace(v)
				}
			}
		}

		displayName := name
		if v := strings.TrimSpace(translations[normLoc]); v != "" {
			displayName = v
		} else if normLoc == "en" && strings.TrimSpace(canonical) != "" {
			displayName = canonical
		}

		displaySub := loc.Subtitle
		if v := strings.TrimSpace(loc.SubtitleTranslations[normLoc]); v != "" {
			displaySub = v
		}

		out = append(out, WorldMapLocationEntry{
			ID:                             loc.ID,
			WorldID:                        loc.WorldID,
			RegionID:                       loc.RegionID,
			CanonicalName:                  canonical,
			Name:                           name,
			DisplayName:                    displayName,
			Subtitle:                       loc.Subtitle,
			DisplaySubtitle:                displaySub,
			Translations:                   translations,
			SubtitleTranslations:           loc.SubtitleTranslations,
			EnvironmentType:                envType,
			LocationKind:                   fallbackStr(loc.LocationKind, domain.LocationKindLandmark),
			BuildingSize:                   loc.BuildingSize,
			LifecycleStatus:                lifecycle,
			Status:                         status,
			BusinessType:                   businessType,
			MapIcon:                        icon,
			CenterX:                        loc.CenterX,
			CenterY:                        loc.CenterY,
			CenterZ:                        loc.CenterZ,
			MinX:                           loc.MinX,
			MaxX:                           loc.MaxX,
			MinY:                           loc.MinY,
			MaxY:                           loc.MaxY,
			MinZ:                           loc.MinZ,
			MaxZ:                           loc.MaxZ,
			ChunkX:                         loc.ChunkX,
			ChunkY:                         loc.ChunkY,
			IsDynamic:                      loc.IsDynamic,
			ConstructionStartStarTimestamp: loc.ConstructionStartStarTimestamp,
			BuiltAtStarTimestamp:           loc.BuiltAtStarTimestamp,
			CreatedStarTimestamp:           loc.CreatedStarTimestamp,
		})
	}
	return out, nil
}

type TravelEstimateRequest struct {
	RoomID           string `json:"room_id"`
	CharacterID      string `json:"character_id"`
	TargetLocationID string `json:"target_location_id"`
	TargetLocation   string `json:"target_location"`
	TravelMode       string `json:"travel_mode,omitempty"`
	Locale           string `json:"locale,omitempty"`
}

type TravelEstimateResponse struct {
	TargetLocationID       string  `json:"target_location_id"`
	TargetLocationName     string  `json:"target_location_name"`
	DistanceMeters         float64 `json:"distance_meters"`
	TravelMode             string  `json:"travel_mode"`
	EstimatedMinutes       int64   `json:"estimated_minutes"`
	EstimatedDurationLabel string  `json:"estimated_duration_label"`
	OvernightCamps         int     `json:"overnight_camps"`
	RequiresConfirmation   bool    `json:"requires_confirmation"`
}

// EstimateRemoteTravel computes distance, active mode, and human-friendly duration label for remote /move confirmation cards.
func (d *SceneDirector) EstimateRemoteTravel(ctx context.Context, worldID string, req TravelEstimateRequest) (*TravelEstimateResponse, error) {
	if d.timelineRepo == nil {
		return nil, fmt.Errorf("timeline repository unavailable")
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	wp := d.resolveWorldPack(ctx, worldID)
	rc := d.GetOrDefaultRoomForWorldAndCharacter(fallbackStr(req.RoomID, wp.DefaultRoomID), worldID, req.CharacterID)

	var target *domain.Location
	if strings.TrimSpace(req.TargetLocationID) != "" {
		target, _ = d.timelineRepo.GetLocationByID(ctx, worldID, strings.TrimSpace(req.TargetLocationID))
	}
	if target == nil && strings.TrimSpace(req.TargetLocation) != "" {
		locs, _, _, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, rc.Scene.StarTimestamp, nil, nil, 0)
		if err == nil {
			needle := strings.ToLower(strings.TrimSpace(req.TargetLocation))
			for i := range locs {
				if strings.EqualFold(locs[i].Name, needle) || strings.EqualFold(locs[i].CanonicalName, needle) || strings.EqualFold(locs[i].ID, needle) {
					cp := locs[i]
					target = &cp
					break
				}
			}
		}
	}

	if target == nil {
		return &TravelEstimateResponse{
			TargetLocationName:     req.TargetLocation,
			TravelMode:             fallbackStr(req.TravelMode, domain.TravelModeWalk),
			EstimatedMinutes:       15,
			EstimatedDurationLabel: domain.FormatTravelDurationLabel(15, req.Locale),
			RequiresConfirmation:   false,
		}, nil
	}

	dist := domain.Distance3DMeters(rc.Scene.PosX, rc.Scene.PosY, rc.Scene.PosZ, target.CenterX, target.CenterY, target.CenterZ)
	mode, mountNPC, vehicleItem := d.ResolveEffectiveTravelMode(ctx, rc, req.CharacterID, req.TravelMode, wp)
	baseSpeed := 0
	if mountNPC != nil && mountNPC.MobilityProfile != nil {
		baseSpeed = mountNPC.MobilityProfile.BaseSpeedMPerMin
	}
	vehicleMax := 0
	if vehicleItem != nil {
		if v, ok := vehicleItem.BaseStats["max_safe_speed_m_per_min"]; ok {
			vehicleMax = int(payloadInt64FromAny(v))
		}
	}

	plan := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters:        dist,
		TravelMode:            mode,
		BaseSpeedMPerMin:      baseSpeed,
		VehicleMaxSafeMPerMin: vehicleMax,
		TerrainType:           domain.EnvOutdoorMild,
		HasVehicle:            vehicleItem != nil,
		WorldPack:             wp,
	})

	locale := fallbackStr(req.Locale, "zh-TW")
	displayTarget := target.Name
	if v := strings.TrimSpace(target.Translations[domain.NormalizeLocale(locale)]); v != "" {
		displayTarget = v
	}
	return &TravelEstimateResponse{
		TargetLocationID:       target.ID,
		TargetLocationName:     displayTarget,
		DistanceMeters:         math.Round(dist),
		TravelMode:             plan.TravelMode,
		EstimatedMinutes:       plan.TotalMinutes,
		EstimatedDurationLabel: domain.FormatTravelDurationLabel(plan.TotalMinutes, locale),
		OvernightCamps:         plan.OvernightCampCount,
		RequiresConfirmation:   dist > 500 || plan.TotalMinutes >= 15,
	}, nil
}
