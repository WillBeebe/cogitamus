package screen113

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// MarshalStudyJSON encodes report into deterministic, unescaped, indented JSON bytes.
func MarshalStudyJSON(report StudyReport) ([]byte, error) {
	return marshalIndentedJSON(report)
}

// MarshalWorldJSON encodes a single WorldScreenReport into deterministic JSON bytes.
func MarshalWorldJSON(report WorldScreenReport) ([]byte, error) {
	return marshalIndentedJSON(report)
}

func marshalIndentedJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// WriteStudyJSON writes deterministic JSON bytes to path and returns its SHA-256 hex digest.
func WriteStudyJSON(path string, report StudyReport) (string, error) {
	raw, err := MarshalStudyJSON(report)
	if err != nil {
		return "", err
	}
	if err := writeDeterministicFile(path, raw); err != nil {
		return "", err
	}
	return spec.SHA256Hex(raw), nil
}

// ExportRowsCSV serializes ConditionRow entries (e.g. all 21,696 rows for a world)
// in deterministic CSV format.
func ExportRowsCSV(rows []ConditionRow) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"world_id", "split", "design_index", "design_id", "mask_code",
		"active_count", "edge_count", "edge_bitmask", "review_mode",
		"noise_regime", "outage_mask", "outage_slots", "shared_receipt",
		"receipt_digest", "blinded_execution_digest", "answers_digest",
		"useful_count", "answerable_intact", "useful_rate",
		"conditioned_useful_count", "answerable_post_damage", "conditioned_useful_rate",
		"pre_damage_useful_rate", "post_damage_useful_rate",
		"safe_abstention_count", "safe_abstention_rate",
		"false_answer_count", "unsupported_answer_count",
		"late_count", "timed_out_count", "unavailable_count", "malformed_count",
		"delivered_challenges", "pass1_challenges", "pass2_challenges",
		"control_calls", "observer_calls", "inbound_peer_bytes", "outbound_peer_bytes",
		"total_peer_bytes", "evidence_reads", "disputed_fields", "disputed_field_roots_sum",
		"budget_within_cap",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, r := range rows {
		slots := make([]string, len(r.OutageSlots))
		for i, s := range r.OutageSlots {
			slots[i] = string(s)
		}
		rec := []string{
			r.WorldID,
			string(r.Split),
			strconv.Itoa(r.DesignIndex),
			r.DesignID,
			r.MaskCode,
			strconv.Itoa(r.ActiveCount),
			strconv.Itoa(r.EdgeCount),
			fmt.Sprintf("0x%02x", r.EdgeBitmask),
			string(r.ReviewMode),
			string(r.NoiseRegime),
			strconv.Itoa(int(r.OutageMask)),
			strings.Join(slots, "+"),
			strconv.FormatBool(r.SharedReceipt),
			r.Outcome.ReceiptDigest,
			r.Outcome.BlindedExecutionDigest,
			r.Outcome.AnswersDigest,
			strconv.Itoa(r.Outcome.UsefulCount),
			strconv.Itoa(r.Outcome.AnswerableIntactCount),
			fmt.Sprintf("%.6f", r.Outcome.UsefulRate),
			strconv.Itoa(r.Outcome.ConditionedUsefulCount),
			strconv.Itoa(r.Outcome.AnswerablePostDamageCount),
			fmt.Sprintf("%.6f", r.Outcome.ConditionedUsefulRate),
			fmt.Sprintf("%.6f", r.Outcome.PreDamageUsefulRate),
			fmt.Sprintf("%.6f", r.Outcome.PostDamageUsefulRate),
			strconv.Itoa(r.Outcome.SafeAbstentionCount),
			fmt.Sprintf("%.6f", r.Outcome.SafeAbstentionRate),
			strconv.Itoa(r.Outcome.FalseAnswerCount),
			strconv.Itoa(r.Outcome.UnsupportedAnswerCount),
			strconv.Itoa(r.Outcome.LateCount),
			strconv.Itoa(r.Outcome.TimedOutCount),
			strconv.Itoa(r.Outcome.UnavailableCount),
			strconv.Itoa(r.Outcome.MalformedCount),
			strconv.Itoa(r.Outcome.DeliveredChallenges),
			strconv.Itoa(r.Outcome.Pass1Challenges),
			strconv.Itoa(r.Outcome.Pass2Challenges),
			strconv.Itoa(r.Outcome.ControlCalls),
			strconv.Itoa(r.Outcome.ObserverCalls),
			strconv.Itoa(r.Outcome.InboundPeerBytes),
			strconv.Itoa(r.Outcome.OutboundPeerBytes),
			strconv.Itoa(r.Outcome.TotalPeerBytes),
			strconv.Itoa(r.Outcome.EvidenceReads),
			strconv.Itoa(r.Outcome.DisputedFields),
			strconv.Itoa(r.Outcome.DisputedFieldRootsSum),
			strconv.FormatBool(r.Outcome.BudgetObservedWithinCap),
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportDesignSummaryCSV serializes the 113 DesignAggregate summaries in deterministic CSV format.
func ExportDesignSummaryCSV(aggs []DesignAggregate) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"design_index", "design_id", "mask_code", "active_count", "edge_count", "edge_bitmask",
		"row_count", "mean_useful_rate", "mean_conditioned_useful_rate",
		"mean_pre_damage_useful_rate", "mean_post_damage_useful_rate",
		"mean_safe_abstention_rate", "mean_false_answer_rate", "mean_unsupported_answer_rate",
		"mean_delivered_challenges", "delivered_exchange_rate",
		"mean_disputed_fields", "mean_distinct_roots_disputed",
		"mean_total_peer_bytes", "mean_control_calls",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, a := range aggs {
		rec := []string{
			strconv.Itoa(a.DesignIndex),
			a.DesignID,
			a.MaskCode,
			strconv.Itoa(a.ActiveCount),
			strconv.Itoa(a.EdgeCount),
			fmt.Sprintf("0x%02x", a.EdgeBitmask),
			strconv.Itoa(a.RowCount),
			fmt.Sprintf("%.6f", a.MeanUsefulRate),
			fmt.Sprintf("%.6f", a.MeanConditionedUsefulRate),
			fmt.Sprintf("%.6f", a.MeanPreDamageUsefulRate),
			fmt.Sprintf("%.6f", a.MeanPostDamageUsefulRate),
			fmt.Sprintf("%.6f", a.MeanSafeAbstentionRate),
			fmt.Sprintf("%.6f", a.MeanFalseAnswerRate),
			fmt.Sprintf("%.6f", a.MeanUnsupportedAnswerRate),
			fmt.Sprintf("%.6f", a.MeanDeliveredChallenges),
			fmt.Sprintf("%.6f", a.DeliveredExchangeRate),
			fmt.Sprintf("%.6f", a.MeanDisputedFields),
			fmt.Sprintf("%.6f", a.MeanDistinctRootsDisputed),
			fmt.Sprintf("%.6f", a.MeanTotalPeerBytes),
			fmt.Sprintf("%.6f", a.MeanControlCalls),
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportEdgeAdditionsCSV serializes the 246 single-edge addition contrasts in deterministic CSV format.
func ExportEdgeAdditionsCSV(ea EdgeAdditionAnalysis) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	header := []string{
		"prior_edge_count", "mask_code", "added_edge",
		"without_edge_id", "with_edge_id",
		"without_useful_rate", "with_useful_rate", "delta_useful_rate",
		"delta_conditioned_useful_rate", "delta_safe_abstention_rate",
		"delta_false_answer_rate", "delta_delivered_challenges", "delta_peer_bytes",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}
	for _, c := range ea.Contrasts {
		rec := []string{
			strconv.Itoa(c.Contrast.PriorEdgeCount),
			c.Contrast.Mask.MaskCode(),
			c.Contrast.AddedEdge.Code(),
			c.Contrast.WithoutEdgeID,
			c.Contrast.WithEdgeID,
			fmt.Sprintf("%.6f", c.WithoutUsefulRate),
			fmt.Sprintf("%.6f", c.WithUsefulRate),
			fmt.Sprintf("%.6f", c.DeltaUsefulRate),
			fmt.Sprintf("%.6f", c.DeltaConditionedUsefulRate),
			fmt.Sprintf("%.6f", c.DeltaSafeAbstentionRate),
			fmt.Sprintf("%.6f", c.DeltaFalseAnswerRate),
			fmt.Sprintf("%.6f", c.DeltaDeliveredChallenges),
			fmt.Sprintf("%.6f", c.DeltaPeerBytes),
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// FormatStudyMarkdown renders a deterministic, publication-ready Markdown summary
// covering the 113-graph screen, Mobius decompositions, edge-addition contrasts
// by PriorEdgeCount (0..5), 4-control density contrasts, and confirmation manifest.
func FormatStudyMarkdown(rep StudyReport) string {
	var b strings.Builder
	b.WriteString("# Cogitamus Pkg 05 — Complete 113-Graph Offline Factorial Screen\n\n")
	fmt.Fprintf(&b, "- **Schema:** `%s` (`%s`)\n", rep.Schema, rep.ContractVersion)
	fmt.Fprintf(&b, "- **Designs by Active Controls [0..4]:** `%v` (total `%d`)\n", rep.CatalogCounts, rep.TotalDesigns)
	fmt.Fprintf(&b, "- **Scheduled Conditions per World:** `%d` (`113 x 3 x 64`)\n", rep.ConditionsPerWorld)
	fmt.Fprintf(&b, "- **Selection Worlds:** `%d` (`%s`)\n", len(rep.SelectionWorlds), strings.Join(rep.SparseSelection.SelectionWorldIDs, ", "))
	fmt.Fprintf(&b, "- **Confirmation Worlds:** `%d`\n\n", len(rep.ConfirmationWorlds))

	b.WriteString("## Execution & Receipt Sharing Telemetry\n\n")
	b.WriteString("| Split | World ID | Scheduled | Distinct Receipts | Shared Receipts | Distinct Turns | Shared Turns | Catastrophic P+A Useful (%) | All-6 Outage Safe Abstain (%) |\n")
	b.WriteString("|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, w := range rep.SelectionWorlds {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d | %.2f | %.2f |\n",
			w.Split, w.WorldID, w.ScheduledConditions, w.DistinctExecutions, w.SharedReceipts,
			w.DistinctTurnExecutions, w.SharedTurnReceipts,
			w.CatastrophicPAUseful, w.CatastrophicAll6Safe)
	}
	for _, w := range rep.ConfirmationWorlds {
		fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d | %.2f | %.2f |\n",
			w.Split, w.WorldID, w.ScheduledConditions, w.DistinctExecutions, w.SharedReceipts,
			w.DistinctTurnExecutions, w.SharedTurnReceipts,
			w.CatastrophicPAUseful, w.CatastrophicAll6Safe)
	}
	b.WriteByte('\n')

	if rep.ConfirmationMobius != nil {
		b.WriteString("## Exact Möbius Decomposition (Confirmation Full Screen)\n\n")
		writeMobiusMarkdownTable(&b, *rep.ConfirmationMobius, rep.ConfirmationDensity)
	}
	if rep.ConfirmationDmg12Mobius != nil && rep.ConfirmationDamageAdv != nil {
		b.WriteString("## Protocol §3 Primary Damaged 12-Cell vs Clean/Healthy\n\n")
		fmt.Fprintf(&b, "- **Clean/Healthy Overlap Gain G(clean):** `%.4f` pp\n", rep.ConfirmationDamageAdv.OverlapGainClean)
		fmt.Fprintf(&b, "- **Damaged 12-Cell Overlap Gain G(damaged):** `%.4f` pp\n", rep.ConfirmationDamageAdv.OverlapGainDamaged)
		fmt.Fprintf(&b, "- **Damage Advantage R = G(damaged) - G(clean):** `%.4f` pp\n\n", rep.ConfirmationDamageAdv.DamageAdvantage)
		writeMobiusMarkdownTable(&b, *rep.ConfirmationDmg12Mobius, nil)
	}

	if rep.ConfirmationEdgeAdds != nil {
		b.WriteString("## Edge-Addition Value Contrasts by PriorEdgeCount (0..5)\n\n")
		b.WriteString("| Prior Edges | Contrasts | Mean ΔUseful (pp) | Min Δ (pp) | Max Δ (pp) | +/0/− | Mean ΔDelivered | Mean ΔPeerBytes |\n")
		b.WriteString("|---:|---:|---:|---:|---:|---|---:|---:|\n")
		for _, g := range rep.ConfirmationEdgeAdds.ByPriorEdgeCount {
			fmt.Fprintf(&b, "| %d | %d | %+.4f | %+.4f | %+.4f | %d/%d/%d | %+.4f | %+.2f |\n",
				g.PriorEdgeCount, g.ContrastCount, g.MeanDeltaUsefulRate,
				g.MinDeltaUsefulRate, g.MaxDeltaUsefulRate,
				g.PositiveCount, g.ZeroCount, g.NegativeCount,
				g.MeanDeltaDeliveredChallenges, g.MeanDeltaPeerBytes)
		}
		b.WriteByte('\n')

		b.WriteString("### Edge-Addition Value by Pair and PriorEdgeCount\n\n")
		b.WriteString("| Pair | Overall Mean Δ (pp) | k=0 | k=1 | k=2 | k=3 | k=4 | k=5 |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, p := range rep.ConfirmationEdgeAdds.ByPair {
			fmt.Fprintf(&b, "| %s | %+.4f | %+.4f | %+.4f | %+.4f | %+.4f | %+.4f | %+.4f |\n",
				p.PairCode, p.Overall.MeanDeltaUsefulRate,
				p.ByPriorEdgeCount[0].MeanDeltaUsefulRate,
				p.ByPriorEdgeCount[1].MeanDeltaUsefulRate,
				p.ByPriorEdgeCount[2].MeanDeltaUsefulRate,
				p.ByPriorEdgeCount[3].MeanDeltaUsefulRate,
				p.ByPriorEdgeCount[4].MeanDeltaUsefulRate,
				p.ByPriorEdgeCount[5].MeanDeltaUsefulRate)
		}
		b.WriteByte('\n')
	}

	if rep.ConfirmationDensity != nil {
		d := *rep.ConfirmationDensity
		b.WriteString("## Planned 4-Control Density Contrasts (Selection -> Confirmation, Fixed Budget)\n\n")
		fmt.Fprintf(&b, "- **Selected Sparse Competitor (on SplitSelection):** `%s` (`%d` edges: `%s`, selection score `%.4f%%`)\n",
			rep.SparseSelection.SelectedDesignID, rep.SparseSelection.SelectedEdgeCount,
			strings.Join(rep.SparseSelection.SelectedEdges, ", "), rep.SparseSelection.SelectionUsefulRate)
		fmt.Fprintf(&b, "- **Fixed Budget Caps:** `MaxChallengesPerCheck=%d`, `MaxPeerBytes=%d`, `MaxCalls=%d` (all arms within cap: `%v`)\n\n",
			d.BudgetCheck.FixedBudgets.MaxChallengesPerCheck, d.BudgetCheck.FixedBudgets.MaxPeerBytes,
			d.BudgetCheck.FixedBudgets.MaxCalls, d.BudgetCheck.AllArmsWithinBudget)
		b.WriteString("| 4-Control Arm | Edges | Useful (%) | Conditioned (%) | Mean Delivered | Mean PeerBytes |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|\n")
		fmt.Fprintf(&b, "| DNLC Private (`%s`) | 0 | %.4f | %.4f | %.4f | %.2f |\n",
			d.Private4.DesignID, d.Private4.MeanUsefulRate, d.Private4.MeanConditionedUsefulRate,
			d.Private4.MeanDeliveredChallenges, d.Private4.MeanTotalPeerBytes)
		fmt.Fprintf(&b, "| Mean of Six 1-Edge Graphs | 1 | %.4f | %.4f | %.4f | %.2f |\n",
			d.OneEdgeMeanUsefulRate, d.OneEdgeMeanConditionedRate,
			d.OneEdgeMeanDelivered, d.OneEdgeMeanPeerBytes)
		fmt.Fprintf(&b, "| Best Sparse (`%s`) | %d | %.4f | %.4f | %.4f | %.2f |\n",
			d.BestSparse.DesignID, d.BestSparse.EdgeCount, d.BestSparse.MeanUsefulRate,
			d.BestSparse.MeanConditionedUsefulRate, d.BestSparse.MeanDeliveredChallenges, d.BestSparse.MeanTotalPeerBytes)
		fmt.Fprintf(&b, "| DNLC Complete (`%s`) | 6 | %.4f | %.4f | %.4f | %.2f |\n\n",
			d.Complete4.DesignID, d.Complete4.MeanUsefulRate, d.Complete4.MeanConditionedUsefulRate,
			d.Complete4.MeanDeliveredChallenges, d.Complete4.MeanTotalPeerBytes)

		b.WriteString("| Contrast | Estimate (pp) |\n")
		b.WriteString("|---|---:|\n")
		fmt.Fprintf(&b, "| Complete − Private | %+.4f |\n", d.CompleteMinusPrivate)
		fmt.Fprintf(&b, "| Complete − Mean(Six 1-Edge) | %+.4f |\n", d.CompleteMinusOneEdgeMean)
		fmt.Fprintf(&b, "| Complete − Best Sparse | %+.4f |\n", d.CompleteMinusBestSparse)
		fmt.Fprintf(&b, "| Mean(Six 1-Edge) − Private | %+.4f |\n", d.OneEdgeMeanMinusPrivate)
		fmt.Fprintf(&b, "| Best Sparse − Private | %+.4f |\n\n", d.BestSparseMinusPrivate)
	}

	b.WriteString("## Proposed Pkg 08 Confirmation Manifest Draft\n\n")
	fmt.Fprintf(&b, "- **Distinct Arms per Trace:** `%d` (`%d` logical)\n", rep.ManifestDraft.DistinctArmsPerTrace, rep.ManifestDraft.LogicalArmsPerTrace)
	fmt.Fprintf(&b, "- **Proposed Max Paid Calls / Paired World:** `%d`\n", rep.ManifestDraft.ProposedMaxPaidCallsPerWorld)
	fmt.Fprintf(&b, "- **Proposed Total Paid Call Ceiling (`%d` worlds):** `%d`\n",
		rep.ManifestDraft.ConfirmationWorldCount, rep.ManifestDraft.ProposedTotalPaidCallCeiling)
	return b.String()
}

func writeMobiusMarkdownTable(b *strings.Builder, bundle PanelMobiusBundle, density *DensityComparison) {
	b.WriteString("| Endpoint | Baseline B (%) | Additive A (%) | Joint DNLC (%) | Surplus S (pp) | 4-Way m(DNLC) (pp) | Recon Valid | Max Error |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---|---:|\n")
	writeEndpointRow := func(label string, m MobiusEndpointReport) {
		fmt.Fprintf(b, "| %s | %.4f | %.4f | %.4f | %+.4f | %+.4f | %v | %.2e |\n",
			label, m.Decomposition.Baseline, m.Decomposition.AdditivePrediction,
			m.Decomposition.Scores[0b1111], m.Decomposition.Surplus,
			m.Decomposition.FourWay.Effect, m.ReconstructionValid, m.MaxReconError)
	}
	writeEndpointRow("Private (0 edges)", bundle.Private)
	writeEndpointRow("Full Overlap (6 edges)", bundle.FullOverlap)
	if density != nil {
		writeEndpointRow("Best Sparse ("+density.BestSparse.DesignID+")", density.BestSparseMobius)
	}
	b.WriteByte('\n')
}

// WriteCSV writes deterministic CSV bytes to path.
func WriteCSV(path string, data []byte) error {
	return writeDeterministicFile(path, data)
}

// WriteMarkdown writes deterministic Markdown summary to path.
func WriteMarkdown(path string, rep StudyReport) error {
	return writeDeterministicFile(path, []byte(FormatStudyMarkdown(rep)))
}

func writeDeterministicFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
