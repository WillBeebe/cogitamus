package router

import (
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// TotalControlMasks is 2^4 = 16 subsets of {D, N, L, C}.
	TotalControlMasks = 16

	// TotalChallengeGraphs is 1 + 4 + 12 + 32 + 64 = 113 undirected challenge graphs.
	TotalChallengeGraphs = 113

	// TotalLogicalConditions is 16 masks x 2 review modes = 32 logical arms.
	TotalLogicalConditions = 32

	// TotalDistinctExecutions is 32 - 5 equivalent empty/singleton pairs = 27.
	TotalDistinctExecutions = 27
)

// UndirectedEdge represents a symmetric challenge link {A, B} between two
// distinct control roles in canonical order (RoleIndex(A) < RoleIndex(B)).
type UndirectedEdge struct {
	A spec.SwitchRole `json:"a"`
	B spec.SwitchRole `json:"b"`
}

// NewUndirectedEdge constructs a canonically ordered undirected edge between
// two distinct valid control roles.
func NewUndirectedEdge(r1, r2 spec.SwitchRole) (UndirectedEdge, error) {
	if !r1.Valid() || !r2.Valid() || r1 == r2 {
		return UndirectedEdge{}, fmt.Errorf("%w: invalid undirected edge (%q, %q)", ErrInvalidConfig, r1, r2)
	}
	if RoleIndex(r1) < RoleIndex(r2) {
		return UndirectedEdge{A: r1, B: r2}, nil
	}
	return UndirectedEdge{A: r2, B: r1}, nil
}

// String returns the canonical edge identifier such as "D-N".
func (e UndirectedEdge) String() string {
	return string(e.A) + "-" + string(e.B)
}

// DirectedEdges expands e into the two corresponding directed ChallengeEdges.
func (e UndirectedEdge) DirectedEdges() []spec.ChallengeEdge {
	return []spec.ChallengeEdge{
		{From: e.A, To: e.B},
		{From: e.B, To: e.A},
	}
}

var allUndirectedPairs = []UndirectedEdge{
	{A: spec.SwitchDepth, B: spec.SwitchNoise},
	{A: spec.SwitchDepth, B: spec.SwitchLateral},
	{A: spec.SwitchDepth, B: spec.SwitchThreeSixty},
	{A: spec.SwitchNoise, B: spec.SwitchLateral},
	{A: spec.SwitchNoise, B: spec.SwitchThreeSixty},
	{A: spec.SwitchLateral, B: spec.SwitchThreeSixty},
}

// AllUndirectedPairs returns the six possible undirected pairs among D, N, L, C
// in canonical order.
func AllUndirectedPairs() []UndirectedEdge {
	return slices.Clone(allUndirectedPairs)
}

// EnumerateMasks returns all 16 ControlMasks ordered by active control count
// (0, 1, 2, 3, 4) and canonical role order (D, N, L, C).
func EnumerateMasks() []spec.ControlMask {
	out := make([]spec.ControlMask, 0, TotalControlMasks)
	for targetCount := 0; targetCount <= len(controlRoles); targetCount++ {
		appendMasksOfSize(&out, 0, targetCount, spec.ControlMask{})
	}
	return out
}

func appendMasksOfSize(out *[]spec.ControlMask, startIdx, remaining int, cur spec.ControlMask) {
	if remaining == 0 {
		*out = append(*out, cur)
		return
	}
	for i := startIdx; i <= len(controlRoles)-remaining; i++ {
		next := setMaskRole(cur, controlRoles[i], true)
		appendMasksOfSize(out, i+1, remaining-1, next)
	}
}

func setMaskRole(m spec.ControlMask, r spec.SwitchRole, on bool) spec.ControlMask {
	switch r {
	case spec.SwitchDepth:
		m.Depth = on
	case spec.SwitchNoise:
		m.Noise = on
	case spec.SwitchLateral:
		m.Lateral = on
	case spec.SwitchThreeSixty:
		m.ThreeSixty = on
	}
	return m
}

// ActiveControls returns the active switches in m in canonical order (D, N, L, C).
func ActiveControls(m spec.ControlMask) []spec.SwitchRole {
	var out []spec.SwitchRole
	for _, r := range controlRoles {
		if m.Has(r) {
			out = append(out, r)
		}
	}
	return out
}

// ChallengeGraph describes one canonical entry in the complete 113-graph design
// space (1 + 4 + 12 + 32 + 64 = 113).
type ChallengeGraph struct {
	Index           int                  `json:"index"`
	Mask            spec.ControlMask     `json:"mask"`
	MaskCode        string               `json:"mask_code"`
	ActiveControls  []spec.SwitchRole    `json:"active_controls"`
	ReviewMode      spec.ReviewMode      `json:"review_mode"`
	UndirectedEdges []UndirectedEdge     `json:"undirected_edges"`
	ChallengeEdges  []spec.ChallengeEdge `json:"challenge_edges"`
	Digest          string               `json:"digest"`
}

// IsPrivateEndpoint reports whether g is the zero-edge private endpoint for its mask.
func (g ChallengeGraph) IsPrivateEndpoint() bool {
	return len(g.UndirectedEdges) == 0
}

// IsOverlappingEndpoint reports whether g is the complete-edge overlapping
// endpoint for its mask (matching the empty/singleton private endpoint when
// len(ActiveControls) <= 1).
func (g ChallengeGraph) IsOverlappingEndpoint() bool {
	k := len(g.ActiveControls)
	maxEdges := k * (k - 1) / 2
	return len(g.UndirectedEdges) == maxEdges
}

// IsEndpoint reports whether g belongs to the 27-design primary factorial endpoints.
func (g ChallengeGraph) IsEndpoint() bool {
	return g.IsPrivateEndpoint() || g.IsOverlappingEndpoint()
}

type graphDigestPayload struct {
	Mask            spec.ControlMask     `json:"mask"`
	ReviewMode      spec.ReviewMode      `json:"review_mode"`
	UndirectedEdges []UndirectedEdge     `json:"undirected_edges"`
	ChallengeEdges  []spec.ChallengeEdge `json:"challenge_edges"`
}

func buildChallengeGraph(index int, mask spec.ControlMask, uEdges []UndirectedEdge) (ChallengeGraph, error) {
	active := ActiveControls(mask)
	directed := make([]spec.ChallengeEdge, 0, len(uEdges)*2)
	for _, ue := range uEdges {
		directed = append(directed, ue.DirectedEdges()...)
	}
	mode := spec.ReviewPrivate
	if len(directed) > 0 {
		mode = spec.ReviewOverlapping
	}
	payload := graphDigestPayload{
		Mask:            mask,
		ReviewMode:      mode,
		UndirectedEdges: uEdges,
		ChallengeEdges:  directed,
	}
	digest, err := spec.CanonicalDigest(payload)
	if err != nil {
		return ChallengeGraph{}, err
	}
	return ChallengeGraph{
		Index:           index,
		Mask:            mask,
		MaskCode:        mask.MaskCode(),
		ActiveControls:  active,
		ReviewMode:      mode,
		UndirectedEdges: slices.Clone(uEdges),
		ChallengeEdges:  directed,
		Digest:          digest,
	}, nil
}

var cachedAllGraphs = computeAllGraphs()

func cloneChallengeGraph(g ChallengeGraph) ChallengeGraph {
	cp := g
	cp.ActiveControls = slices.Clone(g.ActiveControls)
	cp.UndirectedEdges = slices.Clone(g.UndirectedEdges)
	cp.ChallengeEdges = slices.Clone(g.ChallengeEdges)
	return cp
}

// EnumerateAllGraphs returns all 113 undirected challenge graphs across all 16
// ControlMasks (1 + 4 + 12 + 32 + 64 = 113) in deterministic canonical order
// with unique indices [0..112] and SHA-256 digests.
func EnumerateAllGraphs() []ChallengeGraph {
	out := make([]ChallengeGraph, len(cachedAllGraphs))
	for i, g := range cachedAllGraphs {
		out[i] = cloneChallengeGraph(g)
	}
	return out
}

func computeAllGraphs() []ChallengeGraph {
	masks := EnumerateMasks()
	out := make([]ChallengeGraph, 0, TotalChallengeGraphs)
	idx := 0
	for _, mask := range masks {
		var eligible []UndirectedEdge
		for _, pair := range allUndirectedPairs {
			if mask.Has(pair.A) && mask.Has(pair.B) {
				eligible = append(eligible, pair)
			}
		}
		subsets := 1 << len(eligible)
		for bits := range subsets {
			var chosen []UndirectedEdge
			for bit, pair := range eligible {
				if bits&(1<<bit) != 0 {
					chosen = append(chosen, pair)
				}
			}
			g, err := buildChallengeGraph(idx, mask, chosen)
			if err != nil {
				panic(err)
			}
			out = append(out, g)
			idx++
		}
	}
	return out
}

// GraphByMaskAndEdges reconstructs the exact ChallengeGraph (including canonical
// Index and Digest) from a ControlMask and its active undirected ChallengeEdges.
// Every undirected link must appear in both directions (A->B and B->A) and connect
// active distinct controls in mask.
func GraphByMaskAndEdges(mask spec.ControlMask, edges []spec.ChallengeEdge) (ChallengeGraph, error) {
	if len(edges) > 12 {
		return ChallengeGraph{}, fmt.Errorf("%w: challenge edge count %d exceeds 12", spec.ErrBudgetExceeded, len(edges))
	}
	directedSet := make(map[spec.ChallengeEdge]struct{}, len(edges))
	for _, e := range edges {
		if err := e.Validate(); err != nil {
			return ChallengeGraph{}, err
		}
		if !mask.Has(e.From) || !mask.Has(e.To) {
			return ChallengeGraph{}, fmt.Errorf("%w: challenge edge %s->%s uses inactive control in mask %s", ErrInvalidConfig, e.From, e.To, mask.MaskCode())
		}
		if _, dup := directedSet[e]; dup {
			return ChallengeGraph{}, fmt.Errorf("%w: duplicate challenge edge %s->%s", ErrInvalidConfig, e.From, e.To)
		}
		directedSet[e] = struct{}{}
	}
	uSet := make(map[UndirectedEdge]struct{}, len(edges)/2)
	for e := range directedSet {
		rev := spec.ChallengeEdge{From: e.To, To: e.From}
		if _, ok := directedSet[rev]; !ok {
			return ChallengeGraph{}, fmt.Errorf("%w: challenge edge %s->%s missing symmetric reverse %s->%s", ErrInvalidConfig, e.From, e.To, e.To, e.From)
		}
		ue, err := NewUndirectedEdge(e.From, e.To)
		if err != nil {
			return ChallengeGraph{}, err
		}
		uSet[ue] = struct{}{}
	}
	for _, g := range cachedAllGraphs {
		if g.Mask != mask || len(g.UndirectedEdges) != len(uSet) {
			continue
		}
		match := true
		for _, ue := range g.UndirectedEdges {
			if _, ok := uSet[ue]; !ok {
				match = false
				break
			}
		}
		if match {
			return cloneChallengeGraph(g), nil
		}
	}
	return ChallengeGraph{}, fmt.Errorf("%w: graph not found for mask %s", ErrInvalidConfig, mask.MaskCode())
}

// LogicalCondition represents one of the 32 logical factorial arms
// (16 ControlMasks x 2 ReviewModes) mapped to its canonical execution graph.
// The 5 empty/singleton masks share their execution graph across private and
// overlapping modes, yielding 27 distinct execution graphs.
type LogicalCondition struct {
	LogicalIndex       int              `json:"logical_index"`
	Mask               spec.ControlMask `json:"mask"`
	MaskCode           string           `json:"mask_code"`
	ReviewMode         spec.ReviewMode  `json:"review_mode"`
	DistinctGraphIndex int              `json:"distinct_graph_index"`
	DistinctDigest     string           `json:"distinct_digest"`
	SharedWithPrivate  bool             `json:"shared_with_private"`
}

// EnumerateLogicalConditions returns all 32 logical factorial conditions
// (16 masks x 2 review modes) and the exact count of distinct executions (27).
func EnumerateLogicalConditions() ([]LogicalCondition, int) {
	allGraphs := EnumerateAllGraphs()
	privateByMask := make(map[spec.ControlMask]ChallengeGraph, TotalControlMasks)
	overlapByMask := make(map[spec.ControlMask]ChallengeGraph, TotalControlMasks)
	for _, g := range allGraphs {
		if g.IsPrivateEndpoint() {
			privateByMask[g.Mask] = g
		}
		if g.IsOverlappingEndpoint() {
			overlapByMask[g.Mask] = g
		}
	}

	masks := EnumerateMasks()
	out := make([]LogicalCondition, 0, TotalLogicalConditions)
	distinctDigests := make(map[string]struct{}, TotalDistinctExecutions)
	idx := 0
	for _, mode := range []spec.ReviewMode{spec.ReviewPrivate, spec.ReviewOverlapping} {
		for _, mask := range masks {
			var g ChallengeGraph
			if mode == spec.ReviewPrivate {
				g = privateByMask[mask]
			} else {
				g = overlapByMask[mask]
			}
			distinctDigests[g.Digest] = struct{}{}
			out = append(out, LogicalCondition{
				LogicalIndex:       idx,
				Mask:               mask,
				MaskCode:           mask.MaskCode(),
				ReviewMode:         mode,
				DistinctGraphIndex: g.Index,
				DistinctDigest:     g.Digest,
				SharedWithPrivate:  mode == spec.ReviewOverlapping && len(ActiveControls(mask)) <= 1,
			})
			idx++
		}
	}
	return out, len(distinctDigests)
}

// FilterChallengeEdges returns the sorted, deduplicated set of active
// ChallengeEdges permitted during Pass 2 given mode, mask, and offline slots.
// In ReviewPrivate mode it always returns nil.
func FilterChallengeEdges(mode spec.ReviewMode, mask spec.ControlMask, offline []spec.SlotID, edges []spec.ChallengeEdge) []spec.ChallengeEdge {
	if mode != spec.ReviewOverlapping || len(edges) == 0 {
		return nil
	}
	offlineSet := make(map[spec.SlotID]struct{}, len(offline))
	for _, s := range offline {
		offlineSet[s] = struct{}{}
	}
	seen := make(map[spec.ChallengeEdge]struct{}, len(edges))
	out := make([]spec.ChallengeEdge, 0, len(edges))
	for _, e := range edges {
		if e.Validate() != nil {
			continue
		}
		if !mask.Has(e.From) || !mask.Has(e.To) {
			continue
		}
		if _, off := offlineSet[RoleSlot(e.From)]; off {
			continue
		}
		if _, off := offlineSet[RoleSlot(e.To)]; off {
			continue
		}
		if _, dup := seen[e]; dup {
			continue
		}
		seen[e] = struct{}{}
		out = append(out, e)
	}
	slices.SortFunc(out, compareChallengeEdge)
	return out
}

func compareChallengeEdge(a, b spec.ChallengeEdge) int {
	if df := RoleIndex(a.From) - RoleIndex(b.From); df != 0 {
		return df
	}
	return RoleIndex(a.To) - RoleIndex(b.To)
}
