package config

import "time"

type PushOptions struct {
	Window    time.Duration // Maximum age for safe retries
	Cooldown  time.Duration // Pause after configuration failures
	RateDelay time.Duration // Minimum throttle delay
	Idle      time.Duration // Idle HTTP connection lifetime
}

func (e *env) pushWindow() time.Duration {
	window, err := time.ParseDuration(setting("PUSH_IDEMPOTENCY_WINDOW", "696h"))
	if err != nil || window <= 0 || window > 29*24*time.Hour {
		e.invalid("PUSH_IDEMPOTENCY_WINDOW")
	}
	return window
}

func (e *env) pushOptions() PushOptions {
	return PushOptions{Window: e.pushWindow(), Cooldown: e.duration("PUSH_CONFIG_COOLDOWN", time.Minute), RateDelay: e.duration("PUSH_RATE_LIMIT_BACKOFF", 5*time.Second), Idle: e.duration("PUSH_IDLE_CONNECTION_TIMEOUT", 90*time.Second)}
}
