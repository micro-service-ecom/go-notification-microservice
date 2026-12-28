package config

import (
	"errors"
	"os"
	"strconv"
)

type Acceptance struct {
	Database      Database
	KeyFile       string
	CursorKeyFile string
	Budget        int64
}

func LoadAcceptance(development bool) (Acceptance, error) {
	db, err := LoadDatabase()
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
