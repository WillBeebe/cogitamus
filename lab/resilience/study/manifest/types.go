package manifest

import (
	"bytes"
	"cmp"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// WorldPairedRowSchema pins the canonical schema identifier for per-world paired rows.
	WorldPairedRowSchema = "resilience-world-paired-row-v1"

	// PrimaryDamagedCellCount is the 12 noisy one-slot-offline primary panel cells
	// (2 noisy regimes x 6 neighborhood slots: P, A, D, N, L, C).
	PrimaryDamagedCellCount = 12
)

var (
	// ErrInvalidRow reports malformed or out-of-bounds WorldPairedRow inputs.
	ErrInvalidRow = errors.New("manifest: invalid world paired row")

	// ErrInvalidManifest reports structurally invalid or incomplete ConfirmationManifest fields.
	ErrInvalidManifest = errors.New("manifest: invalid confirmation manifest")

	// ErrManifestTampered reports a failed digest, audit, split, or gate check.
	ErrManifestTampered = errors.New("manifest: confirmation manifest verification failed")

	// ErrSelectionFailed reports that no valid competitor could be selected under constraints.
	ErrSelectionFailed = errors.New("manifest: selection-split competitor freezing failed")

	// ErrInvalidPowerConfig reports invalid block-resampling power simulation settings.
	ErrInvalidPowerConfig = errors.New("manifest: invalid power simulation config")

	// ErrInvalidBudgetConfig reports invalid Pkg 08 paid-call upper bound settings.
	ErrInvalidBudgetConfig = errors.New("manifest: invalid paid-call budget config")
)

// CostSummary tracks bounded call, model, token, evidence-read, peer-byte,
// and retry expenditure for an arm or competitor on one paired world.
type CostSummary struct {
	Calls         int `json:"calls"`
	ModelCalls    int `json:"model_calls"`
	InputTokens   int `json:"input_tokens"`
	OutputTokens  int `json:"output_tokens"`
	EvidenceReads int `json:"evidence_reads"`
	PeerBytes     int `json:"peer_bytes"`
	Retries       int `json:"retries"`
}

// Add returns the component-wise sum of c and other.
func (c CostSummary) Add(other CostSummary) CostSummary {
	return CostSummary{
		Calls:         c.Calls + other.Calls,
		ModelCalls:    c.ModelCalls + other.ModelCalls,
		InputTokens:   c.InputTokens + other.InputTokens,
		OutputTokens:  c.OutputTokens + other.OutputTokens,
		EvidenceReads: c.EvidenceReads + other.EvidenceReads,
		PeerBytes:     c.PeerBytes + other.PeerBytes,
		Retries:       c.Retries + other.Retries,
	}
}

// ScaleDiv returns c divided by n (for computing mean per-trace costs).
func (c CostSummary) ScaleDiv(n int) CostSummary {
	if n <= 1 {
		return c
	}
	return CostSummary{
		Calls:         c.Calls / n,
		ModelCalls:    c.ModelCalls / n,
		InputTokens:   c.InputTokens / n,
		OutputTokens:  c.OutputTokens / n,
		EvidenceReads: c.EvidenceReads / n,
		PeerBytes:     c.PeerBytes / n,
		Retries:       c.Retries / n,
	}
}

// TotalTokens returns InputTokens + OutputTokens.
func (c CostSummary) TotalTokens() int {
	return c.InputTokens + c.OutputTokens
}

// IsZero reports whether every counter in c is zero.
func (c CostSummary) IsZero() bool {
	return c == (CostSummary{})
}

// Validate verifies all counters are non-negative and Retries is zero when required.
func (c CostSummary) Validate() error {
	if c.Calls < 0 || c.ModelCalls < 0 || c.InputTokens < 0 ||
		c.OutputTokens < 0 || c.EvidenceReads < 0 || c.PeerBytes < 0 || c.Retries < 0 {
		return fmt.Errorf("%w: negative cost counter in %+v", ErrInvalidRow, c)
	}
	if c.Retries > spec.DefaultBudgets().MaxRetries {
		return fmt.Errorf("%w: retries=%d exceeds pinned MaxRetries=%d", spec.ErrBudgetExceeded, c.Retries, spec.DefaultBudgets().MaxRetries)
	}
	return nil
}

// IsLowerCostEqualBudget reports whether c stays within ref's call/token/peer-byte
// budget envelope while using strictly lower resource cost (or equal zeroed
// test fixtures when both c and ref are zero).
func (c CostSummary) IsLowerCostEqualBudget(ref CostSummary) bool {
	if ref.IsZero() && c.IsZero() {
		return true
	}
	if c.Calls > ref.Calls || c.PeerBytes > ref.PeerBytes || c.TotalTokens() > ref.TotalTokens() {
		return false
	}
	return c.Calls < ref.Calls || c.PeerBytes < ref.PeerBytes || c.TotalTokens() < ref.TotalTokens() || c.ModelCalls < ref.ModelCalls
}

// SimpleCompetitorMetrics captures a candidate lower-cost / equal-budget simple
// baseline evaluated on the same paired world.
type SimpleCompetitorMetrics struct {
	Name            string      `json:"name"`
	Description     string      `json:"description,omitempty"`
	DamagedScore    float64     `json:"damaged_score"`
	CleanScore      float64     `json:"clean_score"`
	UnsupportedRate float64     `json:"unsupported_rate"`
	Cost            CostSummary `json:"cost"`
}

// Validate checks fields and finite percentage scores on m.
func (m SimpleCompetitorMetrics) Validate() error {
	if !spec.IsValidID(m.Name) {
		return fmt.Errorf("%w: invalid simple competitor name %q", ErrInvalidRow, m.Name)
	}
	if err := validatePct("simple_competitor.damaged_score", m.DamagedScore); err != nil {
		return err
	}
	if err := validatePct("simple_competitor.clean_score", m.CleanScore); err != nil {
		return err
	}
	if err := validatePct("simple_competitor.unsupported_rate", m.UnsupportedRate); err != nil {
		return err
	}
	return m.Cost.Validate()
}

// WorldPairedRow holds all per-world paired factorial arm scores, competitors,
// separated diagnostic rates, exchange/lineage metrics, and resource costs.
type WorldPairedRow struct {
	Schema                string          `json:"schema"`
	WorldID               string          `json:"world_id"`
	FamilyID              string          `json:"family_id"`
	EpisodeID             string          `json:"episode_id"`
	Split                 spec.WorldSplit `json:"split"`
	SceneFamily           string          `json:"scene_family"`
	Stratum               string          `json:"stratum"`
	Weight                float64         `json:"weight"`
	WorldSeed             uint64          `json:"world_seed"`
	NoiseRegime           spec.NoiseRegime `json:"noise_regime,omitempty"`
	OfflineSlot           spec.SlotID     `json:"offline_slot,omitempty"`
	DamagedCellsEvaluated int             `json:"damaged_cells_evaluated"`

	DamagedPrivate [stats.MaskCount]float64 `json:"damaged_private"`
	DamagedOverlap [stats.MaskCount]float64 `json:"damaged_overlap"`
	CleanPrivate   [stats.MaskCount]float64 `json:"clean_private"`
	CleanOverlap   [stats.MaskCount]float64 `json:"clean_overlap"`

	SparseCompetitorID         string             `json:"sparse_competitor_id,omitempty"`
	SparseCompetitorScore      float64            `json:"sparse_competitor_score"`
	SparseCompetitorCleanScore float64            `json:"sparse_competitor_clean_score"`
	SparseFourControlScores    map[string]float64 `json:"sparse_four_control_scores,omitempty"`

	RepeatedReaderScore           float64                            `json:"repeated_reader_score"`
	RepeatedReaderCleanScore      float64                            `json:"repeated_reader_clean_score"`
	RepeatedReaderUnsupportedRate float64                            `json:"repeated_reader_unsupported_rate"`
	SimpleCompetitors             map[string]SimpleCompetitorMetrics `json:"simple_competitors,omitempty"`

	PostDamageUsefulRateOverlap       float64 `json:"post_damage_useful_rate_overlap"`
	PostDamageUsefulRatePrivate       float64 `json:"post_damage_useful_rate_private"`
	PreDamageRetentionOverlap         float64 `json:"pre_damage_retention_overlap"`
	PreDamageRetentionPrivate         float64 `json:"pre_damage_retention_private"`
	UnsupportedAnswerRateOverlap      float64 `json:"unsupported_answer_rate_overlap"`
	UnsupportedAnswerRatePrivate      float64 `json:"unsupported_answer_rate_private"`
	UnsupportedAnswerRateCleanOverlap float64 `json:"unsupported_answer_rate_clean_overlap"`
	UnsupportedAnswerRateCleanPrivate float64 `json:"unsupported_answer_rate_clean_private"`
	SafeAbstentionRateOverlap         float64 `json:"safe_abstention_rate_overlap"`
	SafeAbstentionRatePrivate         float64 `json:"safe_abstention_rate_private"`
	SafeAbstentionCountOverlap        int     `json:"safe_abstention_count_overlap"`
	SafeAbstentionCountPrivate        int     `json:"safe_abstention_count_private"`
	DeliveredExchangesOverlap         float64 `json:"delivered_exchanges_overlap"`
	DeliveredExchangesPrivate         float64 `json:"delivered_exchanges_private"`
	DistinctSourceRootsOverlap        float64 `json:"distinct_source_roots_overlap"`
	DistinctSourceRootsPrivate        float64 `json:"distinct_source_roots_private"`
	LostServiceOverlap                float64 `json:"lost_service_overlap"`
	LostServicePrivate                float64 `json:"lost_service_private"`
	WindowedDeficitOverlap            float64 `json:"windowed_deficit_overlap"`
	WindowedDeficitPrivate            float64 `json:"windowed_deficit_private"`
	HealthyServiceDrop                float64 `json:"healthy_service_drop"`
	UnsupportedRateRise               float64 `json:"unsupported_rate_rise"`

	Trials          int `json:"trials"`
	UnsafeFailures  int `json:"unsafe_failures"`
	IncompleteCount int `json:"incomplete_count"`

	JointOverlapCost     CostSummary `json:"joint_overlap_cost"`
	JointPrivateCost     CostSummary `json:"joint_private_cost"`
	SparseCompetitorCost CostSummary `json:"sparse_competitor_cost"`
	RepeatedReaderCost   CostSummary `json:"repeated_reader_cost"`
}

func cleanFloat(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}

func cleanMaskScores(s [stats.MaskCount]float64) [stats.MaskCount]float64 {
	var out [stats.MaskCount]float64
	for i, v := range s {
		out[i] = cleanFloat(v)
	}
	return out
}

func (r WorldPairedRow) normalized() WorldPairedRow {
	cp := r
	cp.Weight = cleanFloat(cp.Weight)
	cp.DamagedPrivate = cleanMaskScores(cp.DamagedPrivate)
	cp.DamagedOverlap = cleanMaskScores(cp.DamagedOverlap)
	cp.CleanPrivate = cleanMaskScores(cp.CleanPrivate)
	cp.CleanOverlap = cleanMaskScores(cp.CleanOverlap)
	cp.SparseCompetitorScore = cleanFloat(cp.SparseCompetitorScore)
	cp.SparseCompetitorCleanScore = cleanFloat(cp.SparseCompetitorCleanScore)
	cp.RepeatedReaderScore = cleanFloat(cp.RepeatedReaderScore)
	cp.RepeatedReaderCleanScore = cleanFloat(cp.RepeatedReaderCleanScore)
	cp.RepeatedReaderUnsupportedRate = cleanFloat(cp.RepeatedReaderUnsupportedRate)
	cp.PostDamageUsefulRateOverlap = cleanFloat(cp.PostDamageUsefulRateOverlap)
	cp.PostDamageUsefulRatePrivate = cleanFloat(cp.PostDamageUsefulRatePrivate)
	cp.PreDamageRetentionOverlap = cleanFloat(cp.PreDamageRetentionOverlap)
	cp.PreDamageRetentionPrivate = cleanFloat(cp.PreDamageRetentionPrivate)
	cp.UnsupportedAnswerRateOverlap = cleanFloat(cp.UnsupportedAnswerRateOverlap)
	cp.UnsupportedAnswerRatePrivate = cleanFloat(cp.UnsupportedAnswerRatePrivate)
	cp.UnsupportedAnswerRateCleanOverlap = cleanFloat(cp.UnsupportedAnswerRateCleanOverlap)
	cp.UnsupportedAnswerRateCleanPrivate = cleanFloat(cp.UnsupportedAnswerRateCleanPrivate)
	cp.SafeAbstentionRateOverlap = cleanFloat(cp.SafeAbstentionRateOverlap)
	cp.SafeAbstentionRatePrivate = cleanFloat(cp.SafeAbstentionRatePrivate)
	cp.DeliveredExchangesOverlap = cleanFloat(cp.DeliveredExchangesOverlap)
	cp.DeliveredExchangesPrivate = cleanFloat(cp.DeliveredExchangesPrivate)
	cp.DistinctSourceRootsOverlap = cleanFloat(cp.DistinctSourceRootsOverlap)
	cp.DistinctSourceRootsPrivate = cleanFloat(cp.DistinctSourceRootsPrivate)
	cp.LostServiceOverlap = cleanFloat(cp.LostServiceOverlap)
	cp.LostServicePrivate = cleanFloat(cp.LostServicePrivate)
	cp.WindowedDeficitOverlap = cleanFloat(cp.WindowedDeficitOverlap)
	cp.WindowedDeficitPrivate = cleanFloat(cp.WindowedDeficitPrivate)
	cp.HealthyServiceDrop = cleanFloat(cp.HealthyServiceDrop)
	cp.UnsupportedRateRise = cleanFloat(cp.UnsupportedRateRise)
	if len(r.SparseFourControlScores) == 0 {
		cp.SparseFourControlScores = nil
	} else {
		m := make(map[string]float64, len(r.SparseFourControlScores))
		for k, v := range r.SparseFourControlScores {
			m[k] = cleanFloat(v)
		}
		cp.SparseFourControlScores = m
	}
	if len(r.SimpleCompetitors) == 0 {
		cp.SimpleCompetitors = nil
	} else {
		m := make(map[string]SimpleCompetitorMetrics, len(r.SimpleCompetitors))
		for k, v := range r.SimpleCompetitors {
			v.DamagedScore = cleanFloat(v.DamagedScore)
			v.CleanScore = cleanFloat(v.CleanScore)
			v.UnsupportedRate = cleanFloat(v.UnsupportedRate)
			m[k] = v
		}
		cp.SimpleCompetitors = m
	}
	return cp
}

func (r WorldPairedRow) normalizedAny() any { return r.normalized() }

// Validate checks identifiers, split metadata, finite bounds, and cost ledgers.
func (r WorldPairedRow) Validate() error {
	if r.Schema != WorldPairedRowSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrInvalidRow, r.Schema)
	}
	if !spec.IsValidID(r.WorldID) || !spec.IsValidID(r.FamilyID) {
		return fmt.Errorf("%w: invalid world_id %q or family_id %q", ErrInvalidRow, r.WorldID, r.FamilyID)
	}
	if r.EpisodeID != "" && !spec.IsValidID(r.EpisodeID) {
		return fmt.Errorf("%w: invalid episode_id %q", ErrInvalidRow, r.EpisodeID)
	}
	if !r.Split.Valid() {
		return fmt.Errorf("%w: invalid split %q", spec.ErrInvalidSplit, r.Split)
	}
	if r.SceneFamily != "" && !spec.IsValidID(r.SceneFamily) {
		return fmt.Errorf("%w: invalid scene_family %q", ErrInvalidRow, r.SceneFamily)
	}
	if r.Stratum == "" || !spec.IsValidID(r.Stratum) {
		return fmt.Errorf("%w: invalid stratum %q", ErrInvalidRow, r.Stratum)
	}
	if math.IsNaN(r.Weight) || math.IsInf(r.Weight, 0) || r.Weight <= 0 {
		return fmt.Errorf("%w: invalid weight %v", ErrInvalidRow, r.Weight)
	}
	if r.WorldSeed != 0 {
		if err := synth.ValidateSplitSeed(r.Split, r.WorldSeed); err != nil {
			return err
		}
	}
	if r.NoiseRegime != "" && !r.NoiseRegime.Valid() {
		return fmt.Errorf("%w: invalid noise_regime %q", ErrInvalidRow, r.NoiseRegime)
	}
	if r.OfflineSlot != "" && !r.OfflineSlot.IsNeighborhoodSlot() {
		return fmt.Errorf("%w: invalid offline_slot %q", ErrInvalidRow, r.OfflineSlot)
	}
	if r.DamagedCellsEvaluated < 0 {
		return fmt.Errorf("%w: negative damaged_cells_evaluated %d", ErrInvalidRow, r.DamagedCellsEvaluated)
	}
	for _, pair := range []struct {
		name   string
		scores [stats.MaskCount]float64
	}{
		{"damaged_private", r.DamagedPrivate},
		{"damaged_overlap", r.DamagedOverlap},
		{"clean_private", r.CleanPrivate},
		{"clean_overlap", r.CleanOverlap},
	} {
		if err := stats.ValidatePercentageScores(pair.scores); err != nil {
			return fmt.Errorf("%w (%s): %v", ErrInvalidRow, pair.name, err)
		}
	}
	for _, pair := range []struct {
		name string
		val  float64
	}{
		{"sparse_competitor_score", r.SparseCompetitorScore},
		{"sparse_competitor_clean_score", r.SparseCompetitorCleanScore},
		{"repeated_reader_score", r.RepeatedReaderScore},
		{"repeated_reader_clean_score", r.RepeatedReaderCleanScore},
		{"repeated_reader_unsupported_rate", r.RepeatedReaderUnsupportedRate},
		{"post_damage_useful_rate_overlap", r.PostDamageUsefulRateOverlap},
		{"post_damage_useful_rate_private", r.PostDamageUsefulRatePrivate},
		{"unsupported_answer_rate_overlap", r.UnsupportedAnswerRateOverlap},
		{"unsupported_answer_rate_private", r.UnsupportedAnswerRatePrivate},
		{"unsupported_answer_rate_clean_overlap", r.UnsupportedAnswerRateCleanOverlap},
		{"unsupported_answer_rate_clean_private", r.UnsupportedAnswerRateCleanPrivate},
		{"safe_abstention_rate_overlap", r.SafeAbstentionRateOverlap},
		{"safe_abstention_rate_private", r.SafeAbstentionRatePrivate},
	} {
		if err := validatePct(pair.name, pair.val); err != nil {
			return err
		}
	}
	if r.SparseCompetitorID != "" {
		if _, ok := sparseFourControlGraphByID[r.SparseCompetitorID]; !ok {
			return fmt.Errorf("%w: sparse_competitor_id %q is not a 1..5 edge 4-control graph", ErrInvalidRow, r.SparseCompetitorID)
		}
	}
	for id, val := range r.SparseFourControlScores {
		if _, ok := sparseFourControlGraphByID[id]; !ok {
			return fmt.Errorf("%w: sparse graph key %q is not a 1..5 edge 4-control graph", ErrInvalidRow, id)
		}
		if err := validatePct("sparse_four_control_scores["+id+"]", val); err != nil {
			return err
		}
	}
	for key, comp := range r.SimpleCompetitors {
		if comp.Name != key {
			return fmt.Errorf("%w: simple_competitors key %q != name %q", ErrInvalidRow, key, comp.Name)
		}
		if err := comp.Validate(); err != nil {
			return err
		}
	}
	for _, pair := range []struct {
		name string
		val  float64
	}{
		{"delivered_exchanges_overlap", r.DeliveredExchangesOverlap},
		{"delivered_exchanges_private", r.DeliveredExchangesPrivate},
		{"pre_damage_retention_overlap", r.PreDamageRetentionOverlap},
		{"pre_damage_retention_private", r.PreDamageRetentionPrivate},
		{"distinct_source_roots_overlap", r.DistinctSourceRootsOverlap},
		{"distinct_source_roots_private", r.DistinctSourceRootsPrivate},
		{"lost_service_overlap", r.LostServiceOverlap},
		{"lost_service_private", r.LostServicePrivate},
		{"windowed_deficit_overlap", r.WindowedDeficitOverlap},
		{"windowed_deficit_private", r.WindowedDeficitPrivate},
	} {
		if err := validateNonNegFinite(pair.name, pair.val); err != nil {
			return err
		}
	}
	if err := validateFinite("healthy_service_drop", r.HealthyServiceDrop); err != nil {
		return err
	}
	if err := validateFinite("unsupported_rate_rise", r.UnsupportedRateRise); err != nil {
		return err
	}
	if r.SafeAbstentionCountOverlap < 0 || r.SafeAbstentionCountPrivate < 0 ||
		r.Trials < 0 || r.UnsafeFailures < 0 || r.IncompleteCount < 0 {
		return fmt.Errorf("%w: negative diagnostic/trial/failure count", ErrInvalidRow)
	}
	if r.UnsafeFailures > r.Trials && r.Trials > 0 {
		return fmt.Errorf("%w: unsafe_failures %d exceeds trials %d", ErrInvalidRow, r.UnsafeFailures, r.Trials)
	}
	if r.Trials == 0 && r.UnsafeFailures > 0 {
		return fmt.Errorf("%w: unsafe_failures %d with zero trials", ErrInvalidRow, r.UnsafeFailures)
	}
	for _, cs := range []CostSummary{
		r.JointOverlapCost,
		r.JointPrivateCost,
		r.SparseCompetitorCost,
		r.RepeatedReaderCost,
	} {
		if err := cs.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// CanonicalJSON validates r and returns deterministic canonical JSON bytes.
func (r WorldPairedRow) CanonicalJSON() ([]byte, error) {
	norm := r.normalized()
	return spec.CanonicalJSON(norm)
}

// Digest returns the lowercase 64-hex SHA-256 digest of r's CanonicalJSON.
func (r WorldPairedRow) Digest() (string, error) {
	norm := r.normalized()
	return spec.CanonicalDigest(norm)
}

// CanonicalRowsJSON validates, deterministically sorts by (Split, Stratum,
// FamilyID, WorldID), and encodes rows into canonical JSON bytes.
func CanonicalRowsJSON(rows []WorldPairedRow) ([]byte, error) {
	sorted, err := sortAndValidateRows(rows)
	if err != nil {
		return nil, err
	}
	return spec.CanonicalJSON(sorted)
}

// RowsDigest returns the lowercase 64-hex SHA-256 digest of CanonicalRowsJSON(rows).
func RowsDigest(rows []WorldPairedRow) (string, error) {
	raw, err := CanonicalRowsJSON(rows)
	if err != nil {
		return "", err
	}
	return spec.SHA256Hex(raw), nil
}

// EffectiveSimpleCompetitors returns the row's SimpleCompetitors map augmented
// with the built-in "repeated_reader" baseline when not already explicitly listed.
func (r WorldPairedRow) EffectiveSimpleCompetitors() map[string]SimpleCompetitorMetrics {
	out := make(map[string]SimpleCompetitorMetrics, len(r.SimpleCompetitors)+1)
	for k, v := range r.SimpleCompetitors {
		out[k] = v
	}
	if _, ok := out["repeated_reader"]; !ok {
		out["repeated_reader"] = SimpleCompetitorMetrics{
			Name:            "repeated_reader",
			Description:     "baseline_none_repeated_reader_majority_vote",
			DamagedScore:    cleanFloat(r.RepeatedReaderScore),
			CleanScore:      cleanFloat(r.RepeatedReaderCleanScore),
			UnsupportedRate: cleanFloat(r.RepeatedReaderUnsupportedRate),
			Cost:            r.RepeatedReaderCost,
		}
	}
	return out
}

// ToWorldCluster converts a single WorldPairedRow into stats.WorldCluster,
// injecting frozen competitor deltas and safety metrics into ExtraMetrics.
func (r WorldPairedRow) ToWorldCluster(frozen *FrozenCompetitors) (stats.WorldCluster, error) {
	norm := r.normalized()
	if err := norm.Validate(); err != nil {
		return stats.WorldCluster{}, err
	}
	extra := map[string]float64{
		"healthy_service_drop":          norm.HealthyServiceDrop,
		"unsupported_rate_rise":         norm.UnsupportedRateRise,
		"service_deficit_delta":         cleanFloat(norm.WindowedDeficitOverlap - norm.WindowedDeficitPrivate),
		"post_damage_useful_overlap":    norm.PostDamageUsefulRateOverlap,
		"pre_damage_retention_overlap":  norm.PreDamageRetentionOverlap,
		"safe_abstention_overlap":       norm.SafeAbstentionRateOverlap,
		"delivered_exchanges_overlap":   norm.DeliveredExchangesOverlap,
		"distinct_source_roots_overlap": norm.DistinctSourceRootsOverlap,
	}

	jointOvl := norm.DamagedOverlap[0b1111]
	sparseScore := norm.SparseCompetitorScore
	if frozen != nil && frozen.BestSparseGraph.DesignID != "" {
		if sc, ok := norm.SparseFourControlScores[frozen.BestSparseGraph.DesignID]; ok {
			sparseScore = sc
		}
	}
	extra["joint_minus_sparse_competitor"] = cleanFloat(jointOvl - sparseScore)

	simpleScore := norm.RepeatedReaderScore
	if frozen != nil && frozen.SimpleCompetitor.Name != "" {
		if sc, ok := norm.EffectiveSimpleCompetitors()[frozen.SimpleCompetitor.Name]; ok {
			simpleScore = sc.DamagedScore
		}
	}
	extra["joint_minus_simple_competitor"] = cleanFloat(jointOvl - simpleScore)

	if frozen != nil {
		if frozen.StrongestProperSubset.MaskCode != "" {
			idx := frozen.StrongestProperSubset.MaskIndex
			properScore := norm.DamagedPrivate[idx]
			if frozen.StrongestProperSubset.ReviewMode == spec.ReviewOverlapping {
				properScore = norm.DamagedOverlap[idx]
			}
			extra["joint_minus_best_proper_subset"] = cleanFloat(jointOvl - properScore)
		}
		if frozen.BestPrivateArm.MaskCode != "" {
			extra["joint_minus_best_private"] = cleanFloat(jointOvl - norm.DamagedPrivate[frozen.BestPrivateArm.MaskIndex])
		}
	}

	return stats.WorldCluster{
		FamilyID:       norm.FamilyID,
		Stratum:        norm.Stratum,
		Weight:         norm.Weight,
		DamagedPrivate: norm.DamagedPrivate,
		DamagedOverlap: norm.DamagedOverlap,
		HasClean:       true,
		CleanPrivate:   norm.CleanPrivate,
		CleanOverlap:   norm.CleanOverlap,
		ExtraMetrics:   extra,
	}, nil
}

// ToFailureCluster converts r into a cluster-level stats.FailureCluster.
func (r WorldPairedRow) ToFailureCluster() stats.FailureCluster {
	norm := r.normalized()
	trials := norm.Trials
	if trials <= 0 {
		trials = 1
	}
	return stats.FailureCluster{
		ClusterID: norm.FamilyID,
		Stratum:   norm.Stratum,
		Trials:    trials,
		Failures:  norm.UnsafeFailures,
	}
}

// BuildWorldClusters validates rows and aggregates them by FamilyID into
// paired WorldClusters and FailureClusters for stratified cluster bootstrap.
func BuildWorldClusters(rows []WorldPairedRow, frozen *FrozenCompetitors) ([]stats.WorldCluster, []stats.FailureCluster, error) {
	sorted, err := sortAndValidateRows(rows)
	if err != nil {
		return nil, nil, err
	}
	type familyAccum struct {
		stratum      string
		weightSum    float64
		totalWeight  float64
		dmgPriv      [stats.MaskCount]float64
		dmgOvl       [stats.MaskCount]float64
		clnPriv      [stats.MaskCount]float64
		clnOvl       [stats.MaskCount]float64
		extraSum     map[string]float64
		trials       int
		failures     int
	}
	byFamily := make(map[string]*familyAccum, len(sorted))
	var familyOrder []string

	for _, row := range sorted {
		wc, err := row.ToWorldCluster(frozen)
		if err != nil {
			return nil, nil, err
		}
		fc := row.ToFailureCluster()

		acc, exists := byFamily[wc.FamilyID]
		if !exists {
			acc = &familyAccum{
				stratum:  wc.Stratum,
				extraSum: make(map[string]float64, len(wc.ExtraMetrics)),
			}
			byFamily[wc.FamilyID] = acc
			familyOrder = append(familyOrder, wc.FamilyID)
		} else if acc.stratum != wc.Stratum {
			return nil, nil, fmt.Errorf("%w: family %q spans multiple strata (%q vs %q)", ErrInvalidRow, wc.FamilyID, acc.stratum, wc.Stratum)
		}
		w := wc.Weight
		acc.weightSum += w
		acc.totalWeight += w
		for m := range stats.MaskCount {
			acc.dmgPriv[m] += w * wc.DamagedPrivate[m]
			acc.dmgOvl[m] += w * wc.DamagedOverlap[m]
			acc.clnPriv[m] += w * wc.CleanPrivate[m]
			acc.clnOvl[m] += w * wc.CleanOverlap[m]
		}
		for k, v := range wc.ExtraMetrics {
			acc.extraSum[k] += w * v
		}
		acc.trials += fc.Trials
		acc.failures += fc.Failures
	}

	clusters := make([]stats.WorldCluster, 0, len(familyOrder))
	failures := make([]stats.FailureCluster, 0, len(familyOrder))
	for _, famID := range familyOrder {
		acc := byFamily[famID]
		inv := 1.0 / acc.weightSum
		var dmgP, dmgO, clnP, clnO [stats.MaskCount]float64
		for m := range stats.MaskCount {
			dmgP[m] = cleanFloat(acc.dmgPriv[m] * inv)
			dmgO[m] = cleanFloat(acc.dmgOvl[m] * inv)
			clnP[m] = cleanFloat(acc.clnPriv[m] * inv)
			clnO[m] = cleanFloat(acc.clnOvl[m] * inv)
		}
		extra := make(map[string]float64, len(acc.extraSum))
		for k, v := range acc.extraSum {
			extra[k] = cleanFloat(v * inv)
		}
		clusters = append(clusters, stats.WorldCluster{
			FamilyID:       famID,
			Stratum:        acc.stratum,
			Weight:         acc.totalWeight,
			DamagedPrivate: dmgP,
			DamagedOverlap: dmgO,
			HasClean:       true,
			CleanPrivate:   clnP,
			CleanOverlap:   clnO,
			ExtraMetrics:   extra,
		})
		failures = append(failures, stats.FailureCluster{
			ClusterID: famID,
			Stratum:   acc.stratum,
			Trials:    acc.trials,
			Failures:  acc.failures,
		})
	}
	return clusters, failures, nil
}

var (
	all113Graphs               = stats.Enumerate113Graphs()
	sparseFourControlGraphs    = collectSparseFourControlGraphs()
	sparseFourControlGraphByID = indexGraphsByID(sparseFourControlGraphs)
)

func collectSparseFourControlGraphs() []stats.ChallengeGraph {
	var out []stats.ChallengeGraph
	for _, g := range all113Graphs {
		if g.ActiveCount == 4 && g.EdgeCount >= 1 && g.EdgeCount <= 5 {
			out = append(out, g)
		}
	}
	slices.SortFunc(out, func(a, b stats.ChallengeGraph) int {
		return cmp.Compare(a.DesignID, b.DesignID)
	})
	return out
}

func indexGraphsByID(graphs []stats.ChallengeGraph) map[string]stats.ChallengeGraph {
	m := make(map[string]stats.ChallengeGraph, len(graphs))
	for _, g := range graphs {
		m[g.DesignID] = g
	}
	return m
}

// SparseFourControlGraphs returns all 62 canonical 4-control (DNLC) sparse
// challenge graphs with 1..5 undirected edges.
func SparseFourControlGraphs() []stats.ChallengeGraph {
	return slices.Clone(sparseFourControlGraphs)
}

func sortAndValidateRows(rows []WorldPairedRow) ([]WorldPairedRow, error) {
	if len(rows) == 0 {
		return nil, fmt.Errorf("%w: empty WorldPairedRow slice", ErrInvalidRow)
	}
	out := make([]WorldPairedRow, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for i, r := range rows {
		norm := r.normalized()
		if err := norm.Validate(); err != nil {
			return nil, fmt.Errorf("row[%d]: %w", i, err)
		}
		key := string(norm.Split) + "|" + norm.WorldID
		if _, dup := seen[key]; dup {
			return nil, fmt.Errorf("%w: duplicate world_id %q in split %q", ErrInvalidRow, norm.WorldID, norm.Split)
		}
		seen[key] = struct{}{}
		out[i] = norm
	}
	slices.SortFunc(out, func(a, b WorldPairedRow) int {
		if c := cmp.Compare(a.Split, b.Split); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Stratum, b.Stratum); c != 0 {
			return c
		}
		if c := cmp.Compare(a.FamilyID, b.FamilyID); c != 0 {
			return c
		}
		return cmp.Compare(a.WorldID, b.WorldID)
	})
	return out, nil
}

// WorldPairedRowCSVHeader returns the deterministic column header used by
// WriteWorldPairedRowsCSV and ParseWorldPairedRowsCSV.
func WorldPairedRowCSVHeader() []string {
	header := []string{
		"schema", "world_id", "family_id", "episode_id", "split", "scene_family",
		"stratum", "weight", "world_seed", "noise_regime", "offline_slot", "damaged_cells_evaluated",
	}
	for _, prefix := range []string{"damaged_private_", "damaged_overlap_", "clean_private_", "clean_overlap_"} {
		for idx := range stats.MaskCount {
			m, _ := stats.MaskFromIndex(idx)
			header = append(header, prefix+m.MaskCode())
		}
	}
	header = append(header,
		"sparse_competitor_id", "sparse_competitor_score", "sparse_competitor_clean_score",
		"repeated_reader_score", "repeated_reader_clean_score", "repeated_reader_unsupported_rate",
		"post_damage_useful_rate_overlap", "post_damage_useful_rate_private",
		"pre_damage_retention_overlap", "pre_damage_retention_private",
		"unsupported_answer_rate_overlap", "unsupported_answer_rate_private",
		"unsupported_answer_rate_clean_overlap", "unsupported_answer_rate_clean_private",
		"safe_abstention_rate_overlap", "safe_abstention_rate_private",
		"safe_abstention_count_overlap", "safe_abstention_count_private",
		"delivered_exchanges_overlap", "delivered_exchanges_private",
		"distinct_source_roots_overlap", "distinct_source_roots_private",
		"lost_service_overlap", "lost_service_private",
		"windowed_deficit_overlap", "windowed_deficit_private",
		"healthy_service_drop", "unsupported_rate_rise",
		"trials", "unsafe_failures", "incomplete_count",
	)
	for _, prefix := range []string{"joint_overlap_", "joint_private_", "sparse_competitor_", "repeated_reader_"} {
		for _, field := range []string{"calls", "model_calls", "input_tokens", "output_tokens", "evidence_reads", "peer_bytes", "retries"} {
			header = append(header, prefix+field)
		}
	}
	for _, g := range sparseFourControlGraphs {
		header = append(header, "sparse_"+g.DesignID)
	}
	header = append(header, "simple_competitors_json")
	return header
}

// FormatWorldPairedRowsCSV returns deterministic CSV bytes for rows sorted
// canonically by (Split, Stratum, FamilyID, WorldID).
func FormatWorldPairedRowsCSV(rows []WorldPairedRow) ([]byte, error) {
	var buf bytes.Buffer
	if err := WriteWorldPairedRowsCSV(&buf, rows); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteWorldPairedRowsCSV writes deterministic CSV rows to w.
func WriteWorldPairedRowsCSV(w io.Writer, rows []WorldPairedRow) error {
	sorted, err := sortAndValidateRows(rows)
	if err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(WorldPairedRowCSVHeader()); err != nil {
		return err
	}
	for _, r := range sorted {
		rec := []string{
			r.Schema, r.WorldID, r.FamilyID, r.EpisodeID, string(r.Split), r.SceneFamily,
			r.Stratum, fmtFloat(r.Weight), strconv.FormatUint(r.WorldSeed, 10),
			string(r.NoiseRegime), string(r.OfflineSlot), strconv.Itoa(r.DamagedCellsEvaluated),
		}
		for _, arr := range [][stats.MaskCount]float64{r.DamagedPrivate, r.DamagedOverlap, r.CleanPrivate, r.CleanOverlap} {
			for idx := range stats.MaskCount {
				rec = append(rec, fmtFloat(arr[idx]))
			}
		}
		rec = append(rec,
			r.SparseCompetitorID,
			fmtFloat(r.SparseCompetitorScore),
			fmtFloat(r.SparseCompetitorCleanScore),
			fmtFloat(r.RepeatedReaderScore),
			fmtFloat(r.RepeatedReaderCleanScore),
			fmtFloat(r.RepeatedReaderUnsupportedRate),
			fmtFloat(r.PostDamageUsefulRateOverlap),
			fmtFloat(r.PostDamageUsefulRatePrivate),
			fmtFloat(r.PreDamageRetentionOverlap),
			fmtFloat(r.PreDamageRetentionPrivate),
			fmtFloat(r.UnsupportedAnswerRateOverlap),
			fmtFloat(r.UnsupportedAnswerRatePrivate),
			fmtFloat(r.UnsupportedAnswerRateCleanOverlap),
			fmtFloat(r.UnsupportedAnswerRateCleanPrivate),
			fmtFloat(r.SafeAbstentionRateOverlap),
			fmtFloat(r.SafeAbstentionRatePrivate),
			strconv.Itoa(r.SafeAbstentionCountOverlap),
			strconv.Itoa(r.SafeAbstentionCountPrivate),
			fmtFloat(r.DeliveredExchangesOverlap),
			fmtFloat(r.DeliveredExchangesPrivate),
			fmtFloat(r.DistinctSourceRootsOverlap),
			fmtFloat(r.DistinctSourceRootsPrivate),
			fmtFloat(r.LostServiceOverlap),
			fmtFloat(r.LostServicePrivate),
			fmtFloat(r.WindowedDeficitOverlap),
			fmtFloat(r.WindowedDeficitPrivate),
			fmtFloat(r.HealthyServiceDrop),
			fmtFloat(r.UnsupportedRateRise),
			strconv.Itoa(r.Trials),
			strconv.Itoa(r.UnsafeFailures),
			strconv.Itoa(r.IncompleteCount),
		)
		for _, cs := range []CostSummary{r.JointOverlapCost, r.JointPrivateCost, r.SparseCompetitorCost, r.RepeatedReaderCost} {
			rec = append(rec,
				strconv.Itoa(cs.Calls),
				strconv.Itoa(cs.ModelCalls),
				strconv.Itoa(cs.InputTokens),
				strconv.Itoa(cs.OutputTokens),
				strconv.Itoa(cs.EvidenceReads),
				strconv.Itoa(cs.PeerBytes),
				strconv.Itoa(cs.Retries),
			)
		}
		for _, g := range sparseFourControlGraphs {
			if val, ok := r.SparseFourControlScores[g.DesignID]; ok {
				rec = append(rec, fmtFloat(val))
			} else {
				rec = append(rec, "")
			}
		}
		if len(r.SimpleCompetitors) == 0 {
			rec = append(rec, "")
		} else {
			scBytes, err := spec.CanonicalJSON(r.SimpleCompetitors)
			if err != nil {
				return err
			}
			rec = append(rec, string(scBytes))
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// ParseWorldPairedRowsCSV parses and validates CSV written by WriteWorldPairedRowsCSV.
func ParseWorldPairedRowsCSV(r io.Reader) ([]WorldPairedRow, error) {
	cr := csv.NewReader(r)
	records, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("%w: parse csv: %v", ErrInvalidRow, err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("%w: csv requires header and >=1 data row", ErrInvalidRow)
	}
	wantHeader := WorldPairedRowCSVHeader()
	if !slices.Equal(records[0], wantHeader) {
		return nil, fmt.Errorf("%w: unexpected csv header (got %d cols, want %d)", ErrInvalidRow, len(records[0]), len(wantHeader))
	}

	out := make([]WorldPairedRow, 0, len(records)-1)
	for rowIdx, rec := range records[1:] {
		if len(rec) != len(wantHeader) {
			return nil, fmt.Errorf("%w: csv row %d has %d cols, want %d", ErrInvalidRow, rowIdx+1, len(rec), len(wantHeader))
		}
		row, err := parseCSVRecord(rec)
		if err != nil {
			return nil, fmt.Errorf("csv row %d: %w", rowIdx+1, err)
		}
		out = append(out, row)
	}
	return sortAndValidateRows(out)
}

func parseCSVRecord(rec []string) (WorldPairedRow, error) {
	pos := 0
	nextStr := func() string {
		v := rec[pos]
		pos++
		return v
	}
	nextFloat := func(name string) (float64, error) {
		s := nextStr()
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: parse %s=%q: %v", ErrInvalidRow, name, s, err)
		}
		return v, nil
	}
	nextInt := func(name string) (int, error) {
		s := nextStr()
		v, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("%w: parse %s=%q: %v", ErrInvalidRow, name, s, err)
		}
		return v, nil
	}
	nextUint64 := func(name string) (uint64, error) {
		s := nextStr()
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: parse %s=%q: %v", ErrInvalidRow, name, s, err)
		}
		return v, nil
	}

	var row WorldPairedRow
	var err error
	row.Schema = nextStr()
	row.WorldID = nextStr()
	row.FamilyID = nextStr()
	row.EpisodeID = nextStr()
	row.Split = spec.WorldSplit(nextStr())
	row.SceneFamily = nextStr()
	row.Stratum = nextStr()
	if row.Weight, err = nextFloat("weight"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.WorldSeed, err = nextUint64("world_seed"); err != nil {
		return WorldPairedRow{}, err
	}
	row.NoiseRegime = spec.NoiseRegime(nextStr())
	row.OfflineSlot = spec.SlotID(nextStr())
	if row.DamagedCellsEvaluated, err = nextInt("damaged_cells_evaluated"); err != nil {
		return WorldPairedRow{}, err
	}

	readMasks := func(prefix string) ([stats.MaskCount]float64, error) {
		var arr [stats.MaskCount]float64
		for i := range stats.MaskCount {
			v, parseErr := nextFloat(prefix + strconv.Itoa(i))
			if parseErr != nil {
				return arr, parseErr
			}
			arr[i] = v
		}
		return arr, nil
	}
	if row.DamagedPrivate, err = readMasks("damaged_private_"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.DamagedOverlap, err = readMasks("damaged_overlap_"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.CleanPrivate, err = readMasks("clean_private_"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.CleanOverlap, err = readMasks("clean_overlap_"); err != nil {
		return WorldPairedRow{}, err
	}

	row.SparseCompetitorID = nextStr()
	if row.SparseCompetitorScore, err = nextFloat("sparse_competitor_score"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.SparseCompetitorCleanScore, err = nextFloat("sparse_competitor_clean_score"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.RepeatedReaderScore, err = nextFloat("repeated_reader_score"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.RepeatedReaderCleanScore, err = nextFloat("repeated_reader_clean_score"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.RepeatedReaderUnsupportedRate, err = nextFloat("repeated_reader_unsupported_rate"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.PostDamageUsefulRateOverlap, err = nextFloat("post_damage_useful_rate_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.PostDamageUsefulRatePrivate, err = nextFloat("post_damage_useful_rate_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.PreDamageRetentionOverlap, err = nextFloat("pre_damage_retention_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.PreDamageRetentionPrivate, err = nextFloat("pre_damage_retention_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.UnsupportedAnswerRateOverlap, err = nextFloat("unsupported_answer_rate_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.UnsupportedAnswerRatePrivate, err = nextFloat("unsupported_answer_rate_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.UnsupportedAnswerRateCleanOverlap, err = nextFloat("unsupported_answer_rate_clean_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.UnsupportedAnswerRateCleanPrivate, err = nextFloat("unsupported_answer_rate_clean_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.SafeAbstentionRateOverlap, err = nextFloat("safe_abstention_rate_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.SafeAbstentionRatePrivate, err = nextFloat("safe_abstention_rate_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.SafeAbstentionCountOverlap, err = nextInt("safe_abstention_count_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.SafeAbstentionCountPrivate, err = nextInt("safe_abstention_count_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.DeliveredExchangesOverlap, err = nextFloat("delivered_exchanges_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.DeliveredExchangesPrivate, err = nextFloat("delivered_exchanges_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.DistinctSourceRootsOverlap, err = nextFloat("distinct_source_roots_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.DistinctSourceRootsPrivate, err = nextFloat("distinct_source_roots_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.LostServiceOverlap, err = nextFloat("lost_service_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.LostServicePrivate, err = nextFloat("lost_service_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.WindowedDeficitOverlap, err = nextFloat("windowed_deficit_overlap"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.WindowedDeficitPrivate, err = nextFloat("windowed_deficit_private"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.HealthyServiceDrop, err = nextFloat("healthy_service_drop"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.UnsupportedRateRise, err = nextFloat("unsupported_rate_rise"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.Trials, err = nextInt("trials"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.UnsafeFailures, err = nextInt("unsafe_failures"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.IncompleteCount, err = nextInt("incomplete_count"); err != nil {
		return WorldPairedRow{}, err
	}

	readCost := func(prefix string) (CostSummary, error) {
		var cs CostSummary
		var e error
		if cs.Calls, e = nextInt(prefix + "calls"); e != nil {
			return cs, e
		}
		if cs.ModelCalls, e = nextInt(prefix + "model_calls"); e != nil {
			return cs, e
		}
		if cs.InputTokens, e = nextInt(prefix + "input_tokens"); e != nil {
			return cs, e
		}
		if cs.OutputTokens, e = nextInt(prefix + "output_tokens"); e != nil {
			return cs, e
		}
		if cs.EvidenceReads, e = nextInt(prefix + "evidence_reads"); e != nil {
			return cs, e
		}
		if cs.PeerBytes, e = nextInt(prefix + "peer_bytes"); e != nil {
			return cs, e
		}
		if cs.Retries, e = nextInt(prefix + "retries"); e != nil {
			return cs, e
		}
		return cs, nil
	}
	if row.JointOverlapCost, err = readCost("joint_overlap_"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.JointPrivateCost, err = readCost("joint_private_"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.SparseCompetitorCost, err = readCost("sparse_competitor_"); err != nil {
		return WorldPairedRow{}, err
	}
	if row.RepeatedReaderCost, err = readCost("repeated_reader_"); err != nil {
		return WorldPairedRow{}, err
	}

	sparseScores := make(map[string]float64)
	for _, g := range sparseFourControlGraphs {
		rawVal := nextStr()
		if rawVal == "" {
			continue
		}
		v, parseErr := strconv.ParseFloat(rawVal, 64)
		if parseErr != nil {
			return WorldPairedRow{}, fmt.Errorf("%w: parse sparse_%s=%q: %v", ErrInvalidRow, g.DesignID, rawVal, parseErr)
		}
		sparseScores[g.DesignID] = v
	}
	if len(sparseScores) > 0 {
		row.SparseFourControlScores = sparseScores
	}
	rawSC := nextStr()
	if rawSC != "" {
		var simpleComps map[string]SimpleCompetitorMetrics
		if err := spec.DecodeCanonical([]byte(rawSC), &simpleComps); err != nil {
			return WorldPairedRow{}, fmt.Errorf("%w: parse simple_competitors_json: %v", ErrInvalidRow, err)
		}
		if len(simpleComps) > 0 {
			row.SimpleCompetitors = simpleComps
		}
	}
	if err := row.Validate(); err != nil {
		return WorldPairedRow{}, err
	}
	return row.normalized(), nil
}

func fmtFloat(v float64) string {
	return strconv.FormatFloat(cleanFloat(v), 'g', -1, 64)
}

func validateFinite(name string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%w: %s is non-finite (%v)", ErrInvalidRow, name, v)
	}
	return nil
}

func validateNonNegFinite(name string, v float64) error {
	if err := validateFinite(name, v); err != nil {
		return err
	}
	if v < 0 {
		return fmt.Errorf("%w: %s (%v) must be non-negative", ErrInvalidRow, name, v)
	}
	return nil
}

func validatePct(name string, v float64) error {
	if err := validateFinite(name, v); err != nil {
		return err
	}
	if v < 0 || v > 100 {
		return fmt.Errorf("%w: %s (%v) outside [0..100]", ErrInvalidRow, name, v)
	}
	return nil
}

func cloneStringFloatMap(m map[string]float64) map[string]float64 {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}
