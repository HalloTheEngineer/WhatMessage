package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

const (
	defaultPageLimit = 50
	maxPageLimit     = 200
)

// ChatFilter narrows the chat list.
type ChatFilter struct {
	Query    string
	Archived *bool
	Limit    int
	Offset   int
}

// UpsertChat inserts or updates chat metadata without erasing newer values
// with empty ones.
func (s *Store) UpsertChat(ctx context.Context, chat model.Chat) error {
	now := time.Now().UTC().UnixMilli()
	chatJID := strings.TrimSpace(chat.JID)
	if chatJID == "" {
		return errors.New("chat JID is empty")
	}
	created := chat.CreatedAt
	if created.IsZero() {
		created = time.UnixMilli(now)
	}
	updated := chat.UpdatedAt
	if updated.IsZero() {
		updated = time.UnixMilli(now)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO chats (jid, name, phone, is_group, muted_until, pinned, archived,
			unread_count, last_message_at, last_message_id, last_message_preview,
			last_message_sender, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE chats.name END,
			phone = CASE WHEN excluded.phone != '' THEN excluded.phone ELSE chats.phone END,
			is_group = excluded.is_group,
			muted_until = excluded.muted_until,
			pinned = excluded.pinned,
			archived = excluded.archived,
			unread_count = MAX(chats.unread_count, excluded.unread_count),
			last_message_at = MAX(chats.last_message_at, excluded.last_message_at),
			last_message_id = CASE WHEN excluded.last_message_at >= chats.last_message_at AND excluded.last_message_id != ''
				THEN excluded.last_message_id ELSE chats.last_message_id END,
			last_message_preview = CASE WHEN excluded.last_message_at >= chats.last_message_at AND excluded.last_message_preview != ''
				THEN excluded.last_message_preview ELSE chats.last_message_preview END,
			last_message_sender = CASE WHEN excluded.last_message_at >= chats.last_message_at AND excluded.last_message_sender != ''
				THEN excluded.last_message_sender ELSE chats.last_message_sender END,
			created_at = MIN(chats.created_at, excluded.created_at),
			updated_at = MAX(chats.updated_at, excluded.updated_at)
	`,
		chatJID, chat.Name, chat.Phone, boolInt(chat.IsGroup), chat.MutedUntil.UnixMilli(),
		boolInt(chat.Pinned), boolInt(chat.Archived), chat.UnreadCount,
		chat.LastMessageAt.UnixMilli(), chat.LastMessageID, chat.LastMessagePreview,
		chat.LastMessageSender, created.UnixMilli(), updated.UnixMilli(),
	)
	if err != nil {
		return fmt.Errorf("upsert chat: %w", err)
	}
	return nil
}

// Chats returns chats ordered by pinned, then most recent message.
func (s *Store) Chats(ctx context.Context, filter ChatFilter) ([]model.Chat, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	query := `SELECT jid, name, phone, is_group, muted_until, pinned, archived,
		unread_count, last_message_at, last_message_id, last_message_preview,
		last_message_sender, created_at, updated_at FROM chats`
	var args []any
	var where []string
	if filter.Archived != nil {
		where = append(where, "archived = ?")
		args = append(args, boolInt(*filter.Archived))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		where = append(where, "(name LIKE ? OR phone LIKE ? OR jid LIKE ?)")
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY pinned DESC, last_message_at DESC, jid ASC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	defer rows.Close()
	var chats []model.Chat
	for rows.Next() {
		chat, err := scanChat(rows)
		if err != nil {
			return nil, err
		}
		chats = append(chats, chat)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list chats: %w", err)
	}
	return chats, nil
}

// Chat returns one chat by JID.
func (s *Store) Chat(ctx context.Context, jid string) (model.Chat, bool, error) {
	row := s.db.QueryRowContext(ctx, `SELECT jid, name, phone, is_group, muted_until, pinned, archived,
		unread_count, last_message_at, last_message_id, last_message_preview,
		last_message_sender, created_at, updated_at FROM chats WHERE jid = ?`, jid)
	chat, err := scanChat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Chat{}, false, nil
	}
	if err != nil {
		return model.Chat{}, false, err
	}
	return chat, true, nil
}

// MarkRead clears the unread count for a chat.
func (s *Store) MarkRead(ctx context.Context, jid string) error {
	res, err := s.db.ExecContext(ctx, "UPDATE chats SET unread_count = 0, updated_at = ? WHERE jid = ?", time.Now().UTC().UnixMilli(), jid)
	if err != nil {
		return fmt.Errorf("mark chat read: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx, "UPDATE messages SET read = 1 WHERE chat_jid = ? AND from_me = 0", jid)
	if err != nil {
		return fmt.Errorf("mark messages read: %w", err)
	}
	return nil
}

// SetUnread sets the unread count, used when importing history.
func (s *Store) SetUnread(ctx context.Context, jid string, count int) error {
	if count < 0 {
		count = 0
	}
	_, err := s.db.ExecContext(ctx, "UPDATE chats SET unread_count = ?, updated_at = ? WHERE jid = ?", count, time.Now().UTC().UnixMilli(), jid)
	if err != nil {
		return fmt.Errorf("set unread: %w", err)
	}
	return nil
}

// UpsertMessage stores a message and updates the chat preview. It returns true
// when the message was newly inserted. Incoming messages increment unread only
// on first insert. The operation is transactional and idempotent.
func (s *Store) UpsertMessage(ctx context.Context, msg model.Message) (bool, error) {
	if msg.ChatJID == "" || msg.ID == "" {
		return false, errors.New("message chat JID and ID are required")
	}
	if msg.Kind == "" {
		msg.Kind = model.KindText
	}
	if msg.Timestamp.IsZero() {
		msg.Timestamp = time.Now().UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin message upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	var exists int
	err = tx.QueryRowContext(ctx, "SELECT 1 FROM messages WHERE chat_jid = ? AND id = ?", msg.ChatJID, msg.ID).Scan(&exists)
	inserted := errors.Is(err, sql.ErrNoRows)
	if err != nil && !inserted {
		return false, fmt.Errorf("check message: %w", err)
	}

	now := time.Now().UTC().UnixMilli()
	if _, err := tx.ExecContext(ctx, `INSERT INTO chats (jid, name, created_at, updated_at, last_message_at)
		VALUES (?, '', ?, ?, ?) ON CONFLICT(jid) DO NOTHING`, msg.ChatJID, now, now, msg.Timestamp.UnixMilli()); err != nil {
		return false, fmt.Errorf("ensure chat: %w", err)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (chat_jid, id, sender_jid, sender_name, timestamp, from_me,
			kind, body, quote_id, quote_body, status, read, edited_at, revoked)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(chat_jid, id) DO UPDATE SET
			sender_jid = excluded.sender_jid,
			sender_name = CASE WHEN excluded.sender_name != '' THEN excluded.sender_name ELSE messages.sender_name END,
			timestamp = excluded.timestamp,
			from_me = excluded.from_me,
			kind = excluded.kind,
			body = excluded.body,
			quote_id = excluded.quote_id,
			quote_body = excluded.quote_body,
			status = CASE WHEN excluded.status != '' THEN excluded.status ELSE messages.status END,
			read = messages.read OR excluded.read,
			edited_at = excluded.edited_at,
			revoked = messages.revoked OR excluded.revoked
	`,
		msg.ChatJID, msg.ID, msg.SenderJID, msg.SenderName, msg.Timestamp.UnixMilli(),
		boolInt(msg.FromMe), string(msg.Kind), msg.Body, msg.QuoteID, msg.QuoteBody,
		string(msg.Status), boolInt(msg.Read), msg.EditedAt.UnixMilli(), boolInt(msg.Revoked),
	)
	if err != nil {
		return false, fmt.Errorf("upsert message: %w", err)
	}

	// Update chat preview if this message is at least as new as the current one.
	if _, err := tx.ExecContext(ctx, `
		UPDATE chats SET
			last_message_at = CASE WHEN ? > last_message_at THEN ? ELSE last_message_at END,
			last_message_id = CASE WHEN ? > last_message_at THEN ? ELSE last_message_id END,
			last_message_preview = CASE WHEN ? > last_message_at THEN ? ELSE last_message_preview END,
			last_message_sender = CASE WHEN ? > last_message_at THEN ? ELSE last_message_sender END,
			unread_count = CASE WHEN ? AND NOT ? THEN unread_count + 1 ELSE unread_count END,
			updated_at = ?
		WHERE jid = ?
	`,
		msg.Timestamp.UnixMilli(), msg.Timestamp.UnixMilli(),
		msg.Timestamp.UnixMilli(), msg.ID,
		msg.Timestamp.UnixMilli(), preview(msg),
		msg.Timestamp.UnixMilli(), msg.SenderName,
		inserted && !msg.FromMe, msg.Read,
		now, msg.ChatJID,
	); err != nil {
		return false, fmt.Errorf("update chat preview: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit message upsert: %w", err)
	}
	return inserted, nil
}

// UpsertMessages stores a batch of messages in one transaction. It is used
// for history import where per-message transactions would be too slow.
// Returns the number of newly inserted messages.
func (s *Store) UpsertMessages(ctx context.Context, messages []model.Message) (int, error) {
	if len(messages) == 0 {
		return 0, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin batch upsert: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	inserted := 0
	for _, msg := range messages {
		if msg.ChatJID == "" || msg.ID == "" {
			continue
		}
		if msg.Kind == "" {
			msg.Kind = model.KindText
		}
		if msg.Timestamp.IsZero() {
			msg.Timestamp = time.Now().UTC()
		}
		now := time.Now().UTC().UnixMilli()
		if _, err := tx.ExecContext(ctx, `INSERT INTO chats (jid, name, created_at, updated_at, last_message_at) VALUES (?, '', ?, ?, ?) ON CONFLICT(jid) DO NOTHING`,
			msg.ChatJID, now, now, msg.Timestamp.UnixMilli()); err != nil {
			return inserted, fmt.Errorf("ensure chat: %w", err)
		}
		var exists int
		err := tx.QueryRowContext(ctx, "SELECT 1 FROM messages WHERE chat_jid = ? AND id = ?", msg.ChatJID, msg.ID).Scan(&exists)
		isNew := errors.Is(err, sql.ErrNoRows)
		if err != nil && !isNew {
			return inserted, fmt.Errorf("check message: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO messages (chat_jid, id, sender_jid, sender_name, timestamp, from_me,
				kind, body, quote_id, quote_body, status, read, edited_at, revoked)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(chat_jid, id) DO UPDATE SET
				sender_jid = excluded.sender_jid,
				sender_name = CASE WHEN excluded.sender_name != '' THEN excluded.sender_name ELSE messages.sender_name END,
				timestamp = excluded.timestamp, from_me = excluded.from_me, kind = excluded.kind,
				body = excluded.body, quote_id = excluded.quote_id, quote_body = excluded.quote_body,
				status = CASE WHEN excluded.status != '' THEN excluded.status ELSE messages.status END,
				read = messages.read OR excluded.read, edited_at = excluded.edited_at,
				revoked = messages.revoked OR excluded.revoked
		`,
			msg.ChatJID, msg.ID, msg.SenderJID, msg.SenderName, msg.Timestamp.UnixMilli(),
			boolInt(msg.FromMe), string(msg.Kind), msg.Body, msg.QuoteID, msg.QuoteBody,
			string(msg.Status), boolInt(msg.Read), msg.EditedAt.UnixMilli(), boolInt(msg.Revoked),
		); err != nil {
			return inserted, fmt.Errorf("upsert message: %w", err)
		}
		if isNew {
			inserted++
		}
		// Update chat preview for the newest message in the batch.
		if _, err := tx.ExecContext(ctx, `
			UPDATE chats SET
				last_message_at = CASE WHEN ? > last_message_at THEN ? ELSE last_message_at END,
				last_message_id = CASE WHEN ? > last_message_at THEN ? ELSE last_message_id END,
				last_message_preview = CASE WHEN ? > last_message_at THEN ? ELSE last_message_preview END,
				last_message_sender = CASE WHEN ? > last_message_at THEN ? ELSE last_message_sender END,
				updated_at = ?
			WHERE jid = ?
		`,
			msg.Timestamp.UnixMilli(), msg.Timestamp.UnixMilli(),
			msg.Timestamp.UnixMilli(), msg.ID,
			msg.Timestamp.UnixMilli(), preview(msg),
			msg.Timestamp.UnixMilli(), msg.SenderName,
			now, msg.ChatJID,
		); err != nil {
			return inserted, fmt.Errorf("update chat preview: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return inserted, fmt.Errorf("commit batch upsert: %w", err)
	}
	return inserted, nil
}

// Messages returns a page of messages for a chat, newest first. Before is an
// opaque cursor from a previous page.
func (s *Store) Messages(ctx context.Context, chatJID, before string, limit int) (model.Page, error) {
	if limit <= 0 {
		limit = defaultPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}
	query := `SELECT chat_jid, id, sender_jid, sender_name, timestamp, from_me, kind, body,
		quote_id, quote_body, status, read, edited_at, revoked FROM messages WHERE chat_jid = ?`
	args := []any{chatJID}
	if before != "" {
		cursor, err := DecodeCursor(before)
		if err != nil {
			return model.Page{}, fmt.Errorf("invalid cursor: %w", err)
		}
		query += " AND (timestamp < ? OR (timestamp = ? AND id < ?))"
		args = append(args, cursor.Timestamp.UnixMilli(), cursor.Timestamp.UnixMilli(), cursor.ID)
	}
	query += " ORDER BY timestamp DESC, id DESC LIMIT ?"
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return model.Page{}, fmt.Errorf("list messages: %w", err)
	}
	defer rows.Close()
	var messages []model.Message
	for rows.Next() {
		msg, err := scanMessage(rows)
		if err != nil {
			return model.Page{}, err
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return model.Page{}, fmt.Errorf("list messages: %w", err)
	}
	page := model.Page{HasOlder: len(messages) > limit}
	if page.HasOlder {
		messages = messages[:limit]
	}
	page.Messages = messages
	if len(messages) > 0 {
		last := messages[len(messages)-1]
		page.Before = EncodeCursor(model.Cursor{Timestamp: last.Timestamp, ID: last.ID})
	}
	return page, nil
}

// SetStatus updates the delivery status of a message.
func (s *Store) SetStatus(ctx context.Context, chatJID, id string, status model.Status) error {
	res, err := s.db.ExecContext(ctx, "UPDATE messages SET status = ? WHERE chat_jid = ? AND id = ?", string(status), chatJID, id)
	if err != nil {
		return fmt.Errorf("set message status: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetRevoked marks a message as revoked.
func (s *Store) SetRevoked(ctx context.Context, chatJID, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE messages SET revoked = 1, body = '' WHERE chat_jid = ? AND id = ?", chatJID, id)
	if err != nil {
		return fmt.Errorf("revoke message: %w", err)
	}
	return nil
}

// ErrNotFound is returned when a requested row does not exist.
var ErrNotFound = errors.New("not found")

// EncodeCursor encodes a pagination cursor as <hex milliseconds>.<id>.
func EncodeCursor(cursor model.Cursor) string {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(cursor.Timestamp.UnixMilli()))
	return fmt.Sprintf("%x.%s", buf, cursor.ID)
}

// DecodeCursor decodes a pagination cursor.
func DecodeCursor(raw string) (model.Cursor, error) {
	parts := strings.SplitN(raw, ".", 2)
	if len(parts) != 2 || len(parts[0]) != 16 {
		return model.Cursor{}, errors.New("malformed cursor")
	}
	var ms int64
	if _, err := fmt.Sscanf(parts[0], "%016x", &ms); err != nil {
		return model.Cursor{}, errors.New("malformed cursor timestamp")
	}
	if parts[1] == "" {
		return model.Cursor{}, errors.New("empty cursor id")
	}
	return model.Cursor{Timestamp: time.UnixMilli(ms).UTC(), ID: parts[1]}, nil
}

func preview(msg model.Message) string {
	body := strings.TrimSpace(msg.Body)
	if body == "" {
		body = string(msg.Kind)
	}
	const max = 160
	runes := []rune(body)
	if len(runes) > max {
		return string(runes[:max-1]) + "…"
	}
	return body
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func intBool(v int) bool { return v != 0 }

func timeFromMilli(ms int64) time.Time {
	if ms == 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

type scanner interface {
	Scan(dest ...any) error
}

func scanChat(row scanner) (model.Chat, error) {
	var c model.Chat
	var muted, lastAt, created, updated int64
	var isGroup, pinned, archived int
	err := row.Scan(&c.JID, &c.Name, &c.Phone, &isGroup, &muted, &pinned, &archived,
		&c.UnreadCount, &lastAt, &c.LastMessageID, &c.LastMessagePreview,
		&c.LastMessageSender, &created, &updated)
	if err != nil {
		return model.Chat{}, fmt.Errorf("scan chat: %w", err)
	}
	c.IsGroup = intBool(isGroup)
	c.Pinned = intBool(pinned)
	c.Archived = intBool(archived)
	c.MutedUntil = timeFromMilli(muted)
	c.LastMessageAt = timeFromMilli(lastAt)
	c.CreatedAt = timeFromMilli(created)
	c.UpdatedAt = timeFromMilli(updated)
	return c, nil
}

func scanMessage(row scanner) (model.Message, error) {
	var m model.Message
	var ts, edited int64
	var fromMe, read, revoked int
	var kind, status string
	err := row.Scan(&m.ChatJID, &m.ID, &m.SenderJID, &m.SenderName, &ts, &fromMe,
		&kind, &m.Body, &m.QuoteID, &m.QuoteBody, &status, &read, &edited, &revoked)
	if err != nil {
		return model.Message{}, fmt.Errorf("scan message: %w", err)
	}
	m.Timestamp = timeFromMilli(ts)
	m.EditedAt = timeFromMilli(edited)
	m.FromMe = intBool(fromMe)
	m.Read = intBool(read)
	m.Revoked = intBool(revoked)
	m.Kind = model.Kind(kind)
	m.Status = model.Status(status)
	return m, nil
}
