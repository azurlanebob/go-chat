package director

import (
	"context"
	"fmt"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
)

type turnGuidanceCtxKey struct{}

// TurnGuidance carries private /gm directives and co-written segment notes for the current round.
type TurnGuidance struct {
	GMDirectives []string
	ExtraNotes   []string
}

func WithTurnGuidance(ctx context.Context, g TurnGuidance) context.Context {
	return context.WithValue(ctx, turnGuidanceCtxKey{}, g)
}

func turnGuidanceFromContext(ctx context.Context) TurnGuidance {
	if ctx == nil {
		return TurnGuidance{}
	}
	if g, ok := ctx.Value(turnGuidanceCtxKey{}).(TurnGuidance); ok {
		return g
	}
	return TurnGuidance{}
}

const (
	SegmentKindMe       = "me"
	SegmentKindAction   = "action"
	SegmentKindNarrator = "narrator"
	SegmentKindNPC      = "npc"
	SegmentKindGM       = "gm"
)

// CompositeTurnInput is the normalized representation of a single composite player submission,
// separating public story segments from private /gm director guidance and /silent flags.
type CompositeTurnInput struct {
	StorySegments     []domain.ComposerSegment
	GMDirectives      []string
	ForceSilent       bool
	HasCoopNPC        bool
	HasNarrator       bool
	CombinedStoryText string
}

// ParseCompositeUserInput normalizes either structured frontend segments or plain-text prefixed
// multi-line input into ordered story segments, /gm directives, and /silent state.
func ParseCompositeUserInput(
	content string,
	segments []domain.ComposerSegment,
	silentMode bool,
	publicSenderName string,
	activeNPCs []domain.NPC,
) CompositeTurnInput {
	out := CompositeTurnInput{
		ForceSilent: silentMode,
	}

	rawSegs := segments
	if len(rawSegs) == 0 {
		rawSegs = parseCompositeLines(content, publicSenderName, activeNPCs)
	}

	var combined []string
	for _, seg := range rawSegs {
		kind := strings.ToLower(strings.TrimSpace(seg.Kind))
		text := strings.TrimSpace(seg.Content)
		if text == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(text), "/silent") {
			rest := strings.TrimSpace(text[len("/silent"):])
			out.ForceSilent = true
			text = rest
			if text == "" {
				continue
			}
		}

		switch kind {
		case SegmentKindGM:
			out.GMDirectives = append(out.GMDirectives, text)
		case SegmentKindNarrator:
			out.HasNarrator = true
			out.StorySegments = append(out.StorySegments, domain.ComposerSegment{
				Kind:    SegmentKindNarrator,
				Content: text,
			})
			combined = append(combined, "[Narrator]: "+text)
		case SegmentKindNPC:
			spID, spName := resolveCoopNPCSpeaker(seg.SpeakerID, seg.SpeakerName, activeNPCs)
			if spName == "" {
				spName = "旅人"
			}
			out.HasCoopNPC = true
			out.StorySegments = append(out.StorySegments, domain.ComposerSegment{
				Kind:        SegmentKindNPC,
				SpeakerID:   spID,
				SpeakerName: spName,
				Content:     text,
			})
			combined = append(combined, fmt.Sprintf("[%s]: %s", spName, text))
		case SegmentKindAction:
			cleanAction := strings.TrimSpace(strings.Trim(text, "*"))
			if cleanAction == "" {
				cleanAction = text
			}
			out.StorySegments = append(out.StorySegments, domain.ComposerSegment{
				Kind:    SegmentKindAction,
				Content: cleanAction,
			})
			combined = append(combined, fmt.Sprintf("[%s *action*]: %s", fallbackStr(publicSenderName, "旅人"), cleanAction))
		default:
			if isWrappedActionLine(text) {
				cleanAction := strings.TrimSpace(strings.Trim(text, "*"))
				out.StorySegments = append(out.StorySegments, domain.ComposerSegment{
					Kind:    SegmentKindAction,
					Content: cleanAction,
				})
				combined = append(combined, fmt.Sprintf("[%s *action*]: %s", fallbackStr(publicSenderName, "旅人"), cleanAction))
			} else {
				out.StorySegments = append(out.StorySegments, domain.ComposerSegment{
					Kind:    SegmentKindMe,
					Content: text,
				})
				combined = append(combined, fmt.Sprintf("[%s]: %s", fallbackStr(publicSenderName, "旅人"), text))
			}
		}
	}

	out.CombinedStoryText = strings.Join(combined, "\n")
	return out
}

func parseCompositeLines(content, publicSenderName string, activeNPCs []domain.NPC) []domain.ComposerSegment {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var out []domain.ComposerSegment
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if seg, ok := parseSingleCompositeLine(line, publicSenderName, activeNPCs); ok {
			out = append(out, seg)
		}
	}
	return out
}

func parseSingleCompositeLine(line, publicSenderName string, activeNPCs []domain.NPC) (domain.ComposerSegment, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return domain.ComposerSegment{}, false
	}
	lower := strings.ToLower(trimmed)

	switch {
	case lower == "/silent":
		return domain.ComposerSegment{Kind: SegmentKindMe, Content: "/silent"}, true
	case strings.HasPrefix(lower, "/silent "):
		rest := strings.TrimSpace(trimmed[len("/silent "):])
		sub, ok := parseSingleCompositeLine(rest, publicSenderName, activeNPCs)
		if !ok {
			return domain.ComposerSegment{Kind: SegmentKindMe, Content: "/silent"}, true
		}
		sub.Content = "/silent " + sub.Content
		return sub, true
	case strings.HasPrefix(lower, "/gm "):
		return domain.ComposerSegment{Kind: SegmentKindGM, Content: strings.TrimSpace(trimmed[4:])}, true
	case strings.HasPrefix(lower, "/導演 "):
		return domain.ComposerSegment{Kind: SegmentKindGM, Content: strings.TrimSpace(trimmed[len("/導演 "):])}, true
	case strings.HasPrefix(lower, "/narrator "):
		return domain.ComposerSegment{Kind: SegmentKindNarrator, Content: strings.TrimSpace(trimmed[len("/narrator "):])}, true
	case strings.HasPrefix(lower, "/旁白 "):
		return domain.ComposerSegment{Kind: SegmentKindNarrator, Content: strings.TrimSpace(trimmed[len("/旁白 "):])}, true
	case strings.HasPrefix(lower, "/action "):
		return domain.ComposerSegment{Kind: SegmentKindAction, Content: strings.TrimSpace(trimmed[len("/action "):])}, true
	case strings.HasPrefix(lower, "/me "):
		return domain.ComposerSegment{Kind: SegmentKindMe, Content: strings.TrimSpace(trimmed[len("/me "):])}, true
	}

	if prefix, body, hasColon := splitSpeakerPrefix(trimmed); hasColon {
		pLower := strings.ToLower(prefix)
		switch pLower {
		case "旁白", "故事旁白", "narrator", "【旁白】":
			return domain.ComposerSegment{Kind: SegmentKindNarrator, Content: body}, true
		case "我", "me", strings.ToLower(strings.TrimSpace(publicSenderName)):
			return domain.ComposerSegment{Kind: SegmentKindMe, Content: body}, true
		case "gm", "導演":
			return domain.ComposerSegment{Kind: SegmentKindGM, Content: body}, true
		default:
			spID, spName := resolveCoopNPCSpeaker("", prefix, activeNPCs)
			return domain.ComposerSegment{
				Kind:        SegmentKindNPC,
				SpeakerID:   spID,
				SpeakerName: spName,
				Content:     body,
			}, true
		}
	}

	if isWrappedActionLine(trimmed) {
		return domain.ComposerSegment{
			Kind:    SegmentKindAction,
			Content: strings.TrimSpace(strings.Trim(trimmed, "*")),
		}, true
	}

	return domain.ComposerSegment{Kind: SegmentKindMe, Content: trimmed}, true
}

func splitSpeakerPrefix(line string) (prefix, body string, ok bool) {
	colonIdx := -1
	colonLen := 0
	for _, sep := range []string{"：", ":"} {
		if idx := strings.Index(line, sep); idx > 0 {
			if colonIdx == -1 || idx < colonIdx {
				colonIdx = idx
				colonLen = len(sep)
			}
		}
	}
	if colonIdx <= 0 {
		return "", "", false
	}
	rawPrefix := strings.TrimSpace(line[:colonIdx])
	rawBody := strings.TrimSpace(line[colonIdx+colonLen:])
	if rawPrefix == "" || rawBody == "" {
		return "", "", false
	}
	runes := []rune(rawPrefix)
	if len(runes) > 20 || strings.ContainsAny(rawPrefix, "。，,!?！？\n/\"") {
		return "", "", false
	}
	// Avoid misinterpreting timestamps like 18:30
	allDigits := true
	for _, r := range runes {
		if r < '0' || r > '9' {
			allDigits = false
			break
		}
	}
	if allDigits {
		return "", "", false
	}
	return rawPrefix, rawBody, true
}

func resolveCoopNPCSpeaker(speakerID, speakerName string, activeNPCs []domain.NPC) (string, string) {
	cleanID := strings.TrimSpace(speakerID)
	cleanName := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(speakerName), "@"))
	if cleanID != "" {
		for _, npc := range activeNPCs {
			if npc.ID == cleanID {
				return npc.ID, npc.Name
			}
		}
	}
	if cleanName != "" {
		// Pass 1: exact match across displayed/numbered Name, CanonicalName, and known aliases
		// so numbered callouts like "@港邊市集的女子 2" never falsely match "#1" via substring checks.
		for _, npc := range activeNPCs {
			if strings.EqualFold(strings.TrimSpace(npc.Name), cleanName) ||
				strings.EqualFold(strings.TrimSpace(npc.CanonicalName), cleanName) {
				return npc.ID, npc.Name
			}
			for _, alias := range npc.AllNames() {
				if strings.EqualFold(strings.TrimSpace(alias), cleanName) {
					return npc.ID, npc.Name
				}
			}
		}
		// Pass 2: fuzzy/partial alias fallback only if no exact match exists.
		for _, npc := range activeNPCs {
			if isNPCAliasInList(npc, []string{cleanName}) {
				return npc.ID, npc.Name
			}
		}
	}
	return cleanID, cleanName
}

func isWrappedActionLine(text string) bool {
	trimmed := strings.TrimSpace(text)
	return len(trimmed) >= 3 && strings.HasPrefix(trimmed, "*") && strings.HasSuffix(trimmed, "*")
}

// ShouldAutoSilenceComposite determines whether a composite multi-segment or co-op turn
// already resolved its own interaction cleanly and should avoid an unwanted AI interruption.
func ShouldAutoSilenceComposite(rc domain.RoomContext, parsed CompositeTurnInput, wp *domain.WorldPack) bool {
	if parsed.ForceSilent {
		return true
	}
	if len(parsed.StorySegments) == 0 {
		return true
	}
	if !parsed.HasCoopNPC && !(parsed.HasNarrator && len(parsed.StorySegments) > 1) {
		return false
	}
	if len(parsed.GMDirectives) > 0 {
		return false
	}

	combined := parsed.CombinedStoryText
	if hasCommotionOrCombatCue(combined) || looksLikeAssetOrWorldAction(combined) {
		return false
	}

	pack := resolveWorldPackPtr(wp)
	voicedNPCIDs := make(map[string]bool)
	for _, seg := range parsed.StorySegments {
		if seg.Kind == SegmentKindNPC && seg.SpeakerID != "" {
			voicedNPCIDs[seg.SpeakerID] = true
		}
	}

	// If the player explicitly addressed or questioned an unvoiced active NPC, keep the round active!
	for _, npc := range rc.ActiveNPCs() {
		if !npc.CanRespondInRound() || voicedNPCIDs[npc.ID] {
			continue
		}
		for _, seg := range parsed.StorySegments {
			if seg.Kind == SegmentKindNPC {
				continue
			}
			if isNPCAddressedInMessageWithWorld(npc, seg.Content, &pack) {
				return false
			}
		}
	}

	// Check the trailing segment: if it ends with an open question, keep AI engaged unless purely rhetorical/concluded
	lastSeg := parsed.StorySegments[len(parsed.StorySegments)-1]
	lastLower := strings.ToLower(strings.TrimSpace(lastSeg.Content))
	if strings.Contains(lastLower, "?") || strings.Contains(lastLower, "？") {
		return false
	}
	for _, q := range []string{"嗎", "呢", "請問", "告訴我", "怎麼辦"} {
		if strings.Contains(lastLower, q) {
			return false
		}
	}

	// If player co-wrote an NPC speaking and followed up with a protagonist/narrator closing line (or vice versa),
	// or wrote a pure self-contained multi-line co-op scene with no unaddressed hooks, conclude quietly!
	return len(parsed.StorySegments) >= 2
}

func buildNoReplyChoreographyPlan(rc domain.RoomContext) *ChoreographyPlan {
	present := rc.ActiveNPCs()
	silent := make([]string, 0, len(present))
	for _, npc := range present {
		silent = append(silent, npc.ID)
	}
	return &ChoreographyPlan{
		IntentType:       IntentChat,
		RoundMode:        RoundModeNoReply,
		ElapsedBucket:    ElapsedInstant,
		AssetOp:          AssetOpNone,
		WorldOp:          WorldOpNone,
		NarratorOnly:     false,
		SpeakersDecided:  true,
		Beats:            nil,
		SilentObserveIDs: silent,
		DecisionSource:   "composite_auto_silence",
	}
}

func buildCoopNPCFromSegment(speakerName string, rc domain.RoomContext, wp *domain.WorldPack) domain.NPC {
	pack := resolveWorldPackPtr(wp)
	spec := buildHeuristicSpawnedNPCWithWorld(speakerName, rc.Scene.Location, &pack)
	npcID := "npc-dyn-" + strings.ToLower(domain.NewULID())
	seed := DerivePersonalitySeed(npcID)
	isCreature := spec.EntityKind == domain.NPCEntityKindCreature
	canSpeak := !isCreature
	var (
		prof            *domain.NPCPersonalityProfile
		anomalies       []domain.NPCAnomaly
		surface         string
		speakingStyle   string
		outwardDemeanor string
		innerMotivation string
	)
	if isCreature {
		speakingStyle = ""
		outwardDemeanor = fallbackStr(spec.OutwardDemeanor, "豎耳嗅聞、以肢體姿態與低鳴吠聲反應")
		innerMotivation = fallbackStr(spec.InnerMotivation, "guarded around unfamiliar scents; seeks safety or food")
		prof = &domain.NPCPersonalityProfile{
			Courage: 45, Suspicion: 50, Proactivity: 55, Altruism: 50, Extroversion: 40, Directness: 90,
			SuspicionLevel: 50, Warmth: 45, Curiosity: 60,
		}
	} else {
		prof, anomalies = RollNPCPersonality(&pack, spec.RPGClass+" "+speakerName, seed)
		surface = prof.SurfacePersona
		speakingStyle = fallbackStr(spec.SpeakingStyle, "自然符合角色性格")
		outwardDemeanor = strings.TrimSpace(spec.OutwardDemeanor)
		innerMotivation = fallbackStr(strings.TrimSpace(spec.InnerMotivation), spec.LifeGoal)
	}
	starTs := rc.Scene.StarTimestamp
	resolvedRace := fallbackStr(spec.Race, pack.DefaultRaceLabel())
	resolvedEntityKind := fallbackStr(spec.EntityKind, domain.NPCEntityKindSentient)
	resolvedGender, resolvedBodyType, resolvedSizeTier, charmProf := ResolveSpawnedNPCPhysicalAndCharm(
		spec, resolvedRace, resolvedEntityKind, spec.RPGClass, seed, &pack,
	)
	raceRec, _ := pack.FindRace(resolvedRace)
	adultH, adultW, baseAttrs := domain.RollAttributesAndPhysical(raceRec, resolvedEntityKind, spec.RPGClass, resolvedBodyType, npcID, nil)
	appProf, mutApp := domain.RollAppearanceProfile(raceRec, resolvedEntityKind, resolvedGender, resolvedBodyType, spec.AppearanceSummary, adultH, npcID, nil, nil)

	npc := domain.NPC{
		ID:                       npcID,
		WorldID:                  fallbackStr(rc.WorldID, pack.ID),
		Name:                     speakerName,
		Race:                     resolvedRace,
		Gender:                   resolvedGender,
		BodyType:                 resolvedBodyType,
		SizeTier:                 resolvedSizeTier,
		AdultHeightCM:            adultH,
		AdultWeightKG:            adultW,
		BaseAttributes:           &baseAttrs,
		AppearanceProfile:        &appProf,
		InitialMutableAppearance: &mutApp,
		EntityKind:               resolvedEntityKind,
		CanSpeak:             domain.BoolPtr(canSpeak),
		RPGClass:             spec.RPGClass,
		PersonaPrompt:        spec.PersonaPrompt,
		SpeakingStyle:        speakingStyle,
		OutwardDemeanor:      outwardDemeanor,
		InnerMotivation:      innerMotivation,
		LifeGoal:             spec.LifeGoal,
		SurfacePersona:       surface,
		Anomalies:            anomalies,
		Mobility:             domain.NPCMobilityTransient,
		ActiveTimeSlots:      inferTransientTimeSlots(rc.Scene.TimeOfDay, speakerName, spec.RPGClass, isCreature),
		HomeLocation:         rc.Scene.Location,
		AppearanceSummary:    spec.AppearanceSummary,
		VisualSeed:           DeriveVisualSeed(npcID),
		IsDynamic:            true,
		SpawnedRoomID:        rc.RoomID,
		Location:             rc.Scene.Location,
		IsActive:             true,
		IsEngaged:            true,
		Mood:                 "平靜",
		DiscoveredStarTimestamp: starTs,
		PersonalityProfile:   prof,
		CharmProfile:         charmProf,
	}
	if starTs > 0 {
		npc.ActiveUntilStarTimestamp = starTs + 18*60
	}
	AssignNPCAgeAndLifespan(&npc, 0, starTs, seed, &pack)
	for i := range npc.Anomalies {
		if strings.TrimSpace(npc.Anomalies[i].BackstoryEN) == "" {
			npc.Anomalies[i].BackstoryEN = BuildFallbackAnomalyBackstoryEN(npc, npc.Anomalies[i], &pack)
		}
	}
	npc.AppearanceSeedPrompt = BuildDefaultAppearanceSeedPromptWithWorld(npc, &pack)
	return npc
}

func (d *SceneDirector) resolveRecipientLabelForNPC(ctx context.Context, worldID, npcID, recipientCharID string, asOfStarTs int64, wp *domain.WorldPack) string {
	fallback := "another traveler"
	if wp != nil && strings.TrimSpace(wp.DefaultActorLabelEN) != "" {
		fallback = "a " + strings.ToLower(strings.TrimSpace(wp.DefaultActorLabelEN))
	}
	if recipientCharID == "" || d.knowledgeRepo == nil {
		return fallback
	}
	charCtx, err := d.knowledgeRepo.GetCharacterVisibility(ctx, recipientCharID)
	if err != nil || charCtx == nil {
		return fallback
	}
	if charCtx.Name != "" && charCtx.Name != "無名旅人" {
		facts, fErr := d.knowledgeRepo.ListNPCKnowledgeInWorld(ctx, worldID, npcID, recipientCharID, asOfStarTs)
		if fErr == nil {
			for _, f := range facts {
				if f.FactCategory == "identity" && strings.Contains(f.FactContent, charCtx.Name) {
					return charCtx.Name
				}
			}
		}
	}
	race := strings.TrimSpace(charCtx.VisibilityProfile.Race)
	if race != "" {
		return fmt.Sprintf("a %s traveler", race)
	}
	return fallback
}
