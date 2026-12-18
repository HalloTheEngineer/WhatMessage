//go:build ui

package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	qt "github.com/mappu/miqt/qt6"
	"github.com/mappu/miqt/qt6/mainthread"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/ui/state"
)

// App owns the native window, models and control API client.
type App struct {
	client *ipc.Client

	chatState *state.ChatList
	convState *state.Conversation
	chatModel *ChatModel
	msgModel  *MessageModel
	theme     *Theme
	avatars   *AvatarCache

	chatDelegate    *ChatDelegate
	messageDelegate *MessageDelegate

	window            *qt.QMainWindow
	chatView          *qt.QListView
	msgView           *qt.QListView
	search            *qt.QLineEdit
	composer          *Composer
	sendButton        *qt.QPushButton
	cancelReplyButton *qt.QPushButton
	syncButton        *qt.QPushButton
	recentButton      *qt.QPushButton
	olderButton       *qt.QPushButton
	header            *qt.QLabel
	headerSubtitle    *qt.QLabel
	headerAvatar      *AvatarWidget
	status            *qt.QLabel
	replyBar          *qt.QLabel

	mu               sync.Mutex
	selected         string
	openGeneration   uint64
	syncActive       bool
	cancel           context.CancelFunc
	ready            bool
	fixtureChat      *model.Chat
	fixtureDark      *bool
	fixtureAvatarJID string
	fixtureAvatar    []byte
	now              func() time.Time
}

// NewApp creates the UI application. Run must be called on the Qt main thread.
func NewApp(socketPath string) *App {
	var client *ipc.Client
	if socketPath != "" {
		client = ipc.NewClient(socketPath)
	}
	return &App{
		client:    client,
		avatars:   NewAvatarCache(client),
		chatState: state.NewChatList(),
		convState: state.NewConversation(),
		now:       time.Now,
	}
}

// Run builds the window and starts the Qt event loop. It blocks until the
// window closes.
func (a *App) Run(ctx context.Context, initialChat string) int {
	qt.NewQApplication(os.Args)
	a.buildWindow()
	a.chatModel = NewChatModel(a.chatState)
	a.msgModel = NewMessageModel(a.convState)
	a.chatView.SetModel(a.chatModel.QAbstractItemModel)
	a.msgView.SetModel(a.msgModel.QAbstractItemModel)
	a.chatDelegate = NewChatDelegate(a.chatModel, a.theme, a.avatars, a.now)
	a.messageDelegate = NewMessageDelegate(a.msgModel, a.theme, a.now)
	a.chatView.SetItemDelegate(a.chatDelegate.QStyledItemDelegate.QAbstractItemDelegate)
	a.msgView.SetItemDelegate(a.messageDelegate.QStyledItemDelegate.QAbstractItemDelegate)
	a.avatars.SetOnChange(func() {
		a.chatView.Viewport().Update()
		a.headerAvatar.Update()
	})
	a.chatModel.OnModelReset(func() { a.scheduleVisibleAvatars() })
	a.chatView.VerticalScrollBar().OnValueChanged(func(int) { a.scheduleVisibleAvatars() })
	a.chatView.VerticalScrollBar().OnRangeChanged(func(int, int) { a.scheduleVisibleAvatars() })
	a.chatView.OnResizeEvent(func(super func(*qt.QResizeEvent), event *qt.QResizeEvent) {
		super(event)
		a.scheduleVisibleAvatars()
	})
	a.wireSignals()

	runCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	if a.client != nil {
		go a.loadInitial(runCtx, initialChat)
		go a.watchEvents(runCtx)
	} else if a.fixtureChat != nil {
		a.avatars.setFixtureImage(a.fixtureAvatarJID, a.fixtureAvatar)
		a.showChatHeader(*a.fixtureChat)
		a.olderButton.SetVisible(true)
		a.sendButton.SetEnabled(false)
		a.syncButton.SetEnabled(false)
		a.recentButton.SetEnabled(false)
		a.olderButton.SetEnabled(false)
		a.status.SetText("Offline fixture · no network or sending")
		for row, chat := range a.chatState.Chats() {
			if chat.JID == a.fixtureChat.JID {
				a.chatView.SetCurrentIndex(a.chatModel.IndexForRow(row))
				break
			}
		}
	}

	a.window.Show()
	if a.fixtureChat != nil {
		mainthread.Start(func() { a.msgView.ScrollToBottom() })
	}
	a.scheduleVisibleAvatars()
	a.ready = true
	code := qt.QApplication_Exec()
	a.Close()
	return code
}

func (a *App) buildWindow() {
	a.window = qt.NewQMainWindow2()
	a.window.SetWindowTitle("WhatMessage")
	a.window.Resize(1100, 720)
	a.window.SetMinimumSize2(800, 600)
	if a.fixtureDark != nil {
		a.theme = NewThemeMode(*a.fixtureDark)
	} else {
		a.theme = NewTheme(a.window.QWidget)
	}

	splitter := qt.NewQSplitter2()
	a.window.SetCentralWidget(splitter.QWidget)

	// Sidebar
	sidebar := qt.NewQWidget2()
	setObjectName(sidebar, "sidebar")
	sidebarLayout := qt.NewQVBoxLayout2()
	sidebarLayout.SetContentsMargins(0, 0, 0, 0)
	sidebarLayout.SetSpacing(0)
	sidebar.SetLayout(sidebarLayout.QLayout)
	sidebarHeader := qt.NewQWidget2()
	setObjectName(sidebarHeader, "sidebarHeader")
	sidebarHeaderLayout := qt.NewQVBoxLayout2()
	sidebarHeaderLayout.SetContentsMargins(12, 12, 12, 8)
	sidebarHeaderLayout.SetSpacing(8)
	sidebarHeader.SetLayout(sidebarHeaderLayout.QLayout)
	sidebarTitle := qt.NewQLabel2()
	setObjectName(sidebarTitle, "headerTitle")
	sidebarTitle.SetText("Messages")
	sidebarHeaderLayout.AddWidget(sidebarTitle.QWidget)
	a.search = qt.NewQLineEdit2()
	setObjectName(a.search, "searchInput")
	a.search.SetPlaceholderText("Search conversations and contacts…")
	a.search.SetAccessibleName("Search conversations and contacts")
	a.search.SetClearButtonEnabled(true)
	sidebarHeaderLayout.AddWidget(a.search.QWidget)
	sidebarLayout.AddWidget(sidebarHeader)
	a.chatView = qt.NewQListView2()
	setObjectName(a.chatView, "chatView")
	a.chatView.SetAccessibleName("Chat list")
	a.chatView.SetEditTriggers(qt.QAbstractItemView__NoEditTriggers)
	a.chatView.SetSelectionMode(qt.QAbstractItemView__SingleSelection)
	a.chatView.SetUniformItemSizes(true)
	a.chatView.SetSpacing(0)
	sidebarLayout.AddWidget2(a.chatView.QWidget, 1)
	syncFooter := qt.NewQWidget2()
	syncFooterLayout := qt.NewQVBoxLayout2()
	syncFooterLayout.SetContentsMargins(8, 4, 8, 8)
	syncFooterLayout.SetSpacing(0)
	syncFooter.SetLayout(syncFooterLayout.QLayout)
	a.syncButton = qt.NewQPushButton2()
	setObjectName(a.syncButton, "syncButton")
	a.syncButton.SetText("Sync directory")
	a.syncButton.SetAccessibleName("Sync saved contacts and groups without downloading messages")
	syncFooterLayout.AddWidget(a.syncButton.QWidget)
	a.recentButton = qt.NewQPushButton2()
	setObjectName(a.recentButton, "recentButton")
	a.recentButton.SetText("Request recent metadata")
	a.recentButton.SetAccessibleName("Request recent conversation metadata; phone support varies; downloads no messages")
	a.recentButton.SetToolTip("Phone support varies. Directory search is not WhatsApp Web recency.")
	syncFooterLayout.AddWidget(a.recentButton.QWidget)
	sidebarLayout.AddWidget(syncFooter)
	splitter.AddWidget(sidebar)

	// Conversation pane
	pane := qt.NewQWidget2()
	setObjectName(pane, "conversationPane")
	paneLayout := qt.NewQVBoxLayout2()
	paneLayout.SetContentsMargins(0, 0, 0, 0)
	paneLayout.SetSpacing(0)
	pane.SetLayout(paneLayout.QLayout)
	headerWidget := qt.NewQWidget2()
	setObjectName(headerWidget, "conversationHeader")
	headerWidget.SetMinimumSize2(0, 64)
	headerLayout := qt.NewQHBoxLayout2()
	headerLayout.SetContentsMargins(12, 8, 12, 8)
	headerLayout.SetSpacing(12)
	headerWidget.SetLayout(headerLayout.QLayout)
	a.headerAvatar = NewAvatarWidget(a.theme, a.avatars)
	headerLayout.AddWidget(a.headerAvatar.QWidget)
	headerTextLayout := qt.NewQVBoxLayout2()
	headerTextLayout.SetContentsMargins(0, 0, 0, 0)
	headerTextLayout.SetSpacing(2)
	a.header = qt.NewQLabel2()
	setObjectName(a.header, "headerTitle")
	a.header.SetText("Select a chat")
	a.header.SetAccessibleName("Conversation title")
	headerTextLayout.AddWidget(a.header.QWidget)
	a.headerSubtitle = qt.NewQLabel2()
	setObjectName(a.headerSubtitle, "headerSubtitle")
	a.headerSubtitle.SetText("Choose a conversation")
	headerTextLayout.AddWidget(a.headerSubtitle.QWidget)
	headerLayout.AddLayout2(headerTextLayout.QLayout, 1)
	paneLayout.AddWidget(headerWidget)
	a.olderButton = qt.NewQPushButton2()
	setObjectName(a.olderButton, "olderButton")
	a.olderButton.SetText("Load older messages")
	a.olderButton.SetAccessibleName("Load older messages from WhatsApp")
	a.olderButton.SetVisible(false)
	paneLayout.AddWidget(a.olderButton.QWidget)
	a.msgView = qt.NewQListView2()
	setObjectName(a.msgView, "messageView")
	a.msgView.SetAccessibleName("Messages")
	a.msgView.SetEditTriggers(qt.QAbstractItemView__NoEditTriggers)
	a.msgView.SetSelectionMode(qt.QAbstractItemView__SingleSelection)
	a.msgView.SetContextMenuPolicy(qt.CustomContextMenu)
	a.msgView.SetUniformItemSizes(false)
	a.msgView.SetWordWrap(true)
	a.msgView.SetSpacing(0)
	a.msgView.SetVerticalScrollMode(qt.QAbstractItemView__ScrollPerPixel)
	paneLayout.AddWidget2(a.msgView.QWidget, 1)

	replyRow := qt.NewQWidget2()
	replyLayout := qt.NewQHBoxLayout2()
	replyLayout.SetContentsMargins(12, 6, 12, 0)
	replyLayout.SetSpacing(8)
	replyRow.SetLayout(replyLayout.QLayout)
	a.replyBar = qt.NewQLabel2()
	setObjectName(a.replyBar, "replyBar")
	a.replyBar.SetWordWrap(true)
	a.replyBar.SetVisible(false)
	replyLayout.AddWidget2(a.replyBar.QWidget, 1)
	a.cancelReplyButton = qt.NewQPushButton2()
	setObjectName(a.cancelReplyButton, "cancelReplyButton")
	a.cancelReplyButton.SetText("Cancel")
	a.cancelReplyButton.SetAccessibleName("Cancel quoted reply")
	a.cancelReplyButton.SetVisible(false)
	replyLayout.AddWidget(a.cancelReplyButton.QWidget)
	paneLayout.AddWidget(replyRow)

	composerRow := qt.NewQWidget2()
	composerRow.SetContentsMargins(12, 8, 12, 4)
	composerLayout := qt.NewQHBoxLayout2()
	composerLayout.SetContentsMargins(0, 0, 0, 0)
	composerLayout.SetSpacing(8)
	composerRow.SetLayout(composerLayout.QLayout)
	a.composer = NewComposer(a.sendCurrent)
	setObjectName(a.composer, "composer")
	a.composer.SetPlaceholderText("Message")
	a.composer.SetAccessibleName("Message composer; Enter sends and Shift+Enter adds a newline")
	a.composer.SetMinimumSize2(0, 48)
	a.composer.SetMaximumHeight(90)
	composerLayout.AddWidget2(a.composer.QWidget, 1)
	a.sendButton = qt.NewQPushButton2()
	setObjectName(a.sendButton, "sendButton")
	a.sendButton.SetText("Send")
	a.sendButton.SetAccessibleName("Send message")
	a.sendButton.SetMinimumSize2(72, 40)
	composerLayout.AddWidget(a.sendButton.QWidget)
	paneLayout.AddWidget(composerRow)

	a.status = qt.NewQLabel2()
	setObjectName(a.status, "statusLabel")
	a.status.SetText("")
	a.status.SetWordWrap(true)
	a.status.SetContentsMargins(12, 4, 12, 8)
	paneLayout.AddWidget(a.status.QWidget)
	splitter.AddWidget(pane)
	splitter.SetSizes([]int{340, 760})
	a.window.SetStyleSheet(a.theme.StyleSheet())
}

func (a *App) wireSignals() {
	a.search.OnTextChanged(func(text string) {
		a.chatState.SetQuery(text)
		mainthread.Wait(func() { a.chatModel.Refresh() })
	})
	a.chatView.OnClicked(func(index *qt.QModelIndex) {
		chat, ok := a.chatModel.ChatAt(index.Row())
		if ok && a.client != nil {
			go a.openChat(context.Background(), chat.JID)
		}
	})
	a.sendButton.OnClicked(func() { a.sendCurrent() })
	a.syncButton.OnClicked(func() { a.syncDirectory() })
	a.recentButton.OnClicked(func() { a.syncRecent() })
	a.olderButton.OnClicked(func() { a.loadOlder() })
	a.cancelReplyButton.OnClicked(func() { a.setReply(nil) })
	a.msgView.OnCustomContextMenuRequested(func(pos *qt.QPoint) {
		index := a.msgView.IndexAt(pos)
		if !index.IsValid() {
			return
		}
		msg, ok := a.msgModel.MessageAt(index.Row())
		if !ok || msg.Revoked {
			return
		}
		menu := qt.NewQMenu2()
		menu.AddActionWithText("Reply").OnTriggered(func() { a.setReply(&msg) })
		menu.ExecWithPos(a.msgView.MapToGlobalWithQPoint(pos))
	})
}

func (a *App) loadInitial(ctx context.Context, initialChat string) {
	if err := a.refreshChats(ctx); err != nil {
		a.setStatus(fmt.Sprintf("Cannot reach WhatMessage service: %v", err))
	}
	if initialChat != "" {
		if err := a.openChat(ctx, initialChat); err != nil {
			a.setStatus(fmt.Sprintf("Cannot open chat: %v", err))
		}
	}
}

func (a *App) refreshChats(ctx context.Context) error {
	const pageSize = 200
	var all []model.Chat
	for offset := 0; ; {
		chats, err := a.client.ChatsIncludingDirectory(ctx, "", nil, pageSize, offset)
		if err != nil {
			return err
		}
		all = append(all, chats...)
		if len(chats) < pageSize {
			break
		}
		offset += len(chats)
	}
	a.chatState.SetChats(all)
	mainthread.Start(func() { a.chatModel.Refresh() })
	return nil
}

func (a *App) openChat(ctx context.Context, jid string) error {
	requestedJID := jid
	a.mu.Lock()
	a.selected = requestedJID
	a.openGeneration++
	generation := a.openGeneration
	a.convState.Open(requestedJID)
	a.mu.Unlock()
	mainthread.Start(func() {
		if !a.isCurrentOpen(generation, requestedJID) {
			return
		}
		a.setReply(nil)
		a.header.SetText("Loading…")
		a.headerSubtitle.SetText("Opening conversation")
		chat, found := a.chatState.Get(requestedJID)
		if !found {
			chat = model.Chat{JID: requestedJID, Name: requestedJID, IsConversation: true}
		}
		a.headerAvatar.SetChat(chat.JID, chat.Name)
		a.avatars.Prefetch([]string{chat.JID})
		a.olderButton.SetVisible(true)
	})
	page, err := a.client.Messages(ctx, requestedJID, "", 50)
	if err != nil {
		if !a.isCurrentOpen(generation, requestedJID) {
			return nil
		}
		return err
	}
	a.mu.Lock()
	stale := generation != a.openGeneration || a.selected != requestedJID
	if stale {
		a.mu.Unlock()
		return nil
	}
	canonicalJID := requestedJID
	if page.ChatJID != "" && page.ChatJID != requestedJID {
		canonicalJID = page.ChatJID
		a.selected = canonicalJID
		a.convState.Open(canonicalJID)
	}
	a.convState.SetPage(page)
	chat, _ := a.chatState.Get(canonicalJID)
	a.mu.Unlock()
	if chat.JID == "" {
		chat = model.Chat{JID: canonicalJID, Name: canonicalJID, IsConversation: true}
	}
	mainthread.Start(func() {
		if !a.isCurrentOpen(generation, canonicalJID) {
			return
		}
		a.msgModel.Refresh()
		a.showChatHeader(chat)
		a.msgView.ScrollToBottom()
	})
	return nil
}

func (a *App) isCurrentOpen(generation uint64, jid string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return generation == a.openGeneration && a.selected == jid
}

func (a *App) beginSyncUI() bool {
	a.mu.Lock()
	if a.syncActive {
		a.mu.Unlock()
		return false
	}
	a.syncActive = true
	a.mu.Unlock()
	a.setSyncButtons(false)
	return true
}

func (a *App) endSyncUI() {
	a.mu.Lock()
	a.syncActive = false
	a.mu.Unlock()
	a.setSyncButtons(true)
}

func (a *App) setSyncButtons(enabled bool) {
	mainthread.Start(func() {
		a.syncButton.SetEnabled(enabled)
		a.recentButton.SetEnabled(true)
		a.olderButton.SetEnabled(enabled)
		a.syncButton.SetText("Sync directory")
		if enabled {
			a.recentButton.SetText("Request recent metadata")
		} else {
			a.recentButton.SetText("Cancel sync")
		}
	})
}

func (a *App) cancelActiveSync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := a.client.CancelSync(ctx); err != nil {
			a.setStatus(fmt.Sprintf("Cancel failed: %v", err))
			return
		}
		a.endSyncUI()
		a.setStatus("Sync cancelled")
	}()
}

func (a *App) syncRecent() {
	if a.client == nil {
		return
	}
	a.mu.Lock()
	active := a.syncActive
	a.mu.Unlock()
	if active {
		a.cancelActiveSync()
		return
	}
	if !a.beginSyncUI() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := a.client.SyncRecent(ctx, 0); err != nil {
			a.endSyncUI()
			a.setStatus(syncFailureText(model.SyncRecent, err.Error()))
		}
	}()
}

func (a *App) syncDirectory() {
	if a.client == nil {
		return
	}
	a.mu.Lock()
	active := a.syncActive
	a.mu.Unlock()
	if active || !a.beginSyncUI() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := a.client.SyncDirectory(ctx); err != nil {
			a.endSyncUI()
			a.setStatus(fmt.Sprintf("Sync failed: %v", err))
		}
	}()
}

func (a *App) loadOlder() {
	if a.client == nil {
		return
	}
	a.mu.Lock()
	jid := a.selected
	a.mu.Unlock()
	if jid == "" {
		return
	}
	before, hasLocalPage := a.convState.Before()
	if hasLocalPage && before != "" {
		go a.fetchOlder(jid, before)
		return
	}
	if !a.beginSyncUI() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := a.client.SyncHistory(ctx, jid, 50); err != nil {
			a.endSyncUI()
			a.setStatus(fmt.Sprintf("History request failed: %v", err))
		}
	}()
}

func (a *App) fetchOlder(jid, before string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	page, err := a.client.Messages(ctx, jid, before, 50)
	if err != nil {
		a.setStatus(fmt.Sprintf("Cannot load older messages: %v", err))
		return
	}
	a.mu.Lock()
	stale := a.selected != jid || (page.ChatJID != "" && page.ChatJID != jid)
	if !stale && len(page.Messages) > 0 {
		a.convState.PrependOlder(page)
	}
	a.mu.Unlock()
	if stale {
		return
	}
	if len(page.Messages) > 0 {
		mainthread.Start(func() { a.msgModel.Refresh() })
	}
}

func (a *App) syncFinished(state model.SyncState) {
	if state.Status != model.SyncComplete {
		return
	}
	go func() {
		if err := a.refreshChats(context.Background()); err != nil {
			a.setStatus(fmt.Sprintf("Sync completed, but refresh failed: %v", err))
			return
		}
		if state.Kind == model.SyncHistory && state.ChatJID != "" {
			a.mu.Lock()
			selected := a.selected
			a.mu.Unlock()
			if selected == state.ChatJID {
				before, _ := a.convState.Before()
				if before != "" {
					a.fetchOlder(state.ChatJID, before)
				} else if err := a.openChat(context.Background(), state.ChatJID); err != nil {
					a.setStatus(fmt.Sprintf("Cannot refresh chat: %v", err))
					return
				}
			}
		}
		switch state.Kind {
		case model.SyncDirectory:
			a.setStatus(fmt.Sprintf("Directory updated: %d contacts and groups; no messages downloaded", state.Chats))
		case model.SyncRecent:
			a.setStatus(fmt.Sprintf("Conversation metadata updated: %d chats; no messages downloaded", state.Chats))
		default:
			a.setStatus(fmt.Sprintf("Sync complete: %d chats, %d new messages", state.Chats, state.Messages))
		}
	}()
}

// setReply updates the quoted-reply bar. It must be called on the Qt thread.
func (a *App) setReply(msg *model.Message) {
	a.convState.SetReply(msg)
	if msg == nil {
		a.replyBar.SetText("")
		a.replyBar.SetVisible(false)
		a.cancelReplyButton.SetVisible(false)
		return
	}
	name := msg.SenderName
	if name == "" {
		name = "message"
	}
	body := ellipsizeRunes(messagePreview(*msg), 80)
	a.replyBar.SetText(fmt.Sprintf("Reply to %s: %s", name, body))
	a.replyBar.SetVisible(true)
	a.cancelReplyButton.SetVisible(true)
}

func (a *App) sendCurrent() {
	if a.client == nil {
		return
	}
	a.mu.Lock()
	jid := a.selected
	a.mu.Unlock()
	if jid == "" {
		return
	}
	text := a.composer.ToPlainText()
	if strings.TrimSpace(text) == "" {
		return
	}
	reply := a.convState.Reply()
	replyID := ""
	if reply != nil {
		replyID = reply.ID
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := a.client.Send(ctx, jid, text, replyID); err != nil {
			a.setStatus(fmt.Sprintf("Send failed: %v", err))
			return
		}
		mainthread.Start(func() {
			a.composer.Clear()
			a.setReply(nil)
			a.setStatus("")
		})
	}()
}

func (a *App) watchEvents(ctx context.Context) {
	for ctx.Err() == nil {
		events, errs := a.client.Events(ctx)
		for events != nil || errs != nil {
			select {
			case <-ctx.Done():
				return
			case evt, ok := <-events:
				if !ok {
					events = nil
					continue
				}
				a.handleEvent(evt)
			case err, ok := <-errs:
				if !ok {
					errs = nil
					continue
				}
				if err != nil && ctx.Err() == nil {
					a.setStatus("Connection lost; reconnecting…")
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
		if err := a.refreshChats(ctx); err == nil {
			a.setStatus("")
		}
	}
}

func (a *App) handleEvent(evt model.Event) {
	switch evt.Type {
	case model.EventChat:
		var chat model.Chat
		if err := evt.DecodeData(&chat); err != nil {
			return
		}
		a.chatState.Upsert(chat)
		mainthread.Start(func() { a.chatModel.Refresh() })
	case model.EventMessage:
		var msg model.Message
		if err := evt.DecodeData(&msg); err != nil {
			return
		}
		if a.convState.ApplyMessage(msg) {
			mainthread.Start(func() { a.msgModel.Refresh() })
		}
		_ = a.refreshChats(context.Background())
	case model.EventSync:
		var syncState model.SyncState
		if err := evt.DecodeData(&syncState); err != nil {
			return
		}
		switch syncState.Status {
		case model.SyncRunning:
			a.mu.Lock()
			a.syncActive = true
			a.mu.Unlock()
			a.setSyncButtons(false)
			label := "Syncing contacts and groups…"
			switch syncState.Kind {
			case model.SyncRecent:
				label = "Requesting conversation metadata…"
			case model.SyncHistory:
				label = "Loading older messages…"
			}
			if syncState.Progress > 0 && syncState.Progress < 100 {
				label = fmt.Sprintf("%s %d%%", label, syncState.Progress)
			}
			a.setStatus(label)
		case model.SyncComplete:
			a.endSyncUI()
			a.setStatus("Finalizing sync…")
			a.syncFinished(syncState)
		case model.SyncFailed:
			a.endSyncUI()
			a.setStatus(syncFailureText(syncState.Kind, syncState.Message))
		case model.SyncCancelled:
			a.endSyncUI()
			a.setStatus("Sync cancelled")
		}
	case model.EventConnection:
		var conn model.Connection
		if err := evt.DecodeData(&conn); err == nil && !conn.Connected {
			a.setStatus("WhatsApp disconnected")
		}
	}
}

func syncFailureText(kind model.SyncKind, message string) string {
	if kind != model.SyncRecent {
		return "Sync failed: " + message
	}
	detail := strings.TrimSpace(message)
	if detail == "" {
		detail = "request failed"
	}
	return "Conversation metadata unavailable: " + detail + "; directory search is not WhatsApp Web recency"
}

func (a *App) setStatus(text string) {
	mainthread.Start(func() { a.status.SetText(text) })
}

// OpenChatExternal opens a chat requested by another process. It is safe to
// call from any goroutine; the actual UI work is marshalled to the Qt thread.
func (a *App) OpenChatExternal(jid string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := a.openChat(ctx, jid); err != nil {
			a.setStatus(fmt.Sprintf("Cannot open chat: %v", err))
		}
		mainthread.Start(func() {
			a.window.Show()
			a.window.Raise()
			a.window.ActivateWindow()
		})
	}()
}

// SaveScreenshot captures the window on the Qt thread. It is used by the
// deterministic offscreen fixture mode.
func (a *App) SaveScreenshot(path string) error {
	var err error
	mainthread.Wait(func() {
		if a.window == nil {
			err = fmt.Errorf("window is not initialized")
			return
		}
		pixmap := a.window.Grab()
		defer deletePixmap(pixmap)
		if pixmap.IsNull() {
			err = fmt.Errorf("could not capture window")
			return
		}
		if !pixmap.Save(path) {
			err = fmt.Errorf("could not save screenshot to %s", path)
		}
	})
	return err
}

// Quit asks the Qt event loop to exit. Safe to call from any goroutine.
func (a *App) Quit() {
	mainthread.Start(func() { qt.QCoreApplication_Quit() })
}

// Close stops background work.
func (a *App) Close() {
	if a.cancel != nil {
		a.cancel()
	}
	a.avatars.Close()
}
