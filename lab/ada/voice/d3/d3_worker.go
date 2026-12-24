package d3

import (
	"strings"
	"sync"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/plan"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
)

// -----------------------------------------------------------------------------
// Isolated Speculative Voice Worker (RAM-only, Zero UI / Playback / RealPredictor Refs)
// -----------------------------------------------------------------------------

// SilentRAMBuffer holds a single speculative mono 16 kHz PCM16 clause rendered
// in RAM completely outside the playback graph.
type SilentRAMBuffer struct {
	TurnID             string            `json:"turn_id"`
	SessionID          string            `json:"session_id"`
	Epoch              uint64            `json:"epoch"`
	Revision           int               `json:"revision"`
	ClauseID           string            `json:"clause_id"`
	Phrase             string            `json:"-"` // never serialized into redacted artifacts
	ContextDigest      string            `json:"context_digest"`
	VoiceBuildHash     string            `json:"voice_build_hash"`
	PredictorBaseHash  string            `json:"predictor_base_hash"`
	PlanHash           string            `json:"plan_hash"`
	PostPredictorState PredictorSnapshot `json:"-"`
	PCM16              []int16           `json:"-"`
	PCMBytes           []byte            `json:"-"`
	PCMByteLen         int               `json:"pcm_byte_len"`
	PCMSHA256          string            `json:"pcm_sha256"`
	DurationMS         float64           `json:"duration_ms"`
	WorkerWallMS       float64           `json:"worker_wall_ms"`
	WorkerModelMS      float64           `json:"worker_model_ms"`
	ActiveSpecialists  int               `json:"active_specialists"`
}

// SilentDraftRequest is the message delivered over SideChannelEpoch to the
// isolated SpeculativeVoiceWorker.
type SilentDraftRequest struct {
	TurnID            string
	SessionID         string
	Epoch             uint64
	OptIn             bool
	PrivateChannel    bool
	Draft             plan.DraftClause
	PredictorSnap     PredictorSnapshot // deep-cloned before crossing channel boundary
	VoiceBuildHash    string
	Profile           voice.PrecisionProfile
	PronunciationSalt int
	TurnIndex         int
	MaxBufferBytes    int
	SimulatedDelay    time.Duration // optional delay for deterministic concurrency/race tests
}

// SilentDraftReceipt reports the isolated worker's admission and render outcome.
type SilentDraftReceipt struct {
	TurnID            string  `json:"turn_id"`
	Revision          int     `json:"revision"`
	Admitted          bool    `json:"admitted"`
	RejectedReason    string  `json:"rejected_reason,omitempty"`
	PCMByteLen        int     `json:"pcm_byte_len"`
	PCMSHA256         string  `json:"pcm_sha256,omitempty"`
	PlanHash          string  `json:"plan_hash,omitempty"`
	WorkerWallMS      float64 `json:"worker_wall_ms"`
	WorkerModelMS     float64 `json:"worker_model_ms"`
	ActiveSpecialists int     `json:"active_specialists"`
}

// FinalClauseSpec carries the authoritative final-arrival invariants required
// for strict 6-invariant buffer promotion.
type FinalClauseSpec struct {
	TurnID            string
	Phrase            string
	PlanHash          string
	ContextDigest     string
	VoiceBuildHash    string
	PredictorBaseHash string
	Revision          int
	Stopped           bool
}

// PromotionDecision records the Fari 4 can_promote_buffer evaluation result.
type PromotionDecision struct {
	Promoted         bool           `json:"promoted"`
	HadBuffer        bool           `json:"had_buffer"`
	Inputs           PromotionInput `json:"inputs"`
	RejectReasons    []string       `json:"reject_reasons,omitempty"`
	DiscardedBytes   int            `json:"discarded_bytes"`
	DiscardedModelMS float64        `json:"discarded_model_ms"`
}

// WorkerTelemetry summarizes isolated speculative worker resource usage and
// overhead reported separately from critical-path latency.
type WorkerTelemetry struct {
	TotalRequests          int     `json:"total_requests"`
	AdmittedBuffers        int     `json:"admitted_buffers"`
	RejectedRequests       int     `json:"rejected_requests"`
	PromotedBuffers        int     `json:"promoted_buffers"`
	MismatchDiscards       int     `json:"mismatch_discards"`
	StoppedDiscards        int     `json:"stopped_discards"`
	EvictedDiscards        int     `json:"evicted_discards"`
	ActiveBuffers          int     `json:"active_buffers"`
	PeakPCMBytesPerTurn    int     `json:"peak_pcm_bytes_per_turn"`
	TotalWorkerWallMS      float64 `json:"total_worker_wall_ms"`
	TotalWorkerModelMS     float64 `json:"total_worker_model_ms"`
	DiscardedWorkerModelMS float64 `json:"discarded_worker_model_ms"`
}

type workerTurnSlot struct {
	buffer      *SilentRAMBuffer
	stopped     bool
	evicted     bool
	stopReason  string
	evictReason string
}

type workerJob struct {
	req  SilentDraftRequest
	done chan SilentDraftReceipt
}

// SpeculativeVoiceWorker is an isolated background worker that renders
// revision-scoped draft clauses into a bounded RAM buffer (max 1 buffer per
// turn, <= 64,000 bytes mono 16 kHz PCM16). By construction, it has NO
// reference to UI sinks, playback graphs, or RealPredictor.
type SpeculativeVoiceWorker struct {
	maxBufBytes int
	jobs        chan workerJob
	stopCh      chan struct{}
	closeOnce   sync.Once
	wg          sync.WaitGroup

	mu                     sync.Mutex
	slots                  map[string]*workerTurnSlot
	totalRequests          int
	admittedBuffers        int
	rejectedRequests       int
	promotedBuffers        int
	mismatchDiscards       int
	stoppedDiscards        int
	evictedDiscards        int
	peakPCMBytesPerTurn    int
	totalWorkerWallMS      float64
	totalWorkerModelMS     float64
	discardedWorkerModelMS float64
}

// NewSpeculativeVoiceWorker launches an isolated speculative worker goroutine
// with a hard RAM cap clamped to MaxSilentBufferBytes (64,000 bytes).
func NewSpeculativeVoiceWorker(maxBufBytes int) *SpeculativeVoiceWorker {
	if maxBufBytes <= 0 || maxBufBytes > MaxSilentBufferBytes {
		maxBufBytes = MaxSilentBufferBytes
	}
	w := &SpeculativeVoiceWorker{
		maxBufBytes: maxBufBytes,
		jobs:        make(chan workerJob, 64),
		stopCh:      make(chan struct{}),
		slots:       make(map[string]*workerTurnSlot),
	}
	w.wg.Add(1)
	go w.loop()
	return w
}

func (w *SpeculativeVoiceWorker) loop() {
	defer w.wg.Done()
	for {
		select {
		case <-w.stopCh:
			return
		case job := <-w.jobs:
			receipt := w.processJob(job.req)
			job.done <- receipt
		}
	}
}

// Close shuts down the isolated worker goroutine and clears all RAM buffers.
func (w *SpeculativeVoiceWorker) Close() {
	w.closeOnce.Do(func() {
		close(w.stopCh)
		w.wg.Wait()
		w.mu.Lock()
		for _, slot := range w.slots {
			if slot.buffer != nil {
				clear(slot.buffer.PCMBytes)
				slot.buffer = nil
			}
		}
		clear(w.slots)
		w.mu.Unlock()
	})
}

func (w *SpeculativeVoiceWorker) getOrCreateSlotLocked(turnID string) *workerTurnSlot {
	slot, ok := w.slots[turnID]
	if !ok {
		slot = &workerTurnSlot{}
		w.slots[turnID] = slot
	}
	return slot
}

// SubmitAsync enqueues a draft render on the isolated worker goroutine and
// returns a channel delivering the SilentDraftReceipt.
func (w *SpeculativeVoiceWorker) SubmitAsync(req SilentDraftRequest) <-chan SilentDraftReceipt {
	// Deep-clone predictor snapshot at the channel boundary so caller mutations
	// or worker mutations can never alias.
	req.PredictorSnap = req.PredictorSnap.Clone()
	done := make(chan SilentDraftReceipt, 1)
	select {
	case <-w.stopCh:
		done <- SilentDraftReceipt{
			TurnID:         req.TurnID,
			Revision:       req.Draft.Revision,
			Admitted:       false,
			RejectedReason: "worker_closed",
		}
	case w.jobs <- workerJob{req: req, done: done}:
	}
	return done
}

// SubmitSync submits a draft render and waits for completion.
func (w *SpeculativeVoiceWorker) SubmitSync(req SilentDraftRequest) SilentDraftReceipt {
	return <-w.SubmitAsync(req)
}

func (w *SpeculativeVoiceWorker) processJob(req SilentDraftRequest) SilentDraftReceipt {
	rec := SilentDraftReceipt{
		TurnID:   req.TurnID,
		Revision: req.Draft.Revision,
	}

	maxCap := w.maxBufBytes
	if req.MaxBufferBytes > 0 {
		maxCap = req.MaxBufferBytes
	}

	// Build phoneme plan strictly from the deep-cloned predictor snapshot.
	snapClone := req.PredictorSnap.Clone()
	baseHash := snapClone.StateHash()
	pPlan, err := BuildPhonemePlan(req.Draft.Text, snapClone, req.VoiceBuildHash, req.Profile, req.PronunciationSalt)
	if err != nil {
		w.mu.Lock()
		w.totalRequests++
		w.rejectedRequests++
		w.mu.Unlock()
		rec.RejectedReason = "plan_error"
		return rec
	}

	// Pre-render Fari 4 admission check (opt_in, private_channel, active_buffers==0,
	// buf_bytes<=max_buf_bytes<=64000, not turn_stopped).
	w.mu.Lock()
	w.totalRequests++
	slot := w.getOrCreateSlotLocked(req.TurnID)
	activeCount := 0
	if slot.buffer != nil {
		activeCount = 1
	}
	turnStopped := slot.stopped
	turnEvicted := slot.evicted
	w.mu.Unlock()

	if turnEvicted {
		w.mu.Lock()
		w.rejectedRequests++
		w.mu.Unlock()
		rec.RejectedReason = "turn_evicted_before_render"
		return rec
	}

	admitPre := AdmitSilentRender(AdmissionInput{
		OptIn:          req.OptIn,
		PrivateChannel: req.PrivateChannel,
		ActiveBuffers:  activeCount,
		BufBytes:       pPlan.EstimatedPCMBytes,
		MaxBufBytes:    maxCap,
		TurnStopped:    turnStopped,
	})
	if !admitPre {
		w.mu.Lock()
		w.rejectedRequests++
		w.mu.Unlock()
		rec.PCMByteLen = pPlan.EstimatedPCMBytes
		rec.RejectedReason = classifyAdmissionRejection(req.OptIn, req.PrivateChannel, activeCount, pPlan.EstimatedPCMBytes, maxCap, turnStopped)
		return rec
	}

	// Optional simulated delay to stress concurrent stop/evict races.
	if req.SimulatedDelay > 0 {
		select {
		case <-time.After(req.SimulatedDelay):
		case <-w.stopCh:
			rec.RejectedReason = "worker_closed"
			return rec
		}
	}

	// Synthesize PCM16 purely in RAM using deterministic parametric synthesis.
	pcm16, pcmBytes, pcmSHA, wallMS, err := SynthesizeClausePCM(pPlan)
	if err != nil {
		w.mu.Lock()
		w.rejectedRequests++
		w.mu.Unlock()
		rec.RejectedReason = "synth_error"
		return rec
	}

	modelRenderMS, _ := browserRenderModelMS(len(pPlan.Phones), pPlan.DurationMS, req.TurnIndex)

	// Re-check turn state & exact rendered PCM byte size under lock before storing in RAM!
	w.mu.Lock()
	defer w.mu.Unlock()

	w.totalWorkerWallMS += wallMS
	w.totalWorkerModelMS += modelRenderMS

	slot = w.getOrCreateSlotLocked(req.TurnID)
	activeNow := 0
	if slot.buffer != nil {
		activeNow = 1
	}

	if slot.stopped {
		clear(pcmBytes)
		w.stoppedDiscards++
		w.discardedWorkerModelMS += modelRenderMS
		rec.WorkerWallMS = wallMS
		rec.WorkerModelMS = modelRenderMS
		rec.RejectedReason = "stopped_during_render"
		return rec
	}
	if slot.evicted {
		clear(pcmBytes)
		w.evictedDiscards++
		w.discardedWorkerModelMS += modelRenderMS
		rec.WorkerWallMS = wallMS
		rec.WorkerModelMS = modelRenderMS
		rec.RejectedReason = "evicted_during_render"
		return rec
	}

	admitPost := AdmitSilentRender(AdmissionInput{
		OptIn:          req.OptIn,
		PrivateChannel: req.PrivateChannel,
		ActiveBuffers:  activeNow,
		BufBytes:       len(pcmBytes),
		MaxBufBytes:    maxCap,
		TurnStopped:    slot.stopped,
	})
	if !admitPost {
		clear(pcmBytes)
		w.rejectedRequests++
		w.discardedWorkerModelMS += modelRenderMS
		rec.PCMByteLen = len(pcmBytes)
		rec.WorkerWallMS = wallMS
		rec.WorkerModelMS = modelRenderMS
		rec.RejectedReason = classifyAdmissionRejection(req.OptIn, req.PrivateChannel, activeNow, len(pcmBytes), maxCap, slot.stopped)
		return rec
	}

	buf := &SilentRAMBuffer{
		TurnID:             req.TurnID,
		SessionID:          req.SessionID,
		Epoch:              req.Epoch,
		Revision:           req.Draft.Revision,
		ClauseID:           req.Draft.ClauseID,
		Phrase:             pPlan.Phrase,
		ContextDigest:      req.Draft.ConstraintDigest,
		VoiceBuildHash:     pPlan.VoiceBuildHash,
		PredictorBaseHash:  baseHash,
		PlanHash:           pPlan.PlanHash,
		PostPredictorState: pPlan.PostPredictorState.Clone(),
		PCM16:              pcm16,
		PCMBytes:           pcmBytes,
		PCMByteLen:         len(pcmBytes),
		PCMSHA256:          pcmSHA,
		DurationMS:         pPlan.DurationMS,
		WorkerWallMS:       wallMS,
		WorkerModelMS:      modelRenderMS,
		ActiveSpecialists:  pPlan.ActiveSpecialists,
	}
	slot.buffer = buf
	w.admittedBuffers++
	if buf.PCMByteLen > w.peakPCMBytesPerTurn {
		w.peakPCMBytesPerTurn = buf.PCMByteLen
	}

	rec.Admitted = true
	rec.PCMByteLen = buf.PCMByteLen
	rec.PCMSHA256 = buf.PCMSHA256
	rec.PlanHash = buf.PlanHash
	rec.WorkerWallMS = wallMS
	rec.WorkerModelMS = modelRenderMS
	rec.ActiveSpecialists = pPlan.ActiveSpecialists
	return rec
}

func classifyAdmissionRejection(optIn, privateChannel bool, activeBuffers, bufBytes, maxBufBytes int, stopped bool) string {
	switch {
	case !optIn:
		return "opt_in_disabled"
	case !privateChannel:
		return "not_private_channel"
	case stopped:
		return "turn_stopped"
	case activeBuffers != 0:
		return "buffer_cap_one_per_turn"
	case bufBytes <= 0:
		return "empty_buffer"
	case maxBufBytes > MaxSilentBufferBytes || bufBytes > maxBufBytes:
		return "exceeds_2s_ram_bound"
	default:
		return "policy_denied"
	}
}

// StopTurn marks turnID stopped and immediately wipes any held RAM buffer.
func (w *SpeculativeVoiceWorker) StopTurn(turnID, reason string) (discarded bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	slot := w.getOrCreateSlotLocked(turnID)
	slot.stopped = true
	slot.stopReason = reason
	if slot.buffer != nil {
		w.stoppedDiscards++
		w.discardedWorkerModelMS += slot.buffer.WorkerModelMS
		clear(slot.buffer.PCMBytes)
		slot.buffer = nil
		return true
	}
	return false
}

// EvictTurn simulates memory-pressure eviction for turnID, immediately wiping
// any held RAM buffer and preventing promotion or late admission.
func (w *SpeculativeVoiceWorker) EvictTurn(turnID, reason string) (evicted bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	slot := w.getOrCreateSlotLocked(turnID)
	slot.evicted = true
	slot.evictReason = reason
	if slot.buffer != nil {
		w.evictedDiscards++
		w.discardedWorkerModelMS += slot.buffer.WorkerModelMS
		clear(slot.buffer.PCMBytes)
		slot.buffer = nil
		return true
	}
	return false
}

// AttemptPromote checks the Fari 4 can_promote_buffer predicate across ALL 6
// invariants plus stop/evict flags atomically under the worker lock.
// On approval, the buffer is removed from worker RAM and returned for handoff.
// On ANY failure, any held RAM buffer is immediately wiped and discarded.
func (w *SpeculativeVoiceWorker) AttemptPromote(spec FinalClauseSpec) (*SilentRAMBuffer, PromotionDecision) {
	w.mu.Lock()
	defer w.mu.Unlock()

	slot, ok := w.slots[spec.TurnID]
	if !ok || slot.buffer == nil {
		stopped := spec.Stopped || (ok && slot.stopped)
		evicted := ok && slot.evicted
		dec := PromotionDecision{
			Promoted:  false,
			HadBuffer: false,
			Inputs: PromotionInput{
				Stopped: stopped,
				Evicted: evicted,
			},
		}
		if stopped {
			dec.RejectReasons = append(dec.RejectReasons, "stopped")
		}
		if evicted {
			dec.RejectReasons = append(dec.RejectReasons, "evicted")
		}
		if len(dec.RejectReasons) == 0 {
			dec.RejectReasons = append(dec.RejectReasons, "no_buffer")
		}
		return nil, dec
	}

	buf := slot.buffer
	in := PromotionInput{
		PhraseMatch:         buf.Phrase == strings.TrimSpace(spec.Phrase),
		PhonemeMatch:        buf.PlanHash == spec.PlanHash,
		ContextMatch:        buf.ContextDigest == spec.ContextDigest,
		VoiceBuildMatch:     buf.VoiceBuildHash == spec.VoiceBuildHash,
		PredictorStateMatch: buf.PredictorBaseHash == spec.PredictorBaseHash,
		RevisionMatch:       buf.Revision == spec.Revision,
		Stopped:             slot.stopped || spec.Stopped,
		Evicted:             slot.evicted,
	}

	if CanPromoteBuffer(in) {
		slot.buffer = nil
		w.promotedBuffers++
		return buf, PromotionDecision{
			Promoted:  true,
			HadBuffer: true,
			Inputs:    in,
		}
	}

	// Discard RAM buffer immediately on any invariant failure, stop, or eviction.
	discardedBytes := buf.PCMByteLen
	discardedModelMS := buf.WorkerModelMS
	clear(buf.PCMBytes)
	slot.buffer = nil
	w.discardedWorkerModelMS += discardedModelMS

	var reasons []string
	if !in.PhraseMatch {
		reasons = append(reasons, "phrase_mismatch")
	}
	if !in.PhonemeMatch {
		reasons = append(reasons, "phoneme_plan_mismatch")
	}
	if !in.ContextMatch {
		reasons = append(reasons, "context_digest_mismatch")
	}
	if !in.VoiceBuildMatch {
		reasons = append(reasons, "voice_build_mismatch")
	}
	if !in.PredictorStateMatch {
		reasons = append(reasons, "predictor_state_mismatch")
	}
	if !in.RevisionMatch {
		reasons = append(reasons, "revision_mismatch")
	}
	if in.Stopped {
		reasons = append(reasons, "turn_stopped")
		w.stoppedDiscards++
	} else if in.Evicted {
		reasons = append(reasons, "buffer_evicted")
		w.evictedDiscards++
	} else {
		w.mismatchDiscards++
	}

	return nil, PromotionDecision{
		Promoted:         false,
		HadBuffer:        true,
		Inputs:           in,
		RejectReasons:    reasons,
		DiscardedBytes:   discardedBytes,
		DiscardedModelMS: discardedModelMS,
	}
}

// ActiveBufferBytes returns the current RAM bytes held for turnID (0 if none).
func (w *SpeculativeVoiceWorker) ActiveBufferBytes(turnID string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if slot, ok := w.slots[turnID]; ok && slot.buffer != nil {
		return slot.buffer.PCMByteLen
	}
	return 0
}

// Telemetry returns a snapshot of the isolated worker's resource & overhead stats.
func (w *SpeculativeVoiceWorker) Telemetry() WorkerTelemetry {
	w.mu.Lock()
	defer w.mu.Unlock()
	active := 0
	for _, slot := range w.slots {
		if slot.buffer != nil {
			active++
		}
	}
	return WorkerTelemetry{
		TotalRequests:          w.totalRequests,
		AdmittedBuffers:        w.admittedBuffers,
		RejectedRequests:       w.rejectedRequests,
		PromotedBuffers:        w.promotedBuffers,
		MismatchDiscards:       w.mismatchDiscards,
		StoppedDiscards:        w.stoppedDiscards,
		EvictedDiscards:        w.evictedDiscards,
		ActiveBuffers:          active,
		PeakPCMBytesPerTurn:    w.peakPCMBytesPerTurn,
		TotalWorkerWallMS:      w.totalWorkerWallMS,
		TotalWorkerModelMS:     w.totalWorkerModelMS,
		DiscardedWorkerModelMS: w.discardedWorkerModelMS,
	}
}
