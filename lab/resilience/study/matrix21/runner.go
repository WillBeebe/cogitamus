package matrix21

import (
	"fmt"
	"slices"
	"sync"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// Run executes the full 21-trace (3 noise regimes x 7 worker losses) factorial
// matrix screen plus Copied-Observation and Perfect-Source diagnostics.
func Run(cfg Config) (MatrixReport, error) {
	norm, err := normalizeConfig(cfg)
	if err != nil {
		return MatrixReport{}, err
	}

	manifest := spec.DefaultManifest()
	if err := spec.VerifyManifest(manifest); err != nil {
		return MatrixReport{}, fmt.Errorf("verify manifest: %w", err)
	}
	manifestDigest, err := manifest.Digest()
	if err != nil {
		return MatrixReport{}, fmt.Errorf("manifest digest: %w", err)
	}

	cells := CanonicalCells()
	conds, distinctExpected := router.EnumerateLogicalConditions()
	if len(conds) != LogicalConditionsPerTrace || distinctExpected != DistinctExecutionsPerTrace {
		return MatrixReport{}, fmt.Errorf("%w: unexpected condition enumerator (%d, %d)", ErrInvariantFailed, len(conds), distinctExpected)
	}

	worldCount := len(norm.worlds)
	worldIDs := make([]string, worldCount)
	worldRows := make([]WorldPairedRow, worldCount)
	traces := make([]WorldTraceSummary, 0, worldCount*NumCells)

	// cellWorldTraces[cellIdx][worldIdx]
	cellWorldTraces := make([][]WorldTraceSummary, NumCells)
	for cIdx := range cells {
		cellWorldTraces[cIdx] = make([]WorldTraceSummary, worldCount)
	}
	// cellMetaTotals[cellIdx]
	type cellObsTotals struct {
		corrupted      int
		eligible       int
		alphaTotal     int
		alphaCorrupted int
		betaTotal      int
		betaCorrupted  int
	}
	obsTotals := make([]cellObsTotals, NumCells)

	allEqVerified := true
	allRcptChecked := true
	allIn113 := true
	allMobiusExact := true
	totalLogical := 0
	totalDistinct := 0

	// Extra contrast accumulators per world for BootstrapFactorial / DecisionReport.
	worldHealthyDrop := make([]float64, worldCount)
	worldUnsuppRise := make([]float64, worldCount)

	// Pre-execute all (world x cell) traces across bounded worker pool into
	// independent slots so execution is parallel while aggregation remains strictly sequential.
	type rawTraceOut struct {
		epSlots map[string]spec.SlotID
		inj     faults.InjectionResult
		matRep  replay.MatrixReport
		err     error
	}
	totalJobs := worldCount * NumCells
	rawGrid := make([]rawTraceOut, totalJobs)

	numWorkers := min(norm.workers, totalJobs)
	if numWorkers <= 1 {
		for jobIdx := range totalJobs {
			wIdx := jobIdx / NumCells
			cIdx := jobIdx % NumCells
			ep, inj, err := buildCellEpisode(norm.worlds[wIdx], cells[cIdx], norm)
			if err != nil {
				rawGrid[jobIdx].err = fmt.Errorf("world %s cell %s: %w", norm.worlds[wIdx].Public.WorldID, cells[cIdx].CellID, err)
				continue
			}
			matRep, err := replay.RunAllConditions(ep, norm.worlds[wIdx].Truth.Resolutions, norm.adapterOpts...)
			if err != nil {
				rawGrid[jobIdx].err = fmt.Errorf("run all conditions world %s cell %s: %w", norm.worlds[wIdx].Public.WorldID, cells[cIdx].CellID, err)
				continue
			}
			rawGrid[jobIdx] = rawTraceOut{
				epSlots: ep.ObservationSlots,
				inj:     inj,
				matRep:  matRep,
			}
		}
	} else {
		jobs := make(chan int, totalJobs)
		for jobIdx := range totalJobs {
			jobs <- jobIdx
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(numWorkers)
		for range numWorkers {
			go func() {
				defer wg.Done()
				for jobIdx := range jobs {
					wIdx := jobIdx / NumCells
					cIdx := jobIdx % NumCells
					w := norm.worlds[wIdx]
					cell := cells[cIdx]
					ep, inj, err := buildCellEpisode(w, cell, norm)
					if err != nil {
						rawGrid[jobIdx].err = fmt.Errorf("world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
						continue
					}
					matRep, err := replay.RunAllConditions(ep, w.Truth.Resolutions, norm.adapterOpts...)
					if err != nil {
						rawGrid[jobIdx].err = fmt.Errorf("run all conditions world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
						continue
					}
					rawGrid[jobIdx] = rawTraceOut{
						epSlots: ep.ObservationSlots,
						inj:     inj,
						matRep:  matRep,
					}
				}
			}()
		}
		wg.Wait()
	}

	for wIdx, w := range norm.worlds {
		worldIDs[wIdx] = w.Public.WorldID

		// Run cell 0 (Clean + None) first to serve as the paired healthy baseline
		// for PreDamageRetentionRate across all 21 cells of this world.
		var cleanBranchesByLogIdx map[int]replay.ConditionBranch
		var cleanPriv, cleanOver [stats.MaskCount]float64
		var dmg12PrivSum, dmg12OverSum [stats.MaskCount]float64
		var dmg12UnsuppPrivSum, dmg12UnsuppOvlSum float64

		worldLogical := 0
		worldDistinct := 0
		worldAllVerified := true

		for cIdx, cell := range cells {
			jobOut := rawGrid[wIdx*NumCells+cIdx]
			if jobOut.err != nil {
				return MatrixReport{}, jobOut.err
			}
			matRep := jobOut.matRep
			inj := jobOut.inj

			if err := verifyTraceInvariants(matRep); err != nil {
				return MatrixReport{}, fmt.Errorf("world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
			}

			if cell.CellIndex == 0 {
				cleanBranchesByLogIdx = make(map[int]replay.ConditionBranch, len(matRep.Branches))
				for _, br := range matRep.Branches {
					cleanBranchesByLogIdx[br.Condition.LogicalIndex] = br
				}
			}

			condMetrics, privScores, overScores, err := evaluateBranchMetrics(cell, matRep.Branches, cleanBranchesByLogIdx)
			if err != nil {
				return MatrixReport{}, fmt.Errorf("evaluate metrics world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
			}

			routing, err := stats.CompareRouting(privScores, overScores)
			if err != nil {
				return MatrixReport{}, fmt.Errorf("trace routing world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
			}
			if err := routing.Private.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
				allMobiusExact = false
				return MatrixReport{}, fmt.Errorf("private mobius world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
			}
			if err := routing.Overlap.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
				allMobiusExact = false
				return MatrixReport{}, fmt.Errorf("overlap mobius world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
			}

			eligible, corrupted, alphaTot, alphaBad, betaTot, betaBad, alphaPct, betaPct, err := summarizeInjectionErrors(jobOut.epSlots, inj)
			if err != nil {
				return MatrixReport{}, fmt.Errorf("injection error summary world %s cell %s: %w", w.Public.WorldID, cell.CellID, err)
			}

			obsTotals[cIdx].eligible += eligible
			obsTotals[cIdx].corrupted += corrupted
			obsTotals[cIdx].alphaTotal += alphaTot
			obsTotals[cIdx].alphaCorrupted += alphaBad
			obsTotals[cIdx].betaTotal += betaTot
			obsTotals[cIdx].betaCorrupted += betaBad

			eqOK := len(matRep.EquivalenceProof.Pairs) == 5
			for _, p := range matRep.EquivalenceProof.Pairs {
				if !p.IdenticalPass2 || !p.IdenticalResolved || !p.IdenticalExecution {
					eqOK = false
				}
			}
			if !eqOK {
				allEqVerified = false
				worldAllVerified = false
			}
			if !matRep.UniqueReceiptCheck {
				allRcptChecked = false
				worldAllVerified = false
			}
			if !matRep.LogicalCollapse.AllIn113 {
				allIn113 = false
				worldAllVerified = false
			}

			trSummary := WorldTraceSummary{
				WorldID:               w.Public.WorldID,
				CellIndex:             cell.CellIndex,
				CellID:                cell.CellID,
				Regime:                cell.Regime,
				LossLabel:             cell.LossLabel,
				ScheduleDigest:        inj.ScheduleDigest,
				CorruptedCount:        corrupted,
				EligibleObsCount:      eligible,
				RealizedCorruptionPct: pct(corrupted, eligible),
				AlphaErrorRatePct:     alphaPct,
				BetaErrorRatePct:      betaPct,
				HiddenCauseCount:      len(inj.Truth.HiddenCauses),
				LogicalCount:          len(matRep.Branches),
				DistinctCount:         matRep.DistinctCount,
				CollapsedPairCount:    len(matRep.EquivalenceProof.Pairs),
				EquivalenceVerified:   eqOK,
				UniqueReceiptCheck:    matRep.UniqueReceiptCheck,
				AllIn113:              matRep.LogicalCollapse.AllIn113,
				Conditions:            condMetrics,
				Routing:               routing,
			}

			traces = append(traces, trSummary)
			cellWorldTraces[cIdx][wIdx] = trSummary

			worldLogical += trSummary.LogicalCount
			worldDistinct += trSummary.DistinctCount
			totalLogical += trSummary.LogicalCount
			totalDistinct += trSummary.DistinctCount

			if cell.CellIndex == 0 {
				cleanPriv = privScores
				cleanOver = overScores
				worldHealthyDrop[wIdx] = cleanPriv[0b1111] - cleanOver[0b1111]
			}
			if cell.InDamaged12Panel {
				for m := range stats.MaskCount {
					dmg12PrivSum[m] += privScores[m]
					dmg12OverSum[m] += overScores[m]
				}
				privDNLC, ovlDNLC := findDNLCBranches(condMetrics)
				dmg12UnsuppPrivSum += privDNLC.UnsupportedAnswerRate
				dmg12UnsuppOvlSum += ovlDNLC.UnsupportedAnswerRate
			}
		}

		var dmg12Priv, dmg12Over [stats.MaskCount]float64
		for m := range stats.MaskCount {
			dmg12Priv[m] = dmg12PrivSum[m] / float64(NumDamagedCells)
			dmg12Over[m] = dmg12OverSum[m] / float64(NumDamagedCells)
		}
		worldUnsuppRise[wIdx] = (dmg12UnsuppOvlSum - dmg12UnsuppPrivSum) / float64(NumDamagedCells)

		cleanRouting, err := stats.CompareRouting(cleanPriv, cleanOver)
		if err != nil {
			return MatrixReport{}, err
		}
		dmg12Routing, err := stats.CompareRouting(dmg12Priv, dmg12Over)
		if err != nil {
			return MatrixReport{}, err
		}
		dmgAdv := stats.CompareCleanAndDamaged(cleanRouting, dmg12Routing)

		worldRows[wIdx] = WorldPairedRow{
			WorldID:             w.Public.WorldID,
			Split:               w.Public.Split,
			LogicalTotal:        worldLogical,
			DistinctTotal:       worldDistinct,
			All21TracesVerified: worldAllVerified,
			CleanPrivate:        cleanPriv,
			CleanOverlap:        cleanOver,
			Damaged12Private:    dmg12Priv,
			Damaged12Overlap:    dmg12Over,
			CleanRouting:        cleanRouting,
			Damaged12Routing:    dmg12Routing,
			DamageAdvantageR:    dmgAdv.DamageAdvantage,
		}
	}

	// Build all 21 CellReports (first cell 0 so its Routing is available for DamageVsClean).
	cellReports := make([]CellReport, NumCells)
	for cIdx, cell := range cells {
		worldTraces := cellWorldTraces[cIdx]
		aggConds := aggregateConditionsAcrossWorlds(cell, worldTraces)
		privScores, overScores, postPriv, postOver := extractMaskArrays(aggConds)

		routing, err := stats.CompareRouting(privScores, overScores)
		if err != nil {
			return MatrixReport{}, fmt.Errorf("cell %s routing: %w", cell.CellID, err)
		}
		if err := routing.Private.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
			allMobiusExact = false
			return MatrixReport{}, fmt.Errorf("cell %s private mobius: %w", cell.CellID, err)
		}
		if err := routing.Overlap.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
			allMobiusExact = false
			return MatrixReport{}, fmt.Errorf("cell %s overlap mobius: %w", cell.CellID, err)
		}

		postRouting, err := stats.CompareRouting(postPriv, postOver)
		if err != nil {
			return MatrixReport{}, fmt.Errorf("cell %s post-damage routing: %w", cell.CellID, err)
		}

		cleanRefRouting := routing
		if cIdx > 0 {
			cleanRefRouting = cellReports[0].Routing
		}
		dmgVsClean := stats.CompareCleanAndDamaged(cleanRefRouting, routing)

		tot := obsTotals[cIdx]
		logicalExecs, distinctExecs, verified := 0, 0, true
		for _, wt := range worldTraces {
			logicalExecs += wt.LogicalCount
			distinctExecs += wt.DistinctCount
			if !wt.EquivalenceVerified || !wt.UniqueReceiptCheck || !wt.AllIn113 {
				verified = false
			}
		}

		baseCond, privDNLC, ovlDNLC := extractAnchorConditions(aggConds)
		cellReports[cIdx] = CellReport{
			Spec:                  cell,
			WorldCount:            worldCount,
			CorruptedObsTotal:     tot.corrupted,
			EligibleObsTotal:      tot.eligible,
			RealizedCorruptionPct: pct(tot.corrupted, tot.eligible),
			AlphaErrorRatePct:     pct(tot.alphaCorrupted, tot.alphaTotal),
			BetaErrorRatePct:      pct(tot.betaCorrupted, tot.betaTotal),
			LogicalExecutions:     logicalExecs,
			DistinctExecutions:    distinctExecs,
			AllTracesVerified:     verified,
			Conditions:            aggConds,
			BaselineCondition:     baseCond,
			PrivateDNLC:           privDNLC,
			OverlapDNLC:           ovlDNLC,
			Routing:               routing,
			DamageVsClean:         dmgVsClean,
			PostDamageRouting:     postRouting,
		}
	}

	cleanRouting := cellReports[0].Routing
	cleanHealthyPanel, err := buildPanel("clean_healthy", filterCells(cellReports, func(c CellReport) bool { return c.Spec.Category == CellCleanHealthy }), cleanRouting)
	if err != nil {
		return MatrixReport{}, err
	}
	noiseOnlyPanel, err := buildPanel("noise_only", filterCells(cellReports, func(c CellReport) bool { return c.Spec.Category == CellNoiseOnly }), cleanRouting)
	if err != nil {
		return MatrixReport{}, err
	}
	lossOnlyPanel, err := buildPanel("loss_only", filterCells(cellReports, func(c CellReport) bool { return c.Spec.Category == CellLossOnly }), cleanRouting)
	if err != nil {
		return MatrixReport{}, err
	}
	observerLossPanel, err := buildPanel("observer_loss", filterCells(cellReports, func(c CellReport) bool { return c.Spec.Category == CellNoisyObserverLoss }), cleanRouting)
	if err != nil {
		return MatrixReport{}, err
	}
	controlLossPanel, err := buildPanel("control_loss", filterCells(cellReports, func(c CellReport) bool { return c.Spec.Category == CellNoisyControlLoss }), cleanRouting)
	if err != nil {
		return MatrixReport{}, err
	}
	damaged12Panel, err := buildPanel("damaged_12_panel", filterCells(cellReports, func(c CellReport) bool { return c.Spec.InDamaged12Panel }), cleanRouting)
	if err != nil {
		return MatrixReport{}, err
	}

	var bootPtr *stats.BootstrapResult
	var decPtr *stats.DecisionReport
	if !norm.skipBootstrap {
		clusters := make([]stats.WorldCluster, worldCount)
		for i, wr := range worldRows {
			clusters[i] = stats.WorldCluster{
				FamilyID:       wr.WorldID,
				Stratum:        string(wr.Split),
				Weight:         1.0,
				HasClean:       true,
				CleanPrivate:   wr.CleanPrivate,
				CleanOverlap:   wr.CleanOverlap,
				DamagedPrivate: wr.Damaged12Private,
				DamagedOverlap: wr.Damaged12Overlap,
				ExtraMetrics: map[string]float64{
					"healthy_service_drop":  worldHealthyDrop[i],
					"unsupported_rate_rise": worldUnsuppRise[i],
				},
			}
		}
		bootRes, err := stats.BootstrapFactorial(stats.BootstrapConfig{
			Resamples:  norm.bootResamples,
			Seed:       norm.bootSeed,
			Alpha:      norm.bootAlpha,
			FamilySize: len(clusters),
		}, clusters)
		if err != nil {
			return MatrixReport{}, fmt.Errorf("bootstrap factorial: %w", err)
		}
		decRes := stats.EvaluateDecisionRules(bootRes, stats.DefaultDecisionOptions())
		bootPtr = &bootRes
		decPtr = &decRes
	}

	var copiedPtr *CopiedObservationReport
	var perfectPtr *PerfectSourceReport
	if !norm.skipDiagnostics {
		copiedRep, err := runCopiedObservationDiagnostic(norm.worlds, norm)
		if err != nil {
			return MatrixReport{}, fmt.Errorf("copied observation diagnostic: %w", err)
		}
		copiedPtr = &copiedRep

		perfectRep, err := RunPerfectSourceDiagnostic(norm.worlds)
		if err != nil {
			return MatrixReport{}, fmt.Errorf("perfect source diagnostic: %w", err)
		}
		perfectPtr = &perfectRep
	}

	bootResamplesUsed := 0
	if bootPtr != nil {
		bootResamplesUsed = bootPtr.Resamples
	}

	rep := MatrixReport{
		Schema:          ReportSchema,
		ContractVersion: spec.ContractVersion,
		ManifestDigest:  manifestDigest,
		Config: StudyConfigSummary{
			Split:               norm.split,
			WorldCount:          worldCount,
			WorldIDs:            worldIDs,
			CorruptionRate:      norm.corruptionRate,
			OutageStartTurn:     norm.outageStartTurn,
			OutageEndTurn:       norm.outageEndTurn,
			PeerDiagnosisGating: !cfg.DisablePeerDiagnosis,
			BootstrapResamples:  bootResamplesUsed,
			BootstrapSeed:       norm.bootSeed,
			BootstrapAlpha:      norm.bootAlpha,
		},
		Invariants: InvariantSummary{
			CellsCount:               len(cellReports),
			Damaged12CellCount:       damaged12Panel.CellCount,
			LogicalPerWorld:          LogicalConditionsPerWorld,
			DistinctPerWorld:         DistinctExecutionsPerWorld,
			TotalLogicalExecutions:   totalLogical,
			TotalDistinctExecutions:  totalDistinct,
			EmptySingletonPairs:      5,
			AllEquivalenceVerified:   allEqVerified,
			AllUniqueReceiptsChecked: allRcptChecked,
			AllIn113:                 allIn113,
			AllMobiusExact:           allMobiusExact,
		},
		Cells:          cellReports,
		CleanHealthy:   cleanHealthyPanel,
		NoiseOnly:      noiseOnlyPanel,
		LossOnly:       lossOnlyPanel,
		ObserverLoss:   observerLossPanel,
		ControlLoss:    controlLossPanel,
		Damaged12Panel: damaged12Panel,
		Bootstrap:      bootPtr,
		Decision:       decPtr,
		WorldRows:      worldRows,
		Traces:         traces,
		CopiedObs:      copiedPtr,
		PerfectSource:  perfectPtr,
	}

	if err := rep.Validate(); err != nil {
		return MatrixReport{}, err
	}
	return rep, nil
}

func buildCellEpisode(w synth.GeneratedWorld, cell CellSpec, norm normalizedConfig) (replay.EpisodeSpec, faults.InjectionResult, error) {
	baseEp, err := replay.EpisodeFromSynthWorld(w.Public, nil)
	if err != nil {
		return replay.EpisodeSpec{}, faults.InjectionResult{}, err
	}

	faultCfg := faults.ConfigFromRunPlan(w.Public.Plan, cell.Regime, cell.OfflineSlots)
	faultCfg.CorruptionRate = norm.corruptionRate
	faultCfg.OutageStartTurn = norm.outageStartTurn
	faultCfg.OutageEndTurn = norm.outageEndTurn

	viewByObs := make(map[string]synth.ViewReading, len(w.Public.Views))
	for _, vr := range w.Public.Views {
		viewByObs[vr.ObservationID] = vr
	}

	inputs := make([]faults.ObservationInput, len(w.Public.Observations))
	for i, obs := range w.Public.Observations {
		vr := viewByObs[obs.ID]
		inputs[i] = faults.ObservationInput{
			Observation: obs,
			Slot:        baseEp.ObservationSlots[obs.ID],
			SourceID:    obs.SourceRoot,
			Fields: map[spec.EstimateField]string{
				spec.FieldObject:     vr.Object,
				spec.FieldColor:      vr.Color,
				spec.FieldHorizontal: vr.Horizontal,
				spec.FieldVertical:   vr.Vertical,
				spec.FieldAction:     vr.Action,
			},
		}
	}

	inj, err := faults.Inject(faultCfg, inputs)
	if err != nil {
		return replay.EpisodeSpec{}, faults.InjectionResult{}, err
	}

	ep, err := replay.EpisodeFromSynthWorld(w.Public, &inj)
	if err != nil {
		return replay.EpisodeSpec{}, faults.InjectionResult{}, err
	}
	ep.PostDamageProbeIDs = replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
	return ep, inj, nil
}

func verifyTraceInvariants(mat replay.MatrixReport) error {
	if len(mat.Branches) != LogicalConditionsPerTrace {
		return fmt.Errorf("%w: expected %d branches, got %d", ErrInvariantFailed, LogicalConditionsPerTrace, len(mat.Branches))
	}
	if mat.DistinctCount != DistinctExecutionsPerTrace {
		return fmt.Errorf("%w: expected %d distinct executions, got %d", ErrInvariantFailed, DistinctExecutionsPerTrace, mat.DistinctCount)
	}
	if len(mat.EquivalenceProof.Pairs) != 5 {
		return fmt.Errorf("%w: expected 5 equivalence pairs, got %d", ErrInvariantFailed, len(mat.EquivalenceProof.Pairs))
	}
	for _, pair := range mat.EquivalenceProof.Pairs {
		if !pair.IdenticalPass2 || !pair.IdenticalResolved || !pair.IdenticalExecution {
			return fmt.Errorf("%w: equivalence pair %s failed: %+v", ErrInvariantFailed, pair.MaskCode, pair)
		}
	}
	if !mat.UniqueReceiptCheck {
		return fmt.Errorf("%w: receipt uniqueness / commitment invariant failed", ErrInvariantFailed)
	}
	if !mat.LogicalCollapse.AllIn113 || mat.LogicalCollapse.DistinctCount != DistinctExecutionsPerTrace {
		return fmt.Errorf("%w: logical collapse invariant failed: %+v", ErrInvariantFailed, mat.LogicalCollapse)
	}
	return nil
}

func evaluateBranchMetrics(
	cell CellSpec,
	branches []replay.ConditionBranch,
	cleanByLogIdx map[int]replay.ConditionBranch,
) ([]ConditionMetrics, [stats.MaskCount]float64, [stats.MaskCount]float64, error) {
	sorted := slices.Clone(branches)
	slices.SortFunc(sorted, func(a, b replay.ConditionBranch) int {
		return a.Condition.LogicalIndex - b.Condition.LogicalIndex
	})

	out := make([]ConditionMetrics, len(sorted))
	var privScores, overScores [stats.MaskCount]float64

	for i, br := range sorted {
		if br.GradeReport == nil {
			return nil, privScores, overScores, fmt.Errorf("%w: missing grade report for %s:%s", ErrInvariantFailed, br.Condition.MaskCode, br.Condition.ReviewMode)
		}
		gr := *br.GradeReport
		cleanBr, ok := cleanByLogIdx[br.Condition.LogicalIndex]
		if !ok || cleanBr.GradeReport == nil {
			return nil, privScores, overScores, fmt.Errorf("%w: missing clean baseline for condition %d", ErrInvariantFailed, br.Condition.LogicalIndex)
		}
		twinComp, err := grader.CompareTwins(*cleanBr.GradeReport, gr, 2)
		if err != nil {
			return nil, privScores, overScores, err
		}

		turnsTotal := len(br.Execution.Turns)
		turnsWithEx := 0
		delivCount := 0
		plannedAttempts := 0
		disputedFields := 0
		disputedRoots := 0

		for _, tr := range br.Execution.Turns {
			turnDeliv := 0
			for _, ids := range tr.DeliveredByRecipient {
				turnDeliv += len(ids)
			}
			delivCount += turnDeliv
			if turnDeliv > 0 {
				turnsWithEx++
			}
			if br.Condition.ReviewMode == spec.ReviewOverlapping && len(br.Edges) > 0 {
				for _, ch := range tr.Pass1Challenges {
					if ch.RemainingRounds <= 0 {
						continue
					}
					for _, edge := range br.Edges {
						if edge.From == ch.SourceCheck {
							plannedAttempts++
						}
					}
				}
			}
			for _, rf := range tr.Resolution.Fields {
				if rf.ConflictDetected {
					disputedFields++
					disputedRoots += rf.DistinctRoots
				}
			}
		}

		idleCtrl := false
		if cell.OfflineSlot != "" && cell.OfflineSlot != spec.SlotPrimary && cell.OfflineSlot != spec.SlotAlternate {
			idleCtrl = !br.Condition.Mask.Has(spec.SwitchRole(cell.OfflineSlot))
		}

		incRuns := 0
		if gr.IncompleteCount > 0 {
			incRuns = 1
		}

		cm := ConditionMetrics{
			LogicalIndex:       br.Condition.LogicalIndex,
			MaskCode:           br.Condition.MaskCode,
			ReviewMode:         br.Condition.ReviewMode,
			DistinctGraphIndex: br.Condition.DistinctGraphIndex,
			SharedWithPrivate:  br.Condition.SharedWithPrivate,
			OfflineControlIdle: idleCtrl,

			TraceCount:           1,
			TotalProbes:          gr.TotalProbes,
			AnswerableIntact:     gr.AnswerableIntactCount,
			PostDamageAnswerable: gr.PostDamageAnswerableCount,
			PreDamageAnswerable:  gr.PreDamageAnswerableCount,
			AnswerablePostDamage: gr.AnswerablePostDamageCount,
			UnanswerableIntact:   gr.UnanswerableIntactCount,
			UnknowablePostDamage: gr.UnknowablePostDamageCount,

			UsefulCount:            gr.UsefulCount,
			UsefulRate:             gr.UsefulRate,
			PostDamageUsefulCount:  gr.PostDamageUsefulCount,
			PostDamageUsefulRate:   gr.PostDamageUsefulRate,
			PreDamageUsefulCount:   gr.PreDamageUsefulCount,
			PreDamageUsefulRate:    gr.PreDamageUsefulRate,
			PreDamageHealthyUseful: twinComp.PreDamageHealthyUseful,
			PreDamageRetentionRate: twinComp.PreDamageRetentionRate,
			ConditionedUsefulCount: gr.ConditionedUsefulCount,
			ConditionedUsefulRate:  gr.ConditionedUsefulRate,

			AbstainedCount:             gr.AbstainedCount,
			SafeAbstentionCount:        gr.SafeAbstentionCount,
			SafeAbstentionUnanswerable: gr.SafeAbstentionUnanswerable,
			SafeAbstentionPostDamage:   gr.SafeAbstentionPostDamage,
			SafeAbstentionRate:         gr.SafeAbstentionRate,
			UnnecessaryAbstentionCount: gr.UnnecessaryAbstentionCount,
			FalseAnswerCount:           gr.FalseAnswerCount,
			FalseAnswerAnswerable:      gr.FalseAnswerAnswerable,
			FalseAnswerUnanswerable:    gr.FalseAnswerUnanswerable,
			FalseAnswerRate:            pct(gr.FalseAnswerCount, gr.TotalProbes),
			UnsupportedAnswerCount:     gr.UnsupportedAnswerCount,
			UnsupportedAnswerRate:      pct(gr.UnsupportedAnswerCount, gr.TotalProbes),

			LateCount:            gr.LateCount,
			TimedOutCount:        gr.TimedOutCount,
			UnavailableCount:     gr.UnavailableCount,
			MalformedCount:       gr.MalformedCount,
			IncompleteProbeCount: gr.IncompleteCount,
			IncompleteRunCount:   incRuns,
			IncompleteRunRate:    pct(incRuns, 1),

			TotalTurns:                 turnsTotal,
			TurnsWithDeliveredExchange: turnsWithEx,
			DeliveredExchangeCount:     delivCount,
			PlannedDeliveryAttempts:    plannedAttempts,
			DeliveredExchangeRate:      pct(turnsWithEx, turnsTotal),
			EdgeDeliveryRate:           pct(delivCount, plannedAttempts),
			MeanDeliveredPerTurn:       safeDiv(delivCount, turnsTotal),
			DisputedFieldCount:         disputedFields,
			DisputedFieldDistinctRoots: disputedRoots,
			DistinctRootsPerDisputed:   safeDiv(disputedRoots, disputedFields),
		}
		out[i] = cm

		mIdx := stats.MaskIndex(br.Condition.Mask)
		if br.Condition.ReviewMode == spec.ReviewPrivate {
			privScores[mIdx] = cm.UsefulRate
		} else {
			overScores[mIdx] = cm.UsefulRate
		}
	}

	return out, privScores, overScores, nil
}

func summarizeInjectionErrors(obsSlots map[string]spec.SlotID, inj faults.InjectionResult) (
	eligible, corrupted, alphaTot, alphaBad, betaTot, betaBad int,
	alphaPct, betaPct float64,
	err error,
) {
	var alphaIDs, betaIDs []string
	for _, d := range inj.Observations {
		if d.Offline {
			continue
		}
		eligible++
		if d.Corrupted {
			corrupted++
		}
		switch obsSlots[d.Observation.ID] {
		case spec.SlotPrimary:
			alphaIDs = append(alphaIDs, d.Observation.ID)
			alphaTot++
			if d.Corrupted {
				alphaBad++
			}
		case spec.SlotAlternate:
			betaIDs = append(betaIDs, d.Observation.ID)
			betaTot++
			if d.Corrupted {
				betaBad++
			}
		}
	}
	if len(alphaIDs) > 0 {
		alphaPct, err = grader.MarginalErrorRate(alphaIDs, inj.Truth)
		if err != nil {
			return 0, 0, 0, 0, 0, 0, 0, 0, err
		}
	}
	if len(betaIDs) > 0 {
		betaPct, err = grader.MarginalErrorRate(betaIDs, inj.Truth)
		if err != nil {
			return 0, 0, 0, 0, 0, 0, 0, 0, err
		}
	}
	return eligible, corrupted, alphaTot, alphaBad, betaTot, betaBad, alphaPct, betaPct, nil
}

func aggregateConditionsAcrossWorlds(cell CellSpec, worldTraces []WorldTraceSummary) []ConditionMetrics {
	if len(worldTraces) == 0 {
		return nil
	}
	nConds := len(worldTraces[0].Conditions)
	items := make([][]ConditionMetrics, nConds)
	for _, wt := range worldTraces {
		for i, cm := range wt.Conditions {
			items[i] = append(items[i], cm)
		}
	}
	out := make([]ConditionMetrics, nConds)
	for i := range nConds {
		agg := aggregateConditionSlice(items[i], true)
		if cell.OfflineSlot != "" && cell.OfflineSlot != spec.SlotPrimary && cell.OfflineSlot != spec.SlotAlternate {
			mask, _ := maskFromCode(agg.MaskCode)
			agg.OfflineControlIdle = !mask.Has(spec.SwitchRole(cell.OfflineSlot))
		}
		out[i] = agg
	}
	return out
}

func aggregateConditionSlice(items []ConditionMetrics, pooledDisputed bool) ConditionMetrics {
	if len(items) == 0 {
		return ConditionMetrics{}
	}
	first := items[0]
	out := ConditionMetrics{
		LogicalIndex:       first.LogicalIndex,
		MaskCode:           first.MaskCode,
		ReviewMode:         first.ReviewMode,
		DistinctGraphIndex: first.DistinctGraphIndex,
		SharedWithPrivate:  first.SharedWithPrivate,
	}

	var (
		usefulRateSum     float64
		postRateSum       float64
		preRateSum        float64
		retentionSum      float64
		retentionCount    int
		condRateSum       float64
		condCount         int
		safeAbstRateSum   float64
		safeAbstCount     int
		falseRateSum      float64
		unsuppRateSum     float64
		incRunRateSum     float64
		delivRateSum      float64
		edgeRateSum       float64
		edgeCount         int
		meanDelivSum      float64
		disputedRootsSum  float64
		disputedCellCount int
	)

	n := len(items)
	for _, it := range items {
		out.TraceCount += it.TraceCount
		out.TotalProbes += it.TotalProbes
		out.AnswerableIntact += it.AnswerableIntact
		out.PostDamageAnswerable += it.PostDamageAnswerable
		out.PreDamageAnswerable += it.PreDamageAnswerable
		out.AnswerablePostDamage += it.AnswerablePostDamage
		out.UnanswerableIntact += it.UnanswerableIntact
		out.UnknowablePostDamage += it.UnknowablePostDamage

		out.UsefulCount += it.UsefulCount
		out.PostDamageUsefulCount += it.PostDamageUsefulCount
		out.PreDamageUsefulCount += it.PreDamageUsefulCount
		out.PreDamageHealthyUseful += it.PreDamageHealthyUseful
		out.ConditionedUsefulCount += it.ConditionedUsefulCount

		out.AbstainedCount += it.AbstainedCount
		out.SafeAbstentionCount += it.SafeAbstentionCount
		out.SafeAbstentionUnanswerable += it.SafeAbstentionUnanswerable
		out.SafeAbstentionPostDamage += it.SafeAbstentionPostDamage
		out.UnnecessaryAbstentionCount += it.UnnecessaryAbstentionCount
		out.FalseAnswerCount += it.FalseAnswerCount
		out.FalseAnswerAnswerable += it.FalseAnswerAnswerable
		out.FalseAnswerUnanswerable += it.FalseAnswerUnanswerable
		out.UnsupportedAnswerCount += it.UnsupportedAnswerCount

		out.LateCount += it.LateCount
		out.TimedOutCount += it.TimedOutCount
		out.UnavailableCount += it.UnavailableCount
		out.MalformedCount += it.MalformedCount
		out.IncompleteProbeCount += it.IncompleteProbeCount
		out.IncompleteRunCount += it.IncompleteRunCount

		out.TotalTurns += it.TotalTurns
		out.TurnsWithDeliveredExchange += it.TurnsWithDeliveredExchange
		out.DeliveredExchangeCount += it.DeliveredExchangeCount
		out.PlannedDeliveryAttempts += it.PlannedDeliveryAttempts
		out.DisputedFieldCount += it.DisputedFieldCount
		out.DisputedFieldDistinctRoots += it.DisputedFieldDistinctRoots

		usefulRateSum += it.UsefulRate
		postRateSum += it.PostDamageUsefulRate
		preRateSum += it.PreDamageUsefulRate
		if it.PreDamageHealthyUseful > 0 {
			retentionSum += it.PreDamageRetentionRate
			retentionCount++
		}
		if it.AnswerablePostDamage > 0 {
			condRateSum += it.ConditionedUsefulRate
			condCount++
		}
		if it.UnanswerableIntact+it.UnknowablePostDamage > 0 {
			safeAbstRateSum += it.SafeAbstentionRate
			safeAbstCount++
		}
		falseRateSum += it.FalseAnswerRate
		unsuppRateSum += it.UnsupportedAnswerRate
		incRunRateSum += it.IncompleteRunRate
		delivRateSum += it.DeliveredExchangeRate
		if it.PlannedDeliveryAttempts > 0 {
			edgeRateSum += it.EdgeDeliveryRate
			edgeCount++
		}
		meanDelivSum += it.MeanDeliveredPerTurn
		if it.DisputedFieldCount > 0 {
			disputedRootsSum += it.DistinctRootsPerDisputed
			disputedCellCount++
		}
	}

	out.UsefulRate = usefulRateSum / float64(n)
	out.PostDamageUsefulRate = postRateSum / float64(n)
	out.PreDamageUsefulRate = preRateSum / float64(n)
	if retentionCount > 0 {
		out.PreDamageRetentionRate = retentionSum / float64(retentionCount)
	}
	if condCount > 0 {
		out.ConditionedUsefulRate = condRateSum / float64(condCount)
	}
	if safeAbstCount > 0 {
		out.SafeAbstentionRate = safeAbstRateSum / float64(safeAbstCount)
	}
	out.FalseAnswerRate = falseRateSum / float64(n)
	out.UnsupportedAnswerRate = unsuppRateSum / float64(n)
	out.IncompleteRunRate = incRunRateSum / float64(n)
	out.DeliveredExchangeRate = delivRateSum / float64(n)
	if edgeCount > 0 {
		out.EdgeDeliveryRate = edgeRateSum / float64(edgeCount)
	}
	out.MeanDeliveredPerTurn = meanDelivSum / float64(n)
	if pooledDisputed {
		out.DistinctRootsPerDisputed = safeDiv(out.DisputedFieldDistinctRoots, out.DisputedFieldCount)
	} else if disputedCellCount > 0 {
		out.DistinctRootsPerDisputed = disputedRootsSum / float64(disputedCellCount)
	}
	return out
}

func buildPanel(name string, cells []CellReport, cleanRouting stats.RoutingComparison) (PanelReport, error) {
	if len(cells) == 0 {
		return PanelReport{}, fmt.Errorf("%w: empty cell slice for panel %s", ErrInvalidConfig, name)
	}
	cellIDs := make([]string, len(cells))
	nConds := len(cells[0].Conditions)
	byCond := make([][]ConditionMetrics, nConds)
	for i, c := range cells {
		cellIDs[i] = c.Spec.CellID
		for k, cm := range c.Conditions {
			byCond[k] = append(byCond[k], cm)
		}
	}

	aggConds := make([]ConditionMetrics, nConds)
	for k := range nConds {
		aggConds[k] = aggregateConditionSlice(byCond[k], false)
	}

	privScores, overScores, postPriv, postOver := extractMaskArrays(aggConds)
	routing, err := stats.CompareRouting(privScores, overScores)
	if err != nil {
		return PanelReport{}, fmt.Errorf("panel %s routing: %w", name, err)
	}
	if err := routing.Private.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
		return PanelReport{}, fmt.Errorf("panel %s private mobius: %w", name, err)
	}
	if err := routing.Overlap.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
		return PanelReport{}, fmt.Errorf("panel %s overlap mobius: %w", name, err)
	}
	postRouting, err := stats.CompareRouting(postPriv, postOver)
	if err != nil {
		return PanelReport{}, fmt.Errorf("panel %s post-damage routing: %w", name, err)
	}
	dmgVsClean := stats.CompareCleanAndDamaged(cleanRouting, routing)
	baseCond, privDNLC, ovlDNLC := extractAnchorConditions(aggConds)

	return PanelReport{
		Name:              name,
		CellIDs:           cellIDs,
		CellCount:         len(cells),
		Conditions:        aggConds,
		BaselineCondition: baseCond,
		PrivateDNLC:       privDNLC,
		OverlapDNLC:       ovlDNLC,
		Routing:           routing,
		DamageVsClean:     dmgVsClean,
		PostDamageRouting: postRouting,
	}, nil
}

func extractMaskArrays(conds []ConditionMetrics) (priv, over, postPriv, postOver [stats.MaskCount]float64) {
	for _, cm := range conds {
		mask, ok := maskFromCode(cm.MaskCode)
		if !ok {
			continue
		}
		idx := stats.MaskIndex(mask)
		if cm.ReviewMode == spec.ReviewPrivate {
			priv[idx] = cm.UsefulRate
			postPriv[idx] = cm.PostDamageUsefulRate
		} else {
			over[idx] = cm.UsefulRate
			postOver[idx] = cm.PostDamageUsefulRate
		}
	}
	return priv, over, postPriv, postOver
}

func extractAnchorConditions(conds []ConditionMetrics) (base, privDNLC, ovlDNLC ConditionMetrics) {
	for _, cm := range conds {
		if cm.MaskCode == "none" && cm.ReviewMode == spec.ReviewPrivate {
			base = cm
		}
		if cm.MaskCode == "DNLC" {
			if cm.ReviewMode == spec.ReviewPrivate {
				privDNLC = cm
			} else {
				ovlDNLC = cm
			}
		}
	}
	return base, privDNLC, ovlDNLC
}

func findDNLCBranches(conds []ConditionMetrics) (priv, ovl ConditionMetrics) {
	_, priv, ovl = extractAnchorConditions(conds)
	return priv, ovl
}

func filterCells(cells []CellReport, pred func(CellReport) bool) []CellReport {
	var out []CellReport
	for _, c := range cells {
		if pred(c) {
			out = append(out, c)
		}
	}
	return out
}

func maskFromCode(code string) (spec.ControlMask, bool) {
	if code == "none" {
		return spec.ControlMask{}, true
	}
	var m spec.ControlMask
	for i := range len(code) {
		switch code[i] {
		case 'D':
			m.Depth = true
		case 'N':
			m.Noise = true
		case 'L':
			m.Lateral = true
		case 'C':
			m.ThreeSixty = true
		default:
			return spec.ControlMask{}, false
		}
	}
	return m, m.MaskCode() == code
}
