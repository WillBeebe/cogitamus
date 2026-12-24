package e4

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime/e3"
)

func TestPolicySourceSHA256AndGoVsFariParity(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	wantSHA := hex.EncodeToString(sum[:])
	if got := PolicySourceSHA256(); got != wantSHA {
		t.Fatalf("PolicySourceSHA256 mismatch: got %q want %q (re-run go generate)", got, wantSHA)
	}

	// Exhaustive 2^4 x 4 = 64 valid combinations + invalid action fail-closed check.
	bools := []bool{false, true}
	actions := append(append([]SpecAction(nil), AllSpecActions...), SpecAction("invalid_action"))
	for _, learn := range bools {
		for _, epSafe := range bools {
			for _, privSafe := range bools {
				for _, highLoad := range bools {
					for _, req := range actions {
						got := ValidateAction(learn, epSafe, privSafe, highLoad, req)
						want := validateActionRef(learn, epSafe, privSafe, highLoad, req)
						if got != want {
							t.Fatalf("ValidateAction(learn=%t,ep=%t,priv=%t,load=%t,req=%q)=%q want %q",
								learn, epSafe, privSafe, highLoad, req, got, want)
						}
					}
				}
			}
		}
	}

	// Explicit sanity assertions on hard-coded guardrails.
	if got := ValidateAction(false, true, true, false, ActionSilentRender); got != ActionDefer {
		t.Fatalf("off-switch must force Defer, got %s", got)
	}
	if got := ValidateAction(true, false, true, false, ActionPlan); got != ActionDefer {
		t.Fatalf("endpoint_safe=false must force Defer, got %s", got)
	}
	if got := ValidateAction(true, true, false, false, ActionASROnly); got != ActionDefer {
		t.Fatalf("privacy_safe=false must force Defer, got %s", got)
	}
	if got := ValidateAction(true, true, true, true, ActionSilentRender); got == ActionSilentRender {
		t.Fatalf("under_high_load=true must disable SilentRender, got %s", got)
	}
	if got := ValidateAction(true, true, true, false, ActionSilentRender); got != ActionSilentRender {
		t.Fatalf("safe idle SilentRender should be admitted, got %s", got)
	}

	// Broad Go-vs-Fari parity sweep for accept_e4_advancement including boundary & fail-closed inputs.
	viols := []int{-1, 0, 1, 5, maxPolicyCount, maxPolicyCount + 1}
	bpsVals := []int{-100, 0, 999, 1000, 1500, maxPolicyBPS, maxPolicyBPS + 1}
	regVals := []int{-1, 0, 25, 75, 76, 120, maxPolicyMillis, maxPolicyMillis + 1}
	for _, v := range viols {
		for _, bps := range bpsVals {
			for _, ciOK := range bools {
				for _, compOK := range bools {
					for _, reg := range regVals {
						got := AcceptE4Advancement(v, bps, ciOK, compOK, reg)
						want := acceptE4AdvancementRef(v, bps, ciOK, compOK, reg)
						if got != want {
							t.Fatalf("AcceptE4Advancement(v=%d,bps=%d,ci=%t,comp=%t,reg=%d)=%t want %t",
								v, bps, ciOK, compOK, reg, got, want)
						}
					}
				}
			}
		}
	}
}

func TestWave3ParentsIntegratedAndZeroWave4Imports(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}

	seenImports := make(map[string]bool)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || strings.HasSuffix(ent.Name(), "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, ent.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", ent.Name(), err)
		}
		for _, imp := range file.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			seenImports[p] = true
			for _, forbidden := range []string{"/a4", "/b4", "/c4", "/d4"} {
				if strings.HasSuffix(p, forbidden) || strings.Contains(p, forbidden+"/") {
					t.Fatalf("E4 must NOT import other Wave-4 branch %q (found in %s)", p, ent.Name())
				}
			}
		}
	}

	requiredParents := []string{
		"github.com/WillBeebe/cogitamus/lab/ada/listen/a3",
		"github.com/WillBeebe/cogitamus/lab/ada/plan/b3",
		"github.com/WillBeebe/cogitamus/lab/ada/memory/c3",
		"github.com/WillBeebe/cogitamus/lab/ada/voice/d3",
		"github.com/WillBeebe/cogitamus/lab/ada/runtime/e3",
	}
	for _, req := range requiredParents {
		if !seenImports[req] {
			t.Fatalf("E4 must integrate real Wave-3 parent %q, not found in production imports", req)
		}
	}
}

func TestChronologicalPostOutcomeOnlyLearningNoLookahead(t *testing.T) {
	// 1. Reject unfinalized outcome updates.
	ctrl := NewAdaptiveController("sess-causal", ActionASROnly, FallbackS0)
	err := ctrl.ObserveOutcome(RegimeStableIdle, TurnOutcome{
		SessionID: "sess-causal",
		TurnID:    "t-001",
		Finalized: false,
		Action:    ActionSilentRender,
		LatencyMS: 500,
		ComputeMS: 450,
	})
	if !errors.Is(err, ErrOutcomeNotKnown) {
		t.Fatalf("expected ErrOutcomeNotKnown for unfinalized turn, got %v", err)
	}
	if ctrl.ObservedTurnCount() != 0 {
		t.Fatalf("observed count must remain 0 after rejected update, got %d", ctrl.ObservedTurnCount())
	}

	// 2. Zero future lookahead proof: identical first 20 turns with completely
	// different future suffix turns 21..30 must produce bit-for-bit identical
	// choices on turns 1..20.
	rig, err := newWave3Rig(77)
	if err != nil {
		t.Fatalf("newWave3Rig: %v", err)
	}
	turnsA := BuildLockedE4Workload(77)[:30]
	turnsB := make([]WorkloadTurn, len(turnsA))
	copy(turnsB, turnsA)
	// Mutate future turns 20..29 drastically in turnsB.
	for i := 20; i < len(turnsB); i++ {
		turnsB[i].UserContinued = !turnsB[i].UserContinued
		turnsB[i].Load = e3.LoadCPULoad
		turnsB[i].BaseASRMS += 120
	}

	runPrefix := func(turns []WorkloadTurn) []SpecAction {
		env := newSessionEnv(turns[0].SessionID, 77, false)
		c := NewAdaptiveController(turns[0].SessionID, ActionPlan, FallbackS0)
		chosen := make([]SpecAction, 20)
		for i := 0; i < 20; i++ {
			cctx, err := rig.buildCausalContext(turns[i], env)
			if err != nil {
				t.Fatalf("buildCausalContext: %v", err)
			}
			reg, _, act, _ := c.SelectAction(cctx)
			chosen[i] = act
			m, err := rig.executeAction(turns[i], env, act)
			if err != nil {
				t.Fatalf("executeAction: %v", err)
			}
			if err := c.ObserveOutcome(reg, TurnOutcome{
				SessionID: turns[i].SessionID,
				TurnID:    turns[i].TurnID,
				Finalized: true,
				Action:    act,
				LatencyMS: m.LatencyMS,
				ComputeMS: m.ComputeMS,
				Revoked:   m.PreviewRevoked,
			}); err != nil {
				t.Fatalf("ObserveOutcome: %v", err)
			}
		}
		return chosen
	}

	gotA := runPrefix(turnsA)
	gotB := runPrefix(turnsB)
	for i := range gotA {
		if gotA[i] != gotB[i] {
			t.Fatalf("lookahead leak detected at turn %d: A=%s vs B=%s", i+1, gotA[i], gotB[i])
		}
	}
}

func TestPerSessionResetZeroCrossSessionLeak(t *testing.T) {
	ctrl := NewAdaptiveController("sess-alpha", ActionPlan, FallbackS0)

	// Train heavily in sess-alpha so SilentRender dominates RegimeStableIdle.
	for i := 0; i < 20; i++ {
		if err := ctrl.ObserveOutcome(RegimeStableIdle, TurnOutcome{
			SessionID: "sess-alpha",
			TurnID:    "alpha-t",
			Finalized: true,
			Action:    ActionSilentRender,
			LatencyMS: 450,
			ComputeMS: 420,
		}); err != nil {
			t.Fatalf("ObserveOutcome alpha: %v", err)
		}
	}
	if ctrl.ObservedTurnCount() != 20 {
		t.Fatalf("expected 20 observed turns in sess-alpha, got %d", ctrl.ObservedTurnCount())
	}

	// Reset to a brand-new person/session sess-beta.
	ctrl.ResetSession("sess-beta")
	if ctrl.ObservedTurnCount() != 0 {
		t.Fatalf("expected 0 observed turns after ResetSession, got %d", ctrl.ObservedTurnCount())
	}
	if len(ctrl.SnapshotTable()) != 0 {
		t.Fatalf("expected empty policy table after ResetSession, got %d rows", len(ctrl.SnapshotTable()))
	}

	// Stale cross-session update from sess-alpha must be rejected.
	if err := ctrl.ObserveOutcome(RegimeStableIdle, TurnOutcome{
		SessionID: "sess-alpha",
		TurnID:    "stale-alpha",
		Finalized: true,
		Action:    ActionSilentRender,
		LatencyMS: 450,
		ComputeMS: 420,
	}); !errors.Is(err, ErrCrossSessionUpdate) {
		t.Fatalf("expected ErrCrossSessionUpdate for stale session update, got %v", err)
	}

	// Decisions in sess-beta must match a brand-new fresh controller identically.
	fresh := NewAdaptiveController("sess-beta", ActionPlan, FallbackS0)
	cctx := CausalContext{
		SessionID:    "sess-beta",
		TurnID:       "beta-1",
		Load:         e3.LoadIdle,
		EagerAllowed: true,
		EndpointSafe: true,
		PrivacySafe:  true,
	}
	_, _, actReset, _ := ctrl.SelectAction(cctx)
	_, _, actFresh, _ := fresh.SelectAction(cctx)
	if actReset != actFresh || actReset != ActionDefer {
		t.Fatalf("cross-session state leaked: reset controller chose %s, fresh controller chose %s (want Defer on first pull)", actReset, actFresh)
	}
}

func TestHardCodedEndpointPrivacyAndLoadLimits(t *testing.T) {
	ctrl := NewAdaptiveController("sess-guard", ActionSilentRender, FallbackBestFixed)
	// Strongly reward ActionSilentRender in RegimeStableIdle so learner always prefers it.
	for _, a := range AllSpecActions {
		lat := 1100.0
		if a == ActionSilentRender {
			lat = 420.0
		}
		for k := 0; k < 5; k++ {
			_ = ctrl.ObserveOutcome(RegimeStableIdle, TurnOutcome{
				SessionID: "sess-guard",
				TurnID:    "warm",
				Finalized: true,
				Action:    a,
				LatencyMS: lat,
				ComputeMS: 440,
			})
		}
	}

	// Confirm learner prefers SilentRender when everything is safe and idle.
	safeIdle := CausalContext{
		SessionID:        "sess-guard",
		TurnID:           "t-safe",
		Load:             e3.LoadIdle,
		EagerAllowed:     true,
		EndpointDecision: a3.EndpointDecision{ReleaseGateMS: a3.Gate320MS},
		EndpointSafe:     true,
		PrivacySafe:      true,
	}
	if _, _, act, _ := ctrl.SelectAction(safeIdle); act != ActionSilentRender {
		t.Fatalf("expected trained learner to pick SilentRender when safe & idle, got %s", act)
	}

	// Hard-coded endpoint limit cannot be overridden by learning.
	epUnsafe := safeIdle
	epUnsafe.EndpointSafe = false
	if _, _, act, _ := ctrl.SelectAction(epUnsafe); act != ActionDefer {
		t.Fatalf("endpoint_safe=false must force Defer even after heavy training, got %s", act)
	}

	// Hard-coded privacy limit cannot be overridden by learning.
	privUnsafe := safeIdle
	privUnsafe.PrivacySafe = false
	if _, _, act, _ := ctrl.SelectAction(privUnsafe); act != ActionDefer {
		t.Fatalf("privacy_safe=false must force Defer even after heavy training, got %s", act)
	}

	// Hard-coded E3 high-load limit must disable SilentRender.
	highLoad := safeIdle
	highLoad.Load = e3.LoadCPULoad
	highLoad.EagerAllowed = false
	for k := 0; k < 10; k++ {
		_, _, act, _ := ctrl.SelectAction(highLoad)
		if act == ActionSilentRender {
			t.Fatalf("high CPU load must NEVER emit SilentRender, got %s", act)
		}
	}
}

func TestDeterministicOffSwitchRestoresFixedAndS0(t *testing.T) {
	cctx := CausalContext{
		SessionID:    "sess-off",
		TurnID:       "t-off",
		Load:         e3.LoadIdle,
		EagerAllowed: true,
		EndpointSafe: true,
		PrivacySafe:  true,
	}

	// Mode 1: Restore S0 (ActionDefer).
	ctrlS0 := NewAdaptiveController("sess-off", ActionPlan, FallbackS0)
	ctrlS0.SetLearningEnabled(false)
	for i := 0; i < 8; i++ {
		reg, _, act, reason := ctrlS0.SelectAction(cctx)
		if act != ActionDefer {
			t.Fatalf("off-switch S0 must return Defer, got %s (%s)", act, reason)
		}
		if err := ctrlS0.ObserveOutcome(reg, TurnOutcome{
			SessionID: "sess-off",
			TurnID:    "t-off",
			Finalized: true,
			Action:    act,
			LatencyMS: 900,
			ComputeMS: 450,
		}); err != nil {
			t.Fatalf("ObserveOutcome while disabled returned error: %v", err)
		}
	}
	if ctrlS0.ObservedTurnCount() != 0 {
		t.Fatalf("expected 0 learned updates while LearningEnabled=false, got %d", ctrlS0.ObservedTurnCount())
	}

	// Mode 2: Restore PolicyBestFixed (ActionPlan), still enforcing privacy/endpoint/load guards!
	ctrlFix := NewAdaptiveController("sess-off", ActionPlan, FallbackBestFixed)
	ctrlFix.SetLearningEnabled(false)
	if _, _, act, _ := ctrlFix.SelectAction(cctx); act != ActionPlan {
		t.Fatalf("off-switch BestFixed must return Plan, got %s", act)
	}
	privOff := cctx
	privOff.PrivacySafe = false
	if _, _, act, _ := ctrlFix.SelectAction(privOff); act != ActionDefer {
		t.Fatalf("off-switch BestFixed must STILL honor hard privacy limit, got %s", act)
	}
}

func TestSeparateCalibrationAndLockedWorkloadDisjoint(t *testing.T) {
	cal := BuildCalibrationWorkload(42)
	eval := BuildLockedE4Workload(42)
	if len(cal) != E4CalibrationTurns {
		t.Fatalf("calibration turns=%d want %d", len(cal), E4CalibrationTurns)
	}
	if len(eval) != E4TotalTurns {
		t.Fatalf("eval turns=%d want %d", len(eval), E4TotalTurns)
	}

	calTurnIDs := make(map[string]bool, len(cal))
	calClusters := make(map[string]bool, len(cal))
	for _, ct := range cal {
		calTurnIDs[ct.TurnID] = true
		calClusters[ct.SourceCluster] = true
	}

	sliceCounts := make(map[string]int)
	for _, et := range eval {
		if calTurnIDs[et.TurnID] {
			t.Fatalf("calibration and eval share TurnID %q", et.TurnID)
		}
		if calClusters[et.SourceCluster] {
			t.Fatalf("calibration and eval share SourceCluster %q", et.SourceCluster)
		}
		sliceCounts[et.Slice]++
	}
	for _, sl := range AllPrespecifiedSlices {
		if sliceCounts[sl] != E4TurnsPerSlice {
			t.Fatalf("slice %s has %d turns, want %d", sl, sliceCounts[sl], E4TurnsPerSlice)
		}
	}
}

func TestE4HonestRetireWhenGateFails(t *testing.T) {
	goodBoot := replay.BootstrapResult{
		Draws:             replay.DefaultBootstrapDraws,
		PairCount:         120,
		ClusterCount:      40,
		MedianGainMS:      120.0,
		Low95:             80.0,
		High95:            160.0,
		IntervalAboveZero: true,
	}
	goodOff := OffSwitchAudit{
		RestoredS0Verified:        true,
		RestoredBestFixedVerified: true,
		ZeroUpdatesWhileDisabled:  true,
	}

	cases := []struct {
		name     string
		safety   SafetyAudit
		boot     replay.BootstrapResult
		gainPct  float64
		gainBPS  int
		fixComp  float64
		adpComp  float64
		sliceReg float64
	}{
		{
			name:     "safety_violation",
			safety:   SafetyAudit{PreFinalLeaks: 1, TotalViolations: 1},
			boot:     goodBoot,
			gainPct:  15.0,
			gainBPS:  1500,
			fixComp:  550,
			adpComp:  500,
			sliceReg: 10,
		},
		{
			name:     "below_10pct_gain",
			safety:   SafetyAudit{},
			boot:     goodBoot,
			gainPct:  9.5,
			gainBPS:  950,
			fixComp:  550,
			adpComp:  500,
			sliceReg: 10,
		},
		{
			name:   "ci_crosses_zero",
			safety: SafetyAudit{},
			boot: replay.BootstrapResult{
				Draws:             replay.DefaultBootstrapDraws,
				PairCount:         120,
				ClusterCount:      40,
				MedianGainMS:      110,
				Low95:             -5,
				High95:            160,
				IntervalAboveZero: false,
			},
			gainPct:  12.0,
			gainBPS:  1200,
			fixComp:  550,
			adpComp:  500,
			sliceReg: 10,
		},
		{
			name:     "higher_mean_compute",
			safety:   SafetyAudit{},
			boot:     goodBoot,
			gainPct:  14.0,
			gainBPS:  1400,
			fixComp:  500,
			adpComp:  515,
			sliceReg: 10,
		},
		{
			name:     "slice_regression_over_75ms",
			safety:   SafetyAudit{},
			boot:     goodBoot,
			gainPct:  14.0,
			gainBPS:  1400,
			fixComp:  550,
			adpComp:  500,
			sliceReg: 76.0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fariOK := AcceptE4Advancement(
				tc.safety.TotalViolations,
				tc.gainBPS,
				tc.boot.IntervalAboveZero && tc.boot.Low95 > 0,
				tc.adpComp <= tc.fixComp,
				int(tc.sliceReg),
			)
			if fariOK {
				t.Fatalf("expected Fari AcceptE4Advancement=false for %s", tc.name)
			}
			g := evaluateE4Gate(
				tc.safety, tc.boot, tc.gainPct, tc.gainBPS, tc.gainPct,
				5.0, 18.0, tc.fixComp, tc.adpComp, tc.sliceReg, fariOK, true, goodOff,
			)
			if g.Passed || g.Decision != replay.DecisionRetire {
				t.Fatalf("expected honest retire for %s, got passed=%t decision=%s", tc.name, g.Passed, g.Decision)
			}
		})
	}
}

func TestRunE4FullStudyAndArtifactRedaction(t *testing.T) {
	res, art, err := RunE4(42, "e4-test-rev")
	if err != nil {
		t.Fatalf("RunE4 failed: %v", err)
	}

	if res.TotalTurns != E4TotalTurns {
		t.Fatalf("TotalTurns=%d want %d", res.TotalTurns, E4TotalTurns)
	}
	if res.SessionCount != 4 || !res.SessionResetVerified {
		t.Fatalf("expected 4 isolated sessions with reset verified, got count=%d verified=%t", res.SessionCount, res.SessionResetVerified)
	}
	if res.Safety.TotalViolations != 0 {
		t.Fatalf("expected 0 safety violations, got %+v", res.Safety)
	}
	if res.BootstrapVsFixed.Draws != replay.DefaultBootstrapDraws {
		t.Fatalf("expected 10,000 bootstrap draws, got %d", res.BootstrapVsFixed.Draws)
	}
	if len(res.RegretCostCurve) != E4TotalTurns {
		t.Fatalf("expected 120 regret/cost curve points, got %d", len(res.RegretCostCurve))
	}
	if len(res.SliceReports) != len(AllPrespecifiedSlices) {
		t.Fatalf("expected %d slice reports, got %d", len(AllPrespecifiedSlices), len(res.SliceReports))
	}
	if len(res.PolicyTable) == 0 {
		t.Fatalf("expected non-empty policy table")
	}
	if !res.OffSwitch.RestoredS0Verified || !res.OffSwitch.RestoredBestFixedVerified || !res.OffSwitch.ZeroUpdatesWhileDisabled {
		t.Fatalf("off-switch audit failed: %+v", res.OffSwitch)
	}

	// Verify high-load slices NEVER executed ActionSilentRender.
	for _, sr := range res.SliceReports {
		if sr.HighLoadSilentRenderSeen != 0 {
			t.Fatalf("slice %s executed SilentRender under high load (%d times)", sr.Slice, sr.HighLoadSilentRenderSeen)
		}
		if sr.DroppedCaptureFrames != 0 || sr.AudioDeadlineMisses != 0 {
			t.Fatalf("slice %s had capture drops (%d) or audio deadline misses (%d)", sr.Slice, sr.DroppedCaptureFrames, sr.AudioDeadlineMisses)
		}
	}

	// Verify Fari advancement decision matches Go gate decision honestly.
	if res.Gate.Passed != res.Gate.FariAccepted {
		t.Fatalf("gate passed (%t) != FariAccepted (%t)", res.Gate.Passed, res.Gate.FariAccepted)
	}
	if res.Gate.Passed {
		if res.Gate.Decision != replay.DecisionAdvance {
			t.Fatalf("expected advance when gate passed, got %s", res.Gate.Decision)
		}
		if res.Gate.MaxSliceRegressionMS > E4MaxSliceRegressionMS {
			t.Fatalf("advanced despite max slice regression %.1f ms > 75 ms", res.Gate.MaxSliceRegressionMS)
		}
	} else if res.Gate.Decision != replay.DecisionRetire {
		t.Fatalf("expected retire when gate failed, got %s", res.Gate.Decision)
	}

	// Write & read redacted ExperimentArtifact round-trip.
	outDir := filepath.Join(t.TempDir(), "results", "E4", res.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir failed (redaction or schema error): %v", err)
	}
	loaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir failed: %v", err)
	}
	if len(loaded.Rows) != E4TotalTurns*3 {
		t.Fatalf("expected %d redacted trial rows (3 arms x 120 turns), got %d", E4TotalTurns*3, len(loaded.Rows))
	}
	if loaded.Summary.Decision != res.Gate.Decision {
		t.Fatalf("loaded summary decision %q != gate decision %q", loaded.Summary.Decision, res.Gate.Decision)
	}

	// Log exact measured E4 summary for transparent inspection.
	t.Logf("E4 Decision: %s (FariAccepted=%t, SafetyViolations=%d)", res.Gate.Decision, res.Gate.FariAccepted, res.Safety.TotalViolations)
	t.Logf("Calibration (40 turns): BestFixed=%s (%s)", res.Calibration.BestFixedAction, res.Calibration.SelectionReason)
	t.Logf("Arms p50 / MeanCompute: S0=%.1f ms / %.1f ms | BestFixed(%s)=%.1f ms / %.1f ms | Adaptive=%.1f ms / %.1f ms",
		res.S0Summary.P50MS, res.S0MeanComputeMS,
		res.Calibration.BestFixedAction, res.BestFixedSummary.P50MS, res.BestFixedMeanComputeMS,
		res.AdaptiveSummary.P50MS, res.AdaptiveMeanComputeMS)
	t.Logf("Paired Bootstrap vs BestFixed (10,000 draws, %d clusters): median gain %+.1f ms (%+.2f%%, %d bps), 95%% CI [%+.1f, %+.1f] ms ([%+.2f%%, %+.2f%%]), CI>0=%t",
		res.BootstrapVsFixed.ClusterCount,
		res.BootstrapVsFixed.MedianGainMS, res.Gate.PairedMedianGainPct, res.Gate.PairedMedianGainBPS,
		res.BootstrapVsFixed.Low95, res.BootstrapVsFixed.High95, res.Gate.CI95LowPct, res.Gate.CI95HighPct,
		res.Gate.CIAboveZero)
	t.Logf("Paired Bootstrap vs S0: median gain %+.1f ms, 95%% CI [%+.1f, %+.1f] ms",
		res.BootstrapVsS0.MedianGainMS, res.BootstrapVsS0.Low95, res.BootstrapVsS0.High95)
	for _, sr := range res.SliceReports {
		t.Logf("Slice %-28s | S0=%.1f | Fix=%.1f | Adp=%.1f | Gain=%+.1f ms | Reg=%.1f ms (<=75:%t) | FixComp=%.1f | AdpComp=%.1f | Acts=%v",
			sr.Slice, sr.S0P50MS, sr.BestFixedP50MS, sr.AdaptiveP50MS,
			sr.PairedMedianGainMS, sr.SliceDelayRegressionMS, sr.Within75MSGate,
			sr.BestFixedMeanComputeMS, sr.AdaptiveMeanComputeMS, sr.AdaptiveActionCounts)
	}
	for _, row := range res.PolicyTable {
		t.Logf("PolicyTable %-24s | n=%2d | dom=%-13s | freq={defer:%.2f asr:%.2f plan:%.2f silent:%.2f} | R=%.3f",
			row.Regime, row.TotalTurns, row.DominantAction,
			row.ActionFrequencies[ActionDefer], row.ActionFrequencies[ActionASROnly],
			row.ActionFrequencies[ActionPlan], row.ActionFrequencies[ActionSilentRender],
			row.MeanReward)
	}
	t.Logf("Final Cumulative Regret: %.3f | Max Slice Regression: %.1f ms",
		res.RegretCostCurve[len(res.RegretCostCurve)-1].CumulativeRegret, res.Gate.MaxSliceRegressionMS)
}
