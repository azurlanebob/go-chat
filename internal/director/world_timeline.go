package director

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

// WorldActionDetail represents a Layer 2 structured world-entity state operation or status assertion.
type WorldActionDetail struct {
	EntityType         string `json:"entity_type"`
	EntityName         string `json:"entity_name"`
	TargetStatus       string `json:"target_status"`
	PrerequisiteStatus string `json:"prerequisite_status"`
	AssertionOnly      bool   `json:"assertion_only"`
	IsMajorEvent       bool   `json:"is_major_event"`
	SummaryEN          string `json:"summary_en"`
	SummaryOriginal    string `json:"summary_original"`
}

// WorldActionExtractor extracts structured world-entity state intents from player turns.
type WorldActionExtractor interface {
	ExtractWorldAction(ctx context.Context, req WorldExtractRequest) (*WorldActionDetail, error)
}

type WorldExtractRequest struct {
	Room             domain.RoomContext
	WorldPack        *domain.WorldPack
	SuggestedOp      WorldOpType
	UserContent      string
	CanonicalContent string
}

type DefaultWorldActionExtractor struct {
	Completer LLMCompleter
}

func (e *DefaultWorldActionExtractor) ExtractWorldAction(ctx context.Context, req WorldExtractRequest) (*WorldActionDetail, error) {
	if det := parseWorldActionDeterministic(req); det != nil {
		return det, nil
	}
	if e != nil && e.Completer != nil {
		return e.extractWithLLM(ctx, req)
	}
	return nil, nil
}

func (e *DefaultWorldActionExtractor) extractWithLLM(ctx context.Context, req WorldExtractRequest) (*WorldActionDetail, error) {
	sys := `You are a strict JSON extractor for shared world entity state changes.
Allowed entity_type: "location" | "object".
Allowed target_status: "intact" | "burning" | "ruins" | "rebuilding" | "rebuilt" | "destroyed".
Set assertion_only=true ONLY if the player is merely claiming/describing an existing state (e.g. "the tavern is bustling") rather than causing a physical change.
Output JSON ONLY:
{"entity_type":"location","entity_name":"Harbor Tavern","target_status":"ruins","prerequisite_status":"intact","assertion_only":false,"is_major_event":true,"summary_en":"A great fire reduced the tavern to charred ruins."}`

	user := fmt.Sprintf("Current location: %s\nPlayer input: %s\nCanonical English: %s",
		req.Room.Scene.Location, req.UserContent, req.CanonicalContent)
	raw, err := e.Completer.Complete(WithOllamaFormat(ctx, "json"), sys, user)
	if err != nil {
		return nil, err
	}
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, nil
	}
	var det WorldActionDetail
	if err := json.Unmarshal([]byte(cleaned), &det); err != nil {
		return nil, err
	}
	det.TargetStatus = strings.ToLower(strings.TrimSpace(det.TargetStatus))
	if det.TargetStatus == "" {
		return nil, nil
	}
	if det.EntityType == "" {
		det.EntityType = domain.EntityTypeLocation
	}
	if det.EntityName == "" {
		det.EntityName = req.Room.Scene.Location
	}
	if det.SummaryOriginal == "" {
		det.SummaryOriginal = strings.TrimSpace(req.UserContent)
	}
	if det.SummaryEN == "" {
		det.SummaryEN = strings.TrimSpace(req.CanonicalContent)
	}
	return &det, nil
}

func parseWorldActionDeterministic(req WorldExtractRequest) *WorldActionDetail {
	combined := strings.TrimSpace(req.UserContent + " " + req.CanonicalContent)
	lower := strings.ToLower(combined)
	if lower == "" {
		return nil
	}

	entityName := inferTargetLocationName(req.Room, combined, req.WorldPack)
	sumEN := strings.TrimSpace(req.CanonicalContent)
	if sumEN == "" {
		sumEN = strings.TrimSpace(req.UserContent)
	}

	// 1. Rebuilt / restoration completion
	for _, kw := range []string{"重建完成", "重建落成", "修復完成", "重新開張", "蓋好了", "已經重建", "rebuilt", "fully restored", "reopened"} {
		if strings.Contains(lower, kw) {
			return &WorldActionDetail{
				EntityType:      domain.EntityTypeLocation,
				EntityName:      entityName,
				TargetStatus:    domain.EntityStatusRebuilt,
				IsMajorEvent:    true,
				SummaryEN:       buildDefaultStatusSummaryEN(entityName, domain.EntityStatusRebuilt, sumEN),
				SummaryOriginal: strings.TrimSpace(req.UserContent),
			}
		}
	}

	// 2. Rebuilding in progress
	for _, kw := range []string{"開始重建", "動工重建", "著手重建", "重建", "修復", "修繕", "rebuild", "rebuilding", "repair", "restoring"} {
		if strings.Contains(lower, kw) {
			return &WorldActionDetail{
				EntityType:         domain.EntityTypeLocation,
				EntityName:         entityName,
				TargetStatus:       domain.EntityStatusRebuilding,
				PrerequisiteStatus: domain.EntityStatusRuins,
				IsMajorEvent:       false,
				SummaryEN:          buildDefaultStatusSummaryEN(entityName, domain.EntityStatusRebuilding, sumEN),
				SummaryOriginal:    strings.TrimSpace(req.UserContent),
			}
		}
	}

	// 3. Destruction / burning
	for _, kw := range []string{"燒毀", "燒掉", "放火", "點燃", "縱火", "燒成廢墟", "夷為平地", "摧毀", "拆毀", "砸毀", "burn down", "burned down", "set fire", "torch", "destroy", "demolish", "raze"} {
		if strings.Contains(lower, kw) {
			return &WorldActionDetail{
				EntityType:         domain.EntityTypeLocation,
				EntityName:         entityName,
				TargetStatus:       domain.EntityStatusRuins,
				PrerequisiteStatus: domain.EntityStatusIntact,
				IsMajorEvent:       true,
				SummaryEN:          buildDefaultStatusSummaryEN(entityName, domain.EntityStatusRuins, sumEN),
				SummaryOriginal:    strings.TrimSpace(req.UserContent),
			}
		}
	}

	// 4. Contradictory intact / thriving assertion
	for _, kw := range []string{"生意興隆", "熱鬧營業", "完好無損", "燈火通明", "高朋滿座", "依然完好", "bustling", "thriving", "lively and intact", "unharmed"} {
		if strings.Contains(lower, kw) {
			return &WorldActionDetail{
				EntityType:      domain.EntityTypeLocation,
				EntityName:      entityName,
				TargetStatus:    domain.EntityStatusIntact,
				AssertionOnly:   true,
				SummaryEN:       sumEN,
				SummaryOriginal: strings.TrimSpace(req.UserContent),
			}
		}
	}

	// 5. Lethal action against a present NPC (subject to bidirectional Star Calendar death/alive causality)
	for _, kw := range []string{"殺死", "殺掉", "殺了", "刺殺", "斬殺", "滅口", "kill ", "slay ", "murder ", "assassinate "} {
		if strings.Contains(lower, kw) {
			for _, npc := range req.Room.NPCs {
				if isNPCAddressedInMessageWithWorld(npc, combined, req.WorldPack) {
					return &WorldActionDetail{
						EntityType:      domain.EntityTypeNPC,
						EntityName:      npc.ID,
						TargetStatus:    domain.EntityStatusDead,
						IsMajorEvent:    true,
						SummaryEN:       fmt.Sprintf("%s perished during a fatal clash.", npc.Name),
						SummaryOriginal: strings.TrimSpace(req.UserContent),
					}
				}
			}
		}
	}

	return nil
}

func inferTargetLocationName(room domain.RoomContext, text string, wp *domain.WorldPack) string {
	lower := strings.ToLower(text)
	if wp != nil {
		for _, kl := range wp.GenreRules.KnownLocations {
			if kl.Keyword != "" && strings.Contains(lower, strings.ToLower(kl.Keyword)) {
				return kl.Location
			}
		}
	}
	for _, loc := range domain.DefaultMedievalLocations() {
		if strings.Contains(lower, strings.ToLower(loc.Name)) || strings.Contains(lower, strings.ToLower(loc.CanonicalName)) {
			return loc.Name
		}
		for _, alias := range loc.Aliases {
			if alias != "" && strings.Contains(lower, strings.ToLower(alias)) {
				return loc.Name
			}
		}
	}
	if strings.TrimSpace(room.Scene.Location) != "" {
		return strings.TrimSpace(room.Scene.Location)
	}
	return "港邊酒館"
}

func buildDefaultStatusSummaryEN(entityName, status, fallbackText string) string {
	switch status {
	case domain.EntityStatusRuins:
		return fmt.Sprintf("A blaze reduced %s to charred ruins.", entityName)
	case domain.EntityStatusBurning:
		return fmt.Sprintf("Flames are engulfing %s.", entityName)
	case domain.EntityStatusRebuilding:
		return fmt.Sprintf("Reconstruction timber and scaffolding now rise around %s.", entityName)
	case domain.EntityStatusRebuilt:
		return fmt.Sprintf("%s has been rebuilt and stands anew.", entityName)
	case domain.EntityStatusDestroyed:
		return fmt.Sprintf("%s lies shattered and destroyed.", entityName)
	default:
		return fallbackText
	}
}

func looksLikeWorldTimelineAction(content string) bool {
	lower := strings.ToLower(strings.TrimSpace(content))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"燒毀", "燒掉", "放火", "點燃", "縱火", "燒成廢墟", "夷為平地", "摧毀", "拆毀", "砸毀",
		"重建", "修復", "修繕", "重新開張", "生意興隆", "熱鬧營業", "完好無損", "燈火通明", "高朋滿座",
		"殺死", "殺掉", "殺了", "刺殺", "斬殺", "滅口",
		"burn down", "burned down", "set fire", "torch", "destroy", "demolish", "raze",
		"rebuild", "rebuilding", "rebuilt", "repair", "bustling", "thriving",
		"kill ", "slay ", "murder ", "assassinate ",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func settleWorldActionWithLayer1(
	ctx context.Context,
	timelineRepo repository.WorldTimelineRepository,
	extractor WorldActionExtractor,
	plan ChoreographyPlan,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
	userContent, canonicalContent string,
) (updated bool, rejected bool, causalityIntervention bool, state *domain.WorldEntityState, resolvedLoc *domain.Location, factNote string) {
	if timelineRepo == nil {
		return false, false, false, nil, nil, ""
	}
	pack := resolveWorldPackPtr(wp)
	worldID := fallbackStr(rc.WorldID, pack.ID)
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}

	if extractor == nil {
		extractor = &DefaultWorldActionExtractor{}
	}
	detail, err := extractor.ExtractWorldAction(ctx, WorldExtractRequest{
		Room:             rc,
		WorldPack:        &pack,
		SuggestedOp:      plan.WorldOp,
		UserContent:      userContent,
		CanonicalContent: canonicalContent,
	})
	if err != nil || detail == nil || detail.TargetStatus == "" {
		return false, false, false, nil, nil,
			"World entity action is bounded by causality: narrate physical consequences consistently with the established scene without rewriting past events."
	}

	starTs := rc.Scene.StarTimestamp
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		starTs = speaker.CurrentStarTimestamp
	}
	var starTimePtr *domain.StarTime
	if rc.Scene.StarTime != nil {
		norm := rc.Scene.StarTime.Normalize()
		starTimePtr = &norm
		if starTs == 0 {
			starTs = norm.ToTimestamp()
		}
	}

	if detail.EntityType == domain.EntityTypeNPC {
		npcID := detail.EntityName
		npcName := npcID
		for _, n := range rc.NPCs {
			if n.ID == npcID {
				npcName = n.Name
				break
			}
		}
		charID := ""
		if speaker != nil {
			charID = speaker.ID
		}
		sumTrans := map[string]string{domain.DefaultLocale: detail.SummaryEN}
		if detail.SummaryOriginal != "" {
			sumTrans["zh-TW"] = detail.SummaryOriginal
		}
		res, txErr := timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
			WorldID:                worldID,
			EntityType:             domain.EntityTypeNPC,
			EntityID:               npcID,
			TargetStatus:           detail.TargetStatus,
			SummaryEN:              detail.SummaryEN,
			SummaryOriginal:        detail.SummaryOriginal,
			SummaryTranslations:    sumTrans,
			SourceLocale:           "zh-TW",
			IsMajorEvent:           true,
			EffectiveStarTime:      starTimePtr,
			EffectiveStarTimestamp: starTs,
			CausalCharacterID:      charID,
		})
		if txErr != nil || res == nil {
			return false, false, false, nil, nil, ""
		}
		if res.CausalityIntervention {
			interventionStyle := strings.TrimSpace(pack.GenreRules.CausalityInterventionStyle)
			if interventionStyle == "" {
				interventionStyle = "巡邏衛兵及時制止、箭矢失準或相手負傷脫身"
			}
			note := fmt.Sprintf(
				"Layer 1 Causality Intervention (STRICT NPC LIFELINE PROTECTION): Future Star Calendar history already establishes that %s is still alive after this moment. Weave an unstoppable in-world intervention (%s) so %s survives and escapes, with ZERO system error terms.",
				npcName, interventionStyle, npcName,
			)
			return false, true, true, nil, nil, note
		}
		if res.PastContradiction {
			note := fmt.Sprintf("Layer 1 Timeline Fact: %s has already fallen prior to this Star Calendar time.", npcName)
			return false, true, false, nil, nil, note
		}
		if res.State != nil {
			note := fmt.Sprintf("Layer 1 NPC Lifeline Committed: %s transitioned to %s at Star Timestamp %d.", npcName, res.State.Status, starTs)
			return true, false, false, res.State, nil, note
		}
		return false, false, false, nil, nil, ""
	}

	loc, locErr := timelineRepo.ResolveOrCreateLocation(ctx, worldID, detail.EntityName, rc.Scene.RegionID, starTs, &pack)
	if locErr != nil || loc == nil {
		return false, false, false, nil, nil, ""
	}

	charID := ""
	if speaker != nil {
		charID = speaker.ID
	}
	srcLocale := domain.DefaultLocale
	if domain.ContainsNonEnglishScript(userContent) {
		srcLocale = "zh-TW"
	}
	sumTrans := map[string]string{
		domain.DefaultLocale: detail.SummaryEN,
	}
	if detail.SummaryOriginal != "" && srcLocale != domain.DefaultLocale {
		sumTrans[srcLocale] = detail.SummaryOriginal
	}

	res, txErr := timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                worldID,
		EntityType:             fallbackStr(detail.EntityType, domain.EntityTypeLocation),
		EntityID:               loc.ID,
		TargetStatus:           detail.TargetStatus,
		PrerequisiteStatus:     detail.PrerequisiteStatus,
		AssertionOnly:          detail.AssertionOnly,
		SummaryEN:              detail.SummaryEN,
		SummaryOriginal:        detail.SummaryOriginal,
		SummaryTranslations:    sumTrans,
		SourceLocale:           srcLocale,
		IsMajorEvent:           detail.IsMajorEvent,
		EffectiveStarTime:      starTimePtr,
		EffectiveStarTimestamp: starTs,
		CausalCharacterID:      charID,
	})
	if txErr != nil || res == nil {
		return false, false, false, nil, loc, ""
	}

	if res.CausalityIntervention {
		interventionStyle := strings.TrimSpace(pack.GenreRules.CausalityInterventionStyle)
		if interventionStyle == "" {
			interventionStyle = "突降傾盆大雨、巡邏衛兵及時制止或不可抗拒的自然阻礙"
		}
		futureStatus := ""
		if res.ConflictingFutureState != nil {
			futureStatus = res.ConflictingFutureState.Status
		}
		note := fmt.Sprintf(
			"Layer 1 Causality Intervention (STRICT WORLD RULE BLOCK — DO NOT WRITE OR ALLOW DESTRUCTION): A later historical event already depends on %s being intact (future status=%q). Weave an unstoppable, 100%% immersive in-world natural intervention using style (%s) that prevents the action from succeeding, with ZERO system/technical error terms.",
			loc.Name, futureStatus, interventionStyle,
		)
		return false, true, true, nil, loc, note
	}

	if res.PastContradiction {
		established := res.CurrentStatusAtT
		establishedSummary := ""
		if res.ConflictingState != nil {
			establishedSummary = res.ConflictingState.SummaryEN
			if establishedSummary == "" {
				establishedSummary = res.ConflictingState.SummaryOriginal
			}
		}
		note := fmt.Sprintf(
			"Layer 1 Timeline Fact (First-Write-Wins Contradiction Rejected): At this Star Calendar time, %s is already firmly in status %q (%s). Do NOT validate contradictory claims; describe the true established reality naturally via narration and NPCs.",
			loc.Name, established, fallbackStr(establishedSummary, established),
		)
		return false, true, false, nil, loc, note
	}

	if res.NoOp || res.State == nil {
		return false, false, false, nil, loc, ""
	}

	note := fmt.Sprintf(
		"Layer 1 World Timeline Committed: %s transitioned to status %q (%s). Narrate this shared world change vividly and consistently.",
		loc.Name, res.State.Status, fallbackStr(res.State.SummaryEN, res.State.Status),
	)
	return true, false, false, res.State, loc, note
}

// LocationStatusNaturalLabel projects a status enum into an immersive world-appropriate label
// (returning empty string for intact/normal baseline so default scenes remain clean).
func LocationStatusNaturalLabel(status, locale string) string {
	norm := domain.NormalizeLocale(locale)
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", domain.EntityStatusIntact, domain.EntityStatusActive:
		return ""
	case domain.EntityStatusBurning:
		if norm == "en" {
			return "Engulfed in Flames"
		}
		if norm == "zh-CN" {
			return "火势蔓延中"
		}
		return "火勢蔓延中"
	case domain.EntityStatusRuins:
		if norm == "en" {
			return "Charred Ruins"
		}
		if norm == "zh-CN" {
			return "焦黑废墟"
		}
		return "焦黑廢墟"
	case domain.EntityStatusRebuilding:
		if norm == "en" {
			return "Rebuilding"
		}
		return "重建中"
	case domain.EntityStatusRebuilt:
		if norm == "en" {
			return "Newly Rebuilt"
		}
		return "重建落成"
	case domain.EntityStatusDestroyed:
		if norm == "en" {
			return "Destroyed"
		}
		if norm == "zh-CN" {
			return "已毁损"
		}
		return "已毀損"
	case domain.EntityStatusUnderConstruction:
		if norm == "en" {
			return "Under Construction"
		}
		if norm == "zh-CN" {
			return "施工中"
		}
		return "施工中"
	default:
		return ""
	}
}

// IsMajorVisualStatusChange reports whether a status transition warrants generating a new location_visuals image.
func IsMajorVisualStatusChange(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.EntityStatusRuins, domain.EntityStatusRebuilt, domain.EntityStatusDestroyed, domain.EntityStatusBurning:
		return true
	default:
		return false
	}
}

// isNaturalWildernessLocation reports whether the location cue refers to natural wilderness/outdoor terrain
// where injecting "architectural" prompts would erroneously generate buildings or colonnades.
func isNaturalWildernessLocation(locCue string) bool {
	lower := strings.ToLower(strings.TrimSpace(locCue))
	if lower == "" {
		return false
	}
	buildingWords := []string{"酒館", "鐵匠", "魔法塔", "塔", "神殿", "教堂", "城堡", "王宮", "屋", "房", "店", "鋪", "舖", "市場", "市集", "街", "城", "村", "鎮", "農場", "碼頭", "港", "tavern", "forge", "tower", "castle", "temple", "street", "market", "village", "town", "harbor", "house", "inn"}
	for _, bw := range buildingWords {
		if strings.Contains(lower, bw) {
			return false
		}
	}
	natureWords := []string{"森林", "密林", "樹林", "林", "草原", "草地", "荒野", "原野", "山", "山谷", "峽谷", "洞穴", "河", "溪", "湖", "海", "海岸", "沼澤", "沙漠", "雪原", "小路", "道路", "官道", "營地", "forest", "woods", "woodland", "meadow", "grassland", "mountain", "valley", "cave", "river", "lake", "coast", "swamp", "desert", "trail", "road", "camp"}
	for _, nw := range natureWords {
		if strings.Contains(lower, nw) {
			return true
		}
	}
	return false
}

// BuildSceneStateVisualPromptWithWorld constructs a consistent landscape scene image prompt
// anchored on location.VisualSeedPrompt and current entity status (intact vs ruins vs rebuilt).
func BuildSceneStateVisualPromptWithWorld(loc *domain.Location, status string, scene domain.SceneSnapshot, wp *domain.WorldPack) string {
	locName := strings.TrimSpace(scene.Location)
	if loc != nil && strings.TrimSpace(loc.Name) != "" {
		locName = strings.TrimSpace(loc.Name)
	}
	isWilderness := isNaturalWildernessLocation(locName)

	var parts []string
	seenPart := make(map[string]struct{})
	appendUnique := func(s string) {
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if _, exists := seenPart[key]; exists {
			return
		}
		seenPart[key] = struct{}{}
		parts = append(parts, trimmed)
	}

	if loc != nil && strings.TrimSpace(loc.VisualSeedPrompt) != "" {
		appendUnique(loc.VisualSeedPrompt)
	} else {
		locCue := locName
		if loc != nil && strings.TrimSpace(loc.CanonicalName) != "" && !strings.EqualFold(loc.CanonicalName, locName) {
			locCue = strings.TrimSpace(locCue + " " + loc.CanonicalName)
		}
		locTags := LookupMedievalVisualTags(locCue, wp)
		if len(locTags) > 0 {
			if isWilderness {
				appendUnique("wide establishing nature landscape view, untouched wilderness scenery")
			} else {
				appendUnique("wide establishing landscape view, historical architecture and environment")
			}
			for _, t := range locTags {
				appendUnique(t)
			}
		} else if isWilderness {
			appendUnique("wide establishing medieval wilderness landscape, dense natural terrain, empty trail, untouched nature")
		} else {
			appendUnique("wide establishing view of a historical medieval settlement, weathered stone and timber architecture")
		}
	}

	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.EntityStatusRuins:
		appendUnique("aftermath of a devastating fire, charred collapsed timber beams, blackened stone walls, lingering ash and faint smoke, ruined roofless structure")
	case domain.EntityStatusBurning:
		appendUnique("active roaring flames engulfing wooden eaves, glowing embers, thick dark smoke rising into the sky")
	case domain.EntityStatusRebuilding:
		appendUnique("wooden scaffolding, fresh pale oak beams being raised atop scorched stone foundations, active medieval reconstruction")
	case domain.EntityStatusRebuilt:
		appendUnique("newly rebuilt medieval timber and stone architecture, fresh shingles, warm lantern light, restored proud facade")
	case domain.EntityStatusDestroyed:
		appendUnique("shattered masonry rubble, broken timber frames, abandoned ruins")
	}

	weatherCue := strings.Join([]string{scene.Weather, scene.TimeOfDay}, " ")
	for _, t := range LookupMedievalVisualTags(weatherCue, wp) {
		appendUnique(t)
	}
	// Location visuals must use a dedicated landscape/architectural positive prompt with ZERO
	// human/portrait words (and NO "candid", which strongly biases photo models toward street portraits).
	// Keep all anti-human terms strictly in NegativePrompt.
	sceneBase := "wide-angle 35mm architectural and landscape photograph, wide establishing shot, uninhabited scenery, empty medieval environment, natural ambient lighting, film grain, ultra detailed"
	if isWilderness {
		sceneBase = "wide-angle 35mm landscape photograph, wide establishing vista, uninhabited scenery, empty medieval wilderness environment, natural ambient lighting, film grain, ultra detailed"
	}
	combined := SanitizeVisualPositivePrompt(sceneBase + ", " + strings.Join(parts, ", "))
	if len(combined) > 1800 {
		combined = combined[:1800]
	}
	return combined
}

// hydrateSceneTimelineForViewer loads <= asOfStarTs location state, active weather, lazy item fates,
// visual URL, visible ground objects, and NPC lazy-evaluated short-term goal/lifespan overrides
// without mutating DB master tables.
func (d *SceneDirector) hydrateSceneTimelineForViewer(
	ctx context.Context,
	rc *domain.RoomContext,
	asOfStarTs int64,
	viewerLocale string,
	wp *domain.WorldPack,
) []string {
	if d.timelineRepo == nil || rc == nil {
		return nil
	}
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	if asOfStarTs <= 0 && rc.Scene.StarTimestamp > 0 {
		asOfStarTs = rc.Scene.StarTimestamp
	}

	var notes []string
	loc, err := d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, rc.Scene.Location, rc.Scene.RegionID, asOfStarTs, wp)
	if err == nil && loc != nil {
		lifecycle := loc.LifecycleStatusAt(asOfStarTs)
		if lifecycle == domain.LifecycleNotBuilt && asOfStarTs > 0 {
			clearingName := "港邊空地"
			if loc.ID != "loc-harbor-tavern" {
				trimmed := strings.TrimRight(loc.Name, "酒館鐵匠鋪魔法塔農場")
				if strings.TrimSpace(trimmed) != "" {
					clearingName = strings.TrimSpace(trimmed) + "空地"
				}
			}
			rc.Scene.Location = clearingName
			rc.Scene.LocationID = ""
			rc.Scene.LocationSubtitle = ""
			rc.Scene.LocationSubtitleTranslations = nil
			rc.Scene.LocationTranslations = map[string]string{"en": "Open Clearing", "zh-TW": clearingName}
			rc.Scene.LocationStatus = domain.EntityStatusIntact
			rc.Scene.LocationStatusLabel = ""
			rc.Scene.LocationSummary = ""
			rc.Scene.LocationVisualURL = ""
			rc.Scene.MapIcon = "🌿"
			if rc.Scene.PosX == 0 && rc.Scene.PosY == 0 && rc.Scene.PosZ == 0 {
				rc.Scene.PosX = loc.CenterX
				rc.Scene.PosY = loc.CenterY
				rc.Scene.PosZ = loc.CenterZ
			}
			return notes
		}

		rc.Scene.LocationID = loc.ID
		if rc.Scene.PosX == 0 && rc.Scene.PosY == 0 && rc.Scene.PosZ == 0 && (loc.CenterX != 0 || loc.CenterY != 0 || loc.CenterZ != 0) {
			rc.Scene.PosX = loc.CenterX
			rc.Scene.PosY = loc.CenterY
			rc.Scene.PosZ = loc.CenterZ
		}
		if rc.Scene.LocationSubtitle == "" && loc.Subtitle != "" {
			rc.Scene.LocationSubtitle = loc.Subtitle
			rc.Scene.LocationSubtitleTranslations = loc.SubtitleTranslations
		}
		if rc.Scene.MapIcon == "" && loc.MapIcon != "" {
			rc.Scene.MapIcon = loc.MapIcon
		}
		if len(rc.Scene.LocationTranslations) == 0 && len(loc.Translations) > 0 {
			rc.Scene.LocationTranslations = loc.Translations
		}

		status := fallbackStr(loc.DefaultStatus, domain.EntityStatusIntact)
		summary := ""
		if lifecycle == domain.LifecycleUnderConstruction {
			status = domain.EntityStatusUnderConstruction
			rc.Scene.MapIcon = "🚧"
		} else {
			if st, sErr := d.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocation, loc.ID, asOfStarTs); sErr == nil && st != nil {
				status = st.Status
				summary = st.ResolveSummaryForLocale(fallbackStr(viewerLocale, domain.DefaultLocale))
			}
			// Project <= T tenancy era (business name & map icon) without mutating physical shell
			if tn, tErr := d.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocationTenancy, loc.ID, asOfStarTs); tErr == nil && tn != nil {
				if v, ok := tn.StatePayload["name"].(string); ok && strings.TrimSpace(v) != "" {
					rc.Scene.Location = strings.TrimSpace(v)
				}
				if v, ok := tn.StatePayload["map_icon"].(string); ok && strings.TrimSpace(v) != "" {
					rc.Scene.MapIcon = strings.TrimSpace(v)
				}
				if trRaw, ok := tn.StatePayload["translations"].(map[string]any); ok && len(trRaw) > 0 {
					trMap := make(map[string]string, len(trRaw))
					for k, val := range trRaw {
						if s, okS := val.(string); okS {
							trMap[k] = s
						}
					}
					if len(trMap) > 0 {
						rc.Scene.LocationTranslations = trMap
					}
				}
			}
		}
		rc.Scene.LocationStatus = status
		rc.Scene.LocationStatusLabel = LocationStatusNaturalLabel(status, fallbackStr(viewerLocale, "zh-TW"))
		rc.Scene.LocationSummary = summary

		// Hydrate active location_weather at <= asOfStarTs (if within [T_start, ends_at_star_timestamp])
		if wSt, wErr := d.timelineRepo.GetActiveWeatherAt(ctx, worldID, loc.ID, asOfStarTs); wErr == nil && wSt != nil {
			pack := resolveWorldPackPtr(wp)
			if preset, ok := pack.FindWeatherPreset(wSt.Status); ok {
				rc.Scene.Weather = preset.Label
				rc.Scene.WeatherTranslations = preset.Translations
			} else if lbl, okLbl := wSt.StatePayload["weather"].(string); okLbl && strings.TrimSpace(lbl) != "" {
				rc.Scene.Weather = strings.TrimSpace(lbl)
			}
			if endsAt := payloadInt64FromAny(wSt.StatePayload["ends_at_star_timestamp"]); endsAt > 0 {
				rc.Scene.WeatherEndsAtStarTimestamp = endsAt
			}
		} else {
			rc.Scene.WeatherEndsAtStarTimestamp = 0
		}

		// Lazy item fate evaluation (zero background polling) before projecting visible objects
		if d.economyRepo != nil && asOfStarTs > 0 {
			var spawnedThieves []domain.NPC
			fateNotes := ResolveLocationItemFates(
				ctx, d.economyRepo, d.timelineRepo, d.roomNPCRepo, d.memRepo,
				rc, loc, status, asOfStarTs, wp,
				func(n domain.NPC) { spawnedThieves = append(spawnedThieves, n) },
			)
			if len(fateNotes) > 0 {
				notes = append(notes, fateNotes...)
			}
			if len(spawnedThieves) > 0 {
				pack := resolveWorldPackPtr(wp)
				d.scheduleAnomalyBackstoryGeneration(ctx, *rc, spawnedThieves, &pack)
				d.persistRoomContext(ctx, rc.Clone(), spawnedThieves)
			}
		}

		if visuals, vErr := d.timelineRepo.ListLocationVisuals(ctx, worldID, loc.ID, asOfStarTs); vErr == nil && len(visuals) > 0 {
			url, _ := domain.ResolveLocationVisualAt(visuals, asOfStarTs)
			rc.Scene.LocationVisualURL = url
		} else {
			rc.Scene.LocationVisualURL = ""
		}

		if objs, oErr := d.timelineRepo.ListLocationObjectsAt(ctx, worldID, loc.ID, asOfStarTs, 5); oErr == nil {
			rc.Scene.VisibleObjects = objs
		} else {
			rc.Scene.VisibleObjects = nil
		}
	}

	// Overlay <= T NPC location-time presence, companion bindings, lazy-evaluated goals,
	// and dead/lifespan causality without mutating npcs master rows.
	if len(rc.NPCs) > 0 {
		d.applyNPCTimelineAndSchedule(ctx, rc, worldID, asOfStarTs, nil, wp)
		d.projectNPCIdentityAndAppearance(ctx, rc, worldID, asOfStarTs, viewerLocale)
	}

	if rc.Scene.LocationStatus != "" && rc.Scene.LocationStatus != domain.EntityStatusIntact {
		notes = append(notes, fmt.Sprintf(
			"Shared World Timeline Fact at this Star Calendar time: Location %q is currently in status %q (%s). All narration and NPC reactions MUST reflect this reality.",
			rc.Scene.Location, rc.Scene.LocationStatus, fallbackStr(rc.Scene.LocationSummary, rc.Scene.LocationStatus),
		))
	}
	if len(rc.Scene.VisibleObjects) > 0 {
		var names []string
		for _, o := range rc.Scene.VisibleObjects {
			names = append(names, o.Name)
		}
		notes = append(notes, fmt.Sprintf("Visible objects currently left at %s: %s.", rc.Scene.Location, strings.Join(names, ", ")))
	}
	return notes
}

func (d *SceneDirector) applyNPCTimelineAndSchedule(
	ctx context.Context,
	rc *domain.RoomContext,
	worldID string,
	asOfStarTs int64,
	rels map[string]*domain.NPCPlayerRelationship,
	wp *domain.WorldPack,
) bool {
	if rc == nil || len(rc.NPCs) == 0 {
		return false
	}
	if worldID == "" {
		worldID = fallbackStr(rc.WorldID, domain.DefaultWorldID)
		if wp != nil && wp.ID != "" {
			worldID = wp.ID
		}
	}
	var (
		travelingElsewhere map[string]bool
		locationOverrides  map[string]string
	)
	if d.timelineRepo != nil {
		npcIDs := make([]string, 0, len(rc.NPCs))
		for _, n := range rc.NPCs {
			npcIDs = append(npcIDs, n.ID)
		}
		if timelineStates, gErr := d.timelineRepo.ListNPCTimelineStatesAt(ctx, worldID, npcIDs, asOfStarTs); gErr == nil && len(timelineStates) > 0 {
			goalStates, _ := d.timelineRepo.ListNPCGoalStatesAt(ctx, worldID, npcIDs, asOfStarTs)
			travelingElsewhere = make(map[string]bool)
			locationOverrides = make(map[string]string)
			viewerCharID := strings.TrimSpace(rc.CharacterID)
			for i := range rc.NPCs {
				if goalSt, hasGoal := goalStates[rc.NPCs[i].ID]; hasGoal {
					if g, okG := goalSt.StatePayload["short_term_goal"].(string); okG && strings.TrimSpace(g) != "" {
						rc.NPCs[i].ShortTermGoal = strings.TrimSpace(g)
					}
				}
				if gst, ok := timelineStates[rc.NPCs[i].ID]; ok {
					if strings.EqualFold(gst.Status, domain.EntityStatusDead) {
						rc.NPCs[i].DeathStarTimestamp = gst.EffectiveStarTimestamp
						rc.NPCs[i].IsActive = false
						rc.NPCs[i].IsEngaged = false
						continue
					}
					if g, okG := gst.StatePayload["short_term_goal"].(string); okG && strings.TrimSpace(g) != "" {
						rc.NPCs[i].ShortTermGoal = strings.TrimSpace(g)
					}
					if errandProj, isErrand := ProjectErrandScheduleAt(gst.StatePayload, viewerCharID, rc.Scene.LocationID, rc.Scene.Location, asOfStarTs); isErrand {
						if errandProj.PresentAtCurrentScene {
							rc.NPCs[i].ClearDepartureState()
							rc.NPCs[i].Errand = nil
							rc.NPCs[i].SceneTier = ""
							if errandProj.Phase == domain.ErrandStatusAtErrand || viewerCharID != errandProj.OwnerCharacterID {
								rc.NPCs[i].Mobility = domain.NPCMobilityTransient
								if viewerCharID != errandProj.OwnerCharacterID {
									rc.NPCs[i].ShortTermGoal = fmt.Sprintf("Waiting at %s on an errand; politely declines joining other companions.", errandProj.PhysicalLocation)
								}
							}
							if errandProj.PhysicalLocation != "" {
								rc.NPCs[i].Location = errandProj.PhysicalLocation
								locationOverrides[rc.NPCs[i].ID] = errandProj.PhysicalLocation
							}
						} else if errandProj.ShowErrandCardForOwner {
							travelingElsewhere[rc.NPCs[i].ID] = true
							rc.NPCs[i].IsActive = false
							rc.NPCs[i].IsEngaged = false
							rc.NPCs[i].SceneTier = domain.NPCSceneTierErrand
							rc.NPCs[i].Errand = errandProj.ErrandView
						} else {
							travelingElsewhere[rc.NPCs[i].ID] = true
							rc.NPCs[i].Errand = nil
						}
						continue
					}
					rc.NPCs[i].Errand = nil
					compCharID := ""
					if c, okC := gst.StatePayload["companion_character_id"].(string); okC {
						compCharID = strings.TrimSpace(c)
					}
					presenceStatus := ""
					if ps, okPS := gst.StatePayload["presence_status"].(string); okPS {
						presenceStatus = strings.TrimSpace(ps)
					}
					tmpLoc := ""
					if l, okL := gst.StatePayload["location"].(string); okL {
						tmpLoc = strings.TrimSpace(l)
					}

					if compCharID != "" {
						if viewerCharID != "" && compCharID == viewerCharID {
							rc.NPCs[i].ClearDepartureState()
							rc.NPCs[i].Mobility = domain.NPCMobilityCompanion
							if rc.Scene.Location != "" {
								rc.NPCs[i].Location = rc.Scene.Location
							} else if tmpLoc != "" {
								rc.NPCs[i].Location = tmpLoc
							}
						} else if viewerCharID != "" {
							travelingElsewhere[rc.NPCs[i].ID] = true
							rc.NPCs[i].Mobility = domain.NPCMobilityAnchored
							if tmpLoc != "" {
								rc.NPCs[i].Location = tmpLoc
								locationOverrides[rc.NPCs[i].ID] = tmpLoc
							}
						}
						continue
					}

					if strings.EqualFold(gst.Status, domain.EntityStatusAbsent) || strings.EqualFold(presenceStatus, domain.EntityStatusAbsent) {
						travelingElsewhere[rc.NPCs[i].ID] = true
						departedTo, _ := gst.StatePayload["departed_to_location"].(string)
						departedTo = strings.TrimSpace(departedTo)
						inSceneDep, _ := gst.StatePayload["in_scene_departure"].(bool)
						if departedTo != "" {
							rc.NPCs[i].MarkDepartedInScene("", departedTo, gst.EffectiveStarTimestamp)
							locationOverrides[rc.NPCs[i].ID] = departedTo
						} else if inSceneDep && tmpLoc != "" {
							rc.NPCs[i].MarkDepartedInScene(tmpLoc, "", gst.EffectiveStarTimestamp)
						} else {
							rc.NPCs[i].IsActive = false
							rc.NPCs[i].IsEngaged = false
						}
						continue
					}
					if tmpLoc != "" {
						rc.NPCs[i].Location = tmpLoc
						locationOverrides[rc.NPCs[i].ID] = tmpLoc
					}
					if strings.EqualFold(presenceStatus, domain.NPCMobilityAnchored) || strings.EqualFold(presenceStatus, domain.NPCMobilityAnchoredResident) {
						if rc.NPCs[i].EffectiveMobility() == domain.NPCMobilityCompanion {
							rc.NPCs[i].Mobility = domain.NPCMobilityAnchored
						}
					}
				}
			}
		}
	}
	if rels == nil && rc.CharacterID != "" && d.relRepo != nil {
		rels = make(map[string]*domain.NPCPlayerRelationship, len(rc.NPCs))
		for _, n := range rc.NPCs {
			if rel, rErr := d.relRepo.GetRelationship(ctx, worldID, n.ID, rc.CharacterID); rErr == nil && rel != nil {
				rels[n.ID] = rel
			}
		}
	}
	return ApplyNPCScheduleAndLocationFilterWithTimeline(rc, asOfStarTs, rc.Scene.TimeOfDay, rels, wp, travelingElsewhere, locationOverrides)
}

func (d *SceneDirector) projectNPCIdentityAndAppearance(
	ctx context.Context,
	rc *domain.RoomContext,
	worldID string,
	asOfStarTs int64,
	viewerLocale string,
) {
	if d.timelineRepo == nil || rc == nil || len(rc.NPCs) == 0 {
		return
	}
	if worldID == "" {
		worldID = fallbackStr(rc.WorldID, domain.DefaultWorldID)
	}
	npcIDs := make([]string, 0, len(rc.NPCs))
	for i := range rc.NPCs {
		rc.NPCs[i].CaptureBaseIdentity()
		npcIDs = append(npcIDs, rc.NPCs[i].ID)
	}
	idMap, _ := d.timelineRepo.ListEntityTimelineStates(ctx, worldID, domain.EntityTypeNPCIdentity, npcIDs, asOfStarTs)
	appMap, _ := d.timelineRepo.ListEntityTimelineStates(ctx, worldID, domain.EntityTypeNPCAppearance, npcIDs, asOfStarTs)
	for i := range rc.NPCs {
		id := rc.NPCs[i].ID
		ApplyNPCIdentityAndAppearanceProjection(&rc.NPCs[i], idMap[id], appMap[id], rc.CharacterID, viewerLocale)
	}
}

// WeatherCommitOutcome describes the result of validating/committing a location_weather event.
type WeatherCommitOutcome struct {
	Approved              bool
	CausalityIntervention bool
	EstablishedWeather    string
	EstablishedEndsAt     int64
	WeatherTranslations   map[string]string
	FactNote              string
}

// CommitWeatherTransitionWithCausality enforces First-Write-Wins + [T_start, ends_at] lock
// on world_entity_states (entity_type = 'location_weather').
func CommitWeatherTransitionWithCausality(
	ctx context.Context,
	timelineRepo repository.WorldTimelineRepository,
	wp *domain.WorldPack,
	loc *domain.Location,
	weatherRaw string,
	requestedDurationMinutes int,
	starTs int64,
	charID string,
	sourceMessageID string,
) WeatherCommitOutcome {
	pack := resolveWorldPackPtr(wp)
	preset, ok := pack.FindWeatherPreset(weatherRaw)
	if !ok {
		preset = domain.WeatherPreset{
			Key:                    "custom_" + strings.ToLower(strings.ReplaceAll(strings.TrimSpace(weatherRaw), " ", "_")),
			Label:                  strings.TrimSpace(weatherRaw),
			DegradationMultiplier:  1.0,
			MinDurationMinutes:     60,
			MaxDurationMinutes:     360,
			DefaultDurationMinutes: 180,
		}
		if len(preset.Key) > 48 {
			preset.Key = preset.Key[:48]
		}
	}
	if timelineRepo == nil || loc == nil {
		dur := pack.ResolveWeatherDuration(preset, requestedDurationMinutes, starTs)
		return WeatherCommitOutcome{
			Approved:            true,
			EstablishedWeather:  preset.Label,
			EstablishedEndsAt:   starTs + int64(dur),
			WeatherTranslations: preset.Translations,
		}
	}

	worldID := fallbackStr(loc.WorldID, pack.ID)
	dur := pack.ResolveWeatherDuration(preset, requestedDurationMinutes, starTs)
	endsAt := starTs + int64(dur)
	effST := domain.StarTimeFromTimestamp(starTs)
	endST := domain.StarTimeFromTimestamp(endsAt)

	sumEN := fmt.Sprintf("Weather at %s shifted to %s until %s.",
		fallbackStr(loc.CanonicalName, loc.Name), preset.DisplayLabel("en"), pack.FormatStarTimeShort(endST))
	sumZH := fmt.Sprintf("%s的天候轉為%s，預計持續至%s。",
		loc.Name, preset.Label, pack.FormatStarTimeShort(endST))
	sumTrans := map[string]string{
		"en":    sumEN,
		"zh-TW": sumZH,
	}

	res, err := timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:            worldID,
		EntityType:         domain.EntityTypeLocationWeather,
		EntityID:           loc.ID,
		TargetStatus:       preset.Key,
		PrerequisiteStatus: "",
		StatePayload: map[string]any{
			"weather":                preset.Label,
			"weather_key":            preset.Key,
			"weather_translations":   preset.Translations,
			"duration_minutes":       dur,
			"ends_at_star_timestamp": endsAt,
			"degradation_multiplier": preset.DegradationMultiplier,
		},
		SummaryEN:              sumEN,
		SummaryOriginal:        sumZH,
		SummaryTranslations:    sumTrans,
		SourceLocale:           "zh-TW",
		IsMajorEvent:           false,
		EffectiveStarTime:      &effST,
		EffectiveStarTimestamp: starTs,
		CausalCharacterID:      charID,
		SourceMessageID:        sourceMessageID,
	})
	if err != nil || res == nil {
		return WeatherCommitOutcome{
			Approved:            true,
			EstablishedWeather:  preset.Label,
			EstablishedEndsAt:   endsAt,
			WeatherTranslations: preset.Translations,
		}
	}

	if res.CausalityIntervention || res.PastContradiction {
		established := preset.Label
		establishedTr := preset.Translations
		var estEnds int64
		conflict := res.ConflictingState
		if conflict == nil {
			conflict = res.ConflictingFutureState
		}
		if conflict != nil {
			if p, found := pack.FindWeatherPreset(conflict.Status); found {
				established = p.Label
				establishedTr = p.Translations
			} else if lbl, okL := conflict.StatePayload["weather"].(string); okL && strings.TrimSpace(lbl) != "" {
				established = strings.TrimSpace(lbl)
			}
			estEnds = payloadInt64FromAny(conflict.StatePayload["ends_at_star_timestamp"])
		}
		note := fmt.Sprintf(
			"Layer 1 Weather Causality Intervention (FIRST-WRITE-WINS): The sky over %s is already locked as %q on this Star Calendar timeline. Do NOT change the weather to %q; keep %q and narrate the unyielding weather naturally with ZERO system terms.",
			loc.Name, established, preset.Label, established,
		)
		return WeatherCommitOutcome{
			Approved:              false,
			CausalityIntervention: true,
			EstablishedWeather:    established,
			EstablishedEndsAt:     estEnds,
			WeatherTranslations:   establishedTr,
			FactNote:              note,
		}
	}

	return WeatherCommitOutcome{
		Approved:            true,
		EstablishedWeather:  preset.Label,
		EstablishedEndsAt:   endsAt,
		WeatherTranslations: preset.Translations,
	}
}

func payloadInt64FromAny(v any) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	case json.Number:
		parsed, _ := n.Int64()
		return parsed
	case string:
		parsed, _ := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return parsed
	default:
		return 0
	}
}

// scheduleMajorEventNPCLazyEval runs asynchronously in Layer 4 after a major world entity event
// commits, updating affected anchored NPCs' short_term_goal inside world_entity_states (never mutating npcs table).
func (d *SceneDirector) scheduleMajorEventNPCLazyEval(
	ctx context.Context,
	rc domain.RoomContext,
	loc *domain.Location,
	eventState *domain.WorldEntityState,
	wp *domain.WorldPack,
) {
	if d.timelineRepo == nil || loc == nil || eventState == nil || !eventState.IsMajorEvent {
		return
	}
	pack := resolveWorldPackPtr(wp)
	rcCopy := rc.Clone()
	locCopy := *loc
	evCopy := *eventState
	bgCtx := context.WithoutCancel(ctx)

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, d.effectiveLLMTimeout(20*time.Second))
		defer cancel()

		for _, npc := range rcCopy.NPCs {
			if npc.Mobility != domain.NPCMobilityAnchored {
				continue
			}
			if !LocationsMatch(npc.HomeLocation, locCopy.Name) && !LocationsMatch(npc.HomeLocation, locCopy.CanonicalName) {
				continue
			}

			goal, tempLoc := d.computeLazyNPCGoal(tCtx, npc, locCopy, evCopy, &pack)
			if strings.TrimSpace(goal) == "" {
				continue
			}
			payload := map[string]any{
				"short_term_goal":     goal,
				"location":            tempLoc,
				"trigger_location_id": locCopy.ID,
				"trigger_event_id":    evCopy.ID,
				"trigger_status":      evCopy.Status,
			}
			_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(tCtx, repository.EntityStateTransitionRequest{
				WorldID:                evCopy.WorldID,
				EntityType:             domain.EntityTypeNPC,
				EntityID:               npc.ID,
				TargetStatus:           domain.EntityStatusGoalUpdated,
				StatePayload:           payload,
				SummaryEN:              fmt.Sprintf("%s adjusted short-term goal after %s became %s.", npc.Name, locCopy.CanonicalName, evCopy.Status),
				SummaryOriginal:        goal,
				SourceLocale:           "zh-TW",
				IsMajorEvent:           false,
				EffectiveStarTime:      evCopy.EffectiveStarTime,
				EffectiveStarTimestamp: evCopy.EffectiveStarTimestamp,
				CausalCharacterID:      evCopy.CausalCharacterID,
				SourceMessageID:        evCopy.SourceMessageID,
			})
		}
	}()
}

func (d *SceneDirector) computeLazyNPCGoal(
	ctx context.Context,
	npc domain.NPC,
	loc domain.Location,
	ev domain.WorldEntityState,
	wp *domain.WorldPack,
) (string, string) {
	if d.completer != nil {
		sys := fmt.Sprintf(`You are the Layer 4 NPC Lazy Goal Evaluator for %s.
Given a major world event at an anchored NPC's home location, output ONLY valid JSON:
{"short_term_goal":"concise Traditional Chinese immediate goal","location":"temporary nearby location name"}`, fallbackStr(wp.DisplayName, "Taleweaving"))
		usr := fmt.Sprintf("NPC: %s (%s), life_goal=%q\nLocation: %s became %s (%s)",
			npc.Name, npc.RPGClass, npc.LifeGoal, loc.Name, ev.Status, ev.SummaryEN)
		meta := &LLMCallMeta{}
		callCtx := WithLLMCallMeta(WithOllamaFormat(WithOllamaThink(ctx, true), "json"), meta)
		started := time.Now()
		raw, err := d.completer.Complete(callCtx, sys, usr)
		elapsedMs := time.Since(started).Milliseconds()
		if err == nil {
			if cleaned := extractJSONObject(raw); cleaned != "" {
				var parsed struct {
					ShortTermGoal string `json:"short_term_goal"`
					Location      string `json:"location"`
				}
				if json.Unmarshal([]byte(cleaned), &parsed) == nil && strings.TrimSpace(parsed.ShortTermGoal) != "" {
					d.recordLLMLogFromMeta(wp.ID, "", "lazy_goal", npc.ID, meta, sys+"\n\n"+usr, raw, "ok", nil, elapsedMs)
					return strings.TrimSpace(parsed.ShortTermGoal), fallbackStr(strings.TrimSpace(parsed.Location), loc.Name)
				}
			}
			d.recordLLMLogFromMeta(wp.ID, "", "lazy_goal", npc.ID, meta, sys+"\n\n"+usr, raw, "parse_error", nil, elapsedMs)
		} else {
			d.recordLLMLogFromMeta(wp.ID, "", "lazy_goal", npc.ID, meta, sys+"\n\n"+usr, "", "error", err, elapsedMs)
		}
	}

	switch strings.ToLower(ev.Status) {
	case domain.EntityStatusRuins, domain.EntityStatusDestroyed, domain.EntityStatusBurning:
		return fmt.Sprintf("在%s外暫棲籌錢重建並查明災禍起因", loc.Name), loc.Name + "外廣場"
	case domain.EntityStatusRebuilt:
		return fmt.Sprintf("重返煥然一新的%s招呼往來旅人", loc.Name), loc.Name
	default:
		return fmt.Sprintf("留意%s近況並繼續日常事務", loc.Name), loc.Name
	}
}

func (d *SceneDirector) scheduleLocationVisualCheck(
	ctx context.Context,
	rc domain.RoomContext,
	status string,
	entityStateID string,
	sourceMessageID string,
	forceForStatusChange bool,
	wp *domain.WorldPack,
) {
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	enabled := d.locationVisualsEnabled
	d.mu.RUnlock()
	if !enabled || gen == nil || up == nil || d.timelineRepo == nil || strings.TrimSpace(rc.Scene.Location) == "" {
		return
	}

	pack := resolveWorldPackPtr(wp)
	rcCopy := rc.Clone()
	bgCtx := context.WithoutCancel(ctx)
	targetStatus := fallbackStr(strings.ToLower(strings.TrimSpace(status)), domain.EntityStatusIntact)

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, 15*time.Second)
		defer cancel()

		var (
			loc *domain.Location
			err error
		)
		if rcCopy.Scene.LocationID != "" {
			loc, err = d.timelineRepo.GetLocationByID(tCtx, pack.ID, rcCopy.Scene.LocationID)
		}
		if loc == nil {
			loc, err = d.timelineRepo.ResolveOrCreateLocation(tCtx, pack.ID, rcCopy.Scene.Location, rcCopy.Scene.RegionID, rcCopy.Scene.StarTimestamp, &pack)
		}
		if err != nil || loc == nil {
			return
		}
		effTs := rcCopy.Scene.StarTimestamp
		existing, err := d.timelineRepo.ListLocationVisuals(tCtx, pack.ID, loc.ID, effTs)
		if err != nil {
			return
		}
		if !forceForStatusChange && len(existing) > 0 {
			return
		}
		if forceForStatusChange {
			for _, ex := range existing {
				if strings.EqualFold(ex.Status, targetStatus) && ex.EffectiveStarTimestamp == effTs {
					return
				}
			}
		}

		var effST domain.StarTime
		if rcCopy.Scene.StarTime != nil {
			effST = rcCopy.Scene.StarTime.Normalize()
		} else {
			effST = domain.StarTimeFromTimestamp(effTs)
		}
		if !forceForStatusChange && len(existing) == 0 {
			effTs = 0
			effST = domain.StarTime{Year: 0, Month: 1, Day: 1, Hour: 0, Minute: 0}
		}

		d.enqueueAvatarJob(avatarJob{
			Kind:                   "location_visual",
			RoomID:                 rcCopy.RoomID,
			WorldID:                pack.ID,
			Location:               *loc,
			LocationStatus:         targetStatus,
			EntityStateID:          entityStateID,
			SceneSnapshot:          rcCopy.Scene,
			EffectiveStarTime:      effST,
			EffectiveStarTimestamp: effTs,
			SourceMessageID:        sourceMessageID,
		})
	}()
}

func (d *SceneDirector) processLocationVisualJob(job avatarJob) {
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	d.mu.RUnlock()
	if gen == nil || up == nil || d.timelineRepo == nil || job.Location.ID == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()

	existing, err := d.timelineRepo.ListLocationVisuals(ctx, job.WorldID, job.Location.ID, -1)
	if err == nil {
		for _, ex := range existing {
			if strings.EqualFold(ex.Status, job.LocationStatus) && ex.EffectiveStarTimestamp == job.EffectiveStarTimestamp {
				return
			}
		}
	}

	if !d.tryConsumeDailyAvatarQuota() {
		if d.logger != nil {
			d.logger.Warn("location_visual.daily_limit_reached", "location_id", job.Location.ID, "limit", d.avatarDailyLimit)
		}
		return
	}

	wp := d.resolveWorldPack(ctx, fallbackStr(job.WorldID, job.Location.WorldID))
	visualSeed := job.Location.VisualSeed
	if visualSeed <= 0 {
		visualSeed = domain.DeriveLocationVisualSeed(job.Location.ID)
	}
	visualPrompt := BuildSceneStateVisualPromptWithWorld(&job.Location, job.LocationStatus, job.SceneSnapshot, wp)
	_ = d.timelineRepo.UpdateLocationVisualSeed(ctx, wp.ID, job.Location.ID, job.Location.VisualSeedPrompt, visualSeed)

	sceneNeg := strings.TrimSpace(wp.VisualPipeline.BaseNegative)
	noPeopleNeg := "person, people, human, portrait, face, close-up face, selfie, man, woman, character, figure, crowd"
	if sceneNeg != "" {
		sceneNeg = sceneNeg + ", " + noPeopleNeg
	} else {
		sceneNeg = noPeopleNeg
	}

	res, err := gen.GenerateAvatar(ctx, AvatarGenerateRequest{
		NPCID:            job.Location.ID,
		Prompt:           visualPrompt,
		NegativePrompt:   sceneNeg,
		Preset:           VisualPresetScene,
		Seed:             visualSeed,
		Steps:            4,
		WorkflowTemplate: wp.VisualPipeline.WorkflowTemplate,
		VisualPipeline:   &wp.VisualPipeline,
	})
	if err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("location_visual.generate_failed", "location_id", job.Location.ID, "status", job.LocationStatus, "error", err.Error())
		}
		return
	}

	visID := domain.NewULID()
	ext := ImageExtensionForContentType(res.ContentType)
	objectKey := fmt.Sprintf("locations/%s/%d_%s.%s", job.Location.ID, job.EffectiveStarTimestamp, visID, ext)
	publicURL, err := up.PutObject(ctx, objectKey, res.ContentType, res.ImageBytes)
	if err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("location_visual.r2_upload_failed", "location_id", job.Location.ID, "object_key", objectKey, "error", err.Error())
		}
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	effST := job.EffectiveStarTime.Normalize()
	record := domain.LocationVisual{
		ID:                     visID,
		WorldID:                wp.ID,
		LocationID:             job.Location.ID,
		EntityStateID:          job.EntityStateID,
		Status:                 fallbackStr(job.LocationStatus, domain.EntityStatusIntact),
		VisualSeed:             visualSeed,
		ImageURL:               publicURL,
		VisualPrompt:           visualPrompt,
		EffectiveStarTime:      &effST,
		EffectiveStarTimestamp: job.EffectiveStarTimestamp,
		SourceMessageID:        job.SourceMessageID,
		CreatedAt:              now,
	}
	if err := d.timelineRepo.AppendLocationVisual(ctx, record); err != nil {
		d.refundDailyAvatarQuota()
		if d.logger != nil {
			d.logger.Warn("location_visual.persist_failed", "location_id", job.Location.ID, "error", err.Error())
		}
		return
	}

	d.mu.Lock()
	d.updateRoomSessionsLocked(job.RoomID, func(rc *domain.RoomContext) {
		if rc.Scene.LocationID == job.Location.ID || LocationsMatch(rc.Scene.Location, job.Location.Name) {
			rc.Scene.LocationVisualURL = publicURL
		}
	})
	d.mu.Unlock()

	publicRec := record
	publicRec.VisualPrompt = ""
	publicRec.VisualSeed = 0
	_ = d.broker.Publish(ctx, job.RoomID, domain.WSEvent{
		Type:                   "location.visual.updated",
		RoomID:                 job.RoomID,
		LocationID:             job.Location.ID,
		LocationVisual:         &publicRec,
		ImageURL:               publicURL,
		EffectiveStarTimestamp: record.EffectiveStarTimestamp,
		CreatedAt:              now,
	})
}

func speakerIDOrEmpty(speaker *domain.PlayerCharacterContext) string {
	if speaker == nil {
		return ""
	}
	return speaker.ID
}

// persistNPCTimelineTransitions appends location-time presence and companion bindings for NPCs
// into world_entity_states (entity_type = 'npc') with bidirectional causality enforcement.
func (d *SceneDirector) persistNPCTimelineTransitions(
	ctx context.Context,
	rc *domain.RoomContext,
	prevNPCs []domain.NPC,
	newlySpawned []domain.NPC,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
	sourceMsgID string,
) (causalityBlocked bool, blockNotes []string) {
	if d.timelineRepo == nil || rc == nil {
		return false, nil
	}
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	charID := strings.TrimSpace(rc.CharacterID)
	if charID == "" && speaker != nil {
		charID = strings.TrimSpace(speaker.ID)
	}
	starTs := rc.Scene.StarTimestamp
	if speaker != nil && speaker.CurrentStarTimestamp > 0 {
		starTs = speaker.CurrentStarTimestamp
	}
	var starTimePtr *domain.StarTime
	if rc.Scene.StarTime != nil {
		cp := rc.Scene.StarTime.Normalize()
		starTimePtr = &cp
	} else if starTs > 0 {
		st := domain.StarTimeFromTimestamp(starTs)
		starTimePtr = &st
	}

	locName := strings.TrimSpace(rc.Scene.Location)
	locID := strings.TrimSpace(rc.Scene.LocationID)
	if locID == "" && locName != "" {
		if loc, err := d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, locName, rc.Scene.RegionID, starTs, wp); err == nil && loc != nil {
			locID = loc.ID
			rc.Scene.LocationID = loc.ID
		}
	}

	prevByID := make(map[string]domain.NPC, len(prevNPCs))
	for _, p := range prevNPCs {
		prevByID[p.ID] = p
	}
	spawnedSet := make(map[string]bool, len(newlySpawned))
	for _, sp := range newlySpawned {
		spawnedSet[sp.ID] = true
	}

	for i := range rc.NPCs {
		npc := &rc.NPCs[i]
		prev, hadPrev := prevByID[npc.ID]
		isNew := spawnedSet[npc.ID]
		curMob := npc.EffectiveMobility()
		prevMob := ""
		if hadPrev {
			prevMob = prev.EffectiveMobility()
		}

		shouldWrite := false
		targetStatus := domain.EntityStatusPresent
		compCharID := ""
		npcLoc := fallbackStr(npc.Location, locName)
		extraPayload := map[string]any{}

		if isNew {
			shouldWrite = true
			if curMob == domain.NPCMobilityCompanion && charID != "" {
				targetStatus = domain.EntityStatusTraveling
				compCharID = charID
			}
		} else if hadPrev && prev.IsActive && !npc.IsActive && npc.DepartedStarTimestamp > 0 {
			shouldWrite = true
			if strings.TrimSpace(npc.DepartedToLocation) != "" {
				targetStatus = domain.EntityStatusPresent
				npcLoc = strings.TrimSpace(npc.DepartedToLocation)
				extraPayload["departed_to_location"] = npcLoc
			} else {
				targetStatus = domain.EntityStatusAbsent
				npcLoc = fallbackStr(npc.DepartedFromLocation, npcLoc)
				extraPayload["in_scene_departure"] = true
				extraPayload["departed_to_location"] = ""
			}
		} else if hadPrev && !prev.IsActive && npc.IsActive && (prev.DepartedStarTimestamp > 0 || npc.IsDynamic) {
			shouldWrite = true
			if curMob == domain.NPCMobilityCompanion && charID != "" {
				targetStatus = domain.EntityStatusTraveling
				compCharID = charID
			}
		} else if curMob == domain.NPCMobilityCompanion && charID != "" {
			if prevMob != domain.NPCMobilityCompanion || !LocationsMatch(prev.Location, npcLoc) {
				shouldWrite = true
				targetStatus = domain.EntityStatusTraveling
				compCharID = charID
			}
		} else if hadPrev && prevMob == domain.NPCMobilityCompanion && curMob != domain.NPCMobilityCompanion {
			shouldWrite = true
			targetStatus = domain.EntityStatusPresent
			compCharID = ""
		}

		if !shouldWrite {
			continue
		}

		payloadMap := map[string]any{
			"location_id":            locID,
			"location":               npcLoc,
			"presence_status":        curMob,
			"companion_character_id": compCharID,
		}
		for k, v := range extraPayload {
			payloadMap[k] = v
		}
		if targetStatus == domain.EntityStatusAbsent {
			payloadMap["presence_status"] = domain.EntityStatusAbsent
		}

		res, err := d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
			WorldID:                worldID,
			EntityType:             domain.EntityTypeNPC,
			EntityID:               npc.ID,
			TargetStatus:           targetStatus,
			PrerequisiteStatus:     domain.EntityStatusAlive,
			StatePayload:           payloadMap,
			SummaryEN:              fmt.Sprintf("%s is %s at %s.", npc.DisplayCanonicalName(), targetStatus, npcLoc),
			SummaryOriginal:        fmt.Sprintf("%s於%s呈現「%s」狀態。", npc.Name, npcLoc, curMob),
			SourceLocale:           "zh-TW",
			IsMajorEvent:           false,
			EffectiveStarTime:      starTimePtr,
			EffectiveStarTimestamp: starTs,
			CausalCharacterID:      charID,
			SourceMessageID:        sourceMsgID,
		})
		if err == nil && res != nil && !res.Approved {
			causalityBlocked = true
			if curMob == domain.NPCMobilityCompanion {
				npc.Mobility = domain.NPCMobilityAnchored
				npc.IsActive = false
				npc.IsEngaged = false
				blockNotes = append(blockNotes, fmt.Sprintf(
					"World Timeline Causality: %s is already bound to another path or commitment in the shared timeline and cannot join %s as a companion right now; narrate their polite refusal or urgent prior duty in-world.",
					npc.DisplayCanonicalName(), fallbackStr(locName, "this place"),
				))
			}
		}
	}
	return causalityBlocked, blockNotes
}
