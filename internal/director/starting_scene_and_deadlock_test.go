package director_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestDefaultKnightIsAnchoredAndCustomStartingLocationExcludesTavernNPCs(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	npcs := wp.BuildDefaultNPCs("港邊酒館")
	var foundKnight *domain.NPC
	for i := range npcs {
		if npcs[i].ID == "npc-knight" {
			foundKnight = &npcs[i]
			break
		}
	}
	if foundKnight == nil {
		t.Fatalf("expected npc-knight in default world pack")
	}
	if foundKnight.Mobility != domain.NPCMobilityAnchored {
		t.Fatalf("expected npc-knight mobility to be anchored, got %q", foundKnight.Mobility)
	}

	repo := repository.NewMemoryMessageRepository()
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:               "char-forest-1",
		WorldID:          domain.DefaultWorldID,
		StartingLocation: "森林部落帳篷",
		Name:             "維亞",
	})

	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)

	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", domain.DefaultWorldID, "char-forest-1")
	if rc.Scene.Location != "森林部落帳篷" {
		t.Fatalf("expected character starting location 森林部落帳篷, got %q", rc.Scene.Location)
	}
	if len(rc.LocationHistory) != 1 || rc.LocationHistory[0] != "森林部落帳篷" {
		t.Fatalf("expected location history [森林部落帳篷], got %+v", rc.LocationHistory)
	}
	if active := rc.ActiveNPCs(); len(active) != 0 {
		t.Fatalf("expected 0 active tavern NPCs at custom forest location, got %+v", active)
	}
}

func TestOllamaStreamInlineTranslationDoesNotDeadlockSingleSlotVRAMLock(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		if req.Stream {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":   "qwen3:14b",
				"message": map[string]string{"role": "assistant", "content": "The misty forest grows quiet."},
				"done":    false,
			})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"model":   "qwen3:14b",
				"message": map[string]string{"role": "assistant", "content": ""},
				"done":    true,
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":   "qwen3:14b",
			"message": map[string]string{"role": "assistant", "content": "迷霧森林漸漸安靜下來。"},
			"done":    true,
		})
	}))
	defer srv.Close()

	mem := repository.NewMemoryCacheAndBroker()
	ollama := director.NewOllamaProvider(srv.URL+"/api/chat", "qwen3:14b", 5*time.Second, nil)
	ollama.SetVRAMLock(mem, 10*time.Second, 5*time.Second)

	router := director.NewFallbackStreamer([]director.NamedStreamer{
		{Name: "ollama", Model: "qwen3:14b", Streamer: ollama},
	}, 10*time.Second, nil)

	repo := repository.NewMemoryMessageRepository()
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:               "char-narrator-test",
		WorldID:          domain.DefaultWorldID,
		StartingLocation: "迷霧森林",
		Name:             "旅人",
	})
	d := director.NewSceneDirector(repo, mem, mem, router, 3, nil)
	d.SetCompleter(router)
	d.SetTranslator(director.NewLLMTranslator(router, nil))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	d.RegisterConnectionLocale(ctx, "tavern-1", "conn-zh", "zh-TW")

	events, cleanup, err := mem.Subscribe(ctx, "tavern-1")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer cleanup()

	msgs, err := d.HandleUserMessageWithLocale(ctx, "tavern-1", "u1", "旅人", "char-narrator-test", nil, "我環顧四周的樹木。", "zh-TW")
	if err != nil {
		t.Fatalf("expected turn to complete without VRAM deadlock, got error: %v", err)
	}
	if len(msgs) == 0 {
		t.Fatalf("expected narrator message to be generated")
	}

	gotEnd := false
	gotTransReady := false
	timeout := time.After(2 * time.Second)
	for !gotEnd || !gotTransReady {
		select {
		case evt := <-events:
			if evt.Type == "message.stream.end" && evt.SenderType == domain.SenderNarrator {
				gotEnd = true
			}
			if evt.Type == "message.translation.ready" && evt.Locale == "zh-TW" && evt.Content != "" {
				gotTransReady = true
			}
		case <-timeout:
			t.Fatalf("timed out waiting for narrator stream end (%v) and async zh-TW translation (%v)", gotEnd, gotTransReady)
		}
	}
}

func TestAvatarPromptWidensFramingForWeaponsAndStripsArmorBiasForTribalUnarmored(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	wp.VisualPipeline.BasePositive = "realistic medieval photography portrait, upper body portrait, authentic historical medieval fabric and leather textures, natural lighting"
	seed := "sun-tanned tribal female warrior, unarmored, holding a curved sword and wooden shield, alert expression"

	prompt := director.BuildAvatarVisualPromptWithWorld(seed, "", &wp)
	if !containsSubstring(prompt, "full-body standing portrait") {
		t.Fatalf("expected full-body standing portrait for NPC, got %q", prompt)
	}
	if containsSubstring(prompt, "authentic historical medieval fabric and leather textures") {
		t.Fatalf("expected generic fabric/leather armor bias to be stripped for unarmored tribal warrior, got %q", prompt)
	}
}

func TestFullBodyPresetAndDynamicSceneBackgroundInjection(t *testing.T) {
	w, h := director.ResolveVisualDimensions(director.VisualPresetFullBody, 0, 0)
	if w != 768 || h != 1344 {
		t.Fatalf("expected VisualPresetFullBody 768x1344, got %dx%d", w, h)
	}

	wp := domain.DefaultMedievalWorldPack()
	seed := "tall bronze-scaled dragonborn warrior with long tail, amber eyes"
	delta := "wearing battered steel pauldrons, carrying a greatsword"
	scene := domain.SceneSnapshot{
		Location:       "港邊酒館",
		Weather:        "細雨綿綿",
		TimeOfDay:      "夜晚",
		LocationStatus: domain.EntityStatusIntact,
	}
	prompt := director.BuildAvatarVisualPromptWithScene(seed, delta, &scene, "", &wp)
	for _, want := range []string{"full-body standing portrait", "background setting:", "tavern", "rainfall", "moonlit"} {
		if !containsSubstring(prompt, want) {
			t.Fatalf("expected prompt to contain %q, got %q", want, prompt)
		}
	}
}

func TestLocationVisualPromptNeverIncludesPortraitKeywordsAndCompanionCanDepart(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	loc := &domain.Location{
		ID:               "loc-harbor-street",
		Name:             "港邊街道",
		VisualSeedPrompt: "wide establishing architectural photograph of a cobblestone medieval harbor street, timber facades, wooden docks",
	}
	scene := domain.SceneSnapshot{Location: "港邊街道", Weather: "晴朗微風", TimeOfDay: "清晨"}
	visPrompt := director.BuildSceneStateVisualPromptWithWorld(loc, domain.EntityStatusIntact, scene, &wp)
	for _, bad := range []string{"upper body portrait", "sharp focus on eyes", "realistic skin texture", "photography portrait", "no portrait", "no face", "no people", "no humans"} {
		if containsSubstring(visPrompt, bad) {
			t.Fatalf("location visual prompt must NOT contain portrait/human keyword %q, got %q", bad, visPrompt)
		}
	}
	if !containsSubstring(visPrompt, "uninhabited scenery") {
		t.Fatalf("expected location visual prompt to enforce uninhabited scenery, got %q", visPrompt)
	}

	// Verify companion NPC can be dismissed via departed_npc_ids and stops following on transition
	rc := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊街道", Weather: "晴朗微風"},
		NPCs: []domain.NPC{
			{ID: "npc-knight", Name: "流浪劍士・雷恩", Mobility: domain.NPCMobilityCompanion, HomeLocation: "港邊酒館", Location: "港邊街道", IsActive: true, IsEngaged: true},
			{ID: "npc-guard-1", Name: "紅亞", Mobility: domain.NPCMobilityCompanion, HomeLocation: "森林部落", Location: "港邊街道", IsActive: true, IsEngaged: true},
		},
	}
	delta := &director.SceneTransitionDelta{
		IsTransition:   true,
		Location:       "市場",
		DepartedNPCIDs: []string{"npc-knight"},
	}
	cal := domain.DefaultCalendars()["orion"]
	director.ApplySceneTransitionToRoomWithWorld(&rc, delta, "你快去你的碼頭吧，我們往市場走", 0, cal, false, &wp)

	active := rc.ActiveNPCs()
	if len(active) != 1 || active[0].ID != "npc-guard-1" {
		t.Fatalf("expected dismissed npc-knight to leave party and only npc-guard-1 remain active, got %+v", active)
	}
	if rc.NPCs[0].Mobility != domain.NPCMobilityAnchored {
		t.Fatalf("expected dismissed npc-knight mobility downgraded to anchored, got %q", rc.NPCs[0].Mobility)
	}
}

func TestHandleUserMessageWithStagedSceneAppliesWeatherTimeAndLocationAtomically(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	startTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:                   "char-staged-1",
		WorldID:              domain.DefaultWorldID,
		StartingLocation:     "港邊酒館",
		Name:                 "旅人",
		StartingStarTime:     &startTime,
		CurrentStarTime:      &startTime,
		CurrentStarTimestamp: startTime.ToTimestamp(),
	})

	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)

	nextTime := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 9, Minute: 0}
	staged := &domain.SceneSnapshot{
		Location: "港邊大街",
		Weather:  "細雨綿綿",
		StarTime: &nextTime,
	}

	msgs, err := d.HandleUserMessageWithScene(
		context.Background(),
		"tavern-1",
		"u-staged",
		"無名旅人",
		"char-staged-1",
		nil,
		"我用完餐了，看向大街。",
		"zh-TW",
		staged,
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithScene failed: %v", err)
	}
	if len(msgs) == 0 || msgs[0].SenderType != domain.SenderNarrator {
		t.Fatalf("expected narrator beat for staged scene change, got %+v", msgs)
	}

	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-1", domain.DefaultWorldID, "char-staged-1")
	if rc.Scene.Location != "港邊大街" {
		t.Fatalf("expected updated location 港邊大街, got %q", rc.Scene.Location)
	}
	if rc.Scene.Weather != "細雨綿綿" {
		t.Fatalf("expected updated weather 細雨綿綿, got %q", rc.Scene.Weather)
	}
	if rc.Scene.StarTime == nil || rc.Scene.StarTime.Hour != 9 {
		t.Fatalf("expected updated star_time hour=9, got %+v", rc.Scene.StarTime)
	}
}

func TestAppearanceSeedPromptEnforcesGenderWhenLLMOmittedIt(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	npc := domain.NPC{
		ID:                   "npc-kaya",
		Name:                 "女戰士・卡雅",
		Race:                 "人類",
		AppearanceSummary:    "小麥色皮膚，體格精實，未穿上衣，腰間佩帶彎刀，神情冷靜。",
		AppearanceSeedPrompt: "Wheat-colored skin, athletic build, bare-chested, wearing a curved blade at the waist, calm expression, tribal warrior attire.",
	}
	seed := director.BuildDefaultAppearanceSeedPromptWithWorld(npc, &wp)
	if !containsSubstring(seed, "female") || !containsSubstring(seed, "woman") {
		t.Fatalf("expected gender-enforced seed prompt with female woman, got %q", seed)
	}

	sanitized := director.SanitizeVisualPositivePrompt("female human woman, 28-year-old, in her thirties, age 34, wheat-colored skin, athletic build")
	for _, bad := range []string{"28", "thirties", "34", "age"} {
		if containsSubstring(sanitized, bad) {
			t.Fatalf("expected age phrase %q stripped from visual_prompt, got %q", bad, sanitized)
		}
	}
}

func containsSubstring(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
