package repository

import (
	"context"
	"sort"
	"strings"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *MemoryMessageRepository) seedDefaultMedievalEconomy() {
	r.currencies["orion_standard"] = domain.Currency{
		ID:           "orion_standard",
		WorldID:      domain.DefaultWorldID,
		Code:         "orion_standard",
		Name:         "奧瑞恩標準幣制",
		BaseUnitName: "copper",
		Denominations: []domain.CurrencyDenomination{
			{
				Key: "gold", Label: "金幣", Multiplier: 10000,
				Translations: map[string]string{"en": "Gold", "zh-TW": "金幣", "zh-CN": "金币", "ja": "金貨"},
			},
			{
				Key: "silver", Label: "銀幣", Multiplier: 100,
				Translations: map[string]string{"en": "Silver", "zh-TW": "銀幣", "zh-CN": "银币", "ja": "銀貨"},
			},
			{
				Key: "copper", Label: "銅幣", Multiplier: 1,
				Translations: map[string]string{"en": "Copper", "zh-TW": "銅幣", "zh-CN": "铜币", "ja": "銅貨"},
			},
		},
		ExchangeRateToBase: 1.0,
		IsDefault:          true,
		IsActive:           true,
		Translations: map[string]string{
			"en":    "Orion Standard Coinage",
			"zh-TW": "奧瑞恩標準幣制",
			"zh-CN": "奥瑞恩标准币制",
		},
	}

	templates := []domain.ItemTemplate{
		{
			ID: "tpl_gold_bar", WorldID: domain.DefaultWorldID, Code: "gold_bar", Category: "currency_item",
			CanonicalName: "Gold Bar", RarityTier: 3, IsStackable: true, IsTrackable: true,
			BaseValue: 1000000, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Gold Bar", "zh-TW": "金塊", "zh-CN": "金块", "ja": "金の延べ棒"},
		},
		{
			ID: "tpl_wooden_staff", WorldID: domain.DefaultWorldID, Code: "wooden_staff", Category: "weapon",
			CanonicalName: "Wooden Traveling Staff", RarityTier: 1, IsStackable: false, IsTrackable: true,
			BaseValue: 15, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Wooden Traveling Staff", "zh-TW": "木製旅杖", "zh-CN": "木制旅杖"},
		},
		{
			ID: "tpl_linen_pack", WorldID: domain.DefaultWorldID, Code: "linen_pack", Category: "armor",
			CanonicalName: "Linen Satchel", RarityTier: 1, IsStackable: false, IsTrackable: true,
			BaseValue: 12, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Linen Satchel", "zh-TW": "麻布行囊", "zh-CN": "麻布行囊"},
		},
		{
			ID: "tpl_brass_lantern", WorldID: domain.DefaultWorldID, Code: "brass_lantern", Category: "material",
			CanonicalName: "Windproof Brass Lantern", RarityTier: 1, IsStackable: false, IsTrackable: true,
			BaseValue: 25, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Windproof Brass Lantern", "zh-TW": "防風銅提燈", "zh-CN": "防风铜提灯"},
		},
		{
			ID: "tpl_rusted_hammer", WorldID: domain.DefaultWorldID, Code: "rusted_hammer", Category: "weapon",
			CanonicalName: "Slightly Rusted Iron Hammer", RarityTier: 1, IsStackable: false, IsTrackable: true,
			BaseValue: 18, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Slightly Rusted Iron Hammer", "zh-TW": "略微生鏽的鐵錘", "zh-CN": "略微生锈的铁锤"},
		},
		{
			ID: "tpl_emblem_cloak", WorldID: domain.DefaultWorldID, Code: "emblem_cloak", Category: "armor",
			CanonicalName: "Worn Emblem Cloak", RarityTier: 1, IsStackable: false, IsTrackable: true,
			BaseValue: 30, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Worn Emblem Cloak", "zh-TW": "刻有聖徽的舊斗篷", "zh-CN": "刻有圣徽的旧斗篷"},
		},
		{
			ID: "tpl_herb_pouch", WorldID: domain.DefaultWorldID, Code: "herb_pouch", Category: "material",
			CanonicalName: "Worn Herb Pouch", RarityTier: 1, IsStackable: false, IsTrackable: true,
			BaseValue: 14, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Worn Herb Pouch", "zh-TW": "舊草藥皮囊", "zh-CN": "旧草药皮囊"},
		},
		{
			ID: "tpl_rune_longsword", WorldID: domain.DefaultWorldID, Code: "rune_longsword", Category: "weapon",
			CanonicalName: "Faintly Glowing Rune Longsword", RarityTier: 2, IsStackable: false, IsTrackable: true,
			BaseValue: 5000, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Faintly Glowing Rune Longsword", "zh-TW": "微光符文長劍", "zh-CN": "微光符文长剑"},
		},
		{
			ID: "tpl_hot_stew", WorldID: domain.DefaultWorldID, Code: "hot_stew", Category: "consumable",
			CanonicalName: "Tavern Hot Meal & Stew", RarityTier: 1, IsStackable: true, IsTrackable: false,
			BaseValue: 10, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Tavern Hot Meal & Stew", "zh-TW": "酒館熱湯餐點", "zh-CN": "酒馆热汤餐点"},
		},
		{
			ID: "tpl_tavern_ale", WorldID: domain.DefaultWorldID, Code: "tavern_ale", Category: "consumable",
			CanonicalName: "Mug of Harbor Ale", RarityTier: 1, IsStackable: true, IsTrackable: false,
			BaseValue: 4, ValueCurrencyID: "orion_standard", BaseStats: map[string]any{},
			Translations: map[string]string{"en": "Mug of Harbor Ale", "zh-TW": "港邊麥酒", "zh-CN": "港边麦酒"},
		},
	}
	for _, tpl := range templates {
		r.itemTemplates[tpl.WorldID+"|"+tpl.Code] = tpl
	}

	innKey := walletKey(domain.DefaultWorldID, domain.OwnerTypeNPC, "npc-innkeeper", "orion_standard")
	r.wallets[innKey] = domain.Wallet{
		ID: domain.NewULID(), WorldID: domain.DefaultWorldID,
		OwnerType: domain.OwnerTypeNPC, OwnerID: "npc-innkeeper",
		CurrencyID: "orion_standard", Balance: 5000,
	}
	knightKey := walletKey(domain.DefaultWorldID, domain.OwnerTypeNPC, "npc-knight", "orion_standard")
	r.wallets[knightKey] = domain.Wallet{
		ID: domain.NewULID(), WorldID: domain.DefaultWorldID,
		OwnerType: domain.OwnerTypeNPC, OwnerID: "npc-knight",
		CurrencyID: "orion_standard", Balance: 1200,
	}

	stewID := domain.NewULID()
	r.inventories[stewID] = domain.InventoryItem{
		ID: stewID, WorldID: domain.DefaultWorldID, OwnerType: domain.OwnerTypeNPC, OwnerID: "npc-innkeeper",
		TemplateID: "tpl_hot_stew", TemplateCode: "hot_stew", CanonicalName: "Tavern Hot Meal & Stew",
		OriginalName: "Tavern Hot Meal & Stew", SourceLocale: "en",
		Translations: map[string]string{"en": "Tavern Hot Meal & Stew", "zh-TW": "酒館熱湯餐點"},
		Category: "consumable", RarityTier: 1, IsStackable: true, Quantity: 10, ItemStatus: domain.ItemStatusIntact,
		BaseValue: 10, ConditionScore: 100,
	}
	aleID := domain.NewULID()
	r.inventories[aleID] = domain.InventoryItem{
		ID: aleID, WorldID: domain.DefaultWorldID, OwnerType: domain.OwnerTypeNPC, OwnerID: "npc-innkeeper",
		TemplateID: "tpl_tavern_ale", TemplateCode: "tavern_ale", CanonicalName: "Mug of Harbor Ale",
		OriginalName: "Mug of Harbor Ale", SourceLocale: "en",
		Translations: map[string]string{"en": "Mug of Harbor Ale", "zh-TW": "港邊麥酒"},
		Category: "consumable", RarityTier: 1, IsStackable: true, Quantity: 15, ItemStatus: domain.ItemStatusIntact,
		BaseValue: 4, ConditionScore: 100,
	}
	swordID := domain.NewULID()
	r.inventories[swordID] = domain.InventoryItem{
		ID: swordID, WorldID: domain.DefaultWorldID, OwnerType: domain.OwnerTypeNPC, OwnerID: "npc-knight",
		TemplateID: "tpl_rune_longsword", TemplateCode: "rune_longsword", CanonicalName: "Faintly Glowing Rune Longsword",
		OriginalName: "Faintly Glowing Rune Longsword", SourceLocale: "en",
		Translations: map[string]string{"en": "Faintly Glowing Rune Longsword", "zh-TW": "微光符文長劍"},
		Category: "weapon", RarityTier: 2, IsStackable: false, Quantity: 1, ItemStatus: domain.ItemStatusEquipped,
		BaseValue: 5000, IsTrackable: true, ConditionScore: 100,
	}
}

func walletKey(worldID, ownerType, ownerID, currencyID string) string {
	return worldID + "|" + ownerType + "|" + ownerID + "|" + currencyID
}

func (r *MemoryMessageRepository) UpsertCurrency(_ context.Context, c domain.Currency) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.WorldID == "" {
		c.WorldID = domain.DefaultWorldID
	}
	if c.ID == "" {
		c.ID = c.Code
	}
	r.currencies[c.ID] = c
}

func (r *MemoryMessageRepository) ListCurrencies(_ context.Context, worldID string) ([]domain.Currency, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.Currency
	for _, c := range r.currencies {
		if c.WorldID == worldID && c.IsActive {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDefault != out[j].IsDefault {
			return out[i].IsDefault
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (r *MemoryMessageRepository) GetDefaultCurrency(ctx context.Context, worldID string) (*domain.Currency, error) {
	list, err := r.ListCurrencies(ctx, worldID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	c := list[0]
	return &c, nil
}

func (r *MemoryMessageRepository) ListItemTemplates(_ context.Context, worldID string) ([]domain.ItemTemplate, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.ItemTemplate
	for _, tpl := range r.itemTemplates {
		if tpl.WorldID == worldID {
			out = append(out, tpl)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

func (r *MemoryMessageRepository) GetItemTemplateByCode(_ context.Context, worldID, code string) (*domain.ItemTemplate, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	tpl, ok := r.itemTemplates[worldID+"|"+strings.TrimSpace(code)]
	if !ok {
		return nil, nil
	}
	cp := tpl
	return &cp, nil
}

func (r *MemoryMessageRepository) GetWallet(_ context.Context, worldID, ownerType, ownerID, currencyID string) (*domain.Wallet, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	w, ok := r.wallets[walletKey(worldID, ownerType, ownerID, currencyID)]
	if !ok {
		return nil, nil
	}
	cp := w
	return &cp, nil
}

func (r *MemoryMessageRepository) ListWallets(_ context.Context, worldID, ownerType, ownerID string) ([]domain.Wallet, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.Wallet
	for _, w := range r.wallets {
		if w.WorldID == worldID && w.OwnerType == ownerType && w.OwnerID == ownerID {
			out = append(out, w)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CurrencyID < out[j].CurrencyID })
	return out, nil
}

func (r *MemoryMessageRepository) EnsureWallet(_ context.Context, worldID, ownerType, ownerID, currencyID string, initialBalance int64, starTs int64) (*domain.Wallet, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if currencyID == "" || ownerID == "" {
		return nil, ErrInvalidAssetTransfer
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := walletKey(worldID, ownerType, ownerID, currencyID)
	if existing, ok := r.wallets[key]; ok {
		cp := existing
		return &cp, nil
	}
	if initialBalance < 0 {
		initialBalance = 0
	}
	w := domain.Wallet{
		ID:                   domain.NewULID(),
		WorldID:              worldID,
		OwnerType:            ownerType,
		OwnerID:              ownerID,
		CurrencyID:           currencyID,
		Balance:              initialBalance,
		UpdatedStarTimestamp: starTs,
	}
	r.wallets[key] = w
	cp := w
	return &cp, nil
}

func (r *MemoryMessageRepository) ListInventories(_ context.Context, worldID, ownerType, ownerID string) ([]domain.InventoryItem, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.InventoryItem
	for _, item := range r.inventories {
		if item.WorldID == worldID && item.OwnerType == ownerType && item.OwnerID == ownerID &&
			item.Quantity > 0 && item.TerminatedStarTimestamp == nil {
			out = append(out, item)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].AcquiredStarTimestamp != out[j].AcquiredStarTimestamp {
			return out[i].AcquiredStarTimestamp < out[j].AcquiredStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (r *MemoryMessageRepository) UpsertInventoryItem(_ context.Context, item domain.InventoryItem) error {
	if item.WorldID == "" {
		item.WorldID = domain.DefaultWorldID
	}
	if item.ID == "" {
		item.ID = domain.NewULID()
	}
	if item.ConditionScore == 0 {
		item.ConditionScore = 100
	}
	if item.ItemStatus == "" {
		item.ItemStatus = domain.ItemStatusIntact
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.inventories[item.ID] = item
	return nil
}

func (r *MemoryMessageRepository) TransferCurrencyACID(_ context.Context, req CurrencyTransferRequest) (*CurrencyTransferResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	if req.AmountBaseUnits <= 0 || req.FromOwnerID == "" || req.ToOwnerID == "" || req.CurrencyID == "" {
		return nil, ErrInvalidAssetTransfer
	}
	if req.AuthorizationSource == "" {
		req.AuthorizationSource = AuthSourcePlayerSelf
	}
	if req.AuthorizationSource == AuthSourcePlayerSelf && req.FromOwnerType != domain.OwnerTypeCharacter {
		return nil, ErrUnauthorizedAssetOp
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	cur, ok := r.currencies[req.CurrencyID]
	if !ok || cur.WorldID != req.WorldID || !cur.IsActive {
		return nil, ErrCurrencyNotFound
	}

	fromKey := walletKey(req.WorldID, req.FromOwnerType, req.FromOwnerID, req.CurrencyID)
	toKey := walletKey(req.WorldID, req.ToOwnerType, req.ToOwnerID, req.CurrencyID)
	fromWallet, ok := r.wallets[fromKey]
	if !ok {
		return nil, &InsufficientFundsError{CurrencyID: req.CurrencyID, Required: req.AmountBaseUnits, Available: 0}
	}
	if fromWallet.Balance < req.AmountBaseUnits {
		return nil, &InsufficientFundsError{CurrencyID: req.CurrencyID, Required: req.AmountBaseUnits, Available: fromWallet.Balance}
	}

	toWallet, ok := r.wallets[toKey]
	if !ok {
		toWallet = domain.Wallet{
			ID:         domain.NewULID(),
			WorldID:    req.WorldID,
			OwnerType:  req.ToOwnerType,
			OwnerID:    req.ToOwnerID,
			CurrencyID: req.CurrencyID,
			Balance:    0,
		}
	}

	fromWallet.Balance -= req.AmountBaseUnits
	fromWallet.UpdatedStarTimestamp = req.StarTimestamp
	toWallet.Balance += req.AmountBaseUnits
	toWallet.UpdatedStarTimestamp = req.StarTimestamp

	r.wallets[fromKey] = fromWallet
	r.wallets[toKey] = toWallet

	return &CurrencyTransferResult{
		CurrencyID:       req.CurrencyID,
		AmountBaseUnits:  req.AmountBaseUnits,
		FromBalanceAfter: fromWallet.Balance,
		ToBalanceAfter:   toWallet.Balance,
	}, nil
}

func (r *MemoryMessageRepository) TransferItemACID(_ context.Context, req ItemTransferRequest) (*ItemTransferResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	qty := req.Quantity
	if qty <= 0 {
		qty = 1
	}
	if req.FromOwnerID == "" || req.ToOwnerID == "" {
		return nil, ErrInvalidAssetTransfer
	}
	if req.AuthorizationSource == "" {
		req.AuthorizationSource = AuthSourcePlayerSelf
	}
	if req.AuthorizationSource == AuthSourcePlayerSelf &&
		req.FromOwnerType != domain.OwnerTypeCharacter &&
		req.FromOwnerType != domain.OwnerTypeLocation {
		return nil, ErrUnauthorizedAssetOp
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var matched *domain.InventoryItem
	for id, item := range r.inventories {
		if item.WorldID != req.WorldID || item.OwnerType != req.FromOwnerType || item.OwnerID != req.FromOwnerID {
			continue
		}
		if item.TerminatedStarTimestamp != nil || item.Quantity <= 0 {
			continue
		}
		if inventoryMatchesQuery(item, req.InventoryID, req.TemplateCode, req.ItemQuery) {
			cp := item
			cp.ID = id
			matched = &cp
			break
		}
	}

	if matched == nil {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: 0}
	}
	if matched.Quantity < qty {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: matched.Quantity}
	}

	if matched.IsStackable && matched.Quantity > qty {
		matched.Quantity -= qty
		matched.UpdatedStarTimestamp = req.StarTimestamp
		r.inventories[matched.ID] = *matched

		// Stack into destination if matching template/name exists, else create new row
		for destID, dest := range r.inventories {
			if dest.WorldID == req.WorldID && dest.OwnerType == req.ToOwnerType && dest.OwnerID == req.ToOwnerID &&
				dest.IsStackable && dest.TerminatedStarTimestamp == nil &&
				((matched.TemplateCode != "" && dest.TemplateCode == matched.TemplateCode) ||
					(matched.TemplateCode == "" && strings.EqualFold(dest.CanonicalName, matched.CanonicalName))) &&
				req.ToOwnerType != domain.OwnerTypeLocation {
				dest.Quantity += qty
				dest.UpdatedStarTimestamp = req.StarTimestamp
				r.inventories[destID] = dest
				return &ItemTransferResult{Item: dest, Quantity: qty}, nil
			}
		}

		newItem := *matched
		newItem.ID = domain.NewULID()
		newItem.OwnerType = req.ToOwnerType
		newItem.OwnerID = req.ToOwnerID
		newItem.Quantity = qty
		newItem.AcquiredStarTimestamp = req.StarTimestamp
		newItem.UpdatedStarTimestamp = req.StarTimestamp
		applyTransferPlacement(&newItem, req)
		r.inventories[newItem.ID] = newItem
		return &ItemTransferResult{Item: newItem, Quantity: qty}, nil
	}

	matched.OwnerType = req.ToOwnerType
	matched.OwnerID = req.ToOwnerID
	matched.UpdatedStarTimestamp = req.StarTimestamp
	applyTransferPlacement(matched, req)
	r.inventories[matched.ID] = *matched

	return &ItemTransferResult{Item: *matched, Quantity: qty}, nil
}

func (r *MemoryMessageRepository) ConsumeOrUseItemACID(_ context.Context, req ItemUseRequest) (*ItemUseResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	qty := req.Quantity
	if qty <= 0 {
		qty = 1
	}
	if req.OwnerID == "" {
		return nil, ErrInvalidAssetTransfer
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	var matched *domain.InventoryItem
	for id, item := range r.inventories {
		if item.WorldID != req.WorldID || item.OwnerType != req.OwnerType || item.OwnerID != req.OwnerID {
			continue
		}
		if item.TerminatedStarTimestamp != nil || item.Quantity <= 0 {
			continue
		}
		if inventoryMatchesQuery(item, req.InventoryID, req.TemplateCode, req.ItemQuery) {
			cp := item
			cp.ID = id
			matched = &cp
			break
		}
	}

	if matched == nil {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: 0}
	}
	if matched.Quantity < qty {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: matched.Quantity}
	}

	if req.Consume || matched.Category == "consumable" {
		matched.Quantity -= qty
		matched.UpdatedStarTimestamp = req.StarTimestamp
		if matched.Quantity <= 0 {
			delete(r.inventories, matched.ID)
			return &ItemUseResult{Item: *matched, Consumed: true, RemainingQuantity: 0}, nil
		}
		r.inventories[matched.ID] = *matched
		return &ItemUseResult{Item: *matched, Consumed: true, RemainingQuantity: matched.Quantity}, nil
	}

	if strings.TrimSpace(req.TargetStatus) != "" {
		matched.ItemStatus = strings.TrimSpace(req.TargetStatus)
	}
	matched.UpdatedStarTimestamp = req.StarTimestamp
	r.inventories[matched.ID] = *matched
	return &ItemUseResult{Item: *matched, Consumed: false, RemainingQuantity: matched.Quantity}, nil
}

func inventoryMatchesQuery(item domain.InventoryItem, inventoryID, templateCode, query string) bool {
	if inventoryID != "" && item.ID == inventoryID {
		return true
	}
	if templateCode != "" && strings.EqualFold(item.TemplateCode, templateCode) {
		return true
	}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return false
	}
	if strings.Contains(strings.ToLower(item.CanonicalName), q) ||
		strings.Contains(strings.ToLower(item.OriginalName), q) ||
		(item.TemplateCode != "" && strings.EqualFold(item.TemplateCode, q)) {
		return true
	}
	for _, tr := range item.Translations {
		if strings.Contains(strings.ToLower(tr), q) {
			return true
		}
	}
	return false
}

func applyTransferPlacement(item *domain.InventoryItem, req ItemTransferRequest) {
	if req.ToOwnerType == domain.OwnerTypeLocation {
		state := strings.TrimSpace(req.PlacementState)
		if state == "" {
			state = domain.PlacementOnGround
		}
		item.PlacementState = state
		item.PlacementNote = strings.TrimSpace(req.PlacementNote)
		ts := req.StarTimestamp
		item.DroppedAtStarTimestamp = &ts
		if item.ItemStatus == domain.ItemStatusEquipped {
			item.ItemStatus = domain.ItemStatusIntact
		}
		return
	}
	item.PlacementState = ""
	item.PlacementNote = ""
	item.DroppedAtStarTimestamp = nil
	if item.ItemStatus == domain.ItemStatusEquipped && req.FromOwnerID != req.ToOwnerID {
		item.ItemStatus = domain.ItemStatusIntact
	}
}

func fallbackItemLabel(q, code string) string {
	if strings.TrimSpace(q) != "" {
		return strings.TrimSpace(q)
	}
	return strings.TrimSpace(code)
}
