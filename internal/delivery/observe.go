package delivery

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/trace"

	"notification-service/internal/notification/domain"
	obs "notification-service/internal/observability"
)

// ObserveCall starts after payload validation, immediately before network I/O.
// Reserved, deferred and interrupted attempts never reach this boundary.
func ObserveCall(ctx context.Context, name string) (context.Context, func(domain.Result)) {
	if obs.From(ctx) == nil {
		return ctx, func(domain.Result) {}
	}
	start := time.Now()
	ctx, end := obs.Span(ctx, "provider", trace.SpanKindClient)
	return ctx, func(result domain.Result) {
		if name != "push" && name != "email" {
			name = "other"
		}
		channel := obs.Label("channel", name)
		status := string(result.Outcome)
		switch result.Outcome {
		case domain.Accepted, domain.Temporary, domain.Rejected, domain.Uncertain:
		default:
			status = "failure"
		}
		outcome := obs.Outcome(status)
		category := "none"
		if result.RetryAfter > 0 {
			category = "backoff"
		}
		if result.Code == "push_rate_limit" {
			category = "rate_limit"
		}
		if result.Code == "timeout" || ctx.Err() == context.DeadlineExceeded {
			category = "timeout"
		}
		throttle := obs.Label("category", category)
		obs.Add(ctx, "provider_attempts", 1, channel, outcome, throttle)
		obs.Duration(ctx, "provider_duration", time.Since(start), channel, outcome, throttle)
		end(channel, outcome, throttle)
	}
}
