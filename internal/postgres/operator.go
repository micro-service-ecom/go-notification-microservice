package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"notification-service/internal/notification/domain"
)

type Operator struct{ conn *pgx.Conn }

func OpenOperator(ctx context.Context, url string) (*Operator, error) {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return nil, errors.New("operator connection failed")
	}
	var ok bool
	err = conn.QueryRow(ctx, `SELECT NOT rolsuper AND pg_has_role(session_user,'notification_operator','USAGE')
 AND session_user NOT IN ('notification_runtime','notification_migrator')
 FROM pg_roles WHERE rolname=session_user`).Scan(&ok)
	if err != nil || !ok {
		conn.Close(ctx)
		return nil, errors.New("individual notification_operator login required")
	}
	return &Operator{conn}, nil
}
func (o *Operator) Close(ctx context.Context) { o.conn.Close(ctx) }

type Preview struct {
	Channel, Status, Publication, Code, Event, Action string
	Attempts                                          int
	Deadline                                          time.Time
	Eligible                                          bool
}

func (o *Operator) Preview(ctx context.Context, id string, p domain.ReplayPolicy) (Preview, error) {
	var v Preview
	var accepted, first, now time.Time
	err := o.conn.QueryRow(ctx, `SELECT channel,status,publication,coalesce(last_error_code,''),current_event_id::text,
 gen_random_uuid()::text,attempt_count,accepted_at,coalesce(first_attempt,clock_timestamp()),clock_timestamp()
 FROM notification.replay_candidates WHERE id=$1`, id).Scan(&v.Channel, &v.Status, &v.Publication, &v.Code, &v.Event, &v.Action, &v.Attempts, &accepted, &first, &now)
	if err != nil {
		return v, errors.New("delivery preview unavailable")
	}
	v.Deadline = p.Deadline(v.Channel, accepted, first)
	v.Eligible = now.Before(v.Deadline) && (v.Status == "held" || v.Status == "exhausted" || v.Publication == "held" && (v.Status == "pending" || v.Status == "retry_wait"))
	return v, nil
}

func (o *Operator) Replay(ctx context.Context, id, event, action, reason string, p domain.ReplayPolicy) (string, error) {
	var replacement string
	err := o.conn.QueryRow(ctx, `SELECT notification.replay(id,$2,$3,$4,$5,
 (CASE WHEN channel='push' THEN $6::bigint ELSE $7::bigint END)*interval '1 microsecond',
 $8::bigint*interval '1 microsecond')::text FROM notification.replay_candidates WHERE id=$1`,
		id, event, action, reason, p.Additional, p.PushAge.Microseconds(), p.EmailAge.Microseconds(), p.PushWindow.Microseconds()).Scan(&replacement)
	if err != nil {
		return "", errors.New("replay failed or ineligible, retry the same action ID if the outcome is unknown")
	}
	return replacement, nil
}

func (o *Operator) Inspect(ctx context.Context, key string) (string, error) {
	var message string
	err := o.conn.QueryRow(ctx, `SELECT json_build_object('key',dedup_key,'reason',reason,'event',event_id,
 'first_seen',first_seen_at,'resolved',resolved_at,'resolution',resolution)::text FROM notification.quarantine WHERE dedup_key=$1`, key).Scan(&message)
	if err != nil {
		return "", errors.New("quarantine record unavailable")
	}
	return message, nil
}
func (o *Operator) Review(ctx context.Context, key, reason string, remove bool) error {
	_, err := o.conn.Exec(ctx, `SELECT notification.review_quarantine($1,$2,$3)`, key, reason, remove)
	if err != nil {
		return errors.New("quarantine operation failed, inspect the record and check resolution state")
	}
	return nil
}
