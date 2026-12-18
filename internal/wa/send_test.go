package wa

import (
	"context"
	"errors"
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

func quoteTestClient(t *testing.T, msg model.Message) *Client {
	t.Helper()
	s, err := store.Open(context.Background(), t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.UpsertMessage(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	return &Client{messages: s}
}

func TestBuildTextMessageQuotedReply(t *testing.T) {
	original := &waE2E.Message{Conversation: proto.String("original text")}
	payload, err := proto.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}
	chatJID := "12345@s.whatsapp.net"
	c := quoteTestClient(t, model.Message{
		ChatJID: chatJID, ID: "message-id", SenderJID: chatJID,
		Body: "original text", Payload: payload,
	})
	chat, err := types.ParseJID(chatJID)
	if err != nil {
		t.Fatal(err)
	}
	message, quoted, err := c.buildTextMessage(context.Background(), chat, "response", "message-id")
	if err != nil {
		t.Fatal(err)
	}
	extended := message.GetExtendedTextMessage()
	if extended == nil || extended.GetText() != "response" {
		t.Fatalf("message = %+v", message)
	}
	contextInfo := extended.GetContextInfo()
	if contextInfo.GetStanzaID() != "message-id" || contextInfo.GetRemoteJID() != chatJID {
		t.Fatalf("context = %+v", contextInfo)
	}
	if contextInfo.GetParticipant() != chatJID {
		t.Fatalf("participant = %q", contextInfo.GetParticipant())
	}
	if contextInfo.GetQuotedMessage().GetConversation() != "original text" {
		t.Fatalf("quoted payload = %+v", contextInfo.GetQuotedMessage())
	}
	if quoted == nil || quoted.ID != "message-id" {
		t.Fatalf("quoted = %+v", quoted)
	}
}

func TestBuildTextMessageGroupAndLegacyQuote(t *testing.T) {
	group := "12345@g.us"
	sender := "999@lid"
	c := quoteTestClient(t, model.Message{
		ChatJID: group, ID: "legacy", SenderJID: sender, Body: "legacy body",
	})
	c.client = aliasTestClient().client
	chat, _ := types.ParseJID(group)
	message, _, err := c.buildTextMessage(context.Background(), chat, "response", "legacy")
	if err != nil {
		t.Fatal(err)
	}
	contextInfo := message.GetExtendedTextMessage().GetContextInfo()
	if contextInfo.GetParticipant() != sender || contextInfo.GetRemoteJID() != group {
		t.Fatalf("context = %+v", contextInfo)
	}
	if contextInfo.GetQuotedMessage().GetConversation() != "legacy body" {
		t.Fatalf("legacy quote = %+v", contextInfo.GetQuotedMessage())
	}
}

func TestBuildTextMessageUsesWireAliasForLegacyDirectQuote(t *testing.T) {
	const (
		chatJID = "123@s.whatsapp.net"
		alias   = "999@lid"
	)
	c := quoteTestClient(t, model.Message{
		ChatJID: chatJID, ID: "message-id", SenderJID: alias, Body: "original text",
	})
	c.client = aliasTestClient().client
	chat, _ := types.ParseJID(chatJID)
	message, _, err := c.buildTextMessage(context.Background(), chat, "response", "message-id")
	if err != nil {
		t.Fatal(err)
	}
	contextInfo := message.GetExtendedTextMessage().GetContextInfo()
	if contextInfo.GetParticipant() != alias || contextInfo.GetRemoteJID() != alias {
		t.Fatalf("context = %+v, want wire alias %q", contextInfo, alias)
	}
}

func TestBuildTextMessageQuoteErrors(t *testing.T) {
	chatJID := "12345@s.whatsapp.net"
	chat, _ := types.ParseJID(chatJID)
	c := quoteTestClient(t, model.Message{ChatJID: chatJID, ID: "revoked", Revoked: true})
	if _, _, err := c.buildTextMessage(context.Background(), chat, "response", "revoked"); err == nil {
		t.Fatal("expected revoked quote error")
	}
	if _, _, err := c.buildTextMessage(context.Background(), chat, "response", "missing"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing quote error = %v", err)
	}
	plain, quoted, err := c.buildTextMessage(context.Background(), chat, "plain", "")
	if err != nil || quoted != nil || plain.GetConversation() != "plain" {
		t.Fatalf("plain = %+v, %+v, %v", plain, quoted, err)
	}
}
