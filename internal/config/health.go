package config

import "time"

const DefaultProbeTimeout = 3 * time.Second

type Health struct {
	Probe  time.Duration // Total readiness deadline
	Broker time.Duration // RabbitMQ probe deadline
}

func loadHealth() (Health, error) {
	var e env
	h := Health{Probe: e.duration("HEALTH_PROBE_TIMEOUT", DefaultProbeTimeout), Broker: e.duration("RABBITMQ_PROBE_TIMEOUT", DefaultProbeTimeout)}
	return h, e.err
}
