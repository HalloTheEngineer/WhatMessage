package control

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

type fakeMessenger struct {
	sent                []string
	replies             []string
	sendErr             error
	syncErr             error
	connected           bool
	directoryCalls      int
	recentCalls         int
	recentConversations uint32
	historyChat         string
	historyCount        int
	cancelled           int
	canonicalMap        map[string]string
}

func (f *fakeMessenger) SendText(ctx context.Context, jid, text, replyTo string) (string, error) {
	if f.sendErr != nil {
		return "", f.sendErr
	}
	f.sent = append(f.sent, jid+":"+text)
	f.replies = append(f.replies, replyTo)
	return "test-message-id", nil
}
func (f *fakeMessenger) CanonicalChat(ctx context.Context, raw string) (string, error) {
	if canonical, ok := f.canonicalMap[raw]; ok {
		return canonical, nil
	}
	return raw, nil
}

func (f *fakeMessenger) SyncRecent(ctx context.Context, conversations uint32) (model.SyncState, error) {
	f.recentCalls++
	f.recentConversations = conversations
	return model.SyncState{Kind: model.SyncRecent, Status: model.SyncRunning}, f.syncErr
}

func (f *fakeMessenger) SyncDirectory(ctx context.Context) (model.SyncState, error) {
	f.directoryCalls++
	return model.SyncState{Kind: model.SyncDirectory, Status: model.SyncRunning}, f.syncErr
}
func (f *fakeMessenger) SyncHistory(ctx context.Context, chat string, count int) (model.SyncState, error) {
	f.historyChat = chat
	f.historyCount = count
	return model.SyncState{Kind: model.SyncHistory, ChatJID: chat, Status: model.SyncRunning}, f.syncErr
}
func (f *fakeMessenger) CancelSync()       { f.cancelled++ }
func (f *fakeMessenger) IsConnected() bool { return f.connected }

func testServer(t *testing.T, sources ...Messenger) (*Server, *store.Store, *fakeMessenger, string) {
	t.Helper()
	st, err := store.Open(context.Background(), t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	msg := &fakeMessenger{connected: true}
	var messenger Messenger = msg
	if len(sources) > 0 {
		messenger = sources[0]
	}
	srv := New(st, messenger, nil)
	socket := t.TempDir() + "/control.sock"
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = srv.Serve(ctx, socket) }()
	// Wait for the socket to appear.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.Dial("unix", socket)
		if err == nil {
			_ = conn.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return srv, st, msg, socket
}

func TestHealthAndChats(t *testing.T) {
	_, st, _, socket := testServer(t)
	ctx := context.Background()
	if err := st.UpsertChat(ctx, model.Chat{JID: "1@s.whatsapp.net", Name: "Alice", IsConversation: true, UnreadCount: 2}); err != nil {
		t.Fatal(err)
	}
	client := ipc.NewClient(socket)
	health, err := client.Health(ctx)
	if err != nil {
		t.Fatalf("Health: %v", err)
	}
	if health.APIVersion != ipc.APIVersion || !health.Connection.Connected {
		t.Fatalf("health = %+v", health)
	}
	chats, err := client.Chats(ctx, "", nil, 0, 0)
	if err != nil {
		t.Fatalf("Chats: %v", err)
	}
	if len(chats) != 1 || chats[0].Name != "Alice" {
		t.Fatalf("chats = %+v", chats)
	}
}

func TestMessagesAndPagination(t *testing.T) {
	_, st, _, socket := testServer(t)
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		if _, err := st.UpsertMessage(ctx, model.Message{ChatJID: "1@s.whatsapp.net", ID: id, Timestamp: time.Now(), Body: id}); err != nil {
			t.Fatal(err)
		}
	}
	client := ipc.NewClient(socket)
	page, err := client.Messages(ctx, "1@s.whatsapp.net", "", 2)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(page.Messages) != 2 || !page.HasOlder {
		t.Fatalf("page = %+v", page)
	}
}

func TestSendValidation(t *testing.T) {
	_, _, messenger, socket := testServer(t)
	client := ipc.NewClient(socket)
	ctx := context.Background()
	if _, err := client.Send(ctx, "", "hello", ""); err == nil {
		t.Fatal("expected error for empty chat")
	}
	if _, err := client.Send(ctx, "1@s.whatsapp.net", "", ""); err == nil {
		t.Fatal("expected error for empty text")
	}
	if _, err := client.Send(ctx, "1@s.whatsapp.net", "hello", ""); err != nil {
		t.Fatalf("Send: %v", err)
	}
	if len(messenger.sent) != 1 {
		t.Fatalf("sent = %v", messenger.sent)
	}
}

func TestMarkRead(t *testing.T) {
	_, st, _, socket := testServer(t)
	ctx := context.Background()
	if err := st.UpsertChat(ctx, model.Chat{JID: "1@s.whatsapp.net", Name: "Alice", UnreadCount: 5}); err != nil {
		t.Fatal(err)
	}
	client := ipc.NewClient(socket)
	if err := client.MarkRead(ctx, "1@s.whatsapp.net"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}
	chat, _, _ := st.Chat(ctx, "1@s.whatsapp.net")
	if chat.UnreadCount != 0 {
		t.Fatalf("unread = %d", chat.UnreadCount)
	}
	if err := client.MarkRead(ctx, "missing@s.whatsapp.net"); err == nil {
		t.Fatal("expected not found error")
	}
}

func TestEventsStream(t *testing.T) {
	srv, st, _, socket := testServer(t)
	ctx := context.Background()
	if err := st.UpsertChat(ctx, model.Chat{JID: "1@s.whatsapp.net", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	client := ipc.NewClient(socket)
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	events, errs := client.Events(streamCtx)

	// Wait for the initial connection event.
	select {
	case evt := <-events:
		if evt.Type != model.EventConnection {
			t.Fatalf("first event = %s", evt.Type)
		}
	case err := <-errs:
		t.Fatalf("events error: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for connection event")
	}

	srv.Publish(model.NewEvent(model.EventChat, model.Chat{JID: "1@s.whatsapp.net", Name: "Alice"}))
	select {
	case evt := <-events:
		if evt.Type != model.EventChat {
			t.Fatalf("event = %s", evt.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for chat event")
	}
}

func TestSlowSubscriberDropped(t *testing.T) {
	srv, _, _, _ := testServer(t)
	// Fill a subscriber channel without reading, then publish more than the
	// buffer; the server must drop it rather than block.
	ch := make(chan model.Event, 1)
	srv.mu.Lock()
	srv.subscribers[ch] = struct{}{}
	srv.mu.Unlock()
	ch <- model.Event{Type: model.EventChat}
	done := make(chan struct{})
	go func() {
		for i := 0; i < 10; i++ {
			srv.Publish(model.NewEvent(model.EventMessage, model.Message{}))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked on a slow subscriber")
	}
}

func TestSSERoundTrip(t *testing.T) {
	// Ensure JSON decoding of an event payload works as the SSE client expects.
	var evt model.Event
	payload := `{"type":"chat.upsert","data":{"jid":"1@s.whatsapp.net"}}`
	if err := json.Unmarshal([]byte(payload), &evt); err != nil {
		t.Fatal(err)
	}
	if evt.Type != model.EventChat {
		t.Fatalf("type = %s", evt.Type)
	}
}
