package store

import (
	"context"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestUpsertDirectoryChatsRefreshesOnlyDirectoryFields(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	mutedUntil := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	chat := model.Chat{
		JID: "1@s.whatsapp.net", Name: "Old name", Phone: "123",
		UnreadCount: 3, Pinned: true, Archived: true, MutedUntil: mutedUntil,
		LastMessageID: "m1", LastMessagePreview: "preview",
	}
	if _, err := s.UpsertDirectoryChats(ctx, []model.Chat{chat}); err != nil {
		t.Fatal(err)
	}
	chat.Name = "New name"
	chat.Phone = "456"
	chat.UnreadCount = 0
	chat.Pinned = false
	chat.Archived = false
	chat.MutedUntil = time.Time{}
	chat.LastMessageID = ""
	chat.LastMessagePreview = ""
	stored, err := s.UpsertDirectoryChats(ctx, []model.Chat{chat})
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 1 {
		t.Fatalf("stored chats = %d", len(stored))
	}
	got := stored[0]
	if got.Name != "New name" || got.Phone != "456" {
		t.Fatalf("directory fields = %+v", got)
	}
	if got.UnreadCount != 3 || !got.Pinned || !got.Archived || !got.MutedUntil.Equal(mutedUntil) ||
		got.LastMessageID != "m1" || got.LastMessagePreview != "preview" {
		t.Fatalf("local fields were reset: %+v", got)
	}
}

func TestUpsertDirectoryChatsRollsBackPartialBatch(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	valid := model.Chat{JID: "1@s.whatsapp.net", Name: "Alice"}
	_, err := s.UpsertDirectoryChats(ctx, []model.Chat{valid, {JID: "", Name: "invalid"}})
	if err == nil {
		t.Fatal("invalid batch succeeded")
	}
	if _, found, err := s.Chat(ctx, valid.JID); err != nil || found {
		t.Fatalf("partial chat was committed: found=%v err=%v", found, err)
	}
}
