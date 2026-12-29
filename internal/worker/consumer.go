package worker

import (
	"context"
	"log/slog"
	"notification-service/internal/config"
	"notification-service/internal/fault"
	app "notification-service/internal/notification/application"
	"notification-service/internal/rabbitmq"
)

func Consume(ctx context.Context, j config.Jobs, d app.Deliverer) {
	consumeQueue(ctx, j, rabbitmq.Queue, d.Store.CanConsume, d.Handle)
}

func Recover(ctx context.Context, j config.Jobs, r app.Recovery) {
	for wait(ctx, j.Recovery.Interval) {
		if err := r.Scan(ctx, rabbitmq.QueueQuiet(ctx, j)); err != nil && ctx.Err() == nil {
			slog.Warn("recovery scan failed")
		}
	}
}

func DeadLetters(ctx context.Context, j config.Jobs, r app.Recovery) {
	consumeQueue(ctx, j, rabbitmq.DeadQueue, r.Store.CanConsume, r.Handle)
}

func consumeQueue(ctx context.Context, j config.Jobs, queue string, ready func(context.Context) bool, handle func(context.Context, []byte, string) error) {
	for failures := 1; ctx.Err() == nil; failures++ {
		if !ready(ctx) {
			slog.Warn("consumer waiting for writable storage")
			wait(ctx, j.Reconnect.Delay(failures))
			continue
		}
		session, err := rabbitmq.Open(ctx, j, false)
		if err == nil {
			stop := session.InterruptOnCancel(ctx)
			messages, err := session.ConsumeQueue(ctx, queue)
			if err == nil {
			loop:
				for ctx.Err() == nil {
					select {
					case <-ctx.Done():
						break loop
					case m, ok := <-messages:
						if !ok || ctx.Err() != nil {
							break loop
						}
						fault.Point("received")
						if err = handle(ctx, m.Body, m.MessageId); err != nil {
							break loop
						}
						fault.Point("resolved")
						if err = m.Ack(false); err != nil {
							break loop
						}
						failures = 0
					}
				}
			}
			stop()
			session.Close()
		}
		if ctx.Err() == nil {
			slog.Warn("consumer reconnecting", "queue", queue)
			wait(ctx, j.Reconnect.Delay(failures))
		}
	}
}
