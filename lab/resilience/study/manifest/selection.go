package manifest

import (
	"cmp"
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

// SelectionConfig configures Selection-Split competitor freezing.
type SelectionConfig struct {
	StratumWeights map[string]float64 `json:"stratum_weights,omitempty"`
	MaxRetries     int                `json:"max_retries"`
}

// SelectedArm identifies a frozen factorial arm (strongest proper subset or
// best private arm) selected strictly from SplitSelection.
type SelectedArm struct {
	MaskIndex           int              `json:"mask_index"`
	Mask                spec.ControlMask `json:"mask"`
	MaskCode            string           `json:"mask_code"`
	ActiveCount         int              `json:"active_count"`
	ReviewMode          spec.ReviewMode  `json:"review_mode"`
	SelectionScore      float64          `json:"selection_score"`
	SelectionCleanScore float64          `json:"selection_clean_score"`
}

// Validate checks internal validity of SelectedArm.
func (a SelectedArm) Validate() error {
	if a.MaskIndex < 0 || a.MaskIndex >= stats.MaskCount {
		return fmt.Errorf("%w: mask_index %d outside [0..15]", ErrInvalidManifest, a.MaskIndex)
	}
	wantMask, _ := stats.MaskFromIndex(a.MaskIndex)
	if a.Mask != wantMask || a.MaskCode != wantMask.MaskCode() {
		return fmt.Errorf("%w: mask/code %s disagrees with mask_index %d", ErrInvalidManifest, a.MaskCode, a.MaskIndex)
	}
	if a.ActiveCount != bits.OnesCount(uint(a.MaskIndex)) {
		return fmt.Errorf("%w: active_count %d disagrees with mask %s", ErrInvalidManifest, a.ActiveCount, a.MaskCode)
	}
	if !a.ReviewMode.Valid() {
		return fmt.Errorf("%w: invalid review_mode %q", ErrInvalidManifest, a.ReviewMode)
	}
	if err := validatePct("selected_arm.selection_score", a.SelectionScore); err != nil {
		return err
	}
	if err := validatePct("selected_arm.selection_clean_score", a.SelectionCleanScore); err != nil {
		return err
	}
	return nil
}

// SelectedSparseGraph identifies the best sparse 4-control graph (1..5 edges)
// frozen strictly from SplitSelection.
type SelectedSparseGraph struct {
	DesignID        string                 `json:"design_id"`
	Mask            spec.ControlMask       `json:"mask"`
	MaskCode        string                 `json:"mask_code"`
	ActiveCount     int                    `json:"active_count"`
	EdgeCount       int                    `json:"edge_count"`
	EdgeBitmask     uint8                  `json:"edge_bitmask"`
	UndirectedEdges []stats.UndirectedEdge `json:"undirected_edges"`
	ChallengeEdges  []spec.ChallengeEdge   `json:"challenge_edges"`
	CanonicalDigest string                 `json:"canonical_digest"`
	SelectionScore  float64                `json:"selection_score"`
}

// Validate verifies that g is a genuine 4-control sparse graph with 1..5
// undirected edges reproducible from (Mask, ChallengeEdges).
func (g SelectedSparseGraph) Validate() error {
	if g.ActiveCount != 4 || g.Mask != (spec.ControlMask{Depth: true, Noise: true, Lateral: true, ThreeSixty: true}) || g.MaskCode != "DNLC" {
		return fmt.Errorf("%w: sparse competitor %q must be a 4-control DNLC graph", ErrInvalidManifest, g.DesignID)
	}
	if g.EdgeCount < 1 || g.EdgeCount > 5 {
		return fmt.Errorf("%w: sparse competitor %q edge_count %d outside [1..5]", ErrInvalidManifest, g.DesignID, g.EdgeCount)
	}
	reproduced, err := stats.ReproduceGraph(g.Mask, g.ChallengeEdges)
	if err != nil {
		return fmt.Errorf("%w: reproduce sparse graph %q: %v", ErrInvalidManifest, g.DesignID, err)
	}
	if reproduced.DesignID != g.DesignID || reproduced.EdgeCount != g.EdgeCount ||
		reproduced.EdgeBitmask != g.EdgeBitmask || reproduced.CanonicalDigest != g.CanonicalDigest {
		return fmt.Errorf("%w: sparse competitor %q does not match canonical reproduction %q", ErrInvalidManifest, g.DesignID, reproduced.DesignID)
	}
	return validatePct("selected_sparse_graph.selection_score", g.SelectionScore)
}

// SelectedSimpleCompetitor identifies the lower-cost equal-budget simple
// competitor (such as repeated_reader) frozen strictly from SplitSelection.
type SelectedSimpleCompetitor struct {
	Name                 string      `json:"name"`
	Description          string      `json:"description,omitempty"`
	SelectionScore       float64     `json:"selection_score"`
	SelectionCleanScore  float64     `json:"selection_clean_score"`
	MeanCost             CostSummary `json:"mean_cost"`
	JointOverlapMeanCost CostSummary `json:"joint_overlap_mean_cost"`
	LowerCostVerified    bool        `json:"lower_cost_verified"`
	EqualBudgetVerified  bool        `json:"equal_budget_verified"`
}

// Validate checks fields, cost bounds, and verification flags on c.
func (c SelectedSimpleCompetitor) Validate() error {
	if !spec.IsValidID(c.Name) {
		return fmt.Errorf("%w: invalid simple competitor name %q", ErrInvalidManifest, c.Name)
	}
	if err := validatePct("simple_competitor.selection_score", c.SelectionScore); err != nil {
		return err
	}
	if err := validatePct("simple_competitor.selection_clean_score", c.SelectionCleanScore); err != nil {
		return err
	}
	if err := c.MeanCost.Validate(); err != nil {
		return err
	}
	if err := c.JointOverlapMeanCost.Validate(); err != nil {
		return err
	}
	if !c.LowerCostVerified || !c.EqualBudgetVerified {
		return fmt.Errorf("%w: simple competitor %q lacks verified lower-cost/equal-budget flags", ErrInvalidManifest, c.Name)
	}
	if !c.MeanCost.IsLowerCostEqualBudget(c.JointOverlapMeanCost) {
		return fmt.Errorf("%w: simple competitor %q cost %+v is not lower-cost equal-budget vs joint overlap %+v",
			ErrInvalidManifest, c.Name, c.MeanCost, c.JointOverlapMeanCost)
	}
	return nil
}

// FrozenCompetitors holds all four competitors frozen strictly from SplitSelection
// before generating or opening any confirmation answers.
type FrozenCompetitors struct {
	SelectionSplit        spec.WorldSplit          `json:"selection_split"`
	SelectionRowCount     int                      `json:"selection_row_count"`
	SelectionWorldIDs     []string                 `json:"selection_world_ids"`
	SelectionRowsDigest   string                   `json:"selection_rows_digest"`
	StrongestProperSubset SelectedArm              `json:"strongest_proper_subset"`
	BestPrivateArm        SelectedArm              `json:"best_private_arm"`
	BestSparseGraph       SelectedSparseGraph      `json:"best_sparse_graph"`
	SimpleCompetitor      SelectedSimpleCompetitor `json:"simple_competitor"`
}

// Validate checks split isolation and all four frozen competitors.
func (f FrozenCompetitors) Validate() error {
	if f.SelectionSplit != spec.SplitSelection {
		return fmt.Errorf("%w: frozen competitors require split %q, got %q", spec.ErrInvalidSplit, spec.SplitSelection, f.SelectionSplit)
	}
	if f.SelectionRowCount <= 0 || len(f.SelectionWorldIDs) == 0 {
		return fmt.Errorf("%w: missing selection world provenance", ErrInvalidManifest)
	}
	if !spec.IsValidSHA256(f.SelectionRowsDigest) {
		return fmt.Errorf("%w: invalid selection_rows_digest", spec.ErrInvalidDigest)
	}
	if err := f.StrongestProperSubset.Validate(); err != nil {
		return fmt.Errorf("strongest_proper_subset: %w", err)
	}
	if f.StrongestProperSubset.ActiveCount > 3 || f.StrongestProperSubset.MaskIndex == 0b1111 {
		return fmt.Errorf("%w: strongest_proper_subset %s has |S|=%d > 3", ErrInvalidManifest, f.StrongestProperSubset.MaskCode, f.StrongestProperSubset.ActiveCount)
	}
	if err := f.BestPrivateArm.Validate(); err != nil {
		return fmt.Errorf("best_private_arm: %w", err)
	}
	if f.BestPrivateArm.ReviewMode != spec.ReviewPrivate {
		return fmt.Errorf("%w: best_private_arm review_mode %q != %q", ErrInvalidManifest, f.BestPrivateArm.ReviewMode, spec.ReviewPrivate)
	}
	if err := f.BestSparseGraph.Validate(); err != nil {
		return fmt.Errorf("best_sparse_graph: %w", err)
	}
	if err := f.SimpleCompetitor.Validate(); err != nil {
		return fmt.Errorf("simple_competitor: %w", err)
	}
	return nil
}

// FreezeCompetitorsFromSelectionSplit enforces strict SplitSelection isolation
// (rejecting SplitConfirmation, SplitReplication, SplitPractice, and
// SplitDevelopment with spec.ErrInvalidSplit) and freezes:
//  1. Strongest proper subset (|S| <= 3)
//  2. Best private arm across all 16 masks
//  3. Best sparse 4-control graph (1..5 edges)
//  4. Lower-cost equal-budget simple competitor
func FreezeCompetitorsFromSelectionSplit(rows []WorldPairedRow, cfg SelectionConfig) (FrozenCompetitors, error) {
	if len(rows) == 0 {
		return FrozenCompetitors{}, fmt.Errorf("%w: selection rows cannot be empty", ErrSelectionFailed)
	}
	sorted, err := sortAndValidateRows(rows)
	if err != nil {
		return FrozenCompetitors{}, err
	}
	for _, r := range sorted {
		if r.Split != spec.SplitSelection {
			return FrozenCompetitors{}, fmt.Errorf("%w: competitor freezing requires %q rows, got %q (world %q)",
				spec.ErrInvalidSplit, spec.SplitSelection, r.Split, r.WorldID)
		}
		if r.WorldSeed != 0 {
			if err := synth.ValidateSplitSeed(spec.SplitSelection, r.WorldSeed); err != nil {
				return FrozenCompetitors{}, err
			}
		}
	}

	weights, err := computeRowWeights(sorted, cfg.StratumWeights)
	if err != nil {
		return FrozenCompetitors{}, err
	}

	// 1 & 2: Compute weighted mean scores across all 16 masks x {private, overlap}.
	var dmgPrivMean, dmgOvlMean, clnPrivMean, clnOvlMean [stats.MaskCount]float64
	for i, r := range sorted {
		w := weights[i]
		for m := range stats.MaskCount {
			dmgPrivMean[m] += w * r.DamagedPrivate[m]
			dmgOvlMean[m] += w * r.DamagedOverlap[m]
			clnPrivMean[m] += w * r.CleanPrivate[m]
			clnOvlMean[m] += w * r.CleanOverlap[m]
		}
	}

	// Strongest proper subset (|S| <= 3, indices 0..14) across {private, overlap}.
	bestProper := SelectedArm{SelectionScore: -1}
	for idx := range stats.MaskCount - 1 {
		mask, _ := stats.MaskFromIndex(idx)
		active := bits.OnesCount(uint(idx))
		candidates := []SelectedArm{
			{
				MaskIndex:           idx,
				Mask:                mask,
				MaskCode:            mask.MaskCode(),
				ActiveCount:         active,
				ReviewMode:          spec.ReviewPrivate,
				SelectionScore:      cleanFloat(dmgPrivMean[idx]),
				SelectionCleanScore: cleanFloat(clnPrivMean[idx]),
			},
		}
		if active >= 2 {
			candidates = append(candidates, SelectedArm{
				MaskIndex:           idx,
				Mask:                mask,
				MaskCode:            mask.MaskCode(),
				ActiveCount:         active,
				ReviewMode:          spec.ReviewOverlapping,
				SelectionScore:      cleanFloat(dmgOvlMean[idx]),
				SelectionCleanScore: cleanFloat(clnOvlMean[idx]),
			})
		}
		for _, cand := range candidates {
			if betterArm(cand, bestProper) {
				bestProper = cand
			}
		}
	}

	// Best private arm across all 16 masks.
	bestPriv := SelectedArm{SelectionScore: -1}
	for idx := range stats.MaskCount {
		mask, _ := stats.MaskFromIndex(idx)
		cand := SelectedArm{
			MaskIndex:           idx,
			Mask:                mask,
			MaskCode:            mask.MaskCode(),
			ActiveCount:         bits.OnesCount(uint(idx)),
			ReviewMode:          spec.ReviewPrivate,
			SelectionScore:      cleanFloat(dmgPrivMean[idx]),
			SelectionCleanScore: cleanFloat(clnPrivMean[idx]),
		}
		if betterArm(cand, bestPriv) {
			bestPriv = cand
		}
	}

	// 3: Best sparse 4-control graph (1..5 edges).
	bestSparse, err := selectBestSparseGraph(sorted, weights)
	if err != nil {
		return FrozenCompetitors{}, err
	}

	// 4: Lower-cost equal-budget simple competitor.
	bestSimple, err := selectSimpleCompetitor(sorted, weights, cfg)
	if err != nil {
		return FrozenCompetitors{}, err
	}

	worldIDs := make([]string, len(sorted))
	for i, r := range sorted {
		worldIDs[i] = r.WorldID
	}
	rowsDigest, err := RowsDigest(sorted)
	if err != nil {
		return FrozenCompetitors{}, err
	}

	frozen := FrozenCompetitors{
		SelectionSplit:        spec.SplitSelection,
		SelectionRowCount:     len(sorted),
		SelectionWorldIDs:     worldIDs,
		SelectionRowsDigest:   rowsDigest,
		StrongestProperSubset: bestProper,
		BestPrivateArm:        bestPriv,
		BestSparseGraph:       bestSparse,
		SimpleCompetitor:      bestSimple,
	}
	if err := frozen.Validate(); err != nil {
		return FrozenCompetitors{}, err
	}
	return frozen, nil
}

func betterArm(cand, cur SelectedArm) bool {
	if cur.SelectionScore < 0 {
		return true
	}
	if math.Abs(cand.SelectionScore-cur.SelectionScore) > 1e-12 {
		return cand.SelectionScore > cur.SelectionScore
	}
	if cand.ActiveCount != cur.ActiveCount {
		return cand.ActiveCount < cur.ActiveCount
	}
	if cand.MaskIndex != cur.MaskIndex {
		return cand.MaskIndex < cur.MaskIndex
	}
	return cand.ReviewMode < cur.ReviewMode
}

func selectBestSparseGraph(rows []WorldPairedRow, weights []float64) (SelectedSparseGraph, error) {
	// Collect candidate sparse graph IDs evaluated across ALL rows in SparseFourControlScores.
	commonIDs := make(map[string]int, len(sparseFourControlGraphs))
	for _, r := range rows {
		for id := range r.SparseFourControlScores {
			commonIDs[id]++
		}
	}

	var candidateIDs []string
	for id, cnt := range commonIDs {
		if cnt == len(rows) {
			candidateIDs = append(candidateIDs, id)
		}
	}
	slices.Sort(candidateIDs)

	if len(candidateIDs) > 0 {
		bestID := ""
		bestScore := -1.0
		var bestGraph stats.ChallengeGraph
		for _, id := range candidateIDs {
			g, ok := sparseFourControlGraphByID[id]
			if !ok || g.ActiveCount != 4 || g.EdgeCount < 1 || g.EdgeCount > 5 {
				continue
			}
			score := 0.0
			for i, r := range rows {
				score += weights[i] * r.SparseFourControlScores[id]
			}
			if bestID == "" || score > bestScore+1e-12 ||
				(math.Abs(score-bestScore) <= 1e-12 && (g.EdgeCount < bestGraph.EdgeCount || (g.EdgeCount == bestGraph.EdgeCount && id < bestID))) {
				bestID = id
				bestScore = score
				bestGraph = g
			}
		}
		if bestID != "" {
			return SelectedSparseGraph{
				DesignID:        bestGraph.DesignID,
				Mask:            bestGraph.Mask,
				MaskCode:        bestGraph.MaskCode,
				ActiveCount:     bestGraph.ActiveCount,
				EdgeCount:       bestGraph.EdgeCount,
				EdgeBitmask:     bestGraph.EdgeBitmask,
				UndirectedEdges: slices.Clone(bestGraph.UndirectedEdges),
				ChallengeEdges:  slices.Clone(bestGraph.ChallengeEdges),
				CanonicalDigest: bestGraph.CanonicalDigest,
				SelectionScore:  cleanFloat(bestScore),
			}, nil
		}
	}

	// Fallback: use row.SparseCompetitorID + row.SparseCompetitorScore if consistently populated.
	byID := make(map[string]float64)
	counts := make(map[string]int)
	for i, r := range rows {
		if r.SparseCompetitorID == "" {
			continue
		}
		byID[r.SparseCompetitorID] += weights[i] * r.SparseCompetitorScore
		counts[r.SparseCompetitorID]++
	}
	bestID := ""
	bestScore := -1.0
	var bestGraph stats.ChallengeGraph
	for id, cnt := range counts {
		if cnt != len(rows) {
			continue
		}
		g, ok := sparseFourControlGraphByID[id]
		if !ok || g.ActiveCount != 4 || g.EdgeCount < 1 || g.EdgeCount > 5 {
			continue
		}
		score := byID[id]
		if bestID == "" || score > bestScore+1e-12 ||
			(math.Abs(score-bestScore) <= 1e-12 && id < bestID) {
			bestID = id
			bestScore = score
			bestGraph = g
		}
	}
	if bestID == "" {
		return SelectedSparseGraph{}, fmt.Errorf("%w: no common 1..5 edge sparse 4-control graph found across selection rows", ErrSelectionFailed)
	}
	return SelectedSparseGraph{
		DesignID:        bestGraph.DesignID,
		Mask:            bestGraph.Mask,
		MaskCode:        bestGraph.MaskCode,
		ActiveCount:     bestGraph.ActiveCount,
		EdgeCount:       bestGraph.EdgeCount,
		EdgeBitmask:     bestGraph.EdgeBitmask,
		UndirectedEdges: slices.Clone(bestGraph.UndirectedEdges),
		ChallengeEdges:  slices.Clone(bestGraph.ChallengeEdges),
		CanonicalDigest: bestGraph.CanonicalDigest,
		SelectionScore:  cleanFloat(bestScore),
	}, nil
}

func selectSimpleCompetitor(rows []WorldPairedRow, weights []float64, cfg SelectionConfig) (SelectedSimpleCompetitor, error) {
	var jointCalls, jointModelCalls, jointInTok, jointOutTok, jointReads, jointPeerBytes, jointRetries float64
	for i, r := range rows {
		w := weights[i]
		jointCalls += w * float64(r.JointOverlapCost.Calls)
		jointModelCalls += w * float64(r.JointOverlapCost.ModelCalls)
		jointInTok += w * float64(r.JointOverlapCost.InputTokens)
		jointOutTok += w * float64(r.JointOverlapCost.OutputTokens)
		jointReads += w * float64(r.JointOverlapCost.EvidenceReads)
		jointPeerBytes += w * float64(r.JointOverlapCost.PeerBytes)
		jointRetries += w * float64(r.JointOverlapCost.Retries)
	}
	jointMeanCost := CostSummary{
		Calls:         int(math.Round(jointCalls)),
		ModelCalls:    int(math.Round(jointModelCalls)),
		InputTokens:   int(math.Round(jointInTok)),
		OutputTokens:  int(math.Round(jointOutTok)),
		EvidenceReads: int(math.Round(jointReads)),
		PeerBytes:     int(math.Round(jointPeerBytes)),
		Retries:       int(math.Round(jointRetries)),
	}

	type accum struct {
		desc       string
		dmgScore   float64
		clnScore   float64
		calls      float64
		modelCalls float64
		inTok      float64
		outTok     float64
		reads      float64
		peerBytes  float64
		retries    float64
		count      int
	}
	byName := make(map[string]*accum)
	for i, r := range rows {
		w := weights[i]
		for name, comp := range r.EffectiveSimpleCompetitors() {
			acc, ok := byName[name]
			if !ok {
				acc = &accum{desc: comp.Description}
				byName[name] = acc
			}
			acc.dmgScore += w * comp.DamagedScore
			acc.clnScore += w * comp.CleanScore
			acc.calls += w * float64(comp.Cost.Calls)
			acc.modelCalls += w * float64(comp.Cost.ModelCalls)
			acc.inTok += w * float64(comp.Cost.InputTokens)
			acc.outTok += w * float64(comp.Cost.OutputTokens)
			acc.reads += w * float64(comp.Cost.EvidenceReads)
			acc.peerBytes += w * float64(comp.Cost.PeerBytes)
			acc.retries += w * float64(comp.Cost.Retries)
			acc.count++
		}
	}

	var names []string
	for name, acc := range byName {
		if acc.count == len(rows) {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	maxRetries := cfg.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}

	var best *SelectedSimpleCompetitor
	for _, name := range names {
		acc := byName[name]
		meanCost := CostSummary{
			Calls:         int(math.Round(acc.calls)),
			ModelCalls:    int(math.Round(acc.modelCalls)),
			InputTokens:   int(math.Round(acc.inTok)),
			OutputTokens:  int(math.Round(acc.outTok)),
			EvidenceReads: int(math.Round(acc.reads)),
			PeerBytes:     int(math.Round(acc.peerBytes)),
			Retries:       int(math.Round(acc.retries)),
		}
		if meanCost.Retries > maxRetries {
			continue
		}
		if !meanCost.IsLowerCostEqualBudget(jointMeanCost) {
			continue
		}
		cand := SelectedSimpleCompetitor{
			Name:                 name,
			Description:          acc.desc,
			SelectionScore:       cleanFloat(acc.dmgScore),
			SelectionCleanScore:  cleanFloat(acc.clnScore),
			MeanCost:             meanCost,
			JointOverlapMeanCost: jointMeanCost,
			LowerCostVerified:    true,
			EqualBudgetVerified:  true,
		}
		if best == nil || cand.SelectionScore > best.SelectionScore+1e-12 ||
			(math.Abs(cand.SelectionScore-best.SelectionScore) <= 1e-12 && cmp.Compare(cand.Name, best.Name) < 0) {
			cp := cand
			best = &cp
		}
	}
	if best == nil {
		return SelectedSimpleCompetitor{}, fmt.Errorf("%w: no simple competitor satisfies lower-cost equal-budget constraint vs joint overlap %+v",
			ErrSelectionFailed, jointMeanCost)
	}
	return *best, nil
}

func computeRowWeights(rows []WorldPairedRow, stratumWeights map[string]float64) ([]float64, error) {
	weights := make([]float64, len(rows))
	if len(stratumWeights) == 0 {
		total := 0.0
		for i, r := range rows {
			w := r.Weight
			if w <= 0 {
				w = 1.0
			}
			weights[i] = w
			total += w
		}
		inv := 1.0 / total
		for i := range weights {
			weights[i] *= inv
		}
		return weights, nil
	}

	stratumLocalSum := make(map[string]float64)
	for _, r := range rows {
		if _, ok := stratumWeights[r.Stratum]; !ok {
			return nil, fmt.Errorf("%w: missing stratum weight for %q", stats.ErrInvalidBootstrapConfig, r.Stratum)
		}
		w := r.Weight
		if w <= 0 {
			w = 1.0
		}
		stratumLocalSum[r.Stratum] += w
	}
	totalStratumW := 0.0
	for s, sw := range stratumWeights {
		if math.IsNaN(sw) || math.IsInf(sw, 0) || sw <= 0 {
			return nil, fmt.Errorf("%w: invalid stratum weight for %q: %v", stats.ErrInvalidBootstrapConfig, s, sw)
		}
		if _, present := stratumLocalSum[s]; !present {
			return nil, fmt.Errorf("%w: stratum_weights specifies unknown stratum %q", stats.ErrInvalidBootstrapConfig, s)
		}
		totalStratumW += sw
	}
	for i, r := range rows {
		w := r.Weight
		if w <= 0 {
			w = 1.0
		}
		weights[i] = (stratumWeights[r.Stratum] / totalStratumW) * (w / stratumLocalSum[r.Stratum])
	}
	return weights, nil
}
