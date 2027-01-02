package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	_ "github.com/go-sql-driver/mysql"
)

// TiDBMessageRepository queries TiDB (MySQL-compatible) using indexed cursor pagination.
type TiDBMessageRepository struct {
	db                *sql.DB
	locationResolveMu sync.Mutex
}

func NewTiDBMessageRepository(dsn string) (*TiDBMessageRepository, error) {
	return NewTiDBMessageRepositoryWithRetry(context.Background(), dsn, 5, 10*time.Second, time.Second)
}

// NewTiDBMessageRepositoryWithRetry opens a TiDB connection pool and retries PingContext
// with exponential backoff so transient serverless cold-starts do not drop TiDB connectivity.
func NewTiDBMessageRepositoryWithRetry(
	ctx context.Context,
	dsn string,
	maxAttempts int,
	pingTimeout time.Duration,
	initialBackoff time.Duration,
) (*TiDBMessageRepository, error) {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if pingTimeout <= 0 {
		pingTimeout = 10 * time.Second
	}
	if initialBackoff <= 0 {
		initialBackoff = time.Second
	}

	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open tidb: %w", err)
	}
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)

	if err := pingWithRetry(ctx, maxAttempts, pingTimeout, initialBackoff, db.PingContext); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping tidb: %w", err)
	}
	return &TiDBMessageRepository{db: db}, nil
}

func pingWithRetry(
	ctx context.Context,
	maxAttempts int,
	pingTimeout time.Duration,
	initialBackoff time.Duration,
	pingFn func(context.Context) error,
) error {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	backoff := initialBackoff
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
		err := pingFn(pingCtx)
		cancel()
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt == maxAttempts {
			break
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("%w (last ping error: %v)", ctx.Err(), lastErr)
		case <-timer.C:
		}
		backoff *= 2
		if backoff > 8*time.Second {
			backoff = 8 * time.Second
		}
	}
	return lastErr
}

func (r *TiDBMessageRepository) Close() error {
	return r.db.Close()
}

func (r *TiDBMessageRepository) SaveMessage(ctx context.Context, msg domain.Message) error {
	var sceneJSON []byte
	var err error
	snapCopy := msg.SceneSnapshot
	if msg.BeatType != "" {
		if snapCopy == nil {
			snapCopy = &domain.SceneSnapshot{BeatType: msg.BeatType}
		} else if snapCopy.BeatType == "" {
			cp := *snapCopy
			cp.BeatType = msg.BeatType
			snapCopy = &cp
		}
	}
	if snapCopy != nil {
		sceneJSON, err = json.Marshal(snapCopy)
		if err != nil {
			return fmt.Errorf("marshal scene_snapshot: %w", err)
		}
		if msg.StarTimestamp == 0 && snapCopy.StarTimestamp > 0 {
			msg.StarTimestamp = snapCopy.StarTimestamp
		}
	}

	worldID := msg.WorldID
	if worldID == "" && msg.SceneSnapshot != nil {
		worldID = msg.SceneSnapshot.WorldID
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}

	const q = `
		INSERT INTO chat_messages (id, world_id, room_id, chapter_id, sender_type, entry_type, sender_id, sender_name, character_id, source_locale, content, original_content, attachment_url, scene_snapshot, star_timestamp, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	createdAt, err := time.Parse(time.RFC3339Nano, msg.CreatedAt)
	if err != nil {
		createdAt = time.Now().UTC()
	}

	var charID any
	if msg.CharacterID != "" {
		charID = msg.CharacterID
	}
	var chapterID any
	if msg.ChapterID != "" {
		chapterID = msg.ChapterID
	}
	entryType := msg.EntryType
	if entryType == "" {
		entryType = domain.ResolveEntryType(msg, false)
	}
	sourceLocale := domain.NormalizeLocale(msg.SourceLocale)
	if msg.SourceLocale == "" {
		sourceLocale = domain.DefaultLocale
	}

	_, err = r.db.ExecContext(ctx, q,
		msg.ID,
		worldID,
		msg.RoomID,
		chapterID,
		string(msg.SenderType),
		entryType,
		msg.SenderID,
		msg.SenderName,
		charID,
		sourceLocale,
		msg.Content,
		msg.OriginalContent,
		msg.AttachmentURL,
		nullableBytes(sceneJSON),
		msg.StarTimestamp,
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
			SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name, COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
			FROM chat_messages
			WHERE room_id = ? AND id < ?
			ORDER BY id DESC
			LIMIT ?
		`, roomID, beforeID, limit+1)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name, COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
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

	return scanMessages(rows)
}

func (r *TiDBMessageRepository) FetchCursorPageForCharacter(ctx context.Context, roomID, characterID, beforeID string, limit int, maxStarTimestamp int64) ([]domain.Message, error) {
	if strings.TrimSpace(characterID) == "" && maxStarTimestamp <= 0 {
		return r.FetchCursorPage(ctx, roomID, beforeID, limit)
	}
	conds := []string{"room_id = ?"}
	args := []any{roomID}
	if cid := strings.TrimSpace(characterID); cid != "" {
		conds = append(conds, "character_id = ?")
		args = append(args, cid)
	}
	if maxStarTimestamp > 0 {
		conds = append(conds, "(star_timestamp = 0 OR star_timestamp <= ?)")
		args = append(args, maxStarTimestamp)
	}
	if beforeID != "" {
		conds = append(conds, "id < ?")
		args = append(args, beforeID)
	}
	args = append(args, limit+1)

	q := fmt.Sprintf(`
		SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name, COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
		FROM chat_messages
		WHERE %s
		ORDER BY id DESC
		LIMIT ?
	`, strings.Join(conds, " AND "))

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}

func (r *TiDBMessageRepository) FetchMessagesByCausality(ctx context.Context, roomID string, maxStarTimestamp int64, limit int) ([]domain.Message, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if maxStarTimestamp > 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name, COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
			FROM chat_messages
			WHERE room_id = ? AND (star_timestamp = 0 OR star_timestamp <= ?)
			ORDER BY id DESC
			LIMIT ?
		`, roomID, maxStarTimestamp, limit)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name, COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
			FROM chat_messages
			WHERE room_id = ?
			ORDER BY id DESC
			LIMIT ?
		`, roomID, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	return scanMessages(rows)
}

func (r *TiDBMessageRepository) GetMessagesByIDs(ctx context.Context, messageIDs []string) ([]domain.Message, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	placeholders := make([]string, 0, len(messageIDs))
	args := make([]any, 0, len(messageIDs))
	for _, id := range messageIDs {
		if id == "" {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(placeholders) == 0 {
		return nil, nil
	}
	q := fmt.Sprintf(`
		SELECT id, room_id, COALESCE(chapter_id, ''), sender_type, COALESCE(entry_type, 'dialogue'), sender_id, sender_name, COALESCE(character_id, ''), COALESCE(source_locale, 'en'), content, original_content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
		FROM chat_messages
		WHERE id IN (%s)
	`, strings.Join(placeholders, ","))
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanMessages(rows)
}

func (r *TiDBMessageRepository) GetTranslations(ctx context.Context, messageIDs []string, locale string) (map[string]string, error) {
	out := make(map[string]string)
	if len(messageIDs) == 0 {
		return out, nil
	}
	normLocale := domain.NormalizeLocale(locale)
	placeholders := make([]string, 0, len(messageIDs))
	args := make([]any, 0, len(messageIDs)+1)
	for _, id := range messageIDs {
		if id == "" {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(placeholders) == 0 {
		return out, nil
	}
	args = append(args, normLocale)

	q := fmt.Sprintf(`
		SELECT message_id, translated_content
		FROM chat_message_translations
		WHERE message_id IN (%s) AND locale = ?
	`, strings.Join(placeholders, ","))
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var msgID, text string
		if err := rows.Scan(&msgID, &text); err != nil {
			return nil, err
		}
		out[msgID] = text
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) SaveTranslation(ctx context.Context, messageID, locale, translatedContent string) error {
	if messageID == "" || translatedContent == "" {
		return nil
	}
	normLocale := domain.NormalizeLocale(locale)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO chat_message_translations (message_id, locale, translated_content, created_at)
		VALUES (?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			translated_content = VALUES(translated_content)
	`, messageID, normLocale, translatedContent, time.Now().UTC())
	return err
}

func (r *TiDBMessageRepository) UpdateCanonicalContent(ctx context.Context, messageID, canonicalContent string) error {
	if messageID == "" || strings.TrimSpace(canonicalContent) == "" {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE chat_messages
		SET content = ?
		WHERE id = ? AND (content = '' OR content IS NULL)
	`, canonicalContent, messageID)
	return err
}

func scanMessages(rows *sql.Rows) ([]domain.Message, error) {
	var result []domain.Message
	for rows.Next() {
		var (
			msg             domain.Message
			senderType      string
			senderName      sql.NullString
			originalContent sql.NullString
			attachURL       sql.NullString
			sceneRaw        []byte
			createdAt       time.Time
		)
		if err := rows.Scan(
			&msg.ID,
			&msg.RoomID,
			&msg.ChapterID,
			&senderType,
			&msg.EntryType,
			&msg.SenderID,
			&senderName,
			&msg.CharacterID,
			&msg.SourceLocale,
			&msg.Content,
			&originalContent,
			&attachURL,
			&sceneRaw,
			&msg.StarTimestamp,
			&createdAt,
		); err != nil {
			return nil, err
		}
		if senderType == "" {
			senderType = string(domain.SenderUser)
		}
		msg.SenderType = domain.SenderType(senderType)
		if msg.SourceLocale == "" {
			msg.SourceLocale = domain.DefaultLocale
		}
		if senderName.Valid {
			v := senderName.String
			msg.SenderName = &v
		}
		if originalContent.Valid && originalContent.String != "" {
			v := originalContent.String
			msg.OriginalContent = &v
		}
		if attachURL.Valid {
			v := attachURL.String
			msg.AttachmentURL = &v
		}
		if len(sceneRaw) > 0 {
			var snap domain.SceneSnapshot
			if json.Unmarshal(sceneRaw, &snap) == nil {
				if msg.BeatType == "" && snap.BeatType != "" {
					msg.BeatType = snap.BeatType
				}
				if msg.SenderType != domain.SenderNarrator && msg.BeatType == domain.BeatActionOnly && (msg.EntryType == "" || msg.EntryType == domain.EntryTypeDialogue) {
					msg.EntryType = domain.EntryTypeAction
				}
				msg.SceneSnapshot = &snap
			}
		}
		if msg.BeatType == "" && msg.EntryType == domain.EntryTypeAction {
			msg.BeatType = domain.BeatActionOnly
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
		id                   string
		userSub              string
		worldID              string
		startingLocation     string
		name                 string
		appearanceTemplate   string
		appearanceSeedPrompt string
		visualSeed           int64
		avatarURL            string
		visJSON              []byte
		cardJSON             []byte
		startJSON            []byte
		currJSON             []byte
		currTs               int64
		birthYear            int
		birthTs              int64
		age                  int
		adultHeightCM        int
		adultWeightKG        int
		naturalLifespanYears int
		baseAttrsJSON        []byte
		appProfileJSON       []byte
		posX, posY, posZ     int64
		lastHeading          string
		travelMode           string
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, COALESCE(user_sub, ''), COALESCE(world_id, 'world_medieval'), COALESCE(starting_location, ''),
		       COALESCE(pos_x, 0), COALESCE(pos_y, 0), COALESCE(pos_z, 0),
		       COALESCE(last_heading, 'north'), COALESCE(travel_mode, 'walk'),
		       name, COALESCE(appearance_template, 'ordinary'),
		       COALESCE(appearance_seed_prompt, ''), COALESCE(visual_seed, 0), COALESCE(avatar_url, ''),
		       visibility_profile, identity_card,
		       starting_star_time, current_star_time, COALESCE(current_star_timestamp, 0),
		       COALESCE(birth_star_year, 1080), COALESCE(birth_star_timestamp, 0), COALESCE(age, 20),
		       COALESCE(adult_height_cm, 0), COALESCE(adult_weight_kg, 0), COALESCE(natural_lifespan_years, 0),
		       base_attributes, appearance_profile
		FROM player_characters
		WHERE id = ?
		LIMIT 1
	`, characterID).Scan(&id, &userSub, &worldID, &startingLocation, &posX, &posY, &posZ, &lastHeading, &travelMode, &name, &appearanceTemplate, &appearanceSeedPrompt, &visualSeed, &avatarURL, &visJSON, &cardJSON, &startJSON, &currJSON, &currTs, &birthYear, &birthTs, &age, &adultHeightCM, &adultWeightKG, &naturalLifespanYears, &baseAttrsJSON, &appProfileJSON)
	if err != nil && (strings.Contains(strings.ToLower(err.Error()), "adult_height_cm") || strings.Contains(strings.ToLower(err.Error()), "base_attributes")) {
		err = r.db.QueryRowContext(ctx, `
			SELECT id, COALESCE(user_sub, ''), COALESCE(world_id, 'world_medieval'), COALESCE(starting_location, ''),
			       COALESCE(pos_x, 0), COALESCE(pos_y, 0), COALESCE(pos_z, 0),
			       COALESCE(last_heading, 'north'), COALESCE(travel_mode, 'walk'),
			       name, COALESCE(appearance_template, 'ordinary'),
			       COALESCE(appearance_seed_prompt, ''), COALESCE(visual_seed, 0), COALESCE(avatar_url, ''),
			       visibility_profile, identity_card,
			       starting_star_time, current_star_time, COALESCE(current_star_timestamp, 0),
			       COALESCE(birth_star_year, 1080), COALESCE(birth_star_timestamp, 0), COALESCE(age, 20)
			FROM player_characters
			WHERE id = ?
			LIMIT 1
		`, characterID).Scan(&id, &userSub, &worldID, &startingLocation, &posX, &posY, &posZ, &lastHeading, &travelMode, &name, &appearanceTemplate, &appearanceSeedPrompt, &visualSeed, &avatarURL, &visJSON, &cardJSON, &startJSON, &currJSON, &currTs, &birthYear, &birthTs, &age)
	}
	if err != nil && (strings.Contains(strings.ToLower(err.Error()), "pos_x") || strings.Contains(strings.ToLower(err.Error()), "travel_mode")) {
		err = r.db.QueryRowContext(ctx, `
			SELECT id, COALESCE(user_sub, ''), COALESCE(world_id, 'world_medieval'), COALESCE(starting_location, ''), name, COALESCE(appearance_template, 'ordinary'),
			       COALESCE(appearance_seed_prompt, ''), COALESCE(visual_seed, 0), COALESCE(avatar_url, ''),
			       visibility_profile, identity_card,
			       starting_star_time, current_star_time, COALESCE(current_star_timestamp, 0),
			       COALESCE(birth_star_year, 1080), COALESCE(birth_star_timestamp, 0), COALESCE(age, 20)
			FROM player_characters
			WHERE id = ?
			LIMIT 1
		`, characterID).Scan(&id, &userSub, &worldID, &startingLocation, &name, &appearanceTemplate, &appearanceSeedPrompt, &visualSeed, &avatarURL, &visJSON, &cardJSON, &startJSON, &currJSON, &currTs, &birthYear, &birthTs, &age)
	}
	if err != nil && (strings.Contains(strings.ToLower(err.Error()), "starting_location") || strings.Contains(strings.ToLower(err.Error()), "appearance_seed_prompt")) {
		err = r.db.QueryRowContext(ctx, `
			SELECT id, COALESCE(user_sub, ''), COALESCE(world_id, 'world_medieval'), name, COALESCE(appearance_template, 'ordinary'), visibility_profile, identity_card,
			       starting_star_time, current_star_time, COALESCE(current_star_timestamp, 0),
			       COALESCE(birth_star_year, 1080), COALESCE(birth_star_timestamp, 0), COALESCE(age, 20)
			FROM player_characters
			WHERE id = ?
			LIMIT 1
		`, characterID).Scan(&id, &userSub, &worldID, &name, &appearanceTemplate, &visJSON, &cardJSON, &startJSON, &currJSON, &currTs, &birthYear, &birthTs, &age)
	}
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
	startTime := domain.DefaultStarTime()
	if len(startJSON) > 0 {
		_ = json.Unmarshal(startJSON, &startTime)
		startTime = startTime.Normalize()
	}
	currTime := startTime
	if len(currJSON) > 0 {
		_ = json.Unmarshal(currJSON, &currTime)
		currTime = currTime.Normalize()
	}
	if currTs == 0 {
		currTs = currTime.ToTimestamp()
	}

	var baseAttrsPtr *domain.CoreAttributes
	if len(baseAttrsJSON) > 0 {
		var ba domain.CoreAttributes
		if json.Unmarshal(baseAttrsJSON, &ba) == nil {
			baseAttrsPtr = &ba
		}
	}
	var appProfilePtr *domain.AppearanceProfile
	if len(appProfileJSON) > 0 {
		var ap domain.AppearanceProfile
		if json.Unmarshal(appProfileJSON, &ap) == nil {
			appProfilePtr = &ap
		}
	}

	return &domain.PlayerCharacterContext{
		ID:                   id,
		UserSub:              strings.TrimSpace(userSub),
		WorldID:              worldID,
		StartingLocation:     strings.TrimSpace(startingLocation),
		PosX:                 posX,
		PosY:                 posY,
		PosZ:                 posZ,
		LastHeading:          fallbackStrRepo(strings.TrimSpace(lastHeading), "north"),
		TravelMode:           fallbackStrRepo(strings.TrimSpace(travelMode), domain.TravelModeWalk),
		Name:                 name,
		AppearanceTemplate:   appearanceTemplate,
		AppearanceSeedPrompt: appearanceSeedPrompt,
		VisualSeed:           visualSeed,
		AvatarURL:            avatarURL,
		Age:                  age,
		AdultHeightCM:        adultHeightCM,
		AdultWeightKG:        adultWeightKG,
		NaturalLifespanYears: naturalLifespanYears,
		BaseAttributes:       baseAttrsPtr,
		AppearanceProfile:    appProfilePtr,
		BirthStarYear:        birthYear,
		BirthStarTimestamp:   birthTs,
		StartingStarTime:     &startTime,
		CurrentStarTime:      &currTime,
		CurrentStarTimestamp: currTs,
		VisibilityProfile:    vis,
		IdentityCard:         card,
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

func (r *TiDBMessageRepository) AdvanceCharacterStarTime(ctx context.Context, characterID string, nextTime domain.StarTime) (*domain.PlayerCharacterContext, error) {
	if characterID == "" {
		return nil, nil
	}
	norm := nextTime.Normalize()
	ts := norm.ToTimestamp()
	jsonBytes, err := json.Marshal(norm)
	if err != nil {
		return nil, err
	}

	charCtx, err := r.GetCharacterVisibility(ctx, characterID)
	if err != nil || charCtx == nil {
		return charCtx, err
	}
	newAge := charCtx.Age
	if charCtx.BirthStarTimestamp != 0 {
		newAge = domain.DeriveAge(charCtx.BirthStarTimestamp, ts)
	}

	_, err = r.db.ExecContext(ctx, `
		UPDATE player_characters
		SET current_star_time = ?, current_star_timestamp = ?, age = ?, updated_at = ?
		WHERE id = ?
	`, jsonBytes, ts, newAge, time.Now().UTC(), characterID)
	if err != nil {
		return nil, err
	}
	charCtx.CurrentStarTime = &norm
	charCtx.CurrentStarTimestamp = ts
	charCtx.Age = newAge
	return charCtx, nil
}

func (r *TiDBMessageRepository) UpdateCharacterPosition(ctx context.Context, characterID string, posX, posY, posZ int64, heading, travelMode string) error {
	if characterID == "" {
		return nil
	}
	h := fallbackStrRepo(strings.TrimSpace(heading), "north")
	tm := fallbackStrRepo(strings.TrimSpace(travelMode), domain.TravelModeWalk)
	_, err := r.db.ExecContext(ctx, `
		UPDATE player_characters
		SET pos_x = ?, pos_y = ?, pos_z = ?, last_heading = ?, travel_mode = ?, updated_at = ?
		WHERE id = ?
	`, posX, posY, posZ, h, tm, time.Now().UTC(), characterID)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unknown column") {
		return nil
	}
	return err
}

func (r *TiDBMessageRepository) AppendCharacterStoryFact(ctx context.Context, characterID, field, value string, starTime domain.StarTime, suspected bool) error {
	if characterID == "" || value == "" {
		return nil
	}
	var (
		name     string
		cardJSON []byte
		suspJSON []byte
		histJSON []byte
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT name, identity_card, suspected_fields, card_history
		FROM player_characters WHERE id = ? LIMIT 1
	`, characterID).Scan(&name, &cardJSON, &suspJSON, &histJSON)
	if err != nil {
		return err
	}

	var card domain.IdentityCard
	if len(cardJSON) > 0 {
		_ = json.Unmarshal(cardJSON, &card)
	}
	suspMap := map[string][]string{}
	if len(suspJSON) > 0 {
		_ = json.Unmarshal(suspJSON, &suspMap)
	}
	var history []map[string]any
	if len(histJSON) > 0 {
		_ = json.Unmarshal(histJSON, &history)
	}

	norm := starTime.Normalize()
	nowIso := time.Now().UTC().Format(time.RFC3339)

	isConflict := false
	if field == "name" {
		if name != "" && name != "無名旅人" && name != value {
			isConflict = true
			for i := range card.Names {
				if card.Names[i].Status == domain.CardStatusConfirmed {
					card.Names[i].Status = domain.CardStatusSuspected
				}
			}
		} else if name == "" || name == "無名旅人" {
			name = value
		}
		status := domain.CardStatusConfirmed
		if suspected || isConflict {
			status = domain.CardStatusSuspected
		}
		if !hasEntryVal(card.Names, value) {
			card.Names = append(card.Names, domain.CardEntry{
				Value:            value,
				Status:           status,
				RecordedAt:       nowIso,
				RecordedStarTime: &norm,
				Note:             "故事中自報姓名",
			})
		}
	} else {
		status := domain.CardStatusConfirmed
		if suspected {
			status = domain.CardStatusSuspected
		}
		entry := domain.CardEntry{
			Value:            value,
			Status:           status,
			RecordedAt:       nowIso,
			RecordedStarTime: &norm,
			Note:             "故事對話紀錄",
		}
		switch field {
		case "origins":
			if !hasEntryVal(card.Origins, value) {
				card.Origins = append(card.Origins, entry)
			}
		case "titles":
			if !hasEntryVal(card.Titles, value) {
				card.Titles = append(card.Titles, entry)
			}
		case "skills":
			if !hasEntryVal(card.Skills, value) {
				card.Skills = append(card.Skills, entry)
			}
		case "passives":
			if !hasEntryVal(card.Passives, value) {
				card.Passives = append(card.Passives, entry)
			}
		case "items":
			if !hasEntryVal(card.Items, value) {
				card.Items = append(card.Items, entry)
			}
		}
	}

	finalSuspected := suspected || isConflict
	if finalSuspected {
		if !containsStr(suspMap[field], value) {
			suspMap[field] = append(suspMap[field], value)
		}
	}

	history = append(history, map[string]any{
		"id":             domain.NewULID(),
		"field":          field,
		"value":          value,
		"star_time":      norm,
		"star_timestamp": norm.ToTimestamp(),
		"suspected":      finalSuspected,
		"source":         "story_dialogue",
	})

	newCardBytes, _ := json.Marshal(card)
	newSuspBytes, _ := json.Marshal(suspMap)
	newHistBytes, _ := json.Marshal(history)

	_, err = r.db.ExecContext(ctx, `
		UPDATE player_characters
		SET name = ?, identity_card = ?, suspected_fields = ?, card_history = ?, updated_at = ?
		WHERE id = ?
	`, name, newCardBytes, newSuspBytes, newHistBytes, time.Now().UTC(), characterID)
	return err
}

func (r *TiDBMessageRepository) SaveNPCKnowledge(ctx context.Context, fact domain.NPCKnowledgeFact) error {
	if fact.ID == "" {
		fact.ID = domain.NewULID()
	}
	learnedAt, err := time.Parse(time.RFC3339Nano, fact.LearnedAt)
	if err != nil {
		learnedAt = time.Now().UTC()
	}
	var starJSON []byte
	starTs := fact.LearnedStarTimestamp
	if fact.LearnedStarTime != nil {
		norm := fact.LearnedStarTime.Normalize()
		starJSON, _ = json.Marshal(norm)
		if starTs == 0 {
			starTs = norm.ToTimestamp()
		}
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

	worldID := fact.WorldID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	visibility := fact.Visibility
	if visibility == "" {
		visibility = domain.KnowledgeVisibilityCharacter
	}

	dupRows, err := r.db.QueryContext(ctx, `
		SELECT COALESCE(world_id, 'world_medieval'), npc_id, target_character_id, COALESCE(visibility, 'character'),
		       fact_category, fact_content, source_type, COALESCE(is_suspected, 0)
		FROM npc_character_knowledge
		WHERE world_id = ? AND npc_id = ? AND target_character_id = ? AND COALESCE(visibility, 'character') = ?
		  AND fact_category = ? AND source_type = ? AND COALESCE(is_suspected, 0) = ?
		ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
		LIMIT 100
	`, worldID, fact.NPCID, fact.TargetCharID, visibility, fact.FactCategory, fact.SourceType, fact.IsSuspected)
	if err == nil {
		var existing []domain.NPCKnowledgeFact
		for dupRows.Next() {
			var ef domain.NPCKnowledgeFact
			if scanErr := dupRows.Scan(
				&ef.WorldID, &ef.NPCID, &ef.TargetCharID, &ef.Visibility,
				&ef.FactCategory, &ef.FactContent, &ef.SourceType, &ef.IsSuspected,
			); scanErr == nil {
				existing = append(existing, ef)
			}
		}
		_ = dupRows.Close()
		if domain.IsDuplicateNPCKnowledgeFact(existing, fact) {
			return nil
		}
	}

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO npc_character_knowledge (
			id, world_id, npc_id, target_character_id, visibility, fact_category, fact_content,
			source_type, source_actor_id, source_actor_name, room_id, learned_at,
			learned_star_time, learned_star_timestamp, is_suspected, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, fact.ID, worldID, fact.NPCID, fact.TargetCharID, visibility, fact.FactCategory, fact.FactContent,
		fact.SourceType, actorID, fact.SourceActorName, roomID, learnedAt,
		nullableBytes(starJSON), starTs, fact.IsSuspected, now, now)
	return err
}

func (r *TiDBMessageRepository) ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error) {
	return r.ListNPCKnowledgeInWorld(ctx, domain.DefaultWorldID, npcID, targetCharacterID, asOfStarTimestamp)
}

func (r *TiDBMessageRepository) ListNPCKnowledgeInWorld(ctx context.Context, worldID, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}

	var (
		rows *sql.Rows
		err  error
	)
	const cols = `id, COALESCE(world_id, 'world_medieval') AS world_id, npc_id, target_character_id, COALESCE(visibility, 'character') AS visibility,
			       fact_category, fact_content, source_type, COALESCE(source_actor_id, '') AS source_actor_id, source_actor_name,
			       COALESCE(room_id, '') AS room_id, learned_at, learned_star_time, COALESCE(learned_star_timestamp, 0) AS learned_star_timestamp, COALESCE(is_suspected, 0) AS is_suspected`
	if asOfStarTimestamp > 0 {
		rows, err = r.db.QueryContext(ctx, `
			(SELECT `+cols+`
			FROM npc_character_knowledge
			WHERE world_id = ? AND npc_id = ? AND (target_character_id = ? OR visibility = 'world') AND (learned_star_timestamp = 0 OR learned_star_timestamp <= ?)
			  AND (fact_category IN ('identity', 'suspicion') OR COALESCE(is_suspected, 0) = 1)
			ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
			LIMIT 40)
			UNION ALL
			(SELECT `+cols+`
			FROM npc_character_knowledge
			WHERE world_id = ? AND npc_id = ? AND (target_character_id = ? OR visibility = 'world') AND (learned_star_timestamp = 0 OR learned_star_timestamp <= ?)
			  AND fact_category NOT IN ('identity', 'suspicion') AND COALESCE(is_suspected, 0) = 0
			ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
			LIMIT 40)
		`, worldID, npcID, targetCharacterID, asOfStarTimestamp, worldID, npcID, targetCharacterID, asOfStarTimestamp)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			(SELECT `+cols+`
			FROM npc_character_knowledge
			WHERE world_id = ? AND npc_id = ? AND (target_character_id = ? OR visibility = 'world')
			  AND (fact_category IN ('identity', 'suspicion') OR COALESCE(is_suspected, 0) = 1)
			ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
			LIMIT 40)
			UNION ALL
			(SELECT `+cols+`
			FROM npc_character_knowledge
			WHERE world_id = ? AND npc_id = ? AND (target_character_id = ? OR visibility = 'world')
			  AND fact_category NOT IN ('identity', 'suspicion') AND COALESCE(is_suspected, 0) = 0
			ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
			LIMIT 40)
		`, worldID, npcID, targetCharacterID, worldID, npcID, targetCharacterID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var facts []domain.NPCKnowledgeFact
	for rows.Next() {
		var (
			f         domain.NPCKnowledgeFact
			learnedAt time.Time
			starRaw   []byte
		)
		if err := rows.Scan(
			&f.ID,
			&f.WorldID,
			&f.NPCID,
			&f.TargetCharID,
			&f.Visibility,
			&f.FactCategory,
			&f.FactContent,
			&f.SourceType,
			&f.SourceActorID,
			&f.SourceActorName,
			&f.RoomID,
			&learnedAt,
			&starRaw,
			&f.LearnedStarTimestamp,
			&f.IsSuspected,
		); err != nil {
			return nil, err
		}
		f.LearnedAt = learnedAt.UTC().Format(time.RFC3339)
		if len(starRaw) > 0 {
			var st domain.StarTime
			if json.Unmarshal(starRaw, &st) == nil {
				norm := st.Normalize()
				f.LearnedStarTime = &norm
			}
		}
		facts = append(facts, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(facts, func(i, j int) bool {
		if facts[i].LearnedStarTimestamp != facts[j].LearnedStarTimestamp {
			return facts[i].LearnedStarTimestamp > facts[j].LearnedStarTimestamp
		}
		if facts[i].LearnedAt != facts[j].LearnedAt {
			return facts[i].LearnedAt > facts[j].LearnedAt
		}
		return facts[i].ID > facts[j].ID
	})
	return facts, nil
}

func (r *TiDBMessageRepository) GetRoomScene(ctx context.Context, roomID string) (*domain.SceneSnapshot, error) {
	var (
		worldID    string
		regionID   string
		calendarID string
		location   string
		weather    string
		timeOfDay  string
		year       int
		month      int
		day        int
		hour       int
		minute     int
		atmosphere string
		calName    string
		calOffset  int
		regionName string
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT COALESCE(rm.world_id, 'world_medieval'),
		       COALESCE(rm.region_id, ''),
		       COALESCE(rm.calendar_id, ''),
		       rm.location, rm.weather, rm.time_of_day,
		       COALESCE(rm.game_year, 1100), COALESCE(rm.game_month, 1), COALESCE(rm.game_day, 1),
		       COALESCE(rm.game_hour, 18), COALESCE(rm.game_minute, 30),
		       rm.atmosphere,
		       COALESCE(c.era_label, ''),
		       COALESCE(c.year_offset, 0),
		       COALESCE(rg.name, '')
		FROM rooms rm
		LEFT JOIN calendars c ON c.id = rm.calendar_id
		LEFT JOIN regions rg ON rg.id = rm.region_id
		WHERE rm.id = ?
		LIMIT 1
	`, roomID).Scan(&worldID, &regionID, &calendarID, &location, &weather, &timeOfDay, &year, &month, &day, &hour, &minute, &atmosphere, &calName, &calOffset, &regionName)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}

	st := domain.StarTime{Year: year, Month: month, Day: day, Hour: hour, Minute: minute}.Normalize()
	snap := domain.SceneSnapshot{
		WorldID:    worldID,
		Location:   location,
		Weather:    weather,
		TimeOfDay:  timeOfDay,
		Atmosphere: atmosphere,
		RegionID:   regionID,
		RegionName: regionName,
	}
	domain.SyncSceneCalendar(&snap, st, domain.CalendarConfig{
		ID:         calendarID,
		EraLabel:   calName,
		YearOffset: calOffset,
	})
	return &snap, nil
}

func (r *TiDBMessageRepository) SaveRoomScene(ctx context.Context, roomID string, scene domain.SceneSnapshot) error {
	st := domain.DefaultStarTime()
	if scene.StarTime != nil {
		st = scene.StarTime.Normalize()
	}
	worldID := scene.WorldID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	calID := scene.CalendarID
	regID := scene.RegionID
	now := time.Now().UTC()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO rooms (id, world_id, title, region_id, calendar_id, location, weather, time_of_day, game_year, game_month, game_day, game_hour, game_minute, atmosphere, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			world_id = VALUES(world_id),
			region_id = VALUES(region_id),
			calendar_id = VALUES(calendar_id),
			location = VALUES(location),
			weather = VALUES(weather),
			time_of_day = VALUES(time_of_day),
			game_year = VALUES(game_year),
			game_month = VALUES(game_month),
			game_day = VALUES(game_day),
			game_hour = VALUES(game_hour),
			game_minute = VALUES(game_minute),
			atmosphere = VALUES(atmosphere),
			updated_at = VALUES(updated_at)
	`, roomID, worldID, scene.Location, regID, calID, scene.Location, scene.Weather, st.TimeOfDay(),
		st.Year, st.Month, st.Day, st.Hour, st.Minute, scene.Atmosphere, now, now)
	return err
}

func (r *TiDBMessageRepository) ListRoomNPCs(ctx context.Context, roomID string) ([]domain.NPC, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT n.id, COALESCE(n.world_id, 'world_medieval'), COALESCE(n.canonical_name, ''), n.name, n.translations, n.aliases, COALESCE(n.race, ''),
		       COALESCE(n.gender, ''), COALESCE(n.body_type, ''), COALESCE(n.size_tier, 'medium'),
		       COALESCE(n.adult_height_cm, 0), COALESCE(n.adult_weight_kg, 0), n.base_attributes, n.appearance_profile,
		       COALESCE(n.base_allure, 0), COALESCE(n.base_presence, 0), COALESCE(n.base_threat, 0),
		       COALESCE(n.entity_kind, 'sentient'), COALESCE(n.can_speak, 1),
		       COALESCE(n.age_at_spawn, 0), COALESCE(n.birth_star_timestamp, 0), COALESCE(n.natural_lifespan_years, 0),
		       COALESCE(n.expected_death_star_timestamp, 0), COALESCE(n.death_star_timestamp, 0),
		       COALESCE(n.rpg_class, ''),
		       COALESCE(n.avatar_url, ''), n.persona_prompt, COALESCE(n.speaking_style, ''),
		       COALESCE(n.outward_demeanor, ''), COALESCE(n.inner_motivation, ''),
		       COALESCE(n.life_goal, ''), COALESCE(n.current_activity, ''), COALESCE(n.short_term_goal, ''), COALESCE(n.activity_state, ''), n.personality_profile,
		       COALESCE(n.surface_persona, ''), n.anomalies,
		       COALESCE(n.mobility, 'anchored'), COALESCE(n.companion_tier, ''), COALESCE(n.companion_purpose, ''), n.mobility_profile, n.active_time_slots, COALESCE(n.active_until_star_timestamp, 0),
		       COALESCE(n.home_location, ''),
		       COALESCE(n.appearance_summary, ''), COALESCE(n.appearance_seed_prompt, ''),
		       COALESCE(n.visual_seed, 0), COALESCE(n.is_dynamic, 0),
		       COALESCE(n.spawned_room_id, ''),
		       COALESCE(n.created_by_user_sub, ''), COALESCE(n.created_by_character_id, ''),
		       COALESCE(rn.location, COALESCE(n.home_location, '')),
		       COALESCE(rn.is_active, 1), COALESCE(rn.is_engaged, 0),
		       COALESCE(rn.mood, '平靜'), COALESCE(rn.discovered_star_timestamp, 0)
		FROM room_npcs rn
		INNER JOIN npcs n ON n.id = rn.npc_id
		WHERE rn.room_id = ?
		ORDER BY rn.created_at ASC, n.id ASC
	`, roomID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var npcs []domain.NPC
	for rows.Next() {
		var (
			npc             domain.NPC
			translationsRaw []byte
			aliasesRaw      []byte
			baseAttrsRaw    []byte
			appProfRaw      []byte
			canSpeakFlag    bool
			mobilityProfRaw []byte
			timeSlotsRaw    []byte
			profileRaw      []byte
			anomaliesRaw    []byte
			baseAllure      int
			basePresence    int
			baseThreat      int
		)
		if err := rows.Scan(
			&npc.ID,
			&npc.WorldID,
			&npc.CanonicalName,
			&npc.Name,
			&translationsRaw,
			&aliasesRaw,
			&npc.Race,
			&npc.Gender,
			&npc.BodyType,
			&npc.SizeTier,
			&npc.AdultHeightCM,
			&npc.AdultWeightKG,
			&baseAttrsRaw,
			&appProfRaw,
			&baseAllure,
			&basePresence,
			&baseThreat,
			&npc.EntityKind,
			&canSpeakFlag,
			&npc.AgeAtSpawn,
			&npc.BirthStarTimestamp,
			&npc.NaturalLifespanYears,
			&npc.ExpectedDeathStarTimestamp,
			&npc.DeathStarTimestamp,
			&npc.RPGClass,
			&npc.AvatarURL,
			&npc.PersonaPrompt,
			&npc.SpeakingStyle,
			&npc.OutwardDemeanor,
			&npc.InnerMotivation,
			&npc.LifeGoal,
			&npc.CurrentActivity,
			&npc.ShortTermGoal,
			&npc.ActivityState,
			&profileRaw,
			&npc.SurfacePersona,
			&anomaliesRaw,
			&npc.Mobility,
			&npc.CompanionTier,
			&npc.CompanionPurpose,
			&mobilityProfRaw,
			&timeSlotsRaw,
			&npc.ActiveUntilStarTimestamp,
			&npc.HomeLocation,
			&npc.AppearanceSummary,
			&npc.AppearanceSeedPrompt,
			&npc.VisualSeed,
			&npc.IsDynamic,
			&npc.SpawnedRoomID,
			&npc.CreatedByUserSub,
			&npc.CreatedByCharacterID,
			&npc.Location,
			&npc.IsActive,
			&npc.IsEngaged,
			&npc.Mood,
			&npc.DiscoveredStarTimestamp,
		); err != nil {
			return nil, err
		}
		if npc.EffectiveEntityKind() == domain.NPCEntityKindCreature {
			canSpeakFlag = false
		}
		npc.CanSpeak = domain.BoolPtr(canSpeakFlag)
		if baseAllure > 0 || basePresence > 0 || baseThreat > 0 {
			npc.CharmProfile = &domain.NPCCharmProfile{
				BaseAllure:   domain.ClampScore0To100(baseAllure),
				BasePresence: domain.ClampScore0To100(basePresence),
				BaseThreat:   domain.ClampScore0To100(baseThreat),
			}
		}
		if len(translationsRaw) > 0 {
			var trMap map[string]string
			if json.Unmarshal(translationsRaw, &trMap) == nil && len(trMap) > 0 {
				npc.Translations = trMap
			}
		}
		if len(aliasesRaw) > 0 {
			var al []string
			if json.Unmarshal(aliasesRaw, &al) == nil && len(al) > 0 {
				npc.Aliases = al
			}
		}
		if len(mobilityProfRaw) > 0 {
			var mp domain.MobilityProfile
			if json.Unmarshal(mobilityProfRaw, &mp) == nil && mp.BaseSpeedMPerMin > 0 {
				npc.MobilityProfile = &mp
			}
		}
		if len(timeSlotsRaw) > 0 {
			var slots []string
			if json.Unmarshal(timeSlotsRaw, &slots) == nil {
				npc.ActiveTimeSlots = slots
			}
		}
		if len(profileRaw) > 0 {
			var prof domain.NPCPersonalityProfile
			if json.Unmarshal(profileRaw, &prof) == nil {
				if npc.SurfacePersona != "" && prof.SurfacePersona == "" {
					prof.SurfacePersona = npc.SurfacePersona
				}
				prof.NormalizeDimensions()
				if npc.SurfacePersona == "" && prof.SurfacePersona != "" {
					npc.SurfacePersona = prof.SurfacePersona
				}
				npc.PersonalityProfile = &prof
			}
		}
		if len(anomaliesRaw) > 0 {
			var anomalies []domain.NPCAnomaly
			if json.Unmarshal(anomaliesRaw, &anomalies) == nil {
				npc.Anomalies = anomalies
			}
		}
		if len(baseAttrsRaw) > 0 {
			var ba domain.CoreAttributes
			if json.Unmarshal(baseAttrsRaw, &ba) == nil {
				npc.BaseAttributes = &ba
			}
		}
		if len(appProfRaw) > 0 {
			var ap domain.AppearanceProfile
			if json.Unmarshal(appProfRaw, &ap) == nil {
				npc.AppearanceProfile = &ap
			}
		}
		npcs = append(npcs, npc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(npcs) > 0 {
		ids := make([]string, 0, len(npcs))
		for _, n := range npcs {
			ids = append(ids, n.ID)
		}
		if avMap, aErr := r.ListNPCAvatarsBatch(ctx, ids, -1); aErr == nil {
			for i := range npcs {
				if list := avMap[npcs[i].ID]; len(list) > 0 {
					npcs[i].Avatars = list
				}
			}
		}
	}
	return npcs, nil
}

func (r *TiDBMessageRepository) UpsertRoomNPC(ctx context.Context, roomID string, npc domain.NPC) error {
	now := time.Now().UTC()
	surfacePersona := strings.TrimSpace(npc.SurfacePersona)
	if npc.PersonalityProfile != nil {
		prof := *npc.PersonalityProfile
		if surfacePersona != "" && prof.SurfacePersona == "" {
			prof.SurfacePersona = surfacePersona
		}
		prof.NormalizeDimensions()
		if surfacePersona == "" {
			surfacePersona = strings.TrimSpace(prof.SurfacePersona)
		}
		npc.PersonalityProfile = &prof
	}
	var profileBytes []byte
	if npc.PersonalityProfile != nil {
		profileBytes, _ = json.Marshal(npc.PersonalityProfile)
	}
	var anomaliesBytes []byte
	if len(npc.Anomalies) > 0 {
		anomaliesBytes, _ = json.Marshal(npc.Anomalies)
	}
	worldID := npc.WorldID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	race := npc.Race
	rpgClass := npc.RPGClass
	mobility := npc.Mobility
	if mobility == "" {
		mobility = domain.NPCMobilityAnchored
	}
	loc := npc.Location
	if loc == "" {
		loc = npc.HomeLocation
	}
	mood := npc.Mood
	if mood == "" {
		mood = "平靜"
	}

	var visualSeed any
	if npc.VisualSeed > 0 {
		visualSeed = npc.VisualSeed
	}
	var ageAtSpawn any
	if npc.AgeAtSpawn > 0 {
		ageAtSpawn = npc.AgeAtSpawn
	}
	var birthTs any
	if npc.BirthStarTimestamp != 0 {
		birthTs = npc.BirthStarTimestamp
	}
	var lifespanYears any
	if npc.NaturalLifespanYears > 0 {
		lifespanYears = npc.NaturalLifespanYears
	}
	var expectedDeathTs any
	if npc.ExpectedDeathStarTimestamp != 0 {
		expectedDeathTs = npc.ExpectedDeathStarTimestamp
	}
	var deathTs any
	if npc.DeathStarTimestamp != 0 {
		deathTs = npc.DeathStarTimestamp
	}

	var activeUntilTs any
	if npc.ActiveUntilStarTimestamp > 0 {
		activeUntilTs = npc.ActiveUntilStarTimestamp
	}
	var timeSlotsBytes []byte
	if len(npc.ActiveTimeSlots) > 0 {
		timeSlotsBytes, _ = json.Marshal(npc.ActiveTimeSlots)
	}
	var translationsBytes []byte
	if len(npc.Translations) > 0 {
		translationsBytes, _ = json.Marshal(npc.Translations)
	}
	var aliasesBytes []byte
	if len(npc.Aliases) > 0 {
		aliasesBytes, _ = json.Marshal(npc.Aliases)
	}
	entityKind := npc.EffectiveEntityKind()
	canSpeak := npc.CanSpeakDialogue()

	var baseAllure, basePresence, baseThreat any
	if npc.CharmProfile != nil {
		baseAllure = domain.ClampScore0To100(npc.CharmProfile.BaseAllure)
		basePresence = domain.ClampScore0To100(npc.CharmProfile.BasePresence)
		baseThreat = domain.ClampScore0To100(npc.CharmProfile.BaseThreat)
	}
	sizeTier := strings.TrimSpace(npc.SizeTier)
	if sizeTier != "" {
		sizeTier = domain.NormalizeSizeTier(sizeTier)
	}
	var mobilityProfBytes []byte
	if npc.MobilityProfile != nil {
		mobilityProfBytes, _ = json.Marshal(npc.MobilityProfile)
	}
	var adultHeightVal, adultWeightVal any
	if npc.AdultHeightCM > 0 {
		adultHeightVal = npc.AdultHeightCM
	}
	if npc.AdultWeightKG > 0 {
		adultWeightVal = npc.AdultWeightKG
	}
	var baseAttrsBytes, appProfileBytes []byte
	if npc.BaseAttributes != nil {
		baseAttrsBytes, _ = json.Marshal(npc.BaseAttributes)
	}
	if npc.AppearanceProfile != nil {
		appProfileBytes, _ = json.Marshal(npc.AppearanceProfile)
	}

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO npcs (
			id, world_id, canonical_name, name, translations, aliases, race, gender, body_type, size_tier, adult_height_cm, adult_weight_kg, base_attributes, appearance_profile, base_allure, base_presence, base_threat, entity_kind, can_speak, age_at_spawn, birth_star_timestamp, natural_lifespan_years, expected_death_star_timestamp, death_star_timestamp,
			rpg_class, persona_prompt, speaking_style, outward_demeanor, inner_motivation, life_goal, current_activity, short_term_goal, activity_state,
			personality_profile, surface_persona, anomalies, mobility, companion_tier, companion_purpose, mobility_profile, active_time_slots, active_until_star_timestamp, home_location, appearance_summary,
			appearance_seed_prompt, visual_seed,
			is_dynamic, spawned_room_id, created_by_user_sub, created_by_character_id, avatar_url, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			world_id = VALUES(world_id),
			canonical_name = COALESCE(NULLIF(VALUES(canonical_name), ''), canonical_name),
			name = VALUES(name),
			translations = COALESCE(VALUES(translations), translations),
			aliases = COALESCE(VALUES(aliases), aliases),
			race = VALUES(race),
			gender = COALESCE(NULLIF(VALUES(gender), ''), gender),
			body_type = COALESCE(NULLIF(VALUES(body_type), ''), body_type),
			size_tier = COALESCE(NULLIF(VALUES(size_tier), ''), size_tier),
			adult_height_cm = COALESCE(adult_height_cm, VALUES(adult_height_cm)),
			adult_weight_kg = COALESCE(adult_weight_kg, VALUES(adult_weight_kg)),
			base_attributes = COALESCE(base_attributes, VALUES(base_attributes)),
			appearance_profile = COALESCE(appearance_profile, VALUES(appearance_profile)),
			base_allure = COALESCE(VALUES(base_allure), base_allure),
			base_presence = COALESCE(VALUES(base_presence), base_presence),
			base_threat = COALESCE(VALUES(base_threat), base_threat),
			entity_kind = VALUES(entity_kind),
			can_speak = VALUES(can_speak),
			age_at_spawn = COALESCE(age_at_spawn, VALUES(age_at_spawn)),
			birth_star_timestamp = COALESCE(birth_star_timestamp, VALUES(birth_star_timestamp)),
			natural_lifespan_years = COALESCE(natural_lifespan_years, VALUES(natural_lifespan_years)),
			expected_death_star_timestamp = COALESCE(expected_death_star_timestamp, VALUES(expected_death_star_timestamp)),
			death_star_timestamp = COALESCE(VALUES(death_star_timestamp), death_star_timestamp),
			rpg_class = VALUES(rpg_class),
			persona_prompt = VALUES(persona_prompt),
			speaking_style = VALUES(speaking_style),
			outward_demeanor = COALESCE(NULLIF(VALUES(outward_demeanor), ''), outward_demeanor),
			inner_motivation = COALESCE(NULLIF(VALUES(inner_motivation), ''), inner_motivation),
			life_goal = VALUES(life_goal),
			current_activity = COALESCE(NULLIF(VALUES(current_activity), ''), current_activity),
			short_term_goal = COALESCE(NULLIF(VALUES(short_term_goal), ''), short_term_goal),
			activity_state = COALESCE(NULLIF(VALUES(activity_state), ''), activity_state),
			personality_profile = VALUES(personality_profile),
			surface_persona = COALESCE(NULLIF(VALUES(surface_persona), ''), surface_persona),
			anomalies = COALESCE(VALUES(anomalies), anomalies),
			mobility = VALUES(mobility),
			companion_tier = COALESCE(NULLIF(VALUES(companion_tier), ''), companion_tier),
			companion_purpose = COALESCE(NULLIF(VALUES(companion_purpose), ''), companion_purpose),
			mobility_profile = COALESCE(VALUES(mobility_profile), mobility_profile),
			active_time_slots = COALESCE(VALUES(active_time_slots), active_time_slots),
			active_until_star_timestamp = COALESCE(VALUES(active_until_star_timestamp), active_until_star_timestamp),
			home_location = VALUES(home_location),
			appearance_summary = VALUES(appearance_summary),
			appearance_seed_prompt = COALESCE(NULLIF(appearance_seed_prompt, ''), VALUES(appearance_seed_prompt)),
			visual_seed = COALESCE(visual_seed, VALUES(visual_seed)),
			updated_at = VALUES(updated_at)
	`, npc.ID, worldID, nullableStr(npc.CanonicalName), npc.Name, nullableBytes(translationsBytes), nullableBytes(aliasesBytes), race,
		nullableStr(npc.Gender), nullableStr(npc.BodyType), nullableStr(sizeTier), adultHeightVal, adultWeightVal, nullableBytes(baseAttrsBytes), nullableBytes(appProfileBytes), baseAllure, basePresence, baseThreat,
		entityKind, canSpeak, ageAtSpawn, birthTs, lifespanYears, expectedDeathTs, deathTs,
		rpgClass, npc.PersonaPrompt, npc.SpeakingStyle, nullableStr(npc.OutwardDemeanor), nullableStr(npc.InnerMotivation), nullableStr(npc.LifeGoal), nullableStr(npc.CurrentActivity), nullableStr(npc.ShortTermGoal), nullableStr(npc.ActivityState),
		nullableBytes(profileBytes), nullableStr(surfacePersona), nullableBytes(anomaliesBytes), mobility, nullableStr(npc.CompanionTier), nullableStr(npc.CompanionPurpose), nullableBytes(mobilityProfBytes), nullableBytes(timeSlotsBytes), activeUntilTs, nullableStr(npc.HomeLocation), nullableStr(npc.AppearanceSummary),
		nullableStr(npc.AppearanceSeedPrompt), visualSeed,
		npc.IsDynamic, nullableStr(npc.SpawnedRoomID), nullableStr(npc.CreatedByUserSub), nullableStr(npc.CreatedByCharacterID), nullableStr(npc.AvatarURL), now, now)
	if err != nil {
		return err
	}

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO room_npcs (
			room_id, world_id, npc_id, location, is_active, is_engaged, mood, discovered_star_timestamp, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			world_id = VALUES(world_id),
			location = VALUES(location),
			is_active = VALUES(is_active),
			is_engaged = VALUES(is_engaged),
			mood = VALUES(mood),
			updated_at = VALUES(updated_at)
	`, roomID, worldID, npc.ID, loc, npc.IsActive, npc.IsEngaged, mood, npc.DiscoveredStarTimestamp, now, now)
	return err
}

func (r *TiDBMessageRepository) SaveRoomNPCStates(ctx context.Context, roomID string, npcs []domain.NPC) error {
	var errs []error
	for _, npc := range npcs {
		if err := r.UpsertRoomNPC(ctx, roomID, npc); err != nil {
			errs = append(errs, fmt.Errorf("npc %s: %w", npc.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (r *TiDBMessageRepository) UpdateNPCAnomalies(ctx context.Context, npcID string, anomalies []domain.NPCAnomaly) error {
	if npcID == "" {
		return nil
	}
	var raw []byte
	if len(anomalies) > 0 {
		raw, _ = json.Marshal(anomalies)
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE npcs SET anomalies = ?, updated_at = ? WHERE id = ?
	`, nullableBytes(raw), time.Now().UTC(), npcID)
	return err
}

func (r *TiDBMessageRepository) GetRelationship(ctx context.Context, worldID, npcID, targetCharacterID string) (*domain.NPCPlayerRelationship, error) {
	return r.GetRelationshipByTarget(ctx, worldID, npcID, domain.RelTargetCharacter, targetCharacterID)
}

func (r *TiDBMessageRepository) GetRelationshipByTarget(ctx context.Context, worldID, npcID, targetType, targetID string) (*domain.NPCPlayerRelationship, error) {
	if npcID == "" || targetID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if targetType == "" {
		targetType = domain.RelTargetCharacter
	}
	var (
		rel     domain.NPCPlayerRelationship
		tagsRaw []byte
		thRaw   []byte
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, npc_id, COALESCE(target_type, 'character'), target_character_id,
		       COALESCE(acquaintance_status, 'stranger'), COALESCE(affinity, 0), COALESCE(trust, 0),
		       COALESCE(evaluation_summary, ''), COALESCE(short_term_agenda, ''), COALESCE(pending_hook, ''),
		       COALESCE(pending_debt, 0), COALESCE(pending_debt_currency_id, ''),
		       impression_tags, recent_thoughts, COALESCE(last_interaction_star_timestamp, 0)
		FROM npc_player_relationships
		WHERE world_id = ? AND npc_id = ? AND target_type = ? AND target_character_id = ?
		LIMIT 1
	`, worldID, npcID, targetType, targetID).Scan(
		&rel.ID, &rel.WorldID, &rel.NPCID, &rel.TargetType, &rel.TargetCharacterID,
		&rel.AcquaintanceStatus, &rel.Affinity, &rel.Trust,
		&rel.EvaluationSummary, &rel.ShortTermAgenda, &rel.PendingHook,
		&rel.PendingDebt, &rel.PendingDebtCurrencyID,
		&tagsRaw, &thRaw, &rel.LastInteractionStarTimestamp,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(tagsRaw) > 0 {
		_ = json.Unmarshal(tagsRaw, &rel.ImpressionTags)
	}
	if len(thRaw) > 0 {
		_ = json.Unmarshal(thRaw, &rel.RecentThoughts)
	}
	rel.Affinity = domain.ClampAffinity(rel.Affinity)
	rel.Trust = domain.ClampTrust(rel.Trust)
	return &rel, nil
}

func (r *TiDBMessageRepository) ListNPCToNPCRelationships(ctx context.Context, worldID string, npcIDs []string) ([]domain.NPCPlayerRelationship, error) {
	if len(npcIDs) == 0 {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	placeholders := make([]string, 0, len(npcIDs))
	args := make([]any, 0, 1+len(npcIDs)*2)
	args = append(args, worldID)
	for _, id := range npcIDs {
		if id != "" {
			placeholders = append(placeholders, "?")
			args = append(args, id)
		}
	}
	if len(placeholders) == 0 {
		return nil, nil
	}
	for _, id := range npcIDs {
		if id != "" {
			args = append(args, id)
		}
	}
	inClause := strings.Join(placeholders, ", ")
	rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`
		SELECT id, world_id, npc_id, COALESCE(target_type, 'npc'), target_character_id,
		       COALESCE(acquaintance_status, 'stranger'), COALESCE(affinity, 0), COALESCE(trust, 0),
		       COALESCE(evaluation_summary, ''), COALESCE(short_term_agenda, ''), COALESCE(pending_hook, ''),
		       COALESCE(pending_debt, 0), COALESCE(pending_debt_currency_id, ''),
		       impression_tags, recent_thoughts, COALESCE(last_interaction_star_timestamp, 0)
		FROM npc_player_relationships
		WHERE world_id = ? AND target_type = 'npc' AND npc_id IN (%s) AND target_character_id IN (%s)
		ORDER BY npc_id ASC, target_character_id ASC
	`, inClause, inClause), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.NPCPlayerRelationship
	for rows.Next() {
		var (
			rel     domain.NPCPlayerRelationship
			tagsRaw []byte
			thRaw   []byte
		)
		if err := rows.Scan(
			&rel.ID, &rel.WorldID, &rel.NPCID, &rel.TargetType, &rel.TargetCharacterID,
			&rel.AcquaintanceStatus, &rel.Affinity, &rel.Trust,
			&rel.EvaluationSummary, &rel.ShortTermAgenda, &rel.PendingHook,
			&rel.PendingDebt, &rel.PendingDebtCurrencyID,
			&tagsRaw, &thRaw, &rel.LastInteractionStarTimestamp,
		); err != nil {
			return nil, err
		}
		if len(tagsRaw) > 0 {
			_ = json.Unmarshal(tagsRaw, &rel.ImpressionTags)
		}
		if len(thRaw) > 0 {
			_ = json.Unmarshal(thRaw, &rel.RecentThoughts)
		}
		rel.Affinity = domain.ClampAffinity(rel.Affinity)
		rel.Trust = domain.ClampTrust(rel.Trust)
		out = append(out, rel)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) UpsertRelationship(ctx context.Context, rel domain.NPCPlayerRelationship) error {
	if rel.NPCID == "" || rel.TargetCharacterID == "" {
		return nil
	}
	if rel.WorldID == "" {
		rel.WorldID = domain.DefaultWorldID
	}
	if rel.TargetType == "" {
		rel.TargetType = domain.RelTargetCharacter
	}
	if rel.ID == "" {
		rel.ID = domain.NewULID()
	}
	if rel.AcquaintanceStatus == "" {
		rel.AcquaintanceStatus = domain.AcquaintanceStranger
	}
	rel.Affinity = domain.ClampAffinity(rel.Affinity)
	rel.Trust = domain.ClampTrust(rel.Trust)
	if len(rel.RecentThoughts) > domain.MaxRecentThoughts {
		rel.RecentThoughts = rel.RecentThoughts[len(rel.RecentThoughts)-domain.MaxRecentThoughts:]
	}
	tagsBytes, _ := json.Marshal(rel.ImpressionTags)
	thBytes, _ := json.Marshal(rel.RecentThoughts)
	now := time.Now().UTC()

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO npc_player_relationships (
			id, world_id, npc_id, target_type, target_character_id, acquaintance_status, affinity, trust,
			evaluation_summary, short_term_agenda, pending_hook, pending_debt, pending_debt_currency_id,
			impression_tags, recent_thoughts, last_interaction_star_timestamp, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			acquaintance_status = VALUES(acquaintance_status),
			affinity = VALUES(affinity),
			trust = VALUES(trust),
			evaluation_summary = VALUES(evaluation_summary),
			short_term_agenda = VALUES(short_term_agenda),
			pending_hook = VALUES(pending_hook),
			pending_debt = VALUES(pending_debt),
			pending_debt_currency_id = VALUES(pending_debt_currency_id),
			impression_tags = VALUES(impression_tags),
			recent_thoughts = VALUES(recent_thoughts),
			last_interaction_star_timestamp = VALUES(last_interaction_star_timestamp),
			updated_at = VALUES(updated_at)
	`, rel.ID, rel.WorldID, rel.NPCID, rel.TargetType, rel.TargetCharacterID, rel.AcquaintanceStatus, rel.Affinity, rel.Trust,
		nullableStr(rel.EvaluationSummary), nullableStr(rel.ShortTermAgenda), nullableStr(rel.PendingHook), rel.PendingDebt, nullableStr(rel.PendingDebtCurrencyID),
		nullableBytes(tagsBytes), nullableBytes(thBytes), rel.LastInteractionStarTimestamp, now, now)
	return err
}

func (r *TiDBMessageRepository) UpdateRelationshipDelta(
	ctx context.Context,
	worldID, npcID, targetCharacterID string,
	affinityDelta int,
	impressionTags []string,
	thought string,
	acquaintanceStatus string,
	starTs int64,
) (*domain.NPCPlayerRelationship, error) {
	return r.ApplyRelationshipEvaluation(ctx, RelationshipEvaluationUpdate{
		WorldID:            worldID,
		NPCID:              npcID,
		TargetType:         domain.RelTargetCharacter,
		TargetID:           targetCharacterID,
		AffinityDelta:      affinityDelta,
		ImpressionTags:     impressionTags,
		Thought:            thought,
		AcquaintanceStatus: acquaintanceStatus,
		StarTimestamp:      starTs,
	})
}

func (r *TiDBMessageRepository) ApplyRelationshipEvaluation(ctx context.Context, req RelationshipEvaluationUpdate) (*domain.NPCPlayerRelationship, error) {
	if req.NPCID == "" || req.TargetID == "" {
		return nil, nil
	}
	worldID := req.WorldID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	targetType := req.TargetType
	if targetType == "" {
		targetType = domain.RelTargetCharacter
	}
	existing, err := r.GetRelationshipByTarget(ctx, worldID, req.NPCID, targetType, req.TargetID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		existing = &domain.NPCPlayerRelationship{
			ID:                 domain.NewULID(),
			WorldID:            worldID,
			NPCID:              req.NPCID,
			TargetType:         targetType,
			TargetCharacterID:  req.TargetID,
			AcquaintanceStatus: domain.AcquaintanceStranger,
		}
	}
	existing.TargetType = targetType
	existing.Affinity = domain.ClampAffinity(existing.Affinity + domain.ClampAffinityDelta(req.AffinityDelta))
	existing.Trust = domain.ClampTrust(existing.Trust + domain.ClampTrustDelta(req.TrustDelta))
	if req.AcquaintanceStatus != "" {
		existing.AcquaintanceStatus = req.AcquaintanceStatus
	} else {
		existing.AcquaintanceStatus = domain.DeriveAcquaintanceStatus(existing.AcquaintanceStatus, existing.Affinity)
	}
	if strings.TrimSpace(req.EvaluationSummary) != "" {
		existing.EvaluationSummary = strings.TrimSpace(req.EvaluationSummary)
	}
	if req.ShortTermAgenda != nil {
		existing.ShortTermAgenda = strings.TrimSpace(*req.ShortTermAgenda)
	}
	if req.PendingHook != nil {
		existing.PendingHook = strings.TrimSpace(*req.PendingHook)
	}
	if req.ClearPendingDebt {
		existing.PendingDebt = 0
		existing.PendingDebtCurrencyID = ""
	} else if req.PendingDebtDelta != 0 {
		existing.PendingDebt += req.PendingDebtDelta
		if existing.PendingDebt <= 0 {
			existing.PendingDebt = 0
			existing.PendingDebtCurrencyID = ""
		} else if strings.TrimSpace(req.PendingDebtCurrencyID) != "" {
			existing.PendingDebtCurrencyID = strings.TrimSpace(req.PendingDebtCurrencyID)
		}
	}
	existing.ImpressionTags = mergeUniqueTags(existing.ImpressionTags, req.ImpressionTags, 8)
	existing.RecentThoughts = domain.AppendRecentThought(existing.RecentThoughts, req.Thought)
	if req.StarTimestamp > 0 {
		existing.LastInteractionStarTimestamp = req.StarTimestamp
	}
	if err := r.UpsertRelationship(ctx, *existing); err != nil {
		return nil, err
	}
	return existing, nil
}

func (r *TiDBMessageRepository) GetMemorySummary(ctx context.Context, worldID, npcID, targetCharacterID string) (*domain.NPCMemorySummary, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var (
		mem       domain.NPCMemorySummary
		eventsRaw []byte
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, npc_id, target_character_id, COALESCE(summary, ''), recent_events,
		       COALESCE(recent_window_size, 8), COALESCE(summarized_up_to_message_id, ''), COALESCE(summarized_up_to_star_timestamp, 0)
		FROM npc_memory_summaries
		WHERE world_id = ? AND npc_id = ? AND target_character_id = ?
		LIMIT 1
	`, worldID, npcID, targetCharacterID).Scan(
		&mem.ID, &mem.WorldID, &mem.NPCID, &mem.TargetCharacterID,
		&mem.Summary, &eventsRaw, &mem.RecentWindowSize, &mem.SummarizedUpToMessageID, &mem.SummarizedUpToStarTimestamp,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	mem.RecentWindowSize = domain.NormalizeRecentWindowSize(mem.RecentWindowSize)
	if len(eventsRaw) > 0 {
		_ = json.Unmarshal(eventsRaw, &mem.RecentEvents)
	}
	return &mem, nil
}

func (r *TiDBMessageRepository) SaveMemorySummary(ctx context.Context, mem domain.NPCMemorySummary) error {
	if mem.NPCID == "" || mem.TargetCharacterID == "" {
		return nil
	}
	if mem.WorldID == "" {
		mem.WorldID = domain.DefaultWorldID
	}
	if mem.ID == "" {
		mem.ID = domain.NewULID()
	}
	mem.RecentWindowSize = domain.NormalizeRecentWindowSize(mem.RecentWindowSize)
	eventsBytes, _ := json.Marshal(mem.RecentEvents)
	now := time.Now().UTC()

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO npc_memory_summaries (
			id, world_id, npc_id, target_character_id, summary, recent_events,
			recent_window_size, summarized_up_to_message_id, summarized_up_to_star_timestamp, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			summary = VALUES(summary),
			recent_events = VALUES(recent_events),
			recent_window_size = VALUES(recent_window_size),
			summarized_up_to_message_id = VALUES(summarized_up_to_message_id),
			summarized_up_to_star_timestamp = VALUES(summarized_up_to_star_timestamp),
			updated_at = VALUES(updated_at)
	`, mem.ID, mem.WorldID, mem.NPCID, mem.TargetCharacterID, nullableStr(mem.Summary), nullableBytes(eventsBytes),
		mem.RecentWindowSize, nullableStr(mem.SummarizedUpToMessageID), mem.SummarizedUpToStarTimestamp, now, now)
	return err
}

func (r *TiDBMessageRepository) ListActorAvatars(ctx context.Context, actorType, actorID string, maxStarTimestamp int64) ([]domain.ActorAvatar, error) {
	if actorID == "" {
		return nil, nil
	}
	m, err := r.ListActorAvatarsBatch(ctx, actorType, []string{actorID}, maxStarTimestamp)
	if err != nil {
		return nil, err
	}
	return m[actorID], nil
}

func (r *TiDBMessageRepository) ListActorAvatarsBatch(ctx context.Context, actorType string, actorIDs []string, maxStarTimestamp int64) (map[string][]domain.ActorAvatar, error) {
	out := make(map[string][]domain.ActorAvatar)
	if len(actorIDs) == 0 {
		return out, nil
	}
	cleanType := strings.TrimSpace(actorType)
	if cleanType == "" {
		cleanType = domain.ActorTypeNPC
	}
	placeholders := make([]string, 0, len(actorIDs))
	args := make([]any, 0, len(actorIDs)+2)
	args = append(args, cleanType)
	for _, id := range actorIDs {
		if id == "" {
			continue
		}
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	if len(placeholders) == 0 {
		return out, nil
	}

	whereClause := fmt.Sprintf("actor_type = ? AND actor_id IN (%s)", strings.Join(placeholders, ","))
	if maxStarTimestamp >= 0 {
		whereClause += " AND effective_star_timestamp <= ?"
		args = append(args, maxStarTimestamp)
	}

	q := fmt.Sprintf(`
		SELECT id, COALESCE(world_id, 'world_medieval'), actor_type, actor_id, effective_star_time, COALESCE(effective_star_timestamp, 0),
		       image_url, COALESCE(visual_prompt, ''), COALESCE(appearance_delta, ''),
		       COALESCE(trigger_reason, 'initial_spawn'), COALESCE(source_message_id, ''), created_at
		FROM actor_avatars
		WHERE %s
		ORDER BY effective_star_timestamp ASC, created_at ASC, id ASC
	`, whereClause)

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			av        domain.ActorAvatar
			starRaw   []byte
			createdAt time.Time
		)
		if err := rows.Scan(
			&av.ID,
			&av.WorldID,
			&av.ActorType,
			&av.ActorID,
			&starRaw,
			&av.EffectiveStarTimestamp,
			&av.ImageURL,
			&av.VisualPrompt,
			&av.AppearanceDelta,
			&av.TriggerReason,
			&av.SourceMessageID,
			&createdAt,
		); err != nil {
			return nil, err
		}
		if av.ActorType == domain.ActorTypeNPC {
			av.NPCID = av.ActorID
		}
		if len(starRaw) > 0 {
			var st domain.StarTime
			if json.Unmarshal(starRaw, &st) == nil {
				norm := st.Normalize()
				av.EffectiveStarTime = &norm
			}
		}
		av.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		out[av.ActorID] = append(out[av.ActorID], av)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) AppendActorAvatar(ctx context.Context, avatar domain.ActorAvatar) error {
	actorType := strings.TrimSpace(avatar.ActorType)
	if actorType == "" {
		actorType = domain.ActorTypeNPC
	}
	actorID := strings.TrimSpace(avatar.ActorID)
	if actorID == "" {
		actorID = strings.TrimSpace(avatar.NPCID)
	}
	if actorID == "" || avatar.ImageURL == "" {
		return nil
	}
	if avatar.ID == "" {
		avatar.ID = domain.NewULID()
	}
	var starJSON []byte
	starTs := avatar.EffectiveStarTimestamp
	if avatar.EffectiveStarTime != nil {
		norm := avatar.EffectiveStarTime.Normalize()
		starJSON, _ = json.Marshal(norm)
		if starTs == 0 {
			starTs = norm.ToTimestamp()
		}
	}
	reason := avatar.TriggerReason
	if reason == "" {
		reason = domain.AvatarTriggerInitialSpawn
	}
	createdAt := time.Now().UTC()
	if avatar.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, avatar.CreatedAt); err == nil {
			createdAt = parsed
		}
	}

	delta := strings.TrimSpace(avatar.AppearanceDelta)
	if runes := []rune(delta); len(runes) > 255 {
		delta = string(runes[:255])
	}

	worldID := avatar.WorldID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO actor_avatars (
			id, world_id, actor_type, actor_id, effective_star_time, effective_star_timestamp,
			image_url, visual_prompt, appearance_delta, trigger_reason, source_message_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			image_url = VALUES(image_url)
	`, avatar.ID, worldID, actorType, actorID, nullableBytes(starJSON), starTs,
		avatar.ImageURL, nullableStr(avatar.VisualPrompt), nullableStr(delta),
		reason, nullableStr(avatar.SourceMessageID), createdAt)
	if err != nil {
		return err
	}

	if actorType == domain.ActorTypeNPC {
		_, _ = r.db.ExecContext(ctx, `
			UPDATE npcs SET avatar_url = ?, updated_at = ? WHERE id = ? AND (avatar_url IS NULL OR avatar_url = '')
		`, avatar.ImageURL, createdAt, actorID)
	} else if actorType == domain.ActorTypeCharacter {
		_, _ = r.db.ExecContext(ctx, `
			UPDATE player_characters SET avatar_url = ?, updated_at = ? WHERE id = ?
		`, avatar.ImageURL, createdAt, actorID)
	}
	return nil
}

func (r *TiDBMessageRepository) UpdateActorVisualSeed(ctx context.Context, actorType, actorID, appearanceSeedPrompt string, visualSeed int64) error {
	if actorID == "" {
		return nil
	}
	if actorType == "" {
		actorType = domain.ActorTypeNPC
	}
	var seedParam any
	if visualSeed > 0 {
		seedParam = visualSeed
	}
	if actorType == domain.ActorTypeCharacter {
		_, err := r.db.ExecContext(ctx, `
			UPDATE player_characters
			SET appearance_seed_prompt = COALESCE(NULLIF(appearance_seed_prompt, ''), ?),
			    visual_seed = COALESCE(visual_seed, ?),
			    updated_at = ?
			WHERE id = ?
		`, nullableStr(appearanceSeedPrompt), seedParam, time.Now().UTC(), actorID)
		return err
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE npcs
		SET appearance_seed_prompt = COALESCE(NULLIF(appearance_seed_prompt, ''), ?),
		    visual_seed = COALESCE(visual_seed, ?),
		    updated_at = ?
		WHERE id = ?
	`, nullableStr(appearanceSeedPrompt), seedParam, time.Now().UTC(), actorID)
	return err
}

func (r *TiDBMessageRepository) ListNPCAvatars(ctx context.Context, npcID string, maxStarTimestamp int64) ([]domain.ActorAvatar, error) {
	return r.ListActorAvatars(ctx, domain.ActorTypeNPC, npcID, maxStarTimestamp)
}

func (r *TiDBMessageRepository) ListNPCAvatarsBatch(ctx context.Context, npcIDs []string, maxStarTimestamp int64) (map[string][]domain.ActorAvatar, error) {
	return r.ListActorAvatarsBatch(ctx, domain.ActorTypeNPC, npcIDs, maxStarTimestamp)
}

func (r *TiDBMessageRepository) AppendNPCAvatar(ctx context.Context, avatar domain.ActorAvatar) error {
	if avatar.ActorType == "" {
		avatar.ActorType = domain.ActorTypeNPC
	}
	if avatar.ActorID == "" {
		avatar.ActorID = avatar.NPCID
	}
	return r.AppendActorAvatar(ctx, avatar)
}

func (r *TiDBMessageRepository) UpdateNPCVisualSeed(ctx context.Context, npcID, appearanceSeedPrompt string, visualSeed int64) error {
	return r.UpdateActorVisualSeed(ctx, domain.ActorTypeNPC, npcID, appearanceSeedPrompt, visualSeed)
}

func (r *TiDBMessageRepository) GetWorldPack(ctx context.Context, worldID string) (*domain.WorldPack, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT id, name, COALESCE(display_name, name), slug, genre, COALESCE(description, ''), is_active,
		       COALESCE(default_locale, 'en'), COALESCE(localization_tone_prompt, ''),
		       COALESCE(default_actor_label, ''), COALESCE(default_actor_label_en, ''),
		       COALESCE(default_origin_label, ''), COALESCE(default_origin_label_en, ''),
		       COALESCE(default_room_id, ''),
		       genre_rules, calendar_config, races, occupation_baselines, starting_character_policy, visual_pipeline
		FROM worlds
		WHERE id = ?
		LIMIT 1
	`, worldID)

	wp, err := scanWorldPackRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return wp, nil
}

func (r *TiDBMessageRepository) ListWorldPacks(ctx context.Context) ([]domain.WorldPack, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, name, COALESCE(display_name, name), slug, genre, COALESCE(description, ''), is_active,
		       COALESCE(default_locale, 'en'), COALESCE(localization_tone_prompt, ''),
		       COALESCE(default_actor_label, ''), COALESCE(default_actor_label_en, ''),
		       COALESCE(default_origin_label, ''), COALESCE(default_origin_label_en, ''),
		       COALESCE(default_room_id, ''),
		       genre_rules, calendar_config, races, occupation_baselines, starting_character_policy, visual_pipeline
		FROM worlds
		WHERE is_active = 1
		ORDER BY id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.WorldPack
	for rows.Next() {
		wp, err := scanWorldPackRow(rows)
		if err != nil {
			return nil, err
		}
		if wp != nil {
			out = append(out, *wp)
		}
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) UpsertWorldPack(ctx context.Context, wp domain.WorldPack) error {
	if wp.ID == "" {
		return fmt.Errorf("world_id is required")
	}
	genreRulesJSON, _ := json.Marshal(wp.GenreRules)
	calJSON, _ := json.Marshal(wp.CalendarConfig)
	racesJSON, _ := json.Marshal(wp.Races)
	occJSON, _ := json.Marshal(wp.OccupationBaselines)
	policyJSON, _ := json.Marshal(wp.StartingCharacterPolicy)
	visualJSON, _ := json.Marshal(wp.VisualPipeline)
	now := time.Now().UTC()

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO worlds (
			id, name, display_name, slug, genre, description, is_active,
			default_locale, localization_tone_prompt,
			default_actor_label, default_actor_label_en,
			default_origin_label, default_origin_label_en,
			default_room_id,
			genre_rules, calendar_config, races, occupation_baselines, starting_character_policy, visual_pipeline,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			name = VALUES(name),
			display_name = VALUES(display_name),
			slug = VALUES(slug),
			genre = VALUES(genre),
			description = VALUES(description),
			is_active = VALUES(is_active),
			default_locale = VALUES(default_locale),
			localization_tone_prompt = VALUES(localization_tone_prompt),
			default_actor_label = VALUES(default_actor_label),
			default_actor_label_en = VALUES(default_actor_label_en),
			default_origin_label = VALUES(default_origin_label),
			default_origin_label_en = VALUES(default_origin_label_en),
			default_room_id = VALUES(default_room_id),
			genre_rules = VALUES(genre_rules),
			calendar_config = VALUES(calendar_config),
			races = VALUES(races),
			occupation_baselines = VALUES(occupation_baselines),
			starting_character_policy = VALUES(starting_character_policy),
			visual_pipeline = VALUES(visual_pipeline),
			updated_at = VALUES(updated_at)
	`, wp.ID, wp.Name, wp.DisplayName, wp.Slug, wp.Genre, nullableStr(wp.Description), wp.IsActive,
		fallbackStrRepo(wp.DefaultLocale, domain.DefaultLocale), wp.LocalizationTonePrompt,
		wp.DefaultActorLabel, wp.DefaultActorLabelEN, wp.DefaultOriginLabel, wp.DefaultOriginLabelEN,
		wp.DefaultRoomID, genreRulesJSON, calJSON, racesJSON, occJSON, policyJSON, visualJSON, now, now)
	return err
}

func scanWorldPackRow(scanner interface{ Scan(dest ...any) error }) (*domain.WorldPack, error) {
	var (
		wp         domain.WorldPack
		genreRaw   []byte
		calRaw     []byte
		racesRaw   []byte
		occRaw     []byte
		policyRaw  []byte
		visualRaw  []byte
	)
	if err := scanner.Scan(
		&wp.ID,
		&wp.Name,
		&wp.DisplayName,
		&wp.Slug,
		&wp.Genre,
		&wp.Description,
		&wp.IsActive,
		&wp.DefaultLocale,
		&wp.LocalizationTonePrompt,
		&wp.DefaultActorLabel,
		&wp.DefaultActorLabelEN,
		&wp.DefaultOriginLabel,
		&wp.DefaultOriginLabelEN,
		&wp.DefaultRoomID,
		&genreRaw,
		&calRaw,
		&racesRaw,
		&occRaw,
		&policyRaw,
		&visualRaw,
	); err != nil {
		return nil, err
	}
	if len(genreRaw) > 0 {
		_ = json.Unmarshal(genreRaw, &wp.GenreRules)
	}
	if len(calRaw) > 0 {
		_ = json.Unmarshal(calRaw, &wp.CalendarConfig)
	}
	if len(racesRaw) > 0 {
		_ = json.Unmarshal(racesRaw, &wp.Races)
	}
	if len(occRaw) > 0 {
		_ = json.Unmarshal(occRaw, &wp.OccupationBaselines)
	}
	if len(policyRaw) > 0 {
		_ = json.Unmarshal(policyRaw, &wp.StartingCharacterPolicy)
	}
	if len(visualRaw) > 0 {
		_ = json.Unmarshal(visualRaw, &wp.VisualPipeline)
	}
	return &wp, nil
}

func fallbackStrRepo(v, fb string) string {
	if strings.TrimSpace(v) == "" {
		return fb
	}
	return v
}

func nullableStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nullableBytes(b []byte) any {
	if len(b) == 0 {
		return nil
	}
	return b
}

func hasEntryVal(list domain.CardEntryList, val string) bool {
	for _, e := range list {
		if strings.EqualFold(e.Value, val) && e.Status != domain.CardStatusHistorical {
			return true
		}
	}
	return false
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

// SaveLLMLog persists an LLM debug trace entry into TiDB llm_logs (pruned after 7 days by laravel-api).
func (r *TiDBMessageRepository) SaveLLMLog(ctx context.Context, entry domain.LLMLogEntry) error {
	if r == nil || r.db == nil {
		return nil
	}
	id := entry.ID
	if id == "" {
		id = domain.NewULID()
	}
	worldID := entry.WorldID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	parseStatus := entry.ParseStatus
	if parseStatus == "" {
		parseStatus = "ok"
	}
	var metaJSON []byte
	if len(entry.Meta) > 0 {
		var err error
		metaJSON, err = json.Marshal(entry.Meta)
		if err != nil {
			metaJSON = nil
		}
	}
	createdAt, err := time.Parse(time.RFC3339Nano, entry.CreatedAt)
	if err != nil {
		createdAt = time.Now().UTC()
	}

	const q = `
		INSERT INTO llm_logs (id, world_id, room_id, role_type, entity_id, provider, model, prompt_text, raw_response, parse_status, error_message, duration_ms, meta, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	_, err = r.db.ExecContext(ctx, q,
		id,
		worldID,
		nullableStr(entry.RoomID),
		fallbackStrRepo(entry.RoleType, "unknown"),
		nullableStr(entry.EntityID),
		fallbackStrRepo(entry.Provider, "unknown"),
		fallbackStrRepo(entry.Model, "unknown"),
		nullableStr(entry.PromptText),
		nullableStr(entry.RawResponse),
		parseStatus,
		nullableStr(entry.ErrorMessage),
		entry.DurationMs,
		nullableBytes(metaJSON),
		createdAt,
	)
	return err
}

// ListEnabledLLMProviders returns enabled LLM providers ordered by sort_order ASC, id ASC.
func (r *TiDBMessageRepository) ListEnabledLLMProviders(ctx context.Context) ([]domain.LLMProviderConfig, error) {
	if r == nil || r.db == nil {
		return nil, nil
	}
	const q = `
		SELECT id, provider_key, display_name, tier, driver,
		       COALESCE(base_url, ''), COALESCE(base_url_env, ''), COALESCE(api_key_env, ''),
		       model, sort_order, is_enabled, COALESCE(timeout_sec, 0), COALESCE(cooldown_sec, 0), options
		FROM llm_providers
		WHERE is_enabled = 1
		ORDER BY sort_order ASC, id ASC
	`
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list enabled llm_providers: %w", err)
	}
	defer rows.Close()

	var out []domain.LLMProviderConfig
	for rows.Next() {
		var (
			p          domain.LLMProviderConfig
			optionsRaw []byte
		)
		if err := rows.Scan(
			&p.ID,
			&p.ProviderKey,
			&p.DisplayName,
			&p.Tier,
			&p.Driver,
			&p.BaseURL,
			&p.BaseURLEnv,
			&p.APIKeyEnv,
			&p.Model,
			&p.SortOrder,
			&p.IsEnabled,
			&p.TimeoutSec,
			&p.CooldownSec,
			&optionsRaw,
		); err != nil {
			return nil, fmt.Errorf("scan llm_providers row: %w", err)
		}
		if len(optionsRaw) > 0 {
			_ = json.Unmarshal(optionsRaw, &p.Options)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate llm_providers rows: %w", err)
	}
	return out, nil
}
