package config

import (
	"notification-service/internal/testkit"
	"testing"
	"time"
)

func TestJobSettings(t *testing.T) {
	testkit.Clean()
	t.Chdir(t.TempDir())
	cfg := Config{Readiness: Readiness{RabbitMQURL: "amqp://localhost/"}}
	t.Setenv("FAKE_PROVIDERS", "")
	j, err := LoadJobs(cfg, 5*time.Second)
	if err != nil || j.Fake || j.Workers != 4 || j.Prefetch != 1 {
		t.Fatal(err)
	}
	t.Setenv("FAKE_PROVIDERS", "true")
	if _, err = LoadJobs(cfg, time.Second); err == nil {
		t.Fatal("production accepted fake senders")
	}
	cfg.Development = true
	if j, err = LoadJobs(cfg, time.Second); err != nil || !j.Fake {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"WORKER_COUNT": "0", "DELIVERY_LEASE": "30s", "PUBLISH_LEASE": "4s", "QUEUE_CAPACITY": "-1"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := LoadJobs(cfg, time.Second); err == nil {
				t.Fatal("invalid setting accepted")
			}
		})
	}
}

func TestPublisherBatchDefaultAndOverride(t *testing.T) {
	runtimeFixture(t)
	for _, tc := range []struct {
		value string
		want  int
	}{{"", 50}, {"10", 10}, {"1000", 1000}} {
		t.Setenv("PUBLISH_BATCH", tc.value)
		cfg, err := LoadRuntime()
		if err != nil || cfg.Jobs.Batch != tc.want || cfg.Jobs.Interval != time.Second {
			t.Fatalf("PUBLISH_BATCH=%q: batch=%d interval=%s err=%v", tc.value, cfg.Jobs.Batch, cfg.Jobs.Interval, err)
		}
	}
}
