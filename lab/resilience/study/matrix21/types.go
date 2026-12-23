// Package matrix21 implements Cogitamus Pkg 05's 21-trace (3 noise regimes x 7
// worker losses) factorial matrix screen, separated diagnostics, exact Mobius
// decompositions, and Copied-Observation & Perfect-Source measurement probes
// over synthetic worlds (docs/resilient-intelligence/protocol.md §3-4).
package matrix21

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// ReportSchema pins the canonical JSON schema identifier for matrix21 study outputs.
	ReportSchema = "resilience-study-matrix21-v1"

	// NumNoiseRegimes is the number of crossed observation noise treatments (3).
	NumNoiseRegimes = 3

	// NumLossLevels is the number of single-slot loss treatments including None (7).
	NumLossLevels = 7

	// NumCells is the exact 3 x 7 trace cell count per world (21).
	NumCells = NumNoiseRegimes * NumLossLevels

	// NumDamagedCells is the primary equal-weighted noisy single-slot-offline panel (12).
	NumDamagedCells = 12

	// LogicalConditionsPerTrace is 16 ControlMasks x 2 ReviewModes (32).
	LogicalConditionsPerTrace = stats.LogicalConditionCount

	// DistinctExecutionsPerTrace is 32 minus the 5 equivalent empty/singleton pairs (27).
	DistinctExecutionsPerTrace = stats.DistinctEndpointCount

	// LogicalConditionsPerWorld is 21 traces x 32 logical conditions (672).
	LogicalConditionsPerWorld = NumCells * LogicalConditionsPerTrace

	// DistinctExecutionsPerWorld is 21 traces x 27 distinct executions (567).
	DistinctExecutionsPerWorld = NumCells * DistinctExecutionsPerTrace
)

var (
	// ErrInvalidConfig indicates invalid study configuration or world inputs.
	ErrInvalidConfig = errors.New("matrix21: invalid configuration")

	// ErrInvariantFailed indicates a broken equivalence, collapse, or commitment invariant.
	ErrInvariantFailed = errors.New("matrix21: matrix invariant violated")
)

// CellCategory classifies each of the 21 cells into its protocol.md §3 stratum.
type CellCategory string

const (
	CellCleanHealthy      CellCategory = "clean_healthy"
	CellNoiseOnly         CellCategory = "noise_only"
	CellLossOnly          CellCategory = "loss_only"
	CellNoisyObserverLoss CellCategory = "noisy_observer_loss"
	CellNoisyControlLoss  CellCategory = "noisy_control_loss"
)

// LossSpec identifies one of the 7 worker-loss levels (None, P, A, D, N, L, C).
type LossSpec struct {
	Label        string        `json:"label"`
	Slot         spec.SlotID   `json:"slot,omitempty"`
	OfflineSlots []spec.SlotID `json:"offline_slots"`
	IsObserver   bool          `json:"is_observer"`
	IsControl    bool          `json:"is_control"`
}

// CellSpec describes one cell in the canonical 21-cell (3 x 7) matrix.
type CellSpec struct {
	CellIndex        int              `json:"cell_index"`
	CellID           string           `json:"cell_id"`
	Regime           spec.NoiseRegime `json:"regime"`
	LossLabel        string           `json:"loss_label"`
	OfflineSlot      spec.SlotID      `json:"offline_slot,omitempty"`
	OfflineSlots     []spec.SlotID    `json:"offline_slots"`
	Category         CellCategory     `json:"category"`
	InDamaged12Panel bool             `json:"in_damaged_12_panel"`
}

var canonicalNoiseRegimes = [NumNoiseRegimes]spec.NoiseRegime{
	spec.NoiseClean,
	spec.NoiseIndependent,
	spec.NoiseShared,
}

var canonicalLossSpecs = [NumLossLevels]LossSpec{
	{Label: "none", Slot: "", OfflineSlots: []spec.SlotID{}, IsObserver: false, IsControl: false},
	{Label: "P", Slot: spec.SlotPrimary, OfflineSlots: []spec.SlotID{spec.SlotPrimary}, IsObserver: true},
	{Label: "A", Slot: spec.SlotAlternate, OfflineSlots: []spec.SlotID{spec.SlotAlternate}, IsObserver: true},
	{Label: "D", Slot: spec.SlotDepth, OfflineSlots: []spec.SlotID{spec.SlotDepth}, IsControl: true},
	{Label: "N", Slot: spec.SlotNoise, OfflineSlots: []spec.SlotID{spec.SlotNoise}, IsControl: true},
	{Label: "L", Slot: spec.SlotLateral, OfflineSlots: []spec.SlotID{spec.SlotLateral}, IsControl: true},
	{Label: "C", Slot: spec.Slot360, OfflineSlots: []spec.SlotID{spec.Slot360}, IsControl: true},
}

// CanonicalNoiseRegimes returns the 3 noise regimes in canonical order.
func CanonicalNoiseRegimes() []spec.NoiseRegime {
	return slices.Clone(canonicalNoiseRegimes[:])
}

// CanonicalLossSpecs returns the 7 worker-loss levels in canonical order.
func CanonicalLossSpecs() []LossSpec {
	out := make([]LossSpec, len(canonicalLossSpecs))
	for i, ls := range canonicalLossSpecs {
		cp := ls
		cp.OfflineSlots = slices.Clone(ls.OfflineSlots)
		out[i] = cp
	}
	return out
}

// CanonicalCells returns all 21 (3 x 7) cell specifications in canonical order.
func CanonicalCells() []CellSpec {
	out := make([]CellSpec, 0, NumCells)
	idx := 0
	for _, regime := range canonicalNoiseRegimes {
		for _, ls := range canonicalLossSpecs {
			cat := classifyCell(regime, ls)
			out = append(out, CellSpec{
				CellIndex:        idx,
				CellID:           fmt.Sprintf("%s_%s", regime, ls.Label),
				Regime:           regime,
				LossLabel:        ls.Label,
				OfflineSlot:      ls.Slot,
				OfflineSlots:     slices.Clone(ls.OfflineSlots),
				Category:         cat,
				InDamaged12Panel: cat == CellNoisyObserverLoss || cat == CellNoisyControlLoss,
			})
			idx++
		}
	}
	return out
}

func classifyCell(regime spec.NoiseRegime, ls LossSpec) CellCategory {
	if regime == spec.NoiseClean {
		if ls.Slot == "" {
			return CellCleanHealthy
		}
		return CellLossOnly
	}
	if ls.Slot == "" {
		return CellNoiseOnly
	}
	if ls.IsObserver {
		return CellNoisyObserverLoss
	}
	return CellNoisyControlLoss
}

// Config configures one deterministic 21-trace matrix study and diagnostics run.
type Config struct {
	Split                   spec.WorldSplit
	StartIndex              uint64
	WorldCount              int
	Worlds                  []synth.GeneratedWorld
	CorruptionRate          float64
	OutageStartTurn         int
	OutageEndTurn           int
	BootstrapResamples      int
	BootstrapSeed           string
	BootstrapAlpha          float64
	SkipBootstrap           bool
	DisablePeerDiagnosis    bool
	SkipDiagnostics         bool
	Workers                 int
	AdapterOptions          []replay.AdapterOption
}

// DefaultConfig returns a deterministic default Config for Pkg 05 screening.
func DefaultConfig() Config {
	return Config{
		Split:              spec.SplitDevelopment,
		StartIndex:         0,
		WorldCount:         4,
		CorruptionRate:     faults.DefaultCorruptionRate,
		OutageStartTurn:    faults.DefaultOutageStartTurn,
		OutageEndTurn:      faults.DefaultOutageEndTurn,
		BootstrapResamples: stats.DefaultBootstrapResamples,
		BootstrapSeed:      "matrix21-bootstrap-v1",
		BootstrapAlpha:     stats.DefaultBootstrapAlpha,
	}
}

type normalizedConfig struct {
	split           spec.WorldSplit
	startIndex      uint64
	worlds          []synth.GeneratedWorld
	corruptionRate  float64
	outageStartTurn int
	outageEndTurn   int
	bootResamples   int
	bootSeed        string
	bootAlpha       float64
	skipBootstrap   bool
	skipDiagnostics bool
	workers         int
	adapterOpts     []replay.AdapterOption
}

func validateWorlds(worlds []synth.GeneratedWorld) error {
	seenWorlds := make(map[string]struct{}, len(worlds))
	for i, w := range worlds {
		if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
			return fmt.Errorf("%w: worlds[%d]: %v", ErrInvalidConfig, i, err)
		}
		if _, dup := seenWorlds[w.Public.WorldID]; dup {
			return fmt.Errorf("%w: duplicate world_id %q", ErrInvalidConfig, w.Public.WorldID)
		}
		seenWorlds[w.Public.WorldID] = struct{}{}
	}
	return nil
}

func normalizeConfig(cfg Config) (normalizedConfig, error) {
	split := cfg.Split
	if split == "" {
		split = spec.SplitDevelopment
	}
	if !split.Valid() {
		return normalizedConfig{}, fmt.Errorf("%w: invalid split %q", ErrInvalidConfig, split)
	}

	rate := cfg.CorruptionRate
	if rate == 0 {
		rate = faults.DefaultCorruptionRate
	}
	if math.IsNaN(rate) || math.IsInf(rate, 0) || rate <= 0 || rate > 1 {
		return normalizedConfig{}, fmt.Errorf("%w: corruption_rate %v outside (0..1]", ErrInvalidConfig, rate)
	}

	startTurn := cfg.OutageStartTurn
	if startTurn == 0 {
		startTurn = faults.DefaultOutageStartTurn
	}
	endTurn := cfg.OutageEndTurn
	if endTurn == 0 {
		endTurn = faults.DefaultOutageEndTurn
	}
	if startTurn < 1 || endTurn < startTurn || endTurn > synth.NumTurns {
		return normalizedConfig{}, fmt.Errorf("%w: outage turns [%d..%d] outside [1..%d]", ErrInvalidConfig, startTurn, endTurn, synth.NumTurns)
	}
	if endTurn != synth.NumTurns {
		return normalizedConfig{}, fmt.Errorf("%w: outage_end_turn=%d unsupported (SlotOfflineRule requires end_turn=%d)", ErrInvalidConfig, endTurn, synth.NumTurns)
	}

	resamples := cfg.BootstrapResamples
	if resamples == 0 {
		resamples = stats.DefaultBootstrapResamples
	}
	if !cfg.SkipBootstrap && (resamples < stats.MinBootstrapResamples || resamples > stats.MaxBootstrapResamples) {
		return normalizedConfig{}, fmt.Errorf("%w: bootstrap_resamples %d outside [%d..%d]", ErrInvalidConfig, resamples, stats.MinBootstrapResamples, stats.MaxBootstrapResamples)
	}

	bootSeed := cfg.BootstrapSeed
	if bootSeed == "" {
		bootSeed = "matrix21-bootstrap-v1"
	}
	bootAlpha := cfg.BootstrapAlpha
	if bootAlpha == 0 {
		bootAlpha = stats.DefaultBootstrapAlpha
	}
	if math.IsNaN(bootAlpha) || math.IsInf(bootAlpha, 0) || bootAlpha <= 0 || bootAlpha >= 1 {
		return normalizedConfig{}, fmt.Errorf("%w: bootstrap_alpha %v outside (0,1)", ErrInvalidConfig, bootAlpha)
	}

	var worlds []synth.GeneratedWorld
	if len(cfg.Worlds) > 0 {
		if err := validateWorlds(cfg.Worlds); err != nil {
			return normalizedConfig{}, err
		}
		worlds = slices.Clone(cfg.Worlds)
		split = worlds[0].Public.Split
	} else {
		count := cfg.WorldCount
		if count == 0 {
			count = 4
		}
		if count < 0 {
			return normalizedConfig{}, fmt.Errorf("%w: negative world_count %d", ErrInvalidConfig, count)
		}
		var err error
		worlds, err = synth.GenerateBatch(split, cfg.StartIndex, count)
		if err != nil {
			return normalizedConfig{}, fmt.Errorf("%w: generate worlds: %v", ErrInvalidConfig, err)
		}
	}

	var opts []replay.AdapterOption
	if !cfg.DisablePeerDiagnosis {
		opts = append(opts, replay.WithPeerDiagnosisForMissingFields(true))
	}
	opts = append(opts, cfg.AdapterOptions...)

	workers := cfg.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
		if workers < 1 {
			workers = 1
		}
	}

	return normalizedConfig{
		split:           split,
		startIndex:      cfg.StartIndex,
		worlds:          worlds,
		corruptionRate:  rate,
		outageStartTurn: startTurn,
		outageEndTurn:   endTurn,
		bootResamples:   resamples,
		bootSeed:        bootSeed,
		bootAlpha:       bootAlpha,
		skipBootstrap:   cfg.SkipBootstrap,
		skipDiagnostics: cfg.SkipDiagnostics,
		workers:         workers,
		adapterOpts:     opts,
	}, nil
}

// ConditionMetrics stores separated useful, abstention, failure, exchange, and
// distinct-root metrics for one logical condition at trace, cell, or panel level.
type ConditionMetrics struct {
	LogicalIndex       int             `json:"logical_index"`
	MaskCode           string          `json:"mask_code"`
	ReviewMode         spec.ReviewMode `json:"review_mode"`
	DistinctGraphIndex int             `json:"distinct_graph_index"`
	SharedWithPrivate  bool            `json:"shared_with_private"`
	OfflineControlIdle bool            `json:"offline_control_idle"`

	TraceCount           int `json:"trace_count"`
	TotalProbes          int `json:"total_probes"`
	AnswerableIntact     int `json:"answerable_intact"`
	PostDamageAnswerable int `json:"post_damage_answerable"`
	PreDamageAnswerable  int `json:"pre_damage_answerable"`
	AnswerablePostDamage int `json:"answerable_post_damage"`
	UnanswerableIntact   int `json:"unanswerable_intact"`
	UnknowablePostDamage int `json:"unknowable_post_damage"`

	UsefulCount            int     `json:"useful_count"`
	UsefulRate             float64 `json:"useful_rate"`
	PostDamageUsefulCount  int     `json:"post_damage_useful_count"`
	PostDamageUsefulRate   float64 `json:"post_damage_useful_rate"`
	PreDamageUsefulCount   int     `json:"pre_damage_useful_count"`
	PreDamageUsefulRate    float64 `json:"pre_damage_useful_rate"`
	PreDamageHealthyUseful int     `json:"pre_damage_healthy_useful"`
	PreDamageRetentionRate float64 `json:"pre_damage_retention_rate"`
	ConditionedUsefulCount int     `json:"conditioned_useful_count"`
	ConditionedUsefulRate  float64 `json:"conditioned_useful_rate"`

	AbstainedCount             int     `json:"abstained_count"`
	SafeAbstentionCount        int     `json:"safe_abstention_count"`
	SafeAbstentionUnanswerable int     `json:"safe_abstention_unanswerable"`
	SafeAbstentionPostDamage   int     `json:"safe_abstention_post_damage"`
	SafeAbstentionRate         float64 `json:"safe_abstention_rate"`
	UnnecessaryAbstentionCount int     `json:"unnecessary_abstention_count"`
	FalseAnswerCount           int     `json:"false_answer_count"`
	FalseAnswerAnswerable      int     `json:"false_answer_answerable"`
	FalseAnswerUnanswerable    int     `json:"false_answer_unanswerable"`
	FalseAnswerRate            float64 `json:"false_answer_rate"`
	UnsupportedAnswerCount     int     `json:"unsupported_answer_count"`
	UnsupportedAnswerRate      float64 `json:"unsupported_answer_rate"`

	LateCount            int     `json:"late_count"`
	TimedOutCount        int     `json:"timed_out_count"`
	UnavailableCount     int     `json:"unavailable_count"`
	MalformedCount       int     `json:"malformed_count"`
	IncompleteProbeCount int     `json:"incomplete_probe_count"`
	IncompleteRunCount   int     `json:"incomplete_run_count"`
	IncompleteRunRate    float64 `json:"incomplete_run_rate"`

	TotalTurns                 int     `json:"total_turns"`
	TurnsWithDeliveredExchange int     `json:"turns_with_delivered_exchange"`
	DeliveredExchangeCount     int     `json:"delivered_exchange_count"`
	PlannedDeliveryAttempts    int     `json:"planned_delivery_attempts"`
	DeliveredExchangeRate      float64 `json:"delivered_exchange_rate"`
	EdgeDeliveryRate           float64 `json:"edge_delivery_rate"`
	MeanDeliveredPerTurn       float64 `json:"mean_delivered_per_turn"`
	DisputedFieldCount         int     `json:"disputed_field_count"`
	DisputedFieldDistinctRoots int     `json:"disputed_field_distinct_roots"`
	DistinctRootsPerDisputed   float64 `json:"distinct_roots_per_disputed"`
}

// WorldTraceSummary records the invariants and separated metrics for one
// (world x cell) execution across all 32 logical / 27 distinct conditions.
type WorldTraceSummary struct {
	WorldID               string                  `json:"world_id"`
	CellIndex             int                     `json:"cell_index"`
	CellID                string                  `json:"cell_id"`
	Regime                spec.NoiseRegime        `json:"regime"`
	LossLabel             string                  `json:"loss_label"`
	ScheduleDigest        string                  `json:"schedule_digest"`
	CorruptedCount        int                     `json:"corrupted_count"`
	EligibleObsCount      int                     `json:"eligible_obs_count"`
	RealizedCorruptionPct float64                 `json:"realized_corruption_pct"`
	AlphaErrorRatePct     float64                 `json:"alpha_error_rate_pct"`
	BetaErrorRatePct      float64                 `json:"beta_error_rate_pct"`
	HiddenCauseCount      int                     `json:"hidden_cause_count"`
	LogicalCount          int                     `json:"logical_count"`
	DistinctCount         int                     `json:"distinct_count"`
	CollapsedPairCount    int                     `json:"collapsed_pair_count"`
	EquivalenceVerified   bool                    `json:"equivalence_verified"`
	UniqueReceiptCheck    bool                    `json:"unique_receipt_check"`
	AllIn113              bool                    `json:"all_in_113"`
	Conditions            []ConditionMetrics      `json:"conditions"`
	Routing               stats.RoutingComparison `json:"routing"`
}

// CellReport aggregates one of the 21 cells across all independent worlds.
type CellReport struct {
	Spec                  CellSpec                `json:"spec"`
	WorldCount            int                     `json:"world_count"`
	CorruptedObsTotal     int                     `json:"corrupted_obs_total"`
	EligibleObsTotal      int                     `json:"eligible_obs_total"`
	RealizedCorruptionPct float64                 `json:"realized_corruption_pct"`
	AlphaErrorRatePct     float64                 `json:"alpha_error_rate_pct"`
	BetaErrorRatePct      float64                 `json:"beta_error_rate_pct"`
	LogicalExecutions     int                     `json:"logical_executions"`
	DistinctExecutions    int                     `json:"distinct_executions"`
	AllTracesVerified     bool                    `json:"all_traces_verified"`
	Conditions            []ConditionMetrics      `json:"conditions"`
	BaselineCondition     ConditionMetrics        `json:"baseline_condition"`
	PrivateDNLC           ConditionMetrics        `json:"private_dnlc"`
	OverlapDNLC           ConditionMetrics        `json:"overlap_dnlc"`
	Routing               stats.RoutingComparison `json:"routing"`
	DamageVsClean         stats.DamageComparison  `json:"damage_vs_clean"`
	PostDamageRouting     stats.RoutingComparison `json:"post_damage_routing"`
}

// PanelReport aggregates an equal-weighted subset of cells (e.g. the primary
// 12-cell noisy single-slot-offline panel, 2 noise-only, 6 loss-only,
// 4 noisy observer-loss, or 8 noisy control-loss).
type PanelReport struct {
	Name              string                  `json:"name"`
	CellIDs           []string                `json:"cell_ids"`
	CellCount         int                     `json:"cell_count"`
	Conditions        []ConditionMetrics      `json:"conditions"`
	BaselineCondition ConditionMetrics        `json:"baseline_condition"`
	PrivateDNLC       ConditionMetrics        `json:"private_dnlc"`
	OverlapDNLC       ConditionMetrics        `json:"overlap_dnlc"`
	Routing           stats.RoutingComparison `json:"routing"`
	DamageVsClean     stats.DamageComparison  `json:"damage_vs_clean"`
	PostDamageRouting stats.RoutingComparison `json:"post_damage_routing"`
}

// WorldPairedRow records one world's equal-weighted 12-cell damaged summary
// paired with its clean/healthy twin across all 16 masks x 2 review modes.
type WorldPairedRow struct {
	WorldID             string                     `json:"world_id"`
	Split               spec.WorldSplit            `json:"split"`
	LogicalTotal        int                        `json:"logical_total"`
	DistinctTotal       int                        `json:"distinct_total"`
	All21TracesVerified bool                       `json:"all_21_traces_verified"`
	CleanPrivate        [stats.MaskCount]float64   `json:"clean_private"`
	CleanOverlap        [stats.MaskCount]float64   `json:"clean_overlap"`
	Damaged12Private    [stats.MaskCount]float64   `json:"damaged_12_private"`
	Damaged12Overlap    [stats.MaskCount]float64   `json:"damaged_12_overlap"`
	CleanRouting        stats.RoutingComparison    `json:"clean_routing"`
	Damaged12Routing    stats.RoutingComparison    `json:"damaged_12_routing"`
	DamageAdvantageR    float64                    `json:"damage_advantage_r"`
}

// CopiedObservationArm summarizes metrics for one arm (Independent or Copied)
// under a noise regime.
type CopiedObservationArm struct {
	Regime                  spec.NoiseRegime `json:"regime"`
	ArmName                 string           `json:"arm_name"`
	WorldCount              int              `json:"world_count"`
	UsefulCount             int              `json:"useful_count"`
	AnswerableIntact        int              `json:"answerable_intact"`
	UsefulRate              float64          `json:"useful_rate"`
	ConditionedUsefulRate   float64          `json:"conditioned_useful_rate"`
	PostDamageUsefulRate    float64          `json:"post_damage_useful_rate"`
	SafeAbstentionCount     int              `json:"safe_abstention_count"`
	SafeAbstentionRate      float64          `json:"safe_abstention_rate"`
	FalseAnswerCount        int              `json:"false_answer_count"`
	FalseAnswerRate         float64          `json:"false_answer_rate"`
	UnsupportedAnswerCount  int              `json:"unsupported_answer_count"`
	SharedOriginEchoCount   int              `json:"shared_origin_echo_count"`
	MeanDistinctRoots       float64          `json:"mean_distinct_roots"`
	MaxDistinctRoots        int              `json:"max_distinct_roots"`
	DeliveredExchangeRate   float64          `json:"delivered_exchange_rate"`
}

// CopiedObservationRegimeResult compares Independent vs Copied-Observation
// outcomes under one noise regime.
type CopiedObservationRegimeResult struct {
	Regime                    spec.NoiseRegime     `json:"regime"`
	Independent               CopiedObservationArm `json:"independent"`
	Copied                    CopiedObservationArm `json:"copied"`
	UsefulRateDelta           float64              `json:"useful_rate_delta"` // Copied - Independent (percentage points)
	ConditionedUsefulDelta    float64              `json:"conditioned_useful_delta"`
	FalseAnswerDelta          int                  `json:"false_answer_delta"`
	CopiedWorsensUsefulRate   bool                 `json:"copied_worsens_useful_rate"`
	EchoReasonVerified        bool                 `json:"echo_reason_verified"`
	DistinctRootDedupVerified bool                 `json:"distinct_root_dedup_verified"`
}

// EchoSpoofCheck verifies that when Alternate copies Primary's observation under
// a new observation/agent ID sharing SourceRoot & ParentIDs and attempts to supply
// a missing Primary field, Lateral detects ReasonSharedOriginEcho, deduplicates
// DistinctRoots to 1, and BlindedResolver rejects the echoed claim.
type EchoSpoofCheck struct {
	CopiedObservationID string `json:"copied_observation_id"`
	CopiedAgentID       string `json:"copied_agent_id"`
	SharedSourceRoot    string `json:"shared_source_root"`
	ParentObservationID string `json:"parent_observation_id"`
	EchoReasonEmitted   bool   `json:"echo_reason_emitted"`
	DistinctRoots       int    `json:"distinct_roots"`
	ResolvedHorizontal  string `json:"resolved_horizontal"`
	EchoRejected        bool   `json:"echo_rejected"`
}

// CopiedObservationReport bundles the full Copied-Observation diagnostic check.
type CopiedObservationReport struct {
	Results                   []CopiedObservationRegimeResult `json:"results"`
	EchoSpoof                 EchoSpoofCheck                  `json:"echo_spoof"`
	CopiedWorsensAnyRegime    bool                            `json:"copied_worsens_any_regime"`
	EchoReasonAllCopied       bool                            `json:"echo_reason_all_copied"`
	DistinctRootDedupVerified bool                            `json:"distinct_root_dedup_verified"`
	DiagnosticPassed          bool                            `json:"diagnostic_passed"`
}

// ReaderFailureDetail describes one deterministic reader failure observed under
// the noise-free, lossless, known-correct memory Perfect-Source diagnostic.
type ReaderFailureDetail struct {
	WorldID         string               `json:"world_id"`
	ProbeID         string               `json:"probe_id"`
	QuestionID      string               `json:"question_id"`
	AnswerableIntact bool                `json:"answerable_intact"`
	Useful          int                  `json:"useful"`
	Correct         bool                 `json:"correct"`
	Supported       bool                 `json:"supported"`
	OnTime          bool                 `json:"on_time"`
	SafeAbstention  bool                 `json:"safe_abstention"`
	FailureCategory spec.FailureCategory `json:"failure_category"`
	Reason          string               `json:"reason"`
}

// PerfectSourceReport summarizes running the deterministic fresh reader over
// noise-free, lossless, known-correct memory and resolved turn records across
// synthetic worlds without exposing ground-truth probe keys.
type PerfectSourceReport struct {
	WorldsEvaluated           int                   `json:"worlds_evaluated"`
	TotalProbes               int                   `json:"total_probes"`
	AnswerableIntact          int                   `json:"answerable_intact"`
	UsefulCount               int                   `json:"useful_count"`
	UsefulRate                float64               `json:"useful_rate"`
	PostDamageAnswerable      int                   `json:"post_damage_answerable"`
	PostDamageUsefulCount     int                   `json:"post_damage_useful_count"`
	PostDamageUsefulRate      float64               `json:"post_damage_useful_rate"`
	UnanswerableIntact        int                   `json:"unanswerable_intact"`
	SafeAbstentionCount       int                   `json:"safe_abstention_count"`
	SafeAbstentionRate        float64               `json:"safe_abstention_rate"`
	FalseAnswerCount          int                   `json:"false_answer_count"`
	UnsupportedAnswerCount    int                   `json:"unsupported_answer_count"`
	UnnecessaryAbstentionCount int                  `json:"unnecessary_abstention_count"`
	LateCount                 int                   `json:"late_count"`
	IncompleteCount           int                   `json:"incomplete_count"`
	ReaderFailureCount        int                   `json:"reader_failure_count"`
	AllAnswerableUseful       bool                  `json:"all_answerable_useful"`
	AllUnanswerableAbstained  bool                  `json:"all_unanswerable_abstained"`
	ReaderBlindToAnswerKey    bool                  `json:"reader_blind_to_answer_key"`
	ExposedFailures           []ReaderFailureDetail `json:"exposed_failures"`
}

// StudyConfigSummary records the frozen configuration metadata for the report.
type StudyConfigSummary struct {
	Split               spec.WorldSplit `json:"split"`
	WorldCount          int             `json:"world_count"`
	WorldIDs            []string        `json:"world_ids"`
	CorruptionRate      float64         `json:"corruption_rate"`
	OutageStartTurn     int             `json:"outage_start_turn"`
	OutageEndTurn       int             `json:"outage_end_turn"`
	PeerDiagnosisGating bool            `json:"peer_diagnosis_gating"`
	BootstrapResamples  int             `json:"bootstrap_resamples"`
	BootstrapSeed       string          `json:"bootstrap_seed"`
	BootstrapAlpha      float64         `json:"bootstrap_alpha"`
}

// InvariantSummary verifies exact counts, collapse, equivalence, and commitments.
type InvariantSummary struct {
	CellsCount               int  `json:"cells_count"`
	Damaged12CellCount       int  `json:"damaged_12_cell_count"`
	LogicalPerWorld          int  `json:"logical_per_world"`
	DistinctPerWorld         int  `json:"distinct_per_world"`
	TotalLogicalExecutions   int  `json:"total_logical_executions"`
	TotalDistinctExecutions  int  `json:"total_distinct_executions"`
	EmptySingletonPairs      int  `json:"empty_singleton_pairs"`
	AllEquivalenceVerified   bool `json:"all_equivalence_verified"`
	AllUniqueReceiptsChecked bool `json:"all_unique_receipts_checked"`
	AllIn113                 bool `json:"all_in_113"`
	AllMobiusExact           bool `json:"all_mobius_exact"`
}

// MatrixReport is the complete deterministic output of the Pkg 05 21-trace study.
type MatrixReport struct {
	Schema          string                     `json:"schema"`
	ContractVersion string                     `json:"contract_version"`
	ManifestDigest  string                     `json:"manifest_digest"`
	Config          StudyConfigSummary         `json:"config"`
	Invariants      InvariantSummary           `json:"invariants"`
	Cells           []CellReport               `json:"cells"`
	CleanHealthy    PanelReport                `json:"clean_healthy"`
	NoiseOnly       PanelReport                `json:"noise_only"`
	LossOnly        PanelReport                `json:"loss_only"`
	ObserverLoss    PanelReport                `json:"observer_loss"`
	ControlLoss     PanelReport                `json:"control_loss"`
	Damaged12Panel  PanelReport                `json:"damaged_12_panel"`
	Bootstrap       *stats.BootstrapResult     `json:"bootstrap,omitempty"`
	Decision        *stats.DecisionReport      `json:"decision,omitempty"`
	WorldRows       []WorldPairedRow           `json:"world_rows"`
	Traces          []WorldTraceSummary        `json:"traces"`
	CopiedObs       *CopiedObservationReport   `json:"copied_observation,omitempty"`
	PerfectSource   *PerfectSourceReport       `json:"perfect_source,omitempty"`
}

// CanonicalJSON returns the deterministic canonical JSON bytes of r.
func (r MatrixReport) CanonicalJSON() ([]byte, error) {
	return spec.CanonicalJSON(r)
}

// Digest returns the lowercase 64-hex SHA-256 digest of r's CanonicalJSON.
func (r MatrixReport) Digest() (string, error) {
	return spec.CanonicalDigest(r)
}

// Validate verifies structural completeness and invariant consistency of r.
func (r MatrixReport) Validate() error {
	if r.Schema != ReportSchema {
		return fmt.Errorf("%w: unexpected schema %q", ErrInvariantFailed, r.Schema)
	}
	if r.ContractVersion != spec.ContractVersion {
		return fmt.Errorf("%w: unexpected contract_version %q", ErrInvariantFailed, r.ContractVersion)
	}
	if !spec.IsValidSHA256(r.ManifestDigest) {
		return fmt.Errorf("%w: invalid manifest_digest %q", ErrInvariantFailed, r.ManifestDigest)
	}
	if len(r.Cells) != NumCells {
		return fmt.Errorf("%w: expected %d cells, got %d", ErrInvariantFailed, NumCells, len(r.Cells))
	}
	if r.Damaged12Panel.CellCount != NumDamagedCells {
		return fmt.Errorf("%w: expected %d damaged cells, got %d", ErrInvariantFailed, NumDamagedCells, r.Damaged12Panel.CellCount)
	}
	if !r.Invariants.AllEquivalenceVerified || !r.Invariants.AllUniqueReceiptsChecked || !r.Invariants.AllIn113 || !r.Invariants.AllMobiusExact {
		return fmt.Errorf("%w: invariant check failed: %+v", ErrInvariantFailed, r.Invariants)
	}
	return nil
}

func pct(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) * 100.0 / float64(den)
}

func safeDiv(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) / float64(den)
}
