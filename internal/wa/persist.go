package wa

import (
	"context"
	"sync"
	"time"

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

// persistJob is one unit of work for the storage worker.
type persistJob struct {
	evt     *events.Message
	history bool
}

// persistWorker serializes all message writes so unread counts and chat
// previews stay consistent. Notification work happens after the write.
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
				w.handle(ctx, job)
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (w *persistWorker) enqueue(evt *events.Message, history bool) bool {
	select {
	case w.jobs <- persistJob{evt: evt, history: history}:
		return true
	default:
		w.client.log.Warn().Msg("message persist queue is full; dropping a message")
		return false
	}
}

func (w *persistWorker) handle(ctx context.Context, job persistJob) {
	evt := job.evt
	if !storable(evt) {
		return
	}
	body := evtBody(evt)
	msg := MessageToModel(evt, body)
	msg.SenderName = w.client.senderName(evt.Info)

	// Resolve mentions for storage using the same local contact data as
	// notifications. Quoted previews are not part of the stored body.
	mentionCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	msg.Body = w.client.resolveMentions(mentionCtx, evt.Message, msg.Body, false)
	cancel()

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

	// History sync never creates notifications.
	if job.history {
		return
	}
	if inserted && !evt.Info.IsFromMe {
		w.client.enqueueNotification(evt)
	}
}

// evtBody extracts the raw body without the notification quote marker.
func evtBody(evt *events.Message) string {
	_, body := ExtractContent(evt.Message)
	return body
}

// importHistory persists one history-sync conversation in batches.
func (w *persistWorker) importHistory(ctx context.Context, sync *events.HistorySync) error {
	if sync == nil || sync.Data == nil {
		return nil
	}
	data := sync.Data
	for _, conv := range data.GetConversations() {
		jid, err := types.ParseJID(conv.GetID())
		if err != nil || jid.IsEmpty() {
			continue
		}
		jid = jid.ToNonAD()
		if jid == types.StatusBroadcastJID || jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer {
			continue
		}
		chat := model.Chat{
			JID:         jid.String(),
			Name:        conv.GetName(),
			IsGroup:     jid.Server == types.GroupServer,
			UnreadCount: int(conv.GetUnreadCount()),
			Archived:    conv.GetArchived(),
			Pinned:      conv.GetPinned() > 0,
			MutedUntil:  time.Unix(int64(conv.GetMuteEndTime()), 0).UTC(),
		}
		if chat.MutedUntil.Before(time.Now()) {
			chat.MutedUntil = time.Time{}
		}
		if err := w.store.UpsertChat(ctx, chat); err != nil {
			w.client.log.Warn().Err(err).Str("chat", jid.String()).Msg("failed to import chat metadata")
		}

		batch := make([]model.Message, 0, 200)
		flush := func() {
			if len(batch) == 0 {
				return
			}
			for _, msg := range batch {
				if _, err := w.store.UpsertMessage(ctx, msg); err != nil {
					w.client.log.Warn().Err(err).Str("chat", jid.String()).Msg("failed to import history message")
				}
			}
			batch = batch[:0]
		}
		for _, historyMsg := range conv.GetMessages() {
			evt, err := w.client.client.ParseWebMessage(jid, historyMsg.GetMessage())
			if err != nil || evt == nil || !storable(evt) {
				continue
			}
			msg := MessageToModel(evt, evtBody(evt))
			msg.SenderName = w.client.senderName(evt.Info)
			// History messages are already read on the primary device unless the
			// conversation unread count says otherwise; keep them read locally.
			msg.Read = true
			batch = append(batch, msg)
			if len(batch) >= 200 {
				flush()
			}
		}
		flush()
		if w.sink != nil {
			if stored, found, err := w.store.Chat(ctx, jid.String()); err == nil && found {
				w.sink.ChatStored(ctx, stored)
			}
		}
	}
	return nil
}
