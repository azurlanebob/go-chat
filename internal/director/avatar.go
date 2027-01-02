package director

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// AvatarGenerateRequest encapsulates the visible-only portrait/scene generation parameters.
// ReferenceImageURL is reserved for future image-conditioned models while keeping
// the AvatarGenerator interface stable.
type AvatarGenerateRequest struct {
	NPCID             string
	Prompt            string
	NegativePrompt    string
	Width             int
	Height            int
	Preset            string // "avatar" (1024x1024), "portrait" (832x1216), "scene" (1216x832)
	Seed              int64
	Steps             int
	ReferenceImageURL string
	WorkflowTemplate  string
	VisualPipeline    *domain.VisualPipelineConfig
}

type AvatarGenerateResult struct {
	ImageBytes  []byte
	ContentType string
}

// AvatarGenerator isolates third-party text-to-image providers behind an interface.
type AvatarGenerator interface {
	GenerateAvatar(ctx context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error)
}

// CloudflareWorkersAIGenerator calls Cloudflare Workers AI (@cf/black-forest-labs/flux-1-schnell).
type CloudflareWorkersAIGenerator struct {
	accountID  string
	apiToken   string
	model      string
	baseURL    string
	httpClient *http.Client
}

func NewCloudflareWorkersAIGenerator(accountID, apiToken, model string) *CloudflareWorkersAIGenerator {
	cleanModel := strings.TrimSpace(model)
	if cleanModel == "" {
		cleanModel = "@cf/black-forest-labs/flux-1-schnell"
	}
	return &CloudflareWorkersAIGenerator{
		accountID:  strings.TrimSpace(accountID),
		apiToken:   strings.TrimSpace(apiToken),
		model:      cleanModel,
		baseURL:    "https://api.cloudflare.com/client/v4",
		httpClient: &http.Client{Timeout: 45 * time.Second},
	}
}

// SetBaseURLForTest overrides the Cloudflare API base URL for httptest unit tests.
func (g *CloudflareWorkersAIGenerator) SetBaseURLForTest(raw string) {
	g.baseURL = strings.TrimRight(strings.TrimSpace(raw), "/")
}

func (g *CloudflareWorkersAIGenerator) Configured() bool {
	return g.accountID != "" && g.apiToken != "" && g.model != ""
}

func (g *CloudflareWorkersAIGenerator) GenerateAvatar(ctx context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error) {
	if !g.Configured() {
		return AvatarGenerateResult{}, fmt.Errorf("cloudflare workers ai credentials are not configured")
	}
	steps := req.Steps
	if steps <= 0 || steps > 8 {
		steps = 4
	}
	prompt := SanitizeVisualPositivePrompt(req.Prompt)
	if prompt == "" {
		prompt = "raw photo, realistic medieval photography portrait, natural overcast light, authentic historical medieval attire, detailed natural skin and eyes, shallow depth of field, no text, no watermark"
	}
	if len(prompt) > 2000 {
		prompt = prompt[:2000]
	}

	payload := map[string]any{
		"prompt": prompt,
		"steps":  steps,
	}
	// Cloudflare Workers AI @cf/black-forest-labs/flux-1-schnell enforces
	// additionalProperties=false (only "prompt" and "steps") and rejects "seed" with HTTP 400 (code 5006).
	if !strings.Contains(strings.ToLower(g.model), "flux-1-schnell") && req.Seed > 0 {
		payload["seed"] = req.Seed
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return AvatarGenerateResult{}, err
	}

	endpoint := fmt.Sprintf("%s/accounts/%s/ai/run/%s", g.baseURL, g.accountID, g.model)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return AvatarGenerateResult{}, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+g.apiToken)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := g.httpClient.Do(httpReq)
	if err != nil {
		return AvatarGenerateResult{}, fmt.Errorf("workers ai request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return AvatarGenerateResult{}, &ProviderHTTPError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfterHeader(resp.Header),
			Message:    fmt.Sprintf("workers ai status %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody))),
		}
	}

	var parsed struct {
		Success bool `json:"success"`
		Result  struct {
			Image string `json:"image"`
		} `json:"result"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return AvatarGenerateResult{}, fmt.Errorf("workers ai decode response: %w", err)
	}
	if parsed.Result.Image == "" {
		msg := "empty image in workers ai response"
		if len(parsed.Errors) > 0 && parsed.Errors[0].Message != "" {
			msg = parsed.Errors[0].Message
		}
		return AvatarGenerateResult{}, fmt.Errorf("%s", msg)
	}

	b64 := strings.TrimSpace(parsed.Result.Image)
	if idx := strings.Index(b64, "base64,"); idx >= 0 {
		b64 = b64[idx+len("base64,"):]
	}
	imgBytes, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		imgBytes, err = base64.RawStdEncoding.DecodeString(b64)
		if err != nil {
			return AvatarGenerateResult{}, fmt.Errorf("decode workers ai base64 image: %w", err)
		}
	}

	contentType := detectImageContentType(imgBytes)
	return AvatarGenerateResult{
		ImageBytes:  imgBytes,
		ContentType: contentType,
	}, nil
}

func detectImageContentType(data []byte) string {
	if len(data) >= 8 && bytes.HasPrefix(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}) {
		return "image/png"
	}
	if len(data) >= 3 && bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}) {
		return "image/jpeg"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	ct := http.DetectContentType(data)
	if strings.HasPrefix(ct, "image/") {
		return ct
	}
	return "image/png"
}

func ImageExtensionForContentType(ct string) string {
	switch strings.ToLower(strings.TrimSpace(ct)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	default:
		return "png"
	}
}

// DeriveVisualSeed computes a deterministic positive 31-bit seed from an NPC ID
// so cross-timeline regenerations preserve consistent framing and facial structure.
func DeriveVisualSeed(npcID string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(npcID))
	val := int64(h.Sum32() & 0x7fffffff)
	if val == 0 {
		val = 104729
	}
	return val
}

// BuildDefaultAppearanceSeedPrompt builds a strictly visible-only English core portrait
// description using the legacy default WorldPack when none is explicitly provided.
func BuildDefaultAppearanceSeedPrompt(npc domain.NPC) string {
	wp := domain.DefaultMedievalWorldPack()
	return BuildDefaultAppearanceSeedPromptWithWorld(npc, &wp)
}

// BuildDefaultAppearanceSeedPromptWithWorld builds a strictly visible-only English core portrait
// description from WorldPack race mappings, appearance traits, and visual pipeline templates—never
// exposing hidden rpg_class, life_goal, persona_prompt, exact age, or secret identity.
func BuildDefaultAppearanceSeedPromptWithWorld(npc domain.NPC, wp *domain.WorldPack) string {
	raceDesc := "humanoid"
	mandatoryTraits := ""
	prefix := "realistic portrait of a"
	var traitPairs []domain.VisualKeywordPair
	var raceRec domain.WorldRace
	hasRaceRec := false
	if wp != nil {
		raceDesc = wp.RaceVisualPromptEN(npc.Race)
		if r, ok := wp.FindRace(npc.Race); ok {
			raceRec = r
			hasRaceRec = true
			mandatoryTraits = strings.TrimSpace(r.MandatoryVisualTraitsEN)
		}
		if p := strings.TrimSpace(wp.VisualPipeline.PortraitPrefixEN); p != "" {
			prefix = p
		}
		traitPairs = wp.VisualPipeline.AppearanceTraitKeywords
	}

	combined := npc.Name + " " + npc.AppearanceSummary
	isCreature := npc.EffectiveEntityKind() == domain.NPCEntityKindCreature || (wp != nil && wp.IsCreatureRace(npc.Race))
	isNonHumanoid := !isCreature && isNonHumanoidSentientNPC(npc, wp)

	genderCue := ""
	if !isCreature && !isNonHumanoid {
		if g := NormalizeBinaryGender(npc.Gender); g != "" {
			genderCue = g
		} else if lowerG := strings.ToLower(strings.TrimSpace(npc.Gender)); lowerG == "androgynous" || strings.TrimSpace(npc.Gender) == "中性" || strings.TrimSpace(npc.Gender) == "非二元" {
			genderCue = "androgynous"
		}
		if genderCue == "" {
			lowerCombined := strings.ToLower(combined)
			switch {
			case strings.Contains(combined, "女") || strings.Contains(combined, "小姐") || strings.Contains(combined, "少女") || strings.Contains(combined, "老闆娘") || femaleGenderWordRE.MatchString(lowerCombined):
				genderCue = "female"
			case strings.Contains(combined, "男") || strings.Contains(combined, "少年") || strings.Contains(combined, "漢") || strings.Contains(combined, "老者") || maleGenderWordRE.MatchString(lowerCombined):
				genderCue = "male"
			default:
				if inferred := InferGenderFromText(combined); inferred != "" {
					genderCue = NormalizeBinaryGender(inferred)
				}
			}
		}
	}

	lifespan := npc.NaturalLifespanYears
	if lifespan <= 0 && hasRaceRec && raceRec.NaturalLifespanYears > 0 {
		lifespan = raceRec.NaturalLifespanYears
	}
	adultAge := domain.AdultAgeForLifespan(lifespan)
	ageYears := float64(npc.AgeAtSpawn)
	if ageYears <= 0 {
		ageYears = float64(adultAge)
	}
	entityKind := npc.EffectiveEntityKind()
	structuredTraits := domain.BuildImmutableAppearanceTraitsEN(npc.AppearanceProfile, raceRec, entityKind, genderCue, ageYears, adultAge)

	appendMissingTraits := func(base string) string {
		return appendMissingVisualTraits(base, mandatoryTraits, structuredTraits)
	}

	if seed := SanitizeImmutableSeedPrompt(npc.AppearanceSeedPrompt); seed != "" {
		if !isCreature && !isNonHumanoid && genderCue != "" {
			lowerSeed := strings.ToLower(seed)
			hasFemaleWord := femaleGenderWordRE.MatchString(lowerSeed)
			hasMaleWord := maleGenderWordRE.MatchString(lowerSeed)
			if genderCue == "female" && !hasFemaleWord {
				seed = "female " + raceDesc + " woman, " + seed
			} else if genderCue == "male" && !hasMaleWord {
				seed = "male " + raceDesc + " man, " + seed
			} else if genderCue == "androgynous" && !hasFemaleWord && !hasMaleWord && !strings.Contains(lowerSeed, "androgynous") {
				seed = "androgynous " + raceDesc + ", " + seed
			}
		}
		return SanitizeImmutableSeedPrompt(appendMissingTraits(seed))
	}

	if isCreature || isNonHumanoid {
		var cTraits []string
		if isCreature {
			cTraits = append(cTraits, raceDesc)
		} else {
			cTraits = append(cTraits, buildNonHumanoidSentientVisualSubject(npc, wp))
		}
		for _, pair := range traitPairs {
			if pair.Keyword != "" && strings.Contains(combined, pair.Keyword) {
				if cleanTrait := SanitizeImmutableSeedPrompt(pair.English); cleanTrait != "" {
					cTraits = append(cTraits, cleanTrait)
				}
			}
		}
		if strings.Contains(combined, "白") && !strings.Contains(strings.Join(cTraits, " "), "white") {
			cTraits = append(cTraits, "white fur")
		}
		if strings.Contains(combined, "黑") && !strings.Contains(strings.Join(cTraits, " "), "black") {
			cTraits = append(cTraits, "black coat")
		}
		if isNonHumanoid {
			return SanitizeImmutableSeedPrompt(appendMissingTraits("raw photo, realistic medieval fantasy wildlife and spirit photograph of a " + strings.Join(cTraits, ", ")))
		}
		return SanitizeImmutableSeedPrompt(appendMissingTraits("raw photo, realistic medieval wildlife and animal photograph of a " + strings.Join(cTraits, ", ")))
	}

	var traits []string
	switch genderCue {
	case "female":
		traits = append(traits, "female "+raceDesc+" woman")
	case "male":
		traits = append(traits, "male "+raceDesc+" man")
	case "androgynous":
		traits = append(traits, "androgynous "+raceDesc)
	default:
		traits = append(traits, raceDesc)
	}

	for _, pair := range traitPairs {
		if pair.Keyword != "" && strings.Contains(combined, pair.Keyword) {
			if cleanTrait := SanitizeImmutableSeedPrompt(pair.English); cleanTrait != "" {
				traits = append(traits, cleanTrait)
			}
		}
	}

	return SanitizeImmutableSeedPrompt(appendMissingTraits(prefix + " " + strings.Join(traits, ", ")))
}

var (
	femaleGenderWordRE = regexp.MustCompile(`\b(?:female|woman|girl|lady)\b`)
	maleGenderWordRE   = regexp.MustCompile(`\b(?:male|man|boy|gentleman)\b`)

	translatedGenderHintPrefixRE = regexp.MustCompile(`(?i)^(?:this\s+is\s+a\s+(?:female|woman|male|man)\s*[,:\-]\s*|(?:female|woman|male|man)\s*:\s*)`)
	maleToFemaleReplacers        = []struct {
		re   *regexp.Regexp
		repl string
	}{
		{regexp.MustCompile(`(?i)\bgentleman\b`), "lady"},
		{regexp.MustCompile(`(?i)\bman\b`), "woman"},
		{regexp.MustCompile(`(?i)\bmale\b`), "female"},
		{regexp.MustCompile(`(?i)\bboy\b`), "girl"},
		{regexp.MustCompile(`(?i)\bhimself\b`), "herself"},
		{regexp.MustCompile(`(?i)\bhis\b`), "her"},
		{regexp.MustCompile(`(?i)\bhim\b`), "her"},
		{regexp.MustCompile(`(?i)\bhe\b`), "she"},
	}
	femaleToMaleReplacers = []struct {
		re   *regexp.Regexp
		repl string
	}{
		{regexp.MustCompile(`(?i)\blady\b`), "gentleman"},
		{regexp.MustCompile(`(?i)\bwoman\b`), "man"},
		{regexp.MustCompile(`(?i)\bfemale\b`), "male"},
		{regexp.MustCompile(`(?i)\bgirl\b`), "boy"},
		{regexp.MustCompile(`(?i)\bherself\b`), "himself"},
		{regexp.MustCompile(`(?i)\bher\b`), "his"},
		{regexp.MustCompile(`(?i)\bshe\b`), "he"},
	}
)

// EnforceTranslatedDeltaGender strips any echoed gender-hint prefix and fixes accidental
// opposite-gender nouns/pronouns produced when translating gender-neutral CJK descriptions.
func EnforceTranslatedDeltaGender(deltaEN, binaryGender string) string {
	out := strings.TrimSpace(deltaEN)
	if out == "" {
		return ""
	}
	g := NormalizeBinaryGender(binaryGender)
	if g == "" {
		return out
	}
	out = strings.TrimSpace(translatedGenderHintPrefixRE.ReplaceAllString(out, ""))
	switch g {
	case "female":
		for _, pair := range maleToFemaleReplacers {
			out = pair.re.ReplaceAllString(out, pair.repl)
		}
	case "male":
		for _, pair := range femaleToMaleReplacers {
			out = pair.re.ReplaceAllString(out, pair.repl)
		}
	}
	return strings.TrimSpace(out)
}

// BuildGenderNegativePrompt reinforces the actor's structured binary gender in the negative
// prompt so image models do not flip gender on minimal/unclothed descriptions.
func BuildGenderNegativePrompt(binaryGender, entityKind string) string {
	if entityKind == domain.NPCEntityKindCreature {
		return ""
	}
	switch NormalizeBinaryGender(binaryGender) {
	case "female":
		return "male, man, masculine, beard, mustache, facial hair"
	case "male":
		return "female, woman, feminine, breasts"
	default:
		return ""
	}
}

var forbiddenGearWordsRE = regexp.MustCompile(`(?i)\b(?:camera\s+equipment|photography\s+equipment|photographic\s+equipment|dslr|slr|cameras?|lenses|lens|tripods?)\b`)
var forbiddenAgeWordsRE = regexp.MustCompile(`(?i)\b(?:\d{1,4}[\s-]*(?:years?[\s-]*old|yrs?[\s-]*old|yo)|age(?:d)?[\s:]+\d{1,4}|in\s+(?:his|her|their)\s+(?:early\s+|mid[\s-]+|late\s+)?(?:teens|twenties|thirties|forties|fifties|sixties|seventies|eighties|nineties))\b`)

var (
	mutableActionClauseRE   = regexp.MustCompile(`(?i)\b(?:wearing|dressed\s+in|clothed\s+in|clad\s+in|equipped\s+with|carrying|wielding|holding|armed\s+with|wrapped\s+in|draped\s+in|slung\s+across)\b.*$`)
	mutablePoseClauseRE     = regexp.MustCompile(`(?i)\b(?:crouching|kneeling|sitting|seated|huddled|curled\s+up|lying|leaning)\b(?:\s+(?:by|near|beside|against|on|under|behind|in)\b.*)?$`)
	mutableHairRE           = regexp.MustCompile(`(?i)\b(?:(?:jet[\s-]*black|dark[\s-]*brown|chestnut|auburn|golden[\s-]*blonde|ash[\s-]*blonde|silver[\s-]*white|blonde|brunette|red|ginger|crimson|emerald|dark|black|brown|silver|white|grey|gray|long|short|shoulder[\s-]*length|waist[\s-]*length|cropped|buzz[\s-]*cut|tousled|wavy|curly|straight|braided|tied[\s-]*back)\s+){0,3}(?:hair|locks|tresses|braids?|ponytail|bun)\b(?:\s+tied\s+back)?|\b(?:clean-shaven\s+bald\s+head|bald|clean-shaven|full\s+(?:thick\s+)?beard|braided\s+beard|trimmed\s+goatee|goatee|mustache|(?:light\s+)?(?:facial\s+)?stubble|beard)\b`)
	mutableScarTattooRE     = regexp.MustCompile(`(?i)\b(?:jagged\s+|old\s+|faint\s+|deep\s+|long\s+|facial\s+|cheek\s+|brow\s+|arm\s+|torso\s+|tribal\s+|rune\s+)?(?:scars?|tattoos?|tattooed|inked|inscriptions?)\b(?:\s+(?:across|on|over|along|near)\s+(?:the\s+|left\s+|right\s+)?(?:cheek|brow|forehead|face|jaw|arm|shoulder|chest|torso|hand|neck))?`)
	mutableTransientWordsRE = regexp.MustCompile(`(?i)\b(?:naked|nude|unclothed|undressed|bare-chested|bare\s+chest|shirtless|topless|no\s+shirt|no\s+clothes|without\s+clothes|unarmored|no\s+armor|tribal\s+warrior\s+attire|practical\s+traveler\s+attire|attire|garments?|outfits?|costumes?|uniforms?|cloaks?|mantles?|robes?|dresses?|tunics?|aprons?|shirts?|trousers|pants|boots|shoes|helmets?|helms?|hoods?|hooded|armour|armor|plate\s+armor|chainmail|brigandine|gambeson|loincloth|rags?|tattered\s+clothes|longswords?|swords?|daggers?|curved\s+blades?|blades?|axes?|bows?|longbows?|spears?|staffs?|staves|shields?|lanterns?|satchels?|pouches|backpacks?|bandages?|eyepatch|bloody|bloodstained|blood-stained|bleeding|tear-stained|tears(?:\s+on\s+[\w\s]+)?|crying|sobbing|weeping|bruises?(?:\s+and\s+\w+)?|scrapes?|scratches?|terrified(?:\s+expression)?|panicked|frightened|shivering|trembling|at\s+the\s+waist|over\s+her\s+shoulders?|over\s+his\s+shoulders?)\b`)
	danglingConnectorRE     = regexp.MustCompile(`(?i)^(?:and|with|in|on|by|of|a|an|the|\s)+$`)
	leadingTrailingPrepRE   = regexp.MustCompile(`(?i)(?:^\s*(?:and|with|in)\s+|\s+(?:and|with|in|of)\s*$)`)
)

// SanitizeImmutableSeedPrompt strips mutable hair, facial hair, scars, tattoos, clothing, armor, weapons,
// temporary nudity/injuries, and one-off poses/expressions (plus camera/age words) so appearance_seed_prompt
// retains strictly immutable congenital body traits and never fights future <= T timeline changes (§12.5).
func SanitizeImmutableSeedPrompt(raw string) string {
	baseClean := SanitizeVisualPositivePrompt(raw)
	if baseClean == "" {
		return ""
	}
	parts := strings.Split(baseClean, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		seg := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p), "."))
		if seg == "" {
			continue
		}
		seg = mutableActionClauseRE.ReplaceAllString(seg, "")
		seg = mutablePoseClauseRE.ReplaceAllString(seg, "")
		seg = mutableHairRE.ReplaceAllString(seg, "")
		seg = mutableScarTattooRE.ReplaceAllString(seg, "")
		seg = mutableTransientWordsRE.ReplaceAllString(seg, "")
		seg = strings.Join(strings.Fields(strings.Trim(seg, " .;-")), " ")
		seg = leadingTrailingPrepRE.ReplaceAllString(seg, "")
		seg = strings.Join(strings.Fields(strings.Trim(seg, " .;-")), " ")
		if seg == "" || danglingConnectorRE.MatchString(seg) {
			continue
		}
		out = append(out, seg)
	}
	return strings.Join(out, ", ")
}

// ExtractMutableVisualCues extracts mutable hair/scar/tattoo/attire/nudity/pose clauses from a raw seed string
// so they can be preserved into initial_attire_en / <= T actor_appearance_state before SanitizeImmutableSeedPrompt cleans the seed.
func ExtractMutableVisualCues(raw string) string {
	baseClean := SanitizeVisualPositivePrompt(raw)
	if baseClean == "" {
		return ""
	}
	parts := strings.Split(baseClean, ",")
	var mutable []string
	for _, p := range parts {
		seg := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(p), "."))
		if seg == "" {
			continue
		}
		immutableSeg := SanitizeImmutableSeedPrompt(seg)
		if immutableSeg == "" {
			mutable = append(mutable, seg)
			continue
		}
		if !strings.EqualFold(immutableSeg, seg) {
			if m := mutableActionClauseRE.FindString(seg); m != "" {
				mutable = append(mutable, strings.TrimSpace(m))
			} else if m := mutablePoseClauseRE.FindString(seg); m != "" {
				mutable = append(mutable, strings.TrimSpace(m))
			} else if matches := mutableHairRE.FindAllString(seg, -1); len(matches) > 0 {
				mutable = append(mutable, strings.Join(matches, ", "))
			} else if matches := mutableScarTattooRE.FindAllString(seg, -1); len(matches) > 0 {
				mutable = append(mutable, strings.Join(matches, ", "))
			} else if matches := mutableTransientWordsRE.FindAllString(seg, -1); len(matches) > 0 {
				mutable = append(mutable, strings.Join(matches, ", "))
			}
		}
	}
	for _, pair := range domain.DefaultMedievalWorldPack().VisualPipeline.AppearanceTraitKeywords {
		if pair.Keyword == "" || !strings.Contains(baseClean, pair.Keyword) {
			continue
		}
		if SanitizeImmutableSeedPrompt(pair.English) == "" || !strings.EqualFold(SanitizeImmutableSeedPrompt(pair.English), strings.TrimSpace(pair.English)) {
			clean := strings.TrimSpace(pair.English)
			if clean != "" {
				already := false
				for _, m := range mutable {
					if strings.Contains(strings.ToLower(m), strings.ToLower(clean)) {
						already = true
						break
					}
				}
				if !already {
					mutable = append(mutable, clean)
				}
			}
		}
	}
	return strings.Join(mutable, ", ")
}

// SanitizeVisualPositivePrompt removes camera/lens/DSLR equipment words and explicit age numbers/phrases
// from positive prompts so image models render authentic in-world photography without leaking ages.
func SanitizeVisualPositivePrompt(raw string) string {
	cleaned := forbiddenGearWordsRE.ReplaceAllString(raw, "")
	cleaned = forbiddenAgeWordsRE.ReplaceAllString(cleaned, "")
	parts := strings.Split(cleaned, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.Join(strings.Fields(strings.TrimSpace(p)), " ")
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return strings.Join(out, ", ")
}

// BuildLayeredVisualPromptsWithWorld composes the final positive and negative prompts from
// WorldPack.visual_pipeline using:
//
//	final_positive = BASE_POSITIVE + ", " + dynamic_positive
//	final_negative = BASE_NEGATIVE + (extra_negative ? ", " + extra_negative : "")
//
// Gear words (camera/lens/DSLR) are stripped from final_positive while preserved in final_negative.
func BuildLayeredVisualPromptsWithWorld(dynamicPositive, extraNegative string, wp *domain.WorldPack) (string, string) {
	basePositive := "raw photo, realistic medieval photography portrait, realistic skin texture, natural overcast light, shallow depth of field, cinematic lighting, film grain, ultra detailed, weathered materials, medieval era, historical setting, upper body portrait, no text, no watermark"
	baseNegative := "camera, lens, photography equipment, DSLR, modern, contemporary, modern clothing, modern architecture, electricity, wires, cars, plastic, metal pipes, glass windows, sunglasses, watch, smartphone, sci-fi, neon, 3d render, cgi, illustration, painting, oil painting, painterly, anime, cartoon, doll, plastic skin, smooth skin, worst quality, low quality, blurry, bad anatomy, deformed hands, extra fingers, text, watermark, signature"
	if wp != nil {
		if bp := strings.TrimSpace(wp.VisualPipeline.BasePositive); bp != "" {
			basePositive = bp
		}
		if bn := strings.TrimSpace(wp.VisualPipeline.BaseNegative); bn != "" {
			baseNegative = bn
		}
	}
	basePositive = SanitizeVisualPositivePrompt(basePositive)
	dyn := SanitizeVisualPositivePrompt(dynamicPositive)

	var finalPositive string
	switch {
	case dyn == "":
		finalPositive = basePositive
	case basePositive == "":
		finalPositive = dyn
	case strings.HasPrefix(strings.ToLower(dyn), strings.ToLower(basePositive)):
		finalPositive = dyn
	default:
		finalPositive = basePositive + ", " + dyn
	}
	if len(finalPositive) > 2000 {
		finalPositive = finalPositive[:2000]
	}

	extraNeg := strings.TrimSpace(extraNegative)
	finalNegative := baseNegative
	if extraNeg != "" {
		if finalNegative == "" {
			finalNegative = extraNeg
		} else if !strings.HasPrefix(strings.ToLower(extraNeg), strings.ToLower(finalNegative)) {
			finalNegative = finalNegative + ", " + extraNeg
		} else {
			finalNegative = extraNeg
		}
	}
	if len(finalNegative) > 2000 {
		finalNegative = finalNegative[:2000]
	}

	return finalPositive, finalNegative
}

// BuildAvatarVisualPrompt composes the final portrait generation prompt using the legacy default WorldPack.
func BuildAvatarVisualPrompt(seedPrompt, appearanceDelta string) string {
	wp := domain.DefaultMedievalWorldPack()
	return BuildAvatarVisualPromptWithWorld(seedPrompt, appearanceDelta, &wp)
}

// BuildAvatarVisualPromptWithWorld composes the final full-body portrait generation prompt using
// the WorldPack's visual_pipeline base_positive template plus immutable core visual seed and appearance delta.
func BuildAvatarVisualPromptWithWorld(seedPrompt, appearanceDelta string, wp *domain.WorldPack) string {
	return BuildAvatarVisualPromptWithScene(seedPrompt, appearanceDelta, nil, "", wp)
}

// BuildSceneBackgroundClauseWithWorld builds a concise English background clause from the live
// SceneSnapshot (location, weather, time of day, location status) and optional location visual seed.
// It is injected dynamically at image-generation time and never persisted to npcs.appearance_seed_prompt.
func BuildSceneBackgroundClauseWithWorld(scene *domain.SceneSnapshot, locSeedPrompt string, wp *domain.WorldPack) string {
	if scene == nil && strings.TrimSpace(locSeedPrompt) == "" {
		return ""
	}
	var parts []string
	seen := make(map[string]struct{})
	addPart := func(raw string) {
		clean := SanitizeVisualPositivePrompt(raw)
		if clean == "" || containsNonASCII(clean) {
			return
		}
		for _, seg := range strings.Split(clean, ",") {
			trimmed := strings.TrimSpace(seg)
			if trimmed == "" {
				continue
			}
			key := strings.ToLower(trimmed)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			parts = append(parts, trimmed)
		}
	}

	if seed := strings.TrimSpace(locSeedPrompt); seed != "" {
		addPart(seed)
	}
	if scene != nil {
		cue := strings.Join([]string{scene.Location, scene.Weather, scene.TimeOfDay, scene.Atmosphere}, " ")
		for _, tag := range LookupMedievalVisualTags(cue, wp) {
			addPart(tag)
		}
		// If location name itself is already English and not yet covered, include it concisely.
		if len(parts) == 0 && strings.TrimSpace(scene.Location) != "" && !containsNonASCII(scene.Location) {
			addPart(scene.Location)
		}
		switch strings.ToLower(strings.TrimSpace(scene.LocationStatus)) {
		case domain.EntityStatusRuins:
			addPart("charred collapsed timber beams, blackened stone ruins")
		case domain.EntityStatusBurning:
			addPart("glowing embers, rising dark smoke, firelit surroundings")
		case domain.EntityStatusRebuilding:
			addPart("wooden scaffolding, active reconstruction")
		case domain.EntityStatusDestroyed:
			addPart("shattered stone rubble, abandoned ruins")
		}
	}
	return strings.Join(parts, ", ")
}

var (
	redundantPortraitLeadRE = regexp.MustCompile(`(?i)^(?:raw\s+photo,\s*)?(?:realistic\s+(?:medieval\s+)?(?:photograph(?:y)?\s+)?)?portrait\s+of\s+(?:a|an)\s+`)
	seedFillerPhrases       = []string{
		"human proportions",
		"average height",
	}
)

// compactSeedForPrompt strips redundant photography-portrait lead prefixes (already covered by
// BasePositive) and neutral filler phrases so subject + appearance_delta sit in the high-weight
// front window of CLIP/SDXL.
func compactSeedForPrompt(raw string) string {
	clean := SanitizeVisualPositivePrompt(raw)
	if clean == "" {
		return ""
	}
	clean = strings.TrimSpace(redundantPortraitLeadRE.ReplaceAllString(clean, ""))
	parts := strings.Split(clean, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		seg := strings.TrimSpace(p)
		if seg == "" {
			continue
		}
		low := strings.ToLower(seg)
		skip := false
		for _, filler := range seedFillerPhrases {
			if low == filler {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		out = append(out, seg)
	}
	return strings.Join(out, ", ")
}

// BuildAvatarVisualPromptWithScene composes a vertical full-body NPC portrait prompt with
// high-priority Subject + AppearanceDelta placed first (inside CLIP's primary 75-token window),
// followed by WorldPack photography style tokens and dynamic scene background last.
func BuildAvatarVisualPromptWithScene(
	seedPrompt, appearanceDelta string,
	scene *domain.SceneSnapshot,
	locSeedPrompt string,
	wp *domain.WorldPack,
) string {
	fallbackSubject := "character"
	if wp != nil {
		if fb := strings.TrimSpace(wp.VisualPipeline.DefaultFallbackSubjectEN); fb != "" {
			fallbackSubject = fb
		}
	}

	rawSeed := strings.TrimSpace(seedPrompt)
	if rawSeed == "" {
		rawSeed = fallbackSubject
	}
	isCreature := isCreatureVisualPrompt(seedPrompt, wp)
	compactSeed := compactSeedForPrompt(rawSeed)
	if compactSeed == "" {
		compactSeed = SanitizeVisualPositivePrompt(rawSeed)
	}
	cleanDelta := SanitizeVisualPositivePrompt(strings.TrimSpace(appearanceDelta))

	subjectParts := make([]string, 0, 2)
	if compactSeed != "" {
		subjectParts = append(subjectParts, compactSeed)
	}
	if cleanDelta != "" {
		subjectParts = append(subjectParts, cleanDelta)
	}
	lowerSubject := strings.ToLower(strings.Join(subjectParts, " "))

	hasNonStandingPose := false
	for _, poseCue := range []string{"sitting", "seated", "kneeling", "crouching", "lying", "reclining", "huddled", "squatting"} {
		if strings.Contains(lowerSubject, poseCue) {
			hasNonStandingPose = true
			break
		}
	}
	hasUnclothedOrMinimal := false
	for _, attireCue := range []string{
		"naked", "nude", "unclothed", "undressed", "no clothes", "without clothes",
		"bare-chested", "bare chest", "shirtless", "topless", "unarmored", "no armor",
		"tribal", "no shirt", "only a ", "wet top", "wet shirt", "wearing only",
	} {
		if strings.Contains(lowerSubject, attireCue) {
			hasUnclothedOrMinimal = true
			break
		}
	}

	// Build concise framing lead (~3-6 words) so subject + appearance_delta start immediately.
	framing := "full-body standing portrait"
	if isCreature {
		framing = "full-body realistic animal photography"
	} else if hasNonStandingPose {
		framing = "full-body portrait"
	}

	// Extract and clean WorldPack BasePositive style tokens, removing duplicate framing/negative words.
	baseStyle := "raw photo, realistic medieval photography, realistic skin texture, natural ambient lighting, shallow depth of field, film grain"
	if wp != nil && strings.TrimSpace(wp.VisualPipeline.BasePositive) != "" {
		baseStyle = SanitizeVisualPositivePrompt(wp.VisualPipeline.BasePositive)
	}
	baseStyle = strings.ReplaceAll(baseStyle, "upper body portrait, ", "")
	baseStyle = strings.ReplaceAll(baseStyle, ", upper body portrait", "")
	baseStyle = strings.ReplaceAll(baseStyle, "upper body portrait", "")
	baseStyle = strings.ReplaceAll(baseStyle, ", no text, no watermark", "")
	baseStyle = strings.ReplaceAll(baseStyle, "no text, no watermark, ", "")
	baseStyle = strings.ReplaceAll(baseStyle, "no text, no watermark", "")
	if hasUnclothedOrMinimal && !isCreature {
		baseStyle = strings.ReplaceAll(baseStyle, "authentic historical medieval fabric and leather textures, ", "")
		baseStyle = strings.ReplaceAll(baseStyle, ", authentic historical medieval fabric and leather textures", "")
		baseStyle = strings.ReplaceAll(baseStyle, "authentic natural materials and textures, ", "")
		baseStyle = strings.ReplaceAll(baseStyle, ", authentic natural materials and textures", "")
	}
	baseStyle = SanitizeVisualPositivePrompt(baseStyle)

	// Priority order: Framing -> Subject Core -> Live Appearance Delta -> Style/Lighting -> Scene Background
	sections := make([]string, 0, 5)
	if !strings.Contains(strings.ToLower(baseStyle), "full-body") && !strings.Contains(strings.ToLower(baseStyle), "full body") {
		sections = append(sections, framing)
	}
	if compactSeed != "" {
		sections = append(sections, compactSeed)
	}
	if cleanDelta != "" {
		sections = append(sections, cleanDelta)
	}
	if baseStyle != "" {
		sections = append(sections, baseStyle)
	}
	finalPos := strings.Join(sections, ", ")

	if bgClause := BuildSceneBackgroundClauseWithWorld(scene, locSeedPrompt, wp); bgClause != "" {
		finalPos = finalPos + ", background setting: " + bgClause
	}

	if len(finalPos) > 1800 {
		finalPos = finalPos[:1800]
	}
	return finalPos
}

func containsNonASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return true
		}
	}
	return false
}

func isNonHumanoidSentientNPC(npc domain.NPC, wp *domain.WorldPack) bool {
	if npc.EffectiveEntityKind() == domain.NPCEntityKindCreature {
		return false
	}
	if wp != nil && npc.Race != "" {
		if r, ok := wp.FindRace(npc.Race); ok && !r.IsCreature() {
			// Known sentient race from WorldPack (e.g. elf, half-elf, dragonborn, cyborg) is humanoid
			// unless the appearance explicitly describes an animal/quadruped transformation.
			lowApp := strings.ToLower(npc.AppearanceSummary + " " + npc.AppearanceSeedPrompt)
			if !strings.Contains(lowApp, "wolf form") && !strings.Contains(lowApp, "狼形") && !strings.Contains(lowApp, "獸形") && !strings.Contains(lowApp, "quadruped") {
				return false
			}
		}
	}
	combined := strings.ToLower(strings.Join([]string{npc.Name, npc.Race, npc.AppearanceSummary, npc.AppearanceSeedPrompt}, " "))
	for _, kw := range []string{
		"狼形", "獸形", "狼", "狐形", "龍形", "鷹形", "風精靈", "元素靈", "精靈狼", "靈獸",
		"wolf", "direwolf", "wind spirit", "elemental spirit", "animal form", "quadruped", "four-legged",
	} {
		if strings.Contains(combined, kw) {
			return true
		}
	}
	return false
}

func buildNonHumanoidSentientVisualSubject(npc domain.NPC, wp *domain.WorldPack) string {
	combined := strings.ToLower(strings.Join([]string{npc.Name, npc.Race, npc.AppearanceSummary}, " "))
	var subjectParts []string
	switch {
	case strings.Contains(combined, "狼") || strings.Contains(combined, "wolf"):
		subjectParts = append(subjectParts, "noble wolf-shaped spirit")
	case strings.Contains(combined, "狐") || strings.Contains(combined, "fox"):
		subjectParts = append(subjectParts, "ethereal fox spirit")
	case strings.Contains(combined, "鷹") || strings.Contains(combined, "hawk") || strings.Contains(combined, "raven") || strings.Contains(combined, "烏鴉"):
		subjectParts = append(subjectParts, "mystical bird spirit")
	default:
		subjectParts = append(subjectParts, "ethereal elemental spirit creature")
	}
	if strings.Contains(combined, "風") || strings.Contains(combined, "wind") || strings.Contains(combined, "gale") {
		subjectParts = append(subjectParts, "swirling faint emerald wind mist around sleek coat")
	}
	if wp != nil {
		if r, ok := wp.FindRace(npc.Race); ok && !r.IsCreature() && strings.TrimSpace(r.VisualPromptEN) != "" {
			subjectParts = append(subjectParts, strings.TrimSpace(r.VisualPromptEN))
		}
	}
	return strings.Join(subjectParts, ", ")
}

func isCreatureVisualPrompt(seedPrompt string, wp *domain.WorldPack) bool {
	lower := strings.ToLower(seedPrompt)
	if strings.Contains(lower, "animal photograph") || strings.Contains(lower, "spirit photograph") || strings.Contains(lower, "village dog") || strings.Contains(lower, "medieval horse") || strings.Contains(lower, "wild animal") || strings.Contains(lower, "wolf-shaped spirit") || strings.Contains(lower, "quadruped") {
		return true
	}
	if !strings.Contains(lower, "humanoid") && !strings.Contains(lower, "woman") && !regexp.MustCompile(`\bman\b`).MatchString(lower) {
		for _, kw := range []string{"wolf", "fox spirit", "elemental spirit", "hound", "stag", "direwolf"} {
			if strings.Contains(lower, kw) {
				return true
			}
		}
	}
	if wp != nil {
		for _, r := range wp.Races {
			if r.IsCreature() && strings.TrimSpace(r.VisualPromptEN) != "" && strings.Contains(lower, strings.ToLower(r.VisualPromptEN)) {
				return true
			}
		}
	}
	return false
}

// MedievalNPCTagTable provides Phase-1 English visual tags for visible-only medieval NPC traits.
var MedievalNPCTagTable = []domain.VisualKeywordPair{
	{Keyword: "酒館掌櫃", English: "warm-hearted medieval tavern innkeeper, linen apron over woolen dress"},
	{Keyword: "老闆娘", English: "warm-hearted medieval tavern innkeeper, linen apron over woolen dress"},
	{Keyword: "符文劍士", English: "weathered wandering swordsman, dark wool cloak over worn leather armor, rune-etched longsword hilt"},
	{Keyword: "鐵匠", English: "muscular medieval blacksmith, soot-stained heavy leather apron, rolled linen sleeves"},
	{Keyword: "吟遊詩人", English: "traveling medieval bard, embroidered wool doublet, wooden lute slung across back"},
	{Keyword: "商人", English: "shrewd medieval traveling merchant, fur-trimmed wool coat, leather coin pouch"},
	{Keyword: "守衛", English: "vigilant town guard, battered steel half-plate over padded gambeson, halberd"},
	{Keyword: "衛兵", English: "vigilant town guard, battered steel half-plate over padded gambeson, iron helm"},
	{Keyword: "法師", English: "medieval arcane scholar, layered heavy wool robes, carved wooden staff"},
	{Keyword: "牧師", English: "humble medieval cleric, coarse hooded vestments, iron holy pendant"},
	{Keyword: "盜賊", English: "hooded street rogue, weathered dark cloak, worn leather bracers"},
}

// MedievalSceneTagTable provides Phase-1 English visual tags for medieval scene locations and weather.
var MedievalSceneTagTable = []domain.VisualKeywordPair{
	{Keyword: "港邊酒館", English: "cozy medieval coastal timber tavern interior, glowing stone hearth, tallow candles, weathered oak tables"},
	{Keyword: "酒館", English: "cozy medieval timber tavern interior, stone hearth, warm candlelight, oak tables"},
	{Keyword: "迷霧森林", English: "ancient misty medieval woodland, towering mossy oaks, creeping ground fog, overcast light"},
	{Keyword: "迷霧精靈林", English: "ancient silver-barked forest, soft drifting mist, moss-covered stones, quiet natural light"},
	{Keyword: "黑暗森林", English: "dense ancient dark forest, towering gnarled mossy trees, shadowed woodland canopy, damp mossy forest floor, dim light filtering through dense foliage"},
	{Keyword: "黑森林", English: "dense ancient dark forest, towering gnarled mossy trees, shadowed woodland canopy, damp mossy forest floor, dim light filtering through dense foliage"},
	{Keyword: "dark forest", English: "dense ancient dark forest, towering gnarled mossy trees, shadowed woodland canopy, damp mossy forest floor, dim light filtering through dense foliage"},
	{Keyword: "森林深處", English: "deep ancient medieval forest interior, towering moss-covered trees, thick ferns and tangled roots, narrow dirt woodland path"},
	{Keyword: "密林", English: "dense primeval forest, thick overhanging branches, mossy tree trunks, dappled forest floor"},
	{Keyword: "森林", English: "ancient medieval woodland forest, towering oak and pine trees, mossy roots, quiet woodland trail"},
	{Keyword: "forest", English: "ancient medieval woodland forest, towering oak and pine trees, mossy roots, quiet woodland trail"},
	{Keyword: "草原", English: "vast windswept medieval grassland meadow, rolling green hills, wildflowers, distant treeline"},
	{Keyword: "草地", English: "open grassy medieval meadow, gentle hills, wildflowers, distant woodland edge"},
	{Keyword: "小路", English: "winding dirt country trail, tall grass, weathered wooden signpost, natural rural scenery"},
	{Keyword: "道路", English: "unpaved medieval dirt road winding through countryside, rutted wheel tracks, roadside stones and bushes"},
	{Keyword: "官道", English: "broad cobblestone and dirt medieval highway, stone mileposts, open countryside"},
	{Keyword: "市場", English: "empty medieval cobblestone market square, weathered wooden stalls with folded canvas awnings, timber-framed buildings"},
	{Keyword: "市集", English: "empty medieval cobblestone market square, weathered wooden stalls with folded canvas awnings, timber-framed buildings"},
	{Keyword: "港邊街道", English: "empty cobblestone medieval harbor street, timber-framed coastal buildings, iron street lanterns, wooden docks in distance"},
	{Keyword: "街道", English: "empty cobblestone medieval town street, weathered timber-framed houses, iron lantern brackets"},
	{Keyword: "港口", English: "weathered medieval stone harbor and wooden piers, calm sea water, distant sailing masts"},
	{Keyword: "碼頭", English: "weathered wooden medieval dockside piers, coiled hemp ropes, calm coastal water"},
	{Keyword: "營地", English: "quiet medieval wilderness campsite, pitched canvas tents, low glowing campfire embers, surrounding pine trees"},
	{Keyword: "洞穴", English: "damp medieval limestone cavern entrance, mossy rocky cliffside, hanging vines, shadowed stone interior"},
	{Keyword: "山谷", English: "rugged medieval mountain valley, steep rocky cliffs, pine slopes, winding stream"},
	{Keyword: "村莊", English: "quiet medieval rural village, thatched-roof stone cottages, dirt lane, wooden fences"},
	{Keyword: "鐵匠鋪", English: "medieval stone blacksmith forge, glowing charcoal embers, heavy iron anvil, hanging tongs"},
	{Keyword: "王都魔法塔", English: "tall weathered limestone spire tower, carved stone archways, overcast sky"},
	{Keyword: "新農場", English: "rustic medieval countryside farmland, timber barn, stone fence, windswept wheat fields"},
	{Keyword: "晴朗", English: "clear crisp natural daylight, soft clouds"},
	{Keyword: "陰天", English: "heavy overcast grey sky, diffused soft light"},
	{Keyword: "黃昏", English: "warm amber dusk light, long evening shadows"},
	{Keyword: "夜晚", English: "moonlit medieval night, warm iron lantern glow"},
	{Keyword: "雨", English: "steady rainfall, glistening wet cobblestones, damp wool and stone"},
	{Keyword: "暴風雨", English: "dramatic storm clouds, wind-blown rain, muddy medieval road"},
	{Keyword: "雪", English: "falling winter snow, frost-rimmed timber eaves, cold breath mist"},
}

// LookupMedievalVisualTags extracts visible-only English tags from NPC/scene cues using WorldPack
// mappings first and falling back to Phase-1 medieval NPC/scene lookup tables.
func LookupMedievalVisualTags(cue string, wp *domain.WorldPack) []string {
	trimmed := strings.TrimSpace(cue)
	if trimmed == "" {
		return nil
	}
	lower := strings.ToLower(trimmed)
	seen := make(map[string]struct{})
	var tags []string
	appendTag := func(en string) {
		clean := SanitizeVisualPositivePrompt(en)
		if clean == "" {
			return
		}
		if _, ok := seen[clean]; ok {
			return
		}
		seen[clean] = struct{}{}
		tags = append(tags, clean)
	}

	if wp != nil {
		for _, pair := range wp.VisualPipeline.SceneTraitKeywords {
			if pair.Keyword != "" && strings.Contains(lower, strings.ToLower(pair.Keyword)) {
				appendTag(pair.English)
			}
		}
		for _, pair := range wp.VisualPipeline.AppearanceTraitKeywords {
			if pair.Keyword != "" && strings.Contains(lower, strings.ToLower(pair.Keyword)) {
				appendTag(pair.English)
			}
		}
	}
	for _, pair := range MedievalSceneTagTable {
		if pair.Keyword != "" && strings.Contains(lower, strings.ToLower(pair.Keyword)) {
			appendTag(pair.English)
		}
	}
	for _, pair := range MedievalNPCTagTable {
		if pair.Keyword != "" && strings.Contains(lower, strings.ToLower(pair.Keyword)) {
			appendTag(pair.English)
		}
	}
	return tags
}

// BuildSceneVisualPromptWithWorld builds a layered landscape scene visual prompt from a SceneSnapshot.
func BuildSceneVisualPromptWithWorld(scene domain.SceneSnapshot, wp *domain.WorldPack) string {
	cue := strings.Join([]string{scene.Location, scene.Weather, scene.TimeOfDay, scene.Atmosphere}, " ")
	tags := LookupMedievalVisualTags(cue, wp)
	if len(tags) == 0 {
		tags = []string{"wide establishing view of a historical medieval settlement, natural overcast light, weathered stone and timber architecture"}
	} else {
		tags = append([]string{"wide establishing landscape view, no modern elements"}, tags...)
	}
	pos, _ := BuildLayeredVisualPromptsWithWorld(strings.Join(tags, ", "), "", wp)
	return pos
}

type AvatarChangeDelta struct {
	HasChange           bool   `json:"has_change"`
	NPCName             string `json:"npc_name"`
	TriggerReason       string `json:"trigger_reason"`        // equipment_changed | appearance_changed
	AppearanceDelta     string `json:"appearance_delta"`      // strictly visible English description for image gen
	AppearanceSummaryEN string `json:"appearance_summary_en"` // concise visible English summary for sidebar projection
	AppearanceSummaryZH string `json:"appearance_summary_zh"` // concise visible Traditional Chinese summary
}

var genericAvatarChangeVerbs = []string{
	"換上", "換成", "穿上", "脫下", "披上", "拔出", "抽出", "拿起", "改拿", "改用", "手握", "握著",
	"背著", "背上", "戴上", "摘下", "卸下", "遞給", "交給", "收下", "接過",
	"傷疤", "刀疤", "疤痕", "受傷", "流血", "劃傷", "繃帶", "斷臂", "眼罩",
	"equip", "equipped", "wield", "wielding", "put on", "changed into", "took off",
	"scar", "bandage", "eyepatch",
}

// ShouldEvaluateAvatarChange applies a zero-cost pre-filter using generic verbs and WorldPack clues.
func ShouldEvaluateAvatarChange(roundText string) bool {
	wp := domain.DefaultMedievalWorldPack()
	return ShouldEvaluateAvatarChangeWithWorld(roundText, &wp)
}

func ShouldEvaluateAvatarChangeWithWorld(roundText string, wp *domain.WorldPack) bool {
	trimmed := strings.TrimSpace(roundText)
	if trimmed == "" {
		return false
	}
	lower := strings.ToLower(trimmed)
	for _, clue := range genericAvatarChangeVerbs {
		if strings.Contains(lower, clue) {
			return true
		}
	}
	if wp != nil {
		for _, clue := range wp.VisualPipeline.AvatarChangeClues {
			c := strings.ToLower(strings.TrimSpace(clue))
			if c != "" && strings.Contains(lower, c) {
				return true
			}
		}
	}
	return false
}

func BuildAvatarChangePrompts(rc domain.RoomContext, roundText string) (string, string) {
	return BuildAvatarChangePromptsWithWorld(rc, roundText, nil)
}

func BuildAvatarChangePromptsWithWorld(rc domain.RoomContext, roundText string, wp *domain.WorldPack) (string, string) {
	worldLabel := "此敘事世界"
	if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		worldLabel = fmt.Sprintf("「%s」世界", wp.DisplayName)
	}

	systemPrompt := fmt.Sprintf(`你是%s的角色外顯造型變化偵測器。
請閱讀「在場 NPC 名單」與「本輪對話與旁白」，判斷是否有某位「既有 NPC」在本輪發生了**持續性的肉眼可見外觀或裝備變化**（例如：換穿新服飾／裝備、改拿新道具、臉上或身體留下新傷疤或繃帶）。

【嚴格規則】
1. 日常動作（舉杯、點頭、微笑、坐下、揮手）一律不算變化，必須回傳 {"has_change": false}！
2. 不可包含任何肉眼看不出來的資訊（姓名、真實年齡、隱藏職業、秘密能力、內心故事）。
3. 每輪最多只回報 1 位最明顯的 NPC 變化。
4. 此 appearance_delta 將直接送給「寫實攝影生圖模型（text-to-image）」產圖使用！角色的不可變身體特徵（性別、種族、身高體格、膚色、髮色、永久傷疤）已鎖定於 appearance_seed_prompt（不含服飾與武器）；appearance_delta 專責以簡潔英文描述「可變的當下穿著、裝備、武器與新增外顯傷勢」之具體可視畫面元素，嚴禁寫入年齡數字／歲數詞彙，也嚴禁自行腦補未提及的鎧甲或服飾！
5. 若 has_change 為 true，必須同時產出：
   - appearance_summary_en：一句簡潔客觀的英文「當下公開可見外觀摘要」，整合該角色不變特徵與本輪後的新穿著／裝備／外顯狀態（嚴禁包含名字、真實年齡、隱藏職業或秘密）。
   - appearance_summary_zh：對應的一句簡潔繁體中文「當下公開可見外觀摘要」（同樣嚴禁包含名字、真實年齡、隱藏職業或秘密）。
6. 只輸出純 JSON：
{
  "has_change": false,
  "npc_name": "",
  "trigger_reason": "equipment_changed",
  "appearance_delta": "",
  "appearance_summary_en": "",
  "appearance_summary_zh": ""
}`, worldLabel)

	var ub strings.Builder
	ub.WriteString("【在場 NPC 名單】\n")
	for _, npc := range rc.ActiveNPCs() {
		ub.WriteString(fmt.Sprintf("- %s（種族=%s，外觀=%s）\n", npc.Name, npc.Race, npc.AppearanceSummary))
	}
	ub.WriteString("\n【本輪對話與旁白】\n")
	ub.WriteString(roundText)
	return systemPrompt, ub.String()
}

func ParseAvatarChangeDelta(raw string) (*AvatarChangeDelta, error) {
	cleaned := strings.TrimSpace(raw)
	if strings.HasPrefix(cleaned, "```") {
		cleaned = strings.TrimPrefix(cleaned, "```json")
		cleaned = strings.TrimPrefix(cleaned, "```JSON")
		cleaned = strings.TrimPrefix(cleaned, "```")
		if idx := strings.LastIndex(cleaned, "```"); idx >= 0 {
			cleaned = cleaned[:idx]
		}
		cleaned = strings.TrimSpace(cleaned)
	}
	if start := strings.Index(cleaned, "{"); start >= 0 {
		if end := strings.LastIndex(cleaned, "}"); end > start {
			cleaned = cleaned[start : end+1]
		}
	}
	var delta AvatarChangeDelta
	if err := json.Unmarshal([]byte(cleaned), &delta); err != nil {
		return nil, err
	}
	delta.NPCName = strings.TrimSpace(delta.NPCName)
	delta.AppearanceDelta = strings.TrimSpace(delta.AppearanceDelta)
	delta.AppearanceSummaryEN = SanitizeVisualPositivePrompt(strings.TrimSpace(delta.AppearanceSummaryEN))
	delta.AppearanceSummaryZH = strings.TrimSpace(delta.AppearanceSummaryZH)
	switch strings.TrimSpace(delta.TriggerReason) {
	case domain.AvatarTriggerEquipmentChanged, domain.AvatarTriggerAppearanceChanged:
		delta.TriggerReason = strings.TrimSpace(delta.TriggerReason)
	default:
		delta.TriggerReason = domain.AvatarTriggerEquipmentChanged
	}
	if delta.HasChange && delta.AppearanceSummaryEN == "" && delta.AppearanceDelta != "" {
		delta.AppearanceSummaryEN = SanitizeVisualPositivePrompt(delta.AppearanceDelta)
	}
	if !delta.HasChange || delta.NPCName == "" || (delta.AppearanceDelta == "" && delta.AppearanceSummaryEN == "") {
		delta.HasChange = false
	}
	return &delta, nil
}

// DetectAvatarChangeHeuristic provides deterministic fallback when no LLMCompleter is attached.
func DetectAvatarChangeHeuristic(rc domain.RoomContext, roundText string) *AvatarChangeDelta {
	wp := domain.DefaultMedievalWorldPack()
	return DetectAvatarChangeHeuristicWithWorld(rc, roundText, &wp)
}

func DetectAvatarChangeHeuristicWithWorld(rc domain.RoomContext, roundText string, wp *domain.WorldPack) *AvatarChangeDelta {
	if !ShouldEvaluateAvatarChangeWithWorld(roundText, wp) {
		return &AvatarChangeDelta{HasChange: false}
	}
	lower := strings.ToLower(roundText)
	hasChangeVerb := false
	for _, verb := range []string{"換上", "換成", "改拿", "改用", "穿上", "披上", "戴上", "留下", "傷疤", "刀疤", "繃帶", "equip", "switched to", "put on", "scar", "bandage"} {
		if strings.Contains(lower, verb) {
			hasChangeVerb = true
			break
		}
	}
	if !hasChangeVerb {
		return &AvatarChangeDelta{HasChange: false}
	}

	var matchedNPC *domain.NPC
	active := rc.ActiveNPCs()
	for i := range active {
		npc := &active[i]
		short := shortNPCAlias(npc.Name)
		if strings.Contains(roundText, npc.Name) || (short != "" && strings.Contains(roundText, short)) {
			matchedNPC = npc
			break
		}
	}
	if matchedNPC == nil {
		return &AvatarChangeDelta{HasChange: false}
	}

	reason := domain.AvatarTriggerEquipmentChanged
	var deltas []string
	var pairs []domain.VisualKeywordPair
	if wp != nil {
		pairs = wp.VisualPipeline.AvatarChangeDeltas
	}
	var zhCues []string
	for _, pair := range pairs {
		kw := strings.ToLower(strings.TrimSpace(pair.Keyword))
		if kw != "" && strings.Contains(lower, kw) {
			deltas = append(deltas, pair.English)
			if containsNonASCII(pair.Keyword) {
				zhCues = append(zhCues, pair.Keyword)
			}
			if pair.Reason == domain.AvatarTriggerAppearanceChanged {
				reason = domain.AvatarTriggerAppearanceChanged
			}
		}
	}
	if len(deltas) == 0 {
		return &AvatarChangeDelta{HasChange: false}
	}

	deltaEN := strings.Join(deltas, ", ")
	summaryZH := ""
	if len(zhCues) > 0 {
		summaryZH = "身上可見：" + strings.Join(zhCues, "、")
	}
	return &AvatarChangeDelta{
		HasChange:           true,
		NPCName:             matchedNPC.Name,
		TriggerReason:       reason,
		AppearanceDelta:     deltaEN,
		AppearanceSummaryEN: deltaEN,
		AppearanceSummaryZH: summaryZH,
	}
}

var medievalGenderTags = map[string]string{
	"女性":  "female",
	"女":   "female",
	"男性":  "male",
	"男":   "male",
	"中性":  "androgynous",
	"非二元": "androgynous",
}

var medievalBodyTypeTags = map[string]string{
	"纖細":   "slender build",
	"勻稱":   "well-proportioned build",
	"高大結實": "tall muscular athletic build",
	"嬌小靈巧": "petite nimble build",
	"壯碩":   "broad-shouldered sturdy build",
	"修長":   "tall slender build",
}

var medievalAppearanceTemplateAttire = map[string]string{
	"ordinary":          "simple practical medieval traveler attire",
	"travel_worn":       "dusty travel-worn medieval cloak and weathered boots",
	"traveler":          "dusty travel-worn medieval cloak and weathered boots",
	"noble_refined":     "refined tailored medieval tunic, embroidered collar, fine wool mantle",
	"elegant":           "clean tailored medieval garments, poised bearing",
	"mysterious_hooded": "dark hooded medieval cloak casting subtle shadow",
	"rugged_mercenary":  "weathered leather brigandine over rugged linen shirt",
	"rugged":            "weathered traveler coat and sturdy leather straps",
}

var medievalEquipmentTagTable = []domain.VisualKeywordPair{
	{Keyword: "木製旅杖", English: "holding a carved wooden traveler staff"},
	{Keyword: "麻布行囊", English: "carrying a coarse linen travel pack"},
	{Keyword: "防風銅提燈", English: "carrying a brass storm lantern"},
	{Keyword: "略微生鏽的鐵錘", English: "carrying a slightly rusted iron hammer"},
	{Keyword: "刻有聖徽的舊斗篷", English: "wearing a worn cloak marked with a sacred emblem"},
	{Keyword: "舊草藥皮囊", English: "wearing a worn leather herb satchel"},
	{Keyword: "符文劍", English: "wielding a rune-etched longsword"},
	{Keyword: "長劍", English: "wielding a steel longsword"},
	{Keyword: "鐵盾", English: "carrying a battered iron shield"},
	{Keyword: "弓", English: "carrying a wooden recurve bow"},
	{Keyword: "法杖", English: "holding a carved wooden arcane staff"},
}

// BuildCharacterAppearanceSeedPromptWithWorld builds the immutable, visible-only physical core prompt
// for a player character (gender, race mandatory traits, congenital facial/body build; never age, hidden name, or mutable hair/scars/gear).
func BuildCharacterAppearanceSeedPromptWithWorld(char domain.PlayerCharacterContext, wp *domain.WorldPack) string {
	raceDesc := "human"
	mandatoryTraits := ""
	prefix := "realistic portrait of a"
	var raceRec domain.WorldRace
	hasRaceRec := false
	if wp != nil {
		if r := strings.TrimSpace(char.VisibilityProfile.Race); r != "" {
			raceDesc = wp.RaceVisualPromptEN(r)
			if found, ok := wp.FindRace(r); ok {
				raceRec = found
				hasRaceRec = true
				mandatoryTraits = strings.TrimSpace(found.MandatoryVisualTraitsEN)
			}
		}
		if p := strings.TrimSpace(wp.VisualPipeline.PortraitPrefixEN); p != "" {
			prefix = p
		}
	}

	genderCue := medievalGenderTags[strings.TrimSpace(char.VisibilityProfile.Gender)]
	if genderCue == "" {
		lowerG := strings.ToLower(strings.TrimSpace(char.VisibilityProfile.Gender))
		if lowerG == "female" || lowerG == "male" || lowerG == "androgynous" {
			genderCue = lowerG
		}
	}

	lifespan := char.NaturalLifespanYears
	if lifespan <= 0 && hasRaceRec && raceRec.NaturalLifespanYears > 0 {
		lifespan = raceRec.NaturalLifespanYears
	}
	adultAge := domain.AdultAgeForLifespan(lifespan)
	ageYears := float64(char.Age)
	if ageYears <= 0 {
		ageYears = float64(adultAge)
	}
	structuredTraits := domain.BuildImmutableAppearanceTraitsEN(char.AppearanceProfile, raceRec, domain.NPCEntityKindSentient, genderCue, ageYears, adultAge)

	appendMissingTraits := func(base string) string {
		return appendMissingVisualTraits(base, mandatoryTraits, structuredTraits)
	}

	if existing := SanitizeImmutableSeedPrompt(char.AppearanceSeedPrompt); existing != "" {
		return SanitizeImmutableSeedPrompt(appendMissingTraits(existing))
	}

	var parts []string
	if genderCue != "" {
		parts = append(parts, genderCue+" "+raceDesc)
	} else {
		parts = append(parts, raceDesc)
	}

	if bodyDesc := medievalBodyTypeTags[strings.TrimSpace(char.VisibilityProfile.BodyType)]; bodyDesc != "" {
		parts = append(parts, bodyDesc)
	}

	// Include innate visible traits from English appearance notes (filtered of mutable hair/scars/gear/age/camera words)
	if notesEN := SanitizeImmutableSeedPrompt(char.VisibilityProfile.AppearanceNotesEN); notesEN != "" {
		lowerNotes := strings.ToLower(notesEN)
		if lowerNotes != "ordinary medieval traveler appearance" && !containsNonASCII(notesEN) {
			parts = append(parts, notesEN)
		}
	} else if wp != nil {
		for _, pair := range wp.VisualPipeline.AppearanceTraitKeywords {
			if pair.Keyword != "" && strings.Contains(char.VisibilityProfile.AppearanceNotes, pair.Keyword) {
				if cleanTrait := SanitizeImmutableSeedPrompt(pair.English); cleanTrait != "" {
					parts = append(parts, cleanTrait)
				}
			}
		}
	}

	return SanitizeImmutableSeedPrompt(appendMissingTraits(prefix + " " + strings.Join(parts, ", ")))
}

// BuildCharacterAppearanceDelta returns the current mutable hair/scars/clothing/equipment/visible-condition summary
// for a player character (with optional non-ASCII terms preserved for translator resolution).
func BuildCharacterAppearanceDelta(char domain.PlayerCharacterContext, wp *domain.WorldPack) string {
	return BuildCharacterAppearanceDeltaWithMutable(char, nil, wp)
}

// BuildCharacterAppearanceDeltaWithMutable composes <= T mutable appearance traits (hair, scars, tattoos)
// together with clothing and visible equipment.
func BuildCharacterAppearanceDeltaWithMutable(char domain.PlayerCharacterContext, mutable *domain.MutableAppearanceState, wp *domain.WorldPack) string {
	var parts []string
	seen := make(map[string]bool)
	addPart := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return
		}
		key := strings.ToLower(trimmed)
		if seen[key] {
			return
		}
		seen[key] = true
		parts = append(parts, trimmed)
	}

	for _, mutCue := range domain.BuildMutableAppearanceTraitsEN(mutable) {
		addPart(mutCue)
	}

	tpl := strings.TrimSpace(char.VisibilityProfile.AppearanceTemplate)
	if tpl == "" {
		tpl = strings.TrimSpace(char.AppearanceTemplate)
	}
	if attire, ok := medievalAppearanceTemplateAttire[tpl]; ok {
		addPart(attire)
	} else if notesEN := SanitizeVisualPositivePrompt(char.VisibilityProfile.AppearanceNotesEN); notesEN != "" {
		addPart(notesEN)
	} else if notes := strings.TrimSpace(char.VisibilityProfile.AppearanceNotes); notes != "" && notes != "一般長相" {
		addPart(notes)
	} else {
		addPart("simple practical medieval traveler attire")
	}

	for _, eq := range char.VisibilityProfile.VisibleEquipment.ActiveValues() {
		mapped := ""
		for _, pair := range medievalEquipmentTagTable {
			if strings.Contains(eq, pair.Keyword) {
				mapped = pair.English
				break
			}
		}
		if mapped == "" && wp != nil {
			for _, pair := range wp.VisualPipeline.AvatarChangeDeltas {
				if pair.Keyword != "" && strings.Contains(eq, pair.Keyword) {
					mapped = pair.English
					break
				}
			}
		}
		if mapped != "" {
			addPart(mapped)
		} else {
			addPart(eq)
		}
	}

	return strings.Join(parts, ", ")
}

// isDefaultHumanEarClause returns true for phrases that mention ordinary human ears in positive
// prompts, which paradoxically trigger pointed/elf-ear bias in fantasy diffusion checkpoints.
func isDefaultHumanEarClause(clause string) bool {
	lower := strings.ToLower(strings.TrimSpace(clause))
	return lower == "rounded human ears" || lower == "human ears" || lower == "round human ears"
}

// appendMissingVisualTraits merges base prompt, mandatory race traits, and structured immutable
// traits with full cross-clause deduplication while stripping default human ear phrases.
func appendMissingVisualTraits(base string, mandatoryTraits string, structuredTraits []string) string {
	var out []string
	seen := make(map[string]struct{})
	addClause := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			clean := strings.TrimSpace(part)
			if clean == "" || isDefaultHumanEarClause(clean) {
				continue
			}
			key := strings.ToLower(clean)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, clean)
		}
	}

	addClause(base)
	if mandatoryTraits != "" {
		addClause(mandatoryTraits)
	}
	for _, tr := range structuredTraits {
		addClause(tr)
	}
	return strings.Join(out, ", ")
}

// BuildRaceNegativePromptWithWorld returns race-specific negative prompt tokens so non-elf
// humanoid races (such as humans, dwarves, dragonborn, starborn) do not sprout pointed elf ears
// in medieval fantasy diffusion models.
func BuildRaceNegativePromptWithWorld(race string, profile *domain.AppearanceProfile, entityKind string, wp *domain.WorldPack) string {
	if entityKind == domain.NPCEntityKindCreature || (wp != nil && wp.IsCreatureRace(race)) {
		return ""
	}
	if profile != nil && profile.FacialFeatures != nil {
		switch strings.ToLower(strings.TrimSpace(profile.FacialFeatures.EarShape)) {
		case "elf_long_pointed", "half_elf_soft_pointed", "orc_notched_pointed":
			return ""
		}
	}
	raceKey := strings.ToLower(strings.TrimSpace(race))
	var traitsCheck string
	if wp != nil {
		if r, ok := wp.FindRace(race); ok {
			if r.IsCreature() {
				return ""
			}
			raceKey = strings.ToLower(strings.TrimSpace(r.Key))
			traitsCheck = strings.ToLower(r.MandatoryVisualTraitsEN + " " + r.VisualPromptEN + " " + r.Label)
		}
	}
	if raceKey == "elf" || raceKey == "half_elf" || raceKey == "orc" ||
		strings.Contains(raceKey, "elf") || strings.Contains(raceKey, "精靈") || strings.Contains(raceKey, "獸人") {
		return ""
	}
	if profile != nil && len(profile.CustomTraitsEN) > 0 {
		traitsCheck = strings.TrimSpace(traitsCheck + " " + strings.ToLower(strings.Join(profile.CustomTraitsEN, " ")))
	}
	for _, cue := range []string{"pointed ear", "elf ear", "long ear", "animal ear", "fox ear", "cat ear", "wolf ear", "rabbit ear", "beastkin", "kemonomimi"} {
		if strings.Contains(traitsCheck, cue) {
			return ""
		}
	}
	return "pointed ears, elf ears, long ears, fairy ears, animal ears"
}
