// Package visual implements the Pkg 08 blinded fresh-reader pilot and
// confirmation harness over archived visual-memory-transfer evidence, wired
// strictly through lab/resilience/model without external SDKs.
package visual

import (
	"errors"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

const (
	// PanelSchema identifies the canonical JSON schema for visual_panel.json.
	PanelSchema = "cogitamus/resilience/visual-panel/v1"
)

var (
	// ErrLeakageDetected indicates a blinded prompt or invocation leaked
	// privileged fields (images, ground truth, expected answers, or writer IDs).
	ErrLeakageDetected = errors.New("visual: blinded prompt leakage detected")
	// ErrInvalidConfig indicates a malformed HarnessConfig.
	ErrInvalidConfig = errors.New("visual: invalid harness config")
	// ErrOfflineModelAccess indicates an attempt to invoke a model during offline scoring.
	ErrOfflineModelAccess = errors.New("visual: model access is disabled in offline scorer")
)

// ExecutionMode strictly labels how reader invocations were produced.
type ExecutionMode string

const (
	ModeLiveCPUQwen3      ExecutionMode = "live-cpu-qwen3"
	ModeArchivedFixture   ExecutionMode = "archived-fixture"
	ModeDeterministicRead ExecutionMode = "deterministic-reader"
)

// Valid reports whether m is one of the three supported execution modes.
func (m ExecutionMode) Valid() bool {
	switch m {
	case ModeLiveCPUQwen3, ModeArchivedFixture, ModeDeterministicRead:
		return true
	default:
		return false
	}
}

// RunPhase explicitly labels whether the run is a pilot (no live local Qwen3
// GGUF server reachable) or a live confirmation run.
type RunPhase string

const (
	PhasePilot        RunPhase = "pilot"
	PhaseConfirmation RunPhase = "confirmation"
)

// ProbeResult records the outcome of probing local OpenAI-compatible endpoints
// for a live Qwen3 GGUF server.
type ProbeResult struct {
	ProbedEndpoints []string `json:"probed_endpoints"`
	Reachable       bool     `json:"reachable"`
	MatchedEndpoint string   `json:"matched_endpoint,omitempty"`
	MatchedModel    string   `json:"matched_model,omitempty"`
	Detail          string   `json:"detail"`
}

// BlindedEntry is a single sanitized observation row exposed to a fresh reader.
// It contains no image paths, no frame hashes, no ground truth, and no writer name.
type BlindedEntry struct {
	Observation int    `json:"observation"`
	Object      string `json:"object"`
	Color       string `json:"color"`
	Position    string `json:"position"`
	Action      string `json:"action"`
}

// BlindedPrompt is the sanitized payload provided to a fresh reader.
type BlindedPrompt struct {
	Question string         `json:"question"`
	Entries  []BlindedEntry `json:"entries"`
}

// ReaderAnswer is the structured JSON response expected from a fresh reader.
type ReaderAnswer struct {
	Answer  string `json:"answer"`
	Sources []int  `json:"sources"`
}

// TrialRecord captures one audited fresh-reader invocation with full model
// identity, failure domain, SHA-256 receipts, cost, and error classification.
type TrialRecord struct {
	Experiment        string              `json:"experiment"`
	Study             historical.StudyID  `json:"study"`
	MemoryArm         string              `json:"memory_arm"`
	History           int                 `json:"history"`
	Probe             int                 `json:"probe"`
	ProbeKind         string              `json:"probe_kind"`
	ReaderID          string              `json:"reader_id"`
	Model             model.ModelIdentity `json:"model"`
	FailureDomain     model.FailureDomain `json:"failure_domain"`
	ExecutionMode     ExecutionMode       `json:"execution_mode"`
	InputDigest       string              `json:"input_digest"`
	OutputDigest      string              `json:"output_digest,omitempty"`
	ReceiptDigest     string              `json:"receipt_digest,omitempty"`
	ArchivedReqSHA256 string              `json:"archived_request_sha256,omitempty"`
	Answer            string              `json:"answer"`
	Sources           []int               `json:"sources"`
	LatencyMS         int64               `json:"latency_ms"`
	Usage             model.TokenUsage    `json:"usage"`
	TimedOut          bool                `json:"timed_out,omitempty"`
	Unsupported       bool                `json:"unsupported,omitempty"`
	Error             string              `json:"error,omitempty"`
	Replayed          bool                `json:"replayed,omitempty"`
	Synthetic         bool                `json:"synthetic,omitempty"`
}

// CommonSourceConflict records a FailureDomain collision detected by
// model.FailureDomain.ConflictsWith between two registered reader candidates.
type CommonSourceConflict struct {
	ReaderA string `json:"reader_a"`
	ReaderB string `json:"reader_b"`
	Reason  string `json:"reason"`
}

// ArmMetrics summarizes frozen-reader performance for one (study, memory_arm).
type ArmMetrics struct {
	Study        historical.StudyID `json:"study"`
	MemoryArm    string             `json:"memory_arm"`
	Total        int                `json:"total"`
	Correct      int                `json:"correct"`
	Cited        int                `json:"cited"`
	Direct       int                `json:"direct"`
	Lookup       int                `json:"lookup"`
	Join         int                `json:"join"`
	Absent       int                `json:"absent"`
	Failures     int                `json:"failures"`
	Timeouts     int                `json:"timeouts"`
	Unsupported  int                `json:"unsupported"`
	Accuracy     float64            `json:"accuracy"`
	CitationRate float64            `json:"citation_rate"`
	TotalTokens  int                `json:"total_tokens"`
	EstimatedUSD float64            `json:"estimated_usd"`
}

// PairedMetrics compares Luna vs Qwen memory arms on matched (history, probe) pairs.
type PairedMetrics struct {
	Study   historical.StudyID `json:"study"`
	ArmA    string             `json:"arm_a"`
	ArmB    string             `json:"arm_b"`
	AOnly   int                `json:"a_only"`
	BOnly   int                `json:"b_only"`
	Both    int                `json:"both"`
	Neither int                `json:"neither"`
	Total   int                `json:"total"`
}

// ReaderMetrics summarizes varied-reader performance on frozen evidence.
type ReaderMetrics struct {
	ReaderID      string              `json:"reader_id"`
	Model         model.ModelIdentity `json:"model"`
	FailureDomain model.FailureDomain `json:"failure_domain"`
	Total         int                 `json:"total"`
	Correct       int                 `json:"correct"`
	Cited         int                 `json:"cited"`
	Failures      int                 `json:"failures"`
	Timeouts      int                 `json:"timeouts"`
	Unsupported   int                 `json:"unsupported"`
	Accuracy      float64             `json:"accuracy"`
	CitationRate  float64             `json:"citation_rate"`
	TotalTokens   int                 `json:"total_tokens"`
	EstimatedUSD  float64             `json:"estimated_usd"`
}

// OfflineScoreReport holds the metrics and canonical digests reproduced by
// ScoreOffline with model access disabled.
type OfflineScoreReport struct {
	ArmMetrics            []ArmMetrics           `json:"arm_metrics"`
	PairedMetrics         []PairedMetrics        `json:"paired_metrics"`
	ReaderMetrics         []ReaderMetrics        `json:"reader_metrics"`
	CommonSourceConflicts []CommonSourceConflict `json:"common_source_conflicts"`
	FrozenTrialsDigest    string                 `json:"frozen_trials_digest"`
	VariedTrialsDigest    string                 `json:"varied_trials_digest"`
	SummaryDigest         string                 `json:"summary_digest"`
	MatchesArchivedJSON   bool                   `json:"matches_archived_json"`
}

// PanelResult is the complete, self-contained output artifact written to visual_panel.json.
type PanelResult struct {
	Schema                string                 `json:"schema"`
	ExecutionMode         ExecutionMode          `json:"execution_mode"`
	RunPhase              RunPhase               `json:"run_phase"`
	Probe                 ProbeResult            `json:"probe"`
	TestdataManifestSHA   string                 `json:"testdata_manifest_sha256"`
	FrozenReaderCard      model.ModelCard        `json:"frozen_reader_card"`
	VariedReaderCards     []model.ModelCard      `json:"varied_reader_cards"`
	FrozenReaderTrials    []TrialRecord          `json:"frozen_reader_trials"`
	VariedReaderTrials    []TrialRecord          `json:"varied_reader_trials"`
	ArmMetrics            []ArmMetrics           `json:"arm_metrics"`
	PairedMetrics         []PairedMetrics        `json:"paired_metrics"`
	ReaderMetrics         []ReaderMetrics        `json:"reader_metrics"`
	CommonSourceConflicts []CommonSourceConflict `json:"common_source_conflicts"`
	FrozenTrialsDigest    string                 `json:"frozen_trials_digest"`
	VariedTrialsDigest    string                 `json:"varied_trials_digest"`
	SummaryDigest         string                 `json:"summary_digest"`
	MatchesArchivedJSON   bool                   `json:"matches_archived_json"`
}
