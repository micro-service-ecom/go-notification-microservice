package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	obs "notification-service/internal/observability"
)

type requestIDKey struct{}

func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

var safeID = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func requestID(h http.Header) string {
	if ids := h.Values("X-Request-ID"); len(ids) == 1 && safeID.MatchString(ids[0]) {
		return ids[0]
	}
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

var codes = map[int]string{
	400: "invalid_request",
	401: "unauthorized",
	403: "forbidden",
	404: "not_found",
	405: "method_not_allowed",
	409: "idempotency_conflict",
	413: "request_too_large",
	415: "unsupported_media_type",
	422: "validation_failed",
	500: "internal_error",
	503: "service_unavailable",
}

type errorResponse struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	RequestID string            `json:"request_id"`
	Fields    map[string]string `json:"fields,omitempty"`
}

func fail(w http.ResponseWriter, status int) {
	writeError(w, status, http.StatusText(status), nil)
}

// Only pass public descriptions here. Parser and storage errors can contain request data.
func writeError(w http.ResponseWriter, status int, message string, fields map[string]string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(errorResponse{
		Code: codes[status], Message: message, RequestID: w.Header().Get("X-Request-ID"), Fields: fields,
	})
}

// reason is set only at a known rejection boundary, never from client data.
func markReason(w http.ResponseWriter, reason string) {
	if out, ok := w.(*response); ok {
		out.reason = reason
	}
}

type response struct {
	reason string
	http.ResponseWriter
	status int
}

func (w *response) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}

func (w *response) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(200)
	}
	return w.ResponseWriter.Write(p)
}

// Observe sets the correlation ID, logs the outcome and recovers handler panics.
func Observe(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx, end := obs.Span(r.Context(), "http", trace.SpanKindServer)
		obs.Active(ctx, 1)
		defer obs.Active(ctx, -1)
		id := requestID(r.Header)
		r = r.WithContext(context.WithValue(ctx, requestIDKey{}, id))
		w.Header().Set("X-Request-ID", id)
		out := &response{ResponseWriter: w}
		defer func() {
			crashed := recover() != nil
			if crashed && out.status == 0 {
				fail(out, 500)
			}
			result := "success"
			if out.status >= 500 || crashed {
				result = "failure"
			} else if out.status >= 400 {
				result = "rejected"
			}
			method := r.Method
			switch method {
			case "HEAD", "GET", "POST", "PATCH", "PUT", "DELETE", "OPTIONS":
			default:
				method = "OTHER"
			}
			_, route, found := strings.Cut(r.Pattern, " ")
			if !found {
				route = "unmatched"
			}
			category := out.reason
			if crashed {
				category = "panic"
			} else if category == "" {
				category = "response"
			}
			attrs := []attribute.KeyValue{obs.Label("category", category), obs.Label("http.request.method", method), obs.Label("http.route", route), obs.Label("status_class", strconv.Itoa(out.status/100)+"xx"), obs.Outcome(result)}
			obs.Add(ctx, "http_requests", 1, attrs...)
			obs.Duration(ctx, "http_duration", time.Since(start), attrs...)
			slog.InfoContext(ctx, "http request", "outcome", result, "request_id", id, "method", r.Method, "route", r.Pattern, "status", out.status, "duration", time.Since(start), "panic", crashed)
			end(attrs...)
		}()
		next.ServeHTTP(out, r)
		if out.status == 0 {
			out.status = 200
		}
	}
}
