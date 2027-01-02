package director_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

type bob50CompleterSpy struct {
	mu           sync.Mutex
	scenePrompts []string
	transCalls   int
	sceneReply   string
}

func (s *bob50CompleterSpy) Complete(_ context.Context, sys, user string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.Contains(sys, "PROPER NOUN & NAME RULE") || strings.Contains(sys, "literary localization engine") {
		s.transCalls++
		return `{"translated_text":"Async English Canonical Translation"}`, nil
	}
	if strings.Contains(sys, "Layer 3 Multi-Character Scene Performer") {
		s.scenePrompts = append(s.scenePrompts, sys+"\n\n"+user)
		if s.sceneReply != "" {
			return s.sceneReply, nil
		}
		return `{"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","action":"擦拭著木質吧台","dialogue":"歡迎光臨，先坐下來暖暖身子吧，旅人。","internal_thought":"Observing the newcomer quietly.","affinity_delta":2}]}`, nil
	}
	if strings.Contains(sys, "Decision") || strings.Contains(sys, "choreographer") {
		return `{"intent_type":"chat","round_mode":"npc_beats","estimated_elapsed_bucket":"brief","asset_op":"none","world_op":"none","narrator_only":false,"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","speaker_name":"老闆娘・艾琳","cue":"reply"}]}`, nil
	}
	return `{"skip":true}`, nil
}

func (s *bob50CompleterSpy) TransCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transCalls
}

func (s *bob50CompleterSpy) ScenePrompts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.scenePrompts...)
}

type bob50NoopStreamer struct{}

func (b *bob50NoopStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, _ director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	_ = onChunk("「歡迎光臨。」")
	return "「歡迎光臨。」", nil
}

func TestBOB50_NativeLocaleDirectGenerationAndAsyncEnglishBackfill(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()

	charID := "01JFBOB50CHAR00000000001"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:      charID,
		WorldID: domain.DefaultWorldID,
		Name:    "無名旅人",
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "人類",
			Gender:          "男性",
			BodyType:        "勻稱",
			AppearanceNotes: "一般長相",
		},
	})

	spy := &bob50CompleterSpy{}
	d := director.NewSceneDirector(repo, mem, mem, &bob50NoopStreamer{}, 2, nil)
	d.SetCompleter(spy)
	d.SetTranslator(director.NewLLMTranslator(spy, nil))
	d.RegisterConnectionLocale(ctx, "tavern-bob50", "conn-tw", "zh-TW")

	// Before async tasks finish, turn returns immediately in zh-TW without waiting on translation
	msgs, err := d.HandleUserMessageWithLocale(
		ctx,
		"tavern-bob50",
		"player-tw",
		"無名旅人",
		charID,
		nil,
		"老闆娘，今晚有什麼熱食嗎？",
		"zh-TW",
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	if len(msgs) != 2 ||
		msgs[0].EntryType != domain.EntryTypeAction || msgs[0].BeatType != string(director.BeatTypeActionOnly) ||
		msgs[1].EntryType != domain.EntryTypeDialogue || msgs[1].BeatType != string(director.BeatTypeDialogue) {
		t.Fatalf("expected split action_only + dialogue NPC beat replies, got %+v", msgs)
	}
	if msgs[1].SourceLocale != "zh-TW" {
		t.Fatalf("expected native zh-TW source_locale, got %q", msgs[1].SourceLocale)
	}
	if msgs[1].OriginalContent == nil || !strings.Contains(*msgs[1].OriginalContent, "歡迎光臨") {
		t.Fatalf("expected native zh-TW original_content, got %+v", msgs[1].OriginalContent)
	}

	// Verify Layer 3 prompt instructed native zh-TW output and fed Chinese history directly
	prompts := spy.ScenePrompts()
	if len(prompts) == 0 {
		t.Fatalf("expected Layer 3 scene_beats prompt")
	}
	if !strings.Contains(prompts[0], "繁體中文") || !strings.Contains(prompts[0], "老闆娘，今晚有什麼熱食嗎？") {
		t.Fatalf("expected Layer 3 prompt to enforce Traditional Chinese direct generation and native Chinese history, got:\n%s", prompts[0])
	}

	// Wait for Layer 4 async English backfill
	d.WaitBackgroundTasks()

	if spy.TransCalls() == 0 {
		t.Fatalf("expected Layer 4 async English canonical backfill to run")
	}

	// Stored messages in repo should now have Canonical English in content AND native original preserved
	stored, err := repo.FetchCursorPageForCharacter(ctx, "tavern-bob50", charID, "", 10, 0)
	if err != nil || len(stored) < 2 {
		t.Fatalf("expected >= 2 stored messages, got %d err=%v", len(stored), err)
	}
	for _, m := range stored {
		if m.SourceLocale != "zh-TW" {
			t.Fatalf("expected source_locale=zh-TW, got %q", m.SourceLocale)
		}
		if m.Content != "Async English Canonical Translation" {
			t.Fatalf("expected asynchronously backfilled Canonical English in chat_messages.content, got %q", m.Content)
		}
		if m.OriginalContent == nil || *m.OriginalContent == "" {
			t.Fatalf("expected original_content preserved on %s", m.ID)
		}
		twView := domain.ResolveMessageForLocale(m, "zh-TW", "")
		if twView.Content != *m.OriginalContent || twView.IsTranslated || twView.TranslationPending {
			t.Fatalf("expected zh-TW viewer to see native original with is_translated=false, got %+v", twView)
		}
		enView := domain.ResolveMessageForLocale(m, "en", "")
		if enView.Content != "Async English Canonical Translation" || !enView.IsTranslated || enView.TranslationPending {
			t.Fatalf("expected en viewer to see backfilled English with is_translated=true, got %+v", enView)
		}
	}
}

func TestBOB50_All11LocalesPromptLanguageInstructions(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風", TimeOfDay: "黃昏", Atmosphere: "平靜"},
	}
	npc := domain.NPC{
		ID:            "npc-innkeeper",
		Name:          "老闆娘・艾琳",
		CanonicalName: "Innkeeper · Irene",
		Translations:  map[string]string{"en": "Innkeeper · Irene", "zh-TW": "老闆娘・艾琳", "ja": "女将・アイリーン"},
		PersonaPrompt: "親切的酒館主人",
		SpeakingStyle: "溫暖熱情",
	}
	for _, loc := range domain.SupportedLocales {
		prompt := director.BuildSystemPromptWithWorld(room, director.TurnSpec{
			SenderType:   domain.SenderNPC,
			SenderID:     npc.ID,
			SenderName:   npc.Name,
			NPC:          &npc,
			TargetLocale: loc,
		}, "chat", nil)
		if loc == "en" {
			if !strings.Contains(prompt, "natural, in-character English") {
				t.Fatalf("expected English output instruction for en")
			}
			continue
		}
		if strings.Contains(prompt, "in natural, in-character English") {
			t.Fatalf("did not expect English-only output instruction for native locale %q", loc)
		}
		if loc == "zh-TW" && !strings.Contains(prompt, "繁體中文") {
			t.Fatalf("expected Traditional Chinese output rule for zh-TW")
		}
		if loc == "ja" && !strings.Contains(prompt, "女将・アイリーン") {
			t.Fatalf("expected localized NPC name in prompt for ja")
		}
	}
}

func TestBOB50_SecretLeakageSanitizerUsesLocalizedFallbackForNonEnglish(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()

	charID := "01JFBOB50SECRET000000001"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:      charID,
		WorldID: domain.DefaultWorldID,
		Name:    "亞瑟",
		IdentityCard: domain.IdentityCard{
			Names: domain.CardEntryList{{Value: "亞瑟", Status: domain.CardStatusConfirmed}},
		},
	})

	spy := &bob50CompleterSpy{
		sceneReply: `{"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","action":"微笑點頭","dialogue":"亞瑟，歡迎來到港邊酒館！","internal_thought":"friendly"}]}`,
	}
	d := director.NewSceneDirector(repo, mem, mem, &bob50NoopStreamer{}, 2, nil)
	d.SetCompleter(spy)

	msgs, err := d.HandleUserMessageWithLocale(ctx, "tavern-secret", "u1", "無名旅人", charID, nil, "老闆娘妳好。", "zh-TW")
	if err != nil || len(msgs) != 2 {
		t.Fatalf("unexpected err=%v msgs=%+v", err, msgs)
	}
	for _, m := range msgs {
		if strings.Contains(m.EffectiveText(), "亞瑟") {
			t.Fatalf("expected undisclosed player name to be masked, got %q", m.EffectiveText())
		}
	}
	got := msgs[1].EffectiveText()
	if !strings.Contains(got, "無名旅人") {
		t.Fatalf("expected localized actor fallback label '無名旅人' instead of English 'traveler', got %q", got)
	}
}
