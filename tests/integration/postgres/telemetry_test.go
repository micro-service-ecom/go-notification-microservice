//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	"notification-service/internal/postgres"
	"slices"
	"testing"
)

func TestTelemetryCommitAndBacklog(t *testing.T) {
	c, _, pool, keys := acceptanceFixture(t)
	c.migrate(t, "version 8", "up")
	db := c.connect(t, "postgres", "postgres")
	ctx := t.Context()
	var results []string
	service := application.Acceptor{Store: postgres.NewAcceptance(pool, keys, 1<<30), Observe: func(ctx context.Context) (context.Context, func(string)) {
		return ctx, func(s string) { results = append(results, s) }
	}}
	req := application.Request{Source: "test", Key: "one", Notification: domain.Notification{RecipientID: "test", Subject: "Test", Type: "test.job", Body: "hello", Channels: []string{"push"}}}
	for range 2 {
		if _, err := service.Accept(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	req.Notification.Subject = "changed"
	if _, err := service.Accept(ctx, req); !errors.Is(err, application.ErrConflict) {
		t.Fatal(err)
	}
	if !slices.Equal(results, []string{"new", "replay", "conflict"}) {
		t.Fatal(results)
	}
	check := func(due, scheduled, expired int64, minAge float64) {
		t.Helper()
		s, err := pool.Snapshot(ctx)
		if err != nil || s.Pending != due || s.Scheduled != scheduled || s.Expired != expired || s.Age < minAge || minAge == 0 && s.Age != 0 {
			t.Fatal(s, err)
		}
	}
	update := func(set string) {
		if _, err := db.Exec(ctx, "UPDATE notification.outbox_events SET "+set); err != nil {
			t.Fatal(err)
		}
	}
	update("available_at=now()+interval '1 hour'")
	check(0, 1, 0, 0)
	update("available_at=now()-interval '20 seconds'")
	check(1, 0, 0, 20)
	update("status='claimed',lease_token=gen_random_uuid(),lease_until=now()-interval '3 seconds'")
	check(0, 0, 1, 3)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err := pool.Snapshot(cancelled); err == nil {
		t.Fatal("failed sample reported as empty")
	}
}
