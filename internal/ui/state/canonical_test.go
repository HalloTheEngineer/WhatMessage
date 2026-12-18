package state

import (
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestConversationPageAdoptsCanonicalChat(t *testing.T) {
	const (
		alias     = "999@lid"
		canonical = "123@s.whatsapp.net"
	)
	c := NewConversation()
	c.Open(alias)
	now := time.Now()
	c.SetPage(model.Page{ChatJID: canonical, Messages: []model.Message{
		{ID: "message", ChatJID: canonical, Timestamp: now},
	}})
	if c.ChatJID() != canonical {
		t.Fatalf("chat JID = %q, want %q", c.ChatJID(), canonical)
	}
	if !c.ApplyMessage(model.Message{ID: "live", ChatJID: canonical, Timestamp: now.Add(time.Second)}) {
		t.Fatal("canonical live message not applied")
	}
	if c.ApplyMessage(model.Message{ID: "alias", ChatJID: alias, Timestamp: now.Add(2 * time.Second)}) {
		t.Fatal("old alias message applied to canonical conversation")
	}
	c.PrependOlder(model.Page{ChatJID: alias, Messages: []model.Message{{ID: "older", ChatJID: alias}}})
	if len(c.Messages()) != 2 {
		t.Fatalf("foreign older page changed messages: %+v", c.Messages())
	}
}
