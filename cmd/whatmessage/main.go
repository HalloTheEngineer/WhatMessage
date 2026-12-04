package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"

	"github.com/HalloTheEngineer/WhatMessage/internal/assets"
	"github.com/HalloTheEngineer/WhatMessage/internal/config"
	"github.com/HalloTheEngineer/WhatMessage/internal/notify"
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	notifications := notify.New(cfg, logger, paths.IconFile)
	client, err := wa.New(ctx, cfg, paths, logger)
	if err != nil {
		logger.Error().Err(err).Msg("failed to start WhatsApp client")
		return 1
	}
	client.SetNotifier(notifications)
	notifications.SetReplyHandler(func(ctx context.Context, target notify.Target, text string) error {
		return client.SendText(ctx, target.ChatJID, text)
	})

	go notifications.Run(ctx)
	if err := client.Run(ctx); err != nil {
		logger.Error().Err(err).Msg("WhatsApp relay stopped")
		return 1
	}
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
