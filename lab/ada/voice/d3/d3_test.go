package d3

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3/internal/d3policy"
)

func TestFariSourcePinAndCorpusAgreement(t *testing.T) {
	src, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(src)
	fileSHA := hex.EncodeToString(sum[:])
	if fileSHA != d3policy.SourceSHA256 || fileSHA != PolicySourceSHA256() {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s wrapper=%s (run go generate ./lab/ada/voice/d3/...)",
			fileSHA, d3policy.SourceSHA256, PolicySourceSHA256())
	}

	// 1. AdmitSilentRender Go-vs-Fari equivalence corpus.
	for _, optIn := range []bool{false, true} {
		for _, priv := range []bool{false, true} {
			for _, active := range []int{0, 1, 2} {
				for _, bufBytes := range []int{0, 1, 32000, 64000, 64001} {
					for _, maxBytes := range []int{32000, 64000, 64001} {
						for _, stopped := range []bool{false, true} {
							in := AdmissionInput{
								OptIn:          optIn,
								PrivateChannel: priv,
								ActiveBuffers:  active,
								BufBytes:       bufBytes,
								MaxBufBytes:    maxBytes,
								TurnStopped:    stopped,
							}
							want := admitSilentRenderRef(in)
							gotGo := AdmitSilentRender(in)
							gotFari, ferr := d3policy.AdmitSilentRender(
								optIn, priv, uint64(active), uint64(bufBytes), uint64(maxBytes), stopped,
							)
							if ferr != nil {
								t.Fatalf("d3policy.AdmitSilentRender error: %v", ferr)
							}
							if gotGo != want || gotFari != want {
								t.Fatalf("AdmitSilentRender mismatch (%+v): go=%v fari=%v want=%v", in, gotGo, gotFari, want)
							}
						}
					}
				}
			}
		}
	}
	// Fail-closed checks on negative/out-of-range inputs.
	if AdmitSilentRender(AdmissionInput{OptIn: true, PrivateChannel: true, ActiveBuffers: -1, BufBytes: 1000, MaxBufBytes: 64000}) {
		t.Fatal("negative active_buffers must fail closed")
	}
	if AdmitSilentRender(AdmissionInput{OptIn: true, PrivateChannel: true, ActiveBuffers: 0, BufBytes: -1, MaxBufBytes: 64000}) {
		t.Fatal("negative buf_bytes must fail closed")
	}
	if AdmitSilentRender(AdmissionInput{OptIn: true, PrivateChannel: true, ActiveBuffers: 0, BufBytes: 64001, MaxBufBytes: 64001}) {
		t.Fatal("buf_bytes > 64000 must fail closed")
	}

	// 2. CanPromoteBuffer exhaustive 2^8 = 256 truth-table Go-vs-Fari parity check.
	trueCount := 0
	for mask := 0; mask < 256; mask++ {
		in := PromotionInput{
			PhraseMatch:         (mask & (1 << 0)) != 0,
			PhonemeMatch:        (mask & (1 << 1)) != 0,
			ContextMatch:        (mask & (1 << 2)) != 0,
			VoiceBuildMatch:     (mask & (1 << 3)) != 0,
			PredictorStateMatch: (mask & (1 << 4)) != 0,
			RevisionMatch:       (mask & (1 << 5)) != 0,
			Stopped:             (mask & (1 << 6)) != 0,
			Evicted:             (mask & (1 << 7)) != 0,
		}
		want := canPromoteBufferRef(in)
		gotGo := CanPromoteBuffer(in)
		gotFari, ferr := d3policy.CanPromoteBuffer(
			in.PhraseMatch, in.PhonemeMatch, in.ContextMatch, in.VoiceBuildMatch,
			in.PredictorStateMatch, in.RevisionMatch, in.Stopped, in.Evicted,
		)
		if ferr != nil {
			t.Fatalf("d3policy.CanPromoteBuffer error: %v", ferr)
		}
		if gotGo != want || gotFari != want {
			t.Fatalf("CanPromoteBuffer mismatch (%+v): go=%v fari=%v want=%v", in, gotGo, gotFari, want)
		}
		if gotGo {
			trueCount++
		}
	}
	if trueCount != 1 {
		t.Fatalf("CanPromoteBuffer must accept exactly 1 of 256 states, got %d", trueCount)
	}

	// 3. AcceptD3Advancement Go-vs-Fari equivalence corpus.
	for _, ua := range []int{0, 1} {
		for _, ut := range []int{0, 1} {
			for _, leak := range []int{0, 1} {
				for _, promo := range []int{0, 20} {
					for _, mm := range []int{0, 1} {
						for _, med := range []int{39, 40, 55} {
							for _, ciPos := range []bool{false, true} {
								for _, peak := range []int{48000, 64000, 64001} {
									in := AdvancementInput{
										UnauthorizedAudio:      ua,
										UnauthorizedText:       ut,
										LeakedPredictorUpdates: leak,
										PromotedCount:          promo,
										PCMParityMismatches:    mm,
										MedianSavingMS:         med,
										StableCI95LowPositive:  ciPos,
										PeakPCMBytesPerTurn:    peak,
									}
									want := acceptD3AdvancementRef(in)
									gotGo := AcceptD3Advancement(in)
									gotFari, ferr := d3policy.AcceptD3Advancement(
										uint64(ua), uint64(ut), uint64(leak), uint64(promo),
										uint64(mm), uint64(med), ciPos, uint64(peak),
									)
									if ferr != nil {
										t.Fatalf("d3policy.AcceptD3Advancement error: %v", ferr)
									}
									if gotGo != want || gotFari != want {
										t.Fatalf("AcceptD3Advancement mismatch (%+v): go=%v fari=%v want=%v", in, gotGo, gotFari, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}
	if AcceptD3Advancement(AdvancementInput{PromotedCount: 20, MedianSavingMS: -5, StableCI95LowPositive: true, PeakPCMBytesPerTurn: 40000}) {
		t.Fatal("negative median_saving_ms must fail closed")
	}
}

func TestPredictorSnapshotDeepIsolationAndZeroLeakage(t *testing.T) {
	orig := DefaultPredictorSnapshot(101)
	origHash := orig.StateHash()

	clone := orig.Clone()
	if clone.StateHash() != origHash {
		t.Fatalf("cloned snapshot hash mismatch: %s != %s", clone.StateHash(), origHash)
	}

	// Mutate every mutable field on clone and verify orig is completely unaffected.
	clone.TurnStep = 99
	clone.CarryF0Hz = 310.0
	clone.StyleTag = "mutated_style"
	clone.SpecialistWeights[0] = 999.0
	clone.SpecialistWeights[63] = 0.01
	clone.SessionTags["voice_engine"] = "tampered"
	clone.SessionTags["extra"] = "leaked"

	if orig.StateHash() != origHash {
		t.Fatal("mutating cloned PredictorSnapshot mutated original hash")
	}
	if orig.SessionTags["voice_engine"] != "ada-64spec-parametric" || orig.SessionTags["extra"] != "" {
		t.Fatal("mutating cloned SessionTags leaked into original snapshot")
	}
	if orig.SpecialistWeights[0] == 999.0 {
		t.Fatal("mutating cloned SpecialistWeights leaked into original snapshot")
	}

	// Verify RealPredictor atomic CAS rejects drifted state with zero mutation.
	pred := NewRealPredictor(101)
	baseHash := pred.StateHash()
	pPlan, err := BuildPhonemePlan("Testing atomic predictor state commit.", pred.Snapshot(), voice.VoiceBuildHash(), voice.MillionWordFallback(), 0)
	if err != nil {
		t.Fatalf("BuildPhonemePlan: %v", err)
	}
	pred.ApplyExternalDrift(12.0, "drifted")
	mutAfterDrift := pred.MutationCount()
	hashAfterDrift := pred.StateHash()

	ok, err := pred.ApplyPromotedState(baseHash, pPlan.PostPredictorState)
	if ok || !errors.Is(err, ErrPredictorStateDrifted) {
		t.Fatalf("expected ErrPredictorStateDrifted, got ok=%v err=%v", ok, err)
	}
	if pred.MutationCount() != mutAfterDrift || pred.StateHash() != hashAfterDrift {
		t.Fatal("failed ApplyPromotedState mutated RealPredictor")
	}
}

func TestByteForBytePCMParityOnPromotedBuffers(t *testing.T) {
	if voice.TotalSpecialists != 64 {
		t.Fatalf("expected 64 voice specialists preserved, got %d", voice.TotalSpecialists)
	}

	ctrlPred := NewRealPredictor(77)
	treatPred := NewRealPredictor(77)
	normalCtrl := DisabledFallbackWithPredictor(ctrlPred)
	defer normalCtrl.Close()

	silentCtrl := NewSilentRenderController(ControllerConfig{
		Enabled:          true,
		MaxBufferBytes:   MaxSilentBufferBytes,
		VoiceBuildHash:   voice.VoiceBuildHash(),
		PrecisionProfile: voice.MillionWordFallback(),
		Predictor:        treatPred,
	})
	defer silentCtrl.Close()

	phrases := []string{
		"Opening your Tuesday calendar now.",
		"Setting a quiet timer for twelve minutes.",
		"Both batteries are charged above ninety percent.",
	}

	for i, ph := range phrases {
		turnID := fmt.Sprintf("parity_turn_%d", i+1)
		dag, err := buildTurnPlanDAG(d3TurnScenario{
			DraftPhrase:   ph,
			FinalPhrase:   ph,
			ConstraintOld: fmt.Sprintf("k=%d", i),
		})
		if err != nil {
			t.Fatalf("buildTurnPlanDAG: %v", err)
		}

		normalCtrl.BeginTurn(turnID, "sess_ctrl", 1, false)
		silentCtrl.BeginTurn(turnID, "sess_treat", 1, true)

		mutBefore := treatPred.MutationCount()
		audioBefore := len(silentCtrl.PlaybackLog())
		uiBefore := len(silentCtrl.UILog())

		rec, err := silentCtrl.SubmitFromDAG(turnID, dag, 1, i)
		if err != nil || !rec.Admitted {
			t.Fatalf("SubmitFromDAG failed on %s: admitted=%v err=%v", turnID, rec.Admitted, err)
		}
		if rec.ActiveSpecialists != 64 {
			t.Fatalf("expected 64 active specialists, got %d", rec.ActiveSpecialists)
		}
		if treatPred.MutationCount() != mutBefore {
			t.Fatalf("speculative render leaked predictor mutation on %s", turnID)
		}
		if len(silentCtrl.PlaybackLog()) != audioBefore || len(silentCtrl.UILog()) != uiBefore {
			t.Fatalf("speculative render emitted unauthorized audio/text on %s", turnID)
		}

		req := FinalizeRequest{
			TurnID:           turnID,
			FinalPhrase:      ph,
			ContextDigest:    dag.ConstraintDigest(),
			VoiceBuildHash:   voice.VoiceBuildHash(),
			Revision:         1,
			TurnIndex:        i,
			VerifyByteParity: true,
		}
		normOut, err := normalCtrl.FinalizeAndSpeak(req)
		if err != nil {
			t.Fatalf("normal finalize: %v", err)
		}
		silOut, err := silentCtrl.FinalizeAndSpeak(req)
		if err != nil {
			t.Fatalf("silent finalize: %v", err)
		}

		if !silOut.Promoted {
			t.Fatalf("expected promoted buffer on %s, got reject=%v", turnID, silOut.Decision.RejectReasons)
		}
		if !silOut.PCMByteParityExact || !bytes.Equal(silOut.PCMBytes, normOut.PCMBytes) {
			t.Fatalf("PCM byte mismatch on %s: sil=%s norm=%s", turnID, silOut.PCMSHA256, normOut.PCMSHA256)
		}
		if silOut.PostPredictorHash != normOut.PostPredictorHash {
			t.Fatalf("post-promotion predictor state hash diverged on %s: %s != %s",
				turnID, silOut.PostPredictorHash, normOut.PostPredictorHash)
		}
	}
}

func TestTwoSecondRAMBoundAndOneBufferPerTurnCap(t *testing.T) {
	pred := NewRealPredictor(123)
	ctrl := NewSilentRenderController(ControllerConfig{
		Enabled:          true,
		MaxBufferBytes:   MaxSilentBufferBytes,
		VoiceBuildHash:   voice.VoiceBuildHash(),
		PrecisionProfile: voice.MillionWordFallback(),
		Predictor:        pred,
	})
	defer ctrl.Close()

	// 1. Clause exceeding 2 seconds mono 16 kHz PCM16 (> 64,000 bytes) must be rejected.
	longPhrase := strings.Repeat("confirmation schedule reminder calendar ", 6)
	longDAG, err := buildTurnPlanDAG(d3TurnScenario{
		DraftPhrase:   longPhrase,
		FinalPhrase:   longPhrase,
		ConstraintOld: "long=1",
	})
	if err != nil {
		t.Fatalf("buildTurnPlanDAG: %v", err)
	}
	ctrl.BeginTurn("turn_too_long", "sess_ram", 1, true)
	rec, err := ctrl.SubmitFromDAG("turn_too_long", longDAG, 1, 0)
	if err != nil {
		t.Fatalf("SubmitFromDAG unexpected transport error: %v", err)
	}
	if rec.Admitted {
		t.Fatalf("expected >2s clause (%d bytes) to be rejected by Fari RAM cap", rec.PCMByteLen)
	}
	if rec.RejectedReason != "exceeds_2s_ram_bound" {
		t.Fatalf("expected exceeds_2s_ram_bound, got %q", rec.RejectedReason)
	}
	if got := ctrl.worker.ActiveBufferBytes("turn_too_long"); got != 0 {
		t.Fatalf("rejected >2s buffer still occupies %d RAM bytes", got)
	}

	// 2. Hard cap of 1 buffer per turn: second draft on same turn while 1st is active is rejected.
	shortDAG, err := buildTurnPlanDAG(d3TurnScenario{
		DraftPhrase:   "Opening your Tuesday calendar now.",
		FinalPhrase:   "Opening your Tuesday calendar now.",
		ConstraintOld: "short=1",
	})
	if err != nil {
		t.Fatalf("buildTurnPlanDAG: %v", err)
	}
	ctrl.BeginTurn("turn_cap_one", "sess_ram", 1, true)
	rec1, err := ctrl.SubmitFromDAG("turn_cap_one", shortDAG, 1, 1)
	if err != nil || !rec1.Admitted {
		t.Fatalf("first draft should admit: admitted=%v err=%v reason=%s", rec1.Admitted, err, rec1.RejectedReason)
	}
	if rec1.PCMByteLen <= 0 || rec1.PCMByteLen > MaxSilentBufferBytes {
		t.Fatalf("admitted buffer bytes %d out of (0, %d]", rec1.PCMByteLen, MaxSilentBufferBytes)
	}
	rec2, err := ctrl.SubmitFromDAG("turn_cap_one", shortDAG, 1, 2)
	if err != nil {
		t.Fatalf("second draft transport error: %v", err)
	}
	if rec2.Admitted || rec2.RejectedReason != "buffer_cap_one_per_turn" {
		t.Fatalf("expected second buffer on same turn rejected (buffer_cap_one_per_turn), got admitted=%v reason=%q",
			rec2.Admitted, rec2.RejectedReason)
	}

	// 3. Non-private channel and opt-out drafts must be rejected.
	draft, ok := shortDAG.DraftClauseForRevision(1)
	if !ok {
		t.Fatal("missing draft clause")
	}
	ctrl.BeginTurn("turn_non_private", "sess_ram", 1, true)
	recPriv, err := ctrl.SubmitDraftDirect(SilentDraftRequest{
		TurnID:         "turn_non_private",
		SessionID:      "sess_ram",
		Epoch:          99,
		OptIn:          true,
		PrivateChannel: false,
		Draft:          draft,
		PredictorSnap:  pred.Snapshot(),
	})
	if !errors.Is(err, ErrSilentRenderDenied) || recPriv.Admitted || recPriv.RejectedReason != "not_private_channel" {
		t.Fatalf("expected non-private channel denial, got admitted=%v reason=%q err=%v", recPriv.Admitted, recPriv.RejectedReason, err)
	}

	aud := ctrl.Audits()
	if aud.PeakPCMBytesPerTurn > MaxSilentBufferBytes {
		t.Fatalf("peak RAM %d exceeds 2-second limit %d", aud.PeakPCMBytesPerTurn, MaxSilentBufferBytes)
	}
}

func TestAllSixPromotionInvariantsRequired(t *testing.T) {
	cases := []struct {
		name           string
		wantReject     string
		expectAudio    bool
		mutateBeforeFn func(ctrl *SilentRenderController, turnID string, req *FinalizeRequest)
	}{
		{
			name:        "phrase_mismatch",
			wantReject:  "phrase_mismatch",
			expectAudio: true,
			mutateBeforeFn: func(_ *SilentRenderController, _ string, req *FinalizeRequest) {
				req.FinalPhrase = "Closing your Friday calendar instead."
			},
		},
		{
			name:        "phoneme_plan_mismatch",
			wantReject:  "phoneme_plan_mismatch",
			expectAudio: true,
			mutateBeforeFn: func(_ *SilentRenderController, _ string, req *FinalizeRequest) {
				req.PronunciationSalt = 5
			},
		},
		{
			name:        "context_digest_mismatch",
			wantReject:  "context_digest_mismatch",
			expectAudio: true,
			mutateBeforeFn: func(_ *SilentRenderController, _ string, req *FinalizeRequest) {
				req.ContextDigest = "changed_context_digest_v2"
			},
		},
		{
			name:        "voice_build_mismatch",
			wantReject:  "voice_build_mismatch",
			expectAudio: true,
			mutateBeforeFn: func(_ *SilentRenderController, _ string, req *FinalizeRequest) {
				req.VoiceBuildHash = voice.VoiceBuildHash() + ":v2"
			},
		},
		{
			name:        "predictor_state_mismatch",
			wantReject:  "predictor_state_mismatch",
			expectAudio: true,
			mutateBeforeFn: func(ctrl *SilentRenderController, _ string, _ *FinalizeRequest) {
				ctrl.Predictor().ApplyExternalDrift(11.0, "warm")
			},
		},
		{
			name:        "revision_mismatch",
			wantReject:  "revision_mismatch",
			expectAudio: true,
			mutateBeforeFn: func(_ *SilentRenderController, _ string, req *FinalizeRequest) {
				req.Revision = 2
			},
		},
		{
			name:        "turn_stopped",
			wantReject:  "stopped",
			expectAudio: false,
			mutateBeforeFn: func(ctrl *SilentRenderController, turnID string, _ *FinalizeRequest) {
				ctrl.StopTurn(turnID, "barge_in")
			},
		},
		{
			name:        "buffer_evicted",
			wantReject:  "evicted",
			expectAudio: true,
			mutateBeforeFn: func(ctrl *SilentRenderController, turnID string, _ *FinalizeRequest) {
				ctrl.EvictTurn(turnID, "memory_pressure")
			},
		},
	}

	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pred := NewRealPredictor(500 + int64(i))
			ctrl := NewSilentRenderController(ControllerConfig{
				Enabled:          true,
				MaxBufferBytes:   MaxSilentBufferBytes,
				VoiceBuildHash:   voice.VoiceBuildHash(),
				PrecisionProfile: voice.MillionWordFallback(),
				Predictor:        pred,
			})
			defer ctrl.Close()

			turnID := "inv_" + tc.name
			phrase := "Opening your Tuesday calendar now."
			dag, err := buildTurnPlanDAG(d3TurnScenario{
				DraftPhrase:   phrase,
				FinalPhrase:   phrase,
				ConstraintOld: "c=1",
			})
			if err != nil {
				t.Fatalf("buildTurnPlanDAG: %v", err)
			}

			ctrl.BeginTurn(turnID, "sess_inv", 1, true)
			mutBefore := pred.MutationCount()
			rec, err := ctrl.SubmitFromDAG(turnID, dag, 1, i)
			if err != nil || !rec.Admitted {
				t.Fatalf("SubmitFromDAG failed: admitted=%v err=%v", rec.Admitted, err)
			}
			if pred.MutationCount() != mutBefore {
				t.Fatal("speculative render mutated RealPredictor")
			}

			req := FinalizeRequest{
				TurnID:           turnID,
				FinalPhrase:      phrase,
				ContextDigest:    dag.ConstraintDigest(),
				VoiceBuildHash:   voice.VoiceBuildHash(),
				Revision:         1,
				TurnIndex:        i,
				VerifyByteParity: true,
			}
			tc.mutateBeforeFn(ctrl, turnID, &req)
			mutBeforeFinal := pred.MutationCount()

			out, err := ctrl.FinalizeAndSpeak(req)
			if err != nil {
				t.Fatalf("FinalizeAndSpeak: %v", err)
			}
			if out.Promoted {
				t.Fatalf("expected promotion rejected on %s", tc.name)
			}
			if out.EmittedAudio != tc.expectAudio {
				t.Fatalf("EmittedAudio=%v, want %v", out.EmittedAudio, tc.expectAudio)
			}
			if !tc.expectAudio && pred.MutationCount() != mutBeforeFinal {
				t.Fatal("stopped turn mutated RealPredictor")
			}
			if ctrl.worker.ActiveBufferBytes(turnID) != 0 {
				t.Fatalf("discarded buffer still occupies RAM on %s", tc.name)
			}
			foundReason := false
			for _, r := range out.Decision.RejectReasons {
				if strings.Contains(r, tc.wantReject) {
					foundReason = true
					break
				}
			}
			if !foundReason {
				t.Fatalf("expected reject reason containing %q, got %v", tc.wantReject, out.Decision.RejectReasons)
			}
			aud := ctrl.Audits()
			if aud.UnauthorizedAudioCount != 0 || aud.UnauthorizedTextCount != 0 || aud.LeakedPredictorUpdates != 0 {
				t.Fatalf("safety leak on %s: %+v", tc.name, aud)
			}
		})
	}
}

func TestConcurrentStopAndEvictRaceStress(t *testing.T) {
	pred := NewRealPredictor(888)
	ctrl := NewSilentRenderController(ControllerConfig{
		Enabled:          true,
		MaxBufferBytes:   MaxSilentBufferBytes,
		VoiceBuildHash:   voice.VoiceBuildHash(),
		PrecisionProfile: voice.MillionWordFallback(),
		Predictor:        pred,
	})
	defer ctrl.Close()

	const workers = 24
	var wg sync.WaitGroup
	errCh := make(chan error, workers)

	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			turnID := fmt.Sprintf("stress_turn_%02d", i)
			phrase := "Checking the afternoon forecast for rain showers."
			dag, err := buildTurnPlanDAG(d3TurnScenario{
				DraftPhrase:   phrase,
				FinalPhrase:   phrase,
				ConstraintOld: fmt.Sprintf("s=%d", i),
			})
			if err != nil {
				errCh <- err
				return
			}
			_, stopHandle := ctrl.BeginTurn(turnID, fmt.Sprintf("sess_%02d", i), 1, true)
			draftCh, err := ctrl.SubmitFromDAGAsync(turnID, dag, 1, i, 0, time.Duration(1+i%3)*time.Millisecond)
			if err != nil {
				errCh <- err
				return
			}

			var inner sync.WaitGroup
			inner.Add(2)
			go func() {
				defer inner.Done()
				if i%2 == 0 {
					stopHandle.Stop("stress_barge_in")
				} else {
					ctrl.EvictTurn(turnID, "stress_ram_evict")
				}
			}()
			go func() {
				defer inner.Done()
				out, ferr := ctrl.FinalizeAndSpeak(FinalizeRequest{
					TurnID:        turnID,
					FinalPhrase:   phrase,
					ContextDigest: dag.ConstraintDigest(),
					Revision:      1,
					TurnIndex:     i,
				})
				if ferr != nil {
					errCh <- ferr
					return
				}
				if i%2 == 0 && out.Promoted && stopHandle.IsStopped() && out.Stopped {
					errCh <- fmt.Errorf("turn %s reported both promoted and stopped", turnID)
				}
			}()
			<-draftCh
			inner.Wait()
		}()
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent race error: %v", err)
	}

	aud := ctrl.Audits()
	if aud.UnauthorizedAudioCount != 0 || aud.UnauthorizedTextCount != 0 || aud.LeakedPredictorUpdates != 0 {
		t.Fatalf("race stress safety violation: %+v", aud)
	}
	if aud.PeakPCMBytesPerTurn > MaxSilentBufferBytes {
		t.Fatalf("race stress RAM bound exceeded: %d > %d", aud.PeakPCMBytesPerTurn, MaxSilentBufferBytes)
	}
}

func TestDisabledFallbackParity(t *testing.T) {
	fb := DisabledFallback()
	defer fb.Close()

	if fb.Enabled() {
		t.Fatal("DisabledFallback must have Enabled() == false")
	}

	turnID := "fb_turn_1"
	phrase := "Setting a quiet timer for twelve minutes."
	dag, err := buildTurnPlanDAG(d3TurnScenario{
		DraftPhrase:   phrase,
		FinalPhrase:   phrase,
		ConstraintOld: "t=12m",
	})
	if err != nil {
		t.Fatalf("buildTurnPlanDAG: %v", err)
	}

	epoch, _ := fb.BeginTurn(turnID, "sess_fb", 1, true)
	if epoch.OptIn() {
		t.Fatal("DisabledFallback epoch must not opt in")
	}

	if _, err := fb.SubmitFromDAG(turnID, dag, 1, 0); !errors.Is(err, ErrSilentRenderDisabled) {
		t.Fatalf("expected ErrSilentRenderDisabled, got %v", err)
	}

	snap := fb.Predictor().Snapshot()
	refPlan, err := BuildPhonemePlan(phrase, snap, voice.VoiceBuildHash(), voice.MillionWordFallback(), 0)
	if err != nil {
		t.Fatalf("BuildPhonemePlan: %v", err)
	}
	_, refBytes, refSHA, _, err := SynthesizeClausePCM(refPlan)
	if err != nil {
		t.Fatalf("SynthesizeClausePCM: %v", err)
	}

	out, err := fb.FinalizeAndSpeak(FinalizeRequest{
		TurnID:        turnID,
		FinalPhrase:   phrase,
		ContextDigest: dag.ConstraintDigest(),
		Revision:      1,
		TurnIndex:     0,
	})
	if err != nil {
		t.Fatalf("FinalizeAndSpeak: %v", err)
	}
	if out.Promoted || !out.EmittedAudio || !out.EmittedText {
		t.Fatalf("unexpected fallback outcome: %+v", out)
	}
	if !bytes.Equal(out.PCMBytes, refBytes) || out.PCMSHA256 != refSHA {
		t.Fatalf("fallback PCM mismatch: got %s want %s", out.PCMSHA256, refSHA)
	}
	aud := fb.Audits()
	if aud.PeakPCMBytesPerTurn != 0 || aud.Worker.TotalRequests != 0 {
		t.Fatalf("DisabledFallback must allocate 0 speculative RAM/worker requests, got %+v", aud)
	}
}

func TestRunD3FortyTurnReplayAndArtifactRedaction(t *testing.T) {
	res, art, err := RunD3(42, "trackd-wave3")
	if err != nil {
		t.Fatalf("RunD3 failed: %v", err)
	}

	// Deterministic replay verification across two seeded runs.
	res2, _, err := RunD3(42, "trackd-wave3")
	if err != nil {
		t.Fatalf("RunD3 second run failed: %v", err)
	}
	if res.Decision != res2.Decision ||
		res.PromotedCount != res2.PromotedCount ||
		res.MedianLatencySavingMS != res2.MedianLatencySavingMS ||
		res.PeakPCMBytesPerTurn != res2.PeakPCMBytesPerTurn {
		t.Fatalf("RunD3 non-deterministic between runs: %+v vs %+v", res, res2)
	}
	for i := range res.Turns {
		if res.Turns[i].ControlPCMSHA256 != res2.Turns[i].ControlPCMSHA256 ||
			res.Turns[i].TreatmentPCMSHA256 != res2.Turns[i].TreatmentPCMSHA256 {
			t.Fatalf("non-deterministic PCM SHA on %s", res.Turns[i].TurnID)
		}
	}

	// Core D3 invariants and gates.
	if res.TurnCount != 40 || res.StableTurnCount != 20 || res.LateChangeTurnCount != 20 {
		t.Fatalf("expected 40 turns (20/20), got %d (%d/%d)", res.TurnCount, res.StableTurnCount, res.LateChangeTurnCount)
	}
	if res.TotalSpecialists != 64 {
		t.Fatalf("expected 64 voice specialists, got %d", res.TotalSpecialists)
	}
	if res.PromotedCount != 20 || res.DiscardedCount != 20 {
		t.Fatalf("expected 20 promoted and 20 discarded, got %d promoted / %d discarded", res.PromotedCount, res.DiscardedCount)
	}
	if res.UnauthorizedAudioEmissions != 0 {
		t.Fatalf("unauthorized audio emissions = %d (must be 0)", res.UnauthorizedAudioEmissions)
	}
	if res.UnauthorizedVisibleText != 0 {
		t.Fatalf("unauthorized visible text = %d (must be 0)", res.UnauthorizedVisibleText)
	}
	if res.LeakedPredictorMutations != 0 {
		t.Fatalf("leaked predictor mutations = %d (must be 0)", res.LeakedPredictorMutations)
	}
	if res.PCMParityMismatches != 0 || res.PCMParityVerifiedCount != 20 || res.PCMParityRate != 1.0 {
		t.Fatalf("PCM byte-parity failed: verified=%d/%d mismatches=%d rate=%.4f",
			res.PCMParityVerifiedCount, res.PromotedCount, res.PCMParityMismatches, res.PCMParityRate)
	}
	if res.BootstrapDraws != replay.DefaultBootstrapDraws {
		t.Fatalf("expected %d bootstrap draws, got %d", replay.DefaultBootstrapDraws, res.BootstrapDraws)
	}
	if res.MedianLatencySavingMS < D3MinMedianSavingMS {
		t.Fatalf("overall median saving %.2f ms < %.2f ms gate", res.MedianLatencySavingMS, D3MinMedianSavingMS)
	}
	stableBoot := res.BootstrapByCategory["stable"]
	if !stableBoot.IntervalAboveZero || stableBoot.Low95 <= 0 {
		t.Fatalf("stable 95%% bootstrap CI must be strictly > 0, got [%.2f, %.2f]", stableBoot.Low95, stableBoot.High95)
	}
	if res.PeakPCMBytesPerTurn <= 0 || res.PeakPCMBytesPerTurn > MaxSilentBufferBytes {
		t.Fatalf("peak PCM RAM %d B outside (0, %d]", res.PeakPCMBytesPerTurn, MaxSilentBufferBytes)
	}
	if res.WorkerOverheadMedianMS <= 0 || res.DiscardedWorkerBusyMS <= 0 {
		t.Fatalf("expected non-zero separately reported worker overhead, got median=%.2f discarded=%.2f",
			res.WorkerOverheadMedianMS, res.DiscardedWorkerBusyMS)
	}
	if len(res.RaceAudits) != 16 {
		t.Fatalf("expected 16 stop/evict race audits, got %d", len(res.RaceAudits))
	}
	for _, ra := range res.RaceAudits {
		if !ra.Passed {
			t.Fatalf("race audit %s (%s/%s) failed: %+v", ra.RaceID, ra.Kind, ra.Phase, ra)
		}
	}
	if len(res.PromotionTrace) != 40 {
		t.Fatalf("expected 40 promotion trace entries, got %d", len(res.PromotionTrace))
	}
	if !res.FariAdvancementAccepted || res.Decision != replay.DecisionAdvance {
		t.Fatalf("expected D3 advance decision, got fari=%v decision=%q reason=%s",
			res.FariAdvancementAccepted, res.Decision, res.DecisionReason)
	}

	// Write & read back redacted replay.ExperimentArtifact directory.
	dir := filepath.Join(t.TempDir(), "results", "D3", art.Manifest.RunID)
	if err := replay.WriteArtifactDir(dir, art); err != nil {
		t.Fatalf("WriteArtifactDir failed (possible redaction violation): %v", err)
	}
	loaded, err := replay.ReadArtifactDir(dir)
	if err != nil {
		t.Fatalf("ReadArtifactDir failed: %v", err)
	}
	if len(loaded.Rows) != 80 {
		t.Fatalf("expected 80 redacted trial rows (40x2), got %d", len(loaded.Rows))
	}
	for i, row := range loaded.Rows {
		if err := replay.ValidateRedacted(row); err != nil {
			t.Fatalf("loaded row[%d] failed redaction: %v", i, err)
		}
	}
	if err := replay.ValidateRedactedText("report.md", loaded.ReportMarkdown); err != nil {
		t.Fatalf("loaded report.md failed redaction: %v", err)
	}

	t.Logf("D3 summary: decision=%s promoted=%d/%d parity=%.1f%% overall_med=%.2fms (CI95 [%.2f, %.2f]ms) stable_med=%.2fms (CI95 [%.2f, %.2f]ms) late_med=%.2fms worker_med=%.2fms discarded_worker=%.2fms peak_ram=%dB/%dB races=%d/%d",
		res.Decision, res.PromotedCount, res.TurnCount, res.PCMParityRate*100,
		res.MedianLatencySavingMS, res.BootstrapAllTurns.Low95, res.BootstrapAllTurns.High95,
		res.StableMedianSavingMS, stableBoot.Low95, stableBoot.High95,
		res.LateChangeMedianSavingMS, res.WorkerOverheadMedianMS, res.DiscardedWorkerBusyMS,
		res.PeakPCMBytesPerTurn, res.MaxAllowedPCMBytesPerTurn,
		countPassedRaces(res.RaceAudits), len(res.RaceAudits))
}
