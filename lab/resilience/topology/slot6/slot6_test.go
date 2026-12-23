package slot6

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func TestCanonicalSlotAndMaskParityWithResiliencePackages(t *testing.T) {
	slots := NeighborhoodSlots()
	if !slices.Equal(slots[:], router.NeighborhoodSlots()) {
		t.Fatalf("slot order %v != router.NeighborhoodSlots() %v", slots, router.NeighborhoodSlots())
	}
	if !slices.Equal(slots[:], faults.NeighborhoodSlots()) {
		t.Fatalf("slot order %v != faults.NeighborhoodSlots() %v", slots, faults.NeighborhoodSlots())
	}

	for mask := range uint8(MaskCount) {
		online, err := MaskToOnline(mask)
		if err != nil {
			t.Fatalf("MaskToOnline(%d): %v", mask, err)
		}
		var gotOffline []spec.SlotID
		for i, on := range online {
			if !on {
				gotOffline = append(gotOffline, slots[i])
			}
		}
		wantOffline, err := faults.OutageSubsetForMask(mask)
		if err != nil {
			t.Fatalf("faults.OutageSubsetForMask(%d): %v", mask, err)
		}
		if !slices.Equal(gotOffline, wantOffline) {
			t.Fatalf("mask %d offline slots %v != faults.OutageSubsetForMask %v", mask, gotOffline, wantOffline)
		}
		roundtripMask, err := MaskForSlots(gotOffline...)
		if err != nil {
			t.Fatalf("MaskForSlots(%v): %v", gotOffline, err)
		}
		if roundtripMask != mask {
			t.Fatalf("MaskForSlots(%v) = %d, want %d", gotOffline, roundtripMask, mask)
		}
	}
}

func TestCanonicalTopologiesVerificationFromScratch(t *testing.T) {
	topos, err := CanonicalTopologies()
	if err != nil {
		t.Fatalf("CanonicalTopologies(): %v", err)
	}
	if len(topos) != 4 {
		t.Fatalf("len(CanonicalTopologies()) = %d, want 4", len(topos))
	}

	want := []struct {
		kind        TopologyKind
		edges       int
		minDeg      int
		maxDeg      int
		regular     bool
		triangles   int
		kappa       int
		diameter    int
		meanSP      float64
		maxBetween  float64
		wantDegrees [SlotCount]int
	}{
		{
			kind:        TopologyStar,
			edges:       5,
			minDeg:      1,
			maxDeg:      5,
			regular:     false,
			triangles:   0,
			kappa:       1,
			diameter:    2,
			meanSP:      25.0 / 15.0,
			maxBetween:  10.0,
			wantDegrees: [SlotCount]int{5, 1, 1, 1, 1, 1},
		},
		{
			kind:        TopologyRing,
			edges:       6,
			minDeg:      2,
			maxDeg:      2,
			regular:     true,
			triangles:   0,
			kappa:       2,
			diameter:    3,
			meanSP:      27.0 / 15.0,
			maxBetween:  2.0,
			wantDegrees: [SlotCount]int{2, 2, 2, 2, 2, 2},
		},
		{
			kind:        TopologyOctahedron,
			edges:       12,
			minDeg:      4,
			maxDeg:      4,
			regular:     true,
			triangles:   8,
			kappa:       4,
			diameter:    2,
			meanSP:      18.0 / 15.0,
			maxBetween:  0.5,
			wantDegrees: [SlotCount]int{4, 4, 4, 4, 4, 4},
		},
		{
			kind:        TopologyComplete,
			edges:       15,
			minDeg:      5,
			maxDeg:      5,
			regular:     true,
			triangles:   20,
			kappa:       5,
			diameter:    1,
			meanSP:      1.0,
			maxBetween:  0.0,
			wantDegrees: [SlotCount]int{5, 5, 5, 5, 5, 5},
		},
	}

	for i, topo := range topos {
		w := want[i]
		in := topo.Intact()
		if in.Kind != w.kind {
			t.Fatalf("topo[%d].Kind = %q, want %q", i, in.Kind, w.kind)
		}
		if in.EdgeCount != w.edges || in.MinDegree != w.minDeg || in.MaxDegree != w.maxDeg ||
			in.IsRegular != w.regular || in.TriangleCount != w.triangles || in.MinVertexCut != w.kappa ||
			in.Diameter != w.diameter || in.Degrees != w.wantDegrees {
			t.Fatalf("%s intact summary mismatch: got %+v, want %+v", w.kind, in, w)
		}
		if math.Abs(in.MeanShortestPath-w.meanSP) > 1e-9 {
			t.Fatalf("%s mean shortest path = %.9f, want %.9f", w.kind, in.MeanShortestPath, w.meanSP)
		}
		if math.Abs(in.MaxBetweenness-w.maxBetween) > 1e-9 {
			t.Fatalf("%s max betweenness = %.9f, want %.9f", w.kind, in.MaxBetweenness, w.maxBetween)
		}
		if err := topo.VerifyCounts(w.edges, w.minDeg, w.maxDeg, w.triangles, w.kappa); err != nil {
			t.Fatalf("%s VerifyCounts failed: %v", w.kind, err)
		}
	}

	// Verify Octahedron omits exclusively antipodal pairs (0,1), (2,3), (4,5).
	octa := topos[2]
	forbidden := map[[2]int]bool{{0, 1}: true, {2, 3}: true, {4, 5}: true}
	for _, e := range octa.Edges() {
		if forbidden[[2]int{e.U, e.V}] {
			t.Fatalf("Octahedron unexpectedly contains antipodal edge (%d,%d)", e.U, e.V)
		}
	}
}

func TestExhaustive64SubsetsCrossValidationAndCombinatorics(t *testing.T) {
	cat, err := BuildDefaultCatalog()
	if err != nil {
		t.Fatalf("BuildDefaultCatalog(): %v", err)
	}
	if cat.TotalEvaluatedMasks != 4*MaskCount {
		t.Fatalf("TotalEvaluatedMasks = %d, want %d", cat.TotalEvaluatedMasks, 4*MaskCount)
	}
	if !cat.All256TraversalsOK {
		t.Fatal("expected BFS/DFS/Union-Find agreement across all 256 subsets")
	}

	wantBinomialSubsets := []int{1, 6, 15, 20, 15, 6, 1}
	wantConnectedByKind := map[TopologyKind][]int{
		TopologyStar:       {1, 5, 10, 10, 5, 6, 0},
		TopologyRing:       {1, 6, 6, 6, 6, 6, 0},
		TopologyOctahedron: {1, 6, 15, 20, 12, 6, 0},
		TopologyComplete:   {1, 6, 15, 20, 15, 6, 0},
	}

	for _, tc := range cat.Topologies {
		if !tc.All64TraversalsAgreed {
			t.Fatalf("%s failed All64TraversalsAgreed", tc.Intact.Kind)
		}
		if len(tc.Subsets) != MaskCount {
			t.Fatalf("%s subsets = %d, want %d", tc.Intact.Kind, len(tc.Subsets), MaskCount)
		}
		if len(tc.ByLossCount) != SlotCount+1 {
			t.Fatalf("%s ByLossCount len = %d, want %d", tc.Intact.Kind, len(tc.ByLossCount), SlotCount+1)
		}

		for k := 0; k <= SlotCount; k++ {
			ls := tc.ByLossCount[k]
			if ls.SubsetCount != wantBinomialSubsets[k] {
				t.Fatalf("%s k=%d SubsetCount = %d, want %d", tc.Intact.Kind, k, ls.SubsetCount, wantBinomialSubsets[k])
			}
			wantConn := wantConnectedByKind[tc.Intact.Kind][k]
			if ls.ConnectedCount != wantConn {
				t.Fatalf("%s k=%d ConnectedCount = %d, want %d", tc.Intact.Kind, k, ls.ConnectedCount, wantConn)
			}
		}

		// Verify per-subset invariants across all 64 masks.
		for mask := range uint8(MaskCount) {
			ev := tc.Subsets[mask]
			c := ev.Connectivity
			if !c.TraversalAgreement || !c.BFSAgreed || !c.DFSAgreed || !c.UnionFindAgreed {
				t.Fatalf("%s mask %d failed traversal agreement", tc.Intact.Kind, mask)
			}

			// Verify singleton definition: explicitly surviving vertices of degree 0.
			degZeroCount := 0
			for _, v := range c.SurvivingVertices {
				if c.SurvivingDegrees[v] == 0 {
					degZeroCount++
				}
			}
			if c.IsolatedSingletonCount != degZeroCount {
				t.Fatalf("%s mask %d singletons %d != degree-0 count %d", tc.Intact.Kind, mask, c.IsolatedSingletonCount, degZeroCount)
			}

			// Verify Brandes edge-load conservation law: sum_e L(e) == TotalPathLength.
			// Verify Brandes edge-load conservation law: sum_e L(e) == TotalPathLength.
			online, err := MaskToOnline(mask)
			if err != nil {
				t.Fatalf("MaskToOnline(%d): %v", mask, err)
			}
			var topo *Topology
			switch tc.Intact.Kind {
			case TopologyStar:
				topo, _ = Star()
			case TopologyRing:
				topo, _ = Ring()
			case TopologyOctahedron:
				topo, _ = Octahedron()
			case TopologyComplete:
				topo, _ = Complete()
			}
			sp := computeShortestPathsAndBetweenness(topo.adjList, online)
			sumEdgeLoad := 0.0
			for _, load := range sp.edgeLoads {
				sumEdgeLoad += load
			}
			if math.Abs(sumEdgeLoad-float64(ev.TotalPathLength)) > 1e-9 {
				t.Fatalf("%s mask %d edge load sum %.6f != TotalPathLength %d",
					tc.Intact.Kind, mask, sumEdgeLoad, ev.TotalPathLength)
			}

			sumPairDist := 0
			for _, v := range c.SurvivingVertices {
				sumPairDist += c.SurvivingDegrees[v]
			}
			if sumPairDist != 2*c.SurvivingEdgeCount {
				t.Fatalf("%s mask %d surviving degree sum %d != 2*edges %d", tc.Intact.Kind, mask, sumPairDist, 2*c.SurvivingEdgeCount)
			}
			if c.EmptySurvivorSet {
				if c.SurvivingCount != 0 || ev.Service.ServiceableTaskCount != 0 ||
					ev.Native.SurvivingAggregateCapacity != 0 || ev.EqualTotal.SurvivingAggregateCapacity != 0 {
					t.Fatalf("%s mask %d empty survivor set must provide zero service", tc.Intact.Kind, mask)
				}
			}
		}
	}
}

func TestDiagnosticCounterexamplesCutsAndObserverPartitions(t *testing.T) {
	cat, err := BuildDefaultCatalog()
	if err != nil {
		t.Fatalf("BuildDefaultCatalog(): %v", err)
	}
	byKind := make(map[TopologyKind]TopologyCatalog, len(cat.Topologies))
	for _, tc := range cat.Topologies {
		byKind[tc.Intact.Kind] = tc
	}

	// 1. Star hub removal (mask for P = 0x01): k=1 cuts Star into 5 degree-0 singletons.
	maskP, _ := MaskForSlots(spec.SlotPrimary)
	starHubLoss := byKind[TopologyStar].Subsets[maskP]
	if starHubLoss.Connectivity.ComponentCount != 5 || starHubLoss.Connectivity.IsolatedSingletonCount != 5 {
		t.Fatalf("Star hub loss expected 5 singletons, got comps=%d singletons=%d",
			starHubLoss.Connectivity.ComponentCount, starHubLoss.Connectivity.IsolatedSingletonCount)
	}
	if starHubLoss.Service.ServiceableTaskCount != 1 || starHubLoss.Service.TopologyStrandedTaskCount != 3 {
		t.Fatalf("Star hub loss expected 1 local task (A) + 3 stranded tasks, got serv=%d stranded=%d",
			starHubLoss.Service.ServiceableTaskCount, starHubLoss.Service.TopologyStrandedTaskCount)
	}

	// 2. Ring path P_5 (mask for P = 0x01): degree ties [D,N,L]=2, unique busiest betweenness = N (4.0).
	ringP5 := byKind[TopologyRing].Subsets[maskP]
	if ringP5.BusiestDegree != 2 || !slices.Equal(ringP5.BusiestDegreeTies, []spec.SlotID{spec.SlotDepth, spec.SlotNoise, spec.SlotLateral}) {
		t.Fatalf("Ring P_5 busiest degree mismatch: deg=%d ties=%v", ringP5.BusiestDegree, ringP5.BusiestDegreeTies)
	}
	if ringP5.BusiestBetweenSlot != spec.SlotNoise || math.Abs(ringP5.BusiestBetweenness-4.0) > 1e-9 {
		t.Fatalf("Ring P_5 busiest betweenness expected N (4.0), got %q (%.6f)",
			ringP5.BusiestBetweenSlot, ringP5.BusiestBetweenness)
	}

	// 3. Connected graph with zero usable evidence: losing {P, A} on Ring, Octahedron, Complete K_6.
	maskPA, _ := MaskForSlots(spec.SlotPrimary, spec.SlotAlternate)
	for _, kind := range []TopologyKind{TopologyRing, TopologyOctahedron, TopologyComplete} {
		ev := byKind[kind].Subsets[maskPA]
		if !ev.Connectivity.IsConnected || ev.Connectivity.SurvivingCount != 4 {
			t.Fatalf("%s mask {P,A} expected connected 4-node graph, got conn=%v surv=%d",
				kind, ev.Connectivity.IsConnected, ev.Connectivity.SurvivingCount)
		}
		if !ev.Service.ConnectedWithZeroUsableEvidence || ev.Service.ServiceableTaskCount != 0 ||
			ev.Service.MaxReachableObserverRoots != 0 || ev.Service.StrandedServiceFraction != 1.0 {
			t.Fatalf("%s mask {P,A} expected connected zero-usable-evidence, got %+v", kind, ev.Service)
		}
	}

	// 4. Octahedron 4-neighbor cut: removing {D, N, L, C} partitions P and A; local questions succeed.
	maskDNLC, _ := MaskForSlots(spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360)
	octaCut := byKind[TopologyOctahedron].Subsets[maskDNLC]
	if octaCut.Connectivity.IsConnected || octaCut.Connectivity.ComponentCount != 2 || octaCut.Connectivity.IsolatedSingletonCount != 2 {
		t.Fatalf("Octahedron {D,N,L,C} offline expected 2 isolated singletons, got comps=%d singletons=%d",
			octaCut.Connectivity.ComponentCount, octaCut.Connectivity.IsolatedSingletonCount)
	}
	if !octaCut.Service.PartitionedWithLocalService || octaCut.Service.ServiceableTaskCount != 2 {
		t.Fatalf("Octahedron {D,N,L,C} offline expected 2 local tasks (P, A), got %+v", octaCut.Service)
	}

	// 5. Complete K_6: all losses through k=4 stay connected; removing 5 neighbors of P leaves 1 singleton P.
	for k := 0; k <= 4; k++ {
		if byKind[TopologyComplete].ByLossCount[k].ConnectedFraction != 1.0 {
			t.Fatalf("Complete K_6 k=%d expected 100%% connected", k)
		}
	}
	mask5Neighbors, _ := MaskForSlots(spec.SlotAlternate, spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360)
	k6Cut := byKind[TopologyComplete].Subsets[mask5Neighbors]
	if k6Cut.Connectivity.SurvivingCount != 1 || k6Cut.Connectivity.IsolatedSingletonCount != 1 || k6Cut.Connectivity.SurvivingEdgeCount != 0 {
		t.Fatalf("K_6 5-neighbor cut expected 1 isolated singleton P, got %+v", k6Cut.Connectivity)
	}
}

func TestNativeVsEqualTotalCapacityAndMaxFlowMinCutTheorem(t *testing.T) {
	cat, err := BuildDefaultCatalog()
	if err != nil {
		t.Fatalf("BuildDefaultCatalog(): %v", err)
	}

	topos, err := CanonicalTopologies()
	if err != nil {
		t.Fatalf("CanonicalTopologies(): %v", err)
	}

	wantEqualPerLink := map[TopologyKind]float64{
		TopologyStar:       12.0,
		TopologyRing:       10.0,
		TopologyOctahedron: 5.0,
		TopologyComplete:   4.0,
	}
	wantNativeMinCut := map[TopologyKind]float64{
		TopologyStar:       1.0,
		TopologyRing:       2.0,
		TopologyOctahedron: 4.0,
		TopologyComplete:   5.0,
	}
	wantEqualMinCut := map[TopologyKind]float64{
		TopologyStar:       12.0,
		TopologyRing:       20.0,
		TopologyOctahedron: 20.0,
		TopologyComplete:   20.0,
	}
	wantIntactMaxSustainableNative := map[TopologyKind]float64{
		TopologyStar:       3.0,
		TopologyRing:       10.0 / 3.0,
		TopologyOctahedron: 10.0,
		TopologyComplete:   15.0,
	}
	wantIntactMaxSustainableEqual := map[TopologyKind]float64{
		TopologyStar:       36.0,
		TopologyRing:       100.0 / 3.0,
		TopologyOctahedron: 50.0,
		TopologyComplete:   60.0,
	}

	for ti, tc := range cat.Topologies {
		kind := tc.Intact.Kind
		k0 := tc.Subsets[0]

		if math.Abs(k0.Native.PerLinkCapacity-1.0) > 1e-9 {
			t.Fatalf("%s native link cap = %v, want 1.0", kind, k0.Native.PerLinkCapacity)
		}
		if math.Abs(k0.EqualTotal.PerLinkCapacity-wantEqualPerLink[kind]) > 1e-9 {
			t.Fatalf("%s equal link cap = %v, want %v", kind, k0.EqualTotal.PerLinkCapacity, wantEqualPerLink[kind])
		}
		if math.Abs(k0.EqualTotal.IntactAggregateCapacity-60.0) > 1e-9 {
			t.Fatalf("%s equal intact aggregate cap = %v, want 60.0", kind, k0.EqualTotal.IntactAggregateCapacity)
		}
		if math.Abs(k0.Native.MinCutThroughput-wantNativeMinCut[kind]) > 1e-9 {
			t.Fatalf("%s native intact min-cut = %v, want %v", kind, k0.Native.MinCutThroughput, wantNativeMinCut[kind])
		}
		if math.Abs(k0.EqualTotal.MinCutThroughput-wantEqualMinCut[kind]) > 1e-9 {
			t.Fatalf("%s equal intact min-cut = %v, want %v", kind, k0.EqualTotal.MinCutThroughput, wantEqualMinCut[kind])
		}
		if math.Abs(k0.Native.MaxSustainableDemand-wantIntactMaxSustainableNative[kind]) > 1e-9 {
			t.Fatalf("%s native max sustainable = %.6f, want %.6f", kind, k0.Native.MaxSustainableDemand, wantIntactMaxSustainableNative[kind])
		}
		if math.Abs(k0.EqualTotal.MaxSustainableDemand-wantIntactMaxSustainableEqual[kind]) > 1e-9 {
			t.Fatalf("%s equal max sustainable = %.6f, want %.6f", kind, k0.EqualTotal.MaxSustainableDemand, wantIntactMaxSustainableEqual[kind])
		}

		// Exhaustively verify Max-Flow == Min-Cut on every surviving pair across all 64 subsets.
		topo := topos[ti]
		for mask := range uint8(MaskCount) {
			ev := tc.Subsets[mask]
			surv := ev.Connectivity.SurvivingVertices
			for _, linkCap := range []float64{k0.Native.PerLinkCapacity, k0.EqualTotal.PerLinkCapacity} {
				for i := range surv {
					for j := i + 1; j < len(surv); j++ {
						mf, mc, err := ResidualMinCut(topo, mask, surv[i], surv[j], linkCap)
						if err != nil {
							t.Fatalf("ResidualMinCut(%s, %d, %d, %d): %v", kind, mask, surv[i], surv[j], err)
						}
						if math.Abs(mf-mc) > 1e-9 {
							t.Fatalf("%s mask %d (%d,%d) maxFlow=%v != minCut=%v", kind, mask, surv[i], surv[j], mf, mc)
						}
					}
				}
			}
		}
	}

	// Verify Equal-Total k=4 adjacent pair advantage: when only {P, A} survive,
	// Star/Ring allocate higher capacity to the sole link than Complete K_6.
	maskOnlyPA, _ := MaskForSlots(spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360)
	var starPA, ringPA, compPA SubsetEvaluation
	for _, tc := range cat.Topologies {
		switch tc.Intact.Kind {
		case TopologyStar:
			starPA = tc.Subsets[maskOnlyPA]
		case TopologyRing:
			ringPA = tc.Subsets[maskOnlyPA]
		case TopologyComplete:
			compPA = tc.Subsets[maskOnlyPA]
		}
	}
	if !(starPA.EqualTotal.MinCutThroughput > ringPA.EqualTotal.MinCutThroughput &&
		ringPA.EqualTotal.MinCutThroughput > compPA.EqualTotal.MinCutThroughput) {
		t.Fatalf("expected EqualTotal 2-survivor link capacity Star (%.1f) > Ring (%.1f) > Complete (%.1f)",
			starPA.EqualTotal.MinCutThroughput, ringPA.EqualTotal.MinCutThroughput, compPA.EqualTotal.MinCutThroughput)
	}
}

func TestExportsDeterministicJSONCSVAndMarkdown(t *testing.T) {
	cat1, err := BuildDefaultCatalog()
	if err != nil {
		t.Fatalf("BuildDefaultCatalog #1: %v", err)
	}
	cat2, err := BuildDefaultCatalog()
	if err != nil {
		t.Fatalf("BuildDefaultCatalog #2: %v", err)
	}

	dig1, err := CatalogDigest(cat1)
	if err != nil {
		t.Fatalf("CatalogDigest #1: %v", err)
	}
	dig2, err := CatalogDigest(cat2)
	if err != nil {
		t.Fatalf("CatalogDigest #2: %v", err)
	}
	if dig1 != dig2 || !spec.IsValidSHA256(dig1) {
		t.Fatalf("non-deterministic or invalid CatalogDigest: %q vs %q", dig1, dig2)
	}

	json1, err := MarshalCatalogJSON(cat1)
	if err != nil {
		t.Fatalf("MarshalCatalogJSON #1: %v", err)
	}
	json2, err := MarshalCatalogJSON(cat2)
	if err != nil {
		t.Fatalf("MarshalCatalogJSON #2: %v", err)
	}
	if !bytes.Equal(json1, json2) {
		t.Fatal("MarshalCatalogJSON is not deterministic across runs")
	}

	var decoded Catalog
	if err := json.Unmarshal(json1, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(Catalog): %v", err)
	}
	if err := decoded.Validate(); err != nil {
		t.Fatalf("decoded.Validate(): %v", err)
	}

	subCSV1, err := FormatSubsetsCSV(cat1)
	if err != nil {
		t.Fatalf("FormatSubsetsCSV: %v", err)
	}
	subCSV2, err := FormatSubsetsCSV(cat2)
	if err != nil {
		t.Fatalf("FormatSubsetsCSV #2: %v", err)
	}
	if subCSV1 != subCSV2 {
		t.Fatal("FormatSubsetsCSV is not deterministic")
	}
	subRows, err := csv.NewReader(strings.NewReader(subCSV1)).ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll(subsets): %v", err)
	}
	if len(subRows) != 1+4*MaskCount {
		t.Fatalf("subsets CSV row count = %d, want %d", len(subRows), 1+4*MaskCount)
	}

	lossCSV1, err := FormatLossSummaryCSV(cat1)
	if err != nil {
		t.Fatalf("FormatLossSummaryCSV: %v", err)
	}
	lossRows, err := csv.NewReader(strings.NewReader(lossCSV1)).ReadAll()
	if err != nil {
		t.Fatalf("csv.ReadAll(loss summary): %v", err)
	}
	if len(lossRows) != 1+4*(SlotCount+1) {
		t.Fatalf("loss summary CSV row count = %d, want %d", len(lossRows), 1+4*(SlotCount+1))
	}

	md1, err := FormatMarkdownSummary(cat1)
	if err != nil {
		t.Fatalf("FormatMarkdownSummary: %v", err)
	}
	md2, err := FormatMarkdownSummary(cat2)
	if err != nil {
		t.Fatalf("FormatMarkdownSummary #2: %v", err)
	}
	if md1 != md2 {
		t.Fatal("FormatMarkdownSummary is not deterministic")
	}
	for _, wantText := range []string{"Star", "Ring", "Octahedron", "Complete K_6", "kappa(G)", "Native", "Equal-Total"} {
		if !strings.Contains(md1, wantText) {
			t.Fatalf("Markdown summary missing %q", wantText)
		}
	}
	t.Log("\n" + md1)
}

func TestErrorPathsAndTraversalMismatchGuard(t *testing.T) {
	slots := NeighborhoodSlots()

	// Invalid topology specifications.
	badCases := []struct {
		name string
		fn   func() error
		want error
	}{
		{
			name: "unknown_kind",
			fn: func() error {
				_, err := NewTopology("mesh", "Mesh", slots[:], nil)
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "empty_name",
			fn: func() error {
				_, err := NewTopology(TopologyCustom, "  ", slots[:], nil)
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "wrong_slot_count",
			fn: func() error {
				_, err := NewTopology(TopologyCustom, "Short", slots[:5], nil)
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "non_neighborhood_slot",
			fn: func() error {
				badSlots := []spec.SlotID{spec.SlotPrimary, spec.SlotAlternate, spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.SlotHost}
				_, err := NewTopology(TopologyCustom, "BadSlot", badSlots, nil)
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "duplicate_slot",
			fn: func() error {
				badSlots := []spec.SlotID{spec.SlotPrimary, spec.SlotPrimary, spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360}
				_, err := NewTopology(TopologyCustom, "DupSlot", badSlots, nil)
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "self_loop_edge",
			fn: func() error {
				_, err := NewTopology(TopologyCustom, "SelfLoop", slots[:], []Edge{{U: 2, V: 2}})
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "out_of_range_vertex",
			fn: func() error {
				_, err := NewTopology(TopologyCustom, "OOB", slots[:], []Edge{{U: 0, V: 6}})
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "duplicate_undirected_edge",
			fn: func() error {
				_, err := NewTopology(TopologyCustom, "DupEdge", slots[:], []Edge{{U: 0, V: 1}, {U: 1, V: 0}})
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "edge_slot_label_mismatch",
			fn: func() error {
				_, err := NewTopology(TopologyCustom, "LabelMismatch", slots[:], []Edge{{U: 0, V: 1, SlotU: spec.SlotDepth}})
				return err
			},
			want: ErrInvalidTopology,
		},
		{
			name: "invalid_mask_64",
			fn: func() error {
				_, err := MaskToOnline(64)
				return err
			},
			want: ErrInvalidMask,
		},
		{
			name: "duplicate_slot_in_mask",
			fn: func() error {
				_, err := MaskForSlots(spec.SlotPrimary, spec.SlotPrimary)
				return err
			},
			want: ErrInvalidMask,
		},
		{
			name: "invalid_capacity_config",
			fn: func() error {
				_, err := BuildCatalog(CapacityConfig{NativeLinkCapacity: 1, EqualTotalBudget: 0, DemandPerPair: 1})
				return err
			},
			want: ErrInvalidCapacity,
		},
		{
			name: "invalid_capacity_nan",
			fn: func() error {
				_, err := BuildCatalog(CapacityConfig{NativeLinkCapacity: math.NaN(), EqualTotalBudget: 60, DemandPerPair: 1})
				return err
			},
			want: ErrInvalidCapacity,
		},
		{
			name: "invalid_catalog_export",
			fn: func() error {
				_, err := MarshalCatalogJSON(Catalog{})
				return err
			},
			want: ErrInvalidConfig,
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.fn()
			if !errors.Is(err, tc.want) {
				t.Fatalf("%s: got err=%v, want errors.Is(_, %v)", tc.name, err, tc.want)
			}
		})
	}

	star, err := Star()
	if err != nil {
		t.Fatalf("Star(): %v", err)
	}
	if err := star.VerifyCounts(6, 1, 5, 0, 1); !errors.Is(err, ErrInvalidTopology) {
		t.Fatalf("VerifyCounts wrong edge count: got %v, want ErrInvalidTopology", err)
	}

	// Verify traversal mismatch guard fires if internal adjacency is inconsistent with edge list.
	corrupted, err := Star()
	if err != nil {
		t.Fatalf("Star(): %v", err)
	}
	corrupted.edges = append(corrupted.edges, Edge{U: 1, V: 2, SlotU: spec.SlotAlternate, SlotV: spec.SlotDepth})
	maskHubOff, _ := MaskForSlots(spec.SlotPrimary)
	if _, err := corrupted.CrossValidateConnectivity(maskHubOff); !errors.Is(err, ErrTraversalMismatch) {
		t.Fatalf("corrupted topology traversal cross-check: got %v, want ErrTraversalMismatch", err)
	}
}

func TestSealedImportBlindingClean(t *testing.T) {
	violations, err := sealed.CheckDir(strings.Join([]string{"..", ".."}, "/"))
	if err != nil {
		t.Fatalf("sealed.CheckDir: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("expected 0 import blinding violations, got %v", violations)
	}
}
