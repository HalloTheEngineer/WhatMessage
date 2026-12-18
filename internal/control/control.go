// Package control exposes the local HTTP/JSON control API over a Unix socket.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/ipc"
	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/HalloTheEngineer/WhatMessage/internal/store"
)

// Messenger exposes the WhatsApp operations used by the control API.
type Messenger interface {
	SendText(ctx context.Context, jid, text, replyTo string) (string, error)
	CanonicalChat(ctx context.Context, jid string) (string, error)
	SyncRecent(ctx context.Context, conversations uint32) (model.SyncState, error)
	SyncDirectory(ctx context.Context) (model.SyncState, error)
	SyncHistory(ctx context.Context, chat string, count int) (model.SyncState, error)
	CancelSync()
	IsConnected() bool
}

// AvatarSource is implemented by messengers that can serve cached profile
// pictures. It is optional so headless and test messengers remain small.
type AvatarSource interface {
	Avatar(ctx context.Context, jid string) (data []byte, contentType string, found bool, err error)
}

// ConnectionSource reports the current WhatsApp connection state.
type ConnectionSource interface {
	Connection() model.Connection
}

// Server owns the control API HTTP server and live event subscribers.
type Server struct {
	store     *store.Store
	messenger Messenger
	conn      ConnectionSource

	mu          sync.Mutex
	subscribers map[chan model.Event]struct{}
	httpServer  *http.Server
	listener    net.Listener
	socketPath  string
}

// New creates a control API server.
func New(s *store.Store, messenger Messenger, conn ConnectionSource) *Server {
	return &Server{
		store:       s,
		messenger:   messenger,
		conn:        conn,
		subscribers: make(map[chan model.Event]struct{}),
	}
}

// Publish sends an event to all subscribers. Slow subscribers are dropped so
// the daemon never blocks on a UI client.
func (s *Server) Publish(evt model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subscribers {
		select {
		case ch <- evt:
		default:
			delete(s.subscribers, ch)
			close(ch)
		}
	}
}

// Serve listens on the Unix socket and serves until ctx is cancelled.
func (s *Server) Serve(ctx context.Context, socketPath string) error {
	if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
		return fmt.Errorf("create socket directory: %w", err)
	}
	_ = os.Chmod(filepath.Dir(socketPath), 0o700)
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("listen on control socket: %w", err)
	}
	_ = os.Chmod(socketPath, 0o600)
	s.listener = listener
	s.socketPath = socketPath

	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.handleHealth)
	mux.HandleFunc("GET /v1/chats", s.handleChats)
	mux.HandleFunc("GET /v1/avatar", s.handleAvatar)
	mux.HandleFunc("GET /v1/messages", s.handleMessages)
	mux.HandleFunc("POST /v1/messages", s.handleSend)
	mux.HandleFunc("POST /v1/read", s.handleRead)
	mux.HandleFunc("POST /v1/sync/recent", s.handleSyncRecent)
	mux.HandleFunc("POST /v1/sync/directory", s.handleSyncDirectory)
	mux.HandleFunc("POST /v1/sync/history", s.handleSyncHistory)
	mux.HandleFunc("DELETE /v1/sync", s.handleSyncCancel)
	mux.HandleFunc("GET /v1/events", s.handleEvents)

	s.httpServer = &http.Server{
		Handler:     mux,
		ReadTimeout: 15 * time.Second,
		// No server-wide WriteTimeout: /v1/events is intentionally long-lived.
		// Non-streaming clients apply their own request timeouts.
		IdleTimeout: 60 * time.Second,
	}
	go func() {
		<-ctx.Done()
		_ = s.httpServer.Close()
	}()
	err = s.httpServer.Serve(listener)
	_ = os.Remove(socketPath)
	if errors.Is(err, http.ErrServerClosed) || ctx.Err() != nil {
		return nil
	}
	return err
}

// SocketPath returns the bound socket path once Serve has started.
func (s *Server) SocketPath() string { return s.socketPath }

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	conn := model.Connection{}
	if s.conn != nil {
		conn = s.conn.Connection()
	} else if s.messenger != nil {
		conn.Connected = s.messenger.IsConnected()
		conn.Paired = true
	}
	writeJSON(w, http.StatusOK, ipc.Health{APIVersion: ipc.APIVersion, Connection: conn})
}

func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	raw := strings.TrimSpace(r.URL.Query().Get("chat"))
	if raw == "" {
		writeError(w, http.StatusBadRequest, "invalid_query", "chat is required")
		return
	}
	source, ok := s.messenger.(AvatarSource)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "avatars are not available")
		return
	}
	data, contentType, found, err := source.Avatar(r.Context(), raw)
	if errors.Is(err, model.ErrInvalidChatJID) {
		writeError(w, http.StatusBadRequest, "invalid_query", "invalid chat JID")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, "avatar_error", "could not load avatar")
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "avatar not found")
		return
	}
	detectedType := http.DetectContentType(data)
	if len(data) == 0 || len(data) > model.MaxAvatarBytes ||
		!strings.HasPrefix(contentType, "image/") || !strings.HasPrefix(detectedType, "image/") {
		writeError(w, http.StatusBadGateway, "avatar_error", "invalid avatar response")
		return
	}
	w.Header().Set("Content-Type", detectedType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleChats(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := store.ChatFilter{
		Query:  q.Get("query"),
		Limit:  queryInt(q, "limit"),
		Offset: queryInt(q, "offset"),
	}
	if raw := q.Get("archived"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_query", "archived must be true or false")
			return
		}
		filter.Archived = &v
	}
	if raw := q.Get("includeDirectory"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid_query", "includeDirectory must be true or false")
			return
		}
		filter.IncludeDirectory = v
	}
	chats, err := s.store.Chats(r.Context(), filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "store_error", "could not list chats")
		return
	}
	if chats == nil {
		chats = []model.Chat{}
	}
	writeJSON(w, http.StatusOK, ipc.ChatsResponse{Chats: chats})
}

func (s *Server) canonicalChat(ctx context.Context, raw string) (string, error) {
	if s.messenger == nil {
		return raw, nil
	}
	return s.messenger.CanonicalChat(ctx, raw)
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	chat := strings.TrimSpace(q.Get("chat"))
	if chat == "" {
		writeError(w, http.StatusBadRequest, "invalid_query", "chat is required")
		return
	}
	canonical, err := s.canonicalChat(r.Context(), chat)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query", "invalid chat JID")
		return
	}
	page, err := s.store.Messages(r.Context(), canonical, q.Get("before"), queryInt(q, "limit"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_query", err.Error())
		return
	}
	if page.Messages == nil {
		page.Messages = []model.Message{}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	var req ipc.SendRequest
	if err := decodeBody(w, r, &req); err != nil {
		return
	}
	req.Chat = strings.TrimSpace(req.Chat)
	req.Text = strings.TrimSpace(req.Text)
	if req.Chat == "" || req.Text == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "chat and text are required")
		return
	}
	if len([]rune(req.Text)) > 4096 {
		writeError(w, http.StatusBadRequest, "invalid_request", "message is too long")
		return
	}
	if s.messenger == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "WhatsApp is not available")
		return
	}
	id, err := s.messenger.SendText(r.Context(), req.Chat, req.Text, req.ReplyTo)
	if err != nil {
		writeError(w, http.StatusBadGateway, "send_failed", "message could not be sent")
		return
	}
	writeJSON(w, http.StatusAccepted, ipc.SendResponse{ID: id})
}

func (s *Server) handleSyncRecent(w http.ResponseWriter, r *http.Request) {
	var req ipc.SyncRecentRequest
	if err := decodeBody(w, r, &req); err != nil {
		return
	}
	if s.messenger == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "WhatsApp is not available")
		return
	}
	state, err := s.messenger.SyncRecent(r.Context(), req.Conversations)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, state)
}

func (s *Server) handleSyncDirectory(w http.ResponseWriter, r *http.Request) {
	if s.messenger == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "WhatsApp is not available")
		return
	}
	state, err := s.messenger.SyncDirectory(r.Context())
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, state)
}

func (s *Server) handleSyncHistory(w http.ResponseWriter, r *http.Request) {
	var req ipc.SyncHistoryRequest
	if err := decodeBody(w, r, &req); err != nil {
		return
	}
	req.Chat = strings.TrimSpace(req.Chat)
	if req.Chat == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "chat is required")
		return
	}
	if s.messenger == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "WhatsApp is not available")
		return
	}
	state, err := s.messenger.SyncHistory(r.Context(), req.Chat, req.Count)
	if err != nil {
		writeSyncError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, state)
}

func (s *Server) handleSyncCancel(w http.ResponseWriter, r *http.Request) {
	if s.messenger == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "WhatsApp is not available")
		return
	}
	s.messenger.CancelSync()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRead(w http.ResponseWriter, r *http.Request) {
	var req ipc.ReadRequest
	if err := decodeBody(w, r, &req); err != nil {
		return
	}
	req.Chat = strings.TrimSpace(req.Chat)
	if req.Chat == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "chat is required")
		return
	}
	canonical, err := s.canonicalChat(r.Context(), req.Chat)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid chat JID")
		return
	}
	req.Chat = canonical
	if err := s.store.MarkRead(r.Context(), req.Chat); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "chat_not_found", "chat not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "store_error", "could not mark chat read")
		return
	}
	if chat, found, err := s.store.Chat(r.Context(), req.Chat); err == nil && found {
		s.Publish(model.NewEvent(model.EventChat, chat))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "unsupported", "streaming is not supported")
		return
	}
	ch := make(chan model.Event, 32)
	s.mu.Lock()
	s.subscribers[ch] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.subscribers, ch)
		s.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	// Send an initial connection event so the UI can render state immediately.
	conn := model.Connection{}
	if s.conn != nil {
		conn = s.conn.Connection()
	}
	_ = writeSSE(w, model.NewEvent(model.EventConnection, conn))
	flusher.Flush()

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case evt, ok := <-ch:
			if !ok {
				return
			}
			if err := writeSSE(w, evt); err != nil {
				return
			}
			flusher.Flush()
		case <-keepalive.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeSSE(w http.ResponseWriter, evt model.Event) error {
	raw, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", evt.Type, raw)
	return err
}

func decodeBody(w http.ResponseWriter, r *http.Request, out any) error {
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "request body is not valid JSON")
		return err
	}
	return nil
}

func queryInt(q url.Values, key string) int {
	values := q[key]
	if len(values) == 0 {
		return 0
	}
	n, _ := strconv.Atoi(values[0])
	return n
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeSyncError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, model.ErrSyncInProgress):
		writeError(w, http.StatusConflict, "sync_in_progress", "another sync is already running")
	case errors.Is(err, model.ErrNoHistoryAnchor):
		writeError(w, http.StatusConflict, "no_history_anchor", "receive or send a message in this chat first")
	case errors.Is(err, model.ErrNotConnected):
		writeError(w, http.StatusServiceUnavailable, "unavailable", "WhatsApp is not connected")
	case errors.Is(err, model.ErrSyncUnavailable):
		writeError(w, http.StatusServiceUnavailable, "unavailable", err.Error())
	case errors.Is(err, model.ErrInvalidSyncRequest):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		writeError(w, http.StatusBadGateway, "sync_failed", "sync request could not be started")
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, ipc.ErrorResponse{Error: ipc.Error{Code: code, Message: message}})
}
