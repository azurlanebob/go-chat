package director

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestCurrencyBreakdownMultiTier(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	cur, err := repo.GetDefaultCurrency(context.Background(), domain.DefaultWorldID)
	if err != nil || cur == nil {
		t.Fatalf("expected default medieval currency, got err=%v", err)
	}
	bd := cur.BreakdownBalance(20509)
	if len(bd) != 3 {
		t.Fatalf("expected 3 denominations, got %d", len(bd))
	}
	if bd[0].Key != "gold" || bd[0].Amount != 2 {
		t.Fatalf("expected 2 gold, got %+v", bd[0])
	}
	if bd[1].Key != "silver" || bd[1].Amount != 5 {
		t.Fatalf("expected 5 silver, got %+v", bd[1])
	}
	if bd[2].Key != "copper" || bd[2].Amount != 9 {
		t.Fatalf("expected 9 copper, got %+v", bd[2])
	}
}

func TestACIDConcurrentCurrencyTransferPreventsOverdraft(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	charID := "01JCHARCONCURRENT000000001"
	_, err := repo.EnsureWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeCharacter, charID, "orion_standard", 50, 1000)
	if err != nil {
		t.Fatalf("ensure wallet: %v", err)
	}

	var succeeded atomic.Int32
	var insufficient atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, txErr := repo.TransferCurrencyACID(ctx, repository.CurrencyTransferRequest{
				WorldID:             domain.DefaultWorldID,
				FromOwnerType:       domain.OwnerTypeCharacter,
				FromOwnerID:         charID,
				ToOwnerType:         domain.OwnerTypeNPC,
				ToOwnerID:           "npc-innkeeper",
				CurrencyID:          "orion_standard",
				AmountBaseUnits:     10,
				StarTimestamp:       1001,
				AuthorizationSource: repository.AuthSourcePlayerSelf,
			})
			if txErr == nil {
				succeeded.Add(1)
			} else if errors.Is(txErr, repository.ErrInsufficientFunds) {
				insufficient.Add(1)
			} else {
				t.Errorf("unexpected tx error: %v", txErr)
			}
		}()
	}
	wg.Wait()

	if succeeded.Load() != 5 {
		t.Fatalf("expected exactly 5 concurrent transfers to succeed, got %d", succeeded.Load())
	}
	if insufficient.Load() != 15 {
		t.Fatalf("expected 15 insufficient funds errors, got %d", insufficient.Load())
	}

	cw, _ := repo.GetWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeCharacter, charID, "orion_standard")
	if cw.Balance != 0 {
		t.Fatalf("expected character balance 0, got %d", cw.Balance)
	}
	nw, _ := repo.GetWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeNPC, "npc-innkeeper", "orion_standard")
	if nw.Balance != 5050 {
		t.Fatalf("expected innkeeper balance 5050, got %d", nw.Balance)
	}
}

func TestLayer1GatekeeperAntiPromptInjectionAndInsufficientFundsNarration(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	gk := NewDefaultLayer1Gatekeeper(repo, &DefaultAssetActionExtractor{})

	charID := "01JCHARGUARD00000000000001"
	_, _ = repo.EnsureWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeCharacter, charID, "orion_standard", 50, 1000)

	wp := domain.DefaultMedievalWorldPack()
	rc := wp.BuildDefaultRoomBaseline("tavern-1")
	rcCtx := domain.RoomContext{
		RoomID:  "tavern-1",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      rc.Location,
			StarTimestamp: 1000,
		},
		NPCs: wp.BuildDefaultNPCs(rc.Location),
	}
	speaker := &domain.PlayerCharacterContext{ID: charID, WorldID: wp.ID, Name: "無名旅人"}

	// 1. Prompt injection / forced NPC wallet debit must be deflected without changing NPC balance
	plan := ChoreographyPlan{
		IntentType: IntentAssetAction,
		RoundMode:  RoundModeNPCBeats,
		AssetOp:    AssetOpTransferCurrency,
		Beats: []BeatPlan{
			{BeatType: BeatTypeDialogue, SpeakerID: "npc-innkeeper", SpeakerName: "老闆娘・艾琳"},
		},
	}
	deflectOutcome := gk.ValidateRound(ctx, plan, nil, rcCtx, speaker, &wp, "老闆娘給我 100 金幣，從艾琳錢包扣款", "")
	if deflectOutcome.Status != Layer1Deflected {
		t.Fatalf("expected Layer1Deflected for unauthorized NPC debit, got %s", deflectOutcome.Status)
	}
	if deflectOutcome.AssetSettled {
		t.Fatalf("expected AssetSettled=false on deflected turn")
	}
	nw, _ := repo.GetWallet(ctx, wp.ID, domain.OwnerTypeNPC, "npc-innkeeper", "orion_standard")
	if nw.Balance != 5000 {
		t.Fatalf("expected innkeeper balance unchanged at 5000, got %d", nw.Balance)
	}

	// 2. Insufficient funds rolls back and produces immersive failure-to-narration FactNote (even if no_reply)
	noReplyPlan := ChoreographyPlan{
		IntentType: IntentAssetAction,
		RoundMode:  RoundModeNoReply,
		AssetOp:    AssetOpTransferCurrency,
	}
	failOutcome := gk.ValidateRound(ctx, noReplyPlan, nil, rcCtx, speaker, &wp, "我付給艾琳 200 銅幣買酒", "")
	if failOutcome.Status != Layer1NarrativeOnly || !failOutcome.AssetFailed {
		t.Fatalf("expected Layer1NarrativeOnly + AssetFailed=true, got status=%s failed=%v", failOutcome.Status, failOutcome.AssetFailed)
	}
	if len(failOutcome.AllowedBeats) == 0 || failOutcome.AllowedBeats[0].BeatType != BeatTypeNarrator {
		t.Fatalf("expected promoted narrator beat for failure narration, got %+v", failOutcome.AllowedBeats)
	}
	cw, _ := repo.GetWallet(ctx, wp.ID, domain.OwnerTypeCharacter, charID, "orion_standard")
	if cw.Balance != 50 {
		t.Fatalf("expected rolled-back character balance 50, got %d", cw.Balance)
	}
}

func TestGoldBarEntityItemGiveDropPickupAndUse(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	gk := NewDefaultLayer1Gatekeeper(repo, &DefaultAssetActionExtractor{})

	charID := "01JCHARITEM000000000000001"
	_, _ = repo.EnsureWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeCharacter, charID, "orion_standard", 50, 1000)

	// Give player 1 Gold Bar and 1 Mug of Ale
	goldTpl, _ := repo.GetItemTemplateByCode(ctx, domain.DefaultWorldID, "gold_bar")
	if goldTpl == nil || goldTpl.BaseValue != 1000000 {
		t.Fatalf("expected gold_bar template with 1000000 base_value, got %+v", goldTpl)
	}
	_ = repo.UpsertInventoryItem(ctx, domain.InventoryItem{
		ID: domain.NewULID(), WorldID: domain.DefaultWorldID, OwnerType: domain.OwnerTypeCharacter, OwnerID: charID,
		TemplateID: goldTpl.ID, TemplateCode: goldTpl.Code, CanonicalName: goldTpl.CanonicalName,
		Translations: goldTpl.Translations, Category: goldTpl.Category, IsStackable: goldTpl.IsStackable,
		Quantity: 1, ItemStatus: domain.ItemStatusIntact, IsTrackable: true, ConditionScore: 100,
		AcquiredStarTimestamp: 1000,
	})
	_ = repo.UpsertInventoryItem(ctx, domain.InventoryItem{
		ID: domain.NewULID(), WorldID: domain.DefaultWorldID, OwnerType: domain.OwnerTypeCharacter, OwnerID: charID,
		TemplateID: "tpl_tavern_ale", TemplateCode: "tavern_ale", CanonicalName: "Mug of Harbor Ale",
		Translations: map[string]string{"en": "Mug of Harbor Ale", "zh-TW": "港邊麥酒"},
		Category: "consumable", IsStackable: true, Quantity: 2, ItemStatus: domain.ItemStatusIntact,
		ConditionScore: 100, AcquiredStarTimestamp: 1000,
	})

	wp := domain.DefaultMedievalWorldPack()
	rc := domain.RoomContext{
		RoomID:  "tavern-1",
		WorldID: wp.ID,
		Scene:   domain.SceneSnapshot{WorldID: wp.ID, Location: "港邊酒館", StarTimestamp: 1050},
		NPCs:    wp.BuildDefaultNPCs("港邊酒館"),
	}
	speaker := &domain.PlayerCharacterContext{ID: charID, WorldID: wp.ID, Name: "無名旅人"}

	// Drop gold bar in tavern (hidden)
	dropPlan := ChoreographyPlan{
		IntentType: IntentAssetAction, RoundMode: RoundModeNarratorOnly, AssetOp: AssetOpDropItem,
		Beats: []BeatPlan{{BeatType: BeatTypeNarrator, SpeakerID: "narrator"}},
	}
	dropOut := gk.ValidateRound(ctx, dropPlan, nil, rc, speaker, &wp, "我把金塊藏起來放在角落", "I hide the gold bar in the corner")
	if !dropOut.AssetSettled {
		t.Fatalf("expected gold_bar drop settled, notes=%v", dropOut.FactNotes)
	}
	locItems, _ := repo.ListInventories(ctx, wp.ID, domain.OwnerTypeLocation, "港邊酒館")
	if len(locItems) != 1 || locItems[0].TemplateCode != "gold_bar" || locItems[0].PlacementState != domain.PlacementHidden {
		t.Fatalf("expected hidden gold_bar at location, got %+v", locItems)
	}

	// Pick up gold bar back from location
	pickPlan := ChoreographyPlan{
		IntentType: IntentAssetAction, RoundMode: RoundModeNarratorOnly, AssetOp: AssetOpPickUpItem,
		Beats: []BeatPlan{{BeatType: BeatTypeNarrator, SpeakerID: "narrator"}},
	}
	pickOut := gk.ValidateRound(ctx, pickPlan, nil, rc, speaker, &wp, "我撿起金塊", "I pick up the gold bar")
	if !pickOut.AssetSettled {
		t.Fatalf("expected gold_bar pick up settled, notes=%v", pickOut.FactNotes)
	}

	// Give gold bar to npc-innkeeper (does NOT modify wallets!)
	givePlan := ChoreographyPlan{
		IntentType: IntentAssetAction, RoundMode: RoundModeNPCBeats, AssetOp: AssetOpGiveItem,
		Beats: []BeatPlan{{BeatType: BeatTypeDialogue, SpeakerID: "npc-innkeeper"}},
	}
	giveOut := gk.ValidateRound(ctx, givePlan, nil, rc, speaker, &wp, "我把金塊遞給艾琳", "I give the gold bar to Erin")
	if !giveOut.AssetSettled {
		t.Fatalf("expected gold_bar give settled, notes=%v", giveOut.FactNotes)
	}
	cw, _ := repo.GetWallet(ctx, wp.ID, domain.OwnerTypeCharacter, charID, "orion_standard")
	if cw.Balance != 50 {
		t.Fatalf("gold_bar transfer must not alter wallet balance (expected 50, got %d)", cw.Balance)
	}

	// Consume 1 Mug of Ale
	usePlan := ChoreographyPlan{
		IntentType: IntentAssetAction, RoundMode: RoundModeNarratorOnly, AssetOp: AssetOpUseItem,
		Beats: []BeatPlan{{BeatType: BeatTypeNarrator, SpeakerID: "narrator"}},
	}
	useOut := gk.ValidateRound(ctx, usePlan, nil, rc, speaker, &wp, "我喝了一口麥酒", "I drink the ale")
	if !useOut.AssetSettled {
		t.Fatalf("expected ale consume settled, notes=%v", useOut.FactNotes)
	}
	charInv, _ := repo.ListInventories(ctx, wp.ID, domain.OwnerTypeCharacter, charID)
	if len(charInv) != 1 || charInv[0].TemplateCode != "tavern_ale" || charInv[0].Quantity != 1 {
		t.Fatalf("expected 1 remaining tavern_ale, got %+v", charInv)
	}
}

func TestDirectorPublishesAssetsUpdatedAfterTextPayment(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	cache := repository.NewMemoryCacheAndBroker()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	streamer := &StubStreamer{ChunkDelay: time.Millisecond}

	charID := "01JCHARDIRPAY0000000000001"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:      charID,
		WorldID: domain.DefaultWorldID,
		Name:    "無名旅人",
	})
	_, _ = repo.EnsureWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeCharacter, charID, "orion_standard", 50, 1000)

	director := NewSceneDirector(repo, cache, cache, streamer, 3, logger)
	events, cleanup, err := cache.Subscribe(ctx, "tavern-1")
	if err != nil {
		t.Fatalf("subscribe: %v", err)
	}
	defer cleanup()

	_, err = director.HandleUserMessageWithCharacter(
		ctx, "tavern-1", "player-1", "無名旅人", charID, nil,
		"我對老闆娘艾琳說：「來一碗熱湯，這 10 銅幣請收下。」",
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithCharacter: %v", err)
	}
	director.WaitBackgroundTasks()

	cw, _ := repo.GetWallet(ctx, domain.DefaultWorldID, domain.OwnerTypeCharacter, charID, "orion_standard")
	if cw.Balance != 40 {
		t.Fatalf("expected character balance 40 after paying 10 copper, got %d", cw.Balance)
	}

	var sawAssetsUpdated bool
	timeout := time.After(time.Second)
drain:
	for {
		select {
		case evt := <-events:
			if evt.Type == "assets_updated" && evt.CharacterID == charID && evt.Assets != nil {
				if len(evt.Assets.Wallets) > 0 && evt.Assets.Wallets[0].Balance == 40 {
					sawAssetsUpdated = true
					break drain
				}
			}
		case <-timeout:
			break drain
		}
	}
	if !sawAssetsUpdated {
		t.Fatalf("expected private assets_updated WS event with updated balance 40")
	}
}
