// Package listen implements Ada Track A Waves 1-2:
//   - A1 (Hear quiet endings): adaptive two-threshold hysteresis voice detection
//     preserving frozen endpoint and PCM trimming semantics.
//   - A2 (Predict a continuation): strictly causal pause continuation predictors
//     trained online, frozen before holdout evaluation, with explicit abstention
//     and safe fallback interfaces for downstream A3 and B3.
package listen

import (
	"math"

	"github.com/WillBeebe/cogitamus/lab/ada/listen/internal/listenpolicy"
)

//go:generate sh -c "faric go -package listenpolicy policy.fari > internal/listenpolicy/policy_gen.go"

// VoiceState represents the A1 dual-threshold hysteresis detector state.
type VoiceState string

const (
	VoiceStateSilence VoiceState = "silence"
	VoiceStateOnset   VoiceState = "onset"
	VoiceStateActive  VoiceState = "active"
	VoiceStateHold    VoiceState = "hold"
)

// IsVoiced reports whether the voice state represents active speech energy
// (Onset or Active). Hold preserves hysteresis arming without extending voiced
// boundaries or delaying silence endpoint timing.
func (s VoiceState) IsVoiced() bool {
	return s == VoiceStateOnset || s == VoiceStateActive
}

// PauseAction represents the A2 continuation decision returned by a PausePredictor.
type PauseAction string

const (
	PauseActionContinueWait PauseAction = "continue_wait"
	PauseActionSpeculate    PauseAction = "speculate"
	PauseActionAbstain      PauseAction = "abstain"
)

const (
	maxFariRange = 1_000_000
	ppmScale     = 1_000_000.0
)

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return listenpolicy.SourceSHA256
}

func toFariVoiceState(s VoiceState) (listenpolicy.VoiceState, bool) {
	switch s {
	case VoiceStateSilence:
		return listenpolicy.VoiceStateSilence, true
	case VoiceStateOnset:
		return listenpolicy.VoiceStateOnset, true
	case VoiceStateActive:
		return listenpolicy.VoiceStateActive, true
	case VoiceStateHold:
		return listenpolicy.VoiceStateHold, true
	default:
		return 0, false
	}
}

func fromFariVoiceState(s listenpolicy.VoiceState) VoiceState {
	switch s {
	case listenpolicy.VoiceStateOnset:
		return VoiceStateOnset
	case listenpolicy.VoiceStateActive:
		return VoiceStateActive
	case listenpolicy.VoiceStateHold:
		return VoiceStateHold
	default:
		return VoiceStateSilence
	}
}

func fromFariPauseAction(a listenpolicy.PauseAction) PauseAction {
	switch a {
	case listenpolicy.PauseActionContinueWait:
		return PauseActionContinueWait
	case listenpolicy.PauseActionSpeculate:
		return PauseActionSpeculate
	default:
		return PauseActionAbstain
	}
}

func clampRange(v int) uint64 {
	if v <= 0 {
		return 0
	}
	if v > maxFariRange {
		return maxFariRange
	}
	return uint64(v)
}

// ProbToPPM converts a probability in [0, 1] to integer millionths [0, 1000000].
func ProbToPPM(p float64) int {
	if math.IsNaN(p) || p <= 0 {
		return 0
	}
	if p >= 1 {
		return maxFariRange
	}
	return int(math.Round(p * ppmScale))
}

// EvalFrameState evaluates the Fari 4 frame_state hysteresis transition refrain.
// Out-of-range inputs fail closed to VoiceStateSilence.
func EvalFrameState(prev VoiceState, snrMilli, highThreshMilli, lowThreshMilli, hangFrames, maxHangFrames int) VoiceState {
	fp, ok := toFariVoiceState(prev)
	if !ok || snrMilli < 0 || highThreshMilli < 0 || lowThreshMilli < 0 || hangFrames < 0 || maxHangFrames < 0 {
		return VoiceStateSilence
	}
	res, err := listenpolicy.FrameState(
		fp,
		clampRange(snrMilli),
		clampRange(highThreshMilli),
		clampRange(lowThreshMilli),
		clampRange(hangFrames),
		clampRange(maxHangFrames),
	)
	if err != nil {
		return VoiceStateSilence
	}
	return fromFariVoiceState(res)
}

// EvalPauseAction evaluates the Fari 4 decide_pause_action refrain.
// Disabled or out-of-range inputs fail closed to PauseActionAbstain.
func EvalPauseAction(enabled bool, probContinuePPM, waitThreshPPM, speculateThreshPPM, confidencePPM, minConfidencePPM, elapsedMS, minElapsedMS int) PauseAction {
	if probContinuePPM < 0 || probContinuePPM > maxFariRange ||
		waitThreshPPM < 0 || waitThreshPPM > maxFariRange ||
		speculateThreshPPM < 0 || speculateThreshPPM > maxFariRange ||
		confidencePPM < 0 || confidencePPM > maxFariRange ||
		minConfidencePPM < 0 || minConfidencePPM > maxFariRange ||
		elapsedMS < 0 || elapsedMS > maxFariRange ||
		minElapsedMS < 0 || minElapsedMS > maxFariRange {
		return PauseActionAbstain
	}
	res, err := listenpolicy.DecidePauseAction(
		enabled,
		uint64(probContinuePPM),
		uint64(waitThreshPPM),
		uint64(speculateThreshPPM),
		uint64(confidencePPM),
		uint64(minConfidencePPM),
		uint64(elapsedMS),
		uint64(minElapsedMS),
	)
	if err != nil {
		return PauseActionAbstain
	}
	return fromFariPauseAction(res)
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func frameStateRef(prev VoiceState, snrMilli, highThreshMilli, lowThreshMilli, hangFrames, maxHangFrames int) VoiceState {
	if _, ok := toFariVoiceState(prev); !ok {
		return VoiceStateSilence
	}
	if snrMilli < 0 || highThreshMilli < 0 || lowThreshMilli < 0 || hangFrames < 0 || maxHangFrames < 0 {
		return VoiceStateSilence
	}
	s := clampRange(snrMilli)
	hi := clampRange(highThreshMilli)
	lo := clampRange(lowThreshMilli)
	hf := clampRange(hangFrames)
	mh := clampRange(maxHangFrames)

	if s >= hi {
		if prev == VoiceStateSilence {
			return VoiceStateOnset
		}
		return VoiceStateActive
	}
	if s >= lo {
		if prev == VoiceStateSilence {
			return VoiceStateSilence
		}
		return VoiceStateActive
	}
	if prev == VoiceStateSilence {
		return VoiceStateSilence
	}
	if hf < mh {
		return VoiceStateHold
	}
	return VoiceStateSilence
}

func decidePauseActionRef(enabled bool, probContinuePPM, waitThreshPPM, speculateThreshPPM, confidencePPM, minConfidencePPM, elapsedMS, minElapsedMS int) PauseAction {
	if probContinuePPM < 0 || probContinuePPM > maxFariRange ||
		waitThreshPPM < 0 || waitThreshPPM > maxFariRange ||
		speculateThreshPPM < 0 || speculateThreshPPM > maxFariRange ||
		confidencePPM < 0 || confidencePPM > maxFariRange ||
		minConfidencePPM < 0 || minConfidencePPM > maxFariRange ||
		elapsedMS < 0 || elapsedMS > maxFariRange ||
		minElapsedMS < 0 || minElapsedMS > maxFariRange {
		return PauseActionAbstain
	}
	if !enabled {
		return PauseActionAbstain
	}
	if elapsedMS < minElapsedMS {
		return PauseActionContinueWait
	}
	if confidencePPM < minConfidencePPM {
		return PauseActionAbstain
	}
	if probContinuePPM >= waitThreshPPM {
		return PauseActionContinueWait
	}
	if probContinuePPM <= speculateThreshPPM {
		return PauseActionSpeculate
	}
	return PauseActionAbstain
}
