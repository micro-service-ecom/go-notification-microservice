package worker

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	app "notification-service/internal/notification/application"
	"notification-service/internal/notification/domain"
	obs "notification-service/internal/observability"
)

type ackRecorder struct {
	amqp.Acknowledger
	calls int
	fail  bool
}

func (a *ackRecorder) Ack(_ uint64, _ bool) error {
	a.calls++
	if a.fail {
		return errors.New("broker disconnected")
	}
	return nil
}

func TestTelemetryRedeliveryAndDurableAckOrder(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer mp.Shutdown(t.Context())
	ctx := obs.NewRecorder(mp, nil).Context(t.Context())
	l := Loop{Intake: ctx}
	broker := &ackRecorder{}
	m := amqp.Delivery{Acknowledger: broker, Redelivered: true}
	failure := func(context.Context, []byte, string) error { return errors.New("storage unavailable") }
	resolved := func(context.Context, []byte, string) error { return nil }
	if l.resolve(ctx, time.Second, "main", m, failure) || broker.calls != 0 {
		t.Fatal("ACK before persistence")
	}
	broker.fail = true
	if l.resolve(ctx, time.Second, "main", m, resolved) || broker.calls != 1 {
		t.Fatal("ignored failed ACK")
	}
	broker.fail = false
	if !l.resolve(ctx, time.Second, "main", m, resolved) || broker.calls != 2 {
		t.Fatal("missing ACK")
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &data); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if sum, ok := m.Data.(metricdata.Sum[int64]); ok {
				for _, point := range sum.DataPoints {
					outcome, _ := point.Attributes.Value("outcome")
					counts[m.Name+"/"+outcome.AsString()] += point.Value
				}
			}
		}
	}
	for name, n := range map[string]int64{"jobs/redelivered": 3, "jobs/resolved": 2, "jobs/unresolved": 1, "acks/success": 1, "acks/failure": 1} {
		if counts["notification_"+name] != n {
			t.Fatal(counts)
		}
	}
	if len(counts) != 5 {
		t.Fatal("redelivery created unexpected work", counts)
	}
}

type stalledExporter struct {
	started chan struct{}
	release chan struct{}
}

func (s stalledExporter) ExportSpans(ctx context.Context, _ []sdktrace.ReadOnlySpan) error {
	select {
	case s.started <- struct{}{}:
	default:
	}
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s stalledExporter) Shutdown(context.Context) error { return nil }

type retryStore struct {
	app.DeliveryStore
	status string
	delay  time.Duration
	err    error
}

func (s *retryStore) Complete(_ context.Context, _ app.Attempt, _ domain.Result, status string, delay time.Duration) error {
	s.status, s.delay = status, delay
	return s.err
}

func TestRetryAndAckWithSaturatedExporter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		exporter := stalledExporter{make(chan struct{}, 1), make(chan struct{})}
		tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter, sdktrace.WithMaxQueueSize(1), sdktrace.WithMaxExportBatchSize(1)))
		defer func() {
			close(exporter.release)
			if err := tp.Shutdown(t.Context()); err != nil {
				t.Error(err)
			}
		}()
		ctx := obs.NewRecorder(nil, tp).Context(t.Context())
		tracer := tp.Tracer("test")
		_, first := tracer.Start(ctx, "blocked")
		first.End()
		<-exporter.started
		_, second := tracer.Start(ctx, "queued")
		second.End()

		store := &retryStore{err: errors.New("commit failed")}
		d := app.Deliverer{Store: store, PushPolicy: domain.Retry{Initial: time.Second, Max: time.Minute, Factor: 2, Attempts: 3}}
		handle := func(ctx context.Context, _ []byte, _ string) error {
			return d.Interrupted(ctx, app.Attempt{SendRequest: app.SendRequest{Channel: "push"}, Number: 2})
		}
		broker := &ackRecorder{}
		msg := amqp.Delivery{Acknowledger: broker, Redelivered: true}
		loop := Loop{Intake: ctx}
		start := time.Now()
		if loop.resolve(ctx, time.Second, "main", msg, handle) || broker.calls != 0 {
			t.Fatal("ACK after failed retry commit")
		}
		store.err = nil
		store.status = ""
		if !loop.resolve(ctx, time.Second, "main", msg, handle) || broker.calls != 1 || store.status != "retry_wait" || store.delay != 2*time.Second {
			t.Fatal("unexpected retry or ACK", broker.calls, store.status, store.delay)
		}
		if time.Since(start) != 0 {
			t.Fatal("retry waited for export")
		}
	})
}
