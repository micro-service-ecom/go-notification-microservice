package bootstrap

import (
	"context"
	"runtime/metrics"
	"strings"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/metric"

	"notification-service/internal/health"
	obs "notification-service/internal/observability"
	"notification-service/internal/postgres"
)

type components map[string][]*health.Tracker

func (c components) add(name string, enabled bool) *health.Tracker {
	if strings.HasPrefix(name, "worker-") {
		name = "worker"
	}
	var tracker *health.Tracker
	if enabled {
		tracker = &health.Tracker{}
	}
	c[name] = append(c[name], tracker)
	return tracker
}

type sampleCache struct {
	latest atomic.Pointer[postgres.Snapshot]
}

func (s *sampleCache) update(sample postgres.Snapshot, err error) {
	if err != nil {
		s.latest.Store(nil)
		return
	}
	s.latest.Store(&sample)
}

// The registry is immutable once registered. Scrapes only read local memory.
func (s *sampleCache) register(p *obs.Process, pool *postgres.Pool, c components) {
	m := p.Recorder.Meter()
	if m == nil {
		return
	}
	names := []string{"db_pool_connections", "component_state", "component_restarts", "worker_progress_timestamp_seconds", "in_flight", "outbox_pending", "outbox_oldest_due_seconds", "quarantine_pending", "operator_replays", "snapshot_up", "go_goroutines", "go_heap_bytes", "go_allocated_bytes", "go_gc_cpu_seconds", "go_cpu_seconds", "log_drops"}
	gauges := make(map[string]metric.Float64ObservableGauge)
	var instruments []metric.Observable
	for _, name := range names {
		g, _ := m.Float64ObservableGauge("notification_" + name)
		gauges[name] = g
		instruments = append(instruments, g)
	}
	_, _ = m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		observe := func(name string, n int64, opts ...metric.ObserveOption) {
			o.ObserveFloat64(gauges[name], float64(n), opts...)
		}
		state := func(value string) metric.ObserveOption { return metric.WithAttributes(obs.Label("state", value)) }
		stat := pool.Stat()
		observe("db_pool_connections", int64(stat.AcquiredConns()), state("acquired"))
		observe("db_pool_connections", int64(stat.IdleConns()), state("idle"))
		observe("db_pool_connections", int64(stat.MaxConns()), state("limit"))
		observe("log_drops", p.LogDrops())
		if a := s.latest.Load(); a != nil {
			observe("snapshot_up", 1)
			observe("outbox_pending", a.Pending, state("due"))
			observe("outbox_pending", a.Scheduled, state("scheduled"))
			observe("outbox_pending", a.Claimed, state("claimed"))
			observe("outbox_pending", a.Expired, state("expired"))
			observe("outbox_pending", a.Held, state("held"))
			o.ObserveFloat64(gauges["outbox_oldest_due_seconds"], a.Age)
			observe("quarantine_pending", a.Quarantine)
			observe("operator_replays", a.Replays)
		} else {
			observe("snapshot_up", 0)
		}
		for name, slots := range c {
			counts := map[string]int64{}
			var restarts int64
			var latest time.Time
			for _, tracker := range slots {
				if tracker == nil {
					counts["disabled"]++
					continue
				}
				snap := tracker.Snapshot()
				if snap.State == "" {
					snap.State = "starting"
				}
				counts[snap.State]++
				restarts += int64(snap.Restarts)
				if snap.LastSuccess.After(latest) {
					latest = snap.LastSuccess
				}
			}
			key := obs.Label("component", name)
			for _, value := range []string{"starting", "busy", "idle", "healthy", "degraded", "stalled", "stuck", "restarting", "cooldown", "draining", "stopped", "disabled"} {
				observe("component_state", counts[value], metric.WithAttributes(key, obs.Label("state", value)))
			}
			observe("in_flight", counts["busy"], metric.WithAttributes(key))
			observe("component_restarts", restarts, metric.WithAttributes(key))
			if !latest.IsZero() {
				observe("worker_progress_timestamp_seconds", latest.Unix(), metric.WithAttributes(key))
			}
		}
		samples := []metrics.Sample{{Name: "/sched/goroutines:goroutines"}, {Name: "/memory/classes/heap/objects:bytes"}, {Name: "/gc/heap/allocs:bytes"}, {Name: "/cpu/classes/gc/total:cpu-seconds"}, {Name: "/cpu/classes/total:cpu-seconds"}, {Name: "/cpu/classes/idle:cpu-seconds"}}
		metrics.Read(samples)
		observe("go_goroutines", int64(samples[0].Value.Uint64()))
		observe("go_heap_bytes", int64(samples[1].Value.Uint64()))
		observe("go_allocated_bytes", int64(samples[2].Value.Uint64()))
		o.ObserveFloat64(gauges["go_gc_cpu_seconds"], samples[3].Value.Float64())
		o.ObserveFloat64(gauges["go_cpu_seconds"], samples[4].Value.Float64()-samples[5].Value.Float64())
		return nil
	}, instruments...)
}
