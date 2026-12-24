// Package plan implements Track B Waves 1-2 of the Ada voice-loop research
// roadmap:
//   - B1: Syntactic first-clause boundary splitting vs legacy seven-word cap
//     and punctuation-only splitting on frozen timestamped answer streams.
//   - B2: Explicit typed dependency PlanDAG with exact transitive invalidation,
//     nonverbal-only reuse, and final-input clause regeneration.
package plan

import "github.com/WillBeebe/cogitamus/lab/ada/plan/internal/planpolicy"

//go:generate sh -c "mkdir -p internal/planpolicy && faric go -package planpolicy policy.fari > internal/planpolicy/policy_gen.go"

const maxPolicyCount = 1_000_000_000

func approved(ok bool, err error) bool { return err == nil && ok }

// PolicySourceSHA256 returns the SHA-256 digest of the compiled policy.fari source.
func PolicySourceSHA256() string {
	return planpolicy.SourceSHA256
}

// ClauseCutInput captures the boolean safety guards and word-count bounds
// evaluated by the Fari 4 can_cut_clause refrain.
type ClauseCutInput struct {
	SyntacticComplete        bool
	InsideDecimalOrNumber    bool
	InsideName               bool
	InsideQuotation          bool
	InsideNegation           bool
	InsideConditionalPremise bool
	FillerOnlyStart          bool
	WordCount                int
	MinWords                 int
	MaxWords                 int
}

// CanCutClause evaluates the Fari 4 can_cut_clause refrain. Out-of-range counts fail closed.
func CanCutClause(in ClauseCutInput) bool {
	if in.WordCount < 0 || in.MinWords < 0 || in.MaxWords < 0 ||
		in.WordCount > maxPolicyCount || in.MinWords > maxPolicyCount || in.MaxWords > maxPolicyCount {
		return false
	}
	return approved(planpolicy.CanCutClause(
		in.SyntacticComplete,
		in.InsideDecimalOrNumber,
		in.InsideName,
		in.InsideQuotation,
		in.InsideNegation,
		in.InsideConditionalPremise,
		in.FillerOnlyStart,
		uint64(in.WordCount),
		uint64(in.MinWords),
		uint64(in.MaxWords),
	))
}

// CanCutLegacyClause evaluates the Fari 4 can_cut_legacy_clause refrain.
func CanCutLegacyClause(hasTerminalPunct bool, wordCount int, isFirstClause bool, legacyCap int) bool {
	if wordCount < 0 || legacyCap < 0 || wordCount > maxPolicyCount || legacyCap > maxPolicyCount {
		return false
	}
	return approved(planpolicy.CanCutLegacyClause(
		hasTerminalPunct,
		uint64(wordCount),
		isFirstClause,
		uint64(legacyCap),
	))
}

// NodeReuseInput captures the B2 DAG node reuse guards evaluated by Fari 4.
type NodeReuseInput struct {
	DAGEnabled              bool
	SourceRevUnchanged      bool
	ParentVersionsUnchanged bool
	Invalidated             bool
	IsNonverbalReadOnly     bool
	IsSpeakableClause       bool
	ConstraintChanged       bool
}

// CanReuseNode evaluates the Fari 4 can_reuse_node refrain.
func CanReuseNode(in NodeReuseInput) bool {
	return approved(planpolicy.CanReuseNode(
		in.DAGEnabled,
		in.SourceRevUnchanged,
		in.ParentVersionsUnchanged,
		in.Invalidated,
		in.IsNonverbalReadOnly,
		in.IsSpeakableClause,
		in.ConstraintChanged,
	))
}

// MustRegenerateClause evaluates the Fari 4 must_regenerate_clause refrain.
func MustRegenerateClause(isSpeakableClause, constraintChanged, invalidated, dagEnabled bool) bool {
	return approved(planpolicy.MustRegenerateClause(
		isSpeakableClause,
		constraintChanged,
		invalidated,
		dagEnabled,
	))
}

// Pure Go reference implementations retained for Go-vs-Fari equivalence tests.
func canCutClauseRef(in ClauseCutInput) bool {
	if in.WordCount < 0 || in.MinWords < 0 || in.MaxWords < 0 ||
		in.WordCount > maxPolicyCount || in.MinWords > maxPolicyCount || in.MaxWords > maxPolicyCount {
		return false
	}
	return in.SyntacticComplete &&
		!in.InsideDecimalOrNumber &&
		!in.InsideName &&
		!in.InsideQuotation &&
		!in.InsideNegation &&
		!in.InsideConditionalPremise &&
		!in.FillerOnlyStart &&
		in.MinWords > 0 &&
		in.MaxWords >= in.MinWords &&
		in.WordCount >= in.MinWords &&
		in.WordCount <= in.MaxWords
}

func canCutLegacyClauseRef(hasTerminalPunct bool, wordCount int, isFirstClause bool, legacyCap int) bool {
	if wordCount < 0 || legacyCap < 0 || wordCount > maxPolicyCount || legacyCap > maxPolicyCount {
		return false
	}
	return wordCount > 0 && (hasTerminalPunct || (isFirstClause && legacyCap > 0 && wordCount >= legacyCap))
}

func canReuseNodeRef(in NodeReuseInput) bool {
	return in.DAGEnabled &&
		in.SourceRevUnchanged &&
		in.ParentVersionsUnchanged &&
		!in.Invalidated &&
		in.IsNonverbalReadOnly &&
		!in.IsSpeakableClause &&
		!(in.IsSpeakableClause && in.ConstraintChanged)
}

func mustRegenerateClauseRef(isSpeakableClause, constraintChanged, invalidated, dagEnabled bool) bool {
	return isSpeakableClause && (constraintChanged || invalidated || !dagEnabled)
}
