package director_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

type bob58ScriptedCompleter struct {
	mu       sync.Mutex
	captures []string
	fn       func(sys, user string, callIdx int) (string, error)
}

func (c *bob58ScriptedCompleter) Complete(_ context.Context, sys, user string) (string, error) {
	c.mu.Lock()
	idx := len(c.captures)
	c.captures = append(c.captures, sys+"\n---\n"+user)
	fn := c.fn
	c.mu.Unlock()
	if fn != nil {
		return fn(sys, user, idx)
	}
	return `{}`, nil
}

type bob58DummyStreamer struct{}

func (s *bob58DummyStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, _ director.TurnSpec, _ string, onChunk func(chunk string) error) (string, error) {
	_ = onChunk("……")
	return "……", nil
}

type bob58FailingRoomNPCRepo struct {
	*repository.MemoryMessageRepository
	failIDs map[string]error
}

func (r *bob58FailingRoomNPCRepo) UpsertRoomNPC(ctx context.Context, roomID string, npc domain.NPC) error {
	if err, ok := r.failIDs[npc.ID]; ok {
		return err
	}
	if err, ok := r.failIDs["*"]; ok {
		return err
	}
	return r.MemoryMessageRepository.UpsertRoomNPC(ctx, roomID, npc)
}

func TestBOB58_ReservedNameGuardAndAutoSpokenAliases(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	rc := domain.RoomContext{
		RoomID:  "room-bob58-name",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:   wp.ID,
			Location:  "造箭場",
			Weather:   "晴朗微風",
			TimeOfDay: "清晨",
		},
	}
	delta := &director.SceneTransitionDelta{
		IsTransition:       false,
		EngagedNPCNames:    []string{"無名旅人"},
		RespondingNPCNames: []string{"無名旅人"},
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "無名旅人",
				CanonicalName:     "Nameless Traveler",
				Race:              "人類",
				Gender:            "female",
				EntityKind:        "sentient",
				CanSpeak:          domain.BoolPtr(true),
				RPGClass:          "箭匠學徒",
				AppearanceSummary: "未穿衣服的女性人類，身上流著汗，看起來剛中斷手上的工作",
			},
		},
	}
	cal := domain.DefaultCalendars()["orion"]
	_, spawned, _ := director.ApplySceneTransitionToRoomWithWorld(&rc, delta, "我走進造箭場，向那位未穿衣服的學徒打招呼。", 570243249, cal, false, &wp)
	if len(spawned) != 1 {
		t.Fatalf("expected 1 spawned NPC, got %d", len(spawned))
	}
	npc := spawned[0]
	if npc.Name == "無名旅人" || npc.Name == "旅人" || strings.EqualFold(npc.CanonicalName, "Nameless Traveler") {
		t.Fatalf("reserved player placeholder leaked into NPC name: %q / %q", npc.Name, npc.CanonicalName)
	}
	if !strings.Contains(npc.Name, "疑似箭匠學徒") || !strings.Contains(npc.Name, "女子") {
		t.Fatalf("expected inferred scene descriptor name, got %q", npc.Name)
	}

	allNames := strings.Join(npc.AllNames(), "|")
	for _, want := range []string{"箭匠學徒", "學徒", "女子"} {
		if !strings.Contains(allNames, want) {
			t.Fatalf("expected spoken alias %q in AllNames()=%v", want, npc.AllNames())
		}
	}

	// Verify natural typing without @ matches the newly spawned NPC via auto aliases & descriptor tokens
	rc.NPCs[0].IsEngaged = false
	promoted := director.PromoteAddressedNearbyNPCs(&rc, "請問那位箭匠學徒，這把弓是誰做的？", "", &wp)
	if !promoted || !rc.NPCs[0].IsEngaged {
		t.Fatalf("expected natural language reference to '箭匠學徒' to engage NPC %q", npc.Name)
	}
}

func TestBOB58_NoRemoteTeleportOrCloneOnOralMention(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()
	cal := domain.DefaultCalendars()["orion"]

	// Mara lives in another room / another location (港邊酒館門口)
	mara := domain.NPC{
		ID:                      "npc-dyn-mara",
		WorldID:                 wp.ID,
		CanonicalName:           "Mara",
		Name:                    "馬拉",
		Translations:            map[string]string{"en": "Mara", "zh-TW": "馬拉"},
		Race:                    "人類",
		Gender:                  "female",
		RPGClass:                "箭術師",
		Mobility:                domain.NPCMobilityAnchored,
		HomeLocation:            "港邊酒館門口",
		Location:                "港邊酒館門口",
		AppearanceSummary:       "背著長弓的女弓手",
		IsDynamic:               true,
		IsActive:                false,
		DiscoveredStarTimestamp: 570243100,
	}
	_ = repo.UpsertRoomNPC(ctx, "room-other", mara)

	rc := domain.RoomContext{
		RoomID:  "room-bob58-mention",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "造箭場",
			Weather:       "晴朗微風",
			TimeOfDay:     "清晨",
			StarTimestamp: 570243249,
		},
		NPCs: []domain.NPC{mara},
	}

	// Simulate an 8B model hallucinating BOTH reactivated_npc_ids AND duplicate spawned_npcs for "馬拉"
	delta := &director.SceneTransitionDelta{
		IsTransition:      false,
		ReactivatedNPCIDs: []string{"npc-dyn-mara"},
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "馬拉",
				CanonicalName:     "Mara",
				Race:              "人類",
				Gender:            "female",
				RPGClass:          "箭術師",
				AppearanceSummary: "女弓手",
			},
		},
	}
	worldNPCs, _ := repo.ListWorldNPCs(ctx, wp.ID)
	_, spawned, _ := director.ApplySceneTransitionToRoomWithWorldAndRoster(&rc, delta, "馬拉你在這嗎？剛馬拉給了我一把弓就跑掉了，你知道馬拉在哪裡嗎？", 570243249, cal, false, worldNPCs, &wp)
	if len(spawned) != 0 {
		t.Fatalf("expected 0 duplicate Mara spawned on oral inquiry, got %d", len(spawned))
	}
	if len(rc.NPCs) != 1 || rc.NPCs[0].IsActive || rc.NPCs[0].HomeLocation != "港邊酒館門口" {
		t.Fatalf("expected Mara NOT teleported from 港邊酒館門口, got %+v", rc.NPCs)
	}

	// Even when Mara is ONLY in another room's DB (not in rc.NPCs), worldNPCs prevents cloning Mara!
	rcClean := domain.RoomContext{
		RoomID:  "room-bob58-mention-2",
		WorldID: wp.ID,
		Scene:   rc.Scene,
	}
	_, spawned2, _ := director.ApplySceneTransitionToRoomWithWorldAndRoster(&rcClean, &director.SceneTransitionDelta{
		SpawnedNPCs: []director.SpawnedNPCSpec{{Name: "馬拉", CanonicalName: "Mara", Race: "人類", RPGClass: "箭術師"}},
	}, "你知道馬拉在哪裡嗎？", 570243249, cal, false, worldNPCs, &wp)
	if len(spawned2) != 0 || len(rcClean.NPCs) != 0 {
		t.Fatalf("expected world-wide dedup to prevent spawning Mara clone in another room, got spawned=%d npcs=%d", len(spawned2), len(rcClean.NPCs))
	}
	_ = mem
}

func TestBOB58_CrossLocationHistoryIsolationAndStrangerVsAcquaintancePrompt(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()
	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 0}
	t2 := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 9}

	charID := "char-meg"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "Meg",
		CurrentStarTime:      &t2,
		CurrentStarTimestamp: t2.ToTimestamp(),
		StartingLocation:     "造箭場",
	})

	mara := domain.NPC{
		ID:                      "npc-dyn-mara",
		WorldID:                 wp.ID,
		CanonicalName:           "Mara",
		Name:                    "馬拉",
		Translations:            map[string]string{"en": "Mara", "zh-TW": "馬拉"},
		Race:                    "人類",
		Gender:                  "female",
		RPGClass:                "箭術師",
		Mobility:                domain.NPCMobilityAnchored,
		HomeLocation:            "港邊酒館門口",
		Location:                "港邊酒館門口",
		AppearanceSummary:       "穿著皮甲的女弓手",
		IsDynamic:               true,
		IsActive:                false,
		DiscoveredStarTimestamp: t1.ToTimestamp(),
	}
	_ = repo.UpsertRoomNPC(ctx, "room-iso", mara)

	// Save prior foreign-location messages at 港邊酒館門口 (must NEVER leak to new NPC at 造箭場!)
	_ = repo.SaveMessage(ctx, domain.Message{
		ID:              "01AAA000000000000000000001",
		RoomID:          "room-iso",
		SenderType:      domain.SenderUser,
		SenderID:        charID,
		CharacterID:     charID,
		SourceLocale:    "zh-TW",
		Content:         "Mara gave me a bow at the tavern entrance.",
		OriginalContent: domain.StrPtr("馬拉在酒館門口交給了我這把長弓。"),
		SceneSnapshot:   &domain.SceneSnapshot{Location: "港邊酒館門口", StarTime: &t1, StarTimestamp: t1.ToTimestamp()},
		StarTimestamp:   t1.ToTimestamp(),
		CreatedAt:       "2026-12-30T05:00:00Z",
	})
	_ = repo.SaveMessage(ctx, domain.Message{
		ID:              "01AAA000000000000000000002",
		RoomID:          "room-iso",
		SenderType:      domain.SenderNPC,
		SenderID:        mara.ID,
		SenderName:      domain.StrPtr("馬拉"),
		CharacterID:     charID,
		SourceLocale:    "zh-TW",
		Content:         "Take care of that bow, traveler.",
		OriginalContent: domain.StrPtr("收好那把弓，小心使用。"),
		SceneSnapshot:   &domain.SceneSnapshot{Location: "港邊酒館門口", StarTime: &t1, StarTimestamp: t1.ToTimestamp()},
		StarTimestamp:   t1.ToTimestamp(),
		CreatedAt:       "2026-12-30T05:01:00Z",
	})

	newNPC := domain.NPC{
		ID:                      "npc-dyn-apprentice",
		WorldID:                 wp.ID,
		CanonicalName:           "Bare-bodied Woman Suspected to Be a Fletcher's Apprentice",
		Name:                    "疑似箭匠學徒的裸身女子",
		Translations:            map[string]string{"en": "Bare-bodied Woman Suspected to Be a Fletcher's Apprentice", "zh-TW": "疑似箭匠學徒的裸身女子"},
		Race:                    "人類",
		Gender:                  "female",
		EntityKind:              domain.NPCEntityKindSentient,
		CanSpeak:                domain.BoolPtr(true),
		Mobility:                domain.NPCMobilityTransient,
		HomeLocation:            "造箭場",
		Location:                "造箭場",
		IsDynamic:               true,
		IsActive:                true,
		IsEngaged:               true,
		DiscoveredStarTimestamp: t2.ToTimestamp(),
	}
	_ = repo.UpsertRoomNPC(ctx, "room-iso", newNPC)

	var layer3Prompt string
	comp := &bob58ScriptedCompleter{
		fn: func(sys, user string, _ int) (string, error) {
			if strings.Contains(sys, "Layer 3 Multi-Character Scene Performer") {
				layer3Prompt = sys + "\n===USER===\n" + user
				return `{"beats":[{"beat_type":"dialogue","speaker_id":"npc-dyn-apprentice","action":"她困惑地皺起眉頭","dialogue":"馬拉？我不認識你說的這個人。","internal_thought":"Never heard of anyone named Mara."}]}`, nil
			}
			if strings.Contains(sys, "場景導演與在場人物判定引擎") {
				return `{"is_transition":false,"responding_npc_names":["疑似箭匠學徒的裸身女子"]}`, nil
			}
			return `{"skip":true}`, nil
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, &bob58DummyStreamer{}, 2, nil)
	d.SetCompleter(comp)
	rc := domain.RoomContext{
		RoomID:      "room-iso",
		CharacterID: charID,
		WorldID:     wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "造箭場",
			Weather:       "晴朗微風",
			TimeOfDay:     "清晨",
			StarTime:      &t2,
			StarTimestamp: t2.ToTimestamp(),
		},
		NPCs: []domain.NPC{mara, newNPC},
	}
	d.SetRoomContext(rc)

	_, err := d.HandleUserMessageWithLocale(ctx, "room-iso", "u1", "Meg", charID, nil, "馬拉你在這嗎？", "zh-TW")
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	d.WaitBackgroundTasks()

	if layer3Prompt == "" {
		t.Fatalf("expected Layer 3 prompt captured")
	}
	if strings.Contains(layer3Prompt, "酒館門口交給了我這把長弓") || strings.Contains(layer3Prompt, "收好那把弓") {
		t.Fatalf("LEAK: foreign-location tavern history leaked into new NPC at 造箭場:\n%s", layer3Prompt)
	}
	if strings.Contains(layer3Prompt, "currently elsewhere (港邊酒館門口)") {
		t.Fatalf("LEAK: real-time elsewhere location leaked for stranger Mara:\n%s", layer3Prompt)
	}
	if !strings.Contains(layer3Prompt, "STRICT STRANGER ISOLATION") {
		t.Fatalf("expected STRICT STRANGER ISOLATION constraint for unacquainted Mara:\n%s", layer3Prompt)
	}

	// Case B: Story-explicit initial_npc_relations at T_spawn (isolated fresh repo so Mara exists at 港邊酒館門口)
	repoB := repository.NewMemoryMessageRepository()
	memB := repository.NewMemoryCacheAndBroker()
	_ = repoB.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "Meg",
		CurrentStarTime:      &t2,
		CurrentStarTimestamp: t2.ToTimestamp(),
		StartingLocation:     "造箭場",
	})
	_ = repoB.UpsertRoomNPC(ctx, "tavern-room-b", mara)

	tBefore := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 5, Minute: 0}
	tSpawn := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 20}
	rcSpawn := domain.RoomContext{
		RoomID:      "room-iso-acquainted",
		CharacterID: charID,
		WorldID:     wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "造箭場",
			Weather:       "晴朗微風",
			TimeOfDay:     "清晨",
			StarTime:      &tSpawn,
			StarTimestamp: tSpawn.ToTimestamp(),
		},
	}
	worldNPCs, _ := repoB.ListWorldNPCs(ctx, wp.ID)
	compSpawn := &bob58ScriptedCompleter{
		fn: func(sys, user string, _ int) (string, error) {
			if strings.Contains(sys, "場景導演與在場人物判定引擎") {
				return `{
					"is_transition": false,
					"engaged_npc_names": ["疑似箭匠學徒的裸身女子"],
					"responding_npc_names": ["疑似箭匠學徒的裸身女子"],
					"spawned_npcs": [{
						"name": "疑似箭匠學徒的裸身女子",
						"canonical_name": "Bare-bodied Woman Suspected to Be a Fletcher's Apprentice",
						"race": "人類",
						"gender": "female",
						"rpg_class": "箭匠學徒",
						"appearance_summary": "造箭場內的女子",
						"initial_npc_relations": [{
							"target_npc_id": "npc-dyn-mara",
							"acquaintance_status": "familiar",
							"initial_affinity": 65,
							"relationship_summary": "馬拉是她的師父，平常兩人輪流看顧造箭場"
						}]
					}]
				}`, nil
			}
			if strings.Contains(sys, "Layer 3 Multi-Character Scene Performer") {
				layer3Prompt = sys + "\n===USER===\n" + user
				return `{"beats":[{"beat_type":"dialogue","speaker_id":"` + rcSpawn.NPCs[0].ID + `","action":"她擦了擦額頭的汗","dialogue":"師父他平常這個時辰應該還在港邊吧，怎麼了嗎？","internal_thought":"Wondering why this traveler asks about Master Mara."}]}`, nil
			}
			return `{"skip":true}`, nil
		},
	}
	// Verify ApplySceneTransitionToRoomWithWorldAndRoster parses InitialNPCRelations & seeds bidirectional <= T_spawn
	deltaOut, _ := director.ParseSceneTransitionDelta(`{
		"is_transition": false,
		"engaged_npc_names": ["疑似箭匠學徒的裸身女子"],
		"responding_npc_names": ["疑似箭匠學徒的裸身女子"],
		"spawned_npcs": [{
			"name": "疑似箭匠學徒的裸身女子",
			"canonical_name": "Bare-bodied Woman Suspected to Be a Fletcher's Apprentice",
			"race": "人類",
			"gender": "female",
			"rpg_class": "箭匠學徒",
			"appearance_summary": "造箭場內的女子",
			"initial_npc_relations": [{
				"target_npc_id": "npc-dyn-mara",
				"acquaintance_status": "familiar",
				"initial_affinity": 65,
				"relationship_summary": "馬拉是她的師父，平常兩人輪流看顧造箭場"
			}]
		}]
	}`)
	_, spawnedAcq, _ := director.ApplySceneTransitionToRoomWithWorldAndRoster(&rcSpawn, deltaOut, "造箭場的女子其實是馬拉的徒弟，我問她馬拉在哪", tSpawn.ToTimestamp(), domain.DefaultCalendars()["orion"], false, worldNPCs, &wp)
	if len(spawnedAcq) != 1 || len(spawnedAcq[0].InitialNPCRelations) != 1 {
		t.Fatalf("expected InitialNPCRelations populated on spawned NPC, got %+v", spawnedAcq)
	}
	_ = compSpawn

	// Test full round with bidirectional seeding & causality isolation
	repoB2 := repository.NewMemoryMessageRepository()
	memB2 := repository.NewMemoryCacheAndBroker()
	_ = repoB2.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "Meg",
		CurrentStarTime:      &tSpawn,
		CurrentStarTimestamp: tSpawn.ToTimestamp(),
		StartingLocation:     "造箭場",
	})
	_ = repoB2.UpsertRoomNPC(ctx, "tavern-room-b2", mara)
	d2 := director.NewSceneDirector(repoB2, memB2, memB2, &bob58DummyStreamer{}, 2, nil)
	_ = memB
	var capturedAcqPrompt string
	d2.SetCompleter(&bob58ScriptedCompleter{
		fn: func(sys, user string, _ int) (string, error) {
			if strings.Contains(sys, "場景導演與在場人物判定引擎") {
				return `{
					"is_transition": false,
					"engaged_npc_names": ["疑似箭匠學徒的裸身女子"],
					"responding_npc_names": ["疑似箭匠學徒的裸身女子"],
					"spawned_npcs": [{
						"name": "疑似箭匠學徒的裸身女子",
						"canonical_name": "Bare-bodied Woman Suspected to Be a Fletcher's Apprentice",
						"race": "人類",
						"gender": "female",
						"rpg_class": "箭匠學徒",
						"appearance_summary": "造箭場內的女子",
						"initial_npc_relations": [{
							"target_npc_id": "npc-dyn-mara",
							"acquaintance_status": "familiar",
							"initial_affinity": 65,
							"relationship_summary": "馬拉是她的師父，平常兩人輪流看顧造箭場"
						}]
					}]
				}`, nil
			}
			if strings.Contains(sys, "Layer 3 Multi-Character Scene Performer") {
				capturedAcqPrompt = sys + "\n===USER===\n" + user
				// Find spawned ID from prompt
				idMarker := `speaker_id="`
				idx := strings.Index(sys, idMarker)
				spID := ""
				if idx >= 0 {
					rest := sys[idx+len(idMarker):]
					if end := strings.Index(rest, `"`); end > 0 {
						spID = rest[:end]
					}
				}
				return `{"beats":[{"beat_type":"dialogue","speaker_id":"` + spID + `","action":"她挑了挑眉","dialogue":"你是說馬拉師父嗎？我剛才還以為他還在港邊呢。","internal_thought":"Master Mara usually stops by the harbor."}]}`, nil
			}
			return `{"skip":true}`, nil
		},
	})
	d2.SetRoomContext(domain.RoomContext{
		RoomID:      "room-iso-acq-live",
		CharacterID: charID,
		WorldID:     wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "造箭場",
			Weather:       "晴朗微風",
			TimeOfDay:     "清晨",
			StarTime:      &tSpawn,
			StarTimestamp: tSpawn.ToTimestamp(),
		},
	})
	chAcq, unsubAcq, _ := memB2.Subscribe(ctx, "room-iso-acq-live")
	defer unsubAcq()
	if _, err := d2.HandleUserMessageWithLocale(ctx, "room-iso-acq-live", "u1", "Meg", charID, nil, "造箭場裡那位剛停下工作的裸身女子其實是馬拉的徒弟，我走過去問她知不知道馬拉去哪了。", "zh-TW"); err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	confirmCreationPromptsFromStream(t, d2, chAcq, "room-iso-acq-live")
	d2.WaitBackgroundTasks()

	if !strings.Contains(capturedAcqPrompt, "Known Absent Acquaintance") || !strings.Contains(capturedAcqPrompt, "馬拉是她的師父") {
		t.Fatalf("expected Known Absent Acquaintance guidance with relationship summary in Layer 3 prompt:\n%s", capturedAcqPrompt)
	}
	if !strings.Contains(capturedAcqPrompt, "NEVER claim to know their exact real-time whereabouts") {
		t.Fatalf("expected anti-clairvoyance isolation rule in Layer 3 prompt:\n%s", capturedAcqPrompt)
	}

	// Verify bidirectional timeline states exist at >= tSpawn and are isolated at tBefore < tSpawn
	afterRC := d2.GetOrDefaultRoomForWorldAndCharacter("room-iso-acq-live", wp.ID, charID)
	var appID string
	for _, n := range afterRC.NPCs {
		if strings.Contains(n.Name, "疑似箭匠學徒") {
			appID = n.ID
			break
		}
	}
	if appID == "" {
		t.Fatalf("expected apprentice NPC persisted in room context")
	}
	relStatesBefore, _ := repoB2.ListEntityTimelineStates(ctx, wp.ID, domain.EntityTypeNPCRelation, []string{appID + "->" + mara.ID, mara.ID + "->" + appID}, tBefore.ToTimestamp())
	if len(relStatesBefore[appID+"->"+mara.ID]) != 0 || len(relStatesBefore[mara.ID+"->"+appID]) != 0 {
		t.Fatalf("CAUSALITY LEAK: expected 0 npc_relation states prior to T_spawn, got %+v", relStatesBefore)
	}
	relStatesAfter, _ := repoB2.ListEntityTimelineStates(ctx, wp.ID, domain.EntityTypeNPCRelation, []string{appID + "->" + mara.ID, mara.ID + "->" + appID}, tSpawn.ToTimestamp())
	if len(relStatesAfter[appID+"->"+mara.ID]) != 1 || len(relStatesAfter[mara.ID+"->"+appID]) != 1 {
		t.Fatalf("expected bidirectional npc_relation timeline states at T_spawn, got %+v", relStatesAfter)
	}
}

func TestBOB58_OllamaTemperatureAndAntiRepetitionRetry(t *testing.T) {
	var (
		mu            sync.Mutex
		capturedTemps []float64
		capturedRP    []float64
		l3CallCount   int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(bodyBytes, &req)
		opts, _ := req["options"].(map[string]any)
		temp, _ := opts["temperature"].(float64)
		rp, _ := opts["repeat_penalty"].(float64)

		rawMsgs, _ := json.Marshal(req["messages"])
		msgsText := string(rawMsgs)

		w.Header().Set("Content-Type", "application/json")
		replyJSON := `{"skip":true}`
		if strings.Contains(msgsText, "場景導演與在場人物判定引擎") {
			replyJSON = `{"is_transition":false,"engaged_npc_names":["造箭場的裸身女子"],"responding_npc_names":["造箭場的裸身女子"],"spawned_npcs":[]}`
		} else if strings.Contains(msgsText, "Layer 3 Multi-Character Scene Performer") {
			mu.Lock()
			l3CallCount++
			curL3 := l3CallCount
			capturedTemps = append(capturedTemps, temp)
			capturedRP = append(capturedRP, rp)
			mu.Unlock()

			replyJSON = `{"beats":[{"beat_type":"dialogue","speaker_id":"npc-1","action":"她挑眉","dialogue":"馬拉！你這邊的箭匠是誰？我可是費了好大功夫才找到你！","internal_thought":"repeat"}]}`
			if curL3 >= 2 {
				replyJSON = `{"beats":[{"beat_type":"dialogue","speaker_id":"npc-1","action":"她停下手邊動作","dialogue":"我不是你要找的人，這座造箭場只有我一個人。","internal_thought":"clarify"}]}`
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": "qwen3:8b",
			"message": map[string]string{
				"role":    "assistant",
				"content": replyJSON,
			},
			"done": true,
		})
	}))
	defer srv.Close()

	provider := director.NewOllamaProvider(srv.URL+"/api/chat", "qwen3:8b", 10*time.Second, nil)
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()
	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 10}
	t2 := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 11}
	charID := "char-rep"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charID, WorldID: wp.ID, Name: "Meg", CurrentStarTime: &t2, CurrentStarTimestamp: t2.ToTimestamp(), StartingLocation: "造箭場",
	})
	npc := domain.NPC{
		ID: "npc-1", WorldID: wp.ID, Name: "造箭場的裸身女子", CanonicalName: "Bare-bodied Woman at Archery Yard",
		Race: "人類", Gender: "female", EntityKind: domain.NPCEntityKindSentient, CanSpeak: domain.BoolPtr(true),
		Location: "造箭場", HomeLocation: "造箭場", IsDynamic: true, IsActive: true, IsEngaged: true,
		DiscoveredStarTimestamp: t1.ToTimestamp(),
	}
	_ = repo.UpsertRoomNPC(ctx, "room-rep", npc)
	_ = repo.SaveMessage(ctx, domain.Message{
		ID: "01BBB000000000000000000001", RoomID: "room-rep", SenderType: domain.SenderNPC, SenderID: "npc-1",
		SenderName: domain.StrPtr("造箭場的裸身女子"), CharacterID: charID, SourceLocale: "zh-TW",
		Content: "馬拉！你這邊的箭匠是誰？我可是費了好大功夫才找到你！",
		OriginalContent: domain.StrPtr("馬拉！你這邊的箭匠是誰？我可是費了好大功夫才找到你！"),
		SceneSnapshot: &domain.SceneSnapshot{Location: "造箭場", StarTime: &t1, StarTimestamp: t1.ToTimestamp()},
		StarTimestamp: t1.ToTimestamp(), CreatedAt: "2026-12-30T06:10:00Z",
	})

	d := director.NewSceneDirector(repo, mem, mem, provider, 2, nil)
	d.SetCompleter(provider)
	d.SetRoomContext(domain.RoomContext{
		RoomID: "room-rep", CharacterID: charID, WorldID: wp.ID,
		Scene: domain.SceneSnapshot{WorldID: wp.ID, Location: "造箭場", Weather: "晴朗微風", TimeOfDay: "清晨", StarTime: &t2, StarTimestamp: t2.ToTimestamp()},
		NPCs:  []domain.NPC{npc},
	})

	msgs, err := d.HandleUserMessageWithLocale(ctx, "room-rep", "u1", "Meg", charID, nil, "「我不是箭匠，馬拉才是。」", "zh-TW")
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	foundFresh := false
	for _, m := range msgs {
		if strings.Contains(m.EffectiveText(), "我不是你要找的人") {
			foundFresh = true
			break
		}
	}
	if len(msgs) == 0 || !foundFresh {
		t.Fatalf("expected anti-repetition retry to produce fresh reply, got %+v", msgs)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(capturedTemps) < 2 || capturedTemps[0] <= 0 || capturedTemps[1] <= capturedTemps[0] {
		t.Fatalf("expected escalated temperature on anti-repetition retry, got temps=%v rp=%v", capturedTemps, capturedRP)
	}
}

func TestBOB58_PersistFailureEvictsFromSessionAndNormalizesCanineRace(t *testing.T) {
	ctx := context.Background()
	memRepo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()
	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 12}

	charID := "char-evict"
	_ = memRepo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charID, WorldID: wp.ID, Name: "Meg", CurrentStarTime: &t1, CurrentStarTimestamp: t1.ToTimestamp(), StartingLocation: "造箭場",
	})

	// Legacy canine NPC tagged as sentient & 犬類
	dog := domain.NPC{
		ID: "npc-dyn-dog", WorldID: wp.ID, Name: "小白狗", Race: "犬類", EntityKind: domain.NPCEntityKindSentient,
		CanSpeak: domain.BoolPtr(true), Mobility: domain.NPCMobilityTransient, Location: "港邊酒館門口", HomeLocation: "港邊酒館門口",
		IsDynamic: true, IsActive: true, DiscoveredStarTimestamp: t1.ToTimestamp(),
	}
	_ = memRepo.UpsertRoomNPC(ctx, "room-dog", dog)
	rcDog := domain.RoomContext{
		RoomID: "room-dog", WorldID: wp.ID,
		Scene: domain.SceneSnapshot{Location: "港邊酒館門口", TimeOfDay: "清晨", StarTimestamp: t1.ToTimestamp()},
		NPCs:  []domain.NPC{dog},
	}
	director.ApplyNPCScheduleAndLocationFilterWithTimeline(&rcDog, t1.ToTimestamp(), "清晨", nil, &wp, nil, nil)
	if rcDog.NPCs[0].EffectiveEntityKind() != domain.NPCEntityKindCreature || rcDog.NPCs[0].CanSpeakDialogue() || rcDog.NPCs[0].Race != "狗" {
		t.Fatalf("expected legacy '犬類' normalized to creature '狗', got kind=%q canSpeak=%v race=%q",
			rcDog.NPCs[0].EffectiveEntityKind(), rcDog.NPCs[0].CanSpeakDialogue(), rcDog.NPCs[0].Race)
	}

	// Failed UpsertRoomNPC must NOT remain in live d.rooms session either
	failAllRepo := &bob58FailingRoomNPCRepo{
		MemoryMessageRepository: memRepo,
		failIDs: map[string]error{
			"*": errors.New("Error 1267: Illegal mix of collations"),
		},
	}
	dFail := director.NewSceneDirector(failAllRepo, mem, mem, &bob58DummyStreamer{}, 2, nil)
	dFail.SetCompleter(&bob58ScriptedCompleter{
		fn: func(sys, _ string, _ int) (string, error) {
			if strings.Contains(sys, "場景導演與在場人物判定引擎") {
				return `{"is_transition":false,"spawned_npcs":[{"name":"造箭場女子","race":"人類","gender":"female","rpg_class":"學徒","appearance_summary":"站在靶前"}]}`, nil
			}
			return `{"skip":true}`, nil
		},
	})
	dFail.SetRoomContext(domain.RoomContext{
		RoomID: "room-evict", CharacterID: charID, WorldID: wp.ID,
		Scene: domain.SceneSnapshot{WorldID: wp.ID, Location: "造箭場", StarTime: &t1, StarTimestamp: t1.ToTimestamp()},
	})
	if _, err := dFail.HandleUserMessageWithLocale(ctx, "room-evict", "u1", "Meg", charID, nil, "我看到靶前站著一位女子，向她揮手。", "zh-TW"); err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	dFail.WaitBackgroundTasks()
	afterFailRC := dFail.GetOrDefaultRoomForWorldAndCharacter("room-evict", wp.ID, charID)
	if len(afterFailRC.NPCs) != 0 {
		t.Fatalf("expected failed UpsertRoomNPC evicted from live d.rooms session, got %+v", afterFailRC.NPCs)
	}
}
