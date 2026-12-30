package config

import (
	"testing"
	"time"
)

func TestOperationsSettings(t *testing.T) {
	runtimeFixture(t)
	r, err := LoadRuntime()
	if err != nil || r.Health.Cache != time.Second || r.Health.Tolerance != 5*time.Second || r.Supervisor.Limit != 5 || r.Supervisor.Restart.Jitter != 20 || r.Shutdown.Timeout != 40*time.Second || r.Shutdown.Reserve != 3*time.Second || r.Shutdown.Propagation != 2*time.Second {
		t.Fatal("incorrect defaults", err)
	}
	t.Setenv("SUPERVISOR_RESTART_JITTER_PERCENT", "0")
	t.Setenv("HEALTH_CACHE_TTL", "25ms")
	t.Setenv("SHUTDOWN_TIMEOUT", "10s")
	r, err = LoadRuntime()
	if err != nil || r.Supervisor.Restart.Jitter != 0 || r.Health.Cache != 25*time.Millisecond || r.Shutdown.Timeout != 10*time.Second {
		t.Fatal("overrides", err)
	}
	for k, v := range map[string]string{"HEALTH_CACHE_TTL": "0", "HEALTH_WATCHDOG_INTERVAL": "bad", "HEALTH_STALL_TOLERANCE": "-1s", "SHUTDOWN_TIMEOUT": "5s", "DRAIN_PROPAGATION_DELAY": "7s", "SHUTDOWN_CLEANUP_RESERVE": "8s", "SUPERVISOR_RESTART_LIMIT": "0", "SUPERVISOR_RESTART_MAX": "5ms", "SUPERVISOR_RESTART_MULTIPLIER": "0", "SUPERVISOR_RESTART_JITTER_PERCENT": "101", "SUPERVISOR_CANCEL_TIMEOUT": "0", "SUPERVISOR_RESTART_COOLDOWN": "0", "SUPERVISOR_RESTART_WINDOW": "-5s"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := LoadRuntime(); err == nil {
				t.Fatal("invalid value accepted")
			}
		})
	}
}
