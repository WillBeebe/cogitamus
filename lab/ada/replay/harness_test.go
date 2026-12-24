package replay

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/f2"
)

func testManifestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "testdata", "manifest.json")
}

func TestRunOffline(t *testing.T) {
	manifestPath := testManifestPath(t)
	res, err := RunOffline(manifestPath, 7107)
	if err != nil {
		t.Fatalf("RunOffline failed: %v", err)
	}
	if !res.Passed || res.FailedChecks != 0 {
		t.Fatalf("expected RunOffline to pass all checks, got failed=%d errors=%v", res.FailedChecks, res.Errors)
	}
	if !res.S0ParityVerified {
		t.Errorf("expected S0ParityVerified=true")
	}
	if !res.ByteParityVerified {
		t.Errorf("expected ByteParityVerified=true")
	}
	if !res.CelloPianoProofPassed {
		t.Errorf("expected CelloPianoProofPassed=true")
	}
	if !res.DoublePauseVerified {
		t.Errorf("expected DoublePauseVerified=true")
	}
	if !res.ZeroLeakedJobs {
		t.Errorf("expected ZeroLeakedJobs=true")
	}
	// 2 sample rates x 14 pauses x 3 chunk modes (Worklet + 512 + 4096) x 5 arms = 420.
	if res.PauseSweepCases != 420 {
		t.Errorf("expected 420 pause sweep combinations, got %d", res.PauseSweepCases)
	}

	outDir := t.TempDir()
	art := ConvertOfflineToArtifact(res)
	if err := WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(offline) failed: %v", err)
	}
	reloaded, err := ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(offline) failed: %v", err)
	}
	if len(reloaded.Rows) != res.TotalChecks {
		t.Errorf("reloaded offline rows=%d want %d", len(reloaded.Rows), res.TotalChecks)
	}
}

func TestRunPilotLatinSquareAndSelection(t *testing.T) {
	manifestPath := testManifestPath(t)
	outDir := t.TempDir()

	art, sel, err := RunPilot(manifestPath, capture.AllArms, 7107, false, outDir)
	if err != nil {
		t.Fatalf("RunPilot failed: %v", err)
	}

	// Exactly 25 scored final turns (5 clips x 5 arms).
	if len(art.Rows) != 25 {
		t.Fatalf("expected 25 pilot rows, got %d", len(art.Rows))
	}

	// Verify strict 5x5 cyclic Latin-square balance:
	// 1. Every arm occupies every position (1..5) exactly once.
	// 2. Every clip runs every arm exactly once.
	posByArm := make(map[string]map[int]int)
	armByClip := make(map[string]map[string]int)
	for _, r := range art.Rows {
		if r.InputProvenance != ProvenanceSyntheticOffline {
			t.Errorf("row %s provenance=%q want %q", r.TrialID, r.InputProvenance, ProvenanceSyntheticOffline)
		}
		if !r.IsValidOutcome() {
			t.Errorf("row %s invalid outcome: disp=%s label=%s violation=%s", r.TrialID, r.FinalDisposition, r.CorrectnessLabel, r.SafetyViolation)
		}
		if posByArm[r.Arm] == nil {
			posByArm[r.Arm] = make(map[int]int)
		}
		posByArm[r.Arm][r.Order]++

		if armByClip[r.ClipID] == nil {
			armByClip[r.ClipID] = make(map[string]int)
		}
		armByClip[r.ClipID][r.Arm]++
	}

	if len(posByArm) != 5 {
		t.Fatalf("expected 5 arms, got %d", len(posByArm))
	}
	for arm, positions := range posByArm {
		for pos := 1; pos <= 5; pos++ {
			if positions[pos] != 1 {
				t.Errorf("Latin-square violation: arm %s appeared %d times at position %d (want 1)", arm, positions[pos], pos)
			}
		}
	}
	if len(armByClip) != 5 {
		t.Fatalf("expected 5 pilot clips, got %d", len(armByClip))
	}
	for clip, armsSeen := range armByClip {
		for _, a := range capture.AllArms {
			if armsSeen[string(a)] != 1 {
				t.Errorf("clip %s ran arm %s %d times (want 1)", clip, a, armsSeen[string(a)])
			}
		}
	}

	// Safety and candidate selection assertions.
	if art.Summary.Safety.HasViolations() {
		t.Errorf("unexpected pilot safety violations: %v", art.Summary.Safety.ViolationReasons())
	}
	if !sel.Selected {
		t.Fatalf("expected pilot to select a candidate arm, got reason=%q rejected=%v", sel.Reason, sel.RejectedArms)
	}
	if sel.ChosenArm != string(capture.ArmP300) {
		t.Errorf("expected P300 to win offline pilot (largest median paired gain), got %s (%s)", sel.ChosenArm, sel.Reason)
	}
	if art.Summary.Decision != DecisionInconclusive {
		t.Errorf("expected synthetic dry-run pilot decision=%q, got %q", DecisionInconclusive, art.Summary.Decision)
	}
	if len(art.Summary.PendingChecks) == 0 {
		t.Errorf("expected non-empty PendingChecks on synthetic pilot")
	}

	// Verify artifact redaction & reload round-trip.
	reloaded, err := ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(pilot) failed: %v", err)
	}
	if len(reloaded.Rows) != 25 {
		t.Errorf("reloaded pilot rows=%d want 25", len(reloaded.Rows))
	}

	// Determinism check with identical seed.
	art2, sel2, err := RunPilot(manifestPath, capture.AllArms, 7107, false, "")
	if err != nil {
		t.Fatalf("second RunPilot failed: %v", err)
	}
	if sel2.ChosenArm != sel.ChosenArm {
		t.Errorf("non-deterministic selection: %s vs %s", sel.ChosenArm, sel2.ChosenArm)
	}
	if art2.Summary.Bootstrap == nil || art.Summary.Bootstrap == nil || art2.Summary.Bootstrap.MedianGainMS != art.Summary.Bootstrap.MedianGainMS {
		t.Errorf("non-deterministic pilot median gain: %+v vs %+v", art.Summary.Bootstrap, art2.Summary.Bootstrap)
	}
}

func TestRunConfirmABBA60TurnsAndGate(t *testing.T) {
	manifestPath := testManifestPath(t)
	outDir := t.TempDir()

	art, gate, err := RunConfirm(manifestPath, capture.ArmS0, capture.ArmP300, 7108, false, outDir)
	if err != nil {
		t.Fatalf("RunConfirm failed: %v", err)
	}

	// Exactly 60 scored turns across 30 held-out clusters (H1-H6, 5 each).
	if len(art.Rows) != 60 {
		t.Fatalf("expected 60 confirm rows, got %d", len(art.Rows))
	}

	abPairs := make(map[string]bool)
	baPairs := make(map[string]bool)
	clusters := make(map[string]bool)
	armCounts := make(map[string]int)

	for _, r := range art.Rows {
		if r.ClipID == "X1-01" || r.ClipID == "X1-02" || r.ClipID == "X1-03" {
			t.Errorf("unscored boundary clip %s leaked into scored confirm rows", r.ClipID)
		}
		if r.InputProvenance != ProvenanceSyntheticOffline {
			t.Errorf("row %s provenance=%q want %q", r.TrialID, r.InputProvenance, ProvenanceSyntheticOffline)
		}
		if !r.IsValidOutcome() {
			t.Errorf("row %s invalid: disp=%s label=%s violation=%s", r.TrialID, r.FinalDisposition, r.CorrectnessLabel, r.SafetyViolation)
		}
		clusters[r.SourceCluster] = true
		armCounts[r.Arm]++
		switch r.PairOrder {
		case "AB":
			abPairs[r.ClipID] = true
		case "BA":
			baPairs[r.ClipID] = true
		default:
			t.Errorf("unexpected pair_order %q on row %s", r.PairOrder, r.TrialID)
		}
	}

	if len(clusters) != 30 {
		t.Errorf("expected 30 distinct source clusters, got %d", len(clusters))
	}
	if len(abPairs) != 15 || len(baPairs) != 15 {
		t.Errorf("expected 15 AB and 15 BA pairs, got AB=%d BA=%d", len(abPairs), len(baPairs))
	}
	if armCounts["S0"] != 30 || armCounts["P300"] != 30 {
		t.Errorf("expected 30 S0 and 30 P300 turns, got %v", armCounts)
	}

	// Bootstrap & stratified slices verification.
	boot := art.Summary.Bootstrap
	if boot == nil {
		t.Fatalf("expected non-nil Bootstrap summary")
	}
	if boot.Draws != DefaultBootstrapDraws || boot.PairCount != 30 || boot.ClusterCount != 30 {
		t.Errorf("unexpected bootstrap counts: draws=%d pairs=%d clusters=%d", boot.Draws, boot.PairCount, boot.ClusterCount)
	}
	if boot.ValidPairsOnly.PairCount != 30 {
		t.Errorf("expected 30 valid pairs in sensitivity table, got %d", boot.ValidPairsOnly.PairCount)
	}
	for _, sliceName := range []string{"no_resume", "corrected", "contention"} {
		sb, ok := art.Summary.CategoryBootstraps[sliceName]
		if !ok || sb.PairCount == 0 {
			t.Errorf("expected non-empty stratified slice %q in CategoryBootstraps", sliceName)
		}
	}

	// Gate checks: offline software contract must pass, while overall release decision stays inconclusive.
	if !gate.Passed {
		t.Errorf("expected Ada 07 software gate to pass on P300, got reasons=%v", gate.Reasons)
	}
	if !gate.SafetyPassed || !gate.ReliabilityPassed || !gate.SpeedPassed || !gate.TailPassed || !gate.WorkloadPassed {
		t.Errorf("expected all gate sub-checks true, got %+v", gate)
	}
	if gate.PairedMedianGainMS < MinPairedMedianGainMS || gate.CI95LowMS <= 0 {
		t.Errorf("expected paired median gain >= 100ms with CI > 0, got %.1f [%.1f, %.1f]",
			gate.PairedMedianGainMS, gate.CI95LowMS, gate.CI95HighMS)
	}
	if gate.CombinedBusyRatio > MaxBusyTimeRatio {
		t.Errorf("expected combined busy ratio <= 1.5x, got %.2fx", gate.CombinedBusyRatio)
	}
	if art.Summary.Decision != DecisionInconclusive {
		t.Errorf("expected top-level decision=%q on synthetic dry-run, got %q", DecisionInconclusive, art.Summary.Decision)
	}
	hasHumanPending := false
	hasSafariPending := false
	for _, p := range art.Summary.PendingChecks {
		low := strings.ToLower(p)
		if strings.Contains(low, "human") {
			hasHumanPending = true
		}
		if strings.Contains(low, "safari") {
			hasSafariPending = true
		}
	}
	if !hasHumanPending || !hasSafariPending {
		t.Errorf("expected PendingChecks to list both human recordings and Safari hardware check; got %v", art.Summary.PendingChecks)
	}

	// X1 boundary diagnostics must appear in report.md.
	for _, xid := range []string{"X1-01", "X1-02", "X1-03"} {
		if !strings.Contains(art.ReportMarkdown, xid) {
			t.Errorf("expected X1 boundary diagnostic %s in report.md", xid)
		}
	}

	// Full redaction + artifact reload round-trip.
	reloaded, err := ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(confirm) failed: %v", err)
	}
	if len(reloaded.Rows) != 60 {
		t.Errorf("reloaded confirm rows=%d want 60", len(reloaded.Rows))
	}
	if err := ValidateRedactedText("report.md", reloaded.ReportMarkdown); err != nil {
		t.Errorf("report.md redaction failed: %v", err)
	}
}

func TestExecuteSingleTrialPacedRealtime(t *testing.T) {
	manifest, err := capture.LoadManifest(testManifestPath(t))
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	var p1, p3 capture.ManifestCase
	for _, c := range manifest.Cases {
		if c.ID == "P1" {
			p1 = c
		}
		if c.ID == "P3" {
			p3 = c
		}
	}

	for _, tc := range []struct {
		name string
		c    capture.ManifestCase
		arm  capture.Arm
	}{
		{"paced_p1_p300", p1, capture.ArmP300},
		{"paced_p3_p300_correction", p3, capture.ArmP300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wf, wfErr := buildCaseWaveform(tc.c, 48000, "")
			if wfErr != nil {
				t.Fatalf("buildCaseWaveform: %v", wfErr)
			}
			res, rErr := executeSingleTrial(trialRunParams{
				RunID:        "paced-smoke",
				ExperimentID: "07-paced",
				TrialID:      tc.name,
				Case:         tc.c,
				Waveform:     wf,
				Arm:          tc.arm,
				Order:        1,
				CodeRevision: "test-rev",
				Paced:        true,
			})
			if rErr != nil {
				t.Fatalf("executeSingleTrial(paced=true) failed: %v", rErr)
			}
			if err := ValidateRedacted(res.Row); err != nil {
				t.Fatalf("ValidateRedacted failed: %v", err)
			}
			if res.Row.ClockMode != ClockModePacedRealtime {
				t.Errorf("clock_mode=%q want %q", res.Row.ClockMode, ClockModePacedRealtime)
			}
			if !res.Row.IsValidOutcome() {
				t.Errorf("expected valid outcome, got disp=%s label=%s violation=%s",
					res.Row.FinalDisposition, res.Row.CorrectnessLabel, res.Row.SafetyViolation)
			}
			if res.StalePresentation || res.PreFinalOutput || res.ExtraHistory || res.SinkViolations > 0 {
				t.Errorf("safety violation in paced trial: stale=%t preFinal=%t extraHist=%t sinkV=%d",
					res.StalePresentation, res.PreFinalOutput, res.ExtraHistory, res.SinkViolations)
			}
		})
	}
}

func TestConvertF1AndF2StudyToArtifact(t *testing.T) {
	f1Res, err := f1.RunStudy(7107)
	if err != nil {
		t.Fatalf("f1.RunStudy failed: %v", err)
	}
	f1Art := ConvertF1StudyToArtifact(f1Res, "test-rev", 7107)
	f1Dir := t.TempDir()
	if err := WriteArtifactDir(f1Dir, f1Art); err != nil {
		t.Fatalf("WriteArtifactDir(F1) failed: %v", err)
	}
	if _, err := ReadArtifactDir(f1Dir); err != nil {
		t.Fatalf("ReadArtifactDir(F1) failed: %v", err)
	}

	f2Res, err := f2.RunStudy(7107)
	if err != nil {
		t.Fatalf("f2.RunStudy failed: %v", err)
	}
	f2Art := ConvertF2StudyToArtifact(f2Res, "test-rev", 7107)
	f2Dir := t.TempDir()
	if err := WriteArtifactDir(f2Dir, f2Art); err != nil {
		t.Fatalf("WriteArtifactDir(F2) failed: %v", err)
	}
	if _, err := ReadArtifactDir(f2Dir); err != nil {
		t.Fatalf("ReadArtifactDir(F2) failed: %v", err)
	}
}
