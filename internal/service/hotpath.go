package service

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
)

var tracer = otel.Tracer("azurlanebob/go-chat/hotpath")

// HotPathService implements the exact OpenAPI 3.1 contract shared with laravel-api.
type HotPathService struct {
	repo         repository.MessageRepository
	charRepo     repository.CharacterMessageRepository
	transRepo    repository.MessageTranslationRepository
	avatarRepo   repository.NPCAvatarRepository
	timelineRepo repository.WorldTimelineRepository
	cache        repository.HotCache
	locCache     repository.LocaleHotCache
	charCache    repository.CharacterHotCache
	logger       *slog.Logger
}

func NewHotPathService(repo repository.MessageRepository, cache repository.HotCache, logger *slog.Logger) *HotPathService {
	var charRepo repository.CharacterMessageRepository
	if cr, ok := repo.(repository.CharacterMessageRepository); ok {
		charRepo = cr
	}
	var transRepo repository.MessageTranslationRepository
	if tr, ok := repo.(repository.MessageTranslationRepository); ok {
		transRepo = tr
	}
	var avatarRepo repository.NPCAvatarRepository
	if ar, ok := repo.(repository.NPCAvatarRepository); ok {
		avatarRepo = ar
	}
	var timelineRepo repository.WorldTimelineRepository
	if tlr, ok := repo.(repository.WorldTimelineRepository); ok {
		timelineRepo = tlr
	}
	var locCache repository.LocaleHotCache
	if lc, ok := cache.(repository.LocaleHotCache); ok {
		locCache = lc
	}
	var charCache repository.CharacterHotCache
	if cc, ok := cache.(repository.CharacterHotCache); ok {
		charCache = cc
	}
	return &HotPathService{
		repo:         repo,
		charRepo:     charRepo,
		transRepo:    transRepo,
		avatarRepo:   avatarRepo,
		timelineRepo: timelineRepo,
		cache:        cache,
		locCache:     locCache,
		charCache:    charCache,
		logger:       logger,
	}
}

func (s *HotPathService) ListMessages(ctx context.Context, roomID string, beforeID string, limit int) (domain.MessagesResponse, error) {
	return s.ListMessagesForViewer(ctx, roomID, beforeID, limit, domain.DefaultLocale, 0)
}

func (s *HotPathService) ListMessagesForLocale(ctx context.Context, roomID string, beforeID string, limit int, viewerLocale string) (domain.MessagesResponse, error) {
	return s.ListMessagesForViewer(ctx, roomID, beforeID, limit, viewerLocale, 0)
}

func (s *HotPathService) ListMessagesForViewer(ctx context.Context, roomID string, beforeID string, limit int, viewerLocale string, viewerStarTimestamp int64) (domain.MessagesResponse, error) {
	return s.ListMessagesForViewerCharacter(ctx, roomID, beforeID, limit, viewerLocale, viewerStarTimestamp, "")
}

func (s *HotPathService) ListMessagesForViewerCharacter(ctx context.Context, roomID string, beforeID string, limit int, viewerLocale string, viewerStarTimestamp int64, characterID string) (domain.MessagesResponse, error) {
	locale := domain.NormalizeLocale(viewerLocale)
	ctx, span := tracer.Start(ctx, "HotPathService.ListMessages")
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.String("chat.character_id", characterID),
		attribute.Int("chat.limit", limit),
		attribute.Bool("chat.has_cursor", beforeID != ""),
		attribute.String("chat.locale", locale),
		attribute.String("engine", domain.EngineName),
	)

	isHotLatest := beforeID == "" && (characterID != "" || viewerStarTimestamp <= 0)
	cacheHit := false
	var rows []domain.Message

	if isHotLatest && s.cache != nil {
		cCtx, cSpan := tracer.Start(ctx, "redis.hot_cache.get")
		var (
			cached []domain.Message
			hit    bool
			err    error
		)
		if characterID != "" && s.charCache != nil {
			cached, hit, err = s.charCache.GetLatestForCharacter(cCtx, roomID, characterID, limit, locale, viewerStarTimestamp)
		} else if characterID == "" && s.locCache != nil {
			cached, hit, err = s.locCache.GetLatestForLocale(cCtx, roomID, limit, locale)
		} else if characterID == "" && locale == domain.DefaultLocale {
			cached, hit, err = s.cache.GetLatest(cCtx, roomID, limit)
		}
		cSpan.SetAttributes(attribute.Bool("cache.hit", hit), attribute.String("db.system", "redis"))
		if err != nil {
			cSpan.RecordError(err)
			cSpan.SetStatus(codes.Error, err.Error())
			if s.logger != nil {
				s.logger.Warn("chat_hotpath.cache_read_failed", "room_id", roomID, "character_id", characterID, "locale", locale, "error", err.Error())
			}
		} else if hit {
			rows = cached
			cacheHit = true
		}
		cSpan.End()
	}

	if !cacheHit {
		dbCtx, dbSpan := tracer.Start(ctx, "tidb.cursor_query")
		dbSpan.SetAttributes(
			attribute.String("db.system", "mysql"),
			attribute.String("db.name", "azurlane"),
			attribute.String("db.operation", "SELECT"),
			attribute.String("db.sql.table", "chat_messages"),
		)
		var err error
		if characterID != "" && s.charRepo != nil {
			rows, err = s.charRepo.FetchCursorPageForCharacter(dbCtx, roomID, characterID, beforeID, limit, viewerStarTimestamp)
		} else {
			rows, err = s.repo.FetchCursorPage(dbCtx, roomID, beforeID, limit)
		}
		if err != nil {
			dbSpan.RecordError(err)
			dbSpan.SetStatus(codes.Error, err.Error())
			dbSpan.End()
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
			return domain.MessagesResponse{}, err
		}
		dbSpan.SetAttributes(attribute.Int("db.rows_returned", len(rows)))
		dbSpan.End()

		var transMap map[string]string
		needTranslations := locale != domain.DefaultLocale
		if !needTranslations {
			for _, r := range rows {
				if (r.OriginalContent == nil && (r.SourceLocale == "" || r.SourceLocale == domain.DefaultLocale) && domain.ContainsNonEnglishScript(r.Content)) ||
					(r.SourceLocale != "" && r.SourceLocale != domain.DefaultLocale && strings.TrimSpace(r.Content) == "") {
					needTranslations = true
					break
				}
			}
		}
		if needTranslations && s.transRepo != nil && len(rows) > 0 {
			ids := make([]string, 0, len(rows))
			for _, r := range rows {
				ids = append(ids, r.ID)
			}
			if loaded, tErr := s.transRepo.GetTranslations(ctx, ids, locale); tErr == nil {
				transMap = loaded
			}
		}

		var avatarsByNPC map[string][]domain.ActorAvatar
		var avatarsByChar map[string][]domain.ActorAvatar
		if s.avatarRepo != nil && len(rows) > 0 {
			seenNPC := make(map[string]bool)
			seenChar := make(map[string]bool)
			var npcIDs []string
			var charIDs []string
			for _, r := range rows {
				if r.SenderType == domain.SenderNPC && r.SenderID != "" && !seenNPC[r.SenderID] {
					seenNPC[r.SenderID] = true
					npcIDs = append(npcIDs, r.SenderID)
				} else if r.SenderType == domain.SenderUser {
					charKey := r.CharacterID
					if strings.HasPrefix(r.SenderID, "char:") {
						charKey = strings.TrimPrefix(r.SenderID, "char:")
					}
					if charKey != "" && !seenChar[charKey] {
						seenChar[charKey] = true
						charIDs = append(charIDs, charKey)
					}
				}
			}
			if len(npcIDs) > 0 {
				if loaded, aErr := s.avatarRepo.ListActorAvatarsBatch(ctx, domain.ActorTypeNPC, npcIDs, -1); aErr == nil {
					avatarsByNPC = loaded
				}
			}
			if len(charIDs) > 0 {
				if loaded, aErr := s.avatarRepo.ListActorAvatarsBatch(ctx, domain.ActorTypeCharacter, charIDs, -1); aErr == nil {
					avatarsByChar = loaded
				}
			}
		}

		anyPending := false
		for i := range rows {
			rows[i] = domain.ResolveMessageForLocale(rows[i], locale, transMap[rows[i].ID])
			if rows[i].StarTimestamp == 0 && rows[i].SceneSnapshot != nil && rows[i].SceneSnapshot.StarTimestamp > 0 {
				rows[i].StarTimestamp = rows[i].SceneSnapshot.StarTimestamp
			}
			msgTs := rows[i].StarTimestamp
			capTs := msgTs
			switch {
			case msgTs > 0 && viewerStarTimestamp > 0:
				if viewerStarTimestamp < msgTs {
					capTs = viewerStarTimestamp
				}
			case msgTs == 0 && viewerStarTimestamp > 0:
				capTs = viewerStarTimestamp
			}
			if rows[i].SenderType == domain.SenderNPC && len(avatarsByNPC[rows[i].SenderID]) > 0 {
				if avURL, _ := domain.ResolveAvatarAt(avatarsByNPC[rows[i].SenderID], capTs); avURL != "" {
					rows[i].SenderAvatarURL = domain.StrPtr(avURL)
				}
			} else if rows[i].SenderType == domain.SenderUser {
				charKey := rows[i].CharacterID
				if strings.HasPrefix(rows[i].SenderID, "char:") {
					charKey = strings.TrimPrefix(rows[i].SenderID, "char:")
				}
				if charKey != "" && len(avatarsByChar[charKey]) > 0 {
					if avURL, _ := domain.ResolveAvatarAt(avatarsByChar[charKey], capTs); avURL != "" {
						rows[i].SenderAvatarURL = domain.StrPtr(avURL)
					}
				}
			}
			if rows[i].TranslationPending {
				anyPending = true
			}
		}

		if isHotLatest && s.cache != nil && !anyPending && len(rows) > 0 {
			pCtx, pSpan := tracer.Start(ctx, "redis.hot_cache.put")
			pSpan.SetAttributes(attribute.String("db.system", "redis"))
			var putErr error
			if characterID != "" && s.charCache != nil {
				putErr = s.charCache.PutLatestForCharacter(pCtx, roomID, characterID, limit, locale, viewerStarTimestamp, rows, 60*time.Second)
			} else if characterID == "" && s.locCache != nil {
				putErr = s.locCache.PutLatestForLocale(pCtx, roomID, limit, locale, rows, 60*time.Second)
			} else if characterID == "" && locale == domain.DefaultLocale {
				putErr = s.cache.PutLatest(pCtx, roomID, limit, rows, 60*time.Second)
			}
			if putErr != nil {
				pSpan.RecordError(putErr)
				if s.logger != nil {
					s.logger.Warn("chat_hotpath.cache_write_failed", "room_id", roomID, "locale", locale, "error", putErr.Error())
				}
			}
			pSpan.End()
		}
	}

	span.SetAttributes(attribute.Bool("cache.hit", cacheHit))

	hasMore := len(rows) > limit
	items := rows
	if hasMore {
		items = rows[:limit]
	}
	if items == nil {
		items = []domain.Message{}
	}

	var nextCursor *string
	if hasMore && len(items) > 0 {
		lastID := items[len(items)-1].ID
		nextCursor = &lastID
	}

	return domain.MessagesResponse{
		Data: items,
		Meta: domain.MessagesMeta{
			NextCursor: nextCursor,
			HasMore:    hasMore,
			CacheHit:   cacheHit,
			Engine:     domain.EngineName,
		},
	}, nil
}

func (s *HotPathService) ListActorAvatars(ctx context.Context, actorType, actorID string, asOfStarTimestamp int64) ([]domain.ActorAvatar, error) {
	if s.avatarRepo == nil || actorID == "" {
		return nil, nil
	}
	list, err := s.avatarRepo.ListActorAvatars(ctx, actorType, actorID, asOfStarTimestamp)
	if err != nil {
		return nil, err
	}
	out := make([]domain.ActorAvatar, len(list))
	for i, av := range list {
		av.VisualPrompt = ""
		out[i] = av
	}
	return out, nil
}

func (s *HotPathService) ListNPCAvatars(ctx context.Context, npcID string, asOfStarTimestamp int64) ([]domain.ActorAvatar, error) {
	return s.ListActorAvatars(ctx, domain.ActorTypeNPC, npcID, asOfStarTimestamp)
}

func (s *HotPathService) ListLocationVisuals(ctx context.Context, worldID, locationID string, asOfStarTimestamp int64) ([]domain.LocationVisual, error) {
	if s.timelineRepo == nil || locationID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	list, err := s.timelineRepo.ListLocationVisuals(ctx, worldID, locationID, asOfStarTimestamp)
	if err != nil {
		return nil, err
	}
	_, filtered := domain.ResolveLocationVisualAt(list, asOfStarTimestamp)
	return filtered, nil
}

func (s *HotPathService) GetLocationState(ctx context.Context, worldID, locationID string, asOfStarTimestamp int64, locale string) (*domain.Location, string, string, string, []domain.VisibleLocationObject, error) {
	if s.timelineRepo == nil || locationID == "" {
		return nil, domain.EntityStatusIntact, "", "", nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	loc, err := s.timelineRepo.GetLocationByID(ctx, worldID, locationID)
	if err != nil || loc == nil {
		return nil, domain.EntityStatusIntact, "", "", nil, err
	}
	status := loc.DefaultStatus
	if status == "" {
		status = domain.EntityStatusIntact
	}
	summary := ""
	if st, sErr := s.timelineRepo.GetEntityStateAt(ctx, worldID, domain.EntityTypeLocation, loc.ID, asOfStarTimestamp); sErr == nil && st != nil {
		status = st.Status
		summary = st.ResolveSummaryForLocale(domain.NormalizeLocale(locale))
	}
	visualURL := ""
	if visuals, vErr := s.timelineRepo.ListLocationVisuals(ctx, worldID, loc.ID, asOfStarTimestamp); vErr == nil && len(visuals) > 0 {
		visualURL, _ = domain.ResolveLocationVisualAt(visuals, asOfStarTimestamp)
	}
	objs, _ := s.timelineRepo.ListLocationObjectsAt(ctx, worldID, loc.ID, asOfStarTimestamp, 5)
	return loc, status, summary, visualURL, objs, nil
}
