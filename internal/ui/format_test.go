//go:build ui

package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestInitials(t *testing.T) {
	tests := map[string]string{
		"": "?", "Ada": "AD", "A": "A", "Ada Lovelace": "AL",
		"  Ada   Lovelace  ": "AL", "Émile Zola": "ÉZ", "Éclair": "ÉC",
	}
	for name, want := range tests {
		if got := initials(name); got != want {
			t.Errorf("initials(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestAvatarColorIndexStable(t *testing.T) {
	first := avatarColorIndex("123@s.whatsapp.net")
	if first != avatarColorIndex("123@s.whatsapp.net") || first < 0 || first >= 8 {
		t.Fatalf("unstable or out-of-range color index: %d", first)
	}
}

func TestMessageAndChatFormatting(t *testing.T) {
	oldLocal := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = oldLocal })
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.UTC)

	if got := formatMessageTimestamp(now); got != "15:04" {
		t.Fatalf("message timestamp = %q", got)
	}
	if got := formatMessageTimestamp(time.Time{}); got != "" {
		t.Fatalf("zero timestamp = %q", got)
	}
	chatTimes := []struct {
		value time.Time
		want  string
	}{
		{now.Add(-time.Minute), "15:03"},
		{now.Add(-24 * time.Hour), "Yesterday"},
		{now.Add(-3 * 24 * time.Hour), "Tue"},
		{time.Date(2026, time.January, 2, 12, 0, 0, 0, time.UTC), "02/01/2026"},
		{now.Add(24 * time.Hour), "19/12/2026"},
	}
	for _, test := range chatTimes {
		if got := formatChatTimestamp(test.value, now); got != test.want {
			t.Errorf("chat timestamp %s = %q, want %q", test.value, got, test.want)
		}
	}
	if got := formatDayLabel(now, now); got != "Today" {
		t.Fatalf("day label = %q", got)
	}
	if got := formatDayLabel(now.Add(-24*time.Hour), now); got != "Yesterday" {
		t.Fatalf("yesterday label = %q", got)
	}
	if got := formatDayLabel(now.Add(-3*24*time.Hour), now); got != "Tuesday, 15 December 2026" {
		t.Fatalf("older day label = %q", got)
	}

	multiline := "hello" + string(rune(10)) + "world"
	if got := messagePreview(model.Message{Body: multiline}); got != "hello world" {
		t.Fatalf("preview = %q", got)
	}
	if got := messagePreview(model.Message{Body: "old", Revoked: true}); got != "Message deleted" {
		t.Fatalf("revoked preview = %q", got)
	}
	if got := messagePreview(model.Message{Kind: model.KindImage}); got != "Photo" {
		t.Fatalf("kind preview = %q", got)
	}
	chat := model.Chat{IsConversation: true, Pinned: true, MutedUntil: now.Add(time.Hour)}
	if got := chatSubtitle(chat, now); got != "Direct chat · Muted · Pinned" {
		t.Fatalf("chat subtitle = %q", got)
	}
	if got := chatSubtitle(model.Chat{IsGroup: true}, now); got != "Group directory" {
		t.Fatalf("directory subtitle = %q", got)
	}
	if got := ellipsizeRunes("abcdef", 4); got != "abc…" {
		t.Fatalf("ellipsized text = %q", got)
	}
}

func TestStatusFormatting(t *testing.T) {
	tests := []struct {
		status      model.Status
		marker      string
		description string
	}{
		{model.StatusPending, "○", "Sending"},
		{model.StatusSent, "✓", "Sent"},
		{model.StatusDelivered, "✓✓", "Delivered"},
		{model.StatusRead, "✓✓", "Read"},
		{model.StatusFailed, "!", "Failed"},
	}
	for _, test := range tests {
		message := model.Message{FromMe: true, Status: test.status}
		if got := statusMarker(message); got != test.marker {
			t.Errorf("status %s marker = %q", test.status, got)
		}
		if got := statusDescription(message); got != test.description {
			t.Errorf("status %s description = %q", test.status, got)
		}
	}
	if got := statusMarker(model.Message{Status: model.StatusRead}); got != "" {
		t.Fatalf("incoming marker = %q", got)
	}
	if !strings.Contains(statusDescription(model.Message{FromMe: true, Status: model.StatusRead}), "Read") {
		t.Fatal("read description missing")
	}
}
