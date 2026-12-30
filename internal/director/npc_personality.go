package director

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand"
	"strings"
	"time"
	"unicode"

	"github.com/azurlanebob/go-chat/internal/domain"
)

var canonicalDimensions = []string{
	"courage",
	"suspicion",
	"proactivity",
	"altruism",
	"extroversion",
	"directness",
	"integrity",
}

const (
	outlierChancePercent = 15
	minOutlierShift      = 20
	maxAnomaliesPerNPC   = 2
	maxBackstoryUnits    = 50
)

// DerivePersonalitySeed computes a deterministic int64 seed from an NPC identifier.
func DerivePersonalitySeed(npcID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(npcID))
	v := int64(h.Sum64() & 0x7fffffffffffffff)
	if v == 0 {
		return 1
	}
	return v
}

// ResolveOccupationBaseline finds the closest occupation baseline range table in WorldPack.
func ResolveOccupationBaseline(wp *domain.WorldPack, roleOrClass string) domain.OccupationBaseline {
	fallback := domain.OccupationBaseline{
		Key:   "traveler",
		Label: "旅人",
		Dimensions: map[string][2]int{
			"courage":      {40, 75},
			"suspicion":    {35, 70},
			"proactivity":  {45, 75},
			"altruism":     {40, 75},
			"extroversion": {40, 75},
			"directness":   {40, 75},
			"integrity":    {40, 80},
		},
	}
	if wp == nil || len(wp.OccupationBaselines) == 0 {
		return fallback
	}

	needle := strings.ToLower(strings.TrimSpace(roleOrClass))
	if needle != "" {
		// 1. Exact key, label, or translation match
		for k, bas := range wp.OccupationBaselines {
			if strings.EqualFold(k, needle) || strings.EqualFold(bas.Label, needle) {
				return bas
			}
			for _, tr := range bas.Translations {
				if strings.EqualFold(tr, needle) {
					return bas
				}
			}
		}
		// 2. Role alias lookup
		for _, alias := range wp.GenreRules.RoleAliases {
			if alias.Keyword != "" && strings.Contains(needle, strings.ToLower(alias.Keyword)) {
				if bas, ok := matchBaselineSubstring(wp.OccupationBaselines, strings.ToLower(alias.Role)); ok {
					return bas
				}
			}
		}
		// 3. Substring match on key/label/translations
		if bas, ok := matchBaselineSubstring(wp.OccupationBaselines, needle); ok {
			return bas
		}
	}

	if def, ok := wp.OccupationBaselines["traveler"]; ok {
		return def
	}
	return fallback
}

func matchBaselineSubstring(baselines map[string]domain.OccupationBaseline, needle string) (domain.OccupationBaseline, bool) {
	for k, bas := range baselines {
		if strings.Contains(needle, strings.ToLower(k)) || (bas.Label != "" && strings.Contains(needle, strings.ToLower(bas.Label))) {
			return bas, true
		}
		for _, tr := range bas.Translations {
			if tr != "" && strings.Contains(needle, strings.ToLower(tr)) {
				return bas, true
			}
		}
	}
	return domain.OccupationBaseline{}, false
}

// RollNPCPersonality generates a 6-dimension personality profile from WorldPack.OccupationBaselines:
// - 85% normal range per dimension
// - 15% outlier shift (>= ±20 outside baseline range), capped at 1–2 anomalies per NPC
// - assigns a surface_persona mask whenever directness < 40.
func RollNPCPersonality(wp *domain.WorldPack, roleOrClass string, seed int64) (*domain.NPCPersonalityProfile, []domain.NPCAnomaly) {
	if seed == 0 {
		seed = time.Now().UnixNano()
	}
	rng := rand.New(rand.NewSource(seed))
	baseline := ResolveOccupationBaseline(wp, roleOrClass)

	dims := make(map[string]int, len(canonicalDimensions))
	var anomalies []domain.NPCAnomaly

	// Randomize dimension evaluation order so anomalies aren't biased toward the first keys
	order := append([]string(nil), canonicalDimensions...)
	rng.Shuffle(len(order), func(i, j int) {
		order[i], order[j] = order[j], order[i]
	})

	for _, dim := range order {
		minV, maxV := normalizeRange(baseline.Dimensions[dim])
		if len(anomalies) < maxAnomaliesPerNPC && rng.Intn(100) < outlierChancePercent {
			if val, dir, offset, ok := rollOutlierValue(rng, minV, maxV); ok {
				dims[dim] = val
				anomalies = append(anomalies, domain.NPCAnomaly{
					Dimension:     dim,
					Direction:     dir,
					Offset:        offset,
					BaselineRange: [2]int{minV, maxV},
					Value:         val,
				})
				continue
			}
		}
		dims[dim] = minV + rng.Intn(maxV-minV+1)
	}

	prof := &domain.NPCPersonalityProfile{
		Courage:        dims["courage"],
		Suspicion:      dims["suspicion"],
		Proactivity:    dims["proactivity"],
		Altruism:       dims["altruism"],
		Extroversion:   dims["extroversion"],
		Directness:     dims["directness"],
		Integrity:      dims["integrity"],
		HasIntegrity:   true,
		SuspicionLevel: dims["suspicion"],
		Warmth:         (dims["altruism"] + dims["extroversion"]) / 2,
		Curiosity:      dims["proactivity"],
	}
	if prof.Directness < 40 {
		prof.SurfacePersona = DeriveSurfacePersonaLabel(prof)
	}
	prof.NormalizeDimensions()
	return prof, anomalies
}

func normalizeRange(r [2]int) (int, int) {
	minV, maxV := r[0], r[1]
	if minV == 0 && maxV == 0 {
		return 35, 65
	}
	if minV < 0 {
		minV = 0
	}
	if maxV > 100 {
		maxV = 100
	}
	if minV > maxV {
		minV, maxV = maxV, minV
	}
	return minV, maxV
}

func rollOutlierValue(rng *rand.Rand, minV, maxV int) (val int, dir string, offset int, ok bool) {
	canHigh := maxV+minOutlierShift <= 100
	canLow := minV-minOutlierShift >= 0
	if !canHigh && !canLow {
		return 0, "", 0, false
	}
	chooseHigh := canHigh
	if canHigh && canLow {
		chooseHigh = rng.Intn(2) == 0
	}

	if chooseHigh {
		headroom := 100 - (maxV + minOutlierShift)
		extra := 0
		if headroom > 0 {
			extra = rng.Intn(minInt(16, headroom+1))
		}
		val = maxV + minOutlierShift + extra
		if val > 100 {
			val = 100
		}
		return val, "high", val - maxV, true
	}

	headroom := minV - minOutlierShift
	extra := 0
	if headroom > 0 {
		extra = rng.Intn(minInt(16, headroom+1))
	}
	val = minV - minOutlierShift - extra
	if val < 0 {
		val = 0
	}
	return val, "low", val - minV, true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// DeriveSurfacePersonaLabel assigns a consistent deceptive/masked persona label when directness < 40.
func DeriveSurfacePersonaLabel(p *domain.NPCPersonalityProfile) string {
	if p == nil || p.Directness >= 40 {
		return ""
	}
	switch {
	case p.Extroversion >= 60 && (p.Suspicion >= 55 || p.Altruism <= 45):
		return "笑面虎（表面熱絡圓滑、內心精明算計）"
	case p.Courage <= 40 && p.Extroversion <= 50:
		return "唯唯諾諾（表面順從怯懦、暗中留意退路）"
	case p.Suspicion >= 65:
		return "冷面客套（言詞滴水不漏、禮貌卻疏離）"
	default:
		return "面具圓滑、言詞保留"
	}
}

// BuildFallbackAnomalyBackstoryEN produces a concise (<= 50 words), world-safe English anchor
// when the async LLM backstory call is disabled, cooling down, or fails.
func BuildFallbackAnomalyBackstoryEN(npc domain.NPC, anomaly domain.NPCAnomaly, wp *domain.WorldPack) string {
	role := strings.TrimSpace(npc.RPGClass)
	if role == "" {
		role = "traveler"
	}
	worldName := "this realm"
	if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		worldName = wp.DisplayName
	}

	var raw string
	switch anomaly.Dimension {
	case "suspicion":
		if anomaly.Direction == "high" {
			raw = fmt.Sprintf("Years ago in %s, a deceitful stranger swindled this %s out of everything, leaving deep distrust.", worldName, role)
		} else {
			raw = fmt.Sprintf("Having lived among honest kin in %s, this %s readily takes newcomers at their word.", worldName, role)
		}
	case "courage":
		if anomaly.Direction == "high" {
			raw = fmt.Sprintf("Having survived a desperate ambush on the roads of %s, this %s rarely flinches before danger.", worldName, role)
		} else {
			raw = fmt.Sprintf("A bitter brush with disaster in %s left this %s overly cautious and quick to retreat.", worldName, role)
		}
	case "altruism":
		if anomaly.Direction == "high" {
			raw = fmt.Sprintf("Once rescued by strangers during a harsh winter in %s, this %s never turns away those in need.", worldName, role)
		} else {
			raw = fmt.Sprintf("Betrayed by former companions in %s, this %s puts personal survival above all else.", worldName, role)
		}
	case "extroversion":
		if anomaly.Direction == "high" {
			raw = fmt.Sprintf("Raised around bustling crossroads in %s, this %s instinctively strikes up lively talk with passersby.", worldName, role)
		} else {
			raw = fmt.Sprintf("Years of solitary work in %s taught this %s to keep counsel and speak sparingly.", worldName, role)
		}
	case "proactivity":
		if anomaly.Direction == "high" {
			raw = fmt.Sprintf("Refusing to wait on fate in %s, this %s acts first whenever trouble or opportunity stirs.", worldName, role)
		} else {
			raw = fmt.Sprintf("Exhausted by thankless errands in %s, this %s prefers watching events unfold before acting.", worldName, role)
		}
	case "directness":
		if anomaly.Direction == "low" {
			raw = fmt.Sprintf("Trained in harsh politics across %s, this %s hides true motives behind a practiced smile.", worldName, role)
		} else {
			raw = fmt.Sprintf("Too weary for courtly games in %s, this %s speaks bluntly without sugarcoating.", worldName, role)
		}
	case "integrity":
		if anomaly.Direction == "high" {
			raw = fmt.Sprintf("Bound by a solemn oath in %s, this %s refuses to pocket a single coin that is not earned.", worldName, role)
		} else {
			raw = fmt.Sprintf("Cheated out of an honest wage years ago in %s, this %s quietly pockets extra coin whenever nobody counts.", worldName, role)
		}
	default:
		raw = fmt.Sprintf("An unforgettable turning point in %s shaped this %s's unusual temperament.", worldName, role)
	}
	return CapBackstoryLength(raw, maxBackstoryUnits)
}

// ComputeEffectivePersonality derives target-specific effective traits from the immutable stranger baseline
// using the pairwise relationship's affinity and trust, leaving base profile untouched.
func ComputeEffectivePersonality(p *domain.NPCPersonalityProfile, affinity, trust int) domain.EffectivePersonality {
	base := domain.NPCPersonalityProfile{
		Courage: 50, Suspicion: 50, Proactivity: 50, Altruism: 50, Extroversion: 50, Directness: 50, Integrity: 55, HasIntegrity: true,
	}
	if p != nil {
		base = *p
		base.NormalizeDimensions()
	}
	signal := float64(domain.ClampAffinity(affinity))*0.6 + float64(domain.ClampTrust(trust))*0.4
	mod := int(math.Round(signal * 0.25)) // bounded within [-25, +25]
	return domain.EffectivePersonality{
		Courage:      domain.ClampScore0To100(base.Courage),
		Suspicion:    domain.ClampScore0To100(base.EffectiveSuspicion() - mod),
		Proactivity:  domain.ClampScore0To100(base.Proactivity),
		Altruism:     domain.ClampScore0To100(base.Altruism + mod),
		Extroversion: domain.ClampScore0To100(base.Extroversion),
		Directness:   domain.ClampScore0To100(base.Directness),
		Integrity:    domain.ClampScore0To100(base.Integrity + mod),
		AffinityMod:  mod,
	}
}

// BuildSubjectiveEvaluationSummary generates a concise personality-colored 1-sentence evaluation
// when no custom evaluation_summary has been recorded yet.
func BuildSubjectiveEvaluationSummary(npc domain.NPC, targetName string, affinity, trust int, existing string) string {
	if clean := strings.TrimSpace(existing); clean != "" {
		return clean
	}
	target := fallbackStr(strings.TrimSpace(targetName), "the newcomer")
	eff := ComputeEffectivePersonality(npc.PersonalityProfile, affinity, trust)
	switch {
	case trust >= 40 && affinity >= 40:
		return fmt.Sprintf("Feels genuine warmth and reliance toward %s, willing to vouch for them.", target)
	case trust <= -30 || affinity <= -30:
		if eff.Directness < 40 {
			return fmt.Sprintf("Keeps a polite distance from %s while silently questioning their motives.", target)
		}
		return fmt.Sprintf("Harbors strong wariness and friction toward %s.", target)
	case eff.Suspicion >= 70:
		return fmt.Sprintf("Regards %s with sharp scrutiny, watching closely for hidden angles.", target)
	case eff.Integrity >= 75:
		return fmt.Sprintf("Judges %s neutrally for now, waiting to see if their deeds match their words.", target)
	default:
		return fmt.Sprintf("Holds a guarded, pragmatic impression of %s.", target)
	}
}

// CapBackstoryLength enforces <= 50 words (English) or <= 50 runes (CJK/non-Latin).
func CapBackstoryLength(s string, maxUnits int) string {
	clean := strings.TrimSpace(strings.Join(strings.Fields(s), " "))
	if clean == "" || maxUnits <= 0 {
		return ""
	}
	hasCJK := false
	for _, r := range clean {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
			hasCJK = true
			break
		}
	}
	if hasCJK {
		runes := []rune(clean)
		if len(runes) <= maxUnits {
			return clean
		}
		return strings.TrimSpace(string(runes[:maxUnits]))
	}
	words := strings.Fields(clean)
	if len(words) <= maxUnits {
		return clean
	}
	return strings.Join(words[:maxUnits], " ")
}

// BuildAnomalyBackstoryPrompt constructs a lightweight JSON prompt for generating <= 50 word
// past experiences explaining an NPC's rolled personality outliers.
func BuildAnomalyBackstoryPrompt(npc domain.NPC, wp *domain.WorldPack) (string, string) {
	pack := resolveWorldPackPtr(wp)
	sysPrompt := fmt.Sprintf(`You are the backstory anchor generator for %s (%s).
World lore: %s
Given an NPC's occupation and 1-2 rolled personality anomalies (dimensions outside normal occupation bounds), write ONE concise Canonical English past experience per anomaly (strictly <= 50 words each, ideal 12-25 words).
Rules:
1. Stay strictly grounded in the world lore (no forbidden concepts).
2. Do NOT reference any player character names or secrets.
3. Output ONLY valid JSON:
{
  "anomalies": [
    {"dimension": "suspicion", "backstory_en": "Three years ago a fake tax collector swindled his entire harvest."}
  ]
}`, fallbackStr(pack.DisplayName, "Taleweaving"), pack.Genre, pack.GenreRules.WorldPrompt)

	var ub strings.Builder
	ub.WriteString(fmt.Sprintf("NPC: name=%q race=%q occupation=%q location=%q\n", npc.Name, npc.Race, npc.RPGClass, npc.HomeLocation))
	ub.WriteString("Anomalies to explain:\n")
	for _, a := range npc.Anomalies {
		ub.WriteString(fmt.Sprintf("- dimension=%q direction=%q value=%d baseline=[%d..%d] offset=%+d\n",
			a.Dimension, a.Direction, a.Value, a.BaselineRange[0], a.BaselineRange[1], a.Offset))
	}
	return sysPrompt, ub.String()
}

// ParseAndApplyAnomalyBackstories parses the lightweight AI JSON output and updates npc.Anomalies.
func ParseAndApplyAnomalyBackstories(npc *domain.NPC, raw string, wp *domain.WorldPack) bool {
	if npc == nil || len(npc.Anomalies) == 0 {
		return false
	}
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return false
	}
	var parsed struct {
		Anomalies []struct {
			Dimension   string `json:"dimension"`
			BackstoryEN string `json:"backstory_en"`
		} `json:"anomalies"`
	}
	if err := json.Unmarshal([]byte(cleaned), &parsed); err != nil || len(parsed.Anomalies) == 0 {
		return false
	}

	pack := resolveWorldPackPtr(wp)
	updated := false
	byDim := make(map[string]string, len(parsed.Anomalies))
	for _, item := range parsed.Anomalies {
		dim := strings.ToLower(strings.TrimSpace(item.Dimension))
		story := CapBackstoryLength(item.BackstoryEN, maxBackstoryUnits)
		if dim != "" && story != "" && !pack.IsOutOfWorldText(story) {
			byDim[dim] = story
		}
	}
	for i := range npc.Anomalies {
		dim := strings.ToLower(npc.Anomalies[i].Dimension)
		if story, ok := byDim[dim]; ok && story != "" {
			npc.Anomalies[i].BackstoryEN = story
			updated = true
		}
	}
	return updated
}

func (d *SceneDirector) scheduleAnomalyBackstoryGeneration(
	ctx context.Context,
	rc domain.RoomContext,
	spawned []domain.NPC,
	wp *domain.WorldPack,
) {
	if d.completer == nil || len(spawned) == 0 || d.allProvidersCooling() {
		return
	}
	var candidates []domain.NPC
	for _, npc := range spawned {
		if len(npc.Anomalies) > 0 {
			candidates = append(candidates, npc)
		}
	}
	if len(candidates) == 0 {
		return
	}

	bgCtx := context.WithoutCancel(ctx)
	packCopy := resolveWorldPackPtr(wp)
	roomID := rc.RoomID

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, d.effectiveLLMTimeout(12*time.Second))
		defer cancel()

		for _, npc := range candidates {
			if tCtx.Err() != nil {
				return
			}
			sysPrompt, userPrompt := BuildAnomalyBackstoryPrompt(npc, &packCopy)
			raw, err := d.completer.Complete(WithOllamaFormat(tCtx, "json"), sysPrompt, userPrompt)
			if err != nil {
				if d.logger != nil {
					d.logger.Warn("director.anomaly_backstory_fallback", "npc_id", npc.ID, "error", err.Error())
				}
				continue
			}
			npcCopy := npc
			npcCopy.Anomalies = append([]domain.NPCAnomaly(nil), npc.Anomalies...)
			if !ParseAndApplyAnomalyBackstories(&npcCopy, raw, &packCopy) {
				continue
			}

			d.mu.Lock()
			d.updateRoomSessionsLocked(roomID, func(room *domain.RoomContext) {
				for i := range room.NPCs {
					if room.NPCs[i].ID == npcCopy.ID {
						room.NPCs[i].Anomalies = append([]domain.NPCAnomaly(nil), npcCopy.Anomalies...)
					}
				}
			})
			d.mu.Unlock()

			if d.roomNPCRepo != nil {
				_ = d.roomNPCRepo.UpdateNPCAnomalies(tCtx, npcCopy.ID, npcCopy.Anomalies)
			}
		}
	}()
}
