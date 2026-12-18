package store

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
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
	Query            string
	Archived         *bool
	IncludeDirectory bool
	Limit            int
	Offset           int
}

type chatUpsertMode uint8

const (
	chatUpsertLive chatUpsertMode = iota
	chatUpsertHistory
	chatUpsertDirectory
	chatUpsertRecent
)

// UpsertChat inserts or updates live chat metadata. Unread state and message
// previews are owned by the message pipeline and are never reset by metadata.
func (s *Store) UpsertChat(ctx context.Context, chat model.Chat) error {
	return s.upsertChat(ctx, chat, chatUpsertLive)
}

// ImportChat inserts history metadata without allowing an older sync to
// overwrite newer local names, flags, unread state, or previews.
func (s *Store) ImportChat(ctx context.Context, chat model.Chat) error {
	return s.upsertChat(ctx, chat, chatUpsertHistory)
}

// UpsertDirectoryChats refreshes contact/group names without promoting rows
// to conversations or resetting local state.
func (s *Store) UpsertDirectoryChats(ctx context.Context, chats []model.Chat) ([]model.Chat, error) {
	return s.upsertChatBatch(ctx, chats, chatUpsertDirectory)
}

// UpsertRecentChats updates server conversation membership and activity while
// preserving local mute, pin, archive, unread, and preview state.
func (s *Store) UpsertRecentChats(ctx context.Context, chats []model.Chat) ([]model.Chat, error) {
	return s.upsertChatBatch(ctx, chats, chatUpsertRecent)
}

func (s *Store) upsertChatBatch(ctx context.Context, chats []model.Chat, mode chatUpsertMode) ([]model.Chat, error) {
	byJID := make(map[string]model.Chat, len(chats))
	order := make([]string, 0, len(chats))
	for _, chat := range chats {
		chat.JID = strings.TrimSpace(chat.JID)
		if _, exists := byJID[chat.JID]; !exists {
			order = append(order, chat.JID)
		}
		byJID[chat.JID] = chat
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin chat batch: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, jid := range order {
		if err := upsertChatExec(ctx, tx, byJID[jid], mode); err != nil {
			return nil, err
		}
	}
	stored := make([]model.Chat, 0, len(order))
	for _, jid := range order {
		row := tx.QueryRowContext(ctx, `SELECT jid, name, phone, is_group, muted_until, pinned, archived,
			unread_count, last_message_at, last_message_id, last_message_preview,
			last_message_sender, created_at, updated_at, is_conversation, last_activity_at FROM chats WHERE jid = ?`, jid)
		chat, err := scanChat(row)
		if err != nil {
			return nil, fmt.Errorf("read chat batch: %w", err)
		}
		stored = append(stored, chat)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit chat batch: %w", err)
	}
	return stored, nil
}

type execContexter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *Store) upsertChat(ctx context.Context, chat model.Chat, mode chatUpsertMode) error {
	return upsertChatExec(ctx, s.db, chat, mode)
}

func upsertChatExec(ctx context.Context, db execContexter, chat model.Chat, mode chatUpsertMode) error {
	now := time.Now().UTC().UnixMilli()
	chat.JID = strings.TrimSpace(chat.JID)
	if chat.JID == "" {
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

	conflict := `
		name = CASE WHEN excluded.name != '' THEN excluded.name ELSE chats.name END,
		phone = CASE WHEN excluded.phone != '' THEN excluded.phone ELSE chats.phone END,
		is_group = excluded.is_group,
		muted_until = excluded.muted_until,
		pinned = excluded.pinned,
		archived = excluded.archived,
		unread_count = chats.unread_count,
		last_message_at = MAX(chats.last_message_at, excluded.last_message_at),
		last_message_id = CASE WHEN excluded.last_message_at >= chats.last_message_at AND excluded.last_message_id != ''
			THEN excluded.last_message_id ELSE chats.last_message_id END,
		last_message_preview = CASE WHEN excluded.last_message_at >= chats.last_message_at AND excluded.last_message_preview != ''
			THEN excluded.last_message_preview ELSE chats.last_message_preview END,
		last_message_sender = CASE WHEN excluded.last_message_at >= chats.last_message_at AND excluded.last_message_sender != ''
			THEN excluded.last_message_sender ELSE chats.last_message_sender END,
		is_conversation = MAX(chats.is_conversation, excluded.is_conversation),
		last_activity_at = MAX(chats.last_activity_at, excluded.last_activity_at),
		created_at = MIN(chats.created_at, excluded.created_at),
		updated_at = MAX(chats.updated_at, excluded.updated_at)
	`
	switch mode {
	case chatUpsertHistory:
		conflict = `
			name = CASE WHEN chats.name = '' AND excluded.name != '' THEN excluded.name ELSE chats.name END,
			phone = CASE WHEN chats.phone = '' AND excluded.phone != '' THEN excluded.phone ELSE chats.phone END,
			is_conversation = MAX(chats.is_conversation, excluded.is_conversation),
			last_activity_at = MAX(chats.last_activity_at, excluded.last_activity_at)
		`
	case chatUpsertDirectory:
		conflict = `
			name = CASE WHEN excluded.name != '' THEN excluded.name ELSE chats.name END,
			phone = CASE WHEN excluded.phone != '' THEN excluded.phone ELSE chats.phone END,
			is_group = excluded.is_group,
			updated_at = MAX(chats.updated_at, excluded.updated_at)
		`
	case chatUpsertRecent:
		conflict = `
			name = CASE
				WHEN excluded.name = '' THEN chats.name
				WHEN chats.is_group OR excluded.is_group THEN excluded.name
				WHEN chats.name = '' THEN excluded.name
				ELSE chats.name
			END,
			phone = CASE WHEN excluded.phone != '' THEN excluded.phone ELSE chats.phone END,
			is_group = excluded.is_group,
			is_conversation = MAX(chats.is_conversation, excluded.is_conversation),
			last_activity_at = MAX(chats.last_activity_at, excluded.last_activity_at),
			updated_at = MAX(chats.updated_at, excluded.updated_at)
		`
	}
	_, err := db.ExecContext(ctx, `
		INSERT INTO chats (jid, name, phone, is_group, muted_until, pinned, archived,
			unread_count, last_message_at, last_message_id, last_message_preview,
			last_message_sender, created_at, updated_at, is_conversation, last_activity_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
	`+conflict,
		chat.JID, chat.Name, chat.Phone, boolInt(chat.IsGroup), timeToMilli(chat.MutedUntil),
		boolInt(chat.Pinned), boolInt(chat.Archived), chat.UnreadCount,
		timeToMilli(chat.LastMessageAt), chat.LastMessageID, chat.LastMessagePreview,
		chat.LastMessageSender, created.UnixMilli(), updated.UnixMilli(),
		boolInt(chat.IsConversation), timeToMilli(chat.LastActivityAt),
	)
	if err != nil {
		return fmt.Errorf("upsert chat: %w", err)
	}
	return nil
}

// Chats returns conversations by default, ordered by pinned then effective activity.
// IncludeDirectory also returns saved contacts and groups for search.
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
		last_message_sender, created_at, updated_at, is_conversation, last_activity_at FROM chats`
	var args []any
	var where []string
	if !filter.IncludeDirectory {
		where = append(where, "is_conversation = 1")
	}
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
	query += " ORDER BY pinned DESC, MAX(last_activity_at, last_message_at) DESC, name COLLATE NOCASE ASC, jid ASC LIMIT ? OFFSET ?"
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
		last_message_sender, created_at, updated_at, is_conversation, last_activity_at FROM chats WHERE jid = ?`, jid)
	chat, err := scanChat(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Chat{}, false, nil
	}
	if err != nil {
		return model.Chat{}, false, err
	}
	return chat, true, nil
}

// MarkRead clears local unread state atomically. It does not send a WhatsApp
// read receipt; that is a separate, explicit operation.
func (s *Store) MarkRead(ctx context.Context, jid string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin mark read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, "UPDATE chats SET unread_count = 0, updated_at = ? WHERE jid = ?", time.Now().UTC().UnixMilli(), jid)
	if err != nil {
		return fmt.Errorf("mark chat read: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, "UPDATE messages SET read = 1 WHERE chat_jid = ? AND from_me = 0", jid); err != nil {
		return fmt.Errorf("mark messages read: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit mark read: %w", err)
	}
	return nil
}

// SetUnread sets the unread count explicitly.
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

// UpsertMessage stores a live message and updates the chat preview. It returns
// true only for a newly inserted message. Replays never increment unread twice.
func (s *Store) UpsertMessage(ctx context.Context, msg model.Message) (bool, error) {
	if err := normalizeMessage(&msg); err != nil {
		return false, err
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
	if err := ensureChatTx(ctx, tx, msg.ChatJID); err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (chat_jid, id, sender_jid, sender_name, timestamp, from_me,
			kind, body, quote_id, quote_body, status, read, edited_at, revoked, payload)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
			revoked = messages.revoked OR excluded.revoked,
			payload = COALESCE(messages.payload, excluded.payload)
	`,
		msg.ChatJID, msg.ID, msg.SenderJID, msg.SenderName, msg.Timestamp.UnixMilli(),
		boolInt(msg.FromMe), string(msg.Kind), msg.Body, msg.QuoteID, msg.QuoteBody,
		string(msg.Status), boolInt(msg.Read), timeToMilli(msg.EditedAt), boolInt(msg.Revoked), msg.Payload,
	)
	if err != nil {
		return false, fmt.Errorf("upsert message: %w", err)
	}
	if _, err := updatePreviewTx(ctx, tx, msg, inserted && !msg.FromMe && !msg.Read); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit message upsert: %w", err)
	}
	return inserted, nil
}

// UpsertMessages imports a history batch in one transaction. Existing messages
// are never overwritten: only a missing payload or sender name may be filled.
// History imports never increment unread and never emit notifications.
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
		if err := normalizeMessage(&msg); err != nil {
			return inserted, err
		}
		if err := ensureChatTx(ctx, tx, msg.ChatJID); err != nil {
			return inserted, err
		}
		res, err := tx.ExecContext(ctx, `
			INSERT INTO messages (chat_jid, id, sender_jid, sender_name, timestamp, from_me,
				kind, body, quote_id, quote_body, status, read, edited_at, revoked, payload)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(chat_jid, id) DO NOTHING
		`,
			msg.ChatJID, msg.ID, msg.SenderJID, msg.SenderName, msg.Timestamp.UnixMilli(),
			boolInt(msg.FromMe), string(msg.Kind), msg.Body, msg.QuoteID, msg.QuoteBody,
			string(msg.Status), boolInt(msg.Read), timeToMilli(msg.EditedAt), boolInt(msg.Revoked), msg.Payload,
		)
		if err != nil {
			return inserted, fmt.Errorf("import message: %w", err)
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			if _, err := tx.ExecContext(ctx, `
				UPDATE messages SET
					payload = COALESCE(payload, ?),
					sender_name = CASE WHEN sender_name = '' THEN ? ELSE sender_name END
				WHERE chat_jid = ? AND id = ?
			`, msg.Payload, msg.SenderName, msg.ChatJID, msg.ID); err != nil {
				return inserted, fmt.Errorf("complete imported message: %w", err)
			}
			continue
		}
		inserted++
		if _, err := updatePreviewTx(ctx, tx, msg, false); err != nil {
			return inserted, err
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
	page := model.Page{ChatJID: chatJID, HasOlder: len(messages) > limit}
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

// OldestMessage returns the local anchor for an on-demand history request.
func (s *Store) OldestMessage(ctx context.Context, chatJID string) (model.Message, error) {
	row := s.db.QueryRowContext(ctx, `SELECT chat_jid, id, sender_jid, sender_name, timestamp, from_me, kind, body,
		quote_id, quote_body, status, read, edited_at, revoked FROM messages
		WHERE chat_jid = ? ORDER BY timestamp ASC, id ASC LIMIT 1`, chatJID)
	msg, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Message{}, ErrNotFound
	}
	return msg, err
}

// GetMessage returns one message including its private original payload.
func (s *Store) GetMessage(ctx context.Context, chatJID, id string) (model.Message, error) {
	row := s.db.QueryRowContext(ctx, `SELECT chat_jid, id, sender_jid, sender_name, timestamp, from_me, kind, body,
		quote_id, quote_body, status, read, edited_at, revoked, payload
		FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id)
	msg, err := scanMessageRow(row, true)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Message{}, ErrNotFound
	}
	return msg, err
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

// SetRevoked marks a message as revoked and removes its content and payload.
func (s *Store) SetRevoked(ctx context.Context, chatJID, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE messages SET revoked = 1, body = '', quote_body = '', payload = NULL
		WHERE chat_jid = ? AND id = ?`, chatJID, id)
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
	return hex.EncodeToString(buf[:]) + "." + cursor.ID
}

// DecodeCursor decodes a pagination cursor.
func DecodeCursor(raw string) (model.Cursor, error) {
	if len(raw) > 512 {
		return model.Cursor{}, errors.New("cursor is too long")
	}
	parts := strings.SplitN(raw, ".", 2)
	if len(parts) != 2 || len(parts[0]) != 16 || parts[1] == "" {
		return model.Cursor{}, errors.New("malformed cursor")
	}
	decoded, err := hex.DecodeString(parts[0])
	if err != nil || len(decoded) != 8 {
		return model.Cursor{}, errors.New("malformed cursor timestamp")
	}
	ms := int64(binary.BigEndian.Uint64(decoded))
	return model.Cursor{Timestamp: time.UnixMilli(ms).UTC(), ID: parts[1]}, nil
}

func normalizeMessage(msg *model.Message) error {
	msg.ChatJID = strings.TrimSpace(msg.ChatJID)
	if msg.ChatJID == "" || msg.ID == "" {
		return errors.New("message chat JID and ID are required")
	}
	if msg.Kind == "" {
		msg.Kind = model.KindText
	}
	if msg.Timestamp.IsZero() {
		msg.Timestamp = time.Now().UTC()
	}
	return nil
}

func ensureChatTx(ctx context.Context, tx *sql.Tx, chatJID string) error {
	now := time.Now().UTC().UnixMilli()
	if _, err := tx.ExecContext(ctx, `INSERT INTO chats (jid, name, created_at, updated_at, last_message_at)
		VALUES (?, '', ?, ?, 0) ON CONFLICT(jid) DO NOTHING`, chatJID, now, now); err != nil {
		return fmt.Errorf("ensure chat: %w", err)
	}
	return nil
}

// updatePreviewTx advances the preview using the same (timestamp, id) ordering
// as pagination. When incrementUnread is true, it also increments unread once.
func updatePreviewTx(ctx context.Context, tx *sql.Tx, msg model.Message, incrementUnread bool) (bool, error) {
	var lastAt int64
	var lastID string
	if err := tx.QueryRowContext(ctx, "SELECT last_message_at, last_message_id FROM chats WHERE jid = ?", msg.ChatJID).Scan(&lastAt, &lastID); err != nil {
		return false, fmt.Errorf("read chat preview: %w", err)
	}
	ts := msg.Timestamp.UnixMilli()
	newer := ts > lastAt || (ts == lastAt && msg.ID > lastID)
	_, err := tx.ExecContext(ctx, `
		UPDATE chats SET
			last_message_at = CASE WHEN ? THEN ? ELSE last_message_at END,
			last_message_id = CASE WHEN ? THEN ? ELSE last_message_id END,
			last_message_preview = CASE WHEN ? THEN ? ELSE last_message_preview END,
			last_message_sender = CASE WHEN ? THEN ? ELSE last_message_sender END,
			unread_count = CASE WHEN ? THEN unread_count + 1 ELSE unread_count END,
			is_conversation = 1,
			last_activity_at = MAX(last_activity_at, ?),
			updated_at = ?
		WHERE jid = ?
	`,
		boolInt(newer), ts,
		boolInt(newer), msg.ID,
		boolInt(newer), preview(msg),
		boolInt(newer), msg.SenderName,
		boolInt(incrementUnread), ts, time.Now().UTC().UnixMilli(), msg.ChatJID,
	)
	if err != nil {
		return false, fmt.Errorf("update chat preview: %w", err)
	}
	return newer, nil
}

func preview(msg model.Message) string {
	body := strings.Join(strings.Fields(msg.Body), " ")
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

func timeToMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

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
	var muted, lastAt, created, updated, lastActivity int64
	var isGroup, pinned, archived, isConversation int
	err := row.Scan(&c.JID, &c.Name, &c.Phone, &isGroup, &muted, &pinned, &archived,
		&c.UnreadCount, &lastAt, &c.LastMessageID, &c.LastMessagePreview,
		&c.LastMessageSender, &created, &updated, &isConversation, &lastActivity)
	if err != nil {
		return model.Chat{}, fmt.Errorf("scan chat: %w", err)
	}
	c.IsGroup = intBool(isGroup)
	c.IsConversation = intBool(isConversation)
	c.Pinned = intBool(pinned)
	c.Archived = intBool(archived)
	c.MutedUntil = timeFromMilli(muted)
	c.LastMessageAt = timeFromMilli(lastAt)
	c.LastActivityAt = timeFromMilli(lastActivity)
	c.CreatedAt = timeFromMilli(created)
	c.UpdatedAt = timeFromMilli(updated)
	return c, nil
}

func scanMessage(row scanner) (model.Message, error) {
	return scanMessageRow(row, false)
}

func scanMessageRow(row scanner, withPayload bool) (model.Message, error) {
	var m model.Message
	var ts, edited int64
	var fromMe, read, revoked int
	var kind, status string
	dest := []any{&m.ChatJID, &m.ID, &m.SenderJID, &m.SenderName, &ts, &fromMe,
		&kind, &m.Body, &m.QuoteID, &m.QuoteBody, &status, &read, &edited, &revoked}
	if withPayload {
		dest = append(dest, &m.Payload)
	}
	if err := row.Scan(dest...); err != nil {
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
