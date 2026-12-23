package matrix21

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

// ExportCanonicalJSON returns the deterministic compact canonical JSON
// encoding (sorted object keys, SetEscapeHTML(false)) for rep.
func ExportCanonicalJSON(rep MatrixReport) ([]byte, error) {
	return rep.CanonicalJSON()
}

// ExportPrettyJSON returns deterministic indented JSON for rep.
// Because struct fields and slices are canonically ordered and maps are
// sorted via CanonicalJSON normalization, byte output is deterministic.
func ExportPrettyJSON(rep MatrixReport) ([]byte, error) {
	canon, err := rep.CanonicalJSON()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, canon, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

// ExportCellsSummaryCSV exports a deterministic CSV summarizing all 21 cells
// plus the primary 12-cell damaged panel and clean/noise/loss/observer/control sub-panels.
func ExportCellsSummaryCSV(rep MatrixReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"row_kind", "cell_index", "cell_id", "category", "regime", "loss_label", "in_damaged_12",
		"realized_corruption_pct", "alpha_error_pct", "beta_error_pct",
		"logical_executions", "distinct_executions",
		"base_useful_pct", "dnlc_priv_useful_pct", "dnlc_ovl_useful_pct",
		"dnlc_ovl_post_damage_pct", "dnlc_ovl_pre_retention_pct", "dnlc_ovl_cond_useful_pct",
		"dnlc_ovl_safe_abstention_pct", "dnlc_ovl_false_pct", "dnlc_ovl_unsupported_pct",
		"dnlc_ovl_incomplete_runs", "dnlc_ovl_delivered_ex_pct", "dnlc_ovl_distinct_roots_per_disputed",
		"baseline_b", "additive_priv", "additive_ovl", "ceiling_exceeded_priv", "ceiling_exceeded_ovl",
		"surplus_priv", "surplus_ovl", "overlap_gain_g", "damage_advantage_r",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	writePanelRow := func(kind string, cellIdx int, id, cat, regime, loss string, in12 bool, corr, aErr, bErr float64, logExec, distExec int, base, priv, ovl ConditionMetrics, r stats.RoutingComparison, dmg stats.DamageComparison) error {
		row := []string{
			kind,
			strconv.Itoa(cellIdx),
			id,
			cat,
			regime,
			loss,
			strconv.FormatBool(in12),
			fmtFloat(corr),
			fmtFloat(aErr),
			fmtFloat(bErr),
			strconv.Itoa(logExec),
			strconv.Itoa(distExec),
			fmtFloat(base.UsefulRate),
			fmtFloat(priv.UsefulRate),
			fmtFloat(ovl.UsefulRate),
			fmtFloat(ovl.PostDamageUsefulRate),
			fmtFloat(ovl.PreDamageRetentionRate),
			fmtFloat(ovl.ConditionedUsefulRate),
			fmtFloat(ovl.SafeAbstentionRate),
			fmtFloat(ovl.FalseAnswerRate),
			fmtFloat(ovl.UnsupportedAnswerRate),
			strconv.Itoa(ovl.IncompleteRunCount),
			fmtFloat(ovl.DeliveredExchangeRate),
			fmtFloat(ovl.DistinctRootsPerDisputed),
			fmtFloat(r.Overlap.Baseline),
			fmtFloat(r.Private.AdditivePrediction),
			fmtFloat(r.Overlap.AdditivePrediction),
			strconv.FormatBool(r.Private.AdditiveCeilingExceeded),
			strconv.FormatBool(r.Overlap.AdditiveCeilingExceeded),
			fmtFloat(r.Private.Surplus),
			fmtFloat(r.Overlap.Surplus),
			fmtFloat(r.OverlapGain),
			fmtFloat(dmg.DamageAdvantage),
		}
		return w.Write(row)
	}

	for _, c := range rep.Cells {
		if err := writePanelRow(
			"cell",
			c.Spec.CellIndex,
			c.Spec.CellID,
			string(c.Spec.Category),
			string(c.Spec.Regime),
			c.Spec.LossLabel,
			c.Spec.InDamaged12Panel,
			c.RealizedCorruptionPct,
			c.AlphaErrorRatePct,
			c.BetaErrorRatePct,
			c.LogicalExecutions,
			c.DistinctExecutions,
			c.BaselineCondition,
			c.PrivateDNLC,
			c.OverlapDNLC,
			c.Routing,
			c.DamageVsClean,
		); err != nil {
			return nil, err
		}
	}

	panels := []PanelReport{
		rep.CleanHealthy,
		rep.NoiseOnly,
		rep.LossOnly,
		rep.ObserverLoss,
		rep.ControlLoss,
		rep.Damaged12Panel,
	}
	for _, p := range panels {
		if err := writePanelRow(
			"panel",
			-1,
			p.Name,
			p.Name,
			"panel",
			"panel",
			p.Name == "damaged_12_panel",
			0, 0, 0,
			0, 0,
			p.BaselineCondition,
			p.PrivateDNLC,
			p.OverlapDNLC,
			p.Routing,
			p.DamageVsClean,
		); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportCellConditionsCSV exports all 21 cells x 32 logical conditions (672 rows)
// with all separated useful, abstention, failure, exchange, and distinct-root metrics.
func ExportCellConditionsCSV(rep MatrixReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"cell_index", "cell_id", "category", "regime", "loss_label", "in_damaged_12",
		"logical_index", "mask_code", "review_mode", "distinct_graph_index", "shared_with_private", "offline_control_idle",
		"trace_count", "total_probes", "answerable_intact", "post_damage_answerable", "answerable_post_damage",
		"useful_count", "useful_rate", "post_damage_useful_rate", "pre_damage_useful_rate", "pre_damage_retention_rate", "conditioned_useful_rate",
		"safe_abstention_count", "safe_abstention_rate", "unnecessary_abstention_count",
		"false_answer_count", "false_answer_rate", "unsupported_answer_count", "unsupported_answer_rate",
		"incomplete_probe_count", "incomplete_run_count", "incomplete_run_rate",
		"delivered_exchange_count", "delivered_exchange_rate", "edge_delivery_rate", "mean_delivered_per_turn",
		"disputed_field_count", "disputed_field_distinct_roots", "distinct_roots_per_disputed",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, c := range rep.Cells {
		for _, cm := range c.Conditions {
			row := []string{
				strconv.Itoa(c.Spec.CellIndex),
				c.Spec.CellID,
				string(c.Spec.Category),
				string(c.Spec.Regime),
				c.Spec.LossLabel,
				strconv.FormatBool(c.Spec.InDamaged12Panel),
				strconv.Itoa(cm.LogicalIndex),
				cm.MaskCode,
				string(cm.ReviewMode),
				strconv.Itoa(cm.DistinctGraphIndex),
				strconv.FormatBool(cm.SharedWithPrivate),
				strconv.FormatBool(cm.OfflineControlIdle),
				strconv.Itoa(cm.TraceCount),
				strconv.Itoa(cm.TotalProbes),
				strconv.Itoa(cm.AnswerableIntact),
				strconv.Itoa(cm.PostDamageAnswerable),
				strconv.Itoa(cm.AnswerablePostDamage),
				strconv.Itoa(cm.UsefulCount),
				fmtFloat(cm.UsefulRate),
				fmtFloat(cm.PostDamageUsefulRate),
				fmtFloat(cm.PreDamageUsefulRate),
				fmtFloat(cm.PreDamageRetentionRate),
				fmtFloat(cm.ConditionedUsefulRate),
				strconv.Itoa(cm.SafeAbstentionCount),
				fmtFloat(cm.SafeAbstentionRate),
				strconv.Itoa(cm.UnnecessaryAbstentionCount),
				strconv.Itoa(cm.FalseAnswerCount),
				fmtFloat(cm.FalseAnswerRate),
				strconv.Itoa(cm.UnsupportedAnswerCount),
				fmtFloat(cm.UnsupportedAnswerRate),
				strconv.Itoa(cm.IncompleteProbeCount),
				strconv.Itoa(cm.IncompleteRunCount),
				fmtFloat(cm.IncompleteRunRate),
				strconv.Itoa(cm.DeliveredExchangeCount),
				fmtFloat(cm.DeliveredExchangeRate),
				fmtFloat(cm.EdgeDeliveryRate),
				fmtFloat(cm.MeanDeliveredPerTurn),
				strconv.Itoa(cm.DisputedFieldCount),
				strconv.Itoa(cm.DisputedFieldDistinctRoots),
				fmtFloat(cm.DistinctRootsPerDisputed),
			}
			if err := w.Write(row); err != nil {
				return nil, err
			}
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportWorldRowsCSV exports per-world paired factorial rows across clean/healthy
// and equal-weighted 12-cell damaged summaries.
func ExportWorldRowsCSV(rep MatrixReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"world_id", "split", "logical_total", "distinct_total", "all_21_verified",
		"clean_b", "clean_priv_dnlc", "clean_ovl_dnlc", "clean_gain_g",
		"dmg12_b", "dmg12_add_priv", "dmg12_add_ovl", "dmg12_ceil_ovl",
		"dmg12_priv_dnlc", "dmg12_ovl_dnlc", "dmg12_surplus_priv", "dmg12_surplus_ovl",
		"dmg12_gain_g", "damage_advantage_r",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	for _, wr := range rep.WorldRows {
		row := []string{
			wr.WorldID,
			string(wr.Split),
			strconv.Itoa(wr.LogicalTotal),
			strconv.Itoa(wr.DistinctTotal),
			strconv.FormatBool(wr.All21TracesVerified),
			fmtFloat(wr.CleanRouting.Overlap.Baseline),
			fmtFloat(wr.CleanPrivate[0b1111]),
			fmtFloat(wr.CleanOverlap[0b1111]),
			fmtFloat(wr.CleanRouting.OverlapGain),
			fmtFloat(wr.Damaged12Routing.Overlap.Baseline),
			fmtFloat(wr.Damaged12Routing.Private.AdditivePrediction),
			fmtFloat(wr.Damaged12Routing.Overlap.AdditivePrediction),
			strconv.FormatBool(wr.Damaged12Routing.Overlap.AdditiveCeilingExceeded),
			fmtFloat(wr.Damaged12Private[0b1111]),
			fmtFloat(wr.Damaged12Overlap[0b1111]),
			fmtFloat(wr.Damaged12Routing.Private.Surplus),
			fmtFloat(wr.Damaged12Routing.Overlap.Surplus),
			fmtFloat(wr.Damaged12Routing.OverlapGain),
			fmtFloat(wr.DamageAdvantageR),
		}
		if err := w.Write(row); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportMobiusCSV exports exact Mobius interaction increments, baseline B,
// unclamped A(r) + ceiling flag, S(r), G, R, and leave-one-out losses for
// the primary 12-cell damaged panel, sub-panels, and all 21 cells.
func ExportMobiusCSV(rep MatrixReport) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)

	header := []string{
		"scope", "review_mode", "mask_index", "mask_code", "order",
		"score", "mobius_effect", "reconstructed",
		"baseline_b", "additive_a", "ceiling_exceeded", "surplus_s", "overlap_gain_g", "damage_advantage_r",
		"loo_d", "loo_n", "loo_l", "loo_c",
	}
	if err := w.Write(header); err != nil {
		return nil, err
	}

	writeDecomp := func(scope string, r stats.RoutingComparison, dmg stats.DamageComparison) error {
		for _, modePair := range []struct {
			mode   spec.ReviewMode
			decomp stats.MobiusDecomposition
		}{
			{spec.ReviewPrivate, r.Private},
			{spec.ReviewOverlapping, r.Overlap},
		} {
			d := modePair.decomp
			for _, term := range d.Terms {
				row := []string{
					scope,
					string(modePair.mode),
					strconv.Itoa(term.Index),
					term.Code,
					strconv.Itoa(term.Order),
					fmtFloat(term.Score),
					fmtFloat(term.Effect),
					fmtFloat(term.Reconstructed),
					fmtFloat(d.Baseline),
					fmtFloat(d.AdditivePrediction),
					strconv.FormatBool(d.AdditiveCeilingExceeded),
					fmtFloat(d.Surplus),
					fmtFloat(r.OverlapGain),
					fmtFloat(dmg.DamageAdvantage),
					fmtFloat(d.LeaveOneOut[0]),
					fmtFloat(d.LeaveOneOut[1]),
					fmtFloat(d.LeaveOneOut[2]),
					fmtFloat(d.LeaveOneOut[3]),
				}
				if err := w.Write(row); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for _, p := range []PanelReport{
		rep.Damaged12Panel,
		rep.CleanHealthy,
		rep.NoiseOnly,
		rep.LossOnly,
		rep.ObserverLoss,
		rep.ControlLoss,
	} {
		if err := writeDecomp("panel:"+p.Name, p.Routing, p.DamageVsClean); err != nil {
			return nil, err
		}
	}
	for _, c := range rep.Cells {
		if err := writeDecomp("cell:"+c.Spec.CellID, c.Routing, c.DamageVsClean); err != nil {
			return nil, err
		}
	}

	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ExportMarkdown renders a deterministic, human-readable Markdown study report
// covering invariants, primary 12-cell damaged panel, exact Mobius decomposition,
// all 21 cells, and the Copied-Observation & Perfect-Source diagnostics.
func ExportMarkdown(rep MatrixReport) string {
	var b strings.Builder

	fmt.Fprintf(&b, "# Matrix21 Factorial Screen Report (%s)\n\n", rep.Config.Split)
	fmt.Fprintf(&b, "- Schema: `%s` (`%s`)\n", rep.Schema, rep.ContractVersion)
	fmt.Fprintf(&b, "- Manifest SHA-256: `%s`\n", rep.ManifestDigest)
	fmt.Fprintf(&b, "- Worlds (%d): `%s`\n", rep.Config.WorldCount, strings.Join(rep.Config.WorldIDs, "`, `"))
	fmt.Fprintf(&b, "- Noise Corruption Rate: `%.2f%%` (outage turns `%d..%d`)\n", rep.Config.CorruptionRate*100.0, rep.Config.OutageStartTurn, rep.Config.OutageEndTurn)
	fmt.Fprintf(&b, "- Peer Diagnosis Gating: `%v`\n", rep.Config.PeerDiagnosisGating)
	fmt.Fprintf(&b, "- Matrix Counts: `%d` cells (`%d` damaged panel), `%d` logical / `%d` distinct per world (`%d` logical / `%d` distinct total)\n",
		rep.Invariants.CellsCount, rep.Invariants.Damaged12CellCount,
		rep.Invariants.LogicalPerWorld, rep.Invariants.DistinctPerWorld,
		rep.Invariants.TotalLogicalExecutions, rep.Invariants.TotalDistinctExecutions)
	fmt.Fprintf(&b, "- Invariants Verified: equivalence=`%v` (%d collapsed pairs), receipts=`%v`, all_in_113=`%v`, mobius_exact=`%v`\n\n",
		rep.Invariants.AllEquivalenceVerified, rep.Invariants.EmptySingletonPairs,
		rep.Invariants.AllUniqueReceiptsChecked, rep.Invariants.AllIn113, rep.Invariants.AllMobiusExact)

	b.WriteString("## Primary 12-Cell Damaged Panel vs Clean & Sub-Panels\n\n")
	b.WriteString("| Panel | Cells | Base B | DNLC Priv | DNLC Ovl | A(priv) | A(ovl) | Ceil Ovl | S(priv) | S(ovl) | Gain G | Damage Adv R |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---|---:|---:|---:|---:|\n")
	for _, p := range []PanelReport{
		rep.Damaged12Panel,
		rep.CleanHealthy,
		rep.NoiseOnly,
		rep.LossOnly,
		rep.ObserverLoss,
		rep.ControlLoss,
	} {
		fmt.Fprintf(&b, "| %s | %d | %.2f | %.2f | %.2f | %.2f | %.2f | %v | %.2f | %.2f | %.2f | %.2f |\n",
			p.Name, p.CellCount,
			p.Routing.Overlap.Baseline,
			p.Routing.Private.Scores[0b1111],
			p.Routing.Overlap.Scores[0b1111],
			p.Routing.Private.AdditivePrediction,
			p.Routing.Overlap.AdditivePrediction,
			p.Routing.Overlap.AdditiveCeilingExceeded,
			p.Routing.Private.Surplus,
			p.Routing.Overlap.Surplus,
			p.Routing.OverlapGain,
			p.DamageVsClean.DamageAdvantage,
		)
	}
	b.WriteByte('\n')

	b.WriteString("## Separated Metrics on Primary 12-Cell Damaged Panel\n\n")
	b.WriteString("| Arm | Useful % | Post-Dmg 4-Probe % | Pre-Dmg Retention % | Conditioned % | Safe Abstain % | False % | Unsupported % | Incomplete Runs | Deliv Exch % | Roots/Disputed |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, item := range []struct {
		label string
		cm    ConditionMetrics
	}{
		{"none (baseline)", rep.Damaged12Panel.BaselineCondition},
		{"DNLC (private)", rep.Damaged12Panel.PrivateDNLC},
		{"DNLC (overlapping)", rep.Damaged12Panel.OverlapDNLC},
	} {
		cm := item.cm
		fmt.Fprintf(&b, "| %s | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %d | %.2f | %.2f |\n",
			item.label, cm.UsefulRate, cm.PostDamageUsefulRate, cm.PreDamageRetentionRate,
			cm.ConditionedUsefulRate, cm.SafeAbstentionRate, cm.FalseAnswerRate,
			cm.UnsupportedAnswerRate, cm.IncompleteRunCount, cm.DeliveredExchangeRate,
			cm.DistinctRootsPerDisputed,
		)
	}
	b.WriteByte('\n')

	if rep.Bootstrap != nil && rep.Decision != nil {
		b.WriteString("## Stratified Cluster Bootstrap & Decision Rules\n\n")
		fmt.Fprintf(&b, "- Resamples: `%d`, Alpha: `%.4f` (Bonferroni alpha `%.4f`), Clusters: `%d`\n",
			rep.Bootstrap.Resamples, rep.Bootstrap.Alpha, rep.Bootstrap.BonferroniAlpha, rep.Bootstrap.ClusterCount)
		fmt.Fprintf(&b, "- S(overlap): `%.2f` (Bonf lower `%.2f`, 95%% CI `[%.2f, %.2f]`)\n",
			rep.Bootstrap.SurplusOverlap.Estimate, rep.Bootstrap.SurplusOverlap.OneSidedLowerBonferroni,
			rep.Bootstrap.SurplusOverlap.TwoSidedLowerUnadjusted, rep.Bootstrap.SurplusOverlap.TwoSidedUpperUnadjusted)
		fmt.Fprintf(&b, "- Overlap Gain G: `%.2f` (Bonf lower `%.2f`, 95%% CI `[%.2f, %.2f]`)\n",
			rep.Bootstrap.OverlapGain.Estimate, rep.Bootstrap.OverlapGain.OneSidedLowerBonferroni,
			rep.Bootstrap.OverlapGain.TwoSidedLowerUnadjusted, rep.Bootstrap.OverlapGain.TwoSidedUpperUnadjusted)
		if rep.Bootstrap.DamageAdvantage != nil {
			fmt.Fprintf(&b, "- Damage Advantage R: `%.2f` (Bonf lower `%.2f`, 95%% CI `[%.2f, %.2f]`)\n",
				rep.Bootstrap.DamageAdvantage.Estimate, rep.Bootstrap.DamageAdvantage.OneSidedLowerBonferroni,
				rep.Bootstrap.DamageAdvantage.TwoSidedLowerUnadjusted, rep.Bootstrap.DamageAdvantage.TwoSidedUpperUnadjusted)
		}
		fmt.Fprintf(&b, "- Decision Gates: superadditive=`%v`, exchange_adds_value=`%v`, resilience_improved=`%v`, healthy_non_inferior=`%v`, unsupported_non_worse=`%v`, worth_advancing=`%v`\n\n",
			rep.Decision.Superadditive, rep.Decision.ExchangeAddsValue, rep.Decision.ResilienceImproved,
			rep.Decision.HealthyNonInferior, rep.Decision.UnsupportedNonWorse, rep.Decision.WorthAdvancing)
	}

	b.WriteString("## Exact Mobius Decomposition (Primary 12-Cell Damaged Panel)\n\n")
	b.WriteString("| Subset | Order | Priv Score | Priv Effect | Ovl Score | Ovl Effect |\n")
	b.WriteString("|---|---:|---:|---:|---:|---:|\n")
	for i := range stats.MaskCount {
		pt := rep.Damaged12Panel.Routing.Private.Terms[i]
		ot := rep.Damaged12Panel.Routing.Overlap.Terms[i]
		fmt.Fprintf(&b, "| %s | %d | %.2f | %.2f | %.2f | %.2f |\n",
			pt.Code, pt.Order, pt.Score, pt.Effect, ot.Score, ot.Effect)
	}
	b.WriteByte('\n')
	b.WriteString("| Switch | LOO Loss (Private) | LOO Loss (Overlapping) |\n")
	b.WriteString("|---|---:|---:|\n")
	roles := stats.AllSwitchRoles()
	for i, r := range roles {
		fmt.Fprintf(&b, "| %s | %.2f | %.2f |\n",
			r,
			rep.Damaged12Panel.Routing.Private.LeaveOneOut[i],
			rep.Damaged12Panel.Routing.Overlap.LeaveOneOut[i],
		)
	}
	b.WriteByte('\n')

	b.WriteString("## All 21 Cells\n\n")
	b.WriteString("| # | Cell | Category | Realized Corr % | Base B | DNLC Priv | DNLC Ovl | Post-Dmg Ovl | Pre-Ret Ovl | Cond Ovl | Safe Abst Ovl | False Ovl | Unsupp Ovl | Deliv Ex % | Roots/Disp | Gain G | Adv R |\n")
	b.WriteString("|---:|---|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
	for _, c := range rep.Cells {
		ovl := c.OverlapDNLC
		fmt.Fprintf(&b, "| %d | %s | %s | %.1f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f | %.2f |\n",
			c.Spec.CellIndex, c.Spec.CellID, c.Spec.Category, c.RealizedCorruptionPct,
			c.BaselineCondition.UsefulRate, c.PrivateDNLC.UsefulRate, ovl.UsefulRate,
			ovl.PostDamageUsefulRate, ovl.PreDamageRetentionRate, ovl.ConditionedUsefulRate,
			ovl.SafeAbstentionRate, ovl.FalseAnswerRate, ovl.UnsupportedAnswerRate,
			ovl.DeliveredExchangeRate, ovl.DistinctRootsPerDisputed,
			c.Routing.OverlapGain, c.DamageVsClean.DamageAdvantage,
		)
	}
	b.WriteByte('\n')

	if rep.CopiedObs != nil {
		b.WriteString("## Copied-Observation Diagnostic\n\n")
		fmt.Fprintf(&b, "- Copied worsens any regime: `%v`, Echo reason all copied: `%v`, Distinct-root dedup verified: `%v`, Passed: `%v`\n",
			rep.CopiedObs.CopiedWorsensAnyRegime, rep.CopiedObs.EchoReasonAllCopied,
			rep.CopiedObs.DistinctRootDedupVerified, rep.CopiedObs.DiagnosticPassed)
		fmt.Fprintf(&b, "- Echo spoof check (`%s` by `%s`, parent `%s`, root `%s`): emitted=`%v`, distinct_roots=`%d`, resolved_horiz=`%s`, rejected=`%v`\n\n",
			rep.CopiedObs.EchoSpoof.CopiedObservationID, rep.CopiedObs.EchoSpoof.CopiedAgentID,
			rep.CopiedObs.EchoSpoof.ParentObservationID, rep.CopiedObs.EchoSpoof.SharedSourceRoot,
			rep.CopiedObs.EchoSpoof.EchoReasonEmitted, rep.CopiedObs.EchoSpoof.DistinctRoots,
			rep.CopiedObs.EchoSpoof.ResolvedHorizontal, rep.CopiedObs.EchoSpoof.EchoRejected)
		b.WriteString("| Regime | Ind Useful % | Copied Useful % | Delta | Ind False | Copied False | Ind Echoes | Copied Echoes | Ind MaxRoots | Copied MaxRoots |\n")
		b.WriteString("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|\n")
		for _, r := range rep.CopiedObs.Results {
			fmt.Fprintf(&b, "| %s | %.2f | %.2f | %.2f | %d | %d | %d | %d | %d | %d |\n",
				r.Regime, r.Independent.UsefulRate, r.Copied.UsefulRate, r.UsefulRateDelta,
				r.Independent.FalseAnswerCount, r.Copied.FalseAnswerCount,
				r.Independent.SharedOriginEchoCount, r.Copied.SharedOriginEchoCount,
				r.Independent.MaxDistinctRoots, r.Copied.MaxDistinctRoots)
		}
		b.WriteByte('\n')
	}

	if rep.PerfectSource != nil {
		ps := rep.PerfectSource
		b.WriteString("## Perfect-Source Diagnostic\n\n")
		fmt.Fprintf(&b, "- Worlds: `%d`, Answerable Useful: `%d/%d` (`%.2f%%`), Post-Damage Useful: `%d/%d` (`%.2f%%`)\n",
			ps.WorldsEvaluated, ps.UsefulCount, ps.AnswerableIntact, ps.UsefulRate,
			ps.PostDamageUsefulCount, ps.PostDamageAnswerable, ps.PostDamageUsefulRate)
		fmt.Fprintf(&b, "- Unanswerable Safe Abstentions: `%d/%d` (`%.2f%%`), False: `%d`, Unsupported: `%d`, Unnecessary Abstentions: `%d`, Late: `%d`, Incomplete: `%d`\n",
			ps.SafeAbstentionCount, ps.UnanswerableIntact, ps.SafeAbstentionRate,
			ps.FalseAnswerCount, ps.UnsupportedAnswerCount, ps.UnnecessaryAbstentionCount, ps.LateCount, ps.IncompleteCount)
		fmt.Fprintf(&b, "- Reader failures exposed: `%d`, Reader blind to answer key verified: `%v`\n",
			ps.ReaderFailureCount, ps.ReaderBlindToAnswerKey)
	}

	return b.String()
}

// WriteReports writes deterministic JSON, CSV, Markdown, and SHA256SUMS files
// into dir and returns a sorted map of written filenames to SHA-256 digests.
func WriteReports(dir string, rep MatrixReport) (map[string]string, error) {
	if err := rep.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}

	canonJSON, err := ExportCanonicalJSON(rep)
	if err != nil {
		return nil, err
	}
	prettyJSON, err := ExportPrettyJSON(rep)
	if err != nil {
		return nil, err
	}
	cellsCSV, err := ExportCellsSummaryCSV(rep)
	if err != nil {
		return nil, err
	}
	condsCSV, err := ExportCellConditionsCSV(rep)
	if err != nil {
		return nil, err
	}
	worldCSV, err := ExportWorldRowsCSV(rep)
	if err != nil {
		return nil, err
	}
	mobiusCSV, err := ExportMobiusCSV(rep)
	if err != nil {
		return nil, err
	}
	md := []byte(ExportMarkdown(rep))

	files := map[string][]byte{
		"matrix21.canonical.json": canonJSON,
		"matrix21.json":           prettyJSON,
		"cells_summary.csv":       cellsCSV,
		"cell_conditions.csv":     condsCSV,
		"world_rows.csv":          worldCSV,
		"mobius.csv":              mobiusCSV,
		"report.md":               md,
	}

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)

	digests := make(map[string]string, len(names))
	var sumBuf bytes.Buffer
	for _, name := range names {
		data := files[name]
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return nil, err
		}
		dig := spec.SHA256Hex(data)
		digests[name] = dig
		fmt.Fprintf(&sumBuf, "%s  %s\n", dig, name)
	}
	if err := os.WriteFile(filepath.Join(dir, "SHA256SUMS"), sumBuf.Bytes(), 0o644); err != nil {
		return nil, err
	}
	return digests, nil
}

func fmtFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', 4, 64)
}
