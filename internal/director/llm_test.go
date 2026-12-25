package director_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
)

func TestOpenAICompatibleStreamerParsesSSE(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("expected Bearer auth header, got %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`data: {"choices":[{"delta":{"content":"海風"}}]}`,
			`data: {"choices":[{"delta":{"content":"轉涼了，"}}]}`,
			`data: {"choices":[{"delta":{"content":"喝碗熱湯吧！"}}]}`,
			`data: [DONE]`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "%s\n\n", c)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	streamer := director.NewOpenAICompatibleStreamer(srv.URL, "test-key", "qwen2.5:7b")
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "微風轉涼"},
	}
	turn := director.TurnSpec{
		SenderType: domain.SenderNarrator,
		SenderID:   "narrator",
		SenderName: "場景旁白",
	}

	var received []string
	full, err := streamer.StreamTurn(context.Background(), room, nil, turn, "天氣變化", func(chunk string) error {
		received = append(received, chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamTurn failed: %v", err)
	}
	if full != "海風轉涼了，喝碗熱湯吧！" {
		t.Fatalf("unexpected full output: %q", full)
	}
	if strings.Join(received, "|") != "海風|轉涼了，|喝碗熱湯吧！" {
		t.Fatalf("unexpected chunks: %+v", received)
	}
}

func TestFallbackStreamerFailsOverOn429AndRespectsCooldown(t *testing.T) {
	primaryHits := 0
	primarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		primaryHits++
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate limit exceeded"}`))
	}))
	defer primarySrv.Close()

	secondaryHits := 0
	secondarySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secondaryHits++
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"備援酒館已就緒\"}}]}\n\n")
		fmt.Fprintf(w, "data: [DONE]\n\n")
	}))
	defer secondarySrv.Close()

	router := director.NewFallbackStreamer([]director.NamedStreamer{
		{Key: "groq_primary", Name: "groq", Model: "qwen/qwen3.8-27b", Streamer: director.NewOpenAICompatibleStreamer(primarySrv.URL, "k1", "qwen/qwen3.8-27b")},
		{Key: "openrouter_free", Name: "openrouter", Model: "google/gemma-4-31b-it:free", Streamer: director.NewOpenAICompatibleStreamer(secondarySrv.URL, "k2", "google/gemma-4-31b-it:free")},
	}, 0, nil)

	room := domain.RoomContext{RoomID: "tavern-1", Scene: domain.SceneSnapshot{Location: "港邊酒館"}}
	turn := director.TurnSpec{SenderType: domain.SenderNarrator, SenderID: "narrator", SenderName: "場景旁白"}

	meta := &director.LLMCallMeta{}
	got1, err := router.StreamTurn(director.WithLLMCallMeta(context.Background(), meta), room, nil, turn, "測試", func(string) error { return nil })
	if err != nil {
		t.Fatalf("first StreamTurn failed: %v", err)
	}
	if got1 != "備援酒館已就緒" {
		t.Fatalf("unexpected first output: %q", got1)
	}
	if meta.Provider != "openrouter" || meta.Model != "google/gemma-4-31b-it:free" || !meta.FallbackUsed {
		t.Fatalf("unexpected call meta: %+v", meta)
	}
	snap := router.StatusSnapshot()
	if snap.ActiveProvider != "openrouter" || !snap.FallbackActive || len(snap.Chain) != 2 || snap.Chain[0].Healthy || !snap.Chain[1].Healthy {
		t.Fatalf("unexpected status snapshot after 429: %+v", snap)
	}
	if primaryHits != 1 || secondaryHits != 1 {
		t.Fatalf("expected primary=1 secondary=1, got primary=%d secondary=%d", primaryHits, secondaryHits)
	}

	got2, err := router.StreamTurn(context.Background(), room, nil, turn, "測試2", func(string) error { return nil })
	if err != nil {
		t.Fatalf("second StreamTurn failed: %v", err)
	}
	if got2 != "備援酒館已就緒" {
		t.Fatalf("unexpected second output: %q", got2)
	}
	if primaryHits != 1 || secondaryHits != 2 {
		t.Fatalf("expected primary skipped during cooldown (primary=1 secondary=2), got primary=%d secondary=%d", primaryHits, secondaryHits)
	}
}

func TestBuildSystemPromptIsolatesNameAgeAndUsesStarCalendar(t *testing.T) {
	st := domain.StarTime{Year: 1100, Month: 3, Day: 15, Hour: 18, Minute: 30}
	scene := domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風", Atmosphere: "溫暖熱鬧"}
	domain.SyncSceneCalendar(&scene, st, domain.DefaultCalendars()["orion"])

	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  scene,
	}

	speaker := &domain.PlayerCharacterContext{
		ID:            "01JCHAR0000000000000000001",
		Name:          "secret-name-卡爾",
		Age:           450,
		BirthStarYear: 650,
		VisibilityProfile: domain.VisibilityProfile{
			Race:             "人類",
			BodyType:         "高大結實",
			AppearanceNotes:  "斗篷邊緣有些微焦痕",
			VisibleEquipment: domain.CardEntryList{{Value: "略微生鏽的鐵錘", Status: domain.CardStatusConfirmed}},
		},
	}

	learnedTime := domain.StarTime{Year: 1100, Month: 2, Day: 10, Hour: 14, Minute: 0}
	innkeeperPrompt := director.BuildSystemPrompt(room, director.TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   "npc-innkeeper",
		SenderName: "老闆娘・艾琳",
		NPC: &domain.NPC{
			ID:            "npc-innkeeper",
			Name:          "老闆娘・艾琳",
			PersonaPrompt: "熱情爽朗的老闆娘",
			SpeakingStyle: "親切自然",
			LifeGoal:      "把酒館經營成港邊最溫暖的避風港",
			PersonalityProfile: &domain.NPCPersonalityProfile{
				SuspicionLevel: 40,
				Directness:     65,
				Warmth:         90,
				Curiosity:      75,
				Traits:         []string{"世故圓融"},
			},
		},
		Speaker: speaker,
		KnownFacts: []domain.NPCKnowledgeFact{
			{
				FactCategory:    "skill",
				FactContent:     "會用微弱聖光與打鐵",
				SourceType:      "heard_from_player",
				SourceActorName: "吟遊詩人・洛克",
				LearnedStarTime: &learnedTime,
			},
		},
	}, "玩家發言")

	for _, want := range []string{
		"星歷 1100 年 3 月 15 日 18:30（春） · 奧瑞恩曆 100 年",
		"人類", "高大結實", "略微生鏽的鐵錘", "會用微弱聖光與打鐵",
		"玩家轉述", "吟遊詩人・洛克", "星歷 1100 年 2 月 10 日 14:00",
		"認知與時間隔離鐵則", "人生目標", "世故圓融",
	} {
		if !strings.Contains(innkeeperPrompt, want) {
			t.Fatalf("expected innkeeper prompt to contain %q, got:\n%s", want, innkeeperPrompt)
		}
	}
	// Crucial cognitive isolation: speaker.Name and speaker.Age (450) MUST NOT leak into the prompt!
	if strings.Contains(innkeeperPrompt, "secret-name-卡爾") {
		t.Fatalf("prompt leaked character name without identity knowledge:\n%s", innkeeperPrompt)
	}
	if strings.Contains(innkeeperPrompt, "450") || strings.Contains(innkeeperPrompt, "650") {
		t.Fatalf("prompt leaked character real age or birth year:\n%s", innkeeperPrompt)
	}

	knightPrompt := director.BuildSystemPrompt(room, director.TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   "npc-knight",
		SenderName: "流浪劍士・雷恩",
		NPC: &domain.NPC{
			ID:            "npc-knight",
			Name:          "流浪劍士・雷恩",
			PersonaPrompt: "冷靜敏銳的劍士",
			SpeakingStyle: "簡短沉穩",
		},
		Speaker:    speaker,
		KnownFacts: nil,
	}, "玩家發言")

	if !strings.Contains(knightPrompt, "略微生鏽的鐵錘") {
		t.Fatalf("expected knight prompt to contain public visible equipment, got:\n%s", knightPrompt)
	}
	if strings.Contains(knightPrompt, "secret-name-卡爾") || strings.Contains(knightPrompt, "卡爾") {
		t.Fatalf("knight prompt leaked unrevealed character name:\n%s", knightPrompt)
	}
	if strings.Contains(knightPrompt, "會用微弱聖光與打鐵") {
		t.Fatalf("knight prompt leaked innkeeper-only knowledge:\n%s", knightPrompt)
	}
	if !strings.Contains(knightPrompt, "尚未得知該角色任何姓名") {
		t.Fatalf("expected knight prompt to state zero private knowledge, got:\n%s", knightPrompt)
	}
}

func TestStarCalendarMathAndTimeParser(t *testing.T) {
	start := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	if start.Season() != "冬" {
		t.Fatalf("month 1 should be 冬, got %s", start.Season())
	}

	// Advance 3 months -> 1100-04-01 (春)
	intent := director.ParseTimeIntent("過了三個月，我再次推開酒館的木門")
	if intent.Kind != director.TimeIntentExplicit || intent.Months != 3 {
		t.Fatalf("expected explicit 3 months, got %+v", intent)
	}
	after3M, major := director.ApplyTimeIntent(start, intent)
	if !major || after3M.Year != 1100 || after3M.Month != 4 || after3M.Day != 1 || after3M.Season() != "春" {
		t.Fatalf("unexpected time after 3 months: %+v", after3M)
	}

	// Hypothetical should NOT advance time
	hyp := director.ParseTimeIntent("如果過了三個月，不知道鎮上會變成什麼樣子")
	if hyp.Kind != director.TimeIntentNone {
		t.Fatalf("hypothetical phrase should not advance time, got %+v", hyp)
	}

	// Fuzzy phrase should pause and trigger confirmation
	fuzzy := director.ParseTimeIntent("過了一段時間後，我走進酒館")
	if fuzzy.Kind != director.TimeIntentFuzzy {
		t.Fatalf("expected fuzzy time intent, got %+v", fuzzy)
	}

	// Next morning should set to day+1 06:00
	morningIntent := director.ParseTimeIntent("睡到隔天清晨，我走下樓梯")
	if morningIntent.Kind != director.TimeIntentNextMorning {
		t.Fatalf("expected next morning intent, got %+v", morningIntent)
	}
	afterMorning, _ := director.ApplyTimeIntent(start, morningIntent)
	if afterMorning.Day != 2 || afterMorning.Hour != 6 || afterMorning.Minute != 0 || afterMorning.TimeOfDay() != "清晨" {
		t.Fatalf("unexpected next morning time: %+v", afterMorning)
	}
}

func TestBuildSystemPromptIncludesRaceVisualTraits(t *testing.T) {
	st := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	scene := domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風", Atmosphere: "溫暖熱鬧"}
	domain.SyncSceneCalendar(&scene, st, domain.DefaultCalendars()["orion"])

	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  scene,
		NPCs: []domain.NPC{
			{ID: "npc-innkeeper", Name: "老闆娘・艾琳", IsActive: true, IsEngaged: true},
			{ID: "npc-knight", Name: "流浪劍士・雷恩", IsActive: true, IsEngaged: true},
		},
	}
	speaker := &domain.PlayerCharacterContext{
		ID:            "01JCHAR0000000000000000002",
		Name:          "無名旅人",
		Age:           24,
		BirthStarYear: 1076,
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "星詠混血",
			BodyType:        "一般體型",
			AppearanceNotes: "一般長相",
		},
	}

	prompt := director.BuildSystemPrompt(room, director.TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   "npc-innkeeper",
		SenderName: "老闆娘・艾琳",
		NPC: &domain.NPC{
			ID:            "npc-innkeeper",
			Name:          "老闆娘・艾琳",
			PersonaPrompt: "熱情爽朗的老闆娘",
			SpeakingStyle: "親切自然",
		},
		Speaker: speaker,
	}, "玩家發言")

	for _, want := range []string{"星詠混血", "星塵般的銀藍或紫金微光", "星紋印記", "單一角色發言鐵則", "流浪劍士・雷恩", "NEVER narrate actions or write dialogue for any other character"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected prompt to include %q, got:\n%s", want, prompt)
		}
	}
}

func TestBuildSystemPromptCapsKnownFactsWhilePreservingCoreIdentity(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館"},
	}
	speaker := &domain.PlayerCharacterContext{
		ID:   "01JCHAR0000000000000000099",
		Name: "亞瑟",
		VisibilityProfile: domain.VisibilityProfile{
			Race: "人類",
		},
	}

	var facts []domain.NPCKnowledgeFact
	for i := 30; i >= 1; i-- {
		facts = append(facts, domain.NPCKnowledgeFact{
			ID:           fmt.Sprintf("story-%d", i),
			FactCategory: "story",
			FactContent:  fmt.Sprintf("旅途見聞紀錄 #%02d", i),
			SourceType:   "observed",
		})
	}
	facts = append(facts, domain.NPCKnowledgeFact{
		ID:           "id-arthur",
		FactCategory: "identity",
		FactContent:  "自報姓名為「亞瑟」",
		SourceType:   "self_disclosed",
	})

	prompt := director.BuildSystemPrompt(room, director.TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   "npc-innkeeper",
		SenderName: "老闆娘・艾琳",
		NPC: &domain.NPC{
			ID:   "npc-innkeeper",
			Name: "老闆娘・艾琳",
		},
		Speaker:    speaker,
		KnownFacts: facts,
	}, "你好")

	if !strings.Contains(prompt, "自報姓名為「亞瑟」") {
		t.Fatalf("expected core identity fact retained in prompt, got:\n%s", prompt)
	}
	if !strings.Contains(prompt, "旅途見聞紀錄 #30") {
		t.Fatalf("expected newest general fact #30 in prompt")
	}
	if strings.Contains(prompt, "旅途見聞紀錄 #01") {
		t.Fatalf("expected older general fact #01 evicted to bound prompt size")
	}
}
