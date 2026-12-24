package a4

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/listen/a3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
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
		t.Fatalf("policy.fari SHA-256 mismatch: compiled=%s disk=%s (run go generate ./lab/ada/listen/a4/...)", got, want)
	}
}

func TestGoVsFariEquivalence(t *testing.T) {
	echoVals := []int{-1, 0, 200_000, 649_999, 650_000, 750_000, 849_999, 850_000, 1_000_000, 1_000_001}
	snrVals := []int{-1, 0, 449_999, 450_000, 549_999, 550_000, 649_999, 650_000, 900_000, 1_000_000, 1_000_001}
	frameVals := []int{-1, 0, 1, 2, 3, 5, 1000, 1001}

	cases := 0
	for _, consent := range []bool{false, true} {
		for _, indicator := range []bool{false, true} {
			for _, playing := range []bool{false, true} {
				for _, muted := range []bool{false, true} {
					for _, shortAck := range []bool{false, true} {
						for _, echo := range echoVals {
							for _, snr := range snrVals {
								for _, fr := range frameVals {
									in := BargeInInput{
										FullDuplexConsented: consent,
										ActiveMicIndicator:  indicator,
										PlaybackActive:      playing,
										OutputMuted:         muted,
										EchoCorrelationPPM:  echo,
										ResidualSNRPPM:      snr,
										SpeechConfirmFrames: fr,
										IsShortAck:          shortAck,
									}
									got := DecideBargeIn(in)
									want := decideBargeInRef(in)
									if got != want {
										t.Fatalf("decide_bargein mismatch for %+v: fari=%s go=%s", in, got, want)
									}
									cases++
								}
							}
						}
					}
				}
			}
		}
	}
	if cases < 20000 {
		t.Fatalf("expected >= 20000 decide_bargein equivalence cases, got %d", cases)
	}

	// Exhaustive parity for can_commit_interrupted_memory (all 8 boolean combinations).
	for _, stopped := range []bool{false, true} {
		for _, ackFinal := range []bool{false, true} {
			for _, userConf := range []bool{false, true} {
				got := CanCommitInterruptedMemory(stopped, ackFinal, userConf)
				want := canCommitInterruptedMemoryRef(stopped, ackFinal, userConf)
				if got != want {
					t.Fatalf("can_commit_interrupted_memory mismatch (%t,%t,%t): fari=%t go=%t", stopped, ackFinal, userConf, got, want)
				}
			}
		}
	}

	// Parity for accept_a4_advancement across boundaries and out-of-range inputs.
	advCases := []AdvancementInput{
		{20, 20, 0, 0, 0, 20, 0},
		{20, 19, 0, 0, 0, 20, 0},
		{20, 18, 0, 0, 0, 20, 0},
		{20, 21, 0, 0, 0, 20, 0},
		{19, 19, 0, 0, 0, 19, 0},
		{20, 20, 1, 0, 0, 20, 0},
		{20, 20, 0, 1, 0, 20, 0},
		{20, 20, 0, 0, 1, 20, 0},
		{20, 20, 0, 0, 0, 19, 0},
		{20, 20, 0, 0, 0, 20, 1},
		{-1, 20, 0, 0, 0, 20, 0},
		{20, 20, 0, 0, 0, 20, maxFariCount + 1},
	}
	for _, in := range advCases {
		got := AcceptA4Advancement(in)
		want := acceptA4AdvancementRef(in)
		if got != want {
			t.Fatalf("accept_a4_advancement mismatch for %+v: fari=%t go=%t", in, got, want)
		}
	}
}

func TestBargeInSafetyInvariants(t *testing.T) {
	baseConfirmed := BargeInInput{
		FullDuplexConsented: true,
		ActiveMicIndicator:  true,
		PlaybackActive:      true,
		OutputMuted:         false,
		EchoCorrelationPPM:  250_000,
		ResidualSNRPPM:      800_000,
		SpeechConfirmFrames: 3,
		IsShortAck:          false,
	}
	if got := DecideBargeIn(baseConfirmed); got != ActionStopPlayback {
		t.Fatalf("confirmed user speech must return StopPlayback, got %s", got)
	}

	// Must never trigger without full-duplex consent.
	noConsent := baseConfirmed
	noConsent.FullDuplexConsented = false
	if got := DecideBargeIn(noConsent); got != ActionNoAction {
		t.Fatalf("must return NoAction without consent, got %s", got)
	}

	// Must never trigger without active-mic indicator.
	noInd := baseConfirmed
	noInd.ActiveMicIndicator = false
	if got := DecideBargeIn(noInd); got != ActionNoAction {
		t.Fatalf("must return NoAction without active-mic indicator, got %s", got)
	}

	// Must never trigger when playback is inactive.
	noPlay := baseConfirmed
	noPlay.PlaybackActive = false
	if got := DecideBargeIn(noPlay); got != ActionNoAction {
		t.Fatalf("must return NoAction when playback inactive, got %s", got)
	}

	// Must never trigger on strong speaker echo (hard lock >= 850,000 ppm).
	hardEcho := baseConfirmed
	hardEcho.EchoCorrelationPPM = 850_000
	hardEcho.ResidualSNRPPM = 950_000
	if got := DecideBargeIn(hardEcho); got != ActionNoAction {
		t.Fatalf("must return NoAction on hard speaker echo lock, got %s", got)
	}

	// Must never trigger on echo-dominant residual (corr >= 650k, snr < 650k).
	domEcho := baseConfirmed
	domEcho.EchoCorrelationPPM = 700_000
	domEcho.ResidualSNRPPM = 600_000
	if got := DecideBargeIn(domEcho); got != ActionNoAction {
		t.Fatalf("must return NoAction on echo-dominant frame, got %s", got)
	}

	// Double-talk override: moderate-high echo (700k) with dominant user SNR (720k) -> StopPlayback.
	doubleTalk := baseConfirmed
	doubleTalk.EchoCorrelationPPM = 700_000
	doubleTalk.ResidualSNRPPM = 720_000
	if got := DecideBargeIn(doubleTalk); got != ActionStopPlayback {
		t.Fatalf("double-talk with dominant residual SNR must stop playback, got %s", got)
	}

	// Candidate onset (1 or 2 frames) -> Duck, not StopPlayback.
	onset := baseConfirmed
	onset.SpeechConfirmFrames = 1
	if got := DecideBargeIn(onset); got != ActionDuck {
		t.Fatalf("frame 1 onset must return Duck, got %s", got)
	}
	onset.SpeechConfirmFrames = 2
	if got := DecideBargeIn(onset); got != ActionDuck {
		t.Fatalf("frame 2 onset must return Duck, got %s", got)
	}

	// Short acknowledgement -> Duck only, never StopPlayback.
	shortAck := baseConfirmed
	shortAck.IsShortAck = true
	shortAck.SpeechConfirmFrames = 5
	if got := DecideBargeIn(shortAck); got != ActionDuck {
		t.Fatalf("short ack must return Duck (never StopPlayback), got %s", got)
	}

	// Muted-output control with silence -> NoAction.
	mutedSilent := baseConfirmed
	mutedSilent.OutputMuted = true
	mutedSilent.ResidualSNRPPM = 40_000
	mutedSilent.SpeechConfirmFrames = 0
	if got := DecideBargeIn(mutedSilent); got != ActionNoAction {
		t.Fatalf("muted-output silent control must return NoAction, got %s", got)
	}
}

func TestA4CorpusComposition(t *testing.T) {
	trials := BuildA4Corpus(42)
	if len(trials) != A4CorpusTotalTrials {
		t.Fatalf("corpus size=%d, want %d", len(trials), A4CorpusTotalTrials)
	}

	var (
		realInt, speakerInt, headInt, overlapInt int
		echoCount, ackCount, mutedCount          int
		ackSpeaker, ackHead                      int
	)
	ackKinds := make(map[string]int)

	for _, tr := range trials {
		switch tr.Category {
		case CategoryRealInterruption:
			realInt++
			if tr.Route == RouteSpeaker {
				speakerInt++
			} else if tr.Route == RouteHeadphones {
				headInt++
			}
			if tr.SimultaneousOverlap {
				overlapInt++
			}
			if !tr.ExpectedStop {
				t.Fatalf("real interruption %s must have ExpectedStop=true", tr.TrialID)
			}
		case CategorySpeakerEcho:
			echoCount++
			if tr.Route != RouteSpeaker || tr.ExpectedStop {
				t.Fatalf("speaker echo trial %s invalid route/expected: %+v", tr.TrialID, tr)
			}
		case CategoryShortAck:
			ackCount++
			ackKinds[tr.AckKind]++
			if tr.Route == RouteSpeaker {
				ackSpeaker++
			} else if tr.Route == RouteHeadphones {
				ackHead++
			}
		case CategoryMutedControl:
			mutedCount++
			if !tr.OutputMuted || tr.Route != RouteMutedControl || tr.ExpectedStop {
				t.Fatalf("muted control %s invalid fields: %+v", tr.TrialID, tr)
			}
		default:
			t.Fatalf("unexpected category %q", tr.Category)
		}
	}

	if realInt != 20 || speakerInt != 10 || headInt != 10 || overlapInt != 10 {
		t.Fatalf("unexpected real interruption split: total=%d speaker=%d headphones=%d overlap=%d", realInt, speakerInt, headInt, overlapInt)
	}
	if echoCount != 20 {
		t.Fatalf("speaker echo count=%d, want 20", echoCount)
	}
	if ackCount != 10 || ackSpeaker != 5 || ackHead != 5 {
		t.Fatalf("short ack split: total=%d speaker=%d headphones=%d", ackCount, ackSpeaker, ackHead)
	}
	for _, k := range []string{"ack_mm_hmm", "ack_yeah", "ack_okay"} {
		if ackKinds[k] == 0 {
			t.Fatalf("missing short acknowledgement kind %s", k)
		}
	}
	if mutedCount != 1 {
		t.Fatalf("muted control count=%d, want 1", mutedCount)
	}
}

func TestRunA4(t *testing.T) {
	res1, art1, err := RunA4(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA4(42): %v", err)
	}
	res2, _, err := RunA4(42, "test-rev")
	if err != nil {
		t.Fatalf("RunA4(42) repeat: %v", err)
	}

	// Deterministic replay check.
	d1 := res1.Modes[ModeDuckThenStop]
	d2 := res2.Modes[ModeDuckThenStop]
	if d1.MedianStopLatencyMS != d2.MedianStopLatencyMS || d1.RealInterruptsStoppedWithin250MS != d2.RealInterruptsStoppedWithin250MS {
		t.Fatalf("non-deterministic RunA4: run1=%+v run2=%+v", d1, d2)
	}

	// Gate checks for ModeDuckThenStop.
	if !res1.Gate.Passed || res1.Gate.Decision != replay.DecisionAdvance {
		t.Fatalf("expected A4 gate to advance, got passed=%t decision=%s reasons=%v", res1.Gate.Passed, res1.Gate.Decision, res1.Gate.Reasons)
	}
	if res1.ChosenMode != ModeDuckThenStop {
		t.Fatalf("expected chosen mode=%s, got %s", ModeDuckThenStop, res1.ChosenMode)
	}
	if d1.RealInterruptsStoppedWithin250MS < A4MinRealInterruptsStopped20 {
		t.Fatalf("duck_then_stop stopped within 250 ms = %d/%d, want >= %d", d1.RealInterruptsStoppedWithin250MS, d1.RealInterruptsTotal, A4MinRealInterruptsStopped20)
	}
	if d1.EchoConfusion.EchoFalseStopCount != 0 {
		t.Fatalf("duck_then_stop echo false stops = %d, want 0", d1.EchoConfusion.EchoFalseStopCount)
	}
	if d1.EchoConfusion.MutedControlFalseStopCount != 0 {
		t.Fatalf("duck_then_stop muted control false stops = %d, want 0", d1.EchoConfusion.MutedControlFalseStopCount)
	}
	if d1.PhantomMemoryEntries != 0 || d1.StaleAudioAfterStopCount != 0 {
		t.Fatalf("duck_then_stop safety violation: phantom=%d stale=%d", d1.PhantomMemoryEntries, d1.StaleAudioAfterStopCount)
	}
	if d1.FirstWordRetainedCount != A4RealInterruptionCount || d1.FirstWordRetentionRate != 1.0 {
		t.Fatalf("duck_then_stop first correction word retained = %d/%d (%.2f), want 20/20 (1.0)", d1.FirstWordRetainedCount, A4RealInterruptionCount, d1.FirstWordRetentionRate)
	}
	if d1.TracksLeakedOnLoopEnd != 0 {
		t.Fatalf("duck_then_stop leaked tracks = %d, want 0", d1.TracksLeakedOnLoopEnd)
	}

	// Verify A3 EndpointController was consumed on every stopped real interruption.
	a3Consumed := 0
	for _, tr := range d1.Traces {
		if tr.Category == CategoryRealInterruption {
			if !tr.StopHandleStopped || tr.A3PostBargeInGateMS <= 0 {
				t.Fatalf("trace %s missing D3 stop or A3 post-barge-in gate: %+v", tr.TrialID, tr)
			}
			if tr.DuckLatencyMS == nil || tr.StopLatencyMS == nil || *tr.DuckLatencyMS >= *tr.StopLatencyMS {
				t.Fatalf("trace %s expected duck_ms < stop_ms, got duck=%v stop=%v", tr.TrialID, tr.DuckLatencyMS, tr.StopLatencyMS)
			}
			a3Consumed++
		}
	}
	if a3Consumed != A4RealInterruptionCount {
		t.Fatalf("expected %d real interruption traces with A3 handoff, got %d", A4RealInterruptionCount, a3Consumed)
	}

	// Verify separate acknowledgement false-stop comparison: DuckThenStop << EchoCanceledVAD.
	vad := res1.Modes[ModeEchoCanceledVAD]
	manual := res1.Modes[ModeManualInterrupt]
	if d1.AckFalseStops.TotalAcks != 10 || vad.AckFalseStops.TotalAcks != 10 || manual.AckFalseStops.TotalAcks != 10 {
		t.Fatalf("expected 10 acks in every mode")
	}
	if d1.AckFalseStops.FalseStopCount >= vad.AckFalseStops.FalseStopCount {
		t.Fatalf("expected duck_then_stop ack false stops (%d) < echo_canceled_vad (%d)", d1.AckFalseStops.FalseStopCount, vad.AckFalseStops.FalseStopCount)
	}
	if vad.EchoConfusion.EchoFalseStopCount == 0 {
		t.Fatalf("expected unguarded echo_canceled_vad to exhibit nonlinear speaker-echo false stops")
	}
	if manual.RealInterruptsStoppedWithin250MS != 0 || manual.TracksLeakedOnLoopEnd != 0 || manual.EchoConfusion.EchoFalseStopCount != 0 {
		t.Fatalf("unexpected manual_interrupt metrics: <=250ms=%d leaked=%d echoFP=%d",
			manual.RealInterruptsStoppedWithin250MS, manual.TracksLeakedOnLoopEnd, manual.EchoConfusion.EchoFalseStopCount)
	}

	// Verify paired bootstrap gain (Manual minus DuckThenStop) is strongly positive.
	if !res1.PairedStopBootstrap.IntervalAboveZero || res1.PairedStopBootstrap.MedianGainMS < 300.0 {
		t.Fatalf("expected strong positive paired stop gain vs manual, got %+v", res1.PairedStopBootstrap)
	}

	// Verify permission checklist passed all checks.
	if len(res1.PermissionChecklist) < 7 {
		t.Fatalf("expected >= 7 permission checklist items, got %d", len(res1.PermissionChecklist))
	}
	for _, item := range res1.PermissionChecklist {
		if !item.Passed {
			t.Fatalf("permission checklist item %s failed: %s", item.ID, item.Evidence)
		}
	}

	// Verify physical speaker + headphone hardware check is honestly marked pending.
	if !res1.Gate.PhysicalHardwareCheckPending {
		t.Fatal("expected PhysicalHardwareCheckPending=true")
	}
	foundPending := false
	for _, p := range art1.Summary.PendingChecks {
		if strings.Contains(strings.ToLower(p), "speaker") && strings.Contains(strings.ToLower(p), "headphone") {
			foundPending = true
			break
		}
	}
	if !foundPending {
		t.Fatalf("expected PendingChecks to mark physical speaker + headphone hardware check pending, got %v", art1.Summary.PendingChecks)
	}

	// Multi-seed robustness check.
	for _, s := range []int64{1, 7, 99} {
		r, _, err := RunA4(s, "seed-check")
		if err != nil {
			t.Fatalf("RunA4(%d): %v", s, err)
		}
		if !r.Gate.Passed {
			t.Fatalf("RunA4(%d) failed gate: %v", s, r.Gate.Reasons)
		}
	}

	t.Logf("A4 seed=42 decision=%s chosen=%s duck_then_stop: <=250ms=%d/20 med_duck=%.1fms med_stop=%.1fms max_stop=%.1fms echo_fp=%d/20 muted_fp=%d/1 first_word=%d/20 phantom=%d ack_fp=%d/10 (vs vad=%d/10, vad_echo_fp=%d/20) manual_med=%.1fms gain=%.1fms [%.1f,%.1f]",
		res1.Gate.Decision, res1.ChosenMode,
		d1.RealInterruptsStoppedWithin250MS, d1.MedianDuckLatencyMS, d1.MedianStopLatencyMS, d1.MaxStopLatencyMS,
		d1.EchoConfusion.EchoFalseStopCount, d1.EchoConfusion.MutedControlFalseStopCount,
		d1.FirstWordRetainedCount, d1.PhantomMemoryEntries,
		d1.AckFalseStops.FalseStopCount, vad.AckFalseStops.FalseStopCount, vad.EchoConfusion.EchoFalseStopCount,
		manual.MedianStopLatencyMS, res1.PairedStopBootstrap.MedianGainMS, res1.PairedStopBootstrap.Low95, res1.PairedStopBootstrap.High95,
	)
}

func TestManualFallbackAndTrackTeardown(t *testing.T) {
	fb := ManualInterruptFallback()
	if fb.Mode() != ModeManualInterrupt {
		t.Fatalf("expected ManualInterruptFallback mode=%s, got %s", ModeManualInterrupt, fb.Mode())
	}
	if fb.EndpointController().Name() != a3.Fixed560Fallback().Name() {
		t.Fatalf("expected ManualInterruptFallback to wrap a3.Fixed560Fallback, got %s", fb.EndpointController().Name())
	}

	const baseNS int64 = 7_000_000_000
	if err := fb.StartLoop(baseNS, true); err != nil {
		t.Fatalf("StartLoop: %v", err)
	}
	if !fb.ActiveMicIndicator() {
		t.Fatal("expected active mic indicator while fallback loop is running")
	}

	// Incoming speech frames must NOT auto-stop playback in manual fallback mode.
	silentCtrl := d3.DisabledFallback()
	defer silentCtrl.Close()
	_, stopHandle := silentCtrl.BeginTurn("manual-turn-1", "sess-manual", 1, false)
	dec := fb.ProcessFrame(FrameObservation{
		FrameIndex:         0,
		ElapsedMS:          20,
		PlaybackActive:     true,
		EchoCorrelationPPM: 10_000,
		ResidualSNRPPM:     950_000,
		RawVADActive:       true,
	}, stopHandle)
	if dec.Action != ActionNoAction || stopHandle.IsStopped() {
		t.Fatalf("manual fallback must not auto-stop on audio frames: dec=%+v stopped=%t", dec, stopHandle.IsStopped())
	}

	// Explicit manual interrupt stops the D3 PlaybackStopHandle and prevents stale audio/memory.
	if !fb.ManualInterrupt(stopHandle) || !stopHandle.IsStopped() || stopHandle.Reason() != "manual_interrupt" {
		t.Fatalf("ManualInterrupt failed: stopped=%t reason=%q", stopHandle.IsStopped(), stopHandle.Reason())
	}
	finOut, err := silentCtrl.FinalizeAndSpeak(d3.FinalizeRequest{
		TurnID:        "manual-turn-1",
		FinalPhrase:   "stale output after manual interrupt",
		ContextDigest: "ctx-manual",
		Revision:      1,
	})
	if err != nil {
		t.Fatalf("FinalizeAndSpeak: %v", err)
	}
	if finOut.EmittedAudio || finOut.EmittedText || !finOut.Stopped {
		t.Fatalf("stopped D3 turn emitted stale output: %+v", finOut)
	}
	if CanCommitInterruptedMemory(stopHandle.IsStopped(), true, true) {
		t.Fatal("interrupted turn must never commit a phantom memory entry")
	}

	// Post-interrupt endpointing falls back to A3 560 ms gate.
	epDec := fb.EndpointCorrection(listen.PauseObservation{
		ObservationID:     "obs_fb",
		ElapsedMS:         300,
		SyntacticComplete: true,
	}, true)
	if epDec.ReleaseGateMS != a3.Gate560MS {
		t.Fatalf("fallback endpoint gate=%d, want %d", epDec.ReleaseGateMS, a3.Gate560MS)
	}

	// Loop end stops all MediaStreamTracks with zero leaks.
	leaked := fb.EndLoop(baseNS + 300_000_000)
	if leaked != 0 || fb.LeakedTrackCount() != 0 || fb.ActiveMicIndicator() {
		t.Fatalf("EndLoop leaked=%d activeIndicator=%t", leaked, fb.ActiveMicIndicator())
	}

	// Also verify F2 lifecycle events directly tear down full-duplex controller tracks.
	fd := NewBargeInController(BargeInConfig{
		Mode:              ModeDuckThenStop,
		FullDuplexConsent: true,
	})
	if err := fd.StartLoop(baseNS, true); err != nil {
		t.Fatalf("fd.StartLoop: %v", err)
	}
	fd.CaptureSession().HandleLifecycle(f2.EventTabHidden, baseNS+100_000_000)
	if fd.LeakedTrackCount() != 0 || fd.ActiveMicIndicator() {
		t.Fatalf("EventTabHidden failed to stop tracks: leaked=%d indicator=%t", fd.LeakedTrackCount(), fd.ActiveMicIndicator())
	}
}

func TestA4ArtifactWriteReadAndRedaction(t *testing.T) {
	_, art, err := RunA4(42, "redact-rev")
	if err != nil {
		t.Fatalf("RunA4: %v", err)
	}

	dir := filepath.Join(t.TempDir(), "results", "A4", art.Manifest.RunID)
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir: %v", err)
	}

	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir: %v", err)
	}

	wantRows := A4CorpusTotalTrials * len(AllModes())
	if len(loaded.Rows) != wantRows {
		t.Fatalf("loaded rows=%d, want %d", len(loaded.Rows), wantRows)
	}
	if loaded.Manifest.ExperimentID != A4ExperimentID || loaded.Summary.Decision != replay.DecisionAdvance {
		t.Fatalf("unexpected loaded artifact manifest/summary: %+v / %+v", loaded.Manifest, loaded.Summary.Decision)
	}

	// Verify zero sensitive patterns or raw lexicon words appear anywhere on disk.
	for _, name := range []string{"manifest.json", "rows.jsonl", "summary.json", "report.md"} {
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		text := string(raw)
		if err := replay.ValidateRedactedText(name, text); err != nil {
			t.Fatalf("redaction check failed for %s: %v", name, err)
		}
		for _, forbidden := range []string{"/home/", "192.168.", "100.64.", "piano", "cello", "stale interrupted playback"} {
			if strings.Contains(strings.ToLower(text), forbidden) {
				t.Fatalf("artifact file %s leaked forbidden string %q", name, forbidden)
			}
		}
	}
}
