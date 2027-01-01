package observability

import (
	"context"
	"sync/atomic"

	"go.opentelemetry.io/otel/metric"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

// Compare these cumulative counts only after the queue has drained. While
// work is active their difference includes queued and in-flight spans.
type spanCounts struct {
	ended, exported, failed atomic.Int64
}

type spanExporter struct {
	sdktrace.SpanExporter
	counts *spanCounts
}

func (e *spanExporter) ExportSpans(ctx context.Context, batch []sdktrace.ReadOnlySpan) error {
	err := e.SpanExporter.ExportSpans(ctx, batch)
	n := int64(len(batch))
	if err != nil {
		e.counts.failed.Add(n)
	} else {
		e.counts.exported.Add(n)
	}
	return err
}

func (s *spanCounts) register(m metric.Meter) {
	_, _ = m.Int64ObservableCounter("notification_spans", metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
		o.Observe(s.ended.Load(), metric.WithAttributes(Outcome("ended")))
		o.Observe(s.exported.Load(), metric.WithAttributes(Outcome("exported")))
		o.Observe(s.failed.Load(), metric.WithAttributes(Outcome("failed")))
		return nil
	}))
}
