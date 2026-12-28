package application

import (
	"context"

	"time"
)

type Event struct {
	Version      int     `json:"version"`
	ID           string  `json:"event_id"`
	Notification string  `json:"notification_id"`
	Delivery     *string `json:"delivery_id"`
}
type Claim struct {
	Event
	Token   string
	Attempt int
	Expired bool
	Age     time.Duration
}
type Outbox interface {
	BeginPublish(context.Context, Claim) error
	ClaimEvents(context.Context, int, time.Duration) ([]Claim, error)
	FinishPublish(context.Context, Claim, string, time.Duration) error
}
type Publisher interface {
	Publish(context.Context, Event) string
}
