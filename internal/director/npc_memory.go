package director

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func thoughtScopeKey(worldID, roomID, npcID, characterID string) string {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if characterID != "" {
		return worldID + "|" + npcID + "|" + characterID
	}
	return worldID + "|room:" + roomID + "|" + npcID
}

// recordInternalThought stores the latest 1–3 rounds of an NPC's private internal thought
// scoped by (world_id, npc_id, target_character_id) when characterID is present.
// Strictly backend-only: NEVER sent to WebSocket clients, sidebars, or storybooks.
func (d *SceneDirector) recordInternalThoughtScoped(
	ctx context.Context,
	worldID, roomID, npcID, characterID, thought string,
	affinityDelta int,
	impressionTags []string,
	acquaintanceStatus string,
	starTs int64,
) {
	t := strings.TrimSpace(thought)
	if npcID == "" {
		return
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	key := thoughtScopeKey(worldID, roomID, npcID, characterID)

	if t != "" {
		d.mu.Lock()
		if d.internalThoughts == nil {
			d.internalThoughts = make(map[string][]string)
		}
		d.internalThoughts[key] = domain.AppendRecentThought(d.internalThoughts[key], t)
		d.mu.Unlock()
	}

	if d.relRepo != nil && characterID != "" {
		updated, err := d.relRepo.UpdateRelationshipDelta(
			ctx, worldID, npcID, characterID,
			domain.ClampAffinityDelta(affinityDelta),
			impressionTags, t, acquaintanceStatus, starTs,
		)
		if err == nil && updated != nil && len(updated.RecentThoughts) > 0 {
			d.mu.Lock()
			if d.internalThoughts == nil {
				d.internalThoughts = make(map[string][]string)
			}
			d.internalThoughts[key] = append([]string(nil), updated.RecentThoughts...)
			d.mu.Unlock()
		}
	}
}

func (d *SceneDirector) recentInternalThoughtsScoped(ctx context.Context, worldID, roomID, npcID, characterID string) []string {
	if npcID == "" {
		return nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	key := thoughtScopeKey(worldID, roomID, npcID, characterID)

	d.mu.RLock()
	cached := d.internalThoughts[key]
	d.mu.RUnlock()
	if len(cached) > 0 {
		return append([]string(nil), cached...)
	}

	if d.relRepo != nil && characterID != "" {
		if rel, err := d.relRepo.GetRelationship(ctx, worldID, npcID, characterID); err == nil && rel != nil && len(rel.RecentThoughts) > 0 {
			d.mu.Lock()
			if d.internalThoughts == nil {
				d.internalThoughts = make(map[string][]string)
			}
			d.internalThoughts[key] = append([]string(nil), rel.RecentThoughts...)
			d.mu.Unlock()
			return append([]string(nil), rel.RecentThoughts...)
		}
	}
	return nil
}

func (d *SceneDirector) loadNPCRelationshipAndMemory(
	ctx context.Context,
	worldID, npcID, characterID string,
) (*domain.NPCPlayerRelationship, *domain.NPCMemorySummary) {
	if npcID == "" || characterID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var rel *domain.NPCPlayerRelationship
	if d.relRepo != nil {
		if loaded, err := d.relRepo.GetRelationship(ctx, worldID, npcID, characterID); err == nil {
			rel = loaded
		}
	}
	var mem *domain.NPCMemorySummary
	if d.memRepo != nil {
		if loaded, err := d.memRepo.GetMemorySummary(ctx, worldID, npcID, characterID); err == nil {
			mem = loaded
		}
	}
	return rel, mem
}

type turnSettlementPayload struct {
	InternalThought    string   `json:"internal_thought"`
	AffinityDelta      int      `json:"affinity_delta"`
	ImpressionTags     []string `json:"impression_tags"`
	AcquaintanceStatus string   `json:"acquaintance_status"`
}

func (d *SceneDirector) scheduleTurnSettlement(
	ctx context.Context,
	rc domain.RoomContext,
	turn TurnSpec,
	userContent string,
	npcReply string,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) {
	if speaker == nil || speaker.ID == "" || turn.SenderID == "" || turn.SenderType != domain.SenderNPC {
		return
	}
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	starTs := rc.Scene.StarTimestamp
	if speaker.CurrentStarTimestamp > 0 {
		starTs = speaker.CurrentStarTimestamp
	}

	// Deterministic baseline tracking even without LLM completer
	if d.completer == nil || d.allProvidersCooling() {
		d.recordInternalThoughtScoped(ctx, worldID, rc.RoomID, turn.SenderID, speaker.ID, "", 0, nil, "", starTs)
		return
	}

	bgCtx := context.WithoutCancel(ctx)
	packCopy := resolveWorldPackPtr(wp)
	npcCopy := turn.NPC
	charID := speaker.ID
	roomID := rc.RoomID

	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, d.effectiveLLMTimeout(12*time.Second))
		defer cancel()

		sysPrompt, userPrompt := buildTurnSettlementPrompts(npcCopy, userContent, npcReply, &packCopy)
		raw, err := d.completer.Complete(WithOllamaFormat(tCtx, "json"), sysPrompt, userPrompt)
		if err != nil {
			d.recordInternalThoughtScoped(tCtx, worldID, roomID, turn.SenderID, charID, "", 0, nil, "", starTs)
			return
		}
		parsed := parseTurnSettlement(raw)
		d.recordInternalThoughtScoped(
			tCtx, worldID, roomID, turn.SenderID, charID,
			parsed.InternalThought,
			parsed.AffinityDelta,
			parsed.ImpressionTags,
			parsed.AcquaintanceStatus,
			starTs,
		)
	}()
}

func buildTurnSettlementPrompts(npc *domain.NPC, userContent, npcReply string, wp *domain.WorldPack) (string, string) {
	worldName := "Taleweaving"
	if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
		worldName = wp.DisplayName
	}
	npcName := "NPC"
	surfaceMask := ""
	directness := 60
	if npc != nil {
		npcName = npc.Name
		surfaceMask = npc.SurfacePersona
		if npc.PersonalityProfile != nil {
			directness = npc.PersonalityProfile.Directness
			if surfaceMask == "" {
				surfaceMask = npc.PersonalityProfile.SurfacePersona
			}
		}
	}
	maskNote := ""
	if directness < 40 && surfaceMask != "" {
		maskNote = fmt.Sprintf(" Note: This NPC wears the outward mask %q (directness=%d); reveal their true private calculation in internal_thought.", surfaceMask, directness)
	}

	sysPrompt := fmt.Sprintf(`You are the backend-only NPC mind & relationship tracker for %s in %s.%s
Given the player's latest action/dialogue and the NPC's outward reply, output ONLY valid JSON:
{
  "internal_thought": "1 brief private English inner thought (never shown to players)",
  "affinity_delta": 0,
  "impression_tags": ["up to 2 concise English tags"],
  "acquaintance_status": "stranger|acquainted|familiar|trusted|hostile"
}
Rules:
- affinity_delta MUST be an integer in [-20, 20] (typically -5 to +5 for normal chat, larger only for major deeds/insults).
- Never leak hidden player facts the NPC hasn't learned.`, npcName, worldName, maskNote)

	userPrompt := fmt.Sprintf("Player: %s\nNPC (%s) outward reply: %s",
		truncateRunes(userContent, 300), npcName, truncateRunes(npcReply, 400))
	return sysPrompt, userPrompt
}

func parseTurnSettlement(raw string) turnSettlementPayload {
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return turnSettlementPayload{}
	}
	var out turnSettlementPayload
	if err := json.Unmarshal([]byte(cleaned), &out); err != nil {
		return turnSettlementPayload{}
	}
	out.InternalThought = strings.TrimSpace(out.InternalThought)
	out.AffinityDelta = domain.ClampAffinityDelta(out.AffinityDelta)
	switch strings.TrimSpace(out.AcquaintanceStatus) {
	case domain.AcquaintanceStranger, domain.AcquaintanceAcquainted, domain.AcquaintanceFamiliar, domain.AcquaintanceTrusted, domain.AcquaintanceHostile:
		out.AcquaintanceStatus = strings.TrimSpace(out.AcquaintanceStatus)
	default:
		out.AcquaintanceStatus = ""
	}
	return out
}

// scheduleMemoryCompression appends the round's messages to each participating NPC's
// (world_id, npc_id, target_character_id) short-term window (5-10 recent_events, default 8)
// and asynchronously compresses overflow events into summary.
func (d *SceneDirector) scheduleMemoryCompression(
	ctx context.Context,
	rc domain.RoomContext,
	roundMessages []domain.Message,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
) {
	if d.memRepo == nil || speaker == nil || speaker.ID == "" || len(roundMessages) == 0 {
		return
	}
	worldID := fallbackStr(rc.WorldID, domain.DefaultWorldID)
	charID := speaker.ID
	packCopy := resolveWorldPackPtr(wp)

	// Collect NPCs present or speaking in this round
	targetNPCs := make([]domain.NPC, 0, len(rc.NPCs))
	seenNPC := make(map[string]bool)
	for _, m := range roundMessages {
		if m.SenderType == domain.SenderNPC && m.SenderID != "" && !seenNPC[m.SenderID] {
			seenNPC[m.SenderID] = true
			for _, n := range rc.NPCs {
				if n.ID == m.SenderID {
					targetNPCs = append(targetNPCs, n)
					break
				}
			}
		}
	}
	if len(targetNPCs) == 0 {
		return
	}

	newEvents := make([]domain.NPCMemoryEvent, 0, len(roundMessages))
	for _, m := range roundMessages {
		text := strings.TrimSpace(m.EffectiveText())
		if text == "" {
			continue
		}
		name := m.SenderID
		if m.SenderType == domain.SenderUser {
			name = packCopy.ActorFallbackLabel()
		} else if m.SenderName != nil && *m.SenderName != "" {
			name = *m.SenderName
		}
		newEvents = append(newEvents, domain.NPCMemoryEvent{
			MessageID:     m.ID,
			SenderType:    string(m.SenderType),
			SenderName:    name,
			Content:       truncateRunes(text, 240),
			StarTimestamp: m.StarTimestamp,
		})
	}
	if len(newEvents) == 0 {
		return
	}

	bgCtx := context.WithoutCancel(ctx)
	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		tCtx, cancel := context.WithTimeout(bgCtx, d.effectiveLLMTimeout(15*time.Second))
		defer cancel()

		for _, npc := range targetNPCs {
			existing, err := d.memRepo.GetMemorySummary(tCtx, worldID, npc.ID, charID)
			if err != nil {
				continue
			}
			if existing == nil {
				existing = &domain.NPCMemorySummary{
					ID:                domain.NewULID(),
					WorldID:           worldID,
					NPCID:             npc.ID,
					TargetCharacterID: charID,
					RecentWindowSize:  domain.DefaultRecentEvents,
				}
			}
			updated, changed := CompressMemoryEvents(tCtx, d.completer, npc, existing, newEvents, &packCopy)
			if changed {
				_ = d.memRepo.SaveMemorySummary(tCtx, updated)
			}
		}
	}()
}

// CompressMemoryEvents appends newEvents to the sliding window (5-10, default 8)
// and compresses overflow events into Summary (using completer when available, or deterministic fallback).
func CompressMemoryEvents(
	ctx context.Context,
	completer LLMCompleter,
	npc domain.NPC,
	existing *domain.NPCMemorySummary,
	newEvents []domain.NPCMemoryEvent,
	wp *domain.WorldPack,
) (domain.NPCMemorySummary, bool) {
	if existing == nil {
		return domain.NPCMemorySummary{}, false
	}
	out := *existing
	windowSize := domain.NormalizeRecentWindowSize(out.RecentWindowSize)
	out.RecentWindowSize = windowSize

	seenIDs := make(map[string]bool, len(out.RecentEvents))
	merged := make([]domain.NPCMemoryEvent, 0, len(out.RecentEvents)+len(newEvents))
	for _, ev := range out.RecentEvents {
		if ev.MessageID != "" {
			seenIDs[ev.MessageID] = true
		}
		merged = append(merged, ev)
	}
	addedAny := false
	for _, ev := range newEvents {
		if ev.MessageID != "" && seenIDs[ev.MessageID] {
			continue
		}
		if ev.MessageID != "" {
			seenIDs[ev.MessageID] = true
		}
		merged = append(merged, ev)
		addedAny = true
	}
	if !addedAny {
		return out, false
	}

	if len(merged) <= windowSize {
		out.RecentEvents = merged
		return out, true
	}

	splitIdx := len(merged) - windowSize
	overflow := merged[:splitIdx]
	out.RecentEvents = append([]domain.NPCMemoryEvent(nil), merged[splitIdx:]...)

	lastOverflow := overflow[len(overflow)-1]
	if lastOverflow.MessageID != "" {
		out.SummarizedUpToMessageID = lastOverflow.MessageID
	}
	for _, ev := range overflow {
		if ev.StarTimestamp > out.SummarizedUpToStarTimestamp {
			out.SummarizedUpToStarTimestamp = ev.StarTimestamp
		}
	}

	out.Summary = summarizeOverflowEvents(ctx, completer, npc, out.Summary, overflow, wp)
	return out, true
}

func summarizeOverflowEvents(
	ctx context.Context,
	completer LLMCompleter,
	npc domain.NPC,
	priorSummary string,
	overflow []domain.NPCMemoryEvent,
	wp *domain.WorldPack,
) string {
	if completer != nil {
		var ub strings.Builder
		if strings.TrimSpace(priorSummary) != "" {
			ub.WriteString("Prior memory summary:\n" + strings.TrimSpace(priorSummary) + "\n\n")
		}
		ub.WriteString("Older events to compress into the summary:\n")
		for _, ev := range overflow {
			ub.WriteString(fmt.Sprintf("- [%s/%s]: %s\n", ev.SenderType, fallbackStr(ev.SenderName, ev.SenderType), ev.Content))
		}
		worldName := "Taleweaving"
		if wp != nil && strings.TrimSpace(wp.DisplayName) != "" {
			worldName = wp.DisplayName
		}
		sysPrompt := fmt.Sprintf(`You are the short-term memory compressor for NPC %q in %s.
Merge the prior memory summary and older events into a single concise Canonical English summary (<= 140 words).
Preserve key promises, conflicts, attitudes, and revealed facts. Output ONLY plain summary text (no JSON, no markdown).`, npc.Name, worldName)

		if raw, err := completer.Complete(ctx, sysPrompt, ub.String()); err == nil {
			cleaned := strings.TrimSpace(raw)
			if cleaned != "" && !strings.HasPrefix(cleaned, "{") {
				return CapBackstoryLength(cleaned, 140)
			}
		}
	}

	// Deterministic fallback compression (never blocks or drops context)
	var parts []string
	if strings.TrimSpace(priorSummary) != "" {
		parts = append(parts, strings.TrimSpace(priorSummary))
	}
	for _, ev := range overflow {
		parts = append(parts, fmt.Sprintf("%s: %s", fallbackStr(ev.SenderName, ev.SenderType), truncateRunes(ev.Content, 80)))
	}
	joined := strings.Join(parts, " | ")
	return truncateRunes(joined, 750)
}

func formatNPCRelationshipPromptNote(rel *domain.NPCPlayerRelationship) string {
	if rel == nil {
		return ""
	}
	attitude := "中立觀察"
	switch {
	case rel.Affinity <= -40:
		attitude = "敵對戒備"
	case rel.Affinity <= -15:
		attitude = "冷淡疏離"
	case rel.Affinity >= 60:
		attitude = "深厚信任"
	case rel.Affinity >= 25:
		attitude = "友善熟悉"
	}
	parts := []string{
		fmt.Sprintf("認識狀態：%s", fallbackStr(rel.AcquaintanceStatus, domain.AcquaintanceStranger)),
		fmt.Sprintf("互動態度：%s（好感傾向 %+d）", attitude, rel.Affinity),
	}
	if len(rel.ImpressionTags) > 0 {
		parts = append(parts, "既有印象："+strings.Join(rel.ImpressionTags, "、"))
	}
	return "【你對此角色的私人關係印象（僅供內心參考，勿直接報出數值）】" + strings.Join(parts, "；")
}

func formatNPCMemoryPromptNote(mem *domain.NPCMemorySummary) string {
	if mem == nil || strings.TrimSpace(mem.Summary) == "" {
		return ""
	}
	return "【先前對話濃縮記憶】" + strings.TrimSpace(mem.Summary)
}
