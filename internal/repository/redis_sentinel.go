package repository

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/redis/go-redis/v9"
)

// RedisSentinelStore implements both HotCache and PubSubBroker backed by Redis Sentinel HA.
type RedisSentinelStore struct {
	client *redis.Client
	logger *slog.Logger
}

func NewRedisSentinelStore(masterName string, sentinelAddrs []string, password string, logger *slog.Logger) (*RedisSentinelStore, error) {
	client := redis.NewFailoverClient(&redis.FailoverOptions{
		MasterName:    masterName,
		SentinelAddrs: sentinelAddrs,
		Password:      password,
		DB:            1,
		DialTimeout:   3 * time.Second,
		ReadTimeout:   3 * time.Second,
		WriteTimeout:  3 * time.Second,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping redis sentinel: %w", err)
	}

	return &RedisSentinelStore{client: client, logger: logger}, nil
}

func (s *RedisSentinelStore) Close() error {
	return s.client.Close()
}

func (s *RedisSentinelStore) cacheKey(roomID string, limit int) string {
	return fmt.Sprintf("gochat:room:%s:latest:%d", roomID, limit)
}

func (s *RedisSentinelStore) roomChannel(roomID string) string {
	return fmt.Sprintf("chat:pubsub:room:%s", roomID)
}

func (s *RedisSentinelStore) GetLatest(ctx context.Context, roomID string, limit int) ([]domain.Message, bool, error) {
	raw, err := s.client.Get(ctx, s.cacheKey(roomID, limit)).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var msgs []domain.Message
	if err := json.Unmarshal(raw, &msgs); err != nil {
		return nil, false, err
	}
	return msgs, true, nil
}

func (s *RedisSentinelStore) PutLatest(ctx context.Context, roomID string, limit int, messages []domain.Message, ttl time.Duration) error {
	raw, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, s.cacheKey(roomID, limit), raw, ttl).Err()
}

func (s *RedisSentinelStore) InvalidateRoom(ctx context.Context, roomID string) error {
	pattern := fmt.Sprintf("gochat:room:%s:latest:*", roomID)
	iter := s.client.Scan(ctx, 0, pattern, 50).Iterator()
	var keys []string
	for iter.Next(ctx) {
		keys = append(keys, iter.Val())
	}
	if len(keys) > 0 {
		return s.client.Del(ctx, keys...).Err()
	}
	return iter.Err()
}

func (s *RedisSentinelStore) roomStateKey(roomID string) string {
	return fmt.Sprintf("gochat:room:%s:state", roomID)
}

func (s *RedisSentinelStore) GetRoomState(ctx context.Context, roomID string) (*domain.RoomContext, bool, error) {
	raw, err := s.client.Get(ctx, s.roomStateKey(roomID)).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var rc domain.RoomContext
	if err := json.Unmarshal(raw, &rc); err != nil {
		return nil, false, err
	}
	return &rc, true, nil
}

func (s *RedisSentinelStore) PutRoomState(ctx context.Context, roomID string, rc domain.RoomContext, ttl time.Duration) error {
	raw, err := json.Marshal(rc)
	if err != nil {
		return err
	}
	if ttl <= 0 {
		ttl = 6 * time.Hour
	}
	return s.client.Set(ctx, s.roomStateKey(roomID), raw, ttl).Err()
}

func (s *RedisSentinelStore) Publish(ctx context.Context, roomID string, event domain.WSEvent) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return s.client.Publish(ctx, s.roomChannel(roomID), raw).Err()
}

func (s *RedisSentinelStore) Subscribe(ctx context.Context, roomID string) (<-chan domain.WSEvent, func(), error) {
	ps := s.client.Subscribe(ctx, s.roomChannel(roomID))
	if _, err := ps.Receive(ctx); err != nil {
		_ = ps.Close()
		return nil, nil, err
	}

	out := make(chan domain.WSEvent, 64)
	done := make(chan struct{})

	go func() {
		defer close(out)
		ch := ps.Channel()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				var evt domain.WSEvent
				if err := json.Unmarshal([]byte(msg.Payload), &evt); err != nil {
					if s.logger != nil {
						s.logger.Warn("pubsub.unmarshal_failed", "error", err.Error())
					}
					continue
				}
				select {
				case out <- evt:
				default:
					if s.logger != nil {
						s.logger.Warn("pubsub.channel_full_dropping_event", "room_id", roomID)
					}
				}
			}
		}
	}()

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			close(done)
			_ = ps.Close()
		})
	}
	return out, cleanup, nil
}

// MemoryCacheAndBroker is an in-process fallback for unit tests when Redis Sentinel isn't configured.
type MemoryCacheAndBroker struct {
	mu         sync.RWMutex
	cache      map[string][]domain.Message
	roomStates map[string]domain.RoomContext
	subs       map[string]map[chan domain.WSEvent]struct{}
}

func NewMemoryCacheAndBroker() *MemoryCacheAndBroker {
	return &MemoryCacheAndBroker{
		cache:      make(map[string][]domain.Message),
		roomStates: make(map[string]domain.RoomContext),
		subs:       make(map[string]map[chan domain.WSEvent]struct{}),
	}
}

func (m *MemoryCacheAndBroker) GetRoomState(_ context.Context, roomID string) (*domain.RoomContext, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rc, ok := m.roomStates[roomID]
	if !ok {
		return nil, false, nil
	}
	copied := rc
	copied.NPCs = append([]domain.NPC(nil), rc.NPCs...)
	copied.LocationHistory = append([]string(nil), rc.LocationHistory...)
	return &copied, true, nil
}

func (m *MemoryCacheAndBroker) PutRoomState(_ context.Context, roomID string, rc domain.RoomContext, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	copied := rc
	copied.NPCs = append([]domain.NPC(nil), rc.NPCs...)
	copied.LocationHistory = append([]string(nil), rc.LocationHistory...)
	m.roomStates[roomID] = copied
	return nil
}

func (m *MemoryCacheAndBroker) GetLatest(_ context.Context, roomID string, limit int) ([]domain.Message, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	msgs, ok := m.cache[fmt.Sprintf("%s:%d", roomID, limit)]
	if !ok {
		return nil, false, nil
	}
	return append([]domain.Message(nil), msgs...), true, nil
}

func (m *MemoryCacheAndBroker) PutLatest(_ context.Context, roomID string, limit int, messages []domain.Message, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache[fmt.Sprintf("%s:%d", roomID, limit)] = append([]domain.Message(nil), messages...)
	return nil
}

func (m *MemoryCacheAndBroker) InvalidateRoom(_ context.Context, roomID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := roomID + ":"
	for k := range m.cache {
		if len(k) >= len(prefix) && k[:len(prefix)] == prefix {
			delete(m.cache, k)
		}
	}
	return nil
}

func (m *MemoryCacheAndBroker) Publish(_ context.Context, roomID string, event domain.WSEvent) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for ch := range m.subs[roomID] {
		select {
		case ch <- event:
		default:
		}
	}
	return nil
}

func (m *MemoryCacheAndBroker) Subscribe(_ context.Context, roomID string) (<-chan domain.WSEvent, func(), error) {
	ch := make(chan domain.WSEvent, 64)
	m.mu.Lock()
	if m.subs[roomID] == nil {
		m.subs[roomID] = make(map[chan domain.WSEvent]struct{})
	}
	m.subs[roomID][ch] = struct{}{}
	m.mu.Unlock()

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			m.mu.Lock()
			delete(m.subs[roomID], ch)
			m.mu.Unlock()
			close(ch)
		})
	}
	return ch, cleanup, nil
}
