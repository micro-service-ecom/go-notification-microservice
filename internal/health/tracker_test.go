package health

import (
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestProgressGenerationAndWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var slot Tracker
		old := slot.Start("worker-1", time.Second)
		old.Observe("degraded", "storage_unavailable", time.Minute)
		time.Sleep(59 * time.Second)
		if slot.MarkStalled(time.Second) {
			t.Fatal("legitimate backoff reported as stall")
		}
		p := slot.Start("worker-1", time.Second)
		p.Observe("idle", "receiving", time.Minute)
		old.Observe("busy", "stale_callback", time.Second)
		time.Sleep(30 * time.Second)
		if slot.MarkStalled(time.Second) || slot.Snapshot().Operation != "receiving" {
			t.Fatal(slot.Snapshot())
		}
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				for range 100 {
					p.Observe("healthy", "ack", time.Second)
					_ = slot.Snapshot()
				}
			})
		}
		wg.Wait()
		if slot.Snapshot().LastSuccess.IsZero() {
			t.Fatal("missing successful operation")
		}
	})
}
