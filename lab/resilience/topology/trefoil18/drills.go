package trefoil18

import (
	"fmt"
	"slices"
)

// WholeNeighborhoodDrillResult records losing all 6 slots of neighborhood X (0..5)
// on a single topology.
type WholeNeighborhoodDrillResult struct {
	TopologyName             string  `json:"topology_name"`
	TopologyKind             string  `json:"topology_kind"`
	RemovedNeighborhood      string  `json:"removed_neighborhood"`
	RemovedVertices          []int   `json:"removed_vertices"`
	SurvivingCount           int     `json:"surviving_count"`
	Connected                bool    `json:"connected"`
	ComponentCount           int     `json:"component_count"`
	ComponentSizes           []int   `json:"component_sizes"`
	MinSurvivingDegree       int     `json:"min_surviving_degree"`
	MaxSurvivingDegree       int     `json:"max_surviving_degree"`
	SingletonCount           int     `json:"singleton_count"`
	ReachableDistinctSources int     `json:"reachable_distinct_sources"`
	ReachableNeighborhoods   int     `json:"reachable_neighborhoods"`
	ServiceableTasks         int     `json:"serviceable_tasks"`
	StrandedServiceFraction  float64 `json:"stranded_service_fraction"`
	LostWorkloadFraction     float64 `json:"lost_workload_fraction"`
	TraversalCrossValidated  bool    `json:"traversal_cross_validated"`
}

// SharedProviderScenarioResult records a correlated failure where multiple slots
// across X, Y, Z share a common service, model, or camera provider.
type SharedProviderScenarioResult struct {
	ScenarioID               string  `json:"scenario_id"`
	TopologyName             string  `json:"topology_name"`
	SharedDomain             string  `json:"shared_domain"`
	AffectedVertices         []int   `json:"affected_vertices"`
	VerticesRemoved          bool    `json:"vertices_removed"`
	EvidenceOnlyLost         bool    `json:"evidence_only_lost"`
	SurvivingCount           int     `json:"surviving_count"`
	Connected                bool    `json:"connected"`
	ComponentCount           int     `json:"component_count"`
	ComponentSizes           []int   `json:"component_sizes"`
	MinSurvivingDegree       int     `json:"min_surviving_degree"`
	ReachableDistinctSources int     `json:"reachable_distinct_sources"`
	ReachableNeighborhoods   int     `json:"reachable_neighborhoods"`
	ServiceableTasks         int     `json:"serviceable_tasks"`
	StrandedServiceFraction  float64 `json:"stranded_service_fraction"`
	CounterexampleConnNoEvid bool    `json:"counterexample_connected_zero_evidence"`
}

// CoordinatorRegimeResult captures one coordinator or network-partition drill state.
type CoordinatorRegimeResult struct {
	RegimeID                 string  `json:"regime_id"`
	NectereAlive             bool    `json:"nectere_alive"`
	MemoriaAlive             bool    `json:"memoria_alive"`
	LocalPinsValid           bool    `json:"local_pins_valid"`
	RemovedHostSlots         []int   `json:"removed_host_slots,omitempty"`
	PartitionedInterCopy     bool    `json:"partitioned_inter_copy"`
	SurvivingCount           int     `json:"surviving_count"`
	Connected                bool    `json:"connected"`
	ComponentCount           int     `json:"component_count"`
	ComponentSizes           []int   `json:"component_sizes"`
	SharedMutationsSuspended bool    `json:"shared_mutations_suspended"`
	LocalReadsPreserved      bool    `json:"local_reads_preserved"`
	LocalTasksEligible       int     `json:"local_tasks_eligible"`
	LocalTasksSucceeded      int     `json:"local_tasks_succeeded"`
	LocalServiceFraction     float64 `json:"local_service_fraction"`
	FederationTasksSucceeded int     `json:"federation_tasks_succeeded"`
	StrandedServiceFraction  float64 `json:"stranded_service_fraction"`
}

// MacroFailureDrills bundles all three macro-failure drill families required by
// architecture.md and roadmap.md Pkg 07.
type MacroFailureDrills struct {
	WholeNeighborhoodX      []WholeNeighborhoodDrillResult `json:"whole_neighborhood_x"`
	SharedProviderXYZ       []SharedProviderScenarioResult `json:"shared_provider_xyz"`
	DualCoordinatorAndSplit []CoordinatorRegimeResult      `json:"dual_coordinator_and_split"`
}

// RunMacroFailureDrills executes:
//  1. Whole-neighborhood loss (copy X: 0..5) across Trefoil-18, seeded rewires, and Central Hub.
//  2. Shared-provider correlated failure across X/Y/Z, connected-graph-with-zero-usable-evidence
//     counterexamples, and split-camera remediation.
//  3. Single/dual coordinator loss (Nectere + Memoria) and inter-copy partition with local success.
func RunMacroFailureDrills(trefoil *Graph, rewires []*Graph, hub *Graph, capMode CapacityMode) (MacroFailureDrills, error) {
	if err := ValidateGraph(trefoil); err != nil {
		return MacroFailureDrills{}, err
	}
	if err := ValidateGraph(hub); err != nil {
		return MacroFailureDrills{}, err
	}
	if capMode == "" {
		capMode = CapacityNative
	}

	copyX := []int{0, 1, 2, 3, 4, 5}
	targets := make([]*Graph, 0, 2+len(rewires))
	targets = append(targets, trefoil)
	targets = append(targets, rewires...)
	targets = append(targets, hub)

	wholeResults := make([]WholeNeighborhoodDrillResult, 0, len(targets))
	for _, g := range targets {
		if err := ValidateGraph(g); err != nil {
			return MacroFailureDrills{}, err
		}
		rec, err := EvaluateSubsetLoss(g, copyX, capMode)
		if err != nil {
			return MacroFailureDrills{}, err
		}
		wholeResults = append(wholeResults, WholeNeighborhoodDrillResult{
			TopologyName:             g.Name,
			TopologyKind:             g.Kind,
			RemovedNeighborhood:      string(NeighborhoodX),
			RemovedVertices:          slices.Clone(copyX),
			SurvivingCount:           rec.SurvivingCount,
			Connected:                rec.Connected,
			ComponentCount:           rec.ComponentCount,
			ComponentSizes:           rec.ComponentSizes,
			MinSurvivingDegree:       rec.MinSurvivingDegree,
			MaxSurvivingDegree:       rec.MaxSurvivingDegree,
			SingletonCount:           rec.SingletonCount,
			ReachableDistinctSources: rec.ReachableDistinctSources,
			ReachableNeighborhoods:   rec.ReachableNeighborhoods,
			ServiceableTasks:         rec.ServiceableTasks,
			StrandedServiceFraction:  rec.StrandedServiceFraction,
			LostWorkloadFraction:     rec.LostWorkloadFraction,
			TraversalCrossValidated:  rec.TraversalCrossValidated,
		})
	}

	// Drill 2: Shared-provider correlated failures across X, Y, Z.
	// 2A: Shared service domain `svc-xyz-core` hosting P (offset 0) & N (offset 3) in X, Y, Z -> {0,3,6,9,12,15}.
	sharedServiceSlots := []int{0, 3, 6, 9, 12, 15}
	var sharedResults []SharedProviderScenarioResult
	for _, g := range targets {
		rec, err := EvaluateSubsetLoss(g, sharedServiceSlots, capMode)
		if err != nil {
			return MacroFailureDrills{}, err
		}
		sharedResults = append(sharedResults, SharedProviderScenarioResult{
			ScenarioID:               fmt.Sprintf("shared_model_service_%s", g.Name),
			TopologyName:             g.Name,
			SharedDomain:             "svc-xyz-core (P,N across X,Y,Z)",
			AffectedVertices:         slices.Clone(sharedServiceSlots),
			VerticesRemoved:          true,
			SurvivingCount:           rec.SurvivingCount,
			Connected:                rec.Connected,
			ComponentCount:           rec.ComponentCount,
			ComponentSizes:           rec.ComponentSizes,
			MinSurvivingDegree:       rec.MinSurvivingDegree,
			ReachableDistinctSources: rec.ReachableDistinctSources,
			ReachableNeighborhoods:   rec.ReachableNeighborhoods,
			ServiceableTasks:         rec.ServiceableTasks,
			StrandedServiceFraction:  rec.StrandedServiceFraction,
		})
	}

	// 2B: Counterexample (architecture.md line 108 / roadmap.md line 54):
	// All 6 observer slots (P and A across X, Y, Z: {0,1,6,7,12,13}) share one camera ingestion
	// provider; when that single camera provider loses feed, all 18 vertices remain 100% connected
	// (1 component, degree 5), yet usable evidence == 0 and stranded service == 1.0.
	allObservers := []int{0, 1, 6, 7, 12, 13}
	stZeroEvid := HealthyWorkloadState(trefoil)
	for _, v := range allObservers {
		stZeroEvid.UsableSource[v] = false
	}
	invTrefoil, err := ComputeInvariants(trefoil)
	if err != nil {
		return MacroFailureDrills{}, err
	}
	delivZeroEvid, err := SimulateServiceDelivery(trefoil, stZeroEvid, capMode)
	if err != nil {
		return MacroFailureDrills{}, err
	}
	sharedResults = append(sharedResults, SharedProviderScenarioResult{
		ScenarioID:               "connected_zero_usable_evidence_18_nodes",
		TopologyName:             trefoil.Name,
		SharedDomain:             "cam-shared-all (P,A across X,Y,Z feed loss)",
		AffectedVertices:         slices.Clone(allObservers),
		VerticesRemoved:          false,
		EvidenceOnlyLost:         true,
		SurvivingCount:           delivZeroEvid.SurvivingCount,
		Connected:                invTrefoil.Connected,
		ComponentCount:           invTrefoil.ComponentCount,
		ComponentSizes:           invTrefoil.ComponentSizes,
		MinSurvivingDegree:       invTrefoil.MinDegree,
		ReachableDistinctSources: delivZeroEvid.ReachableDistinctSources,
		ReachableNeighborhoods:   delivZeroEvid.ReachableNeighborhoods,
		ServiceableTasks:         delivZeroEvid.ServiceableTasks,
		StrandedServiceFraction:  delivZeroEvid.StrandedServiceFraction,
		CounterexampleConnNoEvid: invTrefoil.Connected && delivZeroEvid.ReachableDistinctSources == 0 && delivZeroEvid.ServiceableTasks == 0,
	})

	// 2C: Hard outage of all 6 observer nodes {0,1,6,7,12,13}: remaining 12 controls form
	// a connected ring of three C4s (1 component) yet have 0 usable evidence!
	recObsOut, err := EvaluateSubsetLoss(trefoil, allObservers, capMode)
	if err != nil {
		return MacroFailureDrills{}, err
	}
	sharedResults = append(sharedResults, SharedProviderScenarioResult{
		ScenarioID:               "connected_zero_usable_evidence_12_controls",
		TopologyName:             trefoil.Name,
		SharedDomain:             "cam-shared-all-hard-outage (P,A nodes removed)",
		AffectedVertices:         slices.Clone(allObservers),
		VerticesRemoved:          true,
		SurvivingCount:           recObsOut.SurvivingCount,
		Connected:                recObsOut.Connected,
		ComponentCount:           recObsOut.ComponentCount,
		ComponentSizes:           recObsOut.ComponentSizes,
		MinSurvivingDegree:       recObsOut.MinSurvivingDegree,
		ReachableDistinctSources: recObsOut.ReachableDistinctSources,
		ReachableNeighborhoods:   recObsOut.ReachableNeighborhoods,
		ServiceableTasks:         recObsOut.ServiceableTasks,
		StrandedServiceFraction:  recObsOut.StrandedServiceFraction,
		CounterexampleConnNoEvid: recObsOut.Connected && recObsOut.ReachableDistinctSources == 0 && recObsOut.ServiceableTasks == 0,
	})

	// 2D: Remediation (architecture.md line 108): split P onto cam-primary {0,6,12}
	// and A onto independent cam-alternate {1,7,13}; failing cam-primary leaves 3 distinct A sources!
	primaryObservers := []int{0, 6, 12}
	stRemediated := HealthyWorkloadState(trefoil)
	for _, v := range primaryObservers {
		stRemediated.UsableSource[v] = false
	}
	delivRemediated, err := SimulateServiceDelivery(trefoil, stRemediated, capMode)
	if err != nil {
		return MacroFailureDrills{}, err
	}
	sharedResults = append(sharedResults, SharedProviderScenarioResult{
		ScenarioID:               "remediated_split_camera_primary_lost",
		TopologyName:             trefoil.Name,
		SharedDomain:             "cam-primary (P across X,Y,Z only; A independent)",
		AffectedVertices:         slices.Clone(primaryObservers),
		VerticesRemoved:          false,
		EvidenceOnlyLost:         true,
		SurvivingCount:           delivRemediated.SurvivingCount,
		Connected:                invTrefoil.Connected,
		ComponentCount:           invTrefoil.ComponentCount,
		ComponentSizes:           invTrefoil.ComponentSizes,
		MinSurvivingDegree:       invTrefoil.MinDegree,
		ReachableDistinctSources: delivRemediated.ReachableDistinctSources,
		ReachableNeighborhoods:   delivRemediated.ReachableNeighborhoods,
		ServiceableTasks:         delivRemediated.ServiceableTasks,
		StrandedServiceFraction:  delivRemediated.StrandedServiceFraction,
	})

	// Drill 3: Coordinator isolation (Nectere, Memoria, dual-coordinator) + inter-copy partition.
	regimes := []struct {
		id          string
		nectere     bool
		memoria     bool
		localPins   bool
		remove      []int
		cutExternal bool
	}{
		{id: "healthy_baseline", nectere: true, memoria: true, localPins: true},
		{id: "nectere_coordinator_lost", nectere: false, memoria: true, localPins: true},
		{id: "memoria_coordinator_lost", nectere: true, memoria: false, localPins: true},
		{id: "dual_coordinator_lost_logical", nectere: false, memoria: false, localPins: true},
		{id: "dual_coordinator_lost_colocated_slots", nectere: false, memoria: false, localPins: true, remove: []int{2, 8}},
		{id: "partitioned_neighborhoods_local_ok", nectere: true, memoria: true, localPins: true, cutExternal: true},
	}

	coordResults := make([]CoordinatorRegimeResult, 0, len(regimes))
	for _, rg := range regimes {
		st := HealthyWorkloadState(trefoil)
		st.NectereAlive = rg.nectere
		st.MemoriaAlive = rg.memoria
		st.LocalPinsValid = rg.localPins
		for _, v := range rg.remove {
			st.Alive[v] = false
			st.UsableSource[v] = false
		}
		if rg.cutExternal {
			st.BlockedEdges = make(map[Edge]bool, TrefoilExternalEdges)
			for _, e := range trefoil.Edges {
				if trefoil.Vertices[e.U].Neighborhood != trefoil.Vertices[e.V].Neighborhood {
					st.BlockedEdges[e] = true
				}
			}
		}

		// Compute effective surviving connectivity respecting BlockedEdges.
		var effAdj [TrefoilVertexCount][]int
		for _, e := range trefoil.Edges {
			if st.Alive[e.U] && st.Alive[e.V] && !st.BlockedEdges[e] {
				effAdj[e.U] = append(effAdj[e.U], e.V)
				effAdj[e.V] = append(effAdj[e.V], e.U)
			}
		}
		trav := traverseBFS(&effAdj, st.Alive)
		deliv, err := SimulateServiceDelivery(trefoil, st, capMode)
		if err != nil {
			return MacroFailureDrills{}, err
		}

		coordResults = append(coordResults, CoordinatorRegimeResult{
			RegimeID:                 rg.id,
			NectereAlive:             rg.nectere,
			MemoriaAlive:             rg.memoria,
			LocalPinsValid:           rg.localPins,
			RemovedHostSlots:         slices.Clone(rg.remove),
			PartitionedInterCopy:     rg.cutExternal,
			SurvivingCount:           trav.SurvivingCount,
			Connected:                trav.Connected,
			ComponentCount:           trav.ComponentCount,
			ComponentSizes:           trav.ComponentSizes,
			SharedMutationsSuspended: deliv.SharedMutationsSuspended,
			LocalReadsPreserved:      deliv.LocalReadsPreserved,
			LocalTasksEligible:       deliv.LocalTasksEligible,
			LocalTasksSucceeded:      deliv.LocalTasksSucceeded,
			LocalServiceFraction:     deliv.LocalServiceFraction,
			FederationTasksSucceeded: deliv.FederationTasksSucceeded,
			StrandedServiceFraction:  deliv.StrandedServiceFraction,
		})
	}

	return MacroFailureDrills{
		WholeNeighborhoodX:      wholeResults,
		SharedProviderXYZ:       sharedResults,
		DualCoordinatorAndSplit: coordResults,
	}, nil
}
