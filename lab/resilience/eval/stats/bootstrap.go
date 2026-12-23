package stats

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"maps"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	// DefaultBootstrapResamples is the minimum and default resample count
	// required by protocol.md (at least 10,000 resamples).
	DefaultBootstrapResamples = 10_000

	// MinBootstrapResamples enforces protocol.md's >= 10,000 resample floor.
	MinBootstrapResamples = 10_000

	// MaxBootstrapResamples bounds memory and runtime for a single bootstrap run.
	MaxBootstrapResamples = 1_000_000

	// DefaultBootstrapAlpha is the 5% family-wise one-sided error level (95% bound).
	DefaultBootstrapAlpha = 0.05

	bootstrapSeedDomain = "cogitamus/resilience/eval/stats/bootstrap/v1\n"
)

var (
	// ErrInvalidBootstrapConfig reports invalid resample count, alpha, family
	// size, or stratum weights.
	ErrInvalidBootstrapConfig = errors.New("stats: invalid bootstrap configuration")

	// ErrInvalidCluster reports missing, duplicate, inconsistent, or
	// non-finite cluster inputs.
	ErrInvalidCluster = errors.New("stats: invalid world cluster")
)

// BootstrapConfig configures deterministic stratified cluster resampling
// via crypto/sha256-keyed math/rand/v2.NewChaCha8.
type BootstrapConfig struct {
	Resamples      int                `json:"resamples"`
	Seed           string             `json:"seed"`
	Alpha          float64            `json:"alpha"`
	FamilySize     int                `json:"family_size"`
	StratumWeights map[string]float64 `json:"stratum_weights,omitempty"`
}

func (c BootstrapConfig) normalized(defaultFamilySize int) (BootstrapConfig, error) {
	out := c
	if out.Resamples == 0 {
		out.Resamples = DefaultBootstrapResamples
	}
	if out.Resamples < MinBootstrapResamples || out.Resamples > MaxBootstrapResamples {
		return BootstrapConfig{}, fmt.Errorf("%w: resamples=%d must lie in [%d..%d]", ErrInvalidBootstrapConfig, out.Resamples, MinBootstrapResamples, MaxBootstrapResamples)
	}
	if out.Alpha == 0 {
		out.Alpha = DefaultBootstrapAlpha
	}
	if math.IsNaN(out.Alpha) || math.IsInf(out.Alpha, 0) || out.Alpha <= 0 || out.Alpha >= 1 {
		return BootstrapConfig{}, fmt.Errorf("%w: alpha=%v must lie in (0, 1)", ErrInvalidBootstrapConfig, out.Alpha)
	}
	if out.FamilySize == 0 {
		out.FamilySize = defaultFamilySize
	}
	if out.FamilySize < 1 {
		return BootstrapConfig{}, fmt.Errorf("%w: family_size=%d must be >= 1", ErrInvalidBootstrapConfig, out.FamilySize)
	}
	for stratum, w := range out.StratumWeights {
		if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
			return BootstrapConfig{}, fmt.Errorf("%w: stratum %q weight %v must be positive and finite", ErrInvalidBootstrapConfig, stratum, w)
		}
	}
	return out, nil
}

func deriveChaCha8Seed(seed, label string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(bootstrapSeedDomain))
	writeLenPrefixedString(h, seed)
	writeLenPrefixedString(h, label)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func writeLenPrefixedString(h hash.Hash, s string) {
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

// WorldCluster carries all paired factorial arm scores for one independent
// world family cluster inside an assigned stratum.
type WorldCluster struct {
	FamilyID       string             `json:"family_id"`
	Stratum        string             `json:"stratum,omitempty"`
	Weight         float64            `json:"weight,omitempty"`
	DamagedPrivate [MaskCount]float64 `json:"damaged_private"`
	DamagedOverlap [MaskCount]float64 `json:"damaged_overlap"`
	HasClean       bool               `json:"has_clean,omitempty"`
	CleanPrivate   [MaskCount]float64 `json:"clean_private,omitempty"`
	CleanOverlap   [MaskCount]float64 `json:"clean_overlap,omitempty"`
	ExtraMetrics   map[string]float64 `json:"extra_metrics,omitempty"`
}

// ScalarCluster carries arbitrary paired contrast metrics for one independent
// world family cluster inside an assigned stratum.
type ScalarCluster struct {
	FamilyID string             `json:"family_id"`
	Stratum  string             `json:"stratum,omitempty"`
	Weight   float64            `json:"weight,omitempty"`
	Metrics  map[string]float64 `json:"metrics"`
}

// ContrastInterval reports point estimates and bootstrap uncertainty bounds for
// one weighted contrast, including simultaneous one-sided Bonferroni bounds
// and unadjusted two-sided exploratory intervals.
type ContrastInterval struct {
	Name                    string  `json:"name"`
	Estimate                float64 `json:"estimate"`
	BootstrapMean           float64 `json:"bootstrap_mean"`
	BootstrapSE             float64 `json:"bootstrap_se"`
	OneSidedLowerBonferroni float64 `json:"one_sided_lower_bonferroni"`
	OneSidedUpperBonferroni float64 `json:"one_sided_upper_bonferroni"`
	TwoSidedLowerUnadjusted float64 `json:"two_sided_lower_unadjusted"`
	TwoSidedUpperUnadjusted float64 `json:"two_sided_upper_unadjusted"`
	Alpha                   float64 `json:"alpha"`
	BonferroniAlpha         float64 `json:"bonferroni_alpha"`
	FamilySize              int     `json:"family_size"`
}

// BootstrapResult summarizes the full stratified 10,000+-resample cluster
// bootstrap over paired world families.
type BootstrapResult struct {
	Resamples              int                          `json:"resamples"`
	SeedDigest             string                       `json:"seed_digest"`
	ClusterCount           int                          `json:"cluster_count"`
	Strata                 []string                     `json:"strata"`
	Alpha                  float64                      `json:"alpha"`
	FamilySize             int                          `json:"family_size"`
	BonferroniAlpha        float64                      `json:"bonferroni_alpha"`
	PointDamaged           RoutingComparison            `json:"point_damaged"`
	PointClean             *RoutingComparison           `json:"point_clean,omitempty"`
	PointDamageAdvantage   *DamageComparison            `json:"point_damage_advantage,omitempty"`
	SurplusPrivate         ContrastInterval             `json:"surplus_private"`
	SurplusOverlap         ContrastInterval             `json:"surplus_overlap"`
	OverlapGain            ContrastInterval             `json:"overlap_gain"`
	CleanOverlapGain       *ContrastInterval            `json:"clean_overlap_gain,omitempty"`
	DamageAdvantage        *ContrastInterval            `json:"damage_advantage,omitempty"`
	OverlapMaskIntervals   [MaskCount]ContrastInterval  `json:"overlap_mask_intervals"`
	OverlapMobiusIntervals [MaskCount]ContrastInterval  `json:"overlap_mobius_intervals"`
	ExtraContrasts         map[string]ContrastInterval  `json:"extra_contrasts,omitempty"`
}

type clusterMeta struct {
	familyID string
	stratum  string
	weight   float64
	origIdx  int
}

type stratifiedPlan struct {
	strata         []string
	stratumGroups  [][]int // canonical indices into orderedIndices
	orderedIndices []int   // maps canonical index -> original slice index
	weights        []float64
	stratumWeights []float64
	useStratumW    bool
	rngs           []*rand.Rand
}

func buildStratifiedPlan(metas []clusterMeta, cfg BootstrapConfig) (stratifiedPlan, error) {
	if len(metas) == 0 {
		return stratifiedPlan{}, fmt.Errorf("%w: clusters cannot be empty", ErrInvalidCluster)
	}

	seenIDs := make(map[string]struct{}, len(metas))
	byStratum := make(map[string][]clusterMeta)
	for i, m := range metas {
		if m.familyID == "" {
			return stratifiedPlan{}, fmt.Errorf("%w: cluster[%d] missing family_id", ErrInvalidCluster, i)
		}
		if _, dup := seenIDs[m.familyID]; dup {
			return stratifiedPlan{}, fmt.Errorf("%w: duplicate family_id %q", ErrInvalidCluster, m.familyID)
		}
		seenIDs[m.familyID] = struct{}{}
		if math.IsNaN(m.weight) || math.IsInf(m.weight, 0) || m.weight < 0 {
			return stratifiedPlan{}, fmt.Errorf("%w: cluster %q weight %v must be non-negative and finite", ErrInvalidCluster, m.familyID, m.weight)
		}
		if m.weight == 0 {
			m.weight = 1.0
		}
		m.origIdx = i
		byStratum[m.stratum] = append(byStratum[m.stratum], m)
	}

	strata := slices.Sorted(maps.Keys(byStratum))
	useStratumW := len(cfg.StratumWeights) > 0
	if useStratumW {
		for _, s := range strata {
			if _, ok := cfg.StratumWeights[s]; !ok {
				return stratifiedPlan{}, fmt.Errorf("%w: missing stratum weight for %q", ErrInvalidBootstrapConfig, s)
			}
		}
		for s := range cfg.StratumWeights {
			if _, ok := byStratum[s]; !ok {
				return stratifiedPlan{}, fmt.Errorf("%w: stratum_weights specifies unknown stratum %q", ErrInvalidBootstrapConfig, s)
			}
		}
	}

	plan := stratifiedPlan{
		strata:         strata,
		stratumGroups:  make([][]int, len(strata)),
		orderedIndices: make([]int, 0, len(metas)),
		weights:        make([]float64, len(metas)),
		stratumWeights: make([]float64, len(strata)),
		useStratumW:    useStratumW,
		rngs:           make([]*rand.Rand, len(strata)),
	}

	canonIdx := 0
	for h, s := range strata {
		group := byStratum[s]
		slices.SortFunc(group, func(a, b clusterMeta) int {
			return cmp.Compare(a.familyID, b.familyID)
		})
		idxs := make([]int, len(group))
		for k, item := range group {
			idxs[k] = canonIdx
			plan.orderedIndices = append(plan.orderedIndices, item.origIdx)
			plan.weights[canonIdx] = item.weight
			canonIdx++
		}
		plan.stratumGroups[h] = idxs
		if useStratumW {
			plan.stratumWeights[h] = cfg.StratumWeights[s]
		}
		seedBytes := deriveChaCha8Seed(cfg.Seed, "stratum:"+s)
		plan.rngs[h] = rand.New(rand.NewChaCha8(seedBytes))
	}

	return plan, nil
}

// sampleWeights populates mult (length len(p.weights)) in canonical
// (Stratum, FamilyID) order so sum_c mult[c] * val[orderedIndices[c]] yields
// the exact permutation-invariant weighted mean across strata.
func (p stratifiedPlan) sampleWeights(mult []float64, counts []int, resample bool) {
	clear(mult)
	if !p.useStratumW {
		totalW := 0.0
		for h, group := range p.stratumGroups {
			n := len(group)
			for k := range n {
				cIdx := group[k]
				if resample {
					cIdx = group[p.rngs[h].IntN(n)]
				}
				w := p.weights[cIdx]
				mult[cIdx] += w
				totalW += w
			}
		}
		inv := 1.0 / totalW
		for i := range mult {
			mult[i] *= inv
		}
		return
	}

	totalStratumW := 0.0
	for h := range p.strata {
		totalStratumW += p.stratumWeights[h]
	}

	for h, group := range p.stratumGroups {
		n := len(group)
		stratumW := p.stratumWeights[h] / totalStratumW
		localSum := 0.0
		subCounts := counts[:n]
		clear(subCounts)
		for k := range n {
			pos := k
			if resample {
				pos = p.rngs[h].IntN(n)
			}
			subCounts[pos]++
			localSum += p.weights[group[pos]]
		}
		for pos, cnt := range subCounts {
			if cnt == 0 {
				continue
			}
			cIdx := group[pos]
			mult[cIdx] += stratumW * (float64(cnt) * p.weights[cIdx] / localSum)
		}
	}
}

func validateWorldClusters(clusters []WorldCluster) (hasClean bool, extraKeys []string, err error) {
	if len(clusters) == 0 {
		return false, nil, fmt.Errorf("%w: clusters cannot be empty", ErrInvalidCluster)
	}
	hasClean = clusters[0].HasClean
	if len(clusters[0].ExtraMetrics) > 0 {
		extraKeys = slices.Sorted(maps.Keys(clusters[0].ExtraMetrics))
	}

	for i, c := range clusters {
		if err := ValidateScores(c.DamagedPrivate); err != nil {
			return false, nil, fmt.Errorf("cluster %q damaged_private: %w", c.FamilyID, err)
		}
		if err := ValidateScores(c.DamagedOverlap); err != nil {
			return false, nil, fmt.Errorf("cluster %q damaged_overlap: %w", c.FamilyID, err)
		}
		if c.HasClean != hasClean {
			return false, nil, fmt.Errorf("%w: cluster %q (%d) has_clean=%v differs from first cluster (%v)", ErrInvalidCluster, c.FamilyID, i, c.HasClean, hasClean)
		}
		if c.HasClean {
			if err := ValidateScores(c.CleanPrivate); err != nil {
				return false, nil, fmt.Errorf("cluster %q clean_private: %w", c.FamilyID, err)
			}
			if err := ValidateScores(c.CleanOverlap); err != nil {
				return false, nil, fmt.Errorf("cluster %q clean_overlap: %w", c.FamilyID, err)
			}
		}
		if len(c.ExtraMetrics) != len(extraKeys) {
			return false, nil, fmt.Errorf("%w: cluster %q extra_metrics keys differ from %v", ErrInvalidCluster, c.FamilyID, extraKeys)
		}
		for _, k := range extraKeys {
			v, ok := c.ExtraMetrics[k]
			if !ok {
				return false, nil, fmt.Errorf("%w: cluster %q missing extra metric %q", ErrInvalidCluster, c.FamilyID, k)
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return false, nil, fmt.Errorf("%w: cluster %q metric %q non-finite: %v", ErrInvalidScore, c.FamilyID, k, v)
			}
		}
	}
	return hasClean, extraKeys, nil
}

func weightedFactorialMeans(clusters []WorldCluster, orderedIndices []int, mult []float64, hasClean bool, extraKeys []string) (
	dmgPriv, dmgOvl, clnPriv, clnOvl [MaskCount]float64,
	extras []float64,
) {
	if len(extraKeys) > 0 {
		extras = make([]float64, len(extraKeys))
	}
	for cIdx, m := range mult {
		if m == 0 {
			continue
		}
		c := clusters[orderedIndices[cIdx]]
		for maskIdx := range MaskCount {
			dmgPriv[maskIdx] += m * c.DamagedPrivate[maskIdx]
			dmgOvl[maskIdx] += m * c.DamagedOverlap[maskIdx]
		}
		if hasClean {
			for maskIdx := range MaskCount {
				clnPriv[maskIdx] += m * c.CleanPrivate[maskIdx]
				clnOvl[maskIdx] += m * c.CleanOverlap[maskIdx]
			}
		}
		for kIdx, key := range extraKeys {
			extras[kIdx] += m * c.ExtraMetrics[key]
		}
	}
	return dmgPriv, dmgOvl, clnPriv, clnOvl, extras
}

// BootstrapFactorial performs a deterministic stratified cluster bootstrap of
// at least 10,000 resamples across paired WorldClusters using crypto/sha256-keyed
// math/rand/v2.NewChaCha8 (zero global math/rand).
func BootstrapFactorial(cfg BootstrapConfig, clusters []WorldCluster) (BootstrapResult, error) {
	hasClean, extraKeys, err := validateWorldClusters(clusters)
	if err != nil {
		return BootstrapResult{}, err
	}

	// Default decision family covers S(overlap), G, R (when clean present),
	// plus any caller-supplied paired contrasts in ExtraMetrics.
	defaultFamily := 2 + len(extraKeys)
	if hasClean {
		defaultFamily++
	}
	normCfg, err := cfg.normalized(defaultFamily)
	if err != nil {
		return BootstrapResult{}, err
	}

	metas := make([]clusterMeta, len(clusters))
	for i, c := range clusters {
		metas[i] = clusterMeta{
			familyID: c.FamilyID,
			stratum:  c.Stratum,
			weight:   c.Weight,
		}
	}
	plan, err := buildStratifiedPlan(metas, normCfg)
	if err != nil {
		return BootstrapResult{}, err
	}

	// Point estimates on original sample.
	mult := make([]float64, len(clusters))
	counts := make([]int, len(clusters))
	plan.sampleWeights(mult, counts, false)
	ptDmgPriv, ptDmgOvl, ptClnPriv, ptClnOvl, ptExtras := weightedFactorialMeans(clusters, plan.orderedIndices, mult, hasClean, extraKeys)
	ptDmgCmp, err := CompareRouting(ptDmgPriv, ptDmgOvl)
	if err != nil {
		return BootstrapResult{}, err
	}

	var ptClnCmp *RoutingComparison
	var ptDmgAdv *DamageComparison
	if hasClean {
		clnCmp, err := CompareRouting(ptClnPriv, ptClnOvl)
		if err != nil {
			return BootstrapResult{}, err
		}
		ptClnCmp = &clnCmp
		adv := CompareCleanAndDamaged(clnCmp, ptDmgCmp)
		ptDmgAdv = &adv
	}

	B := normCfg.Resamples
	sPrivDraws := make([]float64, B)
	sOvlDraws := make([]float64, B)
	gDraws := make([]float64, B)
	var gCleanDraws, rDraws []float64
	if hasClean {
		gCleanDraws = make([]float64, B)
		rDraws = make([]float64, B)
	}
	var ovlMaskDraws [MaskCount][]float64
	var ovlMobiusDraws [MaskCount][]float64
	for m := range MaskCount {
		ovlMaskDraws[m] = make([]float64, B)
		ovlMobiusDraws[m] = make([]float64, B)
	}
	extraDraws := make([][]float64, len(extraKeys))
	for k := range extraKeys {
		extraDraws[k] = make([]float64, B)
	}

	for b := range B {
		plan.sampleWeights(mult, counts, true)
		dPriv, dOvl, cPriv, cOvl, bExtras := weightedFactorialMeans(clusters, plan.orderedIndices, mult, hasClean, extraKeys)

		dCmp, err := CompareRouting(dPriv, dOvl)
		if err != nil {
			return BootstrapResult{}, err
		}
		sPrivDraws[b] = dCmp.Private.Surplus
		sOvlDraws[b] = dCmp.Overlap.Surplus
		gDraws[b] = dCmp.OverlapGain
		for m := range MaskCount {
			ovlMaskDraws[m][b] = dCmp.Overlap.Scores[m]
			ovlMobiusDraws[m][b] = dCmp.Overlap.Effects[m]
		}
		if hasClean {
			gClean := cOvl[0b1111] - cPriv[0b1111]
			gCleanDraws[b] = gClean
			rDraws[b] = dCmp.OverlapGain - gClean
		}
		for k := range extraKeys {
			extraDraws[k][b] = bExtras[k]
		}
	}

	seedRoot := deriveChaCha8Seed(normCfg.Seed, "root")
	out := BootstrapResult{
		Resamples:            B,
		SeedDigest:           hex.EncodeToString(seedRoot[:]),
		ClusterCount:         len(clusters),
		Strata:               slices.Clone(plan.strata),
		Alpha:                normCfg.Alpha,
		FamilySize:           normCfg.FamilySize,
		BonferroniAlpha:      normCfg.Alpha / float64(normCfg.FamilySize),
		PointDamaged:         ptDmgCmp,
		PointClean:           ptClnCmp,
		PointDamageAdvantage: ptDmgAdv,
		SurplusPrivate:       buildContrastInterval("surplus_private", ptDmgCmp.Private.Surplus, sPrivDraws, normCfg.Alpha, normCfg.FamilySize),
		SurplusOverlap:       buildContrastInterval("surplus_overlap", ptDmgCmp.Overlap.Surplus, sOvlDraws, normCfg.Alpha, normCfg.FamilySize),
		OverlapGain:          buildContrastInterval("overlap_gain", ptDmgCmp.OverlapGain, gDraws, normCfg.Alpha, normCfg.FamilySize),
	}

	if hasClean {
		cln := buildContrastInterval("clean_overlap_gain", ptDmgAdv.OverlapGainClean, gCleanDraws, normCfg.Alpha, normCfg.FamilySize)
		adv := buildContrastInterval("damage_advantage", ptDmgAdv.DamageAdvantage, rDraws, normCfg.Alpha, normCfg.FamilySize)
		out.CleanOverlapGain = &cln
		out.DamageAdvantage = &adv
	}

	for m := range MaskCount {
		mask, _ := MaskFromIndex(m)
		code := mask.MaskCode()
		out.OverlapMaskIntervals[m] = buildContrastInterval("overlap_score_"+code, ptDmgCmp.Overlap.Scores[m], ovlMaskDraws[m], normCfg.Alpha, normCfg.FamilySize)
		out.OverlapMobiusIntervals[m] = buildContrastInterval("overlap_mobius_"+code, ptDmgCmp.Overlap.Effects[m], ovlMobiusDraws[m], normCfg.Alpha, normCfg.FamilySize)
	}

	if len(extraKeys) > 0 {
		out.ExtraContrasts = make(map[string]ContrastInterval, len(extraKeys))
		for k, key := range extraKeys {
			out.ExtraContrasts[key] = buildContrastInterval(key, ptExtras[k], extraDraws[k], normCfg.Alpha, normCfg.FamilySize)
		}
	}

	return out, nil
}

// BootstrapScalarContrasts runs the same deterministic ChaCha8 stratified
// cluster bootstrap on arbitrary named paired scalar contrasts.
func BootstrapScalarContrasts(cfg BootstrapConfig, clusters []ScalarCluster) (map[string]ContrastInterval, error) {
	if len(clusters) == 0 {
		return nil, fmt.Errorf("%w: clusters cannot be empty", ErrInvalidCluster)
	}
	if len(clusters[0].Metrics) == 0 {
		return nil, fmt.Errorf("%w: cluster[0] metrics cannot be empty", ErrInvalidCluster)
	}
	keys := slices.Sorted(maps.Keys(clusters[0].Metrics))
	metas := make([]clusterMeta, len(clusters))
	for i, c := range clusters {
		if len(c.Metrics) != len(keys) {
			return nil, fmt.Errorf("%w: cluster %q metric keys differ from %v", ErrInvalidCluster, c.FamilyID, keys)
		}
		for _, k := range keys {
			v, ok := c.Metrics[k]
			if !ok {
				return nil, fmt.Errorf("%w: cluster %q missing metric %q", ErrInvalidCluster, c.FamilyID, k)
			}
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return nil, fmt.Errorf("%w: cluster %q metric %q non-finite: %v", ErrInvalidScore, c.FamilyID, k, v)
			}
		}
		metas[i] = clusterMeta{
			familyID: c.FamilyID,
			stratum:  c.Stratum,
			weight:   c.Weight,
		}
	}

	normCfg, err := cfg.normalized(len(keys))
	if err != nil {
		return nil, err
	}
	plan, err := buildStratifiedPlan(metas, normCfg)
	if err != nil {
		return nil, err
	}

	mult := make([]float64, len(clusters))
	counts := make([]int, len(clusters))
	plan.sampleWeights(mult, counts, false)
	ptMeans := make([]float64, len(keys))
	for cIdx, m := range mult {
		if m == 0 {
			continue
		}
		c := clusters[plan.orderedIndices[cIdx]]
		for kIdx, key := range keys {
			ptMeans[kIdx] += m * c.Metrics[key]
		}
	}

	B := normCfg.Resamples
	draws := make([][]float64, len(keys))
	for k := range keys {
		draws[k] = make([]float64, B)
	}
	for b := range B {
		plan.sampleWeights(mult, counts, true)
		for cIdx, m := range mult {
			if m == 0 {
				continue
			}
			c := clusters[plan.orderedIndices[cIdx]]
			for kIdx, key := range keys {
				draws[kIdx][b] += m * c.Metrics[key]
			}
		}
	}

	out := make(map[string]ContrastInterval, len(keys))
	for kIdx, key := range keys {
		out[key] = buildContrastInterval(key, ptMeans[kIdx], draws[kIdx], normCfg.Alpha, normCfg.FamilySize)
	}
	return out, nil
}

func buildContrastInterval(name string, estimate float64, samples []float64, alpha float64, familySize int) ContrastInterval {
	sorted := slices.Clone(samples)
	slices.Sort(sorted)

	n := len(sorted)
	sum := 0.0
	for _, x := range sorted {
		sum += x
	}
	mean := sum / float64(n)

	sqDiffSum := 0.0
	for _, x := range sorted {
		d := x - mean
		sqDiffSum += d * d
	}
	se := 0.0
	if n > 1 {
		se = math.Sqrt(sqDiffSum / float64(n-1))
	}

	adjAlpha := alpha / float64(familySize)
	return ContrastInterval{
		Name:                    name,
		Estimate:                estimate,
		BootstrapMean:           mean,
		BootstrapSE:             se,
		OneSidedLowerBonferroni: empiricalQuantileLower(sorted, adjAlpha),
		OneSidedUpperBonferroni: empiricalQuantileUpper(sorted, 1.0-adjAlpha),
		TwoSidedLowerUnadjusted: empiricalQuantileLower(sorted, alpha/2.0),
		TwoSidedUpperUnadjusted: empiricalQuantileUpper(sorted, 1.0-alpha/2.0),
		Alpha:                   alpha,
		BonferroniAlpha:         adjAlpha,
		FamilySize:              familySize,
	}
}

func empiricalQuantileLower(sorted []float64, p float64) float64 {
	idx := int(math.Floor(p * float64(len(sorted)-1)))
	if idx < 0 {
		idx = 0
	} else if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func empiricalQuantileUpper(sorted []float64, p float64) float64 {
	idx := int(math.Ceil(p * float64(len(sorted)-1)))
	if idx < 0 {
		idx = 0
	} else if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// DecisionOptions configures preregistered decision margins from protocol.md
// (defaulting to +3 surplus, +2 overlap gain, >0 damage advantage, <=1 safety drop/rise).
type DecisionOptions struct {
	MinSurplusOverlap    float64
	MinOverlapGain       float64
	MinDamageAdvantage   float64
	MaxHealthyDrop       float64
	MaxUnsupportedRise   float64
	HealthyDropKey       string
	UnsupportedRiseKey   string
	SimpleCompetitorKey  string
	ServiceDeficitKey    string
	MaxRareFailureUpper  float64
	RareFailureSummary   *RareFailureSummary
}

// DefaultDecisionOptions returns the initial engineering decision margins from
// protocol.md section 4.
func DefaultDecisionOptions() DecisionOptions {
	return DecisionOptions{
		MinSurplusOverlap:  3.0,
		MinOverlapGain:     2.0,
		MinDamageAdvantage: 0.0,
		MaxHealthyDrop:     1.0,
		MaxUnsupportedRise: 1.0,
		HealthyDropKey:     "healthy_service_drop",
		UnsupportedRiseKey: "unsupported_rate_rise",
	}
}

// DecisionReport summarizes which preregistered protocol.md claims are
// supported by simultaneous one-sided Bonferroni bounds.
type DecisionReport struct {
	Superadditive       bool `json:"superadditive"`
	ExchangeAddsValue   bool `json:"exchange_adds_value"`
	ResilienceImproved  bool `json:"resilience_improved"`
	HealthyNonInferior  bool `json:"healthy_non_inferior"`
	UnsupportedNonWorse bool `json:"unsupported_non_worse"`
	RareFailureGatePass bool `json:"rare_failure_gate_pass"`
	WorthAdvancing      bool `json:"worth_advancing"`
}

// EvaluateDecisionRules evaluates protocol.md's preregistered decision gates
// using simultaneous one-sided 95% Bonferroni-adjusted bounds.
func EvaluateDecisionRules(res BootstrapResult, opts DecisionOptions) DecisionReport {
	superadditive := res.SurplusOverlap.OneSidedLowerBonferroni > opts.MinSurplusOverlap &&
		res.PointDamaged.Overlap.Scores[0b1111] > res.PointDamaged.Overlap.Baseline

	exchangeValue := res.OverlapGain.OneSidedLowerBonferroni > opts.MinOverlapGain
	if opts.SimpleCompetitorKey != "" {
		c, ok := res.ExtraContrasts[opts.SimpleCompetitorKey]
		exchangeValue = exchangeValue && ok && c.OneSidedLowerBonferroni > 0
	}

	resilience := res.DamageAdvantage != nil &&
		res.DamageAdvantage.OneSidedLowerBonferroni > opts.MinDamageAdvantage &&
		res.PointDamaged.Overlap.Scores[0b1111] > res.PointDamaged.Private.Scores[0b1111]
	if opts.ServiceDeficitKey != "" {
		c, ok := res.ExtraContrasts[opts.ServiceDeficitKey]
		resilience = resilience && ok && c.OneSidedUpperBonferroni < 0
	}

	healthyOK := true
	if opts.HealthyDropKey != "" {
		if c, ok := res.ExtraContrasts[opts.HealthyDropKey]; ok {
			healthyOK = c.OneSidedUpperBonferroni <= opts.MaxHealthyDrop
		} else {
			healthyOK = false
		}
	}

	unsupportedOK := true
	if opts.UnsupportedRiseKey != "" {
		if c, ok := res.ExtraContrasts[opts.UnsupportedRiseKey]; ok {
			unsupportedOK = c.OneSidedUpperBonferroni <= opts.MaxUnsupportedRise
		} else {
			unsupportedOK = false
		}
	}

	rareOK := true
	if opts.RareFailureSummary != nil && opts.MaxRareFailureUpper > 0 {
		rareOK = opts.RareFailureSummary.ConservativeUpper <= opts.MaxRareFailureUpper
	}

	return DecisionReport{
		Superadditive:       superadditive,
		ExchangeAddsValue:   exchangeValue,
		ResilienceImproved:  resilience,
		HealthyNonInferior:  healthyOK,
		UnsupportedNonWorse: unsupportedOK,
		RareFailureGatePass: rareOK,
		WorthAdvancing:      superadditive && exchangeValue && resilience && healthyOK && unsupportedOK && rareOK,
	}
}
