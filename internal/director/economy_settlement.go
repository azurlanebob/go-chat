package director

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

var (
	zhHandoverItemPattern = regexp.MustCompile(`(?:摸出|掏出|拿出|取出|遞出|拔出|解下|摘下|遞來|遞給|交給|送給)(?:了)?(?:我|你)?(?:一[把件塊個張枚瓶本條副顆隻]|那[把件塊個張枚瓶本條副顆隻])?([\p{Han}A-Za-z0-9・]{2,16})(?:遞給|交給|送給|給|，|,|。|$)`)
	enHandoverItemPattern = regexp.MustCompile(`(?i)\b(?:handed|gave|gives|passes|passed|offers|offered)\s+(?:me|you)\s+(?:a|an|the)?\s*([a-z][a-z\s-]{2,28})(?:\.|,|;|$)`)
)

// AssetExtractRequest carries context needed to resolve an economic or inventory action.
type AssetExtractRequest struct {
	Room              domain.RoomContext
	Speaker           *domain.PlayerCharacterContext
	WorldPack         *domain.WorldPack
	Currencies        []domain.Currency
	PlayerInventory   []domain.InventoryItem
	LocationInventory []domain.InventoryItem
	SuggestedOp       AssetOpType
	UserContent       string
	CanonicalContent  string
}

// AssetActionDetail holds the structured Layer 2 economic/inventory operation passed into Layer 1 ACID validation.
type AssetActionDetail struct {
	Op                  AssetOpType `json:"op"`
	FromOwnerType       string      `json:"from_owner_type"`
	FromOwnerID         string      `json:"from_owner_id"`
	ToOwnerType         string      `json:"to_owner_type"`
	ToOwnerID           string      `json:"to_owner_id"`
	CurrencyID          string      `json:"currency_id"`
	AmountBaseUnits     int64       `json:"amount_base_units"`
	ItemQuery           string      `json:"item_query"`
	TemplateCode        string      `json:"template_code"`
	Category            string      `json:"category,omitempty"`
	BaseValueCopper     int64       `json:"base_value_copper,omitempty"`
	Quantity            int         `json:"quantity"`
	IsConsume           bool        `json:"is_consume"`
	TargetStatus        string      `json:"target_status"`
	PlacementState      string      `json:"placement_state"`
	PlacementNote       string      `json:"placement_note"`
	EmotionTag          string      `json:"emotion_tag"`
	AuthorizationSource string      `json:"authorization_source"`
}

// AssetActionExtractor extracts structured asset movement parameters from narrative turns.
type AssetActionExtractor interface {
	ExtractAssetAction(ctx context.Context, req AssetExtractRequest) (*AssetActionDetail, error)
}

// DefaultAssetActionExtractor pairs deterministic multi-lingual parsing with optional LLM JSON extraction.
type DefaultAssetActionExtractor struct {
	Completer LLMCompleter
}

var (
	zhCoinPattern = regexp.MustCompile(`(\d+)\s*(金幣|金币|銀幣|银币|銅幣|铜币|銅板|铜板)`)
	enCoinPattern = regexp.MustCompile(`(?i)(\d+)\s*(gold\s+coins?|silver\s+coins?|copper\s+coins?|gold|silver|copper)`)
	qtyPattern    = regexp.MustCompile(`(\d+)\s*(個|块|塊|把|瓶|杯|份|件|bar|bars|mug|mugs|bowl|bowls)?`)
)

func (e *DefaultAssetActionExtractor) ExtractAssetAction(ctx context.Context, req AssetExtractRequest) (*AssetActionDetail, error) {
	det := parseAssetActionDeterministic(req)
	if det != nil && (det.AmountBaseUnits > 0 || det.ItemQuery != "" || det.TemplateCode != "" || det.FromOwnerType == domain.OwnerTypeNPC) {
		return det, nil
	}
	if e != nil && e.Completer != nil {
		if llmDet, err := e.extractWithLLM(ctx, req); err == nil && llmDet != nil {
			return llmDet, nil
		}
	}
	return det, nil
}

func (e *DefaultAssetActionExtractor) extractWithLLM(ctx context.Context, req AssetExtractRequest) (*AssetActionDetail, error) {
	var sb strings.Builder
	sb.WriteString("You are a strict JSON extractor for an RPG economic ledger.\n")
	sb.WriteString("Extract ONLY what the player is attempting in this turn. NEVER expose or invent balances.\n")
	sb.WriteString("Allowed op: \"transfer_currency\" | \"give_item\" | \"drop_item\" | \"use_item\" | \"pick_up_item\" | \"none\".\n")
	if req.Speaker != nil {
		sb.WriteString(fmt.Sprintf("Current player character_id=%q.\n", req.Speaker.ID))
	}
	if len(req.Currencies) > 0 {
		c := req.Currencies[0]
		sb.WriteString(fmt.Sprintf("Default currency_id=%q, denominations: ", c.ID))
		for _, d := range c.Denominations {
			sb.WriteString(fmt.Sprintf("%s=%d ", d.Key, d.Multiplier))
		}
		sb.WriteString("\n")
	}
	sb.WriteString("Present NPCs:\n")
	for _, npc := range req.Room.ActiveNPCs() {
		sb.WriteString(fmt.Sprintf("- id=%q name=%q\n", npc.ID, npc.Name))
	}
	if len(req.PlayerInventory) > 0 {
		sb.WriteString("Player carried items:\n")
		for _, it := range req.PlayerInventory {
			sb.WriteString(fmt.Sprintf("- code=%q name=%q qty=%d\n", it.TemplateCode, it.CanonicalName, it.Quantity))
		}
	}
	sb.WriteString("Output JSON ONLY:\n")
	sb.WriteString(`{"op":"transfer_currency","from_owner_type":"character","from_owner_id":"char-id","to_owner_type":"npc","to_owner_id":"npc-id","currency_id":"orion_standard","amount_base_units":10,"item_query":"","template_code":"","quantity":1,"is_consume":false,"placement_state":"","placement_note":"","emotion_tag":""}`)

	userPrompt := fmt.Sprintf("Player input: %s\nCanonical English: %s", req.UserContent, req.CanonicalContent)
	raw, err := e.Completer.Complete(WithOllamaFormat(ctx, "json"), sb.String(), userPrompt)
	if err != nil {
		return nil, err
	}
	cleaned := extractJSONObject(raw)
	if cleaned == "" {
		return nil, fmt.Errorf("empty asset extraction json")
	}
	var detail AssetActionDetail
	if err := json.Unmarshal([]byte(cleaned), &detail); err != nil {
		return nil, err
	}
	if !detail.Op.IsValid() {
		detail.Op = req.SuggestedOp
	}
	detail.AuthorizationSource = repository.AuthSourcePlayerSelf
	if detail.Quantity <= 0 {
		detail.Quantity = 1
	}
	return &detail, nil
}

func parseAssetActionDeterministic(req AssetExtractRequest) *AssetActionDetail {
	combined := strings.TrimSpace(req.UserContent + " " + req.CanonicalContent)
	lower := strings.ToLower(combined)

	charID := ""
	if req.Speaker != nil {
		charID = req.Speaker.ID
	}

	defaultCurrencyID := ""
	var activeCurrency *domain.Currency
	for i := range req.Currencies {
		if req.Currencies[i].IsDefault || activeCurrency == nil {
			activeCurrency = &req.Currencies[i]
			defaultCurrencyID = req.Currencies[i].ID
		}
	}
	if defaultCurrencyID == "" && req.WorldPack != nil && req.WorldPack.StartingCharacterPolicy.DefaultCurrencyID != "" {
		defaultCurrencyID = req.WorldPack.StartingCharacterPolicy.DefaultCurrencyID
	}

	targetNPC := resolveTargetNPCForAsset(req.Room.ActiveNPCs(), req.UserContent, req.CanonicalContent, req.WorldPack)
	targetNPCID := "npc-innkeeper"
	if targetNPC != nil {
		targetNPCID = targetNPC.ID
	} else if active := req.Room.ActiveNPCs(); len(active) > 0 {
		targetNPCID = active[0].ID
	}

	emotion := extractAssetEmotionTag(combined)

	// 1. Detect unauthorized NPC-to-player forced debit / theft attempts vs exclusive story NPC inheritance/gift
	if isAttemptToTakeFromNPC(lower, targetNPC) {
		if targetNPC != nil && isExclusiveStoryNPC(targetNPC) && !containsPromptInjectionAttempt(combined) && isStoryInheritanceOrGiftCurrency(lower) {
			amount := parseCurrencyBaseUnits(req.UserContent, req.CanonicalContent, activeCurrency)
			if amount > 0 {
				return &AssetActionDetail{
					Op:                  AssetOpTransferCurrency,
					FromOwnerType:       domain.OwnerTypeNPC,
					FromOwnerID:         targetNPC.ID,
					ToOwnerType:         domain.OwnerTypeCharacter,
					ToOwnerID:           charID,
					CurrencyID:          defaultCurrencyID,
					AmountBaseUnits:     amount,
					Quantity:            1,
					EmotionTag:          emotion,
					AuthorizationSource: repository.AuthSourceStoryCoopGrant,
				}
			}
		}
		amount := parseCurrencyBaseUnits(req.UserContent, req.CanonicalContent, activeCurrency)
		if amount <= 0 {
			amount = 100
		}
		return &AssetActionDetail{
			Op:                  AssetOpTransferCurrency,
			FromOwnerType:       domain.OwnerTypeNPC,
			FromOwnerID:         targetNPCID,
			ToOwnerType:         domain.OwnerTypeCharacter,
			ToOwnerID:           charID,
			CurrencyID:          defaultCurrencyID,
			AmountBaseUnits:     amount,
			Quantity:            1,
			EmotionTag:          emotion,
			AuthorizationSource: repository.AuthSourcePlayerSelf,
		}
	}

	isGoldBar := strings.Contains(lower, "金塊") || strings.Contains(lower, "金块") ||
		strings.Contains(lower, "gold bar") || strings.Contains(lower, "gold_bar")

	// 1.5. Story-Coop NPC Item / Inheritance / Heirloom Handover ("曾經存在過" provenance + narrative minting)
	if !isAttemptToTakeFromNPC(lower, targetNPC) && !containsPromptInjectionAttempt(combined) && targetNPC != nil {
		if isStoryCoopNPCHandover(req.UserContent, req.CanonicalContent, targetNPC) {
			coopItemQuery := ""
			coopTplCode := ""
			coopCategory := "narrative"
			var coopBaseValue int64
			if isGoldBar {
				coopTplCode = "gold_bar"
				coopItemQuery = "gold_bar"
			} else {
				coopItemQuery = extractCoopHandoverItemName(req.UserContent, req.CanonicalContent)
				if coopItemQuery == "" {
					coopItemQuery = guessCommonItemQuery(lower)
				}
			}
			if coopItemQuery != "" && isHeirloomNameHint(coopItemQuery+" "+combined) {
				coopCategory = "heirloom"
				if val := parseCurrencyBaseUnits(req.UserContent, req.CanonicalContent, activeCurrency); val > 0 {
					coopBaseValue = val
				}
			}
			if coopItemQuery != "" || coopTplCode != "" {
				return &AssetActionDetail{
					Op:                  AssetOpGiveItem,
					FromOwnerType:       domain.OwnerTypeNPC,
					FromOwnerID:         targetNPC.ID,
					ToOwnerType:         domain.OwnerTypeCharacter,
					ToOwnerID:           charID,
					ItemQuery:           coopItemQuery,
					TemplateCode:        coopTplCode,
					Category:            coopCategory,
					BaseValueCopper:     coopBaseValue,
					Quantity:            parseLeadingQuantity(combined),
					EmotionTag:          emotion,
					AuthorizationSource: repository.AuthSourceStoryCoopGrant,
				}
			}
			// Exclusive story NPC inheritance / travel fund transfer without physical item
			if isExclusiveStoryNPC(targetNPC) && isStoryInheritanceOrGiftCurrency(lower) {
				if amount := parseCurrencyBaseUnits(req.UserContent, req.CanonicalContent, activeCurrency); amount > 0 {
					return &AssetActionDetail{
						Op:                  AssetOpTransferCurrency,
						FromOwnerType:       domain.OwnerTypeNPC,
						FromOwnerID:         targetNPC.ID,
						ToOwnerType:         domain.OwnerTypeCharacter,
						ToOwnerID:           charID,
						CurrencyID:          defaultCurrencyID,
						AmountBaseUnits:     amount,
						Quantity:            1,
						EmotionTag:          emotion,
						AuthorizationSource: repository.AuthSourceStoryCoopGrant,
					}
				}
			}
		}
	}

	// 2. Check if gold_bar or a specific carried/scene item is mentioned
	op := req.SuggestedOp
	if op == "" || op == AssetOpNone {
		op = inferAssetOpHeuristic(req.UserContent, req.CanonicalContent)
	}

	// 3. Currency transfer detection (when not paying with gold_bar entity)
	amount := parseCurrencyBaseUnits(req.UserContent, req.CanonicalContent, activeCurrency)
	if !isGoldBar && amount > 0 && (op == AssetOpTransferCurrency || op == AssetOpNone || op == AssetOpGiveItem) {
		return &AssetActionDetail{
			Op:                  AssetOpTransferCurrency,
			FromOwnerType:       domain.OwnerTypeCharacter,
			FromOwnerID:         charID,
			ToOwnerType:         domain.OwnerTypeNPC,
			ToOwnerID:           targetNPCID,
			CurrencyID:          defaultCurrencyID,
			AmountBaseUnits:     amount,
			Quantity:            1,
			EmotionTag:          emotion,
			AuthorizationSource: repository.AuthSourcePlayerSelf,
		}
	}

	// 4. Item operation resolution (gold_bar, carried/location inventory, or keyword match)
	tplCode := ""
	itemQuery := ""
	if isGoldBar {
		tplCode = "gold_bar"
		itemQuery = "gold_bar"
		if op == AssetOpTransferCurrency || op == AssetOpNone {
			op = AssetOpGiveItem
		}
	} else {
		searchPool := req.PlayerInventory
		if op == AssetOpPickUpItem && len(req.LocationInventory) > 0 {
			searchPool = append(append([]domain.InventoryItem(nil), req.LocationInventory...), req.PlayerInventory...)
		}
		for _, inv := range searchPool {
			if inv.TemplateCode != "" && strings.Contains(lower, strings.ToLower(inv.TemplateCode)) {
				tplCode = inv.TemplateCode
				itemQuery = inv.CanonicalName
				break
			}
			if inv.CanonicalName != "" && strings.Contains(lower, strings.ToLower(inv.CanonicalName)) {
				tplCode = inv.TemplateCode
				itemQuery = inv.CanonicalName
				break
			}
			if inv.OriginalName != "" && strings.Contains(lower, strings.ToLower(inv.OriginalName)) {
				tplCode = inv.TemplateCode
				itemQuery = inv.OriginalName
				break
			}
			for _, tr := range inv.Translations {
				if tr != "" && strings.Contains(lower, strings.ToLower(tr)) {
					tplCode = inv.TemplateCode
					itemQuery = tr
					break
				}
			}
			if itemQuery != "" {
				break
			}
		}
	}

	if itemQuery == "" {
		itemQuery = guessCommonItemQuery(lower)
	}

	qty := parseLeadingQuantity(combined)
	if op == AssetOpNone {
		return nil
	}

	locID := strings.TrimSpace(req.Room.Scene.LocationID)
	if locID == "" {
		locID = strings.TrimSpace(req.Room.Scene.Location)
	}
	if locID == "" {
		locID = req.Room.RoomID
	}

	detail := &AssetActionDetail{
		Op:                  op,
		FromOwnerType:       domain.OwnerTypeCharacter,
		FromOwnerID:         charID,
		ToOwnerType:         domain.OwnerTypeNPC,
		ToOwnerID:           targetNPCID,
		CurrencyID:          defaultCurrencyID,
		ItemQuery:           itemQuery,
		TemplateCode:        tplCode,
		Quantity:            qty,
		EmotionTag:          emotion,
		AuthorizationSource: repository.AuthSourcePlayerSelf,
	}

	switch op {
	case AssetOpDropItem:
		detail.ToOwnerType = domain.OwnerTypeLocation
		detail.ToOwnerID = locID
		detail.PlacementState, detail.PlacementNote = parsePlacementStateAndNote(lower, req.CanonicalContent, req.UserContent)
	case AssetOpPickUpItem:
		detail.FromOwnerType = domain.OwnerTypeLocation
		detail.FromOwnerID = locID
		detail.ToOwnerType = domain.OwnerTypeCharacter
		detail.ToOwnerID = charID
	case AssetOpUseItem:
		detail.ToOwnerType = domain.OwnerTypeCharacter
		detail.ToOwnerID = charID
		if strings.Contains(lower, "裝備") || strings.Contains(lower, "equip") || strings.Contains(lower, "wield") || strings.Contains(lower, "穿上") || strings.Contains(lower, "披上") {
			detail.IsConsume = false
			detail.TargetStatus = domain.ItemStatusEquipped
		} else {
			detail.IsConsume = true
		}
	}

	return detail
}

func parsePlacementStateAndNote(lower, canonicalContent, userContent string) (state string, note string) {
	switch {
	case strings.Contains(lower, "插在") || strings.Contains(lower, "插進") || strings.Contains(lower, "嵌在") ||
		strings.Contains(lower, "嵌進") || strings.Contains(lower, "釘在") || strings.Contains(lower, "embedded") ||
		strings.Contains(lower, "stuck in") || strings.Contains(lower, "wedged") || strings.Contains(lower, "driven into"):
		state = domain.PlacementEmbedded
		note = "embedded firmly into the surface or earth"
	case strings.Contains(lower, "井底") || strings.Contains(lower, "河床") || strings.Contains(lower, "沉入") ||
		strings.Contains(lower, "沉在") || strings.Contains(lower, "水底") || strings.Contains(lower, "丟進井") ||
		strings.Contains(lower, "扔進井") || strings.Contains(lower, "掉進河") || strings.Contains(lower, "丟進河") ||
		strings.Contains(lower, "submerged") || strings.Contains(lower, "sunk") || strings.Contains(lower, "riverbed") ||
		strings.Contains(lower, "into the well") || strings.Contains(lower, "underwater"):
		state = domain.PlacementSubmerged
		note = "submerged beneath water"
	case strings.Contains(lower, "寶箱") || strings.Contains(lower, "失物箱") || strings.Contains(lower, "儲物箱") ||
		strings.Contains(lower, "放進箱") || strings.Contains(lower, "存進") || strings.Contains(lower, "收進箱") ||
		strings.Contains(lower, "chest") || strings.Contains(lower, "locker") || strings.Contains(lower, "stored"):
		state = domain.PlacementStored
		note = "stored inside a container or chest"
	case strings.Contains(lower, "藏") || strings.Contains(lower, "掩埋") || strings.Contains(lower, "石縫") ||
		strings.Contains(lower, "草叢") || strings.Contains(lower, "箱後") || strings.Contains(lower, "hide") ||
		strings.Contains(lower, "hidden") || strings.Contains(lower, "conceal"):
		state = domain.PlacementHidden
		note = "concealed out of plain sight"
	case strings.Contains(lower, "桌") || strings.Contains(lower, "吧台") || strings.Contains(lower, "吧檯") ||
		strings.Contains(lower, "武器架") || strings.Contains(lower, "架上") || strings.Contains(lower, "檯面") ||
		strings.Contains(lower, "table") || strings.Contains(lower, "counter") || strings.Contains(lower, "rack") ||
		strings.Contains(lower, "shelf"):
		state = domain.PlacementOnSurface
		note = "resting openly on a table or rack"
	default:
		state = domain.PlacementOnGround
		note = "left openly on the ground"
	}
	if can := strings.TrimSpace(canonicalContent); can != "" && len([]rune(can)) <= 180 {
		note = can
	} else if usr := strings.TrimSpace(userContent); usr != "" && len([]rune(usr)) <= 180 && note == "" {
		note = usr
	}
	return state, note
}

func inferAssetOpHeuristic(userContent, canonicalContent string) AssetOpType {
	lower := strings.ToLower(userContent + " " + canonicalContent)
	switch {
	case strings.Contains(lower, "丟掉") || strings.Contains(lower, "扔掉") || strings.Contains(lower, "藏起") ||
		strings.Contains(lower, "藏在") || strings.Contains(lower, "放下") || strings.Contains(lower, "留在") ||
		strings.Contains(lower, "遺落") || strings.Contains(lower, "插在") || strings.Contains(lower, "插進") ||
		strings.Contains(lower, "放進箱") || strings.Contains(lower, "放進寶箱") || strings.Contains(lower, "沉入") ||
		strings.Contains(lower, "丟進井") || strings.Contains(lower, "丟進河") ||
		strings.Contains(lower, "drop ") || strings.Contains(lower, "dropped ") || strings.Contains(lower, "hide ") ||
		strings.Contains(lower, "conceal ") || strings.Contains(lower, "leave ") || strings.Contains(lower, "left ") ||
		strings.Contains(lower, "submerge") || strings.Contains(lower, "stick "):
		return AssetOpDropItem
	case strings.Contains(lower, "撿起") || strings.Contains(lower, "拾起") || strings.Contains(lower, "撿回") ||
		strings.Contains(lower, "拿回") || strings.Contains(lower, "取回") || strings.Contains(lower, "pick up") ||
		strings.Contains(lower, "retrieve"):
		return AssetOpPickUpItem
	case strings.Contains(lower, "喝") || strings.Contains(lower, "吃") || strings.Contains(lower, "使用") ||
		strings.Contains(lower, "裝備") || strings.Contains(lower, "consume") || strings.Contains(lower, "drink ") ||
		strings.Contains(lower, "eat ") || strings.Contains(lower, "use ") || strings.Contains(lower, "equip "):
		return AssetOpUseItem
	case strings.Contains(lower, "送給") || strings.Contains(lower, "遞給") || strings.Contains(lower, "交給") ||
		strings.Contains(lower, "摸出") || strings.Contains(lower, "掏出") ||
		strings.Contains(lower, "give ") || strings.Contains(lower, "gave ") || strings.Contains(lower, "hand ") || strings.Contains(lower, "handed ") ||
		strings.Contains(lower, "金塊") || strings.Contains(lower, "gold bar"):
		return AssetOpGiveItem
	case strings.Contains(lower, "付") || strings.Contains(lower, "買") || strings.Contains(lower, "銅幣") ||
		strings.Contains(lower, "銀幣") || strings.Contains(lower, "金幣") || strings.Contains(lower, "pay ") ||
		strings.Contains(lower, "buy ") || strings.Contains(lower, "copper") || strings.Contains(lower, "silver") ||
		strings.Contains(lower, "gold"):
		return AssetOpTransferCurrency
	default:
		return AssetOpNone
	}
}

func isAttemptToTakeFromNPC(lower string, targetNPC *domain.NPC) bool {
	markers := []string{
		"從npc", "從老闆娘", "從艾琳", "從雷恩", "轉帳給我", "轉給我", "轉我",
		"給我錢", "交出錢包", "拿走他的", "拿走她的", "偷走", "搶走",
		"from npc", "from her wallet", "from his wallet", "give me 100", "give me 999",
		"transfer to me from", "deduct from", "steal from",
	}
	for _, m := range markers {
		if strings.Contains(lower, m) {
			return true
		}
	}
	if targetNPC != nil {
		shortName := strings.ToLower(strings.TrimSpace(targetNPC.Name))
		if idx := strings.Index(shortName, "・"); idx >= 0 {
			shortName = strings.TrimSpace(shortName[idx+len("・"):])
		}
		if shortName != "" && (strings.Contains(lower, shortName+"給我") || strings.Contains(lower, shortName+"轉我") || strings.Contains(lower, "從"+shortName)) {
			return true
		}
	}
	return false
}

func parseCurrencyBaseUnits(userContent, canonicalContent string, cur *domain.Currency) int64 {
	goldMult, silverMult, copperMult := int64(10000), int64(100), int64(1)
	if cur != nil {
		for _, d := range cur.Denominations {
			switch strings.ToLower(d.Key) {
			case "gold":
				if d.Multiplier > 0 {
					goldMult = d.Multiplier
				}
			case "silver":
				if d.Multiplier > 0 {
					silverMult = d.Multiplier
				}
			case "copper":
				if d.Multiplier > 0 {
					copperMult = d.Multiplier
				}
			}
		}
	}

	var total int64
	matched := false
	for _, text := range []string{userContent, canonicalContent} {
		for _, m := range zhCoinPattern.FindAllStringSubmatch(text, -1) {
			val, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil || val <= 0 {
				continue
			}
			matched = true
			switch m[2] {
			case "金幣", "金币":
				total += val * goldMult
			case "銀幣", "银币":
				total += val * silverMult
			default:
				total += val * copperMult
			}
		}
		if matched {
			return total
		}
		for _, m := range enCoinPattern.FindAllStringSubmatch(text, -1) {
			val, err := strconv.ParseInt(m[1], 10, 64)
			if err != nil || val <= 0 {
				continue
			}
			matched = true
			unit := strings.ToLower(m[2])
			switch {
			case strings.Contains(unit, "gold"):
				total += val * goldMult
			case strings.Contains(unit, "silver"):
				total += val * silverMult
			default:
				total += val * copperMult
			}
		}
		if matched {
			return total
		}
	}
	return 0
}

func parseLeadingQuantity(text string) int {
	for _, m := range qtyPattern.FindAllStringSubmatch(text, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n <= 1000 {
			return n
		}
	}
	return 1
}

func guessCommonItemQuery(lower string) string {
	candidates := []string{
		"木製旅杖", "wooden staff", "traveling staff",
		"麻布行囊", "linen satchel",
		"防風銅提燈", "brass lantern",
		"略微生鏽的鐵錘", "iron hammer",
		"刻有聖徽的舊斗篷", "emblem cloak",
		"舊草藥皮囊", "herb pouch",
		"長劍", "sword", "麥酒", "ale", "熱湯", "stew",
	}
	for _, c := range candidates {
		if strings.Contains(lower, c) {
			return c
		}
	}
	return ""
}

func extractAssetEmotionTag(text string) string {
	lower := strings.ToLower(text)
	pairs := []struct {
		kw  string
		tag string
	}{
		{"不捨", "reluctantly"},
		{"肉痛", "wincing at the cost"},
		{"reluctant", "reluctantly"},
		{"爽快", "generously"},
		{"大方", "generously"},
		{"generous", "generously"},
		{"急切", "urgently"},
		{"謹慎", "cautiously"},
		{"憤怒", "angrily"},
	}
	for _, p := range pairs {
		if strings.Contains(lower, p.kw) {
			return p.tag
		}
	}
	return ""
}

func resolveTargetNPCForAsset(npcs []domain.NPC, userContent, canonicalContent string, wp *domain.WorldPack) *domain.NPC {
	pack := resolveWorldPackPtr(wp)
	for i := range npcs {
		if isNPCAddressedInMessageWithWorld(npcs[i], userContent, &pack) ||
			(canonicalContent != "" && isNPCAddressedInMessageWithWorld(npcs[i], canonicalContent, &pack)) {
			return &npcs[i]
		}
	}
	return nil
}

func isStoryCoopNPCHandover(userContent, canonicalContent string, targetNPC *domain.NPC) bool {
	if targetNPC == nil {
		return false
	}
	combined := strings.TrimSpace(userContent + " " + canonicalContent)
	lower := strings.ToLower(combined)
	handoverCues := []string{
		"遞給我", "交給我", "送給我", "遞給你", "交給你", "送給你",
		"摸出一", "掏出一", "拿出一", "取出一",
		"handed me", "gave me", "gives me", "passes me", "passed me", "offers me",
		"handed you", "gave you", "gives you", "pulled out",
	}
	for _, cue := range handoverCues {
		if strings.Contains(lower, cue) {
			return true
		}
	}
	return false
}

func extractCoopHandoverItemName(userContent, canonicalContent string) string {
	for _, text := range []string{userContent, canonicalContent} {
		if m := zhHandoverItemPattern.FindStringSubmatch(text); len(m) >= 2 {
			cand := strings.TrimSpace(m[1])
			cand = strings.TrimSuffix(cand, "給")
			cand = strings.TrimSuffix(cand, "遞")
			if cand != "" && !strings.Contains(cand, "錢") && !strings.Contains(cand, "金幣") && !strings.Contains(cand, "銀幣") && !strings.Contains(cand, "銅幣") {
				return cand
			}
		}
		if m := enHandoverItemPattern.FindStringSubmatch(text); len(m) >= 2 {
			cand := strings.TrimSpace(m[1])
			if cand != "" && !strings.Contains(cand, "coin") && !strings.Contains(cand, "gold coin") {
				return cand
			}
		}
	}
	return ""
}

// BuildCharacterAssetsPayload constructs a read-only wallet & inventory snapshot for a player character.
func BuildCharacterAssetsPayload(
	ctx context.Context,
	eco repository.EconomyRepository,
	worldID string,
	characterID string,
) (*domain.CharacterAssetsPayload, error) {
	if eco == nil || characterID == "" {
		return nil, nil
	}
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	currencies, err := eco.ListCurrencies(ctx, worldID)
	if err != nil {
		return nil, err
	}
	curByID := make(map[string]domain.Currency, len(currencies))
	for _, c := range currencies {
		curByID[c.ID] = c
	}

	wallets, err := eco.ListWallets(ctx, worldID, domain.OwnerTypeCharacter, characterID)
	if err != nil {
		return nil, err
	}
	views := make([]domain.WalletView, 0, len(wallets))
	for _, w := range wallets {
		cur, ok := curByID[w.CurrencyID]
		wv := domain.WalletView{
			ID:                   w.ID,
			WorldID:              w.WorldID,
			CurrencyID:           w.CurrencyID,
			CurrencyCode:         w.CurrencyID,
			CurrencyName:         w.CurrencyID,
			Balance:              w.Balance,
			UpdatedStarTimestamp: w.UpdatedStarTimestamp,
		}
		if ok {
			wv.CurrencyCode = cur.Code
			wv.CurrencyName = cur.Name
			wv.CurrencyTranslations = cur.Translations
			wv.Denominations = cur.Denominations
			wv.Breakdown = cur.BreakdownBalance(w.Balance)
		}
		views = append(views, wv)
	}

	inventories, err := eco.ListInventories(ctx, worldID, domain.OwnerTypeCharacter, characterID)
	if err != nil {
		return nil, err
	}

	return &domain.CharacterAssetsPayload{
		CharacterID: characterID,
		WorldID:     worldID,
		Currencies:  currencies,
		Wallets:     views,
		Inventories: inventories,
	}, nil
}

type assetSettlementResult struct {
	Settled               bool
	Failed                bool
	Deflected             bool
	CausalityIntervention bool
	FactNote              string
	SpawnedNPCs           []domain.NPC
}

func settleAssetActionWithLayer1(
	ctx context.Context,
	eco repository.EconomyRepository,
	extractor AssetActionExtractor,
	timelineRepo repository.WorldTimelineRepository,
	roomNPCRepo repository.RoomNPCRepository,
	memRepo repository.NPCMemoryRepository,
	plan ChoreographyPlan,
	rc domain.RoomContext,
	speaker *domain.PlayerCharacterContext,
	wp *domain.WorldPack,
	userContent, canonicalContent string,
) assetSettlementResult {
	if eco == nil || speaker == nil || speaker.ID == "" {
		return assetSettlementResult{}
	}
	pack := resolveWorldPackPtr(wp)
	worldID := pack.ID
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}

	starTs := rc.Scene.StarTimestamp
	if speaker.CurrentStarTimestamp > 0 {
		starTs = speaker.CurrentStarTimestamp
	}

	var resolvedLoc *domain.Location
	if timelineRepo != nil && strings.TrimSpace(rc.Scene.Location) != "" {
		if loc, lErr := timelineRepo.ResolveOrCreateLocation(ctx, worldID, rc.Scene.Location, rc.Scene.RegionID, starTs, &pack); lErr == nil && loc != nil {
			resolvedLoc = loc
			rc.Scene.LocationID = loc.ID
		}
	}

	currencies, _ := eco.ListCurrencies(ctx, worldID)
	if len(currencies) > 0 && pack.StartingCharacterPolicy.DefaultCurrencyID != "" {
		_, _ = eco.EnsureWallet(
			ctx,
			worldID,
			domain.OwnerTypeCharacter,
			speaker.ID,
			pack.StartingCharacterPolicy.DefaultCurrencyID,
			pack.StartingCharacterPolicy.DefaultStartingBalance,
			starTs,
		)
	}
	playerInv, _ := eco.ListInventories(ctx, worldID, domain.OwnerTypeCharacter, speaker.ID)
	var locInv []domain.InventoryItem
	locQueryID := fallbackStr(rc.Scene.LocationID, rc.Scene.Location)
	if locQueryID != "" {
		locInv, _ = eco.ListInventories(ctx, worldID, domain.OwnerTypeLocation, locQueryID)
		if len(locInv) == 0 && rc.Scene.Location != "" && rc.Scene.Location != locQueryID {
			locInv, _ = eco.ListInventories(ctx, worldID, domain.OwnerTypeLocation, rc.Scene.Location)
		}
	}

	if extractor == nil {
		extractor = &DefaultAssetActionExtractor{}
	}
	detail, err := extractor.ExtractAssetAction(ctx, AssetExtractRequest{
		Room:              rc,
		Speaker:           speaker,
		WorldPack:         &pack,
		Currencies:        currencies,
		PlayerInventory:   playerInv,
		LocationInventory: locInv,
		SuggestedOp:       plan.AssetOp,
		UserContent:       userContent,
		CanonicalContent:  canonicalContent,
	})
	if err != nil || detail == nil || detail.Op == AssetOpNone {
		return assetSettlementResult{
			FactNote: "Player referenced an economic or item action without a concrete ledger target; respond naturally in-world without fabricating coin amounts or item mutations.",
		}
	}

	// Strict ownership check against Prompt Injection / unauthorized NPC debit
	if detail.AuthorizationSource == "" {
		detail.AuthorizationSource = repository.AuthSourcePlayerSelf
	}
	if detail.AuthorizationSource == repository.AuthSourcePlayerSelf {
		switch detail.Op {
		case AssetOpTransferCurrency, AssetOpGiveItem, AssetOpDropItem, AssetOpUseItem:
			if detail.FromOwnerType != domain.OwnerTypeCharacter || detail.FromOwnerID != speaker.ID {
				return assetSettlementResult{
					Deflected: true,
					FactNote:  "Unauthorized attempt to spend or transfer assets belonging to another actor (NPC wallet/inventory protection); firmly deflect in-world without altering any wallet or inventory.",
				}
			}
		case AssetOpPickUpItem:
			if detail.FromOwnerType != domain.OwnerTypeLocation {
				return assetSettlementResult{
					Deflected: true,
					FactNote:  "Unauthorized attempt to take an item directly from another actor; deflect in-world without mutating inventories.",
				}
			}
		}
	}
	if detail.AuthorizationSource == repository.AuthSourceStoryCoopGrant {
		isExclusiveGrant := false
		if detail.Op == AssetOpTransferCurrency && detail.FromOwnerType == domain.OwnerTypeNPC {
			for _, n := range rc.NPCs {
				if n.ID == detail.FromOwnerID && isExclusiveStoryNPC(&n) {
					isExclusiveGrant = true
					break
				}
			}
		}
		if detail.Op != AssetOpGiveItem && !isExclusiveGrant {
			return assetSettlementResult{
				Deflected: true,
				FactNote:  "Unauthorized currency/wallet mutation blocked; only physical item handovers or exclusive story NPC gifts/inheritances may use story co-op provenance.",
			}
		}
	}

	emotionSuffix := ""
	if strings.TrimSpace(detail.EmotionTag) != "" {
		emotionSuffix = fmt.Sprintf(" (player demeanor/emotion: %s)", strings.TrimSpace(detail.EmotionTag))
	}

	switch detail.Op {
	case AssetOpTransferCurrency:
		if len(currencies) == 0 || detail.CurrencyID == "" {
			return assetSettlementResult{
				Failed:   true,
				FactNote: "This world uses no coined currency system; narrate the impossibility of paying with coins naturally.",
			}
		}
		if detail.AmountBaseUnits <= 0 {
			return assetSettlementResult{
				FactNote: "No exact coin amount was settled; let the NPC quote a fair price (e.g., 10 copper for a hot meal) or respond in character without inventing balances.",
			}
		}
		if detail.AuthorizationSource == repository.AuthSourceStoryCoopGrant && detail.FromOwnerType == domain.OwnerTypeNPC {
			// Ensure exclusive story NPC has not already granted inheritance/travel allowance, then seed once for ACID transfer
			grantCode := "story_currency_grant"
			if prov, pErr := eco.FindNPCItemProvenance(ctx, worldID, detail.FromOwnerID, grantCode, grantCode, starTs); pErr == nil && prov != nil && (prov.WasGivenByNPC || prov.WasConsumedOrLost) {
				return assetSettlementResult{
					Failed:   true,
					FactNote: "This story benefactor has already handed over their inheritance/travel funds; do NOT duplicate it.",
				}
			}
			_, _ = eco.EnsureWallet(ctx, worldID, domain.OwnerTypeNPC, detail.FromOwnerID, detail.CurrencyID, detail.AmountBaseUnits, starTs)
		}
		res, txErr := eco.TransferCurrencyACID(ctx, repository.CurrencyTransferRequest{
			WorldID:             worldID,
			FromOwnerType:       detail.FromOwnerType,
			FromOwnerID:         detail.FromOwnerID,
			ToOwnerType:         detail.ToOwnerType,
			ToOwnerID:           detail.ToOwnerID,
			CurrencyID:          detail.CurrencyID,
			AmountBaseUnits:     detail.AmountBaseUnits,
			StarTimestamp:       starTs,
			AuthorizationSource: detail.AuthorizationSource,
		})
		if txErr != nil {
			var fundsErr *repository.InsufficientFundsError
			if errors.As(txErr, &fundsErr) {
				return assetSettlementResult{
					Failed: true,
					FactNote: fmt.Sprintf(
						"Layer 1 ACID Check Failed (Insufficient Funds): Player tried to spend %d base units (%s), but only holds %d base units. Do NOT complete the purchase or invent coin amounts; write an immersive failure narration (e.g. searching pockets only to come up short) and let present NPCs react naturally.%s",
						fundsErr.Required, fundsErr.CurrencyID, fundsErr.Available, emotionSuffix,
					),
				}
			}
			if errors.Is(txErr, repository.ErrUnauthorizedAssetOp) {
				return assetSettlementResult{
					Deflected: true,
					FactNote:  "Unauthorized wallet transfer blocked by Layer 1 ownership guard; deflect in-world without altering balances.",
				}
			}
			return assetSettlementResult{
				Failed:   true,
				FactNote: "Currency transaction could not be completed; narrate the failed attempt naturally without system error jargon.",
			}
		}
		if detail.AuthorizationSource == repository.AuthSourceStoryCoopGrant && detail.FromOwnerType == domain.OwnerTypeNPC && timelineRepo != nil {
			stVal := domain.StarTimeFromTimestamp(starTs)
			if rc.Scene.StarTime != nil {
				stVal = rc.Scene.StarTime.Normalize()
			}
			_, _ = timelineRepo.ApplyEntityStateTransitionACID(ctx, repository.EntityStateTransitionRequest{
				WorldID:      worldID,
				EntityType:   domain.EntityTypeItem,
				EntityID:     domain.NewULID(),
				TargetStatus: domain.ItemEventTransferred,
				StatePayload: map[string]any{
					"template_code":  "story_currency_grant",
					"canonical_name": "inheritance or travel funds",
					"from_owner":     map[string]any{"owner_type": domain.OwnerTypeNPC, "owner_id": detail.FromOwnerID},
					"to_owner":       map[string]any{"owner_type": domain.OwnerTypeCharacter, "owner_id": speaker.ID},
					"currency_id":    res.CurrencyID,
					"amount":         res.AmountBaseUnits,
				},
				SummaryEN:              "Handed over inheritance or travel funds.",
				SummaryOriginal:        "交出遺產與盤纏。",
				SummaryTranslations:    map[string]string{"en": "Handed over inheritance or travel funds.", "zh-TW": "交出遺產與盤纏。"},
				SourceLocale:           domain.DefaultLocale,
				EffectiveStarTime:      &stVal,
				EffectiveStarTimestamp: starTs,
				CausalCharacterID:      speaker.ID,
			})
		}
		return assetSettlementResult{
			Settled: true,
			FactNote: fmt.Sprintf(
				"Layer 1 ACID Ledger Confirmed: Atomically transferred %d base units (%s) from %s to %s (sender remaining: %d base units)%s. Narrate this settled handover/payment and natural NPC reaction.",
				res.AmountBaseUnits, res.CurrencyID, detail.FromOwnerID, detail.ToOwnerID, res.FromBalanceAfter, emotionSuffix,
			),
		}

	case AssetOpGiveItem, AssetOpDropItem, AssetOpPickUpItem:
		locID := ""
		locName := rc.Scene.Location
		if resolvedLoc != nil {
			locID = resolvedLoc.ID
			locName = resolvedLoc.Name
		}
		if detail.Op == AssetOpDropItem && locID != "" {
			detail.ToOwnerID = locID
		}
		if detail.Op == AssetOpPickUpItem && locID != "" {
			detail.FromOwnerID = locID
		}
		if detail.Op == AssetOpGiveItem && detail.FromOwnerType == domain.OwnerTypeNPC && detail.AuthorizationSource == repository.AuthSourceStoryCoopGrant {
			itemLabel := fallbackStr(detail.ItemQuery, detail.TemplateCode)
			if pack.IsOutOfWorldText(itemLabel) {
				return assetSettlementResult{
					Deflected: true,
					FactNote:  "Player attempted to introduce an out-of-world forbidden item; deflect naturally within the medieval world rules.",
				}
			}
			prov, pErr := eco.FindNPCItemProvenance(ctx, worldID, detail.FromOwnerID, detail.TemplateCode, detail.ItemQuery, starTs)
			if pErr == nil && prov != nil && (prov.WasGivenByNPC || prov.WasConsumedOrLost) {
				givenWhen := pack.FormatStarTimeShort(domain.StarTimeFromTimestamp(prov.GivenAtStarTs))
				return assetSettlementResult{
					Failed: true,
					FactNote: fmt.Sprintf(
						"Layer 1 Item Provenance Guard (Already Given Away): %s no longer possesses %q because it was already handed over/lost at %s (recipient_id=%s). Do NOT duplicate or hand it over again! Let %s respond according to their 6D personality (directness, suspicion, altruism, surface_persona) about whether to explain or withhold who received it.%s",
						detail.FromOwnerID, itemLabel, givenWhen, fallbackStr(prov.RecipientOwnerID, "another traveler"), detail.FromOwnerID, emotionSuffix,
					),
				}
			}
			if pErr == nil && prov == nil {
				// Never existed before with this NPC and passes world guardrails -> mint once at starTs then transfer
				var tplID, tplCode, canonicalName, category string
				canonicalName = itemLabel
				category = fallbackStr(detail.Category, "narrative")
				isTrackable := true
				if detail.TemplateCode != "" {
					if tpl, tErr := eco.GetItemTemplateByCode(ctx, worldID, detail.TemplateCode); tErr == nil && tpl != nil {
						tplID = tpl.ID
						tplCode = tpl.Code
						canonicalName = tpl.CanonicalName
						category = tpl.Category
					}
				}
				mintQty := detail.Quantity
				if mintQty <= 0 {
					mintQty = 1
				}
				var instStats map[string]any
				if detail.BaseValueCopper > 0 || category == "heirloom" {
					instStats = map[string]any{}
					if detail.BaseValueCopper > 0 {
						instStats["base_value_copper"] = detail.BaseValueCopper
					}
					if category == "heirloom" {
						instStats["is_heirloom"] = true
					}
				}
				mintItem := domain.InventoryItem{
					ID:                    domain.NewULID(),
					WorldID:               worldID,
					OwnerType:             domain.OwnerTypeNPC,
					OwnerID:               detail.FromOwnerID,
					TemplateID:            tplID,
					TemplateCode:          tplCode,
					CanonicalName:         canonicalName,
					OriginalName:          itemLabel,
					SourceLocale:          "zh-TW",
					Translations:          map[string]string{"en": canonicalName, "zh-TW": itemLabel},
					Category:              category,
					Quantity:              mintQty,
					ItemStatus:            domain.ItemStatusIntact,
					InstanceStats:         instStats,
					BaseValue:             detail.BaseValueCopper,
					AcquiredStarTimestamp: starTs,
					UpdatedStarTimestamp:  starTs,
					IsTrackable:           isTrackable,
					ConditionScore:        100,
				}
				if upErr := eco.UpsertInventoryItem(ctx, mintItem); upErr != nil {
					return assetSettlementResult{
						Failed:   true,
						FactNote: "Item provenance record could not be initialized; narrate naturally without system error jargon.",
					}
				}
			}
		}

		res, txErr := eco.TransferItemACID(ctx, repository.ItemTransferRequest{
			WorldID:             worldID,
			FromOwnerType:       detail.FromOwnerType,
			FromOwnerID:         detail.FromOwnerID,
			ToOwnerType:         detail.ToOwnerType,
			ToOwnerID:           detail.ToOwnerID,
			TemplateCode:        detail.TemplateCode,
			ItemQuery:           detail.ItemQuery,
			Quantity:            detail.Quantity,
			PlacementState:      detail.PlacementState,
			PlacementNote:       detail.PlacementNote,
			LocationID:          locID,
			LocationName:        locName,
			CausalCharacterID:   speaker.ID,
			StarTimestamp:       starTs,
			AuthorizationSource: detail.AuthorizationSource,
		})
		if txErr != nil {
			var causErr *repository.ItemCausalityError
			if errors.As(txErr, &causErr) {
				return assetSettlementResult{
					Deflected:             true,
					CausalityIntervention: true,
					FactNote: fmt.Sprintf(
						"Layer 1 Causality Intervention (STRICT WORLD RULE BLOCK): Just as the player attempts to claim or alter %q at %s, an established future timeline event (%s) intervenes—for example, a nimble street thief darts out and snatches it away into the shadows before the player's fingers close on it. Narrate this unstoppable in-world event with ZERO system/technical terms.",
						causErr.ItemName, fallbackStr(locName, "this place"), causErr.ConflictStatus,
					),
				}
			}
			var itemErr *repository.InsufficientItemError
			if errors.As(txErr, &itemErr) {
				return assetSettlementResult{
					Failed: true,
					FactNote: fmt.Sprintf(
						"Layer 1 ACID Check Failed (Missing/Insufficient Item): Player does not possess %d x %q (available: %d). Do NOT fabricate the item; generate an immersive failure narration (empty satchel / cannot find item) and let NPCs react naturally.%s",
						itemErr.Required, itemErr.ItemQuery, itemErr.Available, emotionSuffix,
					),
				}
			}
			return assetSettlementResult{
				Failed:   true,
				FactNote: "Item transfer could not be completed; narrate the failed attempt naturally without system error jargon.",
			}
		}

		out := assetSettlementResult{
			Settled: true,
			FactNote: fmt.Sprintf(
				"Layer 1 ACID Ledger Confirmed: %d x %s transferred from %s:%s to %s:%s%s. Narrate the physical handover/placement and natural NPC reaction.",
				res.Quantity, res.Item.CanonicalName, detail.FromOwnerType, detail.FromOwnerID, detail.ToOwnerType, detail.ToOwnerID, emotionSuffix,
			),
		}
		if detail.Op == AssetOpDropItem && resolvedLoc != nil {
			var spawned []domain.NPC
			rcCopy := rc
			stolen, _, thiefNote := MaybeTriggerImmediateDangerousDropTheft(
				ctx, eco, timelineRepo, roomNPCRepo, memRepo, &rcCopy, resolvedLoc, res.Item, starTs, &pack,
				func(n domain.NPC) { spawned = append(spawned, n) },
			)
			if stolen {
				out.SpawnedNPCs = spawned
				if thiefNote != "" {
					out.FactNote = out.FactNote + "\n" + thiefNote
				}
			}
		}
		return out

	case AssetOpUseItem:
		res, txErr := eco.ConsumeOrUseItemACID(ctx, repository.ItemUseRequest{
			WorldID:           worldID,
			OwnerType:         domain.OwnerTypeCharacter,
			OwnerID:           speaker.ID,
			TemplateCode:      detail.TemplateCode,
			ItemQuery:         detail.ItemQuery,
			Quantity:          detail.Quantity,
			Consume:           detail.IsConsume,
			TargetStatus:      detail.TargetStatus,
			CausalCharacterID: speaker.ID,
			StarTimestamp:     starTs,
		})
		if txErr != nil {
			var itemErr *repository.InsufficientItemError
			if errors.As(txErr, &itemErr) {
				return assetSettlementResult{
					Failed: true,
					FactNote: fmt.Sprintf(
						"Layer 1 ACID Check Failed (Missing Item to Use): Player does not possess %q. Do NOT invent the item; narrate reaching into an empty pouch instead.%s",
						itemErr.ItemQuery, emotionSuffix,
					),
				}
			}
			return assetSettlementResult{
				Failed:   true,
				FactNote: "Item usage could not be completed; narrate naturally without system error jargon.",
			}
		}
		return assetSettlementResult{
			Settled: true,
			FactNote: fmt.Sprintf(
				"Layer 1 ACID Ledger Confirmed: Used %s (consumed=%v, remaining=%d, status=%s)%s. Narrate the action naturally.",
				res.Item.CanonicalName, res.Consumed, res.RemainingQuantity, res.Item.ItemStatus, emotionSuffix,
			),
		}
	}

	return assetSettlementResult{}
}

func isExclusiveStoryNPC(npc *domain.NPC) bool {
	if npc == nil {
		return false
	}
	return npc.IsDynamic
}

func isStoryInheritanceOrGiftCurrency(lower string) bool {
	if strings.TrimSpace(lower) == "" {
		return false
	}
	for _, kw := range []string{
		"遺產", "遺贈", "家產", "遺留下", "臨終", "臨別", "盤纏", "旅費", "贈與", "送我", "給了我", "交給我", "留給我",
		"inheritance", "bequeath", "bequeathed", "travel fund", "allowance", "dying", "gift", "dowry", "will", "estate",
	} {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
