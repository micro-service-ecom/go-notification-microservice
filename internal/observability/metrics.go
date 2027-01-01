package observability

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type Recorder struct {
	tracer trace.Tracer
	spans  *spanCounts
	meter  metric.Meter
	counts map[string]metric.Int64Counter
	times  map[string]metric.Float64Histogram
	active metric.Int64UpDownCounter
}

// NewRecorder accepts explicit providers for isolated service instances.
func NewRecorder(mp metric.MeterProvider, tp trace.TracerProvider) *Recorder {
	r := &Recorder{}
	if mp != nil {
		r.initMetrics(mp)
	}
	if tp != nil {
		r.tracer = tp.Tracer("notification")
	}
	return r
}

type recorderKey struct{}

func (r *Recorder) Context(ctx context.Context) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, recorderKey{}, r)
}

func From(ctx context.Context) *Recorder {
	r, _ := ctx.Value(recorderKey{}).(*Recorder)
	return r
}

func (r *Recorder) Meter() metric.Meter {
	if r == nil {
		return nil
	}
	return r.meter
}

func (r *Recorder) initMetrics(provider metric.MeterProvider) {
	r.meter = provider.Meter("notification")
	r.counts = make(map[string]metric.Int64Counter)
	r.times = make(map[string]metric.Float64Histogram)
	for _, name := range []string{"http_requests", "acceptance", "db_operations", "publications", "publication_writes", "jobs", "acks", "provider_attempts", "delivery_claims", "channel_transitions", "recoveries", "claims"} {
		r.counts[name], _ = r.meter.Int64Counter("notification_" + name)
	}
	for _, name := range []string{"http_duration", "acceptance_duration", "db_acquire", "db_operation", "publish_confirm", "job_duration", "provider_duration", "delivery_duration", "shutdown_duration", "publication_write", "claim_duration"} {
		r.times[name], _ = r.meter.Float64Histogram("notification_"+name, metric.WithUnit("s"), metric.WithExplicitBucketBoundaries(.001, .005, .01, .025, .05, .1, .25, .5, 1, 2, 5, 10, 30, 60, 300, 3600))
	}
	r.active, _ = r.meter.Int64UpDownCounter("notification_http_active")
}

func Label(key, value string) attribute.KeyValue { return attribute.String(key, value) }

func Outcome(v string) attribute.KeyValue { return Label("outcome", v) }

func Add(ctx context.Context, name string, n int64, attrs ...attribute.KeyValue) {
	if r := From(ctx); r != nil && r.counts[name] != nil {
		r.counts[name].Add(ctx, n, metric.WithAttributes(attrs...))
	}
}

func Duration(ctx context.Context, name string, d time.Duration, attrs ...attribute.KeyValue) {
	if r := From(ctx); r != nil && r.times[name] != nil {
		r.times[name].Record(ctx, max(d.Seconds(), 0), metric.WithAttributes(attrs...))
	}
}

func Active(ctx context.Context, delta int64) {
	if r := From(ctx); r != nil && r.active != nil {
		r.active.Add(ctx, delta)
	}
}

// Explicit spans avoid collecting request targets, peer addresses, SQL, panic
// values and driver errors. Only adapter-owned bounded attributes are allowed.
func Span(ctx context.Context, name string, kind trace.SpanKind) (context.Context, func(...attribute.KeyValue)) {
	r := From(ctx)
	if r == nil || r.tracer == nil {
		return ctx, func(...attribute.KeyValue) {}
	}
	ctx, s := r.tracer.Start(ctx, "notification."+name, trace.WithSpanKind(kind))
	return ctx, func(attrs ...attribute.KeyValue) {
		if r.spans != nil && s.IsRecording() {
			r.spans.ended.Add(1)
		}
		s.SetAttributes(attrs...)
		s.End()
	}
}

func Acceptance(ctx context.Context) (context.Context, func(string)) {
	start := time.Now()
	ctx, end := Span(ctx, "acceptance", trace.SpanKindInternal)
	return ctx, func(result string) {
		o := Outcome(result)
		Add(ctx, "acceptance", 1, o)
		Duration(ctx, "acceptance_duration", time.Since(start), o)
		end(o)
	}
}
