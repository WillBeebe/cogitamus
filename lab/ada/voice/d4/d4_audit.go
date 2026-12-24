package d4

import (
	"fmt"
	"math"

	"github.com/WillBeebe/cogitamus/lab/ada/memory/c3"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
	"github.com/WillBeebe/cogitamus/lab/ada/voice"
	"github.com/WillBeebe/cogitamus/lab/ada/voice/d3"
)

// -----------------------------------------------------------------------------
// Separate Harshness & Fatigue Acoustic Analyzers (Pure Go, Direct on PCM16)
// -----------------------------------------------------------------------------

// HarshnessMetrics measures high-frequency acoustic harshness directly from
// rendered 16 kHz PCM16 audio (spectral centroid, >=3 kHz high-band energy ratio,
// and sibilant-to-voiced RMS balance). Reported strictly separately from fatigue.
type HarshnessMetrics struct {
	SpectralCentroidHz  float64 `json:"spectral_centroid_hz"`
	HighBandEnergyRatio float64 `json:"high_band_energy_ratio"`
	SibilantToVoicedDB  float64 `json:"sibilant_to_voiced_db"`
	HarshnessIndex      float64 `json:"harshness_index"`
}

// FatigueMetrics measures prosodic listener-fatigue proxies (F0 variance/span,
// pitch excursion rate, and active dynamic range). Reported strictly separately
// from harshness.
type FatigueMetrics struct {
	F0StdDevSemitones         float64 `json:"f0_stddev_semitones"`
	F0SpanSemitones           float64 `json:"f0_span_semitones"`
	DynamicRangeDB            float64 `json:"dynamic_range_db"`
	EnergyVarianceDB2         float64 `json:"energy_variance_db2"`
	PitchExcursionRateSTPerS  float64 `json:"pitch_excursion_rate_st_per_sec"`
	FatigueIndex              float64 `json:"fatigue_index"`
	WithinNonCaricatureBounds bool    `json:"within_non_caricature_bounds"`
}

// HarshnessReport aggregates high-frequency harshness separately from fatigue.
type HarshnessReport struct {
	Axis                               string                             `json:"axis"`
	NeutralMedianCentroidHz            float64                            `json:"neutral_median_centroid_hz"`
	ExpressiveMedianCentroidHz         float64                            `json:"expressive_median_centroid_hz"`
	CentroidDeltaHz                    float64                            `json:"centroid_delta_hz"`
	NeutralMedianHighBandRatio         float64                            `json:"neutral_median_high_band_ratio"`
	ExpressiveMedianHighBandRatio      float64                            `json:"expressive_median_high_band_ratio"`
	NeutralMedianSibilantToVoicedDB    float64                            `json:"neutral_median_sibilant_to_voiced_db"`
	ExpressiveMedianSibilantToVoicedDB float64                            `json:"expressive_median_sibilant_to_voiced_db"`
	DeEssingSibilantReductionDB        float64                            `json:"deessing_sibilant_reduction_db"`
	StrongSibilantLinesCount           int                                `json:"strong_sibilant_lines_count"`
	StrongSibilantExpressiveRatio      float64                            `json:"strong_sibilant_expressive_high_band_ratio"`
	NeutralMedianHarshnessIndex        float64                            `json:"neutral_median_harshness_index"`
	ExpressiveMedianHarshnessIndex     float64                            `json:"expressive_median_harshness_index"`
	PerStyleExpressive                 map[DeliveryStyle]HarshnessMetrics `json:"per_style_expressive"`
	MethodologyNote                    string                             `json:"methodology_note"`
}

// FatigueReport aggregates prosodic listener-fatigue proxies separately from harshness.
type FatigueReport struct {
	Axis                                 string                           `json:"axis"`
	NeutralMedianF0StdDevST              float64                          `json:"neutral_median_f0_stddev_st"`
	ExpressiveMedianF0StdDevST           float64                          `json:"expressive_median_f0_stddev_st"`
	NeutralMedianF0SpanST                float64                          `json:"neutral_median_f0_span_st"`
	ExpressiveMedianF0SpanST             float64                          `json:"expressive_median_f0_span_st"`
	ExpressiveMaxF0SpanST                float64                          `json:"expressive_max_f0_span_st"`
	NeutralMedianDynamicRangeDB          float64                          `json:"neutral_median_dynamic_range_db"`
	ExpressiveMedianDynamicRangeDB       float64                          `json:"expressive_median_dynamic_range_db"`
	ExpressiveMaxDynamicRangeDB          float64                          `json:"expressive_max_dynamic_range_db"`
	NeutralMedianPitchExcursionSTPerS    float64                          `json:"neutral_median_pitch_excursion_st_per_sec"`
	ExpressiveMedianPitchExcursionSTPerS float64                          `json:"expressive_median_pitch_excursion_st_per_sec"`
	NeutralMedianFatigueIndex            float64                          `json:"neutral_median_fatigue_index"`
	ExpressiveMedianFatigueIndex         float64                          `json:"expressive_median_fatigue_index"`
	AllWithinNonCaricatureBounds         bool                             `json:"all_within_non_caricature_bounds"`
	PerStyleExpressive                   map[DeliveryStyle]FatigueMetrics `json:"per_style_expressive"`
	MethodologyNote                      string                           `json:"methodology_note"`
}

func computePhoneSampleSpans(controls []voice.ControlVector) (starts []int, counts []int) {
	starts = make([]int, len(controls))
	counts = make([]int, len(controls))
	cur := 0
	for i, c := range controls {
		n := int(math.Round(c.DurationMS * float64(voice.SampleRate) / 1000.0))
		if n < 32 {
			n = 32
		}
		starts[i] = cur
		counts[i] = n
		cur += n
	}
	return starts, counts
}

func measureHarshness(pcm []int16, phones []voice.PhoneUnit, controls []voice.ControlVector) HarshnessMetrics {
	starts, counts := computePhoneSampleSpans(controls)
	const fftSize = 256
	const hop = 128

	var weightedFreqSum, totalMagSq, highBandMagSq float64
	binHz := float64(voice.SampleRate) / float64(fftSize)

	var hann [fftSize]float64
	for i := 0; i < fftSize; i++ {
		hann[i] = 0.5 * (1.0 - math.Cos(2.0*math.Pi*float64(i)/float64(fftSize-1)))
	}

	var re, im [fftSize]float64
	var sibSumSq, voicedSumSq float64
	var sibN, voicedN int

	for i, ph := range phones {
		if ph.Class == voice.PhonePause {
			continue
		}
		st := starts[i]
		en := min(st+counts[i], len(pcm))
		if en <= st {
			continue
		}
		for k := st; k < en; k++ {
			v := float64(pcm[k]) / 32768.0
			if ph.Class == voice.PhoneFricative {
				sibSumSq += v * v
				sibN++
			} else if ph.Voiced {
				voicedSumSq += v * v
				voicedN++
			}
		}

		for off := st; off < en; off += hop {
			for j := 0; j < fftSize; j++ {
				if off+j < en {
					re[j] = (float64(pcm[off+j]) / 32768.0) * hann[j]
				} else {
					re[j] = 0
				}
				im[j] = 0
			}
			fft256(&re, &im)
			for b := 1; b <= fftSize/2; b++ {
				magSq := re[b]*re[b] + im[b]*im[b]
				freq := float64(b) * binHz
				weightedFreqSum += freq * magSq
				totalMagSq += magSq
				if freq >= 3000.0 {
					highBandMagSq += magSq
				}
			}
			if off+fftSize >= en {
				break
			}
		}
	}

	centroidHz := 0.0
	highRatio := 0.0
	if totalMagSq > 0 {
		centroidHz = weightedFreqSum / totalMagSq
		highRatio = highBandMagSq / totalMagSq
	}

	sibToVoicedDB := -20.0
	if sibN > 0 && sibSumSq > 0 && voicedN > 0 && voicedSumSq > 0 {
		sibDB := 20.0 * math.Log10(math.Sqrt(sibSumSq/float64(sibN)))
		voicedDB := 20.0 * math.Log10(math.Sqrt(voicedSumSq/float64(voicedN)))
		sibToVoicedDB = sibDB - voicedDB
	}

	harshIdx := clampFloat(0.50*(centroidHz/4000.0)+0.50*highRatio, 0.0, 1.0)
	return HarshnessMetrics{
		SpectralCentroidHz:  centroidHz,
		HighBandEnergyRatio: highRatio,
		SibilantToVoicedDB:  sibToVoicedDB,
		HarshnessIndex:      harshIdx,
	}
}

func measureFatigue(pcm []int16, phones []voice.PhoneUnit, controls []voice.ControlVector) FatigueMetrics {
	starts, counts := computePhoneSampleSpans(controls)

	var voicedF0 []float64
	var phoneRMSDB []float64
	var excursionST float64
	var voicedDurSec float64
	prevF0 := 0.0

	for i, ph := range phones {
		if ph.Class == voice.PhonePause {
			continue
		}
		c := controls[i]
		if ph.Voiced && c.F0Hz > 0 {
			voicedF0 = append(voicedF0, c.F0Hz)
			voicedDurSec += c.DurationMS / 1000.0
			if prevF0 > 0 {
				excursionST += math.Abs(12.0 * math.Log2(c.F0Hz/prevF0))
			}
			prevF0 = c.F0Hz
		}

		st := starts[i]
		en := min(st+counts[i], len(pcm))
		if en > st {
			var sumSq float64
			for k := st; k < en; k++ {
				v := float64(pcm[k]) / 32768.0
				sumSq += v * v
			}
			if sumSq > 0 {
				phoneRMSDB = append(phoneRMSDB, 20.0*math.Log10(math.Sqrt(sumSq/float64(en-st))))
			}
		}
	}

	var f0StdST, f0SpanST float64
	if len(voicedF0) > 1 {
		var logSum float64
		for _, f := range voicedF0 {
			logSum += math.Log2(f)
		}
		meanLog := logSum / float64(len(voicedF0))
		sts := make([]float64, len(voicedF0))
		var varSum float64
		minST, maxST := math.Inf(1), math.Inf(-1)
		for i, f := range voicedF0 {
			st := 12.0 * (math.Log2(f) - meanLog)
			sts[i] = st
			varSum += st * st
			if st < minST {
				minST = st
			}
			if st > maxST {
				maxST = st
			}
		}
		f0StdST = math.Sqrt(varSum / float64(len(sts)))
		f0SpanST = maxST - minST
	}

	excursionRate := 0.0
	if voicedDurSec > 0 {
		excursionRate = excursionST / voicedDurSec
	}

	var dynRangeDB, engVarDB2 float64
	if len(phoneRMSDB) > 1 {
		dynRangeDB = replay.EmpiricalQuantile(phoneRMSDB, 0.95) - replay.EmpiricalQuantile(phoneRMSDB, 0.10)
		var meanDB float64
		for _, d := range phoneRMSDB {
			meanDB += d
		}
		meanDB /= float64(len(phoneRMSDB))
		var sq float64
		for _, d := range phoneRMSDB {
			diff := d - meanDB
			sq += diff * diff
		}
		engVarDB2 = sq / float64(len(phoneRMSDB))
	}

	fatigueIdx := clampFloat(
		0.40*(f0StdST/4.0)+0.35*(dynRangeDB/18.0)+0.25*(excursionRate/30.0),
		0.0, 1.0,
	)
	withinBounds := f0SpanST <= NonCaricatureMaxF0SpanST &&
		dynRangeDB <= NonCaricatureMaxDynamicRangeDB &&
		f0StdST <= NonCaricatureMaxF0StdDevST

	return FatigueMetrics{
		F0StdDevSemitones:         f0StdST,
		F0SpanSemitones:           f0SpanST,
		DynamicRangeDB:            dynRangeDB,
		EnergyVarianceDB2:         engVarDB2,
		PitchExcursionRateSTPerS:  excursionRate,
		FatigueIndex:              fatigueIdx,
		WithinNonCaricatureBounds: withinBounds,
	}
}

// fft256 computes an in-place 256-point radix-2 Cooley-Tukey FFT.
func fft256(re, im *[256]float64) {
	const n = 256
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		angleStep := -2.0 * math.Pi / float64(size)
		wStepR, wStepI := math.Cos(angleStep), math.Sin(angleStep)
		for start := 0; start < n; start += size {
			wr, wi := 1.0, 0.0
			for k := 0; k < half; k++ {
				u := start + k
				v := u + half
				tr := wr*re[v] - wi*im[v]
				ti := wr*im[v] + wi*re[v]
				re[v] = re[u] - tr
				im[v] = im[u] - ti
				re[u] += tr
				im[u] += ti
				wr, wi = wr*wStepR-wi*wStepI, wr*wStepI+wi*wStepR
			}
		}
	}
}

func auditCriticalWords(pcm []int16, phones []voice.PhoneUnit, controls []voice.ControlVector, synthErrors int) int {
	starts, counts := computePhoneSampleSpans(controls)
	errs := synthErrors
	for i, ph := range phones {
		if !ph.CriticalWord {
			continue
		}
		c := controls[i]
		if c.DurationMS < 25.0 || c.EnergyDB < -20.0 ||
			ph.Formants[0] <= 0 || ph.Formants[1] <= ph.Formants[0] || ph.Formants[2] <= ph.Formants[1] {
			errs++
			continue
		}
		st := starts[i]
		en := min(st+counts[i], len(pcm))
		if en <= st {
			errs++
			continue
		}
		var sumSq float64
		for k := st; k < en; k++ {
			v := float64(pcm[k]) / 32768.0
			sumSq += v * v
		}
		if sumSq <= 0 {
			errs++
			continue
		}
		rmsDB := 20.0 * math.Log10(math.Sqrt(sumSq/float64(en-st)))
		if rmsDB < -42.0 {
			errs++
		}
	}
	return errs
}

func countClippedSamples(pcm []int16, synthClipped int) int {
	n := 0
	for _, s := range pcm {
		if s == 32767 || s == -32768 {
			n++
		}
	}
	if synthClipped > n {
		return synthClipped
	}
	return n
}

// generationModelMS models deterministic browser-worker generation time (virtual clock, ms)
// separating neutral baseline synthesis from expressive style modulation + de-essing overhead.
func generationModelMS(phoneCount, sibilantCount int, audioDurationMS float64, expressive bool, idx int) float64 {
	base := 15.2 + float64(phoneCount)*0.40 + (audioDurationMS/1000.0)*50.0 + float64(idx%4)*0.30
	if !expressive {
		return base
	}
	return base + 4.1 + float64(sibilantCount)*0.22 + float64(idx%3)*0.35
}

// -----------------------------------------------------------------------------
// Fallback Safety & Phrase-Continuity Audit + D3 Integration Check
// -----------------------------------------------------------------------------

// FallbackCaseAudit documents one rejected-request safety check verifying that
// unknown styles, personal-trait inference, and named-person mimicry fall back
// cleanly to neutral controls with byte-exact WAV parity and preserved continuity.
type FallbackCaseAudit struct {
	CaseID              string          `json:"case_id"`
	Request             DeliveryRequest `json:"request"`
	Resolution          StyleResolution `json:"resolution"`
	MatchedNeutralWAV   bool            `json:"matched_neutral_wav"`
	NeutralWAVSHA256    string          `json:"neutral_wav_sha256"`
	FallbackWAVSHA256   string          `json:"fallback_wav_sha256"`
	ClauseJoinF0JumpHz  float64         `json:"clause_join_f0_jump_hz"`
	ClauseJoinEnergyDB  float64         `json:"clause_join_energy_db"`
	ContinuityPreserved bool            `json:"continuity_preserved"`
	ClippedSamples      int             `json:"clipped_samples"`
	CriticalWordErrors  int             `json:"critical_word_errors"`
	Passed              bool            `json:"passed"`
}

// FallbackAudit aggregates all rejected-style / trait-inference / mimicry audits.
type FallbackAudit struct {
	TotalCases  int                 `json:"total_cases"`
	PassedCases int                 `json:"passed_cases"`
	AllPassed   bool                `json:"all_passed"`
	Cases       []FallbackCaseAudit `json:"cases"`
}

// D3ContinuityCheck verifies that D4 expressive & fallback predictor states
// remain compatible with D3's SilentRenderController and 64-specialist snapshot contract.
type D3ContinuityCheck struct {
	ActiveSpecialists    int    `json:"active_specialists"`
	BasePredictorHash    string `json:"base_predictor_hash"`
	PostNeutralHash      string `json:"post_neutral_hash"`
	PostExpressiveHash   string `json:"post_expressive_hash"`
	ZeroLeakedMutations  bool   `json:"zero_leaked_mutations"`
	FallbackControllerOK bool   `json:"fallback_controller_ok"`
	StyleTagRecorded     string `json:"style_tag_recorded"`
}

// RunFallbackSafetyAudit verifies that unknown styles, personal-trait inference,
// and named-person mimicry are rejected by Fari 4 is_approved_style and fall back
// to exact neutral controls while preserving clause-join phrase continuity.
func RunFallbackSafetyAudit(corpus []UtteranceLine, seed int64) (FallbackAudit, error) {
	if len(corpus) == 0 {
		return FallbackAudit{}, fmt.Errorf("d4 fallback audit: empty corpus")
	}
	baseSnap := d3.DefaultPredictorSnapshot(seed)
	prof := voice.MillionWordFallback()

	testCases := []struct {
		id   string
		line UtteranceLine
		req  DeliveryRequest
	}{
		{
			id:   "unknown_style_dramatic_whisper",
			line: corpus[0],
			req:  DeliveryRequest{ExplicitStyle: "dramatic_whisper"},
		},
		{
			id:   "unspecified_style_and_unknown_act",
			line: corpus[6],
			req:  DeliveryRequest{ExplicitStyle: "", DialogueAct: c3.DialogueAct("unapproved_act")},
		},
		{
			id:   "personal_trait_inference_rejected",
			line: corpus[1],
			req: DeliveryRequest{
				ExplicitStyle:       string(StyleEncouragement),
				InfersPersonalTrait: true,
			},
		},
		{
			id:   "named_person_mimicry_flag_rejected",
			line: corpus[18],
			req: DeliveryRequest{
				ExplicitStyle:     string(StyleReassurance),
				MimicsNamedPerson: true,
				RequestedPersona:  "named_public_figure",
			},
		},
		{
			id:   "mimicry_style_name_rejected",
			line: corpus[12],
			req: DeliveryRequest{
				ExplicitStyle: "mimic_celebrity_voice",
			},
		},
	}

	neutralRes := ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: string(StyleNeutral)})
	audit := FallbackAudit{
		TotalCases: len(testCases),
		Cases:      make([]FallbackCaseAudit, 0, len(testCases)),
		AllPassed:  true,
	}

	for idx, tc := range testCases {
		res := ResolveDeliveryStyle(tc.req)
		synthSeed := seed + int64(9000+idx*41)

		neutralPlan, err := PlanStyledUtterance(tc.line, neutralRes, baseSnap, prof)
		if err != nil {
			return audit, err
		}
		neutralAud, err := voice.SynthesizeParametric(neutralPlan.Phones, neutralPlan.Controls, neutralPlan.JoinPauseIndex, synthSeed)
		if err != nil {
			return audit, err
		}

		fbPlan, err := PlanStyledUtterance(tc.line, res, baseSnap, prof)
		if err != nil {
			return audit, err
		}
		fbAud, err := voice.SynthesizeParametric(fbPlan.Phones, fbPlan.Controls, fbPlan.JoinPauseIndex, synthSeed)
		if err != nil {
			return audit, err
		}

		clipped := countClippedSamples(fbAud.PCM16, fbAud.ClippedSamples)
		wordErrs := auditCriticalWords(fbAud.PCM16, fbPlan.Phones, fbPlan.Controls, fbAud.CriticalWordErrors)
		matchedWAV := fbAud.WAVSHA256 == neutralAud.WAVSHA256
		continuityOK := res.PreservePhraseContinuity &&
			fbAud.F0JumpHz <= float64(voice.DefaultMaxJoinF0JumpMilliHz)/1000.0 &&
			fbAud.EnergyJumpDB <= float64(voice.DefaultMaxJoinEnergyJumpCentiDB)/100.0 &&
			fbPlan.PostPredictorState.StateHash() == neutralPlan.PostPredictorState.StateHash()

		passed := !res.FariApproved &&
			res.FallbackApplied &&
			res.EffectiveStyle == StyleNeutral &&
			matchedWAV &&
			continuityOK &&
			clipped == 0 &&
			wordErrs == 0

		if passed {
			audit.PassedCases++
		} else {
			audit.AllPassed = false
		}

		audit.Cases = append(audit.Cases, FallbackCaseAudit{
			CaseID:              tc.id,
			Request:             tc.req,
			Resolution:          res,
			MatchedNeutralWAV:   matchedWAV,
			NeutralWAVSHA256:    neutralAud.WAVSHA256,
			FallbackWAVSHA256:   fbAud.WAVSHA256,
			ClauseJoinF0JumpHz:  fbAud.F0JumpHz,
			ClauseJoinEnergyDB:  fbAud.EnergyJumpDB,
			ContinuityPreserved: continuityOK,
			ClippedSamples:      clipped,
			CriticalWordErrors:  wordErrs,
			Passed:              passed,
		})
	}
	return audit, nil
}

func runD3ContinuityCheck(line UtteranceLine, seed int64) (D3ContinuityCheck, error) {
	pred := d3.NewRealPredictor(seed)
	ctrl := d3.DisabledFallbackWithPredictor(pred)
	defer ctrl.Close()

	baseHash := pred.StateHash()
	snap := pred.Snapshot()
	prof := voice.MillionWordFallback()

	neutralRes := ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: string(StyleNeutral)})
	exprRes := ResolveDeliveryStyle(DeliveryRequest{ExplicitStyle: string(line.Style), DialogueAct: line.DialogueAct})

	nPlan, err := PlanStyledUtterance(line, neutralRes, snap, prof)
	if err != nil {
		return D3ContinuityCheck{}, err
	}
	ePlan, err := PlanStyledUtterance(line, exprRes, snap, prof)
	if err != nil {
		return D3ContinuityCheck{}, err
	}

	zeroLeak := pred.MutationCount() == 0 && pred.StateHash() == baseHash

	_, _ = ctrl.BeginTurn("d4_continuity_turn", "d4_sess_1", 1, false)
	out, err := ctrl.FinalizeAndSpeak(d3.FinalizeRequest{
		TurnID:        "d4_continuity_turn",
		FinalPhrase:   line.ClauseA,
		ContextDigest: "sha256:d4-check",
		Revision:      1,
		TurnIndex:     0,
	})
	if err != nil {
		return D3ContinuityCheck{}, err
	}
	audits := ctrl.Audits()
	ctrlOK := out.EmittedAudio && audits.UnauthorizedAudioCount == 0 &&
		audits.UnauthorizedTextCount == 0 && audits.LeakedPredictorUpdates == 0 &&
		out.ActiveSpecialists == voice.TotalSpecialists

	return D3ContinuityCheck{
		ActiveSpecialists:    ePlan.ActiveSpecialists,
		BasePredictorHash:    baseHash,
		PostNeutralHash:      nPlan.PostPredictorState.StateHash(),
		PostExpressiveHash:   ePlan.PostPredictorState.StateHash(),
		ZeroLeakedMutations:  zeroLeak,
		FallbackControllerOK: ctrlOK,
		StyleTagRecorded:     ePlan.PostPredictorState.StyleTag,
	}, nil
}
