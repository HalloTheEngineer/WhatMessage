package wa

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

const (
	// Primary-phone history responses can take several minutes on real accounts.
	syncResponseTimeout        = 5 * time.Minute
	syncQuietPeriod            = 15 * time.Second
	maxHistoryPageSize         = 50
	defaultRecentConversations = 50
	maxRecentConversations     = 100
)

// CancelSync cancels the active request, if any.
func (c *Client) CancelSync() {
	c.cancelSync("cancelled by user")
}

// SyncSnapshot returns the active sync state.
func (c *Client) SyncSnapshot() (model.SyncState, bool) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if c.syncActive == nil {
		return model.SyncState{}, false
	}
	return *c.syncActive, true
}

func (c *Client) syncRunning() bool {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	return c.syncActive != nil
}

func (c *Client) beginSync(kind model.SyncKind, chatJID string) (uint64, context.Context, error) {
	c.syncMu.Lock()
	if c.syncActive != nil {
		c.syncMu.Unlock()
		return 0, nil, model.ErrSyncInProgress
	}
	base := c.ctx
	if base == nil {
		base = context.Background()
	}
	syncCtx, cancel := context.WithCancel(base)
	c.syncCancel = cancel
	c.syncGeneration++
	generation := c.syncGeneration
	now := time.Now().UTC()
	state := model.SyncState{
		Kind: kind, ChatJID: chatJID, Status: model.SyncRunning,
		StartedAt: now, UpdatedAt: now,
	}
	c.syncActive = &state
	c.syncTimeout = time.AfterFunc(syncResponseTimeout, func() {
		c.finishSync(generation, model.SyncFailed, "sync timed out")
	})
	c.syncMu.Unlock()
	c.publishSync(state)
	return generation, syncCtx, nil
}

func (c *Client) finishSync(generation uint64, status model.SyncStatus, message string) {
	c.syncMu.Lock()
	if c.syncActive == nil || c.syncGeneration != generation {
		c.syncMu.Unlock()
		return
	}
	state := c.finishSyncLocked(status, message)
	c.syncMu.Unlock()
	c.publishSync(state)
}

// finishSyncLocked completes and clears the active request. The caller must
// hold syncMu and publish the returned snapshot after unlocking.
func (c *Client) finishSyncLocked(status model.SyncStatus, message string) model.SyncState {
	state := *c.syncActive
	state.Status = status
	state.Message = message
	state.UpdatedAt = time.Now().UTC()
	if status == model.SyncComplete {
		state.Progress = 100
	}
	if c.syncTimeout != nil {
		c.syncTimeout.Stop()
		c.syncTimeout = nil
	}
	if c.syncQuiet != nil {
		c.syncQuiet.Stop()
		c.syncQuiet = nil
	}
	if c.syncCancel != nil {
		c.syncCancel()
		c.syncCancel = nil
	}
	c.syncActive = nil
	c.syncAliases = nil
	return state
}

func (c *Client) setSyncAliases(generation uint64, aliases map[string]struct{}) {
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	if c.syncActive != nil && c.syncGeneration == generation {
		c.syncAliases = aliases
	}
}

func (c *Client) cancelSync(reason string) {
	c.syncMu.Lock()
	if c.syncActive == nil {
		c.syncMu.Unlock()
		return
	}
	generation := c.syncGeneration
	c.syncMu.Unlock()
	c.finishSync(generation, model.SyncCancelled, reason)
}

func (c *Client) publishSync(state model.SyncState) {
	c.log.Debug().
		Str("kind", string(state.Kind)).
		Str("status", string(state.Status)).
		Uint32("progress", state.Progress).
		Int("chats", state.Chats).
		Int("messages", state.Messages).
		Msg("sync state")
	sink, ok := c.sink.(SyncSink)
	if !ok || sink == nil {
		return
	}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	sink.SyncChanged(ctx, state)
}

// shouldImportHistory prevents unsolicited recent-conversation chunks from
// changing the local list. Other history chunks retain their existing behavior.
func (c *Client) shouldImportHistory(sync *events.HistorySync) bool {
	if sync == nil || sync.Data == nil || sync.Data.GetSyncType() != waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND {
		return true
	}
	c.syncMu.Lock()
	defer c.syncMu.Unlock()
	return c.syncActive != nil && c.syncActive.Kind == model.SyncRecent
}

// SyncRecent explicitly requests recent-conversation metadata without messages.
func (c *Client) SyncRecent(ctx context.Context, conversations uint32) (model.SyncState, error) {
	if conversations == 0 {
		conversations = defaultRecentConversations
	}
	if conversations > maxRecentConversations {
		return model.SyncState{}, fmt.Errorf("%w: recent conversation limit must be between 1 and %d", model.ErrInvalidSyncRequest, maxRecentConversations)
	}
	if c.messages == nil {
		return model.SyncState{}, model.ErrSyncUnavailable
	}
	if !c.IsConnected() {
		return model.SyncState{}, model.ErrNotConnected
	}
	generation, _, err := c.beginSync(model.SyncRecent, "")
	if err != nil {
		return model.SyncState{}, err
	}
	state, _ := c.SyncSnapshot()
	if _, err := c.client.SendPeerMessage(ctx, buildRecentConversationsRequest(conversations)); err != nil {
		c.log.Error().Err(err).Msg("recent conversation request failed")
		c.finishSync(generation, model.SyncFailed, "request could not be sent")
		return model.SyncState{}, fmt.Errorf("request recent conversations: %w", err)
	}
	c.log.Info().Uint32("conversations", conversations).Msg("recent conversation metadata request sent")
	return state, nil
}

func buildRecentConversationsRequest(conversations uint32) *waE2E.Message {
	messages := uint32(0)
	return &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_PEER_DATA_OPERATION_REQUEST_MESSAGE.Enum(),
			PeerDataOperationRequestMessage: &waE2E.PeerDataOperationRequestMessage{
				PeerDataOperationRequestType: waE2E.PeerDataOperationRequestType_RECENT_CONVERSATIONS_ON_DEMAND_REQUEST.Enum(),
				RecentConversationsOnDemandRequest: &waE2E.PeerDataOperationRequestMessage_RecentConversationsOnDemandRequest{
					ConversationCount:       &conversations,
					MessagesPerConversation: &messages,
				},
			},
		},
	}
}

// SyncDirectory refreshes the chat list from saved contacts and joined-group
// metadata. It runs asynchronously and never requests or imports messages.
func (c *Client) SyncDirectory(ctx context.Context) (model.SyncState, error) {
	// Serialize startup with Close so Wait never races with Add.
	c.directoryMu.Lock()
	defer c.directoryMu.Unlock()
	if c.directoryClosing {
		return model.SyncState{}, model.ErrNotConnected
	}
	c.directoryWG.Add(1)
	started := false
	defer func() {
		if !started {
			c.directoryWG.Done()
		}
	}()

	if err := ctx.Err(); err != nil {
		return model.SyncState{}, err
	}
	if !c.IsConnected() {
		return model.SyncState{}, model.ErrNotConnected
	}
	if c.messages == nil {
		return model.SyncState{}, model.ErrSyncUnavailable
	}
	generation, syncCtx, err := c.beginSync(model.SyncDirectory, "")
	if err != nil {
		return model.SyncState{}, err
	}
	state, _ := c.SyncSnapshot()
	started = true
	go func() {
		defer c.directoryWG.Done()
		c.runDirectorySync(syncCtx, generation)
	}()
	return state, nil
}

func (c *Client) runDirectorySync(ctx context.Context, generation uint64) {
	chats, err := c.fetchDirectoryChats(ctx)
	if err != nil {
		c.directorySyncFailed(ctx, generation, err)
		return
	}
	stored, err := c.messages.UpsertDirectoryChats(ctx, chats)
	if err != nil {
		c.directorySyncFailed(ctx, generation, fmt.Errorf("store directory: %w", err))
		return
	}
	// Do not emit one event per directory row. A bulk event stream can drop
	// slow SSE subscribers before the completion event; the UI refreshes the
	// complete, paginated chat list when it receives that event.

	c.syncMu.Lock()
	if c.syncActive == nil || c.syncGeneration != generation {
		c.syncMu.Unlock()
		return
	}
	c.syncActive.Chats = len(stored)
	c.syncActive.Messages = 0
	state := c.finishSyncLocked(model.SyncComplete, "")
	c.syncMu.Unlock()
	c.publishSync(state)
}

func (c *Client) directorySyncFailed(ctx context.Context, generation uint64, err error) {
	if ctx.Err() != nil {
		return
	}
	c.log.Error().Err(err).Msg("directory sync failed")
	c.finishSync(generation, model.SyncFailed, "directory sync failed")
}

func (c *Client) fetchDirectoryChats(ctx context.Context) ([]model.Chat, error) {
	if c.client == nil || c.client.Store == nil || c.client.Store.Contacts == nil {
		return nil, errors.New("WhatsApp metadata store is unavailable")
	}
	// Group queries can enrich the contact cache, so fetch groups first.
	groups, err := c.client.GetJoinedGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list joined groups: %w", err)
	}
	contacts, err := c.client.Store.Contacts.GetAllContacts(ctx)
	if err != nil {
		return nil, fmt.Errorf("list saved contacts: %w", err)
	}
	groupedContacts := make(map[types.JID][]types.ContactInfo, len(contacts))
	for jid, contact := range contacts {
		canonical := c.canonicalJID(ctx, jid)
		groupedContacts[canonical] = append(groupedContacts[canonical], contact)
	}
	chats := buildDirectoryChats(groupedContacts, groups)
	if c.client.Store.ChatSettings != nil {
		for i := range chats {
			jid, err := types.ParseJID(chats[i].JID)
			if err != nil {
				return nil, fmt.Errorf("parse directory JID: %w", err)
			}
			settings, err := c.chatSettings(ctx, jid)
			if err != nil {
				return nil, fmt.Errorf("load chat settings: %w", err)
			}
			if !settings.Found {
				continue
			}
			chats[i].MutedUntil = settings.MutedUntil
			if chats[i].MutedUntil.Before(time.Now()) {
				chats[i].MutedUntil = time.Time{}
			}
			chats[i].Pinned = settings.Pinned
			chats[i].Archived = settings.Archived
		}
	}
	return chats, nil
}

func buildDirectoryChats(contacts map[types.JID][]types.ContactInfo, groups []*types.GroupInfo) []model.Chat {
	byJID := make(map[string]model.Chat, len(contacts)+len(groups))
	for jid, contactList := range contacts {
		jid = jid.ToNonAD()
		if jid.Server == types.LegacyUserServer {
			jid.Server = types.DefaultUserServer
		}
		if !validDirectoryJID(jid) || jid.Server == types.GroupServer {
			continue
		}
		name := bestContactName(contactList)
		if name == "" {
			name = displayJID(jid)
		}
		chat := model.Chat{JID: jid.String(), Name: name}
		if jid.Server == types.DefaultUserServer {
			chat.Phone = jid.User
		}
		byJID[chat.JID] = chat
	}
	for _, group := range groups {
		if group == nil {
			continue
		}
		jid := group.JID.ToNonAD()
		if !validDirectoryJID(jid) || jid.Server != types.GroupServer {
			continue
		}
		name := strings.TrimSpace(group.Name)
		if name == "" {
			name = "Unnamed group"
		}
		byJID[jid.String()] = model.Chat{
			JID: jid.String(), Name: name, IsGroup: true,
			CreatedAt: group.GroupCreated, UpdatedAt: group.NameSetAt,
		}
	}
	jids := make([]string, 0, len(byJID))
	for jid := range byJID {
		jids = append(jids, jid)
	}
	sort.Strings(jids)
	chats := make([]model.Chat, 0, len(jids))
	for _, jid := range jids {
		chats = append(chats, byJID[jid])
	}
	return chats
}

func validDirectoryJID(jid types.JID) bool {
	return !jid.IsEmpty() && jid.User != "" &&
		jid.Server != types.BroadcastServer && jid.Server != types.NewsletterServer
}

func (c *Client) historyMessageInfo(ctx context.Context, chat types.JID, oldest model.Message) *types.MessageInfo {
	return &types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat: c.protocolJID(ctx, chat), IsFromMe: oldest.FromMe, IsGroup: chat.Server == types.GroupServer,
		},
		ID:        types.MessageID(oldest.ID),
		Timestamp: oldest.Timestamp,
	}
}

// SyncHistory asks the primary phone for messages immediately before the
// oldest message stored for chatJID.
func (c *Client) SyncHistory(ctx context.Context, chatJID string, count int) (model.SyncState, error) {
	if count == 0 {
		count = maxHistoryPageSize
	}
	if count < 0 || count > maxHistoryPageSize {
		return model.SyncState{}, fmt.Errorf("%w: history page size must be between 1 and %d", model.ErrInvalidSyncRequest, maxHistoryPageSize)
	}
	chat, err := types.ParseJID(strings.TrimSpace(chatJID))
	if err != nil || chat.IsEmpty() {
		return model.SyncState{}, fmt.Errorf("%w: invalid chat JID", model.ErrInvalidSyncRequest)
	}
	chat = chat.ToNonAD()
	if c.messages == nil {
		return model.SyncState{}, model.ErrSyncUnavailable
	}
	aliases := c.chatAliases(ctx, chat.ToNonAD())
	chat = c.canonicalJID(ctx, chat.ToNonAD())
	oldest, err := c.messages.OldestMessage(ctx, chat.String())
	if errors.Is(err, store.ErrNotFound) {
		return model.SyncState{}, model.ErrNoHistoryAnchor
	}
	if err != nil {
		return model.SyncState{}, fmt.Errorf("load history anchor: %w", err)
	}
	if !c.IsConnected() {
		return model.SyncState{}, model.ErrNotConnected
	}
	generation, _, err := c.beginSync(model.SyncHistory, chat.String())
	if err != nil {
		return model.SyncState{}, err
	}
	c.setSyncAliases(generation, aliases)
	state, _ := c.SyncSnapshot()
	info := c.historyMessageInfo(ctx, chat, oldest)
	request := c.client.BuildHistorySyncRequest(info, count)
	if _, err := c.client.SendPeerMessage(ctx, request); err != nil {
		c.log.Error().Err(err).Msg("older history request failed")
		c.finishSync(generation, model.SyncFailed, "request could not be sent")
		return model.SyncState{}, fmt.Errorf("request older history: %w", err)
	}
	c.log.Info().Str("address_server", info.Chat.Server).Int("count", count).Msg("older history request sent")
	return state, nil
}

func (c *Client) historyImported(sync *events.HistorySync, stats historyStats) {
	c.syncMu.Lock()
	if !c.syncEventRelevantLocked(sync) {
		c.syncMu.Unlock()
		return
	}
	generation := c.syncGeneration
	c.syncActive.Progress = sync.Data.GetProgress()
	c.syncActive.Chats += stats.chats
	c.syncActive.Messages += stats.messages
	c.syncActive.UpdatedAt = time.Now().UTC()
	if sync.Data.GetProgress() >= 100 {
		state := c.finishSyncLocked(model.SyncComplete, "")
		c.syncMu.Unlock()
		c.publishSync(state)
		return
	}
	state := *c.syncActive
	if c.syncQuiet != nil {
		c.syncQuiet.Stop()
	}
	c.syncQuiet = time.AfterFunc(syncQuietPeriod, func() {
		c.finishSync(generation, model.SyncComplete, "")
	})
	c.syncMu.Unlock()
	c.publishSync(state)
}

func (c *Client) historyImportFailed(sync *events.HistorySync, _ error) {
	c.syncMu.Lock()
	if !c.syncEventRelevantLocked(sync) {
		c.syncMu.Unlock()
		return
	}
	generation := c.syncGeneration
	c.syncMu.Unlock()
	c.finishSync(generation, model.SyncFailed, "history import failed")
}

// syncEventRelevantLocked reports whether a chunk answers the active request.
// Unrelated bootstrap chunks are still imported but do not alter sync state.
func (c *Client) syncEventRelevantLocked(sync *events.HistorySync) bool {
	if c.syncActive == nil || sync == nil || sync.Data == nil {
		return false
	}
	if c.syncActive.Kind == model.SyncRecent {
		return sync.Data.GetSyncType() == waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND
	}
	if c.syncActive.Kind != model.SyncHistory || sync.Data.GetSyncType() != waHistorySync.HistorySync_ON_DEMAND {
		return false
	}
	for _, conv := range sync.Data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err != nil {
			continue
		}
		raw := jid.ToNonAD().String()
		if raw == c.syncActive.ChatJID {
			return true
		}
		if _, ok := c.syncAliases[raw]; ok {
			return true
		}
	}
	return false
}
