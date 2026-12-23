package matrix21_test

import (
	"bufio"
	"bytes"
	"encoding/csv"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/matrix21"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestCanonicalCellsAndGridStructure(t *testing.T) {
	regimes := matrix21.CanonicalNoiseRegimes()
	if len(regimes) != 3 {
		t.Fatalf("expected 3 noise regimes, got %d", len(regimes))
	}
	losses := matrix21.CanonicalLossSpecs()
	if len(losses) != 7 {
		t.Fatalf("expected 7 loss specs, got %d", len(losses))
	}
	cells := matrix21.CanonicalCells()
	if len(cells) != matrix21.NumCells {
		t.Fatalf("expected %d cells, got %d", matrix21.NumCells, len(cells))
	}

	counts := make(map[matrix21.CellCategory]int)
	dmg12 := 0
	for i, c := range cells {
		if c.CellIndex != i {
			t.Fatalf("cell index %d != %d", c.CellIndex, i)
		}
		counts[c.Category]++
		if c.InDamaged12Panel {
			dmg12++
		}
	}
	if counts[matrix21.CellCleanHealthy] != 1 ||
		counts[matrix21.CellNoiseOnly] != 2 ||
		counts[matrix21.CellLossOnly] != 6 ||
		counts[matrix21.CellNoisyObserverLoss] != 4 ||
		counts[matrix21.CellNoisyControlLoss] != 8 ||
		dmg12 != 12 {
		t.Fatalf("unexpected cell category breakdown: %+v damaged12=%d", counts, dmg12)
	}
}

func TestMatrix21FullScreenAndInvariants(t *testing.T) {
	cfg := matrix21.DefaultConfig()
	cfg.Split = spec.SplitPractice
	cfg.WorldCount = 4

	rep, err := matrix21.Run(cfg)
	if err != nil {
		t.Fatalf("matrix21.Run: %v", err)
	}

	if rep.Invariants.CellsCount != 21 || rep.Invariants.Damaged12CellCount != 12 {
		t.Fatalf("unexpected cell counts: %+v", rep.Invariants)
	}
	if rep.Invariants.LogicalPerWorld != 672 || rep.Invariants.DistinctPerWorld != 567 {
		t.Fatalf("unexpected per-world execution counts: %+v", rep.Invariants)
	}
	if rep.Invariants.TotalLogicalExecutions != 4*672 || rep.Invariants.TotalDistinctExecutions != 4*567 {
		t.Fatalf("unexpected total execution counts: %+v", rep.Invariants)
	}
	if !rep.Invariants.AllEquivalenceVerified || !rep.Invariants.AllUniqueReceiptsChecked ||
		!rep.Invariants.AllIn113 || !rep.Invariants.AllMobiusExact {
		t.Fatalf("matrix invariants failed: %+v", rep.Invariants)
	}
	if len(rep.Traces) != 4*21 {
		t.Fatalf("expected %d world traces, got %d", 4*21, len(rep.Traces))
	}
	if len(rep.WorldRows) != 4 {
		t.Fatalf("expected 4 world rows, got %d", len(rep.WorldRows))
	}

	// Verify per-trace 32 -> 27 collapse, corruption rates, and hidden causes.
	var sawObsLossUnknowable, sawIdleControlLoss bool
	for _, tr := range rep.Traces {
		if tr.LogicalCount != 32 || tr.DistinctCount != 27 || tr.CollapsedPairCount != 5 {
			t.Fatalf("trace %s/%s unexpected collapse: %+v", tr.WorldID, tr.CellID, tr)
		}
		if !tr.EquivalenceVerified || !tr.UniqueReceiptCheck || !tr.AllIn113 {
			t.Fatalf("trace %s/%s failed invariant checks: %+v", tr.WorldID, tr.CellID, tr)
		}
		if tr.Regime == spec.NoiseClean && (tr.CorruptedCount != 0 || tr.HiddenCauseCount != 0) {
			t.Fatalf("clean trace %s/%s unexpectedly corrupted: corr=%d hc=%d", tr.WorldID, tr.CellID, tr.CorruptedCount, tr.HiddenCauseCount)
		}
		if tr.Regime == spec.NoiseIndependent && tr.HiddenCauseCount != 0 {
			t.Fatalf("independent trace %s/%s unexpectedly had hidden causes: %d", tr.WorldID, tr.CellID, tr.HiddenCauseCount)
		}
		for _, cm := range tr.Conditions {
			if cm.ReviewMode == spec.ReviewPrivate || cm.SharedWithPrivate {
				if cm.DeliveredExchangeCount != 0 || cm.DeliveredExchangeRate != 0 {
					t.Fatalf("condition %s:%s in %s leaked peer deliveries: count=%d rate=%v",
						cm.MaskCode, cm.ReviewMode, tr.CellID, cm.DeliveredExchangeCount, cm.DeliveredExchangeRate)
				}
			}
			if (tr.LossLabel == "P" || tr.LossLabel == "A") && cm.UnknowablePostDamage > 0 {
				sawObsLossUnknowable = true
			}
			if (tr.LossLabel == "D" || tr.LossLabel == "N" || tr.LossLabel == "L" || tr.LossLabel == "C") && cm.OfflineControlIdle {
				sawIdleControlLoss = true
			}
		}
	}
	if !sawObsLossUnknowable {
		t.Fatal("expected observer loss cells (P/A) to produce UnknowablePostDamage > 0")
	}
	if !sawIdleControlLoss {
		t.Fatal("expected control loss cells to record OfflineControlIdle=true when offline slot is disabled in mask")
	}

	// Verify 12-cell damaged panel equals unweighted mean of the 12 noisy single-slot cells
	// and agrees identically with BootstrapFactorial PointDamaged.
	if rep.Bootstrap == nil || rep.Decision == nil {
		t.Fatal("expected non-nil Bootstrap and Decision")
	}
	if rep.Bootstrap.FamilySize != 5 || !almostEqual(rep.Bootstrap.BonferroniAlpha, 0.01, 1e-12) {
		t.Fatalf("unexpected bootstrap Bonferroni family/alpha: family=%d bonf=%v (want 5, 0.01)",
			rep.Bootstrap.FamilySize, rep.Bootstrap.BonferroniAlpha)
	}
	if rep.Bootstrap.OverlapGain.FamilySize != 5 || !almostEqual(rep.Bootstrap.OverlapGain.BonferroniAlpha, 0.01, 1e-12) {
		t.Fatalf("unexpected overlap gain Bonferroni family/alpha: family=%d bonf=%v (want 5, 0.01)",
			rep.Bootstrap.OverlapGain.FamilySize, rep.Bootstrap.OverlapGain.BonferroniAlpha)
	}
	var sumPriv, sumOvl [stats.MaskCount]float64
	dmgCount := 0
	for _, c := range rep.Cells {
		if !c.Spec.InDamaged12Panel {
			continue
		}
		dmgCount++
		for m := range stats.MaskCount {
			sumPriv[m] += c.Routing.Private.Scores[m]
			sumOvl[m] += c.Routing.Overlap.Scores[m]
		}
	}
	if dmgCount != 12 {
		t.Fatalf("expected 12 damaged cells, got %d", dmgCount)
	}
	for m := range stats.MaskCount {
		meanP := sumPriv[m] / 12.0
		meanO := sumOvl[m] / 12.0
		if !almostEqual(meanP, rep.Damaged12Panel.Routing.Private.Scores[m], 1e-9) {
			t.Fatalf("panel private[%d]=%v != cell mean %v", m, rep.Damaged12Panel.Routing.Private.Scores[m], meanP)
		}
		if !almostEqual(meanO, rep.Damaged12Panel.Routing.Overlap.Scores[m], 1e-9) {
			t.Fatalf("panel overlap[%d]=%v != cell mean %v", m, rep.Damaged12Panel.Routing.Overlap.Scores[m], meanO)
		}
		if !almostEqual(rep.Bootstrap.PointDamaged.Private.Scores[m], meanP, 1e-9) {
			t.Fatalf("bootstrap private[%d]=%v != panel %v", m, rep.Bootstrap.PointDamaged.Private.Scores[m], meanP)
		}
		if !almostEqual(rep.Bootstrap.PointDamaged.Overlap.Scores[m], meanO, 1e-9) {
			t.Fatalf("bootstrap overlap[%d]=%v != panel %v", m, rep.Bootstrap.PointDamaged.Overlap.Scores[m], meanO)
		}
	}

	// Verify exact Mobius decomposition identities on the 12-cell damaged panel.
	dmgR := rep.Damaged12Panel.Routing
	if !almostEqual(dmgR.Private.Baseline, dmgR.Overlap.Baseline, 1e-9) || !almostEqual(dmgR.BaselineDiscrepancy, 0, 1e-9) {
		t.Fatalf("expected identical baseline across modes, got priv=%v ovl=%v", dmgR.Private.Baseline, dmgR.Overlap.Baseline)
	}
	if dmgR.Overlap.AdditiveCeilingExceeded != (dmgR.Overlap.AdditivePrediction > 100.0) {
		t.Fatalf("ceiling flag mismatch: pred=%v flag=%v", dmgR.Overlap.AdditivePrediction, dmgR.Overlap.AdditiveCeilingExceeded)
	}
	if !almostEqual(dmgR.Overlap.Surplus, dmgR.Overlap.Scores[0b1111]-dmgR.Overlap.AdditivePrediction, 1e-9) {
		t.Fatalf("surplus mismatch: got=%v want=%v", dmgR.Overlap.Surplus, dmgR.Overlap.Scores[0b1111]-dmgR.Overlap.AdditivePrediction)
	}
	if !almostEqual(dmgR.Overlap.Surplus, dmgR.Overlap.HigherOrderSum, 1e-9) {
		t.Fatalf("higher-order sum mismatch: surplus=%v sum=%v", dmgR.Overlap.Surplus, dmgR.Overlap.HigherOrderSum)
	}
	if !almostEqual(rep.Damaged12Panel.DamageVsClean.DamageAdvantage, dmgR.OverlapGain-rep.CleanHealthy.Routing.OverlapGain, 1e-9) {
		t.Fatalf("damage advantage R mismatch: got=%v want=%v", rep.Damaged12Panel.DamageVsClean.DamageAdvantage, dmgR.OverlapGain-rep.CleanHealthy.Routing.OverlapGain)
	}
	if rep.Bootstrap.PointDamageAdvantage == nil || !almostEqual(rep.Bootstrap.PointDamageAdvantage.DamageAdvantage, rep.Damaged12Panel.DamageVsClean.DamageAdvantage, 1e-9) {
		t.Fatalf("bootstrap damage advantage mismatch: boot=%+v panel=%v", rep.Bootstrap.PointDamageAdvantage, rep.Damaged12Panel.DamageVsClean.DamageAdvantage)
	}

	// Verify overlapping DNLC reports non-zero delivered exchanges and >=1 distinct roots per disputed field.
	ovl := rep.Damaged12Panel.OverlapDNLC
	if ovl.DeliveredExchangeCount == 0 || ovl.DeliveredExchangeRate <= 0 {
		t.Fatalf("expected positive delivered exchanges on DNLC overlapping, got count=%d rate=%v", ovl.DeliveredExchangeCount, ovl.DeliveredExchangeRate)
	}
	if ovl.DisputedFieldCount > 0 && ovl.DistinctRootsPerDisputed < 1.0 {
		t.Fatalf("expected distinct roots per disputed field >= 1.0, got %v", ovl.DistinctRootsPerDisputed)
	}

	// Verify Copied-Observation & Perfect-Source diagnostics attached to report.
	if rep.CopiedObs == nil || !rep.CopiedObs.DiagnosticPassed {
		t.Fatalf("expected CopiedObservation diagnostic to pass, got %+v", rep.CopiedObs)
	}
	if rep.PerfectSource == nil || !rep.PerfectSource.ReaderBlindToAnswerKey {
		t.Fatalf("expected PerfectSource diagnostic with blind reader check, got %+v", rep.PerfectSource)
	}

	t.Logf("\n%s", matrix21.ExportMarkdown(rep))
}

func TestCopiedObservationDiagnostic(t *testing.T) {
	worlds, err := synth.GenerateBatch(spec.SplitDevelopment, 0, 4)
	if err != nil {
		t.Fatalf("GenerateBatch: %v", err)
	}
	co, err := matrix21.RunCopiedObservationDiagnostic(worlds, matrix21.DefaultConfig())
	if err != nil {
		t.Fatalf("RunCopiedObservationDiagnostic: %v", err)
	}
	if !co.CopiedWorsensAnyRegime {
		t.Fatalf("expected copied observations to worsen useful rate in >=1 regime: %+v", co.Results)
	}
	if !co.EchoReasonAllCopied {
		t.Fatalf("expected ReasonSharedOriginEcho in all copied-observation arms: %+v", co.Results)
	}
	if !co.DistinctRootDedupVerified {
		t.Fatalf("expected distinct-root deduplication to 1 in copied vs 2 in independent: %+v", co.Results)
	}
	if !co.EchoSpoof.EchoRejected || !co.EchoSpoof.EchoReasonEmitted || co.EchoSpoof.DistinctRoots != 1 || co.EchoSpoof.ResolvedHorizontal != spec.Unknown {
		t.Fatalf("echo spoof check failed: %+v", co.EchoSpoof)
	}
	if !co.DiagnosticPassed {
		t.Fatalf("copied observation diagnostic failed: %+v", co)
	}
}

func TestPerfectSourceDiagnosticAcrossSplitsAndExposedFailures(t *testing.T) {
	// Standard intact synthetic worlds across all 5 splits should achieve 100%
	// useful rate and 100% safe abstention on the deterministic reader.
	var standardWorlds []synth.GeneratedWorld
	for _, split := range synth.AllSplits() {
		batch, err := synth.GenerateBatch(split, 0, 2)
		if err != nil {
			t.Fatalf("GenerateBatch(%s): %v", split, err)
		}
		standardWorlds = append(standardWorlds, batch...)
	}

	ps, err := matrix21.RunPerfectSourceDiagnostic(standardWorlds)
	if err != nil {
		t.Fatalf("RunPerfectSourceDiagnostic(standard): %v", err)
	}
	if ps.WorldsEvaluated != 10 || ps.AnswerableIntact != 80 || ps.UnanswerableIntact != 20 {
		t.Fatalf("unexpected probe totals: %+v", ps)
	}
	if !ps.ReaderBlindToAnswerKey {
		t.Fatal("expected ReaderBlindToAnswerKey=true")
	}
	if ps.ReaderFailureCount != 0 || !ps.AllAnswerableUseful || !ps.AllUnanswerableAbstained {
		t.Fatalf("expected 0 reader failures on standard occlusion-free perfect source, got %+v", ps)
	}

	// Verify PerfectSource exposes reader failures if an answerable boolean join probe
	// has an unrecognized phrasing without leaking ground truth.
	brokenWorld := standardWorlds[0]
	replaced := false
	for i := range brokenWorld.Public.Probes {
		if brokenWorld.Truth.ProbeTruths[i].AnswerableIntact && brokenWorld.Public.Probes[i].AnswerKind == "boolean" {
			// Replace prompt phrasing with an unrecognized formulation so the
			// deterministic reader falls through to default and answers a scene
			// attribute instead of "yes"/"no".
			brokenWorld.Public.Probes[i].Prompt = "Were the objects aligned vertically?"
			replaced = true
			break
		}
	}
	if !replaced {
		t.Fatal("expected at least one answerable boolean probe in synthetic world")
	}
	psExposed, err := matrix21.RunPerfectSourceDiagnostic([]synth.GeneratedWorld{brokenWorld})
	if err != nil {
		t.Fatalf("RunPerfectSourceDiagnostic(exposed): %v", err)
	}
	if psExposed.ReaderFailureCount == 0 || len(psExposed.ExposedFailures) == 0 || psExposed.AllAnswerableUseful {
		t.Fatalf("expected PerfectSourceDiagnostic to expose reader failure on unrecognized prompt, got %+v", psExposed)
	}
}

func TestUnclampedMobiusCeilingBehavior(t *testing.T) {
	// Verify stats.DecomposeMobius keeps A(r) unclamped when > 100 and sets ceiling flag.
	var scores [stats.MaskCount]float64
	scores[0] = 75.0
	scores[1] = 88.0 // D: +13
	scores[2] = 87.0 // N: +12
	scores[4] = 85.0 // L: +10
	scores[8] = 85.0 // C: +10 -> A = 75 + 45 = 120 > 100
	scores[15] = 100.0
	decomp, err := stats.DecomposeMobius(scores)
	if err != nil {
		t.Fatalf("DecomposeMobius: %v", err)
	}
	if !almostEqual(decomp.AdditivePrediction, 120.0, 1e-9) || !decomp.AdditiveCeilingExceeded {
		t.Fatalf("expected unclamped A=120 with ceiling flag, got A=%v flag=%v", decomp.AdditivePrediction, decomp.AdditiveCeilingExceeded)
	}
	if !almostEqual(decomp.Surplus, -20.0, 1e-9) {
		t.Fatalf("expected negative surplus -20 on saturated ceiling, got %v", decomp.Surplus)
	}
	if err := decomp.VerifyReconstruction(1e-9); err != nil {
		t.Fatalf("VerifyReconstruction: %v", err)
	}
}

func TestDeterministicExportsAndWriteReports(t *testing.T) {
	cfgSeq := matrix21.DefaultConfig()
	cfgSeq.WorldCount = 1
	cfgSeq.SkipBootstrap = true
	cfgSeq.Workers = 1

	cfgPar := matrix21.DefaultConfig()
	cfgPar.WorldCount = 1
	cfgPar.SkipBootstrap = true

	rep1, err := matrix21.Run(cfgSeq)
	if err != nil {
		t.Fatalf("Run 1 (sequential): %v", err)
	}
	rep2, err := matrix21.Run(cfgPar)
	if err != nil {
		t.Fatalf("Run 2 (parallel): %v", err)
	}

	d1, err := rep1.Digest()
	if err != nil {
		t.Fatalf("Digest 1: %v", err)
	}
	d2, err := rep2.Digest()
	if err != nil {
		t.Fatalf("Digest 2: %v", err)
	}
	if d1 != d2 {
		t.Fatalf("non-deterministic report digest: %s vs %s", d1, d2)
	}

	csvChecks := []struct {
		name     string
		fn       func(matrix21.MatrixReport) ([]byte, error)
		wantRows int // including header
	}{
		{"cells_summary.csv", matrix21.ExportCellsSummaryCSV, 1 + 21 + 6},
		{"cell_conditions.csv", matrix21.ExportCellConditionsCSV, 1 + 21*32},
		{"world_rows.csv", matrix21.ExportWorldRowsCSV, 1 + 1},
		{"mobius.csv", matrix21.ExportMobiusCSV, 1 + (6+21)*2*16},
	}
	for _, tc := range csvChecks {
		b1, err := tc.fn(rep1)
		if err != nil {
			t.Fatalf("%s(rep1): %v", tc.name, err)
		}
		b2, err := tc.fn(rep2)
		if err != nil {
			t.Fatalf("%s(rep2): %v", tc.name, err)
		}
		if !bytes.Equal(b1, b2) {
			t.Fatalf("%s non-deterministic bytes", tc.name)
		}
		recs, err := csv.NewReader(bytes.NewReader(b1)).ReadAll()
		if err != nil {
			t.Fatalf("%s parse csv: %v", tc.name, err)
		}
		if len(recs) != tc.wantRows {
			t.Fatalf("%s row count = %d, want %d", tc.name, len(recs), tc.wantRows)
		}
	}

	md1 := matrix21.ExportMarkdown(rep1)
	md2 := matrix21.ExportMarkdown(rep2)
	if md1 != md2 {
		t.Fatal("ExportMarkdown non-deterministic")
	}
	if !strings.Contains(md1, "Primary 12-Cell Damaged Panel") ||
		!strings.Contains(md1, "Exact Mobius Decomposition") ||
		!strings.Contains(md1, "All 21 Cells") ||
		!strings.Contains(md1, "Copied-Observation Diagnostic") ||
		!strings.Contains(md1, "Perfect-Source Diagnostic") {
		t.Fatalf("markdown report missing expected sections:\n%s", md1)
	}

	outDir := filepath.Join(t.TempDir(), "out")
	digests, err := matrix21.WriteReports(outDir, rep1)
	if err != nil {
		t.Fatalf("WriteReports: %v", err)
	}
	if len(digests) != 7 {
		t.Fatalf("expected 7 written files, got %d", len(digests))
	}

	sumsRaw, err := os.ReadFile(filepath.Join(outDir, "SHA256SUMS"))
	if err != nil {
		t.Fatalf("read SHA256SUMS: %v", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(sumsRaw))
	sumCount := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "  ", 2)
		if len(parts) != 2 {
			t.Fatalf("malformed SHA256SUMS line %q", line)
		}
		raw, err := os.ReadFile(filepath.Join(outDir, parts[1]))
		if err != nil {
			t.Fatalf("read %s: %v", parts[1], err)
		}
		if spec.SHA256Hex(raw) != parts[0] {
			t.Fatalf("digest mismatch for %s", parts[1])
		}
		sumCount++
	}
	if sumCount != 7 {
		t.Fatalf("SHA256SUMS count = %d, want 7", sumCount)
	}
}

func TestZeroGlobalMathRandAndSealedBlinding(t *testing.T) {
	resilienceRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs root: %v", err)
	}
	audit, err := replay.AuditASTAndRandom(resilienceRoot)
	if err != nil {
		t.Fatalf("AuditASTAndRandom: %v", err)
	}
	if len(audit.Violations) != 0 {
		t.Fatalf("expected 0 AST blinding violations, got %+v", audit.Violations)
	}
	if len(audit.GlobalRandFiles) != 0 {
		t.Fatalf("expected 0 global math/rand files, got %v", audit.GlobalRandFiles)
	}
}

func TestConfigValidationErrors(t *testing.T) {
	badCases := []struct {
		name string
		cfg  matrix21.Config
	}{
		{"invalid_split", matrix21.Config{Split: "bad_split"}},
		{"negative_rate", matrix21.Config{CorruptionRate: -0.1}},
		{"rate_gt_1", matrix21.Config{CorruptionRate: 1.5}},
		{"bad_outage_window", matrix21.Config{OutageStartTurn: 5, OutageEndTurn: 3}},
		{"bounded_outage_end_turn", matrix21.Config{OutageStartTurn: 3, OutageEndTurn: 4}},
		{"low_bootstrap", matrix21.Config{BootstrapResamples: 100}},
		{"negative_worlds", matrix21.Config{WorldCount: -1}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := matrix21.Run(tc.cfg)
			if !errors.Is(err, matrix21.ErrInvalidConfig) {
				t.Fatalf("expected ErrInvalidConfig for %s, got %v", tc.name, err)
			}
		})
	}
}

func TestPerfectSourceDiagnosticValidationErrors(t *testing.T) {
	if _, err := matrix21.RunPerfectSourceDiagnostic(nil); !errors.Is(err, matrix21.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for empty worlds, got %v", err)
	}

	batch, err := synth.GenerateBatch(spec.SplitDevelopment, 0, 1)
	if err != nil {
		t.Fatalf("GenerateBatch: %v", err)
	}

	malformed := batch[0]
	malformed.Public.Observations = nil
	if _, err := matrix21.RunPerfectSourceDiagnostic([]synth.GeneratedWorld{malformed}); !errors.Is(err, matrix21.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for malformed world, got %v", err)
	}

	if _, err := matrix21.RunPerfectSourceDiagnostic([]synth.GeneratedWorld{batch[0], batch[0]}); !errors.Is(err, matrix21.ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for duplicate world_id, got %v", err)
	}
}
