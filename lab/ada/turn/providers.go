package turn

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
)

const (
	// DefaultWhisperLatencyNS is the default deterministic synthetic Whisper inference latency (120 ms).
	DefaultWhisperLatencyNS = int64(120_000_000)
	// DefaultQwenTTFTNS is the default synthetic Qwen time-to-first-token (140 ms).
	DefaultQwenTTFTNS = int64(140_000_000)
	// DefaultQwenInterTokenNS is the default synthetic Qwen inter-token latency (15 ms).
	DefaultQwenInterTokenNS = int64(15_000_000)
	// DefaultQwenCancelReleaseLagNS is the default synthetic slot unwind lag after cancellation (45 ms).
	DefaultQwenCancelReleaseLagNS = int64(45_000_000)

	// DefaultWhisperModelID identifies the local resident recognizer.
	DefaultWhisperModelID = "whisper.cpp-resident-fake"
	// DefaultQwenModelID identifies the local single-slot LLM.
	DefaultQwenModelID = "qwen3-1.7b"
)

// EventType identifies an NDJSON stream event emitted to the browser renderer.
type EventType string

const (
	EventHeard  EventType = "heard"
	EventDelta  EventType = "delta"
	EventPhrase EventType = "phrase"
	EventEnd    EventType = "end"
	EventError  EventType = "error"
)

// StreamEvent is one ordered NDJSON event in a final turn response stream.
type StreamEvent struct {
	Seq         int       `json:"seq"`
	Type        EventType `json:"type"`
	SessionID   string    `json:"session"`
	TurnID      string    `json:"id"`
	Revision    int       `json:"revision"`
	Text        string    `json:"text,omitempty"`
	Error       string    `json:"error,omitempty"`
	Code        string    `json:"code,omitempty"`
	TimestampNS int64     `json:"ts_ns"`
	Final       bool      `json:"-"`
	IsDraft     bool      `json:"-"`
}

// PayloadBytes returns a deterministic upper-bound byte estimate for buffer accounting.
func (e StreamEvent) PayloadBytes() int {
	// Include JSON framing overhead plus text/error/id fields.
	return 96 + len(e.SessionID) + len(e.TurnID) + len(e.Text) + len(e.Error) + len(e.Code)
}

// Exchange stores one acknowledged user/assistant exchange in RAM (max 5 per session).
type Exchange struct {
	Epoch         uint64 `json:"epoch"`
	TurnID        string `json:"turn_id"`
	UserText      string `json:"user_text"`
	AssistantText string `json:"assistant_text"`
}

// Clock provides monotonic nanosecond timestamps and context-aware sleeps.
type Clock interface {
	NowNS() int64
	SleepNS(ctx context.Context, ns int64) error
}

// RealClock implements Clock using Go's monotonic wall clock.
type RealClock struct {
	start time.Time
}

// NewRealClock constructs a monotonic RealClock rooted at creation time.
func NewRealClock() *RealClock {
	return &RealClock{start: time.Now()}
}

func (c *RealClock) NowNS() int64 {
	return time.Since(c.start).Nanoseconds()
}

func (c *RealClock) SleepNS(ctx context.Context, ns int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ns <= 0 {
		return nil
	}
	t := time.NewTimer(time.Duration(ns))
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type clockWaiter struct {
	wakeAt int64
	ch     chan struct{}
}

// VirtualClock is a deterministic monotonic clock supporting both automatic
// sleep advancement (for fast synchronous/offline simulations) and manual
// stepping (for exact-boundary concurrency and TTL race tests), plus injectable
// deterministic jitter, delays, and faults.
type VirtualClock struct {
	mu           sync.Mutex
	now          int64
	autoAdvance  bool
	extraDelayNS int64
	jitterMaxNS  int64
	rng          *rand.Rand
	faultFn      func(ctx context.Context, ns int64) error
	waiters      []*clockWaiter
	waiterNotify chan struct{}
}

// NewVirtualClock constructs an auto-advancing deterministic VirtualClock.
func NewVirtualClock(startNS int64) *VirtualClock {
	return &VirtualClock{
		now:          startNS,
		autoAdvance:  true,
		waiterNotify: make(chan struct{}, 1),
	}
}

// NewManualVirtualClock constructs a manually stepped VirtualClock where SleepNS
// blocks until AdvanceNS/AdvanceMS/AdvanceToNS moves the clock past the deadline.
func NewManualVirtualClock(startNS int64) *VirtualClock {
	return &VirtualClock{
		now:          startNS,
		autoAdvance:  false,
		waiterNotify: make(chan struct{}, 1),
	}
}

// SetAutoAdvance toggles auto-advance mode. Enabling auto-advance wakes any waiters
// only when future sleeps or explicit Advance calls reach their target time.
func (c *VirtualClock) SetAutoAdvance(enabled bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.autoAdvance = enabled
}

// SetExtraDelayNS injects an additive sleep delay on every positive SleepNS call.
func (c *VirtualClock) SetExtraDelayNS(ns int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ns < 0 {
		ns = 0
	}
	c.extraDelayNS = ns
}

// SetDeterministicJitter enables deterministic seeded jitter in [0, maxJitterNS].
func (c *VirtualClock) SetDeterministicJitter(seed int64, maxJitterNS int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if maxJitterNS <= 0 {
		c.jitterMaxNS = 0
		c.rng = nil
		return
	}
	c.jitterMaxNS = maxJitterNS
	c.rng = rand.New(rand.NewSource(seed))
}

// SetFault installs an injectable fault callback invoked on SleepNS.
func (c *VirtualClock) SetFault(fn func(ctx context.Context, ns int64) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.faultFn = fn
}

func (c *VirtualClock) NowNS() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// AdvanceNS moves the virtual clock forward by deltaNS (ignored if <= 0) and wakes due sleepers.
func (c *VirtualClock) AdvanceNS(deltaNS int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if deltaNS > 0 {
		c.now += deltaNS
	}
	c.wakeDueLocked()
	return c.now
}

// AdvanceMS moves the virtual clock forward by deltaMS milliseconds.
func (c *VirtualClock) AdvanceMS(deltaMS int64) int64 {
	return c.AdvanceNS(deltaMS * 1_000_000)
}

// AdvanceToNS advances the clock monotonically to targetNS if targetNS > now.
func (c *VirtualClock) AdvanceToNS(targetNS int64) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if targetNS > c.now {
		c.now = targetNS
	}
	c.wakeDueLocked()
	return c.now
}

// WaiterCount returns the number of goroutines currently blocked in SleepNS.
func (c *VirtualClock) WaiterCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

// WaitForWaiters waits until at least n goroutines are blocked in SleepNS, or timeout expires.
func (c *VirtualClock) WaitForWaiters(n int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		c.mu.Lock()
		if len(c.waiters) >= n {
			c.mu.Unlock()
			return true
		}
		notify := c.waiterNotify
		c.mu.Unlock()

		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		t := time.NewTimer(min(rem, 5*time.Millisecond))
		select {
		case <-notify:
			t.Stop()
		case <-t.C:
		}
	}
}

func (c *VirtualClock) SleepNS(ctx context.Context, ns int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	faultFn := c.faultFn
	eff := ns
	if eff > 0 {
		eff += c.extraDelayNS
		if c.jitterMaxNS > 0 && c.rng != nil {
			eff += c.rng.Int63n(c.jitterMaxNS + 1)
		}
	}
	auto := c.autoAdvance
	if faultFn != nil {
		c.mu.Unlock()
		if err := faultFn(ctx, eff); err != nil {
			return err
		}
		c.mu.Lock()
		auto = c.autoAdvance
	}
	if eff <= 0 {
		c.mu.Unlock()
		return ctx.Err()
	}
	if auto {
		c.now += eff
		c.wakeDueLocked()
		c.mu.Unlock()
		return ctx.Err()
	}
	w := &clockWaiter{
		wakeAt: c.now + eff,
		ch:     make(chan struct{}),
	}
	c.waiters = append(c.waiters, w)
	select {
	case c.waiterNotify <- struct{}{}:
	default:
	}
	c.mu.Unlock()

	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		for i, cur := range c.waiters {
			if cur == w {
				c.waiters = append(c.waiters[:i], c.waiters[i+1:]...)
				break
			}
		}
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *VirtualClock) wakeDueLocked() {
	if len(c.waiters) == 0 {
		return
	}
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.wakeAt <= c.now {
			close(w.ch)
		} else {
			kept = append(kept, w)
		}
	}
	c.waiters = kept
}

// prioritySlot implements a 1-slot semaphore where final requests take priority
// over speculative draft requests when queued for the slot.
type prioritySlot struct {
	mu           sync.Mutex
	busy         bool
	finalWaiters []*slotWaiter
	draftWaiters []*slotWaiter
}

type slotWaiter struct {
	ch      chan struct{}
	granted bool
}

func (s *prioritySlot) Acquire(ctx context.Context, isFinal bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if !s.busy {
		s.busy = true
		s.mu.Unlock()
		return nil
	}
	w := &slotWaiter{ch: make(chan struct{}, 1)}
	if isFinal {
		s.finalWaiters = append(s.finalWaiters, w)
	} else {
		s.draftWaiters = append(s.draftWaiters, w)
	}
	s.mu.Unlock()

	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		if w.granted {
			// Granted concurrently with cancellation: release immediately.
			s.releaseLocked()
			s.mu.Unlock()
			return ctx.Err()
		}
		if isFinal {
			s.finalWaiters = removeSlotWaiter(s.finalWaiters, w)
		} else {
			s.draftWaiters = removeSlotWaiter(s.draftWaiters, w)
		}
		s.mu.Unlock()
		return ctx.Err()
	}
}

func (s *prioritySlot) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.releaseLocked()
}

func (s *prioritySlot) releaseLocked() {
	if len(s.finalWaiters) > 0 {
		w := s.finalWaiters[0]
		s.finalWaiters = s.finalWaiters[1:]
		w.granted = true
		w.ch <- struct{}{}
		return
	}
	if len(s.draftWaiters) > 0 {
		w := s.draftWaiters[0]
		s.draftWaiters = s.draftWaiters[1:]
		w.granted = true
		w.ch <- struct{}{}
		return
	}
	s.busy = false
}

func removeSlotWaiter(list []*slotWaiter, target *slotWaiter) []*slotWaiter {
	for i, w := range list {
		if w == target {
			return append(list[:i], list[i+1:]...)
		}
	}
	return list
}

// ASRRequest describes one recognition call into ASRProvider.
type ASRRequest struct {
	SessionID string
	TurnID    string
	Revision  int
	IsDraft   bool
	WAV       []byte
	Hint      string
}

// ASRResult carries the recognized transcript and monotonic timing telemetry.
type ASRResult struct {
	Transcript   string
	QueueStartNS int64
	StartNS      int64
	EndNS        int64
	SlotWaitNS   int64
	BusyNS       int64
	Discarded    bool
	ModelID      string
}

// ASRCallRecord captures per-call metrics for FakeWhisper.
type ASRCallRecord struct {
	CallID     int
	SessionID  string
	TurnID     string
	Revision   int
	IsDraft    bool
	QueuedAtNS int64
	StartNS    int64
	EndNS      int64
	SlotWaitNS int64
	BusyNS     int64
	Discarded  bool
	InputBytes int
	Err        string
}

// ASRStats aggregates recognizer busy and discard accounting.
type ASRStats struct {
	TotalCalls      int
	DraftCalls      int
	FinalCalls      int
	DiscardedCalls  int
	TotalBusyNS     int64
	DiscardedBusyNS int64
	TotalSlotWaitNS int64
	Calls           []ASRCallRecord
}

// ASRProvider is the interface implemented by FakeWhisper and any live recognizer adapter.
type ASRProvider interface {
	Recognize(ctx context.Context, req ASRRequest) (ASRResult, error)
	ModelID() string
}

// MakeSyntheticWAV deterministically synthesizes a valid canonical 16 kHz mono
// PCM16 WAV from an utterance tag and duration in milliseconds. Distinct tags
// yield distinct valid PCM16 waveforms; identical inputs yield byte-identical WAVs.
func MakeSyntheticWAV(tag string, durationMS int) []byte {
	if durationMS < 100 {
		durationMS = 200
	}
	n := (capture.CanonicalSampleRate * durationMS) / 1000
	sum := sha256.Sum256([]byte(tag))
	f1 := 240.0 + float64(binary.LittleEndian.Uint16(sum[0:2])%600)
	f2 := 480.0 + float64(binary.LittleEndian.Uint16(sum[2:4])%900)
	phase := float64(binary.LittleEndian.Uint16(sum[4:6])%360) * math.Pi / 180.0
	samples := make([]float32, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(capture.CanonicalSampleRate)
		v := 0.25*math.Sin(2*math.Pi*f1*t+phase) + 0.15*math.Sin(2*math.Pi*f2*t)
		samples[i] = float32(v)
	}
	wav, err := capture.EncodeWAVPCM16(samples, capture.CanonicalSampleRate)
	if err != nil {
		panic(fmt.Sprintf("MakeSyntheticWAV: %v", err))
	}
	return wav
}

// FakeWhisper implements a lock-serialized 1-slot resident recognizer matching
// whisper.cpp's non-interruptible inference contract: once an active call starts,
// it finishes its full inference duration even if canceled, drops its result if
// revoked, records busy and discarded time, and admits a waiting final next.
type FakeWhisper struct {
	clock   Clock
	modelID string
	slot    prioritySlot

	mu          sync.Mutex
	latencyNS   int64
	wavLookup   map[[32]byte]string
	resolver    func(req ASRRequest) (string, error)
	faultFn     func(req ASRRequest) error
	onStart     func(req ASRRequest)
	onFinish    func(rec ASRCallRecord)
	blockHook   func(req ASRRequest)
	callSeq     int
	calls       []ASRCallRecord
	totalBusy   int64
	discardBusy int64
	totalWait   int64
	draftCalls  int
	finalCalls  int
	discardCnt  int
}

// NewFakeWhisper constructs a deterministic FakeWhisper backed by clock.
func NewFakeWhisper(clock Clock) *FakeWhisper {
	if clock == nil {
		clock = NewVirtualClock(0)
	}
	fw := &FakeWhisper{
		clock:     clock,
		modelID:   DefaultWhisperModelID,
		latencyNS: DefaultWhisperLatencyNS,
		wavLookup: make(map[[32]byte]string),
	}
	fw.registerDefaultCorpus()
	return fw
}

func (fw *FakeWhisper) ModelID() string { return fw.modelID }

// SetLatencyNS configures the synthetic inference duration per call.
func (fw *FakeWhisper) SetLatencyNS(ns int64) {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	if ns < 0 {
		ns = 0
	}
	fw.latencyNS = ns
}

// RegisterWAV maps exact canonical PCM16 WAV bytes (keyed in RAM only) to a transcript.
func (fw *FakeWhisper) RegisterWAV(wav []byte, transcript string) {
	sum := sha256.Sum256(wav)
	fw.mu.Lock()
	defer fw.mu.Unlock()
	fw.wavLookup[sum] = transcript
}

// SetResolver installs a custom transcript resolver consulted when a WAV is not in wavLookup.
func (fw *FakeWhisper) SetResolver(fn func(req ASRRequest) (string, error)) {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	fw.resolver = fn
}

// SetFault injects an error returned after inference completes for matching requests.
func (fw *FakeWhisper) SetFault(fn func(req ASRRequest) error) {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	fw.faultFn = fn
}

// SetHooks installs optional deterministic synchronization hooks around inference.
// onStart fires immediately after acquiring the serial slot; blockHook (if set) runs
// inside the non-interruptible inference window before sleeping latencyNS.
func (fw *FakeWhisper) SetHooks(onStart func(req ASRRequest), blockHook func(req ASRRequest), onFinish func(rec ASRCallRecord)) {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	fw.onStart = onStart
	fw.blockHook = blockHook
	fw.onFinish = onFinish
}

// Stats returns a snapshot copy of all FakeWhisper call accounting.
func (fw *FakeWhisper) Stats() ASRStats {
	fw.mu.Lock()
	defer fw.mu.Unlock()
	cp := make([]ASRCallRecord, len(fw.calls))
	copy(cp, fw.calls)
	return ASRStats{
		TotalCalls:      len(fw.calls),
		DraftCalls:      fw.draftCalls,
		FinalCalls:      fw.finalCalls,
		DiscardedCalls:  fw.discardCnt,
		TotalBusyNS:     fw.totalBusy,
		DiscardedBusyNS: fw.discardBusy,
		TotalSlotWaitNS: fw.totalWait,
		Calls:           cp,
	}
}

func (fw *FakeWhisper) Recognize(ctx context.Context, req ASRRequest) (ASRResult, error) {
	if _, _, err := capture.DecodeAndValidateWAVPCM16(req.WAV, capture.DefaultMaxWAVBytes); err != nil {
		return ASRResult{ModelID: fw.modelID}, fmt.Errorf("asr: invalid canonical wav: %w", err)
	}
	queuedAt := fw.clock.NowNS()
	// Waiting for the slot IS cancellable; once acquired, the active inference call
	// cannot be interrupted mid-call (matches whisper.cpp resident contract).
	if err := fw.slot.Acquire(ctx, !req.IsDraft); err != nil {
		return ASRResult{
			QueueStartNS: queuedAt,
			Discarded:    true,
			ModelID:      fw.modelID,
		}, err
	}
	defer fw.slot.Release()

	startNS := fw.clock.NowNS()
	slotWaitNS := startNS - queuedAt
	if slotWaitNS < 0 {
		slotWaitNS = 0
	}

	fw.mu.Lock()
	latency := fw.latencyNS
	onStart := fw.onStart
	blockHook := fw.blockHook
	onFinish := fw.onFinish
	faultFn := fw.faultFn
	resolver := fw.resolver
	sum := sha256.Sum256(req.WAV)
	mapped, hasMapped := fw.wavLookup[sum]
	fw.mu.Unlock()

	if onStart != nil {
		onStart(req)
	}
	if blockHook != nil {
		blockHook(req)
	}

	// Non-interruptible inference sleep using context.Background().
	_ = fw.clock.SleepNS(context.Background(), latency)
	endNS := fw.clock.NowNS()
	busyNS := endNS - startNS
	if busyNS < 0 {
		busyNS = 0
	}

	var transcript string
	var callErr error
	discarded := ctx.Err() != nil

	if discarded {
		callErr = ctx.Err()
	} else if faultFn != nil {
		callErr = faultFn(req)
	}

	if callErr == nil {
		switch {
		case hasMapped:
			transcript = mapped
		case req.Hint != "":
			transcript = req.Hint
		case resolver != nil:
			transcript, callErr = resolver(req)
		default:
			transcript = "What is your name?"
		}
	}

	fw.mu.Lock()
	fw.callSeq++
	rec := ASRCallRecord{
		CallID:     fw.callSeq,
		SessionID:  req.SessionID,
		TurnID:     req.TurnID,
		Revision:   req.Revision,
		IsDraft:    req.IsDraft,
		QueuedAtNS: queuedAt,
		StartNS:    startNS,
		EndNS:      endNS,
		SlotWaitNS: slotWaitNS,
		BusyNS:     busyNS,
		Discarded:  discarded,
		InputBytes: len(req.WAV),
	}
	if callErr != nil {
		rec.Err = callErr.Error()
	}
	fw.calls = append(fw.calls, rec)
	fw.totalBusy += busyNS
	fw.totalWait += slotWaitNS
	if req.IsDraft {
		fw.draftCalls++
	} else {
		fw.finalCalls++
	}
	if discarded {
		fw.discardCnt++
		fw.discardBusy += busyNS
	}
	fw.mu.Unlock()

	if onFinish != nil {
		onFinish(rec)
	}

	res := ASRResult{
		Transcript:   transcript,
		QueueStartNS: queuedAt,
		StartNS:      startNS,
		EndNS:        endNS,
		SlotWaitNS:   slotWaitNS,
		BusyNS:       busyNS,
		Discarded:    discarded,
		ModelID:      fw.modelID,
	}
	return res, callErr
}

func (fw *FakeWhisper) registerDefaultCorpus() {
	defaults := []string{
		"What is your name?",
		"Give me a two-sentence explanation of why leaves change color.",
		"Suggest a melody for cello",
		"Suggest a melody for cello actually make it piano.",
		"Play something on the cello",
		"Play something on the cello actually, make that the piano.",
		"What instrument did we pick?",
		"What would a good title be",
		"What would a good title be for a story about a fox?",
		"Pick blue",
		"Pick blue no green",
		"Pick blue no green actually red.",
		"How many days are in a leap year?",
		"Which planet is closest to the sun?",
		"What gas do plants absorb during photosynthesis?",
		"What is the boiling point of water at sea level?",
		"Which ocean lies between Europe and North America?",
		"Summarize how sourdough fermentation works in two short sentences and mention wild yeast.",
		"Name three cold-weather vegetables, keep the reply under twenty words, and end with kale.",
		"Explain why bridges have expansion joints using plain language and include the word steel.",
		"Compare acoustic and electric guitars in two concise sentences without listing brands, focusing on resonance.",
		"Give two packing tips for an autumn hike, avoid technical gear jargon, and highlight wool socks.",
		"Draft a short chord progression for violin",
		"Draft a short chord progression for violin sorry, make it harp.",
		"List four examples of prime numbers",
		"List four examples of prime numbers wait, make that six.",
		"Suggest a gentle tempo for flute",
		"Suggest a gentle tempo for flute actually switch to clarinet.",
		"Give me a recipe idea with cinnamon",
		"Give me a recipe idea with cinnamon no, not cinnamon, use cardamom.",
		"Describe a warm-up routine lasting ten minutes",
		"Describe a warm-up routine lasting ten minutes make it fifteen instead.",
		"Recommend a short poem",
		"Recommend a short poem about coastal lighthouses.",
		"What is a simple snack",
		"What is a simple snack that avoids all nuts?",
		"Suggest a weekend craft project",
		"Suggest a weekend craft project using only recycled paper.",
		"Explain how shadows lengthen",
		"Explain how shadows lengthen specifically near winter solstice.",
		"Propose a calm bedtime story setting",
		"Propose a calm bedtime story setting featuring an owl in a pine forest.",
		"Softly ask why owls fly silently.",
		"Find a rhyme for mist in a quiet voice.",
		"Share one fact about ferns over gentle room noise.",
		"Think of a title with silver starting with weak consonants.",
		"Name a harbor bird spoken quietly after ambient hum.",
		"Plan a picnic for Saturday",
		"Plan a picnic for Saturday maybe Sunday",
		"Plan a picnic for Saturday maybe Sunday actually Tuesday.",
		"Choose cedar",
		"Choose cedar no wait maple",
		"Choose cedar no wait maple actually birch.",
		"Pick jazz",
		"Pick jazz or maybe folk",
		"Pick jazz or maybe folk actually chamber music.",
		"Set the quiz to three rounds",
		"Set the quiz to three rounds make it five",
		"Set the quiz to three rounds make it five actually seven.",
		"Brew jasmine tea",
		"Brew jasmine tea wait oolong",
		"Brew jasmine tea wait oolong actually chamomile.",
	}
	for _, utt := range defaults {
		fw.RegisterWAV(MakeSyntheticWAV(utt, 240), utt)
	}
}

// LLMRequest carries the immutable context snapshot for one Qwen generation call.
type LLMRequest struct {
	SessionID         string
	TurnID            string
	Revision          int
	IsDraft           bool
	Model             string
	PromptFingerprint string
	Transcript        string
	History           []Exchange
	ProviderContext   f1.ProviderContext
	RetryInstruction  string
	MaxTokens         int
}

// LLMResult summarizes timing and token metrics for one completed or canceled stream.
type LLMResult struct {
	QueueStartNS   int64
	StartNS        int64
	FirstTokenNS   *int64
	CanceledAtNS   *int64
	SlotReleasedNS int64
	SlotWaitNS     int64
	BusyNS         int64
	CancelLagNS    int64
	TokensEmitted  int
	Canceled       bool
	ModelID        string
}

// LLMCallRecord records per-call FakeQwen telemetry.
type LLMCallRecord struct {
	CallID         int
	SessionID      string
	TurnID         string
	Revision       int
	IsDraft        bool
	QueuedAtNS     int64
	StartNS        int64
	FirstTokenNS   *int64
	CanceledAtNS   *int64
	SlotReleasedNS int64
	SlotWaitNS     int64
	BusyNS         int64
	CancelLagNS    int64
	TokensEmitted  int
	Canceled       bool
	Err            string
}

// LLMStats aggregates FakeQwen usage across calls.
type LLMStats struct {
	TotalCalls         int
	DraftCalls         int
	FinalCalls         int
	CanceledCalls      int
	TotalBusyNS        int64
	DiscardedBusyNS    int64
	TotalCancelLagNS   int64
	TotalSlotWaitNS    int64
	TotalTokensEmitted int
	Calls              []LLMCallRecord
}

// LLMProvider streams answer deltas from a single generation slot.
type LLMProvider interface {
	Stream(ctx context.Context, req LLMRequest, emit func(token string) error) (LLMResult, error)
	ModelID() string
}

// FakeQwen models a single-slot cancellable LLM stream with configurable TTFT,
// inter-token latency, 128-token hard cap, and realistic slot release lag after
// caller cancellation.
type FakeQwen struct {
	clock   Clock
	modelID string
	slot    prioritySlot

	mu                 sync.Mutex
	ttftNS             int64
	interTokenNS       int64
	cancelReleaseLagNS int64
	maxTokens          int
	responses          map[string][]string
	responder          func(req LLMRequest) ([]string, error)
	faultFn            func(req LLMRequest, tokenIdx int) error
	onStart            func(req LLMRequest)
	onToken            func(req LLMRequest, idx int, token string)
	onRelease          func(rec LLMCallRecord)

	callSeq          int
	calls            []LLMCallRecord
	draftCalls       int
	finalCalls       int
	canceledCalls    int
	totalBusy        int64
	discardBusy      int64
	totalCancelLag   int64
	totalSlotWait    int64
	totalTokensEmit  int
}

// NewFakeQwen constructs a deterministic FakeQwen backed by clock.
func NewFakeQwen(clock Clock) *FakeQwen {
	if clock == nil {
		clock = NewVirtualClock(0)
	}
	return &FakeQwen{
		clock:              clock,
		modelID:            DefaultQwenModelID,
		ttftNS:             DefaultQwenTTFTNS,
		interTokenNS:       DefaultQwenInterTokenNS,
		cancelReleaseLagNS: DefaultQwenCancelReleaseLagNS,
		maxTokens:          MaxAnswerTokens,
		responses:          make(map[string][]string),
	}
}

func (fq *FakeQwen) ModelID() string { return fq.modelID }

// SetTimings configures synthetic TTFT, inter-token spacing, and post-cancel slot release lag.
func (fq *FakeQwen) SetTimings(ttftNS, interTokenNS, cancelReleaseLagNS int64) {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	if ttftNS < 0 {
		ttftNS = 0
	}
	if interTokenNS < 0 {
		interTokenNS = 0
	}
	if cancelReleaseLagNS < 0 {
		cancelReleaseLagNS = 0
	}
	fq.ttftNS = ttftNS
	fq.interTokenNS = interTokenNS
	fq.cancelReleaseLagNS = cancelReleaseLagNS
}

// SetResponse registers an explicit token sequence for an exact normalized transcript.
func (fq *FakeQwen) SetResponse(transcript string, tokens []string) {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	cp := make([]string, len(tokens))
	copy(cp, tokens)
	fq.responses[strings.ToLower(strings.TrimSpace(transcript))] = cp
}

// SetResponder installs a custom response generator.
func (fq *FakeQwen) SetResponder(fn func(req LLMRequest) ([]string, error)) {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	fq.responder = fn
}

// SetFault injects a fault at a specific token index (tokenIdx == -1 before TTFT, >= 0 before emitting tokenIdx).
func (fq *FakeQwen) SetFault(fn func(req LLMRequest, tokenIdx int) error) {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	fq.faultFn = fn
}

// SetHooks installs optional synchronization hooks for deterministic concurrency tests.
func (fq *FakeQwen) SetHooks(
	onStart func(req LLMRequest),
	onToken func(req LLMRequest, idx int, token string),
	onRelease func(rec LLMCallRecord),
) {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	fq.onStart = onStart
	fq.onToken = onToken
	fq.onRelease = onRelease
}

// Stats returns a snapshot copy of FakeQwen telemetry.
func (fq *FakeQwen) Stats() LLMStats {
	fq.mu.Lock()
	defer fq.mu.Unlock()
	cp := make([]LLMCallRecord, len(fq.calls))
	copy(cp, fq.calls)
	return LLMStats{
		TotalCalls:         len(fq.calls),
		DraftCalls:         fq.draftCalls,
		FinalCalls:         fq.finalCalls,
		CanceledCalls:      fq.canceledCalls,
		TotalBusyNS:        fq.totalBusy,
		DiscardedBusyNS:    fq.discardBusy,
		TotalCancelLagNS:   fq.totalCancelLag,
		TotalSlotWaitNS:    fq.totalSlotWait,
		TotalTokensEmitted: fq.totalTokensEmit,
		Calls:              cp,
	}
}

func (fq *FakeQwen) Stream(ctx context.Context, req LLMRequest, emit func(token string) error) (LLMResult, error) {
	queuedAt := fq.clock.NowNS()
	if err := fq.slot.Acquire(ctx, !req.IsDraft); err != nil {
		now := fq.clock.NowNS()
		return LLMResult{
			QueueStartNS:   queuedAt,
			SlotReleasedNS: now,
			Canceled:       true,
			ModelID:        fq.modelID,
		}, err
	}
	defer fq.slot.Release()

	startNS := fq.clock.NowNS()
	slotWaitNS := startNS - queuedAt
	if slotWaitNS < 0 {
		slotWaitNS = 0
	}

	fq.mu.Lock()
	ttftNS := fq.ttftNS
	interTokenNS := fq.interTokenNS
	cancelLagNS := fq.cancelReleaseLagNS
	capTokens := fq.maxTokens
	if req.MaxTokens > 0 && req.MaxTokens < capTokens {
		capTokens = req.MaxTokens
	}
	if capTokens <= 0 || capTokens > MaxAnswerTokens {
		capTokens = MaxAnswerTokens
	}
	responder := fq.responder
	faultFn := fq.faultFn
	onStart := fq.onStart
	onToken := fq.onToken
	onRelease := fq.onRelease
	customTokens, hasCustom := fq.responses[strings.ToLower(strings.TrimSpace(req.Transcript))]
	fq.mu.Unlock()

	if onStart != nil {
		onStart(req)
	}

	var (
		firstTokenNS *int64
		canceledAtNS *int64
		cancelLagAct int64
		tokensEmit   int
		canceled     bool
		streamErr    error
	)

	finishCancelLag := func(err error) {
		canceled = true
		streamErr = err
		cAt := fq.clock.NowNS()
		canceledAtNS = &cAt
		// Model actual slot unwind lag after cancellation: caller abort does NOT free the slot instantaneously!
		if cancelLagNS > 0 {
			_ = fq.clock.SleepNS(context.Background(), cancelLagNS)
		}
		cancelLagAct = fq.clock.NowNS() - cAt
		if cancelLagAct < 0 {
			cancelLagAct = 0
		}
	}

	if faultFn != nil {
		if err := faultFn(req, -1); err != nil {
			streamErr = err
		}
	}

	var tokens []string
	if streamErr == nil {
		if err := fq.clock.SleepNS(ctx, ttftNS); err != nil {
			finishCancelLag(err)
		} else {
			if hasCustom && req.RetryInstruction == "" {
				tokens = append([]string(nil), customTokens...)
			} else if responder != nil {
				tokens, streamErr = responder(req)
			} else {
				tokens = defaultQwenTokens(req)
			}
		}
	}

	if streamErr == nil {
		if len(tokens) > capTokens {
			tokens = tokens[:capTokens]
		}
		for i, tok := range tokens {
			if err := ctx.Err(); err != nil {
				finishCancelLag(err)
				break
			}
			if faultFn != nil {
				if err := faultFn(req, i); err != nil {
					streamErr = err
					break
				}
			}
			if i > 0 && interTokenNS > 0 {
				if err := fq.clock.SleepNS(ctx, interTokenNS); err != nil {
					finishCancelLag(err)
					break
				}
			}
			if firstTokenNS == nil {
				t := fq.clock.NowNS()
				firstTokenNS = &t
			}
			if err := emit(tok); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					finishCancelLag(err)
				} else {
					streamErr = err
				}
				break
			}
			tokensEmit++
			if onToken != nil {
				onToken(req, i, tok)
			}
		}
	}

	releasedNS := fq.clock.NowNS()
	busyNS := releasedNS - startNS
	if busyNS < 0 {
		busyNS = 0
	}

	fq.mu.Lock()
	fq.callSeq++
	rec := LLMCallRecord{
		CallID:         fq.callSeq,
		SessionID:      req.SessionID,
		TurnID:         req.TurnID,
		Revision:       req.Revision,
		IsDraft:        req.IsDraft,
		QueuedAtNS:     queuedAt,
		StartNS:        startNS,
		FirstTokenNS:   firstTokenNS,
		CanceledAtNS:   canceledAtNS,
		SlotReleasedNS: releasedNS,
		SlotWaitNS:     slotWaitNS,
		BusyNS:         busyNS,
		CancelLagNS:    cancelLagAct,
		TokensEmitted:  tokensEmit,
		Canceled:       canceled,
	}
	if streamErr != nil {
		rec.Err = streamErr.Error()
	}
	fq.calls = append(fq.calls, rec)
	fq.totalBusy += busyNS
	fq.totalSlotWait += slotWaitNS
	fq.totalCancelLag += cancelLagAct
	fq.totalTokensEmit += tokensEmit
	if req.IsDraft {
		fq.draftCalls++
	} else {
		fq.finalCalls++
	}
	if canceled {
		fq.canceledCalls++
		fq.discardBusy += busyNS
	}
	fq.mu.Unlock()

	if onRelease != nil {
		onRelease(rec)
	}

	res := LLMResult{
		QueueStartNS:   queuedAt,
		StartNS:        startNS,
		FirstTokenNS:   firstTokenNS,
		CanceledAtNS:   canceledAtNS,
		SlotReleasedNS: releasedNS,
		SlotWaitNS:     slotWaitNS,
		BusyNS:         busyNS,
		CancelLagNS:    cancelLagAct,
		TokensEmitted:  tokensEmit,
		Canceled:       canceled,
		ModelID:        fq.modelID,
	}
	return res, streamErr
}

// TokenizeWords splits text into deterministic streaming word chunks preserving spaces.
func TokenizeWords(text string) []string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return nil
	}
	out := make([]string, len(fields))
	for i, f := range fields {
		if i == 0 {
			out[i] = f
		} else {
			out[i] = " " + f
		}
	}
	return out
}

func defaultQwenTokens(req LLMRequest) []string {
	low := strings.ToLower(strings.TrimSpace(req.Transcript))

	// Explicit F1 retry instruction overrides opener-only injection.
	if req.RetryInstruction != "" {
		return TokenizeWords("I am ready to continue directly with your current topic and build on the details you shared.")
	}

	// Opener injection test hooks.
	if strings.Contains(low, "[inject-opener-only]") {
		return TokenizeWords("What's on your mind?")
	}
	if strings.Contains(low, "[inject-opener-trailing]") {
		return TokenizeWords("We can explore harmonies in D minor. What's on your mind?")
	}
	if strings.Contains(low, "[inject-opener-double]") {
		return TokenizeWords("What's on your mind? So, what's on your mind today?")
	}

	// Memory follow-up recall: inspect acknowledged history only.
	if strings.Contains(low, "what instrument") || strings.Contains(low, "which instrument") ||
		strings.Contains(low, "second part") || strings.Contains(low, "did we pick") ||
		strings.Contains(low, "what did we choose") || strings.Contains(low, "remember what") {
		for i := len(req.History) - 1; i >= 0; i-- {
			h := strings.ToLower(req.History[i].UserText + " " + req.History[i].AssistantText)
			switch {
			case strings.Contains(h, "piano"):
				return TokenizeWords("We picked the piano, so let us add a warm left-hand accompaniment for the piano melody.")
			case strings.Contains(h, "harp"):
				return TokenizeWords("We picked the harp, so we can arpeggiate the next phrase softly.")
			case strings.Contains(h, "clarinet"):
				return TokenizeWords("We picked the clarinet, so we can keep the phrasing smooth and legato.")
			case strings.Contains(h, "cello"):
				return TokenizeWords("We picked the cello, so we can build a resonant low harmony.")
			}
		}
		return TokenizeWords("We have not locked in an instrument yet; tell me which one you would like.")
	}

	// Proof case and P3: cello -> piano correction.
	if strings.Contains(low, "piano") {
		return TokenizeWords("Here is a bright piano idea in G major with gentle arpeggiated chords and an uplifting melody.")
	}
	if strings.Contains(low, "cello") {
		return TokenizeWords("Here is a warm cello idea in G major with long lyrical bowing and rich resonance.")
	}

	// Pilot cases P1, P2, P4, P5.
	switch {
	case strings.Contains(low, "what is your name"):
		return TokenizeWords("My name is Ada, your local conversational assistant.")
	case strings.Contains(low, "leaves change color"):
		return TokenizeWords("Leaves change color in autumn because trees stop making green chlorophyll as daylight shortens. That reveals yellow and orange pigments that were present in the leaves all summer.")
	case strings.Contains(low, "fox"):
		return TokenizeWords("A great title for a story about a fox is The Lantern Trail of the Red Fox.")
	case strings.Contains(low, "good title be"):
		return TokenizeWords("A good title could be Quiet Horizons at Dusk.")
	case strings.Contains(low, "actually red"):
		return TokenizeWords("I will go with red for a bold and vibrant choice.")
	case strings.Contains(low, "no green"):
		return TokenizeWords("I will go with green for a calm and balanced choice.")
	case strings.Contains(low, "pick blue"):
		return TokenizeWords("I will go with blue for a steady and crisp choice.")
	}

	// Confirmation H1.
	switch {
	case strings.Contains(low, "leap year"):
		return TokenizeWords("There are 366 days in a leap year.")
	case strings.Contains(low, "closest to the sun"):
		return TokenizeWords("Mercury is the planet closest to the sun.")
	case strings.Contains(low, "photosynthesis"):
		return TokenizeWords("Plants absorb carbon dioxide during photosynthesis.")
	case strings.Contains(low, "boiling point"):
		return TokenizeWords("Water boils at 100 degrees Celsius at sea level.")
	case strings.Contains(low, "europe and north america"):
		return TokenizeWords("The Atlantic Ocean lies between Europe and North America.")
	}

	// Confirmation H2.
	switch {
	case strings.Contains(low, "sourdough"):
		return TokenizeWords("Sourdough fermentation uses wild yeast and lactic acid bacteria to leaven dough naturally. Those cultures produce mild acids that develop flavor and tender crumb.")
	case strings.Contains(low, "cold-weather vegetables"):
		return TokenizeWords("Spinach, carrots, and hearty winter kale.")
	case strings.Contains(low, "expansion joints"):
		return TokenizeWords("Bridges have expansion joints so concrete and steel can safely expand in summer heat and shrink in winter cold.")
	case strings.Contains(low, "acoustic and electric guitars"):
		return TokenizeWords("Acoustic guitars project sound through hollow body resonance, while electric guitars sense string motion with pickups and depend less on natural resonance.")
	case strings.Contains(low, "autumn hike"):
		return TokenizeWords("Pack light layers for crisp trail air and bring warm wool socks to keep your feet dry.")
	}

	// Confirmation H3 (corrections: final overrides superseded fact completely).
	switch {
	case strings.Contains(low, "harp"):
		return TokenizeWords("Try a gentle harp progression moving from C major to A minor and F major.")
	case strings.Contains(low, "violin"):
		return TokenizeWords("Try a flowing violin progression moving from D minor to A minor.")
	case strings.Contains(low, "make that six"):
		return TokenizeWords("Here are six prime numbers: 2, 3, 5, 7, 11, and 13.")
	case strings.Contains(low, "four examples of prime"):
		return TokenizeWords("Here are four prime numbers: 2, 3, 5, and 7.")
	case strings.Contains(low, "clarinet"):
		return TokenizeWords("A gentle tempo for clarinet is around 76 beats per minute with smooth phrasing.")
	case strings.Contains(low, "flute"):
		return TokenizeWords("A gentle tempo for flute is around 80 beats per minute with airy phrasing.")
	case strings.Contains(low, "cardamom"):
		return TokenizeWords("Simmer warm pears with crushed cardamom pods and a touch of honey.")
	case strings.Contains(low, "cinnamon"):
		return TokenizeWords("Simmer warm apples with ground cinnamon and a touch of honey.")
	case strings.Contains(low, "fifteen"):
		return TokenizeWords("Try a fifteen minute warm-up with five minutes of mobility, five of light cardio, and five of dynamic stretches.")
	case strings.Contains(low, "ten minutes"):
		return TokenizeWords("Try a ten minute warm-up with gentle stretches and brisk walking.")
	}

	// Confirmation H4 (qualifiers).
	switch {
	case strings.Contains(low, "lighthouses"):
		return TokenizeWords("A fitting poem about coastal lighthouses is The Lighthouse by Henry Wadsworth Longfellow.")
	case strings.Contains(low, "short poem"):
		return TokenizeWords("A classic short poem is Stopping by Woods on a Snowy Evening.")
	case strings.Contains(low, "avoids all nuts"):
		return TokenizeWords("A simple nut-free snack is crisp apple slices paired with mild cheddar cheese.")
	case strings.Contains(low, "simple snack"):
		return TokenizeWords("A simple snack is yogurt topped with fresh berries.")
	case strings.Contains(low, "recycled paper"):
		return TokenizeWords("Fold folded gift boxes or hand-bound notebooks using only recycled paper.")
	case strings.Contains(low, "weekend craft"):
		return TokenizeWords("Try painting small clay coasters over the weekend.")
	case strings.Contains(low, "winter solstice"):
		return TokenizeWords("Shadows lengthen most near winter solstice because the sun travels its lowest arc across the sky.")
	case strings.Contains(low, "shadows lengthen"):
		return TokenizeWords("Shadows lengthen whenever the sun sits lower on the horizon.")
	case strings.Contains(low, "pine forest"):
		return TokenizeWords("Picture a calm bedtime story with a quiet owl perched above a snow-dusted pine forest.")
	case strings.Contains(low, "bedtime story"):
		return TokenizeWords("Picture a calm bedtime story set beside a quiet mountain lake.")
	}

	// Confirmation H5.
	switch {
	case strings.Contains(low, "owls fly silently"):
		return TokenizeWords("Owls fly silently because serrated wing edges break up airflow and muffle sound.")
	case strings.Contains(low, "rhyme for mist"):
		return TokenizeWords("A clean rhyme for mist is kissed or list.")
	case strings.Contains(low, "ferns"):
		return TokenizeWords("Ferns grow from tiny spores beneath their fronds instead of producing seeds.")
	case strings.Contains(low, "silver"):
		return TokenizeWords("A vivid title is Silver Echoes Across the Bay.")
	case strings.Contains(low, "harbor bird"):
		return TokenizeWords("A common harbor bird is the coastal herring gull.")
	}

	// Confirmation H6 (double hesitations: latest intent only).
	switch {
	case strings.Contains(low, "tuesday"):
		return TokenizeWords("Let us plan the picnic for Tuesday afternoon with light sandwiches and fruit.")
	case strings.Contains(low, "sunday"):
		return TokenizeWords("Let us plan the picnic for Sunday afternoon.")
	case strings.Contains(low, "saturday"):
		return TokenizeWords("Let us plan the picnic for Saturday afternoon.")
	case strings.Contains(low, "birch"):
		return TokenizeWords("Birch is a bright, pale wood with a clean fine grain.")
	case strings.Contains(low, "maple"):
		return TokenizeWords("Maple is a dense hardwood with a smooth finish.")
	case strings.Contains(low, "cedar"):
		return TokenizeWords("Cedar is an aromatic softwood prized outdoors.")
	case strings.Contains(low, "chamber music"):
		return TokenizeWords("Chamber music offers intimate interplay between small acoustic ensembles.")
	case strings.Contains(low, "folk"):
		return TokenizeWords("Folk music highlights storytelling and acoustic melodies.")
	case strings.Contains(low, "jazz"):
		return TokenizeWords("Jazz brings lively improvisation and swing.")
	case strings.Contains(low, "seven"):
		return TokenizeWords("The quiz is set to seven rounds with balanced difficulty.")
	case strings.Contains(low, "five"):
		return TokenizeWords("The quiz is set to five rounds.")
	case strings.Contains(low, "three rounds"):
		return TokenizeWords("The quiz is set to three rounds.")
	case strings.Contains(low, "chamomile"):
		return TokenizeWords("Steep chamomile blossoms for five minutes for a soothing herbal tea.")
	case strings.Contains(low, "oolong"):
		return TokenizeWords("Steep oolong leaves in hot water for three minutes.")
	case strings.Contains(low, "jasmine"):
		return TokenizeWords("Steep jasmine green tea gently for two minutes.")
	}

	// Boundary X1 and general fallback.
	switch {
	case strings.Contains(low, "pine"):
		return TokenizeWords("Start with oak for strength and add pine for lightness.")
	case strings.Contains(low, "brass"):
		return TokenizeWords("Start with copper for warmth and add brass for brightness.")
	case strings.Contains(low, "canyon"):
		return TokenizeWords("Start with the river and follow it down into the canyon.")
	case strings.Contains(low, "harmonies"):
		return TokenizeWords("Harmonies deepen when you voice a warm triad with a gentle suspended fourth.")
	}

	return TokenizeWords("I heard your request and am ready to help directly.")
}

// SinkViolation records a protocol or safety invariant failure observed by RendererSink.
type SinkViolation struct {
	Code    string
	Message string
	Event   StreamEvent
}

// RendererSink models the fake browser consumer/renderer, enforcing strict Ada 07
// browser invariants: no pre-final emissions, exact session/turn/revision match,
// strict sequence ordering without gaps or duplicates, no events after end/error,
// and never restarting aloud after partial playback.
type RendererSink struct {
	mu               sync.Mutex
	sessionID        string
	turnID           string
	expectedRevision *int
	events           []StreamEvent
	violations       []SinkViolation
	lastSeq          int
	lastTS           int64
	hasLastTS        bool
	heardText        string
	visibleText      strings.Builder
	spokenPhrases    []string
	ended            bool
	errored          bool
	stopped          bool
	partialPlayback  bool
	completedPlay    bool
	firstHeardNS     *int64
	firstDeltaNS     *int64
	firstPhraseNS    *int64
	endNS            *int64
	onEvent          func(ev StreamEvent)
}

// NewRendererSink binds a fake browser consumer to a specific final session and turn.
// Pass expectedRevision != nil to also require every event to match that revision.
func NewRendererSink(sessionID, turnID string, expectedRevision *int) *RendererSink {
	var revCopy *int
	if expectedRevision != nil {
		v := *expectedRevision
		revCopy = &v
	}
	return &RendererSink{
		sessionID:        sessionID,
		turnID:           turnID,
		expectedRevision: revCopy,
	}
}

// SetOnEvent installs an optional callback invoked after each accepted event.
func (r *RendererSink) SetOnEvent(fn func(ev StreamEvent)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onEvent = fn
}

// Accept validates and records one incoming StreamEvent.
func (r *RendererSink) Accept(ev StreamEvent) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	fail := func(code, msg string) error {
		r.violations = append(r.violations, SinkViolation{Code: code, Message: msg, Event: ev})
		return fmt.Errorf("renderer sink [%s]: %s", code, msg)
	}

	// 1. Never accept pre-final / draft emissions.
	if ev.IsDraft || !ev.Final {
		return fail("pre_final_emission", "rejected draft or non-final event")
	}
	// 2. Reject events after terminal end or error.
	if r.ended {
		return fail("event_after_end", fmt.Sprintf("received %s seq=%d after end", ev.Type, ev.Seq))
	}
	if r.errored {
		return fail("event_after_error", fmt.Sprintf("received %s seq=%d after terminal error", ev.Type, ev.Seq))
	}
	// 3. Reject events after local stop (and never restart aloud after partial playback).
	if r.stopped {
		if r.partialPlayback && (ev.Type == EventPhrase || ev.Type == EventDelta) {
			return fail("restart_after_partial_playback", "attempted output after stop following partial playback")
		}
		return fail("event_after_stop", fmt.Sprintf("received %s seq=%d after stop", ev.Type, ev.Seq))
	}
	// 4. Enforce session, turn, and revision match.
	if r.sessionID != "" && ev.SessionID != r.sessionID {
		return fail("session_mismatch", fmt.Sprintf("got session %q want %q", ev.SessionID, r.sessionID))
	}
	if r.turnID != "" && ev.TurnID != r.turnID {
		return fail("turn_mismatch", fmt.Sprintf("got turn %q want %q", ev.TurnID, r.turnID))
	}
	if r.expectedRevision != nil && ev.Revision != *r.expectedRevision {
		return fail("revision_mismatch", fmt.Sprintf("got revision %d want %d", ev.Revision, *r.expectedRevision))
	}
	// 5. Enforce strict sequence continuity (1, 2, 3, ...) with zero gaps or duplicates.
	if ev.Seq <= r.lastSeq {
		return fail("duplicate_seq", fmt.Sprintf("duplicate or out-of-order seq %d (last=%d)", ev.Seq, r.lastSeq))
	}
	if ev.Seq != r.lastSeq+1 {
		return fail("sequence_gap", fmt.Sprintf("sequence gap: got %d want %d", ev.Seq, r.lastSeq+1))
	}
	// 6. Enforce monotonic timestamps.
	if r.hasLastTS && ev.TimestampNS < r.lastTS {
		return fail("non_monotonic_ts", fmt.Sprintf("timestamp %d < previous %d", ev.TimestampNS, r.lastTS))
	}

	r.lastSeq = ev.Seq
	r.lastTS = ev.TimestampNS
	r.hasLastTS = true
	r.events = append(r.events, ev)

	ts := ev.TimestampNS
	switch ev.Type {
	case EventHeard:
		r.heardText = ev.Text
		if r.firstHeardNS == nil {
			r.firstHeardNS = &ts
		}
	case EventDelta:
		r.visibleText.WriteString(ev.Text)
		if r.firstDeltaNS == nil {
			r.firstDeltaNS = &ts
		}
	case EventPhrase:
		r.spokenPhrases = append(r.spokenPhrases, ev.Text)
		r.partialPlayback = true
		if r.firstPhraseNS == nil {
			r.firstPhraseNS = &ts
		}
	case EventEnd:
		r.ended = true
		r.endNS = &ts
		if !r.stopped && !r.errored {
			r.completedPlay = true
		}
	case EventError:
		r.errored = true
		r.completedPlay = false
	default:
		return fail("unknown_event_type", fmt.Sprintf("unknown event type %q", ev.Type))
	}

	cb := r.onEvent
	if cb != nil {
		// Release lock during callback to avoid deadlocks if callback inspects sink.
		r.mu.Unlock()
		cb(ev)
		r.mu.Lock()
	}
	return nil
}

// Stop simulates user stop / playback interruption on the browser renderer.
// Once stopped, playback cannot complete or restart aloud.
func (r *RendererSink) Stop() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stopped = true
	r.completedPlay = false
}

// Events returns a copy of all accepted stream events.
func (r *RendererSink) Events() []StreamEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]StreamEvent, len(r.events))
	copy(cp, r.events)
	return cp
}

// Violations returns a copy of all recorded invariant violations.
func (r *RendererSink) Violations() []SinkViolation {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]SinkViolation, len(r.violations))
	copy(cp, r.violations)
	return cp
}

func (r *RendererSink) HeardText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.heardText
}

func (r *RendererSink) VisibleText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.visibleText.String()
}

func (r *RendererSink) SpokenPhrases() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	cp := make([]string, len(r.spokenPhrases))
	copy(cp, r.spokenPhrases)
	return cp
}

func (r *RendererSink) HasEnded() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ended
}

func (r *RendererSink) HasError() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.errored
}

func (r *RendererSink) PartialPlayback() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.partialPlayback
}

func (r *RendererSink) PlaybackOK() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ended && !r.errored && !r.stopped && r.completedPlay && len(r.violations) == 0
}

func (r *RendererSink) FirstHeardNS() *int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return copyTS(r.firstHeardNS)
}

func (r *RendererSink) FirstDeltaNS() *int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return copyTS(r.firstDeltaNS)
}

func (r *RendererSink) FirstPhraseNS() *int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return copyTS(r.firstPhraseNS)
}

func (r *RendererSink) EndNS() *int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return copyTS(r.endNS)
}

func copyTS(p *int64) *int64 {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

func tsPtr(v int64) *int64 {
	return &v
}
