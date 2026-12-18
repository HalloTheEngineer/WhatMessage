//go:build ui

package ui

import (
	"hash/fnv"
	"strings"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func initials(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return "?"
	}
	first := []rune(fields[0])
	if len(first) == 0 {
		return "?"
	}
	if len(fields) == 1 {
		if len(first) == 1 {
			return strings.ToUpper(string(first[0]))
		}
		return strings.ToUpper(string([]rune{first[0], first[1]}))
	}
	last := []rune(fields[len(fields)-1])
	if len(last) == 0 {
		return strings.ToUpper(string(first[0]))
	}
	return strings.ToUpper(string([]rune{first[0], last[0]}))
}

func avatarColorIndex(jid string) int {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(jid))
	return int(hash.Sum32() % 8)
}

func sameLocalDay(left, right time.Time) bool {
	left = left.Local()
	right = right.Local()
	ly, lm, ld := left.Date()
	ry, rm, rd := right.Date()
	return ly == ry && lm == rm && ld == rd
}

func formatMessageTimestamp(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.Local().Format("15:04")
}

func formatChatTimestamp(value, now time.Time) string {
	if value.IsZero() {
		return ""
	}
	value = value.Local()
	now = now.Local()
	switch {
	case sameLocalDay(value, now):
		return value.Format("15:04")
	case sameLocalDay(value, now.AddDate(0, 0, -1)):
		return "Yesterday"
	case now.Sub(value) < 7*24*time.Hour && value.Before(now):
		return value.Format("Mon")
	default:
		return value.Format("02/01/2006")
	}
}

func formatDayLabel(value, now time.Time) string {
	if value.IsZero() {
		return ""
	}
	value = value.Local()
	now = now.Local()
	switch {
	case sameLocalDay(value, now):
		return "Today"
	case sameLocalDay(value, now.AddDate(0, 0, -1)):
		return "Yesterday"
	default:
		return value.Format("Monday, 2 January 2006")
	}
}

func singleLine(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func ellipsizeRunes(value string, limit int) string {
	if limit <= 0 {
		return ""
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	if limit == 1 {
		return "…"
	}
	return string(runes[:limit-1]) + "…"
}

func kindLabel(kind model.Kind) string {
	switch kind {
	case model.KindImage:
		return "Photo"
	case model.KindVideo:
		return "Video"
	case model.KindAudio:
		return "Audio"
	case model.KindVoice:
		return "Voice message"
	case model.KindDocument:
		return "Document"
	case model.KindSticker:
		return "Sticker"
	case model.KindLocation:
		return "Location"
	case model.KindContact:
		return "Contact"
	case model.KindPoll:
		return "Poll"
	case model.KindEvent:
		return "Event"
	case model.KindSystem:
		return "System message"
	default:
		return "Message"
	}
}

func messagePreview(message model.Message) string {
	if message.Revoked {
		return "Message deleted"
	}
	if body := singleLine(message.Body); body != "" {
		return body
	}
	return kindLabel(message.Kind)
}

func directoryLabel(chat model.Chat) string {
	if chat.IsGroup {
		return "Group directory"
	}
	return "Saved contact"
}

func chatSubtitle(chat model.Chat, now time.Time) string {
	var parts []string
	switch {
	case !chat.IsConversation:
		parts = append(parts, directoryLabel(chat))
	case chat.IsGroup:
		parts = append(parts, "Group")
	default:
		parts = append(parts, "Direct chat")
	}
	if chat.Muted(now) {
		parts = append(parts, "Muted")
	}
	if chat.Pinned {
		parts = append(parts, "Pinned")
	}
	return strings.Join(parts, " · ")
}

func isGroupMessage(message model.Message) bool {
	return strings.HasSuffix(message.ChatJID, "@g.us")
}

func statusMarker(message model.Message) string {
	if message.FromMe {
		switch message.Status {
		case model.StatusPending:
			return "○"
		case model.StatusSent:
			return "✓"
		case model.StatusDelivered, model.StatusRead:
			return "✓✓"
		case model.StatusFailed:
			return "!"
		}
	}
	return ""
}

func statusDescription(message model.Message) string {
	if !message.FromMe {
		return ""
	}
	switch message.Status {
	case model.StatusPending:
		return "Sending"
	case model.StatusSent:
		return "Sent"
	case model.StatusDelivered:
		return "Delivered"
	case model.StatusRead:
		return "Read"
	case model.StatusFailed:
		return "Failed"
	default:
		return ""
	}
}

func senderColorIndex(jid string) int {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(jid))
	return int(hash.Sum32() % 6)
}
