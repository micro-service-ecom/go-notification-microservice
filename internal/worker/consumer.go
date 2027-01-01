package worker

import (
	"context"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel/trace"

	"notification-service/internal/config"
	"notification-service/internal/fault"
	"notification-service/internal/health"
	app "notification-service/internal/notification/application"
	obs "notification-service/internal/observability"
	"notification-service/internal/rabbitmq"
)

// Loop owns the intake signal for a single supervised generation. Methods take
// a separate context for already admitted work and forced cancellation.
type Loop struct {
	Intake               context.Context
	Progress             health.Progress
	DBTimeout, Heartbeat time.Duration
}

func (l Loop) operation(name string, budget time.Duration) {
	if budget == 0 {
		budget = l.DBTimeout
	}
	l.Progress.Observe("busy", name, budget)
}

func (l Loop) control() app.LoopControl {
	return app.LoopControl{Drain: l.Intake.Done(), OnOperation: l.operation}
}

func Consume(ctx context.Context, j config.Jobs, d app.Deliverer) {
	Loop{Intake: ctx, Heartbeat: j.Heartbeat}.Consume(ctx, j, d)
}

func (l Loop) Consume(ctx context.Context, j config.Jobs, d app.Deliverer) {
	d.LoopControl = l.control()
	l.consumeQueue(ctx, j, rabbitmq.Queue, d.Store.CanConsume, d.Handle)
}

func (l Loop) Recover(ctx context.Context, j config.Jobs, r app.Recovery) {
	r.Delivery.LoopControl = l.control()
	l.Progress.Observe("starting", "scan_wait", j.Recovery.Interval)
	for l.Intake.Err() == nil {
		if !wait(l.Intake, j.Recovery.Interval) {
			return
		}
		l.operation("queue_check", j.Connect+j.Close)
		quiet := rabbitmq.QueueQuiet(l.Intake, j)
		if l.Intake.Err() != nil {
			return
		}
		scan, finish := obs.Span(ctx, "recovery", trace.SpanKindInternal)
		err := r.Scan(scan, quiet)
		finish()
		if err != nil {
			l.Progress.Observe("degraded", "scan_failed", j.Recovery.Interval)
		} else {
			l.Progress.Observe("healthy", "scanned", j.Recovery.Interval)
		}
	}
}

func DeadLetters(ctx context.Context, j config.Jobs, r app.Recovery) {
	Loop{Intake: ctx, Heartbeat: j.Heartbeat}.DeadLetters(ctx, j, r)
}

func (l Loop) DeadLetters(ctx context.Context, j config.Jobs, r app.Recovery) {
	r.Delivery.LoopControl = l.control()
	l.consumeQueue(ctx, j, rabbitmq.DeadQueue, r.Store.CanConsume, r.Handle)
}

type handler func(context.Context, []byte, string) error

func (l Loop) consumeQueue(ctx context.Context, j config.Jobs, queue string, ready func(context.Context) bool, handle handler) {
	for failures := 1; l.Intake.Err() == nil; failures++ {
		l.operation("storage_check", 2*l.DBTimeout)
		reason := "storage_unavailable"
		if ready(l.Intake) {
			reason = "consumer_disconnected"
			l.operation("connect", j.Connect+j.Close)
			session, err := rabbitmq.Open(l.Intake, j, false)
			if err == nil {
				l.consumeSession(ctx, j, session, queue, handle, &failures)
			}
		}
		if l.Intake.Err() == nil {
			delay := j.Reconnect.Delay(failures)
			l.Progress.Observe("degraded", reason, delay)
			wait(l.Intake, delay)
		}
	}
}

func (l Loop) consumeSession(ctx context.Context, j config.Jobs, session *rabbitmq.Session, queue string, handle handler, failures *int) {
	stop := session.InterruptOnCancel(ctx)
	defer stop()
	defer session.Close()
	l.operation("subscribe", j.Connect)
	messages, err := session.ConsumeQueue(l.Intake, queue)
	if err != nil {
		return
	}
	tick := time.NewTicker(l.Heartbeat)
	defer tick.Stop()
	for l.Intake.Err() == nil {
		l.Progress.Observe("idle", "receiving", l.Heartbeat)
		select {
		case <-l.Intake.Done():
			return
		case <-session.Closed():
			return
		case <-tick.C:
			continue
		case m, ok := <-messages:
			if !ok || l.Intake.Err() != nil {
				return
			}
			if !l.resolve(ctx, j.Heartbeat, queue, m, handle) {
				return
			}
			*failures = 0
		}
	}
}

// Resolve one delivery. Failure closes the session and leaves the message
// available for broker redelivery. A durable outcome must precede the ACK.
func (l Loop) resolve(ctx context.Context, heartbeat time.Duration, queue string, m amqp.Delivery, handle handler) bool {
	source := obs.Label("component", "worker")
	if queue == rabbitmq.DeadQueue {
		source = obs.Label("component", "dead-letter")
	}
	received := "received"
	if m.Redelivered {
		received = "redelivered"
	}
	obs.Add(ctx, "jobs", 1, source, obs.Outcome(received))
	l.operation("received", 0)
	fault.Point("received")
	job, end := obs.Span(ctx, "consume", trace.SpanKindConsumer)
	outcome := "unresolved"
	defer func() { end(source, obs.Outcome(outcome)) }()
	start := time.Now()
	resolved := l.Intake.Err() == nil && handle(job, m.Body, m.MessageId) == nil && ctx.Err() == nil
	if resolved {
		outcome = "resolved"
	}
	obs.Add(job, "jobs", 1, source, obs.Outcome(outcome))
	obs.Duration(job, "job_duration", time.Since(start), source, obs.Outcome(outcome))
	if !resolved {
		return false
	}
	l.operation("ack", heartbeat)
	fault.Point("resolved")
	if ctx.Err() != nil {
		outcome = "cancelled"
		return false
	}
	if m.Ack(false) != nil {
		outcome = "failure"
		obs.Add(job, "acks", 1, source, obs.Outcome(outcome))
		return false
	}
	outcome = "success"
	obs.Add(job, "acks", 1, source, obs.Outcome(outcome))
	l.Progress.Observe("healthy", "acknowledged", l.Heartbeat)
	return true
}
