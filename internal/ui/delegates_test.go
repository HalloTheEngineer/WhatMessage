//go:build ui

package ui

import (
	"runtime"
	"strings"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func layoutOption(width int) *qt.QStyleOptionViewItem {
	option := qt.NewQStyleOptionViewItem()
	rect := qt.NewQRect4(0, 0, width, 1000)
	option.SetRect(*rect)
	rect.Delete()
	font := qt.NewQFont()
	option.SetFont(*font)
	font.Delete()
	return option
}

func TestMessageLayoutWrapsAndAligns(t *testing.T) {
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.Local)
	previous := model.Message{Timestamp: now.Add(-time.Minute)}
	message := model.Message{
		ChatJID: "123@s.whatsapp.net", Timestamp: now, Kind: model.KindText,
		Body: strings.Repeat("wrapping text ", 24),
	}
	narrowOption := layoutOption(320)
	defer narrowOption.Delete()
	wideOption := layoutOption(1000)
	defer wideOption.Delete()
	narrow := layoutMessage(narrowOption, message, &previous, now)
	wide := layoutMessage(wideOption, message, &previous, now)
	if narrow.body.height <= wide.body.height {
		t.Fatalf("narrow body height = %d, wide = %d", narrow.body.height, wide.body.height)
	}
	if narrow.bubble.x != 8 {
		t.Fatalf("incoming x = %d", narrow.bubble.x)
	}

	outgoing := message
	outgoing.FromMe = true
	outgoingLayout := layoutMessage(wideOption, outgoing, &previous, now)
	if got := outgoingLayout.bubble.x + outgoingLayout.bubble.width; got != wide.rowWidth-14 {
		t.Fatalf("outgoing right edge = %d, want %d", got, wide.rowWidth-14)
	}
}

func TestMessageLayoutQuoteSenderDayAndStatus(t *testing.T) {
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.Local)
	option := layoutOption(640)
	defer option.Delete()
	message := model.Message{
		ChatJID: "group@g.us", SenderName: "Mina", Timestamp: now,
		Kind: model.KindText, Body: "Reply", QuoteID: "quoted", QuoteBody: "Original",
		FromMe: true, Status: model.StatusRead, EditedAt: now.Add(-time.Minute),
	}
	layout := layoutMessage(option, message, nil, now)
	if layout.dayLabel != "Today" || layout.day.height == 0 {
		t.Fatalf("day separator = %+v", layout.day)
	}
	if layout.quote.height == 0 || layout.body.y < layout.quote.y+layout.quote.height {
		t.Fatalf("quote layout = %+v, body = %+v", layout.quote, layout.body)
	}
	if !strings.Contains(layout.metaText, "edited") || !strings.Contains(layout.metaText, "✓✓") {
		t.Fatalf("metadata = %q", layout.metaText)
	}

	incoming := message
	incoming.FromMe = false
	incoming.Status = ""
	withSender := layoutMessage(option, incoming, nil, now)
	if withSender.sender.height == 0 {
		t.Fatal("group sender label missing")
	}
	previous := model.Message{Timestamp: now.Add(-time.Minute)}
	sameDay := layoutMessage(option, incoming, &previous, now)
	if sameDay.dayLabel != "" || sameDay.day.height != 0 {
		t.Fatalf("unexpected same-day separator: %+v", sameDay.day)
	}
}

func TestMessageLayoutStaysWithinNarrowRows(t *testing.T) {
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.Local)
	message := model.Message{Timestamp: now, Kind: model.KindText, Body: strings.Repeat("long ", 30), FromMe: true}
	for _, width := range []int{40, 120, 240, 320, 640, 1000} {
		option := layoutOption(width)
		layout := layoutMessage(option, message, nil, now)
		option.Delete()
		if layout.bubble.x < 0 || layout.bubble.x+layout.bubble.width > layout.rowWidth {
			t.Errorf("width %d: bubble escapes row: %+v", width, layout.bubble)
		}
		if layout.body.width <= 0 || layout.rowHeight <= 0 {
			t.Errorf("width %d: invalid layout: %+v", width, layout)
		}
	}
}

func TestMessageLayoutSurvivesGC(t *testing.T) {
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.Local)
	option := layoutOption(320)
	defer option.Delete()

	for i := 0; i < 64; i++ {
		message := model.Message{
			ChatJID: "123@s.whatsapp.net", Timestamp: now.Add(time.Duration(i) * time.Minute),
			Kind: model.KindText, Body: strings.Repeat("incoming wrapped message ", 8),
			QuoteID: "quoted", QuoteBody: "Original message", FromMe: i%2 == 0,
		}
		layout := layoutMessage(option, message, nil, now)
		if layout.rowHeight <= 0 || layout.body.height <= 0 {
			t.Fatalf("iteration %d: invalid layout: %+v", i, layout)
		}
		runtime.GC()
		runtime.Gosched()
	}
	runtime.GC()
	runtime.Gosched()
}

func TestMessageLayoutTranslate(t *testing.T) {
	now := time.Date(2026, time.December, 18, 15, 4, 0, 0, time.Local)
	option := layoutOption(640)
	defer option.Delete()
	layout := layoutMessage(option, model.Message{Timestamp: now, Body: "text"}, nil, now)
	x, y := layout.bubble.x, layout.bubble.y
	layout.translate(30, 50)
	if layout.bubble.x != x+30 || layout.bubble.y != y+50 {
		t.Fatalf("translated bubble = %+v", layout.bubble)
	}
	if layout.body.x != layout.bubble.x+12 || layout.body.y <= layout.bubble.y {
		t.Fatalf("translated body = %+v, bubble = %+v", layout.body, layout.bubble)
	}
}
