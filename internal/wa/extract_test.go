package wa

import (
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestExtractBody(t *testing.T) {
	tests := []struct {
		name string
		msg  *waE2E.Message
		want string
	}{
		{"text", &waE2E.Message{Conversation: proto.String("hello")}, "hello"},
		{"extended", &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("long text")}}, "long text"},
		{"photo with caption", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("sunset")}}, "📷 Photo — sunset"},
		{"photo without caption", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{}}, "📷 Photo"},
		{"voice note", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{PTT: proto.Bool(true), Seconds: proto.Uint32(8)}}, "🎤 Voice message (0:08)"},
		{"audio", &waE2E.Message{AudioMessage: &waE2E.AudioMessage{Seconds: proto.Uint32(65)}}, "🎵 Audio (1:05)"},
		{"document", &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("invoice.pdf")}}, "📄 invoice.pdf"},
		{"poll", &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{Name: proto.String("Lunch?")}}, "📊 Poll: Lunch?"},
		{"sticker", &waE2E.Message{StickerMessage: &waE2E.StickerMessage{}}, "Sticker"},
		{"unknown", &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{}}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractBody(tc.msg); got != tc.want {
				t.Fatalf("ExtractBody() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIgnorable(t *testing.T) {
	if !Ignorable(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{}}) {
		t.Fatal("reaction should be ignorable")
	}
	if Ignorable(&waE2E.Message{Conversation: proto.String("hello")}) {
		t.Fatal("text should not be ignorable")
	}
}

func TestQuotePreview(t *testing.T) {
	msg := &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("reply"),
			ContextInfo: &waE2E.ContextInfo{
				QuotedMessage: &waE2E.Message{Conversation: proto.String("the original message")},
			},
		},
	}

	preview, isReply := QuotePreview(msg, 60)
	if !isReply || preview != "the original message" {
		t.Fatalf("QuotePreview(60) = %q, %v", preview, isReply)
	}

	preview, isReply = QuotePreview(msg, 0)
	if !isReply || preview != "" {
		t.Fatalf("QuotePreview(0) = %q, %v", preview, isReply)
	}

	preview, isReply = QuotePreview(msg, 6)
	if !isReply || preview != "the o…" {
		t.Fatalf("QuotePreview(6) = %q, %v", preview, isReply)
	}

	preview, isReply = QuotePreview(&waE2E.Message{Conversation: proto.String("plain")}, 60)
	if isReply || preview != "" {
		t.Fatalf("QuotePreview(plain) = %q, %v", preview, isReply)
	}
}

func TestBodyWithQuote(t *testing.T) {
	msg := &waE2E.Message{
		ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("reply"),
			ContextInfo: &waE2E.ContextInfo{
				QuotedMessage: &waE2E.Message{Conversation: proto.String("the original message")},
			},
		},
	}
	if got := BodyWithQuote(msg, 0); got != "↪ reply" {
		t.Fatalf("BodyWithQuote(0) = %q", got)
	}
	if got := BodyWithQuote(msg, 6); got != "↪ the o…  reply" {
		t.Fatalf("BodyWithQuote(6) = %q", got)
	}
	plain := &waE2E.Message{Conversation: proto.String("plain")}
	if got := BodyWithQuote(plain, 30); got != "plain" {
		t.Fatalf("BodyWithQuote(plain) = %q", got)
	}
}

func TestCollapseAndTruncate(t *testing.T) {
	if got := Collapse("one\n two\tthree  "); got != "one two three" {
		t.Fatalf("Collapse() = %q", got)
	}
	if got := TruncateRunes("hello", 4); got != "hel…" {
		t.Fatalf("TruncateRunes() = %q", got)
	}
	if got := TruncateRunes("héllo", 10); got != "héllo" {
		t.Fatalf("TruncateRunes() = %q", got)
	}
}
