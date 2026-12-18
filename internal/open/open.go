// Package open routes notification clicks to the native UI or the web
// fallback. It owns no D-Bus state; the notify package injects it as a handler.
package open

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/config"
)

// Target identifies the chat a notification belongs to.
type Target struct {
	ChatJID  string
	ChatName string
	Phone    string
	IsGroup  bool
}

// uiRequest is sent to a running UI instance.
type uiRequest struct {
	ChatJID string `json:"chatJid"`
}

// Chat opens the target in the native UI when available, otherwise falls back
// to the configured web opener.
func Chat(ctx context.Context, cfg config.Config, paths config.Paths, target Target) error {
	if cfg.UI.Enabled {
		if err := openNative(ctx, cfg, paths, target); err == nil {
			return nil
		}
		// Fall through to web on any native failure.
	}
	return openWeb(ctx, cfg.OpenCommand, webURL(target))
}

// openNative forwards to a running UI or launches a new one.
func openNative(ctx context.Context, cfg config.Config, paths config.Paths, target Target) error {
	if target.ChatJID == "" {
		return errors.New("no chat JID")
	}
	// Fast path: an instance is already running.
	if forwardToUI(paths.UISocket(), target.ChatJID) {
		return nil
	}
	binary := strings.TrimSpace(cfg.UI.Command)
	if binary == "" {
		binary = findUIBinary()
	}
	if binary == "" {
		return errors.New("whatmessage-ui not found")
	}
	return launchDetached(ctx, binary, target.ChatJID)
}

// forwardToUI sends the chat JID to an already-running UI instance.
func forwardToUI(socketPath, chatJID string) bool {
	conn, err := net.DialTimeout("unix", socketPath, 300*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return json.NewEncoder(conn).Encode(uiRequest{ChatJID: chatJID}) == nil
}

// findUIBinary locates whatmessage-ui in PATH or beside the running daemon.
func findUIBinary() string {
	if path, err := exec.LookPath("whatmessage-ui"); err == nil {
		return path
	}
	if exe, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "whatmessage-ui")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	home, err := os.UserHomeDir()
	if err == nil {
		candidate := filepath.Join(home, ".local", "bin", "whatmessage-ui")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// launchDetached starts the UI outside the daemon's cgroup so a service
// restart does not kill the window.
func launchDetached(ctx context.Context, binary, chatJID string) error {
	// Use a unique unit name so repeated clicks don't collide with a
	// previous launch that is still starting.
	unit := fmt.Sprintf("whatmessage-ui-%d", time.Now().UnixNano())
	args := []string{"--user", "--collect", "--no-block",
		"--unit=" + unit, "--", binary}
	if chatJID != "" {
		args = append(args, "--chat", chatJID)
	}
	// systemd-run --no-block is not supported in --scope mode; use a transient
	// service instead.
	cmd := exec.CommandContext(ctx, "systemd-run", args...)
	cmd.Env = guiEnvironment()
	if out, err := cmd.CombinedOutput(); err == nil {
		return nil
	} else {
		// Fall back to a direct detached start.
		direct := exec.Command(binary)
		if chatJID != "" {
			direct.Args = append(direct.Args, "--chat", chatJID)
		}
		direct.Env = guiEnvironment()
		direct.SysProcAttr = detachedAttr()
		if err := direct.Start(); err != nil {
			return fmt.Errorf("launch UI: %w (systemd-run: %s)", err, strings.TrimSpace(string(out)))
		}
		go func() { _ = direct.Wait() }()
		return nil
	}
}

// guiEnvironment returns the environment needed to reach the desktop session.
func guiEnvironment() []string {
	env := os.Environ()
	for _, key := range []string{"DISPLAY", "WAYLAND_DISPLAY", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE"} {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// webURL returns the legacy web target for a chat.
func webURL(target Target) string {
	if target.IsGroup || target.Phone == "" {
		return "https://web.whatsapp.com/"
	}
	return "https://wa.me/" + url.PathEscape(target.Phone)
}

// openWeb runs the configured web opener (existing behavior).
func openWeb(ctx context.Context, configured, target string) error {
	var candidates [][]string
	if configured != "" && !strings.EqualFold(configured, "auto") {
		fields := strings.Fields(configured)
		if len(fields) == 0 {
			return errors.New("openCommand is empty")
		}
		candidates = append(candidates, append(fields, target))
	} else {
		candidates = [][]string{
			{"xdg-open", target},
			{"kde-open6", target},
			{"kde-open", target},
			{"gio", "open", target},
		}
	}
	var errs []string
	for _, args := range candidates {
		cmd := exec.CommandContext(ctx, args[0], args[1:]...)
		if err := cmd.Run(); err == nil {
			return nil
		} else {
			errs = append(errs, fmt.Sprintf("%s: %v", args[0], err))
		}
	}
	return fmt.Errorf("no opener worked (%s)", strings.Join(errs, "; "))
}
