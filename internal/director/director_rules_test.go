package director_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestGreetingFemaleElfQuestionAndEmptyLLMSpawnRecovery(t *testing.T) {
	q := "哈囉女精靈，妳能跟我說話嗎？"
	if director.IsSpeculativeOrHearsay(q) {
		t.Fatalf("expected direct greeting question %q not to be treated as speculative/hearsay", q)
	}
	if !director.ShouldEvaluateSceneTransition(q, false) {
		t.Fatalf("expected ShouldEvaluateSceneTransition(%q) = true", q)
	}

	// Case 1a (BOB-27): When LLM returns valid JSON with spawned_npcs: [], respect LLM decision and do NOT override with heuristic fallback.
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetTransitionCooldown(1 * time.Minute)
	d.SetCompleter(&scriptCompleter{
		resp: `{"is_transition":false,"reason":"","engaged_npc_names":[],"responding_npc_names":[],"spawned_npcs":[]}`,
	})

	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", q); err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if rc := d.GetOrDefaultRoom("tavern-1"); len(rc.NPCs) != 2 {
		t.Fatalf("expected valid empty LLM spawned_npcs not to be overridden by heuristic, got %+v", rc.NPCs)
	}

	// Case 1b: When LLM errors/times out on scene transition, heuristic fallback recovers and spawns 女精靈.
	repoErr := repository.NewMemoryMessageRepository()
	memErr := repository.NewMemoryCacheAndBroker()
	dErr := director.NewSceneDirector(repoErr, memErr, memErr, &spyNarratorStreamer{}, 3, nil)
	dErr.SetTransitionCooldown(1 * time.Minute)
	dErr.SetCompleter(&scriptCompleter{
		err: errors.New("llm unavailable"),
	})

	chErr, unsubErr, _ := memErr.Subscribe(context.Background(), "tavern-1")
	defer unsubErr()
	msgs, err := dErr.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", q)
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if cm, ok := confirmCreationPromptsFromStream(t, dErr, chErr, "tavern-1"); ok {
		msgs = cm
	}
	rc := dErr.GetOrDefaultRoom("tavern-1")
	if len(rc.NPCs) != 3 || rc.NPCs[2].Name != "女精靈" || !rc.NPCs[2].IsEngaged {
		t.Fatalf("expected 女精靈 to be spawned and engaged on LLM error fallback, got %+v", rc.NPCs)
	}
	if len(msgs) != 2 || msgs[0].SenderType != domain.SenderNarrator || msgs[1].SenderName == nil || *msgs[1].SenderName != "女精靈" {
		t.Fatalf("expected only [narrator, 女精靈] to respond without innkeeper/knight interrupting, got %+v", msgs)
	}

	// Case 2: Follow-up waiting message without repeating "女精靈" recovers unspawned 女精靈 from recent history
	repo2 := repository.NewMemoryMessageRepository()
	mem2 := repository.NewMemoryCacheAndBroker()
	_ = repo2.SaveMessage(context.Background(), domain.Message{
		ID:         domain.NewULID(),
		RoomID:     "tavern-2",
		SenderType: domain.SenderUser,
		SenderID:   "u1",
		Content:    "我對女精靈打聲招呼並等待他的回應",
	})
	d2 := director.NewSceneDirector(repo2, mem2, mem2, &spyNarratorStreamer{}, 3, nil)
	ch2, unsub2, _ := mem2.Subscribe(context.Background(), "tavern-2")
	defer unsub2()
	msgs2, err := d2.HandleUserMessage(context.Background(), "tavern-2", "u1", "無名旅人", "我不放棄，依然再等等回復。")
	if err != nil {
		t.Fatalf("waiting follow-up failed: %v", err)
	}
	if cm2, ok := confirmCreationPromptsFromStream(t, d2, ch2, "tavern-2"); ok {
		msgs2 = cm2
	}
	rc2 := d2.GetOrDefaultRoom("tavern-2")
	if len(rc2.NPCs) != 3 || rc2.NPCs[2].Name != "女精靈" || !rc2.NPCs[2].IsEngaged {
		t.Fatalf("expected waiting follow-up to recover 女精靈 from recent history, got %+v", rc2.NPCs)
	}
	if len(msgs2) != 2 || msgs2[1].SenderName == nil || *msgs2[1].SenderName != "女精靈" {
		t.Fatalf("expected [narrator, 女精靈] on recovery, got %+v", msgs2)
	}
}

func TestAutoAdvanceOneMinuteEveryThreeMessagesAllTypes(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)

	charID := "char-tick-1"
	startST := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:                   charID,
		Name:                 "無名旅人",
		CurrentStarTime:      &startST,
		CurrentStarTimestamp: startST.ToTimestamp(),
	})

	ch, unsub, err := mem.Subscribe(context.Background(), "tavern-1")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer unsub()

	// Round 1 (1 user + 1 NPC = 2 msgs) -> still 18:30 (count=2 < 3)
	if _, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "u1", "無名旅人", charID, nil, "今天風有點大。"); err != nil {
		t.Fatalf("round 1 failed: %v", err)
	}
	rcMid := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", "", charID)
	if rcMid.Scene.StarTime == nil || rcMid.Scene.StarTime.Minute != 30 {
		t.Fatalf("expected minute 30 after 2 messages, got %+v", rcMid.Scene.StarTime)
	}

	// Round 2 (1 user + 1 NPC = 2 more msgs -> total 4 msgs) -> auto-advances to 18:31 (remainder 1)!
	if _, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "u1", "無名旅人", charID, nil, "桌上還有熱茶嗎？"); err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	// Round 3 (1 user + 1 NPC = 2 more msgs -> total 3 msgs since 18:31) -> auto-advances to 18:32!
	if _, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "u1", "無名旅人", charID, nil, "再坐一會兒好了。"); err != nil {
		t.Fatalf("round 3 failed: %v", err)
	}

	rcEnd := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", "", charID)
	if rcEnd.Scene.StarTime == nil || rcEnd.Scene.StarTime.Hour != 18 || rcEnd.Scene.StarTime.Minute != 32 {
		t.Fatalf("expected StarTime to advance to 18:32 after 6 messages (1 min per 3 msgs), got %+v", rcEnd.Scene.StarTime)
	}
	charCtx, _ := repo.GetCharacterVisibility(context.Background(), charID)
	if charCtx == nil || charCtx.CurrentStarTime == nil || charCtx.CurrentStarTime.Minute != 32 {
		t.Fatalf("expected character StarTime to advance to 18:32, got %+v", charCtx)
	}

	var sawTickSceneUpdate bool
	for len(ch) > 0 {
		evt := <-ch
		if evt.Type == "scene.updated" && evt.Scene != nil && evt.Scene.StarTime != nil && evt.Scene.StarTime.Minute >= 31 {
			sawTickSceneUpdate = true
		}
	}
	if !sawTickSceneUpdate {
		t.Fatalf("expected scene.updated event broadcasting micro-tick advance")
	}
}

func TestSelectiveNPCTurnsAvoidForcedChorus(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)

	// Direct 1-on-1 addressing -> only 老闆娘・艾琳 replies
	msgs1, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "老闆娘，來杯麥酒！")
	if err != nil {
		t.Fatalf("round 1 failed: %v", err)
	}
	if len(msgs1) != 1 || msgs1[0].SenderID != "npc-innkeeper" {
		t.Fatalf("expected only npc-innkeeper to reply when directly addressed, got %+v", msgs1)
	}

	// Unaddressed follow-up -> stays with npc-innkeeper (continues 1-on-1 conversation instead of interrupting)
	msgs2, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "今天的天氣真冷啊。")
	if err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	if len(msgs2) != 1 || msgs2[0].SenderID != "npc-innkeeper" {
		t.Fatalf("expected follow-up to continue with npc-innkeeper, got %+v", msgs2)
	}
}

type scriptedTurnStreamer struct {
	replies map[string]string
}

func (s *scriptedTurnStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, turn director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	reply := s.replies[turn.SenderID]
	if reply == "" {
		reply = "I hear you clearly."
	}
	if err := onChunk(reply); err != nil {
		return reply, err
	}
	return reply, nil
}

func TestAddressingElfByChineseAndEnglishRoutesToElfNotHalfElfOrInnkeeper(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	roomID := "tavern-elf-routing"
	_ = repo.UpsertRoomNPC(context.Background(), roomID, domain.NPC{
		ID:           "npc-innkeeper",
		Name:         "老闆娘・艾琳",
		Race:         "人類",
		RPGClass:     "酒館掌櫃",
		HomeLocation: "港邊酒館",
		Location:     "港邊酒館",
		IsActive:     true,
		IsEngaged:    true,
	})
	_ = repo.UpsertRoomNPC(context.Background(), roomID, domain.NPC{
		ID:           "npc-knight",
		Name:         "流浪劍士・雷恩",
		Race:         "半精靈",
		RPGClass:     "符文劍士",
		HomeLocation: "港邊酒館",
		Location:     "港邊酒館",
		IsActive:     true,
		IsEngaged:    true,
	})
	_ = repo.UpsertRoomNPC(context.Background(), roomID, domain.NPC{
		ID:           "npc-dyn-elf",
		Name:         "美麗的精靈",
		Race:         "精靈",
		RPGClass:     "旅人",
		HomeLocation: "港邊酒館",
		Location:     "港邊酒館",
		IsDynamic:    true,
		IsActive:     true,
		IsEngaged:    true,
	})

	d := director.NewSceneDirector(repo, mem, mem, &scriptedTurnStreamer{
		replies: map[string]string{
			"npc-dyn-elf":   "I am listening carefully. Let me explain what happened to the relic.",
			"npc-innkeeper": "Fresh stew and ale coming right up!",
		},
	}, 3, nil)
	d.SetTransitionCooldown(1 * time.Minute)

	// Case 1: Chinese short race alias ("精靈") routes strictly to 美麗的精靈, NOT 半精靈 雷恩
	msgs1, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "精靈，你先說明")
	if err != nil {
		t.Fatalf("round 1 failed: %v", err)
	}
	if len(msgs1) != 1 || msgs1[0].SenderID != "npc-dyn-elf" {
		t.Fatalf("expected only npc-dyn-elf to reply to '精靈，你先說明', got %+v", msgs1)
	}

	// Case 2: English race address ("Dear elf") routes strictly to 美麗的精靈
	msgs2, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "Dear elf, I want to find a companion. Would you like to travel with me?")
	if err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	if len(msgs2) != 1 || msgs2[0].SenderID != "npc-dyn-elf" {
		t.Fatalf("expected only npc-dyn-elf to reply to 'Dear elf', got %+v", msgs2)
	}

	// Case 3: Addressing BOTH 精靈 and 老闆娘 triggers both NPCs
	msgs3, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "精靈，先喝一杯吧。老闆娘，菜趕快上上來。")
	if err != nil {
		t.Fatalf("round 3 failed: %v", err)
	}
	if len(msgs3) != 2 {
		t.Fatalf("expected 2 replies (innkeeper + elf), got %d: %+v", len(msgs3), msgs3)
	}
	seen := map[string]bool{msgs3[0].SenderID: true, msgs3[1].SenderID: true}
	if !seen["npc-innkeeper"] || !seen["npc-dyn-elf"] {
		t.Fatalf("expected both npc-innkeeper and npc-dyn-elf, got %+v", seen)
	}

	// Case 4: Word-boundary guard — after talking to innkeeper, "myself" must NOT falsely switch to elf
	if _, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "老闆娘，給我一杯水。"); err != nil {
		t.Fatalf("setup innkeeper round failed: %v", err)
	}
	msgs4, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "I will handle this myself tonight.")
	if err != nil {
		t.Fatalf("round 4 failed: %v", err)
	}
	if len(msgs4) != 1 || msgs4[0].SenderID != "npc-innkeeper" {
		t.Fatalf("word 'myself' must not falsely address elf; expected continuation with npc-innkeeper, got %+v", msgs4)
	}

	// Case 5: Unaddressed follow-up after talking to elf stays with elf ("所以是魔法了？")
	if _, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "精靈，你的武器是什麼？"); err != nil {
		t.Fatalf("setup elf round failed: %v", err)
	}
	msgs5, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "所以是魔法了？")
	if err != nil {
		t.Fatalf("round 5 failed: %v", err)
	}
	if len(msgs5) != 1 || msgs5[0].SenderID != "npc-dyn-elf" {
		t.Fatalf("expected follow-up '所以是魔法了？' to continue with npc-dyn-elf, got %+v", msgs5)
	}

	// Case 6: Negated addressing ("不是問你，流浪劍士，我在問精靈") excludes 流浪劍士 and routes strictly to 精靈
	msgs6, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "不是問你，流浪劍士，我在問精靈")
	if err != nil {
		t.Fatalf("round 6 failed: %v", err)
	}
	if len(msgs6) != 1 || msgs6[0].SenderID != "npc-dyn-elf" {
		t.Fatalf("expected negated addressing to exclude knight and route strictly to npc-dyn-elf, got %+v", msgs6)
	}
}

func TestNPCToNPCHandoffWhenInnkeeperAsksElf(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	roomID := "tavern-handoff"
	_ = repo.UpsertRoomNPC(context.Background(), roomID, domain.NPC{
		ID:           "npc-innkeeper",
		Name:         "老闆娘・艾琳",
		Race:         "人類",
		RPGClass:     "酒館掌櫃",
		HomeLocation: "港邊酒館",
		Location:     "港邊酒館",
		IsActive:     true,
		IsEngaged:    true,
	})
	_ = repo.UpsertRoomNPC(context.Background(), roomID, domain.NPC{
		ID:           "npc-dyn-elf",
		Name:         "美麗的精靈",
		Race:         "精靈",
		RPGClass:     "旅人",
		HomeLocation: "港邊酒館",
		Location:     "港邊酒館",
		IsDynamic:    true,
		IsActive:     true,
		IsEngaged:    true,
	})

	d := director.NewSceneDirector(repo, mem, mem, &scriptedTurnStreamer{
		replies: map[string]string{
			"npc-innkeeper": "Warm stew is coming! By the way, elf maiden, do you have any special food to recommend?",
			// Even if the elf asks a question back to the innkeeper, cap at 1 handoff so it never loops infinitely.
			"npc-dyn-elf": "A light honey-herb bread pairs best with moonberry tea. Innkeeper, do you have any fresh herbs left?",
		},
	}, 3, nil)
	d.SetTransitionCooldown(1 * time.Minute)

	msgs, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "老闆娘，今晚有什麼好吃的？")
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages (innkeeper -> elf handoff, capped at 1 handoff), got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].SenderID != "npc-innkeeper" || msgs[1].SenderID != "npc-dyn-elf" {
		t.Fatalf("expected [npc-innkeeper, npc-dyn-elf], got [%s, %s]", msgs[0].SenderID, msgs[1].SenderID)
	}
}

func TestBuildSystemPromptIncludesFocusedStoryPacingRules(t *testing.T) {
	rc := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風", TimeOfDay: "黃昏"},
	}
	npc := domain.NPC{
		ID:            "npc-dyn-elf",
		Name:          "美麗的精靈",
		Race:          "精靈",
		PersonaPrompt: "舉止優雅的銀髮精靈旅人",
		SpeakingStyle: "溫和從容",
	}
	prompt := director.BuildSystemPrompt(rc, director.TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   npc.ID,
		SenderName: npc.Name,
		NPC:        &npc,
	}, "user_message")

	if !strings.Contains(prompt, "對話聚焦與劇情推進鐵則") {
		t.Fatalf("expected story-pacing section in system prompt")
	}
	if !strings.Contains(prompt, "Directly answer the latest question or invitation") {
		t.Fatalf("expected English direct-answer pacing constraint in system prompt")
	}
}

type flakyFirstSentenceTranslator struct {
	mu          sync.Mutex
	failedFirst bool
}

func (f *flakyFirstSentenceTranslator) Translate(_ context.Context, text, _, dst string) (string, error) {
	if dst == "en" {
		return "Innkeeper, what do you think?", nil
	}
	f.mu.Lock()
	if !f.failedFirst && strings.Contains(text, "focus lies with the elf") && !strings.Contains(text, "true worth") {
		f.failedFirst = true
		f.mu.Unlock()
		return "", errors.New("simulated sentence timeout")
	}
	f.mu.Unlock()
	if strings.Contains(text, "focus lies with the elf") && strings.Contains(text, "true worth") {
		return "我看得出你的注意力在精靈身上，但要小心。評估一個人的真正價值不僅僅是看其能力。", nil
	}
	return "評估一個人的真正價值不僅僅是看其能力。", nil
}

func TestPartialStreamingTranslationDropReTranslatesFullMessage(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	roomID := "tavern-partial-trans"

	d := director.NewSceneDirector(repo, mem, mem, &scriptedTurnStreamer{
		replies: map[string]string{
			"npc-innkeeper": "I see your focus lies with the elf, but be cautious. Assessing one's true worth goes beyond abilities alone.",
		},
	}, 3, nil)
	d.SetTranslator(&flakyFirstSentenceTranslator{})
	d.RegisterConnectionLocale(context.Background(), roomID, "client-1", "zh-TW")

	ch, unsub, err := mem.Subscribe(context.Background(), roomID)
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer unsub()

	msgs, err := d.HandleUserMessage(context.Background(), roomID, "u1", "Meg", "老闆娘，你覺得呢？")
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("expected 1 message, got %d", len(msgs))
	}

	var endTranslation string
	for len(ch) > 0 {
		evt := <-ch
		if evt.Type == "message.stream.end" && evt.MessageID == msgs[0].ID {
			endTranslation = evt.Translations["zh-TW"]
		}
	}
	expectedFull := "我看得出你的注意力在精靈身上，但要小心。評估一個人的真正價值不僅僅是看其能力。"
	if endTranslation != expectedFull {
		t.Fatalf("expected full re-translated zh-TW on stream.end, got %q", endTranslation)
	}

	saved, err := repo.GetTranslations(context.Background(), []string{msgs[0].ID}, "zh-TW")
	if err != nil {
		t.Fatalf("GetTranslations failed: %v", err)
	}
	if saved[msgs[0].ID] != expectedFull {
		t.Fatalf("expected persisted full zh-TW translation (no dropped first sentence), got %q", saved[msgs[0].ID])
	}
}
