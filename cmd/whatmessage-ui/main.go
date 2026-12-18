//go:build ui

// Command whatmessage-ui is the native Qt 6 desktop client. It attaches to the
// running whatmessage daemon over its local Unix socket; it never connects to
// WhatsApp directly.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/config"
	"github.com/HalloTheEngineer/WhatMessage/internal/ui"
)

var version = "dev"

// openRequest is forwarded to an already-running UI instance.
type openRequest struct {
	ChatJID string `json:"chatJid"`
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet("whatmessage-ui", flag.ContinueOnError)
	chat := fs.String("chat", "", "open this chat JID")
	smoke := fs.Bool("smoke-test", false, "render an offline fixture offscreen and exit")
	dark := fs.Bool("dark", false, "use the dark palette with --smoke-test")
	capture := fs.String("capture", "", "save the offline fixture window to this PNG path")
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}
	if *capture != "" && !*smoke {
		fmt.Fprintln(os.Stderr, "--capture requires --smoke-test")
		return 2
	}

	paths, err := config.ResolvePaths()
	if err != nil {
		fmt.Fprintf(os.Stderr, "path error: %v\n", err)
		return 1
	}
	if err := os.MkdirAll(paths.RuntimeDir, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "runtime dir: %v\n", err)
		return 1
	}
	_ = os.Chmod(paths.RuntimeDir, 0o700)

	// Single instance: forward the requested chat to the running window.
	if !*smoke {
		if forwarded := forwardToExisting(paths.UISocket(), *chat); forwarded {
			return 0
		}
	}

	listener, err := listenUI(paths.UISocket(), *smoke)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ui socket: %v\n", err)
		return 1
	}
	if listener != nil {
		defer listener.Close()
		defer os.Remove(paths.UISocket())
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var app *ui.App
	if *smoke {
		app = ui.NewFixtureApp(*dark)
	} else {
		app = ui.NewApp(paths.ControlSocket())
	}
	defer app.Close()

	var smokeResult chan error
	if *smoke {
		// Offscreen smoke test: render the fixture, optionally capture it, then quit.
		os.Setenv("QT_QPA_PLATFORM", "offscreen")
		smokeResult = make(chan error, 1)
		go func() {
			time.Sleep(750 * time.Millisecond)
			var err error
			if *capture != "" {
				err = app.SaveScreenshot(*capture)
			}
			smokeResult <- err
			app.Quit()
		}()
	}

	if listener != nil {
		go acceptForwarded(listener, app)
	}
	code := app.Run(ctx, *chat)
	if smokeResult != nil {
		if err := <-smokeResult; err != nil {
			fmt.Fprintf(os.Stderr, "smoke test: %v\n", err)
			return 1
		}
	}
	return code
}

// forwardToExisting tries to send the chat JID to a running UI instance.
func forwardToExisting(socketPath, chatJID string) bool {
	conn, err := net.DialTimeout("unix", socketPath, 300*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = json.NewEncoder(conn).Encode(openRequest{ChatJID: chatJID})
	return true
}

func listenUI(socketPath string, smoke bool) (net.Listener, error) {
	if smoke {
		return nil, nil
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(socketPath, 0o600)
	return listener, nil
}

// acceptForwarded receives chat-open requests from new invocations. The
// request is handed to the app through its event loop via a small callback.
func acceptForwarded(listener net.Listener, app *ui.App) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			defer c.Close()
			_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
			var req openRequest
			if err := json.NewDecoder(bufio.NewReader(c)).Decode(&req); err != nil {
				return
			}
			if req.ChatJID != "" {
				app.OpenChatExternal(req.ChatJID)
			}
		}(conn)
	}
}
