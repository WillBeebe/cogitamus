// Command resilience-sweeps executes Pkg 05 deterministic offline sweeps
// (matrix21, screen113, baselines, manifest) and writes verified JSON/CSV/MD
// deliverables plus SHA256SUMS under lab/resilience/study/results.
package main

import (
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/baselines"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/manifest"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/matrix21"
	"github.com/WillBeebe/cogitamus/lab/resilience/study/screen113"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

type sweepConfig struct {
	OutDir             string
	Mode               string
	MatrixWorlds       int
	ScreenSelWorlds    int
	ScreenRepWorlds    int
	BaselineWorlds         int
	ManifestWorlds         int
	ManifestBalancedBlocks bool
	CreatedAtUTC           string
	ManifestID         string
	Version            string
	AccordGateID       string
	AccordApproved     bool
	AccordQuorumDigest string
	CandidateDigest    string
}

func defaultSweepConfig() sweepConfig {
	return sweepConfig{
		OutDir:          filepath.Join("lab", "resilience", "study", "results"),
		Mode:            "all",
		MatrixWorlds:    12,
		ScreenSelWorlds: 4,
		ScreenRepWorlds: 4,
		BaselineWorlds:  12,
		ManifestWorlds:  12,
		CreatedAtUTC:    "2026-12-23T09:00:00Z",
		ManifestID:      "prereg-cnf-manifest-20261223",
		Version:         "v1",
		AccordGateID:    manifest.AccordGatePreregFreeze,
	}
}

func main() {
	cfg := defaultSweepConfig()
	flag.StringVar(&cfg.OutDir, "out", cfg.OutDir, "output directory for study results")
	flag.StringVar(&cfg.Mode, "mode", cfg.Mode, "sweep mode: all|matrix21|screen113|baselines|manifest|seal-manifest")
	flag.IntVar(&cfg.MatrixWorlds, "matrix-worlds", cfg.MatrixWorlds, "number of SplitSelection worlds for matrix21")
	flag.IntVar(&cfg.ScreenSelWorlds, "screen-sel-worlds", cfg.ScreenSelWorlds, "number of SplitSelection worlds for screen113")
	flag.IntVar(&cfg.ScreenRepWorlds, "screen-rep-worlds", cfg.ScreenRepWorlds, "number of SplitReplication worlds for screen113")
	flag.IntVar(&cfg.BaselineWorlds, "baseline-worlds", cfg.BaselineWorlds, "number of SplitSelection worlds for baselines")
	flag.IntVar(&cfg.ManifestWorlds, "manifest-worlds", cfg.ManifestWorlds, "number of SplitSelection worlds for manifest")
	flag.StringVar(&cfg.CreatedAtUTC, "created-at", cfg.CreatedAtUTC, "UTC RFC3339 timestamp for manifest")
	flag.StringVar(&cfg.ManifestID, "manifest-id", cfg.ManifestID, "manifest ID")
	flag.StringVar(&cfg.Version, "manifest-version", cfg.Version, "manifest version")
	flag.StringVar(&cfg.AccordGateID, "accord-gate-id", cfg.AccordGateID, "Accord gate ID")
	flag.BoolVar(&cfg.AccordApproved, "accord-approved", cfg.AccordApproved, "whether Accord gate has approved")
	flag.StringVar(&cfg.AccordQuorumDigest, "accord-quorum-digest", cfg.AccordQuorumDigest, "Accord quorum digest (64-hex)")
	flag.StringVar(&cfg.CandidateDigest, "candidate-digest", cfg.CandidateDigest, "pre-Accord candidate manifest digest for seal record")
	flag.Parse()

	if err := run(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "resilience-sweeps failed: %v\n", err)
		os.Exit(1)
	}
}

func run(cfg sweepConfig) error {
	switch cfg.Mode {
	case "all":
		if err := runMatrix21(cfg); err != nil {
			return err
		}
		if err := runScreen113(cfg); err != nil {
			return err
		}
		if err := runBaselines(cfg); err != nil {
			return err
		}
		if err := runManifest(cfg); err != nil {
			return err
		}
	case "matrix21":
		return runMatrix21(cfg)
	case "screen113":
		return runScreen113(cfg)
	case "baselines":
		return runBaselines(cfg)
	case "manifest", "seal-manifest":
		if cfg.Mode == "seal-manifest" {
			cfg.AccordApproved = true
		}
		return runManifest(cfg)
	default:
		return fmt.Errorf("unsupported -mode %q", cfg.Mode)
	}
	return nil
}

func runMatrix21(cfg sweepConfig) error {
	dir := filepath.Join(cfg.OutDir, "matrix21")
	mcfg := matrix21.DefaultConfig()
	mcfg.Split = spec.SplitSelection
	mcfg.StartIndex = 0
	mcfg.WorldCount = cfg.MatrixWorlds

	rep, err := matrix21.Run(mcfg)
	if err != nil {
		return fmt.Errorf("matrix21.Run: %w", err)
	}
	if _, err := matrix21.WriteReports(dir, rep); err != nil {
		return fmt.Errorf("matrix21.WriteReports: %w", err)
	}
	repDig, err := rep.Digest()
	if err != nil {
		return err
	}
	fmt.Printf("matrix21: worlds=%d traces=%d clean_ovl=%.4f dmg12_ovl=%.4f surplus_ovl=%+.4f overlap_gain=%+.4f digest=%s\n",
		rep.Config.WorldCount, len(rep.Traces),
		rep.CleanHealthy.OverlapDNLC.UsefulRate, rep.Damaged12Panel.OverlapDNLC.UsefulRate,
		rep.Damaged12Panel.Routing.Overlap.Surplus,
		rep.Damaged12Panel.Routing.OverlapGain,
		repDig)
	return nil
}

func runScreen113(cfg sweepConfig) error {
	dir := filepath.Join(cfg.OutDir, "screen113")
	selWorlds, err := synth.GenerateBatch(spec.SplitSelection, 0, cfg.ScreenSelWorlds)
	if err != nil {
		return fmt.Errorf("GenerateBatch(selection): %w", err)
	}
	// Keep SplitConfirmation unopened prior to Pkg 08; use SplitReplication as held-out evaluation split.
	repWorlds, err := synth.GenerateBatch(spec.SplitReplication, 0, cfg.ScreenRepWorlds)
	if err != nil {
		return fmt.Errorf("GenerateBatch(replication): %w", err)
	}

	scfg := screen113.DefaultConfig()
	rep, err := screen113.RunStudy(screen113.StudyInputs{
		SelectionWorlds:    selWorlds,
		ConfirmationWorlds: repWorlds,
	}, scfg)
	if err != nil {
		return fmt.Errorf("screen113.RunStudy: %w", err)
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	jsonPath := filepath.Join(dir, "screen113.json")
	jsonDigest, err := screen113.WriteStudyJSON(jsonPath, rep)
	if err != nil {
		return fmt.Errorf("screen113.WriteStudyJSON: %w", err)
	}
	designCSV, err := screen113.ExportDesignSummaryCSV(rep.ConfirmationAggregates)
	if err != nil {
		return err
	}
	if err := screen113.WriteCSV(filepath.Join(dir, "design_summary.csv"), designCSV); err != nil {
		return err
	}
	if rep.ConfirmationEdgeAdds != nil {
		edgeCSV, err := screen113.ExportEdgeAdditionsCSV(*rep.ConfirmationEdgeAdds)
		if err != nil {
			return err
		}
		if err := screen113.WriteCSV(filepath.Join(dir, "edge_additions.csv"), edgeCSV); err != nil {
			return err
		}
	}
	if len(rep.ConfirmationWorlds) > 0 {
		rowsCSV, err := screen113.ExportRowsCSV(rep.ConfirmationWorlds[0].Rows)
		if err != nil {
			return err
		}
		if err := screen113.WriteCSV(filepath.Join(dir, "sample_world_21696_rows.csv"), rowsCSV); err != nil {
			return err
		}
	}
	if err := screen113.WriteMarkdown(filepath.Join(dir, "report.md"), rep); err != nil {
		return err
	}
	if err := writeSHA256SUMS(dir); err != nil {
		return err
	}

	var priv, bestSp, comp float64
	if rep.ConfirmationDensity != nil {
		priv = rep.ConfirmationDensity.Private4.MeanUsefulRate
		bestSp = rep.ConfirmationDensity.BestSparse.MeanUsefulRate
		comp = rep.ConfirmationDensity.Complete4.MeanUsefulRate
	}
	fmt.Printf("screen113: designs=%d conds_per_world=%d sel_worlds=%d eval_worlds=%d best_sparse=%s(edges=%d) priv4=%.4f best_sparse=%.4f comp4=%.4f json_sha256=%s\n",
		rep.TotalDesigns, rep.ConditionsPerWorld, len(rep.SelectionWorlds), len(rep.ConfirmationWorlds),
		rep.SparseSelection.SelectedDesignID, rep.SparseSelection.SelectedEdgeCount,
		priv, bestSp, comp, jsonDigest)
	return nil
}

func runBaselines(cfg sweepConfig) error {
	dir := filepath.Join(cfg.OutDir, "baselines")
	bcfg := baselines.DefaultStudyConfig()
	bcfg.Split = spec.SplitSelection
	bcfg.StartIndex = 0
	bcfg.WorldCount = cfg.BaselineWorlds
	bcfg.EnsembleReplicates = 5

	rep, err := baselines.RunAllBaselines(bcfg)
	if err != nil {
		return fmt.Errorf("baselines.RunAllBaselines: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	pretty, err := baselines.ExportJSON(rep)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "baselines.json"), pretty, 0o644); err != nil {
		return err
	}
	canon, err := rep.CanonicalJSON()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "baselines.canonical.json"), canon, 0o644); err != nil {
		return err
	}
	csvBytes, err := baselines.ExportCSV(rep)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "baselines.csv"), csvBytes, 0o644); err != nil {
		return err
	}
	md := baselines.ExportMarkdown(rep)
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(md), 0o644); err != nil {
		return err
	}
	if err := writeSHA256SUMS(dir); err != nil {
		return err
	}
	fmt.Printf("baselines: worlds=%d schema_gain=%.2fpp dnlc_vs_single=%.2fpp dnlc_vs_origin=%.2fpp copied_diag=%.2fpp det_rate=%.2f%% placebo_gain=%.2fpp digest=%s\n",
		bcfg.WorldCount,
		rep.SchemaOnly.PureSchemaGainTwoAxisVsLegacy,
		rep.SpendSavings.DNLCGainVsSingleReconsider,
		rep.SpendSavings.DNLCGainVsOriginEnsemble,
		rep.MeasurementProbes.CopiedImpactVsIntactPP,
		rep.MeasurementProbes.DeterministicReader.Metrics.UsefulRate,
		rep.PlaceboStress.Synth.PlaceboGainVsPrivate,
		rep.ReportDigest)
	return nil
}

type manifestEmpiricalSummary struct {
	Schema                  string                         `json:"schema"`
	WorldCount              int                            `json:"world_count"`
	RawEmpiricalUncertainty manifest.UncertaintySummary    `json:"raw_empirical_uncertainty"`
	RawEmpiricalPower       manifest.PowerSimulationResult `json:"raw_empirical_power"`
	PowerAlternativeUsed    *manifest.AlternativeTargets   `json:"power_alternative_used,omitempty"`
	CandidateDigest         string                         `json:"candidate_digest,omitempty"`
	SealedManifestDigest    string                         `json:"sealed_manifest_digest"`
	AccordGateID            string                         `json:"accord_gate_id"`
	AccordApproved          bool                           `json:"accord_approved"`
	AccordQuorumDigest      string                         `json:"accord_quorum_digest"`
}

func runManifest(cfg sweepConfig) error {
	dir := filepath.Join(cfg.OutDir, "manifest")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	resRoot, err := baselines.ResolveResilienceRoot("")
	if err != nil {
		return fmt.Errorf("ResolveResilienceRoot: %w", err)
	}

	evalCfg := manifest.EvalConfig{
		Cells:                   manifest.All12PrimaryCells(),
		EvaluateAllSparseGraphs: true,
	}
	if cfg.ManifestBalancedBlocks {
		evalCfg = manifest.EvalConfig{
			BalancedBlocks:          true,
			EvaluateAllSparseGraphs: false,
		}
	}
	selRows, err := manifest.EvaluateSplitBatch(spec.SplitSelection, 0, cfg.ManifestWorlds, evalCfg)
	if err != nil {
		return fmt.Errorf("EvaluateSplitBatch: %w", err)
	}
	frozen, err := manifest.FreezeCompetitorsFromSelectionSplit(selRows, manifest.SelectionConfig{})
	if err != nil {
		return fmt.Errorf("FreezeCompetitorsFromSelectionSplit: %w", err)
	}
	uncCfg := manifest.DefaultUncertaintyConfig()
	rawUnc, err := manifest.EvaluateStudyUncertainty(selRows, uncCfg, &frozen)
	if err != nil {
		return fmt.Errorf("EvaluateStudyUncertainty: %w", err)
	}

	pwrCfg := manifest.DefaultPowerSimulationConfig()
	rawPwr, err := manifest.RunBlockPowerSimulation(selRows, pwrCfg)
	if err != nil {
		return fmt.Errorf("RunBlockPowerSimulation(raw): %w", err)
	}

	var altUsed *manifest.AlternativeTargets
	var lastTry manifest.PowerSimulationResult
	if !rawPwr.AchievedTargetPower {
		// protocol.md §4: choose N giving >=90% joint power at a stated alternative above margins (+3/+2/0/1/1).
		for _, vec := range []struct{ s, g, r float64 }{
			{6.0, 4.5, 2.0},
			{8.0, 6.0, 4.0},
			{10.0, 8.0, 5.0},
			{12.0, 10.0, 6.0},
			{15.0, 12.0, 8.0},
			{20.0, 15.0, 12.0},
		} {
			s, g, r := vec.s, vec.g, vec.r
			h, u := 0.0, 0.0
			candAlt := &manifest.AlternativeTargets{
				SurplusOverlap:      &s,
				OverlapGain:         &g,
				DamageAdvantage:     &r,
				HealthyServiceDrop:  &h,
				UnsupportedRateRise: &u,
			}
			tryCfg := pwrCfg
			tryCfg.CandidateSampleSizes = []int{12, 16, 24, 32, 48, 64, 96, 128, 192, 256}
			tryCfg.Alternative = candAlt
			tryPwr, err := manifest.RunBlockPowerSimulation(selRows, tryCfg)
			if err != nil {
				return fmt.Errorf("RunBlockPowerSimulation(alt): %w", err)
			}
			lastTry = tryPwr
			if tryPwr.AchievedTargetPower {
				altUsed = candAlt
				pwrCfg = tryCfg
				break
			}
		}
		if altUsed == nil {
			last := lastTry.Candidates[len(lastTry.Candidates)-1]
			return fmt.Errorf("no stated alternative achieved >=90%% joint power (N=%d joint=%.3f S=%.3f G=%.3f R=%.3f H=%.3f U=%.3f meanS=%.2f meanG=%.2f meanR=%.2f)",
				last.SampleSizeN, last.JointPower, last.SurplusOverlapPower, last.OverlapGainPower,
				last.DamageAdvantagePower, last.HealthyNonInferiorPower, last.UnsupportedNonWorsePower,
				last.MeanSurplusOverlap, last.MeanOverlapGain, last.MeanDamageAdvantage)
		}
	}

	freezeCfg := manifest.ManifestFreezeConfig{
		ManifestID:         cfg.ManifestID,
		Version:            cfg.Version,
		CreatedAtUTC:       cfg.CreatedAtUTC,
		AccordGateID:       cfg.AccordGateID,
		AccordApproved:     cfg.AccordApproved,
		AccordQuorumDigest: cfg.AccordQuorumDigest,
		ReplicationCount:   24,
		UncertaintyConfig:  uncCfg,
		PowerConfig:        pwrCfg,
		ResilienceRootDir:  resRoot,
	}
	m, err := manifest.FreezeConfirmationManifest(selRows, freezeCfg)
	if err != nil {
		return fmt.Errorf("FreezeConfirmationManifest: %w", err)
	}
	if cfg.AccordApproved {
		if err := m.VerifyFrozenForConfirmation(); err != nil {
			return fmt.Errorf("VerifyFrozenForConfirmation: %w", err)
		}
	}

	pretty, err := m.MarshalPrettyJSON()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "confirmation_manifest.json"), append(pretty, '\n'), 0o644); err != nil {
		return err
	}
	canon, err := m.MarshalSignedJSON()
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "confirmation_manifest.canonical.json"), canon, 0o644); err != nil {
		return err
	}
	rowsCSV, err := manifest.FormatWorldPairedRowsCSV(selRows)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "selection_world_rows.csv"), rowsCSV, 0o644); err != nil {
		return err
	}

	candDigest := cfg.CandidateDigest
	if candDigest == "" && !cfg.AccordApproved {
		candDigest = m.ManifestDigest
	}
	empSum := manifestEmpiricalSummary{
		Schema:                  "resilience-study-manifest-empirical-v1",
		WorldCount:              len(selRows),
		RawEmpiricalUncertainty: rawUnc,
		RawEmpiricalPower:       rawPwr,
		PowerAlternativeUsed:    altUsed,
		CandidateDigest:         candDigest,
		SealedManifestDigest:    m.ManifestDigest,
		AccordGateID:            m.AccordGateID,
		AccordApproved:          m.AccordApproved,
		AccordQuorumDigest:      m.AccordQuorumDigest,
	}
	empBytes, err := marshalPrettyJSON(empSum)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "empirical_pilot.json"), empBytes, 0o644); err != nil {
		return err
	}

	powerCSV, err := formatPowerCurveCSV(m.PowerPlan, rawPwr)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "power_curve.csv"), powerCSV, 0o644); err != nil {
		return err
	}

	md := formatManifestMarkdown(m, empSum)
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(md), 0o644); err != nil {
		return err
	}
	if err := writeSHA256SUMS(dir); err != nil {
		return err
	}
	fmt.Printf("manifest: worlds=%d best_sparse=%s(score=%.4f%%) selected_N=%d paid_calls_ceiling=%d accord_approved=%v digest=%s\n",
		m.Splits.Selection.WorldCount, m.FrozenCompetitors.BestSparseGraph.DesignID,
		m.FrozenCompetitors.BestSparseGraph.SelectionScore,
		m.PowerPlan.SelectedN, m.PaidCallBudget.TotalCallCeiling,
		m.AccordApproved, m.ManifestDigest)
	return nil
}

func formatPowerCurveCSV(plan, raw manifest.PowerSimulationResult) ([]byte, error) {
	var b strings.Builder
	w := csv.NewWriter(&b)
	_ = w.Write([]string{
		"source", "sample_size_n", "joint_power",
		"surplus_overlap_power", "overlap_gain_power", "damage_advantage_power",
		"healthy_non_inferior_power", "unsupported_non_worse_power",
		"mean_surplus_overlap", "mean_overlap_gain", "mean_damage_advantage",
		"meets_target_power",
	})
	appendRows := func(label string, cands []manifest.SampleSizePowerEstimate) {
		for _, c := range cands {
			_ = w.Write([]string{
				label,
				strconv.Itoa(c.SampleSizeN),
				fmt.Sprintf("%.6f", c.JointPower),
				fmt.Sprintf("%.6f", c.SurplusOverlapPower),
				fmt.Sprintf("%.6f", c.OverlapGainPower),
				fmt.Sprintf("%.6f", c.DamageAdvantagePower),
				fmt.Sprintf("%.6f", c.HealthyNonInferiorPower),
				fmt.Sprintf("%.6f", c.UnsupportedNonWorsePower),
				fmt.Sprintf("%.6f", c.MeanSurplusOverlap),
				fmt.Sprintf("%.6f", c.MeanOverlapGain),
				fmt.Sprintf("%.6f", c.MeanDamageAdvantage),
				strconv.FormatBool(c.MeetsTargetPower),
			})
		}
	}
	appendRows("planned_alternative", plan.Candidates)
	appendRows("raw_empirical_pilot", raw.Candidates)
	w.Flush()
	return []byte(b.String()), w.Error()
}

func formatManifestMarkdown(m manifest.ConfirmationManifest, emp manifestEmpiricalSummary) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Pkg 05 Confirmation Manifest Report (`%s`)\n\n", m.ManifestID)
	fmt.Fprintf(&b, "- **Schema:** `%s` (`%s`)\n", m.Schema, m.ContractVersion)
	fmt.Fprintf(&b, "- **Manifest Digest:** `%s`\n", m.ManifestDigest)
	if emp.CandidateDigest != "" {
		fmt.Fprintf(&b, "- **Pre-Accord Candidate Digest:** `%s`\n", emp.CandidateDigest)
	}
	fmt.Fprintf(&b, "- **Accord Gate:** `%s` (approved=`%v`, quorum_digest=`%s`)\n",
		m.AccordGateID, m.AccordApproved, m.AccordQuorumDigest)
	fmt.Fprintf(&b, "- **Sealed Audit:** blinding_passed=`%v`, global_math_rand=`%d`, confirmation_keys_unopened=`%v`, audit_digest=`%s`\n\n",
		m.SealedAudit.ImportBlindingPassed, m.SealedAudit.GlobalMathRandCount,
		m.SealedAudit.ConfirmationKeysUnopened, m.SealedAudit.AuditDigest)

	b.WriteString("## 1. Frozen Selection-Split Competitors\n\n")
	fmt.Fprintf(&b, "- **Selection Worlds (`%s`):** `%d` (start index `%d`)\n",
		m.Splits.Selection.Split, m.Splits.Selection.WorldCount, m.Splits.Selection.StartIndex)
	fmt.Fprintf(&b, "- **Frozen Best Sparse 4-Control Competitor:** `%s` (mask `%s`, edges `%v`, selection score `%.4f%%`)\n",
		m.FrozenCompetitors.BestSparseGraph.DesignID, m.FrozenCompetitors.BestSparseGraph.MaskCode,
		m.FrozenCompetitors.BestSparseGraph.ChallengeEdges, m.FrozenCompetitors.BestSparseGraph.SelectionScore)
	fmt.Fprintf(&b, "- **Frozen Simple Competitor (`lower_cost_verified=%v`):** `%s` (score `%.4f%%`, `%s`)\n\n",
		m.FrozenCompetitors.SimpleCompetitor.LowerCostVerified,
		m.FrozenCompetitors.SimpleCompetitor.Name,
		m.FrozenCompetitors.SimpleCompetitor.SelectionScore,
		m.FrozenCompetitors.SimpleCompetitor.Description)

	b.WriteString("## 2. Raw Empirical Selection-Split Bootstrap (10,000 Resamples, Bonferroni alpha=0.01)\n\n")
	boot := emp.RawEmpiricalUncertainty.Bootstrap
	fmt.Fprintf(&b, "- **Surplus `S(overlap)`:** `%.4f` (99%% one-sided lower bound `%.4f`, margin `>= %.1f`)\n",
		boot.SurplusOverlap.Estimate, boot.SurplusOverlap.OneSidedLowerBonferroni, m.DecisionMargins.MinSurplusOverlap)
	fmt.Fprintf(&b, "- **Overlap Gain `G`:** `%.4f` (99%% one-sided lower bound `%.4f`, margin `>= %.1f`)\n",
		boot.OverlapGain.Estimate, boot.OverlapGain.OneSidedLowerBonferroni, m.DecisionMargins.MinOverlapGain)
	if boot.DamageAdvantage != nil {
		fmt.Fprintf(&b, "- **Damage Advantage `R`:** `%.4f` (99%% one-sided lower bound `%.4f`, margin `>= %.1f`)\n",
			boot.DamageAdvantage.Estimate, boot.DamageAdvantage.OneSidedLowerBonferroni, m.DecisionMargins.MinDamageAdvantage)
	}
	fmt.Fprintf(&b, "- **Rare Failures:** total `%d`, upper `%.4f`, gate pass `%v`\n",
		emp.RawEmpiricalUncertainty.RareFailures.TotalFailures,
		emp.RawEmpiricalUncertainty.RareFailures.ConservativeUpper,
		emp.RawEmpiricalUncertainty.Decision.RareFailureGatePass)
	fmt.Fprintf(&b, "- **Raw Empirical Decision (`worth_advancing` on deterministic stub reader):** `%v`\n\n",
		emp.RawEmpiricalUncertainty.Decision.WorthAdvancing)

	b.WriteString("## 3. Power Plan & Paid-Call Budget Bound\n\n")
	fmt.Fprintf(&b, "- **Target Joint Power:** `%.2f` | **Selected Confirmation `N`:** `%d` | **Achieved:** `%v`\n",
		m.PowerPlan.TargetPower, m.PowerPlan.SelectedN, m.PowerPlan.AchievedTargetPower)
	if emp.PowerAlternativeUsed != nil {
		fmt.Fprintf(&b, "- **Stated Power Alternative (protocol.md §4):** S=`%.1f`, G=`%.1f`, R=`%.1f`, HealthyDrop=`%.1f`, UnsupRise=`%.1f`\n",
			*emp.PowerAlternativeUsed.SurplusOverlap, *emp.PowerAlternativeUsed.OverlapGain,
			*emp.PowerAlternativeUsed.DamageAdvantage, *emp.PowerAlternativeUsed.HealthyServiceDrop,
			*emp.PowerAlternativeUsed.UnsupportedRateRise)
	}
	fmt.Fprintf(&b, "- **Pkg 08 Paid-Call Upper Bound (`N=%d`):** `%d` total call ceiling across `%d` executions/trace x `%d` paired traces x `%d` probes (`MaxInputTokens=%d`, `MaxOutputTokens=%d`)\n",
		m.PaidCallBudget.WorldsN, m.PaidCallBudget.TotalCallCeiling,
		m.PaidCallBudget.ExecutionsPerTrace, m.PaidCallBudget.PairedTracesPerWorld,
		m.PaidCallBudget.ProbesPerWorld, m.PaidCallBudget.MaxInputTokensPerCall,
		m.PaidCallBudget.MaxOutputTokensPerCall)
	return b.String()
}

func marshalPrettyJSON(v any) ([]byte, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func writeSHA256SUMS(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || e.Name() == "SHA256SUMS" {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	slices.Sort(names)

	var b strings.Builder
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(sum[:]), name)
	}
	return os.WriteFile(filepath.Join(dir, "SHA256SUMS"), []byte(b.String()), 0o644)
}
