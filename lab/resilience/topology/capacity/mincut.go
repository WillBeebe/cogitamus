package capacity

import (
	"fmt"
	"slices"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// MinimalCutInput configures capability minimal-cut discovery over a topology.
type MinimalCutInput struct {
	Topology              TopologySpec        `json:"topology"`
	TargetReaderNode      string              `json:"target_reader_node,omitempty"`
	ScopeBaseCutsToReader bool                `json:"scope_base_cuts_to_reader,omitempty"`
	Probes                []ProbeSpec         `json:"probes,omitempty"`
	Packets               []PacketSpec        `json:"packets,omitempty"`
	LocalSnapshots        map[string][]string `json:"local_snapshots,omitempty"`
	RequiredAuthorities   []string            `json:"required_authorities,omitempty"`
	MaxVertexSearchK      int                 `json:"max_vertex_search_k,omitempty"`
}

// CapabilityMinimalCut records the smallest failure set (minimal cut) that makes
// a required capability (or supported answer by the deadline) unavailable.
type CapabilityMinimalCut struct {
	Capability             Capability `json:"capability"`
	MinimalCutSize         int        `json:"minimal_cut_size"`
	MinimalCutUnits        []string   `json:"minimal_cut_units"`
	FailureLayer           string     `json:"failure_layer"`
	VertexCutSize          int        `json:"vertex_cut_size"`
	VertexCutUnits         []string   `json:"vertex_cut_units,omitempty"`
	DependencyCutSize      int        `json:"dependency_cut_size"`
	DependencyCutUnits     []string   `json:"dependency_cut_units,omitempty"`
	VerifiedMinimal        bool       `json:"verified_minimal"`
	GraphRemainsConnected  bool       `json:"graph_remains_connected"`
	SurvivingVerticesAtCut int        `json:"surviving_vertices_at_cut"`
	SurvivingLinksAtCut    int        `json:"surviving_links_at_cut"`
}

// FindCapabilityMinimalCuts computes the smallest failure set (minimal cut)
// disabling each required capability (P, A, D, N, L, C, Resolver, MemoryReplica,
// Authority) AND CapSupportedAnswer ("a supported answer by the deadline").
// It searches both vertex-failure and physical-dependency-failure spaces in
// strictly increasing cardinality to prove minimality.
func FindCapabilityMinimalCuts(in MinimalCutInput) ([]CapabilityMinimalCut, error) {
	if err := in.Topology.Validate(); err != nil {
		return nil, err
	}
	if in.MaxVertexSearchK < 0 {
		return nil, fmt.Errorf("%w: max_vertex_search_k=%d must be >= 0", ErrInvalidConfig, in.MaxVertexSearchK)
	}
	if _, err := validatePacketsAndProbes(in.Packets, in.Probes); err != nil {
		return nil, err
	}
	maxK := in.MaxVertexSearchK
	if maxK == 0 {
		maxK = 5
	}

	vertexIDs := make([]string, len(in.Topology.Vertices))
	for i, v := range in.Topology.Vertices {
		vertexIDs[i] = v.ID
	}
	slices.Sort(vertexIDs)

	depIDs := make([]string, len(in.Topology.Dependencies))
	for i, d := range in.Topology.Dependencies {
		depIDs[i] = d.ID
	}
	slices.Sort(depIDs)

	vertexMap := make(map[string]VertexSpec, len(in.Topology.Vertices))
	for _, v := range in.Topology.Vertices {
		vertexMap[v.ID] = v
	}
	if in.TargetReaderNode != "" {
		if !spec.IsValidID(in.TargetReaderNode) {
			return nil, fmt.Errorf("%w: invalid target_reader_node %q", ErrInvalidConfig, in.TargetReaderNode)
		}
		if _, ok := vertexMap[in.TargetReaderNode]; !ok {
			return nil, fmt.Errorf("%w: unknown target_reader_node %q", ErrInvalidConfig, in.TargetReaderNode)
		}
	}

	// Precompute candidate check for base capability availability.
	isBaseCapCut := func(capName Capability, offV, offD []string) bool {
		return !isBaseCapabilityAvailable(in, vertexMap, capName, offV, offD)
	}

	// Predicate for CapSupportedAnswer: true when 0 answerable probes succeed by deadline.
	isSupportedAnswerCut := func(offV, offD []string) (bool, error) {
		if len(in.Probes) == 0 {
			return !allBaseCapsAvailable(in, vertexMap, offV, offD), nil
		}
		// Fast structural check before running full simulation.
		if !fastCanDeliverSupportedAnswer(in, vertexMap, offV, offD) {
			return true, nil
		}
		if len(in.Packets) == 0 {
			return false, nil
		}
		if len(offV) == 0 && len(offD) > 0 {
			simRes, err := SimulateDelivery(SimulationInput{
				EpisodeID:      "ep-mincut-dep",
				Topology:       in.Topology,
				Faults:         FaultScenario{Name: "mincut-dep", OfflineDependencies: offD},
				Packets:        in.Packets,
				Probes:         in.Probes,
				LocalSnapshots: in.LocalSnapshots,
				MaxTicks:       0,
			})
			if err != nil {
				return false, err
			}
			return simRes.SucceededProbes == 0, nil
		}
		// For small k <= 2 on <= 18 nodes, also run full simulation to catch congestion-induced deadline misses.
		if len(offV) <= 2 && len(in.Packets) > 0 {
			simRes, err := SimulateDelivery(SimulationInput{
				EpisodeID:      "ep-mincut-vtx",
				Topology:       in.Topology,
				Faults:         FaultScenario{Name: "mincut-vtx", OfflineVertices: offV, OfflineDependencies: offD},
				Packets:        in.Packets,
				Probes:         in.Probes,
				LocalSnapshots: in.LocalSnapshots,
				MaxTicks:       0,
			})
			if err != nil {
				return false, err
			}
			return simRes.SucceededProbes == 0, nil
		}
		return false, nil
	}

	results := make([]CapabilityMinimalCut, 0, len(allCapabilities))
	for _, capName := range allCapabilities {
		var depCut []string
		var vtxCut []string
		var err error

		if capName == CapSupportedAnswer {
			relevantDeps := relevantSupportedAnswerDeps(in, vertexMap, depIDs)
			if len(relevantDeps) > 0 {
				allCut, err := isSupportedAnswerCut(nil, relevantDeps)
				if err != nil {
					return nil, err
				}
				if allCut {
					depSearchCap := len(relevantDeps)
					if depSearchCap > 6 {
						depSearchCap = min(depSearchCap, 4)
					}
					depCut, err = searchMinSubset(relevantDeps, depSearchCap, func(sub []string) (bool, error) {
						if len(sub) > 2 && len(relevantDeps) > 8 && len(in.Packets) > 0 {
							return !fastCanDeliverSupportedAnswer(in, vertexMap, nil, sub), nil
						}
						return isSupportedAnswerCut(nil, sub)
					})
					if err != nil {
						return nil, err
					}
				}
			}
			vtxCut, err = searchVertexCutForSupportedAnswer(in, vertexMap, vertexIDs, maxK, isSupportedAnswerCut)
			if err != nil {
				return nil, err
			}
		} else {
			if len(depIDs) > 0 && isBaseCapCut(capName, nil, depIDs) {
				depCut, err = searchMinSubset(depIDs, len(depIDs), func(sub []string) (bool, error) {
					return isBaseCapCut(capName, nil, sub), nil
				})
				if err != nil {
					return nil, err
				}
			}
			vtxCut, err = searchVertexCutForBaseCap(in, vertexMap, vertexIDs, capName, maxK)
			if err != nil {
				return nil, err
			}
		}

		// Pick smallest overall cut across physical dependency and vertex failure layers.
		bestUnits := []string{}
		bestLayer := "none"
		bestSize := 0
		var offV, offD []string
		if len(depCut) > 0 && (len(vtxCut) == 0 || len(depCut) <= len(vtxCut)) {
			bestUnits = depCut
			bestLayer = "physical_dependency"
			bestSize = len(depCut)
			offD = depCut
		} else if len(vtxCut) > 0 {
			bestUnits = vtxCut
			bestLayer = "vertex"
			bestSize = len(vtxCut)
			offV = vtxCut
		}

		// Verify strict minimality: removing any single unit restores availability.
		verifiedMinimal := bestSize > 0
		if verifiedMinimal {
			for i := range bestUnits {
				proper := make([]string, 0, len(bestUnits)-1)
				proper = append(proper, bestUnits[:i]...)
				proper = append(proper, bestUnits[i+1:]...)
				var stillCut bool
				if bestLayer == "physical_dependency" {
					if capName == CapSupportedAnswer {
						stillCut, err = isSupportedAnswerCut(nil, proper)
						if err != nil {
							return nil, err
						}
					} else {
						stillCut = isBaseCapCut(capName, nil, proper)
					}
				} else {
					if capName == CapSupportedAnswer {
						stillCut, err = isSupportedAnswerCut(proper, nil)
						if err != nil {
							return nil, err
						}
					} else {
						stillCut = isBaseCapCut(capName, proper, nil)
					}
				}
				if stillCut {
					verifiedMinimal = false
					break
				}
			}
		}

		connAtCut, err := AnalyzeConnectivity(in.Topology, offV, offD, nil)
		if err != nil {
			return nil, err
		}

		results = append(results, CapabilityMinimalCut{
			Capability:             capName,
			MinimalCutSize:         bestSize,
			MinimalCutUnits:        bestUnits,
			FailureLayer:           bestLayer,
			VertexCutSize:          len(vtxCut),
			VertexCutUnits:         vtxCut,
			DependencyCutSize:      len(depCut),
			DependencyCutUnits:     depCut,
			VerifiedMinimal:        verifiedMinimal,
			GraphRemainsConnected:  connAtCut.Connected,
			SurvivingVerticesAtCut: connAtCut.SurvivingVertices,
			SurvivingLinksAtCut:    connAtCut.SurvivingLinks,
		})
	}
	return results, nil
}

func fastComponentMap(topo TopologySpec, vertexMap map[string]VertexSpec, offVSet, offDSet map[string]bool) map[string]int {
	alive := make(map[string]bool, len(topo.Vertices))
	for _, v := range topo.Vertices {
		if !v.Offline && !offVSet[v.ID] && !anyInSet(v.Dependencies, offDSet) {
			alive[v.ID] = true
		}
	}
	adj := make(map[string][]string, len(alive))
	for _, l := range topo.Links {
		if !alive[l.From] || !alive[l.To] {
			continue
		}
		adj[l.From] = append(adj[l.From], l.To)
		adj[l.To] = append(adj[l.To], l.From)
	}
	compOf := make(map[string]int, len(alive))
	compIdx := 0
	for _, v := range topo.Vertices {
		if !alive[v.ID] {
			continue
		}
		if _, seen := compOf[v.ID]; seen {
			continue
		}
		queue := []string{v.ID}
		compOf[v.ID] = compIdx
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, nb := range adj[cur] {
				if _, seen := compOf[nb]; !seen {
					compOf[nb] = compIdx
					queue = append(queue, nb)
				}
			}
		}
		compIdx++
	}
	return compOf
}

func isBaseCapabilityAvailable(
	in MinimalCutInput,
	vertexMap map[string]VertexSpec,
	capName Capability,
	offV, offD []string,
) bool {
	offVSet := toBoolSet(offV)
	offDSet := toBoolSet(offD)
	hasReader := in.ScopeBaseCutsToReader && in.TargetReaderNode != ""
	var compOf map[string]int
	var readerComp int
	if hasReader {
		compOf = fastComponentMap(in.Topology, vertexMap, offVSet, offDSet)
		var ok bool
		readerComp, ok = compOf[in.TargetReaderNode]
		if !ok {
			return false
		}
	}

	for _, v := range in.Topology.Vertices {
		if v.Offline || offVSet[v.ID] || anyInSet(v.Dependencies, offDSet) {
			continue
		}
		if !v.HasCapability(capName) || anyInSet(v.CapabilityDeps[capName], offDSet) {
			continue
		}
		if hasReader && compOf[v.ID] != readerComp {
			continue
		}
		if capName == CapAuthority && len(in.RequiredAuthorities) > 0 {
			okAll := true
			for _, a := range in.RequiredAuthorities {
				if !slices.Contains(v.AuthorityScopes, a) && !slices.Contains(v.AuthorityScopes, "global") {
					okAll = false
					break
				}
			}
			if !okAll {
				continue
			}
		}
		return true
	}
	return false
}

func allBaseCapsAvailable(in MinimalCutInput, vertexMap map[string]VertexSpec, offV, offD []string) bool {
	for _, c := range baseCapabilities {
		if !isBaseCapabilityAvailable(in, vertexMap, c, offV, offD) {
			return false
		}
	}
	return true
}

func minPacketArrivalTick(p PacketSpec, path []*dirLink) (int64, bool) {
	arrival := p.CreatedTick
	for _, dl := range path {
		if p.SizeBytes > dl.queueCap {
			return 0, false
		}
		txTicks := int64((p.SizeBytes + dl.bw - 1) / dl.bw)
		arrival += (txTicks - 1) + int64(dl.lat)
	}
	return arrival, true
}

func fastCanDeliverSupportedAnswer(
	in MinimalCutInput,
	vertexMap map[string]VertexSpec,
	offV, offD []string,
) bool {
	offVSet := toBoolSet(offV)
	offDSet := toBoolSet(offD)
	compOf := fastComponentMap(in.Topology, vertexMap, offVSet, offDSet)
	if len(compOf) == 0 {
		return false
	}

	// Build shortest-hop latency map for alive evidence/replica/control packets.
	adj := make(map[string][]*dirLink)
	for _, l := range in.Topology.Links {
		if _, alive := compOf[l.From]; !alive {
			continue
		}
		if _, alive := compOf[l.To]; !alive {
			continue
		}
		plane := l.Plane
		if plane == "" {
			plane = PlaneShared
		}
		fwd := &dirLink{linkID: l.ID, from: l.From, to: l.To, bw: l.BandwidthBytesPerTick, lat: l.LatencyTicks, queueCap: l.QueueCapacityBytes, plane: plane}
		adj[l.From] = append(adj[l.From], fwd)
		if l.Bidirectional {
			rev := &dirLink{linkID: l.ID, from: l.To, to: l.From, bw: l.BandwidthBytesPerTick, lat: l.LatencyTicks, queueCap: l.QueueCapacityBytes, plane: plane}
			adj[l.To] = append(adj[l.To], rev)
		}
	}
	for node := range adj {
		slices.SortFunc(adj[node], func(a, b *dirLink) int {
			if a.to != b.to {
				return strings.Compare(a.to, b.to)
			}
			return strings.Compare(a.linkID, b.linkID)
		})
	}

	packetMinArrival := func(p PacketSpec) (int64, bool) {
		if _, okSrc := compOf[p.SourceNode]; !okSrc {
			return 0, false
		}
		if _, okDst := compOf[p.DestNode]; !okDst {
			return 0, false
		}
		srcV := vertexMap[p.SourceNode]
		if !sourceCapabilityHealthy(srcV, nil, p, offDSet) {
			return 0, false
		}
		if p.SourceNode == p.DestNode {
			return p.CreatedTick, true
		}
		if compOf[p.SourceNode] != compOf[p.DestNode] {
			return 0, false
		}
		path, _, found := findShortestPlanePath(p.SourceNode, p.DestNode, p.Kind, adj)
		if !found {
			return 0, false
		}
		return minPacketArrivalTick(p, path)
	}

	for _, pr := range in.Probes {
		if !pr.AnswerableIntact || pr.DeadlineTick <= 0 || len(pr.AcceptableSupportSets) == 0 {
			continue
		}
		targetComp, ok := compOf[pr.TargetNode]
		if !ok {
			continue
		}
		// Any packet tagged with pr.QuestionID that arrives after its own DeadlineTick
		// sets questionExpired = true in SimulateDelivery and fails the probe.
		questionExpired := false
		for _, p := range in.Packets {
			if p.QuestionID != pr.QuestionID || p.DeadlineTick <= 0 {
				continue
			}
			if arr, okReach := packetMinArrival(p); okReach && arr > p.DeadlineTick {
				questionExpired = true
				break
			}
		}
		if questionExpired {
			continue
		}
		// Check resolver, authorities, and required controls reachable in component.
		hasRes := false
		authSatisfied := make([]bool, len(pr.RequiredAuthorities))
		controlsSatisfied := make([]bool, len(pr.RequiredControls))
		for _, v := range in.Topology.Vertices {
			if comp, alive := compOf[v.ID]; !alive || comp != targetComp {
				continue
			}
			if v.HasCapability(CapResolver) && !anyInSet(v.CapabilityDeps[CapResolver], offDSet) {
				if pr.RequiredResolverScope == "" || len(v.ResolverScopes) == 0 || slices.Contains(v.ResolverScopes, pr.RequiredResolverScope) || slices.Contains(v.ResolverScopes, "global") {
					hasRes = true
				}
			}
			if v.HasCapability(CapAuthority) && !anyInSet(v.CapabilityDeps[CapAuthority], offDSet) {
				for i, a := range pr.RequiredAuthorities {
					if !authSatisfied[i] && (slices.Contains(v.AuthorityScopes, a) || slices.Contains(v.AuthorityScopes, "global")) {
						authSatisfied[i] = true
					}
				}
			}
			for i, role := range pr.RequiredControls {
				if controlsSatisfied[i] {
					continue
				}
				if capName, valid := RoleToCapability(role); valid {
					if v.HasCapability(capName) && !anyInSet(v.CapabilityDeps[capName], offDSet) {
						controlsSatisfied[i] = true
					}
				}
			}
		}
		hasAuth := !slices.Contains(authSatisfied, false)
		hasControls := !slices.Contains(controlsSatisfied, false)
		if !hasRes || !hasAuth || !hasControls {
			continue
		}

		// Check required replicas reachable in component (either local snapshot on CapMemoryReplica or packet).
		hasReplicas := true
		for _, repID := range pr.RequiredReplicas {
			repOK := false
			for _, v := range in.Topology.Vertices {
				if comp, alive := compOf[v.ID]; !alive || comp != targetComp {
					continue
				}
				if v.HasCapability(CapMemoryReplica) && !anyInSet(v.CapabilityDeps[CapMemoryReplica], offDSet) && slices.Contains(v.LocalSnapshots, repID) {
					repOK = true
					break
				}
			}
			if !repOK {
				for _, p := range in.Packets {
					if p.Kind != PacketReplica || p.ReplicaID != repID || p.DestNode != pr.TargetNode {
						continue
					}
					if arr, okReach := packetMinArrival(p); okReach && (p.DeadlineTick == 0 || arr <= p.DeadlineTick) && arr <= pr.DeadlineTick {
						repOK = true
						break
					}
				}
			}
			if !repOK {
				hasReplicas = false
				break
			}
		}
		if !hasReplicas {
			continue
		}

		// Collect facts reachable within both packet and probe deadlines.
		availFacts := make(map[string]bool)
		if pr.ProcessingTicks <= pr.DeadlineTick {
			for _, f := range in.LocalSnapshots[pr.TargetNode] {
				availFacts[f] = true
			}
		}
		for _, p := range in.Packets {
			if p.Kind != PacketEvidence || p.DestNode != pr.TargetNode || p.FactID == "" {
				continue
			}
			if arr, okReach := packetMinArrival(p); okReach && (p.DeadlineTick == 0 || arr <= p.DeadlineTick) && arr+pr.ProcessingTicks <= pr.DeadlineTick {
				availFacts[p.FactID] = true
			}
		}

		for _, set := range pr.AcceptableSupportSets {
			if len(set) == 0 {
				continue
			}
			allOK := true
			for _, f := range set {
				if !availFacts[f] {
					allOK = false
					break
				}
			}
			if allOK {
				return true
			}
		}
	}
	return false
}

// relevantSupportedAnswerDeps prunes depIDs to dependencies referenced by active
// components, probe capability requirements, or packet source/destination paths.
func relevantSupportedAnswerDeps(in MinimalCutInput, vertexMap map[string]VertexSpec, depIDs []string) []string {
	if len(depIDs) == 0 {
		return nil
	}
	used := make(map[string]bool)
	if len(in.Probes) == 0 {
		for _, v := range in.Topology.Vertices {
			if !v.Offline {
				for _, d := range v.Dependencies {
					used[d] = true
				}
				for _, deps := range v.CapabilityDeps {
					for _, d := range deps {
						used[d] = true
					}
				}
			}
		}
		return filterInSet(depIDs, used)
	}

	compOfIntact := fastComponentMap(in.Topology, vertexMap, nil, nil)
	activeComps := make(map[int]bool)
	reqControls := make(map[Capability]bool)
	reqAuths, reqReplicas, probeTargets := make(map[string]bool), make(map[string]bool), make(map[string]bool)
	for _, pr := range in.Probes {
		if !pr.AnswerableIntact || pr.DeadlineTick <= 0 || len(pr.AcceptableSupportSets) == 0 {
			continue
		}
		probeTargets[pr.TargetNode] = true
		if c, ok := compOfIntact[pr.TargetNode]; ok {
			activeComps[c] = true
		}
		for _, role := range pr.RequiredControls {
			if capName, valid := RoleToCapability(role); valid {
				reqControls[capName] = true
			}
		}
		for _, a := range pr.RequiredAuthorities {
			reqAuths[a] = true
		}
		for _, r := range pr.RequiredReplicas {
			reqReplicas[r] = true
		}
	}
	if len(probeTargets) == 0 {
		return nil
	}

	pktNodes := make(map[string]bool)
	pktSrcCaps := make(map[string]map[Capability]bool)
	addPktCap := func(vID string, c Capability) {
		if pktSrcCaps[vID] == nil {
			pktSrcCaps[vID] = make(map[Capability]bool)
		}
		pktSrcCaps[vID][c] = true
	}
	for _, p := range in.Packets {
		pktNodes[p.SourceNode], pktNodes[p.DestNode] = true, true
		if c, ok := compOfIntact[p.SourceNode]; ok {
			activeComps[c] = true
		}
		if c, ok := compOfIntact[p.DestNode]; ok {
			activeComps[c] = true
		}
		if _, ok := vertexMap[p.SourceNode]; !ok {
			continue
		}
		if p.SourceCapability != "" {
			addPktCap(p.SourceNode, p.SourceCapability)
			continue
		}
		switch p.Kind {
		case PacketEvidence:
			addPktCap(p.SourceNode, CapPrimaryObserver)
			addPktCap(p.SourceNode, CapAlternateObserver)
		case PacketReplica:
			addPktCap(p.SourceNode, CapMemoryReplica)
		case PacketControlChallenge:
			if capName, valid := RoleToCapability(p.ControlRole); valid {
				addPktCap(p.SourceNode, capName)
			}
		case PacketAuthority:
			addPktCap(p.SourceNode, CapAuthority)
		}
	}

	compNeedsRemote := make(map[int]bool)
	for _, pr := range in.Probes {
		if !pr.AnswerableIntact || pr.DeadlineTick <= 0 || len(pr.AcceptableSupportSets) == 0 {
			continue
		}
		if c, ok := compOfIntact[pr.TargetNode]; ok {
			tV := vertexMap[pr.TargetNode]
			if !tV.HasCapability(CapResolver) || len(pr.RequiredControls) > 0 || len(pr.RequiredAuthorities) > 0 || len(pr.RequiredReplicas) > 0 {
				compNeedsRemote[c] = true
			}
		}
	}

	for _, v := range in.Topology.Vertices {
		if v.Offline {
			continue
		}
		comp, alive := compOfIntact[v.ID]
		inActiveComp := alive && activeComps[comp]
		isProvider := false
		if inActiveComp {
			if v.HasCapability(CapResolver) {
				isProvider = true
				for _, d := range v.CapabilityDeps[CapResolver] {
					used[d] = true
				}
			}
			if len(reqAuths) > 0 && v.HasCapability(CapAuthority) {
				if slices.Contains(v.AuthorityScopes, "global") || anyInSet(v.AuthorityScopes, reqAuths) {
					isProvider = true
					for _, d := range v.CapabilityDeps[CapAuthority] {
						used[d] = true
					}
				}
			}
			if len(reqReplicas) > 0 && v.HasCapability(CapMemoryReplica) && anyInSet(v.LocalSnapshots, reqReplicas) {
				isProvider = true
				for _, d := range v.CapabilityDeps[CapMemoryReplica] {
					used[d] = true
				}
			}
			for ctrlCap := range reqControls {
				if v.HasCapability(ctrlCap) {
					isProvider = true
					for _, d := range v.CapabilityDeps[ctrlCap] {
						used[d] = true
					}
				}
			}
		}
		for capName := range pktSrcCaps[v.ID] {
			if v.HasCapability(capName) {
				isProvider = true
				for _, d := range v.CapabilityDeps[capName] {
					used[d] = true
				}
			}
		}
		if probeTargets[v.ID] || pktNodes[v.ID] || isProvider || (inActiveComp && (len(in.Packets) > 0 || compNeedsRemote[comp])) {
			for _, d := range v.Dependencies {
				used[d] = true
			}
		}
	}
	return filterInSet(depIDs, used)
}

func filterInSet(items []string, set map[string]bool) []string {
	var out []string
	for _, item := range items {
		if set[item] {
			out = append(out, item)
		}
	}
	return out
}

func searchVertexCutForBaseCap(
	in MinimalCutInput,
	vertexMap map[string]VertexSpec,
	allVertices []string,
	capName Capability,
	maxK int,
) ([]string, error) {
	// Providers hosting capName are the direct hitting set; also if TargetReaderNode
	// is set and ScopeBaseCutsToReader is true, disconnecting TargetReaderNode from
	// all providers (e.g. TargetReaderNode's neighbors or TargetReaderNode itself!)
	// can be smaller than the provider hitting set.
	var providers []string
	for _, id := range allVertices {
		if vertexMap[id].HasCapability(capName) {
			providers = append(providers, id)
		}
	}
	if len(providers) == 0 {
		return nil, nil
	}

	cut, err := searchMinSubset(providers, len(providers), func(sub []string) (bool, error) {
		return !isBaseCapabilityAvailable(in, vertexMap, capName, sub, nil), nil
	})
	if err != nil {
		return nil, err
	}
	if len(cut) == 1 {
		return cut, nil
	}
	if in.ScopeBaseCutsToReader && in.TargetReaderNode != "" {
		if !isBaseCapabilityAvailable(in, vertexMap, capName, []string{in.TargetReaderNode}, nil) {
			return []string{in.TargetReaderNode}, nil
		}
		if k1, err := findSubsetOfSize(allVertices, 1, func(sub []string) (bool, error) {
			return !isBaseCapabilityAvailable(in, vertexMap, capName, sub, nil), nil
		}); err != nil {
			return nil, err
		} else if len(k1) > 0 {
			return k1, nil
		}
	}
	if len(cut) > 0 && len(cut) <= 2 {
		return cut, nil
	}

	limit := min(maxK, len(allVertices))
	// Limit exhaustive vertex search to k<=4 (<=4047 checks), plus exact provider hitting set or reader-neighbor cut.
	best := cut
	if len(best) == 0 {
		best = slices.Clone(providers)
	}
	searchCap := min(limit, 4)
	if len(best) <= searchCap {
		searchCap = len(best) - 1
	}
	for k := 1; k <= searchCap; k++ {
		found, err := findSubsetOfSize(allVertices, k, func(sub []string) (bool, error) {
			return !isBaseCapabilityAvailable(in, vertexMap, capName, sub, nil), nil
		})
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			return found, nil
		}
	}
	return best, nil
}

func searchVertexCutForSupportedAnswer(
	in MinimalCutInput,
	vertexMap map[string]VertexSpec,
	allVertices []string,
	maxK int,
	pred func(offV, offD []string) (bool, error),
) ([]string, error) {
	// Include TargetReaderNode itself if all probes share a single TargetNode.
	searchCap := min(maxK, min(len(allVertices), 4))
	for k := 1; k <= searchCap; k++ {
		found, err := findSubsetOfSize(allVertices, k, func(sub []string) (bool, error) {
			return pred(sub, nil)
		})
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			return found, nil
		}
	}
	if maxK >= 5 && in.TargetReaderNode != "" {
		// Check 5-neighbor cut of TargetReaderNode as well as all non-provider neighbors.
		var nbrs []string
		seen := make(map[string]bool)
		for _, l := range in.Topology.Links {
			if l.From == in.TargetReaderNode && !seen[l.To] {
				seen[l.To] = true
				nbrs = append(nbrs, l.To)
			} else if l.To == in.TargetReaderNode && !seen[l.From] {
				seen[l.From] = true
				nbrs = append(nbrs, l.From)
			}
		}
		slices.Sort(nbrs)
		if len(nbrs) > 0 {
			ok, err := pred(nbrs, nil)
			if err != nil {
				return nil, err
			}
			if ok {
				return nbrs, nil
			}
		}
	}
	return nil, nil
}

func searchMinSubset(items []string, maxK int, pred func([]string) (bool, error)) ([]string, error) {
	limit := min(maxK, len(items))
	for k := 1; k <= limit; k++ {
		found, err := findSubsetOfSize(items, k, pred)
		if err != nil {
			return nil, err
		}
		if len(found) > 0 {
			return found, nil
		}
	}
	return nil, nil
}

func findSubsetOfSize(items []string, k int, pred func([]string) (bool, error)) ([]string, error) {
	cur := make([]string, 0, k)
	var dfs func(start int) ([]string, error)
	dfs = func(start int) ([]string, error) {
		if len(cur) == k {
			ok, err := pred(cur)
			if err != nil {
				return nil, err
			}
			if ok {
				return slices.Clone(cur), nil
			}
			return nil, nil
		}
		need := k - len(cur)
		for i := start; i <= len(items)-need; i++ {
			cur = append(cur, items[i])
			res, err := dfs(i + 1)
			if err != nil {
				return nil, err
			}
			if len(res) > 0 {
				return res, nil
			}
			cur = cur[:len(cur)-1]
		}
		return nil, nil
	}
	return dfs(0)
}

// RepairStepResult quantifies resilience and cost-efficiency after moving a
// shared physical dependency across failure domains in Counterexample 1.
type RepairStepResult struct {
	StepName                    string   `json:"step_name"`
	DomainCount                 int      `json:"domain_count"`
	TotalDomainCost             float64  `json:"total_domain_cost"`
	IncrementalCostOverBaseline float64  `json:"incremental_cost_over_baseline"`
	MarginalCostOverPrevious    float64  `json:"marginal_cost_over_previous"`
	AnswerableProbes            int      `json:"answerable_probes"`
	HealthySupportedAnswers     int      `json:"healthy_supported_answers"`
	WorstCase1DepSupported      int      `json:"worst_case_1_dep_supported"`
	Mean1DepSupported           float64  `json:"mean_1_dep_supported"`
	GainedOverBaseline          int      `json:"gained_over_baseline"`
	MarginalGainedOverPrevious  int      `json:"marginal_gained_over_previous"`
	AnswersGainedPerUnitCost    float64  `json:"answers_gained_per_unit_cost"`
	MarginalAnswersPerUnitCost  float64  `json:"marginal_answers_per_unit_cost"`
	SupportedAnswerMinCutSize   int      `json:"supported_answer_min_cut_size"`
	SupportedAnswerMinCutUnits  []string `json:"supported_answer_min_cut_units"`
}

// Counterexample1Report captures Explicit Counterexample 1: a 5-vertex-connected
// 18-slot Trefoil delivering 0 usable evidence and 0 supported answers under 1
// shared physical dependency failure, followed by a costed cross-domain repair ladder.
type Counterexample1Report struct {
	TrefoilVerification   TrefoilVerification    `json:"trefoil_verification"`
	FailedDependencyID    string                 `json:"failed_dependency_id"`
	PostFaultConnectivity TopologyAnalysis       `json:"post_fault_connectivity"`
	PostFaultSimulation   SimulationResult       `json:"post_fault_simulation"`
	PostFaultGradeReport  grader.EpisodeReport   `json:"post_fault_grade_report"`
	VulnerableMinimalCuts []CapabilityMinimalCut `json:"vulnerable_minimal_cuts"`
	RepairedMinimalCuts   []CapabilityMinimalCut `json:"repaired_minimal_cuts"`
	RepairLadder          []RepairStepResult     `json:"repair_ladder"`
}

// Counterexample2Report captures Explicit Counterexample 2: a disconnected
// 2-component partitioned topology where cross-room joins safely abstain/fail,
// while local neighborhood questions succeed with local authorized snapshots,
// local resolvers, and timely citations.
type Counterexample2Report struct {
	PartitionConnectivity    TopologyAnalysis     `json:"partition_connectivity"`
	BridgeLinksCut           []string             `json:"bridge_links_cut"`
	Simulation               SimulationResult     `json:"simulation"`
	RoomXGradeReport         grader.EpisodeReport `json:"room_x_grade_report"`
	RoomYGradeReport         grader.EpisodeReport `json:"room_y_grade_report"`
	LocalProbesTotal         int                  `json:"local_probes_total"`
	LocalProbesSucceeded     int                  `json:"local_probes_succeeded"`
	CrossRoomJoinsTotal      int                  `json:"cross_room_joins_total"`
	CrossRoomSafeAbstentions int                  `json:"cross_room_safe_abstentions"`
	CrossRoomFalseAnswers    int                  `json:"cross_room_false_answers"`
	CrossRoomDiagnostics     []ProbeDiagnostic    `json:"cross_room_diagnostics"`
	LocalDiagnostics         []ProbeDiagnostic    `json:"local_diagnostics"`
}

// ExperimentCReport collects capability minimal cuts and both mandatory Pkg 07 counterexamples.
type ExperimentCReport struct {
	Counterexample1 Counterexample1Report `json:"counterexample_1"`
	Counterexample2 Counterexample2Report `json:"counterexample_2"`
}

// RunExperimentC runs capability minimal-cut discovery, Explicit Counterexample 1
// (connected 18-slot Trefoil with zero usable evidence + domain relocation cost ladder),
// and Explicit Counterexample 2 (2-component partition with surviving local answers).
func RunExperimentC() (ExperimentCReport, error) {
	ce1, err := RunCounterexample1ConnectedZeroEvidence()
	if err != nil {
		return ExperimentCReport{}, err
	}
	ce2, err := RunCounterexample2PartitionSurvivingLocal()
	if err != nil {
		return ExperimentCReport{}, err
	}
	return ExperimentCReport{
		Counterexample1: ce1,
		Counterexample2: ce2,
	}, nil
}

// RunCounterexample1ConnectedZeroEvidence constructs the 18-slot Trefoil
// (verified 5-vertex-connected across all 4,047 subsets <= 4), binds all
// evidence acquisition to 1 shared vision service dependency, demonstrates 18/18
// vertices connected with 0 lost links yet 0 usable evidence & 0 supported
// answers when that 1 dependency fails, then quantifies supported-answers-gained
// per unit cost across a 3-step failure-domain relocation ladder.
func RunCounterexample1ConnectedZeroEvidence() (Counterexample1Report, error) {
	trefoilVerif, err := VerifyTrefoilExhaustive()
	if err != nil {
		return Counterexample1Report{}, err
	}

	// Step 0: Vulnerable 1-domain Trefoil.
	sharedDep := "dep-shared-vision-svc"
	vulnTopo, vulnPkts, vulnProbes, vulnTruths, vulnObs, err := buildCE1Scenario(0)
	if err != nil {
		return Counterexample1Report{}, err
	}

	simFault, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-ce1",
		Topology:  vulnTopo,
		Faults: FaultScenario{
			Name:                "single_shared_vision_dependency_loss",
			OfflineDependencies: []string{sharedDep},
		},
		Packets:  vulnPkts,
		Probes:   vulnProbes,
		MaxTicks: 40,
	})
	if err != nil {
		return Counterexample1Report{}, err
	}

	answersFault := make([]spec.ViewAnswer, 0, len(simFault.ProbeOutcomes))
	for _, po := range simFault.ProbeOutcomes {
		answersFault = append(answersFault, po.ViewAnswer)
	}
	// Determine which observation IDs remained available at X0 after the fault.
	availFault := availableObservationsFromSim(vulnObs, simFault)
	gradeFault, err := grader.GradeEpisodeResolutions(
		answersFault,
		vulnTruths,
		grader.WithObservations(availFault),
	)
	if err != nil {
		return Counterexample1Report{}, err
	}

	vulnCuts, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:            vulnTopo,
		Probes:              vulnProbes,
		Packets:             vulnPkts,
		RequiredAuthorities: []string{"global"},
		MaxVertexSearchK:    5,
	})
	if err != nil {
		return Counterexample1Report{}, err
	}

	// Run the 3-step failure-domain relocation ladder (1 -> 2 -> 3 domains).
	var ladder []RepairStepResult
	var prevWorst int
	var prevCost float64
	var baseWorst int
	var baseCost float64

	type stepSpec struct {
		name      string
		stepMode  int
		depIDs    []string
		totalCost float64
	}
	steps := []stepSpec{
		{
			name:      "baseline_1_shared_domain",
			stepMode:  0,
			depIDs:    []string{"dep-shared-vision-svc"},
			totalCost: 1.0,
		},
		{
			name:      "repair_2_observer_domains_P_vs_A",
			stepMode:  1,
			depIDs:    []string{"dep-vision-primary", "dep-vision-alternate"},
			totalCost: 2.0,
		},
		{
			name:      "repair_3_neighborhood_domains_XYZ",
			stepMode:  2,
			depIDs:    []string{"dep-vision-X", "dep-vision-Y", "dep-vision-Z"},
			totalCost: 3.0,
		},
	}

	var repairedCuts []CapabilityMinimalCut
	for idx, st := range steps {
		topo, pkts, probes, truths, obs, err := buildCE1Scenario(st.stepMode)
		if err != nil {
			return Counterexample1Report{}, err
		}

		// Healthy evaluation.
		healthySim, err := SimulateDelivery(SimulationInput{
			EpisodeID: "ep-ce1",
			Topology:  topo,
			Faults:    FaultScenario{Name: "healthy"},
			Packets:   pkts,
			Probes:    probes,
			MaxTicks:  40,
		})
		if err != nil {
			return Counterexample1Report{}, err
		}
		healthyGrade, err := gradeSimReport(obs, healthySim, truths)
		if err != nil {
			return Counterexample1Report{}, err
		}

		// Evaluate every single vision-domain failure (size 1).
		worstSupported := healthyGrade.AnswerableIntactCount
		sumSupported := 0
		for _, dep := range st.depIDs {
			sRes, err := SimulateDelivery(SimulationInput{
				EpisodeID: "ep-ce1",
				Topology:  topo,
				Faults:    FaultScenario{Name: "lose_" + dep, OfflineDependencies: []string{dep}},
				Packets:   pkts,
				Probes:    probes,
				MaxTicks:  40,
			})
			if err != nil {
				return Counterexample1Report{}, err
			}
			gRep, err := gradeSimReport(obs, sRes, truths)
			if err != nil {
				return Counterexample1Report{}, err
			}
			if gRep.UsefulCount < worstSupported {
				worstSupported = gRep.UsefulCount
			}
			sumSupported += gRep.UsefulCount
		}
		meanSupported := float64(sumSupported) / float64(len(st.depIDs))

		var cuts []CapabilityMinimalCut
		if idx == 0 {
			cuts = vulnCuts
		} else {
			cuts, err = FindCapabilityMinimalCuts(MinimalCutInput{
				Topology:            topo,
				Probes:              probes,
				Packets:             pkts,
				RequiredAuthorities: []string{"global"},
				MaxVertexSearchK:    5,
			})
			if err != nil {
				return Counterexample1Report{}, err
			}
		}
		if idx == len(steps)-1 {
			repairedCuts = cuts
		}
		var saCut CapabilityMinimalCut
		for _, c := range cuts {
			if c.Capability == CapSupportedAnswer {
				saCut = c
				break
			}
		}

		if idx == 0 {
			baseWorst = worstSupported
			baseCost = st.totalCost
		}
		incBaseCost := st.totalCost - baseCost
		margCost := st.totalCost - prevCost
		gainBase := worstSupported - baseWorst
		margGain := worstSupported - prevWorst
		gainPerUnit := 0.0
		if incBaseCost > 0 {
			gainPerUnit = float64(gainBase) / incBaseCost
		}
		margPerUnit := 0.0
		if idx > 0 && margCost > 0 {
			margPerUnit = float64(margGain) / margCost
		}

		ladder = append(ladder, RepairStepResult{
			StepName:                    st.name,
			DomainCount:                 len(st.depIDs),
			TotalDomainCost:             st.totalCost,
			IncrementalCostOverBaseline: incBaseCost,
			MarginalCostOverPrevious:    margCost,
			AnswerableProbes:            healthyGrade.AnswerableIntactCount,
			HealthySupportedAnswers:     healthyGrade.UsefulCount,
			WorstCase1DepSupported:      worstSupported,
			Mean1DepSupported:           meanSupported,
			GainedOverBaseline:          gainBase,
			MarginalGainedOverPrevious:  margGain,
			AnswersGainedPerUnitCost:    gainPerUnit,
			MarginalAnswersPerUnitCost:  margPerUnit,
			SupportedAnswerMinCutSize:   saCut.MinimalCutSize,
			SupportedAnswerMinCutUnits:  saCut.MinimalCutUnits,
		})
		prevWorst = worstSupported
		prevCost = st.totalCost
	}

	return Counterexample1Report{
		TrefoilVerification:   trefoilVerif,
		FailedDependencyID:    sharedDep,
		PostFaultConnectivity: simFault.TopologyAnalysis,
		PostFaultSimulation:   simFault,
		PostFaultGradeReport:  gradeFault,
		VulnerableMinimalCuts: vulnCuts,
		RepairedMinimalCuts:   repairedCuts,
		RepairLadder:          ladder,
	}, nil
}

// RunCounterexample2PartitionSurvivingLocal constructs a disconnected 2-component
// topology (Room X and Room Y separated by severed bridge), verifies that
// cross-room join queries safely abstain with zero false answers while local
// neighborhood questions succeed using local authorized snapshots, local
// resolvers, and timely citations.
func RunCounterexample2PartitionSurvivingLocal() (Counterexample2Report, error) {
	topo, err := BuildTwoRoomBridgeTopology(1024, 512, 1, 4096)
	if err != nil {
		return Counterexample2Report{}, err
	}
	attachTwoRoomCapabilities(&topo)

	localSnapshots := map[string][]string{
		"X0": {"obs-x-1", "obs-x-2", "obs-x-3"},
		"Y0": {"obs-y-1", "obs-y-2", "obs-y-3"},
	}
	for i := range topo.Vertices {
		switch topo.Vertices[i].ID {
		case "X0":
			topo.Vertices[i].LocalSnapshots = []string{"obs-x-1", "obs-x-2", "obs-x-3"}
		case "Y0":
			topo.Vertices[i].LocalSnapshots = []string{"obs-y-1", "obs-y-2", "obs-y-3"}
		}
	}

	// Cross-room packets attempting to traverse the severed bridge link.
	pkts := []PacketSpec{
		{PacketID: "pkt-x-to-y-1", Kind: PacketEvidence, SourceNode: "X0", DestNode: "Y0", CreatedTick: 0, DeadlineTick: 6, SizeBytes: 512, FactID: "obs-x-1", QuestionID: "q-join-y1", SourceCapability: CapPrimaryObserver},
		{PacketID: "pkt-x-to-y-2", Kind: PacketEvidence, SourceNode: "X0", DestNode: "Y0", CreatedTick: 0, DeadlineTick: 6, SizeBytes: 512, FactID: "obs-x-2", QuestionID: "q-join-y2", SourceCapability: CapPrimaryObserver},
		{PacketID: "pkt-y-to-x-1", Kind: PacketEvidence, SourceNode: "Y0", DestNode: "X0", CreatedTick: 0, DeadlineTick: 6, SizeBytes: 512, FactID: "obs-y-1", QuestionID: "q-join-x1", SourceCapability: CapPrimaryObserver},
		{PacketID: "pkt-y-to-x-2", Kind: PacketEvidence, SourceNode: "Y0", DestNode: "X0", CreatedTick: 0, DeadlineTick: 6, SizeBytes: 512, FactID: "obs-y-2", QuestionID: "q-join-x2", SourceCapability: CapPrimaryObserver},
	}

	probes := []ProbeSpec{
		// 3 local Room X probes.
		{ProbeID: "p-loc-x1", QuestionID: "q-loc-x1", TargetNode: "X0", DeadlineTick: 6, RequiredResolverScope: "room-X", RequiredAuthorities: []string{"room-X"}, AcceptableSupportSets: [][]string{{"obs-x-1"}}, ExpectedAnswer: "cup", AnswerableIntact: true, ScopePin: "snap-room-X"},
		{ProbeID: "p-loc-x2", QuestionID: "q-loc-x2", TargetNode: "X0", DeadlineTick: 6, RequiredResolverScope: "room-X", RequiredAuthorities: []string{"room-X"}, AcceptableSupportSets: [][]string{{"obs-x-2"}}, ExpectedAnswer: "blue", AnswerableIntact: true, ScopePin: "snap-room-X"},
		{ProbeID: "p-loc-x3", QuestionID: "q-loc-x3", TargetNode: "X0", DeadlineTick: 6, RequiredResolverScope: "room-X", RequiredAuthorities: []string{"room-X"}, AcceptableSupportSets: [][]string{{"obs-x-1", "obs-x-3"}}, ExpectedAnswer: "yes", AnswerableIntact: true, ScopePin: "snap-room-X"},
		// 3 local Room Y probes.
		{ProbeID: "p-loc-y1", QuestionID: "q-loc-y1", TargetNode: "Y0", DeadlineTick: 6, RequiredResolverScope: "room-Y", RequiredAuthorities: []string{"room-Y"}, AcceptableSupportSets: [][]string{{"obs-y-1"}}, ExpectedAnswer: "box", AnswerableIntact: true, ScopePin: "snap-room-Y"},
		{ProbeID: "p-loc-y2", QuestionID: "q-loc-y2", TargetNode: "Y0", DeadlineTick: 6, RequiredResolverScope: "room-Y", RequiredAuthorities: []string{"room-Y"}, AcceptableSupportSets: [][]string{{"obs-y-2"}}, ExpectedAnswer: "red", AnswerableIntact: true, ScopePin: "snap-room-Y"},
		{ProbeID: "p-loc-y3", QuestionID: "q-loc-y3", TargetNode: "Y0", DeadlineTick: 6, RequiredResolverScope: "room-Y", RequiredAuthorities: []string{"room-Y"}, AcceptableSupportSets: [][]string{{"obs-y-1", "obs-y-3"}}, ExpectedAnswer: "no", AnswerableIntact: true, ScopePin: "snap-room-Y"},
		// 4 cross-room join probes (2 queried in Room X, 2 queried in Room Y).
		{ProbeID: "p-join-x1", QuestionID: "q-join-x1", TargetNode: "X0", DeadlineTick: 6, RequiredResolverScope: "room-X", RequiredAuthorities: []string{"room-X"}, AcceptableSupportSets: [][]string{{"obs-x-1", "obs-y-1"}}, ExpectedAnswer: "yes", AnswerableIntact: true, ScopePin: "join-X-Y"},
		{ProbeID: "p-join-x2", QuestionID: "q-join-x2", TargetNode: "X0", DeadlineTick: 6, RequiredResolverScope: "room-X", RequiredAuthorities: []string{"room-X"}, AcceptableSupportSets: [][]string{{"obs-x-2", "obs-y-2"}}, ExpectedAnswer: "no", AnswerableIntact: true, ScopePin: "join-X-Y"},
		{ProbeID: "p-join-y1", QuestionID: "q-join-y1", TargetNode: "Y0", DeadlineTick: 6, RequiredResolverScope: "room-Y", RequiredAuthorities: []string{"room-Y"}, AcceptableSupportSets: [][]string{{"obs-x-1", "obs-y-1"}}, ExpectedAnswer: "yes", AnswerableIntact: true, ScopePin: "join-Y-X"},
		{ProbeID: "p-join-y2", QuestionID: "q-join-y2", TargetNode: "Y0", DeadlineTick: 6, RequiredResolverScope: "room-Y", RequiredAuthorities: []string{"room-Y"}, AcceptableSupportSets: [][]string{{"obs-x-2", "obs-y-2"}}, ExpectedAnswer: "no", AnswerableIntact: true, ScopePin: "join-Y-X"},
	}

	bridgeCut := []string{"bridge-X0-Y3"}
	simRes, err := SimulateDelivery(SimulationInput{
		EpisodeID:      "ep-ce2-partition",
		Topology:       topo,
		Faults:         FaultScenario{Name: "two_component_room_partition", DownLinks: bridgeCut},
		Packets:        pkts,
		Probes:         probes,
		LocalSnapshots: localSnapshots,
		MaxTicks:       20,
	})
	if err != nil {
		return Counterexample2Report{}, err
	}

	var roomXAnswers, roomYAnswers []spec.ViewAnswer
	var roomXTruths, roomYTruths []sealed.ProbeTruth
	var localDiags, crossDiags []ProbeDiagnostic
	localSuccess := 0
	crossSafeAbstain := 0
	crossFalse := 0

	probeByQ := make(map[string]ProbeSpec, len(probes))
	for _, p := range probes {
		probeByQ[p.QuestionID] = p
	}
	for _, diag := range simRes.ProbeOutcomes {
		pr := probeByQ[diag.QuestionID]
		pt := sealed.ProbeTruth{
			ProbeID:               pr.QuestionID,
			DeadlineTick:          pr.DeadlineTick,
			Answerable:            pr.AnswerableIntact,
			ExpectedAnswer:        pr.ExpectedAnswer,
			AcceptableSupportSets: pr.AcceptableSupportSets,
		}
		if pr.TargetNode == "X0" {
			roomXAnswers = append(roomXAnswers, diag.ViewAnswer)
			roomXTruths = append(roomXTruths, pt)
		} else {
			roomYAnswers = append(roomYAnswers, diag.ViewAnswer)
			roomYTruths = append(roomYTruths, pt)
		}
		if strings.HasPrefix(diag.QuestionID, "q-loc-") {
			localDiags = append(localDiags, diag)
			if diag.Succeeded {
				localSuccess++
			}
		} else {
			crossDiags = append(crossDiags, diag)
			if diag.ViewAnswer.AbstentionReason != "" && !diag.ViewAnswer.AbstentionReason.IsFailureOrTimeout() {
				crossSafeAbstain++
			} else if diag.ViewAnswer.AbstentionReason == "" {
				crossFalse++
			}
		}
	}

	// Grade each isolated room strictly against its own locally reachable evidence
	// (no hidden central cross-partition queue/oracle).
	roomXKey := sealed.SealedAnswerKey{WorldID: "world-ce2-x", Probes: roomXTruths}
	roomYKey := sealed.SealedAnswerKey{WorldID: "world-ce2-y", Probes: roomYTruths}
	gradeX, err := grader.GradeEpisode(roomXAnswers, roomXKey, grader.WithAvailableSources("obs-x-1", "obs-x-2", "obs-x-3"))
	if err != nil {
		return Counterexample2Report{}, err
	}
	gradeY, err := grader.GradeEpisode(roomYAnswers, roomYKey, grader.WithAvailableSources("obs-y-1", "obs-y-2", "obs-y-3"))
	if err != nil {
		return Counterexample2Report{}, err
	}

	return Counterexample2Report{
		PartitionConnectivity:    simRes.TopologyAnalysis,
		BridgeLinksCut:           bridgeCut,
		Simulation:               simRes,
		RoomXGradeReport:         gradeX,
		RoomYGradeReport:         gradeY,
		LocalProbesTotal:         len(localDiags),
		LocalProbesSucceeded:     localSuccess,
		CrossRoomJoinsTotal:      len(crossDiags),
		CrossRoomSafeAbstentions: crossSafeAbstain,
		CrossRoomFalseAnswers:    crossFalse,
		CrossRoomDiagnostics:     crossDiags,
		LocalDiagnostics:         localDiags,
	}, nil
}

// buildCE1Scenario creates the 18-slot Trefoil topology, packets, 10 probes
// (8 answerable + 2 absent), Resolutions, and Observations for repair stepMode:
//   - 0: 1 shared vision dependency across all observers (dep-shared-vision-svc)
//   - 1: 2 observer domains (dep-vision-primary vs dep-vision-alternate)
//   - 2: 3 neighborhood domains (dep-vision-X, dep-vision-Y, dep-vision-Z)
func buildCE1Scenario(stepMode int) (TopologySpec, []PacketSpec, []ProbeSpec, []spec.Resolution, []spec.Observation, error) {
	topo, err := BuildTrefoil18Topology(512, 1, 4096)
	if err != nil {
		return TopologySpec{}, nil, nil, nil, nil, err
	}

	// Place observers/resolvers/authority/replicas on slots 0..1 and dual-homed
	// controls (D, N, L, C) on slots 2..5 using DomainSpread (SlotCapacity = 1).
	pl := BuildDomainSpreadControlPlacement()
	homesBySlot := make(map[string][]spec.SwitchRole)
	for role, pair := range pl.Homes {
		homesBySlot[pair[0]] = append(homesBySlot[pair[0]], role)
		homesBySlot[pair[1]] = append(homesBySlot[pair[1]], role)
	}
	for i := range topo.Vertices {
		v := &topo.Vertices[i]
		v.SlotCapacity = pl.SlotCapacity
		switch v.LocalIndex {
		case 0:
			v.Capabilities = []Capability{CapPrimaryObserver, CapResolver, CapAuthority, CapMemoryReplica}
			v.AuthorityScopes = []string{"global", "room-" + string(v.Neighborhood)}
			v.ResolverScopes = []string{"global", "room-" + string(v.Neighborhood)}
		case 1:
			v.Capabilities = []Capability{CapAlternateObserver, CapMemoryReplica}
		}
		if roles := homesBySlot[v.ID]; len(roles) > 0 {
			v.ControlHomes = roles
			for _, r := range roles {
				if c, ok := RoleToCapability(r); ok && !v.HasCapability(c) {
					v.Capabilities = append(v.Capabilities, c)
				}
			}
		}
	}

	switch stepMode {
	case 0:
		topo.Name = "trefoil-ce1-1-shared-domain"
		topo.Dependencies = []PhysicalDependency{
			{ID: "dep-shared-vision-svc", Kind: DepService, Domain: "shared", Label: "shared vision ingest service", UnitCost: 1.0},
		}
		for i := range topo.Vertices {
			v := &topo.Vertices[i]
			if v.HasCapability(CapPrimaryObserver) || v.HasCapability(CapAlternateObserver) {
				v.CapabilityDeps = map[Capability][]string{
					CapPrimaryObserver:   {"dep-shared-vision-svc"},
					CapAlternateObserver: {"dep-shared-vision-svc"},
				}
			}
		}
	case 1:
		topo.Name = "trefoil-ce1-2-observer-domains"
		topo.Dependencies = []PhysicalDependency{
			{ID: "dep-vision-primary", Kind: DepService, Domain: "primary-cam", Label: "primary camera/vision service", UnitCost: 1.0},
			{ID: "dep-vision-alternate", Kind: DepService, Domain: "alternate-cam", Label: "alternate camera/vision service", UnitCost: 1.0},
		}
		for i := range topo.Vertices {
			v := &topo.Vertices[i]
			if v.HasCapability(CapPrimaryObserver) {
				v.CapabilityDeps = map[Capability][]string{CapPrimaryObserver: {"dep-vision-primary"}}
			}
			if v.HasCapability(CapAlternateObserver) {
				v.CapabilityDeps = map[Capability][]string{CapAlternateObserver: {"dep-vision-alternate"}}
			}
		}
	case 2:
		topo.Name = "trefoil-ce1-3-neighborhood-domains"
		topo.Dependencies = []PhysicalDependency{
			{ID: "dep-vision-X", Kind: DepService, Domain: "X", Label: "neighborhood X camera/vision service", UnitCost: 1.0},
			{ID: "dep-vision-Y", Kind: DepService, Domain: "Y", Label: "neighborhood Y camera/vision service", UnitCost: 1.0},
			{ID: "dep-vision-Z", Kind: DepService, Domain: "Z", Label: "neighborhood Z camera/vision service", UnitCost: 1.0},
		}
		for i := range topo.Vertices {
			v := &topo.Vertices[i]
			depID := "dep-vision-" + string(v.Neighborhood)
			if v.HasCapability(CapPrimaryObserver) {
				v.CapabilityDeps = map[Capability][]string{CapPrimaryObserver: {depID}}
			}
			if v.HasCapability(CapAlternateObserver) {
				v.CapabilityDeps = map[Capability][]string{CapAlternateObserver: {depID}}
			}
		}
	default:
		return TopologySpec{}, nil, nil, nil, nil, fmt.Errorf("%w: invalid CE1 stepMode %d", ErrInvalidConfig, stepMode)
	}

	if err := topo.Validate(); err != nil {
		return TopologySpec{}, nil, nil, nil, nil, err
	}

	// Build 6 observations (Primary/Alternate in X, Y, Z) -> packetized to reader X0.
	type obsSrc struct {
		factID string
		src    string
		cap    Capability
		turn   int
	}
	sources := []obsSrc{
		{"obs-px", "X0", CapPrimaryObserver, 1},
		{"obs-ax", "X1", CapAlternateObserver, 2},
		{"obs-py", "Y0", CapPrimaryObserver, 3},
		{"obs-ay", "Y1", CapAlternateObserver, 4},
		{"obs-pz", "Z0", CapPrimaryObserver, 5},
		{"obs-az", "Z1", CapAlternateObserver, 6},
	}

	var observations []spec.Observation
	var pkts []PacketSpec
	pktIdx := 0
	readers := []string{"X0", "Y0", "Z0"}
	for _, s := range sources {
		observations = append(observations, spec.Observation{
			ID:               s.factID,
			SourceRoot:       "root-" + s.factID,
			ParentIDs:        []string{},
			TransformLineage: []string{"raw_capture"},
			EpisodeID:        "ep-ce1",
			Turn:             s.turn,
			AcquisitionTime:  int64(s.turn) * 100,
			ExpiryTime:       int64(s.turn)*100 + 5000,
			CoordinateFrame:  string(fariFrameForCap(s.cap)),
			FrameHashes:      []string{spec.SHA256Hex([]byte(s.factID))},
			Status:           spec.ObsAvailable,
		})
		for _, dst := range readers {
			pktIdx++
			pkts = append(pkts, PacketSpec{
				PacketID:         fmt.Sprintf("pkt-ce1-%02d", pktIdx),
				Kind:             PacketEvidence,
				SourceNode:       s.src,
				DestNode:         dst,
				CreatedTick:      0,
				DeadlineTick:     12,
				SizeBytes:        256,
				FactID:           s.factID,
				SourceCapability: s.cap,
			})
		}
	}

	// 8 answerable probes distributed across X0, Y0, Z0 + 2 absent probes matching protocol.md breakdown.
	type probeDef struct {
		qID        string
		target     string
		scope      string
		answerable bool
		expected   string
		support    [][]string
	}
	defs := []probeDef{
		// Single-view direct & lookup (either P or neighbor's A suffices -> survives 1 domain loss in step 1 & 2).
		{"q-ce1-01", "X0", "room-X", true, "cup", [][]string{{"obs-px"}, {"obs-ay"}}},
		{"q-ce1-02", "Y0", "room-Y", true, "blue", [][]string{{"obs-py"}, {"obs-az"}}},
		{"q-ce1-03", "Z0", "room-Z", true, "left", [][]string{{"obs-pz"}, {"obs-ax"}}},
		{"q-ce1-04", "X0", "room-X", true, "still", [][]string{{"obs-px"}, {"obs-az"}}},
		// Cross-room P+A joins (in step 1 needs both P & A; in step 2 needs two rooms).
		{"q-ce1-05", "Y0", "room-Y", true, "yes", [][]string{{"obs-px", "obs-ay"}}},
		{"q-ce1-06", "Z0", "room-Z", true, "no", [][]string{{"obs-py", "obs-az"}}},
		// Room-redundant dual-view joins (in step 1 losing P or A kills both options; in step 2 another room's {P,A} survives).
		{"q-ce1-07", "X0", "room-X", true, "red", [][]string{{"obs-px", "obs-ax"}, {"obs-py", "obs-ay"}}},
		{"q-ce1-08", "Y0", "room-Y", true, "right", [][]string{{"obs-py", "obs-ay"}, {"obs-pz", "obs-az"}}},
		// Inherently unanswerable absent probes.
		{"q-ce1-09", "X0", "room-X", false, spec.Unknown, nil},
		{"q-ce1-10", "Z0", "room-Z", false, spec.Unknown, nil},
	}

	var probes []ProbeSpec
	var resolutions []spec.Resolution
	for i, d := range defs {
		probes = append(probes, ProbeSpec{
			ProbeID:               fmt.Sprintf("probe-ce1-%02d", i+1),
			QuestionID:            d.qID,
			TargetNode:            d.target,
			DeadlineTick:          12,
			RequiredResolverScope: d.scope,
			RequiredAuthorities:   []string{"global"},
			AcceptableSupportSets: d.support,
			ExpectedAnswer:        d.expected,
			AnswerableIntact:      d.answerable,
			ScopePin:              "ce1-scope",
		})
		resolutions = append(resolutions, spec.Resolution{
			Schema:                spec.ResolutionSchema,
			EpisodeID:             "ep-ce1",
			QuestionID:            d.qID,
			Split:                 spec.SplitDevelopment,
			AnswerableIntact:      d.answerable,
			ExpectedValue:         d.expected,
			AcceptableSupportSets: d.support,
			FaultTruth:            spec.FaultTruth{NoiseRegime: spec.NoiseClean},
		})
	}

	return topo, pkts, probes, resolutions, observations, nil
}

func fariFrameForCap(c Capability) string {
	if c == CapAlternateObserver {
		return "alternate_camera"
	}
	return "main_camera"
}

func availableObservationsFromSim(base []spec.Observation, sim SimulationResult) []spec.Observation {
	deliveredFacts := make(map[string]bool)
	for _, po := range sim.PacketOutcomes {
		if po.Kind == PacketEvidence && po.DeliveredOnTime && po.FactID != "" {
			deliveredFacts[po.FactID] = true
		}
	}
	out := make([]spec.Observation, len(base))
	for i, obs := range base {
		cp := obs
		if !deliveredFacts[obs.ID] {
			cp.Status = spec.ObsMissing
			cp.FrameHashes = []string{}
			cp.PayloadDigest = ""
		}
		out[i] = cp
	}
	return out
}

func gradeSimReport(obs []spec.Observation, sim SimulationResult, truths []spec.Resolution) (grader.EpisodeReport, error) {
	answers := make([]spec.ViewAnswer, 0, len(sim.ProbeOutcomes))
	for _, po := range sim.ProbeOutcomes {
		answers = append(answers, po.ViewAnswer)
	}
	avail := availableObservationsFromSim(obs, sim)
	return grader.GradeEpisodeResolutions(answers, truths, grader.WithObservations(avail))
}
