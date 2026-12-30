package director

import (
	"context"
	"fmt"
	"hash/fnv"
	"log/slog"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

const (
	minConditionFloor          = 15
	untrackableDecayMinutes    = 1440 // 1 Star Calendar day
	lazyEvalMinDeltaMinutes    = 60   // 1 Star Calendar hour grace window before away-fate triggers
	npcPostTheftEvalMinutes    = 720  // 12 Star Calendar hours for thief fencing/melting or maintenance
	immediateDangerousValFloor = int64(500)
)

type thiefArchetype struct {
	CanonicalName string
	ShortName     string
	Translations  map[string]string
	Race          string
	RPGClass      string
	Appearance    string
	SeedPromptEN  string
	PersonaPrompt string
	SpeakingStyle string
	LifeGoal      string
}

var medievalThiefArchetypes = []thiefArchetype{
	{
		CanonicalName: "Alley Cutpurse · Vex",
		ShortName:     "Vex",
		Translations: map[string]string{
			"en": "Alley Cutpurse · Vex", "zh-TW": "暗巷扒手・維克斯", "zh-CN": "暗巷扒手・维克斯",
			"ja": "路地裏のスリ・ヴェックス", "ko": "뒷골목 소매치기・벡스", "es": "Carterista del Callejón · Vex",
			"pt-BR": "Batedor de Carteiras · Vex", "fr": "Tire-laine · Vex", "de": "Gassendieb · Vex",
			"ru": "Уличный вор · Векс", "id": "Pencopet Lorong · Vex",
		},
		Race:          "人類",
		RPGClass:      "盜賊",
		Appearance:    "披著起毛灰褐連帽斗篷、指節修長且眼神四處游移的削瘦身影",
		SeedPromptEN:  "realistic medieval photograph portrait of a lean human alley cutpurse in a worn hooded grey-brown wool cloak, sharp watchful eyes, weathered scarf around the neck, dim cobblestone alley light",
		PersonaPrompt: "在暗巷與港區之間討生活的小偷，專盯無人看管或露白的財物，得手後常轉手至黑市銷贓。",
		SpeakingStyle: "語速輕快、閃爍其詞、帶著三分試探",
		LifeGoal:      "攢夠足以遠走高飛的金幣，不再受制於港邊黑市幫派",
	},
	{
		CanonicalName: "Battlefield Scavenger · Garrick",
		ShortName:     "Garrick",
		Translations: map[string]string{
			"en": "Battlefield Scavenger · Garrick", "zh-TW": "拾荒者・加里克", "zh-CN": "拾荒者・加里克",
			"ja": "戦場漁り・ガリック", "ko": "전장 약탈자・개릭", "es": "Saqueador · Garrick",
			"pt-BR": "Saqueador · Garrick", "fr": "Pillard · Garrick", "de": "Plünderer · Garrick",
			"ru": "Мародёр · Гаррик", "id": "Pemulung Medan Perang · Garrick",
		},
		Race:          "人類",
		RPGClass:      "拾荒者",
		Appearance:    "背負舊麻布大包、袖口沾滿泥垢與煤灰的精瘦男子",
		SeedPromptEN:  "realistic medieval photograph portrait of a wiry human scavenger wearing mud-stained linen tunic and worn leather jerkin, carrying a heavy canvas pack, alert cautious gaze, overcast outdoor light",
		PersonaPrompt: "常在荒野古道與無人地帶徘徊的拾荒者，眼尖手快，會把撿來的武器與財物拆賣或送往黑市熔爐。",
		SpeakingStyle: "低聲沙啞、精打細算、帶點戒心",
		LifeGoal:      "在荒原與商道邊緣搜羅值錢舊物換取安穩冬糧",
	},
	{
		CanonicalName: "Shadow Footpad · Lyra",
		ShortName:     "Lyra",
		Translations: map[string]string{
			"en": "Shadow Footpad · Lyra", "zh-TW": "夜影賊・萊拉", "zh-CN": "夜影贼・莱拉",
			"ja": "夜影の盗賊・ライラ", "ko": "그림자 도적・라이라", "es": "Ladrona de Sombras · Lyra",
			"pt-BR": "Ladra das Sombras · Lyra", "fr": "Voleuse des Ombres · Lyra", "de": "Schattendiebin · Lyra",
			"ru": "Теневая воровка · Лира", "id": "Pencuri Bayangan · Lyra",
		},
		Race:          "半精靈",
		RPGClass:      "盜賊",
		Appearance:    "身手輕盈、耳尖藏在深色頭巾下的半精靈竊賊",
		SeedPromptEN:  "realistic medieval photograph portrait of an agile half-elf female rogue wearing a dark hooded headscarf and worn leather gloves, keen amber eyes, dim evening street light",
		PersonaPrompt: "行動敏捷的半精靈竊賊，習慣趁人分神時順手牽羊，對值錢兵器與金塊極為敏感。",
		SpeakingStyle: "冷靜簡短、略帶嘲弄、不輕易吐露行蹤",
		LifeGoal:      "摸清王都與港區之間的暗道並擺脫舊主追捕",
	},
}

// ResolveLocationItemFates performs zero-polling lazy fate evaluation for items left at loc
// (and stolen items awaiting post-theft resolution) up to nowStarTs.
func ResolveLocationItemFates(
	ctx context.Context,
	eco repository.EconomyRepository,
	timelineRepo repository.WorldTimelineRepository,
	roomNPCRepo repository.RoomNPCRepository,
	memRepo repository.NPCMemoryRepository,
	rc *domain.RoomContext,
	loc *domain.Location,
	locStatus string,
	nowStarTs int64,
	wp *domain.WorldPack,
	onSpawnedNPC func(domain.NPC),
) []string {
	if eco == nil || loc == nil || nowStarTs <= 0 {
		return nil
	}
	worldID := fallbackStr(loc.WorldID, domain.DefaultWorldID)
	candidates, err := eco.ListLocationLazyFateCandidates(ctx, worldID, loc.ID, loc.Name)
	if err != nil || len(candidates) == 0 {
		return nil
	}

	minEvalTs := nowStarTs
	for _, it := range candidates {
		ts := itemLastEvalTimestamp(it)
		if ts > 0 && ts < minEvalTs {
			minEvalTs = ts
		}
	}
	var weatherEvents []domain.WorldEntityState
	if timelineRepo != nil && minEvalTs < nowStarTs {
		if list, wErr := timelineRepo.ListWeatherOverlapping(ctx, worldID, loc.ID, minEvalTs, nowStarTs); wErr == nil {
			weatherEvents = list
		}
	}

	var notes []string
	for _, item := range candidates {
		if item.TerminatedStarTimestamp != nil {
			continue
		}

		// Non-trackable consumables/junk decay cleanly after 1 Star Calendar day without spawning NPCs
		if !item.IsTrackable {
			lastTs := itemLastEvalTimestamp(item)
			if lastTs > 0 && nowStarTs-lastTs >= untrackableDecayMinutes {
				_, _ = eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
					WorldID:                 worldID,
					InventoryID:             item.ID,
					NewItemStatus:           domain.ItemStatusDestroyed,
					Terminate:               true,
					TerminatedStarTimestamp: nowStarTs,
					EvaluatedStarTimestamp:  nowStarTs,
					SkipEntityTimelineWrite: true,
				})
			}
			continue
		}

		if item.OwnerType == domain.OwnerTypeNPC && item.ItemStatus == domain.ItemEventStolen {
			if note := resolvePostTheftNPCFate(ctx, eco, timelineRepo, memRepo, rc, loc, item, nowStarTs, wp); note != "" {
				notes = append(notes, note)
			}
			continue
		}

		if item.OwnerType != domain.OwnerTypeLocation {
			continue
		}
		lastTs := itemLastEvalTimestamp(item)
		if lastTs <= 0 || nowStarTs <= lastTs {
			continue
		}
		deltaT := nowStarTs - lastTs
		if deltaT < lazyEvalMinDeltaMinutes {
			continue
		}

		newScore, newStatus := computeWeatherDegradation(item, loc, locStatus, lastTs, nowStarTs, weatherEvents)
		fate := decideLocationFate(loc, item, deltaT, newScore)

		switch fate {
		case "stolen":
			stolenTs := lastTs + minInt64(deltaT/2, 120)
			if stolenTs <= lastTs {
				stolenTs = nowStarTs
			}
			if stolenTs > nowStarTs {
				stolenTs = nowStarTs
			}
			thief, spawned := resolveOrSpawnThiefNPC(ctx, timelineRepo, roomNPCRepo, rc, loc, stolenTs, item, wp)
			if thief.ID == "" {
				continue
			}
			if spawned && onSpawnedNPC != nil {
				onSpawnedNPC(thief)
			}
			itemNameEN := fallbackStr(item.CanonicalName, item.TemplateCode)
			itemNameZH := fallbackStr(item.Translations["zh-TW"], itemNameEN)
			sumEN := fmt.Sprintf("%s was taken at %s by %s.", itemNameEN, fallbackStr(loc.CanonicalName, loc.Name), thief.Name)
			sumZH := fmt.Sprintf("「%s」在%s被%s撿走／奪走。", itemNameZH, loc.Name, thief.Name)
			res, uErr := eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
				WorldID:                worldID,
				InventoryID:            item.ID,
				NewOwnerType:           domain.OwnerTypeNPC,
				NewOwnerID:             thief.ID,
				NewItemStatus:          domain.ItemEventStolen,
				NewConditionScore:      newScore,
				ClearPlacement:         true,
				EvaluatedStarTimestamp: stolenTs,
				EventStatus:            domain.ItemEventStolen,
				StatePayload: map[string]any{
					"from_owner":      map[string]any{"owner_type": domain.OwnerTypeLocation, "owner_id": loc.ID},
					"to_owner":        map[string]any{"owner_type": domain.OwnerTypeNPC, "owner_id": thief.ID},
					"location_id":     loc.ID,
					"location_name":   loc.Name,
					"thief_npc_id":    thief.ID,
					"thief_npc_name":  thief.Name,
					"condition_score": newScore,
				},
				SummaryEN:           sumEN,
				SummaryOriginal:     sumZH,
				SummaryTranslations: buildSimpleBilingualMap(sumEN, sumZH),
			})
			if uErr == nil && res != nil && res.Applied {
				recordThiefIsolatedMemory(ctx, memRepo, worldID, thief.ID, loc, itemNameEN, stolenTs, false)
				notes = append(notes, fmt.Sprintf("Lazy World Fate: %s left at %s was taken by %s.", itemNameEN, loc.Name, thief.Name))
				if nowStarTs-stolenTs >= npcPostTheftEvalMinutes {
					if note := resolvePostTheftNPCFate(ctx, eco, timelineRepo, memRepo, rc, loc, res.Item, nowStarTs, wp); note != "" {
						notes = append(notes, note)
					}
				}
			}

		case "safekeeping":
			if item.ItemStatus == domain.ItemStatusSafekeeping {
				continue
			}
			itemNameEN := fallbackStr(item.CanonicalName, item.TemplateCode)
			itemNameZH := fallbackStr(item.Translations["zh-TW"], itemNameEN)
			sumEN := fmt.Sprintf("Local attendants at %s collected %s into lost-and-found safekeeping.", fallbackStr(loc.CanonicalName, loc.Name), itemNameEN)
			sumZH := fmt.Sprintf("%s的掌櫃或衛兵將「%s」收進失物招領處妥善保管。", loc.Name, itemNameZH)
			res, uErr := eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
				WorldID:                worldID,
				InventoryID:            item.ID,
				NewItemStatus:          domain.ItemStatusSafekeeping,
				NewConditionScore:      newScore,
				NewPlacementState:      domain.PlacementStored,
				NewPlacementNote:       "held in local lost-and-found safekeeping",
				EvaluatedStarTimestamp: nowStarTs,
				EventStatus:            domain.ItemEventSafekeeping,
				StatePayload: map[string]any{
					"to_owner":        map[string]any{"owner_type": domain.OwnerTypeLocation, "owner_id": loc.ID},
					"location_id":     loc.ID,
					"location_name":   loc.Name,
					"placement_state": domain.PlacementStored,
					"condition_score": newScore,
				},
				SummaryEN:           sumEN,
				SummaryOriginal:     sumZH,
				SummaryTranslations: buildSimpleBilingualMap(sumEN, sumZH),
			})
			if uErr == nil && res != nil && res.Applied {
				notes = append(notes, fmt.Sprintf("Lazy World Fate: %s at %s was placed into safekeeping.", itemNameEN, loc.Name))
			}

		case "degrade":
			if newScore == item.ConditionScore && newStatus == item.ItemStatus {
				continue
			}
			eventStatus := newStatus
			if eventStatus != domain.ItemStatusRusty && eventStatus != domain.ItemStatusWeathered {
				eventStatus = domain.ItemEventWeathered
			}
			itemNameEN := fallbackStr(item.CanonicalName, item.TemplateCode)
			itemNameZH := fallbackStr(item.Translations["zh-TW"], itemNameEN)
			sumEN := fmt.Sprintf("%s weathered in %s (condition %d/100).", itemNameEN, fallbackStr(loc.CanonicalName, loc.Name), newScore)
			sumZH := fmt.Sprintf("「%s」遺落在%s飽受風霜（品況降至 %d/100）。", itemNameZH, loc.Name, newScore)
			if eventStatus == domain.ItemStatusRusty {
				sumEN = fmt.Sprintf("%s grew rusty while abandoned in %s (condition %d/100).", itemNameEN, fallbackStr(loc.CanonicalName, loc.Name), newScore)
				sumZH = fmt.Sprintf("「%s」長期遺落於%s而鏽跡斑斑（品況 %d/100）。", itemNameZH, loc.Name, newScore)
			}
			res, uErr := eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
				WorldID:                worldID,
				InventoryID:            item.ID,
				NewItemStatus:          newStatus,
				NewConditionScore:      newScore,
				EvaluatedStarTimestamp: nowStarTs,
				EventStatus:            eventStatus,
				StatePayload: map[string]any{
					"to_owner":        map[string]any{"owner_type": domain.OwnerTypeLocation, "owner_id": loc.ID},
					"location_id":     loc.ID,
					"location_name":   loc.Name,
					"placement_state": fallbackStr(item.PlacementState, domain.PlacementOnGround),
					"condition_score": newScore,
				},
				SummaryEN:           sumEN,
				SummaryOriginal:     sumZH,
				SummaryTranslations: buildSimpleBilingualMap(sumEN, sumZH),
			})
			if uErr == nil && res != nil && res.Applied {
				notes = append(notes, fmt.Sprintf("Lazy World Fate: %s deteriorated to %s (%d/100) at %s.", itemNameEN, newStatus, newScore, loc.Name))
			}
		}
	}
	return notes
}

// MaybeTriggerImmediateDangerousDropTheft handles immediate theft when an exposed high-value item
// is dropped on the ground in a dangerous location.
func MaybeTriggerImmediateDangerousDropTheft(
	ctx context.Context,
	eco repository.EconomyRepository,
	timelineRepo repository.WorldTimelineRepository,
	roomNPCRepo repository.RoomNPCRepository,
	memRepo repository.NPCMemoryRepository,
	rc *domain.RoomContext,
	loc *domain.Location,
	droppedItem domain.InventoryItem,
	starTs int64,
	wp *domain.WorldPack,
	onSpawnedNPC func(domain.NPC),
) (stolen bool, thief *domain.NPC, factNote string) {
	if eco == nil || loc == nil || !droppedItem.IsTrackable {
		return false, nil, ""
	}
	if !strings.EqualFold(loc.SecurityLevel, domain.SecurityDangerous) {
		return false, nil, ""
	}
	if droppedItem.PlacementState == domain.PlacementHidden ||
		droppedItem.PlacementState == domain.PlacementStored ||
		droppedItem.PlacementState == domain.PlacementSubmerged {
		return false, nil, ""
	}
	if domain.EffectiveItemValue(droppedItem) < immediateDangerousValFloor && droppedItem.RarityTier < 2 {
		return false, nil, ""
	}

	thiefNPC, spawned := resolveOrSpawnThiefNPC(ctx, timelineRepo, roomNPCRepo, rc, loc, starTs, droppedItem, wp)
	if thiefNPC.ID == "" {
		return false, nil, ""
	}
	if spawned && onSpawnedNPC != nil {
		onSpawnedNPC(thiefNPC)
	}
	itemNameEN := fallbackStr(droppedItem.CanonicalName, droppedItem.TemplateCode)
	itemNameZH := fallbackStr(droppedItem.Translations["zh-TW"], itemNameEN)
	sumEN := fmt.Sprintf("%s dashed out and snatched %s before vanishing at %s.", thiefNPC.Name, itemNameEN, fallbackStr(loc.CanonicalName, loc.Name))
	sumZH := fmt.Sprintf("%s趁隙衝出奪走「%s」並迅速竄逃。", thiefNPC.Name, itemNameZH)

	res, err := eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
		WorldID:                fallbackStr(loc.WorldID, domain.DefaultWorldID),
		InventoryID:            droppedItem.ID,
		NewOwnerType:           domain.OwnerTypeNPC,
		NewOwnerID:             thiefNPC.ID,
		NewItemStatus:          domain.ItemEventStolen,
		ClearPlacement:         true,
		EvaluatedStarTimestamp: starTs,
		EventStatus:            domain.ItemEventStolen,
		StatePayload: map[string]any{
			"from_owner":      map[string]any{"owner_type": domain.OwnerTypeLocation, "owner_id": loc.ID},
			"to_owner":        map[string]any{"owner_type": domain.OwnerTypeNPC, "owner_id": thiefNPC.ID},
			"location_id":     loc.ID,
			"location_name":   loc.Name,
			"thief_npc_id":    thiefNPC.ID,
			"thief_npc_name":  thiefNPC.Name,
			"condition_score": droppedItem.ConditionScore,
			"immediate":       true,
		},
		SummaryEN:           sumEN,
		SummaryOriginal:     sumZH,
		SummaryTranslations: buildSimpleBilingualMap(sumEN, sumZH),
	})
	if err != nil || res == nil || !res.Applied {
		return false, nil, ""
	}
	recordThiefIsolatedMemory(ctx, memRepo, fallbackStr(loc.WorldID, domain.DefaultWorldID), thiefNPC.ID, loc, itemNameEN, starTs, false)
	note := fmt.Sprintf(
		"Layer 1 Immediate Dangerous-Zone Robbery: As the player exposed valuable %s at dangerous %s, %s (NPC id=%s) darted out, snatched it, and fled! Narrate this dramatic theft vividly.",
		itemNameEN, loc.Name, thiefNPC.Name, thiefNPC.ID,
	)
	return true, &thiefNPC, note
}

func resolvePostTheftNPCFate(
	ctx context.Context,
	eco repository.EconomyRepository,
	timelineRepo repository.WorldTimelineRepository,
	memRepo repository.NPCMemoryRepository,
	rc *domain.RoomContext,
	loc *domain.Location,
	item domain.InventoryItem,
	nowStarTs int64,
	wp *domain.WorldPack,
) string {
	lastTs := itemLastEvalTimestamp(item)
	if lastTs <= 0 {
		lastTs = item.UpdatedStarTimestamp
	}
	if nowStarTs-lastTs < npcPostTheftEvalMinutes {
		return ""
	}
	worldID := fallbackStr(item.WorldID, domain.DefaultWorldID)
	ownerNPC := findNPCByIDInContextOrRepo(ctx, timelineRepo, rc, loc, worldID, item.OwnerID)
	if ownerNPC != nil && !ownerNPC.IsAliveAt(nowStarTs) {
		return ""
	}

	shouldMelt := true
	ownerName := "the thief"
	if ownerNPC != nil {
		ownerName = ownerNPC.Name
		classLower := strings.ToLower(ownerNPC.RPGClass)
		isCollector := strings.Contains(classLower, "劍士") || strings.Contains(classLower, "守衛") ||
			strings.Contains(classLower, "鐵匠") || strings.Contains(classLower, "swordsman") ||
			strings.Contains(classLower, "guard") || strings.Contains(classLower, "blacksmith")
		if isCollector || (ownerNPC.PersonalityProfile != nil && ownerNPC.PersonalityProfile.Altruism > 55) {
			shouldMelt = false
		}
	}

	itemNameEN := fallbackStr(item.CanonicalName, item.TemplateCode)
	itemNameZH := fallbackStr(item.Translations["zh-TW"], itemNameEN)

	if shouldMelt {
		meltTs := lastTs + npcPostTheftEvalMinutes
		if meltTs > nowStarTs {
			meltTs = nowStarTs
		}
		sumEN := fmt.Sprintf("%s fenced and melted down %s at a clandestine smelter; its physical history ends here.", ownerName, itemNameEN)
		sumZH := fmt.Sprintf("%s將「%s」轉賣黑市並送入熔爐銷毀，此物就此從世間消逝。", ownerName, itemNameZH)
		res, err := eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
			WorldID:                 worldID,
			InventoryID:             item.ID,
			NewItemStatus:           domain.ItemStatusMelted,
			Terminate:               true,
			TerminatedStarTimestamp: meltTs,
			EvaluatedStarTimestamp:  meltTs,
			EventStatus:             domain.ItemEventMelted,
			StatePayload: map[string]any{
				"from_owner":     map[string]any{"owner_type": domain.OwnerTypeNPC, "owner_id": item.OwnerID},
				"npc_id":         item.OwnerID,
				"npc_name":       ownerName,
				"location_id":    loc.ID,
				"location_name":  loc.Name,
				"reason":         "fenced_and_melted",
				"terminated":     true,
			},
			SummaryEN:           sumEN,
			SummaryOriginal:     sumZH,
			SummaryTranslations: buildSimpleBilingualMap(sumEN, sumZH),
		})
		if err == nil && res != nil && res.Applied {
			recordThiefIsolatedMemory(ctx, memRepo, worldID, item.OwnerID, loc, itemNameEN, meltTs, true)
			return fmt.Sprintf("Lazy World Fate: %s fenced and melted down %s.", ownerName, itemNameEN)
		}
		return ""
	}

	// Self-use maintenance branch
	if item.ItemStatus == domain.ItemStatusMaintained && item.ConditionScore >= 90 {
		return ""
	}
	newScore := item.ConditionScore + 15
	if newScore > 95 {
		newScore = 95
	}
	sumEN := fmt.Sprintf("%s cleaned and carefully maintained %s (condition %d/100).", ownerName, itemNameEN, newScore)
	sumZH := fmt.Sprintf("%s留用並細心擦拭保養「%s」（品況回升至 %d/100）。", ownerName, itemNameZH, newScore)
	res, err := eco.ApplyItemFateUpdateACID(ctx, repository.ItemFateUpdateRequest{
		WorldID:                worldID,
		InventoryID:            item.ID,
		NewItemStatus:          domain.ItemStatusMaintained,
		NewConditionScore:      newScore,
		EvaluatedStarTimestamp: nowStarTs,
		EventStatus:            domain.ItemEventMaintained,
		StatePayload: map[string]any{
			"to_owner":        map[string]any{"owner_type": domain.OwnerTypeNPC, "owner_id": item.OwnerID},
			"npc_id":          item.OwnerID,
			"npc_name":        ownerName,
			"condition_score": newScore,
		},
		SummaryEN:           sumEN,
		SummaryOriginal:     sumZH,
		SummaryTranslations: buildSimpleBilingualMap(sumEN, sumZH),
	})
	if err == nil && res != nil && res.Applied {
		return fmt.Sprintf("Lazy World Fate: %s maintained %s (condition %d/100).", ownerName, itemNameEN, newScore)
	}
	return ""
}

func resolveOrSpawnThiefNPC(
	ctx context.Context,
	timelineRepo repository.WorldTimelineRepository,
	roomNPCRepo repository.RoomNPCRepository,
	rc *domain.RoomContext,
	loc *domain.Location,
	starTs int64,
	item domain.InventoryItem,
	wp *domain.WorldPack,
) (domain.NPC, bool) {
	worldID := fallbackStr(loc.WorldID, domain.DefaultWorldID)
	pack := resolveWorldPackPtr(wp)

	// 1. Check present room NPCs or DB NPCs at this location for an existing alive thief/scavenger
	isSuitableThief := func(n domain.NPC) bool {
		if n.Mobility == domain.NPCMobilityCompanion {
			return false
		}
		if !n.IsAliveAt(starTs) {
			return false
		}
		if !LocationsMatch(n.HomeLocation, loc.Name) && !LocationsMatch(n.HomeLocation, loc.CanonicalName) && !LocationsMatch(n.HomeLocation, loc.ID) {
			return false
		}
		cls := strings.ToLower(n.RPGClass + " " + n.Name)
		if strings.Contains(cls, "盜賊") || strings.Contains(cls, "扒手") || strings.Contains(cls, "拾荒") ||
			strings.Contains(cls, "賊") || strings.Contains(cls, "thief") || strings.Contains(cls, "scavenger") ||
			strings.Contains(cls, "cutpurse") || strings.Contains(cls, "rogue") {
			return true
		}
		return n.IsDynamic && n.PersonalityProfile != nil && n.PersonalityProfile.Altruism <= 35 && n.PersonalityProfile.Suspicion >= 60
	}

	if rc != nil {
		for _, n := range rc.NPCs {
			if isSuitableThief(n) {
				return n, false
			}
		}
	}
	if timelineRepo != nil {
		if dbNPCs, err := timelineRepo.ListWorldNPCsAtLocation(ctx, worldID, loc.ID, loc.Name); err == nil {
			for _, n := range dbNPCs {
				if isSuitableThief(n) {
					return n, false
				}
			}
		}
	}

	// 2. Dynamically spawn a 100% real NPC thief/scavenger with 6D profile, lifespan, and isolated memory
	npcID := "npc-dyn-" + strings.ToLower(domain.NewULID())
	seed := DerivePersonalitySeed(npcID)
	arch := medievalThiefArchetypes[int(seed%int64(len(medievalThiefArchetypes)))]
	if strings.Contains(strings.ToLower(loc.Name+loc.CanonicalName), "森林") ||
		strings.Contains(strings.ToLower(loc.Name+loc.CanonicalName), "荒原") ||
		strings.Contains(strings.ToLower(loc.Name+loc.CanonicalName), "forest") {
		arch = medievalThiefArchetypes[1]
	}

	prof, anomalies := RollNPCPersonality(&pack, arch.RPGClass, seed)
	if prof.Altruism > 40 {
		prof.Altruism = 30
	}
	prof.NormalizeDimensions()

	displayName := arch.Translations["zh-TW"]
	if displayName == "" {
		displayName = arch.CanonicalName
	}
	spawnRoomID := "tavern-1"
	if rc != nil && rc.RoomID != "" {
		spawnRoomID = rc.RoomID
	}

	thief := domain.NPC{
		ID:                      npcID,
		WorldID:                 worldID,
		Name:                    displayName,
		Race:                    arch.Race,
		RPGClass:                arch.RPGClass,
		PersonaPrompt:           arch.PersonaPrompt,
		SpeakingStyle:           arch.SpeakingStyle,
		LifeGoal:                arch.LifeGoal,
		SurfacePersona:          prof.SurfacePersona,
		Anomalies:               anomalies,
		Mobility:                domain.NPCMobilityAnchored,
		HomeLocation:            loc.Name,
		AppearanceSummary:       arch.Appearance,
		AppearanceSeedPrompt:    arch.SeedPromptEN,
		VisualSeed:              DeriveVisualSeed(npcID),
		IsDynamic:               true,
		SpawnedRoomID:           spawnRoomID,
		Location:                loc.Name,
		IsActive:                true,
		IsEngaged:               false,
		Mood:                    "警惕",
		DiscoveredStarTimestamp: starTs,
		PersonalityProfile:      prof,
	}
	AssignNPCAgeAndLifespan(&thief, 0, starTs, seed, &pack)
	for i := range thief.Anomalies {
		if strings.TrimSpace(thief.Anomalies[i].BackstoryEN) == "" {
			thief.Anomalies[i].BackstoryEN = BuildFallbackAnomalyBackstoryEN(thief, thief.Anomalies[i], &pack)
		}
	}

	if roomNPCRepo != nil {
		if err := roomNPCRepo.UpsertRoomNPC(ctx, spawnRoomID, thief); err != nil {
			slog.Default().Error("director.upsert_room_npc_failed",
				"context", "spawn_thief_npc",
				"room_id", spawnRoomID,
				"npc_id", thief.ID,
				"npc_name", thief.Name,
				"error", err.Error(),
			)
			return domain.NPC{}, false
		}
	}
	if rc != nil {
		rc.NPCs = append(rc.NPCs, thief)
	}
	return thief, true
}

func recordThiefIsolatedMemory(
	ctx context.Context,
	memRepo repository.NPCMemoryRepository,
	worldID, npcID string,
	loc *domain.Location,
	itemNameEN string,
	starTs int64,
	melted bool,
) {
	if memRepo == nil || npcID == "" {
		return
	}
	// Stored under world-level target key so it does not leak original owner's secret identity
	targetKey := "world:" + worldID
	existing, _ := memRepo.GetMemorySummary(ctx, worldID, npcID, targetKey)
	summary := fmt.Sprintf("Picked up %s at %s.", itemNameEN, fallbackStr(loc.CanonicalName, loc.Name))
	if melted {
		summary = fmt.Sprintf("Sold and melted down %s taken from %s.", itemNameEN, fallbackStr(loc.CanonicalName, loc.Name))
	}
	if existing != nil && strings.TrimSpace(existing.Summary) != "" {
		summary = existing.Summary + " " + summary
	}
	_ = memRepo.SaveMemorySummary(ctx, domain.NPCMemorySummary{
		WorldID:                     worldID,
		NPCID:                       npcID,
		TargetCharacterID:           targetKey,
		Summary:                     summary,
		RecentWindowSize:            domain.DefaultRecentEvents,
		SummarizedUpToStarTimestamp: starTs,
	})
}

func findNPCByIDInContextOrRepo(
	ctx context.Context,
	timelineRepo repository.WorldTimelineRepository,
	rc *domain.RoomContext,
	loc *domain.Location,
	worldID, npcID string,
) *domain.NPC {
	if rc != nil {
		for i := range rc.NPCs {
			if rc.NPCs[i].ID == npcID {
				cp := rc.NPCs[i]
				return &cp
			}
		}
	}
	if timelineRepo != nil && loc != nil {
		if list, err := timelineRepo.ListWorldNPCsAtLocation(ctx, worldID, loc.ID, loc.Name); err == nil {
			for i := range list {
				if list[i].ID == npcID {
					cp := list[i]
					return &cp
				}
			}
		}
	}
	return nil
}

func computeWeatherDegradation(
	item domain.InventoryItem,
	loc *domain.Location,
	locStatus string,
	fromTs, toTs int64,
	weatherEvents []domain.WorldEntityState,
) (newScore int, newStatus string) {
	deltaT := toTs - fromTs
	if deltaT <= 0 {
		return item.ConditionScore, item.ItemStatus
	}

	baseEnvRate := 1.0
	switch strings.ToLower(loc.EnvironmentType) {
	case domain.EnvIndoor:
		baseEnvRate = 0.2
		if locStatus == domain.EntityStatusRuins || locStatus == domain.EntityStatusDestroyed {
			baseEnvRate = 1.6
		}
	case domain.EnvHarsh:
		baseEnvRate = 2.0
	}

	placementMod := 1.0
	switch item.PlacementState {
	case domain.PlacementSubmerged:
		placementMod = 2.2
	case domain.PlacementOnGround:
		placementMod = 1.2
	case domain.PlacementEmbedded:
		placementMod = 1.1
	case domain.PlacementOnSurface:
		placementMod = 0.9
	case domain.PlacementHidden:
		placementMod = 0.8
	case domain.PlacementStored:
		placementMod = 0.3
	}

	isSheltered := (strings.EqualFold(loc.EnvironmentType, domain.EnvIndoor) &&
		locStatus != domain.EntityStatusRuins &&
		locStatus != domain.EntityStatusDestroyed) ||
		item.PlacementState == domain.PlacementStored

	weatherMult := 1.0
	if !isSheltered && len(weatherEvents) > 0 {
		var coveredMins int64
		var weightedSum float64
		for _, we := range weatherEvents {
			wStart := we.EffectiveStarTimestamp
			if wStart < fromTs {
				wStart = fromTs
			}
			wEnd := payloadInt64(we.StatePayload, "ends_at_star_timestamp")
			if wEnd <= 0 {
				wEnd = we.EffectiveStarTimestamp + 180
			}
			if wEnd > toTs {
				wEnd = toTs
			}
			if wEnd <= wStart {
				continue
			}
			overlap := wEnd - wStart
			mult := 1.0
			if rawM, ok := we.StatePayload["degradation_multiplier"].(float64); ok && rawM > 0 {
				mult = rawM
			}
			coveredMins += overlap
			weightedSum += float64(overlap) * mult
		}
		if coveredMins > 0 {
			uncovered := deltaT - coveredMins
			if uncovered < 0 {
				uncovered = 0
			}
			weatherMult = (weightedSum + float64(uncovered)*1.0) / float64(deltaT)
		}
	}

	days := float64(deltaT) / 1440.0
	decay := int(days * 5.0 * baseEnvRate * weatherMult * placementMod)
	if decay < 0 {
		decay = 0
	}
	score := item.ConditionScore
	if score <= 0 {
		score = 100
	}
	newScore = score - decay
	if newScore < minConditionFloor {
		newScore = minConditionFloor
	}

	newStatus = item.ItemStatus
	if newStatus == "" || newStatus == domain.ItemStatusEquipped {
		newStatus = domain.ItemStatusIntact
	}
	if newScore <= 40 {
		newStatus = domain.ItemStatusRusty
	} else if newScore <= 75 && newStatus == domain.ItemStatusIntact {
		newStatus = domain.ItemStatusWeathered
	}
	return newScore, newStatus
}

func decideLocationFate(loc *domain.Location, item domain.InventoryItem, deltaT int64, newScore int) string {
	// Hidden items in low-traffic zones remain undisturbed and only weather in place
	if item.PlacementState == domain.PlacementHidden && strings.EqualFold(loc.TrafficLevel, domain.TrafficLow) {
		return "degrade"
	}
	if item.PlacementState == domain.PlacementSubmerged {
		return "degrade"
	}

	if strings.EqualFold(loc.SecurityLevel, domain.SecuritySafe) {
		if item.PlacementState != domain.PlacementHidden && deltaT >= 120 && item.ItemStatus != domain.ItemStatusSafekeeping {
			return "safekeeping"
		}
		return "degrade"
	}

	if strings.EqualFold(loc.SecurityLevel, domain.SecurityDangerous) {
		if item.PlacementState != domain.PlacementHidden && deltaT >= lazyEvalMinDeltaMinutes {
			return "stolen"
		}
		if item.PlacementState == domain.PlacementHidden && deltaT >= 4320 {
			// Even hidden items in dangerous high-traffic areas have a chance after 3 days
			if strings.EqualFold(loc.TrafficLevel, domain.TrafficHigh) {
				return "stolen"
			}
		}
		return "degrade"
	}

	// Normal security: high traffic can still trigger opportunistic pickup after 4+ hours if exposed
	if strings.EqualFold(loc.TrafficLevel, domain.TrafficHigh) && item.PlacementState != domain.PlacementHidden && deltaT >= 240 {
		h := fnv.New32a()
		_, _ = h.Write([]byte(item.ID + "|" + loc.ID))
		if h.Sum32()%2 == 0 || domain.EffectiveItemValue(item) >= 500 {
			return "stolen"
		}
	}
	_ = newScore
	return "degrade"
}

func itemLastEvalTimestamp(item domain.InventoryItem) int64 {
	if item.LastEvaluatedStarTimestamp != nil && *item.LastEvaluatedStarTimestamp > 0 {
		return *item.LastEvaluatedStarTimestamp
	}
	if item.DroppedAtStarTimestamp != nil && *item.DroppedAtStarTimestamp > 0 {
		return *item.DroppedAtStarTimestamp
	}
	return item.AcquiredStarTimestamp
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func payloadInt64(payload map[string]any, key string) int64 {
	if payload == nil {
		return 0
	}
	v, ok := payload[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	default:
		return 0
	}
}

func buildSimpleBilingualMap(en, zhTW string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(en) != "" {
		out["en"] = strings.TrimSpace(en)
	}
	if strings.TrimSpace(zhTW) != "" {
		out["zh-TW"] = strings.TrimSpace(zhTW)
	}
	return out
}
