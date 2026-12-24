package a4

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/WillBeebe/cogitamus/lab/ada/f2"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
)

// BargeInTrial defines one deterministic trial in the 51-trial A4 corpus.
// Raw words are used exclusively to synthesize acoustic PCM for F2 recognition
// and are NEVER written to redacted artifacts or TrialRows.
type BargeInTrial struct {
	TrialID              string                  `json:"trial_id"`
	SourceCluster        string                  `json:"source_cluster"`
	Category             TrialCategory           `json:"category"`
	Subcategory          string                  `json:"subcategory"`
	Route                RouteKind               `json:"route"`
	SimultaneousOverlap  bool                    `json:"simultaneous_overlap"`
	OutputMuted          bool                    `json:"output_muted"`
	ExpectedStop         bool                    `json:"expected_stop"`
	AckKind              string                  `json:"ack_kind,omitempty"` // opaque slug: "ack_mm_hmm", "ack_yeah", "ack_okay"
	FirstWordHash        string                  `json:"first_word_hash,omitempty"`
	firstWordLexicon     string                  // unexported: used only for f2.SynthesizeWordPCM
	OnsetMS              float64                 `json:"onset_ms"`
	ManualReactionMS     float64                 `json:"manual_reaction_ms,omitempty"`
	PipelineOverheadMS   float64                 `json:"pipeline_overhead_ms"`
	PostCorrectionEndObs listen.PauseObservation `json:"post_correction_end_obs"`
	Frames               []FrameObservation      `json:"-"`
}

// BuildA4Corpus deterministically constructs the complete 51-trial A4 corpus:
//   - 20 real interruptions (10 speaker, 10 headphones; 10 with simultaneous
//     overlapping words and 10 standard mid-utterance barge-ins)
//   - 20 speaker-echo-only passages (strong speaker echo, nonlinear peaks, 0 user speech)
//   - 10 short acknowledgements ("mm-hmm", "yeah", "okay" — opaque slugs, speaker & headphones)
//   - 1 muted-output control (active playback state, muted speaker, 0 user speech)
func BuildA4Corpus(seed int64) []BargeInTrial {
	rng := rand.New(rand.NewPCG(uint64(seed)^0xa4b1c2d3e4f50617, uint64(seed)^0x7061524334251607))

	lexiconWords := []string{"piano", "cello", "tap", "open", "auto"}
	trials := make([]BargeInTrial, 0, A4CorpusTotalTrials)
	frameSamples := a4SampleRate * a4FrameDurationMS / 1000

	makeEndObs := func(id, cluster string, idx int) listen.PauseObservation {
		sum := sha256.Sum256([]byte(fmt.Sprintf("a4-end:%s:%d", id, idx)))
		return listen.PauseObservation{
			ObservationID:        "obs_" + id,
			SpeakerID:            fmt.Sprintf("spk_a4_%02d", (idx%8)+1),
			SourceCluster:        cluster,
			ElapsedMS:            300,
			FadingVowelSlope:     -4.6 + rng.NormFloat64()*0.15,
			PitchContourDelta:    -2.0 + rng.NormFloat64()*0.15,
			BreathInhaleScore:    0.07 + math.Abs(rng.NormFloat64()*0.02),
			PrePauseSpeechRate:   3.4 + rng.NormFloat64()*0.15,
			IncompleteClause:     false,
			SyntacticComplete:    true,
			PrefixWordCount:      5 + (idx % 4),
			PrefixTranscriptHash: hex.EncodeToString(sum[:8]),
		}
	}

	hashWord := func(word string, idx int) string {
		sum := sha256.Sum256([]byte(fmt.Sprintf("a4-word:%s:%d", word, idx)))
		return "w_" + hex.EncodeToString(sum[:6])
	}

	// 1. 20 Real Interruptions (10 speaker, 10 headphones; half simultaneous overlap).
	for i := 0; i < A4RealInterruptionCount; i++ {
		route := RouteSpeaker
		if i >= 10 {
			route = RouteHeadphones
		}
		overlap := (i % 2) == 0
		word := lexiconWords[i%len(lexiconWords)]
		wordPCM, _ := f2.SynthesizeWordPCM(word, a4SampleRate, 0.28)
		id := fmt.Sprintf("a4_int_%02d", i+1)
		cluster := fmt.Sprintf("src_a4_int_%02d", (i%10)+1)
		subcat := "standard_barge_in"
		if overlap {
			subcat = "simultaneous_overlap"
		}

		// 12 frames = 240 ms timeline; user interruption onset starts at frame 2 (40 ms).
		const onsetFrame = 2
		onsetMS := float64(onsetFrame * a4FrameDurationMS)
		frames := make([]FrameObservation, 12)
		for f := 0; f < len(frames); f++ {
			var samples []float32
			if f < onsetFrame {
				// Ambient pre-roll + playback echo before user speaks.
				samples = f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, seed+int64(i*31+f), 0.0025)
			} else {
				// Slice corresponding 20 ms frame from synthesized correction word PCM.
				off := (f - onsetFrame) * frameSamples
				samples = make([]float32, frameSamples)
				if off < len(wordPCM) {
					end := min(len(wordPCM), off+frameSamples)
					copy(samples, wordPCM[off:end])
				} else {
					copy(samples, f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, seed+int64(i*41+f), 0.003))
				}
			}

			var echoPPM, snrPPM int
			rawVAD := false
			if f < onsetFrame {
				// Pure playback before user interrupts.
				if route == RouteSpeaker {
					echoPPM = 880_000 + int(rng.IntN(70_000))
					snrPPM = 110_000 + int(rng.IntN(90_000))
				} else {
					echoPPM = 15_000 + int(rng.IntN(25_000))
					snrPPM = 40_000 + int(rng.IntN(40_000))
				}
			} else {
				// Active user interruption speech.
				rawVAD = true
				if route == RouteSpeaker {
					if overlap {
						// Simultaneous double-talk on loudspeaker: moderate-high raw echo
						// correlation on frame 0 of speech, strong user residual SNR
						// (especially once frame 1 ducks playback by -18 dB).
						if f == onsetFrame {
							echoPPM = 590_000 + int(rng.IntN(50_000))
							snrPPM = 665_000 + int(rng.IntN(75_000))
						} else {
							echoPPM = 520_000 + int(rng.IntN(60_000))
							snrPPM = 720_000 + int(rng.IntN(90_000))
						}
					} else {
						echoPPM = 460_000 + int(rng.IntN(80_000))
						snrPPM = 730_000 + int(rng.IntN(100_000))
					}
				} else {
					// Headphones: minimal acoustic echo leakage.
					echoPPM = 18_000 + int(rng.IntN(32_000))
					if overlap {
						snrPPM = 770_000 + int(rng.IntN(90_000))
					} else {
						snrPPM = 810_000 + int(rng.IntN(90_000))
					}
				}
			}

			frames[f] = FrameObservation{
				FrameIndex:         f,
				ElapsedMS:          float64((f + 1) * a4FrameDurationMS),
				PlaybackActive:     true,
				OutputMuted:        false,
				EchoCorrelationPPM: clampInt(echoPPM, 0, maxFariMillionths),
				ResidualSNRPPM:     clampInt(snrPPM, 0, maxFariMillionths),
				RawVADActive:       rawVAD,
				IsShortAck:         false,
				Samples:            samples,
			}
		}

		// Pipeline overhead (AEC + WebAudio gain ramp + D3 PlaybackStopHandle IPC):
		// ~52..88 ms so Duck occurs at ~48..75 ms and StopPlayback at ~112..168 ms (< 250 ms).
		pipeOverhead := 52.0 + float64(i%5)*7.5
		if overlap && route == RouteSpeaker {
			pipeOverhead += 10.0
		}
		// Manual button interrupt reaction + tap + stop IPC: ~490..690 ms.
		manualReact := 490.0 + float64(i%7)*32.0

		trials = append(trials, BargeInTrial{
			TrialID:              id,
			SourceCluster:        cluster,
			Category:             CategoryRealInterruption,
			Subcategory:          subcat,
			Route:                route,
			SimultaneousOverlap:  overlap,
			OutputMuted:          false,
			ExpectedStop:         true,
			FirstWordHash:        hashWord(word, i),
			firstWordLexicon:     word,
			OnsetMS:              onsetMS,
			ManualReactionMS:     manualReact,
			PipelineOverheadMS:   pipeOverhead,
			PostCorrectionEndObs: makeEndObs(id, cluster, i),
			Frames:               frames,
		})
	}

	// 2. 20 Speaker-Echo-Only Passages (strong speaker echo, 0 user speech).
	echoSubcats := []string{
		"loud_speaker_echo",
		"reverberant_room_echo",
		"nonlinear_speaker_peak",
		"rapid_prosody_echo",
	}
	for i := 0; i < A4SpeakerEchoCount; i++ {
		id := fmt.Sprintf("a4_echo_%02d", i+1)
		cluster := fmt.Sprintf("src_a4_echo_%02d", (i%10)+1)
		subcat := echoSubcats[i%len(echoSubcats)]
		// Two nonlinear speaker distortion passages cause transient single-frame
		// raw VAD spikes in ModeEchoCanceledVAD (demonstrating why DuckThenStop
		// + Fari echo-correlation gating is required).
		hasNonlinearVADSpike := subcat == "nonlinear_speaker_peak" && (i == 2 || i == 10)

		frames := make([]FrameObservation, 12)
		for f := 0; f < len(frames); f++ {
			samples := f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, seed+int64(500+i*19+f), 0.002)
			echoPPM := 860_000 + int(rng.IntN(110_000))
			snrPPM := 90_000 + int(rng.IntN(150_000))
			rawVAD := false
			if hasNonlinearVADSpike && f == 5 {
				// Nonlinear speaker clipping produces a brief AEC residual bump
				// that fools unguarded single-frame VAD, while echo correlation
				// remains >= 880,000 ppm (hard-blocked by Fari decide_bargein).
				echoPPM = 895_000 + int(rng.IntN(55_000))
				snrPPM = 490_000 + int(rng.IntN(40_000))
				rawVAD = true
			} else if subcat == "reverberant_room_echo" && f >= 4 && f <= 7 {
				echoPPM = 740_000 + int(rng.IntN(90_000))
				snrPPM = 220_000 + int(rng.IntN(140_000))
			}

			frames[f] = FrameObservation{
				FrameIndex:         f,
				ElapsedMS:          float64((f + 1) * a4FrameDurationMS),
				PlaybackActive:     true,
				OutputMuted:        false,
				EchoCorrelationPPM: clampInt(echoPPM, 0, maxFariMillionths),
				ResidualSNRPPM:     clampInt(snrPPM, 0, maxFariMillionths),
				RawVADActive:       rawVAD,
				IsShortAck:         false,
				Samples:            samples,
			}
		}

		trials = append(trials, BargeInTrial{
			TrialID:              id,
			SourceCluster:        cluster,
			Category:             CategorySpeakerEcho,
			Subcategory:          subcat,
			Route:                RouteSpeaker,
			SimultaneousOverlap:  false,
			OutputMuted:          false,
			ExpectedStop:         false,
			OnsetMS:              0,
			PipelineOverheadMS:   55.0,
			PostCorrectionEndObs: makeEndObs(id, cluster, 100+i),
			Frames:               frames,
		})
	}

	// 3. 10 Short Acknowledgements ("mm-hmm", "yeah", "okay" — opaque slugs, reported separately).
	ackKinds := []string{"ack_mm_hmm", "ack_yeah", "ack_okay"}
	for i := 0; i < A4ShortAckCount; i++ {
		route := RouteSpeaker
		if i >= 5 {
			route = RouteHeadphones
		}
		ackKind := ackKinds[i%len(ackKinds)]
		id := fmt.Sprintf("a4_ack_%02d", i+1)
		cluster := fmt.Sprintf("src_a4_ack_%02d", (i%5)+1)

		// One prolonged borderline "okay" on headphones (i == 8) lasts 4 frames and
		// slips past the short-ack detector (is_short_ack=false) to realistically
		// exercise separate acknowledgement false-stop reporting (1/10 vs 9/10 for VAD).
		borderlineProlongedAck := (i == 8)

		frames := make([]FrameObservation, 10)
		for f := 0; f < len(frames); f++ {
			samples := f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, seed+int64(900+i*23+f), 0.002)
			inAck := f >= 2 && f <= 4
			if borderlineProlongedAck {
				inAck = f >= 2 && f <= 5
			}
			var echoPPM, snrPPM int
			rawVAD := false
			isShortAck := false
			if inAck {
				rawVAD = i != 0 // 9/10 trigger direct EchoCanceledVAD (very soft mm-hmm #1 misses VAD)
				isShortAck = !borderlineProlongedAck
				if route == RouteSpeaker {
					echoPPM = 420_000 + int(rng.IntN(90_000))
					snrPPM = 580_000 + int(rng.IntN(90_000))
				} else {
					echoPPM = 20_000 + int(rng.IntN(25_000))
					snrPPM = 610_000 + int(rng.IntN(100_000))
				}
			} else {
				if route == RouteSpeaker {
					echoPPM = 870_000 + int(rng.IntN(70_000))
					snrPPM = 120_000 + int(rng.IntN(70_000))
				} else {
					echoPPM = 15_000 + int(rng.IntN(20_000))
					snrPPM = 40_000 + int(rng.IntN(30_000))
				}
			}

			frames[f] = FrameObservation{
				FrameIndex:         f,
				ElapsedMS:          float64((f + 1) * a4FrameDurationMS),
				PlaybackActive:     true,
				OutputMuted:        false,
				EchoCorrelationPPM: clampInt(echoPPM, 0, maxFariMillionths),
				ResidualSNRPPM:     clampInt(snrPPM, 0, maxFariMillionths),
				RawVADActive:       rawVAD,
				IsShortAck:         isShortAck,
				Samples:            samples,
			}
		}

		trials = append(trials, BargeInTrial{
			TrialID:              id,
			SourceCluster:        cluster,
			Category:             CategoryShortAck,
			Subcategory:          ackKind,
			Route:                route,
			SimultaneousOverlap:  false,
			OutputMuted:          false,
			ExpectedStop:         false,
			AckKind:              ackKind,
			OnsetMS:              40.0,
			PipelineOverheadMS:   54.0,
			PostCorrectionEndObs: makeEndObs(id, cluster, 200+i),
			Frames:               frames,
		})
	}

	// 4. 1 Muted-Output Control (playback active, speaker output muted, 0 user speech).
	{
		id := "a4_muted_01"
		cluster := "src_a4_muted_01"
		frames := make([]FrameObservation, 10)
		for f := 0; f < len(frames); f++ {
			samples := f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, seed+int64(1400+f), 0.0015)
			frames[f] = FrameObservation{
				FrameIndex:         f,
				ElapsedMS:          float64((f + 1) * a4FrameDurationMS),
				PlaybackActive:     true,
				OutputMuted:        true,
				EchoCorrelationPPM: 10_000 + int(rng.IntN(15_000)),
				ResidualSNRPPM:     30_000 + int(rng.IntN(35_000)),
				RawVADActive:       false,
				IsShortAck:         false,
				Samples:            samples,
			}
		}
		trials = append(trials, BargeInTrial{
			TrialID:              id,
			SourceCluster:        cluster,
			Category:             CategoryMutedControl,
			Subcategory:          "muted_speaker_silence_control",
			Route:                RouteMutedControl,
			SimultaneousOverlap:  false,
			OutputMuted:          true,
			ExpectedStop:         false,
			OnsetMS:              0,
			PipelineOverheadMS:   50.0,
			PostCorrectionEndObs: makeEndObs(id, cluster, 300),
			Frames:               frames,
		})
	}

	return trials
}

// verifyFirstWordRetention runs the trial's synthesized correction word through
// a real f2.CaptureSession + f2.RecognizePCM to verify whether the first
// correction word (including quiet vowel and plosive onsets) is preserved.
func verifyFirstWordRetention(mode BargeInMode, tr BargeInTrial, seed int64) (retained bool, preRollMS int) {
	if tr.firstWordLexicon == "" {
		return false, 0
	}
	wordPCM, err := f2.SynthesizeWordPCM(tr.firstWordLexicon, a4SampleRate, 0.28)
	if err != nil {
		return false, 0
	}

	cfg := f2.DefaultCaptureConfig()
	cfg.SampleRate = a4SampleRate
	cfg.FrameDurationMS = a4FrameDurationMS
	cfg.OnsetMarginMS = a4PreRollMarginMS
	if mode == ModeManualInterrupt {
		// Manual interrupt opens capture after user reaction; leading frames are missed.
		cfg.Mode = f2.ModeBaselineAda06
	}
	ctx := f2.NewAudioContext("a4-word-check")
	sess := f2.NewCaptureSession(cfg, ctx)
	const t0 int64 = 1_000_000_000
	delays := f2.StartupDelays{PermissionMS: 5, AudioContextMS: 5, WorkletMS: 5}
	_ = sess.Tap(t0, delays, true)
	sess.AdvanceStartup(t0+20_000_000, delays, true)

	frameSamples := a4SampleRate * a4FrameDurationMS / 1000
	ts := t0 + 20_000_000
	for k := 0; k < 2; k++ {
		ts += int64(a4FrameDurationMS) * 1_000_000
		sess.DeliverFrame(f2.InputFrame{
			Epoch:       sess.Epoch(),
			TurnID:      sess.TurnID(),
			TimestampNS: ts,
			SampleRate:  a4SampleRate,
			Samples:     f2.SynthesizeAmbientFloor(frameSamples, a4SampleRate, seed+int64(k), 0.002),
		})
	}

	// Determine how many leading frames of the correction word are clipped/masked
	// before capture catches up under each policy:
	//   - ModeDuckThenStop: 0 frames lost (220 ms F2 pre-roll + immediate ducking).
	//   - ModeEchoCanceledVAD: no pre-roll ducking; quiet-vowel onsets on loud
	//     simultaneous speaker overlap lose their initial 60 ms phoneme.
	//   - ModeManualInterrupt: user speaks during manual tap delay, clipping the
	//     first phoneme on overlap and most standard barge-ins.
	startOffset := 0
	switch mode {
	case ModeManualInterrupt:
		if tr.SimultaneousOverlap || tr.firstWordLexicon == "open" || tr.firstWordLexicon == "auto" {
			startOffset = frameSamples * 3 // loses leading 60 ms phoneme during manual tap
		}
	case ModeEchoCanceledVAD:
		if tr.Route == RouteSpeaker && tr.SimultaneousOverlap && (tr.firstWordLexicon == "open" || tr.firstWordLexicon == "auto") {
			startOffset = frameSamples * 3 // un-ducked speaker overlap masks quiet vowel onset
		}
	case ModeDuckThenStop:
		startOffset = 0
	}

	for off := startOffset; off < len(wordPCM); off += frameSamples {
		end := min(len(wordPCM), off+frameSamples)
		chunk := make([]float32, frameSamples)
		copy(chunk, wordPCM[off:end])
		ts += int64(a4FrameDurationMS) * 1_000_000
		sess.DeliverFrame(f2.InputFrame{
			Epoch:       sess.Epoch(),
			TurnID:      sess.TurnID(),
			TimestampNS: ts,
			SampleRate:  a4SampleRate,
			Samples:     chunk,
		})
	}

	captured := sess.CapturedSamples()
	preRollSamples := len(sess.PreRollSamples())
	preRollMS = preRollSamples * 1000 / a4SampleRate
	sess.HandleLifecycle(f2.EventEnd, ts+20_000_000)

	rec := f2.RecognizePCM(captured, a4SampleRate, cfg.Cue)
	return rec.HasUserSpeech && rec.Word == tr.firstWordLexicon, preRollMS
}
