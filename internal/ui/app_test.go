//go:build ui

package ui

import (
	"testing"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestIsCurrentOpenRejectsStaleSelections(t *testing.T) {
	app := &App{selected: "new@s.whatsapp.net", openGeneration: 2}
	if app.isCurrentOpen(1, "new@s.whatsapp.net") {
		t.Fatal("accepted an old generation")
	}
	if app.isCurrentOpen(2, "old@s.whatsapp.net") {
		t.Fatal("accepted an old chat")
	}
	if !app.isCurrentOpen(2, "new@s.whatsapp.net") {
		t.Fatal("rejected the current chat")
	}
}

func TestSyncFailureText(t *testing.T) {
	tests := []struct {
		name    string
		kind    model.SyncKind
		message string
		want    string
	}{
		{
			name:    "recent timeout explains directory limitation",
			kind:    model.SyncRecent,
			message: "sync timed out",
			want:    "Conversation metadata unavailable: sync timed out; directory search is not WhatsApp Web recency",
		},
		{
			name: "recent empty error has fallback",
			kind: model.SyncRecent,
			want: "Conversation metadata unavailable: request failed; directory search is not WhatsApp Web recency",
		},
		{
			name:    "other sync keeps existing error",
			kind:    model.SyncHistory,
			message: "history import failed",
			want:    "Sync failed: history import failed",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := syncFailureText(test.kind, test.message); got != test.want {
				t.Fatalf("syncFailureText() = %q, want %q", got, test.want)
			}
		})
	}
}
