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
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || t == nil || t.completer == nil {
		return text, nil
	}
	dst := domain.NormalizeLocale(targetLocale)
	rawSrc := strings.TrimSpace(sourceLocale)
	srcLabel := "the original language"
	if rawSrc != "" && !strings.EqualFold(rawSrc, "auto") {
		src := domain.NormalizeLocale(rawSrc)
		if src == dst {
			return text, nil
		}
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

	sysPrompt := fmt.Sprintf(
		`You are the literary localization engine %s
Translate the user-provided text from %s into natural, immersive %s (%s).
Rules:
1. Preserve character tone, world-specific terminology, proper nouns, and punctuation naturally.%s
3. Output strictly valid JSON with a single key "translated_text" and nothing else:
{"translated_text": "..."}`,
		toneContext,
		srcLabel,
		domain.LocaleDisplayName(dst), dst,
		scriptRule,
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

func parseTranslatedJSON(raw string) string {
	cleaned := strings.TrimSpace(raw)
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
