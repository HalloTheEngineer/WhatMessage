package wa

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

const (
	avatarTTL     = 7 * 24 * time.Hour
	noAvatarTTL   = 12 * time.Hour
	maxAvatarSize = model.MaxAvatarBytes
)

type avatarCache struct {
	dir    string
	log    zerolog.Logger
	client *whatsmeow.Client
	http   *http.Client
	locks  sync.Map // jid string -> *sync.Mutex
}

func newAvatarCache(dir string, log zerolog.Logger, client *whatsmeow.Client) *avatarCache {
	return &avatarCache{
		dir:    dir,
		log:    log.With().Str("component", "avatars").Logger(),
		client: client,
		http:   &http.Client{Timeout: 8 * time.Second},
	}
}

// Avatar returns a profile picture for the control API. Local chat identifiers
// remain canonical while the profile request uses the preferred protocol JID.
func (c *Client) Avatar(ctx context.Context, raw string) ([]byte, string, bool, error) {
	jid, err := types.ParseJID(strings.TrimSpace(raw))
	if err != nil || jid.IsEmpty() || jid.User == "" {
		return nil, "", false, model.ErrInvalidChatJID
	}
	if jid == types.StatusBroadcastJID || jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer {
		return nil, "", false, nil
	}
	switch jid.Server {
	case types.DefaultUserServer, types.LegacyUserServer, types.HiddenUserServer, types.GroupServer:
	default:
		return nil, "", false, model.ErrInvalidChatJID
	}
	if c.avatar == nil {
		return nil, "", false, nil
	}
	path := c.avatar.Path(ctx, c.protocolJID(ctx, jid))
	if path == "" {
		return nil, "", false, nil
	}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, fmt.Errorf("open avatar: %w", err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxAvatarSize+1))
	if err != nil {
		return nil, "", false, fmt.Errorf("read avatar: %w", err)
	}
	if len(data) == 0 || len(data) > maxAvatarSize {
		return nil, "", false, fmt.Errorf("invalid avatar size")
	}
	contentType := http.DetectContentType(data)
	if !strings.HasPrefix(contentType, "image/") {
		return nil, "", false, fmt.Errorf("invalid avatar content")
	}
	return data, contentType, true, nil
}

// Path returns a cached profile picture path, fetching it if needed.
// A missing avatar is cached for a while to avoid hammering the API.
func (a *avatarCache) Path(ctx context.Context, jid types.JID) string {
	key := jid.String()
	path := a.filePath(key)
	marker := a.markerPath(key)

	lockAny, _ := a.locks.LoadOrStore(key, &sync.Mutex{})
	lock := lockAny.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if info, err := os.Stat(path); err == nil {
		if time.Since(info.ModTime()) < avatarTTL {
			return path
		}
		// Stale: return it now and refresh in the background.
		go func() {
			refreshCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = a.refresh(refreshCtx, jid, path, marker)
		}()
		return path
	}
	if info, err := os.Stat(marker); err == nil && time.Since(info.ModTime()) < noAvatarTTL {
		return ""
	}

	fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.refresh(fetchCtx, jid, path, marker); err != nil {
		a.log.Debug().Err(err).Str("jid", key).Msg("avatar fetch failed")
	}
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func (a *avatarCache) refresh(ctx context.Context, jid types.JID, path, marker string) error {
	info, err := a.client.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview: true})
	if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) {
		return a.writeMarker(marker)
	}
	if err != nil {
		return fmt.Errorf("get profile picture URL: %w", err)
	}
	if info == nil || info.URL == "" {
		return a.writeMarker(marker)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	resp, err := a.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download avatar: HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(a.dir, ".avatar-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	limited := io.LimitReader(resp.Body, maxAvatarSize+1)
	written, copyErr := io.Copy(tmp, limited)
	closeErr := tmp.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written > maxAvatarSize {
		return errors.New("avatar is too large")
	}
	if written == 0 {
		return a.writeMarker(marker)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	_ = os.Remove(marker)
	return nil
}

func (a *avatarCache) writeMarker(marker string) error {
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(marker, []byte("no avatar"), 0o600); err != nil {
		return err
	}
	return nil
}

func (a *avatarCache) Invalidate(jid types.JID) {
	key := jid.String()
	_ = os.Remove(a.filePath(key))
	_ = os.Remove(a.markerPath(key))
}

func (a *avatarCache) Cleanup(maxAge time.Duration) {
	entries, err := os.ReadDir(a.dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(a.dir, entry.Name()))
		}
	}
}

func (a *avatarCache) filePath(key string) string {
	return filepath.Join(a.dir, avatarHash(key)+".jpg")
}

func (a *avatarCache) markerPath(key string) string {
	return filepath.Join(a.dir, avatarHash(key)+".none")
}

func avatarHash(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:12])
}
