package director_test

import (
	"context"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
)

func TestSentenceSplitterAvoidsDecimalsAndFlushesTail(t *testing.T) {
	var s director.SentenceSplitter
	var got []string

	chunks := []string{
		"The potion costs 3.5 ",
		"gold coins. ",
		"Will you buy it? ",
		"\"Yes!\" said the traveler",
	}
	for _, c := range chunks {
		got = append(got, s.Push(c)...)
	}
	got = append(got, s.Flush()...)

	want := []string{
		"The potion costs 3.5 gold coins.",
		"Will you buy it?",
		"\"Yes!\"",
		"said the traveler",
	}
	if len(got) != len(want) {
		t.Fatalf("expected %d sentences (%+v), got %d (%+v)", len(want), want, len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("sentence %d: want %q, got %q", i, want[i], got[i])
		}
	}
}

type mockJSONCompleter struct {
	lastSys  string
	lastUser string
	resp     string
}

func (m *mockJSONCompleter) Complete(_ context.Context, sys, user string) (string, error) {
	m.lastSys = sys
	m.lastUser = user
	return m.resp, nil
}

func TestLLMTranslatorParsesJSONAndSkipsIdenticalLocales(t *testing.T) {
	comp := &mockJSONCompleter{resp: "```json\n{\"translated_text\": \"歡迎來到星錨酒館。\"}\n```"}
	tr := director.NewLLMTranslator(comp, nil)

	same, err := tr.Translate(context.Background(), "Welcome!", "en", "en")
	if err != nil || same != "Welcome!" || comp.lastUser != "" {
		t.Fatalf("expected same-locale short-circuit, got %q err=%v", same, err)
	}

	got, err := tr.Translate(context.Background(), "Welcome to Star Anchor Tavern.", "en", "zh-TW")
	if err != nil {
		t.Fatalf("Translate failed: %v", err)
	}
	if got != "歡迎來到星錨酒館。" {
		t.Fatalf("unexpected translation: %q", got)
	}
	if !strings.Contains(comp.lastSys, "zh-TW") {
		t.Fatalf("expected target locale zh-TW in prompt: %s", comp.lastSys)
	}
}

func TestLocaleNormalizationAndMessageResolution(t *testing.T) {
	if len(domain.SupportedLocales) != 11 {
		t.Fatalf("expected 11 canonical locales, got %d", len(domain.SupportedLocales))
	}
	cases := map[string]string{
		"zh-Hant-HK": "zh-TW",
		"zh_TW":      "zh-TW",
		"zh-Hans":    "zh-CN",
		"zh":         "zh-CN",
		"pt-PT":      "pt-BR",
		"in-ID":      "id",
		"ja-JP":      "ja",
		"ar-SA":      "en",
	}
	for in, want := range cases {
		if got := domain.NormalizeLocale(in); got != want {
			t.Fatalf("NormalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}

	orig := "こんばんは"
	msg := domain.Message{
		ID:              "msg-1",
		SourceLocale:    "ja",
		Content:         "Good evening",
		OriginalContent: &orig,
	}

	jaView := domain.ResolveMessageForLocale(msg, "ja", "")
	if jaView.Content != "こんばんは" || jaView.IsTranslated || jaView.TranslationPending {
		t.Fatalf("unexpected ja view: %+v", jaView)
	}

	enView := domain.ResolveMessageForLocale(msg, "en", "")
	if enView.Content != "Good evening" || !enView.IsTranslated || enView.TranslationPending {
		t.Fatalf("unexpected en view: %+v", enView)
	}

	twView := domain.ResolveMessageForLocale(msg, "zh-TW", "晚安")
	if twView.Content != "晚安" || !twView.IsTranslated || twView.TranslationPending || twView.CanonicalContent != "Good evening" {
		t.Fatalf("unexpected zh-TW view: %+v", twView)
	}

	frPending := domain.ResolveMessageForLocale(msg, "fr", "")
	if frPending.Content != "Good evening" || !frPending.TranslationPending {
		t.Fatalf("unexpected fr pending view: %+v", frPending)
	}
}
