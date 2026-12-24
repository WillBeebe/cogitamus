package f2

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
)

type phonemeSpec struct {
	Symbol     string
	F1Hz       float64
	F2Hz       float64
	QuietScale float64
	Plosive    bool
}

// phonemeTable defines deterministic dual-formant acoustic signatures cleanly
// separated from the 880 Hz optional ready cue tone.
var phonemeTable = []phonemeSpec{
	{Symbol: "P", F1Hz: 1350, F2Hz: 2750, QuietScale: 1.00, Plosive: true},
	{Symbol: "I", F1Hz: 520, F2Hz: 2150, QuietScale: 0.90},
	{Symbol: "A", F1Hz: 680, F2Hz: 1180, QuietScale: 0.95},
	{Symbol: "N", F1Hz: 420, F2Hz: 1620, QuietScale: 0.85},
	{Symbol: "O", F1Hz: 460, F2Hz: 1040, QuietScale: 0.22}, // quiet vowel onset
	{Symbol: "C", F1Hz: 1850, F2Hz: 3100, QuietScale: 1.00, Plosive: true},
	{Symbol: "E", F1Hz: 580, F2Hz: 1950, QuietScale: 0.90},
	{Symbol: "L", F1Hz: 380, F2Hz: 1480, QuietScale: 0.85},
	{Symbol: "T", F1Hz: 1600, F2Hz: 3400, QuietScale: 1.00, Plosive: true},
	{Symbol: "U", F1Hz: 340, F2Hz: 1280, QuietScale: 0.24}, // quiet vowel onset
}

// wordLexicon maps test words (plosives and quiet vowels) to 3-phoneme sequences.
var wordLexicon = map[string][]string{
	"piano": {"P", "I", "N"}, // plosive onset
	"cello": {"C", "E", "L"}, // plosive/affricate onset
	"tap":   {"T", "A", "P"}, // sharp plosive onset
	"open":  {"O", "P", "N"}, // quiet vowel onset
	"auto":  {"U", "T", "O"}, // quiet vowel onset
}

const phonemeDurationMS = 60 // 3 x 20 ms frames per phoneme

func lookupPhoneme(sym string) (phonemeSpec, bool) {
	for _, p := range phonemeTable {
		if p.Symbol == sym {
			return p, true
		}
	}
	return phonemeSpec{}, false
}

// SynthesizeWordPCM generates deterministic PCM samples for a known word at
// sampleRate (44100 or 48000 Hz) with realistic plosive bursts or quiet vowel
// envelopes.
func SynthesizeWordPCM(word string, sampleRate int, amplitude float32) ([]float32, error) {
	syms, ok := wordLexicon[word]
	if !ok {
		return nil, fmt.Errorf("unknown lexicon word %q", word)
	}
	if sampleRate <= 0 {
		return nil, fmt.Errorf("invalid sample rate %d", sampleRate)
	}
	if amplitude <= 0 {
		amplitude = 0.25
	}
	segLen := sampleRate * phonemeDurationMS / 1000
	out := make([]float32, len(syms)*segLen)
	for pIdx, sym := range syms {
		spec, _ := lookupPhoneme(sym)
		base := pIdx * segLen
		amp := float64(amplitude) * spec.QuietScale
		for i := 0; i < segLen; i++ {
			t := float64(i) / float64(sampleRate)
			env := 1.0
			if spec.Plosive {
				// Crisp burst right at sample 0 with slight decay across the 60 ms phoneme.
				env = 1.0 - 0.25*(float64(i)/float64(segLen))
			} else {
				// Smooth 4 ms fade-in/out for vowels/sonorants.
				ramp := sampleRate * 4 / 1000
				if ramp > 0 && i < ramp {
					env = float64(i) / float64(ramp)
				} else if ramp > 0 && i >= segLen-ramp {
					env = float64(segLen-1-i) / float64(ramp)
				}
			}
			v := 0.5 * amp * env * (math.Sin(2*math.Pi*spec.F1Hz*t) + math.Sin(2*math.Pi*spec.F2Hz*t))
			out[base+i] = float32(v)
		}
	}
	return out, nil
}

// SynthesizeAmbientFloor generates deterministic low-level non-zero ambient
// room noise (distinct from hardware-dead exact zeros).
func SynthesizeAmbientFloor(samples int, sampleRate int, seed int64, rms float32) []float32 {
	if samples <= 0 {
		return nil
	}
	rng := rand.New(rand.NewSource(seed ^ int64(sampleRate)))
	out := make([]float32, samples)
	scale := float64(rms)
	for i := range out {
		out[i] = float32(rng.NormFloat64() * scale)
	}
	return out
}

// FrameRMS computes the root-mean-square amplitude of a sample slice.
func FrameRMS(samples []float32) float64 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		v := float64(s)
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(samples)))
}

// FrameHasNonZeroSignal reports whether samples contain non-zero progression
// (distinguishing an actual silent room with ambient floor from hardware-dead
// all-zero buffers). Never acts as a voice amplitude threshold.
func FrameHasNonZeroSignal(samples []float32) bool {
	const deadZeroEps = 1e-8
	for _, s := range samples {
		if math.Abs(float64(s)) > deadZeroEps {
			return true
		}
	}
	return false
}

// goertzelAmp computes the Hann-windowed normalized sinusoidal amplitude at freqHz
// using the 2nd-order Goertzel recurrence.
func goertzelAmp(samples []float32, sampleRate int, freqHz float64) float64 {
	n := len(samples)
	if n == 0 || sampleRate <= 0 {
		return 0
	}
	omega := 2.0 * math.Pi * freqHz / float64(sampleRate)
	cosW := math.Cos(omega)
	sinW := math.Sin(omega)
	coeff := 2.0 * cosW

	var s1, s2 float64
	// Use recurrence for Hann window cos(2*pi*i/(n-1)) to avoid per-sample trig calls.
	wStep := 2.0 * math.Pi / float64(max(n-1, 1))
	wCosStep := math.Cos(wStep)
	wSinStep := math.Sin(wStep)
	wCos, wSin := 1.0, 0.0
	for _, sample := range samples {
		w := 0.5 * (1.0 - wCos)
		x := float64(sample) * w
		s0 := x + coeff*s1 - s2
		s2 = s1
		s1 = s0
		nextCos := wCos*wCosStep - wSin*wSinStep
		nextSin := wSin*wCosStep + wCos*wSinStep
		wCos, wSin = nextCos, nextSin
	}
	re := s1 - s2*cosW
	im := s2 * sinW
	// Hann coherent gain is 0.5 -> multiply by 4/n for single-sided sinusoid amplitude.
	return 4.0 * math.Hypot(re, im) / float64(n)
}

// RecognitionResult holds deterministic acoustic phoneme/word decoding output.
type RecognitionResult struct {
	HasUserSpeech      bool     `json:"has_user_speech"`
	CueEchoOnly        bool     `json:"cue_echo_only"`
	CueEchoFrameCount  int      `json:"cue_echo_frame_count"`
	SpeechFrameCount   int      `json:"speech_frame_count"`
	FirstSpeechFrame   int      `json:"first_speech_frame"`
	FirstPhonemeFrame  int      `json:"first_phoneme_frame"`
	Phonemes           []string `json:"phonemes"`
	PhonemeFrameCounts []int    `json:"phoneme_frame_counts"`
	Word               string   `json:"word"`
}

// RecognizePCM decodes phonemes and lexicon words strictly from raw PCM samples.
// A pure ready-tone echo at cfg.ToneFreqHz is explicitly distinguished from
// dual-formant speech so cue echo alone never activates speech, never appears
// in ASR, and never cancels a preview, while speech overlapping the tone is
// preserved without blanket muting.
func RecognizePCM(samples []float32, sampleRate int, cfg CueConfig) RecognitionResult {
	res := RecognitionResult{
		FirstSpeechFrame:  -1,
		FirstPhonemeFrame: -1,
	}
	if sampleRate <= 0 || len(samples) == 0 {
		return res
	}
	if cfg.ToneFreqHz <= 0 {
		cfg = DefaultCueConfig()
	}
	frameLen := sampleRate * 20 / 1000
	if frameLen <= 0 {
		return res
	}

	const (
		speechFormantThreshold = 0.010 // detects quiet vowels (~0.024) while rejecting ambient room noise (~0.0005)
		cueToneThreshold       = 0.003
	)

	var rawSyms []string
	var rawCounts []int
	frameIdx := 0
	for off := 0; off+frameLen <= len(samples); off += frameLen {
		frame := samples[off : off+frameLen]
		bestSym := ""
		bestScore := 0.0
		for _, p := range phonemeTable {
			a1 := goertzelAmp(frame, sampleRate, p.F1Hz)
			a2 := goertzelAmp(frame, sampleRate, p.F2Hz)
			score := math.Min(a1, a2)
			if score > bestScore {
				bestScore = score
				bestSym = p.Symbol
			}
		}
		cueAmp := goertzelAmp(frame, sampleRate, cfg.ToneFreqHz)

		if bestScore >= speechFormantThreshold {
			res.SpeechFrameCount++
			if res.FirstSpeechFrame < 0 {
				res.FirstSpeechFrame = frameIdx
			}
			if res.FirstPhonemeFrame < 0 {
				res.FirstPhonemeFrame = frameIdx
			}
			if len(rawSyms) > 0 && rawSyms[len(rawSyms)-1] == bestSym {
				rawCounts[len(rawCounts)-1]++
			} else {
				rawSyms = append(rawSyms, bestSym)
				rawCounts = append(rawCounts, 1)
			}
		} else if cueAmp >= cueToneThreshold {
			res.CueEchoFrameCount++
		}
		frameIdx++
	}

	// Keep phonemes with >= 2 consecutive 20 ms frames (each full phoneme is 3 frames = 60 ms).
	for i, sym := range rawSyms {
		if rawCounts[i] >= 2 {
			res.Phonemes = append(res.Phonemes, sym)
			res.PhonemeFrameCounts = append(res.PhonemeFrameCounts, rawCounts[i])
		}
	}

	res.HasUserSpeech = res.SpeechFrameCount >= 2 && len(res.Phonemes) > 0
	res.CueEchoOnly = !res.HasUserSpeech && res.CueEchoFrameCount > 0

	// Match exact phoneme sequence against the deterministic lexicon.
	if len(res.Phonemes) > 0 {
		for w, seq := range wordLexicon {
			if slices.Equal(res.Phonemes, seq) {
				res.Word = w
				break
			}
		}
	}
	return res
}

// IsCueEchoOnly reports whether samples contain ready-tone echo energy without
// any user speech phonemes.
func IsCueEchoOnly(samples []float32, sampleRate int, cfg CueConfig) bool {
	rec := RecognizePCM(samples, sampleRate, cfg)
	return rec.CueEchoOnly
}

// PCMComparison separates capture loss (missing leading PCM/phonemes relative
// to the identical uncut input) from recognition error.
type PCMComparison struct {
	ExpectedWord         string            `json:"expected_word"`
	UncutRecognition     RecognitionResult `json:"uncut_recognition"`
	CapturedRecognition  RecognitionResult `json:"captured_recognition"`
	LeadingMissingMS     float64           `json:"leading_missing_ms"`
	FirstPhonemeIntact   bool              `json:"first_phoneme_intact"`
	CaptureLoss          bool              `json:"capture_loss"`
	RecognitionErrorOnly bool              `json:"recognition_error_only"`
}

// CompareCapturedToUncut compares extracted PCM and deterministic recognition
// against the identical uncut input PCM.
func CompareCapturedToUncut(expectedWord string, uncutPCM, capturedPCM []float32, sampleRate int, cfg CueConfig) PCMComparison {
	uncutRec := RecognizePCM(uncutPCM, sampleRate, cfg)
	capRec := RecognizePCM(capturedPCM, sampleRate, cfg)

	comp := PCMComparison{
		ExpectedWord:        expectedWord,
		UncutRecognition:    uncutRec,
		CapturedRecognition: capRec,
	}

	// Compare leading phoneme frame count between uncut and captured PCM.
	uncutFirstFrames := 0
	if len(uncutRec.PhonemeFrameCounts) > 0 {
		uncutFirstFrames = uncutRec.PhonemeFrameCounts[0]
	}
	capFirstFrames := 0
	firstMatch := len(uncutRec.Phonemes) > 0 && len(capRec.Phonemes) > 0 && uncutRec.Phonemes[0] == capRec.Phonemes[0]
	if firstMatch {
		capFirstFrames = capRec.PhonemeFrameCounts[0]
	}

	missingFrames := 0
	if !firstMatch && len(uncutRec.Phonemes) > 0 {
		missingFrames = uncutFirstFrames
	} else if uncutFirstFrames > capFirstFrames {
		missingFrames = uncutFirstFrames - capFirstFrames
	}
	comp.LeadingMissingMS = float64(missingFrames) * 20.0
	comp.FirstPhonemeIntact = firstMatch && missingFrames == 0

	// Separate capture loss from recognition error:
	// - If uncut input itself failed recognition, any mismatch is recognition error, not capture loss.
	// - If uncut input recognized cleanly, missing leading frames or word loss is capture loss.
	if uncutRec.Word != expectedWord {
		comp.RecognitionErrorOnly = true
		comp.CaptureLoss = false
	} else {
		comp.CaptureLoss = capRec.Word != expectedWord || !comp.FirstPhonemeIntact
		comp.RecognitionErrorOnly = false
	}
	return comp
}
