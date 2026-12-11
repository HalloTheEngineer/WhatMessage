package notify

import (
	"context"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/rs/zerolog"

	"github.com/HalloTheEngineer/WhatMessage/internal/config"
)

func testService() *Service {
	return New(config.Defaults(), zerolog.Nop(), "/tmp/icon.png")
}

func TestActionAndReplyHandling(t *testing.T) {
	replies := make(chan string, 1)
	opens := make(chan Target, 1)
	svc := testService()
	svc.SetReplyHandler(func(ctx context.Context, target Target, text string) error {
		replies <- target.ChatName + ":" + text
		return nil
	})
	svc.SetOpenHandler(func(ctx context.Context, target Target) error {
		opens <- target
		return nil
	})
	svc.pending[7] = pending{target: Target{ChatJID: "1@s.whatsapp.net", ChatName: "Alice"}, created: time.Now()}

	svc.handleSignal(context.Background(), &dbus.Signal{
		Name: iface + ".NotificationReplied",
		Body: []any{uint32(7), " hello "},
	})
	select {
	case got := <-replies:
		if got != "Alice:hello" {
			t.Fatalf("reply = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("reply handler was not called")
	}

	svc.handleSignal(context.Background(), &dbus.Signal{
		Name: iface + ".ActionInvoked",
		Body: []any{uint32(7), "default"},
	})
	select {
	case got := <-opens:
		if got.ChatName != "Alice" {
			t.Fatalf("opened %q", got.ChatName)
		}
	case <-time.After(time.Second):
		t.Fatal("open handler was not called")
	}
}

func TestAppIconIgnoresAvatar(t *testing.T) {
	svc := testService()
	if got := svc.appIcon(); got != "/tmp/icon.png" {
		t.Fatalf("appIcon() = %q", got)
	}
	svc.iconPath = ""
	if got := svc.appIcon(); got != "whatmessage" {
		t.Fatalf("fallback appIcon() = %q", got)
	}
}

func TestChatURL(t *testing.T) {
	if got := chatURL(Target{Phone: "4912345"}); got != "https://wa.me/4912345" {
		t.Fatalf("dm URL = %q", got)
	}
	if got := chatURL(Target{IsGroup: true, Phone: "4912345"}); got != "https://web.whatsapp.com/" {
		t.Fatalf("group URL = %q", got)
	}
}
