package a3

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"math/rand/v2"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/runtime"
)

// LabeledTurn represents one of the 100 labeled turns in the A3 shadow-mode
// replay corpus, including required actual voiced-end labels, causal pause
// observations, and synthetic audio buffers for E2 transport verification.
type LabeledTurn struct {
	TurnID              string                  `json:"turn_id"`
	SpeakerID           string                  `json:"speaker_id"`
	SourceCluster       string                  `json:"source_cluster"`
	Category            string                  `json:"category"`
	Subcategory         string                  `json:"subcategory"`
	TrulyComplete       bool                    `json:"truly_complete"`
	ActualVoicedEndMS   int                     `json:"actual_voiced_end_ms"`   // Required ground-truth voiced end label (> 0)
	MidUtterancePauseMS int                     `json:"mid_utterance_pause_ms"` // 0 for truly complete turns; 380..900 ms for continuation turns
	QuietTailMS         int                     `json:"quiet_tail_ms"`          // Soft final syllable tail duration (ms)
	MinSafeGateMS       int                     `json:"min_safe_gate_ms"`       // Minimum gate at voiced end to avoid clipping soft final words
	PauseObs            listen.PauseObservation `json:"pause_obs"`              // Strictly causal observation at the pause/end decision point
	EndObs              listen.PauseObservation `json:"end_obs"`                // Strictly causal observation at the actual voiced end
	TransportFaults     runtime.FaultProfile    `json:"transport_faults"`       // Optional E2 fault injection (e.g. overlapping sound mismatch)
	PipelineResidualMS  float64                 `json:"pipeline_residual_ms"`   // Deterministic post-release ASR+LLM+TTS onset residual (ms)
	SrcSampleRate       int                     `json:"src_sample_rate"`        // Audio sample rate for E2 AudioTransport
	PreviewSamples      []float32               `json:"-"`                      // Synthetic preview PCM (never serialized to redacted reports)
	FinalSamples        []float32               `json:"-"`                      // Synthetic final PCM (never serialized to redacted reports)
}

// BuildA3Corpus deterministically constructs 100 labeled turns with actual
// voiced-end labels:
//   - 45 truly complete turns (30 clear, 8 moderate, 4 soft-ending, 3 trailing-off uncertain incomplete)
//   - 40 long mid-utterance pauses spanning 420 to 900 ms
//   - 5 breath pauses
//   - 5 deliberate self-corrections
//   - 5 overlapping-sound turns (including E2 transport mismatch/corrupt-context fallbacks)
func BuildA3Corpus(seed int64) []LabeledTurn {
	rng := rand.New(rand.NewPCG(uint64(seed)^0xa301f2c3d4e50617, uint64(seed)^0x71605e4d3c2b1a09))
	speakers := []string{
		"spk_a3_01", "spk_a3_02", "spk_a3_03", "spk_a3_04", "spk_a3_05",
		"spk_a3_06", "spk_a3_07", "spk_a3_08", "spk_a3_09", "spk_a3_10",
	}

	turns := make([]LabeledTurn, 0, A3CorpusTotalTurns)
	idx := 0

	makeObs := func(
		obsID, spk, cluster string,
		elapsedMS int,
		slope, pitch, breath, rate float64,
		incomplete, conj, prep, syntComplete bool,
		words int,
	) listen.PauseObservation {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%t:%t:%t:%t", obsID, elapsedMS, words, incomplete, conj, prep, syntComplete)))
		return listen.PauseObservation{
			ObservationID:        obsID,
			SpeakerID:            spk,
			SourceCluster:        cluster,
			ElapsedMS:            elapsedMS,
			FadingVowelSlope:     round6(slope),
			PitchContourDelta:    round6(pitch),
			BreathInhaleScore:    round6(clamp01(breath)),
			PrePauseSpeechRate:   round6(math.Max(1.5, rate)),
			IncompleteClause:     incomplete,
			TrailingConjunction:  conj,
			TrailingPreposition:  prep,
			SyntacticComplete:    syntComplete,
			PrefixWordCount:      words,
			PrefixTranscriptHash: hex.EncodeToString(sum[:8]),
		}
	}

	makeAudio := func(turnIdx int, extendTail bool) (preview []float32, final []float32) {
		nPrev := 3200
		nFinal := nPrev
		if extendTail {
			nFinal = nPrev + 640
		}
		final = make([]float32, nFinal)
		baseFreq := 180.0 + float64(turnIdx%12)*18.0
		for i := 0; i < nFinal; i++ {
			t := float64(i) / float64(capture.CanonicalSampleRate)
			env := 0.28 * math.Sin(2*math.Pi*baseFreq*t)
			harm := 0.10 * math.Sin(2*math.Pi*(baseFreq*2.0)*t+0.4)
			final[i] = float32(env + harm)
		}
		preview = make([]float32, nPrev)
		copy(preview, final[:nPrev])
		return preview, final
	}

	addTurn := func(
		cat, subcat string,
		trulyComplete bool,
		actualEndMS, midPauseMS, quietTailMS, minSafeGateMS int,
		pauseObs, endObs listen.PauseObservation,
		faults runtime.FaultProfile,
		pipelineResidualMS float64,
		extendTail bool,
	) {
		idx++
		prev, fin := makeAudio(idx, extendTail)
		turns = append(turns, LabeledTurn{
			TurnID:              fmt.Sprintf("a3_turn_%03d", idx),
			SpeakerID:           pauseObs.SpeakerID,
			SourceCluster:       pauseObs.SourceCluster,
			Category:            cat,
			Subcategory:         subcat,
			TrulyComplete:       trulyComplete,
			ActualVoicedEndMS:   actualEndMS,
			MidUtterancePauseMS: midPauseMS,
			QuietTailMS:         quietTailMS,
			MinSafeGateMS:       minSafeGateMS,
			PauseObs:            pauseObs,
			EndObs:              endObs,
			TransportFaults:     faults,
			PipelineResidualMS:  round6(pipelineResidualMS),
			SrcSampleRate:       capture.CanonicalSampleRate,
			PreviewSamples:      prev,
			FinalSamples:        fin,
		})
	}

	// 1. Truly complete turns (45 turns total).
	for i := 0; i < A3CompleteTurnCount; i++ {
		spk := speakers[i%len(speakers)]
		cluster := fmt.Sprintf("src_a3_comp_%02d", i+1)
		obsID := fmt.Sprintf("obs_a3_comp_%02d", i+1)
		actualEndMS := 1200 + (i%9)*140
		residual := 120.0 + float64(i%5)*8.0

		var (
			subcat      string
			obs         listen.PauseObservation
			quietTailMS int
			minSafeGate int
		)
		switch {
		case i < 30:
			subcat = "clear_complete"
			obs = makeObs(
				obsID, spk, cluster, 300,
				-4.8+rng.NormFloat64()*0.25,
				-2.1+rng.NormFloat64()*0.25,
				0.07+rng.NormFloat64()*0.03,
				3.4+rng.NormFloat64()*0.25,
				false, false, false, true, 5+(i%5),
			)
		case i < 38:
			subcat = "moderate_complete"
			obs = makeObs(
				obsID, spk, cluster, 300,
				-3.15+rng.NormFloat64()*0.10,
				-0.95+rng.NormFloat64()*0.10,
				0.18+rng.NormFloat64()*0.02,
				3.8+rng.NormFloat64()*0.15,
				false, false, false, true, 4+(i%4),
			)
		case i < 42:
			subcat = "soft_ending_complete"
			quietTailMS = 350 + (i-38)*10
			minSafeGate = 380
			obs = makeObs(
				obsID, spk, cluster, 300,
				-2.80+rng.NormFloat64()*0.08,
				-0.65+rng.NormFloat64()*0.08,
				0.22+rng.NormFloat64()*0.02,
				3.9+rng.NormFloat64()*0.12,
				false, false, false, true, 4+(i%3),
			)
		default:
			subcat = "trailing_uncertain_incomplete"
			obs = makeObs(
				obsID, spk, cluster, 300,
				-2.5+rng.NormFloat64()*0.15,
				-0.1+rng.NormFloat64()*0.15,
				0.28+rng.NormFloat64()*0.05,
				3.9+rng.NormFloat64()*0.15,
				true, false, false, false, 3+(i%3),
			)
		}
		addTurn(CategoryCompleteTurn, subcat, true, actualEndMS, 0, quietTailMS, minSafeGate, obs, obs, runtime.NoFaults(), residual, false)
	}

	// 2. 40 Long mid-utterance pauses spanning 420 ms to 900 ms inclusive.
	for i := 0; i < A3LongPauseCount; i++ {
		spk := speakers[(i+3)%len(speakers)]
		cluster := fmt.Sprintf("src_a3_lp_%02d", i+1)
		pauseObsID := fmt.Sprintf("obs_a3_lp_pause_%02d", i+1)
		endObsID := fmt.Sprintf("obs_a3_lp_end_%02d", i+1)

		pauseMS := 420 + (i*480)/(A3LongPauseCount-1)
		actualEndMS := 1400 + pauseMS + 850 + (i%5)*100
		residual := 124.0 + float64(i%5)*8.0

		var (
			subcat   string
			pauseObs listen.PauseObservation
		)
		if pauseMS >= 560 || i%3 == 0 {
			subcat = "incomplete_clause_long_pause"
			conj := i%2 == 0
			prep := !conj
			pauseObs = makeObs(
				pauseObsID, spk, cluster, 300,
				-1.3+rng.NormFloat64()*0.25,
				1.35+rng.NormFloat64()*0.25,
				0.55+rng.NormFloat64()*0.10,
				4.4+rng.NormFloat64()*0.20,
				true, conj, prep, false, 3+(i%4),
			)
		} else if i < 8 {
			subcat = "borderline_complete_prefix_pause"
			pauseObs = makeObs(
				pauseObsID, spk, cluster, 300,
				-2.55+rng.NormFloat64()*0.08,
				-0.15+rng.NormFloat64()*0.08,
				0.30+rng.NormFloat64()*0.03,
				4.05+rng.NormFloat64()*0.12,
				false, false, false, true, 4+(i%3),
			)
		} else {
			subcat = "acoustic_continuation_pause"
			pauseObs = makeObs(
				pauseObsID, spk, cluster, 300,
				-1.4+rng.NormFloat64()*0.20,
				1.15+rng.NormFloat64()*0.20,
				0.58+rng.NormFloat64()*0.08,
				4.4+rng.NormFloat64()*0.20,
				false, false, false, true, 4+(i%4),
			)
		}

		endObs := makeObs(
			endObsID, spk, cluster, 300,
			-4.6+rng.NormFloat64()*0.25,
			-1.95+rng.NormFloat64()*0.25,
			0.08+rng.NormFloat64()*0.03,
			3.45+rng.NormFloat64()*0.20,
			false, false, false, true, 8+(i%5),
		)

		addTurn(CategoryLongPause420To900, subcat, false, actualEndMS, pauseMS, 0, 0, pauseObs, endObs, runtime.NoFaults(), residual, true)
	}

	// 3. Breaths (5 turns): audible inhale pauses (400..520 ms) before continuation.
	for i := 0; i < A3BreathCount; i++ {
		spk := speakers[(i+5)%len(speakers)]
		cluster := fmt.Sprintf("src_a3_breath_%02d", i+1)
		pauseMS := 400 + i*30
		actualEndMS := 1500 + pauseMS + 700
		incomplete := i < 2
		pauseObs := makeObs(
			fmt.Sprintf("obs_a3_breath_pause_%02d", i+1), spk, cluster, 300,
			-1.6+rng.NormFloat64()*0.20,
			0.85+rng.NormFloat64()*0.20,
			0.80+rng.NormFloat64()*0.06,
			4.3+rng.NormFloat64()*0.15,
			incomplete, false, false, !incomplete, 4+i,
		)
		endObs := makeObs(
			fmt.Sprintf("obs_a3_breath_end_%02d", i+1), spk, cluster, 300,
			-4.7+rng.NormFloat64()*0.20,
			-2.0+rng.NormFloat64()*0.20,
			0.07+rng.NormFloat64()*0.02,
			3.4+rng.NormFloat64()*0.15,
			false, false, false, true, 7+i,
		)
		addTurn(CategoryBreathPause, "audible_inhale_breath", false, actualEndMS, pauseMS, 0, 0, pauseObs, endObs, runtime.NoFaults(), 126.0+float64(i)*6.0, true)
	}

	// 4. Deliberate corrections (5 turns): speaker pauses 420..540 ms then self-corrects.
	for i := 0; i < A3CorrectionCount; i++ {
		spk := speakers[(i+7)%len(speakers)]
		cluster := fmt.Sprintf("src_a3_corr_%02d", i+1)
		pauseMS := 420 + i*30
		actualEndMS := 1600 + pauseMS + 900
		incomplete := i < 2
		var pauseObs listen.PauseObservation
		if incomplete {
			pauseObs = makeObs(
				fmt.Sprintf("obs_a3_corr_pause_%02d", i+1), spk, cluster, 300,
				-1.5+rng.NormFloat64()*0.20,
				1.1+rng.NormFloat64()*0.20,
				0.48+rng.NormFloat64()*0.08,
				4.2+rng.NormFloat64()*0.15,
				true, true, false, false, 4+i,
			)
		} else {
			pauseObs = makeObs(
				fmt.Sprintf("obs_a3_corr_pause_%02d", i+1), spk, cluster, 300,
				-2.45+rng.NormFloat64()*0.08,
				-0.05+rng.NormFloat64()*0.08,
				0.34+rng.NormFloat64()*0.04,
				4.1+rng.NormFloat64()*0.12,
				false, false, false, true, 5+i,
			)
		}
		endObs := makeObs(
			fmt.Sprintf("obs_a3_corr_end_%02d", i+1), spk, cluster, 300,
			-4.6+rng.NormFloat64()*0.20,
			-1.9+rng.NormFloat64()*0.20,
			0.08+rng.NormFloat64()*0.02,
			3.5+rng.NormFloat64()*0.15,
			false, false, false, true, 9+i,
		)
		addTurn(CategoryDeliberateCorrection, "self_correction_pause", false, actualEndMS, pauseMS, 0, 0, pauseObs, endObs, runtime.NoFaults(), 128.0+float64(i)*5.0, true)
	}

	// 5. Overlapping sounds (5 turns): transient acoustic overlap or E2 prefix mismatch.
	for i := 0; i < A3OverlapCount; i++ {
		spk := speakers[(i+1)%len(speakers)]
		cluster := fmt.Sprintf("src_a3_ovlp_%02d", i+1)
		pauseMS := 380 + i*30
		actualEndMS := 1450 + pauseMS + 650

		faults := runtime.NoFaults()
		subcat := "acoustic_overlap_abstain"
		switch i {
		case 0:
			faults.PersistentMismatch = true
			subcat = "overlap_transport_mismatch_fallback"
		case 1:
			faults.CorruptContext = true
			subcat = "overlap_corrupt_context_fallback"
		case 2:
			faults.PersistentMismatch = true
			faults.ReorderPackets = true
			subcat = "overlap_reordered_mismatch_fallback"
		}

		var pauseObs listen.PauseObservation
		if i < 3 {
			pauseObs = makeObs(
				fmt.Sprintf("obs_a3_ovlp_pause_%02d", i+1), spk, cluster, 300,
				-4.2+rng.NormFloat64()*0.20,
				-1.6+rng.NormFloat64()*0.20,
				0.10+rng.NormFloat64()*0.03,
				3.6+rng.NormFloat64()*0.15,
				false, false, false, true, 5+i,
			)
		} else {
			pauseObs = makeObs(
				fmt.Sprintf("obs_a3_ovlp_pause_%02d", i+1), spk, cluster, 300,
				-2.4+rng.NormFloat64()*0.10,
				0.05+rng.NormFloat64()*0.10,
				0.36+rng.NormFloat64()*0.05,
				4.0+rng.NormFloat64()*0.15,
				false, false, false, true, 4+i,
			)
		}
		endObs := makeObs(
			fmt.Sprintf("obs_a3_ovlp_end_%02d", i+1), spk, cluster, 300,
			-4.5+rng.NormFloat64()*0.20,
			-1.85+rng.NormFloat64()*0.20,
			0.09+rng.NormFloat64()*0.03,
			3.5+rng.NormFloat64()*0.15,
			false, false, false, true, 7+i,
		)
		addTurn(CategoryOverlappingSound, subcat, false, actualEndMS, pauseMS, 0, 0, pauseObs, endObs, faults, 132.0+float64(i)*6.0, true)
	}

	return turns
}
