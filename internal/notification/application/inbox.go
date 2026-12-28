package application

import (
	"context"
	"errors"
	"time"

	"notification-service/internal/notification/domain"
)

var (
	ErrInboxInput  = errors.New("invalid inbox request")
	ErrItemMissing = errors.New("notification not found")
)

type InboxItem struct {
	ID        string            `json:"id"`
	Type      string            `json:"type"`
	Subject   string            `json:"subject"`
	Body      string            `json:"body"`
	Metadata  map[string]string `json:"metadata"`
	CreatedAt time.Time         `json:"created_at"`
	ReadAt    *time.Time        `json:"read_at"`
}

type Page struct {
	Items  []InboxItem `json:"items"`
	Next   *string     `json:"next_cursor"`
	Cutoff time.Time   `json:"cutoff"`
}

type Position struct {
	Cutoff    time.Time
	CreatedAt time.Time
	ID        string
}

type InboxStore interface {
	ListInbox(ctx context.Context, owner string, unread bool, after Position, limit int) ([]InboxItem, time.Time, error)
	UnreadCount(ctx context.Context, owner string) (int64, error)
	MarkRead(ctx context.Context, owner, id string) (time.Time, error)
	MarkAllRead(ctx context.Context, owner string, cutoff time.Time) (int64, error)
}

type Inbox struct {
	Store     InboxStore
	CursorKey []byte
}

func (s Inbox) List(ctx context.Context, owner string, unread bool, cursor string, limit int) (Page, error) {
	if limit < 1 || limit > 100 || owner == "" {
		return Page{}, ErrInboxInput
	}
	if len(s.CursorKey) != 32 || s.Store == nil {
		return Page{}, ErrUnavailable
	}
	var after Position
	if cursor != "" {
		var err error
		after, err = s.decode(cursor, owner, unread)
		if err != nil {
			return Page{}, err
		}
	}
	rows, cutoff, err := s.Store.ListInbox(ctx, owner, unread, after, limit+1)
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: rows, Cutoff: cutoff.UTC()}
	if rows == nil {
		page.Items = []InboxItem{}
	}
	if len(rows) > limit {
		page.Items = rows[:limit]
		last := rows[limit-1]
		token, err := s.encode(Position{page.Cutoff, last.CreatedAt.UTC(), last.ID}, owner, unread)
		if err != nil {
			return Page{}, err
		}
		page.Next = &token
	}
	for i := range page.Items {
		item := &page.Items[i]
		item.Metadata = domain.VisibleMetadata(item.Type, item.Metadata)
	}
	return page, nil
}

func (s Inbox) Count(ctx context.Context, owner string) (int64, error) {
	if s.Store == nil || owner == "" {
		return 0, ErrUnavailable
	}
	return s.Store.UnreadCount(ctx, owner)
}

func (s Inbox) Read(ctx context.Context, owner, id string) (time.Time, error) {
	if !uuid.MatchString(id) {
		return time.Time{}, ErrInboxInput
	}
	if s.Store == nil || owner == "" {
		return time.Time{}, ErrUnavailable
	}
	return s.Store.MarkRead(ctx, owner, id)
}

func (s Inbox) ReadAll(ctx context.Context, owner string, cutoff time.Time) (int64, error) {
	if cutoff.IsZero() || cutoff.Nanosecond()%1000 != 0 {
		return 0, ErrInboxInput
	}
	if s.Store == nil || owner == "" {
		return 0, ErrUnavailable
	}
	return s.Store.MarkAllRead(ctx, owner, cutoff)
}
