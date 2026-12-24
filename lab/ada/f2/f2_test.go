package f2_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/f2/internal/f2policy"
)

func TestFariSourcePinAndCorpusAgreement(t *testing.T) {
	src, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	gotHash := fmt.Sprintf("%x", sha256.Sum256(src))
	if gotHash != f2policy.SourceSHA256 {
		t.Fatalf("policy.fari sha256 mismatch: got %s want %s (run go generate ./lab/ada/f2)", gotHash, f2policy.SourceSHA256)
	}

	// Verify Go wrappers and compiled Fari refrains agree on the exact same fixture corpus.
	for _, live := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			for _, unmuted := range []bool{false, true} {
				for _, running := range []bool{false, true} {
					for _, advancing := range []bool{false, true} {
						for _, nonZero := range []bool{false, true} {
							for _, canceled := range []bool{false, true} {
								for _, epochMatch := range []bool{false, true} {
									for _, confirmed := range []int{0, 1, 2, 3} {
										want := live && enabled && unmuted && running && advancing && confirmed >= 2 && nonZero && !canceled && epochMatch
										gotGo := f2.CanConfirmReady(live, enabled, unmuted, running, advancing, confirmed, 2, nonZero, canceled, epochMatch)
										gotFari, err := f2policy.CanConfirmReady(live, enabled, unmuted, running, advancing, uint64(confirmed), 2, nonZero, canceled, epochMatch)
										if err != nil {
											t.Fatalf("f2policy.CanConfirmReady error: %v", err)
										}
										if gotGo != want || gotFari != want {
											t.Fatalf("CanConfirmReady mismatch: go=%v fari=%v want=%v", gotGo, gotFari, want)
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}

	// Negative counts must be rejected safely by Go wrapper.
	if f2.CanConfirmReady(true, true, true, true, true, -1, 2, true, false, true) {
		t.Fatal("negative confirmedFrames must not confirm readiness")
	}

	// Cue gating corpus.
	for _, enabled := range []bool{false, true} {
		for _, muted := range []bool{false, true} {
			for _, ready := range []bool{false, true} {
				for _, live := range []bool{false, true} {
					for _, canceled := range []bool{false, true} {
						for _, denied := range []bool{false, true} {
							for _, epoch := range []bool{false, true} {
								want := enabled && !muted && ready && live && !canceled && !denied && epoch
								gotGo := f2.CanPlayReadyTone(enabled, muted, ready, live, canceled, denied, epoch)
								gotFari, err := f2policy.CanPlayReadyTone(enabled, muted, ready, live, canceled, denied, epoch)
								if err != nil {
									t.Fatalf("f2policy.CanPlayReadyTone error: %v", err)
								}
								if gotGo != want || gotFari != want {
									t.Fatalf("CanPlayReadyTone mismatch: go=%v fari=%v want=%v", gotGo, gotFari, want)
								}
							}
						}
					}
				}
			}
		}
	}

	// Track release corpus.
	for _, singleDone := range []bool{false, true} {
		for _, cont := range []bool{false, true} {
			for _, consent := range []bool{false, true} {
				for _, tabHidden := range []bool{false, true} {
					for _, permLost := range []bool{false, true} {
						want := tabHidden || permLost || (singleDone && !(cont && consent))
						gotGo := f2.ShouldReleaseTracks(singleDone, cont, consent, false, tabHidden, false, false, permLost, false, false)
						gotFari, err := f2policy.ShouldReleaseTracks(singleDone, cont, consent, false, tabHidden, false, false, permLost, false, false)
						if err != nil {
							t.Fatalf("f2policy.ShouldReleaseTracks error: %v", err)
						}
						if gotGo != want || gotFari != want {
							t.Fatalf("ShouldReleaseTracks mismatch: go=%v fari=%v want=%v", gotGo, gotFari, want)
						}
					}
				}
			}
		}
	}

	// Turn submission corpus (cue echo must never submit).
	for _, hasSpeech := range []bool{false, true} {
		for _, echoOnly := range []bool{false, true} {
			for _, ready := range []bool{false, true} {
				for _, canceled := range []bool{false, true} {
					for _, epoch := range []bool{false, true} {
						want := hasSpeech && !echoOnly && ready && !canceled && epoch
						gotGo := f2.CanSubmitTurn(hasSpeech, echoOnly, ready, canceled, epoch)
						gotFari, err := f2policy.CanSubmitTurn(hasSpeech, echoOnly, ready, canceled, epoch)
						if err != nil {
							t.Fatalf("f2policy.CanSubmitTurn error: %v", err)
						}
						if gotGo != want || gotFari != want {
							t.Fatalf("CanSubmitTurn mismatch: go=%v fari=%v want=%v", gotGo, gotFari, want)
						}
					}
				}
			}
		}
	}
}

func TestTraceMissingMilestonesNeverZeroAndMonotonic(t *testing.T) {
	tr := f2.Trace{
		Category:              f2.StartupFirstPermission,
		UserGestureNS:         f2.Timestamp(1_000_000),
		TapFeedbackNS:         f2.Timestamp(1_000_000),
		PermissionRequestedNS: f2.Timestamp(2_000_000),
		// PermissionResolvedNS intentionally nil (unavailable).
	}
	if tr.PermissionResolvedNS != nil {
		t.Fatal("missing milestone must remain nil, never 0")
	}
	if _, ok := f2.DeltaNS(tr.UserGestureNS, tr.PermissionResolvedNS); ok {
		t.Fatal("delta with missing milestone must return ok=false")
	}
	if _, ok := tr.TapToReadyMS(); ok {
		t.Fatal("TapToReadyMS must be unavailable when VisualReadyCueNS is nil")
	}
	if err := tr.ValidateMonotonic(); err != nil {
		t.Fatalf("valid partial trace failed validation: %v", err)
	}

	// Timestamp 0 ns is a real timestamp and distinct from nil.
	zeroTrace := f2.Trace{
		Category:         f2.StartupWarmRepeat,
		UserGestureNS:    f2.Timestamp(0),
		TapFeedbackNS:    f2.Timestamp(0),
		VisualReadyCueNS: f2.Timestamp(50_000_000),
	}
	ms, ok := zeroTrace.TapToReadyMS()
	if !ok || math.Abs(ms-50.0) > 1e-6 {
		t.Fatalf("expected 50ms from t=0 gesture, got %v (ok=%v)", ms, ok)
	}

	// Out-of-order milestones must fail ValidateMonotonic.
	bad := f2.Trace{
		Category:             f2.StartupAlreadyGranted,
		UserGestureNS:        f2.Timestamp(100_000_000),
		FirstInputCallbackNS: f2.Timestamp(90_000_000),
	}
	if err := bad.ValidateMonotonic(); err == nil {
		t.Fatal("expected monotonic validation error when callback precedes user gesture")
	}

	// All 5 startup categories must be enumerated.
	cats := f2.AllStartupCategories()
	if len(cats) != 5 {
		t.Fatalf("expected 5 startup categories, got %d", len(cats))
	}
}

func TestNoPreClickCaptureAndDecoupledOutputMonitor(t *testing.T) {
	ctx := f2.NewAudioContext("ctx-1")
	cfg := f2.DefaultCaptureConfig()
	cfg.Mode = f2.ModeF2
	sess := f2.NewCaptureSession(cfg, ctx)

	if len(sess.AllTracks()) != 0 {
		t.Fatal("pre-click capture detected: tracks created before tap")
	}
	if sess.Cue().Status() != f2.StatusIdle {
		t.Fatalf("expected idle before tap, got %q", sess.Cue().Status())
	}

	// Output monitor takes 2000 ms, network takes 2000 ms; F2 must NOT wait for either.
	delays := f2.StartupDelays{
		PermissionMS:    10,
		AudioContextMS:  15,
		OutputMonitorMS: 2000,
		WorkletMS:       20,
		UnmuteMS:        0,
		FirstFrameMS:    20,
		NetworkDelayMS:  2000,
	}
	if err := sess.Tap(0, delays, true); err != nil {
		t.Fatalf("Tap: %v", err)
	}
	// Synchronous "Starting microphone…" on tap with Cancel usable.
	if sess.Cue().Status() != f2.StatusStartingMic {
		t.Fatalf("expected %q synchronously on tap, got %q", f2.StatusStartingMic, sess.Cue().Status())
	}
	if !sess.Cue().CancelUsable() {
		t.Fatal("Cancel must be usable synchronously on tap")
	}

	// Advance to 80 ms: F2 must have connected graph and be ready once 2 frames arrive,
	// without waiting for the 2000 ms output monitor or 2000 ms network.
	sess.AdvanceStartup(60_000_000, delays, true)
	if sess.Cue().Status() == f2.StatusListening {
		t.Fatal("premature Listening before first verified frames arrived")
	}
	floor := f2.SynthesizeAmbientFloor(960, 48000, 1, 0.0005)
	sess.DeliverFrame(f2.InputFrame{Epoch: sess.Epoch(), TurnID: sess.TurnID(), TimestampNS: 60_000_000, SampleRate: 48000, Samples: floor})
	if sess.Cue().Status() == f2.StatusListening {
		t.Fatal("premature Listening after only 1 frame (handshake requires 2)")
	}
	_, ready := sess.DeliverFrame(f2.InputFrame{Epoch: sess.Epoch(), TurnID: sess.TurnID(), TimestampNS: 80_000_000, SampleRate: 48000, Samples: floor})
	if !ready || sess.Cue().Status() != f2.StatusListening {
		t.Fatalf("expected Listening after 2 verified frames at 80ms (decoupled from 2000ms output monitor), ready=%v status=%q", ready, sess.Cue().Status())
	}
	if sess.PrematureListeningCount() != 0 {
		t.Fatalf("expected 0 premature listening, got %d", sess.PrematureListeningCount())
	}
	// Verify warm module reuse on second turn in same AudioContext.
	sess.CompleteTurn(500_000_000)
	if ctx.ModuleLoadCount != 1 {
		t.Fatalf("expected 1 module load, got %d", ctx.ModuleLoadCount)
	}
	if err := sess.Tap(600_000_000, delays, true); err != nil {
		t.Fatalf("second Tap: %v", err)
	}
	sess.AdvanceStartup(640_000_000, delays, true)
	if ctx.ModuleLoadCount != 1 {
		t.Fatalf("expected module reuse on same AudioContext, got %d loads", ctx.ModuleLoadCount)
	}
}

func TestBaselinePrematureListeningVsF2TruthfulReadiness(t *testing.T) {
	delays := f2.StartupDelays{
		PermissionMS:    50,
		AudioContextMS:  20,
		OutputMonitorMS: 100,
		WorkletMS:       30,
		UnmuteMS:        500,
		FirstFrameMS:    500,
	}

	// Baseline Ada 06 declares Listening at graph connect before frames arrive.
	baseCfg := f2.DefaultCaptureConfig()
	baseCfg.Mode = f2.ModeBaselineAda06
	base := f2.NewCaptureSession(baseCfg, f2.NewAudioContext("base"))
	if err := base.Tap(0, delays, true); err != nil {
		t.Fatalf("base Tap: %v", err)
	}
	base.AdvanceStartup(300_000_000, delays, true)
	if base.PrematureListeningCount() == 0 {
		t.Fatal("expected Baseline Ada 06 to exhibit premature Listening when track unmute / first frame is delayed")
	}

	// F2 stays in Starting microphone… until unmuted and 2 verified frames arrive.
	f2Cfg := f2.DefaultCaptureConfig()
	f2Cfg.Mode = f2.ModeF2
	cand := f2.NewCaptureSession(f2Cfg, f2.NewAudioContext("f2"))
	if err := cand.Tap(0, delays, true); err != nil {
		t.Fatalf("f2 Tap: %v", err)
	}
	cand.AdvanceStartup(300_000_000, delays, true)
	if cand.Cue().Status() == f2.StatusListening || cand.PrematureListeningCount() != 0 {
		t.Fatalf("F2 must not show Listening while track is muted / no frames; status=%q", cand.Cue().Status())
	}
}

func TestSilentRoomVsAllZeroStallAndNoVoiceThreshold(t *testing.T) {
	delays := f2.StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5, FirstFrameMS: 10}

	// 1. All-zero hardware stall must stay in "Starting microphone…" and eventually hit bounded timeout.
	cfgZero := f2.DefaultCaptureConfig()
	cfgZero.StartupTimeoutMS = 500
	cfgZero.ProlongedZeroFrames = 10
	sZero := f2.NewCaptureSession(cfgZero, f2.NewAudioContext("zero"))
	_ = sZero.Tap(0, delays, true)
	sZero.AdvanceStartup(20_000_000, delays, true)
	zeros := make([]float32, 960)
	for i := 0; i < 15; i++ {
		ts := int64(20+i*20) * 1_000_000
		_, ready := sZero.DeliverFrame(f2.InputFrame{Epoch: sZero.Epoch(), TurnID: sZero.TurnID(), TimestampNS: ts, SampleRate: 48000, Samples: zeros})
		if ready {
			t.Fatalf("all-zero frames must NEVER confirm readiness (frame %d)", i)
		}
	}
	if sZero.Cue().Status() != f2.StatusStartingMic {
		t.Fatalf("expected Starting microphone… during zero stall before timeout, got %q", sZero.Cue().Status())
	}
	sZero.AdvanceStartup(600_000_000, delays, true)
	if sZero.Cue().Status() != f2.StatusTimeoutRetry || !sZero.Cue().RetryAvailable() {
		t.Fatalf("expected timeout/retry after bounded wait on zero stall, got status=%q retry=%v", sZero.Cue().Status(), sZero.Cue().RetryAvailable())
	}
	if sZero.LeakedTrackCount() != 0 {
		t.Fatalf("tracks must be released on timeout, leaked=%d", sZero.LeakedTrackCount())
	}

	// 2. Actual silent room (very quiet ambient noise floor, zero voice!) MUST confirm readiness without speaking.
	cfgSilent := f2.DefaultCaptureConfig()
	sSilent := f2.NewCaptureSession(cfgSilent, f2.NewAudioContext("silent"))
	_ = sSilent.Tap(0, delays, true)
	sSilent.AdvanceStartup(20_000_000, delays, true)
	for i := 0; i < 2; i++ {
		ts := int64(20+i*20) * 1_000_000
		room := f2.SynthesizeAmbientFloor(960, 48000, int64(100+i), 0.0002)
		sSilent.DeliverFrame(f2.InputFrame{Epoch: sSilent.Epoch(), TurnID: sSilent.TurnID(), TimestampNS: ts, SampleRate: 48000, Samples: room})
	}
	if !sSilent.IsReady() || sSilent.Cue().Status() != f2.StatusListening {
		t.Fatalf("silent room with quiet ambient floor must confirm readiness without speaking; ready=%v status=%q", sSilent.IsReady(), sSilent.Cue().Status())
	}
}

func TestTurnLimitExcludesSilentStartup(t *testing.T) {
	delays := f2.StartupDelays{PermissionMS: 2000, AudioContextMS: 10, WorkletMS: 10, FirstFrameMS: 20}
	cfg := f2.DefaultCaptureConfig()
	cfg.StartupTimeoutMS = 5000
	cfg.TurnLimitMS = 20000
	s := f2.NewCaptureSession(cfg, f2.NewAudioContext("limit"))
	_ = s.Tap(0, delays, true)
	s.AdvanceStartup(2_020_000_000, delays, true)
	floor := f2.SynthesizeAmbientFloor(960, 48000, 7, 0.0004)
	s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 2_020_000_000, SampleRate: 48000, Samples: floor})
	s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 2_040_000_000, SampleRate: 48000, Samples: floor})
	if !s.IsReady() {
		t.Fatal("expected ready after 2040ms")
	}
	// At 2040 ms, full 20,000 ms turn budget must remain!
	rem := s.TurnLimitRemainingMS(2_040_000_000)
	if math.Abs(rem-20000.0) > 50.0 {
		t.Fatalf("silent startup ate into 20s turn limit: remaining=%.1fms want ~20000ms", rem)
	}
}

func TestLifecycleCleanupLateTrackEpochFencingAndContinuousMode(t *testing.T) {
	delays := f2.StartupDelays{PermissionMS: 100, AudioContextMS: 10, WorkletMS: 10, FirstFrameMS: 10}
	cfg := f2.DefaultCaptureConfig()
	s := f2.NewCaptureSession(cfg, f2.NewAudioContext("life"))
	_ = s.Tap(0, delays, true)
	oldEpoch := s.Epoch()
	oldTurn := s.TurnID()

	// Cancel before permission resolves.
	s.HandleLifecycle(f2.EventCancel, 50_000_000)
	if s.Cue().ReadyTonePlayed() {
		t.Fatal("ready tone must NEVER play on cancel")
	}

	// Permission resolves late after cancel -> must stop late track immediately.
	lateTrack := &f2.MediaTrack{ID: "late-1", Epoch: oldEpoch, Live: true, Enabled: true, Muted: false}
	if !s.DeliverLateTrack(lateTrack, 120_000_000) || !lateTrack.Stopped {
		t.Fatal("late track arriving after cancel must be stopped immediately")
	}

	// Delayed callback from previous epoch must NEVER relight Listening.
	floor := f2.SynthesizeAmbientFloor(960, 48000, 9, 0.0004)
	acc, ready := s.DeliverFrame(f2.InputFrame{Epoch: oldEpoch, TurnID: oldTurn, TimestampNS: 140_000_000, SampleRate: 48000, Samples: floor})
	if acc || ready || s.Cue().Status() == f2.StatusListening {
		t.Fatal("delayed callback from previous turn relit Listening or was accepted")
	}

	// Single turn must stop tracks on CompleteTurn.
	_ = s.Tap(200_000_000, f2.StartupDelays{}, true)
	s.AdvanceStartup(210_000_000, f2.StartupDelays{}, true)
	s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 210_000_000, SampleRate: 48000, Samples: floor})
	s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 230_000_000, SampleRate: 48000, Samples: floor})
	s.CompleteTurn(400_000_000)
	if s.LeakedTrackCount() != 0 {
		t.Fatalf("single turn must stop tracks on completion, leaked=%d", s.LeakedTrackCount())
	}

	// Continuous mode with explicit consent: keeps active-mic indicator, drops between-turn audio immediately.
	contCfg := f2.DefaultCaptureConfig()
	contCfg.ContinuousMode = true
	contCfg.ContinuousConsent = true
	cs := f2.NewCaptureSession(contCfg, f2.NewAudioContext("cont"))
	_ = cs.Tap(0, f2.StartupDelays{}, true)
	cs.AdvanceStartup(10_000_000, f2.StartupDelays{}, true)
	cs.DeliverFrame(f2.InputFrame{Epoch: cs.Epoch(), TurnID: cs.TurnID(), TimestampNS: 10_000_000, SampleRate: 48000, Samples: floor})
	cs.DeliverFrame(f2.InputFrame{Epoch: cs.Epoch(), TurnID: cs.TurnID(), TimestampNS: 30_000_000, SampleRate: 48000, Samples: floor})
	cs.CompleteTurn(200_000_000)
	if !cs.ActiveMicIndicator() {
		t.Fatal("consented continuous mode must keep visible active-mic indicator")
	}
	// Audio arriving between turns must be dropped immediately.
	cs.DeliverFrame(f2.InputFrame{Epoch: cs.Epoch(), TurnID: cs.TurnID(), TimestampNS: 220_000_000, SampleRate: 48000, Samples: floor})
	if cs.BetweenTurnSamplesRetained() != 0 {
		t.Fatalf("continuous mode retained %d between-turn samples, want 0", cs.BetweenTurnSamplesRetained())
	}
	// Hidden tab must release tracks even in continuous mode.
	cs.HandleLifecycle(f2.EventTabHidden, 300_000_000)
	if cs.LeakedTrackCount() != 0 || cs.ActiveMicIndicator() {
		t.Fatalf("tab hide must release tracks and clear active-mic indicator; leaked=%d ind=%v", cs.LeakedTrackCount(), cs.ActiveMicIndicator())
	}

	// Continuous mode WITHOUT consent must NOT keep track open (no automatic always-on mic).
	noConsentCfg := f2.DefaultCaptureConfig()
	noConsentCfg.ContinuousMode = true
	noConsentCfg.ContinuousConsent = false
	ncs := f2.NewCaptureSession(noConsentCfg, f2.NewAudioContext("noconsent"))
	_ = ncs.Tap(0, f2.StartupDelays{}, true)
	ncs.AdvanceStartup(10_000_000, f2.StartupDelays{}, true)
	ncs.DeliverFrame(f2.InputFrame{Epoch: ncs.Epoch(), TurnID: ncs.TurnID(), TimestampNS: 10_000_000, SampleRate: 48000, Samples: floor})
	ncs.DeliverFrame(f2.InputFrame{Epoch: ncs.Epoch(), TurnID: ncs.TurnID(), TimestampNS: 30_000_000, SampleRate: 48000, Samples: floor})
	ncs.CompleteTurn(200_000_000)
	if ncs.LeakedTrackCount() != 0 {
		t.Fatalf("unconsented continuous mode must stop tracks on turn end, leaked=%d", ncs.LeakedTrackCount())
	}
}

func TestReadyCueEchoSafetyAndPreRollPreservation(t *testing.T) {
	cfg := f2.DefaultCaptureConfig()
	// Default must be visual-only.
	if cfg.Cue.ReadyToneEnabled {
		t.Fatal("default cue configuration must be visual-only (ReadyToneEnabled=false)")
	}
	// Enable optional ready tone for echo test.
	cfg.Cue.ReadyToneEnabled = true
	s := f2.NewCaptureSession(cfg, f2.NewAudioContext("cue"))
	_ = s.Tap(0, f2.StartupDelays{}, true)
	s.AdvanceStartup(10_000_000, f2.StartupDelays{}, true)
	floor := f2.SynthesizeAmbientFloor(960, 48000, 3, 0.0003)
	s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 10_000_000, SampleRate: 48000, Samples: floor})
	s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 30_000_000, SampleRate: 48000, Samples: floor})
	if !s.Cue().ReadyTonePlayed() {
		t.Fatal("expected optional ready tone to play after capture is live")
	}

	// Feed ONLY ready tone echo into mic -> must NOT submit turn, appear in ASR, or cancel preview.
	tone := s.Cue().ReadyToneSamples(48000)
	for off, i := 0, 0; off < len(tone); off, i = off+960, i+1 {
		end := off + 960
		if end > len(tone) {
			end = len(tone)
		}
		chunk := make([]float32, 960)
		copy(chunk, tone[off:end])
		s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: int64(50+i*20) * 1_000_000, SampleRate: 48000, Samples: chunk})
	}
	canSubmit, cancelsPreview, word := s.CanSubmitCapturedAudio()
	if canSubmit || cancelsPreview || word != "" {
		t.Fatalf("cue echo alone triggered speech/ASR: submit=%v cancelPreview=%v word=%q", canSubmit, cancelsPreview, word)
	}

	// Now verify speech overlapping/following the tone is NOT blanket-muted and retains pre-roll.
	s2 := f2.NewCaptureSession(cfg, f2.NewAudioContext("cue-speech"))
	_ = s2.Tap(0, f2.StartupDelays{}, true)
	s2.AdvanceStartup(10_000_000, f2.StartupDelays{}, true)
	s2.DeliverFrame(f2.InputFrame{Epoch: s2.Epoch(), TurnID: s2.TurnID(), TimestampNS: 10_000_000, SampleRate: 48000, Samples: floor})
	s2.DeliverFrame(f2.InputFrame{Epoch: s2.Epoch(), TurnID: s2.TurnID(), TimestampNS: 30_000_000, SampleRate: 48000, Samples: floor})
	wordPCM, err := f2.SynthesizeWordPCM("piano", 48000, 0.25)
	if err != nil {
		t.Fatalf("SynthesizeWordPCM: %v", err)
	}
	// Mix tone echo into first part of spoken word (no blanket muting!).
	mixed := make([]float32, len(wordPCM))
	copy(mixed, wordPCM)
	for i := 0; i < len(tone) && i < len(mixed); i++ {
		mixed[i] += tone[i] * 0.5
	}
	for off, i := 0, 0; off < len(mixed); off, i = off+960, i+1 {
		end := off + 960
		if end > len(mixed) {
			end = len(mixed)
		}
		chunk := make([]float32, 960)
		copy(chunk, mixed[off:end])
		s2.DeliverFrame(f2.InputFrame{Epoch: s2.Epoch(), TurnID: s2.TurnID(), TimestampNS: int64(50+i*20) * 1_000_000, SampleRate: 48000, Samples: chunk})
	}
	canSubmit, _, recWord := s2.CanSubmitCapturedAudio()
	if !canSubmit || recWord != "piano" {
		t.Fatalf("speech during/after ready tone must not be blanket-muted: submit=%v word=%q", canSubmit, recWord)
	}
}

func TestRunStudyProofSuiteAndGates(t *testing.T) {
	res, err := f2.RunStudy(20260702)
	if err != nil {
		t.Fatalf("RunStudy failed: %v", err)
	}
	if res.F2Summary.PrematureListeningCount != 0 {
		t.Fatalf("F2 premature listening must be 0, got %d", res.F2Summary.PrematureListeningCount)
	}
	if res.ControlSummary.PrematureListeningCount == 0 {
		t.Fatal("expected Ada 06 control to show premature listening under delayed unmute/first-frame")
	}
	if res.F2Summary.StuckCaptureCount != 0 {
		t.Fatalf("F2 stuck capture must be 0, got %d", res.F2Summary.StuckCaptureCount)
	}
	if res.F2Summary.FirstWordCaptureLoss != 0 {
		t.Fatalf("F2 recoverable first-word capture loss must be 0, got %d", res.F2Summary.FirstWordCaptureLoss)
	}
	if res.NegativeControl.Recoverable {
		t.Fatal("negative control (before first available frame) must NOT be marked recoverable")
	}
	if res.Adversarial.CueInducedSubmissions != 0 || res.Adversarial.CueASRLeaks != 0 || res.Adversarial.CuePreviewCancels != 0 {
		t.Fatalf("cue echo failure: %+v", res.Adversarial)
	}
	if res.Gate.TapToVisualFeedbackP95MS > 100.0 {
		t.Fatalf("tap-to-visual-feedback p95=%.2fms exceeds 100ms gate", res.Gate.TapToVisualFeedbackP95MS)
	}
	if res.Gate.ConfirmedInputToReadyCueP95MS > 100.0 {
		t.Fatalf("confirmed-input-to-ready-cue p95=%.2fms exceeds 100ms gate", res.Gate.ConfirmedInputToReadyCueP95MS)
	}
	if res.Gate.WarmTapToReadyP95MS >= 300.0 {
		t.Fatalf("warm tap-to-ready p95=%.2fms exceeds 300ms target", res.Gate.WarmTapToReadyP95MS)
	}
	if len(res.CategoryMetrics) != 5 {
		t.Fatalf("expected 5 startup categories reported, got %d", len(res.CategoryMetrics))
	}
	if len(res.HardwareChecks) == 0 {
		t.Fatal("expected pending Safari/hardware checks to be reported explicitly")
	}
	for _, hc := range res.HardwareChecks {
		if hc.Status != "pending" {
			t.Fatalf("offline run must mark hardware check %q as pending, got %q", hc.Name, hc.Status)
		}
	}
	if len(res.RollbackInstructions) == 0 {
		t.Fatal("expected rollback instructions")
	}
	// Ensure no private home paths leak into study output.
	rawJSON, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal StudyResult: %v", err)
	}
	if strings.Contains(string(rawJSON), "/home/") || strings.Contains(string(rawJSON), "/Users/") {
		t.Fatalf("study output must not contain machine-specific paths")
	}

	t.Logf("F2 Study Summary (seed=%d): decision=%s control_runs=%d f2_runs=%d control_premature=%d f2_premature=%d control_word_loss=%d f2_word_loss=%d stuck=%d leaked=%d",
		res.Seed, res.Decision, res.ControlSummary.TotalRuns, res.F2Summary.TotalRuns,
		res.ControlSummary.PrematureListeningCount, res.F2Summary.PrematureListeningCount,
		res.ControlSummary.FirstWordCaptureLoss, res.F2Summary.FirstWordCaptureLoss,
		res.F2Summary.StuckCaptureCount, res.F2Summary.LeakedTrackCount)
	t.Logf("Gate Metrics: tap_to_feedback_p50=%.2fms p95=%.2fms | confirmed_to_ready_p50=%.2fms p95=%.2fms | warm_tap_to_ready_p50=%.2fms p95=%.2fms | delay_cells=%d onset_cases=%d",
		res.Gate.TapToVisualFeedbackP50MS, res.Gate.TapToVisualFeedbackP95MS,
		res.Gate.ConfirmedInputToReadyCueP50MS, res.Gate.ConfirmedInputToReadyCueP95MS,
		res.Gate.WarmTapToReadyP50MS, res.Gate.WarmTapToReadyP95MS,
		len(res.DelayMatrix), len(res.OnsetMatrix))
	for _, cat := range f2.AllStartupCategories() {
		cs := res.CategoryMetrics[cat]
		t.Logf("Category %-18s: n=%d ready=%d tap_to_ready_p50=%.2fms p95=%.2fms", cat, cs.Count, cs.ReadyCount, cs.TapToReadyP50MS, cs.TapToReadyP95MS)
	}
}

func TestRemainingFariRefrainsCorpusAgreement(t *testing.T) {
	for _, ready := range []bool{false, true} {
		for _, canceled := range []bool{false, true} {
			for _, denied := range []bool{false, true} {
				for _, epoch := range []bool{false, true} {
					for _, active := range []bool{false, true} {
						want := ready && !canceled && !denied && epoch && active
						gotGo := f2.CanShowListening(ready, canceled, denied, epoch, active)
						gotFari, err := f2policy.CanShowListening(ready, canceled, denied, epoch, active)
						if err != nil || gotGo != want || gotFari != want {
							t.Fatalf("CanShowListening mismatch: go=%v fari=%v want=%v err=%v", gotGo, gotFari, want, err)
						}
					}
				}
			}
		}
	}
	for _, canceled := range []bool{false, true} {
		for _, epoch := range []bool{false, true} {
			for _, active := range []bool{false, true} {
				want := canceled || !epoch || !active
				gotGo := f2.ShouldStopLateTrack(canceled, epoch, active)
				gotFari, err := f2policy.ShouldStopLateTrack(canceled, epoch, active)
				if err != nil || gotGo != want || gotFari != want {
					t.Fatalf("ShouldStopLateTrack mismatch: go=%v fari=%v want=%v err=%v", gotGo, gotFari, want, err)
				}
			}
		}
	}
	for _, zf := range []int{0, 5, 10, 12} {
		for _, hasNZ := range []bool{false, true} {
			want := !hasNZ && zf >= 10
			gotGo := f2.IsProlongedZeroStall(zf, 10, hasNZ)
			gotFari, err := f2policy.IsProlongedZeroStall(uint64(zf), 10, hasNZ)
			if err != nil || gotGo != want || gotFari != want {
				t.Fatalf("IsProlongedZeroStall mismatch: go=%v fari=%v want=%v err=%v", gotGo, gotFari, want, err)
			}
		}
	}
	for _, elapsed := range []int{0, 2999, 3000, 3500} {
		for _, ready := range []bool{false, true} {
			for _, canceled := range []bool{false, true} {
				want := !ready && !canceled && elapsed >= 3000
				gotGo := f2.ShouldTimeoutStartup(elapsed, 3000, ready, canceled)
				gotFari, err := f2policy.ShouldTimeoutStartup(uint64(elapsed), 3000, ready, canceled)
				if err != nil || gotGo != want || gotFari != want {
					t.Fatalf("ShouldTimeoutStartup mismatch: go=%v fari=%v want=%v err=%v", gotGo, gotFari, want, err)
				}
			}
		}
	}
	for _, cont := range []bool{false, true} {
		for _, between := range []bool{false, true} {
			want := cont && between
			gotGo := f2.ShouldDropBetweenTurnAudio(cont, between)
			gotFari, err := f2policy.ShouldDropBetweenTurnAudio(cont, between)
			if err != nil || gotGo != want || gotFari != want {
				t.Fatalf("ShouldDropBetweenTurnAudio mismatch: go=%v fari=%v want=%v err=%v", gotGo, gotFari, want, err)
			}
		}
	}
	for _, delta := range []int64{-50, -1, 0, 1, 100} {
		want := delta >= 0
		gotGo := f2.IsRecoverableOnset(1000+delta, 1000)
		gotFari, err := f2policy.IsRecoverableOnset(delta >= 0)
		if err != nil || gotGo != want || gotFari != want {
			t.Fatalf("IsRecoverableOnset mismatch: go=%v fari=%v want=%v err=%v", gotGo, gotFari, want, err)
		}
	}
}

func TestScriptProcessor44100HandshakeAndNonAdvancingTimestamps(t *testing.T) {
	cfg := f2.DefaultCaptureConfig()
	cfg.Processor = f2.ProcessorScriptProcessor
	cfg.SampleRate = 44100
	s := f2.NewCaptureSession(cfg, f2.NewAudioContext("sp-44100"))
	delays := f2.StartupDelays{PermissionMS: 10, AudioContextMS: 10, WorkletMS: 10}
	if err := s.Tap(0, delays, true); err != nil {
		t.Fatalf("Tap: %v", err)
	}
	s.AdvanceStartup(20_000_000, delays, true)

	frameLen := 44100 * 20 / 1000 // 882 samples
	floor := f2.SynthesizeAmbientFloor(frameLen, 44100, 42, 0.0005)

	// Frame 1 at 20ms.
	_, ready := s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 20_000_000, SampleRate: 44100, Samples: floor})
	if ready {
		t.Fatal("must not confirm ready on frame 1")
	}
	// Duplicate non-advancing timestamp at 20ms must NOT confirm readiness!
	_, ready = s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 20_000_000, SampleRate: 44100, Samples: floor})
	if ready || s.IsReady() {
		t.Fatal("non-advancing input timestamp must not confirm readiness")
	}
	// Advancing timestamp at 40ms confirms readiness and retains samples from frame 1.
	_, ready = s.DeliverFrame(f2.InputFrame{Epoch: s.Epoch(), TurnID: s.TurnID(), TimestampNS: 40_000_000, SampleRate: 44100, Samples: floor})
	if !ready || !s.IsReady() {
		t.Fatal("expected ScriptProcessor 44.1kHz handshake to confirm on second advancing frame")
	}
	if len(s.CapturedSamples()) < 2*frameLen {
		t.Fatalf("expected frames retained from frame 1, got %d samples", len(s.CapturedSamples()))
	}
}

func TestCueMuteControlGentleRampAndAccessibleTransitions(t *testing.T) {
	cfg := f2.DefaultCueConfig()
	cfg.ReadyToneEnabled = true
	cfg.ReadyToneMuted = true
	cc := f2.NewCueController(cfg)

	cc.OnTap(0, 1)
	cc.OnPermissionPending(50_000_000, 1)
	if cc.Status() != f2.StatusPermissionPending || !cc.CancelUsable() {
		t.Fatalf("expected permission pending with cancel usable, got status=%q cancel=%v", cc.Status(), cc.CancelUsable())
	}
	// Capture not live -> ready tone must NOT play even if unmuted.
	cc.SetReadyToneMuted(false)
	_, aud, shown := cc.OnReadyConfirmed(100_000_000, 1, false)
	if !shown || aud != nil || cc.ReadyTonePlayed() {
		t.Fatalf("ready tone must NEVER play when captureLive=false; shown=%v aud=%v played=%v", shown, aud, cc.ReadyTonePlayed())
	}

	// Muted control suppresses ready tone even when enabled and captureLive=true.
	cc.OnTap(200_000_000, 2)
	cc.SetReadyToneMuted(true)
	_, aud, shown = cc.OnReadyConfirmed(250_000_000, 2, true)
	if !shown || aud != nil || cc.ReadyTonePlayed() {
		t.Fatal("muted ready tone must not play")
	}

	// Gentle ramp check: endpoints near zero and peak bounded by ToneAmplitude.
	tone := f2.SynthesizeReadyTone(cfg, 48000)
	if len(tone) == 0 {
		t.Fatal("expected non-empty synthesized tone")
	}
	if math.Abs(float64(tone[0])) > 1e-6 || math.Abs(float64(tone[len(tone)-1])) > 1e-6 {
		t.Fatalf("expected gentle ramp starting/ending at 0, got start=%g end=%g", tone[0], tone[len(tone)-1])
	}
	for _, v := range tone {
		if math.Abs(float64(v)) > float64(cfg.ToneAmplitude)+1e-5 {
			t.Fatalf("tone exceeded quiet amplitude ceiling: %g > %g", v, cfg.ToneAmplitude)
		}
	}

	// Accessible status events must include permission pending and Listening.
	evs := cc.AccessibleEvents()
	hasPending, hasListening := false, false
	for _, ev := range evs {
		if ev.Status == f2.StatusPermissionPending {
			hasPending = true
		}
		if ev.Status == f2.StatusListening {
			hasListening = true
		}
	}
	if !hasPending || !hasListening {
		t.Fatalf("missing accessible status transitions: pending=%v listening=%v", hasPending, hasListening)
	}
}

func TestCompareCapturedToUncutSeparatesCaptureLossFromRecognitionError(t *testing.T) {
	uncut, err := f2.SynthesizeWordPCM("cello", 48000, 0.25)
	if err != nil {
		t.Fatalf("SynthesizeWordPCM: %v", err)
	}
	// Identical PCM -> zero capture loss, zero recognition error.
	cOK := f2.CompareCapturedToUncut("cello", uncut, uncut, 48000, f2.DefaultCueConfig())
	if cOK.CaptureLoss || cOK.RecognitionErrorOnly || !cOK.FirstPhonemeIntact {
		t.Fatalf("expected clean match, got %+v", cOK)
	}

	// Truncate first 40 ms -> capture loss (not recognition error).
	clip40 := uncut[48000*40/1000:]
	cClip := f2.CompareCapturedToUncut("cello", uncut, clip40, 48000, f2.DefaultCueConfig())
	if !cClip.CaptureLoss || cClip.RecognitionErrorOnly || cClip.FirstPhonemeIntact {
		t.Fatalf("expected capture loss on 40ms leading clip, got %+v", cClip)
	}

	// Corrupted uncut input (too faint to recognize even uncut) -> recognition error, NOT capture loss!
	faint, _ := f2.SynthesizeWordPCM("cello", 48000, 0.001)
	cRecErr := f2.CompareCapturedToUncut("cello", faint, faint, 48000, f2.DefaultCueConfig())
	if cRecErr.CaptureLoss || !cRecErr.RecognitionErrorOnly {
		t.Fatalf("expected recognition-error-only on identical faint uncut/captured PCM, got %+v", cRecErr)
	}
}
