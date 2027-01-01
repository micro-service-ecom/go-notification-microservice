package postgres

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	obs "notification-service/internal/observability"
)

func (a *Acceptance) ClaimInterrupted(ctx context.Context, e app.Event, lease time.Duration) (*app.Attempt, error) {
	return a.next(ctx, e, lease, 0, 0, true)
}

// Expired sends still need settlement during a queue backlog. Never republish merely
// because the queue is slow or the broker could not be inspected.
func (a *Acceptance) Candidates(ctx context.Context, p domain.Recovery, quiet bool) ([]app.Event, error) {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	rows, err := a.pool.pool.Query(ctx, `WITH candidates AS (
 SELECT current_event_id AS id,lease_until AS due FROM notification.deliveries
 WHERE status='in_progress' AND lease_until<=now()
 UNION ALL
 SELECT event_id,published_at FROM notification.outbox_events e
 WHERE $1 AND status='published' AND resolved_at IS NULL
 AND published_at<=now()-$2::bigint*interval '1 microsecond'
 AND NOT EXISTS(SELECT FROM notification.deliveries d WHERE d.current_event_id=e.event_id
  AND (d.status='in_progress' OR d.next_attempt_at>now() OR d.updated_at>now()-$2::bigint*interval '1 microsecond'))
 )
 SELECT e.version,e.event_id::text,e.notification_id::text,e.delivery_id::text
 FROM candidates c JOIN notification.outbox_events e ON e.event_id=c.id
 WHERE e.resolved_at IS NULL ORDER BY due,c.id LIMIT $3 FOR UPDATE OF e SKIP LOCKED`, quiet, p.Idle.Microseconds(), p.Batch)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (app.Event, error) {
		var e app.Event
		err := row.Scan(&e.Version, &e.ID, &e.Notification, &e.Delivery)
		return e, err
	})
}

// Lock the same event as the consumer, then recheck all of its current channels.
// A replacement has a new ID so an old dead letter cannot spend another recovery.
func (a *Acceptance) Recover(ctx context.Context, e app.Event, p domain.Recovery, dead bool) error {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	var count, changed, expired int
	err := pgx.BeginFunc(ctx, a.pool.pool, func(tx pgx.Tx) error {
		var resolved, eligible bool
		var due time.Time
		err := tx.QueryRow(ctx, `SELECT resolved_at IS NOT NULL,recovery_count,
 status='published' AND ($5 OR published_at<=now()-$6::bigint*interval '1 microsecond'),
 greatest(now(),available_at,recovered_at+$7::bigint*interval '1 microsecond')
 FROM notification.outbox_events WHERE event_id=$1 AND version=$2 AND notification_id=$3
 AND delivery_id IS NOT DISTINCT FROM $4::uuid FOR UPDATE`, e.ID, e.Version, e.Notification, e.Delivery, dead, p.Idle.Microseconds(), p.Cooldown.Microseconds()).Scan(&resolved, &count, &eligible, &due)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.ErrInvalidJob
		}
		if err != nil || resolved || !eligible {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT d.id::text,d.channel,r.accepted_at,first_attempt.started_at,d.replay_limit IS NOT NULL,
 d.status='in_progress' OR coalesce(d.next_attempt_at>now(),false)
 OR (NOT $2 AND d.updated_at>now()-$3::bigint*interval '1 microsecond') AS busy
 FROM notification.deliveries d JOIN notification.receipts r ON r.notification_id=d.notification_id
 LEFT JOIN notification.delivery_attempts first_attempt ON first_attempt.delivery_id=d.id AND first_attempt.attempt_no=1
 WHERE d.current_event_id=$1 AND d.status IN ('pending','retry_wait','in_progress')
 ORDER BY d.id FOR UPDATE OF d`, e.ID, dead, p.Idle.Microseconds())
		if err != nil {
			return err
		}
		type channel struct {
			ID, Channel  string
			Accepted     time.Time
			First        *time.Time
			Manual, Busy bool
		}
		work, err := pgx.CollectRows(rows, pgx.RowToStructByPos[channel])
		if err != nil {
			return err
		}
		for _, d := range work {
			if d.Busy {
				return nil
			}
		}
		for _, d := range work {
			var first time.Time
			if d.First != nil {
				first = *d.First
			}
			end := a.Replay.Deadline(d.Channel, d.Accepted, first)
			reason := ""
			if (d.First != nil || d.Manual) && !end.IsZero() && !due.Before(end) {
				reason = "replay_expired"
				expired++
			} else if count >= p.Limit {
				reason = "recovery_exhausted"
			}
			if reason != "" {
				_, err = tx.Exec(ctx, `UPDATE notification.deliveries SET status='held',next_attempt_at=NULL,
 last_error_code=$2,updated_at=now() WHERE id=$1`, d.ID, reason)
			} else {
				_, err = tx.Exec(ctx, `WITH replacement AS (
 INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,available_at,recovery_count,recovered_at)
 VALUES(gen_random_uuid(),$1,$2,$3,$4,$3) RETURNING event_id)
 UPDATE notification.deliveries SET current_event_id=replacement.event_id,status='retry_wait',
 next_attempt_at=$3,updated_at=now() FROM replacement WHERE id=$2`, e.Notification, d.ID, due, count+1)
			}
			if err != nil {
				return err
			}
			changed++
		}
		_, err = tx.Exec(ctx, `UPDATE notification.outbox_events SET resolved_at=now() WHERE event_id=$1`, e.ID)
		return err
	})
	if err == nil && changed > 0 {
		if expired > 0 {
			obs.Add(ctx, "recoveries", int64(expired), obs.Outcome("expired"))
			slog.WarnContext(ctx, "recovery expired", "event", e.ID, "channels", expired)
		}
		if expired == changed {
			return nil
		}
		if count >= p.Limit {
			obs.Add(ctx, "recoveries", int64(changed-expired), obs.Outcome("exhausted"))
			slog.ErrorContext(ctx, "recovery exhausted", "event", e.ID)
		} else {
			obs.Add(ctx, "recoveries", int64(changed-expired), obs.Outcome("scheduled"))
			slog.InfoContext(ctx, "recovery scheduled", "event", e.ID, "attempt", count+1, "dead_letter", dead)
		}
	}
	return err
}
