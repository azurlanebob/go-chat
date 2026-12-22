package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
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

const vramLockKey = "azurlane:vram:gpu_lock"

var releaseVRAMLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

// AcquireVRAMLock acquires a distributed GPU/VRAM mutex in Redis Sentinel so local
// ComfyUI rendering and local Ollama inference never contend for 16GB VRAM concurrently.
func (s *RedisSentinelStore) AcquireVRAMLock(ctx context.Context, owner string, ttl time.Duration) (func(context.Context) error, error) {
	if ttl <= 0 {
		ttl = 210 * time.Second
	}
	token := fmt.Sprintf("%s:%s", owner, domain.NewULID())
	for {
		ok, err := s.client.SetNX(ctx, vramLockKey, token, ttl).Result()
		if err != nil {
			return nil, fmt.Errorf("redis setnx vram lock: %w", err)
		}
		if ok {
			return func(relCtx context.Context) error {
				return releaseVRAMLockScript.Run(relCtx, s.client, []string{vramLockKey}, token).Err()
			}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *RedisSentinelStore) cacheKey(roomID string, limit int) string {
	return fmt.Sprintf("gochat:room:%s:latest:%d", roomID, limit)
}

func (s *RedisSentinelStore) cacheKeyLocale(roomID string, limit int, locale string) string {
	return fmt.Sprintf("gochat:room:%s:latest:%d:%s", roomID, limit, domain.NormalizeLocale(locale))
}

func (s *RedisSentinelStore) roomLocalesKey(roomID string) string {
	return fmt.Sprintf("gochat:room:%s:locales", roomID)
}

func (s *RedisSentinelStore) termKey(term, targetLocale string) string {
	sum := sha256.Sum256([]byte(term))
	return fmt.Sprintf("gochat:term:%s:%s", hex.EncodeToString(sum[:8]), domain.NormalizeLocale(targetLocale))
}

func (s *RedisSentinelStore) roomChannel(roomID string) string {
	return fmt.Sprintf("chat:pubsub:room:%s", roomID)
}

func (s *RedisSentinelStore) GetLatest(ctx context.Context, roomID string, limit int) ([]domain.Message, bool, error) {
	return s.GetLatestForLocale(ctx, roomID, limit, domain.DefaultLocale)
}

func (s *RedisSentinelStore) PutLatest(ctx context.Context, roomID string, limit int, messages []domain.Message, ttl time.Duration) error {
	return s.PutLatestForLocale(ctx, roomID, limit, domain.DefaultLocale, messages, ttl)
}

func (s *RedisSentinelStore) GetLatestForLocale(ctx context.Context, roomID string, limit int, locale string) ([]domain.Message, bool, error) {
	raw, err := s.client.Get(ctx, s.cacheKeyLocale(roomID, limit, locale)).Bytes()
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

func (s *RedisSentinelStore) PutLatestForLocale(ctx context.Context, roomID string, limit int, locale string, messages []domain.Message, ttl time.Duration) error {
	raw, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, s.cacheKeyLocale(roomID, limit, locale), raw, ttl).Err()
}

func (s *RedisSentinelStore) InvalidateRoomLocale(ctx context.Context, roomID, locale string) error {
	pattern := fmt.Sprintf("gochat:room:%s:latest:*:%s", roomID, domain.NormalizeLocale(locale))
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

func (s *RedisSentinelStore) GetTermTranslation(ctx context.Context, term, targetLocale string) (string, bool, error) {
	val, err := s.client.Get(ctx, s.termKey(term, targetLocale)).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (s *RedisSentinelStore) PutTermTranslation(ctx context.Context, term, targetLocale, translated string, ttl time.Duration) error {
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	return s.client.Set(ctx, s.termKey(term, targetLocale), translated, ttl).Err()
}

func (s *RedisSentinelStore) TrackRoomLocale(ctx context.Context, roomID, connID, locale string) error {
	key := s.roomLocalesKey(roomID)
	if err := s.client.HSet(ctx, key, connID, domain.NormalizeLocale(locale)).Err(); err != nil {
		return err
	}
	return s.client.Expire(ctx, key, 12*time.Hour).Err()
}

func (s *RedisSentinelStore) UntrackRoomLocale(ctx context.Context, roomID, connID string) error {
	return s.client.HDel(ctx, s.roomLocalesKey(roomID), connID).Err()
}

func (s *RedisSentinelStore) ActiveRoomLocales(ctx context.Context, roomID string) ([]string, error) {
	vals, err := s.client.HGetAll(ctx, s.roomLocalesKey(roomID)).Result()
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(vals))
	for _, loc := range vals {
		seen[domain.NormalizeLocale(loc)] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for loc := range seen {
		out = append(out, loc)
	}
	sort.Strings(out)
	return out, nil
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

func (s *RedisSentinelStore) worldPackKey(worldID string) string {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	return fmt.Sprintf("worldpack:%s", worldID)
}

func (s *RedisSentinelStore) GetWorldPack(ctx context.Context, worldID string) (*domain.WorldPack, bool, error) {
	raw, err := s.client.Get(ctx, s.worldPackKey(worldID)).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var wp domain.WorldPack
	if err := json.Unmarshal(raw, &wp); err != nil {
		return nil, false, err
	}
	return &wp, true, nil
}

func (s *RedisSentinelStore) PutWorldPack(ctx context.Context, worldID string, wp domain.WorldPack, ttl time.Duration) error {
	raw, err := json.Marshal(wp)
	if err != nil {
		return err
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return s.client.Set(ctx, s.worldPackKey(worldID), raw, ttl).Err()
}

func (s *RedisSentinelStore) InvalidateWorldPack(ctx context.Context, worldID string) error {
	return s.client.Del(ctx, s.worldPackKey(worldID)).Err()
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

	out := make(chan domain.WSEvent, 512)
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
	mu          sync.RWMutex
	vramSem     chan struct{}
	cache       map[string][]domain.Message
	roomStates  map[string]domain.RoomContext
	roomLocales map[string]map[string]string
	termCache   map[string]string
	worldPacks  map[string]domain.WorldPack
	subs        map[string]map[chan domain.WSEvent]struct{}
}

func NewMemoryCacheAndBroker() *MemoryCacheAndBroker {
	return &MemoryCacheAndBroker{
		vramSem:     make(chan struct{}, 1),
		cache:       make(map[string][]domain.Message),
		roomStates:  make(map[string]domain.RoomContext),
		roomLocales: make(map[string]map[string]string),
		termCache:   make(map[string]string),
		worldPacks:  make(map[string]domain.WorldPack),
		subs:        make(map[string]map[chan domain.WSEvent]struct{}),
	}
}

func (m *MemoryCacheAndBroker) AcquireVRAMLock(ctx context.Context, _ string, _ time.Duration) (func(context.Context) error, error) {
	if m.vramSem == nil {
		return func(context.Context) error { return nil }, nil
	}
	select {
	case m.vramSem <- struct{}{}:
		var once sync.Once
		return func(context.Context) error {
			once.Do(func() {
				<-m.vramSem
			})
			return nil
		}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *MemoryCacheAndBroker) GetWorldPack(_ context.Context, worldID string) (*domain.WorldPack, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	wp, ok := m.worldPacks[worldID]
	if !ok {
		return nil, false, nil
	}
	cp := wp
	return &cp, true, nil
}

func (m *MemoryCacheAndBroker) PutWorldPack(_ context.Context, worldID string, wp domain.WorldPack, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.worldPacks[worldID] = wp
	return nil
}

func (m *MemoryCacheAndBroker) InvalidateWorldPack(_ context.Context, worldID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.worldPacks, worldID)
	return nil
}

func (m *MemoryCacheAndBroker) GetRoomState(_ context.Context, roomID string) (*domain.RoomContext, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rc, ok := m.roomStates[roomID]
	if !ok {
		return nil, false, nil
	}
	copied := rc.Clone()
	return &copied, true, nil
}

func (m *MemoryCacheAndBroker) PutRoomState(_ context.Context, roomID string, rc domain.RoomContext, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.roomStates[roomID] = rc.Clone()
	return nil
}

func (m *MemoryCacheAndBroker) GetLatest(ctx context.Context, roomID string, limit int) ([]domain.Message, bool, error) {
	return m.GetLatestForLocale(ctx, roomID, limit, domain.DefaultLocale)
}

func (m *MemoryCacheAndBroker) PutLatest(ctx context.Context, roomID string, limit int, messages []domain.Message, ttl time.Duration) error {
	return m.PutLatestForLocale(ctx, roomID, limit, domain.DefaultLocale, messages, ttl)
}

func (m *MemoryCacheAndBroker) GetLatestForLocale(_ context.Context, roomID string, limit int, locale string) ([]domain.Message, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	msgs, ok := m.cache[fmt.Sprintf("%s:%d:%s", roomID, limit, domain.NormalizeLocale(locale))]
	if !ok {
		return nil, false, nil
	}
	return append([]domain.Message(nil), msgs...), true, nil
}

func (m *MemoryCacheAndBroker) PutLatestForLocale(_ context.Context, roomID string, limit int, locale string, messages []domain.Message, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cache[fmt.Sprintf("%s:%d:%s", roomID, limit, domain.NormalizeLocale(locale))] = append([]domain.Message(nil), messages...)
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

func (m *MemoryCacheAndBroker) InvalidateRoomLocale(_ context.Context, roomID, locale string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := roomID + ":"
	suffix := ":" + domain.NormalizeLocale(locale)
	for k := range m.cache {
		if len(k) >= len(prefix)+len(suffix) && k[:len(prefix)] == prefix && k[len(k)-len(suffix):] == suffix {
			delete(m.cache, k)
		}
	}
	return nil
}

func (m *MemoryCacheAndBroker) GetTermTranslation(_ context.Context, term, targetLocale string) (string, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v, ok := m.termCache[term+"|"+domain.NormalizeLocale(targetLocale)]
	return v, ok, nil
}

func (m *MemoryCacheAndBroker) PutTermTranslation(_ context.Context, term, targetLocale, translated string, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.termCache[term+"|"+domain.NormalizeLocale(targetLocale)] = translated
	return nil
}

func (m *MemoryCacheAndBroker) TrackRoomLocale(_ context.Context, roomID, connID, locale string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.roomLocales[roomID] == nil {
		m.roomLocales[roomID] = make(map[string]string)
	}
	m.roomLocales[roomID][connID] = domain.NormalizeLocale(locale)
	return nil
}

func (m *MemoryCacheAndBroker) UntrackRoomLocale(_ context.Context, roomID, connID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.roomLocales[roomID] != nil {
		delete(m.roomLocales[roomID], connID)
	}
	return nil
}

func (m *MemoryCacheAndBroker) ActiveRoomLocales(_ context.Context, roomID string) ([]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	seen := make(map[string]struct{})
	for _, loc := range m.roomLocales[roomID] {
		seen[domain.NormalizeLocale(loc)] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for loc := range seen {
		out = append(out, loc)
	}
	sort.Strings(out)
	return out, nil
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
	ch := make(chan domain.WSEvent, 512)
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
