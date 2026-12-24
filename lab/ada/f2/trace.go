package f2

import (
	"fmt"
	"math"
	"slices"
)

// StartupCategory identifies distinct microphone startup paths so latency
// distributions are never conflated across cold, warm, and device-switch paths.
type StartupCategory string

const (
	StartupFirstPermission  StartupCategory = "first_permission"
	StartupAlreadyGranted   StartupCategory = "already_granted"
	StartupWarmRepeat       StartupCategory = "warm_repeat"
	StartupContinuousReopen StartupCategory = "continuous_reopen"
	StartupBluetoothSwitch  StartupCategory = "bluetooth_switch"
)

// AllStartupCategories returns all five F2 startup categories in canonical order.
func AllStartupCategories() []StartupCategory {
	return []StartupCategory{
		StartupFirstPermission,
		StartupAlreadyGranted,
		StartupWarmRepeat,
		StartupContinuousReopen,
		StartupBluetoothSwitch,
	}
}

// Trace records monotonic nanosecond timestamps for every F2 capture startup
// milestone. Every timestamp is a pointer (*int64) so unavailable milestones
// remain nil and are NEVER mapped to zero.
//
// The output onset detector is intentionally excluded; it is unrelated to
// microphone readiness.
type Trace struct {
	Category               StartupCategory `json:"category"`
	Mode                   CaptureMode     `json:"mode"`
	Processor              ProcessorKind   `json:"processor"`
	SampleRate             int             `json:"sample_rate"`
	Epoch                  uint64          `json:"epoch"`
	TurnID                 uint64          `json:"turn_id"`
	UserGestureNS          *int64          `json:"user_gesture_ns,omitempty"`
	TapFeedbackNS          *int64          `json:"tap_feedback_ns,omitempty"`
	AudioContextRunningNS  *int64          `json:"audio_context_running_ns,omitempty"`
	PermissionRequestedNS  *int64          `json:"permission_requested_ns,omitempty"`
	PermissionResolvedNS   *int64          `json:"permission_resolved_ns,omitempty"`
	TrackUnmutedNS         *int64          `json:"track_unmuted_ns,omitempty"`
	InputModuleReadyNS     *int64          `json:"input_module_ready_ns,omitempty"`
	GraphConnectedNS       *int64          `json:"graph_connected_ns,omitempty"`
	FirstInputCallbackNS   *int64          `json:"first_input_callback_ns,omitempty"`
	FirstVerifiedFrameNS   *int64          `json:"first_verified_frame_ns,omitempty"`
	VisualReadyCueNS       *int64          `json:"visual_ready_cue_ns,omitempty"`
	AudibleCueOnsetNS      *int64          `json:"audible_cue_onset_ns,omitempty"`
	FirstSpeechFrameNS     *int64          `json:"first_speech_frame_ns,omitempty"`
	FirstCapturedPhonemeNS *int64          `json:"first_captured_phoneme_ns,omitempty"`
}

// Timestamp allocates a monotonic nanosecond timestamp pointer.
func Timestamp(ns int64) *int64 {
	v := ns
	return &v
}

// DeltaNS computes *to - *from in nanoseconds if both milestones are present.
// Returns (0, false) if either milestone is nil.
func DeltaNS(from, to *int64) (int64, bool) {
	if from == nil || to == nil {
		return 0, false
	}
	return *to - *from, true
}

// DeltaMS computes (*to - *from) in milliseconds if both milestones are present.
func DeltaMS(from, to *int64) (float64, bool) {
	d, ok := DeltaNS(from, to)
	if !ok {
		return 0, false
	}
	return float64(d) / 1e6, true
}

// TapToVisualFeedbackMS returns milliseconds from user gesture to synchronous
// "Starting microphone…" visual feedback.
func (t Trace) TapToVisualFeedbackMS() (float64, bool) {
	return DeltaMS(t.UserGestureNS, t.TapFeedbackNS)
}

// ConfirmedInputToReadyCueMS returns milliseconds from first verified frame
// to visual "Listening — speak now" readiness cue.
func (t Trace) ConfirmedInputToReadyCueMS() (float64, bool) {
	return DeltaMS(t.FirstVerifiedFrameNS, t.VisualReadyCueNS)
}

// TapToReadyMS returns milliseconds from user gesture to visual ready cue.
func (t Trace) TapToReadyMS() (float64, bool) {
	return DeltaMS(t.UserGestureNS, t.VisualReadyCueNS)
}

// ValidateMonotonic verifies that every recorded milestone is non-negative and
// satisfies causal monotonic ordering relative to preceding milestones.
func (t Trace) ValidateMonotonic() error {
	named := []struct {
		name string
		ts   *int64
	}{
		{"UserGestureNS", t.UserGestureNS},
		{"TapFeedbackNS", t.TapFeedbackNS},
		{"AudioContextRunningNS", t.AudioContextRunningNS},
		{"PermissionRequestedNS", t.PermissionRequestedNS},
		{"PermissionResolvedNS", t.PermissionResolvedNS},
		{"TrackUnmutedNS", t.TrackUnmutedNS},
		{"InputModuleReadyNS", t.InputModuleReadyNS},
		{"GraphConnectedNS", t.GraphConnectedNS},
		{"FirstInputCallbackNS", t.FirstInputCallbackNS},
		{"FirstVerifiedFrameNS", t.FirstVerifiedFrameNS},
		{"VisualReadyCueNS", t.VisualReadyCueNS},
		{"AudibleCueOnsetNS", t.AudibleCueOnsetNS},
		{"FirstSpeechFrameNS", t.FirstSpeechFrameNS},
		{"FirstCapturedPhonemeNS", t.FirstCapturedPhonemeNS},
	}
	for _, n := range named {
		if n.ts != nil && *n.ts < 0 {
			return fmt.Errorf("negative monotonic timestamp %s=%d", n.name, *n.ts)
		}
	}

	// All recorded milestones must be >= UserGestureNS if UserGestureNS is set.
	if t.UserGestureNS != nil {
		for _, n := range named[1:] {
			if n.ts != nil && *n.ts < *t.UserGestureNS {
				return fmt.Errorf("milestone %s (%d) precedes UserGestureNS (%d)", n.name, *n.ts, *t.UserGestureNS)
			}
		}
	}

	// Causal pairs that must hold monotonically whenever both endpoints exist.
	pairs := []struct {
		aName string
		a     *int64
		bName string
		b     *int64
	}{
		{"PermissionRequestedNS", t.PermissionRequestedNS, "PermissionResolvedNS", t.PermissionResolvedNS},
		{"FirstInputCallbackNS", t.FirstInputCallbackNS, "FirstVerifiedFrameNS", t.FirstVerifiedFrameNS},
		{"VisualReadyCueNS", t.VisualReadyCueNS, "AudibleCueOnsetNS", t.AudibleCueOnsetNS},
		{"FirstInputCallbackNS", t.FirstInputCallbackNS, "FirstSpeechFrameNS", t.FirstSpeechFrameNS},
		{"FirstInputCallbackNS", t.FirstInputCallbackNS, "FirstCapturedPhonemeNS", t.FirstCapturedPhonemeNS},
	}
	for _, p := range pairs {
		if p.a != nil && p.b != nil && *p.b < *p.a {
			return fmt.Errorf("non-monotonic order: %s (%d) > %s (%d)", p.aName, *p.a, p.bName, *p.b)
		}
	}
	return nil
}

// CategoryStats aggregates latency percentiles for a single startup category.
type CategoryStats struct {
	Category              StartupCategory `json:"category"`
	Count                 int             `json:"count"`
	ReadyCount            int             `json:"ready_count"`
	MissingReadyCount     int             `json:"missing_ready_count"`
	TapToReadyP50MS       float64         `json:"tap_to_ready_p50_ms"`
	TapToReadyP95MS       float64         `json:"tap_to_ready_p95_ms"`
	TapToFeedbackP50MS    float64         `json:"tap_to_feedback_p50_ms"`
	TapToFeedbackP95MS    float64         `json:"tap_to_feedback_p95_ms"`
	ConfirmedToReadyP50MS float64         `json:"confirmed_to_ready_p50_ms"`
	ConfirmedToReadyP95MS float64         `json:"confirmed_to_ready_p95_ms"`
}

// SummarizeByCategory groups traces by StartupCategory and computes p50/p95
// latencies, ignoring nil/unavailable milestones rather than coercing to 0.
func SummarizeByCategory(traces []Trace) map[StartupCategory]CategoryStats {
	byCat := make(map[StartupCategory][]Trace)
	for _, tr := range traces {
		byCat[tr.Category] = append(byCat[tr.Category], tr)
	}
	out := make(map[StartupCategory]CategoryStats, len(byCat))
	for cat, list := range byCat {
		var readyVals, fbVals, confVals []float64
		missingReady := 0
		for _, tr := range list {
			if ms, ok := tr.TapToReadyMS(); ok {
				readyVals = append(readyVals, ms)
			} else {
				missingReady++
			}
			if ms, ok := tr.TapToVisualFeedbackMS(); ok {
				fbVals = append(fbVals, ms)
			}
			if ms, ok := tr.ConfirmedInputToReadyCueMS(); ok {
				confVals = append(confVals, ms)
			}
		}
		out[cat] = CategoryStats{
			Category:              cat,
			Count:                 len(list),
			ReadyCount:            len(readyVals),
			MissingReadyCount:     missingReady,
			TapToReadyP50MS:       percentile(readyVals, 0.50),
			TapToReadyP95MS:       percentile(readyVals, 0.95),
			TapToFeedbackP50MS:    percentile(fbVals, 0.50),
			TapToFeedbackP95MS:    percentile(fbVals, 0.95),
			ConfirmedToReadyP50MS: percentile(confVals, 0.50),
			ConfirmedToReadyP95MS: percentile(confVals, 0.95),
		}
	}
	return out
}

func percentile(vals []float64, p float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	cp := slices.Clone(vals)
	slices.Sort(cp)
	if len(cp) == 1 {
		return cp[0]
	}
	idx := p * float64(len(cp)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return cp[lo]
	}
	frac := idx - float64(lo)
	return cp[lo]*(1-frac) + cp[hi]*frac
}
