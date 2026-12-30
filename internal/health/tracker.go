package health

import (
	"log/slog"
	"sync"
	"time"
)

// Tracker belongs to one logical slot, even across restarts.
type Tracker struct {
	mu          sync.Mutex
	s           Snapshot
	lastWarning time.Time
}

type Snapshot struct {
	Component, State, Operation, LastFailure    string
	Generation, Restarts, ConsecutiveFailures   int
	Connected                                   bool
	Heartbeat, LastSuccess, Deadline, NextRetry time.Time
}

// Progress is a generation-scoped handle. Old callbacks cannot update a new run.
type Progress struct {
	tracker    *Tracker
	generation int
}

func (t *Tracker) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.s
}

func (t *Tracker) Start(name string, budget time.Duration) Progress {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.s
	s.Component = name
	s.Generation++
	s.Restarts = s.Generation - 1
	s.State = "starting"
	s.Connected = false
	s.Operation = "start"
	s.Heartbeat = time.Now()
	s.Deadline = s.Heartbeat.Add(budget)
	s.NextRetry = time.Time{}
	slog.Info("component started", "component", name, "generation", s.Generation)
	return Progress{t, s.Generation}
}

// Observe is called by the loop, never by the watchdog. A zero-value handle
// permits running the adapters outside the service supervisor in tests.
func (p Progress) Observe(state, operation string, budget time.Duration) {
	if p.tracker == nil {
		return
	}
	t := p.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	s := &t.s
	if p.generation != s.Generation || s.State == "stalled" || s.State == "stuck" || s.State == "draining" || s.State == "restarting" || s.State == "cooldown" {
		return
	}
	now := time.Now()
	old := s.State
	s.State, s.Operation, s.Heartbeat, s.Deadline = state, operation, now, now.Add(budget)
	if state == "degraded" {
		s.Connected = false
		s.LastFailure = operation
		s.ConsecutiveFailures++
		s.NextRetry = s.Deadline
		if now.Sub(t.lastWarning) >= time.Minute {
			slog.Warn("component degraded", "component", s.Component, "reason", operation, "retry_in", budget)
			t.lastWarning = now
		}
	} else if state == "healthy" || state == "idle" {
		if s.ConsecutiveFailures > 0 {
			slog.Info("component recovered", "component", s.Component, "generation", s.Generation)
		}
		s.ConsecutiveFailures = 0
		s.Connected = true
		s.NextRetry = time.Time{}
		if state == "healthy" {
			s.LastSuccess = now
		}
	}
	if old != state {
		slog.Debug("component transition", "component", s.Component, "state", state, "operation", operation)
	}
}

// Mark records a lifecycle transition without impersonating loop progress.
func (t *Tracker) Mark(state, reason string, delay time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.markLocked(state, reason, delay)
}

func (t *Tracker) markLocked(state, reason string, delay time.Duration) {
	s := &t.s
	s.State = state
	s.NextRetry = time.Time{}
	if delay > 0 {
		s.NextRetry = time.Now().Add(delay)
	}
	if reason != "" {
		s.LastFailure = reason
	}
	if state == "restarting" || state == "cooldown" {
		s.ConsecutiveFailures++
		s.Connected = false
	}
	if state == "stuck" || state == "stalled" || state == "cooldown" {
		slog.Error("component failure", "component", s.Component, "state", state, "operation", s.Operation, "reason", reason, "generation", s.Generation, "retry_in", delay)
	} else {
		slog.Info("component lifecycle", "component", s.Component, "state", state, "reason", reason, "generation", s.Generation, "retry_in", delay)
	}
}

// MarkStalled checks and changes the same snapshot so a concurrent heartbeat
// cannot be mistaken for a timeout from an earlier operation.
func (t *Tracker) MarkStalled(tolerance time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.s.Deadline.IsZero() || !time.Now().After(t.s.Deadline.Add(tolerance)) {
		return false
	}
	t.markLocked("stalled", "operation_timeout", 0)
	return true
}
