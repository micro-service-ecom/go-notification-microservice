package application

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"notification-service/internal/notification/domain"
)

type RecoveryStore interface {
	CanConsume(context.Context) bool
	Quarantine(context.Context, string, string) error
	Candidates(context.Context, domain.Recovery, bool) ([]Event, error)
	ClaimInterrupted(context.Context, Event, time.Duration) (*Attempt, error)
	Recover(context.Context, Event, domain.Recovery, bool) error
}

type Recovery struct {
	Store    RecoveryStore
	Policy   domain.Recovery
	Delivery Deliverer
}

func (r Recovery) Scan(ctx context.Context, quiet bool) error {
	r.Delivery.operation("candidates", 0)
	events, err := r.Store.Candidates(ctx, r.Policy, quiet)
	if err != nil {
		return err
	}
	var failures error
	for _, e := range events {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if r.Delivery.draining() {
			return nil
		}
		if err := r.reconcile(ctx, e, false, quiet); err != nil {
			slog.WarnContext(ctx, "recovery skipped", "event", e.ID)
			failures = err
		}
	}
	return failures
}

func (r Recovery) reconcile(ctx context.Context, e Event, dead, quiet bool) error {
	r.Delivery.operation("reconcile", 0)
	a, err := r.Store.ClaimInterrupted(ctx, e, r.Delivery.Lease)
	if err != nil {
		return err
	}
	if a != nil {
		if err = r.Delivery.Interrupted(ctx, *a); err != nil {
			return err
		}
	}
	if !quiet {
		return nil
	}
	r.Delivery.operation("recover", 0)
	return r.Store.Recover(ctx, e, r.Policy, dead)
}

func (r Recovery) Handle(ctx context.Context, body []byte, id string) error {
	e, valid := decode(body, id)
	if valid {
		err := r.reconcile(ctx, e, true, true)
		if !errors.Is(err, ErrInvalidJob) {
			return err
		}
	}
	slog.WarnContext(ctx, "quarantining invalid dead letter")
	return r.Store.Quarantine(ctx, fmt.Sprintf("%x", sha256.Sum256(body)), "invalid_dead_letter")
}
