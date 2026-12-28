package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"notification-service/internal/notification/application"
)

func (p *Pool) ListInbox(ctx context.Context, owner string, unread bool, after application.Position, limit int) ([]application.InboxItem, time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	cutoff := after.Cutoff
	if cutoff.IsZero() {
		// An empty first page also needs the database timestamp.
		if err := p.pool.QueryRow(ctx, "SELECT statement_timestamp()").Scan(&cutoff); err != nil {
			return nil, time.Time{}, err
		}
	}
	query := `SELECT id::text AS item_id,type,subject,body,metadata,created_at,read_at
 FROM notification.notifications WHERE recipient_id=$1 AND created_at<=$2`
	args := []any{owner, cutoff, limit}
	if unread {
		query += " AND read_at IS NULL"
	}
	if after.ID != "" {
		query += " AND (created_at,id)<($4,$5::uuid)"
		args = append(args, after.CreatedAt, after.ID)
	}
	rows, err := p.pool.Query(ctx, query+" ORDER BY created_at DESC,id DESC LIMIT $3", args...)
	if err != nil {
		return nil, time.Time{}, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (application.InboxItem, error) {
		var item application.InboxItem
		err := row.Scan(&item.ID, &item.Type, &item.Subject, &item.Body, &item.Metadata, &item.CreatedAt, &item.ReadAt)
		item.CreatedAt = item.CreatedAt.UTC()
		if item.ReadAt != nil {
			utc := item.ReadAt.UTC()
			item.ReadAt = &utc
		}
		return item, err
	})
	return items, cutoff.UTC(), err
}

func (p *Pool) UnreadCount(ctx context.Context, owner string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var count int64
	err := p.pool.QueryRow(ctx, `SELECT count(*) FROM notification.notifications WHERE recipient_id=$1 AND read_at IS NULL`, owner).Scan(&count)
	return count, err
}

func (p *Pool) MarkRead(ctx context.Context, owner, id string) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var read time.Time
	err := p.pool.QueryRow(ctx, `UPDATE notification.notifications SET read_at=statement_timestamp()
 WHERE recipient_id=$1 AND id=$2 AND read_at IS NULL RETURNING read_at`, owner, id).Scan(&read)
	if errors.Is(err, pgx.ErrNoRows) {
		// Use a fresh snapshot to see a concurrent reader's winning timestamp.
		err = p.pool.QueryRow(ctx, `SELECT read_at FROM notification.notifications
 WHERE recipient_id=$1 AND id=$2 AND read_at IS NOT NULL`, owner, id).Scan(&read)
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, application.ErrItemMissing
		}
	}
	return read.UTC(), err
}

func (p *Pool) MarkAllRead(ctx context.Context, owner string, cutoff time.Time) (int64, error) {
	var count int64
	err := p.WithTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var future bool
		if err := tx.QueryRow(ctx, "SELECT $1::timestamptz > statement_timestamp()", cutoff).Scan(&future); err != nil {
			return err
		}
		if future {
			return application.ErrInboxInput
		}
		result, err := tx.Exec(ctx, `UPDATE notification.notifications SET read_at=statement_timestamp()
  WHERE recipient_id=$1 AND read_at IS NULL AND created_at<=$2`, owner, cutoff)
		count = result.RowsAffected()
		return err
	})
	return count, err
}
