package director_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestCloudflareWorkersAIGeneratorRequestAndDecode(t *testing.T) {
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	b64 := base64.StdEncoding.EncodeToString(pngBytes)

	var gotPath, gotAuth string
	var gotBody map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result":  map[string]string{"image": b64},
		})
	}))
	defer srv.Close()

	gen := director.NewCloudflareWorkersAIGenerator("acct123", "tok_secret", "@cf/black-forest-labs/flux-1-schnell")
	gen.SetBaseURLForTest(srv.URL)

	res, err := gen.GenerateAvatar(context.Background(), director.AvatarGenerateRequest{
		NPCID:  "npc-dyn-1",
		Prompt: "medieval fantasy portrait of a silver-haired female elf",
		Seed:   4242,
		Steps:  4,
	})
	if err != nil {
		t.Fatalf("GenerateAvatar failed: %v", err)
	}
	if gotPath != "/accounts/acct123/ai/run/@cf/black-forest-labs/flux-1-schnell" {
		t.Fatalf("unexpected path: %s", gotPath)
	}
	if _, hasSeed := gotBody["seed"]; hasSeed {
		t.Fatalf("flux-1-schnell payload must NOT include 'seed' (rejected by Cloudflare Workers AI schema), got: %+v", gotBody)
	}
	if gotAuth != "Bearer tok_secret" || gotBody["prompt"] != "medieval fantasy portrait of a silver-haired female elf" || gotBody["steps"] != float64(4) {
		t.Fatalf("unexpected request: auth=%s body=%+v", gotAuth, gotBody)
	}
	if res.ContentType != "image/png" || len(res.ImageBytes) != len(pngBytes) {
		t.Fatalf("unexpected result: ct=%s len=%d", res.ContentType, len(res.ImageBytes))
	}
}

func TestAvatarPromptStrictVisualOnlyAndSeedConsistency(t *testing.T) {
	npc := domain.NPC{
		ID:                "npc-dyn-secret-1",
		Name:              "角落的銀髮女精靈",
		Race:              "精靈",
		RPGClass:          "隱藏刺客大師",
		LifeGoal:          "刺殺王國宰相",
		PersonaPrompt:     "其實活了四百歲的王室暗影刺客",
		AppearanceSummary: "穿著深藍斗篷、眼神清冷的銀髮女精靈",
	}

	seedPrompt := director.BuildDefaultAppearanceSeedPrompt(npc)
	mutableDelta := director.ExtractMutableVisualCues(npc.AppearanceSummary)
	if mutableDelta == "" {
		mutableDelta = "carrying a wooden staff"
	} else {
		mutableDelta = mutableDelta + ", carrying a wooden staff"
	}
	fullPrompt := director.BuildAvatarVisualPrompt(seedPrompt, mutableDelta)

	for _, forbidden := range []string{"刺客", "宰相", "四百", "王室", "assassin", "RPGClass"} {
		if strings.Contains(fullPrompt, forbidden) {
			t.Fatalf("prompt leaked non-visible info %q: %s", forbidden, fullPrompt)
		}
	}
	if strings.Contains(strings.ToLower(seedPrompt), "silver hair") {
		t.Fatalf("BOB-39: mutable hair color must be stripped from immutable seedPrompt, got: %s", seedPrompt)
	}
	if !strings.Contains(fullPrompt, "female elf") || !strings.Contains(fullPrompt, "silver hair") {
		t.Fatalf("expected visible traits in prompt, got: %s", fullPrompt)
	}

	s1 := director.DeriveVisualSeed(npc.ID)
	s2 := director.DeriveVisualSeed(npc.ID)
	if s1 <= 0 || s1 != s2 {
		t.Fatalf("expected deterministic positive seed, got %d and %d", s1, s2)
	}
}

type mockAvatarGen struct {
	mu            sync.Mutex
	activeWorkers int32
	maxConcurrent int32
	calls         []director.AvatarGenerateRequest
}

func (m *mockAvatarGen) GenerateAvatar(_ context.Context, req director.AvatarGenerateRequest) (director.AvatarGenerateResult, error) {
	cur := atomic.AddInt32(&m.activeWorkers, 1)
	m.mu.Lock()
	if cur > m.maxConcurrent {
		m.maxConcurrent = cur
	}
	m.calls = append(m.calls, req)
	m.mu.Unlock()

	time.Sleep(15 * time.Millisecond)
	atomic.AddInt32(&m.activeWorkers, -1)

	return director.AvatarGenerateResult{
		ImageBytes:  []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A},
		ContentType: "image/png",
	}, nil
}

type mockUploader struct {
	mu   sync.Mutex
	keys []string
}

func (u *mockUploader) PutObject(_ context.Context, objectKey, _ string, _ []byte) (string, error) {
	u.mu.Lock()
	u.keys = append(u.keys, objectKey)
	u.mu.Unlock()
	return "https://cdn.azurlane.uk/" + objectKey, nil
}

func TestSequentialAvatarQueueMultiSpawnAndLazyBackfill(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	gen := &mockAvatarGen{}
	up := &mockUploader{}

	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	// Limit to 1 per day initially so 2nd spawned NPC tests lazy backfill on later turn
	d.SetAvatarPipeline(gen, up, 1, 0)
	d.SetCompleter(&scriptCompleter{
		resp: `{
			"is_transition": false,
			"reason": "注意到兩位新人物",
			"engaged_npc_names": [],
			"spawned_npcs": [
				{
					"name": "銀髮女精靈",
					"race": "精靈",
					"rpg_class": "遊俠",
					"appearance_summary": "銀髮清冷的女精靈",
					"appearance_seed_en": "silver-haired female elf with pointed ears and green cloak",
					"persona_prompt": "在角落喝茶",
					"speaking_style": "平靜",
					"suspicion_level": 60
				},
				{
					"name": "獨眼矮人鐵匠",
					"race": "矮人",
					"rpg_class": "鐵匠",
					"appearance_summary": "戴眼罩的壯碩矮人",
					"appearance_seed_en": "stocky dwarf male with braided beard and leather eyepatch",
					"persona_prompt": "在吧台喝酒",
					"speaking_style": "豪爽",
					"suspicion_level": 40
				}
			]
		}`,
	})

	ch, unsub, err := mem.Subscribe(context.Background(), "tavern-1")
	if err != nil {
		t.Fatalf("subscribe failed: %v", err)
	}
	defer unsub()

	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我看到角落坐著銀髮女精靈，吧台旁還有個獨眼矮人鐵匠。"); err != nil {
		t.Fatalf("round 1 failed: %v", err)
	}
	confirmCreationPromptsFromStream(t, d, ch, "tavern-1")
	d.WaitBackgroundTasks()

	if gen.maxConcurrent != 1 {
		t.Fatalf("expected strict concurrency=1, got %d", gen.maxConcurrent)
	}
	if len(gen.calls) != 1 {
		t.Fatalf("expected 1 generated avatar under dailyLimit=1, got %d", len(gen.calls))
	}

	// Now raise daily limit and send a normal round -> lazy backfill must generate the 2nd NPC's missing initial avatar!
	d.SetAvatarPipeline(gen, up, 10, 0)
	d.SetCompleter(nil)
	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "今天天氣不錯。"); err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	d.WaitBackgroundTasks()

	if gen.maxConcurrent != 1 {
		t.Fatalf("expected strict concurrency=1, got %d", gen.maxConcurrent)
	}
	if len(gen.calls) != 2 {
		t.Fatalf("expected lazy backfill to generate 2nd NPC avatar (total 2), got %d", len(gen.calls))
	}

	var avatarUpdatedEvents []domain.WSEvent
	for len(ch) > 0 {
		evt := <-ch
		if evt.Type == "npc.avatar.updated" {
			avatarUpdatedEvents = append(avatarUpdatedEvents, evt)
		}
	}
	if len(avatarUpdatedEvents) != 2 {
		t.Fatalf("expected 2 npc.avatar.updated WS events, got %d", len(avatarUpdatedEvents))
	}
	if avatarUpdatedEvents[0].NPCID == avatarUpdatedEvents[1].NPCID {
		t.Fatalf("expected 2 distinct NPCs to receive avatars, got %+v", avatarUpdatedEvents)
	}
}

func TestAvatarEquipmentChangeAppendsTimelineAndIgnoresRoutineGestures(t *testing.T) {
	if director.ShouldEvaluateAvatarChange("老闆娘微笑點頭並舉杯") {
		t.Fatalf("routine gesture must not trigger avatar evaluation")
	}

	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	gen := &mockAvatarGen{}
	up := &mockUploader{}

	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetAvatarPipeline(gen, up, 10, 0)

	// Routine round -> 0 Workers AI calls
	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "老闆娘微笑點頭，我也舉杯致意。"); err != nil {
		t.Fatalf("routine round failed: %v", err)
	}
	d.WaitBackgroundTasks()
	if len(gen.calls) != 0 {
		t.Fatalf("expected 0 avatar generations on routine action, got %d", len(gen.calls))
	}

	// Persistent equipment change round -> appends 1 new avatar to npc_avatars while preserving baseline 0_initial.jpg
	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "雷恩把長劍收好，換上一面厚實的鐵盾。"); err != nil {
		t.Fatalf("equipment change round failed: %v", err)
	}
	d.WaitBackgroundTasks()
	if len(gen.calls) != 1 {
		t.Fatalf("expected 1 equipment_changed avatar generation, got %d", len(gen.calls))
	}

	timeline, err := repo.ListNPCAvatars(context.Background(), "npc-knight", -1)
	if err != nil || len(timeline) != 2 {
		t.Fatalf("expected append-only timeline of 2 avatars for npc-knight, got %d err=%v", len(timeline), err)
	}
	if timeline[0].EffectiveStarTimestamp != 0 || timeline[1].TriggerReason != domain.AvatarTriggerEquipmentChanged {
		t.Fatalf("unexpected timeline entries: %+v", timeline)
	}
}

type flakyAvatarGen struct {
	failNext atomic.Bool
	calls    atomic.Int32
}

func (f *flakyAvatarGen) GenerateAvatar(_ context.Context, _ director.AvatarGenerateRequest) (director.AvatarGenerateResult, error) {
	f.calls.Add(1)
	if f.failNext.Swap(false) {
		return director.AvatarGenerateResult{}, errors.New("transient workers ai error")
	}
	return director.AvatarGenerateResult{
		ImageBytes:  []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A},
		ContentType: "image/png",
	}, nil
}

func TestAvatarFailedGenerationRefundsDailyQuota(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	gen := &flakyAvatarGen{}
	gen.failNext.Store(true)
	up := &mockUploader{}

	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	d.SetAvatarPipeline(gen, up, 1, 0)
	d.SetCompleter(&scriptCompleter{
		resp: `{
			"is_transition": false,
			"reason": "注意到新人物",
			"engaged_npc_names": [],
			"spawned_npcs": [
				{
					"name": "吧台旁的精靈少女",
					"race": "精靈",
					"rpg_class": "旅人",
					"appearance_summary": "坐在吧台旁的精靈少女",
					"appearance_seed_en": "young female elf sitting by the tavern bar",
					"persona_prompt": "安靜喝酒",
					"speaking_style": "輕聲",
					"suspicion_level": 50
				}
			]
		}`,
	})

	chFail, unsubFail, _ := mem.Subscribe(context.Background(), "tavern-1")
	defer unsubFail()
	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我看向吧台旁的精靈少女。"); err != nil {
		t.Fatalf("round 1 failed: %v", err)
	}
	confirmCreationPromptsFromStream(t, d, chFail, "tavern-1")
	d.WaitBackgroundTasks()

	if gen.calls.Load() != 1 {
		t.Fatalf("expected 1 failed attempt, got %d", gen.calls.Load())
	}

	// Next round under dailyLimit=1 must still have quota because the failed attempt refunded it
	d.SetCompleter(nil)
	if _, err := d.HandleUserMessage(context.Background(), "tavern-1", "u1", "無名旅人", "我點了一杯麥酒。"); err != nil {
		t.Fatalf("round 2 failed: %v", err)
	}
	d.WaitBackgroundTasks()

	if gen.calls.Load() != 2 {
		t.Fatalf("expected lazy backfill to retry after quota refund, got %d calls", gen.calls.Load())
	}
}

func TestAppearanceSeedPromptPrioritizesStructuredNPCGender(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	// Case 1: Name & AppearanceSummary lack gender words (e.g. "拉哈"), structured Gender="male" + existing seed without gender word
	npcWithSeed := domain.NPC{
		ID:                   "npc-raha-1",
		Name:                 "拉哈",
		Race:                 "人類",
		Gender:               "male",
		AppearanceSummary:    "體格精實，未穿上衣，背負長弓與長矛，眼神銳利。",
		AppearanceSeedPrompt: "athletic build, shirtless, carrying a longbow and spear, sharp eyes",
	}
	seed1 := director.BuildDefaultAppearanceSeedPromptWithWorld(npcWithSeed, &wp)
	if !strings.Contains(seed1, "male human man") {
		t.Fatalf("expected structured Gender=male to inject 'male human man' into seed without gender words, got %q", seed1)
	}

	// Case 2: AppearanceSeedPrompt is empty, structured Gender="male", no gender keywords in text
	npcNoSeed := domain.NPC{
		ID:                "npc-raha-2",
		Name:              "拉哈",
		Race:              "人類",
		Gender:            "男性",
		AppearanceSummary: "體格精實，未穿上衣，眼神銳利。",
	}
	seed2 := director.BuildDefaultAppearanceSeedPromptWithWorld(npcNoSeed, &wp)
	if !strings.Contains(seed2, "male human") {
		t.Fatalf("expected structured Gender=男性 to produce 'male human' in seed prompt, got %q", seed2)
	}

	// Case 3: Structured Gender="female" overrides/anchors even when description has no gender word
	npcFemale := domain.NPC{
		ID:                   "npc-aria-1",
		Name:                 "艾莉亞",
		Race:                 "精靈",
		Gender:               "female",
		AppearanceSummary:    "披著深藍斗篷，背負長弓。",
		AppearanceSeedPrompt: "wearing a dark blue cloak, carrying a longbow",
	}
	seed3 := director.BuildDefaultAppearanceSeedPromptWithWorld(npcFemale, &wp)
	if !strings.Contains(seed3, "female") || !strings.Contains(seed3, "woman") || !strings.Contains(seed3, "elf") {
		t.Fatalf("expected structured Gender=female to inject female/woman/elf into seed prompt, got %q", seed3)
	}
}

func TestResolveSpawnedNPCPhysicalInfersGenderWhenEmptyAndCoopSpawnPopulatesGender(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	// Empty spec.Gender should fall back to text inference (previously blocked by dead gender=="neutral" check)
	g, _, _, _ := director.ResolveSpawnedNPCPhysicalAndCharm(director.SpawnedNPCSpec{
		Name:              "年輕男劍士",
		AppearanceSummary: "背負鐵劍的年輕男子",
	}, "人類", domain.NPCEntityKindSentient, "劍士", 123, &wp)
	if g != "male" {
		t.Fatalf("expected inferred gender 'male' when spec.Gender is empty, got %q", g)
	}

	// Explicit neutral must be preserved
	gn, _, _, _ := director.ResolveSpawnedNPCPhysicalAndCharm(director.SpawnedNPCSpec{
		Name:              "神秘旅人",
		Gender:            "neutral",
		AppearanceSummary: "戴著面具的旅人",
	}, "人類", domain.NPCEntityKindSentient, "旅人", 123, &wp)
	if gn != "neutral" {
		t.Fatalf("expected explicit neutral preserved, got %q", gn)
	}

	// Co-op segment NPC creation must populate Gender, BodyType, SizeTier, CharmProfile, and gender-anchored seed
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &spyNarratorStreamer{}, 3, nil)
	rc := d.GetOrDefaultRoomForWorldAndCharacter("tavern-coop-gender", wp.ID, "char-1")
	chCoop, unsubCoop, _ := mem.Subscribe(context.Background(), rc.RoomID)
	defer unsubCoop()
	_, err := d.HandleUserMessageWithComposite(
		context.Background(),
		rc.RoomID,
		"u1",
		"無名旅人",
		"char-1",
		nil,
		"",
		"zh-TW",
		nil,
		[]domain.ComposerSegment{
			{Kind: director.SegmentKindNPC, SpeakerName: "年輕男精靈", Content: "輕輕頷首致意。"},
		},
		false,
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithComposite failed: %v", err)
	}
	confirmCreationPromptsFromStream(t, d, chCoop, rc.RoomID)
	updatedRC := d.GetOrDefaultRoomForWorldAndCharacter(rc.RoomID, wp.ID, "char-1")
	var found *domain.NPC
	for i := range updatedRC.NPCs {
		if updatedRC.NPCs[i].Name == "年輕男精靈" {
			found = &updatedRC.NPCs[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("expected co-op spawned NPC 年輕男精靈 in room")
	}
	if found.Gender != "male" {
		t.Fatalf("expected co-op spawned NPC Gender='male', got %q", found.Gender)
	}
	if found.SizeTier == "" || found.BodyType == "" || found.CharmProfile == nil {
		t.Fatalf("expected co-op spawned NPC physical/charm fields populated, got %+v", found)
	}
	if !strings.Contains(found.AppearanceSeedPrompt, "male elf") {
		t.Fatalf("expected co-op spawned NPC AppearanceSeedPrompt to contain 'male elf', got %q", found.AppearanceSeedPrompt)
	}
}
