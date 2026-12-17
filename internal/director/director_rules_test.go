package director_test

import (
	"context"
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

	// Case 1: LLM returns valid JSON with empty spawned_npcs (e.g. misled by prior chat) -> heuristic recovery still spawns 女精靈
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetTransitionCooldown(1 * time.Minute)
	d.SetCompleter(&scriptCompleter{
		resp: `{"is_transition":false,"reason":"","engaged_npc_names":[],"responding_npc_names":[],"spawned_npcs":[]}`,
	})

	msgs, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", q)
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	rc := d.GetOrDefaultRoom("tavern-1")
	if len(rc.NPCs) != 3 || rc.NPCs[2].Name != "女精靈" || !rc.NPCs[2].IsEngaged {
		t.Fatalf("expected 女精靈 to be spawned and engaged despite empty LLM spawned_npcs, got %+v", rc.NPCs)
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
	msgs2, err := d2.HandleUserMessage(context.Background(), "tavern-2", "u1", "無名旅人", "我不放棄，依然再等等回復。")
	if err != nil {
		t.Fatalf("waiting follow-up failed: %v", err)
	}
	rc2 := d2.GetOrDefaultRoom("tavern-2")
	if len(rc2.NPCs) != 3 || rc2.NPCs[2].Name != "女精靈" || !rc2.NPCs[2].IsEngaged {
		t.Fatalf("expected waiting follow-up to recover 女精靈 from recent history, got %+v", rc2.NPCs)
	}
	if len(msgs2) != 2 || msgs2[1].SenderName == nil || *msgs2[1].SenderName != "女精靈" {
		t.Fatalf("expected [narrator, 女精靈] on recovery, got %+v", msgs2)
	}
}

func TestAutoAdvanceOneMinuteEverySixMessages(t *testing.T) {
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

	// Round 1 (1 user + 1 NPC = 2 msgs) -> still 18:30
	if _, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "u1", "無名旅人", charID, nil, "今天風有點大。"); err != nil {
		t.Fatalf("round 1 failed: %v", err)
	}
	// Round 2 (1 user + 1 NPC = 4 msgs) -> still 18:30
	if _, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "u1", "無名旅人", charID, nil, "桌上還有熱茶嗎？"); err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	rcMid := d.GetOrDefaultRoom("tavern-1")
	if rcMid.Scene.StarTime == nil || rcMid.Scene.StarTime.Minute != 30 {
		t.Fatalf("expected minute 30 after 4 messages, got %+v", rcMid.Scene.StarTime)
	}

	// Round 3 (1 user + 1 NPC = 6 msgs) -> auto-advances to 18:31!
	if _, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "u1", "無名旅人", charID, nil, "再坐一會兒好了。"); err != nil {
		t.Fatalf("round 3 failed: %v", err)
	}

	rcEnd := d.GetOrDefaultRoom("tavern-1")
	if rcEnd.Scene.StarTime == nil || rcEnd.Scene.StarTime.Hour != 18 || rcEnd.Scene.StarTime.Minute != 31 {
		t.Fatalf("expected StarTime to advance to 18:31 after 6 messages, got %+v", rcEnd.Scene.StarTime)
	}
	charCtx, _ := repo.GetCharacterVisibility(context.Background(), charID)
	if charCtx == nil || charCtx.CurrentStarTime == nil || charCtx.CurrentStarTime.Minute != 31 {
		t.Fatalf("expected character StarTime to advance to 18:31, got %+v", charCtx)
	}

	var sawTickSceneUpdate bool
	for len(ch) > 0 {
		evt := <-ch
		if evt.Type == "scene.updated" && evt.Scene != nil && evt.Scene.StarTime != nil && evt.Scene.StarTime.Minute == 31 {
			sawTickSceneUpdate = true
		}
	}
	if !sawTickSceneUpdate {
		t.Fatalf("expected scene.updated event broadcasting 18:31 after 6 messages")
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

	// Unaddressed general chat -> only 1 NPC replies (rotates away from npc-innkeeper to npc-knight)
	msgs2, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "今天的天氣真冷啊。")
	if err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	if len(msgs2) != 1 || msgs2[0].SenderID != "npc-knight" {
		t.Fatalf("expected single rotating npc-knight reply on general remark, got %+v", msgs2)
	}
}
