package replay

import (
	"context"
	"fmt"
	"sync"
	"time"
)

const (
	// FrameIntervalMS is the canonical audio capture frame cadence in milliseconds.
	FrameIntervalMS = 20

	// FrameInterval is the canonical audio capture frame cadence as a duration.
	FrameInterval = FrameIntervalMS * time.Millisecond

	// DriftThresholdMS is the scheduling lateness threshold (strictly greater than
	// 40 ms) that flags a trial pair for a single sensitivity rerun without
	// deleting the original trial.
	DriftThresholdMS = 40

	// DriftThreshold is DriftThresholdMS expressed as a time.Duration.
	DriftThreshold = DriftThresholdMS * time.Millisecond

	// ClockModeVirtual labels deterministic offline protocol checks.
	ClockModeVirtual = "virtual"

	// ClockModePacedRealtime labels real-time monotonic paced replay trials.
	ClockModePacedRealtime = "paced-realtime"

	// defaultVirtualStartNS is a positive monotonic epoch for virtual clocks so
	// valid timestamps are never zero (zero is rejected as a missing-timestamp bug).
	defaultVirtualStartNS int64 = 1_000_000_000
)

// MonotonicClock provides monotonic nanosecond timestamps on a single host.
// Timestamps from different hosts must never be subtracted from one another.
type MonotonicClock interface {
	NowNS() int64
	Mode() string
}

// VirtualClock is a deterministic, thread-safe monotonic clock for offline
// protocol verification. It is valid only for protocol checks, never for
// real-time latency claims.
type VirtualClock struct {
	mu    sync.Mutex
	nowNS int64
}

// NewVirtualClock constructs a VirtualClock initialized at startNS.
// If startNS <= 0, it defaults to 1s (1_000_000_000 ns) so valid timestamps
// remain strictly positive.
func NewVirtualClock(startNS int64) *VirtualClock {
	if startNS <= 0 {
		startNS = defaultVirtualStartNS
	}
	return &VirtualClock{nowNS: startNS}
}

// NowNS returns the current virtual monotonic time in nanoseconds.
func (c *VirtualClock) NowNS() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.nowNS
}

// Mode returns ClockModeVirtual.
func (c *VirtualClock) Mode() string {
	return ClockModeVirtual
}

// Advance moves the virtual clock forward by d (negative durations are ignored
// to preserve monotonicity) and returns the new timestamp in nanoseconds.
func (c *VirtualClock) Advance(d time.Duration) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d > 0 {
		c.nowNS += d.Nanoseconds()
	}
	return c.nowNS
}

// AdvanceTo moves the virtual clock forward to targetNS if targetNS is ahead
// of the current time, preserving monotonicity.
func (c *VirtualClock) AdvanceTo(targetNS int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if targetNS > c.nowNS {
		c.nowNS = targetNS
	}
	return c.nowNS
}

// RealtimeClock provides monotonic timestamps using Go's runtime monotonic clock
// anchored at construction time plus a positive base offset so timestamps are
// strictly positive.
type RealtimeClock struct {
	anchor time.Time
	baseNS int64
}

// NewRealtimeClock constructs a RealtimeClock anchored to time.Now().
func NewRealtimeClock() *RealtimeClock {
	return &RealtimeClock{
		anchor: time.Now(),
		baseNS: defaultVirtualStartNS,
	}
}

// NowNS returns monotonic nanoseconds elapsed since anchor plus baseNS.
func (c *RealtimeClock) NowNS() int64 {
	elapsed := time.Since(c.anchor).Nanoseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	return c.baseNS + elapsed
}

// Mode returns ClockModePacedRealtime.
func (c *RealtimeClock) Mode() string {
	return ClockModePacedRealtime
}

// FrameDelivery records the scheduled target and actual monotonic delivery time
// of a single 20 ms frame.
type FrameDelivery struct {
	Index        int     `json:"index"`
	TargetNS     int64   `json:"target_ns"`
	ActualNS     int64   `json:"actual_ns"`
	DriftMS      float64 `json:"drift_ms"`
	DriftFlagged bool    `json:"drift_flagged"`
}

// PacingSummary aggregates scheduling fidelity for a trial.
type PacingSummary struct {
	ClockMode              string  `json:"clock_mode"`
	FrameIntervalMS        float64 `json:"frame_interval_ms"`
	DriftThresholdMS       float64 `json:"drift_threshold_ms"`
	TotalFrames            int     `json:"total_frames"`
	FlaggedFrames          int     `json:"flagged_frames"`
	MaxDriftMS             float64 `json:"max_drift_ms"`
	DriftFlagged           bool    `json:"drift_flagged"`
	SensitivityRerunNeeded bool    `json:"sensitivity_rerun_needed"`
}

// PacedSchedule schedules frame deliveries at absolute target monotonic times
// (t0 + k*interval), records actual delivery times and scheduling drift
// (actual - target), and flags any frame delivered more than DriftThresholdMS
// (40 ms) late so the harness can rerun the pair once in a separate sensitivity
// set without deleting the original.
type PacedSchedule struct {
	mu          sync.Mutex
	mode        string
	interval    time.Duration
	thresholdNS int64

	nowFn   func() int64
	sleepFn func(ctx context.Context, d time.Duration) error
	vclock  *VirtualClock

	started      bool
	t0NS         int64
	nextIndex    int
	deliveries   []FrameDelivery
	maxDriftMS   float64
	flaggedCount int
}

// NewVirtualPacedSchedule creates a deterministic virtual PacedSchedule.
// If interval <= 0, FrameInterval (20 ms) is used. If startNS <= 0, a positive
// monotonic base (1s) is used.
func NewVirtualPacedSchedule(interval time.Duration, startNS int64) *PacedSchedule {
	if interval <= 0 {
		interval = FrameInterval
	}
	vc := NewVirtualClock(startNS)
	return &PacedSchedule{
		mode:        ClockModeVirtual,
		interval:    interval,
		thresholdNS: DriftThreshold.Nanoseconds(),
		vclock:      vc,
		nowFn:       vc.NowNS,
		sleepFn: func(ctx context.Context, d time.Duration) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if d > 0 {
				vc.Advance(d)
			}
			return nil
		},
	}
}

// NewRealtimePacedSchedule creates a real-time monotonic PacedSchedule using
// time.Now() monotonic readings and context-aware sleep-until-target pacing.
// If interval <= 0, FrameInterval (20 ms) is used.
func NewRealtimePacedSchedule(interval time.Duration) *PacedSchedule {
	if interval <= 0 {
		interval = FrameInterval
	}
	rc := NewRealtimeClock()
	return &PacedSchedule{
		mode:        ClockModePacedRealtime,
		interval:    interval,
		thresholdNS: DriftThreshold.Nanoseconds(),
		nowFn:       rc.NowNS,
		sleepFn:     sleepWithContext,
	}
}

// NewCustomPacedSchedule constructs a PacedSchedule with injectable monotonic
// clock and sleep primitives, useful for deterministic testing of real-time
// drift detection without wall-clock sleeps.
func NewCustomPacedSchedule(mode string, interval time.Duration, nowFn func() int64, sleepFn func(ctx context.Context, d time.Duration) error) (*PacedSchedule, error) {
	if mode != ClockModeVirtual && mode != ClockModePacedRealtime {
		return nil, fmt.Errorf("invalid clock mode %q: want %q or %q", mode, ClockModeVirtual, ClockModePacedRealtime)
	}
	if nowFn == nil {
		return nil, fmt.Errorf("nowFn must not be nil")
	}
	if interval <= 0 {
		interval = FrameInterval
	}
	if sleepFn == nil {
		sleepFn = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	}
	return &PacedSchedule{
		mode:        mode,
		interval:    interval,
		thresholdNS: DriftThreshold.Nanoseconds(),
		nowFn:       nowFn,
		sleepFn:     sleepFn,
	}, nil
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// ClockMode returns ClockModeVirtual or ClockModePacedRealtime.
func (s *PacedSchedule) ClockMode() string {
	return s.mode
}

// Interval returns the configured frame interval (default 20 ms).
func (s *PacedSchedule) Interval() time.Duration {
	return s.interval
}

// Start pins the schedule origin t0 to the current monotonic clock reading if
// not already started, and returns t0 in nanoseconds.
func (s *PacedSchedule) Start() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		s.t0NS = s.nowFn()
		s.started = true
	}
	return s.t0NS
}

// TargetNS returns the absolute target monotonic timestamp t0 + index*interval.
// Calling TargetNS starts the schedule if Start has not yet been called.
func (s *PacedSchedule) TargetNS(index int) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		s.t0NS = s.nowFn()
		s.started = true
	}
	return s.t0NS + int64(index)*s.interval.Nanoseconds()
}

// DeliverNext waits until the absolute target monotonic time for the next frame
// index (0, 1, 2, ...), records actual delivery time and drift (actual - target),
// flags drift > 40 ms, and returns the FrameDelivery.
func (s *PacedSchedule) DeliverNext(ctx context.Context) (FrameDelivery, error) {
	return s.DeliverNextWithDrift(ctx, 0)
}

// DeliverNextWithDrift delivers the next frame like DeliverNext, optionally
// adding injectedDrift in virtual mode to simulate scheduling jitter or stalls
// deterministically in offline tests.
func (s *PacedSchedule) DeliverNextWithDrift(ctx context.Context, injectedDrift time.Duration) (FrameDelivery, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return FrameDelivery{}, err
	}

	s.mu.Lock()
	if !s.started {
		s.t0NS = s.nowFn()
		s.started = true
	}
	idx := s.nextIndex
	targetNS := s.t0NS + int64(idx)*s.interval.Nanoseconds()
	nowNS := s.nowFn()
	waitNS := targetNS - nowNS
	s.mu.Unlock()

	if waitNS > 0 {
		if err := s.sleepFn(ctx, time.Duration(waitNS)); err != nil {
			return FrameDelivery{}, err
		}
	}
	if injectedDrift > 0 {
		if err := s.sleepFn(ctx, injectedDrift); err != nil {
			return FrameDelivery{}, err
		}
	}

	actualNS := s.nowFn()
	driftNS := actualNS - targetNS
	driftMS := float64(driftNS) / float64(time.Millisecond)
	flagged := driftNS > s.thresholdNS

	rec := FrameDelivery{
		Index:        idx,
		TargetNS:     targetNS,
		ActualNS:     actualNS,
		DriftMS:      driftMS,
		DriftFlagged: flagged,
	}

	s.mu.Lock()
	s.nextIndex = idx + 1
	s.deliveries = append(s.deliveries, rec)
	if len(s.deliveries) == 1 || driftMS > s.maxDriftMS {
		s.maxDriftMS = driftMS
	}
	if flagged {
		s.flaggedCount++
	}
	s.mu.Unlock()

	return rec, nil
}

// RunFrames delivers count consecutive frames (0..count-1), invoking fn after
// each delivery if fn is non-nil. Stops early if ctx is canceled or fn returns
// an error.
func (s *PacedSchedule) RunFrames(ctx context.Context, count int, fn func(FrameDelivery) error) ([]FrameDelivery, error) {
	if count < 0 {
		return nil, fmt.Errorf("frame count must be non-negative: %d", count)
	}
	out := make([]FrameDelivery, 0, count)
	for i := 0; i < count; i++ {
		d, err := s.DeliverNext(ctx)
		if err != nil {
			return out, err
		}
		out = append(out, d)
		if fn != nil {
			if err := fn(d); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}

// Deliveries returns a copy of all recorded frame deliveries.
func (s *PacedSchedule) Deliveries() []FrameDelivery {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]FrameDelivery, len(s.deliveries))
	copy(cp, s.deliveries)
	return cp
}

// DriftFlagged reports whether any frame had scheduling drift strictly greater
// than DriftThresholdMS (40 ms).
func (s *PacedSchedule) DriftFlagged() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flaggedCount > 0
}

// NeedsSensitivityRerun reports whether the trial pair must be rerun once in a
// separate sensitivity set without deleting the original trial.
func (s *PacedSchedule) NeedsSensitivityRerun() bool {
	return s.DriftFlagged()
}

// FlaggedCount returns the number of frames whose drift exceeded 40 ms.
func (s *PacedSchedule) FlaggedCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.flaggedCount
}

// MaxDriftMS returns the maximum observed drift (actual - target) in ms.
func (s *PacedSchedule) MaxDriftMS() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxDriftMS
}

// Summary returns a snapshot of pacing statistics for this schedule.
func (s *PacedSchedule) Summary() PacingSummary {
	s.mu.Lock()
	defer s.mu.Unlock()
	flagged := s.flaggedCount > 0
	return PacingSummary{
		ClockMode:              s.mode,
		FrameIntervalMS:        float64(s.interval) / float64(time.Millisecond),
		DriftThresholdMS:       float64(s.thresholdNS) / float64(time.Millisecond),
		TotalFrames:            len(s.deliveries),
		FlaggedFrames:          s.flaggedCount,
		MaxDriftMS:             s.maxDriftMS,
		DriftFlagged:           flagged,
		SensitivityRerunNeeded: flagged,
	}
}
