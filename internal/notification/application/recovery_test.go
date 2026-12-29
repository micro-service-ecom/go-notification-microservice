package application

import (
	"context"
	"errors"
	"notification-service/internal/notification/domain"
	"testing"
	"time"
)

type recordedOutcome struct {
	DeliveryStore
	status string
	delay  time.Duration
}

func (s *recordedOutcome) Complete(_ context.Context, _ Attempt, _ domain.Result, status string, delay time.Duration) error {
	s.status = status
	s.delay = delay
	return nil
}
func TestUncertainEmailAndReplayGrant(t *testing.T) {
	s := &recordedOutcome{}
	d := Deliverer{Store: s, EmailPolicy: domain.Retry{Attempts: 6, Initial: time.Second, Max: time.Minute, Factor: 2}}
	a := Attempt{SendRequest: SendRequest{Channel: "email"}, Number: 6}
	for _, tc := range []struct {
		n, limit int
		hold     bool
		want     string
	}{
		{6, 0, false, "exhausted"}, {7, 9, true, "held"}, {7, 9, false, "retry_wait"}, {8, 9, false, "retry_wait"}, {9, 9, false, "exhausted"},
	} {
		a.Number = tc.n
		a.ReplayLimit = tc.limit
		d.Replay.HoldUncertainEmail = tc.hold
		if err := d.finish(t.Context(), a, domain.Result{Outcome: domain.Uncertain, RetryAfter: 120 * time.Second}); err != nil || s.status != tc.want || tc.want == "retry_wait" && s.delay != 120*time.Second {
			t.Fatal(tc, s.status, err)
		}
	}
}

type unavailableQuarantine struct{ RecoveryStore }

func (unavailableQuarantine) Quarantine(context.Context, string, string) error {
	return errors.New("offline")
}
func TestDeadLetterCannotAckWithoutQuarantine(t *testing.T) {
	r := Recovery{Store: unavailableQuarantine{}}
	if r.Handle(t.Context(), []byte("{}"), "") == nil {
		t.Fatal("lost malformed message")
	}
}
