package stats

import (
	"errors"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func TestEnumerate113GraphsAndReproducibility(t *testing.T) {
	graphs := Enumerate113Graphs()
	if len(graphs) != TotalDesignCount {
		t.Fatalf("len(Enumerate113Graphs()) = %d, want %d", len(graphs), TotalDesignCount)
	}

	// Verify exact protocol.md table counts: 1 + 4 + 12 + 32 + 64 = 113.
	counts := GraphCountsByOrder(graphs)
	wantCounts := [5]int{1, 4, 12, 32, 64}
	if counts != wantCounts {
		t.Fatalf("GraphCountsByOrder = %v, want %v", counts, wantCounts)
	}

	// Verify uniqueness, endpoint count (27), and reproducibility from (Mask, ChallengeEdges).
	seenIDs := make(map[string]struct{}, len(graphs))
	seenDigests := make(map[string]struct{}, len(graphs))
	endpointCount := 0
	basePlan := spec.ReferenceSampleEpisode().Plan

	for _, g := range graphs {
		if _, dup := seenIDs[g.DesignID]; dup {
			t.Fatalf("duplicate DesignID %q", g.DesignID)
		}
		seenIDs[g.DesignID] = struct{}{}
		if _, dup := seenDigests[g.CanonicalDigest]; dup {
			t.Fatalf("duplicate CanonicalDigest %q", g.CanonicalDigest)
		}
		seenDigests[g.CanonicalDigest] = struct{}{}
		if g.IsEndpoint {
			endpointCount++
		}

		// Reproduce from canonical edges.
		repro, err := ReproduceGraph(g.Mask, g.ChallengeEdges)
		if err != nil {
			t.Fatalf("ReproduceGraph(%s): %v", g.DesignID, err)
		}
		if repro.DesignID != g.DesignID || repro.CanonicalDigest != g.CanonicalDigest ||
			repro.EdgeBitmask != g.EdgeBitmask || !slices.Equal(repro.ChallengeEdges, g.ChallengeEdges) {
			t.Fatalf("ReproduceGraph mismatch for %s: got %+v, want %+v", g.DesignID, repro, g)
		}

		// Reproduce from reversed edge order to verify order invariance.
		revEdges := slices.Clone(g.ChallengeEdges)
		slices.Reverse(revEdges)
		reproRev, err := ReproduceGraph(g.Mask, revEdges)
		if err != nil {
			t.Fatalf("ReproduceGraph reversed(%s): %v", g.DesignID, err)
		}
		if reproRev.CanonicalDigest != g.CanonicalDigest {
			t.Fatalf("reversed edge order changed CanonicalDigest for %s", g.DesignID)
		}

		// Validate compatibility with spec.RunPlan.
		plan := basePlan
		plan.ControlMask = g.Mask
		plan.ReviewMode = g.ReviewMode
		plan.ChallengeEdges = slices.Clone(g.ChallengeEdges)
		if err := plan.Validate(); err != nil {
			t.Fatalf("RunPlan.Validate() failed for design %s: %v", g.DesignID, err)
		}
	}

	if endpointCount != DistinctEndpointCount {
		t.Fatalf("endpointCount inside 113 graphs = %d, want %d", endpointCount, DistinctEndpointCount)
	}

	// Deterministic across repeated invocations.
	again := Enumerate113Graphs()
	for i := range graphs {
		if graphs[i].CanonicalDigest != again[i].CanonicalDigest {
			t.Fatalf("non-deterministic graph order at index %d", i)
		}
	}
}

func TestLogical32To27CollapseAndMatrixCounts(t *testing.T) {
	report, err := EvaluateLogicalCollapse()
	if err != nil {
		t.Fatalf("EvaluateLogicalCollapse: %v", err)
	}
	if report.LogicalCount != LogicalConditionCount {
		t.Fatalf("LogicalCount = %d, want %d", report.LogicalCount, LogicalConditionCount)
	}
	if report.DistinctCount != DistinctEndpointCount {
		t.Fatalf("DistinctCount = %d, want %d", report.DistinctCount, DistinctEndpointCount)
	}
	if !report.AllIn113 {
		t.Fatal("expected all 27 distinct endpoints to belong to the 113 graphs")
	}
	if len(report.CollapsedPairs) != 5 {
		t.Fatalf("CollapsedPairs count = %d, want 5", len(report.CollapsedPairs))
	}
	var collapsedCodes []string
	for _, cp := range report.CollapsedPairs {
		collapsedCodes = append(collapsedCodes, cp.MaskCode)
	}
	wantCollapsed := []string{"none", "D", "N", "L", "C"}
	if !slices.Equal(collapsedCodes, wantCollapsed) {
		t.Fatalf("CollapsedPairs codes = %v, want %v", collapsedCodes, wantCollapsed)
	}

	// Every one of the 32 logical conditions must produce a valid spec.RunPlan.
	basePlan := spec.ReferenceSampleEpisode().Plan
	for _, cond := range report.Conditions {
		plan := basePlan
		plan.ControlMask = cond.Mask
		plan.ReviewMode = cond.ReviewMode
		plan.ChallengeEdges = slices.Clone(cond.Graph.ChallengeEdges)
		if err := plan.Validate(); err != nil {
			t.Fatalf("logical condition (%s, %s) failed RunPlan.Validate: %v", cond.MaskCode, cond.ReviewMode, err)
		}
	}

	summary, err := ComputeProtocolMatrixSummary()
	if err != nil {
		t.Fatalf("ComputeProtocolMatrixSummary: %v", err)
	}
	if summary.ScheduledConditionsPerWorld != 21696 {
		t.Fatalf("ScheduledConditionsPerWorld = %d, want 21696", summary.ScheduledConditionsPerWorld)
	}
	if summary.CrossedTraces21Logical != 672 || summary.CrossedTraces21Distinct != 567 {
		t.Fatalf("crossed 21 traces = (%d, %d), want (672, 567)", summary.CrossedTraces21Logical, summary.CrossedTraces21Distinct)
	}
}

func TestSampleEpisodeGraphAndEdgeAdditions(t *testing.T) {
	ep := spec.ReferenceSampleEpisode()
	g, err := ReproduceGraph(ep.Plan.ControlMask, ep.Plan.ChallengeEdges)
	if err != nil {
		t.Fatalf("ReproduceGraph(ReferenceSampleEpisode): %v", err)
	}
	if g.MaskCode != "DLC" || g.EdgeCount != 2 || g.IsEndpoint {
		t.Fatalf("unexpected sample graph attributes: %+v", g)
	}

	// Verify single-edge addition contrasts grouped by prior edge count (0..5).
	additions := EnumerateEdgeAdditions()
	var byPrior [6]int
	for _, add := range additions {
		byPrior[add.PriorEdgeCount]++
	}
	wantByPrior := [6]int{24, 54, 72, 60, 30, 6}
	if byPrior != wantByPrior {
		t.Fatalf("edge additions by prior count = %v, want %v", byPrior, wantByPrior)
	}
}

func TestReproduceGraphValidationErrors(t *testing.T) {
	maskDN := spec.ControlMask{Depth: true, Noise: true}

	// Unpaired one-way edge must be rejected.
	if _, err := ReproduceGraph(maskDN, []spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchNoise}}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("unpaired edge error = %v, want ErrInvalidContract", err)
	}

	// Inactive endpoint in mask must be rejected.
	if _, err := ReproduceGraph(maskDN, []spec.ChallengeEdge{
		{From: spec.SwitchDepth, To: spec.SwitchLateral},
		{From: spec.SwitchLateral, To: spec.SwitchDepth},
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("inactive control edge error = %v, want ErrInvalidContract", err)
	}

	// Self-loop must be rejected.
	if _, err := ReproduceGraph(maskDN, []spec.ChallengeEdge{{From: spec.SwitchDepth, To: spec.SwitchDepth}}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("self-loop error = %v, want ErrInvalidContract", err)
	}

	// Duplicate directed edge must be rejected.
	if _, err := ReproduceGraph(maskDN, []spec.ChallengeEdge{
		{From: spec.SwitchDepth, To: spec.SwitchNoise},
		{From: spec.SwitchDepth, To: spec.SwitchNoise},
		{From: spec.SwitchNoise, To: spec.SwitchDepth},
	}); !errors.Is(err, spec.ErrInvalidContract) {
		t.Fatalf("duplicate edge error = %v, want ErrInvalidContract", err)
	}

	// Exceeding 12 directed edges must be rejected with ErrBudgetExceeded.
	tooMany := make([]spec.ChallengeEdge, 13)
	if _, err := ReproduceGraph(spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}, tooMany); !errors.Is(err, spec.ErrBudgetExceeded) {
		t.Fatalf(">12 edges error = %v, want ErrBudgetExceeded", err)
	}
}
