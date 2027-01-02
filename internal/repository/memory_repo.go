package repository

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

type memoryStoryFact struct {
	Field     string
	Value     string
	StarTime  domain.StarTime
	Suspected bool
}

// MemoryMessageRepository is a thread-safe in-memory repository used for unit tests
// and local bootstrap before TiDB credentials are attached.
type MemoryMessageRepository struct {
	mu            sync.RWMutex
	messages      map[string][]domain.Message
	translations  map[string]map[string]string // messageID -> locale -> translatedText
	characters    map[string]domain.PlayerCharacterContext
	storyFacts    map[string][]memoryStoryFact
	knowledge     map[string][]domain.NPCKnowledgeFact // worldID|npcID -> facts
	relationships map[string]domain.NPCPlayerRelationship
	memories      map[string]domain.NPCMemorySummary
	rooms         map[string]domain.SceneSnapshot
	roomNPCs      map[string][]domain.NPC
	actorAvatars  map[string][]domain.ActorAvatar
	worldPacks    map[string]domain.WorldPack
	currencies      map[string]domain.Currency
	wallets         map[string]domain.Wallet
	itemTemplates   map[string]domain.ItemTemplate
	inventories     map[string]domain.InventoryItem
	locations         map[string]domain.Location
	macroRegions      map[string]domain.MacroRegionFootprint
	entityStates      []domain.WorldEntityState
	locationVisuals   map[string][]domain.LocationVisual
	llmLogs           []domain.LLMLogEntry
	llmProviders      []domain.LLMProviderConfig
	chapters          map[string]domain.Chapter
	storyParticipants map[string]domain.StoryParticipant
}

func NewMemoryMessageRepository() *MemoryMessageRepository {
	zeroST := domain.StarTime{Year: 0, Month: 1, Day: 1, Hour: 0, Minute: 0}
	now := time.Now().UTC().Format(time.RFC3339)
	defaultWP := domain.DefaultMedievalWorldPack()
	repo := &MemoryMessageRepository{
		messages:      make(map[string][]domain.Message),
		translations:  make(map[string]map[string]string),
		characters:    make(map[string]domain.PlayerCharacterContext),
		storyFacts:    make(map[string][]memoryStoryFact),
		knowledge:     make(map[string][]domain.NPCKnowledgeFact),
		relationships: make(map[string]domain.NPCPlayerRelationship),
		memories:      make(map[string]domain.NPCMemorySummary),
		rooms:         make(map[string]domain.SceneSnapshot),
		roomNPCs:      make(map[string][]domain.NPC),
		worldPacks: map[string]domain.WorldPack{
			defaultWP.ID: defaultWP,
		},
		currencies:      make(map[string]domain.Currency),
		wallets:         make(map[string]domain.Wallet),
		itemTemplates:   make(map[string]domain.ItemTemplate),
		inventories:     make(map[string]domain.InventoryItem),
		locations:         make(map[string]domain.Location),
		macroRegions:      make(map[string]domain.MacroRegionFootprint),
		locationVisuals:   make(map[string][]domain.LocationVisual),
		chapters:          make(map[string]domain.Chapter),
		storyParticipants: make(map[string]domain.StoryParticipant),
		actorAvatars: map[string][]domain.ActorAvatar{
			"npc:npc-innkeeper": {
				{
					ID:                     "01JFAVATAR0000000000000001",
					WorldID:                domain.DefaultWorldID,
					ActorType:              domain.ActorTypeNPC,
					ActorID:                "npc-innkeeper",
					NPCID:                  "npc-innkeeper",
					EffectiveStarTime:      &zeroST,
					EffectiveStarTimestamp: 0,
					ImageURL:               "https://cdn.azurlane.uk/npcs/npc-innkeeper/0_initial.jpg",
					AppearanceDelta:        "Initial baseline appearance",
					TriggerReason:          domain.AvatarTriggerInitialSpawn,
					CreatedAt:              now,
				},
			},
			"npc:npc-knight": {
				{
					ID:                     "01JFAVATAR0000000000000002",
					WorldID:                domain.DefaultWorldID,
					ActorType:              domain.ActorTypeNPC,
					ActorID:                "npc-knight",
					NPCID:                  "npc-knight",
					EffectiveStarTime:      &zeroST,
					EffectiveStarTimestamp: 0,
					ImageURL:               "https://cdn.azurlane.uk/npcs/npc-knight/0_initial.jpg",
					AppearanceDelta:        "Initial baseline appearance",
					TriggerReason:          domain.AvatarTriggerInitialSpawn,
					CreatedAt:              now,
				},
			},
		},
	}
	repo.seedDefaultMedievalEconomy()
	repo.seedDefaultMedievalLocations()
	repo.seedInitialResidentNPCTimeline()
	return repo
}

func (r *MemoryMessageRepository) seedInitialResidentNPCTimeline() {
	zeroST := domain.StarTime{Year: 0, Month: 1, Day: 1, Hour: 0, Minute: 0}
	now := time.Now().UTC().Format(time.RFC3339)
	wp := domain.DefaultMedievalWorldPack()
	for _, res := range wp.EffectiveInitialResidents() {
		home := strings.TrimSpace(res.HomeLocation)
		if home == "" {
			home = wp.GenreRules.DefaultScene.Location
		}
		locID := ""
		for _, loc := range r.locations {
			if loc.WorldID == wp.ID && (strings.EqualFold(loc.Name, home) || strings.EqualFold(loc.CanonicalName, home)) {
				locID = loc.ID
				break
			}
		}
		r.entityStates = append(r.entityStates, domain.WorldEntityState{
			ID:                 domain.NewULID(),
			WorldID:            wp.ID,
			EntityType:         domain.EntityTypeNPC,
			EntityID:           res.ID,
			Status:             domain.EntityStatusPresent,
			PrerequisiteStatus: domain.EntityStatusAlive,
			StatePayload: map[string]any{
				"location_id":            locID,
				"location":               home,
				"presence_status":        domain.NPCMobilityAnchored,
				"companion_character_id": "",
			},
			EffectiveStarTime:      &zeroST,
			EffectiveStarTimestamp: 0,
			SourceLocale:           domain.DefaultLocale,
			CreatedAt:              now,
		})
	}
}

func (r *MemoryMessageRepository) GetWorldPack(_ context.Context, worldID string) (*domain.WorldPack, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	wp, ok := r.worldPacks[worldID]
	if !ok {
		return nil, nil
	}
	cp := wp
	return &cp, nil
}

func (r *MemoryMessageRepository) ListWorldPacks(_ context.Context) ([]domain.WorldPack, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.WorldPack, 0, len(r.worldPacks))
	for _, wp := range r.worldPacks {
		out = append(out, wp)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *MemoryMessageRepository) UpsertWorldPack(_ context.Context, wp domain.WorldPack) error {
	if wp.ID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.worldPacks[wp.ID] = wp
	return nil
}

func (r *MemoryMessageRepository) SaveCharacterVisibility(_ context.Context, char domain.PlayerCharacterContext) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if char.WorldID == "" {
		char.WorldID = domain.DefaultWorldID
	}
	if char.StartingStarTime == nil {
		st := domain.DefaultStarTime()
		char.StartingStarTime = &st
	}
	if char.CurrentStarTime == nil {
		st := *char.StartingStarTime
		char.CurrentStarTime = &st
	}
	if char.CurrentStarTimestamp == 0 {
		char.CurrentStarTimestamp = char.CurrentStarTime.ToTimestamp()
	}
	if char.Age <= 0 {
		char.Age = 20
	}
	if char.BirthStarTimestamp == 0 {
		char.BirthStarYear = char.StartingStarTime.Year - char.Age
		char.BirthStarTimestamp = char.StartingStarTime.ToTimestamp() - int64(char.Age)*domain.MinutesPerYear
	}
	r.characters[char.ID] = *char.Clone()
	return nil
}

func (r *MemoryMessageRepository) GetCharacterVisibility(_ context.Context, characterID string) (*domain.PlayerCharacterContext, error) {
	if characterID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	c, ok := r.characters[characterID]
	if !ok {
		return nil, nil
	}
	return c.Clone(), nil
}

func (r *MemoryMessageRepository) UpdateCharacterCard(_ context.Context, characterID, name string, vis domain.VisibilityProfile, card domain.IdentityCard) error {
	if characterID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	existing := r.characters[characterID]
	existing.ID = characterID
	if name != "" {
		existing.Name = name
	}
	existing.VisibilityProfile = vis.Clone()
	existing.IdentityCard = card.Clone()
	r.characters[characterID] = existing
	return nil
}

func (r *MemoryMessageRepository) AdvanceCharacterStarTime(_ context.Context, characterID string, nextTime domain.StarTime) (*domain.PlayerCharacterContext, error) {
	if characterID == "" {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.characters[characterID]
	if !ok {
		return nil, nil
	}
	norm := nextTime.Normalize()
	ts := norm.ToTimestamp()
	c.CurrentStarTime = &norm
	c.CurrentStarTimestamp = ts
	if c.BirthStarTimestamp != 0 {
		c.Age = domain.DeriveAge(c.BirthStarTimestamp, ts)
	}
	r.characters[characterID] = c
	copyChar := c
	return &copyChar, nil
}

func (r *MemoryMessageRepository) UpdateCharacterPosition(_ context.Context, characterID string, posX, posY, posZ int64, heading, travelMode string) error {
	if characterID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.characters[characterID]
	if !ok {
		return nil
	}
	c.PosX = posX
	c.PosY = posY
	c.PosZ = posZ
	if strings.TrimSpace(heading) != "" {
		c.LastHeading = strings.TrimSpace(heading)
	}
	if strings.TrimSpace(travelMode) != "" {
		c.TravelMode = strings.TrimSpace(travelMode)
	}
	r.characters[characterID] = c
	return nil
}

func (r *MemoryMessageRepository) AppendCharacterStoryFact(_ context.Context, characterID, field, value string, starTime domain.StarTime, suspected bool) error {
	if characterID == "" || value == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := starTime.Normalize()
	nowIso := time.Now().UTC().Format(time.RFC3339)

	c, ok := r.characters[characterID]
	isConflict := false
	if ok && field == "name" {
		if c.Name != "" && c.Name != "無名旅人" && c.Name != value {
			isConflict = true
			for i := range c.IdentityCard.Names {
				if c.IdentityCard.Names[i].Status == domain.CardStatusConfirmed {
					c.IdentityCard.Names[i].Status = domain.CardStatusSuspected
				}
			}
		} else if c.Name == "" || c.Name == "無名旅人" {
			c.Name = value
		}
		status := domain.CardStatusConfirmed
		if suspected || isConflict {
			status = domain.CardStatusSuspected
		}
		if !hasMemEntry(c.IdentityCard.Names, value) {
			c.IdentityCard.Names = append(c.IdentityCard.Names, domain.CardEntry{
				Value:            value,
				Status:           status,
				RecordedAt:       nowIso,
				RecordedStarTime: &norm,
				Note:             "故事中自報姓名",
			})
		}
		r.characters[characterID] = c
	}
	r.storyFacts[characterID] = append(r.storyFacts[characterID], memoryStoryFact{
		Field:     field,
		Value:     value,
		StarTime:  norm,
		Suspected: suspected || isConflict,
	})
	return nil
}

func hasMemEntry(list domain.CardEntryList, val string) bool {
	for _, e := range list {
		if strings.EqualFold(e.Value, val) && e.Status != domain.CardStatusHistorical {
			return true
		}
	}
	return false
}

func (r *MemoryMessageRepository) SaveNPCKnowledge(_ context.Context, fact domain.NPCKnowledgeFact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fact.WorldID == "" {
		fact.WorldID = domain.DefaultWorldID
	}
	if fact.Visibility == "" {
		fact.Visibility = domain.KnowledgeVisibilityCharacter
	}
	if fact.LearnedStarTime != nil && fact.LearnedStarTimestamp == 0 {
		fact.LearnedStarTimestamp = fact.LearnedStarTime.ToTimestamp()
	}
	key := fact.WorldID + "|" + fact.NPCID
	if domain.IsDuplicateNPCKnowledgeFact(r.knowledge[key], fact) {
		return nil
	}
	r.knowledge[key] = append(r.knowledge[key], fact)
	return nil
}

func (r *MemoryMessageRepository) ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error) {
	return r.ListNPCKnowledgeInWorld(ctx, domain.DefaultWorldID, npcID, targetCharacterID, asOfStarTimestamp)
}

func (r *MemoryMessageRepository) ListNPCKnowledgeInWorld(_ context.Context, worldID, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := worldID + "|" + npcID
	list := r.knowledge[key]
	out := make([]domain.NPCKnowledgeFact, 0, len(list))
	for _, f := range list {
		if f.TargetCharID != targetCharacterID && f.Visibility != domain.KnowledgeVisibilityWorld {
			continue
		}
		// Causality isolation: ignore facts learned in the future relative to the character's timeline
		if asOfStarTimestamp > 0 && f.LearnedStarTimestamp > 0 && f.LearnedStarTimestamp > asOfStarTimestamp {
			continue
		}
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].LearnedStarTimestamp != out[j].LearnedStarTimestamp {
			return out[i].LearnedStarTimestamp > out[j].LearnedStarTimestamp
		}
		if out[i].LearnedAt != out[j].LearnedAt {
			return out[i].LearnedAt > out[j].LearnedAt
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (r *MemoryMessageRepository) GetRoomScene(_ context.Context, roomID string) (*domain.SceneSnapshot, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	sc, ok := r.rooms[roomID]
	if !ok {
		return nil, nil
	}
	copySc := sc
	return &copySc, nil
}

func (r *MemoryMessageRepository) SaveRoomScene(_ context.Context, roomID string, scene domain.SceneSnapshot) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if scene.WorldID == "" {
		scene.WorldID = domain.DefaultWorldID
	}
	r.rooms[roomID] = scene
	return nil
}

func (r *MemoryMessageRepository) ListRoomNPCs(_ context.Context, roomID string) ([]domain.NPC, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	list := r.roomNPCs[roomID]
	if len(list) == 0 {
		return nil, nil
	}
	out := make([]domain.NPC, len(list))
	copy(out, list)
	return out, nil
}

func (r *MemoryMessageRepository) UpsertRoomNPC(_ context.Context, roomID string, npc domain.NPC) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := r.roomNPCs[roomID]
	for i := range list {
		if list[i].ID == npc.ID {
			list[i] = npc
			r.roomNPCs[roomID] = list
			return nil
		}
	}
	r.roomNPCs[roomID] = append(list, npc)
	return nil
}

func (r *MemoryMessageRepository) SaveRoomNPCStates(_ context.Context, roomID string, npcs []domain.NPC) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := make([]domain.NPC, len(npcs))
	copy(copied, npcs)
	r.roomNPCs[roomID] = copied
	return nil
}

func (r *MemoryMessageRepository) UpdateNPCAnomalies(_ context.Context, npcID string, anomalies []domain.NPCAnomaly) error {
	if npcID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for roomID, list := range r.roomNPCs {
		for i := range list {
			if list[i].ID == npcID {
				list[i].Anomalies = append([]domain.NPCAnomaly(nil), anomalies...)
			}
		}
		r.roomNPCs[roomID] = list
	}
	return nil
}

func relCompositeKey(worldID, npcID, targetType, targetID string) string {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if targetType == "" {
		targetType = domain.RelTargetCharacter
	}
	return worldID + "|" + npcID + "|" + targetType + "|" + targetID
}

func cloneRel(rel domain.NPCPlayerRelationship) domain.NPCPlayerRelationship {
	cp := rel
	cp.ImpressionTags = append([]string(nil), rel.ImpressionTags...)
	cp.RecentThoughts = append([]string(nil), rel.RecentThoughts...)
	return cp
}

func (r *MemoryMessageRepository) GetRelationship(ctx context.Context, worldID, npcID, targetCharacterID string) (*domain.NPCPlayerRelationship, error) {
	return r.GetRelationshipByTarget(ctx, worldID, npcID, domain.RelTargetCharacter, targetCharacterID)
}

func (r *MemoryMessageRepository) GetRelationshipByTarget(_ context.Context, worldID, npcID, targetType, targetID string) (*domain.NPCPlayerRelationship, error) {
	if npcID == "" || targetID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	rel, ok := r.relationships[relCompositeKey(worldID, npcID, targetType, targetID)]
	if !ok {
		return nil, nil
	}
	cp := cloneRel(rel)
	return &cp, nil
}

func (r *MemoryMessageRepository) ListNPCToNPCRelationships(_ context.Context, worldID string, npcIDs []string) ([]domain.NPCPlayerRelationship, error) {
	if len(npcIDs) == 0 {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	allowed := make(map[string]bool, len(npcIDs))
	for _, id := range npcIDs {
		if id != "" {
			allowed[id] = true
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.NPCPlayerRelationship
	for _, rel := range r.relationships {
		if rel.WorldID != worldID || rel.TargetType != domain.RelTargetNPC {
			continue
		}
		if allowed[rel.NPCID] && allowed[rel.TargetCharacterID] {
			out = append(out, cloneRel(rel))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NPCID != out[j].NPCID {
			return out[i].NPCID < out[j].NPCID
		}
		return out[i].TargetCharacterID < out[j].TargetCharacterID
	})
	return out, nil
}

func (r *MemoryMessageRepository) UpsertRelationship(_ context.Context, rel domain.NPCPlayerRelationship) error {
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
		rel.RecentThoughts = append([]string(nil), rel.RecentThoughts[len(rel.RecentThoughts)-domain.MaxRecentThoughts:]...)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.relationships[relCompositeKey(rel.WorldID, rel.NPCID, rel.TargetType, rel.TargetCharacterID)] = cloneRel(rel)
	return nil
}

func (r *MemoryMessageRepository) UpdateRelationshipDelta(ctx context.Context, worldID, npcID, targetCharacterID string, affinityDelta int, impressionTags []string, thought string, acquaintanceStatus string, starTs int64) (*domain.NPCPlayerRelationship, error) {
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

func (r *MemoryMessageRepository) ApplyRelationshipEvaluation(_ context.Context, req RelationshipEvaluationUpdate) (*domain.NPCPlayerRelationship, error) {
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
	key := relCompositeKey(worldID, req.NPCID, targetType, req.TargetID)
	r.mu.Lock()
	defer r.mu.Unlock()

	rel, ok := r.relationships[key]
	if !ok {
		rel = domain.NPCPlayerRelationship{
			ID:                 domain.NewULID(),
			WorldID:            worldID,
			NPCID:              req.NPCID,
			TargetType:         targetType,
			TargetCharacterID:  req.TargetID,
			AcquaintanceStatus: domain.AcquaintanceStranger,
		}
	}
	rel.TargetType = targetType
	rel.Affinity = domain.ClampAffinity(rel.Affinity + domain.ClampAffinityDelta(req.AffinityDelta))
	rel.Trust = domain.ClampTrust(rel.Trust + domain.ClampTrustDelta(req.TrustDelta))
	if req.AcquaintanceStatus != "" {
		rel.AcquaintanceStatus = req.AcquaintanceStatus
	} else {
		rel.AcquaintanceStatus = domain.DeriveAcquaintanceStatus(rel.AcquaintanceStatus, rel.Affinity)
	}
	if strings.TrimSpace(req.EvaluationSummary) != "" {
		rel.EvaluationSummary = strings.TrimSpace(req.EvaluationSummary)
	}
	if req.ShortTermAgenda != nil {
		rel.ShortTermAgenda = strings.TrimSpace(*req.ShortTermAgenda)
	}
	if req.PendingHook != nil {
		rel.PendingHook = strings.TrimSpace(*req.PendingHook)
	}
	if req.ClearPendingDebt {
		rel.PendingDebt = 0
		rel.PendingDebtCurrencyID = ""
	} else if req.PendingDebtDelta != 0 {
		rel.PendingDebt += req.PendingDebtDelta
		if rel.PendingDebt <= 0 {
			rel.PendingDebt = 0
			rel.PendingDebtCurrencyID = ""
		} else if strings.TrimSpace(req.PendingDebtCurrencyID) != "" {
			rel.PendingDebtCurrencyID = strings.TrimSpace(req.PendingDebtCurrencyID)
		}
	}
	rel.ImpressionTags = mergeUniqueTags(rel.ImpressionTags, req.ImpressionTags, 8)
	rel.RecentThoughts = domain.AppendRecentThought(rel.RecentThoughts, req.Thought)
	if req.StarTimestamp > 0 {
		rel.LastInteractionStarTimestamp = req.StarTimestamp
	}
	r.relationships[key] = cloneRel(rel)
	cp := cloneRel(rel)
	return &cp, nil
}

func (r *MemoryMessageRepository) GetMemorySummary(_ context.Context, worldID, npcID, targetCharacterID string) (*domain.NPCMemorySummary, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	mem, ok := r.memories[relCompositeKey(worldID, npcID, domain.RelTargetCharacter, targetCharacterID)]
	if !ok {
		return nil, nil
	}
	cp := mem
	cp.RecentEvents = append([]domain.NPCMemoryEvent(nil), mem.RecentEvents...)
	return &cp, nil
}

func (r *MemoryMessageRepository) SaveMemorySummary(_ context.Context, mem domain.NPCMemorySummary) error {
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
	cp := mem
	cp.RecentEvents = append([]domain.NPCMemoryEvent(nil), mem.RecentEvents...)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.memories[relCompositeKey(mem.WorldID, mem.NPCID, domain.RelTargetCharacter, mem.TargetCharacterID)] = cp
	return nil
}

func mergeUniqueTags(existing, incoming []string, capCount int) []string {
	seen := make(map[string]bool, len(existing)+len(incoming))
	out := make([]string, 0, len(existing)+len(incoming))
	for _, t := range existing {
		clean := strings.TrimSpace(t)
		if clean == "" || seen[strings.ToLower(clean)] {
			continue
		}
		seen[strings.ToLower(clean)] = true
		out = append(out, clean)
	}
	for _, t := range incoming {
		clean := strings.TrimSpace(t)
		if clean == "" || seen[strings.ToLower(clean)] {
			continue
		}
		seen[strings.ToLower(clean)] = true
		out = append(out, clean)
	}
	if capCount > 0 && len(out) > capCount {
		out = out[len(out)-capCount:]
	}
	return out
}

func actorAvatarMemKey(actorType, actorID string) string {
	t := strings.TrimSpace(actorType)
	if t == "" {
		t = domain.ActorTypeNPC
	}
	return t + ":" + strings.TrimSpace(actorID)
}

func (r *MemoryMessageRepository) ListActorAvatars(_ context.Context, actorType, actorID string, maxStarTimestamp int64) ([]domain.ActorAvatar, error) {
	if actorID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return filterMemoryAvatars(r.actorAvatars[actorAvatarMemKey(actorType, actorID)], maxStarTimestamp), nil
}

func (r *MemoryMessageRepository) ListActorAvatarsBatch(_ context.Context, actorType string, actorIDs []string, maxStarTimestamp int64) (map[string][]domain.ActorAvatar, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string][]domain.ActorAvatar, len(actorIDs))
	for _, id := range actorIDs {
		if id == "" {
			continue
		}
		if list := filterMemoryAvatars(r.actorAvatars[actorAvatarMemKey(actorType, id)], maxStarTimestamp); len(list) > 0 {
			out[id] = list
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) AppendActorAvatar(_ context.Context, avatar domain.ActorAvatar) error {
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
	avatar.ActorType = actorType
	avatar.ActorID = actorID
	if actorType == domain.ActorTypeNPC {
		avatar.NPCID = actorID
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if avatar.ID == "" {
		avatar.ID = domain.NewULID()
	}
	if avatar.CreatedAt == "" {
		avatar.CreatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if avatar.EffectiveStarTime != nil && avatar.EffectiveStarTimestamp == 0 {
		avatar.EffectiveStarTimestamp = avatar.EffectiveStarTime.ToTimestamp()
	}
	key := actorAvatarMemKey(actorType, actorID)
	for _, existing := range r.actorAvatars[key] {
		if existing.ID == avatar.ID {
			return nil
		}
	}
	r.actorAvatars[key] = append(r.actorAvatars[key], avatar)

	if actorType == domain.ActorTypeNPC {
		for roomID, list := range r.roomNPCs {
			for i := range list {
				if list[i].ID == actorID {
					list[i].AvatarURL = avatar.ImageURL
					list[i].Avatars = append(list[i].Avatars, avatar)
				}
			}
			r.roomNPCs[roomID] = list
		}
	} else if actorType == domain.ActorTypeCharacter {
		if ch, ok := r.characters[actorID]; ok {
			ch.AvatarURL = avatar.ImageURL
			ch.Avatars = append(ch.Avatars, avatar)
			r.characters[actorID] = ch
		}
	}
	return nil
}

func (r *MemoryMessageRepository) UpdateActorVisualSeed(_ context.Context, actorType, actorID, appearanceSeedPrompt string, visualSeed int64) error {
	if actorID == "" {
		return nil
	}
	if actorType == "" {
		actorType = domain.ActorTypeNPC
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if actorType == domain.ActorTypeNPC {
		for roomID, list := range r.roomNPCs {
			for i := range list {
				if list[i].ID == actorID {
					if appearanceSeedPrompt != "" && list[i].AppearanceSeedPrompt == "" {
						list[i].AppearanceSeedPrompt = appearanceSeedPrompt
					}
					if visualSeed != 0 && list[i].VisualSeed == 0 {
						list[i].VisualSeed = visualSeed
					}
				}
			}
			r.roomNPCs[roomID] = list
		}
	} else if actorType == domain.ActorTypeCharacter {
		if ch, ok := r.characters[actorID]; ok {
			if appearanceSeedPrompt != "" && ch.AppearanceSeedPrompt == "" {
				ch.AppearanceSeedPrompt = appearanceSeedPrompt
			}
			if visualSeed != 0 && ch.VisualSeed == 0 {
				ch.VisualSeed = visualSeed
			}
			r.characters[actorID] = ch
		}
	}
	return nil
}

func (r *MemoryMessageRepository) ListNPCAvatars(ctx context.Context, npcID string, maxStarTimestamp int64) ([]domain.ActorAvatar, error) {
	return r.ListActorAvatars(ctx, domain.ActorTypeNPC, npcID, maxStarTimestamp)
}

func (r *MemoryMessageRepository) ListNPCAvatarsBatch(ctx context.Context, npcIDs []string, maxStarTimestamp int64) (map[string][]domain.ActorAvatar, error) {
	return r.ListActorAvatarsBatch(ctx, domain.ActorTypeNPC, npcIDs, maxStarTimestamp)
}

func (r *MemoryMessageRepository) AppendNPCAvatar(ctx context.Context, avatar domain.ActorAvatar) error {
	if avatar.ActorType == "" {
		avatar.ActorType = domain.ActorTypeNPC
	}
	if avatar.ActorID == "" {
		avatar.ActorID = avatar.NPCID
	}
	return r.AppendActorAvatar(ctx, avatar)
}

func (r *MemoryMessageRepository) UpdateNPCVisualSeed(ctx context.Context, npcID, appearanceSeedPrompt string, visualSeed int64) error {
	return r.UpdateActorVisualSeed(ctx, domain.ActorTypeNPC, npcID, appearanceSeedPrompt, visualSeed)
}

func filterMemoryAvatars(list []domain.NPCAvatar, maxStarTimestamp int64) []domain.NPCAvatar {
	if len(list) == 0 {
		return nil
	}
	out := make([]domain.NPCAvatar, 0, len(list))
	for _, av := range list {
		if maxStarTimestamp >= 0 && av.EffectiveStarTimestamp > maxStarTimestamp {
			continue
		}
		out = append(out, av)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp < out[j].EffectiveStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (r *MemoryMessageRepository) SaveMessage(_ context.Context, msg domain.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if msg.WorldID == "" {
		if msg.SceneSnapshot != nil && msg.SceneSnapshot.WorldID != "" {
			msg.WorldID = msg.SceneSnapshot.WorldID
		} else {
			msg.WorldID = domain.DefaultWorldID
		}
	}
	if msg.StarTimestamp == 0 && msg.SceneSnapshot != nil && msg.SceneSnapshot.StarTimestamp > 0 {
		msg.StarTimestamp = msg.SceneSnapshot.StarTimestamp
	}
	if msg.SourceLocale == "" {
		msg.SourceLocale = domain.DefaultLocale
	} else {
		msg.SourceLocale = domain.NormalizeLocale(msg.SourceLocale)
	}
	if msg.BeatType != "" {
		if msg.SceneSnapshot == nil {
			msg.SceneSnapshot = &domain.SceneSnapshot{BeatType: msg.BeatType}
		} else if msg.SceneSnapshot.BeatType == "" {
			cp := *msg.SceneSnapshot
			cp.BeatType = msg.BeatType
			msg.SceneSnapshot = &cp
		}
	} else if msg.SceneSnapshot != nil && msg.SceneSnapshot.BeatType != "" {
		msg.BeatType = msg.SceneSnapshot.BeatType
	}
	if msg.EntryType == "" {
		msg.EntryType = domain.ResolveEntryType(msg, false)
	}
	r.messages[msg.RoomID] = append(r.messages[msg.RoomID], msg)
	return nil
}

func (r *MemoryMessageRepository) GetTranslations(_ context.Context, messageIDs []string, locale string) (map[string]string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	norm := domain.NormalizeLocale(locale)
	out := make(map[string]string)
	for _, id := range messageIDs {
		if byLoc, ok := r.translations[id]; ok {
			if txt, exists := byLoc[norm]; exists && txt != "" {
				out[id] = txt
			}
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) SaveTranslation(_ context.Context, messageID, locale, translatedContent string) error {
	if messageID == "" || translatedContent == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	norm := domain.NormalizeLocale(locale)
	if r.translations[messageID] == nil {
		r.translations[messageID] = make(map[string]string)
	}
	r.translations[messageID][norm] = translatedContent
	return nil
}

func (r *MemoryMessageRepository) UpdateCanonicalContent(_ context.Context, messageID, canonicalContent string) error {
	if messageID == "" || strings.TrimSpace(canonicalContent) == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for roomID, list := range r.messages {
		for i := range list {
			if list[i].ID == messageID && strings.TrimSpace(list[i].Content) == "" {
				list[i].Content = canonicalContent
				list[i].CanonicalContent = canonicalContent
				r.messages[roomID] = list
				return nil
			}
		}
	}
	return nil
}

func (r *MemoryMessageRepository) GetMessagesByIDs(_ context.Context, messageIDs []string) ([]domain.Message, error) {
	if len(messageIDs) == 0 {
		return nil, nil
	}
	wanted := make(map[string]bool, len(messageIDs))
	for _, id := range messageIDs {
		if id != "" {
			wanted[id] = true
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.Message
	for _, list := range r.messages {
		for _, m := range list {
			if wanted[m.ID] {
				out = append(out, m)
			}
		}
	}
	return out, nil
}

func (r *MemoryMessageRepository) FetchCursorPage(ctx context.Context, roomID string, beforeID string, limit int) ([]domain.Message, error) {
	return r.FetchCursorPageForCharacter(ctx, roomID, "", beforeID, limit, 0)
}

func (r *MemoryMessageRepository) FetchCursorPageForCharacter(_ context.Context, roomID, characterID, beforeID string, limit int, maxStarTimestamp int64) ([]domain.Message, error) {
	r.mu.RLock()
	list := append([]domain.Message(nil), r.messages[roomID]...)
	r.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		return list[i].ID > list[j].ID
	})

	cid := strings.TrimSpace(characterID)
	filtered := make([]domain.Message, 0, limit+1)
	for _, msg := range list {
		if cid != "" && msg.CharacterID != cid {
			continue
		}
		if maxStarTimestamp > 0 {
			msgTs := msg.StarTimestamp
			if msgTs == 0 && msg.SceneSnapshot != nil {
				msgTs = msg.SceneSnapshot.StarTimestamp
			}
			if msgTs > 0 && msgTs > maxStarTimestamp {
				continue
			}
		}
		if beforeID != "" && msg.ID >= beforeID {
			continue
		}
		filtered = append(filtered, msg)
		if len(filtered) >= limit+1 {
			break
		}
	}
	return filtered, nil
}

func (r *MemoryMessageRepository) FetchMessagesByCausality(_ context.Context, roomID string, maxStarTimestamp int64, limit int) ([]domain.Message, error) {
	r.mu.RLock()
	list := append([]domain.Message(nil), r.messages[roomID]...)
	r.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		return list[i].ID > list[j].ID
	})

	filtered := make([]domain.Message, 0, limit)
	for _, msg := range list {
		msgTs := msg.StarTimestamp
		if msgTs == 0 && msg.SceneSnapshot != nil {
			msgTs = msg.SceneSnapshot.StarTimestamp
		}
		if maxStarTimestamp > 0 && msgTs > 0 && msgTs > maxStarTimestamp {
			continue
		}
		filtered = append(filtered, msg)
		if len(filtered) >= limit {
			break
		}
	}
	return filtered, nil
}

func (r *MemoryMessageRepository) SaveLLMLog(_ context.Context, entry domain.LLMLogEntry) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if entry.ID == "" {
		entry.ID = domain.NewULID()
	}
	if entry.WorldID == "" {
		entry.WorldID = domain.DefaultWorldID
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	r.llmLogs = append(r.llmLogs, entry)
	return nil
}

func (r *MemoryMessageRepository) ListLLMLogs() []domain.LLMLogEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.LLMLogEntry, len(r.llmLogs))
	copy(out, r.llmLogs)
	return out
}

func (r *MemoryMessageRepository) SetLLMProviders(providers []domain.LLMProviderConfig) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.llmProviders = append([]domain.LLMProviderConfig(nil), providers...)
}

func (r *MemoryMessageRepository) ListEnabledLLMProviders(_ context.Context) ([]domain.LLMProviderConfig, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.LLMProviderConfig, 0, len(r.llmProviders))
	for _, p := range r.llmProviders {
		if p.IsEnabled {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SortOrder != out[j].SortOrder {
			return out[i].SortOrder < out[j].SortOrder
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}
