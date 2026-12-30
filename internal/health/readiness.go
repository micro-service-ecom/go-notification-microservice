package health

import (
	"context"
	"time"
)

type Checks struct {
	Timeout, CacheTTL  time.Duration
	Postgres, RabbitMQ func(context.Context) bool
}
