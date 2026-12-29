//go:build integration

package postgres_test

import (
	"encoding/json"
	"testing"
	"time"

	"notification-service/internal/delivery"
	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	"notification-service/internal/postgres"
)

func TestProviderPacingAndRetryIdentity(t *testing.T) {
	c, _, pool, keys := acceptanceFixture(t)
	c.migrate(t, "version 8", "up")
	db := c.connect(t, "postgres", "postgres")
	ctx := t.Context()
	store := postgres.NewAcceptance(pool, keys, 1<<30)
	accept := app.Acceptor{Store: store}
	post := func(key string) app.Event {
		address := "subscriber@example.org"
		id, err := accept.Accept(ctx, app.Request{Source: "okr", Key: key, Notification: domain.Notification{RecipientID: "001", Type: "okr.assigned", Subject: "Title", Body: "Body", Email: &address, Channels: []string{"push", "email"}}})
		if err != nil {
			t.Fatal(err)
		}
		event := app.Event{Notification: id, Version: 1}
		if err = db.QueryRow(ctx, "SELECT event_id::text FROM notification.outbox_events WHERE notification_id=$1", id).Scan(&event.ID); err != nil {
			t.Fatal(err)
		}
		return event
	}
	first, second := post("one"), post("two")
	p := postgres.PacedDeliveries{Acceptance: store, PushInterval: time.Minute, EmailInterval: time.Minute}
	other := p
	other.Acceptance = postgres.NewAcceptance(pool, keys, 1<<30)
	if !p.CanConsume(ctx) {
		t.Fatal("provider limits unavailable")
	}
	a, err := p.Next(ctx, first, time.Minute)
	if err != nil || a == nil || a.Channel != "push" || a.FirstAttempt.IsZero() {
		t.Fatal(err)
	}
	if err = p.Complete(ctx, *a, domain.Result{Outcome: domain.Temporary, RetryAfter: 2 * time.Minute}, "retry_wait", 2*time.Minute); err != nil {
		t.Fatal(err)
	}
	check(t, db, "SELECT next_allowed>now()+interval '110 seconds' FROM notification.provider_limits WHERE channel='push'")
	channels := delivery.Channels{Push: delivery.Fake{Push: domain.Rejected}, Email: delivery.Fake{}}
	d := app.Deliverer{Store: other, Sender: channels, PushPolicy: domain.Retry{Attempts: 6, Initial: 5 * time.Second, Max: time.Minute, Factor: 2, Jitter: 20}, EmailPolicy: domain.Retry{Attempts: 6, Initial: 5 * time.Second, Max: time.Minute, Factor: 2, Jitter: 20}, Busy: time.Second, Lease: time.Minute, Push: time.Second, Email: time.Second}
	body, _ := json.Marshal(second)
	for range 2 {
		if err = d.Handle(ctx, body, second.ID); err != nil {
			t.Fatal(err)
		}
	}
	check(t, db, `SELECT status='accepted' AND attempt_count=1 FROM notification.deliveries WHERE notification_id=$1 AND channel='email'`, second.Notification)
	check(t, db, `SELECT d.status='retry_wait' AND d.attempt_count=0 AND e.available_at=d.next_attempt_at AND e.origin_attempt_no IS NULL AND e.delivery_id=d.id
 FROM notification.deliveries d JOIN notification.outbox_events e ON d.current_event_id=e.event_id WHERE d.notification_id=$1 AND d.channel='push'`, second.Notification)
	check(t, db, `SELECT count(*)=2 FROM notification.outbox_events WHERE notification_id=$1`, second.Notification)
	check(t, db, `SELECT resolved_at IS NOT NULL FROM notification.outbox_events WHERE event_id=$1`, second.ID)
	check(t, db, `SELECT read_at IS NULL FROM notification.notifications WHERE id=$1`, second.Notification)
	// A fresh push cannot take the old reservation. Resolve the earlier event
	// with a permanent push rejection and verify email stays accepted.
	sql(t, db, "UPDATE notification.provider_limits SET next_allowed=now() WHERE channel='push'")
	third := post("three")
	if _, err = p.Next(ctx, third, time.Minute); err != app.ErrDeferred {
		t.Fatal("reservation bypassed", err)
	}
	var deliveryID string
	reserved := app.Event{Version: 1, Notification: second.Notification, Delivery: &deliveryID}
	if err = db.QueryRow(ctx, "SELECT id::text,current_event_id::text FROM notification.deliveries WHERE notification_id=$1 AND channel='push'", second.Notification).Scan(&deliveryID, &reserved.ID); err != nil {
		t.Fatal(err)
	}
	sql(t, db, "UPDATE notification.deliveries SET next_attempt_at=now() WHERE id=$1", deliveryID)
	body, _ = json.Marshal(reserved)
	if err = d.Handle(ctx, body, reserved.ID); err != nil {
		t.Fatal(err)
	}
	check(t, db, "SELECT status='rejected' AND attempt_count=1 FROM notification.deliveries WHERE id=$1", deliveryID)
	check(t, db, "SELECT status='accepted' AND attempt_count=1 FROM notification.deliveries WHERE notification_id=$1 AND channel='email'", second.Notification)
	// Advance the fixture past the retry without sleeping for a provider cooldown.
	sql(t, db, "UPDATE notification.provider_limits SET next_allowed=now(),next_slot=now()")
	sql(t, db, "UPDATE notification.deliveries SET next_attempt_at=now() WHERE id=$1", a.ID)
	retry := app.Event{Version: 1, Notification: first.Notification, Delivery: &a.ID}
	if err = db.QueryRow(ctx, "SELECT current_event_id::text FROM notification.deliveries WHERE id=$1", a.ID).Scan(&retry.ID); err != nil {
		t.Fatal(err)
	}
	b, err := other.Next(ctx, retry, time.Minute)
	if err != nil || b == nil || b.Number != 2 || b.Key != a.Key || !b.FirstAttempt.Equal(a.FirstAttempt) {
		t.Fatal("retry lost original identity or time", err)
	}
}

func TestPublicationAttemptAccounting(t *testing.T) {
	c, _, pool, keys := acceptanceFixture(t)
	c.migrate(t, "version 8", "up")
	db := c.connect(t, "postgres", "postgres")
	ctx := t.Context()
	accept := app.Acceptor{Store: postgres.NewAcceptance(pool, keys, 1<<30)}
	id, err := accept.Accept(ctx, app.Request{Source: "okr", Key: "held", Notification: domain.Notification{RecipientID: "test", Type: "okr.assigned", Subject: "Title", Body: "test", Channels: []string{"push"}}})
	if err != nil {
		t.Fatal(err)
	}
	claim := func() app.Claim {
		rows, err := pool.ClaimEvents(ctx, 1, time.Minute)
		if err != nil || len(rows) != 1 || rows[0].Attempt != 0 {
			t.Fatal("claim consumed a submission", err)
		}
		return rows[0]
	}
	old := claim()
	if err = pool.FinishPublish(ctx, old, "unstarted", 0); err != nil {
		t.Fatal(err)
	}
	current := claim()
	if pool.BeginPublish(ctx, old) == nil {
		t.Fatal("accepted stale writer")
	}
	if err = pool.BeginPublish(ctx, current); err != nil {
		t.Fatal(err)
	}
	if pool.BeginPublish(ctx, current) == nil {
		t.Fatal("double charge")
	}
	if err = pool.FinishPublish(ctx, current, "attempts_exhausted", 0); err != nil {
		t.Fatal(err)
	}
	check(t, db, "SELECT status='held' AND attempt_count=1 AND resolved_at IS NULL FROM notification.outbox_events WHERE notification_id=$1", id)
	if rows, err := pool.ClaimEvents(ctx, 1, time.Minute); err != nil || len(rows) != 0 {
		t.Fatal("held job reclaimed", err)
	}
	c.migrate(t, "version 7", "down")
	c.migrate(t, "version 6", "down")
	check(t, db, "SELECT status='pending' AND attempt_count=1 FROM notification.outbox_events WHERE notification_id=$1", id)
}
