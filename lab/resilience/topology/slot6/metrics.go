package slot6

import (
	"fmt"
	"math"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

const (
	// DefaultNativeLinkCapacity is the uniform unit edge capacity under Native mode.
	DefaultNativeLinkCapacity = 1.0

	// DefaultEqualTotalBudget is the shared aggregate link budget (lcm(5,6,12,15)=60)
	// divided equally across each topology's undirected links:
	// Star=12.0, Ring=10.0, Octahedron=5.0, Complete=4.0.
	DefaultEqualTotalBudget = 60.0

	// DefaultDemandPerPair is the baseline offered pairwise communication demand.
	DefaultDemandPerPair = 1.0

	flowEpsilon = 1e-12
)

// CapacityRegime identifies how link capacities are assigned across topologies.
type CapacityRegime string

const (
	RegimeNative     CapacityRegime = "native"
	RegimeEqualTotal CapacityRegime = "equal_total"
)

// Valid reports whether r is a supported capacity regime.
func (r CapacityRegime) Valid() bool {
	return r == RegimeNative || r == RegimeEqualTotal
}

// CapacityConfig configures Native vs Equal-Total-Link-Capacity comparisons.
type CapacityConfig struct {
	NativeLinkCapacity float64 `json:"native_link_capacity"`
	EqualTotalBudget   float64 `json:"equal_total_budget"`
	DemandPerPair      float64 `json:"demand_per_pair"`
}

// DefaultCapacityConfig returns the canonical Package 07 capacity settings
// (1.0/link native vs 60.0 aggregate equal-total budget, 1.0 demand/pair).
func DefaultCapacityConfig() CapacityConfig {
	return CapacityConfig{
		NativeLinkCapacity: DefaultNativeLinkCapacity,
		EqualTotalBudget:   DefaultEqualTotalBudget,
		DemandPerPair:      DefaultDemandPerPair,
	}
}

// Validate checks that all CapacityConfig fields are finite and strictly positive.
func (c CapacityConfig) Validate() error {
	for _, item := range []struct {
		name string
		val  float64
	}{
		{"native_link_capacity", c.NativeLinkCapacity},
		{"equal_total_budget", c.EqualTotalBudget},
		{"demand_per_pair", c.DemandPerPair},
	} {
		if math.IsNaN(item.val) || math.IsInf(item.val, 0) || item.val <= 0 {
			return fmt.Errorf("%w: %s=%v must be finite and > 0", ErrInvalidCapacity, item.name, item.val)
		}
	}
	return nil
}

// LinkCapacityFor returns the per-link capacity for topology t under regime r.
func (c CapacityConfig) LinkCapacityFor(t *Topology, r CapacityRegime) (float64, error) {
	if err := c.Validate(); err != nil {
		return 0, err
	}
	if t == nil {
		return 0, fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	if !r.Valid() {
		return 0, fmt.Errorf("%w: unknown capacity regime %q", ErrInvalidCapacity, r)
	}
	switch r {
	case RegimeNative:
		return c.NativeLinkCapacity, nil
	case RegimeEqualTotal:
		if len(t.edges) == 0 {
			return 0, fmt.Errorf("%w: topology %s has 0 edges for equal_total budget division", ErrInvalidCapacity, t.name)
		}
		return c.EqualTotalBudget / float64(len(t.edges)), nil
	default:
		return 0, fmt.Errorf("%w: unknown capacity regime %q", ErrInvalidCapacity, r)
	}
}

// ObserverRequirement specifies which observer roots (P, A) a task needs in the
// same connected component as its required control slots.
type ObserverRequirement string

const (
	RequirePrimary       ObserverRequirement = "primary"
	RequireAlternate     ObserverRequirement = "alternate"
	RequireAnyObserver   ObserverRequirement = "any_observer"
	RequireBothObservers ObserverRequirement = "both_observers"
)

// TaskSpec describes a single deterministic 6-slot neighborhood service task.
type TaskSpec struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	ObserverMode  ObserverRequirement `json:"observer_mode"`
	RequiredSlots []spec.SlotID       `json:"required_slots"`
	LateralBoth   bool                `json:"lateral_both,omitempty"`
	Demand        float64             `json:"demand"`
}

// DefaultTaskSuite returns the canonical 10-task workload grounded in
// architecture.md and protocol.md across slots P, A, D, N, L, C.
func DefaultTaskSuite() []TaskSpec {
	return []TaskSpec{
		{ID: "T01_primary_direct", Name: "Primary direct attribute", ObserverMode: RequirePrimary, Demand: 1.0},
		{ID: "T02_alternate_direct", Name: "Alternate direct attribute", ObserverMode: RequireAlternate, Demand: 1.0},
		{ID: "T03_depth_check", Name: "Depth lineage check", ObserverMode: RequireAnyObserver, RequiredSlots: []spec.SlotID{spec.SlotDepth}, Demand: 1.0},
		{ID: "T04_noise_check", Name: "Noise fluctuation check", ObserverMode: RequireAnyObserver, RequiredSlots: []spec.SlotID{spec.SlotNoise}, Demand: 1.0},
		{ID: "T05_viewpoint_360", Name: "360 viewpoint check", ObserverMode: RequireAnyObserver, RequiredSlots: []spec.SlotID{spec.Slot360}, Demand: 1.0},
		{ID: "T06_primary_temporal", Name: "Primary temporal D+N trace", ObserverMode: RequirePrimary, RequiredSlots: []spec.SlotID{spec.SlotDepth, spec.SlotNoise}, Demand: 1.0},
		{ID: "T07_dual_join", Name: "Dual-observer join", ObserverMode: RequireBothObservers, Demand: 1.0},
		{ID: "T08_lateral_join", Name: "Lateral corroborated join", ObserverMode: RequireBothObservers, RequiredSlots: []spec.SlotID{spec.SlotLateral}, LateralBoth: true, Demand: 1.0},
		{ID: "T09_verified_join", Name: "Verified P+A+D+L+C join", ObserverMode: RequireBothObservers, RequiredSlots: []spec.SlotID{spec.SlotDepth, spec.SlotLateral, spec.Slot360}, Demand: 1.0},
		{ID: "T10_full_panel", Name: "Full 6-slot panel join", ObserverMode: RequireBothObservers, RequiredSlots: []spec.SlotID{spec.SlotDepth, spec.SlotNoise, spec.SlotLateral, spec.Slot360}, Demand: 1.0},
	}
}

// TaskOutcome records evaluation of one TaskSpec on a surviving subgraph.
type TaskOutcome struct {
	ID          string `json:"id"`
	LiveCapable bool   `json:"live_capable"`
	Serviceable bool   `json:"serviceable"`
	Stranded    bool   `json:"stranded"`
	ComponentID int    `json:"component_id"`
}

// TaskServiceReport captures observer root reachability, task serviceability,
// and stranded service diagnostics for a surviving subgraph.
type TaskServiceReport struct {
	SurvivingObserverRoots          []spec.SlotID  `json:"surviving_observer_roots"`
	SurvivingObserverRootCount      int            `json:"surviving_observer_root_count"`
	ReachableRootsByVertex          [SlotCount]int `json:"reachable_roots_by_vertex"`
	MaxReachableObserverRoots       int            `json:"max_reachable_observer_roots"`
	MeanReachableObserverRoots      float64        `json:"mean_reachable_observer_roots"`
	BothObserverRootsConnected      bool           `json:"both_observer_roots_connected"`
	TotalTaskCount                  int            `json:"total_task_count"`
	LiveCapableTaskCount            int            `json:"live_capable_task_count"`
	ServiceableTaskCount            int            `json:"serviceable_task_count"`
	TopologyStrandedTaskCount       int            `json:"topology_stranded_task_count"`
	LostServiceFraction             float64        `json:"lost_service_fraction"`
	StrandedServiceFraction         float64        `json:"stranded_service_fraction"`
	RootlessSurvivorCount           int            `json:"rootless_survivor_count"`
	RootlessSurvivorFraction        float64        `json:"rootless_survivor_fraction"`
	ConnectedWithZeroUsableEvidence bool           `json:"connected_with_zero_usable_evidence"`
	PartitionedWithLocalService     bool           `json:"partitioned_with_local_service"`
	TaskOutcomes                    []TaskOutcome  `json:"task_outcomes"`
	ServiceableTaskIDs              []string       `json:"serviceable_task_ids"`
}

// CapacityMetrics reports capacity, max-flow/min-cut, bottleneck utilization,
// and serviceable demand under a specific CapacityRegime (Native or EqualTotal).
type CapacityMetrics struct {
	Regime                      CapacityRegime `json:"regime"`
	PerLinkCapacity             float64        `json:"per_link_capacity"`
	IntactAggregateCapacity     float64        `json:"intact_aggregate_capacity"`
	SurvivingAggregateCapacity  float64        `json:"surviving_aggregate_capacity"`
	CapacitySurvivalFraction    float64        `json:"capacity_survival_fraction"`
	MinCutThroughput            float64        `json:"min_cut_throughput"`
	MinReachablePairwiseMaxFlow float64        `json:"min_reachable_pairwise_max_flow"`
	MeanPairwiseMaxFlow         float64        `json:"mean_pairwise_max_flow"`
	MeanReachablePairwiseFlow   float64        `json:"mean_reachable_pairwise_flow"`
	MaxPairwiseMaxFlow          float64        `json:"max_pairwise_max_flow"`
	OfferedPairwiseDemand       float64        `json:"offered_pairwise_demand"`
	BottleneckUtilization       float64        `json:"bottleneck_utilization"`
	BottleneckEdge              string         `json:"bottleneck_edge"`
	ServiceableDemand           float64        `json:"serviceable_demand"`
	MaxSustainableDemand        float64        `json:"max_sustainable_demand"`
	CapacityAdmittedTasks       int            `json:"capacity_admitted_tasks"`
	CapacityScaledTaskDemand    float64        `json:"capacity_scaled_task_demand"`
}

// SubsetEvaluation contains the complete structural, serviceability, and
// Native vs Equal-Total capacity comparison for one (Topology, offlineMask).
type SubsetEvaluation struct {
	TopologyKind        TopologyKind       `json:"topology_kind"`
	TopologyName        string             `json:"topology_name"`
	Connectivity        ConnectivityReport `json:"connectivity"`
	TotalSurvivingPairs int                `json:"total_surviving_pairs"`
	ReachablePairs      int                `json:"reachable_pairs"`
	DisconnectedPairs   int                `json:"disconnected_pairs"`
	TotalPathLength     int                `json:"total_path_length"`
	Diameter            int                `json:"diameter"`
	MeanShortestPath    float64            `json:"mean_shortest_path"`
	BusiestDegreeSlot   spec.SlotID        `json:"busiest_degree_slot,omitempty"`
	BusiestDegree       int                `json:"busiest_degree"`
	BusiestDegreeTies   []spec.SlotID      `json:"busiest_degree_ties"`
	BusiestBetweenSlot  spec.SlotID        `json:"busiest_betweenness_slot,omitempty"`
	BusiestBetweenness  float64            `json:"busiest_betweenness"`
	BusiestBetweenTies  []spec.SlotID      `json:"busiest_betweenness_ties"`
	VertexBetweenness   [SlotCount]float64 `json:"vertex_betweenness"`
	Service             TaskServiceReport  `json:"service"`
	Native              CapacityMetrics    `json:"native"`
	EqualTotal          CapacityMetrics    `json:"equal_total"`
}

type shortestPathStats struct {
	totalSurvivingPairs int
	reachablePairs      int
	disconnectedPairs   int
	totalPathLength     int
	diameter            int
	meanShortestPath    float64
	betweenness         [SlotCount]float64
	maxBetweenness      float64
	edgeLoads           map[[2]int]float64
}

func computeShortestPathsAndBetweenness(adjList [SlotCount][]int, online [SlotCount]bool) shortestPathStats {
	var surviving []int
	for v := range SlotCount {
		if online[v] {
			surviving = append(surviving, v)
		}
	}
	n := len(surviving)
	totalPairs := n * (n - 1) / 2
	edgeLoads := make(map[[2]int]float64)
	if n < 2 {
		return shortestPathStats{
			totalSurvivingPairs: totalPairs,
			edgeLoads:           edgeLoads,
		}
	}

	var betw [SlotCount]float64
	reachableOrdered := 0
	sumDistOrdered := 0
	diameter := 0

	for _, s := range surviving {
		var stack []int
		var preds [SlotCount][]int
		var sigma [SlotCount]int
		var dist [SlotCount]int
		for i := range dist {
			dist[i] = -1
		}
		sigma[s] = 1
		dist[s] = 0
		queue := []int{s}

		for len(queue) > 0 {
			v := queue[0]
			queue = queue[1:]
			stack = append(stack, v)
			for _, w := range adjList[v] {
				if !online[w] {
					continue
				}
				if dist[w] < 0 {
					dist[w] = dist[v] + 1
					queue = append(queue, w)
				}
				if dist[w] == dist[v]+1 {
					sigma[w] += sigma[v]
					preds[w] = append(preds[w], v)
				}
			}
		}

		for _, v := range surviving {
			if v != s && dist[v] > 0 {
				reachableOrdered++
				sumDistOrdered += dist[v]
				if dist[v] > diameter {
					diameter = dist[v]
				}
			}
		}

		var delta [SlotCount]float64
		for i := len(stack) - 1; i >= 0; i-- {
			w := stack[i]
			for _, v := range preds[w] {
				coeff := (float64(sigma[v]) / float64(sigma[w])) * (1.0 + delta[w])
				edgeKey := [2]int{min(v, w), max(v, w)}
				edgeLoads[edgeKey] += coeff
				delta[v] += coeff
			}
			if w != s {
				betw[w] += delta[w]
			}
		}
	}

	// Undirected pairs were traversed twice (s->t and t->s).
	for i := range SlotCount {
		betw[i] = normalizeZero(betw[i] / 2.0)
	}
	for k, v := range edgeLoads {
		edgeLoads[k] = normalizeZero(v / 2.0)
	}

	reachablePairs := reachableOrdered / 2
	totalPathLength := sumDistOrdered / 2
	meanSP := 0.0
	if reachablePairs > 0 {
		meanSP = float64(totalPathLength) / float64(reachablePairs)
	}

	maxBetw := 0.0
	for _, v := range surviving {
		if betw[v] > maxBetw {
			maxBetw = betw[v]
		}
	}

	return shortestPathStats{
		totalSurvivingPairs: totalPairs,
		reachablePairs:      reachablePairs,
		disconnectedPairs:   totalPairs - reachablePairs,
		totalPathLength:     totalPathLength,
		diameter:            diameter,
		meanShortestPath:    normalizeZero(meanSP),
		betweenness:         betw,
		maxBetweenness:      normalizeZero(maxBetw),
		edgeLoads:           edgeLoads,
	}
}

func evaluateTaskService(t *Topology, conn ConnectivityReport, online [SlotCount]bool, tasks []TaskSpec) TaskServiceReport {
	slotToIdx := make(map[spec.SlotID]int, SlotCount)
	for i, s := range t.slots {
		slotToIdx[s] = i
	}

	var survivingRoots []spec.SlotID
	primaryIdx := slotToIdx[spec.SlotPrimary]
	alternateIdx := slotToIdx[spec.SlotAlternate]
	if online[primaryIdx] {
		survivingRoots = append(survivingRoots, spec.SlotPrimary)
	}
	if online[alternateIdx] {
		survivingRoots = append(survivingRoots, spec.SlotAlternate)
	}

	var rootsByVert [SlotCount]int
	maxReachRoots := 0
	sumReachRoots := 0
	rootlessCount := 0
	for _, v := range conn.SurvivingVertices {
		count := 0
		if online[primaryIdx] && conn.Reachable[v][primaryIdx] {
			count++
		}
		if online[alternateIdx] && conn.Reachable[v][alternateIdx] {
			count++
		}
		rootsByVert[v] = count
		sumReachRoots += count
		if count > maxReachRoots {
			maxReachRoots = count
		}
		if count == 0 {
			rootlessCount++
		}
	}

	meanReachRoots := 0.0
	rootlessFrac := 0.0
	if conn.SurvivingCount > 0 {
		meanReachRoots = float64(sumReachRoots) / float64(conn.SurvivingCount)
		rootlessFrac = float64(rootlessCount) / float64(conn.SurvivingCount)
	}

	outcomes := make([]TaskOutcome, 0, len(tasks))
	var serviceableIDs []string
	liveCapableCount := 0
	serviceableCount := 0
	strandedCount := 0

	for _, task := range tasks {
		allSlotsOnline := true
		for _, s := range task.RequiredSlots {
			idx, ok := slotToIdx[s]
			if !ok || !online[idx] {
				allSlotsOnline = false
				break
			}
		}

		observerCapable := false
		switch task.ObserverMode {
		case RequirePrimary:
			observerCapable = online[primaryIdx]
		case RequireAlternate:
			observerCapable = online[alternateIdx]
		case RequireAnyObserver:
			observerCapable = online[primaryIdx] || online[alternateIdx]
		case RequireBothObservers:
			observerCapable = online[primaryIdx] && online[alternateIdx]
		}
		liveCapable := allSlotsOnline && observerCapable
		if liveCapable {
			liveCapableCount++
		}

		compID := -1
		if liveCapable {
			for ci, compVerts := range conn.ComponentVertices {
				inComp := func(idx int) bool {
					return slices.Contains(compVerts, idx)
				}
				obsOK := false
				switch task.ObserverMode {
				case RequirePrimary:
					obsOK = inComp(primaryIdx)
				case RequireAlternate:
					obsOK = inComp(alternateIdx)
				case RequireAnyObserver:
					obsOK = inComp(primaryIdx) || inComp(alternateIdx)
				case RequireBothObservers:
					obsOK = inComp(primaryIdx) && inComp(alternateIdx)
				}
				if !obsOK {
					continue
				}
				slotsOK := true
				for _, s := range task.RequiredSlots {
					if !inComp(slotToIdx[s]) {
						slotsOK = false
						break
					}
				}
				if slotsOK {
					compID = ci
					break
				}
			}
		}

		serviceable := compID >= 0
		stranded := liveCapable && !serviceable
		if serviceable {
			serviceableCount++
			serviceableIDs = append(serviceableIDs, task.ID)
		}
		if stranded {
			strandedCount++
		}
		outcomes = append(outcomes, TaskOutcome{
			ID:          task.ID,
			LiveCapable: liveCapable,
			Serviceable: serviceable,
			Stranded:    stranded,
			ComponentID: compID,
		})
	}

	totalTasks := len(tasks)
	lostFrac := 0.0
	if totalTasks > 0 {
		lostFrac = float64(totalTasks-serviceableCount) / float64(totalTasks)
	}
	strandedFrac := 0.0
	if conn.SurvivingCount > 0 {
		if liveCapableCount == 0 {
			// Surviving nodes exist, yet zero observer roots/prerequisites remain usable.
			strandedFrac = 1.0
		} else {
			strandedFrac = float64(strandedCount) / float64(liveCapableCount)
		}
	}

	return TaskServiceReport{
		SurvivingObserverRoots:          nonNilSlice(survivingRoots),
		SurvivingObserverRootCount:      len(survivingRoots),
		ReachableRootsByVertex:          rootsByVert,
		MaxReachableObserverRoots:       maxReachRoots,
		MeanReachableObserverRoots:      normalizeZero(meanReachRoots),
		BothObserverRootsConnected:      maxReachRoots == 2,
		TotalTaskCount:                  totalTasks,
		LiveCapableTaskCount:            liveCapableCount,
		ServiceableTaskCount:            serviceableCount,
		TopologyStrandedTaskCount:       strandedCount,
		LostServiceFraction:             normalizeZero(lostFrac),
		StrandedServiceFraction:         normalizeZero(strandedFrac),
		RootlessSurvivorCount:           rootlessCount,
		RootlessSurvivorFraction:        normalizeZero(rootlessFrac),
		ConnectedWithZeroUsableEvidence: conn.IsConnected && conn.SurvivingCount > 0 && maxReachRoots == 0,
		PartitionedWithLocalService:     conn.ComponentCount >= 2 && serviceableCount > 0,
		TaskOutcomes:                    outcomes,
		ServiceableTaskIDs:              nonNilSlice(serviceableIDs),
	}
}

func evaluateCapacityMetrics(
	t *Topology,
	conn ConnectivityReport,
	online [SlotCount]bool,
	sp shortestPathStats,
	tasks []TaskSpec,
	service TaskServiceReport,
	regime CapacityRegime,
	cfg CapacityConfig,
) (CapacityMetrics, error) {
	linkCap, err := cfg.LinkCapacityFor(t, regime)
	if err != nil {
		return CapacityMetrics{}, err
	}
	intactCap := float64(len(t.edges)) * linkCap
	survivingCap := float64(conn.SurvivingEdgeCount) * linkCap
	survivalFrac := 0.0
	if intactCap > 0 {
		survivalFrac = survivingCap / intactCap
	}

	// Exact Edmonds-Karp pairwise max-flow / min-cut over surviving unordered pairs.
	var (
		minCutAll       float64
		minCutReachable float64
		maxFlow         float64
		sumFlowAll      float64
		sumFlowReach    float64
		hasAll          bool
		hasReachable    bool
	)
	nSurv := len(conn.SurvivingVertices)
	for i := range nSurv {
		u := conn.SurvivingVertices[i]
		for j := i + 1; j < nSurv; j++ {
			v := conn.SurvivingVertices[j]
			flow := 0.0
			if conn.Reachable[u][v] {
				flow = edmondsKarpMaxFlow(t.adjMat, online, u, v, linkCap)
				if !hasReachable || flow < minCutReachable {
					minCutReachable = flow
					hasReachable = true
				}
				sumFlowReach += flow
			}
			if !hasAll || flow < minCutAll {
				minCutAll = flow
				hasAll = true
			}
			if flow > maxFlow {
				maxFlow = flow
			}
			sumFlowAll += flow
		}
	}
	meanFlowAll := 0.0
	if sp.totalSurvivingPairs > 0 {
		meanFlowAll = sumFlowAll / float64(sp.totalSurvivingPairs)
	}
	meanFlowReach := 0.0
	if sp.reachablePairs > 0 {
		meanFlowReach = sumFlowReach / float64(sp.reachablePairs)
	}

	// Pairwise offered demand routing & bottleneck utilization.
	offeredDemand := float64(sp.reachablePairs) * cfg.DemandPerPair
	bottleneckUtil := 0.0
	bottleneckEdge := ""
	if conn.SurvivingEdgeCount > 0 && linkCap > 0 {
		for _, e := range conn.SurvivingEdges {
			load := sp.edgeLoads[[2]int{e.U, e.V}] * cfg.DemandPerPair
			util := load / linkCap
			if util > bottleneckUtil {
				bottleneckUtil = util
				bottleneckEdge = e.Label()
			}
		}
	}

	serviceableDemand := 0.0
	maxSustainable := 0.0
	if offeredDemand > 0 && bottleneckUtil > 0 {
		maxSustainable = offeredDemand / bottleneckUtil
		if bottleneckUtil <= 1.0 {
			serviceableDemand = offeredDemand
		} else {
			serviceableDemand = maxSustainable
		}
	}

	admittedTasks, scaledTaskDemand := evaluateTaskCapacity(t, conn, online, tasks, service, linkCap)

	return CapacityMetrics{
		Regime:                      regime,
		PerLinkCapacity:             normalizeZero(linkCap),
		IntactAggregateCapacity:     normalizeZero(intactCap),
		SurvivingAggregateCapacity:  normalizeZero(survivingCap),
		CapacitySurvivalFraction:    normalizeZero(survivalFrac),
		MinCutThroughput:            normalizeZero(minCutAll),
		MinReachablePairwiseMaxFlow: normalizeZero(minCutReachable),
		MeanPairwiseMaxFlow:         normalizeZero(meanFlowAll),
		MeanReachablePairwiseFlow:   normalizeZero(meanFlowReach),
		MaxPairwiseMaxFlow:          normalizeZero(maxFlow),
		OfferedPairwiseDemand:       normalizeZero(offeredDemand),
		BottleneckUtilization:       normalizeZero(bottleneckUtil),
		BottleneckEdge:              bottleneckEdge,
		ServiceableDemand:           normalizeZero(serviceableDemand),
		MaxSustainableDemand:        normalizeZero(maxSustainable),
		CapacityAdmittedTasks:       admittedTasks,
		CapacityScaledTaskDemand:    normalizeZero(scaledTaskDemand),
	}, nil
}

func evaluateTaskCapacity(
	t *Topology,
	conn ConnectivityReport,
	online [SlotCount]bool,
	tasks []TaskSpec,
	service TaskServiceReport,
	linkCap float64,
) (admitted int, scaledDemand float64) {
	if service.ServiceableTaskCount == 0 {
		return 0, 0.0
	}
	slotToIdx := make(map[spec.SlotID]int, SlotCount)
	for i, s := range t.slots {
		slotToIdx[s] = i
	}
	primaryIdx := slotToIdx[spec.SlotPrimary]
	alternateIdx := slotToIdx[spec.SlotAlternate]

	remCap := make(map[[2]int]float64, len(conn.SurvivingEdges))
	totalTaskLoad := make(map[[2]int]float64, len(conn.SurvivingEdges))
	for _, e := range conn.SurvivingEdges {
		remCap[[2]int{e.U, e.V}] = linkCap
	}

	// Route each topologically serviceable task along shortest paths between its
	// anchor observer(s) and required slots inside its component.
	totalServiceableDemand := 0.0
	for ti, outcome := range service.TaskOutcomes {
		if !outcome.Serviceable {
			continue
		}
		task := tasks[ti]
		demand := task.Demand
		if demand <= 0 {
			demand = 1.0
		}
		totalServiceableDemand += demand

		compVerts := conn.ComponentVertices[outcome.ComponentID]
		hasPrimary := online[primaryIdx] && slices.Contains(compVerts, primaryIdx)
		hasAlternate := online[alternateIdx] && slices.Contains(compVerts, alternateIdx)

		var pairs [][2]int
		var anchor int
		switch task.ObserverMode {
		case RequirePrimary:
			anchor = primaryIdx
		case RequireAlternate:
			anchor = alternateIdx
		case RequireAnyObserver:
			if hasPrimary {
				anchor = primaryIdx
			} else {
				anchor = alternateIdx
			}
		case RequireBothObservers:
			anchor = primaryIdx
			if hasPrimary && hasAlternate {
				pairs = append(pairs, [2]int{primaryIdx, alternateIdx})
			}
		}

		for _, reqSlot := range task.RequiredSlots {
			target := slotToIdx[reqSlot]
			pairs = append(pairs, [2]int{anchor, target})
			if task.LateralBoth && hasAlternate && target != alternateIdx {
				pairs = append(pairs, [2]int{alternateIdx, target})
			}
		}

		if len(pairs) == 0 {
			// Node-local task requires zero link capacity.
			admitted++
			continue
		}

		taskEdgeLoad := make(map[[2]int]float64)
		for _, p := range pairs {
			pairLoad := pairShortestPathEdgeLoads(t.adjList, online, p[0], p[1], demand)
			for edgeKey, flow := range pairLoad {
				taskEdgeLoad[edgeKey] += flow
				totalTaskLoad[edgeKey] += flow
			}
		}

		fits := true
		for edgeKey, need := range taskEdgeLoad {
			if remCap[edgeKey]+flowEpsilon < need {
				fits = false
				break
			}
		}
		if fits {
			for edgeKey, need := range taskEdgeLoad {
				remCap[edgeKey] = math.Max(0, remCap[edgeKey]-need)
			}
			admitted++
		}
	}

	maxUtil := 0.0
	for _, load := range totalTaskLoad {
		if linkCap <= 0 {
			maxUtil = math.Inf(1)
			break
		}
		u := load / linkCap
		if u > maxUtil {
			maxUtil = u
		}
	}
	if maxUtil <= 1.0 {
		scaledDemand = totalServiceableDemand
	} else if !math.IsInf(maxUtil, 0) && maxUtil > 0 {
		scaledDemand = totalServiceableDemand / maxUtil
	}
	return admitted, normalizeZero(scaledDemand)
}

func pairShortestPathEdgeLoads(adjList [SlotCount][]int, online [SlotCount]bool, s, t int, demand float64) map[[2]int]float64 {
	out := make(map[[2]int]float64)
	if s == t || !online[s] || !online[t] {
		return out
	}

	var dist [SlotCount]int
	var sigma [SlotCount]int
	var preds [SlotCount][]int
	for i := range dist {
		dist[i] = -1
	}
	dist[s] = 0
	sigma[s] = 1
	queue := []int{s}
	var order []int

	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		order = append(order, v)
		if dist[t] >= 0 && dist[v] >= dist[t] {
			continue
		}
		for _, w := range adjList[v] {
			if !online[w] {
				continue
			}
			if dist[w] < 0 {
				dist[w] = dist[v] + 1
				queue = append(queue, w)
			}
			if dist[w] == dist[v]+1 {
				sigma[w] += sigma[v]
				preds[w] = append(preds[w], v)
			}
		}
	}
	if dist[t] <= 0 {
		return out
	}

	var pull [SlotCount]float64
	pull[t] = demand
	for i := len(order) - 1; i >= 0; i-- {
		w := order[i]
		if pull[w] == 0 || w == s {
			continue
		}
		for _, v := range preds[w] {
			share := pull[w] * (float64(sigma[v]) / float64(sigma[w]))
			out[[2]int{min(v, w), max(v, w)}] += share
			pull[v] += share
		}
	}
	return out
}

func edmondsKarpMaxFlow(adjMat [SlotCount][SlotCount]bool, online [SlotCount]bool, s, t int, linkCap float64) float64 {
	if s == t || !online[s] || !online[t] || linkCap <= 0 {
		return 0.0
	}
	var rem [SlotCount][SlotCount]float64
	for u := range SlotCount {
		if !online[u] {
			continue
		}
		for v := u + 1; v < SlotCount; v++ {
			if online[v] && adjMat[u][v] {
				rem[u][v] = linkCap
				rem[v][u] = linkCap
			}
		}
	}

	totalFlow := 0.0
	for {
		var parent [SlotCount]int
		for i := range parent {
			parent[i] = -1
		}
		parent[s] = s
		queue := []int{s}
		found := false

		for len(queue) > 0 && !found {
			u := queue[0]
			queue = queue[1:]
			for v := range SlotCount {
				if online[v] && parent[v] == -1 && rem[u][v] > flowEpsilon {
					parent[v] = u
					if v == t {
						found = true
						break
					}
					queue = append(queue, v)
				}
			}
		}
		if !found {
			break
		}

		bottleneck := math.Inf(1)
		for v := t; v != s; v = parent[v] {
			u := parent[v]
			if rem[u][v] < bottleneck {
				bottleneck = rem[u][v]
			}
		}
		for v := t; v != s; v = parent[v] {
			u := parent[v]
			rem[u][v] -= bottleneck
			rem[v][u] += bottleneck
		}
		totalFlow += bottleneck
	}
	return normalizeZero(totalFlow)
}

// ResidualMinCut computes the exact s-t minimum cut capacity via residual
// reachability after Edmonds-Karp, supporting independent Max-Flow == Min-Cut verification.
func ResidualMinCut(t *Topology, offlineMask uint8, s, dst int, linkCap float64) (maxFlow, minCut float64, err error) {
	if t == nil {
		return 0, 0, fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	if s < 0 || s >= SlotCount || dst < 0 || dst >= SlotCount || s == dst {
		return 0, 0, fmt.Errorf("%w: invalid flow endpoints (%d,%d)", ErrInvalidTopology, s, dst)
	}
	if math.IsNaN(linkCap) || math.IsInf(linkCap, 0) || linkCap <= 0 {
		return 0, 0, fmt.Errorf("%w: invalid linkCap=%v", ErrInvalidCapacity, linkCap)
	}
	online, err := MaskToOnline(offlineMask)
	if err != nil {
		return 0, 0, err
	}
	if !online[s] || !online[dst] {
		return 0, 0, nil
	}

	var capMat, rem [SlotCount][SlotCount]float64
	for u := range SlotCount {
		if !online[u] {
			continue
		}
		for v := u + 1; v < SlotCount; v++ {
			if online[v] && t.adjMat[u][v] {
				capMat[u][v] = linkCap
				capMat[v][u] = linkCap
				rem[u][v] = linkCap
				rem[v][u] = linkCap
			}
		}
	}

	totalFlow := 0.0
	for {
		var parent [SlotCount]int
		for i := range parent {
			parent[i] = -1
		}
		parent[s] = s
		queue := []int{s}
		found := false
		for len(queue) > 0 && !found {
			u := queue[0]
			queue = queue[1:]
			for v := range SlotCount {
				if online[v] && parent[v] == -1 && rem[u][v] > flowEpsilon {
					parent[v] = u
					if v == dst {
						found = true
						break
					}
					queue = append(queue, v)
				}
			}
		}
		if !found {
			break
		}
		bottleneck := math.Inf(1)
		for v := dst; v != s; v = parent[v] {
			u := parent[v]
			if rem[u][v] < bottleneck {
				bottleneck = rem[u][v]
			}
		}
		for v := dst; v != s; v = parent[v] {
			u := parent[v]
			rem[u][v] -= bottleneck
			rem[v][u] += bottleneck
		}
		totalFlow += bottleneck
	}

	var inS [SlotCount]bool
	inS[s] = true
	q := []int{s}
	for len(q) > 0 {
		u := q[0]
		q = q[1:]
		for v := range SlotCount {
			if online[v] && !inS[v] && rem[u][v] > flowEpsilon {
				inS[v] = true
				q = append(q, v)
			}
		}
	}

	cutCap := 0.0
	for u := range SlotCount {
		if !online[u] || !inS[u] {
			continue
		}
		for v := range SlotCount {
			if online[v] && !inS[v] && capMat[u][v] > 0 {
				cutCap += capMat[u][v]
			}
		}
	}
	return normalizeZero(totalFlow), normalizeZero(cutCap), nil
}

// EvaluateSubset computes the full structural, serviceability, and Native vs
// Equal-Total capacity comparison for topology t under offlineMask in [0..63].
func EvaluateSubset(t *Topology, offlineMask uint8, cfg CapacityConfig, tasks []TaskSpec) (SubsetEvaluation, error) {
	if t == nil {
		return SubsetEvaluation{}, fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	if err := cfg.Validate(); err != nil {
		return SubsetEvaluation{}, err
	}
	if len(tasks) == 0 {
		tasks = DefaultTaskSuite()
	}

	online, err := MaskToOnline(offlineMask)
	if err != nil {
		return SubsetEvaluation{}, err
	}
	conn, err := t.crossValidateOnline(offlineMask, online)
	if err != nil {
		return SubsetEvaluation{}, err
	}
	sp := computeShortestPathsAndBetweenness(t.adjList, online)

	var busiestDegSlot spec.SlotID
	busiestDeg := 0
	var busiestDegTies []spec.SlotID

	var busiestBetwSlot spec.SlotID
	busiestBetw := 0.0
	var busiestBetwTies []spec.SlotID

	if conn.SurvivingCount > 0 {
		busiestDeg = conn.MaxSurvivingDegree
		for _, v := range conn.SurvivingVertices {
			if conn.SurvivingDegrees[v] == busiestDeg {
				busiestDegTies = append(busiestDegTies, t.slots[v])
			}
		}
		busiestDegSlot = busiestDegTies[0]

		busiestBetw = sp.maxBetweenness
		for _, v := range conn.SurvivingVertices {
			if math.Abs(sp.betweenness[v]-busiestBetw) <= flowEpsilon {
				busiestBetwTies = append(busiestBetwTies, t.slots[v])
			}
		}
		busiestBetwSlot = busiestBetwTies[0]
	}

	service := evaluateTaskService(t, conn, online, tasks)

	nativeMetrics, err := evaluateCapacityMetrics(t, conn, online, sp, tasks, service, RegimeNative, cfg)
	if err != nil {
		return SubsetEvaluation{}, err
	}
	equalMetrics, err := evaluateCapacityMetrics(t, conn, online, sp, tasks, service, RegimeEqualTotal, cfg)
	if err != nil {
		return SubsetEvaluation{}, err
	}

	return SubsetEvaluation{
		TopologyKind:        t.kind,
		TopologyName:        t.name,
		Connectivity:        conn,
		TotalSurvivingPairs: sp.totalSurvivingPairs,
		ReachablePairs:      sp.reachablePairs,
		DisconnectedPairs:   sp.disconnectedPairs,
		TotalPathLength:     sp.totalPathLength,
		Diameter:            sp.diameter,
		MeanShortestPath:    sp.meanShortestPath,
		BusiestDegreeSlot:   busiestDegSlot,
		BusiestDegree:       busiestDeg,
		BusiestDegreeTies:   nonNilSlice(busiestDegTies),
		BusiestBetweenSlot:  busiestBetwSlot,
		BusiestBetweenness:  busiestBetw,
		BusiestBetweenTies:  nonNilSlice(busiestBetwTies),
		VertexBetweenness:   sp.betweenness,
		Service:             service,
		Native:              nativeMetrics,
		EqualTotal:          equalMetrics,
	}, nil
}

func normalizeZero(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
