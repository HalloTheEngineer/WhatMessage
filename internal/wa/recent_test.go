package wa

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

func TestBuildRecentConversationsRequestIsMetadataOnly(t *testing.T) {
	message := buildRecentConversationsRequest(25)
	request := message.GetProtocolMessage().GetPeerDataOperationRequestMessage()
	if request.GetPeerDataOperationRequestType() != waE2E.PeerDataOperationRequestType_RECENT_CONVERSATIONS_ON_DEMAND_REQUEST {
		t.Fatalf("type = %v", request.GetPeerDataOperationRequestType())
	}
	recent := request.GetRecentConversationsOnDemandRequest()
	if recent.GetConversationCount() != 25 || recent.GetMessagesPerConversation() != 0 {
		t.Fatalf("request = %+v", recent)
	}
}

func TestSyncRecentCompletionAndTypeFiltering(t *testing.T) {
	sink := &recordingSink{}
	c := &Client{sink: sink, ctx: context.Background()}
	if _, _, err := c.beginSync(model.SyncRecent, ""); err != nil {
		t.Fatal(err)
	}
	defer c.CancelSync()
	wrong := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(), Progress: proto.Uint32(100),
	}}
	c.historyImported(wrong, historyStats{chats: 1})
	if _, active := c.SyncSnapshot(); !active {
		t.Fatal("wrong sync type completed recent request")
	}
	first := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND.Enum(), Progress: proto.Uint32(50),
	}}
	c.historyImported(first, historyStats{chats: 1})
	if state, active := c.SyncSnapshot(); !active || state.Progress != 50 || state.Chats != 1 {
		t.Fatalf("first chunk state = %+v, active=%v", state, active)
	}
	final := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND.Enum(), Progress: proto.Uint32(100),
	}}
	c.historyImported(final, historyStats{chats: 1})
	if _, active := c.SyncSnapshot(); active {
		t.Fatal("final chunk did not complete recent request")
	}
	last := sink.states[len(sink.states)-1]
	if last.Status != model.SyncComplete || last.Chats != 2 || last.Messages != 0 {
		t.Fatalf("last state = %+v", last)
	}
}

func TestImportRecentMetadataSkipsMessagesAndPreservesLiveState(t *testing.T) {
	ctx := context.Background()
	s, err := store.Open(ctx, t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sink := &recordingSink{}
	c := aliasTestClient()
	c.sink = sink
	c.incoming = make(chan *events.Message, 1)
	if _, _, err := c.beginSync(model.SyncRecent, ""); err != nil {
		t.Fatal(err)
	}
	defer c.CancelSync()
	w := &persistWorker{client: c, store: s, sink: sink}
	canonical := "123@s.whatsapp.net"
	alias := "999@lid"
	now := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: canonical, ID: "live", Timestamp: now, Body: "live", Payload: []byte{1, 2, 3},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ctx, model.Chat{JID: canonical, Name: "Saved contact", IsConversation: true}); err != nil {
		t.Fatal(err)
	}
	conv := &waHistorySync.Conversation{
		ID: proto.String(alias), Name: proto.String("Server name"),
		LastMsgTimestamp: proto.Uint64(uint64(now.Add(-time.Hour).Unix())),
		Messages: []*waHistorySync.HistorySyncMsg{{Message: &waWeb.WebMessageInfo{
			Key: &waCommon.MessageKey{
				RemoteJID: proto.String(alias), FromMe: proto.Bool(false), ID: proto.String("must-not-import"),
			},
			Message:          &waE2E.Message{Conversation: proto.String("must not import")},
			MessageTimestamp: proto.Uint64(uint64(now.Add(time.Minute).Unix())),
		}}},
	}
	sync := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType:      waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND.Enum(),
		Progress:      proto.Uint32(100),
		Conversations: []*waHistorySync.Conversation{conv},
	}}
	w.handleHistory(ctx, sync)
	last := sink.states[len(sink.states)-1]
	if last.Status != model.SyncComplete || last.Chats != 1 || last.Messages != 0 {
		t.Fatalf("sync state = %+v", last)
	}
	if sink.messageCalls != 0 || len(c.incoming) != 0 {
		t.Fatalf("recent import emitted messages or notifications: sink=%d queue=%d", sink.messageCalls, len(c.incoming))
	}
	page, err := s.Messages(ctx, canonical, "", 50)
	if err != nil || len(page.Messages) != 1 || page.Messages[0].ID != "live" {
		t.Fatalf("messages = %+v, %v", page, err)
	}
	chat, found, err := s.Chat(ctx, canonical)
	if err != nil || !found || !chat.IsConversation || chat.Name != "Saved contact" || chat.UnreadCount != 1 ||
		chat.LastMessageID != "live" || chat.LastActivityAt.UnixMilli() != now.UnixMilli() {
		t.Fatalf("chat = %+v, found=%v err=%v", chat, found, err)
	}
}

func TestHistoryActivityAcceptsSecondsAndMilliseconds(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	seconds := &waHistorySync.Conversation{LastMsgTimestamp: proto.Uint64(uint64(now.Unix()))}
	if got := historyActivity(seconds); !got.Equal(now) {
		t.Fatalf("seconds = %v, want %v", got, now)
	}
	millis := now.Add(time.Hour).Truncate(time.Millisecond)
	fallback := &waHistorySync.Conversation{ConversationTimestamp: proto.Uint64(uint64(millis.UnixMilli()))}
	if got := historyActivity(fallback); !got.Equal(millis) {
		t.Fatalf("milliseconds = %v, want %v", got, millis)
	}
}

func TestRecentImportRequiresExplicitRequest(t *testing.T) {
	c := &Client{ctx: context.Background()}
	recent := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_RECENT_CONVERSATIONS_ON_DEMAND.Enum(),
	}}
	if c.shouldImportHistory(recent) {
		t.Fatal("unsolicited recent chunk would be imported")
	}
	if _, _, err := c.beginSync(model.SyncHistory, "123@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if c.shouldImportHistory(recent) {
		t.Fatal("recent chunk would be imported during history sync")
	}
	c.CancelSync()
	if _, _, err := c.beginSync(model.SyncRecent, ""); err != nil {
		t.Fatal(err)
	}
	defer c.CancelSync()
	if !c.shouldImportHistory(recent) {
		t.Fatal("requested recent chunk would be ignored")
	}
	ordinary := &events.HistorySync{Data: &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(),
	}}
	if !c.shouldImportHistory(ordinary) {
		t.Fatal("ordinary history behavior changed")
	}
}

func TestSyncRecentValidation(t *testing.T) {
	c := &Client{}
	if _, err := c.SyncRecent(context.Background(), maxRecentConversations+1); !errors.Is(err, model.ErrInvalidSyncRequest) {
		t.Fatalf("limit error = %v", err)
	}
	if _, err := c.SyncRecent(context.Background(), 1); !errors.Is(err, model.ErrSyncUnavailable) {
		t.Fatalf("store error = %v", err)
	}
	s, err := store.Open(context.Background(), t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	c.messages = s
	if _, err := c.SyncRecent(context.Background(), 1); !errors.Is(err, model.ErrNotConnected) {
		t.Fatalf("connection error = %v", err)
	}
}
