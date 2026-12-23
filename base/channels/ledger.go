package channels

import (
	"errors"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// ErrDuplicateEntry is returned when attempting to insert a ledger entry whose
// (Epoch, Domain, Seq) key is already active in the ledger.
var ErrDuplicateEntry = errors.New("channels: duplicate ledger entry")

// Clock provides local monotonic timestamps for arrival ordering, deadlines,
// and playout bindings. Never transmit local clock readings as remote wall time.
type Clock interface {
	Now() time.Time
}

// SystemClock reads the host monotonic/wall clock via time.Now.
type SystemClock struct{}

// Now returns the current host time.
func (SystemClock) Now() time.Time { return time.Now() }

func isSystemClock(c Clock) bool {
	if c == nil {
		return true
	}
	_, ok := c.(SystemClock)
	return ok
}

// ManualClock is a deterministic, thread-safe Clock for repeatable tests and
// offline replay harnesses.
type ManualClock struct {
	mu  sync.RWMutex
	now time.Time
}

// NewManualClock returns a ManualClock initialized to start (or Unix epoch if zero).
func NewManualClock(start time.Time) *ManualClock {
	if start.IsZero() {
		start = time.Unix(0, 0).UTC()
	}
	return &ManualClock{now: start}
}

// Now returns the current synthetic time.
func (c *ManualClock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.now
}

// Advance moves the clock forward by d and returns the new timestamp.
func (c *ManualClock) Advance(d time.Duration) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return c.now
}

// Set sets the clock to t.
func (c *ManualClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// PlayoutClock binds a local Clock to a session playout origin so the host can
// derive local monotonic deadlines from presentation timestamps (PTS).
type PlayoutClock struct {
	mu     sync.RWMutex
	clock  Clock
	origin time.Time
}

// NewPlayoutClock creates a PlayoutClock anchored at clock.Now().
func NewPlayoutClock(clock Clock) *PlayoutClock {
	if clock == nil {
		clock = SystemClock{}
	}
	return &PlayoutClock{
		clock:  clock,
		origin: clock.Now(),
	}
}

// Now returns the current local clock time.
func (p *PlayoutClock) Now() time.Time {
	p.mu.RLock()
	c := p.clock
	p.mu.RUnlock()
	return c.Now()
}

// Origin returns the local playout start time.
func (p *PlayoutClock) Origin() time.Time {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.origin
}

// Elapsed returns local time elapsed since Origin.
func (p *PlayoutClock) Elapsed() time.Duration {
	p.mu.RLock()
	c, origin := p.clock, p.origin
	p.mu.RUnlock()
	return c.Now().Sub(origin)
}

// DeadlineFor derives a local absolute deadline for a frame at presentation
// offset pts with the given processing/playout budget. Never transmit this
// local timestamp as remote wall time.
func (p *PlayoutClock) DeadlineFor(pts, budget time.Duration) time.Time {
	p.mu.RLock()
	origin := p.origin
	p.mu.RUnlock()
	return origin.Add(pts).Add(budget)
}

// SampleClock tracks continuous PCM sample indices for audio/noise streams,
// advancing monotonically across both analyzed hops and analysis gaps.
type SampleClock struct {
	mu            sync.Mutex
	sampleRate    int
	hopFrames     int
	nextSample    uint64
	gapCount      uint64
	gapSamples    uint64
	discontinuity bool
}

// NewSampleClock constructs a SampleClock. Non-positive rate or hop values
// default to the locked production audio settings (44,100 Hz, 512 frames).
func NewSampleClock(sampleRate, hopFrames int) *SampleClock {
	cfg := Production()
	if sampleRate <= 0 {
		sampleRate = cfg.Media.Rate
	}
	if hopFrames <= 0 {
		hopFrames = cfg.Media.Hop
	}
	return &SampleClock{
		sampleRate: sampleRate,
		hopFrames:  hopFrames,
	}
}

// SampleRate returns the configured audio sample rate in Hz.
func (sc *SampleClock) SampleRate() int { return sc.sampleRate }

// HopFrames returns the default hop length in stereo frames.
func (sc *SampleClock) HopFrames() int { return sc.hopFrames }

// Position returns the next sample index to be produced.
func (sc *SampleClock) Position() uint64 {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.nextSample
}

// PTS returns the presentation offset corresponding to Position().
func (sc *SampleClock) PTS() time.Duration {
	return sc.PTSFor(sc.Position())
}

// PTSFor converts a sample index into a time.Duration without int64 overflow.
func (sc *SampleClock) PTSFor(sampleIndex uint64) time.Duration {
	sr := uint64(sc.sampleRate)
	sec := sampleIndex / sr
	rem := sampleIndex % sr
	return time.Duration(sec)*time.Second + time.Duration(rem)*time.Second/time.Duration(sr)
}

// Advance moves the sample clock forward by frames (defaulting to HopFrames
// when frames <= 0) and returns the starting sample index and PTS of the block.
func (sc *SampleClock) Advance(frames int) (startSample uint64, pts time.Duration) {
	if frames <= 0 {
		frames = sc.hopFrames
	}
	sc.mu.Lock()
	startSample = sc.nextSample
	sc.nextSample += uint64(frames)
	sc.mu.Unlock()
	return startSample, sc.PTSFor(startSample)
}

// SyncTo advances the clock so Position() is at least sampleIndex+frames
// without moving backward. Used when a caller supplies an explicit SampleIndex.
func (sc *SampleClock) SyncTo(sampleIndex uint64, frames int) {
	if frames <= 0 {
		frames = sc.hopFrames
	}
	end := sampleIndex + uint64(frames)
	sc.mu.Lock()
	if end > sc.nextSample {
		sc.nextSample = end
	}
	sc.mu.Unlock()
}

// AdvanceGap advances the sample clock across an analysis gap (such as queue
// saturation or stale expiry), preserving continuous original playback timing
// and flagging a discontinuity so downstream predictors reset their history.
func (sc *SampleClock) AdvanceGap(frames int) (startSample uint64, pts time.Duration) {
	if frames <= 0 {
		frames = sc.hopFrames
	}
	sc.mu.Lock()
	startSample = sc.nextSample
	sc.nextSample += uint64(frames)
	sc.gapCount++
	sc.gapSamples += uint64(frames)
	sc.discontinuity = true
	sc.mu.Unlock()
	return startSample, sc.PTSFor(startSample)
}

// HasDiscontinuity reports whether an unconsumed audio gap discontinuity is pending.
func (sc *SampleClock) HasDiscontinuity() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.discontinuity
}

// ConsumeDiscontinuity reports and clears a pending discontinuity flag.
func (sc *SampleClock) ConsumeDiscontinuity() bool {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	d := sc.discontinuity
	sc.discontinuity = false
	return d
}

// Gaps returns the total count of analysis gaps and skipped sample frames.
func (sc *SampleClock) Gaps() (count uint64, samples uint64) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.gapCount, sc.gapSamples
}

// Reset clears the sample clock position, gap counters, and discontinuity state.
func (sc *SampleClock) Reset() {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	sc.nextSample = 0
	sc.gapCount = 0
	sc.gapSamples = 0
	sc.discontinuity = false
}

// EntryKey uniquely identifies one observation inside a host-owned Ledger.
type EntryKey struct {
	Epoch  uint64
	Domain Domain
	Seq    uint64
}

// Disposition records how a ledger entry exited the runtime.
type Disposition uint8

const (
	DispositionPending Disposition = iota
	DispositionDelivered
	DispositionDiscarded
	DispositionBypassed
	DispositionExpired
	DispositionFailed
	DispositionAborted
	DispositionRetried
)

// String returns a stable label for the disposition.
func (d Disposition) String() string {
	switch d {
	case DispositionPending:
		return "pending"
	case DispositionDelivered:
		return "delivered"
	case DispositionDiscarded:
		return "discarded"
	case DispositionBypassed:
		return "bypassed"
	case DispositionExpired:
		return "expired"
	case DispositionFailed:
		return "failed"
	case DispositionAborted:
		return "aborted"
	case DispositionRetried:
		return "retried"
	default:
		return "unknown"
	}
}

// RevisionMeta carries sender-local application message, cue, 64-bit revision,
// and fragment metadata bound to an observation until delivery or explicit
// discard. These counters are strictly separate from transport wire headers
// (Header.SourceSeq, Header.StreamSeq, Header.Revision uint32, Header.FragGroup):
// Revision uint64 is never cast into the 32-bit transport header field and only
// reaches a remote peer when encoded inside an authenticated application payload.
type RevisionMeta struct {
	MessageID     string
	CueID         string
	Revision      uint64
	FragmentIndex uint32
	FragmentCount uint32
	Final         bool
}

// InputHandle is an immutable handle to host-owned input or original media
// retained in the Ledger until delivery or explicit discard. OnRelease, if set,
// is invoked at most once when the entry is terminally released from the Ledger
// and must never block.
type InputHandle struct {
	ID        uint64
	Size      int
	Ref       any
	OnRelease func()
	data      []byte
}

// NewBytesHandle creates an immutable InputHandle by cloning data once.
func NewBytesHandle(id uint64, data []byte, ref any, onRelease func()) InputHandle {
	cp := slices.Clone(data)
	return InputHandle{
		ID:        id,
		Size:      len(cp),
		Ref:       ref,
		OnRelease: onRelease,
		data:      cp,
	}
}

// Bytes returns a fresh copy of the immutable byte snapshot (nil if none was stored).
func (h InputHandle) Bytes() []byte {
	return slices.Clone(h.data)
}

// LedgerEntry stores host-owned immutable metadata and input handles for one
// observation. EntryKey.Seq (sender-local LedgerSeq), ArrivalSeq, SampleIndex,
// and Input.ID (capture identity) remain local to the originating peer; wire
// transport commits a contiguous SourceSeq per delivered window and transmits
// only HasParentPTS/ParentPTS for explicit cross-stream pairing (never infer
// missing capture identity from PTS alone).
type LedgerEntry struct {
	Key            EntryKey
	ArrivalSeq     uint64
	ArrivedAt      time.Time
	PTS            time.Duration
	HasParentPTS   bool
	ParentPTS      time.Duration
	HasSampleIndex bool
	SampleIndex    uint64
	Deadline       time.Time
	Meta           RevisionMeta
	Discontinuity  bool
	Input          InputHandle
	Disposition    Disposition
	Analyzed       bool
}

// LedgerStats exposes counts-only telemetry for a Ledger.
type LedgerStats struct {
	Put             uint64
	Active          uint64
	HighWater       uint64
	Delivered       uint64
	Discarded       uint64
	Bypassed        uint64
	Expired         uint64
	Failed          uint64
	Aborted         uint64
	Retried         uint64
	ActiveByDomain  [Count]uint64
	HighWaterDomain [Count]uint64
}

// Ledger is a host-owned, concurrency-safe registry keyed by (Epoch, Domain, Seq)
// that retains immutable input handles, timestamps, revision/fragment metadata,
// shared ParentPTS links, and deadlines until delivery or explicit discard.
type Ledger struct {
	mu           sync.Mutex
	clock        Clock
	nextArrival  uint64
	entries      map[EntryKey]*ledgerSlot
	activeDomain [Count]uint64
	hwDomain     [Count]uint64
	hwTotal      uint64
	putCount     atomic.Uint64
	delivered    atomic.Uint64
	discarded    atomic.Uint64
	bypassed     atomic.Uint64
	expired      atomic.Uint64
	failed       atomic.Uint64
	aborted      atomic.Uint64
	retried      atomic.Uint64
}

type ledgerSlot struct {
	entry    LedgerEntry
	released bool
}

// NewLedger constructs an empty host-owned Ledger using clock (defaults to SystemClock).
func NewLedger(clock Clock) *Ledger {
	if clock == nil {
		clock = SystemClock{}
	}
	return &Ledger{
		clock:   clock,
		entries: make(map[EntryKey]*ledgerSlot),
	}
}

// Put registers entry in the ledger, assigning a strictly monotonic ArrivalSeq
// and ArrivedAt timestamp separate from PTS.
func (l *Ledger) Put(entry LedgerEntry) (LedgerEntry, error) {
	if entry.Key.Domain >= Count {
		return LedgerEntry{}, ErrInput
	}
	now := l.clock.Now()
	l.mu.Lock()
	if _, exists := l.entries[entry.Key]; exists {
		l.mu.Unlock()
		return LedgerEntry{}, ErrDuplicateEntry
	}
	l.nextArrival++
	entry.ArrivalSeq = l.nextArrival
	if entry.ArrivedAt.IsZero() {
		entry.ArrivedAt = now
	}
	entry.Disposition = DispositionPending
	entry.Analyzed = false
	if len(entry.Input.data) > 0 {
		entry.Input.data = slices.Clone(entry.Input.data)
		if entry.Input.Size == 0 {
			entry.Input.Size = len(entry.Input.data)
		}
	}
	l.entries[entry.Key] = &ledgerSlot{entry: entry}
	l.activeDomain[entry.Key.Domain]++
	if l.activeDomain[entry.Key.Domain] > l.hwDomain[entry.Key.Domain] {
		l.hwDomain[entry.Key.Domain] = l.activeDomain[entry.Key.Domain]
	}
	if total := uint64(len(l.entries)); total > l.hwTotal {
		l.hwTotal = total
	}
	l.mu.Unlock()
	l.putCount.Add(1)
	return cloneEntry(entry), nil
}

// Get returns a copy of the active entry for key, if present.
func (l *Ledger) Get(key EntryKey) (LedgerEntry, bool) {
	l.mu.Lock()
	slot, ok := l.entries[key]
	if !ok {
		l.mu.Unlock()
		return LedgerEntry{}, false
	}
	out := cloneEntry(slot.entry)
	l.mu.Unlock()
	return out, true
}

// Has reports whether key is currently active in the ledger.
func (l *Ledger) Has(key EntryKey) bool {
	l.mu.Lock()
	_, ok := l.entries[key]
	l.mu.Unlock()
	return ok
}

// MarkAnalyzed records that the analyzer stage completed for key.
func (l *Ledger) MarkAnalyzed(key EntryKey) bool {
	l.mu.Lock()
	slot, ok := l.entries[key]
	if ok {
		slot.entry.Analyzed = true
	}
	l.mu.Unlock()
	return ok
}

// Release removes key from the ledger, sets its final Disposition, and invokes
// Input.OnRelease (outside the lock) at most once.
func (l *Ledger) Release(key EntryKey, disp Disposition) (LedgerEntry, bool) {
	out, onRelease, ok := l.releaseDeferred(key, disp)
	if !ok {
		return LedgerEntry{}, false
	}
	if onRelease != nil {
		onRelease()
	}
	return out, true
}

// releaseDeferred removes key from the ledger, records disp, and returns any
// single-shot Input.OnRelease hook so the caller can invoke it after dropping
// external locks (such as Session.submitGate).
func (l *Ledger) releaseDeferred(key EntryKey, disp Disposition) (LedgerEntry, func(), bool) {
	l.mu.Lock()
	slot, ok := l.entries[key]
	if !ok {
		l.mu.Unlock()
		return LedgerEntry{}, nil, false
	}
	delete(l.entries, key)
	l.activeDomain[key.Domain]--
	slot.entry.Disposition = disp
	var onRelease func()
	if !slot.released {
		slot.released = true
		onRelease = slot.entry.Input.OnRelease
	}
	out := cloneEntry(slot.entry)
	l.mu.Unlock()

	l.countDisposition(disp)
	return out, onRelease, true
}

// rollback removes a retryable entry without invoking Input.OnRelease because
// the caller retains ownership of the handle for retry.
func (l *Ledger) rollback(key EntryKey, disp Disposition) bool {
	l.mu.Lock()
	_, ok := l.entries[key]
	if !ok {
		l.mu.Unlock()
		return false
	}
	delete(l.entries, key)
	l.activeDomain[key.Domain]--
	l.mu.Unlock()
	l.countDisposition(disp)
	return true
}

// ReleaseEpoch releases all active entries belonging to epoch with disp.
func (l *Ledger) ReleaseEpoch(epoch uint64, disp Disposition) []LedgerEntry {
	l.mu.Lock()
	var released []LedgerEntry
	var hooks []func()
	for k, slot := range l.entries {
		if k.Epoch != epoch {
			continue
		}
		delete(l.entries, k)
		l.activeDomain[k.Domain]--
		slot.entry.Disposition = disp
		if !slot.released && slot.entry.Input.OnRelease != nil {
			slot.released = true
			hooks = append(hooks, slot.entry.Input.OnRelease)
		}
		released = append(released, cloneEntry(slot.entry))
	}
	l.mu.Unlock()

	for range released {
		l.countDisposition(disp)
	}
	for _, fn := range hooks {
		fn()
	}
	sort.Slice(released, func(i, j int) bool {
		return released[i].ArrivalSeq < released[j].ArrivalSeq
	})
	return released
}

// ReleaseAll releases every active entry across all epochs with disp.
func (l *Ledger) ReleaseAll(disp Disposition) []LedgerEntry {
	l.mu.Lock()
	released := make([]LedgerEntry, 0, len(l.entries))
	hooks := make([]func(), 0, len(l.entries))
	for k, slot := range l.entries {
		delete(l.entries, k)
		l.activeDomain[k.Domain]--
		slot.entry.Disposition = disp
		if !slot.released && slot.entry.Input.OnRelease != nil {
			slot.released = true
			hooks = append(hooks, slot.entry.Input.OnRelease)
		}
		released = append(released, cloneEntry(slot.entry))
	}
	l.mu.Unlock()

	for range released {
		l.countDisposition(disp)
	}
	for _, fn := range hooks {
		fn()
	}
	sort.Slice(released, func(i, j int) bool {
		return released[i].ArrivalSeq < released[j].ArrivalSeq
	})
	return released
}

// ByParentPTS returns all active entries in epoch linked by parentPTS, ordered
// by ArrivalSeq. This links paired Audio/Noise and Video/Motion observations.
func (l *Ledger) ByParentPTS(epoch uint64, parentPTS time.Duration) []LedgerEntry {
	l.mu.Lock()
	var out []LedgerEntry
	for k, slot := range l.entries {
		if k.Epoch == epoch && slot.entry.HasParentPTS && slot.entry.ParentPTS == parentPTS {
			out = append(out, cloneEntry(slot.entry))
		}
	}
	l.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].ArrivalSeq < out[j].ArrivalSeq
	})
	return out
}

// Len returns the number of currently active (unreleased) ledger entries.
func (l *Ledger) Len() int {
	l.mu.Lock()
	n := len(l.entries)
	l.mu.Unlock()
	return n
}

// Counts returns active entry counts per domain.
func (l *Ledger) Counts() [Count]int {
	l.mu.Lock()
	var out [Count]int
	for d := range Count {
		out[d] = int(l.activeDomain[d])
	}
	l.mu.Unlock()
	return out
}

// HighWater returns the peak simultaneous active entries observed in the ledger.
func (l *Ledger) HighWater() uint64 {
	l.mu.Lock()
	hw := l.hwTotal
	l.mu.Unlock()
	return hw
}

// Stats returns a counts-only snapshot of ledger activity.
func (l *Ledger) Stats() LedgerStats {
	l.mu.Lock()
	s := LedgerStats{
		Put:             l.putCount.Load(),
		Active:          uint64(len(l.entries)),
		HighWater:       l.hwTotal,
		Delivered:       l.delivered.Load(),
		Discarded:       l.discarded.Load(),
		Bypassed:        l.bypassed.Load(),
		Expired:         l.expired.Load(),
		Failed:          l.failed.Load(),
		Aborted:         l.aborted.Load(),
		Retried:         l.retried.Load(),
		ActiveByDomain:  l.activeDomain,
		HighWaterDomain: l.hwDomain,
	}
	l.mu.Unlock()
	return s
}

func (l *Ledger) countDisposition(disp Disposition) {
	switch disp {
	case DispositionDelivered:
		l.delivered.Add(1)
	case DispositionDiscarded:
		l.discarded.Add(1)
	case DispositionBypassed:
		l.bypassed.Add(1)
	case DispositionExpired:
		l.expired.Add(1)
	case DispositionFailed:
		l.failed.Add(1)
	case DispositionAborted:
		l.aborted.Add(1)
	case DispositionRetried:
		l.retried.Add(1)
	}
}

func cloneEntry(e LedgerEntry) LedgerEntry {
	if len(e.Input.data) > 0 {
		e.Input.data = slices.Clone(e.Input.data)
	}
	// Do not leak OnRelease outside the ledger owner so callers cannot double-invoke it.
	e.Input.OnRelease = nil
	return e
}
