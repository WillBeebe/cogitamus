package trefoil18

import (
	"fmt"
	"math"
)

// CapacityMode controls how link bandwidth and node queue limits are provisioned.
type CapacityMode string

const (
	// CapacityNative gives each edge DefaultLinkBandwidth and each vertex its configured QueueCapacity.
	CapacityNative CapacityMode = "native"

	// CapacityEqualTotal normalizes aggregate link bandwidth to TotalNominalLinkCapacity (450)
	// and aggregate node queue capacity to TotalNominalNodeCapacity (450) across topologies.
	CapacityEqualTotal CapacityMode = "equal_total_capacity"

	// CapacityChargedHub sizes the hub vertex queue capacity explicitly so the Central Hub
	// can clear healthy traffic, recording the charged capacity overhead.
	CapacityChargedHub CapacityMode = "charged_hub_capacity"
)

const (
	slotTaskDemand         = 2.0
	neighborhoodTaskDemand = 4.0
	federationTaskDemand   = 6.0
	totalBaselineTasks     = TrefoilVertexCount + NeighborhoodCount + NeighborhoodCount // 18 + 3 + 3 = 24
)

// WorkloadState specifies which vertices are alive, which observers have usable
// evidence, and whether the two coordinators and local read pins are available.
type WorkloadState struct {
	Alive          [TrefoilVertexCount]bool
	UsableSource   [TrefoilVertexCount]bool
	NectereAlive   bool
	MemoriaAlive   bool
	LocalPinsValid bool
	BlockedEdges   map[Edge]bool
}

// HealthyWorkloadState returns the nominal healthy state for g.
func HealthyWorkloadState(g *Graph) WorkloadState {
	var st WorkloadState
	st.NectereAlive = true
	st.MemoriaAlive = true
	st.LocalPinsValid = true
	for i, v := range g.Vertices {
		st.Alive[i] = true
		st.UsableSource[i] = v.IsObserver
	}
	return st
}

// ServiceDeliveryResult captures reachable sources/neighborhoods, task delivery,
// stranding, and capacity saturation under a given fault state and capacity mode.
type ServiceDeliveryResult struct {
	CapacityMode             CapacityMode `json:"capacity_mode"`
	SurvivingCount           int          `json:"surviving_count"`
	ReachableDistinctSources int          `json:"reachable_distinct_sources"`
	MeanSourcesPerSurvivor   float64      `json:"mean_sources_per_survivor"`
	ReachableNeighborhoods   int          `json:"reachable_neighborhoods"`
	TotalBaselineTasks       int          `json:"total_baseline_tasks"`
	EligibleSurvivingTasks   int          `json:"eligible_surviving_tasks"`
	ServiceableTasks         int          `json:"serviceable_tasks"`
	LocalTasksEligible       int          `json:"local_tasks_eligible"`
	LocalTasksSucceeded      int          `json:"local_tasks_succeeded"`
	LocalServiceFraction     float64      `json:"local_service_fraction"`
	FederationTasksEligible  int          `json:"federation_tasks_eligible"`
	FederationTasksSucceeded int          `json:"federation_tasks_succeeded"`
	StrandedSurvivingTasks   int          `json:"stranded_surviving_tasks"`
	StrandedServiceFraction  float64      `json:"stranded_service_fraction"`
	LostWorkloadFraction     float64      `json:"lost_workload_fraction"`
	CongestionBlockedTasks   int          `json:"congestion_blocked_tasks"`
	MaxLinkUtilization       float64      `json:"max_link_utilization"`
	MaxNodeQueueUtilization  float64      `json:"max_node_queue_utilization"`
	PeakLoadVertex           int          `json:"peak_load_vertex"`
	ChargedHubQueueCapacity  float64      `json:"charged_hub_queue_capacity,omitempty"`
	ChargedTotalNodeCapacity float64      `json:"charged_total_node_capacity"`
	ChargedTotalLinkCapacity float64      `json:"charged_total_link_capacity"`
	SharedMutationsSuspended bool         `json:"shared_mutations_suspended"`
	LocalReadsPreserved      bool         `json:"local_reads_preserved"`
}

// SimulateServiceDelivery evaluates evidence reachability and capacity-limited
// shortest-path task delivery on g under state and capMode.
func SimulateServiceDelivery(g *Graph, state WorkloadState, capMode CapacityMode) (ServiceDeliveryResult, error) {
	if g == nil {
		return ServiceDeliveryResult{}, fmt.Errorf("%w: nil graph", ErrInvalidGraph)
	}
	switch capMode {
	case CapacityNative, CapacityEqualTotal, CapacityChargedHub:
	default:
		return ServiceDeliveryResult{}, fmt.Errorf("%w: unsupported capacity mode %q", ErrInvalidConfig, capMode)
	}

	// Build effective surviving adjacency and edge index map.
	var adj [TrefoilVertexCount][]int
	var edgeIdx [TrefoilVertexCount][TrefoilVertexCount]int
	for i := range TrefoilVertexCount {
		for j := range TrefoilVertexCount {
			edgeIdx[i][j] = -1
		}
	}
	edgeCaps := make([]float64, len(g.Edges))
	edgeLoads := make([]float64, len(g.Edges))
	var totalLinkCap float64
	for i, e := range g.Edges {
		c := g.EdgeCapacities[i]
		if capMode == CapacityEqualTotal && len(g.Edges) > 0 {
			c = TotalNominalLinkCapacity / float64(len(g.Edges))
		}
		edgeCaps[i] = c
		totalLinkCap += c
		if !state.Alive[e.U] || !state.Alive[e.V] || state.BlockedEdges[e] {
			continue
		}
		edgeIdx[e.U][e.V] = i
		edgeIdx[e.V][e.U] = i
		adj[e.U] = append(adj[e.U], e.V)
		adj[e.V] = append(adj[e.V], e.U)
	}

	var nodeCaps [TrefoilVertexCount]float64
	var nodeLoads [TrefoilVertexCount]float64
	var totalNodeCap float64
	var chargedHubCap float64
	for i, v := range g.Vertices {
		c := v.QueueCapacity
		switch capMode {
		case CapacityEqualTotal:
			c = TotalNominalNodeCapacity / float64(TrefoilVertexCount)
		case CapacityChargedHub:
			if g.HubVertex == i {
				// Charge the hub sufficient capacity to clear nominal star transit load.
				c = DefaultNodeQueueCapacity * 4.0
				chargedHubCap = c
			} else {
				c = DefaultNodeQueueCapacity
			}
		}
		nodeCaps[i] = c
		totalNodeCap += c
	}

	// Compute components and all-pairs shortest-path parent trees over surviving graph.
	bfs := traverseBFS(&adj, state.Alive)
	var dist [TrefoilVertexCount][TrefoilVertexCount]int
	var nextHop [TrefoilVertexCount][TrefoilVertexCount]int
	for s := range TrefoilVertexCount {
		for t := range TrefoilVertexCount {
			dist[s][t] = -1
			nextHop[s][t] = -1
		}
		if !state.Alive[s] {
			continue
		}
		var q [TrefoilVertexCount]int
		head, tail := 0, 0
		dist[s][s] = 0
		nextHop[s][s] = s
		q[tail] = s
		tail++
		for head < tail {
			u := q[head]
			head++
			for _, w := range adj[u] {
				if dist[s][w] == -1 {
					dist[s][w] = dist[s][u] + 1
					if u == s {
						nextHop[s][w] = w
					} else {
						nextHop[s][w] = nextHop[s][u]
					}
					q[tail] = w
					tail++
				}
			}
		}
	}

	// Precompute per-component usable source sets and control sets.
	var compSources [TrefoilVertexCount][]int
	var compControls [TrefoilVertexCount][]int
	var compNeighborhoodMask [TrefoilVertexCount]uint8
	var compSourceMask [TrefoilVertexCount]uint32
	for v := range TrefoilVertexCount {
		if !state.Alive[v] {
			continue
		}
		cid := bfs.ComponentOf[v]
		if cid < 0 {
			continue
		}
		if state.UsableSource[v] && g.Vertices[v].IsObserver {
			compSources[cid] = append(compSources[cid], v)
			compSourceMask[cid] |= 1 << v
		}
		if g.Vertices[v].IsControl {
			compControls[cid] = append(compControls[cid], v)
		}
		switch g.Vertices[v].Neighborhood {
		case NeighborhoodX:
			compNeighborhoodMask[cid] |= 1 << 0
		case NeighborhoodY:
			compNeighborhoodMask[cid] |= 1 << 1
		case NeighborhoodZ:
			compNeighborhoodMask[cid] |= 1 << 2
		}
	}

	maxReachableSources := 0
	maxReachableNeighborhoods := 0
	sumSourcesPerSurvivor := 0
	for v := range TrefoilVertexCount {
		if !state.Alive[v] {
			continue
		}
		cid := bfs.ComponentOf[v]
		sc := len(compSources[cid])
		sumSourcesPerSurvivor += sc
		if sc > maxReachableSources {
			maxReachableSources = sc
		}
		nc := popcount8(compNeighborhoodMask[cid])
		if nc > maxReachableNeighborhoods {
			maxReachableNeighborhoods = nc
		}
	}

	meanSources := 0.0
	if bfs.SurvivingCount > 0 {
		meanSources = float64(sumSourcesPerSurvivor) / float64(bfs.SurvivingCount)
	}

	routePair := func(src, dst int, demand float64) (ok bool, congested bool) {
		if src == dst {
			if nodeLoads[src]+demand > nodeCaps[src]+1e-9 {
				return false, true
			}
			nodeLoads[src] += demand
			return true, false
		}
		if dist[src][dst] < 0 {
			return false, false
		}
		// Dry run capacity check across path nodes and edges.
		cur := src
		steps := 0
		for cur != dst && steps <= TrefoilVertexCount {
			nxt := nextHop[cur][dst]
			if nxt < 0 {
				return false, false
			}
			eIdx := edgeIdx[cur][nxt]
			if eIdx < 0 {
				return false, false
			}
			if edgeLoads[eIdx]+demand > edgeCaps[eIdx]+1e-9 {
				return false, true
			}
			if nodeLoads[cur]+demand > nodeCaps[cur]+1e-9 {
				return false, true
			}
			cur = nxt
			steps++
		}
		if cur != dst || nodeLoads[dst]+demand > nodeCaps[dst]+1e-9 {
			return false, true
		}
		// Commit path loads.
		cur = src
		for cur != dst {
			nxt := nextHop[cur][dst]
			eIdx := edgeIdx[cur][nxt]
			edgeLoads[eIdx] += demand
			nodeLoads[cur] += demand
			cur = nxt
		}
		nodeLoads[dst] += demand
		return true, false
	}

	nearestInSlice := func(anchor int, candidates []int) int {
		best := -1
		bestD := math.MaxInt
		for _, c := range candidates {
			d := dist[anchor][c]
			if d >= 0 && d < bestD {
				bestD = d
				best = c
			}
		}
		return best
	}

	eligibleSurviving := 0
	serviceable := 0
	localEligible := 0
	localSucceeded := 0
	fedEligible := 0
	fedSucceeded := 0
	congestionBlocked := 0

	// Tier 1: 18 Slot-Anchored Local Tasks (valid under local read pins even if coordinators are down).
	for v := range TrefoilVertexCount {
		if !state.Alive[v] {
			continue
		}
		eligibleSurviving++
		localEligible++
		if !state.LocalPinsValid || len(adj[v]) == 0 {
			continue
		}
		cid := bfs.ComponentOf[v]
		srcs := compSources[cid]
		ctrls := compControls[cid]
		if len(srcs) == 0 || len(ctrls) == 0 {
			continue
		}
		peer := -1
		if g.Vertices[v].IsObserver {
			peer = nearestInSlice(v, ctrls)
		} else {
			peer = nearestInSlice(v, srcs)
		}
		if peer < 0 {
			continue
		}
		ok, cong := routePair(peer, v, slotTaskDemand)
		if cong {
			congestionBlocked++
		}
		if ok {
			serviceable++
			localSucceeded++
		}
	}

	// Tier 2: 3 Neighborhood Dual-Source Tasks (one per copy X, Y, Z).
	for nIdx, nb := range canonicalNeighborhoods {
		base := nIdx * NeighborhoodSize
		var aliveInNb []int
		var nbSources []int
		var nbCtrls []int
		for i := range NeighborhoodSize {
			v := base + i
			if !state.Alive[v] {
				continue
			}
			aliveInNb = append(aliveInNb, v)
			if state.UsableSource[v] && g.Vertices[v].IsObserver {
				nbSources = append(nbSources, v)
			}
			if g.Vertices[v].IsControl {
				nbCtrls = append(nbCtrls, v)
			}
		}
		if len(aliveInNb) == 0 {
			continue
		}
		eligibleSurviving++
		localEligible++
		if !state.LocalPinsValid {
			continue
		}
		// Require at least 2 distinct reachable sources and 2 alive controls in the
		// same surviving component as an anchor in this neighborhood.
		anchor := aliveInNb[0]
		cid := bfs.ComponentOf[anchor]
		// Prefer local neighborhood sources/controls if connected, else any in component.
		var reachSources, reachCtrls []int
		for _, s := range nbSources {
			if bfs.ComponentOf[s] == cid {
				reachSources = append(reachSources, s)
			}
		}
		if len(reachSources) < 2 {
			reachSources = compSources[cid]
		}
		for _, c := range nbCtrls {
			if bfs.ComponentOf[c] == cid {
				reachCtrls = append(reachCtrls, c)
			}
		}
		if len(reachCtrls) < 2 {
			reachCtrls = compControls[cid]
		}
		if len(reachSources) < 2 || len(reachCtrls) < 2 {
			continue
		}
		src := nearestInSlice(anchor, reachSources)
		dst := nearestInSlice(anchor, reachCtrls)
		if src < 0 || dst < 0 {
			continue
		}
		_ = nb
		ok, cong := routePair(src, dst, neighborhoodTaskDemand)
		if cong {
			congestionBlocked++
		}
		if ok {
			serviceable++
			localSucceeded++
		}
	}

	// Tier 3: 3 Cross-Neighborhood Federation Tasks (X<->Y, Y<->Z, Z<->X).
	fedPairs := [3][2]int{{0, 1}, {1, 2}, {2, 0}}
	mutationsSuspended := !(state.NectereAlive && state.MemoriaAlive)
	for _, pair := range fedPairs {
		baseA := pair[0] * NeighborhoodSize
		baseB := pair[1] * NeighborhoodSize
		var repA, repB []int
		for i := range NeighborhoodSize {
			if state.Alive[baseA+i] {
				repA = append(repA, baseA+i)
			}
			if state.Alive[baseB+i] {
				repB = append(repB, baseB+i)
			}
		}
		if len(repA) == 0 || len(repB) == 0 {
			continue
		}
		eligibleSurviving++
		fedEligible++
		if mutationsSuspended {
			continue
		}
		// Find a connected pair (a in A, b in B) in a component with >= 3 distinct usable sources.
		bestA, bestB, bestD := -1, -1, math.MaxInt
		for _, a := range repA {
			cid := bfs.ComponentOf[a]
			if len(compSources[cid]) < 3 || len(compControls[cid]) < 2 {
				continue
			}
			for _, b := range repB {
				if bfs.ComponentOf[b] != cid {
					continue
				}
				if d := dist[a][b]; d >= 0 && d < bestD {
					bestD = d
					bestA = a
					bestB = b
				}
			}
		}
		if bestA < 0 || bestB < 0 {
			continue
		}
		ok, cong := routePair(bestA, bestB, federationTaskDemand)
		if cong {
			congestionBlocked++
		}
		if ok {
			serviceable++
			fedSucceeded++
		}
	}

	strandedCount := eligibleSurviving - serviceable
	strandedFrac := 0.0
	if eligibleSurviving > 0 {
		strandedFrac = float64(strandedCount) / float64(eligibleSurviving)
	} else if bfs.SurvivingCount == 0 {
		strandedFrac = 1.0
	}
	lostWorkloadFrac := float64(totalBaselineTasks-serviceable) / float64(totalBaselineTasks)

	localFrac := 0.0
	if localEligible > 0 {
		localFrac = float64(localSucceeded) / float64(localEligible)
	}

	maxLinkUtil := 0.0
	for i, l := range edgeLoads {
		if edgeCaps[i] > 0 {
			if u := l / edgeCaps[i]; u > maxLinkUtil {
				maxLinkUtil = u
			}
		}
	}
	maxNodeUtil := 0.0
	peakVertex := 0
	for i, l := range nodeLoads {
		if nodeCaps[i] > 0 {
			if u := l / nodeCaps[i]; u > maxNodeUtil {
				maxNodeUtil = u
				peakVertex = i
			}
		}
	}

	return ServiceDeliveryResult{
		CapacityMode:             capMode,
		SurvivingCount:           bfs.SurvivingCount,
		ReachableDistinctSources: maxReachableSources,
		MeanSourcesPerSurvivor:   meanSources,
		ReachableNeighborhoods:   maxReachableNeighborhoods,
		TotalBaselineTasks:       totalBaselineTasks,
		EligibleSurvivingTasks:   eligibleSurviving,
		ServiceableTasks:         serviceable,
		LocalTasksEligible:       localEligible,
		LocalTasksSucceeded:      localSucceeded,
		LocalServiceFraction:     localFrac,
		FederationTasksEligible:  fedEligible,
		FederationTasksSucceeded: fedSucceeded,
		StrandedSurvivingTasks:   strandedCount,
		StrandedServiceFraction:  strandedFrac,
		LostWorkloadFraction:     lostWorkloadFrac,
		CongestionBlockedTasks:   congestionBlocked,
		MaxLinkUtilization:       maxLinkUtil,
		MaxNodeQueueUtilization:  maxNodeUtil,
		PeakLoadVertex:           peakVertex,
		ChargedHubQueueCapacity:  chargedHubCap,
		ChargedTotalNodeCapacity: totalNodeCap,
		ChargedTotalLinkCapacity: totalLinkCap,
		SharedMutationsSuspended: mutationsSuspended,
		LocalReadsPreserved:      state.LocalPinsValid && localSucceeded > 0,
	}, nil
}

func popcount8(x uint8) int {
	c := 0
	for x != 0 {
		c += int(x & 1)
		x >>= 1
	}
	return c
}
