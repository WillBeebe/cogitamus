package slot6

import (
	"fmt"
	"math/bits"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ConnectivityReport records surviving vertices, independent-traversal-verified
// connected components, isolated singletons (degree 0), surviving degree bounds,
// and exact minimal vertex/edge cuts for one offline subset mask.
type ConnectivityReport struct {
	OfflineMask            uint8                      `json:"offline_mask"`
	LossCount              int                        `json:"loss_count"`
	SurvivingCount         int                        `json:"surviving_count"`
	EmptySurvivorSet       bool                       `json:"empty_survivor_set"`
	OfflineSlots           []spec.SlotID              `json:"offline_slots"`
	SurvivingSlots         []spec.SlotID              `json:"surviving_slots"`
	OfflineVertices        []int                      `json:"-"`
	SurvivingVertices      []int                      `json:"-"`
	SurvivingEdgeCount     int                        `json:"surviving_edge_count"`
	SurvivingEdges         []Edge                     `json:"surviving_edges"`
	Components             [][]spec.SlotID            `json:"components"`
	ComponentVertices      [][]int                    `json:"-"`
	ComponentCount         int                        `json:"component_count"`
	LargestComponentSize   int                        `json:"largest_component_size"`
	IsConnected            bool                       `json:"is_connected"`
	IsolatedSingletons     []spec.SlotID              `json:"isolated_singletons"`
	IsolatedSingletonCount int                        `json:"isolated_singleton_count"`
	SurvivingDegrees       [SlotCount]int             `json:"surviving_degrees"`
	MinSurvivingDegree     int                        `json:"min_surviving_degree"`
	MaxSurvivingDegree     int                        `json:"max_surviving_degree"`
	MinVertexCut           int                        `json:"min_vertex_cut"`
	MinVertexCutSet        []spec.SlotID              `json:"min_vertex_cut_set"`
	MinEdgeCut             int                        `json:"min_edge_cut"`
	ComponentByVertex      [SlotCount]int             `json:"-"`
	Reachable              [SlotCount][SlotCount]bool `json:"-"`
	BFSAgreed              bool                       `json:"bfs_agreed"`
	DFSAgreed              bool                       `json:"dfs_agreed"`
	UnionFindAgreed        bool                       `json:"union_find_agreed"`
	TraversalAgreement     bool                       `json:"traversal_agreement"`
}

type traversalResult struct {
	components  [][]int
	compByVert  [SlotCount]int
	reachable   [SlotCount][SlotCount]bool
	isConnected bool
}

// MaskToOnline maps an offline bitmask in [0..63] to per-vertex online flags.
// Bit i set means vertex i is offline.
func MaskToOnline(offlineMask uint8) ([SlotCount]bool, error) {
	if offlineMask >= MaskCount {
		return [SlotCount]bool{}, fmt.Errorf("%w: mask %d outside [0..%d)", ErrInvalidMask, offlineMask, MaskCount)
	}
	var online [SlotCount]bool
	for i := range SlotCount {
		online[i] = (offlineMask & (1 << i)) == 0
	}
	return online, nil
}

// MaskForSlots encodes a list of offline neighborhood slots into its canonical
// 6-bit mask [0..63] under canonical vertex order (P, A, D, N, L, C).
func MaskForSlots(offlineSlots ...spec.SlotID) (uint8, error) {
	var mask uint8
	for _, s := range offlineSlots {
		idx := SlotIndex(s)
		if idx < 0 {
			return 0, fmt.Errorf("%w: slot %q is not a neighborhood slot", ErrInvalidMask, s)
		}
		bit := uint8(1 << idx)
		if mask&bit != 0 {
			return 0, fmt.Errorf("%w: duplicate offline slot %q", ErrInvalidMask, s)
		}
		mask |= bit
	}
	return mask, nil
}

// CrossValidateConnectivity evaluates connectivity for offlineMask using three
// independent traversals (BFS over adjacency lists, DFS over adjacency matrix,
// and Union-Find directly over the explicit edge list) and verifies identical agreement.
func (t *Topology) CrossValidateConnectivity(offlineMask uint8) (ConnectivityReport, error) {
	if t == nil {
		return ConnectivityReport{}, fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	online, err := MaskToOnline(offlineMask)
	if err != nil {
		return ConnectivityReport{}, err
	}
	return t.crossValidateOnline(offlineMask, online)
}

func (t *Topology) crossValidateOnline(offlineMask uint8, online [SlotCount]bool) (ConnectivityReport, error) {
	bfsRes := traverseBFS(t.adjList, online)
	dfsRes := traverseDFS(t.adjMat, online)
	ufRes := traverseUnionFind(t.edges, online)

	bfsDFS := traversalsEqual(bfsRes, dfsRes)
	bfsUF := traversalsEqual(bfsRes, ufRes)
	if !bfsDFS || !bfsUF {
		return ConnectivityReport{}, fmt.Errorf("%w: mask=%02x (bfs==dfs=%v, bfs==uf=%v)", ErrTraversalMismatch, offlineMask, bfsDFS, bfsUF)
	}

	offlineSlots := make([]spec.SlotID, 0, SlotCount)
	survivingSlots := make([]spec.SlotID, 0, SlotCount)
	offlineVerts := make([]int, 0, SlotCount)
	survivingVerts := make([]int, 0, SlotCount)
	for i := range SlotCount {
		if online[i] {
			survivingSlots = append(survivingSlots, t.slots[i])
			survivingVerts = append(survivingVerts, i)
		} else {
			offlineSlots = append(offlineSlots, t.slots[i])
			offlineVerts = append(offlineVerts, i)
		}
	}

	survivingEdges := make([]Edge, 0, len(t.edges))
	var degrees [SlotCount]int
	for i := range SlotCount {
		if !online[i] {
			degrees[i] = -1
		}
	}
	for _, e := range t.edges {
		if online[e.U] && online[e.V] {
			survivingEdges = append(survivingEdges, e)
			degrees[e.U]++
			degrees[e.V]++
		}
	}

	singletons := make([]spec.SlotID, 0, len(survivingVerts))
	minDeg, maxDeg := 0, 0
	for idx, v := range survivingVerts {
		d := degrees[v]
		if d == 0 {
			singletons = append(singletons, t.slots[v])
		}
		if idx == 0 {
			minDeg, maxDeg = d, d
		} else {
			if d < minDeg {
				minDeg = d
			}
			if d > maxDeg {
				maxDeg = d
			}
		}
	}

	compSlots := make([][]spec.SlotID, len(bfsRes.components))
	largestComp := 0
	for ci, comp := range bfsRes.components {
		if len(comp) > largestComp {
			largestComp = len(comp)
		}
		row := make([]spec.SlotID, len(comp))
		for vi, v := range comp {
			row[vi] = t.slots[v]
		}
		compSlots[ci] = row
	}

	kappa, cutWitness := exactMinVertexCut(t.adjMat, online, t.slots)
	lambda := exactMinEdgeCut(t.adjMat, online)

	return ConnectivityReport{
		OfflineMask:            offlineMask,
		LossCount:              bits.OnesCount8(offlineMask),
		SurvivingCount:         len(survivingVerts),
		EmptySurvivorSet:       len(survivingVerts) == 0,
		OfflineSlots:           offlineSlots,
		SurvivingSlots:         survivingSlots,
		OfflineVertices:        offlineVerts,
		SurvivingVertices:      survivingVerts,
		SurvivingEdgeCount:     len(survivingEdges),
		SurvivingEdges:         survivingEdges,
		Components:             compSlots,
		ComponentVertices:      bfsRes.components,
		ComponentCount:         len(bfsRes.components),
		LargestComponentSize:   largestComp,
		IsConnected:            bfsRes.isConnected,
		IsolatedSingletons:     singletons,
		IsolatedSingletonCount: len(singletons),
		SurvivingDegrees:       degrees,
		MinSurvivingDegree:     minDeg,
		MaxSurvivingDegree:     maxDeg,
		MinVertexCut:           kappa,
		MinVertexCutSet:        cutWitness,
		MinEdgeCut:             lambda,
		ComponentByVertex:      bfsRes.compByVert,
		Reachable:              bfsRes.reachable,
		BFSAgreed:              true,
		DFSAgreed:              bfsDFS,
		UnionFindAgreed:        bfsUF,
		TraversalAgreement:     bfsDFS && bfsUF,
	}, nil
}

// traverseBFS finds connected components via FIFO breadth-first search over adjList.
func traverseBFS(adjList [SlotCount][]int, online [SlotCount]bool) traversalResult {
	var seen [SlotCount]bool
	var components [][]int

	for start := range SlotCount {
		if !online[start] || seen[start] {
			continue
		}
		seen[start] = true
		queue := []int{start}
		comp := make([]int, 0, SlotCount)
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			comp = append(comp, cur)
			for _, nxt := range adjList[cur] {
				if online[nxt] && !seen[nxt] {
					seen[nxt] = true
					queue = append(queue, nxt)
				}
			}
		}
		slices.Sort(comp)
		components = append(components, comp)
	}
	return finalizeTraversal(components, online)
}

// traverseDFS finds connected components via depth-first search over the adjacency
// matrix in reverse neighbor order, then canonicalizes the resulting components.
func traverseDFS(adjMat [SlotCount][SlotCount]bool, online [SlotCount]bool) traversalResult {
	var seen [SlotCount]bool
	var components [][]int

	var visit func(u int, comp *[]int)
	visit = func(u int, comp *[]int) {
		seen[u] = true
		*comp = append(*comp, u)
		for v := SlotCount - 1; v >= 0; v-- {
			if adjMat[u][v] && online[v] && !seen[v] {
				visit(v, comp)
			}
		}
	}

	for start := range SlotCount {
		if !online[start] || seen[start] {
			continue
		}
		comp := make([]int, 0, SlotCount)
		visit(start, &comp)
		slices.Sort(comp)
		components = append(components, comp)
	}
	return finalizeTraversal(components, online)
}

// traverseUnionFind finds connected components using disjoint-set union with
// path compression directly over the explicit undirected edge slice.
func traverseUnionFind(edges []Edge, online [SlotCount]bool) traversalResult {
	var parent [SlotCount]int
	for i := range SlotCount {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if ra < rb {
			parent[rb] = ra
		} else {
			parent[ra] = rb
		}
	}

	for _, e := range edges {
		if online[e.U] && online[e.V] {
			union(e.U, e.V)
		}
	}

	groups := make(map[int][]int, SlotCount)
	var roots []int
	for v := range SlotCount {
		if !online[v] {
			continue
		}
		r := find(v)
		if _, exists := groups[r]; !exists {
			roots = append(roots, r)
		}
		groups[r] = append(groups[r], v)
	}
	slices.Sort(roots)
	components := make([][]int, 0, len(roots))
	for _, r := range roots {
		comp := groups[r]
		slices.Sort(comp)
		components = append(components, comp)
	}
	return finalizeTraversal(components, online)
}

func finalizeTraversal(components [][]int, online [SlotCount]bool) traversalResult {
	slices.SortFunc(components, func(a, b []int) int {
		return a[0] - b[0]
	})
	var compByVert [SlotCount]int
	for i := range compByVert {
		compByVert[i] = -1
	}
	var reachable [SlotCount][SlotCount]bool
	surviving := 0
	for i := range SlotCount {
		if online[i] {
			surviving++
		}
	}
	for ci, comp := range components {
		for _, u := range comp {
			compByVert[u] = ci
			for _, v := range comp {
				reachable[u][v] = true
			}
		}
	}
	return traversalResult{
		components:  components,
		compByVert:  compByVert,
		reachable:   reachable,
		isConnected: surviving > 0 && len(components) == 1,
	}
}

func traversalsEqual(a, b traversalResult) bool {
	if a.isConnected != b.isConnected || a.compByVert != b.compByVert || a.reachable != b.reachable {
		return false
	}
	if len(a.components) != len(b.components) {
		return false
	}
	for i := range a.components {
		if !slices.Equal(a.components[i], b.components[i]) {
			return false
		}
	}
	return true
}

// exactMinVertexCut computes exact vertex connectivity kappa(H) on the surviving
// induced subgraph H = G[online] and returns a minimal disconnecting cut witness
// (or n-1 neighbor cut witness when H is complete K_n with n >= 2).
func exactMinVertexCut(adjMat [SlotCount][SlotCount]bool, online [SlotCount]bool, slots [SlotCount]spec.SlotID) (int, []spec.SlotID) {
	var verts []int
	for v := range SlotCount {
		if online[v] {
			verts = append(verts, v)
		}
	}
	n := len(verts)
	if n <= 1 {
		return 0, []spec.SlotID{}
	}

	initRes := traverseDFS(adjMat, online)
	if !initRes.isConnected {
		return 0, []spec.SlotID{}
	}

	// Check completeness: K_n has no disconnecting subset, so kappa(K_n) = n - 1.
	isComplete := true
	for i := range n {
		for j := i + 1; j < n; j++ {
			if !adjMat[verts[i]][verts[j]] {
				isComplete = false
				break
			}
		}
		if !isComplete {
			break
		}
	}
	if isComplete {
		witness := make([]spec.SlotID, 0, n-1)
		for _, v := range verts[1:] {
			witness = append(witness, slots[v])
		}
		return n - 1, witness
	}

	// Search candidate cuts in strictly ascending cardinality 1..n-2.
	total := 1 << n
	for size := 1; size <= n-2; size++ {
		for mask := 1; mask < total; mask++ {
			if bits.OnesCount(uint(mask)) != size {
				continue
			}
			remOnline := online
			for bit, v := range verts {
				if mask&(1<<bit) != 0 {
					remOnline[v] = false
				}
			}
			remRes := traverseDFS(adjMat, remOnline)
			if len(remRes.components) >= 2 {
				witness := make([]spec.SlotID, 0, size)
				for bit, v := range verts {
					if mask&(1<<bit) != 0 {
						witness = append(witness, slots[v])
					}
				}
				return size, witness
			}
		}
	}

	return n - 1, []spec.SlotID{}
}

// exactMinEdgeCut computes exact edge connectivity lambda(H) for H = G[online]
// by taking the minimum cut over all non-trivial bipartitions of surviving vertices.
func exactMinEdgeCut(adjMat [SlotCount][SlotCount]bool, online [SlotCount]bool) int {
	var verts []int
	for v := range SlotCount {
		if online[v] {
			verts = append(verts, v)
		}
	}
	n := len(verts)
	if n <= 1 {
		return 0
	}
	initRes := traverseDFS(adjMat, online)
	if !initRes.isConnected {
		return 0
	}

	minCut := n * n
	total := 1 << n
	// Fix verts[0] on side A to avoid symmetric duplicate partitions.
	for mask := 1; mask < total-1; mask++ {
		if mask&1 == 0 {
			continue
		}
		cut := 0
		for i, u := range verts {
			if mask&(1<<i) == 0 {
				continue
			}
			for j, v := range verts {
				if mask&(1<<j) != 0 {
					continue
				}
				if adjMat[u][v] {
					cut++
				}
			}
		}
		if cut < minCut {
			minCut = cut
		}
	}
	return minCut
}
