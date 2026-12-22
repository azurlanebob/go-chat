package director

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

type stubSceneVisualGenerator struct {
	mu       sync.Mutex
	requests []AvatarGenerateRequest
}

func (s *stubSceneVisualGenerator) GenerateAvatar(_ context.Context, req AvatarGenerateRequest) (AvatarGenerateResult, error) {
	s.mu.Lock()
	s.requests = append(s.requests, req)
	s.mu.Unlock()
	return AvatarGenerateResult{
		ImageBytes:  []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00},
		ContentType: "image/png",
	}, nil
}

type stubTimelineUploader struct {
	mu   sync.Mutex
	keys []string
}

func (u *stubTimelineUploader) PutObject(_ context.Context, objectKey, _ string, _ []byte) (string, error) {
	u.mu.Lock()
	u.keys = append(u.keys, objectKey)
	u.mu.Unlock()
	return "https://cdn.azurlane.uk/" + objectKey, nil
}

func TestWorldTimeline_BidirectionalCausalityParadoxAndRebuild(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	gk := NewDefaultLayer1GatekeeperWithTimeline(nil, nil, repo, &DefaultWorldActionExtractor{})
	wp := domain.DefaultMedievalWorldPack()

	tToday := domain.StarTime{Year: 1100, Month: 5, Day: 10, Hour: 20, Minute: 0}
	tYesterday := domain.StarTime{Year: 1100, Month: 5, Day: 9, Hour: 20, Minute: 0}
	tLater := domain.StarTime{Year: 1100, Month: 5, Day: 15, Hour: 10, Minute: 0}
	tAfterRebuild := domain.StarTime{Year: 1100, Month: 6, Day: 1, Hour: 12, Minute: 0}

	basePlan := ChoreographyPlan{
		IntentType:    IntentWorldAction,
		RoundMode:     RoundModeNoReply, // verify Layer 1 guarantees narrator beat on intervention/rejection
		ElapsedBucket: ElapsedActivity,
		WorldOp:       WorldOpEntityStateChange,
	}

	makeRoom := func(st domain.StarTime) domain.RoomContext {
		norm := st.Normalize()
		return domain.RoomContext{
			RoomID:  "tavern-1",
			WorldID: wp.ID,
			Scene: domain.SceneSnapshot{
				WorldID:       wp.ID,
				Location:      "港邊酒館",
				Weather:       "晴朗微風",
				TimeOfDay:     norm.TimeOfDay(),
				StarTime:      &norm,
				StarTimestamp: norm.ToTimestamp(),
			},
		}
	}

	charA := &domain.PlayerCharacterContext{ID: "char-a", WorldID: wp.ID, CurrentStarTime: &tToday, CurrentStarTimestamp: tToday.ToTimestamp()}
	charB := &domain.PlayerCharacterContext{ID: "char-b", WorldID: wp.ID, CurrentStarTime: &tYesterday, CurrentStarTimestamp: tYesterday.ToTimestamp()}

	// 1. Player A burns Harbor Tavern at T_A (today) -> approved & persisted as ruins
	outBurnToday := gk.ValidateRound(ctx, basePlan, nil, makeRoom(tToday), charA, &wp, "我放火燒毀港邊酒館", "I set fire and burn down the Harbor Tavern")
	if !outBurnToday.WorldStateUpdated || outBurnToday.UpdatedEntityState == nil {
		t.Fatalf("expected burning tavern today to succeed, got %+v", outBurnToday)
	}
	if outBurnToday.UpdatedEntityState.Status != domain.EntityStatusRuins {
		t.Fatalf("expected status ruins, got %q", outBurnToday.UpdatedEntityState.Status)
	}
	if outBurnToday.UpdatedEntityState.PrerequisiteStatus != domain.EntityStatusIntact {
		t.Fatalf("expected prerequisite intact, got %q", outBurnToday.UpdatedEntityState.PrerequisiteStatus)
	}

	// 2. Player B at T_B < T_A (yesterday) tries to burn Harbor Tavern early -> CAUSALITY INTERVENTION!
	outParadox := gk.ValidateRound(ctx, basePlan, nil, makeRoom(tYesterday), charB, &wp, "我點燃火把燒毀港邊酒館", "I burn down the Harbor Tavern")
	if !outParadox.CausalityIntervention || outParadox.WorldStateUpdated || outParadox.Status != Layer1Deflected {
		t.Fatalf("expected causality intervention deflection for yesterday paradox, got %+v", outParadox)
	}
	if len(outParadox.AllowedBeats) == 0 || outParadox.AllowedBeats[0].BeatType != BeatTypeNarrator {
		t.Fatalf("expected causality intervention to force at least narrator beat, got %+v", outParadox.AllowedBeats)
	}
	joinedNotes := strings.Join(outParadox.FactNotes, "\n")
	if !strings.Contains(joinedNotes, "突降傾盆大雨") {
		t.Fatalf("expected WorldPack causality_intervention_style in FactNotes, got %s", joinedNotes)
	}

	// 3. Player B at T_C >= T_A claims tavern is bustling/intact -> First-Write-Wins rejects contradiction!
	charLater := &domain.PlayerCharacterContext{ID: "char-b", WorldID: wp.ID, CurrentStarTime: &tLater, CurrentStarTimestamp: tLater.ToTimestamp()}
	outContradict := gk.ValidateRound(ctx, basePlan, nil, makeRoom(tLater), charLater, &wp, "港邊酒館現在生意興隆、燈火通明", "The Harbor Tavern is bustling and lively")
	if outContradict.WorldStateUpdated || !outContradict.WorldStateRejected {
		t.Fatalf("expected past contradiction to be rejected, got %+v", outContradict)
	}
	if !strings.Contains(strings.Join(outContradict.FactNotes, " "), "ruins") {
		t.Fatalf("expected FactNotes to report established ruins state, got %+v", outContradict.FactNotes)
	}

	// 4. Legitimate rebuild flow at T_C > T_A: ruins -> rebuilding -> rebuilt
	outRebuilding := gk.ValidateRound(ctx, basePlan, nil, makeRoom(tLater), charLater, &wp, "木匠們開始重建港邊酒館", "Carpenters start rebuilding the Harbor Tavern")
	if !outRebuilding.WorldStateUpdated || outRebuilding.UpdatedEntityState.Status != domain.EntityStatusRebuilding {
		t.Fatalf("expected ruins -> rebuilding to succeed, got %+v", outRebuilding)
	}

	charRebuildDone := &domain.PlayerCharacterContext{ID: "char-b", WorldID: wp.ID, CurrentStarTime: &tAfterRebuild, CurrentStarTimestamp: tAfterRebuild.ToTimestamp()}
	outRebuilt := gk.ValidateRound(ctx, basePlan, nil, makeRoom(tAfterRebuild), charRebuildDone, &wp, "港邊酒館重建落成重新開張", "The Harbor Tavern is rebuilt and reopened")
	if !outRebuilt.WorldStateUpdated || outRebuilt.UpdatedEntityState.Status != domain.EntityStatusRebuilt {
		t.Fatalf("expected rebuilding -> rebuilt to succeed, got %+v", outRebuilt)
	}
}

func TestWorldTimeline_ConcurrentFirstWriteWins(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	ts := domain.StarTime{Year: 1100, Month: 6, Day: 1, Hour: 12, Minute: 0}.ToTimestamp()

	var wg sync.WaitGroup
	successes := 0
	contradictions := 0
	var mu sync.Mutex

	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			res, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
				WorldID:                domain.DefaultWorldID,
				EntityType:             domain.EntityTypeLocation,
				EntityID:               "loc-harbor-tavern",
				TargetStatus:           domain.EntityStatusRuins,
				PrerequisiteStatus:     domain.EntityStatusIntact,
				SummaryEN:              "Tavern burned down.",
				IsMajorEvent:           true,
				EffectiveStarTimestamp: ts,
			})
			if err != nil {
				t.Errorf("unexpected error: %v", err)
				return
			}
			mu.Lock()
			if res.Approved && res.State != nil {
				successes++
			} else if res.PastContradiction {
				contradictions++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()

	if successes != 1 || contradictions != 5 {
		t.Fatalf("expected exactly 1 first-write winner and 5 rejections, got successes=%d contradictions=%d", successes, contradictions)
	}
}

func TestWorldTimeline_NPCLazyGoalAndLocationVisualCausality(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	cache := repository.NewMemoryCacheAndBroker()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	director := NewSceneDirector(repo, cache, cache, &StubStreamer{}, 2, logger)

	gen := &stubSceneVisualGenerator{}
	uploader := &stubTimelineUploader{}
	director.SetAvatarPipeline(gen, uploader, 40, 0)
	director.SetLocationVisualsEnabled(true)

	tEarly := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	tEvent := domain.StarTime{Year: 1100, Month: 5, Day: 10, Hour: 20, Minute: 0}

	// Save two characters at different timelines
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-early",
		WorldID:              domain.DefaultWorldID,
		Name:                 "EarlyTraveler",
		CurrentStarTime:      &tEarly,
		CurrentStarTimestamp: tEarly.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-late",
		WorldID:              domain.DefaultWorldID,
		Name:                 "Arsonist",
		CurrentStarTime:      &tEvent,
		CurrentStarTimestamp: tEvent.ToTimestamp(),
	})

	earlyTs := tEarly.ToTimestamp()
	// Drop one visible item and one hidden item at loc-harbor-tavern at tEarly
	_ = repo.UpsertInventoryItem(ctx, domain.InventoryItem{
		ID:                     "inv-visible-sword",
		WorldID:                domain.DefaultWorldID,
		OwnerType:              domain.OwnerTypeLocation,
		OwnerID:                "loc-harbor-tavern",
		CanonicalName:          "Steel Longsword",
		Translations:           map[string]string{"en": "Steel Longsword", "zh-TW": "精鋼長劍"},
		Quantity:               1,
		ItemStatus:             domain.ItemStatusIntact,
		PlacementState:         domain.PlacementOnGround,
		DroppedAtStarTimestamp: &earlyTs,
	})
	_ = repo.UpsertInventoryItem(ctx, domain.InventoryItem{
		ID:                     "inv-hidden-dagger",
		WorldID:                domain.DefaultWorldID,
		OwnerType:              domain.OwnerTypeLocation,
		OwnerID:                "loc-harbor-tavern",
		CanonicalName:          "Hidden Dagger",
		Quantity:               1,
		ItemStatus:             domain.ItemStatusIntact,
		PlacementState:         domain.PlacementHidden,
		DroppedAtStarTimestamp: &earlyTs,
	})

	// Burn tavern at tEvent via SceneDirector round
	_, err := director.HandleUserMessageWithLocale(ctx, "tavern-1", "p-late", "旅人", "char-late", &domain.VisibilityProfile{}, "我放火燒毀港邊酒館", "zh-TW")
	if err != nil {
		t.Fatalf("handle user message failed: %v", err)
	}
	director.WaitBackgroundTasks()

	// Verify NPC master row short_term_goal was NOT mutated (no future spoiler on npcs table)
	rc := director.GetOrDefaultRoom("tavern-1")
	for _, npc := range rc.NPCs {
		if npc.ID == "npc-innkeeper" && npc.ShortTermGoal != "" {
			t.Fatalf("expected master NPC short_term_goal to stay empty, got %q", npc.ShortTermGoal)
		}
	}

	// Verify NPC lazy goal was written to world_entity_states at tEvent
	lateGoals, err := repo.ListNPCGoalStatesAt(ctx, domain.DefaultWorldID, []string{"npc-innkeeper"}, tEvent.ToTimestamp())
	if err != nil || len(lateGoals) == 0 {
		t.Fatalf("expected Layer 4 lazy goal written to world_entity_states for npc-innkeeper, err=%v", err)
	}

	// Early-timeline character (T < tEvent) MUST see intact status, NO lazy future goal, NO future ruins visual, and ONLY non-hidden items!
	earlyScene := director.HydrateSceneForViewer(ctx, domain.SceneSnapshot{
		WorldID:  domain.DefaultWorldID,
		Location: "港邊酒館",
	}, tEarly.ToTimestamp(), "zh-TW")
	if earlyScene.LocationStatus != domain.EntityStatusIntact {
		t.Fatalf("expected early viewer to see intact tavern, got %q", earlyScene.LocationStatus)
	}
	if len(earlyScene.VisibleObjects) != 1 || earlyScene.VisibleObjects[0].ID != "inv-visible-sword" {
		t.Fatalf("expected only visible non-hidden sword, got %+v", earlyScene.VisibleObjects)
	}
	earlyGoals, _ := repo.ListNPCGoalStatesAt(ctx, domain.DefaultWorldID, []string{"npc-innkeeper"}, tEarly.ToTimestamp())
	if len(earlyGoals) != 0 {
		t.Fatalf("expected early viewer to see zero future NPC goal states, got %+v", earlyGoals)
	}

	// Late-timeline character (T >= tEvent) MUST see ruins status, summary, and 1216x832 R2 visual!
	lateScene := director.HydrateSceneForViewer(ctx, domain.SceneSnapshot{
		WorldID:  domain.DefaultWorldID,
		Location: "港邊酒館",
	}, tEvent.ToTimestamp(), "zh-TW")
	if lateScene.LocationStatus != domain.EntityStatusRuins {
		t.Fatalf("expected late viewer to see ruins status, got %q", lateScene.LocationStatus)
	}
	if lateScene.LocationVisualURL == "" || !strings.Contains(lateScene.LocationVisualURL, "locations/loc-harbor-tavern/") {
		t.Fatalf("expected R2 location visual URL for late viewer, got %q", lateScene.LocationVisualURL)
	}

	// Verify ComfyUI/Workers AI was called with VisualPresetScene ("scene") and deterministic seed 301101
	gen.mu.Lock()
	reqs := append([]AvatarGenerateRequest(nil), gen.requests...)
	gen.mu.Unlock()
	foundSceneReq := false
	for _, r := range reqs {
		if r.Preset == VisualPresetScene && r.Seed == 301101 {
			foundSceneReq = true
		}
	}
	if !foundSceneReq {
		t.Fatalf("expected scene visual generation request with preset=scene and seed=301101, got %+v", reqs)
	}

	// Verify early timeline location_visuals query does not leak future ruins visual
	earlyVisuals, _ := repo.ListLocationVisuals(ctx, domain.DefaultWorldID, "loc-harbor-tavern", tEarly.ToTimestamp())
	for _, v := range earlyVisuals {
		if v.EffectiveStarTimestamp > tEarly.ToTimestamp() || v.Status == domain.EntityStatusRuins {
			t.Fatalf("early location visuals leaked future ruins visual: %+v", v)
		}
	}
	_ = time.Second
}
