// Package model defines the shared domain types used by the daemon, the
// control API and the native UI. It has no transport or framework dependencies.
package model

import (
	"encoding/json"
	"time"
)

// Kind describes the display category of a message.
type Kind string

const (
	KindText     Kind = "text"
	KindImage    Kind = "image"
	KindVideo    Kind = "video"
	KindAudio    Kind = "audio"
	KindVoice    Kind = "voice"
	KindDocument Kind = "document"
	KindSticker  Kind = "sticker"
	KindLocation Kind = "location"
	KindContact  Kind = "contact"
	KindPoll     Kind = "poll"
	KindEvent    Kind = "event"
	KindSystem   Kind = "system"
	KindOther    Kind = "other"
)

// Status is the delivery/read state of an outgoing message.
type Status string

const (
	StatusPending   Status = "pending"
	StatusSent      Status = "sent"
	StatusDelivered Status = "delivered"
	StatusRead      Status = "read"
	StatusFailed    Status = "failed"
)

// Chat is one conversation visible in the native UI.
type Chat struct {
	JID                string    `json:"jid"`
	Name               string    `json:"name"`
	Phone              string    `json:"phone"`
	IsGroup            bool      `json:"isGroup"`
	MutedUntil         time.Time `json:"mutedUntil,omitempty"`
	Pinned             bool      `json:"pinned"`
	Archived           bool      `json:"archived"`
	UnreadCount        int       `json:"unreadCount"`
	LastMessageAt      time.Time `json:"lastMessageAt,omitempty"`
	LastMessageID      string    `json:"lastMessageId,omitempty"`
	LastMessagePreview string    `json:"lastMessagePreview,omitempty"`
	LastMessageSender  string    `json:"lastMessageSender,omitempty"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
}

// Muted reports whether the chat is currently muted at the given time.
func (c Chat) Muted(at time.Time) bool {
	return !c.MutedUntil.IsZero() && at.Before(c.MutedUntil)
}

// Message is one stored WhatsApp message.
type Message struct {
	ChatJID    string    `json:"chatJid"`
	ID         string    `json:"id"`
	SenderJID  string    `json:"senderJid,omitempty"`
	SenderName string    `json:"senderName,omitempty"`
	Timestamp  time.Time `json:"timestamp"`
	FromMe     bool      `json:"fromMe"`
	Kind       Kind      `json:"kind"`
	Body       string    `json:"body"`
	QuoteID    string    `json:"quoteId,omitempty"`
	QuoteBody  string    `json:"quoteBody,omitempty"`
	Status     Status    `json:"status,omitempty"`
	Read       bool      `json:"read"`
	EditedAt   time.Time `json:"editedAt,omitempty"`
	Revoked    bool      `json:"revoked"`
}

// Cursor identifies a position in a message page. It is opaque to clients.
type Cursor struct {
	Timestamp time.Time
	ID        string
}

// Page is a page of messages ordered newest first.
type Page struct {
	Messages []Message `json:"messages"`
	Before   string    `json:"before,omitempty"`
	HasOlder bool      `json:"hasOlder"`
}

// Connection describes the daemon's WhatsApp connection state.
type Connection struct {
	Connected bool `json:"connected"`
	Paired    bool `json:"paired"`
	Syncing   bool `json:"syncing"`
}

// EventType identifies a live update sent over the control API.
type EventType string

const (
	EventMessage    EventType = "message.upsert"
	EventChat       EventType = "chat.upsert"
	EventReceipt    EventType = "receipt"
	EventConnection EventType = "connection"
	EventSync       EventType = "sync"
)

// Event is one live update. Data is raw JSON decoded according to Type.
type Event struct {
	Type EventType       `json:"type"`
	Data json.RawMessage `json:"data"`
}

// NewEvent constructs an Event, marshalling data to JSON. It panics on a
// marshal error, which only happens for unsupported types (a programming error).
func NewEvent(typ EventType, data any) Event {
	raw, err := json.Marshal(data)
	if err != nil {
		panic("model.NewEvent: " + err.Error())
	}
	return Event{Type: typ, Data: raw}
}

// DecodeData unmarshals the event payload into out.
func (e Event) DecodeData(out any) error {
	if len(e.Data) == 0 {
		return nil
	}
	return json.Unmarshal(e.Data, out)
}
