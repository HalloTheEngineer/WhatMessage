package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"github.com/HalloTheEngineer/WhatMessage/internal/assets"
	"github.com/HalloTheEngineer/WhatMessage/internal/config"
	"github.com/HalloTheEngineer/WhatMessage/internal/control"
	"github.com/HalloTheEngineer/WhatMessage/internal/notify"
	"github.com/HalloTheEngineer/WhatMessage/internal/sdnotify"
	statusstore "github.com/HalloTheEngineer/WhatMessage/internal/status"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
	"github.com/HalloTheEngineer/WhatMessage/internal/wa"
)

var version = "dev"

func main() {
	os.Exit(runMain(os.Args[1:]))
}

func runMain(args []string) int {
	syscall.Umask(0o077)

	command := "run"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}

	switch command {
	case "run":
		return runService(args)
	case "test-notify":
		return runTestNotification(args)
	case "status":
		return runStatus(args)
	case "config":
		return runConfig(args)
	case "logout":
		return runLogout(args)
	case "version", "--version", "-v":
		fmt.Println(version)
		return 0
	case "help", "--help", "-h":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", command)
		usage()
		return 2
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `WhatMessage relays WhatsApp messages to KDE notifications.

Usage:
  whatmessage run                 run the relay (used by systemd)
  whatmessage test-notify         post a test notification
  whatmessage test-notify --dry-run
  whatmessage status [--json]     show service and connection status
  whatmessage status --verbose    show the full account JID
  whatmessage config check        validate the configuration
  whatmessage logout              unlink this device from WhatsApp
  whatmessage version

Configuration:
  ~/.config/whatmessage/config.json
  Override the path with WHATMESSAGE_CONFIG.
  Set WHATSAPP_PHONE to pair with a code instead of a QR code.
`)
}

func runService(args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, paths, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		return 2
	}
	logger := newLogger(cfg.LogLevel)
	if err := assets.EnsureIcon(paths.IconFile); err != nil {
		logger.Error().Err(err).Msg("failed to write fallback icon")
		return 1
	}

	statusStore, err := statusstore.New(paths.StatusFile, version)
	if err != nil {
		logger.Warn().Err(err).Msg("failed to create status snapshot")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	notifications := notify.New(cfg, logger, paths.IconFile)
	client, err := wa.New(ctx, cfg, paths, logger)
	if err != nil {
		logger.Error().Err(err).Msg("failed to start WhatsApp client")
		return 1
	}
	client.SetNotifier(notifications)
	client.SetStatus(statusStore)

	// Optional native UI: local message storage + control API. Disabled by
	// default so existing installs keep notification-only behavior.
	if cfg.UI.Enabled {
		messages, err := store.Open(ctx, paths.MessagesDB)
		if err != nil {
			logger.Error().Err(err).Msg("failed to open message store")
			return 1
		}
		defer messages.Close()
		controlServer := control.New(messages, client, client)
		if err := client.SetMessageStore(messages, wa.NewUISink(controlServer)); err != nil {
			logger.Error().Err(err).Msg("failed to initialize message store")
			return 1
		}
		go func() {
			if err := controlServer.Serve(ctx, paths.ControlSocket()); err != nil {
				logger.Error().Err(err).Msg("control API stopped")
			}
		}()
		logger.Info().Str("socket", paths.ControlSocket()).Msg("native UI control API enabled")
	}
	notifications.SetStatus(statusStore)
	notifications.SetReplyHandler(func(ctx context.Context, target notify.Target, text string) error {
		_, err := client.SendText(ctx, target.ChatJID, text, "")
		return err
	})

	go notifications.Run(ctx)
	if err := sdnotify.Ready(); err != nil {
		logger.Warn().Err(err).Msg("failed to notify systemd that the service is ready")
	}
	startWatchdog(ctx, logger)

	if err := client.Run(ctx); err != nil {
		_ = sdnotify.Stopping()
		logger.Error().Err(err).Msg("WhatsApp relay stopped")
		return 1
	}
	_ = sdnotify.Stopping()
	logger.Info().Msg("WhatsApp relay stopped")
	return 0
}

func runTestNotification(args []string) int {
	fs := flag.NewFlagSet("test-notify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	dryRun := fs.Bool("dry-run", false, "print the notification payload without sending it")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, paths, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		return 2
	}
	logger := newLogger(cfg.LogLevel)
	if err := assets.EnsureIcon(paths.IconFile); err != nil {
		logger.Error().Err(err).Msg("failed to write fallback icon")
		return 1
	}

	notification := notify.Notification{
		Summary:          "WhatMessage test",
		Body:             "If you can see this, notifications work. Use Reply and type something to test inline replies.",
		AvatarPath:       paths.IconFile,
		ReplyPlaceholder: "Reply to WhatMessage test",
		EnableReply:      true,
		EnableOpen:       false,
		Urgency:          1,
		Target: notify.Target{
			ChatJID:  "test@s.whatsapp.net",
			ChatName: "WhatMessage test",
		},
	}
	if *dryRun {
		raw, _ := json.MarshalIndent(notification, "", "  ")
		fmt.Println(string(raw))
		return 0
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	service := notify.New(cfg, logger, paths.IconFile)
	service.SetReplyHandler(func(ctx context.Context, target notify.Target, text string) error {
		logger.Info().Str("reply", text).Msg("test inline reply received")
		return nil
	})
	go service.Run(ctx)

	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := service.Send(sendCtx, notification); err != nil {
		logger.Error().Err(err).Msg("failed to send test notification")
		return 1
	}
	logger.Info().Msg("test notification sent; reply to it to verify inline replies. Press Ctrl+C to stop.")
	<-ctx.Done()
	return 0
}

func runLogout(args []string) int {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	stopService()

	cfg, paths, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		return 2
	}
	logger := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	client, err := wa.New(ctx, cfg, paths, logger)
	if err != nil {
		logger.Error().Err(err).Msg("failed to open WhatsApp store")
		return 1
	}
	defer client.Close()
	if err := client.Logout(ctx); err != nil {
		logger.Error().Err(err).Msg("failed to unlink device")
		fmt.Fprintln(os.Stderr, "You can also remove the device manually in WhatsApp → Linked devices.")
		return 1
	}
	logger.Info().Msg("WhatsApp device unlinked")
	fmt.Fprintln(os.Stderr, "Run 'systemctl --user start whatmessage' and scan the new QR code to pair again.")
	return 0
}

func runStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	jsonOut := fs.Bool("json", false, "print machine-readable JSON")
	verbose := fs.Bool("verbose", false, "show the full account JID")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		fmt.Fprintf(os.Stderr, "path error: %v\n", err)
		return 1
	}
	snapshot, err := statusstore.Read(paths.StatusFile)
	haveSnapshot := err == nil
	if err != nil && !os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "warning: could not read status snapshot: %v\n", err)
	}
	service := readSystemdStatus()
	if !snapshot.StartedAt.IsZero() {
		snapshot.UptimeSeconds = int64(time.Since(snapshot.StartedAt).Seconds())
	}
	if !*verbose {
		snapshot.JID = statusstore.MaskJID(snapshot.JID)
	}

	if *jsonOut {
		output := struct {
			Service   systemdStatus        `json:"service"`
			Relay     statusstore.Snapshot `json:"relay"`
			Available bool                 `json:"available"`
		}{Service: service, Relay: snapshot, Available: haveSnapshot}
		raw, _ := json.MarshalIndent(output, "", "  ")
		fmt.Println(string(raw))
		return 0
	}

	fmt.Printf("Service: %s (%s)\n", service.ActiveState, service.SubState)
	if service.MainPID > 0 {
		fmt.Printf("  PID: %d\n", service.MainPID)
	}
	fmt.Printf("  Restarts: %d\n", service.Restarts)
	if service.MemoryBytes > 0 {
		fmt.Printf("  Memory: %s\n", humanBytes(service.MemoryBytes))
	}
	if service.StartedAt != "" {
		fmt.Printf("  Since: %s\n", service.StartedAt)
	}

	if !haveSnapshot {
		fmt.Println("Relay: no status snapshot (service has not run yet)")
		return 0
	}

	state := "disconnected"
	if snapshot.Connected {
		state = "connected"
	}
	paired := "not paired"
	if snapshot.Paired {
		paired = "paired"
	}
	if snapshot.Version != "" {
		fmt.Printf("Version: %s\n", snapshot.Version)
	}
	fmt.Printf("WhatsApp: %s, %s\n", state, paired)
	if snapshot.JID != "" {
		fmt.Printf("  Account: %s\n", snapshot.JID)
	}
	fmt.Printf("  Keepalive failures: %d\n", snapshot.KeepaliveFailures)
	if snapshot.LastKeepaliveError != "" {
		fmt.Printf("  Last keepalive error: %s\n", snapshot.LastKeepaliveError)
	}
	fmt.Printf("  Notifications sent: %d\n", snapshot.NotificationsSent)
	fmt.Printf("  Last notification: %s\n", humanAgo(snapshot.LastNotificationAt))
	fmt.Printf("  Uptime: %s\n", humanSeconds(snapshot.UptimeSeconds))
	if snapshot.LastError != "" {
		fmt.Printf("  Last error: %s (%s)\n", snapshot.LastError, humanAgo(snapshot.LastErrorAt))
	}
	fmt.Printf("  Last state change: %s\n", humanAgo(&snapshot.UpdatedAt))
	return 0
}

func runConfig(args []string) int {
	if len(args) == 0 || args[0] != "check" {
		fmt.Fprintln(os.Stderr, "usage: whatmessage config check")
		return 2
	}
	if len(args) > 1 {
		fmt.Fprintln(os.Stderr, "usage: whatmessage config check")
		return 2
	}

	cfg, paths, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configuration error: %v\n", err)
		return 2
	}
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	fmt.Printf("Config file: %s\n", paths.ConfigFile)
	fmt.Printf("Data dir:    %s\n", paths.DataDir)
	fmt.Printf("Cache dir:   %s\n", paths.CacheDir)
	fmt.Printf("Database:    %s\n", paths.DBFile)
	fmt.Printf("Status file: %s\n", paths.StatusFile)
	fmt.Printf("Icon:        %s\n", paths.IconFile)
	fmt.Println("Effective configuration:")
	fmt.Println(string(raw))
	fmt.Println("OK")
	return 0
}

type systemdStatus struct {
	ActiveState string `json:"activeState"`
	SubState    string `json:"subState"`
	MainPID     int    `json:"mainPID"`
	Restarts    int    `json:"restarts"`
	MemoryBytes uint64 `json:"memoryBytes"`
	StartedAt   string `json:"startedAt,omitempty"`
}

func readSystemdStatus() systemdStatus {
	info := systemdStatus{ActiveState: "unknown", SubState: "unknown"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "show", "whatmessage.service",
		"-p", "ActiveState",
		"-p", "SubState",
		"-p", "MainPID",
		"-p", "NRestarts",
		"-p", "MemoryCurrent",
		"-p", "ExecMainStartTimestamp",
	)
	out, err := cmd.Output()
	if err != nil {
		return info
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch key {
		case "ActiveState":
			info.ActiveState = value
		case "SubState":
			info.SubState = value
		case "MainPID":
			info.MainPID, _ = strconv.Atoi(value)
		case "NRestarts":
			info.Restarts, _ = strconv.Atoi(value)
		case "MemoryCurrent":
			info.MemoryBytes, _ = strconv.ParseUint(value, 10, 64)
		case "ExecMainStartTimestamp":
			info.StartedAt = value
		}
	}
	return info
}

func startWatchdog(ctx context.Context, logger zerolog.Logger) {
	interval := sdnotify.WatchdogInterval()
	if interval <= 0 {
		return
	}
	go func() {
		if err := sdnotify.Watchdog(); err != nil {
			logger.Warn().Err(err).Msg("failed to ping systemd watchdog")
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if err := sdnotify.Watchdog(); err != nil {
					logger.Warn().Err(err).Msg("failed to ping systemd watchdog")
				}
			case <-ctx.Done():
				return
			}
		}
	}()
}

func stopService() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "systemctl", "--user", "stop", "whatmessage.service")
	_ = cmd.Run()
}

func newLogger(level string) zerolog.Logger {
	parsed, err := zerolog.ParseLevel(level)
	if err != nil {
		parsed = zerolog.InfoLevel
	}
	writer := zerolog.ConsoleWriter{
		Out:        os.Stderr,
		TimeFormat: "15:04:05",
		NoColor:    true,
	}
	return zerolog.New(writer).With().Timestamp().Logger().Level(parsed)
}

func humanSeconds(seconds int64) string {
	if seconds < 0 {
		seconds = 0
	}
	d := time.Duration(seconds) * time.Second
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60
	if hours > 0 {
		return fmt.Sprintf("%dh%dm", hours, minutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

func humanAgo(at *time.Time) string {
	if at == nil || at.IsZero() {
		return "never"
	}
	seconds := int64(time.Since(*at).Seconds())
	if seconds < 0 {
		seconds = 0
	}
	return humanSeconds(seconds) + " ago"
}

func humanBytes(bytes uint64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}
