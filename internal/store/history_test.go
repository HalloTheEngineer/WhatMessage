package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestFirstMessageUpdatesPreview(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	ts := time.Now().UTC().Truncate(time.Millisecond)
	msg := model.Message{ChatJID: "1@s.whatsapp.net", ID: "m1", SenderName: "Alice", Timestamp: ts, Body: "hello" + string(rune(10)) + "world"}
	if _, err := s.UpsertMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	chat, found, err := s.Chat(ctx, msg.ChatJID)
	if err != nil || !found {
		t.Fatalf("Chat = %v, %v", found, err)
	}
	if chat.LastMessageID != "m1" || chat.LastMessagePreview != "hello world" {
		t.Fatalf("preview = %+v", chat)
	}
	if !chat.LastMessageAt.Equal(ts) {
		t.Fatalf("last message time = %s, want %s", chat.LastMessageAt, ts)
	}
	if !chat.MutedUntil.IsZero() {
		t.Fatalf("zero mute time did not round trip: %s", chat.MutedUntil)
	}
}

func TestHistoryDoesNotOverwriteLiveState(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	ts := time.Now().UTC().Truncate(time.Millisecond)
	live := model.Message{
		ChatJID: "1@s.whatsapp.net", ID: "new", SenderName: "Alice", Timestamp: ts,
		Body: "new body", Read: false,
	}
	if _, err := s.UpsertMessage(ctx, live); err != nil {
		t.Fatal(err)
	}
	if err := s.ImportChat(ctx, model.Chat{
		JID: live.ChatJID, Name: "History name", UnreadCount: 99, Archived: true, Pinned: true,
	}); err != nil {
		t.Fatal(err)
	}
	inserted, err := s.UpsertMessages(ctx, []model.Message{
		{ChatJID: live.ChatJID, ID: "new", Timestamp: ts.Add(-time.Hour), Body: "old body", Read: true, Payload: []byte("payload"), SenderName: "History sender"},
		{ChatJID: live.ChatJID, ID: "old", Timestamp: ts.Add(-time.Hour), Body: "older", Read: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if inserted != 1 {
		t.Fatalf("inserted = %d, want 1", inserted)
	}
	got, err := s.GetMessage(ctx, live.ChatJID, "new")
	if err != nil {
		t.Fatal(err)
	}
	if got.Body != "new body" || got.Read || got.SenderName != "Alice" {
		t.Fatalf("live message was overwritten: %+v", got)
	}
	if string(got.Payload) != "payload" {
		t.Fatalf("missing payload was not filled: %q", got.Payload)
	}
	chat, _, _ := s.Chat(ctx, live.ChatJID)
	if chat.UnreadCount != 1 || chat.Archived || chat.Pinned || chat.LastMessageID != "new" {
		t.Fatalf("history changed newer chat state: %+v", chat)
	}
}

func TestImportChatInitialUnreadIsPreserved(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	chat := model.Chat{JID: "1@s.whatsapp.net", Name: "Alice", UnreadCount: 4}
	if err := s.ImportChat(ctx, chat); err != nil {
		t.Fatal(err)
	}
	chat.UnreadCount = 9
	chat.Name = "Older name"
	if err := s.ImportChat(ctx, chat); err != nil {
		t.Fatal(err)
	}
	got, _, _ := s.Chat(ctx, chat.JID)
	if got.UnreadCount != 4 || got.Name != "Alice" {
		t.Fatalf("chat = %+v", got)
	}
}

func TestPayloadRoundTripAndRevoke(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	msg := model.Message{
		ChatJID: "1@s.whatsapp.net", ID: "m1", Timestamp: time.Now(), Body: "secret",
		QuoteBody: "quoted", Payload: []byte{1, 2, 3},
	}
	if _, err := s.UpsertMessage(ctx, msg); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMessage(ctx, msg.ChatJID, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Payload) != string(msg.Payload) {
		t.Fatalf("payload = %v", got.Payload)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "payload") || strings.Contains(string(raw), "AQID") {
		t.Fatalf("private payload leaked into JSON: %s", raw)
	}
	if err := s.SetRevoked(ctx, msg.ChatJID, msg.ID); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetMessage(ctx, msg.ChatJID, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Revoked || got.Body != "" || got.QuoteBody != "" || got.Payload != nil {
		t.Fatalf("revoked message retained content: %+v", got)
	}
}

func TestOldestMessage(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	ts := time.Now().UTC()
	for _, msg := range []model.Message{
		{ChatJID: "1@s.whatsapp.net", ID: "b", Timestamp: ts},
		{ChatJID: "1@s.whatsapp.net", ID: "a", Timestamp: ts.Add(-time.Hour)},
		{ChatJID: "1@s.whatsapp.net", ID: "c", Timestamp: ts.Add(time.Hour)},
	} {
		if _, err := s.UpsertMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
	}
	oldest, err := s.OldestMessage(ctx, "1@s.whatsapp.net")
	if err != nil {
		t.Fatal(err)
	}
	if oldest.ID != "a" {
		t.Fatalf("oldest = %q", oldest.ID)
	}
	if _, err := s.OldestMessage(ctx, "missing@s.whatsapp.net"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing oldest error = %v", err)
	}
}
