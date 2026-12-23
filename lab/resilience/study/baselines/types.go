package baselines

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ErrInvalidConfig reports an invalid StudyConfig or baseline configuration.
var ErrInvalidConfig = errors.New("baselines: invalid config")

const (
	// SchemaVersion pins the canonical JSON report schema for Pkg 05 baselines.
	SchemaVersion = "resilience-baselines-v1"

	// DefaultModelMix identifies the matched baseline observer/reader/control mix.
	DefaultModelMix = "qwen3-vl:2b-instruct+gpt-6-luna+deterministic-reference"

	// DefaultBaselineDomainKey is the default ChaCha8 domain separation key.
	DefaultBaselineDomainKey = "cogitamus-resilience-baselines-v1"
)

// AccountingLedger records full resource and budget consumption for one arm
// or aggregated baseline comparison.
type AccountingLedger struct {
	ObserverCalls      int   `json:"observer_calls"`
	ControlCalls       int   `json:"control_calls"`
	ReaderCalls        int   `json:"reader_calls"`
	EnsembleVoteCalls  int   `json:"ensemble_vote_calls"`
	TotalCalls         int   `json:"total_calls"`
	InputTokens        int   `json:"input_tokens"`
	OutputTokens       int   `json:"output_tokens"`
	TotalTokens        int   `json:"total_tokens"`
	EvidenceReads      int   `json:"evidence_reads"`
	RetrievedBytes     int   `json:"retrieved_bytes"`
	InboundPeerBytes   int   `json:"inbound_peer_bytes"`
	OutboundPeerBytes  int   `json:"outbound_peer_bytes"`
	PeerBytes          int   `json:"peer_bytes"`
	PlaceboBytes       int   `json:"placebo_bytes"`
	PlaceboMessages    int   `json:"placebo_messages"`
	SerializationBytes int   `json:"serialization_bytes"`
	QueuedMessages     int   `json:"queued_messages"`
	LogicalTicks       int64 `json:"logical_ticks"`
	SimulatedWallMS    int64 `json:"simulated_wall_ms"`
}

// Finalize reconciles derived total counters cleanly.
func (l AccountingLedger) Finalize() AccountingLedger {
	l.TotalCalls = l.ObserverCalls + l.ControlCalls + l.ReaderCalls + l.EnsembleVoteCalls
	l.TotalTokens = l.InputTokens + l.OutputTokens
	if l.PeerBytes == 0 && (l.InboundPeerBytes > 0 || l.OutboundPeerBytes > 0) {
		l.PeerBytes = l.InboundPeerBytes + l.OutboundPeerBytes
	}
	return l
}

// Add sums other into l component-wise.
func (l AccountingLedger) Add(other AccountingLedger) AccountingLedger {
	out := AccountingLedger{
		ObserverCalls:      l.ObserverCalls + other.ObserverCalls,
		ControlCalls:       l.ControlCalls + other.ControlCalls,
		ReaderCalls:        l.ReaderCalls + other.ReaderCalls,
		EnsembleVoteCalls:  l.EnsembleVoteCalls + other.EnsembleVoteCalls,
		InputTokens:        l.InputTokens + other.InputTokens,
		OutputTokens:       l.OutputTokens + other.OutputTokens,
		EvidenceReads:      l.EvidenceReads + other.EvidenceReads,
		RetrievedBytes:     l.RetrievedBytes + other.RetrievedBytes,
		InboundPeerBytes:   l.InboundPeerBytes + other.InboundPeerBytes,
		OutboundPeerBytes:  l.OutboundPeerBytes + other.OutboundPeerBytes,
		PeerBytes:          l.PeerBytes + other.PeerBytes,
		PlaceboBytes:       l.PlaceboBytes + other.PlaceboBytes,
		PlaceboMessages:    l.PlaceboMessages + other.PlaceboMessages,
		SerializationBytes: l.SerializationBytes + other.SerializationBytes,
		QueuedMessages:     l.QueuedMessages + other.QueuedMessages,
		LogicalTicks:       l.LogicalTicks + other.LogicalTicks,
		SimulatedWallMS:    l.SimulatedWallMS + other.SimulatedWallMS,
	}
	return out.Finalize()
}

// CostBudget captures the hard budget envelope allocated to a spend-the-savings
// or placebo arm, derived from a reference joint DNLC execution.
type CostBudget struct {
	MaxCalls        int   `json:"max_calls"`
	MaxInputTokens  int   `json:"max_input_tokens"`
	MaxOutputTokens int   `json:"max_output_tokens"`
	MaxTotalTokens  int   `json:"max_total_tokens"`
	MaxPeerBytes    int   `json:"max_peer_bytes"`
	MaxDeadlineMS   int64 `json:"max_deadline_ms"`
}

// Within checks whether ledger stays within all positive caps in b.
func (b CostBudget) Within(ledger AccountingLedger) error {
	l := ledger.Finalize()
	if b.MaxCalls > 0 && l.TotalCalls > b.MaxCalls {
		return fmt.Errorf("%w: total calls %d > budget %d", spec.ErrBudgetExceeded, l.TotalCalls, b.MaxCalls)
	}
	if b.MaxInputTokens > 0 && l.InputTokens > b.MaxInputTokens {
		return fmt.Errorf("%w: input tokens %d > budget %d", spec.ErrBudgetExceeded, l.InputTokens, b.MaxInputTokens)
	}
	if b.MaxOutputTokens > 0 && l.OutputTokens > b.MaxOutputTokens {
		return fmt.Errorf("%w: output tokens %d > budget %d", spec.ErrBudgetExceeded, l.OutputTokens, b.MaxOutputTokens)
	}
	if b.MaxTotalTokens > 0 && l.TotalTokens > b.MaxTotalTokens {
		return fmt.Errorf("%w: total tokens %d > budget %d", spec.ErrBudgetExceeded, l.TotalTokens, b.MaxTotalTokens)
	}
	if b.MaxPeerBytes > 0 && l.PeerBytes > b.MaxPeerBytes {
		return fmt.Errorf("%w: peer bytes %d > budget %d", spec.ErrBudgetExceeded, l.PeerBytes, b.MaxPeerBytes)
	}
	return nil
}

// AggregateMetrics summarizes grader outcomes across one or more worlds.
type AggregateMetrics struct {
	WorldCount                 int     `json:"world_count"`
	TotalProbes                int     `json:"total_probes"`
	AnswerableIntactCount      int     `json:"answerable_intact_count"`
	UsefulCount                int     `json:"useful_count"`
	UsefulRate                 float64 `json:"useful_rate"`
	PooledUsefulRate           float64 `json:"pooled_useful_rate"`
	AnswerablePostDamageCount  int     `json:"answerable_post_damage_count"`
	ConditionedUsefulCount     int     `json:"conditioned_useful_count"`
	ConditionedUsefulRate      float64 `json:"conditioned_useful_rate"`
	PreDamageAnswerableCount   int     `json:"pre_damage_answerable_count"`
	PreDamageUsefulCount       int     `json:"pre_damage_useful_count"`
	PreDamageUsefulRate        float64 `json:"pre_damage_useful_rate"`
	PostDamageAnswerableCount  int     `json:"post_damage_answerable_count"`
	PostDamageUsefulCount      int     `json:"post_damage_useful_count"`
	PostDamageUsefulRate       float64 `json:"post_damage_useful_rate"`
	UnanswerableIntactCount    int     `json:"unanswerable_intact_count"`
	UnknowablePostDamageCount  int     `json:"unknowable_post_damage_count"`
	AbstainedCount             int     `json:"abstained_count"`
	SafeAbstentionCount        int     `json:"safe_abstention_count"`
	SafeAbstentionUnanswerable int     `json:"safe_abstention_unanswerable"`
	SafeAbstentionPostDamage   int     `json:"safe_abstention_post_damage"`
	SafeAbstentionRate         float64 `json:"safe_abstention_rate"`
	UnnecessaryAbstentionCount int     `json:"unnecessary_abstention_count"`
	FalseAnswerCount           int     `json:"false_answer_count"`
	FalseAnswerUnanswerable    int     `json:"false_answer_unanswerable"`
	FalseAnswerAnswerable      int     `json:"false_answer_answerable"`
	UnsupportedAnswerCount     int     `json:"unsupported_answer_count"`
	LateCount                  int     `json:"late_count"`
	TimedOutCount              int     `json:"timed_out_count"`
	UnavailableCount           int     `json:"unavailable_count"`
	MalformedCount             int     `json:"malformed_count"`
}

// AggregateEpisodeReports aggregates EpisodeReports weighting independent
// worlds equally for UsefulRate/ConditionedUsefulRate/SafeAbstentionRate while
// accumulating exact probe counts.
func AggregateEpisodeReports(reports []grader.EpisodeReport) AggregateMetrics {
	out := AggregateMetrics{
		WorldCount: len(reports),
	}
	if len(reports) == 0 {
		return out
	}
	var sumUseful, sumCond, sumPre, sumPost, sumSafe float64
	var condWorlds, preWorlds, postWorlds, safeWorlds int
	for _, r := range reports {
		out.TotalProbes += r.TotalProbes
		out.AnswerableIntactCount += r.AnswerableIntactCount
		out.UsefulCount += r.UsefulCount
		sumUseful += r.UsefulRate

		out.AnswerablePostDamageCount += r.AnswerablePostDamageCount
		out.ConditionedUsefulCount += r.ConditionedUsefulCount
		if r.AnswerablePostDamageCount > 0 {
			sumCond += r.ConditionedUsefulRate
			condWorlds++
		}

		out.PreDamageAnswerableCount += r.PreDamageAnswerableCount
		out.PreDamageUsefulCount += r.PreDamageUsefulCount
		if r.PreDamageAnswerableCount > 0 {
			sumPre += r.PreDamageUsefulRate
			preWorlds++
		}

		out.PostDamageAnswerableCount += r.PostDamageAnswerableCount
		out.PostDamageUsefulCount += r.PostDamageUsefulCount
		if r.PostDamageAnswerableCount > 0 {
			sumPost += r.PostDamageUsefulRate
			postWorlds++
		}

		out.UnanswerableIntactCount += r.UnanswerableIntactCount
		out.UnknowablePostDamageCount += r.UnknowablePostDamageCount
		out.AbstainedCount += r.AbstainedCount
		out.SafeAbstentionCount += r.SafeAbstentionCount
		out.SafeAbstentionUnanswerable += r.SafeAbstentionUnanswerable
		out.SafeAbstentionPostDamage += r.SafeAbstentionPostDamage
		if r.UnanswerableIntactCount+r.UnknowablePostDamageCount > 0 {
			sumSafe += r.SafeAbstentionRate
			safeWorlds++
		}

		out.UnnecessaryAbstentionCount += r.UnnecessaryAbstentionCount
		out.FalseAnswerCount += r.FalseAnswerCount
		out.FalseAnswerUnanswerable += r.FalseAnswerUnanswerable
		out.FalseAnswerAnswerable += r.FalseAnswerAnswerable
		out.UnsupportedAnswerCount += r.UnsupportedAnswerCount
		out.LateCount += r.LateCount
		out.TimedOutCount += r.TimedOutCount
		out.UnavailableCount += r.UnavailableCount
		out.MalformedCount += r.MalformedCount
	}
	out.UsefulRate = sumUseful / float64(len(reports))
	out.PooledUsefulRate = pct(out.UsefulCount, out.AnswerableIntactCount)
	if condWorlds > 0 {
		out.ConditionedUsefulRate = sumCond / float64(condWorlds)
	}
	if preWorlds > 0 {
		out.PreDamageUsefulRate = sumPre / float64(preWorlds)
	}
	if postWorlds > 0 {
		out.PostDamageUsefulRate = sumPost / float64(postWorlds)
	}
	if safeWorlds > 0 {
		out.SafeAbstentionRate = sumSafe / float64(safeWorlds)
	}
	return out
}

// ArmResult bundles the evaluated metrics, per-world reports, resource
// consumption, budget compliance, and provenance flags for a single baseline arm.
type ArmResult struct {
	ArmID                   string                 `json:"arm_id"`
	ArmName                 string                 `json:"arm_name"`
	Category                string                 `json:"category"`
	Description             string                 `json:"description"`
	DiagnosticOnly          bool                   `json:"diagnostic_only"`
	ModelMix                string                 `json:"model_mix"`
	StrongerModelComparison bool                   `json:"stronger_model_comparison,omitempty"`
	StrongerModelLabel      string                 `json:"stronger_model_label,omitempty"`
	Metrics                 AggregateMetrics       `json:"metrics"`
	WorldReports            []grader.EpisodeReport `json:"world_reports,omitempty"`
	Cost                    AccountingLedger       `json:"cost"`
	Budget                  *CostBudget            `json:"budget,omitempty"`
	WithinBudget            bool                   `json:"within_budget"`
	Metadata                map[string]string      `json:"metadata,omitempty"`
}

// StudyConfig configures running all four protocol.md §2 Additional Baselines.
type StudyConfig struct {
	Split              spec.WorldSplit  `json:"split"`
	WorldCount         int              `json:"world_count"`
	StartIndex         uint64           `json:"start_index"`
	NoiseRegime        spec.NoiseRegime `json:"noise_regime"`
	OfflineSlots       []spec.SlotID    `json:"offline_slots"`
	CorruptionRate     float64          `json:"corruption_rate"`
	SynthKey           []byte           `json:"-"`
	ProbeSeed          string           `json:"probe_seed"`
	HistoricalDir      string           `json:"historical_dir,omitempty"`
	FixturePath        string           `json:"fixture_path,omitempty"`
	EnsembleReplicates int              `json:"ensemble_replicates"`
	IncludeStrongerArm bool             `json:"include_stronger_arm"`
	StrongerModelLabel string           `json:"stronger_model_label,omitempty"`
}

// DefaultStudyConfig returns deterministic defaults suitable for development/pilot
// verification across matched synthetic worlds, historical fixtures, and Moving Cup.
func DefaultStudyConfig() StudyConfig {
	return StudyConfig{
		Split:              spec.SplitDevelopment,
		WorldCount:         4,
		StartIndex:         0,
		NoiseRegime:        spec.NoiseIndependent,
		OfflineSlots:       []spec.SlotID{spec.SlotPrimary},
		CorruptionRate:     faults.DefaultCorruptionRate,
		ProbeSeed:          DefaultBaselineDomainKey,
		EnsembleReplicates: 5,
	}
}

func (c StudyConfig) normalize() (StudyConfig, error) {
	out := c
	if out.Split == "" {
		out.Split = spec.SplitDevelopment
	}
	if !out.Split.Valid() {
		return StudyConfig{}, fmt.Errorf("%w: invalid split %q", spec.ErrInvalidSplit, out.Split)
	}
	if out.WorldCount == 0 {
		out.WorldCount = 4
	}
	if out.WorldCount < 0 {
		return StudyConfig{}, fmt.Errorf("%w (%w): world_count %d must be >= 0", ErrInvalidConfig, spec.ErrInvalidContract, out.WorldCount)
	}
	if out.WorldCount > 32 {
		return StudyConfig{}, fmt.Errorf("%w: world_count %d exceeds 32", spec.ErrBudgetExceeded, out.WorldCount)
	}
	if out.NoiseRegime == "" {
		out.NoiseRegime = spec.NoiseIndependent
	}
	if !out.NoiseRegime.Valid() {
		return StudyConfig{}, fmt.Errorf("%w (%w): invalid noise regime %q", ErrInvalidConfig, spec.ErrInvalidContract, out.NoiseRegime)
	}
	if math.IsNaN(out.CorruptionRate) || math.IsInf(out.CorruptionRate, 0) || out.CorruptionRate < 0 || out.CorruptionRate > 1 {
		return StudyConfig{}, fmt.Errorf("%w (%w): corruption_rate %v outside [0..1]", ErrInvalidConfig, spec.ErrInvalidContract, out.CorruptionRate)
	}
	if out.NoiseRegime == spec.NoiseClean {
		out.CorruptionRate = 0
	} else if out.CorruptionRate == 0 {
		out.CorruptionRate = faults.DefaultCorruptionRate
	}
	if out.ProbeSeed == "" {
		out.ProbeSeed = DefaultBaselineDomainKey
	}
	if out.EnsembleReplicates == 0 {
		out.EnsembleReplicates = 5
	}
	if out.EnsembleReplicates < 0 {
		return StudyConfig{}, fmt.Errorf("%w (%w): ensemble_replicates %d must be >= 0", ErrInvalidConfig, spec.ErrInvalidContract, out.EnsembleReplicates)
	}
	if out.EnsembleReplicates < 3 {
		return StudyConfig{}, fmt.Errorf("%w (%w): ensemble_replicates %d must be >= 3", ErrInvalidConfig, spec.ErrInvalidContract, out.EnsembleReplicates)
	}
	if out.OfflineSlots == nil {
		out.OfflineSlots = []spec.SlotID{spec.SlotPrimary}
	} else {
		out.OfflineSlots = slices.Clone(out.OfflineSlots)
	}
	if _, err := faults.MaskForOutageSubset(out.OfflineSlots); err != nil {
		return StudyConfig{}, fmt.Errorf("%w (%w): %w", ErrInvalidConfig, spec.ErrInvalidContract, err)
	}
	out.StrongerModelLabel = strings.TrimSpace(out.StrongerModelLabel)
	if out.IncludeStrongerArm && out.StrongerModelLabel == "" {
		out.StrongerModelLabel = "stronger-comparison-reader-v1"
	}
	return out, nil
}

// SuiteReport bundles all four protocol.md §2 Additional Baselines alongside
// manifest metadata and canonical commitment digests.
type SuiteReport struct {
	Schema            string                  `json:"schema"`
	ContractVersion   string                  `json:"contract_version"`
	ManifestDigest    string                  `json:"manifest_digest"`
	Config            StudyConfig             `json:"config"`
	SchemaOnly        SchemaOnlyReport        `json:"schema_only"`
	SpendSavings      SpendSavingsReport      `json:"spend_savings"`
	MeasurementProbes MeasurementProbesReport `json:"measurement_probes"`
	PlaceboStress     PlaceboReport           `json:"placebo_stress"`
	ReportDigest      string                  `json:"report_digest,omitempty"`
}

func cloneMeta(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	return maps.Clone(m)
}

func pct(num, den int) float64 {
	if den <= 0 {
		return 0
	}
	return float64(num) * 100.0 / float64(den)
}
