package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"notification-service/internal/fault"
	"notification-service/internal/notification/domain"
	"regexp"
	"time"
)

type SendRequest struct {
	Channel, Key, Notification, Recipient, Email, Subject, Body string
	FirstAttempt                                                time.Time
}
type Sender interface {
	Send(context.Context, SendRequest) domain.Result
}
type Attempt struct {
	SendRequest
	ID, Token               string
	Number, ReplayLimit     int
	Deadline, AcceptedAt    time.Time
	Interrupted, Unreadable bool
}

var ErrInvalidJob = errors.New("job does not match outbox")
var ErrBusy = errors.New("delivery leased or scheduled")
var ErrDeferred = errors.New("channel moved to a later event")

type DeliveryStore interface {
	CanConsume(context.Context) bool
	ResolveIfComplete(context.Context, Event) error
	Next(context.Context, Event, time.Duration) (*Attempt, error)
	Complete(context.Context, Attempt, domain.Result, string, time.Duration) error
	Quarantine(context.Context, string, string) error
}

// LoopControl separates stopping intake from cancelling an admitted operation.
type LoopControl struct {
	Drain       <-chan struct{}
	OnOperation func(string, time.Duration)
}

func (l LoopControl) operation(name string, budget time.Duration) {
	if l.OnOperation != nil {
		l.OnOperation(name, budget)
	}
}
func (l LoopControl) draining() bool {
	select {
	case <-l.Drain:
		return true
	default:
		return false
	}
}

type Deliverer struct {
	LoopControl
	PushPolicy, EmailPolicy domain.Retry
	Replay                  domain.ReplayPolicy
	Busy                    time.Duration
	Store                   DeliveryStore
	Sender                  Sender
	Lease, Push, Email      time.Duration
}

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func decode(body []byte, messageID string) (Event, bool) {
	var e Event
	if len(body) > 1024 || json.Unmarshal(body, &e) != nil {
		return e, false
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if token, _ := dec.Token(); token != json.Delim('{') {
		return e, false
	}
	required := map[string]bool{"version": true, "notification_id": true, "delivery_id": true, "event_id": true}
	for dec.More() {
		key, _ := dec.Token()
		name, _ := key.(string)
		if !required[name] {
			return e, false
		}
		delete(required, name)
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return e, false
		}
	}
	return e, len(required) == 0 && e.Version == 1 && e.ID == messageID && uuid.MatchString(e.ID) && uuid.MatchString(e.Notification) && (e.Delivery == nil || uuid.MatchString(*e.Delivery))
}

// Handle returns nil only after resolution or durable quarantine.
func (d Deliverer) Handle(ctx context.Context, body []byte, messageID string) error {
	e, valid := decode(body, messageID)
	bad := func(reason string) error {
		slog.ErrorContext(ctx, "quarantining job", "reason", reason)
		return d.Store.Quarantine(ctx, fmt.Sprintf("%x", sha256.Sum256(body)), reason)
	}
	if !valid {
		return bad("invalid_envelope")
	}
	for ctx.Err() == nil {
		if d.draining() {
			return d.Store.ResolveIfComplete(ctx, e)
		}
		d.operation("claim_delivery", 0)
		started := time.Now()
		a, err := d.Store.Next(ctx, e, d.Lease)
		if errors.Is(err, ErrDeferred) {
			continue // Resolve any remaining channel on this event before ACK.
		}
		if errors.Is(err, ErrInvalidJob) {
			return bad("unknown_or_mismatched_event")
		}
		if errors.Is(err, ErrBusy) {
			d.operation("lease_wait", d.Busy)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-d.Drain:
				return ErrBusy
			case <-time.After(d.Busy):
				continue
			}
		}
		if err != nil || a == nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if time.Since(started) >= d.Lease-max(d.Push, d.Email) {
			return ErrBusy
		}
		// A claim admitted before drain owns this channel only.
		fault.Point("delivery_claimed")
		r := d.submit(ctx, *a)
		if err = d.finish(ctx, *a, r); err != nil {
			return err
		}
	}
	return ctx.Err()
}
func (d Deliverer) submit(ctx context.Context, a Attempt) domain.Result {
	if a.Interrupted {
		return domain.Result{Outcome: domain.Uncertain, Code: "interrupted"}
	}
	if a.Unreadable {
		return domain.Result{Outcome: domain.Rejected, Code: "mailbox_unavailable", Hold: true}
	}
	timeout := d.Push
	if a.Channel == "email" {
		timeout = d.Email
	}
	d.operation(a.Channel, timeout)
	call, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fault.Point("before_provider")
	r := d.Sender.Send(call, a.SendRequest)
	fault.Point("accepted")
	if call.Err() != nil && r.Outcome == "" {
		return domain.Result{Outcome: domain.Uncertain, Code: "timeout"}
	}
	return r
}

// Interrupted attempts already have a durable attempt number. Never send them again directly.
func (d Deliverer) Interrupted(ctx context.Context, a Attempt) error {
	return d.finish(ctx, a, domain.Result{Outcome: domain.Uncertain, Code: "interrupted"})
}

func (d Deliverer) finish(ctx context.Context, a Attempt, r domain.Result) error {
	d.operation("save_result", 0)
	policy := d.PushPolicy
	if a.Channel == "email" {
		policy = d.EmailPolicy
		if r.Outcome == domain.Uncertain && d.Replay.HoldUncertainEmail {
			r.Hold = true
		}
	}
	limit := policy.Attempts
	if a.ReplayLimit > 0 {
		limit = a.ReplayLimit
	}
	status := r.Status(a.Number, limit)
	var delay time.Duration
	if status == "retry_wait" {
		delay = max(r.RetryAfter, policy.Delay(a.Number))
	}
	if err := d.Store.Complete(ctx, a, r, status, delay); err != nil {
		return err
	}
	if status == "retry_wait" {
		fault.Point("retry")
	}
	if a.Channel == "push" {
		fault.Point("between")
	}
	if status == "exhausted" || status == "held" {
		slog.ErrorContext(ctx, "delivery needs review", "delivery", a.ID, "channel", a.Channel, "status", status, "reason", r.Code)
	}
	return nil
}
