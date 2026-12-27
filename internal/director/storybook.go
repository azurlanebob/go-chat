package director

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

const chapterTimeGapThresholdMinutes int64 = 60

// AssignNPCAgeAndLifespan guarantees every spawned NPC has a realistic age at spawn,
// derived birth StarTimestamp, and a natural lifespan within WorldPack.Races (±variance).
func AssignNPCAgeAndLifespan(npc *domain.NPC, requestedAge int, spawnStarTs int64, seed int64, wp *domain.WorldPack) {
	if npc == nil {
		return
	}
	pack := resolveWorldPackPtr(wp)
	if spawnStarTs <= 0 {
		spawnStarTs = pack.DefaultStartTime().ToTimestamp()
	}

	isCreature := npc.EffectiveEntityKind() == domain.NPCEntityKindCreature || pack.IsCreatureRace(npc.Race)
	_, minLife, maxLife := pack.LifespanRangeForRace(npc.Race)
	if maxLife < minLife {
		maxLife = minLife
	}
	lifeSpanRange := maxLife - minLife + 1
	absSeed := seed
	if absSeed < 0 {
		absSeed = -absSeed
	}
	rolledLifespan := minLife
	if lifeSpanRange > 1 {
		rolledLifespan = minLife + int(absSeed%int64(lifeSpanRange))
	}
	if isCreature {
		if rolledLifespan < 3 {
			rolledLifespan = 3
		}
	} else if rolledLifespan < 20 {
		rolledLifespan = 20
	}

	age := requestedAge
	if age <= 0 {
		if isCreature {
			minAnimalAge := rolledLifespan / 6
			if minAnimalAge < 1 {
				minAnimalAge = 1
			}
			span := rolledLifespan/2 - minAnimalAge + 1
			if span < 1 {
				span = 1
			}
			age = minAnimalAge + int(absSeed%int64(span))
		} else {
			age = inferAgeFromNPCCues(*npc, rolledLifespan, absSeed)
		}
	}
	if isCreature {
		maxAliveAge := rolledLifespan - 1
		if maxAliveAge < 1 {
			maxAliveAge = 1
		}
		if age < 1 {
			age = 1
		}
		if age > maxAliveAge {
			age = maxAliveAge
		}
	} else {
		maxAliveAge := rolledLifespan - 1
		if maxAliveAge < 18 {
			maxAliveAge = 18
		}
		if age < 16 {
			age = 16
		}
		if age > maxAliveAge {
			age = maxAliveAge
		}
	}

	npc.AgeAtSpawn = age
	npc.NaturalLifespanYears = rolledLifespan
	npc.BirthStarTimestamp = spawnStarTs - int64(age)*domain.MinutesPerYear
	npc.ExpectedDeathStarTimestamp = npc.BirthStarTimestamp + int64(rolledLifespan)*domain.MinutesPerYear
}

func inferAgeFromNPCCues(npc domain.NPC, lifespan int, absSeed int64) int {
	combined := strings.ToLower(strings.TrimSpace(npc.Name + " " + npc.AppearanceSummary + " " + npc.PersonaPrompt))
	minFrac := 22
	maxFrac := 42
	switch {
	case strings.Contains(combined, "年邁") || strings.Contains(combined, "蒼老") || strings.Contains(combined, "老") ||
		strings.Contains(combined, "elder") || strings.Contains(combined, "aged") || strings.Contains(combined, "old"):
		minFrac, maxFrac = 65, 82
	case strings.Contains(combined, "中年") || strings.Contains(combined, "middle-aged") || strings.Contains(combined, "veteran"):
		minFrac, maxFrac = 38, 55
	case strings.Contains(combined, "年輕") || strings.Contains(combined, "少年") || strings.Contains(combined, "少女") ||
		strings.Contains(combined, "young") || strings.Contains(combined, "youth"):
		minFrac, maxFrac = 18, 28
	}

	minAge := (lifespan * minFrac) / 100
	maxAge := (lifespan * maxFrac) / 100
	if minAge < 18 {
		minAge = 18
	}
	if maxAge < minAge {
		maxAge = minAge + 4
	}
	if maxAge >= lifespan {
		maxAge = lifespan - 1
	}
	if minAge > maxAge {
		minAge = maxAge
	}
	span := maxAge - minAge + 1
	if span <= 1 {
		return minAge
	}
	return minAge + int((absSeed/7)%int64(span))
}

// ShouldOpenNewChapter checks whether a continuous narrative line (world_id + room_id + character_id)
// must start a new chapter due to first entry, location shift, significant Star Calendar time jump, or major world event.
func ShouldOpenNewChapter(prev *domain.Chapter, locationID, locationName string, starTs int64, isMajorWorldEvent bool) bool {
	if prev == nil {
		return true
	}
	if isMajorWorldEvent {
		return true
	}
	cleanLocID := strings.TrimSpace(locationID)
	cleanLocName := strings.TrimSpace(locationName)
	if cleanLocID != "" && prev.LocationID != "" && cleanLocID != prev.LocationID {
		return true
	}
	if cleanLocName != "" && prev.LocationName != "" && !LocationsMatch(cleanLocName, prev.LocationName) {
		return true
	}
	if prev.EndStarTimestamp > 0 && starTs > 0 {
		diff := starTs - prev.EndStarTimestamp
		if diff < 0 {
			diff = -diff
		}
		if diff >= chapterTimeGapThresholdMinutes {
			return true
		}
	}
	return false
}

// ResolveAndTrackChapter returns the active chapter for the narrative line, opening a new chapter
// (and scheduling async title generation for the previous chapter) whenever a boundary condition is met.
func (d *SceneDirector) ResolveAndTrackChapter(
	ctx context.Context,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	isMajorWorldEvent bool,
	wp *domain.WorldPack,
) *domain.Chapter {
	if d.storybookRepo == nil {
		return nil
	}
	worldID := rc.WorldID
	if worldID == "" && wp != nil && wp.ID != "" {
		worldID = wp.ID
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	charID := ""
	if speaker != nil {
		charID = strings.TrimSpace(speaker.ID)
	}
	starTs := rc.Scene.StarTimestamp
	if starTs <= 0 && speaker != nil && speaker.CurrentStarTimestamp > 0 {
		starTs = speaker.CurrentStarTimestamp
	}
	locID := strings.TrimSpace(rc.Scene.LocationID)
	locName := strings.TrimSpace(rc.Scene.Location)

	prev, err := d.storybookRepo.GetLatestChapter(ctx, worldID, rc.RoomID, charID)
	if err != nil {
		if d.logger != nil {
			d.logger.Warn("storybook.get_latest_chapter_failed", "room_id", rc.RoomID, "error", err.Error())
		}
		return nil
	}

	if ShouldOpenNewChapter(prev, locID, locName, starTs, isMajorWorldEvent) {
		if prev != nil && prev.TitleStatus == domain.ChapterTitleStatusPending {
			d.scheduleChapterTitleGeneration(ctx, *prev, wp)
		}
		now := time.Now().UTC().Format(time.RFC3339)
		next := domain.Chapter{
			ID:                 domain.NewULID(),
			WorldID:            worldID,
			RoomID:             rc.RoomID,
			CharacterID:        charID,
			LocationID:         locID,
			LocationName:       locName,
			TitleStatus:        domain.ChapterTitleStatusPending,
			StartStarTimestamp: starTs,
			EndStarTimestamp:   starTs,
			CreatedAt:          now,
			UpdatedAt:          now,
		}
		if err := d.storybookRepo.CreateChapter(ctx, next); err != nil {
			if d.logger != nil {
				d.logger.Warn("storybook.create_chapter_failed", "room_id", rc.RoomID, "error", err.Error())
			}
			return prev
		}
		return &next
	}

	if prev != nil && starTs > prev.EndStarTimestamp {
		_ = d.storybookRepo.UpdateChapterEnd(ctx, prev.ID, starTs)
		prev.EndStarTimestamp = starTs
	}
	return prev
}

func (d *SceneDirector) scheduleChapterTitleGeneration(ctx context.Context, prev domain.Chapter, wp *domain.WorldPack) {
	if d.storybookRepo == nil || prev.ID == "" {
		return
	}
	bgCtx := context.WithoutCancel(ctx)
	d.startBgTask()
	go func() {
		defer d.finishBgTask()
		timeoutCtx, cancel := context.WithTimeout(bgCtx, d.effectiveLLMTimeout(18*time.Second))
		defer cancel()
		d.generateAndPersistChapterTitle(timeoutCtx, prev, wp)
	}()
}

func (d *SceneDirector) generateAndPersistChapterTitle(ctx context.Context, ch domain.Chapter, wp *domain.WorldPack) {
	msgs, _ := d.storybookRepo.ListChapterMessages(ctx, ch.ID, 16)
	titleEN := d.generateChapterTitleEN(ctx, ch, msgs, wp)
	if titleEN == "" {
		titleEN = fallbackChapterTitleEN(ch)
	}

	translations := map[string]string{
		domain.DefaultLocale: titleEN,
	}
	targetLocales := make([]string, 0, len(domain.SupportedLocales))
	seen := map[string]bool{domain.DefaultLocale: true}
	for _, loc := range d.ActiveRoomLocales(ctx, ch.RoomID) {
		norm := domain.NormalizeLocale(loc)
		if !seen[norm] {
			seen[norm] = true
			targetLocales = append(targetLocales, norm)
		}
	}
	for _, loc := range []string{"zh-TW", "zh-CN", "ja", "ko"} {
		if !seen[loc] {
			seen[loc] = true
			targetLocales = append(targetLocales, loc)
		}
	}
	if translator := d.getTranslator(); translator != nil && len(targetLocales) > 0 {
		for _, loc := range targetLocales {
			if ctx.Err() != nil {
				break
			}
			tr, err := translator.Translate(ctx, titleEN, domain.DefaultLocale, loc)
			if err == nil && strings.TrimSpace(tr) != "" {
				cleaned := sanitizeChapterTitle(tr)
				if cleaned != "" {
					translations[loc] = cleaned
				}
			}
		}
	}

	if err := d.storybookRepo.UpdateChapterTitle(ctx, ch.ID, titleEN, translations, domain.ChapterTitleStatusGenerated); err != nil {
		if d.logger != nil {
			d.logger.Warn("storybook.update_chapter_title_failed", "chapter_id", ch.ID, "error", err.Error())
		}
	}
}

func (d *SceneDirector) generateChapterTitleEN(ctx context.Context, ch domain.Chapter, msgs []domain.Message, wp *domain.WorldPack) string {
	completer := d.getCompleter()
	if completer == nil || len(msgs) == 0 {
		return fallbackChapterTitleEN(ch)
	}
	var excerpt strings.Builder
	for _, m := range msgs {
		line := strings.TrimSpace(m.EffectiveText())
		if line == "" {
			continue
		}
		excerpt.WriteString(fmt.Sprintf("- [%s]: %s\n", m.SenderType, truncateRunes(line, 140)))
	}
	if excerpt.Len() == 0 {
		return fallbackChapterTitleEN(ch)
	}
	pack := resolveWorldPackPtr(wp)
	sysPrompt := fmt.Sprintf(
		"You are a literary fantasy novel editor for \"%s\". Write a single evocative English chapter title (3 to 7 words) summarizing the scene excerpt. Output ONLY the plain title text without quotes, numbering, markdown, or punctuation at the end.",
		pack.DisplayName,
	)
	userPrompt := fmt.Sprintf("Location: %s\nScene Excerpt:\n%s", fallbackStr(ch.LocationName, "The Realm"), excerpt.String())
	raw, err := completer.Complete(WithWorldPack(ctx, wp), sysPrompt, userPrompt)
	if err != nil {
		return fallbackChapterTitleEN(ch)
	}
	cleaned := sanitizeChapterTitle(raw)
	if cleaned == "" {
		return fallbackChapterTitleEN(ch)
	}
	return cleaned
}

func sanitizeChapterTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[{") || strings.HasPrefix(s, "[\"") || strings.HasPrefix(s, "```") {
		return ""
	}
	s = strings.Trim(s, "\"'「」『』`*")
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	s = strings.TrimRight(s, ".:;!?")
	s = strings.TrimSpace(s)
	if len(s) > 120 {
		s = strings.TrimSpace(s[:120])
	}
	return s
}

func fallbackChapterTitleEN(ch domain.Chapter) string {
	loc := strings.TrimSpace(ch.LocationName)
	switch {
	case strings.Contains(loc, "酒館"):
		return "Evening at the Harbor Tavern"
	case strings.Contains(loc, "森林") || strings.Contains(loc, "精靈林"):
		return "Whispers in the Misty Woods"
	case strings.Contains(loc, "魔法塔"):
		return "Beneath the Astral Spire"
	case strings.Contains(loc, "鐵匠"):
		return "Sparks at the Forge"
	case strings.Contains(loc, "農場"):
		return "Winds Over the Frontier Farm"
	case loc != "":
		return "Chronicle of " + loc
	default:
		return "A Turning Page"
	}
}

// BuildStoryParticipantsForMessage constructs deduplicated story_participants rows for a message.
// When isNoReply is true (inner monologue / self-talk), ONLY the speaker character is recorded;
// NPCs in the room MUST NEVER be indexed for a no_reply entry (§10.3).
func BuildStoryParticipantsForMessage(
	msg domain.Message,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	isNoReply bool,
) []domain.StoryParticipant {
	worldID := msg.WorldID
	if worldID == "" {
		worldID = rc.WorldID
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	starTs := msg.StarTimestamp
	if starTs == 0 && msg.SceneSnapshot != nil {
		starTs = msg.SceneSnapshot.StarTimestamp
	}

	seen := make(map[string]int) // key -> index in out
	var out []domain.StoryParticipant
	add := func(entityType, entityID, role string) {
		entityID = strings.TrimSpace(entityID)
		if entityID == "" || entityID == "narrator" {
			return
		}
		key := entityType + "|" + entityID
		if idx, exists := seen[key]; exists {
			if role == domain.ParticipantRoleSpeaker {
				out[idx].ParticipantRole = domain.ParticipantRoleSpeaker
			}
			return
		}
		seen[key] = len(out)
		out = append(out, domain.StoryParticipant{
			MessageID:       msg.ID,
			EntityType:      entityType,
			EntityID:        entityID,
			WorldID:         worldID,
			ParticipantRole: role,
			StarTimestamp:   starTs,
			CreatedAt:       msg.CreatedAt,
		})
	}

	if isNoReply {
		if msg.CharacterID != "" {
			add("character", msg.CharacterID, domain.ParticipantRoleSpeaker)
		} else if speaker != nil && speaker.ID != "" {
			add("character", speaker.ID, domain.ParticipantRoleSpeaker)
		}
		return out
	}

	// Primary speaker
	switch msg.SenderType {
	case domain.SenderUser:
		if msg.CharacterID != "" {
			add("character", msg.CharacterID, domain.ParticipantRoleSpeaker)
		} else if speaker != nil && speaker.ID != "" {
			add("character", speaker.ID, domain.ParticipantRoleSpeaker)
		}
	case domain.SenderNPC:
		add("npc", msg.SenderID, domain.ParticipantRoleSpeaker)
	}

	// Present witnesses perceiving the scene (including active passive/silent_observe NPCs)
	if msg.SenderType != domain.SenderUser {
		charID := msg.CharacterID
		if charID == "" && speaker != nil {
			charID = speaker.ID
		}
		if charID != "" {
			add("character", charID, domain.ParticipantRolePresent)
		}
	}
	for _, npc := range rc.ActiveNPCs() {
		add("npc", npc.ID, domain.ParticipantRolePresent)
	}

	return out
}

func (d *SceneDirector) recordMessageParticipants(
	ctx context.Context,
	msg domain.Message,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	isNoReply bool,
) {
	if d.storybookRepo == nil {
		return
	}
	rows := BuildStoryParticipantsForMessage(msg, rc, speaker, isNoReply)
	if len(rows) == 0 {
		return
	}
	if err := d.storybookRepo.SaveStoryParticipants(ctx, rows); err != nil && d.logger != nil {
		d.logger.Warn("storybook.save_participants_failed", "message_id", msg.ID, "error", err.Error())
	}
}
