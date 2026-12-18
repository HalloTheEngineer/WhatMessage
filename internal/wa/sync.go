package wa

import (
	"context"
	"errors"
	"fmt"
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
	syncResponseTimeout = 2 * time.Minute
	syncQuietPeriod     = 15 * time.Second

	maxRecentConversations = 25
	maxRecentMessages      = 3
	maxHistoryPageSize     = 50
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

func (c *Client) beginSync(kind model.SyncKind, chatJID string) (uint64, error) {
	c.syncMu.Lock()
	if c.syncActive != nil {
		c.syncMu.Unlock()
		return 0, model.ErrSyncInProgress
	}
	c.syncGeneration++
	generation := c.syncGeneration
	now := time.Now().UTC()
	state := model.SyncState{
		Kind: kind, ChatJID: chatJID, Status: model.SyncRunning,
		StartedAt: now, UpdatedAt: now,
	}
	c.syncActive = &state
	c.syncTimeout = time.AfterFunc(syncResponseTimeout, func() {
		c.finishSync(generation, model.SyncFailed, "timed out waiting for the phone")
	})
	c.syncMu.Unlock()
	c.publishSync(state)
	return generation, nil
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
	c.syncActive = nil
	return state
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
		Msg("history sync state")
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

// SyncRecent asks the primary phone for a small, bounded set of recent chats.
// The response arrives asynchronously as a HistorySync event.
func (c *Client) SyncRecent(ctx context.Context, conversations, messages uint32) (model.SyncState, error) {
	if conversations == 0 {
		conversations = maxRecentConversations
	}
	if messages == 0 {
		messages = 1
	}
	if conversations > maxRecentConversations || messages > maxRecentMessages {
		return model.SyncState{}, fmt.Errorf("%w: recent sync limits are %d chats and %d messages per chat", model.ErrInvalidSyncRequest, maxRecentConversations, maxRecentMessages)
	}
	if !c.IsConnected() {
		return model.SyncState{}, model.ErrNotConnected
	}
	generation, err := c.beginSync(model.SyncRecent, "")
	if err != nil {
		return model.SyncState{}, err
	}
	request := buildRecentConversationsRequest(conversations, messages)
	if _, err := c.client.SendPeerMessage(ctx, request); err != nil {
		c.log.Error().Err(err).Msg("recent conversations request failed")
		c.finishSync(generation, model.SyncFailed, "request could not be sent")
		return model.SyncState{}, fmt.Errorf("request recent conversations: %w", err)
	}
	state, _ := c.SyncSnapshot()
	return state, nil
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
		return model.SyncState{}, model.ErrNoHistoryAnchor
	}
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
	generation, err := c.beginSync(model.SyncHistory, chat.String())
	if err != nil {
		return model.SyncState{}, err
	}
	info := &types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat: chat, IsFromMe: oldest.FromMe, IsGroup: chat.Server == types.GroupServer,
		},
		ID:        types.MessageID(oldest.ID),
		Timestamp: oldest.Timestamp,
	}
	request := c.client.BuildHistorySyncRequest(info, count)
	if _, err := c.client.SendPeerMessage(ctx, request); err != nil {
		c.log.Error().Err(err).Msg("older history request failed")
		c.finishSync(generation, model.SyncFailed, "request could not be sent")
		return model.SyncState{}, fmt.Errorf("request older history: %w", err)
	}
	state, _ := c.SyncSnapshot()
	return state, nil
}

func buildRecentConversationsRequest(conversations, messages uint32) *waE2E.Message {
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
	expected := waHistorySync.HistorySync_ON_DEMAND
	if c.syncActive.Kind == model.SyncRecent {
		expected = waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND
	}
	if sync.Data.GetSyncType() != expected {
		return false
	}
	if c.syncActive.Kind == model.SyncRecent {
		return true
	}
	for _, conv := range sync.Data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err == nil && jid.ToNonAD().String() == c.syncActive.ChatJID {
			return true
		}
	}
	return false
}
