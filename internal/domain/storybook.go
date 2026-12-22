package domain

import "strings"

const (
	EntryTypeNarration  = "narration"
	EntryTypeAction     = "action"
	EntryTypeDialogue   = "dialogue"
	EntryTypeWorldEvent = "world_event"

	ParticipantRoleSpeaker = "speaker"
	ParticipantRolePresent = "present"

	ChapterTitleStatusPending   = "pending"
	ChapterTitleStatusGenerated = "generated"
	ChapterTitleStatusCustom    = "custom"
)

// Chapter represents an auto-segmented story chapter scoped to a continuous narrative line
// (world_id + room_id + character_id) with Star Calendar boundaries and localized titles.
type Chapter struct {
	ID                 string            `json:"id"`
	WorldID            string            `json:"world_id"`
	RoomID             string            `json:"room_id"`
	CharacterID        string            `json:"character_id,omitempty"`
	LocationID         string            `json:"location_id,omitempty"`
	LocationName       string            `json:"location_name,omitempty"`
	TitleCanonical     string            `json:"title_canonical,omitempty"`
	TitleCustom        string            `json:"title_custom,omitempty"`
	TitleTranslations  map[string]string `json:"title_translations,omitempty"`
	TitleStatus        string            `json:"title_status"`
	StartStarTimestamp int64             `json:"start_star_timestamp"`
	EndStarTimestamp   int64             `json:"end_star_timestamp"`
	CreatedAt          string            `json:"created_at,omitempty"`
	UpdatedAt          string            `json:"updated_at,omitempty"`
}

// StoryParticipant indexes a message by participating entity (character or npc) for multi-perspective storybooks.
type StoryParticipant struct {
	MessageID       string `json:"message_id"`
	EntityType      string `json:"entity_type"` // "character" | "npc"
	EntityID        string `json:"entity_id"`
	WorldID         string `json:"world_id"`
	ParticipantRole string `json:"participant_role"` // "speaker" | "present"
	StarTimestamp   int64  `json:"star_timestamp"`
	CreatedAt       string `json:"created_at,omitempty"`
}

// ResolveEntryType maps a Message's sender_type / beat_type and major-event flag to canonical storybook entry_type.
func ResolveEntryType(msg Message, isMajorWorldEvent bool) string {
	if msg.SenderType == SenderNarrator {
		if isMajorWorldEvent {
			return EntryTypeWorldEvent
		}
		return EntryTypeNarration
	}
	beat := strings.TrimSpace(msg.BeatType)
	if beat == "" && msg.SceneSnapshot != nil {
		beat = strings.TrimSpace(msg.SceneSnapshot.BeatType)
	}
	if beat == BeatActionOnly {
		return EntryTypeAction
	}
	return EntryTypeDialogue
}
