package bootstrap

import (
	"context"
	"errors"
	"notification-service/internal/config"
	"testing"
	"testing/synctest"
	"time"
)

var testBudget = config.Shutdown{Timeout: 40 * time.Second, Propagation: 2 * time.Second, Reserve: 3 * time.Second}

func TestShutdownBudget(t *testing.T) {
	for _, mode := range []string{"early", "force", "stuck", "blocked_pool"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				signal, stop := context.WithCancel(t.Context())
				stop()
				stop()
				start := time.Now()
				drained := 0
				poolClosed := make(chan struct{})
				closed := make(chan error, 1)
				work, abort := context.WithCancel(t.Context())
				defer abort()
				release := make(chan struct{})
				defer close(release)
				err := coordinate(signal, testBudget, closed, func() { drained++ }, func() { closed <- nil }, abort, func() {
					switch mode {
					case "force":
						<-work.Done()
					case "stuck":
						<-release
					}
				}, func() {
					close(poolClosed)
					if mode == "blocked_pool" {
						<-release
					}
				}, nil)
				want := map[string]time.Duration{"early": 2, "force": 37, "stuck": 40, "blocked_pool": 40}[mode] * time.Second
				select {
				case <-poolClosed:
				default:
					t.Fatal("pool cleanup never started")
				}
				if drained != 1 || time.Since(start) != want || (mode == "early") != (err == nil) {
					t.Fatal(drained, time.Since(start), err)
				}
			})
		})
	}
}
func TestListenerFailureCleanup(t *testing.T) {
	errServe := errors.New("listener failed")
	served := make(chan error, 1)
	served <- errServe
	order := ""
	err := coordinate(t.Context(), testBudget, served, func() { order += "drain" }, func() { t.Error("unexpected delay") }, func() { t.Error("unexpected abort") }, func() { order += " wait" }, func() { order += " close" }, nil)
	if !errors.Is(err, errServe) || order != "drain wait close" {
		t.Fatal(order, err)
	}
}
