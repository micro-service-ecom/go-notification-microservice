package health

import (
	"context"
	"notification-service/internal/config"
)

// Probe runs both checks under a shared deadline.
func (checks Checks) Probe(parent context.Context) (bool, bool) {
	if checks.Timeout == 0 {
		checks.Timeout = config.DefaultProbeTimeout
	}
	ctx, cancel := context.WithTimeout(parent, checks.Timeout)
	defer cancel()
	pg := make(chan bool, 1)
	go func() { pg <- checks.Postgres(ctx) }()
	mqUp := checks.RabbitMQ(ctx)
	pgUp := <-pg

	return pgUp, mqUp
}
