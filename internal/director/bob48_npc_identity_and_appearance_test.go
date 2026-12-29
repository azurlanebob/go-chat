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

type bob48ScriptedCompleter struct {
	mu sync.Mutex
	fn func(sys, user string) (string, error)
}

func (c *bob48ScriptedCompleter) Complete(_ context.Context, sys, user string) (string, error) {
	c.mu.Lock()
	fn := c.fn
	c.mu.Unlock()
	if fn != nil {
		return fn(sys, user)
	}
	return `{}`, nil
}

type bob48EchoStreamer struct {
	reply string
}

func (s *bob48EchoStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, _ director.TurnSpec, _ string, onChunk func(chunk string) error) (string, error) {
	txt := s.reply
	if txt == "" {
		txt = "安娜輕輕點頭，接受了這個名字。"
	}
	_ = onChunk(txt)
	return txt, nil
}

func TestSanitizeImmutableSeedPromptSeparatesMutableAttireAndPoses(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	rawSeed := "young pale-skinned human woman, oval balanced face, jagged scar across left cheek, dark wavy hair, naked, tears on cheeks, bruises and scrapes, terrified expression, crouching by tree roots"
	cleaned := director.SanitizeImmutableSeedPrompt(rawSeed)
	if !strings.Contains(cleaned, "pale-skinned human woman") || !strings.Contains(cleaned, "oval balanced face") {
		t.Fatalf("expected immutable body/facial traits preserved, got %q", cleaned)
	}
	for _, forbidden := range []string{"jagged scar", "dark wavy hair", "naked", "tears", "bruises", "scrapes", "terrified", "crouching", "tree roots"} {
		if strings.Contains(strings.ToLower(cleaned), forbidden) {
			t.Fatalf("expected mutable/transient token %q stripped from seed, got %q", forbidden, cleaned)
		}
	}

	cues := director.ExtractMutableVisualCues(rawSeed)
	if !strings.Contains(strings.ToLower(cues), "naked") || !strings.Contains(strings.ToLower(cues), "crouching") ||
		!strings.Contains(strings.ToLower(cues), "jagged scar") || !strings.Contains(strings.ToLower(cues), "dark wavy hair") {
		t.Fatalf("expected ExtractMutableVisualCues to retain initial hair/scar/attire/pose cues, got %q", cues)
	}

	// Legacy NPC already containing polluted seed must be sanitized when assembling portrait seed
	legacyNPC := domain.NPC{
		ID:                   "npc-dyn-anna-legacy",
		Name:                 "呼救女子",
		Race:                 "人類",
		Gender:               "female",
		AppearanceSummary:    "年輕女性，膚色蒼白，全身赤裸，身上有擦傷與淚痕，神情驚恐絕望，蜷縮在樹根旁。",
		AppearanceSeedPrompt: rawSeed,
	}
	assembled := director.BuildDefaultAppearanceSeedPromptWithWorld(legacyNPC, &wp)
	if !strings.Contains(strings.ToLower(assembled), "woman") || !strings.Contains(strings.ToLower(assembled), "human") {
		t.Fatalf("expected gender/race anchored in sanitized seed, got %q", assembled)
	}
	for _, forbidden := range []string{"naked", "crouching", "terrified", "bruises"} {
		if strings.Contains(strings.ToLower(assembled), forbidden) {
			t.Fatalf("expected legacy seed token %q sanitized before generation, got %q", forbidden, assembled)
		}
	}
}

func TestDynamicNPCNamingAppendOnlyAndWitnessCausalityIsolation(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()

	tBefore := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	tNamed := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 10}
	tLater := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 20}

	charA := "char-witness-a"
	charB := "char-stranger-b"
	for _, cid := range []string{charA, charB} {
		if err := repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
			ID:                   cid,
			WorldID:              wp.ID,
			Name:                 "無名旅人",
			CurrentStarTime:      &tNamed,
			CurrentStarTimestamp: tNamed.ToTimestamp(),
			StartingLocation:     "迷霧森林",
		}); err != nil {
			t.Fatalf("SaveCharacterVisibility failed: %v", err)
		}
	}

	npcID := "npc-dyn-01mahhrx35dwqrzeq7jp9xzrr1"
	dynNPC := domain.NPC{
		ID:                      npcID,
		WorldID:                 wp.ID,
		CanonicalName:           "Woman Crying for Help",
		Name:                    "呼救女子",
		Translations:            map[string]string{"en": "Woman Crying for Help", "zh-TW": "呼救女子"},
		Race:                    "人類",
		Gender:                  "female",
		EntityKind:              domain.NPCEntityKindSentient,
		CanSpeak:                domain.BoolPtr(true),
		Mobility:                domain.NPCMobilityTransient,
		HomeLocation:            "迷霧森林",
		Location:                "迷霧森林",
		AppearanceSummary:       "年輕女性，膚色蒼白，全身赤裸，蜷縮在樹根旁。",
		AppearanceSeedPrompt:    "female human woman, pale skin, dark wavy hair",
		IsDynamic:               true,
		IsActive:                true,
		IsEngaged:               true,
		DiscoveredStarTimestamp: tBefore.ToTimestamp(),
	}

	comp := &bob48ScriptedCompleter{
		fn: func(sys, _ string) (string, error) {
			switch {
			case strings.Contains(sys, "NPC 命名／改名／真名揭露判定引擎"):
				return `{"has_change":true,"target_npc_id":"` + npcID + `","target_npc_name":"呼救女子","new_name":"安娜","canonical_name":"Anna","naming_source":"named_by_player","accepted":true}`, nil
			case strings.Contains(sys, "角色外顯造型變化偵測器"):
				return `{"has_change":false}`, nil
			case strings.Contains(sys, "場景導演與在場人物判定引擎"):
				return `{"is_transition":false,"responding_npc_names":["呼救女子"]}`, nil
			case strings.Contains(sys, "背景語意抽取引擎"):
				return `{"skip":true}`, nil
			case strings.Contains(sys, "Target language"):
				return `{"translated_text":"Anna"}`, nil
			default:
				return `{}`, nil
			}
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, &bob48EchoStreamer{reply: "「安娜……好，我就叫安娜。」她輕聲點頭接受。"}, 2, nil)
	d.SetCompleter(comp)
	d.SetTranslator(director.NewLLMTranslator(comp, nil))

	rcA := domain.RoomContext{
		RoomID:      "room-bob48-1",
		CharacterID: charA,
		WorldID:     wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "迷霧森林",
			Weather:       "薄霧瀰漫",
			TimeOfDay:     "清晨",
			StarTime:      &tNamed,
			StarTimestamp: tNamed.ToTimestamp(),
		},
		NPCs: []domain.NPC{dynNPC},
	}
	d.SetRoomContext(rcA)
	_ = repo.UpsertRoomNPC(ctx, "room-bob48-1", dynNPC)

	_, err := d.HandleUserMessageWithLocale(ctx, "room-bob48-1", "sub-a", "無名旅人", charA, nil, "「不如以後就叫你『安娜』吧？」我輕聲問道。", "zh-TW")
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	d.WaitBackgroundTasks()

	// 1. Master npcs table must NOT be overwritten
	masterNPCs, err := repo.ListRoomNPCs(ctx, "room-bob48-1")
	if err != nil || len(masterNPCs) != 1 {
		t.Fatalf("expected 1 master NPC, got %d (err=%v)", len(masterNPCs), err)
	}
	if masterNPCs[0].Name != "呼救女子" {
		t.Fatalf("master NPC name must stay '呼救女子' (Append-Only invariant), got %q", masterNPCs[0].Name)
	}

	// 2. Append-Only npc_identity record exists in world_entity_states
	idStates, err := repo.ListEntityTimelineStates(ctx, wp.ID, domain.EntityTypeNPCIdentity, []string{npcID}, tLater.ToTimestamp())
	if err != nil || len(idStates[npcID]) != 1 {
		t.Fatalf("expected 1 npc_identity timeline state, got %d (err=%v)", len(idStates[npcID]), err)
	}

	// 3. Witness charA at >= T_named sees "安娜" / "Anna", keeps "呼救女子" in Aliases, and NameTimeline has pre- & post-rename
	projectedA := d.ProjectRoomNPCsForViewerAt(ctx, wp.ID, charA, []domain.NPC{dynNPC}, tLater.ToTimestamp(), "zh-TW")
	if len(projectedA) != 1 {
		t.Fatalf("expected 1 projected NPC for charA, got %d", len(projectedA))
	}
	if projectedA[0].Name != "安娜" || projectedA[0].CanonicalName != "Anna" {
		t.Fatalf("expected charA to see 安娜 / Anna, got %q / %q", projectedA[0].Name, projectedA[0].CanonicalName)
	}
	if len(projectedA[0].NameTimeline) < 2 || projectedA[0].NameTimeline[0].Name != "呼救女子" || projectedA[0].NameTimeline[1].Name != "安娜" {
		t.Fatalf("expected NameTimeline [呼救女子, 安娜], got %+v", projectedA[0].NameTimeline)
	}
	if !strings.Contains(strings.Join(projectedA[0].AllNames(), "|"), "呼救女子") {
		t.Fatalf("expected old alias '呼救女子' preserved in AllNames(), got %v", projectedA[0].AllNames())
	}

	// 4. Witness charA at T_before < T_named still sees "呼救女子" (causality isolation)
	projectedAEarly := d.ProjectRoomNPCsForViewerAt(ctx, wp.ID, charA, []domain.NPC{dynNPC}, tBefore.ToTimestamp(), "zh-TW")
	if projectedAEarly[0].Name != "呼救女子" {
		t.Fatalf("expected charA before T_named to still see 呼救女子, got %q", projectedAEarly[0].Name)
	}

	// 5. Non-witness charB even at T_later >= T_named still sees "呼救女子" (cognitive isolation)
	projectedB := d.ProjectRoomNPCsForViewerAt(ctx, wp.ID, charB, []domain.NPC{dynNPC}, tLater.ToTimestamp(), "zh-TW")
	if projectedB[0].Name != "呼救女子" {
		t.Fatalf("COGNITIVE LEAK: non-witness charB saw renamed name %q instead of 呼救女子", projectedB[0].Name)
	}
}

func TestDynamicNPCNamingRejectsRefusalAndOutOfWorldNames(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	rc := domain.RoomContext{
		NPCs: []domain.NPC{
			{
				ID:       "npc-dyn-1",
				Name:     "呼救女子",
				IsActive: true,
			},
		},
	}

	if !director.IsOutOfWorldNPCName("機甲戰士 3000", &wp) {
		t.Fatalf("expected '機甲戰士 3000' rejected by world gatekeeper")
	}
	if director.IsOutOfWorldNPCName("安娜", &wp) {
		t.Fatalf("expected valid medieval name '安娜' allowed")
	}

	// Refusal heuristic check: "我才不叫安娜" must not pass acceptance
	refused := director.DetectNPCIdentityChangeHeuristicWithWorld(rc, "[player]: 叫你「安娜」好嗎\n[npc:npc-dyn-1]: 我才不叫安娜，別亂幫我取名！", &wp)
	if refused.HasChange {
		t.Fatalf("expected refused naming not to trigger identity change, got %+v", refused)
	}
}

func TestAvatarChangeDeltaPersistsNPCAppearanceTimelineImmediatelyWithoutImageGen(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()

	tSpawn := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	tDress := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 15}
	npcID := "npc-dyn-anna-app"

	dynNPC := domain.NPC{
		ID:                      npcID,
		WorldID:                 wp.ID,
		CanonicalName:           "Anna",
		Name:                    "安娜",
		Race:                    "人類",
		Gender:                  "female",
		EntityKind:              domain.NPCEntityKindSentient,
		CanSpeak:                domain.BoolPtr(true),
		Mobility:                domain.NPCMobilityCompanion,
		HomeLocation:            "迷霧森林",
		Location:                "迷霧森林",
		AppearanceSummary:       "年輕女性，膚色蒼白，全身赤裸，蜷縮在樹根旁。",
		AppearanceSeedPrompt:    "female human woman, pale skin",
		IsDynamic:               true,
		IsActive:                true,
		IsEngaged:               true,
		DiscoveredStarTimestamp: tSpawn.ToTimestamp(),
	}

	events, cleanup, err := mem.Subscribe(ctx, "room-bob48-app")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer cleanup()

	comp := &bob48ScriptedCompleter{
		fn: func(sys, _ string) (string, error) {
			switch {
			case strings.Contains(sys, "角色外顯造型變化偵測器"):
				return `{"has_change":true,"npc_name":"安娜","trigger_reason":"equipment_changed","appearance_delta":"wearing borrowed brown leather armor and wool cloak","appearance_summary_en":"Young pale-skinned woman wearing borrowed brown leather armor and a wool cloak.","appearance_summary_zh":"年輕女性，膚色蒼白，已穿上借來的棕色皮甲與羊毛斗篷並隨隊同行。"}`, nil
			case strings.Contains(sys, "NPC 命名／改名／真名揭露判定引擎"):
				return `{"has_change":false}`, nil
			case strings.Contains(sys, "場景導演與在場人物判定引擎"):
				return `{"is_transition":false}`, nil
			case strings.Contains(sys, "背景語意抽取引擎"):
				return `{"skip":true}`, nil
			default:
				return `{}`, nil
			}
		},
	}

	// Intentionally DO NOT attach avatarGen/uploader to verify 0s text projection even when image gen is unavailable
	d := director.NewSceneDirector(repo, mem, mem, &bob48EchoStreamer{reply: "她穿上皮甲，神情鎮定了許多。"}, 2, nil)
	d.SetCompleter(comp)
	d.RegisterConnectionLocale(ctx, "room-bob48-app", "conn-1", "zh-TW")

	charID := "char-app-viewer"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "無名旅人",
		CurrentStarTime:      &tDress,
		CurrentStarTimestamp: tDress.ToTimestamp(),
		StartingLocation:     "迷霧森林",
	})
	d.SetRoomContext(domain.RoomContext{
		RoomID:      "room-bob48-app",
		CharacterID: charID,
		WorldID:     wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "迷霧森林",
			Weather:       "薄霧瀰漫",
			TimeOfDay:     "清晨",
			StarTime:      &tDress,
			StarTimestamp: tDress.ToTimestamp(),
		},
		NPCs: []domain.NPC{dynNPC},
	})
	_ = repo.UpsertRoomNPC(ctx, "room-bob48-app", dynNPC)

	_, err = d.HandleUserMessageWithLocale(ctx, "room-bob48-app", "sub-1", "無名旅人", charID, nil, "我把備用的棕色皮甲和斗篷遞給安娜，讓她換上。", "zh-TW")
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	d.WaitBackgroundTasks()

	// 1. Master npcs table keeps original appearance_summary
	master, _ := repo.ListRoomNPCs(ctx, "room-bob48-app")
	if master[0].AppearanceSummary != "年輕女性，膚色蒼白，全身赤裸，蜷縮在樹根旁。" {
		t.Fatalf("master npcs appearance_summary must not be overwritten, got %q", master[0].AppearanceSummary)
	}

	// 2. Early viewer at <= T_spawn sees initial appearance; viewer at >= T_dress sees updated leather armor summary
	early := d.ProjectRoomNPCsForViewerAt(ctx, wp.ID, charID, []domain.NPC{dynNPC}, tSpawn.ToTimestamp(), "zh-TW")
	if !strings.Contains(early[0].AppearanceSummary, "全身赤裸") {
		t.Fatalf("expected early viewer to see original appearance, got %q", early[0].AppearanceSummary)
	}
	late := d.ProjectRoomNPCsForViewerAt(ctx, wp.ID, charID, []domain.NPC{dynNPC}, tDress.ToTimestamp(), "zh-TW")
	if !strings.Contains(late[0].AppearanceSummary, "棕色皮甲") {
		t.Fatalf("expected late viewer to see updated leather armor summary, got %q", late[0].AppearanceSummary)
	}
	lateEN := d.ProjectRoomNPCsForViewerAt(ctx, wp.ID, charID, []domain.NPC{dynNPC}, tDress.ToTimestamp(), "en")
	if !strings.Contains(lateEN[0].AppearanceSummary, "leather armor") {
		t.Fatalf("expected English viewer to see English appearance summary, got %q", lateEN[0].AppearanceSummary)
	}

	// 3. WS event npc.appearance.updated was published immediately
	sawAppearanceEvt := false
	timeout := time.After(500 * time.Millisecond)
drainLoop:
	for {
		select {
		case evt := <-events:
			if evt.Type == "npc.appearance.updated" && evt.NPCID == npcID {
				sawAppearanceEvt = true
				break drainLoop
			}
		case <-timeout:
			break drainLoop
		}
	}
	if !sawAppearanceEvt {
		t.Fatalf("expected npc.appearance.updated WS event to be published immediately")
	}
}
