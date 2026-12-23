package main

import (
	"bufio"
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/historical"
)

const (
	// ReportSchema identifies the deterministic CLI report payload schema.
	ReportSchema = "resilience-replay-cli-report-v1"

	goldenReportFilename    = "golden_report.json"
	goldenMovingCupFilename = "golden_moving_cup.json"
	checksumsFilename       = "SHA256SUMS"
)

// ReportConfig records the normalized deterministic parameters inside CLIReport.
type ReportConfig struct {
	SynthWorlds        int              `json:"synth_worlds"`
	BootstrapResamples int              `json:"bootstrap_resamples"`
	NoiseRegime        spec.NoiseRegime `json:"noise_regime"`
	OfflineSlots       []spec.SlotID    `json:"offline_slots"`
}

// CLIReport is the deterministic, byte-for-byte reproducible JSON output
// emitted by resilience-replay across all or individual evaluation tracks.
type CLIReport struct {
	Schema          string                 `json:"schema"`
	ContractVersion string                 `json:"contract_version"`
	ManifestDigest  string                 `json:"manifest_digest"`
	Mode            string                 `json:"mode"`
	Config          ReportConfig           `json:"config"`
	Golden          *GoldenTrackReport     `json:"golden,omitempty"`
	Synth           *SynthTrackReport      `json:"synth,omitempty"`
	Historical      *HistoricalTrackReport `json:"historical,omitempty"`
	Audit           *AuditTrackReport      `json:"audit,omitempty"`
}

// GoldenTrackReport captures Moving Cup fixture verification, 32->27 collapse,
// 5 empty/singleton equivalence proofs, fork & withholding counterfactuals,
// negative controls, and offline model-disabled re-grading.
type GoldenTrackReport struct {
	FixturePath              string                   `json:"fixture_path"`
	FixtureSHA256            string                   `json:"fixture_sha256"`
	FixtureVerified          bool                     `json:"fixture_verified"`
	FixtureUsefulCount       int                      `json:"fixture_useful_count"`
	FixtureTotalCount        int                      `json:"fixture_total_count"`
	EpisodeID                string                   `json:"episode_id"`
	LogicalConditions        int                      `json:"logical_conditions"`
	DistinctExecutions       int                      `json:"distinct_executions"`
	AllIn113                 bool                     `json:"all_in_113"`
	CollapsedPairs           []string                 `json:"collapsed_pairs"`
	EquivalencePairs         []EquivalencePairSummary `json:"equivalence_pairs"`
	EquivalenceProofVerified bool                     `json:"equivalence_proof_verified"`
	UniqueReceiptCheck       bool                     `json:"unique_receipt_check"`
	Conditions               []ConditionSummary       `json:"conditions"`
	DistinctGroups           []DistinctExecutionGroup `json:"distinct_groups"`
	Routing                  *stats.RoutingComparison `json:"routing,omitempty"`
	Fork                     ForkSummary              `json:"fork"`
	Counterfactual           CounterfactualSummary    `json:"counterfactual"`
	NegativeControls         NegativeControlsSummary  `json:"negative_controls"`
	OfflineRegrade           OfflineRegradeSummary    `json:"offline_regrade"`
}

// EquivalencePairSummary captures one empty/singleton private-vs-overlapping proof pair.
type EquivalencePairSummary struct {
	MaskCode                string `json:"mask_code"`
	IdenticalPass2          bool   `json:"identical_pass2"`
	IdenticalResolved       bool   `json:"identical_resolved"`
	IdenticalExecution      bool   `json:"identical_execution"`
	MatchingExecutionDigest bool   `json:"matching_execution_digest"`
	MatchingReceiptDigests  bool   `json:"matching_receipt_digests"`
}

// ConditionSummary records deterministic outputs and commitments for one of the
// 32 logical conditions.
type ConditionSummary struct {
	LogicalIndex         int             `json:"logical_index"`
	MaskCode             string          `json:"mask_code"`
	ReviewMode           spec.ReviewMode `json:"review_mode"`
	DistinctGraphIndex   int             `json:"distinct_graph_index"`
	DistinctDigest       string          `json:"distinct_digest"`
	SharedWithPrivate    bool            `json:"shared_with_private"`
	InputDigest          string          `json:"input_digest"`
	OutputDigest         string          `json:"output_digest"`
	PolicyDigest         string          `json:"policy_digest"`
	ExecutionDigest      string          `json:"execution_digest"`
	SummaryReceiptDigest string          `json:"summary_receipt_digest"`
	TurnCount            int             `json:"turn_count"`
	AnswerCount          int             `json:"answer_count"`
	UsefulCount          int             `json:"useful_count"`
	UsefulRate           float64         `json:"useful_rate"`
	SafeAbstentionCount  int             `json:"safe_abstention_count"`
	FalseAnswerCount     int             `json:"false_answer_count"`
}

// DistinctExecutionGroup maps a distinct ExecutionDigest to its logical arms.
type DistinctExecutionGroup struct {
	ExecutionDigest string   `json:"execution_digest"`
	LogicalIndices  []int    `json:"logical_indices"`
	Arms            []string `json:"arms"`
}

// ForkSummary captures the Moving Cup Private vs Overlapping divergence.
type ForkSummary struct {
	EpisodeID                  string               `json:"episode_id"`
	ForkTurn                   int                  `json:"fork_turn"`
	PrivateFieldValue          string               `json:"private_field_value"`
	OverlapFieldValue          string               `json:"overlap_field_value"`
	DigestsDiverge             bool                 `json:"digests_diverge"`
	PrivateExecutionDigest     string               `json:"private_execution_digest"`
	OverlappingExecutionDigest string               `json:"overlapping_execution_digest"`
	EarliestDecisiveID         string               `json:"earliest_decisive_id"`
	EarliestDecisiveCheck      spec.SwitchRole      `json:"earliest_decisive_check"`
	EarliestDecisiveField      spec.EstimateField   `json:"earliest_decisive_field"`
	EarliestDecisiveReason     spec.ChallengeReason `json:"earliest_decisive_reason"`
	PrivateUsefulCount         int                  `json:"private_useful_count"`
	OverlapUsefulCount         int                  `json:"overlap_useful_count"`
}

// CounterfactualSummary captures withholding the earliest decisive challenge.
type CounterfactualSummary struct {
	ForkTurn                      int    `json:"fork_turn"`
	WithheldChallengeID           string `json:"withheld_challenge_id"`
	AffectedTurns                 int    `json:"affected_turns"`
	ResolutionFlipped             bool   `json:"resolution_flipped"`
	AnswerFlipped                 bool   `json:"answer_flipped"`
	MemoryDigestDiff              bool   `json:"memory_digest_diff"`
	ScoreDelta                    int    `json:"score_delta"`
	BaselineUsefulCount           int    `json:"baseline_useful_count"`
	CounterfactualUsefulCount     int    `json:"counterfactual_useful_count"`
	CounterfactualTurn2Horizontal string `json:"counterfactual_turn2_horizontal"`
	CounterfactualExecutionDigest string `json:"counterfactual_execution_digest"`
}

// NegativeControlsSummary captures echo rejection and A->B->B reversal preservation.
type NegativeControlsSummary struct {
	EchoRejected              bool   `json:"echo_rejected"`
	EchoDistinctRoots         int    `json:"echo_distinct_roots"`
	EchoResolvedValue         string `json:"echo_resolved_value"`
	EchoReasonEmitted         bool   `json:"echo_reason_emitted"`
	EchoExecutionDigest       string `json:"echo_execution_digest"`
	ReversalPreserved         bool   `json:"reversal_preserved"`
	ReversalFlickerSuppressed bool   `json:"reversal_flicker_suppressed"`
	ReversalResolvedValue     string `json:"reversal_resolved_value"`
	ReversalTurnCount         int    `json:"reversal_turn_count"`
}

// OfflineRegradeSummary verifies deterministic offline re-grading with model
// invocation disabled and tamper/non-replay rejection active.
type OfflineRegradeSummary struct {
	ArchivePlanDigest        string  `json:"archive_plan_digest"`
	AnswerKeyCommitment      string  `json:"answer_key_commitment"`
	ExactGradeMatch          bool    `json:"exact_grade_match"`
	ExactStatsMatch          bool    `json:"exact_stats_match"`
	UsefulCount              int     `json:"useful_count"`
	UsefulRate               float64 `json:"useful_rate"`
	ModelCallsAttempted      int     `json:"model_calls_attempted"`
	ModelAccessDisabled      bool    `json:"model_access_disabled"`
	NonReplayInvokerRejected bool    `json:"non_replay_invoker_rejected"`
	TamperProbeRejected      bool    `json:"tamper_probe_rejected"`
}

// SynthTrackReport captures world/synth generation, split disjointness,
// ambiguous twins, permutation invariance, protocol matrix counts, and
// factorial/bootstrap evaluation.
type SynthTrackReport struct {
	Split                 spec.WorldSplit                `json:"split"`
	WorldIDs              []string                       `json:"world_ids"`
	ProtocolMatrix        stats.ProtocolMatrixSummary    `json:"protocol_matrix"`
	SplitDisjointnessOK   bool                           `json:"split_disjointness_ok"`
	AmbiguousTwinsSamePub bool                           `json:"ambiguous_twins_same_public"`
	AmbiguousTwinsDiffKey bool                           `json:"ambiguous_twins_diff_truth"`
	PermutationInvariance replay.WorkerPermutationReport `json:"permutation_invariance"`
	Panel                 replay.SynthEvaluationReport   `json:"panel"`
}

// HistoricalStudySummary records verification, parity, and routed turn output
// for one archived historical study.
type HistoricalStudySummary struct {
	StudyID                historical.StudyID      `json:"study_id"`
	StudyDir               string                  `json:"study_dir"`
	RoutedHistories        int                     `json:"routed_histories"`
	DirectVsReconstructed  bool                    `json:"direct_vs_reconstructed_match"`
	StudyResults           historical.StudyResults `json:"study_results"`
	RoutedTurn             int                     `json:"routed_turn"`
	RoutedExecutionDigest  string                  `json:"routed_execution_digest"`
	RoutedResolvedObject   string                  `json:"routed_resolved_object"`
	RoutedResolvedColor    string                  `json:"routed_resolved_color"`
	RoutedResolvedHoriz    string                  `json:"routed_resolved_horizontal"`
	RoutedResolvedVertical string                  `json:"routed_resolved_vertical"`
	RoutedResolvedAction   string                  `json:"routed_resolved_action"`
}

// HistoricalTrackReport summarizes all pinned historical studies under
// lab/resilience/world/historical/testdata.
type HistoricalTrackReport struct {
	HistoricalDir  string                   `json:"historical_dir"`
	ManifestSHA256 string                   `json:"manifest_sha256"`
	VerifiedFiles  int                      `json:"verified_files"`
	Studies        []HistoricalStudySummary `json:"studies"`
}

// AuditTrackReport records sealed AST blinding and zero global math/rand checks.
type AuditTrackReport struct {
	ResilienceRoot      string   `json:"resilience_root"`
	ASTViolations       int      `json:"ast_violations"`
	SealedCheckDirCount int      `json:"sealed_check_dir_count"`
	GlobalRandFiles     []string `json:"global_rand_files"`
}

func marshalDeterministicReport(report CLIReport) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(report); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeReportFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func writeGoldenArtifact(goldenPath string, data []byte) error {
	if err := writeReportFile(goldenPath, data); err != nil {
		return err
	}
	dir := filepath.Dir(goldenPath)
	base := filepath.Base(goldenPath)
	digest := spec.SHA256Hex(data)

	sumsPath := filepath.Join(dir, checksumsFilename)
	entries := make(map[string]string)
	if raw, err := os.ReadFile(sumsPath); err == nil {
		sc := bufio.NewScanner(bytes.NewReader(raw))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, "  ", 2)
			if len(parts) == 2 {
				entries[parts[1]] = parts[0]
			}
		}
	}
	entries[base] = digest
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	slices.Sort(names)
	var sumBuf bytes.Buffer
	for _, name := range names {
		fmt.Fprintf(&sumBuf, "%s  %s\n", entries[name], name)
	}
	return os.WriteFile(sumsPath, sumBuf.Bytes(), 0o644)
}

type loadedGoldenArtifact struct {
	raw   []byte
	saved CLIReport
}

func loadAndVerifyGoldenPreflight(effectiveMode, contractVersion, manifestDigest, goldenPath string) (loadedGoldenArtifact, error) {
	goldenBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		return loadedGoldenArtifact{}, fmt.Errorf("%w: read golden artifact %q: %v", errGoldenTamper, goldenPath, err)
	}

	if err := verifyGoldenCommitment(goldenPath, goldenBytes); err != nil {
		return loadedGoldenArtifact{}, err
	}

	var saved CLIReport
	dec := json.NewDecoder(bytes.NewReader(goldenBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&saved); err != nil {
		return loadedGoldenArtifact{}, fmt.Errorf("%w: decode golden artifact %q: %v", errGoldenTamper, goldenPath, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return loadedGoldenArtifact{}, fmt.Errorf("%w: trailing JSON tokens in golden artifact %q", errGoldenTamper, goldenPath)
	}
	if saved.Schema != ReportSchema || saved.ContractVersion != contractVersion || saved.ManifestDigest != manifestDigest {
		return loadedGoldenArtifact{}, fmt.Errorf("%w: golden schema/contract/manifest mismatch", errGoldenMismatch)
	}
	if saved.Mode != effectiveMode && saved.Mode != "all" {
		return loadedGoldenArtifact{}, fmt.Errorf("%w: golden artifact mode %q incompatible with mode %q", errGoldenMismatch, saved.Mode, effectiveMode)
	}
	return loadedGoldenArtifact{raw: goldenBytes, saved: saved}, nil
}

func compareGoldenArtifact(effectiveMode string, produced CLIReport, producedBytes []byte, goldenPath string, loaded loadedGoldenArtifact) error {
	if loaded.saved.Mode == effectiveMode {
		if !bytes.Equal(producedBytes, loaded.raw) {
			return fmt.Errorf("%w: %s bytes differ from deterministic %s output", errGoldenMismatch, filepath.Base(goldenPath), effectiveMode)
		}
		return nil
	}

	switch effectiveMode {
	case "golden":
		if loaded.saved.Golden == nil || !reflect.DeepEqual(produced.Golden, loaded.saved.Golden) {
			return fmt.Errorf("%w: golden track mismatch against %s", errGoldenMismatch, filepath.Base(goldenPath))
		}
	case "synth":
		if loaded.saved.Synth == nil || !reflect.DeepEqual(produced.Synth, loaded.saved.Synth) {
			return fmt.Errorf("%w: synth track mismatch against %s", errGoldenMismatch, filepath.Base(goldenPath))
		}
	case "historical":
		if loaded.saved.Historical == nil || !reflect.DeepEqual(produced.Historical, loaded.saved.Historical) {
			return fmt.Errorf("%w: historical track mismatch against %s", errGoldenMismatch, filepath.Base(goldenPath))
		}
	default:
		return fmt.Errorf("%w: mode mismatch saved=%q produced=%q", errGoldenMismatch, loaded.saved.Mode, effectiveMode)
	}
	return nil
}

func verifyGoldenCommitment(goldenPath string, goldenBytes []byte) error {
	actualSHA := spec.SHA256Hex(goldenBytes)
	dir := filepath.Dir(goldenPath)
	base := filepath.Base(goldenPath)

	sumsPath := filepath.Join(dir, checksumsFilename)
	if sumsRaw, err := os.ReadFile(sumsPath); err == nil {
		found := false
		sc := bufio.NewScanner(bytes.NewReader(sumsRaw))
		for sc.Scan() {
			line := sc.Text()
			if strings.TrimSpace(line) == "" {
				continue
			}
			parts := strings.SplitN(line, "  ", 2)
			if len(parts) != 2 || !spec.IsValidSHA256(parts[0]) {
				return fmt.Errorf("%w: malformed SHA256SUMS line %q", errGoldenTamper, line)
			}
			if parts[1] == base {
				if found {
					return fmt.Errorf("%w: duplicate SHA256SUMS entry for %q", errGoldenTamper, base)
				}
				found = true
				if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(parts[0])) != 1 {
					return fmt.Errorf("%w: %s sha256 %s != SHA256SUMS %s", errGoldenTamper, base, actualSHA, parts[0])
				}
			}
		}
		if err := sc.Err(); err != nil {
			return fmt.Errorf("%w: scan SHA256SUMS: %v", errGoldenTamper, err)
		}
		if !found {
			return fmt.Errorf("%w: %q missing from SHA256SUMS", errGoldenTamper, base)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: read SHA256SUMS: %v", errGoldenTamper, err)
	}

	sidecarPath := goldenPath + ".sha256"
	if raw, err := os.ReadFile(sidecarPath); err == nil {
		want := strings.Fields(string(raw))
		if len(want) == 0 || !spec.IsValidSHA256(want[0]) {
			return fmt.Errorf("%w: malformed %s", errGoldenTamper, filepath.Base(sidecarPath))
		}
		if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(want[0])) != 1 {
			return fmt.Errorf("%w: %s sha256 %s != %s", errGoldenTamper, base, actualSHA, want[0])
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: read %s: %v", errGoldenTamper, filepath.Base(sidecarPath), err)
	}
	return nil
}
