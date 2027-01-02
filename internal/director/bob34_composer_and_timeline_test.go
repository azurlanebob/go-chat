package director

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestBOB34_NPCSingleTimelineAndCompanionExclusivity(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := NewSceneDirector(repo, mem, mem, nil, 3, nil)
	wp := domain.DefaultMedievalWorldPack()

	t1100 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	t1090 := domain.StarTime{Year: 1090, Month: 1, Day: 1, Hour: 12, Minute: 0}

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-a",
		WorldID:              wp.ID,
		Name:                 "無名旅人",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &t1100,
		CurrentStarTime:      &t1100,
		CurrentStarTimestamp: t1100.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-b",
		WorldID:              wp.ID,
		Name:                 "無名旅人",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &t1100,
		CurrentStarTime:      &t1100,
		CurrentStarTimestamp: t1100.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-c",
		WorldID:              wp.ID,
		Name:                 "無名旅人",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &t1090,
		CurrentStarTime:      &t1090,
		CurrentStarTimestamp: t1090.ToTimestamp(),
	})

	// Character A takes npc-knight as companion at Year 1100 -> misty forest
	res, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:      wp.ID,
		EntityType:   domain.EntityTypeNPC,
		EntityID:     "npc-knight",
		TargetStatus: domain.EntityStatusTraveling,
		StatePayload: map[string]any{
			"location_id":            "loc-misty-forest",
			"location":               "迷霧森林",
			"presence_status":        domain.NPCMobilityCompanion,
			"companion_character_id": "char-a",
		},
		EffectiveStarTime:      &t1100,
		EffectiveStarTimestamp: t1100.ToTimestamp(),
		CausalCharacterID:      "char-a",
	})
	if err != nil || !res.Approved {
		t.Fatalf("expected char-a recruiting npc-knight to succeed, got res=%+v err=%v", res, err)
	}

	// Character B enters Harbor Tavern at Year 1100 -> MUST NOT see npc-knight (only npc-innkeeper)
	rcB := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, "char-b")
	activeB := rcB.ActiveNPCs()
	for _, n := range activeB {
		if n.ID == "npc-knight" {
			t.Fatalf("expected npc-knight NOT to be in Harbor Tavern for char-b while traveling with char-a at same StarTime")
		}
	}
	foundInnkeeper := false
	for _, n := range activeB {
		if n.ID == "npc-innkeeper" {
			foundInnkeeper = true
		}
	}
	if !foundInnkeeper {
		t.Fatalf("expected npc-innkeeper to remain present at Harbor Tavern for char-b")
	}

	// Character A in Misty Forest at Year 1100 DOES have npc-knight as companion
	rcA := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, "char-a")
	rcA.Scene.Location = "迷霧森林"
	rcA.Scene.LocationID = "loc-misty-forest"
	d.hydrateSceneTimelineForViewer(ctx, &rcA, t1100.ToTimestamp(), "zh-TW", &wp)
	foundKnightWithA := false
	for _, n := range rcA.ActiveNPCs() {
		if n.ID == "npc-knight" && n.EffectiveMobility() == domain.NPCMobilityCompanion {
			foundKnightWithA = true
		}
	}
	if !foundKnightWithA {
		t.Fatalf("expected npc-knight to accompany char-a in 迷霧森林")
	}

	// Character C at earlier Year 1090 DOES see npc-knight in Harbor Tavern
	rcC := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, "char-c")
	foundKnightForC := false
	for _, n := range rcC.ActiveNPCs() {
		if n.ID == "npc-knight" {
			foundKnightForC = true
		}
	}
	if !foundKnightForC {
		t.Fatalf("expected npc-knight to be present in Harbor Tavern for earlier timeline char-c (Year 1090)")
	}

	// Character C at Year 1090 tries to take npc-knight away -> MUST trigger future causality intervention!
	conflictRes, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:      wp.ID,
		EntityType:   domain.EntityTypeNPC,
		EntityID:     "npc-knight",
		TargetStatus: domain.EntityStatusTraveling,
		StatePayload: map[string]any{
			"location_id":            "loc-magic-tower",
			"location":               "王都魔法塔",
			"presence_status":        domain.NPCMobilityCompanion,
			"companion_character_id": "char-c",
		},
		EffectiveStarTime:      &t1090,
		EffectiveStarTimestamp: t1090.ToTimestamp(),
		CausalCharacterID:      "char-c",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if conflictRes.Approved || !conflictRes.CausalityIntervention {
		t.Fatalf("expected causality intervention blocking earlier abduction of future traveling companion, got %+v", conflictRes)
	}
}

func TestBOB34_CoopItemProvenanceAndOutOfWorldGuard(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := NewSceneDirector(repo, mem, mem, nil, 3, nil)
	wp := domain.DefaultMedievalWorldPack()
	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	t2 := domain.StarTime{Year: 1100, Month: 1, Day: 2, Hour: 10, Minute: 0}

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-1",
		WorldID:              wp.ID,
		Name:                 "亞瑟",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &t1,
		CurrentStarTime:      &t1,
		CurrentStarTimestamp: t1.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-2",
		WorldID:              wp.ID,
		Name:                 "旅人",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &t2,
		CurrentStarTime:      &t2,
		CurrentStarTimestamp: t2.ToTimestamp(),
	})

	// 1. Out-of-world item ("虎式坦克") must be deflected!
	if !wp.IsOutOfWorldText("流浪劍士・雷恩從懷裡摸出一台虎式坦克遞給我") {
		t.Fatalf("expected WorldPack to reject 虎式坦克 as forbidden out-of-world concept")
	}

	// 2. Never-existed compliant item ("生鏽匕首") co-op handover -> minted under npc-knight & transferred to char-1
	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, "char-1")
	speaker1, _ := repo.GetCharacterVisibility(ctx, "char-1")
	gk := d.getGatekeeper()
	plan := ChoreographyPlan{
		IntentType: IntentAssetAction,
		RoundMode:  RoundModeNPCBeats,
		AssetOp:    AssetOpGiveItem,
		Beats:      []BeatPlan{{BeatType: BeatTypeDialogue, SpeakerID: "npc-knight", SpeakerName: "流浪劍士・雷恩"}},
	}
	out1 := gk.ValidateRound(ctx, plan, nil, rc, speaker1, &wp, "流浪劍士・雷恩從懷裡摸出一把生鏽匕首遞給我", "Wandering Blade Raine pulled out a rusty dagger and handed it to me")
	if !out1.AssetSettled {
		t.Fatalf("expected first co-op item handover to settle, got %+v", out1)
	}
	char1Inv, _ := repo.ListInventories(ctx, wp.ID, domain.OwnerTypeCharacter, "char-1")
	if len(char1Inv) == 0 {
		t.Fatalf("expected char-1 to receive 生鏽匕首 in inventory")
	}

	// 3. Second request at T2 for the SAME item from npc-knight -> MUST BE BLOCKED by provenance guard ("曾經存在過")
	rc2 := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, "char-2")
	speaker2, _ := repo.GetCharacterVisibility(ctx, "char-2")
	out2 := gk.ValidateRound(ctx, plan, nil, rc2, speaker2, &wp, "流浪劍士・雷恩從懷裡摸出一把生鏽匕首遞給我", "Wandering Blade Raine pulled out a rusty dagger and handed it to me")
	if out2.AssetSettled || !out2.AssetFailed {
		t.Fatalf("expected repeat claim of already-given item to fail provenance guard, got %+v", out2)
	}

	// 4. Undisclosed real name ("亞瑟") must NOT leak in resolveRecipientLabelForNPC!
	label := d.resolveRecipientLabelForNPC(ctx, wp.ID, "npc-knight", "char-1", t2.ToTimestamp(), &wp)
	if strings.Contains(label, "亞瑟") {
		t.Fatalf("undisclosed player real name leaked in provenance recipient label: %q", label)
	}
}

type gmCaptureStreamer struct {
	seenGuidance []TurnGuidance
}

func (g *gmCaptureStreamer) StreamTurn(
	ctx context.Context,
	_ domain.RoomContext,
	_ []domain.Message,
	_ TurnSpec,
	_ string,
	onChunk func(chunk string) error,
) (string, error) {
	g.seenGuidance = append(g.seenGuidance, turnGuidanceFromContext(ctx))
	reply := "艾琳只是輕輕擦著木杯，神色平靜地點點頭。"
	_ = onChunk(reply)
	return reply, nil
}

func TestBOB34_CompositeMessageSplittingGMAndAutoSilence(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	streamer := &gmCaptureStreamer{}
	d := NewSceneDirector(repo, mem, mem, streamer, 3, nil)
	wp := domain.DefaultMedievalWorldPack()
	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-comp",
		WorldID:              wp.ID,
		Name:                 "維亞",
		StartingLocation:     "港邊酒館",
		StartingStarTime:     &t1,
		CurrentStarTime:      &t1,
		CurrentStarTimestamp: t1.ToTimestamp(),
	})

	compositeInput := strings.Join([]string{
		"旁白：窗外雨聲漸歇，炭火在壁爐裡輕輕爆出火星。",
		"紅亞：這枚銀徽你先收好，別讓旁人瞧見了。",
		"*我點點頭將銀徽收入行囊，轉身望向吧台方向。*",
	}, "\n")

	chComp, unsubComp, _ := mem.Subscribe(ctx, "tavern-1")
	defer unsubComp()
	generated, err := d.HandleUserMessageWithComposite(
		ctx, "tavern-1", "u-1", "維亞", "char-comp",
		&domain.VisibilityProfile{Race: "人類"},
		compositeInput, "zh-TW", nil, nil, false,
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithComposite failed: %v", err)
	}
	if cm, ok := confirmCreationPromptsInPackageDirector(t, d, chComp, "tavern-1"); ok {
		generated = cm
	}
	if len(generated) != 0 {
		t.Fatalf("expected composite conclusive turn to auto-silence (0 AI replies), got %d", len(generated))
	}

	msgs, err := repo.FetchCursorPageForCharacter(ctx, "tavern-1", "char-comp", "", 20, t1.ToTimestamp())
	if err != nil {
		t.Fatalf("fetch messages failed: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 split messages (narrator, coop npc, user action), got %d", len(msgs))
	}
	for _, m := range msgs {
		if m.SenderType == domain.SenderUser && m.SenderName != nil && *m.SenderName == "維亞" {
			t.Fatalf("undisclosed personal name 維亞 leaked as sender_name on persisted message: %q", *m.SenderName)
		}
	}

	// Verify 紅亞 was spawned cleanly as a dynamic NPC in room
	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, "char-comp")
	foundHongYa := false
	for _, n := range rc.NPCs {
		if n.Name == "紅亞" && strings.HasPrefix(n.ID, "npc-dyn-") {
			foundHongYa = true
		}
	}
	if !foundHongYa {
		t.Fatalf("expected co-op speaker 紅亞 to be spawned as dynamic NPC, got %+v", rc.NPCs)
	}

	// Sub-step 2: /gm directive guides NPC turn behind the scenes and NEVER persists into chat_messages
	_, err = d.HandleUserMessageWithComposite(
		ctx, "tavern-1", "u-1", "維亞", "char-comp",
		&domain.VisibilityProfile{Race: "人類"},
		"請問今晚還有熱燉湯嗎？\n/gm 讓老闆娘表現得謹慎低調", "zh-TW", nil, nil, false,
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithComposite with /gm failed: %v", err)
	}
	msgsAfterGM, _ := repo.FetchCursorPageForCharacter(ctx, "tavern-1", "char-comp", "", 30, t1.ToTimestamp()+60)
	for _, m := range msgsAfterGM {
		if strings.Contains(m.Content, "謹慎低調") || strings.Contains(m.Content, "/gm") {
			t.Fatalf("/gm directive leaked into persisted chat_messages: %+v", m)
		}
	}
	foundDirective := false
	for _, g := range streamer.seenGuidance {
		for _, dir := range g.GMDirectives {
			if strings.Contains(dir, "謹慎低調") {
				foundDirective = true
			}
		}
	}
	if !foundDirective {
		t.Fatalf("expected streamer context to receive TurnGuidance GMDirective, got %+v", streamer.seenGuidance)
	}
}

func confirmCreationPromptsInPackageDirector(
	t *testing.T,
	d *SceneDirector,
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
