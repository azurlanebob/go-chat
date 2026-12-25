package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

func (r *TiDBMessageRepository) ListCurrencies(ctx context.Context, worldID string) ([]domain.Currency, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, code, name, base_unit_name, denominations, exchange_rate_to_base, is_default, is_active, translations
		FROM currencies
		WHERE world_id = ? AND is_active = 1
		ORDER BY is_default DESC, id ASC
	`, worldID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Currency
	for rows.Next() {
		var (
			c          domain.Currency
			denomsRaw  []byte
			transRaw   []byte
		)
		if err := rows.Scan(
			&c.ID, &c.WorldID, &c.Code, &c.Name, &c.BaseUnitName,
			&denomsRaw, &c.ExchangeRateToBase, &c.IsDefault, &c.IsActive, &transRaw,
		); err != nil {
			return nil, err
		}
		if len(denomsRaw) > 0 {
			_ = json.Unmarshal(denomsRaw, &c.Denominations)
		}
		if len(transRaw) > 0 {
			_ = json.Unmarshal(transRaw, &c.Translations)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) GetDefaultCurrency(ctx context.Context, worldID string) (*domain.Currency, error) {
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

func (r *TiDBMessageRepository) ListItemTemplates(ctx context.Context, worldID string) ([]domain.ItemTemplate, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, code, category, canonical_name, translations, COALESCE(description, ''),
		       rarity_tier, is_stackable, is_trackable, base_value, COALESCE(value_currency_id, ''), base_stats
		FROM item_templates
		WHERE world_id = ?
		ORDER BY code ASC
	`, worldID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.ItemTemplate
	for rows.Next() {
		tpl, err := scanItemTemplateRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tpl)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) GetItemTemplateByCode(ctx context.Context, worldID, code string) (*domain.ItemTemplate, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, code, category, canonical_name, translations, COALESCE(description, ''),
		       rarity_tier, is_stackable, is_trackable, base_value, COALESCE(value_currency_id, ''), base_stats
		FROM item_templates
		WHERE world_id = ? AND code = ?
		LIMIT 1
	`, worldID, strings.TrimSpace(code))

	tpl, err := scanItemTemplateRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &tpl, nil
}

func scanItemTemplateRow(scanner interface{ Scan(dest ...any) error }) (domain.ItemTemplate, error) {
	var (
		tpl      domain.ItemTemplate
		transRaw []byte
		statsRaw []byte
	)
	if err := scanner.Scan(
		&tpl.ID, &tpl.WorldID, &tpl.Code, &tpl.Category, &tpl.CanonicalName, &transRaw,
		&tpl.Description, &tpl.RarityTier, &tpl.IsStackable, &tpl.IsTrackable,
		&tpl.BaseValue, &tpl.ValueCurrencyID, &statsRaw,
	); err != nil {
		return domain.ItemTemplate{}, err
	}
	if len(transRaw) > 0 {
		_ = json.Unmarshal(transRaw, &tpl.Translations)
	}
	if len(statsRaw) > 0 {
		_ = json.Unmarshal(statsRaw, &tpl.BaseStats)
	}
	return tpl, nil
}

func (r *TiDBMessageRepository) GetWallet(ctx context.Context, worldID, ownerType, ownerID, currencyID string) (*domain.Wallet, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var w domain.Wallet
	err := r.db.QueryRowContext(ctx, `
		SELECT id, world_id, owner_type, owner_id, currency_id, balance, updated_star_timestamp
		FROM wallets
		WHERE world_id = ? AND owner_type = ? AND owner_id = ? AND currency_id = ?
		LIMIT 1
	`, worldID, ownerType, ownerID, currencyID).Scan(
		&w.ID, &w.WorldID, &w.OwnerType, &w.OwnerID, &w.CurrencyID, &w.Balance, &w.UpdatedStarTimestamp,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &w, nil
}

func (r *TiDBMessageRepository) ListWallets(ctx context.Context, worldID, ownerType, ownerID string) ([]domain.Wallet, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT id, world_id, owner_type, owner_id, currency_id, balance, updated_star_timestamp
		FROM wallets
		WHERE world_id = ? AND owner_type = ? AND owner_id = ?
		ORDER BY currency_id ASC
	`, worldID, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.Wallet
	for rows.Next() {
		var w domain.Wallet
		if err := rows.Scan(&w.ID, &w.WorldID, &w.OwnerType, &w.OwnerID, &w.CurrencyID, &w.Balance, &w.UpdatedStarTimestamp); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) EnsureWallet(ctx context.Context, worldID, ownerType, ownerID, currencyID string, initialBalance int64, starTs int64) (*domain.Wallet, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if currencyID == "" || ownerID == "" {
		return nil, ErrInvalidAssetTransfer
	}
	if initialBalance < 0 {
		initialBalance = 0
	}
	now := time.Now().UTC()
	_, err := r.db.ExecContext(ctx, `
		INSERT IGNORE INTO wallets (id, world_id, owner_type, owner_id, currency_id, balance, updated_star_timestamp, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, domain.NewULID(), worldID, ownerType, ownerID, currencyID, initialBalance, starTs, now, now)
	if err != nil {
		return nil, err
	}
	return r.GetWallet(ctx, worldID, ownerType, ownerID, currencyID)
}

func (r *TiDBMessageRepository) ListInventories(ctx context.Context, worldID, ownerType, ownerID string) ([]domain.InventoryItem, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ? AND i.owner_type = ? AND i.owner_id = ?
		  AND i.terminated_star_timestamp IS NULL AND i.quantity > 0
		ORDER BY i.acquired_star_timestamp ASC, i.id ASC
	`, worldID, ownerType, ownerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.InventoryItem
	for rows.Next() {
		item, err := scanInventoryRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func scanInventoryRow(scanner interface{ Scan(dest ...any) error }) (domain.InventoryItem, error) {
	var (
		item       domain.InventoryItem
		itemTrRaw  []byte
		tplTrRaw   []byte
		instRaw    []byte
		baseRaw    []byte
		droppedAt  sql.NullInt64
		evalAt     sql.NullInt64
		termAt     sql.NullInt64
	)
	if err := scanner.Scan(
		&item.ID, &item.WorldID, &item.OwnerType, &item.OwnerID, &item.TemplateID,
		&item.TemplateCode, &item.CanonicalName, &item.OriginalName, &item.SourceLocale,
		&itemTrRaw, &tplTrRaw, &item.Category, &item.RarityTier,
		&item.IsStackable, &item.Quantity, &item.ItemStatus, &instRaw, &baseRaw,
		&item.BaseValue, &item.AcquiredStarTimestamp, &item.UpdatedStarTimestamp,
		&item.IsTrackable, &item.ConditionScore, &item.PlacementState, &item.PlacementNote,
		&droppedAt, &evalAt, &termAt,
	); err != nil {
		return domain.InventoryItem{}, err
	}
	mergedTr := make(map[string]string)
	if len(tplTrRaw) > 0 {
		_ = json.Unmarshal(tplTrRaw, &mergedTr)
	}
	if len(itemTrRaw) > 0 {
		var itemTr map[string]string
		if err := json.Unmarshal(itemTrRaw, &itemTr); err == nil {
			for k, v := range itemTr {
				mergedTr[k] = v
			}
		}
	}
	item.Translations = mergedTr
	if len(instRaw) > 0 {
		_ = json.Unmarshal(instRaw, &item.InstanceStats)
	}
	if len(baseRaw) > 0 {
		_ = json.Unmarshal(baseRaw, &item.BaseStats)
	}
	if item.AcquiredStarTimestamp > 0 {
		st := domain.StarTimeFromTimestamp(item.AcquiredStarTimestamp)
		item.AcquiredStarTime = &st
	}
	if droppedAt.Valid {
		v := droppedAt.Int64
		item.DroppedAtStarTimestamp = &v
	}
	if evalAt.Valid {
		v := evalAt.Int64
		item.LastEvaluatedStarTimestamp = &v
	}
	if termAt.Valid {
		v := termAt.Int64
		item.TerminatedStarTimestamp = &v
	}
	return item, nil
}

func (r *TiDBMessageRepository) GetInventoryItemByID(ctx context.Context, worldID, inventoryID string) (*domain.InventoryItem, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	row := r.db.QueryRowContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ? AND i.id = ?
		LIMIT 1
	`, worldID, inventoryID)
	item, err := scanInventoryRow(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *TiDBMessageRepository) ListLocationLazyFateCandidates(ctx context.Context, worldID, locationID, locationName string) ([]domain.InventoryItem, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	locName := fallbackStrRepo(locationName, locationID)
	rows, err := r.db.QueryContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ? AND i.terminated_star_timestamp IS NULL AND i.quantity > 0
		  AND (
		    (i.owner_type = ? AND (i.owner_id = ? OR i.owner_id = ?))
		    OR (i.is_trackable = 1 AND i.owner_type = ? AND i.item_status = ?)
		  )
		ORDER BY i.acquired_star_timestamp ASC, i.id ASC
	`, worldID, domain.OwnerTypeLocation, locationID, locName, domain.OwnerTypeNPC, domain.ItemEventStolen)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.InventoryItem
	for rows.Next() {
		item, scanErr := scanInventoryRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if item.OwnerType == domain.OwnerTypeLocation {
			out = append(out, item)
			continue
		}
		// Match stolen NPC item only if stolen at this location or thief lives here
		states, stErr := r.ListItemEntityStates(ctx, worldID, item.ID, 0)
		if stErr == nil {
			matchedLoc := false
			for _, st := range states {
				if st.Status == domain.ItemEventStolen {
					locID := payloadString(st.StatePayload, "location_id")
					locNm := payloadString(st.StatePayload, "location_name")
					if isLocationMatch(locID, locationID, locName, locName) || isLocationMatch(locNm, locationID, locName, locName) {
						matchedLoc = true
						break
					}
				}
			}
			if matchedLoc {
				out = append(out, item)
			}
		}
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) ListItemEntityStates(ctx context.Context, worldID, inventoryID string, maxStarTs int64) ([]domain.WorldEntityState, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	var (
		rows *sql.Rows
		err  error
	)
	if maxStarTs > 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND entity_id = ? AND effective_star_timestamp <= ?
			ORDER BY effective_star_timestamp ASC, id ASC
		`, worldID, domain.EntityTypeItem, inventoryID, maxStarTs)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND entity_id = ?
			ORDER BY effective_star_timestamp ASC, id ASC
		`, worldID, domain.EntityTypeItem, inventoryID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []domain.WorldEntityState
	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func insertEntityStateTx(ctx context.Context, tx *sql.Tx, st domain.WorldEntityState) error {
	if st.ID == "" {
		st.ID = domain.NewULID()
	}
	if st.WorldID == "" {
		st.WorldID = domain.DefaultWorldID
	}
	payloadJSON, _ := json.Marshal(st.StatePayload)
	sumTransJSON, _ := json.Marshal(st.SummaryTranslations)
	stJSON, _ := json.Marshal(st.EffectiveStarTime)
	now := time.Now().UTC()
	_, err := tx.ExecContext(ctx, `
		INSERT INTO world_entity_states (
			id, world_id, entity_type, entity_id, status, prerequisite_status,
			state_payload, summary_en, summary_original, summary_translations,
			source_locale, is_major_event, effective_star_time, effective_star_timestamp,
			causal_character_id, source_message_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, st.ID, st.WorldID, st.EntityType, st.EntityID, st.Status, nullableStr(st.PrerequisiteStatus),
		nullableBytes(payloadJSON), nullableStr(strings.TrimSpace(st.SummaryEN)),
		nullableStr(strings.TrimSpace(st.SummaryOriginal)), nullableBytes(sumTransJSON),
		fallbackStrRepo(st.SourceLocale, domain.DefaultLocale), st.IsMajorEvent, nullableBytes(stJSON),
		st.EffectiveStarTimestamp, nullableStr(st.CausalCharacterID), nullableStr(st.SourceMessageID), now)
	return err
}

func listItemStatesForUpdateTx(ctx context.Context, tx *sql.Tx, worldID, inventoryID string) ([]domain.WorldEntityState, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
		       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
		       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
		       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
		FROM world_entity_states
		WHERE world_id = ? AND entity_type = ? AND entity_id = ?
		ORDER BY effective_star_timestamp ASC, id ASC
		FOR UPDATE
	`, worldID, domain.EntityTypeItem, inventoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.WorldEntityState
	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (r *TiDBMessageRepository) UpsertInventoryItem(ctx context.Context, item domain.InventoryItem) error {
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
	trJSON, _ := json.Marshal(item.Translations)
	instJSON, _ := json.Marshal(item.InstanceStats)
	if len(instJSON) == 0 {
		instJSON = []byte("{}")
	}
	now := time.Now().UTC()

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO inventories (
			id, world_id, owner_type, owner_id, template_id, custom_name, original_name, source_locale,
			translations, category, quantity, item_status, instance_stats, acquired_star_timestamp, updated_star_timestamp,
			is_trackable, condition_score, placement_state, placement_note, dropped_at_star_timestamp,
			last_evaluated_star_timestamp, terminated_star_timestamp, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			owner_type = VALUES(owner_type),
			owner_id = VALUES(owner_id),
			quantity = VALUES(quantity),
			item_status = VALUES(item_status),
			updated_star_timestamp = VALUES(updated_star_timestamp),
			placement_state = VALUES(placement_state),
			placement_note = VALUES(placement_note),
			dropped_at_star_timestamp = VALUES(dropped_at_star_timestamp),
			last_evaluated_star_timestamp = VALUES(last_evaluated_star_timestamp),
			updated_at = VALUES(updated_at)
	`, item.ID, item.WorldID, item.OwnerType, item.OwnerID, nullableStr(item.TemplateID),
		nullableStr(item.CanonicalName), nullableStr(item.OriginalName), fallbackStrRepo(item.SourceLocale, domain.DefaultLocale),
		nullableBytes(trJSON), fallbackStrRepo(item.Category, "narrative"), item.Quantity, item.ItemStatus, instJSON,
		item.AcquiredStarTimestamp, item.UpdatedStarTimestamp, item.IsTrackable, item.ConditionScore,
		nullableStr(item.PlacementState), nullableStr(item.PlacementNote),
		item.DroppedAtStarTimestamp, item.LastEvaluatedStarTimestamp, item.TerminatedStarTimestamp, now, now); err != nil {
		return err
	}

	if item.IsTrackable {
		var existingCount int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM world_entity_states WHERE world_id = ? AND entity_type = ? AND entity_id = ?
		`, item.WorldID, domain.EntityTypeItem, item.ID).Scan(&existingCount); err != nil {
			return err
		}
		if existingCount == 0 {
			if err := insertEntityStateTx(ctx, tx, buildItemAcquisitionTimelineEntry(item, "", 0, "", "")); err != nil {
				return err
			}
			if item.OwnerType == domain.OwnerTypeLocation {
				ts := item.AcquiredStarTimestamp
				if item.DroppedAtStarTimestamp != nil {
					ts = *item.DroppedAtStarTimestamp
				}
				if err := insertEntityStateTx(ctx, tx, buildItemTransferTimelineEntry(item, ItemTransferRequest{
					WorldID:        item.WorldID,
					ToOwnerType:    domain.OwnerTypeLocation,
					ToOwnerID:      item.OwnerID,
					LocationID:     item.OwnerID,
					PlacementState: item.PlacementState,
					PlacementNote:  item.PlacementNote,
					StarTimestamp:  ts,
				}, item.Quantity, domain.EntityStatusIntact)); err != nil {
					return err
				}
			}
		}
	}

	return tx.Commit()
}

func (r *TiDBMessageRepository) TransferCurrencyACID(ctx context.Context, req CurrencyTransferRequest) (*CurrencyTransferResult, error) {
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

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var currencyExists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM currencies WHERE id = ? AND world_id = ? AND is_active = 1`, req.CurrencyID, req.WorldID).Scan(&currencyExists); err != nil {
		return nil, err
	}
	if currencyExists == 0 {
		return nil, ErrCurrencyNotFound
	}

	type walletLockTarget struct {
		ownerType string
		ownerID   string
		key       string
	}
	targets := []walletLockTarget{
		{ownerType: req.FromOwnerType, ownerID: req.FromOwnerID, key: walletKey(req.WorldID, req.FromOwnerType, req.FromOwnerID, req.CurrencyID)},
	}
	toKey := walletKey(req.WorldID, req.ToOwnerType, req.ToOwnerID, req.CurrencyID)
	if toKey != targets[0].key {
		targets = append(targets, walletLockTarget{ownerType: req.ToOwnerType, ownerID: req.ToOwnerID, key: toKey})
	}
	// Deterministic lexicographical lock order to prevent deadlocks
	sort.Slice(targets, func(i, j int) bool { return targets[i].key < targets[j].key })

	locked := make(map[string]struct {
		id      string
		balance int64
	}, len(targets))

	now := time.Now().UTC()
	for _, t := range targets {
		var (
			wid string
			bal int64
		)
		err := tx.QueryRowContext(ctx, `
			SELECT id, balance FROM wallets
			WHERE world_id = ? AND owner_type = ? AND owner_id = ? AND currency_id = ?
			FOR UPDATE
		`, req.WorldID, t.ownerType, t.ownerID, req.CurrencyID).Scan(&wid, &bal)
		if err == sql.ErrNoRows {
			if t.ownerType == req.FromOwnerType && t.ownerID == req.FromOwnerID {
				return nil, &InsufficientFundsError{CurrencyID: req.CurrencyID, Required: req.AmountBaseUnits, Available: 0}
			}
			wid = domain.NewULID()
			if _, insErr := tx.ExecContext(ctx, `
				INSERT INTO wallets (id, world_id, owner_type, owner_id, currency_id, balance, updated_star_timestamp, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, 0, ?, ?, ?)
			`, wid, req.WorldID, t.ownerType, t.ownerID, req.CurrencyID, req.StarTimestamp, now, now); insErr != nil {
				return nil, insErr
			}
			bal = 0
		} else if err != nil {
			return nil, err
		}
		locked[t.key] = struct {
			id      string
			balance int64
		}{id: wid, balance: bal}
	}

	fromInfo := locked[walletKey(req.WorldID, req.FromOwnerType, req.FromOwnerID, req.CurrencyID)]
	if fromInfo.balance < req.AmountBaseUnits {
		return nil, &InsufficientFundsError{
			CurrencyID: req.CurrencyID,
			Required:   req.AmountBaseUnits,
			Available:  fromInfo.balance,
		}
	}

	toInfo := locked[toKey]
	fromAfter := fromInfo.balance - req.AmountBaseUnits
	toAfter := toInfo.balance + req.AmountBaseUnits
	if toKey == walletKey(req.WorldID, req.FromOwnerType, req.FromOwnerID, req.CurrencyID) {
		fromAfter = fromInfo.balance
		toAfter = fromInfo.balance
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE wallets SET balance = ?, updated_star_timestamp = ?, updated_at = ? WHERE id = ?
	`, fromAfter, req.StarTimestamp, now, fromInfo.id); err != nil {
		return nil, err
	}
	if toInfo.id != fromInfo.id {
		if _, err := tx.ExecContext(ctx, `
			UPDATE wallets SET balance = ?, updated_star_timestamp = ?, updated_at = ? WHERE id = ?
		`, toAfter, req.StarTimestamp, now, toInfo.id); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &CurrencyTransferResult{
		CurrencyID:       req.CurrencyID,
		AmountBaseUnits:  req.AmountBaseUnits,
		FromBalanceAfter: fromAfter,
		ToBalanceAfter:   toAfter,
	}, nil
}

func (r *TiDBMessageRepository) TransferItemACID(ctx context.Context, req ItemTransferRequest) (*ItemTransferResult, error) {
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

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	locAlt := fallbackStrRepo(req.LocationName, req.FromOwnerID)
	rows, err := tx.QueryContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ? AND i.owner_type = ? AND (i.owner_id = ? OR (? = 'location' AND i.owner_id = ?))
		  AND i.terminated_star_timestamp IS NULL AND i.quantity > 0
		ORDER BY i.id ASC
		FOR UPDATE
	`, req.WorldID, req.FromOwnerType, req.FromOwnerID, req.FromOwnerType, locAlt)
	if err != nil {
		return nil, err
	}

	var matched *domain.InventoryItem
	for rows.Next() {
		item, scanErr := scanInventoryRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if matched == nil && inventoryMatchesQuery(item, req.InventoryID, req.TemplateCode, req.ItemQuery) {
			cp := item
			matched = &cp
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	// Cross-timeline check: if picking up from a location at StarTimestamp T, inspect trackable items
	// that moved/terminated after T to surface ItemCausalityError instead of missing-item narration.
	if matched == nil && req.FromOwnerType == domain.OwnerTypeLocation && req.StarTimestamp > 0 {
		candRows, cErr := tx.QueryContext(ctx, `
			SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
			       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
			       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
			       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
			       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
			       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
			       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
			       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
			FROM inventories i
			LEFT JOIN item_templates t ON t.id = i.template_id
			WHERE i.world_id = ? AND i.is_trackable = 1
			ORDER BY i.id ASC
		`, req.WorldID)
		if cErr == nil {
			var candidates []domain.InventoryItem
			for candRows.Next() {
				if it, sErr := scanInventoryRow(candRows); sErr == nil && inventoryMatchesQuery(it, req.InventoryID, req.TemplateCode, req.ItemQuery) {
					candidates = append(candidates, it)
				}
			}
			_ = candRows.Close()
			for _, cand := range candidates {
				states, sErr := listItemStatesForUpdateTx(ctx, tx, req.WorldID, cand.ID)
				if sErr == nil {
					if _, vis := resolveLocationObjectAtFromTimeline(cand, states, req.FromOwnerID, req.LocationName, req.LocationName, req.StarTimestamp); vis {
						if causErr := checkItemFutureCausality(states, cand, domain.ItemEventPickedUp, req.StarTimestamp); causErr != nil {
							return nil, causErr
						}
					}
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

	var existingStates []domain.WorldEntityState
	pastStatus := domain.EntityStatusIntact
	if matched.IsTrackable {
		existingStates, err = listItemStatesForUpdateTx(ctx, tx, req.WorldID, matched.ID)
		if err != nil {
			return nil, err
		}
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
		if causErr := checkItemFutureCausality(existingStates, *matched, targetEventStatus, req.StarTimestamp); causErr != nil {
			return nil, causErr
		}
		if len(existingStates) > 0 {
			pastStatus = existingStates[len(existingStates)-1].Status
		}
	}

	now := time.Now().UTC()
	var resultItem domain.InventoryItem

	if matched.IsStackable && matched.Quantity > qty {
		matched.Quantity -= qty
		matched.UpdatedStarTimestamp = req.StarTimestamp
		if _, err := tx.ExecContext(ctx, `
			UPDATE inventories SET quantity = ?, updated_star_timestamp = ?, updated_at = ? WHERE id = ?
		`, matched.Quantity, req.StarTimestamp, now, matched.ID); err != nil {
			return nil, err
		}
		newItem := *matched
		newItem.ID = domain.NewULID()
		newItem.OwnerType = req.ToOwnerType
		newItem.OwnerID = req.ToOwnerID
		newItem.Quantity = qty
		newItem.AcquiredStarTimestamp = req.StarTimestamp
		newItem.UpdatedStarTimestamp = req.StarTimestamp
		applyTransferPlacement(&newItem, req)
		trJSON, _ := json.Marshal(newItem.Translations)
		instJSON, _ := json.Marshal(newItem.InstanceStats)
		if len(instJSON) == 0 {
			instJSON = []byte("{}")
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO inventories (
				id, world_id, owner_type, owner_id, template_id, custom_name, original_name, source_locale,
				translations, category, quantity, item_status, instance_stats, acquired_star_timestamp, updated_star_timestamp,
				is_trackable, condition_score, placement_state, placement_note, dropped_at_star_timestamp,
				last_evaluated_star_timestamp, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, newItem.ID, newItem.WorldID, newItem.OwnerType, newItem.OwnerID, nullableStr(newItem.TemplateID),
			nullableStr(newItem.CanonicalName), nullableStr(newItem.OriginalName), fallbackStrRepo(newItem.SourceLocale, domain.DefaultLocale),
			nullableBytes(trJSON), fallbackStrRepo(newItem.Category, "narrative"), newItem.Quantity, newItem.ItemStatus, instJSON,
			newItem.AcquiredStarTimestamp, newItem.UpdatedStarTimestamp, newItem.IsTrackable, newItem.ConditionScore,
			nullableStr(newItem.PlacementState), nullableStr(newItem.PlacementNote), newItem.DroppedAtStarTimestamp,
			newItem.LastEvaluatedStarTimestamp, now, now); err != nil {
			return nil, err
		}
		if newItem.IsTrackable {
			if err := insertEntityStateTx(ctx, tx, buildItemSplitOutTimelineEntry(*matched, newItem, req, qty, pastStatus)); err != nil {
				return nil, err
			}
			if err := insertEntityStateTx(ctx, tx, buildItemAcquisitionTimelineEntry(newItem, matched.ID, qty, req.FromOwnerType, req.FromOwnerID)); err != nil {
				return nil, err
			}
			if req.ToOwnerType == domain.OwnerTypeLocation {
				if err := insertEntityStateTx(ctx, tx, buildItemTransferTimelineEntry(newItem, req, qty, domain.ItemEventAcquired)); err != nil {
					return nil, err
				}
			}
		}
		resultItem = newItem
	} else {
		matched.OwnerType = req.ToOwnerType
		matched.OwnerID = req.ToOwnerID
		matched.UpdatedStarTimestamp = req.StarTimestamp
		applyTransferPlacement(matched, req)
		if _, err := tx.ExecContext(ctx, `
			UPDATE inventories
			SET owner_type = ?, owner_id = ?, item_status = ?, updated_star_timestamp = ?,
			    placement_state = ?, placement_note = ?, dropped_at_star_timestamp = ?,
			    last_evaluated_star_timestamp = ?, updated_at = ?
			WHERE id = ?
		`, matched.OwnerType, matched.OwnerID, matched.ItemStatus, matched.UpdatedStarTimestamp,
			nullableStr(matched.PlacementState), nullableStr(matched.PlacementNote), matched.DroppedAtStarTimestamp,
			matched.LastEvaluatedStarTimestamp, now, matched.ID); err != nil {
			return nil, err
		}
		if matched.IsTrackable {
			if err := insertEntityStateTx(ctx, tx, buildItemTransferTimelineEntry(*matched, req, qty, pastStatus)); err != nil {
				return nil, err
			}
		}
		resultItem = *matched
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ItemTransferResult{Item: resultItem, Quantity: qty}, nil
}

func (r *TiDBMessageRepository) ConsumeOrUseItemACID(ctx context.Context, req ItemUseRequest) (*ItemUseResult, error) {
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

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ? AND i.owner_type = ? AND i.owner_id = ?
		  AND i.terminated_star_timestamp IS NULL AND i.quantity > 0
		ORDER BY i.id ASC
		FOR UPDATE
	`, req.WorldID, req.OwnerType, req.OwnerID)
	if err != nil {
		return nil, err
	}

	var matched *domain.InventoryItem
	for rows.Next() {
		item, scanErr := scanInventoryRow(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		if matched == nil && inventoryMatchesQuery(item, req.InventoryID, req.TemplateCode, req.ItemQuery) {
			cp := item
			matched = &cp
		}
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	if matched == nil {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: 0}
	}
	if matched.Quantity < qty {
		return nil, &InsufficientItemError{ItemQuery: fallbackItemLabel(req.ItemQuery, req.TemplateCode), Required: qty, Available: matched.Quantity}
	}

	now := time.Now().UTC()
	consumed := req.Consume || matched.Category == "consumable"
	if consumed {
		matched.Quantity -= qty
		matched.UpdatedStarTimestamp = req.StarTimestamp
		if matched.Quantity <= 0 {
			ts := req.StarTimestamp
			matched.TerminatedStarTimestamp = &ts
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE inventories SET quantity = ?, updated_star_timestamp = ?, terminated_star_timestamp = ?, updated_at = ? WHERE id = ?
		`, matched.Quantity, req.StarTimestamp, matched.TerminatedStarTimestamp, now, matched.ID); err != nil {
			return nil, err
		}
		if matched.IsTrackable {
			if err := insertEntityStateTx(ctx, tx, buildItemUseTimelineEntry(*matched, req, true, qty)); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &ItemUseResult{Item: *matched, Consumed: true, RemainingQuantity: matched.Quantity}, nil
	}

	if strings.TrimSpace(req.TargetStatus) != "" {
		matched.ItemStatus = strings.TrimSpace(req.TargetStatus)
	}
	matched.UpdatedStarTimestamp = req.StarTimestamp
	if _, err := tx.ExecContext(ctx, `
		UPDATE inventories SET item_status = ?, updated_star_timestamp = ?, updated_at = ? WHERE id = ?
	`, matched.ItemStatus, req.StarTimestamp, now, matched.ID); err != nil {
		return nil, err
	}
	if matched.IsTrackable {
		if err := insertEntityStateTx(ctx, tx, buildItemUseTimelineEntry(*matched, req, false, qty)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ItemUseResult{Item: *matched, Consumed: false, RemainingQuantity: matched.Quantity}, nil
}

func (r *TiDBMessageRepository) ApplyItemFateUpdateACID(ctx context.Context, req ItemFateUpdateRequest) (*ItemFateUpdateResult, error) {
	if req.WorldID == "" {
		req.WorldID = domain.DefaultWorldID
	}
	if req.InventoryID == "" {
		return nil, ErrInvalidAssetTransfer
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
		SELECT i.id, i.world_id, i.owner_type, i.owner_id, COALESCE(i.template_id, ''),
		       COALESCE(t.code, ''), COALESCE(i.custom_name, COALESCE(t.canonical_name, '')),
		       COALESCE(i.original_name, ''), COALESCE(i.source_locale, 'en'),
		       i.translations, t.translations, i.category, COALESCE(t.rarity_tier, 1),
		       COALESCE(t.is_stackable, 0), i.quantity, i.item_status, i.instance_stats, t.base_stats,
		       COALESCE(t.base_value, 0), i.acquired_star_timestamp, i.updated_star_timestamp,
		       i.is_trackable, i.condition_score, COALESCE(i.placement_state, ''), COALESCE(i.placement_note, ''),
		       i.dropped_at_star_timestamp, i.last_evaluated_star_timestamp, i.terminated_star_timestamp
		FROM inventories i
		LEFT JOIN item_templates t ON t.id = i.template_id
		WHERE i.world_id = ? AND i.id = ?
		FOR UPDATE
	`, req.WorldID, req.InventoryID)
	item, err := scanInventoryRow(row)
	if err == sql.ErrNoRows {
		return &ItemFateUpdateResult{Applied: false}, nil
	}
	if err != nil {
		return nil, err
	}
	if item.TerminatedStarTimestamp != nil {
		return &ItemFateUpdateResult{Applied: false, Item: item}, nil
	}
	if item.LastEvaluatedStarTimestamp != nil && req.EvaluatedStarTimestamp > 0 && *item.LastEvaluatedStarTimestamp >= req.EvaluatedStarTimestamp {
		return &ItemFateUpdateResult{Applied: false, Item: item}, nil
	}

	if item.IsTrackable && !req.SkipEntityTimelineWrite && req.EventStatus != "" {
		existingStates, sErr := listItemStatesForUpdateTx(ctx, tx, req.WorldID, item.ID)
		if sErr != nil {
			return nil, sErr
		}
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

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE inventories
		SET owner_type = ?, owner_id = ?, quantity = ?, item_status = ?, condition_score = ?,
		    placement_state = ?, placement_note = ?, dropped_at_star_timestamp = ?,
		    last_evaluated_star_timestamp = ?, terminated_star_timestamp = ?,
		    updated_star_timestamp = ?, updated_at = ?
		WHERE id = ?
	`, item.OwnerType, item.OwnerID, item.Quantity, item.ItemStatus, item.ConditionScore,
		nullableStr(item.PlacementState), nullableStr(item.PlacementNote), item.DroppedAtStarTimestamp,
		item.LastEvaluatedStarTimestamp, item.TerminatedStarTimestamp,
		item.UpdatedStarTimestamp, now, item.ID); err != nil {
		return nil, err
	}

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
			CreatedAt:              now.Format(time.RFC3339),
		}
		if err := insertEntityStateTx(ctx, tx, st); err != nil {
			return nil, err
		}
		appended = &st
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ItemFateUpdateResult{
		Applied: true,
		Item:    item,
		State:   appended,
	}, nil
}

// StarTimeFromTimestamp is re-exported cleanly via domain package helper if needed.
var _ = fmt.Sprint

func (r *TiDBMessageRepository) FindNPCItemProvenance(ctx context.Context, worldID, npcID, templateCode, itemQuery string, asOfStarTs int64) (*ItemProvenanceRecord, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if npcID == "" {
		return nil, nil
	}
	held, err := r.ListInventories(ctx, worldID, domain.OwnerTypeNPC, npcID)
	if err == nil {
		for _, item := range held {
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
	}

	var rows *sql.Rows
	if asOfStarTs > 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND effective_star_timestamp <= ?
			ORDER BY effective_star_timestamp DESC, id DESC
			LIMIT 250
		`, worldID, domain.EntityTypeItem, asOfStarTs)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ?
			ORDER BY effective_star_timestamp DESC, id DESC
			LIMIT 250
		`, worldID, domain.EntityTypeItem)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			continue
		}
		fromType, fromID := extractOwnerRefFromPayload(st.StatePayload, "from_owner")
		toType, toID := extractOwnerRefFromPayload(st.StatePayload, "to_owner")
		isFromNPC := fromType == domain.OwnerTypeNPC && fromID == npcID
		isLostByNPC := toType == domain.OwnerTypeNPC && toID == npcID &&
			(st.Status == domain.ItemEventConsumed || st.Status == domain.ItemEventMelted || st.Status == domain.ItemStatusDestroyed)
		if !isFromNPC && !isLostByNPC {
			continue
		}
		cand := domain.InventoryItem{
			ID:            st.EntityID,
			TemplateCode:  payloadString(st.StatePayload, "template_code"),
			CanonicalName: payloadString(st.StatePayload, "canonical_name"),
		}
		if inv, invErr := r.GetInventoryItemByID(ctx, worldID, st.EntityID); invErr == nil && inv != nil {
			cand = *inv
		}
		if !inventoryMatchesQuery(cand, "", templateCode, itemQuery) {
			continue
		}
		return &ItemProvenanceRecord{
			InventoryID:        st.EntityID,
			CanonicalName:      cand.CanonicalName,
			OriginalName:       cand.OriginalName,
			TemplateCode:       cand.TemplateCode,
			CurrentOwnerType:   cand.OwnerType,
			CurrentOwnerID:     cand.OwnerID,
			GivenAtStarTs:      st.EffectiveStarTimestamp,
			RecipientOwnerType: toType,
			RecipientOwnerID:   toID,
			WasGivenByNPC:      isFromNPC && (st.Status == domain.ItemEventTransferred || st.Status == domain.ItemEventSplitOut || st.Status == domain.ItemEventDropped || st.Status == domain.ItemEventPlaced),
			WasConsumedOrLost:  isLostByNPC || st.Status == domain.ItemEventConsumed || st.Status == domain.ItemEventMelted || st.Status == domain.ItemStatusDestroyed,
		}, nil
	}
	return nil, rows.Err()
}

func (r *TiDBMessageRepository) ListNPCGivenItemProvenance(ctx context.Context, worldID, npcID string, asOfStarTs int64) ([]ItemProvenanceRecord, error) {
	if worldID == "" {
		worldID = domain.DefaultWorldID
	}
	if npcID == "" {
		return nil, nil
	}
	var (
		rows *sql.Rows
		err  error
	)
	if asOfStarTs > 0 {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND status IN (?, ?) AND effective_star_timestamp <= ?
			ORDER BY effective_star_timestamp DESC, id DESC
			LIMIT 200
		`, worldID, domain.EntityTypeItem, domain.ItemEventTransferred, domain.ItemEventSplitOut, asOfStarTs)
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT id, world_id, entity_type, entity_id, status, COALESCE(prerequisite_status, ''),
			       state_payload, COALESCE(summary_en, ''), COALESCE(summary_original, ''), summary_translations,
			       COALESCE(source_locale, 'en'), is_major_event, effective_star_time, effective_star_timestamp,
			       COALESCE(causal_character_id, ''), COALESCE(source_message_id, ''), created_at
			FROM world_entity_states
			WHERE world_id = ? AND entity_type = ? AND status IN (?, ?)
			ORDER BY effective_star_timestamp DESC, id DESC
			LIMIT 200
		`, worldID, domain.EntityTypeItem, domain.ItemEventTransferred, domain.ItemEventSplitOut)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	seen := make(map[string]bool)
	var out []ItemProvenanceRecord
	for rows.Next() {
		st, scanErr := scanEntityStateRow(rows)
		if scanErr != nil {
			continue
		}
		if seen[st.EntityID] {
			continue
		}
		fromType, fromID := extractOwnerRefFromPayload(st.StatePayload, "from_owner")
		if fromType != domain.OwnerTypeNPC || fromID != npcID {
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
		if inv, invErr := r.GetInventoryItemByID(ctx, worldID, st.EntityID); invErr == nil && inv != nil {
			rec.CanonicalName = inv.CanonicalName
			rec.OriginalName = inv.OriginalName
			rec.TemplateCode = inv.TemplateCode
			rec.CurrentOwnerType = inv.OwnerType
			rec.CurrentOwnerID = inv.OwnerID
		}
		seen[st.EntityID] = true
		out = append(out, rec)
		if len(out) >= 8 {
			break
		}
	}
	return out, rows.Err()
}
