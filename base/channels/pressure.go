package channels

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	// ErrInputTooLarge indicates a submission exceeded its per-source byte cap
	// before reaching the scheduler. It wraps ErrInput.
	ErrInputTooLarge = fmt.Errorf("%w: exceeds per-source input limit", ErrInput)

	// ErrBackpressure indicates a reliable source (Dialogue, Routing, Captions)
	// has a blocked sequence from an earlier ErrFull and refuses to admit a
	// different sequence ahead of it.
	ErrBackpressure = errors.New("channels: reliable source backpressure; retry blocked sequence")

	// ErrStale indicates unsent work was discarded before submission because its
	// deadline had already passed. It wraps context.DeadlineExceeded.
	ErrStale = fmt.Errorf("channels: stale unsent work discarded: %w", context.DeadlineExceeded)
)

// BackpressurePolicy classifies how each domain handles queue saturation and
// deadline expiry per base/channels/SWARM.md.
type BackpressurePolicy uint8

const (
	// PolicyReliable retains the exact source sequence on ErrFull and refuses to
	// admit newer events ahead of it. Never silently drops.
	PolicyReliable BackpressurePolicy = iota
	// PolicyAudioGap preserves the continuous original PCM stream, advances the
	// sample clock on an analysis gap, and flags a predictor discontinuity.
	PolicyAudioGap
	// PolicyVideoDiscard discards stale or saturated unsent work with a counter,
	// bypasses late edits, and flags a predictor discontinuity.
	PolicyVideoDiscard
	// PolicyStillRetry performs bounded retries on saturation and explicitly
	// surfaces failure if retries are exhausted. Never silently drops.
	PolicyStillRetry
)

// ParseBackpressurePolicy converts a manifest backpressure policy string into
// its BackpressurePolicy enum value.
func ParseBackpressurePolicy(name string) (BackpressurePolicy, bool) {
	switch name {
	case "reliable":
		return PolicyReliable, true
	case "audio_gap":
		return PolicyAudioGap, true
	case "video_discard":
		return PolicyVideoDiscard, true
	case "still_retry":
		return PolicyStillRetry, true
	default:
		return PolicyReliable, false
	}
}

// PolicyFor returns the production backpressure policy for domain d directly
// from Production().Sources[d].Backpressure.
func PolicyFor(d Domain) BackpressurePolicy {
	if d < Count {
		if p, ok := ParseBackpressurePolicy(Production().Sources[d].Backpressure); ok {
			return p
		}
	}
	return PolicyReliable
}

// IsReliable reports whether domain d must never silently drop or reorder on ErrFull.
func IsReliable(d Domain) bool {
	return PolicyFor(d) == PolicyReliable
}

// IsMedia reports whether domain d carries continuous or visual media with an
// original-stream bypass path.
func IsMedia(d Domain) bool {
	switch d {
	case Audio, Noise, Video, Motion, Still:
		return true
	default:
		return false
	}
}

// Default per-source input byte caps enforced before Submit. The global ceiling
// (1,382,400 bytes) fits a normalized 720p YUV420p frame; smaller sources are
// capped tightly ahead of Submit.
const (
	DefaultDialogueMaxInput = 64 * 1024 // 64 KiB UTF-8 message window
	DefaultRoutingMaxInput  = 16 * 1024 // 16 KiB machine event window
	DefaultCaptionsMaxInput = 16 * 1024 // 16 KiB timed caption revision window
	DefaultAudioMaxInput    = 16 * 1024 // 16 KiB stereo PCM hop / spectral window
	DefaultNoiseMaxInput    = 16 * 1024 // 16 KiB stereo PCM hop / spectral window
)

// DefaultInputLimits returns the per-source input byte limits directly from
// Production().Sources[d].MaxInput.
func DefaultInputLimits() [Count]int {
	cfg := Production()
	maxFrame := cfg.Scheduling.MaxInput
	var limits [Count]int
	for d := range Count {
		v := cfg.Sources[d].MaxInput
		if v <= 0 {
			v = maxFrame
		}
		limits[d] = min(v, maxFrame)
	}
	return limits
}

// ResolveInputLimits merges optional caller per-source caps with cfg's
// per-source manifest limits, clamping every positive cap to [1, cfg.Scheduling.MaxInput].
func ResolveInputLimits(cfg Config, overrides [Count]int) [Count]int {
	limits := DefaultInputLimits()
	ceiling := cfg.Scheduling.MaxInput
	for d := range Count {
		if int(d) < len(cfg.Sources) && cfg.Sources[d].MaxInput > 0 {
			limits[d] = min(cfg.Sources[d].MaxInput, ceiling)
		}
		if overrides[d] > 0 {
			limits[d] = min(overrides[d], ceiling)
		} else {
			limits[d] = min(limits[d], ceiling)
		}
	}
	return limits
}

// ProcessingGoalFor returns the locked local processing goal for domain d from
// Production().Sources[d].GoalMS.
func ProcessingGoalFor(d Domain) time.Duration {
	cfg := Production()
	if d < Count && cfg.Sources[d].GoalMS > 0 {
		return time.Duration(cfg.Sources[d].GoalMS) * time.Millisecond
	}
	return time.Duration(cfg.Scheduling.GoalMS) * time.Millisecond
}

// WireProfileFor maps effective Features to the documented wire profile:
//
//   - Profile 4: shared 200,000-slot pool with repeat gate and redistribution (default)
//   - Profile 5: eight private 25,000-slot partitions with repeat gate
//   - Profile 1: direct adaptive packing (no living vocabulary)
//   - Profile 0: direct fixed 20-byte words (no adaptive packing or temporary IDs)
func WireProfileFor(f Features) int {
	if !f.Packing {
		return 0
	}
	if !f.Living {
		return 1
	}
	if !f.Shared || !f.Redistribute {
		return 5
	}
	return 4
}

// HasWireFeatureDiff reports whether any epoch-scoped wire feature differs.
func HasWireFeatureDiff(a, b Features) bool {
	return a.Packing != b.Packing ||
		a.Living != b.Living ||
		a.Shared != b.Shared ||
		a.Redistribute != b.Redistribute
}

// HasMediaFeatureDiff reports whether any live-toggleable media feature differs.
func HasMediaFeatureDiff(a, b Features) bool {
	return a.Restore != b.Restore || a.Enhance != b.Enhance
}

// HasSchedulingDiff reports whether independent async scheduling differs.
func HasSchedulingDiff(a, b Features) bool {
	return a.Async != b.Async
}

// domainPressure tracks per-domain sequencing, reliable backpressure retention,
// and discontinuity flags for predictor history resets.
type domainPressure struct {
	mu            sync.Mutex
	seen          bool
	lastAccepted  uint64
	hasBlocked    bool
	blockedSeq    uint64
	discontinuity bool
	discGen       uint64
}

// PressureController enforces per-source input limits, sequence monotonicity,
// reliable blocked-sequence retention, and discontinuity flags across all eight domains.
type PressureController struct {
	limits [Count]int
	lanes  [Count]domainPressure
}

// NewPressureController builds a PressureController for the resolved limits.
func NewPressureController(limits [Count]int) *PressureController {
	return &PressureController{limits: limits}
}

// Limit returns the enforced input byte cap for domain d.
func (p *PressureController) Limit(d Domain) int {
	if d >= Count {
		return 0
	}
	return p.limits[d]
}

// Limits returns a copy of all per-source input byte caps.
func (p *PressureController) Limits() [Count]int {
	return p.limits
}

// ValidateInput checks domain bounds and per-source input byte caps BEFORE Submit.
func (p *PressureController) ValidateInput(d Domain, data []byte) error {
	if d >= Count || len(data) == 0 {
		return ErrInput
	}
	if len(data) > p.limits[d] {
		return fmt.Errorf("%w: domain %d got %d bytes (limit %d)", ErrInputTooLarge, d, len(data), p.limits[d])
	}
	return nil
}

// NextSeq returns the next sequence number to use for domain d. If a reliable
// domain has a retained blocked sequence from ErrFull, NextSeq returns that
// exact same sequence so the caller retries in source order.
func (p *PressureController) NextSeq(d Domain) uint64 {
	if d >= Count {
		return 0
	}
	l := &p.lanes[d]
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hasBlocked {
		return l.blockedSeq
	}
	if !l.seen {
		return 0
	}
	return l.lastAccepted + 1
}

// CheckAdmission validates sequence ordering and reliable backpressure rules
// before attempting submission. It does not mutate accepted state.
func (p *PressureController) CheckAdmission(d Domain, seq uint64) error {
	if d >= Count {
		return ErrInput
	}
	l := &p.lanes[d]
	l.mu.Lock()
	defer l.mu.Unlock()
	if IsReliable(d) && l.hasBlocked {
		if seq != l.blockedSeq {
			return fmt.Errorf("%w: domain %d blocked at seq %d, refused seq %d", ErrBackpressure, d, l.blockedSeq, seq)
		}
		return nil
	}
	if l.seen && seq <= l.lastAccepted {
		return ErrOrder
	}
	return nil
}

// RecordAccepted commits seq as accepted for domain d, clearing any retained
// reliable blocked sequence and consuming any pending discontinuity flag.
// Returns true if a discontinuity was pending and should trigger a predictor reset.
func (p *PressureController) RecordAccepted(d Domain, seq uint64) (discontinuity bool) {
	l := &p.lanes[d]
	l.mu.Lock()
	l.seen = true
	l.lastAccepted = seq
	l.hasBlocked = false
	l.blockedSeq = 0
	discontinuity = l.discontinuity
	l.discontinuity = false
	l.mu.Unlock()
	return discontinuity
}

// RecordAcceptedGen commits seq as accepted for domain d and clears a pending
// discontinuity only if no newer discontinuity generation was recorded since
// seenGen was snapshot-read.
func (p *PressureController) RecordAcceptedGen(d Domain, seq uint64, seenGen uint64) (discontinuity bool) {
	l := &p.lanes[d]
	l.mu.Lock()
	l.seen = true
	l.lastAccepted = seq
	l.hasBlocked = false
	l.blockedSeq = 0
	discontinuity = l.discontinuity
	if l.discGen == seenGen {
		l.discontinuity = false
	}
	l.mu.Unlock()
	return discontinuity
}

// RecordReliableBlocked retains seq as the blocked sequence for a reliable
// domain after ErrFull so no later sequence can be admitted ahead of it.
func (p *PressureController) RecordReliableBlocked(d Domain, seq uint64) {
	if !IsReliable(d) {
		return
	}
	l := &p.lanes[d]
	l.mu.Lock()
	if !l.hasBlocked {
		l.hasBlocked = true
		l.blockedSeq = seq
	}
	l.mu.Unlock()
}

// BlockedSeq returns the currently retained blocked sequence for domain d, if any.
func (p *PressureController) BlockedSeq(d Domain) (uint64, bool) {
	if d >= Count {
		return 0, false
	}
	l := &p.lanes[d]
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.blockedSeq, l.hasBlocked
}

// MarkDiscontinuity flags domain d so the next accepted observation triggers a
// predictor history reset.
func (p *PressureController) MarkDiscontinuity(d Domain) {
	if d >= Count {
		return
	}
	l := &p.lanes[d]
	l.mu.Lock()
	l.discontinuity = true
	l.discGen++
	l.mu.Unlock()
}

// HasDiscontinuity reports whether domain d has an unconsumed discontinuity.
func (p *PressureController) HasDiscontinuity(d Domain) bool {
	if d >= Count {
		return false
	}
	l := &p.lanes[d]
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.discontinuity
}

// PeekDiscontinuity reports whether domain d currently has a pending discontinuity
// without clearing it.
func (p *PressureController) PeekDiscontinuity(d Domain) bool {
	return p.HasDiscontinuity(d)
}

// PeekDiscontinuityGen returns the pending discontinuity state and generation
// without clearing it.
func (p *PressureController) PeekDiscontinuityGen(d Domain) (bool, uint64) {
	if d >= Count {
		return false, 0
	}
	l := &p.lanes[d]
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.discontinuity, l.discGen
}

// ConsumeDiscontinuity reports and clears a pending discontinuity for domain d.
func (p *PressureController) ConsumeDiscontinuity(d Domain) bool {
	if d >= Count {
		return false
	}
	l := &p.lanes[d]
	l.mu.Lock()
	defer l.mu.Unlock()
	v := l.discontinuity
	l.discontinuity = false
	return v
}
