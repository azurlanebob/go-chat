package director_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	httpapi "github.com/azurlanebob/go-chat/internal/http"
	"github.com/azurlanebob/go-chat/internal/repository"
	"github.com/azurlanebob/go-chat/internal/service"
)

func TestBOB37_TravelCalculationSprintCooldownAndCarriageCap(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	// 1. 50 km walking: daily limit 35 km -> includes rest breaks + 1 overnight camp (+480m)
	walk50 := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters: 50000,
		TravelMode:     domain.TravelModeWalk,
		TerrainType:    "road",
		WorldPack:      &wp,
	})
	if walk50.OvernightCampCount != 1 {
		t.Fatalf("expected 1 overnight camp for 50km walk, got %d", walk50.OvernightCampCount)
	}
	if walk50.TotalMinutes < 1100 {
		t.Fatalf("expected > 1100 total minutes for 50km walk with rest+overnight, got %d", walk50.TotalMinutes)
	}

	// 2. Normal horse +50% sprint: 300 m/min * 1.5 = 450 m/min for 30 min = 13.5 km
	horseShortSprint := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters:  13500,
		TravelMode:      domain.TravelModeHorse,
		TerrainType:     "road",
		SprintRequested: true,
		WorldPack:       &wp,
	})
	if !horseShortSprint.SprintApplied || horseShortSprint.SprintMinutes != 30 || horseShortSprint.TotalMinutes != 30 {
		t.Fatalf("expected 30m sprint covering 13.5km, got %+v", horseShortSprint)
	}

	// 3. Horse in 1-day cooldown cannot sprint
	horseCooldown := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters:       13500,
		TravelMode:           domain.TravelModeHorse,
		TerrainType:          "road",
		SprintRequested:      true,
		SprintCooldownActive: true,
		WorldPack:            &wp,
	})
	if horseCooldown.SprintApplied || !horseCooldown.BlockedSprint {
		t.Fatalf("expected sprint blocked during cooldown, got %+v", horseCooldown)
	}
	if horseCooldown.TotalMinutes <= 30 {
		t.Fatalf("expected normal cruise speed slower than sprint, got %d", horseCooldown.TotalMinutes)
	}

	// 4. Carriage pulled by 300 m/min horse capped at <= 75% (225 m/min)
	carriagePlan := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
		DistanceMeters:        10000,
		TravelMode:            domain.TravelModeCarriage,
		BaseSpeedMPerMin:      300,
		VehicleMaxSafeMPerMin: 270,
		TerrainType:           "road",
		SprintRequested:       true,
		HasVehicle:            true,
		WorldPack:             &wp,
	})
	// 10000 / 225 = 45 min (cannot reach 450 m/min horse sprint!)
	if carriagePlan.TotalMinutes < 44 {
		t.Fatalf("expected carriage sprint capped at 75%% horse speed (>=44 min for 10km), got %d", carriagePlan.TotalMinutes)
	}
}

func TestBOB37_CreatureSpeedVarianceAndDistinctHorseCoreference(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	p1 := domain.RollCreatureMobilityProfile("馬", "棕馬", "npc-horse-brown-1", &wp)
	p2 := domain.RollCreatureMobilityProfile("馬", "黑馬", "npc-horse-black-2", &wp)
	if !p1.IsMountable || p1.BaseSpeedMPerMin < 270 || p1.BaseSpeedMPerMin > 330 {
		t.Fatalf("expected horse speed within 300±10%% [270..330], got %+v", p1)
	}
	if p1.BaseSpeedMPerMin == p2.BaseSpeedMPerMin {
		// Re-check with another distinct seed to ensure variance produces non-identical speeds
		p3 := domain.RollCreatureMobilityProfile("馬", "白馬", "npc-horse-white-99", &wp)
		if p1.BaseSpeedMPerMin == p3.BaseSpeedMPerMin {
			t.Fatalf("expected deterministic ±10%% speed variance across distinct horses, got identical %d", p1.BaseSpeedMPerMin)
		}
	}

	// Two distinct horses ("棕馬" and "黑馬") must spawn as 2 separate NPCs instead of merging on race="馬"
	rc := domain.RoomContext{
		RoomID:  "road-1",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "一般道路",
			StarTimestamp: domain.DefaultStarTime().ToTimestamp(),
		},
	}
	delta := &director.SceneTransitionDelta{
		IsTransition: false,
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "棕馬",
				Race:              "馬",
				EntityKind:        domain.NPCEntityKindCreature,
				CanSpeak:          domain.BoolPtr(false),
				AppearanceSummary: "毛色棗棕的健壯乘馬",
			},
			{
				Name:              "黑馬",
				Race:              "馬",
				EntityKind:        domain.NPCEntityKindCreature,
				CanSpeak:          domain.BoolPtr(false),
				AppearanceSummary: "毛色烏黑的駿馬",
			},
		},
	}
	_, spawned, _ := director.ApplySceneTransitionToRoomWithWorld(&rc, delta, "牽出棕馬和黑馬", rc.Scene.StarTimestamp, wp.CalendarByID("orion"), false, &wp)
	if len(spawned) != 2 {
		t.Fatalf("expected 2 distinct horses spawned, got %d (%+v)", len(spawned), spawned)
	}
	if spawned[0].MobilityProfile == nil || spawned[1].MobilityProfile == nil {
		t.Fatalf("expected both spawned horses to have rolled MobilityProfile")
	}
}

func TestBOB37_FuzzyRegionLongDistanceRoadAndMultiZoneCreation(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, nil, 3, nil)
	wp := domain.DefaultMedievalWorldPack()
	nowST := domain.DefaultStarTime()
	charID := "01JCHARBOB37TEST0000000001"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		StartingLocation:     "港邊酒館",
		PosX:                 0,
		PosY:                 0,
		PosZ:                 0,
		LastHeading:          "north",
		TravelMode:           domain.TravelModeWalk,
		Name:                 "無名旅人",
		StartingStarTime:     &nowST,
		CurrentStarTime:      &nowST,
		CurrentStarTimestamp: nowST.ToTimestamp(),
	})

	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, charID)

	// 1. Fuzzy macro region arrival ("來到黑暗森林" and "我去了黑暗森林") -> enters outskirts sector 1, NOT single giant "黑暗森林"
	out1 := d.ProcessNarrativeSpatialTravel(ctx, &rc, &domain.PlayerCharacterContext{ID: charID}, "我往東北來到黑暗森林", director.TimeIntent{}, &wp)
	if !out1.Moved || out1.NewLocation == nil {
		t.Fatalf("expected fuzzy macro region arrival to enter outskirts sector 1")
	}
	if out1.NewLocation.Name == "黑暗森林" || out1.NewLocation.Subtitle != "外圍 1 區" {
		t.Fatalf("expected outskirts sector 1 with subtitle, got name=%q sub=%q", out1.NewLocation.Name, out1.NewLocation.Subtitle)
	}
	intentWent := director.ParseTravelDistanceIntent("我去了黑暗森林", &wp)
	if intentWent.FuzzyMacroRegion != "黑暗森林" {
		t.Fatalf("expected '我去了黑暗森林' to detect FuzzyMacroRegion='黑暗森林', got %q", intentWent.FuzzyMacroRegion)
	}

	// 2. Long distance travel across 50 km north -> advances coordinates, time, and creates Normal Road at landing point
	rc.Scene.PosX = 0
	rc.Scene.PosY = 20000
	rc.Scene.Location = "一般道路"
	rc.Scene.LocationID = ""
	out2 := d.ProcessNarrativeSpatialTravel(ctx, &rc, &domain.PlayerCharacterContext{ID: charID}, "我往北走了50公里", director.TimeIntent{}, &wp)
	if !out2.Moved || !out2.TimeUpdated || out2.NewLocation == nil {
		t.Fatalf("expected 50km walk to move coordinates, update time, and create landing location, got %+v", out2)
	}
	if rc.Scene.PosY != 70000 {
		t.Fatalf("expected PosY=70000 after walking 50km north from 20000, got %d", rc.Scene.PosY)
	}
	if out2.NewLocation.Name != "一般道路" {
		t.Fatalf("expected landing in empty expanse to create 一般道路, got %q", out2.NewLocation.Name)
	}

	// 3. Multi-zone creation with forbidden concept rejection
	_, _, err := d.CreateMultiZoneFromDescription(ctx, wp.ID, "荒野", "這裡有虎式坦克", 0, 0, 0, nowST.ToTimestamp(), &wp)
	if err == nil {
		t.Fatalf("expected forbidden concept in location description to be rejected")
	}
	entry, zones, err := d.CreateMultiZoneFromDescription(ctx, wp.ID, "蒼翠密林", "包含 1區、2區、黑暗湖 與 遺跡", 5000, 5000, 0, nowST.ToTimestamp(), &wp)
	if err != nil || entry == nil || len(zones) != 4 {
		t.Fatalf("expected 4 collision-free zones created, got len=%d err=%v", len(zones), err)
	}
}

func TestBOB37_BuildingLifecycleTenancyMapAPIAndCircleMeetingTime(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	broker := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, broker, broker, nil, 3, nil)
	wp := domain.DefaultMedievalWorldPack()

	// Seed Era 2 tenancy on loc-harbor-tavern at Star Year 1120 (Tavern -> Forge)
	st1120 := domain.StarTime{Year: 1120, Month: 1, Day: 1, Hour: 0, Minute: 0}
	ts1120 := st1120.ToTimestamp()
	_, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                wp.ID,
		EntityType:             domain.EntityTypeLocationTenancy,
		EntityID:               "loc-harbor-tavern",
		TargetStatus:           "active",
		StatePayload:           map[string]any{"business_type": "blacksmith", "name": "海風打鐵鋪", "canonical_name": "Sea Breeze Forge", "map_icon": "⚒️"},
		SummaryEN:              "Converted to Sea Breeze Forge",
		SummaryOriginal:        "頂讓改裝為海風打鐵鋪",
		EffectiveStarTime:      &st1120,
		EffectiveStarTimestamp: ts1120,
	})
	if err != nil {
		t.Fatalf("failed to seed tenancy era: %v", err)
	}

	// HTTP /v1/worlds/{worldId}/map causality test
	hotPath := service.NewHotPathService(repo, broker, nil)
	h := httpapi.NewHandler(hotPath, d, broker, nil)
	router := h.Routes()

	// T = Star Year 400: Harbor Tavern not built yet -> absent from map; Misty Forest IS present
	ts400 := domain.StarTime{Year: 400, Month: 1, Day: 1, Hour: 8, Minute: 0}.ToTimestamp()
	req400 := httptest.NewRequest(http.MethodGet, "/v1/worlds/world_medieval/map?locale=zh-TW&as_of_star_timestamp="+itoa64(ts400), nil)
	rec400 := httptest.NewRecorder()
	router.ServeHTTP(rec400, req400)
	if rec400.Code != http.StatusOK {
		t.Fatalf("expected 200 on map, got %d: %s", rec400.Code, rec400.Body.String())
	}
	if strings.Contains(rec400.Body.String(), "loc-harbor-tavern") {
		t.Fatalf("expected unbuilt tavern absent at Star Year 400, got %s", rec400.Body.String())
	}
	if !strings.Contains(rec400.Body.String(), "loc-misty-forest") {
		t.Fatalf("expected natural Misty Forest present at Star Year 400")
	}

	// T = Star Year 1100: Harbor Tavern shows 🍺
	ts1100 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}.ToTimestamp()
	req1100 := httptest.NewRequest(http.MethodGet, "/v1/worlds/world_medieval/map?locale=zh-TW&as_of_star_timestamp="+itoa64(ts1100), nil)
	rec1100 := httptest.NewRecorder()
	router.ServeHTTP(rec1100, req1100)
	if !strings.Contains(rec1100.Body.String(), "港邊酒館") || !strings.Contains(rec1100.Body.String(), "🍺") {
		t.Fatalf("expected tavern icon 🍺 at Year 1100, got %s", rec1100.Body.String())
	}

	// T = Star Year 1125: Same shell projects ⚒️ 海風打鐵鋪
	ts1125 := domain.StarTime{Year: 1125, Month: 1, Day: 1, Hour: 12, Minute: 0}.ToTimestamp()
	req1125 := httptest.NewRequest(http.MethodGet, "/v1/worlds/world_medieval/map?locale=zh-TW&as_of_star_timestamp="+itoa64(ts1125), nil)
	rec1125 := httptest.NewRecorder()
	router.ServeHTTP(rec1125, req1125)
	if !strings.Contains(rec1125.Body.String(), "海風打鐵鋪") || !strings.Contains(rec1125.Body.String(), "⚒️") {
		t.Fatalf("expected forge tenancy ⚒️ at Year 1125, got %s", rec1125.Body.String())
	}

	// POST /v1/worlds/world_medieval/travel-estimate to Royal Magic Tower (~48km away)
	estBody, _ := json.Marshal(director.TravelEstimateRequest{
		RoomID:           "tavern-1",
		TargetLocationID: "loc-royal-magic-tower",
		Locale:           "zh-TW",
	})
	estReq := httptest.NewRequest(http.MethodPost, "/v1/worlds/world_medieval/travel-estimate", bytes.NewReader(estBody))
	estRec := httptest.NewRecorder()
	router.ServeHTTP(estRec, estReq)
	if estRec.Code != http.StatusOK || !strings.Contains(estRec.Body.String(), `"requires_confirmation":true`) {
		t.Fatalf("expected travel estimate confirmation required for Royal Magic Tower, got %d: %s", estRec.Code, estRec.Body.String())
	}

	// Circle meeting time calculation: 800m apart at 80 m/min = +10 min sync, zero-jargon narration
	st1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: "charA", WorldID: wp.ID, StartingLocation: "迷霧森林",
		PosX: 1400, PosY: 2000, PosZ: 20, TravelMode: domain.TravelModeWalk,
		StartingStarTime: &st1, CurrentStarTime: &st1, CurrentStarTimestamp: st1.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: "charB", WorldID: wp.ID, StartingLocation: "迷霧森林",
		PosX: 2200, PosY: 2000, PosZ: 20, TravelMode: domain.TravelModeWalk,
		StartingStarTime: &st1, CurrentStarTime: &st1, CurrentStarTimestamp: st1.ToTimestamp(),
	})
	d.RegisterPresence(ctx, "forest-1", "conn-a", "charA")
	d.RegisterPresence(ctx, "forest-1", "conn-b", "charB")
	inv, err := d.SendCircleInvite(ctx, "forest-1", "charA", "charB", "嗨，林裡見！", "zh-TW")
	if err != nil || inv == nil {
		t.Fatalf("expected SendCircleInvite success, got err=%v", err)
	}
	circle, err := d.AcceptCircleInvite(ctx, "forest-1", "charB", inv.ID)
	if err != nil || circle == nil {
		t.Fatalf("expected AcceptCircleInvite success, got err=%v", err)
	}
	if circle.SyncStarTs <= st1.ToTimestamp() {
		t.Fatalf("expected SyncStarTs advanced by travel_minutes (> %d), got %d", st1.ToTimestamp(), circle.SyncStarTs)
	}
	msgs, _ := repo.FetchCursorPageForCharacter(ctx, "forest-1", "charB", "", 10, circle.SyncStarTs)
	for _, m := range msgs {
		if m.SenderType == domain.SenderNarrator && (strings.Contains(m.Content, "分鐘") || strings.Contains(m.Content, "公尺")) {
			t.Fatalf("meeting narration must not expose minutes or meters numbers, got %q", m.Content)
		}
	}
}

func TestBOB37_UpdateSceneDirectMoveCalculatesTravelTime(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	broker := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, broker, broker, nil, 3, nil)
	wp := domain.DefaultMedievalWorldPack()

	startST := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	startTs := startST.ToTimestamp()
	charID := "01JCHARBOB37DIRECTMOVE001"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charID, WorldID: wp.ID, StartingLocation: "港邊酒館",
		PosX: 0, PosY: 0, PosZ: 0, TravelMode: domain.TravelModeWalk,
		StartingStarTime: &startST, CurrentStarTime: &startST, CurrentStarTimestamp: startTs,
	})

	// Direct map move to Royal Magic Tower (~48.4 km away), even if client echoes old StarTime -> must compute walk travel time & advance StarTimestamp
	_, err := d.UpdateScene(ctx, "tavern-1", domain.SceneSnapshot{
		WorldID:    wp.ID,
		LocationID: "loc-royal-magic-tower",
		Location:   "王都魔法塔",
		StarTime:   &startST,
	}, charID)
	if err != nil {
		t.Fatalf("UpdateScene direct move failed: %v", err)
	}

	updatedScene := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", wp.ID, charID).Scene
	if updatedScene.LocationID != "loc-royal-magic-tower" || updatedScene.PosX != 45000 || updatedScene.PosY != 18000 {
		t.Fatalf("expected arrival at Royal Magic Tower (45000,18000), got id=%q (%d,%d)", updatedScene.LocationID, updatedScene.PosX, updatedScene.PosY)
	}
	elapsed := updatedScene.StarTimestamp - startTs
	if elapsed < 1000 {
		t.Fatalf("expected > 1000 minutes (walk + rest + overnight camp) for 48km direct move, got %d", elapsed)
	}
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}
