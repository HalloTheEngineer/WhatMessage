package wa

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"
)

var testAvatarPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}

func newAvatarTestClient(dir string) (*Client, *avatarCache) {
	cache := newAvatarCache(dir, zerolog.Nop(), nil)
	return &Client{avatar: cache}, cache
}

func TestAvatarReadsFreshCache(t *testing.T) {
	client, cache := newAvatarTestClient(t.TempDir())
	jid := types.JID{User: "123", Server: types.DefaultUserServer}
	if err := os.WriteFile(cache.filePath(jid.String()), testAvatarPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	data, contentType, found, err := client.Avatar(context.Background(), "  "+jid.String()+"  ")
	if err != nil {
		t.Fatalf("Avatar: %v", err)
	}
	if !found || contentType != "image/png" || !bytes.Equal(data, testAvatarPNG) {
		t.Fatalf("avatar = %v, %q, %v", data, contentType, found)
	}
}

func TestAvatarUsesNegativeCache(t *testing.T) {
	client, cache := newAvatarTestClient(t.TempDir())
	jid := types.JID{User: "123", Server: types.DefaultUserServer}
	if err := cache.writeMarker(cache.markerPath(jid.String())); err != nil {
		t.Fatal(err)
	}
	data, contentType, found, err := client.Avatar(context.Background(), jid.String())
	if err != nil || found || data != nil || contentType != "" {
		t.Fatalf("avatar = %v, %q, %v, %v", data, contentType, found, err)
	}
}

func TestAvatarRejectsInvalidCacheContent(t *testing.T) {
	client, cache := newAvatarTestClient(t.TempDir())
	jid := types.JID{User: "123", Server: types.DefaultUserServer}
	if err := os.WriteFile(cache.filePath(jid.String()), []byte("plain text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := client.Avatar(context.Background(), jid.String()); err == nil {
		t.Fatal("expected invalid avatar content error")
	}
}

func TestAvatarRejectsOversizeCacheFile(t *testing.T) {
	client, cache := newAvatarTestClient(t.TempDir())
	jid := types.JID{User: "123", Server: types.DefaultUserServer}
	if err := os.WriteFile(cache.filePath(jid.String()), make([]byte, maxAvatarSize+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := client.Avatar(context.Background(), jid.String()); err == nil {
		t.Fatal("expected oversize avatar error")
	}
}

func TestAvatarValidatesJIDBeforeCacheAccess(t *testing.T) {
	client := &Client{}
	for _, raw := range []string{"", "bad", "123@example.com", "@s.whatsapp.net"} {
		if _, _, _, err := client.Avatar(context.Background(), raw); !errors.Is(err, model.ErrInvalidChatJID) {
			t.Errorf("invalid JID %q error = %v", raw, err)
		}
	}
	data, contentType, found, err := client.Avatar(context.Background(), types.StatusBroadcastJID.String())
	if err != nil || found || data != nil || contentType != "" {
		t.Fatalf("broadcast avatar = %v, %q, %v, %v", data, contentType, found, err)
	}
}
