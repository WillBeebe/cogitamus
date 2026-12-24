// Package b4 implements Track B Wave 4 (B4 · Repair an answer in flight) of the
// Ada voice-loop research roadmap. It consumes B3's HypothesisPlanner and A3's
// EndpointController to compare hard-stop fresh restart against an audible-prefix
// ledger repair controller across 24 labeled in-flight corrections using scripted
// interrupt events.
package b4

import "github.com/WillBeebe/cogitamus/lab/ada/plan/b4/internal/b4policy"

//go:generate sh -c "mkdir -p internal/b4policy && faric go -package b4policy policy.fari > internal/b4policy/policy_gen.go"

const maxFariClauseCount = 64

// RepairAction is the deterministic in-flight repair vs restart decision produced
// by the compiled Fari 4 choose_repair_action refrain.
type RepairAction string

const (
	ActionFenceWait      RepairAction = "fence_wait"
	ActionFreshRestart   RepairAction = "fresh_restart"
	ActionSilentReplace  RepairAction = "silent_replace"
	ActionRepairContinue RepairAction = "repair_continue"
)

// PolicySourceSHA256 returns the exact SHA-256 digest of the compiled
// policy.fari source.
func PolicySourceSHA256() string {
	return b4policy.SourceSHA256
}

// RepairPolicyInput holds the causal inputs passed to Fari choose_repair_action.
type RepairPolicyInput struct {
	Enabled              bool
	StopFenced           bool
	AudibleContradiction bool
	PlayedClauses        int
	QueuedClauses        int
}

func fromFariRepairAction(a b4policy.RepairAction) RepairAction {
	switch a {
	case b4policy.RepairActionFreshRestart:
		return ActionFreshRestart
	case b4policy.RepairActionSilentReplace:
		return ActionSilentReplace
	case b4policy.RepairActionRepairContinue:
		return ActionRepairContinue
	default:
		return ActionFenceWait
	}
}

// ChooseRepairAction evaluates the compiled Fari 4 choose_repair_action refrain.
// Out-of-range clause counts fail closed to ActionFenceWait.
func ChooseRepairAction(in RepairPolicyInput) RepairAction {
	if in.PlayedClauses < 0 || in.PlayedClauses > maxFariClauseCount ||
		in.QueuedClauses < 0 || in.QueuedClauses > maxFariClauseCount {
		return ActionFenceWait
	}
	res, err := b4policy.ChooseRepairAction(
		in.Enabled,
		in.StopFenced,
		in.AudibleContradiction,
		uint64(in.PlayedClauses),
		uint64(in.QueuedClauses),
	)
	if err != nil {
		return ActionFenceWait
	}
	return fromFariRepairAction(res)
}

// AllowEmitTail evaluates the compiled Fari 4 allow_emit_tail safety guard.
// Once stopFenceActive is true, any obsolete tail is strictly blocked (false).
func AllowEmitTail(stopFenceActive, isObsoleteTail bool) bool {
	ok, err := b4policy.AllowEmitTail(stopFenceActive, isObsoleteTail)
	return err == nil && ok
}

// Pure Go reference implementations retained for exhaustive Go-vs-Fari parity tests.
func chooseRepairActionRef(in RepairPolicyInput) RepairAction {
	if in.PlayedClauses < 0 || in.PlayedClauses > maxFariClauseCount ||
		in.QueuedClauses < 0 || in.QueuedClauses > maxFariClauseCount {
		return ActionFenceWait
	}
	if !in.StopFenced && (in.QueuedClauses > 0 || in.PlayedClauses > 0 || in.AudibleContradiction) {
		return ActionFenceWait
	}
	if !in.Enabled {
		return ActionFreshRestart
	}
	if in.PlayedClauses == 0 && !in.AudibleContradiction {
		return ActionSilentReplace
	}
	return ActionRepairContinue
}

func allowEmitTailRef(stopFenceActive, isObsoleteTail bool) bool {
	return !(stopFenceActive && isObsoleteTail)
}
