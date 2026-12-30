package worker

import (
	"context"
	"notification-service/internal/config"
	app "notification-service/internal/notification/application"
	"notification-service/internal/testkit"
	"testing"
	"time"
)

func (f *fakeOutbox) BeginPublish(context.Context, app.Claim) error { return nil }

type fakeOutbox struct {
	saved []string
	fail  bool
}

func (f *fakeOutbox) ClaimEvents(context.Context, int, time.Duration) ([]app.Claim, error) {
	return []app.Claim{{Attempt: 1}, {Attempt: 1}}, nil
}
func (f *fakeOutbox) FinishPublish(_ context.Context, _ app.Claim, code string, delay time.Duration) error {
	if f.fail {
		return context.DeadlineExceeded
	}
	if code == "timeout" && delay <= 0 {
		panic("missing retry delay")
	}
	f.saved = append(f.saved, code)
	return nil
}

type publishFunc func() string

func (f publishFunc) Publish(context.Context, app.Event) string { return f() }
func publishBatch(ctx context.Context, j config.Jobs, store app.Outbox, s app.Publisher, margin time.Duration) bool {
	return (Loop{Intake: ctx, DBTimeout: margin}).publishBatch(context.WithoutCancel(ctx), j, store, s)
}

func TestBatchRecovery(t *testing.T) {
	testkit.Clean()
	j, err := config.LoadJobs(config.Config{Development: true, Readiness: config.Readiness{RabbitMQURL: "amqp://localhost/"}}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Run("hold at budget without sending", func(t *testing.T) {
		limited := j
		limited.PublishPolicy.Attempts = 1
		store := new(fakeOutbox)
		publishBatch(t.Context(), limited, store, publishFunc(func() string { t.Fatal("sent past cap"); return "" }), time.Second)
		if len(store.saved) != 2 || store.saved[0] != "attempts_exhausted" {
			t.Fatal(store.saved)
		}
	})
	t.Run("shutdown releases unstarted jobs", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		store := new(fakeOutbox)
		publishBatch(ctx, j, store, publishFunc(func() string { cancel(); return "" }), time.Second)
		if len(store.saved) != 2 || store.saved[0] != "" || store.saved[1] != "unstarted" {
			t.Fatal(store.saved)
		}
	})
	t.Run("timeout discards session", func(t *testing.T) {
		store := new(fakeOutbox)
		if publishBatch(t.Context(), j, store, publishFunc(func() string { return "timeout" }), time.Second) || len(store.saved) != 2 || store.saved[0] != "timeout" || store.saved[1] != "unstarted" {
			t.Fatal(store.saved)
		}
	})
	t.Run("storage outage stops further sends", func(t *testing.T) {
		store := &fakeOutbox{fail: true}
		calls := 0
		if publishBatch(t.Context(), j, store, publishFunc(func() string { calls++; return "" }), time.Second) || calls != 1 {
			t.Fatal(calls)
		}
	})
}
