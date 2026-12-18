//go:build ui

package ui

import (
	"context"
	"fmt"
	"os"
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

	window     *qt.QMainWindow
	chatView   *qt.QListView
	msgView    *qt.QListView
	search     *qt.QLineEdit
	composer   *qt.QPlainTextEdit
	sendButton *qt.QPushButton
	header     *qt.QLabel
	status     *qt.QLabel
	replyBar   *qt.QLabel

	mu       sync.Mutex
	selected string
	cancel   context.CancelFunc
	ready    bool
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
	a.search.SetPlaceholderText("Search chats…")
	a.search.SetAccessibleName("Search chats")
	sidebarLayout.AddWidget(a.search.QWidget)
	a.chatView = qt.NewQListView2()
	a.chatView.SetAccessibleName("Chat list")
	a.chatView.SetEditTriggers(qt.QAbstractItemView__NoEditTriggers)
	a.chatView.SetSelectionMode(qt.QAbstractItemView__SingleSelection)
	sidebarLayout.AddWidget2(a.chatView.QWidget, 1)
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
	paneLayout.AddWidget2(a.msgView.QWidget, 1)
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
	a.sendButton = qt.NewQPushButton2()
	a.sendButton.SetText("Send")
	a.sendButton.SetAccessibleName("Send message")
	composerLayout.AddWidget(a.sendButton.QWidget)
	paneLayout.AddWidget(composerRow)

	a.status = qt.NewQLabel2()
	a.status.SetText("")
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
	chats, err := a.client.Chats(ctx, "", nil, 200, 0)
	if err != nil {
		return err
	}
	a.chatState.SetChats(chats)
	mainthread.Start(func() { a.chatModel.Refresh() })
	return nil
}

func (a *App) openChat(ctx context.Context, jid string) error {
	a.mu.Lock()
	a.selected = jid
	a.mu.Unlock()
	a.convState.Open(jid)
	page, err := a.client.Messages(ctx, jid, "", 50)
	if err != nil {
		return err
	}
	a.convState.SetPage(page)
	chat, _ := a.chatState.Get(jid)
	mainthread.Start(func() {
		a.msgModel.Refresh()
		a.header.SetText(chat.Name)
		a.msgView.ScrollToBottom()
	})
	// Marking read is explicit; the daemon config controls automatic behavior.
	return nil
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
			a.convState.SetReply(nil)
			a.replyBar.SetVisible(false)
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
		chat, ok := evt.Data.(model.Chat)
		if !ok {
			if m, ok2 := evt.Data.(map[string]any); ok2 {
				chat = chatFromMap(m)
			} else {
				return
			}
		}
		a.chatState.Upsert(chat)
		mainthread.Start(func() { a.chatModel.Refresh() })
	case model.EventMessage:
		msg, ok := evt.Data.(model.Message)
		if !ok {
			if m, ok2 := evt.Data.(map[string]any); ok2 {
				msg = messageFromMap(m)
			} else {
				return
			}
		}
		if a.convState.ApplyMessage(msg) {
			mainthread.Start(func() { a.msgModel.Refresh() })
		}
		_ = a.refreshChats(context.Background())
	case model.EventConnection:
		// Connection state changes are reflected on the next refresh.
	}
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

// Minimal map decoders for SSE payloads (encoding/json decodes Data as any).
func chatFromMap(m map[string]any) model.Chat {
	var c model.Chat
	c.JID, _ = m["jid"].(string)
	c.Name, _ = m["name"].(string)
	c.Phone, _ = m["phone"].(string)
	c.IsGroup, _ = m["isGroup"].(bool)
	c.Pinned, _ = m["pinned"].(bool)
	c.Archived, _ = m["archived"].(bool)
	if n, ok := m["unreadCount"].(float64); ok {
		c.UnreadCount = int(n)
	}
	c.LastMessagePreview, _ = m["lastMessagePreview"].(string)
	c.LastMessageSender, _ = m["lastMessageSender"].(string)
	if s, ok := m["lastMessageAt"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			c.LastMessageAt = t
		}
	}
	return c
}

func messageFromMap(m map[string]any) model.Message {
	var msg model.Message
	msg.ChatJID, _ = m["chatJid"].(string)
	msg.ID, _ = m["id"].(string)
	msg.SenderJID, _ = m["senderJid"].(string)
	msg.SenderName, _ = m["senderName"].(string)
	msg.Body, _ = m["body"].(string)
	msg.QuoteID, _ = m["quoteId"].(string)
	msg.QuoteBody, _ = m["quoteBody"].(string)
	msg.FromMe, _ = m["fromMe"].(bool)
	msg.Read, _ = m["read"].(bool)
	msg.Revoked, _ = m["revoked"].(bool)
	if s, ok := m["kind"].(string); ok {
		msg.Kind = model.Kind(s)
	}
	if s, ok := m["status"].(string); ok {
		msg.Status = model.Status(s)
	}
	if s, ok := m["timestamp"].(string); ok {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			msg.Timestamp = t
		}
	}
	return msg
}
