package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"notification-service/internal/notification/domain"
)

type drainStore struct {
	DeliveryStore
	claims, saved, checks int
	pending               bool
	saveErr               error
}

type drainingRecovery struct {
	RecoveryStore
	stop              context.CancelFunc
	claims, completed int
}

func (s *drainingRecovery) Candidates(context.Context, domain.Recovery, bool) ([]Event, error) {
	return []Event{{ID: "first"}, {ID: "second"}}, nil
}
func (s *drainingRecovery) ClaimInterrupted(context.Context, Event, time.Duration) (*Attempt, error) {
	s.claims++
	s.stop()
	return nil, nil
}
func (s *drainingRecovery) Recover(ctx context.Context, _ Event, _ domain.Recovery, _ bool) error {
	s.completed++
	return ctx.Err()
}

func TestRecoveryDrainFinishesCurrentCandidateOnly(t *testing.T) {
	intake, stop := context.WithCancel(t.Context())
	defer stop()
	store := &drainingRecovery{stop: stop}
	r := Recovery{Store: store, Delivery: Deliverer{LoopControl: LoopControl{Drain: intake.Done()}}}
	if err := r.Scan(t.Context(), true); err != nil || store.claims != 1 || store.completed != 1 {
		t.Fatal(err, store.claims, store.completed)
	}
}

func (s *drainStore) Next(context.Context, Event, time.Duration) (*Attempt, error) {
	s.claims++
	return &Attempt{SendRequest: SendRequest{Channel: "push"}, Number: 1}, nil
}
func (s *drainStore) Complete(context.Context, Attempt, domain.Result, string, time.Duration) error {
	s.saved++
	return s.saveErr
}
func (s *drainStore) ResolveIfComplete(context.Context, Event) error {
	s.checks++
	if s.pending {
		return ErrBusy
	}
	return nil
}

type drainSender struct{ stop context.CancelFunc }

func (s drainSender) Send(ctx context.Context, r SendRequest) domain.Result {
	s.stop()
	return domain.Result{Outcome: domain.Accepted}
}

func TestDrainFinishesOnlyAdmittedChannel(t *testing.T) {
	id := "d4011040-46a7-4905-8cc7-1f539c56acb3"
	b, _ := json.Marshal(Event{Version: 1, ID: id, Notification: id})
	for _, tc := range []struct {
		name    string
		pending bool
		failure error
		ack     bool
	}{
		{"remaining email", true, nil, false}, {"last channel", false, nil, true}, {"write failed", false, errors.New("offline"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			intake, stop := context.WithCancel(t.Context())
			defer stop()
			store := &drainStore{pending: tc.pending, saveErr: tc.failure}
			d := Deliverer{LoopControl: LoopControl{Drain: intake.Done()}, Store: store, Sender: drainSender{stop}, Lease: time.Minute, Push: time.Second}
			err := d.Handle(t.Context(), b, id)
			if (err == nil) != tc.ack || store.claims != 1 || store.saved != 1 || (store.checks == 1) != (tc.failure == nil) {
				t.Fatal(err, store)
			}
		})
	}
}
