package trefoil18

import (
	"fmt"
	"slices"
)

// SubsetLossRecord captures exact connectivity, traversal cross-validation,
// surviving degree/betweenness load, reachable sources, and stranding for one
// removed vertex subset S of size k in 0..4 (or arbitrary cut set).
type SubsetLossRecord struct {
	LossCount                int     `json:"loss_count"`
	Removed                  []int   `json:"removed"`
	SurvivingCount           int     `json:"surviving_count"`
	Connected                bool    `json:"connected"`
	ComponentCount           int     `json:"component_count"`
	ComponentSizes           []int   `json:"component_sizes"`
	MinSurvivingDegree       int     `json:"min_surviving_degree"`
	MaxSurvivingDegree       int     `json:"max_surviving_degree"`
	MaxDegreeVertex          int     `json:"max_degree_vertex"`
	MaxBetweennessVertex     int     `json:"max_betweenness_vertex"`
	MaxBetweennessLoad       float64 `json:"max_betweenness_load"`
	SingletonCount           int     `json:"singleton_count"`
	BridgeCount              int     `json:"bridge_count"`
	ReachableDistinctSources int     `json:"reachable_distinct_sources"`
	ReachableNeighborhoods   int     `json:"reachable_neighborhoods"`
	ServiceableTasks         int     `json:"serviceable_tasks"`
	EligibleSurvivingTasks   int     `json:"eligible_surviving_tasks"`
	StrandedServiceFraction  float64 `json:"stranded_service_fraction"`
	LostWorkloadFraction     float64 `json:"lost_workload_fraction"`
	MaxLinkUtilization       float64 `json:"max_link_utilization"`
	MaxNodeQueueUtilization  float64 `json:"max_node_queue_utilization"`
	TraversalCrossValidated  bool    `json:"traversal_cross_validated"`
}

// LossSizeStats aggregates exhaustive loss statistics for a fixed loss size k.
type LossSizeStats struct {
	K                            int     `json:"k"`
	SubsetCount                  int     `json:"subset_count"`
	ConnectedCount               int     `json:"connected_count"`
	DisconnectedCount            int     `json:"disconnected_count"`
	ConnectedRate                float64 `json:"connected_rate"`
	WorstMinSurvivingDegree      int     `json:"worst_min_surviving_degree"`
	MeanMinSurvivingDegree       float64 `json:"mean_min_surviving_degree"`
	WorstStrandedServiceFraction float64 `json:"worst_stranded_service_fraction"`
	MeanStrandedServiceFraction  float64 `json:"mean_stranded_service_fraction"`
	WorstLostWorkloadFraction    float64 `json:"worst_lost_workload_fraction"`
	MeanLostWorkloadFraction     float64 `json:"mean_lost_workload_fraction"`
	MinReachableSources          int     `json:"min_reachable_sources"`
	MinReachableNeighborhoods    int     `json:"min_reachable_neighborhoods"`
	PeakSurvivingDegree          int     `json:"peak_surviving_degree"`
	PeakDegreeVertex             int     `json:"peak_degree_vertex"`
	PeakBetweennessLoad          float64 `json:"peak_betweenness_load"`
	PeakBetweennessVertex        int     `json:"peak_betweenness_vertex"`
	TotalSingletonsAcrossSubsets int     `json:"total_singletons_across_subsets"`
	MaxBridgesInAnySubset        int     `json:"max_bridges_in_any_subset"`
	WorstCaseRemoved             []int   `json:"worst_case_removed"`
}

// LossCatalog holds the complete 4,048-state (healthy k=0 + 4,047 nonempty k=1..4)
// exhaustive loss catalog and derived vertex-connectivity proof for one graph.
type LossCatalog struct {
	GraphName                 string             `json:"graph_name"`
	GraphKind                 string             `json:"graph_kind"`
	GraphDigest               string             `json:"graph_digest"`
	CapacityMode              CapacityMode       `json:"capacity_mode"`
	TotalStates               int                `json:"total_states"`
	NonEmptySubsets           int                `json:"non_empty_subsets"`
	CrossValidationMismatches int                `json:"cross_validation_mismatches"`
	AllThrough4Connected      bool               `json:"all_through_4_connected"`
	ExactConnectivityKappa    int                `json:"exact_connectivity_kappa"`
	VerifiedLowerBoundKappa   int                `json:"verified_lower_bound_kappa"`
	MinimalCutWitness         []int              `json:"minimal_cut_witness"`
	ByK                       [5]LossSizeStats   `json:"by_k"`
	Subsets                   []SubsetLossRecord `json:"-"`
}

// NeighborCutDemo records an explicit vertex-cut experiment removing all
// neighbors N(v) of target vertex v.
type NeighborCutDemo struct {
	TargetVertex            int      `json:"target_vertex"`
	TargetLabel             string   `json:"target_label"`
	RemovedNeighbors        []int    `json:"removed_neighbors"`
	RemovedLabels           []string `json:"removed_labels"`
	CutSize                 int      `json:"cut_size"`
	SurvivingCount          int      `json:"surviving_count"`
	OtherSurvivingCount     int      `json:"other_surviving_count"`
	Connected               bool     `json:"connected"`
	ComponentCount          int      `json:"component_count"`
	ComponentSizes          []int    `json:"component_sizes"`
	TargetSurvivingDegree   int      `json:"target_surviving_degree"`
	TargetIsSingleton       bool     `json:"target_is_singleton"`
	Remaining12Connected    bool     `json:"remaining_12_connected"`
	StrandedServiceFraction float64  `json:"stranded_service_fraction"`
	TraversalCrossValidated bool     `json:"traversal_cross_validated"`
}

// FiveNeighborCutSweep collects the primary 5-neighbor cut demonstration (N(0))
// and sweeps all 18 vertices' N(v) on the proposed Trefoil.
type FiveNeighborCutSweep struct {
	GraphName          string            `json:"graph_name"`
	PrimaryCut         NeighborCutDemo   `json:"primary_cut"`
	All18VerticesCuts  []NeighborCutDemo `json:"all_18_vertices_cuts"`
	All18AreIsolating5 bool              `json:"all_18_are_isolating_5_cuts"`
	All18LeaveRestConn bool              `json:"all_18_leave_remaining_12_connected"`
	ProvenKappa        int               `json:"proven_kappa"`
}

// EvaluateSubsetLoss evaluates one specific removed vertex subset on g, cross-validating
// BFS, DFS, and Union-Find traversals and computing degree, Brandes betweenness,
// bridges, reachable sources, and capacity-limited service delivery.
func EvaluateSubsetLoss(g *Graph, removed []int, capMode CapacityMode) (SubsetLossRecord, error) {
	if err := ValidateGraph(g); err != nil {
		return SubsetLossRecord{}, err
	}
	var alive [TrefoilVertexCount]bool
	for i := range TrefoilVertexCount {
		alive[i] = true
	}
	normRemoved := make([]int, 0, len(removed))
	var seen [TrefoilVertexCount]bool
	for _, v := range removed {
		if v < 0 || v >= TrefoilVertexCount {
			return SubsetLossRecord{}, fmt.Errorf("%w: removed vertex %d out of range", ErrInvalidConfig, v)
		}
		if seen[v] {
			return SubsetLossRecord{}, fmt.Errorf("%w: duplicate removed vertex %d", ErrInvalidConfig, v)
		}
		seen[v] = true
		alive[v] = false
		normRemoved = append(normRemoved, v)
	}
	slices.Sort(normRemoved)

	trav, err := CrossValidateTraversals(&g.adj, g.Edges, alive)
	if err != nil {
		return SubsetLossRecord{}, err
	}

	minDeg := TrefoilVertexCount
	maxDeg := 0
	maxDegV := -1
	singletons := 0
	for v := range TrefoilVertexCount {
		if !alive[v] {
			continue
		}
		d := 0
		for _, w := range g.adj[v] {
			if alive[w] {
				d++
			}
		}
		if d == 0 {
			singletons++
		}
		if d < minDeg {
			minDeg = d
		}
		if d > maxDeg || maxDegV == -1 {
			maxDeg = d
			maxDegV = v
		}
	}
	if trav.SurvivingCount == 0 {
		minDeg = 0
	}

	bet := computeBrandesBetweenness(&g.adj, alive)
	maxBetV := -1
	maxBetLoad := -1.0
	for v := range TrefoilVertexCount {
		if !alive[v] {
			continue
		}
		if bet[v] > maxBetLoad || maxBetV == -1 {
			maxBetLoad = bet[v]
			maxBetV = v
		}
	}
	if maxBetV == -1 {
		maxBetLoad = 0
	}

	bridges, _ := computeBridgesAndArticulation(&g.adj, alive)

	st := HealthyWorkloadState(g)
	for _, v := range normRemoved {
		st.Alive[v] = false
		st.UsableSource[v] = false
	}
	deliv, err := SimulateServiceDelivery(g, st, capMode)
	if err != nil {
		return SubsetLossRecord{}, err
	}

	return SubsetLossRecord{
		LossCount:                len(normRemoved),
		Removed:                  normRemoved,
		SurvivingCount:           trav.SurvivingCount,
		Connected:                trav.Connected,
		ComponentCount:           trav.ComponentCount,
		ComponentSizes:           slices.Clone(trav.ComponentSizes),
		MinSurvivingDegree:       minDeg,
		MaxSurvivingDegree:       maxDeg,
		MaxDegreeVertex:          maxDegV,
		MaxBetweennessVertex:     maxBetV,
		MaxBetweennessLoad:       maxBetLoad,
		SingletonCount:           singletons,
		BridgeCount:              bridges,
		ReachableDistinctSources: deliv.ReachableDistinctSources,
		ReachableNeighborhoods:   deliv.ReachableNeighborhoods,
		ServiceableTasks:         deliv.ServiceableTasks,
		EligibleSurvivingTasks:   deliv.EligibleSurvivingTasks,
		StrandedServiceFraction:  deliv.StrandedServiceFraction,
		LostWorkloadFraction:     deliv.LostWorkloadFraction,
		MaxLinkUtilization:       deliv.MaxLinkUtilization,
		MaxNodeQueueUtilization:  deliv.MaxNodeQueueUtilization,
		TraversalCrossValidated:  true,
	}, nil
}

// RunExhaustiveLossCatalog enumerates the healthy case (k=0) and all 4,047
// nonempty subsets through 4 vertex losses (k=1..4; total 4,048 states),
// cross-validates connectivity via BFS, DFS, and Union-Find on every state,
// and computes exact connectivity / verified lower bound and per-k summaries.
func RunExhaustiveLossCatalog(g *Graph, capMode CapacityMode) (*LossCatalog, error) {
	if err := ValidateGraph(g); err != nil {
		return nil, err
	}
	if capMode == "" {
		capMode = CapacityNative
	}

	records := make([]SubsetLossRecord, 0, ExpectedTotalStates4)
	var byK [5]LossSizeStats
	for k := range 5 {
		byK[k] = LossSizeStats{
			K:                         k,
			WorstMinSurvivingDegree:   TrefoilVertexCount,
			MinReachableSources:       TrefoilVertexCount,
			MinReachableNeighborhoods: NeighborhoodCount,
			PeakDegreeVertex:          -1,
			PeakBetweennessVertex:     -1,
		}
	}

	type accK struct {
		sumMinDeg   int
		sumStranded float64
		sumLost     float64
		worstScore  float64
	}
	var accs [5]accK

	mismatches := 0
	var cur [MaxLossSize]int
	var emit func(k, start, depth int) error
	emit = func(k, start, depth int) error {
		if depth == k {
			rec, err := EvaluateSubsetLoss(g, cur[:k], capMode)
			if err != nil {
				mismatches++
				return err
			}
			records = append(records, rec)

			st := &byK[k]
			ac := &accs[k]
			st.SubsetCount++
			if rec.Connected {
				st.ConnectedCount++
			} else {
				st.DisconnectedCount++
			}
			if rec.MinSurvivingDegree < st.WorstMinSurvivingDegree {
				st.WorstMinSurvivingDegree = rec.MinSurvivingDegree
			}
			ac.sumMinDeg += rec.MinSurvivingDegree
			if rec.StrandedServiceFraction > st.WorstStrandedServiceFraction {
				st.WorstStrandedServiceFraction = rec.StrandedServiceFraction
			}
			ac.sumStranded += rec.StrandedServiceFraction
			if rec.LostWorkloadFraction > st.WorstLostWorkloadFraction {
				st.WorstLostWorkloadFraction = rec.LostWorkloadFraction
			}
			ac.sumLost += rec.LostWorkloadFraction
			if rec.ReachableDistinctSources < st.MinReachableSources {
				st.MinReachableSources = rec.ReachableDistinctSources
			}
			if rec.ReachableNeighborhoods < st.MinReachableNeighborhoods {
				st.MinReachableNeighborhoods = rec.ReachableNeighborhoods
			}
			if rec.MaxSurvivingDegree > st.PeakSurvivingDegree || st.PeakDegreeVertex == -1 {
				st.PeakSurvivingDegree = rec.MaxSurvivingDegree
				st.PeakDegreeVertex = rec.MaxDegreeVertex
			}
			if rec.MaxBetweennessLoad > st.PeakBetweennessLoad || st.PeakBetweennessVertex == -1 {
				st.PeakBetweennessLoad = rec.MaxBetweennessLoad
				st.PeakBetweennessVertex = rec.MaxBetweennessVertex
			}
			st.TotalSingletonsAcrossSubsets += rec.SingletonCount
			if rec.BridgeCount > st.MaxBridgesInAnySubset {
				st.MaxBridgesInAnySubset = rec.BridgeCount
			}
			// Score worst case: prioritize disconnectedness, then stranding, then min degree deficit.
			score := rec.StrandedServiceFraction*100.0 + float64(rec.ComponentCount-1)*1000.0 + float64(TrefoilVertexCount-rec.MinSurvivingDegree)
			if !rec.Connected {
				score += 10000.0
			}
			if len(st.WorstCaseRemoved) == 0 && k > 0 || score > ac.worstScore {
				ac.worstScore = score
				st.WorstCaseRemoved = slices.Clone(rec.Removed)
			}
			return nil
		}
		limit := TrefoilVertexCount - (k - depth)
		for v := start; v <= limit; v++ {
			cur[depth] = v
			if err := emit(k, v+1, depth+1); err != nil {
				return err
			}
		}
		return nil
	}

	for k := 0; k <= MaxLossSize; k++ {
		if err := emit(k, 0, 0); err != nil {
			return nil, err
		}
	}

	allThrough4Connected := true
	verifiedLowerBound := 5
	for k := 0; k <= MaxLossSize; k++ {
		st := &byK[k]
		ac := accs[k]
		if st.SubsetCount > 0 {
			st.ConnectedRate = float64(st.ConnectedCount) / float64(st.SubsetCount)
			st.MeanMinSurvivingDegree = float64(ac.sumMinDeg) / float64(st.SubsetCount)
			st.MeanStrandedServiceFraction = ac.sumStranded / float64(st.SubsetCount)
			st.MeanLostWorkloadFraction = ac.sumLost / float64(st.SubsetCount)
		}
		if st.DisconnectedCount > 0 {
			allThrough4Connected = false
			if k < verifiedLowerBound {
				verifiedLowerBound = k
			}
		}
	}

	exactKappa, minCut := ComputeExactVertexConnectivity(g)
	if !allThrough4Connected && verifiedLowerBound != exactKappa {
		return nil, fmt.Errorf("%w: exhaustive cut size %d != exact kappa %d", ErrTraversalMismatch, verifiedLowerBound, exactKappa)
	}

	return &LossCatalog{
		GraphName:                 g.Name,
		GraphKind:                 g.Kind,
		GraphDigest:               g.Digest,
		CapacityMode:              capMode,
		TotalStates:               len(records),
		NonEmptySubsets:           len(records) - 1,
		CrossValidationMismatches: mismatches,
		AllThrough4Connected:      allThrough4Connected,
		ExactConnectivityKappa:    exactKappa,
		VerifiedLowerBoundKappa:   verifiedLowerBound,
		MinimalCutWitness:         minCut,
		ByK:                       byK,
		Subsets:                   records,
	}, nil
}

// DemonstrateFiveNeighborCuts removes N(v) for each vertex v in g (starting with
// target v=0 and sweeping all 18 vertices) to produce concrete isolating cuts.
func DemonstrateFiveNeighborCuts(g *Graph, capMode CapacityMode) (FiveNeighborCutSweep, error) {
	if err := ValidateGraph(g); err != nil {
		return FiveNeighborCutSweep{}, err
	}
	if capMode == "" {
		capMode = CapacityNative
	}

	cuts := make([]NeighborCutDemo, TrefoilVertexCount)
	allIsolating5 := true
	allLeave12Conn := true

	for v := range TrefoilVertexCount {
		neighbors := slices.Clone(g.adj[v])
		slices.Sort(neighbors)
		rec, err := EvaluateSubsetLoss(g, neighbors, capMode)
		if err != nil {
			return FiveNeighborCutSweep{}, err
		}

		// Also verify whether the remaining 12 vertices (excluding v and N(v)) form 1 connected component.
		var aliveRest [TrefoilVertexCount]bool
		for i := range TrefoilVertexCount {
			aliveRest[i] = true
		}
		aliveRest[v] = false
		for _, nb := range neighbors {
			aliveRest[nb] = false
		}
		restTrav, err := CrossValidateTraversals(&g.adj, g.Edges, aliveRest)
		if err != nil {
			return FiveNeighborCutSweep{}, err
		}

		removedLabels := make([]string, len(neighbors))
		for i, nb := range neighbors {
			removedLabels[i] = g.Vertices[nb].Label
		}

		// Compute exact surviving degree of v itself.
		var aliveWithV [TrefoilVertexCount]bool
		for i := range TrefoilVertexCount {
			aliveWithV[i] = true
		}
		for _, nb := range neighbors {
			aliveWithV[nb] = false
		}
		vDeg := 0
		for _, w := range g.adj[v] {
			if aliveWithV[w] {
				vDeg++
			}
		}

		isSingleton := vDeg == 0 && !rec.Connected && slices.Contains(rec.ComponentSizes, 1)
		if len(neighbors) != TrefoilDegree || !isSingleton {
			allIsolating5 = false
		}
		if !(restTrav.SurvivingCount == 12 && restTrav.Connected) {
			allLeave12Conn = false
		}

		cuts[v] = NeighborCutDemo{
			TargetVertex:            v,
			TargetLabel:             g.Vertices[v].Label,
			RemovedNeighbors:        neighbors,
			RemovedLabels:           removedLabels,
			CutSize:                 len(neighbors),
			SurvivingCount:          rec.SurvivingCount,
			OtherSurvivingCount:     restTrav.SurvivingCount,
			Connected:               rec.Connected,
			ComponentCount:          rec.ComponentCount,
			ComponentSizes:          rec.ComponentSizes,
			TargetSurvivingDegree:   vDeg,
			TargetIsSingleton:       isSingleton,
			Remaining12Connected:    restTrav.SurvivingCount == 12 && restTrav.Connected,
			StrandedServiceFraction: rec.StrandedServiceFraction,
			TraversalCrossValidated: rec.TraversalCrossValidated,
		}
	}

	kappa, _ := ComputeExactVertexConnectivity(g)
	return FiveNeighborCutSweep{
		GraphName:          g.Name,
		PrimaryCut:         cuts[0],
		All18VerticesCuts:  cuts,
		All18AreIsolating5: allIsolating5,
		All18LeaveRestConn: allLeave12Conn,
		ProvenKappa:        kappa,
	}, nil
}
