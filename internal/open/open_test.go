package open

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/config"
)

func TestWebURL(t *testing.T) {
	if got := webURL(Target{Phone: "4912345"}); got != "https://wa.me/4912345" {
		t.Fatalf("dm URL = %q", got)
	}
	if got := webURL(Target{IsGroup: true, Phone: "4912345"}); got != "https://web.whatsapp.com/" {
		t.Fatalf("group URL = %q", got)
	}
	if got := webURL(Target{}); got != "https://web.whatsapp.com/" {
		t.Fatalf("empty URL = %q", got)
	}
}

func TestForwardToUINoListener(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "missing.sock")
	if forwardToUI(socket, "1@s.whatsapp.net") {
		t.Fatal("expected forward to fail without a listener")
	}
}

func TestForwardToUI(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "ui.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 256)
		n, _ := conn.Read(buf)
		received <- string(buf[:n])
	}()
	if !forwardToUI(socket, "1@s.whatsapp.net") {
		t.Fatal("forward failed")
	}
	select {
	case got := <-received:
		if got == "" {
			t.Fatal("empty forward payload")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for forward")
	}
}

func TestChatFallsBackToWebWhenUIDisabled(t *testing.T) {
	cfg := config.Defaults()
	cfg.UI.Enabled = false
	cfg.OpenCommand = "true" // no-op opener that always succeeds
	paths := config.Paths{RuntimeDir: t.TempDir()}
	err := Chat(context.Background(), cfg, paths, Target{ChatJID: "1@s.whatsapp.net", Phone: "4912345"})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
}

func TestChatNativeFailureFallsBack(t *testing.T) {
	cfg := config.Defaults()
	cfg.UI.Enabled = true
	cfg.UI.Command = filepath.Join(t.TempDir(), "does-not-exist")
	cfg.OpenCommand = "true"
	paths := config.Paths{RuntimeDir: t.TempDir()}
	err := Chat(context.Background(), cfg, paths, Target{ChatJID: "1@s.whatsapp.net", Phone: "4912345"})
	if err != nil {
		t.Fatalf("expected web fallback, got: %v", err)
	}
}

func TestFindUIBinaryNotFound(t *testing.T) {
	// Point PATH at an empty dir and use a temp HOME so no binary is found.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	if got := findUIBinary(); got != "" {
		t.Fatalf("findUIBinary = %q, want empty", got)
	}
}

var _ = os.Getenv
