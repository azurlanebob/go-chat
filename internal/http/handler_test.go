package httpapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	if resp.Status != "ok" || resp.Service != "chat-hotpath" || resp.Engine != "go" || resp.Timestamp == "" {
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
			VisibleEquipment: []string{"符文戰錘"},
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
			VisibleEquipment: []string{"符文戰錘"},
		},
		Content: "老闆娘，來杯麥酒！",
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

	if innkeeperTurn.Speaker == nil || len(innkeeperTurn.Speaker.VisibilityProfile.VisibleEquipment) != 1 || innkeeperTurn.Speaker.VisibilityProfile.VisibleEquipment[0] != "符文戰錘" {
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
