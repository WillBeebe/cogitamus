package capture

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func testConfig(arm Arm, sampleRate int, mode CaptureMode) Config {
	return Config{
		SampleRate:         sampleRate,
		Arm:                arm,
		Mode:               mode,
		Enabled:            true,
		Consented:          true,
		SourceMic:          true,
		PrivateRoute:       true,
		AckPending:         false,
		BackendCompatible:  true,
		VoiceThreshold:     DefaultVoiceThreshold,
		EndpointGateMS:     EndpointGateMS,
		MaxPreviewsPerTurn: MaxPreviewsPerTurn,
	}
}

func runChunks(t *testing.T, d *Detector, pcm []float32, chunkSize int) []Event {
	t.Helper()
	var all []Event
	for off := 0; off < len(pcm); off += chunkSize {
		end := off + chunkSize
		if end > len(pcm) {
			end = len(pcm)
		}
		chunk := make([]float32, end-off)
		copy(chunk, pcm[off:end])
		ev, err := d.ProcessChunk(chunk)
		if err != nil {
			t.Fatalf("ProcessChunk at offset %d failed: %v", off, err)
		}
		// Mutate caller slice after ProcessChunk to verify no aliasing.
		for i := range chunk {
			chunk[i] = 0.99
		}
		all = append(all, ev...)
	}
	return all
}

func prependSilence(sampleRate, silenceMS int, pcm []float32) []float32 {
	if silenceMS <= 0 {
		return pcm
	}
	n := int(math.Round(float64(silenceMS) * float64(sampleRate) / 1000.0))
	out := make([]float32, n+len(pcm))
	copy(out[n:], pcm)
	return out
}

func TestPauseSweepAll14Pauses(t *testing.T) {
	// All 14 SWARM.md pauses in ms.
	pauses := []int{0, 160, 200, 280, 300, 320, 380, 400, 420, 500, 540, 560, 600, 900}
	sampleRate := 48000
	frameSamples := (FrameMS * sampleRate) / 1000 // 960

	for _, pauseMS := range pauses {
		pauseMS := pauseMS
		t.Run("pause_"+itoa(pauseMS)+"ms", func(t *testing.T) {
			var pcm []float32
			if pauseMS == 0 {
				pcm = SynthesizeUtterance(sampleRate, [][2]int{{400, 330}}, []int{700}, 0.25)
			} else {
				pcm = SynthesizeUtterance(sampleRate, [][2]int{{300, 330}, {300, 523}}, []int{pauseMS, 700}, 0.25)
			}
			pcm = prependSilence(sampleRate, 240, pcm)

			finalsByArm := make(map[Arm][]byte, len(AllArms))

			for _, arm := range AllArms {
				d, err := NewDetector(testConfig(arm, sampleRate, CaptureModeWorklet))
				if err != nil {
					t.Fatalf("NewDetector(%s): %v", arm, err)
				}
				events := runChunks(t, d, pcm, frameSamples)

				var previews, revokes, finals []Event
				for _, e := range events {
					switch e.Kind {
					case EventPreview:
						previews = append(previews, e)
					case EventRevoke:
						revokes = append(revokes, e)
					case EventFinal:
						finals = append(finals, e)
					}
				}

				if len(finals) != 1 {
					t.Fatalf("arm=%s pause=%dms: got %d finals, want 1", arm, pauseMS, len(finals))
				}
				finalEv := finals[0]
				if finalEv.SilenceMS != 560 {
					t.Fatalf("arm=%s pause=%dms: final SilenceMS=%d, want 560", arm, pauseMS, finalEv.SilenceMS)
				}
				finalsByArm[arm] = finalEv.WAV

				trigger := ArmTriggerMS(arm)
				switch {
				case arm == ArmS0:
					if len(previews) != 0 || len(revokes) != 0 {
						t.Fatalf("S0 pause=%dms: got %d previews, %d revokes; want 0, 0", pauseMS, len(previews), len(revokes))
					}
					if finalEv.EligibleRevision != nil {
						t.Fatalf("S0 pause=%dms: expected nil EligibleRevision", pauseMS)
					}
				case pauseMS >= 560:
					// Boundary diagnostic: detector closes at 560 ms before segment 2 resumes.
					if len(previews) != 1 || len(revokes) != 0 {
						t.Fatalf("arm=%s boundary pause=%dms: got %d previews, %d revokes; want 1, 0", arm, pauseMS, len(previews), len(revokes))
					}
					if finalEv.EligibleRevision == nil || *finalEv.EligibleRevision != 0 {
						t.Fatalf("arm=%s boundary pause=%dms: want EligibleRevision=0, got %v", arm, pauseMS, finalEv.EligibleRevision)
					}
					if !EqualPCM16WAV(previews[0].WAV, finalEv.WAV) {
						t.Fatalf("arm=%s boundary pause=%dms: preview WAV != final WAV", arm, pauseMS)
					}
				case pauseMS >= trigger:
					// Mid-utterance pause triggered a preview, which was revoked on resume, then re-armed.
					if len(previews) != 2 || len(revokes) != 1 {
						t.Fatalf("arm=%s pause=%dms: got %d previews, %d revokes; want 2, 1", arm, pauseMS, len(previews), len(revokes))
					}
					if revokes[0].Revision != 0 || revokes[0].NextRevision != 1 {
						t.Fatalf("arm=%s pause=%dms: revoke=%+v, want rev 0->1", arm, pauseMS, revokes[0])
					}
					if previews[1].Revision != 1 {
						t.Fatalf("arm=%s pause=%dms: second preview rev=%d, want 1", arm, pauseMS, previews[1].Revision)
					}
					if finalEv.EligibleRevision == nil || *finalEv.EligibleRevision != 1 {
						t.Fatalf("arm=%s pause=%dms: want EligibleRevision=1, got %v", arm, pauseMS, finalEv.EligibleRevision)
					}
					// Revoked preview (segment 1 only) MUST NOT equal final (segment 1 + 2).
					if EqualPCM16WAV(previews[0].WAV, finalEv.WAV) {
						t.Fatalf("arm=%s pause=%dms: revoked preview unexpectedly matched final WAV", arm, pauseMS)
					}
					// Re-armed preview (rev 1) MUST be byte-identical to final WAV.
					if !EqualPCM16WAV(previews[1].WAV, finalEv.WAV) {
						t.Fatalf("arm=%s pause=%dms: re-armed preview WAV != final WAV", arm, pauseMS)
					}
				default:
					// Pause shorter than trigger (including 0 ms): 0 revokes, 1 preview at end, exact parity.
					if len(previews) != 1 || len(revokes) != 0 {
						t.Fatalf("arm=%s pause=%dms: got %d previews, %d revokes; want 1, 0", arm, pauseMS, len(previews), len(revokes))
					}
					if finalEv.EligibleRevision == nil || *finalEv.EligibleRevision != 0 {
						t.Fatalf("arm=%s pause=%dms: want EligibleRevision=0, got %v", arm, pauseMS, finalEv.EligibleRevision)
					}
					if !EqualPCM16WAV(previews[0].WAV, finalEv.WAV) {
						t.Fatalf("arm=%s pause=%dms: preview WAV != final WAV", arm, pauseMS)
					}
				}
			}

			// Exact byte-for-byte parity across S0 and all speculative arms!
			baseWAV := finalsByArm[ArmS0]
			for _, arm := range AllArms[1:] {
				if !EqualPCM16WAV(baseWAV, finalsByArm[arm]) {
					t.Fatalf("pause=%dms: final WAV for %s differs from S0", pauseMS, arm)
				}
			}
		})
	}
}

func TestAlignedAndOffsetFrames_44k48k_WorkletAndFallback(t *testing.T) {
	sampleRates := []int{44100, 48000, 16000}
	offsetsMS := []int{0, 5, 10, 15}
	chunkModes := []struct {
		name      string
		mode      CaptureMode
		chunkSize int // 0 => exact 20 ms frameSamples
	}{
		{"worklet_20ms", CaptureModeWorklet, 0},
		{"worklet_128", CaptureModeWorklet, 128},
		{"scriptproc_1024", CaptureModeScriptProcessor, 1024},
		{"scriptproc_2048", CaptureModeScriptProcessor, 2048},
		{"scriptproc_4096", CaptureModeScriptProcessor, 4096},
	}

	for _, sr := range sampleRates {
		for _, offMS := range offsetsMS {
			raw := SynthesizeUtterance(sr, [][2]int{{380, 440}}, []int{700}, 0.25)
			pcm := prependSilence(sr, 240+offMS, raw)

			var refFinal []byte
			for _, cm := range chunkModes {
				cs := cm.chunkSize
				if cs == 0 {
					cs = (FrameMS * sr) / 1000
				}
				for _, arm := range AllArms {
					d, err := NewDetector(testConfig(arm, sr, cm.mode))
					if err != nil {
						t.Fatalf("NewDetector(%s,%d): %v", arm, sr, err)
					}
					events := runChunks(t, d, pcm, cs)

					var previewEv *Event
					var finalEv *Event
					for i := range events {
						switch events[i].Kind {
						case EventPreview:
							previewEv = &events[i]
						case EventFinal:
							finalEv = &events[i]
						case EventRevoke:
							t.Fatalf("sr=%d off=%d mode=%s arm=%s: unexpected revoke on uninterrupted turn", sr, offMS, cm.name, arm)
						}
					}
					if finalEv == nil {
						t.Fatalf("sr=%d off=%d mode=%s arm=%s: missing EventFinal", sr, offMS, cm.name, arm)
					}
					if refFinal == nil {
						refFinal = finalEv.WAV
					} else if !EqualPCM16WAV(refFinal, finalEv.WAV) {
						t.Fatalf("sr=%d off=%d mode=%s arm=%s: final WAV mismatch vs reference", sr, offMS, cm.name, arm)
					}
					if arm != ArmS0 {
						if previewEv == nil {
							t.Fatalf("sr=%d off=%d mode=%s arm=%s: missing EventPreview", sr, offMS, cm.name, arm)
						}
						if !EqualPCM16WAV(previewEv.WAV, finalEv.WAV) {
							t.Fatalf("sr=%d off=%d mode=%s arm=%s: preview WAV != final WAV on uninterrupted turn", sr, offMS, cm.name, arm)
						}
						if finalEv.EligibleRevision == nil || *finalEv.EligibleRevision != previewEv.Revision {
							t.Fatalf("sr=%d off=%d mode=%s arm=%s: EligibleRevision mismatch", sr, offMS, cm.name, arm)
						}
					}
				}
			}
		}
	}
}

func TestBudgetExhaustionAnd400msSkips320msGap(t *testing.T) {
	sampleRate := 48000
	frameSamples := (FrameMS * sampleRate) / 1000

	// P5: 320 ms pause + 420 ms pause ("Pick blue [320ms] no green [420ms] actually red").
	p5 := prependSilence(sampleRate, 240,
		SynthesizeUtterance(sampleRate, [][2]int{{300, 330}, {300, 440}, {300, 550}}, []int{320, 420, 700}, 0.25),
	)

	// 300 ms arms trigger on BOTH pauses -> 2 previews revoked -> budget exhausted -> fresh final.
	for _, arm := range []Arm{ArmR300, ArmP300} {
		d, err := NewDetector(testConfig(arm, sampleRate, CaptureModeWorklet))
		if err != nil {
			t.Fatal(err)
		}
		events := runChunks(t, d, p5, frameSamples)
		var previews, revokes, finals []Event
		for _, e := range events {
			switch e.Kind {
			case EventPreview:
				previews = append(previews, e)
			case EventRevoke:
				revokes = append(revokes, e)
			case EventFinal:
				finals = append(finals, e)
			}
		}
		if len(previews) != 2 || len(revokes) != 2 || len(finals) != 1 {
			t.Fatalf("P5 %s: got previews=%d revokes=%d finals=%d; want 2, 2, 1", arm, len(previews), len(revokes), len(finals))
		}
		if d.State().Revision != 2 || d.State().PreviewAttempts != 2 {
			t.Fatalf("P5 %s: state=%+v; want Revision=2 PreviewAttempts=2", arm, d.State())
		}
		if finals[0].EligibleRevision != nil {
			t.Fatalf("P5 %s: expected fresh final (EligibleRevision=nil) after budget exhaustion, got %d", arm, *finals[0].EligibleRevision)
		}
	}

	// 400 ms arms DO NOT trigger on the 320 ms gap!
	// Only the 420 ms pause fires attempt 1 (revoked -> rev 1), leaving budget for attempt 2 on final silence.
	for _, arm := range []Arm{ArmR400, ArmP400} {
		d, err := NewDetector(testConfig(arm, sampleRate, CaptureModeWorklet))
		if err != nil {
			t.Fatal(err)
		}
		events := runChunks(t, d, p5, frameSamples)
		var previews, revokes, finals []Event
		for _, e := range events {
			switch e.Kind {
			case EventPreview:
				previews = append(previews, e)
			case EventRevoke:
				revokes = append(revokes, e)
			case EventFinal:
				finals = append(finals, e)
			}
		}
		if len(previews) != 2 || len(revokes) != 1 || len(finals) != 1 {
			t.Fatalf("P5 %s: got previews=%d revokes=%d finals=%d; want 2, 1, 1", arm, len(previews), len(revokes), len(finals))
		}
		if d.State().Revision != 1 || d.State().PreviewAttempts != 2 {
			t.Fatalf("P5 %s: state=%+v; want Revision=1 PreviewAttempts=2", arm, d.State())
		}
		if finals[0].EligibleRevision == nil || *finals[0].EligibleRevision != 1 {
			t.Fatalf("P5 %s: want EligibleRevision=1, got %v", arm, finals[0].EligibleRevision)
		}
		if !EqualPCM16WAV(previews[1].WAV, finals[0].WAV) {
			t.Fatalf("P5 %s: second preview WAV must match final WAV", arm)
		}
	}

	// H6-5: 500 ms + 540 ms pauses -> 400 ms arms ALSO exhaust budget (2 previews revoked -> fresh final).
	h65 := prependSilence(sampleRate, 240,
		SynthesizeUtterance(sampleRate, [][2]int{{300, 330}, {300, 440}, {300, 550}}, []int{500, 540, 700}, 0.25),
	)
	for _, arm := range []Arm{ArmR400, ArmP400} {
		d, err := NewDetector(testConfig(arm, sampleRate, CaptureModeWorklet))
		if err != nil {
			t.Fatal(err)
		}
		events := runChunks(t, d, h65, frameSamples)
		var previews, revokes, finals []Event
		for _, e := range events {
			switch e.Kind {
			case EventPreview:
				previews = append(previews, e)
			case EventRevoke:
				revokes = append(revokes, e)
			case EventFinal:
				finals = append(finals, e)
			}
		}
		if len(previews) != 2 || len(revokes) != 2 || len(finals) != 1 {
			t.Fatalf("H6-5 %s: got previews=%d revokes=%d finals=%d; want 2, 2, 1", arm, len(previews), len(revokes), len(finals))
		}
		if finals[0].EligibleRevision != nil {
			t.Fatalf("H6-5 %s: expected fresh final (EligibleRevision=nil) when both previews fired & revoked", arm)
		}
	}
}

func TestFirstResumedVoicedFrameRevokesImmediatelyAndAdvancesRevisionOnce(t *testing.T) {
	sampleRate := 48000
	frameSamples := (FrameMS * sampleRate) / 1000

	d, err := NewDetector(testConfig(ArmP300, sampleRate, CaptureModeWorklet))
	if err != nil {
		t.Fatal(err)
	}

	// 200 ms pre-roll (10 frames) + 200 ms speech1 (10 frames) -> frames 10..19 voiced.
	part1 := prependSilence(sampleRate, 200, SynthesizeUtterance(sampleRate, [][2]int{{200, 330}}, []int{420}, 0.25))
	ev1 := runChunks(t, d, part1, frameSamples)
	if len(ev1) != 1 || ev1[0].Kind != EventPreview || ev1[0].Revision != 0 {
		t.Fatalf("expected single preview at rev 0, got %+v", ev1)
	}
	if !d.State().PreviewActive || d.State().Revision != 0 {
		t.Fatalf("expected active preview at rev 0, state=%+v", d.State())
	}

	// Feed 20 consecutive voiced frames (400 ms resumed speech), one frame at a time.
	resumed := SynthesizeUtterance(sampleRate, [][2]int{{400, 523}}, nil, 0.25)
	for f := 0; f < 20; f++ {
		frame := resumed[f*frameSamples : (f+1)*frameSamples]
		ev, err := d.ProcessChunk(frame)
		if err != nil {
			t.Fatal(err)
		}
		if f == 0 {
			// Very first resumed voiced frame MUST revoke immediately and bump revision 0 -> 1.
			if len(ev) != 1 || ev[0].Kind != EventRevoke {
				t.Fatalf("frame 0 of resumed speech: want EventRevoke, got %+v", ev)
			}
			if ev[0].Revision != 0 || ev[0].NextRevision != 1 {
				t.Fatalf("frame 0 revoke revision mismatch: %+v", ev[0])
			}
			if d.State().PreviewActive || d.State().Revision != 1 {
				t.Fatalf("after revoke state=%+v; want PreviewActive=false Revision=1", d.State())
			}
		} else {
			// Subsequent resumed voiced frames MUST NOT revoke again or bump Revision again!
			if len(ev) != 0 {
				t.Fatalf("frame %d of resumed speech: unexpected events %+v", f, ev)
			}
			if d.State().Revision != 1 {
				t.Fatalf("frame %d of resumed speech: Revision drifted to %d, want 1", f, d.State().Revision)
			}
		}
	}
}

func TestFallbackCallbackNeverPeeksAhead(t *testing.T) {
	sampleRate := 48000
	frameSamples := (FrameMS * sampleRate) / 1000 // 960

	// Subtest 1: 240 ms silence already processed, followed by a 4096-sample callback
	// (~85 ms = 4.26 frames) containing [2 silent frames (260, 280ms), 1 voiced frame, 1 silent frame + tail].
	// Total samples after last voiced frame exceed 300 ms, yet frame cursor reaches voiced at 280 ms -> NO preview!
	t.Run("large_callback_overshoots_300ms_but_resumes_at_280ms", func(t *testing.T) {
		d, err := NewDetector(testConfig(ArmP300, sampleRate, CaptureModeScriptProcessor))
		if err != nil {
			t.Fatal(err)
		}
		prefix := prependSilence(sampleRate, 200, SynthesizeUtterance(sampleRate, [][2]int{{200, 330}}, []int{240}, 0.25))
		if ev := runChunks(t, d, prefix, frameSamples); len(ev) != 0 {
			t.Fatalf("unexpected early events: %+v", ev)
		}
		if d.State().SilenceMS != 240 {
			t.Fatalf("SilenceMS=%d, want 240", d.State().SilenceMS)
		}

		// Build 4096-sample callback: 2 silent frames (1920) + 1 voiced frame (960) + 1216 silent samples.
		cb := make([]float32, 4096)
		voicedFrame := SynthesizeUtterance(sampleRate, [][2]int{{20, 523}}, nil, 0.25)
		copy(cb[2*frameSamples:3*frameSamples], voicedFrame)

		ev, err := d.ProcessChunk(cb)
		if err != nil {
			t.Fatal(err)
		}
		if len(ev) != 0 {
			t.Fatalf("expected 0 events (no premature preview using callback length), got %+v", ev)
		}
		if d.State().PreviewAttempts != 0 || d.State().Revision != 0 {
			t.Fatalf("unexpected preview or revision bump: %+v", d.State())
		}
	})

	// Subtest 2: 280 ms silence processed, then a 4096-sample callback has
	// [1 silent frame (300ms -> preview), 1 voiced frame (320ms -> revoke), 2 silent frames].
	// Preview MUST fire on frame 1 using ONLY audio up to cursorEnd (not future voiced frame),
	// and revoke MUST fire immediately on frame 2 inside the same callback!
	t.Run("large_callback_preview_then_revoke_in_same_chunk", func(t *testing.T) {
		d, err := NewDetector(testConfig(ArmP300, sampleRate, CaptureModeScriptProcessor))
		if err != nil {
			t.Fatal(err)
		}
		prefix := prependSilence(sampleRate, 200, SynthesizeUtterance(sampleRate, [][2]int{{200, 330}}, []int{280}, 0.25))
		if ev := runChunks(t, d, prefix, frameSamples); len(ev) != 0 {
			t.Fatalf("unexpected early events: %+v", ev)
		}

		// Reference preview from exact 20 ms aligned stream (without any future voiced samples).
		dRef, _ := NewDetector(testConfig(ArmP300, sampleRate, CaptureModeWorklet))
		runChunks(t, dRef, prefix, frameSamples)
		refEv, err := dRef.ProcessChunk(make([]float32, frameSamples))
		if err != nil || len(refEv) != 1 || refEv[0].Kind != EventPreview {
			t.Fatalf("reference preview failed: ev=%+v err=%v", refEv, err)
		}

		// Oversized 4096-sample fallback chunk with voiced resume on the 2nd frame.
		cb := make([]float32, 4096)
		voicedFrame := SynthesizeUtterance(sampleRate, [][2]int{{20, 660}}, nil, 0.35)
		copy(cb[frameSamples:2*frameSamples], voicedFrame)

		ev, err := d.ProcessChunk(cb)
		if err != nil {
			t.Fatal(err)
		}
		if len(ev) != 2 || ev[0].Kind != EventPreview || ev[1].Kind != EventRevoke {
			t.Fatalf("want [EventPreview, EventRevoke], got %+v", ev)
		}
		if ev[1].Frame != ev[0].Frame+1 {
			t.Fatalf("revoke frame %d != preview frame %d + 1", ev[1].Frame, ev[0].Frame)
		}
		if !EqualPCM16WAV(ev[0].WAV, refEv[0].WAV) {
			t.Fatalf("fallback preview WAV leaked future samples from oversized callback")
		}
	})

	// Subtest 3: 540 ms silence processed, then a 4096-sample callback has
	// [1 silent frame (560ms endpoint), 3 voiced frames].
	// Endpoint MUST fire at 560 ms and NEVER absorb post-endpoint speech from the same callback!
	t.Run("large_callback_endpoint_stops_at_cursor", func(t *testing.T) {
		d, err := NewDetector(testConfig(ArmS0, sampleRate, CaptureModeScriptProcessor))
		if err != nil {
			t.Fatal(err)
		}
		prefix := prependSilence(sampleRate, 200, SynthesizeUtterance(sampleRate, [][2]int{{200, 330}}, []int{540}, 0.25))
		runChunks(t, d, prefix, frameSamples)

		dRef, _ := NewDetector(testConfig(ArmS0, sampleRate, CaptureModeWorklet))
		runChunks(t, dRef, prefix, frameSamples)
		refEv, _ := dRef.ProcessChunk(make([]float32, frameSamples))
		if len(refEv) != 1 || refEv[0].Kind != EventFinal {
			t.Fatalf("expected reference final, got %+v", refEv)
		}

		cb := make([]float32, 4096)
		postSpeech := SynthesizeUtterance(sampleRate, [][2]int{{60, 770}}, nil, 0.4)
		copy(cb[frameSamples:frameSamples+len(postSpeech)], postSpeech)

		ev, err := d.ProcessChunk(cb)
		if err != nil {
			t.Fatal(err)
		}
		if len(ev) != 1 || ev[0].Kind != EventFinal {
			t.Fatalf("want single EventFinal, got %+v", ev)
		}
		if !EqualPCM16WAV(ev[0].WAV, refEv[0].WAV) {
			t.Fatalf("final WAV differed when post-endpoint speech appeared in same fallback callback")
		}
	})
}

func TestSpeculationEligibilityAndMinVoicedFrames(t *testing.T) {
	sampleRate := 48000
	frameSamples := (FrameMS * sampleRate) / 1000
	pcm := prependSilence(sampleRate, 240, SynthesizeUtterance(sampleRate, [][2]int{{300, 440}}, []int{700}, 0.25))

	// Baseline S0 WAV.
	dBase, _ := NewDetector(testConfig(ArmS0, sampleRate, CaptureModeWorklet))
	baseEv := runChunks(t, dBase, pcm, frameSamples)
	baseWAV := baseEv[0].WAV

	ineligibleCases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"disabled", func(c *Config) { c.Enabled = false }},
		{"unconsented_denied", func(c *Config) { c.Consented = false }},
		{"typed_or_manual_or_sample_non_mic", func(c *Config) { c.SourceMic = false }},
		{"public_or_offline_non_private", func(c *Config) { c.PrivateRoute = false }},
		{"ack_pending", func(c *Config) { c.AckPending = true }},
		{"incompatible_backend", func(c *Config) { c.BackendCompatible = false }},
	}

	for _, tc := range ineligibleCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(ArmP300, sampleRate, CaptureModeWorklet)
			tc.mutate(&cfg)
			d, err := NewDetector(cfg)
			if err != nil {
				t.Fatal(err)
			}
			ev := runChunks(t, d, pcm, frameSamples)
			if len(ev) != 1 || ev[0].Kind != EventFinal {
				t.Fatalf("%s: expected only EventFinal (baseline S0 behavior), got %+v", tc.name, ev)
			}
			if ev[0].EligibleRevision != nil {
				t.Fatalf("%s: expected nil EligibleRevision", tc.name)
			}
			if !EqualPCM16WAV(baseWAV, ev[0].WAV) {
				t.Fatalf("%s: final WAV must equal S0", tc.name)
			}
		})
	}

	// Fewer than MinVoicedFrames (4 frames = 80 ms) MUST NOT trigger preview, even on P300.
	shortPCM := prependSilence(sampleRate, 240, SynthesizeUtterance(sampleRate, [][2]int{{80, 440}}, []int{700}, 0.25))
	dShort, _ := NewDetector(testConfig(ArmP300, sampleRate, CaptureModeWorklet))
	shortEv := runChunks(t, dShort, shortPCM, frameSamples)
	if len(shortEv) != 1 || shortEv[0].Kind != EventFinal {
		t.Fatalf("short (<5 voiced frames): expected only EventFinal, got %+v", shortEv)
	}
	if dShort.State().VoicedFrames != 4 {
		t.Fatalf("short VoicedFrames=%d, want 4", dShort.State().VoicedFrames)
	}
}

func TestAudioHelpersAndWAVValidation(t *testing.T) {
	// TrimSlice preserves 220 ms onset and 160 ms release and never aliases source.
	sr := 48000
	ring := make([]float32, 2*sr) // 2 seconds
	for i := range ring {
		ring[i] = float32(i) / float32(len(ring))
	}
	firstVoiced := int(0.5 * float64(sr)) // 500 ms -> onset at 280 ms (13440)
	lastVoiced := int(1.0 * float64(sr))  // 1000 ms -> release at 1160 ms (55680)
	trimmed := TrimSlice(ring, sr, firstVoiced, lastVoiced)
	wantLen := (1160 - 280) * sr / 1000
	if len(trimmed) != wantLen {
		t.Fatalf("TrimSlice len=%d, want %d", len(trimmed), wantLen)
	}
	firstOrig := trimmed[0]
	// Mutating live ring must not mutate trimmed copy.
	ring[13440] = -1.0
	if trimmed[0] != firstOrig {
		t.Fatalf("TrimSlice aliased live ring buffer")
	}

	// Clamping to [0, len(samples)].
	clamped := TrimSlice(ring[:sr], sr, 100, sr-100)
	if len(clamped) != sr {
		t.Fatalf("clamped TrimSlice len=%d, want %d", len(clamped), sr)
	}

	// ResampleSinc identity copy for 16000 -> 16000.
	orig16 := SynthesizeUtterance(16000, [][2]int{{100, 440}}, nil, 0.3)
	id := ResampleSinc(orig16, 16000, 16000)
	if !reflect.DeepEqual(orig16, id) {
		t.Fatalf("ResampleSinc 16k->16k not identical")
	}
	orig16[0] = 0.99
	if id[0] == 0.99 {
		t.Fatalf("ResampleSinc 16k->16k aliased input")
	}

	// ResampleSinc 44100 -> 16000 and 48000 -> 16000 exact length & energy preservation.
	for _, srcRate := range []int{44100, 48000} {
		tone := SynthesizeUtterance(srcRate, [][2]int{{200, 440}}, nil, 0.5)
		rs := ResampleSinc(tone, srcRate, CanonicalSampleRate)
		wantSamples := 200 * CanonicalSampleRate / 1000 // 3200
		if len(rs) != wantSamples {
			t.Fatalf("ResampleSinc %d->16000 len=%d, want %d", srcRate, len(rs), wantSamples)
		}
		rms := frameRMS(rs[320 : len(rs)-320])
		wantRMS := float32(0.5 / math.Sqrt2)
		if math.Abs(float64(rms-wantRMS)) > 0.02 {
			t.Fatalf("ResampleSinc %d->16000 rms=%f, want ~%f", srcRate, rms, wantRMS)
		}
	}

	// Encode / Decode / EqualPCM16WAV validation checks.
	wav, err := BuildCanonicalWAV(SynthesizeUtterance(48000, [][2]int{{100, 440}}, nil, 0.4), 48000)
	if err != nil {
		t.Fatalf("BuildCanonicalWAV: %v", err)
	}
	pcm, rate, err := DecodeAndValidateWAVPCM16(wav, DefaultMaxWAVBytes)
	if err != nil || rate != CanonicalSampleRate || len(pcm) != 1600 {
		t.Fatalf("DecodeAndValidateWAVPCM16: rate=%d len=%d err=%v", rate, len(pcm), err)
	}
	if !EqualPCM16WAV(wav, append([]byte(nil), wav...)) {
		t.Fatalf("EqualPCM16WAV failed on identical copies")
	}

	// Single-bit PCM mutation must fail EqualPCM16WAV.
	mutated := append([]byte(nil), wav...)
	mutated[WAVHeaderBytes+10] ^= 0x01
	if EqualPCM16WAV(wav, mutated) {
		t.Fatalf("EqualPCM16WAV returned true for mutated PCM")
	}

	// Bounded size rejection.
	if _, _, err := DecodeAndValidateWAVPCM16(wav, len(wav)-1); err == nil {
		t.Fatalf("expected maxBytes error")
	}

	// Corrupt sample rate in header (48000 instead of 16000).
	badRate := append([]byte(nil), wav...)
	binary.LittleEndian.PutUint32(badRate[24:28], 48000)
	if _, _, err := DecodeAndValidateWAVPCM16(badRate, DefaultMaxWAVBytes); err == nil {
		t.Fatalf("expected non-16kHz header rejection")
	}
	if EqualPCM16WAV(badRate, badRate) {
		t.Fatalf("EqualPCM16WAV must reject invalid non-canonical headers even when byte-identical")
	}

	// EncodeWAVPCM16 rejects non-16kHz and NaN.
	if _, err := EncodeWAVPCM16([]float32{0}, 48000); err == nil {
		t.Fatalf("expected error encoding non-canonical rate")
	}
	if _, err := EncodeWAVPCM16([]float32{float32(math.NaN())}, CanonicalSampleRate); err == nil {
		t.Fatalf("expected error encoding NaN sample")
	}
}

func TestGoVsFariPolicyEquivalence(t *testing.T) {
	// Verify compiled policy_gen.go SHA-256 matches policy.fari on disk.
	rawPolicy, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatalf("read policy.fari: %v", err)
	}
	sum := sha256.Sum256(rawPolicy)
	if got, want := PolicySourceSHA256(), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("policy_gen.go SourceSHA256=%s does not match policy.fari SHA256=%s (run go generate)", got, want)
	}

	bools := []bool{false, true}

	// 1. Exhaustive should_revoke (4 cases).
	for _, pa := range bools {
		for _, fv := range bools {
			got := ShouldRevoke(pa, fv)
			want := shouldRevokeRef(pa, fv)
			if got != want {
				t.Fatalf("ShouldRevoke(%v,%v) = %v, want %v", pa, fv, got, want)
			}
		}
	}

	// 2. Exhaustive is_eligible_for_speculation (16 cases).
	for _, mic := range bools {
		for _, priv := range bools {
			for _, ack := range bools {
				for _, compat := range bools {
					got := IsEligibleForSpeculation(mic, priv, ack, compat)
					want := isEligibleForSpeculationRef(mic, priv, ack, compat)
					if got != want {
						t.Fatalf("IsEligibleForSpeculation(%v,%v,%v,%v) = %v, want %v", mic, priv, ack, compat, got, want)
					}
				}
			}
		}
	}

	// 3. Exhaustive endpoint_reached over boundary durations.
	silences := []int{-20, 0, 280, 300, 400, 540, 550, 560, 600, 1_000_000_001}
	gates := []int{-1, 0, 550, 560, 1_000_000_001}
	for _, active := range bools {
		for _, sil := range silences {
			for _, gate := range gates {
				got := EndpointReached(active, sil, gate)
				want := endpointReachedRef(active, sil, gate)
				if got != want {
					t.Fatalf("EndpointReached(%v,%d,%d) = %v, want %v", active, sil, gate, got, want)
				}
			}
		}
	}

	// 4. Full boolean & boundary matrix for can_preview.
	voicedCounts := []int{-1, 0, 4, 5, 6, 1_000_000_001}
	silenceVals := []int{-1, 0, 280, 300, 380, 400, 540}
	triggerVals := []int{-1, 0, 300, 400}
	attemptVals := []int{-1, 0, 1, 2, 3}
	maxAttemptVals := []int{0, 2}

	for _, enabled := range bools {
		for _, consented := range bools {
			for _, active := range bools {
				for _, previewActive := range bools {
					for _, ackPending := range bools {
						for _, vf := range voicedCounts {
							for _, sil := range silenceVals {
								for _, trig := range triggerVals {
									for _, att := range attemptVals {
										for _, maxAtt := range maxAttemptVals {
											got := CanPreview(enabled, consented, active, vf, sil, trig, att, maxAtt, previewActive, ackPending)
											want := canPreviewRef(enabled, consented, active, vf, sil, trig, att, maxAtt, previewActive, ackPending)
											if got != want {
												t.Fatalf("CanPreview(%v,%v,%v,%d,%d,%d,%d,%d,%v,%v) = %v, want %v",
													enabled, consented, active, vf, sil, trig, att, maxAtt, previewActive, ackPending, got, want)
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
	}
}

func TestManifestMatchesSWARMSpec(t *testing.T) {
	manifestPath := filepath.Join("..", "testdata", "manifest.json")
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	// Ensure no machine-specific paths leaked into manifest.
	if strings.Contains(string(raw), "/home/") || strings.Contains(string(raw), "/Users/") {
		t.Fatalf("manifest contains machine-specific path")
	}

	m, err := LoadManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadManifest: %v", err)
	}

	splitCounts := map[string]int{}
	groupPauses := map[string][][]int{}
	confirmClusters := map[string]bool{}

	for _, c := range m.Cases {
		if c.Provenance != "synthetic-spec-offline" {
			t.Fatalf("case %s: provenance=%q, want synthetic-spec-offline", c.ID, c.Provenance)
		}
		splitCounts[c.Split]++
		groupPauses[c.Group] = append(groupPauses[c.Group], c.PausesMS)
		switch c.Split {
		case "pilot":
			if !c.Scored {
				t.Fatalf("pilot case %s must be scored", c.ID)
			}
		case "confirm":
			if !c.Scored {
				t.Fatalf("confirm case %s must be scored", c.ID)
			}
			confirmClusters[c.SourceCluster] = true
		case "boundary":
			if c.Scored {
				t.Fatalf("boundary case %s must not be scored", c.ID)
			}
		default:
			t.Fatalf("unexpected split %q on case %s", c.Split, c.ID)
		}
	}

	if splitCounts["pilot"] != 5 || splitCounts["confirm"] != 30 || splitCounts["boundary"] != 3 {
		t.Fatalf("split counts=%v; want pilot=5 confirm=30 boundary=3", splitCounts)
	}
	if len(confirmClusters) != 30 {
		t.Fatalf("confirm distinct source_clusters=%d, want 30", len(confirmClusters))
	}

	wantGroupPauses := map[string][][]int{
		"P1": {{0}},
		"P2": {{0}},
		"P3": {{420}},
		"P4": {{500}},
		"P5": {{320, 420}},
		"H1": {{0}, {0}, {0}, {0}, {0}},
		"H2": {{0}, {0}, {0}, {0}, {0}},
		"H3": {{320}, {380}, {420}, {500}, {540}},
		"H4": {{280}, {300}, {400}, {420}, {500}},
		"H5": {{0}, {200}, {320}, {420}, {500}},
		"H6": {{300, 420}, {320, 500}, {400, 420}, {420, 500}, {500, 540}},
		"X1": {{560}, {600}, {900}},
	}
	for group, want := range wantGroupPauses {
		if got := groupPauses[group]; !reflect.DeepEqual(got, want) {
			t.Fatalf("group %s pauses=%v, want %v", group, got, want)
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
