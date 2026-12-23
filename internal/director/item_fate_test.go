package director

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestItemTimeline_FullLifecycleAndSplitProvenance(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()
	charID := "01JCHARPROVENANCE000000001"

	// 1. Initial acquisition writes acquired event to world_entity_states
	gold := domain.InventoryItem{
		ID:                    "01JINVGOLDBAR0000000000001",
		WorldID:               wp.ID,
		OwnerType:             domain.OwnerTypeCharacter,
		OwnerID:               charID,
		TemplateID:            "tpl_gold_bar",
		TemplateCode:          "gold_bar",
		CanonicalName:         "Gold Bar",
		Translations:          map[string]string{"en": "Gold Bar", "zh-TW": "金塊"},
		Category:              "currency_item",
		RarityTier:            3,
		IsStackable:           true,
		IsTrackable:           true,
		Quantity:              5,
		ItemStatus:            domain.ItemStatusIntact,
		ConditionScore:        100,
		AcquiredStarTimestamp: 1000,
	}
	if err := repo.UpsertInventoryItem(ctx, gold); err != nil {
		t.Fatalf("upsert gold bar: %v", err)
	}
	states, _ := repo.ListItemEntityStates(ctx, wp.ID, gold.ID, 0)
	if len(states) != 1 || states[0].Status != domain.ItemEventAcquired {
		t.Fatalf("expected 1 acquired event, got %+v", states)
	}

	// 2. Stackable split (5 -> split 2 to NPC) appends split_out on parent + acquired on child
	splitRes, err := repo.TransferItemACID(ctx, repository.ItemTransferRequest{
		WorldID:       wp.ID,
		FromOwnerType: domain.OwnerTypeCharacter,
		FromOwnerID:   charID,
		ToOwnerType:   domain.OwnerTypeNPC,
		ToOwnerID:     "npc-innkeeper",
		InventoryID:   gold.ID,
		Quantity:      2,
		StarTimestamp: 1200,
	})
	if err != nil {
		t.Fatalf("split transfer: %v", err)
	}
	if splitRes.Item.ID == gold.ID || splitRes.Item.Quantity != 2 {
		t.Fatalf("expected new batch row with qty 2, got %+v", splitRes.Item)
	}
	parentStates, _ := repo.ListItemEntityStates(ctx, wp.ID, gold.ID, 0)
	if len(parentStates) != 2 || parentStates[1].Status != domain.ItemEventSplitOut {
		t.Fatalf("expected split_out on parent item, got %+v", parentStates)
	}
	childStates, _ := repo.ListItemEntityStates(ctx, wp.ID, splitRes.Item.ID, 0)
	if len(childStates) != 1 || childStates[0].Status != domain.ItemEventAcquired {
		t.Fatalf("expected acquired on child batch, got %+v", childStates)
	}
	if childStates[0].StatePayload["parent_inventory_id"] != gold.ID {
		t.Fatalf("expected parent_inventory_id=%s, got %+v", gold.ID, childStates[0].StatePayload)
	}

	// 3. Equip and drop with all 6 placement states + pickup
	sword := domain.InventoryItem{
		ID:                    "01JINVSWORD000000000000001",
		WorldID:               wp.ID,
		OwnerType:             domain.OwnerTypeCharacter,
		OwnerID:               charID,
		TemplateID:            "tpl_wooden_staff",
		TemplateCode:          "wooden_staff",
		CanonicalName:         "Wooden Traveling Staff",
		Translations:          map[string]string{"en": "Wooden Traveling Staff", "zh-TW": "木製旅杖"},
		Category:              "weapon",
		IsTrackable:           true,
		Quantity:              1,
		ItemStatus:            domain.ItemStatusIntact,
		ConditionScore:        100,
		AcquiredStarTimestamp: 1000,
	}
	_ = repo.UpsertInventoryItem(ctx, sword)

	if _, err := repo.ConsumeOrUseItemACID(ctx, repository.ItemUseRequest{
		WorldID:       wp.ID,
		OwnerType:     domain.OwnerTypeCharacter,
		OwnerID:       charID,
		InventoryID:   sword.ID,
		TargetStatus:  domain.ItemStatusEquipped,
		StarTimestamp: 1300,
	}); err != nil {
		t.Fatalf("use/equip item: %v", err)
	}

	gk := NewDefaultLayer1GatekeeperFull(repo, &DefaultAssetActionExtractor{}, repo, &DefaultWorldActionExtractor{}, repo, repo)
	rc := domain.RoomContext{
		RoomID:  "tavern-1",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "港邊酒館",
			LocationID:    "loc-harbor-tavern",
			StarTimestamp: 1400,
		},
	}
	speaker := &domain.PlayerCharacterContext{ID: charID, WorldID: wp.ID, CurrentStarTimestamp: 1400}

	// Drop embedded into table/post via Layer 1
	dropPlan := ChoreographyPlan{IntentType: IntentAssetAction, RoundMode: RoundModeNarratorOnly, AssetOp: AssetOpDropItem}
	dropOut := gk.ValidateRound(ctx, dropPlan, nil, rc, speaker, &wp, "我把木製旅杖插在酒館木柱上", "I wedged the wooden staff into the pillar")
	if !dropOut.AssetSettled {
		t.Fatalf("expected embedded drop settled, got %+v", dropOut)
	}
	loadedSword, _ := repo.GetInventoryItemByID(ctx, wp.ID, sword.ID)
	if loadedSword.OwnerType != domain.OwnerTypeLocation || loadedSword.PlacementState != domain.PlacementEmbedded {
		t.Fatalf("expected location+embedded placement, got owner=%s placement=%s", loadedSword.OwnerType, loadedSword.PlacementState)
	}

	// Immediate pickup before leaving -> picked_up
	rc.Scene.StarTimestamp = 1410
	speaker.CurrentStarTimestamp = 1410
	pickPlan := ChoreographyPlan{IntentType: IntentAssetAction, RoundMode: RoundModeNarratorOnly, AssetOp: AssetOpPickUpItem}
	pickOut := gk.ValidateRound(ctx, pickPlan, nil, rc, speaker, &wp, "我拔回木製旅杖撿起來", "I pick up the wooden staff")
	if !pickOut.AssetSettled {
		t.Fatalf("expected pickup settled, got %+v", pickOut)
	}

	swordStates, _ := repo.ListItemEntityStates(ctx, wp.ID, sword.ID, 0)
	if len(swordStates) < 4 {
		t.Fatalf("expected acquired -> used -> placed -> picked_up chain, got %d states", len(swordStates))
	}
	if swordStates[len(swordStates)-1].Status != domain.ItemEventPickedUp {
		t.Fatalf("expected final state picked_up, got %s", swordStates[len(swordStates)-1].Status)
	}
}

func TestLazyFate_WastelandRainRustFloorAndUntrackableDecay(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()

	// Add a harsh low-traffic wasteland location
	loc, err := repo.ResolveOrCreateLocation(ctx, wp.ID, "北境荒原", "region-frontier", 1000, &wp)
	if err != nil || loc == nil {
		t.Fatalf("create wasteland: %v", err)
	}

	// Lock heavy rain for 3 days (4320 min) starting at T=1000
	wOut := CommitWeatherTransitionWithCausality(ctx, repo, &wp, loc, "傾盆大雨", 4320, 1000, "char-1", "")
	if !wOut.Approved {
		t.Fatalf("expected heavy rain lock approved")
	}

	dropTs := int64(1000)
	// Hidden trackable blade in harsh rainy wasteland (stays hidden, weathers & rusts down to floor 15)
	blade := domain.InventoryItem{
		ID:                         "01JINVBLADE000000000000001",
		WorldID:                    wp.ID,
		OwnerType:                  domain.OwnerTypeLocation,
		OwnerID:                    loc.ID,
		CanonicalName:              "Iron Broadsword",
		Translations:               map[string]string{"en": "Iron Broadsword", "zh-TW": "鐵製闊劍"},
		Category:                   "weapon",
		IsTrackable:                true,
		Quantity:                   1,
		ItemStatus:                 domain.ItemStatusIntact,
		ConditionScore:             100,
		PlacementState:             domain.PlacementHidden,
		AcquiredStarTimestamp:      900,
		DroppedAtStarTimestamp:     &dropTs,
		LastEvaluatedStarTimestamp: &dropTs,
	}
	_ = repo.UpsertInventoryItem(ctx, blade)

	// Non-trackable hot meal left behind -> decays cleanly without world_entity_states or NPCs
	meal := domain.InventoryItem{
		ID:                         "01JINVMEAL0000000000000001",
		WorldID:                    wp.ID,
		OwnerType:                  domain.OwnerTypeLocation,
		OwnerID:                    loc.ID,
		TemplateID:                 "tpl_hot_stew",
		TemplateCode:               "hot_stew",
		CanonicalName:              "Tavern Hot Meal & Stew",
		Category:                   "consumable",
		IsTrackable:                false,
		Quantity:                   1,
		ItemStatus:                 domain.ItemStatusIntact,
		ConditionScore:             100,
		PlacementState:             domain.PlacementOnGround,
		AcquiredStarTimestamp:      900,
		DroppedAtStarTimestamp:     &dropTs,
		LastEvaluatedStarTimestamp: &dropTs,
	}
	_ = repo.UpsertInventoryItem(ctx, meal)

	// Advance 10 days (14400 min) -> heavy rain accelerates rusting, clamped at floor 15
	rc := domain.RoomContext{RoomID: "tavern-1", WorldID: wp.ID}
	spawnedCount := 0
	ResolveLocationItemFates(ctx, repo, repo, repo, repo, &rc, loc, domain.EntityStatusIntact, dropTs+14400, &wp, func(domain.NPC) {
		spawnedCount++
	})
	if spawnedCount != 0 {
		t.Fatalf("expected 0 NPCs spawned for hidden wasteland item + untrackable meal, got %d", spawnedCount)
	}

	updatedBlade, _ := repo.GetInventoryItemByID(ctx, wp.ID, blade.ID)
	if updatedBlade.ConditionScore != minConditionFloor {
		t.Fatalf("expected condition score clamped to floor %d, got %d", minConditionFloor, updatedBlade.ConditionScore)
	}
	if updatedBlade.ItemStatus != domain.ItemStatusRusty || updatedBlade.TerminatedStarTimestamp != nil {
		t.Fatalf("expected rusty non-terminated blade, got status=%s term=%v", updatedBlade.ItemStatus, updatedBlade.TerminatedStarTimestamp)
	}

	updatedMeal, _ := repo.GetInventoryItemByID(ctx, wp.ID, meal.ID)
	if updatedMeal.TerminatedStarTimestamp == nil || updatedMeal.Quantity != 0 {
		t.Fatalf("expected untrackable meal decayed/cleared, got %+v", updatedMeal)
	}
	mealStates, _ := repo.ListItemEntityStates(ctx, wp.ID, meal.ID, 0)
	if len(mealStates) != 0 {
		t.Fatalf("expected 0 world_entity_states for untrackable meal, got %d", len(mealStates))
	}
}

func TestLazyFate_SafeLocationSafekeeping(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	wp := domain.DefaultMedievalWorldPack()
	loc, _ := repo.GetLocationByID(ctx, wp.ID, "loc-harbor-tavern")
	dropTs := int64(2000)

	lantern := domain.InventoryItem{
		ID:                         "01JINVLANT0000000000000001",
		WorldID:                    wp.ID,
		OwnerType:                  domain.OwnerTypeLocation,
		OwnerID:                    loc.ID,
		TemplateID:                 "tpl_brass_lantern",
		TemplateCode:               "brass_lantern",
		CanonicalName:              "Windproof Brass Lantern",
		Translations:               map[string]string{"en": "Windproof Brass Lantern", "zh-TW": "防風銅提燈"},
		Category:                   "material",
		IsTrackable:                true,
		Quantity:                   1,
		ItemStatus:                 domain.ItemStatusIntact,
		ConditionScore:             100,
		PlacementState:             domain.PlacementOnGround,
		AcquiredStarTimestamp:      1900,
		DroppedAtStarTimestamp:     &dropTs,
		LastEvaluatedStarTimestamp: &dropTs,
	}
	_ = repo.UpsertInventoryItem(ctx, lantern)

	rc := domain.RoomContext{RoomID: "tavern-1", WorldID: wp.ID}
	ResolveLocationItemFates(ctx, repo, repo, repo, repo, &rc, loc, domain.EntityStatusIntact, dropTs+180, &wp, nil)

	updated, _ := repo.GetInventoryItemByID(ctx, wp.ID, lantern.ID)
	if updated.ItemStatus != domain.ItemStatusSafekeeping || updated.PlacementState != domain.PlacementStored {
		t.Fatalf("expected safekeeping+stored in safe tavern, got status=%s placement=%s", updated.ItemStatus, updated.PlacementState)
	}
}

func TestLazyFate_DangerousAlleySpawnsRealThiefAndMeltsAndBlocksPastPickup(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	cache := repository.NewMemoryCacheAndBroker()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	director := NewSceneDirector(repo, cache, cache, &StubStreamer{}, 2, logger)
	wp := domain.DefaultMedievalWorldPack()

	alley, err := repo.ResolveOrCreateLocation(ctx, wp.ID, "港邊暗巷", "region-port", 1000, &wp)
	if err != nil || alley == nil {
		t.Fatalf("create alley: %v", err)
	}
	if alley.SecurityLevel != domain.SecurityDangerous {
		t.Fatalf("expected dangerous security for alley, got %s", alley.SecurityLevel)
	}

	dropTs := int64(5000)
	relic := domain.InventoryItem{
		ID:                         "01JINVRELIC000000000000001",
		WorldID:                    wp.ID,
		OwnerType:                  domain.OwnerTypeLocation,
		OwnerID:                    alley.ID,
		TemplateID:                 "tpl_rune_longsword",
		TemplateCode:               "rune_longsword",
		CanonicalName:              "Faintly Glowing Rune Longsword",
		Translations:               map[string]string{"en": "Faintly Glowing Rune Longsword", "zh-TW": "微光符文長劍"},
		Category:                   "weapon",
		RarityTier:                 2,
		BaseValue:                  5000,
		IsTrackable:                true,
		Quantity:                   1,
		ItemStatus:                 domain.ItemStatusIntact,
		ConditionScore:             100,
		PlacementState:             domain.PlacementOnGround,
		AcquiredStarTimestamp:      4800,
		DroppedAtStarTimestamp:     &dropTs,
		LastEvaluatedStarTimestamp: &dropTs,
	}
	_ = repo.UpsertInventoryItem(ctx, relic)

	// 1. Evaluate 180 min later (T=5180) -> spawns 1 real Thief NPC with lifespan/6D profile & steals relic
	rc := domain.RoomContext{RoomID: "tavern-1", WorldID: wp.ID}
	var spawnedThieves []domain.NPC
	ResolveLocationItemFates(ctx, repo, repo, repo, repo, &rc, alley, domain.EntityStatusIntact, dropTs+180, &wp, func(n domain.NPC) {
		spawnedThieves = append(spawnedThieves, n)
	})
	if len(spawnedThieves) != 1 {
		t.Fatalf("expected 1 dynamically spawned thief NPC, got %d", len(spawnedThieves))
	}
	thief := spawnedThieves[0]
	if thief.AgeAtSpawn <= 0 || thief.ExpectedDeathStarTimestamp <= thief.BirthStarTimestamp || thief.PersonalityProfile == nil {
		t.Fatalf("expected full NPC lifespan and 6D personality on spawned thief, got %+v", thief)
	}
	midRelic, _ := repo.GetInventoryItemByID(ctx, wp.ID, relic.ID)
	if midRelic.OwnerType != domain.OwnerTypeNPC || midRelic.OwnerID != thief.ID || midRelic.ItemStatus != domain.ItemEventStolen {
		t.Fatalf("expected relic owned by thief %s, got %+v", thief.ID, midRelic)
	}

	// 2. Evaluate 24h later (T=5000+1440) -> thief fences & melts relic, terminating timeline
	ResolveLocationItemFates(ctx, repo, repo, repo, repo, &rc, alley, domain.EntityStatusIntact, dropTs+1440, &wp, nil)
	meltedRelic, _ := repo.GetInventoryItemByID(ctx, wp.ID, relic.ID)
	if meltedRelic.ItemStatus != domain.ItemStatusMelted || meltedRelic.TerminatedStarTimestamp == nil {
		t.Fatalf("expected relic melted and terminated, got %+v", meltedRelic)
	}

	// 3. Cross-timeline projection: Viewer at T=5030 (between drop 5000 and theft 5090) STILL sees relic on the ground!
	objsEarly, err := repo.ListLocationObjectsAt(ctx, wp.ID, alley.ID, dropTs+30, 5)
	if err != nil || len(objsEarly) != 1 || objsEarly[0].ID != relic.ID {
		t.Fatalf("expected viewer at T=5030 to still see dropped relic, got %+v (err=%v)", objsEarly, err)
	}

	// 4. Viewer at T=5030 trying to pick up relic MUST trigger Layer 1 CausalityIntervention!
	charEarly := &domain.PlayerCharacterContext{ID: "01JCHAREARLY00000000000001", WorldID: wp.ID, CurrentStarTimestamp: dropTs + 30}
	gk := NewDefaultLayer1GatekeeperFull(repo, &DefaultAssetActionExtractor{}, repo, &DefaultWorldActionExtractor{}, repo, repo)
	earlyRoom := domain.RoomContext{
		RoomID:  "alley-1",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      alley.Name,
			LocationID:    alley.ID,
			StarTimestamp: dropTs + 30,
		},
	}
	pickPlan := ChoreographyPlan{IntentType: IntentAssetAction, RoundMode: RoundModeNoReply, AssetOp: AssetOpPickUpItem}
	earlyPickOut := gk.ValidateRound(ctx, pickPlan, nil, earlyRoom, charEarly, &wp, "我撿起微光符文長劍", "I pick up the rune longsword")
	if !earlyPickOut.CausalityIntervention || earlyPickOut.Status != Layer1Deflected || earlyPickOut.AssetSettled {
		t.Fatalf("expected CausalityIntervention blocking pickup before future theft/melt, got %+v", earlyPickOut)
	}
	if len(earlyPickOut.AllowedBeats) == 0 || earlyPickOut.AllowedBeats[0].BeatType != BeatTypeNarrator {
		t.Fatalf("expected forced narrator beat on causality block, got %+v", earlyPickOut.AllowedBeats)
	}
	_ = director
}

func TestWeatherCausalityAndNPCLifelineProtection(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	cache := repository.NewMemoryCacheAndBroker()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	director := NewSceneDirector(repo, cache, cache, &StubStreamer{}, 2, logger)
	wp := domain.DefaultMedievalWorldPack()

	loc, _ := repo.GetLocationByID(ctx, wp.ID, "loc-harbor-tavern")
	tStart := domain.StarTime{Year: 1100, Month: 5, Day: 1, Hour: 8, Minute: 0}
	tStartTs := tStart.ToTimestamp()

	// 1. Player A locks heavy rain (clamped in [1440, 4320]) at T_start
	wA := CommitWeatherTransitionWithCausality(ctx, repo, &wp, loc, "傾盆大雨", 2000, tStartTs, "char-a", "")
	if !wA.Approved || wA.EstablishedWeather != "傾盆大雨" {
		t.Fatalf("expected heavy rain approved, got %+v", wA)
	}

	// 2. Player B at T_start + 120 tries via UpdateScene UI shortcut to switch to sunny -> blocked & kept rain!
	tMid := tStart.Advance(0, 0, 0, 120)
	_, err := director.UpdateScene(ctx, "tavern-1", domain.SceneSnapshot{
		WorldID:  wp.ID,
		Location: "港邊酒館",
		Weather:  "晴朗微風",
		StarTime: &tMid,
	}, "char-b")
	if err != nil {
		t.Fatalf("UpdateScene failed: %v", err)
	}
	hydrated := director.HydrateSceneForViewer(ctx, domain.SceneSnapshot{
		WorldID:  wp.ID,
		Location: "港邊酒館",
	}, tMid.ToTimestamp(), "zh-TW")
	if hydrated.Weather != "傾盆大雨" {
		t.Fatalf("expected locked weather 傾盆大雨 maintained during active window, got %q", hydrated.Weather)
	}

	// 3. After ends_at (tStart + 2001 min), weather naturally unlocks for clear sky
	tAfter := tStart.Advance(0, 0, 0, 2005)
	wAfter := CommitWeatherTransitionWithCausality(ctx, repo, &wp, loc, "晴朗微風", 180, tAfter.ToTimestamp(), "char-b", "")
	if !wAfter.Approved || wAfter.EstablishedWeather != "晴朗微風" {
		t.Fatalf("expected weather unlocked after end timestamp, got %+v", wAfter)
	}

	// 4. NPC death causality protection: A witnesses npc-innkeeper dead at Year 1110 -> B at Year 1105 CANNOT kill her!
	t1110 := domain.StarTime{Year: 1110, Month: 1, Day: 1, Hour: 12, Minute: 0}.ToTimestamp()
	t1105 := domain.StarTime{Year: 1105, Month: 1, Day: 1, Hour: 12, Minute: 0}.ToTimestamp()
	resFuture, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                wp.ID,
		EntityType:             domain.EntityTypeNPC,
		EntityID:               "npc-innkeeper",
		TargetStatus:           domain.EntityStatusDead,
		IsMajorEvent:           true,
		EffectiveStarTimestamp: t1110,
	})
	if err != nil || !resFuture.Approved {
		t.Fatalf("expected future NPC death at 1110 approved, got %+v err=%v", resFuture, err)
	}

	gk := NewDefaultLayer1GatekeeperFull(repo, &DefaultAssetActionExtractor{}, repo, &DefaultWorldActionExtractor{}, repo, repo)
	room1105 := domain.RoomContext{
		RoomID:  "tavern-1",
		WorldID: wp.ID,
		Scene:   domain.SceneSnapshot{WorldID: wp.ID, Location: "港邊酒館", StarTimestamp: t1105},
		NPCs:    wp.BuildDefaultNPCs("港邊酒館"),
	}
	killPlan := ChoreographyPlan{IntentType: IntentWorldAction, RoundMode: RoundModeNoReply, WorldOp: WorldOpEntityStateChange}
	killOut := gk.ValidateRound(ctx, killPlan, nil, room1105, &domain.PlayerCharacterContext{ID: "char-b", CurrentStarTimestamp: t1105}, &wp, "我刺殺老闆娘艾琳", "I assassinate Irene")
	if !killOut.CausalityIntervention || killOut.Status != Layer1Deflected {
		t.Fatalf("expected NPC death at 1105 blocked by 1110 causality, got %+v", killOut)
	}
	if !strings.Contains(strings.Join(killOut.FactNotes, " "), "ALIVE") && !strings.Contains(strings.Join(killOut.FactNotes, " "), "alive") {
		t.Fatalf("expected alive lifeline fact note, got %+v", killOut.FactNotes)
	}
}
