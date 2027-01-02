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

type dualTrackCompleterStreamer struct {
	mu                sync.Mutex
	layer3Calls       []string
	settlementCalls   int
	streamCalls       int
	layer3RespQueue   []string
	transitionResp    string
}

func (m *dualTrackCompleterStreamer) Complete(_ context.Context, sysPrompt, userPrompt string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	switch {
	case strings.Contains(sysPrompt, "Layer 3 Multi-Character Scene Performer"):
		idx := len(m.layer3Calls)
		m.layer3Calls = append(m.layer3Calls, sysPrompt+"\n---\n"+userPrompt)
		if idx < len(m.layer3RespQueue) {
			return m.layer3RespQueue[idx], nil
		}
		return `{"beats":[]}`, nil
	case strings.Contains(sysPrompt, "mind & relationship tracker"):
		m.settlementCalls++
		return `{"internal_thought":"redundant"}`, nil
	case strings.Contains(sysPrompt, "場景導演"):
		if m.transitionResp != "" {
			return m.transitionResp, nil
		}
		return `{"is_transition":false,"reason":"","engaged_npc_names":[],"responding_npc_names":[],"spawned_npcs":[]}`, nil
	default:
		return `{"skip":true}`, nil
	}
}

func (m *dualTrackCompleterStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, turn director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	m.mu.Lock()
	m.streamCalls++
	m.mu.Unlock()
	reply := "*" + turn.SenderName + " watches quietly.*"
	_ = onChunk(reply)
	return reply, nil
}

func TestBOB42_OneOnOneStructuredJSONDualTrackAndCreatureIsolation(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()

	charID := "01JCHARBOB42CREATURE00001"
	st := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charID, WorldID: domain.DefaultWorldID, Name: "無名旅人",
		CurrentStarTime: &st, CurrentStarTimestamp: st.ToTimestamp(),
	})

	llm := &dualTrackCompleterStreamer{
		layer3RespQueue: []string{
			// Turn 1: Sentient NPC 1-on-1 (innkeeper) -> separated JSON without second settlement call
			`{"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","action":"wipes an oak mug calmly","dialogue":"Warm stew is still simmering by the hearth.","internal_thought":"He looks travel-worn, possibly carrying northern news.","affinity_delta":5,"acquaintance_status":"acquainted","impression_tags":["weary"]}]}`,
			// Turn 2: Creature (小白狗) 1-on-1 -> LLM mistakenly slips in first-person "my"/"I" + inner guess, backend must sanitize to third-person sensory only and keep instinct private!
			`{"beats":[{"beat_type":"action_only","speaker_id":"npc-dog-white","action":"my ears perk up and I let out a low, wary bark while tucking my tail low, unsure whether you are a threat or food.","dialogue":"汪汪","internal_thought":"guarded of unfamiliar scent; seeks food"}]}`,
			// Turn 3: Second interaction with 小白狗 -> prompt MUST feed back both outward expression and private animal instinct
			`{"beats":[{"beat_type":"action_only","speaker_id":"npc-dog-white","action":"sniffs the air cautiously with stiff hackles and keeps its eyes fixed on the traveler's boots.","dialogue":null,"internal_thought":"still wary of sudden movement"}]}`,
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, llm, 3, nil)
	d.SetCompleter(llm)

	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", domain.DefaultWorldID, charID)
	rc.NPCs = append(rc.NPCs, domain.NPC{
		ID:              "npc-dog-white",
		WorldID:         domain.DefaultWorldID,
		CanonicalName:   "White Puppy",
		Name:            "小白狗",
		Race:            "狗",
		EntityKind:      domain.NPCEntityKindCreature,
		CanSpeak:        domain.BoolPtr(false),
		OutwardDemeanor: "毛髮易豎、低沉吠聲、夾尾直視陌生人",
		InnerMotivation: "guarded of unfamiliar scent; seeks food",
		Mobility:        domain.NPCMobilityTransient,
		HomeLocation:    "港邊酒館",
		Location:        "港邊酒館",
		IsActive:        true,
		IsEngaged:       true,
	})
	d.SetRoomContext(rc)

	// 1. Sentient 1-on-1 turn uses structured JSON separation (0 StreamTurn calls, 0 secondary settlement LLM calls)
	msgs1, err := d.HandleUserMessageWithCharacter(ctx, "tavern-1", "u1", "無名旅人", charID, nil, "老闆娘，還有熱湯嗎？")
	if err != nil {
		t.Fatalf("sentient 1-on-1 failed: %v", err)
	}
	d.WaitBackgroundTasks()
	if len(msgs1) != 2 ||
		msgs1[0].BeatType != string(director.BeatTypeActionOnly) || msgs1[0].EntryType != domain.EntryTypeAction || msgs1[0].Content != "wipes an oak mug calmly" ||
		msgs1[1].BeatType != string(director.BeatTypeDialogue) || msgs1[1].EntryType != domain.EntryTypeDialogue || !strings.Contains(msgs1[1].Content, "Warm stew is still simmering") {
		t.Fatalf("expected split action_only + dialogue for innkeeper without asterisks, got %+v", msgs1)
	}
	if strings.Contains(msgs1[0].Content, "*") || strings.Contains(msgs1[1].Content, "*") {
		t.Fatalf("expected no wrapping asterisks in split messages, got %+v", msgs1)
	}
	if strings.Contains(msgs1[0].Content, "northern news") {
		t.Fatalf("internal_thought leaked into public message: %q", msgs1[0].Content)
	}
	if llm.streamCalls != 0 || llm.settlementCalls != 0 {
		t.Fatalf("expected 1-on-1 structured JSON to avoid StreamTurn (%d) and secondary settlement (%d)", llm.streamCalls, llm.settlementCalls)
	}
	relInn, _ := repo.GetRelationship(ctx, domain.DefaultWorldID, "npc-innkeeper", charID)
	if relInn == nil || len(relInn.RecentThoughts) != 1 || !strings.Contains(relInn.RecentThoughts[0], "northern news") || !strings.Contains(relInn.RecentThoughts[0], "Warm stew") {
		t.Fatalf("expected dual-track outward + internal_thought stored in backend relationship memory, got %+v", relInn)
	}

	// 2. Creature 1-on-1 turn enforces third-person sensory output, strips dialogue/first-person/inner guess, and retains private instinct
	msgs2, err := d.HandleUserMessageWithCharacter(ctx, "tavern-1", "u1", "無名旅人", charID, nil, "我蹲下來看向小白狗。")
	if err != nil {
		t.Fatalf("creature 1-on-1 round 1 failed: %v", err)
	}
	d.WaitBackgroundTasks()
	if len(msgs2) != 1 || msgs2[0].BeatType != string(director.BeatTypeActionOnly) {
		t.Fatalf("expected single action_only beat for creature, got %+v", msgs2)
	}
	out2 := msgs2[0].Content
	if strings.Contains(out2, "汪汪") || strings.Contains(strings.ToLower(out2), "my ") || strings.Contains(out2, " I ") || strings.Contains(strings.ToLower(out2), "unsure whether") {
		t.Fatalf("creature output leaked speech, first-person pronoun, or inner guessing: %q", out2)
	}
	if strings.Contains(out2, "seeks food") {
		t.Fatalf("creature private instinct leaked into public message: %q", out2)
	}
	relDog, _ := repo.GetRelationship(ctx, domain.DefaultWorldID, "npc-dog-white", charID)
	if relDog == nil || len(relDog.RecentThoughts) != 1 || !strings.Contains(relDog.RecentThoughts[0], "guarded of unfamiliar scent") {
		t.Fatalf("expected creature backend instinct memory saved in recent_thoughts, got %+v", relDog)
	}

	// Prompt sent for creature must NOT include human speaking_style / life_goal / surface mask
	dogPrompt := llm.layer3Calls[1]
	if !strings.Contains(dogPrompt, "Outward sensory demeanor") || !strings.Contains(dogPrompt, "Hidden animal instinct drive") {
		t.Fatalf("expected creature outward_demeanor and inner_motivation in prompt:\n%s", dogPrompt)
	}
	if strings.Contains(dogPrompt, "Surface mask") || strings.Contains(dogPrompt, "style=") {
		t.Fatalf("creature prompt must isolate human speaking_style and surface mask:\n%s", dogPrompt)
	}

	// 3. Next round with creature feeds back BOTH prior outward behavior and private instinct
	_, err = d.HandleUserMessageWithCharacter(ctx, "tavern-1", "u1", "無名旅人", charID, nil, "我把小白狗抱起來。")
	if err != nil {
		t.Fatalf("creature 1-on-1 round 2 failed: %v", err)
	}
	d.WaitBackgroundTasks()
	dogPrompt2 := llm.layer3Calls[2]
	if !strings.Contains(dogPrompt2, "[Outward:") || !strings.Contains(dogPrompt2, "guarded of unfamiliar scent") {
		t.Fatalf("expected dual-track outward + private instinct fed back to AI context on next round:\n%s", dogPrompt2)
	}
}

func TestBOB42_CoopCreatureCoWrittenForcedActionOnly(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()

	charID := "01JCHARBOB42COOP000000001"
	st := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 8, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charID, WorldID: domain.DefaultWorldID, Name: "無名旅人",
		CurrentStarTime: &st, CurrentStarTimestamp: st.ToTimestamp(),
	})

	d := director.NewSceneDirector(repo, mem, mem, &dualTrackCompleterStreamer{}, 3, nil)
	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", domain.DefaultWorldID, charID)
	rc.NPCs = append(rc.NPCs, domain.NPC{
		ID:         "npc-dog-white",
		WorldID:    domain.DefaultWorldID,
		Name:       "小白狗",
		Race:       "狗",
		EntityKind: domain.NPCEntityKindCreature,
		CanSpeak:   domain.BoolPtr(false),
		Mobility:   domain.NPCMobilityTransient,
		Location:   "港邊酒館",
		IsActive:   true,
		IsEngaged:  true,
	})
	d.SetRoomContext(rc)

	// Player co-writes for 小白狗 even using spoken-style text without asterisks -> backend forces action_only
	_, err := d.HandleUserMessageWithComposite(
		ctx, "tavern-1", "u1", "無名旅人", charID, nil,
		"@小白狗：「低沉地吠了兩聲，尾巴夾緊貼著後腿。」\n/silent", "zh-TW", nil, nil, false,
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithComposite failed: %v", err)
	}

	msgs, err := repo.FetchCursorPageForCharacter(ctx, "tavern-1", charID, "", 10, st.ToTimestamp())
	if err != nil || len(msgs) != 1 {
		t.Fatalf("expected 1 persisted co-op creature message, got %+v err=%v", msgs, err)
	}
	if msgs[0].EntryType != domain.EntryTypeAction || msgs[0].BeatType != domain.BeatActionOnly {
		t.Fatalf("expected co-written creature message forced to action/action_only, got entry=%q beat=%q", msgs[0].EntryType, msgs[0].BeatType)
	}
	eff := msgs[0].EffectiveText()
	if strings.Contains(eff, "*") || strings.ContainsAny(eff, "「」\"'") {
		t.Fatalf("expected co-written creature action stripped of asterisks and quotes, got %q", eff)
	}
	if eff != "低沉地吠了兩聲，尾巴夾緊貼著後腿。" {
		t.Fatalf("unexpected co-written creature action text: %q", eff)
	}
}

func TestBOB42_NonHumanoidSentientSpiritNotDowngradedAndNoHumanoidVisualBias(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	rc := domain.RoomContext{
		RoomID: "forest-1",
		Scene:  domain.SceneSnapshot{Location: "迷霧森林", Weather: "微風轉涼", TimeOfDay: "清晨"},
	}

	delta := &director.SceneTransitionDelta{
		IsTransition: false,
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "翠風之狼・席爾",
				CanonicalName:     "Wind Spirit Wolf · Syl",
				Race:              "風精靈",
				EntityKind:        domain.NPCEntityKindSentient,
				CanSpeak:          domain.BoolPtr(true),
				RPGClass:          "風之精靈",
				AppearanceSummary: "一頭通體銀白、周身環繞青色微風的巨狼形態風精靈，聲音清澈如女子低語",
				PersonaPrompt:     "守護古老林地的風精靈，以巨狼之姿現身並能口吐人言。",
				SpeakingStyle:     "空靈悠遠",
				OutwardDemeanor:   "琥珀雙瞳微光流轉，說話時周身微風捲起落葉",
				InnerMotivation:   "試探闖入聖林的旅人是否懷有惡意",
				LifeGoal:          "守護迷霧森林的風脈平衡",
			},
		},
	}

	cal := domain.DefaultCalendars()["orion"]
	_, spawned, _ := director.ApplySceneTransitionToRoomWithWorld(&rc, delta, "林間走出一頭會說話的狼形風精靈", 570241110, cal, false, &wp)
	if len(spawned) != 1 {
		t.Fatalf("expected 1 spawned wind spirit wolf, got %d", len(spawned))
	}
	spirit := spawned[0]
	if spirit.EffectiveEntityKind() != domain.NPCEntityKindSentient || !spirit.CanSpeakDialogue() {
		t.Fatalf("expected sentient + speaking wind spirit wolf NOT downgraded to mute creature, got kind=%q canSpeak=%v", spirit.EffectiveEntityKind(), spirit.CanSpeakDialogue())
	}
	if spirit.Race != "風精靈" {
		t.Fatalf("expected race '風精靈' preserved (not overwritten to 野獸), got %q", spirit.Race)
	}
	if spirit.OutwardDemeanor == "" || spirit.InnerMotivation == "" {
		t.Fatalf("expected outward_demeanor and inner_motivation populated, got outward=%q inner=%q", spirit.OutwardDemeanor, spirit.InnerMotivation)
	}

	// Visual prompt for non-humanoid sentient spirit must NOT inject "humanoid", "woman", "upper body portrait", or clothing!
	seedPrompt := director.BuildDefaultAppearanceSeedPromptWithWorld(spirit, &wp)
	fullPrompt := director.BuildAvatarVisualPromptWithWorld(seedPrompt, "", &wp)
	lowerFull := strings.ToLower(fullPrompt)
	for _, forbidden := range []string{"humanoid", "woman", "upper body portrait", "practical traveler attire", "fabric and leather textures"} {
		if strings.Contains(lowerFull, forbidden) {
			t.Fatalf("non-humanoid sentient spirit prompt injected humanoid/clothing bias %q: %s", forbidden, fullPrompt)
		}
	}
	if !strings.Contains(lowerFull, "wolf") {
		t.Fatalf("expected wolf spirit form in visual prompt, got %s", fullPrompt)
	}
}
