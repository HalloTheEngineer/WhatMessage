//go:build ui

// Package ui implements the native Qt 6 Widgets client. All Qt access happens
// on the Qt main thread; network and event work runs in goroutines and is
// marshalled back with mainthread.
package ui

import (
	"fmt"
	"sync"

	qt "github.com/mappu/miqt/qt6"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/ui/state"
)

// Item roles exposed by the models.
const (
	RoleObject = int(qt.UserRole) + 1
)

// ChatModel adapts state.ChatList to QAbstractListModel.
type ChatModel struct {
	*qt.QAbstractListModel
	mu    sync.RWMutex
	state *state.ChatList
	items []model.Chat
}

// NewChatModel creates a chat list model.
func NewChatModel(st *state.ChatList) *ChatModel {
	m := &ChatModel{QAbstractListModel: qt.NewQAbstractListModel(), state: st}
	m.refresh()
	m.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent != nil && parent.IsValid() {
			return 0
		}
		m.mu.RLock()
		defer m.mu.RUnlock()
		return len(m.items)
	})
	m.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() {
			return qt.NewQVariant()
		}
		m.mu.RLock()
		defer m.mu.RUnlock()
		row := index.Row()
		if row < 0 || row >= len(m.items) {
			return qt.NewQVariant()
		}
		chat := m.items[row]
		switch qt.ItemDataRole(role) {
		case qt.DisplayRole:
			return qt.NewQVariant14(chat.Name)
		case qt.ToolTipRole:
			return qt.NewQVariant14(chat.LastMessagePreview)
		case qt.UserRole:
			return qt.NewQVariant14(chat.JID)
		case qt.UserRole + 1:
			return qt.NewQVariant4(chat.UnreadCount)
		case qt.UserRole + 2:
			return qt.NewQVariant8(chat.IsGroup)
		case qt.UserRole + 3:
			return qt.NewQVariant14(chat.LastMessagePreview)
		case qt.UserRole + 4:
			return qt.NewQVariant14(chat.LastMessageSender)
		}
		return qt.NewQVariant()
	})
	return m
}

// Refresh reloads the visible rows from state and resets the model.
func (m *ChatModel) Refresh() {
	m.mu.Lock()
	m.items = m.state.Chats()
	m.mu.Unlock()
	m.BeginResetModel()
	m.EndResetModel()
}

func (m *ChatModel) refresh() {
	m.mu.Lock()
	m.items = m.state.Chats()
	m.mu.Unlock()
}

// IndexForRow returns a top-level index using an explicit invalid parent.
// miqt's C++ binding does not accept a nil QModelIndex pointer.
func (m *ChatModel) IndexForRow(row int) *qt.QModelIndex {
	parent := qt.NewQModelIndex()
	defer parent.Delete()
	return m.QAbstractListModel.Index(row, 0, parent)
}

// RowCount returns the current row count.
func (m *ChatModel) RowCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.items)
}

// ChatAt returns the chat for a model row.
func (m *ChatModel) ChatAt(row int) (model.Chat, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if row < 0 || row >= len(m.items) {
		return model.Chat{}, false
	}
	return m.items[row], true
}

// MessageModel adapts state.Conversation to QAbstractListModel.
type MessageModel struct {
	*qt.QAbstractListModel
	mu    sync.RWMutex
	state *state.Conversation
	items []model.Message
}

// NewMessageModel creates a message list model.
func NewMessageModel(st *state.Conversation) *MessageModel {
	m := &MessageModel{QAbstractListModel: qt.NewQAbstractListModel(), state: st}
	m.refresh()
	m.OnRowCount(func(parent *qt.QModelIndex) int {
		if parent != nil && parent.IsValid() {
			return 0
		}
		m.mu.RLock()
		defer m.mu.RUnlock()
		return len(m.items)
	})
	m.OnData(func(index *qt.QModelIndex, role int) *qt.QVariant {
		if !index.IsValid() {
			return qt.NewQVariant()
		}
		m.mu.RLock()
		defer m.mu.RUnlock()
		row := index.Row()
		if row < 0 || row >= len(m.items) {
			return qt.NewQVariant()
		}
		msg := m.items[row]
		switch qt.ItemDataRole(role) {
		case qt.DisplayRole:
			return qt.NewQVariant14(msg.Body)
		case qt.ToolTipRole:
			detail := formatMessageTimestamp(msg.Timestamp)
			if status := statusDescription(msg); status != "" {
				if detail != "" {
					detail += " · "
				}
				detail += status
			}
			return qt.NewQVariant14(detail)
		case qt.UserRole:
			return qt.NewQVariant14(msg.ID)
		case qt.UserRole + 1:
			return qt.NewQVariant8(msg.FromMe)
		case qt.UserRole + 2:
			return qt.NewQVariant14(msg.SenderName)
		case qt.UserRole + 3:
			return qt.NewQVariant14(string(msg.Kind))
		case qt.UserRole + 4:
			return qt.NewQVariant14(msg.QuoteBody)
		case qt.UserRole + 5:
			return qt.NewQVariant6(msg.Timestamp.UnixMilli())
		}
		return qt.NewQVariant()
	})
	return m
}

// Refresh reloads rows from state and resets the model.
func (m *MessageModel) Refresh() {
	m.mu.Lock()
	m.items = m.state.Messages()
	m.mu.Unlock()
	m.BeginResetModel()
	m.EndResetModel()
}

func (m *MessageModel) refresh() {
	m.mu.Lock()
	m.items = m.state.Messages()
	m.mu.Unlock()
}

// MessageAt returns the message for a model row.
func (m *MessageModel) MessageAt(row int) (model.Message, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if row < 0 || row >= len(m.items) {
		return model.Message{}, false
	}
	return m.items[row], true
}

// RowCount returns the current row count.
func (m *MessageModel) RowCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.items)
}

// Describe returns a debug string for smoke tests.
func (m *MessageModel) Describe() string {
	return fmt.Sprintf("%d messages", m.RowCount())
}
