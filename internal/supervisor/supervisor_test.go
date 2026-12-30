package supervisor

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"notification-service/internal/config"
	"notification-service/internal/health"
	"notification-service/internal/notification/domain"
)

func manager() Supervisor {
	return Supervisor{Health: config.Health{Watchdog: time.Second, Tolerance: time.Second},
		Policy: config.Supervisor{Restart: domain.Retry{Initial: time.Second, Max: time.Minute, Factor: 2}, Window: time.Minute, Limit: 2, Cooldown: time.Minute, CancelTimeout: 2 * time.Second}}
}

func TestIndependentRestartAndCooldown(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	defer slog.SetDefault(old)
	synctest.Test(t, func(t *testing.T) {
		s := manager()
		var a, b health.Tracker
		drain, stop := context.WithCancel(t.Context())
		defer stop()
		go s.Run(t.Context(), drain, "publisher", &a, func(ctx, in context.Context, p health.Progress) {
			if a.Snapshot().Generation == 1 {
				panic("sensitive fake secret")
			}
		})
		go s.Run(t.Context(), drain, "worker-1", &b, func(ctx, in context.Context, p health.Progress) {
			p.Observe("idle", "receiving", time.Hour)
			<-in.Done()
		})
		synctest.Wait()
		if a.Snapshot().LastFailure != "panic" {
			t.Fatal("missing panic reason")
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if a.Snapshot().Generation != 2 || a.Snapshot().LastFailure != "unexpected_exit" || time.Until(a.Snapshot().NextRetry) != 2*time.Second {
			t.Fatal(a.Snapshot())
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if a.Snapshot().State != "cooldown" || a.Snapshot().Restarts != 2 {
			t.Fatal(a.Snapshot())
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		stop()
		synctest.Wait()
		if a.Snapshot().Generation != 4 || b.Snapshot().Generation != 1 {
			t.Fatal("restart budgets", a.Snapshot(), b.Snapshot())
		}
		time.Sleep(time.Hour)
		if a.Snapshot().Generation != 4 {
			t.Fatal("restarted during drain")
		}
	})
	// The buffer is safe to read once both supervisors have exited.
	if strings.Contains(log.String(), "sensitive") {
		t.Fatal("panic value leaked to logs")
	}
}

func TestStallAndFrozenGeneration(t *testing.T) {
	for _, frozen := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			s := manager()
			var slot health.Tracker
			drain, stop := context.WithCancel(t.Context())
			defer stop()
			release := make(chan struct{})
			entered := 0
			go s.Run(t.Context(), drain, "worker-2", &slot, func(ctx, in context.Context, p health.Progress) {
				entered++
				if entered == 1 {
					p.Observe("busy", "email", time.Second)
					<-ctx.Done()
					if frozen {
						<-release
					}
					return
				}
				p.Observe("idle", "receiving", time.Hour)
				<-in.Done()
			})
			synctest.Wait()
			time.Sleep(7 * time.Second)
			synctest.Wait()
			if frozen {
				if entered != 1 || slot.Snapshot().State != "stuck" {
					t.Fatal("overlapping replacement", slot.Snapshot())
				}
				close(release)
				synctest.Wait()
				time.Sleep(time.Second)
				synctest.Wait()
			}
			if entered != 2 || slot.Snapshot().State != "idle" {
				t.Fatal(slot.Snapshot())
			}
		})
	}
}

func TestDrainPreservesActiveContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slot health.Tracker
		drain, stop := context.WithCancel(t.Context())
		go manager().Run(t.Context(), drain, "publisher", &slot, func(active, intake context.Context, p health.Progress) {
			<-intake.Done()
			time.Sleep(10 * time.Second)
			if active.Err() != nil {
				t.Error("active job interrupted")
			}
		})
		synctest.Wait()
		stop()
		time.Sleep(11 * time.Second)
		synctest.Wait()
		if slot.Snapshot().Generation != 1 {
			t.Fatal("restart on shutdown")
		}
	})
}

func TestDependencyOutageDoesNotSpendRestartBudget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slot health.Tracker
		drain, stop := context.WithCancel(t.Context())
		defer stop()
		go manager().Run(t.Context(), drain, "worker-1", &slot, func(active, intake context.Context, p health.Progress) {
			for range 8 {
				p.Observe("degraded", "storage_unavailable", time.Minute)
				select {
				case <-time.After(time.Minute):
				case <-active.Done():
					return
				}
			}
			p.Observe("idle", "receiving", time.Minute)
			<-intake.Done()
		})
		synctest.Wait()
		time.Sleep(7*time.Minute + time.Second)
		synctest.Wait()
		if s := slot.Snapshot(); s.Generation != 1 || s.ConsecutiveFailures != 8 || s.State != "degraded" {
			t.Fatal(s)
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if s := slot.Snapshot(); s.Generation != 1 || s.ConsecutiveFailures != 0 || s.State != "idle" {
			t.Fatal(s)
		}
	})
}
