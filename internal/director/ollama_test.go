package director

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestOllamaProviderCompleteAndStreamAndUnload(t *testing.T) {
	var (
		mu             sync.Mutex
		capturedBodies []map[string]any
		logBuf         bytes.Buffer
	)
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" {
			http.NotFound(w, r)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		capturedBodies = append(capturedBodies, body)
		mu.Unlock()

		// Unload call (messages empty + keep_alive == 0)
		if msgs, ok := body["messages"].([]any); ok && len(msgs) == 0 {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"qwen3:14b","done":true,"done_reason":"unload"}`))
			return
		}

		if stream, _ := body["stream"].(bool); stream {
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":"<think>hidden"},"done":false}` + "\n"))
			_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":" reasoning</think>Welcome to "},"done":false}` + "\n"))
			_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":"the Harbor Tavern."},"done":false}` + "\n"))
			_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":""},"done":true,"total_duration":1500000000,"load_duration":250000000,"prompt_eval_duration":100000000,"prompt_eval_cached_count":42,"eval_count":18}` + "\n"))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"model":"qwen3:14b",
			"message":{"role":"assistant","content":"<think>internal</think>{\"ok\":true}"},
			"done":true,
			"total_duration":900000000,
			"load_duration":100000000,
			"prompt_eval_duration":80000000,
			"prompt_eval_cached_count":12,
			"eval_count":7
		}`))
	}))
	defer srv.Close()

	provider := NewOllamaProvider(srv.URL+"/api/chat", "qwen3:14b", 120*time.Second, logger)
	lockStore := repository.NewMemoryCacheAndBroker()
	provider.SetVRAMLock(lockStore, 210*time.Second, 30*time.Second)

	// 1. Complete with default think:false, temperature:0, JSON format, and GPU wait notification
	gpuWaitCalled := false
	meta := &LLMCallMeta{}
	ctx := WithGPUWaitNotifier(WithLLMCallMeta(WithOllamaFormat(context.Background(), "json"), meta), func() {
		gpuWaitCalled = true
	})
	out, err := provider.Complete(ctx, "sys", "user")
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if out != `{"ok":true}` {
		t.Fatalf("expected stripped JSON output, got %q", out)
	}
	if !gpuWaitCalled {
		t.Fatalf("expected GPU wait notifier to be triggered when acquiring VRAM lock")
	}
	if meta.Stats.TotalDurationNs != 900000000 || meta.Stats.PromptEvalCachedCount != 12 || meta.Stats.EvalCount != 7 {
		t.Fatalf("expected Ollama observability stats recorded in LLMCallMeta, got %+v", meta.Stats)
	}

	// 2. StreamTurn with WithOllamaThink(true) and streaming <think> stripping
	var chunks strings.Builder
	streamCtx := WithOllamaThink(context.Background(), true)
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館", Weather: "晴朗微風"},
	}
	turn := TurnSpec{
		SenderType: domain.SenderNPC,
		SenderID:   "npc-innkeeper",
		SenderName: "艾琳",
		NPC:        &domain.NPC{ID: "npc-innkeeper", Name: "艾琳"},
	}
	full, err := provider.StreamTurn(streamCtx, room, nil, turn, "chat", func(c string) error {
		chunks.WriteString(c)
		return nil
	})
	if err != nil {
		t.Fatalf("StreamTurn failed: %v", err)
	}
	if full != "Welcome to the Harbor Tavern." || strings.Contains(chunks.String(), "hidden") {
		t.Fatalf("expected <think> stripped from stream output, got full=%q chunks=%q", full, chunks.String())
	}

	// 3. UnloadModel sends keep_alive: 0
	if err := provider.UnloadModel(context.Background()); err != nil {
		t.Fatalf("UnloadModel failed: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(capturedBodies) != 3 {
		t.Fatalf("expected 3 HTTP calls, got %d", len(capturedBodies))
	}
	completeBody := capturedBodies[0]
	if completeBody["think"] != false {
		t.Fatalf("expected default think:false on Complete, got %v", completeBody["think"])
	}
	if completeBody["format"] != "json" {
		t.Fatalf("expected format:json on Complete, got %v", completeBody["format"])
	}
	if opts, _ := completeBody["options"].(map[string]any); opts["temperature"] != float64(0) {
		t.Fatalf("expected temperature:0 on Complete, got %v", opts["temperature"])
	}
	streamBody := capturedBodies[1]
	if streamBody["think"] != true {
		t.Fatalf("expected think:true when WithOllamaThink(true), got %v", streamBody["think"])
	}
	unloadBody := capturedBodies[2]
	if unloadBody["keep_alive"] != float64(0) {
		t.Fatalf("expected keep_alive:0 on UnloadModel, got %v", unloadBody["keep_alive"])
	}

	logged := logBuf.String()
	for _, field := range []string{"total_duration", "load_duration", "prompt_eval_duration", "prompt_eval_cached_count", "eval_count"} {
		if !strings.Contains(logged, field) {
			t.Fatalf("expected structured log to contain %s, log=%s", field, logged)
		}
	}
}

func TestVRAMMutualExclusionAndBidirectionalUnloadWithComfyUI(t *testing.T) {
	var (
		mu          sync.Mutex
		events      []string
		inFlightGPU atomic.Int32
		maxParallel atomic.Int32
	)
	recordOverlap := func(enter bool) {
		if enter {
			cur := inFlightGPU.Add(1)
			for {
				prev := maxParallel.Load()
				if cur <= prev || maxParallel.CompareAndSwap(prev, cur) {
					break
				}
			}
		} else {
			inFlightGPU.Add(-1)
		}
	}

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		if msgs, ok := body["messages"].([]any); ok && len(msgs) == 0 {
			mu.Lock()
			events = append(events, "ollama_unload_keep_alive_0")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"model":"qwen3:14b","done":true}`))
			return
		}
		recordOverlap(true)
		defer recordOverlap(false)
		time.Sleep(35 * time.Millisecond)
		mu.Lock()
		events = append(events, "ollama_complete")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":"ok"},"done":true}`))
	}))
	defer ollamaSrv.Close()

	comfySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/prompt":
			recordOverlap(true)
			mu.Lock()
			events = append(events, "comfy_prompt")
			mu.Unlock()
			_, _ = w.Write([]byte(`{"prompt_id":"p-1"}`))
		case "/history/p-1":
			time.Sleep(35 * time.Millisecond)
			_, _ = w.Write([]byte(`{"p-1":{"status":{"status_str":"success","completed":true},"outputs":{"3780610945182053":{"images":[{"filename":"a.png","subfolder":"","type":"output"}]}}}}`))
		case "/view":
			recordOverlap(false)
			_, _ = w.Write([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00})
		case "/free":
			mu.Lock()
			events = append(events, "comfy_free")
			mu.Unlock()
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer comfySrv.Close()

	lockStore := repository.NewMemoryCacheAndBroker()
	ollama := NewOllamaProvider(ollamaSrv.URL, "qwen3:14b", 30*time.Second, nil)
	ollama.SetVRAMLock(lockStore, 60*time.Second, 10*time.Second)

	comfy := NewComfyUIGenerator(comfySrv.URL, "worker", 10*time.Second, 5*time.Millisecond, 0, nil)
	comfy.SetVRAMLock(lockStore, 60*time.Second)
	comfy.SetOllamaUnloader(ollama)

	var wg sync.WaitGroup
	wg.Add(2)
	var err1, err2 error
	go func() {
		defer wg.Done()
		_, err1 = ollama.Complete(context.Background(), "sys", "usr")
	}()
	go func() {
		defer wg.Done()
		_, err2 = comfy.GenerateAvatar(context.Background(), AvatarGenerateRequest{NPCID: "npc-1", Prompt: "knight"})
	}()
	wg.Wait()

	if err1 != nil {
		t.Fatalf("ollama error: %v", err1)
	}
	if err2 != nil {
		t.Fatalf("comfy error: %v", err2)
	}
	if maxParallel.Load() != 1 {
		t.Fatalf("expected strict concurrency=1 on GPU, observed maxParallel=%d", maxParallel.Load())
	}

	mu.Lock()
	defer mu.Unlock()
	joined := strings.Join(events, ",")
	if !strings.Contains(joined, "ollama_unload_keep_alive_0,comfy_prompt,comfy_free") {
		t.Fatalf("expected ollama unload -> comfy prompt -> comfy /free sequence, got %q", joined)
	}
}

func TestFallbackChainGroqToOpenRouterToOllama(t *testing.T) {
	groqSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer groqSrv.Close()

	openRouterSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
	}))
	defer openRouterSrv.Close()

	ollamaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"model":"qwen3:14b","message":{"role":"assistant","content":"Local fallback reply."},"done":true,"total_duration":5000000,"eval_count":4}` + "\n"))
	}))
	defer ollamaSrv.Close()

	router := NewFallbackStreamer([]NamedStreamer{
		{Name: "groq", Model: "llama-3.3-70b", Streamer: NewOpenAICompatibleStreamer(groqSrv.URL, "k1", "llama-3.3-70b")},
		{Name: "openrouter", Model: "free-model", Streamer: NewOpenAICompatibleStreamer(openRouterSrv.URL, "k2", "free-model")},
		{Name: "ollama", Model: "qwen3:14b", Streamer: NewOllamaProvider(ollamaSrv.URL, "qwen3:14b", 30*time.Second, nil)},
	}, 5*time.Minute, nil)

	meta := &LLMCallMeta{}
	ctx := WithLLMCallMeta(context.Background(), meta)
	room := domain.RoomContext{RoomID: "tavern-1"}
	turn := TurnSpec{SenderType: domain.SenderNarrator, SenderID: "narrator", SenderName: "旁白"}

	out, err := router.StreamTurn(ctx, room, nil, turn, "chat", func(string) error { return nil })
	if err != nil {
		t.Fatalf("expected failover to Ollama to succeed, got err=%v", err)
	}
	if out != "Local fallback reply." {
		t.Fatalf("unexpected output: %q", out)
	}
	if meta.Provider != "ollama" || meta.Model != "qwen3:14b" || !meta.FallbackUsed {
		t.Fatalf("expected meta to reflect ollama fallback, got %+v", meta)
	}
	snap := router.StatusSnapshot()
	if snap.ActiveProvider != "ollama" || !snap.FallbackActive {
		t.Fatalf("expected StatusSnapshot active=ollama fallback=true, got %+v", snap)
	}
}
