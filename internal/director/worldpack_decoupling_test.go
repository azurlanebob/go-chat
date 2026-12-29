package director_test

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func buildStarshipSciFiWorldPack() domain.WorldPack {
	return domain.WorldPack{
		ID:                     "world_starship",
		Name:                   "Nebula Vanguard（星際戰艦）",
		DisplayName:            "Nebula Vanguard",
		Slug:                   "nebula-vanguard",
		Genre:                  "scifi_starship",
		Description:            "星際戰艦「破曉號」的多角色宇宙航行與危機處理敘事世界。",
		IsActive:               true,
		DefaultLocale:          domain.DefaultLocale,
		LocalizationTonePrompt: "for the hard sci-fi starship RPG \"Nebula Vanguard\". Keep aerospace terminology, ship deck names, and cybernetic ranks consistent.",
		DefaultActorLabel:      "無名船員",
		DefaultActorLabelEN:    "Nameless Crewmember",
		DefaultOriginLabel:     "見習工程員",
		DefaultOriginLabelEN:   "Junior Engineer",
		DefaultRoomID:          "bridge-1",
		GenreRules: domain.WorldGenreRules{
			WorldPrompt:                "銀河邊境星際戰艦「破曉號」：曲速航行、AI 協作與深空殖民站交織的硬科幻宇宙。",
			NarratorStyle:              "冷冽精準、富有星艦艙室聲光與太空張力的科幻旁白",
			CausalityInterventionStyle: "氣密艙門自動鎖死、艦載 AI 權限警報或重力緩衝失效等物理規則自然阻止",
			ForbiddenConcepts: []string{
				"龍與地下城", "吟遊詩人", "精靈魔法", "劍與魔法",
			},
			NonLocationNouns: []string{
				"控制台", "全息桌", "艦長席", "艙門",
			},
			SceneClues: []string{
				"艦長", "領航員", "維修技師", "android", "cyborg", "warp core",
			},
			KnownLocations: []domain.KnownLocationRule{
				{Keyword: "曲速機房", Location: "主曲速機房"},
				{Keyword: "醫療艙", Location: "第三醫療艙"},
			},
			RoleAliases: []domain.RoleAliasRule{
				{Keyword: "android", Role: "維修技師", Race: "仿生人"},
				{Keyword: "cyborg", Role: "艦橋軍官", Race: "改造人"},
				{Keyword: "engineer", Role: "維修技師", Race: "仿生人"},
			},
			DefaultScene: domain.WorldDefaultScene{
				Location:   "艦橋指揮室",
				Weather:    "真空靜默（人工重力正常）",
				TimeOfDay:  "船鐘第三班次",
				Atmosphere: "低鳴警戒",
				RegionID:   "sector-alpha",
				RegionName: "天鵝座深空航道",
				CalendarID: "federation",
			},
			DefaultNPCs: []domain.WorldDefaultNPC{
				{
					ID:                   "npc-nova",
					Name:                 "艦長・諾瓦",
					Race:                 "改造人",
					RPGClass:             "艦橋指揮官",
					PersonaPrompt:        "經驗豐富的星艦艦長，對任何曲速異常都保持最高戒備。",
					SpeakingStyle:        "簡潔果斷、帶有軍階威嚴",
					LifeGoal:             "帶領破曉號穿越未知星域並全員生還",
					Mobility:             domain.NPCMobilityAnchored,
					HomeLocation:         "艦橋指揮室",
					AppearanceSummary:    "左太陽穴嵌入銀色神經界面、身穿深藍艦長制服",
					AppearanceSeedPrompt: "cinematic sci-fi photograph portrait of a cyborg starship captain, subtle silver neural temple implant, navy fleet uniform",
					VisualSeed:           888001,
					Mood:                 "專注",
					PersonalityProfile: &domain.NPCPersonalityProfile{
						Courage:      92,
						Suspicion:    78,
						Proactivity:  84,
						Altruism:     70,
						Extroversion: 45,
						Directness:   88,
						Traits:       []string{"戰術冷靜", "守護船員"},
					},
				},
				{
					ID:                   "npc-vex",
					Name:                 "維修體・Vex",
					Race:                 "仿生人",
					RPGClass:             "維修技師",
					PersonaPrompt:        "高精度的星艦維修仿生人，說話帶有遙測數據比喻。",
					SpeakingStyle:        "客觀條理分明、偶爾流露好奇",
					LifeGoal:             "維持反物質反應爐 99.98% 運作效率",
					Mobility:             domain.NPCMobilityCompanion,
					HomeLocation:         "艦橋指揮室",
					AppearanceSummary:    "碳纖維義體關節外露、虹膜發出青色光子微光",
					AppearanceSeedPrompt: "cinematic sci-fi photograph portrait of an android starship engineer, exposed carbon-fiber neck joints, soft cyan optical iris",
					VisualSeed:           888002,
					Mood:                 "待機",
					PersonalityProfile: &domain.NPCPersonalityProfile{
						Courage:      70,
						Suspicion:    35,
						Proactivity:  76,
						Altruism:     80,
						Extroversion: 55,
						Directness:   95,
						Traits:       []string{"邏輯精密", "忠實可靠"},
					},
				},
			},
		},
		CalendarConfig: domain.WorldCalendarConfig{
			CanonicalID:       "galaxy",
			CanonicalName:     "銀河標準曆",
			CanonicalEraLabel: "銀河曆",
			CanonicalEraEN:    "Galactic Standard",
			MonthsPerYear:     12,
			DaysPerMonth:      30,
			DefaultStartTime:  domain.StarTime{Year: 2380, Month: 4, Day: 12, Hour: 9, Minute: 0},
			Seasons: []domain.WorldCalendarSeason{
				{Months: []int{1, 2, 3}, Label: "第一象限季", LabelEN: "Q1 Cycle"},
				{Months: []int{4, 5, 6}, Label: "第二象限季", LabelEN: "Q2 Cycle"},
			},
			Eras: []domain.CalendarConfig{
				{ID: "galaxy", Name: "銀河標準曆", EraLabel: "銀河曆", YearOffset: 0, IsCanonical: true},
				{ID: "federation", Name: "聯邦艦隊曆", EraLabel: "聯邦曆", YearOffset: -2150, IsCanonical: false},
			},
		},
		Races: []domain.WorldRace{
			{
				Key:            "human",
				Label:          "人類",
				Translations:   map[string]string{"en": "human"},
				VisualTraits:   "一般太空適應體格，常配戴個人通訊耳麥",
				VisualPromptEN: "human starship crewmember",
			},
			{
				Key:            "cyborg",
				Label:          "改造人",
				Translations:   map[string]string{"en": "cyborg"},
				VisualTraits:   "太陽穴或義肢處鑲嵌合金神經接口與細微感測指示燈",
				VisualPromptEN: "cyborg officer with subtle metallic cranial interface",
			},
			{
				Key:            "android",
				Label:          "仿生人",
				Translations:   map[string]string{"en": "android"},
				VisualTraits:   "仿生合成肌膚下可見微細接縫與冷光光子虹膜",
				VisualPromptEN: "android technician with subtle synthetic skin seams and glowing optical iris",
			},
		},
		OccupationBaselines: map[string]domain.OccupationBaseline{
			"commander": {
				Key:          "commander",
				Label:        "艦橋指揮官",
				Translations: map[string]string{"en": "commander"},
				Dimensions: map[string][2]int{
					"courage": {70, 95}, "suspicion": {55, 85}, "proactivity": {65, 95},
					"altruism": {50, 85}, "extroversion": {35, 70}, "directness": {65, 95},
				},
			},
			"engineer": {
				Key:          "engineer",
				Label:        "維修技師",
				Translations: map[string]string{"en": "engineer"},
				Dimensions: map[string][2]int{
					"courage": {50, 80}, "suspicion": {25, 55}, "proactivity": {60, 90},
					"altruism": {60, 90}, "extroversion": {35, 75}, "directness": {70, 98},
				},
			},
		},
		StartingCharacterPolicy: domain.StartingCharacterPolicy{
			AllowUnlimitedStartingWealth: true,
			MaxStartingEquipmentTier:     1,
			MaxStartingTraits:            2,
			DefaultAge:                   28,
			DefaultAppearanceTemplate:    "crew",
			DefaultAppearanceNotes:       "標準艦隊體格",
		},
		VisualPipeline: domain.VisualPipelineConfig{
			WorkflowTemplate:         "realistic_scifi_photography_sdxl",
			StyleLabel:               "Realistic Sci-Fi Photography",
			BasePositive:             "realistic cinematic sci-fi film still, 35mm anamorphic framing, cold starship bridge lighting, detailed metallic armor fabric",
			BaseNegative:             "medieval, fantasy sword, painterly oil, cartoon, anime, watermark",
			PortraitPrefixEN:         "realistic cinematic sci-fi photograph portrait of a",
			DefaultFallbackSubjectEN: "realistic cinematic sci-fi photograph portrait of a starship crewmember",
			DefaultAttireEN:          "sleek dark fleet jumpsuit, composed expression",
			AppearanceTraitKeywords: []domain.VisualKeywordPair{
				{Keyword: "神經介面", English: "sleek neural temple implant"},
				{Keyword: "光子虹膜", English: "glowing cyan optical iris"},
			},
		},
	}
}

type capturePromptStreamer struct {
	mu      sync.Mutex
	prompts []string
}

func (s *capturePromptStreamer) StreamTurn(ctx context.Context, room domain.RoomContext, history []domain.Message, turn director.TurnSpec, triggerReason string, onChunk func(chunk string) error) (string, error) {
	wp := director.WorldPackFromContext(ctx)
	sys := director.BuildSystemPromptWithWorld(room, turn, triggerReason, wp)
	s.mu.Lock()
	s.prompts = append(s.prompts, sys)
	s.mu.Unlock()
	reply := "Telemetry nominal across Sector Alpha."
	if err := onChunk(reply); err != nil {
		return "", err
	}
	return reply, nil
}

type spyCompleter struct {
	mu         sync.Mutex
	lastSystem string
}

func (c *spyCompleter) Complete(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	c.mu.Lock()
	c.lastSystem = systemPrompt
	c.mu.Unlock()
	return `{"translated_text": "星區阿爾法遙測一切正常。"}`, nil
}

type spyWorldRepo struct {
	*repository.MemoryMessageRepository
	getCalls atomic.Int32
}

func (r *spyWorldRepo) GetWorldPack(ctx context.Context, worldID string) (*domain.WorldPack, error) {
	r.getCalls.Add(1)
	time.Sleep(15 * time.Millisecond)
	return r.MemoryMessageRepository.GetWorldPack(ctx, worldID)
}

func TestSecondSciFiWorldPackEndToEndDecoupling(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	scifi := buildStarshipSciFiWorldPack()
	if err := repo.UpsertWorldPack(ctx, scifi); err != nil {
		t.Fatalf("UpsertWorldPack failed: %v", err)
	}

	mem := repository.NewMemoryCacheAndBroker()
	streamer := &capturePromptStreamer{}
	d := director.NewSceneDirector(repo, mem, mem, streamer, 3, nil)

	// 1. Room baseline & NPCs initialized strictly from world_starship WorldPack
	rc := d.GetOrDefaultRoomForWorld("bridge-9", "world_starship")
	if rc.WorldID != "world_starship" || rc.Scene.Location != "艦橋指揮室" || rc.Scene.CalendarID != "federation" {
		t.Fatalf("unexpected sci-fi room initialization: %+v", rc.Scene)
	}
	if len(rc.NPCs) != 2 || rc.NPCs[0].ID != "npc-nova" || rc.NPCs[1].ID != "npc-vex" {
		t.Fatalf("unexpected sci-fi NPCs: %+v", rc.NPCs)
	}
	if rc.Scene.StarTime == nil || rc.Scene.StarTime.Year != 2380 {
		t.Fatalf("expected starship starting year 2380, got %+v", rc.Scene.StarTime)
	}

	// 2. Round execution injects WorldPack into LLM prompts with zero medieval contamination
	msgs, err := d.HandleUserMessage(ctx, "bridge-9", "crew-1", "無名船員", "艦長・諾瓦，檢查主曲速核心狀態！")
	if err != nil {
		t.Fatalf("HandleUserMessage failed: %v", err)
	}
	if len(msgs) == 0 || msgs[0].WorldID != "world_starship" {
		t.Fatalf("expected persisted message to carry world_starship world_id, got %+v", msgs)
	}
	if len(streamer.prompts) == 0 {
		t.Fatalf("expected system prompt captured by streamer")
	}
	prompt := streamer.prompts[0]
	for _, want := range []string{"Nebula Vanguard", "銀河曆 2380 年", "聯邦曆 230 年", "勇氣充沛", "無名船員", "維修體・Vex"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("expected sci-fi prompt to contain %q, got:\n%s", want, prompt)
		}
	}
	cyborgPrompt := director.BuildSystemPromptWithWorld(rc, director.TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   "npc-nova",
		SenderName: "艦長・諾瓦",
		NPC:        &rc.NPCs[0],
		Speaker:    &domain.PlayerCharacterContext{VisibilityProfile: domain.VisibilityProfile{Race: "改造人", AppearanceNotes: "標準艦隊體格"}},
	}, "對話", &scifi)
	if !strings.Contains(cyborgPrompt, "太陽穴或義肢處鑲嵌合金神經接口") {
		t.Fatalf("expected sci-fi race visual traits for speaker race 改造人, got:\n%s", cyborgPrompt)
	}
	for _, leak := range []string{"中世紀", "劍與魔法", "港邊酒館", "奧瑞恩", "Taleweaving"} {
		if strings.Contains(prompt, leak) {
			t.Fatalf("medieval world term %q leaked into sci-fi system prompt:\n%s", leak, prompt)
		}
	}

	// 3. Visual prompt uses WorldPack VisualPipeline (never painterly oil)
	npcVex := rc.NPCs[1]
	npcVex.AppearanceSeedPrompt = ""
	npcVex.AppearanceSummary = "光子虹膜閃爍的銀灰色機械工程師"
	seed := director.BuildDefaultAppearanceSeedPromptWithWorld(npcVex, &scifi)
	vis := director.BuildAvatarVisualPromptWithWorld(seed, "holding a plasma wrench", &scifi)
	if !strings.Contains(vis, scifi.VisualPipeline.BasePositive) || !strings.Contains(vis, "android technician") {
		t.Fatalf("expected sci-fi visual prompt to use WorldPack pipeline & race prompt, got %s", vis)
	}
	if strings.Contains(strings.ToLower(vis), "medieval") || strings.Contains(strings.ToLower(vis), "oil painting") {
		t.Fatalf("medieval visual prompt leaked into sci-fi avatar prompt: %s", vis)
	}

	// 4. Translator uses WorldPack localization tone
	spyComp := &spyCompleter{}
	tr := director.NewLLMTranslator(spyComp, nil)
	translated, err := tr.TranslateWithWorld(ctx, "Telemetry nominal", "en", "zh-TW", &scifi)
	if err != nil || translated == "" {
		t.Fatalf("TranslateWithWorld failed: err=%v tr=%q", err, translated)
	}
	if !strings.Contains(spyComp.lastSystem, "Nebula Vanguard") || strings.Contains(spyComp.lastSystem, "Taleweaving") {
		t.Fatalf("expected sci-fi tone prompt in translator, got:\n%s", spyComp.lastSystem)
	}

	// 5. Scene transition heuristic & forbidden concepts guard use WorldPack rules
	if !director.ShouldEvaluateSceneTransitionWithWorld("我想去曲速機房看看狀況，還有問問 android", false, &scifi) {
		t.Fatalf("expected WorldPack scene clue / location to trigger transition check")
	}
	delta := director.DetectSceneTransitionHeuristicWithWorld("我走去曲速機房跟那位 android 技師說話", rc, &scifi)
	if delta.Location != "主曲速機房" {
		t.Fatalf("expected known location 主曲速機房, got %q", delta.Location)
	}
	var outRc = rc.Clone()
	director.ApplySceneTransitionToRoomWithWorld(&outRc, &director.SceneTransitionDelta{
		IsTransition: true,
		Location:     "龍與地下城酒吧",
		SpawnedNPCs: []director.SpawnedNPCSpec{
			{Name: "吟遊詩人", Race: "精靈", RPGClass: "吟遊詩人"},
		},
	}, "去龍與地下城酒吧", 0, scifi.CalendarByID("federation"), false, &scifi)
	if outRc.Scene.Location == "龍與地下城酒吧" {
		t.Fatalf("expected Sci-Fi ForbiddenConcepts to reject out-of-world medieval location")
	}
	for _, n := range outRc.NPCs {
		if n.Name == "吟遊詩人" {
			t.Fatalf("expected Sci-Fi ForbiddenConcepts to reject out-of-world medieval NPC")
		}
	}
}

func TestWorldPackSingleflightCacheAndInvalidation(t *testing.T) {
	ctx := context.Background()
	memRepo := repository.NewMemoryMessageRepository()
	scifi := buildStarshipSciFiWorldPack()
	_ = memRepo.UpsertWorldPack(ctx, scifi)

	spyRepo := &spyWorldRepo{MemoryMessageRepository: memRepo}
	memBroker := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(spyRepo, memBroker, memBroker, &capturePromptStreamer{}, 3, nil)

	// Clear Redis so concurrent calls test singleflight + repo hit -> single load
	_ = memBroker.InvalidateWorldPack(ctx, "world_starship")

	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			rc := d.GetOrDefaultRoomForWorld("sf-sync", "world_starship")
			if rc.WorldID != "world_starship" {
				t.Errorf("expected world_starship, got %q", rc.WorldID)
			}
		}()
	}
	wg.Wait()

	if calls := spyRepo.getCalls.Load(); calls != 1 {
		t.Fatalf("expected singleflight to collapse concurrent loads into 1 repo call, got %d", calls)
	}

	// Update WorldPack & invalidate -> loads updated version from repo
	scifi.Description = "Updated Sci-Fi Description v2"
	_ = memRepo.UpsertWorldPack(ctx, scifi)
	d.InvalidateWorldPackCache(ctx, "world_starship")
	rc2 := d.GetOrDefaultRoomForWorld("sf-sync-2", "world_starship")
	if rc2.Scene.WorldID != "world_starship" || spyRepo.getCalls.Load() < 2 {
		t.Fatalf("expected cache invalidation to reload WorldPack, calls=%d", spyRepo.getCalls.Load())
	}
}

func TestPersonalitySixDimensionsAndLegacyCompatibility(t *testing.T) {
	// 1. Legacy 4-dimension JSON payload must still unmarshal and provide EffectiveSuspicion()
	legacyJSON := `{"suspicion_level": 82, "directness": 45, "warmth": 70, "curiosity": 60, "traits": ["謹慎"]}`
	var legacyProf domain.NPCPersonalityProfile
	if err := json.Unmarshal([]byte(legacyJSON), &legacyProf); err != nil {
		t.Fatalf("failed to unmarshal legacy profile: %v", err)
	}
	legacyProf.NormalizeDimensions()
	if legacyProf.EffectiveSuspicion() != 82 || legacyProf.Suspicion != 82 {
		t.Fatalf("expected EffectiveSuspicion=82 for legacy payload, got suspicion=%d susp_level=%d", legacyProf.Suspicion, legacyProf.SuspicionLevel)
	}
	if legacyProf.Courage != 50 || legacyProf.Proactivity != 60 || legacyProf.Altruism != 70 || legacyProf.Extroversion != 70 {
		t.Fatalf("expected mapped 6-dim defaults from legacy 4-dim payload, got %+v", legacyProf)
	}

	// 2. Full 6-dimension JSON takes precedence for Suspicion -> SuspicionLevel
	sixDimJSON := `{"courage": 90, "suspicion": 25, "proactivity": 88, "altruism": 92, "extroversion": 80, "directness": 75, "traits": ["熱心"]}`
	var sixProf domain.NPCPersonalityProfile
	if err := json.Unmarshal([]byte(sixDimJSON), &sixProf); err != nil {
		t.Fatalf("failed to unmarshal 6-dim profile: %v", err)
	}
	sixProf.NormalizeDimensions()
	if sixProf.EffectiveSuspicion() != 25 || sixProf.SuspicionLevel != 25 {
		t.Fatalf("expected EffectiveSuspicion=25 & synced SuspicionLevel=25, got %+v", sixProf)
	}

	// 3. DefaultMedievalWorldPack uses Realistic Medieval Photography and no painterly oil
	med := domain.DefaultMedievalWorldPack()
	if med.ID != domain.DefaultWorldID {
		t.Fatalf("expected DefaultWorldID world_medieval, got %q", med.ID)
	}
	if !strings.Contains(strings.ToLower(med.VisualPipeline.StyleLabel), "realistic medieval photography") ||
		strings.Contains(strings.ToLower(med.VisualPipeline.BasePositive), "oil") {
		t.Fatalf("expected realistic photography pipeline in world_medieval, got %+v", med.VisualPipeline)
	}
}

func TestNonNegativeLocalCalendarFormatting(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	cal := wp.CalendarByID("orion") // offset = -1000

	cases := []struct {
		starYear int
		want     string
		forbid   string
	}{
		{starYear: 900, want: "奧瑞恩建國前 100 年", forbid: "-"},
		{starYear: 1000, want: "奧瑞恩建國元年", forbid: "-"},
		{starYear: 1100, want: "奧瑞恩曆 100 年", forbid: "-"},
	}

	for _, tc := range cases {
		got := wp.FormatStarTime(domain.StarTime{Year: tc.starYear, Month: 1, Day: 1, Hour: 8, Minute: 0}, &cal)
		if !strings.Contains(got, tc.want) {
			t.Fatalf("year=%d: expected formatted string containing %q, got %q", tc.starYear, tc.want, got)
		}
		if strings.Contains(got, tc.forbid) || strings.Contains(strings.ToLower(got), "offset") {
			t.Fatalf("year=%d: forbidden technical/negative token leaked in %q", tc.starYear, got)
		}
	}
}
