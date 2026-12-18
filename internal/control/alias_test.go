package control

import (
	"context"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestChatAliasIsCanonicalized(t *testing.T) {
	_, st, messenger, socket := testServer(t)
	canonical := "123@s.whatsapp.net"
	alias := "999@lid"
	messenger.canonicalMap = map[string]string{alias: canonical}
	if _, err := st.UpsertMessage(context.Background(), model.Message{
		ChatJID: canonical, ID: "message", Timestamp: time.Now(), Body: "hello",
	}); err != nil {
		t.Fatal(err)
	}
	client := ipc.NewClient(socket)
	page, err := client.Messages(context.Background(), alias, "", 50)
	if err != nil || page.ChatJID != canonical || len(page.Messages) != 1 || page.Messages[0].ChatJID != canonical {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if err := client.MarkRead(context.Background(), alias); err != nil {
		t.Fatal(err)
	}
	chat, found, err := st.Chat(context.Background(), canonical)
	if err != nil || !found || chat.UnreadCount != 0 {
		t.Fatalf("chat = %+v, found=%v err=%v", chat, found, err)
	}
}
