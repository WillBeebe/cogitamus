package capacity

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// StudyReport combines Trefoil structural verification with Experiments A, B,
// and C under a deterministic SHA-256 CanonicalDigest.
type StudyReport struct {
	Schema           string              `json:"schema"`
	ContractVersion  string              `json:"contract_version"`
	TrefoilStructure TrefoilVerification `json:"trefoil_structure"`
	ExperimentA      ExperimentAReport   `json:"experiment_a"`
	ExperimentB      ExperimentBReport   `json:"experiment_b"`
	ExperimentC      ExperimentCReport   `json:"experiment_c"`
	CanonicalDigest  string              `json:"canonical_digest"`
}

// RunFullStudy executes Trefoil structural verification plus Experiments A, B,
// and C deterministically and computes CanonicalDigest over the full payload.
func RunFullStudy() (StudyReport, error) {
	trefoil, err := VerifyTrefoilExhaustive()
	if err != nil {
		return StudyReport{}, fmt.Errorf("trefoil verify: %w", err)
	}
	expA, err := RunExperimentA()
	if err != nil {
		return StudyReport{}, fmt.Errorf("experiment A: %w", err)
	}
	expB, err := RunExperimentB()
	if err != nil {
		return StudyReport{}, fmt.Errorf("experiment B: %w", err)
	}
	expC, err := RunExperimentC()
	if err != nil {
		return StudyReport{}, fmt.Errorf("experiment C: %w", err)
	}

	rep := StudyReport{
		Schema:           StudySchema,
		ContractVersion:  spec.ContractVersion,
		TrefoilStructure: trefoil,
		ExperimentA:      expA,
		ExperimentB:      expB,
		ExperimentC:      expC,
	}
	dig, err := spec.CanonicalDigest(rep)
	if err != nil {
		return StudyReport{}, fmt.Errorf("canonical digest: %w", err)
	}
	rep.CanonicalDigest = dig
	return rep, nil
}

// MarshalStudyJSON encodes rep as deterministic pretty-printed JSON.
func MarshalStudyJSON(rep StudyReport) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// MarshalStudyCanonicalJSON encodes rep via spec.CanonicalJSON (compact sorted keys).
func MarshalStudyCanonicalJSON(rep StudyReport) ([]byte, error) {
	return spec.CanonicalJSON(rep)
}

// FormatExperimentACSV formats all Experiment A arms into deterministic CSV.
func FormatExperimentACSV(rep ExperimentAReport) (string, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	header := []string{
		"arm_id", "placement", "routing", "consultation", "challenge_edges",
		"slot_capacity", "occupied_slots", "aggregate_bw", "aggregate_queue",
		"replica_copies", "replica_repair_bytes", "single_slot_survival_pct",
		"single_domain_survival_pct", "mean_surviving_controls", "evidence_ontime_pct",
		"challenge_ontime_pct", "dropped_bytes", "mean_congestion_delay",
		"healthy_useful_pct", "domain_fault_useful_pct", "repair_burst_useful_pct",
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	for _, a := range rep.Arms {
		row := []string{
			a.ArmID,
			string(a.Placement),
			string(a.Routing),
			string(a.Consultation),
			strconv.Itoa(a.ChallengeEdgeCount),
			strconv.Itoa(a.SlotCapacityPerSlot),
			strconv.Itoa(a.OccupiedControlSlots),
			strconv.Itoa(a.AggregateBandwidth),
			strconv.Itoa(a.AggregateQueueCapacity),
			strconv.Itoa(a.ReplicaCopies),
			strconv.Itoa(a.ReplicaAndRepairBytes),
			fmtFloat(a.SingleSlotSurvivalRate),
			fmtFloat(a.SingleDomainSurvivalRate),
			fmtFloat(a.MeanSurvivingControls),
			fmtFloat(a.EvidenceOnTimeRate),
			fmtFloat(a.ChallengeOnTimeRate),
			strconv.Itoa(a.DroppedBytes),
			fmtFloat(a.MeanCongestionDelay),
			fmtFloat(a.HealthyUsefulRate),
			fmtFloat(a.DomainFaultUsefulRate),
			fmtFloat(a.RepairBurstUsefulRate),
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// FormatExperimentBCSV formats Experiment B scenario delivery metrics and
// multi-blocker diagnostics into deterministic CSV.
func FormatExperimentBCSV(rep ExperimentBReport) (string, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	header := []string{
		"scenario", "connected", "components", "total_packets", "delivered_ontime_packets",
		"dropped_packets", "expired_deadline_packets", "delivered_bytes", "dropped_bytes",
		"max_queued_bytes", "mean_congestion_delay", "succeeded_probes", "failed_probes",
		"first_missing_prerequisite", "all_blockers",
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	scenarios := []ExperimentBScenarioResult{
		rep.ConnectedHubCongested,
		rep.ConnectedTrefoilBypass,
		rep.ConnectedBridgeCongested,
		rep.MultiBlockerFailure,
	}
	for _, sc := range scenarios {
		s := sc.Simulation
		firstPrereq := "none"
		allB := "none"
		if len(s.ProbeOutcomes) > 0 {
			var firsts []string
			var alls []string
			for _, po := range s.ProbeOutcomes {
				if po.FirstMissingPrerequisite != nil {
					firsts = append(firsts, fmt.Sprintf("%s:%s", po.QuestionID, po.FirstMissingPrerequisite.Kind))
				}
				if len(po.AllBlockers) > 0 {
					var kinds []string
					for _, b := range po.AllBlockers {
						kinds = append(kinds, string(b.Kind))
					}
					alls = append(alls, fmt.Sprintf("%s:[%s]", po.QuestionID, strings.Join(kinds, "|")))
				}
			}
			if len(firsts) > 0 {
				firstPrereq = strings.Join(firsts, ";")
			}
			if len(alls) > 0 {
				allB = strings.Join(alls, ";")
			}
		}
		row := []string{
			sc.ScenarioName,
			strconv.FormatBool(s.TopologyAnalysis.Connected),
			strconv.Itoa(s.TopologyAnalysis.ComponentCount),
			strconv.Itoa(s.TotalPackets),
			strconv.Itoa(s.DeliveredOnTimePackets),
			strconv.Itoa(s.DroppedPackets),
			strconv.Itoa(s.ExpiredDeadlinePackets),
			strconv.Itoa(s.DeliveredBytes),
			strconv.Itoa(s.DroppedBytes),
			strconv.Itoa(s.MaxQueuedBytes),
			fmtFloat(s.MeanCongestionDelay),
			strconv.Itoa(s.SucceededProbes),
			strconv.Itoa(s.FailedProbes),
			firstPrereq,
			allB,
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// FormatMinimalCutsCSV formats capability minimal cuts into deterministic CSV.
func FormatMinimalCutsCSV(cuts []CapabilityMinimalCut) (string, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	header := []string{
		"capability", "minimal_cut_size", "failure_layer", "minimal_cut_units",
		"vertex_cut_size", "dependency_cut_size", "verified_minimal",
		"graph_remains_connected", "surviving_vertices", "surviving_links",
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	for _, c := range cuts {
		row := []string{
			string(c.Capability),
			strconv.Itoa(c.MinimalCutSize),
			c.FailureLayer,
			strings.Join(c.MinimalCutUnits, "|"),
			strconv.Itoa(c.VertexCutSize),
			strconv.Itoa(c.DependencyCutSize),
			strconv.FormatBool(c.VerifiedMinimal),
			strconv.FormatBool(c.GraphRemainsConnected),
			strconv.Itoa(c.SurvivingVerticesAtCut),
			strconv.Itoa(c.SurvivingLinksAtCut),
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// FormatCounterexample1CSV formats the Counterexample 1 dependency-relocation
// repair ladder into deterministic CSV.
func FormatCounterexample1CSV(ce1 Counterexample1Report) (string, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	header := []string{
		"step_name", "domain_count", "total_domain_cost", "incremental_cost",
		"marginal_cost", "answerable_probes", "healthy_supported",
		"worst_case_1_dep_supported", "mean_1_dep_supported",
		"gained_over_baseline", "answers_gained_per_unit_cost",
		"marginal_answers_per_unit_cost", "supported_answer_min_cut_size",
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	for _, step := range ce1.RepairLadder {
		row := []string{
			step.StepName,
			strconv.Itoa(step.DomainCount),
			fmtFloat(step.TotalDomainCost),
			fmtFloat(step.IncrementalCostOverBaseline),
			fmtFloat(step.MarginalCostOverPrevious),
			strconv.Itoa(step.AnswerableProbes),
			strconv.Itoa(step.HealthySupportedAnswers),
			strconv.Itoa(step.WorstCase1DepSupported),
			fmtFloat(step.Mean1DepSupported),
			strconv.Itoa(step.GainedOverBaseline),
			fmtFloat(step.AnswersGainedPerUnitCost),
			fmtFloat(step.MarginalAnswersPerUnitCost),
			strconv.Itoa(step.SupportedAnswerMinCutSize),
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// FormatCounterexample2CSV formats Counterexample 2 per-probe partitioned
// outcomes into deterministic CSV.
func FormatCounterexample2CSV(ce2 Counterexample2Report) (string, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	header := []string{
		"question_id", "target_node", "kind", "succeeded", "answer",
		"abstention_reason", "citations", "completion_tick", "deadline_tick",
		"first_missing_prerequisite", "all_blockers",
	}
	if err := w.Write(header); err != nil {
		return "", err
	}
	for _, po := range ce2.Simulation.ProbeOutcomes {
		kind := "cross_room_join"
		if strings.HasPrefix(po.QuestionID, "q-loc-") {
			kind = "local"
		}
		first := ""
		if po.FirstMissingPrerequisite != nil {
			first = string(po.FirstMissingPrerequisite.Kind)
		}
		var all []string
		for _, b := range po.AllBlockers {
			all = append(all, string(b.Kind))
		}
		row := []string{
			po.QuestionID,
			po.TargetNode,
			kind,
			strconv.FormatBool(po.Succeeded),
			po.ViewAnswer.Answer,
			string(po.AbstentionReason),
			strings.Join(po.ViewAnswer.Citations, "|"),
			strconv.FormatInt(po.CompletionTick, 10),
			strconv.FormatInt(po.DeadlineTick, 10),
			first,
			strings.Join(all, "|"),
		}
		if err := w.Write(row); err != nil {
			return "", err
		}
	}
	w.Flush()
	return buf.String(), w.Error()
}

// FormatStudyCSV emits a unified deterministic CSV ledger summarizing key
// invariants, metrics, minimal cuts, and counterexamples across the study.
func FormatStudyCSV(rep StudyReport) (string, error) {
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	if err := w.Write([]string{"section", "key", "value", "detail"}); err != nil {
		return "", err
	}

	writeRow := func(sec, key, val, detail string) error {
		return w.Write([]string{sec, key, val, detail})
	}

	tv := rep.TrefoilStructure
	if err := writeRow("trefoil", "vertex_edge_degree", fmt.Sprintf("%d/%d/%d", tv.VertexCount, tv.EdgeCount, tv.MinDegree), fmt.Sprintf("triangles=%d,subsets_through_4=%d,disconnected_through_4=%d,five_neighbor_cut=%v", tv.TriangleCount, tv.SubsetsCheckedThrough4, tv.DisconnectedThrough4, tv.FiveNeighborCut)); err != nil {
		return "", err
	}

	fe := rep.ExperimentA.FactorEffects
	if err := writeRow("experiment_a", "domain_spread_control_survival_gain_pct", fmtFloat(fe.DomainSpreadControlSurvivalGain), "spread vs colocated under single-domain outages"); err != nil {
		return "", err
	}
	if err := writeRow("experiment_a", "separate_links_evidence_ontime_gain_pct", fmtFloat(fe.SeparateLinksEvidenceOnTimeGain), "separate vs shared links under replica repair burst"); err != nil {
		return "", err
	}
	if err := writeRow("experiment_a", "dense_exchange_useful_gain_pct", fmtFloat(fe.DenseExchangeUsefulGain), "dense vs private consultation edges"); err != nil {
		return "", err
	}

	for _, sc := range []ExperimentBScenarioResult{
		rep.ExperimentB.ConnectedHubCongested,
		rep.ExperimentB.ConnectedTrefoilBypass,
		rep.ExperimentB.ConnectedBridgeCongested,
		rep.ExperimentB.MultiBlockerFailure,
	} {
		s := sc.Simulation
		if err := writeRow("experiment_b", sc.ScenarioName, fmt.Sprintf("ok=%d/%d,exp_pkts=%d,drop_bytes=%d", s.SucceededProbes, len(s.ProbeOutcomes), s.ExpiredDeadlinePackets, s.DroppedBytes), fmt.Sprintf("connected=%v,max_q=%d,mean_cong=%s", s.TopologyAnalysis.Connected, s.MaxQueuedBytes, fmtFloat(s.MeanCongestionDelay))); err != nil {
			return "", err
		}
	}

	ce1 := rep.ExperimentC.Counterexample1
	if err := writeRow("counterexample_1", "connected_zero_evidence", fmt.Sprintf("useful=%d/%d,usable_evid_bytes=%d", ce1.PostFaultGradeReport.UsefulCount, ce1.PostFaultGradeReport.AnswerableIntactCount, ce1.PostFaultSimulation.UsableEvidenceBytes), fmt.Sprintf("connected=%v,vertices=%d/%d,lost_links=%d", ce1.PostFaultConnectivity.Connected, ce1.PostFaultConnectivity.SurvivingVertices, ce1.PostFaultConnectivity.VertexCount, ce1.PostFaultConnectivity.LostLinks)); err != nil {
		return "", err
	}
	for _, step := range ce1.RepairLadder {
		if err := writeRow("counterexample_1_repair", step.StepName, fmt.Sprintf("worst=%d/%d,gain=%d,gain_per_cost=%s", step.WorstCase1DepSupported, step.AnswerableProbes, step.GainedOverBaseline, fmtFloat(step.AnswersGainedPerUnitCost)), fmt.Sprintf("cost=%s,min_cut=%d", fmtFloat(step.TotalDomainCost), step.SupportedAnswerMinCutSize)); err != nil {
			return "", err
		}
	}

	ce2 := rep.ExperimentC.Counterexample2
	if err := writeRow("counterexample_2", "partition_local_survival", fmt.Sprintf("local=%d/%d,cross_safe_abstain=%d/%d,cross_false=%d", ce2.LocalProbesSucceeded, ce2.LocalProbesTotal, ce2.CrossRoomSafeAbstentions, ce2.CrossRoomJoinsTotal, ce2.CrossRoomFalseAnswers), fmt.Sprintf("components=%d,bridge_cut=%v", ce2.PartitionConnectivity.ComponentCount, ce2.BridgeLinksCut)); err != nil {
		return "", err
	}

	w.Flush()
	return buf.String(), w.Error()
}

// FormatStudyMarkdown renders a deterministic, human-readable Markdown report
// covering Trefoil verification and Experiments A, B, and C.
func FormatStudyMarkdown(rep StudyReport) string {
	var sb strings.Builder
	sb.WriteString("# Cogitamus Pkg 07 Topology & Capacity Study Report\n\n")
	sb.WriteString(fmt.Sprintf("- **Schema**: `%s` (`%s`)\n", rep.Schema, rep.ContractVersion))
	sb.WriteString(fmt.Sprintf("- **Canonical Digest**: `%s`\n\n", rep.CanonicalDigest))

	tv := rep.TrefoilStructure
	sb.WriteString("## Trefoil-18 Structural Verification\n\n")
	sb.WriteString(fmt.Sprintf("- Vertices: %d, Edges: %d, Degree: %d..%d, Triangles: %d, Diameter: %d\n",
		tv.VertexCount, tv.EdgeCount, tv.MinDegree, tv.MaxDegree, tv.TriangleCount, tv.Diameter))
	sb.WriteString(fmt.Sprintf("- Exhaustive subsets through 4 losses: %d checked, %d disconnected (5-vertex-connected: %v)\n",
		tv.SubsetsCheckedThrough4, tv.DisconnectedThrough4, tv.VerifiedFiveConnected))
	sb.WriteString(fmt.Sprintf("- Explicit 5-neighbor cut on `%s`: `%s` -> %d components (connected: %v)\n\n",
		tv.IsolatedTargetVertex, strings.Join(tv.FiveNeighborCut, ", "), tv.FiveNeighborCutComps, tv.FiveNeighborCutConnected))

	sb.WriteString("## Experiment A — Dual-Home Control Overlap & Multi-Layer Routing\n\n")
	inv := rep.ExperimentA.Invariants
	sb.WriteString(fmt.Sprintf("Invariants: equal_slot_cap=%v, equal_homes=%v, equal_agg_bw=%v, equal_agg_queue=%v, equal_replicas=%v\n\n",
		inv.EqualSlotCapacity, inv.EqualControlHomesCount, inv.EqualAggregateBandwidth, inv.EqualAggregateQueueDepth, inv.EqualReplicaCopyCount))
	sb.WriteString("| Arm | Placement | Routing | Consultation | Slot Surv % | Domain Surv % | Evid OnTime % | Healthy % | Domain Fault % | Repair Burst % |\n")
	sb.WriteString("|---|---|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, a := range rep.ExperimentA.Arms {
		sb.WriteString(fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |\n",
			a.ArmID, a.Placement, a.Routing, a.Consultation,
			fmtFloat(a.SingleSlotSurvivalRate), fmtFloat(a.SingleDomainSurvivalRate),
			fmtFloat(a.EvidenceOnTimeRate), fmtFloat(a.HealthyUsefulRate),
			fmtFloat(a.DomainFaultUsefulRate), fmtFloat(a.RepairBurstUsefulRate)))
	}
	fe := rep.ExperimentA.FactorEffects
	sb.WriteString(fmt.Sprintf("\nFactor effects: domain_spread_control_survival_gain=%+.2f%%, domain_spread_useful_gain=%+.2f%%, separate_links_evid_gain=%+.2f%%, separate_links_repair_useful_gain=%+.2f%%, sparse_exchange_gain=%+.2f%%, dense_exchange_gain=%+.2f%%\n\n",
		fe.DomainSpreadControlSurvivalGain, fe.DomainSpreadUsefulRateGain, fe.SeparateLinksEvidenceOnTimeGain,
		fe.SeparateLinksRepairUsefulGain, fe.SparseExchangeUsefulGain, fe.DenseExchangeUsefulGain))

	sb.WriteString("## Experiment B — Capacity-Limited Delivery Replay & Multi-Blocker Diagnosis\n\n")
	sb.WriteString("| Scenario | Connected | Delivered Bytes | Dropped Bytes | Expired Pkts | Max Queue | Mean Cong Delay | Probes OK |\n")
	sb.WriteString("|---|---|---:|---:|---:|---:|---:|---:|\n")
	for _, sc := range []ExperimentBScenarioResult{
		rep.ExperimentB.ConnectedHubCongested,
		rep.ExperimentB.ConnectedTrefoilBypass,
		rep.ExperimentB.ConnectedBridgeCongested,
		rep.ExperimentB.MultiBlockerFailure,
	} {
		s := sc.Simulation
		sb.WriteString(fmt.Sprintf("| %s | %v | %d | %d | %d | %d | %s | %d/%d |\n",
			sc.ScenarioName, s.TopologyAnalysis.Connected, s.DeliveredBytes, s.DroppedBytes,
			s.ExpiredDeadlinePackets, s.MaxQueuedBytes, fmtFloat(s.MeanCongestionDelay),
			s.SucceededProbes, len(s.ProbeOutcomes)))
	}
	if len(rep.ExperimentB.MultiBlockerFailure.Simulation.ProbeOutcomes) > 0 {
		po := rep.ExperimentB.MultiBlockerFailure.Simulation.ProbeOutcomes[0]
		var kinds []string
		for _, b := range po.AllBlockers {
			kinds = append(kinds, string(b.Kind))
		}
		firstKind := "none"
		if po.FirstMissingPrerequisite != nil {
			firstKind = string(po.FirstMissingPrerequisite.Kind)
		}
		sb.WriteString(fmt.Sprintf("\nMulti-blocker probe `%s`: first_missing_prerequisite=`%s`, all_blockers=`[%s]`\n\n",
			po.QuestionID, firstKind, strings.Join(kinds, ", ")))
	}

	ce1 := rep.ExperimentC.Counterexample1
	sb.WriteString("## Experiment C — Capability Minimal Cuts & Counterexamples\n\n")
	sb.WriteString("### Vulnerable Trefoil Minimal Cuts\n\n")
	sb.WriteString("| Capability | Min Cut Size | Layer | Cut Units | Graph Connected |\n")
	sb.WriteString("|---|---:|---|---|---|\n")
	for _, c := range ce1.VulnerableMinimalCuts {
		sb.WriteString(fmt.Sprintf("| %s | %d | %s | %s | %v |\n",
			c.Capability, c.MinimalCutSize, c.FailureLayer, strings.Join(c.MinimalCutUnits, ", "), c.GraphRemainsConnected))
	}

	sb.WriteString(fmt.Sprintf("\n### Counterexample 1 — Connected Zero-Evidence & Cross-Domain Repair Ladder\n\n- Losing 1 dependency (`%s`): connected=%v, vertices=%d/%d, lost_links=%d, usable_evidence_bytes=%d, supported_answers=%d/%d\n\n",
		ce1.FailedDependencyID, ce1.PostFaultConnectivity.Connected, ce1.PostFaultConnectivity.SurvivingVertices,
		ce1.PostFaultConnectivity.VertexCount, ce1.PostFaultConnectivity.LostLinks,
		ce1.PostFaultSimulation.UsableEvidenceBytes, ce1.PostFaultGradeReport.UsefulCount, ce1.PostFaultGradeReport.AnswerableIntactCount))
	sb.WriteString("| Step | Domains | Cost | Worst 1-Dep Supported | Gain vs Base | Gain/Unit Cost | Min Cut Size |\n")
	sb.WriteString("|---|---:|---:|---:|---:|---:|---:|\n")
	for _, step := range ce1.RepairLadder {
		sb.WriteString(fmt.Sprintf("| %s | %d | %s | %d/%d | +%d | %s | %d |\n",
			step.StepName, step.DomainCount, fmtFloat(step.TotalDomainCost),
			step.WorstCase1DepSupported, step.AnswerableProbes, step.GainedOverBaseline,
			fmtFloat(step.AnswersGainedPerUnitCost), step.SupportedAnswerMinCutSize))
	}

	ce2 := rep.ExperimentC.Counterexample2
	sb.WriteString(fmt.Sprintf("\n### Counterexample 2 — 2-Component Partition with Surviving Local Answers\n\n- Partition: components=%d, cut_links=%v, local_succeeded=%d/%d, cross_room_safe_abstentions=%d/%d, cross_room_false_answers=%d\n",
		ce2.PartitionConnectivity.ComponentCount, ce2.BridgeLinksCut,
		ce2.LocalProbesSucceeded, ce2.LocalProbesTotal,
		ce2.CrossRoomSafeAbstentions, ce2.CrossRoomJoinsTotal, ce2.CrossRoomFalseAnswers))

	return sb.String()
}

func fmtFloat(v float64) string {
	return fmt.Sprintf("%.2f", v)
}
