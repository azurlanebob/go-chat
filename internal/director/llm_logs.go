package director

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/azurlanebob/go-chat/internal/domain"
)

const (
	maxLLMLogTextBytes = 64 * 1024
	maxLLMLogErrBytes  = 2048
	defaultTurnBudget  = 10 * time.Minute
)

// ErrTurnInProgress is returned when a new player message or scene update arrives
// for the same (room_id, character_id) while the previous turn is still running.
var ErrTurnInProgress = errors.New("turn is already in progress for this character")

func turnScopeKey(roomID, characterID string) string {
	cid := strings.TrimSpace(characterID)
	if cid == "" {
		cid = "_default"
	}
	return roomID + "|" + cid
}

func (d *SceneDirector) tryAcquireTurn(ctx context.Context, roomID, characterID string) (context.Context, context.CancelFunc, func(), bool) {
	key := turnScopeKey(roomID, characterID)
	d.mu.Lock()
	if d.activeTurns == nil {
		d.activeTurns = make(map[string]bool)
	}
	if d.activeTurns[key] {
		d.mu.Unlock()
		return ctx, func() {}, func() {}, false
	}
	d.activeTurns[key] = true
	d.mu.Unlock()

	publishState := func(state string) {
		if d.broker == nil {
			return
		}
		pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = d.broker.Publish(pubCtx, roomID, domain.WSEvent{
			Type:        "turn.status",
			RoomID:      roomID,
			CharacterID: characterID,
			TurnState:   state,
			CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		})
	}

	publishState(domain.TurnStateThinking)

	turnCtx, turnCancel := context.WithTimeout(ctx, defaultTurnBudget)
	var gpuWaitOnce sync.Once
	turnCtx = WithGPUWaitNotifier(turnCtx, func() {
		gpuWaitOnce.Do(func() {
			publishState(domain.TurnStateWaitingGPU)
		})
	})

	var releaseOnce sync.Once
	release := func() {
		releaseOnce.Do(func() {
			turnCancel()
			d.mu.Lock()
			delete(d.activeTurns, key)
			d.mu.Unlock()
			publishState(domain.TurnStateIdle)
		})
	}
	return turnCtx, turnCancel, release, true
}

func (d *SceneDirector) isLocalOllamaActive() bool {
	snap := d.LLMStatus()
	if snap == nil {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(snap.ActiveProvider), "ollama")
}

func (d *SceneDirector) hasOllamaInChain() bool {
	snap := d.LLMStatus()
	if snap == nil {
		return false
	}
	if snap.ActiveProvider == "ollama" {
		return true
	}
	for _, node := range snap.Chain {
		if strings.EqualFold(node.Name, "ollama") {
			return true
		}
	}
	return false
}

func (d *SceneDirector) effectiveLLMTimeout(cloudBase time.Duration) time.Duration {
	if snap := d.LLMStatus(); snap != nil && snap.ActiveProvider == "ollama" {
		if cloudBase < 120*time.Second {
			return 120 * time.Second
		}
		return cloudBase
	}
	if d.hasOllamaInChain() && cloudBase < 90*time.Second {
		return 90 * time.Second
	}
	return cloudBase
}

func (d *SceneDirector) startLLMLogWorker() {
	d.llmLogWorkerOnce.Do(func() {
		if d.llmLogQueue == nil {
			d.llmLogQueue = make(chan domain.LLMLogEntry, 256)
		}
		go func() {
			for entry := range d.llmLogQueue {
				func(e domain.LLMLogEntry) {
					defer d.finishBgTask()
					if d.llmLogRepo == nil {
						return
					}
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					defer cancel()
					if err := d.llmLogRepo.SaveLLMLog(ctx, e); err != nil && d.logger != nil {
						d.logger.Warn("llm_logs.save_failed", "role_type", e.RoleType, "error", err.Error())
					}
				}(entry)
			}
		}()
	})
}

func (d *SceneDirector) enqueueLLMLog(entry domain.LLMLogEntry) {
	if d == nil || d.llmLogRepo == nil {
		return
	}
	d.startLLMLogWorker()
	if entry.ID == "" {
		entry.ID = domain.NewULID()
	}
	if entry.WorldID == "" {
		entry.WorldID = domain.DefaultWorldID
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	entry.PromptText = truncateUTF8Bytes(entry.PromptText, maxLLMLogTextBytes)
	entry.RawResponse = truncateUTF8Bytes(entry.RawResponse, maxLLMLogTextBytes)
	entry.ErrorMessage = truncateUTF8Bytes(entry.ErrorMessage, maxLLMLogErrBytes)

	d.startBgTask()
	select {
	case d.llmLogQueue <- entry:
	default:
		d.finishBgTask()
		if d.logger != nil {
			d.logger.Warn("llm_logs.queue_full_dropped", "role_type", entry.RoleType)
		}
	}
}

func (d *SceneDirector) recordLLMLogFromMeta(
	worldID, roomID, roleType, entityID string,
	meta *LLMCallMeta,
	fallbackPrompt, fallbackRaw string,
	parseStatus string,
	err error,
	elapsedMs int64,
) {
	if d == nil || d.llmLogRepo == nil {
		return
	}
	provider := ""
	model := ""
	promptText := fallbackPrompt
	rawResp := fallbackRaw
	durMs := elapsedMs
	var extra map[string]any

	if meta != nil {
		if meta.Provider != "" {
			provider = meta.Provider
		}
		if meta.Model != "" {
			model = meta.Model
		}
		if meta.PromptText != "" {
			promptText = meta.PromptText
		}
		if meta.Stats.RawResponse != "" {
			rawResp = meta.Stats.RawResponse
		}
		if meta.Stats.DurationMs > 0 {
			durMs = meta.Stats.DurationMs
		}
		if meta.Stats.TotalDurationNs > 0 || meta.Stats.EvalCount > 0 || meta.Stats.Think || meta.FallbackUsed {
			extra = map[string]any{
				"fallback_used": meta.FallbackUsed,
				"think":         meta.Stats.Think,
			}
			if meta.Stats.TotalDurationNs > 0 {
				extra["total_duration"] = meta.Stats.TotalDurationNs
				extra["load_duration"] = meta.Stats.LoadDurationNs
				extra["prompt_eval_duration"] = meta.Stats.PromptEvalDurationNs
				extra["prompt_eval_cached_count"] = meta.Stats.PromptEvalCachedCount
				extra["prompt_eval_count"] = meta.Stats.PromptEvalCount
				extra["eval_count"] = meta.Stats.EvalCount
			}
		}
	}
	if provider == "" || model == "" {
		if st := d.LLMStatus(); st != nil {
			if provider == "" {
				provider = st.ActiveProvider
			}
			if model == "" {
				model = st.ActiveModel
			}
		}
	}
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
		if parseStatus == "" || parseStatus == "ok" {
			if errors.Is(err, context.DeadlineExceeded) {
				parseStatus = "timeout"
			} else {
				parseStatus = "error"
			}
		}
	}
	if parseStatus == "" {
		parseStatus = "ok"
	}

	d.enqueueLLMLog(domain.LLMLogEntry{
		WorldID:      worldID,
		RoomID:       roomID,
		RoleType:     roleType,
		EntityID:     entityID,
		Provider:     provider,
		Model:        model,
		PromptText:   promptText,
		RawResponse:  rawResp,
		ParseStatus:  parseStatus,
		ErrorMessage: errMsg,
		DurationMs:   durMs,
		Meta:         extra,
	})
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const suffix = "...[truncated]"
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		return s[:maxBytes]
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + suffix
}
