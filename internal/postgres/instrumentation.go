package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	obs "notification-service/internal/observability"
)

// Keep only a bounded operation category. No SQL text, query args, error
// strings or connection data are retained by the tracer.
type queryTracer struct{}
type queryKey struct{}
type timing struct {
	start     time.Time
	operation string
	end       func(...attribute.KeyValue)
}

func startDB(ctx context.Context, op string) context.Context {
	if obs.From(ctx) == nil {
		return ctx
	}
	ctx, end := obs.Span(ctx, "db", trace.SpanKindClient)
	return context.WithValue(ctx, queryKey{}, timing{time.Now(), op, end})
}

func finishDB(ctx context.Context, err error) {
	t, ok := ctx.Value(queryKey{}).(timing)
	if !ok {
		return
	}
	outcome := "success"
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
		outcome = "timeout"
	case errors.As(err, &pg) && pg.Code == "40P01":
		outcome = "deadlock"
	case err != nil:
		outcome = "failure"
	}
	op, o := obs.Label("operation", t.operation), obs.Outcome(outcome)
	if t.operation == "acquire" {
		obs.Duration(ctx, "db_acquire", time.Since(t.start), o)
	} else {
		obs.Duration(ctx, "db_operation", time.Since(t.start), op, o)
	}
	obs.Add(ctx, "db_operations", 1, op, o)
	t.end(op, o)
}

func (queryTracer) TraceAcquireStart(ctx context.Context, _ *pgxpool.Pool, _ pgxpool.TraceAcquireStartData) context.Context {
	return startDB(ctx, "acquire")
}

func (queryTracer) TraceAcquireEnd(ctx context.Context, _ *pgxpool.Pool, d pgxpool.TraceAcquireEndData) {
	finishDB(ctx, d.Err)
}

func (queryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if obs.From(ctx) == nil {
		return ctx
	}
	sql := strings.TrimSpace(d.SQL)
	i := strings.IndexAny(sql, " \t\r\n(")
	if i < 0 {
		i = len(sql)
	}
	op := strings.ToLower(sql[:min(i, 10)])
	switch op {
	case "begin", "commit", "rollback", "select", "update", "delete", "insert", "with":
	default:
		op = "other"
	}
	return startDB(ctx, op)
}

func (queryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	finishDB(ctx, d.Err)
}

// Snapshot runs only in the background monitor. The observable callbacks
// read the last successful sample without acquiring a database connection.
type Snapshot struct {
	Pending, Scheduled, Claimed, Expired, Held, Quarantine, Replays int64
	Age                                                             float64
}

func (p *Pool) Snapshot(ctx context.Context) (Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var s Snapshot
	err := p.pool.QueryRow(ctx, `SELECT
 count(*) FILTER(WHERE status='pending' AND available_at<=now()),
 count(*) FILTER(WHERE status='pending' AND available_at>now()),
 count(*) FILTER(WHERE status='claimed' AND lease_until>now()),
 count(*) FILTER(WHERE status='claimed' AND lease_until<=now()),
 count(*) FILTER(WHERE status='held'),
 coalesce(extract(epoch FROM now()-min(CASE WHEN status='pending' AND available_at<=now() THEN available_at WHEN status='claimed' AND lease_until<=now() THEN lease_until END)),0)::float8,
 (SELECT count(*) FROM notification.quarantine WHERE resolved_at IS NULL),
 (SELECT count(*) FROM notification.replay_audit)
 FROM notification.outbox_events WHERE resolved_at IS NULL AND status IN ('pending','claimed','held')`).Scan(&s.Pending, &s.Scheduled, &s.Claimed, &s.Expired, &s.Held, &s.Age, &s.Quarantine, &s.Replays)
	return s, err
}
