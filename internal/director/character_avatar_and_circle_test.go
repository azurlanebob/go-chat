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

func TestPlayerCharacterAvatarInitialSpawnAndEquipmentRegeneration(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	gen := &mockAvatarGen{}
	up := &mockUploader{}

	charID := "01JFPLAYERAVATAR0000000001"
	startST := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              domain.DefaultWorldID,
		Name:                 "秘密本名亞瑟",
		Age:                  240,
		AppearanceTemplate:   "travel_worn",
		StartingStarTime:     &startST,
		CurrentStarTime:      &startST,
		CurrentStarTimestamp: startST.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{
			Race:               "精靈",
			Gender:             "男性",
			BodyType:           "修長",
			AppearanceTemplate: "travel_worn",
			AppearanceNotes:    "銀髮藍瞳，背負長弓",
			AppearanceNotesEN:  "silver-haired male elf with blue eyes",
			VisibleEquipment: domain.CardEntryList{
				{Value: "木製旅杖", Status: domain.CardStatusConfirmed},
			},
		},
	})

	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetAvatarPipeline(gen, up, 1, 0)

	events, cleanup, err := mem.Subscribe(ctx, "tavern-1")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer cleanup()

	d.EnsureCharacterAvatarAsync(ctx, "tavern-1", charID)
	d.WaitBackgroundTasks()

	avatars, err := repo.ListActorAvatars(ctx, domain.ActorTypeCharacter, charID, -1)
	if err != nil || len(avatars) != 1 {
		t.Fatalf("expected 1 initial character avatar, got %d err=%v", len(avatars), err)
	}
	if !strings.Contains(avatars[0].ImageURL, "characters/"+charID) {
		t.Fatalf("expected R2 key under characters/%s, got %s", charID, avatars[0].ImageURL)
	}
	if strings.Contains(avatars[0].VisualPrompt, "240") || strings.Contains(avatars[0].VisualPrompt, "秘密本名亞瑟") {
		t.Fatalf("visual prompt leaked hidden name or age: %s", avatars[0].VisualPrompt)
	}

	// Verify character.avatar.updated WS event was emitted
	foundCharEvt := false
	drainTimeout := time.After(200 * time.Millisecond)
drainLoop:
	for {
		select {
		case evt := <-events:
			if evt.Type == "character.avatar.updated" && evt.CharacterID == charID && evt.AvatarURL != "" {
				foundCharEvt = true
			}
		case <-drainTimeout:
			break drainLoop
		}
	}
	if !foundCharEvt {
		t.Fatalf("expected character.avatar.updated WS event")
	}

	// Trigger equipment change via extractor -> appends 2nd avatar despite dailyLimit=1 (protected character reserve)
	d.SetCompleter(&scriptCompleter{
		resp: `{
			"skip": false,
			"claimed_name": "",
			"additions": [
				{"target": "visible_equipment", "value": "符文劍", "status": "confirmed", "note": "拔出腰間符文劍", "fact_category": "equipment"}
			],
			"transitions": [],
			"suspicions": []
		}`,
	})
	if _, err := d.HandleUserMessageWithCharacter(ctx, "tavern-1", "user-1", "無名旅人", charID, nil, "我緩緩拔出腰間的符文劍放在桌上。"); err != nil {
		t.Fatalf("handle user message failed: %v", err)
	}
	d.WaitBackgroundTasks()

	avatarsAfter, err := repo.ListActorAvatars(ctx, domain.ActorTypeCharacter, charID, -1)
	if err != nil || len(avatarsAfter) != 2 {
		t.Fatalf("expected 2 character avatars after equipment_changed, got %d err=%v", len(avatarsAfter), err)
	}
	if avatarsAfter[1].TriggerReason != domain.AvatarTriggerEquipmentChanged {
		t.Fatalf("expected equipment_changed trigger, got %s", avatarsAfter[1].TriggerReason)
	}
}

func TestCoLocatedConversationCircleConsentSyncAndSilentObserve(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)

	tA := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 12, Minute: 30}
	tB := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 12, Minute: 0}
	tC := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 12, Minute: 15}
	tFuture := domain.StarTime{Year: 1100, Month: 1, Day: 2, Hour: 12, Minute: 0}

	charA := "01JFCIRCLECHAR00000000000A"
	charB := "01JFCIRCLECHAR00000000000B"
	charC := "01JFCIRCLECHAR00000000000C"

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charA, Name: "隱藏本名A", StartingStarTime: &tA, CurrentStarTime: &tA, CurrentStarTimestamp: tA.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{Race: "精靈", Gender: "女性", AppearanceNotes: "銀髮精靈"},
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charB, Name: "隱藏本名B", StartingStarTime: &tB, CurrentStarTime: &tB, CurrentStarTimestamp: tB.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{Race: "人類", Gender: "男性", AppearanceNotes: "黑髮旅人"},
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charC, Name: "隱藏本名C", StartingStarTime: &tC, CurrentStarTime: &tC, CurrentStarTimestamp: tC.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{Race: "矮人", Gender: "男性", AppearanceNotes: "紅鬍矮人"},
	})

	// A has an avatar at tB (past/present) and a future avatar at tFuture -> B at 12:00 must NEVER see tFuture!
	_ = repo.AppendActorAvatar(ctx, domain.ActorAvatar{
		ID: "01JFAVCA01", ActorType: domain.ActorTypeCharacter, ActorID: charA,
		EffectiveStarTime: &tB, EffectiveStarTimestamp: tB.ToTimestamp(),
		ImageURL: "https://cdn.azurlane.uk/characters/a/t_present.png", TriggerReason: domain.AvatarTriggerInitialSpawn,
	})
	_ = repo.AppendActorAvatar(ctx, domain.ActorAvatar{
		ID: "01JFAVCA02", ActorType: domain.ActorTypeCharacter, ActorID: charA,
		EffectiveStarTime: &tFuture, EffectiveStarTimestamp: tFuture.ToTimestamp(),
		ImageURL: "https://cdn.azurlane.uk/characters/a/t_future_spoiler.png", TriggerReason: domain.AvatarTriggerEquipmentChanged,
	})

	events, cleanup, err := mem.Subscribe(ctx, "tavern-1")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer cleanup()

	d.RegisterPresence(ctx, "tavern-1", "conn-1", charA)
	d.SyncCharacterTimeline(ctx, "tavern-1", charA)
	d.RegisterPresence(ctx, "tavern-1", "conn-2", charB)
	d.SyncCharacterTimeline(ctx, "tavern-1", charB)

	// Drain and verify B's presence sees A with public label (NOT 隱藏本名A) and present avatar (NOT future spoiler)
	var latestPresenceB *domain.WSEvent
	drain := func() {
		timeout := time.After(100 * time.Millisecond)
		for {
			select {
			case evt := <-events:
				if evt.Type == "presence.updated" && evt.CharacterID == charB {
					cp := evt
					latestPresenceB = &cp
				}
			case <-timeout:
				return
			}
		}
	}
	drain()
	if latestPresenceB == nil || len(latestPresenceB.Travelers) != 1 {
		t.Fatalf("expected B to see 1 co-located traveler A, got %+v", latestPresenceB)
	}
	travA := latestPresenceB.Travelers[0]
	if travA.DisplayLabel != "精靈女性旅人" || strings.Contains(travA.DisplayLabel, "隱藏本名A") {
		t.Fatalf("expected zero-spoiler public label for A, got %q", travA.DisplayLabel)
	}
	if travA.AvatarURL != "https://cdn.azurlane.uk/characters/a/t_present.png" {
		t.Fatalf("expected causal <= T_B avatar for A, got %q", travA.AvatarURL)
	}

	// Before consent: B's timeline remains at 12:00 (not dragged to A's 12:30!)
	bBefore, _ := repo.GetCharacterVisibility(ctx, charB)
	if bBefore.CurrentStarTimestamp != tB.ToTimestamp() {
		t.Fatalf("before consent, B timeline must stay at 12:00, got %d", bBefore.CurrentStarTimestamp)
	}

	// A sends knock invite with a knock message to B
	inv, err := d.SendCircleInvite(ctx, "tavern-1", charA, charB, "請問港口怎麼走？", "zh-TW")
	if err != nil || inv == nil {
		t.Fatalf("send circle invite failed: inv=%+v err=%v", inv, err)
	}

	// Before B accepts, B's stream has no knock message yet
	bMsgsBefore, _ := repo.FetchCursorPageForCharacter(ctx, "tavern-1", charB, "", 20, -1)
	if len(bMsgsBefore) != 0 {
		t.Fatalf("expected 0 messages for B before consent, got %d", len(bMsgsBefore))
	}

	// B accepts -> timelines forward-align to T_sync = max(12:30, 12:00) = 12:30, join narrator + knock message appear!
	circle, err := d.AcceptCircleInvite(ctx, "tavern-1", charB, inv.ID)
	if err != nil || circle == nil {
		t.Fatalf("accept invite failed: circle=%+v err=%v", circle, err)
	}
	if circle.SyncStarTs != tA.ToTimestamp() {
		t.Fatalf("expected T_sync = 12:30 (%d), got %d", tA.ToTimestamp(), circle.SyncStarTs)
	}
	bAfter, _ := repo.GetCharacterVisibility(ctx, charB)
	if bAfter.CurrentStarTimestamp != tA.ToTimestamp() {
		t.Fatalf("expected B synced to 12:30 (%d), got %d", tA.ToTimestamp(), bAfter.CurrentStarTimestamp)
	}
	bMsgsAfter, _ := repo.FetchCursorPageForCharacter(ctx, "tavern-1", charB, "", 20, -1)
	if len(bMsgsAfter) != 2 {
		t.Fatalf("expected 2 messages (join narrator + knock message) in B stream, got %d", len(bMsgsAfter))
	}

	// B replies to A inside circle -> mirrored to A with "char:"+B, and NPCs stay silent_observe (0 NPC messages)!
	generated, err := d.HandleUserMessageWithCharacter(ctx, "tavern-1", "same-account-sub", "無名旅人", charB, nil, "出門右轉直走就到了。")
	if err != nil {
		t.Fatalf("B reply failed: %v", err)
	}
	if len(generated) != 1 || generated[0].SenderType != domain.SenderUser {
		t.Fatalf("expected NPCs to stay silent_observe on peer chat, got %+v", generated)
	}
	aMsgs, _ := repo.FetchCursorPageForCharacter(ctx, "tavern-1", charA, "", 20, -1)
	foundPeerFromB := false
	for _, m := range aMsgs {
		if m.SenderType == domain.SenderUser && m.SenderID == "char:"+charB && m.Content == "出門右轉直走就到了。" {
			foundPeerFromB = true
		}
	}
	if !foundPeerFromB {
		t.Fatalf("expected A stream to receive mirrored message from B with char:%s, got %+v", charB, aMsgs)
	}

	// C knocks on {A, B} -> requires UNANIMOUS consent from BOTH A and B!
	d.RegisterPresence(ctx, "tavern-1", "conn-3", charC)
	d.SyncCharacterTimeline(ctx, "tavern-1", charC)
	invC, err := d.SendCircleInvite(ctx, "tavern-1", charC, charA, "能坐同一桌嗎？", "zh-TW")
	if err != nil || invC == nil || len(invC.ApproverIDs) != 2 {
		t.Fatalf("expected 2 approvers {A,B} for C's knock, got %+v err=%v", invC, err)
	}
	partial, err := d.AcceptCircleInvite(ctx, "tavern-1", charA, invC.ID)
	if err != nil || partial != nil {
		t.Fatalf("expected partial consent to wait for B, got circle=%+v err=%v", partial, err)
	}
	joined, err := d.AcceptCircleInvite(ctx, "tavern-1", charB, invC.ID)
	if err != nil || joined == nil || len(joined.MemberIDs) != 3 {
		t.Fatalf("expected unanimous consent to form 3-member circle, got %+v err=%v", joined, err)
	}

	// C leaves without needing anyone's consent -> A and B remain in circle
	if !d.LeaveCircle(ctx, "tavern-1", charC) {
		t.Fatalf("expected LeaveCircle to succeed for C")
	}
	if !d.AreCharactersCoLocated("tavern-1", charA, charB) {
		t.Fatalf("expected A and B to remain co-located")
	}
}
