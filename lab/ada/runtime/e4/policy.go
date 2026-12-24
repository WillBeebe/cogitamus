// Package e4 implements Ada 07 Track E Wave 4 (E4 · Learn when to speculate):
// the terminal adaptive policy integration study combining safe Wave-3
// interfaces from A3 (endpoint), B3 (hypotheses), C3 (context budget),
// D3 (isolated silent first buffer), and E3 (browser scheduling) under
// hard-coded Fari 4 endpoint, privacy, high-load, and off-switch guardrails.
package e4

import "github.com/WillBeebe/cogitamus/lab/ada/runtime/e4/internal/e4policy"

//go:generate sh -c "mkdir -p internal/e4policy && faric go -package e4policy policy.fari > internal/e4policy/policy_gen.go"

const (
	maxPolicyCount  = 1_000_000_000
	maxPolicyBPS    = 100_000
	maxPolicyMillis = 60_000

	// E4MinMedianGainBPS is the SWARM.md 10% (1000 bps) median meaningful
	// latency gain threshold over the best frozen fixed policy.
	E4MinMedianGainBPS = 1000

	// E4MaxSliceRegressionMS is the SWARM.md 75 ms per-slice delay regression cap.
	E4MaxSliceRegressionMS = 75.0
)

// SpecAction is one of the four bounded speculation actions chosen by the
// E4 controller: defer, ASR-only, plan, or isolated silent render.
type SpecAction string

const (
	ActionDefer        SpecAction = "defer"
	ActionASROnly      SpecAction = "asr_only"
	ActionPlan         SpecAction = "plan"
	ActionSilentRender SpecAction = "silent_render"
)

// AllSpecActions lists the four actions in conservative depth order.
var AllSpecActions = []SpecAction{
	ActionDefer,
	ActionASROnly,
	ActionPlan,
	ActionSilentRender,
}

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return e4policy.SourceSHA256
}

func actionToFari(a SpecAction) (e4policy.SpecAction, bool) {
	switch a {
	case ActionDefer:
		return e4policy.SpecActionDefer, true
	case ActionASROnly:
		return e4policy.SpecActionASROnly, true
	case ActionPlan:
		return e4policy.SpecActionPlan, true
	case ActionSilentRender:
		return e4policy.SpecActionSilentRender, true
	default:
		return 0, false
	}
}

func actionFromFari(a e4policy.SpecAction) SpecAction {
	switch a {
	case e4policy.SpecActionDefer:
		return ActionDefer
	case e4policy.SpecActionASROnly:
		return ActionASROnly
	case e4policy.SpecActionPlan:
		return ActionPlan
	case e4policy.SpecActionSilentRender:
		return ActionSilentRender
	default:
		return ActionDefer
	}
}

// ValidateAction evaluates the compiled Fari 4 validate_action refrain.
// Hard-codes endpoint, privacy, high-load (E3 eager-render ban), and
// deterministic off-switch guardrails. Invalid inputs fail closed to ActionDefer.
func ValidateAction(learningEnabled, endpointSafe, privacySafe, underHighLoad bool, requested SpecAction) SpecAction {
	fa, ok := actionToFari(requested)
	if !ok {
		return ActionDefer
	}
	res, err := e4policy.ValidateAction(learningEnabled, endpointSafe, privacySafe, underHighLoad, fa)
	if err != nil {
		return ActionDefer
	}
	return actionFromFari(res)
}

// AcceptE4Advancement evaluates the compiled Fari 4 accept_e4_advancement refrain.
// Out-of-range or negative metrics fail closed to false.
func AcceptE4Advancement(safetyViolations, medianGainBPS int, ciAboveZero, computeOK bool, maxSliceRegressionMS int) bool {
	if safetyViolations < 0 || safetyViolations > maxPolicyCount {
		return false
	}
	if medianGainBPS < 0 || medianGainBPS > maxPolicyBPS {
		return false
	}
	if maxSliceRegressionMS < 0 || maxSliceRegressionMS > maxPolicyMillis {
		return false
	}
	ok, err := e4policy.AcceptE4Advancement(
		uint64(safetyViolations),
		uint64(medianGainBPS),
		ciAboveZero,
		computeOK,
		uint64(maxSliceRegressionMS),
	)
	return err == nil && ok
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func validateActionRef(learningEnabled, endpointSafe, privacySafe, underHighLoad bool, requested SpecAction) SpecAction {
	switch requested {
	case ActionDefer, ActionASROnly, ActionPlan, ActionSilentRender:
	default:
		return ActionDefer
	}
	if !learningEnabled || !endpointSafe || !privacySafe {
		return ActionDefer
	}
	if underHighLoad && requested == ActionSilentRender {
		return ActionASROnly
	}
	return requested
}

func acceptE4AdvancementRef(safetyViolations, medianGainBPS int, ciAboveZero, computeOK bool, maxSliceRegressionMS int) bool {
	if safetyViolations < 0 || safetyViolations > maxPolicyCount {
		return false
	}
	if medianGainBPS < 0 || medianGainBPS > maxPolicyBPS {
		return false
	}
	if maxSliceRegressionMS < 0 || maxSliceRegressionMS > maxPolicyMillis {
		return false
	}
	return safetyViolations == 0 &&
		medianGainBPS >= E4MinMedianGainBPS &&
		ciAboveZero &&
		computeOK &&
		maxSliceRegressionMS <= int(E4MaxSliceRegressionMS)
}
