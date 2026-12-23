package manifest

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/WillBeebe/cogitamus/lab/resilience/control/router"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/faults"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/grader"
	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/fari"
	"github.com/WillBeebe/cogitamus/lab/resilience/replay"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// DamagedCell identifies one (NoiseRegime x OfflineSlot) cell of the primary
// 12-cell damaged panel (or a clean/noise-only/loss-only trace in the 21-trace matrix).
type DamagedCell struct {
	Regime      spec.NoiseRegime `json:"regime"`
	OfflineSlot spec.SlotID      `json:"offline_slot,omitempty"`
}

// Code returns a compact ASCII cell identifier such as "independent:P" or "clean:none".
func (c DamagedCell) Code() string {
	slot := string(c.OfflineSlot)
	if slot == "" {
		slot = "none"
	}
	return string(c.Regime) + ":" + slot
}

// All12PrimaryCells returns the 12 noisy one-slot-offline cells weighted
// equally in protocol.md's primary damaged panel:
// {NoiseIndependent, NoiseShared} x {P, A, D, N, L, C}.
func All12PrimaryCells() []DamagedCell {
	regimes := []spec.NoiseRegime{spec.NoiseIndependent, spec.NoiseShared}
	slots := faults.NeighborhoodSlots()
	out := make([]DamagedCell, 0, len(regimes)*len(slots))
	for _, r := range regimes {
		for _, s := range slots {
			out = append(out, DamagedCell{Regime: r, OfflineSlot: s})
		}
	}
	return out
}

// BalancedBlockCell assigns worldIndex deterministically to one of the 12
// primary damaged cells for balanced-block study execution.
func BalancedBlockCell(worldIndex int) DamagedCell {
	cells := All12PrimaryCells()
	idx := worldIndex % len(cells)
	if idx < 0 {
		idx += len(cells)
	}
	return cells[idx]
}

// All21MatrixTraces returns all 21 traces from protocol.md §3:
// 3 noise regimes ({Clean, Independent, Shared}) x 7 worker-loss levels
// ({none, P, A, D, N, L, C}).
func All21MatrixTraces() []DamagedCell {
	regimes := []spec.NoiseRegime{spec.NoiseClean, spec.NoiseIndependent, spec.NoiseShared}
	slots := append([]spec.SlotID{""}, faults.NeighborhoodSlots()...)
	out := make([]DamagedCell, 0, len(regimes)*len(slots))
	for _, r := range regimes {
		for _, s := range slots {
			out = append(out, DamagedCell{Regime: r, OfflineSlot: s})
		}
	}
	return out
}

// EvalConfig configures how EvaluateWorldPairedRow evaluates a synthetic world.
type EvalConfig struct {
	// Cells selects which damaged cells to average into the world's damaged row.
	// When empty, defaults to All12PrimaryCells() (all 12 cells equally weighted).
	Cells []DamagedCell

	// BalancedBlocks, when true in EvaluateSplitBatch (and Cells is empty),
	// assigns world i to BalancedBlockCell(i) across the 12 primary damaged cells.
	BalancedBlocks bool

	// SparseGraphs restricts which 1..5 edge 4-control graphs are evaluated.
	// When empty and EvaluateAllSparseGraphs is false, evaluates the 6 one-edge
	// graphs plus representative multi-edge sparse graphs. When EvaluateAllSparseGraphs
	// is true, evaluates all 62 sparse 4-control graphs.
	SparseGraphs            []stats.ChallengeGraph
	EvaluateAllSparseGraphs bool

	// ForceAll32Executions runs all 32 logical conditions instead of sharing
	// receipts across the 5 verified empty/singleton pairs (none, D, N, L, C).
	ForceAll32Executions bool

	// Stratum overrides the bootstrap stratum label; when empty, derived from the
	// world's beta camera coordinate frame (e.g. "stratum-mirrored-horizontal").
	Stratum string

	// FamilyID overrides the cluster family identifier; defaults to WorldID.
	FamilyID string

	// WindowSize configures grader.CompareTwins window size (defaults to 20).
	WindowSize int

	// AdapterOptions customizes the replay SwitchRegistry. Defaults to
	// WithPeerDiagnosisForMissingFields(true) when empty.
	AdapterOptions []replay.AdapterOption
}

// DefaultSparseGraphs returns a canonical deterministic subset of sparse
// 4-control graphs (all 6 one-edge graphs + 2-edge and 3-edge representatives).
func DefaultSparseGraphs() []stats.ChallengeGraph {
	var out []stats.ChallengeGraph
	for _, g := range sparseFourControlGraphs {
		if g.EdgeCount == 1 || g.DesignID == "g-DNLC-e05" || g.DesignID == "g-DNLC-e07" || g.DesignID == "g-DNLC-e15" {
			out = append(out, g)
		}
	}
	return out
}

// EvaluateWorldPairedRow runs a real synth.GeneratedWorld through eval/faults,
// control/router + SwitchRegistry, blinded fresh reader, and eval/grader across
// the clean/healthy reference and damaged panel, returning a validated WorldPairedRow.
func EvaluateWorldPairedRow(w synth.GeneratedWorld, cfg EvalConfig) (WorldPairedRow, error) {
	if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
		return WorldPairedRow{}, err
	}

	cells := cfg.Cells
	if len(cells) == 0 {
		cells = All12PrimaryCells()
	}
	for _, c := range cells {
		if !c.Regime.Valid() {
			return WorldPairedRow{}, fmt.Errorf("%w: invalid cell noise regime %q", ErrInvalidRow, c.Regime)
		}
		if c.OfflineSlot != "" && !c.OfflineSlot.IsNeighborhoodSlot() {
			return WorldPairedRow{}, fmt.Errorf("%w: invalid cell offline slot %q", ErrInvalidRow, c.OfflineSlot)
		}
	}

	sparseGraphs := cfg.SparseGraphs
	if len(sparseGraphs) == 0 {
		if cfg.EvaluateAllSparseGraphs {
			sparseGraphs = SparseFourControlGraphs()
		} else {
			sparseGraphs = DefaultSparseGraphs()
		}
	}
	for _, g := range sparseGraphs {
		if g.ActiveCount != 4 || g.EdgeCount < 1 || g.EdgeCount > 5 {
			return WorldPairedRow{}, fmt.Errorf("%w: sparse graph %q must have 4 controls and 1..5 edges", ErrInvalidRow, g.DesignID)
		}
	}

	adapterOpts := cfg.AdapterOptions
	if len(adapterOpts) == 0 {
		adapterOpts = []replay.AdapterOption{replay.WithPeerDiagnosisForMissingFields(true)}
	}
	winSize := cfg.WindowSize
	if winSize <= 0 {
		winSize = 20
	}

	stratum := cfg.Stratum
	if stratum == "" {
		stratum = deriveWorldStratum(w)
	}
	familyID := cfg.FamilyID
	if familyID == "" {
		familyID = w.Public.WorldID
	}

	epClean, err := replay.EpisodeFromSynthWorld(w.Public, nil)
	if err != nil {
		return WorldPairedRow{}, fmt.Errorf("clean episode: %w", err)
	}
	postIDs := replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
	epClean.PostDamageProbeIDs = postIDs

	viewByObs := make(map[string]synth.ViewReading, len(w.Public.Views))
	for _, vr := range w.Public.Views {
		viewByObs[vr.ObservationID] = vr
	}

	var cleanRes traceEvalResult
	var cleanErr error
	cellResults := make([]traceEvalResult, len(cells))
	cellErrs := make([]error, len(cells))

	// Evaluate clean reference + damaged cells concurrently across isolated
	// per-task router caches, then reduce in deterministic index order.
	totalTasks := 1 + len(cells)
	runParallelTasks(totalTasks, func(taskIdx int) {
		localCache := newRouterCache(adapterOpts)
		if taskIdx == 0 {
			cleanRes, cleanErr = evalTracePanel(localCache, epClean, w.Truth.Resolutions, sparseGraphs, cfg.ForceAll32Executions)
			return
		}
		cIdx := taskIdx - 1
		cell := cells[cIdx]
		epDmg, err := buildDamagedEpisode(w, epClean.ObservationSlots, viewByObs, postIDs, cell)
		if err != nil {
			cellErrs[cIdx] = fmt.Errorf("cell %s: %w", cell.Code(), err)
			return
		}
		res, err := evalTracePanel(localCache, epDmg, w.Truth.Resolutions, sparseGraphs, cfg.ForceAll32Executions)
		if err != nil {
			cellErrs[cIdx] = fmt.Errorf("damaged trace %s: %w", cell.Code(), err)
			return
		}
		cellResults[cIdx] = res
	})

	if cleanErr != nil {
		return WorldPairedRow{}, fmt.Errorf("clean trace: %w", cleanErr)
	}
	for i, err := range cellErrs {
		if err != nil {
			return WorldPairedRow{}, err
		}
		_ = i
	}

	var dmgPrivSum, dmgOvlSum [stats.MaskCount]float64
	sparseSum := make(map[string]float64, len(sparseGraphs))
	var (
		repReaderScoreSum, repReaderUnsupSum float64
		postDmgOvlSum, postDmgPrivSum        float64
		preRetOvlSum, preRetPrivSum          float64
		unsupOvlSum, unsupPrivSum            float64
		safeRateOvlSum, safeRatePrivSum      float64
		safeCountOvlSum, safeCountPrivSum    int
		delivOvlSum, delivPrivSum            float64
		rootsOvlSum, rootsPrivSum            float64
		lostOvlSum, lostPrivSum              float64
		winDefOvlSum, winDefPrivSum          float64
		trialsSum, unsafeSum, incompleteSum  int
		jointOvlCost, jointPrivCost          CostSummary
		sparseCost, repReaderCost            CostSummary
	)

	for cIdx, cell := range cells {
		dmgRes := cellResults[cIdx]

		for m := range stats.MaskCount {
			dmgPrivSum[m] += dmgRes.PrivateScores[m]
			dmgOvlSum[m] += dmgRes.OverlapScores[m]
		}
		for _, g := range sparseGraphs {
			sparseSum[g.DesignID] += dmgRes.SparseScores[g.DesignID]
		}

		twinOvl, err := grader.CompareTwins(cleanRes.JointOverlapReport, dmgRes.JointOverlapReport, winSize)
		if err != nil {
			return WorldPairedRow{}, fmt.Errorf("compare overlap twins (%s): %w", cell.Code(), err)
		}
		twinPriv, err := grader.CompareTwins(cleanRes.JointPrivateReport, dmgRes.JointPrivateReport, winSize)
		if err != nil {
			return WorldPairedRow{}, fmt.Errorf("compare private twins (%s): %w", cell.Code(), err)
		}

		repReaderScoreSum += dmgRes.RepeatedReaderReport.UsefulRate
		repReaderUnsupSum += unsupportedRate(dmgRes.RepeatedReaderReport)
		postDmgOvlSum += dmgRes.JointOverlapReport.PostDamageUsefulRate
		postDmgPrivSum += dmgRes.JointPrivateReport.PostDamageUsefulRate
		preRetOvlSum += twinOvl.PreDamageRetentionRate
		preRetPrivSum += twinPriv.PreDamageRetentionRate
		unsupOvlSum += unsupportedRate(dmgRes.JointOverlapReport)
		unsupPrivSum += unsupportedRate(dmgRes.JointPrivateReport)
		safeRateOvlSum += dmgRes.JointOverlapReport.SafeAbstentionRate
		safeRatePrivSum += dmgRes.JointPrivateReport.SafeAbstentionRate
		safeCountOvlSum += dmgRes.JointOverlapReport.SafeAbstentionCount
		safeCountPrivSum += dmgRes.JointPrivateReport.SafeAbstentionCount
		delivOvlSum += dmgRes.JointOverlapDelivered
		delivPrivSum += dmgRes.JointPrivateDelivered
		rootsOvlSum += dmgRes.JointOverlapRoots
		rootsPrivSum += dmgRes.JointPrivateRoots
		lostOvlSum += float64(twinOvl.LostService)
		lostPrivSum += float64(twinPriv.LostService)
		winDefOvlSum += float64(twinOvl.WindowedPositiveDeficit)
		winDefPrivSum += float64(twinPriv.WindowedPositiveDeficit)

		trialsSum += dmgRes.Trials
		unsafeSum += dmgRes.UnsafeFailures
		incompleteSum += dmgRes.JointOverlapReport.IncompleteCount

		jointOvlCost = jointOvlCost.Add(dmgRes.JointOverlapCost)
		jointPrivCost = jointPrivCost.Add(dmgRes.JointPrivateCost)
		sparseCost = sparseCost.Add(dmgRes.BestSparseCost)
		repReaderCost = repReaderCost.Add(dmgRes.RepeatedReaderCost)
	}

	nCells := len(cells)
	inv := 1.0 / float64(nCells)
	var dmgPriv, dmgOvl [stats.MaskCount]float64
	for m := range stats.MaskCount {
		dmgPriv[m] = dmgPrivSum[m] * inv
		dmgOvl[m] = dmgOvlSum[m] * inv
	}

	sparseMeans := make(map[string]float64, len(sparseGraphs))
	bestSparseID := ""
	bestSparseScore := -1.0
	for _, g := range sparseGraphs {
		mean := sparseSum[g.DesignID] * inv
		sparseMeans[g.DesignID] = mean
		if bestSparseID == "" || mean > bestSparseScore || (mean == bestSparseScore && g.DesignID < bestSparseID) {
			bestSparseID = g.DesignID
			bestSparseScore = mean
		}
	}
	if bestSparseScore < 0 {
		bestSparseScore = 0
	}

	var singleRegime spec.NoiseRegime
	var singleSlot spec.SlotID
	if nCells == 1 {
		singleRegime = cells[0].Regime
		singleSlot = cells[0].OfflineSlot
	}

	unsupOvl := unsupOvlSum * inv
	unsupPriv := unsupPrivSum * inv
	cleanUnsupOvl := unsupportedRate(cleanRes.JointOverlapReport)
	cleanUnsupPriv := unsupportedRate(cleanRes.JointPrivateReport)

	row := WorldPairedRow{
		Schema:                WorldPairedRowSchema,
		WorldID:               w.Public.WorldID,
		FamilyID:              familyID,
		EpisodeID:             w.Public.EpisodeID,
		Split:                 w.Public.Split,
		SceneFamily:           w.Truth.SceneFamily,
		Stratum:               stratum,
		Weight:                1.0,
		WorldSeed:             w.Public.Plan.Seeds.WorldSeed,
		NoiseRegime:           singleRegime,
		OfflineSlot:           singleSlot,
		DamagedCellsEvaluated: nCells,

		DamagedPrivate: dmgPriv,
		DamagedOverlap: dmgOvl,
		CleanPrivate:   cleanRes.PrivateScores,
		CleanOverlap:   cleanRes.OverlapScores,

		SparseCompetitorID:         bestSparseID,
		SparseCompetitorScore:      bestSparseScore,
		SparseCompetitorCleanScore: cleanRes.SparseScores[bestSparseID],
		SparseFourControlScores:    sparseMeans,

		RepeatedReaderScore:           repReaderScoreSum * inv,
		RepeatedReaderCleanScore:      cleanRes.RepeatedReaderReport.UsefulRate,
		RepeatedReaderUnsupportedRate: repReaderUnsupSum * inv,

		PostDamageUsefulRateOverlap:       postDmgOvlSum * inv,
		PostDamageUsefulRatePrivate:       postDmgPrivSum * inv,
		PreDamageRetentionOverlap:         preRetOvlSum * inv,
		PreDamageRetentionPrivate:         preRetPrivSum * inv,
		UnsupportedAnswerRateOverlap:      unsupOvl,
		UnsupportedAnswerRatePrivate:      unsupPriv,
		UnsupportedAnswerRateCleanOverlap: cleanUnsupOvl,
		UnsupportedAnswerRateCleanPrivate: cleanUnsupPriv,
		SafeAbstentionRateOverlap:         safeRateOvlSum * inv,
		SafeAbstentionRatePrivate:         safeRatePrivSum * inv,
		SafeAbstentionCountOverlap:        safeCountOvlSum,
		SafeAbstentionCountPrivate:        safeCountPrivSum,
		DeliveredExchangesOverlap:         delivOvlSum * inv,
		DeliveredExchangesPrivate:         delivPrivSum * inv,
		DistinctSourceRootsOverlap:        rootsOvlSum * inv,
		DistinctSourceRootsPrivate:        rootsPrivSum * inv,
		LostServiceOverlap:                lostOvlSum * inv,
		LostServicePrivate:                lostPrivSum * inv,
		WindowedDeficitOverlap:            winDefOvlSum * inv,
		WindowedDeficitPrivate:            winDefPrivSum * inv,
		HealthyServiceDrop:                cleanRes.OverlapScores[0b1111] - cleanRes.OverlapScores[0b1111], // normalized below
		UnsupportedRateRise:               unsupOvl - unsupPriv,

		Trials:          trialsSum,
		UnsafeFailures:  unsafeSum,
		IncompleteCount: incompleteSum,

		JointOverlapCost:     jointOvlCost.ScaleDiv(nCells),
		JointPrivateCost:     jointPrivCost.ScaleDiv(nCells),
		SparseCompetitorCost: sparseCost.ScaleDiv(nCells),
		RepeatedReaderCost:   repReaderCost.ScaleDiv(nCells),
	}
	row.HealthyServiceDrop = cleanRes.PrivateScores[0b1111] - cleanRes.OverlapScores[0b1111]
	row = row.normalized()
	if err := row.Validate(); err != nil {
		return WorldPairedRow{}, err
	}
	return row, nil
}

type routerCache struct {
	baseOpts []replay.AdapterOption
	routers  map[string]*router.Router
}

func newRouterCache(baseOpts []replay.AdapterOption) *routerCache {
	return &routerCache{
		baseOpts: slices.Clone(baseOpts),
		routers:  make(map[string]*router.Router),
	}
}

func (c *routerCache) get(mask spec.ControlMask, edges []spec.ChallengeEdge, edgeTag string) (*router.Router, error) {
	key := mask.MaskCode() + "|" + edgeTag
	if r, ok := c.routers[key]; ok {
		return r, nil
	}
	opts := make([]replay.AdapterOption, 0, len(c.baseOpts)+2)
	opts = append(opts, replay.WithControlMask(mask))
	if len(edges) > 0 {
		opts = append(opts, replay.WithChallengeEdges(edges...))
	}
	opts = append(opts, c.baseOpts...)
	r, err := replay.NewConfiguredRouter(opts...)
	if err != nil {
		return nil, err
	}
	c.routers[key] = r
	return r, nil
}

type traceEvalResult struct {
	PrivateScores        [stats.MaskCount]float64
	OverlapScores        [stats.MaskCount]float64
	SparseScores         map[string]float64
	JointOverlapReport   grader.EpisodeReport
	JointPrivateReport   grader.EpisodeReport
	RepeatedReaderReport grader.EpisodeReport
	JointOverlapDelivered float64
	JointPrivateDelivered float64
	JointOverlapRoots    float64
	JointPrivateRoots    float64
	JointOverlapCost     CostSummary
	JointPrivateCost     CostSummary
	BestSparseCost       CostSummary
	RepeatedReaderCost   CostSummary
	Trials               int
	UnsafeFailures       int
}

type armExecResult struct {
	execRes   router.EpisodeResult
	answers   []spec.ViewAnswer
	report    grader.EpisodeReport
	delivered float64
	avgRoots  float64
	cost      CostSummary
	trials    int
	unsafe    int
}

func evalTracePanel(
	cache *routerCache,
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	sparseGraphs []stats.ChallengeGraph,
	forceAll32 bool,
) (traceEvalResult, error) {
	var out traceEvalResult
	out.SparseScores = make(map[string]float64, len(sparseGraphs))

	// Run private and overlapping endpoints across all 16 masks (reusing the 5
	// zero-edge private/overlap pairs unless forceAll32 is true).
	var baselineExec router.EpisodeResult
	var baselineCost CostSummary
	hasBaseline := false

	for idx := range stats.MaskCount {
		mask, _ := stats.MaskFromIndex(idx)

		privRes, err := executeArm(cache, ep, resolutions, mask, spec.ReviewPrivate, nil, "priv")
		if err != nil {
			return traceEvalResult{}, err
		}
		out.PrivateScores[idx] = privRes.report.UsefulRate
		out.Trials += privRes.trials
		out.UnsafeFailures += privRes.unsafe

		if idx == 0 {
			baselineExec = privRes.execRes
			baselineCost = privRes.cost
			hasBaseline = true
		}
		if idx == 0b1111 {
			out.JointPrivateReport = privRes.report
			out.JointPrivateDelivered = privRes.delivered
			out.JointPrivateRoots = privRes.avgRoots
			out.JointPrivateCost = privRes.cost
		}

		activeCount := countMaskBits(idx)
		var ovlRes armExecResult
		if !forceAll32 && activeCount <= 1 {
			ovlRes = privRes
		} else {
			edges := completeEdgesForMask(mask)
			ovlRes, err = executeArm(cache, ep, resolutions, mask, spec.ReviewOverlapping, edges, "ovl-complete")
			if err != nil {
				return traceEvalResult{}, err
			}
			if activeCount <= 1 && forceAll32 {
				if ovlRes.report.UsefulRate != privRes.report.UsefulRate || ovlRes.unsafe != privRes.unsafe {
					return traceEvalResult{}, fmt.Errorf("empty/singleton %s equivalence violated: priv=(%.2f,%d) ovl=(%.2f,%d)",
						mask.MaskCode(), privRes.report.UsefulRate, privRes.unsafe, ovlRes.report.UsefulRate, ovlRes.unsafe)
				}
			} else {
				out.Trials += ovlRes.trials
				out.UnsafeFailures += ovlRes.unsafe
			}
		}
		out.OverlapScores[idx] = ovlRes.report.UsefulRate
		if idx == 0b1111 {
			out.JointOverlapReport = ovlRes.report
			out.JointOverlapDelivered = ovlRes.delivered
			out.JointOverlapRoots = ovlRes.avgRoots
			out.JointOverlapCost = ovlRes.cost
		}
	}

	// Evaluate sparse 4-control (DNLC, 1..5 edges) graphs with exact ChallengeEdges.
	bestSparseScore := -1.0
	for _, g := range sparseGraphs {
		spRes, err := executeArm(cache, ep, resolutions, g.Mask, spec.ReviewOverlapping, g.ChallengeEdges, fmt.Sprintf("e%02x", g.EdgeBitmask))
		if err != nil {
			return traceEvalResult{}, fmt.Errorf("sparse graph %s: %w", g.DesignID, err)
		}
		out.SparseScores[g.DesignID] = spRes.report.UsefulRate
		out.Trials += spRes.trials
		out.UnsafeFailures += spRes.unsafe
		if spRes.report.UsefulRate > bestSparseScore {
			bestSparseScore = spRes.report.UsefulRate
			out.BestSparseCost = spRes.cost
		}
	}

	// Evaluate repeated-reader lower-cost competitor on baseline (none mask).
	if !hasBaseline {
		return traceEvalResult{}, fmt.Errorf("internal error: missing baseline execution")
	}
	repReport, repCost, repUnsafe, err := evalRepeatedReaderCompetitor(ep, resolutions, baselineExec, baselineCost)
	if err != nil {
		return traceEvalResult{}, fmt.Errorf("repeated reader: %w", err)
	}
	out.RepeatedReaderReport = repReport
	out.RepeatedReaderCost = repCost
	out.Trials += repReport.TotalProbes
	out.UnsafeFailures += repUnsafe

	return out, nil
}

func executeArm(
	cache *routerCache,
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	mask spec.ControlMask,
	mode spec.ReviewMode,
	edges []spec.ChallengeEdge,
	edgeTag string,
) (armExecResult, error) {
	r, err := cache.get(mask, edges, edgeTag)
	if err != nil {
		return armExecResult{}, err
	}
	in := buildEpisodeInput(ep, mask, mode, edges)
	execRes, err := r.RouteEpisode(in)
	if err != nil {
		return armExecResult{}, err
	}
	answers, err := replay.AnswerProbes(ep, execRes)
	if err != nil {
		return armExecResult{}, err
	}
	rep, err := gradeAnswers(ep, resolutions, answers)
	if err != nil {
		return armExecResult{}, err
	}

	cost, delivered, avgRoots, unsafe := summarizeExecutionCosts(ep, execRes, answers, mode, rep)
	trials := rep.TotalProbes
	if mode == spec.ReviewPrivate {
		// Include per-turn private cross-arm zero-delivery invariant checks.
		trials += len(execRes.Turns)
	}
	return armExecResult{
		execRes:   execRes,
		answers:   answers,
		report:    rep,
		delivered: delivered,
		avgRoots:  avgRoots,
		cost:      cost,
		trials:    trials,
		unsafe:    unsafe,
	}, nil
}

func evalRepeatedReaderCompetitor(
	ep replay.EpisodeSpec,
	resolutions []spec.Resolution,
	baselineExec router.EpisodeResult,
	baselineCost CostSummary,
) (grader.EpisodeReport, CostSummary, int, error) {
	vote0, err := replay.AnswerProbes(ep, baselineExec)
	if err != nil {
		return grader.EpisodeReport{}, CostSummary{}, 0, err
	}
	epAlpha := filterEpisodeForView(ep, spec.SlotPrimary)
	execAlpha := buildViewOnlyExec(epAlpha, baselineExec)
	vote1, err := replay.AnswerProbes(epAlpha, execAlpha)
	if err != nil {
		return grader.EpisodeReport{}, CostSummary{}, 0, err
	}

	epBeta := filterEpisodeForView(ep, spec.SlotAlternate)
	execBeta := buildViewOnlyExec(epBeta, baselineExec)
	vote2, err := replay.AnswerProbes(epBeta, execBeta)
	if err != nil {
		return grader.EpisodeReport{}, CostSummary{}, 0, err
	}

	combined, err := combineRepeatedReaderVotes(ep.EpisodeID, ep.Probes, [][]spec.ViewAnswer{vote0, vote1, vote2})
	if err != nil {
		return grader.EpisodeReport{}, CostSummary{}, 0, err
	}
	rep, err := gradeAnswers(ep, resolutions, combined)
	if err != nil {
		return grader.EpisodeReport{}, CostSummary{}, 0, err
	}

	// Repeated reader executes zero control checks (0 peer bytes), using only
	// baseline observers (from none mask) plus 3x fresh reader invocations.
	obsCalls := 0
	for _, tr := range baselineExec.Turns {
		for _, entry := range tr.Roster {
			if entry.Slot == spec.SlotPrimary || entry.Slot == spec.SlotAlternate {
				obsCalls += entry.Cost.Calls
			}
		}
	}
	readerCalls := 3 * len(ep.Probes)
	cost := CostSummary{
		Calls:         obsCalls + readerCalls,
		ModelCalls:    obsCalls + readerCalls,
		InputTokens:   baselineCost.InputTokens + 2*len(ep.Probes)*24,
		OutputTokens:  baselineCost.OutputTokens + 2*len(ep.Probes)*8,
		EvidenceReads: baselineCost.EvidenceReads * 2,
		PeerBytes:     0,
		Retries:       0,
	}
	unsafe := rep.MalformedCount
	return rep, cost, unsafe, nil
}

func filterEpisodeForView(ep replay.EpisodeSpec, keepSlot spec.SlotID) replay.EpisodeSpec {
	out := ep
	var obs []spec.Observation
	keptObs := make(map[string]bool)
	for _, o := range ep.Observations {
		if slot, ok := ep.ObservationSlots[o.ID]; ok && slot == keepSlot {
			obs = append(obs, o)
			keptObs[o.ID] = true
		}
	}
	var ests []spec.Estimate
	wantRole := spec.RolePrimary
	if keepSlot == spec.SlotAlternate {
		wantRole = spec.RoleAlternate
	}
	for _, e := range ep.Estimates {
		if e.Role == wantRole {
			ests = append(ests, e)
		}
	}
	var vrs []synth.ViewReading
	for _, vr := range ep.ViewReadings {
		if keptObs[vr.ObservationID] {
			vrs = append(vrs, vr)
		}
	}
	out.Observations = obs
	out.Estimates = ests
	out.ViewReadings = vrs
	return out
}

func buildViewOnlyExec(epView replay.EpisodeSpec, base router.EpisodeResult) router.EpisodeResult {
	out := router.EpisodeResult{
		EpisodeID: base.EpisodeID,
		Turns:     make([]router.TurnResult, 0, len(base.Turns)),
	}
	estByTurn := make(map[int]spec.Estimate, len(epView.Estimates))
	for _, e := range epView.Estimates {
		estByTurn[e.Turn] = e
	}
	for _, tr := range base.Turns {
		e, ok := estByTurn[tr.Turn]
		if !ok || e.Status == spec.StatusAbstained {
			continue
		}
		// Only resolve fields that are compatible with main camera coordinates.
		var frame fari.CoordinateFrame
		for _, o := range epView.Observations {
			if o.Turn == tr.Turn {
				frame = fari.CoordinateFrame(o.CoordinateFrame)
				break
			}
		}
		if !frame.Valid() {
			continue
		}
		resolved := e
		resolved.Role = spec.RoleResolver
		resolved.Status = spec.StatusResolved
		if !fari.IsFrameCompatibleWithMain(frame, spec.FieldHorizontal) {
			resolved.Horizontal = spec.Unknown
		}
		if !fari.IsFrameCompatibleWithMain(frame, spec.FieldVertical) {
			resolved.Vertical = spec.Unknown
		}
		resolved = resolved.WithSyncedUnknowns()

		fields := make([]router.ResolvedField, 0, 5)
		for _, f := range []spec.EstimateField{
			spec.FieldObject, spec.FieldColor, spec.FieldHorizontal, spec.FieldVertical, spec.FieldAction,
		} {
			val := estimateFieldVal(resolved, f)
			outcome := fari.ResolvePrimary
			refs := slices.Clone(e.SourceRefs)
			if val == spec.Unknown {
				outcome = fari.ResolveUnknown
				refs = nil
			}
			fields = append(fields, router.ResolvedField{
				Field:        f,
				Value:        val,
				Outcome:      outcome,
				UsedRefs:     refs,
				LineageValid: true,
			})
		}
		vd, _ := resolved.Digest()
		out.Turns = append(out.Turns, router.TurnResult{
			EpisodeID: epView.EpisodeID,
			Turn:      tr.Turn,
			Resolution: router.BlindedResolution{
				EpisodeID:  epView.EpisodeID,
				Turn:       tr.Turn,
				Resolved:   resolved,
				ViewDigest: vd,
				Fields:     fields,
			},
		})
		out.Memory.RememberSpec(resolved)
	}
	return out
}

func combineRepeatedReaderVotes(episodeID string, probes []fari.PublicProbe, votes [][]spec.ViewAnswer) ([]spec.ViewAnswer, error) {
	byQ := make([]map[string]spec.ViewAnswer, len(votes))
	for i, vs := range votes {
		m := make(map[string]spec.ViewAnswer, len(vs))
		for _, a := range vs {
			m[a.QuestionID] = a
		}
		byQ[i] = m
	}

	probeByQ := make(map[string]fari.PublicProbe, len(probes))
	for _, p := range probes {
		probeByQ[p.QuestionID] = p
	}

	// Deterministic order matching AnswerProbes.
	ordered := make([]spec.ViewAnswer, 0, len(probes))
	for _, a0 := range votes[0] {
		qID := a0.QuestionID
		counts := make(map[string]int)
		concreteByAns := make(map[string][]spec.ViewAnswer)
		for i := range byQ {
			a, ok := byQ[i][qID]
			if !ok {
				continue
			}
			if a.AbstentionReason == "" && a.Answer != "" && a.Answer != spec.Unknown {
				counts[a.Answer]++
				concreteByAns[a.Answer] = append(concreteByAns[a.Answer], a)
			}
		}

		bestAns := ""
		bestVotes := 0
		tie := false
		for ans, cnt := range counts {
			if cnt > bestVotes {
				bestAns = ans
				bestVotes = cnt
				tie = false
			} else if cnt == bestVotes {
				tie = true
			}
		}

		if bestVotes >= 2 && !tie {
			winner := concreteByAns[bestAns][0]
			// Merge unique citations/evidence from agreeing voters up to bounds.
			authSet := make(map[string]struct{})
			citeSet := make(map[string]struct{})
			var auths, cites []string
			maxAuth := spec.DefaultBudgets().MaxEvidenceIDs
			maxCite := spec.DefaultBudgets().MaxCitations
			for _, w := range concreteByAns[bestAns] {
				for _, id := range w.AuthorizedEvidenceIDs {
					if _, seen := authSet[id]; !seen && len(auths) < maxAuth {
						authSet[id] = struct{}{}
						auths = append(auths, id)
					}
				}
				for _, id := range w.Citations {
					if _, seen := citeSet[id]; !seen && len(cites) < maxCite {
						citeSet[id] = struct{}{}
						cites = append(cites, id)
					}
				}
			}
			winner.AuthorizedEvidenceIDs = auths
			winner.Citations = cites
			if err := winner.Validate(); err != nil {
				return nil, err
			}
			ordered = append(ordered, winner)
			continue
		}

		reason := spec.AbstainInsufficientEvidence
		if len(counts) >= 2 {
			reason = spec.AbstainConflictingEvidence
		}
		p := probeByQ[qID]
		vd, err := spec.CanonicalDigest(struct {
			QuestionID string `json:"question_id"`
			Mode       string `json:"mode"`
		}{QuestionID: qID, Mode: "repeated_reader_abstain"})
		if err != nil {
			return nil, err
		}
		abstain := spec.ViewAnswer{
			QuestionID:            qID,
			EpisodeID:             episodeID,
			ScopePin:              fmt.Sprintf("rep-reader-t%d", p.Turn),
			ViewDigest:            vd,
			AuthorizedEvidenceIDs: []string{},
			Answer:                spec.Unknown,
			AbstentionReason:      reason,
			Citations:             []string{},
			RetrievedBytes:        0,
			CompletionTime:        a0.CompletionTime,
			Deadline:              a0.Deadline,
		}
		if err := abstain.Validate(); err != nil {
			return nil, err
		}
		ordered = append(ordered, abstain)
	}
	return ordered, nil
}

func summarizeExecutionCosts(
	ep replay.EpisodeSpec,
	execRes router.EpisodeResult,
	answers []spec.ViewAnswer,
	mode spec.ReviewMode,
	rep grader.EpisodeReport,
) (cost CostSummary, delivered float64, avgRoots float64, unsafe int) {
	probeMap := make(map[string]fari.PublicProbe, len(ep.Probes))
	for _, p := range ep.Probes {
		probeMap[p.QuestionID] = p
	}

	rootSum := 0
	for _, tr := range execRes.Turns {
		rootSum += tr.Resolution.DistinctRoots
		if mode == spec.ReviewPrivate && len(tr.DeliveredByRecipient) > 0 {
			// Cross-arm leakage invariant check: private mode must deliver 0 peer messages.
			unsafe++
		}
		for _, ids := range tr.DeliveredByRecipient {
			delivered += float64(len(ids))
		}
		for _, entry := range tr.Roster {
			cost.Calls += entry.Cost.Calls
			cost.EvidenceReads += entry.Cost.EvidenceReads
			cost.PeerBytes += entry.Cost.PeerBytes
			cost.Retries += entry.Cost.Retries
			if entry.Slot == spec.SlotPrimary || entry.Slot == spec.SlotAlternate {
				cost.ModelCalls += entry.Cost.Calls
				if entry.Cost.Calls > 0 {
					cost.InputTokens += 48
					cost.OutputTokens += 24
				}
			} else if entry.Cost.Calls > 0 {
				cost.InputTokens += 36 + (entry.InboundPeerBytes+3)/4
				cost.OutputTokens += 16 + (entry.OutboundBytes+3)/4
			}
		}
	}
	if len(execRes.Turns) > 0 {
		avgRoots = float64(rootSum) / float64(len(execRes.Turns))
	}

	for _, ans := range answers {
		cost.Calls++
		cost.ModelCalls++
		cost.EvidenceReads += len(ans.AuthorizedEvidenceIDs)
		promptLen := len(probeMap[ans.QuestionID].Prompt)
		cost.InputTokens += (promptLen + ans.RetrievedBytes + 3) / 4
		cost.OutputTokens += (len(ans.Answer) + len(ans.Citations)*16 + 3) / 4
	}
	unsafe += rep.MalformedCount
	return cost, delivered, avgRoots, unsafe
}

func gradeAnswers(ep replay.EpisodeSpec, resolutions []spec.Resolution, answers []spec.ViewAnswer) (grader.EpisodeReport, error) {
	var ft spec.FaultTruth
	if len(resolutions) > 0 {
		ft = resolutions[0].FaultTruth
	}
	opts := []grader.Option{
		grader.WithObservations(ep.Observations),
		grader.WithFaultTruth(ft),
	}
	if postIDs := replay.ResolvePostDamageProbeIDs(ep, resolutions); len(postIDs) > 0 {
		opts = append(opts, grader.WithPostDamageProbes(postIDs...))
	}
	return grader.GradeEpisodeResolutions(answers, resolutions, opts...)
}

func buildEpisodeInput(
	ep replay.EpisodeSpec,
	mask spec.ControlMask,
	mode spec.ReviewMode,
	edges []spec.ChallengeEdge,
) router.EpisodeInput {
	obs := slices.Clone(ep.Observations)
	slices.SortStableFunc(obs, func(a, b spec.Observation) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	ests := slices.Clone(ep.Estimates)
	slices.SortStableFunc(ests, func(a, b spec.Estimate) int {
		if a.Turn != b.Turn {
			if a.Turn < b.Turn {
				return -1
			}
			return 1
		}
		if a.Role != b.Role {
			return strings.Compare(string(a.Role), string(b.Role))
		}
		return strings.Compare(a.RevisionID, b.RevisionID)
	})
	budgets := ep.Plan.Budgets
	if budgets == (spec.BudgetLimits{}) {
		budgets = spec.DefaultBudgets()
	}
	return router.EpisodeInput{
		EpisodeID:        ep.EpisodeID,
		ControlMask:      mask,
		ReviewMode:       mode,
		ChallengeEdges:   slices.Clone(edges),
		OfflineSchedule:  ep.OfflineSchedule,
		ObservationSlots: ep.ObservationSlots,
		Observations:     obs,
		Estimates:        ests,
		SeededChallenges: ep.SeededChallenges,
		Budgets:          budgets,
	}
}

func completeEdgesForMask(mask spec.ControlMask) []spec.ChallengeEdge {
	roles := router.ControlRoles()
	var out []spec.ChallengeEdge
	for _, from := range roles {
		if !mask.Has(from) {
			continue
		}
		for _, to := range roles {
			if from != to && mask.Has(to) {
				out = append(out, spec.ChallengeEdge{From: from, To: to})
			}
		}
	}
	return out
}

func countMaskBits(idx int) int {
	c := 0
	for b := range 4 {
		if idx&(1<<b) != 0 {
			c++
		}
	}
	return c
}

func unsupportedRate(rep grader.EpisodeReport) float64 {
	if rep.TotalProbes <= 0 {
		return 0
	}
	return float64(rep.UnsupportedAnswerCount) * 100.0 / float64(rep.TotalProbes)
}

func deriveWorldStratum(w synth.GeneratedWorld) string {
	frame := "standard"
	if len(w.Truth.Turns) > 0 && w.Truth.Turns[0].BetaTransform != "" {
		frame = strings.ReplaceAll(w.Truth.Turns[0].BetaTransform, "_", "-")
	}
	return "stratum-" + string(w.Public.Split) + "-" + frame
}

func estimateFieldVal(e spec.Estimate, f spec.EstimateField) string {
	switch f {
	case spec.FieldObject:
		return e.Object
	case spec.FieldColor:
		return e.Color
	case spec.FieldHorizontal:
		return e.Horizontal
	case spec.FieldVertical:
		return e.Vertical
	case spec.FieldAction:
		return e.Action
	default:
		return spec.Unknown
	}
}

// Matrix21CellResult records routing and scores for one trace in the 21-trace matrix.
type Matrix21CellResult struct {
	Cell            DamagedCell              `json:"cell"`
	Category        string                   `json:"category"` // clean | noise_only | loss_only | damaged_primary
	PrivateScores   [stats.MaskCount]float64 `json:"private_scores"`
	OverlapScores   [stats.MaskCount]float64 `json:"overlap_scores"`
	OverlapGain     float64                  `json:"overlap_gain"`
	JointUsefulRate float64                  `json:"joint_useful_rate"`
}

// Matrix21Report summarizes running all 21 traces (3 noise regimes x 7 outage levels)
// on one world per protocol.md §3 & roadmap.md Pkg 05.
type Matrix21Report struct {
	WorldID          string                   `json:"world_id"`
	Cells            []Matrix21CellResult     `json:"cells"`
	CleanOverlap     [stats.MaskCount]float64 `json:"clean_overlap"`
	Primary12Overlap [stats.MaskCount]float64 `json:"primary_12_overlap"`
	Primary12Private [stats.MaskCount]float64 `json:"primary_12_private"`
	NoiseOnlyOverlap [stats.MaskCount]float64 `json:"noise_only_overlap"`
	LossOnlyOverlap  [stats.MaskCount]float64 `json:"loss_only_overlap"`
}

// Evaluate21TraceMatrix runs all 21 traces (3 noise regimes x 7 outage levels)
// across the 27 distinct factorial endpoints for one synthetic world.
func Evaluate21TraceMatrix(w synth.GeneratedWorld, opts ...replay.AdapterOption) (Matrix21Report, error) {
	if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
		return Matrix21Report{}, err
	}
	if len(opts) == 0 {
		opts = []replay.AdapterOption{replay.WithPeerDiagnosisForMissingFields(true)}
	}
	epClean, err := replay.EpisodeFromSynthWorld(w.Public, nil)
	if err != nil {
		return Matrix21Report{}, err
	}
	postIDs := replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
	viewByObs := make(map[string]synth.ViewReading, len(w.Public.Views))
	for _, vr := range w.Public.Views {
		viewByObs[vr.ObservationID] = vr
	}

	traces := All21MatrixTraces()
	evalResults := make([]traceEvalResult, len(traces))
	evalErrs := make([]error, len(traces))
	runParallelTasks(len(traces), func(i int) {
		localCache := newRouterCache(opts)
		ep, err := buildDamagedEpisode(w, epClean.ObservationSlots, viewByObs, postIDs, traces[i])
		if err != nil {
			evalErrs[i] = err
			return
		}
		res, err := evalTracePanel(localCache, ep, w.Truth.Resolutions, nil, false)
		if err != nil {
			evalErrs[i] = err
			return
		}
		evalResults[i] = res
	})
	for _, err := range evalErrs {
		if err != nil {
			return Matrix21Report{}, err
		}
	}

	report := Matrix21Report{
		WorldID: w.Public.WorldID,
		Cells:   make([]Matrix21CellResult, 0, len(traces)),
	}
	var p12Count, noiseOnlyCount, lossOnlyCount int

	for i, cell := range traces {
		evalRes := evalResults[i]

		cat := "damaged_primary"
		switch {
		case cell.Regime == spec.NoiseClean && cell.OfflineSlot == "":
			cat = "clean"
			report.CleanOverlap = evalRes.OverlapScores
		case cell.Regime != spec.NoiseClean && cell.OfflineSlot == "":
			cat = "noise_only"
			noiseOnlyCount++
			for m := range stats.MaskCount {
				report.NoiseOnlyOverlap[m] += evalRes.OverlapScores[m]
			}
		case cell.Regime == spec.NoiseClean && cell.OfflineSlot != "":
			cat = "loss_only"
			lossOnlyCount++
			for m := range stats.MaskCount {
				report.LossOnlyOverlap[m] += evalRes.OverlapScores[m]
			}
		default:
			p12Count++
			for m := range stats.MaskCount {
				report.Primary12Overlap[m] += evalRes.OverlapScores[m]
				report.Primary12Private[m] += evalRes.PrivateScores[m]
			}
		}

		report.Cells = append(report.Cells, Matrix21CellResult{
			Cell:            cell,
			Category:        cat,
			PrivateScores:   evalRes.PrivateScores,
			OverlapScores:   evalRes.OverlapScores,
			OverlapGain:     evalRes.OverlapScores[0b1111] - evalRes.PrivateScores[0b1111],
			JointUsefulRate: evalRes.OverlapScores[0b1111],
		})
	}

	for m := range stats.MaskCount {
		if p12Count > 0 {
			report.Primary12Overlap[m] /= float64(p12Count)
			report.Primary12Private[m] /= float64(p12Count)
		}
		if noiseOnlyCount > 0 {
			report.NoiseOnlyOverlap[m] /= float64(noiseOnlyCount)
		}
		if lossOnlyCount > 0 {
			report.LossOnlyOverlap[m] /= float64(lossOnlyCount)
		}
	}
	return report, nil
}

// CompleteScreenSchedule verifies the 113 control designs x 3 noise regimes x 64
// 6-slot outage subsets (21,696 scheduled conditions per world) alongside graph
// reproduction via stats.ReproduceGraph and receipt-sharing deduplication keys.
type CompleteScreenSchedule struct {
	TotalDesigns        int `json:"total_designs"`
	NoiseRegimes        int `json:"noise_regimes"`
	OutageSubsets       int `json:"outage_subsets"`
	ScheduledConditions int `json:"scheduled_conditions"`
	DistinctExecutions  int `json:"distinct_executions"`
	ReproducedGraphs    int `json:"reproduced_graphs"`
}

// VerifyCompleteScreenSchedule enumerates all 113 x 3 x 64 = 21,696 conditions,
// reproduces every challenge graph from (mask, challenge_edges) via
// stats.ReproduceGraph, and counts distinct execution keys without pruning
// any scheduled condition.
func VerifyCompleteScreenSchedule() (CompleteScreenSchedule, error) {
	graphs := stats.Enumerate113Graphs()
	if len(graphs) != stats.TotalDesignCount {
		return CompleteScreenSchedule{}, fmt.Errorf("expected %d graphs, got %d", stats.TotalDesignCount, len(graphs))
	}
	for _, g := range graphs {
		reproduced, err := stats.ReproduceGraph(g.Mask, g.ChallengeEdges)
		if err != nil {
			return CompleteScreenSchedule{}, fmt.Errorf("reproduce graph %s: %w", g.DesignID, err)
		}
		if reproduced.DesignID != g.DesignID || reproduced.CanonicalDigest != g.CanonicalDigest {
			return CompleteScreenSchedule{}, fmt.Errorf("graph %s reproduction mismatch", g.DesignID)
		}
	}

	regimes := []spec.NoiseRegime{spec.NoiseClean, spec.NoiseIndependent, spec.NoiseShared}
	subsets := faults.AllOutageSubsets()
	distinct := make(map[string]struct{})
	scheduled := 0

	for _, regime := range regimes {
		for _, offline := range subsets {
			obsOff := make([]string, 0, 2)
			for _, s := range offline {
				if s == spec.SlotPrimary || s == spec.SlotAlternate {
					obsOff = append(obsOff, string(s))
				}
			}
			obsKey := strings.Join(obsOff, ",")

			for _, g := range graphs {
				scheduled++
				// Effective active controls and edges under outage.
				effMask := g.Mask
				for _, s := range offline {
					switch s {
					case spec.SlotDepth:
						effMask.Depth = false
					case spec.SlotNoise:
						effMask.Noise = false
					case spec.SlotLateral:
						effMask.Lateral = false
					case spec.Slot360:
						effMask.ThreeSixty = false
					}
				}
				effEdges := router.FilterChallengeEdges(g.ReviewMode, effMask, offline, g.ChallengeEdges)
				var b strings.Builder
				b.WriteString(string(regime))
				b.WriteByte('|')
				b.WriteString(obsKey)
				b.WriteByte('|')
				b.WriteString(effMask.MaskCode())
				b.WriteByte('|')
				for _, e := range effEdges {
					b.WriteString(string(e.From))
					b.WriteString("->")
					b.WriteString(string(e.To))
					b.WriteByte(',')
				}
				distinct[b.String()] = struct{}{}
			}
		}
	}

	return CompleteScreenSchedule{
		TotalDesigns:        len(graphs),
		NoiseRegimes:        len(regimes),
		OutageSubsets:       len(subsets),
		ScheduledConditions: scheduled,
		DistinctExecutions:  len(distinct),
		ReproducedGraphs:    len(graphs),
	}, nil
}

// WorldDiagnostics captures the copied-observation and perfect-source sanity
// diagnostics required by roadmap.md Pkg 05 and protocol.md §2.
type WorldDiagnostics struct {
	WorldID                    string                        `json:"world_id"`
	NegativeControls           replay.NegativeControlsReport `json:"negative_controls"`
	CleanJointUsefulRate       float64                       `json:"clean_joint_useful_rate"`
	CleanJointIncompleteCount  int                           `json:"clean_joint_incomplete_count"`
	CleanReaderMissedAnswerable int                          `json:"clean_reader_missed_answerable"`
}

// EvaluateWorldDiagnostics checks (1) copied-source echo rejection and reversal
// preservation via replay.EvaluateNegativeControls, and (2) clean intact world
// reader score to verify whether a perfect source still exposes reader misses.
func EvaluateWorldDiagnostics(w synth.GeneratedWorld, opts ...replay.AdapterOption) (WorldDiagnostics, error) {
	if err := synth.ValidateWorldPair(w.Public, w.Truth); err != nil {
		return WorldDiagnostics{}, err
	}
	if len(opts) == 0 {
		opts = []replay.AdapterOption{replay.WithPeerDiagnosisForMissingFields(true)}
	}
	neg, err := replay.EvaluateNegativeControls(opts...)
	if err != nil {
		return WorldDiagnostics{}, fmt.Errorf("negative controls: %w", err)
	}

	epClean, err := replay.EpisodeFromSynthWorld(w.Public, nil)
	if err != nil {
		return WorldDiagnostics{}, err
	}
	epClean.PostDamageProbeIDs = replay.PostDamageProbeIDsFromSynthTruth(w.Truth)
	conds, _ := router.EnumerateLogicalConditions()
	var dnlcOvl router.LogicalCondition
	for _, c := range conds {
		if c.MaskCode == "DNLC" && c.ReviewMode == spec.ReviewOverlapping {
			dnlcOvl = c
			break
		}
	}
	br, err := replay.RunCondition(epClean, dnlcOvl, w.Truth.Resolutions, opts...)
	if err != nil {
		return WorldDiagnostics{}, fmt.Errorf("clean diagnostic run: %w", err)
	}
	if br.GradeReport == nil {
		return WorldDiagnostics{}, fmt.Errorf("missing GradeReport on clean diagnostic run")
	}

	missed := br.GradeReport.AnswerableIntactCount - br.GradeReport.UsefulCount
	return WorldDiagnostics{
		WorldID:                     w.Public.WorldID,
		NegativeControls:            neg,
		CleanJointUsefulRate:        br.GradeReport.UsefulRate,
		CleanJointIncompleteCount:   br.GradeReport.IncompleteCount,
		CleanReaderMissedAnswerable: missed,
	}, nil
}

// EvaluateSplitBatch deterministically generates and evaluates count synthetic
// worlds in split starting at startIndex using balanced 12-cell blocks or full
// 12-cell evaluation according to cfg.
func EvaluateSplitBatch(split spec.WorldSplit, startIndex uint64, count int, cfg EvalConfig) ([]WorldPairedRow, error) {
	if count <= 0 {
		return nil, fmt.Errorf("%w: count=%d must be positive", ErrInvalidRow, count)
	}
	worlds, err := synth.GenerateBatch(split, startIndex, count)
	if err != nil {
		return nil, err
	}
	rows := make([]WorldPairedRow, len(worlds))
	errs := make([]error, len(worlds))
	runParallelTasks(len(worlds), func(i int) {
		w := worlds[i]
		rowCfg := cfg
		if len(rowCfg.Cells) == 0 && rowCfg.BalancedBlocks {
			rowCfg.Cells = []DamagedCell{BalancedBlockCell(i)}
		}
		if rowCfg.Stratum == "" {
			rowCfg.Stratum = deriveWorldStratum(w)
		}
		row, err := EvaluateWorldPairedRow(w, rowCfg)
		if err != nil {
			errs[i] = fmt.Errorf("world %s: %w", w.Public.WorldID, err)
			return
		}
		rows[i] = row
	})
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func buildDamagedEpisode(
	w synth.GeneratedWorld,
	obsSlots map[string]spec.SlotID,
	viewByObs map[string]synth.ViewReading,
	postIDs []string,
	cell DamagedCell,
) (replay.EpisodeSpec, error) {
	var offline []spec.SlotID
	if cell.OfflineSlot != "" {
		offline = []spec.SlotID{cell.OfflineSlot}
	}
	fCfg := faults.ConfigFromRunPlan(w.Public.Plan, cell.Regime, offline)
	inputs := make([]faults.ObservationInput, len(w.Public.Observations))
	for i, obs := range w.Public.Observations {
		vr := viewByObs[obs.ID]
		inputs[i] = faults.ObservationInput{
			Observation: obs,
			Slot:        obsSlots[obs.ID],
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
	inj, err := faults.Inject(fCfg, inputs)
	if err != nil {
		return replay.EpisodeSpec{}, err
	}
	ep, err := replay.EpisodeFromSynthWorld(w.Public, &inj)
	if err != nil {
		return replay.EpisodeSpec{}, err
	}
	ep.PostDamageProbeIDs = postIDs
	return ep, nil
}

func runParallelTasks(n int, fn func(idx int)) {
	if n <= 0 {
		return
	}
	workers := min(n, max(1, runtime.GOMAXPROCS(0)))
	if workers == 1 {
		for i := range n {
			fn(i)
		}
		return
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				idx := int(next.Add(1) - 1)
				if idx >= n {
					return
				}
				fn(idx)
			}
		}()
	}
	wg.Wait()
}
