package domain

import (
	"fmt"
	"hash/fnv"
	"math"
	"strconv"
	"strings"
)

const (
	NaturalAttributeMax  = 120
	CreationAttributeMax = 95
	MaxAdultAgeYears     = 25
)

// CoreAttributes stores the 4 foundational character/NPC attributes (0-95 at creation, 0-120 natural max).
type CoreAttributes struct {
	Strength     int `json:"strength"`
	Constitution int `json:"constitution"`
	Agility      int `json:"agility"`
	Magic        int `json:"magic"`
}

// EffectiveAttributesResult holds the 3-layer Star-Calendar-resolved attribute breakdown.
type EffectiveAttributesResult struct {
	Effective           CoreAttributes `json:"effective"`
	Natural             CoreAttributes `json:"natural"`
	TrainingDeltas      CoreAttributes `json:"training_deltas"`
	ExternalBonuses     CoreAttributes `json:"external_bonuses"`
	ActiveExternalLabel []string       `json:"active_external_labels,omitempty"`
}

// FacialFeatures holds strictly immutable congenital facial structure traits.
type FacialFeatures struct {
	FaceShape    string `json:"face_shape,omitempty"`
	EyebrowShape string `json:"eyebrow_shape,omitempty"`
	EyeSize      string `json:"eye_size,omitempty"`
	EyeShape     string `json:"eye_shape,omitempty"`
	EyeColor     string `json:"eye_color,omitempty"`
	NoseShape    string `json:"nose_shape,omitempty"`
	LipShape     string `json:"lip_shape,omitempty"`
	ChinJawShape string `json:"chin_jaw_shape,omitempty"`
	EarShape     string `json:"ear_shape,omitempty"`
	InnateMarks  string `json:"innate_marks,omitempty"`
}

// BodyFeatures holds strictly immutable congenital body proportions and birthmarks.
type BodyFeatures struct {
	HeightTier     string `json:"height_tier,omitempty"`
	BodyBuild      string `json:"body_build,omitempty"`
	ShoulderWidth  string `json:"shoulder_width,omitempty"`
	ChestSize      string `json:"chest_size,omitempty"`
	WaistHipRatio  string `json:"waist_hip_ratio,omitempty"`
	LimbProportion string `json:"limb_proportion,omitempty"`
	TailStyle      string `json:"tail_style,omitempty"`
	Birthmarks     string `json:"birthmarks,omitempty"`
}

// CreatureFeatures holds immutable physical traits for non-sentient creatures.
type CreatureFeatures struct {
	CoatColor        string `json:"coat_color,omitempty"`
	FurLength        string `json:"fur_length,omitempty"`
	EarStyle         string `json:"ear_style,omitempty"`
	CreatureBuild    string `json:"creature_build,omitempty"`
	CreatureMarkings string `json:"creature_markings,omitempty"`
}

// AppearanceProfile stores strictly immutable congenital appearance details and skin tone hex.
type AppearanceProfile struct {
	SkinToneCode     string            `json:"skin_tone_code,omitempty"`
	SkinToneHex      string            `json:"skin_tone_hex,omitempty"`
	FacialFeatures   *FacialFeatures   `json:"facial_features,omitempty"`
	BodyFeatures     *BodyFeatures     `json:"body_features,omitempty"`
	CreatureFeatures *CreatureFeatures `json:"creature_features,omitempty"`
	CustomTraitsEN   []string          `json:"custom_traits_en,omitempty"`
}

// MutableAppearanceState stores <= T variable appearance traits (hair, facial hair, acquired scars/tattoos).
type MutableAppearanceState struct {
	HairColor             string   `json:"hair_color,omitempty"`
	HairLength            string   `json:"hair_length,omitempty"`
	HairTexture           string   `json:"hair_texture,omitempty"`
	FacialHair            string   `json:"facial_hair,omitempty"`
	Scars                 []string `json:"scars,omitempty"`
	Tattoos               []string `json:"tattoos,omitempty"`
	CustomMutableTraitsEN []string `json:"custom_mutable_traits_en,omitempty"`
	HeightOverrideCM      *int     `json:"height_override_cm,omitempty"`
}

// SkinToneSpec defines a canonical skin/scale tone code, hex color, and English visual prompt.
type SkinToneSpec struct {
	Code     string
	Hex      string
	PromptEN string
}

var skinToneCatalog = map[string]SkinToneSpec{
	"tone_01": {Code: "tone_01", Hex: "#F9E7DB", PromptEN: "porcelain ivory pale skin"},
	"tone_02": {Code: "tone_02", Hex: "#F0CCB6", PromptEN: "fair warm-ivory skin"},
	"tone_03": {Code: "tone_03", Hex: "#E4B292", PromptEN: "light peach-beige skin"},
	"tone_04": {Code: "tone_04", Hex: "#D29972", PromptEN: "light-medium warm natural skin"},
	"tone_05": {Code: "tone_05", Hex: "#BF7E51", PromptEN: "medium sun-kissed tan skin"},
	"tone_06": {Code: "tone_06", Hex: "#A3653D", PromptEN: "warm golden-bronze skin"},
	"tone_07": {Code: "tone_07", Hex: "#864D2C", PromptEN: "rich deep bronze skin"},
	"tone_08": {Code: "tone_08", Hex: "#6A3A20", PromptEN: "deep chestnut brown skin"},
	"tone_09": {Code: "tone_09", Hex: "#4E2918", PromptEN: "dark espresso brown skin"},
	"tone_10": {Code: "tone_10", Hex: "#331B11", PromptEN: "very deep ebony-brown skin"},
	// Orc tones
	"orc_pale_sage":   {Code: "orc_pale_sage", Hex: "#9BA88D", PromptEN: "pale sage-green orc skin"},
	"orc_olive_green": {Code: "orc_olive_green", Hex: "#6F8059", PromptEN: "olive-green orc skin"},
	"orc_moss_bronze": {Code: "orc_moss_bronze", Hex: "#5B6342", PromptEN: "moss-bronze orc skin"},
	"orc_ash_grey":    {Code: "orc_ash_grey", Hex: "#6E7370", PromptEN: "war-ash grey orc skin"},
	"orc_dark_iron":   {Code: "orc_dark_iron", Hex: "#474D44", PromptEN: "dark iron-green orc skin"},
	// Dragonborn scale tones
	"scale_ivory":    {Code: "scale_ivory", Hex: "#D9D2C5", PromptEN: "ivory-white reptilian dragon scales"},
	"scale_bronze":   {Code: "scale_bronze", Hex: "#8C583A", PromptEN: "burnished bronze reptilian dragon scales"},
	"scale_crimson":  {Code: "scale_crimson", Hex: "#7A2E2A", PromptEN: "deep crimson reptilian dragon scales"},
	"scale_emerald":  {Code: "scale_emerald", Hex: "#2F5947", PromptEN: "emerald-green reptilian dragon scales"},
	"scale_obsidian": {Code: "scale_obsidian", Hex: "#2D3036", PromptEN: "obsidian-black reptilian dragon scales"},
	// Star-Cantor Kin tone
	"astral_pale": {Code: "astral_pale", Hex: "#EFEBF5", PromptEN: "moonlit cool-pale skin"},
}

// LookupSkinTone resolves a skin tone code to its hex and English prompt.
func LookupSkinTone(code string) (SkinToneSpec, bool) {
	spec, ok := skinToneCatalog[strings.ToLower(strings.TrimSpace(code))]
	return spec, ok
}

// AdultAgeForLifespan computes physiological maturity age: min(25, max(1, round(lifespan * 0.20))).
func AdultAgeForLifespan(naturalLifespanYears int) int {
	if naturalLifespanYears <= 0 {
		naturalLifespanYears = 100
	}
	adult := int(math.Round(float64(naturalLifespanYears) * 0.20))
	if adult < 1 {
		adult = 1
	}
	if adult > MaxAdultAgeYears {
		adult = MaxAdultAgeYears
	}
	return adult
}

// ComputePhysicalAtStarTime calculates age-scaled height (cm) and weight (kg) at asOfStarTs <= T.
func ComputePhysicalAtStarTime(
	adultHeightCM, adultWeightKG int,
	birthStarTs, asOfStarTs int64,
	naturalLifespanYears int,
	heightOverrideCM *int,
) (heightCM, weightKG int, growthProgress, ageYears float64) {
	adultAge := AdultAgeForLifespan(naturalLifespanYears)
	if asOfStarTs > birthStarTs && birthStarTs != 0 {
		ageYears = float64(asOfStarTs-birthStarTs) / float64(MinutesPerYear)
	} else if asOfStarTs > 0 && birthStarTs == 0 {
		ageYears = float64(adultAge)
	}
	if ageYears < 0 {
		ageYears = 0
	}
	p := ageYears / float64(adultAge)
	if p < 0 {
		p = 0
	}
	if p > 1 {
		p = 1
	}
	g := 2.0*p - p*p

	safeH := adultHeightCM
	if safeH < 30 {
		safeH = 170
	}
	safeW := adultWeightKG
	if safeW < 3 {
		safeW = 65
	}

	if heightOverrideCM != nil && *heightOverrideCM > 0 {
		heightCM = *heightOverrideCM
	} else {
		heightCM = int(math.Round(float64(safeH) * (0.28 + 0.72*g)))
	}
	if heightCM < 25 {
		heightCM = 25
	}

	weightKG = int(math.Round(float64(safeW) * (0.06 + 0.94*math.Pow(g, 1.8))))
	if weightKG < 2 {
		weightKG = 2
	}
	return heightCM, weightKG, p, ageYears
}

// AggregateEffectiveAttributes combines base attributes, <= T training deltas (±20% of base, clamped 0..120),
// and <= T external bonuses (allowing 121+ breakthroughs).
func AggregateEffectiveAttributes(
	base CoreAttributes,
	trainingStates []WorldEntityState,
	externalStates []WorldEntityState,
	asOfStarTs int64,
) EffectiveAttributesResult {
	var rawStr, rawCon, rawAgi, rawMag int
	for _, st := range trainingStates {
		if asOfStarTs > 0 && st.EffectiveStarTimestamp > asOfStarTs {
			continue
		}
		rawStr += payloadInt(st.StatePayload, "strength_delta", "strength")
		rawCon += payloadInt(st.StatePayload, "constitution_delta", "constitution")
		rawAgi += payloadInt(st.StatePayload, "agility_delta", "agility")
		rawMag += payloadInt(st.StatePayload, "magic_delta", "magic")
	}

	var extStr, extCon, extAgi, extMag int
	var labels []string
	seenLabel := make(map[string]bool)
	for _, st := range externalStates {
		if asOfStarTs > 0 && st.EffectiveStarTimestamp > asOfStarTs {
			continue
		}
		isPerm, _ := st.StatePayload["is_permanent"].(bool)
		endsAt := int64(payloadInt(st.StatePayload, "ends_at_star_timestamp"))
		if !isPerm && endsAt > 0 && asOfStarTs > endsAt {
			continue
		}
		ds := payloadInt(st.StatePayload, "strength_bonus", "strength")
		dc := payloadInt(st.StatePayload, "constitution_bonus", "constitution")
		da := payloadInt(st.StatePayload, "agility_bonus", "agility")
		dm := payloadInt(st.StatePayload, "magic_bonus", "magic")
		if ds != 0 || dc != 0 || da != 0 || dm != 0 {
			extStr += ds
			extCon += dc
			extAgi += da
			extMag += dm
			if lbl, _ := st.StatePayload["source_label"].(string); strings.TrimSpace(lbl) != "" {
				clean := strings.TrimSpace(lbl)
				if !seenLabel[clean] {
					seenLabel[clean] = true
					labels = append(labels, clean)
				}
			}
		}
	}

	clampStat := func(baseVal, rawDelta, extVal int) (natVal, clampedDelta, effVal int) {
		b := baseVal
		if b < 0 {
			b = 0
		}
		if b > CreationAttributeMax {
			b = CreationAttributeMax
		}
		bound := int(math.Round(float64(b) * 0.20))
		td := rawDelta
		if td > bound {
			td = bound
		}
		if td < -bound {
			td = -bound
		}
		nat := b + td
		if nat < 0 {
			nat = 0
		}
		if nat > NaturalAttributeMax {
			nat = NaturalAttributeMax
		}
		eff := nat + extVal
		if eff < 0 {
			eff = 0
		}
		return nat, td, eff
	}

	nStr, tdStr, eStr := clampStat(base.Strength, rawStr, extStr)
	nCon, tdCon, eCon := clampStat(base.Constitution, rawCon, extCon)
	nAgi, tdAgi, eAgi := clampStat(base.Agility, rawAgi, extAgi)
	nMag, tdMag, eMag := clampStat(base.Magic, rawMag, extMag)

	return EffectiveAttributesResult{
		Effective: CoreAttributes{Strength: eStr, Constitution: eCon, Agility: eAgi, Magic: eMag},
		Natural:   CoreAttributes{Strength: nStr, Constitution: nCon, Agility: nAgi, Magic: nMag},
		TrainingDeltas: CoreAttributes{
			Strength: tdStr, Constitution: tdCon, Agility: tdAgi, Magic: tdMag,
		},
		ExternalBonuses: CoreAttributes{
			Strength: extStr, Constitution: extCon, Agility: extAgi, Magic: extMag,
		},
		ActiveExternalLabel: labels,
	}
}

// RollAttributesAndPhysical deterministically rolls adult height/weight and 4 core attributes
// within the given WorldRace ranges (and optional creation hints).
func RollAttributesAndPhysical(
	race WorldRace,
	entityKind, rpgClass, bodyType, seedKey string,
	hints map[string]any,
) (adultHeightCM, adultWeightKG int, base CoreAttributes) {
	h := deterministicHash(seedKey)
	minH, maxH := normalizePair(race.HeightRangeCM, 155, 188, 30, 300)
	minW, maxW := normalizePair(race.WeightRangeKG, 48, 92, 2, 1000)

	hPct := float64(h%101) / 100.0
	wPct := float64((h/7)%101) / 100.0

	bt := strings.ToLower(strings.TrimSpace(bodyType))
	if strings.Contains(bt, "高大") || strings.Contains(bt, "修長") || strings.Contains(bt, "tall") {
		hPct = 0.65 + 0.35*hPct
	} else if strings.Contains(bt, "嬌小") || strings.Contains(bt, "petite") {
		hPct = 0.35 * hPct
	}
	if strings.Contains(bt, "壯碩") || strings.Contains(bt, "高大結實") || strings.Contains(bt, "muscular") || strings.Contains(bt, "heavy") {
		wPct = 0.65 + 0.35*wPct
	} else if strings.Contains(bt, "纖細") || strings.Contains(bt, "嬌小") || strings.Contains(bt, "slender") {
		wPct = 0.35 * wPct
	}

	adultHeightCM = int(math.Round(float64(minH) + float64(maxH-minH)*hPct))
	adultWeightKG = int(math.Round(float64(minW) + float64(maxW-minW)*wPct))

	rollStat := func(key string, salt uint32, bias float64) int {
		lo, hi := 35, 65
		if pair, ok := race.AttributeRanges[key]; ok {
			lo, hi = normalizePair(pair, 35, 65, 0, CreationAttributeMax)
		} else if entityKind == NPCEntityKindCreature {
			lo, hi = 25, 65
			if key == "magic" {
				lo, hi = 0, 15
			}
		}
		if hints != nil {
			if rawHint, ok := hints[key]; ok {
				bias += parseAttributeHintBias(rawHint)
			}
		}
		noise := float64(int((h/salt)%21)-10) / 100.0
		pct := 0.5 + bias + noise
		if pct < 0 {
			pct = 0
		}
		if pct > 1 {
			pct = 1
		}
		val := int(math.Round(float64(lo) + float64(hi-lo)*pct))
		if val < lo {
			val = lo
		}
		if val > hi {
			val = hi
		}
		if val > CreationAttributeMax {
			val = CreationAttributeMax
		}
		return val
	}

	var strBias, conBias, agiBias, magBias float64
	if strings.Contains(bt, "壯碩") || strings.Contains(bt, "高大結實") || strings.Contains(bt, "muscular") {
		strBias += 0.25
		conBias += 0.20
	}
	if strings.Contains(bt, "纖細") || strings.Contains(bt, "嬌小") || strings.Contains(bt, "slender") {
		agiBias += 0.25
		strBias -= 0.15
	}
	cls := strings.ToLower(rpgClass)
	if strings.Contains(cls, "劍") || strings.Contains(cls, "戰士") || strings.Contains(cls, "鐵匠") || strings.Contains(cls, "guard") || strings.Contains(cls, "sword") {
		strBias += 0.20
		conBias += 0.15
	}
	if strings.Contains(cls, "法師") || strings.Contains(cls, "星") || strings.Contains(cls, "mage") || strings.Contains(cls, "wizard") {
		magBias += 0.25
	}
	if strings.Contains(cls, "盜賊") || strings.Contains(cls, "遊俠") || strings.Contains(cls, "rogue") || strings.Contains(cls, "archer") {
		agiBias += 0.25
	}

	base = CoreAttributes{
		Strength:     rollStat("strength", 13, strBias),
		Constitution: rollStat("constitution", 17, conBias),
		Agility:      rollStat("agility", 23, agiBias),
		Magic:        rollStat("magic", 29, magBias),
	}
	return adultHeightCM, adultWeightKG, base
}

// RollAppearanceProfile builds immutable congenital AppearanceProfile and initial <= T MutableAppearanceState.
func RollAppearanceProfile(
	race WorldRace,
	entityKind, gender, bodyType, summaryText string,
	adultHeightCM int,
	seedKey string,
	rawApp *AppearanceProfile,
	rawMutable *MutableAppearanceState,
) (AppearanceProfile, MutableAppearanceState) {
	h := deterministicHash(seedKey)
	isCreature := entityKind == NPCEntityKindCreature || race.IsCreature()
	raceKey := strings.ToLower(strings.TrimSpace(race.Key))

	if isCreature {
		cf := &CreatureFeatures{
			CoatColor:        pickEnumOr("", []string{"brown", "black", "white", "grey", "tawny", "spotted"}, h, 3),
			FurLength:        pickEnumOr("", []string{"short_coat", "medium_coat", "thick_winter_coat"}, h, 5),
			EarStyle:         pickEnumOr("", []string{"upright_ears", "alert_ears", "folded_ears"}, h, 7),
			CreatureBuild:    pickEnumOr("", []string{"lean_agile", "sturdy_working", "muscular_predator"}, h, 11),
			CreatureMarkings: "none",
		}
		if rawApp != nil && rawApp.CreatureFeatures != nil {
			if s := strings.TrimSpace(rawApp.CreatureFeatures.CoatColor); s != "" {
				cf.CoatColor = s
			}
			if s := strings.TrimSpace(rawApp.CreatureFeatures.FurLength); s != "" {
				cf.FurLength = s
			}
			if s := strings.TrimSpace(rawApp.CreatureFeatures.EarStyle); s != "" {
				cf.EarStyle = s
			}
			if s := strings.TrimSpace(rawApp.CreatureFeatures.CreatureBuild); s != "" {
				cf.CreatureBuild = s
			}
			if s := strings.TrimSpace(rawApp.CreatureFeatures.CreatureMarkings); s != "" {
				cf.CreatureMarkings = s
			}
		}
		prof := AppearanceProfile{CreatureFeatures: cf}
		if rawApp != nil {
			prof.CustomTraitsEN = sanitizeTraitSlice(rawApp.CustomTraitsEN, 6)
		}
		mut := MutableAppearanceState{}
		if rawMutable != nil {
			mut.Scars = sanitizeTraitSlice(rawMutable.Scars, 4)
			mut.CustomMutableTraitsEN = sanitizeTraitSlice(rawMutable.CustomMutableTraitsEN, 4)
		}
		return prof, mut
	}

	allowedSkins := race.SkinToneRange
	if len(allowedSkins) == 0 {
		allowedSkins = []string{"tone_02", "tone_03", "tone_04", "tone_05", "tone_06"}
	}
	inferred := inferAppearanceCuesFromSummary(summaryText, gender, allowedSkins)
	skinCode := ""
	if rawApp != nil {
		skinCode = strings.TrimSpace(rawApp.SkinToneCode)
	}
	if _, ok := LookupSkinTone(skinCode); !ok && inferred.skinToneCode != "" {
		skinCode = inferred.skinToneCode
	}
	if _, ok := LookupSkinTone(skinCode); !ok {
		skinCode = allowedSkins[int(h)%len(allowedSkins)]
	}
	spec, ok := LookupSkinTone(skinCode)
	if !ok {
		spec = skinToneCatalog["tone_04"]
		skinCode = spec.Code
	}

	allowedEyes := race.AllowedEyeColors
	if len(allowedEyes) == 0 {
		allowedEyes = []string{"dark_brown", "amber", "hazel", "emerald_green", "ice_blue", "sapphire_blue", "steel_grey"}
	}
	defaultEar := "human_rounded"
	switch raceKey {
	case "elf":
		defaultEar = "elf_long_pointed"
	case "half_elf":
		defaultEar = "half_elf_soft_pointed"
	case "orc":
		defaultEar = "orc_notched_pointed"
	case "dwarf":
		defaultEar = "dwarf_broad"
	}

	var inFace FacialFeatures
	if rawApp != nil && rawApp.FacialFeatures != nil {
		inFace = *rawApp.FacialFeatures
	}
	defaultEyeShape := pickEnumOr("", []string{"almond", "round", "hooded", "upturned", "downturned"}, h, 3)
	if raceKey == "dragonborn" {
		defaultEyeShape = "slit_reptilian"
	}
	defaultInnate := "none"
	if raceKey == "star_cantor_kin" {
		defaultInnate = "faint_astral_mark"
	}
	facial := &FacialFeatures{
		FaceShape:    pickEnumOr(inFace.FaceShape, []string{"oval", "round", "square", "heart", "diamond", "long"}, h, 5),
		EyebrowShape: pickEnumOr(inFace.EyebrowShape, []string{"high_arched", "straight_thick", "soft_thin", "heavy_brow", "angled_sharp", "faint_sparse"}, h, 7),
		EyeSize:      pickEnumOr(inFace.EyeSize, []string{"large", "medium", "small_narrow"}, h, 11),
		EyeShape:     pickEnumOr(inFace.EyeShape, []string{"almond", "round", "hooded", "upturned", "downturned", "slit_reptilian"}, h, 13, defaultEyeShape),
		EyeColor:     pickEnumOr(inFace.EyeColor, allowedEyes, h, 17),
		NoseShape:    pickEnumOr(inFace.NoseShape, []string{"straight_refined", "aquiline", "button_small", "broad_flat", "crooked_broken"}, h, 19),
		LipShape:     pickEnumOr(inFace.LipShape, []string{"thin_firm", "balanced", "full_plump", "cupid_bow", "wide_mouth"}, h, 23),
		ChinJawShape: pickEnumOr(inFace.ChinJawShape, []string{"round_soft", "pointed_v", "square_cleft", "sharp_jaw", "heavy_protruding"}, h, 29),
		EarShape:     pickEnumOr(inFace.EarShape, []string{"human_rounded", "elf_long_pointed", "half_elf_soft_pointed", "orc_notched_pointed", "dwarf_broad"}, h, 31, defaultEar),
		InnateMarks:  pickEnumOr(inFace.InnateMarks, []string{"none", "freckles", "beauty_mark_eye", "beauty_mark_lip", "faint_astral_mark", "birthmark"}, h, 37, defaultInnate),
	}

	minH, maxH := normalizePair(race.HeightRangeCM, 155, 188, 30, 300)
	relH := float64(adultHeightCM-minH) / float64(maxInt(1, maxH-minH))
	heightTier := "average_height"
	switch {
	case relH < 0.20:
		heightTier = "petite_short"
	case relH < 0.40:
		heightTier = "below_average"
	case relH < 0.65:
		heightTier = "average_height"
	case relH < 0.85:
		heightTier = "tall"
	default:
		heightTier = "towering"
	}

	lowG := strings.ToLower(strings.TrimSpace(gender))
	isFemale := strings.Contains(gender, "女") || lowG == "female"
	isMale := strings.Contains(gender, "男") || lowG == "male"
	var inBody BodyFeatures
	if rawApp != nil && rawApp.BodyFeatures != nil {
		inBody = *rawApp.BodyFeatures
	}
	defaultBuild := "average_balanced"
	if strings.Contains(bodyType, "纖細") || strings.Contains(bodyType, "修長") {
		defaultBuild = "lean_lithe"
	} else if strings.Contains(bodyType, "高大結實") {
		defaultBuild = "toned_athletic"
	} else if strings.Contains(bodyType, "壯碩") {
		defaultBuild = "broad_muscular"
	} else if strings.Contains(bodyType, "嬌小") {
		defaultBuild = "fragile_thin"
	}
	chestOpts := []string{"neutral"}
	defaultChest := "neutral"
	if isFemale {
		chestOpts = []string{"flat", "small", "medium", "full", "voluptuous"}
		defaultChest = "medium"
	} else if isMale {
		chestOpts = []string{"narrow_lean", "average", "broad_defined", "barrel_chested"}
		defaultChest = "average"
	}
	defaultWaist := "straight_cylindrical"
	if isFemale {
		defaultWaist = "hourglass_defined"
	}
	if strings.TrimSpace(inBody.BodyBuild) == "" && inferred.bodyBuild != "" {
		inBody.BodyBuild = inferred.bodyBuild
	}
	if strings.TrimSpace(inBody.ChestSize) == "" && inferred.chestSize != "" {
		inBody.ChestSize = inferred.chestSize
	}
	body := &BodyFeatures{
		HeightTier:     heightTier,
		BodyBuild:      pickEnumOr(inBody.BodyBuild, []string{"fragile_thin", "lean_lithe", "average_balanced", "curvy_soft", "toned_athletic", "broad_muscular", "burly_heavy"}, h, 41, defaultBuild),
		ShoulderWidth:  pickEnumOr(inBody.ShoulderWidth, []string{"narrow", "average", "broad"}, h, 43),
		ChestSize:      pickEnumOr(inBody.ChestSize, chestOpts, h, 47, defaultChest),
		WaistHipRatio:  pickEnumOr(inBody.WaistHipRatio, []string{"straight_cylindrical", "hourglass_defined", "tapered_v", "thick_sturdy"}, h, 53, defaultWaist),
		LimbProportion: pickEnumOr(inBody.LimbProportion, []string{"long_slender", "balanced", "short_sturdy"}, h, 59),
		Birthmarks:     pickEnumOr(inBody.Birthmarks, []string{"none", "birthmark"}, h, 61, "none"),
	}
	if raceKey == "dragonborn" || strings.TrimSpace(inBody.TailStyle) != "" {
		ts := strings.TrimSpace(inBody.TailStyle)
		if ts == "" {
			ts = "scaled_dragon_tail"
		}
		body.TailStyle = ts
	}

	prof := AppearanceProfile{
		SkinToneCode:   skinCode,
		SkinToneHex:    spec.Hex,
		FacialFeatures: facial,
		BodyFeatures:   body,
	}
	if rawApp != nil {
		prof.CustomTraitsEN = sanitizeTraitSlice(rawApp.CustomTraitsEN, 6)
	}

	allowedHair := race.AllowedHairColors
	if len(allowedHair) == 0 {
		allowedHair = []string{"jet_black", "dark_brown", "chestnut", "auburn", "golden_blonde", "ash_blonde", "silver_white"}
	}
	defaultHairLen := "short"
	if isFemale {
		defaultHairLen = "shoulder"
	}
	defaultFacialHair := "clean_shaven"
	if raceKey == "dwarf" && isMale {
		defaultFacialHair = "full_beard"
	}
	var inMut MutableAppearanceState
	if rawMutable != nil {
		inMut = *rawMutable
	}
	if strings.TrimSpace(inMut.HairColor) == "" && inferred.hairColor != "" {
		inMut.HairColor = inferred.hairColor
	}
	if strings.TrimSpace(inMut.HairLength) == "" && inferred.hairLength != "" {
		inMut.HairLength = inferred.hairLength
	}
	if strings.TrimSpace(inMut.FacialHair) == "" && inferred.facialHair != "" {
		inMut.FacialHair = inferred.facialHair
	}
	mut := MutableAppearanceState{
		HairColor:             pickEnumOr(inMut.HairColor, allowedHair, h, 67),
		HairLength:            pickEnumOr(inMut.HairLength, []string{"bald", "buzz_short", "short", "shoulder", "long_waist"}, h, 71, defaultHairLen),
		HairTexture:           pickEnumOr(inMut.HairTexture, []string{"straight", "wavy", "curly", "coarse_braided"}, h, 73),
		FacialHair:            "clean_shaven",
		Scars:                 sanitizeTraitSlice(inMut.Scars, 5),
		Tattoos:               sanitizeTraitSlice(inMut.Tattoos, 5),
		CustomMutableTraitsEN: sanitizeTraitSlice(inMut.CustomMutableTraitsEN, 4),
	}
	if !isFemale {
		mut.FacialHair = pickEnumOr(inMut.FacialHair, []string{"clean_shaven", "stubble", "trimmed_goatee", "full_beard", "braided_beard"}, h, 79, defaultFacialHair)
	}
	return prof, mut
}

type inferredSummaryAppearance struct {
	skinToneCode string
	bodyBuild    string
	chestSize    string
	hairColor    string
	hairLength   string
	facialHair   string
}

func inferAppearanceCuesFromSummary(summaryText, gender string, allowedSkins []string) inferredSummaryAppearance {
	var out inferredSummaryAppearance
	text := strings.TrimSpace(summaryText)
	if text == "" {
		return out
	}
	low := strings.ToLower(text)
	hasAny := func(kws ...string) bool {
		for _, kw := range kws {
			if strings.Contains(text, kw) || strings.Contains(low, kw) {
				return true
			}
		}
		return false
	}
	pickSkin := func(preferred ...string) string {
		for _, p := range preferred {
			for _, a := range allowedSkins {
				if a == p {
					return p
				}
			}
		}
		for _, p := range preferred {
			if _, ok := LookupSkinTone(p); ok {
				return p
			}
		}
		return ""
	}

	// Skin tone
	switch {
	case hasAny("白人", "白皙", "蒼白", "雪白", "白皮膚", "porcelain", "pale skin", "fair skin", "white skin", "caucasian"):
		out.skinToneCode = pickSkin("tone_01", "tone_02")
	case hasAny("黑人", "黝黑", "深黑", "深棕膚", "dark skin", "ebony skin", "deep bronze skin"):
		out.skinToneCode = pickSkin("tone_07", "tone_08", "tone_06")
	case hasAny("小麥膚", "古銅膚", "古銅色", "tan skin", "olive skin", "sun-tanned"):
		out.skinToneCode = pickSkin("tone_04", "tone_05")
	}

	// Body build
	switch {
	case hasAny("粗壯", "魁梧", "虎背熊腰", "壯漢", "burly", "thick-set"):
		out.bodyBuild = "burly_heavy"
	case hasAny("壯碩", "健壯", "肌肉", "寬肩", "muscular", "broad-shouldered"):
		out.bodyBuild = "broad_muscular"
	case hasAny("纖細", "苗條", "瘦弱", "消瘦", "修長", "slender", "lean", "lithe"):
		out.bodyBuild = "lean_lithe"
	case hasAny("豐腴", "肉感", "圓潤", "豐滿身材", "curvy"):
		out.bodyBuild = "curvy_soft"
	}

	// Chest size (female adult cues; minors are still suppressed in BuildImmutableAppearanceTraitsEN)
	lowG := strings.ToLower(strings.TrimSpace(gender))
	isFemale := strings.Contains(gender, "女") || lowG == "female"
	isMale := strings.Contains(gender, "男") || lowG == "male"
	if isFemale {
		switch {
		case hasAny("巨大的乳房", "巨乳", "大胸", "豐滿", "傲人", "飽滿", "下垂", "voluptuous", "huge breast", "large breast", "huge bust", "large bust"):
			out.chestSize = "voluptuous"
		case hasAny("平胸", "貧乳", "flat chest"):
			out.chestSize = "flat"
		case hasAny("小胸", "嬌小胸"):
			out.chestSize = "small"
		}
	}

	// Hair color
	isElderly := hasAny("老頭", "老人", "老翁", "老婦", "老奶奶", "老爺爺", "年邁", "年老", "白髮蒼蒼", "elderly", "old man", "old woman")
	switch {
	case hasAny("金髮", "金色頭髮", "金色長髮", "金色短髮", "golden blonde", "blonde hair", "golden hair"):
		out.hairColor = "golden_blonde"
	case hasAny("銀髮", "白髮", "銀白髮", "灰白髮", "silver hair", "white hair", "grey hair", "gray hair"):
		out.hairColor = "silver_white"
	case hasAny("黑髮", "烏黑", "jet black hair", "black hair"):
		out.hairColor = "jet_black"
	case hasAny("紅髮", "赤髮", "crimson hair", "red hair"):
		out.hairColor = "crimson"
	case hasAny("綠髮", "翠綠髮", "emerald hair", "green hair"):
		out.hairColor = "emerald"
	case hasAny("栗髮", "栗色", "chestnut hair"):
		out.hairColor = "chestnut"
	case hasAny("棕髮", "褐髮", "棕色頭髮", "brown hair"):
		out.hairColor = "dark_brown"
	case isElderly:
		out.hairColor = "silver_white"
	}

	// Hair length
	switch {
	case hasAny("光頭", "禿頭", "bald"):
		out.hairLength = "bald"
	case hasAny("長髮", "長長的頭髮", "及腰", "long hair"):
		out.hairLength = "long_waist"
	case hasAny("短髮", "short hair"):
		out.hairLength = "short"
	case hasAny("及肩", "中長髮", "shoulder-length"):
		out.hairLength = "shoulder"
	}

	// Facial hair (male)
	if isMale {
		switch {
		case hasAny("大鬍子", "絡腮鬍", "長鬍", "白鬍", "full beard", "thick beard"):
			out.facialHair = "full_beard"
		case hasAny("山羊鬍", "goatee"):
			out.facialHair = "trimmed_goatee"
		case hasAny("鬍渣", "胡渣", "stubble"):
			out.facialHair = "stubble"
		}
	}
	return out
}

var (
	faceShapeENMap = map[string]string{
		"oval":    "oval balanced face",
		"round":   "soft round face",
		"square":  "strong square jawline face",
		"heart":   "heart-shaped face with tapered chin",
		"diamond": "sculpted diamond face with high cheekbones",
		"long":    "elongated narrow face",
	}
	eyebrowENMap = map[string]string{
		"high_arched":    "high arched eyebrows",
		"straight_thick": "straight thick eyebrows",
		"soft_thin":      "soft thin eyebrows",
		"heavy_brow":     "heavy prominent brow ridge, thick eyebrows",
		"angled_sharp":   "sharp angled eyebrows",
		"faint_sparse":   "light sparse eyebrows",
	}
	eyeSizeENMap = map[string]string{
		"large":        "large expressive eyes",
		"medium":       "medium-sized eyes",
		"small_narrow": "small narrow eyes",
	}
	eyeShapeENMap = map[string]string{
		"almond":         "almond-shaped eyes",
		"round":          "round wide eyes",
		"hooded":         "deep-set hooded eyes",
		"upturned":       "sharp upturned eyes",
		"downturned":     "gentle downturned eyes",
		"slit_reptilian": "vertical slit pupils",
	}
	eyeColorENMap = map[string]string{
		"dark_brown":    "dark brown eyes",
		"amber":         "warm amber eyes",
		"hazel":         "hazel eyes",
		"emerald_green": "emerald green eyes",
		"ice_blue":      "ice blue eyes",
		"sapphire_blue": "sapphire blue eyes",
		"steel_grey":    "steel grey eyes",
		"violet_silver": "violet-silver eyes",
		"crimson":       "crimson eyes",
		"gold":          "golden eyes",
	}
	noseShapeENMap = map[string]string{
		"straight_refined": "straight refined nose bridge",
		"aquiline":         "prominent aquiline nose",
		"button_small":     "small rounded button nose",
		"broad_flat":       "broad sturdy nose",
		"crooked_broken":   "slightly crooked weathered nose",
	}
	lipShapeENMap = map[string]string{
		"thin_firm":  "thin firm lips",
		"balanced":   "natural balanced lips",
		"full_plump": "full plump lips",
		"cupid_bow":  "defined cupid's bow lips",
		"wide_mouth": "wide expressive mouth",
	}
	chinJawENMap = map[string]string{
		"round_soft":       "soft rounded chin",
		"pointed_v":        "delicate pointed chin",
		"square_cleft":     "strong square cleft chin",
		"sharp_jaw":        "sharp defined jawline",
		"heavy_protruding": "heavy broad jaw",
	}
	earShapeENMap = map[string]string{
		"human_rounded":         "", // Human ears are default; mentioning "ears" in positive prompts triggers elf-ear bias in fantasy diffusion models.
		"elf_long_pointed":      "slender elongated pointed elf ears",
		"half_elf_soft_pointed": "softly pointed half-elf ears",
		"orc_notched_pointed":   "notched pointed orc ears",
		"dwarf_broad":           "",
	}
	heightTierENMap = map[string]string{
		"petite_short":   "petite short stature",
		"below_average":  "slightly short stature",
		"average_height": "average height",
		"tall":           "tall stature",
		"towering":       "towering imposing stature",
	}
	bodyBuildENMap = map[string]string{
		"fragile_thin":     "very thin slender frame",
		"lean_lithe":       "lean lithe athletic frame",
		"average_balanced": "balanced average build",
		"curvy_soft":       "soft curvy proportions",
		"toned_athletic":   "toned athletic musculature",
		"broad_muscular":   "broad-shouldered muscular build",
		"burly_heavy":      "burly thick-set heavy build",
	}
	shoulderENMap = map[string]string{
		"narrow":  "narrow sloping shoulders",
		"average": "balanced natural shoulders",
		"broad":   "broad wide shoulders",
	}
	chestENMap = map[string]string{
		"flat":           "flat slender chest",
		"small":          "small modest bust",
		"medium":         "medium proportionate bust",
		"full":           "full ample bust",
		"voluptuous":     "large voluptuous bust",
		"narrow_lean":    "narrow lean chest",
		"average":        "average chest",
		"broad_defined":  "broad defined muscular chest",
		"barrel_chested": "heavy barrel-chested torso",
	}
	waistHipENMap = map[string]string{
		"straight_cylindrical": "straight narrow waist",
		"hourglass_defined":    "defined narrow waist and curved hips",
		"tapered_v":            "broad torso tapering to narrow waist",
		"thick_sturdy":         "thick sturdy torso",
	}
	limbENMap = map[string]string{
		"long_slender": "long slender limbs and fingers",
		"balanced":     "well-proportioned limbs",
		"short_sturdy": "short sturdy limbs and broad calloused hands",
	}
	hairColorENMap = map[string]string{
		"jet_black":     "jet black",
		"dark_brown":    "dark brown",
		"chestnut":      "chestnut",
		"auburn":        "auburn",
		"golden_blonde": "golden blonde",
		"ash_blonde":    "ash blonde",
		"silver_white":  "silver-white",
		"crimson":       "deep crimson",
		"emerald":       "emerald green",
	}
	hairLengthENMap = map[string]string{
		"bald":       "clean-shaven bald head",
		"buzz_short": "very short cropped",
		"short":      "short",
		"shoulder":   "shoulder-length",
		"long_waist": "long waist-length",
	}
	hairTextureENMap = map[string]string{
		"straight":       "straight",
		"wavy":           "wavy",
		"curly":          "curly",
		"coarse_braided": "thick braided",
	}
	facialHairENMap = map[string]string{
		"stubble":        "light facial stubble",
		"trimmed_goatee": "trimmed goatee",
		"full_beard":     "full thick beard",
		"braided_beard":  "long braided beard",
	}
)

// BuildImmutableAppearanceTraitsEN converts congenital AppearanceProfile + race mandatory traits into
// image-generation English tags, enforcing §3.5/§12.5 safety (omitting adult chest cues for minors/creatures).
func BuildImmutableAppearanceTraitsEN(
	profile *AppearanceProfile,
	race WorldRace,
	entityKind string,
	gender string,
	ageYears float64,
	adultAge int,
) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(s string) {
		clean := strings.TrimSpace(s)
		if clean == "" {
			return
		}
		key := strings.ToLower(clean)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, clean)
	}

	if strings.TrimSpace(race.MandatoryVisualTraitsEN) != "" {
		for _, part := range strings.Split(race.MandatoryVisualTraitsEN, ",") {
			clean := strings.TrimSpace(part)
			lower := strings.ToLower(clean)
			if clean == "" || lower == "rounded human ears" || lower == "human ears" {
				continue
			}
			add(clean)
		}
	}
	if profile == nil {
		return out
	}
	if entityKind == NPCEntityKindCreature || race.IsCreature() {
		if cf := profile.CreatureFeatures; cf != nil {
			add(cf.CoatColor + " coat")
			add(strings.ReplaceAll(cf.FurLength, "_", " "))
			add(strings.ReplaceAll(cf.EarStyle, "_", " "))
			add(strings.ReplaceAll(cf.CreatureBuild, "_", " "))
			if cf.CreatureMarkings != "" && cf.CreatureMarkings != "none" {
				add(strings.ReplaceAll(cf.CreatureMarkings, "_", " "))
			}
		}
		for _, ct := range profile.CustomTraitsEN {
			add(ct)
		}
		return out
	}

	if spec, ok := LookupSkinTone(profile.SkinToneCode); ok {
		add(spec.PromptEN)
	}
	// Keep image-gen facial cues concise so CLIP attention stays on full-body composition and race identity
	// rather than collapsing into a close-up headshot or triggering fantasy ear bias.
	if f := profile.FacialFeatures; f != nil {
		add(eyeColorENMap[f.EyeColor])
		add(earShapeENMap[f.EarShape])
		if f.InnateMarks != "" && f.InnateMarks != "none" {
			add(strings.ReplaceAll(f.InnateMarks, "_", " "))
		}
	}
	isAdult := adultAge <= 0 || ageYears >= float64(adultAge) || ageYears == 0
	if !isAdult {
		add("youthful young proportions")
	} else if ageYears > 0 {
		lifespan := race.NaturalLifespanYears
		if lifespan <= 0 {
			lifespan = 80
		}
		if ageYears >= float64(lifespan)*0.60 {
			add("elderly aged weathered face, deep wrinkles")
		}
	}
	if b := profile.BodyFeatures; b != nil {
		if isAdult {
			add(heightTierENMap[b.HeightTier])
		}
		add(bodyBuildENMap[b.BodyBuild])
		if isAdult && b.ChestSize != "" && b.ChestSize != "neutral" && b.ChestSize != "child_neutral" {
			add(chestENMap[b.ChestSize])
		}
		if b.TailStyle != "" {
			add(strings.ReplaceAll(b.TailStyle, "_", " "))
		}
		if b.Birthmarks != "" && b.Birthmarks != "none" {
			add(strings.ReplaceAll(b.Birthmarks, "_", " "))
		}
	}
	for _, ct := range profile.CustomTraitsEN {
		add(ct)
	}
	_ = gender
	return out
}

// BuildMutableAppearanceTraitsEN renders <= T hair, facial hair, scars, tattoos, and custom mutable cues for image gen.
func BuildMutableAppearanceTraitsEN(m *MutableAppearanceState) []string {
	if m == nil {
		return nil
	}
	var out []string
	if m.HairLength == "bald" {
		out = append(out, "clean-shaven bald head")
	} else {
		var hairParts []string
		if c := hairColorENMap[m.HairColor]; c != "" {
			hairParts = append(hairParts, c)
		}
		if l := hairLengthENMap[m.HairLength]; l != "" {
			hairParts = append(hairParts, l)
		}
		if t := hairTextureENMap[m.HairTexture]; t != "" {
			hairParts = append(hairParts, t)
		}
		if len(hairParts) > 0 {
			out = append(out, strings.Join(hairParts, " ")+" hair")
		}
	}
	if fh := facialHairENMap[m.FacialHair]; fh != "" {
		out = append(out, fh)
	}
	for _, s := range m.Scars {
		if clean := strings.TrimSpace(s); clean != "" {
			out = append(out, strings.ReplaceAll(clean, "_", " "))
		}
	}
	for _, t := range m.Tattoos {
		if clean := strings.TrimSpace(t); clean != "" {
			out = append(out, strings.ReplaceAll(clean, "_", " "))
		}
	}
	for _, cm := range m.CustomMutableTraitsEN {
		if clean := strings.TrimSpace(cm); clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

// EnforceCustomRaceBalance clamps a player-created custom race to global balance rules (max 95 initial,
// balanced median sum, at least one weakness <= 45 median).
func EnforceCustomRaceBalance(r *WorldRace) {
	if r == nil {
		return
	}
	minH, maxH := normalizePair(r.HeightRangeCM, 150, 195, 100, 235)
	if maxH-minH < 12 {
		maxH = minInt(235, minH+20)
	}
	r.HeightRangeCM = [2]int{minH, maxH}

	minW, maxW := normalizePair(r.WeightRangeKG, 45, 105, 25, 180)
	if maxW-minW < 15 {
		maxW = minInt(180, minW+25)
	}
	r.WeightRangeKG = [2]int{minW, maxW}

	if r.AttributeRanges == nil {
		r.AttributeRanges = make(map[string][2]int, 4)
	}
	keys := []string{"strength", "constitution", "agility", "magic"}
	var medianSum float64
	lowestKey := "strength"
	lowestMid := 999.0
	for _, k := range keys {
		pair, ok := r.AttributeRanges[k]
		var lo, hi int
		if ok {
			lo, hi = normalizePair(pair, 30, 65, 5, CreationAttributeMax)
		} else {
			lo, hi = 30, 65
		}
		if hi-lo < 15 {
			hi = minInt(CreationAttributeMax, lo+25)
			if hi-lo < 15 {
				lo = maxInt(5, hi-25)
			}
		}
		r.AttributeRanges[k] = [2]int{lo, hi}
		mid := float64(lo+hi) / 2.0
		medianSum += mid
		if mid < lowestMid {
			lowestMid = mid
			lowestKey = k
		}
	}

	if medianSum > 220.0 {
		excess := int(math.Ceil((medianSum - 220.0) / 4.0))
		for _, k := range keys {
			p := r.AttributeRanges[k]
			nLo := maxInt(5, p[0]-excess)
			nHi := minInt(CreationAttributeMax, maxInt(nLo+15, p[1]-excess))
			r.AttributeRanges[k] = [2]int{nLo, nHi}
		}
	}

	hasWeakness := false
	for _, k := range keys {
		p := r.AttributeRanges[k]
		if float64(p[0]+p[1])/2.0 <= 45.0 {
			hasWeakness = true
			break
		}
	}
	if !hasWeakness {
		r.AttributeRanges[lowestKey] = [2]int{15, 45}
	}

	if r.NaturalLifespanYears <= 0 {
		r.NaturalLifespanYears = 120
	}
	if r.LifespanVariancePct <= 0 {
		r.LifespanVariancePct = 20
	}
	if strings.TrimSpace(r.MandatoryVisualTraitsEN) == "" {
		r.MandatoryVisualTraitsEN = strings.TrimSpace(r.VisualPromptEN)
	}
	if len(r.SkinToneRange) == 0 {
		r.SkinToneRange = []string{"tone_01", "tone_02", "tone_03", "tone_04", "tone_05", "tone_06"}
	}
	if len(r.AllowedEyeColors) == 0 {
		r.AllowedEyeColors = []string{"dark_brown", "amber", "hazel", "emerald_green", "ice_blue", "sapphire_blue", "steel_grey"}
	}
	if len(r.AllowedHairColors) == 0 {
		r.AllowedHairColors = []string{"jet_black", "dark_brown", "chestnut", "auburn", "golden_blonde", "ash_blonde", "silver_white"}
	}
	if strings.TrimSpace(r.SizeTier) == "" {
		if maxH >= 195 {
			r.SizeTier = SizeTierLarge
		} else if maxH <= 145 {
			r.SizeTier = SizeTierSmall
		} else {
			r.SizeTier = SizeTierMedium
		}
	}
}

// DescribePhysicalImpressionEN produces a qualitative, zero-number stature description for AI prompts.
func DescribePhysicalImpressionEN(heightCM int, race WorldRace, ageYears float64, adultAge int, bodyType string) string {
	p := 1.0
	if adultAge > 0 && ageYears > 0 {
		p = ageYears / float64(adultAge)
		if p > 1.0 {
			p = 1.0
		}
	}
	stage := "adult"
	switch {
	case p < 0.25:
		stage = "infant/toddler stature"
	case p < 0.55:
		stage = "child-sized growing stature"
	case p < 1.0:
		stage = "adolescent growing stature"
	default:
		minH, maxH := normalizePair(race.HeightRangeCM, 155, 188, 30, 300)
		rel := float64(heightCM-minH) / float64(maxInt(1, maxH-minH))
		switch {
		case rel < 0.20:
			stage = "petite stature for their kind"
		case rel < 0.40:
			stage = "slightly short stature"
		case rel < 0.65:
			stage = "average stature"
		case rel < 0.85:
			stage = "tall stature"
		default:
			stage = "towering imposing stature"
		}
	}
	bt := strings.TrimSpace(bodyType)
	if bt == "" {
		return stage
	}
	return fmt.Sprintf("%s (%s)", stage, bt)
}

func deterministicHash(seed string) uint32 {
	h := fnv.New32a()
	if seed == "" {
		seed = "default_seed"
	}
	_, _ = h.Write([]byte(seed))
	return h.Sum32()
}

func normalizePair(pair [2]int, defLo, defHi, hardMin, hardMax int) (int, int) {
	lo, hi := pair[0], pair[1]
	if lo == 0 && hi == 0 {
		lo, hi = defLo, defHi
	}
	if lo < hardMin {
		lo = hardMin
	}
	if hi > hardMax {
		hi = hardMax
	}
	if lo > hi {
		lo, hi = hi, lo
	}
	return lo, hi
}

func parseAttributeHintBias(raw any) float64 {
	switch v := raw.(type) {
	case float64:
		b := v * 0.22
		if b > 0.45 {
			return 0.45
		}
		if b < -0.45 {
			return -0.45
		}
		return b
	case int:
		return parseAttributeHintBias(float64(v))
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "peak", "very_high":
			return 0.42
		case "high":
			return 0.28
		case "below_average", "low":
			return -0.28
		case "very_low", "weak":
			return -0.42
		default:
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				return parseAttributeHintBias(f)
			}
		}
	}
	return 0
}

func pickEnumOr(candidate string, allowed []string, hash uint32, salt uint32, fallbackOverride ...string) string {
	clean := strings.ToLower(strings.TrimSpace(candidate))
	for _, a := range allowed {
		if strings.EqualFold(a, clean) && clean != "" {
			return a
		}
	}
	if len(fallbackOverride) > 0 && fallbackOverride[0] != "" {
		for _, a := range allowed {
			if strings.EqualFold(a, fallbackOverride[0]) {
				return a
			}
		}
	}
	if len(allowed) == 0 {
		return ""
	}
	return allowed[int(hash+salt*31)%len(allowed)]
}

func sanitizeTraitSlice(in []string, maxLen int) []string {
	var out []string
	seen := make(map[string]bool)
	for _, item := range in {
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
		if len(out) >= maxLen {
			break
		}
	}
	return out
}

func payloadInt(payload map[string]any, keys ...string) int {
	if payload == nil {
		return 0
	}
	for _, k := range keys {
		v, ok := payload[k]
		if !ok || v == nil {
			continue
		}
		switch n := v.(type) {
		case int:
			return n
		case int64:
			return int(n)
		case float64:
			return int(math.Round(n))
		case string:
			if parsed, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
				return parsed
			}
		}
	}
	return 0
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
