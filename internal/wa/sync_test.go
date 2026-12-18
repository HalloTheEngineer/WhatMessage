package wa

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

type recordingSink struct {
	states []model.SyncState
}

func (s *recordingSink) MessageStored(context.Context, model.Message, bool) {}
func (s *recordingSink) ChatStored(context.Context, model.Chat)             {}
func (s *recordingSink) SyncChanged(_ context.Context, state model.SyncState) {
	s.states = append(s.states, state)
}

func TestBuildRecentConversationsRequest(t *testing.T) {
	message := buildRecentConversationsRequest(5, 2)
	request := message.GetProtocolMessage().GetPeerDataOperationRequestMessage()
	if request.GetPeerDataOperationRequestType() != waE2E.PeerDataOperationRequestType_RECENT_CONVERSATIONS_ON_DEMAND_REQUEST {
		t.Fatalf("type = %v", request.GetPeerDataOperationRequestType())
	}
	recent := request.GetRecentConversationsOnDemandRequest()
	if recent.GetConversationCount() != 5 || recent.GetMessagesPerConversation() != 2 {
		t.Fatalf("request = %+v", recent)
	}
}

func TestSyncSingleFlightAndCompletion(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	if _, err := c.beginSync(model.SyncRecent, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.beginSync(model.SyncRecent, ""); !errors.Is(err, model.ErrSyncInProgress) {
		t.Fatalf("second begin error = %v", err)
	}
	sync := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND.Enum(),
		Progress: proto.Uint32(100),
	}}
	c.historyImported(sync, historyStats{chats: 2, messages: 3})
	if _, active := c.SyncSnapshot(); active {
		t.Fatal("sync remained active")
	}
	last := sink.states[len(sink.states)-1]
	if last.Status != model.SyncComplete || last.Progress != 100 || last.Chats != 2 || last.Messages != 3 {
		t.Fatalf("last state = %+v", last)
	}
}

func TestSyncHistoryIgnoresUnrelatedChunks(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	chat := "12345@s.whatsapp.net"
	if _, err := c.beginSync(model.SyncHistory, chat); err != nil {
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

func TestCancelSync(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	if _, err := c.beginSync(model.SyncRecent, ""); err != nil {
		t.Fatal(err)
	}
	c.CancelSync()
	last := sink.states[len(sink.states)-1]
	if last.Status != model.SyncCancelled || last.Message != "cancelled by user" {
		t.Fatalf("state = %+v", last)
	}
}

func TestSyncValidationWithoutConnection(t *testing.T) {
	c := &Client{}
	if _, err := c.SyncRecent(context.Background(), maxRecentConversations+1, 1); !errors.Is(err, model.ErrInvalidSyncRequest) {
		t.Fatalf("limit error = %v", err)
	}
	if _, err := c.SyncHistory(context.Background(), "12345@s.whatsapp.net", -1); !errors.Is(err, model.ErrInvalidSyncRequest) {
		t.Fatalf("negative page size error = %v", err)
	}
	if _, err := c.SyncRecent(context.Background(), 1, 1); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("connection error = %v", err)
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
