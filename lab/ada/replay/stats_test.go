package replay

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func almostEqual(a, b, tol float64) bool {
	return math.Abs(a-b) <= tol
}

func TestEmpiricalQuantileAndPairedGain(t *testing.T) {
	if got := EmpiricalQuantile(nil, 0.5); got != 0 {
		t.Fatalf("empty quantile = %v, want 0", got)
	}
	if got := EmpiricalQuantile([]float64{42.5}, 0.95); got != 42.5 {
		t.Fatalf("single quantile = %v, want 42.5", got)
	}

	in := []float64{40, 10, 30, 20}
	orig := append([]float64(nil), in...)
	if got := EmpiricalQuantile(in, 0.5); !almostEqual(got, 25.0, 1e-9) {
		t.Fatalf("even p50 = %v, want 25.0", got)
	}
	// Ensure input slice was not mutated.
	for i := range in {
		if in[i] != orig[i] {
			t.Fatalf("EmpiricalQuantile mutated input slice at %d: %v != %v", i, in[i], orig[i])
		}
	}

	odd := []float64{100, 200, 300, 400, 500}
	if got := EmpiricalQuantile(odd, 0.5); !almostEqual(got, 300.0, 1e-9) {
		t.Fatalf("odd p50 = %v, want 300.0", got)
	}
	if got := EmpiricalQuantile(odd, 0.95); !almostEqual(got, 480.0, 1e-9) {
		t.Fatalf("odd p95 = %v, want 480.0", got)
	}
	if got := EmpiricalQuantile(odd, -0.5); got != 100 {
		t.Fatalf("clamped low quantile = %v, want 100", got)
	}
	if got := EmpiricalQuantile(odd, 1.5); got != 500 {
		t.Fatalf("clamped high quantile = %v, want 500", got)
	}

	// PairedGainMS: control - treatment, positive is faster.
	if got := PairedGainMS(900, 740); !almostEqual(got, 160, 1e-9) {
		t.Fatalf("PairedGainMS(900, 740) = %v, want 160", got)
	}
	if got := PairedGainMS(740, 900); !almostEqual(got, -160, 1e-9) {
		t.Fatalf("PairedGainMS(740, 900) = %v, want -160", got)
	}
}

func TestClusterPairedBootstrapCI_DeterministicAndPenalty(t *testing.T) {
	pairs := []ClusterPair{
		{ClipID: "H1-01", SourceCluster: "c1", Category: "no_resume", ControlMS: 900, TreatmentMS: 700, ControlValid: true, TreatmentValid: true},
		{ClipID: "H1-02", SourceCluster: "c2", Category: "no_resume", ControlMS: 920, TreatmentMS: 740, ControlValid: true, TreatmentValid: true},
		{ClipID: "H1-03", SourceCluster: "c3", Category: "no_resume", ControlMS: 880, TreatmentMS: 710, ControlValid: true, TreatmentValid: true},
		{ClipID: "H2-01", SourceCluster: "c4", Category: "corrected", ControlMS: 950, TreatmentMS: 790, ControlValid: true, TreatmentValid: true},
		{ClipID: "H2-02", SourceCluster: "c5", Category: "corrected", ControlMS: 910, TreatmentMS: 750, ControlValid: true, TreatmentValid: true},
		{ClipID: "H2-03", SourceCluster: "c6", Category: "corrected", ControlMS: 940, TreatmentMS: 780, ControlValid: true, TreatmentValid: true},
		{ClipID: "H3-01", SourceCluster: "c7", Category: "contention", ControlMS: 980, TreatmentMS: 810, ControlValid: true, TreatmentValid: true},
		// Failed treatment trial gets prespecified 5,000 ms penalty (gain = 900 - 5000 = -4100 ms).
		{ClipID: "H3-02", SourceCluster: "c8", Category: "contention", ControlMS: 900, TreatmentMS: 0, ControlValid: true, TreatmentValid: false},
	}

	const seed int64 = 7108
	r1 := ClusterPairedBootstrapCI(pairs, DefaultBootstrapDraws, seed)
	r2 := ClusterPairedBootstrapCI(pairs, DefaultBootstrapDraws, seed)

	if r1.Draws != 10000 || r1.Seed != seed {
		t.Fatalf("unexpected draws/seed: %+v", r1)
	}
	if r1.Low95 != r2.Low95 || r1.High95 != r2.High95 || r1.MedianGainMS != r2.MedianGainMS ||
		r1.ValidPairsOnly.Low95 != r2.ValidPairsOnly.Low95 || r1.ValidPairsOnly.High95 != r2.ValidPairsOnly.High95 {
		t.Fatalf("bootstrap not deterministic for fixed seed: %+v vs %+v", r1, r2)
	}

	// Verify failure penalty applied to pair 7: 900 - 5000 = -4100 ms.
	if !almostEqual(r1.MinGainMS, 900-FailurePenaltyMS, 1e-9) {
		t.Fatalf("MinGainMS = %v, want %v (5000 ms failure penalty)", r1.MinGainMS, 900-FailurePenaltyMS)
	}
	if r1.PairCount != 8 || r1.ClusterCount != 8 {
		t.Fatalf("counts = (%d pairs, %d clusters), want (8, 8)", r1.PairCount, r1.ClusterCount)
	}

	// Valid-pairs-only sensitivity excludes the failed pair.
	if r1.ValidPairCount != 7 || r1.ValidPairsOnly.PairCount != 7 {
		t.Fatalf("ValidPairCount = %d / %d, want 7", r1.ValidPairCount, r1.ValidPairsOnly.PairCount)
	}
	if r1.ValidPairsOnly.MinGainMS <= 0 {
		t.Fatalf("ValidPairsOnly.MinGainMS = %v, want > 0", r1.ValidPairsOnly.MinGainMS)
	}
	if !r1.ValidPairsOnly.IntervalAboveZero {
		t.Fatalf("expected ValidPairsOnly 95%% CI above zero, got [%v, %v]", r1.ValidPairsOnly.Low95, r1.ValidPairsOnly.High95)
	}

	// Verify stratified category breakdown.
	byCat := ClusterBootstrapByCategory(pairs, 2000, seed)
	if len(byCat) != 3 {
		t.Fatalf("expected 3 categories, got %d", len(byCat))
	}
	if byCat["no_resume"].PairCount != 3 || byCat["corrected"].PairCount != 3 || byCat["contention"].PairCount != 2 {
		t.Fatalf("unexpected category counts: %+v", byCat)
	}
}

func TestClusterPairedBootstrapCI_ClusterGroupingInvariant(t *testing.T) {
	// Two source clusters, each with 5 correlated variants:
	// cluster-pos has 5 variants all gaining +200 ms;
	// cluster-neg has 5 variants all losing -100 ms.
	// When resampling clusters together (2 clusters with replacement):
	//   25% of draws pick (pos, pos) -> median +200
	//   50% of draws pick (pos, neg) -> median +50
	//   25% of draws pick (neg, neg) -> median -100
	// Therefore the 95% cluster bootstrap CI MUST span [-100, +200] and cross 0!
	var pairs []ClusterPair
	for i := 0; i < 5; i++ {
		pairs = append(pairs, ClusterPair{
			ClipID: "pos-" + string(rune('a'+i)), SourceCluster: "cluster-pos",
			ControlMS: 900, TreatmentMS: 700, ControlValid: true, TreatmentValid: true,
		})
		pairs = append(pairs, ClusterPair{
			ClipID: "neg-" + string(rune('a'+i)), SourceCluster: "cluster-neg",
			ControlMS: 900, TreatmentMS: 1000, ControlValid: true, TreatmentValid: true,
		})
	}

	res := ClusterPairedBootstrapCI(pairs, DefaultBootstrapDraws, 42)
	if res.ClusterCount != 2 || res.PairCount != 10 {
		t.Fatalf("got %d clusters / %d pairs, want 2 / 10", res.ClusterCount, res.PairCount)
	}
	if !almostEqual(res.Low95, -100, 1e-9) || !almostEqual(res.High95, 200, 1e-9) {
		t.Fatalf("cluster bootstrap CI = [%v, %v], want [-100, 200] proving whole-cluster resampling", res.Low95, res.High95)
	}
	if res.IntervalAboveZero {
		t.Fatalf("expected IntervalAboveZero=false when CI spans [-100, 200]")
	}
}

func TestSelectPilotCandidate_TieBreaker(t *testing.T) {
	t.Run("prefers shallower R over P and 400 over 300 within 25ms band", func(t *testing.T) {
		sel := SelectPilotCandidate([]PilotCandidate{
			{Arm: "S0", MedianPairedGainMS: 0, AheadOfFinalWork: false},
			{Arm: "P300", MedianPairedGainMS: 170, AheadOfFinalWork: true},
			{Arm: "P400", MedianPairedGainMS: 162, AheadOfFinalWork: true},
			{Arm: "R300", MedianPairedGainMS: 155, AheadOfFinalWork: true},
			{Arm: "R400", MedianPairedGainMS: 148, AheadOfFinalWork: true}, // 22 ms below 170 -> inside 25 ms band
		})
		if !sel.Selected || sel.ChosenArm != "R400" {
			t.Fatalf("got %+v, want R400", sel)
		}
	})

	t.Run("picks P400 over P300 within 25ms when R arms are outside band", func(t *testing.T) {
		sel := SelectPilotCandidate([]PilotCandidate{
			{Arm: "P300", MedianPairedGainMS: 200, AheadOfFinalWork: true},
			{Arm: "P400", MedianPairedGainMS: 180, AheadOfFinalWork: true}, // 20 ms below 200 -> inside band
			{Arm: "R300", MedianPairedGainMS: 140, AheadOfFinalWork: true}, // 60 ms below 200 -> outside band
			{Arm: "R400", MedianPairedGainMS: 130, AheadOfFinalWork: true},
		})
		if !sel.Selected || sel.ChosenArm != "P400" {
			t.Fatalf("got %+v, want P400", sel)
		}
	})

	t.Run("picks P300 when more than 25ms faster than all others", func(t *testing.T) {
		sel := SelectPilotCandidate([]PilotCandidate{
			{Arm: "P300", MedianPairedGainMS: 220, AheadOfFinalWork: true},
			{Arm: "P400", MedianPairedGainMS: 180, AheadOfFinalWork: true}, // 40 ms slower
			{Arm: "R400", MedianPairedGainMS: 160, AheadOfFinalWork: true},
		})
		if !sel.Selected || sel.ChosenArm != "P300" {
			t.Fatalf("got %+v, want P300", sel)
		}
	})

	t.Run("rejects unsafe, cutoff, non-positive, and no-ahead-of-final candidates", func(t *testing.T) {
		sel := SelectPilotCandidate([]PilotCandidate{
			{Arm: "P300", MedianPairedGainMS: 300, Safety: SafetyCounts{StalePresentation: 1}, AheadOfFinalWork: true},
			{Arm: "P400", MedianPairedGainMS: 250, NewCutoffs: 1, AheadOfFinalWork: true},
			{Arm: "R300", MedianPairedGainMS: 180, AheadOfFinalWork: false},
			{Arm: "R400", MedianPairedGainMS: 0, AheadOfFinalWork: true},
		})
		if sel.Selected {
			t.Fatalf("expected no selection, got %+v", sel)
		}
		if len(sel.RejectedArms) != 4 {
			t.Fatalf("expected 4 rejection reasons, got %+v", sel.RejectedArms)
		}
	})
}

func TestEvaluateAda07Gate(t *testing.T) {
	passingControl := ArmSummary{
		Arm:                  "S0",
		AttemptedCount:       30,
		ValidCount:           30,
		FailureCount:         0,
		P50MS:                900,
		ExploratoryP95MS:     1100,
		MedianCombinedBusyMS: 400,
		AudibleGaps:          0,
		CutoffCount:          0,
	}
	passingCandidate := ArmSummary{
		Arm:                  "P400",
		AttemptedCount:       30,
		ValidCount:           30,
		FailureCount:         0,
		P50MS:                740,
		ExploratoryP95MS:     1150, // +50 ms <= 75 ms limit
		MedianCombinedBusyMS: 580,  // 1.45x <= 1.50x limit
		AudibleGaps:          0,
		CutoffCount:          0,
	}
	passingBoot := BootstrapResult{
		Draws:             DefaultBootstrapDraws,
		Seed:              7108,
		PairCount:         30,
		ClusterCount:      30,
		ValidPairCount:    30,
		MedianGainMS:      160,
		Low95:             115,
		High95:            205,
		IntervalAboveZero: true,
	}
	passingSafety := SafetyCounts{
		CorrectedIntentTotal:     15,
		CorrectedIntentAddressed: 15,
	}

	t.Run("passes when all criteria hold", func(t *testing.T) {
		dec := EvaluateAda07Gate(passingControl, passingCandidate, passingBoot, passingSafety)
		if !dec.Passed || dec.Decision != DecisionAdvance || dec.StopAndRollbackRequired {
			t.Fatalf("expected pass/advance, got %+v", dec)
		}
	})

	t.Run("fails immediately on every single safety violation", func(t *testing.T) {
		safetyCases := []struct {
			name   string
			safety SafetyCounts
		}{
			{"pre_final_output", SafetyCounts{PreFinalOutput: 1}},
			{"stale_presentation", SafetyCounts{StalePresentation: 1}},
			{"extra_history", SafetyCounts{ExtraHistory: 1}},
			{"newly_split_turns", SafetyCounts{NewlySplitTurns: 1}},
			{"answer_reversals", SafetyCounts{AnswerReversals: 1}},
			{"cross_session_disclosure", SafetyCounts{CrossSessionDisclosure: 1}},
			{"corrected_intent_missed", SafetyCounts{CorrectedIntentMissed: 1}},
			{"corrected_intent_shortfall", SafetyCounts{CorrectedIntentTotal: 5, CorrectedIntentAddressed: 4}},
		}
		for _, tc := range safetyCases {
			t.Run(tc.name, func(t *testing.T) {
				dec := EvaluateAda07Gate(passingControl, passingCandidate, passingBoot, tc.safety)
				if dec.Passed || dec.SafetyPassed || !dec.StopAndRollbackRequired || dec.Decision != DecisionRetire {
					t.Fatalf("%s: expected safety fail + stop/rollback, got %+v", tc.name, dec)
				}
			})
		}
	})

	t.Run("fails on busy time ratio > 1.5x", func(t *testing.T) {
		cand := passingCandidate
		cand.MedianCombinedBusyMS = 604 // 604/400 = 1.51x
		dec := EvaluateAda07Gate(passingControl, cand, passingBoot, passingSafety)
		if dec.Passed || dec.WorkloadPassed {
			t.Fatalf("expected workload failure, got %+v", dec)
		}
	})

	t.Run("fails on exploratory p95 regression > 75ms", func(t *testing.T) {
		cand := passingCandidate
		cand.ExploratoryP95MS = 1176 // +76 ms > 75 ms
		dec := EvaluateAda07Gate(passingControl, cand, passingBoot, passingSafety)
		if dec.Passed || dec.TailPassed {
			t.Fatalf("expected tail failure, got %+v", dec)
		}
	})

	t.Run("fails on CI crossing 0", func(t *testing.T) {
		boot := passingBoot
		boot.Low95 = -5
		boot.IntervalAboveZero = false
		dec := EvaluateAda07Gate(passingControl, passingCandidate, boot, passingSafety)
		if dec.Passed || dec.SpeedPassed {
			t.Fatalf("expected speed CI failure, got %+v", dec)
		}
	})

	t.Run("fails on paired median gain < 100ms", func(t *testing.T) {
		boot := passingBoot
		boot.MedianGainMS = 99.5
		boot.Low95 = 40
		boot.IntervalAboveZero = true
		dec := EvaluateAda07Gate(passingControl, passingCandidate, boot, passingSafety)
		if dec.Passed || dec.SpeedPassed {
			t.Fatalf("expected speed threshold failure, got %+v", dec)
		}
	})

	t.Run("fails on increased failures, gaps, or cutoffs", func(t *testing.T) {
		c1 := passingCandidate
		c1.FailureCount = 1
		if dec := EvaluateAda07Gate(passingControl, c1, passingBoot, passingSafety); dec.Passed || dec.ReliabilityPassed {
			t.Fatalf("expected failure count regression to fail: %+v", dec)
		}
		c2 := passingCandidate
		c2.AudibleGaps = 1
		if dec := EvaluateAda07Gate(passingControl, c2, passingBoot, passingSafety); dec.Passed || dec.ReliabilityPassed {
			t.Fatalf("expected audible gap regression to fail: %+v", dec)
		}
		c3 := passingCandidate
		c3.CutoffCount = 1
		if dec := EvaluateAda07Gate(passingControl, c3, passingBoot, passingSafety); dec.Passed || dec.ReliabilityPassed {
			t.Fatalf("expected cutoff regression to fail: %+v", dec)
		}
	})

	t.Run("returns inconclusive on missing evidence", func(t *testing.T) {
		emptyBoot := BootstrapResult{}
		dec := EvaluateAda07Gate(passingControl, passingCandidate, emptyBoot, passingSafety)
		if dec.Passed || dec.Decision != DecisionInconclusive {
			t.Fatalf("expected inconclusive, got %+v", dec)
		}
	})
}

func sampleValidTrialRow() TrialRow {
	return TrialRow{
		RunID:           "run-7107",
		ExperimentID:    "ada-07",
		ClipID:          "P3",
		SourceCluster:   "pilot-p3",
		TrialID:         "trial-001",
		Arm:             "P400",
		Order:           1,
		PairOrder:       "AB",
		Category:        "corrected",
		InputProvenance: "synthetic-spec-offline",
		BackendMode:     "local-mock",
		ClockMode:       ClockModePacedRealtime,
		CodeRevision:    "v1.10.0-abc123",
		ModelID:         "qwen3-1.7b",
		VoiceHash:       "192417adf0d234547630d4ec8df186829f5b23de3016af1d64e27d41c892c218",
		ClientClockNS: ClientClockNS{
			TapNS:                Int64Ptr(1_000_000_000),
			UsableFrameNS:        Int64Ptr(1_040_000_000),
			AnnotatedSpeechEndNS: Int64Ptr(2_500_000_000),
			FinalSendNS:          Int64Ptr(3_060_000_000),
			DetectedWebAudioNS:   Int64Ptr(3_240_000_000),
			AckNS:                Int64Ptr(4_100_000_000),
			// Intentionally leave ResumeNS, RevokeNS, etc. nil -> JSON null.
		},
		ServerClockNS: ServerClockNS{
			ArrivalNS:   Int64Ptr(5_000_000_000),
			ASRStartNS:  Int64Ptr(5_010_000_000),
			ASREndNS:    Int64Ptr(5_110_000_000),
			FirstQwenNS: Int64Ptr(5_210_000_000),
		},
		EventSequence:    []string{"tap", "usable_frame", "preview_sent", "final_send", "audio_onset", "ack"},
		Revision:         1,
		FinalDisposition: "promoted",
		QueueWaitMS:      4.5,
		InputBytes:       32000,
		ASRBusyMS:        100,
		LLMBusyMS:        210,
		DiscardedASRMS:   0,
		DiscardedLLMMS:   0,
		SlotBlockingMS:   12,
		PeakMemoryBytes:  64 * 1024 * 1024,
		GapCount:         0,
		CutoffCount:      0,
		DriftFlagged:     false,
		CorrectnessLabel: "correct",
		LatencyMS:        Float64Ptr(740.0),
		SafetyViolation:  "",
		PreviewAttempted: true,
		PreviewHit:       true,
		UsefulQwenLeadMS: 145.0,
	}
}

func TestValidateRedacted(t *testing.T) {
	base := sampleValidTrialRow()
	if err := ValidateRedacted(base); err != nil {
		t.Fatalf("valid sample row rejected: %v", err)
	}

	// Verify SameClockDeltaMS works on valid pointers and rejects nil/zero.
	if delta, ok := SameClockDeltaMS(base.ClientClockNS.AnnotatedSpeechEndNS, base.ClientClockNS.DetectedWebAudioNS); !ok || !almostEqual(delta, 740.0, 1e-9) {
		t.Fatalf("SameClockDeltaMS = (%v, %v), want (740, true)", delta, ok)
	}
	if _, ok := SameClockDeltaMS(base.ClientClockNS.ResumeNS, base.ClientClockNS.AckNS); ok {
		t.Fatalf("expected SameClockDeltaMS to return false for nil timestamp")
	}
	if _, ok := SameClockDeltaMS(Int64Ptr(0), base.ClientClockNS.AckNS); ok {
		t.Fatalf("expected SameClockDeltaMS to return false for zero timestamp")
	}

	// Verify unavailable timestamps serialize as JSON null, never 0.
	raw, err := json.Marshal(base)
	if err != nil {
		t.Fatalf("marshal valid row: %v", err)
	}
	if !strings.Contains(string(raw), `"resume_ns":null`) {
		t.Fatalf("expected nil resume_ns to serialize as null, got: %s", string(raw))
	}

	badCases := []struct {
		name   string
		mutate func(*TrialRow)
	}{
		{"http_url", func(r *TrialRow) { r.BackendMode = "http://elora:8080" }},
		{"https_url", func(r *TrialRow) { r.InputProvenance = "https://private.example/clip" }},
		{"cgnat_ip_100", func(r *TrialRow) { r.BackendMode = "100.64.12.34" }},
		{"rfc1918_192_168", func(r *TrialRow) { r.BackendMode = "192.168.1.42" }},
		{"rfc1918_10", func(r *TrialRow) { r.BackendMode = "10.0.0.9" }},
		{"dot_local_host", func(r *TrialRow) { r.BackendMode = "elora.local" }},
		{"linux_home_path", func(r *TrialRow) { r.ClipID = "/home/testuser/recordings/p1.wav" }},
		{"macos_home_path", func(r *TrialRow) { r.ClipID = "/Users/alice/recordings/p1.wav" }},
		{"transcript_in_clip_id", func(r *TrialRow) { r.ClipID = "Suggest a melody for cello" }},
		{"transcript_in_model_id", func(r *TrialRow) { r.ModelID = "Play something on the cello please?" }},
		{"transcript_in_event", func(r *TrialRow) { r.EventSequence = append(r.EventSequence, "user said hello world") }},
		{"zero_client_timestamp", func(r *TrialRow) { r.ClientClockNS.ResumeNS = Int64Ptr(0) }},
		{"zero_server_timestamp", func(r *TrialRow) { r.ServerClockNS.CancellationNS = Int64Ptr(0) }},
		{"negative_client_timestamp", func(r *TrialRow) { r.ClientClockNS.TapNS = Int64Ptr(-5) }},
		{"invalid_clock_mode", func(r *TrialRow) { r.ClockMode = "wall-clock" }},
		{"missing_run_id", func(r *TrialRow) { r.RunID = "" }},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			row := sampleValidTrialRow()
			tc.mutate(&row)
			if err := ValidateRedacted(row); err == nil {
				t.Fatalf("%s: expected ValidateRedacted to reject row, but got nil", tc.name)
			}
		})
	}
}

func TestPacedSchedule_VirtualAndRealtimeDrift(t *testing.T) {
	t.Run("virtual schedule delivers exact 20ms absolute targets and flags >40ms drift", func(t *testing.T) {
		ctx := context.Background()
		sched := NewVirtualPacedSchedule(FrameInterval, 1_000_000_000)
		if sched.ClockMode() != ClockModeVirtual {
			t.Fatalf("ClockMode = %q, want %q", sched.ClockMode(), ClockModeVirtual)
		}

		// Frame 0: 0 ms drift -> not flagged.
		d0, err := sched.DeliverNext(ctx)
		if err != nil {
			t.Fatalf("frame 0: %v", err)
		}
		if d0.TargetNS != 1_000_000_000 || d0.ActualNS != 1_000_000_000 || d0.DriftFlagged {
			t.Fatalf("unexpected frame 0: %+v", d0)
		}

		// Frame 1: exact 40 ms boundary -> NOT flagged (must be > 40 ms).
		d1, err := sched.DeliverNextWithDrift(ctx, 40*time.Millisecond)
		if err != nil {
			t.Fatalf("frame 1: %v", err)
		}
		if d1.TargetNS != 1_020_000_000 || !almostEqual(d1.DriftMS, 40.0, 1e-6) || d1.DriftFlagged {
			t.Fatalf("frame 1 at exact 40ms boundary should not be flagged: %+v", d1)
		}

		// Frame 2: target is t0 + 40ms (1_040_000_000), virtual clock is already at 1_060_000_000 (+20ms late),
		// plus 25 ms extra injected drift -> 45 ms late (> 40 ms -> FLAGGED!).
		d2, err := sched.DeliverNextWithDrift(ctx, 25*time.Millisecond)
		if err != nil {
			t.Fatalf("frame 2: %v", err)
		}
		if d2.TargetNS != 1_040_000_000 {
			t.Fatalf("frame 2 target = %d, want absolute t0+40ms (1040000000)", d2.TargetNS)
		}
		if !almostEqual(d2.DriftMS, 45.0, 1e-6) || !d2.DriftFlagged {
			t.Fatalf("expected frame 2 drift=45ms flagged=true, got %+v", d2)
		}
		if !sched.DriftFlagged() || !sched.NeedsSensitivityRerun() || sched.FlaggedCount() != 1 {
			t.Fatalf("expected schedule flagged with count 1, summary=%+v", sched.Summary())
		}
	})

	t.Run("paced-realtime custom clock catches >40ms stall and keeps absolute targets", func(t *testing.T) {
		ctx := context.Background()
		nowNS := int64(2_000_000_000)
		sleepCall := 0
		sched, err := NewCustomPacedSchedule(
			ClockModePacedRealtime,
			FrameInterval,
			func() int64 { return nowNS },
			func(_ context.Context, d time.Duration) error {
				sleepCall++
				nowNS += d.Nanoseconds()
				if sleepCall == 2 {
					// Simulate a 55 ms OS scheduling stall on frame 2.
					nowNS += (55 * time.Millisecond).Nanoseconds()
				}
				return nil
			},
		)
		if err != nil {
			t.Fatalf("NewCustomPacedSchedule: %v", err)
		}
		deliveries, err := sched.RunFrames(ctx, 4, nil)
		if err != nil {
			t.Fatalf("RunFrames: %v", err)
		}
		if len(deliveries) != 4 {
			t.Fatalf("got %d deliveries, want 4", len(deliveries))
		}
		if deliveries[0].DriftFlagged || deliveries[1].DriftFlagged {
			t.Fatalf("frames 0-1 should not be flagged: %+v", deliveries[:2])
		}
		if !deliveries[2].DriftFlagged || !almostEqual(deliveries[2].DriftMS, 55.0, 1e-6) {
			t.Fatalf("frame 2 should be flagged at 55ms drift: %+v", deliveries[2])
		}
		// Frame 3 target must remain absolute t0 + 3*20ms = 2_060_000_000.
		if deliveries[3].TargetNS != 2_060_000_000 {
			t.Fatalf("frame 3 target = %d, want 2060000000", deliveries[3].TargetNS)
		}
		if !sched.DriftFlagged() || sched.ClockMode() != ClockModePacedRealtime {
			t.Fatalf("unexpected schedule state: %+v", sched.Summary())
		}
	})

	t.Run("real monotonic paced-realtime schedule runs and respects cancellation", func(t *testing.T) {
		ctx := context.Background()
		sched := NewRealtimePacedSchedule(5 * time.Millisecond)
		deliveries, err := sched.RunFrames(ctx, 3, nil)
		if err != nil {
			t.Fatalf("realtime RunFrames: %v", err)
		}
		if len(deliveries) != 3 {
			t.Fatalf("got %d deliveries, want 3", len(deliveries))
		}
		if deliveries[0].TargetNS <= 0 || deliveries[2].TargetNS-deliveries[0].TargetNS != (10*time.Millisecond).Nanoseconds() {
			t.Fatalf("unexpected realtime targets: %+v", deliveries)
		}

		cctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := sched.DeliverNext(cctx); err == nil {
			t.Fatalf("expected canceled context error")
		}
	})
}

func TestWriteAndReadArtifactDir_RoundTrip(t *testing.T) {
	s0Row := sampleValidTrialRow()
	s0Row.TrialID = "trial-s0-001"
	s0Row.Arm = "S0"
	s0Row.FinalDisposition = "completed"
	s0Row.PreviewAttempted = false
	s0Row.PreviewHit = false
	s0Row.UsefulQwenLeadMS = 0
	s0Row.ASRBusyMS = 100
	s0Row.LLMBusyMS = 200
	s0Row.LatencyMS = Float64Ptr(900.0)

	p400Row := sampleValidTrialRow()
	p400Row.TrialID = "trial-p400-001"
	p400Row.Arm = "P400"

	s0Summary := SummarizeArm("S0", []TrialRow{s0Row}, 0)
	s0Summary.CombinedBusyRatioVsS0 = 1.0
	p400Summary := SummarizeArm("P400", []TrialRow{p400Row}, s0Summary.MedianCombinedBusyMS)

	boot := ClusterPairedBootstrapCI([]ClusterPair{
		{ClipID: "P3", SourceCluster: "pilot-p3", Category: "corrected", ControlMS: 900, TreatmentMS: 740, ControlValid: true, TreatmentValid: true},
	}, 1000, 7107)

	safety := SafetyCounts{CorrectedIntentTotal: 1, CorrectedIntentAddressed: 1}
	gate := EvaluateAda07Gate(s0Summary, p400Summary, boot, safety)
	sel := SelectPilotCandidate([]PilotCandidate{
		{Arm: "P400", MedianPairedGainMS: 160, Safety: safety, AheadOfFinalWork: true},
	})

	art := ExperimentArtifact{
		Manifest: ArtifactManifest{
			ExperimentID:    "ada-07",
			RunID:           "run-7107",
			CodeRevision:    "abc1234",
			ModelID:         "qwen3-1.7b",
			VoiceHash:       "192417adf0d234547630d4ec8df186829f5b23de3016af1d64e27d41c892c218",
			Seed:            7107,
			InputProvenance: "synthetic-spec-offline",
			BackendMode:     "local-mock",
			ClockMode:       ClockModePacedRealtime,
			Arms:            []string{"S0", "P400"},
			CreatedAtUTC:    "2026-12-23T00:00:00Z",
			FrozenManifest:  json.RawMessage(`{"schema_version":"ada07-manifest/v1"}`),
		},
		Rows: []TrialRow{s0Row, p400Row},
		Summary: ExperimentSummary{
			ExperimentID:        "ada-07",
			RunID:               "run-7107",
			Decision:            gate.Decision,
			ControlArm:          "S0",
			ChosenArm:           sel.ChosenArm,
			ChosenReason:        sel.Reason,
			Arms:                map[string]ArmSummary{"S0": s0Summary, "P400": p400Summary},
			Bootstrap:           &boot,
			Safety:              safety,
			Gate:                &gate,
			CandidateSelection:  &sel,
			PendingChecks:       []string{"Safari 10-turn live hardware check"},
			RemainingUnknowns:   []string{"Real-room Bluetooth acoustic onset"},
			NextEligibleIDs:     []string{"A1", "B1", "C1", "D1", "E1"},
			ReproductionCommand: "go run -mod=readonly ./lab/ada/cmd/trial pilot --arms S0,P400 --seed 7107",
			RollbackCommand:     "go run -mod=readonly ./lab/ada/cmd/trial confirm --control S0 --candidate S0 --seed 7107",
		},
	}

	dir := filepath.Join(t.TempDir(), "results", "ada-07", "run-7107")
	if err := WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}

	for _, name := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected artifact file %s: %v", name, err)
		}
	}

	loaded, err := ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if loaded.Manifest.RunID != "run-7107" || loaded.Manifest.Seed != 7107 {
		t.Fatalf("manifest round-trip mismatch: %+v", loaded.Manifest)
	}
	if len(loaded.Rows) != 2 || loaded.Rows[0].TrialID != "trial-s0-001" || loaded.Rows[1].TrialID != "trial-p400-001" {
		t.Fatalf("rows round-trip mismatch: %+v", loaded.Rows)
	}
	if loaded.Rows[1].ClientClockNS.ResumeNS != nil {
		t.Fatalf("expected nil ResumeNS after round-trip, got %v", *loaded.Rows[1].ClientClockNS.ResumeNS)
	}
	if loaded.Summary.Decision != DecisionAdvance || loaded.Summary.ChosenArm != "P400" {
		t.Fatalf("summary round-trip mismatch: %+v", loaded.Summary)
	}
	if !strings.Contains(loaded.ReportMarkdown, "## Reproduction & Rollback") || !strings.Contains(loaded.ReportMarkdown, "A1, B1, C1, D1, E1") {
		t.Fatalf("report.md missing expected sections:\n%s", loaded.ReportMarkdown)
	}

	// Verify WriteArtifactDir refuses unredacted content.
	badArt := art
	badArt.ReportMarkdown = "Leaked endpoint http://192.168.1.50:8080/ask"
	if err := WriteArtifactDir(filepath.Join(t.TempDir(), "bad"), badArt); err == nil {
		t.Fatalf("expected WriteArtifactDir to reject leaked private URL in report.md")
	}
}
