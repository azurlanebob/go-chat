package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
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
		if msg.StarTimestamp == 0 && msg.SceneSnapshot.StarTimestamp > 0 {
			msg.StarTimestamp = msg.SceneSnapshot.StarTimestamp
		}
	}

	const q = `
		INSERT INTO chat_messages (id, room_id, sender_type, sender_id, sender_name, character_id, content, attachment_url, scene_snapshot, star_timestamp, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`
	createdAt, err := time.Parse(time.RFC3339Nano, msg.CreatedAt)
	if err != nil {
		createdAt = time.Now().UTC()
	}

	var charID any
	if msg.CharacterID != "" {
		charID = msg.CharacterID
	}

	_, err = r.db.ExecContext(ctx, q,
		msg.ID,
		msg.RoomID,
		string(msg.SenderType),
		msg.SenderID,
		msg.SenderName,
		charID,
		msg.Content,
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
			SELECT id, room_id, sender_type, sender_id, sender_name, COALESCE(character_id, ''), content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
			FROM chat_messages
			WHERE room_id = ? AND id < ?
			ORDER BY id DESC
			LIMIT ?
		`, roomID, beforeID, limit+1)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, sender_type, sender_id, sender_name, COALESCE(character_id, ''), content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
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

func (r *TiDBMessageRepository) FetchMessagesByCausality(ctx context.Context, roomID string, maxStarTimestamp int64, limit int) ([]domain.Message, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if maxStarTimestamp > 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, sender_type, sender_id, sender_name, COALESCE(character_id, ''), content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
			FROM chat_messages
			WHERE room_id = ? AND (star_timestamp = 0 OR star_timestamp <= ?)
			ORDER BY id DESC
			LIMIT ?
		`, roomID, maxStarTimestamp, limit)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, room_id, sender_type, sender_id, sender_name, COALESCE(character_id, ''), content, attachment_url, scene_snapshot, COALESCE(star_timestamp, 0), created_at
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

func scanMessages(rows *sql.Rows) ([]domain.Message, error) {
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
			&msg.CharacterID,
			&msg.Content,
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
		id                 string
		name               string
		appearanceTemplate string
		visJSON            []byte
		cardJSON           []byte
		startJSON          []byte
		currJSON           []byte
		currTs             int64
		birthYear          int
		birthTs            int64
		age                int
	)
	err := r.db.QueryRowContext(ctx, `
		SELECT id, name, COALESCE(appearance_template, 'ordinary'), visibility_profile, identity_card,
		       starting_star_time, current_star_time, COALESCE(current_star_timestamp, 0),
		       COALESCE(birth_star_year, 1080), COALESCE(birth_star_timestamp, 0), COALESCE(age, 20)
		FROM player_characters
		WHERE id = ?
		LIMIT 1
	`, characterID).Scan(&id, &name, &appearanceTemplate, &visJSON, &cardJSON, &startJSON, &currJSON, &currTs, &birthYear, &birthTs, &age)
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

	return &domain.PlayerCharacterContext{
		ID:                   id,
		Name:                 name,
		AppearanceTemplate:   appearanceTemplate,
		Age:                  age,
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
		if !hasEntryVal(card.Titles, value) {
			card.Titles = append(card.Titles, domain.CardEntry{
				Value:            value,
				Status:           status,
				RecordedAt:       nowIso,
				RecordedStarTime: &norm,
				Note:             "自報稱呼",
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

	_, err = r.db.ExecContext(ctx, `
		INSERT INTO npc_character_knowledge (
			id, npc_id, target_character_id, fact_category, fact_content,
			source_type, source_actor_id, source_actor_name, room_id, learned_at,
			learned_star_time, learned_star_timestamp, is_suspected, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, fact.ID, fact.NPCID, fact.TargetCharID, fact.FactCategory, fact.FactContent,
		fact.SourceType, actorID, fact.SourceActorName, roomID, learnedAt,
		nullableBytes(starJSON), starTs, fact.IsSuspected, now, now)
	return err
}

func (r *TiDBMessageRepository) ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}

	var (
		rows *sql.Rows
		err  error
	)
	if asOfStarTimestamp > 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, npc_id, target_character_id, fact_category, fact_content, source_type, COALESCE(source_actor_id, ''), source_actor_name, COALESCE(room_id, ''), learned_at, learned_star_time, COALESCE(learned_star_timestamp, 0), COALESCE(is_suspected, 0)
			FROM npc_character_knowledge
			WHERE npc_id = ? AND target_character_id = ? AND (learned_star_timestamp = 0 OR learned_star_timestamp <= ?)
			ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
			LIMIT 40
		`, npcID, targetCharacterID, asOfStarTimestamp)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, npc_id, target_character_id, fact_category, fact_content, source_type, COALESCE(source_actor_id, ''), source_actor_name, COALESCE(room_id, ''), learned_at, learned_star_time, COALESCE(learned_star_timestamp, 0), COALESCE(is_suspected, 0)
			FROM npc_character_knowledge
			WHERE npc_id = ? AND target_character_id = ?
			ORDER BY learned_star_timestamp DESC, learned_at DESC, id DESC
			LIMIT 40
		`, npcID, targetCharacterID)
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
			&f.NPCID,
			&f.TargetCharID,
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
	return facts, rows.Err()
}

func (r *TiDBMessageRepository) GetRoomScene(ctx context.Context, roomID string) (*domain.SceneSnapshot, error) {
	var (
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
		SELECT COALESCE(rm.region_id, 'region-port'),
		       COALESCE(rm.calendar_id, 'orion'),
		       rm.location, rm.weather, rm.time_of_day,
		       COALESCE(rm.game_year, 1100), COALESCE(rm.game_month, 1), COALESCE(rm.game_day, 1),
		       COALESCE(rm.game_hour, 18), COALESCE(rm.game_minute, 30),
		       rm.atmosphere,
		       COALESCE(c.era_label, '星歷'),
		       COALESCE(c.year_offset, 0),
		       COALESCE(rg.name, '港邊王領')
		FROM rooms rm
		LEFT JOIN calendars c ON c.id = rm.calendar_id
		LEFT JOIN regions rg ON rg.id = rm.region_id
		WHERE rm.id = ?
		LIMIT 1
	`, roomID).Scan(&regionID, &calendarID, &location, &weather, &timeOfDay, &year, &month, &day, &hour, &minute, &atmosphere, &calName, &calOffset, &regionName)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}

	st := domain.StarTime{Year: year, Month: month, Day: day, Hour: hour, Minute: minute}.Normalize()
	snap := domain.SceneSnapshot{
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
	calID := scene.CalendarID
	if calID == "" {
		calID = "orion"
	}
	regID := scene.RegionID
	if regID == "" {
		regID = "region-port"
	}
	now := time.Now().UTC()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO rooms (id, title, region_id, calendar_id, location, weather, time_of_day, game_year, game_month, game_day, game_hour, game_minute, atmosphere, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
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
	`, roomID, scene.Location, regID, calID, scene.Location, scene.Weather, st.TimeOfDay(),
		st.Year, st.Month, st.Day, st.Hour, st.Minute, scene.Atmosphere, now, now)
	return err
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
