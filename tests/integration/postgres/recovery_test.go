//go:build integration

package postgres_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	"notification-service/internal/postgres"
	"notification-service/internal/replay"
)

func TestRecovery(t *testing.T) {
	c, _, pool, keys := acceptanceFixture(t)
	c.migrate(t, "version 8", "up")
	db := c.connect(t, "postgres", "postgres")
	ctx := t.Context()
	store := postgres.NewAcceptance(pool, keys, 1<<30)
	store.Replay = domain.ReplayPolicy{PushAge: 24 * time.Hour, EmailAge: 24 * time.Hour, PushWindow: 696 * time.Hour}
	accept := app.Acceptor{Store: store}
	policy := domain.Retry{Attempts: 6, Initial: time.Second, Max: time.Minute, Factor: 2}
	d := app.Deliverer{Store: store, Lease: time.Minute, PushPolicy: policy, EmailPolicy: policy}
	r := app.Recovery{Store: store, Delivery: d, Policy: domain.Recovery{Idle: 5 * time.Minute, Cooldown: 5 * time.Minute, Limit: 3, Batch: 50}}
	current := func(t *testing.T, id string) app.Event {
		e := app.Event{Version: 1, Notification: id}
		if err := db.QueryRow(ctx, `SELECT e.event_id::text,e.delivery_id::text FROM notification.outbox_events e JOIN notification.deliveries d ON d.current_event_id=e.event_id WHERE d.notification_id=$1`, id).Scan(&e.ID, &e.Delivery); err != nil {
			t.Fatal(err)
		}
		return e
	}
	post := func(t *testing.T, key string) app.Event {
		id, err := accept.Accept(ctx, app.Request{Source: "okr", Key: key, Notification: domain.Notification{RecipientID: "001", Type: "okr.assigned", Subject: "Title", Body: "Body", Channels: []string{"push"}}})
		if err != nil {
			t.Fatal(err)
		}
		return current(t, id)
	}
	stale := func(t *testing.T, e app.Event) {
		sql(t, db, `UPDATE notification.outbox_events SET status='published',published_at=now()-interval '6 minutes',recovered_at=now()-interval '7 minutes',available_at=now()-interval '7 minutes' WHERE event_id=$1`, e.ID)
		sql(t, db, `UPDATE notification.deliveries SET updated_at=now()-interval '6 minutes',next_attempt_at=CASE WHEN status='retry_wait' THEN now()-interval '7 minutes' END WHERE current_event_id=$1`, e.ID)
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	e := post(t, "missing")
	stale(t, e)
	must(t, r.Scan(ctx, false))
	check(t, db, `SELECT resolved_at IS NULL FROM notification.outbox_events WHERE event_id=$1`, e.ID)
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- r.Scan(ctx, true) }()
	}
	for range 2 {
		must(t, <-results)
	}
	check(t, db, `SELECT count(*)=2 AND max(recovery_count)=1 FROM notification.outbox_events WHERE notification_id=$1`, e.Notification)
	t.Run("dead letters share budget and ignore duplicates", func(t *testing.T) {
		e := post(t, "budget")
		stale(t, e)
		must(t, r.Scan(ctx, true))
		for n := 1; n <= 3; n++ {
			job := current(t, e.Notification)
			stale(t, job)
			body, _ := json.Marshal(job)
			for range 2 {
				if err := r.Handle(ctx, body, job.ID); err != nil {
					t.Fatal(err)
				}
			}
		}
		check(t, db, `SELECT status='held' AND attempt_count=0 FROM notification.deliveries WHERE notification_id=$1`, e.Notification)
		check(t, db, `SELECT count(*)=4 AND max(recovery_count)=3 FROM notification.outbox_events WHERE notification_id=$1`, e.Notification)
	})
	t.Run("operator preview execution and quarantine", func(t *testing.T) {
		t.Chdir(t.TempDir())
		e := post(t, "publication-held")
		sql(t, db, `UPDATE notification.outbox_events SET status='held' WHERE event_id=$1`, e.ID)
		var id string
		must(t, db.QueryRow(ctx, `SELECT id::text FROM notification.deliveries WHERE notification_id=$1`, e.Notification).Scan(&id))
		t.Setenv("REPLAY_DATABASE_URL", c.url("notification_runtime", "postgres"))
		var out bytes.Buffer
		preview := []string{"preview", "--delivery-id", id}
		if replay.Run(ctx, preview, &out) == nil {
			t.Fatal("runtime could replay")
		}
		password := rand.Text()
		sql(t, db, "CREATE ROLE incident_operator LOGIN PASSWORD '"+password+"' IN ROLE notification_operator")
		t.Setenv("REPLAY_DATABASE_URL", strings.Replace(c.url("notification_runtime", "postgres"), "notification_runtime:"+c.runtime, "incident_operator:"+password, 1))
		must(t, replay.Run(ctx, preview, &out))
		_, flags, _ := strings.Cut(out.String(), "\n")
		args := strings.Fields(flags)
		if len(args) != 4 {
			t.Fatal("missing preview", out.String())
		}
		execute := append([]string{"execute", "--delivery-id", id, "--reason", "route fixed", "--confirm"}, args...)
		for range 2 {
			must(t, replay.Run(ctx, execute, &out))
		}
		check(t, db, `SELECT count(*)=1 AND min(operator_id)='incident_operator' AND min(additional_attempts)=3 FROM notification.replay_audit`)
		execute[4] = "other fault"
		if replay.Run(ctx, execute, &out) == nil {
			t.Fatal("allowed conflicting action")
		}
		check(t, db, `SELECT replay_limit=3 AND status='retry_wait' FROM notification.deliveries WHERE id=$1`, id)
		for n := 1; n <= 3; n++ {
			job := current(t, e.Notification)
			sql(t, db, `UPDATE notification.deliveries SET next_attempt_at=now() WHERE id=$1`, id)
			a, err := store.Next(ctx, job, time.Minute)
			must(t, err)
			if a == nil || a.Number != n || a.ReplayLimit != 3 {
				t.Fatalf("unexpected replay attempt %d", n)
			}
			must(t, d.Interrupted(ctx, *a))
		}
		check(t, db, `SELECT status='exhausted' AND attempt_count=3 FROM notification.deliveries WHERE id=$1`, id)
		out.Reset()
		must(t, replay.Run(ctx, preview, &out))
		_, flags, _ = strings.Cut(out.String(), "\n")
		next := append([]string{"execute", "--delivery-id", id, "--reason", "new approval", "--confirm"}, strings.Fields(flags)...)
		sql(t, db, `UPDATE notification.receipts SET accepted_at=now()-interval '24 hours' WHERE notification_id=$1`, e.Notification)
		if replay.Run(ctx, next, &out) == nil {
			t.Fatal("replayed after expiry")
		}
		check(t, db, `SELECT count(*)=1 FROM notification.replay_audit`)
		for range 2 {
			must(t, r.Handle(ctx, []byte("bad"), "bad"))
		}
		var key string
		must(t, db.QueryRow(ctx, "SELECT dedup_key FROM notification.quarantine").Scan(&key))
		for range 2 {
			sample, err := pool.Snapshot(ctx)
			if err != nil || sample.Replays != 1 || sample.Quarantine != 1 {
				t.Fatal("audit or quarantine sample mismatch", sample, err)
			}
		}
		must(t, replay.Run(ctx, []string{"inspect", "--key", key}, &out))
		if replay.Run(ctx, []string{"remove", "--key", key, "--reason", "inspected", "--confirm"}, &out) == nil {
			t.Fatal("removed unresolved record")
		}
		for _, op := range []string{"resolve", "remove"} {
			must(t, replay.Run(ctx, []string{op, "--key", key, "--reason", "reviewed", "--confirm"}, &out))
		}
		check(t, db, "SELECT count(*)=0 FROM notification.quarantine")
	})
	t.Run("cooldown survives recovery and old message redelivery", func(t *testing.T) {
		job := post(t, "cooldown")
		stale(t, job)
		must(t, r.Scan(ctx, true))
		next := current(t, job.Notification)
		sql(t, db, `UPDATE notification.outbox_events SET status='published',published_at=now() WHERE event_id=$1`, next.ID)
		body, _ := json.Marshal(next)
		must(t, r.Handle(ctx, body, next.ID))
		must(t, r.Handle(ctx, body, next.ID))
		check(t, db, `SELECT count(*)=1 AND min(available_at)>now()+interval '4 minutes' FROM notification.outbox_events WHERE notification_id=$1 AND recovery_count=2`, job.Notification)
	})
	t.Run("dead letter cannot replace a live publication", func(t *testing.T) {
		job := post(t, "publishing")
		sql(t, db, `UPDATE notification.outbox_events SET status='claimed',lease_token=gen_random_uuid(),lease_until=now()+interval '1 minute' WHERE event_id=$1`, job.ID)
		body, _ := json.Marshal(job)
		must(t, r.Handle(ctx, body, job.ID))
		check(t, db, `SELECT status='claimed' AND resolved_at IS NULL FROM notification.outbox_events WHERE event_id=$1`, job.ID)
	})
	t.Run("retry insert failure rolls back attempt settlement", func(t *testing.T) {
		job := post(t, "failed-retry")
		a, err := store.Next(ctx, job, time.Minute)
		must(t, err)
		// A conflicting origin forces the scoped event insert to fail.
		sql(t, db, `INSERT INTO notification.outbox_events(event_id,notification_id,delivery_id,origin_attempt_no)
 VALUES(gen_random_uuid(),$1,$2,1)`, job.Notification, a.ID)
		if err = d.Interrupted(ctx, *a); err == nil {
			t.Fatal("retry write failure was acknowledged")
		}
		check(t, db, `SELECT finished_at IS NULL FROM notification.delivery_attempts WHERE delivery_id=$1`, a.ID)
		check(t, db, `SELECT status='in_progress' AND current_event_id=$2 FROM notification.deliveries WHERE id=$1`, a.ID, job.ID)
	})
	t.Run("expired scheduled retry survives a restart without being sent", func(t *testing.T) {
		job := post(t, "late")
		a, err := store.Next(ctx, job, time.Minute)
		must(t, err)
		must(t, store.Complete(ctx, *a, domain.Result{Outcome: domain.Temporary}, "retry_wait", 0))
		sql(t, db, `UPDATE notification.receipts SET accepted_at=now()-interval '25 hours' WHERE notification_id=$1`, job.Notification)
		again := postgres.NewAcceptance(pool, keys, 1<<30)
		again.Replay = store.Replay
		if _, err = again.Next(ctx, current(t, job.Notification), time.Minute); err != app.ErrDeferred {
			t.Fatal(err)
		}
		check(t, db, `SELECT status='held' AND attempt_count=1 FROM notification.deliveries WHERE id=$1`, a.ID)
	})
	t.Run("expired retry cannot return through a dead letter", func(t *testing.T) {
		job := post(t, "dead-expired")
		a, err := store.Next(ctx, job, time.Minute)
		must(t, err)
		must(t, store.Complete(ctx, *a, domain.Result{Outcome: domain.Temporary}, "retry_wait", 0))
		sql(t, db, `UPDATE notification.receipts SET accepted_at=now()-interval '25 hours' WHERE notification_id=$1`, job.Notification)
		job = current(t, job.Notification)
		stale(t, job)
		body, _ := json.Marshal(job)
		must(t, r.Handle(ctx, body, job.ID))
		check(t, db, `SELECT status='held' AND last_error_code='replay_expired' AND attempt_count=1 FROM notification.deliveries WHERE id=$1`, a.ID)
	})
	t.Run("live lease and expired attempt", func(t *testing.T) {
		job := post(t, "interrupted")
		stale(t, job)
		a, err := store.Next(ctx, job, time.Minute)
		must(t, err)
		must(t, r.Scan(ctx, true))
		check(t, db, `SELECT lease_token=$1 FROM notification.deliveries WHERE id=$2`, a.Token, a.ID)
		sql(t, db, `UPDATE notification.deliveries SET lease_until=now()-interval '1 second' WHERE id=$1`, a.ID)
		must(t, r.Scan(ctx, false))
		check(t, db, `SELECT status='retry_wait' AND attempt_count=1 FROM notification.deliveries WHERE id=$1`, a.ID)
		check(t, db, `SELECT outcome='uncertain' FROM notification.delivery_attempts WHERE delivery_id=$1`, a.ID)
	})
	t.Run("initial send after expiry but no retry", func(t *testing.T) {
		job := post(t, "old")
		sql(t, db, `UPDATE notification.receipts SET accepted_at=now()-interval '25 hours' WHERE notification_id=$1`, job.Notification)
		a, err := store.Next(ctx, job, time.Minute)
		must(t, err)
		if a == nil || a.Number != 1 {
			t.Fatal("blocked initial send")
		}
		must(t, store.Complete(ctx, *a, domain.Result{Outcome: domain.Temporary}, "retry_wait", time.Minute))
		check(t, db, `SELECT status='held' AND last_error_code='replay_expired' FROM notification.deliveries WHERE id=$1`, a.ID)
	})
}
