package trefoil18

import (
	"fmt"
	"math/rand/v2"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
)

const (
	defaultRewireSwaps       = 600
	maxRewireAttemptSteps    = 8000
	minRequiredSeededRewires = 5
)

var defaultRewireSeeds = []uint64{101, 202, 303, 404, 505}

// DefaultRewireSeeds returns the default 5 ChaCha8 seeds used for 5-regular rewires.
func DefaultRewireSeeds() []uint64 {
	return slices.Clone(defaultRewireSeeds)
}

// GenerateSeeded5RegularRewire deterministically constructs a connected, simple
// 18-vertex / 45-link 5-regular rewire using a local math/rand/v2 ChaCha8 PRNG
// keyed via eval/faults.NewChaCha8 (zero global math/rand).
func GenerateSeeded5RegularRewire(seed uint64) (*Graph, error) {
	base, err := BuildProposedTrefoil18()
	if err != nil {
		return nil, err
	}

	rng := rand.New(faults.NewChaCha8(faults.DrawKey{
		Seed:     seed,
		WorldID:  "trefoil18-rewire-v1",
		SourceID: "edge-switch",
		Purpose:  "5reg_connected_rewire",
	}))

	edges := slices.Clone(base.Edges)
	var adj [TrefoilVertexCount][TrefoilVertexCount]bool
	for _, e := range edges {
		adj[e.U][e.V] = true
		adj[e.V][e.U] = true
	}

	var allAlive [TrefoilVertexCount]bool
	for i := range TrefoilVertexCount {
		allAlive[i] = true
	}

	trySwap := func() bool {
		i1 := rng.IntN(len(edges))
		i2 := rng.IntN(len(edges))
		if i1 == i2 {
			return false
		}
		e1, e2 := edges[i1], edges[i2]
		a, b := e1.U, e1.V
		c, d := e2.U, e2.V
		if a == c || a == d || b == c || b == d {
			return false
		}
		var u1, v1, u2, v2 int
		if rng.IntN(2) == 0 {
			u1, v1 = a, c
			u2, v2 = b, d
		} else {
			u1, v1 = a, d
			u2, v2 = b, c
		}
		if adj[u1][v1] || adj[u2][v2] {
			return false
		}
		adj[a][b] = false
		adj[b][a] = false
		adj[c][d] = false
		adj[d][c] = false
		adj[u1][v1] = true
		adj[v1][u1] = true
		adj[u2][v2] = true
		adj[v2][u2] = true
		edges[i1], _ = NewEdge(u1, v1)
		edges[i2], _ = NewEdge(u2, v2)
		return true
	}

	accepted := 0
	attempts := 0
	for accepted < defaultRewireSwaps && attempts < maxRewireAttemptSteps {
		attempts++
		if trySwap() {
			accepted++
		}
	}

	// Build temporary adjacency lists to verify connectivity and distinctness from base.
	isConnected := func() bool {
		var adjList [TrefoilVertexCount][]int
		for _, e := range edges {
			adjList[e.U] = append(adjList[e.U], e.V)
			adjList[e.V] = append(adjList[e.V], e.U)
		}
		return traverseBFS(&adjList, allAlive).Connected
	}

	for !isConnected() && attempts < maxRewireAttemptSteps*2 {
		attempts++
		if trySwap() {
			accepted++
		}
	}

	if !isConnected() {
		return nil, fmt.Errorf("%w: seed %d failed to stay connected after %d attempts", ErrRewireFailed, seed, attempts)
	}

	edgeCaps := make([]float64, len(edges))
	for i := range edgeCaps {
		edgeCaps[i] = DefaultLinkBandwidth
	}

	g, err := NewGraphFromEdges(
		fmt.Sprintf("rewire-5reg-seed-%d", seed),
		"rewire5reg",
		seed,
		DefaultTrefoilVertices(),
		edges,
		edgeCaps,
		-1,
	)
	if err != nil {
		return nil, err
	}
	inv, err := ComputeInvariants(g)
	if err != nil {
		return nil, err
	}
	if inv.VertexCount != TrefoilVertexCount || inv.EdgeCount != TrefoilEdgeCount || !inv.IsRegular || inv.RegularDegree != TrefoilDegree || !inv.Connected {
		return nil, fmt.Errorf("%w: seed %d violated 5-regular connected invariants", ErrRewireFailed, seed)
	}
	if slices.Equal(g.Edges, base.Edges) {
		return nil, fmt.Errorf("%w: seed %d reproduced base Trefoil edge set", ErrRewireFailed, seed)
	}
	return g, nil
}

// GenerateSeededRewires builds distinct connected 5-regular graphs for all
// specified seeds (rejecting empty, duplicate seeds, or duplicate edge sets).
func GenerateSeededRewires(seeds []uint64) ([]*Graph, error) {
	if len(seeds) == 0 {
		seeds = DefaultRewireSeeds()
	}
	if len(seeds) < minRequiredSeededRewires {
		return nil, fmt.Errorf("%w: expected at least %d seeds, got %d", ErrInvalidConfig, minRequiredSeededRewires, len(seeds))
	}
	seenSeeds := make(map[uint64]struct{}, len(seeds))
	seenEdges := make(map[string]struct{}, len(seeds))
	out := make([]*Graph, 0, len(seeds))

	for _, seed := range seeds {
		if _, dup := seenSeeds[seed]; dup {
			return nil, fmt.Errorf("%w: duplicate rewire seed %d", ErrInvalidConfig, seed)
		}
		seenSeeds[seed] = struct{}{}

		g, err := GenerateSeeded5RegularRewire(seed)
		if err != nil {
			return nil, err
		}
		sig := edgeSignature(g.Edges)
		if _, dup := seenEdges[sig]; dup {
			return nil, fmt.Errorf("%w: seed %d collided on edge set", ErrRewireFailed, seed)
		}
		seenEdges[sig] = struct{}{}
		out = append(out, g)
	}
	return out, nil
}

func edgeSignature(edges []Edge) string {
	b := make([]byte, 0, len(edges)*4)
	for _, e := range edges {
		b = append(b, byte(e.U), byte(e.V), ';')
	}
	return string(b)
}

// BuildCentralHub18 constructs the 18-slot star topology centered at vertex 0
// with 17 undirected spoke links (0, 1)..(0, 17).
func BuildCentralHub18(capMode CapacityMode) (*Graph, error) {
	if capMode == "" {
		capMode = CapacityNative
	}
	switch capMode {
	case CapacityNative, CapacityEqualTotal, CapacityChargedHub:
	default:
		return nil, fmt.Errorf("%w: unsupported capacity mode %q", ErrInvalidConfig, capMode)
	}

	verts := DefaultTrefoilVertices()
	edges := make([]Edge, 0, TrefoilVertexCount-1)
	edgeCaps := make([]float64, 0, TrefoilVertexCount-1)

	perEdgeCap := DefaultLinkBandwidth
	if capMode == CapacityEqualTotal {
		perEdgeCap = TotalNominalLinkCapacity / float64(TrefoilVertexCount-1)
	}
	for v := 1; v < TrefoilVertexCount; v++ {
		e, err := NewEdge(0, v)
		if err != nil {
			return nil, err
		}
		edges = append(edges, e)
		edgeCaps = append(edgeCaps, perEdgeCap)
	}
	if capMode == CapacityChargedHub {
		verts[0].QueueCapacity = DefaultNodeQueueCapacity * 4.0
	}

	return NewGraphFromEdges(
		fmt.Sprintf("central-hub-18-%s", capMode),
		"central_hub",
		0,
		verts,
		edges,
		edgeCaps,
		0,
	)
}

// HubComparisonEntry captures structural, capacity, and k=1 hub-SPOF metrics
// for one topology under a specific CapacityMode.
type HubComparisonEntry struct {
	TopologyName             string       `json:"topology_name"`
	TopologyKind             string       `json:"topology_kind"`
	CapacityMode             CapacityMode `json:"capacity_mode"`
	EdgeCount                int          `json:"edge_count"`
	ExactKappa               int          `json:"exact_kappa"`
	HealthyServiceableTasks  int          `json:"healthy_serviceable_tasks"`
	HealthyCongestionBlocked int          `json:"healthy_congestion_blocked"`
	HealthyMaxLinkUtil       float64      `json:"healthy_max_link_util"`
	HealthyMaxNodeQueueUtil  float64      `json:"healthy_max_node_queue_util"`
	ChargedTotalLinkCapacity float64      `json:"charged_total_link_capacity"`
	ChargedTotalNodeCapacity float64      `json:"charged_total_node_capacity"`
	ChargedHubQueueCapacity  float64      `json:"charged_hub_queue_capacity,omitempty"`
	K1WorstDisconnectedCount int          `json:"k1_worst_disconnected_components"`
	K1WorstSingletons        int          `json:"k1_worst_singletons"`
	K1WorstStrandedFraction  float64      `json:"k1_worst_stranded_fraction"`
	K1SPOFDemonstrated       bool         `json:"k1_spof_demonstrated"`
}

// HubAndCapacityComparison compares Trefoil-18, seeded 5-regular rewires, and
// Central Hub 18 under native capacity, charged-hub capacity, and equal-total-capacity.
type HubAndCapacityComparison struct {
	Entries              []HubComparisonEntry `json:"entries"`
	CentralHubSPOFAtK1   bool                 `json:"central_hub_spof_at_k1"`
	HubCongestedNative   bool                 `json:"hub_congested_native"`
	HubCongestedEqualTot bool                 `json:"hub_congested_equal_total"`
}

// CompareHubAndEqualCapacity runs native, equal-total-capacity, and charged-hub
// comparisons across Trefoil-18, seeded rewires, and Central Hub 18.
func CompareHubAndEqualCapacity(trefoil *Graph, rewires []*Graph) (HubAndCapacityComparison, error) {
	if err := ValidateGraph(trefoil); err != nil {
		return HubAndCapacityComparison{}, err
	}
	hubNative, err := BuildCentralHub18(CapacityNative)
	if err != nil {
		return HubAndCapacityComparison{}, err
	}
	hubEqual, err := BuildCentralHub18(CapacityEqualTotal)
	if err != nil {
		return HubAndCapacityComparison{}, err
	}
	hubCharged, err := BuildCentralHub18(CapacityChargedHub)
	if err != nil {
		return HubAndCapacityComparison{}, err
	}

	type target struct {
		graph *Graph
		mode  CapacityMode
	}
	targets := []target{
		{trefoil, CapacityNative},
		{trefoil, CapacityEqualTotal},
	}
	for _, rw := range rewires {
		if err := ValidateGraph(rw); err != nil {
			return HubAndCapacityComparison{}, err
		}
		targets = append(targets, target{rw, CapacityEqualTotal})
	}
	targets = append(targets,
		target{hubNative, CapacityNative},
		target{hubEqual, CapacityEqualTotal},
		target{hubCharged, CapacityChargedHub},
	)

	entries := make([]HubComparisonEntry, 0, len(targets))
	hubSPOF := false
	hubCongNative := false
	hubCongEqual := false

	for _, tg := range targets {
		inv, err := ComputeInvariants(tg.graph)
		if err != nil {
			return HubAndCapacityComparison{}, err
		}
		healthy, err := SimulateServiceDelivery(tg.graph, HealthyWorkloadState(tg.graph), tg.mode)
		if err != nil {
			return HubAndCapacityComparison{}, err
		}

		// Sweep k=1 losses to identify worst single-vertex failure.
		worstComps := 1
		worstSingletons := 0
		worstStranded := 0.0
		for v := range TrefoilVertexCount {
			rec, err := EvaluateSubsetLoss(tg.graph, []int{v}, tg.mode)
			if err != nil {
				return HubAndCapacityComparison{}, err
			}
			if rec.ComponentCount > worstComps {
				worstComps = rec.ComponentCount
			}
			if rec.SingletonCount > worstSingletons {
				worstSingletons = rec.SingletonCount
			}
			if rec.StrandedServiceFraction > worstStranded {
				worstStranded = rec.StrandedServiceFraction
			}
		}

		spof := tg.graph.HubVertex >= 0 && worstComps == TrefoilVertexCount-1 && worstSingletons == TrefoilVertexCount-1 && worstStranded == 1.0
		if spof {
			hubSPOF = true
		}
		if tg.graph.Kind == "central_hub" && tg.mode == CapacityNative && healthy.CongestionBlockedTasks > 0 {
			hubCongNative = true
		}
		if tg.graph.Kind == "central_hub" && tg.mode == CapacityEqualTotal && healthy.CongestionBlockedTasks > 0 {
			hubCongEqual = true
		}

		entries = append(entries, HubComparisonEntry{
			TopologyName:             tg.graph.Name,
			TopologyKind:             tg.graph.Kind,
			CapacityMode:             tg.mode,
			EdgeCount:                len(tg.graph.Edges),
			ExactKappa:               inv.ExactKappa,
			HealthyServiceableTasks:  healthy.ServiceableTasks,
			HealthyCongestionBlocked: healthy.CongestionBlockedTasks,
			HealthyMaxLinkUtil:       healthy.MaxLinkUtilization,
			HealthyMaxNodeQueueUtil:  healthy.MaxNodeQueueUtilization,
			ChargedTotalLinkCapacity: healthy.ChargedTotalLinkCapacity,
			ChargedTotalNodeCapacity: healthy.ChargedTotalNodeCapacity,
			ChargedHubQueueCapacity:  healthy.ChargedHubQueueCapacity,
			K1WorstDisconnectedCount: worstComps,
			K1WorstSingletons:        worstSingletons,
			K1WorstStrandedFraction:  worstStranded,
			K1SPOFDemonstrated:       spof,
		})
	}

	return HubAndCapacityComparison{
		Entries:              entries,
		CentralHubSPOFAtK1:   hubSPOF,
		HubCongestedNative:   hubCongNative,
		HubCongestedEqualTot: hubCongEqual,
	}, nil
}
