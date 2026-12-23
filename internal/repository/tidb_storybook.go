package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *TiDBMessageRepository) GetLatestChapter(ctx context.Context, worldID, roomID, characterID string) (*domain.Chapter, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var (
		row *sql.Row
	)
	if strings.TrimSpace(characterID) != "" {
		row = r.db.QueryRowContext(ctx, `
			SELECT id, world_id, room_id, COALESCE(character_id, ''), COALESCE(location_id, ''), COALESCE(location_name, ''),
			       COALESCE(title_canonical, ''), COALESCE(title_custom, ''), title_translations, COALESCE(title_status, 'pending'),
			       COALESCE(start_star_timestamp, 0), COALESCE(end_star_timestamp, 0), created_at, updated_at
			FROM chapters
			WHERE world_id = ? AND room_id = ? AND character_id = ?
			ORDER BY start_star_timestamp DESC, id DESC
			LIMIT 1
		`, worldID, roomID, characterID)
	} else {
		row = r.db.QueryRowContext(ctx, `
			SELECT id, world_id, room_id, COALESCE(character_id, ''), COALESCE(location_id, ''), COALESCE(location_name, ''),
			       COALESCE(title_canonical, ''), COALESCE(title_custom, ''), title_translations, COALESCE(title_status, 'pending'),
			       COALESCE(start_star_timestamp, 0), COALESCE(end_star_timestamp, 0), created_at, updated_at
			FROM chapters
			WHERE world_id = ? AND room_id = ? AND character_id IS NULL
			ORDER BY start_star_timestamp DESC, id DESC
			LIMIT 1
		`, worldID, roomID)
	}

	var (
		ch        domain.Chapter
		transRaw  []byte
		createdAt time.Time
		updatedAt sql.NullTime
	)
	err := row.Scan(
		&ch.ID,
		&ch.WorldID,
		&ch.RoomID,
		&ch.CharacterID,
		&ch.LocationID,
		&ch.LocationName,
		&ch.TitleCanonical,
		&ch.TitleCustom,
		&transRaw,
		&ch.TitleStatus,
		&ch.StartStarTimestamp,
		&ch.EndStarTimestamp,
		&createdAt,
		&updatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(transRaw) > 0 {
		_ = json.Unmarshal(transRaw, &ch.TitleTranslations)
	}
	ch.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	if updatedAt.Valid {
		ch.UpdatedAt = updatedAt.Time.UTC().Format(time.RFC3339)
	}
	return &ch, nil
}

func (r *TiDBMessageRepository) CreateChapter(ctx context.Context, chapter domain.Chapter) error {
	if chapter.ID == "" {
		chapter.ID = domain.NewULID()
	}
	if chapter.WorldID == "" {
		chapter.WorldID = domain.DefaultWorldID
	}
	if chapter.TitleStatus == "" {
		chapter.TitleStatus = domain.ChapterTitleStatusPending
	}
	now := time.Now().UTC()
	var transBytes []byte
	if len(chapter.TitleTranslations) > 0 {
		transBytes, _ = json.Marshal(chapter.TitleTranslations)
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO chapters (
			id, world_id, room_id, character_id, location_id, location_name,
			title_canonical, title_custom, title_translations, title_status,
			start_star_timestamp, end_star_timestamp, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		chapter.ID,
		chapter.WorldID,
		chapter.RoomID,
		nullableStr(chapter.CharacterID),
		nullableStr(chapter.LocationID),
		nullableStr(chapter.LocationName),
		nullableStr(chapter.TitleCanonical),
		nullableStr(chapter.TitleCustom),
		nullableBytes(transBytes),
		chapter.TitleStatus,
		chapter.StartStarTimestamp,
		chapter.EndStarTimestamp,
		now,
		now,
	)
	return err
}

func (r *TiDBMessageRepository) UpdateChapterEnd(ctx context.Context, chapterID string, endStarTs int64) error {
	if chapterID == "" {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE chapters SET end_star_timestamp = ?, updated_at = ? WHERE id = ?
	`, endStarTs, time.Now().UTC(), chapterID)
	return err
}

func (r *TiDBMessageRepository) UpdateChapterTitle(ctx context.Context, chapterID, titleCanonical string, translations map[string]string, titleStatus string) error {
	if chapterID == "" {
		return nil
	}
	if titleStatus == "" {
		titleStatus = domain.ChapterTitleStatusGenerated
	}
	var transBytes []byte
	if len(translations) > 0 {
		transBytes, _ = json.Marshal(translations)
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE chapters
		SET title_canonical = COALESCE(NULLIF(?, ''), title_canonical),
		    title_translations = COALESCE(?, title_translations),
		    title_status = CASE WHEN title_status = 'custom' THEN 'custom' ELSE ? END,
		    updated_at = ?
		WHERE id = ?
	`, titleCanonical, nullableBytes(transBytes), titleStatus, time.Now().UTC(), chapterID)
	return err
}

func (r *TiDBMessageRepository) SaveStoryParticipants(ctx context.Context, participants []domain.StoryParticipant) error {
	if len(participants) == 0 {
		return nil
	}
	now := time.Now().UTC()
	for _, p := range participants {
		if p.MessageID == "" || p.EntityType == "" || p.EntityID == "" {
			continue
		}
		worldID := p.WorldID
		if worldID == "" {
			worldID = domain.DefaultWorldID
		}
		role := p.ParticipantRole
		if role == "" {
			role = domain.ParticipantRolePresent
		}
		_, err := r.db.ExecContext(ctx, `
			INSERT INTO story_participants (message_id, entity_type, entity_id, world_id, participant_role, star_timestamp, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON DUPLICATE KEY UPDATE
				participant_role = CASE WHEN participant_role = 'speaker' THEN 'speaker' ELSE VALUES(participant_role) END,
				star_timestamp = VALUES(star_timestamp)
		`, p.MessageID, p.EntityType, p.EntityID, worldID, role, p.StarTimestamp, now)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *TiDBMessageRepository) ListChapterMessages(ctx context.Context, chapterID string, limit int) ([]domain.Message, error) {
	if chapterID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name,
		       COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url,
		       scene_snapshot, COALESCE(star_timestamp, 0), created_at
		FROM chat_messages
		WHERE chapter_id = ?
		ORDER BY star_timestamp ASC, id ASC
		LIMIT ?
	`, chapterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}
