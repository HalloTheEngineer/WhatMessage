package wa

import (
	"context"
	"errors"
	"fmt"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

// buildTextMessage constructs a plain text message or a real quoted reply.
// The returned quoted message is used for the local outgoing-message preview.
func (c *Client) buildTextMessage(ctx context.Context, chat types.JID, text, replyTo string) (*waE2E.Message, *model.Message, error) {
	chat = c.canonicalJID(ctx, chat)
	wireChat := c.protocolJID(ctx, chat)
	if replyTo == "" {
		return &waE2E.Message{Conversation: proto.String(text)}, nil, nil
	}
	if c.messages == nil {
		return nil, nil, errors.New("local message store is not enabled")
	}
	quoted, err := c.messages.GetMessage(ctx, chat.ToNonAD().String(), replyTo)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, fmt.Errorf("quoted message: %w", store.ErrNotFound)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("load quoted message: %w", err)
	}
	if quoted.Revoked {
		return nil, nil, errors.New("cannot reply to a revoked message")
	}

	quotedPayload := &waE2E.Message{Conversation: proto.String(quoted.Body)}
	if len(quoted.Payload) > 0 {
		var original waE2E.Message
		if err := proto.Unmarshal(quoted.Payload, &original); err != nil {
			return nil, nil, fmt.Errorf("decode quoted message payload: %w", err)
		}
		quotedPayload = &original
	}
	contextInfo := &waE2E.ContextInfo{
		StanzaID:      proto.String(quoted.ID),
		RemoteJID:     proto.String(wireChat.ToNonAD().String()),
		QuotedMessage: quotedPayload,
	}
	participant := quoted.SenderJID
	if chat.Server != types.GroupServer {
		participant = c.protocolJIDString(ctx, participant)
	}
	if participant != "" {
		contextInfo.Participant = proto.String(participant)
	}
	return &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text:        proto.String(text),
			ContextInfo: contextInfo,
		},
	}, &quoted, nil
}
