package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	httpapi "github.com/azurlanebob/go-chat/internal/http"
	"github.com/azurlanebob/go-chat/internal/repository"
	"github.com/azurlanebob/go-chat/internal/service"
	"github.com/gorilla/websocket"
)

func newTestHandler(maxTurns int) (*httpapi.Handler, *repository.MemoryMessageRepository) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	hotPath := service.NewHotPathService(repo, mem, nil)
	streamer := &director.StubStreamer{ChunkDelay: 0}
	sceneDir := director.NewSceneDirector(repo, mem, mem, streamer, maxTurns, nil)
	return httpapi.NewHandler(hotPath, sceneDir, mem, nil), repo
}

func TestHealthzMatchesOpenAPIContract(t *testing.T) {
	h, _ := newTestHandler(3)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var resp domain.HealthResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if resp.Status != "ok" || resp.Service != "chat-hotpath" || resp.Engine != "go" || resp.Version == "" || resp.Timestamp == "" {
		t.Fatalf("unexpected healthz payload: %+v", resp)
	}
}

func TestListMessagesHotCacheAndCursorPagination(t *testing.T) {
	h, repo := newTestHandler(3)
	ctx := context.Background()

	suffixes := []string{"001", "002", "003", "004", "005"}
	for _, s := range suffixes {
		_ = repo.SaveMessage(ctx, domain.Message{
			ID:         "01JFMESSAGE000000000000" + s,
			RoomID:     "room-general",
			SenderType: domain.SenderUser,
			SenderID:   "user-1",
			SenderName: domain.StrPtr("旅人"),
			Content:    "Message " + s,
			CreatedAt:  time.Now().UTC().Format(time.RFC3339),
		})
	}

	// Page 1: cache miss
	rec1 := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/v1/rooms/room-general/messages?limit=2", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec1.Code)
	}
	var p1 domain.MessagesResponse
	if err := json.Unmarshal(rec1.Body.Bytes(), &p1); err != nil {
		t.Fatalf("decode p1: %v", err)
	}
	if len(p1.Data) != 2 || p1.Data[0].ID != "01JFMESSAGE000000000000005" || p1.Data[1].ID != "01JFMESSAGE000000000000004" {
		t.Fatalf("unexpected p1 data: %+v", p1.Data)
	}
	if !p1.Meta.HasMore || p1.Meta.CacheHit || p1.Meta.Engine != "go" || p1.Meta.NextCursor == nil || *p1.Meta.NextCursor != "01JFMESSAGE000000000000004" {
		t.Fatalf("unexpected p1 meta: %+v", p1.Meta)
	}

	// Page 1 repeat: cache hit
	recHit := httptest.NewRecorder()
	h.Routes().ServeHTTP(recHit, httptest.NewRequest(http.MethodGet, "/v1/rooms/room-general/messages?limit=2", nil))
	var pHit domain.MessagesResponse
	_ = json.Unmarshal(recHit.Body.Bytes(), &pHit)
	if !pHit.Meta.CacheHit {
		t.Fatalf("expected cache hit on second identical hot request")
	}

	// Page 2 via cursor pagination (strictly older than 004)
	rec2 := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/v1/rooms/room-general/messages?limit=2&before_id="+*p1.Meta.NextCursor, nil))
	var p2 domain.MessagesResponse
	_ = json.Unmarshal(rec2.Body.Bytes(), &p2)
	if len(p2.Data) != 2 || p2.Data[0].ID != "01JFMESSAGE000000000000003" || p2.Data[1].ID != "01JFMESSAGE000000000000002" {
		t.Fatalf("unexpected p2 data: %+v", p2.Data)
	}
	if !p2.Meta.HasMore || p2.Meta.CacheHit {
		t.Fatalf("unexpected p2 meta: %+v", p2.Meta)
	}

	// Final page
	rec3 := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec3, httptest.NewRequest(http.MethodGet, "/v1/rooms/room-general/messages?limit=2&before_id="+*p2.Meta.NextCursor, nil))
	var p3 domain.MessagesResponse
	_ = json.Unmarshal(rec3.Body.Bytes(), &p3)
	if len(p3.Data) != 1 || p3.Data[0].ID != "01JFMESSAGE000000000000001" || p3.Meta.HasMore || p3.Meta.NextCursor != nil {
		t.Fatalf("unexpected final page: %+v", p3)
	}
}

func TestListMessagesValidatesLimitBounds(t *testing.T) {
	h, _ := newTestHandler(3)
	for _, url := range []string{"/v1/rooms/room-1/messages?limit=0", "/v1/rooms/room-1/messages?limit=101"} {
		rec := httptest.NewRecorder()
		h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, url, nil))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("url %s expected 422, got %d", url, rec.Code)
		}
	}
}

func TestWebSocketMultiNPCAndSceneNarrationStreaming(t *testing.T) {
	h, _ := newTestHandler(3)
	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	// Expect initial scene.snapshot
	var initial domain.WSEvent
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&initial); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}
	if initial.Type != "scene.snapshot" || initial.Scene == nil {
		t.Fatalf("expected scene.snapshot, got %+v", initial)
	}

	// Trigger scene.update ("天氣轉涼") -> expect narrator + 2 NPCs to stream sequentially
	if err := conn.WriteJSON(domain.WSEvent{
		Type: "scene.update",
		Scene: &domain.SceneSnapshot{
			Weather:    "微風轉涼",
			Atmosphere: "帶著雨前涼意",
		},
	}); err != nil {
		t.Fatalf("write scene.update: %v", err)
	}

	var endedSpeakers []domain.SenderType
	var sawSceneUpdated bool
	var deltaCount int

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && len(endedSpeakers) < 3 {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read stream event: %v", err)
		}
		switch evt.Type {
		case "scene.updated":
			sawSceneUpdated = true
		case "message.stream.delta":
			deltaCount++
		case "message.stream.end":
			endedSpeakers = append(endedSpeakers, evt.SenderType)
		}
	}

	if !sawSceneUpdated {
		t.Fatalf("expected scene.updated event")
	}
	if deltaCount == 0 {
		t.Fatalf("expected streaming delta chunks")
	}
	if len(endedSpeakers) != 3 || endedSpeakers[0] != domain.SenderNarrator || endedSpeakers[1] != domain.SenderNPC || endedSpeakers[2] != domain.SenderNPC {
		t.Fatalf("expected [narrator, npc, npc], got %+v", endedSpeakers)
	}
}

type recordingStreamer struct {
	turns []director.TurnSpec
}

func (r *recordingStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, turn director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	r.turns = append(r.turns, turn)
	reply := turn.SenderName + "回應完畢。"
	if err := onChunk(reply); err != nil {
		return "", err
	}
	return reply, nil
}

func TestWebSocketUserMessageInjectsCharacterVisibilityAndIsolatedKnowledge(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	hotPath := service.NewHotPathService(repo, mem, nil)
	streamer := &recordingStreamer{}
	sceneDir := director.NewSceneDirector(repo, mem, mem, streamer, 3, nil)
	h := httpapi.NewHandler(hotPath, sceneDir, mem, nil)

	ctx := context.Background()
	charID := "01JCHAR0000000000000000099"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:   charID,
		Name: "卡爾",
		VisibilityProfile: domain.VisibilityProfile{
			Race:             "矮人",
			BodyType:         "壯碩",
			VisibleEquipment: domain.CardEntryList{{Value: "符文戰錘", Status: domain.CardStatusConfirmed}},
		},
	})
	// Only innkeeper knows about卡爾's secret healing ability at Star Year 1100; knight does not.
	// Also add a future 1105 fact for innkeeper that MUST NOT leak while character is at 1100!
	t1100 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 0}
	t1105 := domain.StarTime{Year: 1105, Month: 1, Day: 1, Hour: 18, Minute: 0}
	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID:                   "01JKNOW0000000000000000001",
		NPCID:                "npc-innkeeper",
		TargetCharID:         charID,
		FactCategory:         "skill",
		FactContent:          "暗中精通聖光治癒",
		SourceType:           "self_disclosed",
		SourceActorName:      "無名旅人",
		LearnedAt:            "2026-12-16T11:30:00Z",
		LearnedStarTime:      &t1100,
		LearnedStarTimestamp: t1100.ToTimestamp(),
	})
	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID:                   "01JKNOW0000000000000000002",
		NPCID:                "npc-innkeeper",
		TargetCharID:         charID,
		FactCategory:         "story",
		FactContent:          "五年後成為王都大賢者",
		SourceType:           "heard_from_npc",
		SourceActorName:      "未來旅人",
		LearnedAt:            "2026-12-16T11:35:00Z",
		LearnedStarTime:      &t1105,
		LearnedStarTimestamp: t1105.ToTimestamp(),
	})

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	// Drain initial snapshot
	var initial domain.WSEvent
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&initial); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}

	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "user.message",
		SenderID:    "google-sub-99",
		SenderName:  "卡爾",
		CharacterID: charID,
		VisibilityProfile: &domain.VisibilityProfile{
			Race:             "矮人",
			BodyType:         "壯碩",
			VisibleEquipment: domain.CardEntryList{{Value: "符文戰錘", Status: domain.CardStatusConfirmed}},
		},
		Content: "各位，老闆娘來杯麥酒！",
	}); err != nil {
		t.Fatalf("write user.message: %v", err)
	}

	var npcEnds int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && npcEnds < 2 {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read ws event: %v", err)
		}
		if evt.Type == "message.stream.end" && evt.SenderType == domain.SenderNPC {
			npcEnds++
		}
	}

	if len(streamer.turns) != 2 {
		t.Fatalf("expected 2 NPC turns, got %d", len(streamer.turns))
	}

	innkeeperTurn := streamer.turns[0]
	knightTurn := streamer.turns[1]

	if innkeeperTurn.Speaker == nil || len(innkeeperTurn.Speaker.VisibilityProfile.VisibleEquipment) != 1 || innkeeperTurn.Speaker.VisibilityProfile.VisibleEquipment[0].Value != "符文戰錘" {
		t.Fatalf("expected innkeeper turn to include public visibility profile, got %+v", innkeeperTurn.Speaker)
	}
	if len(innkeeperTurn.KnownFacts) != 1 || innkeeperTurn.KnownFacts[0].FactContent != "暗中精通聖光治癒" {
		t.Fatalf("expected innkeeper to know 1 isolated fact, got %+v", innkeeperTurn.KnownFacts)
	}
	if knightTurn.Speaker == nil || knightTurn.Speaker.VisibilityProfile.Race != "矮人" {
		t.Fatalf("expected knight turn to include public visibility profile, got %+v", knightTurn.Speaker)
	}
	if len(knightTurn.KnownFacts) != 0 {
		t.Fatalf("expected knight to have 0 isolated facts (no leak), got %+v", knightTurn.KnownFacts)
	}
}

func TestWebSocketStarCalendarProgressionAndFuzzyConfirmation(t *testing.T) {
	h, repo := newTestHandler(3)
	ctx := context.Background()
	charID := "01JCHAR0000000000000000888"
	startST := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		Name:                 "無名旅人",
		Age:                  20,
		StartingStarTime:     &startST,
		CurrentStarTime:      &startST,
		CurrentStarTimestamp: startST.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{
			Race: "人類",
		},
	})

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	// Drain initial snapshot
	var initial domain.WSEvent
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&initial); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}

	// 1. Explicit time advance ("過了三個月") -> advances to 1100-04-01 (春)
	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "user.message",
		SenderID:    "user-time-1",
		SenderName:  "無名旅人",
		CharacterID: charID,
		Content:     "過了三個月，我再次踏進這間酒館。",
	}); err != nil {
		t.Fatalf("write explicit time message: %v", err)
	}

	var sawMonth4Scene bool
	var round1Ends int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && round1Ends < 3 {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read round1 event: %v", err)
		}
		if evt.Type == "scene.updated" && evt.Scene != nil && evt.Scene.StarTime != nil {
			if evt.Scene.StarTime.Month == 4 && evt.Scene.Season == "春" {
				sawMonth4Scene = true
			}
		}
		if evt.Type == "message.stream.end" {
			round1Ends++
		}
	}
	if !sawMonth4Scene {
		t.Fatalf("expected scene.updated to advance to month 4 (春)")
	}

	// 2. Fuzzy time ("過了一段時間") -> pauses NPCs & emits time.advance.confirm_required
	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "user.message",
		SenderID:    "user-time-1",
		SenderName:  "無名旅人",
		CharacterID: charID,
		Content:     "過了一段時間後，我走到櫃台前。",
	}); err != nil {
		t.Fatalf("write fuzzy time message: %v", err)
	}

	var confirmEvt *domain.WSEvent
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read fuzzy event: %v", err)
		}
		if evt.Type == "message.stream.start" {
			t.Fatalf("NPC/narrator should pause before fuzzy time confirmation")
		}
		if evt.Type == "time.advance.confirm_required" {
			confirmEvt = &evt
			break
		}
	}
	if confirmEvt == nil || confirmEvt.TimeConfirmation == nil {
		t.Fatalf("expected time.advance.confirm_required event")
	}

	// 3. Confirm next_morning -> advances to 1100-04-02 06:00 and resumes narrator + NPCs
	if err := conn.WriteJSON(domain.WSEvent{
		Type: "time.advance.confirm",
		TimeConfirmation: &domain.TimeAdvanceConfirmation{
			PendingID:      confirmEvt.TimeConfirmation.PendingID,
			ChosenOptionID: "next_morning",
		},
	}); err != nil {
		t.Fatalf("write confirm event: %v", err)
	}

	var sawNextMorning bool
	var resumedEnds int
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && resumedEnds < 3 {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read resumed event: %v", err)
		}
		if evt.Type == "scene.updated" && evt.Scene != nil && evt.Scene.StarTime != nil {
			if evt.Scene.StarTime.Day == 2 && evt.Scene.StarTime.Hour == 6 {
				sawNextMorning = true
			}
		}
		if evt.Type == "message.stream.end" {
			resumedEnds++
		}
	}
	if !sawNextMorning || resumedEnds != 3 {
		t.Fatalf("expected next morning scene update and 3 resumed turns, got morning=%v ends=%d", sawNextMorning, resumedEnds)
	}
}

type stubCompleter struct {
	response string
}

func (s *stubCompleter) Complete(_ context.Context, _, _ string) (string, error) {
	return s.response, nil
}

func TestWebSocketAsyncExtractionBroadcastsCardUpdateAndWritesNPCKnowledge(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	hotPath := service.NewHotPathService(repo, mem, nil)
	streamer := &director.StubStreamer{ChunkDelay: 0}
	sceneDir := director.NewSceneDirector(repo, mem, mem, streamer, 3, nil)
	sceneDir.SetCompleter(&stubCompleter{
		response: `{
			"skip": false,
			"claimed_name": "亞瑟",
			"additions": [
				{"target": "titles", "value": "聖騎士", "status": "confirmed", "note": "在酒館自述為聖騎士", "fact_category": "identity"},
				{"target": "visible_equipment", "value": "符文劍", "status": "confirmed", "note": "展示腰間符文劍", "fact_category": "equipment"}
			]
		}`,
	})
	h := httpapi.NewHandler(hotPath, sceneDir, mem, nil)

	ctx := context.Background()
	charID := "01JCHAR0000000000000000101"
	startST := domain.StarTime{Year: 1100, Month: 3, Day: 15, Hour: 18, Minute: 30}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charID,
		Name:                 "無名旅人",
		Age:                  22,
		StartingStarTime:     &startST,
		CurrentStarTime:      &startST,
		CurrentStarTimestamp: startST.ToTimestamp(),
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "人類",
			AppearanceNotes: "一般長相",
		},
		IdentityCard: domain.IdentityCard{
			Origins: domain.CardEntryList{{Value: "旅人", Status: domain.CardStatusConfirmed}},
		},
	})

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	// Drain initial snapshot
	var initial domain.WSEvent
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&initial); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}

	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "user.message",
		SenderID:    "google-sub-101",
		SenderName:  "無名旅人",
		CharacterID: charID,
		Content:     "各位好，我叫亞瑟，我是聖騎士，我有一把符文劍。",
	}); err != nil {
		t.Fatalf("write user.message: %v", err)
	}

	var cardUpdated *domain.WSEvent
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && cardUpdated == nil {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read ws event: %v", err)
		}
		if evt.Type == "character.card.updated" {
			copyEvt := evt
			cardUpdated = &copyEvt
		}
	}

	sceneDir.WaitBackgroundTasks()

	if cardUpdated == nil {
		t.Fatalf("expected character.card.updated event to be broadcast")
	}
	if cardUpdated.CharacterID != charID || cardUpdated.CharacterName != "亞瑟" {
		t.Fatalf("unexpected character update metadata: %+v", cardUpdated)
	}
	if cardUpdated.IdentityCard == nil || len(cardUpdated.IdentityCard.Titles) != 1 || cardUpdated.IdentityCard.Titles[0].Value != "聖騎士" {
		t.Fatalf("expected 聖騎士 in identity_card.titles, got %+v", cardUpdated.IdentityCard)
	}
	if cardUpdated.VisibilityProfile == nil || len(cardUpdated.VisibilityProfile.VisibleEquipment) != 1 || cardUpdated.VisibilityProfile.VisibleEquipment[0].Value != "符文劍" {
		t.Fatalf("expected 符文劍 in visible_equipment, got %+v", cardUpdated.VisibilityProfile)
	}
	if len(cardUpdated.NPCKnowledgeAdded) == 0 || cardUpdated.NPCKnowledgeAdded[0].LearnedStarTime == nil || cardUpdated.NPCKnowledgeAdded[0].LearnedStarTime.Year != 1100 {
		t.Fatalf("expected NPCKnowledgeAdded with StarTime in character.card.updated event, got %+v", cardUpdated.NPCKnowledgeAdded)
	}

	// Verify persisted character & NPC knowledge in repository
	persistedChar, err := repo.GetCharacterVisibility(ctx, charID)
	if err != nil || persistedChar == nil || persistedChar.Name != "亞瑟" {
		t.Fatalf("expected persisted character name 亞瑟, got %+v err=%v", persistedChar, err)
	}
	facts, err := repo.ListNPCKnowledge(ctx, "npc-innkeeper", charID, startST.ToTimestamp())
	if err != nil || len(facts) < 2 {
		t.Fatalf("expected innkeeper knowledge persisted, got len=%d err=%v", len(facts), err)
	}
}

func TestWebSocketNarrativeSceneTransitionAndHearsayFilter(t *testing.T) {
	h, _ := newTestHandler(3)
	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	var initial domain.WSEvent
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&initial); err != nil {
		t.Fatalf("read initial snapshot: %v", err)
	}
	if len(initial.NPCs) != 2 {
		t.Fatalf("expected 2 initial tavern NPCs in scene.snapshot, got %d", len(initial.NPCs))
	}

	// 1. Hearsay must NOT emit scene.updated
	if err := conn.WriteJSON(domain.WSEvent{
		Type:       "user.message",
		SenderID:   "user-scene-1",
		SenderName: "無名旅人",
		Content:    "聽說森林常起霧",
	}); err != nil {
		t.Fatalf("write hearsay message: %v", err)
	}

	var hearsayEnds int
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && hearsayEnds < 1 {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read hearsay event: %v", err)
		}
		if evt.Type == "scene.updated" {
			t.Fatalf("hearsay message must NOT trigger scene.updated: %+v", evt)
		}
		if evt.Type == "message.stream.end" {
			hearsayEnds++
		}
	}

	// 2. Settled transition message -> scene.updated (迷霧森林 / 細雨綿綿) + narrator (anchored innkeeper & knight both stay behind at tavern)
	if err := conn.WriteJSON(domain.WSEvent{
		Type:       "user.message",
		SenderID:   "user-scene-1",
		SenderName: "無名旅人",
		Content:    "我們大家起身離開酒館，冒著細雨走進迷霧森林",
	}); err != nil {
		t.Fatalf("write transition message: %v", err)
	}

	var sceneEvt *domain.WSEvent
	var ended []domain.WSEvent
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (sceneEvt == nil || len(ended) < 1) {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read transition event: %v", err)
		}
		if evt.Type == "scene.updated" {
			copyEvt := evt
			sceneEvt = &copyEvt
		}
		if evt.Type == "message.stream.end" {
			ended = append(ended, evt)
		}
	}

	if sceneEvt == nil || sceneEvt.Scene == nil {
		t.Fatalf("expected scene.updated event")
	}
	if sceneEvt.Scene.Location != "迷霧森林" || sceneEvt.Scene.Weather != "細雨綿綿" {
		t.Fatalf("expected 迷霧森林 / 細雨綿綿, got %+v", sceneEvt.Scene)
	}
	if len(sceneEvt.LocationHistory) != 2 || sceneEvt.LocationHistory[1] != "迷霧森林" {
		t.Fatalf("expected location_history [港邊酒館, 迷霧森林], got %+v", sceneEvt.LocationHistory)
	}
	if len(sceneEvt.NPCs) != 0 {
		t.Fatalf("expected 0 tavern anchored NPCs active after leaving tavern, got %+v", sceneEvt.NPCs)
	}
	if len(ended) != 1 || ended[0].SenderType != domain.SenderNarrator {
		t.Fatalf("expected [narrator], got %+v", ended)
	}
}

type stubTranslator struct{}

func (s *stubTranslator) Translate(_ context.Context, text, src, dst string) (string, error) {
	if src == dst {
		return text, nil
	}
	switch dst {
	case "en":
		if strings.Contains(text, "こんばんは") || strings.Contains(text, "皆さん") {
			return "Good evening, everyone!", nil
		}
		return "[en] " + text, nil
	case "zh-TW":
		return "[zh-TW] " + text, nil
	case "ja":
		return "[ja] " + text, nil
	case "fr":
		return "[fr] " + text, nil
	default:
		return "[" + dst + "] " + text, nil
	}
}

type englishSentenceStreamer struct{}

func (e *englishSentenceStreamer) StreamTurn(_ context.Context, _ domain.RoomContext, _ []domain.Message, turn director.TurnSpec, _ string, onChunk func(string) error) (string, error) {
	if turn.TargetLocale == "ja" {
		s1 := "酒場へようこそ。"
		s2 := "温かいシチューができていますよ！"
		if turn.SenderID == "npc-knight" {
			s1 = "外の霧に気をつけろ。"
			s2 = "油断するな。"
		}
		_ = onChunk(s1)
		_ = onChunk(s2)
		return s1 + s2, nil
	}
	s1 := "Welcome to the tavern. "
	s2 := "Warm stew is ready!"
	if turn.SenderID == "npc-knight" {
		s1 = "Watch the mist outside. "
		s2 = "Stay sharp."
	}
	_ = onChunk(s1)
	_ = onChunk(s2)
	return s1 + s2, nil
}

func TestWebSocketCrossLocalePlayerAndSentenceStreaming(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	hotPath := service.NewHotPathService(repo, mem, nil)
	sceneDir := director.NewSceneDirector(repo, mem, mem, &englishSentenceStreamer{}, 2, nil)
	sceneDir.SetTranslator(&stubTranslator{})
	h := httpapi.NewHandler(hotPath, sceneDir, mem, nil)

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	// Connect Player A in Japanese and Player B in Traditional Chinese
	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1"
	connJA, _, err := websocket.DefaultDialer.Dial(wsBase+"?locale=ja", nil)
	if err != nil {
		t.Fatalf("dial ja: %v", err)
	}
	defer connJA.Close()

	connTW, _, err := websocket.DefaultDialer.Dial(wsBase+"?locale=zh-TW", nil)
	if err != nil {
		t.Fatalf("dial zh-TW: %v", err)
	}
	defer connTW.Close()

	// Drain initial scene.snapshot on both connections
	var snapJA, snapTW domain.WSEvent
	_ = connJA.SetReadDeadline(time.Now().Add(3 * time.Second))
	_ = connTW.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := connJA.ReadJSON(&snapJA); err != nil || snapJA.Locale != "ja" {
		t.Fatalf("unexpected ja snapshot: %+v err=%v", snapJA, err)
	}
	if err := connTW.ReadJSON(&snapTW); err != nil || snapTW.Locale != "zh-TW" {
		t.Fatalf("unexpected tw snapshot: %+v err=%v", snapTW, err)
	}

	// Player A speaks Japanese -> generated natively in Japanese with async English & zh-TW backfill
	if err := connJA.WriteJSON(domain.WSEvent{
		Type:       "user.message",
		SenderID:   "player-ja",
		SenderName: "無名旅人",
		Content:    "こんばんは、皆さん！",
	}); err != nil {
		t.Fatalf("write ja message: %v", err)
	}

	readEvents := func(c *websocket.Conn, waitTransReady bool) ([]domain.WSEvent, error) {
		var out []domain.WSEvent
		var npcEnds, transReady int
		dl := time.Now().Add(5 * time.Second)
		for time.Now().Before(dl) && (npcEnds < 2 || (waitTransReady && transReady < 3)) {
			_ = c.SetReadDeadline(dl)
			var evt domain.WSEvent
			if err := c.ReadJSON(&evt); err != nil {
				return out, err
			}
			out = append(out, evt)
			if evt.Type == "message.stream.end" {
				npcEnds++
			}
			if evt.Type == "message.translation.ready" {
				transReady++
			}
		}
		return out, nil
	}

	evtsJA, err := readEvents(connJA, false)
	if err != nil {
		t.Fatalf("read ja events: %v", err)
	}
	sceneDir.WaitBackgroundTasks()
	evtsTW, err := readEvents(connTW, true)
	if err != nil {
		t.Fatalf("read tw events: %v", err)
	}

	// Player A sees their own Japanese original AND native Japanese NPC replies with zero round-trip translation;
	// Player B receives message.translation.ready events in zh-TW.
	var msgCreatedJA, msgCreatedTW, npcEndJA, npcTransTW *domain.WSEvent
	var jaDeltas []string
	for i := range evtsJA {
		switch evtsJA[i].Type {
		case "message.created":
			msgCreatedJA = &evtsJA[i]
		case "message.stream.delta":
			jaDeltas = append(jaDeltas, evtsJA[i].Chunk)
		case "message.stream.end":
			if npcEndJA == nil {
				npcEndJA = &evtsJA[i]
			}
		}
	}
	for i := range evtsTW {
		switch evtsTW[i].Type {
		case "message.created":
			msgCreatedTW = &evtsTW[i]
		case "message.translation.ready":
			if evtsTW[i].Locale == "zh-TW" && npcTransTW == nil && msgCreatedTW != nil && evtsTW[i].MessageID != msgCreatedTW.MessageID {
				npcTransTW = &evtsTW[i]
			}
		}
	}

	if msgCreatedJA == nil || msgCreatedJA.Content != "こんばんは、皆さん！" || msgCreatedJA.IsTranslated {
		t.Fatalf("Player A should see original Japanese immediately, got %+v", msgCreatedJA)
	}
	if len(jaDeltas) < 2 || !strings.Contains(strings.Join(jaDeltas, ""), "酒場へようこそ。") {
		t.Fatalf("expected native Japanese streaming deltas for Player A, got %+v", jaDeltas)
	}
	if npcEndJA == nil || npcEndJA.SourceLocale != "ja" || npcEndJA.IsTranslated || !strings.Contains(npcEndJA.Content, "酒場へようこそ。") {
		t.Fatalf("expected native ja NPC stream end with IsTranslated=false, got %+v", npcEndJA)
	}
	if msgCreatedTW == nil || !msgCreatedTW.TranslationPending || msgCreatedTW.OriginalContent != "こんばんは、皆さん！" {
		t.Fatalf("Player B should initially see translation_pending=true before async backfill, got %+v", msgCreatedTW)
	}
	if npcTransTW == nil || !strings.Contains(npcTransTW.Content, "[zh-TW]") || !npcTransTW.IsTranslated {
		t.Fatalf("expected async zh-TW translation.ready for Player B, got %+v", npcTransTW)
	}

	// History API returns asynchronously backfilled Canonical English in DB, Japanese original for ja, cached zh-TW for zh-TW, and triggers async backfill for fr
	recEN := httptest.NewRecorder()
	h.Routes().ServeHTTP(recEN, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?locale=en", nil))
	var enResp domain.MessagesResponse
	_ = json.Unmarshal(recEN.Body.Bytes(), &enResp)
	if len(enResp.Data) < 3 || enResp.Data[len(enResp.Data)-1].Content != "Good evening, everyone!" || !strings.HasPrefix(enResp.Data[0].Content, "[en]") || !enResp.Data[len(enResp.Data)-1].IsTranslated {
		t.Fatalf("expected asynchronously backfilled English canonical content in repository, got %+v", enResp.Data)
	}

	recFR := httptest.NewRecorder()
	h.Routes().ServeHTTP(recFR, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?locale=fr", nil))
	var frResp domain.MessagesResponse
	_ = json.Unmarshal(recFR.Body.Bytes(), &frResp)
	if len(frResp.Data) == 0 || !frResp.Data[0].TranslationPending {
		t.Fatalf("expected translation_pending=true on first cold fr request, got %+v", frResp.Data)
	}

	sceneDir.WaitBackgroundTasks()

	recFR2 := httptest.NewRecorder()
	h.Routes().ServeHTTP(recFR2, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?locale=fr", nil))
	var frResp2 domain.MessagesResponse
	_ = json.Unmarshal(recFR2.Body.Bytes(), &frResp2)
	if len(frResp2.Data) == 0 || frResp2.Data[0].TranslationPending || !strings.HasPrefix(frResp2.Data[0].Content, "[fr]") {
		t.Fatalf("expected persisted fr translation after async backfill, got %+v", frResp2.Data)
	}
}

func TestWebSocketAndAPINPCAvatarCausalityAndSidebarSanitization(t *testing.T) {
	h, repo := newTestHandler(3)
	ctx := context.Background()

	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 18, Minute: 30}
	t2 := domain.StarTime{Year: 1100, Month: 1, Day: 2, Hour: 18, Minute: 30}
	t1Ts := t1.ToTimestamp()
	t2Ts := t2.ToTimestamp()

	charT1 := "01JCHAR00000000000000000T1"
	charT2 := "01JCHAR00000000000000000T2"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charT1,
		Name:                 "無名旅人",
		CurrentStarTime:      &t1,
		CurrentStarTimestamp: t1Ts,
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charT2,
		Name:                 "無名旅人",
		CurrentStarTime:      &t2,
		CurrentStarTimestamp: t2Ts,
	})

	_ = repo.AppendNPCAvatar(ctx, domain.NPCAvatar{
		ID:                     "01JFAV000000000000000000T1",
		NPCID:                  "npc-knight",
		EffectiveStarTime:      &t1,
		EffectiveStarTimestamp: t1Ts,
		ImageURL:               "https://cdn.azurlane.uk/npcs/npc-knight/t1_sword.png",
		AppearanceDelta:        "Holding rune longsword",
		TriggerReason:          domain.AvatarTriggerEquipmentChanged,
	})
	_ = repo.AppendNPCAvatar(ctx, domain.NPCAvatar{
		ID:                     "01JFAV000000000000000000T2",
		NPCID:                  "npc-knight",
		EffectiveStarTime:      &t2,
		EffectiveStarTimestamp: t2Ts,
		ImageURL:               "https://cdn.azurlane.uk/npcs/npc-knight/t2_shield.png",
		AppearanceDelta:        "Carrying iron shield",
		TriggerReason:          domain.AvatarTriggerEquipmentChanged,
	})

	_ = repo.SaveMessage(ctx, domain.Message{
		ID:            "01JMSG000000000000000000T1",
		RoomID:        "tavern-1",
		SenderType:    domain.SenderNPC,
		SenderID:      "npc-knight",
		SenderName:    domain.StrPtr("流浪劍士・雷恩"),
		Content:       "My sword is drawn.",
		StarTimestamp: t1Ts,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})
	_ = repo.SaveMessage(ctx, domain.Message{
		ID:            "01JMSG000000000000000000T2",
		RoomID:        "tavern-1",
		SenderType:    domain.SenderNPC,
		SenderID:      "npc-knight",
		SenderName:    domain.StrPtr("流浪劍士・雷恩"),
		Content:       "Now I bear an iron shield.",
		StarTimestamp: t2Ts,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	// 1. WebSocket connected as T1 must ONLY receive T1 sword avatar, NEVER T2 shield avatar, and hidden fields must be stripped
	wsT1, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/tavern-1?character_id="+charT1, nil)
	if err != nil {
		t.Fatalf("dial wsT1: %v", err)
	}
	defer wsT1.Close()

	var snapT1 domain.WSEvent
	_ = wsT1.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := wsT1.ReadJSON(&snapT1); err != nil {
		t.Fatalf("read snapT1: %v", err)
	}
	var knightT1 *domain.NPC
	for i := range snapT1.NPCs {
		if snapT1.NPCs[i].ID == "npc-knight" {
			knightT1 = &snapT1.NPCs[i]
		}
		if snapT1.NPCs[i].RPGClass != "" || snapT1.NPCs[i].PersonaPrompt != "" || snapT1.NPCs[i].LifeGoal != "" || snapT1.NPCs[i].PersonalityProfile != nil {
			t.Fatalf("sidebar NPC leaked hidden attributes: %+v", snapT1.NPCs[i])
		}
	}
	if knightT1 == nil || knightT1.AvatarURL != "https://cdn.azurlane.uk/npcs/npc-knight/t1_sword.png" {
		t.Fatalf("expected T1 viewer to see sword avatar, got %+v", knightT1)
	}
	for _, av := range knightT1.Avatars {
		if av.EffectiveStarTimestamp > t1Ts {
			t.Fatalf("T1 viewer received future avatar in timeline: %+v", av)
		}
	}

	// 2. WebSocket connected as T2 sees T2 shield avatar
	wsT2, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/tavern-1?character_id="+charT2, nil)
	if err != nil {
		t.Fatalf("dial wsT2: %v", err)
	}
	defer wsT2.Close()

	var snapT2 domain.WSEvent
	_ = wsT2.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := wsT2.ReadJSON(&snapT2); err != nil {
		t.Fatalf("read snapT2: %v", err)
	}
	var knightT2 *domain.NPC
	for i := range snapT2.NPCs {
		if snapT2.NPCs[i].ID == "npc-knight" {
			knightT2 = &snapT2.NPCs[i]
		}
	}
	if knightT2 == nil || knightT2.AvatarURL != "https://cdn.azurlane.uk/npcs/npc-knight/t2_shield.png" {
		t.Fatalf("expected T2 viewer to see shield avatar, got %+v", knightT2)
	}

	// 3. History REST API resolves each bubble at its own msg.star_timestamp, and viewer_star_timestamp caps future avatars
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?locale=en", nil))
	var msgResp domain.MessagesResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &msgResp)
	if len(msgResp.Data) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgResp.Data))
	}
	if msgResp.Data[0].SenderAvatarURL == nil || *msgResp.Data[0].SenderAvatarURL != "https://cdn.azurlane.uk/npcs/npc-knight/t2_shield.png" {
		t.Fatalf("expected T2 message to resolve shield avatar, got %+v", msgResp.Data[0])
	}
	if msgResp.Data[1].SenderAvatarURL == nil || *msgResp.Data[1].SenderAvatarURL != "https://cdn.azurlane.uk/npcs/npc-knight/t1_sword.png" {
		t.Fatalf("expected T1 message to resolve sword avatar, got %+v", msgResp.Data[1])
	}

	recCapped := httptest.NewRecorder()
	h.Routes().ServeHTTP(recCapped, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?locale=en&viewer_star_timestamp="+strconv.FormatInt(t1Ts, 10), nil))
	var cappedResp domain.MessagesResponse
	_ = json.Unmarshal(recCapped.Body.Bytes(), &cappedResp)
	if cappedResp.Data[0].SenderAvatarURL == nil || *cappedResp.Data[0].SenderAvatarURL != "https://cdn.azurlane.uk/npcs/npc-knight/t1_sword.png" {
		t.Fatalf("expected viewer_star_timestamp=T1 to prevent future shield avatar leak, got %+v", cappedResp.Data[0])
	}
}

func TestLocationStateAndVisualsCausalityAPI(t *testing.T) {
	ctx := context.Background()
	repo := repository.NewMemoryMessageRepository()
	cache := repository.NewMemoryCacheAndBroker()
	hotPath := service.NewHotPathService(repo, cache, nil)
	sceneDir := director.NewSceneDirector(repo, cache, cache, &director.StubStreamer{}, 2, nil)
	h := httpapi.NewHandler(hotPath, sceneDir, cache, nil)

	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	t2 := domain.StarTime{Year: 1100, Month: 5, Day: 10, Hour: 20, Minute: 0}

	_ = repo.AppendLocationVisual(ctx, domain.LocationVisual{
		ID:                     "vis-0",
		WorldID:                domain.DefaultWorldID,
		LocationID:             "loc-harbor-tavern",
		Status:                 domain.EntityStatusIntact,
		ImageURL:               "https://cdn.azurlane.uk/locations/loc-harbor-tavern/0_intact.jpg",
		VisualPrompt:           "secret prompt",
		EffectiveStarTimestamp: 0,
	})
	_, err := repo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
		WorldID:                domain.DefaultWorldID,
		EntityType:             domain.EntityTypeLocation,
		EntityID:               "loc-harbor-tavern",
		TargetStatus:           domain.EntityStatusRuins,
		PrerequisiteStatus:     domain.EntityStatusIntact,
		SummaryEN:              "Harbor Tavern burned to ruins.",
		SummaryOriginal:        "港邊酒館遭大火燒成焦黑廢墟。",
		SummaryTranslations:    map[string]string{"en": "Harbor Tavern burned to ruins.", "zh-TW": "港邊酒館遭大火燒成焦黑廢墟。"},
		SourceLocale:           "zh-TW",
		IsMajorEvent:           true,
		EffectiveStarTime:      &t2,
		EffectiveStarTimestamp: t2.ToTimestamp(),
	})
	if err != nil {
		t.Fatalf("apply entity state: %v", err)
	}
	_ = repo.AppendLocationVisual(ctx, domain.LocationVisual{
		ID:                     "vis-2",
		WorldID:                domain.DefaultWorldID,
		LocationID:             "loc-harbor-tavern",
		Status:                 domain.EntityStatusRuins,
		ImageURL:               "https://cdn.azurlane.uk/locations/loc-harbor-tavern/t2_ruins.jpg",
		VisualPrompt:           "secret ruins prompt",
		EffectiveStarTimestamp: t2.ToTimestamp(),
	})

	// Early timeline sees intact + initial visual only (visual_prompt stripped)
	recEarly := httptest.NewRecorder()
	h.Routes().ServeHTTP(recEarly, httptest.NewRequest(http.MethodGet, "/v1/locations/loc-harbor-tavern/state?locale=zh-TW&as_of_star_timestamp="+strconv.FormatInt(t1.ToTimestamp(), 10), nil))
	if recEarly.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recEarly.Code)
	}
	var earlyBody struct {
		Data struct {
			Status    string  `json:"status"`
			Summary   string  `json:"summary"`
			VisualURL *string `json:"visual_url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recEarly.Body.Bytes(), &earlyBody)
	if earlyBody.Data.Status != domain.EntityStatusIntact || earlyBody.Data.VisualURL == nil || *earlyBody.Data.VisualURL != "https://cdn.azurlane.uk/locations/loc-harbor-tavern/0_intact.jpg" {
		t.Fatalf("early state leaked future state/visual: %+v", earlyBody.Data)
	}

	// Late timeline sees ruins + summary + ruins visual
	recLate := httptest.NewRecorder()
	h.Routes().ServeHTTP(recLate, httptest.NewRequest(http.MethodGet, "/v1/locations/loc-harbor-tavern/state?locale=zh-TW&as_of_star_timestamp="+strconv.FormatInt(t2.ToTimestamp(), 10), nil))
	var lateBody struct {
		Data struct {
			Status    string  `json:"status"`
			Summary   string  `json:"summary"`
			VisualURL *string `json:"visual_url"`
		} `json:"data"`
	}
	_ = json.Unmarshal(recLate.Body.Bytes(), &lateBody)
	if lateBody.Data.Status != domain.EntityStatusRuins || lateBody.Data.Summary != "港邊酒館遭大火燒成焦黑廢墟。" || lateBody.Data.VisualURL == nil || *lateBody.Data.VisualURL != "https://cdn.azurlane.uk/locations/loc-harbor-tavern/t2_ruins.jpg" {
		t.Fatalf("unexpected late state: %+v", lateBody.Data)
	}

	recVis := httptest.NewRecorder()
	h.Routes().ServeHTTP(recVis, httptest.NewRequest(http.MethodGet, "/v1/locations/loc-harbor-tavern/visuals?as_of_star_timestamp="+strconv.FormatInt(t1.ToTimestamp(), 10), nil))
	var visBody struct {
		Data []domain.LocationVisual `json:"data"`
	}
	_ = json.Unmarshal(recVis.Body.Bytes(), &visBody)
	if len(visBody.Data) != 1 || visBody.Data[0].VisualPrompt != "" {
		t.Fatalf("expected 1 causality-filtered visual without prompt, got %+v", visBody.Data)
	}
}

func TestListMessagesCharacterIsolationAndDefaultLimit50(t *testing.T) {
	h, repo := newTestHandler(3)
	ctx := context.Background()

	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}.ToTimestamp()
	t2 := domain.StarTime{Year: 1105, Month: 1, Day: 1, Hour: 8, Minute: 0}.ToTimestamp()

	for i := 1; i <= 55; i++ {
		id := "01JCHARA000000000000000" + strconv.Itoa(100+i)
		_ = repo.SaveMessage(ctx, domain.Message{
			ID:            id,
			RoomID:        "tavern-1",
			SenderType:    domain.SenderUser,
			SenderID:      "player-1",
			SenderName:    domain.StrPtr("無名旅人"),
			CharacterID:   "char-A",
			Content:       "Char A message " + strconv.Itoa(i),
			StarTimestamp: t1,
			CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		})
	}
	_ = repo.SaveMessage(ctx, domain.Message{
		ID:            "01JCHARB000000000000000999",
		RoomID:        "tavern-1",
		SenderType:    domain.SenderUser,
		SenderID:      "player-1",
		SenderName:    domain.StrPtr("無名旅人"),
		CharacterID:   "char-B",
		Content:       "Char B future message",
		StarTimestamp: t2,
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
	})

	// Default limit is 50 and strictly isolates char-A
	recA := httptest.NewRecorder()
	h.Routes().ServeHTTP(recA, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?character_id=char-A&locale=en", nil))
	if recA.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", recA.Code)
	}
	var respA domain.MessagesResponse
	_ = json.Unmarshal(recA.Body.Bytes(), &respA)
	if len(respA.Data) != 50 || !respA.Meta.HasMore || respA.Meta.NextCursor == nil {
		t.Fatalf("expected 50 messages with has_more=true, got count=%d meta=%+v", len(respA.Data), respA.Meta)
	}
	for _, m := range respA.Data {
		if m.CharacterID != "char-A" {
			t.Fatalf("leaked non-char-A message: %+v", m)
		}
	}

	// Second request hits character-scoped hot cache
	recAHit := httptest.NewRecorder()
	h.Routes().ServeHTTP(recAHit, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?character_id=char-A&locale=en", nil))
	var respAHit domain.MessagesResponse
	_ = json.Unmarshal(recAHit.Body.Bytes(), &respAHit)
	if !respAHit.Meta.CacheHit {
		t.Fatalf("expected character-scoped cache hit")
	}

	// char-B request returns only char-B (separate cache key)
	recB := httptest.NewRecorder()
	h.Routes().ServeHTTP(recB, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?character_id=char-B&locale=en", nil))
	var respB domain.MessagesResponse
	_ = json.Unmarshal(recB.Body.Bytes(), &respB)
	if len(respB.Data) != 1 || respB.Data[0].CharacterID != "char-B" || respB.Meta.CacheHit {
		t.Fatalf("expected isolated char-B miss with 1 message, got %+v", respB)
	}

	// Causality filter: char-B message at t2 is hidden if viewer_star_timestamp=t1
	recBCapped := httptest.NewRecorder()
	h.Routes().ServeHTTP(recBCapped, httptest.NewRequest(http.MethodGet, "/v1/rooms/tavern-1/messages?character_id=char-B&locale=en&viewer_star_timestamp="+strconv.FormatInt(t1, 10), nil))
	var respBCapped domain.MessagesResponse
	_ = json.Unmarshal(recBCapped.Body.Bytes(), &respBCapped)
	if len(respBCapped.Data) != 0 {
		t.Fatalf("expected 0 messages when viewer_star_timestamp < msg.star_timestamp, got %+v", respBCapped.Data)
	}
}

func TestWebSocketMultiplexedCharacterSubscriptionsAndStreamCharacterID(t *testing.T) {
	h, repo := newTestHandler(2)
	ctx := context.Background()

	tA := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}
	tB := domain.StarTime{Year: 1102, Month: 5, Day: 3, Hour: 14, Minute: 0}
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-multi-A",
		Name:                 "無名旅人",
		CurrentStarTime:      &tA,
		CurrentStarTimestamp: tA.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   "char-multi-B",
		Name:                 "無名旅人",
		CurrentStarTime:      &tB,
		CurrentStarTimestamp: tB.ToTimestamp(),
	})

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1?locale=en&character_id=char-multi-A"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	var snap domain.WSEvent
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.ReadJSON(&snap); err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if snap.CharacterID != "char-multi-A" {
		t.Fatalf("expected initial snapshot for char-multi-A, got %+v", snap)
	}

	// Subscribe char-multi-B on the same single WS connection
	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "character.subscribe",
		CharacterID: "char-multi-B",
	}); err != nil {
		t.Fatalf("write character.subscribe: %v", err)
	}

	// Send user.message for char-multi-A and then immediately switch/sync to char-multi-B while A streams in background
	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "user.message",
		CharacterID: "char-multi-A",
		SenderID:    "player-1",
		SenderName:  "無名旅人",
		Content:     "Hello from A",
	}); err != nil {
		t.Fatalf("write user.message A: %v", err)
	}
	if err := conn.WriteJSON(domain.WSEvent{
		Type:        "character.sync",
		CharacterID: "char-multi-B",
	}); err != nil {
		t.Fatalf("write character.sync B: %v", err)
	}

	var sawStreamStartA, sawStreamDeltaA, sawStreamEndA, sawSceneB bool
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !(sawStreamStartA && sawStreamDeltaA && sawStreamEndA && sawSceneB) {
		_ = conn.SetReadDeadline(deadline)
		var evt domain.WSEvent
		if err := conn.ReadJSON(&evt); err != nil {
			t.Fatalf("read multiplexed event: %v", err)
		}
		switch evt.Type {
		case "message.stream.start":
			if evt.CharacterID == "char-multi-A" {
				sawStreamStartA = true
			}
		case "message.stream.delta":
			if evt.CharacterID == "char-multi-A" {
				sawStreamDeltaA = true
			}
		case "message.stream.end":
			if evt.CharacterID == "char-multi-A" {
				sawStreamEndA = true
			}
		case "scene.updated":
			if evt.CharacterID == "char-multi-B" {
				sawSceneB = true
			}
		}
	}

	if !sawStreamStartA || !sawStreamDeltaA || !sawStreamEndA || !sawSceneB {
		t.Fatalf("expected all multiplexed events (startA=%v deltaA=%v endA=%v sceneB=%v)", sawStreamStartA, sawStreamDeltaA, sawStreamEndA, sawSceneB)
	}
}

func TestActorAvatarEndpointAndCircleEncounterWS(t *testing.T) {
	h, repo := newTestHandler(3)
	ctx := context.Background()

	t1 := domain.StarTime{Year: 1100, Month: 2, Day: 1, Hour: 18, Minute: 0}
	t2 := domain.StarTime{Year: 1100, Month: 2, Day: 1, Hour: 18, Minute: 25}
	tFuture := domain.StarTime{Year: 1100, Month: 2, Day: 2, Hour: 10, Minute: 0}
	t1Ts := t1.ToTimestamp()
	t2Ts := t2.ToTimestamp()
	tFutureTs := tFuture.ToTimestamp()

	charA := "01JCHARCIRCLE00000000000A"
	charB := "01JCHARCIRCLE00000000000B"

	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charA,
		WorldID:              "world-orion",
		Name:                 "HiddenNameA",
		CurrentStarTime:      &t1,
		CurrentStarTimestamp: t1Ts,
		StartingLocation:     "The Rust Anchor Tavern",
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "精靈",
			Gender:          "女",
			BodyType:        "纖細",
			AppearanceNotes: "Silver cloak traveler",
		},
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID:                   charB,
		WorldID:              "world-orion",
		Name:                 "HiddenNameB",
		CurrentStarTime:      &t2,
		CurrentStarTimestamp: t2Ts,
		StartingLocation:     "The Rust Anchor Tavern",
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "人類",
			Gender:          "男",
			BodyType:        "健壯",
			AppearanceNotes: "Scarred mercenary",
		},
	})

	_ = repo.AppendActorAvatar(ctx, domain.ActorAvatar{
		ID:                     "01JAVCHARA00000000000001",
		ActorType:              domain.ActorTypeCharacter,
		ActorID:                charA,
		EffectiveStarTime:      &t1,
		EffectiveStarTimestamp: t1Ts,
		ImageURL:               "https://cdn.azurlane.uk/characters/" + charA + "/cloak.png",
		TriggerReason:          domain.AvatarTriggerInitialSpawn,
	})
	_ = repo.AppendActorAvatar(ctx, domain.ActorAvatar{
		ID:                     "01JAVCHARA00000000000002",
		ActorType:              domain.ActorTypeCharacter,
		ActorID:                charA,
		EffectiveStarTime:      &tFuture,
		EffectiveStarTimestamp: tFutureTs,
		ImageURL:               "https://cdn.azurlane.uk/characters/" + charA + "/future_armor.png",
		TriggerReason:          domain.AvatarTriggerEquipmentChanged,
	})

	// 1. Unified /v1/actors/{actorType}/{actorId}/avatars filters future portraits when as_of_star_timestamp <= t2Ts
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/actors/character/"+charA+"/avatars?as_of_star_timestamp="+strconv.FormatInt(t2Ts, 10), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from actor avatars endpoint, got %d (%s)", rec.Code, rec.Body.String())
	}
	var avResp struct {
		Data []domain.ActorAvatar `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &avResp); err != nil {
		t.Fatalf("decode actor avatars: %v", err)
	}
	if len(avResp.Data) != 1 || !strings.Contains(avResp.Data[0].ImageURL, "cloak.png") {
		t.Fatalf("expected only causal cloak avatar <= t2Ts, got %+v", avResp.Data)
	}

	srv := httptest.NewServer(h.Routes())
	defer srv.Close()
	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/tavern-1?locale=en&character_id="

	wsA, _, err := websocket.DefaultDialer.Dial(wsBase+charA, nil)
	if err != nil {
		t.Fatalf("dial wsA: %v", err)
	}
	defer wsA.Close()

	wsB, _, err := websocket.DefaultDialer.Dial(wsBase+charB, nil)
	if err != nil {
		t.Fatalf("dial wsB: %v", err)
	}
	defer wsB.Close()

	readUntil := func(conn *websocket.Conn, timeout time.Duration, pred func(domain.WSEvent) bool) (domain.WSEvent, bool) {
		dl := time.Now().Add(timeout)
		for time.Now().Before(dl) {
			_ = conn.SetReadDeadline(dl)
			var evt domain.WSEvent
			if err := conn.ReadJSON(&evt); err != nil {
				return domain.WSEvent{}, false
			}
			if pred(evt) {
				return evt, true
			}
		}
		return domain.WSEvent{}, false
	}

	// Both receive co-located presence with public appearance label (never leaking hidden names)
	presB, ok := readUntil(wsB, 3*time.Second, func(e domain.WSEvent) bool {
		return e.Type == "presence.updated" && len(e.Travelers) > 0
	})
	if !ok {
		t.Fatalf("expected wsB to see co-located charA in presence.updated")
	}
	if presB.Travelers[0].CharacterID != charA || strings.Contains(presB.Travelers[0].DisplayLabel, "HiddenNameA") {
		t.Fatalf("unexpected traveler privacy or identity: %+v", presB.Travelers[0])
	}
	if len(presB.Travelers[0].Avatars) != 1 || !strings.Contains(presB.Travelers[0].Avatars[0].ImageURL, "cloak.png") {
		t.Fatalf("expected causal <= t2Ts avatar on co-located traveler, got %+v", presB.Travelers[0].Avatars)
	}

	// 2. Invite & consent gate
	if err := wsA.WriteJSON(domain.WSEvent{
		Type:              "circle.invite",
		CharacterID:       charA,
		TargetCharacterID: charB,
		KnockMessage:      "May I sit by the hearth?",
		Locale:            "en",
	}); err != nil {
		t.Fatalf("write circle.invite: %v", err)
	}

	invEvt, ok := readUntil(wsB, 3*time.Second, func(e domain.WSEvent) bool {
		return e.Type == "presence.updated" && len(e.PendingInvites) == 1
	})
	if !ok {
		t.Fatalf("expected wsB to receive pending invite")
	}
	inviteID := invEvt.PendingInvites[0].ID

	if err := wsB.WriteJSON(domain.WSEvent{
		Type:        "circle.invite.accept",
		CharacterID: charB,
		InviteID:    inviteID,
		Locale:      "en",
	}); err != nil {
		t.Fatalf("write circle.invite.accept: %v", err)
	}

	joinedA, ok := readUntil(wsA, 3*time.Second, func(e domain.WSEvent) bool {
		return e.Type == "presence.updated" && e.Circle != nil && len(e.Circle.MemberIDs) == 2
	})
	if !ok {
		t.Fatalf("expected wsA to receive aligned circle after consent")
	}
	if joinedA.Circle.SyncStarTs != t2Ts {
		t.Fatalf("expected forward-aligned sync_star_timestamp=%d, got %d", t2Ts, joinedA.Circle.SyncStarTs)
	}

	// 3. Peer user.message broadcasts to circle member with char: prefix and causal avatar
	if err := wsA.WriteJSON(domain.WSEvent{
		Type:        "user.message",
		CharacterID: charA,
		SenderID:    "player-same-account",
		SenderName:  "HiddenNameA",
		Content:     "Good evening, stranger.",
		Locale:      "en",
	}); err != nil {
		t.Fatalf("write user.message in circle: %v", err)
	}

	peerMsg, ok := readUntil(wsB, 3*time.Second, func(e domain.WSEvent) bool {
		return e.Type == "message.created" && e.SenderID == "char:"+charA
	})
	if !ok {
		t.Fatalf("expected wsB to receive mirrored circle message with char: prefix")
	}
	if !strings.Contains(peerMsg.SenderAvatarURL, "cloak.png") {
		t.Fatalf("expected peer message to carry causal cloak avatar, got %q", peerMsg.SenderAvatarURL)
	}
	if strings.Contains(peerMsg.SenderName, "HiddenNameA") {
		t.Fatalf("peer sender_name must not leak hidden name before self-disclosure, got %q", peerMsg.SenderName)
	}

	// 4. Consent-free immediate leave
	if err := wsA.WriteJSON(domain.WSEvent{
		Type:        "circle.leave",
		CharacterID: charA,
		Locale:      "en",
	}); err != nil {
		t.Fatalf("write circle.leave: %v", err)
	}

	if _, ok := readUntil(wsA, 3*time.Second, func(e domain.WSEvent) bool {
		return e.Type == "presence.updated" && e.Circle == nil
	}); !ok {
		t.Fatalf("expected wsA circle cleared immediately on leave")
	}
}

func TestListMessagesPreservesActionEntryAndBeatTypes(t *testing.T) {
	t.Parallel()

	handler, repo := newTestHandler(3)
	ctx := context.Background()
	ts := time.Now().UTC().Format(time.RFC3339)

	_ = repo.SaveMessage(ctx, domain.Message{
		ID:          "01JBOB60HTTP00000000000001",
		RoomID:      "tavern-1",
		SenderType:  domain.SenderNPC,
		BeatType:    domain.BeatActionOnly,
		SenderID:    "npc-fishmonger",
		SenderName:  domain.StrPtr("港邊市集的女子"),
		CharacterID: "char-bob60",
		Content:     "Places a silver cod onto the wooden board.",
		SceneSnapshot: &domain.SceneSnapshot{
			Location: "港邊市集",
			Weather:  "晴朗微風",
		},
		CreatedAt: ts,
	})
	_ = repo.SaveMessage(ctx, domain.Message{
		ID:          "01JBOB60HTTP00000000000002",
		RoomID:      "tavern-1",
		SenderType:  domain.SenderNPC,
		BeatType:    domain.BeatDialogue,
		SenderID:    "npc-fishmonger",
		SenderName:  domain.StrPtr("港邊市集的女子"),
		CharacterID: "char-bob60",
		Content:     "How many would you like?",
		CreatedAt:   ts,
	})

	srv := httptest.NewServer(handler.Routes())
	defer srv.Close()

	// Both cache miss and cache hit must preserve entry_type=action and beat_type=action_only
	for attempt := 0; attempt < 2; attempt++ {
		res, err := http.Get(srv.URL + "/v1/rooms/tavern-1/messages?character_id=char-bob60&locale=en")
		if err != nil {
			t.Fatalf("GET messages failed (attempt %d): %v", attempt, err)
		}
		var payload domain.MessagesResponse
		if err := json.NewDecoder(res.Body).Decode(&payload); err != nil {
			res.Body.Close()
			t.Fatalf("decode messages failed: %v", err)
		}
		res.Body.Close()
		if len(payload.Data) != 2 {
			t.Fatalf("expected 2 messages, got %d", len(payload.Data))
		}
		if payload.Data[1].EntryType != domain.EntryTypeAction || payload.Data[1].BeatType != domain.BeatActionOnly {
			t.Fatalf("attempt %d: expected action/action_only on message 01, got entry_type=%q beat_type=%q", attempt, payload.Data[1].EntryType, payload.Data[1].BeatType)
		}
		if payload.Data[0].EntryType != domain.EntryTypeDialogue || payload.Data[0].BeatType != domain.BeatDialogue {
			t.Fatalf("attempt %d: expected dialogue/dialogue on message 02, got entry_type=%q beat_type=%q", attempt, payload.Data[0].EntryType, payload.Data[0].BeatType)
		}
	}
}
