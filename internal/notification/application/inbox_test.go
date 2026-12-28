package application

import (
	"context"
	"crypto/rand"
	"errors"
	"notification-service/internal/notification/domain"
	"testing"
	"time"
)

type pageStore struct {
	InboxStore
	seen Position
}

func (s *pageStore) ListInbox(_ context.Context, owner string, unread bool, after Position, limit int) ([]InboxItem, time.Time, error) {
	s.seen = after
	if owner != "001" || !unread || limit != 2 {
		return nil, time.Time{}, errors.New("unexpected request")
	}
	if after.ID != "" {
		return nil, after.Cutoff, nil
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	return []InboxItem{{ID: "6c173703-10bf-47ed-87f1-334ecbaf31bd", CreatedAt: now, Type: "okr.assigned", Metadata: map[string]string{"objective_id": "1", "other": "secret"}}, {}}, now, nil
}

func TestCursorReplicaAndBinding(t *testing.T) {
	db := &pageStore{}
	key := make([]byte, 32)
	rand.Read(key)
	first, err := (Inbox{Store: db, CursorKey: key}).List(t.Context(), "001", true, "", 1)
	if err != nil || len(first.Items) != 1 || first.Next == nil || len(first.Items[0].Metadata) != 1 || first.Items[0].Metadata["objective_id"] != "1" {
		t.Fatal(first, err)
	}
	second := Inbox{Store: db, CursorKey: append([]byte{}, key...)}
	token := *first.Next
	broken := []byte(token)
	broken[5] ^= 1
	last, err := second.List(t.Context(), "001", true, token, 1)
	if err != nil || last.Next != nil || last.Items == nil || !last.Cutoff.Equal(first.Cutoff) || db.seen.ID != first.Items[0].ID {
		t.Fatal(last, err)
	}
	for name, tc := range map[string]struct {
		owner, token string
		unread       bool
	}{
		"foreign": {"1", token, true}, "wrong filter": {"001", token, false}, "tampered": {"001", string(broken), true}, "invalid": {"001", "!", true},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := second.List(t.Context(), tc.owner, tc.unread, tc.token, 1); !errors.Is(err, ErrInboxInput) {
				t.Fatal(err)
			}
		})
	}
	second.CursorKey[0] ^= 1
	if _, err := second.List(t.Context(), "001", true, token, 1); !errors.Is(err, ErrInboxInput) {
		t.Fatal("wrong key accepted")
	}
}

func TestLegacyMetadataReplay(t *testing.T) {
	n := domain.Notification{RecipientID: "001", Type: "old", Subject: "title", Body: "body", Channels: []string{}, Metadata: map[string]string{"internal": "old"}}
	digest, err := fingerprint(n, 1)
	if err != nil {
		t.Fatal(err)
	}
	store := &singleReceipt{stored: Receipt{ID: "original", Fingerprint: digest, Version: 1}}
	service := Acceptor{Store: store}
	request := Request{Source: "okr", Key: "old", Notification: n}
	if id, err := service.Accept(t.Context(), request); err != nil || id != "original" {
		t.Fatal(id, err)
	}
	request.Notification.Body = "changed"
	if _, err := service.Accept(t.Context(), request); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	store.stored = Receipt{}
	var fields domain.Fields
	if _, err := service.Accept(t.Context(), request); !errors.As(err, &fields) || fields["metadata"] == "" || store.stored.ID != "" {
		t.Fatal("reserved invalid request", err)
	}
}
