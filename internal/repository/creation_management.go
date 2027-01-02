package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *TiDBMessageRepository) CreateMacroRegion(ctx context.Context, reg domain.MacroRegionFootprint) (*domain.MacroRegionFootprint, error) {
	if reg.WorldID == "" {
		reg.WorldID = domain.DefaultWorldID
	}
	if reg.ID == "" {
		reg.ID = "region-" + strings.ToLower(domain.NewULID())
	}
	if reg.DefaultCalendarID == "" {
		reg.DefaultCalendarID = "orion"
	}
	trJSON, _ := json.Marshal(reg.Translations)
	climateJSON, _ := json.Marshal(map[string]any{
		"macro_terrain": reg.MacroTerrain,
		"min_x":         reg.MinX,
		"max_x":         reg.MaxX,
		"min_y":         reg.MinY,
		"max_y":         reg.MaxY,
	})
	now := time.Now().UTC()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO regions (
			id, world_id, name, translations, default_calendar_id, climate_profile,
			macro_terrain, min_x, max_x, min_y, max_y, created_by_user_sub, created_star_timestamp,
			created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, reg.ID, reg.WorldID, reg.Name, nullableBytes(trJSON), reg.DefaultCalendarID, nullableBytes(climateJSON),
		nullableStr(reg.MacroTerrain), reg.MinX, reg.MaxX, reg.MinY, reg.MaxY,
		nullableStr(reg.CreatedByUserSub), reg.CreatedStarTimestamp, now, now)
	if err != nil {
		return nil, err
	}
	cp := reg
	return &cp, nil
}

func (r *TiDBMessageRepository) ListMacroRegions(ctx context.Context, worldID string, asOfStarTs int64) ([]domain.MacroRegionFootprint, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, name, translations, COALESCE(default_calendar_id, 'orion'),
		       COALESCE(macro_terrain, ''), COALESCE(min_x, 0), COALESCE(max_x, 0),
		       COALESCE(min_y, 0), COALESCE(max_y, 0), COALESCE(created_by_user_sub, ''),
		       COALESCE(created_star_timestamp, 0)
		FROM regions
		WHERE world_id = ?
		  AND (created_star_timestamp IS NULL OR created_star_timestamp <= ?)
		ORDER BY created_star_timestamp ASC, id ASC
	`, worldID, asOfStarTs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.MacroRegionFootprint
	for rows.Next() {
		var (
			reg   domain.MacroRegionFootprint
			trRaw []byte
		)
		if scanErr := rows.Scan(
			&reg.ID, &reg.WorldID, &reg.Name, &trRaw, &reg.DefaultCalendarID,
			&reg.MacroTerrain, &reg.MinX, &reg.MaxX, &reg.MinY, &reg.MaxY,
			&reg.CreatedByUserSub, &reg.CreatedStarTimestamp,
		); scanErr != nil {
			return nil, scanErr
		}
		if len(trRaw) > 0 {
			_ = json.Unmarshal(trRaw, &reg.Translations)
		}
		out = append(out, reg)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) GetNPCByID(ctx context.Context, worldID, npcID string) (*domain.NPC, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, COALESCE(canonical_name, ''), name, translations, aliases, COALESCE(race, ''),
		       COALESCE(gender, ''), COALESCE(body_type, ''), COALESCE(size_tier, 'medium'),
		       COALESCE(base_allure, 0), COALESCE(base_presence, 0), COALESCE(base_threat, 0),
		       COALESCE(entity_kind, 'sentient'), COALESCE(can_speak, 1),
		       COALESCE(age_at_spawn, 0), COALESCE(birth_star_timestamp, 0),
		       COALESCE(natural_lifespan_years, 0), COALESCE(expected_death_star_timestamp, 0), COALESCE(death_star_timestamp, 0),
		       COALESCE(rpg_class, ''), COALESCE(avatar_url, ''), COALESCE(persona_prompt, ''), COALESCE(speaking_style, ''),
		       COALESCE(outward_demeanor, ''), COALESCE(inner_motivation, ''),
		       COALESCE(life_goal, ''), COALESCE(current_activity, ''), COALESCE(short_term_goal, ''), COALESCE(activity_state, ''), personality_profile, COALESCE(surface_persona, ''),
		       anomalies, COALESCE(mobility, 'anchored'), COALESCE(companion_tier, ''), COALESCE(companion_purpose, ''), active_time_slots, COALESCE(active_until_star_timestamp, 0),
		       COALESCE(home_location, ''), COALESCE(appearance_summary, ''),
		       COALESCE(appearance_seed_prompt, ''), COALESCE(visual_seed, 0), is_dynamic, COALESCE(spawned_room_id, ''),
		       COALESCE(created_by_user_sub, ''), COALESCE(created_by_character_id, '')
		FROM npcs
		WHERE world_id = ? AND id = ?
		LIMIT 1
	`, worldID, npcID)

	var (
		npc             domain.NPC
		canSpeakFlag    bool
		translationsRaw []byte
		aliasesRaw      []byte
		timeSlotsRaw    []byte
		profileRaw      []byte
		anomaliesRaw    []byte
		baseAllure      int
		basePresence    int
		baseThreat      int
	)
	err := row.Scan(
		&npc.ID, &npc.WorldID, &npc.CanonicalName, &npc.Name, &translationsRaw, &aliasesRaw, &npc.Race,
		&npc.Gender, &npc.BodyType, &npc.SizeTier,
		&baseAllure, &basePresence, &baseThreat,
		&npc.EntityKind, &canSpeakFlag,
		&npc.AgeAtSpawn, &npc.BirthStarTimestamp,
		&npc.NaturalLifespanYears, &npc.ExpectedDeathStarTimestamp, &npc.DeathStarTimestamp,
		&npc.RPGClass, &npc.AvatarURL, &npc.PersonaPrompt, &npc.SpeakingStyle,
		&npc.OutwardDemeanor, &npc.InnerMotivation,
		&npc.LifeGoal, &npc.CurrentActivity, &npc.ShortTermGoal, &npc.ActivityState, &profileRaw, &npc.SurfacePersona,
		&anomaliesRaw, &npc.Mobility, &npc.CompanionTier, &npc.CompanionPurpose, &timeSlotsRaw, &npc.ActiveUntilStarTimestamp,
		&npc.HomeLocation, &npc.AppearanceSummary,
		&npc.AppearanceSeedPrompt, &npc.VisualSeed, &npc.IsDynamic, &npc.SpawnedRoomID,
		&npc.CreatedByUserSub, &npc.CreatedByCharacterID,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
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
		_ = json.Unmarshal(translationsRaw, &npc.Translations)
	}
	if len(aliasesRaw) > 0 {
		_ = json.Unmarshal(aliasesRaw, &npc.Aliases)
	}
	if len(timeSlotsRaw) > 0 {
		_ = json.Unmarshal(timeSlotsRaw, &npc.ActiveTimeSlots)
	}
	if len(profileRaw) > 0 {
		var prof domain.NPCPersonalityProfile
		if json.Unmarshal(profileRaw, &prof) == nil {
			prof.NormalizeDimensions()
			npc.PersonalityProfile = &prof
		}
	}
	if len(anomaliesRaw) > 0 {
		_ = json.Unmarshal(anomaliesRaw, &npc.Anomalies)
	}
	npc.Location = npc.HomeLocation
	return &npc, nil
}

func (r *TiDBMessageRepository) UpdateNPCMutable(ctx context.Context, npc domain.NPC) error {
	worldID := fallbackStrRepo(npc.WorldID, domain.DefaultWorldID)
	now := time.Now().UTC()
	var aliasesBytes []byte
	if len(npc.Aliases) > 0 {
		aliasesBytes, _ = json.Marshal(npc.Aliases)
	}
	_, err := r.db.ExecContext(ctx, `
		UPDATE npcs
		SET outward_demeanor = ?, speaking_style = ?, persona_prompt = ?, mobility = ?, home_location = ?,
		    aliases = COALESCE(?, aliases), updated_at = ?
		WHERE world_id = ? AND id = ?
	`, nullableStr(npc.OutwardDemeanor), nullableStr(npc.SpeakingStyle), npc.PersonaPrompt,
		fallbackStrRepo(npc.Mobility, domain.NPCMobilityTransient), nullableStr(npc.HomeLocation),
		nullableBytes(aliasesBytes), now, worldID, npc.ID)
	return err
}

func (r *TiDBMessageRepository) AddNPCAliases(ctx context.Context, worldID, npcID string, newAliases []string) ([]string, error) {
	npc, err := r.GetNPCByID(ctx, worldID, npcID)
	if err != nil || npc == nil {
		return nil, err
	}
	merged := mergeUniqueStrings(npc.Aliases, newAliases)
	raw, _ := json.Marshal(merged)
	_, err = r.db.ExecContext(ctx, `UPDATE npcs SET aliases = ?, updated_at = ? WHERE world_id = ? AND id = ?`,
		raw, time.Now().UTC(), fallbackStrRepo(worldID, domain.DefaultWorldID), npcID)
	if err != nil {
		return nil, err
	}
	return merged, nil
}

func (r *TiDBMessageRepository) AddLocationAliases(ctx context.Context, worldID, locationID string, newAliases []string) ([]string, error) {
	loc, err := r.GetLocationByID(ctx, worldID, locationID)
	if err != nil || loc == nil {
		return nil, err
	}
	merged := mergeUniqueStrings(loc.Aliases, newAliases)
	raw, _ := json.Marshal(merged)
	_, err = r.db.ExecContext(ctx, `UPDATE locations SET aliases = ?, updated_at = ? WHERE world_id = ? AND id = ?`,
		raw, time.Now().UTC(), fallbackStrRepo(worldID, domain.DefaultWorldID), locationID)
	if err != nil {
		return nil, err
	}
	return merged, nil
}

func (r *TiDBMessageRepository) UpdateLocationMutable(ctx context.Context, loc domain.Location) (*domain.Location, error) {
	worldID := fallbackStrRepo(loc.WorldID, domain.DefaultWorldID)
	trJSON, _ := json.Marshal(loc.Translations)
	subTrJSON, _ := json.Marshal(loc.SubtitleTranslations)
	aliasJSON, _ := json.Marshal(loc.Aliases)
	_, err := r.db.ExecContext(ctx, `
		UPDATE locations
		SET name = ?, canonical_name = ?, subtitle = ?, subtitle_translations = ?, translations = ?,
		    aliases = ?, description = ?, security_level = ?, traffic_level = ?, environment_type = ?,
		    map_icon = ?, visual_seed_prompt = ?, updated_at = ?
		WHERE world_id = ? AND id = ?
	`, loc.Name, fallbackStrRepo(loc.CanonicalName, loc.Name), nullableStr(loc.Subtitle),
		nullableBytes(subTrJSON), trJSON, aliasJSON, nullableStr(loc.Description),
		fallbackStrRepo(loc.SecurityLevel, domain.SecurityNormal),
		fallbackStrRepo(loc.TrafficLevel, domain.TrafficMedium),
		fallbackStrRepo(loc.EnvironmentType, domain.EnvOutdoorMild),
		nullableStr(loc.MapIcon), nullableStr(loc.VisualSeedPrompt), time.Now().UTC(),
		worldID, loc.ID)
	if err != nil {
		return nil, err
	}
	return r.GetLocationByID(ctx, worldID, loc.ID)
}

func (r *TiDBMessageRepository) CheckNPCTruenameConflict(ctx context.Context, worldID, candidateName, excludeNPCID string) (bool, string, error) {
	clean := strings.TrimSpace(candidateName)
	if clean == "" {
		return false, "", nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var matchID string
	err := r.db.QueryRowContext(ctx, `
		SELECT id FROM npcs
		WHERE world_id = ? AND id != ?
		  AND (LOWER(name) = LOWER(?) OR LOWER(COALESCE(canonical_name, '')) = LOWER(?))
		LIMIT 1
	`, worldID, excludeNPCID, clean, clean).Scan(&matchID)
	if err == nil && matchID != "" {
		return true, matchID, nil
	}
	if err != nil && err != sql.ErrNoRows {
		return false, "", err
	}

	// Also check witnessed/true names recorded in world_entity_states (npc_identity)
	rows, qErr := r.db.QueryContext(ctx, `
		SELECT entity_id, state_payload
		FROM world_entity_states
		WHERE world_id = ? AND entity_type = ?
	`, worldID, domain.EntityTypeNPCIdentity)
	if qErr != nil {
		return false, "", nil
	}
	defer rows.Close()
	for rows.Next() {
		var entityID string
		var payloadRaw []byte
		if scanErr := rows.Scan(&entityID, &payloadRaw); scanErr != nil {
			continue
		}
		if entityID == excludeNPCID {
			continue
		}
		var payload map[string]any
		if json.Unmarshal(payloadRaw, &payload) != nil {
			continue
		}
		if s, ok := payload["name"].(string); ok && strings.EqualFold(strings.TrimSpace(s), clean) {
			return true, entityID, nil
		}
		if s, ok := payload["canonical_name"].(string); ok && strings.EqualFold(strings.TrimSpace(s), clean) {
			return true, entityID, nil
		}
	}
	return false, "", nil
}

// --- MemoryMessageRepository implementations ---

func (r *MemoryMessageRepository) CreateMacroRegion(_ context.Context, reg domain.MacroRegionFootprint) (*domain.MacroRegionFootprint, error) {
	if reg.WorldID == "" {
		reg.WorldID = domain.DefaultWorldID
	}
	if reg.ID == "" {
		reg.ID = "region-" + strings.ToLower(domain.NewULID())
	}
	if reg.DefaultCalendarID == "" {
		reg.DefaultCalendarID = "orion"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.macroRegions == nil {
		r.macroRegions = make(map[string]domain.MacroRegionFootprint)
	}
	r.macroRegions[reg.WorldID+"|"+reg.ID] = reg
	cp := reg
	return &cp, nil
}

func (r *MemoryMessageRepository) ListMacroRegions(_ context.Context, worldID string, asOfStarTs int64) ([]domain.MacroRegionFootprint, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.MacroRegionFootprint
	for _, reg := range r.macroRegions {
		if reg.WorldID != worldID {
			continue
		}
		if asOfStarTs >= 0 && reg.CreatedStarTimestamp > asOfStarTs {
			continue
		}
		out = append(out, reg)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedStarTimestamp != out[j].CreatedStarTimestamp {
			return out[i].CreatedStarTimestamp < out[j].CreatedStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (r *MemoryMessageRepository) GetNPCByID(_ context.Context, worldID, npcID string) (*domain.NPC, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, list := range r.roomNPCs {
		for _, n := range list {
			nWorld := fallbackStrRepo(n.WorldID, domain.DefaultWorldID)
			if nWorld == worldID && n.ID == npcID {
				cp := n.Clone()
				return &cp, nil
			}
		}
	}
	return nil, nil
}

func (r *MemoryMessageRepository) UpdateNPCMutable(_ context.Context, npc domain.NPC) error {
	worldID := fallbackStrRepo(npc.WorldID, domain.DefaultWorldID)
	r.mu.Lock()
	defer r.mu.Unlock()
	for roomID, list := range r.roomNPCs {
		for i := range list {
			nWorld := fallbackStrRepo(list[i].WorldID, domain.DefaultWorldID)
			if nWorld == worldID && list[i].ID == npc.ID {
				list[i].OutwardDemeanor = npc.OutwardDemeanor
				list[i].SpeakingStyle = npc.SpeakingStyle
				list[i].PersonaPrompt = npc.PersonaPrompt
				list[i].Mobility = npc.Mobility
				list[i].HomeLocation = npc.HomeLocation
				if len(npc.Aliases) > 0 {
					list[i].Aliases = append([]string(nil), npc.Aliases...)
				}
				r.roomNPCs[roomID] = list
			}
		}
	}
	return nil
}

func (r *MemoryMessageRepository) AddNPCAliases(_ context.Context, worldID, npcID string, newAliases []string) ([]string, error) {
	worldID = fallbackStrRepo(worldID, domain.DefaultWorldID)
	r.mu.Lock()
	defer r.mu.Unlock()
	var merged []string
	for roomID, list := range r.roomNPCs {
		for i := range list {
			nWorld := fallbackStrRepo(list[i].WorldID, domain.DefaultWorldID)
			if nWorld == worldID && list[i].ID == npcID {
				merged = mergeUniqueStrings(list[i].Aliases, newAliases)
				list[i].Aliases = merged
				r.roomNPCs[roomID] = list
			}
		}
	}
	return merged, nil
}

func (r *MemoryMessageRepository) AddLocationAliases(_ context.Context, worldID, locationID string, newAliases []string) ([]string, error) {
	worldID = fallbackStrRepo(worldID, domain.DefaultWorldID)
	r.mu.Lock()
	defer r.mu.Unlock()
	key := worldID + "|" + locationID
	loc, ok := r.locations[key]
	if !ok {
		return nil, nil
	}
	merged := mergeUniqueStrings(loc.Aliases, newAliases)
	loc.Aliases = merged
	r.locations[key] = loc
	return merged, nil
}

func (r *MemoryMessageRepository) UpdateLocationMutable(_ context.Context, loc domain.Location) (*domain.Location, error) {
	worldID := fallbackStrRepo(loc.WorldID, domain.DefaultWorldID)
	r.mu.Lock()
	defer r.mu.Unlock()
	key := worldID + "|" + loc.ID
	existing, ok := r.locations[key]
	if !ok {
		return nil, nil
	}
	existing.Name = loc.Name
	existing.CanonicalName = fallbackStrRepo(loc.CanonicalName, loc.Name)
	existing.Subtitle = loc.Subtitle
	existing.SubtitleTranslations = loc.SubtitleTranslations
	existing.Translations = loc.Translations
	existing.Aliases = loc.Aliases
	existing.Description = loc.Description
	existing.SecurityLevel = fallbackStrRepo(loc.SecurityLevel, existing.SecurityLevel)
	existing.TrafficLevel = fallbackStrRepo(loc.TrafficLevel, existing.TrafficLevel)
	existing.EnvironmentType = fallbackStrRepo(loc.EnvironmentType, existing.EnvironmentType)
	existing.MapIcon = loc.MapIcon
	existing.VisualSeedPrompt = loc.VisualSeedPrompt
	r.locations[key] = existing
	cp := existing
	return &cp, nil
}

func (r *MemoryMessageRepository) CheckNPCTruenameConflict(_ context.Context, worldID, candidateName, excludeNPCID string) (bool, string, error) {
	clean := strings.TrimSpace(candidateName)
	if clean == "" {
		return false, "", nil
	}
	worldID = fallbackStrRepo(worldID, domain.DefaultWorldID)
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, list := range r.roomNPCs {
		for _, n := range list {
			if fallbackStrRepo(n.WorldID, domain.DefaultWorldID) != worldID || n.ID == excludeNPCID {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(n.Name), clean) ||
				strings.EqualFold(strings.TrimSpace(n.CanonicalName), clean) ||
				strings.EqualFold(strings.TrimSpace(n.TrueName), clean) {
				return true, n.ID, nil
			}
		}
	}
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != domain.EntityTypeNPCIdentity || st.EntityID == excludeNPCID {
			continue
		}
		if s, ok := st.StatePayload["name"].(string); ok && strings.EqualFold(strings.TrimSpace(s), clean) {
			return true, st.EntityID, nil
		}
		if s, ok := st.StatePayload["canonical_name"].(string); ok && strings.EqualFold(strings.TrimSpace(s), clean) {
			return true, st.EntityID, nil
		}
	}
	return false, "", nil
}

func mergeUniqueStrings(base, extra []string) []string {
	seen := make(map[string]struct{}, len(base)+len(extra))
	var out []string
	for _, list := range [][]string{base, extra} {
		for _, item := range list {
			t := strings.TrimSpace(item)
			if t == "" {
				continue
			}
			k := strings.ToLower(t)
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, t)
		}
	}
	return out
}
