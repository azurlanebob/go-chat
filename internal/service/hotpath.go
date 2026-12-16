package service

import (
	"context"
	"log/slog"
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
	repo   repository.MessageRepository
	cache  repository.HotCache
	logger *slog.Logger
}

func NewHotPathService(repo repository.MessageRepository, cache repository.HotCache, logger *slog.Logger) *HotPathService {
	return &HotPathService{repo: repo, cache: cache, logger: logger}
}

func (s *HotPathService) ListMessages(ctx context.Context, roomID string, beforeID string, limit int) (domain.MessagesResponse, error) {
	ctx, span := tracer.Start(ctx, "HotPathService.ListMessages")
	defer span.End()
	span.SetAttributes(
		attribute.String("chat.room_id", roomID),
		attribute.Int("chat.limit", limit),
		attribute.Bool("chat.has_cursor", beforeID != ""),
		attribute.String("engine", domain.EngineName),
	)

	isHotLatest := beforeID == ""
	cacheHit := false
	var rows []domain.Message

	if isHotLatest && s.cache != nil {
		cCtx, cSpan := tracer.Start(ctx, "redis.hot_cache.get")
		cached, hit, err := s.cache.GetLatest(cCtx, roomID, limit)
		cSpan.SetAttributes(attribute.Bool("cache.hit", hit), attribute.String("db.system", "redis"))
		if err != nil {
			cSpan.RecordError(err)
			cSpan.SetStatus(codes.Error, err.Error())
			if s.logger != nil {
				s.logger.Warn("chat_hotpath.cache_read_failed", "room_id", roomID, "error", err.Error())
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
		rows, err = s.repo.FetchCursorPage(dbCtx, roomID, beforeID, limit)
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

		if isHotLatest && s.cache != nil {
			pCtx, pSpan := tracer.Start(ctx, "redis.hot_cache.put")
			pSpan.SetAttributes(attribute.String("db.system", "redis"))
			if err := s.cache.PutLatest(pCtx, roomID, limit, rows, 60*time.Second); err != nil {
				pSpan.RecordError(err)
				if s.logger != nil {
					s.logger.Warn("chat_hotpath.cache_write_failed", "room_id", roomID, "error", err.Error())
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
