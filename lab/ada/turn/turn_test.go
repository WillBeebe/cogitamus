package turn

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/f1"
	"github.com/WillBeebe/cogitamus/lab/ada/f2"
)

func intPtr(v int) *int { return &v }

func TestPolicyFariSHA256AndEquivalence(t *testing.T) {
	raw, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(raw)
	gotSHA := hex.EncodeToString(sum[:])
	if gotSHA != PolicySourceSHA256() {
		t.Fatalf("policy.fari SHA-256 mismatch: file=%s generated=%s (re-run go generate)", gotSHA, PolicySourceSHA256())
	}

	// 1. AdmitPreview equivalence across boolean matrix + boundary counts.
	counts := []int{-1, 0, 1, 2, 3, maxPolicyCount, maxPolicyCount + 1}
	bools := []bool{false, true}
	for _, specEnabled := range bools {
		for _, active := range []int{-1, 0, 1, 2, maxPolicyCount + 1} {
			for _, maxD := range []int{-1, 0, 1, 2} {
				for _, att := range []int{-1, 0, 1, 2} {
					for _, maxA := range []int{0, 2} {
						for _, pend := range bools {
							for _, fenced := range bools {
								for _, exp := range bools {
									for _, wavOK := range bools {
										got := AdmitPreview(specEnabled, active, maxD, att, maxA, pend, fenced, exp, wavOK)
										want := admitPreviewRef(specEnabled, active, maxD, att, maxA, pend, fenced, exp, wavOK)
										if got != want {
											t.Fatalf("AdmitPreview mismatch (%v,%d,%d,%d,%d,%v,%v,%v,%v): got %v want %v",
												specEnabled, active, maxD, att, maxA, pend, fenced, exp, wavOK, got, want)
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

	// 2. CanPromote exhaustive truth table (all 2^10 = 1024 cases).
	for mask := 0; mask < (1 << 10); mask++ {
		b := func(bit uint) bool { return (mask & (1 << bit)) != 0 }
		got := CanPromote(b(0), b(1), b(2), b(3), b(4), b(5), b(6), b(7), b(8), b(9))
		want := canPromoteRef(b(0), b(1), b(2), b(3), b(4), b(5), b(6), b(7), b(8), b(9))
		if got != want {
			t.Fatalf("CanPromote mismatch mask=%010b: got %v want %v", mask, got, want)
		}
	}

	// 3. CanCommitAck exhaustive truth table (all 2^6 = 64 cases).
	for mask := 0; mask < (1 << 6); mask++ {
		b := func(bit uint) bool { return (mask & (1 << bit)) != 0 }
		got := CanCommitAck(b(0), b(1), b(2), b(3), b(4), b(5))
		want := canCommitAckRef(b(0), b(1), b(2), b(3), b(4), b(5))
		if got != want {
			t.Fatalf("CanCommitAck mismatch mask=%06b: got %v want %v", mask, got, want)
		}
	}

	// 4. CanAcceptPresented exhaustive truth table (all 2^3 = 8 cases).
	for mask := 0; mask < (1 << 3); mask++ {
		b := func(bit uint) bool { return (mask & (1 << bit)) != 0 }
		got := CanAcceptPresented(b(0), b(1), b(2))
		want := canAcceptPresentedRef(b(0), b(1), b(2))
		if got != want {
			t.Fatalf("CanAcceptPresented mismatch mask=%03b: got %v want %v", mask, got, want)
		}
	}

	// 5. CanRetryAdopted equivalence across boundary counts.
	for _, emitted := range bools {
		for _, retries := range counts {
			got := CanRetryAdopted(emitted, retries)
			want := canRetryAdoptedRef(emitted, retries)
			if got != want {
				t.Fatalf("CanRetryAdopted mismatch (%v,%d): got %v want %v", emitted, retries, got, want)
			}
		}
	}
}

func TestFeatureSwitchMatrix(t *testing.T) {
	openerWAV := MakeSyntheticWAV("[inject-opener-trailing] harmonies", 240)
	openerOnlyWAV := MakeSyntheticWAV("[inject-opener-only] harmonies", 240)
	p1WAV := MakeSyntheticWAV("What is your name?", 240)

	newTestEngine := func(f1On, f2On, specOn bool, arm capture.Arm) (*Engine, *VirtualClock, *FakeWhisper, *FakeQwen) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		asr.RegisterWAV(openerWAV, "[inject-opener-trailing] harmonies")
		asr.RegisterWAV(openerOnlyWAV, "[inject-opener-only] harmonies")
		llm := NewFakeQwen(clk)
		cfg := DefaultEngineConfig()
		cfg.F1Enabled = f1On
		cfg.F2Enabled = f2On
		cfg.SpeculationEnabled = specOn
		cfg.Arm = arm
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		return NewEngine(cfg), clk, asr, llm
	}

	t.Run("baseline_all_off", func(t *testing.T) {
		eng, _, _, _ := newTestEngine(false, false, false, capture.ArmS0)
		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		prev, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmS0, Source: "mic", WAV: openerWAV,
		})
		if err != nil || prev.Admitted {
			t.Fatalf("expected S0 baseline preview skipped, got admitted=%v err=%v", prev.Admitted, err)
		}
		sink := NewRendererSink(sid, tid, intPtr(0))
		tel, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(0),
			Arm: capture.ArmS0, Source: "mic", WAV: openerWAV,
		}, sink)
		if err != nil {
			t.Fatalf("baseline ask: %v", err)
		}
		if !strings.Contains(sink.VisibleText(), "What's on your mind?") {
			t.Fatalf("baseline F1=off should not filter opener, got %q", sink.VisibleText())
		}
		if tel.F1Enabled || tel.F2Enabled || tel.SpeculationEnabled {
			t.Fatalf("unexpected switch flags in telemetry: %+v", tel)
		}
	})

	t.Run("f1_alone", func(t *testing.T) {
		eng, _, _, _ := newTestEngine(true, false, false, capture.ArmS0)
		sid, epoch, _ := eng.NewSession("u1")

		// Turn 1: first opener allowed, then marked presented.
		t1 := NewUUID()
		s1 := NewRendererSink(sid, t1, intPtr(0))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(0),
			Arm: capture.ArmS0, Source: "mic", WAV: openerWAV,
		}, s1); err != nil {
			t.Fatalf("turn 1: %v", err)
		}
		if !strings.Contains(s1.VisibleText(), "What's on your mind?") {
			t.Fatalf("first opener should be allowed, got %q", s1.VisibleText())
		}
		if _, err := eng.MarkPresented(PresentedRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, Intent: f1.IntentOpenTopic,
		}); err != nil {
			t.Fatalf("mark presented: %v", err)
		}
		if _, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, PlaybackOK: true}); err != nil {
			t.Fatalf("ack turn 1: %v", err)
		}

		// Turn 2: trailing opener must be stripped without disturbing the answer.
		t2 := NewUUID()
		s2 := NewRendererSink(sid, t2, intPtr(0))
		tel2, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: intPtr(0),
			Arm: capture.ArmS0, Source: "mic", WAV: openerWAV,
		}, s2)
		if err != nil {
			t.Fatalf("turn 2: %v", err)
		}
		if strings.Contains(strings.ToLower(s2.VisibleText()), "what's on your mind") {
			t.Fatalf("second unsolicited opener leaked: %q", s2.VisibleText())
		}
		if !strings.Contains(strings.ToLower(s2.VisibleText()), "harmonies") {
			t.Fatalf("turn 2 answer lost: %q", s2.VisibleText())
		}
		if tel2.F1SuppressedCount < 1 {
			t.Fatalf("expected F1SuppressedCount >= 1, got %d", tel2.F1SuppressedCount)
		}

		// Turn 3: opener-only reply triggers single retry and emits clean declarative answer.
		if _, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Epoch: epoch, PlaybackOK: true}); err != nil {
			t.Fatalf("ack turn 2: %v", err)
		}
		t3 := NewUUID()
		s3 := NewRendererSink(sid, t3, intPtr(0))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t3, Revision: intPtr(0),
			Arm: capture.ArmS0, Source: "mic", WAV: openerOnlyWAV,
		}, s3); err != nil {
			t.Fatalf("turn 3: %v", err)
		}
		if strings.Contains(strings.ToLower(s3.VisibleText()), "what's on your mind") || strings.TrimSpace(s3.VisibleText()) == "" {
			t.Fatalf("expected clean retry answer without opener, got %q", s3.VisibleText())
		}
	})

	t.Run("f2_alone_and_f1_f2_together", func(t *testing.T) {
		for _, f1On := range []bool{false, true} {
			eng, _, _, _ := newTestEngine(f1On, true, true, capture.ArmP300)
			sid, _, _ := eng.NewSession("u1")

			// Before F2 readiness is confirmed, preview must not be admitted.
			t1 := NewUUID()
			prevBefore, err := eng.Preview(PreviewRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: 0,
				Arm: capture.ArmP300, Source: "mic", WAV: p1WAV,
			})
			if err != nil || prevBefore.Admitted {
				t.Fatalf("f1=%v: expected preview denied while F2 not ready, got %+v err=%v", f1On, prevBefore, err)
			}

			// Confirm F2 readiness via real f2.CaptureSession handshake.
			f2Sess := f2.NewCaptureSession(f2.DefaultCaptureConfig(), f2.NewAudioContext("ctx"))
			_ = f2Sess.Tap(1_000_000, f2.StartupDelays{}, true)
			frame := make([]float32, 960)
			for i := range frame {
				frame[i] = 0.01
			}
			f2Sess.DeliverFrame(f2.InputFrame{Epoch: f2Sess.Epoch(), TurnID: f2Sess.TurnID(), TimestampNS: 21_000_000, SampleRate: 48000, Samples: frame})
			_, ready := f2Sess.DeliverFrame(f2.InputFrame{Epoch: f2Sess.Epoch(), TurnID: f2Sess.TurnID(), TimestampNS: 41_000_000, SampleRate: 48000, Samples: frame})
			if !ready {
				t.Fatalf("f2 capture session did not become ready")
			}
			tr := f2Sess.Trace()
			eng.SetF2Readiness(sid, true, &tr)

			// Now preview is admitted and promotes cleanly.
			t2 := NewUUID()
			prevAfter, err := eng.Preview(PreviewRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: 0,
				Arm: capture.ArmP300, Source: "mic", WAV: p1WAV,
			})
			if err != nil || !prevAfter.Admitted {
				t.Fatalf("f1=%v: expected preview admitted after F2 ready, got %+v err=%v", f1On, prevAfter, err)
			}
			time.Sleep(10 * time.Millisecond)
			sink := NewRendererSink(sid, t2, intPtr(0))
			tel, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: intPtr(0),
				Arm: capture.ArmP300, Source: "mic", WAV: p1WAV,
			}, sink)
			if err != nil {
				t.Fatalf("ask after f2 ready: %v", err)
			}
			if !tel.F2Ready || !tel.Promoted || tel.Disposition != "promoted_qwen" {
				t.Fatalf("expected F2Ready+Promoted, got %+v", tel)
			}
			if len(sink.Violations()) > 0 {
				t.Fatalf("sink violations: %+v", sink.Violations())
			}
		}
	})

	t.Run("all_five_arms_parity", func(t *testing.T) {
		var baselineText string
		for _, arm := range capture.AllArms {
			specOn := arm != capture.ArmS0
			eng, _, _, _ := newTestEngine(true, false, specOn, arm)
			sid, _, _ := eng.NewSession("u1")
			tid := NewUUID()

			if specOn {
				res, err := eng.Preview(PreviewRequest{
					Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
					Arm: arm, Source: "mic", WAV: p1WAV,
				})
				if err != nil || !res.Admitted {
					t.Fatalf("arm %s preview failed: %+v err=%v", arm, res, err)
				}
				// Let auto-clock preview reach ASRReady (R arms) or Completed (P arms).
				deadline := time.Now().Add(2 * time.Second)
				for time.Now().Before(deadline) {
					if eng.Registry().RetainedDraftCount() == 1 {
						time.Sleep(2 * time.Millisecond)
						break
					}
				}
			}

			sink := NewRendererSink(sid, tid, intPtr(0))
			tel, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(0),
				Arm: arm, Source: "mic", WAV: p1WAV,
			}, sink)
			if err != nil {
				t.Fatalf("arm %s ask failed: %v", arm, err)
			}
			if len(sink.Violations()) != 0 {
				t.Fatalf("arm %s sink violations: %+v", arm, sink.Violations())
			}
			if arm == capture.ArmS0 {
				baselineText = sink.VisibleText()
				if tel.Promoted || tel.Disposition != "fresh" {
					t.Fatalf("S0 must not promote: %+v", tel)
				}
			} else {
				if sink.VisibleText() != baselineText {
					t.Fatalf("arm %s visible text mismatch: got %q want %q", arm, sink.VisibleText(), baselineText)
				}
				if !tel.Promoted {
					t.Fatalf("arm %s expected promotion, got %+v", arm, tel)
				}
				if (arm == capture.ArmR300 || arm == capture.ArmR400) && tel.Disposition != "promoted_asr" {
					t.Fatalf("arm %s expected promoted_asr, got %s", arm, tel.Disposition)
				}
				if (arm == capture.ArmP300 || arm == capture.ArmP400) && tel.Disposition != "promoted_qwen" {
					t.Fatalf("arm %s expected promoted_qwen, got %s", arm, tel.Disposition)
				}
			}
		}
	})
}

func TestProofCaseCelloToPiano(t *testing.T) {
	clk := NewVirtualClock(10_000_000)
	asr := NewFakeWhisper(clk)
	llm := NewFakeQwen(clk)

	var draftTokensMu sync.Mutex
	var draftGenerated strings.Builder
	llm.SetHooks(nil, func(req LLMRequest, idx int, tok string) {
		if req.IsDraft {
			draftTokensMu.Lock()
			draftGenerated.WriteString(tok)
			draftTokensMu.Unlock()
		}
	}, nil)

	cfg := DefaultEngineConfig()
	cfg.F1Enabled = true
	cfg.F2Enabled = false
	cfg.SpeculationEnabled = true
	cfg.Arm = capture.ArmP300
	cfg.Clock = clk
	cfg.ASR = asr
	cfg.LLM = llm
	eng := NewEngine(cfg)

	// Run real capture.Detector with 420 ms pause between "cello" and "piano" segments.
	samples := capture.SynthesizeUtterance(
		48000,
		[][2]int{{300, 440}, {320, 660}},
		[]int{420, 620},
		0.25,
	)
	det, err := capture.NewDetector(capture.Config{
		SampleRate:        48000,
		Arm:               capture.ArmP300,
		Enabled:           true,
		Consented:         true,
		SourceMic:         true,
		PrivateRoute:      true,
		BackendCompatible: true,
	})
	if err != nil {
		t.Fatalf("new detector: %v", err)
	}
	events, err := det.ProcessChunk(samples)
	if err != nil {
		t.Fatalf("detector process: %v", err)
	}

	var prev0, prev1, revEv, finalEv *capture.Event
	for i := range events {
		ev := &events[i]
		switch ev.Kind {
		case capture.EventPreview:
			if prev0 == nil {
				prev0 = ev
			} else {
				prev1 = ev
			}
		case capture.EventRevoke:
			revEv = ev
		case capture.EventFinal:
			finalEv = ev
		}
	}
	if prev0 == nil || revEv == nil || finalEv == nil {
		t.Fatalf("expected preview0 + revoke + final from 420ms pause, got %d events", len(events))
	}
	if prev0.Revision != 0 || revEv.Revision != 0 || revEv.NextRevision != 1 || finalEv.Revision != 1 {
		t.Fatalf("unexpected revision progression: prev0.rev=%d rev.rev=%d->%d final.rev=%d",
			prev0.Revision, revEv.Revision, revEv.NextRevision, finalEv.Revision)
	}

	// Register detector-produced canonical WAVs in FakeWhisper.
	asr.RegisterWAV(prev0.WAV, "Play something on the cello")
	if prev1 != nil {
		asr.RegisterWAV(prev1.WAV, "Play something on the cello actually, make that the piano.")
	}
	asr.RegisterWAV(finalEv.WAV, "Play something on the cello actually, make that the piano.")

	sid, epoch, _ := eng.NewSession("musician")
	t1 := NewUUID()
	sink1 := NewRendererSink(sid, t1, intPtr(finalEv.Revision))

	// 1. At 300 ms silence: preview rev 0 runs cello draft privately.
	prevRes, err := eng.Preview(PreviewRequest{
		Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: prev0.Revision,
		Arm: capture.ArmP300, Source: "mic", WAV: prev0.WAV,
	})
	if err != nil || !prevRes.Admitted {
		t.Fatalf("preview rev 0 failed: %+v err=%v", prevRes, err)
	}
	// Wait for the cello draft to generate at least cello tokens privately.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		draftTokensMu.Lock()
		txt := draftGenerated.String()
		draftTokensMu.Unlock()
		if strings.Contains(strings.ToLower(txt), "cello") {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	draftTokensMu.Lock()
	draftText := draftGenerated.String()
	draftTokensMu.Unlock()
	if !strings.Contains(strings.ToLower(draftText), "cello") {
		t.Fatalf("expected private draft to discuss cello, got %q", draftText)
	}
	// Zero events visible before final!
	if len(sink1.Events()) != 0 {
		t.Fatalf("pre-final events leaked to renderer: %+v", sink1.Events())
	}

	// 2. At 420 ms: resumed speech invalidates revision 0.
	if err := eng.Revoke(RevokeRequest{
		Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: revEv.Revision,
	}); err != nil {
		t.Fatalf("revoke rev 0: %v", err)
	}
	if !eng.Registry().WaitIdle(2 * time.Second) {
		t.Fatalf("revoked draft did not unwind cleanly")
	}

	// 2b. Re-armed preview on revision 1 (piano) after extended utterance settles.
	if prev1 != nil {
		prev1Res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: prev1.Revision,
			Arm: capture.ArmP300, Source: "mic", WAV: prev1.WAV,
		})
		if err != nil || !prev1Res.Admitted {
			t.Fatalf("re-armed preview rev 1 failed: %+v err=%v", prev1Res, err)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 3. Final /ask on extended utterance (revision 1).
	tel1, err := eng.AskToSink(context.Background(), AskRequest{
		Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(finalEv.Revision),
		Arm: capture.ArmP300, Source: "mic", WAV: finalEv.WAV,
	}, sink1)
	if err != nil {
		t.Fatalf("final ask: %v", err)
	}
	if prev1 != nil && !tel1.Promoted {
		t.Fatalf("expected re-armed revision 1 piano draft to promote, got %+v", tel1)
	}
	if tel1.FinalRevision != 1 {
		t.Fatalf("expected final revision 1, got %d", tel1.FinalRevision)
	}
	if len(sink1.Violations()) > 0 {
		t.Fatalf("sink violations: %+v", sink1.Violations())
	}
	vis1 := strings.ToLower(sink1.VisibleText())
	spoken1 := strings.ToLower(strings.Join(sink1.SpokenPhrases(), " "))
	if !strings.Contains(vis1, "piano") || !strings.Contains(spoken1, "piano") {
		t.Fatalf("expected piano in visible & spoken output: vis=%q spoken=%q", vis1, spoken1)
	}
	if strings.Contains(vis1, "cello") || strings.Contains(spoken1, "cello") {
		t.Fatalf("stale cello leaked into final output: vis=%q spoken=%q", vis1, spoken1)
	}

	// 4. Playback ACK commits turn 1 (piano).
	ack1, err := eng.Ack(AckRequest{
		Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, PlaybackOK: true,
	})
	if err != nil || !ack1.Committed {
		t.Fatalf("ack turn 1: %+v err=%v", ack1, err)
	}

	// 5. Follow-up recalls piano with zero cello leaks.
	t2 := NewUUID()
	followWAV := MakeSyntheticWAV("What instrument did we pick?", 240)
	sink2 := NewRendererSink(sid, t2, intPtr(0))
	if _, err := eng.AskToSink(context.Background(), AskRequest{
		Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: intPtr(0),
		Arm: capture.ArmP300, Source: "mic", WAV: followWAV,
	}, sink2); err != nil {
		t.Fatalf("follow-up ask: %v", err)
	}
	vis2 := strings.ToLower(sink2.VisibleText())
	if !strings.Contains(vis2, "piano") || strings.Contains(vis2, "cello") {
		t.Fatalf("follow-up must recall piano with zero cello leak, got %q", sink2.VisibleText())
	}
}

func TestRaceSuiteResumeDuringWhisperAndQwen(t *testing.T) {
	t.Run("resume_during_serial_whisper", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		llm := NewFakeQwen(clk)

		inWhisper := make(chan struct{})
		releaseWhisper := make(chan struct{})
		var once sync.Once
		asr.SetHooks(nil, func(req ASRRequest) {
			if req.IsDraft {
				once.Do(func() {
					close(inWhisper)
					<-releaseWhisper
				})
			}
		}, nil)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmR300
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		celloWAV := MakeSyntheticWAV("Play something on the cello", 240)
		pianoWAV := MakeSyntheticWAV("Play something on the cello actually, make that the piano.", 240)

		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmR300, Source: "mic", WAV: celloWAV,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview admit: %+v err=%v", res, err)
		}

		// Wait until draft is actively inside non-interruptible serial Whisper.
		<-inWhisper

		// Speaker resumes mid-Whisper: revoke rev 0 immediately (must NOT block!).
		if err := eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0}); err != nil {
			t.Fatalf("revoke mid-whisper: %v", err)
		}

		// Start final /ask concurrently; it queues for the serial Whisper slot.
		sink := NewRendererSink(sid, tid, intPtr(1))
		askDone := make(chan error, 1)
		go func() {
			_, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(1),
				Arm: capture.ArmR300, Source: "mic", WAV: pianoWAV,
			}, sink)
			askDone <- err
		}()

		// Let active Whisper call finish; verify it completes, discards draft, and admits final next.
		time.Sleep(15 * time.Millisecond)
		close(releaseWhisper)

		if err := <-askDone; err != nil {
			t.Fatalf("final ask failed: %v", err)
		}
		if !eng.Registry().WaitIdle(2 * time.Second) {
			t.Fatalf("registry not idle")
		}
		stats := asr.Stats()
		if stats.DraftCalls != 1 || stats.FinalCalls != 1 || stats.DiscardedCalls != 1 {
			t.Fatalf("expected 1 discarded draft + 1 final ASR call, got %+v", stats)
		}
		if stats.DiscardedBusyNS <= 0 {
			t.Fatalf("expected positive DiscardedBusyNS, got %d", stats.DiscardedBusyNS)
		}
		if !strings.Contains(strings.ToLower(sink.VisibleText()), "piano") || strings.Contains(strings.ToLower(sink.VisibleText()), "cello") {
			t.Fatalf("expected piano-only response, got %q", sink.VisibleText())
		}
	})

	t.Run("resume_during_active_qwen_streaming_tracks_release_lag", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		llm := NewFakeQwen(clk)
		llm.SetTimings(50_000_000, 10_000_000, 60_000_000) // 60 ms cancel release lag

		hitToken2 := make(chan struct{})
		releaseTok := make(chan struct{})
		var once sync.Once
		llm.SetHooks(nil, func(req LLMRequest, idx int, tok string) {
			if req.IsDraft && idx == 2 {
				once.Do(func() {
					close(hitToken2)
					<-releaseTok
				})
			}
		}, nil)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		celloWAV := MakeSyntheticWAV("Play something on the cello", 240)
		pianoWAV := MakeSyntheticWAV("Play something on the cello actually, make that the piano.", 240)

		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: celloWAV,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview admit: %+v err=%v", res, err)
		}

		<-hitToken2
		// Revoke while Qwen is actively streaming token 2!
		if err := eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0}); err != nil {
			t.Fatalf("revoke mid-qwen: %v", err)
		}
		close(releaseTok)

		if !eng.Registry().WaitIdle(2 * time.Second) {
			t.Fatalf("draft did not finish unwinding")
		}
		qStats := llm.Stats()
		if qStats.CanceledCalls != 1 || qStats.TotalCancelLagNS < 60_000_000 {
			t.Fatalf("expected Qwen cancel with >=60ms release lag, got %+v", qStats)
		}

		sink := NewRendererSink(sid, tid, intPtr(1))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(1),
			Arm: capture.ArmP300, Source: "mic", WAV: pianoWAV,
		}, sink); err != nil {
			t.Fatalf("final ask: %v", err)
		}
		if !strings.Contains(strings.ToLower(sink.VisibleText()), "piano") || strings.Contains(strings.ToLower(sink.VisibleText()), "cello") {
			t.Fatalf("unexpected response: %q", sink.VisibleText())
		}
	})
}

func TestRaceSuiteDoubleCorrectionP5AndEdgeCases(t *testing.T) {
	t.Run("p5_double_correction_320_plus_420ms", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		llm := NewFakeQwen(clk)
		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		blueWAV := MakeSyntheticWAV("Pick blue", 240)
		greenWAV := MakeSyntheticWAV("Pick blue no green", 240)
		redWAV := MakeSyntheticWAV("Pick blue no green actually red.", 240)

		// Attempt 1 (320 ms pause) -> revoked.
		r1, err := eng.Preview(PreviewRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0, Arm: capture.ArmP300, Source: "mic", WAV: blueWAV})
		if err != nil || !r1.Admitted || r1.Attempt != 1 {
			t.Fatalf("attempt 1 failed: %+v err=%v", r1, err)
		}
		_ = eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0})
		eng.Registry().WaitIdle(2 * time.Second)

		// Attempt 2 (420 ms pause) -> revoked.
		r2, err := eng.Preview(PreviewRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 1, Arm: capture.ArmP300, Source: "mic", WAV: greenWAV})
		if err != nil || !r2.Admitted || r2.Attempt != 2 {
			t.Fatalf("attempt 2 failed: %+v err=%v", r2, err)
		}
		_ = eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 1})
		eng.Registry().WaitIdle(2 * time.Second)

		// Attempt 3 must be rejected (MaxAttemptsPerTurn = 2).
		r3, err := eng.Preview(PreviewRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 2, Arm: capture.ArmP300, Source: "mic", WAV: redWAV})
		if err != nil || r3.Admitted || r3.Reason != "max_attempts_exhausted" {
			t.Fatalf("attempt 3 should skip due to max_attempts_exhausted, got %+v err=%v", r3, err)
		}

		// Final runs fresh and answers red only.
		sink := NewRendererSink(sid, tid, intPtr(2))
		tel, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(2),
			Arm: capture.ArmP300, Source: "mic", WAV: redWAV,
		}, sink)
		if err != nil {
			t.Fatalf("final ask: %v", err)
		}
		if tel.Promoted || tel.Disposition != "fresh" {
			t.Fatalf("expected fresh final after budget exhaustion, got %+v", tel)
		}
		vis := strings.ToLower(sink.VisibleText())
		if !strings.Contains(vis, "red") || strings.Contains(vis, "blue") || strings.Contains(vis, "green") {
			t.Fatalf("expected red only, got %q", sink.VisibleText())
		}
	})

	t.Run("final_before_preview_and_revoke_before_preview_and_dropped_revoke", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		eng := NewEngine(cfg)

		sid, epoch, _ := eng.NewSession("u1")
		wavA := MakeSyntheticWAV("What is your name?", 240)
		wavB := MakeSyntheticWAV("How many days are in a leap year?", 240)

		// 1. Final before preview: /ask seals turn, late /preview skipped.
		t1 := NewUUID()
		s1 := NewRendererSink(sid, t1, intPtr(0))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(0),
			Arm: capture.ArmP300, Source: "mic", WAV: wavA,
		}, s1); err != nil {
			t.Fatalf("final before preview ask: %v", err)
		}
		prevLate, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wavA,
		})
		if err != nil || prevLate.Admitted {
			t.Fatalf("late preview after final must skip: %+v err=%v", prevLate, err)
		}
		_, _ = eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, PlaybackOK: true})

		// 2. Revoke before preview (also covers resume during upload): fence blocks preview.
		t2 := NewUUID()
		if err := eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: 0}); err != nil {
			t.Fatalf("revoke before preview: %v", err)
		}
		prevFenced, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wavA,
		})
		if err != nil || prevFenced.Admitted || prevFenced.Reason != "fenced" {
			t.Fatalf("preview after revoke must be fenced: %+v err=%v", prevFenced, err)
		}

		// 3. Dropped revoke: preview runs for wavA, revoke packet is dropped, /ask arrives with wavB (same rev=0!).
		// Exact RAM PCM16 WAV comparison MUST reject promotion!
		t3 := NewUUID()
		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t3, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wavA,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview t3: %+v err=%v", res, err)
		}
		// Give draft a moment to run, then call /ask with different WAV and NO revoke sent.
		time.Sleep(10 * time.Millisecond)
		s3 := NewRendererSink(sid, t3, intPtr(0))
		tel3, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t3, Revision: intPtr(0),
			Arm: capture.ArmP300, Source: "mic", WAV: wavB,
		}, s3)
		if err != nil {
			t.Fatalf("dropped revoke ask: %v", err)
		}
		if tel3.Promoted {
			t.Fatalf("WAV mismatch with dropped revoke MUST NOT promote")
		}
		if !strings.Contains(s3.VisibleText(), "366") {
			t.Fatalf("expected leap year answer, got %q", s3.VisibleText())
		}
		if !eng.Registry().WaitIdle(2 * time.Second) {
			t.Fatalf("discarded draft leaked")
		}
	})

	t.Run("duplicate_final_duplicate_ack_stale_ack_stop_after_end", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		eng := NewEngine(cfg)

		sid, epoch1, _ := eng.NewSession("u1")
		wav := MakeSyntheticWAV("What is your name?", 240)

		// Turn 1: normal ask + duplicate final + normal ack + duplicate ack.
		t1 := NewUUID()
		s1 := NewRendererSink(sid, t1, intPtr(0))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(0), Source: "mic", WAV: wav,
		}, s1); err != nil {
			t.Fatalf("ask t1: %v", err)
		}
		// Duplicate final must fail with ErrDuplicateFinal.
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(0), Source: "mic", WAV: wav,
		}, NewRendererSink(sid, t1, intPtr(0))); !errors.Is(err, ErrDuplicateFinal) {
			t.Fatalf("expected ErrDuplicateFinal, got %v", err)
		}
		// History still 0 before ACK.
		if len(eng.History(sid)) != 0 || !eng.HasPending(sid, t1) {
			t.Fatalf("expected pending before ACK and 0 history")
		}
		// First ACK commits once.
		a1, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch1, PlaybackOK: true})
		if err != nil || !a1.Committed || a1.Duplicate {
			t.Fatalf("first ack failed: %+v err=%v", a1, err)
		}
		// Duplicate ACK is idempotent no-op.
		a2, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch1, PlaybackOK: true})
		if err != nil || a2.Committed || !a2.Duplicate {
			t.Fatalf("duplicate ack should be idempotent noop: %+v err=%v", a2, err)
		}
		if len(eng.History(sid)) != 1 {
			t.Fatalf("duplicate ack created extra history: len=%d", len(eng.History(sid)))
		}

		// Turn 2: /stop AFTER server end BEFORE playback must discard pending and reject ACK.
		t2 := NewUUID()
		s2 := NewRendererSink(sid, t2, intPtr(0))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: intPtr(0), Source: "mic", WAV: wav,
		}, s2); err != nil {
			t.Fatalf("ask t2: %v", err)
		}
		if !s2.HasEnded() || !eng.HasPending(sid, t2) {
			t.Fatalf("expected server end + pending for t2")
		}
		if err := eng.Stop(StopRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Epoch: epoch1}); err != nil {
			t.Fatalf("stop t2: %v", err)
		}
		if eng.HasPending(sid, t2) {
			t.Fatalf("stop after end before playback must discard pending")
		}
		if _, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Epoch: epoch1, PlaybackOK: true}); err == nil {
			t.Fatalf("late ack after stop must be rejected")
		}
		if len(eng.History(sid)) != 1 {
			t.Fatalf("stopped turn polluted history: len=%d", len(eng.History(sid)))
		}

		// Turn 3: /clear bumps epoch; late ACK for old epoch must be rejected!
		t3 := NewUUID()
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t3, Revision: intPtr(0), Source: "mic", WAV: wav,
		}, NewRendererSink(sid, t3, intPtr(0))); err != nil {
			t.Fatalf("ask t3: %v", err)
		}
		clr, err := eng.Clear(sid)
		if err != nil || clr.Epoch <= epoch1 {
			t.Fatalf("clear failed: %+v err=%v", clr, err)
		}
		if _, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t3, Epoch: epoch1, PlaybackOK: true}); err == nil {
			t.Fatalf("late ack after clear/new epoch must be rejected")
		}
		if len(eng.History(sid)) != 0 {
			t.Fatalf("cleared session must have 0 history, got %d", len(eng.History(sid)))
		}
	})

	t.Run("wrong_model_changed_f1_version_ttl_expiry_queue_overflow", func(t *testing.T) {
		clk := NewManualVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		asr.SetLatencyNS(0)
		llm := NewFakeQwen(clk)
		llm.SetTimings(0, 0, 0)

		cfg := DefaultEngineConfig()
		cfg.F1Enabled = true
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.AllowedModels = []string{DefaultQwenModelID, "qwen3-alt", "local", "elora"}
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, epoch, _ := eng.NewSession("u1")
		wav := MakeSyntheticWAV("What is your name?", 240)

		// 1. Wrong model: preview uses default model, /ask requests qwen3-alt -> must discard & run fresh.
		t1 := NewUUID()
		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: 0,
			Arm: capture.ArmP300, Model: DefaultQwenModelID, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview t1: %+v err=%v", res, err)
		}
		time.Sleep(10 * time.Millisecond)
		tel1, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(0),
			Arm: capture.ArmP300, Model: "qwen3-alt", Source: "mic", WAV: wav,
		}, NewRendererSink(sid, t1, intPtr(0)))
		if err != nil || tel1.Promoted {
			t.Fatalf("wrong model must not promote: promoted=%v err=%v", tel1.Promoted, err)
		}
		_, _ = eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, PlaybackOK: true})

		// 2. Changed F1 state version invalidates preview.
		t2 := NewUUID()
		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview t2: %+v err=%v", res, err)
		}
		time.Sleep(10 * time.Millisecond)
		if _, err := eng.MarkPresented(PresentedRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, Intent: f1.IntentOpenTopic,
		}); err != nil {
			t.Fatalf("mark presented: %v", err)
		}
		tel2, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: intPtr(0),
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}, NewRendererSink(sid, t2, intPtr(0)))
		if err != nil || tel2.Promoted {
			t.Fatalf("changed F1 state version must not promote: promoted=%v err=%v", tel2.Promoted, err)
		}
		_, _ = eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Epoch: epoch, PlaybackOK: true})

		// 3. Job expiry after 2s TTL -> zero leaked jobs or PCM!
		t3 := NewUUID()
		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t3, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview t3: %+v err=%v", res, err)
		}
		time.Sleep(10 * time.Millisecond)
		if eng.Registry().ActiveDraftCount() != 1 {
			t.Fatalf("expected 1 active draft before TTL, got %d", eng.Registry().ActiveDraftCount())
		}
		clk.AdvanceMS(2000)
		if eng.Registry().ActiveDraftCount() != 0 || eng.Registry().CurrentMemoryBytes() != 0 {
			t.Fatalf("draft leaked after 2s TTL: active=%d mem=%d", eng.Registry().ActiveDraftCount(), eng.Registry().CurrentMemoryBytes())
		}

		// 4. 64 KiB queue overflow fails draft cleanly; /ask runs fresh without error.
		bigTok := strings.Repeat("word ", 500) // ~2.5 KiB per token * 40 tokens > 64 KiB
		bigTokens := make([]string, 40)
		for i := range bigTokens {
			bigTokens[i] = bigTok
		}
		llm.SetResponder(func(req LLMRequest) ([]string, error) {
			if req.IsDraft {
				return bigTokens, nil
			}
			return TokenizeWords("Fresh short answer after draft buffer overflow."), nil
		})
		t4 := NewUUID()
		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t4, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview t4: %+v err=%v", res, err)
		}
		if !eng.Registry().WaitIdle(2 * time.Second) {
			t.Fatalf("overflowed draft did not exit")
		}
		s4 := NewRendererSink(sid, t4, intPtr(0))
		tel4, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: t4, Revision: intPtr(0),
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}, s4)
		if err != nil {
			t.Fatalf("ask after buffer overflow failed: %v", err)
		}
		if tel4.Promoted || !strings.Contains(s4.VisibleText(), "Fresh short answer") {
			t.Fatalf("expected fresh fallback after overflow, got tel=%+v vis=%q", tel4, s4.VisibleText())
		}
	})
}

func TestAdoptedDraftRetryAndTerminalErrorAndDelayedRevoke(t *testing.T) {
	t.Run("adopted_failure_before_first_event_retries_once", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		inASR := make(chan struct{})
		releaseASR := make(chan struct{})
		var once sync.Once
		asr.SetHooks(nil, func(req ASRRequest) {
			if req.IsDraft {
				once.Do(func() {
					close(inASR)
					<-releaseASR
				})
			}
		}, nil)
		asr.SetFault(func(req ASRRequest) error {
			if req.IsDraft {
				return errors.New("transient draft ASR failure")
			}
			return nil
		})

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmR300
		cfg.Clock = clk
		cfg.ASR = asr
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		wav := MakeSyntheticWAV("What is your name?", 240)

		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmR300, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview: %+v err=%v", res, err)
		}
		<-inASR

		sink := NewRendererSink(sid, tid, intPtr(0))
		done := make(chan TurnTelemetry, 1)
		errCh := make(chan error, 1)
		go func() {
			tel, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(0),
				Arm: capture.ArmR300, Source: "mic", WAV: wav,
			}, sink)
			done <- tel
			errCh <- err
		}()

		time.Sleep(15 * time.Millisecond)
		close(releaseASR)

		tel := <-done
		if err := <-errCh; err != nil {
			t.Fatalf("expected fresh retry to succeed, got %v", err)
		}
		if tel.RetryCount != 1 || tel.Disposition != "fresh_retry" {
			t.Fatalf("expected 1 fresh retry, got %+v", tel)
		}
		if !strings.Contains(sink.VisibleText(), "Ada") || len(sink.Violations()) > 0 {
			t.Fatalf("unexpected sink output: vis=%q violations=%+v", sink.VisibleText(), sink.Violations())
		}
	})

	t.Run("adopted_failure_after_first_event_is_terminal_no_retry_no_ack", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		llm := NewFakeQwen(clk)

		tok1Sent := make(chan struct{})
		releaseFail := make(chan struct{})
		var once sync.Once
		llm.SetFault(func(req LLMRequest, idx int) error {
			if req.IsDraft && idx == 2 {
				<-releaseFail
				return errors.New("mid-stream backend fault")
			}
			return nil
		})
		llm.SetHooks(nil, func(req LLMRequest, idx int, tok string) {
			if req.IsDraft && idx == 0 {
				once.Do(func() { close(tok1Sent) })
			}
		}, nil)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, epoch, _ := eng.NewSession("u1")
		tid := NewUUID()
		wav := MakeSyntheticWAV("Give me a two-sentence explanation of why leaves change color.", 240)

		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview: %+v err=%v", res, err)
		}
		<-tok1Sent

		sink := NewRendererSink(sid, tid, intPtr(0))
		gotDelta := make(chan struct{})
		var dOnce sync.Once
		sink.SetOnEvent(func(ev StreamEvent) {
			if ev.Type == EventDelta {
				dOnce.Do(func() { close(gotDelta) })
			}
		})

		done := make(chan TurnTelemetry, 1)
		errCh := make(chan error, 1)
		go func() {
			tel, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(0),
				Arm: capture.ArmP300, Source: "mic", WAV: wav,
			}, sink)
			done <- tel
			errCh <- err
		}()

		<-gotDelta
		close(releaseFail)

		tel := <-done
		if err := <-errCh; err == nil {
			t.Fatalf("expected terminal error after first outward event")
		}
		if tel.RetryCount != 0 || !sink.HasError() || sink.PlaybackOK() {
			t.Fatalf("must not retry after visible output: tel=%+v hasErr=%v playOK=%v", tel, sink.HasError(), sink.PlaybackOK())
		}
		if _, err := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Epoch: epoch, PlaybackOK: true}); err == nil {
			t.Fatalf("failed turn must reject ACK")
		}
	})

	t.Run("delayed_revoke_cannot_kill_promoted_final_but_stop_can", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		llm := NewFakeQwen(clk)

		tok0 := make(chan struct{})
		releaseTok := make(chan struct{})
		var once sync.Once
		llm.SetHooks(nil, func(req LLMRequest, idx int, tok string) {
			if req.IsDraft && idx == 0 {
				once.Do(func() {
					close(tok0)
					<-releaseTok
				})
			}
		}, nil)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		wav := MakeSyntheticWAV("What is your name?", 240)

		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview: %+v err=%v", res, err)
		}
		<-tok0

		sink := NewRendererSink(sid, tid, intPtr(0))
		gotHeard := make(chan struct{})
		var hOnce sync.Once
		sink.SetOnEvent(func(ev StreamEvent) {
			if ev.Type == EventHeard {
				hOnce.Do(func() { close(gotHeard) })
			}
		})

		errCh := make(chan error, 1)
		go func() {
			_, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(0),
				Arm: capture.ArmP300, Source: "mic", WAV: wav,
			}, sink)
			errCh <- err
		}()

		// Wait until promoted final is draining.
		<-gotHeard
		// Send delayed revoke for rev 0: MUST NOT kill promoted final!
		if err := eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0}); err != nil {
			t.Fatalf("delayed revoke: %v", err)
		}
		close(releaseTok)

		if err := <-errCh; err != nil {
			t.Fatalf("delayed revoke killed promoted final: %v", err)
		}
		if !sink.PlaybackOK() || !strings.Contains(sink.VisibleText(), "Ada") {
			t.Fatalf("promoted final did not finish cleanly: %q", sink.VisibleText())
		}
	})
}

func TestConcurrentSessionsIsolationAndStuckPreviewAndClientDisconnect(t *testing.T) {
	t.Run("neighboring_concurrent_sessions_identical_pcm_zero_cross_reads", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.MaxActiveDrafts = 2 // allow concurrent drafts across sessions to test isolation
		cfg.Clock = clk
		eng := NewEngine(cfg)

		sidA, epochA, _ := eng.NewSession("alice")
		sidB, _, _ := eng.NewSession("bob")
		identicalWAV := MakeSyntheticWAV("What is your name?", 240)

		// Session A previews turn T1 with identicalWAV.
		tA := NewUUID()
		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, UserID: "alice", SessionID: sidA, TurnID: tA, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: identicalWAV,
		}); err != nil || !res.Admitted {
			t.Fatalf("session A preview: %+v err=%v", res, err)
		}
		time.Sleep(15 * time.Millisecond)

		// Session B asks with the EXACT same WAV and even the same turn ID string!
		// Must NEVER promote Session A's draft!
		sinkB := NewRendererSink(sidB, tA, intPtr(0))
		telB, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, UserID: "bob", SessionID: sidB, TurnID: tA, Revision: intPtr(0),
			Arm: capture.ArmP300, Source: "mic", WAV: identicalWAV,
		}, sinkB)
		if err != nil {
			t.Fatalf("session B ask: %v", err)
		}
		if telB.Promoted {
			t.Fatalf("CROSS-SESSION LEAK: session B promoted session A's draft!")
		}

		// Session A can still promote its own draft cleanly.
		sinkA := NewRendererSink(sidA, tA, intPtr(0))
		telA, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, UserID: "alice", SessionID: sidA, TurnID: tA, Revision: intPtr(0),
			Arm: capture.ArmP300, Source: "mic", WAV: identicalWAV,
		}, sinkA)
		if err != nil || !telA.Promoted {
			t.Fatalf("session A should promote its own draft: promoted=%v err=%v", telA.Promoted, err)
		}
		_, _ = eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sidA, TurnID: tA, Epoch: epochA, PlaybackOK: true})
		if len(eng.History(sidB)) != 0 || len(eng.History(sidA)) != 1 {
			t.Fatalf("cross-session history contamination: A=%d B=%d", len(eng.History(sidA)), len(eng.History(sidB)))
		}
	})

	t.Run("stuck_preview_cannot_starve_cancellation_or_final", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		llm := NewFakeQwen(clk)

		// Simulate a preview stuck in Qwen TTFT until canceled.
		stuckCh := make(chan struct{})
		var once sync.Once
		llm.SetHooks(func(req LLMRequest) {
			if req.IsDraft {
				once.Do(func() { close(stuckCh) })
			}
		}, nil, nil)
		// Use a manual clock for Qwen so draft hangs on TTFT until canceled!
		manualClk := NewManualVirtualClock(1_000_000)
		llmManual := NewFakeQwen(manualClk)
		llmManual.SetTimings(60_000_000_000, 0, 0) // 60s hang unless canceled
		llmManual.SetHooks(func(req LLMRequest) {
			if req.IsDraft {
				once.Do(func() { close(stuckCh) })
			}
		}, nil, nil)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llmManual
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		tid := NewUUID()
		wav1 := MakeSyntheticWAV("Play something on the cello", 240)
		wav2 := MakeSyntheticWAV("What is your name?", 240)

		if res, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav1,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview: %+v err=%v", res, err)
		}
		<-stuckCh

		// Revoke must return immediately without starving on the stuck preview!
		start := time.Now()
		if err := eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0}); err != nil {
			t.Fatalf("revoke stuck preview: %v", err)
		}
		if time.Since(start) > 500*time.Millisecond {
			t.Fatalf("revoke starved on stuck preview: %v", time.Since(start))
		}

		// Switch Qwen timings to fast for final so final completes immediately!
		llmManual.SetTimings(0, 0, 0)
		sink := NewRendererSink(sid, tid, intPtr(1))
		if _, err := eng.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(1),
			Arm: capture.ArmP300, Source: "mic", WAV: wav2,
		}, sink); err != nil {
			t.Fatalf("final starved on stuck preview: %v", err)
		}
		if !strings.Contains(sink.VisibleText(), "Ada") {
			t.Fatalf("unexpected final response: %q", sink.VisibleText())
		}
	})

	t.Run("client_disconnect_mid_stream_cancels_and_prevents_ack", func(t *testing.T) {
		clk := NewManualVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		asr.SetLatencyNS(0)
		llm := NewFakeQwen(clk)
		llm.SetTimings(0, 50_000_000, 0)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.SpeculationEnabled = false
		cfg.Arm = capture.ArmS0
		cfg.Clock = clk
		cfg.ASR = asr
		cfg.LLM = llm
		eng := NewEngine(cfg)

		sid, epoch, _ := eng.NewSession("u1")
		tid := NewUUID()
		wav := MakeSyntheticWAV("Give me a two-sentence explanation of why leaves change color.", 240)

		ctx, cancel := context.WithCancel(context.Background())
		sink := NewRendererSink(sid, tid, intPtr(0))
		sink.SetOnEvent(func(ev StreamEvent) {
			if ev.Type == EventDelta {
				cancel() // simulate client disconnect right after first delta
			}
		})

		_, err := eng.AskToSink(ctx, AskRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: intPtr(0),
			Arm: capture.ArmS0, Source: "mic", WAV: wav,
		}, sink)
		if err == nil {
			t.Fatalf("expected cancellation error on client disconnect")
		}
		if eng.HasPending(sid, tid) {
			t.Fatalf("disconnected turn must not leave pending exchange")
		}
		if _, ackErr := eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: tid, Epoch: epoch, PlaybackOK: true}); ackErr == nil {
			t.Fatalf("disconnected turn must reject ACK")
		}
	})
}

func TestHTTPServerAndRelayRoundTrip(t *testing.T) {
	clk := NewVirtualClock(1_000_000)
	cfg := DefaultEngineConfig()
	cfg.F1Enabled = true
	cfg.F2Enabled = false
	cfg.SpeculationEnabled = true
	cfg.Arm = capture.ArmP300
	cfg.Clock = clk
	eng := NewEngine(cfg)
	srv := NewServer(eng)
	relay := NewRelayHandler(srv, DefaultRelayConfig())

	doReq := func(method, path string, body any, headers map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, "http://localhost:8080"+path, &buf)
		req.Host = "localhost:8080"
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		relay.ServeHTTP(rec, req)
		return rec
	}

	// 1. GET /health capability disclosure.
	hRec := doReq(http.MethodGet, "/health", nil, nil)
	if hRec.Code != http.StatusOK {
		t.Fatalf("/health status=%d body=%s", hRec.Code, hRec.Body.String())
	}
	var health HealthResponse
	if err := json.Unmarshal(hRec.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health.ProtocolVersion != ProtocolVersion || !health.F1 || !health.Speculation || len(health.Arms) != 5 {
		t.Fatalf("unexpected health response: %+v", health)
	}

	// 2. Host, Origin, Content-Type, unknown route, and hosted-model preview rejections.
	badHost := httptest.NewRequest(http.MethodGet, "http://evil.invalid/health", nil)
	badHost.Host = "evil.invalid"
	bhRec := httptest.NewRecorder()
	relay.ServeHTTP(bhRec, badHost)
	if bhRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad host, got %d", bhRec.Code)
	}

	badOrigin := doReq(http.MethodGet, "/health", nil, map[string]string{"Origin": "https://attacker.example"})
	if badOrigin.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad origin, got %d", badOrigin.Code)
	}

	badRoute := doReq(http.MethodPost, "/admin/debug", map[string]any{}, nil)
	if badRoute.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for non-allowlisted route, got %d", badRoute.Code)
	}

	wav := MakeSyntheticWAV("What is your name?", 240)
	wavB64 := base64.StdEncoding.EncodeToString(wav)
	sid, epoch, _ := eng.NewSession("u-http")
	t1 := NewUUID()

	// Never forward partial audio to hosted models!
	hostedPrev := doReq(http.MethodPost, "/preview", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "revision": 0,
		"arm": "P300", "model": "gpt-4o-hosted", "source": "mic", "wav": wavB64,
	}, nil)
	if hostedPrev.Code != http.StatusForbidden {
		t.Fatalf("expected 403 rejecting hosted model preview, got %d body=%s", hostedPrev.Code, hostedPrev.Body.String())
	}

	// 3. Valid /preview with model="elora" (remapped to "local" by relay) + extra unknown field stripped by relay!
	pRec := doReq(http.MethodPost, "/preview", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "revision": 0,
		"arm": "P300", "model": "elora", "source": "mic", "wav": wavB64,
		"extra_unlisted_field": "should_be_stripped",
	}, nil)
	if pRec.Code != http.StatusAccepted {
		t.Fatalf("expected 202 for valid preview, got %d body=%s", pRec.Code, pRec.Body.String())
	}
	if pRec.Body.Len() != 0 {
		t.Fatalf("POST /preview 202 must return empty body (no draft body!), got %q", pRec.Body.String())
	}

	// Second concurrent preview while active draft occupies slot -> 204 skip!
	pBusy := doReq(http.MethodPost, "/preview", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": NewUUID(), "revision": 0,
		"arm": "P300", "model": "elora", "source": "mic", "wav": wavB64,
	}, nil)
	if pBusy.Code != http.StatusNoContent {
		t.Fatalf("expected 204 when preview slot busy, got %d body=%s", pBusy.Code, pBusy.Body.String())
	}

	// 4. POST /presented rejects draft calls with 403!
	presDraft := doReq(http.MethodPost, "/presented", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "epoch": epoch,
		"intent": f1.IntentOpenTopic, "is_draft": true,
	}, nil)
	if presDraft.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when draft calls /presented, got %d", presDraft.Code)
	}

	// 5. POST /ask promotes draft and returns final NDJSON stream; duplicate final gets 409!
	time.Sleep(15 * time.Millisecond)
	askRec := doReq(http.MethodPost, "/ask", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "revision": 0,
		"arm": "P300", "model": "elora", "source": "mic", "wav": wavB64,
	}, nil)
	if askRec.Code != http.StatusOK {
		t.Fatalf("expected 200 NDJSON for /ask, got %d body=%s", askRec.Code, askRec.Body.String())
	}
	events, err := ParseNDJSON(askRec.Body.Bytes())
	if err != nil {
		t.Fatalf("parse NDJSON: %v", err)
	}
	sink := NewRendererSink(sid, t1, intPtr(0))
	for _, ev := range events {
		if err := sink.Accept(ev); err != nil {
			t.Fatalf("sink rejected HTTP NDJSON event %+v: %v", ev, err)
		}
	}
	if !sink.PlaybackOK() || !strings.Contains(sink.VisibleText(), "Ada") {
		t.Fatalf("unexpected NDJSON stream result: %q", sink.VisibleText())
	}

	dupAsk := doReq(http.MethodPost, "/ask", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "revision": 0,
		"arm": "P300", "model": "elora", "source": "mic", "wav": wavB64,
	}, nil)
	if dupAsk.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for duplicate /ask, got %d", dupAsk.Code)
	}

	// 6. POST /presented for final succeeds with 204, POST /ack commits with 200, POST /clear resets.
	presFinal := doReq(http.MethodPost, "/presented", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "epoch": epoch,
		"intent": f1.IntentOpenTopic, "is_draft": false,
	}, nil)
	if presFinal.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for final /presented, got %d body=%s", presFinal.Code, presFinal.Body.String())
	}

	ackRec := doReq(http.MethodPost, "/ack", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "epoch": epoch, "playback_ok": true,
	}, nil)
	if ackRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /ack, got %d body=%s", ackRec.Code, ackRec.Body.String())
	}

	// 7. POST /revoke returns 204 idempotently even before any preview.
	revRec := doReq(http.MethodPost, "/revoke", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": NewUUID(), "revision": 0,
	}, nil)
	if revRec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for /revoke, got %d", revRec.Code)
	}

	// 8. POST /clear bumps epoch -> old epoch /ack fails with 409.
	clrRec := doReq(http.MethodPost, "/clear", map[string]any{
		"version": ProtocolVersion, "session": sid,
	}, nil)
	if clrRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /clear, got %d", clrRec.Code)
	}
	staleAck := doReq(http.MethodPost, "/ack", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": t1, "epoch": epoch, "playback_ok": true,
	}, nil)
	if staleAck.Code != http.StatusConflict {
		t.Fatalf("expected 409 for stale /ack after clear, got %d", staleAck.Code)
	}

	// 9. Timed-out relay / SSH returns 504 Gateway Timeout.
	relay.SetTransportFault(0, context.DeadlineExceeded)
	toRec := doReq(http.MethodPost, "/ask", map[string]any{
		"version": ProtocolVersion, "session": sid, "id": NewUUID(), "revision": 0,
		"arm": "P300", "model": "elora", "source": "mic", "wav": wavB64,
	}, nil)
	if toRec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504 on SSH/relay timeout, got %d", toRec.Code)
	}
	relay.SetTransportFault(0, nil)
}

func TestRendererSinkInvariantsAndLimits(t *testing.T) {
	t.Run("renderer_sink_enforces_all_invariants", func(t *testing.T) {
		sink := NewRendererSink("s1", "t1", intPtr(1))
		// Pre-final draft rejected.
		if err := sink.Accept(StreamEvent{Seq: 1, Type: EventDelta, SessionID: "s1", TurnID: "t1", Revision: 1, Text: "draft", Final: false, IsDraft: true, TimestampNS: 10}); err == nil {
			t.Fatalf("must reject draft event")
		}
		// Mismatched revision rejected.
		if err := sink.Accept(StreamEvent{Seq: 1, Type: EventHeard, SessionID: "s1", TurnID: "t1", Revision: 0, Text: "old", Final: true, TimestampNS: 10}); err == nil {
			t.Fatalf("must reject mismatched revision")
		}
		// Valid seq 1.
		if err := sink.Accept(StreamEvent{Seq: 1, Type: EventHeard, SessionID: "s1", TurnID: "t1", Revision: 1, Text: "ok", Final: true, TimestampNS: 10}); err != nil {
			t.Fatalf("valid seq 1 failed: %v", err)
		}
		// Sequence gap rejected.
		if err := sink.Accept(StreamEvent{Seq: 3, Type: EventDelta, SessionID: "s1", TurnID: "t1", Revision: 1, Text: "gap", Final: true, TimestampNS: 20}); err == nil {
			t.Fatalf("must reject sequence gap")
		}
		// Duplicate seq rejected.
		if err := sink.Accept(StreamEvent{Seq: 1, Type: EventDelta, SessionID: "s1", TurnID: "t1", Revision: 1, Text: "dup", Final: true, TimestampNS: 20}); err == nil {
			t.Fatalf("must reject duplicate seq")
		}
		// Partial playback then stop: never restarts aloud!
		if err := sink.Accept(StreamEvent{Seq: 2, Type: EventPhrase, SessionID: "s1", TurnID: "t1", Revision: 1, Text: "First phrase.", Final: true, TimestampNS: 30}); err != nil {
			t.Fatalf("valid phrase failed: %v", err)
		}
		sink.Stop()
		if err := sink.Accept(StreamEvent{Seq: 3, Type: EventPhrase, SessionID: "s1", TurnID: "t1", Revision: 1, Text: "Restarted.", Final: true, TimestampNS: 40}); err == nil {
			t.Fatalf("must never restart aloud after partial playback + stop")
		}

		// Events after end rejected.
		sink2 := NewRendererSink("s1", "t2", intPtr(0))
		_ = sink2.Accept(StreamEvent{Seq: 1, Type: EventHeard, SessionID: "s1", TurnID: "t2", Revision: 0, Text: "hi", Final: true, TimestampNS: 1})
		_ = sink2.Accept(StreamEvent{Seq: 2, Type: EventEnd, SessionID: "s1", TurnID: "t2", Revision: 0, Final: true, TimestampNS: 2})
		if err := sink2.Accept(StreamEvent{Seq: 3, Type: EventDelta, SessionID: "s1", TurnID: "t2", Revision: 0, Text: "late", Final: true, TimestampNS: 3}); err == nil {
			t.Fatalf("must reject event after end")
		}
	})

	t.Run("fence_capacity_fail_closed_and_128_token_cap_and_5_history_cap", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		llm := NewFakeQwen(clk)
		longTokens := make([]string, 200)
		for i := range longTokens {
			longTokens[i] = " tok"
		}
		llm.SetResponse("long prompt", longTokens)

		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.MaxFences = 3
		cfg.Clock = clk
		cfg.LLM = llm
		asr := NewFakeWhisper(clk)
		longWAV := MakeSyntheticWAV("long prompt", 240)
		asr.RegisterWAV(longWAV, "long prompt")
		cfg.ASR = asr
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u1")
		// Fill 3 live fences.
		for i := 0; i < 3; i++ {
			if err := eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: fmt.Sprintf("f-%d", i), Revision: 0}); err != nil {
				t.Fatalf("fence %d failed: %v", i, err)
			}
		}
		// 4th turn preview MUST fail closed without evicting any live fence!
		if _, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: "f-overflow", Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: longWAV,
		}); !errors.Is(err, ErrFenceCapacityFull) {
			t.Fatalf("expected ErrFenceCapacityFull, got %v", err)
		}
		if eng.Registry().FenceCount() != 3 {
			t.Fatalf("live fence evicted! count=%d", eng.Registry().FenceCount())
		}

		// Verify 128-token hard cap and 5-exchange RAM history cap on a fresh engine.
		cfg2 := DefaultEngineConfig()
		cfg2.F2Enabled = false
		cfg2.SpeculationEnabled = false
		cfg2.Arm = capture.ArmS0
		cfg2.Clock = clk
		cfg2.ASR = asr
		cfg2.LLM = llm
		eng2 := NewEngine(cfg2)
		sid2, epoch2, _ := eng2.NewSession("u2")

		for i := 0; i < 7; i++ {
			tid := fmt.Sprintf("turn-%d", i)
			sink := NewRendererSink(sid2, tid, intPtr(0))
			tel, err := eng2.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid2, TurnID: tid, Revision: intPtr(0),
				Arm: capture.ArmS0, Source: "mic", WAV: longWAV,
			}, sink)
			if err != nil {
				t.Fatalf("turn %d failed: %v", i, err)
			}
			if tel.TokensEmitted > MaxAnswerTokens {
				t.Fatalf("exceeded 128-token cap: got %d", tel.TokensEmitted)
			}
			if _, err := eng2.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid2, TurnID: tid, Epoch: epoch2, PlaybackOK: true}); err != nil {
				t.Fatalf("ack %d: %v", i, err)
			}
		}
		if len(eng2.History(sid2)) != MaxSessionHistory {
			t.Fatalf("expected 5-exchange history cap, got %d", len(eng2.History(sid2)))
		}
	})

	t.Run("repeated_draft_failures_degrade_session_to_s0_and_resume_after_completed_draft", func(t *testing.T) {
		clk := NewVirtualClock(1_000_000)
		asr := NewFakeWhisper(clk)
		asr.SetFault(func(req ASRRequest) error {
			if req.IsDraft {
				return errors.New("repeated preview failure")
			}
			return nil
		})
		cfg := DefaultEngineConfig()
		cfg.F2Enabled = false
		cfg.Arm = capture.ArmP300
		cfg.Clock = clk
		cfg.ASR = asr
		eng := NewEngine(cfg)

		sid, _, _ := eng.NewSession("u-degrade")
		wav := MakeSyntheticWAV("What is your name?", 240)

		for i := 0; i < DefaultMaxConsecutiveDraftFailures; i++ {
			tid := fmt.Sprintf("fail-%d", i)
			if res, err := eng.Preview(PreviewRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: tid, Revision: 0,
				Arm: capture.ArmP300, Source: "mic", WAV: wav,
			}); err != nil || !res.Admitted {
				t.Fatalf("preview %d: %+v err=%v", i, res, err)
			}
			if !eng.Registry().WaitIdle(2 * time.Second) {
				t.Fatalf("preview %d did not exit", i)
			}
		}

		info, ok := eng.SessionInfo(sid)
		if !ok || !info.SpeculationDegraded || info.Diagnostic == "" {
			t.Fatalf("expected session degraded to S0 after repeated draft failures, got %+v", info)
		}
		// Next preview must be skipped (falls back to S0).
		skipRes, err := eng.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid, TurnID: "after-degrade", Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: wav,
		})
		if err != nil || skipRes.Admitted {
			t.Fatalf("degraded session must skip previews: %+v err=%v", skipRes, err)
		}

		// Resume after completed draft: verify completed draft is discarded cleanly on revoke.
		asr2 := NewFakeWhisper(clk)
		cfg2 := DefaultEngineConfig()
		cfg2.F2Enabled = false
		cfg2.Arm = capture.ArmP300
		cfg2.Clock = clk
		cfg2.ASR = asr2
		eng2 := NewEngine(cfg2)
		sid2, _, _ := eng2.NewSession("u-completed")
		tid2 := NewUUID()
		celloWAV := MakeSyntheticWAV("Play something on the cello", 240)
		pianoWAV := MakeSyntheticWAV("Play something on the cello actually, make that the piano.", 240)

		if res, err := eng2.Preview(PreviewRequest{
			Version: ProtocolVersion, SessionID: sid2, TurnID: tid2, Revision: 0,
			Arm: capture.ArmP300, Source: "mic", WAV: celloWAV,
		}); err != nil || !res.Admitted {
			t.Fatalf("preview completed: %+v err=%v", res, err)
		}
		// Wait for draft to reach DraftCompleted.
		time.Sleep(15 * time.Millisecond)
		if eng2.Registry().RetainedDraftCount() != 1 {
			t.Fatalf("expected 1 retained completed draft")
		}
		// Revoke AFTER completion -> frees memory immediately and never leaks into final.
		if err := eng2.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid2, TurnID: tid2, Revision: 0}); err != nil {
			t.Fatalf("revoke after completion: %v", err)
		}
		if eng2.Registry().ActiveDraftCount() != 0 || eng2.Registry().CurrentMemoryBytes() != 0 {
			t.Fatalf("completed draft leaked after revoke: active=%d mem=%d", eng2.Registry().ActiveDraftCount(), eng2.Registry().CurrentMemoryBytes())
		}
		sink := NewRendererSink(sid2, tid2, intPtr(1))
		tel, err := eng2.AskToSink(context.Background(), AskRequest{
			Version: ProtocolVersion, SessionID: sid2, TurnID: tid2, Revision: intPtr(1),
			Arm: capture.ArmP300, Source: "mic", WAV: pianoWAV,
		}, sink)
		if err != nil || tel.Promoted || !strings.Contains(strings.ToLower(sink.VisibleText()), "piano") || strings.Contains(strings.ToLower(sink.VisibleText()), "cello") {
			t.Fatalf("post-completion revoke failed: tel=%+v vis=%q err=%v", tel, sink.VisibleText(), err)
		}
	})
}

func TestDeterministicJitterSeedsAcrossArms(t *testing.T) {
	seeds := []int64{7107, 7108, 7109, 42}
	wavStable := MakeSyntheticWAV("What is your name?", 240)
	wavDraft := MakeSyntheticWAV("Suggest a melody for cello", 240)
	wavCorrected := MakeSyntheticWAV("Suggest a melody for cello actually make it piano.", 240)

	for _, seed := range seeds {
		for _, arm := range capture.AllArms {
			clk := NewVirtualClock(1_000_000)
			clk.SetDeterministicJitter(seed, 5_000_000) // up to 5 ms deterministic jitter
			asr := NewFakeWhisper(clk)
			llm := NewFakeQwen(clk)
			cfg := DefaultEngineConfig()
			cfg.F1Enabled = true
			cfg.F2Enabled = false
			cfg.SpeculationEnabled = arm != capture.ArmS0
			cfg.Arm = arm
			cfg.Clock = clk
			cfg.ASR = asr
			cfg.LLM = llm
			eng := NewEngine(cfg)

			sid, epoch, _ := eng.NewSession("u-jitter")

			// 1. Uninterrupted turn.
			t1 := NewUUID()
			if cfg.SpeculationEnabled {
				_, _ = eng.Preview(PreviewRequest{
					Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: 0,
					Arm: arm, Source: "mic", WAV: wavStable,
				})
			}
			s1 := NewRendererSink(sid, t1, intPtr(0))
			if _, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: t1, Revision: intPtr(0),
				Arm: arm, Source: "mic", WAV: wavStable,
			}, s1); err != nil {
				t.Fatalf("seed=%d arm=%s stable ask: %v", seed, arm, err)
			}
			if len(s1.Violations()) > 0 || !s1.PlaybackOK() {
				t.Fatalf("seed=%d arm=%s stable violations=%+v", seed, arm, s1.Violations())
			}
			_, _ = eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t1, Epoch: epoch, PlaybackOK: true})

			// 2. Corrected turn (cello -> piano).
			t2 := NewUUID()
			if cfg.SpeculationEnabled {
				_, _ = eng.Preview(PreviewRequest{
					Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: 0,
					Arm: arm, Source: "mic", WAV: wavDraft,
				})
				_ = eng.Revoke(RevokeRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: 0})
			}
			s2 := NewRendererSink(sid, t2, intPtr(1))
			if _, err := eng.AskToSink(context.Background(), AskRequest{
				Version: ProtocolVersion, SessionID: sid, TurnID: t2, Revision: intPtr(1),
				Arm: arm, Source: "mic", WAV: wavCorrected,
			}, s2); err != nil {
				t.Fatalf("seed=%d arm=%s corrected ask: %v", seed, arm, err)
			}
			vis2 := strings.ToLower(s2.VisibleText())
			if len(s2.Violations()) > 0 || !strings.Contains(vis2, "piano") || strings.Contains(vis2, "cello") {
				t.Fatalf("seed=%d arm=%s corrected output failed: vis=%q viol=%+v", seed, arm, s2.VisibleText(), s2.Violations())
			}
			_, _ = eng.Ack(AckRequest{Version: ProtocolVersion, SessionID: sid, TurnID: t2, Epoch: epoch, PlaybackOK: true})

			// Advance past TTL and verify zero leaked drafts.
			clk.AdvanceMS(2500)
			if !eng.Registry().WaitIdle(2 * time.Second) {
				t.Fatalf("seed=%d arm=%s registry not idle", seed, arm)
			}
			if eng.Registry().ActiveDraftCount() != 0 || eng.Registry().CurrentMemoryBytes() != 0 {
				t.Fatalf("seed=%d arm=%s leak: active=%d mem=%d", seed, arm, eng.Registry().ActiveDraftCount(), eng.Registry().CurrentMemoryBytes())
			}
		}
	}
}
