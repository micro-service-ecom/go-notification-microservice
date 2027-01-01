package worker

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel/trace"

	"notification-service/internal/config"
	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	obs "notification-service/internal/observability"
	"notification-service/internal/rabbitmq"
)

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func Publish(ctx context.Context, j config.Jobs, store app.Outbox, margin time.Duration) {
	Loop{Intake: ctx, DBTimeout: margin}.Publish(ctx, j, store)
}

func (l Loop) Publish(ctx context.Context, j config.Jobs, store app.Outbox) {
	l.Progress.Observe("starting", "initial_delay", j.Interval)
	wait(l.Intake, rand.N(j.Interval))
	for failures := 1; l.Intake.Err() == nil; failures++ {
		l.operation("connect", j.Connect+j.Close)
		s, err := rabbitmq.Open(l.Intake, j, true)
		if err == nil {
			l.publishSession(ctx, j, store, s, &failures)
		}
		if l.Intake.Err() == nil {
			delay := j.PublishPolicy.Delay(failures)
			l.Progress.Observe("degraded", "publisher_disconnected", delay)
			wait(l.Intake, delay)
		}
	}
}

func (l Loop) publishSession(ctx context.Context, j config.Jobs, store app.Outbox, s *rabbitmq.Session, failures *int) {
	stop := s.InterruptOnCancel(ctx)
	defer stop()
	defer s.Close()
	l.Progress.Observe("healthy", "connected", j.Interval)
	l.pollOutbox(ctx, j, store, s, s.Closed(), failures)
}

type publishAction uint8

const (
	reconnectPublisher publishAction = iota
	waitForPoll
	pollImmediately
)

func (l Loop) pollOutbox(ctx context.Context, j config.Jobs, store app.Outbox, s app.Publisher, closed <-chan *amqp.Error, failures *int) {
	for l.Intake.Err() == nil {
		select {
		case <-closed:
			return
		default:
		}
		action := l.publishBatch(ctx, j, store, s)
		if action == reconnectPublisher {
			return
		}
		*failures = 0
		if action == pollImmediately {
			continue
		}
		select {
		case <-closed:
			return
		case <-l.Intake.Done():
			return
		case <-time.After(j.Interval):
		}
	}
}

func (l Loop) publishBatch(ctx context.Context, j config.Jobs, store app.Outbox, s app.Publisher) publishAction {
	margin := l.DBTimeout
	l.operation("claim_events", margin)
	deadline := time.Now().Add(j.Lease - margin)
	startClaim := time.Now()
	batch, err := store.ClaimEvents(ctx, j.Batch, j.Lease)
	claim := "success"
	if err != nil {
		claim = "failure"
	} else if len(batch) == 0 {
		claim = "empty"
	}
	obs.Duration(ctx, "claim_duration", time.Since(startClaim), obs.Outcome(claim))
	obs.Add(ctx, "claims", 1, obs.Outcome(claim))
	if err != nil {
		l.Progress.Observe("degraded", "outbox_claim_failed", j.Interval)
		return waitForPoll
	}
	if len(batch) > 0 {
		fault.Point("claimed")
	}
	healthy := true
	completed := len(batch) > 0
	saveDeadline := deadline.Add(margin)
	draining := false
	for _, c := range batch {
		if c.Expired {
			slog.Warn("expired publication lease", "event", c.ID)
		}
		if c.Age >= j.Stale {
			slog.Warn("stale publication", "age", c.Age)
		}
		reason := "unstarted"
		var delay time.Duration
		if j.PublishPolicy.Attempts > 0 && c.Attempt >= j.PublishPolicy.Attempts {
			reason = "attempts_exhausted"
		} else if healthy && l.Intake.Err() == nil && ctx.Err() == nil && time.Until(deadline) > j.Confirm {
			l.operation("begin_publish", margin)
			begin, done := context.WithDeadline(ctx, deadline.Add(-j.Confirm))
			err = store.BeginPublish(begin, c)
			done()
			if err != nil {
				return reconnectPublisher
			}
			c.Attempt++
			l.operation("confirm", j.Confirm)
			start := time.Now()
			send, cancel := context.WithTimeout(ctx, j.Confirm)
			fault.Point("before_send")
			send, end := obs.Span(send, "publish", trace.SpanKindProducer)
			reason = s.Publish(send, c.Event)
			result := reason
			switch result {
			case "":
				result = "confirmed"
			case "timeout", "closed", "nack", "unroutable", "unexpected_return", "unexpected_confirm", "encoding", "publish_failed":
			default:
				result = "failure"
			}
			obs.Add(send, "publications", 1, obs.Outcome(result))
			obs.Duration(send, "publish_confirm", time.Since(start), obs.Outcome(result))
			end(obs.Outcome(result))
			if reason == "" {
				fault.Point("confirmed")
			}
			cancel()
			if reason != "" {
				healthy = false
				delay = j.PublishPolicy.Delay(c.Attempt)
				if j.PublishPolicy.Attempts > 0 && c.Attempt >= j.PublishPolicy.Attempts {
					reason = "attempts_exhausted"
				}
				slog.ErrorContext(send, "publication failed", "reason", reason, "event", c.ID)
			} else {
				slog.DebugContext(send, "publication confirmed", "latency", time.Since(start))
			}
		}
		if reason == "unstarted" {
			completed = false
		}
		if reason == "attempts_exhausted" {
			slog.Error("publication held", "event", c.ID)
		}
		l.operation("save_publish", margin)
		// The active confirmation has its own timeout. Share a single cleanup
		// budget across all remaining writes once intake stops.
		if !draining && l.Intake.Err() != nil {
			draining = true
			if end := time.Now().Add(j.Shutdown); end.Before(saveDeadline) {
				saveDeadline = end
			}
		}
		save, cancel := context.WithDeadline(ctx, saveDeadline)
		started := time.Now()
		err = store.FinishPublish(save, c, reason, delay)
		write := "success"
		if err != nil {
			write = "failure"
		} else if reason == "attempts_exhausted" {
			write = "held"
		} else if reason != "" {
			write = "pending"
		}
		obs.Add(save, "publication_writes", 1, obs.Outcome(write))
		obs.Duration(save, "publication_write", time.Since(started), obs.Outcome(write))
		if err == nil && reason == "" {
			l.Progress.Observe("healthy", "published", j.Interval)
			fault.Point("published")
			if len(batch) > 1 {
				fault.Point("batch")
			}
		}
		cancel()
		if err != nil {
			slog.Warn("publication result unavailable")
			return reconnectPublisher
		}
	}
	if !healthy {
		return reconnectPublisher
	}
	// Even a partial batch can have new arrivals while confirms are in flight.
	if completed {
		return pollImmediately
	}
	l.Progress.Observe("idle", "poll_wait", j.Interval)
	return waitForPoll
}
