package screen113

import (
	"fmt"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/noise"
	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const defaultReplyDeadline int64 = 500

// DefaultConfig returns the standard Pkg 05 factorial screen configuration,
// matching replay.RunMovingCupFork / replay.EvaluateSynthPanel with
// PeerDiagnosisForMissingField: true and ReplyDeadline: 500.
// Note: passing a zero-value Config{} defaults numeric/string zero fields
// (including normalizing ReplyDeadline == 0 to 500) while leaving boolean
// Policy.PeerDiagnosisForMissingField as false (matching
// replay.NewConfiguredRouter).
func DefaultConfig() Config {
	return Config{
		CorruptionRate:     faults.DefaultCorruptionRate,
		OutageStartTurn:    faults.DefaultOutageStartTurn,
		OutageEndTurn:      faults.DefaultOutageEndTurn,
		BootstrapResamples: stats.DefaultBootstrapResamples,
		BootstrapSeed:      "cogitamus-resilience-screen113-bootstrap-v1",
		Policy: AdapterPolicy{
			ReplyDeadline:                defaultReplyDeadline,
			PeerDiagnosisForMissingField: true,
		},
	}
}

func resolveConfig(cfg Config) (Config, spec.BudgetLimits, string, string, error) {
	out := cfg
	if out.CorruptionRate < 0 || out.CorruptionRate > 1 || math.IsNaN(out.CorruptionRate) || math.IsInf(out.CorruptionRate, 0) {
		return Config{}, spec.BudgetLimits{}, "", "", fmt.Errorf("%w: corruption_rate %v outside [0,1]", ErrInvalidConfig, out.CorruptionRate)
	}
	if out.CorruptionRate == 0 {
		out.CorruptionRate = faults.DefaultCorruptionRate
	}
	budgets := spec.DefaultBudgets()
	if out.Budgets != nil {
		budgets = *out.Budgets
		if err := budgets.Within(spec.DefaultBudgets()); err != nil {
			return Config{}, spec.BudgetLimits{}, "", "", fmt.Errorf("%w: %v", ErrBudgetViolation, err)
		}
	}
	if out.OutageStartTurn < 0 || out.OutageEndTurn < 0 {
		return Config{}, spec.BudgetLimits{}, "", "", fmt.Errorf("%w: invalid outage window [%d..%d]", ErrInvalidConfig, out.OutageStartTurn, out.OutageEndTurn)
	}
	if out.OutageStartTurn == 0 {
		out.OutageStartTurn = faults.DefaultOutageStartTurn
	}
	if out.OutageEndTurn == 0 {
		out.OutageEndTurn = faults.DefaultOutageEndTurn
	}
	if out.OutageStartTurn < 1 || out.OutageEndTurn < out.OutageStartTurn || out.OutageEndTurn > budgets.MaxObservations {
		return Config{}, spec.BudgetLimits{}, "", "", fmt.Errorf("%w: invalid outage window [%d..%d]", ErrInvalidConfig, out.OutageStartTurn, out.OutageEndTurn)
	}
	if out.BootstrapResamples < 0 {
		return Config{}, spec.BudgetLimits{}, "", "", fmt.Errorf("%w: bootstrap_resamples %d outside [%d..%d]", ErrInvalidConfig, out.BootstrapResamples, stats.MinBootstrapResamples, stats.MaxBootstrapResamples)
	}
	if out.BootstrapResamples == 0 {
		out.BootstrapResamples = stats.DefaultBootstrapResamples
	}
	if out.BootstrapResamples < stats.MinBootstrapResamples || out.BootstrapResamples > stats.MaxBootstrapResamples {
		return Config{}, spec.BudgetLimits{}, "", "", fmt.Errorf("%w: bootstrap_resamples %d outside [%d..%d]", ErrInvalidConfig, out.BootstrapResamples, stats.MinBootstrapResamples, stats.MaxBootstrapResamples)
	}
	if out.BootstrapSeed == "" {
		out.BootstrapSeed = "cogitamus-resilience-screen113-bootstrap-v1"
	}
	if err := validateAndNormalizePolicy(&out.Policy); err != nil {
		return Config{}, spec.BudgetLimits{}, "", "", err
	}
	budgetsDig, err := spec.CanonicalDigest(budgets)
	if err != nil {
		return Config{}, spec.BudgetLimits{}, "", "", err
	}
	policyDig, err := computePolicyDigest(out.Policy, out.PolicyTag)
	if err != nil {
		return Config{}, spec.BudgetLimits{}, "", "", err
	}
	return out, budgets, budgetsDig, policyDig, nil
}

func validateAndNormalizePolicy(p *AdapterPolicy) error {
	if p.EvaluationTime < 0 {
		return fmt.Errorf("%w: negative policy evaluation_time %d", ErrInvalidConfig, p.EvaluationTime)
	}
	if p.ReplyDeadline < 0 {
		return fmt.Errorf("%w: negative policy reply_deadline %d", ErrInvalidConfig, p.ReplyDeadline)
	}
	if p.ReplyDeadline == 0 {
		p.ReplyDeadline = defaultReplyDeadline
	}
	if p.NoiseConfig != nil {
		nc := *p.NoiseConfig
		for _, f := range nc.Fields {
			if !f.Valid() {
				return fmt.Errorf("%w: invalid policy noise field %q", ErrInvalidConfig, f)
			}
		}
		for _, r := range nc.Roles {
			if !r.Valid() {
				return fmt.Errorf("%w: invalid policy noise role %q", ErrInvalidConfig, r)
			}
		}
		if nc.FlickerReason != "" && !noise.IsFlickerReason(nc.FlickerReason) {
			return fmt.Errorf("%w: invalid policy noise flicker_reason %q", ErrInvalidConfig, nc.FlickerReason)
		}
		if nc.MaxChallenges < 0 || nc.RemainingRounds < 0 || nc.ReplyDeadline < 0 {
			return fmt.Errorf("%w: negative policy noise config count (max_challenges=%d remaining_rounds=%d reply_deadline=%d)",
				ErrInvalidConfig, nc.MaxChallenges, nc.RemainingRounds, nc.ReplyDeadline)
		}
		nc.Fields = slices.Clone(nc.Fields)
		nc.Roles = slices.Clone(nc.Roles)
		p.NoiseConfig = &nc
	}
	return nil
}

func effectiveWorkers(requested int) int {
	if requested > 0 {
		return requested
	}
	w := runtime.GOMAXPROCS(0)
	if w < 1 {
		return 1
	}
	return w
}

// RunWorldScreen executes the complete 113 x 3 x 64 = 21,696 condition offline
// factorial screen for one synthetic world without pruning outage-collapsed
// designs, returning deterministic sorted rows, Mobius decompositions, edge
// addition contrasts, and 4-control density contrasts.
func RunWorldScreen(w synth.GeneratedWorld, cfg Config) (WorldScreenReport, error) {
	cat, err := BuildCatalog()
	if err != nil {
		return WorldScreenReport{}, err
	}
	return runWorldScreenWithCatalog(cat, w, cfg)
}

func runWorldScreenWithCatalog(cat Catalog, w synth.GeneratedWorld, cfg Config) (WorldScreenReport, error) {
	start := time.Now()
	if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
		return WorldScreenReport{}, fmt.Errorf("invalid world %q: %w", w.Public.WorldID, err)
	}
	normCfg, budgets, budgetsDig, policyDig, err := resolveConfig(cfg)
	if err != nil {
		return WorldScreenReport{}, err
	}

	regimes := NoiseRegimes()
	outageSubsets := faults.AllOutageSubsets()
	type traceSpec struct {
		regime     spec.NoiseRegime
		outageMask uint8
	}
	traceSpecs := make([]traceSpec, 0, NumNoiseRegimes*NumOutageSubsets)
	for _, regime := range regimes {
		for outageMask := range uint8(NumOutageSubsets) {
			traceSpecs = append(traceSpecs, traceSpec{regime: regime, outageMask: outageMask})
		}
	}
	traces := make([]preparedTrace, len(traceSpecs))
	traceErrs := make([]error, len(traceSpecs))
	workers := effectiveWorkers(normCfg.Workers)
	runPool(len(traceSpecs), workers, func(i int) {
		ts := traceSpecs[i]
		traces[i], traceErrs[i] = buildPreparedTrace(w, ts.regime, ts.outageMask, outageSubsets[ts.outageMask], normCfg, budgets, budgetsDig, policyDig)
	})
	for _, traceErr := range traceErrs {
		if traceErr != nil {
			return WorldScreenReport{}, traceErr
		}
	}

	type scheduledJob struct {
		designIdx int
		traceIdx  int
		key       ReceiptKey
		keyDig    string
	}
	totalConds := len(cat.Graphs) * len(traces)
	if totalConds != ConditionsPerWorld {
		return WorldScreenReport{}, fmt.Errorf("%w: scheduled conditions %d != %d", ErrCatalogMismatch, totalConds, ConditionsPerWorld)
	}

	jobs := make([]scheduledJob, totalConds)
	rowToDistinct := make([]int, totalConds)
	rowShared := make([]bool, totalConds)

	var distinctTasks []receiptTaskSpec

	if normCfg.DirectExecution {
		distinctTasks = make([]receiptTaskSpec, totalConds)
		pos := 0
		for dIdx, g := range cat.Graphs {
			for tIdx, tr := range traces {
				key := computeReceiptKey(tr, g)
				keyDig := receiptKeyDigest(key)
				jobs[pos] = scheduledJob{designIdx: dIdx, traceIdx: tIdx, key: key, keyDig: keyDig}
				rowToDistinct[pos] = pos
				distinctTasks[pos] = receiptTaskSpec{designIdx: dIdx, traceIdx: tIdx, key: key, keyDig: keyDig}
				pos++
			}
		}
	} else {
		seenReceipts := make(map[ReceiptKey]int, totalConds)
		pos := 0
		for dIdx, g := range cat.Graphs {
			for tIdx, tr := range traces {
				key := computeReceiptKey(tr, g)
				keyDig := receiptKeyDigest(key)
				jobs[pos] = scheduledJob{designIdx: dIdx, traceIdx: tIdx, key: key, keyDig: keyDig}
				if idx, ok := seenReceipts[key]; ok {
					rowToDistinct[pos] = idx
					rowShared[pos] = true
				} else {
					idx = len(distinctTasks)
					seenReceipts[key] = idx
					distinctTasks = append(distinctTasks, receiptTaskSpec{designIdx: dIdx, traceIdx: tIdx, key: key, keyDig: keyDig})
					rowToDistinct[pos] = idx
				}
				pos++
			}
		}
	}

	var outcomes []ConditionOutcome
	var tStats turnReceiptStats
	var execErr error
	if normCfg.DirectExecution {
		outcomes, tStats, execErr = executeDirectTasks(cat, traces, distinctTasks, normCfg, workers)
	} else {
		outcomes, tStats, execErr = executeReceiptShared(cat, traces, distinctTasks, normCfg, len(jobs))
	}
	if execErr != nil {
		return WorldScreenReport{}, execErr
	}

	rows := make([]ConditionRow, totalConds)
	for pos, job := range jobs {
		g := cat.Graphs[job.designIdx]
		tr := traces[job.traceIdx]
		rows[pos] = ConditionRow{
			WorldID:       w.Public.WorldID,
			Split:         w.Public.Split,
			DesignIndex:   job.designIdx,
			DesignID:      g.DesignID,
			Mask:          g.Mask,
			MaskCode:      g.MaskCode,
			ActiveCount:   g.ActiveCount,
			EdgeCount:     g.EdgeCount,
			EdgeBitmask:   g.EdgeBitmask,
			ReviewMode:    g.ReviewMode,
			NoiseRegime:   tr.Regime,
			OutageMask:    tr.OutageMask,
			OutageSlots:   slices.Clone(tr.OutageSlots),
			SharedReceipt: rowShared[pos],
			Outcome:       outcomes[rowToDistinct[pos]],
		}
	}

	fullMob, aggs, err := buildPanelMobius("full_screen", cat, rows, true)
	if err != nil {
		return WorldScreenReport{}, err
	}
	cleanMob, _, err := buildPanelMobius("clean_healthy", cat, filterRows(rows, isCleanHealthy), false)
	if err != nil {
		return WorldScreenReport{}, err
	}
	dmg12Mob, _, err := buildPanelMobius("damaged_12_cell", cat, filterRows(rows, isDamaged12Cell), false)
	if err != nil {
		return WorldScreenReport{}, err
	}
	noiseOnlyMob, _, err := buildPanelMobius("noise_only", cat, filterRows(rows, isNoiseOnly), false)
	if err != nil {
		return WorldScreenReport{}, err
	}
	lossOnlyMob, _, err := buildPanelMobius("loss_only", cat, filterRows(rows, isLossOnly), false)
	if err != nil {
		return WorldScreenReport{}, err
	}

	edgeAdds, err := computeEdgeAdditions(cat, aggs)
	if err != nil {
		return WorldScreenReport{}, err
	}
	bestSparseIdx, _ := selectBestSparseCompetitor(cat, aggs)
	density, err := computeDensityComparison("world:"+w.Public.WorldID, cat, aggs, rows, bestSparseIdx, budgets)
	if err != nil {
		return WorldScreenReport{}, err
	}

	return WorldScreenReport{
		WorldID:              w.Public.WorldID,
		EpisodeID:            w.Public.EpisodeID,
		Split:                w.Public.Split,
		SceneFamily:          w.Truth.SceneFamily,
		ScheduledConditions:    len(rows),
		DistinctExecutions:     len(distinctTasks),
		SharedReceipts:         len(rows) - len(distinctTasks),
		DistinctTurnExecutions: tStats.DistinctTurnExecutions,
		SharedTurnReceipts:     tStats.SharedTurnReceipts,
		DirectExecution:        normCfg.DirectExecution,
		ElapsedDuration:      time.Since(start),
		Rows:                 rows,
		DesignAggregates:     aggs,
		FullScreenMobius:     fullMob,
		CleanHealthyMobius:   cleanMob,
		Damaged12CellMobius:  dmg12Mob,
		NoiseOnlyMobius:      noiseOnlyMob,
		LossOnlyMobius:       lossOnlyMob,
		DamageAdvantage12:    stats.CompareCleanAndDamaged(cleanMob.Routing, dmg12Mob.Routing),
		CatastrophicPAUseful: meanUsefulWhere(rows, func(r ConditionRow) bool { return (r.OutageMask & 0b000011) == 0b000011 }),
		CatastrophicAll6Safe: meanSafeAbstainWhere(rows, func(r ConditionRow) bool { return r.OutageMask == 63 }),
		EdgeAdditions:        edgeAdds,
		Density:              density,
	}, nil
}

// RunStudy executes the complete Pkg 05 selection -> confirmation screen:
//  1. Verifies strict split separation between SelectionWorlds (SplitSelection)
//     and ConfirmationWorlds (SplitConfirmation or SplitReplication).
//  2. Runs all 21,696 conditions per world on SelectionWorlds and selects the
//     best sparse 4-control competitor (1..5 edges) strictly on SplitSelection.
//  3. Runs all 21,696 conditions per world on fresh ConfirmationWorlds, computing
//     frozen Mobius decompositions, edge-addition contrasts by PriorEdgeCount,
//     density contrasts, paired cluster bootstrap intervals, and Pkg 08 manifest.
func RunStudy(inputs StudyInputs, cfg Config) (StudyReport, error) {
	if len(inputs.SelectionWorlds) == 0 {
		return StudyReport{}, fmt.Errorf("%w: at least 1 selection world required", ErrInvalidConfig)
	}
	if len(inputs.ConfirmationWorlds) == 0 {
		return StudyReport{}, fmt.Errorf("%w: at least 1 confirmation world required", ErrInvalidConfig)
	}

	normCfg, budgets, _, _, err := resolveConfig(cfg)
	if err != nil {
		return StudyReport{}, err
	}

	if err := validateStudySplits(inputs, normCfg.AllowMixedSplits); err != nil {
		return StudyReport{}, err
	}

	cat, err := BuildCatalog()
	if err != nil {
		return StudyReport{}, err
	}

	selReports := make([]WorldScreenReport, 0, len(inputs.SelectionWorlds))
	var allSelRows []ConditionRow
	selIDs := make([]string, 0, len(inputs.SelectionWorlds))
	for _, w := range inputs.SelectionWorlds {
		rep, err := runWorldScreenWithCatalog(cat, w, normCfg)
		if err != nil {
			return StudyReport{}, err
		}
		selReports = append(selReports, rep)
		allSelRows = append(allSelRows, rep.Rows...)
		selIDs = append(selIDs, w.Public.WorldID)
	}

	selAggs := aggregateDesigns(cat, allSelRows)
	bestSparseIdx, runnerUpIdx := selectBestSparseCompetitor(cat, selAggs)
	selDensity, err := computeDensityComparison("selection", cat, selAggs, allSelRows, bestSparseIdx, budgets)
	if err != nil {
		return StudyReport{}, err
	}
	bestGraph := cat.Graphs[bestSparseIdx]
	bestEdges := make([]string, len(bestGraph.UndirectedEdges))
	for i, e := range bestGraph.UndirectedEdges {
		bestEdges[i] = e.Code()
	}
	selMeta := SparseCompetitorSelection{
		SelectionWorldIDs:   selIDs,
		CandidateCount:      len(cat.Sparse4Indices),
		SelectedDesignID:    bestGraph.DesignID,
		SelectedDesignIndex: bestSparseIdx,
		SelectedEdgeCount:   bestGraph.EdgeCount,
		SelectedEdgeBitmask: bestGraph.EdgeBitmask,
		SelectedEdges:       bestEdges,
		SelectionUsefulRate: selAggs[bestSparseIdx].MeanUsefulRate,
		SelectionDensity:    selDensity,
	}
	if runnerUpIdx >= 0 {
		selMeta.RunnerUpDesignID = cat.Graphs[runnerUpIdx].DesignID
		selMeta.RunnerUpUsefulRate = selAggs[runnerUpIdx].MeanUsefulRate
	}

	confReports := make([]WorldScreenReport, 0, len(inputs.ConfirmationWorlds))
	var allConfRows []ConditionRow
	for _, w := range inputs.ConfirmationWorlds {
		rep, err := runWorldScreenWithCatalog(cat, w, normCfg)
		if err != nil {
			return StudyReport{}, err
		}
		confReports = append(confReports, rep)
		allConfRows = append(allConfRows, rep.Rows...)
	}

	confFullMob, confAggs, err := buildPanelMobius("confirmation_full_screen", cat, allConfRows, true)
	if err != nil {
		return StudyReport{}, err
	}
	confCleanMob, _, err := buildPanelMobius("confirmation_clean_healthy", cat, filterRows(allConfRows, isCleanHealthy), false)
	if err != nil {
		return StudyReport{}, err
	}
	confDmg12Mob, _, err := buildPanelMobius("confirmation_damaged_12_cell", cat, filterRows(allConfRows, isDamaged12Cell), false)
	if err != nil {
		return StudyReport{}, err
	}
	confDmgAdv := stats.CompareCleanAndDamaged(confCleanMob.Routing, confDmg12Mob.Routing)
	confEdgeAdds, err := computeEdgeAdditions(cat, confAggs)
	if err != nil {
		return StudyReport{}, err
	}
	confDensity, err := computeDensityComparison("confirmation", cat, confAggs, allConfRows, bestSparseIdx, budgets)
	if err != nil {
		return StudyReport{}, err
	}

	scalarClusters := make([]stats.ScalarCluster, 0, len(confReports))
	worldClusters := make([]stats.WorldCluster, 0, len(confReports))
	for _, wr := range confReports {
		wDensity, err := computeDensityComparison("world:"+wr.WorldID, cat, wr.DesignAggregates, wr.Rows, bestSparseIdx, budgets)
		if err != nil {
			return StudyReport{}, err
		}
		scalarClusters = append(scalarClusters, stats.ScalarCluster{
			FamilyID: wr.WorldID,
			Stratum:  string(wr.Split),
			Weight:   1.0,
			Metrics: map[string]float64{
				"complete_minus_private":       wDensity.CompleteMinusPrivate,
				"complete_minus_1edge_mean":    wDensity.CompleteMinusOneEdgeMean,
				"complete_minus_best_sparse":   wDensity.CompleteMinusBestSparse,
				"one_edge_mean_minus_private":  wDensity.OneEdgeMeanMinusPrivate,
				"best_sparse_minus_private":    wDensity.BestSparseMinusPrivate,
			},
		})
		worldClusters = append(worldClusters, stats.WorldCluster{
			FamilyID:       wr.WorldID,
			Stratum:        string(wr.Split),
			Weight:         1.0,
			HasClean:       true,
			CleanPrivate:   wr.CleanHealthyMobius.Private.Decomposition.Scores,
			CleanOverlap:   wr.CleanHealthyMobius.FullOverlap.Decomposition.Scores,
			DamagedPrivate: wr.Damaged12CellMobius.Private.Decomposition.Scores,
			DamagedOverlap: wr.Damaged12CellMobius.FullOverlap.Decomposition.Scores,
		})
	}

	bootCfg := stats.BootstrapConfig{
		Resamples: normCfg.BootstrapResamples,
		Seed:      normCfg.BootstrapSeed,
		Alpha:     stats.DefaultBootstrapAlpha,
	}
	scalarBoot, err := stats.BootstrapScalarContrasts(bootCfg, scalarClusters)
	if err != nil {
		return StudyReport{}, err
	}
	facBoot, err := stats.BootstrapFactorial(bootCfg, worldClusters)
	if err != nil {
		return StudyReport{}, err
	}

	nConf := len(confReports)
	probesPerWorld := synth.NumProbes
	manifest := ConfirmationManifestDraft{
		ContractVersion:              spec.ContractVersion,
		SelectedSparseDesignID:       bestGraph.DesignID,
		SelectedSparseEdges:          slices.Clone(bestEdges),
		ConfirmationWorldCount:       nConf,
		LogicalArmsPerTrace:          stats.LogicalConditionCount,
		DistinctArmsPerTrace:         stats.DistinctEndpointCount,
		TracesPerPairedWorld:         2,
		ProbesPerWorld:               probesPerWorld,
		ProposedMaxPaidCallsPerWorld: stats.DistinctEndpointCount * 2 * probesPerWorld,
		ProposedTotalPaidCallCeiling: stats.DistinctEndpointCount * 2 * probesPerWorld * nConf,
		FixedBudgets:                 budgets,
	}

	return StudyReport{
		Schema:                  StudySchema,
		ContractVersion:         spec.ContractVersion,
		CatalogCounts:           cat.CountsByOrder,
		TotalDesigns:            len(cat.Graphs),
		ConditionsPerWorld:      ConditionsPerWorld,
		SelectionWorlds:         selReports,
		ConfirmationWorlds:      confReports,
		SparseSelection:         selMeta,
		ConfirmationAggregates:  confAggs,
		ConfirmationMobius:      &confFullMob,
		ConfirmationCleanMobius: &confCleanMob,
		ConfirmationDmg12Mobius: &confDmg12Mob,
		ConfirmationDamageAdv:   &confDmgAdv,
		ConfirmationEdgeAdds:    &confEdgeAdds,
		ConfirmationDensity:     &confDensity,
		ConfirmationBootstrap:   scalarBoot,
		ConfirmationFactorial:   &facBoot,
		ManifestDraft:           manifest,
	}, nil
}

func validateStudySplits(inputs StudyInputs, allowMixed bool) error {
	selWorldIDs := make(map[string]struct{}, len(inputs.SelectionWorlds))
	allPublic := make([]synth.PublicWorld, 0, len(inputs.SelectionWorlds)+len(inputs.ConfirmationWorlds))

	for i, w := range inputs.SelectionWorlds {
		if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
			return fmt.Errorf("selection world[%d]: %w", i, err)
		}
		if !allowMixed && w.Public.Split != spec.SplitSelection {
			return fmt.Errorf("%w: selection world %q has split %q, want %q",
				ErrSplitLeakage, w.Public.WorldID, w.Public.Split, spec.SplitSelection)
		}
		if _, dup := selWorldIDs[w.Public.WorldID]; dup {
			return fmt.Errorf("%w: duplicate selection world %q", ErrSplitLeakage, w.Public.WorldID)
		}
		selWorldIDs[w.Public.WorldID] = struct{}{}
		allPublic = append(allPublic, w.Public)
	}

	confWorldIDs := make(map[string]struct{}, len(inputs.ConfirmationWorlds))
	for i, w := range inputs.ConfirmationWorlds {
		if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
			return fmt.Errorf("confirmation world[%d]: %w", i, err)
		}
		if !allowMixed && w.Public.Split != spec.SplitConfirmation && w.Public.Split != spec.SplitReplication {
			return fmt.Errorf("%w: confirmation world %q has split %q, want confirmation or replication",
				ErrSplitLeakage, w.Public.WorldID, w.Public.Split)
		}
		if _, leak := selWorldIDs[w.Public.WorldID]; leak {
			return fmt.Errorf("%w: world %q appears in both selection and confirmation", ErrSplitLeakage, w.Public.WorldID)
		}
		if _, dup := confWorldIDs[w.Public.WorldID]; dup {
			return fmt.Errorf("%w: duplicate confirmation world %q", ErrSplitLeakage, w.Public.WorldID)
		}
		confWorldIDs[w.Public.WorldID] = struct{}{}
		allPublic = append(allPublic, w.Public)
	}

	if !allowMixed {
		if err := synth.CheckSplitDisjointness(allPublic...); err != nil {
			return fmt.Errorf("%w: %v", ErrSplitLeakage, err)
		}
	}
	return nil
}

// VerifyParity executes the specified slice of (designIdx x regime x outageMask)
// conditions both directly (unshared) and with canonical receipt sharing, verifying
// bit-for-bit parity across every ConditionOutcome field, Answers slice, and
// ProbeGrades slice. Passing nil slices checks all 21,696 conditions.
func VerifyParity(w synth.GeneratedWorld, cfg Config, designIndices []int, outageMasks []uint8) (ParityReport, error) {
	if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
		return ParityReport{}, err
	}
	cat, err := BuildCatalog()
	if err != nil {
		return ParityReport{}, err
	}
	normCfg, budgets, budgetsDig, policyDig, err := resolveConfig(cfg)
	if err != nil {
		return ParityReport{}, err
	}

	if len(designIndices) == 0 {
		designIndices = make([]int, len(cat.Graphs))
		for i := range cat.Graphs {
			designIndices[i] = i
		}
	}
	if len(outageMasks) == 0 {
		outageMasks = make([]uint8, NumOutageSubsets)
		for m := range uint8(NumOutageSubsets) {
			outageMasks[m] = m
		}
	}

	regimes := NoiseRegimes()
	outageSubsets := faults.AllOutageSubsets()

	var traces []preparedTrace
	for _, regime := range regimes {
		for _, mask := range outageMasks {
			if int(mask) >= len(outageSubsets) {
				return ParityReport{}, fmt.Errorf("%w: outage mask %d outside [0..63]", ErrInvalidConfig, mask)
			}
			tr, err := buildPreparedTrace(w, regime, mask, outageSubsets[mask], normCfg, budgets, budgetsDig, policyDig)
			if err != nil {
				return ParityReport{}, err
			}
			traces = append(traces, tr)
		}
	}

	var jobs []receiptTaskSpec
	seen := make(map[ReceiptKey]int)
	var sharedTasks []receiptTaskSpec
	jobToShared := make([]int, 0, len(designIndices)*len(traces))

	for _, dIdx := range designIndices {
		if dIdx < 0 || dIdx >= len(cat.Graphs) {
			return ParityReport{}, fmt.Errorf("%w: design index %d outside [0..%d)", ErrInvalidConfig, dIdx, len(cat.Graphs))
		}
		g := cat.Graphs[dIdx]
		for tIdx, tr := range traces {
			key := computeReceiptKey(tr, g)
			keyDig := receiptKeyDigest(key)
			j := receiptTaskSpec{designIdx: dIdx, traceIdx: tIdx, key: key, keyDig: keyDig}
			jobs = append(jobs, j)
			if sIdx, ok := seen[key]; ok {
				jobToShared = append(jobToShared, sIdx)
			} else {
				seen[key] = len(sharedTasks)
				jobToShared = append(jobToShared, len(sharedTasks))
				sharedTasks = append(sharedTasks, j)
			}
		}
	}

	// 1. Execute shared cache tasks concurrently (turn-level + episode-level canonical receipt sharing).
	sharedCfg := normCfg
	sharedCfg.DirectExecution = false
	sharedOut, _, err := executeReceiptShared(cat, traces, sharedTasks, sharedCfg, len(jobs))
	if err != nil {
		return ParityReport{}, fmt.Errorf("shared execution: %w", err)
	}

	// 2. Execute direct unshared tasks concurrently.
	directCfg := normCfg
	directCfg.DirectExecution = true
	directOut, _, err := executeDirectTasks(cat, traces, jobs, directCfg, effectiveWorkers(normCfg.Workers))
	if err != nil {
		return ParityReport{}, fmt.Errorf("direct execution: %w", err)
	}

	rep := ParityReport{
		CheckedConditions: len(jobs),
		DirectExecutions:  len(jobs),
		SharedExecutions:  len(sharedTasks),
		ReceiptCacheHits:  len(jobs) - len(sharedTasks),
	}
	for i, job := range jobs {
		d := directOut[i]
		s := sharedOut[jobToShared[i]]
		if reason := compareOutcomesBitExact(d, s); reason != "" {
			g := cat.Graphs[job.designIdx]
			tr := traces[job.traceIdx]
			rep.Mismatches = append(rep.Mismatches, fmt.Sprintf("(%s,%s,m%02d): %s", g.DesignID, tr.Regime, tr.OutageMask, reason))
		} else {
			rep.BitExactMatches++
		}
	}
	if len(rep.Mismatches) > 0 {
		return rep, fmt.Errorf("%w: %s", ErrParityMismatch, strings.Join(rep.Mismatches[:min(3, len(rep.Mismatches))], "; "))
	}
	return rep, nil
}

func runPool(count, workers int, fn func(int)) {
	if count == 0 {
		return
	}
	w := min(max(workers, 1), count)
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(w)
	for range w {
		go func() {
			defer wg.Done()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= count {
					return
				}
				fn(idx)
			}
		}()
	}
	wg.Wait()
}

func compareOutcomesBitExact(a, b ConditionOutcome) string {
	if !reflect.DeepEqual(a, b) {
		if a.BlindedExecutionDigest != b.BlindedExecutionDigest {
			return fmt.Sprintf("BlindedExecutionDigest %s != %s", a.BlindedExecutionDigest, b.BlindedExecutionDigest)
		}
		if a.AnswersDigest != b.AnswersDigest {
			return fmt.Sprintf("AnswersDigest %s != %s", a.AnswersDigest, b.AnswersDigest)
		}
		if a.UsefulCount != b.UsefulCount {
			return fmt.Sprintf("UsefulCount %d != %d", a.UsefulCount, b.UsefulCount)
		}
		return "ConditionOutcome DeepEqual mismatch"
	}
	return ""
}

type receiptTaskSpec struct {
	designIdx int
	traceIdx  int
	key       ReceiptKey
	keyDig    string
}

type turnReceiptStats struct {
	TotalConditionTurns    int
	DistinctTurnExecutions int
	SharedTurnReceipts     int
}

func executeDirectTasks(
	cat Catalog,
	traces []preparedTrace,
	tasks []receiptTaskSpec,
	cfg Config,
	workers int,
) ([]ConditionOutcome, turnReceiptStats, error) {
	outcomes := make([]ConditionOutcome, len(tasks))
	errs := make([]error, len(tasks))
	runPool(len(tasks), workers, func(idx int) {
		task := tasks[idx]
		outcomes[idx], errs[idx] = executeCondition(traces[task.traceIdx], cat.Graphs[task.designIdx], cfg, task.keyDig)
	})
	for idx, execErr := range errs {
		if execErr != nil {
			return nil, turnReceiptStats{}, fmt.Errorf("execute direct task %d: %w", idx, execErr)
		}
	}
	var tStats turnReceiptStats
	for _, task := range tasks {
		tStats.TotalConditionTurns += traces[task.traceIdx].MaxTurns
	}
	tStats.DistinctTurnExecutions = tStats.TotalConditionTurns
	tStats.SharedTurnReceipts = 0
	return outcomes, tStats, nil
}

func executeReceiptShared(
	cat Catalog,
	traces []preparedTrace,
	tasks []receiptTaskSpec,
	cfg Config,
	scheduledConditions int,
) ([]ConditionOutcome, turnReceiptStats, error) {
	type turnTask struct {
		designIdx int
		traceIdx  int
		turn      int
	}

	var turnTasks []turnTask
	seenTurns := make(map[turnReceiptKey]int, len(tasks))
	taskTurnIdx := make([][]int, len(tasks))
	directIndices := make([]int, 0)
	var directTurnsCount int

	for i, task := range tasks {
		tr := traces[task.traceIdx]
		if tr.HasControlObsSlot || tr.MaxTurns == 0 || tr.MaxTurns > len(tr.Turns) || tr.MaxTurns > len(task.key.EffectiveMasks) {
			directIndices = append(directIndices, i)
			directTurnsCount += tr.MaxTurns
			continue
		}
		indices := make([]int, tr.MaxTurns)
		for turnIdx := range tr.MaxTurns {
			tKey := turnReceiptKey{
				TraceTurnDigest:  tr.Turns[turnIdx].TurnBlindedDigest,
				EffectiveMaskIdx: task.key.EffectiveMasks[turnIdx],
				EffectiveEdges:   task.key.EffectiveEdges[turnIdx],
			}
			if idx, ok := seenTurns[tKey]; ok {
				indices[turnIdx] = idx
			} else {
				idx = len(turnTasks)
				seenTurns[tKey] = idx
				turnTasks = append(turnTasks, turnTask{
					designIdx: task.designIdx,
					traceIdx:  task.traceIdx,
					turn:      turnIdx + 1,
				})
				indices[turnIdx] = idx
			}
		}
		taskTurnIdx[i] = indices
	}

	workers := effectiveWorkers(cfg.Workers)
	turnResults := make([]router.TurnResult, len(turnTasks))
	turnErrs := make([]error, len(turnTasks))
	runPool(len(turnTasks), workers, func(i int) {
		tt := turnTasks[i]
		turnResults[i], turnErrs[i] = executeTurnCondition(traces[tt.traceIdx], cat.Graphs[tt.designIdx], tt.turn, cfg)
	})
	for i, err := range turnErrs {
		if err != nil {
			return nil, turnReceiptStats{}, fmt.Errorf("execute turn task %d: %w", i, err)
		}
	}

	outcomes := make([]ConditionOutcome, len(tasks))
	epErrs := make([]error, len(tasks))

	if len(directIndices) > 0 {
		runPool(len(directIndices), workers, func(j int) {
			i := directIndices[j]
			task := tasks[i]
			outcomes[i], epErrs[i] = executeCondition(traces[task.traceIdx], cat.Graphs[task.designIdx], cfg, task.keyDig)
		})
	}

	turnShareIndices := make([]int, 0, len(tasks)-len(directIndices))
	for i := range tasks {
		if len(taskTurnIdx[i]) > 0 {
			turnShareIndices = append(turnShareIndices, i)
		}
	}
	runPool(len(turnShareIndices), workers, func(j int) {
		i := turnShareIndices[j]
		task := tasks[i]
		tr := traces[task.traceIdx]
		g := cat.Graphs[task.designIdx]
		indices := taskTurnIdx[i]
		turns := make([]router.TurnResult, len(indices))
		for tPos, resIdx := range indices {
			turns[tPos] = turnResults[resIdx]
		}
		outcomes[i], epErrs[i] = finalizeEpisodeFromTurns(tr, g, turns, task.keyDig)
	})

	for i, err := range epErrs {
		if err != nil {
			return nil, turnReceiptStats{}, fmt.Errorf("finalize episode task %d: %w", i, err)
		}
	}

	maxTurnsPerTrace := 0
	if len(traces) > 0 {
		maxTurnsPerTrace = traces[0].MaxTurns
	}
	totalScheduledTurns := scheduledConditions * maxTurnsPerTrace
	distinctTurns := len(turnTasks) + directTurnsCount
	sharedTurns := max(0, totalScheduledTurns-distinctTurns)
	return outcomes, turnReceiptStats{
		TotalConditionTurns:    totalScheduledTurns,
		DistinctTurnExecutions: distinctTurns,
		SharedTurnReceipts:     sharedTurns,
	}, nil
}
