// Package slot6 implements Cogitamus Work Package 07's exhaustive 64-subset
// 6-slot topology analysis across Star, Ring, Octahedron, and Complete K_6 under
// native unit link capacity versus equal-total-link-capacity budgets.
package slot6

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// SlotCount is the fixed number of physical neighborhood slots (P, A, D, N, L, C).
	SlotCount = 6

	// MaskCount is 2^6 = 64 total offline slot subsets (masks 0..63).
	MaskCount = 64

	// SchemaVersion identifies the deterministic catalog output schema.
	SchemaVersion = "resilience-topology-slot6-v1"
)

var (
	// ErrInvalidTopology reports malformed vertex counts, slots, edges, or invariants.
	ErrInvalidTopology = fmt.Errorf("%w: invalid 6-slot topology", spec.ErrInvalidContract)

	// ErrInvalidMask reports an offline bitmask outside [0..63].
	ErrInvalidMask = fmt.Errorf("%w: invalid 6-slot offline mask", spec.ErrInvalidContract)

	// ErrInvalidCapacity reports invalid capacity or demand configuration.
	ErrInvalidCapacity = fmt.Errorf("%w: invalid capacity configuration", spec.ErrInvalidContract)

	// ErrTraversalMismatch reports a disagreement between independent graph traversals.
	ErrTraversalMismatch = errors.New("slot6: independent traversal connectivity mismatch")

	// ErrInvalidConfig reports invalid task or catalog evaluation configuration.
	ErrInvalidConfig = fmt.Errorf("%w: invalid slot6 configuration", spec.ErrInvalidContract)
)

// TopologyKind identifies one of the four canonical 6-slot topologies or custom graphs.
type TopologyKind string

const (
	TopologyStar       TopologyKind = "star"
	TopologyRing       TopologyKind = "ring"
	TopologyOctahedron TopologyKind = "octahedron"
	TopologyComplete   TopologyKind = "complete_k6"
	TopologyCustom     TopologyKind = "custom"
)

// Valid reports whether k is a recognized topology kind.
func (k TopologyKind) Valid() bool {
	switch k {
	case TopologyStar, TopologyRing, TopologyOctahedron, TopologyComplete, TopologyCustom:
		return true
	default:
		return false
	}
}

var canonicalSlots = [SlotCount]spec.SlotID{
	spec.SlotPrimary,
	spec.SlotAlternate,
	spec.SlotDepth,
	spec.SlotNoise,
	spec.SlotLateral,
	spec.Slot360,
}

// NeighborhoodSlots returns the 6 physical neighborhood slots in canonical
// vertex order 0..5: P, A, D, N, L, C.
func NeighborhoodSlots() [SlotCount]spec.SlotID {
	return canonicalSlots
}

// SlotIndex returns the canonical vertex index [0..5] for slot s, or -1.
func SlotIndex(s spec.SlotID) int {
	for i, cand := range canonicalSlots {
		if cand == s {
			return i
		}
	}
	return -1
}

// Edge represents a single undirected link between two distinct vertices U < V.
type Edge struct {
	U     int         `json:"u"`
	V     int         `json:"v"`
	SlotU spec.SlotID `json:"slot_u,omitempty"`
	SlotV spec.SlotID `json:"slot_v,omitempty"`
}

// Label returns a deterministic ASCII label such as "P-A".
func (e Edge) Label() string {
	if e.SlotU != "" && e.SlotV != "" {
		return string(e.SlotU) + "-" + string(e.SlotV)
	}
	return fmt.Sprintf("%d-%d", e.U, e.V)
}

// IntactSummary holds counts and graph-theoretic invariants computed strictly from
// the topology's explicit edge list.
type IntactSummary struct {
	Kind             TopologyKind   `json:"kind"`
	Name             string         `json:"name"`
	VertexCount      int            `json:"vertex_count"`
	EdgeCount        int            `json:"edge_count"`
	Degrees          [SlotCount]int `json:"degrees"`
	MinDegree        int            `json:"min_degree"`
	MaxDegree        int            `json:"max_degree"`
	IsRegular        bool           `json:"is_regular"`
	RegularDegree    int            `json:"regular_degree,omitempty"`
	TriangleCount    int            `json:"triangle_count"`
	MinVertexCut     int            `json:"min_vertex_cut"`
	MinVertexCutSet  []spec.SlotID  `json:"min_vertex_cut_set"`
	MinEdgeCut       int            `json:"min_edge_cut"`
	Connected        bool           `json:"connected"`
	Diameter         int            `json:"diameter"`
	MeanShortestPath float64        `json:"mean_shortest_path"`
	MaxBetweenness   float64        `json:"max_betweenness"`
}

// Topology represents an immutable 6-slot undirected communication graph
// constructed from an explicit edge list.
type Topology struct {
	kind       TopologyKind
	name       string
	slots      [SlotCount]spec.SlotID
	edges      []Edge
	adjMat     [SlotCount][SlotCount]bool
	adjList    [SlotCount][]int
	intact     IntactSummary
	observerIx []int
}

// NewTopology constructs and verifies a 6-slot topology strictly from an explicit
// slot ordering and explicit undirected edge list.
func NewTopology(kind TopologyKind, name string, slots []spec.SlotID, edges []Edge) (*Topology, error) {
	if !kind.Valid() {
		return nil, fmt.Errorf("%w: unknown topology kind %q", ErrInvalidTopology, kind)
	}
	trimmedName := strings.TrimSpace(name)
	if trimmedName == "" {
		return nil, fmt.Errorf("%w: empty topology name", ErrInvalidTopology)
	}
	if len(slots) != SlotCount {
		return nil, fmt.Errorf("%w: expected %d slots, got %d", ErrInvalidTopology, SlotCount, len(slots))
	}

	var slotArr [SlotCount]spec.SlotID
	seenSlots := make(map[spec.SlotID]struct{}, SlotCount)
	var observerIx []int
	for i, s := range slots {
		if !s.IsNeighborhoodSlot() {
			return nil, fmt.Errorf("%w: slot[%d]=%q is not a neighborhood slot (P,A,D,N,L,C)", ErrInvalidTopology, i, s)
		}
		if _, dup := seenSlots[s]; dup {
			return nil, fmt.Errorf("%w: duplicate slot %q", ErrInvalidTopology, s)
		}
		seenSlots[s] = struct{}{}
		slotArr[i] = s
		if s == spec.SlotPrimary || s == spec.SlotAlternate {
			observerIx = append(observerIx, i)
		}
	}

	seenEdges := make(map[[2]int]struct{}, len(edges))
	canonEdges := make([]Edge, 0, len(edges))
	var adjMat [SlotCount][SlotCount]bool
	for i, e := range edges {
		if e.U < 0 || e.U >= SlotCount || e.V < 0 || e.V >= SlotCount {
			return nil, fmt.Errorf("%w: edge[%d] (%d,%d) vertex out of range [0..%d)", ErrInvalidTopology, i, e.U, e.V, SlotCount)
		}
		if e.U == e.V {
			return nil, fmt.Errorf("%w: edge[%d] (%d,%d) is a self-loop", ErrInvalidTopology, i, e.U, e.V)
		}
		u, v := e.U, e.V
		slotU, slotV := e.SlotU, e.SlotV
		if u > v {
			u, v = v, u
			slotU, slotV = slotV, slotU
		}
		if slotU != "" && slotU != slotArr[u] {
			return nil, fmt.Errorf("%w: edge[%d] slot_u %q != slots[%d] %q", ErrInvalidTopology, i, slotU, u, slotArr[u])
		}
		if slotV != "" && slotV != slotArr[v] {
			return nil, fmt.Errorf("%w: edge[%d] slot_v %q != slots[%d] %q", ErrInvalidTopology, i, slotV, v, slotArr[v])
		}
		pair := [2]int{u, v}
		if _, dup := seenEdges[pair]; dup {
			return nil, fmt.Errorf("%w: duplicate undirected edge (%d,%d)", ErrInvalidTopology, u, v)
		}
		seenEdges[pair] = struct{}{}
		adjMat[u][v] = true
		adjMat[v][u] = true
		canonEdges = append(canonEdges, Edge{
			U:     u,
			V:     v,
			SlotU: slotArr[u],
			SlotV: slotArr[v],
		})
	}

	slices.SortFunc(canonEdges, func(a, b Edge) int {
		if a.U != b.U {
			return cmp.Compare(a.U, b.U)
		}
		return cmp.Compare(a.V, b.V)
	})

	var adjList [SlotCount][]int
	var degrees [SlotCount]int
	degreeSum := 0
	for u := range SlotCount {
		for v := range SlotCount {
			if adjMat[u][v] {
				adjList[u] = append(adjList[u], v)
			}
		}
		degrees[u] = len(adjList[u])
		degreeSum += degrees[u]
	}
	if degreeSum != 2*len(canonEdges) {
		return nil, fmt.Errorf("%w: handshaking lemma violated (%d != 2*%d)", ErrInvalidTopology, degreeSum, len(canonEdges))
	}

	minDeg, maxDeg := degrees[0], degrees[0]
	for _, d := range degrees[1:] {
		if d < minDeg {
			minDeg = d
		}
		if d > maxDeg {
			maxDeg = d
		}
	}
	isRegular := minDeg == maxDeg
	regDeg := 0
	if isRegular {
		regDeg = minDeg
	}

	triangles := countTriangles(adjMat)

	t := &Topology{
		kind:       kind,
		name:       trimmedName,
		slots:      slotArr,
		edges:      canonEdges,
		adjMat:     adjMat,
		adjList:    adjList,
		observerIx: observerIx,
	}

	allOnline := [SlotCount]bool{true, true, true, true, true, true}
	conn, err := t.crossValidateOnline(0, allOnline)
	if err != nil {
		return nil, err
	}
	kappa, cutWitness := exactMinVertexCut(t.adjMat, allOnline, t.slots)
	lambda := exactMinEdgeCut(t.adjMat, allOnline)
	sp := computeShortestPathsAndBetweenness(t.adjList, allOnline)

	t.intact = IntactSummary{
		Kind:             kind,
		Name:             trimmedName,
		VertexCount:      SlotCount,
		EdgeCount:        len(canonEdges),
		Degrees:          degrees,
		MinDegree:        minDeg,
		MaxDegree:        maxDeg,
		IsRegular:        isRegular,
		RegularDegree:    regDeg,
		TriangleCount:    triangles,
		MinVertexCut:     kappa,
		MinVertexCutSet:  cutWitness,
		MinEdgeCut:       lambda,
		Connected:        conn.IsConnected,
		Diameter:         sp.diameter,
		MeanShortestPath: sp.meanShortestPath,
		MaxBetweenness:   sp.maxBetweenness,
	}

	return t, nil
}

func countTriangles(adjMat [SlotCount][SlotCount]bool) int {
	triangles := 0
	for i := range SlotCount {
		for j := i + 1; j < SlotCount; j++ {
			if !adjMat[i][j] {
				continue
			}
			for k := j + 1; k < SlotCount; k++ {
				if adjMat[i][k] && adjMat[j][k] {
					triangles++
				}
			}
		}
	}
	return triangles
}

// Kind returns the topology kind identifier.
func (t *Topology) Kind() TopologyKind {
	if t == nil {
		return ""
	}
	return t.kind
}

// Name returns the human-readable topology name.
func (t *Topology) Name() string {
	if t == nil {
		return ""
	}
	return t.name
}

// Slots returns the 6 slot IDs ordered by vertex index 0..5.
func (t *Topology) Slots() [SlotCount]spec.SlotID {
	if t == nil {
		return [SlotCount]spec.SlotID{}
	}
	return t.slots
}

// Edges returns an independent copy of the explicit undirected edge list.
func (t *Topology) Edges() []Edge {
	if t == nil {
		return nil
	}
	return slices.Clone(t.edges)
}

// Intact returns an independent copy of the intact graph verification summary.
func (t *Topology) Intact() IntactSummary {
	if t == nil {
		return IntactSummary{}
	}
	cp := t.intact
	cp.MinVertexCutSet = slices.Clone(t.intact.MinVertexCutSet)
	return cp
}

// VerifyCounts checks from scratch that t's edge list yields the expected
// edge count, min/max degrees, triangle count, and exact minimal vertex cut.
func (t *Topology) VerifyCounts(expectedEdges, expectedMinDeg, expectedMaxDeg, expectedTriangles, expectedKappa int) error {
	if t == nil {
		return fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	rebuilt, err := NewTopology(t.kind, t.name, t.slots[:], t.edges)
	if err != nil {
		return err
	}
	s := rebuilt.intact
	if s.EdgeCount != expectedEdges {
		return fmt.Errorf("%w: %s edge count %d != expected %d", ErrInvalidTopology, t.kind, s.EdgeCount, expectedEdges)
	}
	if s.MinDegree != expectedMinDeg || s.MaxDegree != expectedMaxDeg {
		return fmt.Errorf("%w: %s degrees [%d..%d] != expected [%d..%d]", ErrInvalidTopology, t.kind, s.MinDegree, s.MaxDegree, expectedMinDeg, expectedMaxDeg)
	}
	if s.TriangleCount != expectedTriangles {
		return fmt.Errorf("%w: %s triangle count %d != expected %d", ErrInvalidTopology, t.kind, s.TriangleCount, expectedTriangles)
	}
	if s.MinVertexCut != expectedKappa {
		return fmt.Errorf("%w: %s kappa(G)=%d != expected %d", ErrInvalidTopology, t.kind, s.MinVertexCut, expectedKappa)
	}
	return nil
}

// Star constructs the 6-slot Star topology (hub vertex 0/P, leaves 1..5,
// 5 undirected links, hub deg 5, leaf deg 1, 0 triangles, kappa=1).
func Star() (*Topology, error) {
	slots := NeighborhoodSlots()
	edges := []Edge{
		{U: 0, V: 1},
		{U: 0, V: 2},
		{U: 0, V: 3},
		{U: 0, V: 4},
		{U: 0, V: 5},
	}
	t, err := NewTopology(TopologyStar, "Star", slots[:], edges)
	if err != nil {
		return nil, err
	}
	if err := t.VerifyCounts(5, 1, 5, 0, 1); err != nil {
		return nil, err
	}
	return t, nil
}

// Ring constructs the 6-slot Ring C_6 topology (0-1-2-3-4-5-0,
// 6 undirected links, 2-regular, 0 triangles, kappa=2).
func Ring() (*Topology, error) {
	slots := NeighborhoodSlots()
	edges := []Edge{
		{U: 0, V: 1},
		{U: 1, V: 2},
		{U: 2, V: 3},
		{U: 3, V: 4},
		{U: 4, V: 5},
		{U: 5, V: 0},
	}
	t, err := NewTopology(TopologyRing, "Ring", slots[:], edges)
	if err != nil {
		return nil, err
	}
	if err := t.VerifyCounts(6, 2, 2, 0, 2); err != nil {
		return nil, err
	}
	return t, nil
}

// Octahedron constructs the 6-slot Octahedron topology (every pair over 0..5
// except antipodal pairs (0,1), (2,3), (4,5): 12 undirected links, 4-regular,
// 8 triangles, kappa=4).
func Octahedron() (*Topology, error) {
	slots := NeighborhoodSlots()
	edges := make([]Edge, 0, 12)
	for u := range SlotCount {
		for v := u + 1; v < SlotCount; v++ {
			if (u == 0 && v == 1) || (u == 2 && v == 3) || (u == 4 && v == 5) {
				continue
			}
			edges = append(edges, Edge{U: u, V: v})
		}
	}
	t, err := NewTopology(TopologyOctahedron, "Octahedron", slots[:], edges)
	if err != nil {
		return nil, err
	}
	if err := t.VerifyCounts(12, 4, 4, 8, 4); err != nil {
		return nil, err
	}
	return t, nil
}

// Complete constructs the 6-slot Complete K_6 topology (all 15 undirected links,
// 5-regular, 20 triangles, kappa=5).
func Complete() (*Topology, error) {
	slots := NeighborhoodSlots()
	edges := make([]Edge, 0, 15)
	for u := range SlotCount {
		for v := u + 1; v < SlotCount; v++ {
			edges = append(edges, Edge{U: u, V: v})
		}
	}
	t, err := NewTopology(TopologyComplete, "Complete K_6", slots[:], edges)
	if err != nil {
		return nil, err
	}
	if err := t.VerifyCounts(15, 5, 5, 20, 5); err != nil {
		return nil, err
	}
	return t, nil
}

// CanonicalTopologies constructs and verifies all four canonical 6-slot topologies
// in deterministic order: Star, Ring, Octahedron, Complete K_6.
func CanonicalTopologies() ([]*Topology, error) {
	builders := []func() (*Topology, error){
		Star,
		Ring,
		Octahedron,
		Complete,
	}
	out := make([]*Topology, 0, len(builders))
	for _, fn := range builders {
		topo, err := fn()
		if err != nil {
			return nil, err
		}
		out = append(out, topo)
	}
	return out, nil
}
