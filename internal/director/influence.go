package director

import (
	"fmt"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
)

const (
	ExposureCovered   = "covered"
	ExposureRefined   = "refined"
	ExposureRevealing = "revealing"
	ExposureExposed   = "exposed"

	CleanlinessTidy   = "tidy"
	CleanlinessUnkempt = "unkempt"

	SecurityHigh   = "high"
	SecurityMedium = "medium"
	SecurityLow    = "low"
)

// EffectiveInfluence represents the contextualized, read-only tri-axis impression profile (0..100).
// Numbers are strictly backend-only; players see only zero-jargon narrative impression labels.
type EffectiveInfluence struct {
	Allure                  int
	Presence                int
	Threat                  int
	ExposureLevel           string
	CleanlinessLevel        string
	OppositeSexBonusApplied bool
	AllureInteractionActive bool
	KnownPrestigiousTitle   bool
	KnownIntimidatingTitle  bool
	ContextNotes            []string
}

// PairwiseInfluenceAssessment captures the deterministic interaction state between a player
// character and a specific target NPC, respecting cognitive isolation and scene context.
type PairwiseInfluenceAssessment struct {
	Player                EffectiveInfluence
	NPC                   EffectiveInfluence
	ThreatDiff            int
	SecurityLevel         string
	Directness            int
	Extroversion          int
	Proactivity           int
	Altruism              int
	Suspicion             int
	Courage               int
	IsCreature            bool
	CoercionYieldLikely   bool
	IntimidationEffective bool
	HighSecurityBacklash  bool
	PromptDirectives      []string
}

// NormalizeBinaryGender maps localized gender strings into "male", "female", or "".
// Only binary male <-> female pairs qualify for opposite-sex allure attraction bonus.
func NormalizeBinaryGender(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	switch lower {
	case "男性", "男", "male", "man", "m":
		return "male"
	case "女性", "女", "female", "woman", "f":
		return "female"
	default:
		return ""
	}
}

// InferGenderFromText infers binary gender hints from NPC text/name when no explicit column is set.
func InferGenderFromText(text string) string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return ""
	}
	for _, kw := range []string{"老闆娘", "女精靈", "少女", "女子", "母親", "媽媽", "姐妹", "姊妹", "女戰士", "女劍士", "女僕", "女法師", "女性", "female", "woman", "girl", "lady", "mother", "mistress", "innkeeper · irene"} {
		if strings.Contains(lower, kw) {
			return "女性"
		}
	}
	for _, kw := range []string{"男精靈", "少年", "男子", "父親", "爸爸", "老伯", "大叔", "兄弟", "男戰士", "男劍士", "騎士團長", "男性", "male", "man", "boy", "gentleman", "father", "wandering blade · raine"} {
		if strings.Contains(lower, kw) {
			return "男性"
		}
	}
	return ""
}

// EvaluateAttireExposureAndCleanliness classifies visible attire exposure and cleanliness from public appearance notes.
func EvaluateAttireExposureAndCleanliness(notes, notesEN string, equipped []string) (exposure string, cleanliness string) {
	combined := strings.ToLower(strings.TrimSpace(notes + " " + notesEN + " " + strings.Join(equipped, " ")))
	cleanliness = CleanlinessTidy
	for _, kw := range []string{
		"血污", "血跡", "沾血", "泥濘", "襤褸", "破爛", "狼狽", "污穢", "灰頭土臉",
		"bloodstained", "bloodied", "muddy", "filthy", "tattered", "ragged", "unkempt", "grimy",
	} {
		if strings.Contains(combined, kw) {
			cleanliness = CleanlinessUnkempt
			break
		}
	}

	switch {
	case containsAnyTerm(combined, []string{"赤裸", "全裸", "裸體", "沒穿衣", "未著寸縷", "裸身", "naked", "nude", "unclothed", "bare-chested", "topless"}):
		exposure = ExposureExposed
	case containsAnyTerm(combined, []string{"清涼", "薄紗", "露肩", "露背", "露腰", "低胸", "緊身", "短裙", "高衩", "輕紗", "抹胸", "露腿", "性感", "revealing", "scantily", "low-cut", "sheer", "backless", "bare shoulder", "alluring"}):
		exposure = ExposureRevealing
	case containsAnyTerm(combined, []string{"華服", "禮服", "宮廷", "錦袍", "絲絨", "得體", "考究", "貴氣", "長袍", "法袍", "鎧甲", "重甲", "refined", "noble", "courtly", "ornate", "velvet", "silk", "plate armor"}):
		exposure = ExposureRefined
	default:
		exposure = ExposureCovered
	}
	return exposure, cleanliness
}

// SceneSecurityLevel classifies the active scene's security tier for threat-backlash evaluation.
func SceneSecurityLevel(scene domain.SceneSnapshot) string {
	combined := strings.ToLower(strings.TrimSpace(scene.Location + " " + scene.LocationSummary + " " + scene.Atmosphere))
	if containsAnyTerm(combined, []string{
		"王宮", "皇宮", "宮殿", "王都", "神殿", "聖殿", "教堂", "哨所", "衛兵", "兵營", "城堡", "酒館", "鎮", "廣場", "市集", "鐵匠",
		"palace", "royal", "temple", "cathedral", "guard", "garrison", "castle", "tavern", "town", "square", "market", "blacksmith",
	}) {
		return SecurityHigh
	}
	if containsAnyTerm(combined, []string{
		"暗巷", "貧民窟", "森林", "荒野", "廢墟", "洞窟", "匪", "戰場", "墓地", "沼澤", "道路",
		"alley", "slum", "forest", "wilderness", "ruins", "cave", "bandit", "battlefield", "graveyard", "swamp", "road",
	}) {
		return SecurityLow
	}
	return SecurityMedium
}

func isColdOrStormWeather(weather string) bool {
	lower := strings.ToLower(strings.TrimSpace(weather))
	return containsAnyTerm(lower, []string{
		"暴雪", "狂風暴雪", "大雪", "初雪", "暴風驟雨", "雷鳴暴雨", "傾盆大雨", "暴雨", "寒風",
		"blizzard", "heavy snow", "snow", "downpour", "thunderstorm", "squall", "freezing",
	})
}

func isWarmSocialLocation(loc string) bool {
	lower := strings.ToLower(strings.TrimSpace(loc))
	return containsAnyTerm(lower, []string{
		"酒館", "客棧", "旅店", "宴會", "舞會", "浴場", "tavern", "inn", "banquet", "bathhouse",
	})
}

func isSolemnOrGuardedLocation(loc string) bool {
	lower := strings.ToLower(strings.TrimSpace(loc))
	return containsAnyTerm(lower, []string{
		"神殿", "聖殿", "教堂", "王宮", "宮殿", "議事", "哨所", "兵營", "temple", "cathedral", "palace", "throne", "guard", "barracks",
	})
}

func sizeTierThreatModifier(tier string) int {
	switch domain.NormalizeSizeTier(tier) {
	case domain.SizeTierTiny:
		return -20
	case domain.SizeTierSmall:
		return -12
	case domain.SizeTierMedium:
		return 0
	case domain.SizeTierLarge:
		return 18
	case domain.SizeTierHuge:
		return 30
	case domain.SizeTierColossal:
		return 45
	default:
		return 0
	}
}

func bodyTypeThreatModifier(bodyType string) int {
	lower := strings.ToLower(strings.TrimSpace(bodyType))
	switch {
	case containsAnyTerm(lower, []string{"壯碩", "muscular"}):
		return 14
	case containsAnyTerm(lower, []string{"高大結實", "tall_sturdy", "tall & sturdy"}):
		return 10
	case containsAnyTerm(lower, []string{"修長", "slender"}):
		return 2
	case containsAnyTerm(lower, []string{"纖細", "slim"}):
		return -4
	case containsAnyTerm(lower, []string{"嬌小靈巧", "petite", "petite_agile"}):
		return -6
	default:
		return 0
	}
}

func bodyTypeAllureModifier(bodyType string) int {
	lower := strings.ToLower(strings.TrimSpace(bodyType))
	switch {
	case containsAnyTerm(lower, []string{"勻稱", "修長", "纖細", "well_proportioned", "slender", "slim"}):
		return 4
	default:
		return 0
	}
}

func appearanceTemplateAllureModifier(tpl, notes, notesEN string) int {
	combined := strings.ToLower(strings.TrimSpace(tpl + " " + notes + " " + notesEN))
	switch {
	case containsAnyTerm(combined, []string{"stunning", "出眾容貌", "絕美", "傾國", "驚豔", "過目難忘", "breathtaking", "striking beauty"}):
		return 18
	case containsAnyTerm(combined, []string{"noble_refined", "elegant", "貴氣", "考究", "清麗", "俊美", "美貌", "優雅", "graceful", "handsome", "beautiful", "refined"}):
		return 9
	case containsAnyTerm(combined, []string{"rugged_mercenary", "travel_worn", "粗獷", "風塵僕僕", "滄桑", "weathered"}):
		return -3
	default:
		return 0
	}
}

// ComputePlayerInfluenceForNPC deterministically computes the player's effective allure, presence, and threat
// as perceived by a specific NPC (or baseline if npc is nil), strictly enforcing cognitive isolation.
func ComputePlayerInfluenceForNPC(
	speaker *domain.PlayerCharacterContext,
	npc *domain.NPC,
	facts []domain.NPCKnowledgeFact,
	inv []domain.InventoryItem,
	scene domain.SceneSnapshot,
	wp *domain.WorldPack,
) EffectiveInfluence {
	if speaker == nil {
		return EffectiveInfluence{Allure: 50, Presence: 50, Threat: 45, ExposureLevel: ExposureCovered, CleanlinessLevel: CleanlinessTidy}
	}

	pack := resolveWorldPackPtr(wp)
	raceBaseAllure, raceBasePresence, raceBaseThreat := 50, 50, 45
	if r, ok := pack.FindRace(speaker.VisibilityProfile.Race); ok {
		if r.BaseAllure > 0 || r.IsCreature() {
			raceBaseAllure = r.BaseAllure
		}
		if r.BasePresence > 0 || r.IsCreature() {
			raceBasePresence = r.BasePresence
		}
		if r.BaseThreat > 0 || r.IsCreature() {
			raceBaseThreat = r.BaseThreat
		}
	}

	var equippedLabels []string
	for _, eq := range speaker.VisibilityProfile.VisibleEquipment.ActiveValues() {
		equippedLabels = append(equippedLabels, eq)
	}
	for _, it := range inv {
		if strings.EqualFold(it.ItemStatus, domain.ItemStatusEquipped) && it.Quantity > 0 {
			equippedLabels = append(equippedLabels, it.CanonicalName+" "+it.OriginalName)
		}
	}
	equipCombined := strings.ToLower(strings.Join(equippedLabels, " "))
	appearanceCombined := strings.ToLower(speaker.VisibilityProfile.AppearanceNotes + " " + speaker.VisibilityProfile.AppearanceNotesEN)

	exposure, cleanliness := EvaluateAttireExposureAndCleanliness(
		speaker.VisibilityProfile.AppearanceNotes,
		speaker.VisibilityProfile.AppearanceNotesEN,
		equippedLabels,
	)

	allure := raceBaseAllure +
		bodyTypeAllureModifier(speaker.VisibilityProfile.BodyType) +
		appearanceTemplateAllureModifier(speaker.VisibilityProfile.AppearanceTemplate, speaker.VisibilityProfile.AppearanceNotes, speaker.VisibilityProfile.AppearanceNotesEN)
	presence := raceBasePresence
	threat := raceBaseThreat + bodyTypeThreatModifier(speaker.VisibilityProfile.BodyType)

	// Visible equipment & attire modifiers (first-glance observable only)
	if containsAnyTerm(equipCombined+" "+appearanceCombined, []string{"華服", "禮服", "紋章", "聖徽", "王冠", "寶石", "絲綢", "錦袍", "noble", "emblem", "crest", "silk", "velvet", "fine cloak", "ornate"}) {
		presence += 14
		allure += 4
	}
	if containsAnyTerm(equipCombined+" "+appearanceCombined, []string{"重甲", "鎧甲", "鎖子甲", "戰斧", "長劍", "雙手劍", "戰錘", "大劍", "長槍", "鐵盾", "plate armor", "mail", "battleaxe", "longsword", "greatsword", "warhammer", "halberd", "shield"}) {
		threat += 16
		presence += 4
	} else if containsAnyTerm(equipCombined+" "+appearanceCombined, []string{"匕首", "短劍", "弓", "法杖", "鐵錘", "dagger", "shortsword", "bow", "staff", "hammer"}) {
		threat += 8
	}
	if containsAnyTerm(appearanceCombined, []string{"刀疤", "傷疤", "煞氣", "殺氣", "冰冷眼神", "scar", "scarred", "menacing", "grim", "fierce"}) {
		threat += 9
	}

	// Exposure & cleanliness base + SceneSnapshot contextual modifiers
	var contextNotes []string
	coldOutdoor := isColdOrStormWeather(scene.Weather) && !isWarmSocialLocation(scene.Location)
	warmSocial := isWarmSocialLocation(scene.Location)
	solemnGuarded := isSolemnOrGuardedLocation(scene.Location)

	switch exposure {
	case ExposureExposed:
		if coldOutdoor {
			allure -= 14
			presence -= 20
			contextNotes = append(contextNotes, "Exposure in freezing/stormy weather triggers shivering & disheveled discomfort; high-altruism NPCs may offer a cloak or warm shelter.")
		} else if warmSocial {
			allure += 18
			presence -= 10
			contextNotes = append(contextNotes, "Unclothed/revealing appearance draws intense attention in this warm social setting.")
		} else {
			allure += 12
			presence -= 12
		}
		if solemnGuarded {
			presence -= 15
			contextNotes = append(contextNotes, "Excessive exposure undermines formal decorum in this solemn/guarded place and may draw guard scrutiny.")
		}
	case ExposureRevealing:
		if coldOutdoor {
			allure -= 8
			presence -= 6
			contextNotes = append(contextNotes, "Scant attire in harsh cold/stormy weather causes visible shivering; considerate NPCs may offer warmth or a cloak.")
		} else if warmSocial {
			allure += 14
			contextNotes = append(contextNotes, "Revealing attire noticeably heightens sensuality in this warm social setting.")
		} else {
			allure += 10
		}
		if solemnGuarded {
			presence -= 10
			contextNotes = append(contextNotes, "Revealing attire slightly lowers formal decorum under solemn/guarded eyes.")
		}
	case ExposureRefined:
		allure += 5
		presence += 10
		if solemnGuarded {
			presence += 10
		}
	}

	if cleanliness == CleanlinessUnkempt {
		allure -= 10
		presence -= 8
		if containsAnyTerm(appearanceCombined, []string{"血污", "bloodstained", "bloodied"}) {
			threat += 6
		}
	}

	// Cognitive-isolated status/notoriety bonuses: ONLY from facts known by THIS NPC (non-suspected)
	knownPrestige := false
	knownThreat := false
	for _, f := range facts {
		if f.IsSuspected || strings.EqualFold(f.FactCategory, "suspicion") {
			continue
		}
		fl := strings.ToLower(f.FactContent)
		if containsAnyTerm(fl, []string{"貴族", "伯爵", "公爵", "男爵", "王子", "公主", "領主", "團長", "長老", "使者", "大商人", "noble", "lord", "lady", "duke", "count", "baron", "envoy", "elder", "master"}) {
			knownPrestige = true
		}
		if containsAnyTerm(fl, []string{"將軍", "統帥", "強盜", "盜賊團", "通緝", "懸賞", "殺手", "刺客", "屠龍", "傭兵團長", "惡名", "general", "commander", "bandit", "outlaw", "wanted", "assassin", "slayer", "notorious"}) {
			knownThreat = true
		}
	}
	if knownPrestige {
		presence += 18
	}
	if knownThreat {
		threat += 18
	}

	// Target NPC interaction rules: binary opposite-sex allure bonus & creature isolation
	oppositeSex := false
	allureActive := true
	if npc != nil {
		if !npc.CanSpeakDialogue() {
			allureActive = false
			oppositeSex = false
		} else {
			pg := NormalizeBinaryGender(speaker.VisibilityProfile.Gender)
			ng := NormalizeBinaryGender(fallbackStr(npc.Gender, InferGenderFromText(npc.Name+" "+npc.AppearanceSummary+" "+npc.PersonaPrompt)))
			if pg != "" && ng != "" && pg != ng {
				oppositeSex = true
				allure += 12
			}
		}
	}

	return EffectiveInfluence{
		Allure:                  domain.ClampScore0To100(allure),
		Presence:                domain.ClampScore0To100(presence),
		Threat:                  domain.ClampScore0To100(threat),
		ExposureLevel:           exposure,
		CleanlinessLevel:        cleanliness,
		OppositeSexBonusApplied: oppositeSex,
		AllureInteractionActive: allureActive,
		KnownPrestigiousTitle:   knownPrestige,
		KnownIntimidatingTitle:  knownThreat,
		ContextNotes:            contextNotes,
	}
}

// ComputeNPCInfluence deterministically computes an NPC or creature's effective tri-axis influence.
func ComputeNPCInfluence(npc domain.NPC, wp *domain.WorldPack, scene domain.SceneSnapshot) EffectiveInfluence {
	pack := resolveWorldPackPtr(wp)
	isCreature := !npc.CanSpeakDialogue()

	allure, presence, threat := 50, 50, 45
	if r, ok := pack.FindRace(npc.Race); ok {
		allure = r.BaseAllure
		presence = r.BasePresence
		threat = r.BaseThreat
	}
	if npc.CharmProfile != nil {
		allure = npc.CharmProfile.BaseAllure
		presence = npc.CharmProfile.BasePresence
		threat = npc.CharmProfile.BaseThreat
	} else {
		combined := strings.ToLower(npc.Name + " " + npc.RPGClass + " " + npc.AppearanceSummary + " " + npc.PersonaPrompt)
		if isCreature {
			allure = 0
			presence = 0
			threat += sizeTierThreatModifier(npc.SizeTier)
			if containsAnyTerm(combined, []string{"古龍", "巨龍", "ancient dragon", "elder dragon"}) {
				threat = 98
			} else if containsAnyTerm(combined, []string{"龍", "dragon"}) {
				if threat < 90 {
					threat = 90
				}
			} else if containsAnyTerm(combined, []string{"灰熊", "黑熊", "巨熊", "獅", "虎", "巨狼", "魔獸", "bear", "dire wolf", "monster"}) {
				if threat < 76 {
					threat = 76
				}
			}
		} else {
			threat += bodyTypeThreatModifier(npc.BodyType)
			if containsAnyTerm(combined, []string{"將軍", "騎士", "劍士", "守衛", "衛兵", "強盜", "盜賊", "傭兵", "general", "knight", "swordsman", "guard", "bandit", "mercenary"}) {
				threat += 16
			}
			if containsAnyTerm(combined, []string{"貴族", "領主", "團長", "法師", "店主", "老闆娘", "noble", "lord", "commander", "mage", "innkeeper"}) {
				presence += 10
			}
		}
	}

	if isCreature {
		allure = 0
		presence = 0
	} else if isSolemnOrGuardedLocation(scene.Location) {
		presence += 5
	}

	return EffectiveInfluence{
		Allure:   domain.ClampScore0To100(allure),
		Presence: domain.ClampScore0To100(presence),
		Threat:   domain.ClampScore0To100(threat),
	}
}

// EvaluatePairwiseInfluence produces deterministic behavioral guidance for Choreographer & Layer 3 Performer.
func EvaluatePairwiseInfluence(
	speaker *domain.PlayerCharacterContext,
	npc domain.NPC,
	facts []domain.NPCKnowledgeFact,
	rel *domain.NPCPlayerRelationship,
	inv []domain.InventoryItem,
	scene domain.SceneSnapshot,
	wp *domain.WorldPack,
) PairwiseInfluenceAssessment {
	playerInf := ComputePlayerInfluenceForNPC(speaker, &npc, facts, inv, scene, wp)
	npcInf := ComputeNPCInfluence(npc, wp, scene)
	isCreature := !npc.CanSpeakDialogue()

	courage, suspicion, proactivity, altruism, extroversion, directness := 50, 50, 50, 50, 50, 50
	if npc.PersonalityProfile != nil {
		cp := *npc.PersonalityProfile
		cp.NormalizeDimensions()
		courage = cp.Courage
		suspicion = cp.EffectiveSuspicion()
		proactivity = cp.Proactivity
		altruism = cp.Altruism
		extroversion = cp.Extroversion
		directness = cp.Directness
	}

	threatDiff := playerInf.Threat - npcInf.Threat
	sec := SceneSecurityLevel(scene)
	intimidationEffective := threatDiff >= 15 && courage < 65
	coercionYieldLikely := threatDiff >= 18 && courage < 55
	highSecBacklash := sec == SecurityHigh && (playerInf.Threat >= 65 || threatDiff >= 15)

	var directives []string
	if isCreature {
		if threatDiff >= 18 {
			directives = append(directives, fmt.Sprintf("Physical Threat Dominance (creature): traveler's armed/imposing presence clearly intimidates %s; show instinctual wariness, backing away, or submissive posture in third-person sensory action ONLY.", npc.DisplayCanonicalName()))
		} else if threatDiff <= -18 {
			directives = append(directives, fmt.Sprintf("Overwhelming Beast/Apex Threat: %s dwarfs/overwhelms the traveler physically; project heavy primal intimidation and territorial dominance in third-person sensory action ONLY.", npc.DisplayCanonicalName()))
		}
		directives = append(directives, "Strict Creature Boundary: skip all romantic/flirtatious/adult cues completely; pure external animal sensory observation only.")
		return PairwiseInfluenceAssessment{
			Player: playerInf, NPC: npcInf, ThreatDiff: threatDiff, SecurityLevel: sec,
			Courage: courage, Suspicion: suspicion, Proactivity: proactivity, Altruism: altruism, Extroversion: extroversion, Directness: directness,
			IsCreature: true, IntimidationEffective: intimidationEffective, PromptDirectives: directives,
		}
	}

	// Sentient adult interaction directives (zero affinity gate, personality-driven)
	for _, note := range playerInf.ContextNotes {
		directives = append(directives, note)
	}

	if playerInf.Allure >= 65 {
		sexHint := "general appeal"
		if playerInf.OppositeSexBonusApplied {
			sexHint = "opposite-sex physical/romantic attraction active"
		}
		switch {
		case suspicion >= 70:
			directives = append(directives, fmt.Sprintf("High Allure (%s) vs High Suspicion: admire outwardly only if polite, or keep guard up and suspect a honey-trap/manipulation inside internal_thought.", sexHint))
		case directness < 40 || extroversion <= 40:
			directives = append(directives, fmt.Sprintf("High Allure (%s) vs Restrained/Masked Personality (directness=%d, extroversion=%d): maintain composed, polite, or shy restraint in outward action/dialogue, while keeping attraction, flustered longing, or private desire strictly inside internal_thought.", sexHint, directness, extroversion))
		case directness >= 60 && extroversion >= 60:
			directives = append(directives, fmt.Sprintf("High Allure (%s) vs Direct/Extroverted Personality: respond warmly and boldly—natural flirting, leaning closer, or consenting adult/intimate physical contact is permitted without moralizing (while keeping full autonomy if declined).", sexHint))
		default:
			directives = append(directives, fmt.Sprintf("Notable Allure (%s): show subtle appreciative gaze, warmer tone, or helpful concessions driven by personality.", sexHint))
		}
	}

	if playerInf.Presence >= 65 {
		directives = append(directives, "High Presence/Bearing: treat the traveler with visible deference, respect, or commercial courtesy (merchants/guards/artisans especially value visible dignity and known standing).")
	}

	if threatDiff >= 15 {
		if courage >= 70 {
			directives = append(directives, fmt.Sprintf("Threat Challenge vs High Courage (%d): refuse to bow to intimidation; stand firm, stare back, or reach for a weapon outwardly while registering tension privately in internal_thought.", courage))
		} else {
			directives = append(directives, fmt.Sprintf("Strong Intimidation Advantage (courage=%d): show visible nervousness, hesitation, or stammering; if pressed/interrogated, masked defensiveness cracks more easily and the NPC is inclined to concede items (only if valid in Layer 1) or reveal true facts from Known Facts (NEVER fabricate unknown facts).", courage))
		}
	} else if threatDiff <= -15 {
		directives = append(directives, "NPC Threat Advantage: this NPC carries visibly greater combat/physical menace than the traveler and speaks from a position of strength.")
	}

	if highSecBacklash {
		directives = append(directives, "High-Security Area Guardrail: if the traveler overtly coerces, threatens, or extorts here, nearby guards/patrons react—NPC may defy/call guards and witness notoriety will persist.")
	}

	if rel != nil && rel.AcquaintanceStatus == domain.AcquaintanceHostile && rel.Affinity <= -40 {
		directives = append(directives, "Established Hostile/Nemesis History: interact with sharp hostility, cold tension, or combat readiness grounded in your prior conflict.")
	} else if rel != nil && (rel.AcquaintanceStatus == domain.AcquaintanceTrusted || rel.AcquaintanceStatus == domain.AcquaintanceFamiliar) && rel.Affinity >= 40 {
		directives = append(directives, "Established Close/Trusted Bond: speak with genuine personal familiarity, warmth, or protective care consistent with your shared history.")
	}

	return PairwiseInfluenceAssessment{
		Player:                playerInf,
		NPC:                   npcInf,
		ThreatDiff:            threatDiff,
		SecurityLevel:         sec,
		Directness:            directness,
		Extroversion:          extroversion,
		Proactivity:           proactivity,
		Altruism:              altruism,
		Suspicion:             suspicion,
		Courage:               courage,
		IsCreature:            false,
		CoercionYieldLikely:   coercionYieldLikely,
		IntimidationEffective: intimidationEffective,
		HighSecurityBacklash:  highSecBacklash,
		PromptDirectives:      directives,
	}
}

func containsAnyTerm(text string, terms []string) bool {
	for _, t := range terms {
		if t != "" && strings.Contains(text, t) {
			return true
		}
	}
	return false
}

// EvaluatePhysicalProvocationReaction returns an immediate physical/behavioral reaction directive
// grounded in the NPC's courage, threat differential, creature status, and scene security level.
func EvaluatePhysicalProvocationReaction(npc domain.NPC, assess PairwiseInfluenceAssessment) string {
	name := fallbackStr(npc.DisplayCanonicalName(), npc.Name)
	if !npc.CanSpeakDialogue() {
		if assess.Courage >= 55 || assess.ThreatDiff <= -10 || assess.NPC.Threat >= 60 {
			return fmt.Sprintf(
				"PHYSICAL PROVOCATION / IMMEDIATE ANIMAL REACTION (%s): %s was just struck, shoved, or physically provoked. React INSTANTLY in third-person sensory action (snarl, snap, lunge, swipe, or bare fangs defensively) instead of staying passive.",
				name, name,
			)
		}
		return fmt.Sprintf(
			"PHYSICAL PROVOCATION / IMMEDIATE ANIMAL REACTION (%s): %s was just struck or startled physically. Yelp, flinch sharply, tuck tail, or scramble back out of reach in third-person sensory action.",
			name, name,
		)
	}

	sec := assess.SecurityLevel
	switch {
	case assess.Courage >= 65 || assess.ThreatDiff <= -10:
		guardHint := ""
		if sec == SecurityHigh {
			guardHint = " Because this is a guarded public place, you may also call out for guards or warn them sharply."
		}
		return fmt.Sprintf(
			"PHYSICAL PROVOCATION / IMMEDIATE COUNTER-REACTION (%s, courage=%d, threat_diff=%d): The traveler just made unwanted physical contact or struck/provoked you. You MUST show an immediate physical counter-move in \"action\" (e.g., snap your hand up to catch their wrist before they pull away, shove them back, retaliate with a sharp strike/slap, or grip/draw your weapon in warning) paired with sharp confrontational words. FORBIDDEN: passively complaining only verbally without an immediate physical reaction.",
			name, assess.Courage, assess.ThreatDiff,
		) + guardHint
	case assess.Courage >= 35:
		guardHint := ""
		if sec == SecurityHigh {
			guardHint = " Call out to nearby patrons or guards if they press further."
		}
		return fmt.Sprintf(
			"PHYSICAL PROVOCATION / IMMEDIATE DEFENSIVE REACTION (%s, courage=%d): The traveler just struck, shoved, or physically provoked you. React physically in \"action\" immediately (flinch and slap/knock their hand away, step into a tense guard stance, or shove back defensively) before or while issuing a sharp warning—do NOT stay passive.",
			name, assess.Courage,
		) + guardHint
	default:
		helpHint := "scramble backward out of reach and shield yourself"
		if sec == SecurityHigh {
			helpHint = "flinch, scramble backward out of reach, and cry out for guards or nearby help"
		}
		return fmt.Sprintf(
			"PHYSICAL PROVOCATION / STARTLED EVASION (%s, courage=%d): The traveler just struck or physically intimidated you. Immediately %s in \"action\", showing visible shock or fear rather than standing still.",
			name, assess.Courage, helpHint,
		)
	}
}
