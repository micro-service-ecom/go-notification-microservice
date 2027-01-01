package worker

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	app "notification-service/internal/notification/application"
)

type unavailableOutbox struct{ fakeOutbox }

func (*unavailableOutbox) ClaimEvents(context.Context, int, time.Duration) ([]app.Claim, error) {
	return nil, context.DeadlineExceeded
}

func TestFailedClaimStaysDegradedUntilPollSucceeds(t *testing.T) {
	var tracker health.Tracker
	l := Loop{Intake: t.Context(), Progress: tracker.Start("publisher", time.Second), DBTimeout: time.Second}
	j := config.Jobs{Lease: time.Minute, Interval: time.Second}
	for range 2 {
		if l.publishBatch(t.Context(), j, new(unavailableOutbox), nil) != waitForPoll {
			t.Fatal("database failure should retain broker connection")
		}
	}
	if s := tracker.Snapshot(); s.State != "degraded" || s.ConsecutiveFailures != 2 || s.NextRetry.IsZero() {
		t.Fatal(s)
	}
	l.publishBatch(t.Context(), j, new(fakeOutbox), publishFunc(func() string { return "" }))
	if s := tracker.Snapshot(); s.State != "healthy" || s.ConsecutiveFailures != 0 || s.LastSuccess.IsZero() {
		t.Fatal(s)
	}
	empty := &scriptedOutbox{claim: func(int) ([]app.Claim, error) { return nil, nil }}
	l.publishBatch(t.Context(), j, empty, nil)
	if s := tracker.Snapshot(); s.State != "idle" || s.Operation != "poll_wait" {
		t.Fatal(s)
	}
}

type slowCleanup struct{ fakeOutbox }

func (s *slowCleanup) FinishPublish(ctx context.Context, c app.Claim, code string, delay time.Duration) error {
	select {
	case <-time.After(3 * time.Second):
		return s.fakeOutbox.FinishPublish(ctx, c, code, delay)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestBatchSharesShutdownWriteDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		intake, stop := context.WithCancel(t.Context())
		defer stop()
		l := Loop{Intake: intake, DBTimeout: 4 * time.Second}
		j := config.Jobs{Lease: time.Minute, Confirm: time.Second, Shutdown: 5 * time.Second}
		store := new(slowCleanup)
		start := time.Now()
		action := l.publishBatch(t.Context(), j, store, publishFunc(func() string { stop(); return "" }))
		if action != reconnectPublisher || len(store.saved) != 1 || store.saved[0] != "" || time.Since(start) != j.Shutdown {
			t.Fatal(action, store.saved, time.Since(start))
		}
	})
}
