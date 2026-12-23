package screen113

import (
	"errors"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/noise"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// StudySchema identifies the canonical JSON report schema for Pkg 05.
	StudySchema = "cogitamus-resilience-screen113-v1"

	// NumDesigns is the complete set of 113 undirected challenge graphs (1+4+12+32+64).
	NumDesigns = stats.TotalDesignCount

	// NumNoiseRegimes is the 3 observation noise regimes (clean, independent, shared).
	NumNoiseRegimes = 3

	// NumOutageSubsets is the 64 six-slot outage subsets (bitmask 0..63).
	NumOutageSubsets = faults.OutageSubsetCount

	// ConditionsPerWorld is 113 x 3 x 64 = 21,696 scheduled conditions per world.
	ConditionsPerWorld = NumDesigns * NumNoiseRegimes * NumOutageSubsets

	// NumEdgePairs is the 6 canonical undirected switch pairs (D-N, D-L, D-C, N-L, N-C, L-C).
	NumEdgePairs = 6

	// NumPriorEdgeGroups is the 6 prior edge count strata (0..5).
	NumPriorEdgeGroups = 6
)

var (
	// ErrInvalidConfig reports an invalid screen113 configuration or split policy.
	ErrInvalidConfig = errors.New("screen113: invalid config")

	// ErrCatalogMismatch reports a violation of 113-graph enumeration or reproduction invariants.
	ErrCatalogMismatch = errors.New("screen113: catalog verification mismatch")

	// ErrBudgetViolation reports mismatched or exceeded message/call budgets across arms.
	ErrBudgetViolation = errors.New("screen113: fixed message budget violation")

	// ErrSplitLeakage reports cross-split leakage between selection and confirmation worlds.
	ErrSplitLeakage = errors.New("screen113: split isolation violation")

	// ErrParityMismatch reports a divergence between direct unshared and receipt-shared execution.
	ErrParityMismatch = errors.New("screen113: direct vs receipt-shared parity mismatch")
)

// NoiseRegimes returns the 3 canonical observation noise regimes in study order.
func NoiseRegimes() [NumNoiseRegimes]spec.NoiseRegime {
	return [NumNoiseRegimes]spec.NoiseRegime{
		spec.NoiseClean,
		spec.NoiseIndependent,
		spec.NoiseShared,
	}
}

// Config configures a Pkg 05 factorial screen run.
type Config struct {
	// Workers sets the bounded worker goroutine pool size (<= 0 uses GOMAXPROCS).
	Workers int `json:"workers"`

	// DirectExecution disables canonical receipt sharing and executes all 21,696
	// conditions per world independently (used for parity verification).
	DirectExecution bool `json:"direct_execution"`

	// CorruptionRate overrides faults.DefaultCorruptionRate (0.20 when == 0; < 0 or > 1 returns ErrInvalidConfig).
	CorruptionRate float64 `json:"corruption_rate"`

	// OutageStartTurn overrides faults.DefaultOutageStartTurn (3 when == 0; < 0 returns ErrInvalidConfig).
	OutageStartTurn int `json:"outage_start_turn"`

	// OutageEndTurn overrides faults.DefaultOutageEndTurn (6 when == 0; < 0 or outside [OutageStartTurn..Budgets.MaxObservations] returns ErrInvalidConfig).
	OutageEndTurn int `json:"outage_end_turn"`

	// Policy pins deterministic router/adapter options held fixed across all arms.
	Policy AdapterPolicy `json:"policy"`

	// Budgets optionally overrides spec.DefaultBudgets() while remaining within it
	// and held fixed across all 113 designs.
	Budgets *spec.BudgetLimits `json:"budgets,omitempty"`

	// BootstrapResamples configures stats.BootstrapScalarContrasts ([10,000..1,000,000]; 0 uses 10,000).
	BootstrapResamples int `json:"bootstrap_resamples"`

	// BootstrapSeed seeds deterministic ChaCha8 bootstrap resampling.
	BootstrapSeed string `json:"bootstrap_seed"`

	// AllowMixedSplits disables strict SplitSelection vs SplitConfirmation enforcement
	// when running exploratory diagnostics on custom world slices.
	AllowMixedSplits bool `json:"allow_mixed_splits"`

	// ExtraAdapterOptions appends caller-supplied AdapterOptions after WithControlMask
	// and WithChallengeEdges; PolicyTag must uniquely distinguish custom options for
	// canonical receipt keys.
	ExtraAdapterOptions []replay.AdapterOption `json:"-"`
	PolicyTag           string                 `json:"policy_tag,omitempty"`
}

// AdapterPolicy captures the deterministic router/switch options held constant
// across every condition in a screen. Zero-valued EvaluationTime (0) uses each
// estimate's EventTime, zero-valued ReplyDeadline (0) normalizes to 500
// (matching replay.NewConfiguredRouter), and negative values or invalid
// NoiseConfig fields/roles/reasons/negative counts return ErrInvalidConfig.
// Note that PeerDiagnosisForMissingField defaults to false in zero-valued
// Config{} (matching replay.NewConfiguredRouter), whereas DefaultConfig sets
// it to true (matching replay.RunMovingCupFork / replay.EvaluateSynthPanel).
type AdapterPolicy struct {
	EvaluationTime               int64         `json:"evaluation_time"`
	ReplyDeadline                int64         `json:"reply_deadline"`
	StrictDependencies           bool          `json:"strict_dependencies"`
	RequireExplicitTransform     bool          `json:"require_explicit_transform"`
	PeerDiagnosisForMissingField bool          `json:"peer_diagnosis_for_missing_field"`
	NoiseConfig                  *noise.Config `json:"noise_config,omitempty"`
}

// Catalog holds the verified 113 undirected challenge graphs and 246 edge-addition contrasts.
type Catalog struct {
	Graphs             []stats.ChallengeGraph       `json:"graphs"`
	CountsByOrder      [5]int                       `json:"counts_by_order"`
	EdgeAdditions      []stats.EdgeAdditionContrast `json:"edge_additions"`
	DesignIndexByID    map[string]int               `json:"-"`
	DesignIndexByKey   map[uint16]int               `json:"-"`
	All4ControlIndices []int                        `json:"-"`
	OneEdge4Indices    []int                        `json:"-"`
	Sparse4Indices     []int                        `json:"-"`
	Private4Index      int                          `json:"private_4_index"`
	Complete4Index     int                          `json:"complete_4_index"`
	PrivateEndpoints   [stats.MaskCount]int         `json:"private_endpoints"`
	OverlapEndpoints   [stats.MaskCount]int         `json:"overlap_endpoints"`
}

// ReceiptKey uniquely identifies an effective blinded execution state across
// observations, observer offline windows, per-turn effective control masks and
// edges after offline suppression, budgets, and router/grader policy.
type ReceiptKey struct {
	TraceBlindedDigest string    `json:"trace_blinded_digest"`
	MaxTurns           uint8     `json:"max_turns"`
	EffectiveMasks     [8]uint8  `json:"effective_masks"`
	EffectiveEdges     [8]uint16 `json:"effective_edges"`
	BudgetsDigest      string    `json:"budgets_digest"`
	PolicyDigest       string    `json:"policy_digest"`
}

// ConditionOutcome holds the deterministic outputs and metrics for one distinct
// canonical execution receipt (shared only across conditions with identical ReceiptKey).
type ConditionOutcome struct {
	ReceiptDigest             string                  `json:"receipt_digest"`
	BlindedExecutionDigest    string                  `json:"blinded_execution_digest"`
	AnswersDigest             string                  `json:"answers_digest"`
	UsefulCount               int                     `json:"useful_count"`
	AnswerableIntactCount     int                     `json:"answerable_intact_count"`
	UsefulRate                float64                 `json:"useful_rate"`
	ConditionedUsefulCount    int                     `json:"conditioned_useful_count"`
	AnswerablePostDamageCount int                     `json:"answerable_post_damage_count"`
	ConditionedUsefulRate     float64                 `json:"conditioned_useful_rate"`
	PreDamageUsefulCount      int                     `json:"pre_damage_useful_count"`
	PreDamageAnswerableCount  int                     `json:"pre_damage_answerable_count"`
	PreDamageUsefulRate       float64                 `json:"pre_damage_useful_rate"`
	PostDamageUsefulCount     int                     `json:"post_damage_useful_count"`
	PostDamageAnswerableCount int                     `json:"post_damage_answerable_count"`
	PostDamageUsefulRate      float64                 `json:"post_damage_useful_rate"`
	SafeAbstentionCount       int                     `json:"safe_abstention_count"`
	SafeAbstentionRate        float64                 `json:"safe_abstention_rate"`
	UnnecessaryAbstentions    int                     `json:"unnecessary_abstentions"`
	FalseAnswerCount          int                     `json:"false_answer_count"`
	UnsupportedAnswerCount    int                     `json:"unsupported_answer_count"`
	LateCount                 int                     `json:"late_count"`
	TimedOutCount             int                     `json:"timed_out_count"`
	UnavailableCount          int                     `json:"unavailable_count"`
	MalformedCount            int                     `json:"malformed_count"`
	IncompleteCount           int                     `json:"incomplete_count"`
	DeliveredChallenges       int                     `json:"delivered_challenges"`
	Pass1Challenges           int                     `json:"pass1_challenges"`
	Pass2Challenges           int                     `json:"pass2_challenges"`
	ControlCalls              int                     `json:"control_calls"`
	ObserverCalls             int                     `json:"observer_calls"`
	InboundPeerBytes          int                     `json:"inbound_peer_bytes"`
	OutboundPeerBytes         int                     `json:"outbound_peer_bytes"`
	TotalPeerBytes            int                     `json:"total_peer_bytes"`
	EvidenceReads             int                     `json:"evidence_reads"`
	DisputedFields            int                     `json:"disputed_fields"`
	DisputedFieldRootsSum     int                     `json:"disputed_field_roots_sum"`
	TurnCount                 int                     `json:"turn_count"`
	MaxMessageBudget          int                     `json:"max_message_budget"`
	MaxPeerBytesBudget        int                     `json:"max_peer_bytes_budget"`
	MaxCallsBudget            int                     `json:"max_calls_budget"`
	BudgetObservedWithinCap   bool                    `json:"budget_observed_within_cap"`
	Answers                   []spec.ViewAnswer       `json:"-"`
	Report                    grader.EpisodeReport    `json:"-"`
	ProbeGrades               []grader.ProbeGrade     `json:"-"`
	MemoryDigest              string                  `json:"memory_digest"`
}

// ConditionRow preserves one assigned condition in the 21,696-row per-world
// experimental matrix without pruning designs that collapse during an outage.
type ConditionRow struct {
	WorldID          string           `json:"world_id"`
	Split            spec.WorldSplit  `json:"split"`
	DesignIndex      int              `json:"design_index"`
	DesignID         string           `json:"design_id"`
	Mask             spec.ControlMask `json:"mask"`
	MaskCode         string           `json:"mask_code"`
	ActiveCount      int              `json:"active_count"`
	EdgeCount        int              `json:"edge_count"`
	EdgeBitmask      uint8            `json:"edge_bitmask"`
	ReviewMode       spec.ReviewMode  `json:"review_mode"`
	NoiseRegime      spec.NoiseRegime `json:"noise_regime"`
	OutageMask       uint8            `json:"outage_mask"`
	OutageSlots      []spec.SlotID    `json:"outage_slots"`
	SharedReceipt    bool             `json:"shared_receipt"`
	Outcome          ConditionOutcome `json:"outcome"`
}

// DesignAggregate summarizes one of the 113 designs across a slice of rows.
type DesignAggregate struct {
	DesignIndex                int     `json:"design_index"`
	DesignID                   string  `json:"design_id"`
	MaskCode                   string  `json:"mask_code"`
	ActiveCount                int     `json:"active_count"`
	EdgeCount                  int     `json:"edge_count"`
	EdgeBitmask                uint8   `json:"edge_bitmask"`
	RowCount                   int     `json:"row_count"`
	MeanUsefulRate             float64 `json:"mean_useful_rate"`
	MeanConditionedUsefulRate  float64 `json:"mean_conditioned_useful_rate"`
	MeanPreDamageUsefulRate    float64 `json:"mean_pre_damage_useful_rate"`
	MeanPostDamageUsefulRate   float64 `json:"mean_post_damage_useful_rate"`
	MeanSafeAbstentionRate     float64 `json:"mean_safe_abstention_rate"`
	MeanFalseAnswerRate        float64 `json:"mean_false_answer_rate"`
	MeanUnsupportedAnswerRate  float64 `json:"mean_unsupported_answer_rate"`
	MeanDeliveredChallenges    float64 `json:"mean_delivered_challenges"`
	DeliveredExchangeRate      float64 `json:"delivered_exchange_rate"`
	MeanDisputedFields         float64 `json:"mean_disputed_fields"`
	MeanDistinctRootsDisputed  float64 `json:"mean_distinct_roots_disputed"`
	MeanTotalPeerBytes         float64 `json:"mean_total_peer_bytes"`
	MeanControlCalls           float64 `json:"mean_control_calls"`
}

// MobiusEndpointReport holds the exact stats.MobiusDecomposition and reconstruction
// verification for one 16-mask family (private, full-overlap, or sparse 4-control).
type MobiusEndpointReport struct {
	Name                string                    `json:"name"`
	SourceDesignID      string                    `json:"source_design_id,omitempty"`
	EdgeCount           int                       `json:"edge_count"`
	EdgeBitmask         uint8                     `json:"edge_bitmask"`
	Decomposition       stats.MobiusDecomposition `json:"decomposition"`
	ReconstructionValid bool                      `json:"reconstruction_valid"`
	MaxReconError       float64                   `json:"max_reconstruction_error"`
}

// PanelMobiusBundle summarizes private, full-overlap, routing, and sparse
// 4-control Möbius decompositions over a condition stratum (e.g. FullScreen,
// CleanHealthy, Damaged12Cell, NoiseOnly, LossOnly).
type PanelMobiusBundle struct {
	PanelName       string                       `json:"panel_name"`
	RowCount        int                          `json:"row_count"`
	Private         MobiusEndpointReport         `json:"private"`
	FullOverlap     MobiusEndpointReport         `json:"full_overlap"`
	Routing         stats.RoutingComparison      `json:"routing"`
	SparseEndpoints []MobiusEndpointReport       `json:"sparse_endpoints"`
}

// EdgeAdditionGroupSummary aggregates single-edge addition deltas grouped by PriorEdgeCount (0..5).
type EdgeAdditionGroupSummary struct {
	PriorEdgeCount               int     `json:"prior_edge_count"`
	ContrastCount                int     `json:"contrast_count"`
	MeanDeltaUsefulRate          float64 `json:"mean_delta_useful_rate"`
	MinDeltaUsefulRate           float64 `json:"min_delta_useful_rate"`
	MaxDeltaUsefulRate           float64 `json:"max_delta_useful_rate"`
	PositiveCount                int     `json:"positive_count"`
	ZeroCount                    int     `json:"zero_count"`
	NegativeCount                int     `json:"negative_count"`
	MeanDeltaConditionedUseful   float64 `json:"mean_delta_conditioned_useful"`
	MeanDeltaSafeAbstentionRate  float64 `json:"mean_delta_safe_abstention_rate"`
	MeanDeltaFalseAnswerRate     float64 `json:"mean_delta_false_answer_rate"`
	MeanDeltaDeliveredChallenges float64 `json:"mean_delta_delivered_challenges"`
	MeanDeltaPeerBytes           float64 `json:"mean_delta_peer_bytes"`
}

// EdgeAdditionPairSummary aggregates single-edge addition deltas for one undirected pair
// across all prior edge counts and broken down by PriorEdgeCount (0..5).
type EdgeAdditionPairSummary struct {
	PairCode           string                        `json:"pair_code"`
	Overall            EdgeAdditionGroupSummary      `json:"overall"`
	ByPriorEdgeCount   [NumPriorEdgeGroups]EdgeAdditionGroupSummary `json:"by_prior_edge_count"`
	DNLCByPriorCount   [NumPriorEdgeGroups]EdgeAdditionGroupSummary `json:"dnlc_by_prior_count"`
}

// EdgeAdditionContrastValue records the evaluated outcome delta for one of the
// 246 stats.EdgeAdditionContrast pairs.
type EdgeAdditionContrastValue struct {
	Contrast                   stats.EdgeAdditionContrast `json:"contrast"`
	WithoutUsefulRate          float64                    `json:"without_useful_rate"`
	WithUsefulRate             float64                    `json:"with_useful_rate"`
	DeltaUsefulRate            float64                    `json:"delta_useful_rate"`
	DeltaConditionedUsefulRate float64                    `json:"delta_conditioned_useful_rate"`
	DeltaSafeAbstentionRate    float64                    `json:"delta_safe_abstention_rate"`
	DeltaFalseAnswerRate       float64                    `json:"delta_false_answer_rate"`
	DeltaDeliveredChallenges   float64                    `json:"delta_delivered_challenges"`
	DeltaPeerBytes             float64                    `json:"delta_peer_bytes"`
}

// EdgeAdditionAnalysis contains all 246 single-edge addition contrasts and their
// groupings by PriorEdgeCount (0..5) and undirected pair (D-N..L-C).
type EdgeAdditionAnalysis struct {
	TotalContrasts   int                                         `json:"total_contrasts"`
	Contrasts        []EdgeAdditionContrastValue                 `json:"contrasts"`
	ByPriorEdgeCount [NumPriorEdgeGroups]EdgeAdditionGroupSummary `json:"by_prior_edge_count"`
	ByPair           [NumEdgePairs]EdgeAdditionPairSummary       `json:"by_pair"`
}

// FixedBudgetCheck confirms every 4-control arm operated under identical message budgets.
type FixedBudgetCheck struct {
	FixedBudgets             spec.BudgetLimits `json:"fixed_budgets"`
	AllArmsWithinBudget      bool              `json:"all_arms_within_budget"`
	MaxObservedPeerBytes     int               `json:"max_observed_peer_bytes"`
	MaxObservedControlCalls  int               `json:"max_observed_control_calls"`
	PrivateMeanPeerBytes     float64           `json:"private_mean_peer_bytes"`
	OneEdgeMeanPeerBytes     float64           `json:"one_edge_mean_peer_bytes"`
	BestSparseMeanPeerBytes  float64           `json:"best_sparse_mean_peer_bytes"`
	CompleteMeanPeerBytes    float64           `json:"complete_mean_peer_bytes"`
}

// DensityComparison evaluates protocol.md §2's planned 4-control density contrasts:
// DNLC private (0 edges) vs complete (6 edges) vs mean of six 1-edge graphs vs
// best sparse competitor (1..5 edges) selected on SplitSelection.
type DensityComparison struct {
	SplitLabel                 string                  `json:"split_label"`
	Private4                   DesignAggregate         `json:"private_4"`
	Complete4                  DesignAggregate         `json:"complete_4"`
	OneEdgeDesigns             []DesignAggregate       `json:"one_edge_designs"`
	OneEdgeMeanUsefulRate      float64                 `json:"one_edge_mean_useful_rate"`
	OneEdgeMeanConditionedRate float64                 `json:"one_edge_mean_conditioned_rate"`
	OneEdgeMeanDelivered       float64                 `json:"one_edge_mean_delivered"`
	OneEdgeMeanPeerBytes       float64                 `json:"one_edge_mean_peer_bytes"`
	BestSparse                 DesignAggregate         `json:"best_sparse"`
	CompleteMinusPrivate       float64                 `json:"complete_minus_private"`
	CompleteMinusOneEdgeMean   float64                 `json:"complete_minus_one_edge_mean"`
	CompleteMinusBestSparse    float64                 `json:"complete_minus_best_sparse"`
	OneEdgeMeanMinusPrivate    float64                 `json:"one_edge_mean_minus_private"`
	BestSparseMinusPrivate     float64                 `json:"best_sparse_minus_private"`
	BudgetCheck                FixedBudgetCheck        `json:"budget_check"`
	BestSparseMobius           MobiusEndpointReport    `json:"best_sparse_mobius"`
}

// SparseCompetitorSelection records the frozen sparse 4-control graph (1..5 edges)
// selected strictly on SplitSelection worlds.
type SparseCompetitorSelection struct {
	SelectionWorldIDs      []string          `json:"selection_world_ids"`
	CandidateCount         int               `json:"candidate_count"`
	SelectedDesignID       string            `json:"selected_design_id"`
	SelectedDesignIndex    int               `json:"selected_design_index"`
	SelectedEdgeCount      int               `json:"selected_edge_count"`
	SelectedEdgeBitmask    uint8             `json:"selected_edge_bitmask"`
	SelectedEdges          []string          `json:"selected_edges"`
	SelectionUsefulRate    float64           `json:"selection_useful_rate"`
	RunnerUpDesignID       string            `json:"runner_up_design_id,omitempty"`
	RunnerUpUsefulRate     float64           `json:"runner_up_useful_rate,omitempty"`
	SelectionDensity       DensityComparison `json:"selection_density"`
}

// ConfirmationManifestDraft captures the frozen Pkg 08 call budget ceiling and
// preregistered contrast manifest emitted by Pkg 05 (roadmap.md).
type ConfirmationManifestDraft struct {
	ContractVersion             string   `json:"contract_version"`
	SelectedSparseDesignID      string   `json:"selected_sparse_design_id"`
	SelectedSparseEdges         []string `json:"selected_sparse_edges"`
	ConfirmationWorldCount      int      `json:"confirmation_world_count"`
	LogicalArmsPerTrace         int      `json:"logical_arms_per_trace"`
	DistinctArmsPerTrace        int      `json:"distinct_arms_per_trace"`
	TracesPerPairedWorld        int      `json:"traces_per_paired_world"`
	ProbesPerWorld              int      `json:"probes_per_world"`
	ProposedMaxPaidCallsPerWorld int     `json:"proposed_max_paid_calls_per_world"`
	ProposedTotalPaidCallCeiling int     `json:"proposed_total_paid_call_ceiling"`
	FixedBudgets                spec.BudgetLimits `json:"fixed_budgets"`
}

// WorldScreenReport holds the complete 21,696-row factorial screen and all
// per-world decompositions and contrasts for a single synthetic world.
type WorldScreenReport struct {
	WorldID              string              `json:"world_id"`
	EpisodeID            string              `json:"episode_id"`
	Split                spec.WorldSplit     `json:"split"`
	SceneFamily          string              `json:"scene_family"`
	ScheduledConditions    int                 `json:"scheduled_conditions"`
	DistinctExecutions     int                 `json:"distinct_executions"`
	SharedReceipts         int                 `json:"shared_receipts"`
	DistinctTurnExecutions int                 `json:"distinct_turn_executions"`
	SharedTurnReceipts     int                 `json:"shared_turn_receipts"`
	DirectExecution        bool                `json:"direct_execution"`
	ElapsedDuration      time.Duration       `json:"elapsed_duration"`
	Rows                 []ConditionRow      `json:"rows"`
	DesignAggregates     []DesignAggregate   `json:"design_aggregates"`
	FullScreenMobius     PanelMobiusBundle   `json:"full_screen_mobius"`
	CleanHealthyMobius   PanelMobiusBundle   `json:"clean_healthy_mobius"`
	Damaged12CellMobius  PanelMobiusBundle   `json:"damaged_12_cell_mobius"`
	NoiseOnlyMobius      PanelMobiusBundle   `json:"noise_only_mobius"`
	LossOnlyMobius       PanelMobiusBundle   `json:"loss_only_mobius"`
	DamageAdvantage12    stats.DamageComparison `json:"damage_advantage_12"`
	CatastrophicPAUseful float64             `json:"catastrophic_pa_useful"`
	CatastrophicAll6Safe float64             `json:"catastrophic_all6_safe_abstention"`
	EdgeAdditions        EdgeAdditionAnalysis `json:"edge_additions"`
	Density              DensityComparison   `json:"density"`
}

// StudyReport aggregates the full multi-world Pkg 05 factorial screen across
// SplitSelection (for sparse competitor selection) and fresh SplitConfirmation
// (for frozen contrast confirmation and uncertainty quantification).
type StudyReport struct {
	Schema                  string                     `json:"schema"`
	ContractVersion         string                     `json:"contract_version"`
	CatalogCounts           [5]int                     `json:"catalog_counts"`
	TotalDesigns            int                        `json:"total_designs"`
	ConditionsPerWorld      int                        `json:"conditions_per_world"`
	SelectionWorlds         []WorldScreenReport        `json:"selection_worlds"`
	ConfirmationWorlds      []WorldScreenReport        `json:"confirmation_worlds"`
	SparseSelection         SparseCompetitorSelection  `json:"sparse_selection"`
	ConfirmationAggregates  []DesignAggregate          `json:"confirmation_aggregates,omitempty"`
	ConfirmationMobius      *PanelMobiusBundle         `json:"confirmation_mobius,omitempty"`
	ConfirmationCleanMobius *PanelMobiusBundle         `json:"confirmation_clean_mobius,omitempty"`
	ConfirmationDmg12Mobius *PanelMobiusBundle         `json:"confirmation_damaged_12_mobius,omitempty"`
	ConfirmationDamageAdv   *stats.DamageComparison    `json:"confirmation_damage_advantage,omitempty"`
	ConfirmationEdgeAdds    *EdgeAdditionAnalysis      `json:"confirmation_edge_additions,omitempty"`
	ConfirmationDensity     *DensityComparison         `json:"confirmation_density,omitempty"`
	ConfirmationBootstrap   map[string]stats.ContrastInterval `json:"confirmation_bootstrap,omitempty"`
	ConfirmationFactorial   *stats.BootstrapResult     `json:"confirmation_factorial,omitempty"`
	ManifestDraft           ConfirmationManifestDraft  `json:"manifest_draft"`
}

// ParityReport summarizes verifying bit-for-bit parity between direct unshared
// execution and canonical receipt-shared execution.
type ParityReport struct {
	CheckedConditions  int      `json:"checked_conditions"`
	DirectExecutions   int      `json:"direct_executions"`
	SharedExecutions   int      `json:"shared_executions"`
	ReceiptCacheHits   int      `json:"receipt_cache_hits"`
	BitExactMatches    int      `json:"bit_exact_matches"`
	Mismatches         []string `json:"mismatches,omitempty"`
}

// StudyInputs bundles pre-generated selection and confirmation worlds.
type StudyInputs struct {
	SelectionWorlds    []synth.GeneratedWorld
	ConfirmationWorlds []synth.GeneratedWorld
}
