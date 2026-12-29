package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	app "notification-service/internal/notification/application"
)

// PacedDeliveries only applies to real senders. All replicas share two rows.
type PacedDeliveries struct {
	*Acceptance
	PushInterval, EmailInterval time.Duration
}

func (p PacedDeliveries) CanConsume(ctx context.Context) bool {
	if !p.Acceptance.CanConsume(ctx) {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, p.pool.timeout)
	defer cancel()
	var ready bool
	err := p.pool.pool.QueryRow(ctx, `SELECT count(*)=2 FROM notification.provider_limits`).Scan(&ready)
	return err == nil && ready
}

func (p PacedDeliveries) Next(ctx context.Context, e app.Event, lease time.Duration) (*app.Attempt, error) {
	return p.next(ctx, e, lease, p.PushInterval, p.EmailInterval, false)
}

// Serialize admission, never network I/O. Space queued wakeups apart and
// recheck the actual minimum interval after a delayed publish or a restart.
func deferIfLimited(ctx context.Context, tx pgx.Tx, x app.Attempt, interval time.Duration, reserved bool) (bool, error) {
	var allowed, slot, now time.Time
	err := tx.QueryRow(ctx, `SELECT next_allowed,next_slot,clock_timestamp()
 FROM notification.provider_limits WHERE channel=$1 FOR UPDATE`, x.Channel).Scan(&allowed, &slot, &now)
	if err != nil {
		return false, err
	}
	// Fresh work must not jump ahead of channels with reserved wakeups.
	if !now.Before(allowed) && (reserved || !now.Before(slot)) {
		_, err = tx.Exec(ctx, `UPDATE notification.provider_limits SET next_allowed=clock_timestamp()+$2::bigint*interval '1 microsecond'
 WHERE channel=$1`, x.Channel, interval.Microseconds())
		return false, err
	}
	if reserved || allowed.After(slot) {
		slot = allowed
	}
	if _, err = tx.Exec(ctx, `UPDATE notification.provider_limits SET next_slot=greatest(next_slot,$2) WHERE channel=$1`, x.Channel, slot.Add(interval)); err != nil {
		return false, err
	}
	// Move just this channel to a scoped event without starting an attempt.
	_, err = tx.Exec(ctx, `WITH deferred AS (
 INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,available_at,recovery_count,recovered_at)
 SELECT gen_random_uuid(),$1,$2,$3,e.recovery_count,e.recovered_at FROM notification.outbox_events e
 JOIN notification.deliveries d ON d.current_event_id=e.event_id WHERE d.id=$2 RETURNING event_id,available_at)
 UPDATE notification.deliveries SET current_event_id=deferred.event_id,
 status='retry_wait',next_attempt_at=deferred.available_at,updated_at=now()
 FROM deferred WHERE id=$2`, x.Notification, x.ID, slot)
	return true, err
}
