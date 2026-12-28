package health

import (
	"context"
	"time"
)

type Checks struct {
	Timeout            time.Duration
	Postgres, RabbitMQ func(context.Context) bool
}
