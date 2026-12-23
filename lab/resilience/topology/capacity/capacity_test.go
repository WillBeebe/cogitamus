package capacity

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func TestSixSlotAndTrefoil18ExhaustiveVerification(t *testing.T) {
	// Verify all 4 six-slot topologies under equal total link capacity normalization.
	const totalCap = 600
	var bwList []int
	for _, kind := range []string{"star", "ring", "octahedron", "complete"} {
		topo, err := BuildSixSlotTopology(kind, totalCap)
		if err != nil {
			t.Fatalf("BuildSixSlotTopology(%q): %v", kind, err)
		}
		if got := topo.AggregateBandwidthBytesPerTick(); got != totalCap {
			t.Fatalf("six-slot %q aggregate bw=%d != %d", kind, got, totalCap)
		}
		an, err := AnalyzeConnectivity(topo, nil, nil, nil)
		if err != nil {
			t.Fatalf("AnalyzeConnectivity(%q): %v", kind, err)
		}
		if !an.Connected || an.VertexCount != 6 {
			t.Fatalf("six-slot %q unexpected analysis: %+v", kind, an)
		}
		bwList = append(bwList, an.AggregateBandwidth)
	}
	for _, bw := range bwList {
		if bw != totalCap {
			t.Fatalf("normalized 6-slot bw mismatch: %v", bwList)
		}
	}

	// Verify 18-slot Trefoil: 18 vertices, 45 links, degree 5, 24 triangles,
	// 0 disconnected subsets out of 4,047 nonempty subsets <= 4 losses, and 5-neighbor cut.
	tv, err := VerifyTrefoilExhaustive()
	if err != nil {
		t.Fatalf("VerifyTrefoilExhaustive: %v", err)
	}
	if tv.VertexCount != 18 || tv.EdgeCount != 45 || tv.MinDegree != 5 || tv.MaxDegree != 5 || tv.TriangleCount != 24 {
		t.Fatalf("unexpected trefoil counts: %+v", tv)
	}
	if !tv.HealthyConnected || tv.SubsetsCheckedThrough4 != 4047 || tv.DisconnectedThrough4 != 0 || !tv.VerifiedFiveConnected {
		t.Fatalf("trefoil 5-connectivity check failed: %+v", tv)
	}
	if len(tv.FiveNeighborCut) != 5 || tv.FiveNeighborCutConnected || tv.FiveNeighborCutComps != 2 {
		t.Fatalf("trefoil 5-neighbor cut failed: %+v", tv)
	}
}

func TestNormalAndErrorPathsCallerInterface(t *testing.T) {
	// Error Path A (structural/capacity contract error): slot capacity exceeded.
	topo, err := BuildTrefoil18Topology(512, 1, 2048)
	if err != nil {
		t.Fatalf("BuildTrefoil18Topology: %v", err)
	}
	badPlacement := BuildDomainSpreadControlPlacement()
	badPlacement.Homes[spec.SwitchNoise] = [2]string{"X2", "Z3"} // X2 already holds Depth at SlotCapacity=1.
	if err := badPlacement.Validate(topo); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded on overloaded slot, got %v", err)
	}

	// Error Path B (invalid negative bandwidth).
	if _, err := BuildTrefoil18Topology(0, 1, 1024); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for zero bandwidth, got %v", err)
	}

	// Normal path vs runtime error path expressed cleanly via SimulationResult + spec.ViewAnswer.
	attachBaselineCapabilities(&topo)
	pkts := []PacketSpec{
		{
			PacketID:         "pkt-normal",
			Kind:             PacketEvidence,
			SourceNode:       "Y0",
			DestNode:         "X0",
			CreatedTick:      0,
			DeadlineTick:     6,
			SizeBytes:        512,
			FactID:           "obs-normal",
			QuestionID:       "q-normal",
			SourceCapability: CapPrimaryObserver,
		},
	}
	probes := []ProbeSpec{
		{
			ProbeID:               "p-normal",
			QuestionID:            "q-normal",
			TargetNode:            "X0",
			DeadlineTick:          6,
			RequiredResolverScope: "room-X",
			RequiredAuthorities:   []string{"room-X"},
			AcceptableSupportSets: [][]string{{"obs-normal"}},
			ExpectedAnswer:        "left",
			AnswerableIntact:      true,
		},
	}

	// Normal path succeeds with valid ViewAnswer and zero blockers.
	normalRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-normal-check",
		Topology:  topo,
		Faults:    FaultScenario{Name: "healthy"},
		Packets:   pkts,
		Probes:    probes,
		MaxTicks:  20,
	})
	if err != nil {
		t.Fatalf("normal SimulateDelivery: %v", err)
	}
	if normalRes.SucceededProbes != 1 || len(normalRes.ProbeOutcomes) != 1 {
		t.Fatalf("expected 1 succeeded probe on normal path, got %+v", normalRes)
	}
	nDiag := normalRes.ProbeOutcomes[0]
	if !nDiag.Succeeded || nDiag.FirstMissingPrerequisite != nil || len(nDiag.AllBlockers) != 0 {
		t.Fatalf("unexpected blocker on normal path: %+v", nDiag)
	}
	if err := nDiag.ViewAnswer.Validate(); err != nil {
		t.Fatalf("normal ViewAnswer invalid: %v", err)
	}
	if nDiag.ViewAnswer.Answer != "left" || !nDiag.ViewAnswer.OnTime() {
		t.Fatalf("unexpected normal ViewAnswer: %+v", nDiag.ViewAnswer)
	}

	// Runtime error path (authority revoked): expresses failure through AbstentionReason + ViewAnswer + Blockers.
	errRes, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-auth-err-check",
		Topology:  topo,
		Faults:    FaultScenario{Name: "revoked_auth", RevokedAuthorities: []string{"room-X"}},
		Packets:   pkts,
		Probes:    probes,
		MaxTicks:  20,
	})
	if err != nil {
		t.Fatalf("error-path SimulateDelivery: %v", err)
	}
	eDiag := errRes.ProbeOutcomes[0]
	if eDiag.Succeeded || eDiag.FirstMissingPrerequisite == nil || eDiag.FirstMissingPrerequisite.Kind != BlockerMissingAuthority {
		t.Fatalf("expected BlockerMissingAuthority on revoked auth path, got %+v", eDiag)
	}
	if err := eDiag.ViewAnswer.Validate(); err != nil {
		t.Fatalf("error ViewAnswer invalid: %v", err)
	}
	if eDiag.ViewAnswer.Answer != spec.Unknown || eDiag.ViewAnswer.AbstentionReason != spec.AbstainUnauthorizedScope {
		t.Fatalf("unexpected error ViewAnswer abstention: %+v", eDiag.ViewAnswer)
	}
}

func TestExperimentAControlOverlapAndRoutingInvariants(t *testing.T) {
	rep, err := RunExperimentA()
	if err != nil {
		t.Fatalf("RunExperimentA: %v", err)
	}

	inv := rep.Invariants
	if !inv.EqualSlotCapacity || !inv.EqualControlHomesCount || !inv.EqualAggregateBandwidth ||
		!inv.EqualAggregateQueueDepth || !inv.EqualReplicaCopyCount || !inv.EqualRoleCoverage {
		t.Fatalf("Experiment A violated equal-capacity invariants: %+v", inv)
	}
	if len(rep.Arms) != 12 {
		t.Fatalf("expected 12 arms (2 placements x 2 routings x 3 consultations), got %d", len(rep.Arms))
	}

	for _, arm := range rep.Arms {
		if arm.SingleSlotSurvivalRate != 100.0 {
			t.Fatalf("arm %s expected 100%% single-slot survival from dual-homing, got %.2f", arm.ArmID, arm.SingleSlotSurvivalRate)
		}
		if arm.Placement == PlacementDomainSpread && arm.SingleDomainSurvivalRate != 100.0 {
			t.Fatalf("domain-spread arm %s expected 100%% single-domain survival, got %.2f", arm.ArmID, arm.SingleDomainSurvivalRate)
		}
		if arm.Placement == PlacementColocated && arm.SingleDomainSurvivalRate >= 100.0 {
			t.Fatalf("colocated arm %s should suffer under single-domain outages, got %.2f", arm.ArmID, arm.SingleDomainSurvivalRate)
		}
		if arm.Routing == RoutingSeparateLinks && arm.EvidenceOnTimeRate != 100.0 {
			t.Fatalf("separate-links arm %s expected 100%% on-time evidence under replica burst, got %.2f", arm.ArmID, arm.EvidenceOnTimeRate)
		}
		if arm.Routing == RoutingSharedLinks && arm.EvidenceOnTimeRate >= 100.0 {
			t.Fatalf("shared-links arm %s should experience deadline delay under replica burst, got %.2f", arm.ArmID, arm.EvidenceOnTimeRate)
		}
		if arm.ReplicaAndRepairBytes <= 0 {
			t.Fatalf("arm %s must charge replica and repair bytes, got %d", arm.ArmID, arm.ReplicaAndRepairBytes)
		}
	}

	fe := rep.FactorEffects
	if fe.DomainSpreadControlSurvivalGain <= 0 {
		t.Fatalf("expected positive DomainSpreadControlSurvivalGain, got %.2f", fe.DomainSpreadControlSurvivalGain)
	}
	if fe.DomainSpreadUsefulRateGain <= 0 {
		t.Fatalf("expected positive DomainSpreadUsefulRateGain, got %.2f", fe.DomainSpreadUsefulRateGain)
	}
	if fe.SeparateLinksEvidenceOnTimeGain <= 0 || fe.SeparateLinksRepairUsefulGain <= 0 {
		t.Fatalf("expected positive SeparateLinks gains under repair burst, got %+v", fe)
	}
	if fe.SparseExchangeUsefulGain <= 0 || fe.DenseExchangeUsefulGain <= 0 {
		t.Fatalf("expected positive exchange gains over private mode, got %+v", fe)
	}
}

func TestExperimentBCapacityReplayAndMultiBlockers(t *testing.T) {
	rep, err := RunExperimentB()
	if err != nil {
		t.Fatalf("RunExperimentB: %v", err)
	}

	// 1. Connected hub fails deadlines under congestion.
	hub := rep.ConnectedHubCongested.Simulation
	if !hub.TopologyAnalysis.Connected || hub.TopologyAnalysis.LostLinks != 0 || hub.TopologyAnalysis.ComponentCount != 1 {
		t.Fatalf("hub topology must remain fully connected, got %+v", hub.TopologyAnalysis)
	}
	if hub.ExpiredDeadlinePackets == 0 || hub.MeanCongestionDelay <= 0 || hub.SucceededProbes != 0 {
		t.Fatalf("connected hub expected deadline failures under congestion, got exp=%d cong=%.2f ok=%d",
			hub.ExpiredDeadlinePackets, hub.MeanCongestionDelay, hub.SucceededProbes)
	}

	// 2. Trefoil succeeds on identical burst across dispersed paths.
	tref := rep.ConnectedTrefoilBypass.Simulation
	if !tref.TopologyAnalysis.Connected || tref.SucceededProbes != len(tref.ProbeOutcomes) || tref.FailedProbes != 0 {
		t.Fatalf("trefoil bypass expected full probe success, got %+v", tref)
	}

	// 3. Connected bridge fails deadlines and drops queued bytes under replica+evidence burst.
	bridge := rep.ConnectedBridgeCongested.Simulation
	if !bridge.TopologyAnalysis.Connected || bridge.DroppedQueueBytes == 0 || bridge.ExpiredDeadlinePackets == 0 || bridge.SucceededProbes != 0 {
		t.Fatalf("connected bridge expected queue drops & deadline expiry, got dropQ=%d exp=%d ok=%d",
			bridge.DroppedQueueBytes, bridge.ExpiredDeadlinePackets, bridge.SucceededProbes)
	}

	// 4. Simultaneous multi-blocker probe reports BOTH FirstMissingPrerequisite AND all blockers.
	multi := rep.MultiBlockerFailure.Simulation
	if len(multi.ProbeOutcomes) != 1 {
		t.Fatalf("expected 1 probe in multi-blocker scenario, got %d", len(multi.ProbeOutcomes))
	}
	po := multi.ProbeOutcomes[0]
	if po.Succeeded {
		t.Fatalf("expected multi-blocker probe to fail")
	}
	if po.FirstMissingPrerequisite == nil || po.FirstMissingPrerequisite.Kind != BlockerMissingFact {
		t.Fatalf("expected FirstMissingPrerequisite=missing_fact, got %+v", po.FirstMissingPrerequisite)
	}
	seenBlockers := make(map[BlockerKind]bool, len(po.AllBlockers))
	for _, b := range po.AllBlockers {
		seenBlockers[b.Kind] = true
	}
	for _, want := range []BlockerKind{
		BlockerMissingFact,
		BlockerMissingAuthority,
		BlockerOfflineResolver,
		BlockerExpiredDeadline,
	} {
		if !seenBlockers[want] {
			t.Fatalf("multi-blocker probe missing %q in AllBlockers=%+v", want, po.AllBlockers)
		}
	}
}

func TestExperimentCCapabilityMinimalCutsAndCounterexamples(t *testing.T) {
	rep, err := RunExperimentC()
	if err != nil {
		t.Fatalf("RunExperimentC: %v", err)
	}

	// Check minimal cuts cover all 9 required capabilities + CapSupportedAnswer.
	ce1 := rep.Counterexample1
	gotCaps := make(map[Capability]CapabilityMinimalCut, len(ce1.VulnerableMinimalCuts))
	for _, cut := range ce1.VulnerableMinimalCuts {
		gotCaps[cut.Capability] = cut
		if cut.MinimalCutSize <= 0 || !cut.VerifiedMinimal {
			t.Fatalf("capability %s invalid minimal cut: %+v", cut.Capability, cut)
		}
	}
	for _, reqCap := range AllCapabilities() {
		if _, ok := gotCaps[reqCap]; !ok {
			t.Fatalf("missing capability minimal cut for %s", reqCap)
		}
	}

	// Explicit Counterexample 1: 5-vertex-connected Trefoil delivers 0 usable evidence and
	// 0 supported answers when 1 shared vision dependency fails, with 18/18 vertices connected.
	if !ce1.TrefoilVerification.VerifiedFiveConnected {
		t.Fatalf("CE1 Trefoil must be verified 5-connected: %+v", ce1.TrefoilVerification)
	}
	if !ce1.PostFaultConnectivity.Connected || ce1.PostFaultConnectivity.SurvivingVertices != 18 ||
		ce1.PostFaultConnectivity.LostLinks != 0 || ce1.PostFaultConnectivity.MinSurvivingDegree != 5 {
		t.Fatalf("CE1 post-fault topology must have 18/18 vertices connected and 0 lost links: %+v", ce1.PostFaultConnectivity)
	}
	if ce1.PostFaultSimulation.UsableEvidenceBytes != 0 {
		t.Fatalf("CE1 expected 0 usable evidence bytes, got %d", ce1.PostFaultSimulation.UsableEvidenceBytes)
	}
	if ce1.PostFaultGradeReport.UsefulCount != 0 || ce1.PostFaultGradeReport.FalseAnswerCount != 0 || ce1.PostFaultGradeReport.SafeAbstentionCount != 10 {
		t.Fatalf("CE1 expected 0 useful, 0 false, 10 safe abstentions, got %+v", ce1.PostFaultGradeReport)
	}
	saCut := gotCaps[CapSupportedAnswer]
	if saCut.MinimalCutSize != 1 || !saCut.GraphRemainsConnected {
		t.Fatalf("CE1 expected CapSupportedAnswer cut size 1 with connected graph, got %+v", saCut)
	}

	// Verify cross-domain repair ladder increases supported answers & quantifies gain per unit cost.
	if len(ce1.RepairLadder) != 3 {
		t.Fatalf("expected 3 repair ladder steps, got %d", len(ce1.RepairLadder))
	}
	if ce1.RepairLadder[0].WorstCase1DepSupported != 0 || ce1.RepairLadder[1].WorstCase1DepSupported != 4 || ce1.RepairLadder[2].WorstCase1DepSupported != 6 {
		t.Fatalf("unexpected repair ladder progression: %+v", ce1.RepairLadder)
	}
	if ce1.RepairLadder[1].AnswersGainedPerUnitCost <= 0 || ce1.RepairLadder[2].AnswersGainedPerUnitCost <= 0 {
		t.Fatalf("expected positive supported-answers-gained per unit cost: %+v", ce1.RepairLadder)
	}
	if ce1.RepairLadder[2].SupportedAnswerMinCutSize <= ce1.RepairLadder[0].SupportedAnswerMinCutSize {
		t.Fatalf("expected repaired minimal cut size > baseline: %+v", ce1.RepairLadder)
	}

	// Explicit Counterexample 2: 2-component partition where cross-room joins safely
	// abstain while local neighborhood questions succeed with timely citations.
	ce2 := rep.Counterexample2
	if ce2.PartitionConnectivity.Connected || ce2.PartitionConnectivity.ComponentCount != 2 {
		t.Fatalf("CE2 expected disconnected 2-component topology, got %+v", ce2.PartitionConnectivity)
	}
	if ce2.LocalProbesTotal != 6 || ce2.LocalProbesSucceeded != 6 {
		t.Fatalf("CE2 expected 6/6 local probes succeeding, got %d/%d", ce2.LocalProbesSucceeded, ce2.LocalProbesTotal)
	}
	if ce2.CrossRoomJoinsTotal != 4 || ce2.CrossRoomSafeAbstentions != 4 || ce2.CrossRoomFalseAnswers != 0 {
		t.Fatalf("CE2 expected 4/4 cross-room safe abstentions and 0 false answers, got %+v", ce2)
	}
	if ce2.RoomXGradeReport.UsefulCount != 3 || ce2.RoomYGradeReport.UsefulCount != 3 {
		t.Fatalf("CE2 expected 3 local useful answers in each room, got X=%d Y=%d",
			ce2.RoomXGradeReport.UsefulCount, ce2.RoomYGradeReport.UsefulCount)
	}
	for _, cd := range ce2.CrossRoomDiagnostics {
		if cd.Succeeded || cd.FirstMissingPrerequisite == nil || cd.FirstMissingPrerequisite.Kind != BlockerMissingFact {
			t.Fatalf("CE2 cross-room diagnostic unexpected: %+v", cd)
		}
	}
	for _, ld := range ce2.LocalDiagnostics {
		if !ld.Succeeded || len(ld.ViewAnswer.Citations) == 0 || !ld.ViewAnswer.OnTime() {
			t.Fatalf("CE2 local diagnostic expected timely cited success, got %+v", ld)
		}
	}
}

func TestDeterministicExportsAndZeroGlobalRand(t *testing.T) {
	rep1, err := RunFullStudy()
	if err != nil {
		t.Fatalf("RunFullStudy #1: %v", err)
	}
	rep2, err := RunFullStudy()
	if err != nil {
		t.Fatalf("RunFullStudy #2: %v", err)
	}
	if !spec.IsValidSHA256(rep1.CanonicalDigest) || rep1.CanonicalDigest != rep2.CanonicalDigest {
		t.Fatalf("CanonicalDigest not deterministic: %q vs %q", rep1.CanonicalDigest, rep2.CanonicalDigest)
	}

	j1, err := MarshalStudyJSON(rep1)
	if err != nil {
		t.Fatalf("MarshalStudyJSON #1: %v", err)
	}
	j2, err := MarshalStudyJSON(rep2)
	if err != nil {
		t.Fatalf("MarshalStudyJSON #2: %v", err)
	}
	if !bytes.Equal(j1, j2) {
		t.Fatal("MarshalStudyJSON output differed across runs")
	}
	var roundTrip StudyReport
	if err := json.Unmarshal(j1, &roundTrip); err != nil {
		t.Fatalf("Unmarshal study JSON: %v", err)
	}

	cj1, err := MarshalStudyCanonicalJSON(rep1)
	if err != nil {
		t.Fatalf("MarshalStudyCanonicalJSON #1: %v", err)
	}
	cj2, err := MarshalStudyCanonicalJSON(rep2)
	if err != nil {
		t.Fatalf("MarshalStudyCanonicalJSON #2: %v", err)
	}
	if !bytes.Equal(cj1, cj2) {
		t.Fatal("MarshalStudyCanonicalJSON output differed across runs")
	}

	// Verify all CSV helpers parse cleanly and remain byte-identical across runs.
	csvChecks := []struct {
		name string
		fn   func(StudyReport) (string, error)
	}{
		{"expA", func(r StudyReport) (string, error) { return FormatExperimentACSV(r.ExperimentA) }},
		{"expB", func(r StudyReport) (string, error) { return FormatExperimentBCSV(r.ExperimentB) }},
		{"cuts", func(r StudyReport) (string, error) {
			return FormatMinimalCutsCSV(r.ExperimentC.Counterexample1.VulnerableMinimalCuts)
		}},
		{"ce1", func(r StudyReport) (string, error) { return FormatCounterexample1CSV(r.ExperimentC.Counterexample1) }},
		{"ce2", func(r StudyReport) (string, error) { return FormatCounterexample2CSV(r.ExperimentC.Counterexample2) }},
		{"study", FormatStudyCSV},
	}
	for _, cc := range csvChecks {
		s1, err := cc.fn(rep1)
		if err != nil {
			t.Fatalf("%s CSV #1: %v", cc.name, err)
		}
		s2, err := cc.fn(rep2)
		if err != nil {
			t.Fatalf("%s CSV #2: %v", cc.name, err)
		}
		if s1 != s2 {
			t.Fatalf("%s CSV not deterministic", cc.name)
		}
		rows, err := csv.NewReader(strings.NewReader(s1)).ReadAll()
		if err != nil || len(rows) < 2 {
			t.Fatalf("%s CSV invalid/empty: rows=%d err=%v", cc.name, len(rows), err)
		}
	}

	md1 := FormatStudyMarkdown(rep1)
	md2 := FormatStudyMarkdown(rep2)
	if md1 != md2 || !strings.Contains(md1, "Counterexample 1") || !strings.Contains(md1, "Counterexample 2") {
		t.Fatalf("Markdown export invalid or non-deterministic")
	}
	t.Log("\n" + md1)

	// Verify zero global math/rand imports in this package and clean AST blinding across lab/resilience.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	fset := token.NewFileSet()
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		f, err := parser.ParseFile(fset, e.Name(), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("ParseFile(%s): %v", e.Name(), err)
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == "math/rand" {
				t.Fatalf("forbidden global math/rand import in %s", e.Name())
			}
		}
	}

	audit, err := replay.AuditASTAndRandom(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("AuditASTAndRandom: %v", err)
	}
	if len(audit.Violations) != 0 {
		t.Fatalf("blinding violations: %v", audit.Violations)
	}
	if slices.Contains(audit.GlobalRandFiles, "topology/capacity/capacity_test.go") {
		t.Fatalf("unexpected global math/rand in capacity: %v", audit.GlobalRandFiles)
	}
}

func TestSingleBlockerModesAndTopologyValidationErrors(t *testing.T) {
	// Verify invalid topology configurations fail closed with clear typed errors.
	if _, err := BuildSixSlotTopology("unknown-kind", 100); !errors.Is(err, ErrInvalidTopology) {
		t.Fatalf("expected ErrInvalidTopology for unknown 6-slot kind, got %v", err)
	}
	if _, err := BuildSixSlotTopology("complete", 5); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded when total capacity < edge count, got %v", err)
	}
	if _, err := BuildHubBottleneck18Topology(0, 512, 1, 1024); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for zero hub bandwidth, got %v", err)
	}
	if _, err := BuildTwoRoomBridgeTopology(512, 0, 1, 1024); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for zero bridge bandwidth, got %v", err)
	}

	topo, err := BuildTwoRoomBridgeTopology(1024, 512, 1, 2048)
	if err != nil {
		t.Fatalf("BuildTwoRoomBridgeTopology: %v", err)
	}
	attachTwoRoomCapabilities(&topo)

	baseProbe := ProbeSpec{
		ProbeID:               "p-blk",
		QuestionID:            "q-blk",
		TargetNode:            "X0",
		DeadlineTick:          2,
		RequiredResolverScope: "room-X",
		RequiredAuthorities:   []string{"room-X"},
		AcceptableSupportSets: [][]string{{"fact-x1"}},
		ExpectedAnswer:        "cup",
		AnswerableIntact:      true,
	}
	basePkts := []PacketSpec{
		{
			PacketID:     "pkt-blk-1",
			Kind:         PacketEvidence,
			SourceNode:   "X2",
			DestNode:     "X0",
			CreatedTick:  0,
			DeadlineTick: 2,
			SizeBytes:    512,
			FactID:       "fact-x1",
			QuestionID:   "q-blk",
		},
	}

	cases := []struct {
		name      string
		faults    FaultScenario
		pkts      []PacketSpec
		wantFirst BlockerKind
	}{
		{
			name:      "missing_fact_only",
			faults:    FaultScenario{Name: "missing_fact", UnavailableFacts: []string{"fact-x1"}},
			pkts:      basePkts,
			wantFirst: BlockerMissingFact,
		},
		{
			name:   "offline_resolver_only",
			faults: FaultScenario{Name: "offline_resolver", OfflineVertices: []string{"X0"}},
			pkts: []PacketSpec{{
				PacketID:     "pkt-blk-local",
				Kind:         PacketEvidence,
				SourceNode:   "X2",
				DestNode:     "X1",
				CreatedTick:  0,
				DeadlineTick: 2,
				SizeBytes:    512,
				FactID:       "fact-x1",
				QuestionID:   "q-blk",
			}},
			wantFirst: BlockerOfflineResolver,
		},
		{
			name:      "revoked_authority_only",
			faults:    FaultScenario{Name: "revoked_auth", RevokedAuthorities: []string{"room-X"}},
			pkts:      basePkts,
			wantFirst: BlockerMissingAuthority,
		},
		{
			name:   "expired_deadline_only",
			faults: FaultScenario{Name: "late_delivery"},
			pkts: []PacketSpec{{
				PacketID:     "pkt-blk-late",
				Kind:         PacketEvidence,
				SourceNode:   "X2",
				DestNode:     "X0",
				CreatedTick:  2,
				DeadlineTick: 2,
				SizeBytes:    512,
				FactID:       "fact-x1",
				QuestionID:   "q-blk",
			}},
			wantFirst: BlockerExpiredDeadline,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe := baseProbe
			if tc.name == "offline_resolver_only" {
				probe.TargetNode = "X1"
				probe.RequiredAuthorities = nil // isolate resolver outage without X0's authority
			}
			res, err := SimulateDelivery(SimulationInput{
				EpisodeID: "ep-" + tc.name,
				Topology:  topo,
				Faults:    tc.faults,
				Packets:   tc.pkts,
				Probes:    []ProbeSpec{probe},
				MaxTicks:  10,
			})
			if err != nil {
				t.Fatalf("SimulateDelivery(%s): %v", tc.name, err)
			}
			po := res.ProbeOutcomes[0]
			if po.Succeeded || po.FirstMissingPrerequisite == nil || po.FirstMissingPrerequisite.Kind != tc.wantFirst {
				t.Fatalf("%s expected FirstMissingPrerequisite=%s, got %+v (all=%+v)",
					tc.name, tc.wantFirst, po.FirstMissingPrerequisite, po.AllBlockers)
			}
			if err := po.ViewAnswer.Validate(); err != nil {
				t.Fatalf("%s invalid ViewAnswer: %v", tc.name, err)
			}
		})
	}
}
