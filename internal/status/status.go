// Package status persists a small, private snapshot of the running relay.
package status

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Snapshot is the machine-readable state exposed by "whatmessage status".
type Snapshot struct {
	Version            string     `json:"version"`
	StartedAt          time.Time  `json:"startedAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	UptimeSeconds      int64      `json:"uptimeSeconds"`
	Connected          bool       `json:"connected"`
	Paired             bool       `json:"paired"`
	JID                string     `json:"jid,omitempty"`
	KeepaliveFailures  int        `json:"keepaliveFailures"`
	LastKeepaliveError string     `json:"lastKeepaliveError,omitempty"`
	NotificationsSent  uint64     `json:"notificationsSent"`
	LastNotificationAt *time.Time `json:"lastNotificationAt,omitempty"`
	LastError          string     `json:"lastError,omitempty"`
	LastErrorAt        *time.Time `json:"lastErrorAt,omitempty"`
}

// Store owns the snapshot file and serializes updates.
type Store struct {
	path    string
	started time.Time

	mu   sync.Mutex
	snap Snapshot
}

// New creates a store and writes the initial snapshot.
func New(path, version string) (*Store, error) {
	now := time.Now()
	s := &Store{
		path:    path,
		started: now,
		snap: Snapshot{
			Version:   version,
			StartedAt: now,
			UpdatedAt: now,
		},
	}
	if err := s.writeLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// Path returns the snapshot file path.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// Snapshot returns a copy of the current snapshot.
func (s *Store) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snap
}

// SetConnection updates the WhatsApp connection state.
func (s *Store) SetConnection(connected, paired bool, jid string) {
	s.update(func(snap *Snapshot) {
		snap.Connected = connected
		snap.Paired = paired
		if jid != "" {
			snap.JID = jid
		} else if !paired {
			snap.JID = ""
		}
	})
}

// SetKeepalive records the current keepalive failure count.
func (s *Store) SetKeepalive(failures int, lastError string) {
	s.update(func(snap *Snapshot) {
		snap.KeepaliveFailures = failures
		snap.LastKeepaliveError = lastError
	})
}

// NotificationSent increments the notification counter.
func (s *Store) NotificationSent() {
	now := time.Now()
	s.update(func(snap *Snapshot) {
		snap.NotificationsSent++
		snap.LastNotificationAt = &now
	})
}

// SetLastError records an operational error. An empty string clears it.
func (s *Store) SetLastError(message string) {
	now := time.Now()
	s.update(func(snap *Snapshot) {
		snap.LastError = message
		if message == "" {
			snap.LastErrorAt = nil
		} else {
			snap.LastErrorAt = &now
		}
	})
}

func (s *Store) update(fn func(*Snapshot)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.snap)
	now := time.Now()
	s.snap.UpdatedAt = now
	s.snap.UptimeSeconds = int64(now.Sub(s.started).Seconds())
	_ = s.writeLocked()
}

func (s *Store) writeLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create status directory: %w", err)
	}
	raw, err := json.MarshalIndent(s.snap, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	tmp, err := os.CreateTemp(dir, ".status-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

// Read loads a snapshot from disk.
func Read(path string) (Snapshot, error) {
	var snap Snapshot
	raw, err := os.ReadFile(path)
	if err != nil {
		return snap, err
	}
	if err := json.Unmarshal(raw, &snap); err != nil {
		return snap, fmt.Errorf("parse status snapshot: %w", err)
	}
	return snap, nil
}

// MaskJID hides the middle of a user JID while keeping the server recognizable.
func MaskJID(raw string) string {
	if raw == "" {
		return ""
	}
	user, server, found := strings.Cut(raw, "@")
	user, _, _ = strings.Cut(user, ":")
	user, _, _ = strings.Cut(user, ".")
	if len(user) > 4 {
		user = "…" + user[len(user)-4:]
	}
	if !found {
		return user
	}
	return user + "@" + server
}
