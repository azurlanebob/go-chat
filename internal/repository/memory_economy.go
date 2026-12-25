package repository

import (
	"context"
	"sort"
	"strings"
	"time"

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

func (r *MemoryMessageRepository) GetInventoryItemByID(_ context.Context, worldID, inventoryID string) (*domain.InventoryItem, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.inventories[inventoryID]
	if !ok || item.WorldID != worldID {
		return nil, nil
	}
	cp := item
	return &cp, nil
}

func (r *MemoryMessageRepository) ListLocationLazyFateCandidates(_ context.Context, worldID, locationID, locationName string) ([]domain.InventoryItem, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	locNPCIDs := make(map[string]bool)
	for _, list := range r.roomNPCs {
		for _, n := range list {
			if (n.WorldID == "" || n.WorldID == worldID) &&
				(isLocationMatch(n.HomeLocation, locationID, locationName, locationName) ||
					isLocationMatch(n.Location, locationID, locationName, locationName)) {
				locNPCIDs[n.ID] = true
			}
		}
	}

	var out []domain.InventoryItem
	for _, item := range r.inventories {
		if item.WorldID != worldID || item.TerminatedStarTimestamp != nil || item.Quantity <= 0 {
			continue
		}
		if item.OwnerType == domain.OwnerTypeLocation && isLocationMatch(item.OwnerID, locationID, locationName, locationName) {
			out = append(out, item)
			continue
		}
		if item.IsTrackable && item.OwnerType == domain.OwnerTypeNPC && item.ItemStatus == domain.ItemEventStolen {
			if locNPCIDs[item.OwnerID] {
				out = append(out, item)
				continue
			}
			// Also match by stolen event location_id in entityStates
			for _, st := range r.entityStates {
				if st.WorldID == worldID && st.EntityType == domain.EntityTypeItem && st.EntityID == item.ID && st.Status == domain.ItemEventStolen {
					locID := payloadString(st.StatePayload, "location_id")
					locNm := payloadString(st.StatePayload, "location_name")
					if isLocationMatch(locID, locationID, locationName, locationName) || isLocationMatch(locNm, locationID, locationName, locationName) {
						out = append(out, item)
						break
					}
				}
			}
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

func (r *MemoryMessageRepository) ListItemEntityStates(_ context.Context, worldID, inventoryID string, maxStarTs int64) ([]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []domain.WorldEntityState
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != domain.EntityTypeItem || st.EntityID != inventoryID {
			continue
		}
		if maxStarTs > 0 && st.EffectiveStarTimestamp > maxStarTs {
			continue
		}
		out = append(out, st)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp < out[j].EffectiveStarTimestamp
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
	_, existed := r.inventories[item.ID]
	r.inventories[item.ID] = item
	if item.IsTrackable && !existed {
		hasState := false
		for _, st := range r.entityStates {
			if st.WorldID == item.WorldID && st.EntityType == domain.EntityTypeItem && st.EntityID == item.ID {
				hasState = true
				break
			}
		}
		if !hasState {
			r.entityStates = append(r.entityStates, buildItemAcquisitionTimelineEntry(item, "", 0, "", ""))
			if item.OwnerType == domain.OwnerTypeLocation {
				ts := item.AcquiredStarTimestamp
				if item.DroppedAtStarTimestamp != nil {
					ts = *item.DroppedAtStarTimestamp
				}
				r.entityStates = append(r.entityStates, buildItemTransferTimelineEntry(item, ItemTransferRequest{
					WorldID:        item.WorldID,
					ToOwnerType:    domain.OwnerTypeLocation,
					ToOwnerID:      item.OwnerID,
					LocationID:     item.OwnerID,
					PlacementState: item.PlacementState,
					PlacementNote:  item.PlacementNote,
					StarTimestamp:  ts,
				}, item.Quantity, domain.EntityStatusIntact))
			}
		}
	}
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
		if item.WorldID != req.WorldID || item.OwnerType != req.FromOwnerType {
			continue
		}
		ownerMatched := item.OwnerID == req.FromOwnerID ||
			(req.FromOwnerType == domain.OwnerTypeLocation && isLocationMatch(item.OwnerID, req.FromOwnerID, req.LocationName, req.LocationName))
		if !ownerMatched {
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

	// Cross-timeline check: if picking up from a location at StarTimestamp T, check if item existed there at <= T
	// even though it moved/terminated at > T, so we trigger ItemCausalityError instead of missing-item narration.
	if matched == nil && req.FromOwnerType == domain.OwnerTypeLocation && req.StarTimestamp > 0 {
		for id, item := range r.inventories {
			if item.WorldID != req.WorldID || !item.IsTrackable {
				continue
			}
			if !inventoryMatchesQuery(item, req.InventoryID, req.TemplateCode, req.ItemQuery) {
				continue
			}
			states := r.listItemStatesLocked(req.WorldID, id)
			if _, vis := resolveLocationObjectAtFromTimeline(item, states, req.FromOwnerID, req.LocationName, req.LocationName, req.StarTimestamp); vis {
				if cErr := checkItemFutureCausality(states, item, domain.ItemEventPickedUp, req.StarTimestamp); cErr != nil {
					return nil, cErr
				}
			}
		}
	}

	if matched == nil {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: 0}
	}
	if matched.Quantity < qty {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: matched.Quantity}
	}

	existingStates := r.listItemStatesLocked(req.WorldID, matched.ID)
	targetEventStatus := strings.TrimSpace(req.EventStatus)
	if targetEventStatus == "" {
		if req.ToOwnerType == domain.OwnerTypeLocation {
			targetEventStatus = domain.ItemEventDropped
		} else if req.FromOwnerType == domain.OwnerTypeLocation && req.ToOwnerType == domain.OwnerTypeCharacter {
			targetEventStatus = domain.ItemEventPickedUp
		} else {
			targetEventStatus = domain.ItemEventTransferred
		}
	}
	if matched.IsTrackable {
		if cErr := checkItemFutureCausality(existingStates, *matched, targetEventStatus, req.StarTimestamp); cErr != nil {
			return nil, cErr
		}
	}
	pastStatus := domain.EntityStatusIntact
	if len(existingStates) > 0 {
		pastStatus = existingStates[len(existingStates)-1].Status
	}

	if matched.IsStackable && matched.Quantity > qty {
		matched.Quantity -= qty
		matched.UpdatedStarTimestamp = req.StarTimestamp
		r.inventories[matched.ID] = *matched

		// For non-trackable stackables, allow merging into destination stack; trackable stacks stay Option A per-batch.
		if !matched.IsTrackable && req.ToOwnerType != domain.OwnerTypeLocation {
			for destID, dest := range r.inventories {
				if dest.WorldID == req.WorldID && dest.OwnerType == req.ToOwnerType && dest.OwnerID == req.ToOwnerID &&
					dest.IsStackable && dest.TerminatedStarTimestamp == nil &&
					((matched.TemplateCode != "" && dest.TemplateCode == matched.TemplateCode) ||
						(matched.TemplateCode == "" && strings.EqualFold(dest.CanonicalName, matched.CanonicalName))) {
					dest.Quantity += qty
					dest.UpdatedStarTimestamp = req.StarTimestamp
					r.inventories[destID] = dest
					return &ItemTransferResult{Item: dest, Quantity: qty}, nil
				}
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
		if newItem.IsTrackable {
			r.entityStates = append(r.entityStates, buildItemSplitOutTimelineEntry(*matched, newItem, req, qty, pastStatus))
			r.entityStates = append(r.entityStates, buildItemAcquisitionTimelineEntry(newItem, matched.ID, qty, req.FromOwnerType, req.FromOwnerID))
			if req.ToOwnerType == domain.OwnerTypeLocation {
				r.entityStates = append(r.entityStates, buildItemTransferTimelineEntry(newItem, req, qty, domain.ItemEventAcquired))
			}
		}
		return &ItemTransferResult{Item: newItem, Quantity: qty}, nil
	}

	matched.OwnerType = req.ToOwnerType
	matched.OwnerID = req.ToOwnerID
	matched.UpdatedStarTimestamp = req.StarTimestamp
	applyTransferPlacement(matched, req)
	r.inventories[matched.ID] = *matched
	if matched.IsTrackable {
		r.entityStates = append(r.entityStates, buildItemTransferTimelineEntry(*matched, req, qty, pastStatus))
	}

	return &ItemTransferResult{Item: *matched, Quantity: qty}, nil
}

func (r *MemoryMessageRepository) listItemStatesLocked(worldID, itemID string) []domain.WorldEntityState {
	var out []domain.WorldEntityState
	for _, st := range r.entityStates {
		if st.WorldID == worldID && st.EntityType == domain.EntityTypeItem && st.EntityID == itemID {
			out = append(out, st)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].EffectiveStarTimestamp != out[j].EffectiveStarTimestamp {
			return out[i].EffectiveStarTimestamp < out[j].EffectiveStarTimestamp
		}
		return out[i].ID < out[j].ID
	})
	return out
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
			ts := req.StarTimestamp
			matched.TerminatedStarTimestamp = &ts
			if matched.IsTrackable {
				r.inventories[matched.ID] = *matched
				r.entityStates = append(r.entityStates, buildItemUseTimelineEntry(*matched, req, true, qty))
			} else {
				delete(r.inventories, matched.ID)
			}
			return &ItemUseResult{Item: *matched, Consumed: true, RemainingQuantity: 0}, nil
		}
		r.inventories[matched.ID] = *matched
		if matched.IsTrackable {
			r.entityStates = append(r.entityStates, buildItemUseTimelineEntry(*matched, req, true, qty))
		}
		return &ItemUseResult{Item: *matched, Consumed: true, RemainingQuantity: matched.Quantity}, nil
	}

	if strings.TrimSpace(req.TargetStatus) != "" {
		matched.ItemStatus = strings.TrimSpace(req.TargetStatus)
	}
	matched.UpdatedStarTimestamp = req.StarTimestamp
	r.inventories[matched.ID] = *matched
	if matched.IsTrackable {
		r.entityStates = append(r.entityStates, buildItemUseTimelineEntry(*matched, req, false, qty))
	}
	return &ItemUseResult{Item: *matched, Consumed: false, RemainingQuantity: matched.Quantity}, nil
}

func (r *MemoryMessageRepository) ApplyItemFateUpdateACID(_ context.Context, req ItemFateUpdateRequest) (*ItemFateUpdateResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	if req.InventoryID == "" {
		return nil, ErrInvalidAssetTransfer
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	item, ok := r.inventories[req.InventoryID]
	if !ok || item.WorldID != req.WorldID {
		return &ItemFateUpdateResult{Applied: false}, nil
	}
	if item.TerminatedStarTimestamp != nil {
		return &ItemFateUpdateResult{Applied: false, Item: item}, nil
	}
	if item.LastEvaluatedStarTimestamp != nil && req.EvaluatedStarTimestamp > 0 && *item.LastEvaluatedStarTimestamp >= req.EvaluatedStarTimestamp {
		return &ItemFateUpdateResult{Applied: false, Item: item}, nil
	}

	existingStates := r.listItemStatesLocked(req.WorldID, item.ID)
	if item.IsTrackable && !req.SkipEntityTimelineWrite && req.EventStatus != "" {
		if cErr := checkItemFutureCausality(existingStates, item, req.EventStatus, req.EvaluatedStarTimestamp); cErr != nil {
			return nil, cErr
		}
	}

	if req.NewOwnerType != "" && req.NewOwnerID != "" {
		item.OwnerType = req.NewOwnerType
		item.OwnerID = req.NewOwnerID
	}
	if req.NewItemStatus != "" {
		item.ItemStatus = req.NewItemStatus
	}
	if req.NewConditionScore > 0 {
		item.ConditionScore = req.NewConditionScore
	}
	if req.ClearPlacement {
		item.PlacementState = ""
		item.PlacementNote = ""
		item.DroppedAtStarTimestamp = nil
	} else {
		if req.NewPlacementState != "" {
			item.PlacementState = req.NewPlacementState
		}
		if req.NewPlacementNote != "" {
			item.PlacementNote = req.NewPlacementNote
		}
	}
	if req.EvaluatedStarTimestamp > 0 {
		evTs := req.EvaluatedStarTimestamp
		item.LastEvaluatedStarTimestamp = &evTs
		item.UpdatedStarTimestamp = evTs
	}
	if req.Terminate {
		termTs := req.TerminatedStarTimestamp
		if termTs <= 0 {
			termTs = req.EvaluatedStarTimestamp
		}
		item.TerminatedStarTimestamp = &termTs
		if !item.IsTrackable {
			item.Quantity = 0
		}
	}
	r.inventories[item.ID] = item

	var appended *domain.WorldEntityState
	if item.IsTrackable && !req.SkipEntityTimelineWrite && req.EventStatus != "" {
		st := domain.WorldEntityState{
			ID:                     domain.NewULID(),
			WorldID:                req.WorldID,
			EntityType:             domain.EntityTypeItem,
			EntityID:               item.ID,
			Status:                 req.EventStatus,
			PrerequisiteStatus:     req.PrerequisiteStatus,
			StatePayload:           req.StatePayload,
			SummaryEN:              strings.TrimSpace(req.SummaryEN),
			SummaryOriginal:        strings.TrimSpace(req.SummaryOriginal),
			SummaryTranslations:    req.SummaryTranslations,
			SourceLocale:           fallbackStrRepo(req.SourceLocale, domain.DefaultLocale),
			EffectiveStarTime:      resolveStarTimePtr(req.EvaluatedStarTimestamp),
			EffectiveStarTimestamp: req.EvaluatedStarTimestamp,
			CausalCharacterID:      req.CausalCharacterID,
			SourceMessageID:        req.SourceMessageID,
			CreatedAt:              time.Now().UTC().Format(time.RFC3339),
		}
		r.entityStates = append(r.entityStates, st)
		appended = &st
	}

	return &ItemFateUpdateResult{
		Applied: true,
		Item:    item,
		State:   appended,
	}, nil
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
		item.LastEvaluatedStarTimestamp = &ts
		if item.ItemStatus == domain.ItemStatusEquipped {
			item.ItemStatus = domain.ItemStatusIntact
		}
		return
	}
	item.PlacementState = ""
	item.PlacementNote = ""
	item.DroppedAtStarTimestamp = nil
	if req.StarTimestamp > 0 {
		ts := req.StarTimestamp
		item.LastEvaluatedStarTimestamp = &ts
	}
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

func (r *MemoryMessageRepository) FindNPCItemProvenance(_ context.Context, worldID, npcID, templateCode, itemQuery string, asOfStarTs int64) (*ItemProvenanceRecord, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if npcID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, item := range r.inventories {
		if item.WorldID != worldID || item.OwnerType != domain.OwnerTypeNPC || item.OwnerID != npcID {
			continue
		}
		if item.TerminatedStarTimestamp != nil || item.Quantity <= 0 {
			continue
		}
		if inventoryMatchesQuery(item, "", templateCode, itemQuery) {
			return &ItemProvenanceRecord{
				InventoryID:      item.ID,
				CanonicalName:    item.CanonicalName,
				OriginalName:     item.OriginalName,
				TemplateCode:     item.TemplateCode,
				CurrentOwnerType: item.OwnerType,
				CurrentOwnerID:   item.OwnerID,
			}, nil
		}
	}

	var best *ItemProvenanceRecord
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != domain.EntityTypeItem {
			continue
		}
		if asOfStarTs > 0 && st.EffectiveStarTimestamp > asOfStarTs {
			continue
		}
		fromType, fromID := extractOwnerRefFromPayload(st.StatePayload, "from_owner")
		toType, toID := extractOwnerRefFromPayload(st.StatePayload, "to_owner")
		inv, hasInv := r.inventories[st.EntityID]
		matched := false
		if hasInv {
			matched = inventoryMatchesQuery(inv, "", templateCode, itemQuery)
		} else {
			cand := domain.InventoryItem{
				ID:            st.EntityID,
				TemplateCode:  payloadString(st.StatePayload, "template_code"),
				CanonicalName: payloadString(st.StatePayload, "canonical_name"),
			}
			matched = inventoryMatchesQuery(cand, "", templateCode, itemQuery)
		}
		if !matched {
			continue
		}

		isFromNPC := fromType == domain.OwnerTypeNPC && fromID == npcID
		isLostOrConsumedByNPC := (toType == domain.OwnerTypeNPC && toID == npcID &&
			(st.Status == domain.ItemEventConsumed || st.Status == domain.ItemEventMelted || st.Status == domain.ItemStatusDestroyed))
		if !isFromNPC && !isLostOrConsumedByNPC {
			continue
		}
		rec := ItemProvenanceRecord{
			InventoryID:        st.EntityID,
			CanonicalName:      payloadString(st.StatePayload, "canonical_name"),
			TemplateCode:       payloadString(st.StatePayload, "template_code"),
			GivenAtStarTs:      st.EffectiveStarTimestamp,
			RecipientOwnerType: toType,
			RecipientOwnerID:   toID,
			WasGivenByNPC:      isFromNPC && (st.Status == domain.ItemEventTransferred || st.Status == domain.ItemEventSplitOut || st.Status == domain.ItemEventDropped || st.Status == domain.ItemEventPlaced),
			WasConsumedOrLost:  isLostOrConsumedByNPC || st.Status == domain.ItemEventConsumed || st.Status == domain.ItemEventMelted || st.Status == domain.ItemStatusDestroyed,
		}
		if hasInv {
			rec.CanonicalName = inv.CanonicalName
			rec.OriginalName = inv.OriginalName
			rec.TemplateCode = inv.TemplateCode
			rec.CurrentOwnerType = inv.OwnerType
			rec.CurrentOwnerID = inv.OwnerID
		}
		if best == nil || rec.GivenAtStarTs >= best.GivenAtStarTs {
			cp := rec
			best = &cp
		}
	}
	return best, nil
}

func (r *MemoryMessageRepository) ListNPCGivenItemProvenance(_ context.Context, worldID, npcID string, asOfStarTs int64) ([]ItemProvenanceRecord, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if npcID == "" {
		return nil, nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	byInv := make(map[string]ItemProvenanceRecord)
	for _, st := range r.entityStates {
		if st.WorldID != worldID || st.EntityType != domain.EntityTypeItem {
			continue
		}
		if asOfStarTs > 0 && st.EffectiveStarTimestamp > asOfStarTs {
			continue
		}
		fromType, fromID := extractOwnerRefFromPayload(st.StatePayload, "from_owner")
		if fromType != domain.OwnerTypeNPC || fromID != npcID {
			continue
		}
		if st.Status != domain.ItemEventTransferred && st.Status != domain.ItemEventSplitOut {
			continue
		}
		toType, toID := extractOwnerRefFromPayload(st.StatePayload, "to_owner")
		rec := ItemProvenanceRecord{
			InventoryID:        st.EntityID,
			CanonicalName:      payloadString(st.StatePayload, "canonical_name"),
			TemplateCode:       payloadString(st.StatePayload, "template_code"),
			GivenAtStarTs:      st.EffectiveStarTimestamp,
			RecipientOwnerType: toType,
			RecipientOwnerID:   toID,
			WasGivenByNPC:      true,
		}
		if inv, ok := r.inventories[st.EntityID]; ok {
			rec.CanonicalName = inv.CanonicalName
			rec.OriginalName = inv.OriginalName
			rec.TemplateCode = inv.TemplateCode
			rec.CurrentOwnerType = inv.OwnerType
			rec.CurrentOwnerID = inv.OwnerID
		}
		if prev, exists := byInv[st.EntityID]; !exists || rec.GivenAtStarTs > prev.GivenAtStarTs {
			byInv[st.EntityID] = rec
		}
	}
	out := make([]ItemProvenanceRecord, 0, len(byInv))
	for _, rec := range byInv {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].GivenAtStarTs != out[j].GivenAtStarTs {
			return out[i].GivenAtStarTs > out[j].GivenAtStarTs
		}
		return out[i].InventoryID > out[j].InventoryID
	})
	if len(out) > 8 {
		out = out[:8]
	}
	return out, nil
}

func extractOwnerRefFromPayload(payload map[string]any, key string) (string, string) {
	if payload == nil {
		return "", ""
	}
	raw, ok := payload[key]
	if !ok || raw == nil {
		return "", ""
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return "", ""
	}
	ot, _ := m["owner_type"].(string)
	oid, _ := m["owner_id"].(string)
	return strings.TrimSpace(ot), strings.TrimSpace(oid)
}
