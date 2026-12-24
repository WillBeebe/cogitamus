package listen

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

const (
	// A1ExperimentID is the canonical SWARM.md experiment identifier for A1.
	A1ExperimentID = "A1"

	// A1ArmBaseline is the frozen RMS baseline arm.
	A1ArmBaseline = "A1_S0"

	// A1ArmAdaptive is the dual-threshold hysteresis treatment arm.
	A1ArmAdaptive = "A1_ADAPT"

	// MicJSFixtureSchemaVersion versions the deterministic mic.js interop fixture.
	MicJSFixtureSchemaVersion = "ada-a1-micjs-fixture/v1"

	// A1MinRecoveryRate is the SWARM.md gate requiring >= 50% recovery of
	// baseline clipped endings.
	A1MinRecoveryRate = 0.50

	// A1MaxMedianEndpointMovementMS is the SWARM.md gate requiring median
	// endpoint movement strictly under 40 ms.
	A1MaxMedianEndpointMovementMS = 40.0

	// A1ClipToleranceMS is the frame-boundary tolerance (0 ms: missing even one
	// 20 ms annotated ending frame counts as a clipped ending).
	A1ClipToleranceMS = 0

	// A1FirstWordToleranceMS is the onset boundary tolerance beyond which a new
	// onset miss counts as first-word loss.
	A1FirstWordToleranceMS = 20
)

// NoiseLevel identifies one of the three fixed noise levels for A1 evaluation.
type NoiseLevel string

const (
	NoiseLevelLow    NoiseLevel = "low_noise"
	NoiseLevelMedium NoiseLevel = "medium_noise"
	NoiseLevelHigh   NoiseLevel = "high_noise"
)

// AllNoiseLevels lists the three fixed SNR / noise levels in canonical order.
var AllNoiseLevels = []NoiseLevel{NoiseLevelLow, NoiseLevelMedium, NoiseLevelHigh}

func noiseLevelRMS(level NoiseLevel) float64 {
	switch level {
	case NoiseLevelLow:
		return 0.0015
	case NoiseLevelMedium:
		return 0.0040
	case NoiseLevelHigh:
		return 0.0070
	default:
		return 0.0015
	}
}

// FrameLabel records per-20ms-frame telemetry and state labels for debugging,
// boundary analysis, and deterministic mic.js fixture parity.
type FrameLabel struct {
	Frame           int        `json:"frame"`
	TimeMS          int        `json:"time_ms"`
	RMS             float64    `json:"rms"`
	NoiseFloor      float64    `json:"noise_floor"`
	SignalEst       float64    `json:"signal_est"`
	SNRMilli        int        `json:"snr_milli"`
	HighThreshMilli int        `json:"high_thresh_milli"`
	LowThreshMilli  int        `json:"low_thresh_milli"`
	State           VoiceState `json:"state"`
	Voiced          bool       `json:"voiced"`
}

// FrameDetector is the shared interface implemented by FrozenRMSDetector and
// AdaptiveTwoThresholdDetector.
type FrameDetector interface {
	ProcessChunk(chunk []float32) ([]capture.Event, error)
	State() capture.State
	FrameLabels() []FrameLabel
}

// FrozenRMSDetector wraps the frozen baseline RMS detector semantics
// (capture.DefaultVoiceThreshold = 0.015, capture.EndpointGateMS = 550 ms,
// capture.TrimSlice 220 ms onset / 160 ms release) while recording per-frame labels.
type FrozenRMSDetector struct {
	inner        *capture.Detector
	cfg          capture.Config
	frameSamples int
	ring         []float32
	cursorFrame  int
	labels       []FrameLabel
}

// NewFrozenRMSDetector creates a baseline FrozenRMSDetector.
func NewFrozenRMSDetector(cfg capture.Config) (*FrozenRMSDetector, error) {
	if cfg.VoiceThreshold <= 0 {
		cfg.VoiceThreshold = capture.DefaultVoiceThreshold
	}
	if cfg.EndpointGateMS <= 0 {
		cfg.EndpointGateMS = capture.EndpointGateMS
	}
	det, err := capture.NewDetector(cfg)
	if err != nil {
		return nil, err
	}
	return &FrozenRMSDetector{
		inner:        det,
		cfg:          cfg,
		frameSamples: det.FrameSamples(),
	}, nil
}

// FallbackDetector returns the safe A1 fallback (original frozen RMS detector).
func FallbackDetector(cfg capture.Config) (*FrozenRMSDetector, error) {
	return NewFrozenRMSDetector(cfg)
}

// State returns the underlying capture.State snapshot.
func (d *FrozenRMSDetector) State() capture.State {
	return d.inner.State()
}

// FrameLabels returns a defensive copy of recorded per-frame labels.
func (d *FrozenRMSDetector) FrameLabels() []FrameLabel {
	cp := make([]FrameLabel, len(d.labels))
	copy(cp, d.labels)
	return cp
}

// ProcessChunk processes audio through the frozen RMS detector and captures
// exact per-20ms-frame labels using the frozen threshold.
func (d *FrozenRMSDetector) ProcessChunk(chunk []float32) ([]capture.Event, error) {
	if d.inner.State().Finalized || len(chunk) == 0 {
		return nil, nil
	}
	d.ring = append(d.ring, chunk...)
	events, err := d.inner.ProcessChunk(chunk)
	if err != nil {
		return events, err
	}

	targetFrames := d.inner.State().CursorFrame
	thresh := float64(d.cfg.VoiceThreshold)
	for d.cursorFrame < targetFrames {
		start := d.cursorFrame * d.frameSamples
		end := start + d.frameSamples
		if end > len(d.ring) {
			break
		}
		rms := calcFrameRMS(d.ring[start:end])
		voiced := float32(rms) >= d.cfg.VoiceThreshold
		st := VoiceStateSilence
		if voiced {
			if len(d.labels) == 0 || !d.labels[len(d.labels)-1].Voiced {
				st = VoiceStateOnset
			} else {
				st = VoiceStateActive
			}
		}
		snr := 0
		if thresh > 0 {
			snr = int(math.Round((rms / thresh) * 1000.0))
		}
		d.labels = append(d.labels, FrameLabel{
			Frame:           d.cursorFrame,
			TimeMS:          (d.cursorFrame + 1) * capture.FrameMS,
			RMS:             round6(rms),
			NoiseFloor:      round6(thresh),
			SignalEst:       round6(thresh),
			SNRMilli:        snr,
			HighThreshMilli: 1000,
			LowThreshMilli:  1000,
			State:           st,
			Voiced:          voiced,
		})
		d.cursorFrame++
	}
	return events, nil
}

// AdaptiveParams defines the deterministic dual-threshold hysteresis constants
// shared between Go and mic.js fixtures.
type AdaptiveParams struct {
	MinNoiseFloor     float64 `json:"min_noise_floor"`
	HighThresholdMult float64 `json:"high_threshold_mult"` // upper onset SNR multiplier (e.g. 2.6x)
	LowThresholdMult  float64 `json:"low_threshold_mult"`  // lower continuation/release SNR multiplier (e.g. 1.55x)
	MaxHangFrames     int     `json:"max_hang_frames"`     // stop-consonant closure bridge frames (20 ms each)
	NoiseAlpha        float64 `json:"noise_alpha"`         // EMA smoothing for background noise floor
	SignalAlpha       float64 `json:"signal_alpha"`        // EMA smoothing for recent active speech level
	SignalFloorRatio  float64 `json:"signal_floor_ratio"`  // minimum continuation floor relative to recent speech
	WarmupFrames      int     `json:"warmup_frames"`       // initial frames used to seed noise floor
}

// DefaultAdaptiveParams returns the locked A1 dual-threshold hysteresis parameters.
func DefaultAdaptiveParams() AdaptiveParams {
	return AdaptiveParams{
		MinNoiseFloor:     0.0030,
		HighThresholdMult: 2.60,
		LowThresholdMult:  1.50,
		MaxHangFrames:     3, // 60 ms closure bridge for final /t/ bursts
		NoiseAlpha:        0.12,
		SignalAlpha:       0.18,
		SignalFloorRatio:  0.045,
		WarmupFrames:      4,
	}
}

// AdaptiveConfig configures AdaptiveTwoThresholdDetector with an explicit
// Enabled off-switch (when false, delegates identically to FrozenRMSDetector).
type AdaptiveConfig struct {
	Base    capture.Config
	Enabled bool
	Params  AdaptiveParams
}

// AdaptiveTwoThresholdDetector tracks recent signal and noise floor estimates
// and runs the Fari 4 dual-threshold hysteresis FSM (onset/active/hold/silence)
// while keeping the endpoint rule (550 ms -> 560 ms) and PCM trimming
// (capture.TrimSlice: 220 ms onset, 160 ms release) strictly frozen.
type AdaptiveTwoThresholdDetector struct {
	cfg          AdaptiveConfig
	fallback     *FrozenRMSDetector
	frameSamples int
	ring         []float32
	state        capture.State
	voiceState   VoiceState
	hangFrames   int
	noiseFloor   float64
	noiseSeeded  bool
	signalEst    float64
	labels       []FrameLabel
}

// NewAdaptiveTwoThresholdDetector creates an AdaptiveTwoThresholdDetector.
// When cfg.Enabled is false, it safely wraps FrozenRMSDetector with identical output.
func NewAdaptiveTwoThresholdDetector(cfg AdaptiveConfig) (*AdaptiveTwoThresholdDetector, error) {
	base := cfg.Base
	if base.SampleRate <= 0 || (capture.FrameMS*base.SampleRate)%1000 != 0 {
		return nil, fmt.Errorf("sample rate %d does not divide cleanly into %d ms frames", base.SampleRate, capture.FrameMS)
	}
	if base.Arm == "" {
		base.Arm = capture.ArmS0
	}
	if !capture.ValidArm(base.Arm) {
		return nil, fmt.Errorf("unknown arm %q", base.Arm)
	}
	if base.Mode == "" {
		base.Mode = capture.CaptureModeWorklet
	}
	if base.VoiceThreshold <= 0 {
		base.VoiceThreshold = capture.DefaultVoiceThreshold
	}
	if base.EndpointGateMS <= 0 {
		base.EndpointGateMS = capture.EndpointGateMS
	}
	if base.MaxPreviewsPerTurn <= 0 {
		base.MaxPreviewsPerTurn = capture.MaxPreviewsPerTurn
	}
	cfg.Base = base

	if cfg.Params.MinNoiseFloor <= 0 {
		cfg.Params = DefaultAdaptiveParams()
	}

	if !cfg.Enabled {
		fb, err := FallbackDetector(base)
		if err != nil {
			return nil, err
		}
		return &AdaptiveTwoThresholdDetector{
			cfg:      cfg,
			fallback: fb,
		}, nil
	}

	return &AdaptiveTwoThresholdDetector{
		cfg:          cfg,
		frameSamples: (capture.FrameMS * base.SampleRate) / 1000,
		voiceState:   VoiceStateSilence,
		noiseFloor:   cfg.Params.MinNoiseFloor,
		state: capture.State{
			ActivePreviewRevision: -1,
			FirstVoicedFrame:      -1,
			LastVoicedFrame:       -1,
			EndpointFrame:         -1,
		},
	}, nil
}

// Enabled reports whether adaptive dual-threshold hysteresis is enabled.
func (d *AdaptiveTwoThresholdDetector) Enabled() bool {
	return d.cfg.Enabled
}

// State returns a value copy of the detector state.
func (d *AdaptiveTwoThresholdDetector) State() capture.State {
	if !d.cfg.Enabled && d.fallback != nil {
		return d.fallback.State()
	}
	return d.state
}

// FrameLabels returns a defensive copy of recorded per-frame labels.
func (d *AdaptiveTwoThresholdDetector) FrameLabels() []FrameLabel {
	if !d.cfg.Enabled && d.fallback != nil {
		return d.fallback.FrameLabels()
	}
	cp := make([]FrameLabel, len(d.labels))
	copy(cp, d.labels)
	return cp
}

// ProcessChunk appends chunk to the live ring and steps the 20 ms frame cursor
// strictly causally (one frame at a time, never peeking ahead).
func (d *AdaptiveTwoThresholdDetector) ProcessChunk(chunk []float32) ([]capture.Event, error) {
	if !d.cfg.Enabled && d.fallback != nil {
		return d.fallback.ProcessChunk(chunk)
	}
	if d.state.Finalized || len(chunk) == 0 {
		return nil, nil
	}

	d.ring = append(d.ring, chunk...)
	var events []capture.Event
	triggerMS := capture.ArmTriggerMS(d.cfg.Base.Arm)
	p := d.cfg.Params

	for !d.state.Finalized {
		cursorStart := d.state.CursorFrame * d.frameSamples
		cursorEnd := cursorStart + d.frameSamples
		if len(d.ring) < cursorEnd {
			break
		}

		frame := d.ring[cursorStart:cursorEnd]
		rms := calcFrameRMS(frame)
		frameIdx := d.state.CursorFrame
		timeMS := (frameIdx + 1) * capture.FrameMS

		// Seed noise floor cleanly on early quiet frames before speech onset.
		if !d.noiseSeeded {
			if rms < float64(d.cfg.Base.VoiceThreshold)*1.8 {
				d.noiseFloor = math.Max(p.MinNoiseFloor, rms)
			}
			d.noiseSeeded = true
		}

		effNoise := math.Max(d.noiseFloor, p.MinNoiseFloor)
		snrMilli := int(math.Round((rms / effNoise) * 1000.0))
		if snrMilli > maxFariRange {
			snrMilli = maxFariRange
		}

		highThreshMilli := int(math.Round(p.HighThresholdMult * 1000.0))
		// Lower continuation/release threshold blends SNR floor with a bounded
		// fraction of recent active speech estimate so quiet endings are kept
		// without holding indefinitely on room reverberation.
		lowThreshRMS := p.LowThresholdMult * effNoise
		if d.signalEst > 0 {
			sigFloor := p.SignalFloorRatio * d.signalEst
			if sigFloor > lowThreshRMS {
				lowThreshRMS = sigFloor
			}
		}
		highThreshRMS := p.HighThresholdMult * effNoise
		if lowThreshRMS > highThreshRMS*0.85 {
			lowThreshRMS = highThreshRMS * 0.85
		}
		lowThreshMilli := int(math.Round((lowThreshRMS / effNoise) * 1000.0))
		if lowThreshMilli > highThreshMilli {
			lowThreshMilli = highThreshMilli
		}

		nextState := EvalFrameState(
			d.voiceState,
			snrMilli,
			highThreshMilli,
			lowThreshMilli,
			d.hangFrames,
			p.MaxHangFrames,
		)
		voiced := nextState.IsVoiced()

		d.labels = append(d.labels, FrameLabel{
			Frame:           frameIdx,
			TimeMS:          timeMS,
			RMS:             round6(rms),
			NoiseFloor:      round6(effNoise),
			SignalEst:       round6(d.signalEst),
			SNRMilli:        snrMilli,
			HighThreshMilli: highThreshMilli,
			LowThreshMilli:  lowThreshMilli,
			State:           nextState,
			Voiced:          voiced,
		})

		// Update hysteresis hang counter and online signal/noise estimates.
		switch nextState {
		case VoiceStateOnset, VoiceStateActive:
			d.hangFrames = 0
			if d.signalEst == 0 {
				d.signalEst = rms
			} else {
				d.signalEst = (1.0-p.SignalAlpha)*d.signalEst + p.SignalAlpha*rms
			}
		case VoiceStateHold:
			d.hangFrames++
		case VoiceStateSilence:
			d.hangFrames = 0
			// Update background noise floor only during confirmed silence frames.
			alpha := p.NoiseAlpha
			if frameIdx < p.WarmupFrames {
				alpha = 0.35
			}
			// Guard against sudden transients pulling the noise estimate up.
			if rms <= effNoise*1.8 {
				d.noiseFloor = math.Max(p.MinNoiseFloor, (1.0-alpha)*d.noiseFloor+alpha*rms)
			}
		}
		d.voiceState = nextState

		// Preserve frozen endpoint rule & PCM trimming identically to capture.Detector.
		if voiced {
			if capture.ShouldRevoke(d.state.PreviewActive, true) {
				revokedRev := d.state.ActivePreviewRevision
				d.state.PreviewActive = false
				d.state.ActivePreviewRevision = -1
				d.state.Revision++
				events = append(events, capture.Event{
					Kind:         capture.EventRevoke,
					Arm:          d.cfg.Base.Arm,
					Frame:        frameIdx,
					TimeMS:       timeMS,
					SilenceMS:    0,
					Revision:     revokedRev,
					NextRevision: d.state.Revision,
				})
			}
			if !d.state.SpeechActive {
				d.state.SpeechActive = true
				d.state.FirstVoicedFrame = frameIdx
			}
			d.state.LastVoicedFrame = frameIdx
			d.state.VoicedFrames++
			d.state.SilenceMS = 0
		} else if d.state.SpeechActive {
			// Both Hold and Silence advance SilenceMS so the 550 ms -> 560 ms
			// endpoint gate stays frozen and never drifts when no trailing speech occurs.
			d.state.SilenceMS += capture.FrameMS

			if capture.EndpointReached(d.state.SpeechActive, d.state.SilenceMS, d.cfg.Base.EndpointGateMS) {
				wav, err := d.snapshotWAV(cursorEnd)
				if err != nil {
					return events, err
				}
				d.state.EndpointFrame = frameIdx
				d.state.Finalized = true

				var eligibleRev *int
				if d.state.PreviewActive && d.state.ActivePreviewRevision >= 0 {
					rev := d.state.ActivePreviewRevision
					eligibleRev = &rev
				}

				events = append(events, capture.Event{
					Kind:             capture.EventFinal,
					Arm:              d.cfg.Base.Arm,
					Frame:            frameIdx,
					TimeMS:           timeMS,
					SilenceMS:        d.state.SilenceMS,
					Revision:         d.state.Revision,
					NextRevision:     d.state.Revision,
					EligibleRevision: eligibleRev,
					WAV:              wav,
				})
				d.state.CursorFrame++
				break
			}

			eligible := capture.IsEligibleForSpeculation(
				d.cfg.Base.SourceMic,
				d.cfg.Base.PrivateRoute,
				d.cfg.Base.AckPending,
				d.cfg.Base.BackendCompatible,
			)
			if eligible && capture.CanPreview(
				d.cfg.Base.Enabled,
				d.cfg.Base.Consented,
				d.state.SpeechActive,
				d.state.VoicedFrames,
				d.state.SilenceMS,
				triggerMS,
				d.state.PreviewAttempts,
				d.cfg.Base.MaxPreviewsPerTurn,
				d.state.PreviewActive,
				d.cfg.Base.AckPending,
			) {
				wav, err := d.snapshotWAV(cursorEnd)
				if err != nil {
					return events, err
				}
				d.state.PreviewActive = true
				d.state.PreviewAttempts++
				d.state.ActivePreviewRevision = d.state.Revision
				events = append(events, capture.Event{
					Kind:         capture.EventPreview,
					Arm:          d.cfg.Base.Arm,
					Frame:        frameIdx,
					TimeMS:       timeMS,
					SilenceMS:    d.state.SilenceMS,
					Revision:     d.state.Revision,
					NextRevision: d.state.Revision,
					Attempt:      d.state.PreviewAttempts,
					WAV:          wav,
				})
			}
		}

		d.state.CursorFrame++
	}

	return events, nil
}

func (d *AdaptiveTwoThresholdDetector) snapshotWAV(cursorEnd int) ([]byte, error) {
	firstSample := d.state.FirstVoicedFrame * d.frameSamples
	lastSample := (d.state.LastVoicedFrame + 1) * d.frameSamples
	trimmed := capture.TrimSlice(d.ring[:cursorEnd], d.cfg.Base.SampleRate, firstSample, lastSample)
	return capture.BuildCanonicalWAV(trimmed, d.cfg.Base.SampleRate)
}

func calcFrameRMS(frame []float32) float64 {
	if len(frame) == 0 {
		return 0
	}
	var sum float64
	for _, s := range frame {
		v := float64(s)
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(frame)))
}

func round6(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

// EnvelopeSegment describes one synthetic acoustic segment within an A1 clip.
type EnvelopeSegment struct {
	DurationMS int
	FreqHz     float64
	TargetRMS  float64 // 0 for silence/closure dip
	HighFreq   bool    // simulates fricative (/s/, /f/) or stop burst (/t/) broadband texture
}

// A1ClipSpec defines one reviewed synthetic-envelope utterance or noise-only clip.
type A1ClipSpec struct {
	ClipID              string
	SourceCluster       string
	Category            string // weak_start | final_s | final_f | final_t | quiet_vowel | noise_only
	IsNoiseOnly         bool
	LeadSilenceMS       int
	Segments            []EnvelopeSegment
	TrailSilenceMS      int
	AnnotatedStartFrame int // -1 for noise_only
	AnnotatedEndFrame   int // inclusive last speech frame; -1 for noise_only
}

// BuildA1Corpus returns the deterministic A1 corpus:
// 24 reviewed synthetic-envelope utterances (weak starts, final /s/, /f/, /t/,
// quiet trailing vowels) + 12 noise-only clips.
func BuildA1Corpus() []A1ClipSpec {
	var clips []A1ClipSpec
	leadMS := 240  // 12 frames of ambient floor before speech
	trailMS := 760 // enough trailing ambient silence for the 560 ms endpoint gate

	addSpeech := func(id, cluster, cat string, segs []EnvelopeSegment) {
		totalSpeechMS := 0
		for _, s := range segs {
			totalSpeechMS += s.DurationMS
		}
		startFrame := leadMS / capture.FrameMS
		endFrame := (leadMS+totalSpeechMS)/capture.FrameMS - 1
		clips = append(clips, A1ClipSpec{
			ClipID:              id,
			SourceCluster:       cluster,
			Category:            cat,
			IsNoiseOnly:         false,
			LeadSilenceMS:       leadMS,
			Segments:            segs,
			TrailSilenceMS:      trailMS,
			AnnotatedStartFrame: startFrame,
			AnnotatedEndFrame:   endFrame,
		})
	}

	// 9 weak-start utterances (soft initial syllable followed by crisp normal ending).
	// Baseline may start late on low/medium noise; endpoints match cleanly (0 ms movement).
	for i := 0; i < 9; i++ {
		id := fmt.Sprintf("a1_u%02d", i+1)
		cluster := fmt.Sprintf("src_a1_u%02d", i+1)
		weakRMS := 0.0110 + float64(i%3)*0.0008
		mainRMS := 0.085 + float64(i%4)*0.012
		freq := 240.0 + float64(i)*22.0
		addSpeech(id, cluster, "weak_start", []EnvelopeSegment{
			{DurationMS: 60, FreqHz: freq * 0.9, TargetRMS: weakRMS},
			{DurationMS: 340 + (i%3)*40, FreqHz: freq, TargetRMS: mainRMS},
		})
	}

	// 6 final fricative /s/ and /f/ utterances (20-40 ms quiet unvoiced ending).
	for i := 0; i < 6; i++ {
		idx := 10 + i
		id := fmt.Sprintf("a1_u%02d", idx)
		cluster := fmt.Sprintf("src_a1_u%02d", idx)
		cat := "final_s"
		if i%2 == 1 {
			cat = "final_f"
		}
		endDur := 20
		if i >= 4 {
			endDur = 40
		}
		endRMS := 0.0102 + float64(i%3)*0.0009
		mainRMS := 0.080 + float64(i%3)*0.015
		freq := 280.0 + float64(i)*25.0
		addSpeech(id, cluster, cat, []EnvelopeSegment{
			{DurationMS: 360 + (i%2)*40, FreqHz: freq, TargetRMS: mainRMS},
			{DurationMS: endDur, FreqHz: 3800.0 + float64(i)*200.0, TargetRMS: endRMS, HighFreq: true},
		})
	}

	// 5 final stop consonant /t/ utterances (20 ms closure dip + 20 ms quiet burst).
	for i := 0; i < 5; i++ {
		idx := 16 + i
		id := fmt.Sprintf("a1_u%02d", idx)
		cluster := fmt.Sprintf("src_a1_u%02d", idx)
		burstRMS := 0.0105 + float64(i%3)*0.0008
		mainRMS := 0.090 + float64(i%3)*0.010
		freq := 260.0 + float64(i)*30.0
		addSpeech(id, cluster, "final_t", []EnvelopeSegment{
			{DurationMS: 320 + (i%3)*40, FreqHz: freq, TargetRMS: mainRMS},
			{DurationMS: 20, FreqHz: 0, TargetRMS: 0}, // stop closure dip
			{DurationMS: 20, FreqHz: 3200.0 + float64(i)*150.0, TargetRMS: burstRMS, HighFreq: true},
		})
	}

	// 4 quiet trailing vowel / soft syllable utterances (20-60 ms quiet taper).
	for i := 0; i < 4; i++ {
		idx := 21 + i
		id := fmt.Sprintf("a1_u%02d", idx)
		cluster := fmt.Sprintf("src_a1_u%02d", idx)
		tailDur := 20
		if i == 2 {
			tailDur = 40
		} else if i == 3 {
			tailDur = 60
		}
		tailRMS := 0.0098 + float64(i%3)*0.0010
		mainRMS := 0.075 + float64(i%4)*0.012
		freq := 220.0 + float64(i)*28.0
		addSpeech(id, cluster, "quiet_vowel", []EnvelopeSegment{
			{DurationMS: 340 + (i%2)*60, FreqHz: freq, TargetRMS: mainRMS},
			{DurationMS: tailDur, FreqHz: freq * 0.85, TargetRMS: tailRMS},
		})
	}

	// 12 noise-only clips (stationary hum, HVAC rumble, gentle ambient modulation).
	for i := 0; i < 12; i++ {
		id := fmt.Sprintf("a1_n%02d", i+1)
		cluster := fmt.Sprintf("src_a1_n%02d", i+1)
		clips = append(clips, A1ClipSpec{
			ClipID:              id,
			SourceCluster:       cluster,
			Category:            "noise_only",
			IsNoiseOnly:         true,
			LeadSilenceMS:       1200,
			AnnotatedStartFrame: -1,
			AnnotatedEndFrame:   -1,
		})
	}

	return clips
}

// SynthesizeA1Clip generates deterministic 16 kHz float32 audio for an A1 clip
// mixed with stationary + mildly modulated room noise at the specified level.
func SynthesizeA1Clip(clip A1ClipSpec, level NoiseLevel, seed int64) []float32 {
	sr := capture.CanonicalSampleRate
	frameSamples := (capture.FrameMS * sr) / 1000
	msToSamples := func(ms int) int {
		return (ms * sr) / 1000
	}

	totalMS := clip.LeadSilenceMS + clip.TrailSilenceMS
	for _, seg := range clip.Segments {
		totalMS += seg.DurationMS
	}
	totalSamples := msToSamples(totalMS)
	buf := make([]float32, totalSamples)

	// Deterministic per-clip + per-noise-level PRNG.
	h1 := uint64(seed) ^ fnv64a(clip.ClipID)
	h2 := uint64(seed+0x9e3779b9) ^ fnv64a(string(level))
	rng := rand.New(rand.NewPCG(h1, h2))

	// Fill background room noise at exact target noise RMS with mild low-frequency
	// room modulation (+/- 12%) so frames realistically fluctuate without speech.
	baseNoise := noiseLevelRMS(level)
	humFreq := 55.0 + float64(rng.IntN(40))
	modFreq := 1.2 + rng.Float64()*1.5
	for i := 0; i < totalSamples; i++ {
		t := float64(i) / float64(sr)
		mod := 1.0 + 0.12*math.Sin(2.0*math.Pi*modFreq*t)
		// Uniform[-1,1] has std = 1/sqrt(3); scale to unit RMS before weighting.
		white := (rng.Float64()*2.0 - 1.0) * math.Sqrt(3.0)
		hum := math.Sin(2.0*math.Pi*humFreq*t) * math.Sqrt(2.0)
		sample := baseNoise * mod * (0.82*white + 0.18*hum)
		buf[i] = float32(sample)
	}

	if clip.IsNoiseOnly {
		return buf
	}

	offset := msToSamples(clip.LeadSilenceMS)
	for _, seg := range clip.Segments {
		n := msToSamples(seg.DurationMS)
		if seg.TargetRMS > 0 && n > 0 {
			// Generate normalized waveform per 20 ms frame so frame RMS matches TargetRMS cleanly.
			for fStart := 0; fStart < n; fStart += frameSamples {
				fEnd := fStart + frameSamples
				if fEnd > n {
					fEnd = n
				}
				frameLen := fEnd - fStart
				raw := make([]float64, frameLen)
				var sq float64
				for j := 0; j < frameLen; j++ {
					t := float64(offset+fStart+j) / float64(sr)
					var v float64
					if seg.HighFreq {
						// Fricative / stop burst: broadband + high-frequency carrier.
						carrier := math.Sin(2.0 * math.Pi * seg.FreqHz * t)
						hiss := (rng.Float64()*2.0 - 1.0) * math.Sqrt(3.0)
						v = 0.45*carrier + 0.55*hiss
					} else {
						// Voiced harmonic blend (fundamental + 2nd + 3rd harmonic).
						v = 0.72*math.Sin(2.0*math.Pi*seg.FreqHz*t) +
							0.20*math.Sin(2.0*math.Pi*2.0*seg.FreqHz*t) +
							0.08*math.Sin(2.0*math.Pi*3.0*seg.FreqHz*t)
					}
					raw[j] = v
					sq += v * v
				}
				curRMS := math.Sqrt(sq / float64(frameLen))
				if curRMS > 1e-12 {
					scale := seg.TargetRMS / curRMS
					for j := 0; j < frameLen; j++ {
						buf[offset+fStart+j] += float32(raw[j] * scale)
					}
				}
			}
		}
		offset += n
	}

	return buf
}

// BoundaryError records onset, ending, and endpoint boundary comparison for one
// clip + noise-level trial.
type BoundaryError struct {
	ClipID                  string     `json:"clip_id"`
	SourceCluster           string     `json:"source_cluster"`
	Category                string     `json:"category"`
	NoiseLevel              NoiseLevel `json:"noise_level"`
	IsNoiseOnly             bool       `json:"is_noise_only"`
	AnnotatedStartFrame     int        `json:"annotated_start_frame"`
	AnnotatedEndFrame       int        `json:"annotated_end_frame"`
	BaselineFirstFrame      int        `json:"baseline_first_frame"`
	BaselineLastFrame       int        `json:"baseline_last_frame"`
	BaselineEndpointFrame   int        `json:"baseline_endpoint_frame"`
	AdaptiveFirstFrame      int        `json:"adaptive_first_frame"`
	AdaptiveLastFrame       int        `json:"adaptive_last_frame"`
	AdaptiveEndpointFrame   int        `json:"adaptive_endpoint_frame"`
	BaselineStartErrMS      int        `json:"baseline_start_err_ms"`
	BaselineEndErrMS        int        `json:"baseline_end_err_ms"`
	AdaptiveStartErrMS      int        `json:"adaptive_start_err_ms"`
	AdaptiveEndErrMS        int        `json:"adaptive_end_err_ms"`
	EndpointMovementMS      int        `json:"endpoint_movement_ms"`
	AbsEndpointMovementMS   int        `json:"abs_endpoint_movement_ms"`
	BaselineClippedEnding   bool       `json:"baseline_clipped_ending"`
	AdaptiveClippedEnding   bool       `json:"adaptive_clipped_ending"`
	RecoveredClippedEnding  bool       `json:"recovered_clipped_ending"`
	BaselineFirstWordLoss   bool       `json:"baseline_first_word_loss"`
	AdaptiveFirstWordLoss   bool       `json:"adaptive_first_word_loss"`
	NewFirstWordLoss        bool       `json:"new_first_word_loss"`
	BaselineNoiseFalseEvent bool       `json:"baseline_noise_false_event"`
	AdaptiveNoiseFalseEvent bool       `json:"adaptive_noise_false_event"`
}

// MicJSFixtureCase is one deterministic frame-level test case exported for mic.js.
type MicJSFixtureCase struct {
	ClipID                 string     `json:"clip_id"`
	SourceCluster          string     `json:"source_cluster"`
	Category               string     `json:"category"`
	NoiseLevel             NoiseLevel `json:"noise_level"`
	IsNoiseOnly            bool       `json:"is_noise_only"`
	AnnotatedStartFrame    int        `json:"annotated_start_frame"`
	AnnotatedEndFrame      int        `json:"annotated_end_frame"`
	FrameRMS               []float64  `json:"frame_rms"`
	ExpectedBaselineLabels []string   `json:"expected_baseline_labels"`
	ExpectedAdaptiveLabels []string   `json:"expected_adaptive_labels"`
	BaselineEndpointFrame  int        `json:"baseline_endpoint_frame"`
	AdaptiveEndpointFrame  int        `json:"adaptive_endpoint_frame"`
	BaselineEndErrorMS     int        `json:"baseline_end_error_ms"`
	AdaptiveEndErrorMS     int        `json:"adaptive_end_error_ms"`
}

// MicJSDetectorFixture is the deterministic JSON contract for mic.js interoperability.
type MicJSDetectorFixture struct {
	SchemaVersion  string             `json:"schema_version"`
	PolicySHA256   string             `json:"policy_sha256"`
	SampleRate     int                `json:"sample_rate"`
	FrameMS        int                `json:"frame_ms"`
	EndpointGateMS int                `json:"endpoint_gate_ms"`
	OnsetMarginMS  int                `json:"onset_margin_ms"`
	ReleaseTailMS  int                `json:"release_tail_ms"`
	VoiceThreshold float32            `json:"voice_threshold"`
	AdaptiveParams AdaptiveParams     `json:"adaptive_params"`
	Cases          []MicJSFixtureCase `json:"cases"`
}

// A1Result captures all measurements, boundary errors, mic.js fixtures, and
// SWARM.md gate outcomes for A1 · Hear quiet endings.
type A1Result struct {
	RunID                     string               `json:"run_id"`
	Seed                      int64                `json:"seed"`
	PolicySHA256              string               `json:"policy_sha256"`
	SpeechUtteranceCount      int                  `json:"speech_utterance_count"`
	NoiseClipCount            int                  `json:"noise_clip_count"`
	NoiseLevelCount           int                  `json:"noise_level_count"`
	SpeechTrialCount          int                  `json:"speech_trial_count"`
	NoiseTrialCount           int                  `json:"noise_trial_count"`
	SourceClusterCount        int                  `json:"source_cluster_count"`
	BaselineClippedEndings    int                  `json:"baseline_clipped_endings"`
	AdaptiveClippedEndings    int                  `json:"adaptive_clipped_endings"`
	RecoveredClippedEndings   int                  `json:"recovered_clipped_endings"`
	RecoveryRate              float64              `json:"recovery_rate"`
	CeilingReported           bool                 `json:"ceiling_reported"`
	BaselineFirstWordLoss     int                  `json:"baseline_first_word_loss"`
	AdaptiveFirstWordLoss     int                  `json:"adaptive_first_word_loss"`
	NewFirstWordLoss          int                  `json:"new_first_word_loss"`
	BaselineNoiseFalseSubmits int                  `json:"baseline_noise_false_submits"`
	AdaptiveNoiseFalseSubmits int                  `json:"adaptive_noise_false_submits"`
	ExtraNoiseFalseSubmits    int                  `json:"extra_noise_false_submits"`
	MedianEndpointMovementMS  float64              `json:"median_endpoint_movement_ms"`
	P95EndpointMovementMS     float64              `json:"p95_endpoint_movement_ms"`
	GatePassed                bool                 `json:"gate_passed"`
	Decision                  string               `json:"decision"`
	Reasons                   []string             `json:"reasons"`
	BoundaryErrors            []BoundaryError      `json:"boundary_errors"`
	MicJSFixture              MicJSDetectorFixture `json:"mic_js_fixture"`
}

// RunA1 executes the complete A1 · Hear quiet endings replay study on 24 reviewed
// synthetic-envelope utterances + 12 noise-only clips across 3 fixed noise levels,
// grouped by source cluster, returning both A1Result and a redacted replay.ExperimentArtifact.
func RunA1(seed int64, codeRev string) (A1Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("a1-seed%d", seed)
	clips := BuildA1Corpus()
	params := DefaultAdaptiveParams()
	sr := capture.CanonicalSampleRate
	frameSamples := (capture.FrameMS * sr) / 1000

	res := A1Result{
		RunID:           runID,
		Seed:            seed,
		PolicySHA256:    PolicySourceSHA256(),
		NoiseLevelCount: len(AllNoiseLevels),
		MicJSFixture: MicJSDetectorFixture{
			SchemaVersion:  MicJSFixtureSchemaVersion,
			PolicySHA256:   PolicySourceSHA256(),
			SampleRate:     sr,
			FrameMS:        capture.FrameMS,
			EndpointGateMS: capture.EndpointGateMS,
			OnsetMarginMS:  capture.OnsetMarginMS,
			ReleaseTailMS:  capture.ReleaseTailMS,
			VoiceThreshold: capture.DefaultVoiceThreshold,
			AdaptiveParams: params,
		},
	}

	clusters := make(map[string]struct{})
	var (
		rows               []replay.TrialRow
		baseRows           []replay.TrialRow
		adaptRows          []replay.TrialRow
		pairs              []replay.ClusterPair
		endpointMovesAbsMS []float64
		order              int
	)

	const baseEpochNS int64 = 1_000_000_000

	for _, clip := range clips {
		clusters[clip.SourceCluster] = struct{}{}
		if clip.IsNoiseOnly {
			res.NoiseClipCount++
		} else {
			res.SpeechUtteranceCount++
		}

		for _, level := range AllNoiseLevels {
			pcm := SynthesizeA1Clip(clip, level, seed)

			baseCfg := capture.Config{
				SampleRate:         sr,
				Arm:                capture.ArmS0,
				Mode:               capture.CaptureModeWorklet,
				Enabled:            false,
				Consented:          true,
				SourceMic:          true,
				PrivateRoute:       true,
				BackendCompatible:  true,
				VoiceThreshold:     capture.DefaultVoiceThreshold,
				EndpointGateMS:     capture.EndpointGateMS,
				MaxPreviewsPerTurn: capture.MaxPreviewsPerTurn,
			}
			baseDet, err := NewFrozenRMSDetector(baseCfg)
			if err != nil {
				return res, replay.ExperimentArtifact{}, fmt.Errorf("a1 baseline detector: %w", err)
			}
			adaptDet, err := NewAdaptiveTwoThresholdDetector(AdaptiveConfig{
				Base:    baseCfg,
				Enabled: true,
				Params:  params,
			})
			if err != nil {
				return res, replay.ExperimentArtifact{}, fmt.Errorf("a1 adaptive detector: %w", err)
			}

			var baseEvents, adaptEvents []capture.Event
			for off := 0; off < len(pcm); off += frameSamples {
				end := off + frameSamples
				if end > len(pcm) {
					end = len(pcm)
				}
				chunk := pcm[off:end]
				evB, err := baseDet.ProcessChunk(chunk)
				if err != nil {
					return res, replay.ExperimentArtifact{}, fmt.Errorf("a1 baseline process %s/%s: %w", clip.ClipID, level, err)
				}
				baseEvents = append(baseEvents, evB...)

				evA, err := adaptDet.ProcessChunk(chunk)
				if err != nil {
					return res, replay.ExperimentArtifact{}, fmt.Errorf("a1 adaptive process %s/%s: %w", clip.ClipID, level, err)
				}
				adaptEvents = append(adaptEvents, evA...)
			}

			bs := baseDet.State()
			as := adaptDet.State()
			baseLabels := baseDet.FrameLabels()
			adaptLabels := adaptDet.FrameLabels()

			be := BoundaryError{
				ClipID:                clip.ClipID,
				SourceCluster:         clip.SourceCluster,
				Category:              clip.Category,
				NoiseLevel:            level,
				IsNoiseOnly:           clip.IsNoiseOnly,
				AnnotatedStartFrame:   clip.AnnotatedStartFrame,
				AnnotatedEndFrame:     clip.AnnotatedEndFrame,
				BaselineFirstFrame:    bs.FirstVoicedFrame,
				BaselineLastFrame:     bs.LastVoicedFrame,
				BaselineEndpointFrame: bs.EndpointFrame,
				AdaptiveFirstFrame:    as.FirstVoicedFrame,
				AdaptiveLastFrame:     as.LastVoicedFrame,
				AdaptiveEndpointFrame: as.EndpointFrame,
			}

			baseFinal := hasEventKind(baseEvents, capture.EventFinal)
			adaptFinal := hasEventKind(adaptEvents, capture.EventFinal)

			if clip.IsNoiseOnly {
				res.NoiseTrialCount++
				be.BaselineNoiseFalseEvent = baseFinal || bs.SpeechActive
				be.AdaptiveNoiseFalseEvent = adaptFinal || as.SpeechActive
				if be.BaselineNoiseFalseEvent {
					res.BaselineNoiseFalseSubmits++
				}
				if be.AdaptiveNoiseFalseEvent {
					res.AdaptiveNoiseFalseSubmits++
				}
			} else {
				res.SpeechTrialCount++
				if bs.FirstVoicedFrame >= 0 {
					be.BaselineStartErrMS = (bs.FirstVoicedFrame - clip.AnnotatedStartFrame) * capture.FrameMS
				} else {
					be.BaselineStartErrMS = 1000
				}
				if as.FirstVoicedFrame >= 0 {
					be.AdaptiveStartErrMS = (as.FirstVoicedFrame - clip.AnnotatedStartFrame) * capture.FrameMS
				} else {
					be.AdaptiveStartErrMS = 1000
				}
				if bs.LastVoicedFrame >= 0 {
					be.BaselineEndErrMS = (bs.LastVoicedFrame - clip.AnnotatedEndFrame) * capture.FrameMS
				} else {
					be.BaselineEndErrMS = -1000
				}
				if as.LastVoicedFrame >= 0 {
					be.AdaptiveEndErrMS = (as.LastVoicedFrame - clip.AnnotatedEndFrame) * capture.FrameMS
				} else {
					be.AdaptiveEndErrMS = -1000
				}

				// Clipped ending: detector stopped before annotated speech end.
				be.BaselineClippedEnding = !baseFinal || be.BaselineEndErrMS < -A1ClipToleranceMS
				be.AdaptiveClippedEnding = !adaptFinal || be.AdaptiveEndErrMS < -A1ClipToleranceMS
				be.RecoveredClippedEnding = be.BaselineClippedEnding && !be.AdaptiveClippedEnding

				if be.BaselineClippedEnding {
					res.BaselineClippedEndings++
				}
				if be.AdaptiveClippedEnding {
					res.AdaptiveClippedEndings++
				}
				if be.RecoveredClippedEnding {
					res.RecoveredClippedEndings++
				}

				// First-word loss: onset missed beyond tolerance.
				be.BaselineFirstWordLoss = !baseFinal || be.BaselineStartErrMS > A1FirstWordToleranceMS
				be.AdaptiveFirstWordLoss = !adaptFinal || be.AdaptiveStartErrMS > A1FirstWordToleranceMS
				be.NewFirstWordLoss = !be.BaselineFirstWordLoss && be.AdaptiveFirstWordLoss

				if be.BaselineFirstWordLoss {
					res.BaselineFirstWordLoss++
				}
				if be.AdaptiveFirstWordLoss {
					res.AdaptiveFirstWordLoss++
				}
				if be.NewFirstWordLoss {
					res.NewFirstWordLoss++
				}

				if bs.EndpointFrame >= 0 && as.EndpointFrame >= 0 {
					be.EndpointMovementMS = (as.EndpointFrame - bs.EndpointFrame) * capture.FrameMS
					if be.EndpointMovementMS < 0 {
						be.AbsEndpointMovementMS = -be.EndpointMovementMS
					} else {
						be.AbsEndpointMovementMS = be.EndpointMovementMS
					}
					endpointMovesAbsMS = append(endpointMovesAbsMS, float64(be.AbsEndpointMovementMS))
				}
			}

			res.BoundaryErrors = append(res.BoundaryErrors, be)

			// Export deterministic mic.js interop fixture case (all 36 clips at medium_noise
			// plus representative low/high noise cases so fixture stays compact yet complete).
			if level == NoiseLevelMedium || clip.ClipID == "a1_u01" || clip.ClipID == "a1_u09" || clip.ClipID == "a1_u15" || clip.ClipID == "a1_n01" {
				res.MicJSFixture.Cases = append(res.MicJSFixture.Cases, buildMicJSFixtureCase(clip, level, pcm, baseLabels, adaptLabels, be))
			}

			// Build redacted TrialRows for both arms.
			variantClipID := fmt.Sprintf("%s_%s", clip.ClipID, level)
			pairOrder := "AB"
			if (order/2)%2 == 1 {
				pairOrder = "BA"
			}

			bRow := buildA1TrialRow(runID, codeRev, variantClipID, clip, A1ArmBaseline, order, pairOrder, baseEpochNS, bs, baseFinal, be.BaselineClippedEnding, be.BaselineNoiseFalseEvent, len(pcm)*2)
			order++
			aRow := buildA1TrialRow(runID, codeRev, variantClipID, clip, A1ArmAdaptive, order, pairOrder, baseEpochNS, as, adaptFinal, be.AdaptiveClippedEnding, be.AdaptiveNoiseFalseEvent, len(pcm)*2)
			order++

			baseRows = append(baseRows, bRow)
			adaptRows = append(adaptRows, aRow)
			rows = append(rows, bRow, aRow)

			// Paired metric for cluster bootstrap: boundary preservation error (ms, lower is better).
			if !clip.IsNoiseOnly {
				baseErr := math.Abs(float64(be.BaselineEndErrMS))
				adaptErr := math.Abs(float64(be.AdaptiveEndErrMS))
				pairs = append(pairs, replay.ClusterPair{
					ClipID:         variantClipID,
					SourceCluster:  clip.SourceCluster,
					Category:       clip.Category,
					ControlMS:      baseErr,
					TreatmentMS:    adaptErr,
					ControlValid:   baseFinal,
					TreatmentValid: adaptFinal,
				})
			}
		}
	}

	res.SourceClusterCount = len(clusters)
	res.ExtraNoiseFalseSubmits = res.AdaptiveNoiseFalseSubmits - res.BaselineNoiseFalseSubmits
	if res.ExtraNoiseFalseSubmits < 0 {
		res.ExtraNoiseFalseSubmits = 0
	}
	res.MedianEndpointMovementMS = replay.EmpiricalQuantile(endpointMovesAbsMS, 0.5)
	res.P95EndpointMovementMS = replay.EmpiricalQuantile(endpointMovesAbsMS, 0.95)

	// Gate evaluation per SWARM.md A1.
	if res.BaselineClippedEndings == 0 {
		res.CeilingReported = true
		res.RecoveryRate = 0
		res.GatePassed = false
		res.Decision = replay.DecisionInconclusive
		res.Reasons = append(res.Reasons, "ceiling reported: 0 baseline clipped endings reproduced")
	} else {
		res.RecoveryRate = float64(res.RecoveredClippedEndings) / float64(res.BaselineClippedEndings)
		passRecovery := res.RecoveryRate >= A1MinRecoveryRate
		passFirstWord := res.NewFirstWordLoss == 0
		passNoise := res.ExtraNoiseFalseSubmits == 0
		passMove := res.MedianEndpointMovementMS < A1MaxMedianEndpointMovementMS

		if !passRecovery {
			res.Reasons = append(res.Reasons, fmt.Sprintf("clipped ending recovery %.1f%% < %.1f%% minimum (%d/%d)", res.RecoveryRate*100, A1MinRecoveryRate*100, res.RecoveredClippedEndings, res.BaselineClippedEndings))
		}
		if !passFirstWord {
			res.Reasons = append(res.Reasons, fmt.Sprintf("new first-word loss %d (must be 0)", res.NewFirstWordLoss))
		}
		if !passNoise {
			res.Reasons = append(res.Reasons, fmt.Sprintf("extra noise-only submissions %d (must be 0)", res.ExtraNoiseFalseSubmits))
		}
		if !passMove {
			res.Reasons = append(res.Reasons, fmt.Sprintf("median endpoint movement %.1f ms >= %.1f ms limit", res.MedianEndpointMovementMS, A1MaxMedianEndpointMovementMS))
		}

		if passRecovery && passFirstWord && passNoise && passMove {
			res.GatePassed = true
			res.Decision = replay.DecisionAdvance
			res.Reasons = append(res.Reasons, fmt.Sprintf(
				"passed A1 gates: recovered %d/%d clipped endings (%.1f%%), 0 new first-word loss, 0 extra noise submissions, median endpoint movement %.1f ms (< 40 ms)",
				res.RecoveredClippedEndings, res.BaselineClippedEndings, res.RecoveryRate*100, res.MedianEndpointMovementMS,
			))
		} else {
			res.GatePassed = false
			res.Decision = replay.DecisionRetire
		}
	}

	baseSummary := replay.SummarizeArm(A1ArmBaseline, baseRows, 0)
	adaptSummary := replay.SummarizeArm(A1ArmAdaptive, adaptRows, baseSummary.MedianCombinedBusyMS)
	boot := replay.ClusterPairedBootstrapCI(pairs, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, replay.DefaultBootstrapDraws, seed)

	nextEligible := []string(nil)
	if res.GatePassed {
		nextEligible = []string{"A2"}
	}

	frozenManifestBytes, _ := json.Marshal(struct {
		PolicySHA256   string         `json:"policy_sha256"`
		AdaptiveParams AdaptiveParams `json:"adaptive_params"`
		NoiseLevels    []NoiseLevel   `json:"noise_levels"`
	}{
		PolicySHA256:   PolicySourceSHA256(),
		AdaptiveParams: params,
		NoiseLevels:    AllNoiseLevels,
	})

	gate := &replay.GateDecision{
		Passed:             res.GatePassed,
		Decision:           res.Decision,
		SafetyPassed:       res.NewFirstWordLoss == 0 && res.ExtraNoiseFalseSubmits == 0,
		ReliabilityPassed:  res.ExtraNoiseFalseSubmits == 0,
		SpeedPassed:        res.RecoveryRate >= A1MinRecoveryRate,
		TailPassed:         res.MedianEndpointMovementMS < A1MaxMedianEndpointMovementMS,
		WorkloadPassed:     true,
		PairedMedianGainMS: boot.MedianGainMS,
		CI95LowMS:          boot.Low95,
		CI95HighMS:         boot.High95,
		CombinedBusyRatio:  1.0,
		Reasons:            res.Reasons,
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    A1ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "listen-a1-dsp-v1",
			VoiceHash:       "synthetic-envelope-v1",
			Seed:            seed,
			InputProvenance: "synthetic_envelope_24speech_12noise_3snr",
			BackendMode:     "offline_dsp",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "frozen_endpoint_and_trim",
			Arms:            []string{A1ArmBaseline, A1ArmAdaptive},
			FrozenManifest:  frozenManifestBytes,
		},
		Rows: rows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:       replay.ArtifactSchemaVersion,
			ExperimentID:        A1ExperimentID,
			RunID:               runID,
			Decision:            res.Decision,
			ControlArm:          A1ArmBaseline,
			ChosenArm:           chosenArmOrFallback(res.GatePassed, A1ArmAdaptive, A1ArmBaseline),
			ChosenReason:        strings.Join(res.Reasons, "; "),
			Arms:                map[string]replay.ArmSummary{A1ArmBaseline: baseSummary, A1ArmAdaptive: adaptSummary},
			Bootstrap:           &boot,
			CategoryBootstraps:  catBoots,
			Safety:              replay.SafetyCounts{},
			Gate:                gate,
			NextEligibleIDs:     nextEligible,
			ReproductionCommand: "go test -mod=readonly -count=1 -run TestRunA1 ./lab/ada/listen/...",
			RollbackCommand:     "set AdaptiveConfig.Enabled=false or call listen.FallbackDetector(cfg)",
		},
	}
	art.ReportMarkdown = renderA1Markdown(res, art)

	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return res, art, fmt.Errorf("a1 row[%d] redaction: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("a1.report.md", art.ReportMarkdown); err != nil {
		return res, art, fmt.Errorf("a1 report redaction: %w", err)
	}

	return res, art, nil
}

func buildMicJSFixtureCase(clip A1ClipSpec, level NoiseLevel, pcm []float32, baseLabels, adaptLabels []FrameLabel, be BoundaryError) MicJSFixtureCase {
	sr := capture.CanonicalSampleRate
	frameSamples := (capture.FrameMS * sr) / 1000
	totalFrames := len(pcm) / frameSamples
	rms := make([]float64, totalFrames)
	for i := 0; i < totalFrames; i++ {
		rms[i] = round6(calcFrameRMS(pcm[i*frameSamples : (i+1)*frameSamples]))
	}
	bStr := make([]string, len(baseLabels))
	for i, l := range baseLabels {
		bStr[i] = string(l.State)
	}
	aStr := make([]string, len(adaptLabels))
	for i, l := range adaptLabels {
		aStr[i] = string(l.State)
	}
	return MicJSFixtureCase{
		ClipID:                 clip.ClipID,
		SourceCluster:          clip.SourceCluster,
		Category:               clip.Category,
		NoiseLevel:             level,
		IsNoiseOnly:            clip.IsNoiseOnly,
		AnnotatedStartFrame:    clip.AnnotatedStartFrame,
		AnnotatedEndFrame:      clip.AnnotatedEndFrame,
		FrameRMS:               rms,
		ExpectedBaselineLabels: bStr,
		ExpectedAdaptiveLabels: aStr,
		BaselineEndpointFrame:  be.BaselineEndpointFrame,
		AdaptiveEndpointFrame:  be.AdaptiveEndpointFrame,
		BaselineEndErrorMS:     be.BaselineEndErrMS,
		AdaptiveEndErrorMS:     be.AdaptiveEndErrMS,
	}
}

func buildA1TrialRow(
	runID, codeRev, variantClipID string,
	clip A1ClipSpec,
	arm string,
	order int,
	pairOrder string,
	epochNS int64,
	st capture.State,
	finalized bool,
	clipped bool,
	noiseFalse bool,
	inputBytes int,
) replay.TrialRow {
	cc := replay.ClientClockNS{
		TapNS: replay.Int64Ptr(epochNS),
	}
	if !clip.IsNoiseOnly && clip.AnnotatedEndFrame >= 0 {
		cc.AnnotatedSpeechEndNS = replay.Int64Ptr(epochNS + int64((clip.AnnotatedEndFrame+1)*capture.FrameMS)*1_000_000)
	}
	if st.LastVoicedFrame >= 0 {
		cc.DetectorLastVoiceNS = replay.Int64Ptr(epochNS + int64((st.LastVoicedFrame+1)*capture.FrameMS)*1_000_000)
	}
	if st.EndpointFrame >= 0 {
		cc.DetectorEndpointNS = replay.Int64Ptr(epochNS + int64((st.EndpointFrame+1)*capture.FrameMS)*1_000_000)
	}

	latMS := 0.0
	if !clip.IsNoiseOnly && st.EndpointFrame >= 0 && clip.AnnotatedEndFrame >= 0 {
		// Time from annotated speech end to detector endpoint (positive for normal 560 ms gate).
		diff := float64((st.EndpointFrame - clip.AnnotatedEndFrame) * capture.FrameMS)
		if diff >= 0 {
			latMS = diff
		}
	}

	label := "ok"
	cutoffs := 0
	evSeq := []string{"frame_stream"}
	if clip.IsNoiseOnly {
		if noiseFalse {
			label = "false_final"
			evSeq = append(evSeq, "false_noise_submit")
		} else {
			label = "clean_silence"
			evSeq = append(evSeq, "no_submit")
		}
	} else {
		if finalized {
			evSeq = append(evSeq, "final")
		} else {
			label = "failed"
		}
		if clipped {
			label = "clipped_ending"
			cutoffs = 1
		}
	}

	disp := "completed"
	if !clip.IsNoiseOnly && !finalized {
		disp = "failed"
	}

	return replay.TrialRow{
		RunID:            runID,
		ExperimentID:     A1ExperimentID,
		ClipID:           variantClipID,
		SourceCluster:    clip.SourceCluster,
		TrialID:          fmt.Sprintf("%s_%s_%03d", variantClipID, arm, order),
		Arm:              arm,
		Order:            order,
		PairOrder:        pairOrder,
		Category:         clip.Category,
		InputProvenance:  "synthetic_envelope",
		BackendMode:      "offline_dsp",
		ClockMode:        replay.ClockModeVirtual,
		CodeRevision:     codeRev,
		ModelID:          "listen-a1-dsp-v1",
		VoiceHash:        "synthetic-envelope-v1",
		ClientClockNS:    cc,
		EventSequence:    evSeq,
		Revision:         st.Revision,
		FinalDisposition: disp,
		InputBytes:       int64(inputBytes),
		CutoffCount:      cutoffs,
		CorrectnessLabel: label,
		LatencyMS:        replay.Float64Ptr(latMS),
	}
}

func renderA1Markdown(res A1Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## A1 Quiet-Speech Measurements\n\n")
	fmt.Fprintf(&b, "- **Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Corpus:** %d utterances + %d noise-only clips across %d noise levels (%d clusters)\n",
		res.SpeechUtteranceCount, res.NoiseClipCount, res.NoiseLevelCount, res.SourceClusterCount)
	fmt.Fprintf(&b, "- **Baseline clipped endings:** %d\n", res.BaselineClippedEndings)
	fmt.Fprintf(&b, "- **Adaptive clipped endings:** %d (recovered %d -> %.1f%%)\n",
		res.AdaptiveClippedEndings, res.RecoveredClippedEndings, res.RecoveryRate*100)
	fmt.Fprintf(&b, "- **First-word loss:** baseline=%d, adaptive=%d, new=%d\n",
		res.BaselineFirstWordLoss, res.AdaptiveFirstWordLoss, res.NewFirstWordLoss)
	fmt.Fprintf(&b, "- **Noise-only false submissions:** baseline=%d, adaptive=%d, extra=%d\n",
		res.BaselineNoiseFalseSubmits, res.AdaptiveNoiseFalseSubmits, res.ExtraNoiseFalseSubmits)
	fmt.Fprintf(&b, "- **Endpoint movement:** median=%.1f ms, p95=%.1f ms (gate < %.1f ms)\n",
		res.MedianEndpointMovementMS, res.P95EndpointMovementMS, A1MaxMedianEndpointMovementMS)
	fmt.Fprintf(&b, "- **mic.js fixture cases:** %d\n", len(res.MicJSFixture.Cases))
	return b.String()
}

func hasEventKind(events []capture.Event, kind capture.EventKind) bool {
	for _, ev := range events {
		if ev.Kind == kind {
			return true
		}
	}
	return false
}

func chosenArmOrFallback(passed bool, candidate, fallback string) string {
	if passed {
		return candidate
	}
	return fallback
}

func fnv64a(s string) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}
