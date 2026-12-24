package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
)

const (
	// MaxActiveDrafts limits concurrent speculative jobs per isolated candidate server.
	MaxActiveDrafts = 1
	// MaxBacklog enforces zero speculative backlog.
	MaxBacklog = 0
	// MaxAttemptsPerTurn caps speculative preview attempts per user turn.
	MaxAttemptsPerTurn = 2
	// UnclaimedTTLNS is the 2-second TTL for unclaimed speculative drafts.
	UnclaimedTTLNS = int64(2_000_000_000)
	// MaxBufferedBytes caps per-draft buffered event payloads at 64 KiB.
	MaxBufferedBytes = 65536
	// MaxAnswerTokens caps generated answer tokens at 128.
	MaxAnswerTokens = 128
	// MaxFences caps bounded closed-turn / revision fences with fail-closed overflow.
	MaxFences = 4096
)

var (
	ErrDraftSkipped       = errors.New("turn: speculative preview skipped")
	ErrFenceCapacityFull  = errors.New("turn: fence capacity exhausted (fail-closed)")
	ErrBufferOverflow     = errors.New("turn: draft event buffer exceeded 64 KiB cap")
	ErrInvalidWAV         = errors.New("turn: invalid canonical 16 kHz mono PCM16 WAV")
	ErrDraftFailed        = errors.New("turn: speculative draft failed")
	ErrDraftRevoked       = errors.New("turn: speculative draft revoked")
	ErrDraftExpired       = errors.New("turn: speculative draft expired")
)

// DraftState describes the lifecycle stage of a speculative DraftJob.
type DraftState string

const (
	DraftRunningASR   DraftState = "running_asr"
	DraftASRReady     DraftState = "asr_ready"
	DraftStreamingLLM DraftState = "streaming_llm"
	DraftCompleted    DraftState = "completed"
	DraftPromoted     DraftState = "promoted"
	DraftRevoked      DraftState = "revoked"
	DraftExpired      DraftState = "expired"
	DraftFailed       DraftState = "failed"
	DraftDiscarded    DraftState = "discarded"
)

// ContextBinding captures the exact immutable server context that a speculative
// draft is bound to and must match at /ask promotion time.
type ContextBinding struct {
	SessionID         string
	SessionGeneration uint64
	Epoch             uint64
	HistoryVersion    uint64
	F1StateVersion    uint64
	Model             string
	PromptFingerprint string
	Arm               capture.Arm
	F1Enabled         bool
	F2Enabled         bool
}

// EqualContext returns true when generation, epoch, history, F1 state, model,
// prompt fingerprint, and feature switches match exactly.
func (b ContextBinding) EqualContext(other ContextBinding) bool {
	return b.SessionID == other.SessionID &&
		b.SessionGeneration == other.SessionGeneration &&
		b.Epoch == other.Epoch &&
		b.HistoryVersion == other.HistoryVersion &&
		b.F1StateVersion == other.F1StateVersion &&
		b.Model == other.Model &&
		b.PromptFingerprint == other.PromptFingerprint &&
		b.Arm == other.Arm &&
		b.F1Enabled == other.F1Enabled &&
		b.F2Enabled == other.F2Enabled
}

// DraftSnapshot holds the immutable read-only session snapshot given to a preview.
type DraftSnapshot struct {
	Binding    ContextBinding
	History    []Exchange
	F1Snapshot f1.MemorySnapshot
}

type turnKey struct {
	sessionID string
	turnID    string
}

type draftKey struct {
	sessionID string
	turnID    string
	revision  int
}

type turnFence struct {
	maxRevokedRev int
	closed        bool
	updatedAtNS   int64
	live          bool // live fences are NEVER evicted to admit a new preview
}

// DraftJob represents one isolated, single-producer speculative execution job.
//
// Lock order: DraftRegistry.mu -> DraftJob.mu. Never acquire DraftRegistry.mu
// while holding DraftJob.mu, and NEVER perform ASR, LLM, or network I/O under any lock.
type DraftJob struct {
	sessionID   string
	turnID      string
	revision    int
	attempt     int
	arm         capture.Arm
	createdAtNS int64
	binding     ContextBinding
	history     []Exchange
	f1Snap      f1.MemorySnapshot
	hint        string

	mu                sync.Mutex
	cond              *sync.Cond
	wav               []byte // exact RAM PCM16 WAV bytes; zeroed/freed on cleanup
	cancel            context.CancelFunc
	state             DraftState
	promoted          bool
	promotedAtNS      *int64
	canceled          bool
	canceledAtNS      *int64
	done              bool
	producerExited    bool
	producerDone      chan struct{}
	err               error
	errCode           string
	asrDone           bool
	asrRes            ASRResult
	asrErr            error
	llmRes            LLMResult
	llmErr            error
	openerAllowed     bool
	f1SuppressedCount int
	f1FallbackUsed    bool
	f1Status          f1.GuardStatus
	acceptedText      string
	events            []StreamEvent
	bufferedBytes     int
	peakBufferedBytes int
	memAccounted      int64
	nextSeq           int
	arrivalNS         int64
	queueNS           *int64
	asrStartNS        *int64
	asrEndNS          *int64
	firstQwenNS       *int64
	slotReleaseNS     *int64
}

func (d *DraftJob) State() DraftState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.state
}

func (d *DraftJob) Revision() int { return d.revision }
func (d *DraftJob) Arm() capture.Arm { return d.arm }

// Cancel cancels the draft's execution context and releases unpromoted buffers.
func (d *DraftJob) Cancel(nowNS int64, newState DraftState, reason error) {
	d.mu.Lock()
	if !d.canceled {
		d.canceled = true
		d.canceledAtNS = tsPtr(nowNS)
	}
	if !d.promoted {
		d.state = newState
		if d.err == nil && reason != nil {
			d.err = reason
		}
		d.wav = nil
		d.events = nil
		d.bufferedBytes = 0
	}
	cancel := d.cancel
	d.cond.Broadcast()
	d.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// CancelPromoted cancels a promoted final draft (allowed ONLY for /stop or /clear,
// never for a delayed /revoke).
func (d *DraftJob) CancelPromoted(nowNS int64, reason error) {
	d.mu.Lock()
	if !d.canceled {
		d.canceled = true
		d.canceledAtNS = tsPtr(nowNS)
	}
	if d.err == nil && reason != nil {
		d.err = reason
	}
	cancel := d.cancel
	d.cond.Broadcast()
	d.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

// WaitASR waits until the draft's ASR phase finishes or ctx cancels.
func (d *DraftJob) WaitASR(ctx context.Context) (ASRResult, error) {
	doneWait := make(chan struct{})
	defer close(doneWait)
	go func() {
		select {
		case <-ctx.Done():
			d.mu.Lock()
			d.cond.Broadcast()
			d.mu.Unlock()
		case <-doneWait:
		}
	}()

	d.mu.Lock()
	defer d.mu.Unlock()
	for !d.asrDone && !d.done {
		if err := ctx.Err(); err != nil {
			return ASRResult{}, err
		}
		d.cond.Wait()
	}
	if d.asrErr != nil {
		return d.asrRes, d.asrErr
	}
	if d.err != nil && !d.asrDone {
		return d.asrRes, d.err
	}
	return d.asrRes, nil
}

// NextEvent blocks until event at index idx is available, the producer finishes, or ctx cancels.
// Returns (event, true, nil) when an event is ready; (zero, false, nil) on clean EOF;
// or (zero, false, err) on producer/context error.
func (d *DraftJob) NextEvent(ctx context.Context, idx int) (StreamEvent, bool, error) {
	doneWait := make(chan struct{})
	defer close(doneWait)
	go func() {
		select {
		case <-ctx.Done():
			d.mu.Lock()
			d.cond.Broadcast()
			d.mu.Unlock()
		case <-doneWait:
		}
	}()

	d.mu.Lock()
	defer d.mu.Unlock()
	for idx >= len(d.events) && !d.done {
		if err := ctx.Err(); err != nil {
			return StreamEvent{}, false, err
		}
		d.cond.Wait()
	}
	if idx < len(d.events) {
		ev := d.events[idx]
		return ev, true, nil
	}
	if d.err != nil {
		return StreamEvent{}, false, d.err
	}
	return StreamEvent{}, false, nil
}

// ReleaseMemory drops retained PCM and buffered events once a promoted draft finishes draining.
func (d *DraftJob) ReleaseMemory() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.wav = nil
	d.events = nil
	d.bufferedBytes = 0
}

// TelemetrySnapshot returns a safe copy of the draft's internal timestamps and stats.
type DraftStats struct {
	ArrivalNS         int64
	QueueNS           *int64
	ASRStartNS        *int64
	ASREndNS          *int64
	FirstQwenNS       *int64
	PromotedAtNS      *int64
	CanceledAtNS      *int64
	SlotReleaseNS     *int64
	ASRRes            ASRResult
	LLMRes            LLMResult
	PeakBufferedBytes int
	BufferedEventLen  int
	OpenerAllowed     bool
	F1SuppressedCount int
	F1FallbackUsed    bool
	F1Status          f1.GuardStatus
	AcceptedText      string
	ErrCode           string
}

func (d *DraftJob) Stats() DraftStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	return DraftStats{
		ArrivalNS:         d.arrivalNS,
		QueueNS:           copyTS(d.queueNS),
		ASRStartNS:        copyTS(d.asrStartNS),
		ASREndNS:          copyTS(d.asrEndNS),
		FirstQwenNS:       copyTS(d.firstQwenNS),
		PromotedAtNS:      copyTS(d.promotedAtNS),
		CanceledAtNS:      copyTS(d.canceledAtNS),
		SlotReleaseNS:     copyTS(d.slotReleaseNS),
		ASRRes:            d.asrRes,
		LLMRes:            d.llmRes,
		PeakBufferedBytes: d.peakBufferedBytes,
		BufferedEventLen:  len(d.events),
		OpenerAllowed:     d.openerAllowed,
		F1SuppressedCount: d.f1SuppressedCount,
		F1FallbackUsed:    d.f1FallbackUsed,
		F1Status:          d.f1Status,
		AcceptedText:      d.acceptedText,
		ErrCode:           d.errCode,
	}
}

// RegistryConfig controls DraftRegistry resource caps and collaborators.
type RegistryConfig struct {
	MaxActiveDrafts    int
	MaxAttemptsPerTurn int
	UnclaimedTTLNS     int64
	MaxBufferedBytes   int
	MaxAnswerTokens    int
	MaxFences          int
	MaxWAVBytes        int
	Clock              Clock
	ASR                ASRProvider
	LLM                LLMProvider
}

// DraftRegistry owns all isolated speculative drafts, bounded fences, and
// atomic /ask promotion decisions.
type DraftRegistry struct {
	cfg RegistryConfig

	mu             sync.Mutex
	drafts         map[draftKey]*DraftJob
	specJobs       map[*DraftJob]struct{} // unpromoted jobs currently live in RAM or running producer
	fences         map[turnKey]*turnFence
	attempts       map[turnKey]int
	peakMemBytes   int64
	curMemBytes    int64
	discardedASRMS float64
	discardedLLMMS float64
	onDraftFailure func(sessionID string, reason string)
}

// NewDraftRegistry constructs a bounded, isolated DraftRegistry.
func NewDraftRegistry(cfg RegistryConfig) *DraftRegistry {
	if cfg.MaxActiveDrafts <= 0 {
		cfg.MaxActiveDrafts = MaxActiveDrafts
	}
	if cfg.MaxAttemptsPerTurn <= 0 {
		cfg.MaxAttemptsPerTurn = MaxAttemptsPerTurn
	}
	if cfg.UnclaimedTTLNS <= 0 {
		cfg.UnclaimedTTLNS = UnclaimedTTLNS
	}
	if cfg.MaxBufferedBytes <= 0 {
		cfg.MaxBufferedBytes = MaxBufferedBytes
	}
	if cfg.MaxAnswerTokens <= 0 || cfg.MaxAnswerTokens > MaxAnswerTokens {
		cfg.MaxAnswerTokens = MaxAnswerTokens
	}
	if cfg.MaxFences <= 0 {
		cfg.MaxFences = MaxFences
	}
	if cfg.MaxWAVBytes <= 0 {
		cfg.MaxWAVBytes = capture.DefaultMaxWAVBytes
	}
	if cfg.Clock == nil {
		cfg.Clock = NewVirtualClock(0)
	}
	return &DraftRegistry{
		cfg:      cfg,
		drafts:   make(map[draftKey]*DraftJob),
		specJobs: make(map[*DraftJob]struct{}),
		fences:   make(map[turnKey]*turnFence),
		attempts: make(map[turnKey]int),
	}
}

// PreviewAdmitResult describes the outcome of DraftRegistry.AdmitPreview.
type PreviewAdmitResult struct {
	Admitted bool
	Reason   string
	Attempt  int
	Job      *DraftJob
}

// AdmitPreview validates and reserves a bounded speculative draft job, launching
// its single-producer goroutine outside the state lock.
func (r *DraftRegistry) AdmitPreview(
	specEnabled bool,
	finalOrAckPending bool,
	snap DraftSnapshot,
	turnID string,
	revision int,
	wav []byte,
	sentAtNS *int64,
	hint string,
) (PreviewAdmitResult, error) {
	nowNS := r.cfg.Clock.NowNS()

	// Validate canonical 16 kHz mono PCM16 WAV outside lock.
	_, _, wavErr := capture.DecodeAndValidateWAVPCM16(wav, r.cfg.MaxWAVBytes)
	wavValid := wavErr == nil && len(wav) > capture.WAVHeaderBytes

	expired := false
	if sentAtNS != nil && nowNS-*sentAtNS >= r.cfg.UnclaimedTTLNS {
		expired = true
	}

	r.mu.Lock()
	r.reapExpiredLocked(nowNS)

	tk := turnKey{sessionID: snap.Binding.SessionID, turnID: turnID}
	dk := draftKey{sessionID: snap.Binding.SessionID, turnID: turnID, revision: revision}

	// Fail closed if fence capacity is full and this turn would need a new fence slot later.
	if len(r.fences) >= r.cfg.MaxFences {
		if _, exists := r.fences[tk]; !exists {
			r.mu.Unlock()
			return PreviewAdmitResult{Admitted: false, Reason: "fence_capacity_full"}, ErrFenceCapacityFull
		}
	}

	fenced := r.isFencedLocked(tk, revision)
	// Also reject duplicate preview for the exact same (session, turn, revision).
	if _, exists := r.drafts[dk]; exists {
		fenced = true
	}
	attempts := r.attempts[tk]
	activeDrafts := len(r.specJobs)

	ok := AdmitPreview(
		specEnabled,
		activeDrafts,
		r.cfg.MaxActiveDrafts,
		attempts,
		r.cfg.MaxAttemptsPerTurn,
		finalOrAckPending,
		fenced,
		expired,
		wavValid,
	)
	if !ok {
		reason := classifyAdmitSkip(specEnabled, activeDrafts, r.cfg.MaxActiveDrafts, attempts, r.cfg.MaxAttemptsPerTurn, finalOrAckPending, fenced, expired, wavValid)
		r.mu.Unlock()
		if !wavValid {
			return PreviewAdmitResult{Admitted: false, Reason: reason}, ErrInvalidWAV
		}
		return PreviewAdmitResult{Admitted: false, Reason: reason}, nil
	}

	// Copy WAV and immutable history so callers can never alias or mutate draft RAM.
	wavCopy := make([]byte, len(wav))
	copy(wavCopy, wav)
	histCopy := make([]Exchange, len(snap.History))
	copy(histCopy, snap.History)

	ctx, cancel := context.WithCancel(context.Background())
	job := &DraftJob{
		sessionID:    snap.Binding.SessionID,
		turnID:       turnID,
		revision:     revision,
		attempt:      attempts + 1,
		arm:          snap.Binding.Arm,
		createdAtNS:  nowNS,
		arrivalNS:    nowNS,
		binding:      snap.Binding,
		history:      histCopy,
		f1Snap:       snap.F1Snapshot,
		hint:         hint,
		wav:          wavCopy,
		memAccounted: int64(len(wavCopy)),
		cancel:       cancel,
		state:        DraftRunningASR,
		producerDone: make(chan struct{}),
	}
	job.cond = sync.NewCond(&job.mu)

	r.attempts[tk] = attempts + 1
	r.drafts[dk] = job
	r.specJobs[job] = struct{}{}
	r.curMemBytes += int64(len(wavCopy))
	if r.curMemBytes > r.peakMemBytes {
		r.peakMemBytes = r.curMemBytes
	}
	r.mu.Unlock()

	// Launch single-producer speculative execution completely outside registry lock.
	go r.runDraftProducer(ctx, job, wavCopy)

	return PreviewAdmitResult{
		Admitted: true,
		Reason:   "admitted",
		Attempt:  job.attempt,
		Job:      job,
	}, nil
}

func classifyAdmitSkip(
	specEnabled bool,
	activeDrafts, maxDrafts, attempts, maxAttempts int,
	finalOrAckPending, fenced, expired, wavValid bool,
) string {
	switch {
	case !wavValid:
		return "invalid_wav"
	case !specEnabled:
		return "speculation_disabled"
	case expired:
		return "expired"
	case fenced:
		return "fenced"
	case finalOrAckPending:
		return "final_or_ack_pending"
	case attempts >= maxAttempts:
		return "max_attempts_exhausted"
	case activeDrafts >= maxDrafts:
		return "busy"
	default:
		return "policy_denied"
	}
}

// Revoke idempotently fences revision and all older revisions of (sessionID, turnID),
// even if the preview has not arrived yet. Never cancels an already-promoted final.
func (r *DraftRegistry) Revoke(sessionID, turnID string, revision int) (revokedCount int, err error) {
	nowNS := r.cfg.Clock.NowNS()
	var toCancel []*DraftJob

	r.mu.Lock()
	r.reapExpiredLocked(nowNS)
	tk := turnKey{sessionID: sessionID, turnID: turnID}
	f, exists := r.fences[tk]
	if !exists {
		if len(r.fences) >= r.cfg.MaxFences {
			r.mu.Unlock()
			return 0, ErrFenceCapacityFull
		}
		f = &turnFence{maxRevokedRev: -1, live: true}
		r.fences[tk] = f
	}
	if revision > f.maxRevokedRev {
		f.maxRevokedRev = revision
	}
	f.updatedAtNS = nowNS
	f.live = true

	// Cancel and detach only unpromoted drafts at or below revision.
	for dk, job := range r.drafts {
		if dk.sessionID == sessionID && dk.turnID == turnID && dk.revision <= revision {
			delete(r.drafts, dk)
			r.releaseDraftMemLocked(job)
			toCancel = append(toCancel, job)
		}
	}
	r.mu.Unlock()

	for _, job := range toCancel {
		job.Cancel(nowNS, DraftRevoked, ErrDraftRevoked)
		r.cleanupExitedSpecJob(job)
	}
	return len(toCancel), nil
}

// ClaimResult describes the atomic /ask claim outcome.
type ClaimResult struct {
	Promoted         bool
	Job              *DraftJob
	DiscardReason    string
	DiscardedCount   int
	AttemptCount     int
}

// ClaimFinal atomically seals (sessionID, turnID) against further previews and
// attempts to promote a valid matching draft using Fari CanPromote + exact RAM
// PCM16 WAV comparison. Never performs network I/O or inference under the lock.
func (r *DraftRegistry) ClaimFinal(
	binding ContextBinding,
	turnID string,
	requestedRevision *int,
	finalWAV []byte,
) (ClaimResult, error) {
	nowNS := r.cfg.Clock.NowNS()
	var toDiscard []*DraftJob

	r.mu.Lock()
	r.reapExpiredLocked(nowNS)

	tk := turnKey{sessionID: binding.SessionID, turnID: turnID}
	f, exists := r.fences[tk]
	if !exists {
		if len(r.fences) >= r.cfg.MaxFences {
			r.mu.Unlock()
			return ClaimResult{DiscardReason: "fence_capacity_full"}, ErrFenceCapacityFull
		}
		f = &turnFence{maxRevokedRev: -1, live: true}
		r.fences[tk] = f
	}
	// Seal turn against any future previews immediately.
	wasClosed := f.closed
	f.closed = true
	f.updatedAtNS = nowNS
	f.live = true
	attemptCount := r.attempts[tk]

	var candidate *DraftJob
	var candKey draftKey
	if requestedRevision != nil {
		candKey = draftKey{sessionID: binding.SessionID, turnID: turnID, revision: *requestedRevision}
		candidate = r.drafts[candKey]
	}

	var promotedJob *DraftJob
	discardReason := "no_matching_draft"

	if candidate != nil {
		candidate.mu.Lock()
		draftPresent := true
		revMatch := requestedRevision != nil && candidate.revision == *requestedRevision
		genMatch := candidate.binding.SessionGeneration == binding.SessionGeneration
		contextMatch := candidate.binding.Epoch == binding.Epoch &&
			candidate.binding.HistoryVersion == binding.HistoryVersion &&
			candidate.binding.F1StateVersion == binding.F1StateVersion &&
			candidate.binding.F1Enabled == binding.F1Enabled &&
			candidate.binding.F2Enabled == binding.F2Enabled &&
			candidate.binding.Arm == binding.Arm
		modelMatch := candidate.binding.Model == binding.Model
		promptMatch := candidate.binding.PromptFingerprint == binding.PromptFingerprint
		// Exact RAM PCM16 WAV byte-for-byte comparison (never transcript similarity!).
		wavExactMatch := capture.EqualPCM16WAV(candidate.wav, finalWAV)
		fenced := wasClosed || (f.maxRevokedRev >= candidate.revision) || candidate.canceled
		expired := (nowNS - candidate.createdAtNS) >= r.cfg.UnclaimedTTLNS
		alreadyPromoted := candidate.promoted
		failedBeforeClaim := candidate.done && candidate.err != nil

		allowed := CanPromote(
			draftPresent,
			revMatch,
			genMatch,
			contextMatch,
			modelMatch,
			promptMatch,
			wavExactMatch,
			fenced,
			expired,
			alreadyPromoted,
		) && !failedBeforeClaim

		if allowed {
			candidate.promoted = true
			candidate.promotedAtNS = tsPtr(nowNS)
			candidate.state = DraftPromoted
			// Clear PCM once validated & promoted; no longer needed in RAM.
			wavFreed := int64(len(candidate.wav))
			r.curMemBytes -= wavFreed
			if r.curMemBytes < 0 {
				r.curMemBytes = 0
			}
			candidate.memAccounted -= wavFreed
			if candidate.memAccounted < 0 {
				candidate.memAccounted = 0
			}
			candidate.wav = nil
			candidate.cond.Broadcast()
			candidate.mu.Unlock()

			delete(r.drafts, candKey)
			delete(r.specJobs, candidate) // ownership transferred to final stream
			promotedJob = candidate
			discardReason = ""
		} else {
			discardReason = classifyDiscardReason(revMatch, genMatch, contextMatch, modelMatch, promptMatch, wavExactMatch, fenced, expired, alreadyPromoted, failedBeforeClaim)
			candidate.mu.Unlock()
		}
	}

	// Discard any remaining unpromoted drafts for this (session, turn) cleanly.
	for dk, job := range r.drafts {
		if dk.sessionID == binding.SessionID && dk.turnID == turnID {
			delete(r.drafts, dk)
			r.releaseDraftMemLocked(job)
			toDiscard = append(toDiscard, job)
		}
	}
	r.mu.Unlock()

	for _, job := range toDiscard {
		job.Cancel(nowNS, DraftDiscarded, ErrDraftSkipped)
		r.cleanupExitedSpecJob(job)
	}

	return ClaimResult{
		Promoted:       promotedJob != nil,
		Job:            promotedJob,
		DiscardReason:  discardReason,
		DiscardedCount: len(toDiscard),
		AttemptCount:   attemptCount,
	}, nil
}

func classifyDiscardReason(revMatch, genMatch, contextMatch, modelMatch, promptMatch, wavExactMatch, fenced, expired, alreadyPromoted, failedBeforeClaim bool) string {
	switch {
	case failedBeforeClaim:
		return "draft_failed"
	case alreadyPromoted:
		return "already_promoted"
	case expired:
		return "expired"
	case fenced:
		return "fenced"
	case !genMatch:
		return "generation_mismatch"
	case !contextMatch:
		return "context_version_mismatch"
	case !modelMatch:
		return "model_mismatch"
	case !promptMatch:
		return "prompt_mismatch"
	case !revMatch:
		return "revision_mismatch"
	case !wavExactMatch:
		return "wav_mismatch"
	default:
		return "policy_denied"
	}
}

// StopTurn seals (sessionID, turnID) and cancels/releases all unpromoted drafts for it.
func (r *DraftRegistry) StopTurn(sessionID, turnID string) int {
	nowNS := r.cfg.Clock.NowNS()
	var toCancel []*DraftJob

	r.mu.Lock()
	r.reapExpiredLocked(nowNS)
	tk := turnKey{sessionID: sessionID, turnID: turnID}
	if f, ok := r.fences[tk]; ok {
		f.closed = true
		f.updatedAtNS = nowNS
		f.live = true
	} else if len(r.fences) < r.cfg.MaxFences {
		r.fences[tk] = &turnFence{maxRevokedRev: -1, closed: true, updatedAtNS: nowNS, live: true}
	}
	for dk, job := range r.drafts {
		if dk.sessionID == sessionID && dk.turnID == turnID {
			delete(r.drafts, dk)
			r.releaseDraftMemLocked(job)
			toCancel = append(toCancel, job)
		}
	}
	r.mu.Unlock()

	for _, job := range toCancel {
		job.Cancel(nowNS, DraftDiscarded, ErrDraftRevoked)
		r.cleanupExitedSpecJob(job)
	}
	return len(toCancel)
}

// ClearSession cancels and releases all drafts, PCM, queues, and turn attempts for sessionID.
// Existing live fences for closed turns remain protected unless explicitly expired;
// session generation bump invalidates all prior context bindings.
func (r *DraftRegistry) ClearSession(sessionID string) int {
	nowNS := r.cfg.Clock.NowNS()
	var toCancel []*DraftJob

	r.mu.Lock()
	r.reapExpiredLocked(nowNS)
	for dk, job := range r.drafts {
		if dk.sessionID == sessionID {
			delete(r.drafts, dk)
			r.releaseDraftMemLocked(job)
			toCancel = append(toCancel, job)
		}
	}
	for tk := range r.attempts {
		if tk.sessionID == sessionID {
			delete(r.attempts, tk)
		}
	}
	// Mark all fences for this session closed so no late preview from the cleared
	// generation can slip in, without evicting live fences.
	for tk, f := range r.fences {
		if tk.sessionID == sessionID {
			f.closed = true
			f.updatedAtNS = nowNS
		}
	}
	r.mu.Unlock()

	for _, job := range toCancel {
		job.Cancel(nowNS, DraftDiscarded, ErrDraftRevoked)
		r.cleanupExitedSpecJob(job)
	}
	return len(toCancel)
}

// ReapExpired sweeps and cancels all unpromoted drafts past UnclaimedTTLNS.
func (r *DraftRegistry) ReapExpired() int {
	nowNS := r.cfg.Clock.NowNS()
	r.mu.Lock()
	expired := r.reapExpiredLocked(nowNS)
	r.mu.Unlock()

	for _, job := range expired {
		job.Cancel(nowNS, DraftExpired, ErrDraftExpired)
		r.cleanupExitedSpecJob(job)
	}
	return len(expired)
}

// reapExpiredLocked detaches expired drafts under r.mu and returns them for cancellation outside lock.
func (r *DraftRegistry) reapExpiredLocked(nowNS int64) []*DraftJob {
	var expired []*DraftJob
	for dk, job := range r.drafts {
		if nowNS-job.createdAtNS >= r.cfg.UnclaimedTTLNS {
			delete(r.drafts, dk)
			r.releaseDraftMemLocked(job)
			expired = append(expired, job)
		}
	}
	// Note: live fences are NEVER evicted to admit new previews.
	return expired
}

func (r *DraftRegistry) isFencedLocked(tk turnKey, revision int) bool {
	f, ok := r.fences[tk]
	if !ok {
		return false
	}
	return f.closed || revision <= f.maxRevokedRev
}

func (r *DraftRegistry) releaseDraftMemLocked(job *DraftJob) {
	job.mu.Lock()
	freed := job.memAccounted
	job.memAccounted = 0
	job.mu.Unlock()
	r.curMemBytes -= freed
	if r.curMemBytes < 0 {
		r.curMemBytes = 0
	}
}

// ReleaseJobMemory frees any retained PCM/event buffers on a promoted or finished
// DraftJob and updates registry RAM accounting atomically under lock order r.mu -> job.mu.
func (r *DraftRegistry) ReleaseJobMemory(job *DraftJob) {
	if job == nil {
		return
	}
	r.mu.Lock()
	job.mu.Lock()
	freed := job.memAccounted
	job.memAccounted = 0
	job.wav = nil
	job.events = nil
	job.bufferedBytes = 0
	job.mu.Unlock()
	r.curMemBytes -= freed
	if r.curMemBytes < 0 {
		r.curMemBytes = 0
	}
	r.mu.Unlock()
}

func (r *DraftRegistry) cleanupExitedSpecJob(job *DraftJob) {
	job.mu.Lock()
	exited := job.producerExited
	promoted := job.promoted
	job.mu.Unlock()
	if exited && !promoted {
		r.mu.Lock()
		delete(r.specJobs, job)
		r.mu.Unlock()
	}
}

// ActiveDraftCount returns the number of active unpromoted speculative jobs (in RAM or in-flight).
func (r *DraftRegistry) ActiveDraftCount() int {
	r.ReapExpired()
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.specJobs)
}

// RetainedDraftCount returns the number of unpromoted drafts currently stored in the map.
func (r *DraftRegistry) RetainedDraftCount() int {
	r.ReapExpired()
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.drafts)
}

// FenceCount returns the current number of active fences/tombstones.
func (r *DraftRegistry) FenceCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.fences)
}

// PeakMemoryBytes returns the high-water mark of draft PCM + buffered event payload bytes.
func (r *DraftRegistry) PeakMemoryBytes() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.peakMemBytes
}

// CurrentMemoryBytes returns currently held draft RAM bytes (should be 0 after cleanup/TTL).
func (r *DraftRegistry) CurrentMemoryBytes() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.curMemBytes
}

// DiscardedWorkMS returns cumulative discarded speculative ASR and Qwen milliseconds.
func (r *DraftRegistry) DiscardedWorkMS() (asrMS, llmMS float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.discardedASRMS, r.discardedLLMMS
}

// WaitIdle waits until all unpromoted speculative producer goroutines have exited,
// or until timeout elapses. Useful in deterministic tests to verify zero leaks.
func (r *DraftRegistry) WaitIdle(timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		r.ReapExpired()
		r.mu.Lock()
		var chans []chan struct{}
		for j := range r.specJobs {
			chans = append(chans, j.producerDone)
		}
		r.mu.Unlock()
		if len(chans) == 0 {
			return true
		}
		rem := time.Until(deadline)
		if rem <= 0 {
			return false
		}
		t := time.NewTimer(min(rem, 10*time.Millisecond))
		select {
		case <-chans[0]:
			t.Stop()
		case <-t.C:
		}
	}
}

func (r *DraftRegistry) recordPeakMemLocked(delta int64) {
	r.curMemBytes += delta
	if r.curMemBytes < 0 {
		r.curMemBytes = 0
	}
	if r.curMemBytes > r.peakMemBytes {
		r.peakMemBytes = r.curMemBytes
	}
}

// runDraftProducer executes the single-producer speculative pipeline for one DraftJob.
// R arms stop cleanly after Whisper; P arms proceed to Qwen with private F1 guarding.
func (r *DraftRegistry) runDraftProducer(ctx context.Context, job *DraftJob, wavCopy []byte) {
	defer func() {
		job.mu.Lock()
		job.done = true
		job.producerExited = true
		promoted := job.promoted
		if !promoted && (job.canceled || job.err != nil) {
			job.wav = nil
			job.events = nil
			job.bufferedBytes = 0
		}
		// Record discarded work if this draft was never promoted and did work.
		asrBusyMS := float64(job.asrRes.BusyNS) / 1e6
		llmBusyMS := float64(job.llmRes.BusyNS) / 1e6
		isDiscarded := !promoted && (job.canceled || job.err != nil)
		job.cond.Broadcast()
		job.mu.Unlock()

		r.mu.Lock()
		if isDiscarded {
			r.discardedASRMS += asrBusyMS
			r.discardedLLMMS += llmBusyMS
		}
		// If job is no longer in drafts (revoked/expired/discarded) or failed, remove from specJobs.
		dk := draftKey{sessionID: job.sessionID, turnID: job.turnID, revision: job.revision}
		if cur, ok := r.drafts[dk]; !ok || cur != job {
			delete(r.specJobs, job)
			if !promoted {
				r.releaseDraftMemLocked(job)
			}
		} else if job.err != nil && !promoted {
			delete(r.drafts, dk)
			delete(r.specJobs, job)
			r.releaseDraftMemLocked(job)
		}
		onFail := r.onDraftFailure
		jobErr := job.err
		r.mu.Unlock()

		if onFail != nil && jobErr != nil && !errors.Is(jobErr, ErrDraftRevoked) && !errors.Is(jobErr, ErrDraftExpired) && !errors.Is(jobErr, context.Canceled) {
			onFail(job.sessionID, jobErr.Error())
		}

		close(job.producerDone)
	}()

	// Step 1: Whisper ASR (resident serialized 1-slot recognizer).
	asrRes, asrErr := r.cfg.ASR.Recognize(ctx, ASRRequest{
		SessionID: job.sessionID,
		TurnID:    job.turnID,
		Revision:  job.revision,
		IsDraft:   true,
		WAV:       wavCopy,
		Hint:      job.hint,
	})

	job.mu.Lock()
	job.asrDone = true
	job.asrRes = asrRes
	job.asrErr = asrErr
	job.queueNS = tsPtr(asrRes.QueueStartNS)
	if asrRes.StartNS > 0 {
		job.asrStartNS = tsPtr(asrRes.StartNS)
	}
	if asrRes.EndNS > 0 {
		job.asrEndNS = tsPtr(asrRes.EndNS)
	}
	if asrErr != nil {
		job.err = asrErr
		job.errCode = "asr_error"
		if !job.promoted {
			job.state = DraftFailed
		}
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}
	// Check TTL expiry before buffering or starting Qwen.
	if !job.promoted && (r.cfg.Clock.NowNS()-job.createdAtNS) >= r.cfg.UnclaimedTTLNS {
		job.err = ErrDraftExpired
		job.errCode = "expired"
		job.state = DraftExpired
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}
	job.mu.Unlock()

	// Buffer EventHeard as seq 1.
	if err := r.appendDraftEvent(job, EventHeard, asrRes.Transcript, "", ""); err != nil {
		return
	}

	// R arms stop after Whisper and await promotion or expiry/revoke.
	if job.arm == capture.ArmR300 || job.arm == capture.ArmR400 {
		job.mu.Lock()
		if !job.promoted && !job.canceled {
			job.state = DraftASRReady
		}
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}

	// P arms continue immediately into Qwen on the same single-producer job.
	if job.arm != capture.ArmP300 && job.arm != capture.ArmP400 {
		return
	}

	if err := ctx.Err(); err != nil {
		job.mu.Lock()
		job.err = err
		job.errCode = "canceled"
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}

	job.mu.Lock()
	if !job.promoted && !job.canceled {
		job.state = DraftStreamingLLM
	}
	job.mu.Unlock()

	// Build private F1 context and private StreamGuard (IsDraft=true -> zero session mutations!).
	pctx := f1.BuildProviderContext(job.f1Snap)
	snapCopy := job.f1Snap
	guard := f1.NewStreamGuard(f1.GuardConfig{
		Enabled:  job.binding.F1Enabled,
		Topic:    asrRes.Transcript,
		Snapshot: &snapCopy,
		Epoch:    job.binding.Epoch,
		TurnID:   job.turnID,
		IsDraft:  true,
		RetryFn: func(req f1.RetryRequest) (string, error) {
			var b strings.Builder
			_, rErr := r.cfg.LLM.Stream(ctx, LLMRequest{
				SessionID:         job.sessionID,
				TurnID:            job.turnID,
				Revision:          job.revision,
				IsDraft:           true,
				Model:             job.binding.Model,
				PromptFingerprint: job.binding.PromptFingerprint,
				Transcript:        asrRes.Transcript,
				History:           job.history,
				ProviderContext:   pctx,
				RetryInstruction:  req.Instruction,
				MaxTokens:         r.cfg.MaxAnswerTokens,
			}, func(tok string) error {
				b.WriteString(tok)
				return nil
			})
			return b.String(), rErr
		},
	})

	clauseSplitter := &incrementalClauseEmitter{}
	llmRes, llmErr := r.cfg.LLM.Stream(ctx, LLMRequest{
		SessionID:         job.sessionID,
		TurnID:            job.turnID,
		Revision:          job.revision,
		IsDraft:           true,
		Model:             job.binding.Model,
		PromptFingerprint: job.binding.PromptFingerprint,
		Transcript:        asrRes.Transcript,
		History:           job.history,
		ProviderContext:   pctx,
		MaxTokens:         r.cfg.MaxAnswerTokens,
	}, func(tok string) error {
		job.mu.Lock()
		if job.firstQwenNS == nil {
			job.firstQwenNS = tsPtr(r.cfg.Clock.NowNS())
		}
		job.mu.Unlock()

		accepted := guard.Push(tok)
		for _, delta := range accepted {
			if err := r.appendDraftEvent(job, EventDelta, delta, "", ""); err != nil {
				return err
			}
			for _, phrase := range clauseSplitter.Push(delta) {
				if err := r.appendDraftEvent(job, EventPhrase, phrase, "", ""); err != nil {
					return err
				}
			}
		}
		return nil
	})

	job.mu.Lock()
	job.llmRes = llmRes
	job.llmErr = llmErr
	if llmRes.FirstTokenNS != nil && job.firstQwenNS == nil {
		job.firstQwenNS = copyTS(llmRes.FirstTokenNS)
	}
	if llmRes.SlotReleasedNS > 0 {
		job.slotReleaseNS = tsPtr(llmRes.SlotReleasedNS)
	}
	if llmRes.CanceledAtNS != nil && job.canceledAtNS == nil {
		job.canceledAtNS = copyTS(llmRes.CanceledAtNS)
	}
	job.mu.Unlock()

	if llmErr != nil {
		job.mu.Lock()
		if job.err == nil {
			job.err = llmErr
			if errors.Is(llmErr, ErrBufferOverflow) {
				job.errCode = "buffer_overflow"
			} else if errors.Is(llmErr, context.Canceled) {
				job.errCode = "canceled"
			} else {
				job.errCode = "llm_error"
			}
		}
		if !job.promoted && !job.canceled {
			job.state = DraftFailed
		}
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}

	flushRes, flushErr := guard.Flush()
	if flushErr != nil {
		job.mu.Lock()
		job.err = flushErr
		job.errCode = "f1_guard_error"
		if !job.promoted {
			job.state = DraftFailed
		}
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}

	for _, delta := range flushRes.EmittedDeltas {
		if err := r.appendDraftEvent(job, EventDelta, delta, "", ""); err != nil {
			return
		}
		for _, phrase := range clauseSplitter.Push(delta) {
			if err := r.appendDraftEvent(job, EventPhrase, phrase, "", ""); err != nil {
				return
			}
		}
	}
	if tail := clauseSplitter.Flush(); tail != "" {
		if err := r.appendDraftEvent(job, EventPhrase, tail, "", ""); err != nil {
			return
		}
	}

	job.mu.Lock()
	job.openerAllowed = flushRes.OpenerAllowed
	job.f1SuppressedCount = flushRes.OpenerSuppressedCount
	job.f1FallbackUsed = flushRes.FallbackUsed
	job.f1Status = flushRes.Status
	job.acceptedText = flushRes.AcceptedText
	job.mu.Unlock()

	if flushRes.Status == f1.GuardRequestRetry {
		_ = r.appendDraftEvent(job, EventError, "", "unable to produce a non-repetitive response; please retry", "f1_request_retry")
		job.mu.Lock()
		job.err = fmt.Errorf("f1 guard requested retry")
		job.errCode = "f1_request_retry"
		if !job.promoted {
			job.state = DraftFailed
		}
		job.cond.Broadcast()
		job.mu.Unlock()
		return
	}

	if err := r.appendDraftEvent(job, EventEnd, "", "", ""); err != nil {
		return
	}

	job.mu.Lock()
	if !job.promoted && !job.canceled {
		job.state = DraftCompleted
	}
	job.cond.Broadcast()
	job.mu.Unlock()
}

func (r *DraftRegistry) appendDraftEvent(job *DraftJob, typ EventType, text, errMsg, code string) error {
	nowNS := r.cfg.Clock.NowNS()
	r.mu.Lock()
	job.mu.Lock()
	if job.canceled {
		job.mu.Unlock()
		r.mu.Unlock()
		return context.Canceled
	}
	job.nextSeq++
	ev := StreamEvent{
		Seq:         job.nextSeq,
		Type:        typ,
		SessionID:   job.sessionID,
		TurnID:      job.turnID,
		Revision:    job.revision,
		Text:        text,
		Error:       errMsg,
		Code:        code,
		TimestampNS: nowNS,
		Final:       false, // Rewritten to true ONLY by the final /ask owner upon promotion!
		IsDraft:     true,
	}
	addBytes := ev.PayloadBytes()
	if job.bufferedBytes+addBytes > r.cfg.MaxBufferedBytes {
		job.err = ErrBufferOverflow
		job.errCode = "buffer_overflow"
		if !job.promoted {
			job.state = DraftFailed
		}
		job.cond.Broadcast()
		job.mu.Unlock()
		r.mu.Unlock()
		return ErrBufferOverflow
	}
	job.events = append(job.events, ev)
	job.bufferedBytes += addBytes
	job.memAccounted += int64(addBytes)
	if job.bufferedBytes > job.peakBufferedBytes {
		job.peakBufferedBytes = job.bufferedBytes
	}
	job.cond.Broadcast()
	job.mu.Unlock()
	r.recordPeakMemLocked(int64(addBytes))
	r.mu.Unlock()
	return nil
}

// incrementalClauseEmitter splits accepted text into spoken phrases on sentence
// boundaries outside double quotes, matching f1.SplitClauses semantics.
type incrementalClauseEmitter struct {
	buf     strings.Builder
	inQuote bool
}

func (c *incrementalClauseEmitter) Push(delta string) []string {
	var phrases []string
	for _, r := range delta {
		if r == '"' || r == '“' || r == '”' {
			c.inQuote = !c.inQuote
		}
		c.buf.WriteRune(r)
		if !c.inQuote && (r == '.' || r == '?' || r == '!' || r == '\n') {
			part := strings.TrimSpace(c.buf.String())
			if part != "" {
				phrases = append(phrases, part)
			}
			c.buf.Reset()
		}
	}
	return phrases
}

func (c *incrementalClauseEmitter) Flush() string {
	part := strings.TrimSpace(c.buf.String())
	c.buf.Reset()
	return part
}
