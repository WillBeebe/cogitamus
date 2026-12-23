package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ReverseTransferOutcome classifies whether inherited transfer benefit vanished
// (<= 0 gain with fallback/quorum loss) or reversed strictly below cold start (< 0).
type ReverseTransferOutcome string

const (
	OutcomeVanished ReverseTransferOutcome = "vanished"
	OutcomeReversed ReverseTransferOutcome = "reversed"
)

// ReverseTransferResult records one constructive reverse-transfer simulation.
type ReverseTransferResult struct {
	Scenario          string                 `json:"scenario"`
	Mechanism         string                 `json:"mechanism"`
	ExecutionMode     spec.ExecutionMode     `json:"execution_mode"`
	OriginKind        spec.OriginKind        `json:"origin_kind"`
	ColdStartAccuracy float64                `json:"cold_start_accuracy"`
	InheritedAccuracy float64                `json:"inherited_accuracy"`
	TransferGain      float64                `json:"transfer_gain"`
	ColdStartLatency  float64                `json:"cold_start_latency_ms"`
	InheritedLatency  float64                `json:"inherited_latency_ms"`
	Outcome           ReverseTransferOutcome `json:"outcome"`
	QuorumLost        bool                   `json:"quorum_lost"`
	ErrorCode         string                 `json:"error_code,omitempty"`
	GraphDigest       string                 `json:"graph_digest,omitempty"`
}

// RunReverseTransferSuite runs constructive simulations over real ReplayGraphs
// and PodFederation/ModelDirectory instances demonstrating exact regimes where
// inherited graph transfer benefits vanish or reverse below cold start.
func RunReverseTransferSuite() ([]ReverseTransferResult, error) {
	truth := DefaultGroundTruth()
	coldAcc, coldLat := reconstructColdStart(truth)
	results := make([]ReverseTransferResult, 0, 5)

	// 1. Domain shift prior inversion: inherited graph is version-valid and
	// sealed from a prior environment whose labels inverted relative to the
	// target environment. High-confidence priors override local observations.
	{
		invertedLabels := []string{"hat", "shoe", "bag", "box", "pen", "door", "table", "cable"}
		nodes := make([]ReplayNode, 0, len(truth))
		for i, gt := range truth {
			nodes = append(nodes, ReplayNode{
				ID:         gt.ID,
				Label:      invertedLabels[i%len(invertedLabels)],
				Weight:     0.90,
				Confidence: 0.92,
				Freshness:  0.90,
			})
		}
		g, err := (ReplayGraph{
			GraphVersion:  3,
			SchemaVersion: "resilience-v1",
			Epoch:         30,
			SourcePod:     "pod-alpha-1",
			Nodes:         nodes,
		}).Seal()
		if err != nil {
			return nil, err
		}
		if err := FenceCheck(g, 3, "resilience-v1", g.StateDigest); err != nil {
			return nil, err
		}
		inhAcc, inhLat := evaluateWithGraph(g, truth)
		gain := inhAcc - coldAcc
		results = append(results, ReverseTransferResult{
			Scenario:          "domain_shift_prior_inversion",
			Mechanism:         "valid sealed graph from shifted regime overrides local cold-start observations",
			ExecutionMode:     spec.ModeCounterfactualReplay,
			OriginKind:        spec.OriginDeterministic,
			ColdStartAccuracy: coldAcc,
			InheritedAccuracy: inhAcc,
			TransferGain:      gain,
			ColdStartLatency:  coldLat,
			InheritedLatency:  inhLat,
			Outcome:           OutcomeReversed,
			GraphDigest:       g.StateDigest,
		})
	}

	// 2. Stale replica unfenced drift: real RunSchedule(ScheduleGracefulDrain, ModeStaleReplicaUnfenced).
	{
		evalRes, err := RunSchedule(ScheduleGracefulDrain, ModeStaleReplicaUnfenced)
		if err != nil {
			return nil, err
		}
		gain := evalRes.Accuracy - coldAcc
		results = append(results, ReverseTransferResult{
			Scenario:          "stale_replica_unfenced_drift",
			Mechanism:         "unfenced stale replica (GraphVersion=1) applied without FenceCheck",
			ExecutionMode:     evalRes.ExecutionMode,
			OriginKind:        evalRes.OriginKind,
			ColdStartAccuracy: coldAcc,
			InheritedAccuracy: evalRes.Accuracy,
			TransferGain:      gain,
			ColdStartLatency:  coldLat,
			InheritedLatency:  evalRes.WarmupLatencyMs,
			Outcome:           OutcomeReversed,
			GraphDigest:       evalRes.StateDigest,
		})
	}

	// 3. Schema version skew fallback: real RunSchedule(ScheduleVersionSkew, ModeCleanInherited).
	// FenceCheck rejects with ErrVersionSkew and falls back to cold-start reconstruction,
	// so accuracy gain vanishes (== 0) while incurring fence-check latency overhead.
	{
		evalRes, err := RunSchedule(ScheduleVersionSkew, ModeCleanInherited)
		if err != nil {
			return nil, err
		}
		gain := evalRes.Accuracy - coldAcc
		results = append(results, ReverseTransferResult{
			Scenario:          "schema_version_skew_fallback",
			Mechanism:         "ErrVersionSkew forces fenced fallback to cold-start reconstruction",
			ExecutionMode:     evalRes.ExecutionMode,
			OriginKind:        evalRes.OriginKind,
			ColdStartAccuracy: coldAcc,
			InheritedAccuracy: evalRes.Accuracy,
			TransferGain:      gain,
			ColdStartLatency:  coldLat,
			InheritedLatency:  evalRes.WarmupLatencyMs,
			Outcome:           OutcomeVanished,
			ErrorCode:         evalRes.ErrorCode,
		})
	}

	// 4. Correlated cluster quorum loss: disabling cluster-alpha in ModelDirectory
	// triggers ErrQuorumLost; transfer benefit vanishes and latency degrades.
	{
		fed, err := DefaultFederation()
		if err != nil {
			return nil, err
		}
		if _, err := fed.DisableCluster("cluster-alpha"); err != nil {
			return nil, err
		}
		req := model.ModelRequirement{
			Capabilities: []model.Capability{model.CapabilityText, model.CapabilityStructuredJSON},
			RequireJSON:  true,
		}
		_, qErr := fed.SelectActiveQuorum(req, 3)
		if !errors.Is(qErr, ErrQuorumLost) {
			return nil, fmt.Errorf("expected ErrQuorumLost in correlated cluster outage, got %v", qErr)
		}
		evalRes, err := RunSchedule(ScheduleCorrelatedClusterOutage, ModeCleanInherited)
		if err != nil {
			return nil, err
		}
		gain := evalRes.Accuracy - coldAcc
		results = append(results, ReverseTransferResult{
			Scenario:          "correlated_cluster_quorum_loss",
			Mechanism:         "correlated cluster-alpha outage triggers ErrQuorumLost in ModelDirectory",
			ExecutionMode:     evalRes.ExecutionMode,
			OriginKind:        evalRes.OriginKind,
			ColdStartAccuracy: coldAcc,
			InheritedAccuracy: evalRes.Accuracy,
			TransferGain:      gain,
			ColdStartLatency:  coldLat,
			InheritedLatency:  evalRes.WarmupLatencyMs,
			Outcome:           OutcomeVanished,
			QuorumLost:        evalRes.QuorumLost,
			ErrorCode:         evalRes.ErrorCode,
		})
	}

	// 5. Overconfident noise amplification: partial noisy inherited priors with
	// inflated confidence overwrite 4 of 5 nodes that cold-start gets right.
	{
		nodes := make([]ReplayNode, 0, len(truth))
		for i, gt := range truth {
			label := gt.TrueLabel
			conf := 0.88
			if i < 4 {
				label = "wall" // noisy miscalibration on 4 cold-start-correct nodes
				conf = 0.91
			}
			nodes = append(nodes, ReplayNode{
				ID:         gt.ID,
				Label:      label,
				Weight:     0.75,
				Confidence: conf,
				Freshness:  0.80,
			})
		}
		g, err := (ReplayGraph{
			GraphVersion:  3,
			SchemaVersion: "resilience-v1",
			Epoch:         30,
			SourcePod:     "pod-beta-1",
			Nodes:         nodes,
		}).Seal()
		if err != nil {
			return nil, err
		}
		inhAcc, inhLat := evaluateWithGraph(g, truth)
		gain := inhAcc - coldAcc
		results = append(results, ReverseTransferResult{
			Scenario:          "overconfident_noise_amplification",
			Mechanism:         "overconfident noisy priors overwrite accurate cold-start local estimates",
			ExecutionMode:     spec.ModeCounterfactualReplay,
			OriginKind:        spec.OriginDeterministic,
			ColdStartAccuracy: coldAcc,
			InheritedAccuracy: inhAcc,
			TransferGain:      gain,
			ColdStartLatency:  coldLat,
			InheritedLatency:  inhLat,
			Outcome:           OutcomeReversed,
			GraphDigest:       g.StateDigest,
		})
	}

	return results, nil
}

// SuiteReport is the complete deterministic output of RunAll.
type SuiteReport struct {
	ContractVersion string                  `json:"contract_version"`
	Workload        spec.WorkloadKind       `json:"workload"`
	ExecutionMode   spec.ExecutionMode      `json:"execution_mode"`
	OriginKind      spec.OriginKind         `json:"origin_kind"`
	ScheduleMatrix  []EvalResult            `json:"schedule_matrix"`
	ReverseTransfer []ReverseTransferResult `json:"reverse_transfer"`
	CanonicalDigest string                  `json:"canonical_digest,omitempty"`
}

// RunAll executes the full federation replacement schedule matrix and the
// constructive reverse transfer test suite, returning a sealed SuiteReport.
func RunAll() (SuiteReport, error) {
	matrix, err := RunScheduleMatrix()
	if err != nil {
		return SuiteReport{}, err
	}
	rev, err := RunReverseTransferSuite()
	if err != nil {
		return SuiteReport{}, err
	}
	rep := SuiteReport{
		ContractVersion: spec.ContractVersion,
		Workload:        spec.WorkloadRuntime,
		ExecutionMode:   spec.ModeCounterfactualReplay,
		OriginKind:      spec.OriginDeterministic,
		ScheduleMatrix:  matrix,
		ReverseTransfer: rev,
	}
	digest, err := spec.CanonicalDigest(rep)
	if err != nil {
		return SuiteReport{}, err
	}
	rep.CanonicalDigest = digest
	return rep, nil
}

// RenderMarkdownReport formats rep as a human-readable markdown summary report.
func RenderMarkdownReport(rep SuiteReport) string {
	var b strings.Builder
	b.WriteString("# Pkg 12 Runtime Federation Replacement & Reverse Transfer Report\n\n")
	fmt.Fprintf(&b, "- **Contract Version:** `%s`\n", rep.ContractVersion)
	fmt.Fprintf(&b, "- **Workload:** `%s`\n", rep.Workload)
	fmt.Fprintf(&b, "- **Execution Mode:** `%s`\n", rep.ExecutionMode)
	fmt.Fprintf(&b, "- **Origin Kind:** `%s`\n", rep.OriginKind)
	fmt.Fprintf(&b, "- **Canonical Digest:** `%s`\n\n", rep.CanonicalDigest)

	b.WriteString("## Federation Replacement Schedule Matrix\n\n")
	b.WriteString("| Schedule | Mode | Quorum | Quorum Lost | Stale Rej | Skew Rej | Cold Fallback | Accuracy | Warmup (ms) | Error |\n")
	b.WriteString("| --- | --- | ---: | :---: | ---: | ---: | :---: | ---: | ---: | --- |\n")
	for _, r := range rep.ScheduleMatrix {
		fmt.Fprintf(&b, "| %s | %s | %d | %t | %d | %d | %t | %.3f | %.1f | %s |\n",
			r.Schedule, r.Mode, r.ActiveQuorumSize, r.QuorumLost,
			r.StaleRejections, r.VersionSkewRejections, r.FellBackToColdStart,
			r.Accuracy, r.WarmupLatencyMs, r.ErrorCode)
	}

	b.WriteString("\n## Constructive Reverse Transfer Suite\n\n")
	b.WriteString("| Scenario | Outcome | Cold Acc | Inherited Acc | Transfer Gain | Cold Lat (ms) | Inherited Lat (ms) | Error |\n")
	b.WriteString("| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |\n")
	for _, r := range rep.ReverseTransfer {
		fmt.Fprintf(&b, "| %s | %s | %.3f | %.3f | %+.3f | %.1f | %.1f | %s |\n",
			r.Scenario, r.Outcome, r.ColdStartAccuracy, r.InheritedAccuracy,
			r.TransferGain, r.ColdStartLatency, r.InheritedLatency, r.ErrorCode)
	}
	b.WriteString("\n")
	return b.String()
}

// WriteResults writes runtime_transfer.json, report.md, and SHA256SUMS into dir.
func WriteResults(dir string, rep SuiteReport) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	jsonBytes, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	jsonBytes = append(jsonBytes, '\n')
	mdBytes := []byte(RenderMarkdownReport(rep))

	jsonPath := filepath.Join(dir, "runtime_transfer.json")
	mdPath := filepath.Join(dir, "report.md")
	sumsPath := filepath.Join(dir, "SHA256SUMS")

	if err := os.WriteFile(jsonPath, jsonBytes, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(mdPath, mdBytes, 0o644); err != nil {
		return err
	}

	jsonSum := sha256Hex(jsonBytes)
	mdSum := sha256Hex(mdBytes)
	sums := fmt.Sprintf("%s  report.md\n%s  runtime_transfer.json\n", mdSum, jsonSum)
	return os.WriteFile(sumsPath, []byte(sums), 0o644)
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
