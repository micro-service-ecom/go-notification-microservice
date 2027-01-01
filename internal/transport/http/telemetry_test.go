package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	obs "notification-service/internal/observability"
)

func TestOneBoundedOutcomePerRequest(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	defer mp.Shutdown(t.Context())
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	defer tp.Shutdown(t.Context())
	recorder := obs.NewRecorder(mp, tp)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) { panic("canary") })
	mux.HandleFunc("GET /timeout", Deadline(-time.Second, nil))
	mux.HandleFunc("GET /busy", Guard(make(chan struct{}), 64, nil))
	mux.HandleFunc("GET /items/{id}", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	handler := Observe(mux)
	for path, status := range map[string]int{"/panic": 500, "/timeout": 503, "/busy": 503, "/items/canary": 200, "/canary": 404} {
		w := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(recorder.Context(t.Context()), "GET", path+"?key=canary", nil)
		req.Header.Set("Authorization", "canary")
		handler.ServeHTTP(w, req)
		if w.Code != status || strings.Contains(w.Body.String(), "canary") {
			t.Fatal(path, w.Code)
		}
	}
	spans := exp.GetSpans()
	if len(spans) != 5 {
		t.Fatal(len(spans))
	}
	for _, s := range spans {
		if strings.Contains(fmt.Sprint(s.Attributes), "canary") {
			t.Fatal("span leaked input")
		}
	}
	var data metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &data); err != nil {
		t.Fatal(err)
	}
	var results int64
	for _, scope := range data.ScopeMetrics {
		for _, m := range scope.Metrics {
			if m.Name == "notification_http_requests" {
				for _, point := range m.Data.(metricdata.Sum[int64]).DataPoints {
					labels := fmt.Sprint(point.Attributes.ToSlice())
					if strings.Contains(labels, "canary") || point.Value != 1 {
						t.Fatal("invalid labels or count", labels)
					}
					results += point.Value
				}
			}
		}
	}
	if results != 5 {
		t.Fatal(results)
	}
}
