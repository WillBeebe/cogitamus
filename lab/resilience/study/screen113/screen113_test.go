package screen113_test

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/screen113"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestCatalog113VerificationAndReproducibility(t *testing.T) {
	cat, err := screen113.BuildCatalog()
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}
	if len(cat.Graphs) != 113 {
		t.Fatalf("len(Graphs) = %d, want 113", len(cat.Graphs))
	}
	wantCounts := [5]int{1, 4, 12, 32, 64}
	if cat.CountsByOrder != wantCounts {
		t.Fatalf("CountsByOrder = %v, want %v", cat.CountsByOrder, wantCounts)
	}
	if len(cat.EdgeAdditions) != 246 {
		t.Fatalf("len(EdgeAdditions) = %d, want 246", len(cat.EdgeAdditions))
	}

	// Verify all 113 graphs reproduce identically from reversed edge order too.
	for _, g := range cat.Graphs {
		rev := slices.Clone(g.ChallengeEdges)
		slices.Reverse(rev)
		repro, err := stats.ReproduceGraph(g.Mask, rev)
		if err != nil {
			t.Fatalf("ReproduceGraph(%s): %v", g.DesignID, err)
		}
		if repro.DesignID != g.DesignID || repro.CanonicalDigest != g.CanonicalDigest {
			t.Fatalf("DesignID/digest mismatch for %s", g.DesignID)
		}
	}

	// Verify induced subgraph mapping preserves endpoints and partial 4-control graphs.
	for _, idx := range cat.Sparse4Indices {
		g4 := cat.Graphs[idx]
		fullIdx, err := cat.InducedDesignIndex(g4.EdgeBitmask, g4.Mask)
		if err != nil || fullIdx != idx {
			t.Fatalf("InducedDesignIndex self mismatch for %s: got (%d, %v), want %d", g4.DesignID, fullIdx, err, idx)
		}
		emptyIdx, err := cat.InducedDesignIndex(g4.EdgeBitmask, spec.ControlMask{})
		if err != nil || emptyIdx != cat.PrivateEndpoints[0] {
			t.Fatalf("InducedDesignIndex empty mismatch: got (%d, %v)", emptyIdx, err)
		}
	}
}

func TestDirectVsReceiptSharedParity(t *testing.T) {
	w, err := synth.GenerateWorld(spec.SplitSelection, 0)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}
	cat, err := screen113.BuildCatalog()
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}

	// Select representative partial and endpoint designs across all 5 cardinalities:
	// none(0), D(1), C(1), DN(0-edge), DN(1-edge), LC(1-edge),
	// DNL(1-edge), DNC(2-edge), DNLC(0-edge, 1-edge, 2-edge partial, 3-edge partial, 6-edge complete).
	designIndices := []int{
		cat.PrivateEndpoints[0],                        // none
		cat.PrivateEndpoints[1],                        // D
		cat.PrivateEndpoints[8],                        // C
		cat.PrivateEndpoints[0b0011],                   // DN private
		cat.OverlapEndpoints[0b0011],                   // DN with D-N
		cat.OverlapEndpoints[0b1100],                   // LC with L-C
		cat.OneEdge4Indices[0],                         // DNLC with D-N
		cat.OneEdge4Indices[2],                         // DNLC with D-C
		cat.Private4Index,                              // DNLC 0 edges
		cat.Complete4Index,                             // DNLC 6 edges
	}
	// Also include partial 2-edge, 3-edge, 4-edge, and 5-edge 4-control designs.
	for _, wantEdges := range []int{2, 3, 4, 5} {
		for _, idx := range cat.Sparse4Indices {
			if cat.Graphs[idx].EdgeCount == wantEdges {
				designIndices = append(designIndices, idx)
				break
			}
		}
	}
	// Also include a partial 3-control design (e.g. DNC with 1 or 2 edges).
	for i, g := range cat.Graphs {
		if g.ActiveCount == 3 && g.EdgeCount == 1 {
			designIndices = append(designIndices, i)
			break
		}
	}

	// Cross with rich outage subsets spanning healthy, single observer, single control,
	// multi-control, observer+control, catastrophic P+A (0b000011), and all-6 offline (63).
	outageMasks := []uint8{
		0,          // healthy
		1 << 0,     // P
		1 << 1,     // A
		1 << 2,     // D
		1 << 3,     // N
		1 << 4,     // L
		1 << 5,     // C
		0b000011,   // P+A
		0b001100,   // D+N
		0b110000,   // L+C
		0b111100,   // D+N+L+C
		0b111111,   // all 6 offline
	}

	if len(faults.AllOutageSubsets()) != 64 {
		t.Fatalf("expected 64 outage subsets, got %d", len(faults.AllOutageSubsets()))
	}

	cfg := screen113.DefaultConfig()
	parity, err := screen113.VerifyParity(w, cfg, designIndices, outageMasks)
	if err != nil {
		t.Fatalf("VerifyParity: %v", err)
	}
	wantChecked := len(designIndices) * screen113.NumNoiseRegimes * len(outageMasks)
	if parity.CheckedConditions != wantChecked {
		t.Fatalf("CheckedConditions = %d, want %d", parity.CheckedConditions, wantChecked)
	}
	if parity.BitExactMatches != wantChecked || len(parity.Mismatches) != 0 {
		t.Fatalf("parity mismatches: %+v", parity)
	}
	if parity.ReceiptCacheHits <= 0 || parity.SharedExecutions >= parity.DirectExecutions {
		t.Fatalf("expected non-zero canonical receipt sharing hits, got %+v", parity)
	}

	// Prove Workers=1 sequential vs Workers=8 concurrent parity and tightened fixed-budget consistency.
	tightBudget := spec.DefaultBudgets()
	tightBudget.MaxChallengesPerCheck = 2
	cfgSeq := screen113.DefaultConfig()
	cfgSeq.Workers = 1
	cfgSeq.Budgets = &tightBudget
	subDesigns := designIndices[:min(4, len(designIndices))]
	subOutages := outageMasks[:min(4, len(outageMasks))]
	pSeq, err := screen113.VerifyParity(w, cfgSeq, subDesigns, subOutages)
	if err != nil {
		t.Fatalf("VerifyParity(Workers=1, tightBudget): %v", err)
	}
	cfgConc := cfgSeq
	cfgConc.Workers = 8
	pConc, err := screen113.VerifyParity(w, cfgConc, subDesigns, subOutages)
	if err != nil {
		t.Fatalf("VerifyParity(Workers=8, tightBudget): %v", err)
	}
	if pSeq.BitExactMatches != pConc.BitExactMatches || pSeq.SharedExecutions != pConc.SharedExecutions {
		t.Fatalf("Workers=1 vs Workers=8 parity drift: %+v vs %+v", pSeq, pConc)
	}

	// Exceeding default budgets must fail with ErrBudgetViolation.
	badBudget := spec.DefaultBudgets()
	badBudget.MaxCalls = badBudget.MaxCalls + 100
	cfgBad := screen113.DefaultConfig()
	cfgBad.Budgets = &badBudget
	if _, err := screen113.VerifyParity(w, cfgBad, subDesigns[:1], subOutages[:1]); !errors.Is(err, screen113.ErrBudgetViolation) {
		t.Fatalf("expected ErrBudgetViolation on tampered budget, got %v", err)
	}

	t.Logf("Parity slice: checked=%d direct=%d shared=%d hits=%d",
		parity.CheckedConditions, parity.DirectExecutions, parity.SharedExecutions, parity.ReceiptCacheHits)
}

func catZeroIdx(t *testing.T) int {
	t.Helper()
	cat, err := screen113.BuildCatalog()
	if err != nil {
		t.Fatal(err)
	}
	return cat.Private4Index
}

func TestFull21696WorldScreenAndCatastrophicZeroEvidence(t *testing.T) {
	w, err := synth.GenerateWorld(spec.SplitSelection, 1)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}

	if len(faults.AllOutageSubsets()) != 64 {
		t.Fatalf("expected 64 outage subsets, got %d", len(faults.AllOutageSubsets()))
	}

	cfg := screen113.DefaultConfig()
	rep, err := screen113.RunWorldScreen(w, cfg)
	if err != nil {
		t.Fatalf("RunWorldScreen(21696): %v", err)
	}

	if rep.ScheduledConditions != screen113.ConditionsPerWorld || len(rep.Rows) != screen113.ConditionsPerWorld {
		t.Fatalf("scheduled/rows = (%d, %d), want %d", rep.ScheduledConditions, len(rep.Rows), screen113.ConditionsPerWorld)
	}
	if len(rep.DesignAggregates) != screen113.NumDesigns {
		t.Fatalf("DesignAggregates len = %d, want %d", len(rep.DesignAggregates), screen113.NumDesigns)
	}
	if rep.SharedReceipts <= 0 || rep.DistinctExecutions >= rep.ScheduledConditions {
		t.Fatalf("expected canonical receipt sharing across 21,696 rows, got distinct=%d shared=%d",
			rep.DistinctExecutions, rep.SharedReceipts)
	}

	// Verify NO designs were pruned even under catastrophic outages (e.g. mask=63, P+A offline).
	countsPerDesign := make([]int, screen113.NumDesigns)
	countsPerRegime := make(map[spec.NoiseRegime]int)
	countsPerOutage := make([]int, screen113.NumOutageSubsets)
	for _, r := range rep.Rows {
		countsPerDesign[r.DesignIndex]++
		countsPerRegime[r.NoiseRegime]++
		countsPerOutage[r.OutageMask]++
		if !r.Outcome.BudgetObservedWithinCap {
			t.Fatalf("condition (%s, %s, m%02d) exceeded fixed budget", r.DesignID, r.NoiseRegime, r.OutageMask)
		}
	}
	for d, c := range countsPerDesign {
		if c != 3*64 {
			t.Fatalf("design %d row count = %d, want 192", d, c)
		}
	}
	for _, reg := range screen113.NoiseRegimes() {
		if countsPerRegime[reg] != 113*64 {
			t.Fatalf("regime %s row count = %d, want 7232", reg, countsPerRegime[reg])
		}
	}
	for m, c := range countsPerOutage {
		if c != 113*3 {
			t.Fatalf("outage mask %d row count = %d, want 339", m, c)
		}
	}

	// Verify all Mobius decompositions reconstruct cleanly within 1e-9.
	bundles := []screen113.PanelMobiusBundle{
		rep.FullScreenMobius,
		rep.CleanHealthyMobius,
		rep.Damaged12CellMobius,
		rep.NoiseOnlyMobius,
		rep.LossOnlyMobius,
	}
	for _, b := range bundles {
		if !b.Private.ReconstructionValid || !b.FullOverlap.ReconstructionValid {
			t.Fatalf("panel %s invalid reconstruction: priv=%v ovl=%v",
				b.PanelName, b.Private.ReconstructionValid, b.FullOverlap.ReconstructionValid)
		}
		if err := b.Private.Decomposition.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
			t.Fatalf("panel %s private VerifyReconstruction: %v", b.PanelName, err)
		}
		if err := b.FullOverlap.Decomposition.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
			t.Fatalf("panel %s full_overlap VerifyReconstruction: %v", b.PanelName, err)
		}
		for _, sp := range b.SparseEndpoints {
			if !sp.ReconstructionValid {
				t.Fatalf("panel %s sparse %s failed reconstruction", b.PanelName, sp.Name)
			}
			if err := sp.Decomposition.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
				t.Fatalf("panel %s sparse %s VerifyReconstruction: %v", b.PanelName, sp.Name, err)
			}
		}
	}
	if len(rep.FullScreenMobius.SparseEndpoints) != 62 {
		t.Fatalf("expected all 62 sparse 4-control endpoints in FullScreenMobius, got %d", len(rep.FullScreenMobius.SparseEndpoints))
	}

	// Verify all 246 edge additions and grouping by PriorEdgeCount (0..5) across all 6 pairs.
	if rep.EdgeAdditions.TotalContrasts != 246 {
		t.Fatalf("EdgeAdditions.TotalContrasts = %d, want 246", rep.EdgeAdditions.TotalContrasts)
	}
	wantPriorCounts := [6]int{24, 54, 72, 60, 30, 6}
	for k := range 6 {
		if rep.EdgeAdditions.ByPriorEdgeCount[k].ContrastCount != wantPriorCounts[k] {
			t.Fatalf("ByPriorEdgeCount[%d].ContrastCount = %d, want %d",
				k, rep.EdgeAdditions.ByPriorEdgeCount[k].ContrastCount, wantPriorCounts[k])
		}
	}
	wantPairs := []string{"D-N", "D-L", "D-C", "N-L", "N-C", "L-C"}
	for i, p := range rep.EdgeAdditions.ByPair {
		if p.PairCode != wantPairs[i] {
			t.Fatalf("ByPair[%d].PairCode = %q, want %q", i, p.PairCode, wantPairs[i])
		}
		if p.Overall.ContrastCount != 41 {
			t.Fatalf("ByPair[%s].Overall.ContrastCount = %d, want 41", p.PairCode, p.Overall.ContrastCount)
		}
	}

	// Verify turn-1 catastrophic zero-evidence outage (all 6 slots offline turns 1..6) runs cleanly without panic/NaN.
	zeroCfg := screen113.DefaultConfig()
	zeroCfg.OutageStartTurn = 1
	zeroCfg.OutageEndTurn = 6
	zeroParity, err := screen113.VerifyParity(w, zeroCfg, []int{0, catZeroIdx(t), 112}, []uint8{0b000011, 0b111111})
	if err != nil {
		t.Fatalf("catastrophic turn-1 zero-evidence VerifyParity: %v", err)
	}
	if zeroParity.BitExactMatches != 18 {
		t.Fatalf("expected 18 exact matches on catastrophic zero-evidence check, got %+v", zeroParity)
	}

	if rep.SharedTurnReceipts <= 0 || rep.DistinctTurnExecutions >= screen113.ConditionsPerWorld*6 {
		t.Fatalf("expected turn-level receipt sharing across conditions, got distinctTurns=%d sharedTurns=%d",
			rep.DistinctTurnExecutions, rep.SharedTurnReceipts)
	}
	t.Logf("World %s: scheduled=%d distinctEp=%d sharedEp=%d distinctTurns=%d sharedTurns=%d elapsed=%s priv4=%.2f%% 1edgeMean=%.2f%% bestSparse(%s)=%.2f%% comp4=%.2f%%",
		rep.WorldID, rep.ScheduledConditions, rep.DistinctExecutions, rep.SharedReceipts,
		rep.DistinctTurnExecutions, rep.SharedTurnReceipts, rep.ElapsedDuration,
		rep.Density.Private4.MeanUsefulRate, rep.Density.OneEdgeMeanUsefulRate,
		rep.Density.BestSparse.DesignID, rep.Density.BestSparse.MeanUsefulRate, rep.Density.Complete4.MeanUsefulRate)
}

func TestStudySelectionConfirmationSplitHygieneAndDeterministicExports(t *testing.T) {
	selWorlds, err := synth.GenerateBatch(spec.SplitSelection, 0, 1)
	if err != nil {
		t.Fatalf("GenerateBatch(Selection): %v", err)
	}
	confWorlds, err := synth.GenerateBatch(spec.SplitConfirmation, 0, 2)
	if err != nil {
		t.Fatalf("GenerateBatch(Confirmation): %v", err)
	}

	// Enforce split isolation across all leakage paths.
	if _, err := screen113.RunStudy(screen113.StudyInputs{
		SelectionWorlds:    confWorlds[:1],
		ConfirmationWorlds: confWorlds[1:],
	}, screen113.DefaultConfig()); !errors.Is(err, screen113.ErrSplitLeakage) {
		t.Fatalf("expected ErrSplitLeakage for confirmation world in SelectionWorlds, got %v", err)
	}
	if _, err := screen113.RunStudy(screen113.StudyInputs{
		SelectionWorlds:    selWorlds,
		ConfirmationWorlds: append(slices.Clone(selWorlds), confWorlds[0]),
	}, screen113.DefaultConfig()); !errors.Is(err, screen113.ErrSplitLeakage) {
		t.Fatalf("expected ErrSplitLeakage for selection world in ConfirmationWorlds, got %v", err)
	}
	if _, err := screen113.RunStudy(screen113.StudyInputs{
		SelectionWorlds:    append(slices.Clone(selWorlds), selWorlds[0]),
		ConfirmationWorlds: confWorlds,
	}, screen113.DefaultConfig()); !errors.Is(err, screen113.ErrSplitLeakage) {
		t.Fatalf("expected ErrSplitLeakage for duplicate selection world, got %v", err)
	}

	// Exceeding fixed budget cap must be rejected.
	overBudget := spec.DefaultBudgets()
	overBudget.MaxPeerBytes = overBudget.MaxPeerBytes + 1
	badCfg := screen113.DefaultConfig()
	badCfg.Budgets = &overBudget
	if _, err := screen113.RunStudy(screen113.StudyInputs{
		SelectionWorlds:    selWorlds,
		ConfirmationWorlds: confWorlds,
	}, badCfg); !errors.Is(err, screen113.ErrBudgetViolation) {
		t.Fatalf("expected ErrBudgetViolation on over-cap budget, got %v", err)
	}

	inputs := screen113.StudyInputs{
		SelectionWorlds:    selWorlds,
		ConfirmationWorlds: confWorlds,
	}

	rep, err := screen113.RunStudy(inputs, screen113.DefaultConfig())
	if err != nil {
		t.Fatalf("RunStudy: %v", err)
	}

	// Verify sparse competitor came from 1..5 edges and was selected on SplitSelection.
	if rep.SparseSelection.SelectedEdgeCount < 1 || rep.SparseSelection.SelectedEdgeCount > 5 {
		t.Fatalf("selected sparse edge count %d outside [1..5]", rep.SparseSelection.SelectedEdgeCount)
	}
	if rep.SparseSelection.CandidateCount != 62 {
		t.Fatalf("sparse candidate count = %d, want 62", rep.SparseSelection.CandidateCount)
	}
	if rep.ConfirmationDensity == nil || rep.ConfirmationMobius == nil || rep.ConfirmationEdgeAdds == nil {
		t.Fatal("expected populated Confirmation summaries")
	}
	if !rep.ConfirmationDensity.BudgetCheck.AllArmsWithinBudget {
		t.Fatal("expected fixed budget check to pass")
	}
	if rep.ManifestDraft.ProposedMaxPaidCallsPerWorld != 540 || rep.ManifestDraft.ProposedTotalPaidCallCeiling != 1080 {
		t.Fatalf("unexpected manifest call ceiling: %+v", rep.ManifestDraft)
	}
	if len(rep.ConfirmationBootstrap) != 5 || rep.ConfirmationFactorial == nil || rep.ConfirmationFactorial.Resamples != 10000 {
		t.Fatalf("expected 5 scalar bootstrap contrasts and 10,000 factorial resamples")
	}
	for _, cw := range rep.ConfirmationWorlds {
		if cw.ScheduledConditions != screen113.ConditionsPerWorld || len(cw.Rows) != screen113.ConditionsPerWorld {
			t.Fatalf("confirmation world %s rows=%d, want %d", cw.WorldID, len(cw.Rows), screen113.ConditionsPerWorld)
		}
		if cw.DistinctTurnExecutions <= 0 || cw.SharedTurnReceipts <= 0 {
			t.Fatalf("confirmation world %s missing turn receipt telemetry: %+v", cw.WorldID, cw)
		}
	}

	// Verify byte-for-byte export determinism across repeated marshaling calls.
	jsonA, err := screen113.MarshalStudyJSON(rep)
	if err != nil {
		t.Fatalf("MarshalStudyJSON(A): %v", err)
	}
	jsonB, err := screen113.MarshalStudyJSON(rep)
	if err != nil {
		t.Fatalf("MarshalStudyJSON(B): %v", err)
	}
	if !bytes.Equal(jsonA, jsonB) {
		t.Fatal("JSON output differed across repeated MarshalStudyJSON calls")
	}

	csvRowsA, err := screen113.ExportRowsCSV(rep.ConfirmationWorlds[0].Rows)
	if err != nil {
		t.Fatalf("ExportRowsCSV(A): %v", err)
	}
	csvRowsB, err := screen113.ExportRowsCSV(rep.ConfirmationWorlds[0].Rows)
	if err != nil {
		t.Fatalf("ExportRowsCSV(B): %v", err)
	}
	if !bytes.Equal(csvRowsA, csvRowsB) {
		t.Fatal("Rows CSV differed across repeated ExportRowsCSV calls")
	}
	if lines := strings.Count(string(csvRowsA), "\n"); lines != screen113.ConditionsPerWorld+1 {
		t.Fatalf("Rows CSV line count = %d, want %d", lines, screen113.ConditionsPerWorld+1)
	}

	csvAgg, err := screen113.ExportDesignSummaryCSV(rep.ConfirmationAggregates)
	if err != nil {
		t.Fatalf("ExportDesignSummaryCSV: %v", err)
	}
	if lines := strings.Count(string(csvAgg), "\n"); lines != screen113.NumDesigns+1 {
		t.Fatalf("DesignSummary CSV line count = %d, want %d", lines, screen113.NumDesigns+1)
	}

	csvEA, err := screen113.ExportEdgeAdditionsCSV(*rep.ConfirmationEdgeAdds)
	if err != nil {
		t.Fatalf("ExportEdgeAdditionsCSV: %v", err)
	}
	if lines := strings.Count(string(csvEA), "\n"); lines != 247 {
		t.Fatalf("EdgeAdditions CSV line count = %d, want 247", lines)
	}

	mdA := screen113.FormatStudyMarkdown(rep)
	mdB := screen113.FormatStudyMarkdown(rep)
	if mdA != mdB {
		t.Fatal("Markdown output differed across repeated FormatStudyMarkdown calls")
	}
	for _, section := range []string{
		"Execution & Receipt Sharing Telemetry",
		"Distinct Turns",
		"Planned 4-Control Density Contrasts",
		"Edge-Addition Value Contrasts by PriorEdgeCount",
	} {
		if !strings.Contains(mdA, section) {
			t.Fatalf("Markdown missing required section %q", section)
		}
	}

	// Test writing exports to t.TempDir().
	tmpDir := t.TempDir()
	sha, err := screen113.WriteStudyJSON(filepath.Join(tmpDir, "study.json"), rep)
	if err != nil || !spec.IsValidSHA256(sha) {
		t.Fatalf("WriteStudyJSON failed: sha=%q err=%v", sha, err)
	}
	if err := screen113.WriteCSV(filepath.Join(tmpDir, "rows.csv"), csvRowsA); err != nil {
		t.Fatalf("WriteCSV: %v", err)
	}
	if err := screen113.WriteMarkdown(filepath.Join(tmpDir, "summary.md"), rep); err != nil {
		t.Fatalf("WriteMarkdown: %v", err)
	}

	t.Logf("Study completed: selSparse=%s(%d edges) confPriv4=%.4f%% conf1EdgeMean=%.4f%% confSparse=%.4f%% confComp4=%.4f%% R12=%.4f",
		rep.SparseSelection.SelectedDesignID, rep.SparseSelection.SelectedEdgeCount,
		rep.ConfirmationDensity.Private4.MeanUsefulRate,
		rep.ConfirmationDensity.OneEdgeMeanUsefulRate,
		rep.ConfirmationDensity.BestSparse.MeanUsefulRate,
		rep.ConfirmationDensity.Complete4.MeanUsefulRate,
		rep.ConfirmationDamageAdv.DamageAdvantage)
	t.Logf("Summary markdown:\n%s", mdA)
}

func TestConfigValidationAndFastDirectParity(t *testing.T) {
	w, err := synth.GenerateWorld(spec.SplitSelection, 0)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}
	cat, err := screen113.BuildCatalog()
	if err != nil {
		t.Fatalf("BuildCatalog: %v", err)
	}

	// Reject invalid BootstrapResamples and OutageEndTurn cleanly before execution.
	badBoot := screen113.DefaultConfig()
	badBoot.BootstrapResamples = 500
	if _, err := screen113.RunWorldScreen(w, badBoot); !errors.Is(err, screen113.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for BootstrapResamples=500, got %v", err)
	}

	badOutage := screen113.DefaultConfig()
	badOutage.OutageEndTurn = spec.DefaultBudgets().MaxObservations + 1
	if _, err := screen113.RunWorldScreen(w, badOutage); !errors.Is(err, screen113.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for OutageEndTurn>MaxObservations, got %v", err)
	}

	// Fast -race parity check with DirectExecution=true and Workers>=2.
	cfg := screen113.DefaultConfig()
	cfg.DirectExecution = true
	cfg.Workers = 4
	designIndices := []int{
		cat.PrivateEndpoints[0],
		cat.Private4Index,
		cat.OneEdge4Indices[0],
		cat.Complete4Index,
	}
	outageMasks := []uint8{0, 0b111111}
	parity, err := screen113.VerifyParity(w, cfg, designIndices, outageMasks)
	if err != nil {
		t.Fatalf("VerifyParity(DirectExecution=true, Workers=4): %v", err)
	}
	wantChecked := len(designIndices) * screen113.NumNoiseRegimes * len(outageMasks)
	if parity.CheckedConditions != wantChecked || parity.BitExactMatches != wantChecked {
		t.Fatalf("unexpected parity result: %+v", parity)
	}
}

func TestBlindingAndZeroGlobalMathRandInScreen113(t *testing.T) {
	resilienceRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	violations, err := sealed.CheckDir(resilienceRoot)
	if err != nil {
		t.Fatalf("sealed.CheckDir: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 sealed AST blinding violations, got %d: %+v", len(violations), violations)
	}

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		randV2Aliases := make(map[string]bool)
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", entry.Name(), err)
			}
			if p == "math/rand" {
				t.Fatalf("%s imports forbidden legacy math/rand", entry.Name())
			}
			if p == "math/rand/v2" {
				alias := "rand"
				if imp.Name != nil {
					alias = imp.Name.Name
				}
				randV2Aliases[alias] = true
			}
		}
		if len(randV2Aliases) > 0 {
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				ident, ok := sel.X.(*ast.Ident)
				if !ok || !randV2Aliases[ident.Name] {
					return true
				}
				switch sel.Sel.Name {
				case "NewChaCha8", "New", "Rand", "ChaCha8":
				default:
					t.Fatalf("%s calls global math/rand/v2.%s", entry.Name(), sel.Sel.Name)
				}
				return true
			})
		}
	}
	_ = fmt.Sprintf("verified %d files", len(entries))
}
