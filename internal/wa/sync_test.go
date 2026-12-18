package wa

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

type recordingSink struct {
	states       []model.SyncState
	messageCalls int
	chatCalls    int
}

func (s *recordingSink) MessageStored(context.Context, model.Message, bool) { s.messageCalls++ }
func (s *recordingSink) ChatStored(context.Context, model.Chat)             { s.chatCalls++ }
func (s *recordingSink) SyncChanged(_ context.Context, state model.SyncState) {
	s.states = append(s.states, state)
}

func TestSyncSingleFlightAndCompletion(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	chat := "12345@s.whatsapp.net"
	if _, _, err := c.beginSync(model.SyncHistory, chat); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.beginSync(model.SyncDirectory, ""); !errors.Is(err, model.ErrSyncInProgress) {
		t.Fatalf("second begin error = %v", err)
	}
	sync := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(),
		Progress: proto.Uint32(100),
		Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(chat)},
		},
	}}
	c.historyImported(sync, historyStats{chats: 1, messages: 3})
	if _, active := c.SyncSnapshot(); active {
		t.Fatal("sync remained active")
	}
	last := sink.states[len(sink.states)-1]
	if last.Status != model.SyncComplete || last.Progress != 100 || last.Chats != 1 || last.Messages != 3 {
		t.Fatalf("last state = %+v", last)
	}
}

func TestSyncHistoryIgnoresUnrelatedChunks(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	chat := "12345@s.whatsapp.net"
	if _, _, err := c.beginSync(model.SyncHistory, chat); err != nil {
		t.Fatal(err)
	}
	defer c.CancelSync()
	chunk := func(jid string, typ waHistorySync.HistorySync_HistorySyncType) *events.HistorySync {
		return &events.HistorySync{Data: &waHistorySync.HistorySync{
			SyncType: typ.Enum(), Progress: proto.Uint32(100),
			Conversations: []*waHistorySync.Conversation{{ID: proto.String(jid)}},
		}}
	}
	c.historyImported(chunk("other@s.whatsapp.net", waHistorySync.HistorySync_ON_DEMAND), historyStats{})
	if _, active := c.SyncSnapshot(); !active {
		t.Fatal("unrelated chat completed the request")
	}
	c.historyImported(chunk(chat, waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND), historyStats{})
	if _, active := c.SyncSnapshot(); !active {
		t.Fatal("wrong sync type completed the request")
	}
	c.historyImported(chunk(chat, waHistorySync.HistorySync_ON_DEMAND), historyStats{messages: 4})
	if _, active := c.SyncSnapshot(); active {
		t.Fatal("matching chunk did not complete the request")
	}
}

func TestSyncHistoryMatchesAddressAlias(t *testing.T) {
	c := &Client{sink: &recordingSink{}, ctx: context.Background()}
	canonical := "123@s.whatsapp.net"
	alias := "999@lid"
	generation, _, err := c.beginSync(model.SyncHistory, canonical)
	if err != nil {
		t.Fatal(err)
	}
	c.setSyncAliases(generation, map[string]struct{}{canonical: {}, alias: {}})
	c.historyImported(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(),
		Progress: proto.Uint32(100),
		Conversations: []*waHistorySync.Conversation{
			{ID: proto.String(alias)},
		},
	}}, historyStats{messages: 2})
	if _, active := c.SyncSnapshot(); active {
		t.Fatal("alias response did not complete the request")
	}
}

func TestCancelSync(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	_, syncCtx, err := c.beginSync(model.SyncDirectory, "")
	if err != nil {
		t.Fatal(err)
	}
	c.CancelSync()
	if !errors.Is(syncCtx.Err(), context.Canceled) {
		t.Fatalf("sync context error = %v", syncCtx.Err())
	}
	last := sink.states[len(sink.states)-1]
	if last.Status != model.SyncCancelled || last.Message != "cancelled by user" {
		t.Fatalf("state = %+v", last)
	}
}

func TestDirectorySyncIgnoresHistoryChunks(t *testing.T) {
	c := &Client{sink: &recordingSink{}, ctx: context.Background()}
	if _, _, err := c.beginSync(model.SyncDirectory, ""); err != nil {
		t.Fatal(err)
	}
	defer c.CancelSync()
	c.historyImported(&events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(),
		Progress: proto.Uint32(100),
	}}, historyStats{chats: 1, messages: 1})
	if _, active := c.SyncSnapshot(); !active {
		t.Fatal("history chunk completed directory sync")
	}
}

func TestSyncValidationWithoutConnection(t *testing.T) {
	c := &Client{}
	if _, err := c.SyncDirectory(context.Background()); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("connection error = %v", err)
	}
	if _, err := c.SyncHistory(context.Background(), "12345@s.whatsapp.net", -1); !errors.Is(err, model.ErrInvalidSyncRequest) {
		t.Fatalf("negative page size error = %v", err)
	}
	s, err := store.Open(context.Background(), t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c.messages = s
	if _, err := c.SyncHistory(context.Background(), "12345@s.whatsapp.net", 50); !errors.Is(err, model.ErrNoHistoryAnchor) {
		t.Fatalf("anchor error = %v", err)
	}
}

func TestBuildDirectoryChats(t *testing.T) {
	created := time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC)
	contacts := map[types.JID][]types.ContactInfo{
		types.NewJID("123", types.DefaultUserServer): {{
			FullName: " Saved name ", PushName: "Push name",
		}, {PushName: "Alias push name"}},
		types.NewJID("456", types.HiddenUserServer): {{
			PushName: "LID name",
		}},
		types.NewJID("789", types.LegacyUserServer): {{
			FirstName: "Legacy",
		}},
		types.StatusBroadcastJID: {{PushName: "Status"}},
	}
	groups := []*types.GroupInfo{
		{
			JID:          types.NewJID("group", types.GroupServer),
			GroupName:    types.GroupName{Name: " Team "},
			GroupCreated: created,
		},
		nil,
		{JID: types.StatusBroadcastJID},
	}
	chats := buildDirectoryChats(contacts, groups)
	if len(chats) != 4 {
		t.Fatalf("chats = %+v", chats)
	}
	wantJIDs := []string{
		"123@s.whatsapp.net", "456@lid", "789@s.whatsapp.net", "group@g.us",
	}
	for i, want := range wantJIDs {
		if chats[i].JID != want {
			t.Fatalf("chat %d JID = %q, want %q", i, chats[i].JID, want)
		}
	}
	if chats[0].Name != "Saved name" || chats[0].Phone != "123" {
		t.Fatalf("saved contact = %+v", chats[0])
	}
	if chats[1].Name != "LID name" || chats[1].Phone != "" {
		t.Fatalf("LID contact = %+v", chats[1])
	}
	if chats[2].Name != "Legacy" || chats[2].Phone != "789" {
		t.Fatalf("legacy contact = %+v", chats[2])
	}
	if chats[3].Name != "Team" || !chats[3].IsGroup || !chats[3].CreatedAt.Equal(created) {
		t.Fatalf("group = %+v", chats[3])
	}
}

func TestPersistQueueAppliesBackpressure(t *testing.T) {
	w := &persistWorker{jobs: make(chan persistJob, 1)}
	w.jobs <- persistJob{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- w.enqueue(ctx, &events.Message{}) }()
	select {
	case <-done:
		t.Fatal("enqueue returned while the queue was full")
	case <-time.After(20 * time.Millisecond):
	}
	<-w.jobs
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("enqueue failed after capacity became available")
		}
	case <-time.After(time.Second):
		t.Fatal("enqueue remained blocked")
	}
}
