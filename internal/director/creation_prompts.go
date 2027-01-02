package director

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

var (
	ErrCreationForbidden     = errors.New("only the creator may edit this entry")
	ErrImmutableCreationAttr = errors.New("immutable attribute cannot be changed after creation")
	ErrDuplicateTrueName     = errors.New("an NPC with this true name already exists in this world")
	ErrOutOfWorldCreation    = errors.New("creation violates active worldpack rules")
)

type pendingCreationTurn struct {
	PendingID             string
	RoomID                string
	CharacterID           string
	SenderID              string
	SenderName            string
	UserSub               string
	Speaker               *domain.PlayerCharacterContext
	OriginalContent       string
	EffectiveStoryContent string
	CanonicalContent      string
	SourceLocale          string
	StagedScene           *domain.SceneSnapshot
	ParsedComposite       CompositeTurnInput
	TimeUpdated           bool
	TriggerReason         string
	IncludeNarrator       bool
	PrevNPCsSnapshot      []domain.NPC
	DetectedDelta         *SceneTransitionDelta
	SpatialTravelIntent   *TravelDistanceIntent
	Confirmation          domain.CreationPromptConfirmation
	UserMsgsSaved         bool
}

type ManualNPCCreationRequest struct {
	WorldID                   string `json:"world_id,omitempty"`
	RoomID                    string `json:"room_id,omitempty"`
	CharacterID               string `json:"character_id,omitempty"`
	UserSub                   string `json:"-"`
	EntityKind                string `json:"entity_kind,omitempty"`
	Race                      string `json:"race"`
	Gender                    string `json:"gender,omitempty"`
	BodyType                  string `json:"body_type,omitempty"`
	SizeTier                  string `json:"size_tier,omitempty"`
	Name                      string `json:"name,omitempty"`
	KnownByPlayer             bool   `json:"known_by_player"`
	Mobility                  string `json:"mobility,omitempty"`
	InitialAcquaintanceStatus string `json:"initial_acquaintance_status,omitempty"`
	Description               string `json:"description,omitempty"`
	AppearanceCallout         string `json:"appearance_callout,omitempty"`
	JoinFocus                 *bool                            `json:"join_focus,omitempty"`
	Locale                    string                           `json:"locale,omitempty"`
	StarTimestamp             int64                            `json:"star_timestamp,omitempty"`
	RPGClass                  string                           `json:"-"`
	PersonaPrompt             string                           `json:"-"`
	SpeakingStyle             string                           `json:"-"`
	OutwardDemeanor           string                           `json:"-"`
	InitialAffinity           *int                             `json:"-"`
	InitialRelationshipFact   string                           `json:"-"`
	InitialNPCRelations       []domain.InitialNPCRelationSeed  `json:"-"`
}

type NPCCreationPreviewResult struct {
	Valid             bool   `json:"valid"`
	ReasonCode        string `json:"reason_code,omitempty"`
	Message           string `json:"message,omitempty"`
	EntityKind        string `json:"entity_kind"`
	Race              string `json:"race"`
	Gender            string `json:"gender"`
	BodyType          string `json:"body_type"`
	SizeTier          string `json:"size_tier"`
	AppearanceSummary string `json:"appearance_summary"`
	AppearanceCallout string `json:"appearance_callout"`
	RPGClass          string `json:"rpg_class,omitempty"`
	OutwardDemeanor   string `json:"outward_demeanor,omitempty"`
}

type EditCreatorNPCRequest struct {
	WorldID           string `json:"world_id,omitempty"`
	RoomID            string `json:"room_id,omitempty"`
	CharacterID       string `json:"character_id,omitempty"`
	NPCID             string `json:"npc_id"`
	UserSub           string `json:"-"`
	Race              string `json:"race,omitempty"`
	Gender            string `json:"gender,omitempty"`
	AppearanceSummary string `json:"appearance_summary,omitempty"`
	OutwardDemeanor   string `json:"outward_demeanor,omitempty"`
	SpeakingStyle     string `json:"speaking_style,omitempty"`
	StoryBackground   string `json:"story_background,omitempty"`
	Mobility          string `json:"mobility,omitempty"`
	Locale            string `json:"locale,omitempty"`
	StarTimestamp     int64  `json:"star_timestamp,omitempty"`
}

type NPCDetailView struct {
	ID                string                    `json:"id"`
	DisplayName       string                    `json:"display_name"`
	KnownByViewer     bool                      `json:"known_by_viewer"`
	EntityKind        string                    `json:"entity_kind"`
	CanSpeak          bool                      `json:"can_speak"`
	Race              string                    `json:"race"`
	Gender            string                    `json:"gender,omitempty"`
	BodyType          string                    `json:"body_type,omitempty"`
	SizeTier          string                    `json:"size_tier,omitempty"`
	Mobility          string                    `json:"mobility"`
	HomeLocation      string                    `json:"home_location,omitempty"`
	AppearanceSummary string                    `json:"appearance_summary"`
	OutwardDemeanor   string                    `json:"outward_demeanor,omitempty"`
	SpeakingStyle     string                    `json:"speaking_style,omitempty"`
	StoryBackground   string                    `json:"story_background,omitempty"`
	AvatarURL         string                    `json:"avatar_url,omitempty"`
	RelationshipLabel string                    `json:"relationship_label"`
	KnownFacts        []domain.NPCKnowledgeFact `json:"known_facts"`
	CanEdit           bool                      `json:"can_edit"`
	RaceLocked        bool                      `json:"race_locked"`
	GenderLocked      bool                      `json:"gender_locked"`
}

type ManualSceneCreationRequest struct {
	WorldID           string `json:"world_id,omitempty"`
	RoomID            string `json:"room_id,omitempty"`
	CharacterID       string `json:"character_id,omitempty"`
	UserSub           string `json:"-"`
	LocationName      string `json:"location_name"`
	Subtitle          string `json:"subtitle,omitempty"`
	EnvironmentType   string `json:"environment_type,omitempty"`
	ScaleTier         string `json:"scale_tier,omitempty"`
	MacroTerrain      string `json:"macro_terrain,omitempty"`
	SecurityLevel     string `json:"security_level,omitempty"`
	TrafficLevel      string `json:"traffic_level,omitempty"`
	Description       string `json:"description,omitempty"`
	MoveImmediately   *bool  `json:"move_immediately,omitempty"`
	IndependentCoords bool   `json:"independent_coords,omitempty"`
	Locale            string `json:"locale,omitempty"`
	StarTimestamp     int64  `json:"star_timestamp,omitempty"`
}

type SceneCreationPreviewResult struct {
	Valid             bool                         `json:"valid"`
	ReasonCode        string                       `json:"reason_code,omitempty"`
	Message           string                       `json:"message,omitempty"`
	LocationName      string                       `json:"location_name"`
	Subtitle          string                       `json:"subtitle,omitempty"`
	EnvironmentType   string                       `json:"environment_type"`
	ScaleTier         string                       `json:"scale_tier"`
	MacroTerrain      string                       `json:"macro_terrain,omitempty"`
	MapIcon           string                       `json:"map_icon"`
	FusedLandmarkName string                       `json:"fused_landmark_name,omitempty"`
	ParentMacroRegion *domain.MacroRegionFootprint `json:"parent_macro_region,omitempty"`
}

type EditCreatorLocationRequest struct {
	WorldID         string `json:"world_id,omitempty"`
	RoomID          string `json:"room_id,omitempty"`
	CharacterID     string `json:"character_id,omitempty"`
	LocationID      string `json:"location_id"`
	UserSub         string `json:"-"`
	Name            string `json:"name,omitempty"`
	Subtitle        string `json:"subtitle,omitempty"`
	Description     string `json:"description,omitempty"`
	EnvironmentType string `json:"environment_type,omitempty"`
	SecurityLevel   string `json:"security_level,omitempty"`
	TrafficLevel    string `json:"traffic_level,omitempty"`
	MapIcon         string `json:"map_icon,omitempty"`
	Locale          string `json:"locale,omitempty"`
	StarTimestamp   int64  `json:"star_timestamp,omitempty"`
}

type LocationDetailView struct {
	Location          domain.Location                `json:"location"`
	DisplayName       string                         `json:"display_name"`
	DisplaySubtitle   string                         `json:"display_subtitle,omitempty"`
	Status            string                         `json:"status"`
	Summary           string                         `json:"summary,omitempty"`
	VisualURL         string                         `json:"visual_url,omitempty"`
	VisibleObjects    []domain.VisibleLocationObject `json:"visible_objects"`
	ParentMacroRegion *domain.MacroRegionFootprint   `json:"parent_macro_region,omitempty"`
	CanEdit           bool                           `json:"can_edit"`
}

// isPromptTermDismissed reports whether the user recently dismissed a prompt for this exact term.
func (d *SceneDirector) isPromptTermDismissed(roomID, charID, term string) bool {
	clean := strings.ToLower(strings.TrimSpace(term))
	if clean == "" {
		return false
	}
	key := roomSessionKey(roomID, charID) + "|" + clean
	d.mu.RLock()
	exp, ok := d.dismissedPromptTerms[key]
	d.mu.RUnlock()
	if !ok {
		return false
	}
	return time.Now().Before(exp)
}

func (d *SceneDirector) markPromptTermDismissed(roomID, charID, term string) {
	clean := strings.ToLower(strings.TrimSpace(term))
	if clean == "" {
		return
	}
	key := roomSessionKey(roomID, charID) + "|" + clean
	d.mu.Lock()
	if d.dismissedPromptTerms == nil {
		d.dismissedPromptTerms = make(map[string]time.Time)
	}
	d.dismissedPromptTerms[key] = time.Now().Add(5 * time.Minute)
	d.mu.Unlock()
}

// resolveExistingLocationOnly checks if targetLocID or targetName matches any existing Location <= asOfStarTs
// without ever auto-creating a new Location row.
func (d *SceneDirector) resolveExistingLocationOnly(
	ctx context.Context,
	worldID, targetLocID, targetName string,
	asOfStarTs int64,
) *domain.Location {
	if d.timelineRepo == nil {
		return nil
	}
	worldID = fallbackStr(worldID, domain.DefaultWorldID)
	if id := strings.TrimSpace(targetLocID); id != "" {
		if loc, err := d.timelineRepo.GetLocationByID(ctx, worldID, id); err == nil && loc != nil {
			return loc
		}
	}
	cleanName := strings.TrimSpace(targetName)
	if cleanName == "" {
		return nil
	}
	locs, _, _, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, asOfStarTs, nil, nil, 0)
	if err != nil {
		return nil
	}
	needle := strings.ToLower(cleanName)
	for i := range locs {
		loc := locs[i]
		if strings.EqualFold(loc.ID, needle) ||
			strings.EqualFold(loc.Name, needle) ||
			strings.EqualFold(loc.CanonicalName, needle) ||
			LocationsMatch(loc.Name, cleanName) ||
			LocationsMatch(loc.CanonicalName, cleanName) {
			cp := loc
			return &cp
		}
		for _, a := range loc.Aliases {
			if strings.EqualFold(strings.TrimSpace(a), needle) || LocationsMatch(a, cleanName) {
				cp := loc
				return &cp
			}
		}
		for _, tr := range loc.Translations {
			if strings.EqualFold(strings.TrimSpace(tr), needle) || LocationsMatch(tr, cleanName) {
				cp := loc
				return &cp
			}
		}
	}
	// Also check if bare macro-region name already has an outskirts location
	if macro := detectFuzzyMacroRegion(needle); macro != "" {
		for i := range locs {
			l := locs[i]
			if strings.Contains(l.Name, macro) && (l.LocationKind == domain.LocationKindOutskirts || l.LocationKind == domain.LocationKindSector) {
				cp := l
				return &cp
			}
		}
	}
	return nil
}

// findMacroRegionAt finds an existing <= starTs MacroRegionFootprint covering (x, y), or matching name.
func (d *SceneDirector) findMacroRegionAt(ctx context.Context, worldID string, x, y, starTs int64, nameHint string) *domain.MacroRegionFootprint {
	cmRepo, ok := d.repo.(repository.CreationManagementRepository)
	if !ok || cmRepo == nil {
		return nil
	}
	regs, err := cmRepo.ListMacroRegions(ctx, worldID, starTs)
	if err != nil || len(regs) == 0 {
		return nil
	}
	for i := range regs {
		if regs[i].MacroTerrain != "" && regs[i].Contains2D(x, y) {
			cp := regs[i]
			return &cp
		}
	}
	if strings.TrimSpace(nameHint) != "" {
		low := strings.ToLower(strings.TrimSpace(nameHint))
		for i := range regs {
			if regs[i].MacroTerrain != "" && (strings.Contains(low, strings.ToLower(regs[i].Name)) || strings.Contains(strings.ToLower(regs[i].Name), low)) {
				cp := regs[i]
				return &cp
			}
		}
	}
	return nil
}

func inferScaleTierFromNameOrDesc(name, desc string) string {
	combined := strings.ToLower(strings.TrimSpace(name + " " + desc))
	switch {
	case detectFuzzyMacroRegion(combined) != "" ||
		strings.Contains(combined, "森林") || strings.Contains(combined, "山脈") || strings.Contains(combined, "山區") ||
		strings.Contains(combined, "大海") || strings.Contains(combined, "海洋") || strings.Contains(combined, "沼澤") ||
		strings.Contains(combined, "荒原") || strings.Contains(combined, "沙漠") ||
		strings.Contains(combined, "forest") || strings.Contains(combined, "mountain") || strings.Contains(combined, "ocean") || strings.Contains(combined, "sea"):
		if strings.Contains(combined, "湖") || strings.Contains(combined, "遺跡") || strings.Contains(combined, "木屋") || strings.Contains(combined, "神殿") || strings.Contains(combined, "島") || strings.Contains(combined, "外圍") || strings.Contains(combined, "區") {
			return "outpost_park"
		}
		return "macro_domain"
	case strings.Contains(combined, "皇宮") || strings.Contains(combined, "王宮") || strings.Contains(combined, "教堂") ||
		strings.Contains(combined, "城寨") || strings.Contains(combined, "城堡") || strings.Contains(combined, "湖") ||
		strings.Contains(combined, "palace") || strings.Contains(combined, "cathedral") || strings.Contains(combined, "castle"):
		return "large_landmark"
	case strings.Contains(combined, "遺跡") || strings.Contains(combined, "莊園") || strings.Contains(combined, "村") ||
		strings.Contains(combined, "營地") || strings.Contains(combined, "廣場") || strings.Contains(combined, "碼頭") ||
		strings.Contains(combined, "ruins") || strings.Contains(combined, "village") || strings.Contains(combined, "manor"):
		return "outpost_park"
	case strings.Contains(combined, "酒館") || strings.Contains(combined, "鐵匠") || strings.Contains(combined, "屋") ||
		strings.Contains(combined, "店") || strings.Contains(combined, "房") || strings.Contains(combined, "二樓") ||
		strings.Contains(combined, "1f") || strings.Contains(combined, "2f") ||
		strings.Contains(combined, "tavern") || strings.Contains(combined, "inn") || strings.Contains(combined, "house"):
		return "small_indoor"
	default:
		return "outpost_park"
	}
}

func inferMacroTerrainFromText(name, desc string) string {
	combined := strings.ToLower(strings.TrimSpace(name + " " + desc))
	switch {
	case strings.Contains(combined, "山") || strings.Contains(combined, "峰") || strings.Contains(combined, "嶺") || strings.Contains(combined, "mountain") || strings.Contains(combined, "ridge"):
		return domain.MacroTerrainMountain
	case strings.Contains(combined, "海") || strings.Contains(combined, "洋") || strings.Contains(combined, "灣") || strings.Contains(combined, "sea") || strings.Contains(combined, "ocean"):
		return domain.MacroTerrainSea
	case strings.Contains(combined, "沼") || strings.Contains(combined, "澤") || strings.Contains(combined, "swamp") || strings.Contains(combined, "marsh"):
		return domain.MacroTerrainSwamp
	case strings.Contains(combined, "荒原") || strings.Contains(combined, "沙漠") || strings.Contains(combined, "荒漠") || strings.Contains(combined, "wasteland") || strings.Contains(combined, "desert"):
		return domain.MacroTerrainWasteland
	default:
		return domain.MacroTerrainForest
	}
}

func inferEnvTypeFromNameOrScale(name, desc, scaleTier, macroTerrain string) string {
	combined := strings.ToLower(strings.TrimSpace(name + " " + desc))
	if scaleTier == "small_indoor" ||
		strings.Contains(combined, "室內") || strings.Contains(combined, "酒館") || strings.Contains(combined, "教堂") ||
		strings.Contains(combined, "鐵匠") || strings.Contains(combined, "木屋") || strings.Contains(combined, "大廳") ||
		strings.Contains(combined, "indoor") || strings.Contains(combined, "tavern") {
		return domain.EnvIndoor
	}
	if scaleTier == "macro_domain" || macroTerrain == domain.MacroTerrainForest || macroTerrain == domain.MacroTerrainMountain ||
		macroTerrain == domain.MacroTerrainSwamp || macroTerrain == domain.MacroTerrainWasteland ||
		strings.Contains(combined, "黑暗") || strings.Contains(combined, "遺跡") || strings.Contains(combined, "荒") {
		return domain.EnvHarsh
	}
	return domain.EnvOutdoorMild
}

// fuseLandmarkWithMacroRegion inherits terrain context from parent macro region and fuses
// explicit landmarks mentioned in name or description (e.g. "小湖" inside forest -> "林間小湖", "遺跡" -> "森林遺跡").
func fuseLandmarkWithMacroRegion(rawName, desc string, macro domain.MacroRegionFootprint) (finalName, finalSub, finalIcon, finalKind, finalEnv string) {
	combined := strings.ToLower(strings.TrimSpace(rawName + " " + desc))
	baseName := strings.TrimSpace(rawName)
	macroBase := strings.TrimSpace(macro.Name)

	finalKind = domain.LocationKindOutskirts
	finalEnv = domain.EnvHarsh
	switch macro.MacroTerrain {
	case domain.MacroTerrainMountain:
		finalIcon = "⛰️"
	case domain.MacroTerrainSea:
		finalIcon = "🌊"
		finalEnv = domain.EnvOutdoorMild
	case domain.MacroTerrainSwamp:
		finalIcon = "🌫️"
	case domain.MacroTerrainWasteland:
		finalIcon = "🏜️"
	default:
		finalIcon = "🌲"
	}

	// Explicit landmark fusion
	switch {
	case strings.Contains(combined, "遺跡") || strings.Contains(combined, "廢墟") || strings.Contains(combined, "神殿") || strings.Contains(combined, "ruins") || strings.Contains(combined, "temple"):
		finalKind = domain.LocationKindLandmark
		finalIcon = "🏛️"
		switch macro.MacroTerrain {
		case domain.MacroTerrainMountain:
			finalName = prefixMacroIfMissing(baseName, macroBase, "山嶺遺跡")
		case domain.MacroTerrainSea:
			finalName = prefixMacroIfMissing(baseName, macroBase, "沉沒海跡")
		default:
			finalName = prefixMacroIfMissing(baseName, macroBase, "森林遺跡")
		}
	case strings.Contains(combined, "小湖") || strings.Contains(combined, "湖") || strings.Contains(combined, "lake"):
		finalKind = domain.LocationKindMediumLandmark
		finalIcon = "💧"
		if macro.MacroTerrain == domain.MacroTerrainMountain {
			finalName = prefixMacroIfMissing(baseName, macroBase, "高山湖泊")
		} else {
			finalName = prefixMacroIfMissing(baseName, macroBase, "林間小湖")
		}
	case strings.Contains(combined, "孤島") || strings.Contains(combined, "礁島") || strings.Contains(combined, "島") || strings.Contains(combined, "island"):
		finalKind = domain.LocationKindLandmark
		finalIcon = "🏝️"
		finalName = prefixMacroIfMissing(baseName, macroBase, "海上礁島")
	case strings.Contains(combined, "木屋") || strings.Contains(combined, "小屋") || strings.Contains(combined, "cabin") || strings.Contains(combined, "hut"):
		finalKind = domain.LocationKindIndoorFloor
		finalIcon = "🛖"
		finalEnv = domain.EnvIndoor
		finalName = prefixMacroIfMissing(baseName, macroBase, "林間木屋")
	default:
		if baseName == "" || strings.EqualFold(baseName, macroBase) {
			switch macro.MacroTerrain {
			case domain.MacroTerrainMountain:
				finalName = macroBase + "・山麓險徑"
			case domain.MacroTerrainSea:
				finalName = macroBase + "・近岸海域"
			case domain.MacroTerrainSwamp:
				finalName = macroBase + "・迷霧澤畔"
			case domain.MacroTerrainWasteland:
				finalName = macroBase + "・荒原邊境"
			default:
				finalName = macroBase + "・幽暗林緣"
			}
			finalSub = "外圍分區"
		} else {
			finalName = baseName
			if macroBase != "" && !strings.Contains(finalName, macroBase) {
				finalSub = macroBase + "區域"
			}
		}
	}
	return finalName, finalSub, finalIcon, finalKind, finalEnv
}

func prefixMacroIfMissing(userLocName, macroName, fusedDefault string) string {
	clean := strings.TrimSpace(userLocName)
	if clean == "" || strings.EqualFold(clean, macroName) {
		if macroName != "" {
			return macroName + "・" + fusedDefault
		}
		return fusedDefault
	}
	if strings.Contains(clean, "森林") || strings.Contains(clean, "山") || strings.Contains(clean, "海") || (macroName != "" && strings.Contains(clean, macroName)) {
		return clean
	}
	if macroName != "" {
		return macroName + "・" + fusedDefault
	}
	return fusedDefault
}

func disambiguateDuplicateDisplayNPCs(npcs []domain.NPC) []domain.NPC {
	if len(npcs) <= 1 {
		return npcs
	}
	out := make([]domain.NPC, len(npcs))
	copy(out, npcs)

	// Group indices by exact trimmed display Name (case-insensitive).
	groups := make(map[string][]int, len(out))
	for i, n := range out {
		key := strings.ToLower(strings.TrimSpace(n.Name))
		if key == "" {
			continue
		}
		groups[key] = append(groups[key], i)
	}

	// Reserve all non-duplicate display names so auto-numbering skips existing "... N" entries.
	usedNames := make(map[string]bool, len(out))
	for _, n := range out {
		key := strings.ToLower(strings.TrimSpace(n.Name))
		if key != "" && len(groups[key]) < 2 {
			usedNames[key] = true
		}
	}

	for key, idxs := range groups {
		if len(idxs) < 2 {
			continue
		}
		sort.SliceStable(idxs, func(a, b int) bool {
			na, nb := out[idxs[a]], out[idxs[b]]
			if na.DiscoveredStarTimestamp != nb.DiscoveredStarTimestamp {
				return na.DiscoveredStarTimestamp < nb.DiscoveredStarTimestamp
			}
			return na.ID < nb.ID
		})
		_ = key
		seq := 1
		for _, idx := range idxs {
			base := strings.TrimSpace(out[idx].Name)
			var candidate string
			for {
				candidate = fmt.Sprintf("%s %d", base, seq)
				seq++
				if !usedNames[strings.ToLower(candidate)] {
					break
				}
			}
			usedNames[strings.ToLower(candidate)] = true
			numSuffix := strings.TrimPrefix(candidate, base) // " 1", " 2", ...
			out[idx].Name = candidate
			if strings.TrimSpace(out[idx].CanonicalName) != "" && !strings.HasSuffix(strings.TrimSpace(out[idx].CanonicalName), numSuffix) {
				out[idx].CanonicalName = strings.TrimSpace(out[idx].CanonicalName) + numSuffix
			}
			if len(out[idx].Translations) > 0 {
				cloned := make(map[string]string, len(out[idx].Translations))
				for loc, val := range out[idx].Translations {
					trimmedVal := strings.TrimSpace(val)
					if trimmedVal != "" && !strings.HasSuffix(trimmedVal, numSuffix) {
						cloned[loc] = trimmedVal + numSuffix
					} else {
						cloned[loc] = val
					}
				}
				out[idx].Translations = cloned
			}
		}
	}
	return out
}

func disambiguateCalloutName(baseCallout string, existing []domain.NPC) string {
	base := strings.TrimSpace(baseCallout)
	if base == "" || len(existing) == 0 {
		return base
	}
	used := make(map[string]bool, len(existing)*2)
	hasBase := false
	baseLower := strings.ToLower(base)
	for _, n := range existing {
		for _, cand := range []string{n.Name, n.CanonicalName} {
			c := strings.TrimSpace(cand)
			if c == "" {
				continue
			}
			cl := strings.ToLower(c)
			used[cl] = true
			if cl == baseLower {
				hasBase = true
			}
		}
		for _, tr := range n.Translations {
			c := strings.TrimSpace(tr)
			if c == "" {
				continue
			}
			cl := strings.ToLower(c)
			used[cl] = true
			if cl == baseLower {
				hasBase = true
			}
		}
	}
	if !hasBase && !used[baseLower] {
		return base
	}
	for seq := 2; seq < 1000; seq++ {
		cand := fmt.Sprintf("%s %d", base, seq)
		if !used[strings.ToLower(cand)] {
			return cand
		}
	}
	return base
}

func (d *SceneDirector) buildExistingNPCOptions(ctx context.Context, rc domain.RoomContext, worldID string, worldNPCs []domain.NPC, starTs int64, locale string) []domain.ExistingNPCOption {
	seen := make(map[string]bool)
	var rawList []domain.NPC
	tiersByID := make(map[string]string)
	locByID := make(map[string]string)
	collect := func(n domain.NPC, tier string) {
		if n.ID == "" || seen[n.ID] || !n.IsAliveAt(starTs) {
			return
		}
		seen[n.ID] = true
		rawList = append(rawList, n)
		tiersByID[n.ID] = tier
		locByID[n.ID] = fallbackStr(n.Location, n.HomeLocation)
	}
	for _, n := range rc.NPCs {
		tier := "nearby"
		if n.IsPresentInScene() {
			if n.IsEngaged {
				tier = "focus"
			}
		} else if n.DepartedStarTimestamp > 0 {
			tier = "departed"
		}
		collect(n, tier)
	}
	for _, n := range worldNPCs {
		if len(rawList) >= 80 {
			break
		}
		collect(n, "world")
	}
	if len(rawList) == 0 {
		return nil
	}
	projList := d.ProjectRoomNPCsForViewerAt(ctx, worldID, rc.CharacterID, rawList, starTs, locale)
	projList = disambiguateDuplicateDisplayNPCs(projList)
	out := make([]domain.ExistingNPCOption, 0, len(projList))
	for _, p := range projList {
		out = append(out, domain.ExistingNPCOption{
			ID:                p.ID,
			Name:              p.Name,
			DisplayName:       p.Name,
			Race:              p.Race,
			AppearanceSummary: p.AppearanceSummary,
			Location:          locByID[p.ID],
			SceneTier:         tiersByID[p.ID],
		})
	}
	return out
}

func (d *SceneDirector) buildExistingLocationOptions(ctx context.Context, worldID string, starTs int64, locale string) []domain.ExistingLocationOption {
	if d.timelineRepo == nil {
		return nil
	}
	locs, _, _, err := d.timelineRepo.ListWorldMapLocations(ctx, worldID, starTs, nil, nil, 0)
	if err != nil {
		return nil
	}
	normLoc := domain.NormalizeLocale(locale)
	out := make([]domain.ExistingLocationOption, 0, len(locs))
	for _, l := range locs {
		if l.LifecycleStatusAt(starTs) == domain.LifecycleNotBuilt {
			continue
		}
		disp := l.Name
		if v := strings.TrimSpace(l.Translations[normLoc]); v != "" {
			disp = v
		}
		out = append(out, domain.ExistingLocationOption{
			ID:              l.ID,
			Name:            l.Name,
			DisplayName:     disp,
			Subtitle:        l.Subtitle,
			MapIcon:         fallbackStr(l.MapIcon, "📍"),
			EnvironmentType: l.EnvironmentType,
			LocationKind:    l.LocationKind,
		})
		if len(out) >= 40 {
			break
		}
	}
	return out
}

// detectPendingCreationDrafts inspects staged moves, spatial travel cues, narrative transition delta,
// and unresolved @NewNPC segments WITHOUT mutating DB/room NPCs or Locations.
func (d *SceneDirector) detectPendingCreationDrafts(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	storyText string,
	stagedScene *domain.SceneSnapshot,
	parsedComposite CompositeTurnInput,
	tIntent *TravelDistanceIntent,
	timeIntent TimeIntent,
	delta *SceneTransitionDelta,
	worldNPCs []domain.NPC,
	wp *domain.WorldPack,
	locale string,
) ([]domain.PendingNPCCreationDraft, *domain.PendingSceneCreationDraft) {
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	starTs := rc.Scene.StarTimestamp
	existingNPCs := d.buildExistingNPCOptions(ctx, rc, worldID, worldNPCs, starTs, locale)
	existingLocs := d.buildExistingLocationOptions(ctx, worldID, starTs, locale)
	parentMacro := d.findMacroRegionAt(ctx, worldID, rc.Scene.PosX, rc.Scene.PosY, starTs, "")

	var npcDrafts []domain.PendingNPCCreationDraft
	seenDraftKeys := make(map[string]bool)

	projectedActive := disambiguateDuplicateDisplayNPCs(
		d.ProjectRoomNPCsForViewerAt(ctx, worldID, rc.CharacterID, rc.ActiveNPCs(), starTs, locale),
	)
	// 1. Co-op @NewNPC segments not matching any active or world NPC
	for _, seg := range parsedComposite.StorySegments {
		if seg.Kind != SegmentKindNPC || seg.SpeakerID != "" {
			continue
		}
		rawName := strings.TrimSpace(seg.SpeakerName)
		if rawName == "" || isOutOfWorldTextWithWorld(rawName, wp) || isNarrativeClauseNotNPCName(rawName) {
			continue
		}
		if spID, _ := resolveCoopNPCSpeaker("", rawName, projectedActive); spID != "" {
			continue
		}
		if idx := findMatchingNPCIndex(worldNPCs, rawName, rc.Scene.Location, ""); idx >= 0 {
			continue
		}
		key := strings.ToLower(rawName)
		if seenDraftKeys[key] {
			continue
		}
		seenDraftKeys[key] = true
		isCreature, resolvedRace := resolveCreatureSpecWithWorld(rawName, SpawnedNPCSpec{Name: rawName, AppearanceSummary: seg.Content}, wp)
		entKind := domain.NPCEntityKindSentient
		if isCreature {
			entKind = domain.NPCEntityKindCreature
		} else {
			if resolvedRace == "" && wp != nil {
				for _, wr := range wp.Races {
					if !wr.IsCreature() && strings.TrimSpace(wr.Label) != "" && strings.Contains(rawName, wr.Label) {
						resolvedRace = wr.Label
						break
					}
				}
			}
			if resolvedRace == "" {
				resolvedRace = wp.DefaultRaceLabel()
			}
		}
		coopSeed := DerivePersonalitySeed(rawName)
		cGender, cBody, cSize, _ := ResolveSpawnedNPCPhysicalAndCharm(SpawnedNPCSpec{Name: rawName, Race: resolvedRace, AppearanceSummary: seg.Content}, resolvedRace, entKind, wp.OriginFallbackLabel(), coopSeed, wp)
		npcDrafts = append(npcDrafts, domain.PendingNPCCreationDraft{
			DraftID:                   "draft-npc-" + strings.ToLower(domain.NewULID()),
			Name:                      rawName,
			AppearanceCallout:         rawName,
			EntityKind:                entKind,
			Race:                      resolvedRace,
			Gender:                    fallbackStr(cGender, "未指定"),
			BodyType:                  fallbackStr(cBody, "一般體型"),
			SizeTier:                  fallbackStr(cSize, domain.SizeTierMedium),
			Mobility:                  domain.NPCMobilityTransient,
			InitialAcquaintanceStatus: domain.AcquaintanceAcquainted,
			KnownByPlayer:             true,
			Description:               strings.TrimSpace(seg.Content),
			SourceQuote:               storyText,
			CoopSegmentSpeaker:        rawName,
			JoinFocus:                 true,
			ExistingNPCs:              existingNPCs,
		})
	}

	// 2. Narrative transition SpawnedNPCs (excluding already-existing matches & dismissed terms)
	if delta != nil && len(delta.SpawnedNPCs) > 0 {
		targetLoc := rc.Scene.Location
		if delta.Location != "" && !isOutOfWorldTextWithWorld(delta.Location, wp) {
			targetLoc = delta.Location
		}
		for _, spec := range delta.SpawnedNPCs {
			if len(npcDrafts) >= 3 {
				break
			}
			rawName := strings.TrimSpace(spec.Name)
			if isReservedPlayerOrGenericNPCName(rawName, wp) {
				synthZH, _ := synthesizeContextualNPCName(spec, targetLoc, wp)
				rawName = synthZH
			}
			if rawName == "" || isReservedPlayerOrGenericNPCName(rawName, wp) || isNarrativeClauseNotNPCName(rawName) ||
				isOutOfWorldTextWithWorld(rawName, wp) || isOutOfWorldTextWithWorld(spec.Race, wp) || isOutOfWorldTextWithWorld(spec.AppearanceSummary, wp) {
				continue
			}
			// Deduplicate against room NPCs & world NPCs
			if findMatchingNPCIndex(rc.NPCs, rawName, targetLoc, spec.RPGClass) >= 0 {
				continue
			}
			if findCoreferentNPCIndex(rc.NPCs, rawName, spec, targetLoc, wp) >= 0 {
				continue
			}
			if findMatchingNPCIndex(worldNPCs, rawName, targetLoc, spec.RPGClass) >= 0 {
				continue
			}
			if d.isPromptTermDismissed(rc.RoomID, rc.CharacterID, rawName) {
				continue
			}
			key := strings.ToLower(rawName)
			if seenDraftKeys[key] {
				continue
			}
			seenDraftKeys[key] = true

			isCreature, resolvedRace := resolveCreatureSpecWithWorld(rawName, spec, wp)
			if resolvedRace == "" {
				resolvedRace = fallbackStr(spec.Race, wp.DefaultRaceLabel())
			}
			entKind := domain.NPCEntityKindSentient
			if isCreature {
				entKind = domain.NPCEntityKindCreature
			}
			seed := DerivePersonalitySeed(rawName)
			rGender, rBody, rSize, _ := ResolveSpawnedNPCPhysicalAndCharm(spec, resolvedRace, entKind, spec.RPGClass, seed, wp)
			acq, _, _ := ResolveSpawnedNPCInitialRelationship(spec)
			known := acq != domain.AcquaintanceStranger && acq != ""
			callout := disambiguateCalloutName(rawName, append(append([]domain.NPC(nil), rc.NPCs...), worldNPCs...))
			prefillName := ""
			if known && !strings.HasPrefix(rawName, "疑似") {
				prefillName = rawName
			}
			// Respect explicit empty engaged_npc_names / responding_npc_names (passive sighting)
			joinFocus := true
			if len(delta.EngagedNPCNames) == 0 && len(delta.RespondingNPCNames) == 0 {
				joinFocus = false
			}
			npcDrafts = append(npcDrafts, domain.PendingNPCCreationDraft{
				DraftID:                   "draft-npc-" + strings.ToLower(domain.NewULID()),
				Name:                      prefillName,
				AppearanceCallout:         callout,
				CanonicalName:             spec.CanonicalName,
				EntityKind:                entKind,
				Race:                      resolvedRace,
				Gender:                    fallbackStr(rGender, "未指定"),
				BodyType:                  fallbackStr(rBody, "一般體型"),
				SizeTier:                  fallbackStr(rSize, domain.SizeTierMedium),
				Mobility:                  resolveSpawnedMobility(spec.Mobility),
				InitialAcquaintanceStatus: fallbackStr(acq, domain.AcquaintanceStranger),
				KnownByPlayer:             known,
				Description:               fallbackStr(strings.TrimSpace(spec.AppearanceSummary), storyText),
				SourceQuote:               storyText,
				JoinFocus:                 joinFocus,
				ExistingNPCs:              existingNPCs,
			})
		}
	}

	// 3. Scene detection (staged unknown location, fuzzy macro region, blank landing zone, or narrative new location)
	var sceneDraft *domain.PendingSceneCreationDraft

	// 3a. Staged /move <new unknown location>
	if stagedScene != nil && strings.TrimSpace(stagedScene.Location) != "" && strings.TrimSpace(stagedScene.LocationID) == "" {
		targetName := strings.TrimSpace(stagedScene.Location)
		if !LocationsMatch(rc.Scene.Location, targetName) && !isOutOfWorldTextWithWorld(targetName, wp) {
			if d.resolveExistingLocationOnly(ctx, worldID, "", targetName, starTs) == nil {
				scale := inferScaleTierFromNameOrDesc(targetName, stagedScene.LocationDescription)
				macroTerrain := ""
				if scale == "macro_domain" {
					macroTerrain = inferMacroTerrainFromText(targetName, stagedScene.LocationDescription)
				}
				sceneDraft = &domain.PendingSceneCreationDraft{
					DraftID:           "draft-scene-" + strings.ToLower(domain.NewULID()),
					LocationName:      targetName,
					EnvironmentType:   inferEnvTypeFromNameOrScale(targetName, stagedScene.LocationDescription, scale, macroTerrain),
					ScaleTier:         scale,
					MacroTerrain:      macroTerrain,
					SecurityLevel:     domain.SecurityNormal,
					TrafficLevel:      domain.TrafficMedium,
					Description:       fallbackStr(strings.TrimSpace(stagedScene.LocationDescription), storyText),
					SourceQuote:       storyText,
					MoveImmediately:   true,
					FromExplicitMove:  true,
					ParentMacroRegion: parentMacro,
					ExistingLocations: existingLocs,
				}
			}
		}
	}

	// 3b. Fuzzy macro region in narrative (e.g. "我來到黑暗森林")
	if sceneDraft == nil && tIntent != nil && tIntent.FuzzyMacroRegion != "" && !tIntent.HasDistanceIntent {
		if d.resolveExistingLocationOnly(ctx, worldID, "", tIntent.FuzzyMacroRegion, starTs) == nil &&
			!d.isPromptTermDismissed(rc.RoomID, rc.CharacterID, tIntent.FuzzyMacroRegion) {
			macroTerrain := inferMacroTerrainFromText(tIntent.FuzzyMacroRegion, storyText)
			sceneDraft = &domain.PendingSceneCreationDraft{
				DraftID:           "draft-scene-" + strings.ToLower(domain.NewULID()),
				LocationName:      tIntent.FuzzyMacroRegion,
				EnvironmentType:   domain.EnvHarsh,
				ScaleTier:         "macro_domain",
				MacroTerrain:      macroTerrain,
				SecurityLevel:     domain.SecurityDangerous,
				TrafficLevel:      domain.TrafficLow,
				Description:       storyText,
				SourceQuote:       storyText,
				MoveImmediately:   true,
				FromExplicitMove:  false,
				ParentMacroRegion: parentMacro,
				ExistingLocations: existingLocs,
			}
		}
	}

	// 3c. Long-distance travel landing in blank space (outside existing AABB)
	if sceneDraft == nil && tIntent != nil && d.timelineRepo != nil {
		explicitMinutes := int64(0)
		if timeIntent.Kind == TimeIntentExplicit {
			explicitMinutes = int64(timeIntent.Months)*30*1440 + int64(timeIntent.Days)*1440 + int64(timeIntent.Hours)*60 + int64(timeIntent.Minutes)
		}
		hasWalkTimeVerb := explicitMinutes > 0 && (strings.Contains(storyText, "走") || strings.Contains(storyText, "趕路") || strings.Contains(storyText, "騎") || strings.Contains(storyText, "飛") || strings.Contains(strings.ToLower(storyText), "walk") || strings.Contains(strings.ToLower(storyText), "rode") || strings.Contains(strings.ToLower(storyText), "travel"))
		if tIntent.HasDistanceIntent || hasWalkTimeVerb {
			charID := ""
			if speaker != nil {
				charID = speaker.ID
			}
			mode, mountNPC, vehicleItem := d.ResolveEffectiveTravelMode(ctx, rc, charID, tIntent.ExplicitMode, wp)
			baseSpeed := 0
			sprintMax := 0
			if mountNPC != nil && mountNPC.MobilityProfile != nil {
				baseSpeed = mountNPC.MobilityProfile.BaseSpeedMPerMin
				sprintMax = mountNPC.MobilityProfile.SprintMaxDurationMinutes
			}
			vehicleMax := 0
			if vehicleItem != nil {
				if v, ok := vehicleItem.BaseStats["max_safe_speed_m_per_min"]; ok {
					vehicleMax = int(payloadInt64FromAny(v))
				}
			}
			plan := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
				DistanceMeters:         tIntent.DistanceMeters,
				ExplicitMinutes:        explicitMinutes,
				TravelMode:             mode,
				BaseSpeedMPerMin:       baseSpeed,
				VehicleMaxSafeMPerMin:  vehicleMax,
				TerrainType:            "road",
				SprintRequested:        tIntent.SprintRequested,
				SprintMaxMinutes:       sprintMax,
				RequestedSprintMinutes: tIntent.RequestedSprintMinutes,
				HasVehicle:             vehicleItem != nil,
				WorldPack:              wp,
			})
			if plan.TotalDistanceM > 10 {
				heading := fallbackStr(rc.Scene.LastHeading, "north")
				if tIntent.HasExplicitHeading {
					heading = tIntent.Heading
				}
				dx, dy := domain.HeadingVector(heading)
				newX := rc.Scene.PosX + int64(float64(dx)*plan.TotalDistanceM)
				newY := rc.Scene.PosY + int64(float64(dy)*plan.TotalDistanceM)
				curLoc, _ := d.timelineRepo.GetLocationByID(ctx, worldID, rc.Scene.LocationID)
				if curLoc == nil || !curLoc.ContainsPoint(newX, newY, rc.Scene.PosZ) {
					landed, _ := d.timelineRepo.FindLocationAtPoint(ctx, worldID, newX, newY, rc.Scene.PosZ, starTs)
					if landed == nil && !d.isPromptTermDismissed(rc.RoomID, rc.CharacterID, "landing:"+heading) {
						landingMacro := d.findMacroRegionAt(ctx, worldID, newX, newY, starTs, "")
						defaultName := "一般道路"
						if landingMacro != nil {
							defaultName, _, _, _, _ = fuseLandmarkWithMacroRegion("", storyText, *landingMacro)
						}
						sceneDraft = &domain.PendingSceneCreationDraft{
							DraftID:           "draft-scene-" + strings.ToLower(domain.NewULID()),
							LocationName:      defaultName,
							EnvironmentType:   domain.EnvOutdoorMild,
							ScaleTier:         "outpost_park",
							SecurityLevel:     domain.SecurityNormal,
							TrafficLevel:      domain.TrafficLow,
							Description:       storyText,
							SourceQuote:       storyText,
							MoveImmediately:   true,
							FromExplicitMove:  false,
							ParentMacroRegion: landingMacro,
							ExistingLocations: existingLocs,
						}
					}
				}
			}
		}
	}

	// 3d. Narrative transition delta new Location
	if sceneDraft == nil && delta != nil && delta.IsTransition && strings.TrimSpace(delta.Location) != "" {
		locName := strings.TrimSpace(delta.Location)
		if !isOutOfWorldTextWithWorld(locName, wp) && !LocationsMatch(rc.Scene.Location, locName) {
			if d.resolveExistingLocationOnly(ctx, worldID, "", locName, starTs) == nil &&
				!d.isPromptTermDismissed(rc.RoomID, rc.CharacterID, locName) {
				scale := inferScaleTierFromNameOrDesc(locName, storyText)
				macroTerrain := ""
				if scale == "macro_domain" {
					macroTerrain = inferMacroTerrainFromText(locName, storyText)
				}
				sceneDraft = &domain.PendingSceneCreationDraft{
					DraftID:           "draft-scene-" + strings.ToLower(domain.NewULID()),
					LocationName:      locName,
					EnvironmentType:   inferEnvTypeFromNameOrScale(locName, storyText, scale, macroTerrain),
					ScaleTier:         scale,
					MacroTerrain:      macroTerrain,
					SecurityLevel:     domain.SecurityNormal,
					TrafficLevel:      domain.TrafficMedium,
					Description:       fallbackStr(strings.TrimSpace(delta.Reason), storyText),
					SourceQuote:       storyText,
					MoveImmediately:   true,
					FromExplicitMove:  false,
					ParentMacroRegion: parentMacro,
					ExistingLocations: existingLocs,
				}
			}
		}
	}

	return npcDrafts, sceneDraft
}

// CreateConfirmedNPC creates a validated dynamic NPC from either the confirmation prompt or the manual modal,
// enforcing WorldPack forbidden_concepts, full-world true name uniqueness, race/gender immutability,
// and <= T cognitive isolation for true names when known_by_player is false.
func (d *SceneDirector) CreateConfirmedNPC(ctx context.Context, req ManualNPCCreationRequest) (*domain.NPC, error) {
	worldID := fallbackStr(strings.TrimSpace(req.WorldID), domain.DefaultWorldID)
	wp := d.resolveWorldPack(ctx, worldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	roomID := fallbackStr(strings.TrimSpace(req.RoomID), wp.DefaultRoomID)
	charID := strings.TrimSpace(req.CharacterID)

	rawDesc := strings.TrimSpace(req.Description)
	rawTrueName := strings.TrimSpace(req.Name)
	rawCallout := strings.TrimSpace(req.AppearanceCallout)
	rawRace := strings.TrimSpace(req.Race)
	if rawRace == "" {
		rawRace = wp.DefaultRaceLabel()
	}

	if isOutOfWorldTextWithWorld(rawTrueName, wp) || isOutOfWorldTextWithWorld(rawDesc, wp) ||
		isOutOfWorldTextWithWorld(rawRace, wp) || isOutOfWorldTextWithWorld(rawCallout, wp) {
		return nil, fmt.Errorf("%w: contains concepts outside the current world rules", ErrOutOfWorldCreation)
	}
	if rawTrueName != "" && isReservedPlayerOrGenericNPCName(rawTrueName, wp) {
		return nil, fmt.Errorf("%w: reserved player label cannot be used as an NPC true name", ErrOutOfWorldCreation)
	}
	if rawTrueName != "" {
		if cmRepo, ok := d.repo.(repository.CreationManagementRepository); ok {
			if conflict, _, err := cmRepo.CheckNPCTruenameConflict(ctx, worldID, rawTrueName, ""); err == nil && conflict {
				return nil, fmt.Errorf("%w: %s", ErrDuplicateTrueName, rawTrueName)
			}
		}
	}

	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, charID)
	rc.CharacterID = charID
	starTs := req.StarTimestamp
	if starTs <= 0 {
		starTs = rc.Scene.StarTimestamp
	}
	if starTs <= 0 {
		starTs = wp.DefaultStartTime().ToTimestamp()
	}
	targetLoc := fallbackStr(rc.Scene.Location, wp.GenreRules.DefaultScene.Location)

	// Determine creature vs sentient
	entKind := strings.ToLower(strings.TrimSpace(req.EntityKind))
	isCreature := entKind == domain.NPCEntityKindCreature || (wp != nil && wp.IsCreatureRace(rawRace))
	if entKind == "" {
		if isCreature {
			entKind = domain.NPCEntityKindCreature
		} else {
			entKind = domain.NPCEntityKindSentient
		}
	}
	canSpeak := entKind != domain.NPCEntityKindCreature

	// Determine appearance callout (never "無名旅人") and disambiguate duplicates
	appearanceName := rawCallout
	if appearanceName == "" || isReservedPlayerOrGenericNPCName(appearanceName, wp) {
		appearanceName = synthesizeAppearanceCallout(rawRace, req.Gender, rawDesc, targetLoc, wp, isCreature)
	}
	baseSynthesizedCallout := appearanceName
	existingPool := append([]domain.NPC(nil), rc.NPCs...)
	existingPool = append(existingPool, d.listWorldNPCsForScene(ctx, worldID)...)
	appearanceName = disambiguateCalloutName(appearanceName, existingPool)

	npcID := "npc-dyn-" + strings.ToLower(domain.NewULID())
	personalitySeed := DerivePersonalitySeed(npcID)
	spec := SpawnedNPCSpec{
		Name:                      appearanceName,
		Race:                      rawRace,
		Gender:                    strings.TrimSpace(req.Gender),
		BodyType:                  strings.TrimSpace(req.BodyType),
		SizeTier:                  strings.TrimSpace(req.SizeTier),
		RPGClass:                  strings.TrimSpace(req.RPGClass),
		EntityKind:                entKind,
		CanSpeak:                  domain.BoolPtr(canSpeak),
		Mobility:                  resolveSpawnedMobility(req.Mobility),
		AppearanceSummary:         fallbackStr(rawDesc, appearanceName),
		PersonaPrompt:             strings.TrimSpace(req.PersonaPrompt),
		SpeakingStyle:             strings.TrimSpace(req.SpeakingStyle),
		InitialAcquaintanceStatus: strings.TrimSpace(req.InitialAcquaintanceStatus),
		InitialAffinity:           req.InitialAffinity,
		InitialRelationshipFact:   req.InitialRelationshipFact,
		InitialNPCRelations:       req.InitialNPCRelations,
	}

	var (
		rpgClass        string
		prof            *domain.NPCPersonalityProfile
		anomalies       []domain.NPCAnomaly
		surfacePersona  string
		speakingStyle   string
		outwardDemeanor string
		innerMotivation string
	)
	if isCreature {
		outwardDemeanor = fallbackStr(rawDesc, "警惕時耳廓微動，透過神態與肢體反應")
		innerMotivation = "guarded around unfamiliar scents; seeks safety or food"
		prof = &domain.NPCPersonalityProfile{
			Courage: 45, Suspicion: 50, Proactivity: 55, Altruism: 50, Extroversion: 40, Directness: 90, Integrity: 60, HasIntegrity: true,
			SuspicionLevel: 50, Warmth: 45, Curiosity: 60,
		}
	} else {
		rpgClass = fallbackStr(strings.TrimSpace(req.RPGClass), wp.OriginFallbackLabel())
		prof, anomalies = RollNPCPersonality(wp, rpgClass+" "+appearanceName+" "+rawDesc, personalitySeed)
		surfacePersona = prof.SurfacePersona
		speakingStyle = fallbackStr(strings.TrimSpace(req.SpeakingStyle), "自然親切")
		outwardDemeanor = fallbackStr(strings.TrimSpace(req.OutwardDemeanor), fallbackStr(rawDesc, fmt.Sprintf("神態自然地出現在%s", targetLoc)))
		innerMotivation = ""
	}

	resolvedGender, resolvedBodyType, resolvedSizeTier, charmProf := ResolveSpawnedNPCPhysicalAndCharm(spec, rawRace, entKind, rpgClass, personalitySeed, wp)
	if strings.TrimSpace(req.Gender) != "" && req.Gender != "未指定" {
		resolvedGender = normalizeGenderInput(req.Gender)
	}
	if strings.TrimSpace(req.BodyType) != "" {
		resolvedBodyType = strings.TrimSpace(req.BodyType)
	}
	resolvedBodyType = inferBodyTypeFromAppearanceText(rawDesc, resolvedBodyType)
	if strings.TrimSpace(req.SizeTier) != "" {
		resolvedSizeTier = domain.NormalizeSizeTier(req.SizeTier)
	}
	initAcq, initAff, initRelFact := ResolveSpawnedNPCInitialRelationship(spec)
	var mobProfile *domain.MobilityProfile
	if isCreature {
		mobProfile = domain.RollCreatureMobilityProfile(rawRace, appearanceName+" "+rawDesc, npcID, wp)
	}

	var raceRec domain.WorldRace
	if wp != nil {
		if r, ok := wp.FindRace(rawRace); ok {
			raceRec = r
		}
	}
	adultH, adultW, baseAttrs := domain.RollAttributesAndPhysical(raceRec, entKind, rpgClass, resolvedBodyType, npcID, nil)
	appProf, mutApp := domain.RollAppearanceProfile(raceRec, entKind, resolvedGender, resolvedBodyType, rawDesc, adultH, npcID, nil, nil)
	// Preserve explicit English attire/pose cues if rawDesc is already ASCII;
	// for non-ASCII descriptions (e.g. zh-TW), leave InitialAttireEN empty so the avatar worker
	// translates the full AppearanceSummary into English rather than blocking it with rolled hair only.
	var initAttireEN string
	if rawDesc != "" && isPureASCII(rawDesc) {
		initAttireEN = ExtractMutableVisualCues(rawDesc)
		if initAttireEN == "" {
			initAttireEN = strings.TrimSpace(rawDesc)
		}
	}

	canonicalCallout := ""
	if isPureASCII(appearanceName) {
		canonicalCallout = appearanceName
	} else if t := d.getTranslator(); t != nil {
		tCtx, tCancel := context.WithTimeout(ctx, 6*time.Second)
		if tr, err := t.Translate(tCtx, appearanceName, fallbackStr(req.Locale, "zh-TW"), domain.DefaultLocale); err == nil && strings.TrimSpace(tr) != "" {
			canonicalCallout = strings.TrimSpace(tr)
		}
		tCancel()
	}
	var transMap map[string]string
	if canonicalCallout != "" {
		transMap = map[string]string{domain.DefaultLocale: canonicalCallout, "zh-TW": appearanceName}
	} else {
		transMap = map[string]string{"zh-TW": appearanceName}
	}
	autoAliases := buildCombinedSpawnAliases(appearanceName, canonicalCallout, nil)
	if baseSynthesizedCallout != "" && !strings.EqualFold(appearanceName, baseSynthesizedCallout) {
		filtered := make([]string, 0, len(autoAliases))
		for _, a := range autoAliases {
			if !strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(baseSynthesizedCallout)) {
				filtered = append(filtered, a)
			}
		}
		autoAliases = filtered
	}
	if rawTrueName != "" {
		autoAliases = mergeUniqueStrings(autoAliases, []string{rawTrueName})
	}

	personaPrompt := fallbackStr(strings.TrimSpace(req.PersonaPrompt), fmt.Sprintf("在%s活動的%s。", targetLoc, appearanceName))
	if rawDesc != "" && req.PersonaPrompt == "" {
		personaPrompt += " 外顯特徵與背景：" + rawDesc
	}
	if rawTrueName != "" {
		personaPrompt += fmt.Sprintf(" 你的真實名字是「%s」（你知道自己叫什麼；在尚未認識你或你主動自報姓名之前，外人只知道你的外貌稱呼「%s」）。", rawTrueName, appearanceName)
	}

	joinFocus := true
	if req.JoinFocus != nil {
		joinFocus = *req.JoinFocus
	}

	mobility := resolveSpawnedMobility(req.Mobility)
	newNPC := domain.NPC{
		ID:                        npcID,
		WorldID:                   worldID,
		CanonicalName:             canonicalCallout,
		Name:                      appearanceName,
		Translations:              transMap,
		Aliases:                   autoAliases,
		Race:                      rawRace,
		Gender:                    resolvedGender,
		BodyType:                  resolvedBodyType,
		SizeTier:                  resolvedSizeTier,
		AdultHeightCM:             adultH,
		AdultWeightKG:             adultW,
		BaseAttributes:            &baseAttrs,
		AppearanceProfile:         &appProf,
		InitialMutableAppearance:  &mutApp,
		EntityKind:                entKind,
		CanSpeak:                  domain.BoolPtr(canSpeak),
		RPGClass:                  rpgClass,
		PersonaPrompt:             personaPrompt,
		SpeakingStyle:             speakingStyle,
		OutwardDemeanor:           outwardDemeanor,
		InnerMotivation:           innerMotivation,
		CurrentActivity:           defaultDynamicNPCActivity(appearanceName, rpgClass, targetLoc, canSpeak),
		SurfacePersona:            surfacePersona,
		Anomalies:                 anomalies,
		Mobility:                  mobility,
		CompanionTier:             normalizeCompanionTier("", mobility, entKind, initAcq),
		MobilityProfile:           mobProfile,
		ActiveTimeSlots:           inferTransientTimeSlots(rc.Scene.TimeOfDay, appearanceName, rpgClass, isCreature),
		HomeLocation:              targetLoc,
		AppearanceSummary:         fallbackStr(rawDesc, fmt.Sprintf("出現在%s的%s", targetLoc, appearanceName)),
		InitialAttireEN:           initAttireEN,
		VisualSeed:                DeriveVisualSeed(npcID),
		IsDynamic:                 true,
		SpawnedRoomID:             roomID,
		CreatedByUserSub:          strings.TrimSpace(req.UserSub),
		CreatedByCharacterID:      charID,
		TrueName:                  rawTrueName,
		Location:                  targetLoc,
		IsActive:                  true,
		IsEngaged:                 joinFocus,
		Mood:                      "平靜",
		DiscoveredStarTimestamp:   starTs,
		PersonalityProfile:        prof,
		CharmProfile:              charmProf,
		InitialAcquaintanceStatus: initAcq,
		InitialAffinity:           initAff,
		InitialRelationshipFact:   initRelFact,
		InitialNPCRelations:       append([]domain.InitialNPCRelationSeed(nil), req.InitialNPCRelations...),
	}
	if joinFocus {
		newNPC.EngagedOrder = nextNPCEngagedOrder()
	}
	inferredAge := inferAgeFromAppearanceText(rawDesc, raceRec)
	AssignNPCAgeAndLifespan(&newNPC, inferredAge, starTs, personalitySeed, wp)
	for i := range newNPC.Anomalies {
		if strings.TrimSpace(newNPC.Anomalies[i].BackstoryEN) == "" {
			newNPC.Anomalies[i].BackstoryEN = BuildFallbackAnomalyBackstoryEN(newNPC, newNPC.Anomalies[i], wp)
		}
	}
	newNPC.AppearanceSeedPrompt = BuildDefaultAppearanceSeedPromptWithWorld(newNPC, wp)

	// Persist NPC + RoomNPC
	if d.roomNPCRepo != nil {
		if err := d.roomNPCRepo.UpsertRoomNPC(ctx, roomID, newNPC); err != nil {
			return nil, err
		}
	}
	// Persist initial true name in npc_identity timeline (strictly witnessed only by creator character if KnownByPlayer == true)
	if rawTrueName != "" && d.timelineRepo != nil {
		trueCanon := rawTrueName
		if !isPureASCII(rawTrueName) && d.getTranslator() != nil {
			tCtx, tCancel := context.WithTimeout(ctx, 6*time.Second)
			if tr, tErr := d.getTranslator().Translate(tCtx, rawTrueName, "zh-TW", domain.DefaultLocale); tErr == nil && strings.TrimSpace(tr) != "" {
				trueCanon = strings.TrimSpace(tr)
			}
			tCancel()
		}
		witnesses := []string{"__self__:" + npcID}
		if req.KnownByPlayer {
			if charID != "" {
				witnesses = []string{charID}
			} else {
				witnesses = nil
			}
		}
		effST := domain.StarTimeFromTimestamp(starTs)
		_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
			WorldID:        worldID,
			EntityType:     domain.EntityTypeNPCIdentity,
			EntityID:       npcID,
			TargetStatus:   domain.EntityStatusActive,
			IsMajorEvent:   false,
			SummaryEN:      trueCanon,
			SummaryOriginal: rawTrueName,
			SourceLocale:   fallbackStr(req.Locale, "zh-TW"),
			StatePayload: map[string]any{
				"name":                  rawTrueName,
				"canonical_name":        trueCanon,
				"translations":          map[string]string{domain.DefaultLocale: trueCanon, "zh-TW": rawTrueName},
				"aliases":               autoAliases,
				"naming_source":         "creator_initialized",
				"witness_character_ids": witnesses,
			},
			EffectiveStarTime:      &effST,
			EffectiveStarTimestamp: starTs,
			CausalCharacterID:      charID,
		})
	}

	// Update live room session + timeline + relationships + portrait queue
	prevSnapshot := append([]domain.NPC(nil), rc.NPCs...)
	rc.NPCs = append(rc.NPCs, newNPC)
	speaker := d.resolveSpeakerContext(ctx, charID, "", nil)
	d.seedInitialRelationshipsForSpawnedNPCs(ctx, wp, roomID, []domain.NPC{newNPC}, speaker, rc.Scene.StarTime, starTs)
	d.persistNPCTimelineTransitions(ctx, &rc, prevSnapshot, []domain.NPC{newNPC}, speaker, wp, "")
	d.persistRoomContextInPlace(ctx, &rc, nil)

	d.mu.Lock()
	d.rooms[roomSessionKey(roomID, charID)] = rc.Clone()
	d.mu.Unlock()
	if d.roomStateCache != nil {
		_ = d.roomStateCache.PutRoomState(ctx, roomSessionKey(roomID, charID), rc.Clone(), 6*time.Hour)
	}

	d.scheduleRoundAvatarCheckWithWorld(ctx, rc, "", "", nil, wp)
	if speaker != nil && speaker.ID != "" {
		d.scheduleAnomalyBackstoryGeneration(ctx, rc, []domain.NPC{newNPC}, wp)
	}

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     charID,
		Scene:           &sceneCopy,
		NPCs:            d.ProjectSidebarNPCs(ctx, rc, starTs),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})

	projList := d.ProjectRoomNPCsForViewerAt(ctx, worldID, charID, []domain.NPC{newNPC}, starTs, fallbackStr(req.Locale, "zh-TW"))
	if len(projList) > 0 {
		out := projList[0]
		out.CanEdit = strings.TrimSpace(req.UserSub) != ""
		return &out, nil
	}
	return &newNPC, nil
}

func synthesizeAppearanceCallout(race, gender, desc, loc string, wp *domain.WorldPack, isCreature bool) string {
	if isCreature {
		if race != "" {
			return "野生的" + race
		}
		return "不知名野獸"
	}
	gWord := ""
	switch strings.ToLower(strings.TrimSpace(gender)) {
	case "male", "男性", "男":
		gWord = "男子"
	case "female", "女性", "女":
		gWord = "女子"
	default:
		gWord = "人物"
	}
	raceLabel := strings.TrimSpace(race)
	if raceLabel == "" && wp != nil {
		raceLabel = wp.DefaultRaceLabel()
	}
	if raceLabel == "人類" || raceLabel == "" {
		return fmt.Sprintf("%s的%s", fallbackStr(loc, "場內"), gWord)
	}
	return fmt.Sprintf("%s的%s%s", fallbackStr(loc, "場內"), raceLabel, gWord)
}

func normalizeGenderInput(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "female", "女性", "女":
		return "female"
	case "male", "男性", "男":
		return "male"
	case "neutral", "androgynous", "中性", "非二元":
		return "neutral"
	default:
		return "未指定"
	}
}

func inferBodyTypeFromAppearanceText(desc, current string) string {
	cur := strings.TrimSpace(current)
	if cur != "" && cur != "一般體型" {
		return cur
	}
	text := strings.TrimSpace(desc)
	if text == "" {
		return cur
	}
	low := strings.ToLower(text)
	for _, kw := range []string{"粗壯", "壯碩", "魁梧", "健壯", "虎背熊腰", "壯漢", "burly", "muscular"} {
		if strings.Contains(text, kw) || strings.Contains(low, kw) {
			return "壯碩"
		}
	}
	for _, kw := range []string{"纖細", "苗條", "瘦弱", "消瘦", "slender", "lean"} {
		if strings.Contains(text, kw) || strings.Contains(low, kw) {
			return "纖細"
		}
	}
	for _, kw := range []string{"嬌小", "petite"} {
		if strings.Contains(text, kw) || strings.Contains(low, kw) {
			return "嬌小"
		}
	}
	return cur
}

func inferAgeFromAppearanceText(desc string, race domain.WorldRace) int {
	text := strings.TrimSpace(desc)
	if text == "" {
		return 0
	}
	low := strings.ToLower(text)
	lifespan := race.NaturalLifespanYears
	if lifespan <= 0 {
		lifespan = 80
	}
	adultAge := domain.AdultAgeForLifespan(lifespan)
	hasAny := func(kws ...string) bool {
		for _, kw := range kws {
			if strings.Contains(text, kw) || strings.Contains(low, kw) {
				return true
			}
		}
		return false
	}
	switch {
	case hasAny("老頭", "老人", "老翁", "老婦", "老奶奶", "老爺爺", "年邁", "年老", "白髮蒼蒼", "elderly", "old man", "old woman"):
		age := int(float64(lifespan) * 0.72)
		if age < adultAge+20 {
			age = adultAge + 20
		}
		return age
	case hasAny("中年", "大叔", "大嬸", "middle-aged"):
		age := int(float64(lifespan) * 0.45)
		if age < adultAge+10 {
			age = adultAge + 10
		}
		return age
	case hasAny("年輕", "青年", "年輕女子", "年輕男子", "young woman", "young man", "young"):
		return adultAge + 2
	}
	return 0
}

func (d *SceneDirector) PreviewNPCCreation(ctx context.Context, req ManualNPCCreationRequest) (*NPCCreationPreviewResult, error) {
	worldID := fallbackStr(strings.TrimSpace(req.WorldID), domain.DefaultWorldID)
	wp := d.resolveWorldPack(ctx, worldID)
	rawName := strings.TrimSpace(req.Name)
	rawDesc := strings.TrimSpace(req.Description)
	rawRace := strings.TrimSpace(req.Race)
	if rawRace == "" {
		rawRace = wp.DefaultRaceLabel()
	}
	if isOutOfWorldTextWithWorld(rawName, wp) || isOutOfWorldTextWithWorld(rawDesc, wp) || isOutOfWorldTextWithWorld(rawRace, wp) {
		return &NPCCreationPreviewResult{
			Valid:      false,
			ReasonCode: "OUT_OF_WORLD_CONCEPT",
			Message:    "描述或名稱包含不符合當前世界觀的事物，請調整為奇幻世界設定。",
		}, nil
	}
	if rawName != "" {
		if cmRepo, ok := d.repo.(repository.CreationManagementRepository); ok {
			if conflict, _, _ := cmRepo.CheckNPCTruenameConflict(ctx, worldID, rawName, ""); conflict {
				return &NPCCreationPreviewResult{
					Valid:      false,
					ReasonCode: "DUPLICATE_TRUE_NAME",
					Message:    fmt.Sprintf("此世界已存在名為「%s」的人物，請改換名字或改為綁定既有 NPC。", rawName),
				}, nil
			}
		}
	}
	entKind := strings.ToLower(strings.TrimSpace(req.EntityKind))
	isCreature := entKind == domain.NPCEntityKindCreature || wp.IsCreatureRace(rawRace)
	if entKind == "" {
		if isCreature {
			entKind = domain.NPCEntityKindCreature
		} else {
			entKind = domain.NPCEntityKindSentient
		}
	}
	callout := strings.TrimSpace(req.AppearanceCallout)
	if callout == "" {
		callout = synthesizeAppearanceCallout(rawRace, req.Gender, rawDesc, "", wp, isCreature)
		callout = disambiguateCalloutName(callout, d.listWorldNPCsForScene(ctx, worldID))
	}
	return &NPCCreationPreviewResult{
		Valid:             true,
		EntityKind:        entKind,
		Race:              rawRace,
		Gender:            fallbackStr(strings.TrimSpace(req.Gender), "未指定"),
		BodyType:          fallbackStr(strings.TrimSpace(req.BodyType), "一般體型"),
		SizeTier:          domain.NormalizeSizeTier(req.SizeTier),
		AppearanceSummary: fallbackStr(rawDesc, callout),
		AppearanceCallout: callout,
		OutwardDemeanor:   rawDesc,
	}, nil
}

// GetNPCDetailForViewer returns the strictly causality- & information-isolated NPC detail card.
func (d *SceneDirector) GetNPCDetailForViewer(
	ctx context.Context,
	worldID, npcID, charID, userSub string,
	asOfStarTs int64,
	locale string,
) (*NPCDetailView, error) {
	worldID = fallbackStr(strings.TrimSpace(worldID), domain.DefaultWorldID)
	var npc *domain.NPC
	if cmRepo, ok := d.repo.(repository.CreationManagementRepository); ok {
		npc, _ = cmRepo.GetNPCByID(ctx, worldID, npcID)
	}
	if npc == nil {
		// Fallback to in-memory room lookup
		d.mu.RLock()
		for _, rc := range d.rooms {
			for i := range rc.NPCs {
				if rc.NPCs[i].ID == npcID {
					cp := rc.NPCs[i].Clone()
					npc = &cp
					break
				}
			}
			if npc != nil {
				break
			}
		}
		d.mu.RUnlock()
	}
	if npc == nil {
		return nil, nil
	}

	var (
		projList []domain.NPC
		rel      *domain.NPCPlayerRelationship
		relErr   error
		rawFacts []domain.NPCKnowledgeFact
		factErr  error
		wg       sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		projList = d.ProjectRoomNPCsForViewerAt(ctx, worldID, charID, []domain.NPC{*npc}, asOfStarTs, locale)
	}()
	if charID != "" && d.relRepo != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rel, relErr = d.relRepo.GetRelationship(ctx, worldID, npc.ID, charID)
		}()
	}
	if charID != "" && d.knowledgeRepo != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rawFacts, factErr = d.knowledgeRepo.ListNPCKnowledge(ctx, npc.ID, charID, asOfStarTs)
		}()
	}
	wg.Wait()

	proj := *npc
	if len(projList) > 0 {
		proj = projList[0]
	}
	// Keep displayed name synchronized with sidebar numbering if sibling NPCs in the active room share a callout
	if charID != "" {
		var roomPeers []domain.NPC
		d.mu.RLock()
		for _, rc := range d.rooms {
			if rc.WorldID == worldID && rc.CharacterID == charID {
				for _, rn := range rc.NPCs {
					if rn.ID == npc.ID {
						roomPeers = append([]domain.NPC(nil), rc.NPCs...)
						break
					}
				}
			}
			if len(roomPeers) > 0 {
				break
			}
		}
		d.mu.RUnlock()
		if len(roomPeers) > 1 {
			projectedPeers := disambiguateDuplicateDisplayNPCs(
				d.ProjectRoomNPCsForViewerAt(ctx, worldID, charID, roomPeers, asOfStarTs, locale),
			)
			for _, pp := range projectedPeers {
				if pp.ID == npc.ID {
					proj = pp
					break
				}
			}
		}
	}

	knownByViewer := proj.KnownByViewer || !npc.IsDynamic
	relLabel := localizedAcquaintanceLabel(domain.AcquaintanceStranger, locale)
	if relErr == nil && rel != nil {
		if rel.AcquaintanceStatus != "" && rel.AcquaintanceStatus != domain.AcquaintanceStranger {
			knownByViewer = true
		}
		relLabel = localizedAcquaintanceLabel(rel.AcquaintanceStatus, locale)
	}

	var facts []domain.NPCKnowledgeFact
	if factErr == nil {
		for _, f := range rawFacts {
			if asOfStarTs > 0 && f.LearnedStarTimestamp > asOfStarTs {
				continue
			}
			facts = append(facts, f)
		}
	}
	if facts == nil {
		facts = []domain.NPCKnowledgeFact{}
	}

	canEdit := userSub != "" && npc.CreatedByUserSub != "" && npc.CreatedByUserSub == userSub

	view := &NPCDetailView{
		ID:                npc.ID,
		DisplayName:       proj.Name,
		KnownByViewer:     knownByViewer,
		EntityKind:        proj.EffectiveEntityKind(),
		CanSpeak:          proj.CanSpeakDialogue(),
		Race:              proj.Race,
		Gender:            proj.Gender,
		BodyType:          proj.BodyType,
		SizeTier:          proj.SizeTier,
		Mobility:          proj.EffectiveMobility(),
		HomeLocation:      proj.HomeLocation,
		AppearanceSummary: proj.AppearanceSummary,
		OutwardDemeanor:   npc.OutwardDemeanor,
		AvatarURL:         proj.AvatarURL,
		RelationshipLabel: relLabel,
		KnownFacts:        facts,
		CanEdit:           canEdit,
		RaceLocked:        true,
		GenderLocked:      true,
	}
	if canEdit {
		view.SpeakingStyle = npc.SpeakingStyle
		view.StoryBackground = npc.PersonaPrompt
	}
	return view, nil
}

func localizedAcquaintanceLabel(status, locale string) string {
	norm := domain.NormalizeLocale(locale)
	key := strings.ToLower(strings.TrimSpace(status))
	switch key {
	case domain.AcquaintanceTrusted, "close":
		key = "trusted"
	case domain.AcquaintanceFamiliar, "friendly":
		key = "friendly"
	case domain.AcquaintanceAcquainted, "met":
		key = "acquainted"
	case domain.AcquaintanceHostile:
		key = "hostile"
	default:
		key = "stranger"
	}
	table := map[string]map[string]string{
		"stranger": {
			"en": "Stranger", "zh-TW": "陌生人", "zh-CN": "陌生人", "ja": "初対面", "ko": "낯선 이",
			"es": "Desconocido", "pt-BR": "Desconhecido", "fr": "Inconnu", "de": "Fremder", "ru": "Незнакомец", "id": "Orang Asing",
		},
		"acquainted": {
			"en": "Acquainted", "zh-TW": "舊識", "zh-CN": "旧识", "ja": "顔見知り", "ko": "아는 사이",
			"es": "Conocido", "pt-BR": "Conhecido", "fr": "Connaissance", "de": "Bekannter", "ru": "Знакомый", "id": "Kenalan",
		},
		"friendly": {
			"en": "Friendly", "zh-TW": "友人", "zh-CN": "友人", "ja": "友人", "ko": "친구",
			"es": "Amistoso", "pt-BR": "Amigável", "fr": "Amical", "de": "Freundlich", "ru": "Дружелюбный", "id": "Ramah",
		},
		"trusted": {
			"en": "Trusted", "zh-TW": "深交摯友", "zh-CN": "深交挚友", "ja": "親しい間柄", "ko": "신뢰하는 벗",
			"es": "De confianza", "pt-BR": "De confiança", "fr": "Proche de confiance", "de": "Vertrauter", "ru": "Близкий друг", "id": "Terpercaya",
		},
		"hostile": {
			"en": "Hostile", "zh-TW": "敵對宿敵", "zh-CN": "敌对宿敌", "ja": "敵対", "ko": "적대적",
			"es": "Hostil", "pt-BR": "Hostil", "fr": "Hostile", "de": "Feindselig", "ru": "Враждебный", "id": "Bermusuhan",
		},
	}
	if row, ok := table[key]; ok {
		if label, ok := row[norm]; ok {
			return label
		}
		return row["en"]
	}
	return status
}

// EditCreatorNPC performs minimal-impact editing for the creator of a dynamic NPC:
// Race and Gender are strictly locked; hidden 7D scores, charm numbers, and wallets remain locked;
// updates append <= T npc_appearance and immediately enqueue a new actor_avatars portrait.
func (d *SceneDirector) EditCreatorNPC(ctx context.Context, req EditCreatorNPCRequest) (*NPCDetailView, error) {
	worldID := fallbackStr(strings.TrimSpace(req.WorldID), domain.DefaultWorldID)
	wp := d.resolveWorldPack(ctx, worldID)
	cmRepo, ok := d.repo.(repository.CreationManagementRepository)
	if !ok {
		return nil, fmt.Errorf("creation management repository unavailable")
	}
	npc, err := cmRepo.GetNPCByID(ctx, worldID, req.NPCID)
	if err != nil || npc == nil {
		return nil, fmt.Errorf("npc not found")
	}
	if req.UserSub == "" || npc.CreatedByUserSub != req.UserSub {
		return nil, ErrCreationForbidden
	}
	if (req.Race != "" && !strings.EqualFold(strings.TrimSpace(req.Race), strings.TrimSpace(npc.Race))) ||
		(req.Gender != "" && !strings.EqualFold(normalizeGenderInput(req.Gender), normalizeGenderInput(npc.Gender))) {
		return nil, ErrImmutableCreationAttr
	}
	if isOutOfWorldTextWithWorld(req.AppearanceSummary, wp) ||
		isOutOfWorldTextWithWorld(req.OutwardDemeanor, wp) ||
		isOutOfWorldTextWithWorld(req.SpeakingStyle, wp) ||
		isOutOfWorldTextWithWorld(req.StoryBackground, wp) {
		return nil, ErrOutOfWorldCreation
	}

	if strings.TrimSpace(req.OutwardDemeanor) != "" {
		npc.OutwardDemeanor = strings.TrimSpace(req.OutwardDemeanor)
	}
	if strings.TrimSpace(req.SpeakingStyle) != "" && npc.CanSpeakDialogue() {
		npc.SpeakingStyle = strings.TrimSpace(req.SpeakingStyle)
	}
	if strings.TrimSpace(req.StoryBackground) != "" {
		npc.PersonaPrompt = strings.TrimSpace(req.StoryBackground)
	}
	if strings.TrimSpace(req.Mobility) != "" {
		npc.Mobility = resolveSpawnedMobility(req.Mobility)
	}
	if err := cmRepo.UpdateNPCMutable(ctx, *npc); err != nil {
		return nil, err
	}

	charID := strings.TrimSpace(req.CharacterID)
	roomID := fallbackStr(strings.TrimSpace(req.RoomID), fallbackStr(npc.SpawnedRoomID, wp.DefaultRoomID))
	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, charID)
	starTs := req.StarTimestamp
	if starTs <= 0 {
		starTs = rc.Scene.StarTimestamp
	}
	effST := domain.StarTimeFromTimestamp(starTs)

	appText := strings.TrimSpace(req.AppearanceSummary)
	if appText != "" {
		delta := &AvatarChangeDelta{
			HasChange:           true,
			NPCName:             npc.Name,
			TriggerReason:       domain.AvatarTriggerAppearanceChanged,
			AppearanceDelta:     appText,
			AppearanceSummaryEN: appText,
		}
		d.persistAndBroadcastNPCAppearance(ctx, rc, *npc, delta, effST, starTs, "", wp)
		npc.AppearanceSummary = appText
	}

	// Update live room sessions containing this NPC
	d.mu.Lock()
	for k, sessionRC := range d.rooms {
		changed := false
		for i := range sessionRC.NPCs {
			if sessionRC.NPCs[i].ID == npc.ID {
				sessionRC.NPCs[i].OutwardDemeanor = npc.OutwardDemeanor
				sessionRC.NPCs[i].SpeakingStyle = npc.SpeakingStyle
				sessionRC.NPCs[i].PersonaPrompt = npc.PersonaPrompt
				sessionRC.NPCs[i].Mobility = npc.Mobility
				if appText != "" {
					sessionRC.NPCs[i].AppearanceSummary = appText
				}
				changed = true
			}
		}
		if changed {
			d.rooms[k] = sessionRC
		}
	}
	d.mu.Unlock()

	// Immediately schedule new ComfyUI portrait generation when appearance or demeanor updated
	d.mu.RLock()
	hasAvatarPipeline := d.avatarGen != nil && d.uploader != nil && d.avatarRepo != nil
	d.mu.RUnlock()
	if hasAvatarPipeline {
		deltaPrompt := fallbackStr(appText, npc.OutwardDemeanor)
		d.enqueueAvatarJob(avatarJob{
			Kind:                   "actor_avatar",
			ActorType:              domain.ActorTypeNPC,
			ActorID:                npc.ID,
			RoomID:                 roomID,
			WorldID:                worldID,
			NPC:                    *npc,
			TriggerReason:          domain.AvatarTriggerAppearanceChanged,
			AppearanceDelta:        deltaPrompt,
			EffectiveStarTime:      effST,
			EffectiveStarTimestamp: starTs,
			SceneSnapshot:          rc.Scene,
		})
	}

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:            "scene.updated",
		RoomID:          roomID,
		CharacterID:     charID,
		Scene:           &sceneCopy,
		NPCs:            d.ProjectSidebarNPCs(ctx, rc, starTs),
		LocationHistory: append([]string(nil), rc.LocationHistory...),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	})

	return d.GetNPCDetailForViewer(ctx, worldID, npc.ID, charID, req.UserSub, starTs, fallbackStr(req.Locale, "zh-TW"))
}

// CreateConfirmedLocation creates a new spatial location (supporting 4 scale tiers,
// 6km x 6km Macro Region watermarks, macro terrain inheritance, and landmark fusion).
func (d *SceneDirector) CreateConfirmedLocation(ctx context.Context, req ManualSceneCreationRequest) (*domain.Location, *domain.MacroRegionFootprint, error) {
	if d.timelineRepo == nil {
		return nil, nil, fmt.Errorf("timeline repository unavailable")
	}
	worldID := fallbackStr(strings.TrimSpace(req.WorldID), domain.DefaultWorldID)
	wp := d.resolveWorldPack(ctx, worldID)
	if wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	roomID := fallbackStr(strings.TrimSpace(req.RoomID), wp.DefaultRoomID)
	charID := strings.TrimSpace(req.CharacterID)

	rawName := strings.TrimSpace(req.LocationName)
	rawSub := strings.TrimSpace(req.Subtitle)
	rawDesc := strings.TrimSpace(req.Description)
	if rawName == "" {
		return nil, nil, fmt.Errorf("location_name is required")
	}
	if isOutOfWorldTextWithWorld(rawName, wp) || isOutOfWorldTextWithWorld(rawSub, wp) || isOutOfWorldTextWithWorld(rawDesc, wp) {
		return nil, nil, ErrOutOfWorldCreation
	}

	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, charID)
	rc.CharacterID = charID
	starTs := req.StarTimestamp
	if starTs <= 0 {
		starTs = rc.Scene.StarTimestamp
	}
	if starTs <= 0 {
		starTs = wp.DefaultStartTime().ToTimestamp()
	}

	scale := strings.TrimSpace(req.ScaleTier)
	if scale == "" {
		scale = inferScaleTierFromNameOrDesc(rawName, rawDesc)
	}
	existingLocs, _, _, _ := d.timelineRepo.ListWorldMapLocations(ctx, worldID, starTs, nil, nil, 0)

	var (
		createdMacro *domain.MacroRegionFootprint
		loc          domain.Location
	)

	if scale == "macro_domain" {
		terrain := strings.TrimSpace(req.MacroTerrain)
		if terrain == "" {
			terrain = inferMacroTerrainFromText(rawName, rawDesc)
		}
		// Place 6km x 6km macro footprint near an open quadrant without overlapping existing built towns
		cx, cy := rc.Scene.PosX+4000, rc.Scene.PosY+4000
		if rc.Scene.PosX == 0 && rc.Scene.PosY == 0 {
			cx, cy = 4000, 4000
		}
		halfMacro := domain.DefaultMacroFootprintMeters / 2
		for step := 0; step < 12; step++ {
			clash := false
			for _, ex := range existingLocs {
				if !(cx+halfMacro <= ex.MinX || cx-halfMacro >= ex.MaxX || cy+halfMacro <= ex.MinY || cy-halfMacro >= ex.MaxY) {
					clash = true
					break
				}
			}
			if !clash {
				break
			}
			cx += domain.DefaultMacroFootprintMeters + 500
		}
		macroID := "region-" + strings.ToLower(domain.NewULID())
		macroReg := domain.MacroRegionFootprint{
			ID:                   macroID,
			WorldID:              worldID,
			Name:                 rawName,
			Translations:         map[string]string{"en": rawName, "zh-TW": rawName},
			DefaultCalendarID:    fallbackStr(rc.Scene.CalendarID, "orion"),
			MacroTerrain:         terrain,
			MinX:                 cx - halfMacro,
			MaxX:                 cx + halfMacro,
			MinY:                 cy - halfMacro,
			MaxY:                 cy + halfMacro,
			CreatedByUserSub:     strings.TrimSpace(req.UserSub),
			CreatedStarTimestamp: starTs,
		}
		if cmRepo, ok := d.repo.(repository.CreationManagementRepository); ok {
			if savedReg, rErr := cmRepo.CreateMacroRegion(ctx, macroReg); rErr == nil && savedReg != nil {
				createdMacro = savedReg
			}
		}

		// Create ONLY the 1st 1km x 1km outskirts sector on the edge of the macro footprint, leaving interior blank
		fusedName, fusedSub, fusedIcon, fusedKind, fusedEnv := fuseLandmarkWithMacroRegion("", rawDesc, macroReg)
		if rawSub != "" {
			fusedSub = rawSub
		}
		if fusedSub == "" {
			fusedSub = "外圍 1 區"
		}
		edgeX := macroReg.MinX + 500
		edgeY := macroReg.MinY + 500
		loc = domain.Location{
			ID:                   "loc-" + strings.ToLower(domain.NewULID()),
			WorldID:              worldID,
			RegionID:             macroID,
			CanonicalName:        fusedName,
			Name:                 fusedName,
			Subtitle:             fusedSub,
			SubtitleTranslations: map[string]string{"en": "Outskirts Sector 1", "zh-TW": fusedSub},
			Translations:         map[string]string{"en": fusedName, "zh-TW": fusedName},
			Aliases:              mergeUniqueStrings([]string{fusedName, rawName + "外圍1區"}, nil),
			Description:          rawDesc,
			SecurityLevel:        fallbackStr(req.SecurityLevel, domain.SecurityDangerous),
			TrafficLevel:         fallbackStr(req.TrafficLevel, domain.TrafficLow),
			EnvironmentType:      fallbackStr(req.EnvironmentType, fusedEnv),
			LocationKind:         fusedKind,
			MapIcon:              fusedIcon,
			CenterX:              edgeX,
			CenterY:              edgeY,
			CenterZ:              rc.Scene.PosZ,
			MinX:                 edgeX - 500,
			MaxX:                 edgeX + 500,
			MinY:                 edgeY - 500,
			MaxY:                 edgeY + 500,
			MinZ:                 rc.Scene.PosZ - 10,
			MaxZ:                 rc.Scene.PosZ + 90,
			DefaultStatus:        domain.EntityStatusIntact,
			VisualSeedPrompt:     rawDesc,
			IsDynamic:            true,
			CreatedByUserSub:     strings.TrimSpace(req.UserSub),
			CreatedByCharacterID: charID,
			CreatedStarTimestamp: starTs,
		}
	} else {
		var hx, hy, hz int64
		var kind string
		switch scale {
		case "small_indoor":
			hx, hy, hz = 10, 10, 4
			kind = domain.LocationKindIndoorFloor
		case "large_landmark":
			hx, hy, hz = 300, 300, 40
			kind = domain.LocationKindMediumLandmark
		default:
			hx, hy, hz = 100, 100, 25
			kind = domain.LocationKindLandmark
		}

		// Check if inside an active macro region footprint (unless independent coords requested)
		var parentMacro *domain.MacroRegionFootprint
		if !req.IndependentCoords {
			parentMacro = d.findMacroRegionAt(ctx, worldID, rc.Scene.PosX, rc.Scene.PosY, starTs, rawName)
		}

		finalName := rawName
		finalSub := rawSub
		finalIcon := inferMapIconFromName(rawName)
		finalEnv := fallbackStr(req.EnvironmentType, inferEnvTypeFromNameOrScale(rawName, rawDesc, scale, ""))
		regID := fallbackStr(rc.Scene.RegionID, "region-port")
		candX, candY := rc.Scene.PosX+hx*2+120, rc.Scene.PosY+hy*2+120
		if rc.Scene.PosX == 0 && rc.Scene.PosY == 0 {
			candX, candY = 800, 800
		}
		if parentMacro != nil {
			fusedName, fusedSub, fusedIcon, fusedKind, fusedEnv := fuseLandmarkWithMacroRegion(rawName, rawDesc, *parentMacro)
			finalName = fusedName
			if finalSub == "" {
				finalSub = fusedSub
			}
			finalIcon = fusedIcon
			if kind != domain.LocationKindIndoorFloor {
				kind = fusedKind
			}
			if req.EnvironmentType == "" {
				finalEnv = fusedEnv
			}
			regID = parentMacro.ID
			candX = clampInt64(rc.Scene.PosX+hx*2+200, parentMacro.MinX+hx, parentMacro.MaxX-hx)
			candY = clampInt64(rc.Scene.PosY+hy*2+200, parentMacro.MinY+hy, parentMacro.MaxY-hy)
		}

		for step := 0; step < 36; step++ {
			clash := false
			for _, ex := range existingLocs {
				if !(candX+hx <= ex.MinX || candX-hx >= ex.MaxX || candY+hy <= ex.MinY || candY-hy >= ex.MaxY) {
					clash = true
					break
				}
			}
			if !clash {
				break
			}
			candX += hx*2 + 120
			if parentMacro != nil && candX+hx > parentMacro.MaxX {
				candX = parentMacro.MinX + hx
				candY = clampInt64(candY+hy*2+120, parentMacro.MinY+hy, parentMacro.MaxY-hy)
			}
		}

		loc = domain.Location{
			ID:                   "loc-" + strings.ToLower(domain.NewULID()),
			WorldID:              worldID,
			RegionID:             regID,
			CanonicalName:        finalName,
			Name:                 finalName,
			Subtitle:             finalSub,
			Translations:         map[string]string{"en": finalName, "zh-TW": finalName},
			Aliases:              mergeUniqueStrings([]string{finalName, rawName}, nil),
			Description:          rawDesc,
			SecurityLevel:        fallbackStr(req.SecurityLevel, domain.SecurityNormal),
			TrafficLevel:         fallbackStr(req.TrafficLevel, domain.TrafficMedium),
			EnvironmentType:      finalEnv,
			LocationKind:         kind,
			MapIcon:              finalIcon,
			CenterX:              candX,
			CenterY:              candY,
			CenterZ:              rc.Scene.PosZ,
			MinX:                 candX - hx,
			MaxX:                 candX + hx,
			MinY:                 candY - hy,
			MaxY:                 candY + hy,
			MinZ:                 rc.Scene.PosZ - 10,
			MaxZ:                 rc.Scene.PosZ + hz,
			DefaultStatus:        domain.EntityStatusIntact,
			VisualSeedPrompt:     rawDesc,
			IsDynamic:            true,
			CreatedByUserSub:     strings.TrimSpace(req.UserSub),
			CreatedByCharacterID: charID,
			CreatedStarTimestamp: starTs,
		}
	}

	savedLoc, err := d.timelineRepo.CreateSpatialLocation(ctx, loc)
	if err != nil || savedLoc == nil {
		return nil, createdMacro, err
	}
	savedLoc.CanEdit = strings.TrimSpace(req.UserSub) != ""

	moveNow := true
	if req.MoveImmediately != nil {
		moveNow = *req.MoveImmediately
	}
	if moveNow && roomID != "" {
		d.moveRoomToResolvedLocation(ctx, &rc, charID, savedLoc, wp)
	}
	return savedLoc, createdMacro, nil
}

func (d *SceneDirector) moveRoomToResolvedLocation(ctx context.Context, rc *domain.RoomContext, charID string, dest *domain.Location, wp *domain.WorldPack) {
	if rc == nil || dest == nil {
		return
	}
	prevLoc := rc.Scene.Location
	prevNPCs := append([]domain.NPC(nil), rc.NPCs...)
	speaker := d.resolveSpeakerContext(ctx, charID, "", nil)
	if charID != "" {
		d.LeaveCircle(ctx, rc.RoomID, charID)
	}
	d.applySpatialLocationToScene(ctx, rc, speaker, dest, dest.CenterX, dest.CenterY, dest.CenterZ, rc.Scene.LastHeading, rc.Scene.TravelMode, wp)
	if !LocationsMatch(prevLoc, dest.Name) {
		d.persistNPCTimelineTransitions(ctx, rc, prevNPCs, nil, speaker, wp, "")
	}
	d.hydrateSceneTimelineForViewer(ctx, rc, rc.Scene.StarTimestamp, d.primaryRoomLocale(rc.RoomID), wp)
	d.applyCharacterScheduleAndLocationFilter(ctx, rc, speaker, wp)
	d.scheduleLocationVisualCheck(ctx, *rc, rc.Scene.LocationStatus, "", "", false, wp)
	d.mu.Lock()
	d.rooms[roomSessionKey(rc.RoomID, charID)] = rc.Clone()
	d.mu.Unlock()
	d.persistRoomContextInPlace(ctx, rc, nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           rc.RoomID,
		CharacterID:      charID,
		Scene:            &sceneCopy,
		NPCs:             d.ProjectSidebarNPCs(ctx, *rc, sceneCopy.StarTimestamp),
		LocationHistory:  append([]string(nil), rc.LocationHistory...),
		TransitionReason: "前往" + dest.Name,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	})
}

func (d *SceneDirector) PreviewSceneCreation(ctx context.Context, req ManualSceneCreationRequest) (*SceneCreationPreviewResult, error) {
	worldID := fallbackStr(strings.TrimSpace(req.WorldID), domain.DefaultWorldID)
	wp := d.resolveWorldPack(ctx, worldID)
	rawName := strings.TrimSpace(req.LocationName)
	rawSub := strings.TrimSpace(req.Subtitle)
	rawDesc := strings.TrimSpace(req.Description)
	if isOutOfWorldTextWithWorld(rawName, wp) || isOutOfWorldTextWithWorld(rawSub, wp) || isOutOfWorldTextWithWorld(rawDesc, wp) {
		return &SceneCreationPreviewResult{
			Valid:      false,
			ReasonCode: "OUT_OF_WORLD_CONCEPT",
			Message:    "場景名稱或描述包含不符合當前世界觀的事物，請調整為奇幻世界設定。",
		}, nil
	}
	scale := fallbackStr(strings.TrimSpace(req.ScaleTier), inferScaleTierFromNameOrDesc(rawName, rawDesc))
	macroTerrain := ""
	if scale == "macro_domain" {
		macroTerrain = fallbackStr(strings.TrimSpace(req.MacroTerrain), inferMacroTerrainFromText(rawName, rawDesc))
	}
	rc := d.GetOrDefaultRoomForWorldAndCharacter(fallbackStr(req.RoomID, wp.DefaultRoomID), worldID, req.CharacterID)
	starTs := req.StarTimestamp
	if starTs <= 0 {
		starTs = rc.Scene.StarTimestamp
	}
	var parentMacro *domain.MacroRegionFootprint
	if !req.IndependentCoords && scale != "macro_domain" {
		parentMacro = d.findMacroRegionAt(ctx, worldID, rc.Scene.PosX, rc.Scene.PosY, starTs, rawName)
	}
	fusedName := ""
	icon := inferMapIconFromName(rawName)
	if parentMacro != nil {
		fName, _, fIcon, _, _ := fuseLandmarkWithMacroRegion(rawName, rawDesc, *parentMacro)
		fusedName = fName
		icon = fIcon
	}
	return &SceneCreationPreviewResult{
		Valid:             true,
		LocationName:      rawName,
		Subtitle:          rawSub,
		EnvironmentType:   fallbackStr(req.EnvironmentType, inferEnvTypeFromNameOrScale(rawName, rawDesc, scale, macroTerrain)),
		ScaleTier:         scale,
		MacroTerrain:      macroTerrain,
		MapIcon:           icon,
		FusedLandmarkName: fusedName,
		ParentMacroRegion: parentMacro,
	}, nil
}

func (d *SceneDirector) GetLocationDetailForViewer(ctx context.Context, worldID, locationID, userSub string, asOfStarTs int64, locale string) (*LocationDetailView, error) {
	if d.timelineRepo == nil {
		return nil, fmt.Errorf("timeline repository unavailable")
	}
	worldID = fallbackStr(strings.TrimSpace(worldID), domain.DefaultWorldID)
	loc, err := d.timelineRepo.GetLocationByID(ctx, worldID, locationID)
	if err != nil || loc == nil {
		return nil, nil
	}
	normLoc := domain.NormalizeLocale(locale)
	dispName := loc.Name
	if v := strings.TrimSpace(loc.Translations[normLoc]); v != "" {
		dispName = v
	}
	dispSub := loc.Subtitle
	if v := strings.TrimSpace(loc.SubtitleTranslations[normLoc]); v != "" {
		dispSub = v
	}
	status := fallbackStr(loc.DefaultStatus, domain.EntityStatusIntact)
	summary := loc.Description
	visualURL := ""
	var (
		st          *domain.WorldEntityState
		sErr        error
		visuals     []domain.LocationVisual
		vErr        error
		objs        []domain.VisibleLocationObject
		parentMacro *domain.MacroRegionFootprint
		wg          sync.WaitGroup
	)
	wg.Add(4)
	go func() {
		defer wg.Done()
		st, sErr = d.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocation, loc.ID, asOfStarTs)
	}()
	go func() {
		defer wg.Done()
		visuals, vErr = d.timelineRepo.ListLocationVisuals(ctx, worldID, loc.ID, asOfStarTs)
	}()
	go func() {
		defer wg.Done()
		objs, _ = d.timelineRepo.ListLocationObjectsAt(ctx, worldID, loc.ID, asOfStarTs, 5)
	}()
	go func() {
		defer wg.Done()
		parentMacro = d.findMacroRegionAt(ctx, worldID, loc.CenterX, loc.CenterY, asOfStarTs, "")
	}()
	wg.Wait()

	if sErr == nil && st != nil {
		status = st.Status
		if s := st.ResolveSummaryForLocale(normLoc); s != "" {
			summary = s
		}
	}
	if vErr == nil && len(visuals) > 0 {
		visualURL = visuals[len(visuals)-1].ImageURL
	}
	if objs == nil {
		objs = []domain.VisibleLocationObject{}
	}
	canEdit := userSub != "" && loc.CreatedByUserSub != "" && loc.CreatedByUserSub == userSub
	locCopy := *loc
	locCopy.CanEdit = canEdit
	return &LocationDetailView{
		Location:          locCopy,
		DisplayName:       dispName,
		DisplaySubtitle:   dispSub,
		Status:            status,
		Summary:           summary,
		VisualURL:         visualURL,
		VisibleObjects:    objs,
		ParentMacroRegion: parentMacro,
		CanEdit:           canEdit,
	}, nil
}

// EditCreatorLocation performs minimal-impact editing for the creator of a dynamic location:
// enforces WorldPack guardrails, respects <= T timeline causality (append-only tenancy if future events exist),
// and immediately enqueues a fresh location_visuals render.
func (d *SceneDirector) EditCreatorLocation(ctx context.Context, req EditCreatorLocationRequest) (*LocationDetailView, error) {
	if d.timelineRepo == nil {
		return nil, fmt.Errorf("timeline repository unavailable")
	}
	worldID := fallbackStr(strings.TrimSpace(req.WorldID), domain.DefaultWorldID)
	wp := d.resolveWorldPack(ctx, worldID)
	loc, err := d.timelineRepo.GetLocationByID(ctx, worldID, req.LocationID)
	if err != nil || loc == nil {
		return nil, fmt.Errorf("location not found")
	}
	if req.UserSub == "" || loc.CreatedByUserSub != req.UserSub {
		return nil, ErrCreationForbidden
	}
	if isOutOfWorldTextWithWorld(req.Name, wp) || isOutOfWorldTextWithWorld(req.Subtitle, wp) || isOutOfWorldTextWithWorld(req.Description, wp) {
		return nil, ErrOutOfWorldCreation
	}

	roomID := fallbackStr(strings.TrimSpace(req.RoomID), wp.DefaultRoomID)
	charID := strings.TrimSpace(req.CharacterID)
	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, charID)
	starTs := req.StarTimestamp
	if starTs <= 0 {
		starTs = rc.Scene.StarTimestamp
	}

	updatedLoc := *loc
	if strings.TrimSpace(req.Name) != "" {
		updatedLoc.Name = strings.TrimSpace(req.Name)
		updatedLoc.CanonicalName = updatedLoc.Name
		updatedLoc.Translations = map[string]string{"en": updatedLoc.Name, "zh-TW": updatedLoc.Name}
		updatedLoc.Aliases = mergeUniqueStrings(updatedLoc.Aliases, []string{updatedLoc.Name})
	}
	if req.Subtitle != "" {
		updatedLoc.Subtitle = strings.TrimSpace(req.Subtitle)
	}
	if req.Description != "" {
		updatedLoc.Description = strings.TrimSpace(req.Description)
		updatedLoc.VisualSeedPrompt = updatedLoc.Description
	}
	if req.EnvironmentType != "" {
		updatedLoc.EnvironmentType = strings.TrimSpace(req.EnvironmentType)
	}
	if req.SecurityLevel != "" {
		updatedLoc.SecurityLevel = strings.TrimSpace(req.SecurityLevel)
	}
	if req.TrafficLevel != "" {
		updatedLoc.TrafficLevel = strings.TrimSpace(req.TrafficLevel)
	}
	if req.MapIcon != "" {
		updatedLoc.MapIcon = strings.TrimSpace(req.MapIcon)
	}

	// Check if future states exist -> append-only tenancy if needed, else direct mutable update
	futureStates, _ := d.timelineRepo.ListEntityStatesAfter(ctx, worldID, domain.EntityTypeLocation, loc.ID, starTs)
	if len(futureStates) > 0 {
		effST := domain.StarTimeFromTimestamp(starTs)
		_, _ = d.timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
			WorldID:        worldID,
			EntityType:     domain.EntityTypeLocationTenancy,
			EntityID:       loc.ID,
			TargetStatus:   domain.EntityStatusActive,
			StatePayload: map[string]any{
				"name":             updatedLoc.Name,
				"canonical_name":   updatedLoc.CanonicalName,
				"translations":     updatedLoc.Translations,
				"environment_type": updatedLoc.EnvironmentType,
				"map_icon":         updatedLoc.MapIcon,
				"description":      updatedLoc.Description,
			},
			SummaryEN:              fallbackStr(updatedLoc.Description, updatedLoc.Name),
			SummaryOriginal:        fallbackStr(updatedLoc.Description, updatedLoc.Name),
			SourceLocale:           fallbackStr(req.Locale, "zh-TW"),
			EffectiveStarTime:      &effST,
			EffectiveStarTimestamp: starTs,
			CausalCharacterID:      charID,
		})
	} else if cmRepo, ok := d.repo.(repository.CreationManagementRepository); ok {
		if saved, uErr := cmRepo.UpdateLocationMutable(ctx, updatedLoc); uErr == nil && saved != nil {
			updatedLoc = *saved
		}
	}

	// Refresh live room snapshots currently at this location
	d.mu.Lock()
	for k, sessionRC := range d.rooms {
		if sessionRC.Scene.LocationID == loc.ID {
			sessionRC.Scene.Location = updatedLoc.Name
			sessionRC.Scene.LocationSubtitle = updatedLoc.Subtitle
			sessionRC.Scene.LocationTranslations = updatedLoc.Translations
			sessionRC.Scene.MapIcon = updatedLoc.MapIcon
			sessionRC.Scene.LocationSummary = updatedLoc.Description
			d.rooms[k] = sessionRC
		}
	}
	d.mu.Unlock()

	// Immediately schedule new location_visuals render (even at the same starTs)
	d.scheduleCreatorLocationVisualRegen(ctx, rc, updatedLoc, starTs, wp)

	if rc.Scene.LocationID == loc.ID {
		rc.Scene.Location = updatedLoc.Name
		rc.Scene.LocationSubtitle = updatedLoc.Subtitle
		rc.Scene.LocationTranslations = updatedLoc.Translations
		rc.Scene.MapIcon = updatedLoc.MapIcon
		sceneCopy := rc.Scene
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:            "scene.updated",
			RoomID:          roomID,
			CharacterID:     charID,
			Scene:           &sceneCopy,
			NPCs:            d.ProjectSidebarNPCs(ctx, rc, starTs),
			LocationHistory: append([]string(nil), rc.LocationHistory...),
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		})
	}

	return d.GetLocationDetailForViewer(ctx, worldID, loc.ID, req.UserSub, starTs, fallbackStr(req.Locale, "zh-TW"))
}

func (d *SceneDirector) scheduleCreatorLocationVisualRegen(ctx context.Context, rc domain.RoomContext, loc domain.Location, effTs int64, wp *domain.WorldPack) {
	d.mu.RLock()
	gen := d.avatarGen
	up := d.uploader
	enabled := d.locationVisualsEnabled
	d.mu.RUnlock()
	if !enabled || gen == nil || up == nil || d.timelineRepo == nil {
		return
	}
	effST := domain.StarTimeFromTimestamp(effTs)
	snap := rc.Scene
	snap.LocationID = loc.ID
	snap.Location = loc.Name
	d.enqueueAvatarJob(avatarJob{
		Kind:                   "location_visual",
		RoomID:                 rc.RoomID,
		WorldID:                fallbackStr(loc.WorldID, domain.DefaultWorldID),
		Location:               loc,
		LocationStatus:         fallbackStr(loc.DefaultStatus, domain.EntityStatusIntact),
		SceneSnapshot:          snap,
		EffectiveStarTime:      effST,
		EffectiveStarTimestamp: effTs,
	})
	_ = ctx
	_ = wp
}

// ResolveCreationPrompt completes a paused turn after the player confirms/binds/cancels
// the prompted NPC and/or Scene creation modal(s).
func (d *SceneDirector) ResolveCreationPrompt(
	ctx context.Context,
	roomID string,
	res domain.CreationPromptResolution,
) ([]domain.Message, error) {
	charID := strings.TrimSpace(res.CharacterID)
	d.mu.RLock()
	if peek, exists := d.pendingCreations[res.PendingID]; exists && charID == "" {
		charID = peek.CharacterID
	}
	d.mu.RUnlock()

	ctx, _, releaseTurn, ok := d.tryAcquireTurn(ctx, roomID, charID)
	if !ok {
		return nil, ErrTurnInProgress
	}
	defer releaseTurn()

	d.mu.Lock()
	pending, ok := d.pendingCreations[res.PendingID]
	if ok {
		delete(d.pendingCreations, res.PendingID)
	}
	d.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("pending creation confirmation %q not found", res.PendingID)
	}

	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", pending.CharacterID)
	rc.CharacterID = strings.TrimSpace(pending.CharacterID)
	wp := d.resolveWorldPack(ctx, rc.WorldID)
	cal := calendarForSceneWithWorld(rc.Scene, wp)
	speaker := pending.Speaker
	worldID := fallbackStr(rc.WorldID, wp.ID)

	// 1. Resolve Scene FIRST so any newly created NPCs bind to the final destination scene!
	sceneChanged := false
	includeNarrator := pending.IncludeNarrator
	triggerReason := pending.TriggerReason
	if pending.Confirmation.SceneDraft != nil && res.SceneAction != nil {
		sDraft := pending.Confirmation.SceneDraft
		sAct := res.SceneAction
		switch strings.ToLower(strings.TrimSpace(sAct.Action)) {
		case "create", "create_default":
			locName := fallbackStr(strings.TrimSpace(sAct.LocationName), sDraft.LocationName)
			sub := strings.TrimSpace(sAct.Subtitle)
			desc := fallbackStr(strings.TrimSpace(sAct.Description), sDraft.Description)
			env := fallbackStr(strings.TrimSpace(sAct.EnvironmentType), sDraft.EnvironmentType)
			scale := fallbackStr(strings.TrimSpace(sAct.ScaleTier), sDraft.ScaleTier)
			macroT := fallbackStr(strings.TrimSpace(sAct.MacroTerrain), sDraft.MacroTerrain)
			sec := fallbackStr(strings.TrimSpace(sAct.SecurityLevel), sDraft.SecurityLevel)
			traf := fallbackStr(strings.TrimSpace(sAct.TrafficLevel), sDraft.TrafficLevel)
			if sAct.Action == "create_default" {
				locName = sDraft.LocationName
				sub = sDraft.Subtitle
				desc = sDraft.Description
				env = sDraft.EnvironmentType
				scale = sDraft.ScaleTier
				macroT = sDraft.MacroTerrain
				sec = sDraft.SecurityLevel
				traf = sDraft.TrafficLevel
			}
			moveNow := sDraft.MoveImmediately
			if sAct.MoveImmediately != nil {
				moveNow = *sAct.MoveImmediately
			}
			createdLoc, _, cErr := d.CreateConfirmedLocation(ctx, ManualSceneCreationRequest{
				WorldID:           worldID,
				RoomID:            roomID,
				CharacterID:       pending.CharacterID,
				UserSub:           pending.UserSub,
				LocationName:      locName,
				Subtitle:          sub,
				EnvironmentType:   env,
				ScaleTier:         scale,
				MacroTerrain:      macroT,
				SecurityLevel:     sec,
				TrafficLevel:      traf,
				Description:       desc,
				MoveImmediately:   domain.BoolPtr(moveNow),
				IndependentCoords: sAct.IndependentCoords,
				Locale:            pending.SourceLocale,
				StarTimestamp:     rc.Scene.StarTimestamp,
			})
			if cErr == nil && createdLoc != nil && moveNow {
				rc = d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, pending.CharacterID)
				rc.CharacterID = strings.TrimSpace(pending.CharacterID)
				sceneChanged = true
				includeNarrator = true
				triggerReason = "前往" + createdLoc.Name
			}
		case "bind_existing":
			if sAct.ExistingLocID != "" {
				if cmRepo, okCM := d.repo.(repository.CreationManagementRepository); okCM {
					aliasToAdd := fallbackStr(strings.TrimSpace(sAct.AliasToAdd), sDraft.LocationName)
					_, _ = cmRepo.AddLocationAliases(ctx, worldID, sAct.ExistingLocID, []string{aliasToAdd})
				}
				if destLoc, lErr := d.timelineRepo.GetLocationByID(ctx, worldID, sAct.ExistingLocID); lErr == nil && destLoc != nil {
					d.moveRoomToResolvedLocation(ctx, &rc, pending.CharacterID, destLoc, wp)
					sceneChanged = true
					includeNarrator = true
					triggerReason = "前往" + destLoc.Name
				}
			}
		default: // "stay"
			if !sDraft.FromExplicitMove {
				d.markPromptTermDismissed(roomID, pending.CharacterID, sDraft.LocationName)
			}
		}
	}

	// 1.5 If no new scene creation/binding happened, but DetectedDelta transitions to an EXISTING
	// destination location, move into that destination BEFORE spawning Step 2 NPCs there.
	if !sceneChanged && pending.DetectedDelta != nil && pending.DetectedDelta.IsTransition && strings.TrimSpace(pending.DetectedDelta.Location) != "" {
		destName := strings.TrimSpace(pending.DetectedDelta.Location)
		if !LocationsMatch(rc.Scene.Location, destName) {
			if existingDest := d.resolveExistingLocationOnly(ctx, worldID, "", destName, rc.Scene.StarTimestamp); existingDest != nil {
				d.moveRoomToResolvedLocation(ctx, &rc, pending.CharacterID, existingDest, wp)
				rc = d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, pending.CharacterID)
				rc.CharacterID = strings.TrimSpace(pending.CharacterID)
				sceneChanged = true
				includeNarrator = true
				triggerReason = fallbackStr(pending.DetectedDelta.Reason, "前往"+existingDest.Name)
			}
		}
	}

	// 2. Resolve NPCs in target scene
	var newlySpawned []domain.NPC
	boundNPCIDs := make(map[string]bool)
	boundNPCNotes := make([]string, 0, 2)
	coopResolvedMap := make(map[string]domain.NPC)
	cancelledCoopNames := make(map[string]bool)
	actionByDraft := make(map[string]domain.NPCCreationAction, len(res.NPCActions))
	for _, a := range res.NPCActions {
		if a.DraftID != "" {
			actionByDraft[a.DraftID] = a
		}
	}
	for idx, nDraft := range pending.Confirmation.NPCDrafts {
		act, found := actionByDraft[nDraft.DraftID]
		if !found && idx < len(res.NPCActions) {
			act = res.NPCActions[idx]
		}
		switch strings.ToLower(strings.TrimSpace(act.Action)) {
		case "create":
			joinFocus := nDraft.JoinFocus
			if act.JoinFocus != nil {
				joinFocus = *act.JoinFocus
			}
			known := nDraft.KnownByPlayer
			if act.KnownByPlayer != nil {
				known = *act.KnownByPlayer
			}
			var matchedSpec *SpawnedNPCSpec
			if pending.DetectedDelta != nil {
				for si := range pending.DetectedDelta.SpawnedNPCs {
					cand := &pending.DetectedDelta.SpawnedNPCs[si]
					if strings.EqualFold(cand.Name, nDraft.AppearanceCallout) ||
						(nDraft.Name != "" && strings.EqualFold(cand.Name, nDraft.Name)) {
						matchedSpec = cand
						break
					}
				}
			}
			createReq := ManualNPCCreationRequest{
				WorldID:                   worldID,
				RoomID:                    roomID,
				CharacterID:               pending.CharacterID,
				UserSub:                   pending.UserSub,
				EntityKind:                fallbackStr(strings.TrimSpace(act.EntityKind), nDraft.EntityKind),
				Race:                      fallbackStr(strings.TrimSpace(act.Race), nDraft.Race),
				Gender:                    fallbackStr(strings.TrimSpace(act.Gender), nDraft.Gender),
				BodyType:                  fallbackStr(strings.TrimSpace(act.BodyType), nDraft.BodyType),
				SizeTier:                  fallbackStr(strings.TrimSpace(act.SizeTier), nDraft.SizeTier),
				Name:                      fallbackStr(strings.TrimSpace(act.Name), nDraft.Name),
				AppearanceCallout:         nDraft.AppearanceCallout,
				KnownByPlayer:             known,
				Mobility:                  fallbackStr(strings.TrimSpace(act.Mobility), nDraft.Mobility),
				InitialAcquaintanceStatus: fallbackStr(strings.TrimSpace(act.InitialAcquaintanceStatus), nDraft.InitialAcquaintanceStatus),
				Description:               fallbackStr(strings.TrimSpace(act.Description), nDraft.Description),
				JoinFocus:                 domain.BoolPtr(joinFocus),
				Locale:                    pending.SourceLocale,
				StarTimestamp:             rc.Scene.StarTimestamp,
			}
			if matchedSpec != nil {
				createReq.RPGClass = matchedSpec.RPGClass
				createReq.PersonaPrompt = matchedSpec.PersonaPrompt
				createReq.SpeakingStyle = matchedSpec.SpeakingStyle
				createReq.InitialAffinity = matchedSpec.InitialAffinity
				createReq.InitialRelationshipFact = matchedSpec.InitialRelationshipFact
				createReq.InitialNPCRelations = append([]domain.InitialNPCRelationSeed(nil), matchedSpec.InitialNPCRelations...)
			}
			createdNPC, cErr := d.CreateConfirmedNPC(ctx, createReq)
			if cErr == nil && createdNPC != nil {
				newlySpawned = append(newlySpawned, *createdNPC)
				if nDraft.CoopSegmentSpeaker != "" {
					coopResolvedMap[strings.ToLower(nDraft.CoopSegmentSpeaker)] = *createdNPC
				}
			}
		case "bind_existing":
			if act.ExistingNPCID != "" {
				boundNPCIDs[act.ExistingNPCID] = true
				aliasToAdd := fallbackStr(strings.TrimSpace(act.AliasToAdd), fallbackStr(nDraft.AppearanceCallout, nDraft.Name))
				if cmRepo, okCM := d.repo.(repository.CreationManagementRepository); okCM && aliasToAdd != "" {
					_, _ = cmRepo.AddNPCAliases(ctx, worldID, act.ExistingNPCID, []string{aliasToAdd})
				}
				// Always sync against latest room copy so earlier CreateConfirmedNPC edits are preserved
				// and bind_existing changes are never wiped by EngageNPC or subsequent reload.
				rc = d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, pending.CharacterID)
				rc.CharacterID = strings.TrimSpace(pending.CharacterID)
				foundInRoom := false
				for i := range rc.NPCs {
					if rc.NPCs[i].ID == act.ExistingNPCID {
						foundInRoom = true
						if aliasToAdd != "" {
							rc.NPCs[i].Aliases = mergeUniqueStrings(rc.NPCs[i].Aliases, []string{aliasToAdd})
						}
						rc.NPCs[i].IsActive = true
						rc.NPCs[i].IsEngaged = true
						rc.NPCs[i].NeglectRounds = 0
						rc.NPCs[i].EngagedOrder = nextNPCEngagedOrder()
						if strings.TrimSpace(rc.NPCs[i].Location) == "" || rc.NPCs[i].Location != rc.Scene.Location {
							rc.NPCs[i].Location = rc.Scene.Location
						}
						if nDraft.CoopSegmentSpeaker != "" {
							coopResolvedMap[strings.ToLower(nDraft.CoopSegmentSpeaker)] = rc.NPCs[i]
						}
						boundNPCNotes = append(boundNPCNotes, fmt.Sprintf("The player explicitly selected and is directly addressing existing NPC %s (%s) via alias %q in this turn; prioritize %s to respond.", rc.NPCs[i].Name, rc.NPCs[i].ID, aliasToAdd, rc.NPCs[i].Name))
						break
					}
				}
				if !foundInRoom {
					var loaded *domain.NPC
					if cmRepo, okCM := d.repo.(repository.CreationManagementRepository); okCM {
						loaded, _ = cmRepo.GetNPCByID(ctx, worldID, act.ExistingNPCID)
					}
					if loaded != nil {
						cp := loaded.Clone()
						if aliasToAdd != "" {
							cp.Aliases = mergeUniqueStrings(cp.Aliases, []string{aliasToAdd})
						}
						cp.IsActive = true
						cp.IsEngaged = true
						cp.NeglectRounds = 0
						cp.EngagedOrder = nextNPCEngagedOrder()
						cp.Location = rc.Scene.Location
						cp.DepartedStarTimestamp = 0
						cp.DepartedFromLocation = ""
						cp.DepartedToLocation = ""
						rc.NPCs = append(rc.NPCs, cp)
						if nDraft.CoopSegmentSpeaker != "" {
							coopResolvedMap[strings.ToLower(nDraft.CoopSegmentSpeaker)] = cp
						}
						boundNPCNotes = append(boundNPCNotes, fmt.Sprintf("The player explicitly selected and is directly addressing existing NPC %s (%s) via alias %q in this turn; prioritize %s to respond.", cp.Name, cp.ID, aliasToAdd, cp.Name))
					}
				}
				d.mu.Lock()
				d.rooms[roomSessionKey(roomID, pending.CharacterID)] = rc.Clone()
				d.mu.Unlock()
				d.persistRoomContext(ctx, rc.Clone(), nil)
			}
		default: // "cancel"
			if nDraft.CoopSegmentSpeaker != "" {
				cancelledCoopNames[strings.ToLower(nDraft.CoopSegmentSpeaker)] = true
			} else {
				d.markPromptTermDismissed(roomID, pending.CharacterID, fallbackStr(nDraft.AppearanceCallout, nDraft.Name))
			}
		}
	}

	// Reload room context after any confirmed scene/NPC mutations
	rc = d.GetOrDefaultRoomForWorldAndCharacter(roomID, worldID, pending.CharacterID)
	rc.CharacterID = strings.TrimSpace(pending.CharacterID)

	// 3. Apply non-spawn, non-new-location parts of DetectedDelta (weather, atmosphere, departures, companions, engagement)
	var respondingNames []string
	if pending.DetectedDelta != nil {
		cleanDelta := *pending.DetectedDelta
		cleanDelta.SpawnedNPCs = nil
		if cleanDelta.Location != "" && d.resolveExistingLocationOnly(ctx, worldID, "", cleanDelta.Location, rc.Scene.StarTimestamp) == nil {
			cleanDelta.Location = ""
			if cleanDelta.Weather == "" && cleanDelta.TimeOfDay == "" && cleanDelta.Atmosphere == "" {
				cleanDelta.IsTransition = false
			}
		}
		worldNPCs := d.listWorldNPCsForScene(ctx, worldID)
		scChanged, _, _ := ApplySceneTransitionToRoomWithWorldAndRoster(&rc, &cleanDelta, pending.EffectiveStoryContent, rc.Scene.StarTimestamp, cal, !pending.TimeUpdated, worldNPCs, wp)
		if scChanged {
			sceneChanged = true
		}
		respondingNames = cleanDelta.RespondingNPCNames

		// If the LLM explicitly marked no engaged/responding NPCs for this round, keep newly confirmed
		// passive NPCs unengaged unless the user explicitly checked JoinFocus when different from draft.
		if cleanDelta.EngagedNPCNames != nil && len(cleanDelta.EngagedNPCNames) == 0 && len(cleanDelta.RespondingNPCNames) == 0 && len(newlySpawned) > 0 {
			newMap := make(map[string]bool, len(newlySpawned))
			for _, sp := range newlySpawned {
				if !sp.IsEngaged {
					newMap[sp.ID] = true
				}
			}
			for i := range rc.NPCs {
				if newMap[rc.NPCs[i].ID] {
					rc.NPCs[i].IsEngaged = false
				}
			}
		}
	}
	if sceneChanged {
		d.mu.Lock()
		d.lastAutoTransition[roomID] = time.Now()
		d.mu.Unlock()
	}

	// 4. Persist deferred segments if user messages weren't saved yet
	if !pending.UserMsgsSaved {
		segsToSave := pending.ParsedComposite.StorySegments
		if len(segsToSave) == 0 && strings.TrimSpace(pending.EffectiveStoryContent) != "" {
			segsToSave = []domain.ComposerSegment{{Kind: SegmentKindMe, Content: pending.EffectiveStoryContent}}
		}
		for i := range segsToSave {
			seg := &segsToSave[i]
			if seg.Kind == SegmentKindNPC && seg.SpeakerID == "" {
				if resolved, okRes := coopResolvedMap[strings.ToLower(strings.TrimSpace(seg.SpeakerName))]; okRes {
					seg.SpeakerID = resolved.ID
					seg.SpeakerName = resolved.Name
				} else if cancelledCoopNames[strings.ToLower(strings.TrimSpace(seg.SpeakerName))] {
					// Cancelled NPC creation: record as scene narration/dialogue without creating any NPC entity
					seg.Kind = SegmentKindNarrator
					seg.Content = fmt.Sprintf("%s：%s", seg.SpeakerName, seg.Content)
				}
			}
		}
		pending.ParsedComposite.StorySegments = segsToSave
		if err := d.saveCompositeUserSegmentsAndBroadcast(ctx, &rc, speaker, pending.SenderID, pending.SenderName, pending.SourceLocale, pending.CanonicalContent, pending.ParsedComposite, pending.TimeUpdated, cal, wp); err != nil {
			return nil, err
		}
	}

	d.mu.Lock()
	d.rooms[roomSessionKey(roomID, pending.CharacterID)] = rc.Clone()
	d.mu.Unlock()
	d.persistRoomContextInPlace(ctx, &rc, nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           roomID,
		CharacterID:      pending.CharacterID,
		Scene:            &sceneCopy,
		NPCs:             d.ProjectSidebarNPCs(ctx, rc, sceneCopy.StarTimestamp),
		LocationHistory:  append([]string(nil), rc.LocationHistory...),
		TransitionReason: triggerReason,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	})

	extraNotes := append([]string(nil), boundNPCNotes...)
	if len(newlySpawned) > 0 {
		includeNarrator = true
	}
	newlyEngagedMap := make(map[string]bool, len(newlySpawned)+len(boundNPCIDs))
	for _, sp := range newlySpawned {
		for _, rn := range rc.NPCs {
			if rn.ID == sp.ID && rn.IsEngaged {
				newlyEngagedMap[rn.ID] = true
				break
			}
		}
	}
	for id := range boundNPCIDs {
		for _, rn := range rc.NPCs {
			if rn.ID == id && rn.IsEngaged {
				newlyEngagedMap[rn.ID] = true
				break
			}
		}
	}
	var fastPlan *ChoreographyPlan
	if pending.ParsedComposite.ForceSilent || ShouldAutoSilenceComposite(rc, pending.ParsedComposite, wp) {
		fastPlan = buildNoReplyChoreographyPlan(rc)
		includeNarrator = false
	}
	roundCtx := WithTurnTargetLocale(ctx, pending.SourceLocale)
	if len(pending.ParsedComposite.GMDirectives) > 0 || len(extraNotes) > 0 {
		roundCtx = WithTurnGuidance(roundCtx, TurnGuidance{
			GMDirectives: pending.ParsedComposite.GMDirectives,
			ExtraNotes:   extraNotes,
		})
	}
	_ = sceneChanged
	_ = utf8.RuneCountInString("")
	return d.runRoundWithChoreography(roundCtx, rc, includeNarrator, triggerReason, speaker, newlyEngagedMap, pending.EffectiveStoryContent, pending.CanonicalContent, respondingNames, fastPlan, nil, pending.TimeUpdated)
}

func (d *SceneDirector) FilterNPCsCanEditForUser(ctx context.Context, worldID string, npcs []domain.NPC, userSub string) []domain.NPC {
	if len(npcs) == 0 {
		return npcs
	}
	cleanSub := strings.TrimSpace(userSub)
	out := make([]domain.NPC, len(npcs))
	copy(out, npcs)
	cmRepo, okCM := d.repo.(repository.CreationManagementRepository)
	for i := range out {
		out[i].CanEdit = false
		if cleanSub == "" || !okCM || cmRepo == nil {
			continue
		}
		if dbNPC, err := cmRepo.GetNPCByID(ctx, fallbackStr(worldID, domain.DefaultWorldID), out[i].ID); err == nil && dbNPC != nil {
			if dbNPC.CreatedByUserSub != "" && dbNPC.CreatedByUserSub == cleanSub {
				out[i].CanEdit = true
			}
		}
	}
	return out
}

func mergeUniqueStrings(base, extra []string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
	var out []string
	for _, list := range [][]string{base, extra} {
		for _, item := range list {
			clean := strings.TrimSpace(item)
			if clean == "" {
				continue
			}
			key := strings.ToLower(clean)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, clean)
		}
	}
	return out
}

func inferMapIconFromName(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(low, "酒館") || strings.Contains(low, "旅店") || strings.Contains(low, "tavern") || strings.Contains(low, "inn"):
		return "🍺"
	case strings.Contains(low, "鍛") || strings.Contains(low, "鐵匠") || strings.Contains(low, "smith"):
		return "⚒️"
	case strings.Contains(low, "森") || strings.Contains(low, "林") || strings.Contains(low, "forest") || strings.Contains(low, "wood"):
		return "🌲"
	case strings.Contains(low, "山") || strings.Contains(low, "峰") || strings.Contains(low, "mountain") || strings.Contains(low, "peak"):
		return "⛰️"
	case strings.Contains(low, "海") || strings.Contains(low, "港") || strings.Contains(low, "碼頭") || strings.Contains(low, "harbor") || strings.Contains(low, "sea"):
		return "⚓"
	case strings.Contains(low, "湖") || strings.Contains(low, "泉") || strings.Contains(low, "河") || strings.Contains(low, "lake"):
		return "💧"
	case strings.Contains(low, "遺跡") || strings.Contains(low, "神殿") || strings.Contains(low, "教堂") || strings.Contains(low, "ruins") || strings.Contains(low, "temple"):
		return "🏛️"
	case strings.Contains(low, "城") || strings.Contains(low, "堡") || strings.Contains(low, "宮") || strings.Contains(low, "castle"):
		return "🏰"
	default:
		return "📍"
	}
}

func clampInt64(v, lo, hi int64) int64 {
	if hi < lo {
		return v
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// ListMacroRegionsForMap returns <= T macro region footprints for the world map overlay.
func (d *SceneDirector) ListMacroRegionsForMap(ctx context.Context, worldID string, asOfStarTs int64) []domain.MacroRegionFootprint {
	cmRepo, ok := d.repo.(repository.CreationManagementRepository)
	if !ok || cmRepo == nil {
		return nil
	}
	regs, err := cmRepo.ListMacroRegions(ctx, fallbackStr(worldID, domain.DefaultWorldID), asOfStarTs)
	if err != nil {
		return nil
	}
	var out []domain.MacroRegionFootprint
	for _, r := range regs {
		if r.MacroTerrain != "" && r.MaxX > r.MinX && r.MaxY > r.MinY {
			out = append(out, r)
		}
	}
	return out
}

// saveCompositeUserSegmentsAndBroadcast persists composite user/narrator/coop-NPC messages and broadcasts message.created.
func (d *SceneDirector) saveCompositeUserSegmentsAndBroadcast(
	ctx context.Context,
	rc *domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	senderID, senderName, srcLocale, canonicalContent string,
	parsedComposite CompositeTurnInput,
	timeUpdated bool,
	cal domain.CalendarConfig,
	wp *domain.WorldPack,
) error {
	sceneCopy := rc.Scene
	activeChapter := d.ResolveAndTrackChapter(ctx, *rc, speaker, false, wp)
	activeChapterID := ""
	if activeChapter != nil {
		activeChapterID = activeChapter.ID
	}
	var speakerAvatarURL string
	if rc.CharacterID != "" && d.avatarRepo != nil {
		if list, err := d.avatarRepo.ListActorAvatars(ctx, domain.ActorTypeCharacter, rc.CharacterID, sceneCopy.StarTimestamp); err == nil {
			speakerAvatarURL, _ = domain.ResolveAvatarAt(list, sceneCopy.StarTimestamp)
		}
	}
	var (
		savedMsgs      []domain.Message
		backfillMsgIDs []string
		lastUserMsg    *domain.Message
	)
	for _, seg := range parsedComposite.StorySegments {
		segOrig := strings.TrimSpace(seg.Content)
		if segOrig == "" {
			continue
		}
		storedContent := segOrig
		var segOrigPtr *string
		if srcLocale != domain.DefaultLocale {
			segOrigPtr = domain.StrPtr(segOrig)
			storedContent = ""
		}
		msgSenderType := domain.SenderUser
		msgEntryType := domain.EntryTypeDialogue
		msgBeatType := ""
		msgSenderID := senderID
		msgSenderName := senderName
		var msgAvatarPtr *string
		msgAvatarURL := speakerAvatarURL
		switch seg.Kind {
		case SegmentKindNarrator:
			msgSenderType = domain.SenderNarrator
			msgEntryType = domain.EntryTypeNarration
			msgBeatType = domain.BeatNarrator
			msgSenderID = "narrator"
			msgSenderName = "場景旁白"
			msgAvatarURL = ""
		case SegmentKindAction:
			msgSenderType = domain.SenderUser
			msgEntryType = domain.EntryTypeAction
			msgBeatType = domain.BeatActionOnly
		case SegmentKindNPC:
			msgSenderType = domain.SenderNPC
			msgEntryType = domain.EntryTypeDialogue
			msgBeatType = domain.BeatDialogue
			msgSenderID = fallbackStr(seg.SpeakerID, "npc-coop-"+strings.ToLower(domain.NewULID()))
			msgSenderName = fallbackStr(seg.SpeakerName, "旅人")
			var isCoopCreature bool
			for _, candidate := range rc.NPCs {
				if candidate.ID == msgSenderID && !candidate.CanSpeakDialogue() {
					isCoopCreature = true
					break
				}
			}
			if isCoopCreature || isWrappedActionLine(segOrig) {
				msgEntryType = domain.EntryTypeAction
				msgBeatType = domain.BeatActionOnly
				strippedOrig := StripWrappingAsterisks(segOrig)
				if isCoopCreature {
					strippedOrig = strings.TrimSpace(strings.Trim(strippedOrig, "「」\"'“”"))
					strippedOrig = StripWrappingAsterisks(strippedOrig)
				}
				if strippedOrig != "" {
					segOrig = strippedOrig
					if srcLocale != domain.DefaultLocale {
						segOrigPtr = domain.StrPtr(segOrig)
					} else {
						storedContent = segOrig
					}
				}
			}
			msgAvatarURL = d.resolveNPCAvatarAt(ctx, msgSenderID, sceneCopy.StarTimestamp)
		}
		if msgAvatarURL != "" {
			msgAvatarPtr = domain.StrPtr(msgAvatarURL)
		}
		msg := domain.Message{
			ID:              domain.NewULID(),
			WorldID:         wp.ID,
			RoomID:          rc.RoomID,
			ChapterID:       activeChapterID,
			SenderType:      msgSenderType,
			EntryType:       msgEntryType,
			BeatType:        msgBeatType,
			SenderID:        msgSenderID,
			SenderName:      domain.StrPtr(msgSenderName),
			CharacterID:     rc.CharacterID,
			SourceLocale:    srcLocale,
			Content:         storedContent,
			OriginalContent: segOrigPtr,
			SenderAvatarURL: msgAvatarPtr,
			SceneSnapshot:   &sceneCopy,
			StarTimestamp:   sceneCopy.StarTimestamp,
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		}
		if err := d.repo.SaveMessage(ctx, msg); err != nil {
			return err
		}
		savedMsgs = append(savedMsgs, msg)
		backfillMsgIDs = append(backfillMsgIDs, msg.ID)
		if msgSenderType == domain.SenderUser {
			cp := msg
			lastUserMsg = &cp
		}
		d.recordMessageParticipants(ctx, msg, *rc, speaker, false)
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, rc.RoomID)
		}
		_ = d.broker.Publish(ctx, rc.RoomID, domain.WSEvent{
			Type:             "message.created",
			RoomID:           rc.RoomID,
			MessageID:        msg.ID,
			SenderType:       msg.SenderType,
			EntryType:        msg.EntryType,
			BeatType:         msg.BeatType,
			SenderID:         msg.SenderID,
			SenderName:       msgSenderName,
			SenderAvatarURL:  msgAvatarURL,
			CharacterID:      rc.CharacterID,
			SourceLocale:     srcLocale,
			Content:          storedContent,
			CanonicalContent: storedContent,
			OriginalContent:  segOrig,
			Scene:            &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        msg.CreatedAt,
		})
	}
	if len(backfillMsgIDs) > 0 {
		d.EnsureMessageBackfillAsync(rc.RoomID, backfillMsgIDs, srcLocale, d.otherActiveRoomLocales(ctx, rc.RoomID, srcLocale))
	}
	if len(savedMsgs) > 0 {
		_, _ = d.incrementConversationTickWithWorld(ctx, rc, speaker, cal, timeUpdated, wp)
		targetForExtract := savedMsgs[len(savedMsgs)-1]
		if lastUserMsg != nil {
			targetForExtract = *lastUserMsg
		}
		targetForExtract.Content = canonicalContent
		d.scheduleBackgroundExtraction(ctx, *rc, targetForExtract, speaker)
	}
	_ = json.Marshal
	return nil
}
