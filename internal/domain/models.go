package domain

import (
	"crypto/rand"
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

type SceneSnapshot struct {
	Location           string    `json:"location,omitempty"`
	Weather            string    `json:"weather,omitempty"`
	TimeOfDay          string    `json:"time_of_day,omitempty"`
	Atmosphere         string    `json:"atmosphere,omitempty"`
	StarTime           *StarTime `json:"star_time,omitempty"`
	StarTimestamp      int64     `json:"star_timestamp,omitempty"`
	Season             string    `json:"season,omitempty"`
	RegionID           string    `json:"region_id,omitempty"`
	RegionName         string    `json:"region_name,omitempty"`
	CalendarID         string    `json:"calendar_id,omitempty"`
	CalendarName       string    `json:"calendar_name,omitempty"`
	CalendarYearOffset int       `json:"calendar_year_offset,omitempty"`
	LocalYear          int       `json:"local_year,omitempty"`
}

type Message struct {
	ID            string         `json:"id"`
	RoomID        string         `json:"room_id"`
	SenderType    SenderType     `json:"sender_type"`
	SenderID      string         `json:"sender_id"`
	SenderName    *string        `json:"sender_name"`
	CharacterID   string         `json:"character_id,omitempty"`
	Content       string         `json:"content"`
	AttachmentURL *string        `json:"attachment_url"`
	SceneSnapshot *SceneSnapshot `json:"scene_snapshot"`
	StarTimestamp int64          `json:"star_timestamp,omitempty"`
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

type NPC struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	PersonaPrompt string `json:"persona_prompt"`
	SpeakingStyle string `json:"speaking_style"`
}

type VisibilityProfile struct {
	Race               string   `json:"race,omitempty"`
	Gender             string   `json:"gender,omitempty"`
	BodyType           string   `json:"body_type,omitempty"`
	AppearanceTemplate string   `json:"appearance_template,omitempty"`
	AppearanceNotes    string   `json:"appearance_notes,omitempty"`
	VisibleEquipment   []string `json:"visible_equipment,omitempty"`
}

type PlayerCharacterContext struct {
	ID                   string            `json:"id,omitempty"`
	Name                 string            `json:"name,omitempty"`
	AppearanceTemplate   string            `json:"appearance_template,omitempty"`
	Age                  int               `json:"age,omitempty"`
	BirthStarYear        int               `json:"birth_star_year,omitempty"`
	BirthStarTimestamp   int64             `json:"birth_star_timestamp,omitempty"`
	StartingStarTime     *StarTime         `json:"starting_star_time,omitempty"`
	CurrentStarTime      *StarTime         `json:"current_star_time,omitempty"`
	CurrentStarTimestamp int64             `json:"current_star_timestamp,omitempty"`
	VisibilityProfile    VisibilityProfile `json:"visibility_profile,omitempty"`
}

type NPCKnowledgeFact struct {
	ID                   string    `json:"id"`
	NPCID                string    `json:"npc_id"`
	TargetCharID         string    `json:"target_character_id"`
	FactCategory         string    `json:"fact_category"`
	FactContent          string    `json:"fact_content"`
	SourceType           string    `json:"source_type"`
	SourceActorName      string    `json:"source_actor_name"`
	RoomID               string    `json:"room_id,omitempty"`
	LearnedAt            string    `json:"learned_at"`
	LearnedStarTime      *StarTime `json:"learned_star_time,omitempty"`
	LearnedStarTimestamp int64     `json:"learned_star_timestamp,omitempty"`
	IsSuspected          bool      `json:"is_suspected,omitempty"`
}

type TimeAdvanceOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	StarTime    StarTime `json:"star_time"`
	Months      int      `json:"months,omitempty"`
	Days        int      `json:"days,omitempty"`
	Hours       int      `json:"hours,omitempty"`
	NextMorning bool     `json:"next_morning,omitempty"`
	KeepCurrent bool     `json:"keep_current,omitempty"`
}

type TimeAdvanceConfirmation struct {
	PendingID      string              `json:"pending_id"`
	CharacterID    string              `json:"character_id,omitempty"`
	SenderID       string              `json:"sender_id,omitempty"`
	SenderName     string              `json:"sender_name,omitempty"`
	OriginalText   string              `json:"original_text"`
	Reason         string              `json:"reason"`
	CurrentTime    StarTime            `json:"current_time"`
	SuggestedTime  StarTime            `json:"suggested_time"`
	Options        []TimeAdvanceOption `json:"options"`
	ChosenOptionID string              `json:"chosen_option_id,omitempty"`
}

type RoomContext struct {
	RoomID string
	Scene  SceneSnapshot
	NPCs   []NPC
}

type WSEvent struct {
	Type              string                   `json:"type"`
	RoomID            string                   `json:"room_id,omitempty"`
	MessageID         string                   `json:"message_id,omitempty"`
	SenderType        SenderType               `json:"sender_type,omitempty"`
	SenderID          string                   `json:"sender_id,omitempty"`
	SenderName        string                   `json:"sender_name,omitempty"`
	CharacterID       string                   `json:"character_id,omitempty"`
	VisibilityProfile *VisibilityProfile       `json:"visibility_profile,omitempty"`
	Content           string                   `json:"content,omitempty"`
	Chunk             string                   `json:"chunk,omitempty"`
	Scene             *SceneSnapshot           `json:"scene,omitempty"`
	TimeConfirmation  *TimeAdvanceConfirmation `json:"time_confirmation,omitempty"`
	CalendarID        string                   `json:"calendar_id,omitempty"`
	LLM               *LLMStatusSnapshot       `json:"llm,omitempty"`
	LLMProvider       string                   `json:"llm_provider,omitempty"`
	LLMModel          string                   `json:"llm_model,omitempty"`
	LLMFallback       bool                     `json:"llm_fallback,omitempty"`
	CreatedAt         string                   `json:"created_at,omitempty"`
	Error             string                   `json:"error,omitempty"`
}

func NewULID() string {
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), rand.Reader).String()
}

func StrPtr(s string) *string {
	return &s
}
