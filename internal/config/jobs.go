package config

import (
	"errors"
	"notification-service/internal/notification/domain"
	"time"
)

type Jobs struct {
	Replay                    domain.ReplayPolicy
	Recovery                  domain.Recovery
	URL                       string // Broker endpoint
	Fake                      bool   // Simulate providers in development
	Replicas, Capacity, Limit int    // Queue members, size and redelivery limit
	Workers, Prefetch         int    // Consumer concurrency and unacknowledged jobs
	Batch                     int    // Outbox claim size

	Interval, Confirm, Lease time.Duration // Publisher polling, confirmation and ownership
	Stale, Scan, Shutdown    time.Duration // Overdue threshold, check frequency and cleanup deadline

	Push, Email, Delivery     time.Duration // Send deadlines and delivery lease
	Connect, Close, Heartbeat time.Duration // Broker session timing
	Busy                      time.Duration // Delay before checking a busy delivery
	PublishPolicy, Reconnect  domain.Retry  // Publication and worker reconnect delays
	PushPolicy, EmailPolicy   domain.Retry  // Channel retry budgets
}

func LoadJobs(cfg Config, dbTimeout time.Duration) (Jobs, error) {
	var e env
	j := Jobs{URL: cfg.Readiness.RabbitMQURL}
	if j.URL == "" {
		return j, errors.New("configure RABBITMQ_URL or RABBITMQ_PASSWORD")
	}
	j.Fake = e.boolean("FAKE_PROVIDERS", cfg.Development)
	if j.Fake && !cfg.Development {
		e.invalid("FAKE_PROVIDERS outside development")
	}
	e.broker(&j)
	e.queue(&j, cfg.Development)
	e.publisher(&j)
	e.worker(&j)
	e.delivery(&j)
	j.Replay = e.replay()
	j.Recovery = e.recovery()
	if e.err != nil {
		return j, e.err
	}
	return j, j.validate(dbTimeout)
}
