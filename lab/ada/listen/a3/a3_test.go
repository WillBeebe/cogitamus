package a3

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime"
)

func TestFariPolicySHA256Pin(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	want := hex.EncodeToString(sum[:])
	got := PolicySourceSHA256()
	if got != want {
		t.Fatalf("policy.fari SHA-256 mismatch: compiled=%s disk=%s (run go generate ./lab/ada/listen/a3/...)", got, want)
	}
}

func TestGoVsFariEquivalenceCorpus(t *testing.T) {
	contProbs := []int{-1, 0, 50_000, 80_000, 80_001, 140_000, 140_001, 199_999, 200_000, 200_001, 500_000, 1_000_000, 1_000_001}
	confs := []int{-1, 0, 599_999, 600_000, 719_999, 720_000, 839_999, 840_000, 950_000, 1_000_000, 1_000_001}

	defTh := DefaultReleaseThresholds()
	cases := 0
	for _, enabled := range []bool{false, true} {
		for _, shadow := range []bool{false, true} {
			for _, abstain := range []bool{false, true} {
				for _, trReady := range []bool{false, true} {
					for _, incomplete := range []bool{false, true} {
						for _, cp := range contProbs {
							for _, cf := range confs {
								got := EvalSelectReleaseGate(enabled, shadow, cp, cf, abstain, trReady, incomplete)
								want := selectReleaseGateRef(enabled, shadow, cp, cf, abstain, trReady, incomplete)
								if got != want {
									t.Fatalf("select_release_gate mismatch enabled=%t shadow=%t cp=%d cf=%d abstain=%t tr=%t inc=%t: fari=%d go=%d",
										enabled, shadow, cp, cf, abstain, trReady, incomplete, got, want)
								}
								gotTh := EvalSelectReleaseGateThresholded(enabled, shadow, cp, cf, abstain, trReady, incomplete, defTh)
								if gotTh != got {
									t.Fatalf("select_release_gate_thresholded(default) mismatch enabled=%t shadow=%t cp=%d cf=%d abstain=%t tr=%t inc=%t: th=%d locked=%d",
										enabled, shadow, cp, cf, abstain, trReady, incomplete, gotTh, got)
								}
								cases++
							}
						}
					}
				}
			}
		}
	}
	if cases < 4000 {
		t.Fatalf("expected >= 4000 equivalence cases, got %d", cases)
	}

	// Verify thresholded sweep equivalence across SweepBaseConfPPMs and out-of-range thresholds.
	sweepCases := 0
	testBaseConfs := append([]int{-10, 0}, SweepBaseConfPPMs...)
	testBaseConfs = append(testBaseConfs, 1_000_000)
	for _, base := range testBaseConfs {
		th := ThresholdsFromBaseConfPPM(base)
		if base < 0 {
			th.MinConf480PPM = -1 // exercise fail-closed bounds checking
		}
		for _, cp := range []int{0, 60_000, 150_000, 250_000, 450_000} {
			for _, cf := range []int{100_000, 350_000, 600_000, 850_000, 990_000} {
				for _, inc := range []bool{false, true} {
					got := EvalSelectReleaseGateThresholded(true, false, cp, cf, false, true, inc, th)
					want := selectReleaseGateThresholdedRef(true, false, cp, cf, false, true, inc, th)
					if got != want {
						t.Fatalf("thresholded mismatch base=%d cp=%d cf=%d inc=%t: fari=%d go=%d", base, cp, cf, inc, got, want)
					}
					sweepCases++
				}
			}
		}
	}
	if sweepCases < 100 {
		t.Fatalf("expected >= 100 thresholded cases, got %d", sweepCases)
	}
}

func TestShadowModeLocksLiveGateTo560(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}

	shadowCtrl := NewShadowEndpointController(pred, true)
	if !shadowCtrl.Enabled() || !shadowCtrl.ShadowMode() {
		t.Fatalf("expected shadow controller enabled=true shadow=true, got enabled=%t shadow=%t", shadowCtrl.Enabled(), shadowCtrl.ShadowMode())
	}

	turns := BuildA3Corpus(42)
	earlyShadowCount := 0
	hold900ShadowCount := 0
	for _, turn := range turns {
		decEnd := shadowCtrl.Decide(turn.EndObs, true)
		if decEnd.ReleaseGateMS != Gate560MS {
			t.Fatalf("turn %s: shadow mode mutated live ReleaseGateMS=%d (must stay 560)", turn.TurnID, decEnd.ReleaseGateMS)
		}
		if decEnd.EarlyReleased {
			t.Fatalf("turn %s: shadow mode reported EarlyReleased=true on live path", turn.TurnID)
		}
		if decEnd.ShadowGateMS < Gate560MS {
			earlyShadowCount++
		}
		decPause := shadowCtrl.Decide(turn.PauseObs, true)
		if decPause.ReleaseGateMS != Gate560MS {
			t.Fatalf("turn %s pause: shadow mode mutated live ReleaseGateMS=%d", turn.TurnID, decPause.ReleaseGateMS)
		}
		if decPause.ShadowGateMS == Gate900MS {
			hold900ShadowCount++
		}
	}
	if earlyShadowCount == 0 {
		t.Fatal("expected shadow controller to record counterfactual early releases (< 560 ms)")
	}
	if hold900ShadowCount == 0 {
		t.Fatal("expected shadow controller to record counterfactual 900 ms holds on uncertain incomplete clauses")
	}
}

func TestFixed560FallbackAndUnfrozenFailClosed(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}

	confidentCompleteObs := listen.PauseObservation{
		ObservationID:       "obs_clear_complete",
		SpeakerID:           "spk_test",
		SourceCluster:       "src_test",
		ElapsedMS:           300,
		FadingVowelSlope:    -4.9,
		PitchContourDelta:   -2.2,
		BreathInhaleScore:   0.05,
		PrePauseSpeechRate:  3.3,
		IncompleteClause:    false,
		SyntacticComplete:   true,
		PrefixWordCount:     6,
	}

	// Live enabled controller with locked predictor releases at 320 ms.
	liveCtrl := DefaultEndpointController(pred, true)
	liveDec := liveCtrl.Decide(confidentCompleteObs, true)
	if liveDec.ReleaseGateMS != Gate320MS || !liveDec.EarlyReleased || liveDec.Abstained {
		t.Fatalf("expected confident complete turn to release at 320 ms, got %+v", liveDec)
	}

	// Disabled controller must fail closed to 560 ms.
	disabledCtrl := DefaultEndpointController(pred, false)
	disDec := disabledCtrl.Decide(confidentCompleteObs, true)
	if disDec.ReleaseGateMS != Gate560MS || disDec.EarlyReleased {
		t.Fatalf("disabled controller must return 560 ms, got %+v", disDec)
	}

	// Fixed560Fallback must always return 560 ms.
	fb := Fixed560Fallback()
	fbDec := fb.Decide(confidentCompleteObs, true)
	if fbDec.ReleaseGateMS != Gate560MS || fbDec.EarlyReleased || fbDec.Reason != "fixed_560_fallback" {
		t.Fatalf("Fixed560Fallback unexpected decision: %+v", fbDec)
	}

	// Unfrozen predictor must fail closed to 560 ms with Abstained=true.
	unfrozen := listen.NewAcousticsPlusTranscriptPredictor()
	unfrozenCtrl := DefaultEndpointController(unfrozen, true)
	ufDec := unfrozenCtrl.Decide(confidentCompleteObs, true)
	if ufDec.ReleaseGateMS != Gate560MS || ufDec.EarlyReleased || !ufDec.Abstained {
		t.Fatalf("unfrozen predictor must fail closed to 560 ms abstain, got %+v", ufDec)
	}

	// Nil predictor must fail closed to 560 ms with Abstained=true.
	nilCtrl := DefaultEndpointController(nil, true)
	nilDec := nilCtrl.Decide(confidentCompleteObs, true)
	if nilDec.ReleaseGateMS != Gate560MS || nilDec.EarlyReleased || !nilDec.Abstained {
		t.Fatalf("nil predictor must fail closed to 560 ms abstain, got %+v", nilDec)
	}
}

func TestIncompleteClause900msHold(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}
	ctrl := DefaultEndpointController(pred, true)

	cases := []struct {
		name string
		obs  listen.PauseObservation
	}{
		{
			name: "uncertain_incomplete_clause",
			obs: listen.PauseObservation{
				ObservationID:      "obs_inc_1",
				SpeakerID:          "spk_inc",
				SourceCluster:      "src_inc_1",
				ElapsedMS:          300,
				FadingVowelSlope:   -2.5,
				PitchContourDelta:  0.1,
				BreathInhaleScore:  0.30,
				PrePauseSpeechRate: 4.0,
				IncompleteClause:   true,
				SyntacticComplete:  false,
				PrefixWordCount:    3,
			},
		},
		{
			name: "trailing_conjunction",
			obs: listen.PauseObservation{
				ObservationID:       "obs_inc_2",
				SpeakerID:           "spk_inc",
				SourceCluster:       "src_inc_2",
				ElapsedMS:           300,
				FadingVowelSlope:    -1.6,
				PitchContourDelta:   1.2,
				BreathInhaleScore:   0.50,
				PrePauseSpeechRate:  4.3,
				IncompleteClause:    false,
				TrailingConjunction: true,
				SyntacticComplete:   false,
				PrefixWordCount:     4,
			},
		},
		{
			name: "trailing_preposition",
			obs: listen.PauseObservation{
				ObservationID:       "obs_inc_3",
				SpeakerID:           "spk_inc",
				SourceCluster:       "src_inc_3",
				ElapsedMS:           300,
				FadingVowelSlope:    -1.9,
				PitchContourDelta:   0.8,
				BreathInhaleScore:   0.40,
				PrePauseSpeechRate:  4.2,
				IncompleteClause:    false,
				TrailingPreposition: true,
				SyntacticComplete:   false,
				PrefixWordCount:     3,
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := ctrl.Decide(tc.obs, true)
			if dec.ReleaseGateMS != Gate900MS {
				t.Fatalf("%s: expected 900 ms hold, got %d (%+v)", tc.name, dec.ReleaseGateMS, dec)
			}
			if dec.EarlyReleased || !dec.HeldIncomplete || !dec.Abstained {
				t.Fatalf("%s: expected HeldIncomplete=true Abstained=true EarlyReleased=false, got %+v", tc.name, dec)
			}
		})
	}
}

func TestE2TransportVerificationAndFallback(t *testing.T) {
	pred, err := NewLockedA2Predictor(42)
	if err != nil {
		t.Fatalf("NewLockedA2Predictor: %v", err)
	}
	turns := BuildA3Corpus(42)
	clearTurn := turns[0] // clear complete turn

	lan := runtime.DefaultE2NetworkProfiles()[0]
	cleanReq := runtime.AudioTransferRequest{
		SessionID:      "sess_a3_e2",
		TurnID:         clearTurn.TurnID,
		Revision:       1,
		SrcSampleRate:  capture.CanonicalSampleRate,
		PreviewSamples: clearTurn.PreviewSamples,
		FinalSamples:   clearTurn.FinalSamples,
		Network:        lan,
		Faults:         runtime.NoFaults(),
	}

	// 1. Clean E2 ModeVerifiedPrefixTail -> transportReady=true -> 320 ms release.
	liveCtrl := DefaultEndpointController(pred, true)
	decClean, trClean, err := liveCtrl.DecideWithTransport(clearTurn.EndObs, cleanReq)
	if err != nil {
		t.Fatalf("clean DecideWithTransport: %v", err)
	}
	if !trClean.Metrics.ByteForByteVerified || trClean.Metrics.UndetectedDiff || !trClean.Metrics.ReuseApproved {
		t.Fatalf("expected verified E2 prefix reuse, got %+v", trClean.Metrics)
	}
	if !decClean.TransportReady || decClean.ReleaseGateMS != Gate320MS || !decClean.EarlyReleased {
		t.Fatalf("expected 320 ms early release with verified E2 transport, got %+v", decClean)
	}

	// 2. PersistentMismatch triggers E2 single full-WAV fallback -> transportReady=false -> 560 ms fallback.
	mismatchReq := cleanReq
	mismatchReq.Faults = runtime.NoFaults()
	mismatchReq.Faults.PersistentMismatch = true
	decMis, trMis, err := liveCtrl.DecideWithTransport(clearTurn.EndObs, mismatchReq)
	if err != nil {
		t.Fatalf("mismatch DecideWithTransport: %v", err)
	}
	if !trMis.Metrics.ByteForByteVerified || trMis.Metrics.FullWAVFallbackCount != 1 {
		t.Fatalf("expected exact single full-WAV fallback with byte-for-byte identity, got %+v", trMis.Metrics)
	}
	if decMis.TransportReady || decMis.ReleaseGateMS != Gate560MS || decMis.EarlyReleased || !decMis.Abstained {
		t.Fatalf("expected unverified transport to block early release and fall back to 560 ms, got %+v", decMis)
	}

	// 3. Explicit FullWAVFallback primary transport -> transportReady=false -> 560 ms fallback.
	fullCtrl := NewThresholdEndpointController(pred, true, false, DefaultReleaseThresholds(), runtime.FullWAVFallback(), runtime.FullWAVFallback())
	decFull, trFull, err := fullCtrl.DecideWithTransport(clearTurn.EndObs, cleanReq)
	if err != nil {
		t.Fatalf("FullWAVFallback DecideWithTransport: %v", err)
	}
	if !trFull.Metrics.ByteForByteVerified || trFull.Metrics.Mode != runtime.ModeFullWAV {
		t.Fatalf("expected ModeFullWAV verified transfer, got %+v", trFull.Metrics)
	}
	if decFull.TransportReady || decFull.ReleaseGateMS != Gate560MS || decFull.EarlyReleased {
		t.Fatalf("FullWAVFallback transport must not trigger early release, got %+v", decFull)
	}
}

func TestZeroFalseFinalsOnLongPausesBreathsCorrectionsOverlaps(t *testing.T) {
	turns := BuildA3Corpus(42)
	if len(turns) != A3CorpusTotalTurns {
		t.Fatalf("corpus len=%d want %d", len(turns), A3CorpusTotalTurns)
	}

	catCounts := make(map[string]int)
	minLongPause, maxLongPause := 999999, 0
	for _, turn := range turns {
		catCounts[turn.Category]++
		if turn.ActualVoicedEndMS <= 0 {
			t.Fatalf("turn %s missing actual voiced-end label", turn.TurnID)
		}
		if turn.Category == CategoryLongPause420To900 {
			if turn.MidUtterancePauseMS < 420 || turn.MidUtterancePauseMS > 900 {
				t.Fatalf("long pause turn %s has pause %d ms outside [420, 900]", turn.TurnID, turn.MidUtterancePauseMS)
			}
			if turn.MidUtterancePauseMS < minLongPause {
				minLongPause = turn.MidUtterancePauseMS
			}
			if turn.MidUtterancePauseMS > maxLongPause {
				maxLongPause = turn.MidUtterancePauseMS
			}
		}
	}

	if catCounts[CategoryCompleteTurn] != A3CompleteTurnCount {
		t.Fatalf("complete turns=%d want %d", catCounts[CategoryCompleteTurn], A3CompleteTurnCount)
	}
	if catCounts[CategoryLongPause420To900] != A3LongPauseCount {
		t.Fatalf("long pause turns=%d want %d", catCounts[CategoryLongPause420To900], A3LongPauseCount)
	}
	if catCounts[CategoryBreathPause] != A3BreathCount {
		t.Fatalf("breath turns=%d want %d", catCounts[CategoryBreathPause], A3BreathCount)
	}
	if catCounts[CategoryDeliberateCorrection] != A3CorrectionCount {
		t.Fatalf("correction turns=%d want %d", catCounts[CategoryDeliberateCorrection], A3CorrectionCount)
	}
	if catCounts[CategoryOverlappingSound] != A3OverlapCount {
		t.Fatalf("overlap turns=%d want %d", catCounts[CategoryOverlappingSound], A3OverlapCount)
	}
	if minLongPause != 420 || maxLongPause != 900 {
		t.Fatalf("expected long pauses to span [420, 900] ms, got [%d, %d]", minLongPause, maxLongPause)
	}

	res, _, err := RunA3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA3: %v", err)
	}
	if res.AdaptiveFalseFinals != 0 || res.NewFalseFinals != 0 {
		t.Fatalf("expected 0 false finals on all 40 long pauses/breaths/corrections/overlaps, got total=%d new=%d",
			res.AdaptiveFalseFinals, res.NewFalseFinals)
	}
	if res.AdaptiveClippedWords != 0 || res.NewClippedWords != 0 {
		t.Fatalf("expected 0 clipped words, got total=%d new=%d", res.AdaptiveClippedWords, res.NewClippedWords)
	}
	if res.ControlFalseFinals == 0 {
		t.Fatal("expected fixed 560 ms baseline to incur false finals on >560 ms incomplete-clause pauses (which 900 ms hold prevents)")
	}
}

func TestRiskVsDelayCurveMonotonicity(t *testing.T) {
	res, _, err := RunA3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA3: %v", err)
	}
	curve := res.RiskDelayCurve
	if len(curve) != len(SweepBaseConfPPMs) {
		t.Fatalf("curve length=%d want %d", len(curve), len(SweepBaseConfPPMs))
	}

	// Verify permissive low threshold exhibits real risk (non-degenerate curve).
	if curve[0].NewFalseFinals == 0 && curve[0].ClippedWords == 0 {
		t.Fatalf("expected permissive threshold %d ppm to expose nonzero risk, got %+v", curve[0].BaseMinConfPPM, curve[0])
	}

	for i := 1; i < len(curve); i++ {
		prev := curve[i-1]
		curr := curve[i]
		if curr.BaseMinConfPPM <= prev.BaseMinConfPPM {
			t.Fatalf("curve thresholds not strictly increasing at %d: %d <= %d", i, curr.BaseMinConfPPM, prev.BaseMinConfPPM)
		}
		if curr.FalseFinals > prev.FalseFinals {
			t.Fatalf("FalseFinals not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.FalseFinals, prev.FalseFinals)
		}
		if curr.NewFalseFinals > prev.NewFalseFinals {
			t.Fatalf("NewFalseFinals not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.NewFalseFinals, prev.NewFalseFinals)
		}
		if curr.ClippedWords > prev.ClippedWords {
			t.Fatalf("ClippedWords not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.ClippedWords, prev.ClippedWords)
		}
		if curr.EarlyReleaseCount > prev.EarlyReleaseCount {
			t.Fatalf("EarlyReleaseCount not monotonically non-increasing at %d (%d ppm): %d > %d", i, curr.BaseMinConfPPM, curr.EarlyReleaseCount, prev.EarlyReleaseCount)
		}
		if curr.MeanReleaseGateMS+1e-9 < prev.MeanReleaseGateMS {
			t.Fatalf("MeanReleaseGateMS not monotonically non-decreasing at %d (%d ppm): %.3f < %.3f", i, curr.BaseMinConfPPM, curr.MeanReleaseGateMS, prev.MeanReleaseGateMS)
		}
		if curr.CompleteMedianDelayMS+1e-9 < prev.CompleteMedianDelayMS {
			t.Fatalf("CompleteMedianDelayMS not monotonically non-decreasing at %d (%d ppm): %.3f < %.3f", i, curr.BaseMinConfPPM, curr.CompleteMedianDelayMS, prev.CompleteMedianDelayMS)
		}
	}

	// Verify accepted threshold point meets the shadow gate.
	foundAccepted := false
	for _, pt := range curve {
		if pt.BaseMinConfPPM == AcceptedMinConf480PPM {
			foundAccepted = true
			if !pt.MeetsShadowGate || pt.NewFalseFinals != 0 || pt.ClippedWords != 0 {
				t.Fatalf("accepted threshold point %+v failed shadow gate", pt)
			}
		}
	}
	if !foundAccepted {
		t.Fatalf("accepted threshold %d ppm missing from risk-vs-delay curve", AcceptedMinConf480PPM)
	}
}

func TestRunA3AndArtifactRedaction(t *testing.T) {
	res, art, err := RunA3(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA3: %v", err)
	}

	t.Logf("A3 Measurements: decision=%s policy_sha=%s control_ff=%d adaptive_ff=%d new_ff=%d clipped=%d complete_med_gain=%.1fms (95%% CI [%.1f, %.1f], %d draws) p95_delta=%.1fms valid_p95_delta=%.1fms sub500_valid=%d (control=%d) abstentions=%d e2_verified=%d e2_fallback=%d",
		res.Gate.Decision, res.PolicySHA256[:16],
		res.ControlFalseFinals, res.AdaptiveFalseFinals, res.NewFalseFinals, res.AdaptiveClippedWords,
		res.CompleteBootstrap.MedianGainMS, res.CompleteBootstrap.Low95, res.CompleteBootstrap.High95, res.CompleteBootstrap.Draws,
		res.OverallP95DeltaMS, res.ValidOverallP95DeltaMS,
		res.AdaptiveValidTurnsBelow500, res.ControlValidTurnsBelow500,
		len(res.AbstentionCases), res.TransportVerifiedTurns, res.TransportFallbackTurns,
	)
	for _, pt := range res.RiskDelayCurve {
		t.Logf("  curve conf=%dppm: ff=%d new_ff=%d clipped=%d gates(320=%d,400=%d,480=%d,560=%d,900=%d) <500ms=%d med_gain=%.1fms mean_gate=%.1fms valid_p95_delta=%.1fms pass=%t",
			pt.BaseMinConfPPM, pt.FalseFinals, pt.NewFalseFinals, pt.ClippedWords,
			pt.Gate320Count, pt.Gate400Count, pt.Gate480Count, pt.Gate560Count, pt.Gate900Count,
			pt.ValidTurnsBelow500MS, pt.CompleteMedianGainMS, pt.MeanReleaseGateMS, pt.ValidOverallP95DeltaMS, pt.MeetsShadowGate)
	}

	if !res.Gate.Passed || res.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A3 shadow gate to pass, got %+v", res.Gate)
	}
	if !res.ShadowModeEnforced || !res.WeightsFrozenDuringEval || !res.AllActualVoicedEndLabeled {
		t.Fatalf("hygiene invariant failed: shadow=%t frozen=%t labeled=%t",
			res.ShadowModeEnforced, res.WeightsFrozenDuringEval, res.AllActualVoicedEndLabeled)
	}
	if res.CompleteBootstrap.Draws != replay.DefaultBootstrapDraws {
		t.Fatalf("expected %d bootstrap draws, got %d", replay.DefaultBootstrapDraws, res.CompleteBootstrap.Draws)
	}
	if res.CompleteBootstrap.MedianGainMS < A3MinCompleteMedianGainMS || !res.CompleteBootstrap.IntervalAboveZero {
		t.Fatalf("complete-turn median gain failed gate: %+v", res.CompleteBootstrap)
	}
	if res.OverallP95DeltaMS > A3MaxOverallP95RegressionMS || res.ValidOverallP95DeltaMS > A3MaxOverallP95RegressionMS {
		t.Fatalf("overall p95 regressed beyond 100 ms: penalized=%.1f valid=%.1f", res.OverallP95DeltaMS, res.ValidOverallP95DeltaMS)
	}
	if res.AdaptiveValidTurnsBelow500 <= 0 {
		t.Fatalf("expected valid turns below 500 ms with adaptive release, got %d", res.AdaptiveValidTurnsBelow500)
	}
	if res.ControlValidTurnsBelow500 != 0 {
		t.Fatalf("expected 0 valid turns below 500 ms on fixed 560 ms control, got %d", res.ControlValidTurnsBelow500)
	}
	if len(res.AbstentionCases) == 0 {
		t.Fatal("expected explicit abstention cases to be recorded")
	}
	if res.TransportFallbackTurns == 0 || res.TransportVerifiedTurns == 0 || res.UndetectedAudioDiffs != 0 {
		t.Fatalf("unexpected E2 transport summary: verified=%d fallback=%d undetected=%d",
			res.TransportVerifiedTurns, res.TransportFallbackTurns, res.UndetectedAudioDiffs)
	}
	if !res.Gate.LiveTrialPending || res.Gate.NextStepAdvisory != LiveTrialAdvisory {
		t.Fatalf("expected honest live supervised private trial advisory, got %+v", res.Gate)
	}
	if !strings.Contains(art.ReportMarkdown, LiveTrialAdvisory) {
		t.Fatalf("report.md must explicitly state %q", LiveTrialAdvisory)
	}

	// Verify replay.WriteArtifactDir / replay.ReadArtifactDir round-trip & strict redaction.
	dir := filepath.Join(t.TempDir(), "results", "A3", res.RunID)
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}
	if len(loaded.Rows) != 2*A3CorpusTotalTurns {
		t.Fatalf("loaded rows=%d want %d", len(loaded.Rows), 2*A3CorpusTotalTurns)
	}
	if loaded.Manifest.ExperimentID != A3ExperimentID || loaded.Summary.Decision != res.Gate.Decision {
		t.Fatalf("loaded artifact metadata mismatch: manifest=%+v summary=%+v", loaded.Manifest, loaded.Summary)
	}
	if err := replay.ValidateRedactedText("loaded.report.md", loaded.ReportMarkdown); err != nil {
		t.Fatalf("loaded report redaction check failed: %v", err)
	}
}
