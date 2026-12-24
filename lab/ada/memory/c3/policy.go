// Package c3 implements Track C Wave 3 from lab/ada/SWARM.md:
//   - C3 · Retrieve just enough context (deterministic recency-plus-relevance
//     context selector with Fari 4 admission/pinning rules, consuming C2 FactIndex,
//     B2 PlanDAG active constraints, and F1 question guard state, exporting
//     ContextSelector, ContextPacket, and Last5TurnsFallback for C4, D4, and E4).
package c3

import (
	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3/internal/c3policy"
)

//go:generate sh -c "mkdir -p internal/c3policy && faric go -package c3policy policy.fari > internal/c3policy/policy_gen.go"

const (
	// MinRelevancePPM is the minimum relevance score (0.20 = 200,000 ppm) required
	// by policy.fari to admit non-pinned context items.
	MinRelevancePPM uint64 = 200_000

	// MaxRelevancePPM is the upper bound of relevance_ppm (1.0 = 1,000,000 ppm).
	MaxRelevancePPM uint64 = 1_000_000

	// MaxPolicyTokens is the upper bound of TokenCount in policy.fari.
	MaxPolicyTokens uint64 = 100_000
)

// AdmitDecision is the public decision outcome for Fari 4 admit_context_item.
type AdmitDecision string

const (
	AdmitReject   AdmitDecision = "reject"
	AdmitPinned   AdmitDecision = "admit_pinned"
	AdmitRelevant AdmitDecision = "admit_relevant"
)

// Admitted reports whether the decision admits the item into the context packet.
func (d AdmitDecision) Admitted() bool {
	return d == AdmitPinned || d == AdmitRelevant
}

// PolicySHA256 returns the exact SHA-256 digest embedded by faric from policy.fari.
func PolicySHA256() string {
	return c3policy.SourceSHA256
}

// AdmitInput bundles all 8 inputs evaluated by admit_context_item in Fari 4
// and its pure-Go reference mirror.
type AdmitInput struct {
	SameSession        bool
	EpochMatch         bool
	IsPinnedCorrection bool
	IsOpenObligation   bool
	IsSuperseded       bool
	ItemTokens         uint64
	RemainingBudget    uint64
	RelevancePPM       uint64
}

// AdmitContextItem evaluates the compiled Fari 4 refrain admit_context_item.
func AdmitContextItem(in AdmitInput) (AdmitDecision, error) {
	dec, err := c3policy.AdmitContextItem(
		in.SameSession,
		in.EpochMatch,
		in.IsPinnedCorrection,
		in.IsOpenObligation,
		in.IsSuperseded,
		in.ItemTokens,
		in.RemainingBudget,
		in.RelevancePPM,
	)
	if err != nil {
		return AdmitReject, err
	}
	return admitDecisionFromFari(dec), nil
}

// AdmitContextItemGo is the pure-Go reference implementation of admit_context_item,
// verified for 100% parity against the compiled Fari 4 refrain in tests.
func AdmitContextItemGo(in AdmitInput) AdmitDecision {
	if !in.SameSession || !in.EpochMatch || in.IsSuperseded {
		return AdmitReject
	}
	if in.ItemTokens == 0 || in.ItemTokens > in.RemainingBudget {
		return AdmitReject
	}
	if in.IsPinnedCorrection || in.IsOpenObligation {
		return AdmitPinned
	}
	if in.RelevancePPM >= MinRelevancePPM {
		return AdmitRelevant
	}
	return AdmitReject
}

func admitDecisionFromFari(d c3policy.AdmitDecision) AdmitDecision {
	switch d {
	case c3policy.AdmitDecisionAdmitPinned:
		return AdmitPinned
	case c3policy.AdmitDecisionAdmitRelevant:
		return AdmitRelevant
	default:
		return AdmitReject
	}
}

// UseBudgetedSelector evaluates the compiled Fari 4 refrain use_budgeted_selector.
func UseBudgetedSelector(enabled bool, budgetTokens uint64) (bool, error) {
	return c3policy.UseBudgetedSelector(enabled, budgetTokens)
}

// UseBudgetedSelectorGo is the pure-Go reference mirror of use_budgeted_selector.
func UseBudgetedSelectorGo(enabled bool, budgetTokens uint64) bool {
	return enabled && budgetTokens > 0
}
