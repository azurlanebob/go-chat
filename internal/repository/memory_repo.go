package repository

import (
	"context"
	"sort"
	"sync"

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
	mu         sync.RWMutex
	messages   map[string][]domain.Message
	characters map[string]domain.PlayerCharacterContext
	storyFacts map[string][]memoryStoryFact
	knowledge  map[string][]domain.NPCKnowledgeFact
	rooms      map[string]domain.SceneSnapshot
}

func NewMemoryMessageRepository() *MemoryMessageRepository {
	return &MemoryMessageRepository{
		messages:   make(map[string][]domain.Message),
		characters: make(map[string]domain.PlayerCharacterContext),
		storyFacts: make(map[string][]memoryStoryFact),
		knowledge:  make(map[string][]domain.NPCKnowledgeFact),
		rooms:      make(map[string]domain.SceneSnapshot),
	}
}

func (r *MemoryMessageRepository) SaveCharacterVisibility(_ context.Context, char domain.PlayerCharacterContext) error {
	r.mu.Lock()
	defer r.mu.Unlock()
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
	r.characters[char.ID] = char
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
	copyChar := c
	return &copyChar, nil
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

func (r *MemoryMessageRepository) AppendCharacterStoryFact(_ context.Context, characterID, field, value string, starTime domain.StarTime, suspected bool) error {
	if characterID == "" || value == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.characters[characterID]
	isConflict := false
	if ok && field == "name" {
		if c.Name != "" && c.Name != "無名旅人" && c.Name != value {
			isConflict = true
		} else {
			c.Name = value
			r.characters[characterID] = c
		}
	}
	r.storyFacts[characterID] = append(r.storyFacts[characterID], memoryStoryFact{
		Field:     field,
		Value:     value,
		StarTime:  starTime.Normalize(),
		Suspected: suspected || isConflict,
	})
	return nil
}

func (r *MemoryMessageRepository) SaveNPCKnowledge(_ context.Context, fact domain.NPCKnowledgeFact) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fact.LearnedStarTime != nil && fact.LearnedStarTimestamp == 0 {
		fact.LearnedStarTimestamp = fact.LearnedStarTime.ToTimestamp()
	}
	key := fact.NPCID + "|" + fact.TargetCharID
	r.knowledge[key] = append(r.knowledge[key], fact)
	return nil
}

func (r *MemoryMessageRepository) ListNPCKnowledge(_ context.Context, npcID, targetCharacterID string, asOfStarTimestamp int64) ([]domain.NPCKnowledgeFact, error) {
	if npcID == "" || targetCharacterID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	key := npcID + "|" + targetCharacterID
	list := r.knowledge[key]
	out := make([]domain.NPCKnowledgeFact, 0, len(list))
	for _, f := range list {
		// Causality isolation: ignore facts learned in the future relative to the character's timeline
		if asOfStarTimestamp > 0 && f.LearnedStarTimestamp > 0 && f.LearnedStarTimestamp > asOfStarTimestamp {
			continue
		}
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].LearnedStarTimestamp > out[j].LearnedStarTimestamp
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
	r.rooms[roomID] = scene
	return nil
}

func (r *MemoryMessageRepository) SaveMessage(_ context.Context, msg domain.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if msg.StarTimestamp == 0 && msg.SceneSnapshot != nil && msg.SceneSnapshot.StarTimestamp > 0 {
		msg.StarTimestamp = msg.SceneSnapshot.StarTimestamp
	}
	r.messages[msg.RoomID] = append(r.messages[msg.RoomID], msg)
	return nil
}

func (r *MemoryMessageRepository) FetchCursorPage(_ context.Context, roomID string, beforeID string, limit int) ([]domain.Message, error) {
	r.mu.RLock()
	list := append([]domain.Message(nil), r.messages[roomID]...)
	r.mu.RUnlock()

	sort.Slice(list, func(i, j int) bool {
		return list[i].ID > list[j].ID
	})

	filtered := make([]domain.Message, 0, limit+1)
	for _, msg := range list {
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
