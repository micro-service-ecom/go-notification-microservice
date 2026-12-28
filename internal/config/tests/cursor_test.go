package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"notification-service/internal/config"
	"notification-service/internal/devtools/devkeys"
	"notification-service/internal/testkit"
)

func TestCursorKeyConfiguration(t *testing.T) {
	testkit.Clean()
	dir := t.TempDir()
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("NOTIFICATION_STORAGE_BYTES", "1234")
	t.Setenv("INBOX_CURSOR_KEY_FILE", filepath.Join(dir, "inbox.key"))
	cfg, err := config.LoadAcceptance(false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.LoadCursorKey(); err == nil {
		t.Fatal("accepted missing key")
	}
	if err := devkeys.Cursor(dir); err != nil {
		t.Fatal(err)
	}
	if devkeys.Cursor(dir) == nil {
		t.Fatal("overwrote key")
	}
	if key, err := cfg.LoadCursorKey(); err != nil || len(key) != 32 {
		t.Fatal("invalid generated key")
	}
	if err := os.WriteFile(cfg.CursorKeyFile, []byte("short"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := cfg.LoadCursorKey(); err == nil {
		t.Fatal("accepted short key")
	}
}
