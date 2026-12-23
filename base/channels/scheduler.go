package channels

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

var (
	ErrFull   = errors.New("channels: input queue full")
	ErrClosed = errors.New("channels: stopped")
	ErrOrder  = errors.New("channels: non-increasing source sequence")
	ErrInput  = errors.New("channels: invalid input")
	ErrOutput = errors.New("channels: invalid observation")
)

// Frame belongs to one conversation, direction and epoch. PTS is a source
// clock offset. Deadline is optional and in the local monotonic time domain.
// Submit copies Data. Use a dedicated capture bridge outside audio callbacks.
type Frame struct {
	Domain   Domain
	Seq      uint64
	PTS      time.Duration
	Deadline time.Time
	Data     []byte
}

// Result contains metadata without the input buffer. Err is a local failure
// requiring a disposition. Such a result must never mutate a dictionary.
type Result struct {
	Domain   Domain
	Seq      uint64
	PTS      time.Duration
	Deadline time.Time
	IDs      []uint32
	Err      error
}

type Analyze func(context.Context, Frame) ([]uint32, error)
type Commit func(context.Context, Result) error

type lane struct {
	mu    sync.Mutex
	seen  bool
	last  uint64
	input chan Frame
	ready chan Result
}

type Scheduler struct {
	ctx    context.Context
	cancel context.CancelFunc
	target Config
	lanes  [Count]lane
	mu     sync.RWMutex
	closed bool
	wake   chan struct{}
	done   chan struct{}
	err    error
}

// Start runs one ordered analyzer per domain plus a single commit owner.
// A nil analyzer would silently lose a source and is rejected. Call Close
// to drain, or cancel the parent context to abort. Callbacks must honor ctx.
func Start(parent context.Context, analyzers [Count]Analyze, commit Commit) (*Scheduler, error) {
	if parent == nil || commit == nil {
		return nil, ErrInput
	}
	for _, a := range analyzers {
		if a == nil {
			return nil, ErrInput
		}
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	s := &Scheduler{ctx: ctx, cancel: cancel, target: Production(), wake: make(chan struct{}, 1), done: make(chan struct{})}
	var wg sync.WaitGroup
	for d := range Count {
		l := &s.lanes[d]
		l.input = make(chan Frame, s.target.Sources[d].Depth)
		l.ready = make(chan Result, 1)
		wg.Add(1)
		go func() { defer wg.Done(); s.run(d, analyzers[d]) }()
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	go func() {
		s.err = s.drain(finished, commit)
		cancel()
		<-finished
		s.Close()
		for d := range Count {
			for range s.lanes[d].input {
			}
			select {
			case <-s.lanes[d].ready:
			default:
			}
		}
		close(s.done)
	}()
	return s, nil
}

// Submit does not wait for capacity. ErrFull does not consume a sequence
// number. Retry in source order or explicitly account for a skipped sample.
func (s *Scheduler) Submit(f Frame) error {
	if f.Domain >= Count || len(f.Data) == 0 || len(f.Data) > s.target.Scheduling.MaxInput {
		return ErrInput
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed || s.ctx.Err() != nil {
		return ErrClosed
	}
	l := &s.lanes[f.Domain]
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen && f.Seq <= l.last {
		return ErrOrder
	}
	if len(l.input) == cap(l.input) {
		return ErrFull
	}
	f.Data = slices.Clone(f.Data)
	l.input <- f
	l.last, l.seen = f.Seq, true
	return nil
}

// Close stops intake. It is safe to call multiple times while work drains.
func (s *Scheduler) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		s.closed = true
		for d := range Count {
			close(s.lanes[d].input)
		}
	}
}
func (s *Scheduler) Wait() error { <-s.done; return s.err }

func (s *Scheduler) run(d Domain, analyze Analyze) {
	l := &s.lanes[d]
	for {
		select {
		case <-s.ctx.Done():
			return
		case f, ok := <-l.input:
			if !ok || s.ctx.Err() != nil {
				return
			}
			r := s.measure(f, analyze)
			select {
			case <-s.ctx.Done():
				return
			case l.ready <- r:
			}
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
	}
}
func (s *Scheduler) measure(f Frame, analyze Analyze) Result {
	ctx := s.ctx
	if !f.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, f.Deadline)
		defer cancel()
	}
	r := Result{Domain: f.Domain, Seq: f.Seq, PTS: f.PTS, Deadline: f.Deadline}
	if r.Err = ctx.Err(); r.Err != nil {
		return r
	}
	ids, err := analyze(ctx, f)
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		r.Err = err
		return r
	}
	words := s.target.Sources[f.Domain].Words
	if len(ids) == 0 || len(ids) > s.target.Transport.MaxIDs || len(ids)%s.target.Word.Positions != 0 || words != 0 && len(ids) != words*s.target.Word.Positions {
		r.Err = ErrOutput
		return r
	}
	for _, id := range ids {
		if id >= uint32(s.target.Word.Choices) {
			r.Err = ErrOutput
			return r
		}
	}
	r.IDs = slices.Clone(ids)
	return r
}

type arbiter struct {
	heads  [Count]*Result
	cursor Domain
	burst  int
}

// At most limit deadline selections between round-robin selections. An
// idle lane is never a barrier. A ready head waits at most Count*(limit+1)
// selections if commits return, regardless of other lanes' deadlines.
func (a *arbiter) next(limit int) *Result {
	var first, urgent *Result
	for n := range Count {
		r := a.heads[(a.cursor+n)%Count]
		if r == nil {
			continue
		}
		if first == nil {
			first = r
		}
		if !r.Deadline.IsZero() && (urgent == nil || r.Deadline.Before(urgent.Deadline)) {
			urgent = r
		}
	}
	if first == nil {
		return nil
	}
	pick := first
	if urgent != nil && a.burst < limit {
		pick = urgent
		a.burst++
	} else {
		a.burst = 0
		a.cursor = (pick.Domain + 1) % Count
	}
	a.heads[pick.Domain] = nil
	return pick
}
func (s *Scheduler) drain(finished <-chan struct{}, commit Commit) error {
	var a arbiter
	for {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		for d := range Count {
			if a.heads[d] != nil {
				continue
			}
			select {
			case r := <-s.lanes[d].ready:
				a.heads[d] = &r
			default:
			}
		}
		if r := a.next(s.target.Scheduling.Burst); r != nil {
			if r.Err == nil && !r.Deadline.IsZero() && !time.Now().Before(r.Deadline) {
				r.IDs = nil
				r.Err = context.DeadlineExceeded
			}
			if err := commit(s.ctx, *r); err != nil {
				return fmt.Errorf("channels: commit domain %d sequence %d: %w", r.Domain, r.Seq, err)
			}
			continue
		}
		if finished == nil {
			return s.ctx.Err()
		}
		select {
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-s.wake:
		case <-finished:
			finished = nil // rescan after the last send
		}
	}
}
