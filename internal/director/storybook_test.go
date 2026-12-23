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

type stubChapterCompleter struct {
	director.StubStreamer
	titleReply string
}

func (s *stubChapterCompleter) Complete(_ context.Context, sysPrompt, _ string) (string, error) {
	if strings.Contains(sysPrompt, "chapter title") {
		return s.titleReply, nil
	}
	return `{"intent_type":"chat","round_mode":"npc_beats","estimated_elapsed_bucket":"brief","beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper"}]}`, nil
}

type stubChapterTranslator struct{}

func (stubChapterTranslator) Translate(_ context.Context, text, _, targetLocale string) (string, error) {
	return "[" + targetLocale + "] " + text, nil
}

func TestWorldPackRaceLifespansAndDynamicNPCAgeAssignment(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	expected := map[string]int{
		"human":           100,
		"orc":             75,
		"dragonborn":      120,
		"half_elf":        180,
		"star_cantor_kin": 240,
		"dwarf":           350,
		"elf":             700,
	}
	for key, want := range expected {
		r, ok := wp.FindRace(key)
		if !ok {
			t.Fatalf("missing race %q", key)
		}
		if r.NaturalLifespanYears != want {
			t.Fatalf("race %q expected lifespan %d, got %d", key, want, r.NaturalLifespanYears)
		}
		if r.LifespanVariancePct != 20 {
			t.Fatalf("race %q expected variance 20%%, got %d", key, r.LifespanVariancePct)
		}
	}

	spawnTs := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}.ToTimestamp()
	rc := domain.RoomContext{
		RoomID:  "tavern-1",
		WorldID: wp.ID,
		Scene: domain.SceneSnapshot{
			WorldID:       wp.ID,
			Location:      "港邊酒館",
			StarTimestamp: spawnTs,
		},
		NPCs: wp.BuildDefaultNPCs("港邊酒館"),
	}

	for _, npc := range rc.NPCs {
		if npc.AgeAtSpawn <= 0 || npc.BirthStarTimestamp == 0 || npc.ExpectedDeathStarTimestamp == 0 {
			t.Fatalf("default npc %s missing lifespan metadata: %+v", npc.ID, npc)
		}
		sanitized := domain.SanitizeNPCForViewer(npc, nil, spawnTs)
		if sanitized.AgeAtSpawn != 0 || sanitized.BirthStarTimestamp != 0 || sanitized.ExpectedDeathStarTimestamp != 0 {
			t.Fatalf("SanitizeNPCForViewer leaked private age/lifespan for %s: %+v", npc.ID, sanitized)
		}
	}

	_, newlySpawned, _ := director.ApplySceneTransitionToRoomWithWorld(&rc, &director.SceneTransitionDelta{
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{
				Name:              "年邁的精靈學者",
				Race:              "精靈",
				RPGClass:          "學者",
				AppearanceSummary: "銀髮垂肩、眼眸深邃的年邁精靈",
			},
			{
				Name:              "年輕的矮人學徒",
				Race:              "矮人",
				Age:               45,
				RPGClass:          "鐵匠",
				AppearanceSummary: "滿臉煤灰的年輕矮人學徒",
			},
		},
	}, "我看見角落坐著年邁的精靈學者與年輕的矮人學徒", spawnTs, domain.CalendarConfig{}, false, &wp)

	if len(newlySpawned) != 2 {
		t.Fatalf("expected 2 spawned NPCs, got %d", len(newlySpawned))
	}

	elf := newlySpawned[0]
	if elf.NaturalLifespanYears < 560 || elf.NaturalLifespanYears > 840 {
		t.Fatalf("elf lifespan out of ±20%% bounds [560, 840]: %d", elf.NaturalLifespanYears)
	}
	if elf.AgeAtSpawn < 350 || elf.BirthStarTimestamp >= spawnTs || elf.ExpectedDeathStarTimestamp <= spawnTs {
		t.Fatalf("elder elf age/lifespan bounds invalid: %+v", elf)
	}

	dwarf := newlySpawned[1]
	if dwarf.AgeAtSpawn != 45 {
		t.Fatalf("expected requested dwarf age 45, got %d", dwarf.AgeAtSpawn)
	}
	if dwarf.NaturalLifespanYears < 280 || dwarf.NaturalLifespanYears > 420 {
		t.Fatalf("dwarf lifespan out of ±20%% bounds [280, 420]: %d", dwarf.NaturalLifespanYears)
	}
	if dwarf.BirthStarTimestamp != spawnTs-int64(45)*domain.MinutesPerYear {
		t.Fatalf("unexpected dwarf birth_star_timestamp: %d", dwarf.BirthStarTimestamp)
	}
}

func TestStorybookAutoChapteringAsyncTitlesAndNoReplyIsolation(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	completer := &stubChapterCompleter{titleReply: "Lanterns Over Harbor Tavern"}
	sd := director.NewSceneDirector(repo, mem, mem, completer, 2, nil)
	sd.SetTranslator(stubChapterTranslator{})

	ctx := context.Background()
	roomID := "tavern-story-test"
	charID := "01JFCHARSTORY0000000000001"
	st1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              domain.DefaultWorldID,
		Name:                 "凱恩",
		StartingStarTime:     &st1,
		CurrentStarTime:      &st1,
		CurrentStarTimestamp: st1.ToTimestamp(),
	})

	// 1. Public greeting opens Chapter 1 and indexes character (speaker) + active NPCs (present)
	msgs1, err := sd.HandleUserMessageWithLocale(ctx, roomID, "user-sub-1", "旅人", charID, nil, "哈囉艾琳，來杯麥酒。", "zh-TW")
	if err != nil {
		t.Fatalf("HandleUserMessage 1 failed: %v", err)
	}
	if len(msgs1) == 0 {
		t.Fatalf("expected NPC reply in msgs1")
	}

	chapters := repo.ListChapters()
	if len(chapters) != 1 {
		t.Fatalf("expected 1 chapter after first turn, got %d", len(chapters))
	}
	chap1ID := chapters[0].ID

	// Verify public messages wrote entry_type, chapter_id, and story_participants for both character & npc
	roomMsgs, err := repo.FetchCursorPage(ctx, roomID, "", 10)
	if err != nil {
		t.Fatalf("FetchCursorPage failed: %v", err)
	}
	for _, m := range roomMsgs {
		if m.ChapterID != chap1ID {
			t.Fatalf("message %s expected chapter %s, got %q", m.ID, chap1ID, m.ChapterID)
		}
		if m.EntryType == "" {
			t.Fatalf("message %s missing entry_type", m.ID)
		}
		parts := repo.ListStoryParticipants(m.ID)
		hasChar := false
		hasNPC := false
		for _, p := range parts {
			if p.EntityType == "character" && p.EntityID == charID {
				hasChar = true
			}
			if p.EntityType == "npc" {
				hasNPC = true
			}
		}
		if !hasChar || !hasNPC {
			t.Fatalf("expected both character and npc participants for public msg %s, got %+v", m.ID, parts)
		}
	}

	// 2. Test no_reply participant isolation (inner monologue MUST NOT write NPCs into story_participants)
	noReplyMsg := domain.Message{
		ID:            domain.NewULID(),
		WorldID:       domain.DefaultWorldID,
		RoomID:        roomID,
		ChapterID:     chap1ID,
		SenderType:    domain.SenderUser,
		EntryType:     domain.EntryTypeDialogue,
		SenderID:      "user-sub-1",
		CharacterID:   charID,
		Content:       "(I silently wonder who can be trusted here.)",
		StarTimestamp: st1.ToTimestamp() + 2,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	}
	rc := sd.GetOrDefaultRoom(roomID)
	noReplyParts := director.BuildStoryParticipantsForMessage(noReplyMsg, rc, &domain.PlayerCharacterContext{ID: charID}, true)
	if len(noReplyParts) != 1 || noReplyParts[0].EntityType != "character" || noReplyParts[0].EntityID != charID || noReplyParts[0].ParticipantRole != domain.ParticipantRoleSpeaker {
		t.Fatalf("no_reply must only index speaker character, got %+v", noReplyParts)
	}

	// 3. Test time jump >= 60 mins opens Chapter 2 and asynchronously generates & translates Chapter 1's title
	_, err = sd.HandleUserMessageWithLocale(ctx, roomID, "user-sub-1", "旅人", charID, nil, "兩個小時後，我走出酒館看向夜空。", "zh-TW")
	if err != nil {
		t.Fatalf("HandleUserMessage 2 failed: %v", err)
	}

	sd.WaitBackgroundTasks()

	chaptersAfter := repo.ListChapters()
	if len(chaptersAfter) != 2 {
		t.Fatalf("expected 2 chapters after 2-hour jump, got %d", len(chaptersAfter))
	}
	prevChap := chaptersAfter[0]
	if prevChap.TitleStatus != domain.ChapterTitleStatusGenerated {
		t.Fatalf("expected chapter 1 title_status generated, got %q", prevChap.TitleStatus)
	}
	if prevChap.TitleCanonical != "Lanterns Over Harbor Tavern" {
		t.Fatalf("expected generated canonical title, got %q", prevChap.TitleCanonical)
	}
	if prevChap.TitleTranslations["zh-TW"] != "[zh-TW] Lanterns Over Harbor Tavern" {
		t.Fatalf("expected zh-TW translation on chapter 1, got %+v", prevChap.TitleTranslations)
	}

	// 4. Test EntryType mapping for world_event and action_only
	if got := domain.ResolveEntryType(domain.Message{SenderType: domain.SenderNarrator}, true); got != domain.EntryTypeWorldEvent {
		t.Fatalf("expected world_event for major narrator beat, got %q", got)
	}
	if got := domain.ResolveEntryType(domain.Message{SenderType: domain.SenderNPC, BeatType: domain.BeatActionOnly}, false); got != domain.EntryTypeAction {
		t.Fatalf("expected action for action_only beat, got %q", got)
	}
}
