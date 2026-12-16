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
