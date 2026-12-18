// Package ipc defines the wire types and client for the local control API.
// The API is HTTP/JSON over a Unix socket; no network listener is created.
package ipc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

// APIVersion is the current control API version.
const APIVersion = 1

// ErrAvatarNotFound indicates that the initials fallback should be used.
var ErrAvatarNotFound = errors.New("avatar not found")

// Error is a stable API error response.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse is the envelope returned for failures.
type ErrorResponse struct {
	Error Error `json:"error"`
}

// Health is the response from GET /v1/health.
type Health struct {
	APIVersion int              `json:"apiVersion"`
	Connection model.Connection `json:"connection"`
}

// ChatsResponse is the response from GET /v1/chats.
type ChatsResponse struct {
	Chats []model.Chat `json:"chats"`
}

// SendRequest is the body for POST /v1/messages.
type SendRequest struct {
	Chat    string `json:"chat"`
	Text    string `json:"text"`
	ReplyTo string `json:"replyTo,omitempty"`
}

// SendResponse is returned after a message is accepted for sending.
type SendResponse struct {
	ID string `json:"id"`
}

// ReadRequest is the body for POST /v1/read.
type ReadRequest struct {
	Chat string `json:"chat"`
}

// SyncRecentRequest bounds an explicit metadata-only recent-conversation request.
type SyncRecentRequest struct {
	Conversations uint32 `json:"conversations"`
}

// SyncHistoryRequest anchors an older-message request to a chat.
type SyncHistoryRequest struct {
	Chat  string `json:"chat"`
	Count int    `json:"count"`
}

// Client talks to the daemon over its Unix socket.
type Client struct {
	socketPath string
	http       *http.Client
}

// NewClient creates a control API client for the given socket path.
func NewClient(socketPath string) *Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		socketPath: socketPath,
		http:       &http.Client{Transport: transport, Timeout: 30 * time.Second},
	}
}

// Health fetches daemon health and connection state.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var out Health
	err := c.get(ctx, "/v1/health", nil, &out)
	return out, err
}

// Chats lists actual conversations with optional filtering.
func (c *Client) Chats(ctx context.Context, query string, archived *bool, limit, offset int) ([]model.Chat, error) {
	return c.chats(ctx, query, archived, limit, offset, false)
}

// ChatsIncludingDirectory also lists saved contacts and groups for search.
func (c *Client) ChatsIncludingDirectory(ctx context.Context, query string, archived *bool, limit, offset int) ([]model.Chat, error) {
	return c.chats(ctx, query, archived, limit, offset, true)
}

func (c *Client) chats(ctx context.Context, query string, archived *bool, limit, offset int, includeDirectory bool) ([]model.Chat, error) {
	q := url.Values{}
	if query != "" {
		q.Set("query", query)
	}
	if archived != nil {
		if *archived {
			q.Set("archived", "true")
		} else {
			q.Set("archived", "false")
		}
	}
	if includeDirectory {
		q.Set("includeDirectory", "true")
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	if offset > 0 {
		q.Set("offset", fmt.Sprint(offset))
	}
	var out ChatsResponse
	err := c.get(ctx, "/v1/chats", q, &out)
	return out.Chats, err
}

// Avatar fetches one profile picture without exposing its cache path.
func (c *Client) Avatar(ctx context.Context, jid string) ([]byte, string, error) {
	q := url.Values{"chat": []string{jid}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/v1/avatar?"+q.Encode(), nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("avatar request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", ErrAvatarNotFound
	}
	if resp.StatusCode >= 400 {
		var apiErr ErrorResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&apiErr); err == nil && apiErr.Error.Code != "" {
			return nil, "", &apiErr.Error
		}
		return nil, "", fmt.Errorf("avatar request: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, model.MaxAvatarBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read avatar: %w", err)
	}
	if len(data) == 0 || len(data) > model.MaxAvatarBytes {
		return nil, "", fmt.Errorf("invalid avatar size")
	}
	contentType := http.DetectContentType(data)
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", fmt.Errorf("invalid avatar content")
	}
	return data, contentType, nil
}

// Messages fetches one page of messages.
func (c *Client) Messages(ctx context.Context, chat, before string, limit int) (model.Page, error) {
	q := url.Values{"chat": {chat}}
	if before != "" {
		q.Set("before", before)
	}
	if limit > 0 {
		q.Set("limit", fmt.Sprint(limit))
	}
	var out model.Page
	err := c.get(ctx, "/v1/messages", q, &out)
	return out, err
}

// Send sends a text message, optionally as a reply.
func (c *Client) Send(ctx context.Context, chat, text, replyTo string) (string, error) {
	var out SendResponse
	err := c.post(ctx, "/v1/messages", SendRequest{Chat: chat, Text: text, ReplyTo: replyTo}, &out)
	return out.ID, err
}

// MarkRead marks a chat as read.
func (c *Client) MarkRead(ctx context.Context, chat string) error {
	return c.post(ctx, "/v1/read", ReadRequest{Chat: chat}, nil)
}

// SyncRecent requests recent-conversation metadata without downloading messages.
func (c *Client) SyncRecent(ctx context.Context, conversations uint32) (model.SyncState, error) {
	var out model.SyncState
	err := c.post(ctx, "/v1/sync/recent", SyncRecentRequest{Conversations: conversations}, &out)
	return out, err
}

// SyncDirectory refreshes contacts and joined groups without downloading messages.
func (c *Client) SyncDirectory(ctx context.Context) (model.SyncState, error) {
	var out model.SyncState
	err := c.post(ctx, "/v1/sync/directory", struct{}{}, &out)
	return out, err
}

// SyncHistory requests older messages for one chat.
func (c *Client) SyncHistory(ctx context.Context, chat string, count int) (model.SyncState, error) {
	var out model.SyncState
	err := c.post(ctx, "/v1/sync/history", SyncHistoryRequest{Chat: chat, Count: count}, &out)
	return out, err
}

// CancelSync cancels the active sync request.
func (c *Client) CancelSync(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, "http://unix/v1/sync", nil)
	if err != nil {
		return err
	}
	return c.do(req, nil)
}

// Events opens the SSE stream. The returned channel closes when the stream
// ends or ctx is cancelled. The caller should reconnect with backoff.
func (c *Client) Events(ctx context.Context) (<-chan model.Event, <-chan error) {
	events := make(chan model.Event, 64)
	errs := make(chan error, 1)
	go func() {
		defer close(events)
		defer close(errs)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/v1/events", nil)
		if err != nil {
			errs <- err
			return
		}
		req.Header.Set("Accept", "text/event-stream")
		// No client timeout for the streaming request.
		client := &http.Client{Transport: c.http.Transport}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() == nil {
				errs <- err
			}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			errs <- fmt.Errorf("events: HTTP %d", resp.StatusCode)
			return
		}
		if err := readSSE(ctx, resp.Body, events); err != nil && ctx.Err() == nil {
			errs <- err
		}
	}()
	return events, errs
}

func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	u := "http://unix" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	return c.do(req, out)
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix"+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, out)
}

func (c *Client) do(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("control request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var apiErr ErrorResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&apiErr); err == nil && apiErr.Error.Code != "" {
			return &apiErr.Error
		}
		return fmt.Errorf("control request: HTTP %d", resp.StatusCode)
	}
	if out == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// Error implements the error interface for API errors.
func (e *Error) Error() string {
	return e.Code + ": " + e.Message
}

// readSSE parses a server-sent event stream into model events.
func readSSE(ctx context.Context, body io.Reader, out chan<- model.Event) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var eventType string
	var data strings.Builder
	flush := func() error {
		if data.Len() == 0 {
			eventType = ""
			return nil
		}
		raw := strings.TrimSuffix(data.String(), "\n")
		data.Reset()
		typ := eventType
		eventType = ""
		var evt model.Event
		if err := json.Unmarshal([]byte(raw), &evt); err != nil {
			return fmt.Errorf("decode event: %w", err)
		}
		if evt.Type == "" {
			evt.Type = model.EventType(typ)
		}
		select {
		case out <- evt:
		case <-ctx.Done():
			return ctx.Err()
		}
		return nil
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := scanner.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return err
			}
		case strings.HasPrefix(line, "event:"):
			eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			data.WriteByte('\n')
		case strings.HasPrefix(line, ":"):
			// comment / keepalive
		}
	}
	if err := scanner.Err(); err != nil && !errors.Is(err, context.Canceled) {
		return err
	}
	return flush()
}
