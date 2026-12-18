package ipc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"testing"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

var ipcTestPNG = []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}

func TestAvatarClientValidation(t *testing.T) {
	socket := t.TempDir() + "/avatar.sock"
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("chat") {
		case "ok@s.whatsapp.net":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(ipcTestPNG)
		case "missing@s.whatsapp.net":
			http.NotFound(w, r)
		case "large@s.whatsapp.net":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(make([]byte, model.MaxAvatarBytes+1))
		case "invalid@s.whatsapp.net":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte("plain text"))
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(ErrorResponse{Error: Error{Code: "unavailable", Message: "down"}})
		}
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	client := NewClient(socket)
	data, contentType, err := client.Avatar(context.Background(), "ok@s.whatsapp.net")
	if err != nil {
		t.Fatalf("Avatar: %v", err)
	}
	if !bytes.Equal(data, ipcTestPNG) || contentType != "image/png" {
		t.Fatalf("avatar = %v, %q", data, contentType)
	}
	if _, _, err := client.Avatar(context.Background(), "missing@s.whatsapp.net"); !errors.Is(err, ErrAvatarNotFound) {
		t.Fatalf("missing error = %v", err)
	}
	for _, jid := range []string{"large@s.whatsapp.net", "invalid@s.whatsapp.net"} {
		if _, _, err := client.Avatar(context.Background(), jid); err == nil {
			t.Fatalf("expected %s to fail", jid)
		}
	}
	_, _, err = client.Avatar(context.Background(), "failure@s.whatsapp.net")
	var apiErr *Error
	if !errors.As(err, &apiErr) || apiErr.Code != "unavailable" {
		t.Fatalf("service error = %v", err)
	}
}
