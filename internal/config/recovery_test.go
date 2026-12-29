package config

import (
	"os"
	"testing"
	"time"
)

func TestRecoveryDefaultsAndDotenv(t *testing.T) {
	runtimeFixture(t)
	r, err := LoadRuntime()
	if err != nil {
		t.Fatal(err)
	}
	p, s := r.Jobs.Replay, r.Jobs.Recovery
	if p.PushAge != 24*time.Hour || p.EmailAge != 24*time.Hour || p.Additional != 3 || p.HoldUncertainEmail || !s.Enabled || !s.DLQ || s.Interval != time.Minute || s.Idle != 5*time.Minute || s.Batch != 50 || s.Cooldown != 5*time.Minute || s.Limit != 3 {
		t.Fatal(p, s)
	}
	if _, _, _, err = LoadReplay(); err == nil {
		t.Fatal("inherited service credentials")
	}
	if err = os.WriteFile(".env", []byte(`REPLAY_DATABASE_URL=postgres://unused/operator
PUSH_REPLAY_MAX_AGE=48h
EMAIL_REPLAY_MAX_AGE=72h
REPLAY_ADDITIONAL_ATTEMPTS=5
EMAIL_RETRY_UNCERTAIN=false
RECOVERY_ENABLED=false
DLQ_AUTO_REPLAY_ENABLED=false
RECOVERY_BATCH_SIZE=10
RECOVERY_MAX_ATTEMPTS=2
RECOVERY_SCAN_INTERVAL=30s
RECOVERY_IDLE_THRESHOLD=3m
RECOVERY_COOLDOWN=10m
`), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = LoadRuntime()
	if err != nil {
		t.Fatal(err)
	}
	url, p, _, err := LoadReplay()
	s = r.Jobs.Recovery
	if err != nil || url != "postgres://unused/operator" || p != r.Jobs.Replay || p.PushAge != 48*time.Hour || p.EmailAge != 72*time.Hour || p.Additional != 5 || !p.HoldUncertainEmail || s.Enabled || s.DLQ || s.Batch != 10 || s.Limit != 2 || s.Interval != 30*time.Second || s.Idle != 3*time.Minute || s.Cooldown != 10*time.Minute {
		t.Fatal(err, p, s)
	}
}

func TestInvalidRecoveryPolicy(t *testing.T) {
	runtimeFixture(t)
	for k, v := range map[string]string{"PUSH_REPLAY_MAX_AGE": "-1h", "EMAIL_REPLAY_MAX_AGE": "0s", "RECOVERY_SCAN_INTERVAL": "0", "RECOVERY_BATCH_SIZE": "1001", "RECOVERY_MAX_ATTEMPTS": "0", "REPLAY_ADDITIONAL_ATTEMPTS": "-1", "DLQ_AUTO_REPLAY_ENABLED": "bad", "EMAIL_RETRY_UNCERTAIN": "bad"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(k, v)
			if _, err := LoadRuntime(); err == nil {
				t.Fatal("invalid policy accepted")
			}
		})
	}
}
