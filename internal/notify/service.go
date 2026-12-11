// Package notify sends messages to the KDE notification server over D-Bus
// and handles click and inline-reply actions.
package notify

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/rs/zerolog"

	"github.com/HalloTheEngineer/WhatMessage/internal/config"
	statusstore "github.com/HalloTheEngineer/WhatMessage/internal/status"
)

const (
	busName    = "org.freedesktop.Notifications"
	objectPath = dbus.ObjectPath("/org/freedesktop/Notifications")
	iface      = "org.freedesktop.Notifications"
	appName    = "WhatMessage"
)

// Target identifies the chat a notification belongs to.
type Target struct {
	ChatJID  string
	ChatName string
	Phone    string
	IsGroup  bool
}

// Notification is one KDE notification.
type Notification struct {
	Summary          string
	Body             string
	AvatarPath       string
	ReplyPlaceholder string
	EnableReply      bool
	EnableOpen       bool
	Urgency          byte
	Target           Target
}

// ReplyHandler sends an inline reply to WhatsApp.
type ReplyHandler func(ctx context.Context, target Target, text string) error

type pending struct {
	target  Target
	created time.Time
}

// Service owns the session-bus connection and the notification id map.
type Service struct {
	cfg      config.Config
	log      zerolog.Logger
	iconPath string

	mu      sync.Mutex
	conn    *dbus.Conn
	obj     dbus.BusObject
	sigCh   chan *dbus.Signal
	ready   chan struct{}
	pending map[uint32]pending

	replyHandler ReplyHandler
	openHandler  func(ctx context.Context, target Target) error
	status       *statusstore.Store
}

// New creates a notification service. Run must be started before Send.
func New(cfg config.Config, log zerolog.Logger, iconPath string) *Service {
	return &Service{
		cfg:      cfg,
		log:      log.With().Str("component", "notify").Logger(),
		iconPath: iconPath,
		ready:    make(chan struct{}),
		pending:  make(map[uint32]pending),
	}
}

// SetReplyHandler wires inline replies to the WhatsApp client.
func (s *Service) SetReplyHandler(handler ReplyHandler) {
	s.mu.Lock()
	s.replyHandler = handler
	s.mu.Unlock()
}

// SetOpenHandler overrides the default URL opener (used by tests).
func (s *Service) SetOpenHandler(handler func(ctx context.Context, target Target) error) {
	s.mu.Lock()
	s.openHandler = handler
	s.mu.Unlock()
}

// SetStatus wires the status snapshot store.
func (s *Service) SetStatus(store *statusstore.Store) {
	s.mu.Lock()
	s.status = store
	s.mu.Unlock()
}

// Run connects to the session bus and reconnects if plasmashell restarts.
func (s *Service) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		conn, err := s.connect(ctx)
		if err != nil {
			s.log.Warn().Err(err).Msg("notification service unavailable; retrying")
			if !sleep(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}

		backoff = time.Second
		s.log.Info().Msg("connected to KDE notification service")
		s.loop(ctx, conn)
		s.disconnect()

		if ctx.Err() == nil {
			s.log.Warn().Msg("notification bus disconnected; reconnecting")
			if !sleep(ctx, time.Second) {
				return
			}
		}
	}
}

func (s *Service) connect(ctx context.Context) (*dbus.Conn, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("connect to session bus: %w", err)
	}

	obj := conn.Object(busName, objectPath)
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var serverName, vendor, version, specVersion string
	if call := obj.CallWithContext(checkCtx, iface+".GetServerInformation", 0); call.Err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("find notification server: %w", call.Err)
	} else if err := call.Store(&serverName, &vendor, &version, &specVersion); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("query notification server: %w", err)
	}
	s.log.Debug().Str("server", serverName).Str("version", version).Str("vendor", vendor).Msg("notification server detected")

	for _, member := range []string{"ActionInvoked", "NotificationReplied", "NotificationClosed"} {
		err := conn.AddMatchSignal(
			dbus.WithMatchObjectPath(objectPath),
			dbus.WithMatchInterface(iface),
			dbus.WithMatchMember(member),
		)
		if err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("subscribe to %s: %w", member, err)
		}
	}

	sigCh := make(chan *dbus.Signal, 64)
	conn.Signal(sigCh)

	s.mu.Lock()
	if s.ready != nil {
		close(s.ready)
		s.ready = nil
	}
	s.conn = conn
	s.obj = obj
	s.sigCh = sigCh
	s.pending = make(map[uint32]pending)
	s.mu.Unlock()

	return conn, nil
}

func (s *Service) loop(ctx context.Context, conn *dbus.Conn) {
	s.mu.Lock()
	sigCh := s.sigCh
	s.mu.Unlock()
	if sigCh == nil {
		return
	}

	for {
		select {
		case sig := <-sigCh:
			if sig != nil {
				s.handleSignal(ctx, sig)
			}
		case <-conn.Context().Done():
			return
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) disconnect() {
	s.mu.Lock()
	conn := s.conn
	s.conn = nil
	s.obj = nil
	s.sigCh = nil
	s.pending = make(map[uint32]pending)
	if s.ready == nil {
		s.ready = make(chan struct{})
	}
	s.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

// Send posts a notification. It briefly waits for the bus if Run is still
// connecting.
func (s *Service) Send(ctx context.Context, n Notification) error {
	obj, err := s.waitConnected(ctx)
	if err != nil {
		return err
	}

	actions := make([]string, 0, 4)
	if n.EnableOpen {
		actions = append(actions, "default", "Open")
	}
	if n.EnableReply {
		actions = append(actions, "inline-reply", "Reply")
	}

	hints := map[string]dbus.Variant{
		"urgency":       dbus.MakeVariant(n.Urgency),
		"category":      dbus.MakeVariant("im.received"),
		"desktop-entry": dbus.MakeVariant("whatmessage"),
	}
	if n.AvatarPath != "" {
		hints["image-path"] = dbus.MakeVariant(fileURI(n.AvatarPath))
	}
	if n.EnableReply {
		placeholder := n.ReplyPlaceholder
		if placeholder == "" {
			placeholder = "Reply"
		}
		hints["x-kde-reply-placeholder-text"] = dbus.MakeVariant(placeholder)
	}

	icon := s.appIcon()
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	call := obj.CallWithContext(callCtx, iface+".Notify", 0,
		appName,
		uint32(0),
		icon,
		n.Summary,
		n.Body,
		actions,
		hints,
		int32(-1),
	)
	if call.Err != nil {
		return fmt.Errorf("send notification: %w", call.Err)
	}
	var id uint32
	if err := call.Store(&id); err != nil {
		return fmt.Errorf("store notification id: %w", err)
	}

	s.mu.Lock()
	s.pending[id] = pending{target: n.Target, created: time.Now()}
	status := s.status
	s.pruneLocked()
	s.mu.Unlock()
	if status != nil {
		status.NotificationSent()
	}
	return nil
}

// appIcon returns the application icon shown in the notification header.
// Chat avatars are exposed separately through the image-path hint.
func (s *Service) appIcon() string {
	if s.iconPath != "" {
		return s.iconPath
	}
	return "whatmessage"
}

func (s *Service) waitConnected(ctx context.Context) (dbus.BusObject, error) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		obj := s.obj
		ready := s.ready
		s.mu.Unlock()
		if obj != nil {
			return obj, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("notification service is not connected")
		}
		if ready == nil {
			ready = closedChan()
		}
		select {
		case <-ready:
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *Service) handleSignal(ctx context.Context, sig *dbus.Signal) {
	if len(sig.Body) == 0 {
		return
	}
	id, ok := sig.Body[0].(uint32)
	if !ok {
		return
	}

	switch sig.Name {
	case iface + ".ActionInvoked":
		if len(sig.Body) < 2 {
			return
		}
		action, _ := sig.Body[1].(string)
		if action == "default" {
			if target, ok := s.lookup(id); ok {
				go s.open(ctx, target)
			}
		}
	case iface + ".NotificationReplied":
		if len(sig.Body) < 2 {
			return
		}
		text, _ := sig.Body[1].(string)
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		if target, ok := s.lookup(id); ok {
			go s.reply(ctx, target, text)
		}
	case iface + ".NotificationClosed":
		s.mu.Lock()
		delete(s.pending, id)
		s.mu.Unlock()
	}
}

func (s *Service) lookup(id uint32) (Target, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[id]
	if !ok {
		return Target{}, false
	}
	if time.Since(p.created) > time.Hour {
		delete(s.pending, id)
		return Target{}, false
	}
	return p.target, true
}

func (s *Service) reply(ctx context.Context, target Target, text string) {
	s.mu.Lock()
	handler := s.replyHandler
	s.mu.Unlock()
	if handler == nil {
		s.log.Warn().Msg("inline reply received but no reply handler is configured")
		return
	}

	replyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := handler(replyCtx, target, text); err != nil {
		s.log.Error().Err(err).Str("chat", target.ChatName).Msg("failed to send inline reply")
		s.mu.Lock()
		status := s.status
		s.mu.Unlock()
		if status != nil {
			status.SetLastError("inline reply failed: " + err.Error())
		}
		return
	}
	s.log.Info().Str("chat", target.ChatName).Msg("inline reply sent")
}

func (s *Service) open(ctx context.Context, target Target) {
	s.mu.Lock()
	handler := s.openHandler
	s.mu.Unlock()

	var err error
	if handler != nil {
		err = handler(ctx, target)
	} else {
		openCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err = openChat(openCtx, s.cfg.OpenCommand, chatURL(target))
	}
	if err != nil {
		s.log.Error().Err(err).Str("chat", target.ChatName).Msg("failed to open chat")
	}
}

func (s *Service) pruneLocked() {
	cutoff := time.Now().Add(-time.Hour)
	for id, p := range s.pending {
		if p.created.Before(cutoff) {
			delete(s.pending, id)
		}
	}
}

func chatURL(target Target) string {
	if target.IsGroup || target.Phone == "" {
		return "https://web.whatsapp.com/"
	}
	return "https://wa.me/" + url.PathEscape(target.Phone)
}

func fileURI(path string) string {
	u := url.URL{Scheme: "file", Path: path}
	return u.String()
}

func openChat(ctx context.Context, configured, target string) error {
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

func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

func closedChan() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}
