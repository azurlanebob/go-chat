package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	_ "github.com/go-sql-driver/mysql"
)

// TiDBMessageRepository queries TiDB (MySQL-compatible) using indexed cursor pagination.
type TiDBMessageRepository struct {
	db *sql.DB
}

func NewTiDBMessageRepository(dsn string) (*TiDBMessageRepository, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open tidb: %w", err)
	}
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping tidb: %w", err)
	}
	return &TiDBMessageRepository{db: db}, nil
}

func (r *TiDBMessageRepository) Close() error {
	return r.db.Close()
}

func (r *TiDBMessageRepository) SaveMessage(ctx context.Context, msg domain.Message) error {
	var sceneJSON []byte
	var err error
	if msg.SceneSnapshot != nil {
		sceneJSON, err = json.Marshal(msg.SceneSnapshot)
		if err != nil {
			return fmt.Errorf("marshal scene_snapshot: %w", err)
		}
	}

	const q = `
		INSERT INTO chat_messages (id, room_id, sender_type, sender_id, sender_name, content, attachment_url, scene_snapshot, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	createdAt, err := time.Parse(time.RFC3339Nano, msg.CreatedAt)
	if err != nil {
		createdAt = time.Now().UTC()
	}

	_, err = r.db.ExecContext(ctx, q,
		msg.ID,
		msg.RoomID,
		string(msg.SenderType),
		msg.SenderID,
		msg.SenderName,
		msg.Content,
		msg.AttachmentURL,
		nullableBytes(sceneJSON),
		createdAt,
	)
	return err
}

func (r *TiDBMessageRepository) FetchCursorPage(ctx context.Context, roomID string, beforeID string, limit int) ([]domain.Message, error) {
	var (
		rows *sql.Rows
		err  error
	)

	// Fetch limit + 1 rows using composite index (room_id, id) — strictly NO OFFSET.
	if beforeID != "" {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, sender_type, sender_id, sender_name, content, attachment_url, scene_snapshot, created_at
			FROM chat_messages
			WHERE room_id = ? AND id < ?
			ORDER BY id DESC
			LIMIT ?
		`, roomID, beforeID, limit+1)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, sender_type, sender_id, sender_name, content, attachment_url, scene_snapshot, created_at
			FROM chat_messages
			WHERE room_id = ?
			ORDER BY id DESC
			LIMIT ?
		`, roomID, limit+1)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []domain.Message
	for rows.Next() {
		var (
			msg        domain.Message
			senderType string
			senderName sql.NullString
			attachURL  sql.NullString
			sceneRaw   []byte
			createdAt  time.Time
		)
		if err := rows.Scan(
			&msg.ID,
			&msg.RoomID,
			&senderType,
			&msg.SenderID,
			&senderName,
			&msg.Content,
			&attachURL,
			&sceneRaw,
			&createdAt,
		); err != nil {
			return nil, err
		}
		if senderType == "" {
			senderType = string(domain.SenderUser)
		}
		msg.SenderType = domain.SenderType(senderType)
		if senderName.Valid {
			v := senderName.String
			msg.SenderName = &v
		}
		if attachURL.Valid {
			v := attachURL.String
			msg.AttachmentURL = &v
		}
		if len(sceneRaw) > 0 {
			var snap domain.SceneSnapshot
			if json.Unmarshal(sceneRaw, &snap) == nil {
				msg.SceneSnapshot = &snap
			}
		}
		msg.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		result = append(result, msg)
	}
	return result, rows.Err()
}

func (r *TiDBMessageRepository) GetCharacterVisibility(ctx context.Context, characterID string) (*domain.PlayerCharacterContext, error) {
	if characterID == "" {
		return nil, nil
	}

	var (
		id       string
		name     string
		visJSON  []byte
		cardJSON []byte
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, name, visibility_profile, identity_card
		FROM player_characters
		WHERE id = ?
		LIMIT 1
	`, characterID).Scan(&id, &name, &visJSON, &cardJSON)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}

	var vis domain.VisibilityProfile
	if len(visJSON) > 0 {
		_ = json.Unmarshal(visJSON, &vis)
	}
	var card domain.IdentityCard
	if len(cardJSON) > 0 {
		_ = json.Unmarshal(cardJSON, &card)
	}

	return &domain.PlayerCharacterContext{
		ID:                id,
		Name:              name,
		VisibilityProfile: vis,
		IdentityCard:      card,
	}, nil
}

func (r *TiDBMessageRepository) UpdateCharacterCard(ctx context.Context, characterID, name string, vis domain.VisibilityProfile, card domain.IdentityCard) error {
	if characterID == "" {
		return nil
	}
	visBytes, err := json.Marshal(vis)
	if err != nil {
		return fmt.Errorf("marshal visibility_profile: %w", err)
	}
	cardBytes, err := json.Marshal(card)
	if err != nil {
		return fmt.Errorf("marshal identity_card: %w", err)
	}

	_, err = r.db.ExecContext(ctx, `
		UPDATE player_characters
		SET name = ?, visibility_profile = ?, identity_card = ?, updated_at = ?
		WHERE id = ?
	`, name, visBytes, cardBytes, time.Now().UTC(), characterID)
	return err
}

func (r *TiDBMessageRepository) ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string) ([]domain.NPCKnowledgeFact, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT id, npc_id, target_character_id, fact_category, fact_content, source_type, COALESCE(source_actor_id, ''), source_actor_name, COALESCE(room_id, ''), learned_at
		FROM npc_character_knowledge
		WHERE npc_id = ? AND target_character_id = ?
		ORDER BY learned_at DESC, id DESC
		LIMIT 40
	`, npcID, targetCharacterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var facts []domain.NPCKnowledgeFact
	for rows.Next() {
		var (
			f         domain.NPCKnowledgeFact
			learnedAt time.Time
		)
		if err := rows.Scan(
			&f.ID,
			&f.NPCID,
			&f.TargetCharID,
			&f.FactCategory,
			&f.FactContent,
			&f.SourceType,
			&f.SourceActorID,
			&f.SourceActorName,
			&f.RoomID,
			&learnedAt,
		); err != nil {
			return nil, err
		}
		f.LearnedAt = learnedAt.UTC().Format(time.RFC3339)
		facts = append(facts, f)
	}
	return facts, rows.Err()
}

func (r *TiDBMessageRepository) SaveNPCKnowledge(ctx context.Context, fact domain.NPCKnowledgeFact) error {
	learnedAt, err := time.Parse(time.RFC3339Nano, fact.LearnedAt)
	if err != nil {
		learnedAt = time.Now().UTC()
	}
	now := time.Now().UTC()

	var actorID any
	if fact.SourceActorID != "" {
		actorID = fact.SourceActorID
	}
	var roomID any
	if fact.RoomID != "" {
		roomID = fact.RoomID
	}

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO npc_character_knowledge (
			id, npc_id, target_character_id, fact_category, fact_content,
			source_type, source_actor_id, source_actor_name, room_id, learned_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		fact.ID,
		fact.NPCID,
		fact.TargetCharID,
		fact.FactCategory,
		fact.FactContent,
		fact.SourceType,
		actorID,
		fact.SourceActorName,
		roomID,
		learnedAt,
		now,
		now,
	)
	return err
}

func nullableBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}
