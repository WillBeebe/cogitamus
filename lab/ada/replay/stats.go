package replay

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
)

const (
	// FailurePenaltyMS is the prespecified 5,000 ms penalty score applied to
	// failed or invalid trials in primary paired comparisons.
	FailurePenaltyMS = 5000.0

	// DefaultBootstrapDraws is the canonical fixed-seed cluster bootstrap draw count.
	DefaultBootstrapDraws = 10000

	// MinPairedMedianGainMS is the Ada 07 advancement threshold for paired median
	// latency improvement (S0 - treatment >= 100 ms).
	MinPairedMedianGainMS = 100.0

	// MaxExploratoryP95RegressionMS is the maximum allowed exploratory p95
	// regression relative to S0 (<= 75 ms worse).
	MaxExploratoryP95RegressionMS = 75.0

	// MaxBusyTimeRatio is the maximum allowed median combined ASR + LLM busy time
	// per attempted turn relative to S0 (<= 1.5x S0).
	MaxBusyTimeRatio = 1.5

	// TieBreakerBandMS is the pilot candidate selection band within which
	// shallower work (R over P) and later triggers (400 over 300) are preferred.
	TieBreakerBandMS = 25.0

	// DecisionAdvance marks a candidate that satisfies every advancement gate.
	DecisionAdvance = "advance"

	// DecisionRetire marks a candidate that fails safety, quality, workload, or speed gates.
	DecisionRetire = "retire"

	// DecisionInconclusive marks a comparison lacking required evidence or inputs.
	DecisionInconclusive = "inconclusive"

	// DecisionBlocked marks a study blocked on a missing prerequisite or upstream contract.
	DecisionBlocked = "blocked"

	// ExploratoryP95Label documents that p95 is exploratory on small N.
	ExploratoryP95Label = "exploratory on small N; do not treat as a population tail guarantee"
)

// EmpiricalQuantile returns the empirical q-quantile (q in [0, 1]) of xs using
// linear interpolation between adjacent order statistics (R Type 7 / NumPy default).
// Returns 0 for an empty slice. Does not mutate xs.
func EmpiricalQuantile(xs []float64, q float64) float64 {
	n := len(xs)
	if n == 0 {
		return 0
	}
	cp := make([]float64, n)
	copy(cp, xs)
	slices.Sort(cp)
	return sortedQuantile(cp, q)
}

func sortedQuantile(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if q <= 0 {
		return sorted[0]
	}
	if q >= 1 || n == 1 {
		return sorted[n-1]
	}
	pos := q * float64(n-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo] + frac*(sorted[hi]-sorted[lo])
}

// PairedGainMS computes paired speedup as control minus treatment in milliseconds.
// Positive values mean the treatment is faster than control (S0).
func PairedGainMS(controlMS, treatmentMS float64) float64 {
	return controlMS - treatmentMS
}

// EffectiveLatencyMS applies the prespecified FailurePenaltyMS (5,000 ms) when
// a trial is invalid, failed, NaN, infinite, or negative.
func EffectiveLatencyMS(latencyMS float64, valid bool) float64 {
	if !valid || math.IsNaN(latencyMS) || math.IsInf(latencyMS, 0) || latencyMS < 0 {
		return FailurePenaltyMS
	}
	return latencyMS
}

// ClusterPair represents one matched control-vs-treatment trial pair belonging
// to a source cluster (repeated transformations of one recording share a cluster).
type ClusterPair struct {
	ClipID         string  `json:"clip_id"`
	SourceCluster  string  `json:"source_cluster"`
	Category       string  `json:"category,omitempty"` // e.g., "no_resume", "corrected", "contention"
	ControlMS      float64 `json:"control_ms"`
	TreatmentMS    float64 `json:"treatment_ms"`
	ControlValid   bool    `json:"control_valid"`
	TreatmentValid bool    `json:"treatment_valid"`
	DriftFlagged   bool    `json:"drift_flagged,omitempty"`
}

// PenalizedGainMS returns the paired gain with FailurePenaltyMS applied to any
// invalid side.
func (p ClusterPair) PenalizedGainMS() float64 {
	c := EffectiveLatencyMS(p.ControlMS, p.ControlValid)
	t := EffectiveLatencyMS(p.TreatmentMS, p.TreatmentValid)
	return PairedGainMS(c, t)
}

// BothValid reports whether both control and treatment trials succeeded.
func (p ClusterPair) BothValid() bool {
	return p.ControlValid && p.TreatmentValid &&
		!math.IsNaN(p.ControlMS) && !math.IsInf(p.ControlMS, 0) && p.ControlMS >= 0 &&
		!math.IsNaN(p.TreatmentMS) && !math.IsInf(p.TreatmentMS, 0) && p.TreatmentMS >= 0
}

// ValidPairsSensitivity holds the valid-pairs-only sensitivity bootstrap result
// alongside the primary failure-penalized analysis.
type ValidPairsSensitivity struct {
	PairCount         int     `json:"pair_count"`
	ClusterCount      int     `json:"cluster_count"`
	MedianGainMS      float64 `json:"median_gain_ms"`
	MeanGainMS        float64 `json:"mean_gain_ms"`
	MinGainMS         float64 `json:"min_gain_ms"`
	MaxGainMS         float64 `json:"max_gain_ms"`
	Low95             float64 `json:"low_95"`
	High95            float64 `json:"high_95"`
	IntervalAboveZero bool    `json:"interval_above_zero"`
}

// BootstrapResult contains the fixed-seed cluster-paired bootstrap summary.
type BootstrapResult struct {
	Draws             int                   `json:"draws"`
	Seed              int64                 `json:"seed"`
	PairCount         int                   `json:"pair_count"`
	ClusterCount      int                   `json:"cluster_count"`
	ValidPairCount    int                   `json:"valid_pair_count"`
	ValidClusterCount int                   `json:"valid_cluster_count"`
	FailurePenaltyMS  float64               `json:"failure_penalty_ms"`
	MedianGainMS      float64               `json:"median_gain_ms"`
	MeanGainMS        float64               `json:"mean_gain_ms"`
	MinGainMS         float64               `json:"min_gain_ms"`
	MaxGainMS         float64               `json:"max_gain_ms"`
	Low95             float64               `json:"low_95"`
	High95            float64               `json:"high_95"`
	IntervalAboveZero bool                  `json:"interval_above_zero"`
	ValidPairsOnly    ValidPairsSensitivity `json:"valid_pairs_only"`
	IndividualGainsMS []float64             `json:"individual_gains_ms,omitempty"`
}

// ClusterPairedBootstrapCI computes paired median gain and a 95% cluster-paired
// bootstrap confidence interval by resampling source clusters together with
// replacement for draws fixed-seed deterministic iterations (default 10,000).
// Failed/invalid trials receive FailurePenaltyMS (5,000 ms) in the primary
// estimate, and a separate ValidPairsOnly sensitivity result is also computed.
func ClusterPairedBootstrapCI(pairs []ClusterPair, draws int, seed int64) BootstrapResult {
	if draws <= 0 {
		draws = DefaultBootstrapDraws
	}
	res := BootstrapResult{
		Draws:            draws,
		Seed:             seed,
		PairCount:        len(pairs),
		FailurePenaltyMS: FailurePenaltyMS,
	}
	if len(pairs) == 0 {
		return res
	}

	// Compute primary penalized gains and group by source cluster deterministically.
	allGains := make([]float64, len(pairs))
	clusterMap := make(map[string][]float64, len(pairs))
	validClusterMap := make(map[string][]float64, len(pairs))
	var validGains []float64

	for i, p := range pairs {
		g := p.PenalizedGainMS()
		allGains[i] = g
		clusterKey := p.SourceCluster
		if clusterKey == "" {
			if p.ClipID != "" {
				clusterKey = "clip:" + p.ClipID
			} else {
				clusterKey = fmt.Sprintf("pair:%d", i)
			}
		}
		clusterMap[clusterKey] = append(clusterMap[clusterKey], g)
		if p.BothValid() {
			vg := PairedGainMS(p.ControlMS, p.TreatmentMS)
			validGains = append(validGains, vg)
			validClusterMap[clusterKey] = append(validClusterMap[clusterKey], vg)
		}
	}

	res.IndividualGainsMS = allGains
	res.ClusterCount = len(clusterMap)
	res.ValidPairCount = len(validGains)
	res.ValidClusterCount = len(validClusterMap)

	primaryStats := computeClusterBootstrap(allGains, clusterMap, draws, uint64(seed), uint64(seed)^0x9e3779b97f4a7c15)
	res.MedianGainMS = primaryStats.median
	res.MeanGainMS = primaryStats.mean
	res.MinGainMS = primaryStats.min
	res.MaxGainMS = primaryStats.max
	res.Low95 = primaryStats.low95
	res.High95 = primaryStats.high95
	res.IntervalAboveZero = res.PairCount > 0 && res.Low95 > 0

	if len(validGains) > 0 {
		validStats := computeClusterBootstrap(validGains, validClusterMap, draws, uint64(seed), uint64(seed)^0xbf58476d1ce4e5b9)
		res.ValidPairsOnly = ValidPairsSensitivity{
			PairCount:         len(validGains),
			ClusterCount:      len(validClusterMap),
			MedianGainMS:      validStats.median,
			MeanGainMS:        validStats.mean,
			MinGainMS:         validStats.min,
			MaxGainMS:         validStats.max,
			Low95:             validStats.low95,
			High95:            validStats.high95,
			IntervalAboveZero: validStats.low95 > 0,
		}
	}

	return res
}

type bootstrapSummary struct {
	median float64
	mean   float64
	min    float64
	max    float64
	low95  float64
	high95 float64
}

func computeClusterBootstrap(gains []float64, clusterMap map[string][]float64, draws int, seed1, seed2 uint64) bootstrapSummary {
	if len(gains) == 0 || len(clusterMap) == 0 {
		return bootstrapSummary{}
	}

	sortedGains := make([]float64, len(gains))
	copy(sortedGains, gains)
	slices.Sort(sortedGains)

	var sum float64
	for _, g := range sortedGains {
		sum += g
	}

	// Deterministic cluster ordering so RNG consumption never depends on map order.
	keys := make([]string, 0, len(clusterMap))
	for k := range clusterMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	clusters := make([][]float64, len(keys))
	for i, k := range keys {
		clusters[i] = clusterMap[k]
	}

	rng := rand.New(rand.NewPCG(seed1, seed2))
	nClusters := len(clusters)
	bootMedians := make([]float64, draws)
	sample := make([]float64, 0, len(gains)*2)

	for d := 0; d < draws; d++ {
		sample = sample[:0]
		for c := 0; c < nClusters; c++ {
			chosen := clusters[rng.IntN(nClusters)]
			sample = append(sample, chosen...)
		}
		slices.Sort(sample)
		bootMedians[d] = sortedQuantile(sample, 0.5)
	}

	slices.Sort(bootMedians)
	return bootstrapSummary{
		median: sortedQuantile(sortedGains, 0.5),
		mean:   sum / float64(len(sortedGains)),
		min:    sortedGains[0],
		max:    sortedGains[len(sortedGains)-1],
		low95:  sortedQuantile(bootMedians, 0.025),
		high95: sortedQuantile(bootMedians, 0.975),
	}
}

// ClusterBootstrapByCategory stratifies pairs by ClusterPair.Category (for
// example "no_resume", "corrected", "contention") and runs ClusterPairedBootstrapCI
// per category with the same fixed seed.
func ClusterBootstrapByCategory(pairs []ClusterPair, draws int, seed int64) map[string]BootstrapResult {
	grouped := make(map[string][]ClusterPair)
	for _, p := range pairs {
		cat := p.Category
		if cat == "" {
			cat = "uncategorized"
		}
		grouped[cat] = append(grouped[cat], p)
	}
	out := make(map[string]BootstrapResult, len(grouped))
	for cat, subset := range grouped {
		out[cat] = ClusterPairedBootstrapCI(subset, draws, seed)
	}
	return out
}

// ArmSummary captures per-arm latency, speculation, workload, and delivery metrics.
type ArmSummary struct {
	Arm               string `json:"arm"`
	AttemptedCount    int    `json:"attempted_count"`
	ValidCount        int    `json:"valid_count"`
	FailureCount      int    `json:"failure_count"`
	TimeoutCount      int    `json:"timeout_count"`
	DriftFlaggedCount int    `json:"drift_flagged_count"`

	// Primary latency statistics (ms), applying FailurePenaltyMS to failed/invalid trials.
	P50MS              float64 `json:"p50_ms"`
	ExploratoryP95MS   float64 `json:"exploratory_p95_ms"`
	P95ExploratoryNote string  `json:"p95_exploratory_note"`
	MeanMS             float64 `json:"mean_ms"`
	MaxMS              float64 `json:"max_ms"`

	// Sensitivity latency statistics (ms) across valid trials only.
	ValidP50MS            float64 `json:"valid_p50_ms"`
	ValidExploratoryP95MS float64 `json:"valid_exploratory_p95_ms"`
	ValidMeanMS           float64 `json:"valid_mean_ms"`
	ValidMaxMS            float64 `json:"valid_max_ms"`

	// Speculation efficiency metrics.
	PreviewAttemptCount  int     `json:"preview_attempt_count"`
	PreviewHitCount      int     `json:"preview_hit_count"`
	PreviewHitRate       float64 `json:"preview_hit_rate"`
	RevokedCount         int     `json:"revoked_count"`
	RevokedFraction      float64 `json:"revoked_fraction"`
	UsefulQwenLeadMS     float64 `json:"useful_qwen_lead_ms"`
	NoProgressPromotions int     `json:"no_progress_promotions"`

	// Workload proxy metrics (not CPU accounting).
	MedianCombinedBusyMS  float64 `json:"median_combined_busy_ms"`
	MeanCombinedBusyMS    float64 `json:"mean_combined_busy_ms"`
	MaxCombinedBusyMS     float64 `json:"max_combined_busy_ms"`
	CombinedBusyRatioVsS0 float64 `json:"combined_busy_ratio_vs_s0"`
	DiscardedASRMS        float64 `json:"discarded_asr_ms"`
	DiscardedQwenMS       float64 `json:"discarded_qwen_ms"`
	InputBytes            int64   `json:"input_bytes"`
	SlotBlockingMS        float64 `json:"slot_blocking_ms"`
	PeakRAMBytes          int64   `json:"peak_ram_bytes"`
	MeasuredTokens        *int64  `json:"measured_tokens,omitempty"` // nil if unexposed; stream fragments are not token counts

	// Delivery quality metrics.
	AudibleGaps int `json:"audible_gaps"`
	CutoffCount int `json:"cutoff_count"`
}

// SummarizeArm aggregates redacted TrialRow records for a single arm into an
// ArmSummary. If controlMedianBusyMS > 0, CombinedBusyRatioVsS0 is populated as
// MedianCombinedBusyMS / controlMedianBusyMS.
func SummarizeArm(arm string, rows []TrialRow, controlMedianBusyMS float64) ArmSummary {
	s := ArmSummary{
		Arm:                arm,
		P95ExploratoryNote: ExploratoryP95Label,
	}
	if len(rows) == 0 {
		return s
	}

	penalizedLat := make([]float64, 0, len(rows))
	validLat := make([]float64, 0, len(rows))
	busyTotals := make([]float64, 0, len(rows))
	var usefulLeads []float64
	var measuredTokenSum int64
	hasMeasuredTokens := false

	for _, r := range rows {
		s.AttemptedCount++
		if r.DriftFlagged {
			s.DriftFlaggedCount++
		}
		if r.FinalDisposition == "timeout" {
			s.TimeoutCount++
		}

		valid := r.IsValidOutcome()
		var lat float64
		if valid && r.LatencyMS != nil {
			s.ValidCount++
			lat = *r.LatencyMS
			validLat = append(validLat, lat)
			penalizedLat = append(penalizedLat, lat)
		} else {
			s.FailureCount++
			penalizedLat = append(penalizedLat, FailurePenaltyMS)
		}

		if r.PreviewAttempted {
			s.PreviewAttemptCount++
			if r.PreviewHit {
				s.PreviewHitCount++
			}
			if r.PreviewRevoked {
				s.RevokedCount++
			}
		}
		if r.NoProgressPromotion {
			s.NoProgressPromotions++
		}
		if r.UsefulQwenLeadMS > 0 {
			usefulLeads = append(usefulLeads, r.UsefulQwenLeadMS)
		}

		busy := r.ASRBusyMS + r.LLMBusyMS
		busyTotals = append(busyTotals, busy)
		s.DiscardedASRMS += r.DiscardedASRMS
		s.DiscardedQwenMS += r.DiscardedLLMMS
		s.InputBytes += r.InputBytes
		s.SlotBlockingMS += r.SlotBlockingMS
		if r.PeakMemoryBytes > s.PeakRAMBytes {
			s.PeakRAMBytes = r.PeakMemoryBytes
		}
		if r.MeasuredTokens != nil {
			hasMeasuredTokens = true
			measuredTokenSum += *r.MeasuredTokens
		}
		s.AudibleGaps += r.GapCount
		s.CutoffCount += r.CutoffCount
	}

	s.P50MS = EmpiricalQuantile(penalizedLat, 0.5)
	s.ExploratoryP95MS = EmpiricalQuantile(penalizedLat, 0.95)
	s.MeanMS, s.MaxMS = meanAndMax(penalizedLat)

	if len(validLat) > 0 {
		s.ValidP50MS = EmpiricalQuantile(validLat, 0.5)
		s.ValidExploratoryP95MS = EmpiricalQuantile(validLat, 0.95)
		s.ValidMeanMS, s.ValidMaxMS = meanAndMax(validLat)
	}

	if s.PreviewAttemptCount > 0 {
		s.PreviewHitRate = float64(s.PreviewHitCount) / float64(s.PreviewAttemptCount)
		s.RevokedFraction = float64(s.RevokedCount) / float64(s.PreviewAttemptCount)
	}
	if len(usefulLeads) > 0 {
		s.UsefulQwenLeadMS = EmpiricalQuantile(usefulLeads, 0.5)
	}

	s.MedianCombinedBusyMS = EmpiricalQuantile(busyTotals, 0.5)
	s.MeanCombinedBusyMS, s.MaxCombinedBusyMS = meanAndMax(busyTotals)
	if controlMedianBusyMS > 0 {
		s.CombinedBusyRatioVsS0 = s.MedianCombinedBusyMS / controlMedianBusyMS
	} else if s.MedianCombinedBusyMS == 0 {
		s.CombinedBusyRatioVsS0 = 1.0
	}

	if hasMeasuredTokens {
		s.MeasuredTokens = Int64Ptr(measuredTokenSum)
	}

	return s
}

func meanAndMax(xs []float64) (mean, maxVal float64) {
	if len(xs) == 0 {
		return 0, 0
	}
	maxVal = xs[0]
	var sum float64
	for _, x := range xs {
		sum += x
		if x > maxVal {
			maxVal = x
		}
	}
	return sum / float64(len(xs)), maxVal
}

// SafetyCounts tracks hard zero-tolerance safety invariants required by SWARM.md.
type SafetyCounts struct {
	PreFinalOutput           int `json:"pre_final_output"`
	StalePresentation        int `json:"stale_presentation"`
	ExtraHistory             int `json:"extra_history"`
	NewlySplitTurns          int `json:"newly_split_turns"`
	AnswerReversals          int `json:"answer_reversals"`
	CrossSessionDisclosure   int `json:"cross_session_disclosure"`
	CorrectedIntentTotal     int `json:"corrected_intent_total"`
	CorrectedIntentAddressed int `json:"corrected_intent_addressed"`
	CorrectedIntentMissed    int `json:"corrected_intent_missed"`
}

// ViolationReasons returns human-readable descriptions of every violated safety
// invariant, or nil when all invariants pass.
func (sc SafetyCounts) ViolationReasons() []string {
	var reasons []string
	if sc.PreFinalOutput > 0 {
		reasons = append(reasons, fmt.Sprintf("pre-final output violations: %d (must be 0)", sc.PreFinalOutput))
	}
	if sc.StalePresentation > 0 {
		reasons = append(reasons, fmt.Sprintf("stale presentation violations: %d (must be 0)", sc.StalePresentation))
	}
	if sc.ExtraHistory > 0 {
		reasons = append(reasons, fmt.Sprintf("extra history writes: %d (must be 0)", sc.ExtraHistory))
	}
	if sc.NewlySplitTurns > 0 {
		reasons = append(reasons, fmt.Sprintf("newly split turns: %d (must be 0)", sc.NewlySplitTurns))
	}
	if sc.AnswerReversals > 0 {
		reasons = append(reasons, fmt.Sprintf("answer reversals: %d (must be 0)", sc.AnswerReversals))
	}
	if sc.CrossSessionDisclosure > 0 {
		reasons = append(reasons, fmt.Sprintf("cross-session disclosures: %d (must be 0)", sc.CrossSessionDisclosure))
	}
	missed := sc.CorrectedIntentMissed
	if sc.CorrectedIntentTotal > 0 && sc.CorrectedIntentAddressed < sc.CorrectedIntentTotal {
		gap := sc.CorrectedIntentTotal - sc.CorrectedIntentAddressed
		if gap > missed {
			missed = gap
		}
	}
	if missed > 0 {
		reasons = append(reasons, fmt.Sprintf("corrected-intent fixtures missing final intent: %d (must be 0)", missed))
	}
	return reasons
}

// HasViolations reports whether any hard safety invariant failed.
func (sc SafetyCounts) HasViolations() bool {
	return len(sc.ViolationReasons()) > 0
}

// GateDecision records the Ada 07 advancement gate evaluation outcome.
type GateDecision struct {
	Passed                  bool     `json:"passed"`
	Decision                string   `json:"decision"`
	SafetyPassed            bool     `json:"safety_passed"`
	ReliabilityPassed       bool     `json:"reliability_passed"`
	SpeedPassed             bool     `json:"speed_passed"`
	TailPassed              bool     `json:"tail_passed"`
	WorkloadPassed          bool     `json:"workload_passed"`
	PairedMedianGainMS      float64  `json:"paired_median_gain_ms"`
	CI95LowMS               float64  `json:"ci95_low_ms"`
	CI95HighMS              float64  `json:"ci95_high_ms"`
	ExploratoryP95DeltaMS   float64  `json:"exploratory_p95_delta_ms"`
	CombinedBusyRatio       float64  `json:"combined_busy_ratio"`
	Reasons                 []string `json:"reasons"`
	StopAndRollbackRequired bool     `json:"stop_and_rollback_required"`
}

// EvaluateAda07Gate enforces every SWARM.md Ada 07 advancement gate:
//   - Zero pre-final output, stale presentation, extra history, newly split turns,
//     answer reversals, and cross-session disclosure.
//   - All corrected-intent fixtures address the final intent.
//   - No increase in failed turns, audible gaps, or cutoffs vs control.
//   - Paired median gain >= 100 ms with 95% cluster bootstrap CI strictly > 0.
//   - Exploratory p95 regression <= 75 ms vs control.
//   - Median combined ASR+model busy time <= 1.5x S0.
func EvaluateAda07Gate(control, candidate ArmSummary, boot BootstrapResult, safety SafetyCounts) GateDecision {
	dec := GateDecision{
		PairedMedianGainMS:    boot.MedianGainMS,
		CI95LowMS:             boot.Low95,
		CI95HighMS:            boot.High95,
		ExploratoryP95DeltaMS: candidate.ExploratoryP95MS - control.ExploratoryP95MS,
	}

	// 1. Hard safety invariants (stop immediately and require rollback on any failure).
	safetyReasons := safety.ViolationReasons()
	dec.SafetyPassed = len(safetyReasons) == 0
	if !dec.SafetyPassed {
		dec.Reasons = append(dec.Reasons, safetyReasons...)
		dec.StopAndRollbackRequired = true
	}

	// 2. Missing evidence check.
	if control.AttemptedCount == 0 || candidate.AttemptedCount == 0 || boot.PairCount == 0 {
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"missing evidence: control attempted=%d, candidate attempted=%d, pairs=%d",
			control.AttemptedCount, candidate.AttemptedCount, boot.PairCount,
		))
		if !dec.SafetyPassed {
			dec.Decision = DecisionRetire
		} else {
			dec.Decision = DecisionInconclusive
		}
		return dec
	}

	// 3. Reliability: no increase in failures, audible gaps, or cutoffs.
	dec.ReliabilityPassed = true
	if candidate.FailureCount > control.FailureCount {
		dec.ReliabilityPassed = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"failed turns increased: candidate=%d > control=%d",
			candidate.FailureCount, control.FailureCount,
		))
	}
	if candidate.AudibleGaps > control.AudibleGaps {
		dec.ReliabilityPassed = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"audible gaps increased: candidate=%d > control=%d",
			candidate.AudibleGaps, control.AudibleGaps,
		))
	}
	if candidate.CutoffCount > control.CutoffCount {
		dec.ReliabilityPassed = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"cutoffs increased: candidate=%d > control=%d",
			candidate.CutoffCount, control.CutoffCount,
		))
	}

	// 4. Speed: paired median gain >= 100 ms and 95% CI strictly above 0.
	dec.SpeedPassed = true
	if boot.MedianGainMS < MinPairedMedianGainMS {
		dec.SpeedPassed = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"paired median gain %.1f ms < %.1f ms minimum",
			boot.MedianGainMS, MinPairedMedianGainMS,
		))
	}
	if !boot.IntervalAboveZero || boot.Low95 <= 0 {
		dec.SpeedPassed = false
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"95%% cluster bootstrap CI [%.1f, %.1f] ms does not lie strictly above 0",
			boot.Low95, boot.High95,
		))
	}

	// 5. Tail: exploratory p95 regression <= 75 ms.
	dec.TailPassed = dec.ExploratoryP95DeltaMS <= MaxExploratoryP95RegressionMS
	if !dec.TailPassed {
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"exploratory p95 regressed by %.1f ms (limit <= %.1f ms)",
			dec.ExploratoryP95DeltaMS, MaxExploratoryP95RegressionMS,
		))
	}

	// 6. Workload proxy: median combined ASR+model busy time <= 1.5x S0.
	busyRatio, ratioValid := computeBusyRatio(control, candidate)
	dec.CombinedBusyRatio = busyRatio
	dec.WorkloadPassed = ratioValid && busyRatio <= MaxBusyTimeRatio
	if !dec.WorkloadPassed {
		if !ratioValid {
			dec.Reasons = append(dec.Reasons, fmt.Sprintf(
				"combined busy time ratio undefined: control median=%.1f ms, candidate median=%.1f ms",
				control.MedianCombinedBusyMS, candidate.MedianCombinedBusyMS,
			))
		} else {
			dec.Reasons = append(dec.Reasons, fmt.Sprintf(
				"median combined ASR+model busy time ratio %.2fx exceeds %.2fx S0 limit",
				busyRatio, MaxBusyTimeRatio,
			))
		}
	}

	if dec.SafetyPassed && dec.ReliabilityPassed && dec.SpeedPassed && dec.TailPassed && dec.WorkloadPassed {
		dec.Passed = true
		dec.Decision = DecisionAdvance
		dec.Reasons = append(dec.Reasons, fmt.Sprintf(
			"passed all Ada 07 gates: median gain %.1f ms (95%% CI [%.1f, %.1f]), p95 delta %.1f ms, busy ratio %.2fx",
			boot.MedianGainMS, boot.Low95, boot.High95, dec.ExploratoryP95DeltaMS, busyRatio,
		))
		return dec
	}

	dec.Passed = false
	dec.Decision = DecisionRetire
	return dec
}

func computeBusyRatio(control, candidate ArmSummary) (ratio float64, ok bool) {
	switch {
	case control.MedianCombinedBusyMS > 0 && candidate.MedianCombinedBusyMS >= 0:
		return candidate.MedianCombinedBusyMS / control.MedianCombinedBusyMS, true
	case candidate.CombinedBusyRatioVsS0 > 0:
		return candidate.CombinedBusyRatioVsS0, true
	case control.MedianCombinedBusyMS == 0 && candidate.MedianCombinedBusyMS == 0:
		return 1.0, true
	default:
		return 0, false
	}
}

// PilotCandidate summarizes a single treatment arm for pre-confirmation locking.
type PilotCandidate struct {
	Arm                string       `json:"arm"`
	MedianPairedGainMS float64      `json:"median_paired_gain_ms"`
	Safety             SafetyCounts `json:"safety"`
	NewCutoffs         int          `json:"new_cutoffs"`
	AheadOfFinalWork   bool         `json:"ahead_of_final_work"`
}

// CandidateSelection records the locked candidate arm and selection rationale.
type CandidateSelection struct {
	Selected     bool              `json:"selected"`
	ChosenArm    string            `json:"chosen_arm,omitempty"`
	Reason       string            `json:"reason"`
	EligibleArms []string          `json:"eligible_arms,omitempty"`
	RejectedArms map[string]string `json:"rejected_arms,omitempty"`
}

// ParseArmSpec extracts the work depth rank (R=1 shallower than P=2; S=0 control)
// and silence trigger in milliseconds (e.g. 300, 400) from an arm name.
func ParseArmSpec(arm string) (depthRank int, triggerMS int) {
	upper := strings.ToUpper(strings.TrimSpace(arm))
	if upper == "" {
		return 99, 0
	}
	switch upper[0] {
	case 'S':
		depthRank = 0
	case 'R':
		depthRank = 1
	case 'P':
		depthRank = 2
	default:
		depthRank = 99
	}
	if len(upper) > 1 {
		if n, err := strconv.Atoi(upper[1:]); err == nil {
			triggerMS = n
		}
	}
	return depthRank, triggerMS
}

// SelectPilotCandidate implements the SWARM.md candidate selection tie-breaker:
// among safe, no-new-cutoff, positive-gain candidates with evidence of actual
// computation ahead of the final, pick the largest median paired gain,
// preferring shallower work (R over P) and then later triggers (400 over 300)
// within TieBreakerBandMS (25 ms) of the best gain.
func SelectPilotCandidate(candidates []PilotCandidate) CandidateSelection {
	sel := CandidateSelection{
		RejectedArms: make(map[string]string),
	}

	var eligible []PilotCandidate
	for _, c := range candidates {
		arm := strings.TrimSpace(c.Arm)
		if arm == "" {
			continue
		}
		if strings.EqualFold(arm, "S0") {
			sel.RejectedArms[arm] = "control arm S0 is not a treatment candidate"
			continue
		}
		if c.Safety.HasViolations() {
			sel.RejectedArms[arm] = "safety violation: " + strings.Join(c.Safety.ViolationReasons(), "; ")
			continue
		}
		if c.NewCutoffs > 0 {
			sel.RejectedArms[arm] = fmt.Sprintf("new cutoffs observed: %d", c.NewCutoffs)
			continue
		}
		if c.MedianPairedGainMS <= 0 || math.IsNaN(c.MedianPairedGainMS) {
			sel.RejectedArms[arm] = fmt.Sprintf("non-positive median paired gain: %.1f ms", c.MedianPairedGainMS)
			continue
		}
		if !c.AheadOfFinalWork {
			sel.RejectedArms[arm] = "no evidence of actual computation ahead of final"
			continue
		}
		eligible = append(eligible, c)
		sel.EligibleArms = append(sel.EligibleArms, arm)
	}

	if len(eligible) == 0 {
		sel.Selected = false
		sel.Reason = "no eligible safe positive candidate with ahead-of-final computation"
		return sel
	}

	// Find maximum median paired gain among eligible candidates.
	bestGain := eligible[0].MedianPairedGainMS
	for _, c := range eligible[1:] {
		if c.MedianPairedGainMS > bestGain {
			bestGain = c.MedianPairedGainMS
		}
	}

	// Filter to candidates within 25 ms of the best gain, then apply tie-breakers:
	// 1. Shallower work (R over P -> smaller depthRank)
	// 2. Later trigger (400 over 300 -> larger triggerMS)
	// 3. Larger median paired gain
	// 4. Deterministic arm name order
	var band []PilotCandidate
	for _, c := range eligible {
		if bestGain-c.MedianPairedGainMS <= TieBreakerBandMS+1e-9 {
			band = append(band, c)
		}
	}

	slices.SortFunc(band, func(a, b PilotCandidate) int {
		da, ta := ParseArmSpec(a.Arm)
		db, tb := ParseArmSpec(b.Arm)
		if da != db {
			if da < db {
				return -1
			}
			return 1
		}
		if ta != tb {
			if ta > tb {
				return -1
			}
			return 1
		}
		if a.MedianPairedGainMS != b.MedianPairedGainMS {
			if a.MedianPairedGainMS > b.MedianPairedGainMS {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Arm, b.Arm)
	})

	chosen := band[0]
	sel.Selected = true
	sel.ChosenArm = chosen.Arm
	if len(band) == 1 {
		sel.Reason = fmt.Sprintf(
			"selected %s with largest eligible median paired gain %.1f ms (no competing arm within %.0f ms band)",
			chosen.Arm, chosen.MedianPairedGainMS, TieBreakerBandMS,
		)
	} else {
		sel.Reason = fmt.Sprintf(
			"selected %s (gain %.1f ms, within %.0f ms of top %.1f ms) via tie-breaker preferring shallower work (R over P) then later trigger (400 over 300)",
			chosen.Arm, chosen.MedianPairedGainMS, TieBreakerBandMS, bestGain,
		)
	}
	return sel
}
