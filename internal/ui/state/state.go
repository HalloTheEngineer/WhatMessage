// Package state contains the native UI's pure Go state. It has no Qt
// dependency, so chat ordering, filtering, pagination and live updates are
// unit-tested without a display.
package state

import (
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

// ChatList is the sorted, filterable chat list shown in the sidebar.
type ChatList struct {
	mu           sync.RWMutex
	chats        map[string]model.Chat
	query        string
	showArchived bool
}

// NewChatList creates an empty chat list.
func NewChatList() *ChatList {
	return &ChatList{chats: make(map[string]model.Chat)}
}

// SetChats replaces the list with a freshly fetched page.
func (l *ChatList) SetChats(chats []model.Chat) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.chats = make(map[string]model.Chat, len(chats))
	for _, c := range chats {
		l.chats[c.JID] = c
	}
}

// Upsert inserts or updates one chat from a live event.
func (l *ChatList) Upsert(chat model.Chat) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.chats[chat.JID] = chat
}

// SetQuery changes the sidebar filter.
func (l *ChatList) SetQuery(query string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.query = strings.TrimSpace(query)
}

// SetArchived toggles whether archived chats are included.
func (l *ChatList) SetArchived(show bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.showArchived = show
}

// Chats returns the visible chats sorted by pinned, then recent activity.
func (l *ChatList) Chats() []model.Chat {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]model.Chat, 0, len(l.chats))
	q := strings.ToLower(l.query)
	for _, c := range l.chats {
		if c.Archived && !l.showArchived {
			continue
		}
		if !c.IsConversation && q == "" {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(c.Name), q) &&
			!strings.Contains(strings.ToLower(c.Phone), q) &&
			!strings.Contains(strings.ToLower(c.JID), q) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		leftActivity, rightActivity := out[i].ActivityAt(), out[j].ActivityAt()
		if !leftActivity.Equal(rightActivity) {
			return leftActivity.After(rightActivity)
		}
		leftName, rightName := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if leftName != rightName {
			return leftName < rightName
		}
		return out[i].JID < out[j].JID
	})
	return out
}

// Get returns one chat by JID.
func (l *ChatList) Get(jid string) (model.Chat, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	c, ok := l.chats[jid]
	return c, ok
}

// UnreadTotal returns the sum of unread messages across visible chats.
func (l *ChatList) UnreadTotal() int {
	l.mu.RLock()
	defer l.mu.RUnlock()
	total := 0
	for _, c := range l.chats {
		if !c.IsConversation {
			continue
		}
		if !c.Archived || l.showArchived {
			total += c.UnreadCount
		}
	}
	return total
}

// Conversation is the message state for one open chat.
type Conversation struct {
	mu       sync.RWMutex
	chatJID  string
	messages []model.Message // oldest first for display
	before   string
	hasOlder bool
	replyTo  *model.Message
}

// NewConversation creates an empty conversation.
func NewConversation() *Conversation { return &Conversation{} }

// Open resets the conversation for a chat.
func (c *Conversation) Open(chatJID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.chatJID = chatJID
	c.messages = nil
	c.before = ""
	c.hasOlder = false
	c.replyTo = nil
}

// ChatJID returns the currently open chat.
func (c *Conversation) ChatJID() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.chatJID
}

// SetPage replaces the conversation with the newest page. The API returns
// newest first; display order is oldest first.
func (c *Conversation) SetPage(page model.Page) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if page.ChatJID != "" {
		c.chatJID = page.ChatJID
	}
	c.messages = reverse(page.Messages)
	c.before = page.Before
	c.hasOlder = page.HasOlder
}

// PrependOlder adds an older page above the current messages, deduplicating
// by message ID.
func (c *Conversation) PrependOlder(page model.Page) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if page.ChatJID != "" && page.ChatJID != c.chatJID {
		return
	}
	older := reverse(page.Messages)
	seen := make(map[string]struct{}, len(c.messages))
	for _, m := range c.messages {
		seen[m.ID] = struct{}{}
	}
	merged := make([]model.Message, 0, len(older)+len(c.messages))
	for _, m := range older {
		if _, ok := seen[m.ID]; !ok {
			merged = append(merged, m)
			seen[m.ID] = struct{}{}
		}
	}
	c.messages = append(merged, c.messages...)
	if page.Before != "" {
		c.before = page.Before
	}
	c.hasOlder = page.HasOlder
}

// ApplyMessage inserts or updates a live message if it belongs to this chat.
func (c *Conversation) ApplyMessage(msg model.Message) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if msg.ChatJID != c.chatJID {
		return false
	}
	for i := range c.messages {
		if c.messages[i].ID == msg.ID {
			c.messages[i] = msg
			return true
		}
	}
	// Insert in timestamp order; live messages normally append at the end.
	idx := sort.Search(len(c.messages), func(i int) bool {
		return c.messages[i].Timestamp.After(msg.Timestamp)
	})
	c.messages = append(c.messages, model.Message{})
	copy(c.messages[idx+1:], c.messages[idx:])
	c.messages[idx] = msg
	return true
}

// Messages returns a snapshot of the display-ordered messages.
func (c *Conversation) Messages() []model.Message {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]model.Message, len(c.messages))
	copy(out, c.messages)
	return out
}

// Before returns the cursor for the next older page.
func (c *Conversation) Before() (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.before, c.hasOlder
}

// SetReply sets the message being replied to, or nil to clear it.
func (c *Conversation) SetReply(msg *model.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.replyTo = msg
}

// Reply returns the current reply target.
func (c *Conversation) Reply() *model.Message {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.replyTo
}

// DaySeparators returns the indices where a new day starts. Index 0 always
// starts a day when messages exist.
func (c *Conversation) DaySeparators() map[int]time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[int]time.Time)
	var lastDay time.Time
	for i, m := range c.messages {
		local := m.Timestamp.Local()
		day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, local.Location())
		if i == 0 || !day.Equal(lastDay) {
			out[i] = day
			lastDay = day
		}
	}
	return out
}

func reverse(in []model.Message) []model.Message {
	out := make([]model.Message, len(in))
	for i, m := range in {
		out[len(in)-1-i] = m
	}
	return out
}
