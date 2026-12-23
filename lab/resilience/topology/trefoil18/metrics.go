package trefoil18

import (
	"fmt"
	"math"
	"slices"
)

// TraversalResult holds the component structure found by a single graph traversal
// over a subset of alive vertices.
type TraversalResult struct {
	Algorithm      string  `json:"algorithm"`
	SurvivingCount int     `json:"surviving_count"`
	Connected      bool    `json:"connected"`
	ComponentCount int     `json:"component_count"`
	ComponentSizes []int   `json:"component_sizes"`
	ComponentOf    [18]int `json:"-"`
}

// StructuralInvariants summarizes all graph properties recomputed directly from
// a Graph's edge list.
type StructuralInvariants struct {
	GraphName              string      `json:"graph_name"`
	GraphKind              string      `json:"graph_kind"`
	GraphDigest            string      `json:"graph_digest"`
	VertexCount            int         `json:"vertex_count"`
	EdgeCount              int         `json:"edge_count"`
	SelfLoopCount          int         `json:"self_loop_count"`
	MultiEdgeCount         int         `json:"multi_edge_count"`
	Degrees                []int       `json:"degrees"`
	MinDegree              int         `json:"min_degree"`
	MaxDegree              int         `json:"max_degree"`
	MeanDegree             float64     `json:"mean_degree"`
	IsRegular              bool        `json:"is_regular"`
	RegularDegree          int         `json:"regular_degree"`
	TriangleCount          int         `json:"triangle_count"`
	Connected              bool        `json:"connected"`
	ComponentCount         int         `json:"component_count"`
	ComponentSizes         []int       `json:"component_sizes"`
	Diameter               int         `json:"diameter"`
	Radius                 int         `json:"radius"`
	Eccentricities         []int       `json:"eccentricities"`
	ReachablePairs         int         `json:"reachable_pairs"`
	TotalPairs             int         `json:"total_pairs"`
	AvgShortestPath        float64     `json:"avg_shortest_path"`
	DistanceHistogram      map[int]int `json:"distance_histogram"`
	BetweennessLoad        []float64   `json:"betweenness_load"`
	BetweennessNorm        []float64   `json:"betweenness_norm"`
	MaxBetweennessVertex   int         `json:"max_betweenness_vertex"`
	MaxBetweennessLoad     float64     `json:"max_betweenness_load"`
	BridgeCount            int         `json:"bridge_count"`
	ArticulationPointCount int         `json:"articulation_point_count"`
	ExactKappa             int         `json:"exact_kappa"`
	MinimalCutVertices     []int       `json:"minimal_cut_vertices"`
}

// ComputeInvariants independently recomputes all structural invariants, exact
// triangle count, shortest-path metrics, Brandes betweenness load, bridges,
// articulation points, and exact vertex connectivity kappa(G) from g's edge list.
func ComputeInvariants(g *Graph) (StructuralInvariants, error) {
	if err := ValidateGraph(g); err != nil {
		return StructuralInvariants{}, err
	}

	var alive [TrefoilVertexCount]bool
	for i := range TrefoilVertexCount {
		alive[i] = true
	}

	// Build local adjacency matrix directly from g.Edges to avoid trusting cached fields.
	var mat [TrefoilVertexCount][TrefoilVertexCount]bool
	var degrees [TrefoilVertexCount]int
	var adj [TrefoilVertexCount][]int
	selfLoops, multiEdges := 0, 0
	for _, e := range g.Edges {
		if e.U == e.V {
			selfLoops++
			continue
		}
		if mat[e.U][e.V] {
			multiEdges++
			continue
		}
		mat[e.U][e.V] = true
		mat[e.V][e.U] = true
		degrees[e.U]++
		degrees[e.V]++
		adj[e.U] = append(adj[e.U], e.V)
		adj[e.V] = append(adj[e.V], e.U)
	}
	for i := range TrefoilVertexCount {
		slices.Sort(adj[i])
	}

	trav, err := CrossValidateTraversals(&adj, g.Edges, alive)
	if err != nil {
		return StructuralInvariants{}, err
	}

	minDeg, maxDeg := degrees[0], degrees[0]
	sumDeg := 0
	for _, d := range degrees {
		if d < minDeg {
			minDeg = d
		}
		if d > maxDeg {
			maxDeg = d
		}
		sumDeg += d
	}
	isRegular := minDeg == maxDeg
	regDeg := 0
	if isRegular {
		regDeg = minDeg
	}

	triangles := 0
	for u := 0; u < TrefoilVertexCount; u++ {
		for v := u + 1; v < TrefoilVertexCount; v++ {
			if !mat[u][v] {
				continue
			}
			for w := v + 1; w < TrefoilVertexCount; w++ {
				if mat[u][w] && mat[v][w] {
					triangles++
				}
			}
		}
	}

	sp := computeShortestPathStats(&adj, alive)
	bet := computeBrandesBetweenness(&adj, alive)
	bridges, artPoints := computeBridgesAndArticulation(&adj, alive)

	kappa, minCut := ComputeExactVertexConnectivity(g)

	maxBetV := 0
	maxBetLoad := bet[0]
	var betNorm [TrefoilVertexCount]float64
	normDenom := float64((TrefoilVertexCount - 1) * (TrefoilVertexCount - 2) / 2)
	for i := range TrefoilVertexCount {
		betNorm[i] = bet[i] / normDenom
		if bet[i] > maxBetLoad {
			maxBetLoad = bet[i]
			maxBetV = i
		}
	}

	degSlice := make([]int, TrefoilVertexCount)
	copy(degSlice, degrees[:])
	eccSlice := make([]int, TrefoilVertexCount)
	copy(eccSlice, sp.eccentricities[:])
	betSlice := make([]float64, TrefoilVertexCount)
	copy(betSlice, bet[:])
	betNormSlice := make([]float64, TrefoilVertexCount)
	copy(betNormSlice, betNorm[:])

	return StructuralInvariants{
		GraphName:              g.Name,
		GraphKind:              g.Kind,
		GraphDigest:            g.Digest,
		VertexCount:            TrefoilVertexCount,
		EdgeCount:              len(g.Edges),
		SelfLoopCount:          selfLoops,
		MultiEdgeCount:         multiEdges,
		Degrees:                degSlice,
		MinDegree:              minDeg,
		MaxDegree:              maxDeg,
		MeanDegree:             float64(sumDeg) / float64(TrefoilVertexCount),
		IsRegular:              isRegular,
		RegularDegree:          regDeg,
		TriangleCount:          triangles,
		Connected:              trav.Connected,
		ComponentCount:         trav.ComponentCount,
		ComponentSizes:         slices.Clone(trav.ComponentSizes),
		Diameter:               sp.diameter,
		Radius:                 sp.radius,
		Eccentricities:         eccSlice,
		ReachablePairs:         sp.reachablePairs,
		TotalPairs:             TrefoilVertexCount * (TrefoilVertexCount - 1) / 2,
		AvgShortestPath:        sp.avgPathLen,
		DistanceHistogram:      sp.distHist,
		BetweennessLoad:        betSlice,
		BetweennessNorm:        betNormSlice,
		MaxBetweennessVertex:   maxBetV,
		MaxBetweennessLoad:     maxBetLoad,
		BridgeCount:            bridges,
		ArticulationPointCount: artPoints,
		ExactKappa:             kappa,
		MinimalCutVertices:     minCut,
	}, nil
}

// CrossValidateTraversals independently runs BFS, DFS, and Union-Find on the
// surviving subgraph induced by alive and returns an error if they disagree on
// connectivity, component count, component sizes, or vertex equivalence classes.
func CrossValidateTraversals(adj *[TrefoilVertexCount][]int, edges []Edge, alive [TrefoilVertexCount]bool) (TraversalResult, error) {
	bfs := traverseBFS(adj, alive)
	dfs := traverseDFS(adj, alive)
	uf := traverseUnionFind(edges, alive)

	if err := compareTraversals(bfs, dfs, alive); err != nil {
		return TraversalResult{}, err
	}
	if err := compareTraversals(bfs, uf, alive); err != nil {
		return TraversalResult{}, err
	}
	return bfs, nil
}

func compareTraversals(a, b TraversalResult, alive [TrefoilVertexCount]bool) error {
	if a.SurvivingCount != b.SurvivingCount ||
		a.Connected != b.Connected ||
		a.ComponentCount != b.ComponentCount ||
		!slices.Equal(a.ComponentSizes, b.ComponentSizes) {
		return fmt.Errorf("%w: %s (conn=%v comps=%v) != %s (conn=%v comps=%v)",
			ErrTraversalMismatch, a.Algorithm, a.Connected, a.ComponentSizes, b.Algorithm, b.Connected, b.ComponentSizes)
	}
	for i := range TrefoilVertexCount {
		if !alive[i] {
			continue
		}
		for j := i + 1; j < TrefoilVertexCount; j++ {
			if !alive[j] {
				continue
			}
			sameA := a.ComponentOf[i] == a.ComponentOf[j]
			sameB := b.ComponentOf[i] == b.ComponentOf[j]
			if sameA != sameB {
				return fmt.Errorf("%w: %s and %s disagree on pair (%d, %d)",
					ErrTraversalMismatch, a.Algorithm, b.Algorithm, i, j)
			}
		}
	}
	return nil
}

func traverseBFS(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) TraversalResult {
	var compOf [TrefoilVertexCount]int
	for i := range compOf {
		compOf[i] = -1
	}
	surviving := 0
	for i := range TrefoilVertexCount {
		if alive[i] {
			surviving++
		}
	}

	var sizes []int
	var queue [TrefoilVertexCount]int
	compID := 0
	for start := range TrefoilVertexCount {
		if !alive[start] || compOf[start] != -1 {
			continue
		}
		head, tail := 0, 0
		queue[tail] = start
		tail++
		compOf[start] = compID
		count := 0
		for head < tail {
			u := queue[head]
			head++
			count++
			for _, w := range adj[u] {
				if alive[w] && compOf[w] == -1 {
					compOf[w] = compID
					queue[tail] = w
					tail++
				}
			}
		}
		sizes = append(sizes, count)
		compID++
	}
	slices.Sort(sizes)
	return TraversalResult{
		Algorithm:      "bfs",
		SurvivingCount: surviving,
		Connected:      surviving > 0 && len(sizes) == 1,
		ComponentCount: len(sizes),
		ComponentSizes: sizes,
		ComponentOf:    compOf,
	}
}

func traverseDFS(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) TraversalResult {
	var compOf [TrefoilVertexCount]int
	for i := range compOf {
		compOf[i] = -1
	}
	surviving := 0
	for i := range TrefoilVertexCount {
		if alive[i] {
			surviving++
		}
	}

	var sizes []int
	var stack [TrefoilVertexCount]int
	compID := 0
	for start := range TrefoilVertexCount {
		if !alive[start] || compOf[start] != -1 {
			continue
		}
		sp := 0
		stack[sp] = start
		sp++
		compOf[start] = compID
		count := 0
		for sp > 0 {
			sp--
			u := stack[sp]
			count++
			for _, w := range adj[u] {
				if alive[w] && compOf[w] == -1 {
					compOf[w] = compID
					stack[sp] = w
					sp++
				}
			}
		}
		sizes = append(sizes, count)
		compID++
	}
	slices.Sort(sizes)
	return TraversalResult{
		Algorithm:      "dfs",
		SurvivingCount: surviving,
		Connected:      surviving > 0 && len(sizes) == 1,
		ComponentCount: len(sizes),
		ComponentSizes: sizes,
		ComponentOf:    compOf,
	}
}

func traverseUnionFind(edges []Edge, alive [TrefoilVertexCount]bool) TraversalResult {
	var parent [TrefoilVertexCount]int
	var rank [TrefoilVertexCount]int
	surviving := 0
	for i := range TrefoilVertexCount {
		parent[i] = i
		if alive[i] {
			surviving++
		}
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
		if rank[ra] < rank[rb] {
			ra, rb = rb, ra
		}
		parent[rb] = ra
		if rank[ra] == rank[rb] {
			rank[ra]++
		}
	}

	for _, e := range edges {
		if alive[e.U] && alive[e.V] {
			union(e.U, e.V)
		}
	}

	var compOf [TrefoilVertexCount]int
	for i := range compOf {
		compOf[i] = -1
	}
	rootToID := make(map[int]int)
	var sizes []int
	for i := range TrefoilVertexCount {
		if !alive[i] {
			continue
		}
		r := find(i)
		id, ok := rootToID[r]
		if !ok {
			id = len(sizes)
			rootToID[r] = id
			sizes = append(sizes, 0)
		}
		compOf[i] = id
		sizes[id]++
	}
	slices.Sort(sizes)
	return TraversalResult{
		Algorithm:      "union_find",
		SurvivingCount: surviving,
		Connected:      surviving > 0 && len(sizes) == 1,
		ComponentCount: len(sizes),
		ComponentSizes: sizes,
		ComponentOf:    compOf,
	}
}

type shortestPathSummary struct {
	diameter       int
	radius         int
	eccentricities [TrefoilVertexCount]int
	reachablePairs int
	avgPathLen     float64
	distHist       map[int]int
}

func computeShortestPathStats(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) shortestPathSummary {
	distHist := make(map[int]int)
	var ecc [TrefoilVertexCount]int
	for i := range ecc {
		ecc[i] = -1
	}
	totalDist := 0
	reachablePairs := 0
	surviving := 0
	allConnected := true

	var dist [TrefoilVertexCount]int
	var queue [TrefoilVertexCount]int
	for s := range TrefoilVertexCount {
		if !alive[s] {
			continue
		}
		surviving++
		for i := range dist {
			dist[i] = -1
		}
		head, tail := 0, 0
		dist[s] = 0
		queue[tail] = s
		tail++
		maxD := 0
		reached := 0
		for head < tail {
			u := queue[head]
			head++
			reached++
			if dist[u] > maxD {
				maxD = dist[u]
			}
			for _, w := range adj[u] {
				if alive[w] && dist[w] == -1 {
					dist[w] = dist[u] + 1
					queue[tail] = w
					tail++
				}
			}
		}
		ecc[s] = maxD
		for t := s + 1; t < TrefoilVertexCount; t++ {
			if !alive[t] {
				continue
			}
			if dist[t] > 0 {
				reachablePairs++
				totalDist += dist[t]
				distHist[dist[t]]++
			} else {
				allConnected = false
			}
		}
	}

	diameter := -1
	radius := -1
	if surviving > 0 && allConnected {
		diameter = 0
		radius = math.MaxInt
		for i := range TrefoilVertexCount {
			if !alive[i] {
				continue
			}
			if ecc[i] > diameter {
				diameter = ecc[i]
			}
			if ecc[i] < radius {
				radius = ecc[i]
			}
		}
	}

	avg := 0.0
	if reachablePairs > 0 {
		avg = float64(totalDist) / float64(reachablePairs)
	}

	return shortestPathSummary{
		diameter:       diameter,
		radius:         radius,
		eccentricities: ecc,
		reachablePairs: reachablePairs,
		avgPathLen:     avg,
		distHist:       distHist,
	}
}

// computeBrandesBetweenness computes exact unweighted unordered-pair shortest-path
// betweenness load on the surviving induced subgraph.
func computeBrandesBetweenness(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) [TrefoilVertexCount]float64 {
	var cb [TrefoilVertexCount]float64
	var stack [TrefoilVertexCount]int
	var queue [TrefoilVertexCount]int
	var preds [TrefoilVertexCount][TrefoilVertexCount]int
	var predLen [TrefoilVertexCount]int
	var sigma [TrefoilVertexCount]float64
	var dist [TrefoilVertexCount]int
	var delta [TrefoilVertexCount]float64

	for s := range TrefoilVertexCount {
		if !alive[s] {
			continue
		}
		stackLen := 0
		for i := range TrefoilVertexCount {
			predLen[i] = 0
			sigma[i] = 0
			dist[i] = -1
			delta[i] = 0
		}
		sigma[s] = 1
		dist[s] = 0
		head, tail := 0, 0
		queue[tail] = s
		tail++

		for head < tail {
			v := queue[head]
			head++
			stack[stackLen] = v
			stackLen++
			for _, w := range adj[v] {
				if !alive[w] {
					continue
				}
				if dist[w] < 0 {
					dist[w] = dist[v] + 1
					queue[tail] = w
					tail++
				}
				if dist[w] == dist[v]+1 {
					sigma[w] += sigma[v]
					preds[w][predLen[w]] = v
					predLen[w]++
				}
			}
		}

		for stackLen > 0 {
			stackLen--
			w := stack[stackLen]
			for i := 0; i < predLen[w]; i++ {
				v := preds[w][i]
				delta[v] += (sigma[v] / sigma[w]) * (1.0 + delta[w])
			}
			if w != s {
				cb[w] += delta[w]
			}
		}
	}

	// Unordered pair load: divide ordered Brandes accumulation by 2.
	for i := range TrefoilVertexCount {
		cb[i] *= 0.5
	}
	return cb
}

func computeBridgesAndArticulation(adj *[TrefoilVertexCount][]int, alive [TrefoilVertexCount]bool) (bridges int, articulations int) {
	var disc [TrefoilVertexCount]int
	var low [TrefoilVertexCount]int
	var isArt [TrefoilVertexCount]bool
	timer := 0

	var dfs func(u, parent int)
	dfs = func(u, parent int) {
		timer++
		disc[u] = timer
		low[u] = timer
		children := 0
		for _, v := range adj[u] {
			if !alive[v] || v == parent {
				continue
			}
			if disc[v] == 0 {
				children++
				dfs(v, u)
				if low[v] < low[u] {
					low[u] = low[v]
				}
				if low[v] > disc[u] {
					bridges++
				}
				if parent != -1 && low[v] >= disc[u] {
					isArt[u] = true
				}
			} else if disc[v] < low[u] {
				low[u] = disc[v]
			}
		}
		if parent == -1 && children > 1 {
			isArt[u] = true
		}
	}

	for u := range TrefoilVertexCount {
		if alive[u] && disc[u] == 0 {
			dfs(u, -1)
		}
	}
	for u := range TrefoilVertexCount {
		if isArt[u] {
			articulations++
		}
	}
	return bridges, articulations
}

// ComputeExactVertexConnectivity computes exact vertex connectivity kappa(G)
// and an explicit minimal vertex-cut witness using Menger's theorem via
// vertex-splitting Edmonds-Karp max-flow across all non-adjacent pairs.
func ComputeExactVertexConnectivity(g *Graph) (int, []int) {
	n := len(g.Vertices)
	var alive [TrefoilVertexCount]bool
	for i := range n {
		alive[i] = true
	}
	bfs := traverseBFS(&g.adj, alive)
	if !bfs.Connected {
		return 0, []int{}
	}

	var isAdj [TrefoilVertexCount][TrefoilVertexCount]bool
	for _, e := range g.Edges {
		isAdj[e.U][e.V] = true
		isAdj[e.V][e.U] = true
	}

	bestKappa := n - 1
	var bestCut []int

	const totalNodes = 2 * TrefoilVertexCount
	const infCap = 1 << 20

	for s := 0; s < n; s++ {
		for t := s + 1; t < n; t++ {
			if isAdj[s][t] {
				continue
			}

			var capMat [totalNodes][totalNodes]int
			for v := 0; v < n; v++ {
				c := 1
				if v == s || v == t {
					c = infCap
				}
				capMat[2*v][2*v+1] = c
			}
			for _, e := range g.Edges {
				capMat[2*e.U+1][2*e.V] = infCap
				capMat[2*e.V+1][2*e.U] = infCap
			}

			source := 2*s + 1
			sink := 2 * t
			flow := 0
			for {
				var parent [totalNodes]int
				for i := range parent {
					parent[i] = -1
				}
				parent[source] = source
				var q [totalNodes]int
				head, tail := 0, 0
				q[tail] = source
				tail++
				found := false
				for head < tail && !found {
					u := q[head]
					head++
					for v := range totalNodes {
						if parent[v] == -1 && capMat[u][v] > 0 {
							parent[v] = u
							if v == sink {
								found = true
								break
							}
							q[tail] = v
							tail++
						}
					}
				}
				if !found {
					break
				}
				aug := infCap
				for v := sink; v != source; v = parent[v] {
					u := parent[v]
					if capMat[u][v] < aug {
						aug = capMat[u][v]
					}
				}
				for v := sink; v != source; v = parent[v] {
					u := parent[v]
					capMat[u][v] -= aug
					capMat[v][u] += aug
				}
				flow += aug
				if flow >= bestKappa {
					break
				}
			}

			if flow < bestKappa {
				// Find min s-t vertex cut from final residual reachability.
				var reachable [totalNodes]bool
				var q [totalNodes]int
				head, tail := 0, 0
				reachable[source] = true
				q[tail] = source
				tail++
				for head < tail {
					u := q[head]
					head++
					for v := range totalNodes {
						if !reachable[v] && capMat[u][v] > 0 {
							reachable[v] = true
							q[tail] = v
							tail++
						}
					}
				}
				var cut []int
				for v := 0; v < n; v++ {
					if v == s || v == t {
						continue
					}
					if reachable[2*v] && !reachable[2*v+1] {
						cut = append(cut, v)
					}
				}
				slices.Sort(cut)
				bestKappa = flow
				bestCut = cut
			}
		}
	}
	return bestKappa, bestCut
}
