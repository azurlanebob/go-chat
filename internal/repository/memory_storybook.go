package repository

import (
	"context"
	"sort"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *MemoryMessageRepository) GetLatestChapter(_ context.Context, worldID, roomID, characterID string) (*domain.Chapter, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	var latest *domain.Chapter
	for _, ch := range r.chapters {
		if ch.WorldID != worldID || ch.RoomID != roomID || ch.CharacterID != characterID {
			continue
		}
		if latest == nil || ch.StartStarTimestamp > latest.StartStarTimestamp ||
			(ch.StartStarTimestamp == latest.StartStarTimestamp && ch.ID > latest.ID) {
			cp := cloneChapter(ch)
			latest = &cp
		}
	}
	return latest, nil
}

func (r *MemoryMessageRepository) CreateChapter(_ context.Context, chapter domain.Chapter) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if chapter.ID == "" {
		chapter.ID = domain.NewULID()
	}
	if chapter.WorldID == "" {
		chapter.WorldID = domain.DefaultWorldID
	}
	if chapter.TitleStatus == "" {
		chapter.TitleStatus = domain.ChapterTitleStatusPending
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if chapter.CreatedAt == "" {
		chapter.CreatedAt = now
	}
	chapter.UpdatedAt = now
	r.chapters[chapter.ID] = cloneChapter(chapter)
	return nil
}

func (r *MemoryMessageRepository) UpdateChapterEnd(_ context.Context, chapterID string, endStarTs int64) error {
	if chapterID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ch, ok := r.chapters[chapterID]; ok {
		ch.EndStarTimestamp = endStarTs
		ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		r.chapters[chapterID] = ch
	}
	return nil
}

func (r *MemoryMessageRepository) UpdateChapterTitle(_ context.Context, chapterID, titleCanonical string, translations map[string]string, titleStatus string) error {
	if chapterID == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if ch, ok := r.chapters[chapterID]; ok {
		if titleCanonical != "" {
			ch.TitleCanonical = titleCanonical
		}
		if len(translations) > 0 {
			tr := make(map[string]string, len(translations))
			for k, v := range translations {
				tr[k] = v
			}
			ch.TitleTranslations = tr
		}
		if ch.TitleStatus != domain.ChapterTitleStatusCustom {
			if titleStatus != "" {
				ch.TitleStatus = titleStatus
			} else {
				ch.TitleStatus = domain.ChapterTitleStatusGenerated
			}
		}
		ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
		r.chapters[chapterID] = ch
	}
	return nil
}

func (r *MemoryMessageRepository) SaveStoryParticipants(_ context.Context, participants []domain.StoryParticipant) error {
	if len(participants) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, p := range participants {
		if p.MessageID == "" || p.EntityType == "" || p.EntityID == "" {
			continue
		}
		if p.WorldID == "" {
			p.WorldID = domain.DefaultWorldID
		}
		if p.ParticipantRole == "" {
			p.ParticipantRole = domain.ParticipantRolePresent
		}
		if p.CreatedAt == "" {
			p.CreatedAt = now
		}
		key := p.MessageID + "|" + p.EntityType + "|" + p.EntityID
		if existing, exists := r.storyParticipants[key]; exists && existing.ParticipantRole == domain.ParticipantRoleSpeaker {
			p.ParticipantRole = domain.ParticipantRoleSpeaker
		}
		r.storyParticipants[key] = p
	}
	return nil
}

func (r *MemoryMessageRepository) ListChapterMessages(_ context.Context, chapterID string, limit int) ([]domain.Message, error) {
	if chapterID == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 20
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.Message
	for _, list := range r.messages {
		for _, m := range list {
			if m.ChapterID == chapterID {
				out = append(out, m)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StarTimestamp != out[j].StarTimestamp {
			return out[i].StarTimestamp < out[j].StarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ListChapters returns all stored chapters sorted chronologically (used by unit tests).
func (r *MemoryMessageRepository) ListChapters() []domain.Chapter {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.Chapter, 0, len(r.chapters))
	for _, ch := range r.chapters {
		out = append(out, cloneChapter(ch))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartStarTimestamp != out[j].StartStarTimestamp {
			return out[i].StartStarTimestamp < out[j].StartStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ListStoryParticipants returns all story_participants rows for a given message ID (used by unit tests).
func (r *MemoryMessageRepository) ListStoryParticipants(messageID string) []domain.StoryParticipant {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.StoryParticipant
	for _, p := range r.storyParticipants {
		if messageID == "" || p.MessageID == messageID {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].MessageID != out[j].MessageID {
			return out[i].MessageID < out[j].MessageID
		}
		if out[i].EntityType != out[j].EntityType {
			return out[i].EntityType < out[j].EntityType
		}
		return out[i].EntityID < out[j].EntityID
	})
	return out
}

func cloneChapter(ch domain.Chapter) domain.Chapter {
	cp := ch
	if ch.TitleTranslations != nil {
		tr := make(map[string]string, len(ch.TitleTranslations))
		for k, v := range ch.TitleTranslations {
			tr[k] = v
		}
		cp.TitleTranslations = tr
	}
	return cp
}
