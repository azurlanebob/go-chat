package director_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestBOB60_PhysicalProvocationCueDetection(t *testing.T) {
	positives := []string{
		"我打了雷恩的頭一下，然後趕緊縮回來",
		"我對著老闆娘賞了一巴掌",
		"我推了那名傭兵一把",
		"我朝他潑了一杯水",
		"我揪住他的衣領質問",
		"I slap Raine across the face and step back",
		"I hit the knight's head and duck away",
		"I shove the guard back",
		"I splash ale on him",
	}
	for _, p := range positives {
		if !director.HasPhysicalProvocationCue(p) {
			t.Fatalf("expected HasPhysicalProvocationCue(%q) = true", p)
		}
	}

	negatives := []string{
		"我向老闆娘打招呼，點了一杯麥酒",
		"我想打聽北境商隊的消息",
		"我打算明天一早再出發",
		"這把長劍打鐵很結實",
		"I greet the innkeeper warmly and ask about rumors",
		"I tap the wooden counter softly while thinking",
	}
	for _, n := range negatives {
		if director.HasPhysicalProvocationCue(n) {
			t.Fatalf("expected HasPhysicalProvocationCue(%q) = false", n)
		}
	}
}

func TestBOB60_StripWrappingAsterisks(t *testing.T) {
	cases := map[string]string{
		"*sets down the mug*":          "sets down the mug",
		"  **slams his palm down**  ":  "slams his palm down",
		"反手扣住你的手腕":                   "反手扣住你的手腕",
		"*壓低身軀發出低鳴*":                   "壓低身軀發出低鳴",
		"":                             "",
	}
	for in, want := range cases {
		if got := director.StripWrappingAsterisks(in); got != want {
			t.Fatalf("StripWrappingAsterisks(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBOB60_PhysicalProvocationBypassesFastPathSplitsBeatsAndInjectsImmediateReaction(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()

	charID := "01JCHARBOB60PROV000000001"
	st := domain.StarTime{Year: 1100, Month: 1, Day: 2, Hour: 20, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "無名旅人",
		CurrentStarTime:      &st,
		CurrentStarTimestamp: st.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{
			Race:     "人類",
			Gender:   "男性",
			BodyType: "勻稱",
		},
	})

	// Simulate Decision 2 classifying a mild head-hit as ordinary "dialogue" — backend must still
	// upgrade the provoked targeted NPC to interrupt and inject physical counter-reaction guidance.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody struct {
			Questions map[string]struct {
				Instructions string `json:"instructions"`
			} `json:"questions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		answers := map[string]any{
			"intent_type":              map[string]any{"type": "choice", "choice": "chat"},
			"round_mode":               map[string]any{"type": "choice", "choice": "npc_beats"},
			"estimated_elapsed_bucket": map[string]any{"type": "choice", "choice": "brief"},
			"asset_op":                 map[string]any{"type": "choice", "choice": "none"},
			"world_op":                 map[string]any{"type": "choice", "choice": "none"},
			"needs_detail_extraction":  map[string]any{"type": "noul", "noul": 0.01},
			"has_new_npc_mention":      map[string]any{"type": "noul", "noul": 0.01},
			"is_scene_transition":      map[string]any{"type": "noul", "noul": 0.01},
			"is_visual_dirty":          map[string]any{"type": "noul", "noul": 0.01},
			"guard_injection_detected": map[string]any{"type": "noul", "noul": 0.01},
			"guard_out_of_world":       map[string]any{"type": "noul", "noul": 0.01},
			"include_narrator":         map[string]any{"type": "noul", "noul": 0.0},
		}
		for k, q := range reqBody.Questions {
			if strings.HasPrefix(k, "npc_role_") {
				if strings.Contains(q.Instructions, "雷恩") {
					answers[k] = map[string]any{"type": "choice", "choice": "dialogue"}
				} else {
					answers[k] = map[string]any{"type": "choice", "choice": "silent_observe"}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}))
	defer srv.Close()

	qcs := &queueCompleterStreamer{
		layer3Resps: []string{
			// Even if the LLM returns asterisks around action and puts both action + dialogue in one beat,
			// backend must strip asterisks and split into 2 sequential messages (action_only -> interrupt).
			`{"beats":[{"beat_type":"narrator","speaker_id":"narrator","action":"酒館內的喧鬧驟然一靜。","dialogue":null},{"beat_type":"interrupt","speaker_id":"npc-knight","action":"*雷恩眼神一冷，疾步上前反手扣住你的手腕*","dialogue":"動手前先掂量自己的斤兩。","internal_thought":"This stranger dares strike me in public—stay ready."}]}`,
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, qcs, 3, nil)
	defer d.WaitBackgroundTasks()
	d.SetCompleter(qcs)
	d.SetDecisionClassifier(director.NewGeminiDecision2ClassifierWithBaseURL("test-key", "gemini-decision-2", srv.URL, nil))

	msgs, err := d.HandleUserMessageWithLocale(
		ctx, "tavern-1", "u1", "無名旅人", charID, nil,
		"雷恩，我伸手打了你的頭一下，然後趕緊縮回來。", "zh-TW",
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}

	// Expected: [narrator, knight action_only (stripped), knight interrupt dialogue] = 3 messages
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (narrator + split action_only + interrupt), got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].SenderType != domain.SenderNarrator || msgs[0].EntryType != domain.EntryTypeNarration {
		t.Fatalf("expected first message to be narrator, got %+v", msgs[0])
	}
	if msgs[1].SenderType != domain.SenderNPC || msgs[1].EntryType != domain.EntryTypeAction || msgs[1].BeatType != string(director.BeatTypeActionOnly) {
		t.Fatalf("expected second message to be NPC action_only, got %+v", msgs[1])
	}
	if msgs[1].EffectiveText() != "雷恩眼神一冷，疾步上前反手扣住你的手腕" || strings.Contains(msgs[1].EffectiveText(), "*") {
		t.Fatalf("expected stripped action text without asterisks, got %q", msgs[1].EffectiveText())
	}
	if msgs[2].SenderType != domain.SenderNPC || msgs[2].EntryType != domain.EntryTypeDialogue || msgs[2].BeatType != string(director.BeatTypeInterrupt) {
		t.Fatalf("expected third message to be NPC interrupt dialogue, got %+v", msgs[2])
	}
	if msgs[2].EffectiveText() != "動手前先掂量自己的斤兩。" {
		t.Fatalf("expected pure spoken dialogue in third message, got %q", msgs[2].EffectiveText())
	}
	if msgs[1].ID >= msgs[2].ID {
		t.Fatalf("expected strictly monotonic ULIDs for split action -> dialogue: %q >= %q", msgs[1].ID, msgs[2].ID)
	}

	// Layer 3 prompt must contain immediate physical counter-reaction directive
	if len(qcs.layer3Calls) == 0 || !strings.Contains(qcs.layer3Calls[0], "PHYSICAL PROVOCATION / IMMEDIATE COUNTER-REACTION") {
		t.Fatalf("expected Layer 3 prompt to inject immediate physical counter-reaction guidance, got:\n%v", qcs.layer3Calls)
	}

	// Verify dual-track internal thought recorded only once for the split beat
	d.WaitBackgroundTasks()
	rel, err := repo.GetRelationship(ctx, wp.ID, "npc-knight", charID)
	if err != nil || rel == nil || len(rel.RecentThoughts) != 1 {
		t.Fatalf("expected exactly 1 dual-track recent thought for split beat, got rel=%+v err=%v", rel, err)
	}
}

func TestBOB60_EvaluatePhysicalProvocationReactionByCourageAndCreature(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	scene := domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風"}
	speaker := &domain.PlayerCharacterContext{
		ID:      "char-p1",
		WorldID: wp.ID,
		VisibilityProfile: domain.VisibilityProfile{
			Race: "人類", Gender: "男性", BodyType: "勻稱",
		},
	}

	timid := domain.NPC{
		ID: "npc-timid", Name: "膽小酒客", EntityKind: domain.NPCEntityKindSentient, CanSpeak: domain.BoolPtr(true),
		PersonalityProfile: &domain.NPCPersonalityProfile{Courage: 20},
	}
	timidAssess := director.EvaluatePairwiseInfluence(speaker, timid, nil, nil, nil, scene, &wp)
	timidDir := director.EvaluatePhysicalProvocationReaction(timid, timidAssess)
	if !strings.Contains(timidDir, "STARTLED EVASION") || !strings.Contains(timidDir, "guards") {
		t.Fatalf("expected low-courage NPC in high-security tavern to get evasion + guard call guidance, got %q", timidDir)
	}

	hound := domain.NPC{
		ID: "npc-hound", Name: "灰獵犬", EntityKind: domain.NPCEntityKindCreature, CanSpeak: domain.BoolPtr(false),
		PersonalityProfile: &domain.NPCPersonalityProfile{Courage: 70},
		CharmProfile:       &domain.NPCCharmProfile{BaseThreat: 65},
	}
	houndAssess := director.EvaluatePairwiseInfluence(speaker, hound, nil, nil, nil, scene, &wp)
	houndDir := director.EvaluatePhysicalProvocationReaction(hound, houndAssess)
	if !strings.Contains(houndDir, "IMMEDIATE ANIMAL REACTION") || !strings.Contains(houndDir, "third-person sensory action") {
		t.Fatalf("expected creature provocation directive in third-person sensory mode, got %q", houndDir)
	}
}

func TestBOB60_UndisclosedNPCTrueNameNeverLeaksInActionOrNarrator(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	wp := domain.DefaultMedievalWorldPack()

	charID := "01JCHARBOB60HIDE000000001"
	st := domain.StarTime{Year: 1100, Month: 1, Day: 3, Hour: 6, Minute: 35}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		WorldID:              wp.ID,
		Name:                 "無名旅人",
		StartingLocation:     "港邊酒館",
		CurrentStarTime:      &st,
		CurrentStarTimestamp: st.ToTimestamp(),
	})

	qcs := &queueCompleterStreamer{
		layer3Resps: []string{
			// Reproduce screenshot bug: LLM leaks hidden true name 吉娜 in narrator & action even though KnownByPlayer=false!
			`{"beats":[{"beat_type":"narrator","speaker_id":"narrator","action":"吉娜站在木攤前整理魚貨。","dialogue":null},{"beat_type":"dialogue","speaker_id":"__TARGET_NPC__","action":"吉娜將一尾銀鱈魚輕輕放在木板上，目光微轉看向無名旅人。","dialogue":"這條魚還算新鮮，你想要幾條？"}]}`,
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody struct {
			Questions map[string]struct {
				Instructions string `json:"instructions"`
			} `json:"questions"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		answers := map[string]any{
			"intent_type":              map[string]any{"type": "choice", "choice": "chat"},
			"round_mode":               map[string]any{"type": "choice", "choice": "npc_beats"},
			"estimated_elapsed_bucket": map[string]any{"type": "choice", "choice": "brief"},
			"asset_op":                 map[string]any{"type": "choice", "choice": "none"},
			"world_op":                 map[string]any{"type": "choice", "choice": "none"},
			"needs_detail_extraction":  map[string]any{"type": "noul", "noul": 0.01},
			"has_new_npc_mention":      map[string]any{"type": "noul", "noul": 0.01},
			"is_scene_transition":      map[string]any{"type": "noul", "noul": 0.01},
			"is_visual_dirty":          map[string]any{"type": "noul", "noul": 0.01},
			"guard_injection_detected": map[string]any{"type": "noul", "noul": 0.01},
			"guard_out_of_world":       map[string]any{"type": "noul", "noul": 0.01},
			"include_narrator":         map[string]any{"type": "noul", "noul": 0.95},
		}
		for k, q := range reqBody.Questions {
			if strings.HasPrefix(k, "npc_role_") {
				if strings.Contains(q.Instructions, "港邊市集的女子") {
					answers[k] = map[string]any{"type": "choice", "choice": "dialogue"}
				} else {
					answers[k] = map[string]any{"type": "choice", "choice": "silent_observe"}
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"answers": answers})
	}))
	defer srv.Close()

	d := director.NewSceneDirector(repo, mem, mem, qcs, 3, nil)
	defer d.WaitBackgroundTasks()
	d.SetCompleter(qcs)
	d.SetDecisionClassifier(director.NewGeminiDecision2ClassifierWithBaseURL("test-key", "gemini-decision-2", srv.URL, nil))

	created, err := d.CreateConfirmedNPC(ctx, director.ManualNPCCreationRequest{
		WorldID:           wp.ID,
		RoomID:            "tavern-1",
		CharacterID:       charID,
		UserSub:           "u-bob60",
		EntityKind:        domain.NPCEntityKindSentient,
		Race:              "人類",
		Gender:            "女性",
		Name:              "吉娜",
		AppearanceCallout: "港邊市集的女子",
		KnownByPlayer:     false,
		Description:       "在港邊市集擺攤賣銀鱈魚的女子",
	})
	if err != nil {
		t.Fatalf("CreateConfirmedNPC failed: %v", err)
	}
	if created.Name != "港邊市集的女子" || created.KnownByViewer {
		t.Fatalf("expected unrevealed NPC to project as 港邊市集的女子 with KnownByViewer=false, got name=%q known=%v", created.Name, created.KnownByViewer)
	}
	if len(created.HiddenTrueNames) != 0 {
		t.Fatalf("expected sanitized CreateConfirmedNPC result to strip HiddenTrueNames, got %+v", created.HiddenTrueNames)
	}

	// Patch mock responses with dynamic created NPC ID
	qcs.layer3Resps[0] = strings.ReplaceAll(qcs.layer3Resps[0], "__TARGET_NPC__", created.ID)

	msgs, err := d.HandleUserMessageWithLocale(
		ctx, "tavern-1", "u-bob60", "無名旅人", charID, nil,
		"我走近木攤，看向桌上的銀鱈魚與對方手裡的貨色。", "zh-TW",
	)
	if err != nil {
		t.Fatalf("HandleUserMessageWithLocale failed: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages (narrator + action_only + dialogue), got %d: %+v", len(msgs), msgs)
	}
	if strings.Contains(msgs[0].EffectiveText(), "吉娜") || !strings.Contains(msgs[0].EffectiveText(), "港邊市集的女子") {
		t.Fatalf("expected narrator to mask undisclosed true name 吉娜 with 港邊市集的女子, got %q", msgs[0].EffectiveText())
	}
	if msgs[1].BeatType != string(director.BeatTypeActionOnly) || strings.Contains(msgs[1].EffectiveText(), "吉娜") || !strings.Contains(msgs[1].EffectiveText(), "港邊市集的女子") {
		t.Fatalf("expected action_only bar to mask undisclosed true name 吉娜 with 港邊市集的女子, got %+v", msgs[1])
	}
	if msgs[2].EffectiveText() != "這條魚還算新鮮，你想要幾條？" {
		t.Fatalf("unexpected dialogue content: %q", msgs[2].EffectiveText())
	}
	if len(qcs.layer3Calls) == 0 || !strings.Contains(qcs.layer3Calls[0], "[Undisclosed Identity Isolation]") || !strings.Contains(qcs.layer3Calls[0], "[Undisclosed NPC Identity Guard]") {
		t.Fatalf("expected Layer 3 prompt to include undisclosed NPC identity isolation guards, got:\n%v", qcs.layer3Calls)
	}

	// Verify English word-boundary safety: "Gina" must NOT alter "original" or "imagine"
	npcEN := domain.NPC{
		ID:            "npc-en-hide",
		Name:          "Woman at the Harbor Market",
		CanonicalName: "Woman at the Harbor Market",
		KnownByViewer: false,
		HiddenTrueNames: []string{"Gina"},
	}
	sanitizedEN, changed := director.SanitizeUndisclosedNPCNamesForLocale("Gina sets down an original cod; imagine that.", []domain.NPC{npcEN}, "en")
	if !changed || sanitizedEN != "Woman at the Harbor Market sets down an original cod; imagine that." {
		t.Fatalf("unexpected English word-boundary sanitization result (changed=%v): %q", changed, sanitizedEN)
	}
}

