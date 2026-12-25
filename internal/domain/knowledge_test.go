package domain_test

import (
	"fmt"
	"testing"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func TestSelectTieredNPCKnowledgeRetainsCoreAnchorsAndCapsRecentFacts(t *testing.T) {
	var facts []domain.NPCKnowledgeFact
	// Simulate 57 total records: 50 recent story records + 5 duplicate identity records + 2 suspicion records
	for i := 50; i >= 1; i-- {
		facts = append(facts, domain.NPCKnowledgeFact{
			ID:           fmt.Sprintf("story-%d", i),
			FactCategory: "story",
			FactContent:  fmt.Sprintf("Seen drinking at table %d", i),
		})
	}
	facts = append(facts,
		domain.NPCKnowledgeFact{
			ID:           "susp-1",
			FactCategory: "suspicion",
			FactContent:  "Claims to be a paladin despite cursed aura",
			IsSuspected:  true,
		},
		domain.NPCKnowledgeFact{
			ID:           "susp-dup",
			FactCategory: "suspicion",
			FactContent:  " Claims to be a paladin despite cursed aura ",
			IsSuspected:  true,
		},
	)
	for i := 1; i <= 5; i++ {
		facts = append(facts, domain.NPCKnowledgeFact{
			ID:           fmt.Sprintf("id-dup-%d", i),
			FactCategory: "identity",
			FactContent:  "自稱名為「亞瑟」",
		})
	}

	selected := domain.SelectTieredNPCKnowledge(facts, 10, 8)
	if len(selected) != 10 {
		t.Fatalf("expected 10 deduplicated tiered facts (1 identity + 1 suspicion + 8 recent story), got %d: %+v", len(selected), selected)
	}
	if selected[0].FactCategory != "identity" || selected[0].FactContent != "自稱名為「亞瑟」" {
		t.Fatalf("expected core identity anchor first, got %+v", selected[0])
	}
	if selected[1].FactCategory != "suspicion" {
		t.Fatalf("expected core suspicion anchor second, got %+v", selected[1])
	}
	if selected[2].ID != "story-50" || selected[9].ID != "story-43" {
		t.Fatalf("expected newest 8 story facts (story-50..story-43), got %q..%q", selected[2].ID, selected[9].ID)
	}
}
