package store

import (
	"context"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestMessagePromotesDirectoryChatWithoutLoweringActivity(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	jid := "123@s.whatsapp.net"
	now := time.Now().UTC().Truncate(time.Millisecond)
	if _, err := s.UpsertDirectoryChats(ctx, []model.Chat{{JID: jid, Name: "Saved contact"}}); err != nil {
		t.Fatal(err)
	}
	chats, err := s.Chats(ctx, ChatFilter{})
	if err != nil || len(chats) != 0 {
		t.Fatalf("default chats = %+v, %v", chats, err)
	}
	all, err := s.Chats(ctx, ChatFilter{IncludeDirectory: true})
	if err != nil || len(all) != 1 || all[0].IsConversation {
		t.Fatalf("directory chats = %+v, %v", all, err)
	}
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: jid, ID: "live", Timestamp: now, FromMe: true, Read: true, Body: "live",
	}); err != nil {
		t.Fatal(err)
	}
	chat, found, err := s.Chat(ctx, jid)
	if err != nil || !found || !chat.IsConversation || chat.LastActivityAt.UnixMilli() != now.UnixMilli() {
		t.Fatalf("promoted chat = %+v, found=%v err=%v", chat, found, err)
	}
	recentActivity := now.Add(time.Hour)
	if _, err := s.UpsertRecentChats(ctx, []model.Chat{{
		JID: jid, Name: "Server name", IsConversation: true, LastActivityAt: recentActivity,
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: jid, ID: "older", Timestamp: now.Add(-time.Hour), FromMe: true, Read: true, Body: "older",
	}); err != nil {
		t.Fatal(err)
	}
	chat, _, _ = s.Chat(ctx, jid)
	if chat.LastActivityAt.UnixMilli() != recentActivity.UnixMilli() || chat.LastMessageID != "live" {
		t.Fatalf("activity or preview moved backwards: %+v", chat)
	}
}

func TestRecentMetadataPreservesLocalState(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	jid := "123@s.whatsapp.net"
	now := time.Now().UTC().Truncate(time.Millisecond)
	muted := now.Add(2 * time.Hour)
	if err := s.UpsertChat(ctx, model.Chat{
		JID: jid, Name: "Local name", IsConversation: true, Pinned: true, Archived: true, MutedUntil: muted,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: jid, ID: "live", Timestamp: now, Body: "local preview", Payload: []byte{1, 2, 3},
	}); err != nil {
		t.Fatal(err)
	}
	recentActivity := now.Add(time.Hour)
	stored, err := s.UpsertRecentChats(ctx, []model.Chat{{
		JID: jid, Name: "Server name", IsConversation: true, LastActivityAt: recentActivity,
		LastMessageAt: now.Add(2 * time.Hour), LastMessageID: "server", LastMessagePreview: "server preview",
	}})
	if err != nil || len(stored) != 1 {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	chat := stored[0]
	if chat.Name != "Local name" || !chat.IsConversation || chat.LastActivityAt.UnixMilli() != recentActivity.UnixMilli() {
		t.Fatalf("recent fields = %+v", chat)
	}
	if chat.UnreadCount != 1 || !chat.Pinned || !chat.Archived || !chat.MutedUntil.Equal(muted) ||
		chat.LastMessageID != "live" || chat.LastMessagePreview != "local preview" || chat.LastMessageAt.UnixMilli() != now.UnixMilli() {
		t.Fatalf("local state was overwritten: %+v", chat)
	}
	stored, err = s.UpsertRecentChats(ctx, []model.Chat{{
		JID: jid, IsConversation: true, LastActivityAt: now.Add(-time.Hour),
	}})
	if err != nil || stored[0].Name != "Local name" || stored[0].LastActivityAt.UnixMilli() != recentActivity.UnixMilli() {
		t.Fatalf("older recent metadata changed state: %+v, %v", stored, err)
	}
}

func TestChatFilterDirectoryAndActivityOrdering(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	chats := []model.Chat{
		{JID: "directory", Name: "A saved contact", LastActivityAt: now.Add(time.Hour)},
		{JID: "z", Name: "Zulu", IsConversation: true, LastActivityAt: now},
		{JID: "a", Name: "Alpha", IsConversation: true, LastActivityAt: now},
		{JID: "p", Name: "Pinned", IsConversation: true, Pinned: true, LastActivityAt: now.Add(-time.Hour)},
	}
	if err := s.UpsertChat(ctx, chats[0]); err != nil {
		t.Fatal(err)
	}
	for _, chat := range chats[1:] {
		if err := s.UpsertChat(ctx, chat); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Chats(ctx, ChatFilter{})
	if err != nil || len(got) != 3 || got[0].JID != "p" || got[1].JID != "a" || got[2].JID != "z" {
		t.Fatalf("conversation order = %+v, %v", got, err)
	}
	got, err = s.Chats(ctx, ChatFilter{Query: "saved"})
	if err != nil || len(got) != 0 {
		t.Fatalf("default directory search = %+v, %v", got, err)
	}
	got, err = s.Chats(ctx, ChatFilter{Query: "saved", IncludeDirectory: true})
	if err != nil || len(got) != 1 || got[0].JID != "directory" {
		t.Fatalf("directory search = %+v, %v", got, err)
	}
}

func TestRecentMetadataRefreshesGroupName(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	jid := "123@g.us"
	if err := s.UpsertChat(ctx, model.Chat{JID: jid, Name: "Old group", IsGroup: true, IsConversation: true}); err != nil {
		t.Fatal(err)
	}
	stored, err := s.UpsertRecentChats(ctx, []model.Chat{{JID: jid, Name: "New group", IsGroup: true, IsConversation: true}})
	if err != nil || len(stored) != 1 || stored[0].Name != "New group" {
		t.Fatalf("group metadata = %+v, %v", stored, err)
	}
}
