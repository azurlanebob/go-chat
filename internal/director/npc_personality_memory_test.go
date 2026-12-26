package director_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestRollNPCPersonalityDistributionOutliersAndSurfacePersona(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	farmerBase := wp.OccupationBaselines["farmer"]

	totalDims := 0
	outlierDims := 0
	surfaceMasked := 0
	for i := int64(1); i <= 400; i++ {
		prof, anomalies := director.RollNPCPersonality(&wp, "農夫", i*97)
		if prof == nil {
			t.Fatalf("expected non-nil profile")
		}
		if len(anomalies) > 2 {
			t.Fatalf("expected at most 2 anomalies per NPC, got %d", len(anomalies))
		}
		totalDims += 6
		outlierDims += len(anomalies)

		for _, a := range anomalies {
			if a.Offset > -20 && a.Offset < 20 {
				t.Fatalf("expected outlier offset magnitude >= 20, got %+v", a)
			}
			if a.Value < 0 || a.Value > 100 {
				t.Fatalf("expected clamped value 0..100, got %d", a.Value)
			}
			if a.BaselineRange != farmerBase.Dimensions[a.Dimension] {
				t.Fatalf("unexpected baseline range for %s: %+v", a.Dimension, a)
			}
		}

		if prof.Directness < 40 {
			surfaceMasked++
			if strings.TrimSpace(prof.SurfacePersona) == "" {
				t.Fatalf("expected non-empty surface_persona when directness=%d < 40", prof.Directness)
			}
		}
	}

	// Expected ~15% outlier rate per dim (capped at 2 per NPC -> slightly under 15%, comfortably between 7% and 22%)
	ratio := float64(outlierDims) / float64(totalDims)
	if ratio < 0.07 || ratio > 0.22 {
		t.Fatalf("unexpected outlier ratio %.3f (%d/%d)", ratio, outlierDims, totalDims)
	}

	// Test merchant baseline which often has directness < 40
	var sawMerchantMask bool
	for i := int64(1); i <= 50; i++ {
		prof, _ := director.RollNPCPersonality(&wp, "merchant", i*13)
		if prof.Directness < 40 && prof.SurfacePersona != "" {
			sawMerchantMask = true
			break
		}
	}
	if !sawMerchantMask {
		t.Fatalf("expected merchant baseline to produce surface_persona when directness < 40")
	}

	// Verify backstory cap <= 50 words
	longStory := strings.Repeat("word ", 70)
	capped := director.CapBackstoryLength(longStory, 50)
	if len(strings.Fields(capped)) != 50 {
		t.Fatalf("expected backstory capped at 50 words, got %d", len(strings.Fields(capped)))
	}
}

type mockBob16LLM struct {
	mu              sync.Mutex
	streamPrompts   []string
	completePrompts []string
}

func (m *mockBob16LLM) StreamTurn(_ context.Context, room domain.RoomContext, history []domain.Message, turn director.TurnSpec, triggerReason string, onChunk func(string) error) (string, error) {
	wp := domain.DefaultMedievalWorldPack()
	sys := director.BuildSystemPromptWithWorld(room, turn, triggerReason, &wp)
	m.mu.Lock()
	m.streamPrompts = append(m.streamPrompts, fmt.Sprintf("SYS:\n%s\nHIST_LEN=%d", sys, len(history)))
	m.mu.Unlock()
	reply := "Easy now, traveler—let me pour you some warm tea."
	_ = onChunk(reply)
	return reply, nil
}

func (m *mockBob16LLM) Complete(_ context.Context, sysPrompt, userPrompt string) (string, error) {
	m.mu.Lock()
	m.completePrompts = append(m.completePrompts, sysPrompt+"\n---\n"+userPrompt)
	m.mu.Unlock()

	switch {
	case strings.Contains(sysPrompt, "backstory anchor generator"):
		return `{"anomalies":[{"dimension":"suspicion","backstory_en":"Three years ago a fake tax collector swindled his entire harvest."}]}`, nil
	case strings.Contains(sysPrompt, "mind & relationship tracker"):
		return `{"internal_thought":"He seems trustworthy enough, though I will watch his coin purse.","affinity_delta":45,"impression_tags":["generous","polite"],"acquaintance_status":"acquainted"}`, nil
	case strings.Contains(sysPrompt, "short-term memory compressor"):
		return "The traveler arrived at the tavern, shared news from the northern road, and promised to help inspect the cellar.", nil
	case strings.Contains(sysPrompt, "場景導演"):
		return `{"is_transition":true,"reason":"抵達新農場","location":"新農場","weather":"微風","time_of_day":"","atmosphere":"開闊","engaged_npc_names":["老農夫・漢斯"],"responding_npc_names":["老農夫・漢斯"],"spawned_npcs":[{"name":"老農夫・漢斯","race":"人類","rpg_class":"農夫","appearance_summary":"滿臉風霜的老農夫","persona_prompt":"在田邊勞作的老農夫","speaking_style":"謹慎保留","life_goal":"守護今年的收成"}]}`, nil
	default:
		return `{"skip":true}`, nil
	}
}

func TestOneOnOneSettlementAffinityClampThoughtWindowAndIsolation(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	mem := repository.NewMemoryCacheAndBroker()
	llm := &mockBob16LLM{}
	d := director.NewSceneDirector(repo, mem, mem, llm, 3, nil)
	d.SetCompleter(llm)

	ctx := context.Background()
	st := domain.StarTime{Year: 1100, Month: 2, Day: 1, Hour: 10, Minute: 0}
	charA := "01JCHAR000000000000000000A"
	charB := "01JCHAR000000000000000000B"
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charA, WorldID: domain.DefaultWorldID, Name: "無名旅人",
		CurrentStarTime: &st, CurrentStarTimestamp: st.ToTimestamp(),
	})
	_ = repo.SaveCharacterVisibility(ctx, domain.PlayerCharacterContext{
		ID: charB, WorldID: domain.DefaultWorldID, Name: "無名旅人",
		CurrentStarTime: &st, CurrentStarTimestamp: st.ToTimestamp(),
	})

	// Run 5 rounds (10 messages > default window 8) with Character A talking to npc-innkeeper
	for i := 0; i < 5; i++ {
		msgs, err := d.HandleUserMessageWithCharacter(ctx, "tavern-1", "u1", "無名旅人", charA, nil, fmt.Sprintf("老闆娘，這是第 %d 枚銀幣的茶錢。", i+1))
		if err != nil {
			t.Fatalf("round %d failed: %v", i+1, err)
		}
		if len(msgs) == 0 {
			t.Fatalf("expected reply in round %d", i+1)
		}
		d.WaitBackgroundTasks()
	}

	// Verify affinity delta (+45 requested -> clamped +20 per turn * 5 turns = 100) and 1-3 thought window
	relA, err := repo.GetRelationship(ctx, domain.DefaultWorldID, "npc-innkeeper", charA)
	if err != nil || relA == nil {
		t.Fatalf("expected relationship for charA, got rel=%+v err=%v", relA, err)
	}
	if relA.Affinity != 100 {
		t.Fatalf("expected 5 turns of clamped +20 delta = 100 affinity, got %d", relA.Affinity)
	}
	if len(relA.RecentThoughts) != 3 {
		t.Fatalf("expected recent_thoughts window capped at 3 rounds, got %d: %+v", len(relA.RecentThoughts), relA.RecentThoughts)
	}
	if relA.AcquaintanceStatus != domain.AcquaintanceTrusted && relA.AcquaintanceStatus != domain.AcquaintanceAcquainted {
		t.Fatalf("unexpected acquaintance status: %q", relA.AcquaintanceStatus)
	}

	// Character B must remain completely isolated (no relationship, no charA thoughts in prompt!)
	relB, _ := repo.GetRelationship(ctx, domain.DefaultWorldID, "npc-innkeeper", charB)
	if relB != nil {
		t.Fatalf("expected no relationship for isolated charB, got %+v", relB)
	}
	llm.mu.Lock()
	beforeLen := len(llm.streamPrompts)
	llm.mu.Unlock()

	if _, err := d.HandleUserMessageWithCharacter(ctx, "tavern-1", "u2", "無名旅人", charB, nil, "老闆娘，請問一杯水多少錢？"); err != nil {
		t.Fatalf("charB round failed: %v", err)
	}
	d.WaitBackgroundTasks()

	llm.mu.Lock()
	charBPrompt := llm.streamPrompts[beforeLen]
	llm.mu.Unlock()
	if strings.Contains(charBPrompt, "watch his coin purse") {
		t.Fatalf("charA's internal_thought leaked into charB's prompt!")
	}

	// Verify memory summary compression after 4 rounds (> 8 messages total -> summary populated & window <= 8)
	memA, err := repo.GetMemorySummary(ctx, domain.DefaultWorldID, "npc-innkeeper", charA)
	if err != nil || memA == nil {
		t.Fatalf("expected memory summary for charA, got mem=%+v err=%v", memA, err)
	}
	if len(memA.RecentEvents) != 8 {
		t.Fatalf("expected recent_events trimmed to default window 8, got %d", len(memA.RecentEvents))
	}
	if strings.TrimSpace(memA.Summary) == "" || memA.SummarizedUpToMessageID == "" {
		t.Fatalf("expected compressed summary and summarized_up_to_message_id, got %+v", memA)
	}
}

func TestViewerSanitizationInsightCheckerAndWorldKnowledgeQuery(t *testing.T) {
	npc := domain.NPC{
		ID:              "npc-secret-1",
		Name:            "微笑商販",
		Race:            "人類",
		RPGClass:        "盜賊公會眼線",
		PersonaPrompt:   "暗中替公會打聽消息",
		OutwardDemeanor: "總是雙手籠袖、微笑打量過客行囊",
		InnerMotivation: "尋找攜帶王室密信的北境旅人",
		LifeGoal:        "掌控港口情報網",
		ShortTermGoal:  "查明旅人的來歷",
		SurfacePersona: "笑面虎",
		Anomalies: []domain.NPCAnomaly{
			{Dimension: "directness", Direction: "low", Offset: -25, Value: 15, BackstoryEN: "Trained in court intrigue."},
		},
		PersonalityProfile: &domain.NPCPersonalityProfile{
			Courage: 45, Suspicion: 85, Proactivity: 70, Altruism: 30, Extroversion: 75, Directness: 15,
			SurfacePersona: "笑面虎",
		},
	}

	sanitized := domain.SanitizeNPCForViewer(npc, nil, 0)
	if sanitized.RPGClass != "" || sanitized.PersonaPrompt != "" || sanitized.OutwardDemeanor != "" ||
		sanitized.InnerMotivation != "" || sanitized.LifeGoal != "" ||
		sanitized.ShortTermGoal != "" || sanitized.SurfacePersona != "" ||
		len(sanitized.Anomalies) != 0 || sanitized.PersonalityProfile != nil {
		t.Fatalf("SanitizeNPCForViewer leaked internal attributes: %+v", sanitized)
	}

	rel := &domain.NPCPlayerRelationship{Affinity: -45, ImpressionTags: []string{"suspicious"}}
	locked := domain.BuildNPCInsightProjection(npc, rel, "char-1", domain.DefaultInsightUnlockChecker{})
	if locked.Unlocked || locked.SurfacePersona != "" || locked.Affinity != nil || len(locked.Anomalies) != 0 {
		t.Fatalf("expected locked Insight projection to hide all fields, got %+v", locked)
	}

	repo := repository.NewMemoryMessageRepository()
	ctx := context.Background()
	t1 := domain.StarTime{Year: 1100, Month: 1, Day: 1, Hour: 8, Minute: 0}.ToTimestamp()
	t2 := domain.StarTime{Year: 1100, Month: 5, Day: 1, Hour: 8, Minute: 0}.ToTimestamp()

	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID: "k-char-1", WorldID: domain.DefaultWorldID, NPCID: "npc-innkeeper", TargetCharID: "char-1",
		Visibility: domain.KnowledgeVisibilityCharacter, FactCategory: "identity", FactContent: "Char1 secret",
		SourceType: "self_disclosed", SourceActorName: "Char1", LearnedStarTimestamp: t1,
	})
	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID: "k-world-1", WorldID: domain.DefaultWorldID, NPCID: "npc-innkeeper", TargetCharID: "char-other",
		Visibility: domain.KnowledgeVisibilityWorld, FactCategory: "story", FactContent: "Public bridge collapsed",
		SourceType: "observed", SourceActorName: "Guard", LearnedStarTimestamp: t1,
	})
	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID: "k-world-future", WorldID: domain.DefaultWorldID, NPCID: "npc-innkeeper", TargetCharID: "char-other",
		Visibility: domain.KnowledgeVisibilityWorld, FactCategory: "story", FactContent: "Future dragon attack",
		SourceType: "observed", SourceActorName: "Guard", LearnedStarTimestamp: t2,
	})
	_ = repo.SaveNPCKnowledge(ctx, domain.NPCKnowledgeFact{
		ID: "k-other-world", WorldID: "world_starship", NPCID: "npc-innkeeper", TargetCharID: "char-1",
		Visibility: domain.KnowledgeVisibilityWorld, FactCategory: "story", FactContent: "Starship hull breach",
		SourceType: "observed", SourceActorName: "AI", LearnedStarTimestamp: t1,
	})

	facts, err := repo.ListNPCKnowledgeInWorld(ctx, domain.DefaultWorldID, "npc-innkeeper", "char-1", t1)
	if err != nil {
		t.Fatalf("ListNPCKnowledgeInWorld failed: %v", err)
	}
	if len(facts) != 2 {
		t.Fatalf("expected 2 facts (char-1 personal + current-time world fact), got %d: %+v", len(facts), facts)
	}
}

func TestCompressMemoryEventsDeterministicAndWindowClamped(t *testing.T) {
	npc := domain.NPC{ID: "npc-innkeeper", Name: "老闆娘・艾琳"}
	mem := &domain.NPCMemorySummary{
		ID:                "mem-1",
		WorldID:           domain.DefaultWorldID,
		NPCID:             npc.ID,
		TargetCharacterID: "char-1",
		RecentWindowSize:  5,
	}
	var events []domain.NPCMemoryEvent
	for i := 1; i <= 9; i++ {
		events = append(events, domain.NPCMemoryEvent{
			MessageID:     fmt.Sprintf("01JMSG%03d", i),
			SenderType:    "user",
			SenderName:    "無名旅人",
			Content:       fmt.Sprintf("Event number %d", i),
			StarTimestamp: int64(570241100 + i),
		})
	}

	updated, changed := director.CompressMemoryEvents(context.Background(), nil, npc, mem, events, nil)
	if !changed {
		t.Fatalf("expected CompressMemoryEvents to mark changed")
	}
	if len(updated.RecentEvents) != 5 {
		t.Fatalf("expected 5 recent events retained, got %d", len(updated.RecentEvents))
	}
	if updated.RecentEvents[0].MessageID != "01JMSG005" {
		t.Fatalf("expected oldest kept event 01JMSG005, got %s", updated.RecentEvents[0].MessageID)
	}
	if updated.SummarizedUpToMessageID != "01JMSG004" {
		t.Fatalf("expected summarized_up_to_message_id 01JMSG004, got %s", updated.SummarizedUpToMessageID)
	}
	if !strings.Contains(updated.Summary, "Event number 1") || !strings.Contains(updated.Summary, "Event number 4") {
		t.Fatalf("expected overflow events compressed into summary, got %q", updated.Summary)
	}
}

type customInsightChecker struct{}

func (customInsightChecker) CanRevealNPCInsights(charID, npcID string) bool {
	return charID == "char-sage" && npcID == "npc-merchant"
}

func TestParseAndApplyAnomalyBackstoriesAndInsightUnlock(t *testing.T) {
	wp := domain.DefaultMedievalWorldPack()
	npc := domain.NPC{
		ID:           "npc-merchant",
		Name:         "笑面商販",
		RPGClass:     "商人",
		HomeLocation: "港邊酒館",
		Anomalies: []domain.NPCAnomaly{
			{Dimension: "suspicion", Direction: "high", Offset: 22, BaselineRange: [2]int{55, 85}, Value: 98},
		},
		SurfacePersona: "笑面虎",
		ShortTermGoal:  "查清北方貨物延誤的原因",
	}

	raw := "```json\n{\"anomalies\":[{\"dimension\":\"suspicion\",\"backstory_en\":\"Three years ago a fake tax collector swindled his entire harvest.\"}]}\n```"
	if !director.ParseAndApplyAnomalyBackstories(&npc, raw, &wp) {
		t.Fatalf("expected ParseAndApplyAnomalyBackstories to succeed")
	}
	if npc.Anomalies[0].BackstoryEN != "Three years ago a fake tax collector swindled his entire harvest." {
		t.Fatalf("unexpected backstory: %q", npc.Anomalies[0].BackstoryEN)
	}

	// Verify out-of-world forbidden words in LLM backstory are rejected
	badRaw := `{"anomalies":[{"dimension":"suspicion","backstory_en":"A cyborg hacker stole his smartphone."}]}`
	if director.ParseAndApplyAnomalyBackstories(&npc, badRaw, &wp) {
		t.Fatalf("expected out-of-world forbidden concept backstory to be rejected")
	}

	// Verify custom InsightUnlockChecker reveals only for authorized character+NPC pair
	rel := &domain.NPCPlayerRelationship{Affinity: 12, ImpressionTags: []string{"cautious"}}
	locked := domain.BuildNPCInsightProjection(npc, rel, "char-novice", customInsightChecker{})
	if locked.Unlocked || locked.SurfacePersona != "" || locked.Affinity != nil {
		t.Fatalf("expected unauthorized character to remain locked, got %+v", locked)
	}
	unlocked := domain.BuildNPCInsightProjection(npc, rel, "char-sage", customInsightChecker{})
	if !unlocked.Unlocked || unlocked.SurfacePersona != "笑面虎" || unlocked.Affinity == nil || *unlocked.Affinity != 12 {
		t.Fatalf("expected authorized character to unlock insight projection, got %+v", unlocked)
	}
}

