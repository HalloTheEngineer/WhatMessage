package wa

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

// MessageSink receives stored messages for live UI updates and notifications.
type MessageSink interface {
	MessageStored(ctx context.Context, msg model.Message, inserted bool)
	ChatStored(ctx context.Context, chat model.Chat)
}

// SyncSink receives history request lifecycle updates.
type SyncSink interface {
	SyncChanged(ctx context.Context, state model.SyncState)
}

// persistJob is one unit of work for the ordered storage worker.
type persistJob struct {
	evt     *events.Message
	history *events.HistorySync
}

type historyStats struct {
	chats    int
	messages int
}

// persistWorker serializes all message and history writes so unread counts,
// previews, and chunk ordering stay consistent.
type persistWorker struct {
	client *Client
	store  *store.Store
	sink   MessageSink
	jobs   chan persistJob
	wg     sync.WaitGroup
}

func newPersistWorker(c *Client, s *store.Store, sink MessageSink) *persistWorker {
	return &persistWorker{
		client: c,
		store:  s,
		sink:   sink,
		jobs:   make(chan persistJob, 1024),
	}
}

func (w *persistWorker) start(ctx context.Context) {
	w.wg.Add(1)
	go func() {
		defer w.wg.Done()
		for {
			select {
			case job := <-w.jobs:
				if job.history != nil {
					w.handleHistory(ctx, job.history)
				} else {
					w.handle(ctx, job.evt)
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

// enqueue applies backpressure instead of silently dropping messages when the
// bounded queue is full. WhatsApp event delivery resumes as the worker drains.
func (w *persistWorker) enqueue(ctx context.Context, evt *events.Message) bool {
	select {
	case w.jobs <- persistJob{evt: evt}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *persistWorker) enqueueHistory(ctx context.Context, sync *events.HistorySync) bool {
	select {
	case w.jobs <- persistJob{history: sync}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (w *persistWorker) handle(ctx context.Context, evt *events.Message) {
	if !storable(evt) {
		return
	}
	body := evtBody(evt)
	msg, err := MessageToModel(evt, body)
	if err != nil {
		w.client.log.Error().Err(err).Msg("failed to map message for storage")
		return
	}
	msg.SenderName = w.client.senderName(evt.Info)

	// Resolve mentions for storage using the same local contact data as
	// notifications. Quoted previews are not part of the stored body.
	mentionCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	msg.Body = w.client.resolveMentions(mentionCtx, evt.Message, msg.Body, false)
	cancel()
	w.client.canonicalMessageJIDs(ctx, &msg)

	inserted, err := w.store.UpsertMessage(ctx, msg)
	if err != nil {
		w.client.log.Error().Err(err).Str("chat", msg.ChatJID).Msg("failed to store message")
		return
	}
	if w.sink != nil {
		w.sink.MessageStored(ctx, msg, inserted)
	}
	chat, found, err := w.store.Chat(ctx, msg.ChatJID)
	if err == nil && found && w.sink != nil {
		w.sink.ChatStored(ctx, chat)
	}

	if inserted && !evt.Info.IsFromMe {
		w.client.enqueueNotification(evt)
	}
}

func (w *persistWorker) handleHistory(ctx context.Context, sync *events.HistorySync) {
	stats, err := w.importHistory(ctx, sync)
	if err != nil {
		w.client.log.Error().Err(err).Msg("history import failed")
		w.client.historyImportFailed(sync, err)
		return
	}
	w.client.historyImported(sync, stats)
}

// evtBody extracts the raw body without the notification quote marker.
func evtBody(evt *events.Message) string {
	_, body := ExtractContent(evt.Message)
	return body
}

// importRecentMetadata stores only conversation membership, names, and activity.
// Message bodies, unread counts, previews, and local flags are never imported.
func (w *persistWorker) importRecentMetadata(ctx context.Context, sync *events.HistorySync) (historyStats, error) {
	var stats historyStats
	for _, conv := range sync.Data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err != nil || jid.IsEmpty() {
			continue
		}
		jid = w.client.canonicalJID(ctx, jid.ToNonAD())
		if jid == types.StatusBroadcastJID || jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer {
			continue
		}
		name := conv.GetName()
		if name == "" {
			name = conv.GetDisplayName()
		}
		if name == "" {
			existing, found, err := w.store.Chat(ctx, jid.String())
			if err != nil {
				return stats, fmt.Errorf("load conversation name: %w", err)
			}
			if !found || existing.Name == "" {
				name = displayJID(jid)
			}
		}
		chat := model.Chat{
			JID: jid.String(), Name: name, IsGroup: jid.Server == types.GroupServer,
			IsConversation: true, LastActivityAt: historyActivity(conv),
		}
		if !chat.IsGroup {
			chat.Phone = jid.User
		}
		stored, err := w.store.UpsertRecentChats(ctx, []model.Chat{chat})
		if err != nil {
			return stats, fmt.Errorf("import recent conversation: %w", err)
		}
		stats.chats++
		if w.sink != nil && len(stored) == 1 {
			w.sink.ChatStored(ctx, stored[0])
		}
	}
	return stats, nil
}

func historyActivity(conv *waHistorySync.Conversation) time.Time {
	value := conv.GetLastMsgTimestamp()
	if value == 0 {
		value = conv.GetConversationTimestamp()
	}
	if value == 0 {
		return time.Time{}
	}
	// Phone payloads have used both seconds and milliseconds for these fields.
	if value >= 100_000_000_000 {
		return time.UnixMilli(int64(value)).UTC()
	}
	return time.Unix(int64(value), 0).UTC()
}

// importHistory persists one history-sync chunk in batches. It never creates
// notifications and never overwrites newer live messages or local unread state.
func (w *persistWorker) importHistory(ctx context.Context, sync *events.HistorySync) (historyStats, error) {
	var stats historyStats
	if sync == nil || sync.Data == nil {
		return stats, nil
	}
	if sync.Data.GetSyncType() == waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND {
		return w.importRecentMetadata(ctx, sync)
	}
	for _, conv := range sync.Data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err != nil || jid.IsEmpty() {
			continue
		}
		jid = w.client.canonicalJID(ctx, jid.ToNonAD())
		if jid == types.StatusBroadcastJID || jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer {
			continue
		}
		name := conv.GetName()
		if name == "" {
			name = conv.GetDisplayName()
		}
		chat := model.Chat{
			JID:         jid.String(),
			Name:        name,
			IsGroup:     jid.Server == types.GroupServer,
			UnreadCount: int(conv.GetUnreadCount()),
			Archived:    conv.GetArchived(),
			Pinned:      conv.GetPinned() > 0,
			MutedUntil:  time.Unix(int64(conv.GetMuteEndTime()), 0).UTC(),
		}
		if !chat.IsGroup {
			chat.Phone = jid.User
		}
		if chat.MutedUntil.Before(time.Now()) {
			chat.MutedUntil = time.Time{}
		}
		if err := w.store.ImportChat(ctx, chat); err != nil {
			return stats, fmt.Errorf("import chat metadata: %w", err)
		}
		stats.chats++

		mentionCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		batch := make([]model.Message, 0, 200)
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			inserted, err := w.store.UpsertMessages(ctx, batch)
			if err != nil {
				return err
			}
			stats.messages += inserted
			batch = batch[:0]
			return nil
		}
		for _, historyMsg := range conv.GetMessages() {
			evt, err := w.client.client.ParseWebMessage(jid, historyMsg.GetMessage())
			if err != nil || evt == nil || !storable(evt) {
				continue
			}
			msg, err := MessageToModel(evt, evtBody(evt))
			if err != nil {
				cancel()
				return stats, err
			}
			msg.SenderName = w.client.senderName(evt.Info)
			msg.Body = w.client.resolveMentions(mentionCtx, evt.Message, msg.Body, false)
			w.client.canonicalMessageJIDs(ctx, &msg)
			// Newly imported messages are locally read. Existing live messages
			// keep their state because history upserts are insert-only.
			msg.Read = true
			batch = append(batch, msg)
			if len(batch) >= 200 {
				if err := flush(); err != nil {
					cancel()
					return stats, fmt.Errorf("import history batch: %w", err)
				}
			}
		}
		if err := flush(); err != nil {
			cancel()
			return stats, fmt.Errorf("import history batch: %w", err)
		}
		cancel()
		if w.sink != nil {
			if stored, found, err := w.store.Chat(ctx, jid.String()); err == nil && found {
				w.sink.ChatStored(ctx, stored)
			}
		}
	}
	return stats, nil
}
