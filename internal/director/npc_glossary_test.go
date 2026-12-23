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

func TestMedievalDefaultNPCsHaveCanonicalNamesAnd11LocaleTranslations(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	npcs := wp.BuildDefaultNPCs("港邊酒館")
	if len(npcs) != 2 {
		t.Fatalf("expected 2 default NPCs, got %d", len(npcs))
	}

	byID := map[string]domain.NPC{}
	for _, n := range npcs {
		byID[n.ID] = n
	}

	inn := byID["npc-innkeeper"]
	if inn.CanonicalName != "Innkeeper · Irene" || inn.ShortCanonicalName() != "Irene" {
		t.Fatalf("unexpected innkeeper canonical name: %q / short %q", inn.CanonicalName, inn.ShortCanonicalName())
	}
	if len(inn.Translations) != 11 {
		t.Fatalf("expected 11 locale translations for innkeeper, got %d", len(inn.Translations))
	}

	knight := byID["npc-knight"]
	if knight.CanonicalName != "Wandering Blade · Raine" || knight.ShortCanonicalName() != "Raine" {
		t.Fatalf("unexpected knight canonical name: %q / short %q", knight.CanonicalName, knight.ShortCanonicalName())
	}
	if len(knight.Translations) != 11 {
		t.Fatalf("expected 11 locale translations for knight, got %d", len(knight.Translations))
	}
	if knight.LocalizedName("en") != "Wandering Blade · Raine" || knight.LocalizedName("zh-TW") != "流浪劍士・雷恩" {
		t.Fatalf("unexpected localized knight names: en=%q zh-TW=%q", knight.LocalizedName("en"), knight.LocalizedName("zh-TW"))
	}
}

type glossarySpyCompleter struct {
	mu    sync.Mutex
	calls []struct {
		sys  string
		user string
	}
	fn func(callIdx int, sys, user string) string
}

func (g *glossarySpyCompleter) Complete(_ context.Context, sys, user string) (string, error) {
	g.mu.Lock()
	idx := len(g.calls)
	g.calls = append(g.calls, struct {
		sys  string
		user string
	}{sys: sys, user: user})
	fn := g.fn
	g.mu.Unlock()
	if fn != nil {
		return fn(idx, sys, user), nil
	}
	return `{"translated_text":"ok"}`, nil
}

func (g *glossarySpyCompleter) snapshotCalls() []struct {
	sys  string
	user string
} {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]struct {
		sys  string
		user string
	}, len(g.calls))
	copy(out, g.calls)
	return out
}

func (g *glossarySpyCompleter) reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = nil
}

type recordingStreamer struct {
	prompts []string
	reply   string
}

func (r *recordingStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn director.TurnSpec, triggerReason string, onChunk func(chunk string) error) (string, error) {
	wp := director.WorldPackFromContext(ctx)
	sys := director.BuildSystemPromptWithWorld(room, turn, triggerReason, wp)
	r.prompts = append(r.prompts, sys)
	if r.reply != "" {
		_ = onChunk(r.reply)
		return r.reply, nil
	}
	_ = onChunk("I heard you.")
	return "I heard you.", nil
}

func TestTranslatorGlossaryLocksProperNounsAndIsolatesUndisclosedPlayerName(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()

	// Create player with undisclosed birth name "Arthur" (and another secret alias "Shadowborn")
	// Neither is disclosed to NPCs in npc_character_knowledge!
	charID := "01JFTESTCHARGLOSSARY00001"
	err := repo.UpdateCharacterCard(
		ctx,
		charID,
		"Arthur",
		domain.VisibilityProfile{
			Race:            "人類",
			Gender:          "男性",
			BodyType:        "勻稱",
			AppearanceNotes: "一般長相",
		},
		domain.IdentityCard{
			Names: domain.CardEntryList{
				{Value: "Arthur", Status: domain.CardStatusConfirmed, Note: "創角隱藏本名"},
			},
		},
	)
	if err != nil {
		t.Fatalf("UpdateCharacterCard failed: %v", err)
	}

	transComp := &glossarySpyCompleter{
		fn: func(_ int, sys, user string) string {
			if strings.Contains(sys, "English (en)") {
				return `{"translated_text":"My companion right now is that swordsman, Raine."}`
			}
			return `{"translated_text":"「雷恩？我就在這裡。」"}`
		},
	}
	bgComp := &glossarySpyCompleter{
		fn: func(_ int, _ string, _ string) string {
			return `{"skip":true}`
		},
	}
	streamer := &recordingStreamer{
		reply: `"Raine? I am right here."`,
	}
	d := director.NewSceneDirector(repo, mem, mem, streamer, 2, nil)
	d.SetCompleter(bgComp)
	d.SetTranslator(director.NewLLMTranslator(transComp, nil))
	d.RegisterConnectionLocale(ctx, "tavern-1", "client-1", "zh-TW")

	// Player addresses "雷恩" in zh-TW (same characters as rain homophone, matching npc-knight)
	msgs, err := d.HandleUserMessageWithLocale(
		ctx,
		"tavern-1",
		"player-sub-1",
		"無名旅人",
		charID,
		nil,
		"目前我的同伴是那位劍士，雷恩。",
		"zh-TW",
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	if len(msgs) == 0 {
		t.Fatalf("expected NPC reply messages")
	}

	// 1. Outbound translation (zh-TW -> en) must receive spoiler-free glossary containing Raine & Harbor Tavern,
	//    and MUST NOT leak undisclosed player name "Arthur".
	calls1 := transComp.snapshotCalls()
	if len(calls1) == 0 {
		t.Fatalf("expected translator calls")
	}
	outboundSys := calls1[0].sys
	if !strings.Contains(outboundSys, "Wandering Blade · Raine") || !strings.Contains(outboundSys, `"Raine"`) {
		t.Fatalf("expected outbound translator glossary to lock Wandering Blade · Raine / Raine, got:\n%s", outboundSys)
	}
	if !strings.Contains(outboundSys, "PROPER NOUN & NAME RULE") {
		t.Fatalf("expected proper noun rule in outbound translator prompt")
	}
	if strings.Contains(outboundSys, "Arthur") {
		t.Fatalf("SECURITY VIOLATION: undisclosed player name Arthur leaked into translator glossary:\n%s", outboundSys)
	}

	// 2. NPC LLM prompt must use CanonicalName ("Wandering Blade · Raine") instead of Chinese name
	if len(streamer.prompts) == 0 {
		t.Fatalf("expected streamer prompt")
	}
	npcPrompt := streamer.prompts[0]
	if !strings.Contains(npcPrompt, "Wandering Blade · Raine") {
		t.Fatalf("expected NPC system prompt to use CanonicalName 'Wandering Blade · Raine', got:\n%s", npcPrompt)
	}
	if strings.Contains(npcPrompt, "Arthur") {
		t.Fatalf("SECURITY VIOLATION: undisclosed player name Arthur leaked into NPC prompt:\n%s", npcPrompt)
	}

	// 3. Now disclose "Arthur" to npc-knight in npc_character_knowledge -> glossary MAY include "Arthur"
	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID:           "01JFKNOWGLOSSARY0000001",
		WorldID:      domain.DefaultWorldID,
		NPCID:        "npc-knight",
		TargetCharID: charID,
		FactCategory: "identity",
		FactContent:  "Told in person that his name is Arthur",
		SourceType:   "self_disclosed",
	})
	transComp.reset()
	_, err = d.HandleUserMessageWithLocale(
		ctx,
		"tavern-1",
		"player-sub-1",
		"無名旅人",
		charID,
		nil,
		"雷恩，別忘了我叫 Arthur。",
		"zh-TW",
	)
	if err != nil {
		t.Fatalf("second HandleUserMessageWithLocale failed: %v", err)
	}
	calls2 := transComp.snapshotCalls()
	if len(calls2) == 0 || !strings.Contains(calls2[0].sys, "Arthur") {
		t.Fatalf("expected disclosed name Arthur to be included in glossary after npc_character_knowledge record")
	}
}

func TestAddressingAndSceneTransitionMatchEnglishCanonicalAndLocalizedNames(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	streamer := &recordingStreamer{}
	d := director.NewSceneDirector(repo, mem, mem, streamer, 2, nil)

	// Player addresses "Raine" in English directly -> must route specifically to npc-knight (1 turn)
	msgs, err := d.HandleUserMessageWithLocale(
		ctx,
		"tavern-1",
		"player-sub-2",
		"Nameless Traveler",
		"",
		nil,
		"Raine, are you ready to depart?",
		"en",
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	var npcMsgs []domain.Message
	for _, m := range msgs {
		if m.SenderType == domain.SenderNPC {
			npcMsgs = append(npcMsgs, m)
		}
	}
	if len(npcMsgs) != 1 || npcMsgs[0].SenderID != "npc-knight" {
		t.Fatalf("expected English name 'Raine' to route directly to npc-knight, got %+v", msgs)
	}

	// Dynamic NPC spawn populates CanonicalName & Translations
	wp := domain.DefaultMedievalWorldPack()
	rc := d.GetOrDefaultRoom("tavern-2")
	delta := &director.SceneTransitionDelta{
		IsTransition: true,
		Location:     "港邊酒館",
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:          "美麗的精靈",
				CanonicalName: "Beautiful Elf",
				Race:          "精靈",
				RPGClass:      "旅人",
			},
		},
	}
	_, spawned, _ := director.ApplySceneTransitionToRoomWithWorld(&rc, delta, "我看見一位美麗的精靈", 0, wp.CalendarByID("orion"), false, &wp)
	if len(spawned) != 1 {
		t.Fatalf("expected 1 spawned NPC, got %d", len(spawned))
	}
	if spawned[0].CanonicalName != "Beautiful Elf" || spawned[0].Translations["en"] != "Beautiful Elf" {
		t.Fatalf("expected spawned NPC to preserve CanonicalName and en translation, got %+v", spawned[0])
	}
}
