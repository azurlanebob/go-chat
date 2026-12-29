package director

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// ErrLLMUnavailable indicates all configured LLM providers are unavailable or disabled
// and advanced narrative character creation cannot proceed without degraded rules.
var ErrLLMUnavailable = errors.New("llm_unavailable")

var (
	snakeKeySanitizer  = regexp.MustCompile(`[^a-z0-9_]+`)
	cameraTermsPattern = regexp.MustCompile(`(?i)\b(camera|dslr|lens|bokeh|aperture|shutter|iso\s*\d+|35mm\s*lens|50mm|85mm)\b`)
)

// CharacterCreationOverrides carries fields the player explicitly touched in the quick form.
type CharacterCreationOverrides struct {
	Race               string   `json:"race,omitempty"`
	Gender             string   `json:"gender,omitempty"`
	BodyType           string   `json:"body_type,omitempty"`
	AppearanceTemplate string   `json:"appearance_template,omitempty"`
	VisibleEquipment   []string `json:"visible_equipment,omitempty"`
}

// CharacterCreationParseRequest is sent by laravel-api to parse free-text character creation.
type CharacterCreationParseRequest struct {
	WorldID             string                     `json:"world_id"`
	Description         string                     `json:"description"`
	Locale              string                     `json:"locale"`
	CustomRaceRequested bool                       `json:"custom_race_requested"`
	ExplicitOverrides   CharacterCreationOverrides `json:"explicit_overrides"`
}

// ParsedCreationItem describes a single starting item extracted by AI prior to Layer 1 tier gating.
type ParsedCreationItem struct {
	Name              string            `json:"name"`
	NameEN            string            `json:"name_en"`
	Translations      map[string]string `json:"translations,omitempty"`
	Category          string            `json:"category"`  // weapon | armor | heirloom | material | consumable | narrative
	Placement         string            `json:"placement"` // equipped | carried
	RequestedTier     int               `json:"requested_tier"`
	IsHeirloom        bool              `json:"is_heirloom,omitempty"`
	BaseValueCopper   int64             `json:"base_value_copper,omitempty"`
	DowngradedName    string            `json:"downgraded_name,omitempty"`
	DowngradedNameEN  string            `json:"downgraded_name_en,omitempty"`
	WasDowngraded     bool              `json:"was_downgraded"`
	DowngradeReason   string            `json:"downgrade_reason,omitempty"`
}

// ParsedCreationWealthNote represents a promissory note or guild deed mentioned in background.
type ParsedCreationWealthNote struct {
	Name         string            `json:"name"`
	NameEN       string            `json:"name_en"`
	Translations map[string]string `json:"translations,omitempty"`
	ValueCopper  int64             `json:"value_copper"`
}

// UnmarshalJSON accepts either a structured object or a plain string note from LLMs.
func (n *ParsedCreationWealthNote) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		n.Name = s
		n.NameEN = s
		n.ValueCopper = 0
		return nil
	}
	type alias ParsedCreationWealthNote
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*n = ParsedCreationWealthNote(a)
	return nil
}

// ParsedCreationWealth represents extracted starting wealth in canonical base currency units.
type ParsedCreationWealth struct {
	Mentioned   bool                       `json:"mentioned"`
	TotalCopper int64                      `json:"total_copper"`
	Notes       []ParsedCreationWealthNote `json:"notes,omitempty"`
}

// UnmarshalJSON tolerates LLMs returning wealth.notes as either an array of objects,
// an array of strings, or a single string.
func (w *ParsedCreationWealth) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var raw struct {
		Mentioned   bool            `json:"mentioned"`
		TotalCopper int64           `json:"total_copper"`
		Notes       json.RawMessage `json:"notes"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	w.Mentioned = raw.Mentioned
	w.TotalCopper = raw.TotalCopper
	w.Notes = nil
	notesRaw := strings.TrimSpace(string(raw.Notes))
	if notesRaw == "" || notesRaw == "null" {
		return nil
	}
	if strings.HasPrefix(notesRaw, "\"") {
		var single ParsedCreationWealthNote
		if err := json.Unmarshal(raw.Notes, &single); err != nil {
			return err
		}
		if single.Name != "" {
			w.Notes = []ParsedCreationWealthNote{single}
		}
		return nil
	}
	var list []ParsedCreationWealthNote
	if err := json.Unmarshal(raw.Notes, &list); err != nil {
		return err
	}
	for _, item := range list {
		if strings.TrimSpace(item.Name) != "" || strings.TrimSpace(item.NameEN) != "" {
			w.Notes = append(w.Notes, item)
		}
	}
	return nil
}

// ParsedCreationTrait represents a hidden starting skill or passive trait (max 2 enforced by Layer 1).
type ParsedCreationTrait struct {
	Type    string `json:"type"` // skill | passive
	Value   string `json:"value"`
	ValueEN string `json:"value_en,omitempty"`
	Note    string `json:"note,omitempty"`
}

// CharacterCreationParseResult is returned to laravel-api for deterministic Layer 1 policy gating.
type CharacterCreationParseResult struct {
	Status                 string               `json:"status"` // ok | rejected
	ReasonCode             string               `json:"reason_code,omitempty"`
	Message                string               `json:"message,omitempty"`
	WorldID                string               `json:"world_id"`
	Locale                 string               `json:"locale"`
	CharacterName          string               `json:"character_name"`
	Race                   string               `json:"race"`
	CustomRace             *domain.WorldRace    `json:"custom_race,omitempty"`
	Gender                 string               `json:"gender"`
	BodyType               string               `json:"body_type"`
	AppearanceNotes        string               `json:"appearance_notes"`
	AppearanceNotesEN      string               `json:"appearance_notes_en"`
	AppearanceTranslations map[string]string    `json:"appearance_translations"`
	OriginLabel            string               `json:"origin_label"`
	OriginNote             string               `json:"origin_note,omitempty"`
	Equipment              []ParsedCreationItem `json:"equipment"`
	Wealth                 ParsedCreationWealth         `json:"wealth"`
	Traits                 []ParsedCreationTrait        `json:"traits"`
	AttributeHints         map[string]any               `json:"attribute_hints,omitempty"`
	AppearanceProfile      *domain.AppearanceProfile    `json:"appearance_profile,omitempty"`
	MutableAppearance      *domain.MutableAppearanceState `json:"mutable_appearance,omitempty"`
}

type rawLLMCreationPayload struct {
	OutOfWorld             bool                           `json:"out_of_world"`
	RejectionReason        string                         `json:"rejection_reason"`
	CharacterName          string                         `json:"character_name"`
	Race                   string                         `json:"race"`
	CustomRace             *rawLLMCustomRace              `json:"custom_race"`
	Gender                 string                         `json:"gender"`
	BodyType               string                         `json:"body_type"`
	AppearanceNotes        string                         `json:"appearance_notes"`
	AppearanceNotesEN      string                         `json:"appearance_notes_en"`
	AppearanceTranslations map[string]string              `json:"appearance_translations"`
	OriginLabel            string                         `json:"origin_label"`
	OriginNote             string                         `json:"origin_note"`
	Equipment              []ParsedCreationItem           `json:"equipment"`
	Wealth                 ParsedCreationWealth           `json:"wealth"`
	Traits                 []ParsedCreationTrait          `json:"traits"`
	AttributeHints         map[string]any                 `json:"attribute_hints,omitempty"`
	AppearanceProfile      *domain.AppearanceProfile      `json:"appearance_profile,omitempty"`
	MutableAppearance      *domain.MutableAppearanceState `json:"mutable_appearance,omitempty"`
}

type rawLLMCustomRace struct {
	IsValidSpecies          bool              `json:"is_valid_species"`
	Key                     string            `json:"key"`
	Label                   string            `json:"label"`
	PublicDescription       string            `json:"public_description"`
	VisualTraits            string            `json:"visual_traits"`
	VisualPromptEN          string            `json:"visual_prompt_en"`
	MandatoryVisualTraitsEN string            `json:"mandatory_visual_traits_en"`
	HeightRangeCM           [2]int            `json:"height_range_cm"`
	WeightRangeKG           [2]int            `json:"weight_range_kg"`
	AttributeRanges         map[string][2]int `json:"attribute_ranges"`
	SkinToneRange           []string          `json:"skin_tone_range"`
	NaturalLifespanYears    int               `json:"natural_lifespan_years"`
	Translations            map[string]string `json:"translations"`
}

// ParseCharacterCreation uses the configured LLM chain to semantically translate natural-language
// character creation input into structured, world-compliant fields. Returns ErrLLMUnavailable if
// the LLM chain is disabled or completely unreachable (no simplified rule-based fallback).
func (d *SceneDirector) ParseCharacterCreation(ctx context.Context, req CharacterCreationParseRequest) (*CharacterCreationParseResult, error) {
	desc := strings.TrimSpace(req.Description)
	if desc == "" {
		return nil, fmt.Errorf("description is required")
	}
	if utf8.RuneCountInString(desc) > 2000 {
		return nil, fmt.Errorf("description exceeds 2000 characters")
	}

	locale := domain.NormalizeLocale(req.Locale)
	worldID := strings.TrimSpace(req.WorldID)
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	wp := d.resolveWorldPack(ctx, worldID)

	// Fast deterministic WorldPack guardrail before spending LLM tokens
	if wp.IsOutOfWorldText(desc) {
		return &CharacterCreationParseResult{
			Status:     "rejected",
			ReasonCode: "OUT_OF_WORLD_CONCEPT",
			Message:    buildOutOfWorldRejectionMessage(wp, locale),
			WorldID:    wp.ID,
			Locale:     locale,
		}, nil
	}

	if d.completer == nil {
		return nil, ErrLLMUnavailable
	}

	sysPrompt, userPrompt := buildCharacterCreationPrompts(wp, req, locale, desc)

	var (
		parsed  *rawLLMCreationPayload
		lastErr error
	)
	attemptPrompt := userPrompt
	callCtx := WithOllamaFormat(ctx, "json")
	for attempt := 0; attempt < 2; attempt++ {
		meta := &LLMCallMeta{}
		attemptCtx := WithLLMCallMeta(callCtx, meta)
		started := time.Now()
		raw, err := d.completer.Complete(attemptCtx, sysPrompt, attemptPrompt)
		elapsedMs := time.Since(started).Milliseconds()
		if err != nil {
			d.recordLLMLogFromMeta(wp.ID, "", "creation_parser", "", meta, sysPrompt+"\n\n"+attemptPrompt, "", "error", err, elapsedMs)
			return nil, fmt.Errorf("%w: %v", ErrLLMUnavailable, err)
		}
		p, err := parseRawLLMCreationJSON(raw)
		if err == nil {
			d.recordLLMLogFromMeta(wp.ID, "", "creation_parser", "", meta, sysPrompt+"\n\n"+attemptPrompt, raw, "ok", nil, elapsedMs)
			parsed = p
			break
		}
		d.recordLLMLogFromMeta(wp.ID, "", "creation_parser", "", meta, sysPrompt+"\n\n"+attemptPrompt, raw, "parse_error", err, elapsedMs)
		lastErr = err
		attemptPrompt = fmt.Sprintf("%s\n\n[Validation Error on previous JSON — fix and output ONLY valid JSON]: %s", userPrompt, err.Error())
	}
	if parsed == nil {
		return nil, fmt.Errorf("%w: invalid llm creation output: %v", ErrLLMUnavailable, lastErr)
	}

	return normalizeCreationParseResult(wp, req, locale, parsed), nil
}

func buildCharacterCreationPrompts(
	wp *domain.WorldPack,
	req CharacterCreationParseRequest,
	locale, desc string,
) (string, string) {
	var raceList []string
	for _, r := range wp.Races {
		raceList = append(raceList, fmt.Sprintf("%s (key=%s)", r.Label, r.Key))
	}
	var genderList []string
	for _, g := range wp.StartingCharacterPolicy.Genders {
		genderList = append(genderList, g.Label)
	}
	var bodyList []string
	for _, b := range wp.StartingCharacterPolicy.BodyTypes {
		bodyList = append(bodyList, b.Label)
	}
	maxTier := wp.StartingCharacterPolicy.MaxStartingEquipmentTier
	if maxTier <= 0 {
		maxTier = 1
	}
	maxTraits := wp.StartingCharacterPolicy.MaxStartingTraits
	if maxTraits <= 0 {
		maxTraits = 2
	}

	sysPrompt := fmt.Sprintf(`You are the Narrative Character Creation Interpreter for the world %q (genre: %s).
World lore: %s
Forbidden out-of-world concepts: %s

Your job is to parse a player's natural-language traveler description into strictly valid JSON.
RULES:
1. OUT-OF-WORLD GUARD: If the description contains modern technology, sci-fi elements, fourth-wall jokes, or anything violating the world's lore/forbidden concepts, set "out_of_world": true and explain gently in the user's locale (%s) in "rejection_reason".
2. PERSONAL NAME: Only extract "character_name" if the player explicitly states a name (e.g. "我叫亞瑟" / "My name is Arthur"). Otherwise set "".
3. RACE & ANTI-POLLUTION:
   - Existing world races: [%s].
   - If the player matches or refers to an existing race (or a clear synonym/translation like vampire/elf/dwarf), map "race" to that existing label and set "custom_race": null.
   - Only if the description clearly defines a genuinely new, world-fitting fantasy SPECIES/RACE (NOT a personal title, occupation, or backstory persona like "北境失憶王子", "流亡騎士", or meme/joke words) AND it is not a duplicate of existing races, populate "custom_race" with "is_valid_species": true, snake_case "key", canonical zh-TW "label", "public_description", "visual_traits", "visual_prompt_en", and "translations" for ALL 11 locales (en, zh-TW, zh-CN, ja, ko, es, pt-BR, fr, de, ru, id).
   - If no valid race can be recognized or it is overly personalized, leave "race": "" and "custom_race": null (the system defaults to %q).
4. PUBLIC APPEARANCE ONLY:
   - "appearance_notes_en" MUST describe ONLY first-glance visible features (clothing, hair, build, demeanor, scars, visible gear). NEVER mention the character's hidden personal name, exact age, hidden skills, or camera/DSLR/lens terms.
   - "appearance_notes" must be in locale %s (%s).
   - "appearance_translations" must include at least "en" and %q (and ideally all 11 supported locales).
5. EQUIPMENT, HEIRLOOMS & TIER DOWNGRADE:
   - Max starting COMBAT equipment tier is %d (Tier 1 = mundane/ordinary starting weapons & armor).
   - For each item mentioned, set "placement" to "equipped" (worn or held visibly in hand/belt) or "carried" (tucked in pouch/pack/pocket, hidden at first glance).
   - **HEIRLOOMS / KEEPSAKES EXCEPTION**: High-value family heirlooms, keepsakes, signet rings, jewelry, or sentimental tokens (e.g. 傳家寶 / 祖傳玉佩 / 家族紋章戒 worth 100 gold) are NOT combat super-weapons! Set "category": "heirloom", "is_heirloom": true, "was_downgraded": false, and set "base_value_copper" (1 Gold = 10,000 copper, 100 Gold = 1,000,000 copper). Do NOT downgrade heirlooms and do NOT double-count their appraised value inside "wealth.total_copper" (only put liquid coins in "wealth.total_copper").
   - If a COMBAT weapon or armor exceeds Tier %d (e.g. mythical/legendary/high-magic gear like 破滅聖劍/神器/dragon-slaying blade), set "requested_tier" >= 2, "was_downgraded": true, and provide a grounded Tier-%d mundane equivalent in "downgraded_name" (locale %s) and "downgraded_name_en" (English).
6. WEALTH (NO HARD CAP):
   - 1 Gold = 10,000 copper, 1 Silver = 100 copper, 1 Copper = 1.
   - If wealth or noble/merchant fortune is described, set "wealth.mentioned": true and compute "total_copper" (no cap!). If promissory notes or guild deeds are mentioned, put them in "wealth.notes". If wealth is not mentioned, set "wealth.mentioned": false and "total_copper": 0.
7. STARTING TRAITS (HIDDEN FROM NPCs):
   - Extract at most %d grounded starting "traits" (type "skill" or "passive"). Keep concise.
8. ATTRIBUTE HINTS & IMMUTABLE vs MUTABLE APPEARANCE DETAILS:
   - "attribute_hints": optional relative inclinations for "strength", "constitution", "agility", "magic" using "low", "below_average", "average", "high", "peak".
   - "appearance_profile" (STRICTLY immutable congenital features—NO hair color/length, NO scars, NO tattoos, NO clothing):
     * "skin_tone_code": choose from tone_01..tone_10 (or orc_pale_sage..orc_dark_iron / scale_ivory..scale_obsidian / astral_pale).
     * "facial_features": match standard enums (face_shape, eyebrow_shape, eye_size, eye_shape, eye_color, nose_shape, lip_shape, chin_jaw_shape, ear_shape, innate_marks).
     * "body_features": match standard enums (body_build, shoulder_width, chest_size, waist_hip_ratio, limb_proportion, tail_style if tailed, birthmarks).
     * "custom_traits_en": if the player explicitly described a congenital detail NOT fitting standard enums (e.g. "golden ring around left iris"), add concise English visual phrase(s) here instead of forcing an ill-fitting enum.
   - "mutable_appearance" (<= T variable features: hair_color, hair_length, hair_texture, facial_hair, scars, tattoos, custom_mutable_traits_en).
   - If creating a valid "custom_race", also provide balanced "height_range_cm", "weight_range_kg", "attribute_ranges" (each 0-95, max ~220 median total, at least one weakness), "mandatory_visual_traits_en", and "natural_lifespan_years".

Output ONLY valid JSON matching this schema:
{
  "out_of_world": false,
  "rejection_reason": "",
  "character_name": "",
  "race": "",
  "custom_race": null,
  "gender": "未指定",
  "body_type": "一般體型",
  "appearance_notes": "",
  "appearance_notes_en": "",
  "appearance_translations": {"en": "", "zh-TW": ""},
  "origin_label": "旅人",
  "origin_note": "",
  "equipment": [
    {
      "name": "",
      "name_en": "",
      "translations": {"en": "", "zh-TW": ""},
      "category": "weapon|armor|heirloom|material|consumable|narrative",
      "placement": "equipped|carried",
      "requested_tier": 1,
      "is_heirloom": false,
      "base_value_copper": 0,
      "downgraded_name": "",
      "downgraded_name_en": "",
      "was_downgraded": false,
      "downgrade_reason": ""
    }
  ],
  "wealth": {
    "mentioned": false,
    "total_copper": 0,
    "notes": []
  },
  "traits": [
    {"type": "skill|passive", "value": "", "value_en": "", "note": ""}
  ]
}`,
		wp.DisplayName, wp.Genre,
		wp.GenreRules.WorldPrompt,
		strings.Join(wp.GenreRules.ForbiddenConcepts, ", "),
		locale,
		strings.Join(raceList, ", "),
		wp.DefaultRaceLabel(),
		domain.LocaleDisplayName(locale), locale, locale,
		maxTier, maxTier, maxTier, locale,
		maxTraits,
	)

	var ub strings.Builder
	ub.WriteString(fmt.Sprintf("Target UI Locale: %s (%s)\n", domain.LocaleDisplayName(locale), locale))
	ub.WriteString(fmt.Sprintf("Allowed Genders: [%s]\n", strings.Join(genderList, ", ")))
	ub.WriteString(fmt.Sprintf("Allowed Body Types: [%s]\n", strings.Join(bodyList, ", ")))
	ub.WriteString(fmt.Sprintf("Custom Race Mode Requested: %v\n", req.CustomRaceRequested))
	if req.ExplicitOverrides.Race != "" || req.ExplicitOverrides.Gender != "" || req.ExplicitOverrides.BodyType != "" {
		ub.WriteString(fmt.Sprintf("Player Manual Top-Form Selections (prefer these if set): race=%q gender=%q body_type=%q\n",
			req.ExplicitOverrides.Race, req.ExplicitOverrides.Gender, req.ExplicitOverrides.BodyType))
	}
	ub.WriteString("\nPlayer Free-Text Description:\n")
	ub.WriteString(desc)

	return sysPrompt, ub.String()
}

func parseRawLLMCreationJSON(raw string) (*rawLLMCreationPayload, error) {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty json object")
	}
	var payload rawLLMCreationPayload
	if err := json.Unmarshal([]byte(cleaned), &payload); err != nil {
		return nil, err
	}
	return &payload, nil
}

func normalizeCreationParseResult(
	wp *domain.WorldPack,
	req CharacterCreationParseRequest,
	locale string,
	raw *rawLLMCreationPayload,
) *CharacterCreationParseResult {
	// Secondary out-of-world validation across generated text
	combinedCheck := strings.Join([]string{
		raw.RejectionReason,
		raw.AppearanceNotes,
		raw.AppearanceNotesEN,
		raw.OriginLabel,
		raw.CharacterName,
	}, " ")
	if raw.OutOfWorld || wp.IsOutOfWorldText(combinedCheck) {
		msg := strings.TrimSpace(raw.RejectionReason)
		if msg == "" {
			msg = buildOutOfWorldRejectionMessage(wp, locale)
		}
		return &CharacterCreationParseResult{
			Status:     "rejected",
			ReasonCode: "OUT_OF_WORLD_CONCEPT",
			Message:    msg,
			WorldID:    wp.ID,
			Locale:     locale,
		}
	}

	charName := strings.TrimSpace(raw.CharacterName)
	if charName == wp.ActorFallbackLabel() || strings.EqualFold(charName, wp.DefaultActorLabelEN) {
		charName = ""
	}
	if len([]rune(charName)) > 64 {
		charName = string([]rune(charName)[:64])
	}

	// Race resolution & deduplication against WorldPack.Races
	resolvedRace := wp.DefaultRaceLabel()
	var customRace *domain.WorldRace

	overrideRace := strings.TrimSpace(req.ExplicitOverrides.Race)
	if !req.CustomRaceRequested && overrideRace != "" {
		if matched, ok := wp.FindRace(overrideRace); ok {
			resolvedRace = matched.Label
		}
	} else {
		if matched, ok := wp.FindRace(raw.Race); ok {
			resolvedRace = matched.Label
		} else if raw.CustomRace != nil && raw.CustomRace.IsValidSpecies {
			candidate := sanitizeCustomRace(wp, raw.CustomRace, locale)
			if candidate != nil {
				if matchedExisting, ok := wp.FindRace(candidate.Label); ok {
					resolvedRace = matchedExisting.Label
				} else if matchedByKey, ok := wp.FindRace(candidate.Key); ok {
					resolvedRace = matchedByKey.Label
				} else {
					resolvedRace = candidate.Label
					customRace = candidate
				}
			}
		}
	}

	// Gender & BodyType normalization
	resolvedGender := normalizePolicyOptionLabel(
		firstNonEmptyStr(req.ExplicitOverrides.Gender, raw.Gender),
		wp.StartingCharacterPolicy.Genders,
		"未指定",
	)
	resolvedBody := normalizePolicyOptionLabel(
		firstNonEmptyStr(req.ExplicitOverrides.BodyType, raw.BodyType),
		wp.StartingCharacterPolicy.BodyTypes,
		"一般體型",
	)

	// Appearance notes (Canonical English + localized + translation cache), scrubbed of camera terms & secret name
	appEN := sanitizeAppearanceEN(raw.AppearanceNotesEN, charName, wp)
	appLocal := strings.TrimSpace(raw.AppearanceNotes)
	if appLocal == "" {
		appLocal = appEN
	}
	if appLocal == "" {
		appLocal = wp.AppearanceNotesFallback()
	}
	if appEN == "" {
		appEN = "ordinary medieval traveler appearance"
	}
	translations := make(map[string]string, len(domain.SupportedLocales))
	for k, v := range raw.AppearanceTranslations {
		normLoc := domain.NormalizeLocale(k)
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			translations[normLoc] = stripHiddenName(trimmed, charName)
		}
	}
	translations["en"] = appEN
	translations[locale] = stripHiddenName(appLocal, charName)

	originLabel := strings.TrimSpace(raw.OriginLabel)
	if originLabel == "" {
		originLabel = wp.OriginFallbackLabel()
	}

	// Normalize equipment items (Layer 1 in laravel-api still authoritatively enforces tier caps)
	items := make([]ParsedCreationItem, 0, len(raw.Equipment))
	for _, eq := range raw.Equipment {
		if wp.IsOutOfWorldText(eq.Name + " " + eq.NameEN + " " + eq.DowngradedName) {
			return &CharacterCreationParseResult{
				Status:     "rejected",
				ReasonCode: "OUT_OF_WORLD_CONCEPT",
				Message:    buildOutOfWorldRejectionMessage(wp, locale),
				WorldID:    wp.ID,
				Locale:     locale,
			}
		}
		cleanName := strings.TrimSpace(eq.Name)
		cleanEN := strings.TrimSpace(eq.NameEN)
		if cleanName == "" && cleanEN == "" {
			continue
		}
		if cleanName == "" {
			cleanName = cleanEN
		}
		if cleanEN == "" {
			cleanEN = cleanName
		}
		placement := strings.ToLower(strings.TrimSpace(eq.Placement))
		if placement != "equipped" && placement != "carried" {
			placement = "equipped"
		}
		category := strings.ToLower(strings.TrimSpace(eq.Category))
		switch category {
		case "weapon", "armor", "heirloom", "material", "consumable", "narrative":
		default:
			category = "narrative"
		}
		isHeirloom := eq.IsHeirloom || category == "heirloom" || isHeirloomNameHint(cleanName+" "+cleanEN)
		if isHeirloom && category != "weapon" && category != "armor" {
			category = "heirloom"
		}
		tier := eq.RequestedTier
		if tier <= 0 {
			tier = 1
		}
		baseVal := eq.BaseValueCopper
		if baseVal < 0 {
			baseVal = 0
		}
		wasDowngraded := !isHeirloom && (eq.WasDowngraded || tier > wp.StartingCharacterPolicy.MaxStartingEquipmentTier)
		downgradedName := strings.TrimSpace(eq.DowngradedName)
		downgradedNameEN := strings.TrimSpace(eq.DowngradedNameEN)
		downgradeReason := strings.TrimSpace(eq.DowngradeReason)
		if isHeirloom {
			wasDowngraded = false
			downgradedName = ""
			downgradedNameEN = ""
			downgradeReason = ""
		}
		tr := make(map[string]string)
		for k, v := range eq.Translations {
			if strings.TrimSpace(v) != "" {
				tr[domain.NormalizeLocale(k)] = strings.TrimSpace(v)
			}
		}
		tr["en"] = cleanEN
		tr[locale] = cleanName
		items = append(items, ParsedCreationItem{
			Name:             cleanName,
			NameEN:           cleanEN,
			Translations:     tr,
			Category:         category,
			Placement:        placement,
			RequestedTier:    tier,
			IsHeirloom:       isHeirloom,
			BaseValueCopper:  baseVal,
			DowngradedName:   downgradedName,
			DowngradedNameEN: downgradedNameEN,
			WasDowngraded:    wasDowngraded,
			DowngradeReason:  downgradeReason,
		})
	}

	wealth := raw.Wealth
	if wealth.TotalCopper < 0 {
		wealth.TotalCopper = 0
	}

	maxTraits := wp.StartingCharacterPolicy.MaxStartingTraits
	if maxTraits <= 0 {
		maxTraits = 2
	}
	traits := make([]ParsedCreationTrait, 0, maxTraits)
	for _, tr := range raw.Traits {
		val := strings.TrimSpace(tr.Value)
		if val == "" || wp.IsOutOfWorldText(val) {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(tr.Type))
		if kind != "skill" && kind != "passive" {
			kind = "passive"
		}
		traits = append(traits, ParsedCreationTrait{
			Type:    kind,
			Value:   val,
			ValueEN: strings.TrimSpace(tr.ValueEN),
			Note:    strings.TrimSpace(tr.Note),
		})
		if len(traits) >= maxTraits {
			break
		}
	}

	var matchedRaceRec domain.WorldRace
	if r, ok := wp.FindRace(resolvedRace); ok {
		matchedRaceRec = r
	} else if customRace != nil {
		matchedRaceRec = *customRace
	}
	normAppProfile, normMutable := domain.RollAppearanceProfile(
		matchedRaceRec,
		domain.NPCEntityKindSentient,
		resolvedGender,
		resolvedBody,
		appLocal,
		0,
		resolvedRace+"|"+resolvedGender+"|"+resolvedBody+"|"+appEN,
		sanitizeParsedAppearanceProfile(wp, raw.AppearanceProfile),
		sanitizeParsedMutableAppearance(wp, raw.MutableAppearance),
	)

	return &CharacterCreationParseResult{
		Status:                 "ok",
		WorldID:                wp.ID,
		Locale:                 locale,
		CharacterName:          charName,
		Race:                   resolvedRace,
		CustomRace:             customRace,
		Gender:                 resolvedGender,
		BodyType:               resolvedBody,
		AppearanceNotes:        stripHiddenName(appLocal, charName),
		AppearanceNotesEN:      appEN,
		AppearanceTranslations: translations,
		OriginLabel:            originLabel,
		OriginNote:             strings.TrimSpace(raw.OriginNote),
		Equipment:              items,
		Wealth:                 wealth,
		Traits:                 traits,
		AttributeHints:         raw.AttributeHints,
		AppearanceProfile:      &normAppProfile,
		MutableAppearance:      &normMutable,
	}
}

func sanitizeCustomRace(wp *domain.WorldPack, raw *rawLLMCustomRace, locale string) *domain.WorldRace {
	if raw == nil || !raw.IsValidSpecies {
		return nil
	}
	label := strings.TrimSpace(raw.Label)
	if label == "" || utf8.RuneCountInString(label) > 24 {
		return nil
	}
	if wp.IsOutOfWorldText(label + " " + raw.PublicDescription + " " + raw.VisualPromptEN) {
		return nil
	}
	// Reject overly personalized character titles disguised as races
	disallowedPersonaHints := []string{"王子", "公主", "國王", "皇后", "失憶", "勇者", "魔王", "主角", "prince", "princess", "amnesiac", "chosen one"}
	lowerAll := strings.ToLower(label + " " + raw.Key)
	for _, hint := range disallowedPersonaHints {
		if strings.Contains(lowerAll, hint) {
			return nil
		}
	}

	key := strings.ToLower(strings.TrimSpace(raw.Key))
	key = strings.ReplaceAll(key, "-", "_")
	key = strings.ReplaceAll(key, " ", "_")
	key = snakeKeySanitizer.ReplaceAllString(key, "")
	key = strings.Trim(key, "_")
	if key == "" || key == "custom" || key == "human" {
		return nil
	}

	visualPromptEN := cameraTermsPattern.ReplaceAllString(strings.TrimSpace(raw.VisualPromptEN), "")
	visualPromptEN = strings.TrimSpace(visualPromptEN)
	if visualPromptEN == "" {
		visualPromptEN = "fantasy humanoid traveler"
	}

	translations := make(map[string]string, len(domain.SupportedLocales))
	for k, v := range raw.Translations {
		if strings.TrimSpace(v) != "" {
			translations[domain.NormalizeLocale(k)] = strings.TrimSpace(v)
		}
	}
	if translations["zh-TW"] == "" {
		translations["zh-TW"] = label
	}
	if translations["en"] == "" {
		translations["en"] = strings.ReplaceAll(key, "_", " ")
	}
	for _, loc := range domain.SupportedLocales {
		if translations[loc] == "" {
			if loc == locale && label != "" {
				translations[loc] = label
			} else {
				translations[loc] = translations["en"]
			}
		}
	}

	raceSpec := &domain.WorldRace{
		Key:                     key,
		Label:                   label,
		Playable:                domain.BoolPtr(true),
		EntityKind:              domain.NPCEntityKindSentient,
		HeightRangeCM:           raw.HeightRangeCM,
		WeightRangeKG:           raw.WeightRangeKG,
		AttributeRanges:         raw.AttributeRanges,
		MandatoryVisualTraitsEN: SanitizeImmutableSeedPrompt(raw.MandatoryVisualTraitsEN),
		SkinToneRange:           raw.SkinToneRange,
		NaturalLifespanYears:    raw.NaturalLifespanYears,
		Translations:            translations,
		PublicDescription:       fallbackStr(strings.TrimSpace(raw.PublicDescription), label),
		VisualTraits:            fallbackStr(strings.TrimSpace(raw.VisualTraits), strings.TrimSpace(raw.PublicDescription)),
		VisualPromptEN:          visualPromptEN,
	}
	domain.EnforceCustomRaceBalance(raceSpec)
	return raceSpec
}

func sanitizeParsedAppearanceProfile(wp *domain.WorldPack, raw *domain.AppearanceProfile) *domain.AppearanceProfile {
	if raw == nil {
		return nil
	}
	cp := *raw
	var cleanCustom []string
	for _, ct := range raw.CustomTraitsEN {
		if wp != nil && wp.IsOutOfWorldText(ct) {
			continue
		}
		cleaned := SanitizeImmutableSeedPrompt(ct)
		if cleaned != "" {
			cleanCustom = append(cleanCustom, cleaned)
		}
	}
	cp.CustomTraitsEN = cleanCustom
	return &cp
}

func sanitizeParsedMutableAppearance(wp *domain.WorldPack, raw *domain.MutableAppearanceState) *domain.MutableAppearanceState {
	if raw == nil {
		return nil
	}
	cp := *raw
	var cleanScars, cleanTattoos, cleanCustom []string
	for _, s := range raw.Scars {
		if wp != nil && wp.IsOutOfWorldText(s) {
			continue
		}
		if c := SanitizeVisualPositivePrompt(s); c != "" {
			cleanScars = append(cleanScars, c)
		}
	}
	for _, t := range raw.Tattoos {
		if wp != nil && wp.IsOutOfWorldText(t) {
			continue
		}
		if c := SanitizeVisualPositivePrompt(t); c != "" {
			cleanTattoos = append(cleanTattoos, c)
		}
	}
	for _, cm := range raw.CustomMutableTraitsEN {
		if wp != nil && wp.IsOutOfWorldText(cm) {
			continue
		}
		if c := SanitizeVisualPositivePrompt(cm); c != "" {
			cleanCustom = append(cleanCustom, c)
		}
	}
	cp.Scars = cleanScars
	cp.Tattoos = cleanTattoos
	cp.CustomMutableTraitsEN = cleanCustom
	return &cp
}

func normalizePolicyOptionLabel(candidate string, options []domain.WorldPolicyOption, fallback string) string {
	trimmed := strings.TrimSpace(candidate)
	if trimmed == "" {
		return fallback
	}
	for _, opt := range options {
		if strings.EqualFold(opt.Label, trimmed) || strings.EqualFold(opt.Key, trimmed) {
			return opt.Label
		}
		for _, tr := range opt.Translations {
			if strings.EqualFold(strings.TrimSpace(tr), trimmed) {
				return opt.Label
			}
		}
	}
	return fallback
}

func sanitizeAppearanceEN(rawEN, hiddenName string, wp *domain.WorldPack) string {
	cleaned := cameraTermsPattern.ReplaceAllString(strings.TrimSpace(rawEN), "")
	cleaned = stripHiddenName(cleaned, hiddenName)
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		return ""
	}
	if wp != nil && wp.IsOutOfWorldText(cleaned) {
		return ""
	}
	return cleaned
}

func stripHiddenName(text, hiddenName string) string {
	if strings.TrimSpace(text) == "" || len([]rune(strings.TrimSpace(hiddenName))) < 2 {
		return text
	}
	return replaceCaseInsensitive(text, strings.TrimSpace(hiddenName), "traveler")
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func buildOutOfWorldRejectionMessage(wp *domain.WorldPack, locale string) string {
	switch locale {
	case "en":
		return fmt.Sprintf("This description contains elements that do not belong in the world of %s. Please revise your traveler's story to fit its lore.", wp.DisplayName)
	case "zh-CN":
		return fmt.Sprintf("这段描述中包含不属于「%s」世界观的事物，请调整描述后再试一次。", wp.DisplayName)
	case "ja":
		return fmt.Sprintf("この記述には「%s」の世界観にそぐわない要素が含まれています。世界観に合わせて書き直してください。", wp.DisplayName)
	default:
		return fmt.Sprintf("這段描述中包含不屬於「%s」世界觀的事物，請以符合當前世界觀的筆觸重新形容這位旅人。", wp.DisplayName)
	}
}

func isHeirloomNameHint(text string) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return false
	}
	for _, kw := range []string{
		"heirloom", "keepsake", "pendant", "locket", "signet", "family ring", "crest ring",
		"ancestral", "family crest", "relic", "brooch", "amulet", "medallion", "legacy",
		"傳家", "遺物", "家傳", "家徽", "信物", "紀念", "墜飾", "護身符", "族徽", "印戒",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
