package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *TiDBMessageRepository) ResolveOrCreateLocation(ctx context.Context, worldID, locationName, regionID string, starTs int64, wp *domain.WorldPack) (*domain.Location, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	cleanName := strings.TrimSpace(locationName)
	if cleanName == "" && wp != nil {
		cleanName = strings.TrimSpace(wp.GenreRules.DefaultScene.Location)
	}
	if cleanName == "" {
		cleanName = "港邊酒館"
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, COALESCE(region_id, ''), canonical_name, name, translations, aliases,
		       security_level, traffic_level, environment_type, default_status,
		       COALESCE(visual_seed, 0), COALESCE(visual_seed_prompt, ''), is_dynamic, created_star_timestamp
		FROM locations
		WHERE world_id = ?
	`, worldID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	needle := strings.ToLower(cleanName)
	for rows.Next() {
		loc, scanErr := scanLocationRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if locationMatchesNeedle(loc, needle) {
			return &loc, nil
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Dynamic location creation for newly explored narrative location
	id := "loc-" + strings.ToLower(domain.NewULID())
	sec, traf, env := inferLocationDefaults(cleanName, regionID)
	seed := domain.DeriveLocationVisualSeed(id)
	trJSON, _ := json.Marshal(map[string]string{"en": cleanName, "zh-TW": cleanName})
	aliasJSON, _ := json.Marshal([]string{cleanName})
	now := time.Now().UTC()

	_, err = r.db.ExecContext(ctx, `
		INSERT IGNORE INTO locations (
			id, world_id, region_id, canonical_name, name, translations, aliases,
			security_level, traffic_level, environment_type, default_status,
			visual_seed, is_dynamic, created_star_timestamp, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, worldID, nullableStr(regionID), cleanName, cleanName, trJSON, aliasJSON,
		sec, traf, env, domain.EntityStatusIntact, seed, true, starTs, now, now)
	if err != nil {
		return nil, err
	}

	// Re-query by name in case concurrent insert won
	row := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, COALESCE(region_id, ''), canonical_name, name, translations, aliases,
		       security_level, traffic_level, environment_type, default_status,
		       COALESCE(visual_seed, 0), COALESCE(visual_seed_prompt, ''), is_dynamic, created_star_timestamp
		FROM locations
		WHERE world_id = ? AND name = ?
		LIMIT 1
	`, worldID, cleanName)
	loc, err := scanLocationRow(row)
	if err != nil {
		return nil, err
	}
	return &loc, nil
}

func (r *TiDBMessageRepository) GetLocationByID(ctx context.Context, worldID, locationID string) (*domain.Location, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, COALESCE(region_id, ''), canonical_name, name, translations, aliases,
		       security_level, traffic_level, environment_type, default_status,
		       COALESCE(visual_seed, 0), COALESCE(visual_seed_prompt, ''), is_dynamic, created_star_timestamp
		FROM locations
		WHERE world_id = ? AND id = ?
		LIMIT 1
	`, worldID, locationID)
	loc, err := scanLocationRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &loc, nil
}

func (r *TiDBMessageRepository) UpdateLocationVisualSeed(ctx context.Context, worldID, locationID, seedPrompt string, visualSeed int64) error {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if locationID == "" {
		return nil
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE locations
		SET visual_seed_prompt = CASE WHEN COALESCE(visual_seed_prompt, '') = '' THEN ? ELSE visual_seed_prompt END,
		    visual_seed = CASE WHEN COALESCE(visual_seed, 0) <= 0 THEN ? ELSE visual_seed END,
		    updated_at = ?
		WHERE world_id = ? AND id = ?
	`, strings.TrimSpace(seedPrompt), visualSeed, time.Now().UTC(), worldID, locationID)
	return err
}

func (r *TiDBMessageRepository) GetEntityStateAt(ctx context.Context, worldID, entityType, entityID string, asOfStarTs int64) (*domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var (
		row *sql.Row
	)
	if asOfStarTs >= 0 {
		row = r.db.QueryRowContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND entity_id = ? AND effective_star_timestamp <= ?
			ORDER BY effective_star_timestamp DESC, id DESC
			LIMIT 1
		`, worldID, entityType, entityID, asOfStarTs)
	} else {
		row = r.db.QueryRowContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND entity_id = ?
			ORDER BY effective_star_timestamp DESC, id DESC
			LIMIT 1
		`, worldID, entityType, entityID)
	}
	st, err := scanEntityStateRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &st, nil
}

func (r *TiDBMessageRepository) ListEntityStatesAfter(ctx context.Context, worldID, entityType, entityID string, afterStarTs int64) ([]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
		       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
		       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
		       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
		FROM world_entity_states
		WHERE world_id = ? AND entity_type = ? AND entity_id = ? AND effective_star_timestamp > ?
		ORDER BY effective_star_timestamp ASC, id ASC
	`, worldID, entityType, entityID, afterStarTs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.WorldEntityState
	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) ListLocationObjectsAt(ctx context.Context, worldID, locationID string, asOfStarTs int64, limit int) ([]domain.VisibleLocationObject, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if limit <= 0 {
		limit = 5
	}
	locName := locationID
	locCanonical := locationID
	if loc, err := r.GetLocationByID(ctx, worldID, locationID); err == nil && loc != nil {
		if loc.Name != "" {
			locName = loc.Name
		}
		if loc.CanonicalName != "" {
			locCanonical = loc.CanonicalName
		}
	}

	if asOfStarTs <= 0 {
		rows, err := r.db.QueryContext(ctx, `
			SELECT i.id, COALESCE(i.custom_name, COALESCE(t.canonical_name, COALESCE(i.original_name, ''))),
			       i.translations, i.item_status, COALESCE(i.placement_state, ''),
			       COALESCE(i.dropped_at_star_timestamp, i.acquired_star_timestamp, 0)
			FROM inventories i
			LEFT JOIN item_templates t ON t.id = i.template_id
			WHERE i.world_id = ? AND i.owner_type = ? AND (i.owner_id = ? OR i.owner_id = ? OR i.owner_id = ?)
			  AND i.terminated_star_timestamp IS NULL AND i.quantity > 0
			  AND (i.placement_state IS NULL OR i.placement_state != ?)
			ORDER BY COALESCE(i.dropped_at_star_timestamp, i.acquired_star_timestamp, 0) DESC, i.id DESC
			LIMIT ?
		`, worldID, domain.OwnerTypeLocation, locationID, locName, locCanonical, domain.PlacementHidden, limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		var out []domain.VisibleLocationObject
		for rows.Next() {
			var (
				obj      domain.VisibleLocationObject
				transRaw []byte
			)
			obj.EntityType = domain.EntityTypeItem
			if err := rows.Scan(&obj.ID, &obj.Name, &transRaw, &obj.Status, &obj.PlacementState, &obj.EffectiveStarTimestamp); err != nil {
				return nil, err
			}
			if len(transRaw) > 0 {
				_ = json.Unmarshal(transRaw, &obj.Translations)
			}
			out = append(out, obj)
		}
		return out, rows.Err()
	}

	// Cross-timeline reconstruction (<= asOfStarTs): include both current location items AND
	// trackable items with <= asOfStarTs item timeline history even if moved/melted at > asOfStarTs.
	rows, err := r.db.QueryContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ?
		  AND (
		    (i.owner_type = ? AND (i.owner_id = ? OR i.owner_id = ? OR i.owner_id = ?))
		    OR (i.is_trackable = 1 AND EXISTS (
		      SELECT 1 FROM world_entity_states wes
		      WHERE wes.world_id = i.world_id
		        AND wes.entity_type = ?
		        AND wes.entity_id = i.id
		        AND wes.effective_star_timestamp <= ?
		    ))
		  )
	`, worldID, domain.OwnerTypeLocation, locationID, locName, locCanonical, domain.EntityTypeItem, asOfStarTs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var candidates []domain.InventoryItem
	for rows.Next() {
		item, scanErr := scanInventoryRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		candidates = append(candidates, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []domain.VisibleLocationObject
	for _, inv := range candidates {
		states, sErr := r.ListItemEntityStates(ctx, worldID, inv.ID, asOfStarTs)
		if sErr != nil {
			continue
		}
		if obj, ok := resolveLocationObjectAtFromTimeline(inv, states, locationID, locName, locCanonical, asOfStarTs); ok {
			out = append(out, obj)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp > out[j].EffectiveStarTimestamp
		}
		return out[i].ID > out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (r *TiDBMessageRepository) GetActiveWeatherAt(ctx context.Context, worldID, locationID string, asOfStarTs int64) (*domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	st, err := r.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocationWeather, locationID, asOfStarTs)
	if err != nil || st == nil {
		return nil, err
	}
	if asOfStarTs > 0 {
		endsAt := payloadInt64(st.StatePayload, "ends_at_star_timestamp")
		if endsAt > 0 && asOfStarTs > endsAt {
			return nil, nil
		}
	}
	return st, nil
}

func (r *TiDBMessageRepository) ListWeatherOverlapping(ctx context.Context, worldID, locationID string, fromStarTs, toStarTs int64) ([]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
		       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
		       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
		       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
		FROM world_entity_states
		WHERE world_id = ? AND entity_type = ? AND entity_id = ? AND (? <= 0 OR effective_star_timestamp < ?)
		ORDER BY effective_star_timestamp ASC, id ASC
	`, worldID, domain.EntityTypeLocationWeather, locationID, toStarTs, toStarTs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.WorldEntityState
	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		endsAt := payloadInt64(st.StatePayload, "ends_at_star_timestamp")
		if endsAt <= 0 {
			dur := payloadInt64(st.StatePayload, "duration_minutes")
			if dur <= 0 {
				dur = 180
			}
			endsAt = st.EffectiveStarTimestamp + dur
		}
		if endsAt > fromStarTs {
			out = append(out, st)
		}
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) ListWorldNPCsAtLocation(ctx context.Context, worldID, locationID, locationName string) ([]domain.NPC, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	locName := fallbackStrRepo(locationName, locationID)
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, name, COALESCE(race, ''),
		       COALESCE(gender, ''), COALESCE(body_type, ''), COALESCE(size_tier, 'medium'),
		       COALESCE(base_allure, 0), COALESCE(base_presence, 0), COALESCE(base_threat, 0),
		       COALESCE(entity_kind, 'sentient'), COALESCE(can_speak, 1),
		       COALESCE(age_at_spawn, 0), COALESCE(birth_star_timestamp, 0),
		       COALESCE(natural_lifespan_years, 0), COALESCE(expected_death_star_timestamp, 0), COALESCE(death_star_timestamp, 0),
		       COALESCE(rpg_class, ''), COALESCE(avatar_url, ''), COALESCE(persona_prompt, ''), COALESCE(speaking_style, ''),
		       COALESCE(outward_demeanor, ''), COALESCE(inner_motivation, ''),
		       COALESCE(life_goal, ''), COALESCE(short_term_goal, ''), personality_profile, COALESCE(surface_persona, ''),
		       anomalies, COALESCE(mobility, 'anchored'), active_time_slots, COALESCE(active_until_star_timestamp, 0),
		       COALESCE(home_location, ''), COALESCE(appearance_summary, ''),
		       COALESCE(appearance_seed_prompt, ''), COALESCE(visual_seed, 0), is_dynamic, COALESCE(spawned_room_id, '')
		FROM npcs
		WHERE world_id = ? AND (home_location = ? OR home_location = ?)
		ORDER BY is_dynamic ASC, id ASC
	`, worldID, locationID, locName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.NPC
	for rows.Next() {
		var (
			npc          domain.NPC
			canSpeakFlag bool
			timeSlotsRaw []byte
			profileRaw   []byte
			anomaliesRaw []byte
			baseAllure   int
			basePresence int
			baseThreat   int
		)
		if err := rows.Scan(
			&npc.ID, &npc.WorldID, &npc.Name, &npc.Race,
			&npc.Gender, &npc.BodyType, &npc.SizeTier,
			&baseAllure, &basePresence, &baseThreat,
			&npc.EntityKind, &canSpeakFlag,
			&npc.AgeAtSpawn, &npc.BirthStarTimestamp,
			&npc.NaturalLifespanYears, &npc.ExpectedDeathStarTimestamp, &npc.DeathStarTimestamp,
			&npc.RPGClass, &npc.AvatarURL, &npc.PersonaPrompt, &npc.SpeakingStyle,
			&npc.OutwardDemeanor, &npc.InnerMotivation,
			&npc.LifeGoal, &npc.ShortTermGoal, &profileRaw, &npc.SurfacePersona,
			&anomaliesRaw, &npc.Mobility, &timeSlotsRaw, &npc.ActiveUntilStarTimestamp,
			&npc.HomeLocation, &npc.AppearanceSummary,
			&npc.AppearanceSeedPrompt, &npc.VisualSeed, &npc.IsDynamic, &npc.SpawnedRoomID,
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
		if len(timeSlotsRaw) > 0 {
			var slots []string
			if json.Unmarshal(timeSlotsRaw, &slots) == nil {
				npc.ActiveTimeSlots = slots
			}
		}
		if len(profileRaw) > 0 {
			var prof domain.NPCPersonalityProfile
			if json.Unmarshal(profileRaw, &prof) == nil {
				prof.NormalizeDimensions()
				npc.PersonalityProfile = &prof
			}
		}
		if len(anomaliesRaw) > 0 {
			var anomalies []domain.NPCAnomaly
			if json.Unmarshal(anomaliesRaw, &anomalies) == nil {
				npc.Anomalies = anomalies
			}
		}
		npc.Location = npc.HomeLocation
		npc.IsActive = true
		out = append(out, npc)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) ApplyEntityStateTransitionACID(ctx context.Context, req EntityStateTransitionRequest) (*EntityStateTransitionResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	if req.EntityType == "" {
		req.EntityType = domain.EntityTypeLocation
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	// Lock parent/entity row first so concurrent first-writes on the same entity serialize strictly
	switch req.EntityType {
	case domain.EntityTypeLocation:
		var lockedID string
		_ = tx.QueryRowContext(ctx, `SELECT id FROM locations WHERE world_id = ? AND id = ? FOR UPDATE`, req.WorldID, req.EntityID).Scan(&lockedID)
	case domain.EntityTypeNPC:
		var lockedID string
		_ = tx.QueryRowContext(ctx, `SELECT id FROM npcs WHERE id = ? FOR UPDATE`, req.EntityID).Scan(&lockedID)
	}

	// Lock existing entity timeline rows
	rows, err := tx.QueryContext(ctx, `
		SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
		       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
		       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
		       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
		FROM world_entity_states
		WHERE world_id = ? AND entity_type = ? AND entity_id = ?
		ORDER BY effective_star_timestamp ASC, id ASC
		FOR UPDATE
	`, req.WorldID, req.EntityType, req.EntityID)
	if err != nil {
		return nil, err
	}

	var (
		pastState    *domain.WorldEntityState
		futureStates []domain.WorldEntityState
	)
	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if st.EffectiveStarTimestamp <= req.EffectiveStarTimestamp {
			cp := st
			pastState = &cp
		} else {
			futureStates = append(futureStates, st)
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	eval := EvaluateBidirectionalTransition(pastState, futureStates, req)
	if !eval.Approved || eval.NoOp {
		return &eval, nil
	}

	prereq := strings.TrimSpace(req.PrerequisiteStatus)
	if prereq == "" {
		prereq = eval.CurrentStatusAtT
	}

	var stPtr *domain.StarTime
	if req.EffectiveStarTime != nil {
		norm := req.EffectiveStarTime.Normalize()
		stPtr = &norm
	} else if req.EffectiveStarTimestamp > 0 {
		st := domain.StarTimeFromTimestamp(req.EffectiveStarTimestamp)
		stPtr = &st
	}

	id := domain.NewULID()
	now := time.Now().UTC()
	payloadJSON, _ := json.Marshal(req.StatePayload)
	sumTransJSON, _ := json.Marshal(req.SummaryTranslations)
	stJSON, _ := json.Marshal(stPtr)
	targetStatus := strings.ToLower(strings.TrimSpace(req.TargetStatus))
	srcLocale := fallbackStrRepo(req.SourceLocale, domain.DefaultLocale)

	_, err = tx.ExecContext(ctx, `
		INSERT INTO world_entity_states (
			id, world_id, entity_type, entity_id, status, prerequisite_status,
			state_payload, summary_en, summary_original, summary_translations,
			source_locale, is_major_event, effective_star_time, effective_star_timestamp,
			causal_character_id, source_message_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, req.WorldID, req.EntityType, req.EntityID, targetStatus, nullableStr(prereq),
		nullableBytes(payloadJSON), nullableStr(strings.TrimSpace(req.SummaryEN)),
		nullableStr(strings.TrimSpace(req.SummaryOriginal)), nullableBytes(sumTransJSON),
		srcLocale, req.IsMajorEvent, nullableBytes(stJSON), req.EffectiveStarTimestamp,
		nullableStr(req.CausalCharacterID), nullableStr(req.SourceMessageID), now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	created := domain.WorldEntityState{
		ID:                     id,
		WorldID:                req.WorldID,
		EntityType:             req.EntityType,
		EntityID:               req.EntityID,
		Status:                 targetStatus,
		PrerequisiteStatus:     prereq,
		StatePayload:           req.StatePayload,
		SummaryEN:              strings.TrimSpace(req.SummaryEN),
		SummaryOriginal:        strings.TrimSpace(req.SummaryOriginal),
		SummaryTranslations:    req.SummaryTranslations,
		SourceLocale:           srcLocale,
		IsMajorEvent:           req.IsMajorEvent,
		EffectiveStarTime:      stPtr,
		EffectiveStarTimestamp: req.EffectiveStarTimestamp,
		CausalCharacterID:      req.CausalCharacterID,
		SourceMessageID:        req.SourceMessageID,
		CreatedAt:              now.Format(time.RFC3339),
	}
	eval.State = &created
	return &eval, nil
}

func (r *TiDBMessageRepository) ListLocationVisuals(ctx context.Context, worldID, locationID string, maxStarTs int64) ([]domain.LocationVisual, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var (
		rows *sql.Rows
		err  error
	)
	if maxStarTs >= 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, location_id, COALESCE(entity_state_id, ''), status,
			       COALESCE(visual_seed, 0), image_url, COALESCE(visual_prompt, ''),
			       effective_star_time, effective_star_timestamp, COALESCE(source_message_id, ''), created_at
			FROM location_visuals
			WHERE world_id = ? AND location_id = ? AND effective_star_timestamp <= ?
			ORDER BY effective_star_timestamp ASC, id ASC
		`, worldID, locationID, maxStarTs)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, location_id, COALESCE(entity_state_id, ''), status,
			       COALESCE(visual_seed, 0), image_url, COALESCE(visual_prompt, ''),
			       effective_star_time, effective_star_timestamp, COALESCE(source_message_id, ''), created_at
			FROM location_visuals
			WHERE world_id = ? AND location_id = ?
			ORDER BY effective_star_timestamp ASC, id ASC
		`, worldID, locationID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.LocationVisual
	for rows.Next() {
		var (
			v         domain.LocationVisual
			stRaw     []byte
			createdAt time.Time
		)
		if err := rows.Scan(
			&v.ID, &v.WorldID, &v.LocationID, &v.EntityStateID, &v.Status,
			&v.VisualSeed, &v.ImageURL, &v.VisualPrompt,
			&stRaw, &v.EffectiveStarTimestamp, &v.SourceMessageID, &createdAt,
		); err != nil {
			return nil, err
		}
		if len(stRaw) > 0 {
			var st domain.StarTime
			if json.Unmarshal(stRaw, &st) == nil {
				v.EffectiveStarTime = &st
			}
		}
		v.CreatedAt = createdAt.UTC().Format(time.RFC3339)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) AppendLocationVisual(ctx context.Context, vis domain.LocationVisual) error {
	if vis.LocationID == "" || vis.ImageURL == "" {
		return nil
	}
	if vis.WorldID == "" {
		vis.WorldID = domain.DefaultWorldID
	}
	if vis.ID == "" {
		vis.ID = domain.NewULID()
	}
	now := time.Now().UTC()
	stJSON, _ := json.Marshal(vis.EffectiveStarTime)
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO location_visuals (
			id, world_id, location_id, entity_state_id, status, visual_seed,
			image_url, visual_prompt, effective_star_time, effective_star_timestamp,
			source_message_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, vis.ID, vis.WorldID, vis.LocationID, nullableStr(vis.EntityStateID),
		fallbackStrRepo(vis.Status, domain.EntityStatusIntact), vis.VisualSeed,
		vis.ImageURL, nullableStr(vis.VisualPrompt), nullableBytes(stJSON),
		vis.EffectiveStarTimestamp, nullableStr(vis.SourceMessageID), now)
	return err
}

func (r *TiDBMessageRepository) ListNPCGoalStatesAt(ctx context.Context, worldID string, npcIDs []string, asOfStarTs int64) (map[string]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	out := make(map[string]domain.WorldEntityState, len(npcIDs))
	for _, npcID := range npcIDs {
		if npcID == "" {
			continue
		}
		var row *sql.Row
		if asOfStarTs >= 0 {
			row = r.db.QueryRowContext(ctx, `
				SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
				       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
				       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
				       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
				FROM world_entity_states
				WHERE world_id = ? AND entity_type = ? AND entity_id = ? AND status IN (?, ?) AND effective_star_timestamp <= ?
				ORDER BY effective_star_timestamp DESC, id DESC
				LIMIT 1
			`, worldID, domain.EntityTypeNPC, npcID, domain.EntityStatusGoalUpdated, domain.EntityStatusDead, asOfStarTs)
		} else {
			row = r.db.QueryRowContext(ctx, `
				SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
				       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
				       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
				       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
				FROM world_entity_states
				WHERE world_id = ? AND entity_type = ? AND entity_id = ? AND status IN (?, ?)
				ORDER BY effective_star_timestamp DESC, id DESC
				LIMIT 1
			`, worldID, domain.EntityTypeNPC, npcID, domain.EntityStatusGoalUpdated, domain.EntityStatusDead)
		}
		if st, err := scanEntityStateRow(row); err == nil {
			out[npcID] = st
		}
	}
	return out, nil
}

func (r *TiDBMessageRepository) ListNPCTimelineStatesAt(ctx context.Context, worldID string, npcIDs []string, asOfStarTs int64) (map[string]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	out := make(map[string]domain.WorldEntityState, len(npcIDs))
	for _, npcID := range npcIDs {
		if npcID == "" {
			continue
		}
		st, err := r.GetEntityStateAt(ctx, worldID, domain.EntityTypeNPC, npcID, asOfStarTs)
		if err == nil && st != nil {
			out[npcID] = *st
		}
	}
	return out, nil
}

func scanLocationRow(scanner interface{ Scan(dest ...any) error }) (domain.Location, error) {
	var (
		loc      domain.Location
		trRaw    []byte
		aliasRaw []byte
	)
	if err := scanner.Scan(
		&loc.ID, &loc.WorldID, &loc.RegionID, &loc.CanonicalName, &loc.Name,
		&trRaw, &aliasRaw, &loc.SecurityLevel, &loc.TrafficLevel, &loc.EnvironmentType,
		&loc.DefaultStatus, &loc.VisualSeed, &loc.VisualSeedPrompt, &loc.IsDynamic, &loc.CreatedStarTimestamp,
	); err != nil {
		return domain.Location{}, err
	}
	if len(trRaw) > 0 {
		_ = json.Unmarshal(trRaw, &loc.Translations)
	}
	if len(aliasRaw) > 0 {
		_ = json.Unmarshal(aliasRaw, &loc.Aliases)
	}
	return loc, nil
}

func scanEntityStateRow(scanner interface{ Scan(dest ...any) error }) (domain.WorldEntityState, error) {
	var (
		st          domain.WorldEntityState
		payloadRaw  []byte
		sumTransRaw []byte
		stTimeRaw   []byte
		createdAt   time.Time
	)
	if err := scanner.Scan(
		&st.ID, &st.WorldID, &st.EntityType, &st.EntityID, &st.Status, &st.PrerequisiteStatus,
		&payloadRaw, &st.SummaryEN, &st.SummaryOriginal, &sumTransRaw,
		&st.SourceLocale, &st.IsMajorEvent, &stTimeRaw, &st.EffectiveStarTimestamp,
		&st.CausalCharacterID, &st.SourceMessageID, &createdAt,
	); err != nil {
		return domain.WorldEntityState{}, err
	}
	if len(payloadRaw) > 0 {
		_ = json.Unmarshal(payloadRaw, &st.StatePayload)
	}
	if len(sumTransRaw) > 0 {
		_ = json.Unmarshal(sumTransRaw, &st.SummaryTranslations)
	}
	if len(stTimeRaw) > 0 {
		var starTime domain.StarTime
		if json.Unmarshal(stTimeRaw, &starTime) == nil {
			st.EffectiveStarTime = &starTime
		}
	}
	st.CreatedAt = createdAt.UTC().Format(time.RFC3339)
	return st, nil
}

func locationMatchesNeedle(loc domain.Location, lowerNeedle string) bool {
	if strings.EqualFold(loc.ID, lowerNeedle) ||
		strings.EqualFold(loc.Name, lowerNeedle) ||
		strings.EqualFold(loc.CanonicalName, lowerNeedle) {
		return true
	}
	for _, a := range loc.Aliases {
		if strings.EqualFold(strings.TrimSpace(a), lowerNeedle) {
			return true
		}
	}
	for _, tr := range loc.Translations {
		if strings.EqualFold(strings.TrimSpace(tr), lowerNeedle) {
			return true
		}
	}
	return false
}

var _ = fmt.Sprint
