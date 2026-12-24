package capture

import (
	"fmt"
	"math"
)

const (
	// FrameMS is the fixed detector analysis frame duration in milliseconds (20 ms).
	FrameMS = 20
	// EndpointGateMS is the automatic silence endpoint threshold (550 ms -> fires at 560 ms on 20 ms grid).
	EndpointGateMS = 550
	// MinVoicedFrames is the minimum accumulated voiced frames required before speculative preview (5).
	MinVoicedFrames = 5
	// MaxPreviewsPerTurn is the maximum number of speculative preview attempts per user turn (2).
	MaxPreviewsPerTurn = 2
	// DefaultVoiceThreshold is the default frame RMS threshold for speech activity.
	DefaultVoiceThreshold float32 = 0.015
)

// Arm identifies an Ada 07 experiment condition.
type Arm string

const (
	ArmS0   Arm = "S0"
	ArmR300 Arm = "R300"
	ArmR400 Arm = "R400"
	ArmP300 Arm = "P300"
	ArmP400 Arm = "P400"
)

// AllArms lists the five Ada 07 experiment arms in canonical order.
var AllArms = []Arm{ArmS0, ArmR300, ArmR400, ArmP300, ArmP400}

// ValidArm reports whether arm is one of the five Ada 07 arms.
func ValidArm(arm Arm) bool {
	switch arm {
	case ArmS0, ArmR300, ArmR400, ArmP300, ArmP400:
		return true
	default:
		return false
	}
}

// ArmTriggerMS returns the speculative silence trigger in milliseconds for arm (0 for S0).
func ArmTriggerMS(arm Arm) int {
	switch arm {
	case ArmR300, ArmP300:
		return 300
	case ArmR400, ArmP400:
		return 400
	default:
		return 0
	}
}

// CaptureMode distinguishes 20 ms aligned AudioWorklet capture from oversized ScriptProcessor fallback callbacks.
type CaptureMode string

const (
	CaptureModeWorklet         CaptureMode = "audio_worklet"
	CaptureModeScriptProcessor CaptureMode = "script_processor"
)

// EventKind identifies a deterministic detector event.
type EventKind string

const (
	EventPreview EventKind = "preview"
	EventRevoke  EventKind = "revoke"
	EventFinal   EventKind = "final"
)

// Event is an immutable deterministic output emitted by Detector at a specific 20 ms frame cursor.
type Event struct {
	Kind             EventKind
	Arm              Arm
	Frame            int    // 0-based frame index at which the event fired
	TimeMS           int    // cursor time at end of Frame: (Frame + 1) * FrameMS
	SilenceMS        int    // accumulated silence at decision time
	Revision         int    // preview revision, revoked revision, or current turn revision on final
	NextRevision     int    // new revision after EventRevoke (equals Revision on other events)
	EligibleRevision *int   // on EventFinal: pointer to eligible preview revision, or nil if revoked/unpreviewed
	Attempt          int    // 1-based preview attempt number on EventPreview
	WAV              []byte // canonical 16 kHz mono PCM16 WAV on EventPreview and EventFinal
}

// Config configures a Detector instance.
type Config struct {
	SampleRate         int
	Arm                Arm
	Mode               CaptureMode
	Enabled            bool
	Consented          bool
	SourceMic          bool
	PrivateRoute       bool
	AckPending         bool
	BackendCompatible  bool
	VoiceThreshold     float32
	EndpointGateMS     int
	MaxPreviewsPerTurn int
}

// State is a value snapshot of the Detector's live state.
type State struct {
	Revision              int
	PreviewAttempts       int
	ActivePreviewRevision int
	PreviewActive         bool
	SpeechActive          bool
	VoicedFrames          int
	SilenceMS             int
	FirstVoicedFrame      int
	LastVoicedFrame       int
	EndpointFrame         int
	CursorFrame           int
	Finalized             bool
}

// Detector implements the Ada 07 20 ms frame-cursor detector.
// It uses the frame cursor (never callback array length) for decision timing
// and never peeks ahead at future samples within an oversized callback chunk.
type Detector struct {
	cfg          Config
	frameSamples int
	ring         []float32
	state        State
}

// NewDetector creates a Detector after validating sample rate and arm configuration.
func NewDetector(cfg Config) (*Detector, error) {
	if cfg.SampleRate <= 0 || (FrameMS*cfg.SampleRate)%1000 != 0 {
		return nil, fmt.Errorf("sample rate %d does not divide cleanly into %d ms frames", cfg.SampleRate, FrameMS)
	}
	if cfg.Arm == "" {
		cfg.Arm = ArmS0
	}
	if !ValidArm(cfg.Arm) {
		return nil, fmt.Errorf("unknown arm %q", cfg.Arm)
	}
	if cfg.Mode == "" {
		cfg.Mode = CaptureModeWorklet
	}
	if cfg.VoiceThreshold <= 0 {
		cfg.VoiceThreshold = DefaultVoiceThreshold
	}
	if cfg.EndpointGateMS <= 0 {
		cfg.EndpointGateMS = EndpointGateMS
	}
	if cfg.MaxPreviewsPerTurn <= 0 {
		cfg.MaxPreviewsPerTurn = MaxPreviewsPerTurn
	}

	return &Detector{
		cfg:          cfg,
		frameSamples: (FrameMS * cfg.SampleRate) / 1000,
		state: State{
			ActivePreviewRevision: -1,
			FirstVoicedFrame:      -1,
			LastVoicedFrame:       -1,
			EndpointFrame:         -1,
		},
	}, nil
}

// SetAckPending updates whether a prior turn's playback acknowledgment is pending.
func (d *Detector) SetAckPending(pending bool) {
	d.cfg.AckPending = pending
}

// State returns a value copy of the detector's current state.
func (d *Detector) State() State {
	return d.state
}

// FrameSamples returns the number of input samples per 20 ms frame.
func (d *Detector) FrameSamples() int {
	return d.frameSamples
}

// RingLen returns the total number of raw samples currently retained in the live ring.
func (d *Detector) RingLen() int {
	return len(d.ring)
}

func frameRMS(frame []float32) float32 {
	if len(frame) == 0 {
		return 0
	}
	var sum float64
	for _, s := range frame {
		v := float64(s)
		sum += v * v
	}
	return float32(math.Sqrt(sum / float64(len(frame))))
}

// ProcessChunk appends a copied callback chunk to the live ring and advances
// the 20 ms frame cursor strictly one frame at a time without peeking at future
// samples in the same callback.
func (d *Detector) ProcessChunk(chunk []float32) ([]Event, error) {
	if d.state.Finalized || len(chunk) == 0 {
		return nil, nil
	}

	// Copy incoming chunk into the live ring so caller mutations cannot affect state.
	d.ring = append(d.ring, chunk...)

	var events []Event
	triggerMS := ArmTriggerMS(d.cfg.Arm)

	for !d.state.Finalized {
		cursorStart := d.state.CursorFrame * d.frameSamples
		cursorEnd := cursorStart + d.frameSamples
		if len(d.ring) < cursorEnd {
			break
		}

		// Inspect ONLY the current 20 ms frame; never read d.ring[cursorEnd:].
		frame := d.ring[cursorStart:cursorEnd]
		voiced := frameRMS(frame) >= d.cfg.VoiceThreshold
		frameIdx := d.state.CursorFrame
		timeMS := (frameIdx + 1) * FrameMS

		if voiced {
			// Local-first revoke on first newly voiced frame after a preview.
			if ShouldRevoke(d.state.PreviewActive, true) {
				revokedRev := d.state.ActivePreviewRevision
				d.state.PreviewActive = false
				d.state.ActivePreviewRevision = -1
				d.state.Revision++
				events = append(events, Event{
					Kind:         EventRevoke,
					Arm:          d.cfg.Arm,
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
			d.state.SilenceMS += FrameMS

			if EndpointReached(d.state.SpeechActive, d.state.SilenceMS, d.cfg.EndpointGateMS) {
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

				events = append(events, Event{
					Kind:             EventFinal,
					Arm:              d.cfg.Arm,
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

			eligible := IsEligibleForSpeculation(
				d.cfg.SourceMic,
				d.cfg.PrivateRoute,
				d.cfg.AckPending,
				d.cfg.BackendCompatible,
			)
			if eligible && CanPreview(
				d.cfg.Enabled,
				d.cfg.Consented,
				d.state.SpeechActive,
				d.state.VoicedFrames,
				d.state.SilenceMS,
				triggerMS,
				d.state.PreviewAttempts,
				d.cfg.MaxPreviewsPerTurn,
				d.state.PreviewActive,
				d.cfg.AckPending,
			) {
				wav, err := d.snapshotWAV(cursorEnd)
				if err != nil {
					return events, err
				}
				d.state.PreviewActive = true
				d.state.PreviewAttempts++
				d.state.ActivePreviewRevision = d.state.Revision
				events = append(events, Event{
					Kind:         EventPreview,
					Arm:          d.cfg.Arm,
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

// snapshotWAV copies and encodes ONLY samples up to cursorEnd (leaving the live ring
// intact and never reading future samples beyond the current frame cursor).
func (d *Detector) snapshotWAV(cursorEnd int) ([]byte, error) {
	firstSample := d.state.FirstVoicedFrame * d.frameSamples
	lastSample := (d.state.LastVoicedFrame + 1) * d.frameSamples
	trimmed := TrimSlice(d.ring[:cursorEnd], d.cfg.SampleRate, firstSample, lastSample)
	return BuildCanonicalWAV(trimmed, d.cfg.SampleRate)
}

// SynthesizeUtterance generates deterministic synthetic sine-tone waveforms for
// frame and timing proof only (not consented human speech).
//
// Each entry in speechSegmentsMS is [durationMS, freqHz]; when freqHz <= 0 it
// defaults to 440 + i*110 Hz so distinct clauses have distinct waveforms.
// pausesMS[i] inserts a silence gap in milliseconds after speechSegmentsMS[i]
// (non-positive pauses insert zero samples). If len(pausesMS) >= len(speechSegmentsMS),
// the trailing pause entries after the final speech segment append trailing silence.
func SynthesizeUtterance(sampleRate int, speechSegmentsMS [][2]int, pausesMS []int, amp float32) []float32 {
	if sampleRate <= 0 {
		return nil
	}
	msToSamples := func(ms int) int {
		if ms <= 0 {
			return 0
		}
		return int(math.Round(float64(ms) * float64(sampleRate) / 1000.0))
	}

	totalSamples := 0
	for _, seg := range speechSegmentsMS {
		totalSamples += msToSamples(seg[0])
	}
	for _, p := range pausesMS {
		totalSamples += msToSamples(p)
	}
	if totalSamples == 0 {
		return nil
	}

	out := make([]float32, 0, totalSamples)
	for i, seg := range speechSegmentsMS {
		durSamples := msToSamples(seg[0])
		freqHz := seg[1]
		if freqHz <= 0 {
			freqHz = 440 + i*110
		}
		if durSamples > 0 {
			omega := 2.0 * math.Pi * float64(freqHz) / float64(sampleRate)
			for n := 0; n < durSamples; n++ {
				out = append(out, float32(float64(amp)*math.Sin(omega*float64(n))))
			}
		}
		if i < len(pausesMS) {
			if gap := msToSamples(pausesMS[i]); gap > 0 {
				out = append(out, make([]float32, gap)...)
			}
		}
	}
	// Append any remaining trailing pauses beyond len(speechSegmentsMS).
	for i := len(speechSegmentsMS); i < len(pausesMS); i++ {
		if gap := msToSamples(pausesMS[i]); gap > 0 {
			out = append(out, make([]float32, gap)...)
		}
	}
	return out
}
