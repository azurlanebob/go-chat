package domain

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

const EngineName = "go"

type SenderType string

const (
	SenderUser     SenderType = "user"
	SenderNPC      SenderType = "npc"
	SenderNarrator SenderType = "narrator"
)

const (
	CardStatusConfirmed  = "confirmed"
	CardStatusSuspected  = "suspected"
	CardStatusHistorical = "historical"
)

type SceneSnapshot struct {
	Location   string `json:"location,omitempty"`
	Weather    string `json:"weather,omitempty"`
	TimeOfDay  string `json:"time_of_day,omitempty"`
	Atmosphere string `json:"atmosphere,omitempty"`
}

type Message struct {
	ID            string         `json:"id"`
	RoomID        string         `json:"room_id"`
	SenderType    SenderType     `json:"sender_type"`
	SenderID      string         `json:"sender_id"`
	SenderName    *string        `json:"sender_name"`
	Content       string         `json:"content"`
	AttachmentURL *string        `json:"attachment_url"`
	SceneSnapshot *SceneSnapshot `json:"scene_snapshot"`
	CreatedAt     string         `json:"created_at"`
}

type MessagesMeta struct {
	NextCursor *string `json:"next_cursor"`
	HasMore    bool    `json:"has_more"`
	CacheHit   bool    `json:"cache_hit"`
	Engine     string  `json:"engine"`
}

type MessagesResponse struct {
	Data []Message    `json:"data"`
	Meta MessagesMeta `json:"meta"`
}

type LLMProviderHealth struct {
	Name               string `json:"name"`
	Model              string `json:"model"`
	Healthy            bool   `json:"healthy"`
	CooldownRemainingS int    `json:"cooldown_remaining_sec,omitempty"`
}

type LLMStatusSnapshot struct {
	ActiveProvider string              `json:"active_provider"`
	ActiveModel    string              `json:"active_model"`
	FallbackActive bool                `json:"fallback_active"`
	Chain          []LLMProviderHealth `json:"chain"`
}

type HealthResponse struct {
	Status    string             `json:"status"`
	Service   string             `json:"service"`
	Engine    string             `json:"engine"`
	Timestamp string             `json:"timestamp"`
	LLM       *LLMStatusSnapshot `json:"llm,omitempty"`
}

type NPCPersonalityProfile struct {
	SuspicionLevel int      `json:"suspicion_level"`
	Directness     int      `json:"directness"`
	Warmth         int      `json:"warmth"`
	Curiosity      int      `json:"curiosity"`
	Traits         []string `json:"traits,omitempty"`
}

type NPC struct {
	ID                 string                 `json:"id"`
	Name               string                 `json:"name"`
	PersonaPrompt      string                 `json:"persona_prompt"`
	SpeakingStyle      string                 `json:"speaking_style"`
	LifeGoal           string                 `json:"life_goal,omitempty"`
	PersonalityProfile *NPCPersonalityProfile `json:"personality_profile,omitempty"`
}

// CardEntry represents an append-only, timestamped identity or equipment entry.
type CardEntry struct {
	Value      string `json:"value"`
	Status     string `json:"status"`
	RecordedAt string `json:"recorded_at,omitempty"`
	Note       string `json:"note,omitempty"`
}

// UnmarshalJSON supports both legacy BOB-5 plain string tags and structured BOB-6 CardEntry objects.
func (e *CardEntry) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		e.Value = strings.TrimSpace(s)
		e.Status = CardStatusConfirmed
		return nil
	}

	type rawEntry struct {
		Value      string `json:"value"`
		Status     string `json:"status"`
		RecordedAt string `json:"recorded_at"`
		Note       string `json:"note"`
	}
	var raw rawEntry
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return err
	}
	e.Value = strings.TrimSpace(raw.Value)
	e.Status = normalizeCardStatus(raw.Status)
	e.RecordedAt = strings.TrimSpace(raw.RecordedAt)
	e.Note = strings.TrimSpace(raw.Note)
	return nil
}

func normalizeCardStatus(s string) string {
	switch strings.TrimSpace(s) {
	case CardStatusSuspected, CardStatusHistorical, CardStatusConfirmed:
		return strings.TrimSpace(s)
	default:
		return CardStatusConfirmed
	}
}

type CardEntryList []CardEntry

// ActiveValues returns entry values excluding historical/retired items.
func (l CardEntryList) ActiveValues() []string {
	out := make([]string, 0, len(l))
	for _, entry := range l {
		if entry.Value == "" || entry.Status == CardStatusHistorical {
			continue
		}
		out = append(out, entry.Value)
	}
	return out
}

// AllValues returns all non-empty values in the entry list.
func (l CardEntryList) AllValues() []string {
	out := make([]string, 0, len(l))
	for _, entry := range l {
		if entry.Value == "" {
			continue
		}
		out = append(out, entry.Value)
	}
	return out
}

func (l CardEntryList) Clone() CardEntryList {
	if l == nil {
		return nil
	}
	out := make(CardEntryList, len(l))
	copy(out, l)
	return out
}

type VisibilityProfile struct {
	Race             string        `json:"race,omitempty"`
	BodyType         string        `json:"body_type,omitempty"`
	AppearanceNotes  string        `json:"appearance_notes,omitempty"`
	VisibleEquipment CardEntryList `json:"visible_equipment,omitempty"`
}

func (v VisibilityProfile) Clone() VisibilityProfile {
	v.VisibleEquipment = v.VisibleEquipment.Clone()
	return v
}

type IdentityCard struct {
	Names     CardEntryList `json:"names"`
	Origins   CardEntryList `json:"origins"`
	Titles    CardEntryList `json:"titles"`
	Skills    CardEntryList `json:"skills"`
	Passives  CardEntryList `json:"passives"`
	Items     CardEntryList `json:"items"`
	Backstory string        `json:"backstory"`
}

func (c IdentityCard) Clone() IdentityCard {
	c.Names = c.Names.Clone()
	c.Origins = c.Origins.Clone()
	c.Titles = c.Titles.Clone()
	c.Skills = c.Skills.Clone()
	c.Passives = c.Passives.Clone()
	c.Items = c.Items.Clone()
	return c
}

type PlayerCharacterContext struct {
	ID                string            `json:"id,omitempty"`
	Name              string            `json:"name,omitempty"`
	VisibilityProfile VisibilityProfile `json:"visibility_profile,omitempty"`
	IdentityCard      IdentityCard      `json:"identity_card,omitempty"`
}

func (p *PlayerCharacterContext) Clone() *PlayerCharacterContext {
	if p == nil {
		return nil
	}
	return &PlayerCharacterContext{
		ID:                p.ID,
		Name:              p.Name,
		VisibilityProfile: p.VisibilityProfile.Clone(),
		IdentityCard:      p.IdentityCard.Clone(),
	}
}

type NPCKnowledgeFact struct {
	ID              string `json:"id"`
	NPCID           string `json:"npc_id"`
	TargetCharID    string `json:"target_character_id"`
	FactCategory    string `json:"fact_category"`
	FactContent     string `json:"fact_content"`
	SourceType      string `json:"source_type"`
	SourceActorID   string `json:"source_actor_id,omitempty"`
	SourceActorName string `json:"source_actor_name"`
	RoomID          string `json:"room_id,omitempty"`
	LearnedAt       string `json:"learned_at"`
}

type CharacterCardChange struct {
	Section string `json:"section"`
	Value   string `json:"value"`
	Action  string `json:"action"`
	Status  string `json:"status"`
}

type RoomContext struct {
	RoomID string
	Scene  SceneSnapshot
	NPCs   []NPC
}

type WSEvent struct {
	Type              string                `json:"type"`
	RoomID            string                `json:"room_id,omitempty"`
	MessageID         string                `json:"message_id,omitempty"`
	SenderType        SenderType            `json:"sender_type,omitempty"`
	SenderID          string                `json:"sender_id,omitempty"`
	SenderName        string                `json:"sender_name,omitempty"`
	CharacterID       string                `json:"character_id,omitempty"`
	CharacterName     string                `json:"character_name,omitempty"`
	VisibilityProfile *VisibilityProfile    `json:"visibility_profile,omitempty"`
	IdentityCard      *IdentityCard         `json:"identity_card,omitempty"`
	Changes           []CharacterCardChange `json:"changes,omitempty"`
	NPCKnowledgeAdded []NPCKnowledgeFact    `json:"npc_knowledge_added,omitempty"`
	Content           string                `json:"content,omitempty"`
	Chunk             string                `json:"chunk,omitempty"`
	Scene             *SceneSnapshot        `json:"scene,omitempty"`
	LLM               *LLMStatusSnapshot    `json:"llm,omitempty"`
	LLMProvider       string                `json:"llm_provider,omitempty"`
	LLMModel          string                `json:"llm_model,omitempty"`
	LLMFallback       bool                  `json:"llm_fallback,omitempty"`
	CreatedAt         string                `json:"created_at,omitempty"`
	Error             string                `json:"error,omitempty"`
}

func NewULID() string {
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), rand.Reader).String()
}

func StrPtr(s string) *string {
	return &s
}
