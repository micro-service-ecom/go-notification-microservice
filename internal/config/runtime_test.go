package config

import (
	"notification-service/internal/testkit"
	"os"
	"testing"
	"time"
)

func runtimeFixture(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	t.Setenv("APP_ENV", "development")
	t.Setenv("DATABASE_URL", "postgres://unused/db")
	t.Setenv("RABBITMQ_URL", "amqp://unused/")
}
func TestRuntimeOverridesAndInheritance(t *testing.T) {
	runtimeFixture(t)
	if err := os.WriteFile(".env", []byte("PUBLISH_BATCH=37 # batch size\nWORKER_COUNT=15\nSMTP_PASSWORD='a#b' # literal hash\nDELIVERY_MAX_ATTEMPTS=8\nPUSH_MAX_ATTEMPTS=1\nEMAIL_JITTER_PERCENT=0\nDELIVERY_BACKOFF_INITIAL=2s\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WORKER_COUNT", "7")
	t.Setenv("PUBLISH_MAX_ATTEMPTS", "0")
	t.Setenv("WORKER_PREFETCH", "")
	t.Setenv("FAKE_PROVIDERS", "false")
	cfg, err := LoadRuntime()
	if err != nil {
		t.Fatal(err)
	}
	j := cfg.Jobs
	if j.Fake || j.PublishPolicy.Attempts != 0 || j.Batch != 37 || j.Workers != 7 || j.Prefetch != 1 || j.PushPolicy.Attempts != 1 || j.EmailPolicy.Attempts != 8 || j.EmailPolicy.Jitter != 0 || j.PushPolicy.Jitter != 20 || j.EmailPolicy.Delay(2) != 4*time.Second || os.Getenv("SMTP_PASSWORD") != "a#b" {
		t.Fatal("environment precedence")
	}
}
func TestRuntimeInvalidOverrides(t *testing.T) {
	runtimeFixture(t)
	for k, v := range map[string]string{"DB_CONNECT_TIMEOUT": "0", "DB_ROLLBACK_TIMEOUT": "-1s", "DB_STORAGE_CHECK_INTERVAL": "bad", "RABBITMQ_CONNECT_TIMEOUT": "bad", "RABBITMQ_HEARTBEAT": "1ms", "WORKER_RECONNECT_MULTIPLIER": "NaN", "PUBLISH_MAX_ATTEMPTS": "-1", "PUBLISH_JITTER_PERCENT": "101", "EMAIL_MAX_ATTEMPTS": "0", "DELIVERY_BACKOFF_INITIAL": "61s", "PUSH_BACKOFF_MULTIPLIER": "0.5", "PUSH_IDEMPOTENCY_WINDOW": "697h", "SMTP_QUIT_TIMEOUT": "0s", "HEALTH_PROBE_TIMEOUT": "bad", "ENVOY_ROUTE_TIMEOUT": "5s", "REAL_PROVIDERS_ENABLED": "true"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := LoadRuntime(); err == nil {
				t.Fatal("invalid setting accepted")
			}
		})
	}
}
func TestRuntimeTimings(t *testing.T) {
	runtimeFixture(t)
	for _, k := range []string{"PUBLISH_STALE_CHECK_INTERVAL", "PUBLISH_SHUTDOWN_TIMEOUT", "WORKER_BUSY_WAIT", "WORKER_RECONNECT_INITIAL", "PUBLISH_BACKOFF_INITIAL", "PUSH_CONFIG_COOLDOWN", "PUSH_RATE_LIMIT_BACKOFF", "PUSH_IDLE_CONNECTION_TIMEOUT", "PUSH_IDEMPOTENCY_WINDOW", "EMAIL_CONFIG_COOLDOWN", "SMTP_QUIT_TIMEOUT", "DB_CONNECT_TIMEOUT", "DB_STORAGE_CHECK_INTERVAL", "DB_ROLLBACK_TIMEOUT", "RABBITMQ_CONNECT_TIMEOUT", "RABBITMQ_CLOSE_TIMEOUT", "RABBITMQ_HEARTBEAT", "HEALTH_PROBE_TIMEOUT", "RABBITMQ_PROBE_TIMEOUT"} {
		t.Setenv(k, "7s")
	}
	r, err := LoadRuntime()
	if err != nil {
		t.Fatal(err)
	}
	j, p, d, s := r.Jobs, r.Providers.PushOptions, r.Acceptance.Database, r.Providers.SMTP
	for i, v := range []time.Duration{j.Scan, j.Shutdown, j.Busy, j.Reconnect.Initial, j.PublishPolicy.Initial, p.Cooldown, p.RateDelay, p.Idle, p.Window, s.Cooldown, s.Quit, d.Connect, d.StorageCheck, d.Rollback, j.Connect, j.Close, j.Heartbeat, r.Health.Probe, r.Health.Broker} {
		if v != 7*time.Second {
			t.Errorf("override %d ignored", i)
		}
	}
}

func TestRuntimeRetryOverrides(t *testing.T) {
	runtimeFixture(t)
	for _, p := range []string{"PUBLISH", "WORKER_RECONNECT", "DELIVERY", "PUSH", "EMAIL"} {
		t.Run(p, func(t *testing.T) {
			prefix := p + "_BACKOFF"
			if p == "WORKER_RECONNECT" {
				prefix = p
			}
			t.Setenv(prefix+"_INITIAL", "25ms")
			t.Setenv(prefix+"_MAX", "100ms")
			t.Setenv(prefix+"_MULTIPLIER", "1.5")
			t.Setenv(p+"_JITTER_PERCENT", "0")
			if p != "WORKER_RECONNECT" {
				t.Setenv(p+"_MAX_ATTEMPTS", "9")
			}
			cfg, err := LoadRuntime()
			if err != nil {
				t.Fatal(err)
			}
			j := cfg.Jobs
			policy := j.PushPolicy
			switch p {
			case "PUBLISH":
				policy = j.PublishPolicy
			case "WORKER_RECONNECT":
				policy = j.Reconnect
			case "EMAIL":
				policy = j.EmailPolicy
			case "DELIVERY":
				if j.EmailPolicy != policy {
					t.Fatal("did not inherit shared defaults")
				}
			}
			if policy.Delay(1) != 25*time.Millisecond || policy.Delay(2) != 37500*time.Microsecond || policy.Delay(1000000) != 100*time.Millisecond || (p != "WORKER_RECONNECT" && policy.Attempts != 9) {
				t.Fatal("unexpected policy", policy)
			}
		})
	}
}
func TestRuntimeProviderCredentials(t *testing.T) {
	runtimeFixture(t)
	t.Setenv("REAL_PROVIDERS_ENABLED", "true")
	t.Setenv("FAKE_PROVIDERS", "false")
	t.Setenv("ONESIGNAL_APP_ID", "00000000-0000-4000-8000-000000000001")
	t.Setenv("ONESIGNAL_API_KEY", "test")
	t.Setenv("SMTP_USERNAME", "fixture")
	if err := os.WriteFile(".env", []byte("SMTP_PASSWORD='demo # secret' # inline\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadRuntime()
	if err != nil || cfg.Providers.SMTP.Password != "demo # secret" {
		t.Fatal("quoted password not preserved", err)
	}
}
