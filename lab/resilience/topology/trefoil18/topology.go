// Package trefoil18 implements Cogitamus Work Package 07: the 18-slot / 45-link
// Trefoil topology verifier, exhaustive 4,047-subset vertex-loss catalog through
// 4 losses with dual-traversal cross-validation, explicit 5-neighbor cut
// demonstrations, ChaCha8-seeded connected 5-regular rewires, Central Hub
// capacity and single-point-of-failure comparison, macro-failure drills, and
// deterministic JSON/CSV/Markdown reporting.
package trefoil18

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// ReportSchema identifies the deterministic JSON schema for Pkg 07 reports.
	ReportSchema = "resilience-trefoil18-report-v1"

	// ContractVersion pins the resilience contract version.
	ContractVersion = spec.ContractVersion

	// TrefoilVertexCount is the 18-slot count across three 6-slot neighborhoods.
	TrefoilVertexCount = 18

	// NeighborhoodSize is the 6-slot count per neighborhood (P, A, D, N, L, C).
	NeighborhoodSize = 6

	// NeighborhoodCount is the 3-neighborhood count (X, Y, Z).
	NeighborhoodCount = 3

	// TrefoilInternalEdges is 3 copies x 12 internal octahedral links = 36.
	TrefoilInternalEdges = 36

	// TrefoilExternalEdges is 3 inter-copy link triples x 3 = 9.
	TrefoilExternalEdges = 9

	// TrefoilEdgeCount is 36 internal + 9 external = 45 undirected links.
	TrefoilEdgeCount = TrefoilInternalEdges + TrefoilExternalEdges

	// TrefoilDegree is the uniform degree of every slot in the proposed Trefoil.
	TrefoilDegree = 5

	// TrefoilTriangleCount is 3 octahedra x 8 triangles = 24 triangles.
	TrefoilTriangleCount = 24

	// MaxLossSize is the maximum vertex loss count k in the exhaustive sweep.
	MaxLossSize = 4

	// ExpectedNonEmptySubsets4 is C(18,1)+C(18,2)+C(18,3)+C(18,4) = 18+153+816+3060 = 4047.
	ExpectedNonEmptySubsets4 = 4047

	// ExpectedTotalStates4 is 1 healthy state (k=0) + 4047 loss subsets = 4048.
	ExpectedTotalStates4 = 4048

	// DefaultLinkBandwidth is the nominal capacity per link under native 45-link layout.
	DefaultLinkBandwidth = 10.0

	// DefaultNodeQueueCapacity is the nominal forwarding/queue capacity per vertex.
	DefaultNodeQueueCapacity = 25.0

	// TotalNominalLinkCapacity is 45 * DefaultLinkBandwidth = 450.0.
	TotalNominalLinkCapacity = float64(TrefoilEdgeCount) * DefaultLinkBandwidth

	// TotalNominalNodeCapacity is 18 * DefaultNodeQueueCapacity = 450.0.
	TotalNominalNodeCapacity = float64(TrefoilVertexCount) * DefaultNodeQueueCapacity
)

var (
	// ErrInvalidGraph reports a malformed graph, self-loop, multiedge, or count mismatch.
	ErrInvalidGraph = errors.New("trefoil18: invalid graph")

	// ErrInvalidConfig reports invalid study, drill, or export configuration.
	ErrInvalidConfig = errors.New("trefoil18: invalid configuration")

	// ErrTraversalMismatch reports a disagreement between independent BFS, DFS, or Union-Find traversals.
	ErrTraversalMismatch = errors.New("trefoil18: traversal cross-validation mismatch")

	// ErrRewireFailed reports failure to construct a connected 5-regular rewire.
	ErrRewireFailed = errors.New("trefoil18: rewire generation failed")
)

// NeighborhoodID names one of the three 6-slot Trefoil neighborhoods (X, Y, Z).
type NeighborhoodID string

const (
	NeighborhoodX NeighborhoodID = "X"
	NeighborhoodY NeighborhoodID = "Y"
	NeighborhoodZ NeighborhoodID = "Z"
)

var canonicalNeighborhoods = [NeighborhoodCount]NeighborhoodID{
	NeighborhoodX,
	NeighborhoodY,
	NeighborhoodZ,
}

var canonicalSlots = [NeighborhoodSize]spec.SlotID{
	spec.SlotPrimary,
	spec.SlotAlternate,
	spec.SlotDepth,
	spec.SlotNoise,
	spec.SlotLateral,
	spec.Slot360,
}

// Edge represents a canonical undirected link {U, V} with U < V.
type Edge struct {
	U int `json:"u"`
	V int `json:"v"`
}

// NewEdge constructs a canonical undirected edge with U < V, rejecting self-loops.
func NewEdge(a, b int) (Edge, error) {
	if a < 0 || b < 0 || a == b {
		return Edge{}, fmt.Errorf("%w: invalid undirected edge (%d, %d)", ErrInvalidGraph, a, b)
	}
	if a > b {
		a, b = b, a
	}
	return Edge{U: a, V: b}, nil
}

// String returns the formatted edge label "u-v".
func (e Edge) String() string {
	return fmt.Sprintf("%d-%d", e.U, e.V)
}

// VertexMeta describes one physical slot and its logical/physical placements.
type VertexMeta struct {
	ID            int                `json:"id"`
	Label         string             `json:"label"`
	Neighborhood  NeighborhoodID     `json:"neighborhood"`
	LocalIndex    int                `json:"local_index"`
	Slot          spec.SlotID        `json:"slot"`
	IsObserver    bool               `json:"is_observer"`
	IsControl     bool               `json:"is_control"`
	SourceID      string             `json:"source_id,omitempty"`
	Placement     spec.SlotPlacement `json:"placement"`
	QueueCapacity float64            `json:"queue_capacity"`
}

// Graph holds a verified 18-slot undirected topology with edge and node capacities.
type Graph struct {
	Name              string       `json:"name"`
	Kind              string       `json:"kind"`
	Seed              uint64       `json:"seed,omitempty"`
	Vertices          []VertexMeta `json:"vertices"`
	Edges             []Edge       `json:"edges"`
	EdgeCapacities    []float64    `json:"edge_capacities"`
	HubVertex         int          `json:"hub_vertex"`
	TotalLinkCapacity float64      `json:"total_link_capacity"`
	TotalNodeCapacity float64      `json:"total_node_capacity"`
	Digest            string       `json:"digest"`

	adj [TrefoilVertexCount][]int
}

// Clone returns an independent deep copy of g.
func (g *Graph) Clone() *Graph {
	if g == nil {
		return nil
	}
	cp := *g
	cp.Vertices = slices.Clone(g.Vertices)
	cp.Edges = slices.Clone(g.Edges)
	cp.EdgeCapacities = slices.Clone(g.EdgeCapacities)
	for i := range TrefoilVertexCount {
		cp.adj[i] = slices.Clone(g.adj[i])
	}
	return &cp
}

// Adjacency returns a defensive copy of the sorted adjacency lists for g.
func (g *Graph) Adjacency() [][]int {
	out := make([][]int, len(g.Vertices))
	for i := range len(g.Vertices) {
		out[i] = slices.Clone(g.adj[i])
	}
	return out
}

// DefaultTrefoilVertices returns the canonical 18-slot vertex metadata across
// neighborhoods X (0..5), Y (6..11), and Z (12..17), each ordered (P, A, D, N, L, C)
// with independent default physical failure domains.
func DefaultTrefoilVertices() []VertexMeta {
	vertices := make([]VertexMeta, TrefoilVertexCount)
	for nIdx, nb := range canonicalNeighborhoods {
		for localIdx, slot := range canonicalSlots {
			id := nIdx*NeighborhoodSize + localIdx
			isObs := slot == spec.SlotPrimary || slot == spec.SlotAlternate
			srcID := ""
			if isObs {
				srcID = fmt.Sprintf("src:%s.%s", nb, slot)
			}
			vertices[id] = VertexMeta{
				ID:           id,
				Label:        fmt.Sprintf("%s.%s", nb, slot),
				Neighborhood: nb,
				LocalIndex:   localIdx,
				Slot:         slot,
				IsObserver:   isObs,
				IsControl:    !isObs,
				SourceID:     srcID,
				Placement: spec.SlotPlacement{
					Slot:          slot,
					PrincipalID:   fmt.Sprintf("principal-%s-%s", nb, slot),
					ModelID:       fmt.Sprintf("model-%s-%s", nb, slot),
					DeviceDomain:  fmt.Sprintf("dev-%s-%s", nb, slot),
					ServiceDomain: fmt.Sprintf("svc-%s-%s", nb, slot),
					ReplicaDomain: fmt.Sprintf("rep-%s", nb),
				},
				QueueCapacity: DefaultNodeQueueCapacity,
			}
		}
	}
	return vertices
}

// BuildProposedTrefoil18 constructs the proposed 18-slot / 45-link Trefoil graph
// strictly from its edge-list specification:
//   - Three octahedra X (0..5), Y (6..11), Z (12..17), each omitting (0,1), (2,3), (4,5) [36 internal links]
//   - External links for i in {0,1,2}: X[i]-Y[i+3], Y[i]-Z[i+3], Z[i]-X[i+3] [9 external links]
func BuildProposedTrefoil18() (*Graph, error) {
	edges := make([]Edge, 0, TrefoilEdgeCount)

	// 36 internal links: three K_{2,2,2} octahedra omitting (0,1), (2,3), (4,5).
	for copyIdx := range NeighborhoodCount {
		base := copyIdx * NeighborhoodSize
		for u := range NeighborhoodSize {
			for v := u + 1; v < NeighborhoodSize; v++ {
				if (u == 0 && v == 1) || (u == 2 && v == 3) || (u == 4 && v == 5) {
					continue
				}
				edges = append(edges, Edge{U: base + u, V: base + v})
			}
		}
	}

	// 9 external links: for i in {0,1,2}: X[i]-Y[i+3], Y[i]-Z[i+3], Z[i]-X[i+3].
	for i := range 3 {
		eXY, err := NewEdge(0*NeighborhoodSize+i, 1*NeighborhoodSize+i+3)
		if err != nil {
			return nil, err
		}
		eYZ, err := NewEdge(1*NeighborhoodSize+i, 2*NeighborhoodSize+i+3)
		if err != nil {
			return nil, err
		}
		eZX, err := NewEdge(2*NeighborhoodSize+i, 0*NeighborhoodSize+i+3)
		if err != nil {
			return nil, err
		}
		edges = append(edges, eXY, eYZ, eZX)
	}

	edgeCaps := make([]float64, len(edges))
	for i := range edgeCaps {
		edgeCaps[i] = DefaultLinkBandwidth
	}

	return NewGraphFromEdges("trefoil18-proposed", "trefoil18", 0, DefaultTrefoilVertices(), edges, edgeCaps, -1)
}

// NewGraphFromEdges validates vertices and edges (rejecting self-loops,
// out-of-range vertex IDs, multiedges, and invalid capacities), canonicalizes
// edge ordering, builds adjacency lists, and computes a deterministic digest.
func NewGraphFromEdges(
	name, kind string,
	seed uint64,
	vertices []VertexMeta,
	edges []Edge,
	edgeCaps []float64,
	hubVertex int,
) (*Graph, error) {
	if name == "" || kind == "" {
		return nil, fmt.Errorf("%w: empty graph name or kind", ErrInvalidGraph)
	}
	if len(vertices) != TrefoilVertexCount {
		return nil, fmt.Errorf("%w: expected %d vertices, got %d", ErrInvalidGraph, TrefoilVertexCount, len(vertices))
	}
	if hubVertex < -1 || hubVertex >= TrefoilVertexCount {
		return nil, fmt.Errorf("%w: hub_vertex %d outside [-1..%d)", ErrInvalidGraph, hubVertex, TrefoilVertexCount)
	}
	if len(edgeCaps) != 0 && len(edgeCaps) != len(edges) {
		return nil, fmt.Errorf("%w: edge_capacities length %d != edges length %d", ErrInvalidGraph, len(edgeCaps), len(edges))
	}

	verts := slices.Clone(vertices)
	var totalNodeCap float64
	for i, v := range verts {
		if v.ID != i {
			return nil, fmt.Errorf("%w: vertex[%d] has mismatched ID %d", ErrInvalidGraph, i, v.ID)
		}
		if err := v.Placement.Validate(); err != nil {
			return nil, fmt.Errorf("%w: vertex %d placement: %v", ErrInvalidGraph, i, err)
		}
		if v.QueueCapacity <= 0 {
			return nil, fmt.Errorf("%w: vertex %d queue_capacity %.4f must be > 0", ErrInvalidGraph, i, v.QueueCapacity)
		}
		totalNodeCap += v.QueueCapacity
	}

	type edgeWithCap struct {
		e   Edge
		cap float64
	}
	items := make([]edgeWithCap, len(edges))
	seen := make(map[Edge]struct{}, len(edges))
	for i, raw := range edges {
		if raw.U < 0 || raw.U >= TrefoilVertexCount || raw.V < 0 || raw.V >= TrefoilVertexCount {
			return nil, fmt.Errorf("%w: edge (%d, %d) out of range [0..%d)", ErrInvalidGraph, raw.U, raw.V, TrefoilVertexCount)
		}
		if raw.U == raw.V {
			return nil, fmt.Errorf("%w: self-loop on vertex %d", ErrInvalidGraph, raw.U)
		}
		e := raw
		if e.U > e.V {
			e.U, e.V = e.V, e.U
		}
		if _, dup := seen[e]; dup {
			return nil, fmt.Errorf("%w: duplicate/multiedge %s", ErrInvalidGraph, e)
		}
		seen[e] = struct{}{}
		c := DefaultLinkBandwidth
		if len(edgeCaps) > 0 {
			c = edgeCaps[i]
		}
		if c <= 0 {
			return nil, fmt.Errorf("%w: edge %s capacity %.4f must be > 0", ErrInvalidGraph, e, c)
		}
		items[i] = edgeWithCap{e: e, cap: c}
	}

	slices.SortFunc(items, func(a, b edgeWithCap) int {
		if d := cmp.Compare(a.e.U, b.e.U); d != 0 {
			return d
		}
		return cmp.Compare(a.e.V, b.e.V)
	})

	sortedEdges := make([]Edge, len(items))
	sortedCaps := make([]float64, len(items))
	var adj [TrefoilVertexCount][]int
	var totalLinkCap float64
	for i, item := range items {
		sortedEdges[i] = item.e
		sortedCaps[i] = item.cap
		totalLinkCap += item.cap
		adj[item.e.U] = append(adj[item.e.U], item.e.V)
		adj[item.e.V] = append(adj[item.e.V], item.e.U)
	}
	for i := range TrefoilVertexCount {
		slices.Sort(adj[i])
	}

	g := &Graph{
		Name:              name,
		Kind:              kind,
		Seed:              seed,
		Vertices:          verts,
		Edges:             sortedEdges,
		EdgeCapacities:    sortedCaps,
		HubVertex:         hubVertex,
		TotalLinkCapacity: totalLinkCap,
		TotalNodeCapacity: totalNodeCap,
		adj:               adj,
	}
	g.Digest = computeGraphDigest(g)
	return g, nil
}

// ValidateGraph verifies structural consistency of g from its edge list.
func ValidateGraph(g *Graph) error {
	if g == nil {
		return fmt.Errorf("%w: nil graph", ErrInvalidGraph)
	}
	rebuilt, err := NewGraphFromEdges(g.Name, g.Kind, g.Seed, g.Vertices, g.Edges, g.EdgeCapacities, g.HubVertex)
	if err != nil {
		return err
	}
	if g.Digest != "" && g.Digest != rebuilt.Digest {
		return fmt.Errorf("%w: graph digest mismatch %s != %s", ErrInvalidGraph, g.Digest, rebuilt.Digest)
	}
	return nil
}

// VerifyProposedTrefoil18 independently verifies that g matches the exact
// proposed 18-slot / 45-link Trefoil wiring (36 internal octahedral links +
// 9 external cross-copy links), every vertex degree == 5, triangle count == 24,
// zero self-loops/multiedges, connected, and exact vertex connectivity == 5.
func VerifyProposedTrefoil18(g *Graph) (StructuralInvariants, error) {
	if err := ValidateGraph(g); err != nil {
		return StructuralInvariants{}, err
	}
	expected, err := BuildProposedTrefoil18()
	if err != nil {
		return StructuralInvariants{}, err
	}
	if !slices.Equal(g.Edges, expected.Edges) {
		return StructuralInvariants{}, fmt.Errorf("%w: edge list does not match proposed Trefoil-18 wiring", ErrInvalidGraph)
	}
	inv, err := ComputeInvariants(g)
	if err != nil {
		return StructuralInvariants{}, err
	}
	if inv.VertexCount != TrefoilVertexCount ||
		inv.EdgeCount != TrefoilEdgeCount ||
		inv.SelfLoopCount != 0 ||
		inv.MultiEdgeCount != 0 ||
		!inv.IsRegular ||
		inv.RegularDegree != TrefoilDegree ||
		inv.TriangleCount != TrefoilTriangleCount ||
		!inv.Connected ||
		inv.ExactKappa != TrefoilDegree {
		return StructuralInvariants{}, fmt.Errorf("%w: proposed Trefoil-18 invariant check failed", ErrInvalidGraph)
	}
	return inv, nil
}

func computeGraphDigest(g *Graph) string {
	h := sha256.New()
	_, _ = h.Write([]byte("cogitamus/resilience/topology/trefoil18/graph/v1\n"))
	writeLenPrefixed(h, g.Name)
	writeLenPrefixed(h, g.Kind)
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], g.Seed)
	_, _ = h.Write(buf[:])
	binary.BigEndian.PutUint64(buf[:], uint64(g.HubVertex+1))
	_, _ = h.Write(buf[:])
	binary.BigEndian.PutUint64(buf[:], uint64(len(g.Vertices)))
	_, _ = h.Write(buf[:])
	for _, v := range g.Vertices {
		binary.BigEndian.PutUint64(buf[:], uint64(v.ID))
		_, _ = h.Write(buf[:])
		writeLenPrefixed(h, v.Label)
		writeLenPrefixed(h, string(v.Slot))
	}
	binary.BigEndian.PutUint64(buf[:], uint64(len(g.Edges)))
	_, _ = h.Write(buf[:])
	for i, e := range g.Edges {
		binary.BigEndian.PutUint64(buf[:], uint64(e.U))
		_, _ = h.Write(buf[:])
		binary.BigEndian.PutUint64(buf[:], uint64(e.V))
		_, _ = h.Write(buf[:])
		binary.BigEndian.PutUint64(buf[:], uint64(g.EdgeCapacities[i]*1000))
		_, _ = h.Write(buf[:])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func writeLenPrefixed(h interface{ Write([]byte) (int, error) }, s string) {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(len(s)))
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte(s))
}
