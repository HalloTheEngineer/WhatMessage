package wa

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"go.mau.fi/whatsmeow/types"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

// canonicalJID returns the stable phone-number form of a direct chat. Group
// and other non-LID JIDs are unchanged. If no mapping is available, the
// original JID is retained rather than dropping the message.
func (c *Client) canonicalJID(ctx context.Context, jid types.JID) types.JID {
	jid = jid.ToNonAD()
	if jid.Server == types.LegacyUserServer {
		jid.Server = types.DefaultUserServer
	}
	if jid.Server != types.HiddenUserServer || c.client == nil || c.client.Store == nil || c.client.Store.LIDs == nil {
		return jid
	}
	pn, err := c.client.Store.LIDs.GetPNForLID(ctx, jid)
	if err != nil {
		c.log.Warn().Err(err).Msg("failed to resolve WhatsApp address alias")
		return jid
	}
	if pn.User == "" {
		return jid
	}
	return pn.ToNonAD()
}

// alternateJID returns the other direct-chat address form, if one is known.
func (c *Client) alternateJID(ctx context.Context, jid types.JID) types.JID {
	jid = jid.ToNonAD()
	if c.client == nil || c.client.Store == nil || c.client.Store.LIDs == nil {
		return types.EmptyJID
	}
	var (
		alt types.JID
		err error
	)
	switch jid.Server {
	case types.DefaultUserServer:
		alt, err = c.client.Store.LIDs.GetLIDForPN(ctx, jid)
	case types.HiddenUserServer:
		alt, err = c.client.Store.LIDs.GetPNForLID(ctx, jid)
	default:
		return types.EmptyJID
	}
	if err != nil {
		c.log.Warn().Err(err).Msg("failed to resolve alternate WhatsApp address")
		return types.EmptyJID
	}
	if alt.User == "" {
		return types.EmptyJID
	}
	return alt.ToNonAD()
}

func (c *Client) canonicalJIDString(ctx context.Context, raw string) string {
	jid, err := types.ParseJID(strings.TrimSpace(raw))
	if err != nil || jid.IsEmpty() {
		return raw
	}
	return c.canonicalJID(ctx, jid).String()
}

// protocolJID returns the address form used in WhatsApp protocol payloads.
// Local state remains canonical; a known LID is preferred on the wire for
// primary-phone history requests and quoted-message context.
func (c *Client) protocolJID(ctx context.Context, jid types.JID) types.JID {
	jid = c.canonicalJID(ctx, jid)
	if jid.Server != types.DefaultUserServer {
		return jid
	}
	alternate := c.alternateJID(ctx, jid)
	if alternate.IsEmpty() || alternate.User == "" {
		return jid
	}
	return alternate
}

func (c *Client) protocolJIDString(ctx context.Context, raw string) string {
	jid, err := types.ParseJID(strings.TrimSpace(raw))
	if err != nil || jid.IsEmpty() {
		return raw
	}
	return c.protocolJID(ctx, jid).String()
}

// CanonicalChat resolves a control API chat identifier to its stored form.
func (c *Client) CanonicalChat(ctx context.Context, raw string) (string, error) {
	jid, err := types.ParseJID(strings.TrimSpace(raw))
	if err != nil || jid.IsEmpty() || jid.User == "" {
		return "", fmt.Errorf("invalid chat JID")
	}
	return c.canonicalJID(ctx, jid).String(), nil
}

func (c *Client) repairChatAliases(ctx context.Context, messages *store.Store) error {
	jids, err := messages.ChatJIDs(ctx)
	if err != nil {
		return err
	}
	aliases := make(map[string]string)
	for _, raw := range jids {
		jid, err := types.ParseJID(raw)
		if err != nil {
			continue
		}
		canonical := c.canonicalJID(ctx, jid).String()
		if canonical != raw {
			aliases[raw] = canonical
		}
	}
	merged, err := messages.MergeChatAliases(ctx, aliases)
	if err != nil {
		return err
	}
	if merged > 0 {
		c.log.Info().Int("chats", merged).Msg("merged WhatsApp chat aliases")
	}
	return nil
}

// chatAliases includes both address forms so an on-demand response can use a
// different identifier from the local anchor without becoming a new chat.
func (c *Client) chatAliases(ctx context.Context, jid types.JID) map[string]struct{} {
	aliases := make(map[string]struct{}, 4)
	add := func(candidate types.JID) {
		candidate = candidate.ToNonAD()
		if !candidate.IsEmpty() && candidate.User != "" {
			aliases[candidate.String()] = struct{}{}
		}
	}
	add(jid)
	canonical := c.canonicalJID(ctx, jid)
	add(canonical)
	add(c.alternateJID(ctx, jid))
	add(c.alternateJID(ctx, canonical))
	return aliases
}

// canonicalMessageJIDs canonicalizes direct-chat addresses while preserving
// group participant addresses for quoted replies and group addressing mode.
func (c *Client) canonicalMessageJIDs(ctx context.Context, msg *model.Message) {
	msg.ChatJID = c.canonicalJIDString(ctx, msg.ChatJID)
	chat, err := types.ParseJID(msg.ChatJID)
	if err == nil && chat.Server == types.GroupServer {
		return
	}
	if msg.SenderJID != "" {
		msg.SenderJID = c.canonicalJIDString(ctx, msg.SenderJID)
	}
}

// isIgnored matches both the received address and its canonical direct-chat
// address so existing ignore rules keep working in either address form.
func (c *Client) isIgnored(ctx context.Context, jid types.JID) bool {
	jid = jid.ToNonAD()
	if c.cfg.IsIgnored(jid.String(), jid.User) {
		return true
	}
	canonical := c.canonicalJID(ctx, jid)
	return canonical.String() != jid.String() && c.cfg.IsIgnored(canonical.String(), canonical.User)
}

// chatSettings merges settings stored under either direct-chat address form.
// The longest mute and any pin/archive flag are retained.
func (c *Client) chatSettings(ctx context.Context, jid types.JID) (types.LocalChatSettings, error) {
	var combined types.LocalChatSettings
	if c.client == nil || c.client.Store == nil || c.client.Store.ChatSettings == nil {
		return combined, fmt.Errorf("chat settings store is unavailable")
	}
	aliases := c.chatAliases(ctx, jid)
	keys := make([]string, 0, len(aliases))
	for raw := range aliases {
		keys = append(keys, raw)
	}
	sort.Strings(keys)
	var firstErr error
	for _, raw := range keys {
		candidate, err := types.ParseJID(raw)
		if err != nil {
			continue
		}
		settings, err := c.client.Store.ChatSettings.GetChatSettings(ctx, candidate)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if !settings.Found {
			continue
		}
		combined.Found = true
		if settings.MutedUntil.After(combined.MutedUntil) {
			combined.MutedUntil = settings.MutedUntil
		}
		combined.Pinned = combined.Pinned || settings.Pinned
		combined.Archived = combined.Archived || settings.Archived
	}
	if !combined.Found && firstErr != nil {
		return combined, firstErr
	}
	return combined, nil
}
