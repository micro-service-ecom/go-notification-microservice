package application

import (
	"context"
	"encoding/json"
	"notification-service/internal/notification/domain"
	"testing"
	"time"
)

type acceptedAtDeadline struct{}

func (acceptedAtDeadline) Send(ctx context.Context, _ SendRequest) domain.Result {
	<-ctx.Done()
	return domain.Result{Outcome: domain.Accepted}
}

func TestConfirmedAcceptanceSurvivesCleanupTimeout(t *testing.T) {
	d := Deliverer{Sender: acceptedAtDeadline{}, Email: time.Millisecond}
	r := d.submit(t.Context(), Attempt{SendRequest: SendRequest{Channel: "email"}})
	if r.Outcome != domain.Accepted {
		t.Fatal("worker would resubmit accepted email")
	}
}

func TestJobIdentity(t *testing.T) {
	id := "d4011040-46a7-4905-8cc7-1f539c56acb3"
	e := Event{Version: 1, ID: id, Notification: id}
	body, _ := json.Marshal(e)
	if _, ok := decode(body, id); !ok {
		t.Fatal("valid job rejected")
	}
	if _, ok := decode(body, "other"); ok {
		t.Fatal("wrong message ID accepted")
	}
	for _, bad := range []string{"null", "{}", string(body[:len(body)-1]) + ",\"version\":1}", string(body[:len(body)-1]) + ",\"email\":\"secret\"}"} {
		if _, ok := decode([]byte(bad), id); ok {
			t.Fatal("invalid job accepted")
		}
	}
}
func TestDeliveryDecisions(t *testing.T) {
	for _, outcome := range []domain.Outcome{domain.Temporary, domain.Uncertain} {
		r := domain.Result{Outcome: outcome}
		if r.Status(5, 6) != "retry_wait" || r.Status(6, 6) != "exhausted" {
			t.Fatal(outcome)
		}
	}
	for i, seconds := range []int{5, 10, 20, 40, 60, 60} {
		d := (domain.Retry{Initial: 5 * time.Second, Max: time.Minute, Factor: 2, Jitter: 20}).Delay(i + 1)
		minDelay := time.Duration(seconds) * time.Second
		if d < minDelay || d > min(minDelay*6/5, time.Minute) {
			t.Fatal(i, d)
		}
	}
}
