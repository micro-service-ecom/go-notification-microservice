// Package observability owns process-local providers and transport. Only
// explicitly created instruments use them. Resource attributes are allowlisted.
package observability

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	metrics "go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetricgrpc"
	traces "go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/metric"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"notification-service/internal/config"
)

const exportTimeout = 3 * time.Second

type Process struct {
	Recorder *Recorder
	stop     []func(context.Context) error
	logs     *writer
	spans    spanCounts
}

func connection(c config.Telemetry) (*grpc.ClientConn, error) {
	pem, err := os.ReadFile(c.CA)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid workload CA")
	}
	cert, err := tls.LoadX509KeyPair(c.Cert, c.Key)
	if err != nil {
		return nil, errors.New("invalid workload certificate")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{cert}}
	return grpc.NewClient("dns:///"+c.Endpoint, grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)), grpc.WithNoProxy())
}

// Start runs once after application configuration has loaded. NewClient is
// lazy so readiness never depends on DNS resolution or a working collector.
func Start() *Process {
	id := uuid.NewString()
	p := &Process{logs: newWriter(os.Stdout)}
	slog.SetDefault(slog.New(newHandler(p.logs, id)))
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) { slog.Warn("telemetry export failed") }))
	c, err := config.ReadTelemetry()
	if err != nil {
		slog.Warn("invalid telemetry configuration")
		return p
	}
	if !c.Enabled {
		return p
	}
	conn, err := connection(c)
	if err != nil {
		slog.Warn("telemetry TLS unavailable")
		return p
	}
	p.stop = append(p.stop, func(context.Context) error { return conn.Close() })
	res := resource.NewSchemaless(attribute.String("service.name", "notification-service"), attribute.String("service.instance.id", id), attribute.String("service.version", c.Version), attribute.String("pmf.role", c.Role))
	var meters metric.MeterProvider
	var tracers trace.TracerProvider
	ctx := context.Background()
	me, err := metrics.New(ctx,
		metrics.WithGRPCConn(conn), metrics.WithTimeout(exportTimeout),
		metrics.WithRetry(metrics.RetryConfig{Enabled: false}), metrics.WithHeaders(map[string]string{}),
	)
	if err == nil {
		reader := sdkmetric.NewPeriodicReader(me, sdkmetric.WithInterval(15*time.Second), sdkmetric.WithTimeout(exportTimeout))
		mp := sdkmetric.NewMeterProvider(
			sdkmetric.WithResource(res), sdkmetric.WithCardinalityLimit(128),
			sdkmetric.WithExemplarFilter(exemplar.AlwaysOffFilter), sdkmetric.WithReader(reader),
		)
		meters = mp
		p.stop = append(p.stop, mp.Shutdown)
	} else {
		slog.Warn("metrics unavailable")
	}
	se, err := traces.New(ctx,
		traces.WithGRPCConn(conn), traces.WithTimeout(exportTimeout),
		traces.WithRetry(traces.RetryConfig{Enabled: false}), traces.WithHeaders(map[string]string{}),
	)
	if err == nil {
		limits := sdktrace.NewSpanLimits()
		limits.AttributeCountLimit = 12
		limits.AttributeValueLengthLimit = 128
		limits.EventCountLimit = 0
		limits.LinkCountLimit = 0
		tp := sdktrace.NewTracerProvider(
			sdktrace.WithResource(res), sdktrace.WithRawSpanLimits(limits),
			sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(c.Ratio))),
			sdktrace.WithBatcher(&spanExporter{SpanExporter: se, counts: &p.spans},
				sdktrace.WithMaxQueueSize(2048), sdktrace.WithMaxExportBatchSize(512),
				sdktrace.WithExportTimeout(exportTimeout), sdktrace.WithBatchTimeout(time.Second)),
		)
		tracers = tp
		p.stop = append(p.stop, tp.Shutdown)
	} else {
		slog.Warn("traces unavailable")
	}
	p.Recorder = NewRecorder(meters, tracers)
	p.Recorder.spans = &p.spans
	if meters != nil {
		p.spans.register(p.Recorder.Meter())
	}
	return p
}

func (p *Process) LogDrops() int64 { return p.logs.dropped.Load() }

func (p *Process) Shutdown(ctx context.Context) {
	for i := len(p.stop) - 1; i >= 0; i-- {
		if p.stop[i](ctx) != nil {
			slog.Warn("telemetry flush failed")
		}
	}
	p.logs.flush(ctx)
}
