package health

import (
	"context"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadinessSharedRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		gate := make(chan struct{})
		check := func(context.Context) bool { calls.Add(1); <-gate; return true }
		c := NewCache(Checks{Postgres: check, RabbitMQ: check})
		defer c.Drain()
		results := make(chan bool, 100)
		caller, cancel := context.WithCancel(t.Context())
		go func() { pg, _ := c.Probe(caller); results <- pg }()
		synctest.Wait()
		for range 99 {
			go func() { pg, mq := c.Probe(t.Context()); results <- pg && mq }()
		}
		synctest.Wait()
		cancel()
		if <-results {
			t.Fatal("cancelled waiter succeeded")
		}
		close(gate)
		for range 99 {
			if !<-results {
				t.Fatal("refresh lost")
			}
		}
		pg, mq := c.Probe(t.Context())
		if calls.Load() != 2 || !pg || !mq {
			t.Fatal("cache miss", calls.Load())
		}
		time.Sleep(time.Second)
		c.Probe(t.Context())
		if calls.Load() != 4 {
			t.Fatal("expired result returned")
		}
	})
}

func TestProbeTimeoutAndBlockedDriver(t *testing.T) {
	for _, postgres := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			var blocked atomic.Int32
			release := make(chan struct{})
			defer close(release)
			slow := func(context.Context) bool { blocked.Add(1); <-release; return true }
			fast := func(context.Context) bool { return true }
			if postgres {
				slow, fast = fast, slow
			}
			c := NewCache(Checks{Timeout: time.Second, Postgres: fast, RabbitMQ: slow})
			defer c.Drain()
			for range 2 {
				pg, mq := c.Probe(t.Context())
				if pg == postgres || mq != postgres {
					t.Fatalf("incorrect timeout %t %t", pg, mq)
				}
				time.Sleep(2 * time.Second)
			}
			if blocked.Load() != 1 {
				t.Fatal("blocked probes accumulated")
			}
		})
	}
}

func TestProbeFailureCachedUntilExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		n := 0
		c := NewCache(Checks{Postgres: func(context.Context) bool { n++; return n > 1 }})
		defer c.Drain()
		for range 2 {
			if pg, _ := c.Probe(t.Context()); pg {
				t.Fatal("negative cache ignored")
			}
		}
		time.Sleep(time.Second)
		if pg, _ := c.Probe(t.Context()); !pg {
			t.Fatal("did not recover")
		}
	})
}
