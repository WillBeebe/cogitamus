// Package a3 implements Ada Track A Wave 3 (A3 · Release the turn earlier):
// adaptive endpoint release at 320 / 400 / 480 ms when a locked A2 continuation
// model is confident and E2 incremental audio transport is verified, 900 ms hold
// on uncertain incomplete clauses, and safe 560 ms fallback when disabled,
// abstaining, unverified, or running in shadow mode.
package a3

import (
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3/internal/a3policy"
)

//go:generate sh -c "faric go -package a3policy policy.fari > internal/a3policy/policy_gen.go"

const (
	// Gate320MS is the earliest confident adaptive release gate (320 ms).
	Gate320MS = 320
	// Gate400MS is the medium-early confident adaptive release gate (400 ms).
	Gate400MS = 400
	// Gate480MS is the conservative early adaptive release gate (480 ms).
	Gate480MS = 480
	// Gate560MS is the frozen baseline silence endpoint gate and safe fallback (560 ms).
	Gate560MS = 560
	// Gate900MS is the extended hold gate for uncertain incomplete clauses (900 ms).
	Gate900MS = 900

	// AcceptedMinConf320PPM is the locked confidence threshold for 320 ms release (0.84).
	AcceptedMinConf320PPM = 840_000
	// AcceptedMaxCont320PPM is the locked max continuation probability for 320 ms release (0.08).
	AcceptedMaxCont320PPM = 80_000

	// AcceptedMinConf400PPM is the locked confidence threshold for 400 ms release (0.72).
	AcceptedMinConf400PPM = 720_000
	// AcceptedMaxCont400PPM is the locked max continuation probability for 400 ms release (0.14).
	AcceptedMaxCont400PPM = 140_000

	// AcceptedMinConf480PPM is the locked confidence threshold for 480 ms release (0.60).
	AcceptedMinConf480PPM = 600_000
	// AcceptedMaxCont480PPM is the locked max continuation probability for 480 ms release (0.20).
	AcceptedMaxCont480PPM = 200_000

	// incompleteHoldMinConfPPM and incompleteHoldMaxContPPM define when an
	// incomplete clause is held through 900 ms (matching policy.fari).
	incompleteHoldMinConfPPM = 840_000
	incompleteHoldMaxContPPM = 200_000

	maxPPM = 1_000_000
)

// ReleaseThresholds parameterizes the three adaptive early-release tiers
// (320 / 400 / 480 ms) in integer millionths (ppm).
type ReleaseThresholds struct {
	MinConf320PPM int `json:"min_conf_320_ppm"`
	MaxCont320PPM int `json:"max_cont_320_ppm"`
	MinConf400PPM int `json:"min_conf_400_ppm"`
	MaxCont400PPM int `json:"max_cont_400_ppm"`
	MinConf480PPM int `json:"min_conf_480_ppm"`
	MaxCont480PPM int `json:"max_cont_480_ppm"`
}

// DefaultReleaseThresholds returns the locked A3 accepted release thresholds.
func DefaultReleaseThresholds() ReleaseThresholds {
	return ReleaseThresholds{
		MinConf320PPM: AcceptedMinConf320PPM,
		MaxCont320PPM: AcceptedMaxCont320PPM,
		MinConf400PPM: AcceptedMinConf400PPM,
		MaxCont400PPM: AcceptedMaxCont400PPM,
		MinConf480PPM: AcceptedMinConf480PPM,
		MaxCont480PPM: AcceptedMaxCont480PPM,
	}
}

// ThresholdsFromBaseConfPPM derives a strictly monotonic 480 / 400 / 320 ms
// threshold ladder from a single base confidence threshold (for 480 ms) in
// millionths. At minConf480PPM == 600_000 it matches DefaultReleaseThresholds()
// identically.
func ThresholdsFromBaseConfPPM(minConf480PPM int) ReleaseThresholds {
	clamp := func(v int) int {
		if v < 0 {
			return 0
		}
		if v > maxPPM {
			return maxPPM
		}
		return v
	}
	c480 := clamp(minConf480PPM)
	c400 := clamp(minConf480PPM + 120_000)
	c320 := clamp(minConf480PPM + 240_000)
	// Align continuation probability ceiling with confidence = 2*|0.5 - p| => p = (1 - conf)/2.
	p480 := clamp((maxPPM - c480) / 2)
	p400 := clamp((maxPPM - c400) / 2)
	p320 := clamp((maxPPM - c320) / 2)
	return ReleaseThresholds{
		MinConf320PPM: c320,
		MaxCont320PPM: p320,
		MinConf400PPM: c400,
		MaxCont400PPM: p400,
		MinConf480PPM: c480,
		MaxCont480PPM: p480,
	}
}

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return a3policy.SourceSHA256
}

// EvalSelectReleaseGate evaluates the Fari 4 select_release_gate refrain using
// the locked accepted thresholds. Out-of-range inputs fail closed to Gate560MS.
func EvalSelectReleaseGate(
	enabled bool,
	shadowMode bool,
	contProbPPM int,
	confidencePPM int,
	abstain bool,
	transportReady bool,
	incompleteClause bool,
) int {
	if contProbPPM < 0 || contProbPPM > maxPPM || confidencePPM < 0 || confidencePPM > maxPPM {
		return Gate560MS
	}
	gate, err := a3policy.SelectReleaseGate(
		enabled,
		shadowMode,
		uint64(contProbPPM),
		uint64(confidencePPM),
		abstain,
		transportReady,
		incompleteClause,
	)
	if err != nil {
		return Gate560MS
	}
	return int(gate)
}

// EvalSelectReleaseGateThresholded evaluates the Fari 4 select_release_gate_thresholded
// refrain for risk-versus-delay sweeps. Out-of-range inputs fail closed to Gate560MS.
func EvalSelectReleaseGateThresholded(
	enabled bool,
	shadowMode bool,
	contProbPPM int,
	confidencePPM int,
	abstain bool,
	transportReady bool,
	incompleteClause bool,
	th ReleaseThresholds,
) int {
	if contProbPPM < 0 || contProbPPM > maxPPM ||
		confidencePPM < 0 || confidencePPM > maxPPM ||
		th.MinConf320PPM < 0 || th.MinConf320PPM > maxPPM ||
		th.MaxCont320PPM < 0 || th.MaxCont320PPM > maxPPM ||
		th.MinConf400PPM < 0 || th.MinConf400PPM > maxPPM ||
		th.MaxCont400PPM < 0 || th.MaxCont400PPM > maxPPM ||
		th.MinConf480PPM < 0 || th.MinConf480PPM > maxPPM ||
		th.MaxCont480PPM < 0 || th.MaxCont480PPM > maxPPM {
		return Gate560MS
	}
	gate, err := a3policy.SelectReleaseGateThresholded(
		enabled,
		shadowMode,
		uint64(contProbPPM),
		uint64(confidencePPM),
		abstain,
		transportReady,
		incompleteClause,
		uint64(th.MinConf320PPM),
		uint64(th.MaxCont320PPM),
		uint64(th.MinConf400PPM),
		uint64(th.MaxCont400PPM),
		uint64(th.MinConf480PPM),
		uint64(th.MaxCont480PPM),
	)
	if err != nil {
		return Gate560MS
	}
	return int(gate)
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func selectReleaseGateRef(
	enabled bool,
	shadowMode bool,
	contProbPPM int,
	confidencePPM int,
	abstain bool,
	transportReady bool,
	incompleteClause bool,
) int {
	return selectReleaseGateThresholdedRef(
		enabled,
		shadowMode,
		contProbPPM,
		confidencePPM,
		abstain,
		transportReady,
		incompleteClause,
		DefaultReleaseThresholds(),
	)
}

func selectReleaseGateThresholdedRef(
	enabled bool,
	shadowMode bool,
	contProbPPM int,
	confidencePPM int,
	abstain bool,
	transportReady bool,
	incompleteClause bool,
	th ReleaseThresholds,
) int {
	if contProbPPM < 0 || contProbPPM > maxPPM ||
		confidencePPM < 0 || confidencePPM > maxPPM ||
		th.MinConf320PPM < 0 || th.MinConf320PPM > maxPPM ||
		th.MaxCont320PPM < 0 || th.MaxCont320PPM > maxPPM ||
		th.MinConf400PPM < 0 || th.MinConf400PPM > maxPPM ||
		th.MaxCont400PPM < 0 || th.MaxCont400PPM > maxPPM ||
		th.MinConf480PPM < 0 || th.MinConf480PPM > maxPPM ||
		th.MaxCont480PPM < 0 || th.MaxCont480PPM > maxPPM {
		return Gate560MS
	}
	if !enabled || shadowMode {
		return Gate560MS
	}
	if incompleteClause {
		if abstain || confidencePPM < incompleteHoldMinConfPPM || contProbPPM >= incompleteHoldMaxContPPM {
			return Gate900MS
		}
		return Gate560MS
	}
	if abstain || !transportReady {
		return Gate560MS
	}
	if confidencePPM >= th.MinConf320PPM && contProbPPM <= th.MaxCont320PPM {
		return Gate320MS
	}
	if confidencePPM >= th.MinConf400PPM && contProbPPM <= th.MaxCont400PPM {
		return Gate400MS
	}
	if confidencePPM >= th.MinConf480PPM && contProbPPM <= th.MaxCont480PPM {
		return Gate480MS
	}
	return Gate560MS
}
