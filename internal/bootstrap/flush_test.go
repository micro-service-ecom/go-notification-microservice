package bootstrap

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestTelemetryFlushUsesRemainingDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		signal, stop := context.WithCancel(t.Context())
		stop()
		served := make(chan error, 1)
		start := time.Now()
		ready := false
		err := coordinate(signal, testBudget, served, func() {}, func() { served <- nil }, func() {}, func() {}, func() { ready = true }, func(ctx context.Context, elapsed time.Duration) {
			deadline, ok := ctx.Deadline()
			if !ready || !ok || ctx.Err() != nil || deadline.Sub(start) != 40*time.Second || elapsed != 2*time.Second {
				t.Error("invalid flush budget or order")
			}
			<-ctx.Done()
		})
		if err != nil || time.Since(start) != 40*time.Second {
			t.Fatal("extended shutdown", err)
		}
	})
}
