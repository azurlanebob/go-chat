package director_test

import (
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
)

func TestRollAppearanceProfileInfersExplicitSummaryCues(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	humanRace, ok := wp.FindRace("人類")
	if !ok {
		t.Fatal("human race not found in default world pack")
	}

	t.Run("blonde pale young woman", func(t *testing.T) {
		prof, mut := domain.RollAppearanceProfile(
			humanRace, domain.NPCEntityKindSentient, "female", "纖細",
			"全身上下只有一件上衣，上衣溼掉貼在皮膚上。白人金髮年輕女子。",
			170, "npc-test-jina", nil, nil,
		)
		if prof.SkinToneCode != "tone_01" && prof.SkinToneCode != "tone_02" {
			t.Fatalf("expected pale skin tone_01/tone_02, got %s", prof.SkinToneCode)
		}
		if mut.HairColor != "golden_blonde" {
			t.Fatalf("expected golden_blonde hair, got %s", mut.HairColor)
		}
	})

	t.Run("voluptuous woman sitting on ground", func(t *testing.T) {
		prof, _ := domain.RollAppearanceProfile(
			humanRace, domain.NPCEntityKindSentient, "female", "一般體型",
			"沒有穿衣服，坐在地上，巨大的乳房自然下垂。",
			168, "npc-test-jaina", nil, nil,
		)
		if prof.BodyFeatures == nil || prof.BodyFeatures.ChestSize != "voluptuous" {
			t.Fatalf("expected voluptuous chest size, got %+v", prof.BodyFeatures)
		}
	})

	t.Run("burly elderly man", func(t *testing.T) {
		prof, mut := domain.RollAppearanceProfile(
			humanRace, domain.NPCEntityKindSentient, "male", "一般體型",
			"一個粗壯的老頭，沒有穿衣服。",
			176, "npc-test-hans", nil, nil,
		)
		if prof.BodyFeatures == nil || prof.BodyFeatures.BodyBuild != "burly_heavy" {
			t.Fatalf("expected burly_heavy build, got %+v", prof.BodyFeatures)
		}
		if mut.HairColor != "silver_white" {
			t.Fatalf("expected elderly default silver_white hair, got %s", mut.HairColor)
		}

		traits := domain.BuildImmutableAppearanceTraitsEN(&prof, humanRace, domain.NPCEntityKindSentient, "male", 75, 20)
		joined := strings.ToLower(strings.Join(traits, ", "))
		if !strings.Contains(joined, "elderly") {
			t.Fatalf("expected elderly trait for 75yo human, got: %s", joined)
		}
	})
}

func TestBuildAvatarVisualPromptWithSceneRespectsPoseAndUnclothed(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	seed := "realistic medieval photograph portrait of a female human woman, human proportions, fair warm-ivory skin, large voluptuous bust"
	delta := "naked, sitting on the ground, golden blonde hair"

	prompt := director.BuildAvatarVisualPromptWithScene(seed, delta, nil, "", &wp)
	low := strings.ToLower(prompt)
	if strings.Contains(low, "standing portrait") {
		t.Fatalf("sitting character prompt must not force standing portrait: %s", prompt)
	}
	if strings.Contains(low, "showing full outfit") {
		t.Fatalf("unclothed character prompt must not force full outfit: %s", prompt)
	}
	if !strings.Contains(low, "naked") || !strings.Contains(low, "sitting on the ground") {
		t.Fatalf("prompt lost explicit unclothed/pose delta: %s", prompt)
	}
	// Verify subject + appearance_delta appear BEFORE BasePositive style and background setting
	idxDelta := strings.Index(low, "naked, sitting on the ground")
	idxStyle := strings.Index(low, "35mm film")
	if idxDelta < 0 || (idxStyle >= 0 && idxDelta > idxStyle) {
		t.Fatalf("expected appearance_delta before BasePositive style tokens, got: %s", prompt)
	}
	wordsBeforeDelta := len(strings.Fields(prompt[:idxDelta]))
	if wordsBeforeDelta > 30 {
		t.Fatalf("expected concise prefix (<=30 words) before appearance_delta, got %d words: %s", wordsBeforeDelta, prompt[:idxDelta])
	}
}

func TestEnforceTranslatedDeltaGenderAndNegativePrompt(t *testing.T) {
	fixed := director.EnforceTranslatedDeltaGender(
		"This is a female: A white man, unclothed, gently rubbing his own breasts.",
		"female",
	)
	low := strings.ToLower(fixed)
	if strings.Contains(low, " man") || strings.Contains(low, "his ") {
		t.Fatalf("expected male words/pronouns rewritten for female actor, got: %s", fixed)
	}
	if !strings.Contains(low, "woman") || !strings.Contains(low, "her own breasts") {
		t.Fatalf("expected female words/pronouns in translated delta, got: %s", fixed)
	}

	negF := director.BuildGenderNegativePrompt("female", domain.NPCEntityKindSentient)
	if !strings.Contains(negF, "male") || !strings.Contains(negF, "beard") {
		t.Fatalf("expected opposite-gender negative cues for female, got: %s", negF)
	}
	if negC := director.BuildGenderNegativePrompt("female", domain.NPCEntityKindCreature); negC != "" {
		t.Fatalf("creature should not receive human gender negative cues, got: %s", negC)
	}
}
