package runtime

import (
	"context"
	"sync"
)

// simClock is a deterministic quiescence-synchronized discrete-event Clock
// implementing turn.Clock for real FakeWhisper and FakeQwen goroutines without
// wall-clock sleeps or race conditions.
type simClock struct {
	mu            sync.Mutex
	cond          *sync.Cond
	now           int64
	activeWorkers int
	parkedWorkers int
	waiters       []*simWaiter
}

type simWaiter struct {
	wakeAt   int64
	ctx      context.Context
	ch       chan struct{}
	woken    bool
	canceled bool
}

func newSimClock(startNS int64) *simClock {
	if startNS <= 0 {
		startNS = 1_000_000_000
	}
	c := &simClock{now: startNS}
	c.cond = sync.NewCond(&c.mu)
	return c
}

func (c *simClock) NowNS() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *simClock) AddWorker() {
	c.mu.Lock()
	c.activeWorkers++
	c.mu.Unlock()
}

func (c *simClock) DoneWorker() {
	c.mu.Lock()
	c.activeWorkers--
	c.cond.Broadcast()
	c.mu.Unlock()
}

func (c *simClock) ParkWorker() {
	c.mu.Lock()
	c.activeWorkers--
	c.parkedWorkers++
	c.cond.Broadcast()
	c.mu.Unlock()
}

func (c *simClock) UnparkWorker() {
	c.mu.Lock()
	c.parkedWorkers--
	c.activeWorkers++
	c.cond.Broadcast()
	c.mu.Unlock()
}

func (c *simClock) SleepNS(ctx context.Context, ns int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ns <= 0 {
		return nil
	}
	c.mu.Lock()
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return err
	}
	w := &simWaiter{
		wakeAt: c.now + ns,
		ctx:    ctx,
		ch:     make(chan struct{}),
	}
	c.waiters = append(c.waiters, w)
	c.activeWorkers--
	c.cond.Broadcast()
	c.mu.Unlock()

	select {
	case <-w.ch:
		if w.canceled {
			return ctx.Err()
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		if !w.woken {
			w.woken = true
			w.canceled = true
			c.removeWaiterLocked(w)
			c.activeWorkers++
		}
		c.mu.Unlock()
		return ctx.Err()
	}
}

// Cancel atomically cancels ctx and wakes any matching SleepNS waiter while
// keeping activeWorkers accounting exact.
func (c *simClock) Cancel(ctx context.Context, cancel context.CancelFunc) {
	c.mu.Lock()
	cancel()
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.ctx == ctx && !w.woken {
			w.woken = true
			w.canceled = true
			c.activeWorkers++
			close(w.ch)
		} else {
			kept = append(kept, w)
		}
	}
	c.waiters = kept
	c.mu.Unlock()
}

func (c *simClock) removeWaiterLocked(target *simWaiter) {
	for i, w := range c.waiters {
		if w == target {
			c.waiters = append(c.waiters[:i], c.waiters[i+1:]...)
			return
		}
	}
}

func (c *simClock) WaitQuiescent() {
	c.mu.Lock()
	for c.activeWorkers > 0 {
		c.cond.Wait()
	}
	c.mu.Unlock()
}

func (c *simClock) NextWakeNS() (int64, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.waiters) == 0 {
		return 0, false
	}
	best := c.waiters[0].wakeAt
	for _, w := range c.waiters[1:] {
		if w.wakeAt < best {
			best = w.wakeAt
		}
	}
	return best, true
}

func (c *simClock) AdvanceToNS(targetNS int64) {
	c.mu.Lock()
	if targetNS > c.now {
		c.now = targetNS
	}
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if !w.woken && w.wakeAt <= c.now {
			w.woken = true
			c.activeWorkers++
			close(w.ch)
		} else if !w.woken {
			kept = append(kept, w)
		}
	}
	c.waiters = kept
	c.mu.Unlock()
}

func (c *simClock) InFlightCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.activeWorkers + c.parkedWorkers + len(c.waiters)
}
