package director

import (
	"context"
	"encoding/json"
	"fmt"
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
		"burn down", "burned down", "set fire", "torch", "destroy", "demolish", "raze",
		"rebuild", "rebuilding", "rebuilt", "repair", "bustling", "thriving",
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

// BuildSceneStateVisualPromptWithWorld constructs a consistent landscape scene image prompt
// anchored on location.VisualSeedPrompt and current entity status (intact vs ruins vs rebuilt).
func BuildSceneStateVisualPromptWithWorld(loc *domain.Location, status string, scene domain.SceneSnapshot, wp *domain.WorldPack) string {
	var parts []string
	if loc != nil && strings.TrimSpace(loc.VisualSeedPrompt) != "" {
		parts = append(parts, strings.TrimSpace(loc.VisualSeedPrompt))
	} else {
		cue := strings.Join([]string{scene.Location, scene.Weather, scene.TimeOfDay, scene.Atmosphere}, " ")
		tags := LookupMedievalVisualTags(cue, wp)
		if len(tags) > 0 {
			parts = append(parts, "wide establishing landscape view, no modern elements")
			parts = append(parts, tags...)
		} else {
			parts = append(parts, "wide establishing view of a historical medieval settlement, weathered stone and timber architecture")
		}
	}

	switch strings.ToLower(strings.TrimSpace(status)) {
	case domain.EntityStatusRuins:
		parts = append(parts, "aftermath of a devastating fire, charred collapsed timber beams, blackened stone walls, lingering ash and faint smoke, ruined roofless structure")
	case domain.EntityStatusBurning:
		parts = append(parts, "active roaring flames engulfing wooden eaves, glowing embers, thick dark smoke rising into the sky")
	case domain.EntityStatusRebuilding:
		parts = append(parts, "wooden scaffolding, fresh pale oak beams being raised atop scorched stone foundations, active medieval reconstruction")
	case domain.EntityStatusRebuilt:
		parts = append(parts, "newly rebuilt medieval timber and stone architecture, fresh shingles, warm lantern light, restored proud facade")
	case domain.EntityStatusDestroyed:
		parts = append(parts, "shattered masonry rubble, broken timber frames, abandoned ruins")
	}

	cue := strings.Join([]string{scene.Weather, scene.TimeOfDay}, " ")
	for _, t := range LookupMedievalVisualTags(cue, wp) {
		parts = append(parts, t)
	}
	pos, _ := BuildLayeredVisualPromptsWithWorld(strings.Join(parts, ", "), "", wp)
	return pos
}

// hydrateSceneTimelineForViewer loads <= asOfStarTs location state, visual URL, visible ground objects,
// and NPC lazy-evaluated short-term goal overrides without mutating DB master tables.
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

	loc, err := d.timelineRepo.ResolveOrCreateLocation(ctx, worldID, rc.Scene.Location, rc.Scene.RegionID, asOfStarTs, wp)
	if err == nil && loc != nil {
		rc.Scene.LocationID = loc.ID
		if len(rc.Scene.LocationTranslations) == 0 && len(loc.Translations) > 0 {
			rc.Scene.LocationTranslations = loc.Translations
		}

		status := fallbackStr(loc.DefaultStatus, domain.EntityStatusIntact)
		summary := ""
		if st, sErr := d.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocation, loc.ID, asOfStarTs); sErr == nil && st != nil {
			status = st.Status
			summary = st.ResolveSummaryForLocale(fallbackStr(viewerLocale, domain.DefaultLocale))
		}
		rc.Scene.LocationStatus = status
		rc.Scene.LocationStatusLabel = LocationStatusNaturalLabel(status, fallbackStr(viewerLocale, "zh-TW"))
		rc.Scene.LocationSummary = summary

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

	// Overlay <= T NPC lazy-evaluated goals/locations without overwriting npcs master rows
	if len(rc.NPCs) > 0 {
		npcIDs := make([]string, 0, len(rc.NPCs))
		for _, n := range rc.NPCs {
			npcIDs = append(npcIDs, n.ID)
		}
		if goalStates, gErr := d.timelineRepo.ListNPCGoalStatesAt(ctx, worldID, npcIDs, asOfStarTs); gErr == nil && len(goalStates) > 0 {
			for i := range rc.NPCs {
				if gst, ok := goalStates[rc.NPCs[i].ID]; ok {
					if g, okG := gst.StatePayload["short_term_goal"].(string); okG && strings.TrimSpace(g) != "" {
						rc.NPCs[i].ShortTermGoal = strings.TrimSpace(g)
					}
					if tmpLoc, okL := gst.StatePayload["location"].(string); okL && strings.TrimSpace(tmpLoc) != "" {
						rc.NPCs[i].Location = strings.TrimSpace(tmpLoc)
					}
				}
			}
		}
	}

	var notes []string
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
{"short_term_goal":"concise Traditional Chinese immediate goal","location":"temporary nearby location name"}`, fallbackStr(wp.DisplayName, "Storing"))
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

		loc, err := d.timelineRepo.ResolveOrCreateLocation(tCtx, pack.ID, rcCopy.Scene.Location, rcCopy.Scene.RegionID, rcCopy.Scene.StarTimestamp, &pack)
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

	res, err := gen.GenerateAvatar(ctx, AvatarGenerateRequest{
		NPCID:            job.Location.ID,
		Prompt:           visualPrompt,
		NegativePrompt:   wp.VisualPipeline.BaseNegative,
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
