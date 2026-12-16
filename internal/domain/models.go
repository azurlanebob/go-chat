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

type HealthResponse struct {
	Status    string `json:"status"`
	Service   string `json:"service"`
	Engine    string `json:"engine"`
	Timestamp string `json:"timestamp"`
}

type NPC struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	PersonaPrompt string `json:"persona_prompt"`
	SpeakingStyle string `json:"speaking_style"`
}

type RoomContext struct {
	RoomID string
	Scene  SceneSnapshot
	NPCs   []NPC
}

type WSEvent struct {
	Type          string         `json:"type"`
	RoomID        string         `json:"room_id,omitempty"`
	MessageID     string         `json:"message_id,omitempty"`
	SenderType    SenderType     `json:"sender_type,omitempty"`
	SenderID      string         `json:"sender_id,omitempty"`
	SenderName    string         `json:"sender_name,omitempty"`
	Content       string         `json:"content,omitempty"`
	Chunk         string         `json:"chunk,omitempty"`
	Scene         *SceneSnapshot `json:"scene,omitempty"`
	CreatedAt     string         `json:"created_at,omitempty"`
	Error         string         `json:"error,omitempty"`
}

func NewULID() string {
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), rand.Reader).String()
}

func StrPtr(s string) *string {
	return &s
}
