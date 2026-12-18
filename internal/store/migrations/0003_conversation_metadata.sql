ALTER TABLE chats ADD COLUMN is_conversation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE chats ADD COLUMN last_activity_at INTEGER NOT NULL DEFAULT 0;

UPDATE chats
SET is_conversation = 1,
    last_activity_at = MAX(
      last_message_at,
      COALESCE((
        SELECT MAX(messages.timestamp)
        FROM messages
        WHERE messages.chat_jid = chats.jid
      ), 0)
    )
WHERE EXISTS (
  SELECT 1 FROM messages WHERE messages.chat_jid = chats.jid
);

CREATE INDEX chats_conversation_order
ON chats(is_conversation, pinned, last_activity_at DESC, jid);
