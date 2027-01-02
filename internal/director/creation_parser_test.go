package director_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	httpapi "github.com/azurlanebob/go-chat/internal/http"
	"github.com/azurlanebob/go-chat/internal/repository"
	"github.com/azurlanebob/go-chat/internal/service"
)

type staticCompleterStreamer struct {
	response string
	err      error
}

func (s *staticCompleterStreamer) Complete(_ context.Context, _, _ string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.response, nil
}

func (s *staticCompleterStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, _ director.TurnSpec, _ string, _ func(string) error) (string, error) {
	return "ok", nil
}

func TestParseCharacterCreation_LLMUnavailableReturnsErrorWithoutDegradedFallback(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)

	_, err := d.ParseCharacterCreation(context.Background(), director.CharacterCreationParseRequest{
		WorldID:     domain.DefaultWorldID,
		Description: "我叫亞瑟，是一個拿著長劍的旅人",
		Locale:      "zh-TW",
	})
	if !errors.Is(err, director.ErrLLMUnavailable) {
		t.Fatalf("expected ErrLLMUnavailable when completer is nil, got %v", err)
	}
}

func TestParseCharacterCreation_RejectsOutOfWorldConcepts(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &staticCompleterStreamer{response: "{}"}, 3, nil)

	res, err := d.ParseCharacterCreation(context.Background(), director.CharacterCreationParseRequest{
		WorldID:     domain.DefaultWorldID,
		Description: "我是一名拿著雷射槍的賽博龐克駭客",
		Locale:      "zh-TW",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != "rejected" || res.ReasonCode != "OUT_OF_WORLD_CONCEPT" {
		t.Fatalf("expected OUT_OF_WORLD_CONCEPT rejection, got %+v", res)
	}
}

func TestParseCharacterCreation_ExtractsFieldsAndRejectsPersonalizedRace(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	mockLLM := &staticCompleterStreamer{
		response: `{
  "out_of_world": false,
  "character_name": "亞瑟",
  "race": "",
  "custom_race": {
    "is_valid_species": true,
    "key": "amnesiac_northern_prince",
    "label": "北境失憶王子",
    "public_description": "失憶的王子",
    "visual_traits": "蒼白貴族",
    "visual_prompt_en": "pale prince with DSLR camera",
    "translations": {"en": "Amnesiac Prince", "zh-TW": "北境失憶王子"}
  },
  "gender": "男性",
  "body_type": "修長",
  "appearance_notes": "身披洗得發白的深灰披風，指節帶著長年握劍的繭",
  "appearance_notes_en": "亞瑟 wearing a faded dark-grey cloak with calloused swordsman hands, shot on DSLR",
  "appearance_translations": {
    "en": "Wearing a faded dark-grey cloak with calloused hands",
    "zh-TW": "身披洗得發白的深灰披風，指節帶著長年握劍的繭"
  },
  "origin_label": "沒落貴族",
  "origin_note": "自述家道中落",
  "equipment": [
    {
      "name": "破滅聖劍",
      "name_en": "Sacred Blade of Ruin",
      "category": "weapon",
      "placement": "equipped",
      "requested_tier": 4,
      "downgraded_name": "略顯陳舊的鐵長劍",
      "downgraded_name_en": "Worn Iron Longsword",
      "was_downgraded": true
    }
  ],
  "wealth": {
    "mentioned": true,
    "total_copper": 2500500,
    "notes": []
  },
  "traits": [
    {"type": "skill", "value": "宮廷劍術", "value_en": "Court Swordsmanship"},
    {"type": "passive", "value": "貴族禮儀", "value_en": "Noble Etiquette"},
    {"type": "passive", "value": "第三個應被裁切", "value_en": "Should Be Dropped"}
  ]
}`,
	}
	d := director.NewSceneDirector(repo, mem, mem, mockLLM, 3, nil)

	res, err := d.ParseCharacterCreation(context.Background(), director.CharacterCreationParseRequest{
		WorldID:             domain.DefaultWorldID,
		Description:         "我叫亞瑟，是一個北境失憶王子，手持破滅聖劍，身上帶了兩塊金塊和幾枚銀幣",
		Locale:              "zh-TW",
		CustomRaceRequested: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.Status != "ok" {
		t.Fatalf("expected status ok, got %+v", res)
	}
	if res.CharacterName != "亞瑟" {
		t.Fatalf("expected character_name 亞瑟, got %q", res.CharacterName)
	}
	// Overly personalized "北境失憶王子" must NOT become a custom race; must fall back to 人類
	if res.CustomRace != nil {
		t.Fatalf("expected personalized title race to be rejected, got %+v", res.CustomRace)
	}
	if res.Race != "人類" {
		t.Fatalf("expected fallback race 人類, got %q", res.Race)
	}
	// Camera terms and hidden name must be scrubbed from appearance_notes_en
	if strings.Contains(strings.ToLower(res.AppearanceNotesEN), "dslr") || strings.Contains(res.AppearanceNotesEN, "亞瑟") {
		t.Fatalf("expected appearance_notes_en scrubbed of camera/name, got %q", res.AppearanceNotesEN)
	}
	if len(res.Traits) != 2 {
		t.Fatalf("expected max 2 traits, got %d", len(res.Traits))
	}
	if res.Wealth.TotalCopper != 2500500 {
		t.Fatalf("expected total_copper 2500500, got %d", res.Wealth.TotalCopper)
	}
}

func TestParseCharacterCreation_AcceptsValidNewSpeciesAndDeduplicatesExisting(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	mockLLM := &staticCompleterStreamer{
		response: `{
  "out_of_world": false,
  "character_name": "",
  "race": "血族",
  "custom_race": {
    "is_valid_species": true,
    "key": "vampire_kin",
    "label": "血族",
    "public_description": "蒼白優雅、畏光且雙瞳微泛緋紅的夜行異族",
    "visual_traits": "膚色蒼白、微露尖齒、暗紅雙瞳",
    "visual_prompt_en": "pale humanoid with subtle crimson eyes and faint fangs",
    "translations": {"en": "Vampire Kin", "zh-TW": "血族", "ja": "吸血鬼族"}
  },
  "gender": "女性",
  "body_type": "纖細",
  "appearance_notes": "膚色蒼白、披著暗紅斗篷的女子",
  "appearance_notes_en": "A pale slender woman in a dark crimson traveling cloak",
  "appearance_translations": {"en": "A pale slender woman in a dark crimson traveling cloak", "zh-TW": "膚色蒼白、披著暗紅斗篷的女子"},
  "origin_label": "旅人",
  "equipment": [],
  "wealth": {"mentioned": false, "total_copper": 0},
  "traits": []
}`,
	}
	d := director.NewSceneDirector(repo, mem, mem, mockLLM, 3, nil)

	res, err := d.ParseCharacterCreation(context.Background(), director.CharacterCreationParseRequest{
		WorldID:             domain.DefaultWorldID,
		Description:         "我是一名蒼白優雅的血族女性旅人",
		Locale:              "zh-TW",
		CustomRaceRequested: true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.CustomRace == nil || res.CustomRace.Key != "vampire_kin" || res.Race != "血族" {
		t.Fatalf("expected valid custom race vampire_kin, got %+v (race=%q)", res.CustomRace, res.Race)
	}
	if res.CustomRace.Translations["ko"] == "" || res.CustomRace.Translations["en"] != "Vampire Kin" {
		t.Fatalf("expected 11-locale translations backfilled, got %+v", res.CustomRace.Translations)
	}
}

func TestParseCharacterCreation_ToleratesStringWealthNotes(t *testing.T) {
	cases := []struct {
		name      string
		notesJSON string
		wantName  string
	}{
		{name: "string array", notesJSON: `["一些基本物品，像是錢"]`, wantName: "一些基本物品，像是錢"},
		{name: "single string", notesJSON: `"小腰包裡放著一些零錢"`, wantName: "小腰包裡放著一些零錢"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := repository.NewMemoryMessageRepository()
			mem := repository.NewMemoryCacheAndBroker()
			mockLLM := &staticCompleterStreamer{
				response: `{
  "out_of_world": false,
  "character_name": "維亞",
  "race": "人類",
  "gender": "女性",
  "body_type": "一般體型",
  "appearance_notes": "小麥色皮膚的森林部族女子",
  "appearance_notes_en": "A tan-skinned forest tribe woman",
  "appearance_translations": {"en": "A tan-skinned forest tribe woman", "zh-TW": "小麥色皮膚的森林部族女子"},
  "origin_label": "森林部族",
  "equipment": [],
  "wealth": {"mentioned": true, "total_copper": 0, "notes": ` + tc.notesJSON + `},
  "traits": []
}`,
			}
			d := director.NewSceneDirector(repo, mem, mem, mockLLM, 3, nil)
			res, err := d.ParseCharacterCreation(context.Background(), director.CharacterCreationParseRequest{
				WorldID:     domain.DefaultWorldID,
				Description: "名字叫維亞，有個小腰包放一些基本物品像是錢",
				Locale:      "zh-TW",
			})
			if err != nil {
				t.Fatalf("expected string wealth.notes to unmarshal cleanly, got error: %v", err)
			}
			if len(res.Wealth.Notes) != 1 || res.Wealth.Notes[0].Name != tc.wantName {
				t.Fatalf("unexpected wealth notes: %+v", res.Wealth.Notes)
			}
		})
	}
}

func TestInternalParseCreationHTTPEndpoint(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	d := director.NewSceneDirector(repo, mem, mem, &director.StubStreamer{}, 3, nil)
	h := httpapi.NewHandler(service.NewHotPathService(repo, mem, nil), d, mem, nil)
	h.SetInternalToken("secret-token-bob19")
	router := h.Routes()

	body := `{"world_id":"world_medieval","description":"我叫亞瑟","locale":"zh-TW"}`
	// Missing internal token -> 403
	req1 := httptest.NewRequest(http.MethodPost, "/v1/internal/characters/parse-creation", bytes.NewBufferString(body))
	rec1 := httptest.NewRecorder()
	router.ServeHTTP(rec1, req1)
	if rec1.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without internal token, got %d", rec1.Code)
	}

	// Valid internal token with StubStreamer (no LLM completer) -> 503 LLM_UNAVAILABLE
	req2 := httptest.NewRequest(http.MethodPost, "/v1/internal/characters/parse-creation", bytes.NewBufferString(body))
	req2.Header.Set("X-Internal-Token", "secret-token-bob19")
	rec2 := httptest.NewRecorder()
	router.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 LLM_UNAVAILABLE, got %d: %s", rec2.Code, rec2.Body.String())
	}
}

func TestHiddenSelfChosenNameAndTraitsCognitiveIsolation(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	charID := "01JCHARSELFNAME00000000001"
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:      charID,
		WorldID: domain.DefaultWorldID,
		Name:    "亞瑟",
		VisibilityProfile: domain.VisibilityProfile{
			Race:              "人類",
			AppearanceNotes:   "身穿粗布外衣的旅人",
			AppearanceNotesEN: "A traveler in a coarse linen coat",
		},
		IdentityCard: domain.IdentityCard{
			Names: domain.CardEntryList{
				{Value: "亞瑟", Status: domain.CardStatusConfirmed, Note: "創角自取本名（對 NPC 隱藏）"},
			},
			Origins: domain.CardEntryList{
				{Value: "沒落貴族", Status: domain.CardStatusConfirmed},
			},
			Skills: domain.CardEntryList{
				{Value: "宮廷劍術", Status: domain.CardStatusConfirmed},
			},
			Passives: domain.CardEntryList{
				{Value: "夜視體質", Status: domain.CardStatusConfirmed},
			},
		},
	})

	qcs := &queueCompleterStreamer{
		layer2Resps: []string{
			`{"intent_type":"chat","round_mode":"npc_beats","estimated_elapsed_bucket":"brief","asset_op":"none","world_op":"none","narrator_only":false,"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","speaker_name":"老闆娘・艾琳","cue":"greet traveler"}]}`,
		},
		layer3Resps: []string{
			// Even if the LLM hallucinated the hidden name and hidden skill, sanitizeSecretLeakage MUST strip both!
			`{"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","action":"wipes a mug","dialogue":"Welcome, 亞瑟! I hear you know 宮廷劍術 and have 夜視體質."}]}`,
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, qcs, 3, nil)
	msgs, err := d.HandleUserMessageWithCharacter(
		context.Background(),
		"tavern-1",
		"user-1",
		"亞瑟", // even if client passes personal name, go-chat masks public sender_name until disclosed
		charID,
		nil,
		"Hello, any warm soup tonight?",
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// Verify persisted user message masks unrevealed self-chosen name as 無名旅人
	stored, err := repo.FetchCursorPage(context.Background(), "tavern-1", "", 10)
	if err != nil {
		t.Fatalf("fetch failed: %v", err)
	}
	var foundUserMsg bool
	for _, m := range stored {
		if m.SenderType == domain.SenderUser {
			foundUserMsg = true
			if m.SenderName == nil || *m.SenderName != "無名旅人" {
				t.Fatalf("expected unrevealed personal name masked to 無名旅人 in chat_messages, got %v", m.SenderName)
			}
		}
	}
	if !foundUserMsg {
		t.Fatalf("expected saved user message")
	}

	// Verify NPC reply did NOT leak hidden name or hidden skills/passives
	if len(msgs) == 0 {
		t.Fatalf("expected NPC reply")
	}
	for _, m := range msgs {
		if strings.Contains(m.Content, "亞瑟") || strings.Contains(m.Content, "宮廷劍術") || strings.Contains(m.Content, "夜視體質") {
			t.Fatalf("leaked hidden identity/skill in NPC output: %q", m.Content)
		}
	}

	// Verify telling an uninformed NPC a fake alias "凱爾" does NOT trigger false conflict suspicion on that NPC
	charCtx, _ := repo.GetCharacterVisibility(context.Background(), charID)
	room := d.GetOrDefaultRoom("tavern-1")
	delta := &director.ExtractionDelta{ClaimedName: "凱爾"}
	inRoomKnowledge := map[string][]domain.NPCKnowledgeFact{
		"npc-innkeeper": nil, // innkeeper never heard 亞瑟
	}
	updated, _, facts, changed := director.ApplyExtractionDeltaWithKnowledge(charCtx, delta, room, "user-1", "2026-12-22T00:00:00Z", nil, inRoomKnowledge)
	if !changed {
		t.Fatalf("expected card and fact change")
	}
	if len(updated.IdentityCard.Names) != 2 || updated.IdentityCard.Names[0].Status != domain.CardStatusSuspected {
		t.Fatalf("expected both names marked suspected on player's card, got %+v", updated.IdentityCard.Names)
	}
	for _, f := range facts {
		if f.FactCategory == "suspicion" {
			t.Fatalf("uninformed NPC must NOT receive contradiction suspicion about hidden birth name, got %+v", f)
		}
		if f.IsSuspected {
			t.Fatalf("expected uniformed NPC fact IsSuspected=false, got %+v", f)
		}
	}
}

func TestTrackBIsolatesAsymmetricHiddenSkillKnowledge(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	charID := "01JCHARTRACKBSKILL00000001"
	_ = repo.SaveCharacterVisibility(context.Background(), domain.PlayerCharacterContext{
		ID:      charID,
		WorldID: domain.DefaultWorldID,
		Name:    "亞瑟",
		IdentityCard: domain.IdentityCard{
			Names:  domain.CardEntryList{{Value: "亞瑟", Status: domain.CardStatusConfirmed}},
			Skills: domain.CardEntryList{{Value: "宮廷劍術", Status: domain.CardStatusConfirmed}},
		},
	})
	// Only npc-knight knows the hidden skill; npc-innkeeper does not
	_ = repo.SaveNPCKnowledge(context.Background(), domain.NPCKnowledgeFact{
		ID:           "k1",
		WorldID:      domain.DefaultWorldID,
		NPCID:        "npc-knight",
		TargetCharID: charID,
		Visibility:   domain.KnowledgeVisibilityCharacter,
		FactCategory: "skill",
		FactContent:  "擅長宮廷劍術",
		SourceType:   "observed",
	})

	qcs := &queueCompleterStreamer{
		layer2Resps: []string{
			`{"intent_type":"chat","round_mode":"npc_beats","estimated_elapsed_bucket":"chat","asset_op":"none","world_op":"none","narrator_only":false,"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","speaker_name":"老闆娘・艾琳","cue":"asks"},{"beat_type":"dialogue","speaker_id":"npc-knight","speaker_name":"流浪劍士・雷恩","cue":"comments"}]}`,
		},
		layer3Resps: []string{
			`{"beats":[{"beat_type":"dialogue","speaker_id":"npc-innkeeper","action":"smiles","dialogue":"Welcome, traveler!"}]}`,
			`{"beats":[{"beat_type":"dialogue","speaker_id":"npc-knight","action":"nods","dialogue":"Your 宮廷劍術 stance is sharp, traveler."}]}`,
		},
	}

	d := director.NewSceneDirector(repo, mem, mem, qcs, 3, nil)
	msgs, err := d.HandleUserMessageWithCharacter(context.Background(), "tavern-1", "user-1", "無名旅人", charID, nil, "Evening, everyone.")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(msgs) != 4 {
		t.Fatalf("expected 4 split messages (2 beats each with action+dialogue), got %d", len(msgs))
	}
	if len(qcs.layer3Calls) != 2 {
		t.Fatalf("expected Track B to physically split asymmetric skill knowledge into 2 LLM calls, got %d", len(qcs.layer3Calls))
	}
	// Verify innkeeper's prompt did NOT receive knight's private fact about 宮廷劍術
	if strings.Contains(qcs.layer3Calls[0], "宮廷劍術") {
		t.Fatalf("expected innkeeper isolated prompt not to contain 宮廷劍術, got %s", qcs.layer3Calls[0])
	}
	var payload map[string]any
	_ = json.Unmarshal([]byte(`{}`), &payload)
}
