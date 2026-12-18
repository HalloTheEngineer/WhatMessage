package store

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"github.com/HalloTheEngineer/WhatMessage/internal/model"
)

func TestMigrationAddsPayloadToExistingDatabase(t *testing.T) {
	path := t.TempDir() + "/messages.db"
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := migrations.ReadFile("migrations/0001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(initial)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO schema_migrations (version, applied_at) VALUES (1, ?)", time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	defer s.Close()
	msg := model.Message{ChatJID: "1@s.whatsapp.net", ID: "m1", Timestamp: time.Now(), Body: "hello", Payload: []byte{4, 5, 6}}
	if _, err := s.UpsertMessage(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetMessage(context.Background(), msg.ChatJID, msg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Payload) != string(msg.Payload) {
		t.Fatalf("payload = %v", got.Payload)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("database mode = %o", info.Mode().Perm())
	}
}
