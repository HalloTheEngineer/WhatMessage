//go:build ui

package ui

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	qt "github.com/mappu/miqt/qt6"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

type fakeAvatarClient struct {
	mu      sync.Mutex
	calls   []string
	err     error
	block   bool
	started chan string
}

func (f *fakeAvatarClient) Avatar(ctx context.Context, jid string) ([]byte, string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, jid)
	f.mu.Unlock()
	if f.started != nil {
		f.started <- jid
	}
	if f.block {
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	return nil, "", f.err
}

func (f *fakeAvatarClient) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := append([]string(nil), f.calls...)
	sort.Strings(out)
	return out
}

func synchronousAvatarCache(client avatarClient) *AvatarCache {
	cache := newAvatarCache(client)
	cache.start = func(callback func()) { callback() }
	return cache
}

func TestFixtureAvatarImageDeterministic(t *testing.T) {
	first := fixtureAvatarImage()
	if !bytes.Equal(first, fixtureAvatarImage()) {
		t.Fatal("fixture avatar encoding is not deterministic")
	}
	pixmap := decodeAvatar(first)
	if pixmap == nil {
		t.Fatal("valid fixture avatar did not decode")
	}
	if pixmap.Width() != 128 || pixmap.Height() != 128 {
		t.Fatalf("avatar size = %dx%d", pixmap.Width(), pixmap.Height())
	}
	deletePixmap(pixmap)
	if invalid := decodeAvatar([]byte("not an image")); invalid != nil {
		deletePixmap(invalid)
		t.Fatal("invalid avatar data produced a pixmap")
	}
}

func TestAvatarCacheDeduplicatesAndCoolsDownFailures(t *testing.T) {
	client := &fakeAvatarClient{err: ipc.ErrAvatarNotFound}
	cache := synchronousAvatarCache(client)
	defer cache.Close()
	cache.Prefetch([]string{"a@s.whatsapp.net", "a@s.whatsapp.net", "b@s.whatsapp.net", " "})
	cache.wg.Wait()
	if got := len(client.snapshot()); got != 2 {
		t.Fatalf("requests = %d, want 2: %v", got, client.snapshot())
	}
	cache.Prefetch([]string{"a@s.whatsapp.net", "b@s.whatsapp.net"})
	cache.wg.Wait()
	if got := len(client.snapshot()); got != 2 {
		t.Fatalf("requests after cooldown = %d: %v", got, client.snapshot())
	}
}

func TestAvatarCacheCloseCancelsPendingRequests(t *testing.T) {
	client := &fakeAvatarClient{block: true, started: make(chan string, 2)}
	cache := synchronousAvatarCache(client)
	cache.Prefetch([]string{"a@s.whatsapp.net", "b@s.whatsapp.net"})
	for i := 0; i < 2; i++ {
		select {
		case <-client.started:
		case <-time.After(2 * time.Second):
			t.Fatal("avatar request did not start")
		}
	}
	done := make(chan struct{})
	go func() {
		cache.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel pending requests")
	}
	cache.Prefetch([]string{"c@s.whatsapp.net"})
	if got := len(client.snapshot()); got != 2 {
		t.Fatalf("requests after Close = %d", got)
	}
}

func TestAvatarCacheBoundsFailureHistory(t *testing.T) {
	client := &fakeAvatarClient{err: ipc.ErrAvatarNotFound}
	cache := synchronousAvatarCache(client)
	defer cache.Close()
	jids := make([]string, maxCachedAvatarFailures+20)
	for i := range jids {
		jids[i] = fmt.Sprintf("%d@s.whatsapp.net", i)
	}
	cache.Prefetch(jids)
	cache.wg.Wait()
	cache.mu.RLock()
	failures := len(cache.failed)
	cache.mu.RUnlock()
	if failures != maxCachedAvatarFailures {
		t.Fatalf("failure history = %d, want %d", failures, maxCachedAvatarFailures)
	}
}

func TestVisibleAvatarSchedulingDoesNotFetchDirectory(t *testing.T) {
	app := NewApp("")
	defer app.Close()
	app.buildWindow()
	now := time.Now()
	chats := make([]model.Chat, 200)
	for i := range chats {
		chats[i] = model.Chat{
			JID:  fmt.Sprintf("jid-%03d@s.whatsapp.net", i),
			Name: fmt.Sprintf("Chat %03d", i), IsConversation: true,
			LastActivityAt: now.Add(time.Duration(i) * time.Minute),
		}
	}
	app.chatState.SetChats(chats)
	app.chatModel = NewChatModel(app.chatState)
	client := &fakeAvatarClient{err: ipc.ErrAvatarNotFound}
	app.avatars = synchronousAvatarCache(client)
	app.headerAvatar.avatars = app.avatars
	app.chatDelegate = NewChatDelegate(app.chatModel, app.theme, app.avatars, app.now)
	app.chatView.SetModel(app.chatModel.QAbstractItemModel)
	app.chatView.SetItemDelegate(app.chatDelegate.QStyledItemDelegate.QAbstractItemDelegate)
	app.selected = "jid-000@s.whatsapp.net"
	app.window.Resize(400, 720)
	app.window.Show()
	qt.QCoreApplication_ProcessEvents()
	defer app.window.Hide()
	if got := len(client.snapshot()); got != 0 {
		t.Fatalf("painting scheduled %d avatar requests", got)
	}

	app.scheduleVisibleAvatars()
	app.avatars.wg.Wait()
	calls := client.snapshot()
	if len(calls) == 0 || len(calls) > 24 {
		t.Fatalf("visible avatar requests = %d, want a small viewport-sized set", len(calls))
	}
	foundSelected := false
	for _, jid := range calls {
		if jid == app.selected {
			foundSelected = true
		}
	}
	if !foundSelected {
		t.Fatalf("selected header avatar missing from requests: %v", calls)
	}
}
