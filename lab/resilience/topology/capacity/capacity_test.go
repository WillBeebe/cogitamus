package capacity

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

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

func TestReworkRegressionFixes(t *testing.T) {
	topo, err := BuildSixSlotTopology("octahedron", 600)
	if err != nil {
		t.Fatalf("BuildSixSlotTopology: %v", err)
	}
	// Bug 3: negative totalCapacity must return ErrInvalidConfig.
	if _, err := BuildSixSlotTopology("octahedron", -1); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative totalCapacity, got %v", err)
	}
	if _, err := BuildSixSlotTopology("star", -100); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative star totalCapacity, got %v", err)
	}

	// Bug 1: empty support sets / empty fact IDs / negative ProcessingTicks must return ErrInvalidConfig (no panic).
	topo.Vertices[0].Capabilities = []Capability{CapResolver, CapAuthority, CapControlD, CapMemoryReplica}
	topo.Vertices[0].AuthorityScopes = []string{"room-X"}
	topo.Vertices[0].LocalSnapshots = []string{"rep-1"}

	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-empty-set",
		Topology:  topo,
		Probes: []ProbeSpec{{
			ProbeID:               "p-empty-set",
			QuestionID:            "q-empty-set",
			TargetNode:            "S0",
			DeadlineTick:          5,
			AnswerableIntact:      true,
			AcceptableSupportSets: [][]string{{}},
		}},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for empty support set entry, got %v", err)
	}

	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-blank-fact",
		Topology:  topo,
		Probes: []ProbeSpec{{
			ProbeID:               "p-blank-fact",
			QuestionID:            "q-blank-fact",
			TargetNode:            "S0",
			DeadlineTick:          5,
			AnswerableIntact:      true,
			AcceptableSupportSets: [][]string{{"  "}},
		}},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for blank fact ID in support set, got %v", err)
	}

	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-neg-proc",
		Topology:  topo,
		Probes: []ProbeSpec{{
			ProbeID:               "p-neg-proc",
			QuestionID:            "q-neg-proc",
			TargetNode:            "S0",
			DeadlineTick:          5,
			ProcessingTicks:       -1,
			AnswerableIntact:      true,
			AcceptableSupportSets: [][]string{{"f1"}},
		}},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for negative ProcessingTicks, got %v", err)
	}

	// Direct diagnoseProbe call with degenerate support set must not panic.
	diag := diagnoseProbe(
		ProbeSpec{
			ProbeID:               "p-direct",
			QuestionID:            "q-direct",
			TargetNode:            "S0",
			DeadlineTick:          5,
			AnswerableIntact:      true,
			AcceptableSupportSets: [][]string{{}},
		},
		"ep-direct",
		SimulationInput{Topology: topo},
		nil,
		map[string]VertexSpec{"S0": topo.Vertices[0]},
		map[string]bool{"S0": true},
		map[string]map[Capability]bool{"S0": {CapResolver: true}},
		map[string]int{"S0": 0},
		map[string]bool{},
		map[string]bool{},
	)
	if diag.Succeeded || diag.FirstMissingPrerequisite == nil {
		t.Fatalf("expected non-panicking failure diagnostic, got %+v", diag)
	}

	// Bug 2: fastCanDeliverSupportedAnswer matches SimulateDelivery on empty ResolverScopes,
	// RequiredControls, RequiredReplicas, DeadlineTick <= 0, and DeadlineTick > 40.
	topoCut, err := BuildSixSlotTopology("octahedron", 600)
	if err != nil {
		t.Fatalf("BuildSixSlotTopology: %v", err)
	}
	// S0: CapResolver with empty ResolverScopes (allowed in SimulateDelivery), CapAuthority.
	topoCut.Vertices[0].Capabilities = []Capability{CapResolver, CapAuthority}
	topoCut.Vertices[0].AuthorityScopes = []string{"room-X"}
	// S1: CapControlD (only provider of SwitchDepth).
	topoCut.Vertices[1].Capabilities = []Capability{CapControlD}
	// S2: CapMemoryReplica hosting rep-local.
	topoCut.Vertices[2].Capabilities = []Capability{CapMemoryReplica}
	topoCut.Vertices[2].LocalSnapshots = []string{"rep-local"}

	vMap := make(map[string]VertexSpec, len(topoCut.Vertices))
	for _, v := range topoCut.Vertices {
		vMap[v.ID] = v
	}

	baseMinInput := MinimalCutInput{
		Topology:       topoCut,
		LocalSnapshots: map[string][]string{"S0": {"fact-local"}},
		Probes: []ProbeSpec{{
			ProbeID:               "p-match",
			QuestionID:            "q-match",
			TargetNode:            "S0",
			DeadlineTick:          50, // > 40 to also verify MaxTicks: 0 auto-sizing
			RequiredResolverScope: "room-X",
			RequiredAuthorities:   []string{"room-X"},
			RequiredControls:      []spec.SwitchRole{spec.SwitchDepth},
			RequiredReplicas:      []string{"rep-local"},
			AcceptableSupportSets: [][]string{{"fact-local"}},
			ExpectedAnswer:        "yes",
			AnswerableIntact:      true,
		}},
	}

	// Healthy: empty ResolverScopes + RequiredControls + RequiredReplicas + DeadlineTick 50 must pass both.
	if !fastCanDeliverSupportedAnswer(baseMinInput, vMap, nil, nil) {
		t.Fatal("fastCanDeliverSupportedAnswer failed on healthy probe with empty ResolverScopes")
	}
	healthySim, err := SimulateDelivery(SimulationInput{
		EpisodeID:      "ep-match-ok",
		Topology:       topoCut,
		Probes:         baseMinInput.Probes,
		LocalSnapshots: baseMinInput.LocalSnapshots,
		MaxTicks:       0,
	})
	if err != nil || healthySim.SucceededProbes != 1 {
		t.Fatalf("SimulateDelivery healthy mismatch: sim=%+v err=%v", healthySim, err)
	}

	// Taking S1 offline removes SwitchDepth: both must fail.
	if fastCanDeliverSupportedAnswer(baseMinInput, vMap, []string{"S1"}, nil) {
		t.Fatal("fastCanDeliverSupportedAnswer passed when RequiredControls SwitchDepth (S1) is offline")
	}
	// Taking S2 offline removes RequiredReplicas rep-local: both must fail.
	if fastCanDeliverSupportedAnswer(baseMinInput, vMap, []string{"S2"}, nil) {
		t.Fatal("fastCanDeliverSupportedAnswer passed when RequiredReplicas rep-local (S2) is offline")
	}

	// DeadlineTick <= 0 with LocalSnapshots must fail in both.
	zeroDLInput := baseMinInput
	zeroDLInput.Probes = []ProbeSpec{baseMinInput.Probes[0]}
	zeroDLInput.Probes[0].DeadlineTick = 0
	if fastCanDeliverSupportedAnswer(zeroDLInput, vMap, nil, nil) {
		t.Fatal("fastCanDeliverSupportedAnswer passed with DeadlineTick <= 0 on LocalSnapshots")
	}

	// DeadlineTick = 50 with a packet created at tick 42 must succeed under MaxTicks: 0.
	latePktInput := MinimalCutInput{
		Topology: topoCut,
		Packets: []PacketSpec{{
			PacketID:     "pkt-late-42",
			Kind:         PacketEvidence,
			SourceNode:   "S3",
			DestNode:     "S0",
			CreatedTick:  42,
			DeadlineTick: 50,
			SizeBytes:    256,
			FactID:       "fact-late",
			QuestionID:   "q-late",
		}},
		Probes: []ProbeSpec{{
			ProbeID:               "p-late",
			QuestionID:            "q-late",
			TargetNode:            "S0",
			DeadlineTick:          50,
			RequiredResolverScope: "room-X",
			RequiredAuthorities:   []string{"room-X"},
			RequiredControls:      []spec.SwitchRole{spec.SwitchDepth},
			AcceptableSupportSets: [][]string{{"fact-late"}},
			ExpectedAnswer:        "yes",
			AnswerableIntact:      true,
		}},
	}
	cuts, err := FindCapabilityMinimalCuts(latePktInput)
	if err != nil {
		t.Fatalf("FindCapabilityMinimalCuts(latePktInput): %v", err)
	}
	var foundSA bool
	for _, c := range cuts {
		if c.Capability == CapSupportedAnswer {
			foundSA = true
			if c.MinimalCutSize != 1 || !c.VerifiedMinimal {
				t.Fatalf("expected minimal cut size 1 for late packet scenario, got %+v", c)
			}
		}
	}
	if !foundSA {
		t.Fatal("missing CapSupportedAnswer in minimal cuts")
	}
}

func TestReworkGen3MinimalCutValidationAndParity(t *testing.T) {
	// 1. Non-minimal vertex cut under ScopeBaseCutsToReader must evaluate TargetReaderNode (k=1)
	// before accepting a size-2 provider cut.
	spreadTopo, err := BuildTrefoilRoutedTopology(
		RoutingSharedLinks,
		512,
		1,
		2048,
		BuildDomainSpreadControlPlacement(),
	)
	if err != nil {
		t.Fatalf("BuildTrefoilRoutedTopology: %v", err)
	}
	scopedCuts, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:              spreadTopo,
		TargetReaderNode:      "X0",
		ScopeBaseCutsToReader: true,
	})
	if err != nil {
		t.Fatalf("FindCapabilityMinimalCuts(scoped): %v", err)
	}
	for _, cut := range scopedCuts {
		if cut.Capability == CapSupportedAnswer {
			continue
		}
		if cut.MinimalCutSize != 1 || cut.VertexCutSize != 1 || !cut.VerifiedMinimal {
			t.Fatalf("scoped %s expected minimal vertex cut size 1, got %+v", cut.Capability, cut)
		}
		if cut.Capability == CapControlD && !slices.Equal(cut.VertexCutUnits, []string{"X0"}) {
			t.Fatalf("scoped CapControlD expected vertex cut [X0], got %v", cut.VertexCutUnits)
		}
	}

	unscopedCuts, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:              spreadTopo,
		TargetReaderNode:      "X0",
		ScopeBaseCutsToReader: false,
	})
	if err != nil {
		t.Fatalf("FindCapabilityMinimalCuts(unscoped): %v", err)
	}
	for _, cut := range unscopedCuts {
		if cut.Capability == CapControlD {
			if cut.VertexCutSize != 2 || !cut.VerifiedMinimal {
				t.Fatalf("unscoped CapControlD expected vertex cut size 2, got %+v", cut)
			}
		}
	}

	// 2a. fastCanDeliverSupportedAnswer parity with SimulateDelivery on PacketSpec.DeadlineTick.
	topoLat2, err := BuildSixSlotTopology("octahedron", 600) // 12 links * 50 B/tick
	if err != nil {
		t.Fatalf("BuildSixSlotTopology: %v", err)
	}
	for i := range topoLat2.Links {
		topoLat2.Links[i].LatencyTicks = 2
	}
	topoLat2.Vertices[0].Capabilities = []Capability{CapResolver, CapAuthority}
	topoLat2.Vertices[0].AuthorityScopes = []string{"room-X"}
	topoLat2.Vertices[1].Capabilities = []Capability{CapPrimaryObserver}
	vMapLat2 := make(map[string]VertexSpec, len(topoLat2.Vertices))
	for _, v := range topoLat2.Vertices {
		vMapLat2[v.ID] = v
	}

	for _, pktQID := range []string{"q1", ""} {
		in := MinimalCutInput{
			Topology: topoLat2,
			Packets: []PacketSpec{{
				PacketID:     "pkt-exp-dl",
				Kind:         PacketEvidence,
				SourceNode:   "S1",
				DestNode:     "S0",
				CreatedTick:  0,
				DeadlineTick: 1,
				SizeBytes:    50,
				FactID:       "f1",
				QuestionID:   pktQID,
			}},
			Probes: []ProbeSpec{{
				ProbeID:               "p1",
				QuestionID:            "q1",
				TargetNode:            "S0",
				DeadlineTick:          5,
				RequiredAuthorities:   []string{"room-X"},
				AcceptableSupportSets: [][]string{{"f1"}},
				ExpectedAnswer:        "yes",
				AnswerableIntact:      true,
			}},
		}
		sim, err := SimulateDelivery(SimulationInput{
			EpisodeID: "ep-pkt-dl",
			Topology:  in.Topology,
			Packets:   in.Packets,
			Probes:    in.Probes,
		})
		if err != nil {
			t.Fatalf("SimulateDelivery(pktQID=%q): %v", pktQID, err)
		}
		if sim.SucceededProbes != 0 || sim.ProbeOutcomes[0].FirstMissingPrerequisite == nil ||
			sim.ProbeOutcomes[0].FirstMissingPrerequisite.Kind != BlockerExpiredDeadline {
			t.Fatalf("expected BlockerExpiredDeadline for pktQID=%q, got %+v", pktQID, sim.ProbeOutcomes[0])
		}
		if fastCanDeliverSupportedAnswer(in, vMapLat2, nil, nil) {
			t.Fatalf("fastCanDeliverSupportedAnswer returned true for expired packet (pktQID=%q)", pktQID)
		}
	}

	// 2b. Per-hop serialization delay parity when SizeBytes > bw and len(offV) >= 3.
	topoSer, err := BuildSixSlotTopology("octahedron", 600) // 50 B/tick per link, lat=1
	if err != nil {
		t.Fatalf("BuildSixSlotTopology: %v", err)
	}
	topoSer.Vertices[0].Capabilities = []Capability{CapResolver, CapAuthority}
	topoSer.Vertices[0].AuthorityScopes = []string{"room-X"}
	topoSer.Vertices[1].Capabilities = []Capability{CapPrimaryObserver}
	topoSer.Vertices[2].Capabilities = []Capability{CapMemoryReplica}
	vMapSer := make(map[string]VertexSpec, len(topoSer.Vertices))
	for _, v := range topoSer.Vertices {
		vMapSer[v.ID] = v
	}
	// SizeBytes=200 over bw=50 takes 4 serialization ticks + 1 lat - 1 = arrival tick 4.
	// With ProbeSpec.DeadlineTick=3 and 3 offline unrelated vertices (S3, S4, S5),
	// SimulateDelivery fails and fastCanDeliverSupportedAnswer must also return false.
	serInput := MinimalCutInput{
		Topology: topoSer,
		Packets: []PacketSpec{
			{
				PacketID:     "pkt-ser-evid",
				Kind:         PacketEvidence,
				SourceNode:   "S1",
				DestNode:     "S0",
				CreatedTick:  0,
				DeadlineTick: 5,
				SizeBytes:    200,
				FactID:       "f-ser",
				QuestionID:   "q-ser",
			},
			{
				PacketID:     "pkt-ser-rep",
				Kind:         PacketReplica,
				SourceNode:   "S2",
				DestNode:     "S0",
				CreatedTick:  0,
				DeadlineTick: 2,
				SizeBytes:    200, // arrives at tick 4 > packet deadline 2
				ReplicaID:    "rep-ser",
			},
		},
		Probes: []ProbeSpec{{
			ProbeID:               "p-ser",
			QuestionID:            "q-ser",
			TargetNode:            "S0",
			DeadlineTick:          3,
			RequiredAuthorities:   []string{"room-X"},
			AcceptableSupportSets: [][]string{{"f-ser"}},
			ExpectedAnswer:        "yes",
			AnswerableIntact:      true,
		}},
	}
	off3 := []string{"S3", "S4", "S5"}
	simSer, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-ser",
		Topology:  serInput.Topology,
		Faults:    FaultScenario{Name: "off3", OfflineVertices: off3},
		Packets:   serInput.Packets,
		Probes:    serInput.Probes,
	})
	if err != nil {
		t.Fatalf("SimulateDelivery(ser): %v", err)
	}
	if simSer.SucceededProbes != 0 {
		t.Fatalf("expected 0 succeeded probes under serialization delay, got %+v", simSer.ProbeOutcomes[0])
	}
	if fastCanDeliverSupportedAnswer(serInput, vMapSer, off3, nil) {
		t.Fatal("fastCanDeliverSupportedAnswer ignored serialization delay for len(offV) >= 3")
	}
	// Also test replica packet expiration when probe deadline is generous (DeadlineTick=10).
	repSerInput := serInput
	repSerInput.Probes = []ProbeSpec{{
		ProbeID:               "p-rep-ser",
		QuestionID:            "q-rep-ser",
		TargetNode:            "S0",
		DeadlineTick:          10,
		RequiredAuthorities:   []string{"room-X"},
		RequiredReplicas:      []string{"rep-ser"},
		AcceptableSupportSets: [][]string{{"f-ser"}},
		ExpectedAnswer:        "yes",
		AnswerableIntact:      true,
	}}
	repSim, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-rep-ser",
		Topology:  repSerInput.Topology,
		Packets:   repSerInput.Packets,
		Probes:    repSerInput.Probes,
	})
	if err != nil {
		t.Fatalf("SimulateDelivery(rep-ser): %v", err)
	}
	if repSim.SucceededProbes != 0 || repSim.ProbeOutcomes[0].FirstMissingPrerequisite == nil ||
		repSim.ProbeOutcomes[0].FirstMissingPrerequisite.Kind != BlockerExpiredDeadline {
		t.Fatalf("expected expired replica deadline blocker, got %+v", repSim.ProbeOutcomes[0])
	}
	if fastCanDeliverSupportedAnswer(repSerInput, vMapSer, nil, nil) {
		t.Fatal("fastCanDeliverSupportedAnswer accepted expired PacketReplica")
	}

	// 3. Negative-value rejections & ProbeSpec/Topology validation.
	validProbe := ProbeSpec{
		ProbeID:               "p-ok",
		QuestionID:            "q-ok",
		TargetNode:            "S0",
		DeadlineTick:          5,
		RequiredAuthorities:   []string{"room-X"},
		AcceptableSupportSets: [][]string{{"f1"}},
		ExpectedAnswer:        "yes",
		AnswerableIntact:      true,
	}
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-neg-maxticks",
		Topology:  topoSer,
		Probes:    []ProbeSpec{validProbe},
		MaxTicks:  -1,
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for MaxTicks < 0, got %v", err)
	}
	negDLProbe := validProbe
	negDLProbe.DeadlineTick = -1
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-neg-prdl",
		Topology:  topoSer,
		Probes:    []ProbeSpec{negDLProbe},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for ProbeSpec.DeadlineTick < 0, got %v", err)
	}
	if _, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:         topoSer,
		MaxVertexSearchK: -1,
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for MaxVertexSearchK < 0, got %v", err)
	}
	badScopeProbe := validProbe
	badScopeProbe.ScopePin = "bad scope"
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-bad-scope",
		Topology:  topoSer,
		Probes:    []ProbeSpec{badScopeProbe},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid ScopePin, got %v", err)
	}
	dupFactProbe := validProbe
	dupFactProbe.AcceptableSupportSets = [][]string{{"f1", "f1"}}
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-dup-fact",
		Topology:  topoSer,
		Probes:    []ProbeSpec{dupFactProbe},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for duplicate fact id in support set, got %v", err)
	}
	badFactIDProbe := validProbe
	badFactIDProbe.AcceptableSupportSets = [][]string{{"bad id"}}
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-bad-factid",
		Topology:  topoSer,
		Probes:    []ProbeSpec{badFactIDProbe},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid fact id in support set, got %v", err)
	}
	if _, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology: topoSer,
		Probes:   []ProbeSpec{badScopeProbe},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig in FindCapabilityMinimalCuts for invalid ScopePin, got %v", err)
	}

	// TopologySpec.Validate must reject undeclared vertex Dependencies & CapabilityDeps even when len(t.Dependencies)==0.
	topoBadDep, _ := BuildSixSlotTopology("octahedron", 600)
	topoBadDep.Vertices[0].Dependencies = []string{"undeclared-dep"}
	if err := topoBadDep.Validate(); !errors.Is(err, ErrInvalidTopology) {
		t.Fatalf("expected ErrInvalidTopology for undeclared vertex dependency, got %v", err)
	}
	topoBadCapDep, _ := BuildSixSlotTopology("octahedron", 600)
	topoBadCapDep.Vertices[0].Capabilities = []Capability{CapPrimaryObserver}
	topoBadCapDep.Vertices[0].CapabilityDeps = map[Capability][]string{
		CapPrimaryObserver: {"undeclared-cap-dep"},
	}
	if err := topoBadCapDep.Validate(); !errors.Is(err, ErrInvalidTopology) {
		t.Fatalf("expected ErrInvalidTopology for undeclared capability dependency, got %v", err)
	}
}

func TestReworkGen4Fixes(t *testing.T) {
	// 1. Defect 1: FindCapabilityMinimalCuts must not blow up 2^|D|-1 on 19-dep DomainSpread Trefoil + X0 snapshot probe.
	spreadTopo, err := BuildTrefoilRoutedTopology(
		RoutingSharedLinks,
		512,
		1,
		2048,
		BuildDomainSpreadControlPlacement(),
	)
	if err != nil {
		t.Fatalf("BuildTrefoilRoutedTopology: %v", err)
	}
	start := time.Now()
	cuts, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:         spreadTopo,
		TargetReaderNode: "X0",
		LocalSnapshots:   map[string][]string{"X0": {"obs-1"}},
		Probes: []ProbeSpec{{
			ProbeID:               "p-fast-x0",
			QuestionID:            "q-fast-x0",
			TargetNode:            "X0",
			DeadlineTick:          5,
			AcceptableSupportSets: [][]string{{"obs-1"}},
			ExpectedAnswer:        "yes",
			AnswerableIntact:      true,
		}},
	})
	if err != nil {
		t.Fatalf("FindCapabilityMinimalCuts(19-dep X0 probe): %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("FindCapabilityMinimalCuts(19-dep) took too long (%v), possible exponential blowup", elapsed)
	}
	var foundSA bool
	for _, c := range cuts {
		if c.Capability == CapSupportedAnswer {
			foundSA = true
			if c.DependencyCutSize != 0 || c.VertexCutSize != 1 || !slices.Equal(c.VertexCutUnits, []string{"X0"}) || !c.VerifiedMinimal {
				t.Fatalf("unexpected CapSupportedAnswer cut for X0 snapshot probe: %+v", c)
			}
		}
	}
	if !foundSA {
		t.Fatal("missing CapSupportedAnswer in cuts")
	}

	// 2. Defect 2: fastCanDeliverSupportedAnswer vs SimulateDelivery parity when CapMemoryReplica
	// in targetComp holds repID in LocalSnapshots AND a PacketReplica for repID expires.
	topoRep, err := BuildSixSlotTopology("octahedron", 600) // 50 B/tick per link, lat=1
	if err != nil {
		t.Fatalf("BuildSixSlotTopology: %v", err)
	}
	topoRep.Vertices[0].Capabilities = []Capability{CapResolver, CapAuthority}
	topoRep.Vertices[0].AuthorityScopes = []string{"room-X"}
	topoRep.Vertices[1].Capabilities = []Capability{CapPrimaryObserver}
	topoRep.Vertices[2].Capabilities = []Capability{CapMemoryReplica}
	topoRep.Vertices[2].LocalSnapshots = []string{"rep-shared"}
	vMapRep := make(map[string]VertexSpec, len(topoRep.Vertices))
	for _, v := range topoRep.Vertices {
		vMapRep[v.ID] = v
	}

	repIn := MinimalCutInput{
		Topology:       topoRep,
		LocalSnapshots: map[string][]string{"S0": {"f-local"}},
		Packets: []PacketSpec{{
			PacketID:     "pkt-rep-exp",
			Kind:         PacketReplica,
			SourceNode:   "S2",
			DestNode:     "S0",
			CreatedTick:  0,
			DeadlineTick: 2,
			SizeBytes:    200, // arrives at tick 4 > packet deadline 2
			ReplicaID:    "rep-shared",
		}},
		Probes: []ProbeSpec{{
			ProbeID:               "p-rep-local",
			QuestionID:            "q-rep-local",
			TargetNode:            "S0",
			DeadlineTick:          10,
			RequiredAuthorities:   []string{"room-X"},
			RequiredReplicas:      []string{"rep-shared"},
			AcceptableSupportSets: [][]string{{"f-local"}},
			ExpectedAnswer:        "yes",
			AnswerableIntact:      true,
		}},
	}
	simRep, err := SimulateDelivery(SimulationInput{
		EpisodeID:      "ep-rep-parity",
		Topology:       repIn.Topology,
		Packets:        repIn.Packets,
		Probes:         repIn.Probes,
		LocalSnapshots: repIn.LocalSnapshots,
	})
	if err != nil {
		t.Fatalf("SimulateDelivery(rep-parity): %v", err)
	}
	fastRepOK := fastCanDeliverSupportedAnswer(repIn, vMapRep, nil, nil)
	if (simRep.SucceededProbes > 0) != fastRepOK || !fastRepOK {
		t.Fatalf("parity mismatch on LocalSnapshots+expired PacketReplica: simSucceeded=%d fast=%v diag=%+v",
			simRep.SucceededProbes, fastRepOK, simRep.ProbeOutcomes[0])
	}

	// 3a. Auto-MaxTicks:0 must include CreatedTick so CreatedTick=80, DeadlineTick=0 delivers instead of dropping.
	simLateCreated, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-created-80",
		Topology:  topoRep,
		Packets: []PacketSpec{{
			PacketID:     "pkt-created-80",
			Kind:         PacketEvidence,
			SourceNode:   "S1",
			DestNode:     "S0",
			CreatedTick:  80,
			DeadlineTick: 0,
			SizeBytes:    50,
			FactID:       "f-80",
			QuestionID:   "q-80",
		}},
		MaxTicks: 0,
	})
	if err != nil {
		t.Fatalf("SimulateDelivery(CreatedTick=80): %v", err)
	}
	if simLateCreated.DeliveredPackets != 1 || simLateCreated.DroppedPackets != 0 {
		t.Fatalf("expected CreatedTick=80 DeadlineTick=0 packet delivered under MaxTicks:0, got %+v", simLateCreated.PacketOutcomes)
	}

	// 3b. FindCapabilityMinimalCuts must reject invalid or unknown TargetReaderNode.
	for _, badReader := range []string{"unknown-node", "bad reader id"} {
		if _, err := FindCapabilityMinimalCuts(MinimalCutInput{
			Topology:              topoRep,
			TargetReaderNode:      badReader,
			ScopeBaseCutsToReader: true,
		}); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig for TargetReaderNode=%q, got %v", badReader, err)
		}
	}

	// 3c. Sibling validations: NaN/Inf UnitCost, duplicate ProbeID/QuestionID, invalid RequiredControls, invalid ExpectedAnswer.
	for _, badCost := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		dep := PhysicalDependency{ID: "dep-bad-cost", Kind: DepService, Domain: "d", UnitCost: badCost}
		if err := dep.Validate(); !errors.Is(err, ErrInvalidTopology) {
			t.Fatalf("expected ErrInvalidTopology for UnitCost=%v, got %v", badCost, err)
		}
	}

	pOK := ProbeSpec{
		ProbeID:               "p1",
		QuestionID:            "q1",
		TargetNode:            "S0",
		DeadlineTick:          5,
		AcceptableSupportSets: [][]string{{"f1"}},
		ExpectedAnswer:        "yes",
		AnswerableIntact:      true,
	}
	pDupProbe := pOK
	pDupProbe.QuestionID = "q2"
	if _, err := SimulateDelivery(SimulationInput{EpisodeID: "ep-dup-p", Topology: topoRep, Probes: []ProbeSpec{pOK, pDupProbe}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for duplicate ProbeID, got %v", err)
	}
	pDupQ := pOK
	pDupQ.ProbeID = "p2"
	if _, err := SimulateDelivery(SimulationInput{EpisodeID: "ep-dup-q", Topology: topoRep, Probes: []ProbeSpec{pOK, pDupQ}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for duplicate QuestionID, got %v", err)
	}

	pBadCtrl := pOK
	pBadCtrl.RequiredControls = []spec.SwitchRole{"Z"}
	if _, err := SimulateDelivery(SimulationInput{EpisodeID: "ep-bad-ctrl", Topology: topoRep, Probes: []ProbeSpec{pBadCtrl}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid RequiredControls, got %v", err)
	}

	for _, badAns := range []string{"bogus-answer", spec.Unknown} {
		pBadAns := pOK
		pBadAns.ExpectedAnswer = badAns
		if _, err := SimulateDelivery(SimulationInput{EpisodeID: "ep-bad-ans", Topology: topoRep, Probes: []ProbeSpec{pBadAns}}); !errors.Is(err, ErrInvalidConfig) {
			t.Fatalf("expected ErrInvalidConfig for ExpectedAnswer=%q on answerable probe, got %v", badAns, err)
		}
	}
	pUnansBad := ProbeSpec{
		ProbeID:          "p-unans",
		QuestionID:       "q-unans",
		TargetNode:       "S0",
		DeadlineTick:     5,
		ExpectedAnswer:   "yes",
		AnswerableIntact: false,
	}
	if _, err := SimulateDelivery(SimulationInput{EpisodeID: "ep-unans-bad", Topology: topoRep, Probes: []ProbeSpec{pUnansBad}}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for ExpectedAnswer=yes on unanswerable probe, got %v", err)
	}

	// Direct diagnoseProbe call must not silently ignore invalid RequiredControls or rewrite invalid ExpectedAnswer to "yes".
	diagBad := diagnoseProbe(
		pBadCtrl,
		"ep-diag-bad",
		SimulationInput{Topology: topoRep, LocalSnapshots: map[string][]string{"S0": {"f1"}}},
		nil,
		vMapRep,
		map[string]bool{"S0": true},
		map[string]map[Capability]bool{"S0": {CapResolver: true}},
		map[string]int{"S0": 0},
		map[string]bool{},
		map[string]bool{},
	)
	if diagBad.Succeeded || diagBad.FirstMissingPrerequisite == nil || diagBad.FirstMissingPrerequisite.Kind != BlockerControlUnavailable {
		t.Fatalf("direct diagnoseProbe should fail with BlockerControlUnavailable on invalid control, got %+v", diagBad)
	}
	pDirectBadAns := pOK
	pDirectBadAns.ExpectedAnswer = "bogus-answer"
	diagBadAns := diagnoseProbe(
		pDirectBadAns,
		"ep-diag-badans",
		SimulationInput{Topology: topoRep, LocalSnapshots: map[string][]string{"S0": {"f1"}}},
		nil,
		vMapRep,
		map[string]bool{"S0": true},
		map[string]map[Capability]bool{"S0": {CapResolver: true}},
		map[string]int{"S0": 0},
		map[string]bool{},
		map[string]bool{},
	)
	if diagBadAns.ViewAnswer.Answer == "yes" {
		t.Fatalf("direct diagnoseProbe must not rewrite invalid ExpectedAnswer to 'yes', got %+v", diagBadAns.ViewAnswer)
	}
}

func TestScopedResolverCutAndPacketValidation(t *testing.T) {
	// (a) 3-node S0--S1--S2 scoped-resolver cut:
	// S0 only has CapResolver scoped to "room-X"; probe requires "room-Y", which is only
	// hosted on S2 behind S1 (bound to "dep-bridge"). relevantSupportedAnswerDeps must
	// mark S0's component as needing remote reachability so DependencyCutSize == 1 ("dep-bridge").
	topo := TopologySpec{
		Name: "three-node-scoped-resolver",
		Dependencies: []PhysicalDependency{
			{ID: "dep-bridge", Kind: DepHost, Domain: "bridge", Label: "bridge host", UnitCost: 1},
		},
		Vertices: []VertexSpec{
			{
				ID:             "S0",
				Neighborhood:   NeighborhoodX,
				LocalIndex:     0,
				Capabilities:   []Capability{CapResolver},
				ResolverScopes: []string{"room-X"},
			},
			{
				ID:           "S1",
				Neighborhood: NeighborhoodX,
				LocalIndex:   1,
				Dependencies: []string{"dep-bridge"},
			},
			{
				ID:             "S2",
				Neighborhood:   NeighborhoodY,
				LocalIndex:     0,
				Capabilities:   []Capability{CapResolver},
				ResolverScopes: []string{"room-Y"},
			},
		},
		Links: []LinkSpec{
			{ID: "l-01", From: "S0", To: "S1", BandwidthBytesPerTick: 512, LatencyTicks: 1, QueueCapacityBytes: 1024, Plane: PlaneShared, Bidirectional: true},
			{ID: "l-12", From: "S1", To: "S2", BandwidthBytesPerTick: 512, LatencyTicks: 1, QueueCapacityBytes: 1024, Plane: PlaneShared, Bidirectional: true},
		},
	}
	probeY := ProbeSpec{
		ProbeID:               "p-scoped-y",
		QuestionID:            "q-scoped-y",
		TargetNode:            "S0",
		DeadlineTick:          5,
		RequiredResolverScope: "room-Y",
		AcceptableSupportSets: [][]string{{"obs-local"}},
		ExpectedAnswer:        "yes",
		AnswerableIntact:      true,
	}
	snapshots := map[string][]string{"S0": {"obs-local"}}

	// Intact simulation must succeed using remote S2 resolver; losing dep-bridge must fail with BlockerOfflineResolver.
	simOK, err := SimulateDelivery(SimulationInput{
		EpisodeID:      "ep-scoped-ok",
		Topology:       topo,
		Probes:         []ProbeSpec{probeY},
		LocalSnapshots: snapshots,
	})
	if err != nil || simOK.SucceededProbes != 1 {
		t.Fatalf("expected intact scoped-resolver simulation to succeed, got sim=%+v err=%v", simOK, err)
	}
	simCut, err := SimulateDelivery(SimulationInput{
		EpisodeID:      "ep-scoped-cut",
		Topology:       topo,
		Faults:         FaultScenario{Name: "lose-bridge", OfflineDependencies: []string{"dep-bridge"}},
		Probes:         []ProbeSpec{probeY},
		LocalSnapshots: snapshots,
	})
	if err != nil {
		t.Fatalf("SimulateDelivery(lose-bridge): %v", err)
	}
	if simCut.SucceededProbes != 0 || simCut.ProbeOutcomes[0].FirstMissingPrerequisite == nil ||
		simCut.ProbeOutcomes[0].FirstMissingPrerequisite.Kind != BlockerOfflineResolver {
		t.Fatalf("expected BlockerOfflineResolver when dep-bridge fails, got %+v", simCut.ProbeOutcomes[0])
	}

	cuts, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:       topo,
		Probes:         []ProbeSpec{probeY},
		LocalSnapshots: snapshots,
	})
	if err != nil {
		t.Fatalf("FindCapabilityMinimalCuts(scoped-resolver): %v", err)
	}
	var saCut CapabilityMinimalCut
	var foundSA bool
	for _, c := range cuts {
		if c.Capability == CapSupportedAnswer {
			saCut = c
			foundSA = true
			break
		}
	}
	if !foundSA || saCut.DependencyCutSize != 1 || !slices.Equal(saCut.DependencyCutUnits, []string{"dep-bridge"}) || !saCut.VerifiedMinimal {
		t.Fatalf("expected CapSupportedAnswer DependencyCutSize=1 [dep-bridge], got found=%v cut=%+v", foundSA, saCut)
	}

	// Nearest exception: when S0 matches the probe's scope ("room-X"), dep-bridge is NOT a cut.
	probeX := probeY
	probeX.RequiredResolverScope = "room-X"
	cutsLocal, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology:       topo,
		Probes:         []ProbeSpec{probeX},
		LocalSnapshots: snapshots,
	})
	if err != nil {
		t.Fatalf("FindCapabilityMinimalCuts(local-scope): %v", err)
	}
	for _, c := range cutsLocal {
		if c.Capability == CapSupportedAnswer && c.DependencyCutSize != 0 {
			t.Fatalf("expected DependencyCutSize=0 when S0 matches RequiredResolverScope, got %+v", c)
		}
	}

	// (b) PacketSpec.Validate() rejects invalid non-empty ControlRole ("Z") and unknown non-empty SourceCapability,
	// and sourceCapabilityHealthy returns false instead of falling through.
	basePkt := PacketSpec{
		PacketID:     "pkt-valid",
		Kind:         PacketControlChallenge,
		SourceNode:   "S0",
		DestNode:     "S1",
		CreatedTick:  0,
		DeadlineTick: 5,
		SizeBytes:    64,
		ControlRole:  spec.SwitchDepth,
	}
	if err := basePkt.Validate(); err != nil {
		t.Fatalf("expected valid ControlRole packet to pass Validate(), got %v", err)
	}
	validCapPkt := PacketSpec{
		PacketID:         "pkt-valid-cap",
		Kind:             PacketEvidence,
		SourceNode:       "S0",
		DestNode:         "S1",
		CreatedTick:      0,
		DeadlineTick:     5,
		SizeBytes:        64,
		SourceCapability: CapPrimaryObserver,
	}
	if err := validCapPkt.Validate(); err != nil {
		t.Fatalf("expected valid SourceCapability packet to pass Validate(), got %v", err)
	}

	badRolePkt := basePkt
	badRolePkt.ControlRole = spec.SwitchRole("Z")
	if err := badRolePkt.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for invalid ControlRole %q, got %v", badRolePkt.ControlRole, err)
	}
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-bad-pkt-role",
		Topology:  topo,
		Packets:   []PacketSpec{badRolePkt},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected SimulateDelivery ErrInvalidConfig for invalid ControlRole, got %v", err)
	}
	if _, err := FindCapabilityMinimalCuts(MinimalCutInput{
		Topology: topo,
		Packets:  []PacketSpec{badRolePkt},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected FindCapabilityMinimalCuts ErrInvalidConfig for invalid ControlRole, got %v", err)
	}

	badCapPkt := validCapPkt
	badCapPkt.SourceCapability = Capability("unknown_cap")
	if err := badCapPkt.Validate(); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected ErrInvalidConfig for unknown SourceCapability %q, got %v", badCapPkt.SourceCapability, err)
	}
	if _, err := SimulateDelivery(SimulationInput{
		EpisodeID: "ep-bad-pkt-cap",
		Topology:  topo,
		Packets:   []PacketSpec{badCapPkt},
	}); !errors.Is(err, ErrInvalidConfig) {
		t.Fatalf("expected SimulateDelivery ErrInvalidConfig for unknown SourceCapability, got %v", err)
	}

	ctrlVertex := VertexSpec{
		ID:           "V0",
		Capabilities: []Capability{CapControlD},
	}
	if !sourceCapabilityHealthy(ctrlVertex, nil, basePkt, nil) {
		t.Fatal("expected sourceCapabilityHealthy true for valid ControlRole on vertex with CapControlD")
	}
	if sourceCapabilityHealthy(ctrlVertex, nil, badRolePkt, nil) {
		t.Fatal("expected sourceCapabilityHealthy false for invalid non-empty ControlRole")
	}
	if sourceCapabilityHealthy(ctrlVertex, map[Capability]bool{Capability("unknown_cap"): true}, badCapPkt, nil) {
		t.Fatal("expected sourceCapabilityHealthy false for unknown SourceCapability")
	}
}
