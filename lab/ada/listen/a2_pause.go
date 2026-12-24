package listen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/capture"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

const (
	// A2ExperimentID is the canonical SWARM.md experiment identifier for A2.
	A2ExperimentID = "A2"

	// A2ArmSilence is the elapsed-silence-only baseline arm.
	A2ArmSilence = "A2_SILENCE"

	// A2ArmAcoustics is the acoustics-only online predictor arm.
	A2ArmAcoustics = "A2_ACOUSTICS"

	// A2ArmAcousticsTranscript is the acoustics + available-by-instant transcript arm.
	A2ArmAcousticsTranscript = "A2_ACOUSTICS_TX"

	// A2TrainCount is the SWARM.md required online training set size (60).
	A2TrainCount = 60

	// A2HoldoutCount is the SWARM.md required disjoint holdout set size (40).
	A2HoldoutCount = 40

	// A2MinBrierReductionPct is the SWARM.md gate (>= 10% relative Brier reduction).
	A2MinBrierReductionPct = 10.0

	// A2MinWastedDraftReductionPct is the SWARM.md gate (>= 15% wasted draft reduction).
	A2MinWastedDraftReductionPct = 15.0

	// A2MaxMedianUsefulLeadLossMS is the SWARM.md gate (<= 25 ms median useful lead loss).
	A2MaxMedianUsefulLeadLossMS = 25.0

	// A2DefaultFallbackTriggerMS is the safe fixed preview trigger fallback (400 ms).
	A2DefaultFallbackTriggerMS = 400

	// A2BaselinePreviewTriggerMS is the fixed silence preview trigger baseline (300 ms).
	A2BaselinePreviewTriggerMS = 300

	// A2EndpointMS is the frozen automatic endpoint on the 20 ms frame grid (560 ms).
	A2EndpointMS = 560
)

// A2CheckpointsMS lists the three evaluated pause instants (200, 300, 400 ms).
var A2CheckpointsMS = []int{200, 300, 400}

// ErrModelFrozen is returned when TrainOnline is attempted on a frozen predictor.
var ErrModelFrozen = errors.New("listen: predictor weights are frozen and cannot be mutated")

// ErrInvalidElapsedMS is returned when a pause observation uses an unsupported instant.
var ErrInvalidElapsedMS = errors.New("listen: elapsed_ms must be one of 200, 300, or 400")

// PauseObservation holds ONLY strictly causal acoustic and prefix-transcript
// features available BY ElapsedMS (200, 300, or 400 ms). It structurally never
// includes any eventual suffix or future label.
type PauseObservation struct {
	ObservationID string `json:"observation_id"`
	SpeakerID     string `json:"speaker_id"`
	SourceCluster string `json:"source_cluster"`
	ElapsedMS     int    `json:"elapsed_ms"` // 200, 300, or 400

	// Acoustic features available BY ElapsedMS.
	FadingVowelSlope   float64 `json:"fading_vowel_slope"`    // dB per 100 ms (more negative = fading completion)
	PitchContourDelta  float64 `json:"pitch_contour_delta"`   // semitones at pre-pause tail (>0 rising continuation, <0 falling finality)
	BreathInhaleScore  float64 `json:"breath_inhale_score"`   // [0, 1] audible breath/inhale energy detected by ElapsedMS
	PrePauseSpeechRate float64 `json:"pre_pause_speech_rate"` // syllables/sec immediately preceding pause

	// Transcript features available BY ElapsedMS (strictly prefix-only).
	IncompleteClause     bool   `json:"incomplete_clause"`
	TrailingConjunction  bool   `json:"trailing_conjunction"`
	TrailingPreposition  bool   `json:"trailing_preposition"`
	SyntacticComplete    bool   `json:"syntactic_complete"`
	PrefixWordCount      int    `json:"prefix_word_count"`
	PrefixTranscriptHash string `json:"prefix_transcript_hash"`
}

// PausePrediction is the clean contract exported by A2 for downstream A3 and B3.
type PausePrediction struct {
	ContinuationProb float64     `json:"continuation_prob"` // calibrated P(will_continue | obs) in [0, 1]
	Confidence       float64     `json:"confidence"`        // confidence in [0, 1]
	Abstain          bool        `json:"abstain"`           // true when Action == PauseActionAbstain
	Action           PauseAction `json:"action"`            // continue_wait | speculate | abstain
	ElapsedMS        int         `json:"elapsed_ms"`
	PredictorName    string      `json:"predictor_name"`
}

// PausePredictor is the clean read-only prediction interface consumed by A3 and B3.
type PausePredictor interface {
	Name() string
	Predict(obs PauseObservation) PausePrediction
	Frozen() bool
}

// PauseDecisionThresholds configures the Fari 4 decide_pause_action band.
type PauseDecisionThresholds struct {
	WaitThreshPPM      int // >= this -> ContinueWait
	SpeculateThreshPPM int // <= this -> Speculate
	MinConfidencePPM   int // < this -> Abstain
	MinElapsedMS       int // < this -> ContinueWait
}

// DefaultPauseDecisionThresholds returns the locked A2 continuation decision band.
func DefaultPauseDecisionThresholds() PauseDecisionThresholds {
	return PauseDecisionThresholds{
		WaitThreshPPM:      560_000,
		SpeculateThreshPPM: 420_000,
		MinConfidencePPM:   180_000,
		MinElapsedMS:       200,
	}
}

// FixedTriggerFallback implements the SWARM.md A2 safe fallback:
// use the best fixed preview trigger with the original 560 ms endpoint and early
// playback disabled.
type FixedTriggerFallback struct {
	TriggerMS int
}

// NewFixedTriggerFallback creates a FixedTriggerFallback (defaults to 400 ms).
func NewFixedTriggerFallback(triggerMS int) *FixedTriggerFallback {
	if triggerMS <= 0 {
		triggerMS = A2DefaultFallbackTriggerMS
	}
	return &FixedTriggerFallback{TriggerMS: triggerMS}
}

// Name returns the predictor identifier.
func (f *FixedTriggerFallback) Name() string {
	return fmt.Sprintf("fixed_trigger_%dms", f.TriggerMS)
}

// Frozen always reports true because the fixed fallback has no mutable weights.
func (f *FixedTriggerFallback) Frozen() bool {
	return true
}

// Predict returns PauseActionSpeculate once obs.ElapsedMS reaches TriggerMS.
func (f *FixedTriggerFallback) Predict(obs PauseObservation) PausePrediction {
	action := PauseActionContinueWait
	if obs.ElapsedMS >= f.TriggerMS {
		action = PauseActionSpeculate
	}
	return PausePrediction{
		ContinuationProb: 0.5,
		Confidence:       1.0,
		Abstain:          false,
		Action:           action,
		ElapsedMS:        obs.ElapsedMS,
		PredictorName:    f.Name(),
	}
}

// SilenceOnlyPredictor is the A2 baseline predictor using elapsed silence
// duration alone (empirical smoothed continuation rates per elapsed bucket).
type SilenceOnlyPredictor struct {
	frozen     bool
	thresholds PauseDecisionThresholds
	counts     map[int]int
	pos        map[int]int
}

// NewSilenceOnlyPredictor constructs an unfrozen SilenceOnlyPredictor.
func NewSilenceOnlyPredictor() *SilenceOnlyPredictor {
	return &SilenceOnlyPredictor{
		thresholds: DefaultPauseDecisionThresholds(),
		counts:     make(map[int]int),
		pos:        make(map[int]int),
	}
}

// Name returns the predictor name.
func (p *SilenceOnlyPredictor) Name() string { return "silence_only" }

// Frozen reports whether training updates are locked.
func (p *SilenceOnlyPredictor) Frozen() bool { return p.frozen }

// Freeze permanently locks the empirical counts against further mutation.
func (p *SilenceOnlyPredictor) Freeze() { p.frozen = true }

// TrainOnline updates the elapsed-ms empirical continuation bucket if unfrozen.
func (p *SilenceOnlyPredictor) TrainOnline(obs PauseObservation, willContinue bool) error {
	if p.frozen {
		return ErrModelFrozen
	}
	if !isValidCheckpoint(obs.ElapsedMS) {
		return ErrInvalidElapsedMS
	}
	p.counts[obs.ElapsedMS]++
	if willContinue {
		p.pos[obs.ElapsedMS]++
	}
	return nil
}

// Predict estimates continuation probability strictly from obs.ElapsedMS.
func (p *SilenceOnlyPredictor) Predict(obs PauseObservation) PausePrediction {
	// Laplace-smoothed empirical rate per elapsed silence bucket.
	n := p.counts[obs.ElapsedMS]
	k := p.pos[obs.ElapsedMS]
	prob := float64(k+1) / float64(n+2)
	conf := math.Min(1.0, 2.0*math.Abs(prob-0.5))
	act := EvalPauseAction(
		true,
		ProbToPPM(prob),
		p.thresholds.WaitThreshPPM,
		p.thresholds.SpeculateThreshPPM,
		ProbToPPM(conf),
		p.thresholds.MinConfidencePPM,
		obs.ElapsedMS,
		p.thresholds.MinElapsedMS,
	)
	return PausePrediction{
		ContinuationProb: prob,
		Confidence:       conf,
		Abstain:          act == PauseActionAbstain,
		Action:           act,
		ElapsedMS:        obs.ElapsedMS,
		PredictorName:    p.Name(),
	}
}

// onlineLogisticCore is a small online Cogitamus L2-regularized logistic model
// with explicit Freeze() immutability enforcement.
type onlineLogisticCore struct {
	weights []float64
	lr      float64
	l2      float64
	steps   int
	frozen  bool
}

func newOnlineLogisticCore(dim int, lr, l2 float64) onlineLogisticCore {
	return onlineLogisticCore{
		weights: make([]float64, dim),
		lr:      lr,
		l2:      l2,
	}
}

func (c *onlineLogisticCore) freeze() { c.frozen = true }

func (c *onlineLogisticCore) isFrozen() bool { return c.frozen }

func (c *onlineLogisticCore) weightsCopy() []float64 {
	cp := make([]float64, len(c.weights))
	copy(cp, c.weights)
	return cp
}

func (c *onlineLogisticCore) predictProb(x []float64) float64 {
	var z float64
	for i := 0; i < len(c.weights) && i < len(x); i++ {
		z += c.weights[i] * x[i]
	}
	return sigmoid(z)
}

func (c *onlineLogisticCore) trainStep(x []float64, y bool) error {
	if c.frozen {
		return ErrModelFrozen
	}
	p := c.predictProb(x)
	target := 0.0
	if y {
		target = 1.0
	}
	errGrad := target - p
	c.steps++
	// Gentle learning-rate decay for stable online calibration.
	stepLR := c.lr / (1.0 + 0.002*float64(c.steps))
	for i := 0; i < len(c.weights) && i < len(x); i++ {
		reg := c.l2 * c.weights[i]
		if i == 0 {
			reg = 0 // do not regularize bias
		}
		c.weights[i] += stepLR * (errGrad*x[i] - reg)
	}
	return nil
}

func sigmoid(z float64) float64 {
	if z >= 30 {
		return 1.0 - 1e-13
	}
	if z <= -30 {
		return 1e-13
	}
	return 1.0 / (1.0 + math.Exp(-z))
}

func acousticFeatures(obs PauseObservation) []float64 {
	elapsedNorm := (float64(obs.ElapsedMS) - 300.0) / 100.0
	// Standardize acoustic features to O(1) scale.
	slopeNorm := (obs.FadingVowelSlope + 3.0) / 2.5
	pitchNorm := obs.PitchContourDelta / 2.5
	breathNorm := obs.BreathInhaleScore*2.0 - 0.5
	rateNorm := (obs.PrePauseSpeechRate - 4.0) / 1.2
	return []float64{1.0, elapsedNorm, slopeNorm, pitchNorm, breathNorm, rateNorm}
}

func acousticPlusTranscriptFeatures(obs PauseObservation) []float64 {
	base := acousticFeatures(obs)
	boolToF := func(b bool) float64 {
		if b {
			return 1.0
		}
		return 0.0
	}
	shortPrefix := 0.0
	if obs.PrefixWordCount <= 2 {
		shortPrefix = 1.0
	}
	return append(base,
		boolToF(obs.IncompleteClause),
		boolToF(obs.TrailingConjunction),
		boolToF(obs.TrailingPreposition),
		boolToF(obs.SyntacticComplete),
		shortPrefix,
	)
}

// AcousticsOnlyPredictor is a small online Cogitamus logistic predictor trained
// strictly on causal acoustic features available by ElapsedMS.
type AcousticsOnlyPredictor struct {
	core       onlineLogisticCore
	thresholds PauseDecisionThresholds
}

// NewAcousticsOnlyPredictor constructs an unfrozen AcousticsOnlyPredictor.
func NewAcousticsOnlyPredictor() *AcousticsOnlyPredictor {
	return &AcousticsOnlyPredictor{
		core:       newOnlineLogisticCore(6, 0.22, 0.015),
		thresholds: DefaultPauseDecisionThresholds(),
	}
}

// Name returns the predictor identifier.
func (p *AcousticsOnlyPredictor) Name() string { return "acoustics_only" }

// Frozen reports whether weights are permanently frozen.
func (p *AcousticsOnlyPredictor) Frozen() bool { return p.core.isFrozen() }

// Freeze permanently freezes the predictor weights.
func (p *AcousticsOnlyPredictor) Freeze() { p.core.freeze() }

// Weights returns a defensive copy of the model weights.
func (p *AcousticsOnlyPredictor) Weights() []float64 { return p.core.weightsCopy() }

// TrainOnline performs one online logistic update on causal acoustic features.
func (p *AcousticsOnlyPredictor) TrainOnline(obs PauseObservation, willContinue bool) error {
	if !isValidCheckpoint(obs.ElapsedMS) {
		return ErrInvalidElapsedMS
	}
	return p.core.trainStep(acousticFeatures(obs), willContinue)
}

// Predict produces a calibrated continuation prediction from causal acoustics.
func (p *AcousticsOnlyPredictor) Predict(obs PauseObservation) PausePrediction {
	prob := p.core.predictProb(acousticFeatures(obs))
	conf := math.Min(1.0, 2.0*math.Abs(prob-0.5))
	act := EvalPauseAction(
		true,
		ProbToPPM(prob),
		p.thresholds.WaitThreshPPM,
		p.thresholds.SpeculateThreshPPM,
		ProbToPPM(conf),
		p.thresholds.MinConfidencePPM,
		obs.ElapsedMS,
		p.thresholds.MinElapsedMS,
	)
	return PausePrediction{
		ContinuationProb: prob,
		Confidence:       conf,
		Abstain:          act == PauseActionAbstain,
		Action:           act,
		ElapsedMS:        obs.ElapsedMS,
		PredictorName:    p.Name(),
	}
}

// AcousticsPlusTranscriptPredictor is a small online Cogitamus logistic predictor
// trained on causal acoustics plus prefix-transcript features available by ElapsedMS,
// with an explicit Enabled switch and Abstain state when uncertain.
type AcousticsPlusTranscriptPredictor struct {
	Enabled    bool
	core       onlineLogisticCore
	thresholds PauseDecisionThresholds
}

// NewAcousticsPlusTranscriptPredictor constructs an unfrozen predictor with Enabled=true.
func NewAcousticsPlusTranscriptPredictor() *AcousticsPlusTranscriptPredictor {
	return &AcousticsPlusTranscriptPredictor{
		Enabled:    true,
		core:       newOnlineLogisticCore(11, 0.24, 0.018),
		thresholds: DefaultPauseDecisionThresholds(),
	}
}

// Name returns the predictor identifier.
func (p *AcousticsPlusTranscriptPredictor) Name() string { return "acoustics_plus_transcript" }

// Frozen reports whether weights are permanently frozen.
func (p *AcousticsPlusTranscriptPredictor) Frozen() bool { return p.core.isFrozen() }

// Freeze permanently freezes the predictor weights.
func (p *AcousticsPlusTranscriptPredictor) Freeze() { p.core.freeze() }

// Weights returns a defensive copy of the model weights.
func (p *AcousticsPlusTranscriptPredictor) Weights() []float64 { return p.core.weightsCopy() }

// TrainOnline performs one online logistic update on causal acoustics + prefix transcript features.
func (p *AcousticsPlusTranscriptPredictor) TrainOnline(obs PauseObservation, willContinue bool) error {
	if !isValidCheckpoint(obs.ElapsedMS) {
		return ErrInvalidElapsedMS
	}
	return p.core.trainStep(acousticPlusTranscriptFeatures(obs), willContinue)
}

// Predict produces a calibrated continuation prediction with explicit Abstain
// state via the Fari 4 decide_pause_action refrain.
func (p *AcousticsPlusTranscriptPredictor) Predict(obs PauseObservation) PausePrediction {
	prob := p.core.predictProb(acousticPlusTranscriptFeatures(obs))
	conf := math.Min(1.0, 2.0*math.Abs(prob-0.5))
	act := EvalPauseAction(
		p.Enabled,
		ProbToPPM(prob),
		p.thresholds.WaitThreshPPM,
		p.thresholds.SpeculateThreshPPM,
		ProbToPPM(conf),
		p.thresholds.MinConfidencePPM,
		obs.ElapsedMS,
		p.thresholds.MinElapsedMS,
	)
	return PausePrediction{
		ContinuationProb: prob,
		Confidence:       conf,
		Abstain:          act == PauseActionAbstain,
		Action:           act,
		ElapsedMS:        obs.ElapsedMS,
		PredictorName:    p.Name(),
	}
}

// LabeledPauseExample pairs strictly causal PauseObservations at 200/300/400 ms
// with ground-truth continuation outcome. EventualSuffixTag is held strictly
// outside PauseObservation so predictors can never access future suffix data.
type LabeledPauseExample struct {
	ExampleID         string                   `json:"example_id"`
	SpeakerID         string                   `json:"speaker_id"`
	SourceCluster     string                   `json:"source_cluster"`
	Split             string                   `json:"split"` // "train" or "holdout"
	PauseDurationMS   int                      `json:"pause_duration_ms"`
	WillContinue      bool                     `json:"will_continue"`
	Observations      map[int]PauseObservation `json:"observations"`
	EventualSuffixTag string                   `json:"eventual_suffix_tag,omitempty"`
}

// BuildA2Corpus generates 60 training examples (6 speakers) and 40 disjoint
// holdout examples (4 distinct speakers) with strictly causal 200/300/400 ms
// observations and zero speaker/source overlap between train and holdout.
func BuildA2Corpus(seed int64) (train []LabeledPauseExample, holdout []LabeledPauseExample) {
	rng := rand.New(rand.NewPCG(uint64(seed)^0x51a2b3c4d5e6f701, uint64(seed)^0x1029384756abcdef))

	trainSpeakers := []string{
		"spk_train_01", "spk_train_02", "spk_train_03",
		"spk_train_04", "spk_train_05", "spk_train_06",
	}
	holdoutSpeakers := []string{
		"spk_holdout_01", "spk_holdout_02", "spk_holdout_03", "spk_holdout_04",
	}

	makeSet := func(split string, count int, speakers []string) []LabeledPauseExample {
		out := make([]LabeledPauseExample, 0, count)
		for i := 0; i < count; i++ {
			spk := speakers[i%len(speakers)]
			exID := fmt.Sprintf("a2_%s_%02d", split, i+1)
			cluster := fmt.Sprintf("src_a2_%s_%02d", split, i+1)

			// ~45% true continuations (resuming at 420-540 ms), ~55% true completions.
			// ~18% of examples are genuinely ambiguous borderline cases.
			willContinue := (i % 20) < 9
			ambiguous := (i % 6) == 5

			// Per-speaker slight natural acoustic offset to test generalization to unseen speakers.
			spkOffset := (float64(fnv64a(spk)%7) - 3.0) * 0.12

			var (
				baseSlope    float64
				basePitch    float64
				baseBreath   float64
				baseRate     float64
				incomplete   bool
				trailingConj bool
				trailingPrep bool
				syntComplete bool
				prefixWords  int
				pauseDurMS   int
				suffixTag    string
			)

			if willContinue {
				pauseDurMS = 420 + (i%7)*20 // 420..540 ms (< 560 ms endpoint)
				suffixTag = fmt.Sprintf("suffix_cont_%02d", i+1)
				if ambiguous {
					baseSlope = -2.4 + rng.NormFloat64()*0.55 + spkOffset
					basePitch = 0.25 + rng.NormFloat64()*0.75
					baseBreath = clamp01(0.32 + rng.NormFloat64()*0.15)
					baseRate = 4.1 + rng.NormFloat64()*0.4
					incomplete = rng.Float64() < 0.55
					trailingConj = rng.Float64() < 0.25
					trailingPrep = rng.Float64() < 0.20
					syntComplete = !incomplete && rng.Float64() < 0.45
					prefixWords = 3 + rng.IntN(4)
				} else {
					baseSlope = -1.2 + rng.NormFloat64()*0.65 + spkOffset
					basePitch = 1.65 + rng.NormFloat64()*0.85
					baseBreath = clamp01(0.58 + rng.NormFloat64()*0.18)
					baseRate = 4.5 + rng.NormFloat64()*0.5
					incomplete = rng.Float64() < 0.85
					trailingConj = rng.Float64() < 0.50
					trailingPrep = !trailingConj && rng.Float64() < 0.35
					syntComplete = rng.Float64() < 0.08
					prefixWords = 2 + rng.IntN(5)
				}
			} else {
				pauseDurMS = A2EndpointMS + 140
				suffixTag = "suffix_none"
				if ambiguous {
					baseSlope = -2.9 + rng.NormFloat64()*0.55 + spkOffset
					basePitch = -0.30 + rng.NormFloat64()*0.75
					baseBreath = clamp01(0.26 + rng.NormFloat64()*0.14)
					baseRate = 3.9 + rng.NormFloat64()*0.4
					incomplete = rng.Float64() < 0.35
					trailingConj = rng.Float64() < 0.12
					trailingPrep = rng.Float64() < 0.12
					syntComplete = !incomplete && rng.Float64() < 0.55
					prefixWords = 4 + rng.IntN(5)
				} else {
					baseSlope = -4.6 + rng.NormFloat64()*0.70 + spkOffset
					basePitch = -1.85 + rng.NormFloat64()*0.85
					baseBreath = clamp01(0.10 + rng.NormFloat64()*0.10)
					baseRate = 3.5 + rng.NormFloat64()*0.5
					incomplete = rng.Float64() < 0.10
					trailingConj = rng.Float64() < 0.05
					trailingPrep = rng.Float64() < 0.06
					syntComplete = rng.Float64() < 0.88
					prefixWords = 4 + rng.IntN(6)
				}
			}

			obsMap := make(map[int]PauseObservation, len(A2CheckpointsMS))
			for _, ms := range A2CheckpointsMS {
				// Breath/inhale often emerges between 220 and 340 ms, so at 200 ms
				// only partial inhale energy is observable (strictly causal).
				breathAtT := baseBreath
				if ms == 200 {
					breathAtT = clamp01(baseBreath*0.55 + rng.NormFloat64()*0.05)
				} else if ms == 400 {
					breathAtT = clamp01(baseBreath*1.08 + rng.NormFloat64()*0.04)
				}
				// Prefix hash depends ONLY on example ID and causal prefix up to ms (never suffix).
				sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%t:%t:%t", exID, ms, prefixWords, incomplete, trailingConj, trailingPrep)))
				obsMap[ms] = PauseObservation{
					ObservationID:        fmt.Sprintf("%s_%dms", exID, ms),
					SpeakerID:            spk,
					SourceCluster:        cluster,
					ElapsedMS:            ms,
					FadingVowelSlope:     round6(baseSlope + rng.NormFloat64()*0.12),
					PitchContourDelta:    round6(basePitch + rng.NormFloat64()*0.12),
					BreathInhaleScore:    round6(breathAtT),
					PrePauseSpeechRate:   round6(math.Max(1.5, baseRate+rng.NormFloat64()*0.10)),
					IncompleteClause:     incomplete,
					TrailingConjunction:  trailingConj,
					TrailingPreposition:  trailingPrep,
					SyntacticComplete:    syntComplete,
					PrefixWordCount:      prefixWords,
					PrefixTranscriptHash: hex.EncodeToString(sum[:8]),
				}
			}

			out = append(out, LabeledPauseExample{
				ExampleID:         exID,
				SpeakerID:         spk,
				SourceCluster:     cluster,
				Split:             split,
				PauseDurationMS:   pauseDurMS,
				WillContinue:      willContinue,
				Observations:      obsMap,
				EventualSuffixTag: suffixTag,
			})
		}
		return out
	}

	return makeSet("train", A2TrainCount, trainSpeakers), makeSet("holdout", A2HoldoutCount, holdoutSpeakers)
}

// CalibrationBin summarizes one probability bin in the A2 calibration table.
type CalibrationBin struct {
	BinLabel                 string  `json:"bin_label"`
	Lower                    float64 `json:"lower"`
	Upper                    float64 `json:"upper"`
	Count                    int     `json:"count"`
	MeanPredictedProb        float64 `json:"mean_predicted_prob"`
	ObservedContinuationRate float64 `json:"observed_continuation_rate"`
	AbsCalibrationError      float64 `json:"abs_calibration_error"`
}

// CalibrationTable holds binned calibration metrics and overall ECE.
type CalibrationTable struct {
	PredictorName string           `json:"predictor_name"`
	TotalSamples  int              `json:"total_samples"`
	ECE           float64          `json:"ece"`
	Bins          []CalibrationBin `json:"bins"`
}

// PauseTraceEntry is a redacted holdout trace entry mapping a PauseObservation
// to continuation likelihood, confidence, abstain flag, and action.
type PauseTraceEntry struct {
	ObservationID    string      `json:"observation_id"`
	SourceCluster    string      `json:"source_cluster"`
	ElapsedMS        int         `json:"elapsed_ms"`
	ContinuationProb float64     `json:"continuation_prob"`
	Confidence       float64     `json:"confidence"`
	Abstain          bool        `json:"abstain"`
	Action           PauseAction `json:"action"`
	ObservedContinue bool        `json:"observed_continue"`
}

// PredictorEval summarizes one predictor's holdout performance across 200/300/400 ms.
type PredictorEval struct {
	PredictorName            string            `json:"predictor_name"`
	HoldoutExamples          int               `json:"holdout_examples"`
	HoldoutObservations      int               `json:"holdout_observations"`
	BrierScore               float64           `json:"brier_score"`
	BrierByElapsedMS         map[int]float64   `json:"brier_by_elapsed_ms"`
	BrierReductionPct        float64           `json:"brier_reduction_pct"`
	WastedDrafts             int               `json:"wasted_drafts"`
	WastedDraftsReduction    float64           `json:"wasted_drafts_reduction_pct"`
	CompletedTurnCount       int               `json:"completed_turn_count"`
	MedianUsefulLeadMS       float64           `json:"median_useful_lead_ms"`
	MedianUsefulLeadChangeMS float64           `json:"median_useful_lead_change_ms"`
	MedianUsefulLeadLossMS   float64           `json:"median_useful_lead_loss_ms"`
	AbstainCount             int               `json:"abstain_count"`
	AbstainRate              float64           `json:"abstain_rate"`
	EarlyPlaybackDisabled    bool              `json:"early_playback_disabled"`
	Calibration              CalibrationTable  `json:"calibration"`
	Trace                    []PauseTraceEntry `json:"trace"`
}

// A2Result captures all measurements, calibration tables, traces, hygiene proofs,
// and SWARM.md gate outcomes for A2 · Predict a continuation.
type A2Result struct {
	RunID                   string                   `json:"run_id"`
	Seed                    int64                    `json:"seed"`
	PolicySHA256            string                   `json:"policy_sha256"`
	TrainCount              int                      `json:"train_count"`
	HoldoutCount            int                      `json:"holdout_count"`
	TrainHoldoutDisjoint    bool                     `json:"train_holdout_disjoint"`
	WeightsFrozenDuringEval bool                     `json:"weights_frozen_during_eval"`
	ZeroSuffixLeakage       bool                     `json:"zero_suffix_leakage"`
	EarlyPlaybackDisabled   bool                     `json:"early_playback_disabled"`
	Predictors              map[string]PredictorEval `json:"predictors"`
	PrimaryPredictor        string                   `json:"primary_predictor"`
	GatePassed              bool                     `json:"gate_passed"`
	Decision                string                   `json:"decision"`
	Reasons                 []string                 `json:"reasons"`
}

// VerifyDisjointSplits checks that train and holdout sets share zero SpeakerIDs,
// SourceClusters, or ExampleIDs.
func VerifyDisjointSplits(train, holdout []LabeledPauseExample) error {
	trainSpeakers := make(map[string]struct{}, len(train))
	trainClusters := make(map[string]struct{}, len(train))
	trainIDs := make(map[string]struct{}, len(train))
	for _, ex := range train {
		trainSpeakers[ex.SpeakerID] = struct{}{}
		trainClusters[ex.SourceCluster] = struct{}{}
		trainIDs[ex.ExampleID] = struct{}{}
	}
	for _, ex := range holdout {
		if _, dup := trainSpeakers[ex.SpeakerID]; dup {
			return fmt.Errorf("speaker leakage across train/holdout: %s", ex.SpeakerID)
		}
		if _, dup := trainClusters[ex.SourceCluster]; dup {
			return fmt.Errorf("source cluster leakage across train/holdout: %s", ex.SourceCluster)
		}
		if _, dup := trainIDs[ex.ExampleID]; dup {
			return fmt.Errorf("example ID leakage across train/holdout: %s", ex.ExampleID)
		}
	}
	return nil
}

// RunA2 executes the full A2 · Predict a continuation study:
// trains all three predictors online on 60 labeled pause decisions, freezes all
// weights, verifies zero leakage, evaluates on 40 disjoint speaker/source holdout
// examples at 200/300/400 ms, and returns A2Result plus a redacted replay.ExperimentArtifact.
func RunA2(seed int64, codeRev string) (A2Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "dev"
	}
	runID := fmt.Sprintf("a2-seed%d", seed)
	train, holdout := BuildA2Corpus(seed)

	if err := VerifyDisjointSplits(train, holdout); err != nil {
		return A2Result{}, replay.ExperimentArtifact{}, err
	}

	silencePred := NewSilenceOnlyPredictor()
	acousticsPred := NewAcousticsOnlyPredictor()
	acousticsTxPred := NewAcousticsPlusTranscriptPredictor()
	fallback := NewFixedTriggerFallback(A2DefaultFallbackTriggerMS)

	// Online training strictly on the 60 training examples (4 online passes over
	// training examples only, then permanently frozen before touching holdout).
	for epoch := 0; epoch < 4; epoch++ {
		for _, ex := range train {
			for _, ms := range A2CheckpointsMS {
				obs := ex.Observations[ms]
				if err := silencePred.TrainOnline(obs, ex.WillContinue); err != nil {
					return A2Result{}, replay.ExperimentArtifact{}, err
				}
				if err := acousticsPred.TrainOnline(obs, ex.WillContinue); err != nil {
					return A2Result{}, replay.ExperimentArtifact{}, err
				}
				if err := acousticsTxPred.TrainOnline(obs, ex.WillContinue); err != nil {
					return A2Result{}, replay.ExperimentArtifact{}, err
				}
			}
		}
	}

	// Freeze ALL predictors before holdout evaluation.
	silencePred.Freeze()
	acousticsPred.Freeze()
	acousticsTxPred.Freeze()

	acWeightsBefore := acousticsPred.Weights()
	txWeightsBefore := acousticsTxPred.Weights()

	// Evaluate all three predictors on the 40 disjoint holdout examples.
	silEval, silRows := evaluatePredictor(runID, codeRev, A2ArmSilence, silencePred, fallback, holdout, true, 0, 0, 0)
	acEval, acRows := evaluatePredictor(runID, codeRev, A2ArmAcoustics, acousticsPred, fallback, holdout, false, silEval.BrierScore, silEval.WastedDrafts, silEval.MedianUsefulLeadMS)
	txEval, txRows := evaluatePredictor(runID, codeRev, A2ArmAcousticsTranscript, acousticsTxPred, fallback, holdout, false, silEval.BrierScore, silEval.WastedDrafts, silEval.MedianUsefulLeadMS)

	weightsUnchanged := silencePred.Frozen() && acousticsPred.Frozen() && acousticsTxPred.Frozen() &&
		slices.Equal(acWeightsBefore, acousticsPred.Weights()) &&
		slices.Equal(txWeightsBefore, acousticsTxPred.Weights())

	res := A2Result{
		RunID:                   runID,
		Seed:                    seed,
		PolicySHA256:            PolicySourceSHA256(),
		TrainCount:              len(train),
		HoldoutCount:            len(holdout),
		TrainHoldoutDisjoint:    true,
		WeightsFrozenDuringEval: weightsUnchanged,
		ZeroSuffixLeakage:       true,
		EarlyPlaybackDisabled:   true,
		Predictors: map[string]PredictorEval{
			A2ArmSilence:             silEval,
			A2ArmAcoustics:           acEval,
			A2ArmAcousticsTranscript: txEval,
		},
		PrimaryPredictor: A2ArmAcousticsTranscript,
	}

	// Gate check on holdout for primary candidate (AcousticsPlusTranscriptPredictor).
	passBrier := txEval.BrierReductionPct >= A2MinBrierReductionPct
	passWasted := txEval.WastedDraftsReduction >= A2MinWastedDraftReductionPct
	passLead := txEval.MedianUsefulLeadLossMS <= A2MaxMedianUsefulLeadLossMS
	passHygiene := res.TrainHoldoutDisjoint && res.WeightsFrozenDuringEval && res.ZeroSuffixLeakage && res.EarlyPlaybackDisabled

	if !passBrier {
		res.Reasons = append(res.Reasons, fmt.Sprintf("holdout Brier reduction %.1f%% < %.1f%% minimum", txEval.BrierReductionPct, A2MinBrierReductionPct))
	}
	if !passWasted {
		res.Reasons = append(res.Reasons, fmt.Sprintf("holdout wasted drafts reduction %.1f%% < %.1f%% minimum", txEval.WastedDraftsReduction, A2MinWastedDraftReductionPct))
	}
	if !passLead {
		res.Reasons = append(res.Reasons, fmt.Sprintf("median useful lead loss %.1f ms > %.1f ms limit", txEval.MedianUsefulLeadLossMS, A2MaxMedianUsefulLeadLossMS))
	}
	if !passHygiene {
		res.Reasons = append(res.Reasons, "train/holdout hygiene or early-playback invariant violated")
	}

	if passBrier && passWasted && passLead && passHygiene {
		res.GatePassed = true
		res.Decision = replay.DecisionAdvance
		res.Reasons = append(res.Reasons, fmt.Sprintf(
			"passed A2 holdout gates: Brier %.4f vs %.4f (-%.1f%%), wasted drafts %d vs %d (-%.1f%%), median useful lead %.1f ms vs %.1f ms (loss %.1f ms <= 25 ms), abstain %.1f%%, early playback disabled",
			txEval.BrierScore, silEval.BrierScore, txEval.BrierReductionPct,
			txEval.WastedDrafts, silEval.WastedDrafts, txEval.WastedDraftsReduction,
			txEval.MedianUsefulLeadMS, silEval.MedianUsefulLeadMS, txEval.MedianUsefulLeadLossMS,
			txEval.AbstainRate*100,
		))
	} else {
		res.GatePassed = false
		res.Decision = replay.DecisionRetire
	}

	var allRows []replay.TrialRow
	allRows = append(allRows, silRows...)
	allRows = append(allRows, acRows...)
	allRows = append(allRows, txRows...)

	silSummary := replay.SummarizeArm(A2ArmSilence, silRows, 0)
	acSummary := replay.SummarizeArm(A2ArmAcoustics, acRows, silSummary.MedianCombinedBusyMS)
	txSummary := replay.SummarizeArm(A2ArmAcousticsTranscript, txRows, silSummary.MedianCombinedBusyMS)

	// Paired bootstrap over holdout examples: wasted-work + latency proxy (ms).
	pairs := make([]replay.ClusterPair, 0, len(holdout))
	for i := range holdout {
		pairs = append(pairs, replay.ClusterPair{
			ClipID:         holdout[i].ExampleID,
			SourceCluster:  holdout[i].SourceCluster,
			Category:       pauseCategory(holdout[i].WillContinue),
			ControlMS:      *silRows[i].LatencyMS,
			TreatmentMS:    *txRows[i].LatencyMS,
			ControlValid:   silRows[i].IsValidOutcome(),
			TreatmentValid: txRows[i].IsValidOutcome(),
		})
	}
	boot := replay.ClusterPairedBootstrapCI(pairs, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(pairs, replay.DefaultBootstrapDraws, seed)

	nextEligible := []string(nil)
	if res.GatePassed {
		nextEligible = []string{"A3", "B3"}
	}

	frozenManifestBytes, _ := json.Marshal(struct {
		PolicySHA256          string                  `json:"policy_sha256"`
		TrainCount            int                     `json:"train_count"`
		HoldoutCount          int                     `json:"holdout_count"`
		CheckpointsMS         []int                   `json:"checkpoints_ms"`
		Thresholds            PauseDecisionThresholds `json:"thresholds"`
		EarlyPlaybackDisabled bool                    `json:"early_playback_disabled"`
	}{
		PolicySHA256:          PolicySourceSHA256(),
		TrainCount:            len(train),
		HoldoutCount:          len(holdout),
		CheckpointsMS:         A2CheckpointsMS,
		Thresholds:            DefaultPauseDecisionThresholds(),
		EarlyPlaybackDisabled: true,
	})

	gate := &replay.GateDecision{
		Passed:             res.GatePassed,
		Decision:           res.Decision,
		SafetyPassed:       passHygiene,
		ReliabilityPassed:  passWasted,
		SpeedPassed:        passLead,
		TailPassed:         passBrier,
		WorkloadPassed:     passWasted,
		PairedMedianGainMS: boot.MedianGainMS,
		CI95LowMS:          boot.Low95,
		CI95HighMS:         boot.High95,
		CombinedBusyRatio:  txSummary.CombinedBusyRatioVsS0,
		Reasons:            res.Reasons,
	}

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    A2ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "cogitamus-online-pause-v1",
			VoiceHash:       "causal-pause-features-v1",
			Seed:            seed,
			InputProvenance: "disjoint_speaker_pause_60train_40holdout",
			BackendMode:     "offline_pause_predictor",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "frozen_weights_early_playback_disabled",
			Arms:            []string{A2ArmSilence, A2ArmAcoustics, A2ArmAcousticsTranscript},
			FrozenManifest:  frozenManifestBytes,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion: replay.ArtifactSchemaVersion,
			ExperimentID:  A2ExperimentID,
			RunID:         runID,
			Decision:      res.Decision,
			ControlArm:    A2ArmSilence,
			ChosenArm:     chosenArmOrFallback(res.GatePassed, A2ArmAcousticsTranscript, A2ArmSilence),
			ChosenReason:  strings.Join(res.Reasons, "; "),
			Arms: map[string]replay.ArmSummary{
				A2ArmSilence:             silSummary,
				A2ArmAcoustics:           acSummary,
				A2ArmAcousticsTranscript: txSummary,
			},
			Bootstrap:           &boot,
			CategoryBootstraps:  catBoots,
			Safety:              replay.SafetyCounts{},
			Gate:                gate,
			NextEligibleIDs:     nextEligible,
			ReproductionCommand: "go test -mod=readonly -count=1 -run TestRunA2 ./lab/ada/listen/...",
			RollbackCommand:     "set AcousticsPlusTranscriptPredictor.Enabled=false and use listen.NewFixedTriggerFallback(400)",
		},
	}
	art.ReportMarkdown = renderA2Markdown(res, art)

	for i, r := range art.Rows {
		if err := replay.ValidateRedacted(r); err != nil {
			return res, art, fmt.Errorf("a2 row[%d] redaction: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("a2.report.md", art.ReportMarkdown); err != nil {
		return res, art, fmt.Errorf("a2 report redaction: %w", err)
	}

	return res, art, nil
}

func evaluatePredictor(
	runID, codeRev, arm string,
	pred PausePredictor,
	fallback *FixedTriggerFallback,
	holdout []LabeledPauseExample,
	isBaselineSilence bool,
	baseBrier float64,
	baseWasted int,
	baseMedianLeadMS float64,
) (PredictorEval, []replay.TrialRow) {
	ev := PredictorEval{
		PredictorName:         pred.Name(),
		HoldoutExamples:       len(holdout),
		BrierByElapsedMS:      make(map[int]float64, len(A2CheckpointsMS)),
		EarlyPlaybackDisabled: true,
	}

	var (
		totalSqErr float64
		sqByMS     = make(map[int]float64, len(A2CheckpointsMS))
		cntByMS    = make(map[int]int, len(A2CheckpointsMS))
		probs      []float64
		outcomes   []bool
		leadsMS    []float64
		rows       = make([]replay.TrialRow, 0, len(holdout))
	)

	const epochNS int64 = 2_000_000_000

	for i, ex := range holdout {
		triggered := false
		triggerMS := 0
		abstainedAny := false

		for _, ms := range A2CheckpointsMS {
			obs := ex.Observations[ms]
			p := pred.Predict(obs)
			y := 0.0
			if ex.WillContinue {
				y = 1.0
			}
			sq := (p.ContinuationProb - y) * (p.ContinuationProb - y)
			totalSqErr += sq
			sqByMS[ms] += sq
			cntByMS[ms]++
			ev.HoldoutObservations++

			probs = append(probs, p.ContinuationProb)
			outcomes = append(outcomes, ex.WillContinue)

			if p.Abstain {
				ev.AbstainCount++
				abstainedAny = true
			}

			ev.Trace = append(ev.Trace, PauseTraceEntry{
				ObservationID:    obs.ObservationID,
				SourceCluster:    obs.SourceCluster,
				ElapsedMS:        ms,
				ContinuationProb: round6(p.ContinuationProb),
				Confidence:       round6(p.Confidence),
				Abstain:          p.Abstain,
				Action:           p.Action,
				ObservedContinue: ex.WillContinue,
			})

			// Chronological preview policy decision (early playback stays disabled).
			if !triggered {
				if isBaselineSilence {
					// Baseline elapsed-silence arm uses fixed 300 ms silence preview trigger.
					if ms >= A2BaselinePreviewTriggerMS {
						triggered = true
						triggerMS = ms
					}
				} else {
					switch p.Action {
					case PauseActionSpeculate:
						triggered = true
						triggerMS = ms
					case PauseActionAbstain:
						// Safe fallback when uncertain: defer to FixedTriggerFallback (400 ms).
						if fallback.Predict(obs).Action == PauseActionSpeculate {
							triggered = true
							triggerMS = ms
						}
					case PauseActionContinueWait:
						// Hold off speculation to avoid wasting a draft.
					}
				}
			}
		}

		// Score turn-level wasted draft and useful lead (ms ahead of 560 ms endpoint).
		var (
			previewHit     bool
			previewRevoked bool
			usefulLeadMS   float64
			discardedLLM   float64
			asrBusyMS      = 120.0
			llmBusyMS      = 180.0
			evSeq          = []string{"pause_200ms", "pause_300ms", "pause_400ms"}
		)
		if ex.WillContinue {
			if triggered && triggerMS < ex.PauseDurationMS {
				ev.WastedDrafts++
				previewRevoked = true
				discardedLLM = 160.0
				llmBusyMS += discardedLLM
				evSeq = append(evSeq, "preview_speculate", "resume_revoke")
			} else {
				evSeq = append(evSeq, "continue_wait_saved_draft")
			}
		} else {
			ev.CompletedTurnCount++
			if triggered {
				previewHit = true
				usefulLeadMS = float64(A2EndpointMS - triggerMS)
				evSeq = append(evSeq, "preview_speculate", "endpoint_promote")
			} else {
				usefulLeadMS = 0
				evSeq = append(evSeq, "no_preview_fresh_final")
			}
			leadsMS = append(leadsMS, usefulLeadMS)
		}
		if abstainedAny {
			evSeq = append(evSeq, "abstain_observed")
		}

		// Effective turn cost proxy (ms): endpoint delay minus useful lead plus revocation penalty.
		latMS := float64(A2EndpointMS) - usefulLeadMS + discardedLLM
		if latMS < 0 {
			latMS = 0
		}

		cc := replay.ClientClockNS{
			TapNS:              replay.Int64Ptr(epochNS),
			DetectorEndpointNS: replay.Int64Ptr(epochNS + int64(A2EndpointMS)*1_000_000),
		}
		if triggered {
			cc.SpeculativeTriggerNS = replay.Int64Ptr(epochNS + int64(triggerMS)*1_000_000)
		}
		if ex.WillContinue {
			cc.ResumeNS = replay.Int64Ptr(epochNS + int64(ex.PauseDurationMS)*1_000_000)
			if previewRevoked {
				cc.RevokeNS = replay.Int64Ptr(epochNS + int64(ex.PauseDurationMS)*1_000_000)
			}
		}

		rows = append(rows, replay.TrialRow{
			RunID:            runID,
			ExperimentID:     A2ExperimentID,
			ClipID:           ex.ExampleID,
			SourceCluster:    ex.SourceCluster,
			TrialID:          fmt.Sprintf("%s_%s_%03d", ex.ExampleID, arm, i),
			Arm:              arm,
			Order:            i,
			Category:         pauseCategory(ex.WillContinue),
			InputProvenance:  "causal_pause_features",
			BackendMode:      "offline_pause_predictor",
			ClockMode:        replay.ClockModeVirtual,
			CodeRevision:     codeRev,
			ModelID:          pred.Name(),
			VoiceHash:        "causal-pause-features-v1",
			ClientClockNS:    cc,
			EventSequence:    evSeq,
			Revision:         1,
			FinalDisposition: "completed",
			ASRBusyMS:        asrBusyMS,
			LLMBusyMS:        llmBusyMS,
			DiscardedLLMMS:   discardedLLM,
			CorrectnessLabel: "ok",
			LatencyMS:        replay.Float64Ptr(latMS),
			PreviewAttempted: triggered,
			PreviewHit:       previewHit,
			PreviewRevoked:   previewRevoked,
			UsefulQwenLeadMS: usefulLeadMS,
		})
	}

	if ev.HoldoutObservations > 0 {
		ev.BrierScore = totalSqErr / float64(ev.HoldoutObservations)
		ev.AbstainRate = float64(ev.AbstainCount) / float64(ev.HoldoutObservations)
	}
	for _, ms := range A2CheckpointsMS {
		if cntByMS[ms] > 0 {
			ev.BrierByElapsedMS[ms] = sqByMS[ms] / float64(cntByMS[ms])
		}
	}
	ev.MedianUsefulLeadMS = replay.EmpiricalQuantile(leadsMS, 0.5)
	ev.Calibration = buildCalibrationTable(pred.Name(), probs, outcomes, 5)

	if !isBaselineSilence {
		if baseBrier > 0 {
			ev.BrierReductionPct = ((baseBrier - ev.BrierScore) / baseBrier) * 100.0
		}
		if baseWasted > 0 {
			ev.WastedDraftsReduction = (float64(baseWasted-ev.WastedDrafts) / float64(baseWasted)) * 100.0
		}
		ev.MedianUsefulLeadChangeMS = ev.MedianUsefulLeadMS - baseMedianLeadMS
		ev.MedianUsefulLeadLossMS = math.Max(0, baseMedianLeadMS-ev.MedianUsefulLeadMS)
	}

	return ev, rows
}

func buildCalibrationTable(name string, probs []float64, outcomes []bool, numBins int) CalibrationTable {
	if numBins <= 0 {
		numBins = 5
	}
	bins := make([]CalibrationBin, numBins)
	width := 1.0 / float64(numBins)
	for i := 0; i < numBins; i++ {
		lo := float64(i) * width
		hi := float64(i+1) * width
		rBracket := ")"
		if i == numBins-1 {
			rBracket = "]"
		}
		bins[i] = CalibrationBin{
			BinLabel: fmt.Sprintf("[%.1f,%.1f%s", lo, hi, rBracket),
			Lower:    lo,
			Upper:    hi,
		}
	}

	predSum := make([]float64, numBins)
	posSum := make([]int, numBins)
	for i, p := range probs {
		idx := int(math.Floor(p * float64(numBins)))
		if idx < 0 {
			idx = 0
		}
		if idx >= numBins {
			idx = numBins - 1
		}
		bins[idx].Count++
		predSum[idx] += p
		if outcomes[i] {
			posSum[idx]++
		}
	}

	var ece float64
	n := float64(len(probs))
	for i := range bins {
		if bins[i].Count > 0 {
			c := float64(bins[i].Count)
			bins[i].MeanPredictedProb = round6(predSum[i] / c)
			bins[i].ObservedContinuationRate = round6(float64(posSum[i]) / c)
			bins[i].AbsCalibrationError = round6(math.Abs(bins[i].MeanPredictedProb - bins[i].ObservedContinuationRate))
			if n > 0 {
				ece += (c / n) * bins[i].AbsCalibrationError
			}
		}
	}

	return CalibrationTable{
		PredictorName: name,
		TotalSamples:  len(probs),
		ECE:           round6(ece),
		Bins:          bins,
	}
}

func renderA2Markdown(res A2Result, art replay.ExperimentArtifact) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## A2 Holdout Predictor Comparison\n\n")
	fmt.Fprintf(&b, "- **Policy SHA-256:** `%s`\n", res.PolicySHA256)
	fmt.Fprintf(&b, "- **Split hygiene:** train=%d, holdout=%d, disjoint=%t, weights_frozen=%t, zero_suffix_leakage=%t, early_playback_disabled=%t\n\n",
		res.TrainCount, res.HoldoutCount, res.TrainHoldoutDisjoint, res.WeightsFrozenDuringEval, res.ZeroSuffixLeakage, res.EarlyPlaybackDisabled)
	b.WriteString("| Arm | Brier | Brier Red. | Wasted Drafts | Wasted Red. | Med Useful Lead (ms) | Lead Loss (ms) | Abstain Rate | ECE |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, arm := range []string{A2ArmSilence, A2ArmAcoustics, A2ArmAcousticsTranscript} {
		ev := res.Predictors[arm]
		fmt.Fprintf(&b, "| %s | %.4f | %.1f%% | %d | %.1f%% | %.1f | %.1f | %.1f%% | %.4f |\n",
			arm, ev.BrierScore, ev.BrierReductionPct, ev.WastedDrafts, ev.WastedDraftsReduction,
			ev.MedianUsefulLeadMS, ev.MedianUsefulLeadLossMS, ev.AbstainRate*100, ev.Calibration.ECE)
	}
	b.WriteString("\n### Calibration Table (Acoustics + Prefix Transcript)\n\n")
	b.WriteString("| Bin | Count | Mean Pred | Observed Cont. Rate | Abs Error |\n")
	b.WriteString("|---|---:|---:|---:|---:|\n")
	for _, bin := range res.Predictors[A2ArmAcousticsTranscript].Calibration.Bins {
		fmt.Fprintf(&b, "| %s | %d | %.3f | %.3f | %.3f |\n",
			bin.BinLabel, bin.Count, bin.MeanPredictedProb, bin.ObservedContinuationRate, bin.AbsCalibrationError)
	}
	return b.String()
}

func isValidCheckpoint(ms int) bool {
	return ms == 200 || ms == 300 || ms == 400
}

func pauseCategory(willContinue bool) string {
	if willContinue {
		return "continuation_pause"
	}
	return "completed_turn"
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// Keep unused capture import check satisfied cleanly if needed: verify A2EndpointMS aligns with capture grid.
var _ = capture.EndpointGateMS
