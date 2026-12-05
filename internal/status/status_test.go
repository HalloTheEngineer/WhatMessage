package status

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "status.json")
	store, err := New(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	store.SetConnection(true, true, "4917643447562:16@s.whatsapp.net")
	store.SetKeepalive(2, "timeout")
	store.NotificationSent()
	store.SetLastError("boom")

	snap, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if !snap.Connected || !snap.Paired {
		t.Fatal("connection state was not persisted")
	}
	if snap.JID != "4917643447562:16@s.whatsapp.net" {
		t.Fatalf("unexpected JID %q", snap.JID)
	}
	if snap.KeepaliveFailures != 2 || snap.LastKeepaliveError != "timeout" {
		t.Fatal("keepalive state was not persisted")
	}
	if snap.NotificationsSent != 1 || snap.LastNotificationAt == nil {
		t.Fatal("notification counter was not persisted")
	}
	if snap.LastError != "boom" || snap.LastErrorAt == nil {
		t.Fatal("last error was not persisted")
	}
	if snap.UptimeSeconds < 0 {
		t.Fatal("negative uptime")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("status file permissions = %o", info.Mode().Perm())
	}

	store.SetLastError("")
	snap = store.Snapshot()
	if snap.LastError != "" || snap.LastErrorAt != nil {
		t.Fatal("clearing the last error failed")
	}
}

func TestMaskJID(t *testing.T) {
	if got := MaskJID("4917643447562:16@s.whatsapp.net"); got != "…7562@s.whatsapp.net" {
		t.Fatalf("MaskJID() = %q", got)
	}
	if got := MaskJID("123@g.us"); got != "123@g.us" {
		t.Fatalf("MaskJID() = %q", got)
	}
	if got := MaskJID(""); got != "" {
		t.Fatalf("MaskJID() = %q", got)
	}
	if got := MaskJID("4917643447562"); got != "…7562" {
		t.Fatalf("MaskJID() = %q", got)
	}
}

func TestSnapshotUptime(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "status.json"), "test")
	if err != nil {
		t.Fatal(err)
	}
	store.SetConnection(true, true, "4917@s.whatsapp.net")
	time.Sleep(10 * time.Millisecond)
	if store.Snapshot().UptimeSeconds < 0 {
		t.Fatal("negative uptime")
	}
}
