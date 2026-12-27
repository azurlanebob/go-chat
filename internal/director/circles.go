package director

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/domain"
)

const coLocatedMaxStarDiffMinutes int64 = 60

type roomPresenceEntry struct {
	CharacterID string
	RoomID      string
	ConnIDs     map[string]bool
}

type roomCircleState struct {
	Circles    map[string]*domain.ConversationCircle // circleID -> circle
	CharCircle map[string]string                     // characterID -> circleID
	Invites    map[string]*domain.CircleKnockInvite  // inviteID -> invite
	KnownNames map[string]map[string]string          // viewerCharID -> targetCharID -> disclosedName
}

func newRoomCircleState() *roomCircleState {
	return &roomCircleState{
		Circles:    make(map[string]*domain.ConversationCircle),
		CharCircle: make(map[string]string),
		Invites:    make(map[string]*domain.CircleKnockInvite),
		KnownNames: make(map[string]map[string]string),
	}
}

func (d *SceneDirector) getOrCreateCircleStateLocked(roomID string) *roomCircleState {
	if d.circleStates == nil {
		d.circleStates = make(map[string]*roomCircleState)
	}
	st, ok := d.circleStates[roomID]
	if !ok {
		st = newRoomCircleState()
		d.circleStates[roomID] = st
	}
	return st
}

// RegisterPresence records that an active WebSocket connection is subscribed to characterID in roomID,
// and broadcasts updated co-located traveler presence to all online characters in the room.
func (d *SceneDirector) RegisterPresence(ctx context.Context, roomID, connID, characterID string) {
	cid := strings.TrimSpace(characterID)
	if roomID == "" || connID == "" || cid == "" {
		return
	}
	d.mu.Lock()
	if d.presence == nil {
		d.presence = make(map[string]map[string]*roomPresenceEntry)
	}
	if d.presence[roomID] == nil {
		d.presence[roomID] = make(map[string]*roomPresenceEntry)
	}
	entry, ok := d.presence[roomID][cid]
	if !ok {
		entry = &roomPresenceEntry{
			CharacterID: cid,
			RoomID:      roomID,
			ConnIDs:     make(map[string]bool),
		}
		d.presence[roomID][cid] = entry
	}
	entry.ConnIDs[connID] = true
	d.mu.Unlock()

	d.BroadcastRoomPresence(ctx, roomID)
}

// UnregisterPresenceCharacter detaches a single character subscription from connID.
func (d *SceneDirector) UnregisterPresenceCharacter(ctx context.Context, roomID, connID, characterID string) {
	cid := strings.TrimSpace(characterID)
	if roomID == "" || connID == "" || cid == "" {
		return
	}
	wentOffline := false
	d.mu.Lock()
	if roomMap := d.presence[roomID]; roomMap != nil {
		if entry := roomMap[cid]; entry != nil {
			delete(entry.ConnIDs, connID)
			if len(entry.ConnIDs) == 0 {
				delete(roomMap, cid)
				wentOffline = true
			}
		}
	}
	d.mu.Unlock()

	if wentOffline {
		d.handleCharacterOfflineInCircles(ctx, roomID, cid)
	}
	d.BroadcastRoomPresence(ctx, roomID)
}

// UnregisterPresenceConnection removes connID from all subscribed characters in roomID.
func (d *SceneDirector) UnregisterPresenceConnection(ctx context.Context, roomID, connID string) {
	if roomID == "" || connID == "" {
		return
	}
	var wentOffline []string
	d.mu.Lock()
	if roomMap := d.presence[roomID]; roomMap != nil {
		for cid, entry := range roomMap {
			if entry.ConnIDs[connID] {
				delete(entry.ConnIDs, connID)
				if len(entry.ConnIDs) == 0 {
					delete(roomMap, cid)
					wentOffline = append(wentOffline, cid)
				}
			}
		}
	}
	d.mu.Unlock()

	for _, cid := range wentOffline {
		d.handleCharacterOfflineInCircles(ctx, roomID, cid)
	}
	if len(wentOffline) > 0 {
		d.BroadcastRoomPresence(ctx, roomID)
	}
}

func (d *SceneDirector) onlineCharacterIDsInRoom(roomID string) []string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	roomMap := d.presence[roomID]
	if len(roomMap) == 0 {
		return nil
	}
	out := make([]string, 0, len(roomMap))
	for cid, entry := range roomMap {
		if len(entry.ConnIDs) > 0 {
			out = append(out, cid)
		}
	}
	sort.Strings(out)
	return out
}

func (d *SceneDirector) isCharacterOnlineInRoom(roomID, characterID string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	roomMap := d.presence[roomID]
	if roomMap == nil {
		return false
	}
	entry := roomMap[characterID]
	return entry != nil && len(entry.ConnIDs) > 0
}

// AreCharactersCoLocated reports whether two characters in roomID share world, exact location,
// and Star Calendar proximity (<= 60 minutes).
func (d *SceneDirector) AreCharactersCoLocated(roomID, charA, charB string) bool {
	if roomID == "" || charA == "" || charB == "" {
		return false
	}
	if charA == charB {
		return true
	}
	rcA := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", charA)
	rcB := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", charB)
	return scenesCoLocated(rcA, rcB)
}

func scenesCoLocated(rcA, rcB domain.RoomContext) bool {
	worldA := fallbackStr(rcA.WorldID, fallbackStr(rcA.Scene.WorldID, domain.DefaultWorldID))
	worldB := fallbackStr(rcB.WorldID, fallbackStr(rcB.Scene.WorldID, domain.DefaultWorldID))
	if worldA != worldB {
		return false
	}
	locIDA := strings.TrimSpace(rcA.Scene.LocationID)
	locIDB := strings.TrimSpace(rcB.Scene.LocationID)
	if locIDA != "" && locIDB != "" {
		if locIDA != locIDB {
			return false
		}
	} else if !LocationsMatch(rcA.Scene.Location, rcB.Scene.Location) {
		return false
	}
	diff := rcA.Scene.StarTimestamp - rcB.Scene.StarTimestamp
	if diff < 0 {
		diff = -diff
	}
	return diff <= coLocatedMaxStarDiffMinutes
}

// BuildPublicTravelerLabel formats a zero-spoiler public appearance title for another player character
// (never exposing hidden self-chosen name until disclosed in shared conversation).
func BuildPublicTravelerLabel(char *domain.PlayerCharacterContext, knownName string) string {
	if strings.TrimSpace(knownName) != "" {
		return strings.TrimSpace(knownName)
	}
	if char == nil {
		return "神秘旅人"
	}
	race := strings.TrimSpace(char.VisibilityProfile.Race)
	if race == "" {
		race = "人類"
	}
	gender := strings.TrimSpace(char.VisibilityProfile.Gender)
	switch gender {
	case "女性", "女", "female":
		return fmt.Sprintf("%s女性旅人", race)
	case "男性", "男", "male":
		return fmt.Sprintf("%s男性旅人", race)
	default:
		return fmt.Sprintf("%s旅人", race)
	}
}

func (d *SceneDirector) buildPublicTravelerInfo(ctx context.Context, viewerCharID string, viewerTs int64, targetCharID string) (*domain.PlayerCharacterContext, string, string, []domain.ActorAvatar) {
	var charCtx *domain.PlayerCharacterContext
	if d.knowledgeRepo != nil {
		charCtx, _ = d.knowledgeRepo.GetCharacterVisibility(ctx, targetCharID)
	}
	d.mu.RLock()
	st := d.circleStates[""]
	_ = st
	knownName := ""
	for _, rState := range d.circleStates {
		if viewerKnown := rState.KnownNames[viewerCharID]; viewerKnown != nil {
			if n := viewerKnown[targetCharID]; n != "" {
				knownName = n
				break
			}
		}
	}
	d.mu.RUnlock()

	label := BuildPublicTravelerLabel(charCtx, knownName)
	var activeURL string
	var safeAvatars []domain.ActorAvatar
	if d.avatarRepo != nil {
		if list, err := d.avatarRepo.ListActorAvatars(ctx, domain.ActorTypeCharacter, targetCharID, viewerTs); err == nil && len(list) > 0 {
			activeURL, safeAvatars = domain.ResolveAvatarAt(list, viewerTs)
		}
	}
	return charCtx, label, activeURL, safeAvatars
}

func (d *SceneDirector) handleCharacterOfflineInCircles(ctx context.Context, roomID, charID string) {
	if charID == "" {
		return
	}
	var cancelledNotices []struct {
		initiatorID string
		text        string
	}

	d.mu.Lock()
	st := d.getOrCreateCircleStateLocked(roomID)
	for invID, inv := range st.Invites {
		if inv.InitiatorID == charID {
			delete(st.Invites, invID)
			continue
		}
		for _, apID := range inv.ApproverIDs {
			if apID == charID {
				delete(st.Invites, invID)
				cancelledNotices = append(cancelledNotices, struct {
					initiatorID string
					text        string
				}{
					initiatorID: inv.InitiatorID,
					text:        "對方已離席遠去，未能回應你的邀約。",
				})
				break
			}
		}
	}
	d.mu.Unlock()

	for _, n := range cancelledNotices {
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:        "circle.notice",
			RoomID:      roomID,
			CharacterID: n.initiatorID,
			Notice:      n.text,
			CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		})
	}
}

func (d *SceneDirector) pruneInvalidInvites(ctx context.Context, roomID string) {
	onlineIDs := d.onlineCharacterIDsInRoom(roomID)
	onlineSet := make(map[string]bool, len(onlineIDs))
	for _, id := range onlineIDs {
		onlineSet[id] = true
	}

	d.mu.RLock()
	st := d.circleStates[roomID]
	if st == nil || len(st.Invites) == 0 {
		d.mu.RUnlock()
		return
	}
	invitesCopy := make([]*domain.CircleKnockInvite, 0, len(st.Invites))
	for _, inv := range st.Invites {
		cp := *inv
		invitesCopy = append(invitesCopy, &cp)
	}
	d.mu.RUnlock()

	var invalid []struct {
		id          string
		initiatorID string
		notice      string
	}

	for _, inv := range invitesCopy {
		if !onlineSet[inv.InitiatorID] {
			invalid = append(invalid, struct {
				id, initiatorID, notice string
			}{inv.ID, inv.InitiatorID, ""})
			continue
		}
		rcInit := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", inv.InitiatorID)
		reason := ""
		for _, apID := range inv.ApproverIDs {
			if !onlineSet[apID] {
				reason = "對方已離席，未能回應你的邀約。"
				break
			}
			rcTarget := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", apID)
			if !scenesCoLocated(rcInit, rcTarget) {
				reason = "彼此所在之處或時辰已錯開，未能如期會合。"
				break
			}
		}
		if reason != "" {
			invalid = append(invalid, struct {
				id, initiatorID, notice string
			}{inv.ID, inv.InitiatorID, reason})
		}
	}

	if len(invalid) == 0 {
		return
	}

	d.mu.Lock()
	st = d.getOrCreateCircleStateLocked(roomID)
	for _, item := range invalid {
		delete(st.Invites, item.id)
	}
	d.mu.Unlock()

	for _, item := range invalid {
		if item.notice != "" {
			_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
				Type:        "circle.notice",
				RoomID:      roomID,
				CharacterID: item.initiatorID,
				InviteID:    item.id,
				Notice:      item.notice,
				CreatedAt:   time.Now().UTC().Format(time.RFC3339),
			})
		}
	}
}

// BroadcastRoomPresence computes and pushes each online character's isolated CoLocatedTraveler list,
// current conversation circle, and pending knock invites.
func (d *SceneDirector) BroadcastRoomPresence(ctx context.Context, roomID string) {
	if roomID == "" || d.broker == nil {
		return
	}
	d.pruneInvalidInvites(ctx, roomID)

	onlineIDs := d.onlineCharacterIDsInRoom(roomID)
	if len(onlineIDs) == 0 {
		return
	}

	roomCtxByChar := make(map[string]domain.RoomContext, len(onlineIDs))
	for _, cid := range onlineIDs {
		roomCtxByChar[cid] = d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", cid)
	}

	for _, viewerID := range onlineIDs {
		evt := d.buildPresenceEventForViewer(ctx, roomID, viewerID, onlineIDs, roomCtxByChar)
		_ = d.broker.Publish(ctx, roomID, evt)
	}
}

func (d *SceneDirector) buildPresenceEventForViewer(
	ctx context.Context,
	roomID, viewerID string,
	onlineIDs []string,
	roomCtxByChar map[string]domain.RoomContext,
) domain.WSEvent {
	viewerRC := roomCtxByChar[viewerID]
	viewerTs := viewerRC.Scene.StarTimestamp

	d.mu.RLock()
	st := d.circleStates[roomID]
	viewerCircleID := ""
	var viewerCircleCopy *domain.ConversationCircle
	charCircleCopy := make(map[string]string)
	var pendingForViewer []domain.CircleKnockInvite
	var outgoingInvite *domain.CircleKnockInvite
	if st != nil {
		for k, v := range st.CharCircle {
			charCircleCopy[k] = v
		}
		viewerCircleID = st.CharCircle[viewerID]
		if viewerCircleID != "" && st.Circles[viewerCircleID] != nil {
			c := *st.Circles[viewerCircleID]
			c.MemberIDs = append([]string(nil), st.Circles[viewerCircleID].MemberIDs...)
			viewerCircleCopy = &c
		}
		for _, inv := range st.Invites {
			if inv.InitiatorID == viewerID {
				cp := *inv
				cp.ApproverIDs = append([]string(nil), inv.ApproverIDs...)
				cp.ApprovedBy = cloneBoolMap(inv.ApprovedBy)
				outgoingInvite = &cp
			}
			for _, apID := range inv.ApproverIDs {
				if apID == viewerID {
					cp := *inv
					cp.ApproverIDs = append([]string(nil), inv.ApproverIDs...)
					cp.ApprovedBy = cloneBoolMap(inv.ApprovedBy)
					pendingForViewer = append(pendingForViewer, cp)
					break
				}
			}
		}
	}
	d.mu.RUnlock()

	var travelers []domain.CoLocatedTraveler
	for _, otherID := range onlineIDs {
		if otherID == viewerID {
			continue
		}
		otherRC := roomCtxByChar[otherID]
		if !scenesCoLocated(viewerRC, otherRC) {
			continue
		}
		otherCharCtx, label, avatarURL, safeAvatars := d.buildPublicTravelerInfo(ctx, viewerID, viewerTs, otherID)
		otherCircleID := charCircleCopy[otherID]

		status := "solo"
		inviteID := ""
		pendingApprovals := 0
		totalApprovals := 0

		if viewerCircleID != "" && otherCircleID == viewerCircleID {
			status = "in_your_circle"
		} else if inv := findIncomingInviteFrom(pendingForViewer, otherID); inv != nil {
			status = "knocking_you"
			inviteID = inv.ID
			totalApprovals = len(inv.ApproverIDs)
			for _, apID := range inv.ApproverIDs {
				if inv.ApprovedBy[apID] {
					pendingApprovals++
				}
			}
		} else if outgoingInvite != nil && (outgoingInvite.TargetID == otherID || (otherCircleID != "" && outgoingInvite.TargetCircleID == otherCircleID)) {
			status = "outgoing_knock"
			inviteID = outgoingInvite.ID
			totalApprovals = len(outgoingInvite.ApproverIDs)
			for _, apID := range outgoingInvite.ApproverIDs {
				if outgoingInvite.ApprovedBy[apID] {
					pendingApprovals++
				}
			}
		} else if otherCircleID != "" {
			status = "in_other_circle"
		}

		race := "人類"
		gender := ""
		bodyType := ""
		appSummary := "一般長相"
		if otherCharCtx != nil {
			if strings.TrimSpace(otherCharCtx.VisibilityProfile.Race) != "" {
				race = otherCharCtx.VisibilityProfile.Race
			}
			gender = otherCharCtx.VisibilityProfile.Gender
			bodyType = otherCharCtx.VisibilityProfile.BodyType
			if strings.TrimSpace(otherCharCtx.VisibilityProfile.AppearanceNotes) != "" {
				appSummary = otherCharCtx.VisibilityProfile.AppearanceNotes
			}
		}

		var starTimePtr *domain.StarTime
		if otherRC.Scene.StarTime != nil {
			stCopy := *otherRC.Scene.StarTime
			starTimePtr = &stCopy
		}

		travelers = append(travelers, domain.CoLocatedTraveler{
			CharacterID:       otherID,
			DisplayLabel:      label,
			Race:              race,
			Gender:            gender,
			BodyType:          bodyType,
			AppearanceSummary: appSummary,
			AvatarURL:         avatarURL,
			Avatars:           safeAvatars,
			StarTimestamp:     otherRC.Scene.StarTimestamp,
			StarTime:          starTimePtr,
			Location:          otherRC.Scene.Location,
			LocationID:        otherRC.Scene.LocationID,
			CircleID:          otherCircleID,
			Status:            status,
			InviteID:          inviteID,
			PendingApprovals:  pendingApprovals,
			TotalApprovals:    totalApprovals,
		})
	}

	// Sort: in_your_circle -> knocking_you -> outgoing_knock -> solo -> in_other_circle
	statusRank := map[string]int{
		"in_your_circle":  0,
		"knocking_you":    1,
		"outgoing_knock":  2,
		"solo":            3,
		"in_other_circle": 4,
	}
	sort.SliceStable(travelers, func(i, j int) bool {
		ri, rj := statusRank[travelers[i].Status], statusRank[travelers[j].Status]
		if ri != rj {
			return ri < rj
		}
		return travelers[i].CharacterID < travelers[j].CharacterID
	})

	var circleMembers []domain.CircleMember
	if viewerCircleCopy != nil {
		for _, mid := range viewerCircleCopy.MemberIDs {
			if mid == viewerID {
				continue
			}
			_, label, avURL, _ := d.buildPublicTravelerInfo(ctx, viewerID, viewerTs, mid)
			circleMembers = append(circleMembers, domain.CircleMember{
				CharacterID:  mid,
				DisplayLabel: label,
				AvatarURL:    avURL,
			})
		}
	}

	for i := range pendingForViewer {
		_, initLabel, _, _ := d.buildPublicTravelerInfo(ctx, viewerID, viewerTs, pendingForViewer[i].InitiatorID)
		pendingForViewer[i].InitiatorLabel = initLabel
	}

	return domain.WSEvent{
		Type:           "presence.updated",
		RoomID:         roomID,
		CharacterID:    viewerID,
		Travelers:      travelers,
		Circle:         viewerCircleCopy,
		CircleMembers:  circleMembers,
		PendingInvites: pendingForViewer,
		OutgoingInvite: outgoingInvite,
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
	}
}

func findIncomingInviteFrom(list []domain.CircleKnockInvite, initiatorID string) *domain.CircleKnockInvite {
	for i := range list {
		if list[i].InitiatorID == initiatorID {
			return &list[i]
		}
	}
	return nil
}

func cloneBoolMap(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// SendCircleInvite sends a consent-gated knock invitation from initiatorID to targetID (or targetID's circle).
// If initiatorID is currently in another circle, they automatically leave it first without requiring consent.
func (d *SceneDirector) SendCircleInvite(ctx context.Context, roomID, initiatorID, targetID, knockMessage, knockLocale string) (*domain.CircleKnockInvite, error) {
	if roomID == "" || initiatorID == "" || targetID == "" || initiatorID == targetID {
		return nil, fmt.Errorf("invalid invite participants")
	}
	if !d.isCharacterOnlineInRoom(roomID, targetID) {
		return nil, fmt.Errorf("target traveler is offline")
	}
	rcInit := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", initiatorID)
	rcTarget := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", targetID)
	if !scenesCoLocated(rcInit, rcTarget) {
		return nil, fmt.Errorf("travelers are not co-located within 60 star minutes")
	}

	// If initiator is already in a circle with target, nothing to invite
	d.mu.RLock()
	st := d.circleStates[roomID]
	alreadySameCircle := st != nil && st.CharCircle[initiatorID] != "" && st.CharCircle[initiatorID] == st.CharCircle[targetID]
	currentCircleID := ""
	if st != nil {
		currentCircleID = st.CharCircle[initiatorID]
	}
	d.mu.RUnlock()
	if alreadySameCircle {
		return nil, nil
	}
	if currentCircleID != "" {
		d.LeaveCircle(ctx, roomID, initiatorID)
	}

	d.mu.Lock()
	st = d.getOrCreateCircleStateLocked(roomID)
	// Remove any previous outgoing invite by this initiator
	for invID, existing := range st.Invites {
		if existing.InitiatorID == initiatorID {
			delete(st.Invites, invID)
		}
	}

	targetCircleID := st.CharCircle[targetID]
	var approvers []string
	if targetCircleID != "" && st.Circles[targetCircleID] != nil {
		approvers = append(approvers, st.Circles[targetCircleID].MemberIDs...)
	} else {
		approvers = []string{targetID}
	}
	if len(approvers) == 0 {
		d.mu.Unlock()
		return nil, fmt.Errorf("no approvers found")
	}

	inv := &domain.CircleKnockInvite{
		ID:              domain.NewULID(),
		RoomID:          roomID,
		WorldID:         fallbackStr(rcInit.WorldID, domain.DefaultWorldID),
		LocationID:      rcInit.Scene.LocationID,
		Location:        rcInit.Scene.Location,
		InitiatorID:     initiatorID,
		TargetID:        targetID,
		TargetCircleID:  targetCircleID,
		ApproverIDs:     approvers,
		ApprovedBy:      make(map[string]bool, len(approvers)),
		KnockMessage:    strings.TrimSpace(knockMessage),
		KnockLocale:     domain.NormalizeLocale(knockLocale),
		InitiatorStarTs: rcInit.Scene.StarTimestamp,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	st.Invites[inv.ID] = inv
	cp := *inv
	cp.ApproverIDs = append([]string(nil), inv.ApproverIDs...)
	cp.ApprovedBy = cloneBoolMap(inv.ApprovedBy)
	d.mu.Unlock()

	d.BroadcastRoomPresence(ctx, roomID)
	return &cp, nil
}

// AttachKnockMessage updates the knock message on initiator's pending invite while waiting for consent.
func (d *SceneDirector) AttachKnockMessage(ctx context.Context, roomID, initiatorID, inviteID, knockMessage, knockLocale string) {
	msg := strings.TrimSpace(knockMessage)
	if roomID == "" || initiatorID == "" || msg == "" {
		return
	}
	d.mu.Lock()
	st := d.getOrCreateCircleStateLocked(roomID)
	for _, inv := range st.Invites {
		if inv.InitiatorID == initiatorID && (inviteID == "" || inv.ID == inviteID) {
			inv.KnockMessage = msg
			if knockLocale != "" {
				inv.KnockLocale = domain.NormalizeLocale(knockLocale)
			}
			break
		}
	}
	d.mu.Unlock()
	d.BroadcastRoomPresence(ctx, roomID)
}

// AcceptCircleInvite records an approver's consent. Only when ALL required approvers consent
// does the system align timelines forward (T_sync = max), emit join narrations, and inject knock_message.
func (d *SceneDirector) AcceptCircleInvite(ctx context.Context, roomID, approverID, inviteID string) (*domain.ConversationCircle, error) {
	if roomID == "" || approverID == "" || inviteID == "" {
		return nil, fmt.Errorf("invalid accept payload")
	}

	d.mu.Lock()
	st := d.getOrCreateCircleStateLocked(roomID)
	inv, ok := st.Invites[inviteID]
	if !ok {
		d.mu.Unlock()
		return nil, fmt.Errorf("invite not found")
	}
	isApprover := false
	for _, ap := range inv.ApproverIDs {
		if ap == approverID {
			isApprover = true
			break
		}
	}
	if !isApprover {
		d.mu.Unlock()
		return nil, fmt.Errorf("character is not an approver for this invite")
	}
	inv.ApprovedBy[approverID] = true

	allApproved := true
	for _, ap := range inv.ApproverIDs {
		if !inv.ApprovedBy[ap] {
			allApproved = false
			break
		}
	}
	if !allApproved {
		d.mu.Unlock()
		d.BroadcastRoomPresence(ctx, roomID)
		return nil, nil
	}

	// Snapshot invite & remove it before aligning timelines
	invCopy := *inv
	invCopy.ApproverIDs = append([]string(nil), inv.ApproverIDs...)
	delete(st.Invites, inviteID)
	d.mu.Unlock()

	// Verify co-location and online status at consent completion
	rcInit := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", invCopy.InitiatorID)
	memberSet := make(map[string]bool)
	var members []string
	addMember := func(cid string) {
		if cid == "" || memberSet[cid] {
			return
		}
		memberSet[cid] = true
		members = append(members, cid)
	}

	// Include existing target circle members if any, otherwise targetID
	d.mu.RLock()
	st = d.circleStates[roomID]
	var existingCircle *domain.ConversationCircle
	if st != nil && invCopy.TargetCircleID != "" && st.Circles[invCopy.TargetCircleID] != nil {
		existingCircle = st.Circles[invCopy.TargetCircleID]
		for _, m := range existingCircle.MemberIDs {
			addMember(m)
		}
	}
	d.mu.RUnlock()
	if len(members) == 0 {
		for _, ap := range invCopy.ApproverIDs {
			addMember(ap)
		}
	}
	wasExistingMulti := len(members) >= 2
	addMember(invCopy.InitiatorID)

	for _, mid := range members {
		if mid == invCopy.InitiatorID {
			continue
		}
		rcM := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", mid)
		if !d.isCharacterOnlineInRoom(roomID, mid) || !scenesCoLocated(rcInit, rcM) {
			_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
				Type:        "circle.notice",
				RoomID:      roomID,
				CharacterID: invCopy.InitiatorID,
				Notice:      "彼此所在之處或時辰已錯開，未能如期會合。",
				CreatedAt:   time.Now().UTC().Format(time.RFC3339),
			})
			d.BroadcastRoomPresence(ctx, roomID)
			return nil, nil
		}
	}

	// If initiator had joined another circle in the meantime, leave it cleanly first
	d.mu.RLock()
	initOldCircle := ""
	if d.circleStates[roomID] != nil {
		initOldCircle = d.circleStates[roomID].CharCircle[invCopy.InitiatorID]
	}
	d.mu.RUnlock()
	if initOldCircle != "" && initOldCircle != invCopy.TargetCircleID {
		d.LeaveCircle(ctx, roomID, invCopy.InitiatorID)
	}

	// Compute T_sync = max(T_members) + travel_minutes (distance / initiator speed) — strictly forward-only alignment
	var syncTs int64
	var syncST domain.StarTime
	var targetPosX, targetPosY, targetPosZ int64
	var hasTargetPos bool
	wp := d.resolveWorldPack(ctx, invCopy.WorldID)
	for _, mid := range members {
		rcM := d.GetOrDefaultRoomForWorldAndCharacter(roomID, "", mid)
		if mid == invCopy.TargetID {
			targetPosX = rcM.Scene.PosX
			targetPosY = rcM.Scene.PosY
			targetPosZ = rcM.Scene.PosZ
			hasTargetPos = true
		}
		if rcM.Scene.StarTimestamp > syncTs || syncTs == 0 {
			syncTs = rcM.Scene.StarTimestamp
			if rcM.Scene.StarTime != nil {
				syncST = rcM.Scene.StarTime.Normalize()
			} else {
				syncST = domain.StarTimeFromTimestamp(syncTs)
			}
		}
	}
	if syncTs == 0 {
		syncST = wp.DefaultStartTime()
		syncTs = syncST.ToTimestamp()
	}

	var travelMinutes int64
	if hasTargetPos {
		dist := domain.Distance3DMeters(rcInit.Scene.PosX, rcInit.Scene.PosY, rcInit.Scene.PosZ, targetPosX, targetPosY, targetPosZ)
		if dist > 10 {
			mode, mountNPC, vehicleItem := d.ResolveEffectiveTravelMode(ctx, rcInit, invCopy.InitiatorID, "", wp)
			baseSpeed := 0
			if mountNPC != nil && mountNPC.MobilityProfile != nil {
				baseSpeed = mountNPC.MobilityProfile.BaseSpeedMPerMin
			}
			vehicleMax := 0
			if vehicleItem != nil {
				if v, ok := vehicleItem.BaseStats["max_safe_speed_m_per_min"]; ok {
					vehicleMax = int(payloadInt64FromAny(v))
				}
			}
			plan := domain.CalculateTravelPlan(domain.TravelCalculationRequest{
				DistanceMeters:        dist,
				TravelMode:            mode,
				BaseSpeedMPerMin:      baseSpeed,
				VehicleMaxSafeMPerMin: vehicleMax,
				TerrainType:           domain.EnvOutdoorMild,
				HasVehicle:            vehicleItem != nil,
				WorldPack:             wp,
			})
			travelMinutes = plan.TotalMinutes
			if travelMinutes < 1 {
				travelMinutes = 1
			}
			syncTs += travelMinutes
			syncST = domain.StarTimeFromTimestamp(syncTs)
		}
		// Move initiator beside target in shared location
		d.moveCharacterPositionInRoom(ctx, roomID, invCopy.InitiatorID, targetPosX, targetPosY, targetPosZ)
	}

	// Persist circle membership
	d.mu.Lock()
	st = d.getOrCreateCircleStateLocked(roomID)
	circleID := invCopy.TargetCircleID
	if circleID == "" || st.Circles[circleID] == nil {
		circleID = domain.NewULID()
	}
	circle := &domain.ConversationCircle{
		ID:           circleID,
		RoomID:       roomID,
		WorldID:      wp.ID,
		LocationID:   invCopy.LocationID,
		Location:     invCopy.Location,
		MemberIDs:    append([]string(nil), members...),
		SyncStarTs:   syncTs,
		SyncStarTime: syncST,
		UpdatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	st.Circles[circleID] = circle
	for _, mid := range members {
		st.CharCircle[mid] = circleID
	}
	circleCopy := *circle
	circleCopy.MemberIDs = append([]string(nil), circle.MemberIDs...)
	d.mu.Unlock()

	// Advance each member forward to T_sync and emit scene.updated
	for _, mid := range members {
		d.alignCharacterToStarTime(ctx, roomID, mid, syncST, wp, "同行會合同步時間")
	}

	// Persist and emit join narrator messages (only AFTER unanimous consent!)
	_, targetLabel, _, _ := d.buildPublicTravelerInfo(ctx, invCopy.InitiatorID, syncTs, invCopy.TargetID)
	for _, mid := range members {
		var narratorText string
		if mid == invCopy.InitiatorID {
			if wasExistingMulti {
				narratorText = fmt.Sprintf("你走近了 %s 一行，加入了交談。", targetLabel)
			} else {
				narratorText = fmt.Sprintf("你走近了 %s，加入了交談。", targetLabel)
			}
		} else {
			_, initLabel, _, _ := d.buildPublicTravelerInfo(ctx, mid, syncTs, invCopy.InitiatorID)
			if wasExistingMulti {
				narratorText = fmt.Sprintf("%s 加入了對話。", initLabel)
			} else {
				narratorText = fmt.Sprintf("%s 來找你了。", initLabel)
			}
		}
		d.emitCircleSystemNarratorMessage(ctx, roomID, mid, narratorText, syncST, wp)
	}

	// Inject the initiator's knock message if provided
	if strings.TrimSpace(invCopy.KnockMessage) != "" {
		d.broadcastCircleUserMessage(ctx, roomID, invCopy.InitiatorID, invCopy.KnockMessage, invCopy.KnockLocale, syncST, members, wp)
	}

	d.BroadcastRoomPresence(ctx, roomID)
	return &circleCopy, nil
}

func (d *SceneDirector) moveCharacterPositionInRoom(ctx context.Context, roomID, charID string, posX, posY, posZ int64) {
	if roomID == "" || charID == "" {
		return
	}
	key := roomSessionKey(roomID, charID)
	d.mu.Lock()
	if rc, ok := d.rooms[key]; ok {
		rc.Scene.PosX = posX
		rc.Scene.PosY = posY
		rc.Scene.PosZ = posZ
		d.rooms[key] = rc
	}
	d.mu.Unlock()
	if d.knowledgeRepo != nil {
		_ = d.knowledgeRepo.UpdateCharacterPosition(ctx, charID, posX, posY, posZ, "", "")
	}
}

// DeclineCircleInvite cancels an invitation when any target declines.
func (d *SceneDirector) DeclineCircleInvite(ctx context.Context, roomID, declinerID, inviteID string) {
	if roomID == "" || inviteID == "" {
		return
	}
	d.mu.Lock()
	st := d.circleStates[roomID]
	var initiatorID string
	if st != nil {
		if inv, ok := st.Invites[inviteID]; ok {
			initiatorID = inv.InitiatorID
			delete(st.Invites, inviteID)
		}
	}
	d.mu.Unlock()

	if initiatorID != "" && initiatorID != declinerID {
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:        "circle.notice",
			RoomID:      roomID,
			CharacterID: initiatorID,
			InviteID:    inviteID,
			Notice:      "對方此刻無暇應門。",
			CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		})
	}
	d.BroadcastRoomPresence(ctx, roomID)
}

// CancelCircleInvite cancels an outgoing knock invitation by its initiator.
func (d *SceneDirector) CancelCircleInvite(ctx context.Context, roomID, initiatorID, inviteID string) {
	if roomID == "" || initiatorID == "" {
		return
	}
	d.mu.Lock()
	st := d.circleStates[roomID]
	if st != nil {
		for id, inv := range st.Invites {
			if inv.InitiatorID == initiatorID && (inviteID == "" || id == inviteID) {
				delete(st.Invites, id)
			}
		}
	}
	d.mu.Unlock()
	d.BroadcastRoomPresence(ctx, roomID)
}

// LeaveCircle removes characterID immediately without requiring other members' consent.
// Remaining members (>= 2) stay synchronized; a 1-member remnant dissolves naturally.
func (d *SceneDirector) LeaveCircle(ctx context.Context, roomID, characterID string) bool {
	if roomID == "" || characterID == "" {
		return false
	}
	var remaining []string
	var syncST domain.StarTime
	var worldID string

	d.mu.Lock()
	st := d.circleStates[roomID]
	if st == nil {
		d.mu.Unlock()
		return false
	}
	cid := st.CharCircle[characterID]
	if cid == "" {
		d.mu.Unlock()
		return false
	}
	circle := st.Circles[cid]
	delete(st.CharCircle, characterID)
	if circle != nil {
		syncST = circle.SyncStarTime
		worldID = circle.WorldID
		nextMembers := make([]string, 0, len(circle.MemberIDs))
		for _, m := range circle.MemberIDs {
			if m != characterID {
				nextMembers = append(nextMembers, m)
			}
		}
		remaining = nextMembers
		if len(nextMembers) <= 1 {
			// Dissolve circle when fewer than 2 remain
			for _, m := range nextMembers {
				delete(st.CharCircle, m)
			}
			delete(st.Circles, cid)
		} else {
			circle.MemberIDs = nextMembers
		}
	}
	d.mu.Unlock()

	wp := d.resolveWorldPack(ctx, fallbackStr(worldID, domain.DefaultWorldID))
	if syncST.Year == 0 {
		rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, wp.ID, characterID)
		if rc.Scene.StarTime != nil {
			syncST = rc.Scene.StarTime.Normalize()
		} else {
			syncST = wp.DefaultStartTime()
		}
	}

	d.emitCircleSystemNarratorMessage(ctx, roomID, characterID, "你已離開對話。", syncST, wp)
	for _, remID := range remaining {
		_, leaverLabel, _, _ := d.buildPublicTravelerInfo(ctx, remID, syncST.ToTimestamp(), characterID)
		d.emitCircleSystemNarratorMessage(ctx, roomID, remID, fmt.Sprintf("%s 已離開對話。", leaverLabel), syncST, wp)
	}

	d.BroadcastRoomPresence(ctx, roomID)
	return true
}

func (d *SceneDirector) getCircleMembers(roomID, characterID string) (string, []string) {
	if roomID == "" || characterID == "" {
		return "", nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	st := d.circleStates[roomID]
	if st == nil {
		return "", nil
	}
	cid := st.CharCircle[characterID]
	if cid == "" {
		return "", nil
	}
	c := st.Circles[cid]
	if c == nil || len(c.MemberIDs) < 2 {
		return "", nil
	}
	return cid, append([]string(nil), c.MemberIDs...)
}

func (d *SceneDirector) alignCharacterToStarTime(ctx context.Context, roomID, characterID string, targetST domain.StarTime, wp *domain.WorldPack, reason string) {
	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, wp.ID, characterID)
	norm := targetST.Normalize()
	targetTs := norm.ToTimestamp()
	if rc.Scene.StarTimestamp >= targetTs && rc.Scene.StarTime != nil {
		return
	}
	cal := calendarForSceneWithWorld(rc.Scene, wp)
	domain.SyncSceneCalendar(&rc.Scene, norm, cal)
	rc.MessageCountSinceTick = 0

	var speaker *domain.PlayerCharacterContext
	if d.knowledgeRepo != nil {
		if updated, err := d.knowledgeRepo.AdvanceCharacterStarTime(ctx, characterID, norm); err == nil && updated != nil {
			speaker = updated
		}
	}
	d.hydrateSceneTimelineForViewer(ctx, &rc, targetTs, d.primaryRoomLocale(roomID), wp)
	d.applyCharacterScheduleAndLocationFilter(ctx, &rc, speaker, wp)
	d.mu.Lock()
	d.rooms[roomSessionKey(roomID, characterID)] = rc.Clone()
	d.mu.Unlock()
	d.persistRoomContext(ctx, rc.Clone(), nil)

	sceneCopy := rc.Scene
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:             "scene.updated",
		RoomID:           roomID,
		CharacterID:      characterID,
		Scene:            &sceneCopy,
		NPCs:             d.ProjectRoomNPCsForViewer(ctx, rc.ActiveNPCs(), targetTs),
		LocationHistory:  append([]string(nil), rc.LocationHistory...),
		TransitionReason: reason,
		CreatedAt:        time.Now().UTC().Format(time.RFC3339),
	})
}

// syncCircleStarTime forwards a time advancement from one member to all other members of their active circle.
func (d *SceneDirector) syncCircleStarTime(ctx context.Context, roomID, sourceCharID string, nextST domain.StarTime, wp *domain.WorldPack, reason string) {
	circleID, members := d.getCircleMembers(roomID, sourceCharID)
	if circleID == "" || len(members) < 2 {
		return
	}
	norm := nextST.Normalize()
	d.mu.Lock()
	if st := d.circleStates[roomID]; st != nil && st.Circles[circleID] != nil {
		st.Circles[circleID].SyncStarTime = norm
		st.Circles[circleID].SyncStarTs = norm.ToTimestamp()
	}
	d.mu.Unlock()

	for _, mid := range members {
		if mid == sourceCharID {
			continue
		}
		d.alignCharacterToStarTime(ctx, roomID, mid, norm, wp, reason)
	}
}

func (d *SceneDirector) emitCircleSystemNarratorMessage(ctx context.Context, roomID, characterID, text string, starTime domain.StarTime, wp *domain.WorldPack) {
	rc := d.GetOrDefaultRoomForWorldAndCharacter(roomID, wp.ID, characterID)
	norm := starTime.Normalize()
	cal := calendarForSceneWithWorld(rc.Scene, wp)
	domain.SyncSceneCalendar(&rc.Scene, norm, cal)
	sceneCopy := rc.Scene

	msg := domain.Message{
		ID:              domain.NewULID(),
		WorldID:         wp.ID,
		RoomID:          roomID,
		SenderType:      domain.SenderNarrator,
		EntryType:       domain.EntryTypeNarration,
		SenderID:        "narrator",
		SenderName:      domain.StrPtr("場景旁白"),
		CharacterID:     characterID,
		SourceLocale:    "zh-TW",
		Content:         text,
		OriginalContent: domain.StrPtr(text),
		SceneSnapshot:   &sceneCopy,
		StarTimestamp:   sceneCopy.StarTimestamp,
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	if err := d.repo.SaveMessage(ctx, msg); err != nil && d.logger != nil {
		d.logger.Warn("circle.save_narrator_failed", "character_id", characterID, "error", err.Error())
	}
	if d.cache != nil {
		_ = d.cache.InvalidateRoom(ctx, roomID)
	}
	_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
		Type:             "message.created",
		RoomID:           roomID,
		MessageID:        msg.ID,
		SenderType:       msg.SenderType,
		SenderID:         msg.SenderID,
		SenderName:       "場景旁白",
		CharacterID:      characterID,
		SourceLocale:     "zh-TW",
		Content:          text,
		CanonicalContent: text,
		OriginalContent:  text,
		Scene:            &sceneCopy,
		StarTimestamp:    sceneCopy.StarTimestamp,
		CreatedAt:        msg.CreatedAt,
	})
}

func (d *SceneDirector) broadcastCircleUserMessage(ctx context.Context, roomID, speakerCharID, rawText, srcLocale string, starTime domain.StarTime, members []string, wp *domain.WorldPack) {
	norm := starTime.Normalize()
	src := domain.NormalizeLocale(srcLocale)
	if src == "" {
		src = "zh-TW"
	}
	canonical := rawText
	rcSpeaker := d.GetOrDefaultRoomForWorldAndCharacter(roomID, wp.ID, speakerCharID)
	cal := calendarForSceneWithWorld(rcSpeaker.Scene, wp)
	domain.SyncSceneCalendar(&rcSpeaker.Scene, norm, cal)
	if src != domain.DefaultLocale {
		if t := d.getTranslator(); t != nil {
			tCtx, tCancel := context.WithTimeout(ctx, d.effectiveLLMTimeout(12*time.Second))
			if tr, err := t.Translate(tCtx, rawText, src, domain.DefaultLocale); err == nil && strings.TrimSpace(tr) != "" {
				canonical = strings.TrimSpace(tr)
			}
			tCancel()
		}
	}

	// Check self-disclosure for name sharing in circle
	d.recordCircleNameDisclosures(roomID, speakerCharID, rawText, canonical, members)

	var speakerAvatarURL string
	if d.avatarRepo != nil {
		if list, err := d.avatarRepo.ListActorAvatars(ctx, domain.ActorTypeCharacter, speakerCharID, norm.ToTimestamp()); err == nil {
			speakerAvatarURL, _ = domain.ResolveAvatarAt(list, norm.ToTimestamp())
		}
	}

	for _, mid := range members {
		rcM := d.GetOrDefaultRoomForWorldAndCharacter(roomID, wp.ID, mid)
		domain.SyncSceneCalendar(&rcM.Scene, norm, cal)
		sceneCopy := rcM.Scene
		_, displayLabel, _, _ := d.buildPublicTravelerInfo(ctx, mid, norm.ToTimestamp(), speakerCharID)
		wireSenderID := "char:" + speakerCharID
		if mid == speakerCharID {
			if d.knowledgeRepo != nil {
				if sp, err := d.knowledgeRepo.GetCharacterVisibility(ctx, speakerCharID); err == nil && sp != nil {
					displayLabel = d.resolvePublicSenderLabel(ctx, rcM, sp, sp.Name, wp)
				}
			}
			wireSenderID = speakerCharID
		}

		msg := domain.Message{
			ID:              domain.NewULID(),
			WorldID:         wp.ID,
			RoomID:          roomID,
			SenderType:      domain.SenderUser,
			EntryType:       domain.EntryTypeDialogue,
			SenderID:        wireSenderID,
			SenderName:      domain.StrPtr(displayLabel),
			SenderAvatarURL: domain.StrPtr(speakerAvatarURL),
			CharacterID:     mid,
			SourceLocale:    src,
			Content:         canonical,
			OriginalContent: domain.StrPtr(rawText),
			SceneSnapshot:   &sceneCopy,
			StarTimestamp:   sceneCopy.StarTimestamp,
			CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		}
		_ = d.repo.SaveMessage(ctx, msg)
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "message.created",
			RoomID:           roomID,
			MessageID:        msg.ID,
			SenderType:       domain.SenderUser,
			SenderID:         wireSenderID,
			SenderName:       displayLabel,
			SenderAvatarURL:  speakerAvatarURL,
			CharacterID:      mid,
			SourceLocale:     src,
			Content:          canonical,
			CanonicalContent: canonical,
			OriginalContent:  rawText,
			Scene:            &sceneCopy,
			StarTimestamp:    sceneCopy.StarTimestamp,
			CreatedAt:        msg.CreatedAt,
		})
	}
}

func (d *SceneDirector) mirrorCircleUserMessageToPeers(
	ctx context.Context,
	roomID, speakerCharID string,
	userMsg domain.Message,
	canonicalContent, rawText, srcLocale string,
	translations map[string]string,
	members []string,
	wp *domain.WorldPack,
) {
	d.recordCircleNameDisclosures(roomID, speakerCharID, rawText, canonicalContent, members)

	starTs := userMsg.StarTimestamp
	var speakerAvatarURL string
	if d.avatarRepo != nil {
		if list, err := d.avatarRepo.ListActorAvatars(ctx, domain.ActorTypeCharacter, speakerCharID, starTs); err == nil {
			speakerAvatarURL, _ = domain.ResolveAvatarAt(list, starTs)
		}
	}

	wireSenderID := "char:" + speakerCharID
	for _, mid := range members {
		if mid == speakerCharID {
			continue
		}
		rcM := d.GetOrDefaultRoomForWorldAndCharacter(roomID, wp.ID, mid)
		sceneCopy := rcM.Scene
		_, displayLabel, _, _ := d.buildPublicTravelerInfo(ctx, mid, starTs, speakerCharID)

		peerMsg := domain.Message{
			ID:              domain.NewULID(),
			WorldID:         wp.ID,
			RoomID:          roomID,
			SenderType:      domain.SenderUser,
			EntryType:       domain.EntryTypeDialogue,
			SenderID:        wireSenderID,
			SenderName:      domain.StrPtr(displayLabel),
			SenderAvatarURL: domain.StrPtr(speakerAvatarURL),
			CharacterID:     mid,
			SourceLocale:    srcLocale,
			Content:         canonicalContent,
			OriginalContent: domain.StrPtr(rawText),
			SceneSnapshot:   &sceneCopy,
			StarTimestamp:   starTs,
			CreatedAt:       userMsg.CreatedAt,
		}
		_ = d.repo.SaveMessage(ctx, peerMsg)
		if d.transRepo != nil {
			for loc, tr := range translations {
				if tr != "" {
					_ = d.transRepo.SaveTranslation(ctx, peerMsg.ID, loc, tr)
				}
			}
		}
		if d.cache != nil {
			_ = d.cache.InvalidateRoom(ctx, roomID)
		}
		if srcLocale != domain.DefaultLocale && strings.TrimSpace(peerMsg.Content) == "" {
			d.EnsureMessageBackfillAsync(roomID, []string{peerMsg.ID}, srcLocale, d.otherActiveRoomLocales(ctx, roomID, srcLocale))
		}
		_ = d.broker.Publish(ctx, roomID, domain.WSEvent{
			Type:             "message.created",
			RoomID:           roomID,
			MessageID:        peerMsg.ID,
			SenderType:       domain.SenderUser,
			SenderID:         wireSenderID,
			SenderName:       displayLabel,
			SenderAvatarURL:  speakerAvatarURL,
			CharacterID:      mid,
			SourceLocale:     srcLocale,
			Content:          canonicalContent,
			CanonicalContent: canonicalContent,
			OriginalContent:  rawText,
			Translations:     translations,
			Scene:            &sceneCopy,
			StarTimestamp:    starTs,
			CreatedAt:        peerMsg.CreatedAt,
		})
	}
}

func (d *SceneDirector) recordCircleNameDisclosures(roomID, speakerCharID, rawText, canonicalText string, members []string) {
	disclosures := ExtractSelfDisclosures(rawText)
	if len(disclosures) == 0 && canonicalText != rawText {
		disclosures = ExtractSelfDisclosures(canonicalText)
	}
	var disclosedName string
	for _, disc := range disclosures {
		if disc.Field == "name" && strings.TrimSpace(disc.CardValue) != "" {
			disclosedName = strings.TrimSpace(disc.CardValue)
			break
		}
	}
	if disclosedName == "" {
		return
	}
	d.mu.Lock()
	st := d.getOrCreateCircleStateLocked(roomID)
	for _, mid := range members {
		if mid == speakerCharID {
			continue
		}
		if st.KnownNames[mid] == nil {
			st.KnownNames[mid] = make(map[string]string)
		}
		st.KnownNames[mid][speakerCharID] = disclosedName
	}
	d.mu.Unlock()
}

func isExplicitlyAddressingNPC(rc domain.RoomContext, rawText, canonicalText string) bool {
	combined := rawText + " " + canonicalText
	lower := strings.ToLower(combined)
	for _, npc := range rc.ActiveNPCs() {
		if strings.TrimSpace(npc.Name) != "" && strings.Contains(lower, strings.ToLower(npc.Name)) {
			return true
		}
		if short := shortNPCAlias(npc.Name); short != "" && strings.Contains(lower, strings.ToLower(short)) {
			return true
		}
		if strings.TrimSpace(npc.CanonicalName) != "" && strings.Contains(lower, strings.ToLower(npc.CanonicalName)) {
			return true
		}
		for _, alias := range npc.Translations {
			if strings.TrimSpace(alias) != "" && strings.Contains(lower, strings.ToLower(alias)) {
				return true
			}
		}
	}
	return false
}

func absInt64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return int64(math.Abs(float64(v)))
}
