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
	timeout := time.After(500 * time.Millisecond)
	for !gotEnd {
		select {
		case evt := <-events:
			if evt.Type == "message.stream.end" && evt.SenderType == domain.SenderNarrator {
				gotEnd = true
				if evt.Translations["zh-TW"] == "" {
					t.Fatalf("expected post-stream zh-TW translation on message.stream.end, got %+v", evt.Translations)
				}
			}
		case <-timeout:
			t.Fatalf("timed out waiting for narrator message.stream.end")
		}
	}
}
