package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	obs "notification-service/internal/observability"
)

func TestQueryTelemetryDropsStatementsArgumentsAndDriverErrors(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer tp.Shutdown(t.Context())
	ctx := obs.NewRecorder(nil, tp).Context(t.Context())
	tracer := queryTracer{}
	acquire := tracer.TraceAcquireStart(ctx, nil, pgxpool.TraceAcquireStartData{})
	tracer.TraceAcquireEnd(acquire, nil, pgxpool.TraceAcquireEndData{Err: context.DeadlineExceeded})
	for _, test := range []struct {
		sql string
		err error
	}{
		{"SELECT 'canary'", &pgconn.PgError{Code: "40P01", Message: "canary"}},
		{"rollback", nil}, {"commit", errors.New("canary")}, {"canary", nil},
	} {
		q := tracer.TraceQueryStart(ctx, nil, pgx.TraceQueryStartData{SQL: test.sql, Args: []any{"canary"}})
		tracer.TraceQueryEnd(q, nil, pgx.TraceQueryEndData{Err: test.err})
	}
	spans := exporter.GetSpans()
	if len(spans) != 5 {
		t.Fatal(len(spans))
	}
	for i, want := range []string{"timeout", "deadlock", "success", "failure", "success"} {
		data := fmt.Sprint(spans[i].Attributes, spans[i].Events, spans[i].Status)
		if strings.Contains(data, "canary") || !strings.Contains(data, want) {
			t.Fatal("wrong or unsafe DB outcome", i)
		}
	}
}
