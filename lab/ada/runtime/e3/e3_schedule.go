package e3

import (
	"errors"
	"fmt"
	"math"
	"sync"
)

const (
	// PlannerUpdateBudgetMS is the proposed 11 ms per-planner-update target from
	// SWARM.md and base/channels/README.md. It is ALWAYS tracked separately from
	// actual audio render quantum deadlines.
	PlannerUpdateBudgetMS = 11.0

	// E3TurnCount is the canonical 30-turn replay corpus (10 per load regime).
	E3TurnCount = 30

	// E3MinP95LatenessReductionPct is the minimum required p95 scheduling lateness
	// reduction under load vs the legacy shared worker (>= 20%).
	E3MinP95LatenessReductionPct = 20.0

	// SafariDeviceCheckPendingLabel documents that real macOS/iOS Safari browser
	// device measurements have not yet been executed in this offline Go harness.
	SafariDeviceCheckPendingLabel = "pending: real Safari browser device verification (AudioWorklet and ScriptProcessor fallback on target macOS/iOS hardware)"
)

// SchedulerMode identifies an E3 browser scheduling arm.
type SchedulerMode string

const (
	// ModeLegacyWorker models the current shared browser worker with an unbounded
	// FIFO queue, non-preemptive planning bursts, and always-on eager renders.
	ModeLegacyWorker SchedulerMode = "legacy_worker"

	// ModeBoundedPriority models bounded per-lane queues (capture, cancel, audio,
	// plan, UI), strict capture/cancel/audio-deadline priority via Fari 4 policy,
	// cancellable planning yielding every quantum, and deferred low-value UI/eager
	// renders under load.
	ModeBoundedPriority SchedulerMode = "bounded_priority"

	// ModeFallbackCapped is the safe E3 fallback: existing worker structure with
	// capped work per step, bounded queue capacity, and eager speculative generation
	// turned off under load.
	ModeFallbackCapped SchedulerMode = "fallback_capped"
)

// LoadLevel represents browser host contention regime. Exported for E4.
type LoadLevel string

const (
	LoadIdle      LoadLevel = "idle"
	LoadAnimation LoadLevel = "animation"
	LoadCPULoad   LoadLevel = "cpu_load"
)

// UnderLoad reports whether browser contention requires disabling eager
// speculative generation.
func (l LoadLevel) UnderLoad() bool {
	return l == LoadAnimation || l == LoadCPULoad
}

// HighLoad reports whether browser contention requires deferring low-value UI work.
func (l LoadLevel) HighLoad() bool {
	return l == LoadAnimation || l == LoadCPULoad
}

// AudioBackendKind separates Safari AudioWorklet from ScriptProcessor fallback.
type AudioBackendKind string

const (
	BackendSafariAudioWorklet    AudioBackendKind = "safari_audioworklet"
	BackendSafariScriptProcessor AudioBackendKind = "safari_scriptprocessor"
)

// AudioBackendProfile describes an exact WebAudio render backend configuration.
type AudioBackendProfile struct {
	Name             string           `json:"name"`
	Kind             AudioBackendKind `json:"kind"`
	SampleRateHz     int              `json:"sample_rate_hz"`
	FramesPerQuantum int              `json:"frames_per_quantum"`
	RenderQuantumMS  float64          `json:"render_quantum_ms"`
	MainThreadAudio  bool             `json:"main_thread_audio"`
}

// RenderQuantumMS computes the exact real audio render quantum in milliseconds
// strictly from sampleRateHz and framesPerQuantum: (frames / sampleRate) * 1000.
func RenderQuantumMS(sampleRateHz, framesPerQuantum int) (float64, error) {
	if sampleRateHz <= 0 {
		return 0, fmt.Errorf("invalid sample rate %d Hz (must be > 0)", sampleRateHz)
	}
	if framesPerQuantum <= 0 {
		return 0, fmt.Errorf("invalid frames per quantum %d (must be > 0)", framesPerQuantum)
	}
	return (float64(framesPerQuantum) / float64(sampleRateHz)) * 1000.0, nil
}

// NewAudioBackendProfile constructs a validated AudioBackendProfile with exact
// computed RenderQuantumMS.
func NewAudioBackendProfile(name string, kind AudioBackendKind, sampleRateHz, framesPerQuantum int, mainThread bool) (AudioBackendProfile, error) {
	qms, err := RenderQuantumMS(sampleRateHz, framesPerQuantum)
	if err != nil {
		return AudioBackendProfile{}, err
	}
	return AudioBackendProfile{
		Name:             name,
		Kind:             kind,
		SampleRateHz:     sampleRateHz,
		FramesPerQuantum: framesPerQuantum,
		RenderQuantumMS:  qms,
		MainThreadAudio:  mainThread,
	}, nil
}

// SafariWorklet48kProfile returns AudioWorklet 128 frames @ 48 kHz (2.667 ms).
func SafariWorklet48kProfile() AudioBackendProfile {
	p, _ := NewAudioBackendProfile("safari_worklet_48k_128", BackendSafariAudioWorklet, 48000, 128, false)
	return p
}

// SafariWorklet44k1Profile returns AudioWorklet 128 frames @ 44.1 kHz (2.902 ms).
func SafariWorklet44k1Profile() AudioBackendProfile {
	p, _ := NewAudioBackendProfile("safari_worklet_44k1_128", BackendSafariAudioWorklet, 44100, 128, false)
	return p
}

// SafariScriptProcessor48kProfile returns ScriptProcessor 2048 frames @ 48 kHz (42.667 ms).
func SafariScriptProcessor48kProfile() AudioBackendProfile {
	p, _ := NewAudioBackendProfile("safari_scriptproc_48k_2048", BackendSafariScriptProcessor, 48000, 2048, true)
	return p
}

// SafariScriptProcessor44k1Profile returns ScriptProcessor 4096 frames @ 44.1 kHz (92.880 ms).
func SafariScriptProcessor44k1Profile() AudioBackendProfile {
	p, _ := NewAudioBackendProfile("safari_scriptproc_44k1_4096", BackendSafariScriptProcessor, 44100, 4096, true)
	return p
}

// CanonicalSafariProfiles returns all four standard Safari WebAudio profiles.
func CanonicalSafariProfiles() []AudioBackendProfile {
	return []AudioBackendProfile{
		SafariWorklet48kProfile(),
		SafariWorklet44k1Profile(),
		SafariScriptProcessor48kProfile(),
		SafariScriptProcessor44k1Profile(),
	}
}

// LaneCaps defines explicit per-lane queue bounds (following base/channels lessons:
// bound every queue explicitly so backlog and peak memory stay finite).
type LaneCaps struct {
	Capture     int `json:"capture"`
	Cancel      int `json:"cancel"`
	AudioRender int `json:"audio_render"`
	Plan        int `json:"plan"`
	UI          int `json:"ui"`
}

// DefaultLaneCaps returns bounded per-lane capacities sized to protect capture
// against zero drops while keeping planning/audio/UI memory tightly bounded.
func DefaultLaneCaps() LaneCaps {
	return LaneCaps{
		Capture:     16,
		Cancel:      8,
		AudioRender: 4,
		Plan:        4,
		UI:          4,
	}
}

// CapFor returns the configured capacity for lane.
func (c LaneCaps) CapFor(lane TaskLane) int {
	switch lane {
	case LaneCapture:
		return c.Capture
	case LaneCancel:
		return c.Cancel
	case LaneAudioRender:
		return c.AudioRender
	case LanePlan:
		return c.Plan
	case LaneUI:
		return c.UI
	default:
		return 0
	}
}

// TotalCap returns the aggregate bounded queue cap across all lanes.
func (c LaneCaps) TotalCap() int {
	return c.Capture + c.Cancel + c.AudioRender + c.Plan + c.UI
}

// WorkItem describes a single unit of work scheduled on the browser runtime.
type WorkItem struct {
	ID            string   `json:"id"`
	TurnID        string   `json:"turn_id"`
	Revision      int      `json:"revision"`
	Lane          TaskLane `json:"lane"`
	IsEagerRender bool     `json:"is_eager_render,omitempty"`
	Cancellable   bool     `json:"cancellable,omitempty"`
	ArrivalMS     float64  `json:"arrival_ms"`
	DeadlineMS    float64  `json:"deadline_ms"`
	WorkMS        float64  `json:"work_ms"`
	RemainingMS   float64  `json:"remaining_ms"`
	LastSliceMS   float64  `json:"last_slice_ms,omitempty"`
	FirstStartMS  float64  `json:"first_start_ms"`
	Started       bool     `json:"started"`
	PayloadBytes  int64    `json:"payload_bytes"`
}

// SchedulerSnapshot provides a point-in-time view of queue bounds, depths,
// deadline accounting, memory footprint, and eager-generation admission for E4.
type SchedulerSnapshot struct {
	Mode                      SchedulerMode    `json:"mode"`
	Backend                   AudioBackendKind `json:"backend"`
	Load                      LoadLevel        `json:"load"`
	RenderQuantumMS           float64          `json:"render_quantum_ms"`
	PlannerBudgetMS           float64          `json:"planner_budget_ms"`
	EagerAllowed              bool             `json:"eager_allowed"`
	QueueDepths               map[TaskLane]int `json:"queue_depths"`
	PeakQueueDepths           map[TaskLane]int `json:"peak_queue_depths"`
	QueueCaps                 LaneCaps         `json:"queue_caps"`
	DroppedCaptureFrames      int              `json:"dropped_capture_frames"`
	AudioGaps                 int              `json:"audio_gaps"`
	ActualAudioDeadlineMisses int              `json:"actual_audio_deadline_misses"`
	PlannerBudgetMisses11MS   int              `json:"planner_budget_misses_11ms"`
	DeferredLowValueTasks     int              `json:"deferred_low_value_tasks"`
	RejectedEagerTasks        int              `json:"rejected_eager_tasks"`
	CancelledPlanTasks        int              `json:"cancelled_plan_tasks"`
	CurrentMemoryBytes        int64            `json:"current_memory_bytes"`
	PeakMemoryBytes           int64            `json:"peak_memory_bytes"`
}

// BrowserScheduler is the clean E3 scheduling interface exported for E4.
type BrowserScheduler interface {
	Mode() SchedulerMode
	Backend() AudioBackendProfile
	SetLoad(level LoadLevel)
	Load() LoadLevel
	EagerAllowed() bool
	Submit(item WorkItem) (admitted bool, reason string)
	CancelTurn(turnID string, nowMS float64) int
	Step(nowMS float64, sliceBudgetMS float64) (executed *WorkItem, latenessMS float64, completed bool)
	Snapshot() SchedulerSnapshot
	Reset()
}

type browserScheduler struct {
	mu      sync.Mutex
	mode    SchedulerMode
	backend AudioBackendProfile
	caps    LaneCaps
	load    LoadLevel

	// ModeBoundedPriority uses separate per-lane bounded queues.
	lanes map[TaskLane][]*WorkItem

	// ModeLegacyWorker and ModeFallbackCapped use a shared FIFO queue (plus active item).
	fifo   []*WorkItem
	active *WorkItem

	peakDepths map[TaskLane]int
	currentMem int64
	peakMem    int64

	droppedCapture            int
	audioGaps                 int
	actualAudioDeadlineMisses int
	plannerBudgetMisses11MS   int
	deferredLowValue          int
	rejectedEager             int
	cancelledPlans            int
}

// NewBrowserScheduler creates a thread-safe BrowserScheduler for mode and backend.
func NewBrowserScheduler(mode SchedulerMode, backend AudioBackendProfile, caps LaneCaps) BrowserScheduler {
	switch mode {
	case ModeLegacyWorker, ModeBoundedPriority, ModeFallbackCapped:
	default:
		mode = ModeFallbackCapped
	}
	if backend.SampleRateHz <= 0 || backend.FramesPerQuantum <= 0 {
		backend = SafariWorklet48kProfile()
	} else if backend.RenderQuantumMS <= 0 {
		if q, err := RenderQuantumMS(backend.SampleRateHz, backend.FramesPerQuantum); err == nil {
			backend.RenderQuantumMS = q
		}
	}
	if caps.Capture <= 0 {
		caps = DefaultLaneCaps()
	}
	s := &browserScheduler{
		mode:    mode,
		backend: backend,
		caps:    caps,
		load:    LoadIdle,
	}
	s.resetLocked()
	return s
}

// FallbackCappedScheduler returns the explicit safe E3 fallback scheduler:
// existing single-worker structure with capped work per tick, bounded queues,
// and eager speculative generation disabled under load. Exported for E4.
func FallbackCappedScheduler(backend AudioBackendProfile) BrowserScheduler {
	return NewBrowserScheduler(ModeFallbackCapped, backend, DefaultLaneCaps())
}

func (s *browserScheduler) resetLocked() {
	s.lanes = map[TaskLane][]*WorkItem{
		LaneCapture:     nil,
		LaneCancel:      nil,
		LaneAudioRender: nil,
		LanePlan:        nil,
		LaneUI:          nil,
	}
	s.fifo = nil
	s.active = nil
	s.peakDepths = map[TaskLane]int{
		LaneCapture:     0,
		LaneCancel:      0,
		LaneAudioRender: 0,
		LanePlan:        0,
		LaneUI:          0,
	}
	s.currentMem = 0
	s.peakMem = 0
	s.droppedCapture = 0
	s.audioGaps = 0
	s.actualAudioDeadlineMisses = 0
	s.plannerBudgetMisses11MS = 0
	s.deferredLowValue = 0
	s.rejectedEager = 0
	s.cancelledPlans = 0
}

func (s *browserScheduler) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.resetLocked()
}

func (s *browserScheduler) Mode() SchedulerMode {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mode
}

func (s *browserScheduler) Backend() AudioBackendProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.backend
}

func (s *browserScheduler) SetLoad(level LoadLevel) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch level {
	case LoadIdle, LoadAnimation, LoadCPULoad:
		s.load = level
	default:
		s.load = LoadCPULoad
	}
}

func (s *browserScheduler) Load() LoadLevel {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load
}

// EagerAllowed reports whether eager speculative generation/rendering is
// currently permitted by the scheduler under the active load level and queue
// bounds. Exported for E4's adaptive speculation controller.
func (s *browserScheduler) EagerAllowed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eagerAllowedLocked()
}

func (s *browserScheduler) eagerAllowedLocked() bool {
	switch s.mode {
	case ModeLegacyWorker:
		// Legacy worker lacks load-aware gating on eager generation.
		return true
	case ModeBoundedPriority:
		planDepth := len(s.lanes[LanePlan])
		audioDepth := len(s.lanes[LaneAudioRender])
		return AdmitQueueItem(planDepth, s.caps.Plan, false, s.load.UnderLoad(), true) &&
			AdmitQueueItem(audioDepth, s.caps.AudioRender, false, s.load.UnderLoad(), true)
	case ModeFallbackCapped:
		planCount := s.fifoLaneCountLocked(LanePlan)
		return AdmitQueueItem(planCount, s.caps.Plan, false, s.load.UnderLoad(), true)
	default:
		return false
	}
}

func (s *browserScheduler) fifoLaneCountLocked(lane TaskLane) int {
	n := 0
	for _, it := range s.fifo {
		if it.Lane == lane {
			n++
		}
	}
	return n
}

func (s *browserScheduler) addMemLocked(bytes int64) {
	if bytes <= 0 {
		return
	}
	s.currentMem += bytes
	if s.currentMem > s.peakMem {
		s.peakMem = s.currentMem
	}
}

func (s *browserScheduler) releaseMemLocked(bytes int64) {
	if bytes <= 0 {
		return
	}
	s.currentMem -= bytes
	if s.currentMem < 0 {
		s.currentMem = 0
	}
}

func (s *browserScheduler) updatePeakLaneLocked(lane TaskLane, depth int) {
	if depth > s.peakDepths[lane] {
		s.peakDepths[lane] = depth
	}
}

func (s *browserScheduler) Submit(item WorkItem) (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if item.RemainingMS <= 0 {
		item.RemainingMS = item.WorkMS
	}
	cp := item

	switch s.mode {
	case ModeLegacyWorker:
		// Control arm: unbounded shared FIFO worker, no load-aware eager gating.
		s.fifo = append(s.fifo, &cp)
		s.addMemLocked(cp.PayloadBytes)
		s.updatePeakLaneLocked(cp.Lane, s.fifoLaneCountLocked(cp.Lane))
		return true, "admitted_legacy_unbounded"

	case ModeBoundedPriority:
		capVal := s.caps.CapFor(cp.Lane)
		curDepth := len(s.lanes[cp.Lane])
		admitted := AdmitQueueItem(curDepth, capVal, cp.Lane == LaneCapture, s.load.UnderLoad(), cp.IsEagerRender)
		if !admitted {
			if cp.Lane == LaneCapture {
				s.droppedCapture++
				return false, "capture_queue_overflow"
			}
			if cp.IsEagerRender && s.load.UnderLoad() {
				s.rejectedEager++
				return false, "eager_disabled_under_load"
			}
			if cp.Lane == LaneUI {
				s.deferredLowValue++
				return false, "ui_queue_bounded"
			}
			return false, "lane_queue_bounded"
		}
		// Under high load, low-value UI updates are deferred/dropped at bounded UI gate
		// rather than accumulating stale frames while audio/capture stay prioritized.
		if cp.Lane == LaneUI && s.load.HighLoad() && curDepth >= 1 {
			s.deferredLowValue++
			return false, "ui_deferred_under_high_load"
		}
		s.lanes[cp.Lane] = append(s.lanes[cp.Lane], &cp)
		s.addMemLocked(cp.PayloadBytes)
		s.updatePeakLaneLocked(cp.Lane, len(s.lanes[cp.Lane]))
		return true, "admitted_bounded_priority"

	case ModeFallbackCapped:
		capVal := s.caps.CapFor(cp.Lane)
		curDepth := s.fifoLaneCountLocked(cp.Lane)
		admitted := AdmitQueueItem(curDepth, capVal, cp.Lane == LaneCapture, s.load.UnderLoad(), cp.IsEagerRender)
		if !admitted {
			if cp.Lane == LaneCapture {
				s.droppedCapture++
				return false, "capture_queue_overflow"
			}
			if cp.IsEagerRender && s.load.UnderLoad() {
				s.rejectedEager++
				return false, "eager_disabled_under_load"
			}
			if cp.Lane == LaneUI {
				s.deferredLowValue++
				return false, "ui_queue_capped"
			}
			return false, "fallback_queue_capped"
		}
		// Safe fallback caps low-value UI backlog under load to 1 pending frame.
		if cp.Lane == LaneUI && s.load.HighLoad() && curDepth >= 1 {
			s.deferredLowValue++
			return false, "ui_capped_under_load"
		}
		s.fifo = append(s.fifo, &cp)
		s.addMemLocked(cp.PayloadBytes)
		s.updatePeakLaneLocked(cp.Lane, s.fifoLaneCountLocked(cp.Lane))
		return true, "admitted_fallback_capped"
	}
	return false, "unknown_mode"
}

func (s *browserScheduler) CancelTurn(turnID string, nowMS float64) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = nowMS
	cancelled := 0

	switch s.mode {
	case ModeBoundedPriority:
		var kept []*WorkItem
		for _, it := range s.lanes[LanePlan] {
			if it.TurnID == turnID && (it.Cancellable || it.IsEagerRender) {
				s.releaseMemLocked(it.PayloadBytes)
				cancelled++
				continue
			}
			kept = append(kept, it)
		}
		s.lanes[LanePlan] = kept

	case ModeFallbackCapped:
		if s.active != nil && s.active.TurnID == turnID && s.active.Lane == LanePlan && (s.active.Cancellable || s.active.IsEagerRender) {
			s.releaseMemLocked(s.active.PayloadBytes)
			s.active = nil
			cancelled++
		}
		var kept []*WorkItem
		for _, it := range s.fifo {
			if it.TurnID == turnID && (it.Lane == LanePlan || it.IsEagerRender) && (it.Cancellable || it.IsEagerRender) {
				s.releaseMemLocked(it.PayloadBytes)
				cancelled++
				continue
			}
			kept = append(kept, it)
		}
		s.fifo = kept

	case ModeLegacyWorker:
		// Legacy worker cannot preempt an in-flight monolithic planner task; it only
		// removes unstarted queued eager renders after cancel runs.
		var kept []*WorkItem
		for _, it := range s.fifo {
			if it.TurnID == turnID && it.IsEagerRender {
				s.releaseMemLocked(it.PayloadBytes)
				cancelled++
				continue
			}
			kept = append(kept, it)
		}
		s.fifo = kept
	}

	s.cancelledPlans += cancelled
	return cancelled
}

// maxPlanSliceMS returns the quantum-safe cancellable planning slice cap for backend.
func (s *browserScheduler) maxPlanSliceMS() float64 {
	if s.backend.Kind == BackendSafariAudioWorklet {
		return math.Min(0.65, s.backend.RenderQuantumMS*0.25)
	}
	return math.Min(4.0, s.backend.RenderQuantumMS*0.12)
}

func (s *browserScheduler) maxFallbackSliceMS() float64 {
	if s.backend.Kind == BackendSafariAudioWorklet {
		return math.Min(0.95, s.backend.RenderQuantumMS*0.36)
	}
	return math.Min(6.0, s.backend.RenderQuantumMS*0.16)
}

func (s *browserScheduler) Step(nowMS float64, sliceBudgetMS float64) (*WorkItem, float64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if sliceBudgetMS <= 0 {
		return nil, 0, false
	}

	switch s.mode {
	case ModeBoundedPriority:
		lane := SelectNextTask(
			len(s.lanes[LaneCapture]) > 0,
			len(s.lanes[LaneCancel]) > 0,
			len(s.lanes[LaneAudioRender]) > 0,
			len(s.lanes[LanePlan]) > 0,
			len(s.lanes[LaneUI]) > 0,
			s.load.HighLoad(),
		)
		if lane == LaneIdle {
			if len(s.lanes[LaneUI]) > 0 && s.load.HighLoad() {
				s.deferredLowValue++
			}
			return nil, 0, false
		}
		it := s.lanes[lane][0]
		if !it.Started {
			it.Started = true
			it.FirstStartMS = nowMS
		}
		lateness := math.Max(0, it.FirstStartMS-it.ArrivalMS)

		// Capture, cancel, and audio render execute atomically; cancellable plan
		// tasks yield at quantum-safe slices so next quantum's capture/audio never stalls.
		runSlice := it.RemainingMS
		if lane == LanePlan && it.Cancellable {
			capSlice := math.Min(sliceBudgetMS, s.maxPlanSliceMS())
			if runSlice > capSlice {
				runSlice = capSlice
			}
		} else if lane == LaneUI {
			capSlice := math.Min(sliceBudgetMS, s.maxPlanSliceMS())
			if runSlice > capSlice {
				runSlice = capSlice
			}
		}

		it.LastSliceMS = runSlice
		it.RemainingMS -= runSlice
		finishMS := nowMS + runSlice
		if it.RemainingMS <= 1e-9 {
			it.RemainingMS = 0
			s.lanes[lane] = s.lanes[lane][1:]
			s.releaseMemLocked(it.PayloadBytes)
			s.recordCompletionMetricsLocked(it, finishMS)
			out := *it
			return &out, lateness, true
		}
		out := *it
		return &out, lateness, false

	case ModeLegacyWorker:
		// Legacy shared FIFO worker runs non-preemptively to completion once started.
		if s.active == nil {
			if len(s.fifo) == 0 {
				return nil, 0, false
			}
			s.active = s.fifo[0]
			s.fifo = s.fifo[1:]
		}
		it := s.active
		if !it.Started {
			it.Started = true
			it.FirstStartMS = nowMS
		}
		lateness := math.Max(0, it.FirstStartMS-it.ArrivalMS)
		runSlice := it.RemainingMS
		it.LastSliceMS = runSlice
		it.RemainingMS = 0
		finishMS := nowMS + runSlice
		s.active = nil
		s.releaseMemLocked(it.PayloadBytes)
		s.recordCompletionMetricsLocked(it, finishMS)
		out := *it
		return &out, lateness, true

	case ModeFallbackCapped:
		// Safe fallback: existing FIFO worker, EXCEPT planner/UI slices are capped
		// and re-queued behind pending capture/audio when a slice yields.
		if s.active == nil {
			if len(s.fifo) == 0 {
				return nil, 0, false
			}
			s.active = s.fifo[0]
			s.fifo = s.fifo[1:]
		}
		it := s.active
		if !it.Started {
			it.Started = true
			it.FirstStartMS = nowMS
		}
		lateness := math.Max(0, it.FirstStartMS-it.ArrivalMS)

		runSlice := it.RemainingMS
		if it.Lane == LanePlan || it.Lane == LaneUI {
			capSlice := math.Min(sliceBudgetMS, s.maxFallbackSliceMS())
			if runSlice > capSlice {
				runSlice = capSlice
			}
		}
		it.LastSliceMS = runSlice
		it.RemainingMS -= runSlice
		finishMS := nowMS + runSlice
		if it.RemainingMS <= 1e-9 {
			it.RemainingMS = 0
			s.active = nil
			s.releaseMemLocked(it.PayloadBytes)
			s.recordCompletionMetricsLocked(it, finishMS)
			out := *it
			return &out, lateness, true
		}
		// Yield back to FIFO tail so waiting capture/audio gets serviced next.
		s.fifo = append(s.fifo, it)
		s.active = nil
		out := *it
		return &out, lateness, false
	}

	return nil, 0, false
}

func (s *browserScheduler) recordCompletionMetricsLocked(it *WorkItem, finishMS float64) {
	switch it.Lane {
	case LaneCapture:
		// Capture ring buffer overwrites if a capture frame finishes > 2 quanta late.
		if finishMS > it.ArrivalMS+2.0*s.backend.RenderQuantumMS {
			s.droppedCapture++
		}
	case LaneAudioRender:
		// Actual audio render deadline is strictly arrival + RenderQuantumMS.
		if finishMS > it.DeadlineMS+1e-6 {
			s.actualAudioDeadlineMisses++
			s.audioGaps++
		}
	case LanePlan:
		// 11 ms per-planner-update budget is tracked STRICTLY SEPARATELY from audio deadlines.
		if !it.IsEagerRender && finishMS > it.ArrivalMS+PlannerUpdateBudgetMS+1e-6 {
			s.plannerBudgetMisses11MS++
		}
	}
}

func (s *browserScheduler) Snapshot() SchedulerSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	depths := make(map[TaskLane]int, 5)
	peaks := make(map[TaskLane]int, 5)
	for _, ln := range []TaskLane{LaneCapture, LaneCancel, LaneAudioRender, LanePlan, LaneUI} {
		if s.mode == ModeBoundedPriority {
			depths[ln] = len(s.lanes[ln])
		} else {
			depths[ln] = s.fifoLaneCountLocked(ln)
		}
		peaks[ln] = s.peakDepths[ln]
	}

	return SchedulerSnapshot{
		Mode:                      s.mode,
		Backend:                   s.backend.Kind,
		Load:                      s.load,
		RenderQuantumMS:           s.backend.RenderQuantumMS,
		PlannerBudgetMS:           PlannerUpdateBudgetMS,
		EagerAllowed:              s.eagerAllowedLocked(),
		QueueDepths:               depths,
		PeakQueueDepths:           peaks,
		QueueCaps:                 s.caps,
		DroppedCaptureFrames:      s.droppedCapture,
		AudioGaps:                 s.audioGaps,
		ActualAudioDeadlineMisses: s.actualAudioDeadlineMisses,
		PlannerBudgetMisses11MS:   s.plannerBudgetMisses11MS,
		DeferredLowValueTasks:     s.deferredLowValue,
		RejectedEagerTasks:        s.rejectedEager,
		CancelledPlanTasks:        s.cancelledPlans,
		CurrentMemoryBytes:        s.currentMem,
		PeakMemoryBytes:           s.peakMem,
	}
}

// ValidateBackendProfile checks that a profile has positive sample rate, frames,
// and consistent RenderQuantumMS.
func ValidateBackendProfile(p AudioBackendProfile) error {
	want, err := RenderQuantumMS(p.SampleRateHz, p.FramesPerQuantum)
	if err != nil {
		return err
	}
	if math.Abs(p.RenderQuantumMS-want) > 1e-6 {
		return errors.New("render_quantum_ms does not match frames_per_quantum / sample_rate_hz * 1000")
	}
	return nil
}
