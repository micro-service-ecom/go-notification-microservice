package config

import (
	"errors"
	"notification-service/internal/notification/domain"
	"os"
	"strings"
	"time"
)

func (e *env) replayAge(key string) time.Duration {
	v, err := time.ParseDuration(setting(key, "24h"))
	if err != nil || v < time.Millisecond {
		e.invalid(key)
	}
	return v
}

func (e *env) replay() domain.ReplayPolicy {
	return domain.ReplayPolicy{
		PushAge:            e.replayAge("PUSH_REPLAY_MAX_AGE"),
		EmailAge:           e.replayAge("EMAIL_REPLAY_MAX_AGE"),
		PushWindow:         e.pushWindow(),
		Additional:         e.integer("REPLAY_ADDITIONAL_ATTEMPTS", 3, 1, 1000),
		HoldUncertainEmail: !e.boolean("EMAIL_RETRY_UNCERTAIN", true),
	}
}

func (e *env) recovery() domain.Recovery {
	return domain.Recovery{
		Enabled:  e.boolean("RECOVERY_ENABLED", true),
		DLQ:      e.boolean("DLQ_AUTO_REPLAY_ENABLED", true),
		Interval: e.duration("RECOVERY_SCAN_INTERVAL", time.Minute),
		Idle:     e.duration("RECOVERY_IDLE_THRESHOLD", 5*time.Minute),
		Cooldown: e.duration("RECOVERY_COOLDOWN", 5*time.Minute),
		Batch:    e.integer("RECOVERY_BATCH_SIZE", 50, 1, 1000),
		Limit:    e.integer("RECOVERY_MAX_ATTEMPTS", 3, 1, 1000),
	}
}

func LoadReplay() (string, domain.ReplayPolicy, time.Duration, error) {
	var e env
	if err := loadEnv(); err != nil {
		return "", domain.ReplayPolicy{}, 0, err
	}
	dsn := strings.TrimSpace(os.Getenv("REPLAY_DATABASE_URL"))
	if dsn == "" {
		return "", domain.ReplayPolicy{}, 0, errors.New("set REPLAY_DATABASE_URL")
	}
	p := e.replay()
	timeout := e.duration("DB_OPERATION_TIMEOUT", 5*time.Second)
	return dsn, p, timeout, e.err
}
