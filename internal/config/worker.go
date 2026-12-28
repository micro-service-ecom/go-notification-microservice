package config

import (
	"notification-service/internal/notification/domain"
	"time"
)

func (e *env) worker(j *Jobs) {
	j.Workers = e.integer("WORKER_COUNT", 4, 1, 128)
	j.Prefetch = e.integer("WORKER_PREFETCH", 1, 1, 65535)
	j.Busy = e.duration("WORKER_BUSY_WAIT", time.Second)
	j.Reconnect = e.retry("WORKER_RECONNECT", domain.Retry{Initial: time.Second, Max: time.Minute, Factor: 2, Jitter: 20})
}
