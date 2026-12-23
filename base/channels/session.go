package channels

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultStillRetries is the default number of bounded retry attempts when
	// Still intake encounters ErrFull.
	DefaultStillRetries = 3
	// DefaultStillRetryBackoff is the default pause between bounded Still retries.
	DefaultStillRetryBackoff = time.Millisecond
)

type ctxKey uint8

const (
	ctxKeyEntry ctxKey = iota + 1
	ctxKeyDiscontinuity
	ctxKeyMediaControl
)

// MediaControl captures the live audio restoration and video enhancement state
// in effect at the start of an audio block or video frame boundary.
type MediaControl struct {
	Restore bool
	Enhance bool
}

// EntryFromContext returns the host-owned LedgerEntry associated with the
// current Analyze or Commit callback, if invoked by a Session.
func EntryFromContext(ctx context.Context) (LedgerEntry, bool) {
	if ctx == nil {
		return LedgerEntry{}, false
	}
	e, ok := ctx.Value(ctxKeyEntry).(LedgerEntry)
	return e, ok
}

// DiscontinuityFromContext reports whether a preceding gap or discard flagged a
// discontinuity for this source, signaling the analyzer to reset predictor state.
func DiscontinuityFromContext(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(ctxKeyDiscontinuity).(bool)
	return v
}

// MediaControlFromContext returns the live media edit control flags captured at
// the current safe sample-block or frame boundary.
func MediaControlFromContext(ctx context.Context) (MediaControl, bool) {
	if ctx == nil {
		return MediaControl{}, false
	}
	mc, ok := ctx.Value(ctxKeyMediaControl).(MediaControl)
	return mc, ok
}

// EffectiveSettings exposes the active deny-only override mask, resolved
// features, wire profile, pending epoch-boundary switches, and per-source caps.
type EffectiveSettings struct {
	Epoch            uint64
	Config           Config
	DisableMask      Features
	Effective        Features
	WireProfile      int
	PendingMask      Features
	PendingEffective Features
	PendingProfile   int
	PendingWireSwap  bool
	PendingAsyncSwap bool
	InputLimits      [Count]int
}

// ToggleResult reports how a deny-only Disable request was applied.
type ToggleResult struct {
	AppliedLive      bool
	RequiresNewEpoch bool
	RequiresHandoff  bool
	ActiveEffective  Features
	ActiveProfile    int
	PendingEffective Features
	PendingProfile   int
}

// Submission wraps a Frame with host-owned ledger metadata, shared ParentPTS
// pairing, sample index, and immutable input handle.
type Submission struct {
	Frame          Frame
	HasParentPTS   bool
	ParentPTS      time.Duration
	HasSampleIndex bool
	SampleIndex    uint64
	Meta           RevisionMeta
	Input          InputHandle
	// HopFrames optionally overrides Production().Media.Hop (512) for audio
	// sample-clock accounting on this submission.
	HopFrames int
}

// PairedSubmission constructs a Submission linked by a shared ParentPTS (used
// to pair Audio/Noise or Video/Motion observations).
func PairedSubmission(f Frame, parentPTS time.Duration, input InputHandle) Submission {
	return Submission{
		Frame:        f,
		HasParentPTS: true,
		ParentPTS:    parentPTS,
		Input:        input,
	}
}

// SessionOptions configures one production Session (conversation, direction, epoch).
// The zero value enables every locked production default from Production().
type SessionOptions struct {
	Epoch   uint64
	Disable Features
	Clock   Clock
	// InputLimits optionally tightens per-source byte caps (0 uses default;
	// values above Production().Scheduling.MaxInput are clamped).
	InputLimits [Count]int
	// StillRetries controls bounded retries on Still ErrFull: 0 uses
	// DefaultStillRetries, <0 disables retries and surfaces ErrFull immediately.
	StillRetries int
	// StillRetryBackoff controls delay between Still retries: 0 uses
	// DefaultStillRetryBackoff, <0 yields without sleeping.
	StillRetryBackoff time.Duration
	// OnDiscontinuity is optionally notified when an accepted frame carries a
	// discontinuity flag so the host or predictor can reset state.
	OnDiscontinuity func(d Domain, seq uint64)
}

// SourceMetrics holds counts-only telemetry for a single source domain.
// No raw traffic, payloads, recordings, weights, or temporary IDs are stored.
type SourceMetrics struct {
	Submitted       uint64
	Accepted        uint64
	Retried         uint64
	Bypassed        uint64
	Discarded       uint64
	Dropped         uint64
	Delivered       uint64
	Failed          uint64
	RejectedInput   uint64
	QueueFull       uint64
	DeadlineMisses  uint64
	AnalyzeMisses   uint64
	CommitMisses    uint64
	Discontinuities uint64
	QueueHighWater  uint64
	Active          uint64
}

// SessionMetrics holds counts-only telemetry for a Session.
type SessionMetrics struct {
	Epoch           uint64
	Sources         [Count]SourceMetrics
	LedgerActive    uint64
	LedgerHighWater uint64
	AudioGapCount   uint64
	AudioGapSamples uint64
}

type atomicSourceMetrics struct {
	submitted       atomic.Uint64
	accepted        atomic.Uint64
	retried         atomic.Uint64
	bypassed        atomic.Uint64
	discarded       atomic.Uint64
	dropped         atomic.Uint64
	delivered       atomic.Uint64
	failed          atomic.Uint64
	rejectedInput   atomic.Uint64
	queueFull       atomic.Uint64
	deadlineMisses  atomic.Uint64
	analyzeMisses   atomic.Uint64
	commitMisses    atomic.Uint64
	discontinuities atomic.Uint64
	queueHighWater  atomic.Uint64
	active          atomic.Int64
}

func (m *atomicSourceMetrics) incActive() {
	cur := m.active.Add(1)
	if cur <= 0 {
		return
	}
	u := uint64(cur)
	for {
		hw := m.queueHighWater.Load()
		if u <= hw || m.queueHighWater.CompareAndSwap(hw, u) {
			return
		}
	}
}

func (m *atomicSourceMetrics) decActive() {
	for {
		cur := m.active.Load()
		if cur <= 0 {
			return
		}
		if m.active.CompareAndSwap(cur, cur-1) {
			return
		}
	}
}

func (m *atomicSourceMetrics) snapshot() SourceMetrics {
	act := m.active.Load()
	if act < 0 {
		act = 0
	}
	return SourceMetrics{
		Submitted:       m.submitted.Load(),
		Accepted:        m.accepted.Load(),
		Retried:         m.retried.Load(),
		Bypassed:        m.bypassed.Load(),
		Discarded:       m.discarded.Load(),
		Dropped:         m.dropped.Load(),
		Delivered:       m.delivered.Load(),
		Failed:          m.failed.Load(),
		RejectedInput:   m.rejectedInput.Load(),
		QueueFull:       m.queueFull.Load(),
		DeadlineMisses:  m.deadlineMisses.Load(),
		AnalyzeMisses:   m.analyzeMisses.Load(),
		CommitMisses:    m.commitMisses.Load(),
		Discontinuities: m.discontinuities.Load(),
		QueueHighWater:  m.queueHighWater.Load(),
		Active:          uint64(act),
	}
}

// Session binds Production() configuration, deny-only feature overrides, local
// clocks, host-owned Ledger, per-source backpressure rules, counts-only
// telemetry, and either the independent asynchronous Scheduler or serial host
// fallback (when Async is disabled).
type Session struct {
	ctx    context.Context
	cancel context.CancelFunc

	epoch       uint64
	target      Config
	opts        SessionOptions
	clock       Clock
	systemClock bool
	clockStart  time.Time
	realAnchor  time.Time
	playout     *PlayoutClock
	sampleClock *SampleClock
	ledger      *Ledger
	pressure    *PressureController

	stillRetries int
	stillBackoff time.Duration

	cfgMu            sync.RWMutex
	activeMask       Features
	activeEffective  Features
	pendingMask      Features
	pendingEffective Features
	pendingWireSwap  bool
	pendingAsyncSwap bool

	async     bool
	sched     *Scheduler
	analyzers [Count]Analyze
	commit    Commit

	laneMu     [Count]sync.Mutex
	submitGate sync.RWMutex

	// Serial mode (Async=false) synchronization.
	serialMu         sync.Mutex
	serialWake       chan struct{}
	serialInFlight   int
	serialWatchIters atomic.Uint64

	stateMu sync.Mutex
	closed  bool
	aborted bool
	err     error
	done    chan struct{}

	metrics [Count]atomicSourceMetrics
}

// StartSession starts a production Session for one conversation, direction, and
// epoch. All eight analyzers and commit must be non-nil.
func StartSession(parent context.Context, analyzers [Count]Analyze, commit Commit, opts SessionOptions) (*Session, error) {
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

	target := Production()
	clock := opts.Clock
	if clock == nil {
		clock = SystemClock{}
	}
	sysClock := isSystemClock(clock)
	limits := ResolveInputLimits(target, opts.InputLimits)
	effective := target.Target.Disable(opts.Disable)

	stillRetries := opts.StillRetries
	if stillRetries == 0 {
		stillRetries = DefaultStillRetries
	} else if stillRetries < 0 {
		stillRetries = 0
	}
	stillBackoff := opts.StillRetryBackoff
	if stillBackoff == 0 {
		stillBackoff = DefaultStillRetryBackoff
	} else if stillBackoff < 0 {
		stillBackoff = 0
	}

	ctx, cancel := context.WithCancel(parent)
	s := &Session{
		ctx:              ctx,
		cancel:           cancel,
		epoch:            opts.Epoch,
		target:           target,
		opts:             opts,
		clock:            clock,
		systemClock:      sysClock,
		clockStart:       clock.Now(),
		realAnchor:       time.Now().Add(24 * time.Hour),
		playout:          NewPlayoutClock(clock),
		sampleClock:      NewSampleClock(target.Media.Rate, target.Media.Hop),
		ledger:           NewLedger(clock),
		pressure:         NewPressureController(limits),
		stillRetries:     stillRetries,
		stillBackoff:     stillBackoff,
		activeMask:       opts.Disable,
		activeEffective:  effective,
		pendingMask:      opts.Disable,
		pendingEffective: effective,
		async:            effective.Async,
		analyzers:        analyzers,
		commit:           commit,
		done:             make(chan struct{}),
	}

	if s.async {
		var wrapped [Count]Analyze
		for d := range Count {
			domain := d
			userAnalyze := analyzers[domain]
			wrapped[domain] = func(actx context.Context, f Frame) ([]uint32, error) {
				return s.runAnalyze(actx, domain, f, userAnalyze)
			}
		}
		sched, err := Start(ctx, wrapped, s.runCommit)
		if err != nil {
			cancel()
			return nil, err
		}
		s.sched = sched
		go s.watchAsync()
	} else {
		s.serialWake = make(chan struct{}, 1)
		go s.watchSerial()
	}

	return s, nil
}

func (s *Session) watchAsync() {
	err := s.sched.Wait()
	// Prevent any Submit from sitting between Ledger.Put and sched.Submit before
	// releasing all remaining ledger entries.
	s.submitGate.Lock()
	s.stateMu.Lock()
	s.closed = true
	if err != nil {
		s.aborted = true
		if s.err == nil {
			s.err = err
		}
	}
	s.stateMu.Unlock()
	s.sched.Close()
	s.submitGate.Unlock()

	s.cancel()
	s.releaseRemainingLedger(DispositionAborted)
	close(s.done)
}

func (s *Session) watchSerial() {
	ctxDone := s.ctx.Done()
	for {
		s.serialWatchIters.Add(1)
		s.stateMu.Lock()
		if !s.closed && s.ctx.Err() != nil {
			s.closed = true
			if s.err == nil {
				s.err = s.ctx.Err()
			}
		}
		finished := s.closed && s.serialInFlight == 0
		s.stateMu.Unlock()
		if finished {
			s.cancel()
			s.releaseRemainingLedger(DispositionAborted)
			close(s.done)
			return
		}
		select {
		case <-s.serialWake:
		case <-ctxDone:
			ctxDone = nil
		}
	}
}

func (s *Session) notifySerialWatcher() {
	select {
	case s.serialWake <- struct{}{}:
	default:
	}
}

func (s *Session) releaseRemainingLedger(disp Disposition) {
	aborted := s.ledger.ReleaseAll(disp)
	for _, entry := range aborted {
		m := &s.metrics[entry.Key.Domain]
		m.decActive()
		m.dropped.Add(1)
	}
}

// Epoch returns the epoch number of this Session.
func (s *Session) Epoch() uint64 { return s.epoch }

// Clock returns the local monotonic Clock bound to this Session.
func (s *Session) Clock() Clock { return s.clock }

// PlayoutClock returns the Session's playout clock binding.
func (s *Session) PlayoutClock() *PlayoutClock { return s.playout }

// SampleClock returns the continuous audio sample clock.
func (s *Session) SampleClock() *SampleClock { return s.sampleClock }

// Ledger returns the host-owned Ledger for this Session.
func (s *Session) Ledger() *Ledger { return s.ledger }

// NextSeq returns the next sequence number to use for domain d. For reliable
// domains experiencing backpressure, NextSeq returns the retained blocked seq.
func (s *Session) NextSeq(d Domain) uint64 { return s.pressure.NextSeq(d) }

// HasPendingDiscontinuity reports whether domain d will flag a predictor reset
// on its next accepted observation.
func (s *Session) HasPendingDiscontinuity(d Domain) bool {
	return s.pressure.HasDiscontinuity(d)
}

// RecordDiscontinuity explicitly flags domain d for predictor history reset on
// its next accepted observation (for example after a scene cut or source switch).
func (s *Session) RecordDiscontinuity(d Domain) {
	if d >= Count {
		return
	}
	s.pressure.MarkDiscontinuity(d)
	s.metrics[d].discontinuities.Add(1)
}

// RecordBypass records a presentation-stage bypass to original media (for
// example when an audio restoration or video enhancement edit is unsafe or late).
func (s *Session) RecordBypass(d Domain, late bool) {
	if d >= Count {
		return
	}
	s.metrics[d].bypassed.Add(1)
	if late {
		s.metrics[d].deadlineMisses.Add(1)
	}
}

// EffectiveSettings returns a complete snapshot of active and pending settings.
func (s *Session) EffectiveSettings() EffectiveSettings {
	s.cfgMu.RLock()
	out := EffectiveSettings{
		Epoch:            s.epoch,
		Config:           Production(),
		DisableMask:      s.activeMask,
		Effective:        s.activeEffective,
		WireProfile:      WireProfileFor(s.activeEffective),
		PendingMask:      s.pendingMask,
		PendingEffective: s.pendingEffective,
		PendingProfile:   WireProfileFor(s.pendingEffective),
		PendingWireSwap:  s.pendingWireSwap,
		PendingAsyncSwap: s.pendingAsyncSwap,
		InputLimits:      s.pressure.Limits(),
	}
	s.cfgMu.RUnlock()
	return out
}

func (s *Session) mediaControl() MediaControl {
	s.cfgMu.RLock()
	mc := MediaControl{
		Restore: s.activeEffective.Restore,
		Enhance: s.activeEffective.Enhance,
	}
	s.cfgMu.RUnlock()
	return mc
}

// Disable applies a deny-only feature override mask.
//   - Restore and Enhance take effect live at the next safe sample block or frame.
//   - Wire switches (Packing, Living, Shared, Redistribute) are queued for the
//     next negotiated epoch and never mutate the active epoch's wire profile.
//   - Async is queued for session handoff (drain then switch to serial mode).
func (s *Session) Disable(off Features) ToggleResult {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	appliedLive := false
	if off.Restore {
		if !s.activeMask.Restore {
			appliedLive = true
		}
		s.activeMask.Restore = true
		s.pendingMask.Restore = true
	}
	if off.Enhance {
		if !s.activeMask.Enhance {
			appliedLive = true
		}
		s.activeMask.Enhance = true
		s.pendingMask.Enhance = true
	}

	// Wire & scheduling switches are strictly deny-only and deferred to boundary.
	if off.Packing {
		s.pendingMask.Packing = true
	}
	if off.Living {
		s.pendingMask.Living = true
	}
	if off.Shared {
		s.pendingMask.Shared = true
	}
	if off.Redistribute {
		s.pendingMask.Redistribute = true
	}
	if off.Async {
		s.pendingMask.Async = true
	}

	s.activeEffective = s.target.Target.Disable(s.activeMask)
	s.pendingEffective = s.target.Target.Disable(s.pendingMask)
	s.pendingWireSwap = HasWireFeatureDiff(s.activeEffective, s.pendingEffective)
	s.pendingAsyncSwap = HasSchedulingDiff(s.activeEffective, s.pendingEffective)

	return ToggleResult{
		AppliedLive:      appliedLive,
		RequiresNewEpoch: s.pendingWireSwap,
		RequiresHandoff:  s.pendingAsyncSwap,
		ActiveEffective:  s.activeEffective,
		ActiveProfile:    WireProfileFor(s.activeEffective),
		PendingEffective: s.pendingEffective,
		PendingProfile:   WireProfileFor(s.pendingEffective),
	}
}

// SetAudioRestoration toggles audio restoration live at the next safe sample
// block without ending the epoch. Returns the effective state (bounded by
// Production().Target.Restore).
func (s *Session) SetAudioRestoration(enabled bool) bool {
	s.cfgMu.Lock()
	s.activeMask.Restore = !enabled
	s.pendingMask.Restore = !enabled
	s.activeEffective = s.target.Target.Disable(s.activeMask)
	s.pendingEffective = s.target.Target.Disable(s.pendingMask)
	eff := s.activeEffective.Restore
	s.cfgMu.Unlock()
	return eff
}

// SetVideoEnhancement toggles video enhancement live at the next safe frame
// without ending the epoch. Returns the effective state (bounded by
// Production().Target.Enhance).
func (s *Session) SetVideoEnhancement(enabled bool) bool {
	s.cfgMu.Lock()
	s.activeMask.Enhance = !enabled
	s.pendingMask.Enhance = !enabled
	s.activeEffective = s.target.Target.Disable(s.activeMask)
	s.pendingEffective = s.target.Target.Disable(s.pendingMask)
	eff := s.activeEffective.Enhance
	s.cfgMu.Unlock()
	return eff
}

// NextEpochOptions builds the SessionOptions for the next negotiated epoch or
// session handoff, advancing Epoch by 1 and activating any pending wire or
// scheduling overrides from empty state.
func (s *Session) NextEpochOptions() SessionOptions {
	s.cfgMu.RLock()
	next := s.opts
	next.Epoch = s.epoch + 1
	next.Disable = s.pendingMask
	next.Clock = s.clock
	next.InputLimits = s.pressure.Limits()
	s.cfgMu.RUnlock()
	return next
}

// DrainAndStartNextEpoch closes intake on the current epoch, waits for clean
// drain (ensuring Ledger.Len() == 0), and starts a fresh Session for Epoch+1
// with any pending wire-profile or serial-mode overrides applied.
func (s *Session) DrainAndStartNextEpoch(parent context.Context, analyzers [Count]Analyze, commit Commit) (*Session, error) {
	s.Close()
	if err := s.Wait(); err != nil {
		return nil, err
	}
	return StartSession(parent, analyzers, commit, s.NextEpochOptions())
}

// Metrics returns a counts-only telemetry snapshot for this Session.
func (s *Session) Metrics() SessionMetrics {
	lstats := s.ledger.Stats()
	gapCount, gapSamples := s.sampleClock.Gaps()
	out := SessionMetrics{
		Epoch:           s.epoch,
		LedgerActive:    lstats.Active,
		LedgerHighWater: lstats.HighWater,
		AudioGapCount:   gapCount,
		AudioGapSamples: gapSamples,
	}
	for d := range Count {
		out.Sources[d] = s.metrics[d].snapshot()
	}
	return out
}

// SubmitFrame submits a bare Frame using default ledger metadata.
func (s *Session) SubmitFrame(f Frame) error {
	return s.SubmitContext(s.ctx, Submission{Frame: f})
}

// Submit submits a Submission through per-source validation, backpressure
// policies, host-owned Ledger tracking, and either async or serial execution.
func (s *Session) Submit(sub Submission) error {
	return s.SubmitContext(s.ctx, sub)
}

// SubmitContext submits a Submission, honoring ctx during bounded Still retries.
//
// Input.OnRelease ownership invariant:
//   - Returns nil (admitted): Ledger invokes OnRelease exactly once on delivery,
//     bypass, expiry, failure, or session abort.
//   - Terminal disposal errors (ErrStale, Audio/Noise/Video/Motion ErrFull,
//     exhausted Still ErrFull, Still context.DeadlineExceeded): invokes
//     OnRelease exactly once before returning.
//   - Pre-admission or retryable rejections (ErrInput, ErrInputTooLarge,
//     ErrOrder, ErrBackpressure, ErrClosed, caller context.Canceled, reliable
//     ErrFull): does NOT invoke OnRelease; the caller retains ownership.
func (s *Session) SubmitContext(ctx context.Context, sub Submission) error {
	if ctx == nil {
		ctx = s.ctx
	}
	d := sub.Frame.Domain
	if d >= Count {
		return ErrInput
	}
	s.metrics[d].submitted.Add(1)

	// Enforce per-source input byte caps strictly BEFORE Submit.
	if err := s.pressure.ValidateInput(d, sub.Frame.Data); err != nil {
		s.metrics[d].rejectedInput.Add(1)
		return err
	}

	if !s.async {
		return s.submitSerial(ctx, sub)
	}
	return s.submitAsync(ctx, sub)
}

func (s *Session) isClosed() bool {
	s.stateMu.Lock()
	c := s.closed || s.aborted
	s.stateMu.Unlock()
	return c || s.ctx.Err() != nil
}

func (s *Session) mapDeadlineForScheduler(deadline time.Time, now time.Time) time.Time {
	if deadline.IsZero() || s.systemClock {
		return deadline
	}
	if !now.Before(deadline) {
		return time.Unix(1, 0)
	}
	mapped := s.realAnchor.Add(deadline.Sub(s.clockStart))
	minFuture := time.Now().Add(time.Hour)
	if mapped.Before(minFuture) {
		// Preserve ordering while guaranteeing the synthetic ManualClock deadline
		// cannot spuriously expire in real wall time.
		mapped = minFuture.Add(deadline.Sub(now))
	}
	return mapped
}

func (s *Session) handlePreSubmitStale(sub Submission, policy BackpressurePolicy, now time.Time) (bool, error) {
	if sub.Frame.Deadline.IsZero() || now.Before(sub.Frame.Deadline) {
		return false, nil
	}
	d := sub.Frame.Domain
	switch policy {
	case PolicyVideoDiscard:
		s.metrics[d].deadlineMisses.Add(1)
		s.metrics[d].discarded.Add(1)
		s.metrics[d].bypassed.Add(1)
		s.pressure.MarkDiscontinuity(d)
		s.metrics[d].discontinuities.Add(1)
		if sub.Input.OnRelease != nil {
			sub.Input.OnRelease()
		}
		return true, ErrStale
	case PolicyAudioGap:
		s.metrics[d].deadlineMisses.Add(1)
		s.metrics[d].bypassed.Add(1)
		s.metrics[d].dropped.Add(1)
		if d == Audio {
			s.sampleClock.AdvanceGap(sub.HopFrames)
		}
		s.pressure.MarkDiscontinuity(d)
		s.metrics[d].discontinuities.Add(1)
		if sub.Input.OnRelease != nil {
			sub.Input.OnRelease()
		}
		return true, ErrStale
	case PolicyStillRetry:
		s.metrics[d].deadlineMisses.Add(1)
		s.metrics[d].failed.Add(1)
		if sub.Input.OnRelease != nil {
			sub.Input.OnRelease()
		}
		return true, context.DeadlineExceeded
	default:
		return false, nil
	}
}

func (s *Session) recordAccepted(sub Submission, discGen uint64) bool {
	d := sub.Frame.Domain
	disc := s.pressure.RecordAcceptedGen(d, sub.Frame.Seq, discGen)
	if d == Audio {
		if sub.HasSampleIndex {
			s.sampleClock.SyncTo(sub.SampleIndex, sub.HopFrames)
		} else {
			s.sampleClock.Advance(sub.HopFrames)
		}
		s.sampleClock.ConsumeDiscontinuity()
	}
	s.metrics[d].accepted.Add(1)
	return disc
}

func (s *Session) submitAsync(ctx context.Context, sub Submission) error {
	d := sub.Frame.Domain
	s.laneMu[d].Lock()
	defer s.laneMu[d].Unlock()

	if s.isClosed() {
		return ErrClosed
	}
	if err := s.pressure.CheckAdmission(d, sub.Frame.Seq); err != nil {
		return err
	}

	policy := PolicyFor(d)
	if ctx != s.ctx {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) && policy == PolicyStillRetry {
				s.metrics[d].deadlineMisses.Add(1)
				s.metrics[d].failed.Add(1)
				if sub.Input.OnRelease != nil {
					sub.Input.OnRelease()
				}
			}
			return err
		}
	}
	now := s.clock.Now()
	if stale, err := s.handlePreSubmitStale(sub, policy, now); stale {
		return err
	}

	attempts := 1
	if policy == PolicyStillRetry {
		attempts += s.stillRetries
	}

	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			if err := s.waitStillBackoff(ctx, sub.Frame.Deadline); err != nil {
				if errors.Is(err, context.DeadlineExceeded) {
					s.metrics[d].deadlineMisses.Add(1)
					s.metrics[d].failed.Add(1)
					if sub.Input.OnRelease != nil {
						sub.Input.OnRelease()
					}
				}
				return err
			}
		}

		err := s.tryAsyncOnce(sub, policy, attempt < attempts-1)
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrFull) && policy == PolicyStillRetry && attempt < attempts-1 {
			s.metrics[d].retried.Add(1)
			continue
		}
		return err
	}
	return ErrFull
}

func (s *Session) tryAsyncOnce(sub Submission, policy BackpressurePolicy, willRetry bool) error {
	d := sub.Frame.Domain
	s.submitGate.RLock()
	if s.isClosed() {
		s.submitGate.RUnlock()
		return ErrClosed
	}

	now := s.clock.Now()
	if policy == PolicyStillRetry && !sub.Frame.Deadline.IsZero() && !now.Before(sub.Frame.Deadline) {
		s.submitGate.RUnlock()
		s.metrics[d].deadlineMisses.Add(1)
		s.metrics[d].failed.Add(1)
		if sub.Input.OnRelease != nil {
			sub.Input.OnRelease()
		}
		return context.DeadlineExceeded
	}
	entry, discGen := s.buildLedgerEntry(sub, now)
	if _, err := s.ledger.Put(entry); err != nil {
		s.submitGate.RUnlock()
		return err
	}
	s.metrics[d].incActive()

	schedFrame := sub.Frame
	schedFrame.Deadline = s.mapDeadlineForScheduler(sub.Frame.Deadline, now)
	err := s.sched.Submit(schedFrame)
	if err == nil {
		disc := s.recordAccepted(sub, discGen)
		s.submitGate.RUnlock()
		if disc && s.opts.OnDiscontinuity != nil {
			s.opts.OnDiscontinuity(d, sub.Frame.Seq)
		}
		return nil
	}
	s.metrics[d].decActive()

	// Scheduler rejected the frame; immediately clean up ledger entry under the
	// appropriate backpressure policy BEFORE unlocking submitGate, and invoke any
	// OnRelease hook only AFTER releasing submitGate.
	if errors.Is(err, ErrFull) {
		s.metrics[d].queueFull.Add(1)
		switch policy {
		case PolicyReliable:
			s.pressure.RecordReliableBlocked(d, sub.Frame.Seq)
			s.metrics[d].retried.Add(1)
			s.ledger.rollback(entry.Key, DispositionRetried)
			s.submitGate.RUnlock()
			return ErrFull
		case PolicyAudioGap:
			if d == Audio {
				s.sampleClock.AdvanceGap(sub.HopFrames)
			}
			s.pressure.MarkDiscontinuity(d)
			s.metrics[d].discontinuities.Add(1)
			s.metrics[d].bypassed.Add(1)
			s.metrics[d].dropped.Add(1)
			_, onRelease, _ := s.ledger.releaseDeferred(entry.Key, DispositionBypassed)
			s.submitGate.RUnlock()
			if onRelease != nil {
				onRelease()
			}
			return ErrFull
		case PolicyVideoDiscard:
			s.pressure.MarkDiscontinuity(d)
			s.metrics[d].discontinuities.Add(1)
			s.metrics[d].discarded.Add(1)
			s.metrics[d].bypassed.Add(1)
			_, onRelease, _ := s.ledger.releaseDeferred(entry.Key, DispositionDiscarded)
			s.submitGate.RUnlock()
			if onRelease != nil {
				onRelease()
			}
			return ErrFull
		case PolicyStillRetry:
			if willRetry {
				s.ledger.rollback(entry.Key, DispositionRetried)
				s.submitGate.RUnlock()
				return ErrFull
			}
			s.metrics[d].failed.Add(1)
			_, onRelease, _ := s.ledger.releaseDeferred(entry.Key, DispositionFailed)
			s.submitGate.RUnlock()
			if onRelease != nil {
				onRelease()
			}
			return ErrFull
		}
	}

	// Non-ErrFull rejection (ErrClosed, ErrOrder, ErrInput): caller retains handle.
	s.ledger.rollback(entry.Key, DispositionAborted)
	s.submitGate.RUnlock()
	return err
}

func (s *Session) waitStillBackoff(ctx context.Context, deadline time.Time) error {
	if s.isClosed() {
		return ErrClosed
	}
	if ctx != s.ctx {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if !deadline.IsZero() && !s.clock.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	if s.stillBackoff <= 0 {
		runtime.Gosched()
	} else {
		t := time.NewTimer(s.stillBackoff)
		defer t.Stop()
		select {
		case <-t.C:
		case <-s.ctx.Done():
			return ErrClosed
		case <-ctx.Done():
			if s.isClosed() {
				return ErrClosed
			}
			return ctx.Err()
		}
	}
	if s.isClosed() {
		return ErrClosed
	}
	if ctx != s.ctx {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if !deadline.IsZero() && !s.clock.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func (s *Session) buildLedgerEntry(sub Submission, now time.Time) (LedgerEntry, uint64) {
	d := sub.Frame.Domain
	in := sub.Input
	if in.Size == 0 {
		in.Size = len(sub.Frame.Data)
	}
	hasSample := sub.HasSampleIndex
	sampleIdx := sub.SampleIndex
	if !hasSample && (d == Audio || d == Noise) {
		hasSample = true
		sampleIdx = s.sampleClock.Position()
	}
	disc, discGen := s.pressure.PeekDiscontinuityGen(d)
	return LedgerEntry{
		Key: EntryKey{
			Epoch:  s.epoch,
			Domain: d,
			Seq:    sub.Frame.Seq,
		},
		ArrivedAt:      now,
		PTS:            sub.Frame.PTS,
		HasParentPTS:   sub.HasParentPTS,
		ParentPTS:      sub.ParentPTS,
		HasSampleIndex: hasSample,
		SampleIndex:    sampleIdx,
		Deadline:       sub.Frame.Deadline,
		Meta:           sub.Meta,
		Discontinuity:  disc,
		Input:          in,
	}, discGen
}

func (s *Session) runAnalyze(actx context.Context, d Domain, f Frame, userAnalyze Analyze) ([]uint32, error) {
	key := EntryKey{Epoch: s.epoch, Domain: d, Seq: f.Seq}
	entry, ok := s.ledger.Get(key)
	if ok {
		f.Deadline = entry.Deadline
	}

	if !f.Deadline.IsZero() && !s.clock.Now().Before(f.Deadline) {
		return nil, context.DeadlineExceeded
	}

	mc := s.mediaControl()
	if ok {
		actx = context.WithValue(actx, ctxKeyEntry, entry)
		actx = context.WithValue(actx, ctxKeyDiscontinuity, entry.Discontinuity)
	}
	actx = context.WithValue(actx, ctxKeyMediaControl, mc)

	ids, err := userAnalyze(actx, f)
	if err == nil && !f.Deadline.IsZero() && !s.clock.Now().Before(f.Deadline) {
		return nil, context.DeadlineExceeded
	}
	if err == nil && actx.Err() == nil {
		s.ledger.MarkAnalyzed(key)
	}
	return ids, err
}

func (s *Session) runCommit(cctx context.Context, r Result) error {
	key := EntryKey{Epoch: s.epoch, Domain: r.Domain, Seq: r.Seq}
	entry, ok := s.ledger.Get(key)
	if ok {
		r.Deadline = entry.Deadline
	}

	// Enforce deadline against Session.Clock before commit (handles ManualClock
	// and late edits arriving past their playout deadline).
	commitExpired := false
	if r.Err == nil && !r.Deadline.IsZero() && !s.clock.Now().Before(r.Deadline) {
		r.IDs = nil
		r.Err = context.DeadlineExceeded
		commitExpired = true
	}

	mc := s.mediaControl()
	if ok {
		cctx = context.WithValue(cctx, ctxKeyEntry, entry)
		cctx = context.WithValue(cctx, ctxKeyDiscontinuity, entry.Discontinuity)
	}
	cctx = context.WithValue(cctx, ctxKeyMediaControl, mc)

	disp := s.classifyResult(r, entry, ok, commitExpired)
	err := s.commit(cctx, r)

	if err != nil {
		disp = DispositionAborted
	}
	if _, released := s.ledger.Release(key, disp); released {
		s.metrics[r.Domain].decActive()
	}
	if err == nil && r.Err == nil {
		s.metrics[r.Domain].delivered.Add(1)
	} else if err != nil {
		s.metrics[r.Domain].failed.Add(1)
	}
	return err
}

func (s *Session) classifyResult(r Result, entry LedgerEntry, hasEntry bool, commitExpired bool) Disposition {
	if r.Err == nil {
		return DispositionDelivered
	}
	d := r.Domain
	m := &s.metrics[d]
	if errors.Is(r.Err, context.DeadlineExceeded) {
		m.deadlineMisses.Add(1)
		if commitExpired || (hasEntry && entry.Analyzed) {
			m.commitMisses.Add(1)
		} else {
			m.analyzeMisses.Add(1)
		}
		if IsMedia(d) && d != Still {
			m.bypassed.Add(1)
			s.pressure.MarkDiscontinuity(d)
			m.discontinuities.Add(1)
			return DispositionBypassed
		}
		m.failed.Add(1)
		return DispositionExpired
	}
	m.failed.Add(1)
	if IsMedia(d) && d != Still {
		m.bypassed.Add(1)
		return DispositionBypassed
	}
	return DispositionFailed
}

// submitSerial runs ordered serial analysis and commit directly in the host
// when Async is disabled via Disable(Features{Async: true}).
func (s *Session) submitSerial(ctx context.Context, sub Submission) error {
	s.stateMu.Lock()
	if s.closed || s.aborted || s.ctx.Err() != nil {
		s.stateMu.Unlock()
		return ErrClosed
	}
	s.serialInFlight++
	s.stateMu.Unlock()

	defer func() {
		s.stateMu.Lock()
		s.serialInFlight--
		shouldNotify := s.serialInFlight == 0 && (s.closed || s.ctx.Err() != nil)
		s.stateMu.Unlock()
		if shouldNotify {
			s.notifySerialWatcher()
		}
	}()

	s.serialMu.Lock()
	defer s.serialMu.Unlock()

	if s.isClosed() {
		return ErrClosed
	}

	d := sub.Frame.Domain
	if err := s.pressure.CheckAdmission(d, sub.Frame.Seq); err != nil {
		return err
	}

	policy := PolicyFor(d)
	if ctx != s.ctx {
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) && policy == PolicyStillRetry {
				s.metrics[d].deadlineMisses.Add(1)
				s.metrics[d].failed.Add(1)
				if sub.Input.OnRelease != nil {
					sub.Input.OnRelease()
				}
			}
			return err
		}
	}
	now := s.clock.Now()
	if stale, err := s.handlePreSubmitStale(sub, policy, now); stale {
		return err
	}

	entry, discGen := s.buildLedgerEntry(sub, now)
	if _, err := s.ledger.Put(entry); err != nil {
		return err
	}
	s.metrics[d].incActive()
	disc := s.recordAccepted(sub, discGen)
	if disc && s.opts.OnDiscontinuity != nil {
		s.opts.OnDiscontinuity(d, sub.Frame.Seq)
	}

	// Copy Data just like Scheduler.Submit so caller mutations never alias.
	f := sub.Frame
	f.Data = slices.Clone(f.Data)

	r := s.measureSerial(f)
	if err := s.ctx.Err(); err != nil {
		if _, released := s.ledger.Release(entry.Key, DispositionAborted); released {
			s.metrics[d].decActive()
			s.metrics[d].dropped.Add(1)
		}
		return err
	}
	if err := s.runCommit(s.ctx, r); err != nil {
		wrapped := fmt.Errorf("channels: commit domain %d sequence %d: %w", r.Domain, r.Seq, err)
		s.stateMu.Lock()
		s.closed = true
		s.aborted = true
		if s.err == nil {
			s.err = wrapped
		}
		s.stateMu.Unlock()
		s.cancel()
		s.notifySerialWatcher()
		return wrapped
	}
	return nil
}

func (s *Session) measureSerial(f Frame) Result {
	ctx := s.ctx
	if s.systemClock && !f.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, f.Deadline)
		defer cancel()
	}
	r := Result{Domain: f.Domain, Seq: f.Seq, PTS: f.PTS, Deadline: f.Deadline}
	if r.Err = ctx.Err(); r.Err != nil {
		return r
	}
	ids, err := s.runAnalyze(ctx, f.Domain, f, s.analyzers[f.Domain])
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		r.Err = err
		return r
	}
	words := s.target.Sources[f.Domain].Words
	if len(ids) == 0 || len(ids) > s.target.Transport.MaxIDs ||
		len(ids)%s.target.Word.Positions != 0 ||
		(words != 0 && len(ids) != words*s.target.Word.Positions) {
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

// Close stops intake and drains accepted frames. Safe to call multiple times.
func (s *Session) Close() {
	if s.async {
		s.submitGate.Lock()
		s.stateMu.Lock()
		s.closed = true
		s.stateMu.Unlock()
		s.sched.Close()
		s.submitGate.Unlock()
		return
	}
	s.stateMu.Lock()
	s.closed = true
	s.stateMu.Unlock()
	s.notifySerialWatcher()
}

// Wait blocks until the Session has drained or aborted and every Ledger entry
// has been released (Ledger().Len() == 0), then returns the terminal error.
func (s *Session) Wait() error {
	<-s.done
	s.stateMu.Lock()
	err := s.err
	s.stateMu.Unlock()
	return err
}
