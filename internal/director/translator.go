package director

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// Translator isolates text translation behind an interface so LLM/third-party providers
// can be swapped or mocked cleanly without coupling to SceneDirector.
type Translator interface {
	Translate(ctx context.Context, text, sourceLocale, targetLocale string) (string, error)
}

// WorldAwareTranslator extends Translator with WorldPack tone/terminology context.
type WorldAwareTranslator interface {
	TranslateWithWorld(ctx context.Context, text, sourceLocale, targetLocale string, wp *domain.WorldPack) (string, error)
}

// GlossaryEntry maps a canonical English proper noun to its localized forms in the current scene,
// preventing literal mis-translation (e.g. "雷恩" -> "rain") or re-transliteration (e.g. "Raine" -> "阮").
type GlossaryEntry struct {
	Category       string
	Canonical      string
	ShortCanonical string
	Translations   map[string]string
	ShortAliases   map[string]string
}

// GlossaryAwareTranslator extends WorldAwareTranslator with spoiler-free per-scene proper noun locking.
type GlossaryAwareTranslator interface {
	TranslateWithWorldAndGlossary(ctx context.Context, text, sourceLocale, targetLocale string, wp *domain.WorldPack, glossary []GlossaryEntry) (string, error)
}

// LLMTranslator implements Translator via an LLMCompleter using structured JSON responses.
type LLMTranslator struct {
	completer LLMCompleter
	logger    *slog.Logger
}

func NewLLMTranslator(completer LLMCompleter, logger *slog.Logger) *LLMTranslator {
	return &LLMTranslator{
		completer: completer,
		logger:    logger,
	}
}

func (t *LLMTranslator) Translate(ctx context.Context, text, sourceLocale, targetLocale string) (string, error) {
	return t.TranslateWithWorld(ctx, text, sourceLocale, targetLocale, nil)
}

func (t *LLMTranslator) TranslateWithWorld(ctx context.Context, text, sourceLocale, targetLocale string, wp *domain.WorldPack) (string, error) {
	return t.TranslateWithWorldAndGlossary(ctx, text, sourceLocale, targetLocale, wp, nil)
}

func (t *LLMTranslator) TranslateWithWorldAndGlossary(ctx context.Context, text, sourceLocale, targetLocale string, wp *domain.WorldPack, glossary []GlossaryEntry) (string, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || t == nil || t.completer == nil {
		return text, nil
	}
	dst := domain.NormalizeLocale(targetLocale)
	rawSrc := strings.TrimSpace(sourceLocale)
	srcNorm := ""
	srcLabel := "the original language"
	if rawSrc != "" && !strings.EqualFold(rawSrc, "auto") {
		src := domain.NormalizeLocale(rawSrc)
		if src == dst {
			return text, nil
		}
		srcNorm = src
		srcLabel = fmt.Sprintf("%s (%s)", domain.LocaleDisplayName(src), src)
	}

	scriptRule := ""
	switch dst {
	case "zh-TW":
		scriptRule = "\n2. CRITICAL SCRIPT RULE: Output 100% Traditional Chinese (繁體中文 / 台灣正體漢字) and Traditional Chinese punctuation (「」、『』、，、。). NEVER output ANY Simplified Chinese (简体字) characters (e.g., never use 这/说/为/压/剑/转/现/连/让/时/边/视/见/里/后/发/么)."
	case "zh-CN":
		scriptRule = "\n2. CRITICAL SCRIPT RULE: Output 100% Simplified Chinese (简体中文). Do not mix Traditional Chinese characters."
	}

	toneContext := "for an interactive multi-character roleplaying world. Preserve character tone, world-specific terminology, proper nouns, and punctuation naturally."
	if wp != nil && strings.TrimSpace(wp.LocalizationTonePrompt) != "" {
		toneContext = strings.TrimSpace(wp.LocalizationTonePrompt)
	} else if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		toneContext = fmt.Sprintf("for the roleplaying world %q (%s). Preserve character tone, world-specific terminology, proper nouns, and punctuation naturally.", wp.DisplayName, wp.Genre)
	}

	properNounRule := buildProperNounRule(dst)
	glossaryBlock := formatGlossaryPrompt(glossary, srcNorm, dst)

	sysPrompt := fmt.Sprintf(
		`You are the literary localization engine %s
Translate the user-provided text from %s into natural, immersive %s (%s).
Rules:
1. Preserve character tone, world-specific terminology, proper nouns, and punctuation naturally.%s
%s%s
Output strictly valid JSON with a single key "translated_text" and nothing else:
{"translated_text": "..."}`,
		toneContext,
		srcLabel,
		domain.LocaleDisplayName(dst), dst,
		scriptRule,
		properNounRule,
		glossaryBlock,
	)

	raw, err := t.completer.Complete(WithOllamaFormat(ctx, "json"), sysPrompt, trimmed)
	if err != nil {
		return "", err
	}
	parsed := parseTranslatedJSON(raw)
	if parsed == "" {
		return "", fmt.Errorf("empty translation returned for %s -> %s", rawSrc, dst)
	}
	return parsed, nil
}

func buildProperNounRule(dst string) string {
	if dst == domain.DefaultLocale {
		return `3. PROPER NOUN & NAME RULE: Any term listed in the [PROPER NOUN GLOSSARY] below MUST be mapped verbatim to its exact canonical English name (NEVER literally translate a person's name as a common noun, e.g., never turn a character name into "rain" or another unrelated word). For any NEW or unlisted character/place proper name, use a consistent, natural English phonetic transliteration (never literal-word translation, and NEVER append original-script parentheses like "(...)").`
	}
	return `3. PROPER NOUN & NAME RULE: Any proper noun or character name matching the [PROPER NOUN GLOSSARY] below MUST be rendered verbatim as its specified target-language form (NEVER re-transliterate into a different homophone or alter the locked name). Keep any unlisted character names consistently transliterated in the target script.`
}

func formatGlossaryPrompt(glossary []GlossaryEntry, srcLocale, dstLocale string) string {
	if len(glossary) == 0 {
		return ""
	}
	var lines []string
	seen := make(map[string]struct{}, len(glossary))
	for _, g := range glossary {
		canonical := strings.TrimSpace(g.Canonical)
		shortCanonical := strings.TrimSpace(g.ShortCanonical)
		if canonical == "" && shortCanonical == "" && len(g.Translations) == 0 {
			continue
		}
		cat := strings.TrimSpace(g.Category)
		if cat == "" {
			cat = "proper_noun"
		}

		if dstLocale == domain.DefaultLocale {
			if canonical == "" {
				continue
			}
			var srcTerms []string
			srcSeen := make(map[string]struct{})
			addSrc := func(s string) {
				s = strings.TrimSpace(s)
				if s == "" || strings.EqualFold(s, canonical) || strings.EqualFold(s, shortCanonical) {
					return
				}
				k := strings.ToLower(s)
				if _, ok := srcSeen[k]; ok {
					return
				}
				srcSeen[k] = struct{}{}
				srcTerms = append(srcTerms, fmt.Sprintf("%q", s))
			}
			if srcLocale != "" {
				addSrc(g.Translations[srcLocale])
				addSrc(g.ShortAliases[srcLocale])
			}
			for _, v := range g.Translations {
				addSrc(v)
			}
			for _, v := range g.ShortAliases {
				addSrc(v)
			}
			if len(srcTerms) == 0 {
				if cat == "character" {
					line := fmt.Sprintf("- [%s] keep proper name %q unchanged (do not translate literally)", cat, canonical)
					if _, ok := seen[line]; !ok {
						seen[line] = struct{}{}
						lines = append(lines, line)
					}
				}
				continue
			}
			targetDesc := fmt.Sprintf("%q", canonical)
			if shortCanonical != "" && !strings.EqualFold(shortCanonical, canonical) {
				targetDesc = fmt.Sprintf("%q (short name: %q)", canonical, shortCanonical)
			}
			line := fmt.Sprintf("- [%s] %s -> MUST translate as %s", cat, strings.Join(srcTerms, " / "), targetDesc)
			if _, ok := seen[line]; !ok {
				seen[line] = struct{}{}
				lines = append(lines, line)
			}
			continue
		}

		targetFull := strings.TrimSpace(g.Translations[dstLocale])
		targetShort := strings.TrimSpace(g.ShortAliases[dstLocale])
		if targetFull == "" && targetShort == "" {
			if cat == "character" && canonical != "" {
				line := fmt.Sprintf("- [%s] %q -> keep proper name consistent (stable phonetic transliteration, never literal translation)", cat, canonical)
				if _, ok := seen[line]; !ok {
					seen[line] = struct{}{}
					lines = append(lines, line)
				}
			}
			continue
		}
		var srcTerms []string
		srcSeen := make(map[string]struct{})
		addSrc := func(s string) {
			s = strings.TrimSpace(s)
			if s == "" || strings.EqualFold(s, targetFull) || strings.EqualFold(s, targetShort) {
				return
			}
			k := strings.ToLower(s)
			if _, ok := srcSeen[k]; ok {
				return
			}
			srcSeen[k] = struct{}{}
			srcTerms = append(srcTerms, fmt.Sprintf("%q", s))
		}
		addSrc(canonical)
		addSrc(shortCanonical)
		if srcLocale != "" && srcLocale != domain.DefaultLocale {
			addSrc(g.Translations[srcLocale])
			addSrc(g.ShortAliases[srcLocale])
		}
		if len(srcTerms) == 0 {
			continue
		}
		targetDesc := fmt.Sprintf("%q", targetFull)
		if targetShort != "" && !strings.EqualFold(targetShort, targetFull) {
			targetDesc = fmt.Sprintf("%q (short name: %q)", targetFull, targetShort)
		} else if targetFull == "" {
			targetDesc = fmt.Sprintf("%q", targetShort)
		}
		line := fmt.Sprintf("- [%s] %s -> MUST translate as %s", cat, strings.Join(srcTerms, " / "), targetDesc)
		if _, ok := seen[line]; !ok {
			seen[line] = struct{}{}
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n\n[PROPER NOUN GLOSSARY — STRICT LOCK]\n" + strings.Join(lines, "\n")
}

func parseTranslatedJSON(raw string) string {
	cleaned := stripThinkTags(strings.TrimSpace(raw))
	if cleaned == "" {
		return ""
	}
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
			var payload struct {
				TranslatedText string `json:"translated_text"`
				Translation    string `json:"translation"`
				Text           string `json:"text"`
			}
			if json.Unmarshal([]byte(cleaned[start:end+1]), &payload) == nil {
				if v := strings.TrimSpace(payload.TranslatedText); v != "" {
					return v
				}
				if v := strings.TrimSpace(payload.Translation); v != "" {
					return v
				}
				if v := strings.TrimSpace(payload.Text); v != "" {
					return v
				}
				return ""
			}
		}
	}
	return strings.Trim(cleaned, "\"")
}

// SentenceSplitter buffers streamed chunks and emits complete sentences for low-latency
// sentence-by-sentence translation without breaking word-order grammar.
type SentenceSplitter struct {
	buf strings.Builder
}

func (s *SentenceSplitter) Push(chunk string) []string {
	if chunk == "" {
		return nil
	}
	s.buf.WriteString(chunk)
	return s.drain(false)
}

func (s *SentenceSplitter) Flush() []string {
	return s.drain(true)
}

func (s *SentenceSplitter) drain(flushAll bool) []string {
	text := s.buf.String()
	if text == "" {
		return nil
	}
	runes := []rune(text)
	var sentences []string
	start := 0

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		isBoundary := false
		switch r {
		case '!', '?', '。', '！', '？', '\n':
			isBoundary = true
		case '.':
			prevDigit := i > 0 && unicode.IsDigit(runes[i-1])
			nextDigit := i+1 < len(runes) && unicode.IsDigit(runes[i+1])
			// Avoid splitting decimals like 3.5 or version numbers, and require whitespace or end-of-buffer
			if !(prevDigit && nextDigit) {
				if i+1 == len(runes) || unicode.IsSpace(runes[i+1]) || runes[i+1] == '"' || runes[i+1] == '\'' || runes[i+1] == '」' {
					isBoundary = true
				}
			}
		}
		if !isBoundary {
			continue
		}
		// Consume closing quotes/punctuation attached to the sentence end
		end := i + 1
		for end < len(runes) && (runes[end] == '"' || runes[end] == '\'' || runes[end] == '」' || runes[end] == '』' || runes[end] == ')') {
			end++
		}
		seg := strings.TrimSpace(string(runes[start:end]))
		if seg != "" {
			sentences = append(sentences, seg)
		}
		start = end
		i = end - 1
	}

	if flushAll {
		if start < len(runes) {
			tail := strings.TrimSpace(string(runes[start:]))
			if tail != "" {
				sentences = append(sentences, tail)
			}
		}
		s.buf.Reset()
		return sentences
	}

	s.buf.Reset()
	if start < len(runes) {
		s.buf.WriteString(string(runes[start:]))
	}
	return sentences
}
