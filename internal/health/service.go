package health

import (
	"context"
	"sync"
	"time"

	"notification-service/internal/config"
)

// Cache belongs to one router. A caller can leave without cancelling another
// caller's refresh. Drain cancels the refresh and bypasses every cached result.
type Cache struct {
	checks  Checks
	ctx     context.Context
	stop    context.CancelFunc
	mu      sync.Mutex
	current *refresh
	pg, mq  chan struct{}
}

type refresh struct {
	done    chan struct{}
	pg, mq  bool
	expires time.Time
}

func NewCache(c Checks) *Cache {
	if c.Timeout == 0 {
		c.Timeout = config.DefaultProbeTimeout
	}
	if c.CacheTTL == 0 {
		c.CacheTTL = time.Second
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Cache{checks: c, ctx: ctx, stop: stop, pg: make(chan struct{}, 1), mq: make(chan struct{}, 1)}
}

func (c *Cache) Drain() { c.stop() }

func (c *Cache) Probe(caller context.Context) (bool, bool) {
	if caller.Err() != nil || c.ctx.Err() != nil {
		return false, false
	}
	c.mu.Lock()
	r := c.current
	if r == nil || (!r.expires.IsZero() && !time.Now().Before(r.expires)) {
		r = &refresh{done: make(chan struct{})}
		c.current = r
		go c.run(r)
	}
	c.mu.Unlock()
	select {
	case <-caller.Done():
		return false, false
	case <-c.ctx.Done():
		return false, false
	case <-r.done:
		if caller.Err() != nil || c.ctx.Err() != nil {
			return false, false
		}
		return r.pg, r.mq
	}
}

// A stuck driver retains its slot until it actually exits. Later refreshes
// report that dependency down rather than accumulating blocked goroutines.
func launch(ctx context.Context, slot chan struct{}, check func(context.Context) bool) <-chan bool {
	result := make(chan bool, 1)
	if check == nil {
		result <- false
		return result
	}
	select {
	case slot <- struct{}{}:
		go func() {
			ok := check(ctx)
			<-slot
			result <- ok && ctx.Err() == nil
		}()
	default:
		result <- false
	}
	return result
}

func (c *Cache) run(r *refresh) {
	ctx, cancel := context.WithTimeout(c.ctx, c.checks.Timeout)
	defer cancel()
	pg := launch(ctx, c.pg, c.checks.Postgres)
	mq := launch(ctx, c.mq, c.checks.RabbitMQ)
	for pg != nil || mq != nil {
		select {
		case r.pg = <-pg:
			pg = nil
		case r.mq = <-mq:
			mq = nil
		case <-ctx.Done():
			pg, mq = nil, nil
		}
	}
	c.mu.Lock()
	r.expires = time.Now().Add(c.checks.CacheTTL)
	close(r.done)
	c.mu.Unlock()
}
