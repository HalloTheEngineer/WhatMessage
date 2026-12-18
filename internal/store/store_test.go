package store

import (
	"context"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestUpsertMessageIdempotent(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	msg := model.Message{
		ChatJID: "123@s.whatsapp.net", ID: "m1", SenderName: "Alice",
		Timestamp: time.Now().UTC(), Kind: model.KindText, Body: "hello",
	}
	inserted, err := s.UpsertMessage(ctx, msg)
	if err != nil || !inserted {
		t.Fatalf("first upsert = %v, %v", inserted, err)
	}
	// Replaying the same event must not duplicate or increment unread again.
	inserted, err = s.UpsertMessage(ctx, msg)
	if err != nil || inserted {
		t.Fatalf("replay upsert = %v, %v", inserted, err)
	}
	chat, found, err := s.Chat(ctx, msg.ChatJID)
	if err != nil || !found {
		t.Fatalf("Chat = %v, %v", found, err)
	}
	if chat.UnreadCount != 1 {
		t.Fatalf("unread = %d, want 1", chat.UnreadCount)
	}
	page, err := s.Messages(ctx, msg.ChatJID, "", 50)
	if err != nil {
		t.Fatalf("Messages: %v", err)
	}
	if len(page.Messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(page.Messages))
	}
}

func TestOutgoingDoesNotIncrementUnread(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	msg := model.Message{ChatJID: "g@g.us", ID: "m2", FromMe: true, Timestamp: time.Now(), Body: "mine"}
	if _, err := s.UpsertMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	chat, _, _ := s.Chat(ctx, msg.ChatJID)
	if chat.UnreadCount != 0 {
		t.Fatalf("unread = %d, want 0", chat.UnreadCount)
	}
}

func TestPaginationStableWithDuplicateTimestamps(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	ts := time.Now().UTC().Truncate(time.Millisecond)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if _, err := s.UpsertMessage(ctx, model.Message{ChatJID: "c@g.us", ID: id, Timestamp: ts, Body: id}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := s.Messages(ctx, "c@g.us", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Messages) != 2 || !first.HasOlder || first.Before == "" {
		t.Fatalf("first page = %+v", first)
	}
	second, err := s.Messages(ctx, "c@g.us", first.Before, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Messages) != 2 {
		t.Fatalf("second page = %d messages", len(second.Messages))
	}
	seen := map[string]bool{}
	for _, m := range append(first.Messages, second.Messages...) {
		if seen[m.ID] {
			t.Fatalf("duplicate message %q across pages", m.ID)
		}
		seen[m.ID] = true
	}
	third, err := s.Messages(ctx, "c@g.us", second.Before, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Messages) != 1 || third.HasOlder {
		t.Fatalf("third page = %+v", third)
	}
}

func TestChatFilterAndMarkRead(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	archived := true
	for _, c := range []model.Chat{
		{JID: "1@s.whatsapp.net", Name: "Alice", IsConversation: true, UnreadCount: 3},
		{JID: "2@g.us", Name: "Team", IsGroup: true, IsConversation: true, Archived: true},
	} {
		if err := s.UpsertChat(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.Chats(ctx, ChatFilter{})
	if err != nil || len(all) != 2 {
		t.Fatalf("Chats = %d, %v", len(all), err)
	}
	onlyArchived, err := s.Chats(ctx, ChatFilter{Archived: &archived})
	if err != nil || len(onlyArchived) != 1 || onlyArchived[0].JID != "2@g.us" {
		t.Fatalf("archived filter = %+v, %v", onlyArchived, err)
	}
	byName, err := s.Chats(ctx, ChatFilter{Query: "ali"})
	if err != nil || len(byName) != 1 || byName[0].Name != "Alice" {
		t.Fatalf("query filter = %+v, %v", byName, err)
	}
	if err := s.MarkRead(ctx, "1@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	chat, _, _ := s.Chat(ctx, "1@s.whatsapp.net")
	if chat.UnreadCount != 0 {
		t.Fatalf("unread after MarkRead = %d", chat.UnreadCount)
	}
}

func TestCursorRoundTrip(t *testing.T) {
	cursor := model.Cursor{Timestamp: time.UnixMilli(1700000000123).UTC(), ID: "ABC123"}
	encoded := EncodeCursor(cursor)
	decoded, err := DecodeCursor(encoded)
	if err != nil {
		t.Fatalf("DecodeCursor: %v", err)
	}
	if !decoded.Timestamp.Equal(cursor.Timestamp) || decoded.ID != cursor.ID {
		t.Fatalf("round trip = %+v, want %+v", decoded, cursor)
	}
	if _, err := DecodeCursor("bad"); err == nil {
		t.Fatal("expected error for malformed cursor")
	}
}

func TestUpsertChatKeepsNonEmptyName(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	if err := s.UpsertChat(ctx, model.Chat{JID: "1@s.whatsapp.net", Name: "Saved Name"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ctx, model.Chat{JID: "1@s.whatsapp.net", Name: ""}); err != nil {
		t.Fatal(err)
	}
	chat, _, _ := s.Chat(ctx, "1@s.whatsapp.net")
	if chat.Name != "Saved Name" {
		t.Fatalf("name = %q, want Saved Name", chat.Name)
	}
}
