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
	client      *redis.Client
	logger      *slog.Logger
	vramLockKey string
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

	return &RedisSentinelStore{client: client, logger: logger, vramLockKey: defaultVRAMLockKey}, nil
}

func (s *RedisSentinelStore) SetVRAMLockKey(key string) {
	if key != "" {
		s.vramLockKey = key
	}
}

func (s *RedisSentinelStore) effectiveVRAMLockKey() string {
	if s != nil && s.vramLockKey != "" {
		return s.vramLockKey
	}
	return defaultVRAMLockKey
}

func (s *RedisSentinelStore) Close() error {
	return s.client.Close()
}

// IsTokenRevoked checks the shared unprefixed Redis DB 1 key `auth:revoked:{jti}` written by laravel-api on logout.
func (s *RedisSentinelStore) IsTokenRevoked(ctx context.Context, jti string) (bool, error) {
	if s == nil || s.client == nil || jti == "" {
		return false, nil
	}
	n, err := s.client.Exists(ctx, "auth:revoked:"+jti).Result()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

const defaultVRAMLockKey = "lock:gpu:win11"

var releaseVRAMLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

var renewVRAMLockScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`)

// AcquireVRAMLock acquires a distributed GPU/VRAM mutex in Redis Sentinel with automatic
// TTL renewal heartbeat so local ComfyUI rendering and local Ollama inference strictly
// maintain concurrency=1 across pods without premature expiry or deadlocks.
func (s *RedisSentinelStore) AcquireVRAMLock(ctx context.Context, owner string, ttl time.Duration) (func(context.Context) error, error) {
	if ttl <= 0 {
		ttl = 210 * time.Second
	}
	lockKey := s.effectiveVRAMLockKey()
	token := fmt.Sprintf("%s:%s", owner, domain.NewULID())
	for {
		ok, err := s.client.SetNX(ctx, lockKey, token, ttl).Result()
		if err != nil {
			return nil, fmt.Errorf("redis setnx vram lock: %w", err)
		}
		if ok {
			stopRenew := make(chan struct{})
			renewDone := make(chan struct{})
			renewInterval := ttl / 3
			if renewInterval < 5*time.Second {
				renewInterval = 5 * time.Second
			}
			ttlMs := ttl.Milliseconds()
			go func() {
				defer close(renewDone)
				ticker := time.NewTicker(renewInterval)
				defer ticker.Stop()
				for {
					select {
					case <-stopRenew:
						return
					case <-ticker.C:
						rCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
						_, rErr := renewVRAMLockScript.Run(rCtx, s.client, []string{lockKey}, token, ttlMs).Result()
						cancel()
						if rErr != nil && s.logger != nil {
							s.logger.Warn("vram_lock.renew_failed", "key", lockKey, "error", rErr.Error())
						}
					}
				}
			}()

			var once sync.Once
			return func(relCtx context.Context) error {
				var relErr error
				once.Do(func() {
					close(stopRenew)
					<-renewDone
					relErr = releaseVRAMLockScript.Run(relCtx, s.client, []string{lockKey}, token).Err()
				})
				return relErr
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

func (s *RedisSentinelStore) cacheKeyCharacter(roomID, characterID string, limit int, locale string, viewerStarTimestamp int64) string {
	normLocale := domain.NormalizeLocale(locale)
	if characterID == "" && viewerStarTimestamp <= 0 {
		return s.cacheKeyLocale(roomID, limit, normLocale)
	}
	return fmt.Sprintf("gochat:room:%s:latest:%d:c%s:t%d:%s", roomID, limit, characterID, viewerStarTimestamp, normLocale)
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

func (s *RedisSentinelStore) GetLatestForCharacter(ctx context.Context, roomID, characterID string, limit int, locale string, viewerStarTimestamp int64) ([]domain.Message, bool, error) {
	raw, err := s.client.Get(ctx, s.cacheKeyCharacter(roomID, characterID, limit, locale, viewerStarTimestamp)).Bytes()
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

func (s *RedisSentinelStore) PutLatestForCharacter(ctx context.Context, roomID, characterID string, limit int, locale string, viewerStarTimestamp int64, messages []domain.Message, ttl time.Duration) error {
	raw, err := json.Marshal(messages)
	if err != nil {
		return err
	}
	return s.client.Set(ctx, s.cacheKeyCharacter(roomID, characterID, limit, locale, viewerStarTimestamp), raw, ttl).Err()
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
	revokedJTIs map[string]time.Time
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
		revokedJTIs: make(map[string]time.Time),
	}
}

func (m *MemoryCacheAndBroker) RevokeToken(_ context.Context, jti string, ttl time.Duration) {
	if jti == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revokedJTIs == nil {
		m.revokedJTIs = make(map[string]time.Time)
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	m.revokedJTIs[jti] = time.Now().Add(ttl)
}

func (m *MemoryCacheAndBroker) IsTokenRevoked(_ context.Context, jti string) (bool, error) {
	if jti == "" {
		return false, nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	exp, ok := m.revokedJTIs[jti]
	if !ok {
		return false, nil
	}
	return time.Now().Before(exp), nil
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

func (m *MemoryCacheAndBroker) GetLatestForCharacter(_ context.Context, roomID, characterID string, limit int, locale string, viewerStarTimestamp int64) ([]domain.Message, bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	key := fmt.Sprintf("%s:%d:%s", roomID, limit, domain.NormalizeLocale(locale))
	if characterID != "" || viewerStarTimestamp > 0 {
		key = fmt.Sprintf("%s:%d:c%s:t%d:%s", roomID, limit, characterID, viewerStarTimestamp, domain.NormalizeLocale(locale))
	}
	msgs, ok := m.cache[key]
	if !ok {
		return nil, false, nil
	}
	return append([]domain.Message(nil), msgs...), true, nil
}

func (m *MemoryCacheAndBroker) PutLatestForCharacter(_ context.Context, roomID, characterID string, limit int, locale string, viewerStarTimestamp int64, messages []domain.Message, _ time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	key := fmt.Sprintf("%s:%d:%s", roomID, limit, domain.NormalizeLocale(locale))
	if characterID != "" || viewerStarTimestamp > 0 {
		key = fmt.Sprintf("%s:%d:c%s:t%d:%s", roomID, limit, characterID, viewerStarTimestamp, domain.NormalizeLocale(locale))
	}
	m.cache[key] = append([]domain.Message(nil), messages...)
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
