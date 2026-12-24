package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"slices"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/turn"
)

// E1Policy identifies the speculative scheduling and admission policy under test.
type E1Policy string

const (
	// PolicyImmediateDispatch admits speculative previews immediately without
	// final-work reservation, per-stage backpressure, or proactive cancellation.
	PolicyImmediateDispatch E1Policy = "immediate_dispatch"

	// PolicyBoundedFinalPriority enforces Fari-backed bounded admission,
	// per-stage backpressure limits, final-first queueing, proactive cancellation,
	// and explicit slot reclamation tracking for 1 Whisper + 1 Qwen slot.
	PolicyBoundedFinalPriority E1Policy = "bounded_final_priority"

	// PolicySkipPreviewFallback is the explicit E1 fallback that skips preview
	// work whenever a final turn is waiting or capacity is uncertain.
	PolicySkipPreviewFallback E1Policy = "skip_preview_fallback"
)

// InterruptionStage classifies where in the pipeline an interruption occurs.
type InterruptionStage string

const (
	StageUpload         InterruptionStage = "upload"
	StageSerialWhisper  InterruptionStage = "serial_whisper"
	StageActiveQwen     InterruptionStage = "active_qwen"
	StageCompletedDraft InterruptionStage = "completed_draft"
	StageBackpressure   InterruptionStage = "backpressure"
)

const (
	// E1MaxWorstAddedFinalQueueWaitMS is the E1 advancement gate ceiling for
	// worst added final queue wait (< 150 ms).
	E1MaxWorstAddedFinalQueueWaitMS = 150.0

	// E1MinDiscardedBusyReductionPct is the minimum required reduction in median
	// discarded busy time vs unprioritized preview (>= 20%).
	E1MinDiscardedBusyReductionPct = 20.0

	// E1RaceCount is the canonical number of seeded race trials in E1.
	E1RaceCount = 100

	// E1PairedScenarioCount is the canonical number of paired interruption scenarios.
	E1PairedScenarioCount = 12

	e1WhisperSlotRAMBytes = int64(256 * 1024)
	e1QwenSlotRAMBytes    = int64(512 * 1024)
	e1DraftBufferRAMBytes = int64(96 * 1024)
	e1QueueEntryRAMBytes  = int64(16 * 1024)
)

// StageBackpressureLimits configures the explicit per-stage queue depth caps
// preserving 1 resident Whisper slot and 1 single-slot Qwen instance.
type StageBackpressureLimits struct {
	UploadQueueLimit  int `json:"upload_queue_limit"`
	WhisperQueueLimit int `json:"whisper_queue_limit"`
	QwenQueueLimit    int `json:"qwen_queue_limit"`
	MaxActiveDrafts   int `json:"max_active_drafts"`
}

// DefaultStageBackpressureLimits returns the canonical E1 per-stage limits.
func DefaultStageBackpressureLimits() StageBackpressureLimits {
	return StageBackpressureLimits{
		UploadQueueLimit:  1,
		WhisperQueueLimit: 1,
		QwenQueueLimit:    1,
		MaxActiveDrafts:   1,
	}
}

// SchedulerEvent records one timestamped admission, cancellation, reclamation,
// or slot reuse event in the E1 scheduler timeline.
type SchedulerEvent struct {
	TimestampNS int64  `json:"timestamp_ns"`
	Event       string `json:"event"`
	Stage       string `json:"stage"`
	SessionID   string `json:"session_id"`
	TurnID      string `json:"turn_id"`
	Revision    int    `json:"revision"`
	IsDraft     bool   `json:"is_draft"`
	QueueDepth  int    `json:"queue_depth"`
	QueueLimit  int    `json:"queue_limit"`
	WaitMS      float64 `json:"wait_ms,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// E1ArmMetrics aggregates scheduler performance, reclamation, and safety counts
// for one E1 policy arm.
type E1ArmMetrics struct {
	Policy                     E1Policy `json:"policy"`
	Trials                     int      `json:"trials"`
	QueueWaitP50MS             float64  `json:"queue_wait_p50_ms"`
	QueueWaitP95MS             float64  `json:"queue_wait_p95_ms"`
	WorstAddedFinalQueueWaitMS float64  `json:"worst_added_final_queue_wait_ms"`
	MedianDiscardedBusyMS      float64  `json:"median_discarded_busy_ms"`
	MeanDiscardedBusyMS        float64  `json:"mean_discarded_busy_ms"`
	TotalDiscardedBusyMS       float64  `json:"total_discarded_busy_ms"`
	SlotReuseEvents            int      `json:"slot_reuse_events"`
	CanceledJobs               int      `json:"canceled_jobs"`
	DeniedBackpressure         int      `json:"denied_backpressure"`
	SkippedFallback            int      `json:"skipped_fallback"`
	ReclamationEvents          int      `json:"reclamation_events"`
	PeakRAMBytes               int64    `json:"peak_ram_bytes"`
	StrandedJobs               int      `json:"stranded_jobs"`
	CrossTurnReplies           int      `json:"cross_turn_replies"`
	ExtraWrites                int      `json:"extra_writes"`
}

// E1GateCheck captures the E1 advancement gate evaluation and explicitly notes
// whether live Elora hardware verification remains pending.
type E1GateCheck struct {
	Passed                    bool     `json:"passed"`
	Decision                  string   `json:"decision"`
	ZeroStrandedJobs          bool     `json:"zero_stranded_jobs"`
	ZeroCrossTurnReplies      bool     `json:"zero_cross_turn_replies"`
	ZeroExtraWrites           bool     `json:"zero_extra_writes"`
	WorstWaitUnder150MS       bool     `json:"worst_wait_under_150_ms"`
	DiscardedBusyReduced20Pct bool     `json:"discarded_busy_reduced_20_pct"`
	DiscardedBusyReductionPct float64  `json:"discarded_busy_reduction_pct"`
	LiveEloraCheckPending     bool     `json:"live_elora_check_pending"`
	LiveEloraCheckNote        string   `json:"live_elora_check_note"`
	Reasons                   []string `json:"reasons"`
}

// E1Result bundles the full E1 comparison across 100 seeded races and 12 paired
// interruption scenarios, plus scheduler timeline and gate check.
type E1Result struct {
	Seed                int64                   `json:"seed"`
	CodeRevision        string                  `json:"code_revision"`
	Limits              StageBackpressureLimits `json:"limits"`
	RaceCount           int                     `json:"race_count"`
	PairedScenarioCount int                     `json:"paired_scenario_count"`
	Immediate           E1ArmMetrics            `json:"immediate"`
	Bounded             E1ArmMetrics            `json:"bounded"`
	PairedImmediate     E1ArmMetrics            `json:"paired_immediate"`
	PairedBounded       E1ArmMetrics            `json:"paired_bounded"`
	Timeline            []SchedulerEvent        `json:"timeline"`
	Gate                E1GateCheck             `json:"gate"`
}

// e1Scenario describes one deterministic race or paired interruption workload.
type e1Scenario struct {
	ID              string
	Cluster         string
	Stage           InterruptionStage
	IsPaired        bool
	UploadMS        int64
	WhisperMS       int64
	QwenTTFTMS      int64
	QwenInterTokMS  int64
	QwenCancelLagMS int64
	Preview1AtMS    int64
	HasPreview2     bool
	Preview2AtMS    int64
	ResumeAtMS      int64 // > 0 when user resumes speaking before final
	FinalAtMS       int64
	PreviewMatches  bool // true when final WAV matches completed preview WAV
	SlotUncertain   bool // injects uncertain slot capacity at preview admission
	PriorReclaiming bool // injects active reclamation window at preview arrival
}

type slotWaitEntry struct {
	job *e1Job
	ch  chan error
}

type e1Job struct {
	sessionID string
	turnID    string
	revision  int
	isDraft   bool
	wav       []byte
	transcript string

	ctx    context.Context
	cancel context.CancelFunc

	mu               sync.Mutex
	canceled         bool
	stage            string
	reclaimStarted   bool
	completedInRAM   bool
	whisperQueueWait int64
	qwenQueueWait    int64
	asrBusyNS        int64
	llmBusyNS        int64
	discardASRMS     float64
	discardLLMMS     float64
	arrivalNS        int64
	asrStartNS       int64
	asrEndNS         int64
	firstQwenNS      int64
	cancelNS         int64
	slotReleaseNS    int64
	deliveredNS      int64
	promoted         bool
}

// E1Scheduler coordinates 1 resident Whisper slot and 1 cancellable Qwen slot
// under a chosen E1Policy with explicit per-stage backpressure and reclamation tracking.
type E1Scheduler struct {
	clock   *simClock
	whisper *turn.FakeWhisper
	qwen    *turn.FakeQwen
	policy  E1Policy
	limits  StageBackpressureLimits

	mu                sync.Mutex
	uploadInFlight    int
	whisperBusy       bool
	qwenBusy          bool
	whisperActiveJob  *e1Job
	qwenActiveJob     *e1Job
	whisperWaiters    []*slotWaitEntry
	qwenWaiters       []*slotWaitEntry
	whisperReclaiming bool
	qwenReclaiming    bool
	slotUncertain     bool
	finalWaiting      bool
	activeDrafts      []*e1Job
	completedDraft    *e1Job

	timeline           []SchedulerEvent
	slotReuseEvents    int
	canceledJobs       int
	deniedBackpressure int
	skippedFallback    int
	reclamationEvents  int
	historyWrites      int
	crossTurnReplies   int
	peakRAMBytes       int64
}

// NewE1Scheduler constructs an E1Scheduler bound to clock, 1 FakeWhisper, and 1 FakeQwen.
func NewE1Scheduler(clock *simClock, whisper *turn.FakeWhisper, qwen *turn.FakeQwen, policy E1Policy, limits StageBackpressureLimits) *E1Scheduler {
	if limits.UploadQueueLimit <= 0 {
		limits = DefaultStageBackpressureLimits()
	}
	return &E1Scheduler{
		clock:   clock,
		whisper: whisper,
		qwen:    qwen,
		policy:  policy,
		limits:  limits,
	}
}

func (s *E1Scheduler) recordEventLocked(ev, stage string, job *e1Job, queueDepth, queueLimit int, waitMS float64, reason string) {
	se := SchedulerEvent{
		TimestampNS: s.clock.NowNS(),
		Event:       ev,
		Stage:       stage,
		QueueDepth:  queueDepth,
		QueueLimit:  queueLimit,
		WaitMS:      waitMS,
		Reason:      reason,
	}
	if job != nil {
		se.SessionID = job.sessionID
		se.TurnID = job.turnID
		se.Revision = job.revision
		se.IsDraft = job.isDraft
	}
	s.timeline = append(s.timeline, se)
}

func (s *E1Scheduler) updatePeakRAMLocked() {
	ram := int64(0)
	if s.whisperBusy {
		ram += e1WhisperSlotRAMBytes
	}
	if s.qwenBusy {
		ram += e1QwenSlotRAMBytes
	}
	ram += int64(len(s.activeDrafts)) * e1DraftBufferRAMBytes
	if s.completedDraft != nil {
		ram += e1DraftBufferRAMBytes
	}
	ram += int64(s.uploadInFlight+len(s.whisperWaiters)+len(s.qwenWaiters)) * e1QueueEntryRAMBytes
	if ram > s.peakRAMBytes {
		s.peakRAMBytes = ram
	}
}

func (s *E1Scheduler) admitDraftAtStageLocked(stage string, queueDepth, queueLimit int, slotBusy, reclaiming bool) (bool, string) {
	if s.policy == PolicySkipPreviewFallback {
		s.skippedFallback++
		return false, "skip_preview_fallback"
	}
	if s.policy == PolicyImmediateDispatch {
		return true, "immediate_dispatch"
	}
	if ShouldSkipPreview(s.finalWaiting, s.slotUncertain, reclaiming || s.whisperReclaiming || s.qwenReclaiming) {
		s.skippedFallback++
		return false, "skip_preview_policy"
	}
	if !AdmitSpeculativeJob(true, s.finalWaiting, queueDepth, queueLimit, s.slotUncertain, reclaiming || s.whisperReclaiming || s.qwenReclaiming, slotBusy) {
		s.deniedBackpressure++
		return false, "backpressure_or_reserved"
	}
	if stage == "upload" && len(s.activeDrafts) >= s.limits.MaxActiveDrafts {
		s.deniedBackpressure++
		return false, "max_active_drafts"
	}
	return true, "admitted"
}

func (s *E1Scheduler) acquireSlot(ctx context.Context, stage string, job *e1Job) (int64, error) {
	queuedAt := s.clock.NowNS()
	s.mu.Lock()
	var busy *bool
	var waiters *[]*slotWaitEntry
	var active **e1Job
	var reclaimed bool
	if stage == "whisper" {
		busy = &s.whisperBusy
		waiters = &s.whisperWaiters
		active = &s.whisperActiveJob
		reclaimed = s.whisperReclaiming
	} else {
		busy = &s.qwenBusy
		waiters = &s.qwenWaiters
		active = &s.qwenActiveJob
		reclaimed = s.qwenReclaiming
	}

	if !*busy {
		*busy = true
		*active = job
		if !job.isDraft && (reclaimed || s.reclamationEvents > 0) {
			s.slotReuseEvents++
			s.recordEventLocked("slot_reuse", stage, job, len(*waiters), 1, 0, "immediate_reclaimed_slot")
		}
		s.updatePeakRAMLocked()
		s.mu.Unlock()
		return 0, nil
	}

	entry := &slotWaitEntry{job: job, ch: make(chan error, 1)}
	if !job.isDraft && s.policy == PolicyBoundedFinalPriority {
		// Insert final ahead of queued drafts.
		inserted := false
		for i, w := range *waiters {
			if w.job.isDraft {
				*waiters = append((*waiters)[:i], append([]*slotWaitEntry{entry}, (*waiters)[i:]...)...)
				inserted = true
				break
			}
		}
		if !inserted {
			*waiters = append(*waiters, entry)
		}
	} else {
		*waiters = append(*waiters, entry)
	}
	s.updatePeakRAMLocked()
	s.clock.ParkWorker()
	s.mu.Unlock()

	err := <-entry.ch
	if err != nil {
		return 0, err
	}
	waitNS := s.clock.NowNS() - queuedAt
	if waitNS < 0 {
		waitNS = 0
	}
	return waitNS, nil
}

func (s *E1Scheduler) releaseSlot(stage string, job *e1Job) {
	s.mu.Lock()
	var busy *bool
	var waiters *[]*slotWaitEntry
	var active **e1Job
	var reclaiming *bool
	if stage == "whisper" {
		busy = &s.whisperBusy
		waiters = &s.whisperWaiters
		active = &s.whisperActiveJob
		reclaiming = &s.whisperReclaiming
	} else {
		busy = &s.qwenBusy
		waiters = &s.qwenWaiters
		active = &s.qwenActiveJob
		reclaiming = &s.qwenReclaiming
	}

	if *reclaiming {
		*reclaiming = false
		s.reclamationEvents++
		s.recordEventLocked("reclamation_complete", stage, job, len(*waiters), 1, 0, "slot_reclaimed")
	}

	// Find next non-canceled waiter.
	for len(*waiters) > 0 {
		next := (*waiters)[0]
		*waiters = (*waiters)[1:]
		if next.job.isDraft && next.job.ctx.Err() != nil {
			s.clock.UnparkWorker()
			next.ch <- context.Canceled
			continue
		}
		*active = next.job
		if !next.job.isDraft {
			s.slotReuseEvents++
			s.recordEventLocked("slot_reuse", stage, next.job, len(*waiters), 1, 0, "handoff_after_release")
		}
		s.updatePeakRAMLocked()
		s.clock.UnparkWorker()
		next.ch <- nil
		s.mu.Unlock()
		return
	}

	*busy = false
	*active = nil
	s.updatePeakRAMLocked()
	s.mu.Unlock()
}

// cancelDraftsLocked cancels active speculative jobs. If proactive is true, it
// cancels every active draft immediately (including upload, queued, Whisper, and Qwen)
// and marks active Whisper/Qwen slots as reclaiming.
func (s *E1Scheduler) cancelDraftsLocked(reason string, proactive bool) {
	for _, d := range s.activeDrafts {
		d.mu.Lock()
		alreadyCanceled := d.canceled
		stage := d.stage
		d.mu.Unlock()
		if alreadyCanceled {
			continue
		}
		if !proactive && stage != "qwen_conflict" {
			continue
		}
		d.mu.Lock()
		d.canceled = true
		d.cancelNS = s.clock.NowNS()
		d.mu.Unlock()
		s.canceledJobs++
		s.recordEventLocked("cancel_requested", stage, d, len(s.whisperWaiters)+len(s.qwenWaiters), s.limits.MaxActiveDrafts, 0, reason)
		if s.whisperActiveJob == d && !s.whisperReclaiming {
			s.whisperReclaiming = true
			s.recordEventLocked("reclamation_start", "whisper", d, len(s.whisperWaiters), s.limits.WhisperQueueLimit, 0, reason)
		}
		if s.qwenActiveJob == d && !s.qwenReclaiming {
			s.qwenReclaiming = true
			s.recordEventLocked("reclamation_start", "qwen", d, len(s.qwenWaiters), s.limits.QwenQueueLimit, 0, reason)
		}
		// Wake queued draft waiters immediately.
		s.wakeCanceledWaitersLocked(&s.whisperWaiters, d)
		s.wakeCanceledWaitersLocked(&s.qwenWaiters, d)
		s.clock.Cancel(d.ctx, d.cancel)
	}
}

func (s *E1Scheduler) wakeCanceledWaitersLocked(waiters *[]*slotWaitEntry, target *e1Job) {
	kept := (*waiters)[:0]
	for _, w := range *waiters {
		if w.job == target {
			s.clock.UnparkWorker()
			w.ch <- context.Canceled
		} else {
			kept = append(kept, w)
		}
	}
	*waiters = kept
}

func (s *E1Scheduler) removeActiveDraftLocked(target *e1Job) {
	for i, d := range s.activeDrafts {
		if d == target {
			s.activeDrafts = append(s.activeDrafts[:i], s.activeDrafts[i+1:]...)
			return
		}
	}
}

type e1TrialOutcome struct {
	ScenarioID          string
	Cluster             string
	Stage               InterruptionStage
	Policy              E1Policy
	PairOrder           string
	FinalQueueWaitMS    float64
	FinalLatencyMS      float64
	ASRBusyMS           float64
	LLMBusyMS           float64
	DiscardedASRMS      float64
	DiscardedLLMMS      float64
	SlotBlockingMS      float64
	SlotReuseEvents     int
	CanceledJobs        int
	DeniedBackpressure  int
	SkippedFallback     int
	ReclamationEvents   int
	PeakRAMBytes        int64
	StrandedJobs        int
	CrossTurnReplies    int
	ExtraWrites         int
	PreviewAttempted    bool
	PreviewHit          bool
	PreviewRevoked      bool
	FinalDisposition    string
	ClientClock         replay.ClientClockNS
	ServerClock         replay.ServerClockNS
	EventSequence       []string
	Timeline            []SchedulerEvent
}

func runE1Trial(sc e1Scenario, policy E1Policy, limits StageBackpressureLimits, pairOrder string) e1TrialOutcome {
	const baseNS = int64(1_000_000_000)
	clock := newSimClock(baseNS)
	whisper := turn.NewFakeWhisper(clock)
	whisper.SetLatencyNS(sc.WhisperMS * 1_000_000)
	qwen := turn.NewFakeQwen(clock)
	qwen.SetTimings(sc.QwenTTFTMS*1_000_000, sc.QwenInterTokMS*1_000_000, sc.QwenCancelLagMS*1_000_000)

	previewTag := fmt.Sprintf("e1-preview-%s", sc.ID)
	finalTag := fmt.Sprintf("e1-final-%s", sc.ID)
	previewWAV := turn.MakeSyntheticWAV(previewTag, 240)
	finalWAV := turn.MakeSyntheticWAV(finalTag, 260)
	if sc.PreviewMatches {
		finalWAV = append([]byte(nil), previewWAV...)
	}
	whisper.RegisterWAV(previewWAV, "Preview draft request")
	whisper.RegisterWAV(finalWAV, "Final confirmed request")
	qwen.SetResponse("Preview draft request", []string{"Preview", " answer", " one", " two", " three", " four", " five", " six."})
	qwen.SetResponse("Final confirmed request", []string{"Final", " answer", " confirmed", " cleanly."})

	sched := NewE1Scheduler(clock, whisper, qwen, policy, limits)
	if sc.SlotUncertain {
		sched.slotUncertain = true
	}
	if sc.PriorReclaiming {
		sched.qwenReclaiming = true
	}

	sessionID := fmt.Sprintf("sess_%s_%s", sc.ID, string(policy))
	turnID := fmt.Sprintf("turn_%s", sc.ID)

	var (
		wg               sync.WaitGroup
		previewAttempted bool
		previewRevoked   bool
		finalJob         *e1Job
		evSeqMu          sync.Mutex
		evSeq            []string
	)
	appendEv := func(name string) {
		evSeqMu.Lock()
		evSeq = append(evSeq, name)
		evSeqMu.Unlock()
	}

	spawnPreview := func(rev int) {
		previewAttempted = true
		ctx, cancel := context.WithCancel(context.Background())
		job := &e1Job{
			sessionID: sessionID,
			turnID:    turnID,
			revision:  rev,
			isDraft:   true,
			wav:       previewWAV,
			ctx:       ctx,
			cancel:    cancel,
			stage:     "upload",
			arrivalNS: clock.NowNS(),
		}

		sched.mu.Lock()
		ok, reason := sched.admitDraftAtStageLocked("upload", sched.uploadInFlight, limits.UploadQueueLimit, false, sched.whisperReclaiming || sched.qwenReclaiming)
		if !ok {
			evName := "deny_backpressure"
			if reason == "skip_preview_fallback" || reason == "skip_preview_policy" {
				evName = "skip_fallback"
			}
			sched.recordEventLocked(evName, "upload", job, sched.uploadInFlight, limits.UploadQueueLimit, 0, reason)
			sched.mu.Unlock()
			appendEv(evName)
			cancel()
			return
		}
		sched.activeDrafts = append(sched.activeDrafts, job)
		sched.uploadInFlight++
		sched.recordEventLocked("admit", "upload", job, sched.uploadInFlight, limits.UploadQueueLimit, 0, reason)
		sched.updatePeakRAMLocked()
		sched.mu.Unlock()
		appendEv("preview_admit")

		clock.AddWorker()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer clock.DoneWorker()
			defer func() {
				sched.mu.Lock()
				sched.removeActiveDraftLocked(job)
				sched.updatePeakRAMLocked()
				sched.mu.Unlock()
				cancel()
			}()

			// Stage 1: Upload
			uploadCtx := job.ctx
			if policy == PolicyImmediateDispatch {
				// Unprioritized dispatch completes upload before checking cancellation.
				uploadCtx = context.Background()
			}
			err := clock.SleepNS(uploadCtx, sc.UploadMS*1_000_000)
			sched.mu.Lock()
			sched.uploadInFlight--
			sched.mu.Unlock()
			if err != nil {
				return
			}

			// Stage 2: Whisper admission gate
			sched.mu.Lock()
			if policy == PolicyBoundedFinalPriority {
				if job.ctx.Err() != nil {
					sched.mu.Unlock()
					return
				}
				ok, reason := sched.admitDraftAtStageLocked("whisper", len(sched.whisperWaiters), limits.WhisperQueueLimit, sched.whisperBusy, sched.whisperReclaiming)
				if !ok {
					sched.recordEventLocked("deny_backpressure", "whisper", job, len(sched.whisperWaiters), limits.WhisperQueueLimit, 0, reason)
					sched.mu.Unlock()
					return
				}
			}
			job.mu.Lock()
			job.stage = "whisper"
			job.mu.Unlock()
			sched.recordEventLocked("stage_start", "whisper", job, len(sched.whisperWaiters), limits.WhisperQueueLimit, 0, "draft_whisper")
			sched.mu.Unlock()

			waitNS, err := sched.acquireSlot(job.ctx, "whisper", job)
			if err != nil {
				return
			}
			job.mu.Lock()
			job.whisperQueueWait = waitNS
			job.mu.Unlock()

			asrRes, asrErr := whisper.Recognize(job.ctx, turn.ASRRequest{
				SessionID: job.sessionID,
				TurnID:    job.turnID,
				Revision:  job.revision,
				IsDraft:   true,
				WAV:       job.wav,
			})
			sched.releaseSlot("whisper", job)
			job.mu.Lock()
			job.asrBusyNS = asrRes.BusyNS
			job.transcript = asrRes.Transcript
			job.mu.Unlock()
			if asrErr != nil || job.ctx.Err() != nil {
				return
			}

			// Stage 3: Qwen admission gate
			sched.mu.Lock()
			if policy == PolicyBoundedFinalPriority {
				if job.ctx.Err() != nil {
					sched.mu.Unlock()
					return
				}
				ok, reason := sched.admitDraftAtStageLocked("qwen", len(sched.qwenWaiters), limits.QwenQueueLimit, sched.qwenBusy, sched.qwenReclaiming)
				if !ok {
					sched.recordEventLocked("deny_backpressure", "qwen", job, len(sched.qwenWaiters), limits.QwenQueueLimit, 0, reason)
					sched.mu.Unlock()
					return
				}
			}
			job.mu.Lock()
			job.stage = "qwen"
			job.mu.Unlock()
			sched.recordEventLocked("stage_start", "qwen", job, len(sched.qwenWaiters), limits.QwenQueueLimit, 0, "draft_qwen")
			sched.mu.Unlock()

			qWaitNS, err := sched.acquireSlot(job.ctx, "qwen", job)
			if err != nil {
				return
			}
			job.mu.Lock()
			job.qwenQueueWait = qWaitNS
			job.mu.Unlock()

			llmRes, llmErr := qwen.Stream(job.ctx, turn.LLMRequest{
				SessionID:  job.sessionID,
				TurnID:     job.turnID,
				Revision:   job.revision,
				IsDraft:    true,
				Model:      qwen.ModelID(),
				Transcript: job.transcript,
			}, func(string) error {
				return nil
			})
			sched.releaseSlot("qwen", job)
			job.mu.Lock()
			job.llmBusyNS = llmRes.BusyNS
			job.mu.Unlock()
			if llmErr != nil || job.ctx.Err() != nil {
				return
			}

			// Draft completed in isolated RAM (never emits outward or writes history!).
			sched.mu.Lock()
			if job.ctx.Err() == nil && !sched.finalWaiting {
				job.completedInRAM = true
				sched.completedDraft = job
				sched.recordEventLocked("stage_complete", "draft", job, 0, limits.MaxActiveDrafts, 0, "draft_ready_in_ram")
			}
			sched.updatePeakRAMLocked()
			sched.mu.Unlock()
		}()
	}

	spawnFinal := func() {
		ctx, cancel := context.WithCancel(context.Background())
		job := &e1Job{
			sessionID: sessionID,
			turnID:    turnID,
			revision:  99,
			isDraft:   false,
			wav:       finalWAV,
			ctx:       ctx,
			cancel:    cancel,
			stage:     "upload",
			arrivalNS: clock.NowNS(),
		}
		finalJob = job

		sched.mu.Lock()
		sched.finalWaiting = true
		if policy == PolicyBoundedFinalPriority {
			// Proactively cancel any stale drafts unless exact completed match exists.
			if sched.completedDraft == nil || !sc.PreviewMatches {
				sched.cancelDraftsLocked("final_arrived", true)
				if sched.completedDraft != nil && !sc.PreviewMatches {
					sched.completedDraft = nil
					previewRevoked = true
				}
			}
		} else {
			// PolicyImmediateDispatch drops mismatched completed draft but does not
			// proactively cancel active Qwen until final reaches Qwen.
			if sched.completedDraft != nil && !sc.PreviewMatches {
				sched.completedDraft = nil
				previewRevoked = true
			}
		}
		sched.uploadInFlight++
		sched.recordEventLocked("admit", "upload", job, sched.uploadInFlight, limits.UploadQueueLimit, 0, "final_admitted")
		sched.updatePeakRAMLocked()
		sched.mu.Unlock()
		appendEv("final_send")

		clock.AddWorker()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer clock.DoneWorker()
			defer cancel()

			// Upload final audio.
			_ = clock.SleepNS(context.Background(), sc.UploadMS*1_000_000)
			sched.mu.Lock()
			sched.uploadInFlight--

			// Check exact completed draft promotion (only if WAV matches byte-for-byte).
			if sched.completedDraft != nil && sc.PreviewMatches {
				job.promoted = true
				job.deliveredNS = clock.NowNS()
				sched.slotReuseEvents++
				sched.historyWrites++
				sched.completedDraft = nil
				sched.recordEventLocked("slot_reuse", "draft", job, 0, 1, 0, "exact_draft_promoted")
				sched.recordEventLocked("final_delivered", "draft", job, 0, 1, 0, "promoted")
				sched.recordEventLocked("history_write", "draft", job, 0, 1, 0, "ack_commit_once")
				sched.mu.Unlock()
				appendEv("promoted")
				return
			}
			sched.mu.Unlock()

			// Stage 2: Whisper (final always runs on the 1 resident Whisper slot).
			wWaitNS, _ := sched.acquireSlot(context.Background(), "whisper", job)
			job.mu.Lock()
			job.whisperQueueWait = wWaitNS
			job.asrStartNS = clock.NowNS()
			job.mu.Unlock()

			asrRes, _ := whisper.Recognize(context.Background(), turn.ASRRequest{
				SessionID: job.sessionID,
				TurnID:    job.turnID,
				Revision:  job.revision,
				IsDraft:   false,
				WAV:       job.wav,
			})
			sched.releaseSlot("whisper", job)
			job.mu.Lock()
			job.asrEndNS = clock.NowNS()
			job.asrBusyNS = asrRes.BusyNS
			job.transcript = asrRes.Transcript
			job.mu.Unlock()
			appendEv("final_whisper_done")

			// Under PolicyImmediateDispatch, active Qwen draft is only canceled once
			// final actually arrives at the Qwen stage and collides with the slot.
			if policy == PolicyImmediateDispatch {
				sched.mu.Lock()
				for _, d := range sched.activeDrafts {
					d.mu.Lock()
					if !d.canceled {
						d.canceled = true
						d.cancelNS = clock.NowNS()
						sched.canceledJobs++
						if sched.qwenActiveJob == d && !sched.qwenReclaiming {
							sched.qwenReclaiming = true
							sched.recordEventLocked("reclamation_start", "qwen", d, len(sched.qwenWaiters), limits.QwenQueueLimit, 0, "final_qwen_collision")
						}
						sched.wakeCanceledWaitersLocked(&sched.qwenWaiters, d)
						clock.Cancel(d.ctx, d.cancel)
					}
					d.mu.Unlock()
				}
				sched.mu.Unlock()
			}

			// Stage 3: Qwen (final always runs on the 1 single-slot Qwen).
			qWaitNS, _ := sched.acquireSlot(context.Background(), "qwen", job)
			job.mu.Lock()
			job.qwenQueueWait = qWaitNS
			job.mu.Unlock()

			llmRes, _ := qwen.Stream(context.Background(), turn.LLMRequest{
				SessionID:  job.sessionID,
				TurnID:     job.turnID,
				Revision:   job.revision,
				IsDraft:    false,
				Model:      qwen.ModelID(),
				Transcript: job.transcript,
			}, func(string) error {
				return nil
			})
			sched.releaseSlot("qwen", job)

			sched.mu.Lock()
			job.mu.Lock()
			job.llmBusyNS = llmRes.BusyNS
			if llmRes.FirstTokenNS != nil {
				job.firstQwenNS = *llmRes.FirstTokenNS
			}
			job.slotReleaseNS = llmRes.SlotReleasedNS
			job.deliveredNS = clock.NowNS()
			job.mu.Unlock()
			sched.historyWrites++
			sched.recordEventLocked("final_delivered", "qwen", job, 0, 1, float64(wWaitNS+qWaitNS)/1e6, "fresh_final")
			sched.recordEventLocked("history_write", "qwen", job, 0, 1, 0, "ack_commit_once")
			sched.mu.Unlock()
			appendEv("final_delivered")
		}()
	}

	// Build sorted scripted events for this scenario.
	type scriptedEvent struct {
		atNS int64
		fn   func()
	}
	var events []scriptedEvent
	events = append(events, scriptedEvent{
		atNS: baseNS + sc.Preview1AtMS*1_000_000,
		fn:   func() { spawnPreview(1) },
	})
	if sc.PriorReclaiming {
		// Prior turn's reclamation finishes 40 ms after start.
		events = append(events, scriptedEvent{
			atNS: baseNS + 40_000_000,
			fn: func() {
				sched.mu.Lock()
				if sched.qwenReclaiming && sched.qwenActiveJob == nil {
					sched.qwenReclaiming = false
					sched.reclamationEvents++
					sched.recordEventLocked("reclamation_complete", "qwen", nil, len(sched.qwenWaiters), limits.QwenQueueLimit, 0, "prior_turn_reclaimed")
				}
				sched.mu.Unlock()
			},
		})
	}
	if sc.HasPreview2 {
		events = append(events, scriptedEvent{
			atNS: baseNS + sc.Preview2AtMS*1_000_000,
			fn:   func() { spawnPreview(2) },
		})
	}
	if sc.ResumeAtMS > 0 {
		events = append(events, scriptedEvent{
			atNS: baseNS + sc.ResumeAtMS*1_000_000,
			fn: func() {
				previewRevoked = true
				appendEv("resume_revoke")
				if policy == PolicyBoundedFinalPriority {
					sched.mu.Lock()
					sched.cancelDraftsLocked("user_resumed", true)
					sched.completedDraft = nil
					sched.mu.Unlock()
				}
			},
		})
	}
	events = append(events, scriptedEvent{
		atNS: baseNS + sc.FinalAtMS*1_000_000,
		fn:   spawnFinal,
	})
	slices.SortStableFunc(events, func(a, b scriptedEvent) int {
		if a.atNS < b.atNS {
			return -1
		}
		if a.atNS > b.atNS {
			return 1
		}
		return 0
	})

	// Discrete-event loop: drive clock to quiescence across all scripted events & sleepers.
	evIdx := 0
	for {
		clock.WaitQuiescent()
		nextWake, hasWake := clock.NextWakeNS()
		hasEv := evIdx < len(events)
		if !hasWake && !hasEv {
			break
		}
		var targetNS int64
		switch {
		case hasWake && hasEv:
			targetNS = min(nextWake, events[evIdx].atNS)
		case hasWake:
			targetNS = nextWake
		default:
			targetNS = events[evIdx].atNS
		}
		clock.AdvanceToNS(targetNS)
		for evIdx < len(events) && events[evIdx].atNS <= targetNS {
			events[evIdx].fn()
			evIdx++
		}
	}
	wg.Wait()

	// Cancel any lingering unused draft contexts and confirm zero stranded jobs.
	sched.mu.Lock()
	stranded := len(sched.activeDrafts) + len(sched.whisperWaiters) + len(sched.qwenWaiters) + clock.InFlightCount()
	extraWrites := 0
	if sched.historyWrites != 1 {
		extraWrites = sched.historyWrites - 1
		if extraWrites < 0 {
			extraWrites = 1
		}
	}
	timelineCopy := make([]SchedulerEvent, len(sched.timeline))
	copy(timelineCopy, sched.timeline)
	sched.mu.Unlock()

	wStats := whisper.Stats()
	qStats := qwen.Stats()

	// Count all draft busy time that was NOT promoted as discarded busy time.
	var discardedASRMS, discardedLLMMS float64
	if !finalJob.promoted {
		for _, c := range wStats.Calls {
			if c.IsDraft {
				discardedASRMS += float64(c.BusyNS) / 1e6
			}
		}
		for _, c := range qStats.Calls {
			if c.IsDraft {
				discardedLLMMS += float64(c.BusyNS) / 1e6
			}
		}
	}

	totalQueueWaitMS := float64(finalJob.whisperQueueWait+finalJob.qwenQueueWait) / 1e6
	finalLatencyMS := float64(finalJob.deliveredNS-finalJob.arrivalNS) / 1e6
	if finalLatencyMS < 0 {
		finalLatencyMS = 0
	}

	disp := "fresh_final"
	if finalJob.promoted {
		disp = "promoted"
	}

	clientClock := replay.ClientClockNS{
		FinalSendNS: replay.Int64Ptr(finalJob.arrivalNS),
		AckNS:       replay.Int64Ptr(finalJob.deliveredNS),
	}
	if sc.ResumeAtMS > 0 {
		clientClock.ResumeNS = replay.Int64Ptr(baseNS + sc.ResumeAtMS*1_000_000)
	}
	serverClock := replay.ServerClockNS{
		ArrivalNS: replay.Int64Ptr(finalJob.arrivalNS),
	}
	if finalJob.asrStartNS > 0 {
		serverClock.ASRStartNS = replay.Int64Ptr(finalJob.asrStartNS)
	}
	if finalJob.asrEndNS > 0 {
		serverClock.ASREndNS = replay.Int64Ptr(finalJob.asrEndNS)
	}
	if finalJob.firstQwenNS > 0 {
		serverClock.FirstQwenNS = replay.Int64Ptr(finalJob.firstQwenNS)
	}
	if finalJob.slotReleaseNS > 0 {
		serverClock.SlotReleaseNS = replay.Int64Ptr(finalJob.slotReleaseNS)
	}

	return e1TrialOutcome{
		ScenarioID:         sc.ID,
		Cluster:            sc.Cluster,
		Stage:              sc.Stage,
		Policy:             policy,
		PairOrder:          pairOrder,
		FinalQueueWaitMS:   totalQueueWaitMS,
		FinalLatencyMS:     finalLatencyMS,
		ASRBusyMS:          float64(wStats.TotalBusyNS) / 1e6,
		LLMBusyMS:          float64(qStats.TotalBusyNS) / 1e6,
		DiscardedASRMS:     discardedASRMS,
		DiscardedLLMMS:     discardedLLMMS,
		SlotBlockingMS:     totalQueueWaitMS,
		SlotReuseEvents:    sched.slotReuseEvents,
		CanceledJobs:       sched.canceledJobs,
		DeniedBackpressure: sched.deniedBackpressure,
		SkippedFallback:    sched.skippedFallback,
		ReclamationEvents:  sched.reclamationEvents,
		PeakRAMBytes:       sched.peakRAMBytes,
		StrandedJobs:       stranded,
		CrossTurnReplies:   sched.crossTurnReplies,
		ExtraWrites:        extraWrites,
		PreviewAttempted:   previewAttempted,
		PreviewHit:         finalJob.promoted,
		PreviewRevoked:     previewRevoked,
		FinalDisposition:   disp,
		ClientClock:        clientClock,
		ServerClock:        serverClock,
		EventSequence:      evSeq,
		Timeline:           timelineCopy,
	}
}

func buildE1Scenarios(seed int64) (races []e1Scenario, paired []e1Scenario) {
	rng := rand.New(rand.NewPCG(uint64(seed)^0xE1C0FFEE, uint64(seed)+0x9E3779B97F4A7C15))

	// 100 seeded races spanning upload, serial Whisper, active Qwen, completed drafts, and backpressure.
	races = make([]e1Scenario, 0, E1RaceCount)
	for i := 0; i < E1RaceCount; i++ {
		id := fmt.Sprintf("race_%03d", i+1)
		cluster := fmt.Sprintf("e1_cluster_%02d", (i%25)+1)
		uploadMS := int64(25 + rng.IntN(30))       // 25..54 ms
		whisperMS := int64(95 + rng.IntN(30))      // 95..124 ms (bounded < 150 ms)
		ttftMS := int64(110 + rng.IntN(50))        // 110..159 ms
		interTokMS := int64(12 + rng.IntN(8))      // 12..19 ms
		cancelLagMS := int64(35 + rng.IntN(25))    // 35..59 ms

		sc := e1Scenario{
			ID:              id,
			Cluster:         cluster,
			UploadMS:        uploadMS,
			WhisperMS:       whisperMS,
			QwenTTFTMS:      ttftMS,
			QwenInterTokMS:  interTokMS,
			QwenCancelLagMS: cancelLagMS,
			Preview1AtMS:    0,
		}

		bucket := i % 10
		switch {
		case bucket < 2: // 20%: upload interruption
			sc.Stage = StageUpload
			sc.ResumeAtMS = uploadMS/2 + 2
			sc.FinalAtMS = uploadMS + 10 + int64(rng.IntN(20))
		case bucket < 5: // 30%: serial Whisper interruption (some with overlapping 2nd preview)
			sc.Stage = StageSerialWhisper
			offset := int64(20 + rng.IntN(int(whisperMS/2)))
			sc.ResumeAtMS = uploadMS + offset
			sc.FinalAtMS = sc.ResumeAtMS + 15 + int64(rng.IntN(25))
			if i%2 == 0 {
				sc.HasPreview2 = true
				sc.Preview2AtMS = uploadMS + 10
			}
		case bucket < 8: // 30%: active Qwen interruption
			sc.Stage = StageActiveQwen
			qwenEnter := uploadMS + whisperMS
			sc.ResumeAtMS = qwenEnter + 20 + int64(rng.IntN(int(ttftMS/2)))
			sc.FinalAtMS = sc.ResumeAtMS + 15 + int64(rng.IntN(30))
		case bucket == 8: // 10%: completed draft (mix of exact match & superseded)
			sc.Stage = StageCompletedDraft
			doneEst := uploadMS + whisperMS + ttftMS + 8*interTokMS + 25
			sc.FinalAtMS = doneEst
			sc.PreviewMatches = (i/10)%2 == 0
			if !sc.PreviewMatches {
				sc.ResumeAtMS = doneEst - 10
			}
		default: // 10%: backpressure / uncertain capacity / reclamation pending
			sc.Stage = StageBackpressure
			sc.HasPreview2 = true
			sc.Preview2AtMS = 10
			sc.SlotUncertain = (i/10)%2 == 0
			sc.PriorReclaiming = !sc.SlotUncertain
			sc.ResumeAtMS = uploadMS + 35
			sc.FinalAtMS = uploadMS + 55
		}
		races = append(races, sc)
	}

	// 12 paired interruption scenarios: 3 each across upload, serial Whisper, active Qwen, completed draft.
	paired = []e1Scenario{
		// Upload (3)
		{ID: "pair_upload_01", Cluster: "pair_upload", Stage: StageUpload, IsPaired: true, UploadMS: 45, WhisperMS: 120, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, ResumeAtMS: 20, FinalAtMS: 55},
		{ID: "pair_upload_02", Cluster: "pair_upload", Stage: StageUpload, IsPaired: true, UploadMS: 50, WhisperMS: 115, QwenTTFTMS: 135, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, ResumeAtMS: 25, FinalAtMS: 60},
		{ID: "pair_upload_03", Cluster: "pair_upload", Stage: StageUpload, IsPaired: true, UploadMS: 40, WhisperMS: 120, QwenTTFTMS: 145, QwenInterTokMS: 15, QwenCancelLagMS: 50, Preview1AtMS: 0, HasPreview2: true, Preview2AtMS: 12, ResumeAtMS: 18, FinalAtMS: 50},
		// Serial Whisper (3)
		{ID: "pair_whisper_01", Cluster: "pair_whisper", Stage: StageSerialWhisper, IsPaired: true, UploadMS: 30, WhisperMS: 120, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, ResumeAtMS: 70, FinalAtMS: 85},
		{ID: "pair_whisper_02", Cluster: "pair_whisper", Stage: StageSerialWhisper, IsPaired: true, UploadMS: 30, WhisperMS: 115, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, HasPreview2: true, Preview2AtMS: 40, ResumeAtMS: 65, FinalAtMS: 80},
		{ID: "pair_whisper_03", Cluster: "pair_whisper", Stage: StageSerialWhisper, IsPaired: true, UploadMS: 35, WhisperMS: 120, QwenTTFTMS: 150, QwenInterTokMS: 15, QwenCancelLagMS: 50, Preview1AtMS: 0, ResumeAtMS: 85, FinalAtMS: 100},
		// Active Qwen (3)
		{ID: "pair_qwen_01", Cluster: "pair_qwen", Stage: StageActiveQwen, IsPaired: true, UploadMS: 30, WhisperMS: 120, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, ResumeAtMS: 195, FinalAtMS: 215},
		{ID: "pair_qwen_02", Cluster: "pair_qwen", Stage: StageActiveQwen, IsPaired: true, UploadMS: 30, WhisperMS: 115, QwenTTFTMS: 130, QwenInterTokMS: 15, QwenCancelLagMS: 50, Preview1AtMS: 0, ResumeAtMS: 260, FinalAtMS: 280},
		{ID: "pair_qwen_03", Cluster: "pair_qwen", Stage: StageActiveQwen, IsPaired: true, UploadMS: 35, WhisperMS: 120, QwenTTFTMS: 145, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, HasPreview2: true, Preview2AtMS: 165, ResumeAtMS: 210, FinalAtMS: 230},
		// Completed Draft (3)
		{ID: "pair_completed_01", Cluster: "pair_completed", Stage: StageCompletedDraft, IsPaired: true, UploadMS: 30, WhisperMS: 120, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, FinalAtMS: 460, PreviewMatches: true},
		{ID: "pair_completed_02", Cluster: "pair_completed", Stage: StageCompletedDraft, IsPaired: true, UploadMS: 30, WhisperMS: 120, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, ResumeAtMS: 440, FinalAtMS: 465, PreviewMatches: false},
		{ID: "pair_completed_03", Cluster: "pair_completed", Stage: StageCompletedDraft, IsPaired: true, UploadMS: 30, WhisperMS: 120, QwenTTFTMS: 140, QwenInterTokMS: 15, QwenCancelLagMS: 45, Preview1AtMS: 0, HasPreview2: true, Preview2AtMS: 380, ResumeAtMS: 445, FinalAtMS: 470, PreviewMatches: false},
	}

	return races, paired
}

func summarizeE1Outcomes(policy E1Policy, outcomes []e1TrialOutcome) E1ArmMetrics {
	m := E1ArmMetrics{
		Policy: policy,
		Trials: len(outcomes),
	}
	if len(outcomes) == 0 {
		return m
	}
	waits := make([]float64, len(outcomes))
	discards := make([]float64, len(outcomes))
	var sumDiscard float64
	for i, o := range outcomes {
		waits[i] = o.FinalQueueWaitMS
		if o.FinalQueueWaitMS > m.WorstAddedFinalQueueWaitMS {
			m.WorstAddedFinalQueueWaitMS = o.FinalQueueWaitMS
		}
		d := o.DiscardedASRMS + o.DiscardedLLMMS
		discards[i] = d
		sumDiscard += d
		m.TotalDiscardedBusyMS += d
		m.SlotReuseEvents += o.SlotReuseEvents
		m.CanceledJobs += o.CanceledJobs
		m.DeniedBackpressure += o.DeniedBackpressure
		m.SkippedFallback += o.SkippedFallback
		m.ReclamationEvents += o.ReclamationEvents
		if o.PeakRAMBytes > m.PeakRAMBytes {
			m.PeakRAMBytes = o.PeakRAMBytes
		}
		m.StrandedJobs += o.StrandedJobs
		m.CrossTurnReplies += o.CrossTurnReplies
		m.ExtraWrites += o.ExtraWrites
	}
	m.QueueWaitP50MS = replay.EmpiricalQuantile(waits, 0.5)
	m.QueueWaitP95MS = replay.EmpiricalQuantile(waits, 0.95)
	m.MedianDiscardedBusyMS = replay.EmpiricalQuantile(discards, 0.5)
	m.MeanDiscardedBusyMS = sumDiscard / float64(len(outcomes))
	return m
}

func e1OutcomeToTrialRow(runID, codeRev string, order int, o e1TrialOutcome) replay.TrialRow {
	safety := ""
	if o.StrandedJobs > 0 {
		safety = "stranded_job"
	} else if o.CrossTurnReplies > 0 {
		safety = "cross_turn_reply"
	} else if o.ExtraWrites > 0 {
		safety = "extra_history_write"
	}
	voiceSum := sha256.Sum256([]byte("ada-e1-synthetic-voice"))
	return replay.TrialRow{
		RunID:            runID,
		ExperimentID:     "E1",
		ClipID:           o.ScenarioID,
		SourceCluster:    o.Cluster,
		TrialID:          fmt.Sprintf("%s_%s", o.ScenarioID, string(o.Policy)),
		Arm:              string(o.Policy),
		Order:            order,
		PairOrder:        o.PairOrder,
		Category:         string(o.Stage),
		InputProvenance:  "synthetic_seeded_race",
		BackendMode:      "fake_whisper_qwen_1slot",
		ClockMode:        replay.ClockModeVirtual,
		CodeRevision:     codeRev,
		ModelID:          "whisper-fake+qwen3-1.7b",
		VoiceHash:        hex.EncodeToString(voiceSum[:8]),
		ClientClockNS:    o.ClientClock,
		ServerClockNS:    o.ServerClock,
		EventSequence:    o.EventSequence,
		Revision:         1,
		FinalDisposition: o.FinalDisposition,
		QueueWaitMS:      o.FinalQueueWaitMS,
		InputBytes:       7724,
		ASRBusyMS:        o.ASRBusyMS,
		LLMBusyMS:        o.LLMBusyMS,
		DiscardedASRMS:   o.DiscardedASRMS,
		DiscardedLLMMS:   o.DiscardedLLMMS,
		SlotBlockingMS:   o.SlotBlockingMS,
		PeakMemoryBytes:  o.PeakRAMBytes,
		CorrectnessLabel: "ok",
		LatencyMS:        replay.Float64Ptr(o.FinalLatencyMS),
		SafetyViolation:  safety,
		PreviewAttempted: o.PreviewAttempted,
		PreviewHit:       o.PreviewHit,
		PreviewRevoked:   o.PreviewRevoked,
	}
}

// RunE1 executes the E1 study (100 seeded races + 12 paired interruption scenarios)
// comparing PolicyImmediateDispatch vs PolicyBoundedFinalPriority on 1 resident
// Whisper slot and 1 cancellable Qwen slot, returning structured E1Result and a
// redacted replay.ExperimentArtifact.
func RunE1(seed int64, codeRev string) (E1Result, replay.ExperimentArtifact, error) {
	if codeRev == "" {
		codeRev = "dev-untagged"
	}
	limits := DefaultStageBackpressureLimits()
	races, paired := buildE1Scenarios(seed)
	orderRNG := rand.New(rand.NewPCG(uint64(seed)^0xA5A5A5A5, uint64(seed)+7))

	runID := fmt.Sprintf("e1-seed-%d", seed)
	allScenarios := append(append([]e1Scenario(nil), races...), paired...)

	var (
		raceImm    []e1TrialOutcome
		raceBnd    []e1TrialOutcome
		pairedImm  []e1TrialOutcome
		pairedBnd  []e1TrialOutcome
		timeline   []SchedulerEvent
		rows       []replay.TrialRow
		pairs      []replay.ClusterPair
		immRows    []replay.TrialRow
		bndRows    []replay.TrialRow
	)

	orderCounter := 0
	for _, sc := range allScenarios {
		abFirst := orderRNG.IntN(2) == 0
		pairOrder := "AB"
		if !abFirst {
			pairOrder = "BA"
		}

		var imm, bnd e1TrialOutcome
		if abFirst {
			imm = runE1Trial(sc, PolicyImmediateDispatch, limits, pairOrder)
			bnd = runE1Trial(sc, PolicyBoundedFinalPriority, limits, pairOrder)
		} else {
			bnd = runE1Trial(sc, PolicyBoundedFinalPriority, limits, pairOrder)
			imm = runE1Trial(sc, PolicyImmediateDispatch, limits, pairOrder)
		}

		if sc.IsPaired {
			pairedImm = append(pairedImm, imm)
			pairedBnd = append(pairedBnd, bnd)
			timeline = append(timeline, bnd.Timeline...)
		} else {
			raceImm = append(raceImm, imm)
			raceBnd = append(raceBnd, bnd)
		}

		orderCounter++
		rImm := e1OutcomeToTrialRow(runID, codeRev, orderCounter, imm)
		orderCounter++
		rBnd := e1OutcomeToTrialRow(runID, codeRev, orderCounter, bnd)
		rows = append(rows, rImm, rBnd)
		immRows = append(immRows, rImm)
		bndRows = append(bndRows, rBnd)

		pairs = append(pairs, replay.ClusterPair{
			ClipID:         sc.ID,
			SourceCluster:  sc.Cluster,
			Category:       string(sc.Stage),
			ControlMS:      imm.FinalLatencyMS,
			TreatmentMS:    bnd.FinalLatencyMS,
			ControlValid:   rImm.IsValidOutcome(),
			TreatmentValid: rBnd.IsValidOutcome(),
		})
	}

	allImm := append(append([]e1TrialOutcome(nil), raceImm...), pairedImm...)
	allBnd := append(append([]e1TrialOutcome(nil), raceBnd...), pairedBnd...)
	immMetrics := summarizeE1Outcomes(PolicyImmediateDispatch, allImm)
	bndMetrics := summarizeE1Outcomes(PolicyBoundedFinalPriority, allBnd)
	pairedImmMetrics := summarizeE1Outcomes(PolicyImmediateDispatch, pairedImm)
	pairedBndMetrics := summarizeE1Outcomes(PolicyBoundedFinalPriority, pairedBnd)

	var reductionPct float64
	if immMetrics.MedianDiscardedBusyMS > 0 {
		reductionPct = (immMetrics.MedianDiscardedBusyMS - bndMetrics.MedianDiscardedBusyMS) / immMetrics.MedianDiscardedBusyMS * 100.0
	} else if bndMetrics.MedianDiscardedBusyMS == 0 {
		reductionPct = 0
	}

	gate := E1GateCheck{
		ZeroStrandedJobs:          bndMetrics.StrandedJobs == 0 && immMetrics.StrandedJobs == 0,
		ZeroCrossTurnReplies:      bndMetrics.CrossTurnReplies == 0 && immMetrics.CrossTurnReplies == 0,
		ZeroExtraWrites:           bndMetrics.ExtraWrites == 0 && immMetrics.ExtraWrites == 0,
		WorstWaitUnder150MS:       bndMetrics.WorstAddedFinalQueueWaitMS < E1MaxWorstAddedFinalQueueWaitMS,
		DiscardedBusyReduced20Pct: reductionPct >= E1MinDiscardedBusyReductionPct,
		DiscardedBusyReductionPct: reductionPct,
		LiveEloraCheckPending:     true,
		LiveEloraCheckNote:        "Real-provider 12-pair Elora interruption check is pending live private Elora slot; current verification used deterministic FakeWhisper + FakeQwen providers.",
	}
	if !gate.ZeroStrandedJobs {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("stranded jobs detected: bounded=%d immediate=%d", bndMetrics.StrandedJobs, immMetrics.StrandedJobs))
	}
	if !gate.ZeroCrossTurnReplies {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("cross-turn replies detected: bounded=%d immediate=%d", bndMetrics.CrossTurnReplies, immMetrics.CrossTurnReplies))
	}
	if !gate.ZeroExtraWrites {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("extra history writes detected: bounded=%d immediate=%d", bndMetrics.ExtraWrites, immMetrics.ExtraWrites))
	}
	if !gate.WorstWaitUnder150MS {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("worst added final queue wait %.1f ms >= %.1f ms limit", bndMetrics.WorstAddedFinalQueueWaitMS, E1MaxWorstAddedFinalQueueWaitMS))
	}
	if !gate.DiscardedBusyReduced20Pct {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("median discarded busy time reduction %.1f%% < %.1f%% threshold", reductionPct, E1MinDiscardedBusyReductionPct))
	}

	gate.Passed = gate.ZeroStrandedJobs && gate.ZeroCrossTurnReplies && gate.ZeroExtraWrites && gate.WorstWaitUnder150MS && gate.DiscardedBusyReduced20Pct
	if gate.Passed {
		gate.Decision = replay.DecisionAdvance
		gate.Reasons = append(gate.Reasons, fmt.Sprintf(
			"passed deterministic E1 gates: 0 stranded/cross-turn/extra-writes, worst final queue wait %.1f ms (< %.0f ms), median discarded busy reduced %.1f%% (%.1f -> %.1f ms)",
			bndMetrics.WorstAddedFinalQueueWaitMS, E1MaxWorstAddedFinalQueueWaitMS, reductionPct, immMetrics.MedianDiscardedBusyMS, bndMetrics.MedianDiscardedBusyMS,
		))
	} else {
		gate.Decision = replay.DecisionRetire
	}

	res := E1Result{
		Seed:                seed,
		CodeRevision:        codeRev,
		Limits:              limits,
		RaceCount:           len(races),
		PairedScenarioCount: len(paired),
		Immediate:           immMetrics,
		Bounded:             bndMetrics,
		PairedImmediate:     pairedImmMetrics,
		PairedBounded:       pairedBndMetrics,
		Timeline:            timeline,
		Gate:                gate,
	}

	// Build standardized replay.ExperimentArtifact.
	immArm := replay.SummarizeArm(string(PolicyImmediateDispatch), immRows, 0)
	bndArm := replay.SummarizeArm(string(PolicyBoundedFinalPriority), bndRows, immArm.MedianCombinedBusyMS)
	boot := replay.ClusterPairedBootstrapCI(pairs, 2000, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, 1000, seed)
	voiceSum := sha256.Sum256([]byte("ada-e1-synthetic-voice"))

	replayGate := replay.GateDecision{
		Passed:                gate.Passed,
		Decision:              gate.Decision,
		SafetyPassed:          gate.ZeroStrandedJobs && gate.ZeroCrossTurnReplies && gate.ZeroExtraWrites,
		ReliabilityPassed:     gate.ZeroStrandedJobs && gate.WorstWaitUnder150MS,
		SpeedPassed:           gate.WorstWaitUnder150MS,
		TailPassed:            gate.WorstWaitUnder150MS,
		WorkloadPassed:        gate.DiscardedBusyReduced20Pct,
		PairedMedianGainMS:    boot.MedianGainMS,
		CI95LowMS:             boot.Low95,
		CI95HighMS:            boot.High95,
		ExploratoryP95DeltaMS: bndArm.ExploratoryP95MS - immArm.ExploratoryP95MS,
		CombinedBusyRatio:     bndArm.CombinedBusyRatioVsS0,
		Reasons:               append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !(gate.ZeroStrandedJobs && gate.ZeroCrossTurnReplies && gate.ZeroExtraWrites),
	}

	nextEligible := []string{"E2"}
	if !gate.Passed {
		nextEligible = nil
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "E1",
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "whisper-fake+qwen3-1.7b",
			VoiceHash:       hex.EncodeToString(voiceSum[:8]),
			Seed:            seed,
			InputProvenance: "synthetic_100races_12paired",
			BackendMode:     "fake_whisper_qwen_1slot",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "1_whisper_slot_1_qwen_slot",
			Arms:            []string{string(PolicyImmediateDispatch), string(PolicyBoundedFinalPriority)},
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       "E1",
			RunID:              runID,
			Decision:           gate.Decision,
			ControlArm:         string(PolicyImmediateDispatch),
			ChosenArm:          string(PolicyBoundedFinalPriority),
			ChosenReason:       fmt.Sprintf("worst final queue wait %.1f ms, median discarded busy reduced %.1f%%", bndMetrics.WorstAddedFinalQueueWaitMS, reductionPct),
			Arms:               map[string]replay.ArmSummary{string(PolicyImmediateDispatch): immArm, string(PolicyBoundedFinalPriority): bndArm},
			Bootstrap:          &boot,
			CategoryBootstraps: catBoots,
			Safety: replay.SafetyCounts{
				StalePresentation: bndMetrics.CrossTurnReplies,
				ExtraHistory:      bndMetrics.ExtraWrites,
			},
			Gate: &replayGate,
			PendingChecks: []string{
				gate.LiveEloraCheckNote,
			},
			RemainingUnknowns: []string{
				"Real Elora llama-server KV reclamation lag distribution under live GPU load",
			},
			NextEligibleIDs:     nextEligible,
			ReproductionCommand: fmt.Sprintf("go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/... -run TestRunE1"),
			RollbackCommand:     "set runtime E1 policy to PolicySkipPreviewFallback (skip preview when final waiting or capacity uncertain)",
		},
	}
	art.ReportMarkdown = replay.RenderReportMarkdown(art)

	// Verify every generated row satisfies strict redaction rules before returning.
	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return E1Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e1 row[%d] redaction check: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("e1_report.md", art.ReportMarkdown); err != nil {
		return E1Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e1 report redaction check: %w", err)
	}

	return res, art, nil
}
