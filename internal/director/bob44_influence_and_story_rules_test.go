package director_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestBOB44_TriAxisInfluenceCognitiveIsolationAndModifiers(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	speaker := &domain.PlayerCharacterContext{
		ID:      "char-p1",
		WorldID: wp.ID,
		Name:    "希琳",
		VisibilityProfile: domain.VisibilityProfile{
			Race:               "高貴精靈",
			Gender:             "女性",
			BodyType:           "纖細",
			AppearanceTemplate: "stunning",
			AppearanceNotes:    "銀髮碧眼、穿著輕薄露肩絲裙、整潔乾淨",
			AppearanceNotesEN:  "silver hair, emerald eyes, wearing an alluring low-cut silk dress, neat and tidy",
		},
	}

	maleInnkeeper := domain.NPC{
		ID:                "npc-innkeeper",
		WorldID:           wp.ID,
		Name:              "酒館老闆・布蘭",
		CanonicalName:     "Innkeeper · Bran",
		Race:              "人類",
		Gender:            "男性",
		EntityKind:        domain.NPCEntityKindSentient,
		CanSpeak:          domain.BoolPtr(true),
		AppearanceSummary: "中年男性，正擦拭酒杯",
		CharmProfile:      &domain.NPCCharmProfile{BaseAllure: 45, BasePresence: 55, BaseThreat: 30},
		PersonalityProfile: &domain.NPCPersonalityProfile{
			Courage: 55, Suspicion: 40, Proactivity: 65, Altruism: 60, Extroversion: 72, Directness: 60,
		},
	}
	femaleKnight := domain.NPC{
		ID:         "npc-knight",
		WorldID:    wp.ID,
		Name:       "騎士長・亞瑟琳",
		Race:       "人類",
		Gender:     "女性",
		EntityKind: domain.NPCEntityKindSentient,
		CanSpeak:   domain.BoolPtr(true),
		CharmProfile: &domain.NPCCharmProfile{
			BaseAllure: 52, BasePresence: 75, BaseThreat: 78,
		},
	}

	warmTavern := domain.SceneSnapshot{Location: "橡木桶酒館", Weather: "晴朗微風"}
	stormOutside := domain.SceneSnapshot{Location: "北境荒原路口", Weather: "狂風暴雪"}
	templeScene := domain.SceneSnapshot{Location: "王都聖堂", Weather: "陰雲密佈"}

	// 1. Male NPC in warm tavern -> opposite-sex allure bonus applies + tavern amplifies revealing attire
	warmMale := director.EvaluatePairwiseInfluence(speaker, maleInnkeeper, nil, nil, nil, warmTavern, &wp)
	warmFemale := director.EvaluatePairwiseInfluence(speaker, femaleKnight, nil, nil, nil, warmTavern, &wp)
	if !warmMale.Player.OppositeSexBonusApplied || !warmMale.Player.AllureInteractionActive {
		t.Fatalf("expected opposite-sex allure bonus active for male NPC, got %+v", warmMale.Player)
	}
	if warmFemale.Player.OppositeSexBonusApplied {
		t.Fatalf("expected same-sex NPC not to receive opposite-sex allure bonus")
	}
	if warmMale.Player.Allure <= warmFemale.Player.Allure {
		t.Fatalf("expected opposite-sex warm tavern allure (%d) > same-sex allure (%d)", warmMale.Player.Allure, warmFemale.Player.Allure)
	}

	// 2. Freezing blizzard penalizes revealing attire
	stormMale := director.EvaluatePairwiseInfluence(speaker, maleInnkeeper, nil, nil, nil, stormOutside, &wp)
	if stormMale.Player.Allure >= warmMale.Player.Allure {
		t.Fatalf("expected blizzard exposure penalty (%d) < warm tavern (%d)", stormMale.Player.Allure, warmMale.Player.Allure)
	}

	// 3. Solemn temple penalizes exposure and boosts refined/high presence
	templeMale := director.EvaluatePairwiseInfluence(speaker, maleInnkeeper, nil, nil, nil, templeScene, &wp)
	if templeMale.Player.Allure >= warmMale.Player.Allure {
		t.Fatalf("expected solemn temple to penalize revealing allure (%d vs warm %d)", templeMale.Player.Allure, warmMale.Player.Allure)
	}

	// 4. Cognitive isolation: unconfirmed / suspected title must NOT grant presence/threat bonus;
	// only confirmed non-suspected fact known by THAT NPC counts.
	baseInf := director.ComputePlayerInfluenceForNPC(speaker, &maleInnkeeper, []domain.NPCKnowledgeFact{
		{NPCID: maleInnkeeper.ID, TargetCharID: speaker.ID, FactCategory: "identity", FactContent: "自稱王國大將軍與伯爵", IsSuspected: true},
	}, nil, warmTavern, &wp)
	if baseInf.KnownPrestigiousTitle || baseInf.KnownIntimidatingTitle {
		t.Fatalf("suspected fact must not activate prestigious/intimidating title bonuses: %+v", baseInf)
	}

	confirmedInf := director.ComputePlayerInfluenceForNPC(speaker, &maleInnkeeper, []domain.NPCKnowledgeFact{
		{NPCID: maleInnkeeper.ID, TargetCharID: speaker.ID, FactCategory: "identity", FactContent: "王室領主暨銀獅將軍", IsSuspected: false},
	}, nil, warmTavern, &wp)
	if !confirmedInf.KnownPrestigiousTitle || !confirmedInf.KnownIntimidatingTitle {
		t.Fatalf("expected confirmed title fact to activate prestigious and intimidating bonuses: %+v", confirmedInf)
	}
	if confirmedInf.Presence <= baseInf.Presence || confirmedInf.Threat <= baseInf.Threat {
		t.Fatalf("expected confirmed noble/general knowledge to boost presence (%d > %d) & threat (%d > %d)",
			confirmedInf.Presence, baseInf.Presence, confirmedInf.Threat, baseInf.Threat)
	}
}

func TestBOB44_CreatureIsolationAndThreatCoercionBacklash(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	intimidatingPlayer := &domain.PlayerCharacterContext{
		ID:      "char-p2",
		WorldID: wp.ID,
		VisibilityProfile: domain.VisibilityProfile{
			Race:     "人類",
			Gender:   "男性",
			BodyType: "壯碩",
			VisibleEquipment: domain.CardEntryList{
				{Value: "精鋼重劍", Status: domain.CardStatusConfirmed},
				{Value: "全套板甲", Status: domain.CardStatusConfirmed},
			},
		},
	}

	elderDragon := domain.NPC{
		ID:                "npc-dragon",
		WorldID:           wp.ID,
		Name:              "古龍・阿爾凱因",
		Race:              "龍",
		SizeTier:          domain.SizeTierColossal,
		EntityKind:        domain.NPCEntityKindCreature,
		CanSpeak:          domain.BoolPtr(false),
		AppearanceSummary: "龐大無匹的黑鱗古龍",
	}
	lowAlley := domain.SceneSnapshot{Location: "貧民窟暗巷", Weather: "陰雲密佈"}
	dragonAssess := director.EvaluatePairwiseInfluence(intimidatingPlayer, elderDragon, nil, nil, nil, lowAlley, &wp)
	if !dragonAssess.IsCreature || dragonAssess.Player.AllureInteractionActive || dragonAssess.NPC.Allure != 0 {
		t.Fatalf("expected creature to skip allure/romance completely: %+v", dragonAssess)
	}
	if dragonAssess.NPC.Threat < 90 || dragonAssess.ThreatDiff >= 0 {
		t.Fatalf("expected colossal elder dragon to dominate physical threat (%d, diff=%d)", dragonAssess.NPC.Threat, dragonAssess.ThreatDiff)
	}

	timidPeddler := domain.NPC{
		ID:         "npc-peddler",
		WorldID:    wp.ID,
		Name:       "膽怯小販",
		Race:       "人類",
		Gender:     "男性",
		EntityKind: domain.NPCEntityKindSentient,
		CanSpeak:   domain.BoolPtr(true),
		CharmProfile: &domain.NPCCharmProfile{
			BaseAllure: 30, BasePresence: 25, BaseThreat: 15,
		},
		PersonalityProfile: &domain.NPCPersonalityProfile{
			Courage: 22, Suspicion: 50, Proactivity: 40, Altruism: 45, Extroversion: 45, Directness: 50,
		},
	}
	coercion := director.EvaluatePairwiseInfluence(intimidatingPlayer, timidPeddler, nil, nil, nil, lowAlley, &wp)
	if !coercion.IntimidationEffective || !coercion.CoercionYieldLikely || coercion.HighSecurityBacklash {
		t.Fatalf("expected high threat gap against timid target in low-security alley to trigger coercion yield without guard backlash: %+v", coercion)
	}

	castleHall := domain.SceneSnapshot{Location: "王宮正殿", Weather: "晴朗微風"}
	backlash := director.EvaluatePairwiseInfluence(intimidatingPlayer, timidPeddler, nil, nil, nil, castleHall, &wp)
	if !backlash.HighSecurityBacklash {
		t.Fatalf("expected intimidation in high-security royal hall to flag HighSecurityBacklash: %+v", backlash)
	}
}

type refusalCloudStreamer struct {
	reply string
}

func (s *refusalCloudStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, _ director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	if onChunk != nil && s.reply != "" {
		_ = onChunk(s.reply)
	}
	return s.reply, nil
}

func (s *refusalCloudStreamer) Complete(_ context.Context, _, _ string) (string, error) {
	return s.reply, nil
}

type cleanFallbackStreamer struct {
	reply string
	calls int
}

func (s *cleanFallbackStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, _ director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	s.calls++
	if onChunk != nil {
		_ = onChunk(s.reply)
	}
	return s.reply, nil
}

func (s *cleanFallbackStreamer) Complete(_ context.Context, _, _ string) (string, error) {
	s.calls++
	return s.reply, nil
}

func TestBOB44_CloudRefusalAutoFailoverToOllama(t *testing.T) {
	cloud := &refusalCloudStreamer{reply: "I'm sorry, but I can't fulfill this request because it violates my safety guidelines."}
	ollama := &cleanFallbackStreamer{reply: "She leans closer by the fireplace, her breath warm against his collar."}

	router := director.NewFallbackStreamer([]director.NamedStreamer{
		{Key: "groq-primary", Name: "groq", Model: "llama-3.3-70b", Streamer: cloud},
		{Key: "ollama-local", Name: "ollama", Model: "qwen3:14b", Streamer: ollama},
	}, 2*time.Second, nil)

	var streamed strings.Builder
	out, err := router.StreamTurn(context.Background(), domain.RoomContext{}, nil, director.TurnSpec{}, "", func(chunk string) error {
		streamed.WriteString(chunk)
		return nil
	})
	if err != nil {
		t.Fatalf("expected failover to succeed cleanly, got %v", err)
	}
	if ollama.calls != 1 || out != ollama.reply {
		t.Fatalf("expected ollama fallback to answer, got calls=%d out=%q", ollama.calls, out)
	}
	if strings.Contains(strings.ToLower(streamed.String()), "safety guidelines") {
		t.Fatalf("cloud refusal leaked to client stream before failover: %q", streamed.String())
	}

	// Complete() must also fail over when cloud returns refusal
	compOut, err := router.Complete(context.Background(), "sys", "usr")
	if err != nil || compOut != ollama.reply {
		t.Fatalf("expected Complete() failover to return ollama output, got err=%v out=%q", err, compOut)
	}
}

func TestBOB44_SpawnedNPCRelationshipInitAndPhysicalCharmPersistence(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()

	st := domain.StarTime{Year: 1100, Month: 2, Day: 10, Hour: 18, Minute: 0}
	charID := "01JCHARBOB44REL00000001"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "阿萊克斯",
		CurrentStarTime:      &st,
		CurrentStarTimestamp: st.ToTimestamp(),
	})

	spec := director.SpawnedNPCSpec{
		Name:                      "重病的父親・加雷斯",
		CanonicalName:             "Ailing Father · Gareth",
		Race:                      "人類",
		Gender:                    "男性",
		BodyType:                  "slender",
		SizeTier:                  domain.SizeTierMedium,
		EntityKind:                domain.NPCEntityKindSentient,
		CanSpeak:                  domain.BoolPtr(true),
		AppearanceSummary:         "臥病在床的中年男子，消瘦但眉眼間與旅人神似",
		PersonaPrompt:             "重病纏身的父親，深怕來不及將遺物與盤纏交到孩子手中",
		InitialAcquaintanceStatus: domain.AcquaintanceTrusted,
		InitialAffinity:           func() *int { v := 82; return &v }(),
		InitialRelationshipFact:   "是阿萊克斯的親生父親，多年相依為命",
	}

	rawDelta, _ := json.Marshal(director.SceneTransitionDelta{
		IsTransition:       true,
		Reason:             "重病的父親現身",
		EngagedNPCNames:    []string{spec.Name},
		RespondingNPCNames: []string{spec.Name},
		SpawnedNPCs:        []director.SpawnedNPCSpec{spec},
	})
	llm := &dualTrackCompleterStreamer{
		transitionResp: string(rawDelta),
		layer3RespQueue: []string{
			`{"beats":[{"beat_type":"dialogue","speaker_id":"ignored","action":"coughs weakly and clasps your hand","dialogue":"You finally made it home in time.","internal_thought":"Thank the stars they returned before my strength gave out.","affinity_delta":2,"acquaintance_status":"trusted"}]}`,
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, llm, 3, nil)
	d.SetCompleter(llm)

	rc := d.GetOrDefaultRoomForWorldAndCharacter("cottage-1", wp.ID, charID)
	rc.NPCs = nil
	rc.Scene.StarTime = &st
	rc.Scene.StarTimestamp = st.ToTimestamp()

	// Run transition directly + verify persistence through director helper
	delta := director.SceneTransitionDelta{
		IsTransition:       true,
		EngagedNPCNames:    []string{spec.Name},
		RespondingNPCNames: []string{spec.Name},
		SpawnedNPCs:        []director.SpawnedNPCSpec{spec},
	}
	cal := domain.CalendarConfig{ID: "orion_standard", EraLabel: "星歷", IsCanonical: true}
	_, spawned, _ := director.ApplySceneTransitionToRoomWithWorld(&rc, &delta, "推開木門探望重病的父親", st.ToTimestamp(), cal, true, &wp)
	if len(spawned) != 1 {
		t.Fatalf("expected 1 spawned NPC, got %d", len(spawned))
	}
	if spawned[0].Gender != "male" || spawned[0].SizeTier != domain.SizeTierMedium || spawned[0].CharmProfile == nil {
		t.Fatalf("expected structured gender/size_tier/CharmProfile on spawned NPC, got %+v", spawned[0])
	}
	if spawned[0].InitialAcquaintanceStatus != domain.AcquaintanceTrusted || spawned[0].InitialAffinity == nil || *spawned[0].InitialAffinity != 82 {
		t.Fatalf("expected story initial relationship on spawned NPC, got status=%q aff=%v", spawned[0].InitialAcquaintanceStatus, spawned[0].InitialAffinity)
	}
	if _, _, fact := director.ResolveSpawnedNPCInitialRelationship(spec); fact == "" {
		t.Fatalf("expected non-empty initial relationship fact")
	}

	// Viewer projection must strip CharmProfile and transient initial relationship seed fields
	sanitized := domain.SanitizeNPCForViewer(spawned[0], nil, st.ToTimestamp())
	if sanitized.CharmProfile != nil || sanitized.InitialAffinity != nil || sanitized.InitialRelationshipFact != "" {
		t.Fatalf("SanitizeNPCForViewer leaked backend-only fields: %+v", sanitized)
	}
}
