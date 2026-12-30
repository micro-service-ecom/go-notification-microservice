package config

import "time"

const DefaultProbeTimeout = 3 * time.Second

type Health struct {
	Cache, Watchdog, Tolerance time.Duration
	Probe                      time.Duration // Total readiness deadline
	Broker                     time.Duration // RabbitMQ probe deadline
}
