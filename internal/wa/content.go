package wa

import (
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

// ExtractContent returns structured content for storage and UI display. It
// preserves newlines in text; notification formatting collapses them later.
func ExtractContent(message *waE2E.Message) (kind model.Kind, body string) {
	m := unwrap(message)
	if m == nil {
		return model.KindOther, ""
	}
	switch {
	case m.GetConversation() != "":
		return model.KindText, m.GetConversation()
	case m.GetExtendedTextMessage() != nil:
		return model.KindText, m.GetExtendedTextMessage().GetText()
	case m.GetImageMessage() != nil:
		return model.KindImage, withCaption("Photo", m.GetImageMessage().GetCaption())
	case m.GetVideoMessage() != nil:
		return model.KindVideo, withCaption("Video"+duration(m.GetVideoMessage().GetSeconds()), m.GetVideoMessage().GetCaption())
	case m.GetPtvMessage() != nil:
		return model.KindVideo, withCaption("Video note"+duration(m.GetPtvMessage().GetSeconds()), m.GetPtvMessage().GetCaption())
	case m.GetAudioMessage() != nil:
		if m.GetAudioMessage().GetPTT() {
			return model.KindVoice, "Voice message" + duration(m.GetAudioMessage().GetSeconds())
		}
		return model.KindAudio, "Audio" + duration(m.GetAudioMessage().GetSeconds())
	case m.GetDocumentMessage() != nil:
		doc := m.GetDocumentMessage()
		label := "Document"
		if name := strings.TrimSpace(doc.GetFileName()); name != "" {
			label = name
		}
		return model.KindDocument, withCaption(label, doc.GetCaption())
	case m.GetStickerMessage() != nil:
		return model.KindSticker, "Sticker"
	case m.GetLocationMessage() != nil:
		loc := m.GetLocationMessage()
		if name := strings.TrimSpace(loc.GetName()); name != "" {
			return model.KindLocation, name
		}
		return model.KindLocation, "Location"
	case m.GetLiveLocationMessage() != nil:
		return model.KindLocation, "Live location"
	case m.GetContactMessage() != nil:
		if name := strings.TrimSpace(m.GetContactMessage().GetDisplayName()); name != "" {
			return model.KindContact, name
		}
		return model.KindContact, "Contact"
	case m.GetContactsArrayMessage() != nil:
		if name := strings.TrimSpace(m.GetContactsArrayMessage().GetDisplayName()); name != "" {
			return model.KindContact, name
		}
		return model.KindContact, "Contacts"
	case m.GetPollCreationMessage() != nil:
		return model.KindPoll, m.GetPollCreationMessage().GetName()
	case m.GetPollCreationMessageV2() != nil:
		return model.KindPoll, m.GetPollCreationMessageV2().GetName()
	case m.GetPollCreationMessageV3() != nil:
		return model.KindPoll, m.GetPollCreationMessageV3().GetName()
	case m.GetEventMessage() != nil:
		return model.KindEvent, "Event"
	case m.GetGroupInviteMessage() != nil:
		return model.KindSystem, "Group invite: " + m.GetGroupInviteMessage().GetGroupName()
	}
	return model.KindOther, ""
}

// MessageToModel converts a live WhatsApp event into a stored message. The
// caller resolves display names and mentions before calling this.
func MessageToModel(evt *events.Message, body string) (model.Message, error) {
	if evt == nil || evt.Message == nil {
		return model.Message{}, fmt.Errorf("cannot map an empty WhatsApp message")
	}
	kind, _ := ExtractContent(evt.Message)
	info := evt.Info
	msg := model.Message{
		ChatJID:   info.Chat.ToNonAD().String(),
		ID:        string(info.ID),
		SenderJID: info.Sender.ToNonAD().String(),
		Timestamp: info.Timestamp,
		FromMe:    info.IsFromMe,
		Kind:      kind,
		Body:      body,
		Read:      info.IsFromMe,
	}
	if info.IsFromMe {
		msg.Status = model.StatusSent
	}
	if context := ContextInfo(evt.Message); context != nil {
		msg.QuoteID = context.GetStanzaID()
		if quoted := context.GetQuotedMessage(); quoted != nil {
			_, msg.QuoteBody = ExtractContent(quoted)
		}
	}
	payload, err := marshalMessagePayload(evt.Message)
	if err != nil {
		return model.Message{}, err
	}
	msg.Payload = payload
	return msg, nil
}

const maxMessagePayload = 1 << 20

// marshalMessagePayload keeps the original content needed for quoted replies.
// Oversized payloads are skipped rather than preventing text storage.
func marshalMessagePayload(message *waE2E.Message) ([]byte, error) {
	unwrapped := unwrap(message)
	if unwrapped == nil {
		return nil, nil
	}
	payload, err := proto.Marshal(unwrapped)
	if err != nil {
		return nil, fmt.Errorf("marshal message payload: %w", err)
	}
	if len(payload) > maxMessagePayload {
		return nil, nil
	}
	return payload, nil
}

// storable reports whether a message should be persisted for the UI. This is
// intentionally broader than the notification filter: muted and ignored chats
// are stored, they just do not notify.
func storable(evt *events.Message) bool {
	if evt == nil || evt.Message == nil || evt.Info.Chat.IsEmpty() {
		return false
	}
	chat := evt.Info.Chat.ToNonAD()
	if chat == types.StatusBroadcastJID {
		return false
	}
	switch chat.Server {
	case types.BroadcastServer, types.NewsletterServer:
		return false
	}
	if Ignorable(evt.Message) {
		return false
	}
	kind, body := ExtractContent(evt.Message)
	if kind == model.KindOther && strings.TrimSpace(body) == "" {
		return false
	}
	return true
}

func unwrap(message *waE2E.Message) *waE2E.Message {
	// events.UnwrapMessage is kept in one place so extraction and ContextInfo
	// always see the same message shape.
	return events.UnwrapMessage(message)
}
