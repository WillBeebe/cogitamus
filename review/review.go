// Package review exposes opt-in evidence checks from the Cogitamus lab.
// Callers own provenance, budgets, model fitting and deployment. Counts are
// bounded by the Fari schema. An invalid input cannot authorize an action.
package review

import "github.com/WillBeebe/cogitamus/review/internal/policy"

//go:generate sh -c "faric go -package policy policy.fari > internal/policy/policy_gen.go"

// Confidence is the minimum posterior in the three-hypothesis inquiry.
const Confidence = 0.90

func approved(ok bool, err error) bool { return err == nil && ok }

// ShouldConsult requests another origin for a conflict or a shared source.
// The caller must still check that a useful source and budget remain.
func ShouldConsult(conflict, echo bool) bool {
	return approved(policy.Consult(conflict, echo))
}

// Supported requires independent evidence against the closest alternative.
// On a tie pass the least support against any tied runner-up.
func Supported(posterior float64, support int) bool {
	return approved(policy.Commit(posterior >= Confidence && posterior <= 1, uint64(support)))
}

// Pair requests a second verifier after repeated agreement with the default.
func Pair(streak int) bool {
	return approved(policy.Pair(uint64(streak)))
}

// Quarantine is the audit policy. Count disagreements over the last
// three pairs in this uninterrupted streak, resetting on primary dissent.
// For repeated testing the lab also has a stricter guarded policy.
func Quarantine(streak, conflicts int) bool {
	return conflicts <= 3 && approved(policy.Quarantine(uint64(streak), uint64(conflicts)))
}

// Exposed reports a repeatable response to an intervention. Reversals
// and their repeats come from fresh confirmation targets. This test
// cannot tell which of two settings is correct.
func Exposed(reversals, replicated int) bool {
	if replicated < 0 || replicated > reversals || reversals > 1_000_000_000 {
		return false
	}
	return approved(policy.Exposed(uint64(replicated), 4*int64(replicated) >= 3*int64(reversals)))
}

// Unresolved decides whether to open another stage or independently
// review a lesson. A masked count (-1) supplies no request for more work.
func Unresolved(misses, tolerance int) bool {
	return approved(policy.Unresolved(misses >= 0, uint64(max(misses, 0)), uint64(tolerance)))
}

// Accept permits a challenger only after a positive minimum reduction in
// mistakes on the same reserved panel. The panel must be separate from
// fitting data and from the final evaluation.
func Accept(before, after, panel, minimum int) bool {
	if after < 0 || before < after || before > panel || panel > 1_000_000_000 {
		return false
	}
	return approved(policy.Replace(uint64(before-after), uint64(minimum)))
}
