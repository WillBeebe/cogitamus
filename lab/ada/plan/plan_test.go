package plan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	got := hex.EncodeToString(sum[:])
	want := PolicySourceSHA256()
	if got != want {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s (run go generate)", got, want)
	}
}

func TestFariGoEquivalenceExhaustive(t *testing.T) {
	bools := []bool{false, true}

	// 1. Exhaustive boolean sweep + count edge cases for can_cut_clause.
	wordCounts := []int{-1, 0, 2, 3, 7, 12, 13, maxPolicyCount + 1}
	for _, sc := range bools {
		for _, dec := range bools {
			for _, name := range bools {
				for _, quo := range bools {
					for _, neg := range bools {
						for _, cnd := range bools {
							for _, fil := range bools {
								for _, wc := range wordCounts {
									in := ClauseCutInput{
										SyntacticComplete:        sc,
										InsideDecimalOrNumber:    dec,
										InsideName:               name,
										InsideQuotation:          quo,
										InsideNegation:           neg,
										InsideConditionalPremise: cnd,
										FillerOnlyStart:          fil,
										WordCount:                wc,
										MinWords:                 3,
										MaxWords:                 12,
									}
									if got, want := CanCutClause(in), canCutClauseRef(in); got != want {
										t.Fatalf("CanCutClause(%+v) = %v, want %v", in, got, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// 2. Sweep can_cut_legacy_clause.
	for _, punct := range bools {
		for _, first := range bools {
			for _, wc := range []int{-1, 0, 1, 6, 7, 8, maxPolicyCount + 1} {
				if got, want := CanCutLegacyClause(punct, wc, first, 7), canCutLegacyClauseRef(punct, wc, first, 7); got != want {
					t.Fatalf("CanCutLegacyClause(%v, %d, %v, 7) = %v, want %v", punct, wc, first, got, want)
				}
			}
		}
	}

	// 3. Exhaustive sweep for can_reuse_node (2^7 = 128 combinations).
	for _, en := range bools {
		for _, sr := range bools {
			for _, pv := range bools {
				for _, inv := range bools {
					for _, nv := range bools {
						for _, sp := range bools {
							for _, cc := range bools {
								in := NodeReuseInput{
									DAGEnabled:              en,
									SourceRevUnchanged:      sr,
									ParentVersionsUnchanged: pv,
									Invalidated:             inv,
									IsNonverbalReadOnly:     nv,
									IsSpeakableClause:       sp,
									ConstraintChanged:       cc,
								}
								got := CanReuseNode(in)
								want := canReuseNodeRef(in)
								if got != want {
									t.Fatalf("CanReuseNode(%+v) = %v, want %v", in, got, want)
								}
								// Hard invariant: speakable clause must NEVER be reusable.
								if sp && got {
									t.Fatalf("CanReuseNode allowed reusing speakable clause: %+v", in)
								}
							}
						}
					}
				}
			}
		}
	}

	// 4. Exhaustive sweep for must_regenerate_clause (2^4 = 16 combinations).
	for _, sp := range bools {
		for _, cc := range bools {
			for _, inv := range bools {
				for _, en := range bools {
					if got, want := MustRegenerateClause(sp, cc, inv, en), mustRegenerateClauseRef(sp, cc, inv, en); got != want {
						t.Fatalf("MustRegenerateClause(%v,%v,%v,%v) = %v, want %v", sp, cc, inv, en, got, want)
					}
				}
			}
		}
	}
}

func TestFariGoEquivalenceOnFixtureCorpora(t *testing.T) {
	// Verify Fari and Go reference agree on every candidate cut across the 30 B1 streams.
	for _, stream := range B1Corpus() {
		words := strings.Fields(stream.FullText)
		for i := 1; i < len(words); i++ {
			prefix := strings.Join(words[:i], " ")
			lastRaw := words[i-1]
			lastClean := cleanWord(lastRaw)
			nextRaw := words[i]
			nextClean := cleanWord(nextRaw)
			in := ClauseCutInput{
				SyntacticComplete:        !isDanglingBoundary(words[:i], lastRaw, lastClean, nextRaw),
				InsideDecimalOrNumber:    isInsideDecimalOrNumber(lastRaw, nextRaw, nextClean),
				InsideName:               isInsideName(words[:i], lastRaw, nextRaw),
				InsideQuotation:          isInsideQuotation(prefix, lastClean, nextRaw),
				InsideNegation:           isInsideNegation(words[:i], lastRaw, lastClean),
				InsideConditionalPremise: isInsideConditionalPremise(prefix, words[:i]),
				FillerOnlyStart:          isFillerOnlyPrefix(prefix),
				WordCount:                i,
				MinWords:                 SyntacticMinClauseWords,
				MaxWords:                 SyntacticMaxClauseWords,
			}
			if got, want := CanCutClause(in), canCutClauseRef(in); got != want {
				t.Fatalf("stream %s cut@%d: Fari=%v GoRef=%v", stream.ID, i, got, want)
			}
		}
	}

	// Verify Fari and Go reference agree on every node across all 24 B2 fixtures.
	for _, fx := range B2Corpus() {
		dag, err := buildFixtureDAG(fx, true)
		if err != nil {
			t.Fatalf("buildFixtureDAG(%s): %v", fx.ID, err)
		}
		if _, err := dag.ApplyRevision([]string{fx.ChangedConstraintID}, 2); err != nil {
			t.Fatalf("ApplyRevision(%s): %v", fx.ID, err)
		}
		topo, err := dag.TopologicalOrder()
		if err != nil {
			t.Fatalf("TopologicalOrder(%s): %v", fx.ID, err)
		}
		for _, id := range topo {
			n, _ := dag.GetNode(id)
			in := NodeReuseInput{
				DAGEnabled:              true,
				SourceRevUnchanged:      id != fx.ChangedConstraintID && !n.Invalidated,
				ParentVersionsUnchanged: dag.parentVersionsMatch(&n),
				Invalidated:             n.Invalidated,
				IsNonverbalReadOnly:     n.Kind.IsNonverbalReadOnly(),
				IsSpeakableClause:       n.Kind.IsSpeakableClause(),
				ConstraintChanged:       true,
			}
			if got, want := CanReuseNode(in), canReuseNodeRef(in); got != want {
				t.Fatalf("fixture %s node %s: Fari=%v GoRef=%v", fx.ID, id, got, want)
			}
		}
	}
}

func splitAllTokens(sp ClauseSplitter, tokens []string) []string {
	sp.Reset()
	var out []string
	for _, tok := range tokens {
		out = append(out, sp.Add(tok)...)
	}
	out = append(out, sp.Flush()...)
	return out
}

func TestB1SyntacticGuards(t *testing.T) {
	t.Run("protects_decimals", func(t *testing.T) {
		toks := []string{"Pi", " equals", " about", " 3", ".", "14159", ",", " which", " relates", " circles", "."}
		got := splitAllTokens(NewSyntacticBoundarySplitter(), toks)
		if len(got) < 2 {
			t.Fatalf("expected >=2 clauses, got %v", got)
		}
		if !strings.Contains(got[0], "3.14159") {
			t.Fatalf("decimal 3.14159 broken across clauses: %v", got)
		}
		// Verify PunctuationOnlySplitter DOES break 3.14159 (confirming test discriminates).
		punct := splitAllTokens(NewPunctuationOnlySplitter(), toks)
		if !strings.HasSuffix(punct[0], "3.") {
			t.Fatalf("expected punctuation-only splitter to break decimal, got %v", punct)
		}
	})

	t.Run("protects_negations", func(t *testing.T) {
		toks := []string{"Do", " not", " stop", " recording", " early", ",", " because", " the", " chord", " fades", "."}
		got := splitAllTokens(NewSyntacticBoundarySplitter(), toks)
		if len(got) < 2 {
			t.Fatalf("expected >=2 clauses, got %v", got)
		}
		if !strings.Contains(got[0], "Do not stop recording early") {
			t.Fatalf("negation split improperly: %v", got)
		}
	})

	t.Run("protects_conditional_advice", func(t *testing.T) {
		toks := []string{"If", " it", " rains", ",", " bring", " a", " coat", " before", " heading", " outside", "."}
		got := splitAllTokens(NewSyntacticBoundarySplitter(), toks)
		if len(got) < 2 {
			t.Fatalf("expected >=2 clauses, got %v", got)
		}
		if got[0] != "If it rains, bring a coat" {
			t.Fatalf("conditional advice cut=%q, want %q", got[0], "If it rains, bring a coat")
		}
	})

	t.Run("protects_quotations", func(t *testing.T) {
		toks := []string{"Keep", " \"", "soft", " and", " steady", "\"", " together", ",", " then", " swell", " on", " bar", " four", "."}
		got := splitAllTokens(NewSyntacticBoundarySplitter(), toks)
		if len(got) < 2 {
			t.Fatalf("expected >=2 clauses, got %v", got)
		}
		if strings.Count(got[0], "\"")%2 != 0 {
			t.Fatalf("unmatched quote in first clause: %q", got[0])
		}
		if !strings.Contains(got[0], "\"soft and steady\"") {
			t.Fatalf("quotation split across clauses: %v", got)
		}
	})

	t.Run("protects_names_and_titles", func(t *testing.T) {
		toks := []string{"Dr.", " Ada", " Lovelace", " wrote", " the", " algorithm", ",", " while", " studying", " engines", "."}
		got := splitAllTokens(NewSyntacticBoundarySplitter(), toks)
		if len(got) < 2 {
			t.Fatalf("expected >=2 clauses, got %v", got)
		}
		if !strings.HasPrefix(got[0], "Dr. Ada Lovelace") {
			t.Fatalf("proper name/title broken: %v", got)
		}
	})

	t.Run("rejects_filler_starts", func(t *testing.T) {
		for _, filler := range []string{"Sure", "Well", "Okay", "Certainly"} {
			toks := []string{filler, ",", " middle", " C", " vibrates", " at", " 261", ".", "63", " hertz", ",", " and", " sits", " centrally", "."}
			got := splitAllTokens(NewSyntacticBoundarySplitter(), toks)
			if len(got) == 0 {
				t.Fatalf("empty output for filler %q", filler)
			}
			if strings.HasPrefix(strings.ToLower(got[0]), strings.ToLower(filler)) {
				t.Fatalf("filler %q leaked into first clause: %q", filler, got[0])
			}
		}
	})

	t.Run("legacy_seven_word_fallback", func(t *testing.T) {
		fb := NewB1Splitter(false)
		if fb.Name() != string(ModeLegacy7Word) {
			t.Fatalf("fallback splitter = %q, want %q", fb.Name(), ModeLegacy7Word)
		}
		toks := []string{"Leaves", " lose", " green", " chlorophyll", " because", " shorter", " autumn", " days", " slow", " photosynthesis", "."}
		got := splitAllTokens(fb, toks)
		if len(got) < 2 {
			t.Fatalf("expected legacy 7-word split, got %v", got)
		}
		if wc := countWords(got[0]); wc != LegacyFirstClauseWordCap {
			t.Fatalf("legacy first clause word count = %d (%q), want %d", wc, got[0], LegacyFirstClauseWordCap)
		}
	})
}

func TestB1BenchmarkAndArtifactRedaction(t *testing.T) {
	corpus := B1Corpus()
	if len(corpus) != 30 {
		t.Fatalf("B1Corpus len = %d, want 30", len(corpus))
	}

	res, art, err := RunB1(202607, "test-rev-b1")
	if err != nil {
		t.Fatalf("RunB1 failed: %v", err)
	}

	syn := res.ArmSummaries[ModeSyntacticBoundary]
	leg := res.ArmSummaries[ModeLegacy7Word]
	pun := res.ArmSummaries[ModePunctuationOnly]

	t.Logf("B1 Results (30 streams): legacy_med=%.1fms punct_med=%.1fms syntactic_med=%.1fms | paired_gain=%.1fms 95%%CI=[%.1f, %.1f] | syn_defects(num=%d rev=%d fil=%d gap=%d) leg_defects(num=%d rev=%d fil=%d gap=%d) pun_defects(num=%d rev=%d fil=%d gap=%d)",
		leg.MedianMeaningfulOnsetMS, pun.MedianMeaningfulOnsetMS, syn.MedianMeaningfulOnsetMS,
		res.SyntacticVsLegacyBoot.MedianGainMS, res.SyntacticVsLegacyBoot.Low95, res.SyntacticVsLegacyBoot.High95,
		syn.BrokenNumbers, syn.ReversedMeanings, syn.FillerStarts, syn.AudibleGaps,
		leg.BrokenNumbers, leg.ReversedMeanings, leg.FillerStarts, leg.AudibleGaps,
		pun.BrokenNumbers, pun.ReversedMeanings, pun.FillerStarts, pun.AudibleGaps,
	)

	if !res.ObjectiveGatePassed {
		t.Fatalf("expected B1 objective gates to pass, reasons: %v", res.GateReasons)
	}
	if res.SyntacticVsLegacyBoot.MedianGainMS < B1MinMedianOnsetGainMS {
		t.Fatalf("median gain %.1f ms < %.1f ms", res.SyntacticVsLegacyBoot.MedianGainMS, B1MinMedianOnsetGainMS)
	}
	if !res.SyntacticVsLegacyBoot.IntervalAboveZero {
		t.Fatalf("95%% CI [%.1f, %.1f] not strictly above zero", res.SyntacticVsLegacyBoot.Low95, res.SyntacticVsLegacyBoot.High95)
	}
	if syn.BrokenNumbers != 0 || syn.ReversedMeanings != 0 || syn.FillerStarts != 0 || syn.UnmatchedQuotes != 0 || syn.SplitNames != 0 {
		t.Fatalf("syntactic arm had safety/quality defects: %+v", syn)
	}
	if syn.AudibleGaps > leg.AudibleGaps {
		t.Fatalf("syntactic audible gaps (%d) exceeded legacy control (%d)", syn.AudibleGaps, leg.AudibleGaps)
	}
	if !res.BlindedHumanReviewPending || len(art.Summary.PendingChecks) == 0 {
		t.Fatalf("expected honest pending blinded human reviewer check")
	}

	// Verify artifact write/read round-trip and redaction validation.
	dir := t.TempDir()
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir(B1): %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(B1): %v", err)
	}
	if len(loaded.Rows) != 90 {
		t.Fatalf("loaded B1 rows = %d, want 90 (30 streams x 3 arms)", len(loaded.Rows))
	}
}

func TestB2DAGCycleRejectionAndValidation(t *testing.T) {
	dag := NewPlanDAG(true)

	// Self-dependency rejected.
	if err := dag.AddNode(Node{ID: "c1", Kind: KindConstraint, Revision: 1, ParentIDs: []string{"c1"}}); err == nil {
		t.Fatalf("expected self-dependency cycle error")
	}
	// Unknown parent rejected.
	if err := dag.AddNode(Node{ID: "r1", Kind: KindRetrieval, Revision: 1, ParentIDs: []string{"missing"}}); err == nil {
		t.Fatalf("expected unknown parent error")
	}
	// Valid chain c1 -> r1 -> f1.
	for _, n := range []Node{
		{ID: "c1", Kind: KindConstraint, Revision: 1, Payload: "cello"},
		{ID: "r1", Kind: KindRetrieval, Revision: 1, ParentIDs: []string{"c1"}, ComputeCostMS: 50, Payload: "profile:cello"},
		{ID: "f1", Kind: KindFact, Revision: 1, ParentIDs: []string{"r1"}, ComputeCostMS: 25, Payload: "target=cello"},
	} {
		if err := dag.AddNode(n); err != nil {
			t.Fatalf("AddNode(%s): %v", n.ID, err)
		}
	}
	// Duplicate ID rejected.
	if err := dag.AddNode(Node{ID: "c1", Kind: KindConstraint, Revision: 1}); err == nil {
		t.Fatalf("expected duplicate ID error")
	}
	// Cycle via AddEdge f1 -> c1 rejected, and DAG remains valid after rollback.
	if err := dag.AddEdge("f1", "c1"); err == nil {
		t.Fatalf("expected cycle error on f1 -> c1")
	}
	order, err := dag.TopologicalOrder()
	if err != nil || !slices.Equal(order, []string{"c1", "r1", "f1"}) {
		t.Fatalf("DAG corrupted after rejected cycle: order=%v err=%v", order, err)
	}
}

func TestB2ConsumerInterfacesAndFallbackParity(t *testing.T) {
	fx := B2Corpus()[0] // target: cello -> piano (includes diamond fact)

	// 1. Enabled=true path: verify ActiveConstraints, ValidNonverbalNodes, DraftClauseForRevision, Clone.
	dag, err := buildFixtureDAG(fx, true)
	if err != nil {
		t.Fatalf("buildFixtureDAG: %v", err)
	}
	dc1, ok := dag.DraftClauseForRevision(1)
	if !ok || dc1.Revision != 1 || !strings.Contains(dc1.Text, "cello") {
		t.Fatalf("expected rev 1 draft clause with cello, got ok=%v %+v", ok, dc1)
	}

	// Clone for B3 branching independence check.
	branch := dag.Clone()

	rep, err := dag.ApplyRevision([]string{"c_target"}, 2)
	if err != nil {
		t.Fatalf("ApplyRevision: %v", err)
	}
	if rep.ReusedSpeakableCount != 0 {
		t.Fatalf("speakable clause reused: %d", rep.ReusedSpeakableCount)
	}
	// Stale rev-1 draft clause must no longer be served after rev 2 invalidation.
	if _, ok := dag.DraftClauseForRevision(1); ok {
		t.Fatalf("DraftClauseForRevision(1) must return false after revision 2")
	}
	// Verify ValidNonverbalNodes contains NO KindClause and NO invalidated nodes.
	validNV := dag.ValidNonverbalNodes()
	if len(validNV) == 0 {
		t.Fatalf("expected reusable nonverbal nodes for unchanged constraints")
	}
	for _, n := range validNV {
		if n.Kind == KindClause {
			t.Fatalf("ValidNonverbalNodes leaked KindClause %q", n.ID)
		}
		if n.Invalidated {
			t.Fatalf("ValidNonverbalNodes returned invalidated node %q", n.ID)
		}
		if n.ID == "c_target" || n.ID == "r_target_voice" || n.ID == "f_target" || n.ID == "f_compat_diamond" {
			t.Fatalf("affected node %q falsely reported as reusable", n.ID)
		}
	}
	// Cloned branch must remain untouched at revision 1.
	if branch.Revision != 1 {
		t.Fatalf("Clone mutated when original advanced: rev=%d", branch.Revision)
	}

	// Regenerate at revision 2 and verify rev-2 DraftClauseForRevision and ActiveConstraints.
	if _, err := regenerateInvalidated(dag, fx, 2); err != nil {
		t.Fatalf("regenerateInvalidated: %v", err)
	}
	dc2, ok := dag.DraftClauseForRevision(2)
	if !ok || dc2.Revision != 2 || !strings.Contains(dc2.Text, "piano") || strings.Contains(dc2.Text, "cello") {
		t.Fatalf("invalid rev 2 draft clause: ok=%v %+v", ok, dc2)
	}
	if dc2.ConstraintDigest == dc1.ConstraintDigest {
		t.Fatalf("constraint digest failed to change across cello->piano revision")
	}
	if len(dag.ActiveConstraints()) != 5 {
		t.Fatalf("ActiveConstraints count = %d, want 5", len(dag.ActiveConstraints()))
	}

	// 2. Fallback parity (Enabled=false): discards entire draft on every revision.
	fbDAG, err := buildFixtureDAG(fx, false)
	if err != nil {
		t.Fatalf("buildFixtureDAG(fallback): %v", err)
	}
	fbRep, err := fbDAG.ApplyRevision([]string{"c_target"}, 2)
	if err != nil {
		t.Fatalf("fallback ApplyRevision: %v", err)
	}
	if len(fbRep.ReusedNonverbalIDs) != 0 || fbRep.ReusedWorkMS != 0 {
		t.Fatalf("fallback must discard 100%% of draft, reused=%v work=%.1f", fbRep.ReusedNonverbalIDs, fbRep.ReusedWorkMS)
	}
	if fbRep.DiscardedWorkMS != fbRep.TotalPriorWorkMS {
		t.Fatalf("fallback discarded %.1f ms != total prior work %.1f ms", fbRep.DiscardedWorkMS, fbRep.TotalPriorWorkMS)
	}
}

func TestB2BenchmarkOracleSnapshotsAndRedaction(t *testing.T) {
	corpus := B2Corpus()
	if len(corpus) != 24 {
		t.Fatalf("B2Corpus len = %d, want 24", len(corpus))
	}
	catCounts := map[string]int{}
	for _, fx := range corpus {
		catCounts[fx.Category]++
	}
	for _, cat := range []string{"target", "quantity", "negation", "style"} {
		if catCounts[cat] != 6 {
			t.Fatalf("category %q count = %d, want 6", cat, catCounts[cat])
		}
	}

	res, art, err := RunB2(202607, "test-rev-b2")
	if err != nil {
		t.Fatalf("RunB2 failed: %v", err)
	}

	t.Logf("B2 Results (24 suffix changes): oracle=%.1f%% (%d/%d) constraints=%d/%d escaped=%d reused_clauses=%d median_discarded_reduction=%.1f%% (saved=%.1fms 95%%CI=[%.1f, %.1f]) dag_overhead_med=%.1fus max=%.1fus",
		res.OracleInvalidationAccuracy*100, res.OracleMatches, res.FixtureCount,
		res.FinalConstraintsSatisfied, res.FixtureCount,
		res.SupersededFactsEscaped, res.ReusedSpeakableClauses,
		res.MedianDiscardedWorkReductionPct,
		res.DiscardedWorkBootstrap.MedianGainMS, res.DiscardedWorkBootstrap.Low95, res.DiscardedWorkBootstrap.High95,
		res.DAGOverheadMedianUS, res.DAGOverheadMaxUS,
	)

	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected B2 gates to pass, decision=%s reasons=%v", res.Decision, res.GateReasons)
	}
	if res.OracleMatches != 24 || res.OracleInvalidationAccuracy != 1.0 {
		t.Fatalf("oracle accuracy = %.3f (%d/24), want 100%%", res.OracleInvalidationAccuracy, res.OracleMatches)
	}
	if res.FinalConstraintsSatisfied != 24 {
		t.Fatalf("final constraints satisfied = %d/24, want 24/24", res.FinalConstraintsSatisfied)
	}
	if res.SupersededFactsEscaped != 0 {
		t.Fatalf("superseded facts escaped = %d, want 0", res.SupersededFactsEscaped)
	}
	if res.ReusedSpeakableClauses != 0 {
		t.Fatalf("reused speakable clauses = %d, want 0", res.ReusedSpeakableClauses)
	}
	if res.MedianDiscardedWorkReductionPct < B2MinDiscardedWorkReductionPct {
		t.Fatalf("median discarded work reduction %.1f%% < %.1f%%", res.MedianDiscardedWorkReductionPct, B2MinDiscardedWorkReductionPct)
	}
	if res.DAGOverheadMedianMS >= 5.0 {
		t.Fatalf("DAG overhead %.3f ms unexpectedly high", res.DAGOverheadMedianMS)
	}

	// Verify 3 reversal snapshots (target, quantity, negation) with valid JSON & ASCII diffs.
	if len(res.ReversalSnapshots) != 3 {
		t.Fatalf("reversal snapshots = %d, want 3", len(res.ReversalSnapshots))
	}
	seenCats := map[string]bool{}
	for _, snap := range res.ReversalSnapshots {
		seenCats[snap.Category] = true
		if snap.ASCIIDiff == "" || !strings.Contains(snap.ASCIIDiff, "[REUSED]") || !strings.Contains(snap.ASCIIDiff, "[REGEN ]") {
			t.Fatalf("snapshot %s missing expected diff markers:\n%s", snap.FixtureID, snap.ASCIIDiff)
		}
		if _, err := json.Marshal(snap); err != nil {
			t.Fatalf("snapshot %s JSON marshal failed: %v", snap.FixtureID, err)
		}
	}
	for _, wantCat := range []string{"target", "quantity", "negation"} {
		if !seenCats[wantCat] {
			t.Fatalf("missing reversal snapshot for category %q", wantCat)
		}
	}

	// Verify NextEligibleIDs supplies B3, C3, D3.
	if !slices.Equal(art.Summary.NextEligibleIDs, []string{"B3", "C3", "D3"}) {
		t.Fatalf("NextEligibleIDs = %v, want [B3 C3 D3]", art.Summary.NextEligibleIDs)
	}

	// Verify artifact write/read round-trip and redaction validation.
	dir := t.TempDir()
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir(B2): %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(B2): %v", err)
	}
	if len(loaded.Rows) != 48 {
		t.Fatalf("loaded B2 rows = %d, want 48 (24 fixtures x 2 arms)", len(loaded.Rows))
	}
}
