// Package wa connects to WhatsApp via whatsmeow and turns incoming messages
// into KDE notifications.
package wa

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mdp/qrterminal/v3"
	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/HalloTheEngineer/WhatMessage/internal/config"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/notify"
	statusstore "github.com/HalloTheEngineer/WhatMessage/internal/status"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

// Notifier is the notification sink used by the WhatsApp client.
type Notifier interface {
	Send(ctx context.Context, n notify.Notification) error
}

type groupNameEntry struct {
	name    string
	expires time.Time
}

// Client owns the whatsmeow connection and the message pipeline.
type Client struct {
	cfg      config.Config
	log      zerolog.Logger
	store    *sqlstore.Container
	client   *whatsmeow.Client
	notify   Notifier
	status   *statusstore.Store
	avatar   *avatarCache
	messages *store.Store
	persist  *persistWorker
	sink     MessageSink

	ctx    context.Context
	cancel context.CancelFunc

	incoming  chan *events.Message
	ready     chan struct{}
	readyOnce sync.Once
	firstSync sync.Once
	fatal     chan error
	failOnce  sync.Once
	closeOnce sync.Once

	groupMu    sync.Mutex
	groupNames map[string]groupNameEntry

	dedupeMu sync.Mutex
	dedupe   map[types.MessageID]time.Time

	syncMu         sync.Mutex
	syncActive     *model.SyncState
	syncGeneration uint64
	syncTimeout    *time.Timer
	syncQuiet      *time.Timer
	syncCancel     context.CancelFunc
	syncAliases    map[string]struct{}

	directoryMu      sync.Mutex
	directoryClosing bool
	directoryWG      sync.WaitGroup
}

// New opens the encrypted SQLite store and prepares the WhatsApp client.
func New(ctx context.Context, cfg config.Config, paths config.Paths, log zerolog.Logger) (*Client, error) {
	dsn := "file:" + paths.DBFile + "?_foreign_keys=on&_busy_timeout=5000&_journal_mode=WAL"
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open WhatsApp store: %w", err)
	}
	container := sqlstore.NewWithDB(db, "sqlite3", waLog.Zerolog(log))
	if err := container.Upgrade(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("upgrade WhatsApp store: %w", err)
	}
	for _, path := range []string{paths.DBFile, paths.DBFile + "-wal", paths.DBFile + "-shm"} {
		_ = os.Chmod(path, 0o600)
	}
	device, err := container.GetFirstDevice(ctx)
	if err != nil {
		_ = container.Close()
		return nil, fmt.Errorf("load WhatsApp device: %w", err)
	}

	threshold := time.Duration(cfg.KeepaliveReconnectSeconds) * time.Second
	whatsmeow.KeepAliveMaxFailTime = threshold

	wm := whatsmeow.NewClient(device, waLog.Zerolog(log))
	wm.EmitAppStateEventsOnFullSync = true

	c := &Client{
		cfg:        cfg,
		log:        log.With().Str("component", "whatsapp").Logger(),
		store:      container,
		client:     wm,
		ctx:        ctx,
		ready:      make(chan struct{}),
		incoming:   make(chan *events.Message, 256),
		fatal:      make(chan error, 1),
		groupNames: make(map[string]groupNameEntry),
		dedupe:     make(map[types.MessageID]time.Time),
	}
	c.avatar = newAvatarCache(paths.AvatarDir, c.log, wm)
	c.avatar.Cleanup(30 * 24 * time.Hour)
	wm.AddEventHandler(c.handleEvent)
	return c, nil
}

// SetNotifier wires the notification sink.
func (c *Client) SetNotifier(n Notifier) {
	c.notify = n
}

// SetMessageStore enables local message persistence for the native UI. When
// store is nil the client behaves exactly as before: notifications only.
func (c *Client) SetMessageStore(s *store.Store, sink MessageSink) error {
	c.messages = s
	c.sink = sink
	if s == nil {
		c.persist = nil
		return nil
	}
	ctx := c.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if err := c.repairChatAliases(ctx, s); err != nil {
		c.messages = nil
		c.sink = nil
		c.persist = nil
		return fmt.Errorf("repair chat aliases: %w", err)
	}
	c.persist = newPersistWorker(c, s, sink)
	return nil
}

// SetStatus wires the status snapshot store.
func (c *Client) SetStatus(s *statusstore.Store) {
	c.status = s
	if s == nil {
		return
	}
	jid := ""
	if c.client.Store.ID != nil {
		jid = c.client.Store.ID.String()
	}
	s.SetConnection(false, c.client.Store.ID != nil, jid)
}

// Run connects (pairing first if needed) and processes messages until ctx ends.
func (c *Client) Run(ctx context.Context) error {
	c.ctx, c.cancel = context.WithCancel(ctx)
	defer c.Close()

	go c.worker()
	if c.persist != nil {
		c.persist.start(c.ctx)
	}

	if c.client.Store.ID == nil {
		if err := c.pair(c.ctx); err != nil {
			if c.ctx.Err() != nil {
				return nil
			}
			return err
		}
	} else if err := c.client.Connect(); err != nil {
		return fmt.Errorf("connect to WhatsApp: %w", err)
	}

	select {
	case <-c.ctx.Done():
		return nil
	case err := <-c.fatal:
		return err
	}
}

// Close disconnects and releases the store. It is safe to call more than once.
func (c *Client) Close() {
	c.closeOnce.Do(func() {
		c.directoryMu.Lock()
		c.directoryClosing = true
		c.directoryMu.Unlock()
		c.cancelSync("service stopped")
		if c.cancel != nil {
			c.cancel()
		}
		c.directoryWG.Wait()
		if c.persist != nil {
			c.persist.wg.Wait()
		}
		if c.client != nil {
			c.client.Disconnect()
		}
		if c.store != nil {
			_ = c.store.Close()
		}
		if c.status != nil {
			paired := c.client != nil && c.client.Store.ID != nil
			c.status.SetConnection(false, paired, "")
		}
	})
}

// Logout unlinks this companion device from WhatsApp.
func (c *Client) Logout(ctx context.Context) error {
	if c.client.Store.ID == nil {
		return errors.New("WhatsApp is not paired")
	}

	if !c.client.IsConnected() {
		connected := make(chan struct{})
		var once sync.Once
		handlerID := c.client.AddEventHandler(func(evt any) {
			if _, ok := evt.(*events.Connected); ok {
				once.Do(func() { close(connected) })
			}
		})
		defer c.client.RemoveEventHandler(handlerID)

		if err := c.client.Connect(); err != nil {
			return fmt.Errorf("connect to WhatsApp: %w", err)
		}
		select {
		case <-connected:
		case <-time.After(20 * time.Second):
			return errors.New("timed out waiting for WhatsApp connection")
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	logoutCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := c.client.Logout(logoutCtx); err != nil {
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

// IsConnected reports whether the WhatsApp session is currently connected.
func (c *Client) IsConnected() bool {
	return c.client != nil && c.client.IsConnected()
}

// Connection returns the current connection state for the control API.
func (c *Client) Connection() model.Connection {
	return model.Connection{
		Connected: c.IsConnected(),
		Paired:    c.client != nil && c.client.Store != nil && c.client.Store.ID != nil,
		Syncing:   c.syncRunning(),
	}
}

// SendText sends a text message, optionally quoting replyTo, and returns the
// WhatsApp message ID.
func (c *Client) SendText(ctx context.Context, jidString, text, replyTo string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("message is empty")
	}
	if c.client == nil || !c.client.IsConnected() {
		return "", model.ErrNotConnected
	}
	jid, err := types.ParseJID(jidString)
	if err != nil {
		return "", fmt.Errorf("parse chat JID: %w", err)
	}
	jid = c.canonicalJID(ctx, jid.ToNonAD())
	payload, quoted, err := c.buildTextMessage(ctx, jid, text, replyTo)
	if err != nil {
		return "", err
	}
	resp, err := c.client.SendMessage(ctx, c.protocolJID(ctx, jid), payload)
	if err != nil {
		return "", fmt.Errorf("send WhatsApp message: %w", err)
	}
	// Persist outgoing messages immediately so the UI shows them without
	// waiting for a server echo. The event handler will upsert the same ID.
	if c.persist != nil && resp.ID != "" {
		timestamp := resp.Timestamp
		if timestamp.IsZero() {
			timestamp = time.Now().UTC()
		}
		msg := model.Message{
			ChatJID:   jid.String(),
			ID:        resp.ID,
			Timestamp: timestamp,
			FromMe:    true,
			Kind:      model.KindText,
			Body:      text,
			Status:    model.StatusSent,
			Read:      true,
		}
		if quoted != nil {
			msg.QuoteID = quoted.ID
			msg.QuoteBody = quoted.Body
		}
		if c.client.Store.ID != nil {
			msg.SenderJID = c.client.Store.ID.ToNonAD().String()
			msg.SenderName = c.client.Store.PushName
		}
		msg.Payload, err = marshalMessagePayload(payload)
		if err != nil {
			c.log.Warn().Err(err).Msg("failed to marshal outgoing message payload")
		}
		c.canonicalMessageJIDs(ctx, &msg)
		inserted, err := c.messages.UpsertMessage(ctx, msg)
		if err != nil {
			c.log.Warn().Err(err).Msg("failed to store outgoing message")
		} else if c.sink != nil {
			c.sink.MessageStored(ctx, msg, inserted)
			if chat, found, err := c.messages.Chat(ctx, msg.ChatJID); err == nil && found {
				c.sink.ChatStored(ctx, chat)
			}
		}
	}
	return resp.ID, nil
}

func (c *Client) pair(ctx context.Context) error {
	if c.client.Store.ID != nil {
		return nil
	}
	phone := strings.TrimSpace(c.cfg.PairingPhone)
	backoff := 3 * time.Second
	for ctx.Err() == nil {
		var err error
		if phone != "" {
			err = c.pairWithCode(ctx, phone)
		} else {
			err = c.pairWithQR(ctx)
		}
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.log.Warn().Err(err).Msg("pairing attempt failed; retrying")
		c.client.Disconnect()
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (c *Client) pairWithQR(ctx context.Context) error {
	qrChan, err := c.client.GetQRChannel(ctx)
	if errors.Is(err, whatsmeow.ErrQRStoreContainsID) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create QR channel: %w", err)
	}
	if err := c.client.Connect(); err != nil {
		return fmt.Errorf("connect to WhatsApp: %w", err)
	}

	for item := range qrChan {
		switch item.Event {
		case whatsmeow.QRChannelEventCode:
			fmt.Fprintln(os.Stderr, "Scan this QR code with WhatsApp → Linked devices")
			qrterminal.GenerateWithConfig(item.Code, qrterminal.Config{
				Level:      qrterminal.L,
				Writer:     os.Stderr,
				HalfBlocks: true,
				QuietZone:  2,
			})
			c.log.Info().Dur("expires_in", item.Timeout).Msg("QR code ready")
		case whatsmeow.QRChannelSuccess.Event:
			c.log.Info().Msg("WhatsApp linked successfully")
			return nil
		case whatsmeow.QRChannelTimeout.Event:
			return errors.New("QR code expired")
		case whatsmeow.QRChannelEventError:
			if item.Error != nil {
				return item.Error
			}
			return errors.New("QR pairing failed")
		default:
			c.log.Debug().Str("event", item.Event).Msg("QR channel event")
		}
	}
	if c.client.Store.ID != nil {
		return nil
	}
	return errors.New("QR channel closed")
}

func (c *Client) pairWithCode(ctx context.Context, phone string) error {
	if err := c.client.Connect(); err != nil {
		return fmt.Errorf("connect to WhatsApp: %w", err)
	}

	var code string
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		code, err = c.client.PairPhone(ctx, phone, true, whatsmeow.PairClientChrome, "Chrome (Linux)")
		if err == nil {
			break
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return fmt.Errorf("request pairing code: %w", err)
	}

	fmt.Fprintf(os.Stderr, "\nPairing code: %s\n", code)
	fmt.Fprintln(os.Stderr, "Enter it in WhatsApp → Linked devices → Link with phone number")

	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		if c.client.Store.ID != nil {
			c.log.Info().Msg("WhatsApp linked successfully")
			return nil
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return errors.New("pairing code expired")
}

func (c *Client) worker() {
	select {
	case <-c.ready:
	case <-c.ctx.Done():
		return
	}
	for {
		select {
		case evt := <-c.incoming:
			c.processMessage(evt)
		case <-c.ctx.Done():
			return
		}
	}
}

func (c *Client) handleEvent(evt any) {
	switch v := evt.(type) {
	case *events.Message:
		if c.persist != nil && storable(v) {
			c.persist.enqueue(c.ctx, v)
		} else {
			c.enqueue(v)
		}
	case *events.HistorySync:
		if !c.shouldImportHistory(v) {
			c.log.Debug().Msg("ignoring unsolicited recent conversation chunk")
			break
		}
		if c.syncRunning() {
			conversations := v.Data.GetConversations()
			messages := 0
			for _, conversation := range conversations {
				messages += len(conversation.GetMessages())
			}
			c.log.Info().
				Str("sync_type", v.Data.GetSyncType().String()).
				Uint32("progress", v.Data.GetProgress()).
				Int("conversations", len(conversations)).
				Int("messages", messages).
				Msg("history sync chunk received")
		}
		if c.persist != nil {
			c.persist.enqueueHistory(c.ctx, v)
		}
	case *events.Connected:
		jid := ""
		if c.client.Store.ID != nil {
			jid = c.client.Store.ID.String()
		}
		c.log.Info().Str("jid", jid).Msg("connected to WhatsApp")
		c.status.SetConnection(true, true, jid)
		c.status.SetKeepalive(0, "")
		c.startStartupWindow()
	case *events.Disconnected:
		c.log.Warn().Msg("disconnected from WhatsApp; reconnecting")
		c.status.SetConnection(false, c.client.Store.ID != nil, "")
	case *events.LoggedOut:
		c.log.Error().Msg("WhatsApp session was logged out; clearing credentials")
		c.status.SetConnection(false, false, "")
		c.status.SetLastError("WhatsApp session logged out")
		delCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if c.client.Store.ID != nil {
			if err := c.client.Store.Delete(delCtx); err != nil {
				c.log.Error().Err(err).Msg("failed to clear WhatsApp credentials")
			}
		}
		cancel()
		c.fail(errors.New("WhatsApp session logged out; restarting to pair again"))
	case *events.StreamReplaced:
		c.status.SetConnection(false, c.client.Store.ID != nil, "")
		c.status.SetLastError("another WhatMessage instance is using this WhatsApp session")
		c.fail(errors.New("another WhatMessage instance is using this WhatsApp session"))
	case *events.KeepAliveTimeout:
		lastSuccess := time.Since(v.LastSuccess).Round(time.Second)
		c.status.SetKeepalive(v.ErrorCount, "last successful keepalive "+lastSuccess.String()+" ago")
		if v.ErrorCount == 1 {
			c.log.Warn().Int("failures", v.ErrorCount).Dur("since_last_success", lastSuccess).Msg("keepalive is failing; waiting for automatic reconnect")
		} else {
			c.log.Debug().Int("failures", v.ErrorCount).Dur("since_last_success", lastSuccess).Msg("keepalive still failing")
		}
	case *events.KeepAliveRestored:
		c.status.SetKeepalive(0, "")
		c.log.Info().Msg("keepalive restored")
	case *events.OfflineSyncCompleted:
		c.log.Debug().Int("count", v.Count).Msg("offline sync complete")
		c.markReady()
	case *events.GroupInfo:
		if v.Name != nil && strings.TrimSpace(v.Name.Name) != "" {
			c.setGroupName(v.JID, v.Name.Name, 24*time.Hour)
		}
	case *events.JoinedGroup:
		if strings.TrimSpace(v.GroupName.Name) != "" {
			c.setGroupName(v.JID, v.GroupName.Name, 24*time.Hour)
		}
	case *events.Picture:
		c.avatar.Invalidate(v.JID)
	}
}

// enqueueNotification queues an already-stored message for notification
// filtering. Storage and notification eligibility are separate decisions.
func (c *Client) enqueueNotification(evt *events.Message) {
	c.enqueue(evt)
}

func (c *Client) enqueue(evt *events.Message) {
	if evt == nil || evt.Message == nil || evt.Info.IsFromMe || evt.Info.Chat.IsEmpty() {
		return
	}
	chat := evt.Info.Chat.ToNonAD()
	if chat == types.StatusBroadcastJID {
		return
	}
	switch chat.Server {
	case types.BroadcastServer, types.NewsletterServer:
		return
	}
	isGroup := evt.Info.IsGroup || chat.Server == types.GroupServer
	if isGroup && !c.cfg.Notifications.ShowGroups {
		return
	}
	if evt.Info.Edit != "" {
		return
	}
	if Ignorable(evt.Message) {
		return
	}
	if c.isIgnored(c.ctx, chat) {
		return
	}
	select {
	case c.incoming <- evt:
	default:
		c.log.Warn().Msg("notification queue is full; dropping a message")
	}
}

func (c *Client) processMessage(evt *events.Message) {
	if c.expired(evt.Info.Timestamp) {
		return
	}
	if c.seen(evt.Info.ID) {
		return
	}
	chat := evt.Info.Chat.ToNonAD()
	senderJID := evt.Info.Sender.ToNonAD()
	if c.cfg.Notifications.IgnoreMuted && c.isMuted(chat) {
		c.log.Debug().Str("chat", chat.String()).Msg("skipping muted chat")
		return
	}

	body := BodyWithQuote(evt.Message, c.cfg.Notifications.QuotePreviewChars)
	if body == "" {
		return
	}
	mentionCtx, cancelMentions := context.WithTimeout(c.ctx, 2*time.Second)
	body = c.resolveMentions(mentionCtx, evt.Message, body, c.cfg.Notifications.QuotePreviewChars > 0)
	cancelMentions()

	isGroup := evt.Info.IsGroup || chat.Server == types.GroupServer
	sender := c.senderName(evt.Info)
	summary := sender
	if isGroup {
		group := c.groupName(chat)
		summary = group
		body = sender + ": " + body
	}
	summary = Collapse(summary)
	if summary == "" {
		summary = "WhatsApp"
	}
	body = TruncateRunes(body, c.cfg.Notifications.MaxBodyChars)
	if body == "" {
		body = "(empty message)"
	}

	avatarPath := ""
	if c.cfg.Notifications.Avatars {
		avatarJID := chat
		if !isGroup {
			avatarJID = senderJID
		}
		avatarPath = c.avatar.Path(c.ctx, avatarJID)
	}

	phone := ""
	if !isGroup {
		phone = phoneUser(evt.Info)
	}

	targetChat := c.canonicalJID(c.ctx, chat)
	if phone == "" && !isGroup && targetChat.Server == types.DefaultUserServer {
		phone = targetChat.User
	}
	n := notify.Notification{
		Summary:          summary,
		Body:             body,
		AvatarPath:       avatarPath,
		ReplyPlaceholder: "Reply to " + summary,
		EnableReply:      c.cfg.Notifications.InlineReply,
		EnableOpen:       c.cfg.Notifications.ClickToOpen,
		Urgency:          c.cfg.UrgencyByte(),
		Target: notify.Target{
			ChatJID:  targetChat.String(),
			ChatName: summary,
			Phone:    phone,
			IsGroup:  isGroup,
		},
	}
	if c.notify == nil {
		return
	}
	sendCtx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	if err := c.notify.Send(sendCtx, n); err != nil {
		c.log.Warn().Err(err).Str("chat", summary).Msg("failed to post notification")
		c.status.SetLastError("notification failed: " + err.Error())
		return
	}
	c.log.Debug().Str("chat", summary).Bool("group", isGroup).Msg("notification posted")
}

func (c *Client) startStartupWindow() {
	c.firstSync.Do(func() {
		if c.cfg.StartupSyncTimeoutSeconds <= 0 {
			c.markReady()
			return
		}
		go func() {
			timer := time.NewTimer(time.Duration(c.cfg.StartupSyncTimeoutSeconds) * time.Second)
			defer timer.Stop()
			select {
			case <-timer.C:
				c.markReady()
			case <-c.ctx.Done():
			}
		}()
	})
}

func (c *Client) markReady() {
	c.readyOnce.Do(func() { close(c.ready) })
}

func (c *Client) fail(err error) {
	c.failOnce.Do(func() {
		select {
		case c.fatal <- err:
		default:
		}
	})
}

func (c *Client) expired(ts time.Time) bool {
	if c.cfg.Notifications.MaxAgeMinutes <= 0 || ts.IsZero() {
		return false
	}
	return time.Since(ts) > time.Duration(c.cfg.Notifications.MaxAgeMinutes)*time.Minute
}

func (c *Client) seen(id types.MessageID) bool {
	if id == "" {
		return false
	}
	now := time.Now()
	c.dedupeMu.Lock()
	defer c.dedupeMu.Unlock()
	if at, ok := c.dedupe[id]; ok && now.Sub(at) < 10*time.Minute {
		return true
	}
	c.dedupe[id] = now
	if len(c.dedupe) > 2000 {
		cutoff := now.Add(-10 * time.Minute)
		for key, at := range c.dedupe {
			if at.Before(cutoff) {
				delete(c.dedupe, key)
			}
		}
	}
	return false
}

func (c *Client) isMuted(jid types.JID) bool {
	if c.client.Store.ChatSettings == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()
	settings, err := c.chatSettings(ctx, jid)
	if err != nil || !settings.Found {
		return false
	}
	return !settings.MutedUntil.IsZero() && time.Now().Before(settings.MutedUntil)
}

func (c *Client) senderName(info types.MessageInfo) string {
	if name := strings.TrimSpace(info.PushName); name != "" {
		return name
	}
	if c.client.Store.Contacts != nil {
		ctx, cancel := context.WithTimeout(c.ctx, time.Second)
		contact, err := c.client.Store.Contacts.GetContact(ctx, info.Sender.ToNonAD())
		cancel()
		if err == nil && contact.Found {
			for _, name := range []string{contact.FullName, contact.FirstName, contact.PushName, contact.BusinessName} {
				if name = strings.TrimSpace(name); name != "" {
					return name
				}
			}
		}
	}
	return displayJID(info.Sender.ToNonAD())
}

func (c *Client) groupName(jid types.JID) string {
	key := jid.String()
	c.groupMu.Lock()
	entry, ok := c.groupNames[key]
	c.groupMu.Unlock()
	if ok && time.Now().Before(entry.expires) {
		return entry.name
	}

	ctx, cancel := context.WithTimeout(c.ctx, 3*time.Second)
	defer cancel()
	info, err := c.client.GetGroupInfo(ctx, jid)
	if err != nil || info == nil {
		c.log.Debug().Err(err).Str("jid", key).Msg("failed to fetch group info")
		c.setGroupName(jid, jid.User, 2*time.Minute)
		return jid.User
	}
	name := strings.TrimSpace(info.GroupName.Name)
	if name == "" {
		name = jid.User
	}
	c.setGroupName(jid, name, time.Hour)
	return name
}

func (c *Client) setGroupName(jid types.JID, name string, ttl time.Duration) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	c.groupMu.Lock()
	c.groupNames[jid.String()] = groupNameEntry{name: name, expires: time.Now().Add(ttl)}
	c.groupMu.Unlock()
}

func displayJID(jid types.JID) string {
	if jid.Server == types.DefaultUserServer && jid.User != "" {
		return "+" + jid.User
	}
	return "WhatsApp user"
}

func phoneUser(info types.MessageInfo) string {
	for _, jid := range []types.JID{info.Chat, info.SenderAlt, info.Sender, info.RecipientAlt} {
		if jid.Server == types.DefaultUserServer && jid.User != "" {
			return jid.User
		}
	}
	return ""
}
