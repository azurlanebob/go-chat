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
		{Name: "groq", Model: "qwen/qwen3.8-27b", Streamer: director.NewOpenAICompatibleStreamer(primarySrv.URL, "k1", "qwen/qwen3.8-27b")},
		{Name: "gptproto", Model: "gpt-4o-mini", Streamer: director.NewOpenAICompatibleStreamer(secondarySrv.URL, "k2", "gpt-4o-mini")},
	}, 0, nil)

	room := domain.RoomContext{RoomID: "tavern-1", Scene: domain.SceneSnapshot{Location: "港邊酒館"}}
	turn := director.TurnSpec{SenderType: domain.SenderNarrator, SenderID: "narrator", SenderName: "場景旁白"}

	// First call: primary returns 429 -> seamlessly fails over to secondary
	meta := &director.LLMCallMeta{}
	got1, err := router.StreamTurn(director.WithLLMCallMeta(context.Background(), meta), room, nil, turn, "測試", func(string) error { return nil })
	if err != nil {
		t.Fatalf("first StreamTurn failed: %v", err)
	}
	if got1 != "備援酒館已就緒" {
		t.Fatalf("unexpected first output: %q", got1)
	}
	if meta.Provider != "gptproto" || meta.Model != "gpt-4o-mini" || !meta.FallbackUsed {
		t.Fatalf("unexpected call meta: %+v", meta)
	}
	snap := router.StatusSnapshot()
	if snap.ActiveProvider != "gptproto" || !snap.FallbackActive || len(snap.Chain) != 2 || snap.Chain[0].Healthy || !snap.Chain[1].Healthy {
		t.Fatalf("unexpected status snapshot after 429: %+v", snap)
	}
	if primaryHits != 1 || secondaryHits != 1 {
		t.Fatalf("expected primary=1 secondary=1, got primary=%d secondary=%d", primaryHits, secondaryHits)
	}

	// Second call within cooldown: skips primary completely and hits secondary directly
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

func TestBuildSystemPromptIsolatesNPCKnowledgeAndInjectsVisibility(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風", TimeOfDay: "黃昏", Atmosphere: "溫暖熱鬧"},
	}

	speaker := &domain.PlayerCharacterContext{
		ID:   "01JCHAR0000000000000000001",
		Name: "卡爾",
		VisibilityProfile: domain.VisibilityProfile{
			Race:             "人類",
			BodyType:         "高大結實",
			AppearanceNotes:  "斗篷邊緣有些微焦痕",
			VisibleEquipment: domain.CardEntryList{{Value: "略微生鏽的鐵錘", Status: domain.CardStatusConfirmed}},
		},
	}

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
				LearnedAt:       "2026-12-16T10:30:00Z",
			},
		},
	}, "玩家發言")

	for _, want := range []string{"人類", "高大結實", "略微生鏽的鐵錘", "會用微弱聖光與打鐵", "玩家轉述", "吟遊詩人・洛克", "2026-12-16 10:30", "認知隔離鐵則", "人生目標", "世故圓融"} {
		if !strings.Contains(innkeeperPrompt, want) {
			t.Fatalf("expected innkeeper prompt to contain %q, got:\n%s", want, innkeeperPrompt)
		}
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
	if strings.Contains(knightPrompt, "卡爾") {
		t.Fatalf("knight prompt leaked unrevealed character name:\n%s", knightPrompt)
	}
	if strings.Contains(knightPrompt, "會用微弱聖光與打鐵") {
		t.Fatalf("knight prompt leaked innkeeper-only knowledge:\n%s", knightPrompt)
	}
	if !strings.Contains(knightPrompt, "尚未得知該角色任何姓名") {
		t.Fatalf("expected knight prompt to state zero private knowledge, got:\n%s", knightPrompt)
	}
}
