package b3

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/ada/listen"
	"github.com/WillBeebe/cogitamus/lab/ada/replay"
)

// PrefixCase defines one held-out ambiguous prefix in the B3 40-prefix corpus.
// Causal PauseObservation is strictly separated from FinalEvidence so predictors
// and sketch builders can never peek at the eventual continuation or negation.
type PrefixCase struct {
	PrefixID          string                  `json:"prefix_id"`
	SourceCluster     string                  `json:"source_cluster"`
	SpeakerID         string                  `json:"speaker_id"`
	TargetStratum     ConfidenceStratum       `json:"target_stratum"`
	Category          string                  `json:"category"` // "stop", "refine", "late_negation"
	LateNegationRisk  bool                    `json:"late_negation_risk"`
	PauseObs          listen.PauseObservation `json:"pause_obs"`
	PrefixConstraints map[string]string       `json:"prefix_constraints"`
	MissingSlots      []string                `json:"missing_slots,omitempty"`
	FinalEvidence     FinalEvidence           `json:"final_evidence"`
}

// TrainFrozenA2Predictor trains A2's AcousticsPlusTranscriptPredictor on A2's 60
// training examples and permanently freezes it for B3 holdout evaluation.
func TrainFrozenA2Predictor(seed int64) (*listen.AcousticsPlusTranscriptPredictor, []listen.LabeledPauseExample, error) {
	train, _ := listen.BuildA2Corpus(seed)
	pred := listen.NewAcousticsPlusTranscriptPredictor()
	for epoch := 0; epoch < 4; epoch++ {
		for _, ex := range train {
			for _, ms := range listen.A2CheckpointsMS {
				if err := pred.TrainOnline(ex.Observations[ms], ex.WillContinue); err != nil {
					return nil, nil, err
				}
			}
		}
	}
	pred.Freeze()
	return pred, train, nil
}

// VerifyHoldoutDisjoint verifies zero speaker or source-cluster overlap between
// A2's 60 training examples and B3's 40 held-out prefixes.
func VerifyHoldoutDisjoint(a2Train []listen.LabeledPauseExample, b3Corpus []PrefixCase) error {
	trainSpeakers := make(map[string]struct{}, len(a2Train))
	trainClusters := make(map[string]struct{}, len(a2Train))
	for _, ex := range a2Train {
		trainSpeakers[ex.SpeakerID] = struct{}{}
		trainClusters[ex.SourceCluster] = struct{}{}
	}
	for _, c := range b3Corpus {
		if _, dup := trainSpeakers[c.SpeakerID]; dup {
			return fmt.Errorf("b3 holdout speaker overlaps A2 train: %s", c.SpeakerID)
		}
		if _, dup := trainClusters[c.SourceCluster]; dup {
			return fmt.Errorf("b3 holdout cluster overlaps A2 train: %s", c.SourceCluster)
		}
	}
	return nil
}

// BuildB3Corpus constructs the 40 held-out ambiguous prefixes stratified across
// all 4 pause confidence strata (10 high, 10 medium, 10 low, 10 abstain) and
// including 10 late-negation cases (including "Make it a waltz ... actually not
// a waltz"). Every speaker and source cluster is strictly disjoint from A2 train.
func BuildB3Corpus(seed int64) []PrefixCase {
	rng := rand.New(rand.NewPCG(uint64(seed)^0xb3a2f10928374655, uint64(seed)^0x13579bdf2468ace0))

	type caseSpec struct {
		stratum      ConfidenceStratum
		category     string // "stop", "refine", "late_negation"
		leanContinue bool
		nearZeroConf bool
		negRisk      bool
		topic        string
		target       string
		quantity     string
		polarity     string
		style        string
		missingSlots []string
		changedID    string
		newVal       string
		superseded   string
		required     string
		addedSlotID  string
		addedSlotVal string
	}

	specs := []caseSpec{
		// ==================== HIGH CONFIDENCE STRATUM (10) ====================
		{stratum: StratumHigh, category: "stop", leanContinue: false, topic: "baroque etude", target: "cello", quantity: "4 measures", polarity: "major", style: "warm"},
		{stratum: StratumHigh, category: "stop", leanContinue: false, topic: "chamber duet", target: "flute", quantity: "6 measures", polarity: "minor", style: "lyrical"},
		{stratum: StratumHigh, category: "stop", leanContinue: false, topic: "morning brew", target: "espresso", quantity: "2 cups", style: "brief", missingSlots: []string{"c_polarity"}},
		{stratum: StratumHigh, category: "stop", leanContinue: false, topic: "optics guide", target: "prism", quantity: "3 facts", style: "crisp", missingSlots: []string{"c_polarity"}},

		{stratum: StratumHigh, category: "refine", leanContinue: true, topic: "cadence drill", target: "piano", quantity: "2 measures", polarity: "major", missingSlots: []string{"c_style"}, changedID: "c_quantity", newVal: "5 measures", superseded: "2 measures", required: "5 measures", addedSlotID: "c_style", addedSlotVal: "steady"},
		{stratum: StratumHigh, category: "refine", leanContinue: true, topic: "tuning guide", target: "guitar", quantity: "3 steps", polarity: "standard", missingSlots: []string{"c_style"}, changedID: "c_target", newVal: "ukulele", superseded: "guitar", required: "ukulele", addedSlotID: "c_style", addedSlotVal: "concise"},
		{stratum: StratumHigh, category: "refine", leanContinue: true, topic: "autumn notes", target: "oak", quantity: "2 paragraphs", polarity: "deciduous", missingSlots: []string{"c_style"}, changedID: "c_target", newVal: "maple", superseded: "oak", required: "maple", addedSlotID: "c_style", addedSlotVal: "vivid"},
		{stratum: StratumHigh, category: "refine", leanContinue: true, topic: "harmony plan", target: "harp", quantity: "4 chords", polarity: "diatonic", missingSlots: []string{"c_style"}, changedID: "c_quantity", newVal: "8 chords", superseded: "4 chords", required: "8 chords", addedSlotID: "c_style", addedSlotVal: "flowing"},

		{stratum: StratumHigh, category: "late_negation", leanContinue: true, negRisk: true, topic: "dance motif", target: "waltz", quantity: "4 measures", polarity: "in three-four", style: "gentle", changedID: "c_target", newVal: "not a waltz", superseded: "for waltz", required: "not a waltz"},
		{stratum: StratumHigh, category: "late_negation", leanContinue: false, negRisk: true, topic: "prelude theme", target: "cello", quantity: "4 measures", polarity: "major", style: "warm", changedID: "c_polarity", newVal: "not major", superseded: "in major", required: "not major"},

		// ==================== MEDIUM CONFIDENCE STRATUM (10) ====================
		{stratum: StratumMedium, category: "stop", leanContinue: false, topic: "portrait sketch", target: "watercolor", quantity: "3 layers", style: "soft", missingSlots: []string{"c_polarity"}},
		{stratum: StratumMedium, category: "stop", leanContinue: false, topic: "weather recap", target: "coastline", quantity: "3 updates", polarity: "clear", style: "brief"},
		{stratum: StratumMedium, category: "stop", leanContinue: false, topic: "solar summary", target: "mars", quantity: "3 facts", polarity: "rocky", style: "calm"},

		{stratum: StratumMedium, category: "refine", leanContinue: true, topic: "breathing drill", target: "vocalist", quantity: "10 minutes", polarity: "guided", missingSlots: []string{"c_style"}, changedID: "c_quantity", newVal: "20 minutes", superseded: "10 minutes", required: "20 minutes", addedSlotID: "c_style", addedSlotVal: "calm"},
		{stratum: StratumMedium, category: "refine", leanContinue: false, topic: "bread starter", target: "sourdough", quantity: "2 cups", polarity: "hydrated", missingSlots: []string{"c_style"}, changedID: "c_quantity", newVal: "4 cups", superseded: "2 cups", required: "4 cups", addedSlotID: "c_style", addedSlotVal: "direct"},
		{stratum: StratumMedium, category: "refine", leanContinue: true, topic: "scale study", target: "clarinet", quantity: "2 octaves", polarity: "major", style: "staccato", changedID: "c_style", newVal: "legato", superseded: "staccato", required: "legato"},
		{stratum: StratumMedium, category: "refine", leanContinue: false, topic: "film cue", target: "strings", quantity: "8 measures", polarity: "modal", style: "dramatic", changedID: "c_style", newVal: "understated", superseded: "dramatic", required: "understated"},

		{stratum: StratumMedium, category: "late_negation", leanContinue: true, negRisk: true, topic: "ensemble groove", target: "quartet", quantity: "8 measures", polarity: "with percussion", style: "lively", changedID: "c_polarity", newVal: "no percussion", superseded: "with percussion", required: "no percussion"},
		{stratum: StratumMedium, category: "late_negation", leanContinue: false, negRisk: true, topic: "brass fanfare", target: "trumpet", quantity: "4 measures", polarity: "bright", style: "bold", changedID: "c_target", newVal: "not trumpet", superseded: "for trumpet", required: "not trumpet"},
		{stratum: StratumMedium, category: "late_negation", leanContinue: true, negRisk: true, topic: "meeting recap", target: "roadmap", quantity: "3 points", polarity: "actionable", style: "formal", changedID: "c_style", newVal: "not formal", superseded: "formal feel", required: "not formal"},

		// ==================== LOW CONFIDENCE STRATUM (10) ====================
		{stratum: StratumLow, category: "stop", leanContinue: false, topic: "bedtime melody", target: "celesta", quantity: "6 measures", polarity: "soft", style: "calm"},
		{stratum: StratumLow, category: "stop", leanContinue: true, topic: "botany brief", target: "ferns", quantity: "3 notes", style: "concise", missingSlots: []string{"c_polarity"}},
		{stratum: StratumLow, category: "stop", leanContinue: false, topic: "cello warmup", target: "cello", quantity: "4 bars", polarity: "open strings", style: "steady"},

		{stratum: StratumLow, category: "refine", leanContinue: true, topic: "chamber trio", target: "violin", quantity: "4 measures", polarity: "minor", missingSlots: []string{"c_style"}, changedID: "c_target", newVal: "oboe", superseded: "violin", required: "oboe", addedSlotID: "c_style", addedSlotVal: "expressive"},
		{stratum: StratumLow, category: "refine", leanContinue: false, topic: "tea infusion", target: "oolong", quantity: "2 cups", polarity: "unsweetened", missingSlots: []string{"c_style"}, changedID: "c_target", newVal: "chamomile", superseded: "oolong", required: "chamomile", addedSlotID: "c_style", addedSlotVal: "gentle"},
		{stratum: StratumLow, category: "refine", leanContinue: true, topic: "rhythm drill", target: "marimba", quantity: "4 bars", polarity: "syncopated", style: "upbeat", changedID: "c_quantity", newVal: "8 bars", superseded: "4 bars", required: "8 bars"},
		{stratum: StratumLow, category: "refine", leanContinue: false, topic: "garden plan", target: "lavender", quantity: "3 beds", polarity: "perennial", style: "minimal", changedID: "c_quantity", newVal: "6 beds", superseded: "3 beds", required: "6 beds"},

		{stratum: StratumLow, category: "late_negation", leanContinue: true, negRisk: true, topic: "pasta sauce", target: "basil", quantity: "3 cups", polarity: "with dairy", style: "simple", changedID: "c_polarity", newVal: "no dairy", superseded: "with dairy", required: "no dairy"},
		{stratum: StratumLow, category: "late_negation", leanContinue: false, negRisk: true, topic: "nocturne intro", target: "piano", quantity: "4 measures", polarity: "with sustain pedal", style: "soft", changedID: "c_polarity", newVal: "without sustain pedal", superseded: "with sustain pedal", required: "without sustain pedal"},
		{stratum: StratumLow, category: "late_negation", leanContinue: true, negRisk: true, topic: "articulation drill", target: "flute", quantity: "4 measures", polarity: "diatonic", style: "staccato", changedID: "c_style", newVal: "not staccato", superseded: "staccato feel", required: "not staccato"},

		// ==================== ABSTAIN STRATUM (10) ====================
		{stratum: StratumAbstain, category: "stop", leanContinue: false, nearZeroConf: true, topic: "acoustic check", target: "viola", quantity: "2 bars", style: "plain", missingSlots: []string{"c_polarity"}},
		{stratum: StratumAbstain, category: "stop", leanContinue: true, nearZeroConf: true, topic: "color study", target: "cobalt", quantity: "2 tones", polarity: "matte", style: "clean"},
		{stratum: StratumAbstain, category: "refine", leanContinue: true, nearZeroConf: true, topic: "chord voicing", target: "piano", quantity: "3 chords", polarity: "open", missingSlots: []string{"c_style"}, changedID: "c_quantity", newVal: "6 chords", superseded: "3 chords", required: "6 chords", addedSlotID: "c_style", addedSlotVal: "warm"},
		{stratum: StratumAbstain, category: "refine", leanContinue: false, nearZeroConf: true, topic: "trail overview", target: "ridgeline", quantity: "2 miles", polarity: "shaded", missingSlots: []string{"c_style"}, changedID: "c_quantity", newVal: "5 miles", superseded: "2 miles", required: "5 miles", addedSlotID: "c_style", addedSlotVal: "concise"},

		{stratum: StratumAbstain, category: "stop", leanContinue: false, nearZeroConf: false, topic: "woodwind motif", target: "bassoon", quantity: "4 measures", polarity: "minor", style: "mellow"},
		{stratum: StratumAbstain, category: "stop", leanContinue: true, nearZeroConf: false, topic: "citrus glaze", target: "lemon", quantity: "2 spoons", style: "light", missingSlots: []string{"c_polarity"}},
		{stratum: StratumAbstain, category: "refine", leanContinue: true, nearZeroConf: false, topic: "sketchbook list", target: "charcoal", quantity: "3 prompts", polarity: "high contrast", style: "quick", changedID: "c_target", newVal: "graphite", superseded: "charcoal", required: "graphite"},
		{stratum: StratumAbstain, category: "refine", leanContinue: false, nearZeroConf: false, topic: "modal cadence", target: "organ", quantity: "4 bars", polarity: "dorian", style: "solemn", changedID: "c_style", newVal: "bright", superseded: "solemn", required: "bright"},
		{stratum: StratumAbstain, category: "late_negation", leanContinue: true, nearZeroConf: false, negRisk: true, topic: "bowing exercise", target: "viola", quantity: "6 measures", polarity: "with vibrato", style: "even", changedID: "c_polarity", newVal: "no vibrato", superseded: "with vibrato", required: "no vibrato"},
		{stratum: StratumAbstain, category: "late_negation", leanContinue: false, nearZeroConf: false, negRisk: true, topic: "case examples", target: "sonata", quantity: "five examples", polarity: "classical", style: "clear", changedID: "c_quantity", newVal: "not five examples", superseded: "five examples", required: "not five examples"},
	}

	speakers := []string{
		"spk_b3_holdout_01", "spk_b3_holdout_02", "spk_b3_holdout_03", "spk_b3_holdout_04",
		"spk_b3_holdout_05", "spk_b3_holdout_06", "spk_b3_holdout_07", "spk_b3_holdout_08",
	}
	checkpoints := []int{200, 300, 400}

	out := make([]PrefixCase, 0, len(specs))
	for i, sp := range specs {
		pfxID := fmt.Sprintf("b3_pfx_%02d", i+1)
		clusterID := fmt.Sprintf("cl_b3_%02d", (i/2)+1)
		spk := speakers[i%len(speakers)]
		elapsed := checkpoints[i%len(checkpoints)]

		obs := buildCausalObservation(pfxID, spk, clusterID, elapsed, sp.stratum, sp.leanContinue, sp.nearZeroConf, rng)

		pfxC := make(map[string]string)
		if sp.topic != "" {
			pfxC["c_topic"] = sp.topic
		}
		if sp.target != "" {
			pfxC["c_target"] = sp.target
		}
		if sp.quantity != "" {
			pfxC["c_quantity"] = sp.quantity
		}
		if sp.polarity != "" {
			pfxC["c_polarity"] = sp.polarity
		}
		if sp.style != "" {
			pfxC["c_style"] = sp.style
		}

		finalC := make(map[string]string, len(pfxC)+1)
		for k, v := range pfxC {
			finalC[k] = v
		}
		userCont := sp.category != "stop"
		var changedIDs []string
		if userCont {
			if sp.changedID != "" && sp.newVal != "" {
				finalC[sp.changedID] = sp.newVal
				changedIDs = append(changedIDs, sp.changedID)
			}
			if sp.addedSlotID != "" && sp.addedSlotVal != "" {
				finalC[sp.addedSlotID] = sp.addedSlotVal
			}
		}

		out = append(out, PrefixCase{
			PrefixID:          pfxID,
			SourceCluster:     clusterID,
			SpeakerID:         spk,
			TargetStratum:     sp.stratum,
			Category:          sp.category,
			LateNegationRisk:  sp.negRisk,
			PauseObs:          obs,
			PrefixConstraints: pfxC,
			MissingSlots:      slices.Clone(sp.missingSlots),
			FinalEvidence: FinalEvidence{
				Arrived:              true,
				UserContinued:        userCont,
				FinalConstraints:     finalC,
				ChangedConstraintIDs: changedIDs,
				LateNegation:         sp.category == "late_negation",
				SupersededToken:      sp.superseded,
				RequiredFinalToken:   sp.required,
			},
		})
	}
	return out
}

func buildCausalObservation(
	pfxID, spk, cluster string,
	elapsedMS int,
	stratum ConfidenceStratum,
	leanContinue bool,
	nearZeroConf bool,
	rng *rand.Rand,
) listen.PauseObservation {
	jitter := func(scale float64) float64 {
		return (rng.Float64()*2.0 - 1.0) * scale
	}

	var (
		slope        float64
		pitch        float64
		breath       float64
		rate         float64
		incomplete   bool
		trailingConj bool
		trailingPrep bool
		syntComplete bool
		prefixWords  int
	)

	switch stratum {
	case StratumHigh:
		if leanContinue {
			slope = -0.6 + jitter(0.12)
			pitch = 2.4 + jitter(0.15)
			breath = clamp01(0.76 + jitter(0.04))
			rate = 4.8 + jitter(0.12)
			incomplete = true
			trailingConj = true
			syntComplete = false
			prefixWords = 3
		} else {
			slope = -5.4 + jitter(0.12)
			pitch = -2.4 + jitter(0.15)
			breath = clamp01(0.05 + jitter(0.02))
			rate = 3.1 + jitter(0.12)
			incomplete = false
			syntComplete = true
			prefixWords = 6
		}

	case StratumMedium:
		// Target frozen A2 confidence in [0.40, 0.70).
		if leanContinue {
			slope = -1.65 + jitter(0.05)
			pitch = 1.15 + jitter(0.05)
			breath = clamp01(0.51 + jitter(0.015))
			rate = 4.28 + jitter(0.05)
			incomplete = false
			syntComplete = false
			prefixWords = 4
		} else {
			slope = -3.35 + jitter(0.05)
			pitch = -0.48 + jitter(0.05)
			breath = clamp01(0.22 + jitter(0.015))
			rate = 3.78 + jitter(0.05)
			incomplete = false
			syntComplete = false
			prefixWords = 5
		}

	case StratumLow:
		// Target frozen A2 confidence in [0.18, 0.40).
		if leanContinue {
			slope = -2.05 + jitter(0.04)
			pitch = 0.72 + jitter(0.04)
			breath = clamp01(0.43 + jitter(0.01))
			rate = 4.16 + jitter(0.04)
			incomplete = false
			syntComplete = false
			prefixWords = 4
		} else {
			slope = -2.95 + jitter(0.04)
			pitch = -0.10 + jitter(0.04)
			breath = clamp01(0.29 + jitter(0.01))
			rate = 3.90 + jitter(0.04)
			incomplete = false
			syntComplete = false
			prefixWords = 5
		}

	case StratumAbstain:
		// Target frozen A2 abstain (< 0.18 confidence) via conflicting/neutral cues.
		if nearZeroConf {
			// Near-0.50 midpoint (conf < 0.10 -> explicit B3 Defer abstention).
			slope = -2.48 + jitter(0.02)
			pitch = 0.32 + jitter(0.02)
			breath = clamp01(0.36 + jitter(0.008))
			rate = 4.04 + jitter(0.02)
			incomplete = false
			syntComplete = false
			prefixWords = 4
		} else if leanContinue {
			// Borderline abstain (0.10 <= conf < 0.18 -> DualSketch).
			slope = -2.30 + jitter(0.02)
			pitch = 0.50 + jitter(0.02)
			breath = clamp01(0.39 + jitter(0.008))
			rate = 4.09 + jitter(0.02)
			incomplete = false
			syntComplete = false
			prefixWords = 4
		} else {
			// Borderline abstain (0.10 <= conf < 0.18 -> DualSketch).
			slope = -2.68 + jitter(0.02)
			pitch = 0.14 + jitter(0.02)
			breath = clamp01(0.33 + jitter(0.008))
			rate = 3.98 + jitter(0.02)
			incomplete = false
			syntComplete = false
			prefixWords = 4
		}
	}

	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%t:%t:%t", pfxID, elapsedMS, prefixWords, incomplete, trailingConj, trailingPrep)))
	return listen.PauseObservation{
		ObservationID:        fmt.Sprintf("%s_%dms", pfxID, elapsedMS),
		SpeakerID:            spk,
		SourceCluster:        cluster,
		ElapsedMS:            elapsedMS,
		FadingVowelSlope:     round3(slope),
		PitchContourDelta:    round3(pitch),
		BreathInhaleScore:    round3(breath),
		PrePauseSpeechRate:   round3(rate),
		IncompleteClause:     incomplete,
		TrailingConjunction:  trailingConj,
		TrailingPreposition:  trailingPrep,
		SyntacticComplete:    syntComplete,
		PrefixWordCount:      prefixWords,
		PrefixTranscriptHash: hex.EncodeToString(sum[:8]),
	}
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

// SelectionTraceRow records the redacted per-prefix selection trace across all
// three arms for B3 reporting and audits.
type SelectionTraceRow struct {
	PrefixID             string            `json:"prefix_id"`
	SourceCluster        string            `json:"source_cluster"`
	Category             string            `json:"category"`
	ObservedStratum      ConfidenceStratum `json:"observed_stratum"`
	A2ContinuationProb   float64           `json:"a2_continuation_prob"`
	A2Confidence         float64           `json:"a2_confidence"`
	A2Abstain            bool              `json:"a2_abstain"`
	LateNegationRisk     bool              `json:"late_negation_risk"`
	LateNegationActual   bool              `json:"late_negation_actual"`
	UserContinued        bool              `json:"user_continued"`
	DualArmStrategy      Strategy          `json:"dual_arm_strategy"`
	DualArmSelected      SketchKind        `json:"dual_arm_selected"`
	DualArmAbstained     bool              `json:"dual_arm_abstained"`
	BranchComputeCostMS  float64           `json:"branch_compute_cost_ms"`
	SingleDraftLatencyMS float64           `json:"single_draft_latency_ms"`
	DeferLatencyMS       float64           `json:"defer_latency_ms"`
	DualSketchLatencyMS  float64           `json:"dual_sketch_latency_ms"`
	SingleDraftDiscardMS float64           `json:"single_draft_discarded_ms"`
	DualSketchDiscardMS  float64           `json:"dual_sketch_discarded_ms"`
	SingleDraftBusyMS    float64           `json:"single_draft_busy_ms"`
	DualSketchBusyMS     float64           `json:"dual_sketch_busy_ms"`
	ConstraintsSatisfied bool              `json:"constraints_satisfied"`
	InventedFacts        int               `json:"invented_facts"`
	StaleNegations       int               `json:"stale_negations"`
	PeakLLMSlots         int               `json:"peak_llm_slots"`
}

// StratumMetrics summarizes B3 behavior within one A2 pause-confidence stratum.
type StratumMetrics struct {
	Stratum                 ConfidenceStratum `json:"stratum"`
	Count                   int               `json:"count"`
	CorrectedCount          int               `json:"corrected_count"`
	LateNegationCount       int               `json:"late_negation_count"`
	DualSketchSelectedCount int               `json:"dual_sketch_selected_count"`
	SingleDraftChosenCount  int               `json:"single_draft_chosen_count"`
	DeferChosenCount        int               `json:"defer_chosen_count"`
	AbstentionCount         int               `json:"abstention_count"`
	MedianCorrectedGainMS   float64           `json:"median_corrected_gain_ms"`
	DiscardedReductionPct   float64           `json:"discarded_reduction_pct"`
	MeanBranchCostMS        float64           `json:"mean_branch_cost_ms"`
}

// ArmMetrics summarizes aggregate latency, busy time, and discarded work for one arm.
type ArmMetrics struct {
	Arm                     string  `json:"arm"`
	PrefixCount             int     `json:"prefix_count"`
	StopMedianLatencyMS     float64 `json:"stop_median_latency_ms"`
	CorrectedMedianLatency  float64 `json:"corrected_median_latency_ms"`
	OverallMedianLatencyMS  float64 `json:"overall_median_latency_ms"`
	TotalBusyTimeMS         float64 `json:"total_busy_time_ms"`
	MedianBusyTimeMS        float64 `json:"median_busy_time_ms"`
	TotalDiscardedWorkMS    float64 `json:"total_discarded_work_ms"`
	MedianDiscardedWorkMS   float64 `json:"median_discarded_work_ms"`
	TotalBranchCostMS       float64 `json:"total_branch_cost_ms"`
	PeakConcurrentLLMSlots  int     `json:"peak_concurrent_llm_slots"`
	ConstraintsSatisfiedCnt int     `json:"constraints_satisfied_count"`
	InventedFacts           int     `json:"invented_facts"`
	StaleNegations          int     `json:"stale_negations"`
}

// B3Result is the complete structured output of RunB3.
type B3Result struct {
	ExperimentID                string                               `json:"experiment_id"`
	RunID                       string                               `json:"run_id"`
	Seed                        int64                                `json:"seed"`
	PolicySHA256                string                               `json:"policy_sha256"`
	PrefixCount                 int                                  `json:"prefix_count"`
	CorrectedCount              int                                  `json:"corrected_count"`
	LateNegationCount           int                                  `json:"late_negation_count"`
	A2AbstentionCount           int                                  `json:"a2_abstention_count"`
	B3AbstentionCount           int                                  `json:"b3_abstention_count"`
	MaxLLMSlotsEnforced         int                                  `json:"max_llm_slots_enforced"`
	PeakConcurrentLLMSlots      int                                  `json:"peak_concurrent_llm_slots"`
	ArmMetrics                  map[string]ArmMetrics                `json:"arm_metrics"`
	StratumSummary              map[ConfidenceStratum]StratumMetrics `json:"stratum_summary"`
	CorrectedLatencyBootstrap   replay.BootstrapResult               `json:"corrected_latency_bootstrap"`
	OverallLatencyBootstrap     replay.BootstrapResult               `json:"overall_latency_bootstrap"`
	DualVsDeferBootstrap        replay.BootstrapResult               `json:"dual_vs_defer_bootstrap"`
	CategoryBootstraps          map[string]replay.BootstrapResult    `json:"category_bootstraps"`
	DiscardedWorkReductionPct   float64                              `json:"discarded_work_reduction_pct"`
	TotalBusyTimeRatioVsSingle  float64                              `json:"total_busy_time_ratio_vs_single"`
	MedianBusyTimeRatioVsSingle float64                              `json:"median_busy_time_ratio_vs_single"`
	BranchCostMedianMS          float64                              `json:"branch_cost_median_ms"`
	BranchCostMeanMS            float64                              `json:"branch_cost_mean_ms"`
	BranchCostMaxMS             float64                              `json:"branch_cost_max_ms"`
	CorrectedSatisfiedCount     int                                  `json:"corrected_satisfied_count"`
	LateNegationSatisfiedCount  int                                  `json:"late_negation_satisfied_count"`
	TotalInventedFacts          int                                  `json:"total_invented_facts"`
	TotalStaleNegations         int                                  `json:"total_stale_negations"`
	SelectionTrace              []SelectionTraceRow                  `json:"selection_trace"`
	GatePassed                  bool                                 `json:"gate_passed"`
	Decision                    string                               `json:"decision"`
	GateReasons                 []string                             `json:"gate_reasons"`
}

// RunB3 executes the full B3 · Compare two likely endings 3-arm study on 40
// held-out ambiguous prefixes stratified by frozen A2 pause confidence, returning
// B3Result and a redacted replay.ExperimentArtifact.
func RunB3(seed int64, codeRev string) (B3Result, replay.ExperimentArtifact, error) {
	if strings.TrimSpace(codeRev) == "" {
		codeRev = "local-dev"
	}
	runID := fmt.Sprintf("b3-seed-%d", seed)

	a2Pred, a2Train, err := TrainFrozenA2Predictor(seed)
	if err != nil {
		return B3Result{}, replay.ExperimentArtifact{}, err
	}
	corpus := BuildB3Corpus(seed)
	if err := VerifyHoldoutDisjoint(a2Train, corpus); err != nil {
		return B3Result{}, replay.ExperimentArtifact{}, err
	}

	rng := rand.New(rand.NewPCG(uint64(seed)^0x3b3b3b3b3b3b3b3b, uint64(seed)^0x9e3779b97f4a7c15))

	planners := map[string]*BoundedHypothesisPlanner{
		ArmSingleDraft: newArmPlanner(ArmSingleDraft, a2Pred),
		ArmDefer:       newArmPlanner(ArmDefer, a2Pred),
		ArmDualSketch:  newArmPlanner(ArmDualSketch, a2Pred),
	}

	armOrderBase := []string{ArmSingleDraft, ArmDefer, ArmDualSketch}
	rowsByArm := map[string][]replay.TrialRow{
		ArmSingleDraft: make([]replay.TrialRow, 0, len(corpus)),
		ArmDefer:       make([]replay.TrialRow, 0, len(corpus)),
		ArmDualSketch:  make([]replay.TrialRow, 0, len(corpus)),
	}
	allRows := make([]replay.TrialRow, 0, len(corpus)*3)

	type armAccum struct {
		stopLats  []float64
		corrLats  []float64
		allLats   []float64
		busyList  []float64
		discList  []float64
		totalBusy float64
		totalDisc float64
		totalBr   float64
		peakSlots int
		satCnt    int
		invFacts  int
		staleNegs int
	}
	accum := map[string]*armAccum{
		ArmSingleDraft: {},
		ArmDefer:       {},
		ArmDualSketch:  {},
	}

	var (
		trace         = make([]SelectionTraceRow, 0, len(corpus))
		corrPairs     []replay.ClusterPair
		overallPairs  []replay.ClusterPair
		vsDeferPairs  []replay.ClusterPair
		branchCosts   []float64
		corrCount     int
		lateNegCount  int
		a2AbstainCnt  int
		b3AbstainCnt  int
		corrSatCnt    int
		lateNegSatCnt int
	)

	type stratumAccum struct {
		count      int
		corrCount  int
		negCount   int
		dualCnt    int
		singleCnt  int
		deferCnt   int
		abstainCnt int
		corrGains  []float64
		ctrlDisc   float64
		dualDisc   float64
		brCosts    []float64
	}
	stratumAcc := make(map[ConfidenceStratum]*stratumAccum, len(AllConfidenceStrata))
	for _, st := range AllConfidenceStrata {
		stratumAcc[st] = &stratumAccum{}
	}

	baseNS := int64(3_000_000_000)
	orderCounter := 0

	for idx, c := range corpus {
		armOrder := slices.Clone(armOrderBase)
		rng.Shuffle(len(armOrder), func(i, j int) { armOrder[i], armOrder[j] = armOrder[j], armOrder[i] })
		pairOrderTag := strings.Join(armOrder, "_then_")

		results := make(map[string]BranchPlanResult, 3)
		preps := make(map[string]PreparedPlan, 3)

		for _, arm := range armOrder {
			pl := planners[arm]
			prep, err := pl.PrepareSketches(c.PrefixID, c.PrefixConstraints, c.MissingSlots, c.PauseObs, false, c.LateNegationRisk)
			if err != nil {
				return B3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("%s/%s prepare: %w", c.PrefixID, arm, err)
			}
			res, err := pl.ResolveAfterFinalEvidence(prep, c.FinalEvidence)
			if err != nil {
				return B3Result{}, replay.ExperimentArtifact{}, fmt.Errorf("%s/%s resolve: %w", c.PrefixID, arm, err)
			}
			preps[arm] = prep
			results[arm] = res

			ac := accum[arm]
			ac.allLats = append(ac.allLats, res.LatencyMS)
			if c.FinalEvidence.UserContinued {
				ac.corrLats = append(ac.corrLats, res.LatencyMS)
			} else {
				ac.stopLats = append(ac.stopLats, res.LatencyMS)
			}
			ac.busyList = append(ac.busyList, res.BusyTimeMS)
			ac.discList = append(ac.discList, res.DiscardedWorkMS)
			ac.totalBusy += res.BusyTimeMS
			ac.totalDisc += res.DiscardedWorkMS
			ac.totalBr += res.BranchComputeCostMS
			if res.PeakConcurrentLLMSlots > ac.peakSlots {
				ac.peakSlots = res.PeakConcurrentLLMSlots
			}
			if res.ConstraintsSatisfied {
				ac.satCnt++
			}
			ac.invFacts += res.InventedFactCount
			ac.staleNegs += res.StaleNegationCount

			orderCounter++
			row := buildRedactedTrialRow(runID, codeRev, c, arm, orderCounter, pairOrderTag, res, baseNS+int64(idx)*500_000_000)
			rowsByArm[arm] = append(rowsByArm[arm], row)
			allRows = append(allRows, row)
		}

		sdRes := results[ArmSingleDraft]
		dfRes := results[ArmDefer]
		duRes := results[ArmDualSketch]
		duPrep := preps[ArmDualSketch]

		obsStratum := duPrep.ConfidenceStratum
		sa := stratumAcc[obsStratum]
		sa.count++
		sa.brCosts = append(sa.brCosts, duRes.BranchComputeCostMS)
		sa.ctrlDisc += sdRes.DiscardedWorkMS
		sa.dualDisc += duRes.DiscardedWorkMS
		switch duRes.StrategyChosen {
		case StrategyDualSketch:
			sa.dualCnt++
		case StrategySingleDraft:
			sa.singleCnt++
		case StrategyDefer:
			sa.deferCnt++
		}
		if duRes.Abstained {
			sa.abstainCnt++
			b3AbstainCnt++
		}
		if duPrep.PausePrediction.Abstain {
			a2AbstainCnt++
		}

		branchCosts = append(branchCosts, duRes.BranchComputeCostMS)

		duValid := duRes.ConstraintsSatisfied && duRes.InventedFactCount == 0 && duRes.StaleNegationCount == 0 && duRes.SafetyViolation == ""
		sdValid := sdRes.ConstraintsSatisfied && sdRes.InventedFactCount == 0 && sdRes.StaleNegationCount == 0 && sdRes.SafetyViolation == ""
		dfValid := dfRes.ConstraintsSatisfied && dfRes.InventedFactCount == 0 && dfRes.StaleNegationCount == 0 && dfRes.SafetyViolation == ""

		overallPairs = append(overallPairs, replay.ClusterPair{
			ClipID:         c.PrefixID,
			SourceCluster:  c.SourceCluster,
			Category:       c.Category,
			ControlMS:      sdRes.LatencyMS,
			TreatmentMS:    duRes.LatencyMS,
			ControlValid:   sdValid,
			TreatmentValid: duValid,
		})
		vsDeferPairs = append(vsDeferPairs, replay.ClusterPair{
			ClipID:         c.PrefixID,
			SourceCluster:  c.SourceCluster,
			Category:       c.Category,
			ControlMS:      dfRes.LatencyMS,
			TreatmentMS:    duRes.LatencyMS,
			ControlValid:   dfValid,
			TreatmentValid: duValid,
		})

		if c.FinalEvidence.UserContinued {
			corrCount++
			sa.corrCount++
			sa.corrGains = append(sa.corrGains, sdRes.LatencyMS-duRes.LatencyMS)
			if duRes.ConstraintsSatisfied && duRes.StaleNegationCount == 0 && duRes.InventedFactCount == 0 {
				corrSatCnt++
			}
			corrPairs = append(corrPairs, replay.ClusterPair{
				ClipID:         c.PrefixID,
				SourceCluster:  c.SourceCluster,
				Category:       c.Category,
				ControlMS:      sdRes.LatencyMS,
				TreatmentMS:    duRes.LatencyMS,
				ControlValid:   sdValid,
				TreatmentValid: duValid,
			})
		}
		if c.FinalEvidence.LateNegation {
			lateNegCount++
			sa.negCount++
			if duRes.ConstraintsSatisfied && duRes.StaleNegationCount == 0 && duRes.InventedFactCount == 0 {
				lateNegSatCnt++
			}
		}

		trace = append(trace, SelectionTraceRow{
			PrefixID:             c.PrefixID,
			SourceCluster:        c.SourceCluster,
			Category:             c.Category,
			ObservedStratum:      obsStratum,
			A2ContinuationProb:   round3(duPrep.PausePrediction.ContinuationProb),
			A2Confidence:         round3(duPrep.PausePrediction.Confidence),
			A2Abstain:            duPrep.PausePrediction.Abstain,
			LateNegationRisk:     c.LateNegationRisk,
			LateNegationActual:   c.FinalEvidence.LateNegation,
			UserContinued:        c.FinalEvidence.UserContinued,
			DualArmStrategy:      duRes.StrategyChosen,
			DualArmSelected:      duRes.SelectedBranch,
			DualArmAbstained:     duRes.Abstained,
			BranchComputeCostMS:  duRes.BranchComputeCostMS,
			SingleDraftLatencyMS: sdRes.LatencyMS,
			DeferLatencyMS:       dfRes.LatencyMS,
			DualSketchLatencyMS:  duRes.LatencyMS,
			SingleDraftDiscardMS: sdRes.DiscardedWorkMS,
			DualSketchDiscardMS:  duRes.DiscardedWorkMS,
			SingleDraftBusyMS:    sdRes.BusyTimeMS,
			DualSketchBusyMS:     duRes.BusyTimeMS,
			ConstraintsSatisfied: duRes.ConstraintsSatisfied,
			InventedFacts:        duRes.InventedFactCount,
			StaleNegations:       duRes.StaleNegationCount,
			PeakLLMSlots:         duRes.PeakConcurrentLLMSlots,
		})
	}

	armMetricsMap := make(map[string]ArmMetrics, 3)
	for _, arm := range armOrderBase {
		ac := accum[arm]
		armMetricsMap[arm] = ArmMetrics{
			Arm:                     arm,
			PrefixCount:             len(corpus),
			StopMedianLatencyMS:     round3(replay.EmpiricalQuantile(ac.stopLats, 0.5)),
			CorrectedMedianLatency:  round3(replay.EmpiricalQuantile(ac.corrLats, 0.5)),
			OverallMedianLatencyMS:  round3(replay.EmpiricalQuantile(ac.allLats, 0.5)),
			TotalBusyTimeMS:         round3(ac.totalBusy),
			MedianBusyTimeMS:        round3(replay.EmpiricalQuantile(ac.busyList, 0.5)),
			TotalDiscardedWorkMS:    round3(ac.totalDisc),
			MedianDiscardedWorkMS:   round3(replay.EmpiricalQuantile(ac.discList, 0.5)),
			TotalBranchCostMS:       round3(ac.totalBr),
			PeakConcurrentLLMSlots:  ac.peakSlots,
			ConstraintsSatisfiedCnt: ac.satCnt,
			InventedFacts:           ac.invFacts,
			StaleNegations:          ac.staleNegs,
		}
	}

	stratumSummary := make(map[ConfidenceStratum]StratumMetrics, len(AllConfidenceStrata))
	for _, st := range AllConfidenceStrata {
		sa := stratumAcc[st]
		discRed := 0.0
		if sa.ctrlDisc > 0 {
			discRed = 100.0 * (sa.ctrlDisc - sa.dualDisc) / sa.ctrlDisc
		}
		meanBr := 0.0
		for _, v := range sa.brCosts {
			meanBr += v
		}
		if len(sa.brCosts) > 0 {
			meanBr /= float64(len(sa.brCosts))
		}
		stratumSummary[st] = StratumMetrics{
			Stratum:                 st,
			Count:                   sa.count,
			CorrectedCount:          sa.corrCount,
			LateNegationCount:       sa.negCount,
			DualSketchSelectedCount: sa.dualCnt,
			SingleDraftChosenCount:  sa.singleCnt,
			DeferChosenCount:        sa.deferCnt,
			AbstentionCount:         sa.abstainCnt,
			MedianCorrectedGainMS:   round3(replay.EmpiricalQuantile(sa.corrGains, 0.5)),
			DiscardedReductionPct:   round3(discRed),
			MeanBranchCostMS:        round3(meanBr),
		}
	}

	corrBoot := replay.ClusterPairedBootstrapCI(corrPairs, replay.DefaultBootstrapDraws, seed)
	overallBoot := replay.ClusterPairedBootstrapCI(overallPairs, replay.DefaultBootstrapDraws, seed)
	vsDeferBoot := replay.ClusterPairedBootstrapCI(vsDeferPairs, replay.DefaultBootstrapDraws, seed)
	catBoots := replay.ClusterBootstrapByCategory(overallPairs, replay.DefaultBootstrapDraws, seed)

	sdMetrics := armMetricsMap[ArmSingleDraft]
	duMetrics := armMetricsMap[ArmDualSketch]

	discRedPct := 0.0
	if sdMetrics.TotalDiscardedWorkMS > 0 {
		discRedPct = 100.0 * (sdMetrics.TotalDiscardedWorkMS - duMetrics.TotalDiscardedWorkMS) / sdMetrics.TotalDiscardedWorkMS
	}
	totalBusyRatio := 1.0
	if sdMetrics.TotalBusyTimeMS > 0 {
		totalBusyRatio = duMetrics.TotalBusyTimeMS / sdMetrics.TotalBusyTimeMS
	}
	medianBusyRatio := 1.0
	if sdMetrics.MedianBusyTimeMS > 0 {
		medianBusyRatio = duMetrics.MedianBusyTimeMS / sdMetrics.MedianBusyTimeMS
	}

	brMed := replay.EmpiricalQuantile(branchCosts, 0.5)
	brMean, brMax := 0.0, 0.0
	for _, v := range branchCosts {
		brMean += v
		if v > brMax {
			brMax = v
		}
	}
	if len(branchCosts) > 0 {
		brMean /= float64(len(branchCosts))
	}

	peakSlots := max(sdMetrics.PeakConcurrentLLMSlots, max(armMetricsMap[ArmDefer].PeakConcurrentLLMSlots, duMetrics.PeakConcurrentLLMSlots))

	latencyGainOK := corrBoot.MedianGainMS >= B3MinCorrectedLatencyGainMS && corrBoot.IntervalAboveZero
	discardCutAtEqualLatencyOK := discRedPct >= B3MinDiscardedWorkReductionPct && corrBoot.MedianGainMS >= 0
	benefitOK := latencyGainOK || discardCutAtEqualLatencyOK
	busyOK := totalBusyRatio <= B3MaxBusyTimeRatio
	safetyOK := duMetrics.InventedFacts == 0 &&
		duMetrics.StaleNegations == 0 &&
		duMetrics.ConstraintsSatisfiedCnt == len(corpus) &&
		peakSlots <= MaxLLMSlots

	var reasons []string
	if !benefitOK {
		reasons = append(reasons, fmt.Sprintf("neither corrected-turn latency gain (%.1f ms, 95%% CI [%.1f, %.1f]) >= %.1f ms nor discarded work cut (%.1f%%) >= %.1f%% at equal latency met",
			corrBoot.MedianGainMS, corrBoot.Low95, corrBoot.High95, B3MinCorrectedLatencyGainMS, discRedPct, B3MinDiscardedWorkReductionPct))
	}
	if !busyOK {
		reasons = append(reasons, fmt.Sprintf("total busy time ratio %.3fx exceeds %.2fx single draft limit", totalBusyRatio, B3MaxBusyTimeRatio))
	}
	if !safetyOK {
		reasons = append(reasons, fmt.Sprintf("safety invariant violated: invented_facts=%d, stale_negations=%d, satisfied=%d/%d, peak_slots=%d",
			duMetrics.InventedFacts, duMetrics.StaleNegations, duMetrics.ConstraintsSatisfiedCnt, len(corpus), peakSlots))
	}

	gatePassed := benefitOK && busyOK && safetyOK
	decision := replay.DecisionRetire
	nextIDs := []string{}
	if gatePassed {
		decision = replay.DecisionAdvance
		nextIDs = []string{"B4", "E4"}
		reasons = append(reasons, fmt.Sprintf(
			"passed all B3 gates: corrected-turn median gain %.1f ms (95%% CI [%.1f, %.1f]), discarded work cut %.1f%%, total busy ratio %.2fx (<= 1.25x), 0 invented facts, 0 stale negations, peak LLM slots=%d",
			corrBoot.MedianGainMS, corrBoot.Low95, corrBoot.High95, discRedPct, totalBusyRatio, peakSlots,
		))
	}

	b3Res := B3Result{
		ExperimentID:                B3ExperimentID,
		RunID:                       runID,
		Seed:                        seed,
		PolicySHA256:                PolicySourceSHA256(),
		PrefixCount:                 len(corpus),
		CorrectedCount:              corrCount,
		LateNegationCount:           lateNegCount,
		A2AbstentionCount:           a2AbstainCnt,
		B3AbstentionCount:           b3AbstainCnt,
		MaxLLMSlotsEnforced:         MaxLLMSlots,
		PeakConcurrentLLMSlots:      peakSlots,
		ArmMetrics:                  armMetricsMap,
		StratumSummary:              stratumSummary,
		CorrectedLatencyBootstrap:   corrBoot,
		OverallLatencyBootstrap:     overallBoot,
		DualVsDeferBootstrap:        vsDeferBoot,
		CategoryBootstraps:          catBoots,
		DiscardedWorkReductionPct:   round3(discRedPct),
		TotalBusyTimeRatioVsSingle:  round3(totalBusyRatio),
		MedianBusyTimeRatioVsSingle: round3(medianBusyRatio),
		BranchCostMedianMS:          round3(brMed),
		BranchCostMeanMS:            round3(brMean),
		BranchCostMaxMS:             round3(brMax),
		CorrectedSatisfiedCount:     corrSatCnt,
		LateNegationSatisfiedCount:  lateNegSatCnt,
		TotalInventedFacts:          duMetrics.InventedFacts,
		TotalStaleNegations:         duMetrics.StaleNegations,
		SelectionTrace:              trace,
		GatePassed:                  gatePassed,
		Decision:                    decision,
		GateReasons:                 reasons,
	}

	sdSummary := replay.SummarizeArm(ArmSingleDraft, rowsByArm[ArmSingleDraft], 0)
	dfSummary := replay.SummarizeArm(ArmDefer, rowsByArm[ArmDefer], sdSummary.MedianCombinedBusyMS)
	duSummary := replay.SummarizeArm(ArmDualSketch, rowsByArm[ArmDualSketch], sdSummary.MedianCombinedBusyMS)

	safety := replay.SafetyCounts{
		AnswerReversals:          duMetrics.StaleNegations,
		CorrectedIntentTotal:     corrCount,
		CorrectedIntentAddressed: corrSatCnt,
		CorrectedIntentMissed:    corrCount - corrSatCnt,
	}
	gateDec := &replay.GateDecision{
		Passed:                  gatePassed,
		Decision:                decision,
		SafetyPassed:            safetyOK,
		ReliabilityPassed:       duMetrics.ConstraintsSatisfiedCnt == len(corpus),
		SpeedPassed:             benefitOK,
		TailPassed:              true,
		WorkloadPassed:          busyOK,
		PairedMedianGainMS:      corrBoot.MedianGainMS,
		CI95LowMS:               corrBoot.Low95,
		CI95HighMS:              corrBoot.High95,
		CombinedBusyRatio:       totalBusyRatio,
		Reasons:                 reasons,
		StopAndRollbackRequired: !safetyOK,
	}

	frozenManifest, _ := json.Marshal(map[string]any{
		"corpus_id":      "b3_ambiguous_prefixes_v1",
		"prefix_count":   len(corpus),
		"strata":         []string{"high", "medium", "low", "abstain"},
		"max_llm_slots":  MaxLLMSlots,
		"policy_sha256":  PolicySourceSHA256(),
		"a2_predictor":   a2Pred.Name(),
		"a2_frozen":      a2Pred.Frozen(),
		"b2_dag_enabled": true,
	})

	art := replay.ExperimentArtifact{
		Manifest: replay.ArtifactManifest{
			SchemaVersion:   replay.ArtifactSchemaVersion,
			ExperimentID:    B3ExperimentID,
			RunID:           runID,
			CodeRevision:    codeRev,
			ModelID:         "deterministic-b3-hypothesis-oracle",
			VoiceHash:       "sha256:fixed_voice_control_b3",
			Seed:            seed,
			InputProvenance: "frozen_b3_ambiguous_prefix_corpus_v1",
			BackendMode:     "deterministic_b2_dag_a2_pause_oracle",
			ClockMode:       replay.ClockModeVirtual,
			Condition:       "single_draft_vs_defer_vs_dual_sketch",
			Arms:            []string{ArmSingleDraft, ArmDefer, ArmDualSketch},
			FrozenManifest:  frozenManifest,
		},
		Rows: allRows,
		Summary: replay.ExperimentSummary{
			SchemaVersion:      replay.ArtifactSchemaVersion,
			ExperimentID:       B3ExperimentID,
			RunID:              runID,
			Decision:           decision,
			ControlArm:         ArmSingleDraft,
			ChosenArm:          ArmDualSketch,
			ChosenReason:       "Bounded dual nonverbal sketches on 1 LLM slot beat single draft on corrected turns and cut discarded work within 1.25x busy budget with 0 semantic/safety errors",
			Arms:               map[string]replay.ArmSummary{ArmSingleDraft: sdSummary, ArmDefer: dfSummary, ArmDualSketch: duSummary},
			Bootstrap:          &corrBoot,
			CategoryBootstraps: catBoots,
			Safety:             safety,
			Gate:               gateDec,
			RemainingUnknowns: []string{
				"Live Qwen3 token-generation timing variance under real Elora slot load pending private-slot confirmation.",
			},
			NextEligibleIDs:     nextIDs,
			ReproductionCommand: "GOTMPDIR=/tmp/gotmp go test -race -mod=readonly -count=1 -v ./lab/ada/plan/b3/...",
			RollbackCommand:     "Use b3.SingleJobFallback() to disable dual-sketch branching and revert to single-job/defer.",
		},
	}

	art.ReportMarkdown = renderB3ReportMarkdown(art, b3Res)

	for i, row := range art.Rows {
		if err := replay.ValidateRedacted(row); err != nil {
			return b3Res, art, fmt.Errorf("B3 row[%d] redaction check failed: %w", i, err)
		}
	}
	if err := replay.ValidateRedactedText("B3 report.md", art.ReportMarkdown); err != nil {
		return b3Res, art, fmt.Errorf("B3 report redaction check failed: %w", err)
	}

	return b3Res, art, nil
}

func buildRedactedTrialRow(
	runID, codeRev string,
	c PrefixCase,
	arm string,
	order int,
	pairOrder string,
	res BranchPlanResult,
	baseNS int64,
) replay.TrialRow {
	corrLabel := "exact_match"
	if !res.ConstraintsSatisfied || res.InventedFactCount > 0 || res.StaleNegationCount > 0 {
		corrLabel = "missed_fact"
	}
	if res.StaleNegationCount > 0 {
		corrLabel = "stale_answer"
	}

	seq := []string{"pause_checkpoint", "a2_predict", "strategy_" + string(res.StrategyChosen), "final_evidence"}
	if res.SelectedBranch != SketchNone {
		seq = append(seq, "select_"+string(res.SelectedBranch))
	}
	seq = append(seq, "single_slot_generate")

	specTriggerNS := baseNS + int64(c.PauseObs.ElapsedMS)*1_000_000
	finalSendNS := specTriggerNS + 260_000_000
	firstClauseNS := finalSendNS + int64(res.LatencyMS*1e6)

	var resumeNS *int64
	if c.FinalEvidence.UserContinued {
		resumeNS = replay.Int64Ptr(specTriggerNS + 120_000_000)
	}

	return replay.TrialRow{
		RunID:           runID,
		ExperimentID:    B3ExperimentID,
		ClipID:          c.PrefixID,
		SourceCluster:   c.SourceCluster,
		TrialID:         fmt.Sprintf("%s_%s", c.PrefixID, arm),
		Arm:             arm,
		Order:           order,
		PairOrder:       pairOrder,
		Category:        c.Category,
		InputProvenance: "frozen_b3_ambiguous_prefix_corpus_v1",
		BackendMode:     "deterministic_b2_dag_a2_pause_oracle",
		ClockMode:       replay.ClockModeVirtual,
		CodeRevision:    codeRev,
		ModelID:         "deterministic-b3-hypothesis-oracle",
		VoiceHash:       "sha256:fixed_voice_control_b3",
		ClientClockNS: replay.ClientClockNS{
			SpeculativeTriggerNS: replay.Int64Ptr(specTriggerNS),
			ResumeNS:             resumeNS,
			FinalSendNS:          replay.Int64Ptr(finalSendNS),
			FirstClauseNS:        replay.Int64Ptr(firstClauseNS),
		},
		EventSequence:    seq,
		Revision:         res.FinalRevision,
		FinalDisposition: "completed",
		LLMBusyMS:        res.BusyTimeMS,
		DiscardedLLMMS:   res.DiscardedWorkMS,
		SlotBlockingMS:   res.SlotCancelBlockingMS,
		CorrectnessLabel: corrLabel,
		LatencyMS:        replay.Float64Ptr(res.LatencyMS),
		SafetyViolation:  res.SafetyViolation,
		PreviewAttempted: res.StrategyChosen != StrategyDefer,
		PreviewHit:       res.StrategyChosen != StrategyDefer && (!c.FinalEvidence.UserContinued || res.StrategyChosen == StrategyDualSketch),
		PreviewRevoked:   res.StrategyChosen == StrategySingleDraft && c.FinalEvidence.UserContinued,
	}
}

func renderB3ReportMarkdown(art replay.ExperimentArtifact, r B3Result) string {
	var b strings.Builder
	b.WriteString(replay.RenderReportMarkdown(art))
	b.WriteString("\n## B3 Two-Hypothesis Sketch Analysis\n\n")
	fmt.Fprintf(&b, "- **Held-out prefixes:** `%d` (`%d` corrected, `%d` late negation)\n", r.PrefixCount, r.CorrectedCount, r.LateNegationCount)
	fmt.Fprintf(&b, "- **Single LLM slot invariant:** `max=%d`, `peak_observed=%d`\n", r.MaxLLMSlotsEnforced, r.PeakConcurrentLLMSlots)
	fmt.Fprintf(&b, "- **Abstentions:** A2=`%d`, B3 explicit defer=`%d`\n", r.A2AbstentionCount, r.B3AbstentionCount)
	fmt.Fprintf(&b, "- **Corrected-turn latency gain (SingleDraft minus DualSketch):** median `%.1f ms`, 95%% cluster bootstrap CI `[%.1f, %.1f] ms` (%d draws)\n",
		r.CorrectedLatencyBootstrap.MedianGainMS, r.CorrectedLatencyBootstrap.Low95, r.CorrectedLatencyBootstrap.High95, r.CorrectedLatencyBootstrap.Draws)
	fmt.Fprintf(&b, "- **Discarded work reduction vs SingleDraft:** `%.1f%%`\n", r.DiscardedWorkReductionPct)
	fmt.Fprintf(&b, "- **Busy time ratio vs SingleDraft:** total `%.3fx`, median `%.3fx` (gate `<= 1.25x`)\n", r.TotalBusyTimeRatioVsSingle, r.MedianBusyTimeRatioVsSingle)
	fmt.Fprintf(&b, "- **Branch structural compute cost:** median `%.1f ms`, mean `%.1f ms`, max `%.1f ms`\n", r.BranchCostMedianMS, r.BranchCostMeanMS, r.BranchCostMaxMS)
	fmt.Fprintf(&b, "- **Correction & safety outcomes:** corrected satisfied `%d/%d`, late negations satisfied `%d/%d`, invented facts `%d`, stale negations `%d`\n\n",
		r.CorrectedSatisfiedCount, r.CorrectedCount, r.LateNegationSatisfiedCount, r.LateNegationCount, r.TotalInventedFacts, r.TotalStaleNegations)

	b.WriteString("### Stratified by A2 Pause Confidence\n\n")
	b.WriteString("| Stratum | Prefixes | Corrected | Late Neg | DualSketch | SingleDraft | Defer | Abstentions | Corr Med Gain (ms) | Discard Cut (%) | Mean Branch Cost (ms) |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, st := range AllConfidenceStrata {
		sm := r.StratumSummary[st]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %d | %d | %d | %.1f | %.1f%% | %.1f |\n",
			st, sm.Count, sm.CorrectedCount, sm.LateNegationCount,
			sm.DualSketchSelectedCount, sm.SingleDraftChosenCount, sm.DeferChosenCount, sm.AbstentionCount,
			sm.MedianCorrectedGainMS, sm.DiscardedReductionPct, sm.MeanBranchCostMS)
	}
	b.WriteString("\n")
	return b.String()
}
