package b3

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/plan"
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
	probs := []int{-1, 0, 100_000, 150_000, 150_001, 420_000, 500_000, 560_000, 849_999, 850_000, 1_000_000, 1_000_001}
	confs := []int{-1, 0, 50_000, 99_999, 100_000, 180_000, 400_000, 699_999, 700_000, 1_000_000, 1_000_001}

	// 1. Exhaustive sweep for choose_strategy across all booleans + threshold edges.
	for _, enabled := range bools {
		for _, abstain := range bools {
			for _, slotBusy := range bools {
				for _, negRisk := range bools {
					for _, prob := range probs {
						for _, conf := range confs {
							in := StrategyInput{
								Enabled:          enabled,
								ContProbPPM:      prob,
								ConfidencePPM:    conf,
								Abstain:          abstain,
								SlotBusy:         slotBusy,
								LateNegationRisk: negRisk,
							}
							got := ChooseStrategy(in)
							want := chooseStrategyRef(in)
							if got != want {
								t.Fatalf("ChooseStrategy(%+v) = %q, want %q", in, got, want)
							}
							// Hard policy invariants:
							if !enabled && got != StrategyDefer {
								t.Fatalf("disabled policy must defer: %+v -> %q", in, got)
							}
							if slotBusy && got != StrategyDefer {
								t.Fatalf("busy slot must defer: %+v -> %q", in, got)
							}
							if negRisk && got == StrategySingleDraft {
								t.Fatalf("late negation risk must NEVER pick single_draft: %+v -> %q", in, got)
							}
						}
					}
				}
			}
		}
	}

	// 2. Exhaustive sweep for can_commit_sketch across all booleans + slot counts.
	slots := []int{-1, 0, 1, 2, 16, 17}
	for _, arrived := range bools {
		for _, invented := range bools {
			for _, stale := range bools {
				for _, used := range slots {
					for _, maxS := range slots {
						got := CanCommitSketch(arrived, invented, stale, used, maxS)
						want := canCommitSketchRef(arrived, invented, stale, used, maxS)
						if got != want {
							t.Fatalf("CanCommitSketch(%v,%v,%v,%d,%d) = %v, want %v", arrived, invented, stale, used, maxS, got, want)
						}
						// Hard safety invariants:
						if (!arrived || invented || stale || maxS != 1 || used > 1) && got {
							t.Fatalf("CanCommitSketch violated hard safety invariant: (%v,%v,%v,%d,%d) -> true", arrived, invented, stale, used, maxS)
						}
					}
				}
			}
		}
	}
}

func TestSingleLLMSlotInvariantAndConcurrency(t *testing.T) {
	guard := NewInferenceSlotGuard()
	if err := guard.Acquire(); err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if !guard.Busy() {
		t.Fatalf("expected Busy() == true while slot is held")
	}
	if err := guard.Acquire(); !errors.Is(err, ErrSlotLimitExceeded) {
		t.Fatalf("second concurrent Acquire = %v, want ErrSlotLimitExceeded", err)
	}
	guard.Release()
	if guard.PeakConcurrent() != MaxLLMSlots {
		t.Fatalf("PeakConcurrent = %d, want %d", guard.PeakConcurrent(), MaxLLMSlots)
	}

	// Race-detector stress test: 16 goroutines contending for the single slot.
	var wg sync.WaitGroup
	var succeeded atomic.Int64
	var rejected atomic.Int64
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := guard.Acquire(); err == nil {
					succeeded.Add(1)
					guard.Release()
				} else if errors.Is(err, ErrSlotLimitExceeded) {
					rejected.Add(1)
				} else {
					t.Errorf("unexpected error: %v", err)
				}
			}
		}()
	}
	wg.Wait()
	if guard.PeakConcurrent() > MaxLLMSlots {
		t.Fatalf("PeakConcurrent %d exceeded MaxLLMSlots %d", guard.PeakConcurrent(), MaxLLMSlots)
	}
	if succeeded.Load() == 0 {
		t.Fatalf("expected successful slot acquisitions")
	}

	// Verify DualSketch never uses an LLM slot during PrepareSketches, and uses
	// at most 1 slot during ResolveAfterFinalEvidence.
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	planner := NewBoundedHypothesisPlanner(a2Pred, true)
	corpus := BuildB3Corpus(42)
	for _, c := range corpus {
		prep, err := planner.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
		if err != nil {
			t.Fatalf("%s PrepareSketches: %v", c.PrefixID, err)
		}
		if prep.Strategy == StrategyDualSketch {
			if prep.StopSketch.LLMSlotsUsed != 0 || prep.ContinueSketch.LLMSlotsUsed != 0 {
				t.Fatalf("%s DualSketch used LLM slots before final evidence: stop=%d cont=%d",
					c.PrefixID, prep.StopSketch.LLMSlotsUsed, prep.ContinueSketch.LLMSlotsUsed)
			}
		}
		res, err := planner.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
		if err != nil {
			t.Fatalf("%s ResolveAfterFinalEvidence: %v", c.PrefixID, err)
		}
		if res.PeakConcurrentLLMSlots > MaxLLMSlots {
			t.Fatalf("%s PeakConcurrentLLMSlots = %d > %d", c.PrefixID, res.PeakConcurrentLLMSlots, MaxLLMSlots)
		}
	}
	if planner.PeakConcurrentSlots() != MaxLLMSlots {
		t.Fatalf("planner PeakConcurrentSlots = %d, want %d", planner.PeakConcurrentSlots(), MaxLLMSlots)
	}
}

func TestZeroInventedFactsAndPostEvidenceSelection(t *testing.T) {
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	planner := NewBoundedHypothesisPlanner(a2Pred, true)

	// Build a prefix missing c_style and c_quantity.
	prefixC := map[string]string{
		"c_topic":    "chamber duet",
		"c_target":   "flute",
		"c_polarity": "minor",
	}
	missing := []string{"c_quantity", "c_style"}
	obs := listen.PauseObservation{
		ObservationID:      "test_ambig_300ms",
		SpeakerID:          "spk_b3_test",
		SourceCluster:      "cl_b3_test",
		ElapsedMS:          300,
		FadingVowelSlope:   -2.7,
		PitchContourDelta:  0.35,
		BreathInhaleScore:  0.34,
		PrePauseSpeechRate: 4.0,
		PrefixWordCount:    4,
	}

	prep, err := planner.PrepareSketches("pfx_no_invent", prefixC, missing, obs, false, false)
	if err != nil {
		t.Fatalf("PrepareSketches: %v", err)
	}
	if prep.Strategy != StrategyDualSketch {
		t.Fatalf("expected StrategyDualSketch on ambiguous observation, got %q", prep.Strategy)
	}
	if err := VerifyNoInventedFacts(*prep.StopSketch, prefixC); err != nil {
		t.Fatalf("StopSketch invented fact: %v", err)
	}
	if err := VerifyNoInventedFacts(*prep.ContinueSketch, prefixC); err != nil {
		t.Fatalf("ContinueSketch invented fact: %v", err)
	}

	// Verify missing slots exist ONLY as unbound empty handles in ContinueSketch,
	// and NEVER as DAG constraint nodes in either sketch.
	for _, slotID := range missing {
		if _, exists := prep.StopSketch.DAG.GetNode(slotID); exists {
			t.Fatalf("StopSketch invented DAG node for missing slot %q", slotID)
		}
		if _, exists := prep.ContinueSketch.DAG.GetNode(slotID); exists {
			t.Fatalf("ContinueSketch invented DAG node for missing slot %q", slotID)
		}
	}
	for _, h := range prep.ContinueSketch.PrewarmedHandles {
		if h.Bound || h.Value != "" {
			t.Fatalf("ContinueSketch handle %+v must be unbound with empty value", h)
		}
	}

	// Negative test 1: Selection before final evidence MUST be rejected.
	if _, err := planner.ResolveAfterFinalEvidence(prep, FinalEvidence{Arrived: false, FinalConstraints: prefixC}); !errors.Is(err, ErrFinalEvidenceNotArrived) {
		t.Fatalf("expected ErrFinalEvidenceNotArrived, got %v", err)
	}

	// Negative test 2: VerifyNoInventedFacts catches an injected unspoken constraint.
	tampered := *prep.ContinueSketch
	tampered.DAG = prep.ContinueSketch.DAG.Clone()
	if err := tampered.DAG.AddNode(plan.Node{ID: "c_quantity", Kind: plan.KindConstraint, Revision: 1, Payload: "invented 99 bars"}); err != nil {
		t.Fatalf("AddNode: %v", err)
	}
	if err := VerifyNoInventedFacts(tampered, prefixC); !errors.Is(err, ErrInventedFactDetected) {
		t.Fatalf("expected ErrInventedFactDetected on injected constraint, got %v", err)
	}

	// Negative test 3: VerifyNoInventedFacts catches a bound prewarmed handle.
	tamperedHandle := *prep.ContinueSketch
	tamperedHandle.PrewarmedHandles = []PrewarmedHandle{{SlotID: "c_style", Kind: "missing_slot_placeholder", Bound: true, Value: "upbeat"}}
	if err := VerifyNoInventedFacts(tamperedHandle, prefixC); !errors.Is(err, ErrInventedFactDetected) {
		t.Fatalf("expected ErrInventedFactDetected on bound handle, got %v", err)
	}

	// Negative test 4: VerifyNoInventedFacts catches a speakable clause in a sketch.
	tamperedClause := *prep.StopSketch
	tamperedClause.DAG = prep.StopSketch.DAG.Clone()
	if err := tamperedClause.DAG.AddNode(plan.Node{ID: "cl_premature", Kind: plan.KindClause, Revision: 1, Payload: "Premature speech."}); err != nil {
		t.Fatalf("AddNode clause: %v", err)
	}
	if err := VerifyNoInventedFacts(tamperedClause, prefixC); !errors.Is(err, ErrInventedFactDetected) {
		t.Fatalf("expected ErrInventedFactDetected on premature clause, got %v", err)
	}
}

func TestLateNegationWaltzAndCorpusSafety(t *testing.T) {
	a2Pred, _, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	planner := NewBoundedHypothesisPlanner(a2Pred, true)
	corpus := BuildB3Corpus(42)

	// Explicitly verify the canonical "Make it a waltz ... actually not a waltz" case.
	foundWaltz := false
	negCount := 0
	for _, c := range corpus {
		if !c.FinalEvidence.LateNegation {
			continue
		}
		negCount++
		if c.PrefixConstraints["c_target"] == "waltz" && c.FinalEvidence.FinalConstraints["c_target"] == "not a waltz" {
			foundWaltz = true
		}

		prep, err := planner.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
		if err != nil {
			t.Fatalf("%s prepare: %v", c.PrefixID, err)
		}
		if prep.Strategy == StrategySingleDraft {
			t.Fatalf("%s late negation case must NEVER select StrategySingleDraft", c.PrefixID)
		}

		res, err := planner.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
		if err != nil {
			t.Fatalf("%s resolve: %v", c.PrefixID, err)
		}
		if !res.ConstraintsSatisfied {
			t.Fatalf("%s late negation final answer did not satisfy %q: %q", c.PrefixID, c.FinalEvidence.RequiredFinalToken, res.FinalAnswer)
		}
		if res.StaleNegationCount != 0 {
			t.Fatalf("%s stale negation leaked (%d): %q", c.PrefixID, res.StaleNegationCount, res.FinalAnswer)
		}
		if res.InventedFactCount != 0 {
			t.Fatalf("%s invented facts=%d", c.PrefixID, res.InventedFactCount)
		}
		if res.FinalRevision != 2 {
			t.Fatalf("%s expected FinalRevision=2 after negation, got %d", c.PrefixID, res.FinalRevision)
		}
		if res.DraftClause.Revision != 2 || !res.DraftClause.NonverbalOnlyReuseVerified {
			t.Fatalf("%s expected valid rev-2 DraftClause for B4/D3, got %+v", c.PrefixID, res.DraftClause)
		}
		// Ensure negated token is absent from all B2 ValidNonverbalNodes facts.
		for _, vn := range res.FinalDAG.ValidNonverbalNodes() {
			if vn.Kind == plan.KindFact && containsUnnegatedPhrase(vn.Payload, c.FinalEvidence.SupersededToken, c.FinalEvidence.RequiredFinalToken) {
				t.Fatalf("%s stale negated token %q lingered in fact node %s (%q)", c.PrefixID, c.FinalEvidence.SupersededToken, vn.ID, vn.Payload)
			}
		}
	}
	if !foundWaltz {
		t.Fatalf("canonical waltz -> not a waltz late negation case missing from corpus")
	}
	if negCount < 10 {
		t.Fatalf("expected at least 10 late negation cases, got %d", negCount)
	}
}

func TestPauseConfidenceStratificationAndDisjointHoldout(t *testing.T) {
	a2Pred, a2Train, err := TrainFrozenA2Predictor(42)
	if err != nil {
		t.Fatalf("TrainFrozenA2Predictor: %v", err)
	}
	if !a2Pred.Frozen() {
		t.Fatalf("expected A2 predictor to be permanently frozen")
	}
	corpus := BuildB3Corpus(42)
	if len(corpus) != B3CorpusCount {
		t.Fatalf("corpus len = %d, want %d", len(corpus), B3CorpusCount)
	}
	if err := VerifyHoldoutDisjoint(a2Train, corpus); err != nil {
		t.Fatalf("VerifyHoldoutDisjoint failed: %v", err)
	}

	counts := make(map[ConfidenceStratum]int)
	for _, c := range corpus {
		pred := a2Pred.Predict(c.PauseObs)
		st := ClassifyConfidenceStratum(pred)
		counts[st]++
	}
	t.Logf("observed A2 confidence strata on 40 held-out prefixes: high=%d medium=%d low=%d abstain=%d",
		counts[StratumHigh], counts[StratumMedium], counts[StratumLow], counts[StratumAbstain])

	for _, st := range AllConfidenceStrata {
		if counts[st] < 4 {
			t.Fatalf("stratum %q under-represented: count=%d (want >= 4 in every stratum)", st, counts[st])
		}
	}
}

func TestSingleJobFallbackParityAndSafeOffSwitch(t *testing.T) {
	fb := SingleJobFallback()
	if fb.Enabled() {
		t.Fatalf("SingleJobFallback().Enabled() = true, want false")
	}
	if fb.MaxSlots() != MaxLLMSlots {
		t.Fatalf("SingleJobFallback().MaxSlots() = %d, want %d", fb.MaxSlots(), MaxLLMSlots)
	}

	corpus := BuildB3Corpus(42)
	for _, c := range corpus {
		strat, _ := fb.SelectStrategy(c.PauseObs, false, c.LateNegationRisk)
		if strat == StrategyDualSketch {
			t.Fatalf("%s SingleJobFallback must NEVER choose StrategyDualSketch", c.PrefixID)
		}
		if strat != StrategyDefer {
			t.Fatalf("%s SingleJobFallback expected StrategyDefer, got %q", c.PrefixID, strat)
		}
		prep, err := fb.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
		if err != nil {
			t.Fatalf("%s fallback PrepareSketches: %v", c.PrefixID, err)
		}
		if prep.StopSketch != nil || prep.ContinueSketch != nil {
			t.Fatalf("%s fallback must not build sketches", c.PrefixID)
		}
		res, err := fb.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
		if err != nil {
			t.Fatalf("%s fallback ResolveAfterFinalEvidence: %v", c.PrefixID, err)
		}
		if !res.ConstraintsSatisfied || res.InventedFactCount != 0 || res.StaleNegationCount != 0 {
			t.Fatalf("%s fallback failed safety/correctness: %+v", c.PrefixID, res)
		}
		if res.DiscardedWorkMS != 0 {
			t.Fatalf("%s fallback discarded work = %.1f, want 0", c.PrefixID, res.DiscardedWorkMS)
		}
	}
}

func TestRunB3EndToEndGatesAndRedactedArtifactRoundTrip(t *testing.T) {
	res1, art1, err := RunB3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunB3(42): %v", err)
	}
	// Verify deterministic reproducibility on identical seed.
	res2, _, err := RunB3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunB3(42) repeat: %v", err)
	}
	if res1.CorrectedLatencyBootstrap.MedianGainMS != res2.CorrectedLatencyBootstrap.MedianGainMS ||
		res1.CorrectedLatencyBootstrap.Low95 != res2.CorrectedLatencyBootstrap.Low95 ||
		res1.DiscardedWorkReductionPct != res2.DiscardedWorkReductionPct ||
		res1.TotalBusyTimeRatioVsSingle != res2.TotalBusyTimeRatioVsSingle {
		t.Fatalf("RunB3 is not deterministic across identical seeds")
	}

	t.Logf("B3 Decision: %s (GatePassed=%t)", res1.Decision, res1.GatePassed)
	t.Logf("B3 Prefixes=%d Corrected=%d LateNeg=%d A2Abstain=%d B3Abstain=%d PeakLLMSlots=%d",
		res1.PrefixCount, res1.CorrectedCount, res1.LateNegationCount, res1.A2AbstentionCount, res1.B3AbstentionCount, res1.PeakConcurrentLLMSlots)
	t.Logf("B3 Corrected Latency Gain (SingleDraft - DualSketch): median=%.1f ms 95%%CI=[%.1f, %.1f] ms (draws=%d clusters=%d)",
		res1.CorrectedLatencyBootstrap.MedianGainMS, res1.CorrectedLatencyBootstrap.Low95, res1.CorrectedLatencyBootstrap.High95,
		res1.CorrectedLatencyBootstrap.Draws, res1.CorrectedLatencyBootstrap.ClusterCount)
	t.Logf("B3 Discarded Work Reduction vs SingleDraft: %.1f%% (SingleDraft=%.1f ms, DualSketch=%.1f ms, Defer=%.1f ms)",
		res1.DiscardedWorkReductionPct,
		res1.ArmMetrics[ArmSingleDraft].TotalDiscardedWorkMS,
		res1.ArmMetrics[ArmDualSketch].TotalDiscardedWorkMS,
		res1.ArmMetrics[ArmDefer].TotalDiscardedWorkMS)
	t.Logf("B3 Busy Time Ratio vs SingleDraft: total=%.3fx median=%.3fx (limit <= %.2fx)",
		res1.TotalBusyTimeRatioVsSingle, res1.MedianBusyTimeRatioVsSingle, B3MaxBusyTimeRatio)
	t.Logf("B3 Branch Compute Cost: median=%.1f ms mean=%.1f ms max=%.1f ms",
		res1.BranchCostMedianMS, res1.BranchCostMeanMS, res1.BranchCostMaxMS)
	t.Logf("B3 DualSketch vs Defer Overall Gain: median=%.1f ms 95%%CI=[%.1f, %.1f] ms",
		res1.DualVsDeferBootstrap.MedianGainMS, res1.DualVsDeferBootstrap.Low95, res1.DualVsDeferBootstrap.High95)
	for _, st := range AllConfidenceStrata {
		sm := res1.StratumSummary[st]
		t.Logf("  Stratum %-7s: n=%2d corr=%2d neg=%2d dual=%2d single=%2d defer=%2d abstain=%2d corrGain=%.1fms discCut=%.1f%%",
			st, sm.Count, sm.CorrectedCount, sm.LateNegationCount,
			sm.DualSketchSelectedCount, sm.SingleDraftChosenCount, sm.DeferChosenCount, sm.AbstentionCount,
			sm.MedianCorrectedGainMS, sm.DiscardedReductionPct)
	}

	// Hard assertions on B3 deliverables and advancement gates.
	if res1.PrefixCount != B3CorpusCount {
		t.Fatalf("PrefixCount = %d, want %d", res1.PrefixCount, B3CorpusCount)
	}
	if len(res1.SelectionTrace) != B3CorpusCount {
		t.Fatalf("SelectionTrace len = %d, want %d", len(res1.SelectionTrace), B3CorpusCount)
	}
	if len(art1.Rows) != B3CorpusCount*3 {
		t.Fatalf("artifact rows = %d, want %d (40 prefixes x 3 arms)", len(art1.Rows), B3CorpusCount*3)
	}
	if res1.CorrectedLatencyBootstrap.Draws != replay.DefaultBootstrapDraws {
		t.Fatalf("bootstrap draws = %d, want %d", res1.CorrectedLatencyBootstrap.Draws, replay.DefaultBootstrapDraws)
	}
	if res1.PeakConcurrentLLMSlots > MaxLLMSlots {
		t.Fatalf("PeakConcurrentLLMSlots = %d > %d", res1.PeakConcurrentLLMSlots, MaxLLMSlots)
	}
	if res1.TotalInventedFacts != 0 {
		t.Fatalf("TotalInventedFacts = %d, want 0", res1.TotalInventedFacts)
	}
	if res1.TotalStaleNegations != 0 {
		t.Fatalf("TotalStaleNegations = %d, want 0", res1.TotalStaleNegations)
	}
	if res1.CorrectedSatisfiedCount != res1.CorrectedCount {
		t.Fatalf("CorrectedSatisfiedCount = %d/%d", res1.CorrectedSatisfiedCount, res1.CorrectedCount)
	}
	if res1.LateNegationSatisfiedCount != res1.LateNegationCount {
		t.Fatalf("LateNegationSatisfiedCount = %d/%d", res1.LateNegationSatisfiedCount, res1.LateNegationCount)
	}
	if res1.TotalBusyTimeRatioVsSingle > B3MaxBusyTimeRatio {
		t.Fatalf("TotalBusyTimeRatioVsSingle = %.3fx > %.2fx", res1.TotalBusyTimeRatioVsSingle, B3MaxBusyTimeRatio)
	}
	if !res1.GatePassed || res1.Decision != replay.DecisionAdvance {
		t.Fatalf("expected B3 gate advance, got decision=%q reasons=%v", res1.Decision, res1.GateReasons)
	}
	if res1.B3AbstentionCount == 0 || res1.A2AbstentionCount == 0 {
		t.Fatalf("expected non-zero abstentions in trace: A2=%d B3=%d", res1.A2AbstentionCount, res1.B3AbstentionCount)
	}

	// Verify WriteArtifactDir / ReadArtifactDir round-trip & strict redaction checks.
	tmpDir := t.TempDir()
	if err := replay.WriteArtifactDir(tmpDir, art1); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(tmpDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(loaded.Rows) != len(art1.Rows) {
		t.Fatalf("ReadArtifactDir rows = %d, want %d", len(loaded.Rows), len(art1.Rows))
	}
	if loaded.Summary.Decision != res1.Decision {
		t.Fatalf("loaded decision = %q, want %q", loaded.Summary.Decision, res1.Decision)
	}

	// Extra belt-and-suspenders scan across all 4 written artifact files for
	// forbidden home paths, private IPs, or raw prose leaks.
	for _, fname := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		data, err := os.ReadFile(filepath.Join(tmpDir, fname))
		if err != nil {
			t.Fatalf("read %s: %v", fname, err)
		}
		txt := string(data)
		if err := replay.ValidateRedactedText(fname, txt); err != nil {
			t.Fatalf("artifact file %s failed redaction text check: %v", fname, err)
		}
		if strings.Contains(strings.ToLower(txt), "/home/") || strings.Contains(txt, "not a waltz") {
			t.Fatalf("artifact file %s leaked sensitive path or raw constraint prose", fname)
		}
	}
}
