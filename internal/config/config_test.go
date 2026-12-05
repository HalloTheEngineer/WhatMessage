package config

import "testing"

func TestDefaultsValidate(t *testing.T) {
	cfg := Defaults()
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config should validate: %v", err)
	}
	if cfg.Notifications.MaxBodyChars != 300 {
		t.Fatalf("unexpected default max body: %d", cfg.Notifications.MaxBodyChars)
	}
	if cfg.KeepaliveReconnectSeconds != 90 {
		t.Fatalf("unexpected default keepalive threshold: %d", cfg.KeepaliveReconnectSeconds)
	}
	if cfg.Notifications.QuotePreviewChars != 0 {
		t.Fatalf("unexpected default quote preview length: %d", cfg.Notifications.QuotePreviewChars)
	}
	if cfg.UrgencyByte() != 1 {
		t.Fatalf("unexpected default urgency byte: %d", cfg.UrgencyByte())
	}
}

func TestIsIgnored(t *testing.T) {
	cfg := Defaults()
	cfg.IgnoreJIDs = []string{"12345", "abc@g.us"}
	cfg.normalize()
	if !cfg.IsIgnored("12345@s.whatsapp.net", "12345") {
		t.Fatal("bare user should match")
	}
	if !cfg.IsIgnored("abc@g.us", "abc") {
		t.Fatal("full group JID should match")
	}
	if cfg.IsIgnored("999@s.whatsapp.net", "999") {
		t.Fatal("unexpected match")
	}
}

func TestInvalidUrgency(t *testing.T) {
	cfg := Defaults()
	cfg.Notifications.Urgency = "loud"
	cfg.normalize()
	if err := cfg.Validate(); err == nil {
		t.Fatal("invalid urgency should fail validation")
	}
}
