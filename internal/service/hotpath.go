package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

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
	isHotLatest := beforeID == ""
	cacheHit := false
	var rows []domain.Message

	if isHotLatest && s.cache != nil {
		cached, hit, err := s.cache.GetLatest(ctx, roomID, limit)
		if err != nil && s.logger != nil {
			s.logger.Warn("chat_hotpath.cache_read_failed", "room_id", roomID, "error", err.Error())
		} else if hit {
			rows = cached
			cacheHit = true
		}
	}

	if !cacheHit {
		var err error
		rows, err = s.repo.FetchCursorPage(ctx, roomID, beforeID, limit)
		if err != nil {
			return domain.MessagesResponse{}, err
		}
		if isHotLatest && s.cache != nil {
			if err := s.cache.PutLatest(ctx, roomID, limit, rows, 60*time.Second); err != nil && s.logger != nil {
				s.logger.Warn("chat_hotpath.cache_write_failed", "room_id", roomID, "error", err.Error())
			}
		}
	}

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
