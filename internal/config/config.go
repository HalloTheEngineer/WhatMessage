package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Notifications controls what gets shown and how.
type Notifications struct {
	ShowGroups        bool   `json:"showGroups"`
	IgnoreMuted       bool   `json:"ignoreMuted"`
	MaxAgeMinutes     int    `json:"maxAgeMinutes"`
	MaxBodyChars      int    `json:"maxBodyChars"`
	QuotePreviewChars int    `json:"quotePreviewChars"`
	Avatars           bool   `json:"avatars"`
	InlineReply       bool   `json:"inlineReply"`
	ClickToOpen       bool   `json:"clickToOpen"`
	Urgency           string `json:"urgency"`
}

// UI controls the optional native desktop client and local message storage.
type UI struct {
	Enabled        bool   `json:"enabled"`
	MarkReadOnOpen bool   `json:"markReadOnOpen"`
	Command        string `json:"command"`
}

// Config is the on-disk configuration.
type Config struct {
	UI                        UI            `json:"ui"`
	Notifications             Notifications `json:"notifications"`
	PairingPhone              string        `json:"pairingPhone"`
	IgnoreJIDs                []string      `json:"ignoreJids"`
	OpenCommand               string        `json:"openCommand"`
	LogLevel                  string        `json:"logLevel"`
	StartupSyncTimeoutSeconds int           `json:"startupSyncTimeoutSeconds"`
	KeepaliveReconnectSeconds int           `json:"keepaliveReconnectSeconds"`

	ignoreSet map[string]struct{}
}

// Paths are the XDG locations used by WhatMessage.
type Paths struct {
	ConfigFile string
	DataDir    string
	DBFile     string
	CacheDir   string
	AvatarDir  string
	IconFile   string
	StatusFile string
	MessagesDB string
	RuntimeDir string
}

// Defaults returns a config with every option set to its default value.
func Defaults() Config {
	return Config{
		UI: UI{Enabled: false, MarkReadOnOpen: false, Command: ""},
		Notifications: Notifications{
			ShowGroups:        true,
			IgnoreMuted:       true,
			MaxAgeMinutes:     5,
			MaxBodyChars:      300,
			QuotePreviewChars: 0,
			Avatars:           true,
			InlineReply:       true,
			ClickToOpen:       true,
			Urgency:           "normal",
		},
		IgnoreJIDs:                []string{},
		OpenCommand:               "auto",
		LogLevel:                  "info",
		StartupSyncTimeoutSeconds: 3,
		KeepaliveReconnectSeconds: 90,
		ignoreSet:                 map[string]struct{}{},
	}
}

// ResolvePaths computes the XDG paths without touching the filesystem.
func ResolvePaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home directory: %w", err)
	}

	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	cacheHome := os.Getenv("XDG_CACHE_HOME")
	if cacheHome == "" {
		cacheHome = filepath.Join(home, ".cache")
	}

	dataDir := filepath.Join(dataHome, "whatmessage")
	cacheDir := filepath.Join(cacheHome, "whatmessage")
	configFile := filepath.Join(configHome, "whatmessage", "config.json")
	if override := os.Getenv("WHATMESSAGE_CONFIG"); override != "" {
		configFile = override
	}

	return Paths{
		ConfigFile: configFile,
		DataDir:    dataDir,
		DBFile:     filepath.Join(dataDir, "store.db"),
		CacheDir:   cacheDir,
		AvatarDir:  filepath.Join(cacheDir, "avatars"),
		IconFile:   filepath.Join(cacheDir, "whatsapp.png"),
		StatusFile: filepath.Join(cacheDir, "status.json"),
		MessagesDB: filepath.Join(dataDir, "messages.db"),
		RuntimeDir: runtimeDir(),
	}, nil
}

func runtimeDir() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "whatmessage")
	}
	return filepath.Join(os.TempDir(), "whatmessage-"+fmt.Sprint(os.Getuid()))
}

// ControlSocket returns the daemon control API socket path.
func (p Paths) ControlSocket() string { return filepath.Join(p.RuntimeDir, "control.sock") }

// UISocket returns the single-instance UI socket path.
func (p Paths) UISocket() string { return filepath.Join(p.RuntimeDir, "ui.sock") }

// Ensure creates the directories needed at runtime.
func (p Paths) Ensure() error {
	dirs := []string{
		filepath.Dir(p.ConfigFile),
		p.DataDir,
		p.CacheDir,
		p.AvatarDir,
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
		_ = os.Chmod(dir, 0o700)
	}
	return nil
}

// Load reads the config file, applying defaults and environment overrides.
// A default config file is written if none exists yet.
func Load() (Config, Paths, error) {
	paths, err := ResolvePaths()
	if err != nil {
		return Config{}, Paths{}, err
	}
	if err := paths.Ensure(); err != nil {
		return Config{}, Paths{}, err
	}

	cfg := Defaults()
	raw, err := os.ReadFile(paths.ConfigFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := writeDefault(paths.ConfigFile, cfg); err != nil {
			return Config{}, Paths{}, err
		}
	case err != nil:
		return Config{}, Paths{}, fmt.Errorf("read config: %w", err)
	default:
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return Config{}, Paths{}, fmt.Errorf("parse %s: %w", paths.ConfigFile, err)
		}
	}

	_ = os.Chmod(paths.ConfigFile, 0o600)

	if phone := strings.TrimSpace(os.Getenv("WHATSAPP_PHONE")); phone != "" {
		cfg.PairingPhone = phone
	}
	if level := strings.TrimSpace(os.Getenv("LOG_LEVEL")); level != "" {
		cfg.LogLevel = level
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return Config{}, Paths{}, err
	}
	return cfg, paths, nil
}

func writeDefault(path string, cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("write default config: %w", err)
	}
	return nil
}

func (c *Config) normalize() {
	c.PairingPhone = strings.TrimSpace(c.PairingPhone)
	c.OpenCommand = strings.TrimSpace(c.OpenCommand)
	c.LogLevel = strings.ToLower(strings.TrimSpace(c.LogLevel))
	c.Notifications.Urgency = strings.ToLower(strings.TrimSpace(c.Notifications.Urgency))
	if c.OpenCommand == "" {
		c.OpenCommand = "auto"
	}
	if c.LogLevel == "" {
		c.LogLevel = "info"
	}
	c.ignoreSet = make(map[string]struct{}, len(c.IgnoreJIDs))
	for _, jid := range c.IgnoreJIDs {
		jid = strings.ToLower(strings.TrimSpace(jid))
		if jid != "" {
			c.ignoreSet[jid] = struct{}{}
		}
	}
}

// Validate clamps or rejects invalid settings.
func (c *Config) Validate() error {
	switch c.Notifications.Urgency {
	case "low", "normal", "critical":
	default:
		return fmt.Errorf("notifications.urgency must be low, normal or critical (got %q)", c.Notifications.Urgency)
	}
	if c.Notifications.MaxBodyChars < 20 {
		c.Notifications.MaxBodyChars = 20
	}
	if c.Notifications.MaxBodyChars > 4000 {
		c.Notifications.MaxBodyChars = 4000
	}
	if c.Notifications.QuotePreviewChars < 0 {
		c.Notifications.QuotePreviewChars = 0
	}
	if c.Notifications.QuotePreviewChars > 120 {
		c.Notifications.QuotePreviewChars = 120
	}
	if c.Notifications.MaxAgeMinutes < 0 {
		c.Notifications.MaxAgeMinutes = 0
	}
	if c.StartupSyncTimeoutSeconds < 0 {
		c.StartupSyncTimeoutSeconds = 0
	}
	if c.StartupSyncTimeoutSeconds > 60 {
		c.StartupSyncTimeoutSeconds = 60
	}
	if c.KeepaliveReconnectSeconds == 0 {
		c.KeepaliveReconnectSeconds = 90
	}
	if c.KeepaliveReconnectSeconds < 30 {
		c.KeepaliveReconnectSeconds = 30
	}
	if c.KeepaliveReconnectSeconds > 600 {
		c.KeepaliveReconnectSeconds = 600
	}
	if c.PairingPhone != "" && strings.HasPrefix(c.PairingPhone, "0") {
		return errors.New("pairingPhone must be in international format, without a leading 0")
	}
	return nil
}

// IsIgnored matches either the full JID or the bare user/group ID.
func (c *Config) IsIgnored(fullJID, user string) bool {
	if len(c.ignoreSet) == 0 {
		return false
	}
	if _, ok := c.ignoreSet[strings.ToLower(fullJID)]; ok {
		return true
	}
	if user != "" {
		if _, ok := c.ignoreSet[strings.ToLower(user)]; ok {
			return true
		}
	}
	return false
}

// UrgencyByte maps the configured urgency to the D-Bus byte value.
func (c *Config) UrgencyByte() byte {
	switch c.Notifications.Urgency {
	case "low":
		return 0
	case "critical":
		return 2
	default:
		return 1
	}
}
