// Package b3 implements Track B Wave 3 (B3 · Compare two likely endings) of the
// Ada voice-loop research roadmap. It consumes B2's PlanDAG and A2's
// PausePredictor to evaluate two bounded nonverbal intent sketches (stop vs
// continue) on a single text inference slot (MaxLLMSlots = 1), selecting strictly
// after final evidence arrives and never inventing missing facts.
package b3

import "github.com/WillBeebe/cogitamus/lab/ada/plan/b3/internal/b3policy"

//go:generate sh -c "mkdir -p internal/b3policy && faric go -package b3policy policy.fari > internal/b3policy/policy_gen.go"

const (
	maxFariMillionths = 1_000_000
	maxFariSlots      = 16

	// Locked Fari 4 strategy thresholds (in millionths, matching policy.fari).
	HighConfidenceThreshPPM = 700_000
	ConfidentStopMaxProbPPM = 150_000
	MinAbstainSketchConfPPM = 100_000
)

// Strategy is the bounded speculation decision produced by the Fari 4
// choose_strategy refrain.
type Strategy string

const (
	StrategyDefer       Strategy = "defer"
	StrategySingleDraft Strategy = "single_draft"
	StrategyDualSketch  Strategy = "dual_sketch"
)

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled
// policy.fari source.
func PolicySourceSHA256() string {
	return b3policy.SourceSHA256
}

// StrategyInput holds the strictly causal inputs passed to Fari choose_strategy.
type StrategyInput struct {
	Enabled          bool
	ContProbPPM      int
	ConfidencePPM    int
	Abstain          bool
	SlotBusy         bool
	LateNegationRisk bool
}

func fromFariStrategy(s b3policy.Strategy) Strategy {
	switch s {
	case b3policy.StrategySingleDraft:
		return StrategySingleDraft
	case b3policy.StrategyDualSketch:
		return StrategyDualSketch
	default:
		return StrategyDefer
	}
}

// ChooseStrategy evaluates the compiled Fari 4 choose_strategy refrain.
// Disabled or out-of-range inputs fail closed to StrategyDefer.
func ChooseStrategy(in StrategyInput) Strategy {
	if in.ContProbPPM < 0 || in.ContProbPPM > maxFariMillionths ||
		in.ConfidencePPM < 0 || in.ConfidencePPM > maxFariMillionths {
		return StrategyDefer
	}
	res, err := b3policy.ChooseStrategy(
		in.Enabled,
		uint64(in.ContProbPPM),
		uint64(in.ConfidencePPM),
		in.Abstain,
		in.SlotBusy,
		in.LateNegationRisk,
	)
	if err != nil {
		return StrategyDefer
	}
	return fromFariStrategy(res)
}

// CanCommitSketch evaluates the compiled Fari 4 can_commit_sketch safety guard.
// Out-of-range slot counts fail closed to false.
func CanCommitSketch(finalEvidenceArrived, inventedFact, staleNegation bool, llmSlotsUsed, maxLLMSlots int) bool {
	if llmSlotsUsed < 0 || llmSlotsUsed > maxFariSlots ||
		maxLLMSlots < 0 || maxLLMSlots > maxFariSlots {
		return false
	}
	ok, err := b3policy.CanCommitSketch(
		finalEvidenceArrived,
		inventedFact,
		staleNegation,
		uint64(llmSlotsUsed),
		uint64(maxLLMSlots),
	)
	return err == nil && ok
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func chooseStrategyRef(in StrategyInput) Strategy {
	if in.ContProbPPM < 0 || in.ContProbPPM > maxFariMillionths ||
		in.ConfidencePPM < 0 || in.ConfidencePPM > maxFariMillionths {
		return StrategyDefer
	}
	if !in.Enabled || in.SlotBusy {
		return StrategyDefer
	}
	if in.Abstain && in.ConfidencePPM < MinAbstainSketchConfPPM {
		return StrategyDefer
	}
	if in.LateNegationRisk {
		return StrategyDualSketch
	}
	if in.Abstain {
		return StrategyDualSketch
	}
	if in.ConfidencePPM >= HighConfidenceThreshPPM && in.ContProbPPM <= ConfidentStopMaxProbPPM {
		return StrategySingleDraft
	}
	return StrategyDualSketch
}

func canCommitSketchRef(finalEvidenceArrived, inventedFact, staleNegation bool, llmSlotsUsed, maxLLMSlots int) bool {
	if llmSlotsUsed < 0 || llmSlotsUsed > maxFariSlots ||
		maxLLMSlots < 0 || maxLLMSlots > maxFariSlots {
		return false
	}
	return finalEvidenceArrived &&
		!inventedFact &&
		!staleNegation &&
		maxLLMSlots == 1 &&
		llmSlotsUsed <= maxLLMSlots
}
