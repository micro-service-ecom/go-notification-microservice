package onesignal

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"notification-service/internal/config"
	app "notification-service/internal/notification/application"
	obs "notification-service/internal/observability"
)

func TestProviderSpanOnlyForNetworkCall(t *testing.T) {
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	defer tp.Shutdown(t.Context())
	ctx := obs.NewRecorder(nil, tp).Context(t.Context())
	c := New("id", "canary", config.PushOptions{Window: time.Hour})
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader("canary"))}, nil
	})
	c.Send(ctx, app.SendRequest{})
	c.Send(ctx, app.SendRequest{FirstAttempt: time.Now(), Key: "canary"})
	spans := exp.GetSpans()
	if len(spans) != 1 {
		t.Fatal("expired key must not start a provider call")
	}
	fields := fmt.Sprint(spans[0].Attributes)
	if !strings.Contains(fields, "rate_limit") || strings.Contains(fields, "canary") {
		t.Fatal("unsafe or missing throttle classification")
	}
}
