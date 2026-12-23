package trefoil18

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestProposedTrefoil18Invariants(t *testing.T) {
	g, err := BuildProposedTrefoil18()
	if err != nil {
		t.Fatalf("BuildProposedTrefoil18: %v", err)
	}
	inv, err := VerifyProposedTrefoil18(g)
	if err != nil {
		t.Fatalf("VerifyProposedTrefoil18: %v", err)
	}

	if inv.VertexCount != 18 {
		t.Fatalf("VertexCount = %d, want 18", inv.VertexCount)
	}
	if inv.EdgeCount != 45 {
		t.Fatalf("EdgeCount = %d, want 45", inv.EdgeCount)
	}
	if inv.SelfLoopCount != 0 || inv.MultiEdgeCount != 0 {
		t.Fatalf("unexpected self-loops (%d) or multiedges (%d)", inv.SelfLoopCount, inv.MultiEdgeCount)
	}
	if !inv.IsRegular || inv.RegularDegree != 5 || inv.MinDegree != 5 || inv.MaxDegree != 5 {
		t.Fatalf("expected 5-regular graph, got regular=%v min=%d max=%d", inv.IsRegular, inv.MinDegree, inv.MaxDegree)
	}
	for v, deg := range inv.Degrees {
		if deg != 5 {
			t.Fatalf("vertex %d degree = %d, want 5", v, deg)
		}
	}
	if inv.TriangleCount != 24 {
		t.Fatalf("TriangleCount = %d, want 24", inv.TriangleCount)
	}
	if !inv.Connected || inv.ComponentCount != 1 {
		t.Fatalf("expected connected single component, got connected=%v count=%d", inv.Connected, inv.ComponentCount)
	}
	if inv.Diameter <= 0 || inv.Radius <= 0 || inv.ReachablePairs != 153 || inv.TotalPairs != 153 {
		t.Fatalf("unexpected shortest-path stats: diameter=%d radius=%d reachable=%d/%d", inv.Diameter, inv.Radius, inv.ReachablePairs, inv.TotalPairs)
	}
	if inv.ExactKappa != 5 {
		t.Fatalf("ExactKappa = %d, want 5", inv.ExactKappa)
	}

	// Independent cross-check of triangle count via trace(A^3) / 6.
	var adj [18][18]int
	for _, e := range g.Edges {
		adj[e.U][e.V] = 1
		adj[e.V][e.U] = 1
	}
	var a2 [18][18]int
	for i := range 18 {
		for j := range 18 {
			s := 0
			for k := range 18 {
				s += adj[i][k] * adj[k][j]
			}
			a2[i][j] = s
		}
	}
	traceA3 := 0
	for i := range 18 {
		for k := range 18 {
			traceA3 += a2[i][k] * adj[k][i]
		}
	}
	if traceA3/6 != inv.TriangleCount {
		t.Fatalf("trace(A^3)/6 = %d != TriangleCount %d", traceA3/6, inv.TriangleCount)
	}

	// Independent cross-check of exact edge count breakdown: 36 internal + 9 external.
	internal, external := 0, 0
	for _, e := range g.Edges {
		if g.Vertices[e.U].Neighborhood == g.Vertices[e.V].Neighborhood {
			internal++
		} else {
			external++
		}
	}
	if internal != 36 || external != 9 {
		t.Fatalf("edge breakdown internal=%d external=%d, want 36 and 9", internal, external)
	}
}

func TestExhaustive4047CatalogAndFiveNeighborCuts(t *testing.T) {
	g, err := BuildProposedTrefoil18()
	if err != nil {
		t.Fatalf("BuildProposedTrefoil18: %v", err)
	}
	cat, err := RunExhaustiveLossCatalog(g, CapacityNative)
	if err != nil {
		t.Fatalf("RunExhaustiveLossCatalog: %v", err)
	}

	if cat.NonEmptySubsets != 4047 || cat.TotalStates != 4048 {
		t.Fatalf("subset counts nonEmpty=%d total=%d, want 4047 and 4048", cat.NonEmptySubsets, cat.TotalStates)
	}
	if cat.CrossValidationMismatches != 0 {
		t.Fatalf("CrossValidationMismatches = %d, want 0", cat.CrossValidationMismatches)
	}
	expectedCounts := [5]int{1, 18, 153, 816, 3060}
	for k := range 5 {
		if cat.ByK[k].SubsetCount != expectedCounts[k] {
			t.Fatalf("ByK[%d].SubsetCount = %d, want %d", k, cat.ByK[k].SubsetCount, expectedCounts[k])
		}
		if cat.ByK[k].ConnectedCount != expectedCounts[k] || cat.ByK[k].DisconnectedCount != 0 {
			t.Fatalf("Trefoil-18 expected 100%% connected at k=%d, got connected=%d disconnected=%d",
				k, cat.ByK[k].ConnectedCount, cat.ByK[k].DisconnectedCount)
		}
		if cat.ByK[k].WorstMinSurvivingDegree <= 0 {
			t.Fatalf("Trefoil-18 at k=%d unexpected zero min degree: %d", k, cat.ByK[k].WorstMinSurvivingDegree)
		}
		if cat.ByK[k].PeakBetweennessLoad <= 0 {
			t.Fatalf("Trefoil-18 at k=%d expected positive betweenness load", k)
		}
	}
	if !cat.AllThrough4Connected || cat.ExactConnectivityKappa != 5 || cat.VerifiedLowerBoundKappa != 5 {
		t.Fatalf("unexpected connectivity proof: all4=%v kappa=%d lb=%d",
			cat.AllThrough4Connected, cat.ExactConnectivityKappa, cat.VerifiedLowerBoundKappa)
	}

	sweep, err := DemonstrateFiveNeighborCuts(g, CapacityNative)
	if err != nil {
		t.Fatalf("DemonstrateFiveNeighborCuts: %v", err)
	}
	if !sweep.All18AreIsolating5 || !sweep.All18LeaveRestConn || sweep.ProvenKappa != 5 {
		t.Fatalf("5-neighbor cut sweep failed: isolating5=%v rest12=%v kappa=%d",
			sweep.All18AreIsolating5, sweep.All18LeaveRestConn, sweep.ProvenKappa)
	}
	pc := sweep.PrimaryCut
	if pc.TargetVertex != 0 || pc.CutSize != 5 || pc.Connected || !pc.TargetIsSingleton || !pc.Remaining12Connected {
		t.Fatalf("primary cut N(0) failed: %+v", pc)
	}
	if pc.TargetSurvivingDegree != 0 || pc.SurvivingCount != 13 || pc.OtherSurvivingCount != 12 {
		t.Fatalf("primary cut N(0) counts unexpected: %+v", pc)
	}
	if pc.StrandedServiceFraction <= 0 {
		t.Fatalf("expected positive stranded service fraction for isolated singleton N(0), got %f", pc.StrandedServiceFraction)
	}
}

func TestSeededRewiresCentralHubAndFullStudyDeterminism(t *testing.T) {
	rep1, err := RunFullStudy(StudyConfig{})
	if err != nil {
		t.Fatalf("RunFullStudy #1: %v", err)
	}
	rep2, err := RunFullStudy(StudyConfig{})
	if err != nil {
		t.Fatalf("RunFullStudy #2: %v", err)
	}

	if rep1.ReportDigest != rep2.ReportDigest {
		t.Fatalf("ReportDigest not deterministic: %s != %s", rep1.ReportDigest, rep2.ReportDigest)
	}
	if len(rep1.SeededRewires) < 5 {
		t.Fatalf("expected >= 5 seeded rewires, got %d", len(rep1.SeededRewires))
	}

	seenDigests := map[string]struct{}{rep1.Trefoil.Invariants.GraphDigest: {}}
	for i, rw := range rep1.SeededRewires {
		inv := rw.Invariants
		cat := rw.Catalog
		if inv.VertexCount != 18 || inv.EdgeCount != 45 || !inv.IsRegular || inv.RegularDegree != 5 || !inv.Connected {
			t.Fatalf("rewire[%d] invalid 5-regular connected invariants: %+v", i, inv)
		}
		if inv.SelfLoopCount != 0 || inv.MultiEdgeCount != 0 {
			t.Fatalf("rewire[%d] has self-loops or multiedges", i)
		}
		if _, dup := seenDigests[inv.GraphDigest]; dup {
			t.Fatalf("rewire[%d] duplicate graph digest %s", i, inv.GraphDigest)
		}
		seenDigests[inv.GraphDigest] = struct{}{}
		if cat.TotalStates != 4048 || cat.NonEmptySubsets != 4047 || cat.CrossValidationMismatches != 0 {
			t.Fatalf("rewire[%d] catalog mismatch: %+v", i, cat)
		}
	}

	// Verify Central Hub invariants, k=1 SPOF, and equal-total-capacity comparison.
	hubInv := rep1.CentralHub.Invariants
	hubCat := rep1.CentralHub.Catalog
	if hubInv.VertexCount != 18 || hubInv.EdgeCount != 17 || hubInv.MaxDegree != 17 || hubInv.MinDegree != 1 || hubInv.ExactKappa != 1 {
		t.Fatalf("Central Hub invariants unexpected: %+v", hubInv)
	}
	if hubCat.ByK[1].DisconnectedCount != 1 || hubCat.ByK[1].TotalSingletonsAcrossSubsets != 17 {
		t.Fatalf("Central Hub k=1 SPOF unexpected: %+v", hubCat.ByK[1])
	}
	if !rep1.CapacityComparison.CentralHubSPOFAtK1 || !rep1.CapacityComparison.HubCongestedNative || !rep1.CapacityComparison.HubCongestedEqualTot {
		t.Fatalf("Central Hub capacity/SPOF flags unexpected: %+v", rep1.CapacityComparison)
	}

	// Verify Macro-Failure Drills.
	if len(rep1.MacroDrills.WholeNeighborhoodX) != len(rep1.SeededRewires)+2 {
		t.Fatalf("unexpected WholeNeighborhoodX result count: %d", len(rep1.MacroDrills.WholeNeighborhoodX))
	}
	trefoilWhole := rep1.MacroDrills.WholeNeighborhoodX[0]
	if !trefoilWhole.Connected || trefoilWhole.SurvivingCount != 12 || trefoilWhole.MinSurvivingDegree != 4 || trefoilWhole.StrandedServiceFraction != 0 {
		t.Fatalf("Trefoil whole-neighborhood X loss unexpected: %+v", trefoilWhole)
	}
	hubWhole := rep1.MacroDrills.WholeNeighborhoodX[len(rep1.MacroDrills.WholeNeighborhoodX)-1]
	if hubWhole.Connected || hubWhole.SingletonCount != 12 || hubWhole.StrandedServiceFraction != 1.0 {
		t.Fatalf("Central Hub whole-neighborhood X loss unexpected: %+v", hubWhole)
	}

	foundConnZero18, foundConnZero12, foundRemediated := false, false, false
	for _, sc := range rep1.MacroDrills.SharedProviderXYZ {
		switch sc.ScenarioID {
		case "connected_zero_usable_evidence_18_nodes":
			foundConnZero18 = true
			if !sc.CounterexampleConnNoEvid || !sc.Connected || sc.ReachableDistinctSources != 0 || sc.ServiceableTasks != 0 || sc.StrandedServiceFraction != 1.0 {
				t.Fatalf("18-node connected-zero-evidence counterexample unexpected: %+v", sc)
			}
		case "connected_zero_usable_evidence_12_controls":
			foundConnZero12 = true
			if !sc.CounterexampleConnNoEvid || !sc.Connected || sc.SurvivingCount != 12 || sc.ReachableDistinctSources != 0 || sc.ServiceableTasks != 0 {
				t.Fatalf("12-control connected-zero-evidence counterexample unexpected: %+v", sc)
			}
		case "remediated_split_camera_primary_lost":
			foundRemediated = true
			if sc.ReachableDistinctSources != 3 || sc.ServiceableTasks != 24 || sc.StrandedServiceFraction != 0 {
				t.Fatalf("remediated split-camera scenario unexpected: %+v", sc)
			}
		}
	}
	if !foundConnZero18 || !foundConnZero12 || !foundRemediated {
		t.Fatalf("missing expected shared-provider scenarios: 18=%v 12=%v rem=%v", foundConnZero18, foundConnZero12, foundRemediated)
	}

	foundDualLogical, foundDualColocated, foundPartitioned := false, false, false
	for _, rg := range rep1.MacroDrills.DualCoordinatorAndSplit {
		switch rg.RegimeID {
		case "dual_coordinator_lost_logical":
			foundDualLogical = true
			if !rg.Connected || !rg.SharedMutationsSuspended || !rg.LocalReadsPreserved || rg.LocalServiceFraction != 1.0 || rg.FederationTasksSucceeded != 0 {
				t.Fatalf("dual_coordinator_lost_logical unexpected: %+v", rg)
			}
		case "dual_coordinator_lost_colocated_slots":
			foundDualColocated = true
			if !rg.Connected || rg.SurvivingCount != 16 || !rg.SharedMutationsSuspended || !rg.LocalReadsPreserved || rg.LocalServiceFraction != 1.0 {
				t.Fatalf("dual_coordinator_lost_colocated_slots unexpected: %+v", rg)
			}
		case "partitioned_neighborhoods_local_ok":
			foundPartitioned = true
			if rg.Connected || rg.ComponentCount != 3 || rg.LocalServiceFraction != 1.0 || rg.FederationTasksSucceeded != 0 {
				t.Fatalf("partitioned_neighborhoods_local_ok unexpected: %+v", rg)
			}
		}
	}
	if !foundDualLogical || !foundDualColocated || !foundPartitioned {
		t.Fatalf("missing coordinator/partition drill regimes: logical=%v colocated=%v part=%v",
			foundDualLogical, foundDualColocated, foundPartitioned)
	}

	// Verify JSON, canonical JSON, CSV, and Markdown exports and byte-for-byte determinism.
	json1, err := ExportReportJSON(rep1)
	if err != nil {
		t.Fatalf("ExportReportJSON: %v", err)
	}
	json2, err := ExportReportJSON(rep2)
	if err != nil {
		t.Fatalf("ExportReportJSON #2: %v", err)
	}
	if !bytes.Equal(json1, json2) {
		t.Fatalf("ExportReportJSON bytes differ across identical deterministic runs")
	}
	if !json.Valid(json1) {
		t.Fatalf("ExportReportJSON produced invalid JSON")
	}

	canon1, err := ExportCanonicalReportJSON(rep1)
	if err != nil {
		t.Fatalf("ExportCanonicalReportJSON: %v", err)
	}
	canon2, err := ExportCanonicalReportJSON(rep2)
	if err != nil {
		t.Fatalf("ExportCanonicalReportJSON #2: %v", err)
	}
	if !bytes.Equal(canon1, canon2) {
		t.Fatalf("ExportCanonicalReportJSON bytes differ across runs")
	}

	catCSV, err := ExportCatalogCSV(rep1.Trefoil.Catalog)
	if err != nil {
		t.Fatalf("ExportCatalogCSV: %v", err)
	}
	csvRows, err := csv.NewReader(bytes.NewReader(catCSV)).ReadAll()
	if err != nil {
		t.Fatalf("parse catalog CSV: %v", err)
	}
	if len(csvRows) != 1+4048 {
		t.Fatalf("catalog CSV row count = %d, want 4049 (header + 4048 states)", len(csvRows))
	}

	compCSV, err := ExportComparisonCSV(rep1)
	if err != nil {
		t.Fatalf("ExportComparisonCSV: %v", err)
	}
	compRows, err := csv.NewReader(bytes.NewReader(compCSV)).ReadAll()
	if err != nil {
		t.Fatalf("parse comparison CSV: %v", err)
	}
	if len(compRows) != 1+2+len(rep1.SeededRewires) {
		t.Fatalf("comparison CSV row count = %d, want %d", len(compRows), 1+2+len(rep1.SeededRewires))
	}

	md, err := ExportReportMarkdown(rep1)
	if err != nil {
		t.Fatalf("ExportReportMarkdown: %v", err)
	}
	if !strings.Contains(md, "Trefoil-18 Topology Audit") ||
		!strings.Contains(md, "4,047-Subset") ||
		!strings.Contains(md, "Hub Capacity & Equal-Total-Capacity Comparison") {
		t.Fatalf("Markdown output missing expected headings")
	}
	t.Logf("\n%s", md)
}

func TestNoGlobalMathRandImport(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, entry.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range f.Imports {
			unq, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote %s: %v", entry.Name(), err)
			}
			if unq == "math/rand" {
				t.Fatalf("forbidden global math/rand import in %s", entry.Name())
			}
		}
	}
}

func TestErrorPathsAndValidation(t *testing.T) {
	verts := DefaultTrefoilVertices()

	// Self-loop rejected.
	if _, err := NewEdge(3, 3); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("expected ErrInvalidGraph on self-loop, got %v", err)
	}
	if _, err := NewGraphFromEdges("bad", "trefoil18", 0, verts, []Edge{{U: 2, V: 2}}, nil, -1); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("expected ErrInvalidGraph on NewGraphFromEdges self-loop, got %v", err)
	}

	// Multiedge rejected.
	if _, err := NewGraphFromEdges("dup", "trefoil18", 0, verts, []Edge{{U: 0, V: 1}, {U: 1, V: 0}}, nil, -1); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("expected ErrInvalidGraph on multiedge, got %v", err)
	}

	// Out-of-range vertex rejected.
	if _, err := NewGraphFromEdges("oor", "trefoil18", 0, verts, []Edge{{U: 0, V: 99}}, nil, -1); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("expected ErrInvalidGraph on out-of-range vertex, got %v", err)
	}

	// Traversal mismatch detection verified.
	var alive [TrefoilVertexCount]bool
	alive[0], alive[1] = true, true
	a := TraversalResult{Algorithm: "bfs", SurvivingCount: 2, Connected: true, ComponentCount: 1, ComponentSizes: []int{2}}
	b := TraversalResult{Algorithm: "dfs", SurvivingCount: 2, Connected: false, ComponentCount: 2, ComponentSizes: []int{1, 1}}
	b.ComponentOf[1] = 1
	if err := compareTraversals(a, b, alive); !errors.Is(err, ErrTraversalMismatch) {
		t.Fatalf("expected ErrTraversalMismatch, got %v", err)
	}

	// Rewire config errors (too few seeds, duplicate seeds).
	if _, err := GenerateSeededRewires([]uint64{1, 2}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig on <5 seeds, got %v", err)
	}
	if _, err := GenerateSeededRewires([]uint64{1, 2, 3, 4, 4}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig on duplicate seeds, got %v", err)
	}

	// Invalid subset loss inputs and invalid capacity mode.
	g, err := BuildProposedTrefoil18()
	if err != nil {
		t.Fatalf("BuildProposedTrefoil18: %v", err)
	}
	if _, err := EvaluateSubsetLoss(g, []int{1, 1}, CapacityNative); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig on duplicate removed vertex, got %v", err)
	}
	if _, err := RunFullStudy(StudyConfig{CapacityMode: CapacityMode("bogus")}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig on bogus capacity mode, got %v", err)
	}
	// VerifyProposedTrefoil18 rejects non-Trefoil rewire and Central Hub.
	rw, err := GenerateSeeded5RegularRewire(101)
	if err != nil {
		t.Fatalf("GenerateSeeded5RegularRewire: %v", err)
	}
	if _, err := VerifyProposedTrefoil18(rw); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("expected ErrInvalidGraph on rewire verified as proposed Trefoil, got %v", err)
	}
	hub, err := BuildCentralHub18(CapacityNative)
	if err != nil {
		t.Fatalf("BuildCentralHub18: %v", err)
	}
	if _, err := VerifyProposedTrefoil18(hub); !errors.Is(err, ErrInvalidGraph) {
		t.Fatalf("expected ErrInvalidGraph on hub verified as proposed Trefoil, got %v", err)
	}

	// Verify errant bogus inputs to exporters.
	if _, err := ExportReportJSON(nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig on nil StudyReport, got %v", err)
	}
	if _, err := ExportCatalogCSV(nil); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig on nil LossCatalog, got %v", err)
	}
}
