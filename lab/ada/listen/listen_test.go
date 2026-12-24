package listen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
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
		t.Fatalf("policy.fari SHA-256 mismatch: compiled=%s disk=%s (run go generate ./lab/ada/listen/...)", got, want)
	}
}

func TestGoVsFariEquivalenceCorpus(t *testing.T) {
	// 1. Exhaustive A1 frame_state equivalence across all VoiceStates, SNR values,
	// thresholds, hang counts, and fail-closed invalid inputs.
	states := []VoiceState{VoiceStateSilence, VoiceStateOnset, VoiceStateActive, VoiceStateHold, VoiceState("invalid")}
	snrs := []int{-10, 0, 999, 1000, 1499, 1500, 2000, 2599, 2600, 5000, 1_000_000, 1_500_000}
	highs := []int{-1, 2000, 2600, 3200}
	lows := []int{-1, 1200, 1500, 1800}
	hangs := []int{-1, 0, 1, 2, 3, 4}
	maxHangs := []int{-1, 0, 2, 3}

	casesA1 := 0
	for _, prev := range states {
		for _, snr := range snrs {
			for _, hi := range highs {
				for _, lo := range lows {
					for _, h := range hangs {
						for _, mh := range maxHangs {
							got := EvalFrameState(prev, snr, hi, lo, h, mh)
							want := frameStateRef(prev, snr, hi, lo, h, mh)
							if got != want {
								t.Fatalf("frame_state mismatch for prev=%q snr=%d hi=%d lo=%d h=%d mh=%d: fari=%q go=%q",
									prev, snr, hi, lo, h, mh, got, want)
							}
							casesA1++
						}
					}
				}
			}
		}
	}
	if casesA1 < 1000 {
		t.Fatalf("expected broad A1 equivalence corpus, got %d cases", casesA1)
	}

	// 2. Exhaustive A2 decide_pause_action equivalence across enabled, probabilities,
	// confidence band, elapsed ms, and out-of-range fail-closed values.
	probs := []int{-1, 0, 200_000, 419_999, 420_000, 420_001, 500_000, 559_999, 560_000, 560_001, 900_000, 1_000_000, 1_000_001}
	confs := []int{-1, 0, 179_999, 180_000, 500_000, 1_000_000, 1_000_001}
	elapseds := []int{-1, 0, 199, 200, 300, 400, 560, 1_000_001}
	waitT := 560_000
	specT := 420_000
	minConf := 180_000
	minEl := 200

	casesA2 := 0
	for _, enabled := range []bool{false, true} {
		for _, prob := range probs {
			for _, conf := range confs {
				for _, el := range elapseds {
					got := EvalPauseAction(enabled, prob, waitT, specT, conf, minConf, el, minEl)
					want := decidePauseActionRef(enabled, prob, waitT, specT, conf, minConf, el, minEl)
					if got != want {
						t.Fatalf("decide_pause_action mismatch for enabled=%t prob=%d conf=%d el=%d: fari=%q go=%q",
							enabled, prob, conf, el, got, want)
					}
					casesA2++
				}
			}
		}
	}
	if casesA2 < 1000 {
		t.Fatalf("expected broad A2 equivalence corpus, got %d cases", casesA2)
	}
}

func TestA1FallbackAndOffSwitchParity(t *testing.T) {
	corpus := BuildA1Corpus()
	clip := corpus[10] // final fricative utterance
	pcm := SynthesizeA1Clip(clip, NoiseLevelMedium, 7)

	baseCfg := capture.Config{
		SampleRate:        capture.CanonicalSampleRate,
		Arm:               capture.ArmS0,
		Mode:              capture.CaptureModeWorklet,
		Consented:         true,
		SourceMic:         true,
		PrivateRoute:      true,
		BackendCompatible: true,
		VoiceThreshold:    capture.DefaultVoiceThreshold,
		EndpointGateMS:    capture.EndpointGateMS,
	}

	fb, err := FallbackDetector(baseCfg)
	if err != nil {
		t.Fatalf("FallbackDetector: %v", err)
	}
	disabledAdapt, err := NewAdaptiveTwoThresholdDetector(AdaptiveConfig{
		Base:    baseCfg,
		Enabled: false,
		Params:  DefaultAdaptiveParams(),
	})
	if err != nil {
		t.Fatalf("NewAdaptiveTwoThresholdDetector(disabled): %v", err)
	}
	if disabledAdapt.Enabled() {
		t.Fatal("expected disabled adaptive detector to report Enabled()==false")
	}

	frameSamples := (capture.FrameMS * capture.CanonicalSampleRate) / 1000
	var fbEvents, disEvents []capture.Event
	for off := 0; off < len(pcm); off += frameSamples {
		end := off + frameSamples
		if end > len(pcm) {
			end = len(pcm)
		}
		ev1, err := fb.ProcessChunk(pcm[off:end])
		if err != nil {
			t.Fatalf("fallback ProcessChunk: %v", err)
		}
		ev2, err := disabledAdapt.ProcessChunk(pcm[off:end])
		if err != nil {
			t.Fatalf("disabled ProcessChunk: %v", err)
		}
		fbEvents = append(fbEvents, ev1...)
		disEvents = append(disEvents, ev2...)
	}

	if len(fbEvents) != len(disEvents) || len(fbEvents) == 0 {
		t.Fatalf("event count mismatch: fallback=%d disabled=%d", len(fbEvents), len(disEvents))
	}
	for i := range fbEvents {
		if fbEvents[i].Kind != disEvents[i].Kind || fbEvents[i].Frame != disEvents[i].Frame || !bytes.Equal(fbEvents[i].WAV, disEvents[i].WAV) {
			t.Fatalf("event[%d] mismatch between FallbackDetector and disabled AdaptiveTwoThresholdDetector", i)
		}
	}
	if fb.State() != disabledAdapt.State() {
		t.Fatalf("state mismatch: fallback=%+v disabled=%+v", fb.State(), disabledAdapt.State())
	}
	if !slices.Equal(fb.FrameLabels(), disabledAdapt.FrameLabels()) {
		t.Fatal("frame labels mismatch between FallbackDetector and disabled AdaptiveTwoThresholdDetector")
	}
}

func TestRunA1GateAndArtifacts(t *testing.T) {
	res, art, err := RunA1(202607, "testrev")
	if err != nil {
		t.Fatalf("RunA1: %v", err)
	}

	t.Logf("A1 result: decision=%s baseline_clipped=%d adaptive_clipped=%d recovered=%d (%.1f%%) new_first_word_loss=%d extra_noise=%d median_endpoint_move=%.1fms p95_move=%.1fms",
		res.Decision, res.BaselineClippedEndings, res.AdaptiveClippedEndings,
		res.RecoveredClippedEndings, res.RecoveryRate*100,
		res.NewFirstWordLoss, res.ExtraNoiseFalseSubmits,
		res.MedianEndpointMovementMS, res.P95EndpointMovementMS)

	// Corpus shape assertions.
	if res.SpeechUtteranceCount != 24 {
		t.Fatalf("expected 24 speech utterances, got %d", res.SpeechUtteranceCount)
	}
	if res.NoiseClipCount != 12 {
		t.Fatalf("expected 12 noise-only clips, got %d", res.NoiseClipCount)
	}
	if res.NoiseLevelCount != 3 {
		t.Fatalf("expected 3 noise levels, got %d", res.NoiseLevelCount)
	}
	if res.SpeechTrialCount != 72 || res.NoiseTrialCount != 36 {
		t.Fatalf("unexpected trial counts: speech=%d noise=%d", res.SpeechTrialCount, res.NoiseTrialCount)
	}
	if res.SourceClusterCount != 36 {
		t.Fatalf("expected 36 distinct source clusters (24 speech + 12 noise), got %d", res.SourceClusterCount)
	}

	// Verify A1 gate assertions.
	if res.BaselineClippedEndings == 0 {
		t.Fatal("expected non-zero baseline clipped endings on weak-ending corpus")
	}
	if res.RecoveryRate < A1MinRecoveryRate {
		t.Fatalf("expected clipped ending recovery >= %.2f, got %.3f (%d/%d)",
			A1MinRecoveryRate, res.RecoveryRate, res.RecoveredClippedEndings, res.BaselineClippedEndings)
	}
	if res.NewFirstWordLoss != 0 {
		t.Fatalf("expected 0 new first-word loss, got %d", res.NewFirstWordLoss)
	}
	if res.BaselineNoiseFalseSubmits != 0 || res.AdaptiveNoiseFalseSubmits != 0 || res.ExtraNoiseFalseSubmits != 0 {
		t.Fatalf("expected 0 noise false submissions, got base=%d adapt=%d extra=%d",
			res.BaselineNoiseFalseSubmits, res.AdaptiveNoiseFalseSubmits, res.ExtraNoiseFalseSubmits)
	}
	if res.MedianEndpointMovementMS >= A1MaxMedianEndpointMovementMS {
		t.Fatalf("expected median endpoint movement < %.1f ms, got %.1f ms",
			A1MaxMedianEndpointMovementMS, res.MedianEndpointMovementMS)
	}
	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A1 gate to advance, got passed=%t decision=%s reasons=%v", res.GatePassed, res.Decision, res.Reasons)
	}

	// Deterministic mic.js fixture export & JSON round-trip.
	if res.MicJSFixture.SchemaVersion != MicJSFixtureSchemaVersion {
		t.Fatalf("unexpected mic.js fixture schema: %s", res.MicJSFixture.SchemaVersion)
	}
	if len(res.MicJSFixture.Cases) < 36 {
		t.Fatalf("expected at least 36 mic.js fixture cases, got %d", len(res.MicJSFixture.Cases))
	}
	raw1, err := json.Marshal(res.MicJSFixture)
	if err != nil {
		t.Fatalf("marshal MicJSDetectorFixture: %v", err)
	}
	res2, _, err := RunA1(202607, "testrev")
	if err != nil {
		t.Fatalf("RunA1 second run: %v", err)
	}
	raw2, err := json.Marshal(res2.MicJSFixture)
	if err != nil {
		t.Fatalf("marshal second MicJSDetectorFixture: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatal("MicJSDetectorFixture is not deterministic across identical seeds")
	}

	// Write & reload artifact directory to verify strict redaction compliance.
	outDir := filepath.Join(t.TempDir(), "results", "A1", res.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(A1): %v", err)
	}
	reloaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(A1): %v", err)
	}
	if len(reloaded.Rows) != 216 {
		t.Fatalf("expected 216 redacted A1 trial rows (108 pairs x 2 arms), got %d", len(reloaded.Rows))
	}
}

func TestA2TrainHoldoutDisjointnessAndLeakageRejection(t *testing.T) {
	train, holdout := BuildA2Corpus(202607)
	if len(train) != A2TrainCount || len(holdout) != A2HoldoutCount {
		t.Fatalf("expected 60 train / 40 holdout, got %d / %d", len(train), len(holdout))
	}
	if err := VerifyDisjointSplits(train, holdout); err != nil {
		t.Fatalf("VerifyDisjointSplits failed on clean corpus: %v", err)
	}

	// Inject speaker overlap and verify rejection.
	badHoldout := make([]LabeledPauseExample, len(holdout))
	copy(badHoldout, holdout)
	badHoldout[0].SpeakerID = train[0].SpeakerID
	if err := VerifyDisjointSplits(train, badHoldout); err == nil {
		t.Fatal("expected VerifyDisjointSplits to reject speaker overlap")
	}

	// Inject source cluster overlap and verify rejection.
	copy(badHoldout, holdout)
	badHoldout[1].SourceCluster = train[2].SourceCluster
	if err := VerifyDisjointSplits(train, badHoldout); err == nil {
		t.Fatal("expected VerifyDisjointSplits to reject source cluster overlap")
	}
}

func TestA2FrozenModelImmutabilityAndZeroSuffixLeakage(t *testing.T) {
	train, holdout := BuildA2Corpus(99)

	sPred := NewSilenceOnlyPredictor()
	aPred := NewAcousticsOnlyPredictor()
	tPred := NewAcousticsPlusTranscriptPredictor()

	for _, ex := range train {
		for _, ms := range A2CheckpointsMS {
			obs := ex.Observations[ms]
			if err := sPred.TrainOnline(obs, ex.WillContinue); err != nil {
				t.Fatalf("silence train: %v", err)
			}
			if err := aPred.TrainOnline(obs, ex.WillContinue); err != nil {
				t.Fatalf("acoustics train: %v", err)
			}
			if err := tPred.TrainOnline(obs, ex.WillContinue); err != nil {
				t.Fatalf("acoustics+tx train: %v", err)
			}
		}
	}

	sPred.Freeze()
	aPred.Freeze()
	tPred.Freeze()

	if !sPred.Frozen() || !aPred.Frozen() || !tPred.Frozen() {
		t.Fatal("expected all predictors to report Frozen()==true after Freeze()")
	}

	aWeightsBefore := aPred.Weights()
	tWeightsBefore := tPred.Weights()

	// Attempting to train after Freeze() MUST return ErrModelFrozen and leave weights untouched.
	sampleObs := holdout[0].Observations[300]
	if err := sPred.TrainOnline(sampleObs, true); !errors.Is(err, ErrModelFrozen) {
		t.Fatalf("expected ErrModelFrozen on SilenceOnlyPredictor, got %v", err)
	}
	if err := aPred.TrainOnline(sampleObs, true); !errors.Is(err, ErrModelFrozen) {
		t.Fatalf("expected ErrModelFrozen on AcousticsOnlyPredictor, got %v", err)
	}
	if err := tPred.TrainOnline(sampleObs, true); !errors.Is(err, ErrModelFrozen) {
		t.Fatalf("expected ErrModelFrozen on AcousticsPlusTranscriptPredictor, got %v", err)
	}
	if !slices.Equal(aWeightsBefore, aPred.Weights()) {
		t.Fatal("AcousticsOnlyPredictor weights mutated after Freeze()")
	}
	if !slices.Equal(tWeightsBefore, tPred.Weights()) {
		t.Fatal("AcousticsPlusTranscriptPredictor weights mutated after Freeze()")
	}

	// Zero future-suffix leakage: mutating EventualSuffixTag and future PauseDurationMS
	// outside PauseObservation must yield bit-for-bit identical predictions.
	exA := holdout[3]
	exB := holdout[3]
	exB.EventualSuffixTag = "completely_different_future_suffix_text"
	exB.PauseDurationMS = 900
	exB.WillContinue = !exA.WillContinue

	predictors := []PausePredictor{sPred, aPred, tPred, NewFixedTriggerFallback(400)}
	for _, pred := range predictors {
		for _, ms := range A2CheckpointsMS {
			p1 := pred.Predict(exA.Observations[ms])
			p2 := pred.Predict(exB.Observations[ms])
			if p1 != p2 {
				t.Fatalf("suffix leakage detected in %s at %dms: %+v != %+v", pred.Name(), ms, p1, p2)
			}
		}
	}

	// Explicit off-switch on AcousticsPlusTranscriptPredictor fails closed to Abstain.
	tPred.Enabled = false
	offPred := tPred.Predict(sampleObs)
	if !offPred.Abstain || offPred.Action != PauseActionAbstain {
		t.Fatalf("expected disabled predictor to abstain, got %+v", offPred)
	}

	// Safe FixedTriggerFallback triggers at 400 ms and waits before 400 ms.
	fb := NewFixedTriggerFallback(400)
	if !fb.Frozen() {
		t.Fatal("expected FixedTriggerFallback to be frozen")
	}
	if got := fb.Predict(holdout[0].Observations[300]).Action; got != PauseActionContinueWait {
		t.Fatalf("fallback at 300ms: want continue_wait, got %s", got)
	}
	if got := fb.Predict(holdout[0].Observations[400]).Action; got != PauseActionSpeculate {
		t.Fatalf("fallback at 400ms: want speculate, got %s", got)
	}
}

func TestCalibrationTableAndBrierSanity(t *testing.T) {
	probs := []float64{0.1, 0.15, 0.5, 0.85, 0.9}
	outcomes := []bool{false, false, true, true, true}
	cal := buildCalibrationTable("unit", probs, outcomes, 5)
	if cal.TotalSamples != 5 || len(cal.Bins) != 5 {
		t.Fatalf("unexpected calibration table shape: total=%d bins=%d", cal.TotalSamples, len(cal.Bins))
	}
	if cal.Bins[0].Count != 2 || math.Abs(cal.Bins[0].MeanPredictedProb-0.125) > 1e-6 || cal.Bins[0].ObservedContinuationRate != 0 {
		t.Fatalf("unexpected bin 0 calibration: %+v", cal.Bins[0])
	}
	if cal.Bins[4].Count != 2 || math.Abs(cal.Bins[4].MeanPredictedProb-0.875) > 1e-6 || cal.Bins[4].ObservedContinuationRate != 1.0 {
		t.Fatalf("unexpected bin 4 calibration: %+v", cal.Bins[4])
	}
	if cal.ECE < 0 || cal.ECE > 1 {
		t.Fatalf("invalid ECE: %f", cal.ECE)
	}
}

func TestRunA2GateAndArtifacts(t *testing.T) {
	res, art, err := RunA2(202607, "testrev")
	if err != nil {
		t.Fatalf("RunA2: %v", err)
	}

	sil := res.Predictors[A2ArmSilence]
	ac := res.Predictors[A2ArmAcoustics]
	tx := res.Predictors[A2ArmAcousticsTranscript]

	t.Logf("A2 Silence:      Brier=%.4f wasted=%d med_lead=%.1fms abstain=%.1f%%",
		sil.BrierScore, sil.WastedDrafts, sil.MedianUsefulLeadMS, sil.AbstainRate*100)
	t.Logf("A2 Acoustics:    Brier=%.4f (-%.1f%%) wasted=%d (-%.1f%%) med_lead=%.1fms (change=%+.1fms, loss=%.1fms) abstain=%.1f%% ECE=%.4f",
		ac.BrierScore, ac.BrierReductionPct, ac.WastedDrafts, ac.WastedDraftsReduction,
		ac.MedianUsefulLeadMS, ac.MedianUsefulLeadChangeMS, ac.MedianUsefulLeadLossMS, ac.AbstainRate*100, ac.Calibration.ECE)
	t.Logf("A2 Acoustics+Tx: Brier=%.4f (-%.1f%%) wasted=%d (-%.1f%%) med_lead=%.1fms (change=%+.1fms, loss=%.1fms) abstain=%.1f%% ECE=%.4f",
		tx.BrierScore, tx.BrierReductionPct, tx.WastedDrafts, tx.WastedDraftsReduction,
		tx.MedianUsefulLeadMS, tx.MedianUsefulLeadChangeMS, tx.MedianUsefulLeadLossMS, tx.AbstainRate*100, tx.Calibration.ECE)

	if !res.TrainHoldoutDisjoint || !res.WeightsFrozenDuringEval || !res.ZeroSuffixLeakage || !res.EarlyPlaybackDisabled {
		t.Fatalf("hygiene flags must all be true: %+v", res)
	}
	if tx.BrierReductionPct < A2MinBrierReductionPct {
		t.Fatalf("Brier reduction %.1f%% < %.1f%%", tx.BrierReductionPct, A2MinBrierReductionPct)
	}
	if tx.WastedDraftsReduction < A2MinWastedDraftReductionPct {
		t.Fatalf("Wasted drafts reduction %.1f%% < %.1f%%", tx.WastedDraftsReduction, A2MinWastedDraftReductionPct)
	}
	if tx.MedianUsefulLeadLossMS > A2MaxMedianUsefulLeadLossMS {
		t.Fatalf("Median useful lead loss %.1f ms > %.1f ms", tx.MedianUsefulLeadLossMS, A2MaxMedianUsefulLeadLossMS)
	}
	if tx.AbstainCount == 0 {
		t.Fatal("expected explicit Abstain state to trigger on uncertain holdout observations")
	}
	if len(tx.Trace) != A2HoldoutCount*len(A2CheckpointsMS) {
		t.Fatalf("expected %d trace entries, got %d", A2HoldoutCount*len(A2CheckpointsMS), len(tx.Trace))
	}
	if !res.GatePassed || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A2 gate to advance, got passed=%t decision=%s reasons=%v", res.GatePassed, res.Decision, res.Reasons)
	}
	if !slices.Equal(art.Summary.NextEligibleIDs, []string{"A3", "B3"}) {
		t.Fatalf("expected NextEligibleIDs [A3 B3], got %v", art.Summary.NextEligibleIDs)
	}

	// Verify strict redaction via WriteArtifactDir + ReadArtifactDir round-trip.
	outDir := filepath.Join(t.TempDir(), "results", "A2", res.RunID)
	if err := replay.WriteArtifactDir(outDir, art); err != nil {
		t.Fatalf("WriteArtifactDir(A2): %v", err)
	}
	reloaded, err := replay.ReadArtifactDir(outDir)
	if err != nil {
		t.Fatalf("ReadArtifactDir(A2): %v", err)
	}
	if len(reloaded.Rows) != A2HoldoutCount*3 {
		t.Fatalf("expected %d redacted A2 trial rows, got %d", A2HoldoutCount*3, len(reloaded.Rows))
	}
}
