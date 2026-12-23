package runtime

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/model"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func TestCanonicalDigestExcludesSourcePod(t *testing.T) {
	truth := DefaultGroundTruth()
	g1, err := BuildCleanGraph("pod-alpha-1", truth)
	if err != nil {
		t.Fatalf("BuildCleanGraph pod-alpha-1: %v", err)
	}
	g2, err := BuildCleanGraph("pod-gamma-1", truth)
	if err != nil {
		t.Fatalf("BuildCleanGraph pod-gamma-1: %v", err)
	}
	if g1.StateDigest != g2.StateDigest {
		t.Fatalf("canonical digest must exclude SourcePod: %s != %s", g1.StateDigest, g2.StateDigest)
	}
	if err := FenceCheck(g2, g1.GraphVersion, g1.SchemaVersion, g1.StateDigest); err != nil {
		t.Fatalf("clean cross-pod handoff must pass FenceCheck: %v", err)
	}
}

func TestGraphValidationAndFenceErrors(t *testing.T) {
	validNode := ReplayNode{ID: "n1", Label: "cup", Weight: 0.8, Confidence: 0.9, Freshness: 0.9}
	cases := []struct {
		name  string
		graph ReplayGraph
	}{
		{"nan_weight", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{{ID: "n1", Label: "cup", Weight: math.NaN(), Confidence: 0.5, Freshness: 0.5}}}},
		{"inf_weight", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{{ID: "n1", Label: "cup", Weight: math.Inf(1), Confidence: 0.5, Freshness: 0.5}}}},
		{"nan_confidence", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{{ID: "n1", Label: "cup", Weight: 0.5, Confidence: math.NaN(), Freshness: 0.5}}}},
		{"inf_freshness", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{{ID: "n1", Label: "cup", Weight: 0.5, Confidence: 0.5, Freshness: math.Inf(-1)}}}},
		{"short_sha256", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{validNode}, StateDigest: "abc"}},
		{"bad_hex_sha256", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{validNode}, StateDigest: strings.Repeat("z", 64)}},
		{"zero_version", ReplayGraph{GraphVersion: 0, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{validNode}}},
		{"empty_nodes", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1"}},
		{"duplicate_node", ReplayGraph{GraphVersion: 1, SchemaVersion: "resilience-v1", Nodes: []ReplayNode{validNode, validNode}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.graph.Validate(); !errors.Is(err, ErrInvalidGraph) {
				t.Fatalf("expected ErrInvalidGraph, got %v", err)
			}
		})
	}

	g, err := BuildCleanGraph("pod-alpha-1", DefaultGroundTruth())
	if err != nil {
		t.Fatalf("BuildCleanGraph: %v", err)
	}
	if err := FenceCheck(g, g.GraphVersion+1, g.SchemaVersion, g.StateDigest); !errors.Is(err, ErrStale) {
		t.Fatalf("expected ErrStale on older version, got %v", err)
	}
	if err := FenceCheck(g, g.GraphVersion, "resilience-v2", g.StateDigest); !errors.Is(err, ErrVersionSkew) {
		t.Fatalf("expected ErrVersionSkew on schema mismatch, got %v", err)
	}
	tampered := g.Clone()
	tampered.StateDigest = strings.Repeat("0", 64)
	if err := FenceCheck(tampered, g.GraphVersion, g.SchemaVersion, g.StateDigest); !errors.Is(err, ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered digest, got %v", err)
	}
}

func TestFederationErrorPropagationAndQuorumLoss(t *testing.T) {
	fed, err := DefaultFederation()
	if err != nil {
		t.Fatalf("DefaultFederation: %v", err)
	}
	if err := fed.DisablePod("nonexistent-pod"); !errors.Is(err, model.ErrModelNotFound) {
		t.Fatalf("DisablePod unknown: expected ErrModelNotFound, got %v", err)
	}
	if err := fed.EnablePod("nonexistent-pod"); !errors.Is(err, model.ErrModelNotFound) {
		t.Fatalf("EnablePod unknown: expected ErrModelNotFound, got %v", err)
	}
	if _, err := NewPodFederation(PodSpec{
		PodID: "bad-card",
		Card:  model.ModelCard{CostPer1KTokens: math.NaN()},
	}); !errors.Is(err, model.ErrInvalidModelCard) {
		t.Fatalf("NewPodFederation NaN cost: expected ErrInvalidModelCard, got %v", err)
	}

	n, err := fed.DisableCluster("cluster-alpha")
	if err != nil || n != 2 {
		t.Fatalf("DisableCluster(cluster-alpha) = (%d, %v), want (2, nil)", n, err)
	}
	req := model.ModelRequirement{
		Capabilities: []model.Capability{model.CapabilityText, model.CapabilityStructuredJSON},
		RequireJSON:  true,
	}
	if _, err := fed.SelectActiveQuorum(req, 3); !errors.Is(err, ErrQuorumLost) {
		t.Fatalf("SelectActiveQuorum after cluster-alpha outage: expected ErrQuorumLost, got %v", err)
	}
}

func TestScheduleMatrixAndFencedColdStartFallback(t *testing.T) {
	matrix, err := RunScheduleMatrix()
	if err != nil {
		t.Fatalf("RunScheduleMatrix: %v", err)
	}
	if len(matrix) != len(AllSchedules())*len(AllInheritanceModes()) {
		t.Fatalf("unexpected matrix length %d", len(matrix))
	}

	byKey := make(map[string]EvalResult, len(matrix))
	for _, r := range matrix {
		if !r.ExecutionMode.Valid() || !r.OriginKind.Valid() {
			t.Fatalf("invalid provenance on %+v", r)
		}
		byKey[string(r.Schedule)+":"+string(r.Mode)] = r
	}

	for _, sched := range []ScheduleKind{ScheduleGracefulDrain, ScheduleRolling} {
		cold := byKey[string(sched)+":"+string(ModeColdStart)]
		clean := byKey[string(sched)+":"+string(ModeCleanInherited)]
		unfenced := byKey[string(sched)+":"+string(ModeStaleReplicaUnfenced)]
		fenced := byKey[string(sched)+":"+string(ModeStaleReplicaFenced)]

		if clean.StaleRejections != 0 || clean.VersionSkewRejections != 0 {
			t.Fatalf("%s clean_inherited had unexpected rejections: %+v", sched, clean)
		}
		if clean.Accuracy <= cold.Accuracy {
			t.Fatalf("%s clean_inherited (%.3f) should beat cold_start (%.3f)", sched, clean.Accuracy, cold.Accuracy)
		}
		if unfenced.Accuracy >= cold.Accuracy {
			t.Fatalf("%s stale_replica_unfenced (%.3f) should degrade below cold_start (%.3f)", sched, unfenced.Accuracy, cold.Accuracy)
		}
		if fenced.StaleRejections != 1 || !fenced.FellBackToColdStart {
			t.Fatalf("%s stale_replica_fenced must reject stale and fall back to cold start: %+v", sched, fenced)
		}
		if fenced.Accuracy > cold.Accuracy {
			t.Fatalf("%s fenced stale_replica (%.3f) must NEVER beat clean cold_start (%.3f)", sched, fenced.Accuracy, cold.Accuracy)
		}
		if fenced.Accuracy != cold.Accuracy {
			t.Fatalf("%s fenced stale_replica (%.3f) should equal true cold_start (%.3f)", sched, fenced.Accuracy, cold.Accuracy)
		}
	}

	outage := byKey[string(ScheduleCorrelatedClusterOutage)+":"+string(ModeCleanInherited)]
	if !outage.QuorumLost || outage.ErrorCode != "quorum_lost" {
		t.Fatalf("correlated_cluster_outage must report quorum_lost: %+v", outage)
	}

	skew := byKey[string(ScheduleVersionSkew)+":"+string(ModeCleanInherited)]
	if skew.VersionSkewRejections != 1 || skew.ErrorCode != "version_skew" || !skew.FellBackToColdStart {
		t.Fatalf("version_skew must reject with version_skew and fall back: %+v", skew)
	}
}

func TestConstructiveReverseTransferSuiteAndRunAllEquivalence(t *testing.T) {
	rev, err := RunReverseTransferSuite()
	if err != nil {
		t.Fatalf("RunReverseTransferSuite: %v", err)
	}
	if len(rev) < 5 {
		t.Fatalf("expected at least 5 constructive reverse transfer scenarios, got %d", len(rev))
	}

	reversedCount := 0
	vanishedCount := 0
	for _, r := range rev {
		if !r.ExecutionMode.Valid() || !r.OriginKind.Valid() {
			t.Fatalf("invalid provenance on reverse transfer %+v", r)
		}
		switch r.Outcome {
		case OutcomeReversed:
			reversedCount++
			if !(r.TransferGain < 0 && r.InheritedAccuracy < r.ColdStartAccuracy) {
				t.Fatalf("reversed scenario %s must have negative transfer gain: %+v", r.Scenario, r)
			}
		case OutcomeVanished:
			vanishedCount++
			if r.TransferGain > 0 {
				t.Fatalf("vanished scenario %s must have <= 0 transfer gain: %+v", r.Scenario, r)
			}
		default:
			t.Fatalf("unexpected outcome %q in %s", r.Outcome, r.Scenario)
		}
	}
	if reversedCount == 0 || vanishedCount == 0 {
		t.Fatalf("expected both reversed (%d) and vanished (%d) regimes", reversedCount, vanishedCount)
	}

	// Verify RunAll() equivalence with independent calls and determinism.
	matrix, err := RunScheduleMatrix()
	if err != nil {
		t.Fatalf("RunScheduleMatrix: %v", err)
	}
	all1, err := RunAll()
	if err != nil {
		t.Fatalf("RunAll #1: %v", err)
	}
	all2, err := RunAll()
	if err != nil {
		t.Fatalf("RunAll #2: %v", err)
	}
	if !reflect.DeepEqual(all1.ScheduleMatrix, matrix) {
		t.Fatalf("RunAll().ScheduleMatrix differs from RunScheduleMatrix()")
	}
	if !reflect.DeepEqual(all1.ReverseTransfer, rev) {
		t.Fatalf("RunAll().ReverseTransfer differs from RunReverseTransferSuite()")
	}
	if !reflect.DeepEqual(all1, all2) {
		t.Fatalf("RunAll() is not deterministic across repeated calls")
	}
	if all1.ExecutionMode != spec.ModeCounterfactualReplay || all1.OriginKind != spec.OriginDeterministic {
		t.Fatalf("unexpected SuiteReport provenance: mode=%q origin=%q", all1.ExecutionMode, all1.OriginKind)
	}
	if !spec.IsValidSHA256(all1.CanonicalDigest) {
		t.Fatalf("invalid SuiteReport CanonicalDigest: %q", all1.CanonicalDigest)
	}
}

func TestWriteResultsAndConcurrentRaceSafety(t *testing.T) {
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := RunAll()
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent RunAll error: %v", err)
	}

	rep, err := RunAll()
	if err != nil {
		t.Fatalf("RunAll: %v", err)
	}
	tmp := t.TempDir()
	if err := WriteResults(tmp, rep); err != nil {
		t.Fatalf("WriteResults: %v", err)
	}
	for _, name := range []string{"runtime_transfer.json", "report.md", "SHA256SUMS"} {
		info, err := os.Stat(filepath.Join(tmp, name))
		if err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty %s: err=%v", name, err)
		}
	}
}
