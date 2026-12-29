package director_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
)

func TestBOB39GrowthCurveAndMax25MaturityCap(t *testing.T) {
	// Elves live ~300y -> 20% = 60 -> capped at 25y
	if got := domain.AdultAgeForLifespan(300); got != 25 {
		t.Fatalf("elf adult age should cap at 25, got %d", got)
	}
	// Humans live ~100y -> 20% = 20y
	if got := domain.AdultAgeForLifespan(100); got != 20 {
		t.Fatalf("human adult age expected 20, got %d", got)
	}
	// Animals: dog 15y -> 20% = 3y; beast 20y -> 4y; horse 25y -> 5y
	if got := domain.AdultAgeForLifespan(15); got != 3 {
		t.Fatalf("dog adult age expected 3, got %d", got)
	}
	if got := domain.AdultAgeForLifespan(20); got != 4 {
		t.Fatalf("beast adult age expected 4, got %d", got)
	}
	if got := domain.AdultAgeForLifespan(25); got != 5 {
		t.Fatalf("horse adult age expected 5, got %d", got)
	}

	birth := int64(1000) * domain.MinutesPerYear
	age0H, age0W, p0, _ := domain.ComputePhysicalAtStarTime(180, 75, birth, birth, 100, nil)
	if age0H <= 40 || age0H >= 60 || age0W >= 10 || p0 != 0 {
		t.Fatalf("infant stature mismatch: h=%d w=%d p=%v", age0H, age0W, p0)
	}

	age10H, age10W, p10, _ := domain.ComputePhysicalAtStarTime(180, 75, birth, birth+10*domain.MinutesPerYear, 100, nil)
	if age10H <= age0H || age10H >= 180 || age10W <= age0W || age10W >= 75 || p10 != 0.5 {
		t.Fatalf("half-grown child stature mismatch: h=%d w=%d p=%v", age10H, age10W, p10)
	}

	age20H, age20W, p20, _ := domain.ComputePhysicalAtStarTime(180, 75, birth, birth+20*domain.MinutesPerYear, 100, nil)
	if age20H != 180 || age20W != 75 || p20 != 1.0 {
		t.Fatalf("adult human expected 180/75 p=1, got %d/%d p=%v", age20H, age20W, p20)
	}

	// Override height at <= T takes precedence while weight follows formula
	override := 165
	ovH, ovW, _, _ := domain.ComputePhysicalAtStarTime(180, 75, birth, birth+20*domain.MinutesPerYear, 100, &override)
	if ovH != 165 || ovW != 75 {
		t.Fatalf("expected override height 165, weight 75, got %d/%d", ovH, ovW)
	}
}

func TestBOB39ThreeLayerAttributesAndTimelineIsolation(t *testing.T) {
	base := domain.CoreAttributes{
		Strength:     80,
		Constitution: 60,
		Agility:      50,
		Magic:        95,
	}
	nowT := int64(1100) * domain.MinutesPerYear
	futureT := int64(1102) * domain.MinutesPerYear
	expiredT := int64(1099) * domain.MinutesPerYear

	training := []domain.WorldEntityState{
		{
			EntityType:             domain.EntityTypeActorTraining,
			EffectiveStarTimestamp: nowT - 100,
			StatePayload: map[string]any{
				"strength_delta":     30, // base 80 -> 20% bound is +16
				"constitution_delta": -5,
				"magic_delta":        19, // base 95 -> 20% bound is +19 -> 114 natural
			},
		},
		{
			EntityType:             domain.EntityTypeActorTraining,
			EffectiveStarTimestamp: futureT, // Must be ignored when asOf == nowT!
			StatePayload: map[string]any{
				"agility_delta": 10,
			},
		},
	}

	external := []domain.WorldEntityState{
		{
			EntityType:             domain.EntityTypeActorExternalBonus,
			EffectiveStarTimestamp: nowT - 50,
			StatePayload: map[string]any{
				"magic_bonus":  15, // 114 + 15 = 129 (allowed > 120!)
				"is_permanent": true,
				"source_label": "古代星辰刻印",
			},
		},
		{
			EntityType:             domain.EntityTypeActorExternalBonus,
			EffectiveStarTimestamp: nowT - 500,
			StatePayload: map[string]any{
				"strength_bonus":         20,
				"ends_at_star_timestamp": expiredT, // Expired before nowT
				"source_label":           "短效藥劑",
			},
		},
	}

	res := domain.AggregateEffectiveAttributes(base, training, external, nowT)
	if res.TrainingDeltas.Strength != 16 || res.Natural.Strength != 96 {
		t.Fatalf("expected strength training clamped to +16 (nat 96), got delta=%d nat=%d", res.TrainingDeltas.Strength, res.Natural.Strength)
	}
	if res.TrainingDeltas.Agility != 0 || res.Natural.Agility != 50 {
		t.Fatalf("future training delta leaked into nowT: agi=%d", res.TrainingDeltas.Agility)
	}
	if res.Natural.Magic != 114 || res.Effective.Magic != 129 {
		t.Fatalf("expected magic nat=114 eff=129 (121+ breakthrough), got nat=%d eff=%d", res.Natural.Magic, res.Effective.Magic)
	}
	if res.ExternalBonuses.Strength != 0 || res.Effective.Strength != 96 {
		t.Fatalf("expired strength buff should not apply: ext=%d eff=%d", res.ExternalBonuses.Strength, res.Effective.Strength)
	}
	if len(res.ActiveExternalLabel) != 1 || res.ActiveExternalLabel[0] != "古代星辰刻印" {
		t.Fatalf("unexpected external labels: %+v", res.ActiveExternalLabel)
	}
}

func TestBOB39CustomRaceGlobalBalanceLock(t *testing.T) {
	overpowered := domain.WorldRace{
		Key:   "arch_seraph",
		Label: "高階熾天使族",
		AttributeRanges: map[string][2]int{
			"strength":     {85, 110}, // > 95 cap
			"constitution": {80, 95},
			"agility":      {80, 95},
			"magic":        {90, 95},
		},
	}
	domain.EnforceCustomRaceBalance(&overpowered)

	var medianSum float64
	hasWeakness := false
	for k, pair := range overpowered.AttributeRanges {
		if pair[1] > domain.CreationAttributeMax {
			t.Fatalf("custom race %s upper range exceeded %d: %v", k, domain.CreationAttributeMax, pair)
		}
		mid := float64(pair[0]+pair[1]) / 2.0
		medianSum += mid
		if mid <= 45.0 {
			hasWeakness = true
		}
	}
	if medianSum > 220.0 {
		t.Fatalf("custom race median budget exceeded 220: %.1f", medianSum)
	}
	if !hasWeakness {
		t.Fatalf("custom race must have at least one weakness (median <= 45), got %+v", overpowered.AttributeRanges)
	}
}

func TestBOB39DragonbornTailAndImmutableVsMutableSeparation(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	var dragonRace domain.WorldRace
	for _, r := range wp.Races {
		if r.Key == "dragonborn" {
			dragonRace = r
			break
		}
	}
	if !strings.Contains(strings.ToLower(dragonRace.MandatoryVisualTraitsEN), "tail") {
		t.Fatalf("dragonborn mandatory_visual_traits_en must include tail, got %q", dragonRace.MandatoryVisualTraitsEN)
	}

	npc := domain.NPC{
		ID:                "npc-dragon-1",
		Name:              "索爾",
		Race:              "龍裔",
		Gender:            "男性",
		BodyType:          "壯碩",
		AppearanceSummary: "紅銅龍鱗、背後拖著粗壯龍尾的戰士",
		AppearanceProfile: &domain.AppearanceProfile{
			SkinToneCode: "scale_crimson",
			SkinToneHex:  "#7A2E2A",
			FacialFeatures: &domain.FacialFeatures{
				EyeShape: "slit_reptilian",
				EyeColor: "gold",
			},
			BodyFeatures: &domain.BodyFeatures{
				TailStyle: "heavy crimson-scaled dragon tail",
			},
			CustomTraitsEN: []string{"twin curved obsidian horns"},
		},
	}

	seedPrompt := director.BuildDefaultAppearanceSeedPromptWithWorld(npc, &wp)
	lowerSeed := strings.ToLower(seedPrompt)
	if !strings.Contains(lowerSeed, "tail") {
		t.Fatalf("dragonborn seedPrompt must always mandate tail, got: %s", seedPrompt)
	}
	if !strings.Contains(lowerSeed, "twin curved obsidian horns") {
		t.Fatalf("custom congenital traits must appear in seedPrompt, got: %s", seedPrompt)
	}

	char := domain.PlayerCharacterContext{
		ID:   "char-minor-1",
		Name: "露比",
		Age:  12,
		VisibilityProfile: domain.VisibilityProfile{
			Race:     "人類",
			Gender:   "女性",
			BodyType: "嬌小",
		},
		AppearanceProfile: &domain.AppearanceProfile{
			SkinToneCode: "tone_02",
			BodyFeatures: &domain.BodyFeatures{
				HeightTier: "petite_short",
				ChestSize:  "voluptuous", // Must be suppressed for minors (or <=17)!
			},
			CustomTraitsEN: []string{"faint crescent birthmark on left wrist"},
		},
	}
	charSeed := director.BuildCharacterAppearanceSeedPromptWithWorld(char, &wp)
	if strings.Contains(strings.ToLower(charSeed), "voluptuous") || strings.Contains(strings.ToLower(charSeed), "bust") {
		t.Fatalf("minor character seed prompt must omit adult chest cues, got: %s", charSeed)
	}
	if !strings.Contains(strings.ToLower(charSeed), "crescent birthmark") {
		t.Fatalf("character congenital custom trait missing from seed: %s", charSeed)
	}

	mut := &domain.MutableAppearanceState{
		HairColor:  "silver_white",
		HairLength: "long_waist",
		Scars:      []string{"pale scar across eyebrow"},
		Tattoos:    []string{"frost rune tattoo on forearm"},
	}
	delta := director.BuildCharacterAppearanceDeltaWithMutable(char, mut, &wp)
	for _, want := range []string{"silver-white", "long waist-length", "pale scar across eyebrow", "frost rune tattoo on forearm"} {
		if !strings.Contains(strings.ToLower(delta), strings.ToLower(want)) {
			t.Fatalf("mutable delta missing %q: %s", want, delta)
		}
	}
}

func TestBOB39SanitizeNPCForViewerHidesNumbersAndProfiles(t *testing.T) {
	npc := domain.NPC{
		ID:                   "npc-hidden-1",
		Name:                 "萊恩",
		Race:                 "人類",
		RPGClass:             "聖騎士",
		AdultHeightCM:        186,
		AdultWeightKG:        88,
		NaturalLifespanYears: 100,
		BaseAttributes: &domain.CoreAttributes{
			Strength: 88, Constitution: 82, Agility: 64, Magic: 40,
		},
		AppearanceProfile: &domain.AppearanceProfile{
			SkinToneCode: "tone_04",
			SkinToneHex:  "#D29972",
		},
	}

	sanitized := domain.SanitizeNPCForViewer(npc, nil, 1100*domain.MinutesPerYear)
	raw, err := json.Marshal(sanitized)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}
	jsonStr := string(raw)
	for _, secret := range []string{"186", "88", "base_attributes", "adult_height_cm", "adult_weight_kg", "appearance_profile", "聖騎士"} {
		if strings.Contains(jsonStr, secret) {
			t.Fatalf("SanitizeNPCForViewer leaked %q: %s", secret, jsonStr)
		}
	}
}

func TestBOB39HumanPromptSuppressesElfEarBiasAndDeduplicates(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	// Simulate legacy DB worldpack/seed that still had "rounded human ears"
	for i := range wp.Races {
		if wp.Races[i].Key == "human" {
			wp.Races[i].MandatoryVisualTraitsEN = "human proportions, rounded human ears"
		}
	}

	char := domain.PlayerCharacterContext{
		ID:                   "char-meg-1",
		Name:                 "Meg",
		Age:                  20,
		AppearanceSeedPrompt: "realistic medieval photograph portrait of a human, human proportions, rounded human ears",
		VisibilityProfile: domain.VisibilityProfile{
			Race: "人類",
		},
		AppearanceProfile: &domain.AppearanceProfile{
			SkinToneCode: "tone_05",
			FacialFeatures: &domain.FacialFeatures{
				FaceShape:    "heart",
				EyebrowShape: "sparse_light",
				EyeSize:      "large",
				EyeShape:     "deep_set",
				EyeColor:     "sapphire_blue",
				NoseShape:    "aquiline",
				LipShape:     "cupid_bow",
				ChinJawShape: "square_cleft",
				EarShape:     "human_rounded",
			},
			BodyFeatures: &domain.BodyFeatures{
				HeightTier:     "petite_short",
				BodyBuild:      "average_balanced",
				ShoulderWidth:  "broad",
				WaistHipRatio:  "straight_cylindrical",
				LimbProportion: "long_slender",
			},
		},
	}

	seed := director.BuildCharacterAppearanceSeedPromptWithWorld(char, &wp)
	lowerSeed := strings.ToLower(seed)
	if strings.Contains(lowerSeed, "ears") {
		t.Fatalf("human positive seed prompt must NOT mention ears (triggers elf-ear bias), got: %s", seed)
	}
	if strings.Count(lowerSeed, "human proportions") > 1 {
		t.Fatalf("human positive seed prompt must deduplicate 'human proportions', got: %s", seed)
	}
	// Micro-facial tags should be omitted so full-body framing is preserved
	for _, noisy := range []string{"sparse eyebrows", "cupid's", "aquiline nose", "deep-set eyes", "broad wide shoulders"} {
		if strings.Contains(lowerSeed, noisy) {
			t.Fatalf("human positive seed prompt should stay concise and omit %q, got: %s", noisy, seed)
		}
	}
	if !strings.Contains(lowerSeed, "sapphire blue eyes") {
		t.Fatalf("human positive seed prompt should retain eye color, got: %s", seed)
	}

	// Race-aware negative prompt suppresses pointed/elf ears for humans, but allows them for elves/half-elves/creatures
	humanNeg := director.BuildRaceNegativePromptWithWorld("人類", char.AppearanceProfile, domain.NPCEntityKindSentient, &wp)
	if !strings.Contains(humanNeg, "pointed ears") || !strings.Contains(humanNeg, "elf ears") {
		t.Fatalf("human negative prompt must exclude pointed/elf ears, got: %q", humanNeg)
	}
	elfNeg := director.BuildRaceNegativePromptWithWorld("精靈", nil, domain.NPCEntityKindSentient, &wp)
	if elfNeg != "" {
		t.Fatalf("elf negative prompt must NOT exclude pointed ears, got: %q", elfNeg)
	}
	halfElfNeg := director.BuildRaceNegativePromptWithWorld("半精靈", nil, domain.NPCEntityKindSentient, &wp)
	if halfElfNeg != "" {
		t.Fatalf("half-elf negative prompt must NOT exclude pointed ears, got: %q", halfElfNeg)
	}
	wolfNeg := director.BuildRaceNegativePromptWithWorld("野獸", nil, domain.NPCEntityKindCreature, &wp)
	if wolfNeg != "" {
		t.Fatalf("creature negative prompt must NOT exclude animal ears, got: %q", wolfNeg)
	}
	customEarProfile := &domain.AppearanceProfile{CustomTraitsEN: []string{"delicate fox ears"}}
	if neg := director.BuildRaceNegativePromptWithWorld("人類", customEarProfile, domain.NPCEntityKindSentient, &wp); neg != "" {
		t.Fatalf("character with custom animal/pointed ear traits must NOT suppress them in negative prompt, got: %q", neg)
	}
}
