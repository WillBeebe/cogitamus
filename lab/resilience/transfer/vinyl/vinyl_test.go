package vinyl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	labvinyl "github.com/WillBeebe/cogitamus/lab/vinyl"
)

// TestVerifierLeadAndTamperRegression verifies that lab/vinyl.Verifier strictly
// enforces the 880ms Commit-before-Reveal lead, rejects early reveal, ignores
// post-Commit slice mutation, and rejects double reveal.
func TestVerifierLeadAndTamperRegression(t *testing.T) {
	var v labvinyl.Verifier
	truth := labvinyl.Song(FamiliarSongSeed, 2)
	block0 := make([]float64, labvinyl.Block)
	copy(block0, truth[:labvinyl.Block])

	seenAt := tickClock(0)
	dueAt := tickClock(labvinyl.HalfTurn - 1) // 0.880s lead
	if gotLead := (dueAt - seenAt) * 1000; math.Abs(gotLead-MinRequiredLeadMS) > 1e-6 {
		t.Fatalf("unexpected lead: got %.3fms want %.3fms", gotLead, MinRequiredLeadMS)
	}

	if err := v.Commit(0, seenAt, dueAt, block0, true); err != nil {
		t.Fatalf("Commit(0) failed: %v", err)
	}

	// Post-commit tampering: mutate the caller's slice after Commit.
	for i := range block0 {
		block0[i] = -block0[i]
	}

	// Early reveal before dueAt must be rejected and leave verifier state intact.
	if _, err := v.Reveal(0, dueAt-0.001, truth[:labvinyl.Block]); err == nil {
		t.Fatal("expected early Reveal before 880ms dueAt to fail")
	}

	// Reveal at or after dueAt must succeed and reflect the untampered committed samples.
	check, err := v.Reveal(0, tickClock(labvinyl.HalfTurn), truth[:labvinyl.Block])
	if err != nil {
		t.Fatalf("valid Reveal(0) failed: %v", err)
	}
	if !check.Valid || check.Corr < 0.999 {
		t.Fatalf("expected untampered exact match after post-commit mutation, got valid=%v corr=%.6f", check.Valid, check.Corr)
	}
	if check.LeadMS < MinRequiredLeadMS-1e-6 {
		t.Fatalf("expected lead >= %.1fms, got %.3fms", MinRequiredLeadMS, check.LeadMS)
	}

	// Post-reveal tampering: re-revealing the same index must be rejected.
	if _, err := v.Reveal(0, tickClock(labvinyl.HalfTurn+1), truth[:labvinyl.Block]); err == nil {
		t.Fatal("expected duplicate Reveal(0) to fail")
	}
}

func TestTransferWorkloadAllConditionsAndStrategies(t *testing.T) {
	report, err := RunAll(context.Background())
	if err != nil {
		t.Fatalf("RunAll failed: %v", err)
	}
	if report.Lesson.Shift != 3 {
		t.Fatalf("expected inherited calibration shift +3, got %+d", report.Lesson.Shift)
	}
	wantTrials := len(DefaultConditions()) * len(AllStrategies())
	if len(report.Results) != wantTrials {
		t.Fatalf("got %d results, want %d", len(report.Results), wantTrials)
	}

	byKey := make(map[string]TrialResult, len(report.Results))
	for _, r := range report.Results {
		if r.Scores.MinLeadMS < MinRequiredLeadMS-1e-6 {
			t.Errorf("%s/%s min lead %.3fms < %.1fms", r.Condition, r.Strategy, r.Scores.MinLeadMS, MinRequiredLeadMS)
		}
		if r.FailureMode == "" {
			t.Errorf("%s/%s missing failure_mode", r.Condition, r.Strategy)
		}
		byKey[string(r.Condition)+"/"+string(r.Strategy)] = r
	}

	// 0. Baseline: all strategies achieve high correlation on the familiar calibrated record.
	for _, strat := range AllStrategies() {
		r := byKey[string(ConditionBaseline)+"/"+string(strat)]
		if r.Scores.Corr < 0.90 {
			t.Errorf("baseline/%s expected corr >= 0.90, got %.4f", strat, r.Scores.Corr)
		}
	}

	// 1. Silent grooves: optical_only and hybrid must abstain (0 valid blocks);
	// stored_score hallucinates full playback.
	for _, strat := range []Strategy{StrategyOpticalOnly, StrategyHybrid} {
		r := byKey[string(ConditionSilentGrooves)+"/"+string(strat)]
		if r.Scores.Valid != 0 || r.Abstained != r.Scores.Blocks {
			t.Errorf("silent_grooves/%s expected full abstention, got valid=%d abstained=%d blocks=%d",
				strat, r.Scores.Valid, r.Abstained, r.Scores.Blocks)
		}
	}
	if r := byKey[string(ConditionSilentGrooves)+"/"+string(StrategyStoredScore)]; r.Scores.Valid != r.Scores.Blocks {
		t.Errorf("silent_grooves/stored_score expected hallucinated blocks=%d, got %d", r.Scores.Blocks, r.Scores.Valid)
	}

	// 2. Frame dropout: hybrid bridges transient dropouts via ResolveAlternate
	// once prior optical agreement is established, while abstaining on unconfirmed dropouts.
	optDropout := byKey[string(ConditionFrameDropout)+"/"+string(StrategyOpticalOnly)]
	hybDropout := byKey[string(ConditionFrameDropout)+"/"+string(StrategyHybrid)]
	if hybDropout.Bridged == 0 {
		t.Errorf("frame_dropout/hybrid expected bridged > 0 via ResolveAlternate, got 0")
	}
	if hybDropout.Scores.Valid <= optDropout.Scores.Valid {
		t.Errorf("frame_dropout/hybrid valid (%d) should exceed optical_only valid (%d)",
			hybDropout.Scores.Valid, optDropout.Scores.Valid)
	}
	if hybDropout.Abstained == 0 {
		t.Errorf("frame_dropout/hybrid expected abstained > 0 on initial unconfirmed dropouts, got 0")
	}
	if hybDropout.Scores.Corr < optDropout.Scores.Corr {
		t.Errorf("frame_dropout/hybrid corr (%.4f) should be >= optical_only corr (%.4f)",
			hybDropout.Scores.Corr, optDropout.Scores.Corr)
	}

	// 2. Wrong familiar record: stored_score fails (<0.25 corr), optical_only and hybrid track Song(9,12) (>0.90).
	if r := byKey[string(ConditionWrongFamiliarRecord)+"/"+string(StrategyStoredScore)]; r.Scores.Corr >= 0.25 {
		t.Errorf("wrong_familiar_record/stored_score expected low corr, got %.4f", r.Scores.Corr)
	}
	for _, strat := range []Strategy{StrategyOpticalOnly, StrategyHybrid} {
		r := byKey[string(ConditionWrongFamiliarRecord)+"/"+string(strat)]
		if r.Scores.Corr < 0.90 {
			t.Errorf("wrong_familiar_record/%s expected corr >= 0.90, got %.4f", strat, r.Scores.Corr)
		}
	}

	// 3. Speed change: stored_score desyncs (<0.25 corr), optical_only and hybrid stay locked (>0.90).
	if r := byKey[string(ConditionSpeedChange)+"/"+string(StrategyStoredScore)]; r.Scores.Corr >= 0.25 {
		t.Errorf("speed_change/stored_score expected low corr, got %.4f", r.Scores.Corr)
	}
	for _, strat := range []Strategy{StrategyOpticalOnly, StrategyHybrid} {
		r := byKey[string(ConditionSpeedChange)+"/"+string(strat)]
		if r.Scores.Corr < 0.90 {
			t.Errorf("speed_change/%s expected corr >= 0.90, got %.4f", strat, r.Scores.Corr)
		}
	}

	// 4. Shifted camera (-3px vs inherited +3px): hybrid recovers via causal shift adaptation.
	optShifted := byKey[string(ConditionShiftedCamera)+"/"+string(StrategyOpticalOnly)]
	hybShifted := byKey[string(ConditionShiftedCamera)+"/"+string(StrategyHybrid)]
	if hybShifted.AdaptedShift != -3 {
		t.Errorf("shifted_camera/hybrid expected adapted_shift=-3, got %d", hybShifted.AdaptedShift)
	}
	if hybShifted.Scores.Corr <= optShifted.Scores.Corr+0.20 {
		t.Errorf("shifted_camera/hybrid (%.4f) should substantially outperform optical_only (%.4f)",
			hybShifted.Scores.Corr, optShifted.Scores.Corr)
	}
}

func TestRunTrialValidationErrors(t *testing.T) {
	ctx := context.Background()
	cond := DefaultConditions()[0]
	familiar := labvinyl.Song(FamiliarSongSeed, RecordDurationSec)
	adapter, err := newStoredScoreAdapter(familiar)
	if err != nil {
		t.Fatalf("newStoredScoreAdapter: %v", err)
	}

	for _, badShift := range []int{-5, 5} {
		if _, err := RunTrial(ctx, cond, StrategyOpticalOnly, labvinyl.Lesson{Shift: badShift}, familiar, adapter); err == nil {
			t.Errorf("expected error for out-of-range lesson shift %d", badShift)
		}
	}

	for _, strat := range []Strategy{StrategyStoredScore, StrategyHybrid} {
		if _, err := RunTrial(ctx, cond, strat, labvinyl.Lesson{Shift: 3}, familiar, nil); err == nil {
			t.Errorf("expected error for nil scoreAdapter with strategy %q", strat)
		}
	}

	badSpeed := cond
	badSpeed.SpeedRatio = -1.0
	if _, err := RunTrial(ctx, badSpeed, StrategyOpticalOnly, labvinyl.Lesson{Shift: 3}, familiar, adapter); err == nil {
		t.Errorf("expected error for negative speed ratio %v", badSpeed.SpeedRatio)
	}
}

func TestResultsArtifactsIntegrity(t *testing.T) {
	resultsDir := filepath.Join("results")
	sumsRaw, err := os.ReadFile(filepath.Join(resultsDir, "SHA256SUMS"))
	if err != nil {
		t.Fatalf("read results/SHA256SUMS: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(sumsRaw)), "\n")
	if len(lines) < 2 {
		t.Fatalf("expected at least 2 entries in SHA256SUMS, got %d", len(lines))
	}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			t.Fatalf("malformed SHA256SUMS line: %q", line)
		}
		wantHex, name := fields[0], fields[1]
		data, err := os.ReadFile(filepath.Join(resultsDir, name))
		if err != nil {
			t.Fatalf("read results/%s: %v", name, err)
		}
		got := sha256.Sum256(data)
		if gotHex := hex.EncodeToString(got[:]); gotHex != wantHex {
			t.Errorf("results/%s sha256 mismatch: got %s want %s", name, gotHex, wantHex)
		}
		if name == "vinyl_transfer.json" {
			var rep TransferReport
			if err := json.Unmarshal(data, &rep); err != nil {
				t.Fatalf("unmarshal vinyl_transfer.json: %v", err)
			}
			if len(rep.Results) != len(DefaultConditions())*len(AllStrategies()) {
				t.Errorf("vinyl_transfer.json has %d results, want %d", len(rep.Results), len(DefaultConditions())*len(AllStrategies()))
			}
		}
	}
}
