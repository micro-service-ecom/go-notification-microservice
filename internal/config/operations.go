package config

import (
	"time"

	"notification-service/internal/notification/domain"
)

type Supervisor struct {
	Restart                         domain.Retry
	Limit                           int
	Window, Cooldown, CancelTimeout time.Duration
}

type Shutdown struct {
	Timeout, Propagation, Reserve time.Duration
}

func (r *Runtime) loadOperations() error {
	var e env
	r.Health = Health{
		Probe:     e.duration("HEALTH_PROBE_TIMEOUT", DefaultProbeTimeout),
		Broker:    e.duration("RABBITMQ_PROBE_TIMEOUT", DefaultProbeTimeout),
		Cache:     e.duration("HEALTH_CACHE_TTL", time.Second),
		Watchdog:  e.duration("HEALTH_WATCHDOG_INTERVAL", time.Second),
		Tolerance: e.duration("HEALTH_STALL_TOLERANCE", 5*time.Second),
	}
	r.Supervisor = Supervisor{
		Restart:       e.retry("SUPERVISOR_RESTART", domain.Retry{Initial: time.Second, Max: time.Minute, Factor: 2, Jitter: 20}),
		Limit:         e.integer("SUPERVISOR_RESTART_LIMIT", 5, 1, 1000),
		Window:        e.duration("SUPERVISOR_RESTART_WINDOW", 5*time.Minute),
		Cooldown:      e.duration("SUPERVISOR_RESTART_COOLDOWN", 5*time.Minute),
		CancelTimeout: e.duration("SUPERVISOR_CANCEL_TIMEOUT", 5*time.Second),
	}
	r.Shutdown = Shutdown{
		Timeout:     e.duration("SHUTDOWN_TIMEOUT", 40*time.Second),
		Propagation: e.duration("DRAIN_PROPAGATION_DELAY", 2*time.Second),
		Reserve:     e.duration("SHUTDOWN_CLEANUP_RESERVE", 3*time.Second),
	}
	if r.Shutdown.Propagation+r.Shutdown.Reserve >= r.Shutdown.Timeout {
		e.invalid("SHUTDOWN_TIMEOUT must exceed DRAIN_PROPAGATION_DELAY plus SHUTDOWN_CLEANUP_RESERVE")
	}
	return e.err
}
