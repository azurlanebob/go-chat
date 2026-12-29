package domain

import "strings"

const DefaultLocale = "en"

// SupportedLocales lists the 11 canonical Taleweaving UI & chat translation locales.
var SupportedLocales = []string{
	"en",
	"zh-CN",
	"zh-TW",
	"ja",
	"ko",
	"es",
	"pt-BR",
	"fr",
	"de",
	"ru",
	"id",
}

var localeDisplayNames = map[string]string{
	"en":    "English",
	"zh-CN": "Simplified Chinese (简体中文)",
	"zh-TW": "Traditional Chinese (繁體中文)",
	"ja":    "Japanese (日本語)",
	"ko":    "Korean (한국어)",
	"es":    "Spanish (Español)",
	"pt-BR": "Brazilian Portuguese (Português)",
	"fr":    "French (Français)",
	"de":    "German (Deutsch)",
	"ru":    "Russian (Русский)",
	"id":    "Indonesian (Bahasa Indonesia)",
}

// LocaleDisplayName returns the human-readable language label for translation prompts.
func LocaleDisplayName(locale string) string {
	norm := NormalizeLocale(locale)
	if name, ok := localeDisplayNames[norm]; ok {
		return name
	}
	return "English"
}

// NormalizeLocale maps any BCP-47 / browser language tag onto one of the 11 supported locales.
func NormalizeLocale(raw string) string {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(raw), "_", "-"))
	if normalized == "" {
		return DefaultLocale
	}

	for _, canonical := range SupportedLocales {
		if strings.EqualFold(canonical, normalized) {
			return canonical
		}
	}

	parts := strings.Split(normalized, "-")
	base := parts[0]

	if base == "zh" {
		for _, p := range parts[1:] {
			if p == "hant" || p == "tw" || p == "hk" || p == "mo" {
				return "zh-TW"
			}
		}
		return "zh-CN"
	}

	if base == "pt" {
		return "pt-BR"
	}

	if base == "in" {
		return "id"
	}

	for _, canonical := range SupportedLocales {
		if strings.EqualFold(canonical, base) {
			return canonical
		}
	}

	return DefaultLocale
}

// ParseAcceptLanguage picks the first matching supported locale from an HTTP Accept-Language header.
func ParseAcceptLanguage(header string) string {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return DefaultLocale
	}
	for _, seg := range strings.Split(trimmed, ",") {
		tag := strings.TrimSpace(strings.Split(seg, ";")[0])
		if tag == "" || tag == "*" {
			continue
		}
		norm := NormalizeLocale(tag)
		if norm != DefaultLocale || strings.HasPrefix(strings.ToLower(tag), "en") {
			return norm
		}
	}
	return DefaultLocale
}
