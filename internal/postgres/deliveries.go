package postgres

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	obs "notification-service/internal/observability"
)

func (a *Acceptance) Quarantine(ctx context.Context, key, reason string) error {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	fault.Point("quarantine")
	tag, err := a.pool.pool.Exec(ctx, `INSERT INTO notification.quarantine(dedup_key,reason,evidence)
VALUES ($1,$2,jsonb_build_object('sha256',$1::text)) ON CONFLICT DO NOTHING`, key, reason)
	if err == nil && tag.RowsAffected() == 1 {
		obs.Add(ctx, "recoveries", 1, obs.Outcome("quarantined"))
	}
	return err
}

// ResolveIfComplete fences against a concurrent resolution but never takes
// another channel lease. ErrBusy leaves this message for broker redelivery.
func (a *Acceptance) ResolveIfComplete(ctx context.Context, e app.Event) error {
	return a.pool.WithTx(ctx, func(ctx context.Context, tx pgx.Tx) error {
		var resolved bool
		err := tx.QueryRow(ctx, `SELECT resolved_at IS NOT NULL FROM notification.outbox_events
 WHERE event_id=$1 AND version=$2 AND notification_id=$3 AND delivery_id IS NOT DISTINCT FROM $4::uuid FOR UPDATE`, e.ID, e.Version, e.Notification, e.Delivery).Scan(&resolved)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.ErrInvalidJob
		}
		if err != nil || resolved {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE notification.outbox_events SET resolved_at=now()
 WHERE event_id=$1 AND NOT EXISTS (SELECT FROM notification.deliveries
 WHERE current_event_id=$1 AND status IN ('pending','retry_wait','in_progress'))`, e.ID)
		if err == nil && tag.RowsAffected() == 0 {
			return app.ErrBusy
		}
		return err
	})
}

// Next serializes decisions for a job. No database lock spans a provider call.
func (a *Acceptance) Next(ctx context.Context, e app.Event, lease time.Duration) (*app.Attempt, error) {
	return a.next(ctx, e, lease, 0, 0, false)
}

func (a *Acceptance) next(ctx context.Context, e app.Event, lease, pushInterval, emailInterval time.Duration, interruptedOnly bool) (*app.Attempt, error) {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	var job *app.Attempt
	var deferred bool
	var deferredChannel, deferredStatus string
	err := pgx.BeginFunc(ctx, a.pool.pool, func(tx pgx.Tx) error {
		var resolved, reserved bool
		err := tx.QueryRow(ctx, `SELECT resolved_at IS NOT NULL, delivery_id IS NOT NULL AND origin_attempt_no IS NULL
 FROM notification.outbox_events
 WHERE event_id=$1 AND version=$2 AND notification_id=$3 AND delivery_id IS NOT DISTINCT FROM $4::uuid FOR UPDATE`, e.ID, e.Version, e.Notification, e.Delivery).Scan(&resolved, &reserved)
		if errors.Is(err, pgx.ErrNoRows) {
			return app.ErrInvalidJob
		}
		if err != nil || resolved {
			return err
		}
		var x app.Attempt
		var blocked bool
		var ciphertext []byte
		var accepted, now time.Time
		err = tx.QueryRow(ctx, `SELECT d.id::text,d.channel,d.provider_key::text,d.attempt_count,d.status='in_progress',
 coalesce(d.lease_until,d.next_attempt_at,'-infinity')>now(),
 n.recipient_id,n.subject,n.body,d.email_ciphertext,r.accepted_at,clock_timestamp(),coalesce(d.replay_limit,0),
 CASE WHEN d.attempt_count=0 THEN now() ELSE first_attempt.started_at END
 FROM notification.deliveries d JOIN notification.notifications n ON n.id=d.notification_id
 JOIN notification.receipts r ON r.notification_id=d.notification_id
 LEFT JOIN notification.delivery_attempts first_attempt ON first_attempt.delivery_id=d.id AND first_attempt.attempt_no=1
 WHERE d.current_event_id=$1 AND (NOT $2 OR (d.status='in_progress' AND d.lease_until<=now())) AND d.status IN ('pending','retry_wait','in_progress')
 ORDER BY d.channel DESC LIMIT 1 FOR UPDATE OF d`, e.ID, interruptedOnly).Scan(&x.ID, &x.Channel, &x.Key, &x.Number, &x.Interrupted, &blocked, &x.Recipient, &x.Subject, &x.Body, &ciphertext, &accepted, &now, &x.ReplayLimit, &x.FirstAttempt)
		if errors.Is(err, pgx.ErrNoRows) {
			if interruptedOnly {
				return nil
			}
			_, err = tx.Exec(ctx, `UPDATE notification.outbox_events SET resolved_at=now() WHERE event_id=$1`, e.ID)
			return err
		}
		if err != nil {
			return err
		}
		if blocked {
			return app.ErrBusy
		}
		x.Notification = e.Notification
		x.AcceptedAt = accepted
		deferredChannel = x.Channel
		deferredStatus = "deferred"
		x.Deadline = a.Replay.Deadline(x.Channel, accepted, x.FirstAttempt)
		if !x.Interrupted && (x.Number > 0 || x.ReplayLimit > 0) && !x.Deadline.IsZero() && !now.Before(x.Deadline) {
			deferred = true
			deferredStatus = "held"
			slog.WarnContext(ctx, "replay expired", "delivery", x.ID)
			_, err = tx.Exec(ctx, `UPDATE notification.deliveries SET status='held',last_error_code='replay_expired',next_attempt_at=NULL,updated_at=now() WHERE id=$1`, x.ID)
			return err
		}
		interval := pushInterval
		if x.Channel == "email" {
			interval = emailInterval
		}
		if !x.Interrupted && interval > 0 {
			deferred, err = deferIfLimited(ctx, tx, x, interval, reserved)
			if deferred || err != nil {
				return err
			}
		}
		// Recover expired claims by fencing the old owner and settling its existing attempt.
		err = tx.QueryRow(ctx, `UPDATE notification.deliveries SET status='in_progress',
 attempt_count=attempt_count+CASE WHEN status='in_progress' THEN 0 ELSE 1 END,
 next_attempt_at=NULL,lease_token=gen_random_uuid(),lease_until=now()+$2::bigint*interval '1 microsecond',
 updated_at=now() WHERE id=$1 RETURNING lease_token::text,attempt_count`, x.ID, lease.Microseconds()).Scan(&x.Token, &x.Number)
		if err != nil {
			return err
		}
		if !x.Interrupted {
			_, err = tx.Exec(ctx, `INSERT INTO notification.delivery_attempts(delivery_id,attempt_no,event_id) VALUES ($1,$2,$3)`, x.ID, x.Number, e.ID)
			if err != nil {
				return err
			}
			if x.Channel == "email" {
				x.Email, err = a.keys.Open(e.Notification, ciphertext)
				x.Unreadable = err != nil
			}
		}
		job = &x
		return nil
	})
	if err == nil && deferred {
		obs.Add(ctx, "channel_transitions", 1, obs.Label("channel", deferredChannel), obs.Outcome(deferredStatus))
		return nil, app.ErrDeferred
	}
	if err == nil && job != nil {
		outcome := "reserved"
		if job.Interrupted {
			outcome = "interrupted"
		}
		obs.Add(ctx, "delivery_claims", 1, obs.Label("channel", job.Channel), obs.Outcome(outcome))
	}
	return job, err
}

func (a *Acceptance) Complete(ctx context.Context, x app.Attempt, r domain.Result, status string, delay time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	err := pgx.BeginFunc(ctx, a.pool.pool, func(tx pgx.Tx) error {
		var event string
		err := tx.QueryRow(ctx, `SELECT current_event_id::text FROM notification.deliveries
WHERE id=$1 AND lease_token=$2 AND lease_until>clock_timestamp() AND attempt_count=$3 FOR UPDATE`, x.ID, x.Token, x.Number).Scan(&event)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE notification.delivery_attempts SET finished_at=clock_timestamp(),outcome=$3,
 provider_id=nullif($4,''),error_code=nullif($5,'') WHERE delivery_id=$1 AND attempt_no=$2 AND finished_at IS NULL`, x.ID, x.Number, string(r.Outcome), r.Reference, r.Code)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("missing active attempt")
		}
		var due *time.Time
		if r.RetryAfter > 0 {
			_, err = tx.Exec(ctx, `UPDATE notification.provider_limits
 SET next_allowed=greatest(next_allowed,clock_timestamp()+$2::bigint*interval '1 microsecond') WHERE channel=$1`, x.Channel, r.RetryAfter.Microseconds())
			if err != nil {
				return err
			}
		}
		if status == "retry_wait" && !x.Deadline.IsZero() {
			var expired bool
			if err := tx.QueryRow(ctx, `SELECT now()+$1::bigint*interval '1 microsecond'>=$2::timestamptz`, delay.Microseconds(), x.Deadline).Scan(&expired); err != nil {
				return err
			}
			if expired {
				status = "held"
				r.Code = "replay_expired"
				slog.WarnContext(ctx, "retry would exceed replay age", "delivery", x.ID)
			}
		}
		if status == "retry_wait" {
			err = tx.QueryRow(ctx, `INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,origin_attempt_no,available_at)
 VALUES(gen_random_uuid(),$1,$2,$3,now()+$4::bigint*interval '1 microsecond') RETURNING event_id::text,available_at`, x.Notification, x.ID, x.Number, delay.Microseconds()).Scan(&event, &due)
			if err != nil {
				return err
			}
		}
		tag, err = tx.Exec(ctx, `UPDATE notification.deliveries SET status=$3,current_event_id=$4,next_attempt_at=$5,
 lease_token=NULL,lease_until=NULL,provider_id=nullif($6,''),last_error_code=nullif($7,''),updated_at=now()
 WHERE id=$1 AND lease_token=$2 AND lease_until>clock_timestamp()`, x.ID, x.Token, status, event, due, r.Reference, r.Code)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("delivery lease expired")
		}
		return nil
	})
	if err == nil {
		channel, outcome := obs.Label("channel", x.Channel), obs.Outcome(status)
		obs.Add(ctx, "channel_transitions", 1, channel, outcome)
		if status != "retry_wait" && !x.AcceptedAt.IsZero() {
			obs.Duration(ctx, "delivery_duration", time.Since(x.AcceptedAt), channel, outcome)
		}
	}
	return err
}

// Keep draining existing work even when the acceptance storage budget is full.
func (a *Acceptance) CanConsume(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, a.pool.timeout)
	defer cancel()
	var writable bool
	err := a.pool.pool.QueryRow(ctx, `SELECT NOT pg_is_in_recovery() AND NOT current_setting('transaction_read_only')::boolean
 AND NOT EXISTS(SELECT d.replay_limit,e.recovery_count FROM notification.delivery_attempts, notification.quarantine, notification.deliveries d, notification.outbox_events e WHERE false)`).Scan(&writable)
	return err == nil && writable
}
