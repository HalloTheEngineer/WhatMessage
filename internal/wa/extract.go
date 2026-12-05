package wa

import (
	"fmt"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types/events"
)

// ExtractBody turns a WhatsApp message into a short human-readable line.
// It returns an empty string for message types that should not be shown.
func ExtractBody(message *waE2E.Message) string {
	m := events.UnwrapMessage(message)
	if m == nil {
		return ""
	}

	if text := m.GetConversation(); text != "" {
		return text
	}
	if extended := m.GetExtendedTextMessage(); extended != nil {
		return extended.GetText()
	}
	if image := m.GetImageMessage(); image != nil {
		return withCaption("📷 Photo", image.GetCaption())
	}
	if video := m.GetVideoMessage(); video != nil {
		return withCaption("🎬 Video"+duration(video.GetSeconds()), video.GetCaption())
	}
	if ptv := m.GetPtvMessage(); ptv != nil {
		return withCaption("🎬 Video note"+duration(ptv.GetSeconds()), ptv.GetCaption())
	}
	if audio := m.GetAudioMessage(); audio != nil {
		if audio.GetPTT() {
			return "🎤 Voice message" + duration(audio.GetSeconds())
		}
		return "🎵 Audio" + duration(audio.GetSeconds())
	}
	if document := m.GetDocumentMessage(); document != nil {
		label := "📄 Document"
		if name := strings.TrimSpace(document.GetFileName()); name != "" {
			label = "📄 " + name
		}
		return withCaption(label, document.GetCaption())
	}
	if m.GetStickerMessage() != nil {
		return "Sticker"
	}
	if location := m.GetLocationMessage(); location != nil {
		if name := strings.TrimSpace(location.GetName()); name != "" {
			return "📍 " + name
		}
		return "📍 Location"
	}
	if m.GetLiveLocationMessage() != nil {
		return "📍 Live location"
	}
	if contact := m.GetContactMessage(); contact != nil {
		if name := strings.TrimSpace(contact.GetDisplayName()); name != "" {
			return "👤 " + name
		}
		return "👤 Contact"
	}
	if contacts := m.GetContactsArrayMessage(); contacts != nil {
		if name := strings.TrimSpace(contacts.GetDisplayName()); name != "" {
			return "👤 " + name
		}
		return "👤 Contacts"
	}
	if poll := firstPoll(m); poll != nil {
		if name := strings.TrimSpace(poll.GetName()); name != "" {
			return "📊 Poll: " + name
		}
		return "📊 Poll"
	}
	if buttons := m.GetButtonsResponseMessage(); buttons != nil {
		if text := strings.TrimSpace(buttons.GetSelectedDisplayText()); text != "" {
			return "💬 " + text
		}
		return "💬 Button response"
	}
	if list := m.GetListResponseMessage(); list != nil {
		if text := strings.TrimSpace(list.GetTitle()); text != "" {
			return "💬 " + text
		}
		return "💬 List response"
	}
	if template := m.GetTemplateButtonReplyMessage(); template != nil {
		if text := strings.TrimSpace(template.GetSelectedDisplayText()); text != "" {
			return "💬 " + text
		}
		return "💬 Button response"
	}
	if invite := m.GetGroupInviteMessage(); invite != nil {
		if name := strings.TrimSpace(invite.GetGroupName()); name != "" {
			return "👥 Group invite: " + name
		}
		return "👥 Group invite"
	}
	if m.GetEventMessage() != nil {
		return "📅 Event"
	}
	return ""
}

// Ignorable reports protocol-level messages that must never create a notification.
func Ignorable(message *waE2E.Message) bool {
	m := events.UnwrapMessage(message)
	if m == nil {
		return true
	}
	switch {
	case m.GetProtocolMessage() != nil,
		m.GetReactionMessage() != nil,
		m.GetEncReactionMessage() != nil,
		m.GetPollUpdateMessage() != nil,
		m.GetSenderKeyDistributionMessage() != nil,
		m.GetEditedMessage() != nil:
		return true
	}
	return false
}

// QuotePreview returns a short preview of the message being replied to and
// whether the message is a reply at all. A limit of zero returns no text, but
// still reports that the message is a reply.
func QuotePreview(message *waE2E.Message, limit int) (string, bool) {
	info := ContextInfo(message)
	if info == nil || info.GetQuotedMessage() == nil {
		return "", false
	}
	if limit <= 0 {
		return "", true
	}
	preview := Collapse(ExtractBody(info.GetQuotedMessage()))
	return TruncateRunes(preview, limit), true
}

// BodyWithQuote returns the notification body, marking replies and optionally
// including a short preview of the referenced message.
func BodyWithQuote(message *waE2E.Message, quoteChars int) string {
	body := Collapse(ExtractBody(message))
	if body == "" {
		return ""
	}
	quote, isReply := QuotePreview(message, quoteChars)
	if !isReply {
		return body
	}
	if quote == "" {
		return "↪ " + body
	}
	return "↪ " + quote + "  " + body
}

// ContextInfo finds the context info attached to any common message type.
func ContextInfo(message *waE2E.Message) *waE2E.ContextInfo {
	m := events.UnwrapMessage(message)
	if m == nil {
		return nil
	}
	switch {
	case m.GetExtendedTextMessage() != nil:
		return m.GetExtendedTextMessage().GetContextInfo()
	case m.GetImageMessage() != nil:
		return m.GetImageMessage().GetContextInfo()
	case m.GetVideoMessage() != nil:
		return m.GetVideoMessage().GetContextInfo()
	case m.GetPtvMessage() != nil:
		return m.GetPtvMessage().GetContextInfo()
	case m.GetAudioMessage() != nil:
		return m.GetAudioMessage().GetContextInfo()
	case m.GetDocumentMessage() != nil:
		return m.GetDocumentMessage().GetContextInfo()
	case m.GetStickerMessage() != nil:
		return m.GetStickerMessage().GetContextInfo()
	case m.GetLocationMessage() != nil:
		return m.GetLocationMessage().GetContextInfo()
	case m.GetLiveLocationMessage() != nil:
		return m.GetLiveLocationMessage().GetContextInfo()
	case m.GetContactMessage() != nil:
		return m.GetContactMessage().GetContextInfo()
	case m.GetButtonsResponseMessage() != nil:
		return m.GetButtonsResponseMessage().GetContextInfo()
	case m.GetListResponseMessage() != nil:
		return m.GetListResponseMessage().GetContextInfo()
	case m.GetTemplateButtonReplyMessage() != nil:
		return m.GetTemplateButtonReplyMessage().GetContextInfo()
	case m.GetGroupInviteMessage() != nil:
		return m.GetGroupInviteMessage().GetContextInfo()
	case m.GetPollCreationMessage() != nil:
		return m.GetPollCreationMessage().GetContextInfo()
	case m.GetPollCreationMessageV2() != nil:
		return m.GetPollCreationMessageV2().GetContextInfo()
	case m.GetPollCreationMessageV3() != nil:
		return m.GetPollCreationMessageV3().GetContextInfo()
	}
	return nil
}

func firstPoll(m *waE2E.Message) *waE2E.PollCreationMessage {
	if poll := m.GetPollCreationMessage(); poll != nil {
		return poll
	}
	if poll := m.GetPollCreationMessageV2(); poll != nil {
		return poll
	}
	if poll := m.GetPollCreationMessageV3(); poll != nil {
		return poll
	}
	return nil
}

func withCaption(label, caption string) string {
	caption = strings.TrimSpace(caption)
	if caption == "" {
		return label
	}
	return label + " — " + caption
}

func duration(seconds uint32) string {
	if seconds == 0 {
		return ""
	}
	return fmt.Sprintf(" (%d:%02d)", seconds/60, seconds%60)
}

// Collapse strips newlines and repeated whitespace.
func Collapse(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// TruncateRunes shortens text by rune count so UTF-8 stays valid.
func TruncateRunes(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}
