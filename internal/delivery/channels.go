package delivery

import (
	"context"

	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
)

type Channels struct {
	Push, Email app.Sender
}

func (c Channels) Send(ctx context.Context, r app.SendRequest) domain.Result {
	switch r.Channel {
	case "push":
		return c.Push.Send(ctx, r)
	case "email":
		return c.Email.Send(ctx, r)
	default:
		return domain.Result{Outcome: domain.Rejected, Code: "invalid_channel", Hold: true}
	}
}
