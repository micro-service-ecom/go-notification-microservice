package worker

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"notification-service/internal/config"
	app "notification-service/internal/notification/application"
	"notification-service/internal/testkit"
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
func publishBatch(ctx context.Context, j config.Jobs, store app.Outbox, s app.Publisher, margin time.Duration) publishAction {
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
		if publishBatch(t.Context(), j, store, publishFunc(func() string { return "timeout" }), time.Second) != reconnectPublisher || len(store.saved) != 2 || store.saved[0] != "timeout" || store.saved[1] != "unstarted" {
			t.Fatal(store.saved)
		}
	})
	t.Run("storage outage stops further sends", func(t *testing.T) {
		store := &fakeOutbox{fail: true}
		calls := 0
		if publishBatch(t.Context(), j, store, publishFunc(func() string { calls++; return "" }), time.Second) != reconnectPublisher || calls != 1 {
			t.Fatal(calls)
		}
	})
}

type scriptedOutbox struct {
	fakeOutbox
	claim func(int) ([]app.Claim, error)
}

func (s *scriptedOutbox) ClaimEvents(_ context.Context, limit int, _ time.Duration) ([]app.Claim, error) {
	return s.claim(limit)
}

func TestPublisherDrainsDueWorkThenWaitsOnEmptyAndFailedClaims(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		j := config.Jobs{Batch: 50, Lease: time.Minute, Confirm: 5 * time.Second, Interval: time.Second}
		start := time.Now()
		store := new(scriptedOutbox)
		claims := 0
		store.claim = func(limit int) ([]app.Claim, error) {
			claims++
			if limit != j.Batch {
				t.Fatalf("claim limit %d", limit)
			}
			switch claims {
			case 1:
				return make([]app.Claim, limit), nil
			case 2:
				return []app.Claim{{}}, nil
			case 3:
				if len(store.saved) != 51 || time.Since(start) != 0 {
					t.Fatal("delayed full or partial batch", len(store.saved), time.Since(start))
				}
				return nil, nil
			case 4:
				if time.Since(start) != j.Interval {
					t.Fatal("incorrect idle wait", time.Since(start))
				}
				return nil, errors.New("database unavailable")
			default:
				cancel()
				return nil, nil
			}
		}
		failures := 1
		loop := Loop{Intake: ctx, DBTimeout: time.Second}
		loop.pollOutbox(ctx, j, store, publishFunc(func() string { return "" }), nil, &failures)
		if claims != 5 || time.Since(start) != 2*j.Interval || failures != 0 {
			t.Fatal("incorrect claim retry", claims, time.Since(start), failures)
		}
	})
}

func TestPublisherChecksBrokerBeforeImmediateClaim(t *testing.T) {
	closed := make(chan *amqp.Error)
	store := new(fakeOutbox)
	loop := Loop{Intake: t.Context(), DBTimeout: time.Second}
	j := config.Jobs{Batch: 2, Lease: time.Minute, Confirm: time.Second, Interval: time.Second}
	calls := 0
	loop.pollOutbox(t.Context(), j, store, publishFunc(func() string {
		calls++
		if calls == 2 {
			close(closed)
		}
		if calls > 2 {
			t.Fatal("published on a closed session")
		}
		return ""
	}), closed, new(int))
	if calls != 2 || len(store.saved) != 2 {
		t.Fatal(calls, store.saved)
	}
}

func TestPublisherWaitsWhenLeaseCannotCoverConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := new(fakeOutbox)
		j := config.Jobs{Lease: 8 * time.Second, Confirm: 5 * time.Second, Interval: time.Second}
		action := publishBatch(t.Context(), j, store, publishFunc(func() string {
			time.Sleep(3 * time.Second)
			return ""
		}), time.Second)
		if action != waitForPoll || len(store.saved) != 2 || store.saved[0] != "" || store.saved[1] != "unstarted" {
			t.Fatal(action, store.saved)
		}
	})
}
