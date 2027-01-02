package director_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func confirmCreationPromptsFromStream(
	t *testing.T,
	d *director.SceneDirector,
	events <-chan domain.WSEvent,
	roomID string,
) ([]domain.Message, bool) {
	t.Helper()
	var conf *domain.CreationPromptConfirmation
	deadline := time.After(500 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-events:
			if ev.Type == "creation.prompt_required" && ev.CreationConfirmation != nil {
				cp := *ev.CreationConfirmation
				conf = &cp
				break drain
			}
		case <-deadline:
			break drain
		}
	}
	if conf == nil {
		return nil, false
	}

	res := domain.CreationPromptResolution{
		PendingID:   conf.PendingID,
		CharacterID: conf.CharacterID,
	}
	if conf.SceneDraft != nil {
		res.SceneAction = &domain.SceneCreationAction{
			DraftID:         conf.SceneDraft.DraftID,
			Action:          "create_default",
			MoveImmediately: domain.BoolPtr(true),
		}
	}
	for _, nd := range conf.NPCDrafts {
		res.NPCActions = append(res.NPCActions, domain.NPCCreationAction{
			DraftID:                   nd.DraftID,
			Action:                    "create",
			EntityKind:                nd.EntityKind,
			Race:                      nd.Race,
			Gender:                    nd.Gender,
			BodyType:                  nd.BodyType,
			SizeTier:                  nd.SizeTier,
			Name:                      nd.Name,
			KnownByPlayer:             domain.BoolPtr(nd.KnownByPlayer),
			Mobility:                  nd.Mobility,
			InitialAcquaintanceStatus: nd.InitialAcquaintanceStatus,
			Description:               nd.Description,
			JoinFocus:                 domain.BoolPtr(nd.JoinFocus),
		})
	}
	msgs, err := d.ResolveCreationPrompt(context.Background(), roomID, res)
	if err != nil {
		t.Fatalf("ResolveCreationPrompt failed: %v", err)
	}
	return msgs, true
}

func TestBOB59_ChatNeverAutoSpawnsAndPromptsStepOrderNPCThenScene(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetTransitionCooldown(0)

	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 10, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-b59-1",
		WorldID:              domain.DefaultWorldID,
		Name:                 "羅蘭",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: startTime.ToTimestamp(),
	})

	d.SetCompleter(&scriptCompleter{
		resp: `{
			"is_transition": true,
			"reason": "走入星光廣場看見銀髮精靈",
			"location": "星光廣場",
			"engaged_npc_names": ["銀髮精靈女俠"],
			"responding_npc_names": ["銀髮精靈女俠"],
			"spawned_npcs": [{
				"name": "銀髮精靈女俠",
				"race": "精靈",
				"gender": "female",
				"appearance_summary": "身披月白斗篷的銀髮精靈"
			}]
		}`,
	})

	ch, unsub, err := mem.Subscribe(ctx, "tavern-1")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer unsub()

	msgs, err := d.HandleUserMessage(director.WithUserSub(ctx, "user-creator-1"), "tavern-1", "u1", "旅人", "我們走到星光廣場，迎面遇見一位銀髮精靈女俠。")
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if len(msgs) != 0 {
		t.Fatalf("expected paused turn with 0 AI messages before confirmation, got %d", len(msgs))
	}

	// Verify ZERO silent spawn happened
	rcBefore := d.GetOrDefaultRoom("tavern-1")
	if rcBefore.Scene.Location != "港邊酒館" {
		t.Fatalf("expected scene to remain 港邊酒館 until confirmed, got %q", rcBefore.Scene.Location)
	}
	for _, n := range rcBefore.NPCs {
		if strings.Contains(n.Name, "銀髮精靈") {
			t.Fatalf("expected zero silent NPC auto-spawn, found %+v", n)
		}
	}

	var conf *domain.CreationPromptConfirmation
	timeout := time.After(400 * time.Millisecond)
loop:
	for {
		select {
		case ev := <-ch:
			if ev.Type == "creation.prompt_required" && ev.CreationConfirmation != nil {
				cp := *ev.CreationConfirmation
				conf = &cp
				break loop
			}
		case <-timeout:
			break loop
		}
	}
	if conf == nil {
		t.Fatalf("expected creation.prompt_required WSEvent")
	}
	if len(conf.Steps) != 2 || conf.Steps[0] != "npc" || conf.Steps[1] != "scene" {
		t.Fatalf("expected step sequence ['npc','scene'] (NPC first, Scene second), got %v", conf.Steps)
	}
	if len(conf.NPCDrafts) != 1 || conf.SceneDraft == nil {
		t.Fatalf("expected both NPC draft and Scene draft, got npc=%d scene=%v", len(conf.NPCDrafts), conf.SceneDraft)
	}

	// Resolve Step 1 NPC + Step 2 Scene -> scene must be resolved FIRST so NPC binds to 星光廣場!
	msgsAfter, err := d.ResolveCreationPrompt(director.WithUserSub(ctx, "user-creator-1"), "tavern-1", domain.CreationPromptResolution{
		PendingID:   conf.PendingID,
		CharacterID: conf.CharacterID,
		NPCActions: []domain.NPCCreationAction{
			{
				DraftID:       conf.NPCDrafts[0].DraftID,
				Action:        "create",
				Race:          "精靈",
				Gender:        "女",
				Name:          "希爾瓦娜",
				KnownByPlayer: domain.BoolPtr(false),
				Description:   "身披月白斗篷的銀髮精靈",
			},
		},
		SceneAction: &domain.SceneCreationAction{
			DraftID:         conf.SceneDraft.DraftID,
			Action:          "create",
			LocationName:    "星光廣場",
			ScaleTier:       "outpost_park",
			MoveImmediately: domain.BoolPtr(true),
		},
	})
	if err != nil {
		t.Fatalf("ResolveCreationPrompt failed: %v", err)
	}
	if len(msgsAfter) == 0 {
		t.Fatalf("expected narrator/NPC replies after resolving creation prompt")
	}

	rcAfter := d.GetOrDefaultRoom("tavern-1")
	if rcAfter.Scene.Location != "星光廣場" {
		t.Fatalf("expected scene moved to confirmed 星光廣場, got %q", rcAfter.Scene.Location)
	}
	var spawned *domain.NPC
	for i := range rcAfter.NPCs {
		if rcAfter.NPCs[i].IsDynamic && rcAfter.NPCs[i].Race == "精靈" {
			spawned = &rcAfter.NPCs[i]
		}
	}
	if spawned == nil {
		t.Fatalf("expected confirmed NPC in room, got %+v", rcAfter.NPCs)
	}
	if spawned.HomeLocation != "星光廣場" && spawned.Location != "星光廣場" {
		t.Fatalf("expected newly created NPC landed in confirmed destination scene 星光廣場, got home=%q loc=%q", spawned.HomeLocation, spawned.Location)
	}

	// Because KnownByPlayer was false, unknown viewer sees appearance callout, not true name 希爾瓦娜
	proj := d.ProjectSidebarNPCs(ctx, rcAfter, rcAfter.Scene.StarTimestamp)
	for _, p := range proj {
		if p.ID == spawned.ID && p.Name == "希爾瓦娜" {
			t.Fatalf("expected true name 希爾瓦娜 hidden when known_by_player=false, got sidebar name %q", p.Name)
		}
	}

	// Creator vs non-creator edit enforcement & race/gender lock
	if _, err := d.EditCreatorNPC(ctx, director.EditCreatorNPCRequest{
		WorldID:           domain.DefaultWorldID,
		NPCID:             spawned.ID,
		UserSub:           "other-player-sub",
		AppearanceSummary: "改成矮人鬍鬚",
	}); err == nil {
		t.Fatalf("expected non-creator edit to fail with forbidden")
	}
	if _, err := d.EditCreatorNPC(ctx, director.EditCreatorNPCRequest{
		WorldID: domain.DefaultWorldID,
		NPCID:   spawned.ID,
		UserSub: "user-creator-1",
		Race:    "矮人",
	}); err == nil {
		t.Fatalf("expected race edit to be locked and fail")
	}
	updatedDetail, err := d.EditCreatorNPC(ctx, director.EditCreatorNPCRequest{
		WorldID:           domain.DefaultWorldID,
		NPCID:             spawned.ID,
		UserSub:           "user-creator-1",
		AppearanceSummary: "改披星辰藍斗篷的銀髮精靈",
		OutwardDemeanor:   "沉靜凝望夜空",
	})
	if err != nil {
		t.Fatalf("creator edit failed: %v", err)
	}
	if !updatedDetail.CanEdit || !updatedDetail.RaceLocked || !updatedDetail.GenderLocked {
		t.Fatalf("expected CanEdit=true & RaceLocked/GenderLocked=true, got %+v", updatedDetail)
	}
}

func TestBOB59_DuplicateTrueNameRejectedAndKnownByPlayerViewerIsolation(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)

	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 10, Minute: 0}
	for _, cid := range []string{"char-a", "char-b"} {
		_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
			ID:                   cid,
			WorldID:              domain.DefaultWorldID,
			Name:                 cid,
			StartingLocation:     "港邊酒館",
			StartingStarTime:     &startTime,
			CurrentStarTime:      &startTime,
			CurrentStarTimestamp: startTime.ToTimestamp(),
		})
	}

	created, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:           domain.DefaultWorldID,
		RoomID:            "tavern-1",
		CharacterID:       "char-a",
		UserSub:           "sub-a",
		EntityKind:        domain.NPCEntityKindSentient,
		Race:              "人類",
		Gender:            "男",
		Name:              "卡恩・維拉",
		AppearanceCallout: "左眉帶疤的灰衣劍士",
		KnownByPlayer:     true,
		Description:       "身材修長、左眉帶著舊疤的旅人",
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC failed: %v", err)
	}
	if created.Name != "卡恩・維拉" || !created.KnownByViewer {
		t.Fatalf("expected creator char-a to know 卡恩・維拉 immediately, got name=%q known=%v", created.Name, created.KnownByViewer)
	}

	// Stranger char-b MUST NOT see 卡恩・維拉; must only see appearance callout!
	strangerView, err := d.GetNPCDetailForViewer(ctx, domain.DefaultWorldID, created.ID, "char-b", "sub-b", startTime.ToTimestamp(), "zh-TW")
	if err != nil {
		t.Fatalf("GetNPCDetailForViewer failed: %v", err)
	}
	if strangerView.KnownByViewer || strangerView.DisplayName == "卡恩・維拉" {
		t.Fatalf("expected stranger char-b NOT to know true name, got known=%v display=%q", strangerView.KnownByViewer, strangerView.DisplayName)
	}
	if strangerView.CanEdit {
		t.Fatalf("expected non-creator sub-b CanEdit=false")
	}

	// Full-world true name uniqueness: creating a 2nd NPC with 卡恩・維拉 must fail!
	if _, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        "tavern-1",
		CharacterID:   "char-b",
		UserSub:       "sub-b",
		Race:          "人類",
		Gender:        "男",
		Name:          "卡恩・維拉",
		KnownByPlayer: true,
		Description:   "冒名頂替者",
	}); err == nil {
		t.Fatalf("expected full-world duplicate true name to fail")
	}
}

func TestBOB59_MacroRegionFootprint6kmAndLandmarkFusion(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)

	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 10, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-macro",
		WorldID:              domain.DefaultWorldID,
		Name:                 "探索者",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: startTime.ToTimestamp(),
	})

	loc1, macro, err := d.CreateConfirmedLocation(ctx, director.ManualSceneCreationRequest{
		WorldID:         domain.DefaultWorldID,
		RoomID:          "tavern-1",
		CharacterID:     "char-macro",
		UserSub:         "sub-macro",
		LocationName:    "幽霧森林",
		ScaleTier:       "macro_domain",
		MacroTerrain:    domain.MacroTerrainForest,
		Description:     "終年被白霧籠罩的古林",
		MoveImmediately: domain.BoolPtr(true),
		StarTimestamp:   startTime.ToTimestamp(),
	})
	if err != nil {
		t.Fatalf("CreateConfirmedLocation macro failed: %v", err)
	}
	if macro == nil || (macro.MaxX-macro.MinX) != domain.DefaultMacroFootprintMeters || (macro.MaxY-macro.MinY) != domain.DefaultMacroFootprintMeters {
		t.Fatalf("expected 6kmx6km (6000m) macro footprint, got %+v", macro)
	}
	if loc1 == nil || !macro.Contains2D(loc1.CenterX, loc1.CenterY) {
		t.Fatalf("expected first outskirts sector placed inside macro footprint, loc=%+v macro=%+v", loc1, macro)
	}

	// Next, while standing in macro outskirts, create "森林裡的小湖" -> should fuse into 「...・林間小湖」 inside the same macro region!
	loc2, _, err := d.CreateConfirmedLocation(ctx, director.ManualSceneCreationRequest{
		WorldID:         domain.DefaultWorldID,
		RoomID:          "tavern-1",
		CharacterID:     "char-macro",
		UserSub:         "sub-macro",
		LocationName:    "小湖",
		ScaleTier:       "outpost_park",
		Description:     "藏在林間的小湖",
		MoveImmediately: domain.BoolPtr(true),
		StarTimestamp:   startTime.ToTimestamp() + 5,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedLocation lake fusion failed: %v", err)
	}
	if !strings.Contains(loc2.Name, "林間小湖") || !macro.Contains2D(loc2.CenterX, loc2.CenterY) {
		t.Fatalf("expected fused landmark name containing 林間小湖 inside macro domain, got %q (%d,%d)", loc2.Name, loc2.CenterX, loc2.CenterY)
	}

	regions := d.ListMacroRegionsForMap(ctx, domain.DefaultWorldID, startTime.ToTimestamp()+10)
	if len(regions) == 0 {
		t.Fatalf("expected macro regions returned for map overlay")
	}
}

func TestBOB59_MultilingualDetailAndSizeTierNormalization(t *testing.T) {
	if got := domain.NormalizeSizeTier("gargantuan"); got != domain.SizeTierColossal {
		t.Fatalf("expected gargantuan alias to normalize to %q, got %q", domain.SizeTierColossal, got)
	}
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 10, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-ja-1",
		WorldID:              domain.DefaultWorldID,
		Name:                 "レン",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: startTime.ToTimestamp(),
	})
	npc, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:                   domain.DefaultWorldID,
		RoomID:                    "tavern-1",
		CharacterID:               "char-ja-1",
		UserSub:                   "sub-ja",
		Race:                      "人類",
		Gender:                    "female",
		InitialAcquaintanceStatus: domain.AcquaintanceHostile,
		KnownByPlayer:             false,
		Description:               "港の市場に立つ女性",
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC failed: %v", err)
	}
	jaView, err := d.GetNPCDetailForViewer(ctx, domain.DefaultWorldID, npc.ID, "char-ja-1", "sub-ja", startTime.ToTimestamp(), "ja")
	if err != nil || jaView == nil {
		t.Fatalf("GetNPCDetailForViewer failed: %v", err)
	}
	if jaView.RelationshipLabel != "敵対" {
		t.Fatalf("expected Japanese relationship label 敵対, got %q", jaView.RelationshipLabel)
	}
}

func TestBOB59_DuplicateCalloutNumberingAndSpeakerResolution(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 10, Minute: 0}
	ts := startTime.ToTimestamp()

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-dup-1",
		WorldID:              domain.DefaultWorldID,
		Name:                 "旅人",
		StartingLocation:     "港邊市集",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: ts,
	})

	rc := d.GetOrDefaultRoomForWorldAndCharacter("market-1", domain.DefaultWorldID, "char-dup-1")
	rc.Scene.Location = "港邊市集"
	rc.Scene.StarTime = &startTime
	rc.Scene.StarTimestamp = ts
	rc.NPCs = []domain.NPC{
		{
			ID:                      "npc-dup-a",
			WorldID:                 domain.DefaultWorldID,
			Name:                    "港邊市集的女子",
			CanonicalName:           "Woman at Harbor Market",
			Race:                    "人類",
			Gender:                  "女",
			AppearanceSummary:       "穿著深藍圍裙的捲髮女子",
			IsDynamic:               true,
			IsActive:                true,
			IsEngaged:               true,
			DiscoveredStarTimestamp: ts - 30,
		},
		{
			ID:                      "npc-dup-b",
			WorldID:                 domain.DefaultWorldID,
			Name:                    "港邊市集的女子",
			CanonicalName:           "Woman at Harbor Market",
			Race:                    "人類",
			Gender:                  "女",
			AppearanceSummary:       "戴著亞麻頭巾的高挑女子",
			IsDynamic:               true,
			IsActive:                true,
			IsEngaged:               true,
			DiscoveredStarTimestamp: ts - 20,
		},
		{
			ID:                      "npc-dup-c",
			WorldID:                 domain.DefaultWorldID,
			Name:                    "港邊市集的女子",
			CanonicalName:           "Woman at Harbor Market",
			Race:                    "人類",
			Gender:                  "女",
			AppearanceSummary:       "抱著陶罐的銀髮女子",
			IsDynamic:               true,
			IsActive:                true,
			IsEngaged:               true,
			DiscoveredStarTimestamp: ts - 10,
		},
		{
			ID:                      "npc-solo-man",
			WorldID:                 domain.DefaultWorldID,
			Name:                    "港邊市集的男子",
			CanonicalName:           "Man at Harbor Market",
			Race:                    "人類",
			Gender:                  "男",
			AppearanceSummary:       "搬運木箱的男子",
			IsDynamic:               true,
			IsActive:                true,
			IsEngaged:               true,
			DiscoveredStarTimestamp: ts - 5,
		},
	}

	sidebar := d.ProjectSidebarNPCs(ctx, rc, ts)
	gotNames := map[string]string{}
	for _, n := range sidebar {
		gotNames[n.ID] = n.Name
	}
	if gotNames["npc-dup-a"] != "港邊市集的女子 1" || gotNames["npc-dup-b"] != "港邊市集的女子 2" || gotNames["npc-dup-c"] != "港邊市集的女子 3" {
		t.Fatalf("expected deterministic numbered callouts 1/2/3, got %+v", gotNames)
	}
	if gotNames["npc-solo-man"] != "港邊市集的男子" {
		t.Fatalf("expected singleton NPC name untouched, got %q", gotNames["npc-solo-man"])
	}

	// Verify CreateConfirmedNPC automatically numbers colliding callouts (#2, #3...)
	created1, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        "market-create-1",
		CharacterID:   "char-dup-1",
		UserSub:       "sub-dup",
		Race:          "人類",
		Gender:        "女",
		Description:   "穿著深藍圍裙的捲髮女子",
		Locale:        "zh-TW",
		StarTimestamp: ts + 1,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC #1 failed: %v", err)
	}
	created2, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        "market-create-1",
		CharacterID:   "char-dup-1",
		UserSub:       "sub-dup",
		Race:          "人類",
		Gender:        "女",
		Description:   "戴著亞麻頭巾的高挑女子",
		Locale:        "zh-TW",
		StarTimestamp: ts + 2,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC #2 failed: %v", err)
	}
	if !strings.HasPrefix(created1.Name, "港邊") && !strings.HasPrefix(created1.Name, "穿") {
		if created1.Name == "" {
			t.Fatalf("expected non-empty callout for #1")
		}
	}
	if created2.Name == created1.Name {
		t.Fatalf("expected second NPC with identical callout to be numbered distinctly, both got %q", created2.Name)
	}

	// Verify PreviewNPCCreation also disambiguates against existing world NPCs
	_, _ = d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        "market-create-1",
		CharacterID:   "char-dup-1",
		UserSub:       "sub-dup",
		Race:          "人類",
		Gender:        "女",
		Description:   "港邊市集的女子",
		Locale:        "zh-TW",
		StarTimestamp: ts + 3,
	})
	prevRes, err := d.PreviewNPCCreation(ctx, director.ManualNPCCreationRequest{
		WorldID:     domain.DefaultWorldID,
		RoomID:      "market-1",
		CharacterID: "char-dup-1",
		Race:        "人類",
		Gender:      "女",
		Description: "港邊市集的女子",
		Locale:      "zh-TW",
	})
	if err != nil || !prevRes.Valid {
		t.Fatalf("PreviewNPCCreation failed: %v (%+v)", err, prevRes)
	}
	if prevRes.AppearanceCallout == "港邊市集的女子" {
		t.Fatalf("expected preview callout to disambiguate against existing women in world, got %q", prevRes.AppearanceCallout)
	}
}

func TestBOB59_BindExistingNPCPrioritizesSelectedNPC(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 30}
	ts := startTime.ToTimestamp()

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-bind-1",
		WorldID:              domain.DefaultWorldID,
		Name:                 "無名旅人",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: ts,
	})

	roomID := "market-bind-test"
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetTransitionCooldown(0)

	_, _, err := d.CreateConfirmedLocation(ctx, director.ManualSceneCreationRequest{
		WorldID:         domain.DefaultWorldID,
		RoomID:          roomID,
		CharacterID:     "char-bind-1",
		UserSub:         "sub-bind",
		LocationName:    "港邊市集",
		MoveImmediately: domain.BoolPtr(true),
		StarTimestamp:   ts,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedLocation failed: %v", err)
	}

	manNPC, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        roomID,
		CharacterID:   "char-bind-1",
		UserSub:       "sub-bind",
		Race:          "人類",
		Gender:        "男",
		Description:   "站在魚攤前的男子",
		JoinFocus:     domain.BoolPtr(true),
		Locale:        "zh-TW",
		StarTimestamp: ts - 5,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC man failed: %v", err)
	}
	womanNPC, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        roomID,
		CharacterID:   "char-bind-1",
		UserSub:       "sub-bind",
		Race:          "人類",
		Gender:        "女",
		Description:   "隔壁賣雜貨的女子",
		JoinFocus:     domain.BoolPtr(true),
		Locale:        "zh-TW",
		StarTimestamp: ts - 3,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC woman failed: %v", err)
	}

	// Set thread-safe completer once before turns so both production-style completer and -race stay completely lock-clean.
	d.SetCompleter(&conditionalScriptCompleter{
		matchPrompt: "另一個攤販",
		matchResp:   `{"is_transition":false,"spawned_npcs":[{"name":"另一個女攤販","race":"人類","gender":"女","entity_kind":"sentient","can_speak":true,"appearance_summary":"鄰近攤位的女商販"}]}`,
		defaultResp: `{"is_transition":false}`,
	})

	// Turn 1: talk directly to the man so he is recorded as lastNPCID in room history
	firstMsgs, err := d.HandleUserMessageWithComposite(
		director.WithUserSub(ctx, "sub-bind"),
		roomID, "char-bind-1", "無名旅人", "char-bind-1", nil,
		manNPC.Name+"，這條魚怎麼賣？", "zh-TW", nil, nil, false,
	)
	if err != nil {
		t.Fatalf("Turn 1 failed: %v", err)
	}
	sawMan := false
	for _, m := range firstMsgs {
		if m.SenderType == domain.SenderNPC && m.SenderID == manNPC.ID {
			sawMan = true
		}
	}
	if !sawMan {
		t.Fatalf("expected %s to reply on Turn 1, got %+v", manNPC.ID, firstMsgs)
	}

	// Turn 2: mention an ambiguous new vendor without addressing existing names -> triggers prompt
	events, unsub, err := mem.Subscribe(ctx, roomID)
	if err != nil {
		t.Fatalf("Subscribe failed: %v", err)
	}
	defer unsub()

	msgs, err := d.HandleUserMessageWithComposite(
		director.WithUserSub(ctx, "sub-bind"),
		roomID, "char-bind-1", "無名旅人", "char-bind-1", nil,
		"太貴了，我走向另一個攤販，並問道，妳這邊怎麼賣？", "zh-TW", nil, nil, false,
	)
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if len(msgs) != 0 {
		t.Fatalf("expected pause for creation confirmation prompt, got %d messages", len(msgs))
	}

	var conf *domain.CreationPromptConfirmation
	deadline := time.After(500 * time.Millisecond)
drainPrompt:
	for {
		select {
		case ev := <-events:
			if ev.Type == "creation.prompt_required" && ev.CreationConfirmation != nil {
				cp := *ev.CreationConfirmation
				conf = &cp
				break drainPrompt
			}
		case <-deadline:
			break drainPrompt
		}
	}
	if conf == nil || len(conf.NPCDrafts) == 0 {
		t.Fatalf("expected NPC creation prompt confirmation, got %+v", conf)
	}

	// Player binds the draft to womanNPC -> ONLY womanNPC must respond, NOT manNPC (previous speaker)
	resMsgs, err := d.ResolveCreationPrompt(ctx, roomID, domain.CreationPromptResolution{
		PendingID: conf.PendingID,
		NPCActions: []domain.NPCCreationAction{
			{
				DraftID:       conf.NPCDrafts[0].DraftID,
				Action:        "bind_existing",
				ExistingNPCID: womanNPC.ID,
			},
		},
	})
	if err != nil {
		t.Fatalf("ResolveCreationPrompt bind_existing error: %v", err)
	}
	npcReplyHitWoman := false
	npcReplyHitMan := false
	for _, m := range resMsgs {
		if m.SenderType == domain.SenderNPC {
			if m.SenderID == womanNPC.ID {
				npcReplyHitWoman = true
			}
			if m.SenderID == manNPC.ID {
				npcReplyHitMan = true
			}
		}
	}
	if !npcReplyHitWoman || npcReplyHitMan {
		t.Fatalf("expected bound NPC %s to reply and NOT previous speaker %s, got msgs=%+v", womanNPC.ID, manNPC.ID, resMsgs)
	}
}

type conditionalScriptCompleter struct {
	matchPrompt string
	matchResp   string
	defaultResp string
}

func (c *conditionalScriptCompleter) Complete(_ context.Context, _ string, userPrompt string) (string, error) {
	if c.matchPrompt != "" && strings.Contains(userPrompt, c.matchPrompt) {
		return c.matchResp, nil
	}
	return c.defaultResp, nil
}

func TestBOB59_UnknownNPCTrueNameMaskedInActionAndNarrationButAllowsSelfIntro(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 39}
	ts := startTime.ToTimestamp()

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-secret-1",
		WorldID:              domain.DefaultWorldID,
		Name:                 "無名旅人",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: ts,
	})

	roomID := "market-secret-test"
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetTransitionCooldown(0)

	_, _, err := d.CreateConfirmedLocation(ctx, director.ManualSceneCreationRequest{
		WorldID:         domain.DefaultWorldID,
		RoomID:          roomID,
		CharacterID:     "char-secret-1",
		UserSub:         "sub-secret",
		LocationName:    "港邊市集",
		MoveImmediately: domain.BoolPtr(true),
		StarTimestamp:   ts - 10,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedLocation failed: %v", err)
	}

	ginaNPC, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        roomID,
		CharacterID:   "char-secret-1",
		UserSub:       "sub-secret",
		Name:          "吉娜",
		KnownByPlayer: false,
		Race:          "人類",
		Gender:        "女",
		Description:   "港邊市集的女子，站在海風吹拂的魚攤旁",
		JoinFocus:     domain.BoolPtr(true),
		Locale:        "zh-TW",
		StarTimestamp: ts - 5,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC Gina failed: %v", err)
	}
	bystanderNPC, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:       domain.DefaultWorldID,
		RoomID:        roomID,
		CharacterID:   "char-secret-1",
		UserSub:       "sub-secret",
		Race:          "人類",
		Gender:        "男",
		Description:   "搬運木箱的港邊男子",
		JoinFocus:     domain.BoolPtr(true),
		Locale:        "zh-TW",
		StarTimestamp: ts - 4,
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC bystander failed: %v", err)
	}

	// Simulate Layer 3 choreographer leaking hidden name "吉娜" into narrator, NPC's action,
	// and another NPC's dialogue, while Gina herself speaks "我叫吉娜" in dialogue.
	// Passing "各位" + responding_npc_names ensures planned beats cover narrator + ginaNPC + bystanderNPC.
	layer3Resp := `{"beats":[` +
		`{"beat_type":"dialogue","speaker_id":"` + ginaNPC.ID + `","action":"吉娜用手指輕彈魚尾，眼神帶著些許挑逗意味地望向無名旅人","dialogue":"你若喜歡，我可以便宜點賣給你，我叫吉娜。","internal_thought":"測試內心戲"},` +
		`{"beat_type":"dialogue","speaker_id":"` + bystanderNPC.ID + `","action":"搬運木箱時看了吉娜一眼","dialogue":"那邊的吉娜今天賣得特別起勁呢。","internal_thought":""}` +
		`]}`
	d.SetCompleter(&roleScriptCompleter{
		layer3Resp:     layer3Resp,
		transitionResp: `{"is_transition":false,"reason":"","engaged_npc_names":[],"responding_npc_names":["` + ginaNPC.Name + `","` + bystanderNPC.Name + `"],"spawned_npcs":[]}`,
		decisionResp:   `{"is_transition":false,"need_dialogue":true,"has_new_npc":false,"has_new_scene":false,"reason":"對話"}`,
	})

	msgs, err := d.HandleUserMessageWithComposite(
		director.WithUserSub(ctx, "sub-secret"),
		roomID, "char-secret-1", "無名旅人", "char-secret-1", nil,
		"各位早安，請問這魚怎麼賣？", "zh-TW", nil, nil, false,
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithComposite failed: %v", err)
	}

	var sawAction, sawSelfIntroDialogue, sawBystanderAction, sawBystanderDialogue bool
	for _, m := range msgs {
		txt := m.EffectiveText()
		switch {
		case m.SenderID == ginaNPC.ID && m.EntryType == domain.EntryTypeAction:
			sawAction = true
			if strings.Contains(txt, "吉娜") {
				t.Fatalf("NPC action bar leaked hidden true name 吉娜: %q", txt)
			}
			if !strings.Contains(txt, ginaNPC.Name) {
				t.Fatalf("expected NPC action bar to use callout %q, got %q", ginaNPC.Name, txt)
			}
		case m.SenderID == ginaNPC.ID && m.EntryType == domain.EntryTypeDialogue:
			sawSelfIntroDialogue = true
			if !strings.Contains(txt, "我叫吉娜") {
				t.Fatalf("expected Gina's own self-introduction in dialogue to remain intact, got %q", txt)
			}
		case m.SenderID == bystanderNPC.ID && m.EntryType == domain.EntryTypeAction:
			sawBystanderAction = true
			if strings.Contains(txt, "吉娜") {
				t.Fatalf("bystander action bar leaked hidden true name 吉娜: %q", txt)
			}
		case m.SenderID == bystanderNPC.ID && m.EntryType == domain.EntryTypeDialogue:
			sawBystanderDialogue = true
			if strings.Contains(txt, "吉娜") {
				t.Fatalf("bystander NPC dialogue leaked hidden true name 吉娜: %q", txt)
			}
		}
	}
	if !sawAction || !sawSelfIntroDialogue || !sawBystanderAction || !sawBystanderDialogue {
		t.Fatalf("missing expected beats (action=%v dialogue=%v bystanderAct=%v bystanderDlg=%v), msgs=%+v",
			sawAction, sawSelfIntroDialogue, sawBystanderAction, sawBystanderDialogue, msgs)
	}
}

type roleScriptCompleter struct {
	layer3Resp     string
	transitionResp string
	decisionResp   string
}

func (c *roleScriptCompleter) Complete(_ context.Context, sysPrompt, _ string) (string, error) {
	switch {
	case strings.Contains(sysPrompt, "Layer 3 Multi-Character Scene Performer"):
		return c.layer3Resp, nil
	case strings.Contains(sysPrompt, "場景導演"):
		return c.transitionResp, nil
	default:
		return c.decisionResp, nil
	}
}
