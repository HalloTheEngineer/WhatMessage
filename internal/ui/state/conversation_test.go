package state

import (
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestChatListSeparatesDirectoryAndUsesEffectiveActivity(t *testing.T) {
	l := NewChatList()
	now := time.Now()
	l.SetChats([]model.Chat{
		{JID: "directory", Name: "A saved contact", UnreadCount: 9, LastActivityAt: now.Add(time.Hour)},
		{JID: "local", Name: "Local", IsConversation: true, UnreadCount: 2, LastMessageAt: now},
		{JID: "server", Name: "Server", IsConversation: true, UnreadCount: 3, LastMessageAt: now.Add(-time.Hour), LastActivityAt: now.Add(time.Minute)},
	})
	chats := l.Chats()
	if len(chats) != 2 || chats[0].JID != "server" || chats[1].JID != "local" {
		t.Fatalf("chats = %+v", chats)
	}
	if total := l.UnreadTotal(); total != 5 {
		t.Fatalf("unread total = %d, want 5", total)
	}
	l.SetQuery("saved")
	if total := l.UnreadTotal(); total != 5 {
		t.Fatalf("search changed unread total to %d", total)
	}
	chats = l.Chats()
	if len(chats) != 1 || chats[0].JID != "directory" {
		t.Fatalf("directory search = %+v", chats)
	}
	l.SetQuery("")
	if len(l.Chats()) != 2 {
		t.Fatal("directory entry remained in the main list")
	}
	l.Upsert(model.Chat{JID: "directory", Name: "A saved contact", IsConversation: true, LastMessageAt: now})
	if len(l.Chats()) != 3 {
		t.Fatal("live-promoted directory entry did not enter the main list")
	}
}
