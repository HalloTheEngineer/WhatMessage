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

	window            *qt.QMainWindow
	chatView          *qt.QListView
	msgView           *qt.QListView
	search            *qt.QLineEdit
	composer          *qt.QPlainTextEdit
	sendButton        *qt.QPushButton
	cancelReplyButton *qt.QPushButton
	syncButton        *qt.QPushButton
	recentButton      *qt.QPushButton
	olderButton       *qt.QPushButton
	header            *qt.QLabel
	status            *qt.QLabel
	replyBar          *qt.QLabel

	mu             sync.Mutex
	selected       string
	openGeneration uint64
	syncActive     bool
	cancel         context.CancelFunc
	ready          bool
}

// NewApp creates the UI application. Run must be called on the Qt main thread.
func NewApp(socketPath string) *App {
	return &App{
		client:    ipc.NewClient(socketPath),
		chatState: state.NewChatList(),
		convState: state.NewConversation(),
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
	a.wireSignals()

	runCtx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	go a.loadInitial(runCtx, initialChat)
	go a.watchEvents(runCtx)

	a.window.Show()
	a.ready = true
	code := qt.QApplication_Exec()
	a.Close()
	return code
}

func (a *App) buildWindow() {
	a.window = qt.NewQMainWindow2()
	a.window.SetWindowTitle("WhatMessage")
	a.window.Resize(1000, 700)

	splitter := qt.NewQSplitter2()
	a.window.SetCentralWidget(splitter.QWidget)

	// Sidebar
	sidebar := qt.NewQWidget2()
	sidebarLayout := qt.NewQVBoxLayout2()
	sidebar.SetLayout(sidebarLayout.QLayout)
	a.search = qt.NewQLineEdit2()
	a.search.SetPlaceholderText("Search conversations and contacts…")
	a.search.SetAccessibleName("Search conversations and contacts")
	sidebarLayout.AddWidget(a.search.QWidget)
	a.chatView = qt.NewQListView2()
	a.chatView.SetAccessibleName("Chat list")
	a.chatView.SetEditTriggers(qt.QAbstractItemView__NoEditTriggers)
	a.chatView.SetSelectionMode(qt.QAbstractItemView__SingleSelection)
	sidebarLayout.AddWidget2(a.chatView.QWidget, 1)
	a.syncButton = qt.NewQPushButton2()
	a.syncButton.SetText("Sync directory")
	a.syncButton.SetAccessibleName("Sync saved contacts and groups without downloading messages")
	sidebarLayout.AddWidget(a.syncButton.QWidget)
	a.recentButton = qt.NewQPushButton2()
	a.recentButton.SetText("Request recent metadata")
	a.recentButton.SetAccessibleName("Request recent conversation metadata; phone support varies; downloads no messages")
	a.recentButton.SetToolTip("Phone support varies. Directory search is not WhatsApp Web recency.")
	sidebarLayout.AddWidget(a.recentButton.QWidget)
	splitter.AddWidget(sidebar)

	// Conversation pane
	pane := qt.NewQWidget2()
	paneLayout := qt.NewQVBoxLayout2()
	pane.SetLayout(paneLayout.QLayout)
	a.header = qt.NewQLabel2()
	a.header.SetText("Select a chat")
	a.header.SetAccessibleName("Conversation title")
	paneLayout.AddWidget(a.header.QWidget)
	a.msgView = qt.NewQListView2()
	a.msgView.SetAccessibleName("Messages")
	a.msgView.SetEditTriggers(qt.QAbstractItemView__NoEditTriggers)
	a.msgView.SetSelectionMode(qt.QAbstractItemView__SingleSelection)
	a.msgView.SetContextMenuPolicy(qt.CustomContextMenu)
	paneLayout.AddWidget2(a.msgView.QWidget, 1)
	a.olderButton = qt.NewQPushButton2()
	a.olderButton.SetText("Load older messages")
	a.olderButton.SetAccessibleName("Load older messages from WhatsApp")
	a.olderButton.SetVisible(false)
	paneLayout.AddWidget(a.olderButton.QWidget)
	a.replyBar = qt.NewQLabel2()
	a.replyBar.SetVisible(false)
	paneLayout.AddWidget(a.replyBar.QWidget)

	composerRow := qt.NewQWidget2()
	composerLayout := qt.NewQHBoxLayout2()
	composerRow.SetLayout(composerLayout.QLayout)
	a.composer = qt.NewQPlainTextEdit2()
	a.composer.SetPlaceholderText("Message")
	a.composer.SetAccessibleName("Message composer")
	a.composer.SetMaximumHeight(90)
	composerLayout.AddWidget2(a.composer.QWidget, 1)
	a.cancelReplyButton = qt.NewQPushButton2()
	a.cancelReplyButton.SetText("Cancel reply")
	a.cancelReplyButton.SetAccessibleName("Cancel quoted reply")
	a.cancelReplyButton.SetVisible(false)
	composerLayout.AddWidget(a.cancelReplyButton.QWidget)
	a.sendButton = qt.NewQPushButton2()
	a.sendButton.SetText("Send")
	a.sendButton.SetAccessibleName("Send message")
	composerLayout.AddWidget(a.sendButton.QWidget)
	paneLayout.AddWidget(composerRow)

	a.status = qt.NewQLabel2()
	a.status.SetText("")
	a.status.SetWordWrap(true)
	paneLayout.AddWidget(a.status.QWidget)
	splitter.AddWidget(pane)
	splitter.SetSizes([]int{300, 700})
}

func (a *App) wireSignals() {
	a.search.OnTextChanged(func(text string) {
		a.chatState.SetQuery(text)
		mainthread.Wait(func() { a.chatModel.Refresh() })
	})
	a.chatView.OnClicked(func(index *qt.QModelIndex) {
		chat, ok := a.chatModel.ChatAt(index.Row())
		if ok {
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
	a.mu.Lock()
	a.selected = jid
	a.openGeneration++
	generation := a.openGeneration
	a.convState.Open(jid)
	a.mu.Unlock()
	mainthread.Start(func() {
		a.setReply(nil)
		a.header.SetText("Loading…")
		a.olderButton.SetVisible(true)
	})
	page, err := a.client.Messages(ctx, jid, "", 50)
	if err != nil {
		return err
	}
	a.mu.Lock()
	stale := generation != a.openGeneration || a.selected != jid
	if stale {
		a.mu.Unlock()
		return nil
	}
	if page.ChatJID != "" && page.ChatJID != jid {
		jid = page.ChatJID
		a.selected = jid
		a.convState.Open(jid)
	}
	a.convState.SetPage(page)
	chat, _ := a.chatState.Get(jid)
	a.mu.Unlock()
	name := chat.Name
	if name == "" {
		name = jid
	}
	mainthread.Start(func() {
		a.msgModel.Refresh()
		a.header.SetText(name)
		a.msgView.ScrollToBottom()
	})
	return nil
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
	body := strings.Join(strings.Fields(msg.Body), " ")
	if body == "" {
		body = string(msg.Kind)
	}
	runes := []rune(body)
	if len(runes) > 80 {
		body = string(runes[:79]) + "…"
	}
	a.replyBar.SetText(fmt.Sprintf("Reply to %s: %s", name, body))
	a.replyBar.SetVisible(true)
	a.cancelReplyButton.SetVisible(true)
}

func (a *App) sendCurrent() {
	a.mu.Lock()
	jid := a.selected
	a.mu.Unlock()
	if jid == "" {
		return
	}
	text := a.composer.ToPlainText()
	if text == "" {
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

// Quit asks the Qt event loop to exit. Safe to call from any goroutine.
func (a *App) Quit() {
	mainthread.Start(func() { qt.QCoreApplication_Quit() })
}

// Close stops background work.
func (a *App) Close() {
	if a.cancel != nil {
		a.cancel()
	}
}
