package control

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestQuotedReplyIsForwarded(t *testing.T) {
	_, _, messenger, socket := testServer(t)
	client := ipc.NewClient(socket)
	if _, err := client.Send(context.Background(), "1@s.whatsapp.net", "response", "message-1"); err != nil {
		t.Fatal(err)
	}
	if len(messenger.replies) != 1 || messenger.replies[0] != "message-1" {
		t.Fatalf("replies = %v", messenger.replies)
	}
}

func TestSyncEndpoints(t *testing.T) {
	_, _, messenger, socket := testServer(t)
	client := ipc.NewClient(socket)
	ctx := context.Background()
	state, err := client.SyncDirectory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != model.SyncDirectory || messenger.directoryCalls != 1 {
		t.Fatalf("directory = %+v, calls=%d", state, messenger.directoryCalls)
	}
	state, err = client.SyncHistory(ctx, "1@s.whatsapp.net", 50)
	if err != nil {
		t.Fatal(err)
	}
	if state.Kind != model.SyncHistory || messenger.historyChat != "1@s.whatsapp.net" || messenger.historyCount != 50 {
		t.Fatalf("history = %+v, %+v", state, messenger)
	}
	if err := client.CancelSync(ctx); err != nil {
		t.Fatal(err)
	}
	if messenger.cancelled != 1 {
		t.Fatalf("cancelled = %d", messenger.cancelled)
	}
}

func TestSyncErrorMapping(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code string
	}{
		{name: "active", err: model.ErrSyncInProgress, code: "sync_in_progress"},
		{name: "anchor", err: model.ErrNoHistoryAnchor, code: "no_history_anchor"},
		{name: "connected", err: model.ErrNotConnected, code: "unavailable"},
		{name: "storage", err: model.ErrSyncUnavailable, code: "unavailable"},
		{name: "invalid", err: fmt.Errorf("%w: bad limit", model.ErrInvalidSyncRequest), code: "invalid_request"},
		{name: "send", err: errors.New("send failed"), code: "sync_failed"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, messenger, socket := testServer(t)
			messenger.syncErr = test.err
			client := ipc.NewClient(socket)
			_, err := client.SyncDirectory(context.Background())
			var apiErr *ipc.Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("error = %T %v", err, err)
			}
			if apiErr.Code != test.code {
				t.Fatalf("code = %q, want %q", apiErr.Code, test.code)
			}
		})
	}
}
