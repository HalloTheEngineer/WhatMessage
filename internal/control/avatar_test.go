package control

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

var avatarPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}

type fakeAvatarMessenger struct {
	*fakeMessenger
	mu          sync.Mutex
	data        []byte
	contentType string
	found       bool
	err         error
	missingJID  string
	gotJID      string
}

func (f *fakeAvatarMessenger) Avatar(_ context.Context, jid string) ([]byte, string, bool, error) {
	f.mu.Lock()
	f.gotJID = jid
	found := f.found && jid != f.missingJID
	f.mu.Unlock()
	return f.data, f.contentType, found, f.err
}

func (f *fakeAvatarMessenger) requestedJID() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gotJID
}

func newFakeAvatarMessenger() *fakeAvatarMessenger {
	return &fakeAvatarMessenger{
		fakeMessenger: &fakeMessenger{connected: true},
		data:          avatarPNG, contentType: "image/png", found: true,
		missingJID: "missing@s.whatsapp.net",
	}
}

func requestAvatar(srv *Server, target string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	resp := httptest.NewRecorder()
	srv.handleAvatar(resp, req)
	return resp
}

func TestAvatarHandlerSuccess(t *testing.T) {
	source := newFakeAvatarMessenger()
	srv := New(nil, source, nil)
	resp := requestAvatar(srv, "/v1/avatar?chat=123%40s.whatsapp.net")
	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.Code, resp.Body.String())
	}
	if source.requestedJID() != "123@s.whatsapp.net" {
		t.Fatalf("JID = %q", source.requestedJID())
	}
	if !bytes.Equal(resp.Body.Bytes(), avatarPNG) {
		t.Fatalf("unexpected avatar bytes: %v", resp.Body.Bytes())
	}
	if got := resp.Header().Get("Content-Type"); got != "image/png" {
		t.Fatalf("Content-Type = %q", got)
	}
	if got := resp.Header().Get("Cache-Control"); got != "private, max-age=86400" {
		t.Fatalf("Cache-Control = %q", got)
	}
	if got := resp.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", got)
	}
}

func TestAvatarHandlerErrors(t *testing.T) {
	tests := []struct {
		name   string
		target string
		edit   func(*fakeAvatarMessenger)
		want   int
	}{
		{name: "missing query", target: "/v1/avatar", want: http.StatusBadRequest},
		{name: "not found", target: "/v1/avatar?chat=missing%40s.whatsapp.net", want: http.StatusNotFound},
		{name: "invalid JID", target: "/v1/avatar?chat=bad", edit: func(f *fakeAvatarMessenger) { f.err = model.ErrInvalidChatJID }, want: http.StatusBadRequest},
		{name: "source failure", target: "/v1/avatar?chat=123%40s.whatsapp.net", edit: func(f *fakeAvatarMessenger) { f.err = errors.New("failed") }, want: http.StatusBadGateway},
		{name: "invalid bytes", target: "/v1/avatar?chat=123%40s.whatsapp.net", edit: func(f *fakeAvatarMessenger) { f.data = []byte("plain text") }, want: http.StatusBadGateway},
		{name: "invalid declared type", target: "/v1/avatar?chat=123%40s.whatsapp.net", edit: func(f *fakeAvatarMessenger) { f.contentType = "text/plain" }, want: http.StatusBadGateway},
		{name: "empty image", target: "/v1/avatar?chat=123%40s.whatsapp.net", edit: func(f *fakeAvatarMessenger) { f.data = nil }, want: http.StatusBadGateway},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			source := newFakeAvatarMessenger()
			if test.edit != nil {
				test.edit(source)
			}
			srv := New(nil, source, nil)
			resp := requestAvatar(srv, test.target)
			if resp.Code != test.want {
				t.Fatalf("status = %d, want %d; body = %s", resp.Code, test.want, resp.Body.String())
			}
		})
	}
}

func TestAvatarHandlerUnavailable(t *testing.T) {
	srv := New(nil, &fakeMessenger{}, nil)
	resp := requestAvatar(srv, "/v1/avatar?chat=123%40s.whatsapp.net")
	if resp.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", resp.Code)
	}
}

func TestAvatarUnixSocketRoundTrip(t *testing.T) {
	source := newFakeAvatarMessenger()
	_, _, _, socket := testServer(t, source)
	client := ipc.NewClient(socket)
	data, contentType, err := client.Avatar(context.Background(), "123@s.whatsapp.net")
	if err != nil {
		t.Fatalf("Avatar: %v", err)
	}
	if !bytes.Equal(data, avatarPNG) || contentType != "image/png" {
		t.Fatalf("avatar = %v, %q", data, contentType)
	}
	_, _, err = client.Avatar(context.Background(), "missing@s.whatsapp.net")
	if !errors.Is(err, ipc.ErrAvatarNotFound) {
		t.Fatalf("missing avatar error = %v", err)
	}
}
