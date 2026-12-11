package wa

import (
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

func TestReplaceMentions(t *testing.T) {
	names := map[string]string{
		"111":  "Alice",
		"1111": "Bob",
		"2222": "  ",
	}
	tests := []struct {
		in   string
		want string
	}{
		{"hello @111", "hello @Alice"},
		{"hello @1111", "hello @Bob"},
		{"@111 and @1111", "@Alice and @Bob"},
		{"@1111,@111", "@Bob,@Alice"},
		{"@999 unknown", "@999 unknown"},
		{"@2222 blank", "@2222 blank"},
		{"@+111", "@+111"},
		{"plain text", "plain text"},
	}
	for _, tc := range tests {
		if got := ReplaceMentions(tc.in, names); got != tc.want {
			t.Errorf("ReplaceMentions(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := ReplaceMentions("hello @111", nil); got != "hello @111" {
		t.Errorf("ReplaceMentions with no names = %q", got)
	}
}

func TestBestContactName(t *testing.T) {
	contacts := []types.ContactInfo{
		{Found: true, PushName: "Push Name", BusinessName: "Business"},
		{Found: true, FirstName: "First", FullName: "Saved Name"},
	}
	if got := bestContactName(contacts); got != "Saved Name" {
		t.Fatalf("bestContactName() = %q", got)
	}
	if got := bestContactName([]types.ContactInfo{{Found: true, PushName: " Push "}}); got != "Push" {
		t.Fatalf("push fallback = %q", got)
	}
	if got := bestContactName([]types.ContactInfo{{Found: true, BusinessName: "Business"}}); got != "Business" {
		t.Fatalf("business fallback = %q", got)
	}
	if got := bestContactName(nil); got != "" {
		t.Fatalf("empty contacts = %q", got)
	}
}

func TestMentionedJIDs(t *testing.T) {
	quoted := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("quoted @2"),
		ContextInfo: &waE2E.ContextInfo{
			MentionedJID: []string{"2@s.whatsapp.net"},
		},
	}}
	message := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("current @1"),
		ContextInfo: &waE2E.ContextInfo{
			MentionedJID:  []string{"1@s.whatsapp.net"},
			QuotedMessage: quoted,
		},
	}}

	if got := mentionedJIDs(message, false); len(got) != 1 || got[0] != "1@s.whatsapp.net" {
		t.Fatalf("mentionedJIDs(current) = %v", got)
	}
	if got := mentionedJIDs(message, true); len(got) != 2 || got[1] != "2@s.whatsapp.net" {
		t.Fatalf("mentionedJIDs(with quoted) = %v", got)
	}
	if got := mentionedJIDs(&waE2E.Message{}, true); got != nil {
		t.Fatalf("mentionedJIDs(no context) = %v", got)
	}
}
