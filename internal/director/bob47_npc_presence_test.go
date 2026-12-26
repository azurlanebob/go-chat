package director_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

type spyPromptStreamer struct {
	mu      sync.Mutex
	prompts []string
}

func (s *spyPromptStreamer) StreamTurn(_ context.Context, room domain.RoomContext, _ []domain.Message, turn director.TurnSpec, reason string, onChunk func(string) error) (string, error) {
	prompt := director.BuildSystemPrompt(room, turn, reason)
	s.mu.Lock()
	s.prompts = append(s.prompts, prompt)
	s.mu.Unlock()
	out := fmt.Sprintf("*%s nods briefly.*", turn.SenderName)
	if turn.SenderType == domain.SenderNarrator {
		out = "The mist shifts quietly along the forest edge."
	}
	_ = onChunk(out)
	return out, nil
}

func TestBOB47_TransientDoesNotEvaporateInSameSceneOver28Days(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	day1 := domain.StarTime{Year: 1101, Month: 1, Day: 30, Hour: 15, Minute: 0}
	day28 := domain.StarTime{Year: 1101, Month: 2, Day: 28, Hour: 15, Minute: 0}

	rc := domain.RoomContext{
		RoomID: "room-forest",
		Scene: domain.SceneSnapshot{
			Location:      "黑暗森林・幽暗林緣",
			TimeOfDay:     "下午",
			StarTime:      &day28,
			StarTimestamp: day28.ToTimestamp(),
		},
		NPCs: []domain.NPC{
			{
				ID:                       "npc-raha",
				Name:                     "拉哈",
				CanonicalName:            "Raha",
				Mobility:                 domain.NPCMobilityCompanion,
				Location:                 "黑暗森林・幽暗林緣",
				IsActive:                 true,
				IsEngaged:                true,
				DiscoveredStarTimestamp:  day1.ToTimestamp(),
			},
			{
				ID:                       "npc-dyn-girl",
				Name:                     "呼救女子",
				CanonicalName:            "Girl Crying for Help",
				Mobility:                 domain.NPCMobilityTransient,
				ActiveTimeSlots:          []string{"下午"},
				ActiveUntilStarTimestamp: day1.ToTimestamp() + 18*60,
				HomeLocation:             "黑暗森林・幽暗林緣",
				Location:                 "黑暗森林・幽暗林緣",
				IsDynamic:                true,
				IsActive:                 true,
				IsEngaged:                true,
				DiscoveredStarTimestamp:  day1.ToTimestamp(),
			},
		},
	}

	director.ApplyNPCScheduleAndLocationFilter(&rc, day28.ToTimestamp(), "深夜", nil, &wp)
	active := rc.ActiveNPCs()
	if len(active) != 2 {
		t.Fatalf("expected both Raha and transient girl to stay active in same scene after 28 days, got %d", len(active))
	}
}

func TestBOB47_CompanionUpgradeOnMoveAndCrossSceneDepartureIsolation(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	cal := domain.DefaultCalendars()["orion"]
	day1 := domain.StarTime{Year: 1101, Month: 1, Day: 30, Hour: 15, Minute: 0}

	sysPrompt, _ := director.BuildSceneTransitionPromptsWithWorld(domain.RoomContext{
		RoomID: "room-forest",
		Scene:  domain.SceneSnapshot{Location: "黑暗森林"},
	}, nil, "帶著拉哈和小女孩一起走", &wp)
	if !strings.Contains(sysPrompt, "companion_npc_ids") || !strings.Contains(sysPrompt, "departed_destinations") {
		t.Fatalf("expected scene transition prompt to document companion_npc_ids and departed_destinations")
	}

	parsed, err := director.ParseSceneTransitionDelta(`{
		"is_transition": true,
		"location": "港邊酒館",
		"companion_npc_ids": [" npc-dyn-girl "],
		"departed_npc_ids": [" npc-merchant "],
		"departed_destinations": {"npc-merchant": " 鐵匠鋪 "}
	}`)
	if err != nil {
		t.Fatalf("ParseSceneTransitionDelta failed: %v", err)
	}
	if len(parsed.CompanionNPCIDs) != 1 || parsed.CompanionNPCIDs[0] != "npc-dyn-girl" {
		t.Fatalf("unexpected companion_npc_ids: %+v", parsed.CompanionNPCIDs)
	}
	if parsed.DepartedDestinations["npc-merchant"] != "鐵匠鋪" {
		t.Fatalf("unexpected departed_destinations: %+v", parsed.DepartedDestinations)
	}

	rc := domain.RoomContext{
		RoomID: "room-forest",
		Scene: domain.SceneSnapshot{
			Location:      "黑暗森林",
			TimeOfDay:     "黃昏",
			StarTime:      &day1,
			StarTimestamp: day1.ToTimestamp(),
		},
		NPCs: []domain.NPC{
			{
				ID:                "npc-dyn-girl",
				Name:              "呼救女子",
				AppearanceSummary: "衣衫微破的瘦弱小女孩",
				Mobility:          domain.NPCMobilityTransient,
				Location:          "黑暗森林",
				IsActive:          true,
				IsEngaged:         true,
				IsDynamic:         true,
			},
			{
				ID:        "npc-merchant",
				Name:      "行商・加雷斯",
				Mobility:  domain.NPCMobilityTransient,
				Location:  "黑暗森林",
				IsActive:  true,
				IsEngaged: false,
				IsDynamic: true,
			},
			{
				ID:        "npc-bystander",
				Name:      "林間樵夫",
				Mobility:  domain.NPCMobilityTransient,
				Location:  "黑暗森林",
				IsActive:  true,
				IsEngaged: false,
				IsDynamic: true,
			},
		},
	}

	// Heuristic detects companion upgrade for 小女孩 before move
	h := director.DetectSceneTransitionHeuristicWithWorld("我牽起小女孩的手，帶著小女孩一起前往港邊酒館", rc, &wp)
	if len(h.CompanionNPCIDs) != 1 || h.CompanionNPCIDs[0] != "npc-dyn-girl" {
		t.Fatalf("expected heuristic to recruit npc-dyn-girl as companion, got %+v", h.CompanionNPCIDs)
	}
	director.ApplySceneTransitionToRoomWithWorld(&rc, h, "我牽起小女孩的手，帶著小女孩一起前往港邊酒館", day1.ToTimestamp(), cal, false, &wp)
	if rc.NPCs[0].EffectiveMobility() != domain.NPCMobilityCompanion || !rc.NPCs[0].IsPresentInScene() || rc.Scene.Location != "港邊酒館" {
		t.Fatalf("expected upgraded companion girl to move with player to 港邊酒館, got npc=%+v loc=%q", rc.NPCs[0], rc.Scene.Location)
	}
	if rc.NPCs[2].IsPresentInScene() {
		t.Fatalf("expected non-companion bystander to stay behind in 黑暗森林")
	}

	// Test cross-scene mover vs in-scene departure projection
	rcForest := domain.RoomContext{
		RoomID: "room-forest",
		Scene:  domain.SceneSnapshot{Location: "黑暗森林", StarTimestamp: day1.ToTimestamp()},
		NPCs: []domain.NPC{
			{ID: "npc-stayed", Name: "守林人", Mobility: domain.NPCMobilityAnchored, Location: "黑暗森林", IsActive: true, IsEngaged: true},
			{ID: "npc-left-here", Name: "灰袍旅人", Mobility: domain.NPCMobilityTransient, Location: "黑暗森林", IsActive: false, DepartedFromLocation: "黑暗森林", DepartedStarTimestamp: day1.ToTimestamp()},
			{ID: "npc-moved-away", Name: "行商・加雷斯", Mobility: domain.NPCMobilityTransient, Location: "鐵匠鋪", IsActive: false, DepartedToLocation: "鐵匠鋪", DepartedStarTimestamp: day1.ToTimestamp()},
		},
	}
	sidebar := director.ProjectSidebarNPCList(rcForest, nil, domain.DefaultFocusNPCsCap)
	if len(sidebar) != 2 {
		t.Fatalf("expected 2 NPCs in sidebar (1 focus + 1 in-scene departed, excluding cross-scene mover), got %d: %+v", len(sidebar), sidebar)
	}
	if sidebar[0].ID != "npc-stayed" || sidebar[0].SceneTier != domain.NPCSceneTierFocus {
		t.Fatalf("expected npc-stayed in focus, got %+v", sidebar[0])
	}
	if sidebar[1].ID != "npc-left-here" || sidebar[1].SceneTier != domain.NPCSceneTierDeparted {
		t.Fatalf("expected npc-left-here in departed, got %+v", sidebar[1])
	}
}

func TestBOB47_FiveRoundNeglectExcludesNarratorAndInjectsAntiGhostConstraint(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	streamer := &spyPromptStreamer{}
	d := director.NewSceneDirector(repo, mem, mem, streamer, 3, nil)

	day1 := domain.StarTime{Year: 1101, Month: 1, Day: 30, Hour: 15, Minute: 0}
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:                   "char-via",
		WorldID:              domain.DefaultWorldID,
		StartingLocation:     "黑暗森林",
		Name:                 "維亞",
		StartingStarTime:     &day1,
		CurrentStarTime:      &day1,
		CurrentStarTimestamp: day1.ToTimestamp(),
	})

	d.SetRoomContext(domain.RoomContext{
		RoomID:      "room-neglect",
		CharacterID: "char-via",
		WorldID:     domain.DefaultWorldID,
		Scene: domain.SceneSnapshot{
			WorldID:       domain.DefaultWorldID,
			Location:      "黑暗森林",
			Weather:       "陰雲密佈",
			TimeOfDay:     "下午",
			StarTime:      &day1,
			StarTimestamp: day1.ToTimestamp(),
		},
		NPCs: []domain.NPC{
			{
				ID:            "npc-raha",
				WorldID:       domain.DefaultWorldID,
				CanonicalName: "Raha",
				Name:          "拉哈",
				Mobility:      domain.NPCMobilityCompanion,
				Location:      "黑暗森林",
				IsActive:      true,
				IsEngaged:     true,
			},
			{
				ID:            "npc-passerby",
				WorldID:       domain.DefaultWorldID,
				CanonicalName: "Quiet Woodsman",
				Name:          "沉默樵夫",
				Mobility:      domain.NPCMobilityTransient,
				Location:      "黑暗森林",
				IsActive:      true,
				IsEngaged:     false,
				IsDynamic:     true,
			},
		},
	})

	// 5 pure /narrator rounds must NOT trigger neglect departure
	for i := 0; i < 5; i++ {
		_, err := d.HandleUserMessageWithComposite(context.Background(), "room-neglect", "u1", "維亞", "char-via", nil, "/narrator 林間起了一陣微風。", "zh-TW", nil, nil, false)
		if err != nil {
			t.Fatalf("narrator round %d failed: %v", i+1, err)
		}
	}
	rcAfterNarrator := d.GetOrDefaultRoomForWorldAndCharacter("room-neglect", domain.DefaultWorldID, "char-via")
	if len(rcAfterNarrator.ActiveNPCs()) != 2 {
		t.Fatalf("expected transient NPC to remain present after 5 pure narrator rounds, got %d", len(rcAfterNarrator.ActiveNPCs()))
	}

	// 4 interactive rounds talking ONLY to Raha -> still present
	for i := 0; i < 4; i++ {
		_, err := d.HandleUserMessageWithComposite(context.Background(), "room-neglect", "u1", "維亞", "char-via", nil, "拉哈，前面霧氣變濃了嗎？", "zh-TW", nil, nil, false)
		if err != nil {
			t.Fatalf("interactive round %d failed: %v", i+1, err)
		}
	}
	rcAfter4 := d.GetOrDefaultRoomForWorldAndCharacter("room-neglect", domain.DefaultWorldID, "char-via")
	if len(rcAfter4.ActiveNPCs()) != 2 {
		t.Fatalf("expected transient NPC to still be present after 4 neglected rounds, got %d", len(rcAfter4.ActiveNPCs()))
	}

	// 5th consecutive interactive round ignoring Quiet Woodsman -> departs WITH narrator explanation
	streamer.prompts = nil
	msgs5, err := d.HandleUserMessageWithComposite(context.Background(), "room-neglect", "u1", "維亞", "char-via", nil, "拉哈，我們再看看地圖吧。", "zh-TW", nil, nil, false)
	if err != nil {
		t.Fatalf("5th neglect round failed: %v", err)
	}
	if len(msgs5) == 0 || msgs5[0].SenderType != domain.SenderNarrator {
		t.Fatalf("expected mandatory narrator beat explaining departure on 5th neglect round, got %+v", msgs5)
	}
	rcAfter5 := d.GetOrDefaultRoomForWorldAndCharacter("room-neglect", domain.DefaultWorldID, "char-via")
	if len(rcAfter5.ActiveNPCs()) != 1 || rcAfter5.ActiveNPCs()[0].ID != "npc-raha" {
		t.Fatalf("expected only npc-raha active after 5th neglect round, got %+v", rcAfter5.ActiveNPCs())
	}
	sidebarAfter5 := d.ProjectSidebarNPCs(context.Background(), rcAfter5, rcAfter5.Scene.StarTimestamp)
	if len(sidebarAfter5) != 2 || sidebarAfter5[1].SceneTier != domain.NPCSceneTierDeparted {
		t.Fatalf("expected departed Woodsman in sidebar departed tier, got %+v", sidebarAfter5)
	}

	// Next round talking to Raha MUST inject anti-ghost constraint for Quiet Woodsman
	streamer.prompts = nil
	_, err = d.HandleUserMessageWithComposite(context.Background(), "room-neglect", "u1", "維亞", "char-via", nil, "拉哈，剛才那位樵夫還在嗎？", "zh-TW", nil, nil, false)
	if err != nil {
		t.Fatalf("follow-up round failed: %v", err)
	}
	if len(streamer.prompts) == 0 || !strings.Contains(streamer.prompts[0], "[Not Present / Departed Characters") || !strings.Contains(streamer.prompts[0], "Quiet Woodsman") {
		t.Fatalf("expected anti-ghost prompt constraint for Quiet Woodsman, got:\n%v", streamer.prompts)
	}
}

func TestBOB47_ThreeTierFocusNearbyCapAndEngagePullToFocus(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)

	var npcs []domain.NPC
	for i := 1; i <= 2; i++ {
		npcs = append(npcs, domain.NPC{
			ID:       fmt.Sprintf("npc-comp-%d", i),
			Name:     fmt.Sprintf("隨行者%d", i),
			Mobility: domain.NPCMobilityCompanion,
			Location: "王都廣場",
			IsActive: true,
		})
	}
	for i := 1; i <= 8; i++ {
		npcs = append(npcs, domain.NPC{
			ID:        fmt.Sprintf("npc-crowd-%d", i),
			Name:      fmt.Sprintf("廣場路人%d", i),
			Mobility:  domain.NPCMobilityTransient,
			Location:  "王都廣場",
			IsActive:  true,
			IsEngaged: i <= 4,
		})
	}

	rc := domain.RoomContext{
		RoomID: "room-plaza",
		Scene:  domain.SceneSnapshot{Location: "王都廣場"},
		NPCs:   npcs,
	}
	d.SetRoomContext(rc)

	sidebar := director.ProjectSidebarNPCList(rc, nil, domain.DefaultFocusNPCsCap)
	var focusCount, nearbyCount int
	for _, n := range sidebar {
		switch n.SceneTier {
		case domain.NPCSceneTierFocus:
			focusCount++
		case domain.NPCSceneTierNearby:
			nearbyCount++
		}
	}
	if focusCount != 6 || nearbyCount != 4 {
		t.Fatalf("expected 6 focus + 4 nearby NPCs, got focus=%d nearby=%d", focusCount, nearbyCount)
	}

	// Pulling a nearby NPC to Focus via EngageNPC moves them into Focus immediately
	if ok := d.EngageNPC(context.Background(), "room-plaza", "npc-crowd-8", ""); !ok {
		t.Fatalf("expected EngageNPC to succeed for nearby npc-crowd-8")
	}
	updated := d.GetOrDefaultRoom("room-plaza")
	updatedSidebar := director.ProjectSidebarNPCList(updated, nil, domain.DefaultFocusNPCsCap)
	var foundInFocus bool
	for _, n := range updatedSidebar {
		if n.ID == "npc-crowd-8" && n.SceneTier == domain.NPCSceneTierFocus {
			foundInFocus = true
			break
		}
	}
	if !foundInFocus {
		t.Fatalf("expected npc-crowd-8 to be promoted to focus after EngageNPC")
	}
}
