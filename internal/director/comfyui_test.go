package director_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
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

func TestBuildLayeredVisualPromptsAndGearWordSanitization(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	dynamic := "female elf tavern bard with silver hair, camera, DSLR lens, holding a wooden lute"
	pos, neg := director.BuildLayeredVisualPromptsWithWorld(dynamic, "bad lighting", &wp)

	if !strings.HasPrefix(pos, director.SanitizeVisualPositivePrompt(wp.VisualPipeline.BasePositive)) {
		t.Fatalf("expected BASE_POSITIVE first in final_positive, got: %s", pos)
	}
	if !strings.Contains(pos, "female elf tavern bard with silver hair") || !strings.Contains(pos, "wooden lute") {
		t.Fatalf("expected dynamic subject preserved in final_positive, got: %s", pos)
	}
	for _, forbidden := range []string{"camera", "lens", "dslr"} {
		if strings.Contains(strings.ToLower(pos), forbidden) {
			t.Fatalf("expected equipment term %q stripped from positive prompt, got: %s", forbidden, pos)
		}
	}
	if !strings.HasPrefix(neg, wp.VisualPipeline.BaseNegative) || !strings.HasSuffix(neg, ", bad lighting") {
		t.Fatalf("expected BASE_NEGATIVE + extra_negative, got: %s", neg)
	}
	// Negative prompt intentionally retains equipment words to suppress cameras in outputs
	if !strings.Contains(strings.ToLower(neg), "camera") || !strings.Contains(strings.ToLower(neg), "dslr") {
		t.Fatalf("expected base_negative to keep equipment suppression words, got: %s", neg)
	}
}

func TestMedievalNPCAndSceneTagLookupAndDimensions(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()

	npcTags := director.LookupMedievalVisualTags("港邊酒館的吟遊詩人，銀髮披著斗篷", &wp)
	joinedNPC := strings.Join(npcTags, ", ")
	if !strings.Contains(joinedNPC, "bard") || !strings.Contains(joinedNPC, "silver hair") || !strings.Contains(joinedNPC, "cloak") {
		t.Fatalf("unexpected NPC visual tags: %v", npcTags)
	}

	scenePrompt := director.BuildSceneVisualPromptWithWorld(domain.SceneSnapshot{
		Location:  "港邊酒館",
		Weather:   "雨",
		TimeOfDay: "夜晚",
	}, &wp)
	if !strings.Contains(scenePrompt, "tavern") || !strings.Contains(scenePrompt, "wet cobblestones") || !strings.Contains(scenePrompt, "lantern") {
		t.Fatalf("expected medieval scene tags in prompt, got: %s", scenePrompt)
	}

	if w, h := director.ResolveVisualDimensions(director.VisualPresetAvatar, 0, 0); w != 1024 || h != 1024 {
		t.Fatalf("expected avatar 1024x1024, got %dx%d", w, h)
	}
	if w, h := director.ResolveVisualDimensions(director.VisualPresetPortrait, 0, 0); w != 832 || h != 1216 {
		t.Fatalf("expected portrait 832x1216, got %dx%d", w, h)
	}
	if w, h := director.ResolveVisualDimensions(director.VisualPresetScene, 0, 0); w != 1216 || h != 832 {
		t.Fatalf("expected scene 1216x832, got %dx%d", w, h)
	}
	if w, h := director.ResolveVisualDimensions("", 1000, 700); w%64 != 0 || h%64 != 0 {
		t.Fatalf("expected custom dimensions rounded to multiples of 64, got %dx%d", w, h)
	}
}

func TestBuildWorkflowPromptDeepCopyAndNodeInjection(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	req1 := director.AvatarGenerateRequest{
		NPCID:          "npc-innkeeper",
		Prompt:         "warm female tavern innkeeper, DSLR, camera",
		NegativePrompt: "blurry hands",
		Preset:         director.VisualPresetPortrait,
		Seed:           101101,
		VisualPipeline: &wp.VisualPipeline,
	}
	wf1, nodes1, err := director.BuildWorkflowPrompt(req1)
	if err != nil {
		t.Fatalf("BuildWorkflowPrompt 1 failed: %v", err)
	}

	req2 := director.AvatarGenerateRequest{
		NPCID:          "npc-knight",
		Prompt:         "stoic half-elf swordsman",
		Preset:         director.VisualPresetScene,
		Seed:           202202,
		VisualPipeline: &wp.VisualPipeline,
	}
	wf2, _, err := director.BuildWorkflowPrompt(req2)
	if err != nil {
		t.Fatalf("BuildWorkflowPrompt 2 failed: %v", err)
	}

	if nodes1.OutputNodeID != "3780610945182053" {
		t.Fatalf("expected output node 3780610945182053, got %s", nodes1.OutputNodeID)
	}
	// Verify template deep-copy isolation between requests
	pos1 := wf1["104064316569516"].(map[string]any)["inputs"].(map[string]any)["text"].(string)
	pos2 := wf2["104064316569516"].(map[string]any)["inputs"].(map[string]any)["text"].(string)
	if !strings.Contains(pos1, "innkeeper") || strings.Contains(pos2, "innkeeper") {
		t.Fatalf("workflow maps leaked state between calls: pos1=%q pos2=%q", pos1, pos2)
	}
	if strings.Contains(strings.ToLower(pos1), "dslr") || strings.Contains(strings.ToLower(pos1), "camera") {
		t.Fatalf("equipment words leaked into ComfyUI positive node: %q", pos1)
	}

	dim1 := wf1["2329191132348737"].(map[string]any)["inputs"].(map[string]any)
	dim2 := wf2["2329191132348737"].(map[string]any)["inputs"].(map[string]any)
	if dim1["width"] != 832 || dim1["height"] != 1216 {
		t.Fatalf("expected portrait 832x1216 on wf1, got %+v", dim1)
	}
	if dim2["width"] != 1216 || dim2["height"] != 832 {
		t.Fatalf("expected scene 1216x832 on wf2, got %+v", dim2)
	}

	seed1 := wf1["1251745347406346"].(map[string]any)["inputs"].(map[string]any)["seed"]
	if seed1 != int64(101101) {
		t.Fatalf("expected seed 101101, got %v", seed1)
	}
}

func TestComfyUIGeneratorSubmitPollViewFreeAndRetry(t *testing.T) {
	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x01}
	var (
		promptCalls  atomic.Int32
		historyCalls atomic.Int32
		viewCalls    atomic.Int32
		freeCalls    atomic.Int32
		gotClientID  string
		gotWidth     float64
		gotHeight    float64
		gotSeed      float64
		mu           sync.Mutex
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/prompt":
			n := promptCalls.Add(1)
			var body struct {
				ClientID string                    `json:"client_id"`
				Prompt   map[string]map[string]any `json:"prompt"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			gotClientID = body.ClientID
			dim := body.Prompt["2329191132348737"]["inputs"].(map[string]any)
			gotWidth = dim["width"].(float64)
			gotHeight = dim["height"].(float64)
			gotSeed = body.Prompt["1251745347406346"]["inputs"].(map[string]any)["seed"].(float64)
			mu.Unlock()

			if n == 1 {
				// Simulate 1 transient 502 error to test automatic retry
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("temporary comfyui reload"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"prompt_id": "job-abc-123"})

		case r.Method == http.MethodGet && r.URL.Path == "/history/job-abc-123":
			h := historyCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			if h == 1 {
				// Still running
				_, _ = w.Write([]byte(`{}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"job-abc-123": map[string]any{
					"status": map[string]any{"status_str": "success", "completed": true},
					"outputs": map[string]any{
						"3780610945182053": map[string]any{
							"images": []map[string]any{
								{"filename": "Taleweaving_00001_.png", "subfolder": "", "type": "output"},
							},
						},
					},
				},
			})

		case r.Method == http.MethodGet && r.URL.Path == "/view":
			viewCalls.Add(1)
			if r.URL.Query().Get("filename") != "Taleweaving_00001_.png" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)

		case r.Method == http.MethodPost && r.URL.Path == "/free":
			freeCalls.Add(1)
			w.WriteHeader(http.StatusOK)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	mem := repository.NewMemoryCacheAndBroker()
	gen := director.NewComfyUIGenerator(srv.URL, "taleweaving-worker", 10*time.Second, 10*time.Millisecond, 2, nil)
	gen.SetVRAMLock(mem, 30*time.Second)

	wp := domain.DefaultMedievalWorldPack()
	res, err := gen.GenerateAvatar(context.Background(), director.AvatarGenerateRequest{
		NPCID:          "npc-knight",
		Prompt:         "stoic half-elf swordsman, camera, lens",
		Preset:         director.VisualPresetAvatar,
		Seed:           202202,
		VisualPipeline: &wp.VisualPipeline,
	})
	if err != nil {
		t.Fatalf("GenerateAvatar failed: %v", err)
	}
	if res.ContentType != "image/png" || len(res.ImageBytes) != len(pngBytes) {
		t.Fatalf("unexpected image result: ct=%s len=%d", res.ContentType, len(res.ImageBytes))
	}
	if promptCalls.Load() != 2 || historyCalls.Load() < 2 || viewCalls.Load() != 1 || freeCalls.Load() != 1 {
		t.Fatalf("unexpected call counts: prompt=%d history=%d view=%d free=%d",
			promptCalls.Load(), historyCalls.Load(), viewCalls.Load(), freeCalls.Load())
	}
	if gotClientID != "taleweaving-worker" || gotWidth != 1024 || gotHeight != 1024 || gotSeed != 202202 {
		t.Fatalf("unexpected workflow parameters: client=%s w=%.0f h=%.0f seed=%.0f",
			gotClientID, gotWidth, gotHeight, gotSeed)
	}

	// Verify VRAM lock was released after completion
	rel, err := mem.AcquireVRAMLock(context.Background(), "next-ollama-call", time.Second)
	if err != nil {
		t.Fatalf("expected VRAM lock to be released after ComfyUI job, got err: %v", err)
	}
	_ = rel(context.Background())
}

func TestComfyUIFallbackToCloudflareWorkersAIRealisticStyle(t *testing.T) {
	// ComfyUI server always fails (simulating offline Win11 host)
	comfySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer comfySrv.Close()

	pngBytes := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x01, 0x02}
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	var workersPrompt string
	workersSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		workersPrompt, _ = body["prompt"].(string)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result":  map[string]string{"image": b64},
		})
	}))
	defer workersSrv.Close()

	comfyGen := director.NewComfyUIGenerator(comfySrv.URL, "taleweaving-worker", 2*time.Second, 10*time.Millisecond, 1, nil)
	workersGen := director.NewCloudflareWorkersAIGenerator("acct123", "tok_test", "@cf/black-forest-labs/flux-1-schnell")
	workersGen.SetBaseURLForTest(workersSrv.URL)

	fallbackGen := director.NewFallbackAvatarGenerator("comfyui", comfyGen, workersGen, nil)
	res, err := fallbackGen.GenerateAvatar(context.Background(), director.AvatarGenerateRequest{
		NPCID:  "npc-dyn-1",
		Prompt: "female elf tavern bard, camera",
		Seed:   777,
		Steps:  4,
	})
	if err != nil {
		t.Fatalf("expected Workers AI fallback to succeed, got err: %v", err)
	}
	if res.ContentType != "image/png" || len(res.ImageBytes) != len(pngBytes) {
		t.Fatalf("unexpected fallback image: ct=%s len=%d", res.ContentType, len(res.ImageBytes))
	}
	lower := strings.ToLower(workersPrompt)
	if !strings.Contains(lower, "realistic") || !strings.Contains(lower, "photo") {
		t.Fatalf("expected realistic photography framing in Workers AI fallback prompt, got: %q", workersPrompt)
	}
	if strings.Contains(lower, "oil") || strings.Contains(lower, "painterly") || strings.Contains(lower, "camera") {
		t.Fatalf("unexpected painterly or equipment term in Workers AI prompt: %q", workersPrompt)
	}
}
