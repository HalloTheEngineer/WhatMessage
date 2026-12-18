package control

import (
	"context"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestChatsDefaultsToConversationsAndSearchIncludesDirectory(t *testing.T) {
	_, st, _, socket := testServer(t)
	ctx := context.Background()
	conversation := "123@s.whatsapp.net"
	if _, err := st.UpsertMessage(ctx, model.Message{
		ChatJID: conversation, ID: "message", Timestamp: time.Now(), Body: "hello",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertDirectoryChats(ctx, []model.Chat{{JID: "999@s.whatsapp.net", Name: "Saved contact"}}); err != nil {
		t.Fatal(err)
	}
	client := ipc.NewClient(socket)
	chats, err := client.Chats(ctx, "", nil, 0, 0)
	if err != nil || len(chats) != 1 || chats[0].JID != conversation {
		t.Fatalf("default chats = %+v, %v", chats, err)
	}
	chats, err = client.ChatsIncludingDirectory(ctx, "", nil, 0, 0)
	if err != nil || len(chats) != 2 {
		t.Fatalf("all chats = %+v, %v", chats, err)
	}
	chats, err = client.Chats(ctx, "Saved", nil, 0, 0)
	if err != nil || len(chats) != 0 {
		t.Fatalf("default search = %+v, %v", chats, err)
	}
	chats, err = client.ChatsIncludingDirectory(ctx, "Saved", nil, 0, 0)
	if err != nil || len(chats) != 1 || chats[0].Name != "Saved contact" {
		t.Fatalf("directory search = %+v, %v", chats, err)
	}
}

func TestChatsConversationPagination(t *testing.T) {
	_, st, _, socket := testServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	for _, chat := range []model.Chat{
		{JID: "c", Name: "Zulu", IsConversation: true, LastActivityAt: now},
		{JID: "a", Name: "Alpha", IsConversation: true, LastActivityAt: now},
		{JID: "b", Name: "Beta", IsConversation: true, LastActivityAt: now},
	} {
		if err := st.UpsertChat(ctx, chat); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.UpsertDirectoryChats(ctx, []model.Chat{{
		JID: "directory", Name: "A saved contact", LastActivityAt: now.Add(time.Hour),
	}}); err != nil {
		t.Fatal(err)
	}
	client := ipc.NewClient(socket)
	first, err := client.Chats(ctx, "", nil, 2, 0)
	if err != nil || len(first) != 2 || first[0].Name != "Alpha" || first[1].Name != "Beta" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	second, err := client.Chats(ctx, "", nil, 2, 2)
	if err != nil || len(second) != 1 || second[0].Name != "Zulu" {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	all, err := client.ChatsIncludingDirectory(ctx, "", nil, 2, 0)
	if err != nil || len(all) != 2 || all[0].JID != "directory" || all[1].Name != "Alpha" {
		t.Fatalf("directory first page = %+v, %v", all, err)
	}
	all, err = client.ChatsIncludingDirectory(ctx, "", nil, 2, 2)
	if err != nil || len(all) != 2 || all[0].Name != "Beta" || all[1].Name != "Zulu" {
		t.Fatalf("directory second page = %+v, %v", all, err)
	}
}

func TestSyncRecentEndpoint(t *testing.T) {
	_, _, messenger, socket := testServer(t)
	client := ipc.NewClient(socket)
	if _, err := client.SyncRecent(context.Background(), 25); err != nil {
		t.Fatal(err)
	}
	if messenger.recentCalls != 1 || messenger.recentConversations != 25 {
		t.Fatalf("recent calls = %d, count = %d", messenger.recentCalls, messenger.recentConversations)
	}
}
