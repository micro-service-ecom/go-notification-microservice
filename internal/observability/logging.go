package observability

import (
	"context"
	"io"
	"log/slog"
	"regexp"
	"sync/atomic"

	"go.opentelemetry.io/otel/trace"
)

// stdout can block independently of Docker's own log buffer. Never block a
// supervisor holding its tracker lock or a worker waiting to commit.
type writer struct {
	queue   chan []byte
	done    chan struct{}
	dropped atomic.Int64
}

func newWriter(dst io.Writer) *writer {
	w := &writer{queue: make(chan []byte, 512), done: make(chan struct{})}
	go func() {
		defer close(w.done)
		for {
			b := <-w.queue
			if b == nil {
				return
			}
			if _, err := dst.Write(b); err != nil {
				w.dropped.Add(1)
			}
		}
	}()
	return w
}
func (w *writer) Write(b []byte) (int, error) {
	select {
	case w.queue <- append([]byte{}, b...):
	default:
		w.dropped.Add(1)
	}
	return len(b), nil
}
func (w *writer) flush(ctx context.Context) {
	select {
	case w.queue <- nil:
	case <-ctx.Done():
		return
	}
	select {
	case <-w.done:
	case <-ctx.Done():
	}
}

type safeHandler struct{ slog.Handler }

func newHandler(dst io.Writer, id string) slog.Handler {
	return safeHandler{slog.NewJSONHandler(dst, nil).WithAttrs([]slog.Attr{slog.String("service.instance.id", id)})}
}

// Reject inherited key/value pairs, groups and arbitrary messages. All event
// names are independent of user input, remote error bodies and SDK errors.
func (h safeHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h safeHandler) WithGroup(string) slog.Handler      { return h }

var events = map[string]string{
	"http request": "http.request", "component started": "worker.start", "component lifecycle": "worker.lifecycle",
	"component transition": "worker.transition", "component failure": "worker.failure", "component degraded": "worker.degraded", "component recovered": "worker.recovered",
	"draining notification service": "service.drain", "shutdown work deadline reached": "service.timeout",
	"notification API listening": "service.listen", "notification configuration": "service.config",
	"development workers simulate provider acceptance": "provider.simulated", "workers send real OneSignal pushes and Mailtrap sandbox email": "provider.enabled",
	"publication failed": "publisher.failure", "publication held": "publisher.held", "publication result unavailable": "publisher.unavailable",
	"publication confirmed": "publisher.confirmed", "expired publication lease": "publisher.expired", "overdue outbox events": "outbox.overdue", "stale publication": "publisher.stale",
	"quarantining job": "job.quarantine", "quarantining invalid dead letter": "job.invalid", "delivery needs review": "delivery.review",
	"replay expired": "replay.expired", "retry would exceed replay age": "retry.expired",
	"recovery expired": "recovery.expired", "recovery exhausted": "recovery.exhausted", "recovery scheduled": "recovery.scheduled", "recovery skipped": "recovery.skipped",
	"telemetry export failed": "telemetry.failed", "telemetry flush failed": "telemetry.flush", "invalid telemetry configuration": "telemetry.config",
	"telemetry TLS unavailable": "telemetry.tls", "metrics unavailable": "telemetry.metrics", "traces unavailable": "telemetry.traces",
}
var component = regexp.MustCompile("^(worker-[0-9]{1,6}|publisher|outbox-monitor|recovery|dead-letter)$")
var state = regexp.MustCompile("^(idle|healthy|starting|disabled|stopped|restarting|degraded|busy|draining|stalled|stuck|cooldown)$")
var reason = regexp.MustCompile("^(panic|unexpected_exit|operation_timeout|cancel_timeout|unexpected_return|unroutable|nack|timeout|attempts_exhausted|publish_failed|closed|unexpected_confirm|unexpected_return_id|worker_disconnected|publisher_disconnected|storage_unavailable|outbox_check_failed|scan_failed|invalid_envelope|unknown_or_mismatched_event|invalid_dead_letter|consumer_disconnected)$")

func (h safeHandler) Handle(ctx context.Context, in slog.Record) error {
	event := events[in.Message]
	if event == "" {
		return nil
	}
	rec := slog.NewRecord(in.Time, in.Level, event, 0)
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		rec.Add("trace_id", sc.TraceID().String(), "span_id", sc.SpanID().String())
	}
	in.Attrs(func(a slog.Attr) bool {
		switch a.Key {
		case "component":
			if a.Value.Kind() == slog.KindString && component.MatchString(a.Value.String()) {
				rec.AddAttrs(a)
			}
		case "state":
			if a.Value.Kind() == slog.KindString && state.MatchString(a.Value.String()) {
				rec.AddAttrs(a)
				if a.Value.String() == "restarting" {
					event = "worker.restart"
				}
			}
		case "reason":
			if a.Value.Kind() == slog.KindString && reason.MatchString(a.Value.String()) {
				rec.AddAttrs(a)
			}
		case "status", "generation", "workers", "batch", "attempt", "channels":
			if a.Value.Kind() == slog.KindInt64 {
				rec.AddAttrs(a)
			}
		case "duration", "retry_in", "budget":
			if a.Value.Kind() == slog.KindDuration {
				rec.Add(a.Key+"_seconds", a.Value.Duration().Seconds())
			}
		case "panic":
			if a.Value.Kind() == slog.KindBool {
				rec.AddAttrs(a)
			}
		case "outcome":
			if a.Value.Kind() != slog.KindString {
				return true
			}
			switch a.Value.String() {
			case "success", "rejected", "failure":
				rec.AddAttrs(a)
			}
		}
		return true
	})
	rec.Add("event", event)
	return h.Handler.Handle(ctx, rec)
}
