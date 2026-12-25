package domain

import (
	"regexp"
	"strings"
	"unicode"
)

const (
	// PromptCoreKnowledgeLimit caps core anchor facts (identity + suspicion) per NPC in roleplay prompts.
	PromptCoreKnowledgeLimit = 10
	// PromptRecentKnowledgeLimit caps recent general facts (story/equipment/skill/etc.) per NPC in roleplay prompts.
	PromptRecentKnowledgeLimit = 8
	// ExtractorCoreKnowledgeLimit caps core anchor facts per NPC in background extraction prompts.
	ExtractorCoreKnowledgeLimit = 8
	// ExtractorRecentKnowledgeLimit caps recent general facts per NPC in background extraction prompts.
	ExtractorRecentKnowledgeLimit = 8
)

var reDisclosedNameQuote = regexp.MustCompile(`(?:「([^」]{1,32})」|"([^"]{1,32})")`)

// NormalizeKnowledgeContent normalizes fact text for duplicate detection without mutating stored text.
func NormalizeKnowledgeContent(s string) string {
	fields := strings.Fields(strings.TrimSpace(s))
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(strings.Join(fields, " "))
}

// IsDuplicateNPCKnowledgeFact returns true when candidate is an identical spam duplicate of an existing fact
// (same world, npc, target character, visibility, category, source type, suspicion state, and normalized content).
// Multi-source records (e.g. self_disclosed vs npc_gossip) and conflicting suspicion records are preserved per SKILL.md §3.2.
func IsDuplicateNPCKnowledgeFact(existing []NPCKnowledgeFact, candidate NPCKnowledgeFact) bool {
	candNorm := NormalizeKnowledgeContent(candidate.FactContent)
	if candNorm == "" {
		return true
	}
	candWorld := strings.TrimSpace(candidate.WorldID)
	if candWorld == "" {
		candWorld = DefaultWorldID
	}
	candVis := strings.TrimSpace(candidate.Visibility)
	if candVis == "" {
		candVis = KnowledgeVisibilityCharacter
	}
	candCat := strings.ToLower(strings.TrimSpace(candidate.FactCategory))
	candSrc := strings.ToLower(strings.TrimSpace(candidate.SourceType))

	for _, f := range existing {
		fWorld := strings.TrimSpace(f.WorldID)
		if fWorld == "" {
			fWorld = DefaultWorldID
		}
		if fWorld != candWorld {
			continue
		}
		if f.NPCID != candidate.NPCID || f.TargetCharID != candidate.TargetCharID {
			continue
		}
		fVis := strings.TrimSpace(f.Visibility)
		if fVis == "" {
			fVis = KnowledgeVisibilityCharacter
		}
		if fVis != candVis {
			continue
		}
		if strings.ToLower(strings.TrimSpace(f.FactCategory)) != candCat {
			continue
		}
		if f.IsSuspected != candidate.IsSuspected {
			continue
		}
		if strings.ToLower(strings.TrimSpace(f.SourceType)) != candSrc {
			continue
		}
		if NormalizeKnowledgeContent(f.FactContent) == candNorm {
			return true
		}
	}
	return false
}

// HasDisclosedNameFact reports whether existing already contains a self_disclosed identity fact
// recording the same disclosed name with the same suspicion status (covering phrasing variants
// between regex self-disclosure and LLM extraction).
func HasDisclosedNameFact(existing []NPCKnowledgeFact, name string, isSuspected bool) bool {
	needle := strings.ToLower(strings.TrimSpace(name))
	if needle == "" {
		return false
	}
	quotedZH := "「" + needle + "」"
	quotedEN := `"` + needle + `"`
	for _, f := range existing {
		if !strings.EqualFold(strings.TrimSpace(f.FactCategory), "identity") {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(f.SourceType), "self_disclosed") {
			continue
		}
		if f.IsSuspected != isSuspected {
			continue
		}
		lowerContent := strings.ToLower(strings.TrimSpace(f.FactContent))
		if !isNameDisclosureFactText(lowerContent) {
			continue
		}
		if strings.Contains(lowerContent, quotedZH) || strings.Contains(lowerContent, quotedEN) {
			return true
		}
		if len([]rune(needle)) >= 2 && containsWholeToken(lowerContent, needle) {
			return true
		}
	}
	return false
}

// ExtractDisclosedNameFromFact extracts the disclosed character name from standard identity name facts.
func ExtractDisclosedNameFromFact(f NPCKnowledgeFact) string {
	if !strings.EqualFold(strings.TrimSpace(f.FactCategory), "identity") {
		return ""
	}
	if !strings.EqualFold(strings.TrimSpace(f.SourceType), "self_disclosed") {
		return ""
	}
	lower := strings.ToLower(strings.TrimSpace(f.FactContent))
	if !isNameDisclosureFactText(lower) {
		return ""
	}
	m := reDisclosedNameQuote.FindStringSubmatch(f.FactContent)
	if len(m) >= 3 {
		if m[1] != "" {
			return strings.TrimSpace(m[1])
		}
		if m[2] != "" {
			return strings.TrimSpace(m[2])
		}
	}
	return ""
}

func isNameDisclosureFactText(lower string) bool {
	return strings.Contains(lower, "名") ||
		strings.Contains(lower, "自稱") ||
		strings.Contains(lower, "self-introduced") ||
		strings.Contains(lower, "called")
}

func containsWholeToken(haystack, needle string) bool {
	idx := 0
	for {
		pos := strings.Index(haystack[idx:], needle)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(needle)
		leftOK := true
		if start > 0 {
			prev := rune(haystack[start-1])
			if isASCIIWordRune(prev) && isASCIIWordRune(rune(needle[0])) {
				leftOK = false
			}
		}
		rightOK := true
		if end < len(haystack) {
			next := rune(haystack[end])
			if isASCIIWordRune(next) && isASCIIWordRune(rune(needle[len(needle)-1])) {
				rightOK = false
			}
		}
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isASCIIWordRune(r rune) bool {
	return r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_')
}

// IsCoreKnowledgeFact reports whether f is a core anchor fact (identity or suspicion/suspected)
// that must never be evicted by newer general story/equipment facts.
func IsCoreKnowledgeFact(f NPCKnowledgeFact) bool {
	cat := strings.ToLower(strings.TrimSpace(f.FactCategory))
	return cat == "identity" || cat == "suspicion" || f.IsSuspected
}

// SelectTieredNPCKnowledge deduplicates facts in-memory and selects a bounded, priority-tiered subset:
// up to maxCore anchor facts (identity + suspicion, with balanced reservation so neither crowds out the other)
// plus up to maxRecent newest general facts.
// Input facts are expected in newest-first order (as returned by ListNPCKnowledgeInWorld).
func SelectTieredNPCKnowledge(facts []NPCKnowledgeFact, maxCore, maxRecent int) []NPCKnowledgeFact {
	if len(facts) == 0 {
		return nil
	}
	if maxCore <= 0 {
		maxCore = PromptCoreKnowledgeLimit
	}
	if maxRecent <= 0 {
		maxRecent = PromptRecentKnowledgeLimit
	}

	seen := make(map[string]struct{}, len(facts))
	var identityFacts []NPCKnowledgeFact
	var suspicionFacts []NPCKnowledgeFact
	var generalFacts []NPCKnowledgeFact

	for _, f := range facts {
		norm := NormalizeKnowledgeContent(f.FactContent)
		if norm == "" {
			continue
		}
		cat := strings.ToLower(strings.TrimSpace(f.FactCategory))
		suspKey := "0"
		if f.IsSuspected {
			suspKey = "1"
		}
		dedupKey := cat + "|" + suspKey + "|" + norm
		if _, ok := seen[dedupKey]; ok {
			continue
		}
		seen[dedupKey] = struct{}{}

		switch {
		case cat == "identity":
			identityFacts = append(identityFacts, f)
		case cat == "suspicion" || f.IsSuspected:
			suspicionFacts = append(suspicionFacts, f)
		default:
			generalFacts = append(generalFacts, f)
		}
	}

	// Reserve balanced quotas for identity vs suspicion so heavy suspicion logs never evict disclosed names.
	idQuota := maxCore / 2
	if idQuota < 1 {
		idQuota = 1
	}
	suspQuota := maxCore - idQuota

	takeID := len(identityFacts)
	if takeID > idQuota {
		takeID = idQuota
	}
	takeSusp := len(suspicionFacts)
	if takeSusp > suspQuota {
		takeSusp = suspQuota
	}
	remainingCore := maxCore - (takeID + takeSusp)
	if remainingCore > 0 && len(identityFacts) > takeID {
		extra := len(identityFacts) - takeID
		if extra > remainingCore {
			extra = remainingCore
		}
		takeID += extra
		remainingCore -= extra
	}
	if remainingCore > 0 && len(suspicionFacts) > takeSusp {
		extra := len(suspicionFacts) - takeSusp
		if extra > remainingCore {
			extra = remainingCore
		}
		takeSusp += extra
	}

	takeGeneral := len(generalFacts)
	if takeGeneral > maxRecent {
		takeGeneral = maxRecent
	}

	out := make([]NPCKnowledgeFact, 0, takeID+takeSusp+takeGeneral)
	out = append(out, identityFacts[:takeID]...)
	out = append(out, suspicionFacts[:takeSusp]...)
	out = append(out, generalFacts[:takeGeneral]...)
	return out
}
