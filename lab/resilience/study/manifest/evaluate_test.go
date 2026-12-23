package manifest_test

import (
	"bytes"
	"math"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/manifest"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func TestEvaluateWorldPairedRow12CellPrimaryAndExporters(t *testing.T) {
	gw, err := synth.GenerateWorld(spec.SplitSelection, 0)
	if err != nil {
		t.Fatalf("GenerateWorld: %v", err)
	}

	row, err := manifest.EvaluateWorldPairedRow(gw, manifest.EvalConfig{
		Cells: manifest.All12PrimaryCells(),
	})
	if err != nil {
		t.Fatalf("EvaluateWorldPairedRow(12-cell): %v", err)
	}

	if row.WorldID != gw.Public.WorldID || row.Split != spec.SplitSelection {
		t.Fatalf("identity/split mismatch: got (%s, %s), want (%s, %s)",
			row.WorldID, row.Split, gw.Public.WorldID, spec.SplitSelection)
	}
	if row.DamagedCellsEvaluated != 12 {
		t.Fatalf("DamagedCellsEvaluated = %d, want 12", row.DamagedCellsEvaluated)
	}
	if row.Trials != 5592 {
		t.Fatalf("Trials = %d, want 5592 (12 cells x 466 arm probe/leakage checks)", row.Trials)
	}

	// Empty and singleton masks (none, D, N, L, C) must match identically across private/overlap.
	for _, idx := range []int{0, 1, 2, 4, 8} {
		if math.Abs(row.DamagedPrivate[idx]-row.DamagedOverlap[idx]) > 1e-12 {
			t.Fatalf("damaged empty/singleton mask %d diverged: priv=%v ovl=%v",
				idx, row.DamagedPrivate[idx], row.DamagedOverlap[idx])
		}
		if math.Abs(row.CleanPrivate[idx]-row.CleanOverlap[idx]) > 1e-12 {
			t.Fatalf("clean empty/singleton mask %d diverged: priv=%v ovl=%v",
				idx, row.CleanPrivate[idx], row.CleanOverlap[idx])
		}
	}

	if row.DeliveredExchangesOverlap <= 0 {
		t.Fatalf("expected positive DeliveredExchangesOverlap on 12-cell DNLC overlap, got %v", row.DeliveredExchangesOverlap)
	}
	if row.DeliveredExchangesPrivate != 0 {
		t.Fatalf("expected zero DeliveredExchangesPrivate, got %v", row.DeliveredExchangesPrivate)
	}
	if row.DistinctSourceRootsOverlap < 1.0 {
		t.Fatalf("expected DistinctSourceRootsOverlap >= 1.0, got %v", row.DistinctSourceRootsOverlap)
	}
	if len(row.SparseFourControlScores) == 0 || row.SparseCompetitorID == "" {
		t.Fatalf("expected populated sparse 4-control competitor scores, got id=%q map=%v",
			row.SparseCompetitorID, row.SparseFourControlScores)
	}
	if !row.RepeatedReaderCost.IsLowerCostEqualBudget(row.JointOverlapCost) {
		t.Fatalf("repeated reader cost %+v is not lower-cost equal-budget vs joint overlap %+v",
			row.RepeatedReaderCost, row.JointOverlapCost)
	}
	if row.JointOverlapCost.Retries != 0 || row.RepeatedReaderCost.Retries != 0 {
		t.Fatalf("expected zero retries in cost ledgers: joint=%d rep=%d",
			row.JointOverlapCost.Retries, row.RepeatedReaderCost.Retries)
	}

	// Canonical JSON and SHA-256 Digest determinism (including spec.CanonicalJSON parity).
	canon1, err := row.CanonicalJSON()
	if err != nil {
		t.Fatalf("CanonicalJSON: %v", err)
	}
	specCanon, err := spec.CanonicalJSON(row)
	if err != nil {
		t.Fatalf("spec.CanonicalJSON(row): %v", err)
	}
	if !bytes.Equal(canon1, specCanon) {
		t.Fatalf("spec.CanonicalJSON(row) != row.CanonicalJSON()")
	}
	dig1, err := row.Digest()
	if err != nil {
		t.Fatalf("Digest: %v", err)
	}
	if !spec.IsValidSHA256(dig1) || dig1 != spec.SHA256Hex(canon1) {
		t.Fatalf("digest mismatch: dig=%s sha256(canon)=%s", dig1, spec.SHA256Hex(canon1))
	}
	var decoded manifest.WorldPairedRow
	if err := spec.DecodeCanonical(canon1, &decoded); err != nil {
		t.Fatalf("spec.DecodeCanonical(WorldPairedRow): %v", err)
	}

	// Empty Schema/Weight/FamilyID must fail Validate() and spec.CanonicalJSON() rather than silently defaulting.
	missingSchema := row
	missingSchema.Schema = ""
	if err := missingSchema.Validate(); err == nil {
		t.Fatal("expected empty Schema to fail Validate()")
	}
	if _, err := spec.CanonicalJSON(missingSchema); err == nil {
		t.Fatal("expected empty Schema to fail spec.CanonicalJSON()")
	}
	zeroWeight := row
	zeroWeight.Weight = 0
	if err := zeroWeight.Validate(); err == nil {
		t.Fatal("expected zero Weight to fail Validate()")
	}

	// Deterministic CSV export + round-trip + permutation invariance.
	gw2, err := synth.GenerateWorld(spec.SplitSelection, 1)
	if err != nil {
		t.Fatalf("GenerateWorld(1): %v", err)
	}
	row2, err := manifest.EvaluateWorldPairedRow(gw2, manifest.EvalConfig{
		Cells: []manifest.DamagedCell{manifest.BalancedBlockCell(1)},
	})
	if err != nil {
		t.Fatalf("EvaluateWorldPairedRow(1): %v", err)
	}
	// Populate SimpleCompetitors on row2 to verify CSV exports and round-trips SimpleCompetitors losslessly.
	row2WithSC := row2
	row2WithSC.SimpleCompetitors = map[string]manifest.SimpleCompetitorMetrics{
		"repeated_reader": {
			Name:            "repeated_reader",
			Description:     "3x-repeated-reader-majority",
			DamagedScore:    row2.RepeatedReaderScore,
			CleanScore:      row2.RepeatedReaderCleanScore,
			UnsupportedRate: row2.RepeatedReaderUnsupportedRate,
			Cost:            row2.RepeatedReaderCost,
		},
	}

	csvA, err := manifest.FormatWorldPairedRowsCSV([]manifest.WorldPairedRow{row, row2WithSC})
	if err != nil {
		t.Fatalf("FormatWorldPairedRowsCSV(A): %v", err)
	}
	csvB, err := manifest.FormatWorldPairedRowsCSV([]manifest.WorldPairedRow{row2WithSC, row})
	if err != nil {
		t.Fatalf("FormatWorldPairedRowsCSV(B): %v", err)
	}
	if !bytes.Equal(csvA, csvB) {
		t.Fatal("CSV export was not permutation-invariant across reversed row slice")
	}
	parsedRows, err := manifest.ParseWorldPairedRowsCSV(bytes.NewReader(csvA))
	if err != nil {
		t.Fatalf("ParseWorldPairedRowsCSV: %v", err)
	}
	if len(parsedRows) != 2 {
		t.Fatalf("parsed %d CSV rows, want 2", len(parsedRows))
	}
	for i, orig := range []manifest.WorldPairedRow{row, row2WithSC} {
		// Find matching parsed row by WorldID.
		var match *manifest.WorldPairedRow
		for j := range parsedRows {
			if parsedRows[j].WorldID == orig.WorldID {
				match = &parsedRows[j]
				break
			}
		}
		if match == nil {
			t.Fatalf("missing row %s after CSV round-trip", orig.WorldID)
		}
		origDig, _ := orig.Digest()
		gotDig, _ := match.Digest()
		if origDig != gotDig {
			t.Fatalf("CSV round-trip altered row[%d] digest: want %s, got %s", i, origDig, gotDig)
		}
	}

	// Verify ForceAll32Executions matches shared 27-execution equivalence on a cell.
	row32, err := manifest.EvaluateWorldPairedRow(gw2, manifest.EvalConfig{
		Cells:                []manifest.DamagedCell{manifest.BalancedBlockCell(1)},
		ForceAll32Executions: true,
	})
	if err != nil {
		t.Fatalf("EvaluateWorldPairedRow(ForceAll32): %v", err)
	}
	d1, _ := row2.Digest()
	d2, _ := row32.Digest()
	if d1 != d2 {
		t.Fatalf("ForceAll32Executions differed from 27-distinct execution: %s vs %s", d1, d2)
	}
}

func TestEvaluate21TraceMatrixAndCompleteScreenSchedule(t *testing.T) {
	gw, err := synth.GenerateWorld(spec.SplitSelection, 2)
	if err != nil {
		t.Fatalf("GenerateWorld(2): %v", err)
	}

	m21, err := manifest.Evaluate21TraceMatrix(gw)
	if err != nil {
		t.Fatalf("Evaluate21TraceMatrix: %v", err)
	}
	if len(m21.Cells) != 21 {
		t.Fatalf("expected 21 cells, got %d", len(m21.Cells))
	}
	counts := map[string]int{}
	for _, c := range m21.Cells {
		counts[c.Category]++
	}
	if counts["clean"] != 1 || counts["noise_only"] != 2 || counts["loss_only"] != 6 || counts["damaged_primary"] != 12 {
		t.Fatalf("unexpected 21-trace breakdown: %+v", counts)
	}

	sched, err := manifest.VerifyCompleteScreenSchedule()
	if err != nil {
		t.Fatalf("VerifyCompleteScreenSchedule: %v", err)
	}
	if sched.TotalDesigns != 113 || sched.NoiseRegimes != 3 || sched.OutageSubsets != 64 ||
		sched.ScheduledConditions != 21696 || sched.ReproducedGraphs != 113 {
		t.Fatalf("unexpected complete screen schedule summary: %+v", sched)
	}
	if sched.DistinctExecutions <= 0 || sched.DistinctExecutions >= sched.ScheduledConditions {
		t.Fatalf("unexpected distinct execution deduplication count: %+v", sched)
	}

	diag, err := manifest.EvaluateWorldDiagnostics(gw)
	if err != nil {
		t.Fatalf("EvaluateWorldDiagnostics: %v", err)
	}
	if !diag.NegativeControls.EchoRejected || !diag.NegativeControls.ReversalPreserved {
		t.Fatalf("negative controls failed: %+v", diag.NegativeControls)
	}
	if diag.CleanJointUsefulRate < 0 || diag.CleanJointUsefulRate > 100 || diag.CleanJointIncompleteCount != 0 {
		t.Fatalf("unexpected clean diagnostic: %+v", diag)
	}
}

func TestEvaluateBalancedSelectionBatchEndToEnd(t *testing.T) {
	// Generate and evaluate 12 Selection-Split worlds in balanced 12-cell blocks
	// and feed them through Selection-Split competitor freezing and 10k cluster bootstrap.
	rows, err := manifest.EvaluateSplitBatch(spec.SplitSelection, 0, 12, manifest.EvalConfig{
		BalancedBlocks: true,
	})
	if err != nil {
		t.Fatalf("EvaluateSplitBatch: %v", err)
	}

	frozen, err := manifest.FreezeCompetitorsFromSelectionSplit(rows, manifest.SelectionConfig{})
	if err != nil {
		t.Fatalf("FreezeCompetitorsFromSelectionSplit: %v", err)
	}
	if frozen.StrongestProperSubset.ActiveCount > 3 {
		t.Fatalf("StrongestProperSubset exceeded |S|<=3: %+v", frozen.StrongestProperSubset)
	}
	if frozen.BestSparseGraph.EdgeCount < 1 || frozen.BestSparseGraph.EdgeCount > 5 {
		t.Fatalf("BestSparseGraph edge count outside [1..5]: %+v", frozen.BestSparseGraph)
	}
	if !frozen.SimpleCompetitor.LowerCostVerified || !frozen.SimpleCompetitor.EqualBudgetVerified {
		t.Fatalf("SimpleCompetitor not verified: %+v", frozen.SimpleCompetitor)
	}

	unc, err := manifest.EvaluateStudyUncertainty(rows, manifest.DefaultUncertaintyConfig(), &frozen)
	if err != nil {
		t.Fatalf("EvaluateStudyUncertainty: %v", err)
	}
	if unc.Bootstrap.Resamples != stats.DefaultBootstrapResamples || unc.Bootstrap.ClusterCount != 12 {
		t.Fatalf("unexpected bootstrap metadata: resamples=%d clusters=%d",
			unc.Bootstrap.Resamples, unc.Bootstrap.ClusterCount)
	}
	if len(unc.ExploratoryIntervals) == 0 {
		t.Fatal("expected non-empty exploratory intervals")
	}

	// Ensure permutation invariance on rows -> BuildWorldClusters.
	revRows := slices.Clone(rows)
	slices.Reverse(revRows)
	uncRev, err := manifest.EvaluateStudyUncertainty(revRows, manifest.DefaultUncertaintyConfig(), &frozen)
	if err != nil {
		t.Fatalf("EvaluateStudyUncertainty(reversed): %v", err)
	}
	if unc.Bootstrap.OverlapGain != uncRev.Bootstrap.OverlapGain ||
		unc.Bootstrap.SurplusOverlap != uncRev.Bootstrap.SurplusOverlap {
		t.Fatal("uncertainty summary was not permutation-invariant")
	}
}
