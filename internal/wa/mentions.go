package wa

import (
	"context"
	"regexp"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
)

var mentionIDPattern = regexp.MustCompile(`@([0-9]+)`)

// ReplaceMentions replaces @<numeric id> mentions with display names. IDs that
// are not in the map are left untouched so unknown users never disappear.
func ReplaceMentions(text string, names map[string]string) string {
	if text == "" || len(names) == 0 {
		return text
	}
	return mentionIDPattern.ReplaceAllStringFunc(text, func(match string) string {
		name := strings.TrimSpace(names[match[1:]])
		if name == "" {
			return match
		}
		return "@" + name
	})
}

// bestContactName picks the most useful name across one or more contact
// records. Saved contact names win over WhatsApp push names.
func bestContactName(contacts []types.ContactInfo) string {
	picks := []func(types.ContactInfo) string{
		func(c types.ContactInfo) string { return c.FullName },
		func(c types.ContactInfo) string { return c.FirstName },
		func(c types.ContactInfo) string { return c.PushName },
		func(c types.ContactInfo) string { return c.BusinessName },
	}
	for _, pick := range picks {
		for _, contact := range contacts {
			if name := strings.TrimSpace(pick(contact)); name != "" {
				return name
			}
		}
	}
	return ""
}

// resolveMentions replaces numeric mentions in a notification body with names
// from the local contact store. When includeQuoted is set, mentions in the
// referenced message are resolved too.
func (c *Client) resolveMentions(ctx context.Context, message *waE2E.Message, body string, includeQuoted bool) string {
	mentioned := mentionedJIDs(message, includeQuoted)
	if len(mentioned) == 0 {
		return body
	}

	names := make(map[string]string, len(mentioned))
	for _, raw := range mentioned {
		jid, err := types.ParseJID(raw)
		if err != nil || jid.User == "" {
			continue
		}
		candidates := c.mentionCandidates(ctx, jid.ToNonAD())
		name := c.contactNameFor(ctx, candidates)
		if name == "" {
			continue
		}
		for _, candidate := range candidates {
			names[candidate.User] = name
		}
	}
	if len(names) == 0 {
		return body
	}
	return ReplaceMentions(body, names)
}

// mentionCandidates returns the mentioned JID and its phone/LID counterpart.
func (c *Client) mentionCandidates(ctx context.Context, jid types.JID) []types.JID {
	candidates := []types.JID{jid}
	if c.client.Store == nil {
		return candidates
	}
	alt, err := c.client.Store.GetAltJID(ctx, jid)
	if err != nil || alt.IsEmpty() {
		return candidates
	}
	alt = alt.ToNonAD()
	if alt != jid {
		candidates = append(candidates, alt)
	}
	return candidates
}

// contactNameFor resolves a display name for any of the candidate JIDs. It
// prefers saved contact names, then push/business names, then a phone number.
func (c *Client) contactNameFor(ctx context.Context, candidates []types.JID) string {
	var contacts []types.ContactInfo
	if c.client.Store != nil && c.client.Store.Contacts != nil {
		for _, candidate := range candidates {
			contact, err := c.client.Store.Contacts.GetContact(ctx, candidate)
			if err == nil && contact.Found {
				contacts = append(contacts, contact)
			}
		}
	}
	if name := bestContactName(contacts); name != "" {
		return name
	}
	for _, candidate := range candidates {
		if candidate.Server == types.DefaultUserServer && candidate.User != "" {
			return "+" + candidate.User
		}
	}
	return ""
}

// mentionedJIDs collects mention metadata from the message and optionally from
// the message it replies to.
func mentionedJIDs(message *waE2E.Message, includeQuoted bool) []string {
	info := ContextInfo(message)
	if info == nil {
		return nil
	}
	jids := append([]string(nil), info.GetMentionedJID()...)
	if !includeQuoted {
		return jids
	}
	quoted := info.GetQuotedMessage()
	if quoted == nil {
		return jids
	}
	quotedInfo := ContextInfo(quoted)
	if quotedInfo == nil {
		return jids
	}
	return append(jids, quotedInfo.GetMentionedJID()...)
}
