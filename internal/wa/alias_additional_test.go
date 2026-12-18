package wa

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

type fakeChatSettingsStore struct {
	settings map[string]types.LocalChatSettings
}

func (f *fakeChatSettingsStore) PutMutedUntil(context.Context, types.JID, time.Time) error {
	return nil
}
func (f *fakeChatSettingsStore) PutPinned(context.Context, types.JID, bool) error   { return nil }
func (f *fakeChatSettingsStore) PutArchived(context.Context, types.JID, bool) error { return nil }
func (f *fakeChatSettingsStore) PutWASARootSecretID(context.Context, types.JID, types.MessageID) error {
	return nil
}
func (f *fakeChatSettingsStore) GetWASARootSecretID(context.Context, types.JID) (types.MessageID, error) {
	return "", nil
}
func (f *fakeChatSettingsStore) GetChatSettings(_ context.Context, jid types.JID) (types.LocalChatSettings, error) {
	settings, ok := f.settings[jid.ToNonAD().String()]
	if !ok {
		return types.LocalChatSettings{}, nil
	}
	settings.Found = true
	return settings, nil
}

func TestCanonicalMessageJIDsPreservesGroupParticipants(t *testing.T) {
	c := aliasTestClient()
	ctx := context.Background()
	direct := model.Message{ChatJID: "999@lid", SenderJID: "999@lid"}
	c.canonicalMessageJIDs(ctx, &direct)
	if direct.ChatJID != "123@s.whatsapp.net" || direct.SenderJID != "123@s.whatsapp.net" {
		t.Fatalf("direct message = %+v", direct)
	}

	group := model.Message{ChatJID: "group@g.us", SenderJID: "999@lid"}
	c.canonicalMessageJIDs(ctx, &group)
	if group.ChatJID != "group@g.us" || group.SenderJID != "999@lid" {
		t.Fatalf("group message = %+v", group)
	}
}

func TestHistoryRequestPayloadUsesLIDAlias(t *testing.T) {
	c := aliasTestClient()
	ctx := context.Background()
	pn := types.NewJID("123", types.DefaultUserServer)
	info := c.historyMessageInfo(ctx, pn, model.Message{ID: "anchor", FromMe: true, Timestamp: time.Now()})
	request := c.client.BuildHistorySyncRequest(info, 5)
	payload := request.GetProtocolMessage().GetPeerDataOperationRequestMessage().GetHistorySyncOnDemandRequest()
	if payload.GetChatJID() != "999@lid" {
		t.Fatalf("wire chat JID = %q, want LID alias", payload.GetChatJID())
	}
	if payload.GetOldestMsgID() != "anchor" || payload.GetOnDemandMsgCount() != 5 || !payload.GetOldestMsgFromMe() {
		t.Fatalf("history payload = %+v", payload)
	}
	if got := c.protocolJID(ctx, types.NewJID("999", types.HiddenUserServer)); got.String() != "999@lid" {
		t.Fatalf("LID input changed on wire: %v", got)
	}
	group := types.NewJID("group", types.GroupServer)
	if got := c.protocolJID(ctx, group); got != group {
		t.Fatalf("group changed on wire: %v", got)
	}
}

func TestChatSettingsMatchesAddressAliases(t *testing.T) {
	c := aliasTestClient()
	ctx := context.Background()
	earlier := time.Now().Add(time.Hour)
	later := earlier.Add(time.Hour)
	c.client.Store.ChatSettings = &fakeChatSettingsStore{settings: map[string]types.LocalChatSettings{
		"123@s.whatsapp.net": {MutedUntil: earlier, Pinned: true},
		"999@lid":            {MutedUntil: later, Archived: true},
	}}
	settings, err := c.chatSettings(ctx, types.NewJID("999", types.HiddenUserServer))
	if err != nil {
		t.Fatal(err)
	}
	if !settings.Found || !settings.MutedUntil.Equal(later) || !settings.Pinned || !settings.Archived {
		t.Fatalf("settings = %+v", settings)
	}
	if !c.isMuted(types.NewJID("999", types.HiddenUserServer)) {
		t.Fatal("mute stored under canonical alias was not applied")
	}
}
