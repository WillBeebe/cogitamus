package stats

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/bits"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// TotalDesignCount is the total number of undirected challenge graphs across
	// all 16 control masks (1 + 4 + 12 + 32 + 64 = 113).
	TotalDesignCount = 113

	// LogicalConditionCount is the crossed (16 masks x 2 review modes) total.
	LogicalConditionCount = 32

	// DistinctEndpointCount is the deduplicated endpoint count (32 minus the 5
	// zero-edge private/overlapping equivalent masks none, D, N, L, C).
	DistinctEndpointCount = 27
)

// UndirectedEdge represents a bidirectional consultation pair {A, B} in
// canonical switch order (A < B in [D, N, L, C]).
type UndirectedEdge struct {
	A spec.SwitchRole `json:"a"`
	B spec.SwitchRole `json:"b"`
}

// Code returns a compact ASCII identifier such as "D-C".
func (e UndirectedEdge) Code() string {
	return string(e.A) + "-" + string(e.B)
}

// Directed returns both symmetric directed ChallengeEdges for e.
func (e UndirectedEdge) Directed() [2]spec.ChallengeEdge {
	return [2]spec.ChallengeEdge{
		{From: e.A, To: e.B},
		{From: e.B, To: e.A},
	}
}

var canonicalPairs = [6]UndirectedEdge{
	{A: spec.SwitchDepth, B: spec.SwitchNoise},
	{A: spec.SwitchDepth, B: spec.SwitchLateral},
	{A: spec.SwitchDepth, B: spec.SwitchThreeSixty},
	{A: spec.SwitchNoise, B: spec.SwitchLateral},
	{A: spec.SwitchNoise, B: spec.SwitchThreeSixty},
	{A: spec.SwitchLateral, B: spec.SwitchThreeSixty},
}

// AllPossiblePairs returns all 6 unordered pairs of {D, N, L, C} in canonical
// order: DN, DL, DC, NL, NC, LC.
func AllPossiblePairs() [6]UndirectedEdge {
	return canonicalPairs
}

func canonicalPairIndex(u, v spec.SwitchRole) (int, UndirectedEdge, error) {
	bu, err := roleBit(u)
	if err != nil {
		return -1, UndirectedEdge{}, err
	}
	bv, err := roleBit(v)
	if err != nil {
		return -1, UndirectedEdge{}, err
	}
	if bu == bv {
		return -1, UndirectedEdge{}, fmt.Errorf("%w: self-loop edge %q -> %q", spec.ErrInvalidContract, u, v)
	}
	if bu > bv {
		u, v = v, u
	}
	target := UndirectedEdge{A: u, B: v}
	for i, p := range canonicalPairs {
		if p == target {
			return i, p, nil
		}
	}
	return -1, UndirectedEdge{}, fmt.Errorf("%w: unrecognized switch pair %q-%q", spec.ErrInvalidContract, u, v)
}

// ChallengeGraph represents one canonical undirected challenge design over a
// ControlMask and its active symmetric ChallengeEdges.
type ChallengeGraph struct {
	DesignID          string               `json:"design_id"`
	Mask              spec.ControlMask     `json:"mask"`
	MaskCode          string               `json:"mask_code"`
	ActiveCount       int                  `json:"active_count"`
	PossiblePairs     int                  `json:"possible_pairs"`
	EdgeCount         int                  `json:"edge_count"`
	EdgeBitmask       uint8                `json:"edge_bitmask"`
	UndirectedEdges   []UndirectedEdge     `json:"undirected_edges"`
	ChallengeEdges    []spec.ChallengeEdge `json:"challenge_edges"`
	ReviewMode        spec.ReviewMode      `json:"review_mode"`
	IsPrivateEndpoint bool                 `json:"is_private_endpoint"`
	IsOverlapEndpoint bool                 `json:"is_overlap_endpoint"`
	IsEndpoint        bool                 `json:"is_endpoint"`
	CanonicalDigest   string               `json:"canonical_digest"`
}

func buildChallengeGraph(mask spec.ControlMask, edgeBitmask uint8) ChallengeGraph {
	active := bits.OnesCount(uint(MaskIndex(mask)))
	possible := active * (active - 1) / 2

	undirected := make([]UndirectedEdge, 0, bits.OnesCount8(edgeBitmask))
	directed := make([]spec.ChallengeEdge, 0, bits.OnesCount8(edgeBitmask)*2)
	for i, pair := range canonicalPairs {
		if edgeBitmask&(1<<i) == 0 {
			continue
		}
		undirected = append(undirected, pair)
		d := pair.Directed()
		directed = append(directed, d[0], d[1])
	}

	edgeCount := len(undirected)
	mode := spec.ReviewPrivate
	if edgeCount > 0 {
		mode = spec.ReviewOverlapping
	}
	isPrivate := edgeCount == 0
	isOverlap := active >= 2 && edgeCount == possible
	isEndpoint := isPrivate || isOverlap
	code := mask.MaskCode()

	type canonicalPayload struct {
		Mask  spec.ControlMask     `json:"mask"`
		Edges []spec.ChallengeEdge `json:"edges"`
	}
	raw, err := json.Marshal(canonicalPayload{Mask: mask, Edges: directed})
	if err != nil {
		panic(err)
	}
	sum := sha256.Sum256(raw)

	return ChallengeGraph{
		DesignID:          fmt.Sprintf("g-%s-e%02x", code, edgeBitmask),
		Mask:              mask,
		MaskCode:          code,
		ActiveCount:       active,
		PossiblePairs:     possible,
		EdgeCount:         edgeCount,
		EdgeBitmask:       edgeBitmask,
		UndirectedEdges:   undirected,
		ChallengeEdges:    directed,
		ReviewMode:        mode,
		IsPrivateEndpoint: isPrivate,
		IsOverlapEndpoint: isOverlap,
		IsEndpoint:        isEndpoint,
		CanonicalDigest:   hex.EncodeToString(sum[:]),
	}
}

// ReproduceGraph validates (mask, edges) as a symmetric undirected consultation
// graph and reproduces its canonical ChallengeGraph regardless of input order.
func ReproduceGraph(mask spec.ControlMask, edges []spec.ChallengeEdge) (ChallengeGraph, error) {
	if len(edges) > 12 {
		return ChallengeGraph{}, fmt.Errorf("%w: challenge edge count %d exceeds 12", spec.ErrBudgetExceeded, len(edges))
	}

	seenDirected := make(map[spec.ChallengeEdge]struct{}, len(edges))
	pairMaskCounts := [6]int{}
	pairDirs := [6][2]bool{}

	for _, edge := range edges {
		if err := edge.Validate(); err != nil {
			return ChallengeGraph{}, err
		}
		if !mask.Has(edge.From) || !mask.Has(edge.To) {
			return ChallengeGraph{}, fmt.Errorf("%w: challenge edge %q->%q uses inactive control in mask %s", spec.ErrInvalidContract, edge.From, edge.To, mask.MaskCode())
		}
		if _, dup := seenDirected[edge]; dup {
			return ChallengeGraph{}, fmt.Errorf("%w: duplicate challenge edge %q->%q", spec.ErrInvalidContract, edge.From, edge.To)
		}
		seenDirected[edge] = struct{}{}

		pIdx, pair, err := canonicalPairIndex(edge.From, edge.To)
		if err != nil {
			return ChallengeGraph{}, err
		}
		pairMaskCounts[pIdx]++
		if edge.From == pair.A {
			pairDirs[pIdx][0] = true
		} else {
			pairDirs[pIdx][1] = true
		}
	}

	var edgeBitmask uint8
	for i := range 6 {
		switch pairMaskCounts[i] {
		case 0:
		case 2:
			if !pairDirs[i][0] || !pairDirs[i][1] {
				return ChallengeGraph{}, fmt.Errorf("%w: corrupted directionality on pair %s", spec.ErrInvalidContract, canonicalPairs[i].Code())
			}
			edgeBitmask |= 1 << i
		default:
			return ChallengeGraph{}, fmt.Errorf("%w: unpaired directed challenge edge on %s (undirected graph requires bidirectional pair)", spec.ErrInvalidContract, canonicalPairs[i].Code())
		}
	}

	return buildChallengeGraph(mask, edgeBitmask), nil
}

// EligiblePairIndices returns the canonical pair indices (subset of 0..5) whose
// both endpoints are active in mask.
func EligiblePairIndices(mask spec.ControlMask) []int {
	var out []int
	for i, p := range canonicalPairs {
		if mask.Has(p.A) && mask.Has(p.B) {
			out = append(out, i)
		}
	}
	return out
}

// Enumerate113Graphs deterministically enumerates all 113 undirected challenge
// graphs across all 16 control masks (1 + 4 + 12 + 32 + 64 = 113).
func Enumerate113Graphs() []ChallengeGraph {
	masks := AllControlMasks()
	ordered := slices.Clone(masks[:])
	slices.SortStableFunc(ordered, func(a, b spec.ControlMask) int {
		ca := bits.OnesCount(uint(MaskIndex(a)))
		cb := bits.OnesCount(uint(MaskIndex(b)))
		if ca != cb {
			return ca - cb
		}
		return MaskIndex(a) - MaskIndex(b)
	})

	graphs := make([]ChallengeGraph, 0, TotalDesignCount)
	for _, mask := range ordered {
		eligible := EligiblePairIndices(mask)
		numSubsets := 1 << len(eligible)
		for sub := range numSubsets {
			var edgeBitmask uint8
			for bit, pairIdx := range eligible {
				if sub&(1<<bit) != 0 {
					edgeBitmask |= 1 << pairIdx
				}
			}
			graphs = append(graphs, buildChallengeGraph(mask, edgeBitmask))
		}
	}
	return graphs
}

// GraphCountsByOrder returns counts of designs grouped by active control count
// 0..4 (expected [1, 4, 12, 32, 64] for all 113 graphs).
func GraphCountsByOrder(graphs []ChallengeGraph) [5]int {
	var counts [5]int
	for _, g := range graphs {
		if g.ActiveCount >= 0 && g.ActiveCount <= 4 {
			counts[g.ActiveCount]++
		}
	}
	return counts
}

// LogicalCondition maps one of the 32 (ControlMask x ReviewMode) factorial
// arms to its canonical ChallengeGraph execution.
type LogicalCondition struct {
	Mask            spec.ControlMask `json:"mask"`
	MaskCode        string           `json:"mask_code"`
	ReviewMode      spec.ReviewMode  `json:"review_mode"`
	ExecutionKey    string           `json:"execution_key"`
	CanonicalDigest string           `json:"canonical_digest"`
	SharedExecution bool             `json:"shared_execution"`
	Graph           ChallengeGraph   `json:"graph"`
}

// CollapsedMaskPair records a mask whose private and overlapping logical
// conditions share a single identical execution (none, D, N, L, C).
type CollapsedMaskPair struct {
	Mask         spec.ControlMask `json:"mask"`
	MaskCode     string           `json:"mask_code"`
	ExecutionKey string           `json:"execution_key"`
}

// LogicalCollapseReport summarizes the 32 logical -> 27 distinct collapse and
// verifies every distinct endpoint is contained in the 113 enumerated graphs.
type LogicalCollapseReport struct {
	Conditions         []LogicalCondition  `json:"conditions"`
	DistinctExecutions []ChallengeGraph    `json:"distinct_executions"`
	CollapsedPairs     []CollapsedMaskPair `json:"collapsed_pairs"`
	LogicalCount       int                 `json:"logical_count"`
	DistinctCount      int                 `json:"distinct_count"`
	AllIn113           bool                `json:"all_in_113"`
}

// EvaluateLogicalCollapse enumerates all 32 (ControlMask x ReviewMode)
// logical conditions, deduplicates the 5 zero-edge pairs (none, D, N, L, C)
// into 27 distinct executions, and verifies membership in the 113 graphs.
func EvaluateLogicalCollapse() (LogicalCollapseReport, error) {
	all113 := Enumerate113Graphs()
	byID := make(map[string]ChallengeGraph, len(all113))
	for _, g := range all113 {
		byID[g.DesignID] = g
	}

	masks := AllControlMasks()
	ordered := slices.Clone(masks[:])
	slices.SortStableFunc(ordered, func(a, b spec.ControlMask) int {
		ca := bits.OnesCount(uint(MaskIndex(a)))
		cb := bits.OnesCount(uint(MaskIndex(b)))
		if ca != cb {
			return ca - cb
		}
		return MaskIndex(a) - MaskIndex(b)
	})

	conditions := make([]LogicalCondition, 0, LogicalConditionCount)
	distinctMap := make(map[string]ChallengeGraph, DistinctEndpointCount)
	var distinct []ChallengeGraph
	var collapsed []CollapsedMaskPair
	allIn113 := true

	for _, mask := range ordered {
		eligible := EligiblePairIndices(mask)
		var completeMask uint8
		for _, pairIdx := range eligible {
			completeMask |= 1 << pairIdx
		}

		privGraph, err := ReproduceGraph(mask, nil)
		if err != nil {
			return LogicalCollapseReport{}, err
		}

		var ovlEdges []spec.ChallengeEdge
		for _, pairIdx := range eligible {
			d := canonicalPairs[pairIdx].Directed()
			ovlEdges = append(ovlEdges, d[0], d[1])
		}
		ovlGraph, err := ReproduceGraph(mask, ovlEdges)
		if err != nil {
			return LogicalCollapseReport{}, err
		}
		if ovlGraph.EdgeBitmask != completeMask {
			return LogicalCollapseReport{}, fmt.Errorf("internal error: complete edge bitmask mismatch for %s", mask.MaskCode())
		}

		shared := privGraph.DesignID == ovlGraph.DesignID
		if shared {
			collapsed = append(collapsed, CollapsedMaskPair{
				Mask:         mask,
				MaskCode:     mask.MaskCode(),
				ExecutionKey: privGraph.DesignID,
			})
		}

		for _, pair := range []struct {
			mode  spec.ReviewMode
			graph ChallengeGraph
		}{
			{spec.ReviewPrivate, privGraph},
			{spec.ReviewOverlapping, ovlGraph},
		} {
			if _, ok := byID[pair.graph.DesignID]; !ok {
				allIn113 = false
			}
			if _, seen := distinctMap[pair.graph.DesignID]; !seen {
				distinctMap[pair.graph.DesignID] = pair.graph
				distinct = append(distinct, pair.graph)
			}
			conditions = append(conditions, LogicalCondition{
				Mask:            mask,
				MaskCode:        mask.MaskCode(),
				ReviewMode:      pair.mode,
				ExecutionKey:    pair.graph.DesignID,
				CanonicalDigest: pair.graph.CanonicalDigest,
				SharedExecution: shared,
				Graph:           pair.graph,
			})
		}
	}

	return LogicalCollapseReport{
		Conditions:         conditions,
		DistinctExecutions: distinct,
		CollapsedPairs:     collapsed,
		LogicalCount:       len(conditions),
		DistinctCount:      len(distinct),
		AllIn113:           allIn113,
	}, nil
}

// EdgeAdditionContrast pairs a design without edge e against the identical
// mask design with edge e added, grouped by PriorEdgeCount (protocol.md §2).
type EdgeAdditionContrast struct {
	Mask           spec.ControlMask `json:"mask"`
	AddedEdge      UndirectedEdge   `json:"added_edge"`
	PriorEdgeCount int              `json:"prior_edge_count"`
	WithoutEdgeID  string           `json:"without_edge_id"`
	WithEdgeID     string           `json:"with_edge_id"`
}

// EnumerateEdgeAdditions returns all single-edge addition pairs (G, G + e)
// across the 113 enumerated designs, sorted deterministically by prior edge
// count, mask, and added edge.
func EnumerateEdgeAdditions() []EdgeAdditionContrast {
	graphs := Enumerate113Graphs()
	byMaskAndBits := make(map[string]ChallengeGraph, len(graphs))
	for _, g := range graphs {
		key := fmt.Sprintf("%d:%d", MaskIndex(g.Mask), g.EdgeBitmask)
		byMaskAndBits[key] = g
	}

	var out []EdgeAdditionContrast
	for _, g := range graphs {
		for _, pairIdx := range EligiblePairIndices(g.Mask) {
			if g.EdgeBitmask&(1<<pairIdx) != 0 {
				continue
			}
			nextBits := g.EdgeBitmask | (1 << pairIdx)
			key := fmt.Sprintf("%d:%d", MaskIndex(g.Mask), nextBits)
			withEdge, ok := byMaskAndBits[key]
			if !ok {
				continue
			}
			out = append(out, EdgeAdditionContrast{
				Mask:           g.Mask,
				AddedEdge:      canonicalPairs[pairIdx],
				PriorEdgeCount: g.EdgeCount,
				WithoutEdgeID:  g.DesignID,
				WithEdgeID:     withEdge.DesignID,
			})
		}
	}
	slices.SortStableFunc(out, func(a, b EdgeAdditionContrast) int {
		if a.PriorEdgeCount != b.PriorEdgeCount {
			return a.PriorEdgeCount - b.PriorEdgeCount
		}
		if ma, mb := MaskIndex(a.Mask), MaskIndex(b.Mask); ma != mb {
			return ma - mb
		}
		return cmp.Compare(a.AddedEdge.Code(), b.AddedEdge.Code())
	})
	return out
}

// ProtocolMatrixSummary records the scheduled condition counts from protocol.md.
type ProtocolMatrixSummary struct {
	CountsByActiveControls      [5]int `json:"counts_by_active_controls"`
	TotalDesigns                int    `json:"total_designs"`
	LogicalConditions           int    `json:"logical_conditions"`
	DistinctEndpoints           int    `json:"distinct_endpoints"`
	NoiseRegimes                int    `json:"noise_regimes"`
	OutageSubsets6Slot          int    `json:"outage_subsets_6_slot"`
	ScheduledConditionsPerWorld int    `json:"scheduled_conditions_per_world"`
	CrossedTraces21Logical      int    `json:"crossed_traces_21_logical"`
	CrossedTraces21Distinct     int    `json:"crossed_traces_21_distinct"`
}

// ComputeProtocolMatrixSummary computes and cross-checks the protocol.md
// experimental matrix counts from the live enumerators.
func ComputeProtocolMatrixSummary() (ProtocolMatrixSummary, error) {
	graphs := Enumerate113Graphs()
	collapse, err := EvaluateLogicalCollapse()
	if err != nil {
		return ProtocolMatrixSummary{}, err
	}
	const (
		noiseRegimes  = 3
		outageSubsets = 64
		crossedTraces = 21
	)
	return ProtocolMatrixSummary{
		CountsByActiveControls:      GraphCountsByOrder(graphs),
		TotalDesigns:                len(graphs),
		LogicalConditions:           collapse.LogicalCount,
		DistinctEndpoints:           collapse.DistinctCount,
		NoiseRegimes:                noiseRegimes,
		OutageSubsets6Slot:          outageSubsets,
		ScheduledConditionsPerWorld: len(graphs) * noiseRegimes * outageSubsets,
		CrossedTraces21Logical:      collapse.LogicalCount * crossedTraces,
		CrossedTraces21Distinct:     collapse.DistinctCount * crossedTraces,
	}, nil
}
