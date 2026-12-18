package store

import (
	"context"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestMergeChatAliasesPreservesLiveStateAndNewestPreview(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	canonical := "123@s.whatsapp.net"
	alias := "123@lid"
	now := time.Now().UTC()
	earlierMute := now.Add(time.Hour)
	laterMute := now.Add(2 * time.Hour)
	if err := s.UpsertChat(ctx, model.Chat{JID: canonical, Name: "Canonical name", Archived: true, MutedUntil: earlierMute}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ctx, model.Chat{JID: alias, Name: "Alias name", Pinned: true, MutedUntil: laterMute}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: canonical, ID: "old", Timestamp: now.Add(-time.Hour), FromMe: true, Read: true, Body: "older",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: alias, ID: "new", Timestamp: now, Body: "live", Payload: []byte{1, 2, 3},
	}); err != nil {
		t.Fatal(err)
	}
	merged, err := s.MergeChatAliases(ctx, map[string]string{alias: canonical})
	if err != nil || merged != 1 {
		t.Fatalf("merged = %d, err = %v", merged, err)
	}
	if _, found, err := s.Chat(ctx, alias); err != nil || found {
		t.Fatalf("alias remains: found=%v err=%v", found, err)
	}
	chat, found, err := s.Chat(ctx, canonical)
	if err != nil || !found {
		t.Fatalf("canonical chat: found=%v err=%v", found, err)
	}
	if chat.Name != "Canonical name" || !chat.Pinned || !chat.Archived || chat.UnreadCount != 1 || chat.MutedUntil.UnixMilli() != laterMute.UnixMilli() {
		t.Fatalf("merged chat state = %+v", chat)
	}
	if chat.LastMessageID != "new" || chat.LastMessagePreview != "live" {
		t.Fatalf("merged preview = %+v", chat)
	}
	page, err := s.Messages(ctx, canonical, "", 50)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("messages = %+v, err = %v", page, err)
	}
	msg, err := s.GetMessage(ctx, canonical, "new")
	if err != nil || msg.Read || string(msg.Payload) != string([]byte{1, 2, 3}) {
		t.Fatalf("live message = %+v, err = %v", msg, err)
	}
	merged, err = s.MergeChatAliases(ctx, map[string]string{alias: canonical})
	if err != nil || merged != 0 {
		t.Fatalf("second merge = %d, err = %v", merged, err)
	}
	chat, _, _ = s.Chat(ctx, canonical)
	if chat.UnreadCount != 1 || chat.LastMessageID != "new" {
		t.Fatalf("second merge changed chat: %+v", chat)
	}
}

func TestMergeChatAliasesDeduplicatesWithoutLosingUnread(t *testing.T) {
	tests := []struct {
		name          string
		canonicalRead bool
		aliasRead     bool
		wantUnread    int
	}{
		{name: "alias live unread", canonicalRead: true, aliasRead: false, wantUnread: 1},
		{name: "canonical live unread", canonicalRead: false, aliasRead: true, wantUnread: 1},
		{name: "both unread", canonicalRead: false, aliasRead: false, wantUnread: 1},
		{name: "both read", canonicalRead: true, aliasRead: true, wantUnread: 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s := testStore(t)
			ctx := context.Background()
			canonical := "123@s.whatsapp.net"
			alias := "123@lid"
			now := time.Now().UTC()
			if _, err := s.UpsertMessage(ctx, model.Message{
				ChatJID: canonical, ID: "shared", Timestamp: now, Body: "canonical", Read: test.canonicalRead,
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.UpsertMessage(ctx, model.Message{
				ChatJID: alias, ID: "shared", Timestamp: now, Body: "alias", Read: test.aliasRead,
				SenderName: "Sender", Payload: []byte{4, 5, 6},
			}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.MergeChatAliases(ctx, map[string]string{alias: canonical}); err != nil {
				t.Fatal(err)
			}
			page, err := s.Messages(ctx, canonical, "", 50)
			if err != nil || len(page.Messages) != 1 {
				t.Fatalf("messages = %+v, err = %v", page, err)
			}
			msg, err := s.GetMessage(ctx, canonical, "shared")
			if err != nil {
				t.Fatal(err)
			}
			if msg.Body != "canonical" || msg.SenderName != "Sender" || string(msg.Payload) != string([]byte{4, 5, 6}) {
				t.Fatalf("merged message = %+v", msg)
			}
			wantRead := test.canonicalRead && test.aliasRead
			if msg.Read != wantRead {
				t.Fatalf("read = %v, want %v", msg.Read, wantRead)
			}
			chat, _, _ := s.Chat(ctx, canonical)
			if chat.UnreadCount != test.wantUnread {
				t.Fatalf("unread = %d, want %d", chat.UnreadCount, test.wantUnread)
			}
		})
	}
}

func TestMergeChatAliasesCreatesMissingCanonicalChat(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	canonical := "123@s.whatsapp.net"
	alias := "123@lid"
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: alias, ID: "message", Timestamp: time.Now(), Body: "hello",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeChatAliases(ctx, map[string]string{alias: canonical}); err != nil {
		t.Fatal(err)
	}
	chat, found, err := s.Chat(ctx, canonical)
	if err != nil || !found || chat.UnreadCount != 1 || chat.LastMessageID != "message" {
		t.Fatalf("canonical = %+v, found=%v err=%v", chat, found, err)
	}
	if _, found, _ := s.Chat(ctx, alias); found {
		t.Fatal("alias remains")
	}
	if !chat.IsConversation || chat.LastActivityAt.IsZero() {
		t.Fatalf("canonical conversation metadata = %+v", chat)
	}
}

func TestMergeChatAliasesPreservesConversationActivity(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	canonical := "123@s.whatsapp.net"
	alias := "123@lid"
	older := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	newer := older.Add(2 * time.Hour)
	if err := s.UpsertChat(ctx, model.Chat{JID: canonical, Name: "Canonical", LastActivityAt: older}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertChat(ctx, model.Chat{JID: alias, Name: "Alias", IsConversation: true, LastActivityAt: newer}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MergeChatAliases(ctx, map[string]string{alias: canonical}); err != nil {
		t.Fatal(err)
	}
	chat, found, err := s.Chat(ctx, canonical)
	if err != nil || !found || !chat.IsConversation || !chat.LastActivityAt.Equal(newer) {
		t.Fatalf("merged conversation = %+v, found=%v err=%v", chat, found, err)
	}
}
