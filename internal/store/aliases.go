package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

// ChatJIDs returns every stored chat identifier without pagination.
func (s *Store) ChatJIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT jid FROM chats ORDER BY jid")
	if err != nil {
		return nil, fmt.Errorf("list chat JIDs: %w", err)
	}
	defer rows.Close()
	var jids []string
	for rows.Next() {
		var jid string
		if err := rows.Scan(&jid); err != nil {
			return nil, fmt.Errorf("scan chat JID: %w", err)
		}
		jids = append(jids, jid)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list chat JIDs: %w", err)
	}
	return jids, nil
}

// MergeChatAliases moves alias chats into their canonical chats in one
// transaction. Message IDs are deduplicated, unread incoming messages stay
// unread, and the newest preview and local chat flags are preserved.
func (s *Store) MergeChatAliases(ctx context.Context, aliases map[string]string) (int, error) {
	keys := make([]string, 0, len(aliases))
	for alias, canonical := range aliases {
		if alias != "" && canonical != "" && alias != canonical {
			keys = append(keys, alias)
		}
	}
	if len(keys) == 0 {
		return 0, nil
	}
	sort.Strings(keys)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin chat alias merge: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	merged := 0
	for _, alias := range keys {
		ok, err := mergeChatAliasTx(ctx, tx, alias, aliases[alias])
		if err != nil {
			return 0, err
		}
		if ok {
			merged++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit chat alias merge: %w", err)
	}
	return merged, nil
}

func mergeChatAliasTx(ctx context.Context, tx *sql.Tx, alias, canonical string) (bool, error) {
	aliasChat, err := chatRowTx(ctx, tx, alias)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	canonicalChat, err := chatRowTx(ctx, tx, canonical)
	canonicalExists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if !canonicalExists {
		if _, err := tx.ExecContext(ctx, `INSERT INTO chats (jid, name, phone, is_group, muted_until, pinned, archived,
			unread_count, last_message_at, last_message_id, last_message_preview,
			last_message_sender, created_at, updated_at, is_conversation, last_activity_at)
			SELECT ?, name, phone, is_group, muted_until, pinned, archived,
			unread_count, last_message_at, last_message_id, last_message_preview,
			last_message_sender, created_at, updated_at, is_conversation, last_activity_at FROM chats WHERE jid = ?`, canonical, alias); err != nil {
			return false, fmt.Errorf("create canonical chat: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE messages SET chat_jid = ? WHERE chat_jid = ?", canonical, alias); err != nil {
			return false, fmt.Errorf("move alias messages: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM chats WHERE jid = ?", alias); err != nil {
			return false, fmt.Errorf("delete alias chat: %w", err)
		}
		return true, nil
	}

	rows, err := tx.QueryContext(ctx, `SELECT chat_jid, id, sender_jid, sender_name, timestamp, from_me, kind, body,
		quote_id, quote_body, status, read, edited_at, revoked, payload
		FROM messages WHERE chat_jid = ? ORDER BY timestamp, id`, alias)
	if err != nil {
		return false, fmt.Errorf("list alias messages: %w", err)
	}
	var aliasMessages []model.Message
	for rows.Next() {
		msg, err := scanMessageRow(rows, true)
		if err != nil {
			_ = rows.Close()
			return false, err
		}
		aliasMessages = append(aliasMessages, msg)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return false, fmt.Errorf("iterate alias messages: %w", err)
	}
	if err := rows.Close(); err != nil {
		return false, fmt.Errorf("close alias messages: %w", err)
	}

	duplicateUnread := 0
	for _, aliasMsg := range aliasMessages {
		canonicalMsg, err := messageRowTx(ctx, tx, canonical, aliasMsg.ID)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err := tx.ExecContext(ctx, "UPDATE messages SET chat_jid = ? WHERE chat_jid = ? AND id = ?", canonical, alias, aliasMsg.ID); err != nil {
				return false, fmt.Errorf("move alias message: %w", err)
			}
			continue
		}
		if err != nil {
			return false, err
		}
		aliasUnread := !aliasMsg.FromMe && !aliasMsg.Read
		canonicalUnread := !canonicalMsg.FromMe && !canonicalMsg.Read
		if aliasUnread && canonicalUnread {
			duplicateUnread++
		}
		if aliasUnread || canonicalUnread {
			canonicalMsg.Read = false
		} else {
			canonicalMsg.Read = canonicalMsg.Read || aliasMsg.Read
		}
		fillEmpty(&canonicalMsg.SenderJID, aliasMsg.SenderJID)
		fillEmpty(&canonicalMsg.SenderName, aliasMsg.SenderName)
		fillEmpty(&canonicalMsg.Body, aliasMsg.Body)
		fillEmpty(&canonicalMsg.QuoteID, aliasMsg.QuoteID)
		fillEmpty(&canonicalMsg.QuoteBody, aliasMsg.QuoteBody)
		if canonicalMsg.Status == "" {
			canonicalMsg.Status = aliasMsg.Status
		}
		if canonicalMsg.Kind == "" || canonicalMsg.Kind == model.KindOther && aliasMsg.Kind != model.KindOther {
			canonicalMsg.Kind = aliasMsg.Kind
		}
		if canonicalMsg.EditedAt.Before(aliasMsg.EditedAt) {
			canonicalMsg.EditedAt = aliasMsg.EditedAt
		}
		canonicalMsg.Revoked = canonicalMsg.Revoked || aliasMsg.Revoked
		if len(canonicalMsg.Payload) == 0 {
			canonicalMsg.Payload = aliasMsg.Payload
		}
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET sender_jid = ?, sender_name = ?, kind = ?, body = ?,
			quote_id = ?, quote_body = ?, status = ?, read = ?, edited_at = ?, revoked = ?, payload = ?
			WHERE chat_jid = ? AND id = ?`,
			canonicalMsg.SenderJID, canonicalMsg.SenderName, string(canonicalMsg.Kind), canonicalMsg.Body,
			canonicalMsg.QuoteID, canonicalMsg.QuoteBody, string(canonicalMsg.Status), boolInt(canonicalMsg.Read),
			timeToMilli(canonicalMsg.EditedAt), boolInt(canonicalMsg.Revoked), canonicalMsg.Payload, canonical, aliasMsg.ID); err != nil {
			return false, fmt.Errorf("merge duplicate message: %w", err)
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE chat_jid = ? AND id = ?", alias, aliasMsg.ID); err != nil {
			return false, fmt.Errorf("delete duplicate alias message: %w", err)
		}
	}

	if canonicalChat.Name == "" {
		canonicalChat.Name = aliasChat.Name
	}
	if canonicalChat.Phone == "" {
		canonicalChat.Phone = aliasChat.Phone
	}
	canonicalChat.IsGroup = canonicalChat.IsGroup || aliasChat.IsGroup
	canonicalChat.IsConversation = canonicalChat.IsConversation || aliasChat.IsConversation
	if aliasChat.LastActivityAt.After(canonicalChat.LastActivityAt) {
		canonicalChat.LastActivityAt = aliasChat.LastActivityAt
	}
	if aliasChat.MutedUntil.After(canonicalChat.MutedUntil) {
		canonicalChat.MutedUntil = aliasChat.MutedUntil
	}
	canonicalChat.Pinned = canonicalChat.Pinned || aliasChat.Pinned
	canonicalChat.Archived = canonicalChat.Archived || aliasChat.Archived
	canonicalChat.UnreadCount += aliasChat.UnreadCount - duplicateUnread
	if canonicalChat.UnreadCount < 0 {
		canonicalChat.UnreadCount = 0
	}
	if chatPreviewNewer(aliasChat, canonicalChat) {
		canonicalChat.LastMessageAt = aliasChat.LastMessageAt
		canonicalChat.LastMessageID = aliasChat.LastMessageID
		canonicalChat.LastMessagePreview = aliasChat.LastMessagePreview
		canonicalChat.LastMessageSender = aliasChat.LastMessageSender
	}
	if canonicalChat.CreatedAt.IsZero() || !aliasChat.CreatedAt.IsZero() && aliasChat.CreatedAt.Before(canonicalChat.CreatedAt) {
		canonicalChat.CreatedAt = aliasChat.CreatedAt
	}
	if aliasChat.UpdatedAt.After(canonicalChat.UpdatedAt) {
		canonicalChat.UpdatedAt = aliasChat.UpdatedAt
	}
	if _, err := tx.ExecContext(ctx, `UPDATE chats SET name = ?, phone = ?, is_group = ?, muted_until = ?,
		pinned = ?, archived = ?, unread_count = ?, last_message_at = ?, last_message_id = ?,
		last_message_preview = ?, last_message_sender = ?, created_at = ?, updated_at = ?,
		is_conversation = ?, last_activity_at = ? WHERE jid = ?`,
		canonicalChat.Name, canonicalChat.Phone, boolInt(canonicalChat.IsGroup), timeToMilli(canonicalChat.MutedUntil),
		boolInt(canonicalChat.Pinned), boolInt(canonicalChat.Archived), canonicalChat.UnreadCount,
		timeToMilli(canonicalChat.LastMessageAt), canonicalChat.LastMessageID, canonicalChat.LastMessagePreview,
		canonicalChat.LastMessageSender, timeToMilli(canonicalChat.CreatedAt), timeToMilli(canonicalChat.UpdatedAt),
		boolInt(canonicalChat.IsConversation), timeToMilli(canonicalChat.LastActivityAt), canonical); err != nil {
		return false, fmt.Errorf("merge chat metadata: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM chats WHERE jid = ?", alias); err != nil {
		return false, fmt.Errorf("delete alias chat: %w", err)
	}
	return true, nil
}

func chatRowTx(ctx context.Context, tx *sql.Tx, jid string) (model.Chat, error) {
	row := tx.QueryRowContext(ctx, `SELECT jid, name, phone, is_group, muted_until, pinned, archived,
		unread_count, last_message_at, last_message_id, last_message_preview,
		last_message_sender, created_at, updated_at, is_conversation, last_activity_at FROM chats WHERE jid = ?`, jid)
	chat, err := scanChat(row)
	if err != nil {
		return model.Chat{}, err
	}
	return chat, nil
}

func messageRowTx(ctx context.Context, tx *sql.Tx, chatJID, id string) (model.Message, error) {
	row := tx.QueryRowContext(ctx, `SELECT chat_jid, id, sender_jid, sender_name, timestamp, from_me, kind, body,
		quote_id, quote_body, status, read, edited_at, revoked, payload
		FROM messages WHERE chat_jid = ? AND id = ?`, chatJID, id)
	msg, err := scanMessageRow(row, true)
	if err != nil {
		return model.Message{}, err
	}
	return msg, nil
}

func chatPreviewNewer(candidate, current model.Chat) bool {
	if !candidate.LastMessageAt.Equal(current.LastMessageAt) {
		return candidate.LastMessageAt.After(current.LastMessageAt)
	}
	return candidate.LastMessageID > current.LastMessageID
}

func fillEmpty(target *string, fallback string) {
	if *target == "" {
		*target = fallback
	}
}
