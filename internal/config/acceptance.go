package config

import (
	"errors"
	"os"
	"strconv"
)

type Acceptance struct {
	Database      Database // PostgreSQL pool settings
	KeyFile       string   // Mailbox encryption key ring
	CursorKeyFile string   // Inbox cursor signing key
	Budget        int64    // Storage ceiling in bytes
}

func LoadAcceptance(development bool) (Acceptance, error) {
	if err := loadEnv(); err != nil {
		return Acceptance{}, err
	}
	return acceptanceSettings(development)
}
func acceptanceSettings(development bool) (Acceptance, error) {
	db, err := databaseSettings()
	if err != nil {
		return Acceptance{}, err
	}
	raw := os.Getenv("NOTIFICATION_STORAGE_BYTES")
	if raw == "" && development {
		raw = "1073741824"
	}
	budget, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || budget <= 0 {
		return Acceptance{}, errors.New("set a positive NOTIFICATION_STORAGE_BYTES")
	}
	path := "/etc/pmf/mailbox.json"
	cursor := "/etc/pmf/inbox.key"
	if development {
		path = ".devkeys/mailbox.json"
		cursor = ".devkeys/inbox.key"
	}
	return Acceptance{Database: db, KeyFile: setting("MAILBOX_KEYS_FILE", path), CursorKeyFile: setting("INBOX_CURSOR_KEY_FILE", cursor), Budget: budget}, nil
}

func (a Acceptance) LoadCursorKey() ([]byte, error) {
	key, err := os.ReadFile(a.CursorKeyFile)
	if err != nil || len(key) != 32 {
		return nil, errors.New("INBOX_CURSOR_KEY_FILE must contain 32 raw bytes")
	}
	return key, nil
}
