package bootstrap

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/delivery"
	"notification-service/internal/delivery/onesignal"
	"notification-service/internal/delivery/smtp"
	"notification-service/internal/health"
	"notification-service/internal/mailbox"
	"notification-service/internal/notification/application"
	obs "notification-service/internal/observability"
	"notification-service/internal/postgres"
	"notification-service/internal/rabbitmq"
	"notification-service/internal/supervisor"
	httpapi "notification-service/internal/transport/http"
	"notification-service/internal/worker"
)

// Run connects the HTTP adapter to dependency probes and starts the listener.
func Run(ctx context.Context, runtime config.Runtime) error {
	telemetry := obs.Start()
	running := false
	defer func() {
		if !running {
			cleanup, done := context.WithTimeout(context.Background(), 3*time.Second)
			defer done()
			telemetry.Shutdown(cleanup)
		}
	}()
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

	store := postgres.NewAcceptance(pool, keys, settings.Budget)
	store.Replay = jobs.Replay
	checks := health.Checks{CacheTTL: runtime.Health.Cache, Timeout: runtime.Health.Probe, Postgres: store.Ready, RabbitMQ: func(ctx context.Context) bool { return rabbitmq.Probe(ctx, jobs.URL, runtime.Health.Broker) }}
	inbox := application.Inbox{Store: pool, CursorKey: cursorKey}
	router := httpapi.NewRouter(cfg, checks, application.Acceptor{Store: store, Observe: obs.Acceptance}, inbox)
	handler := router.Handler
	router.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r.WithContext(telemetry.Recorder.Context(r.Context())))
	})
	ln, err := httpapi.Listen(cfg)
	if err != nil {
		pool.Close()
		return err
	}

	d := application.Deliverer{Store: store, Replay: jobs.Replay, Lease: jobs.Delivery, Push: jobs.Push, Email: jobs.Email, Busy: jobs.Busy, PushPolicy: jobs.PushPolicy, EmailPolicy: jobs.EmailPolicy}
	if jobs.Fake {
		slog.Warn("development workers simulate provider acceptance", "workers", jobs.Workers)
		d.Sender = delivery.Fake{}
	} else if providers.Enabled {
		d.Store = postgres.PacedDeliveries{Acceptance: store, PushInterval: providers.PushInterval, EmailInterval: providers.SMTP.Interval}
		d.Sender = delivery.Channels{Push: onesignal.New(providers.AppID, providers.APIKey, providers.PushOptions), Email: smtp.New(providers.SMTP)}
		slog.Warn("workers send real OneSignal pushes and Mailtrap sandbox email", "workers", jobs.Workers)
	}
	registry := components{}
	var shared sampleCache
	base := telemetry.Recorder.Context(context.Background())
	force, abort := context.WithCancel(base)
	defer abort()
	intake, stop := context.WithCancel(base)
	defer stop()
	var wg sync.WaitGroup
	manager := supervisor.Supervisor{Policy: runtime.Supervisor, Health: runtime.Health}
	start := func(name string, enabled bool, run func(context.Context, worker.Loop)) {
		tracker := registry.add(name, enabled)
		if !enabled {
			slog.Info("component lifecycle", "component", name, "state", "disabled")
			return
		}
		wg.Go(func() {
			manager.Run(force, intake, name, tracker, func(active, admit context.Context, p health.Progress) {
				run(active, worker.Loop{Intake: admit, Progress: p, DBTimeout: settings.Database.OperationTimeout, Heartbeat: runtime.Health.Watchdog})
			})
		})
	}
	start("publisher", true, func(ctx context.Context, l worker.Loop) { l.Publish(ctx, jobs, pool) })
	start("outbox-monitor", true, func(ctx context.Context, l worker.Loop) {
		l.Progress.Observe("starting", "monitor_wait", jobs.Scan)
		for l.Intake.Err() == nil {
			select {
			case <-l.Intake.Done():
				return
			case <-time.After(jobs.Scan):
			}
			l.Progress.Observe("busy", "check_outbox", l.DBTimeout)
			stale, err := pool.Stale(ctx, jobs.Stale)
			if telemetry.Recorder.Meter() != nil && l.Intake.Err() == nil {
				l.Progress.Observe("busy", "sample_backlog", l.DBTimeout)
				shared.update(pool.Snapshot(ctx))
			}
			if err != nil {
				l.Progress.Observe("degraded", "outbox_check_failed", jobs.Scan)
				continue
			}
			if stale {
				slog.Warn("overdue outbox events", "threshold", jobs.Stale)
			}
			l.Progress.Observe("healthy", "checked", jobs.Scan)
		}
	})
	enabled := d.Sender != nil
	recovery := application.Recovery{Store: store, Policy: jobs.Recovery, Delivery: d}
	start("recovery", enabled && jobs.Recovery.Enabled, func(ctx context.Context, l worker.Loop) { l.Recover(ctx, jobs, recovery) })
	start("dead-letter", enabled && jobs.Recovery.DLQ, func(ctx context.Context, l worker.Loop) { l.DeadLetters(ctx, jobs, recovery) })
	for i := range jobs.Workers {
		start(fmt.Sprintf("worker-%d", i+1), enabled, func(ctx context.Context, l worker.Loop) { l.Consume(ctx, jobs, d) })
	}
	shared.register(telemetry, pool, registry)
	running = true
	listener, closeListener := context.WithCancel(context.Background())
	defer closeListener()
	served := make(chan error, 1)
	go func() { served <- httpapi.ServeUntil(listener, force, ln, cfg.HTTP, router, router.Drain) }()
	return coordinate(ctx, runtime.Shutdown, served, func() { router.Drain(); stop() }, closeListener, abort, wg.Wait, pool.Close, func(cleanup context.Context, elapsed time.Duration) {
		obs.Duration(base, "shutdown_duration", elapsed)
		telemetry.Shutdown(cleanup)
	})
}
