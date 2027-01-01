package repository

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *MemoryMessageRepository) seedDefaultMedievalLocations() {
	for _, loc := range domain.DefaultMedievalLocations() {
		r.locations[loc.WorldID+"|"+loc.ID] = loc
	}
}

func (r *MemoryMessageRepository) ResolveOrCreateLocation(_ context.Context, worldID, locationName, regionID string, starTs int64, wp *domain.WorldPack) (*domain.Location, error) {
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

	r.mu.Lock()
	defer r.mu.Unlock()

	if matched := r.findLocationLocked(worldID, cleanName); matched != nil {
		cp := *matched
		return &cp, nil
	}

	// Dynamic location creation for newly explored narrative locations
	id := "loc-" + strings.ToLower(domain.NewULID())
	sec, traf, env := inferLocationDefaults(cleanName, regionID)
	cx, cy, cz, minX, maxX, minY, maxY, minZ, maxZ, chX, chY := r.allocateSpatialBoundsLocked(worldID, cleanName, 0, 0, 0)
	loc := domain.Location{
		ID:                   id,
		WorldID:              worldID,
		RegionID:             regionID,
		CanonicalName:        cleanName,
		Name:                 cleanName,
		Translations:         map[string]string{"en": cleanName, "zh-TW": cleanName},
		Aliases:              []string{cleanName},
		SecurityLevel:        sec,
		TrafficLevel:         traf,
		EnvironmentType:      env,
		LocationKind:         inferLocationKindFromName(cleanName),
		MapIcon:              inferMapIconFromName(cleanName),
		CenterX:              cx,
		CenterY:              cy,
		CenterZ:              cz,
		MinX:                 minX,
		MaxX:                 maxX,
		MinY:                 minY,
		MaxY:                 maxY,
		MinZ:                 minZ,
		MaxZ:                 maxZ,
		ChunkX:               chX,
		ChunkY:               chY,
		DefaultStatus:        domain.EntityStatusIntact,
		VisualSeed:           domain.DeriveLocationVisualSeed(id),
		IsDynamic:            true,
		CreatedStarTimestamp: starTs,
	}
	r.locations[worldID+"|"+loc.ID] = loc
	cp := loc
	return &cp, nil
}

func (r *MemoryMessageRepository) FindLocationAtPoint(_ context.Context, worldID string, x, y, z, asOfStarTs int64) (*domain.Location, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best *domain.Location
	var bestVolume int64
	for _, loc := range r.locations {
		if loc.WorldID != worldID {
			continue
		}
		if asOfStarTs >= 0 && loc.CreatedStarTimestamp > asOfStarTs {
			continue
		}
		if loc.ConstructionStartStarTimestamp > 0 && asOfStarTs >= 0 && asOfStarTs < loc.ConstructionStartStarTimestamp {
			continue
		}
		if !loc.ContainsPoint(x, y, z) {
			continue
		}
		vol := (loc.MaxX - loc.MinX) * (loc.MaxY - loc.MinY) * maxInt64(1, loc.MaxZ-loc.MinZ)
		if best == nil || vol < bestVolume {
			cp := loc
			best = &cp
			bestVolume = vol
		}
	}
	return best, nil
}

func (r *MemoryMessageRepository) ListLocationsInChunkRadius(_ context.Context, worldID string, cx, cy, radiusChunks int, asOfStarTs int64) ([]domain.Location, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if radiusChunks < 0 {
		radiusChunks = 0
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.Location
	for _, loc := range r.locations {
		if loc.WorldID != worldID {
			continue
		}
		if asOfStarTs >= 0 && loc.CreatedStarTimestamp > asOfStarTs {
			continue
		}
		if loc.ChunkX < cx-radiusChunks || loc.ChunkX > cx+radiusChunks || loc.ChunkY < cy-radiusChunks || loc.ChunkY > cy+radiusChunks {
			continue
		}
		out = append(out, loc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *MemoryMessageRepository) CreateSpatialLocation(_ context.Context, loc domain.Location) (*domain.Location, error) {
	if loc.WorldID == "" {
		loc.WorldID = domain.DefaultWorldID
	}
	if loc.ID == "" {
		loc.ID = "loc-" + strings.ToLower(domain.NewULID())
	}
	if loc.VisualSeed <= 0 {
		loc.VisualSeed = domain.DeriveLocationVisualSeed(loc.ID)
	}
	if loc.DefaultStatus == "" {
		loc.DefaultStatus = domain.EntityStatusIntact
	}
	loc.ChunkX, loc.ChunkY = domain.ChunkForCoord(loc.CenterX, loc.CenterY, domain.DefaultChunkSizeMeters)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.locations[loc.WorldID+"|"+loc.ID] = loc
	cp := loc
	return &cp, nil
}

func (r *MemoryMessageRepository) ListWorldMapLocations(_ context.Context, worldID string, asOfStarTs int64, chunkX, chunkY *int, radiusChunks int) ([]domain.Location, map[string]*domain.WorldEntityState, map[string]*domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var locs []domain.Location
	statusMap := make(map[string]*domain.WorldEntityState)
	tenancyMap := make(map[string]*domain.WorldEntityState)
	for _, loc := range r.locations {
		if loc.WorldID != worldID {
			continue
		}
		if asOfStarTs >= 0 && loc.CreatedStarTimestamp > asOfStarTs {
			continue
		}
		if chunkX != nil && chunkY != nil {
			rad := radiusChunks
			if rad < 0 {
				rad = 0
			}
			if loc.ChunkX < *chunkX-rad || loc.ChunkX > *chunkX+rad || loc.ChunkY < *chunkY-rad || loc.ChunkY > *chunkY+rad {
				continue
			}
		}
		locs = append(locs, loc)
		if st := r.getEntityStateAtLocked(worldID, domain.EntityTypeLocation, loc.ID, asOfStarTs); st != nil {
			statusMap[loc.ID] = st
		}
		if tn := r.getEntityStateAtLocked(worldID, domain.EntityTypeLocationTenancy, loc.ID, asOfStarTs); tn != nil {
			tenancyMap[loc.ID] = tn
		}
	}
	sort.Slice(locs, func(i, j int) bool {
		if locs[i].IsDynamic != locs[j].IsDynamic {
			return !locs[i].IsDynamic
		}
		return locs[i].ID < locs[j].ID
	})
	return locs, statusMap, tenancyMap, nil
}

func (r *MemoryMessageRepository) allocateSpatialBoundsLocked(worldID, name string, hintX, hintY, hintZ int64) (cx, cy, cz, minX, maxX, minY, maxY, minZ, maxZ int64, chX, chY int) {
	halfX, halfY, halfZ := defaultBoundsForName(name)
	candX, candY := hintX, hintY
	if candX == 0 && candY == 0 {
		candX = 500
		candY = 500
	}
	for step := 0; step < 64; step++ {
		x0 := candX - halfX
		x1 := candX + halfX
		y0 := candY - halfY
		y1 := candY + halfY
		z0 := hintZ
		z1 := hintZ + halfZ
		collides := false
		for _, loc := range r.locations {
			if loc.WorldID != worldID {
				continue
			}
			if aabbOverlaps3D(x0, x1, y0, y1, z0, z1, loc.MinX, loc.MaxX, loc.MinY, loc.MaxY, loc.MinZ, loc.MaxZ) {
				collides = true
				break
			}
		}
		if !collides {
			cx, cy, cz = candX, candY, hintZ
			minX, maxX, minY, maxY, minZ, maxZ = x0, x1, y0, y1, z0, z1
			chX, chY = domain.ChunkForCoord(cx, cy, domain.DefaultChunkSizeMeters)
			return
		}
		candX += halfX*2 + 200
		if step%4 == 3 {
			candY += halfY*2 + 200
		}
	}
	cx, cy, cz = candX, candY, hintZ
	minX, maxX, minY, maxY, minZ, maxZ = candX-halfX, candX+halfX, candY-halfY, candY+halfY, hintZ, hintZ+halfZ
	chX, chY = domain.ChunkForCoord(cx, cy, domain.DefaultChunkSizeMeters)
	return
}

func aabbOverlaps3D(ax0, ax1, ay0, ay1, az0, az1, bx0, bx1, by0, by1, bz0, bz1 int64) bool {
	if ax1 <= bx0 || ax0 >= bx1 {
		return false
	}
	if ay1 <= by0 || ay0 >= by1 {
		return false
	}
	if az1 <= bz0 || az0 >= bz1 {
		return false
	}
	return true
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func (r *MemoryMessageRepository) findLocationLocked(worldID, needle string) *domain.Location {
	low := strings.ToLower(strings.TrimSpace(needle))
	for _, loc := range r.locations {
		if loc.WorldID != worldID {
			continue
		}
		if strings.EqualFold(loc.ID, low) || strings.EqualFold(loc.Name, low) || strings.EqualFold(loc.CanonicalName, low) {
			cp := loc
			return &cp
		}
		for _, alias := range loc.Aliases {
			if strings.EqualFold(strings.TrimSpace(alias), low) {
				cp := loc
				return &cp
			}
		}
		for _, tr := range loc.Translations {
			if strings.EqualFold(strings.TrimSpace(tr), low) {
				cp := loc
				return &cp
			}
		}
	}
	return nil
}

func (r *MemoryMessageRepository) GetLocationByID(_ context.Context, worldID, locationID string) (*domain.Location, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if loc, ok := r.locations[worldID+"|"+locationID]; ok {
		cp := loc
		return &cp, nil
	}
	return nil, nil
}

func (r *MemoryMessageRepository) UpdateLocationVisualSeed(_ context.Context, worldID, locationID, seedPrompt string, visualSeed int64) error {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := worldID + "|" + locationID
	loc, ok := r.locations[key]
	if !ok {
		return nil
	}
	if strings.TrimSpace(loc.VisualSeedPrompt) == "" && strings.TrimSpace(seedPrompt) != "" {
		loc.VisualSeedPrompt = strings.TrimSpace(seedPrompt)
	}
	if loc.VisualSeed <= 0 && visualSeed > 0 {
		loc.VisualSeed = visualSeed
	}
	r.locations[key] = loc
	return nil
}

func (r *MemoryMessageRepository) GetEntityStateAt(_ context.Context, worldID, entityType, entityID string, asOfStarTs int64) (*domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.getEntityStateAtLocked(worldID, entityType, entityID, asOfStarTs), nil
}

func (r *MemoryMessageRepository) getEntityStateAtLocked(worldID, entityType, entityID string, asOfStarTs int64) *domain.WorldEntityState {
	var best *domain.WorldEntityState
	for i := range r.entityStates {
		st := r.entityStates[i]
		if st.WorldID != worldID || st.EntityType != entityType || st.EntityID != entityID {
			continue
		}
		if asOfStarTs >= 0 && st.EffectiveStarTimestamp > asOfStarTs {
			continue
		}
		if best == nil ||
			st.EffectiveStarTimestamp > best.EffectiveStarTimestamp ||
			(st.EffectiveStarTimestamp == best.EffectiveStarTimestamp && st.ID > best.ID) {
			cp := st
			best = &cp
		}
	}
	return best
}

func (r *MemoryMessageRepository) ListEntityStatesAfter(_ context.Context, worldID, entityType, entityID string, afterStarTs int64) ([]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.listEntityStatesAfterLocked(worldID, entityType, entityID, afterStarTs), nil
}

func (r *MemoryMessageRepository) listEntityStatesAfterLocked(worldID, entityType, entityID string, afterStarTs int64) []domain.WorldEntityState {
	var out []domain.WorldEntityState
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != entityType || st.EntityID != entityID {
			continue
		}
		if st.EffectiveStarTimestamp > afterStarTs {
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp < out[j].EffectiveStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (r *MemoryMessageRepository) ListLocationObjectsAt(_ context.Context, worldID, locationID string, asOfStarTs int64, limit int) ([]domain.VisibleLocationObject, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if limit <= 0 {
		limit = 5
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	locName := ""
	locCanonical := ""
	if loc, ok := r.locations[worldID+"|"+locationID]; ok {
		locName = loc.Name
		locCanonical = loc.CanonicalName
	}

	var out []domain.VisibleLocationObject
	for _, inv := range r.inventories {
		if inv.WorldID != worldID {
			continue
		}
		states := r.listItemStatesLocked(worldID, inv.ID)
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

func (r *MemoryMessageRepository) GetActiveWeatherAt(_ context.Context, worldID, locationID string, asOfStarTs int64) (*domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	st := r.getEntityStateAtLocked(worldID, domain.EntityTypeLocationWeather, locationID, asOfStarTs)
	if st == nil {
		return nil, nil
	}
	if asOfStarTs > 0 {
		endsAt := payloadInt64(st.StatePayload, "ends_at_star_timestamp")
		if endsAt > 0 && asOfStarTs > endsAt {
			return nil, nil
		}
	}
	return st, nil
}

func (r *MemoryMessageRepository) ListWeatherOverlapping(_ context.Context, worldID, locationID string, fromStarTs, toStarTs int64) ([]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.WorldEntityState
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != domain.EntityTypeLocationWeather || st.EntityID != locationID {
			continue
		}
		if toStarTs > 0 && st.EffectiveStarTimestamp >= toStarTs {
			continue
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
	sort.Slice(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp < out[j].EffectiveStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (r *MemoryMessageRepository) ListWorldNPCsAtLocation(_ context.Context, worldID, locationID, locationName string) ([]domain.NPC, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := make(map[string]bool)
	var out []domain.NPC
	for _, list := range r.roomNPCs {
		for _, n := range list {
			if seen[n.ID] {
				continue
			}
			if n.WorldID != "" && n.WorldID != worldID {
				continue
			}
			if isLocationMatch(n.HomeLocation, locationID, locationName, locationName) ||
				isLocationMatch(n.Location, locationID, locationName, locationName) {
				seen[n.ID] = true
				out = append(out, n)
			}
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) ListWorldNPCs(_ context.Context, worldID string) ([]domain.NPC, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	seen := make(map[string]bool)
	var out []domain.NPC
	for _, list := range r.roomNPCs {
		for _, n := range list {
			if seen[n.ID] {
				continue
			}
			if n.WorldID != "" && n.WorldID != worldID {
				continue
			}
			seen[n.ID] = true
			out = append(out, n)
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) ApplyEntityStateTransitionACID(_ context.Context, req EntityStateTransitionRequest) (*EntityStateTransitionResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	if req.EntityType == "" {
		req.EntityType = domain.EntityTypeLocation
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	past := r.getEntityStateAtLocked(req.WorldID, req.EntityType, req.EntityID, req.EffectiveStarTimestamp)
	future := r.listEntityStatesAfterLocked(req.WorldID, req.EntityType, req.EntityID, req.EffectiveStarTimestamp)
	eval := EvaluateBidirectionalTransition(past, future, req)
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

	created := domain.WorldEntityState{
		ID:                     domain.NewULID(),
		WorldID:                req.WorldID,
		EntityType:             req.EntityType,
		EntityID:               req.EntityID,
		Status:                 strings.ToLower(strings.TrimSpace(req.TargetStatus)),
		PrerequisiteStatus:     prereq,
		StatePayload:           req.StatePayload,
		SummaryEN:              strings.TrimSpace(req.SummaryEN),
		SummaryOriginal:        strings.TrimSpace(req.SummaryOriginal),
		SummaryTranslations:    req.SummaryTranslations,
		SourceLocale:           fallbackStrRepo(req.SourceLocale, domain.DefaultLocale),
		IsMajorEvent:           req.IsMajorEvent,
		EffectiveStarTime:      stPtr,
		EffectiveStarTimestamp: req.EffectiveStarTimestamp,
		CausalCharacterID:      req.CausalCharacterID,
		SourceMessageID:        req.SourceMessageID,
		CreatedAt:              time.Now().UTC().Format(time.RFC3339),
	}
	r.entityStates = append(r.entityStates, created)
	eval.State = &created
	return &eval, nil
}

func (r *MemoryMessageRepository) ListLocationVisuals(_ context.Context, worldID, locationID string, maxStarTs int64) ([]domain.LocationVisual, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	list := r.locationVisuals[worldID+"|"+locationID]
	var out []domain.LocationVisual
	for _, vis := range list {
		if maxStarTs >= 0 && vis.EffectiveStarTimestamp > maxStarTs {
			continue
		}
		out = append(out, vis)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp < out[j].EffectiveStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (r *MemoryMessageRepository) AppendLocationVisual(_ context.Context, vis domain.LocationVisual) error {
	if vis.LocationID == "" {
		return nil
	}
	if vis.WorldID == "" {
		vis.WorldID = domain.DefaultWorldID
	}
	if vis.ID == "" {
		vis.ID = domain.NewULID()
	}
	if vis.CreatedAt == "" {
		vis.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := vis.WorldID + "|" + vis.LocationID
	r.locationVisuals[key] = append(r.locationVisuals[key], vis)
	return nil
}

func (r *MemoryMessageRepository) ListNPCGoalStatesAt(_ context.Context, worldID string, npcIDs []string, asOfStarTs int64) (map[string]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]domain.WorldEntityState, len(npcIDs))
	for _, id := range npcIDs {
		if id == "" {
			continue
		}
		var best *domain.WorldEntityState
		for i := range r.entityStates {
			st := r.entityStates[i]
			if st.WorldID != worldID || st.EntityType != domain.EntityTypeNPC || st.EntityID != id {
				continue
			}
			if asOfStarTs >= 0 && st.EffectiveStarTimestamp > asOfStarTs {
				continue
			}
			if !strings.EqualFold(st.Status, domain.EntityStatusGoalUpdated) && !strings.EqualFold(st.Status, domain.EntityStatusDead) {
				continue
			}
			if best == nil ||
				st.EffectiveStarTimestamp > best.EffectiveStarTimestamp ||
				(st.EffectiveStarTimestamp == best.EffectiveStarTimestamp && st.ID > best.ID) {
				cp := st
				best = &cp
			}
		}
		if best != nil {
			out[id] = *best
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) ListNPCTimelineStatesAt(_ context.Context, worldID string, npcIDs []string, asOfStarTs int64) (map[string]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]domain.WorldEntityState, len(npcIDs))
	for _, id := range npcIDs {
		if id == "" {
			continue
		}
		if st := r.getEntityStateAtLocked(worldID, domain.EntityTypeNPC, id, asOfStarTs); st != nil {
			out[id] = *st
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) ListEntityTimelineStates(_ context.Context, worldID, entityType string, entityIDs []string, maxStarTs int64) (map[string][]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	out := make(map[string][]domain.WorldEntityState)
	if len(entityIDs) == 0 || strings.TrimSpace(entityType) == "" {
		return out, nil
	}
	want := make(map[string]bool, len(entityIDs))
	for _, id := range entityIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			want[trimmed] = true
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != entityType || !want[st.EntityID] {
			continue
		}
		if maxStarTs >= 0 && st.EffectiveStarTimestamp > maxStarTs {
			continue
		}
		out[st.EntityID] = append(out[st.EntityID], st)
	}
	for id := range out {
		list := out[id]
		sort.Slice(list, func(i, j int) bool {
			if list[i].EffectiveStarTimestamp != list[j].EffectiveStarTimestamp {
				return list[i].EffectiveStarTimestamp < list[j].EffectiveStarTimestamp
			}
			return list[i].ID < list[j].ID
		})
		out[id] = list
	}
	return out, nil
}

func inferLocationDefaults(name, regionID string) (security, traffic, env string) {
	lower := strings.ToLower(name)
	security = domain.SecurityNormal
	traffic = domain.TrafficMedium
	env = domain.EnvOutdoorMild
	if strings.Contains(lower, "酒館") || strings.Contains(lower, "tavern") || strings.Contains(lower, "塔") || strings.Contains(lower, "tower") || strings.Contains(lower, "鋪") || strings.Contains(lower, "forge") || strings.Contains(lower, "城") || strings.Contains(lower, "公會") {
		security = domain.SecuritySafe
		env = domain.EnvIndoor
	} else if strings.Contains(lower, "森林") || strings.Contains(lower, "荒原") || strings.Contains(lower, "暗巷") || strings.Contains(lower, "廢墟") || strings.Contains(lower, "forest") || strings.Contains(lower, "ruins") || strings.Contains(lower, "alley") {
		security = domain.SecurityDangerous
		traffic = domain.TrafficLow
		env = domain.EnvHarsh
	}
	if strings.Contains(regionID, "frontier") {
		security = domain.SecurityDangerous
	}
	return security, traffic, env
}
