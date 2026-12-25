package director_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func TestShouldSkipExtraction(t *testing.T) {
	skipCases := []string{
		"",
		"   ",
		"早安！",
		"你好",
		"嗯嗯",
		"走吧",
		"一群人出發了！",
		"大家一起走吧",
	}
	for _, msg := range skipCases {
		if !director.ShouldSkipExtraction(msg) {
			t.Errorf("expected ShouldSkipExtraction(%q) = true", msg)
		}
	}

	keepCases := []string{
		"我是聖騎士",
		"我叫亞瑟",
		"我有一把符文劍",
		"對，以前在修道院學過聖光",
		"我把符文劍送給雷恩了",
	}
	for _, msg := range keepCases {
		if director.ShouldSkipExtraction(msg) {
			t.Errorf("expected ShouldSkipExtraction(%q) = false", msg)
		}
	}
}

func TestCardEntryUnmarshalBackwardCompatibility(t *testing.T) {
	raw := `{"race":"人類","visible_equipment":["舊鐵劍",{"value":"符文劍","status":"suspected","recorded_at":"2026-12-16T12:00:00Z","note":"來歷不明"}]}`
	var vis domain.VisibilityProfile
	if err := json.Unmarshal([]byte(raw), &vis); err != nil {
		t.Fatalf("unmarshal failed: %v", err)
	}
	if len(vis.VisibleEquipment) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(vis.VisibleEquipment))
	}
	if vis.VisibleEquipment[0].Value != "舊鐵劍" || vis.VisibleEquipment[0].Status != domain.CardStatusConfirmed {
		t.Fatalf("unexpected legacy entry: %+v", vis.VisibleEquipment[0])
	}
	if vis.VisibleEquipment[1].Value != "符文劍" || vis.VisibleEquipment[1].Status != domain.CardStatusSuspected {
		t.Fatalf("unexpected structured entry: %+v", vis.VisibleEquipment[1])
	}
}

func TestApplyExtractionDeltaAppendOnlyTimestampsSuspectedAndPersonality(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館"},
		NPCs: []domain.NPC{
			{
				ID:   "npc-knight",
				Name: "流浪劍士・雷恩",
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: 85,
					Directness:     75,
				},
			},
			{
				ID:   "npc-child",
				Name: "酒館小女孩・莉莉",
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: 10,
					Directness:     95,
				},
			},
		},
	}

	char := &domain.PlayerCharacterContext{
		ID:   "01JCHAR0000000000000000001",
		Name: "無名旅人",
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "人類",
			AppearanceNotes: "一般長相",
		},
		IdentityCard: domain.IdentityCard{
			Origins: domain.CardEntryList{{Value: "旅人", Status: domain.CardStatusConfirmed, RecordedAt: "2026-12-16T10:00:00Z"}},
			Titles:  domain.CardEntryList{{Value: "劍士", Status: domain.CardStatusConfirmed, RecordedAt: "2026-12-16T10:05:00Z"}},
		},
	}

	// Step 1: Claim first name, gain Rune Sword, and advance from 劍士 to 聖騎士
	delta1 := &director.ExtractionDelta{
		ClaimedName: "亞瑟",
		Additions: []director.ExtractedAddition{
			{Target: "visible_equipment", Value: "符文劍", Status: "confirmed", Note: "拔出符文劍", FactCategory: "equipment"},
		},
		Transitions: []director.ExtractedTransition{
			{Section: "titles", OldValue: "劍士", NewValue: "聖騎士", Action: "replace", Note: "接受聖殿授勳"},
		},
	}

	updated1, changes1, facts1, ok1 := director.ApplyExtractionDelta(char, delta1, room, "user-1", "2026-12-16T12:00:00Z")
	if !ok1 || len(changes1) == 0 {
		t.Fatalf("expected changes in step 1")
	}
	if updated1.Name != "亞瑟" {
		t.Fatalf("expected name snapshot to update to 亞瑟, got %q", updated1.Name)
	}
	if len(updated1.IdentityCard.Names) != 1 || updated1.IdentityCard.Names[0].Status != domain.CardStatusConfirmed {
		t.Fatalf("unexpected names: %+v", updated1.IdentityCard.Names)
	}
	// Old title 劍士 must NOT be deleted — must remain as historical alongside new 聖騎士
	if len(updated1.IdentityCard.Titles) != 2 ||
		updated1.IdentityCard.Titles[0].Value != "劍士" || updated1.IdentityCard.Titles[0].Status != domain.CardStatusHistorical ||
		updated1.IdentityCard.Titles[1].Value != "聖騎士" || updated1.IdentityCard.Titles[1].Status != domain.CardStatusConfirmed {
		t.Fatalf("expected append-only title transition, got %+v", updated1.IdentityCard.Titles)
	}
	if len(facts1) == 0 {
		t.Fatalf("expected NPC facts in step 1")
	}

	// Step 2: Claim conflicting second name "雷歐" + dark suspicion
	delta2 := &director.ExtractionDelta{
		ClaimedName: "雷歐",
		Suspicions: []director.ExtractedSuspicion{
			{FactContent: "外觀陰暗卻自稱聖騎士", CardTarget: "titles", CardValue: "聖騎士", Note: "外觀反差"},
		},
	}

	updated2, _, facts2, ok2 := director.ApplyExtractionDelta(updated1, delta2, room, "user-1", "2026-12-16T12:10:00Z")
	if !ok2 {
		t.Fatalf("expected changes in step 2")
	}
	// Both names kept and marked suspected
	if len(updated2.IdentityCard.Names) != 2 ||
		updated2.IdentityCard.Names[0].Status != domain.CardStatusSuspected ||
		updated2.IdentityCard.Names[1].Status != domain.CardStatusSuspected {
		t.Fatalf("expected both conflicting names preserved as suspected, got %+v", updated2.IdentityCard.Names)
	}
	// Title 聖騎士 marked suspected
	if updated2.IdentityCard.Titles[1].Status != domain.CardStatusSuspected {
		t.Fatalf("expected 聖騎士 marked suspected, got %+v", updated2.IdentityCard.Titles[1])
	}

	// Verify high-suspicion knight got suspicion records, while low-suspicion child (10) did NOT
	var knightSuspicions, childSuspicions int
	for _, f := range facts2 {
		if f.FactCategory == "suspicion" {
			if f.NPCID == "npc-knight" {
				knightSuspicions++
			}
			if f.NPCID == "npc-child" {
				childSuspicions++
			}
		}
	}
	if knightSuspicions == 0 || childSuspicions != 0 {
		t.Fatalf("expected knight suspicions > 0 and child suspicions == 0, got knight=%d child=%d", knightSuspicions, childSuspicions)
	}
	_ = context.Background()
}

func TestApplyExtractionDeltaDeduplicatesAndRetainsTieredPromptContext(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館"},
		NPCs: []domain.NPC{
			{ID: "npc-knight", Name: "流浪劍士・雷恩", IsActive: true},
			{ID: "npc-newcomer", Name: "旅人學徒・米洛", IsActive: true},
		},
	}
	char := &domain.PlayerCharacterContext{
		ID:   "01JCHAR0000000000000000009",
		Name: "亞瑟",
		IdentityCard: domain.IdentityCard{
			Names: domain.CardEntryList{{Value: "亞瑟", Status: domain.CardStatusConfirmed}},
		},
	}

	// npc-knight already heard 亞瑟 via self-disclosure AND has 8 newer story facts (> old 6-item limit)
	knightKnowledge := []domain.NPCKnowledgeFact{}
	for i := 8; i >= 1; i-- {
		knightKnowledge = append(knightKnowledge, domain.NPCKnowledgeFact{
			ID:           fmt.Sprintf("k-story-%d", i),
			WorldID:      domain.DefaultWorldID,
			NPCID:        "npc-knight",
			TargetCharID: char.ID,
			FactCategory: "story",
			FactContent:  fmt.Sprintf("目擊現場事件 #%d", i),
			SourceType:   "observed",
		})
	}
	knightKnowledge = append(knightKnowledge, domain.NPCKnowledgeFact{
		ID:           "k-id-1",
		WorldID:      domain.DefaultWorldID,
		NPCID:        "npc-knight",
		TargetCharID: char.ID,
		FactCategory: "identity",
		FactContent:  "自報姓名為「亞瑟」",
		SourceType:   "self_disclosed",
	})
	inRoomKnowledge := map[string][]domain.NPCKnowledgeFact{
		"npc-knight":   knightKnowledge,
		"npc-newcomer": nil,
	}

	_, userPrompt := director.BuildExtractionPromptsWithWorld(char, room, nil, "叫我亞瑟就好", inRoomKnowledge, nil)
	if !strings.Contains(userPrompt, "自報姓名為「亞瑟」") {
		t.Fatalf("expected tiered extraction prompt to retain core identity fact beyond 6-item limit, got:\n%s", userPrompt)
	}

	delta := &director.ExtractionDelta{ClaimedName: "亞瑟"}
	_, _, addedFacts, hasChanges := director.ApplyExtractionDeltaWithKnowledge(char, delta, room, "user-1", "2026-12-25T00:00:00Z", nil, inRoomKnowledge)
	if !hasChanges || len(addedFacts) != 1 || addedFacts[0].NPCID != "npc-newcomer" {
		t.Fatalf("expected only uninformed npc-newcomer to receive claimed name fact, got hasChanges=%v facts=%+v", hasChanges, addedFacts)
	}
}

func TestMemoryRepoSaveNPCKnowledgeDeduplicatesSpamPreservingSources(t *testing.T) {
	repo := repository.NewMemoryMessageRepository()
	ctx := context.Background()

	fact1 := domain.NPCKnowledgeFact{
		ID:           "f1",
		WorldID:      domain.DefaultWorldID,
		NPCID:        "npc-innkeeper",
		TargetCharID: "char-1",
		FactCategory: "identity",
		FactContent:  "自稱名為「亞瑟」",
		SourceType:   "self_disclosed",
	}
	factDup := fact1
	factDup.ID = "f2"
	factDup.FactContent = " 自稱名為「亞瑟」 "

	factGossip := fact1
	factGossip.ID = "f3"
	factGossip.SourceType = "npc_gossip"
	factGossip.SourceActorName = "雷恩"

	_ = repo.SaveNPCKnowledge(ctx, fact1)
	_ = repo.SaveNPCKnowledge(ctx, factDup)
	_ = repo.SaveNPCKnowledge(ctx, factGossip)

	got, err := repo.ListNPCKnowledgeInWorld(ctx, domain.DefaultWorldID, "npc-innkeeper", "char-1", 0)
	if err != nil {
		t.Fatalf("ListNPCKnowledgeInWorld failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected duplicate self_disclosed skipped and npc_gossip preserved (total 2), got %d: %+v", len(got), got)
	}
}

func TestApplyExtractionDeltaSplitsJoinedEquipmentAndFiltersBodyDescriptors(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "tavern-1",
		Scene:  domain.SceneSnapshot{Location: "港邊酒館"},
		NPCs: []domain.NPC{
			{
				ID:       "npc-innkeeper",
				Name:     "老闆娘・艾琳",
				IsActive: true,
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: 60,
				},
			},
		},
	}

	char := &domain.PlayerCharacterContext{
		ID:   "01JCHAR0000000000000000032",
		Name: "維亞",
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "人類",
			AppearanceNotes: "小麥色皮膚，身材勻稱",
			VisibleEquipment: domain.CardEntryList{
				{Value: "弓", Status: domain.CardStatusConfirmed},
			},
		},
	}

	delta := &director.ExtractionDelta{
		Additions: []director.ExtractedAddition{
			{Target: "visible_equipment", Value: "弓、灣刀、小腰包、坦露的胸膛", Status: "confirmed", FactCategory: "equipment"},
			{Target: "visible_equipment", Value: "龍鱗胸甲, 未著衣物", Status: "confirmed", FactCategory: "equipment"},
		},
		Suspicions: []director.ExtractedSuspicion{
			{FactContent: "衣著反常引人注目", CardTarget: "visible_equipment", CardValue: "坦露的胸膛", Note: "暴露外觀"},
			{FactContent: "武器來歷可疑", CardTarget: "visible_equipment", CardValue: "灣刀", Note: "來歷不明"},
		},
	}

	updated, changes, facts, ok := director.ApplyExtractionDeltaWithKnowledge(char, delta, room, "user-1", "2026-12-25T02:00:00Z", nil, nil)
	if !ok {
		t.Fatalf("expected changes")
	}

	// VisibleEquipment must contain split individual gear only, no joined strings, no duplicate 弓, no body descriptors
	gotEquip := make([]string, 0, len(updated.VisibilityProfile.VisibleEquipment))
	for _, e := range updated.VisibilityProfile.VisibleEquipment {
		gotEquip = append(gotEquip, e.Value+":"+e.Status)
	}
	wantEquip := []string{"弓:confirmed", "灣刀:suspected", "小腰包:confirmed", "龍鱗胸甲:confirmed"}
	if len(gotEquip) != len(wantEquip) {
		t.Fatalf("unexpected visible_equipment %v, want %v", gotEquip, wantEquip)
	}
	for i := range wantEquip {
		if gotEquip[i] != wantEquip[i] {
			t.Fatalf("visible_equipment[%d] = %q, want %q (all=%v)", i, gotEquip[i], wantEquip[i], gotEquip)
		}
	}

	// Body/nudity descriptors must reroute to appearance_notes instead of visible_equipment
	if !strings.Contains(updated.VisibilityProfile.AppearanceNotes, "坦露的胸膛") ||
		!strings.Contains(updated.VisibilityProfile.AppearanceNotes, "未著衣物") {
		t.Fatalf("expected body descriptors routed to appearance_notes, got %q", updated.VisibilityProfile.AppearanceNotes)
	}

	// Verify changes & suspicion facts still recorded properly
	if len(changes) == 0 || len(facts) == 0 {
		t.Fatalf("expected changes and NPC facts, got changes=%d facts=%d", len(changes), len(facts))
	}
}

func TestApplyExtractionDeltaPreventsSuspicionsAndOtherNPCIssuesFromPollutingCard(t *testing.T) {
	room := domain.RoomContext{
		RoomID: "forest-1",
		Scene:  domain.SceneSnapshot{Location: "森林深處"},
		NPCs: []domain.NPC{
			{
				ID:       "npc-hongya",
				Name:     "紅亞",
				IsActive: true,
				PersonalityProfile: &domain.NPCPersonalityProfile{
					SuspicionLevel: 70,
				},
			},
		},
	}

	char := &domain.PlayerCharacterContext{
		ID:   "01JCHAR0000000000000000038",
		Name: "維亞",
		VisibilityProfile: domain.VisibilityProfile{
			Race:            "人類",
			AppearanceNotes: "小麥色皮膚，身材勻稱",
			VisibleEquipment: domain.CardEntryList{
				{Value: "弓", Status: domain.CardStatusConfirmed},
			},
		},
		IdentityCard: domain.IdentityCard{
			Names:  domain.CardEntryList{{Value: "維亞", Status: domain.CardStatusConfirmed}},
			Titles: domain.CardEntryList{{Value: "森林部族族長之女", Status: domain.CardStatusConfirmed}},
		},
	}

	sysPrompt, _ := director.BuildExtractionPromptsWithWorld(char, room, nil, "樹下蜷縮著一名被強暴而沒有穿衣服的女孩", nil, nil)
	if !strings.Contains(sysPrompt, "主角 vs 他人嚴格隔離") || !strings.Contains(sysPrompt, "嚴禁藉 suspicions 憑空新增") {
		t.Fatalf("expected strict isolation & suspicion constraints in system prompt")
	}

	delta := &director.ExtractionDelta{
		ClaimedName: "支亞",
		Additions: []director.ExtractedAddition{
			{Target: "titles", Value: "支亞", Status: "confirmed", FactCategory: "identity"},
			{Target: "titles", Value: "維亞", Status: "confirmed", FactCategory: "identity"},
			{Target: "titles", Value: "被強暴而沒有穿衣服", Status: "suspected", FactCategory: "identity"},
			{Target: "titles", Value: "坦露的胸膛", Status: "suspected", FactCategory: "identity"},
			{Target: "origins", Value: "被強暴的女孩", Status: "confirmed", FactCategory: "identity"},
			{Target: "skills", Value: "遭受毆打昏迷", Status: "confirmed", FactCategory: "identity"},
			{Target: "passives", Value: "遭受侵犯", Status: "confirmed", FactCategory: "identity"},
			{Target: "visible_equipment", Value: "被強暴而沒有穿衣服", Status: "confirmed", FactCategory: "equipment"},
			{Target: "items", Value: "弓、灣刀、小腰包", Status: "confirmed", FactCategory: "equipment"},
			{Target: "items", Value: "兩名女戰士護衛（紅亞 Hongya、拉哈 Rahah）", Status: "confirmed", FactCategory: "equipment"},
			{Target: "items", Value: "腰包內裝有基本物品，包含金錢，但未指定具體金額。", Status: "confirmed", FactCategory: "equipment"},
		},
		Suspicions: []director.ExtractedSuspicion{
			{FactContent: "現場出現未著衣物的受難女孩", CardTarget: "titles", CardValue: "被強暴而沒有穿衣服", Note: "不應新增"},
			{FactContent: "意外空目標", CardTarget: "", CardValue: "奇怪的隱式稱號", Note: "不應落入 default titles"},
			{FactContent: "外觀疑點", CardTarget: "appearance", CardValue: "衣衫不整", Note: "不應落入 default titles"},
		},
	}

	updated, _, facts, ok := director.ApplyExtractionDeltaWithKnowledge(char, delta, room, "user-1", "2026-12-25T16:00:00Z", nil, nil)
	if !ok {
		t.Fatalf("expected changes from valid split items and NPC suspicion facts")
	}

	// 1. Titles must remain clean: only existing "森林部族族長之女", and origins/skills/passives reject assault clauses
	if len(updated.IdentityCard.Titles) != 1 || updated.IdentityCard.Titles[0].Value != "森林部族族長之女" {
		t.Fatalf("expected titles to stay unpolluted, got %+v", updated.IdentityCard.Titles)
	}
	if len(updated.IdentityCard.Origins) != 0 || len(updated.IdentityCard.Skills) != 0 || len(updated.IdentityCard.Passives) != 0 {
		t.Fatalf("expected origins/skills/passives to reject assault clauses, got origins=%+v skills=%+v passives=%+v",
			updated.IdentityCard.Origins, updated.IdentityCard.Skills, updated.IdentityCard.Passives)
	}

	// 2. AppearanceNotes must not be polluted by assault/event clause
	if strings.Contains(updated.VisibilityProfile.AppearanceNotes, "強暴") {
		t.Fatalf("expected appearance_notes to reject assault narrative, got %q", updated.VisibilityProfile.AppearanceNotes)
	}

	// 3. Items must be split cleanly ("弓", "灣刀", "小腰包") with guards & descriptive sentences rejected
	gotItems := make([]string, 0, len(updated.IdentityCard.Items))
	for _, it := range updated.IdentityCard.Items {
		gotItems = append(gotItems, it.Value)
	}
	wantItems := []string{"弓", "灣刀", "小腰包"}
	if len(gotItems) != len(wantItems) {
		t.Fatalf("expected split items %v, got %v", wantItems, gotItems)
	}
	for i := range wantItems {
		if gotItems[i] != wantItems[i] {
			t.Fatalf("items[%d] = %q, want %q (all=%v)", i, gotItems[i], wantItems[i], gotItems)
		}
	}

	// 4. Skeptical NPC still receives suspicion observations without polluting character card
	var suspFacts int
	for _, f := range facts {
		if f.FactCategory == "suspicion" && f.NPCID == "npc-hongya" {
			suspFacts++
		}
	}
	if suspFacts == 0 {
		t.Fatalf("expected high-suspicion NPC to still receive suspicion observations")
	}
}
