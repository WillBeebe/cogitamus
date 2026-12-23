package slot6

import (
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// RegimeLossSummary aggregates capacity, max-flow throughput, utilization, and
// serviceable demand across all subsets of a given loss count k in [0..6].
type RegimeLossSummary struct {
	Regime                         CapacityRegime `json:"regime"`
	PerLinkCapacity                float64        `json:"per_link_capacity"`
	MeanSurvivingAggregateCapacity float64        `json:"mean_surviving_aggregate_capacity"`
	MeanMinCutThroughput           float64        `json:"mean_min_cut_throughput"`
	MeanMinReachableMaxFlow        float64        `json:"mean_min_reachable_max_flow"`
	MeanPairwiseMaxFlow            float64        `json:"mean_pairwise_max_flow"`
	MeanReachablePairwiseFlow      float64        `json:"mean_reachable_pairwise_flow"`
	MeanBottleneckUtilization      float64        `json:"mean_bottleneck_utilization"`
	MaxBottleneckUtilization       float64        `json:"max_bottleneck_utilization"`
	MeanServiceableDemand          float64        `json:"mean_serviceable_demand"`
	MeanMaxSustainableDemand       float64        `json:"mean_max_sustainable_demand"`
	MeanCapacityAdmittedTasks      float64        `json:"mean_capacity_admitted_tasks"`
	MeanCapacityScaledTaskDemand   float64        `json:"mean_capacity_scaled_task_demand"`
}

// LossCountSummary aggregates structural, serviceability, and capacity metrics
// across all C(6, k) subsets with LossCount == k.
type LossCountSummary struct {
	TopologyKind                    TopologyKind      `json:"topology_kind"`
	TopologyName                    string            `json:"topology_name"`
	LossCount                       int               `json:"loss_count"`
	SubsetCount                     int               `json:"subset_count"`
	ConnectedCount                  int               `json:"connected_count"`
	ConnectedFraction               float64           `json:"connected_fraction"`
	AllSubsetsTraversalAgreed       bool              `json:"all_subsets_traversal_agreed"`
	EmptySurvivorCount              int               `json:"empty_survivor_count"`
	ZeroServiceCount                int               `json:"zero_service_count"`
	ConnectedZeroEvidenceCount      int               `json:"connected_zero_evidence_count"`
	PartitionedLocalServiceCount    int               `json:"partitioned_local_service_count"`
	MeanSurvivingCount              float64           `json:"mean_surviving_count"`
	MeanSurvivingEdges              float64           `json:"mean_surviving_edges"`
	MeanComponents                  float64           `json:"mean_components"`
	MeanIsolatedSingletons          float64           `json:"mean_isolated_singletons"`
	MinOfMinSurvivingDegree         int               `json:"min_of_min_surviving_degree"`
	MeanMinSurvivingDegree          float64           `json:"mean_min_surviving_degree"`
	MinSurvivingVertexCut           int               `json:"min_surviving_vertex_cut"`
	MeanSurvivingVertexCut          float64           `json:"mean_surviving_vertex_cut"`
	ReachablePairSubsets            int               `json:"reachable_pair_subsets"`
	MaxDiameter                     int               `json:"max_diameter"`
	MeanDiameter                    float64           `json:"mean_diameter"`
	MeanShortestPath                float64           `json:"mean_shortest_path"`
	MeanReachableObserverRoots      float64           `json:"mean_reachable_observer_roots"`
	BothObserverRootsConnectedCount int               `json:"both_observer_roots_connected_count"`
	MinServiceableTasks             int               `json:"min_serviceable_tasks"`
	MaxServiceableTasks             int               `json:"max_serviceable_tasks"`
	MeanServiceableTasks            float64           `json:"mean_serviceable_tasks"`
	MeanStrandedServiceFraction     float64           `json:"mean_stranded_service_fraction"`
	MeanRootlessSurvivorFraction    float64           `json:"mean_rootless_survivor_fraction"`
	Native                          RegimeLossSummary `json:"native"`
	EqualTotal                      RegimeLossSummary `json:"equal_total"`
}

// DiagnosticWitness records a notable failure subset (minimal cut, neighbor cut,
// connected-with-zero-usable-evidence, or partitioned-with-local-service).
type DiagnosticWitness struct {
	Label                string        `json:"label"`
	TopologyKind         TopologyKind  `json:"topology_kind"`
	OfflineMask          uint8         `json:"offline_mask"`
	LossCount            int           `json:"loss_count"`
	OfflineSlots         []spec.SlotID `json:"offline_slots"`
	SurvivingSlots       []spec.SlotID `json:"surviving_slots"`
	ComponentCount       int           `json:"component_count"`
	IsConnected          bool          `json:"is_connected"`
	IsolatedSingletons   []spec.SlotID `json:"isolated_singletons"`
	MaxReachableRoots    int           `json:"max_reachable_observer_roots"`
	ServiceableTaskCount int           `json:"serviceable_task_count"`
	ServiceableTaskIDs   []string      `json:"serviceable_task_ids"`
}

// TopologyCatalog contains the complete 64-subset evaluation, k=0..6 summaries,
// and diagnostic witnesses for a single 6-slot topology.
type TopologyCatalog struct {
	Intact                IntactSummary       `json:"intact"`
	Subsets               []SubsetEvaluation  `json:"subsets"`
	ByLossCount           []LossCountSummary  `json:"by_loss_count"`
	All64TraversalsAgreed bool                `json:"all_64_traversals_agreed"`
	FirstDisconnectingK   int                 `json:"first_disconnecting_k"`
	Witnesses             []DiagnosticWitness `json:"witnesses"`
}

// Catalog holds the exhaustive 64-subset comparative analysis across Star, Ring,
// Octahedron, and Complete K_6 under Native vs Equal-Total-Link-Capacity.
type Catalog struct {
	Schema              string                 `json:"schema"`
	ContractVersion     string                 `json:"contract_version"`
	Slots               [SlotCount]spec.SlotID `json:"slots"`
	Config              CapacityConfig         `json:"config"`
	Tasks               []TaskSpec             `json:"tasks"`
	Topologies          []TopologyCatalog      `json:"topologies"`
	All256TraversalsOK  bool                   `json:"all_256_traversals_ok"`
	TotalEvaluatedMasks int                    `json:"total_evaluated_masks"`
}

// EvaluateTopologyCatalog exhaustively evaluates all 64 offline subsets (0..63)
// for topology t, computes k=0..6 summaries, and extracts key diagnostic witnesses.
func EvaluateTopologyCatalog(t *Topology, cfg CapacityConfig, tasks []TaskSpec) (TopologyCatalog, error) {
	if t == nil {
		return TopologyCatalog{}, fmt.Errorf("%w: nil Topology", ErrInvalidTopology)
	}
	if err := cfg.Validate(); err != nil {
		return TopologyCatalog{}, err
	}
	if len(tasks) == 0 {
		tasks = DefaultTaskSuite()
	}

	subsets := make([]SubsetEvaluation, MaskCount)
	allAgreed := true
	firstDisconnK := -1

	for mask := range uint8(MaskCount) {
		ev, err := EvaluateSubset(t, mask, cfg, tasks)
		if err != nil {
			return TopologyCatalog{}, err
		}
		if !ev.Connectivity.TraversalAgreement {
			allAgreed = false
		}
		if ev.Connectivity.SurvivingCount >= 2 && !ev.Connectivity.IsConnected {
			if firstDisconnK < 0 || ev.Connectivity.LossCount < firstDisconnK {
				firstDisconnK = ev.Connectivity.LossCount
			}
		}
		subsets[mask] = ev
	}

	byLoss := make([]LossCountSummary, SlotCount+1)
	for k := 0; k <= SlotCount; k++ {
		byLoss[k] = summarizeLossCount(t, subsets, k, cfg)
	}

	witnesses := extractWitnesses(t, subsets)

	return TopologyCatalog{
		Intact:                t.Intact(),
		Subsets:               subsets,
		ByLossCount:           byLoss,
		All64TraversalsAgreed: allAgreed,
		FirstDisconnectingK:   firstDisconnK,
		Witnesses:             witnesses,
	}, nil
}

func summarizeLossCount(t *Topology, subsets []SubsetEvaluation, k int, cfg CapacityConfig) LossCountSummary {
	var matching []SubsetEvaluation
	for _, s := range subsets {
		if s.Connectivity.LossCount == k {
			matching = append(matching, s)
		}
	}
	count := len(matching)
	nativeLinkCap, _ := cfg.LinkCapacityFor(t, RegimeNative)
	equalLinkCap, _ := cfg.LinkCapacityFor(t, RegimeEqualTotal)

	sum := LossCountSummary{
		TopologyKind:              t.kind,
		TopologyName:              t.name,
		LossCount:                 k,
		SubsetCount:               count,
		AllSubsetsTraversalAgreed: true,
		Native: RegimeLossSummary{
			Regime:          RegimeNative,
			PerLinkCapacity: normalizeZero(nativeLinkCap),
		},
		EqualTotal: RegimeLossSummary{
			Regime:          RegimeEqualTotal,
			PerLinkCapacity: normalizeZero(equalLinkCap),
		},
	}
	if count == 0 {
		return sum
	}

	var (
		sumSurvCount, sumSurvEdges, sumComp, sumSing int
		sumMinDeg, sumMinCut, sumMaxDiam, sumDiam    int
		sumPathLen, sumReachPairs                    int
		sumReachRoots, sumServTasks                  int
		sumStrandedFrac, sumRootlessFrac             float64

		natSumAggCap, natSumMinCut, natSumMinReachCut, natSumMeanFlow, natSumMeanReachFlow float64
		natSumUtil, natMaxUtil, natSumServDem, natSumMaxSust, natSumAdmitted, natSumScaled float64

		eqSumAggCap, eqSumMinCut, eqSumMinReachCut, eqSumMeanFlow, eqSumMeanReachFlow float64
		eqSumUtil, eqMaxUtil, eqSumServDem, eqSumMaxSust, eqSumAdmitted, eqSumScaled  float64
	)

	for i, s := range matching {
		c := s.Connectivity
		if !c.TraversalAgreement {
			sum.AllSubsetsTraversalAgreed = false
		}
		if c.IsConnected {
			sum.ConnectedCount++
		}
		if c.EmptySurvivorSet {
			sum.EmptySurvivorCount++
		}
		if s.Service.ServiceableTaskCount == 0 {
			sum.ZeroServiceCount++
		}
		if s.Service.ConnectedWithZeroUsableEvidence {
			sum.ConnectedZeroEvidenceCount++
		}
		if s.Service.PartitionedWithLocalService {
			sum.PartitionedLocalServiceCount++
		}
		if s.Service.BothObserverRootsConnected {
			sum.BothObserverRootsConnectedCount++
		}

		sumSurvCount += c.SurvivingCount
		sumSurvEdges += c.SurvivingEdgeCount
		sumComp += c.ComponentCount
		sumSing += c.IsolatedSingletonCount
		sumMinDeg += c.MinSurvivingDegree
		sumMinCut += c.MinVertexCut
		sumReachRoots += s.Service.MaxReachableObserverRoots
		sumServTasks += s.Service.ServiceableTaskCount
		sumStrandedFrac += s.Service.StrandedServiceFraction
		sumRootlessFrac += s.Service.RootlessSurvivorFraction

		if i == 0 {
			sum.MinOfMinSurvivingDegree = c.MinSurvivingDegree
			sum.MinSurvivingVertexCut = c.MinVertexCut
			sum.MinServiceableTasks = s.Service.ServiceableTaskCount
			sum.MaxServiceableTasks = s.Service.ServiceableTaskCount
		} else {
			if c.MinSurvivingDegree < sum.MinOfMinSurvivingDegree {
				sum.MinOfMinSurvivingDegree = c.MinSurvivingDegree
			}
			if c.MinVertexCut < sum.MinSurvivingVertexCut {
				sum.MinSurvivingVertexCut = c.MinVertexCut
			}
			if s.Service.ServiceableTaskCount < sum.MinServiceableTasks {
				sum.MinServiceableTasks = s.Service.ServiceableTaskCount
			}
			if s.Service.ServiceableTaskCount > sum.MaxServiceableTasks {
				sum.MaxServiceableTasks = s.Service.ServiceableTaskCount
			}
		}

		if s.ReachablePairs > 0 {
			sum.ReachablePairSubsets++
			sumDiam += s.Diameter
			if s.Diameter > sum.MaxDiameter {
				sum.MaxDiameter = s.Diameter
			}
			sumPathLen += s.TotalPathLength
			sumReachPairs += s.ReachablePairs
		}
		if s.Diameter > sumMaxDiam {
			sumMaxDiam = s.Diameter
		}

		n := s.Native
		natSumAggCap += n.SurvivingAggregateCapacity
		natSumMinCut += n.MinCutThroughput
		natSumMinReachCut += n.MinReachablePairwiseMaxFlow
		natSumMeanFlow += n.MeanPairwiseMaxFlow
		natSumMeanReachFlow += n.MeanReachablePairwiseFlow
		natSumUtil += n.BottleneckUtilization
		if n.BottleneckUtilization > natMaxUtil {
			natMaxUtil = n.BottleneckUtilization
		}
		natSumServDem += n.ServiceableDemand
		natSumMaxSust += n.MaxSustainableDemand
		natSumAdmitted += float64(n.CapacityAdmittedTasks)
		natSumScaled += n.CapacityScaledTaskDemand

		eq := s.EqualTotal
		eqSumAggCap += eq.SurvivingAggregateCapacity
		eqSumMinCut += eq.MinCutThroughput
		eqSumMinReachCut += eq.MinReachablePairwiseMaxFlow
		eqSumMeanFlow += eq.MeanPairwiseMaxFlow
		eqSumMeanReachFlow += eq.MeanReachablePairwiseFlow
		eqSumUtil += eq.BottleneckUtilization
		if eq.BottleneckUtilization > eqMaxUtil {
			eqMaxUtil = eq.BottleneckUtilization
		}
		eqSumServDem += eq.ServiceableDemand
		eqSumMaxSust += eq.MaxSustainableDemand
		eqSumAdmitted += float64(eq.CapacityAdmittedTasks)
		eqSumScaled += eq.CapacityScaledTaskDemand
	}

	denom := float64(count)
	sum.ConnectedFraction = normalizeZero(float64(sum.ConnectedCount) / denom)
	sum.MeanSurvivingCount = normalizeZero(float64(sumSurvCount) / denom)
	sum.MeanSurvivingEdges = normalizeZero(float64(sumSurvEdges) / denom)
	sum.MeanComponents = normalizeZero(float64(sumComp) / denom)
	sum.MeanIsolatedSingletons = normalizeZero(float64(sumSing) / denom)
	sum.MeanMinSurvivingDegree = normalizeZero(float64(sumMinDeg) / denom)
	sum.MeanSurvivingVertexCut = normalizeZero(float64(sumMinCut) / denom)
	if sum.ReachablePairSubsets > 0 {
		sum.MeanDiameter = normalizeZero(float64(sumDiam) / float64(sum.ReachablePairSubsets))
	}
	if sumReachPairs > 0 {
		sum.MeanShortestPath = normalizeZero(float64(sumPathLen) / float64(sumReachPairs))
	}
	sum.MeanReachableObserverRoots = normalizeZero(float64(sumReachRoots) / denom)
	sum.MeanServiceableTasks = normalizeZero(float64(sumServTasks) / denom)
	sum.MeanStrandedServiceFraction = normalizeZero(sumStrandedFrac / denom)
	sum.MeanRootlessSurvivorFraction = normalizeZero(sumRootlessFrac / denom)

	sum.Native.MeanSurvivingAggregateCapacity = normalizeZero(natSumAggCap / denom)
	sum.Native.MeanMinCutThroughput = normalizeZero(natSumMinCut / denom)
	sum.Native.MeanMinReachableMaxFlow = normalizeZero(natSumMinReachCut / denom)
	sum.Native.MeanPairwiseMaxFlow = normalizeZero(natSumMeanFlow / denom)
	sum.Native.MeanReachablePairwiseFlow = normalizeZero(natSumMeanReachFlow / denom)
	sum.Native.MeanBottleneckUtilization = normalizeZero(natSumUtil / denom)
	sum.Native.MaxBottleneckUtilization = normalizeZero(natMaxUtil)
	sum.Native.MeanServiceableDemand = normalizeZero(natSumServDem / denom)
	sum.Native.MeanMaxSustainableDemand = normalizeZero(natSumMaxSust / denom)
	sum.Native.MeanCapacityAdmittedTasks = normalizeZero(natSumAdmitted / denom)
	sum.Native.MeanCapacityScaledTaskDemand = normalizeZero(natSumScaled / denom)

	sum.EqualTotal.MeanSurvivingAggregateCapacity = normalizeZero(eqSumAggCap / denom)
	sum.EqualTotal.MeanMinCutThroughput = normalizeZero(eqSumMinCut / denom)
	sum.EqualTotal.MeanMinReachableMaxFlow = normalizeZero(eqSumMinReachCut / denom)
	sum.EqualTotal.MeanPairwiseMaxFlow = normalizeZero(eqSumMeanFlow / denom)
	sum.EqualTotal.MeanReachablePairwiseFlow = normalizeZero(eqSumMeanReachFlow / denom)
	sum.EqualTotal.MeanBottleneckUtilization = normalizeZero(eqSumUtil / denom)
	sum.EqualTotal.MaxBottleneckUtilization = normalizeZero(eqMaxUtil)
	sum.EqualTotal.MeanServiceableDemand = normalizeZero(eqSumServDem / denom)
	sum.EqualTotal.MeanMaxSustainableDemand = normalizeZero(eqSumMaxSust / denom)
	sum.EqualTotal.MeanCapacityAdmittedTasks = normalizeZero(eqSumAdmitted / denom)
	sum.EqualTotal.MeanCapacityScaledTaskDemand = normalizeZero(eqSumScaled / denom)

	return sum
}

func extractWitnesses(t *Topology, subsets []SubsetEvaluation) []DiagnosticWitness {
	var out []DiagnosticWitness
	add := func(label string, ev SubsetEvaluation) {
		out = append(out, DiagnosticWitness{
			Label:                label,
			TopologyKind:         t.kind,
			OfflineMask:          ev.Connectivity.OfflineMask,
			LossCount:            ev.Connectivity.LossCount,
			OfflineSlots:         ev.Connectivity.OfflineSlots,
			SurvivingSlots:       ev.Connectivity.SurvivingSlots,
			ComponentCount:       ev.Connectivity.ComponentCount,
			IsConnected:          ev.Connectivity.IsConnected,
			IsolatedSingletons:   ev.Connectivity.IsolatedSingletons,
			MaxReachableRoots:    ev.Service.MaxReachableObserverRoots,
			ServiceableTaskCount: ev.Service.ServiceableTaskCount,
			ServiceableTaskIDs:   ev.Service.ServiceableTaskIDs,
		})
	}

	// 1. Minimal vertex cut witness from intact topology.
	if len(t.intact.MinVertexCutSet) > 0 {
		if mask, err := MaskForSlots(t.intact.MinVertexCutSet...); err == nil {
			add("min_vertex_cut_witness", subsets[mask])
		}
	}

	// 2. Neighbor-set isolation of vertex 0 (P) — explicitly isolates P by removing
	// all its intact neighbors (5-neighbor cut on Star/Complete, 4-neighbor cut on Octahedron, 2 on Ring).
	if len(t.adjList[0]) > 0 {
		var neighborSlots []spec.SlotID
		for _, nb := range t.adjList[0] {
			neighborSlots = append(neighborSlots, t.slots[nb])
		}
		if mask, err := MaskForSlots(neighborSlots...); err == nil {
			add("vertex_0_neighbors_removed", subsets[mask])
		}
	}

	// 3. Connected graph with zero usable evidence (if any).
	for _, ev := range subsets {
		if ev.Service.ConnectedWithZeroUsableEvidence {
			add("connected_zero_usable_evidence", ev)
			break
		}
	}

	// 4. Partition where local single-observer questions still succeed (if any).
	for _, ev := range subsets {
		if ev.Service.PartitionedWithLocalService {
			add("partitioned_local_service_succeeds", ev)
			break
		}
	}

	// 5. Empty survivor set (mask 63).
	add("empty_survivor_set", subsets[MaskCount-1])

	return out
}

// BuildCatalog builds the full exhaustive 64-subset comparison catalog across
// Star, Ring, Octahedron, and Complete K_6 under cfg.
func BuildCatalog(cfg CapacityConfig) (Catalog, error) {
	if err := cfg.Validate(); err != nil {
		return Catalog{}, err
	}
	topos, err := CanonicalTopologies()
	if err != nil {
		return Catalog{}, err
	}
	tasks := DefaultTaskSuite()
	topoCats := make([]TopologyCatalog, 0, len(topos))
	allOK := true
	totalMasks := 0

	for _, topo := range topos {
		tc, err := EvaluateTopologyCatalog(topo, cfg, tasks)
		if err != nil {
			return Catalog{}, err
		}
		if !tc.All64TraversalsAgreed {
			allOK = false
		}
		totalMasks += len(tc.Subsets)
		topoCats = append(topoCats, tc)
	}

	return Catalog{
		Schema:              SchemaVersion,
		ContractVersion:     spec.ContractVersion,
		Slots:               NeighborhoodSlots(),
		Config:              cfg,
		Tasks:               tasks,
		Topologies:          topoCats,
		All256TraversalsOK:  allOK,
		TotalEvaluatedMasks: totalMasks,
	}, nil
}

// BuildDefaultCatalog constructs the canonical Catalog with DefaultCapacityConfig().
func BuildDefaultCatalog() (Catalog, error) {
	return BuildCatalog(DefaultCapacityConfig())
}
