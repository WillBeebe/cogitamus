package capacity

import (
	"fmt"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ExperimentBScenarioResult captures one scenario run in Experiment B.
type ExperimentBScenarioResult struct {
	ScenarioName string           `json:"scenario_name"`
	Description  string           `json:"description"`
	Simulation   SimulationResult `json:"simulation"`
}

// ExperimentBReport summarizes capacity-limited replay across hub congestion,
// bridge congestion, Trefoil bypass comparison, and simultaneous multi-blocker diagnosis.
type ExperimentBReport struct {
	ConnectedHubCongested    ExperimentBScenarioResult `json:"connected_hub_congested"`
	ConnectedTrefoilBypass   ExperimentBScenarioResult `json:"connected_trefoil_bypass"`
	ConnectedBridgeCongested ExperimentBScenarioResult `json:"connected_bridge_congested"`
	MultiBlockerFailure      ExperimentBScenarioResult `json:"multi_blocker_failure"`
}

// RunExperimentB runs the canonical Experiment B capacity-limited delivery
// scenarios:
//  1. Connected 18-node central hub failing deadlines under congestion
//  2. Connected 18-node Trefoil succeeding on the same traffic across dispersed paths
//  3. Connected 2-room narrow bridge failing deadlines under evidence + replica bursts
//  4. Simultaneous multi-blocker failure reporting both FirstMissingPrerequisite
//     and all additional blockers (missing_fact, revoked_or_missing_authority,
//     offline_resolver, expired_deadline).
func RunExperimentB() (ExperimentBReport, error) {
	hubTopo, err := BuildHubBottleneck18Topology(128, 1024, 1, 2048)
	if err != nil {
		return ExperimentBReport{}, err
	}
	trefoilTopo, err := BuildTrefoil18Topology(512, 1, 2048)
	if err != nil {
		return ExperimentBReport{}, err
	}
	attachBaselineCapabilities(&hubTopo)
	attachBaselineCapabilities(&trefoilTopo)

	hubPackets, hubProbes := buildCrossRoomBurstWorkload(8)
	hubRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-expb-hub-cong",
		Topology:  hubTopo,
		Faults:    FaultScenario{Name: "healthy_connected_hub_congestion"},
		Packets:   hubPackets,
		Probes:    hubProbes,
		MaxTicks:  40,
	})
	if err != nil {
		return ExperimentBReport{}, err
	}

	trefoilRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-expb-trefoil-bypass",
		Topology:  trefoilTopo,
		Faults:    FaultScenario{Name: "healthy_connected_trefoil"},
		Packets:   hubPackets,
		Probes:    hubProbes,
		MaxTicks:  40,
	})
	if err != nil {
		return ExperimentBReport{}, err
	}

	bridgeTopo, err := BuildTwoRoomBridgeTopology(1024, 128, 1, 768)
	if err != nil {
		return ExperimentBReport{}, err
	}
	attachTwoRoomCapabilities(&bridgeTopo)
	bridgePackets, bridgeProbes := buildBridgeCongestionWorkload()
	bridgeRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-expb-bridge-cong",
		Topology:  bridgeTopo,
		Faults:    FaultScenario{Name: "healthy_connected_bridge_congestion"},
		Packets:   bridgePackets,
		Probes:    bridgeProbes,
		MaxTicks:  40,
	})
	if err != nil {
		return ExperimentBReport{}, err
	}

	multiTopo := bridgeTopo.Clone()
	multiRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-expb-multi-blocker",
		Topology:  multiTopo,
		Faults: FaultScenario{
			Name:               "simultaneous_fact_auth_resolver_deadline",
			OfflineVertices:    []string{"Y0"}, // takes out room Y resolver & Y0 authority
			DownLinks:          []string{"bridge-X0-Y3"},
			RevokedAuthorities: []string{"auth-room-Y"},
			UnavailableFacts:   []string{"obs-missing-1"},
		},
		Packets: []PacketSpec{
			{
				PacketID:     "pkt-late-fact",
				Kind:         PacketEvidence,
				SourceNode:   "Y5",
				DestNode:     "Y1",
				CreatedTick:  1,
				DeadlineTick: 1,
				SizeBytes:    512, // arrives at tick 1 + 1 lat = 2 > deadline 1!
				FactID:       "obs-late-2",
				QuestionID:   "q-multi-fail",
			},
			{
				PacketID:     "pkt-dropped-fact",
				Kind:         PacketEvidence,
				SourceNode:   "X2",
				DestNode:     "Y1",
				CreatedTick:  0,
				DeadlineTick: 3,
				SizeBytes:    512,
				FactID:       "obs-missing-1",
				QuestionID:   "q-multi-fail",
			},
		},
		Probes: []ProbeSpec{
			{
				ProbeID:               "probe-multi-1",
				QuestionID:            "q-multi-fail",
				TargetNode:            "Y1",
				DeadlineTick:          1,
				RequiredResolverScope: "room-Y",
				RequiredAuthorities:   []string{"auth-room-Y"},
				AcceptableSupportSets: [][]string{{"obs-missing-1", "obs-late-2"}},
				ExpectedAnswer:        "left",
				AnswerableIntact:      true,
				ScopePin:              "room-Y-multi",
			},
		},
		MaxTicks: 15,
	})
	if err != nil {
		return ExperimentBReport{}, err
	}

	return ExperimentBReport{
		ConnectedHubCongested: ExperimentBScenarioResult{
			ScenarioName: "connected_hub_congestion",
			Description:  "18-node connected central hub fails deadlines under cross-room evidence + replica burst",
			Simulation:   hubRes,
		},
		ConnectedTrefoilBypass: ExperimentBScenarioResult{
			ScenarioName: "connected_trefoil_bypass",
			Description:  "18-node Trefoil delivers the identical cross-room burst on time across dispersed paths",
			Simulation:   trefoilRes,
		},
		ConnectedBridgeCongested: ExperimentBScenarioResult{
			ScenarioName: "connected_bridge_congestion",
			Description:  "Connected 2-room bridge fails cross-room deadline when replica sync congests the shared bridge",
			Simulation:   bridgeRes,
		},
		MultiBlockerFailure: ExperimentBScenarioResult{
			ScenarioName: "simultaneous_multi_blocker",
			Description:  "Failed probe reports FirstMissingPrerequisite AND all concurrent blockers (missing_fact, revoked_or_missing_authority, offline_resolver, expired_deadline)",
			Simulation:   multiRes,
		},
	}, nil
}

func attachBaselineCapabilities(topo *TopologySpec) {
	for i := range topo.Vertices {
		v := &topo.Vertices[i]
		switch v.LocalIndex {
		case 0:
			v.Capabilities = []Capability{CapPrimaryObserver, CapResolver, CapAuthority, CapMemoryReplica}
			v.AuthorityScopes = []string{"global", "room-" + string(v.Neighborhood)}
			v.ResolverScopes = []string{"global", "room-" + string(v.Neighborhood)}
		case 1:
			v.Capabilities = []Capability{CapAlternateObserver, CapMemoryReplica}
		case 2:
			v.Capabilities = []Capability{CapControlD}
		case 3:
			v.Capabilities = []Capability{CapControlN}
		case 4:
			v.Capabilities = []Capability{CapControlL}
		case 5:
			v.Capabilities = []Capability{CapControlC}
		}
	}
}

func attachTwoRoomCapabilities(topo *TopologySpec) {
	for i := range topo.Vertices {
		v := &topo.Vertices[i]
		roomScope := "room-" + string(v.Neighborhood)
		switch v.LocalIndex {
		case 0:
			v.Capabilities = []Capability{CapPrimaryObserver, CapResolver, CapAuthority, CapMemoryReplica}
			v.AuthorityScopes = []string{roomScope}
			v.ResolverScopes = []string{roomScope}
		case 1:
			v.Capabilities = []Capability{CapAlternateObserver, CapMemoryReplica}
		case 2:
			v.Capabilities = []Capability{CapControlD}
		case 3:
			v.Capabilities = []Capability{CapControlN}
		case 4:
			v.Capabilities = []Capability{CapControlL}
		case 5:
			v.Capabilities = []Capability{CapControlC}
		}
	}
}

func buildCrossRoomBurstWorkload(deadline int64) ([]PacketSpec, []ProbeSpec) {
	var pkts []PacketSpec
	// Cross-room evidence streams from Y and Z toward X, plus replica sync traversing X0.
	routes := []struct {
		src, dst, fact, qid string
	}{
		{"Y0", "X2", "fact-yx-1", "q-hub-1"},
		{"Z0", "X2", "fact-zx-1", "q-hub-1"},
		{"Y0", "Z3", "fact-yz-2", "q-hub-2"},
		{"Z0", "Y4", "fact-zy-2", "q-hub-2"},
	}
	for i, r := range routes {
		pkts = append(pkts, PacketSpec{
			PacketID:         fmt.Sprintf("pkt-evid-%d", i+1),
			Kind:             PacketEvidence,
			SourceNode:       r.src,
			DestNode:         r.dst,
			CreatedTick:      0,
			DeadlineTick:     deadline,
			SizeBytes:        512,
			FactID:           r.fact,
			QuestionID:       r.qid,
			SourceCapability: CapPrimaryObserver,
		})
	}
	// Heavy replica & control traffic sharing hub corridor X0 simultaneously at tick 0.
	for i := 1; i <= 4; i++ {
		src := "Y1"
		dst := "X1"
		if i%2 == 0 {
			src = "Z1"
			dst = "Y1"
		}
		pkts = append(pkts, PacketSpec{
			PacketID:     fmt.Sprintf("pkt-rep-burst-%d", i),
			Kind:         PacketReplica,
			SourceNode:   src,
			DestNode:     dst,
			CreatedTick:  0,
			DeadlineTick: deadline,
			SizeBytes:    768,
			ReplicaID:    fmt.Sprintf("rep-%d", i),
		})
	}
	pkts = append(pkts, PacketSpec{
		PacketID:     "pkt-ctrl-challenge-1",
		Kind:         PacketControlChallenge,
		SourceNode:   "Y5",
		DestNode:     "X5",
		CreatedTick:  0,
		DeadlineTick: deadline,
		SizeBytes:    256,
		ControlRole:  spec.SwitchThreeSixty,
		QuestionID:   "q-hub-1",
	})

	probes := []ProbeSpec{
		{
			ProbeID:               "probe-hub-1",
			QuestionID:            "q-hub-1",
			TargetNode:            "X2",
			DeadlineTick:          deadline,
			RequiredResolverScope: "room-X",
			RequiredAuthorities:   []string{"room-X"},
			AcceptableSupportSets: [][]string{{"fact-yx-1", "fact-zx-1"}},
			ExpectedAnswer:        "left",
			AnswerableIntact:      true,
			ScopePin:              "hub-cross-1",
		},
		{
			ProbeID:               "probe-hub-2",
			QuestionID:            "q-hub-2",
			TargetNode:            "Z3",
			DeadlineTick:          deadline,
			RequiredResolverScope: "room-Z",
			RequiredAuthorities:   []string{"room-Z"},
			AcceptableSupportSets: [][]string{{"fact-yz-2"}},
			ExpectedAnswer:        "blue",
			AnswerableIntact:      true,
			ScopePin:              "hub-cross-2",
		},
	}
	return pkts, probes
}

func buildBridgeCongestionWorkload() ([]PacketSpec, []ProbeSpec) {
	deadline := int64(5)
	pkts := []PacketSpec{
		{
			PacketID:     "pkt-bridge-rep-1",
			Kind:         PacketReplica,
			SourceNode:   "X0",
			DestNode:     "Y3",
			CreatedTick:  0,
			DeadlineTick: deadline,
			SizeBytes:    512,
			ReplicaID:    "rep-xy-1",
		},
		{
			PacketID:     "pkt-bridge-rep-2",
			Kind:         PacketReplica,
			SourceNode:   "X0",
			DestNode:     "Y3",
			CreatedTick:  0,
			DeadlineTick: deadline,
			SizeBytes:    512,
			ReplicaID:    "rep-xy-2",
		},
		{
			PacketID:     "pkt-bridge-evid-1",
			Kind:         PacketEvidence,
			SourceNode:   "X1",
			DestNode:     "Y1",
			CreatedTick:  0,
			DeadlineTick: deadline,
			SizeBytes:    512,
			FactID:       "fact-bridge-xy",
			QuestionID:   "q-bridge-1",
		},
	}
	probes := []ProbeSpec{
		{
			ProbeID:               "probe-bridge-1",
			QuestionID:            "q-bridge-1",
			TargetNode:            "Y1",
			DeadlineTick:          deadline,
			RequiredResolverScope: "room-Y",
			RequiredAuthorities:   []string{"room-Y"},
			AcceptableSupportSets: [][]string{{"fact-bridge-xy"}},
			ExpectedAnswer:        "yes",
			AnswerableIntact:      true,
			ScopePin:              "bridge-xy",
		},
	}
	return pkts, probes
}
