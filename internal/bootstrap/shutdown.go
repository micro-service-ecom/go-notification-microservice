package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"notification-service/internal/config"
)

// coordinate owns the single shutdown clock. Waiting on a stuck worker or
// checked-out database connection must not hold the process beyond its grace.
func coordinate(signal context.Context, budget config.Shutdown, served <-chan error, drain, closeListener, abort, wait, closePool func()) error {
	var result error
	select {
	case <-signal.Done():
	case result = <-served:
		served = nil
	}
	start := time.Now()
	closeListener = sync.OnceFunc(closeListener)
	poolClosed := make(chan struct{})
	startPoolClose := sync.OnceFunc(func() {
		go func() {
			closePool()
			close(poolClosed)
		}()
	})
	deadline := start.Add(budget.Timeout)
	cutoff := time.NewTimer(time.Until(deadline.Add(-budget.Reserve)))
	defer cutoff.Stop()
	hard := time.NewTimer(time.Until(deadline))
	defer hard.Stop()
	drain()
	slog.Info("draining notification service", "budget", budget.Timeout)
	if served != nil {
		timer := time.AfterFunc(time.Until(start.Add(budget.Propagation)), closeListener)
		defer timer.Stop()
	}
	done := make(chan error, 1)
	go func() {
		wait()
		if served != nil {
			result = <-served
		}
		startPoolClose()
		<-poolClosed
		done <- result
	}()
	select {
	case err := <-done:
		return err
	case <-cutoff.C:
		abort()
		closeListener()
		// A stuck loop may never return. Start closing the pool once work
		// has been cancelled, even if a checked-out connection blocks Close.
		startPoolClose()
		slog.Warn("shutdown work deadline reached")
	}
	select {
	case err := <-done:
		return errors.Join(context.DeadlineExceeded, err)
	case <-hard.C:
		return context.DeadlineExceeded
	}
}
