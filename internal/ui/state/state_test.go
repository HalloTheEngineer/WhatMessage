package state

import (
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestChatListSortAndFilter(t *testing.T) {
	l := NewChatList()
	now := time.Now()
	l.SetChats([]model.Chat{
		{JID: "b", Name: "Beta", IsConversation: true, LastMessageAt: now},
		{JID: "a", Name: "Alpha", IsConversation: true, LastMessageAt: now.Add(-time.Hour), Pinned: true},
		{JID: "c", Name: "Archived", IsConversation: true, Archived: true, LastMessageAt: now.Add(time.Hour)},
	})
	chats := l.Chats()
	if len(chats) != 2 || chats[0].JID != "a" || chats[1].JID != "b" {
		t.Fatalf("chats = %+v", chats)
	}
	l.SetQuery("bet")
	chats = l.Chats()
	if len(chats) != 1 || chats[0].JID != "b" {
		t.Fatalf("filtered = %+v", chats)
	}
	l.SetQuery("")
	l.SetArchived(true)
	if len(l.Chats()) != 3 {
		t.Fatalf("archived not shown")
	}
}

func TestChatListUpsertAndUnread(t *testing.T) {
	l := NewChatList()
	l.Upsert(model.Chat{JID: "a", Name: "A", IsConversation: true, UnreadCount: 2})
	l.Upsert(model.Chat{JID: "a", Name: "A2", IsConversation: true, UnreadCount: 5})
	if total := l.UnreadTotal(); total != 5 {
		t.Fatalf("unread = %d", total)
	}
	c, ok := l.Get("a")
	if !ok || c.Name != "A2" {
		t.Fatalf("get = %+v, %v", c, ok)
	}
}

func TestConversationPageAndLiveMessage(t *testing.T) {
	c := NewConversation()
	c.Open("chat")
	ts := time.Now()
	c.SetPage(model.Page{Messages: []model.Message{
		{ID: "new", ChatJID: "chat", Timestamp: ts},
		{ID: "old", ChatJID: "chat", Timestamp: ts.Add(-time.Minute)},
	}, Before: "cursor", HasOlder: true})
	msgs := c.Messages()
	if len(msgs) != 2 || msgs[0].ID != "old" || msgs[1].ID != "new" {
		t.Fatalf("order = %+v", msgs)
	}
	if !c.ApplyMessage(model.Message{ID: "live", ChatJID: "chat", Timestamp: ts.Add(time.Second)}) {
		t.Fatal("live message not applied")
	}
	if c.ApplyMessage(model.Message{ID: "other", ChatJID: "other"}) {
		t.Fatal("foreign message applied")
	}
	msgs = c.Messages()
	if len(msgs) != 3 || msgs[2].ID != "live" {
		t.Fatalf("after live = %+v", msgs)
	}
	// Update in place, no duplicate.
	c.ApplyMessage(model.Message{ID: "live", ChatJID: "chat", Timestamp: ts.Add(time.Second), Body: "edited"})
	if len(c.Messages()) != 3 {
		t.Fatal("duplicate after update")
	}
}

func TestConversationPrependDeduplicates(t *testing.T) {
	c := NewConversation()
	c.Open("chat")
	ts := time.Now()
	c.SetPage(model.Page{Messages: []model.Message{{ID: "b", ChatJID: "chat", Timestamp: ts}}})
	c.PrependOlder(model.Page{Messages: []model.Message{
		{ID: "b", ChatJID: "chat", Timestamp: ts},
		{ID: "a", ChatJID: "chat", Timestamp: ts.Add(-time.Minute)},
	}})
	msgs := c.Messages()
	if len(msgs) != 2 || msgs[0].ID != "a" || msgs[1].ID != "b" {
		t.Fatalf("merged = %+v", msgs)
	}
}

func TestDaySeparators(t *testing.T) {
	c := NewConversation()
	c.Open("chat")
	day1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.Local)
	day2 := day1.Add(24 * time.Hour)
	c.SetPage(model.Page{Messages: []model.Message{
		{ID: "2", ChatJID: "chat", Timestamp: day2},
		{ID: "1b", ChatJID: "chat", Timestamp: day1.Add(time.Hour)},
		{ID: "1a", ChatJID: "chat", Timestamp: day1},
	}})
	seps := c.DaySeparators()
	if len(seps) != 2 {
		t.Fatalf("separators = %v", seps)
	}
	if _, ok := seps[0]; !ok {
		t.Fatal("missing first day separator")
	}
	if _, ok := seps[2]; !ok {
		t.Fatal("missing second day separator")
	}
}

func TestReplyState(t *testing.T) {
	c := NewConversation()
	c.Open("chat")
	msg := model.Message{ID: "m1", ChatJID: "chat", Body: "hello"}
	c.SetReply(&msg)
	if c.Reply() == nil || c.Reply().ID != "m1" {
		t.Fatal("reply not set")
	}
	c.SetReply(nil)
	if c.Reply() != nil {
		t.Fatal("reply not cleared")
	}
}
