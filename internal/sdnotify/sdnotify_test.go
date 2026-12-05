package sdnotify

import (
	"testing"
	"time"
)

func TestNoSocketIsNoop(t *testing.T) {
	t.Setenv("NOTIFY_SOCKET", "")
	if err := Ready(); err != nil {
		t.Fatalf("Ready() without socket: %v", err)
	}
	if err := Watchdog(); err != nil {
		t.Fatalf("Watchdog() without socket: %v", err)
	}
	if err := Stopping(); err != nil {
		t.Fatalf("Stopping() without socket: %v", err)
	}
}

func TestWatchdogInterval(t *testing.T) {
	t.Setenv("WATCHDOG_USEC", "")
	if got := WatchdogInterval(); got != 0 {
		t.Fatalf("WatchdogInterval() = %v, want 0", got)
	}

	t.Setenv("WATCHDOG_USEC", "60000000")
	if got := WatchdogInterval(); got != 30*time.Second {
		t.Fatalf("WatchdogInterval() = %v, want 30s", got)
	}

	t.Setenv("WATCHDOG_USEC", "not-a-number")
	if got := WatchdogInterval(); got != 0 {
		t.Fatalf("WatchdogInterval() = %v, want 0", got)
	}
}
