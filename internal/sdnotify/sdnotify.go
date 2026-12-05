// Package sdnotify implements the small subset of the systemd notification
// protocol needed for readiness and watchdog pings.
package sdnotify

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Notify sends a state string to the systemd notify socket.
// It is a no-op when the process is not supervised by systemd.
func Notify(state string) error {
	address := os.Getenv("NOTIFY_SOCKET")
	if address == "" {
		return nil
	}
	if strings.HasPrefix(address, "@") {
		address = "\x00" + address[1:]
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: address, Net: "unixgram"})
	if err != nil {
		return fmt.Errorf("connect to notify socket: %w", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte(state)); err != nil {
		return fmt.Errorf("write notify state: %w", err)
	}
	return nil
}

// Ready tells systemd the service finished starting.
func Ready() error { return Notify("READY=1") }

// Watchdog resets the systemd watchdog timer.
func Watchdog() error { return Notify("WATCHDOG=1") }

// Stopping tells systemd the service is shutting down.
func Stopping() error { return Notify("STOPPING=1") }

// WatchdogInterval returns half of the configured watchdog timeout, or zero
// when no watchdog is active.
func WatchdogInterval() time.Duration {
	raw := os.Getenv("WATCHDOG_USEC")
	if raw == "" {
		return 0
	}
	usec, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || usec <= 0 {
		return 0
	}
	interval := time.Duration(usec) * time.Microsecond / 2
	if interval < time.Second {
		interval = time.Second
	}
	return interval
}
