// Package assets holds files embedded in the WhatMessage binary.
package assets

import (
	"bytes"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed whatsapp.png
var whatsappPNG []byte

// EnsureIcon writes the bundled fallback icon to path if it is missing or stale.
func EnsureIcon(path string) error {
	if existing, err := os.ReadFile(path); err == nil && bytes.Equal(existing, whatsappPNG) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create icon directory: %w", err)
	}
	if err := os.WriteFile(path, whatsappPNG, 0o600); err != nil {
		return fmt.Errorf("write icon: %w", err)
	}
	return nil
}
