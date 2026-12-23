package screen113

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
)

func aggregateDesigns(cat Catalog, rows []ConditionRow) []DesignAggregate {
	type accum struct {
		count            int
		useful           float64
		conditioned      float64
		preDamage        float64
		postDamage       float64
		safeAbstention   float64
		falseRate        float64
		unsupportedRate  float64
		delivered        float64
		hasExchangeCount int
		disputedFields   int
		disputedRootsSum int
		peerBytes        float64
		controlCalls     float64
	}
	accums := make([]accum, len(cat.Graphs))
	for _, r := range rows {
		a := &accums[r.DesignIndex]
		a.count++
		a.useful += r.Outcome.UsefulRate
		a.conditioned += r.Outcome.ConditionedUsefulRate
		a.preDamage += r.Outcome.PreDamageUsefulRate
		a.postDamage += r.Outcome.PostDamageUsefulRate
		a.safeAbstention += r.Outcome.SafeAbstentionRate
		if totalP := r.Outcome.Report.TotalProbes; totalP > 0 {
			a.falseRate += float64(r.Outcome.FalseAnswerCount) * 100.0 / float64(totalP)
			a.unsupportedRate += float64(r.Outcome.UnsupportedAnswerCount) * 100.0 / float64(totalP)
		}
		a.delivered += float64(r.Outcome.DeliveredChallenges)
		if r.Outcome.DeliveredChallenges > 0 {
			a.hasExchangeCount++
		}
		a.disputedFields += r.Outcome.DisputedFields
		a.disputedRootsSum += r.Outcome.DisputedFieldRootsSum
		a.peerBytes += float64(r.Outcome.TotalPeerBytes)
		a.controlCalls += float64(r.Outcome.ControlCalls)
	}

	out := make([]DesignAggregate, len(cat.Graphs))
	for i, g := range cat.Graphs {
		a := accums[i]
		agg := DesignAggregate{
			DesignIndex: i,
			DesignID:    g.DesignID,
			MaskCode:    g.MaskCode,
			ActiveCount: g.ActiveCount,
			EdgeCount:   g.EdgeCount,
			EdgeBitmask: g.EdgeBitmask,
			RowCount:    a.count,
		}
		if a.count > 0 {
			n := float64(a.count)
			agg.MeanUsefulRate = a.useful / n
			agg.MeanConditionedUsefulRate = a.conditioned / n
			agg.MeanPreDamageUsefulRate = a.preDamage / n
			agg.MeanPostDamageUsefulRate = a.postDamage / n
			agg.MeanSafeAbstentionRate = a.safeAbstention / n
			agg.MeanFalseAnswerRate = a.falseRate / n
			agg.MeanUnsupportedAnswerRate = a.unsupportedRate / n
			agg.MeanDeliveredChallenges = a.delivered / n
			agg.DeliveredExchangeRate = float64(a.hasExchangeCount) * 100.0 / n
			agg.MeanDisputedFields = float64(a.disputedFields) / n
			agg.MeanTotalPeerBytes = a.peerBytes / n
			agg.MeanControlCalls = a.controlCalls / n
		}
		if a.disputedFields > 0 {
			agg.MeanDistinctRootsDisputed = float64(a.disputedRootsSum) / float64(a.disputedFields)
		}
		out[i] = agg
	}
	return out
}

func computeMobiusForIndices(name, sourceDesignID string, edgeCount int, edgeBitmask uint8, aggs []DesignAggregate, indices [stats.MaskCount]int) (MobiusEndpointReport, error) {
	var scores [stats.MaskCount]float64
	for mIdx := range stats.MaskCount {
		scores[mIdx] = aggs[indices[mIdx]].MeanUsefulRate
	}
	decomp, err := stats.DecomposeMobius(scores)
	if err != nil {
		return MobiusEndpointReport{}, fmt.Errorf("%s decompose: %w", name, err)
	}
	if err := decomp.VerifyReconstruction(stats.DefaultReconstructionTolerance); err != nil {
		return MobiusEndpointReport{}, fmt.Errorf("%s verify reconstruction: %w", name, err)
	}
	return MobiusEndpointReport{
		Name:                name,
		SourceDesignID:      sourceDesignID,
		EdgeCount:           edgeCount,
		EdgeBitmask:         edgeBitmask,
		Decomposition:       decomp,
		ReconstructionValid: true,
		MaxReconError:       decomp.MaxReconstructionError,
	}, nil
}

// DecomposeSparse4Endpoint computes the exact induced-subgraph 16-mask Mobius
// decomposition for any 4-control graph in cat (using edgeBitmask restricted
// to each subset T of {D, N, L, C}).
func DecomposeSparse4Endpoint(cat Catalog, aggs []DesignAggregate, graph4Idx int) (MobiusEndpointReport, error) {
	if graph4Idx < 0 || graph4Idx >= len(cat.Graphs) {
		return MobiusEndpointReport{}, fmt.Errorf("%w: invalid 4-control graph index %d", ErrInvalidConfig, graph4Idx)
	}
	g := cat.Graphs[graph4Idx]
	if g.ActiveCount != 4 {
		return MobiusEndpointReport{}, fmt.Errorf("%w: design %s has ActiveCount=%d, want 4", ErrInvalidConfig, g.DesignID, g.ActiveCount)
	}
	var indices [stats.MaskCount]int
	for mIdx := range stats.MaskCount {
		m, _ := stats.MaskFromIndex(mIdx)
		idx, err := cat.InducedDesignIndex(g.EdgeBitmask, m)
		if err != nil {
			return MobiusEndpointReport{}, err
		}
		indices[mIdx] = idx
	}
	return computeMobiusForIndices("sparse-"+g.DesignID, g.DesignID, g.EdgeCount, g.EdgeBitmask, aggs, indices)
}

func buildPanelMobius(panelName string, cat Catalog, rows []ConditionRow, includeAllSparse bool) (PanelMobiusBundle, []DesignAggregate, error) {
	aggs := aggregateDesigns(cat, rows)
	privRep, err := computeMobiusForIndices("private", cat.Graphs[cat.Private4Index].DesignID, 0, 0, aggs, cat.PrivateEndpoints)
	if err != nil {
		return PanelMobiusBundle{}, nil, err
	}
	ovlRep, err := computeMobiusForIndices("full_overlap", cat.Graphs[cat.Complete4Index].DesignID, 6, cat.Graphs[cat.Complete4Index].EdgeBitmask, aggs, cat.OverlapEndpoints)
	if err != nil {
		return PanelMobiusBundle{}, nil, err
	}
	routing, err := stats.CompareRouting(privRep.Decomposition.Scores, ovlRep.Decomposition.Scores)
	if err != nil {
		return PanelMobiusBundle{}, nil, fmt.Errorf("%s compare routing: %w", panelName, err)
	}

	var sparseReps []MobiusEndpointReport
	if includeAllSparse {
		sparseReps = make([]MobiusEndpointReport, 0, len(cat.Sparse4Indices))
		for _, idx := range cat.Sparse4Indices {
			sr, err := DecomposeSparse4Endpoint(cat, aggs, idx)
			if err != nil {
				return PanelMobiusBundle{}, nil, err
			}
			sparseReps = append(sparseReps, sr)
		}
	} else {
		sparseReps = make([]MobiusEndpointReport, 0, len(cat.OneEdge4Indices))
		for _, idx := range cat.OneEdge4Indices {
			sr, err := DecomposeSparse4Endpoint(cat, aggs, idx)
			if err != nil {
				return PanelMobiusBundle{}, nil, err
			}
			sparseReps = append(sparseReps, sr)
		}
	}

	return PanelMobiusBundle{
		PanelName:       panelName,
		RowCount:        len(rows),
		Private:         privRep,
		FullOverlap:     ovlRep,
		Routing:         routing,
		SparseEndpoints: sparseReps,
	}, aggs, nil
}

func computeEdgeAdditions(cat Catalog, aggs []DesignAggregate) (EdgeAdditionAnalysis, error) {
	contrasts := make([]EdgeAdditionContrastValue, 0, len(cat.EdgeAdditions))
	var byPrior [NumPriorEdgeGroups][]EdgeAdditionContrastValue
	var byPair [NumEdgePairs][]EdgeAdditionContrastValue
	var byPairPrior [NumEdgePairs][NumPriorEdgeGroups][]EdgeAdditionContrastValue
	var byPairPriorDNLC [NumEdgePairs][NumPriorEdgeGroups][]EdgeAdditionContrastValue

	allPairs := stats.AllPossiblePairs()
	pairIdxByCode := make(map[string]int, NumEdgePairs)
	for i, p := range allPairs {
		pairIdxByCode[p.Code()] = i
	}

	for _, c := range cat.EdgeAdditions {
		woIdx, ok := cat.DesignIndexByID[c.WithoutEdgeID]
		if !ok {
			return EdgeAdditionAnalysis{}, fmt.Errorf("%w: missing WithoutEdgeID %q", ErrCatalogMismatch, c.WithoutEdgeID)
		}
		wIdx, ok := cat.DesignIndexByID[c.WithEdgeID]
		if !ok {
			return EdgeAdditionAnalysis{}, fmt.Errorf("%w: missing WithEdgeID %q", ErrCatalogMismatch, c.WithEdgeID)
		}
		wo := aggs[woIdx]
		wi := aggs[wIdx]
		val := EdgeAdditionContrastValue{
			Contrast:                   c,
			WithoutUsefulRate:          wo.MeanUsefulRate,
			WithUsefulRate:             wi.MeanUsefulRate,
			DeltaUsefulRate:            wi.MeanUsefulRate - wo.MeanUsefulRate,
			DeltaConditionedUsefulRate: wi.MeanConditionedUsefulRate - wo.MeanConditionedUsefulRate,
			DeltaSafeAbstentionRate:    wi.MeanSafeAbstentionRate - wo.MeanSafeAbstentionRate,
			DeltaFalseAnswerRate:       wi.MeanFalseAnswerRate - wo.MeanFalseAnswerRate,
			DeltaDeliveredChallenges:   wi.MeanDeliveredChallenges - wo.MeanDeliveredChallenges,
			DeltaPeerBytes:             wi.MeanTotalPeerBytes - wo.MeanTotalPeerBytes,
		}
		contrasts = append(contrasts, val)

		pCount := c.PriorEdgeCount
		pIdx, ok := pairIdxByCode[c.AddedEdge.Code()]
		if !ok || pCount < 0 || pCount >= NumPriorEdgeGroups {
			return EdgeAdditionAnalysis{}, fmt.Errorf("%w: unexpected edge contrast %+v", ErrCatalogMismatch, c)
		}
		byPrior[pCount] = append(byPrior[pCount], val)
		byPair[pIdx] = append(byPair[pIdx], val)
		byPairPrior[pIdx][pCount] = append(byPairPrior[pIdx][pCount], val)
		if c.Mask.Depth && c.Mask.Noise && c.Mask.Lateral && c.Mask.ThreeSixty {
			byPairPriorDNLC[pIdx][pCount] = append(byPairPriorDNLC[pIdx][pCount], val)
		}
	}

	out := EdgeAdditionAnalysis{
		TotalContrasts: len(contrasts),
		Contrasts:      contrasts,
	}
	for k := range NumPriorEdgeGroups {
		out.ByPriorEdgeCount[k] = summarizeEdgeAdditionGroup(k, byPrior[k])
	}
	for pIdx, pair := range allPairs {
		summary := EdgeAdditionPairSummary{
			PairCode: pair.Code(),
			Overall:  summarizeEdgeAdditionGroup(-1, byPair[pIdx]),
		}
		for k := range NumPriorEdgeGroups {
			summary.ByPriorEdgeCount[k] = summarizeEdgeAdditionGroup(k, byPairPrior[pIdx][k])
			summary.DNLCByPriorCount[k] = summarizeEdgeAdditionGroup(k, byPairPriorDNLC[pIdx][k])
		}
		out.ByPair[pIdx] = summary
	}
	return out, nil
}

func summarizeEdgeAdditionGroup(priorEdgeCount int, vals []EdgeAdditionContrastValue) EdgeAdditionGroupSummary {
	out := EdgeAdditionGroupSummary{
		PriorEdgeCount: priorEdgeCount,
		ContrastCount:  len(vals),
	}
	if len(vals) == 0 {
		return out
	}
	minD := math.Inf(1)
	maxD := math.Inf(-1)
	var sumU, sumC, sumS, sumF, sumDel, sumB float64
	for _, v := range vals {
		d := v.DeltaUsefulRate
		sumU += d
		if d < minD {
			minD = d
		}
		if d > maxD {
			maxD = d
		}
		switch {
		case d > 1e-12:
			out.PositiveCount++
		case d < -1e-12:
			out.NegativeCount++
		default:
			out.ZeroCount++
		}
		sumC += v.DeltaConditionedUsefulRate
		sumS += v.DeltaSafeAbstentionRate
		sumF += v.DeltaFalseAnswerRate
		sumDel += v.DeltaDeliveredChallenges
		sumB += v.DeltaPeerBytes
	}
	n := float64(len(vals))
	out.MinDeltaUsefulRate = minD
	out.MaxDeltaUsefulRate = maxD
	out.MeanDeltaUsefulRate = sumU / n
	out.MeanDeltaConditionedUseful = sumC / n
	out.MeanDeltaSafeAbstentionRate = sumS / n
	out.MeanDeltaFalseAnswerRate = sumF / n
	out.MeanDeltaDeliveredChallenges = sumDel / n
	out.MeanDeltaPeerBytes = sumB / n
	return out
}

func selectBestSparseCompetitor(cat Catalog, aggs []DesignAggregate) (bestIdx int, runnerUpIdx int) {
	ranked := slices.Clone(cat.Sparse4Indices)
	slices.SortStableFunc(ranked, func(ia, ib int) int {
		a := aggs[ia]
		b := aggs[ib]
		if diff := a.MeanUsefulRate - b.MeanUsefulRate; math.Abs(diff) > 1e-12 {
			if diff > 0 {
				return -1
			}
			return 1
		}
		if a.EdgeCount != b.EdgeCount {
			return a.EdgeCount - b.EdgeCount
		}
		if diff := a.MeanConditionedUsefulRate - b.MeanConditionedUsefulRate; math.Abs(diff) > 1e-12 {
			if diff > 0 {
				return -1
			}
			return 1
		}
		if diff := a.MeanFalseAnswerRate - b.MeanFalseAnswerRate; math.Abs(diff) > 1e-12 {
			if diff < 0 {
				return -1
			}
			return 1
		}
		if diff := a.MeanTotalPeerBytes - b.MeanTotalPeerBytes; math.Abs(diff) > 1e-12 {
			if diff < 0 {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.DesignID, b.DesignID)
	})
	bestIdx = ranked[0]
	runnerUpIdx = -1
	if len(ranked) > 1 {
		runnerUpIdx = ranked[1]
	}
	return bestIdx, runnerUpIdx
}

func computeDensityComparison(
	splitLabel string,
	cat Catalog,
	aggs []DesignAggregate,
	rows []ConditionRow,
	sparseIdx int,
	fixedBudgets spec.BudgetLimits,
) (DensityComparison, error) {
	priv4 := aggs[cat.Private4Index]
	comp4 := aggs[cat.Complete4Index]
	bestSparse := aggs[sparseIdx]

	oneEdge := make([]DesignAggregate, 0, len(cat.OneEdge4Indices))
	var sumU, sumC, sumDel, sumBytes float64
	for _, idx := range cat.OneEdge4Indices {
		a := aggs[idx]
		oneEdge = append(oneEdge, a)
		sumU += a.MeanUsefulRate
		sumC += a.MeanConditionedUsefulRate
		sumDel += a.MeanDeliveredChallenges
		sumBytes += a.MeanTotalPeerBytes
	}
	n1 := float64(len(oneEdge))
	oneMeanU := sumU / n1
	oneMeanC := sumC / n1
	oneMeanDel := sumDel / n1
	oneMeanBytes := sumBytes / n1

	allWithin := true
	maxBytes := 0
	maxCalls := 0
	for _, r := range rows {
		if r.Outcome.MaxMessageBudget != fixedBudgets.MaxChallengesPerCheck ||
			r.Outcome.MaxPeerBytesBudget != fixedBudgets.MaxPeerBytes ||
			r.Outcome.MaxCallsBudget != fixedBudgets.MaxCalls ||
			!r.Outcome.BudgetObservedWithinCap {
			allWithin = false
		}
		if r.Outcome.TotalPeerBytes > maxBytes {
			maxBytes = r.Outcome.TotalPeerBytes
		}
		if r.Outcome.ControlCalls > maxCalls {
			maxCalls = r.Outcome.ControlCalls
		}
	}
	if !allWithin {
		return DensityComparison{}, fmt.Errorf("%w: not all arms shared fixed budget %+v", ErrBudgetViolation, fixedBudgets)
	}

	sparseMob, err := DecomposeSparse4Endpoint(cat, aggs, sparseIdx)
	if err != nil {
		return DensityComparison{}, err
	}

	return DensityComparison{
		SplitLabel:                 splitLabel,
		Private4:                   priv4,
		Complete4:                  comp4,
		OneEdgeDesigns:             oneEdge,
		OneEdgeMeanUsefulRate:      oneMeanU,
		OneEdgeMeanConditionedRate: oneMeanC,
		OneEdgeMeanDelivered:       oneMeanDel,
		OneEdgeMeanPeerBytes:       oneMeanBytes,
		BestSparse:                 bestSparse,
		CompleteMinusPrivate:       comp4.MeanUsefulRate - priv4.MeanUsefulRate,
		CompleteMinusOneEdgeMean:   comp4.MeanUsefulRate - oneMeanU,
		CompleteMinusBestSparse:    comp4.MeanUsefulRate - bestSparse.MeanUsefulRate,
		OneEdgeMeanMinusPrivate:    oneMeanU - priv4.MeanUsefulRate,
		BestSparseMinusPrivate:     bestSparse.MeanUsefulRate - priv4.MeanUsefulRate,
		BudgetCheck: FixedBudgetCheck{
			FixedBudgets:            fixedBudgets,
			AllArmsWithinBudget:     allWithin,
			MaxObservedPeerBytes:    maxBytes,
			MaxObservedControlCalls: maxCalls,
			PrivateMeanPeerBytes:    priv4.MeanTotalPeerBytes,
			OneEdgeMeanPeerBytes:    oneMeanBytes,
			BestSparseMeanPeerBytes: bestSparse.MeanTotalPeerBytes,
			CompleteMeanPeerBytes:   comp4.MeanTotalPeerBytes,
		},
		BestSparseMobius: sparseMob,
	}, nil
}

func filterRows(rows []ConditionRow, pred func(ConditionRow) bool) []ConditionRow {
	var out []ConditionRow
	for _, r := range rows {
		if pred(r) {
			out = append(out, r)
		}
	}
	return out
}

func isSingleSlotOutage(mask uint8) bool {
	return mask == 1<<0 || mask == 1<<1 || mask == 1<<2 || mask == 1<<3 || mask == 1<<4 || mask == 1<<5
}

func isCleanHealthy(r ConditionRow) bool {
	return r.NoiseRegime == spec.NoiseClean && r.OutageMask == 0
}

func isDamaged12Cell(r ConditionRow) bool {
	return (r.NoiseRegime == spec.NoiseIndependent || r.NoiseRegime == spec.NoiseShared) && isSingleSlotOutage(r.OutageMask)
}

func isNoiseOnly(r ConditionRow) bool {
	return (r.NoiseRegime == spec.NoiseIndependent || r.NoiseRegime == spec.NoiseShared) && r.OutageMask == 0
}

func isLossOnly(r ConditionRow) bool {
	return r.NoiseRegime == spec.NoiseClean && isSingleSlotOutage(r.OutageMask)
}

func meanUsefulWhere(rows []ConditionRow, pred func(ConditionRow) bool) float64 {
	var sum float64
	var cnt int
	for _, r := range rows {
		if pred(r) {
			sum += r.Outcome.UsefulRate
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

func meanSafeAbstainWhere(rows []ConditionRow, pred func(ConditionRow) bool) float64 {
	var sum float64
	var cnt int
	for _, r := range rows {
		if pred(r) {
			sum += r.Outcome.SafeAbstentionRate
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}
