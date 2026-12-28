package application

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
)

// Bind the authenticated owner and filter without carrying the user ID in the URL.
func (s Inbox) sign(data []byte, owner string, unread bool) []byte {
	mac := hmac.New(sha256.New, s.CursorKey)
	mac.Write([]byte("inbox-v1\x00" + owner + "\x00"))
	if unread {
		mac.Write([]byte{1})
	} else {
		mac.Write([]byte{0})
	}
	mac.Write(data)
	return mac.Sum(nil)
}

func (s Inbox) encode(pos Position, owner string, unread bool) (string, error) {
	payload, err := json.Marshal(pos)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(append(payload, s.sign(payload, owner, unread)...)), nil
}

func (s Inbox) decode(token, owner string, unread bool) (Position, error) {
	if len(token) > 512 {
		return Position{}, ErrInboxInput
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) <= sha256.Size || base64.RawURLEncoding.EncodeToString(raw) != token {
		return Position{}, ErrInboxInput
	}
	n := len(raw) - sha256.Size
	var pos Position
	if !hmac.Equal(s.sign(raw[:n], owner, unread), raw[n:]) || json.Unmarshal(raw[:n], &pos) != nil ||
		!uuid.MatchString(pos.ID) || pos.Cutoff.IsZero() || pos.CreatedAt.IsZero() || pos.CreatedAt.After(pos.Cutoff) {
		return Position{}, ErrInboxInput
	}
	return pos, nil
}
