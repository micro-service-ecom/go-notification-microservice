package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestTelemetryUnitsCorrelationAndRedaction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		logger := slog.New(newHandler(&out, "test")).With("token", "canary")
		reader := sdkmetric.NewManualReader()
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
		defer mp.Shutdown(t.Context())
		exp := tracetest.NewInMemoryExporter()
		tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
		defer tp.Shutdown(t.Context())
		r := &Recorder{tracer: tp.Tracer("test")}
		r.initMetrics(mp)
		ctx := r.Context(t.Context())
		for _, result := range []string{"new", "replay", "conflict"} {
			child, end := Acceptance(ctx)
			time.Sleep(250 * time.Millisecond)
			logger.InfoContext(child, "http request", "outcome", "success", "request_id", "canary", "reason", "canary", "url", "canary", "error", fmt.Errorf("canary"))
			end(result)
		}
		logger.Error("canary")
		spans := exp.GetSpans()
		if len(spans) != 3 || strings.Contains(out.String(), "canary") {
			t.Fatal("unexpected spans or leaked canary")
		}
		decoder := json.NewDecoder(&out)
		for _, s := range spans {
			var record map[string]any
			if decoder.Decode(&record) != nil || record["trace_id"] != s.SpanContext.TraceID().String() || record["span_id"] != s.SpanContext.SpanID().String() {
				t.Fatal("missing correlation")
			}
		}
		var rm metricdata.ResourceMetrics
		if err := reader.Collect(ctx, &rm); err != nil {
			t.Fatal(err)
		}
		var total int64
		var hist int
		for _, scope := range rm.ScopeMetrics {
			for _, m := range scope.Metrics {
				switch data := m.Data.(type) {
				case metricdata.Sum[int64]:
					for _, point := range data.DataPoints {
						if point.Value != 1 {
							t.Fatal("duplicate count")
						}
						total += point.Value
					}
				case metricdata.Histogram[float64]:
					for _, point := range data.DataPoints {
						if m.Unit != "s" || point.Sum != .25 {
							t.Fatal("invalid unit")
						}
						hist++
					}
				}
			}
		}
		if total != 3 || hist != 3 {
			t.Fatal(total, hist)
		}
	})
}

type slowSink struct{ release chan struct{} }

func (s slowSink) Write(b []byte) (int, error) { <-s.release; return len(b), nil }

func TestBlockedLogSinkDropsWithoutBlocking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		w := newWriter(slowSink{release})
		for range 1024 {
			w.Write([]byte("log"))
		}
		if w.dropped.Load() < 511 {
			t.Fatal("unbounded log queue")
		}
		close(release)
		w.flush(t.Context())
	})
}

type slowExporter struct{ release chan struct{} }

func (s slowExporter) ExportSpans(ctx context.Context, _ []sdktrace.ReadOnlySpan) error {
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s slowExporter) Shutdown(context.Context) error { return nil }

func TestSaturatedSpanQueueDoesNotBlockWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		counts := new(spanCounts)
		exporter := &spanExporter{SpanExporter: slowExporter{release}, counts: counts}
		tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exporter, sdktrace.WithMaxQueueSize(4), sdktrace.WithMaxExportBatchSize(1)))
		r := &Recorder{tracer: tp.Tracer("test"), spans: counts}
		ctx := r.Context(t.Context())
		start := time.Now()
		for range 1000 {
			_, end := Span(ctx, "publish", trace.SpanKindProducer)
			end()
		}
		if time.Since(start) != 0 {
			t.Fatal("blocked on exporter")
		}
		close(release)
		if err := tp.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		if counts.ended.Load() != 1000 || counts.exported.Load() == 0 || counts.exported.Load() > 5 || counts.failed.Load() != 0 {
			t.Fatal("incorrect drained queue counts", counts.ended.Load(), counts.exported.Load(), counts.failed.Load())
		}
	})
}
