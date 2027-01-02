package director_test

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestShouldEvaluateSceneTransitionAndSpeculativeFiltering(t *testing.T) {
	skipCases := []string{
		"",
		"你好",
		"老闆娘，來杯麥酒！",
		"聽說森林常起霧",
		"明天我們去森林好嗎？",
		"如果明天去森林的話，要帶雨具嗎？",
		"要是能去王都魔法塔就好了",
	}
	for _, msg := range skipCases {
		if director.ShouldEvaluateSceneTransition(msg, false) {
			t.Errorf("expected ShouldEvaluateSceneTransition(%q) = false", msg)
		}
	}

	keepCases := []string{
		"我們大家起身離開酒館，冒著細雨走進迷霧森林",
		"走吧，我們推開酒館大門走進雨夜的森林",
		"大家在營火旁聊到深夜了",
		"我到了新農場，注意到有幾位年輕的農夫",
	}
	for _, msg := range keepCases {
		if !director.ShouldEvaluateSceneTransition(msg, false) {
			t.Errorf("expected ShouldEvaluateSceneTransition(%q) = true", msg)
		}
	}
}

func TestDetectSceneTransitionHeuristicAndMobility(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)
	rc := d.GetOrDefaultRoom("tavern-1")
	for i := range rc.NPCs {
		if rc.NPCs[i].ID == "npc-knight" {
			rc.NPCs[i].Mobility = domain.NPCMobilityCompanion
		}
	}

	// Hearsay must NOT transition
	hearsay := director.DetectSceneTransitionHeuristic("聽說森林常起霧", rc)
	if hearsay.IsTransition {
		t.Fatalf("expected hearsay not to transition, got %+v", hearsay)
	}

	// Proposal question must NOT transition
	proposal := director.DetectSceneTransitionHeuristic("明天我們去森林好嗎？", rc)
	if proposal.IsTransition {
		t.Fatalf("expected proposal not to transition, got %+v", proposal)
	}

	// Settled action -> 迷霧森林 + 細雨綿綿
	delta := director.DetectSceneTransitionHeuristic("我們大家起身離開酒館，冒著細雨走進迷霧森林", rc)
	if !delta.IsTransition || delta.Location != "迷霧森林" || delta.Weather != "細雨綿綿" {
		t.Fatalf("unexpected transition delta: %+v", delta)
	}

	cal := domain.DefaultCalendars()["orion"]
	sceneChanged, _, npcChanged := director.ApplySceneTransitionToRoom(&rc, delta, "我們大家起身離開酒館，冒著細雨走進迷霧森林", rc.Scene.StarTimestamp, cal, true)
	if !sceneChanged || !npcChanged {
		t.Fatalf("expected both sceneChanged and npcChanged")
	}
	if rc.Scene.Location != "迷霧森林" || rc.Scene.Weather != "細雨綿綿" {
		t.Fatalf("unexpected room scene: %+v", rc.Scene)
	}
	if len(rc.LocationHistory) != 2 || rc.LocationHistory[0] != "港邊酒館" || rc.LocationHistory[1] != "迷霧森林" {
		t.Fatalf("unexpected location history: %+v", rc.LocationHistory)
	}

	// Anchored innkeeper stays behind; companion knight follows
	active := rc.ActiveNPCs()
	if len(active) != 1 || active[0].ID != "npc-knight" {
		t.Fatalf("expected only companion npc-knight active in forest, got %+v", active)
	}

	// Returning to 港邊酒館 brings anchored innkeeper back into the active scene
	backDelta := &director.SceneTransitionDelta{
		IsTransition: true,
		Location:     "港邊酒館",
		Reason:       "返回港邊酒館",
	}
	director.ApplySceneTransitionToRoom(&rc, backDelta, "我們回到港邊酒館", rc.Scene.StarTimestamp, cal, true)
	activeBack := rc.ActiveNPCs()
	if len(activeBack) != 2 {
		t.Fatalf("expected both innkeeper and knight active upon returning to tavern, got %+v", activeBack)
	}
}

func TestDynamicNPCSpawningGuardrailsAndEngagement(t *testing.T) {
	rc := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風"},
		NPCs: []domain.NPC{
			{
				ID:           "npc-knight",
				Name:         "流浪劍士・雷恩",
				Mobility:     domain.NPCMobilityCompanion,
				HomeLocation: "港邊酒館",
				IsActive:     true,
				IsEngaged:    true,
			},
		},
	}

	delta := &director.SceneTransitionDelta{
		IsTransition: true,
		Location:     "新農場",
		Reason:       "抵達新農場",
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "年輕的農夫",
				Race:              "人類",
				RPGClass:          "農夫",
				AppearanceSummary: "穿著粗布衣的年輕農夫，與幾名同伴在田邊勞作",
				PersonaPrompt:     "勤勞的當地農夫，與幾名同伴一同整地。",
				SpeakingStyle:     "樸實直接",
				LifeGoal:          "守護今年的好收成",
			},
			{
				Name:              "賽博機器人",
				Race:              "機械",
				RPGClass:          "駭客",
				AppearanceSummary: "拿著雷射槍的機器人",
				PersonaPrompt:     "來自未來的外星人",
			},
		},
	}

	cal := domain.DefaultCalendars()["orion"]
	_, spawned, _ := director.ApplySceneTransitionToRoom(&rc, delta, "我到了新農場，注意到有幾位年輕的農夫", 570241110, cal, false)
	if len(spawned) != 1 {
		t.Fatalf("expected 1 valid medieval NPC spawned (out-of-world filtered), got %d", len(spawned))
	}
	if spawned[0].Mobility != domain.NPCMobilityTransient || spawned[0].HomeLocation != "新農場" || !spawned[0].IsActive || spawned[0].IsEngaged {
		t.Fatalf("unexpected spawned NPC state: %+v", spawned[0])
	}

	// Duplicate arrival at 新農場 should not duplicate 年輕的農夫
	_, spawnedAgain, _ := director.ApplySceneTransitionToRoom(&rc, delta, "我又看了一眼農夫", 570241120, cal, false)
	if len(spawnedAgain) != 0 {
		t.Fatalf("expected no duplicate NPC spawned, got %d", len(spawnedAgain))
	}
}

type scriptCompleter struct {
	mu              sync.Mutex
	delay           time.Duration
	resp            string
	err             error
	calls           int
	transitionCalls int
}

func (s *scriptCompleter) Complete(ctx context.Context, sysPrompt, _ string) (string, error) {
	s.mu.Lock()
	s.calls++
	if strings.Contains(sysPrompt, "場景導演") {
		s.transitionCalls++
	}
	s.mu.Unlock()
	if s.delay > 0 {
		select {
		case <-time.After(s.delay):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return s.resp, s.err
}

func (s *scriptCompleter) Calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *scriptCompleter) TransitionCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.transitionCalls
}

type spyNarratorStreamer struct {
	turns []director.TurnSpec
}

func (s *spyNarratorStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, turn director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	s.turns = append(s.turns, turn)
	out := turn.SenderName + "演出"
	_ = onChunk(out)
	return out, nil
}

func TestSceneDirectorCooldownTimeoutAndPassiveNPCNarration(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	streamer := &spyNarratorStreamer{}
	d := director.NewSceneDirector(repo, mem, mem, streamer, 3, nil)
	d.SetTransitionCooldown(1 * time.Minute)
	d.SetTransitionTimeout(80 * time.Millisecond)

	// 1. Timeout should degrade gracefully without blocking normal chat
	slow := &scriptCompleter{delay: 300 * time.Millisecond, resp: `{"is_transition":true,"location":"迷霧森林"}`}
	d.SetCompleter(slow)
	msgs, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我們起身離開酒館走進迷霧森林")
	if err != nil {
		t.Fatalf("expected chat to continue despite transition timeout, got err=%v", err)
	}
	if len(msgs) == 0 {
		t.Fatalf("expected normal NPC responses on timeout fallback")
	}
	if rc := d.GetOrDefaultRoom("tavern-1"); rc.Scene.Location != "港邊酒館" {
		t.Fatalf("expected location unchanged on LLM timeout, got %q", rc.Scene.Location)
	}

	// 2. Successful LLM transition to 新農場 with passive NPC 年輕的農夫
	streamer.turns = nil
	good := &scriptCompleter{
		resp: `{
			"is_transition": true,
			"reason": "前往新農場",
			"location": "新農場",
			"weather": "微風轉涼",
			"atmosphere": "田野開闊",
			"engaged_npc_names": [],
			"spawned_npcs": [{
				"name": "年輕的農夫",
				"race": "人類",
				"rpg_class": "農夫",
				"appearance_summary": "戴著草帽的年輕農夫",
				"persona_prompt": "在田邊忙著翻土的農夫，與同伴一同工作。",
				"speaking_style": "質樸親切",
				"life_goal": "守護今年的好收成",
				"suspicion_level": 35
			}]
		}`,
	}
	d.SetCompleter(good)
	chCool, unsubCool, _ := mem.Subscribe(context.Background(), "tavern-1")
	defer unsubCool()
	msgs, err = d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我們離開酒館來到新農場，注意到有幾位年輕的農夫")
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if cm, ok := confirmCreationPromptsFromStream(t, d, chCool, "tavern-1"); ok {
		msgs = cm
	}
	// Only narrator should speak (both tavern NPCs are anchored; passive 年輕的農夫 must NOT hijack turn!)
	if len(msgs) != 1 || msgs[0].SenderType != domain.SenderNarrator {
		t.Fatalf("expected [narrator], got %+v", msgs)
	}
	if len(streamer.turns[0].PassiveNPCs) != 1 || streamer.turns[0].PassiveNPCs[0].Name != "年輕的農夫" {
		t.Fatalf("expected narrator turn to receive passive 年輕的農夫, got %+v", streamer.turns[0].PassiveNPCs)
	}
	narratorPrompt := director.BuildSystemPrompt(d.GetOrDefaultRoom("tavern-1"), streamer.turns[0], "前往新農場")
	if !strings.Contains(narratorPrompt, "年輕的農夫") || !strings.Contains(narratorPrompt, "不要強行替他們開口講台詞") {
		t.Fatalf("expected narrator prompt to mention passive NPC without speaking for them, got:\n%s", narratorPrompt)
	}

	// 3. Message within cooldown does NOT invoke transition LLM again, but still allows engaging the passive farmer!
	d.WaitBackgroundTasks()
	callsBefore := good.TransitionCalls()
	streamer.turns = nil
	msgs2, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我走過去向農夫問路：請問這裡往森林怎麼走？")
	if err != nil {
		t.Fatalf("engagement message failed: %v", err)
	}
	if good.TransitionCalls() != callsBefore {
		t.Fatalf("expected cooldown to prevent extra transition LLM call (before=%d after=%d)", callsBefore, good.TransitionCalls())
	}
	var farmerSpoke bool
	for _, m := range msgs2 {
		if m.SenderName != nil && *m.SenderName == "年輕的農夫" {
			farmerSpoke = true
		}
	}
	if !farmerSpoke {
		t.Fatalf("expected 年輕的農夫 to reply once player addressed them, got %+v", msgs2)
	}
}

func TestSameLocationDynamicNPCSpawningAndPriorityEngagement(t *testing.T) {
	obs := "我看了看周圍，有一桌有一群矮人在喝酒，角落有一個看似女精靈在用餐。我點了一杯麥酒問道：老闆娘，角落的是精靈吧，有他的資訊嗎？"
	if !director.ShouldEvaluateSceneTransition(obs, false) {
		t.Fatalf("expected ShouldEvaluateSceneTransition(%q) = true", obs)
	}
	approach := "我跟女老闆要一杯熱紅茶去了女精靈。小姐一個人嗎？這杯熱紅茶請你喝"
	if !director.ShouldEvaluateSceneTransition(approach, false) {
		t.Fatalf("expected ShouldEvaluateSceneTransition(%q) = true", approach)
	}

	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	streamer := &spyNarratorStreamer{}
	d := director.NewSceneDirector(repo, mem, mem, streamer, 3, nil)
	d.SetTransitionCooldown(1 * time.Minute)
	d.SetCompleter(&scriptCompleter{
		resp: `{
			"is_transition": false,
			"reason": "旅人留意到角落的精靈與酒桌旁的矮人",
			"location": "",
			"weather": "",
			"time_of_day": "",
			"atmosphere": "",
			"engaged_npc_names": [],
			"spawned_npcs": [
				{
					"name": "角落的女精靈",
					"race": "精靈",
					"rpg_class": "旅人",
					"appearance_summary": "獨自坐在角落用餐的清冷女精靈",
					"persona_prompt": "在酒館角落安靜用餐的女精靈劍士，戒備心較強。",
					"speaking_style": "冷淡簡潔",
					"life_goal": "尋找失落的古代遺跡線索",
					"suspicion_level": 70
				}
			]
		}`,
	})

	chSame, unsubSame, _ := mem.Subscribe(context.Background(), "tavern-1")
	defer unsubSame()
	msgs1, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", obs)
	if err != nil {
		t.Fatalf("first message failed: %v", err)
	}
	if cm, ok := confirmCreationPromptsFromStream(t, d, chSame, "tavern-1"); ok {
		msgs1 = cm
	}
	if len(msgs1) == 0 || msgs1[0].SenderType != domain.SenderNarrator {
		t.Fatalf("expected narrator to mention newly spawned passive NPC, got %+v", msgs1)
	}
	rc := d.GetOrDefaultRoom("tavern-1")
	if len(rc.NPCs) != 3 || rc.NPCs[2].Name != "角落的女精靈" || rc.NPCs[2].IsEngaged {
		t.Fatalf("expected passive 角落的女精靈 spawned in room, got %+v", rc.NPCs)
	}

	// Next turn: player walks up to the female elf and offers tea -> she must be engaged and prioritized first!
	msgs2, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", approach)
	if err != nil {
		t.Fatalf("approach message failed: %v", err)
	}
	if len(msgs2) == 0 || msgs2[0].SenderName == nil || *msgs2[0].SenderName != "角落的女精靈" {
		t.Fatalf("expected 角落的女精靈 to reply first when directly addressed, got %+v", msgs2)
	}
}

func TestGreetingUnspawnedFemaleElfSpawnsOnFallbackAndProperName(t *testing.T) {
	greet := "我對女精靈打聲招呼並等待他的回應"
	if !director.ShouldEvaluateSceneTransition(greet, false) {
		t.Fatalf("expected ShouldEvaluateSceneTransition(%q) = true", greet)
	}

	// Case 1: Transition LLM fails (e.g. 429 rate-limit) -> heuristic fallback still spawns and engages 女精靈
	repo1 := repository.NewMemoryMessageRepository()
	mem1 := repository.NewMemoryCacheAndBroker()
	d1 := director.NewSceneDirector(repo1, mem1, mem1, &spyNarratorStreamer{}, 3, nil)
	d1.SetCompleter(&scriptCompleter{err: context.DeadlineExceeded})

	chG1, unsubG1, _ := mem1.Subscribe(context.Background(), "tavern-1")
	defer unsubG1()
	msgs1, err := d1.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", greet)
	if err != nil {
		t.Fatalf("greeting on transition failure returned error: %v", err)
	}
	if cm, ok := confirmCreationPromptsFromStream(t, d1, chG1, "tavern-1"); ok {
		msgs1 = cm
	}
	rc1 := d1.GetOrDefaultRoom("tavern-1")
	if len(rc1.NPCs) != 3 || rc1.NPCs[2].Name != "女精靈" || !rc1.NPCs[2].IsEngaged {
		t.Fatalf("expected heuristic fallback to spawn engaged 女精靈, got %+v", rc1.NPCs)
	}
	if len(msgs1) < 2 || msgs1[0].SenderType != domain.SenderNarrator || msgs1[1].SenderName == nil || *msgs1[1].SenderName != "女精靈" {
		t.Fatalf("expected narrator then 女精靈 to reply first on fallback spawn, got %+v", msgs1)
	}

	// Case 2: LLM gives a personal name ("艾莉絲") while engaged_npc_names contains "女精靈" -> still engaged and prioritized
	repo2 := repository.NewMemoryMessageRepository()
	mem2 := repository.NewMemoryCacheAndBroker()
	d2 := director.NewSceneDirector(repo2, mem2, mem2, &spyNarratorStreamer{}, 3, nil)
	d2.SetCompleter(&scriptCompleter{
		resp: `{
			"is_transition": false,
			"reason": "旅人向角落的女精靈打招呼",
			"engaged_npc_names": ["女精靈"],
			"spawned_npcs": [{
				"name": "艾莉絲",
				"race": "精靈",
				"rpg_class": "旅人",
				"appearance_summary": "獨自品茶的銀髮女精靈",
				"persona_prompt": "冷靜敏銳的精靈旅人",
				"speaking_style": "簡潔冷淡",
				"life_goal": "尋找古籍",
				"suspicion_level": 60
			}]
		}`,
	})

	chG2, unsubG2, _ := mem2.Subscribe(context.Background(), "tavern-1")
	defer unsubG2()
	msgs2, err := d2.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", greet)
	if err != nil {
		t.Fatalf("greeting with proper-named elf returned error: %v", err)
	}
	if cm, ok := confirmCreationPromptsFromStream(t, d2, chG2, "tavern-1"); ok {
		msgs2 = cm
	}
	rc2 := d2.GetOrDefaultRoom("tavern-1")
	if len(rc2.NPCs) != 3 || rc2.NPCs[2].Name != "艾莉絲" || !rc2.NPCs[2].IsEngaged {
		t.Fatalf("expected 艾莉絲 to be spawned and engaged, got %+v", rc2.NPCs)
	}
	if len(msgs2) < 2 || msgs2[0].SenderType != domain.SenderNarrator || msgs2[1].SenderName == nil || *msgs2[1].SenderName != "艾莉絲" {
		t.Fatalf("expected narrator then 艾莉絲 to reply first, got %+v", msgs2)
	}
}

func TestBOB27_StrictIndoorOutdoorLocationIsolation(t *testing.T) {
	if director.LocationsMatch("港邊酒館", "港邊酒館門口") {
		t.Fatalf("expected indoor tavern NOT to match tavern entrance")
	}
	if director.LocationsMatch("港邊酒館門口（港邊酒館）", "港邊酒館") {
		t.Fatalf("expected parenthetical entrance NOT to match indoor tavern")
	}
	if director.LocationsMatch("港邊酒館", "馬廄") {
		t.Fatalf("expected tavern NOT to match stables")
	}
	if !director.LocationsMatch("港邊酒館", "酒館") || !director.LocationsMatch("港邊酒館", "Harbor Tavern") {
		t.Fatalf("expected canonical tavern aliases to match")
	}

	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)
	rc := d.GetOrDefaultRoom("tavern-1")
	for i := range rc.NPCs {
		if rc.NPCs[i].ID == "npc-knight" {
			rc.NPCs[i].Mobility = domain.NPCMobilityCompanion
		}
	}

	cal := domain.DefaultCalendars()["orion"]
	delta := &director.SceneTransitionDelta{
		IsTransition: true,
		Location:     "港邊酒館門口",
		Reason:       "走出酒館門口",
	}
	director.ApplySceneTransitionToRoom(&rc, delta, "我走到港邊酒館門口", rc.Scene.StarTimestamp, cal, false)

	active := rc.ActiveNPCs()
	if len(active) != 1 || active[0].ID != "npc-knight" {
		t.Fatalf("expected only companion knight outside tavern door (innkeeper stays indoors), got %+v", active)
	}
}

func TestBOB27_CoreferenceReactivationAndNoHeuristicOverride(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetTransitionCooldown(0)

	// Seed existing 美麗的精靈 temporarily departed at 馬廄
	rc := d.GetOrDefaultRoom("tavern-1")
	rc.Scene.Location = "馬廄"
	rc.NPCs = append(rc.NPCs, domain.NPC{
		ID:                "npc-dyn-elf",
		WorldID:           domain.DefaultWorldID,
		Name:              "美麗的精靈",
		Race:              "精靈",
		EntityKind:        domain.NPCEntityKindSentient,
		CanSpeak:          domain.BoolPtr(true),
		Mobility:          domain.NPCMobilityTransient,
		ActiveTimeSlots:   []string{"清晨", "正午", "黃昏", "深夜"},
		HomeLocation:      "馬廄",
		Location:          "馬廄",
		AppearanceSummary: "銀白長髮、著綠色皮甲的精靈",
		IsDynamic:         true,
		IsActive:          false,
	})
	d.SetRoomContext(rc)

	// 1. Offline heuristic must NOT spawn "精靈依然在門口等" as an NPC name
	h := director.DetectSceneTransitionHeuristic("我直接離開往酒館的門口走。我看到精靈依然在門口等。", rc)
	for _, sp := range h.SpawnedNPCs {
		if strings.Contains(sp.Name, "依然") || strings.Contains(sp.Name, "門口等") {
			t.Fatalf("heuristic must not treat narrative status clause as NPC name, got %q", sp.Name)
		}
	}
	if h.Location != "港邊酒館門口" {
		t.Fatalf("expected heuristic movement to 港邊酒館門口, got %q", h.Location)
	}

	// 2. When LLM returns reactivated_npc_ids and spawned_npcs: [], director MUST NOT override with heuristic
	d.SetCompleter(&scriptCompleter{
		resp: `{
			"is_transition": true,
			"reason": "走向酒館門口與精靈會合",
			"location": "港邊酒館門口",
			"reactivated_npc_ids": ["npc-dyn-elf"],
			"engaged_npc_names": ["美麗的精靈"],
			"responding_npc_names": ["美麗的精靈"],
			"spawned_npcs": []
		}`,
	})

	chCoref, unsubCoref, _ := mem.Subscribe(context.Background(), "tavern-1")
	defer unsubCoref()
	_, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我直接離開往酒館的門口走。我看到精靈依然在門口等。我開口道：抱歉，我睡過頭了。")
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	confirmCreationPromptsFromStream(t, d, chCoref, "tavern-1")

	after := d.GetOrDefaultRoom("tavern-1")
	if len(after.NPCs) != 3 {
		t.Fatalf("expected no duplicate elf spawned (total 3 NPCs), got %d: %+v", len(after.NPCs), after.NPCs)
	}
	var foundElf *domain.NPC
	for i := range after.NPCs {
		if after.NPCs[i].ID == "npc-dyn-elf" {
			foundElf = &after.NPCs[i]
		}
	}
	if foundElf == nil || !foundElf.IsActive || foundElf.Location != "港邊酒館門口" {
		t.Fatalf("expected 美麗的精靈 reactivated at 港邊酒館門口, got %+v", foundElf)
	}
}

func TestBOB27_CreatureNonSpeakingIsolationAndAnimalAvatar(t *testing.T) {
	rc := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館門口", Weather: "晴朗微風", TimeOfDay: "清晨"},
	}
	delta := &director.SceneTransitionDelta{
		IsTransition: false,
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "小白狗",
				Race:              "人類", // even if an LLM mistakenly passes 人類, creature inference fixes it to 狗!
				EntityKind:        "creature",
				CanSpeak:          domain.BoolPtr(false),
				AppearanceSummary: "一隻毛色純白的小型犬，正低頭聞著氣味",
			},
		},
	}
	cal := domain.DefaultCalendars()["orion"]
	_, spawned, _ := director.ApplySceneTransitionToRoom(&rc, delta, "門口的地上有一隻小白狗", 570241110, cal, false)
	if len(spawned) != 1 {
		t.Fatalf("expected 1 creature spawned, got %d", len(spawned))
	}
	dog := spawned[0]
	if dog.EffectiveEntityKind() != domain.NPCEntityKindCreature || dog.CanSpeakDialogue() {
		t.Fatalf("expected creature with can_speak=false, got kind=%q canSpeak=%v", dog.EffectiveEntityKind(), dog.CanSpeakDialogue())
	}
	if dog.Race != "狗" {
		t.Fatalf("expected creature race '狗' (never '人類'), got %q", dog.Race)
	}
	if dog.NaturalLifespanYears < 12 || dog.NaturalLifespanYears > 18 || dog.AgeAtSpawn < 1 || dog.AgeAtSpawn >= dog.NaturalLifespanYears {
		t.Fatalf("expected realistic dog lifespan/age, got age=%d lifespan=%d", dog.AgeAtSpawn, dog.NaturalLifespanYears)
	}

	// Animal visual prompt must NOT use human upper body portrait
	wp := domain.DefaultMedievalWorldPack()
	seedPrompt := director.BuildDefaultAppearanceSeedPromptWithWorld(dog, &wp)
	finalPrompt := director.BuildAvatarVisualPromptWithWorld(seedPrompt, "", &wp)
	if !strings.Contains(strings.ToLower(finalPrompt), "dog") || strings.Contains(strings.ToLower(finalPrompt), "upper body portrait") {
		t.Fatalf("expected realistic animal photography prompt without upper body portrait, got %q", finalPrompt)
	}

	// Choreography validator must reject dialogue/interrupt for creatures and allow action_only
	badPlan := &director.ChoreographyPlan{
		IntentType: director.IntentChat,
		RoundMode:  director.RoundModeNPCBeats,
		Beats: []director.BeatPlan{
			{BeatType: director.BeatTypeDialogue, SpeakerID: dog.ID, SpeakerName: dog.Name},
		},
	}
	if err := director.ValidateChoreographyPlan(badPlan, rc.ActiveNPCs()); err == nil {
		t.Fatalf("expected ValidateChoreographyPlan to reject dialogue beat for non-speaking creature")
	}

	goodPlan := &director.ChoreographyPlan{
		IntentType: director.IntentChat,
		RoundMode:  director.RoundModeNPCBeats,
		Beats: []director.BeatPlan{
			{BeatType: director.BeatTypeActionOnly, SpeakerID: dog.ID, SpeakerName: dog.Name},
		},
	}
	if err := director.ValidateChoreographyPlan(goodPlan, rc.ActiveNPCs()); err != nil {
		t.Fatalf("expected ValidateChoreographyPlan to accept action_only beat for creature, got %v", err)
	}
}

func TestBOB27_TransientNPCRotationAndTimelineIsolation(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	day1Evening := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	day3Morning := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 0}

	baseNPCs := []domain.NPC{
		{
			ID:           "npc-innkeeper",
			Name:         "老闆娘・艾琳",
			Mobility:     domain.NPCMobilityAnchored,
			HomeLocation: "港邊酒館",
			Location:     "港邊酒館",
			IsActive:     true,
		},
		{
			ID:           "npc-knight",
			Name:         "流浪劍士・雷恩",
			Mobility:     domain.NPCMobilityCompanion,
			HomeLocation: "港邊酒館",
			Location:     "港邊酒館",
			IsActive:     true,
		},
		{
			ID:                       "npc-dyn-dwarf",
			Name:                     "矮人酒客",
			Race:                     "矮人",
			Mobility:                 domain.NPCMobilityTransient,
			ActiveTimeSlots:          []string{"黃昏", "深夜"},
			ActiveUntilStarTimestamp: day1Evening.ToTimestamp() + 18*60,
			HomeLocation:             "港邊酒館",
			Location:                 "港邊酒館",
			IsDynamic:                true,
			DiscoveredStarTimestamp:  day1Evening.ToTimestamp(),
			IsActive:                 true,
		},
	}

	// BOB-47: Character A staying in the same scene on Day 3 Morning does NOT silently evaporate transient NPC by timer alone.
	rcA := domain.RoomContext{
		RoomID: "tavern-1",
		Scene: domain.SceneSnapshot{
			Location:      "港邊酒館",
			TimeOfDay:     "清晨",
			StarTime:      &day3Morning,
			StarTimestamp: day3Morning.ToTimestamp(),
		},
		NPCs: append([]domain.NPC(nil), baseNPCs...),
	}
	director.ApplyNPCScheduleAndLocationFilter(&rcA, day3Morning.ToTimestamp(), "清晨", nil, &wp)
	activeA := rcA.ActiveNPCs()
	if len(activeA) != 3 {
		t.Fatalf("expected all 3 NPCs to remain present while staying in same scene (no timer evaporation), got %d: %+v", len(activeA), activeA)
	}
	// Contextual routine departure triggers cleanly when time_of_day shifts outside transient's active_time_slots
	departed := director.ApplyContextualRoutineDepartures(&rcA, day3Morning.ToTimestamp(), nil, nil)
	if len(departed) != 1 || departed[0].ID != "npc-dyn-dwarf" {
		t.Fatalf("expected contextual routine departure for npc-dyn-dwarf at 清晨, got %+v", departed)
	}
	if len(rcA.ActiveNPCs()) != 2 {
		t.Fatalf("expected 2 active NPCs (innkeeper + companion) after contextual routine departure, got %d", len(rcA.ActiveNPCs()))
	}

	// Character B still at Day 1 Evening (18:30, 黃昏) -> transient tavern drinker remains present!
	rcB := domain.RoomContext{
		RoomID: "tavern-1",
		Scene: domain.SceneSnapshot{
			Location:      "港邊酒館",
			TimeOfDay:     "黃昏",
			StarTime:      &day1Evening,
			StarTimestamp: day1Evening.ToTimestamp(),
		},
		NPCs: append([]domain.NPC(nil), baseNPCs...),
	}
	director.ApplyNPCScheduleAndLocationFilter(&rcB, day1Evening.ToTimestamp(), "黃昏", nil, &wp)
	activeB := rcB.ActiveNPCs()
	if len(activeB) != 3 {
		t.Fatalf("expected all 3 NPCs active for Day 1 evening timeline, got %d: %+v", len(activeB), activeB)
	}
}
