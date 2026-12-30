// Package supervisor isolates failures of long-running background loops.
package supervisor

import (
	"context"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
)

type Supervisor struct {
	Policy config.Supervisor
	Health config.Health
}

// Intake stops new work. Active remains live for outstanding writes and ACKs.
type Run func(active, intake context.Context, progress health.Progress)

func (s Supervisor) Run(force, drain context.Context, name string, tracker *health.Tracker, run Run) {
	var restarts []time.Time
	for drain.Err() == nil && force.Err() == nil {
		reason := s.watch(force, drain, tracker, name, run)
		if drain.Err() != nil || force.Err() != nil {
			return
		}
		now := time.Now()
		for len(restarts) > 0 && now.Sub(restarts[0]) >= s.Policy.Window {
			restarts = restarts[1:]
		}
		delay := s.Policy.Restart.Delay(len(restarts) + 1)
		state := "restarting"
		if len(restarts) >= s.Policy.Limit {
			state = "cooldown"
			delay = max(s.Policy.Cooldown, time.Until(restarts[0].Add(s.Policy.Window)))
		}
		tracker.Mark(state, reason, delay)
		select {
		case <-drain.Done():
			return
		case <-force.Done():
			return
		case <-time.After(delay):
			restarts = append(restarts, time.Now())
		}
	}
}

func (s Supervisor) watch(force, drain context.Context, t *health.Tracker, name string, run Run) string {
	active, cancel := context.WithCancel(force)
	defer cancel()
	intake, stop := context.WithCancel(drain)
	defer stop()
	progress := t.Start(name, s.Health.Watchdog)
	exited := make(chan string, 1)
	go func() {
		defer func() {
			reason := "unexpected_exit"
			if recover() != nil {
				reason = "panic"
			} // Panic values may contain secrets.
			exited <- reason
		}()
		if intake.Err() == nil && active.Err() == nil {
			run(active, intake, progress)
		}
	}()
	ticker := time.NewTicker(s.Health.Watchdog)
	defer ticker.Stop()
	for {
		select {
		case reason := <-exited:
			return reason
		case <-drain.Done():
			t.Mark("draining", "", 0)
			return <-exited
		case <-ticker.C:
			if drain.Err() != nil || !t.MarkStalled(s.Health.Tolerance) {
				continue
			}
			stop()
			cancel()
			select {
			case <-exited:
			case <-time.After(s.Policy.CancelTimeout):
				t.Mark("stuck", "cancel_timeout", 0)
				// Wait for actual exit, even after the cancellation budget. Bootstrap
				// separately bounds global shutdown for an uncooperative component.
				<-exited
			}
			return "operation_timeout"
		}
	}
}
