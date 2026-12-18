package store

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestConversationMigrationBackfillsWithoutLosingData(t *testing.T) {
	path := t.TempDir() + "/messages.db"
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	for version, name := range []string{"0001_initial.sql", "0002_message_payloads.sql"} {
		raw, err := migrations.ReadFile("migrations/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(raw)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)", version+1, time.Now().UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now().UTC().Truncate(time.Millisecond)
	previewAt := now.Add(-time.Hour)
	mutedUntil := now.Add(2 * time.Hour)
	createdAt := now.Add(-24 * time.Hour)
	updatedAt := now.Add(-time.Minute)
	if _, err := db.Exec(`INSERT INTO chats (
		jid, name, phone, is_group, muted_until, pinned, archived, unread_count,
		last_message_at, last_message_id, last_message_preview, last_message_sender, created_at, updated_at
	) VALUES (
		'conversation', 'Conversation', '123', 0, ?, 1, 1, 2,
		?, 'preview-id', 'preview', 'Preview sender', ?, ?
	)`, mutedUntil.UnixMilli(), previewAt.UnixMilli(), createdAt.UnixMilli(), updatedAt.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO chats (jid, name, created_at, updated_at)
		VALUES ('directory', 'Directory', ?, ?)`, createdAt.UnixMilli(), updatedAt.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	editedAt := now.Add(-2 * time.Hour)
	if _, err := db.Exec(`INSERT INTO messages (
		chat_jid, id, sender_jid, sender_name, timestamp, from_me, kind, body,
		quote_id, quote_body, status, read, edited_at, revoked, payload
	) VALUES (
		'conversation', 'message', 'sender', 'Sender', ?, 0, 'text', 'body',
		'quote-id', 'quote-body', 'delivered', 0, ?, 0, ?
	)`, now.UnixMilli(), editedAt.UnixMilli(), []byte{4, 5, 6}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	defer s.Close()
	conversation, found, err := s.Chat(context.Background(), "conversation")
	if err != nil || !found {
		t.Fatalf("conversation found=%v err=%v", found, err)
	}
	if !conversation.IsConversation || !conversation.LastActivityAt.Equal(now) {
		t.Fatalf("conversation activity = %+v", conversation)
	}
	if conversation.Name != "Conversation" || conversation.Phone != "123" || conversation.IsGroup ||
		!conversation.Pinned || !conversation.Archived || conversation.UnreadCount != 2 ||
		!conversation.MutedUntil.Equal(mutedUntil) || !conversation.LastMessageAt.Equal(previewAt) ||
		conversation.LastMessageID != "preview-id" || conversation.LastMessagePreview != "preview" ||
		conversation.LastMessageSender != "Preview sender" || !conversation.CreatedAt.Equal(createdAt) ||
		!conversation.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("conversation metadata changed: %+v", conversation)
	}
	directory, found, err := s.Chat(context.Background(), "directory")
	if err != nil || !found || directory.IsConversation || directory.Name != "Directory" ||
		!directory.CreatedAt.Equal(createdAt) || !directory.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("directory = %+v, found=%v err=%v", directory, found, err)
	}
	chats, err := s.Chats(context.Background(), ChatFilter{})
	if err != nil || len(chats) != 1 || chats[0].JID != "conversation" {
		t.Fatalf("default chats = %+v, %v", chats, err)
	}
	chats, err = s.Chats(context.Background(), ChatFilter{IncludeDirectory: true})
	if err != nil || len(chats) != 2 {
		t.Fatalf("all chats = %+v, %v", chats, err)
	}
	message, err := s.GetMessage(context.Background(), "conversation", "message")
	if err != nil {
		t.Fatal(err)
	}
	if message.SenderJID != "sender" || message.SenderName != "Sender" || !message.Timestamp.Equal(now) ||
		message.FromMe || message.Kind != model.KindText || message.Body != "body" ||
		message.QuoteID != "quote-id" || message.QuoteBody != "quote-body" || message.Status != model.StatusDelivered ||
		message.Read || !message.EditedAt.Equal(editedAt) || message.Revoked || string(message.Payload) != string([]byte{4, 5, 6}) {
		t.Fatalf("message changed: %+v", message)
	}
	var applied int
	if err := s.db.QueryRow("SELECT 1 FROM schema_migrations WHERE version = 3").Scan(&applied); err != nil || applied != 1 {
		t.Fatalf("migration 3 applied = %d, %v", applied, err)
	}
}
