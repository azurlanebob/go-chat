package repository

import (
	"context"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

// MessageRepository persists and queries chat messages using cursor pagination (never OFFSET).
type MessageRepository interface {
	FetchCursorPage(ctx context.Context, roomID string, beforeID string, limit int) ([]domain.Message, error)
	SaveMessage(ctx context.Context, msg domain.Message) error
}

// CharacterMessageRepository extends MessageRepository with character-scoped cursor pagination and causality filtering.
type CharacterMessageRepository interface {
	FetchCursorPageForCharacter(ctx context.Context, roomID, characterID, beforeID string, limit int, maxStarTimestamp int64) ([]domain.Message, error)
}

// MessageTranslationRepository persists and queries per-message translations in chat_message_translations.
type MessageTranslationRepository interface {
	GetTranslations(ctx context.Context, messageIDs []string, locale string) (map[string]string, error)
	SaveTranslation(ctx context.Context, messageID, locale, translatedContent string) error
	GetMessagesByIDs(ctx context.Context, messageIDs []string) ([]domain.Message, error)
}

// CanonicalContentUpdater persists asynchronously backfilled Canonical English text onto chat_messages.content.
type CanonicalContentUpdater interface {
	UpdateCanonicalContent(ctx context.Context, messageID, canonicalContent string) error
}

// CharacterKnowledgeRepository retrieves and persists a character's public appearance, identity card,
// timeline state, per-NPC isolated knowledge, and causality-filtered room traces.
type CharacterKnowledgeRepository interface {
	GetCharacterVisibility(ctx context.Context, characterID string) (*domain.PlayerCharacterContext, error)
	UpdateCharacterCard(ctx context.Context, characterID, name string, vis domain.VisibilityProfile, card domain.IdentityCard) error
	ListNPCKnowledge(ctx context.Context, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error)
	ListNPCKnowledgeInWorld(ctx context.Context, worldID, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error)
	SaveNPCKnowledge(ctx context.Context, fact domain.NPCKnowledgeFact) error
	AdvanceCharacterStarTime(ctx context.Context, characterID string, nextTime domain.StarTime) (*domain.PlayerCharacterContext, error)
	UpdateCharacterPosition(ctx context.Context, characterID string, posX, posY, posZ int64, heading, travelMode string) error
	AppendCharacterStoryFact(ctx context.Context, characterID, field, value string, starTime domain.StarTime, suspected bool) error
	GetRoomScene(ctx context.Context, roomID string) (*domain.SceneSnapshot, error)
	SaveRoomScene(ctx context.Context, roomID string, scene domain.SceneSnapshot) error
	FetchMessagesByCausality(ctx context.Context, roomID string, maxStarTimestamp int64, limit int) ([]domain.Message, error)
}

// RoomNPCRepository persists and queries NPC rosters and room presence states (anchored vs companion).
type RoomNPCRepository interface {
	ListRoomNPCs(ctx context.Context, roomID string) ([]domain.NPC, error)
	UpsertRoomNPC(ctx context.Context, roomID string, npc domain.NPC) error
	SaveRoomNPCStates(ctx context.Context, roomID string, npcs []domain.NPC) error
	UpdateNPCAnomalies(ctx context.Context, npcID string, anomalies []domain.NPCAnomaly) error
}

// RelationshipEvaluationUpdate captures pairwise affinity, trust, evaluation summary, and agenda/hook/debt deltas
// for both NPC->Character and NPC->NPC relationships.
type RelationshipEvaluationUpdate struct {
	WorldID               string
	NPCID                 string
	TargetType            string // "character" | "npc"
	TargetID              string
	AffinityDelta         int
	TrustDelta            int
	EvaluationSummary     string
	ShortTermAgenda       *string
	PendingHook           *string
	PendingDebtDelta      int64
	ClearPendingDebt      bool
	PendingDebtCurrencyID string
	ImpressionTags        []string
	Thought               string
	AcquaintanceStatus    string
	StarTimestamp         int64
}

// NPCRelationshipRepository persists isolated per-(world, npc, target_type, target_id) affinity, trust,
// subjective evaluation, short-term agenda/hooks/debts, impression tags, and backend-only 1-3 round thoughts.
type NPCRelationshipRepository interface {
	GetRelationship(ctx context.Context, worldID, npcID, targetCharacterID string) (*domain.NPCPlayerRelationship, error)
	GetRelationshipByTarget(ctx context.Context, worldID, npcID, targetType, targetID string) (*domain.NPCPlayerRelationship, error)
	ListNPCToNPCRelationships(ctx context.Context, worldID string, npcIDs []string) ([]domain.NPCPlayerRelationship, error)
	UpsertRelationship(ctx context.Context, rel domain.NPCPlayerRelationship) error
	UpdateRelationshipDelta(ctx context.Context, worldID, npcID, targetCharacterID string, affinityDelta int, impressionTags []string, thought string, acquaintanceStatus string, starTs int64) (*domain.NPCPlayerRelationship, error)
	ApplyRelationshipEvaluation(ctx context.Context, req RelationshipEvaluationUpdate) (*domain.NPCPlayerRelationship, error)
}

// NPCMemoryRepository persists per-(world, npc, character) compressed short-term summaries and recent event windows.
type NPCMemoryRepository interface {
	GetMemorySummary(ctx context.Context, worldID, npcID, targetCharacterID string) (*domain.NPCMemorySummary, error)
	SaveMemorySummary(ctx context.Context, mem domain.NPCMemorySummary) error
}

// ActorAvatarRepository (also aliased as NPCAvatarRepository) persists and queries unified
// append-only actor_avatars timelines (npc & character) ordered by Star Calendar.
type ActorAvatarRepository interface {
	// ListActorAvatars returns avatars for (actorType, actorID). When maxStarTimestamp >= 0, enforces effective_star_timestamp <= maxStarTimestamp.
	ListActorAvatars(ctx context.Context, actorType, actorID string, maxStarTimestamp int64) ([]domain.ActorAvatar, error)
	ListActorAvatarsBatch(ctx context.Context, actorType string, actorIDs []string, maxStarTimestamp int64) (map[string][]domain.ActorAvatar, error)
	AppendActorAvatar(ctx context.Context, avatar domain.ActorAvatar) error
	UpdateActorVisualSeed(ctx context.Context, actorType, actorID, appearanceSeedPrompt string, visualSeed int64) error

	// Backward-compatible NPC wrapper methods
	ListNPCAvatars(ctx context.Context, npcID string, maxStarTimestamp int64) ([]domain.ActorAvatar, error)
	ListNPCAvatarsBatch(ctx context.Context, npcIDs []string, maxStarTimestamp int64) (map[string][]domain.ActorAvatar, error)
	AppendNPCAvatar(ctx context.Context, avatar domain.ActorAvatar) error
	UpdateNPCVisualSeed(ctx context.Context, npcID, appearanceSeedPrompt string, visualSeed int64) error
}

// NPCAvatarRepository aliases ActorAvatarRepository for compatibility.
type NPCAvatarRepository = ActorAvatarRepository

// ObjectUploader uploads generated binary assets to S3-compatible object storage (e.g. Cloudflare R2).
type ObjectUploader interface {
	PutObject(ctx context.Context, objectKey, contentType string, body []byte) (publicURL string, err error)
}

// HotCache caches the newest messages per room to absorb frequent room-open reads.
type HotCache interface {
	GetLatest(ctx context.Context, roomID string, limit int) ([]domain.Message, bool, error)
	PutLatest(ctx context.Context, roomID string, limit int, messages []domain.Message, ttl time.Duration) error
	InvalidateRoom(ctx context.Context, roomID string) error
}

// LocaleHotCache extends HotCache with per-locale message caching, term translation cache, and active room locales.
type LocaleHotCache interface {
	GetLatestForLocale(ctx context.Context, roomID string, limit int, locale string) ([]domain.Message, bool, error)
	PutLatestForLocale(ctx context.Context, roomID string, limit int, locale string, messages []domain.Message, ttl time.Duration) error
	InvalidateRoomLocale(ctx context.Context, roomID, locale string) error
	GetTermTranslation(ctx context.Context, term, targetLocale string) (string, bool, error)
	PutTermTranslation(ctx context.Context, term, targetLocale, translated string, ttl time.Duration) error
	TrackRoomLocale(ctx context.Context, roomID, connID, locale string) error
	UntrackRoomLocale(ctx context.Context, roomID, connID string) error
	ActiveRoomLocales(ctx context.Context, roomID string) ([]string, error)
}

// CharacterHotCache caches the newest character-scoped messages per room/locale/star-timestamp.
type CharacterHotCache interface {
	GetLatestForCharacter(ctx context.Context, roomID, characterID string, limit int, locale string, viewerStarTimestamp int64) ([]domain.Message, bool, error)
	PutLatestForCharacter(ctx context.Context, roomID, characterID string, limit int, locale string, viewerStarTimestamp int64, messages []domain.Message, ttl time.Duration) error
}

// RoomStateCache caches live room scene & NPC roster snapshots in Redis Sentinel across Pods.
type RoomStateCache interface {
	GetRoomState(ctx context.Context, roomID string) (*domain.RoomContext, bool, error)
	PutRoomState(ctx context.Context, roomID string, rc domain.RoomContext, ttl time.Duration) error
}

// PubSubBroker distributes real-time room events across stateless WebSocket Pods.
type PubSubBroker interface {
	Publish(ctx context.Context, roomID string, event domain.WSEvent) error
	Subscribe(ctx context.Context, roomID string) (<-chan domain.WSEvent, func(), error)
}

// WorldPackRepository persists and queries genre-agnostic WorldPack configurations from TiDB.
type WorldPackRepository interface {
	GetWorldPack(ctx context.Context, worldID string) (*domain.WorldPack, error)
	ListWorldPacks(ctx context.Context) ([]domain.WorldPack, error)
	UpsertWorldPack(ctx context.Context, wp domain.WorldPack) error
}

// WorldPackCache caches serialized WorldPack configurations in Redis Sentinel.
type WorldPackCache interface {
	GetWorldPack(ctx context.Context, worldID string) (*domain.WorldPack, bool, error)
	PutWorldPack(ctx context.Context, worldID string, wp domain.WorldPack, ttl time.Duration) error
	InvalidateWorldPack(ctx context.Context, worldID string) error
}

// EconomyRepository persists multi-genre currencies, wallets, item templates, and inventories
// with atomic ACID row-locking settlement for Layer 1 validation.
type EconomyRepository interface {
	ListCurrencies(ctx context.Context, worldID string) ([]domain.Currency, error)
	GetDefaultCurrency(ctx context.Context, worldID string) (*domain.Currency, error)
	ListItemTemplates(ctx context.Context, worldID string) ([]domain.ItemTemplate, error)
	GetItemTemplateByCode(ctx context.Context, worldID, code string) (*domain.ItemTemplate, error)
	GetWallet(ctx context.Context, worldID, ownerType, ownerID, currencyID string) (*domain.Wallet, error)
	ListWallets(ctx context.Context, worldID, ownerType, ownerID string) ([]domain.Wallet, error)
	EnsureWallet(ctx context.Context, worldID, ownerType, ownerID, currencyID string, initialBalance int64, starTs int64) (*domain.Wallet, error)
	ListInventories(ctx context.Context, worldID, ownerType, ownerID string) ([]domain.InventoryItem, error)
	GetInventoryItemByID(ctx context.Context, worldID, inventoryID string) (*domain.InventoryItem, error)
	ListLocationLazyFateCandidates(ctx context.Context, worldID, locationID, locationName string) ([]domain.InventoryItem, error)
	ListItemEntityStates(ctx context.Context, worldID, inventoryID string, maxStarTs int64) ([]domain.WorldEntityState, error)
	UpsertInventoryItem(ctx context.Context, item domain.InventoryItem) error
	TransferCurrencyACID(ctx context.Context, req CurrencyTransferRequest) (*CurrencyTransferResult, error)
	TransferItemACID(ctx context.Context, req ItemTransferRequest) (*ItemTransferResult, error)
	ConsumeOrUseItemACID(ctx context.Context, req ItemUseRequest) (*ItemUseResult, error)
	ApplyItemFateUpdateACID(ctx context.Context, req ItemFateUpdateRequest) (*ItemFateUpdateResult, error)
	FindNPCItemProvenance(ctx context.Context, worldID, npcID, templateCode, itemQuery string, asOfStarTs int64) (*ItemProvenanceRecord, error)
	ListNPCGivenItemProvenance(ctx context.Context, worldID, npcID string, asOfStarTs int64) ([]ItemProvenanceRecord, error)
}

// WorldTimelineRepository persists locations, append-only world_entity_states with bidirectional
// Star Calendar causality enforcement, and append-only location_visuals.
type WorldTimelineRepository interface {
	ResolveOrCreateLocation(ctx context.Context, worldID, locationName, regionID string, starTs int64, wp *domain.WorldPack) (*domain.Location, error)
	GetLocationByID(ctx context.Context, worldID, locationID string) (*domain.Location, error)
	FindLocationAtPoint(ctx context.Context, worldID string, x, y, z, asOfStarTs int64) (*domain.Location, error)
	ListLocationsInChunkRadius(ctx context.Context, worldID string, cx, cy, radiusChunks int, asOfStarTs int64) ([]domain.Location, error)
	CreateSpatialLocation(ctx context.Context, loc domain.Location) (*domain.Location, error)
	ListWorldMapLocations(ctx context.Context, worldID string, asOfStarTs int64, chunkX, chunkY *int, radiusChunks int) ([]domain.Location, map[string]*domain.WorldEntityState, map[string]*domain.WorldEntityState, error)
	UpdateLocationVisualSeed(ctx context.Context, worldID, locationID, seedPrompt string, visualSeed int64) error
	GetEntityStateAt(ctx context.Context, worldID, entityType, entityID string, asOfStarTs int64) (*domain.WorldEntityState, error)
	ListEntityStatesAfter(ctx context.Context, worldID, entityType, entityID string, afterStarTs int64) ([]domain.WorldEntityState, error)
	GetActiveWeatherAt(ctx context.Context, worldID, locationID string, asOfStarTs int64) (*domain.WorldEntityState, error)
	ListWeatherOverlapping(ctx context.Context, worldID, locationID string, fromStarTs, toStarTs int64) ([]domain.WorldEntityState, error)
	ListWorldNPCsAtLocation(ctx context.Context, worldID, locationID, locationName string) ([]domain.NPC, error)
	ListLocationObjectsAt(ctx context.Context, worldID, locationID string, asOfStarTs int64, limit int) ([]domain.VisibleLocationObject, error)
	ApplyEntityStateTransitionACID(ctx context.Context, req EntityStateTransitionRequest) (*EntityStateTransitionResult, error)
	ListLocationVisuals(ctx context.Context, worldID, locationID string, maxStarTs int64) ([]domain.LocationVisual, error)
	AppendLocationVisual(ctx context.Context, vis domain.LocationVisual) error
	ListNPCGoalStatesAt(ctx context.Context, worldID string, npcIDs []string, asOfStarTs int64) (map[string]domain.WorldEntityState, error)
	ListNPCTimelineStatesAt(ctx context.Context, worldID string, npcIDs []string, asOfStarTs int64) (map[string]domain.WorldEntityState, error)
	ListEntityTimelineStates(ctx context.Context, worldID, entityType string, entityIDs []string, maxStarTs int64) (map[string][]domain.WorldEntityState, error)
}

// WorldNPCLookupRepository provides world-wide NPC lookup across all rooms for deduplication
// and cross-NPC initial acquaintance linking.
type WorldNPCLookupRepository interface {
	ListWorldNPCs(ctx context.Context, worldID string) ([]domain.NPC, error)
}

// CreationManagementRepository provides confirmed creation, alias binding, macro-region footprints,
// and creator-only minimal-impact editing for NPCs and locations.
type CreationManagementRepository interface {
	CreateMacroRegion(ctx context.Context, reg domain.MacroRegionFootprint) (*domain.MacroRegionFootprint, error)
	ListMacroRegions(ctx context.Context, worldID string, asOfStarTs int64) ([]domain.MacroRegionFootprint, error)
	GetNPCByID(ctx context.Context, worldID, npcID string) (*domain.NPC, error)
	UpdateNPCMutable(ctx context.Context, npc domain.NPC) error
	AddNPCAliases(ctx context.Context, worldID, npcID string, newAliases []string) ([]string, error)
	AddLocationAliases(ctx context.Context, worldID, locationID string, newAliases []string) ([]string, error)
	UpdateLocationMutable(ctx context.Context, loc domain.Location) (*domain.Location, error)
	CheckNPCTruenameConflict(ctx context.Context, worldID, candidateName, excludeNPCID string) (bool, string, error)
}

// LLMLogRepository persists 7-day retention LLM debug traces for prompt/raw JSON replay and latency diagnosis.
type LLMLogRepository interface {
	SaveLLMLog(ctx context.Context, entry domain.LLMLogEntry) error
}

// LLMProviderRepository loads ordered, enabled LLM provider definitions from TiDB.
type LLMProviderRepository interface {
	ListEnabledLLMProviders(ctx context.Context) ([]domain.LLMProviderConfig, error)
}

// StorybookRepository persists auto-segmented story chapters, async generated titles,
// and multi-perspective story_participants indexes without duplicating message content.
type StorybookRepository interface {
	GetLatestChapter(ctx context.Context, worldID, roomID, characterID string) (*domain.Chapter, error)
	CreateChapter(ctx context.Context, chapter domain.Chapter) error
	UpdateChapterEnd(ctx context.Context, chapterID string, endStarTs int64) error
	UpdateChapterTitle(ctx context.Context, chapterID, titleCanonical string, translations map[string]string, titleStatus string) error
	SaveStoryParticipants(ctx context.Context, participants []domain.StoryParticipant) error
	ListChapterMessages(ctx context.Context, chapterID string, limit int) ([]domain.Message, error)
}
