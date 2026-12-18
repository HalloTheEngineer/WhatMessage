package state

import (
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestPrependEmptyPageKeepsCursor(t *testing.T) {
	c := NewConversation()
	c.Open("chat")
	c.SetPage(model.Page{Messages: []model.Message{{ID: "m1", ChatJID: "chat", Timestamp: time.Now()}}, Before: "cursor", HasOlder: true})
	c.PrependOlder(model.Page{})
	before, _ := c.Before()
	if before != "cursor" {
		t.Fatalf("before = %q", before)
	}
}

func TestDaySeparatorsUseLocalCalendarDays(t *testing.T) {
	original := time.Local
	time.Local = time.FixedZone("UTC+14", 14*60*60)
	t.Cleanup(func() { time.Local = original })
	first := time.Date(2026, 1, 1, 23, 30, 0, 0, time.Local)
	second := time.Date(2026, 1, 2, 0, 15, 0, 0, time.Local)
	c := NewConversation()
	c.Open("chat")
	c.SetPage(model.Page{Messages: []model.Message{
		{ID: "second", ChatJID: "chat", Timestamp: second},
		{ID: "first", ChatJID: "chat", Timestamp: first},
	}})
	separators := c.DaySeparators()
	if len(separators) != 2 {
		t.Fatalf("separators = %v", separators)
	}
	if separators[0].Day() != 1 || separators[1].Day() != 2 {
		t.Fatalf("days = %v", separators)
	}
}
