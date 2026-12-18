package wa

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow"
	waStore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

type fakeLIDStore struct {
	pnForLID map[string]string
	lidForPN map[string]string
}

func (f *fakeLIDStore) PutManyLIDMappings(context.Context, []waStore.LIDMapping) error { return nil }
func (f *fakeLIDStore) PutLIDMapping(context.Context, types.JID, types.JID) error      { return nil }
func (f *fakeLIDStore) GetPNForLID(_ context.Context, lid types.JID) (types.JID, error) {
	return types.NewJID(f.pnForLID[lid.User], types.DefaultUserServer), nil
}
func (f *fakeLIDStore) GetLIDForPN(_ context.Context, pn types.JID) (types.JID, error) {
	return types.NewJID(f.lidForPN[pn.User], types.HiddenUserServer), nil
}
func (f *fakeLIDStore) GetManyLIDsForPNs(_ context.Context, pns []types.JID) (map[types.JID]types.JID, error) {
	out := make(map[types.JID]types.JID, len(pns))
	for _, pn := range pns {
		lid, _ := f.GetLIDForPN(context.Background(), pn)
		if lid.User != "" {
			out[pn] = lid
		}
	}
	return out, nil
}

func aliasTestClient() *Client {
	return &Client{ctx: context.Background(), client: &whatsmeow.Client{Store: &waStore.Device{LIDs: &fakeLIDStore{
		pnForLID: map[string]string{"999": "123"},
		lidForPN: map[string]string{"123": "999"},
	}}}}
}

func TestCanonicalJIDAndAliases(t *testing.T) {
	c := aliasTestClient()
	ctx := context.Background()
	lid := types.NewJID("999", types.HiddenUserServer)
	pn := types.NewJID("123", types.DefaultUserServer)
	if got := c.canonicalJID(ctx, lid); got != pn {
		t.Fatalf("canonical = %v, want %v", got, pn)
	}
	if got := c.canonicalJID(ctx, pn); got != pn {
		t.Fatalf("canonical PN = %v", got)
	}
	if got := c.alternateJID(ctx, pn); got != lid {
		t.Fatalf("alternate = %v, want %v", got, lid)
	}
	aliases := c.chatAliases(ctx, lid)
	if len(aliases) != 2 {
		t.Fatalf("aliases = %v", aliases)
	}
	for _, jid := range []types.JID{lid, pn} {
		if _, ok := aliases[jid.String()]; !ok {
			t.Fatalf("missing alias %v in %v", jid, aliases)
		}
	}
	canonical, err := c.CanonicalChat(ctx, lid.String())
	if err != nil || canonical != pn.String() {
		t.Fatalf("CanonicalChat = %q, %v", canonical, err)
	}
	group := types.NewJID("group", types.GroupServer)
	if got := c.canonicalJID(ctx, group); got != group {
		t.Fatalf("group changed to %v", got)
	}
}

func TestRepairChatAliases(t *testing.T) {
	c := aliasTestClient()
	ctx := context.Background()
	s, err := store.Open(ctx, t.TempDir()+"/messages.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	canonical := "123@s.whatsapp.net"
	alias := "999@lid"
	now := time.Now().UTC()
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: canonical, ID: "old", Timestamp: now.Add(-time.Hour), FromMe: true, Read: true, Body: "older",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpsertMessage(ctx, model.Message{
		ChatJID: alias, ID: "new", Timestamp: now, Body: "live",
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.repairChatAliases(ctx, s); err != nil {
		t.Fatal(err)
	}
	page, err := s.Messages(ctx, canonical, "", 50)
	if err != nil || len(page.Messages) != 2 {
		t.Fatalf("messages = %+v, err = %v", page, err)
	}
	chat, found, err := s.Chat(ctx, canonical)
	if err != nil || !found || chat.UnreadCount != 1 || chat.LastMessageID != "new" {
		t.Fatalf("chat = %+v, found=%v err=%v", chat, found, err)
	}
	if _, found, _ := s.Chat(ctx, alias); found {
		t.Fatal("alias remains after repair")
	}
}
