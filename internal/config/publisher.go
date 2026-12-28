package config

import (
	"notification-service/internal/notification/domain"
	"time"
)

func (e *env) publisher(j *Jobs) {
	j.Batch = e.integer("PUBLISH_BATCH", 10, 1, 1000)
	j.Interval = e.duration("PUBLISH_INTERVAL", time.Second)
	j.Confirm = e.duration("PUBLISH_TIMEOUT", 5*time.Second)
	j.Lease = e.duration("PUBLISH_LEASE", time.Minute)
	j.Stale = e.duration("PUBLISH_STALE", 5*time.Minute)
	j.Scan = e.duration("PUBLISH_STALE_CHECK_INTERVAL", min(j.Stale, time.Minute))
	j.Shutdown = e.duration("PUBLISH_SHUTDOWN_TIMEOUT", 5*time.Second)
	j.PublishPolicy = e.retry("PUBLISH_BACKOFF", domain.Retry{Initial: time.Second, Max: time.Minute, Factor: 2, Jitter: 20})

	j.PublishPolicy.Attempts = e.integer("PUBLISH_MAX_ATTEMPTS", 0, 0, 1000000)
}
