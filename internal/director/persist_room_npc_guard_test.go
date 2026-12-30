package director

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

type failingRoomNPCRepo struct {
	*repository.MemoryMessageRepository
	failIDs map[string]error
}

func (r *failingRoomNPCRepo) UpsertRoomNPC(ctx context.Context, roomID string, npc domain.NPC) error {
	if err, ok := r.failIDs[npc.ID]; ok {
		return err
	}
	if err, ok := r.failIDs["*"]; ok {
		return err
	}
	return r.MemoryMessageRepository.UpsertRoomNPC(ctx, roomID, npc)
}

func TestPersistRoomContextGuardsOrphanNPCsOnUpsertFailure(t *testing.T) {
	ctx := context.Background()
	memRepo := repository.NewMemoryMessageRepository()
	failRepo := &failingRoomNPCRepo{
		MemoryMessageRepository: memRepo,
		failIDs: map[string]error{
			"npc-dyn-fail": errors.New("Error 1054: Unknown column 'size_tier' in 'field list'"),
		},
	}
	cache := repository.NewMemoryCacheAndBroker()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	d := &SceneDirector{
		roomNPCRepo:    failRepo,
		timelineRepo:   memRepo,
		roomStateCache: cache,
		logger:         logger,
	}

	starTs := int64(570243240)
	failedNPC := domain.NPC{
		ID:                      "npc-dyn-fail",
		WorldID:                 domain.DefaultWorldID,
		Name:                    "女子",
		IsDynamic:               true,
		DiscoveredStarTimestamp: starTs,
		InitialMutableAppearance: &domain.MutableAppearanceState{
			HairColor: "golden",
		},
	}
	okNPC := domain.NPC{
		ID:                      "npc-dyn-ok",
		WorldID:                 domain.DefaultWorldID,
		Name:                    "旅人",
		IsDynamic:               true,
		DiscoveredStarTimestamp: starTs,
		InitialMutableAppearance: &domain.MutableAppearanceState{
			HairColor: "brown",
		},
	}

	rc := domain.RoomContext{
		RoomID:      "tavern-1",
		WorldID:     domain.DefaultWorldID,
		CharacterID: "char-1",
		Scene: domain.SceneSnapshot{
			Location:      "港邊酒館門口",
			StarTimestamp: starTs,
		},
		NPCs: []domain.NPC{failedNPC, okNPC},
	}

	d.persistRoomContext(ctx, rc, []domain.NPC{failedNPC, okNPC})

	// 1. Error must be logged (never silently swallowed).
	if !strings.Contains(logBuf.String(), "director.upsert_room_npc_failed") || !strings.Contains(logBuf.String(), "npc-dyn-fail") {
		t.Fatalf("expected structured error log for failed UpsertRoomNPC, got: %s", logBuf.String())
	}

	// 2. Failed NPC must NOT have orphan actor_appearance_state in world_entity_states.
	failedState, err := memRepo.GetEntityStateAt(ctx, domain.DefaultWorldID, domain.EntityTypeActorAppearanceState, "npc-dyn-fail", starTs)
	if err != nil {
		t.Fatalf("GetEntityStateAt failed: %v", err)
	}
	if failedState != nil {
		t.Fatalf("expected nil orphan appearance state for failed NPC, got %+v", failedState)
	}

	// 3. Succeeded NPC MUST have its actor_appearance_state persisted.
	okState, err := memRepo.GetEntityStateAt(ctx, domain.DefaultWorldID, domain.EntityTypeActorAppearanceState, "npc-dyn-ok", starTs)
	if err != nil {
		t.Fatalf("GetEntityStateAt failed: %v", err)
	}
	if okState == nil {
		t.Fatalf("expected persisted appearance state for succeeded NPC, got nil")
	}

	// 4. Cached RoomContext must exclude the failed NPC so future turns cannot generate orphan records for it.
	cached, found, err := cache.GetRoomState(ctx, roomSessionKey("tavern-1", "char-1"))
	if err != nil || !found {
		t.Fatalf("expected cached room state, found=%v err=%v", found, err)
	}
	if len(cached.NPCs) != 1 || cached.NPCs[0].ID != "npc-dyn-ok" {
		t.Fatalf("expected only npc-dyn-ok in cached room state, got %+v", cached.NPCs)
	}
}

func TestResolveOrSpawnThiefNPCDoesNotReturnOrphanOnUpsertFailure(t *testing.T) {
	ctx := context.Background()
	memRepo := repository.NewMemoryMessageRepository()
	failRepo := &failingRoomNPCRepo{
		MemoryMessageRepository: memRepo,
		failIDs: map[string]error{
			"*": errors.New("simulated db failure"),
		},
	}

	rc := &domain.RoomContext{
		RoomID:  "tavern-1",
		WorldID: domain.DefaultWorldID,
	}
	loc := &domain.Location{
		ID:      "loc-alley",
		WorldID: domain.DefaultWorldID,
		Name:    "港邊暗巷",
	}
	wp := domain.DefaultMedievalWorldPack()

	thief, spawned := resolveOrSpawnThiefNPC(ctx, memRepo, failRepo, rc, loc, 570243240, domain.InventoryItem{ID: "inv-1"}, &wp)
	if spawned || thief.ID != "" {
		t.Fatalf("expected empty thief when UpsertRoomNPC fails, got spawned=%v id=%q", spawned, thief.ID)
	}
	if len(rc.NPCs) != 0 {
		t.Fatalf("expected rc.NPCs to remain empty on UpsertRoomNPC failure, got %d", len(rc.NPCs))
	}
}
