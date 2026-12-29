package bootstrap

import (
	"context"
	"log/slog"
	"notification-service/internal/config"
	"notification-service/internal/delivery"
	"notification-service/internal/delivery/onesignal"
	"notification-service/internal/delivery/smtp"
	"notification-service/internal/health"
	"notification-service/internal/mailbox"
	"notification-service/internal/notification/application"
	"notification-service/internal/postgres"
	"notification-service/internal/rabbitmq"
	httpapi "notification-service/internal/transport/http"
	"notification-service/internal/worker"
	"sync"
	"time"
)

// Run connects the HTTP adapter to dependency probes and starts the listener.
func Run(ctx context.Context, runtime config.Runtime) error {
	cfg, settings, jobs, providers := runtime.Config, runtime.Acceptance, runtime.Jobs, runtime.Providers
	slog.Info("notification configuration", "workers", jobs.Workers, "batch", jobs.Batch, "push_attempts", jobs.PushPolicy.Attempts, "email_attempts", jobs.EmailPolicy.Attempts)
	keys, err := mailbox.Load(settings.KeyFile)
	if err != nil {
		return err
	}
	cursorKey, err := settings.LoadCursorKey()
	if err != nil {
		return err
	}
	pool, err := postgres.NewPool(settings.Database)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := postgres.NewAcceptance(pool, keys, settings.Budget)
	store.Replay = jobs.Replay
	checks := health.Checks{Timeout: runtime.Health.Probe, Postgres: store.Ready, RabbitMQ: func(ctx context.Context) bool { return rabbitmq.Probe(ctx, jobs.URL, runtime.Health.Broker) }}
	run, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	wg.Go(func() { worker.Publish(run, jobs, pool, settings.Database.OperationTimeout) })
	wg.Go(func() {
		for {
			select {
			case <-run.Done():
				return
			case <-time.After(jobs.Scan):
				if stale, err := pool.Stale(run, jobs.Stale); err == nil && stale {
					slog.Warn("overdue outbox events", "threshold", jobs.Stale)
				}
			}
		}
	})
	d := application.Deliverer{Store: store, Replay: jobs.Replay, Lease: jobs.Delivery, Push: jobs.Push, Email: jobs.Email, Busy: jobs.Busy, PushPolicy: jobs.PushPolicy, EmailPolicy: jobs.EmailPolicy}
	if jobs.Fake {
		slog.Warn("development workers simulate provider acceptance", "workers", jobs.Workers)
		d.Sender = delivery.Fake{}
	} else if providers.Enabled {
		d.Store = postgres.PacedDeliveries{Acceptance: store, PushInterval: providers.PushInterval, EmailInterval: providers.SMTP.Interval}
		d.Sender = delivery.Channels{Push: onesignal.New(providers.AppID, providers.APIKey, providers.PushOptions), Email: smtp.New(providers.SMTP)}
		slog.Warn("workers send real OneSignal pushes and Mailtrap sandbox email", "workers", jobs.Workers)
	}
	if d.Sender != nil {
		recovery := application.Recovery{Store: store, Policy: jobs.Recovery, Delivery: d}
		if jobs.Recovery.Enabled {
			wg.Go(func() { worker.Recover(run, jobs, recovery) })
		}
		if jobs.Recovery.DLQ {
			wg.Go(func() { worker.DeadLetters(run, jobs, recovery) })
		}
		for range jobs.Workers {
			wg.Go(func() { worker.Consume(run, jobs, d) })
		}
	}
	inbox := application.Inbox{Store: pool, CursorKey: cursorKey}
	return httpapi.Run(run, cfg, httpapi.NewRouter(cfg, checks, application.Acceptor{Store: store}, inbox))
}
