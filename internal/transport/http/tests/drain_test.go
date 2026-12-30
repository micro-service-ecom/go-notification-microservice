package httpapi_test

import (
	"context"
	"net/http/httptest"
	"notification-service/internal/config"
	"notification-service/internal/health"
	httpapi "notification-service/internal/transport/http"
	"testing"
	"time"
)

func TestDrainDuringProbe(t *testing.T) {
	started := make(chan struct{}, 2)
	check := func(ctx context.Context) bool { started <- struct{}{}; <-ctx.Done(); return true }
	r := httpapi.NewRouterWithChecks(config.Config{}, health.Checks{Postgres: check, RabbitMQ: check})
	result := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/health/ready", nil))
		result <- w.Code
	}()
	<-started
	<-started
	r.Drain()
	select {
	case code := <-result:
		if code != 503 {
			t.Fatal("stale success")
		}
	case <-time.After(time.Second):
		t.Fatal("drain blocked on probe")
	}
}
