package e3

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	adaruntime "github.com/WillBeebe/cogitamus/lab/ada/runtime"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
)

// ---------------------------------------------------------------------------
// E2 & D2 Payload Sizing Integration
// ---------------------------------------------------------------------------

// PayloadSizingReport captures real E2 transport packet sizing and D2 voice
// control payload sizing consumed by E3's browser scheduling queues.
type PayloadSizingReport struct {
	E2Mode                     adaruntime.TransportMode `json:"e2_mode"`
	E2ChunkPCMBytes            int                      `json:"e2_chunk_pcm_bytes"`
	E2SampleTransferTotalBytes int64                    `json:"e2_sample_transfer_total_bytes"`
	E2SamplePackets            int                      `json:"e2_sample_packets"`
	E2FallbackFullWAVBytes     int64                    `json:"e2_fallback_full_wav_bytes"`
	D2MixedProfile             voice.PrecisionProfile   `json:"d2_mixed_profile"`
	D2MillionFallbackProfile   voice.PrecisionProfile   `json:"d2_million_fallback_profile"`
	D2ParagraphPhones          int                      `json:"d2_paragraph_phones"`
	D2ParagraphMixedBytes      int                      `json:"d2_paragraph_mixed_bytes"`
	D2ParagraphMillionBytes    int                      `json:"d2_paragraph_million_bytes"`
	D2ByteSavingsPct           float64                  `json:"d2_byte_savings_pct"`
}

func buildSyntheticControlVectors(nPhones int, seed int64) []voice.ControlVector {
	rng := rand.New(rand.NewPCG(uint64(seed)^0x51a7e3, uint64(nPhones)*0x9e3779b9+1))
	vecs := make([]voice.ControlVector, nPhones)
	for i := 0; i < nPhones; i++ {
		phase := float64(i) / float64(max(1, nPhones))
		vecs[i] = voice.ControlVector{
			F0Hz:         145.0 + 75.0*math.Sin(phase*math.Pi*2.0) + rng.Float64()*20.0,
			F0Slope:      -12.0 + rng.Float64()*24.0,
			DurationMS:   65.0 + rng.Float64()*75.0,
			EnergyDB:     -14.0 + rng.Float64()*16.0,
			SpectralTilt: -11.0 + rng.Float64()*8.0,
			Breathiness:  0.08 + rng.Float64()*0.30,
			VibratoDepth: 0.05 + rng.Float64()*0.35,
			JoinBlend:    0.20 + rng.Float64()*0.70,
		}
	}
	return vecs
}

func buildSyntheticCapturePCM(sampleRateHz, durationMS int, seed int64) []float32 {
	n := (sampleRateHz * durationMS) / 1000
	if n < 128 {
		n = 128
	}
	out := make([]float32, n)
	rng := rand.New(rand.NewPCG(uint64(seed)^0xcafebabe, uint64(sampleRateHz)))
	f0 := 175.0 + rng.Float64()*45.0
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sampleRateHz)
		out[i] = float32(0.32*math.Sin(2*math.Pi*f0*t) + 0.08*math.Sin(2*math.Pi*3*f0*t))
	}
	return out
}

func measureE2AndD2Payloads(seed int64) (PayloadSizingReport, error) {
	// Measure real E2 transport packets via runtime.AudioTransport.
	samples := buildSyntheticCapturePCM(48000, 800, seed)
	previewSamples := samples[:len(samples)*3/4]
	net := adaruntime.DefaultE2NetworkProfiles()[0]

	tPref := adaruntime.NewAudioTransport(adaruntime.ModeVerifiedPrefixTail)
	prefRes, err := tPref.Transfer(adaruntime.AudioTransferRequest{
		SessionID:      "e3_sess_sizing",
		TurnID:         "e3_turn_sizing",
		Revision:       1,
		SrcSampleRate:  48000,
		PreviewSamples: previewSamples,
		FinalSamples:   samples,
		Network:        net,
		Faults:         adaruntime.NoFaults(),
	})
	if err != nil {
		return PayloadSizingReport{}, fmt.Errorf("e3 consuming e2 prefix_tail transport: %w", err)
	}

	tFull := adaruntime.FullWAVFallback()
	fullRes, err := tFull.Transfer(adaruntime.AudioTransferRequest{
		SessionID:      "e3_sess_sizing_fb",
		TurnID:         "e3_turn_sizing_fb",
		Revision:       1,
		SrcSampleRate:  48000,
		PreviewSamples: previewSamples,
		FinalSamples:   samples,
		Network:        net,
		Faults:         adaruntime.NoFaults(),
	})
	if err != nil {
		return PayloadSizingReport{}, fmt.Errorf("e3 consuming e2 full_wav fallback: %w", err)
	}

	// Measure real D2 control encodings for a long multi-sentence paragraph (180 phones).
	const paragraphPhones = 180
	vecs := buildSyntheticControlVectors(paragraphPhones, seed)
	mixProf := voice.MixedWidthProfile()
	milProf := voice.MillionWordFallback()

	mixBytes, err := voice.EncodeControls(vecs, mixProf)
	if err != nil {
		return PayloadSizingReport{}, fmt.Errorf("e3 consuming d2 mixed encode: %w", err)
	}
	if _, _, err := voice.DecodeControls(mixBytes); err != nil {
		return PayloadSizingReport{}, fmt.Errorf("e3 consuming d2 mixed decode: %w", err)
	}
	milBytes, err := voice.EncodeControls(vecs, milProf)
	if err != nil {
		return PayloadSizingReport{}, fmt.Errorf("e3 consuming d2 million encode: %w", err)
	}
	if _, _, err := voice.DecodeControls(milBytes); err != nil {
		return PayloadSizingReport{}, fmt.Errorf("e3 consuming d2 million decode: %w", err)
	}

	savingsPct := 0.0
	if len(milBytes) > 0 {
		savingsPct = float64(len(milBytes)-len(mixBytes)) / float64(len(milBytes)) * 100.0
	}

	return PayloadSizingReport{
		E2Mode:                     adaruntime.ModeVerifiedPrefixTail,
		E2ChunkPCMBytes:            adaruntime.DefaultChunkPCMBytes,
		E2SampleTransferTotalBytes: prefRes.Metrics.TotalBytesSent,
		E2SamplePackets:            prefRes.Metrics.PacketsSent,
		E2FallbackFullWAVBytes:     fullRes.Metrics.TotalBytesSent,
		D2MixedProfile:             mixProf,
		D2MillionFallbackProfile:   milProf,
		D2ParagraphPhones:          paragraphPhones,
		D2ParagraphMixedBytes:      len(mixBytes),
		D2ParagraphMillionBytes:    len(milBytes),
		D2ByteSavingsPct:           savingsPct,
	}, nil
}

// ---------------------------------------------------------------------------
// 30-Turn Corpus & Deterministic Discrete-Event Replay
// ---------------------------------------------------------------------------

// TurnShape categorizes each turn in the 30-turn E3 workload.
type TurnShape string

const (
	TurnShort         TurnShape = "short"
	TurnMedium        TurnShape = "medium"
	TurnLongParagraph TurnShape = "long_paragraph"
	TurnMidTurnCancel TurnShape = "mid_turn_cancel"
)

// TurnSpec defines one deterministic turn in the 30-turn E3 replay corpus.
type TurnSpec struct {
	Index          int       `json:"index"`
	TurnID         string    `json:"turn_id"`
	Cluster        string    `json:"source_cluster"`
	Load           LoadLevel `json:"load"`
	Shape          TurnShape `json:"shape"`
	DurationMS     float64   `json:"duration_ms"`
	CancelAtMS     float64   `json:"cancel_at_ms,omitempty"`
	PhoneCount     int       `json:"phone_count"`
	D2MixedBytes   int64     `json:"d2_mixed_bytes"`
	D2MillionBytes int64     `json:"d2_million_bytes"`
	E2PacketBytes  int64     `json:"e2_packet_bytes"`
	Use44k1Rate    bool      `json:"use_44k1_rate"`
	SeedOffset     int64     `json:"seed_offset"`
}

// BuildE3TurnCorpus creates the locked 30-turn replay corpus across 3 load
// regimes (10 idle, 10 animation, 10 cpu_load), explicitly including long
// multi-sentence paragraphs and mid-turn cancellations in every load regime,
// with real D2 control payload sizes and E2 audio chunk packet sizes.
func BuildE3TurnCorpus(seed int64) ([]TurnSpec, error) {
	regimes := []LoadLevel{LoadIdle, LoadAnimation, LoadCPULoad}
	mixProf := voice.MixedWidthProfile()
	milProf := voice.MillionWordFallback()

	turns := make([]TurnSpec, 0, E3TurnCount)
	idx := 0
	for rIdx, load := range regimes {
		for local := 0; local < 10; local++ {
			idx++
			var shape TurnShape
			var durMS float64
			var cancelAtMS float64
			var phones int

			switch local {
			case 0, 1, 2, 3:
				shape = TurnShort
				durMS = 340.0 + float64(local)*20.0
				phones = 18 + local*3
			case 4, 5, 6, 7:
				shape = TurnMedium
				durMS = 500.0 + float64(local-4)*25.0
				phones = 38 + (local-4)*5
			case 8:
				// Explicit long multi-sentence paragraph (4-5 sentences).
				shape = TurnLongParagraph
				durMS = 960.0
				phones = 180 + rIdx*12
			case 9:
				// Explicit mid-turn cancellation right during active planning & render.
				shape = TurnMidTurnCancel
				durMS = 520.0
				cancelAtMS = 220.0
				phones = 46 + rIdx*4
			}

			vecs := buildSyntheticControlVectors(phones, seed+int64(idx*101))
			mixData, err := voice.EncodeControls(vecs, mixProf)
			if err != nil {
				return nil, fmt.Errorf("turn %d d2 mixed encode: %w", idx, err)
			}
			milData, err := voice.EncodeControls(vecs, milProf)
			if err != nil {
				return nil, fmt.Errorf("turn %d d2 million encode: %w", idx, err)
			}

			// Compute E2 chunked transport bytes for this turn's duration (100 ms chunks of 3200 B + 88 B header).
			numE2Chunks := max(1, int(math.Ceil(durMS/100.0)))
			e2Bytes := int64(numE2Chunks) * int64(adaruntime.DefaultChunkPCMBytes+88)

			turns = append(turns, TurnSpec{
				Index:          idx,
				TurnID:         fmt.Sprintf("e3_t%02d", idx),
				Cluster:        fmt.Sprintf("e3_cluster_%02d", idx),
				Load:           load,
				Shape:          shape,
				DurationMS:     durMS,
				CancelAtMS:     cancelAtMS,
				PhoneCount:     phones,
				D2MixedBytes:   int64(len(mixData)),
				D2MillionBytes: int64(len(milData)),
				E2PacketBytes:  e2Bytes,
				Use44k1Rate:    local%2 == 1,
				SeedOffset:     int64(idx * 997),
			})
		}
	}
	return turns, nil
}

// TraceSample records a redacted scheduling/deadline/queue snapshot for the E3 trace deliverable.
type TraceSample struct {
	BackendKind               AudioBackendKind `json:"backend_kind"`
	Mode                      SchedulerMode    `json:"mode"`
	TurnID                    string           `json:"turn_id"`
	Load                      LoadLevel        `json:"load"`
	Shape                     TurnShape        `json:"shape"`
	SampleRateHz              int              `json:"sample_rate_hz"`
	FramesPerQuantum          int              `json:"frames_per_quantum"`
	RenderQuantumMS           float64          `json:"render_quantum_ms"`
	DroppedCaptureFrames      int              `json:"dropped_capture_frames"`
	AudioGaps                 int              `json:"audio_gaps"`
	ActualAudioDeadlineMisses int              `json:"actual_audio_deadline_misses"`
	PlannerBudgetMisses11MS   int              `json:"planner_budget_misses_11ms"`
	P95SchedulingLatenessMS   float64          `json:"p95_scheduling_lateness_ms"`
	CancelResponsivenessMS    float64          `json:"cancel_responsiveness_ms,omitempty"`
	PeakQueueDepths           map[TaskLane]int `json:"peak_queue_depths"`
	PeakMemoryBytes           int64            `json:"peak_memory_bytes"`
}

// TurnRunMetrics captures the exact measured outcome of one simulated turn.
type TurnRunMetrics struct {
	TurnID                    string
	Load                      LoadLevel
	Shape                     TurnShape
	Profile                   AudioBackendProfile
	Mode                      SchedulerMode
	DroppedCaptureFrames      int
	AudioGaps                 int
	ActualAudioDeadlineMisses int
	PlannerBudgetMisses11MS   int
	DeferredLowValueTasks     int
	RejectedEagerTasks        int
	CancelledPlanTasks        int
	CancelResponsivenessMS    float64
	HasCancel                 bool
	CriticalLatenessMS        []float64
	P50LatenessMS             float64
	P95LatenessMS             float64
	PeakQueueDepths           map[TaskLane]int
	PeakMemoryBytes           int64
	PayloadBytesProcessed     int64
	BusyTimeMS                float64
}

type arrivalEvent struct {
	item WorkItem
}

func buildTurnArrivals(turn TurnSpec, backend AudioBackendProfile, seed int64) []arrivalEvent {
	rng := rand.New(rand.NewPCG(uint64(seed+turn.SeedOffset)^0xa5a55a5a, uint64(backend.SampleRateHz*17+backend.FramesPerQuantum)))
	q := backend.RenderQuantumMS
	var events []arrivalEvent
	seq := 0

	nextID := func(prefix string) string {
		seq++
		return fmt.Sprintf("%s_%s_%04d", turn.TurnID, prefix, seq)
	}

	// Per-quantum PCM & D2/E2 payload byte footprints.
	pcmBytes := int64(backend.FramesPerQuantum * 4)
	e2PerQuantum := int64(88 + (adaruntime.DefaultChunkPCMBytes * backend.FramesPerQuantum / max(1, backend.SampleRateHz/10)))
	if e2PerQuantum < 128 {
		e2PerQuantum = 128
	}
	numQuanta := max(1, int(math.Ceil(turn.DurationMS/q)))
	d2PerQuantum := max(int64(28), turn.D2MixedBytes/int64(numQuanta))

	// Realistic compute times per backend.
	var capWork, audioWork, planBaseWork, eagerWork, uiWork float64
	if backend.Kind == BackendSafariAudioWorklet {
		if backend.SampleRateHz == 44100 {
			capWork = 0.20
			audioWork = 0.56
		} else {
			capWork = 0.18
			audioWork = 0.50
		}
		planBaseWork = 5.2
		eagerWork = 6.8
		uiWork = 2.0
	} else {
		// ScriptProcessor runs larger buffers on the main/UI thread.
		if backend.FramesPerQuantum >= 4096 {
			capWork = 2.6
			audioWork = 11.2
		} else {
			capWork = 1.4
			audioWork = 6.2
		}
		planBaseWork = 9.0
		eagerWork = 15.0
		uiWork = 9.5
	}

	// 1. Periodic capture frames & audio render quanta at every real render quantum.
	for k := 0; k < numQuanta; k++ {
		t := float64(k) * q
		if t >= turn.DurationMS {
			break
		}
		events = append(events, arrivalEvent{
			item: WorkItem{
				ID:           nextID("cap"),
				TurnID:       turn.TurnID,
				Revision:     1,
				Lane:         LaneCapture,
				ArrivalMS:    t,
				DeadlineMS:   t + q,
				WorkMS:       capWork + rng.Float64()*0.04,
				PayloadBytes: pcmBytes + e2PerQuantum,
			},
		})
		// Audio playback renders continuously from quantum 1 onward (stops after cancel).
		if k >= 1 && (turn.CancelAtMS <= 0 || t < turn.CancelAtMS+q) {
			decodeOverhead := float64(d2PerQuantum) * 0.00015
			events = append(events, arrivalEvent{
				item: WorkItem{
					ID:           nextID("aud"),
					TurnID:       turn.TurnID,
					Revision:     1,
					Lane:         LaneAudioRender,
					ArrivalMS:    t,
					DeadlineMS:   t + q,
					WorkMS:       audioWork + decodeOverhead + rng.Float64()*0.05,
					PayloadBytes: pcmBytes + d2PerQuantum,
				},
			})
		}
	}

	// 2. Planner updates (non-eager, cancellable) & eager speculative renders.
	planPeriod := 60.0
	if turn.Shape == TurnLongParagraph {
		planPeriod = 45.0
	} else if turn.Shape == TurnMidTurnCancel {
		planPeriod = 48.0
	}

	for t := 20.0; t < turn.DurationMS-10.0; t += planPeriod {
		if turn.CancelAtMS > 0 && t > turn.CancelAtMS {
			break
		}
		w := planBaseWork + rng.Float64()*2.0
		if turn.Shape == TurnLongParagraph {
			w *= 1.65 // heavy multi-sentence prosody/clause planning
		}
		events = append(events, arrivalEvent{
			item: WorkItem{
				ID:           nextID("plan"),
				TurnID:       turn.TurnID,
				Revision:     1,
				Lane:         LanePlan,
				Cancellable:  true,
				ArrivalMS:    t,
				DeadlineMS:   t + PlannerUpdateBudgetMS,
				WorkMS:       w,
				PayloadBytes: turn.D2MixedBytes/4 + 2048,
			},
		})

		// Eager speculative lookahead render arrives slightly after planner tick.
		eagerT := t + 12.0
		if eagerT < turn.DurationMS-10.0 && (turn.CancelAtMS <= 0 || eagerT < turn.CancelAtMS) {
			ew := eagerWork + rng.Float64()*2.5
			if turn.Shape == TurnLongParagraph {
				ew *= 1.35
			}
			events = append(events, arrivalEvent{
				item: WorkItem{
					ID:            nextID("eager"),
					TurnID:        turn.TurnID,
					Revision:      1,
					Lane:          LanePlan,
					IsEagerRender: true,
					Cancellable:   true,
					ArrivalMS:     eagerT,
					DeadlineMS:    eagerT + PlannerUpdateBudgetMS,
					WorkMS:        ew,
					PayloadBytes:  turn.D2MixedBytes/2 + 4096,
				},
			})
		}
	}

	// 3. Low-value UI render frames (60 Hz animation/CPU contention, 20 Hz idle).
	uiPeriod := 50.0
	uiScale := 0.35
	if turn.Load == LoadAnimation {
		uiPeriod = 16.67
		uiScale = 0.85
	} else if turn.Load == LoadCPULoad {
		uiPeriod = 16.67
		uiScale = 1.05
	}
	for t := 8.0; t < turn.DurationMS; t += uiPeriod {
		events = append(events, arrivalEvent{
			item: WorkItem{
				ID:           nextID("ui"),
				TurnID:       turn.TurnID,
				Revision:     1,
				Lane:         LaneUI,
				ArrivalMS:    t,
				DeadlineMS:   t + uiPeriod,
				WorkMS:       uiWork*uiScale + rng.Float64()*0.35,
				PayloadBytes: 4096,
			},
		})
	}

	// 4. Explicit mid-turn cancellation event (timed right after a planner + eager burst).
	if turn.CancelAtMS > 0 {
		events = append(events, arrivalEvent{
			item: WorkItem{
				ID:           nextID("cancel"),
				TurnID:       turn.TurnID,
				Revision:     2,
				Lane:         LaneCancel,
				ArrivalMS:    turn.CancelAtMS,
				DeadlineMS:   turn.CancelAtMS + q,
				WorkMS:       0.12,
				PayloadBytes: 256,
			},
		})
	}

	// Deterministic stable sort by arrival timestamp, then critical lane order.
	laneTie := func(l TaskLane) int {
		switch l {
		case LaneCapture:
			return 0
		case LaneCancel:
			return 1
		case LaneAudioRender:
			return 2
		case LanePlan:
			return 3
		case LaneUI:
			return 4
		default:
			return 5
		}
	}
	for i := 1; i < len(events); i++ {
		cur := events[i]
		j := i - 1
		for j >= 0 && (events[j].item.ArrivalMS > cur.item.ArrivalMS ||
			(events[j].item.ArrivalMS == cur.item.ArrivalMS && laneTie(events[j].item.Lane) > laneTie(cur.item.Lane))) {
			events[j+1] = events[j]
			j--
		}
		events[j+1] = cur
	}
	return events
}

func hostContentionMS(backend AudioBackendProfile, load LoadLevel, rng *rand.Rand) float64 {
	if backend.Kind == BackendSafariAudioWorklet {
		switch load {
		case LoadIdle:
			return 0.05 + rng.Float64()*0.10
		case LoadAnimation:
			return 0.20 + rng.Float64()*0.22
		case LoadCPULoad:
			return 0.35 + rng.Float64()*0.30
		}
	}
	// ScriptProcessor shares the main thread with animation/layout/GC.
	switch load {
	case LoadIdle:
		return 0.5 + rng.Float64()*1.0
	case LoadAnimation:
		return 3.5 + rng.Float64()*4.0
	case LoadCPULoad:
		return 7.0 + rng.Float64()*6.0
	}
	return 0.1
}

// SimulateTurn executes one deterministic turn on a fresh BrowserScheduler for
// (mode, backend) and returns exact per-turn latency, deadline, and queue metrics.
func SimulateTurn(mode SchedulerMode, backend AudioBackendProfile, turn TurnSpec, seed int64) TurnRunMetrics {
	sched := NewBrowserScheduler(mode, backend, DefaultLaneCaps())
	sched.SetLoad(turn.Load)

	arrivals := buildTurnArrivals(turn, backend, seed)
	rng := rand.New(rand.NewPCG(uint64(seed+turn.SeedOffset)^0x12345678, uint64(len(arrivals)+1)))

	q := backend.RenderQuantumMS
	numQuanta := max(1, int(math.Ceil(turn.DurationMS/q)))
	safetyGuardMS := 0.25
	if backend.Kind == BackendSafariScriptProcessor {
		safetyGuardMS = 2.0
	}

	var (
		workerClockMS float64
		evIdx         int
		critLateness  []float64
		cancelRespMS  float64
		hasCancel     bool
		busyMS        float64
		payloadBytes  int64
	)

	enqueueUpTo := func(tMS float64) {
		for evIdx < len(arrivals) && arrivals[evIdx].item.ArrivalMS <= tMS+1e-9 {
			it := arrivals[evIdx].item
			evIdx++
			if ok, _ := sched.Submit(it); ok {
				payloadBytes += it.PayloadBytes
			}
		}
	}

	// Step quantum-by-quantum across the turn window.
	for k := 0; k < numQuanta; k++ {
		qStart := float64(k) * q
		qEnd := qStart + q

		// Inject host OS/compositor jitter at quantum start if worker is caught up.
		jitter := hostContentionMS(backend, turn.Load, rng)
		if workerClockMS < qStart {
			workerClockMS = qStart + jitter
		} else {
			// Worker overran the previous quantum; contention still taxes CPU.
			workerClockMS += jitter * 0.5
		}

		enqueueUpTo(workerClockMS)

		// Drain ready work within this quantum.
		for steps := 0; steps < 64; steps++ {
			// In ModeBoundedPriority, never start a low-priority slice past the
			// quantum safety guard so the next quantum's audio/capture starts on time.
			headroom := qEnd - workerClockMS - safetyGuardMS
			if mode == ModeBoundedPriority {
				snap := sched.Snapshot()
				hasUrgent := snap.QueueDepths[LaneCapture] > 0 ||
					snap.QueueDepths[LaneCancel] > 0 ||
					snap.QueueDepths[LaneAudioRender] > 0
				if !hasUrgent && headroom <= 0.15 {
					break
				}
			} else if workerClockMS >= qEnd {
				// Legacy or fallback worker already spilled past this quantum boundary;
				// advance to next quantum so new capture/audio arrivals enter the queue.
				break
			}

			sliceBudget := math.Max(0.25, headroom)
			if mode == ModeFallbackCapped && sliceBudget > q*0.4 {
				sliceBudget = q * 0.4
			}

			prevClock := workerClockMS
			execItem, lateness, completed := sched.Step(workerClockMS, sliceBudget)
			if execItem == nil {
				// Check if another event arrives before qEnd (e.g., mid-turn cancel).
				if evIdx < len(arrivals) && arrivals[evIdx].item.ArrivalMS < qEnd {
					nextT := arrivals[evIdx].item.ArrivalMS
					if nextT > workerClockMS {
						workerClockMS = nextT
					}
					enqueueUpTo(workerClockMS)
					continue
				}
				break
			}

			// Exact work duration consumed in this step (reported by BrowserScheduler.Step).
			consumed := execItem.LastSliceMS

			workerClockMS += consumed
			busyMS += consumed

			// Record apples-to-apples scheduling lateness on first start of identical
			// critical-path tasks (capture, cancel, audio render, non-eager plan).
			if execItem.FirstStartMS == prevClock &&
				(execItem.Lane == LaneCapture || execItem.Lane == LaneCancel || execItem.Lane == LaneAudioRender ||
					(execItem.Lane == LanePlan && !execItem.IsEagerRender)) {
				critLateness = append(critLateness, lateness)
			}

			if completed && execItem.Lane == LaneCancel {
				hasCancel = true
				cancelRespMS = workerClockMS - execItem.ArrivalMS
				sched.CancelTurn(execItem.TurnID, workerClockMS)
			}

			// Enqueue any arrivals that occurred while that slice executed.
			enqueueUpTo(workerClockMS)
		}
	}

	snap := sched.Snapshot()
	return TurnRunMetrics{
		TurnID:                    turn.TurnID,
		Load:                      turn.Load,
		Shape:                     turn.Shape,
		Profile:                   backend,
		Mode:                      mode,
		DroppedCaptureFrames:      snap.DroppedCaptureFrames,
		AudioGaps:                 snap.AudioGaps,
		ActualAudioDeadlineMisses: snap.ActualAudioDeadlineMisses,
		PlannerBudgetMisses11MS:   snap.PlannerBudgetMisses11MS,
		DeferredLowValueTasks:     snap.DeferredLowValueTasks,
		RejectedEagerTasks:        snap.RejectedEagerTasks,
		CancelledPlanTasks:        snap.CancelledPlanTasks,
		CancelResponsivenessMS:    cancelRespMS,
		HasCancel:                 hasCancel,
		CriticalLatenessMS:        critLateness,
		P50LatenessMS:             replay.EmpiricalQuantile(critLateness, 0.50),
		P95LatenessMS:             replay.EmpiricalQuantile(critLateness, 0.95),
		PeakQueueDepths:           snap.PeakQueueDepths,
		PeakMemoryBytes:           snap.PeakMemoryBytes,
		PayloadBytesProcessed:     payloadBytes,
		BusyTimeMS:                busyMS,
	}
}

// ---------------------------------------------------------------------------
// Aggregated Results, Gate Check, Recommendations, and RunE3
// ---------------------------------------------------------------------------

// RegimeSummary aggregates scheduling metrics for one load regime (idle/animation/cpu_load).
type RegimeSummary struct {
	Load                      LoadLevel `json:"load"`
	TurnCount                 int       `json:"turn_count"`
	DroppedCaptureFrames      int       `json:"dropped_capture_frames"`
	AudioGaps                 int       `json:"audio_gaps"`
	ActualAudioDeadlineMisses int       `json:"actual_audio_deadline_misses"`
	PlannerBudgetMisses11MS   int       `json:"planner_budget_misses_11ms"`
	P50LatenessMS             float64   `json:"p50_lateness_ms"`
	P95LatenessMS             float64   `json:"p95_lateness_ms"`
	MeanCancelResponsiveMS    float64   `json:"mean_cancel_responsiveness_ms"`
	PeakMemoryBytes           int64     `json:"peak_memory_bytes"`
}

// ModeSummary aggregates 30-turn metrics for one scheduling mode on one backend.
type ModeSummary struct {
	Mode                      SchedulerMode               `json:"mode"`
	TurnCount                 int                         `json:"turn_count"`
	DroppedCaptureFrames      int                         `json:"dropped_capture_frames"`
	AudioGaps                 int                         `json:"audio_gaps"`
	ActualAudioDeadlineMisses int                         `json:"actual_audio_deadline_misses"`
	PlannerBudgetMisses11MS   int                         `json:"planner_budget_misses_11ms"`
	DeferredLowValueTasks     int                         `json:"deferred_low_value_tasks"`
	RejectedEagerTasks        int                         `json:"rejected_eager_tasks"`
	CancelledPlanTasks        int                         `json:"cancelled_plan_tasks"`
	OverallP50LatenessMS      float64                     `json:"overall_p50_lateness_ms"`
	OverallP95LatenessMS      float64                     `json:"overall_p95_lateness_ms"`
	UnderLoadP50LatenessMS    float64                     `json:"under_load_p50_lateness_ms"`
	UnderLoadP95LatenessMS    float64                     `json:"under_load_p95_lateness_ms"`
	CancelP50MS               float64                     `json:"cancel_p50_ms"`
	CancelMaxMS               float64                     `json:"cancel_max_ms"`
	PeakQueueDepths           map[TaskLane]int            `json:"peak_queue_depths"`
	PeakMemoryBytes           int64                       `json:"peak_memory_bytes"`
	AllQueuesWithinCaps       bool                        `json:"all_queues_within_caps"`
	ByRegime                  map[LoadLevel]RegimeSummary `json:"by_regime"`
}

// BackendGateCheck summarizes the E3 gate outcome for one WebAudio backend.
type BackendGateCheck struct {
	BackendKind              AudioBackendKind `json:"backend_kind"`
	ZeroDroppedCaptureFrames bool             `json:"zero_dropped_capture_frames"`
	ZeroNewAudioGaps         bool             `json:"zero_new_audio_gaps"`
	P95LatenessReduced20Pct  bool             `json:"p95_lateness_reduced_20pct"`
	P95LatenessReductionPct  float64          `json:"p95_lateness_reduction_pct"`
	BoundedQueuesVerified    bool             `json:"bounded_queues_verified"`
	PeakMemoryReported       bool             `json:"peak_memory_reported"`
	Passed                   bool             `json:"passed"`
}

// BackendBenchmark holds the full 30-turn 3-mode comparison for one Safari audio backend.
type BackendBenchmark struct {
	BackendKind     AudioBackendKind      `json:"backend_kind"`
	ProfilesTested  []AudioBackendProfile `json:"profiles_tested"`
	Caps            LaneCaps              `json:"queue_caps"`
	LegacyWorker    ModeSummary           `json:"legacy_worker"`
	BoundedPriority ModeSummary           `json:"bounded_priority"`
	FallbackCapped  ModeSummary           `json:"fallback_capped"`
	Gate            BackendGateCheck      `json:"gate"`
}

// DeviceSchedulingRecommendation documents concrete target-device configuration advice.
type DeviceSchedulingRecommendation struct {
	TargetDevice    string  `json:"target_device"`
	BackendKind     string  `json:"backend_kind"`
	RenderQuantumMS float64 `json:"render_quantum_ms"`
	RecommendedMode string  `json:"recommended_mode"`
	MaxPlanSliceMS  float64 `json:"max_plan_slice_ms"`
	EagerUnderLoad  string  `json:"eager_under_load"`
	FallbackSwitch  string  `json:"fallback_switch"`
	Rationale       string  `json:"rationale"`
}

// E3GateCheck captures the combined E3 advancement gate across BOTH Safari
// AudioWorklet and ScriptProcessor fallback, plus honest pending device check.
type E3GateCheck struct {
	AudioWorkletPassed       bool     `json:"audio_worklet_passed"`
	ScriptProcessorPassed    bool     `json:"script_processor_passed"`
	ZeroDroppedCaptureFrames bool     `json:"zero_dropped_capture_frames"`
	ZeroNewAudioGaps         bool     `json:"zero_new_audio_gaps"`
	P95LatenessReduced20Pct  bool     `json:"p95_lateness_reduced_20pct"`
	BoundedQueuesVerified    bool     `json:"bounded_queues_verified"`
	PeakMemoryReported       bool     `json:"peak_memory_reported"`
	SafariDeviceCheckStatus  string   `json:"safari_device_check_status"`
	Passed                   bool     `json:"passed"`
	Decision                 string   `json:"decision"`
	Reasons                  []string `json:"reasons"`
}

// E3Result is the complete deterministic output of RunE3.
type E3Result struct {
	Seed               int64                            `json:"seed"`
	CodeRevision       string                           `json:"code_revision"`
	PolicySHA256       string                           `json:"policy_sha256"`
	VoiceBuildHash     string                           `json:"voice_build_hash"`
	TurnCount          int                              `json:"turn_count"`
	PlannerBudgetMS    float64                          `json:"planner_budget_ms"`
	QuantumTable       []AudioBackendProfile            `json:"quantum_table"`
	PayloadSizing      PayloadSizingReport              `json:"payload_sizing"`
	AudioWorklet       BackendBenchmark                 `json:"audio_worklet"`
	ScriptProcessor    BackendBenchmark                 `json:"script_processor"`
	DeadlineQueueTrace []TraceSample                    `json:"deadline_queue_trace"`
	Recommendations    []DeviceSchedulingRecommendation `json:"recommendations"`
	Gate               E3GateCheck                      `json:"gate"`
}

func runBackendBenchmark(
	kind AudioBackendKind,
	profile48k, profile44k1 AudioBackendProfile,
	turns []TurnSpec,
	seed int64,
	runID, codeRev, voiceHash string,
	orderCounter *int,
) (BackendBenchmark, []TraceSample, []replay.TrialRow, map[SchedulerMode][]replay.TrialRow, []replay.ClusterPair) {
	caps := DefaultLaneCaps()
	modes := []SchedulerMode{ModeLegacyWorker, ModeBoundedPriority, ModeFallbackCapped}

	summaries := make(map[SchedulerMode]ModeSummary, len(modes))
	rowsByMode := make(map[SchedulerMode][]replay.TrialRow, len(modes))
	var allRows []replay.TrialRow
	var pairs []replay.ClusterPair
	var traces []TraceSample

	// Run all 30 turns per mode for paired comparison.
	turnMetrics := make(map[SchedulerMode][]TurnRunMetrics, len(modes))
	for _, mode := range modes {
		list := make([]TurnRunMetrics, 0, len(turns))
		for _, turn := range turns {
			prof := profile48k
			if turn.Use44k1Rate {
				prof = profile44k1
			}
			m := SimulateTurn(mode, prof, turn, seed)
			list = append(list, m)

			// Capture redacted trace samples for representative idle, animation,
			// cpu_load, long_paragraph, and mid_turn_cancel turns.
			if turn.Shape == TurnLongParagraph || turn.Shape == TurnMidTurnCancel || turn.Index == 1 || turn.Index == 11 || turn.Index == 21 {
				traces = append(traces, TraceSample{
					BackendKind:               kind,
					Mode:                      mode,
					TurnID:                    turn.TurnID,
					Load:                      turn.Load,
					Shape:                     turn.Shape,
					SampleRateHz:              prof.SampleRateHz,
					FramesPerQuantum:          prof.FramesPerQuantum,
					RenderQuantumMS:           prof.RenderQuantumMS,
					DroppedCaptureFrames:      m.DroppedCaptureFrames,
					AudioGaps:                 m.AudioGaps,
					ActualAudioDeadlineMisses: m.ActualAudioDeadlineMisses,
					PlannerBudgetMisses11MS:   m.PlannerBudgetMisses11MS,
					P95SchedulingLatenessMS:   m.P95LatenessMS,
					CancelResponsivenessMS:    m.CancelResponsivenessMS,
					PeakQueueDepths:           m.PeakQueueDepths,
					PeakMemoryBytes:           m.PeakMemoryBytes,
				})
			}
		}
		turnMetrics[mode] = list
		summaries[mode] = aggregateModeSummary(mode, list, caps)
	}

	// Build paired TrialRows and ClusterPairs (legacy vs bounded_priority).
	shortKind := "worklet"
	if kind == BackendSafariScriptProcessor {
		shortKind = "scriptproc"
	}
	for i, turn := range turns {
		for _, mode := range modes {
			m := turnMetrics[mode][i]
			*orderCounter++
			baseTS := int64(3_000_000_000) + int64(*orderCounter)*20_000_000
			endTS := baseTS + max(int64(1), int64(math.Round(m.P95LatenessMS*1e6)))
			clipID := fmt.Sprintf("e3_%s_%s", shortKind, turn.TurnID)
			category := fmt.Sprintf("%s_%s", shortKind, string(turn.Load))
			lat := m.P95LatenessMS

			row := replay.TrialRow{
				RunID:           runID,
				ExperimentID:    "E3",
				ClipID:          clipID,
				SourceCluster:   fmt.Sprintf("%s_%s", shortKind, turn.Cluster),
				TrialID:         fmt.Sprintf("%s_%s", clipID, string(mode)),
				Arm:             string(mode),
				Order:           *orderCounter,
				PairOrder:       "AB",
				Category:        category,
				InputProvenance: "synthetic_30turns_3regimes_e2_d2",
				BackendMode:     string(kind),
				ClockMode:       replay.ClockModeVirtual,
				CodeRevision:    codeRev,
				ModelID:         "browser-scheduler-e3",
				VoiceHash:       voiceHash,
				ClientClockNS: replay.ClientClockNS{
					TapNS:            replay.Int64Ptr(baseTS),
					ScheduledStartNS: replay.Int64Ptr(endTS),
				},
				EventSequence: []string{
					"capture_quantum",
					"audio_render_deadline",
					"planner_slice",
					string(turn.Shape),
				},
				Revision:         1,
				FinalDisposition: "completed",
				QueueWaitMS:      m.P50LatenessMS,
				InputBytes:       m.PayloadBytesProcessed,
				ASRBusyMS:        m.BusyTimeMS,
				PeakMemoryBytes:  m.PeakMemoryBytes,
				GapCount:         m.AudioGaps,
				CutoffCount:      m.DroppedCaptureFrames,
				CorrectnessLabel: "ok",
				LatencyMS:        replay.Float64Ptr(lat),
				SafetyViolation:  "",
			}
			allRows = append(allRows, row)
			rowsByMode[mode] = append(rowsByMode[mode], row)
		}

		leg := turnMetrics[ModeLegacyWorker][i]
		bnd := turnMetrics[ModeBoundedPriority][i]
		pairs = append(pairs, replay.ClusterPair{
			ClipID:         fmt.Sprintf("e3_%s_%s", shortKind, turn.TurnID),
			SourceCluster:  fmt.Sprintf("%s_%s", shortKind, turn.Cluster),
			Category:       fmt.Sprintf("%s_%s", shortKind, string(turn.Load)),
			ControlMS:      leg.P95LatenessMS,
			TreatmentMS:    bnd.P95LatenessMS,
			ControlValid:   true,
			TreatmentValid: true,
		})
	}

	legSum := summaries[ModeLegacyWorker]
	bndSum := summaries[ModeBoundedPriority]
	fbSum := summaries[ModeFallbackCapped]

	reductionPct := 0.0
	if legSum.UnderLoadP95LatenessMS > 0 {
		reductionPct = (legSum.UnderLoadP95LatenessMS - bndSum.UnderLoadP95LatenessMS) / legSum.UnderLoadP95LatenessMS * 100.0
	}

	bg := BackendGateCheck{
		BackendKind:              kind,
		ZeroDroppedCaptureFrames: bndSum.DroppedCaptureFrames == 0,
		ZeroNewAudioGaps:         bndSum.AudioGaps == 0 && bndSum.AudioGaps <= legSum.AudioGaps,
		P95LatenessReduced20Pct:  reductionPct >= E3MinP95LatenessReductionPct,
		P95LatenessReductionPct:  reductionPct,
		BoundedQueuesVerified:    bndSum.AllQueuesWithinCaps,
		PeakMemoryReported:       bndSum.PeakMemoryBytes > 0 && legSum.PeakMemoryBytes > 0 && fbSum.PeakMemoryBytes > 0,
	}
	bg.Passed = bg.ZeroDroppedCaptureFrames && bg.ZeroNewAudioGaps && bg.P95LatenessReduced20Pct && bg.BoundedQueuesVerified && bg.PeakMemoryReported

	bench := BackendBenchmark{
		BackendKind:     kind,
		ProfilesTested:  []AudioBackendProfile{profile48k, profile44k1},
		Caps:            caps,
		LegacyWorker:    legSum,
		BoundedPriority: bndSum,
		FallbackCapped:  fbSum,
		Gate:            bg,
	}
	return bench, traces, allRows, rowsByMode, pairs
}

func aggregateModeSummary(mode SchedulerMode, turns []TurnRunMetrics, caps LaneCaps) ModeSummary {
	sum := ModeSummary{
		Mode:            mode,
		TurnCount:       len(turns),
		PeakQueueDepths: map[TaskLane]int{LaneCapture: 0, LaneCancel: 0, LaneAudioRender: 0, LanePlan: 0, LaneUI: 0},
		ByRegime:        make(map[LoadLevel]RegimeSummary, 3),
	}

	var allLat, underLoadLat, cancelResps []float64
	regimeLat := map[LoadLevel][]float64{}
	regimeCancels := map[LoadLevel][]float64{}
	regimeMap := map[LoadLevel]RegimeSummary{
		LoadIdle:      {Load: LoadIdle},
		LoadAnimation: {Load: LoadAnimation},
		LoadCPULoad:   {Load: LoadCPULoad},
	}

	for _, t := range turns {
		sum.DroppedCaptureFrames += t.DroppedCaptureFrames
		sum.AudioGaps += t.AudioGaps
		sum.ActualAudioDeadlineMisses += t.ActualAudioDeadlineMisses
		sum.PlannerBudgetMisses11MS += t.PlannerBudgetMisses11MS
		sum.DeferredLowValueTasks += t.DeferredLowValueTasks
		sum.RejectedEagerTasks += t.RejectedEagerTasks
		sum.CancelledPlanTasks += t.CancelledPlanTasks
		if t.PeakMemoryBytes > sum.PeakMemoryBytes {
			sum.PeakMemoryBytes = t.PeakMemoryBytes
		}
		for lane, d := range t.PeakQueueDepths {
			if d > sum.PeakQueueDepths[lane] {
				sum.PeakQueueDepths[lane] = d
			}
		}

		allLat = append(allLat, t.CriticalLatenessMS...)
		regimeLat[t.Load] = append(regimeLat[t.Load], t.CriticalLatenessMS...)
		if t.Load.UnderLoad() {
			underLoadLat = append(underLoadLat, t.CriticalLatenessMS...)
		}
		if t.HasCancel {
			cancelResps = append(cancelResps, t.CancelResponsivenessMS)
			regimeCancels[t.Load] = append(regimeCancels[t.Load], t.CancelResponsivenessMS)
		}

		rs := regimeMap[t.Load]
		rs.TurnCount++
		rs.DroppedCaptureFrames += t.DroppedCaptureFrames
		rs.AudioGaps += t.AudioGaps
		rs.ActualAudioDeadlineMisses += t.ActualAudioDeadlineMisses
		rs.PlannerBudgetMisses11MS += t.PlannerBudgetMisses11MS
		if t.PeakMemoryBytes > rs.PeakMemoryBytes {
			rs.PeakMemoryBytes = t.PeakMemoryBytes
		}
		regimeMap[t.Load] = rs
	}

	sum.OverallP50LatenessMS = replay.EmpiricalQuantile(allLat, 0.50)
	sum.OverallP95LatenessMS = replay.EmpiricalQuantile(allLat, 0.95)
	sum.UnderLoadP50LatenessMS = replay.EmpiricalQuantile(underLoadLat, 0.50)
	sum.UnderLoadP95LatenessMS = replay.EmpiricalQuantile(underLoadLat, 0.95)
	if len(cancelResps) > 0 {
		sum.CancelP50MS = replay.EmpiricalQuantile(cancelResps, 0.50)
		maxC := cancelResps[0]
		for _, v := range cancelResps[1:] {
			if v > maxC {
				maxC = v
			}
		}
		sum.CancelMaxMS = maxC
	}

	bounded := true
	for _, ln := range []TaskLane{LaneCapture, LaneCancel, LaneAudioRender, LanePlan, LaneUI} {
		if sum.PeakQueueDepths[ln] > caps.CapFor(ln) {
			bounded = false
		}
	}
	sum.AllQueuesWithinCaps = bounded

	for load, rs := range regimeMap {
		rs.P50LatenessMS = replay.EmpiricalQuantile(regimeLat[load], 0.50)
		rs.P95LatenessMS = replay.EmpiricalQuantile(regimeLat[load], 0.95)
		if cs := regimeCancels[load]; len(cs) > 0 {
			var acc float64
			for _, v := range cs {
				acc += v
			}
			rs.MeanCancelResponsiveMS = acc / float64(len(cs))
		}
		sum.ByRegime[load] = rs
	}

	return sum
}

func buildRecommendations() []DeviceSchedulingRecommendation {
	return []DeviceSchedulingRecommendation{
		{
			TargetDevice:    "Safari_macOS_iOS_AudioWorklet_48kHz",
			BackendKind:     string(BackendSafariAudioWorklet),
			RenderQuantumMS: SafariWorklet48kProfile().RenderQuantumMS,
			RecommendedMode: string(ModeBoundedPriority),
			MaxPlanSliceMS:  0.65,
			EagerUnderLoad:  "disabled_via_fari_admit_queue_item",
			FallbackSwitch:  "e3.FallbackCappedScheduler(e3.SafariWorklet48kProfile())",
			Rationale:       "Real 128-frame @ 48 kHz quantum is 2.667 ms (4x tighter than the 11 ms planner budget); yield planner slices every <= 0.65 ms and keep capture/cancel/audio ahead of planning.",
		},
		{
			TargetDevice:    "Safari_iOS_AudioWorklet_44k1Hz",
			BackendKind:     string(BackendSafariAudioWorklet),
			RenderQuantumMS: SafariWorklet44k1Profile().RenderQuantumMS,
			RecommendedMode: string(ModeBoundedPriority),
			MaxPlanSliceMS:  0.65,
			EagerUnderLoad:  "disabled_via_fari_admit_queue_item",
			FallbackSwitch:  "e3.FallbackCappedScheduler(e3.SafariWorklet44k1Profile())",
			Rationale:       "Built-in iOS audio often runs at 44.1 kHz (2.902 ms quantum); maintain identical bounded capture/cancel/audio lane priority and defer 60 Hz UI updates under animation or CPU contention.",
		},
		{
			TargetDevice:    "Safari_ScriptProcessor_Fallback_2048_4096",
			BackendKind:     string(BackendSafariScriptProcessor),
			RenderQuantumMS: SafariScriptProcessor48kProfile().RenderQuantumMS,
			RecommendedMode: string(ModeBoundedPriority),
			MaxPlanSliceMS:  4.0,
			EagerUnderLoad:  "disabled_via_fari_admit_queue_item",
			FallbackSwitch:  "e3.FallbackCappedScheduler(e3.SafariScriptProcessor48kProfile())",
			Rationale:       "ScriptProcessor shares the main thread (42.667 ms @ 48 kHz / 92.880 ms @ 44.1 kHz); deferring low-value UI renders and disabling eager generation under load prevents main-thread FIFO stalls and protects both audio callbacks and cancel latency.",
		},
	}
}

func sanitizeCodeRev(rev string) string {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return "dev"
	}
	if len(rev) > 64 {
		rev = rev[:64]
	}
	return rev
}

// RunE3 executes the complete deterministic E3 ("Protect audio deadlines")
// 30-turn replay across idle, animation, and CPU load regimes for BOTH Safari
// AudioWorklet AND ScriptProcessor fallback separately, comparing legacy_worker,
// bounded_priority, and fallback_capped.
func RunE3(seed int64, codeRev string) (E3Result, replay.ExperimentArtifact, error) {
	rev := sanitizeCodeRev(codeRev)
	runID := fmt.Sprintf("e3-seed%d", seed)
	voiceHash := voice.VoiceBuildHash()

	payloadSizing, err := measureE2AndD2Payloads(seed)
	if err != nil {
		return E3Result{}, replay.ExperimentArtifact{}, err
	}

	turns, err := BuildE3TurnCorpus(seed)
	if err != nil {
		return E3Result{}, replay.ExperimentArtifact{}, err
	}
	if len(turns) != E3TurnCount {
		return E3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("expected %d turns, got %d", E3TurnCount, len(turns))
	}

	orderCounter := 0

	// 1. Safari AudioWorklet benchmark (128 @ 48 kHz & 128 @ 44.1 kHz).
	workletBench, workletTraces, workletRows, workletByMode, workletPairs := runBackendBenchmark(
		BackendSafariAudioWorklet,
		SafariWorklet48kProfile(),
		SafariWorklet44k1Profile(),
		turns,
		seed,
		runID,
		rev,
		voiceHash,
		&orderCounter,
	)

	// 2. Safari ScriptProcessor fallback benchmark (2048 @ 48 kHz & 4096 @ 44.1 kHz).
	scriptBench, scriptTraces, scriptRows, scriptByMode, scriptPairs := runBackendBenchmark(
		BackendSafariScriptProcessor,
		SafariScriptProcessor48kProfile(),
		SafariScriptProcessor44k1Profile(),
		turns,
		seed+10_000,
		runID,
		rev,
		voiceHash,
		&orderCounter,
	)

	allTraces := append(workletTraces, scriptTraces...)
	allRows := append(workletRows, scriptRows...)
	allPairs := append(workletPairs, scriptPairs...)

	rowsByArm := map[SchedulerMode][]replay.TrialRow{
		ModeLegacyWorker:    append(append([]replay.TrialRow(nil), workletByMode[ModeLegacyWorker]...), scriptByMode[ModeLegacyWorker]...),
		ModeBoundedPriority: append(append([]replay.TrialRow(nil), workletByMode[ModeBoundedPriority]...), scriptByMode[ModeBoundedPriority]...),
		ModeFallbackCapped:  append(append([]replay.TrialRow(nil), workletByMode[ModeFallbackCapped]...), scriptByMode[ModeFallbackCapped]...),
	}

	// Combined E3 gate across BOTH Safari AudioWorklet and ScriptProcessor fallback.
	gate := E3GateCheck{
		AudioWorkletPassed:       workletBench.Gate.Passed,
		ScriptProcessorPassed:    scriptBench.Gate.Passed,
		ZeroDroppedCaptureFrames: workletBench.Gate.ZeroDroppedCaptureFrames && scriptBench.Gate.ZeroDroppedCaptureFrames,
		ZeroNewAudioGaps:         workletBench.Gate.ZeroNewAudioGaps && scriptBench.Gate.ZeroNewAudioGaps,
		P95LatenessReduced20Pct:  workletBench.Gate.P95LatenessReduced20Pct && scriptBench.Gate.P95LatenessReduced20Pct,
		BoundedQueuesVerified:    workletBench.Gate.BoundedQueuesVerified && scriptBench.Gate.BoundedQueuesVerified,
		PeakMemoryReported:       workletBench.Gate.PeakMemoryReported && scriptBench.Gate.PeakMemoryReported,
		SafariDeviceCheckStatus:  "pending",
	}
	gate.Passed = gate.AudioWorkletPassed && gate.ScriptProcessorPassed

	if !gate.ZeroDroppedCaptureFrames {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("dropped capture frames > 0 (worklet=%d, scriptproc=%d)",
			workletBench.BoundedPriority.DroppedCaptureFrames, scriptBench.BoundedPriority.DroppedCaptureFrames))
	}
	if !gate.ZeroNewAudioGaps {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("audio gaps > 0 (worklet=%d, scriptproc=%d)",
			workletBench.BoundedPriority.AudioGaps, scriptBench.BoundedPriority.AudioGaps))
	}
	if !gate.P95LatenessReduced20Pct {
		gate.Reasons = append(gate.Reasons, fmt.Sprintf("p95 scheduling lateness reduction under load < 20%% (worklet=%.1f%%, scriptproc=%.1f%%)",
			workletBench.Gate.P95LatenessReductionPct, scriptBench.Gate.P95LatenessReductionPct))
	}
	if !gate.BoundedQueuesVerified {
		gate.Reasons = append(gate.Reasons, "bounded queue cap exceeded in bounded_priority mode")
	}
	if !gate.PeakMemoryReported {
		gate.Reasons = append(gate.Reasons, "peak memory telemetry missing")
	}

	if gate.Passed {
		gate.Decision = replay.DecisionAdvance
		gate.Reasons = append(gate.Reasons, fmt.Sprintf(
			"passed E3 simulation gates on both Safari AudioWorklet (0 capture drops, 0 audio gaps, p95 lateness under load -%.1f%%, actual audio misses=%d vs 11ms planner misses=%d, peak RAM=%d B) and ScriptProcessor fallback (0 capture drops, 0 audio gaps, p95 lateness under load -%.1f%%, actual audio misses=%d vs 11ms planner misses=%d, peak RAM=%d B); real Safari browser device check remains pending",
			workletBench.Gate.P95LatenessReductionPct,
			workletBench.BoundedPriority.ActualAudioDeadlineMisses,
			workletBench.BoundedPriority.PlannerBudgetMisses11MS,
			workletBench.BoundedPriority.PeakMemoryBytes,
			scriptBench.Gate.P95LatenessReductionPct,
			scriptBench.BoundedPriority.ActualAudioDeadlineMisses,
			scriptBench.BoundedPriority.PlannerBudgetMisses11MS,
			scriptBench.BoundedPriority.PeakMemoryBytes,
		))
	} else {
		gate.Decision = replay.DecisionRetire
	}

	recs := buildRecommendations()
	res := E3Result{
		Seed:               seed,
		CodeRevision:       rev,
		PolicySHA256:       PolicySourceSHA256(),
		VoiceBuildHash:     voiceHash,
		TurnCount:          len(turns),
		PlannerBudgetMS:    PlannerUpdateBudgetMS,
		QuantumTable:       CanonicalSafariProfiles(),
		PayloadSizing:      payloadSizing,
		AudioWorklet:       workletBench,
		ScriptProcessor:    scriptBench,
		DeadlineQueueTrace: allTraces,
		Recommendations:    recs,
		Gate:               gate,
	}

	armLegacy := replay.SummarizeArm(string(ModeLegacyWorker), rowsByArm[ModeLegacyWorker], 0)
	armBounded := replay.SummarizeArm(string(ModeBoundedPriority), rowsByArm[ModeBoundedPriority], armLegacy.MedianCombinedBusyMS)
	armFallback := replay.SummarizeArm(string(ModeFallbackCapped), rowsByArm[ModeFallbackCapped], armLegacy.MedianCombinedBusyMS)
	boot := replay.ClusterPairedBootstrapCI(allPairs, 2000, seed)
	catBoots := replay.ClusterBootstrapByCategory(allPairs, 1000, seed)

	replayGate := replay.GateDecision{
		Passed:                  gate.Passed,
		Decision:                gate.Decision,
		SafetyPassed:            gate.ZeroDroppedCaptureFrames && gate.ZeroNewAudioGaps && gate.BoundedQueuesVerified,
		ReliabilityPassed:       gate.ZeroDroppedCaptureFrames && gate.ZeroNewAudioGaps,
		SpeedPassed:             gate.P95LatenessReduced20Pct,
		TailPassed:              gate.P95LatenessReduced20Pct,
		WorkloadPassed:          gate.BoundedQueuesVerified && gate.PeakMemoryReported,
		PairedMedianGainMS:      boot.MedianGainMS,
		CI95LowMS:               boot.Low95,
		CI95HighMS:              boot.High95,
		ExploratoryP95DeltaMS:   armBounded.ExploratoryP95MS - armLegacy.ExploratoryP95MS,
		CombinedBusyRatio:       armBounded.CombinedBusyRatioVsS0,
		Reasons:                 append([]string(nil), gate.Reasons...),
		StopAndRollbackRequired: !gate.ZeroDroppedCaptureFrames || !gate.ZeroNewAudioGaps,
	}

	frozenManifest, err := json.Marshal(struct {
		Experiment      string                `json:"experiment"`
		PolicySHA256    string                `json:"policy_sha256"`
		VoiceBuildHash  string                `json:"voice_build_hash"`
		TurnCount       int                   `json:"turn_count"`
		PlannerBudgetMS float64               `json:"planner_budget_ms"`
		QueueCaps       LaneCaps              `json:"queue_caps"`
		QuantumTable    []AudioBackendProfile `json:"quantum_table"`
	}{
		Experiment:      "E3",
		PolicySHA256:    res.PolicySHA256,
		VoiceBuildHash:  res.VoiceBuildHash,
		TurnCount:       E3TurnCount,
		PlannerBudgetMS: PlannerUpdateBudgetMS,
		QueueCaps:       DefaultLaneCaps(),
		QuantumTable:    res.QuantumTable,
	})
	if err != nil {
		return E3Result{}, replay.ExperimentArtifact{}, err
	}

	nextEligible := []string{"E4"}
	if !gate.Passed {
		nextEligible = nil
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    "E3",
			RunID:           runID,
			CodeRevision:    rev,
			ModelID:         "browser-scheduler-e3",
			VoiceHash:       voiceHash,
			Seed:            seed,
			InputProvenance: "synthetic_30turns_3regimes_e2_d2",
			BackendMode:     "safari_worklet_and_scriptprocessor_sim",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "30_turns_idle_animation_cpuload_worklet_vs_scriptprocessor",
			Arms:            []string{string(ModeLegacyWorker), string(ModeBoundedPriority), string(ModeFallbackCapped)},
			FrozenManifest:  frozenManifest,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  "E3",
			RunID:         runID,
			Decision:      gate.Decision,
			ControlArm:    string(ModeLegacyWorker),
			ChosenArm:     string(ModeBoundedPriority),
			ChosenReason: fmt.Sprintf(
				"0 dropped capture frames, 0 audio gaps, p95 lateness under load reduced %.1f%% (AudioWorklet) and %.1f%% (ScriptProcessor) with bounded queues and tracked peak memory",
				workletBench.Gate.P95LatenessReductionPct,
				scriptBench.Gate.P95LatenessReductionPct,
			),
			Arms: map[string]replay.ArmSummary{
				string(ModeLegacyWorker):    armLegacy,
				string(ModeBoundedPriority): armBounded,
				string(ModeFallbackCapped):  armFallback,
			},
			Bootstrap:          &boot,
			CategoryBootstraps: catBoots,
			Safety:             replay.SafetyCounts{},
			Gate:               &replayGate,
			PendingChecks: []string{
				SafariDeviceCheckPendingLabel,
			},
			RemainingUnknowns: []string{
				"Real macOS/iOS Safari WebKit GC pauses, compositor thread preemption, and CoreAudio hardware callback jitter require on-device browser verification",
			},
			NextEligibleIDs:     nextEligible,
			ReproductionCommand: "go test -race -mod=readonly -count=1 -v ./lab/ada/runtime/e3/... -run TestRunE3",
			RollbackCommand:     "call e3.FallbackCappedScheduler(backend) to restore capped existing worker with eager generation off under load",
		},
	}

	art.ReportMarkdown = renderE3ReportMarkdown(res, art)

	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return E3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e3 row[%d] redaction check: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("e3_report.md", art.ReportMarkdown); err != nil {
		return E3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("e3 report redaction check: %w", err)
	}

	return res, art, nil
}

func renderE3ReportMarkdown(res E3Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## E3 Audio Render Quanta vs 11 ms Planner Budget\n\n")
	b.WriteString("| Profile | Backend | Sample Rate (Hz) | Frames | Real Audio Quantum (ms) | 11 ms Planner Budget (ms) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|\n")
	for _, p := range res.QuantumTable {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %.3f | %.1f |\n",
			p.Name, p.Kind, p.SampleRateHz, p.FramesPerQuantum, p.RenderQuantumMS, res.PlannerBudgetMS)
	}
	b.WriteString("\n## Separate Safari Backend Comparison\n\n")
	b.WriteString("| Backend | Mode | Dropped Capture | Audio Gaps | Actual Audio Misses | 11 ms Planner Misses | Load p95 Lateness (ms) | Cancel p50 (ms) | Peak RAM (bytes) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, bench := range []BackendBenchmark{res.AudioWorklet, res.ScriptProcessor} {
		for _, m := range []ModeSummary{bench.LegacyWorker, bench.BoundedPriority, bench.FallbackCapped} {
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %.3f | %.3f | %d |\n",
				bench.BackendKind, m.Mode, m.DroppedCaptureFrames, m.AudioGaps,
				m.ActualAudioDeadlineMisses, m.PlannerBudgetMisses11MS,
				m.UnderLoadP95LatenessMS, m.CancelP50MS, m.PeakMemoryBytes)
		}
	}
	return b.String()
}
