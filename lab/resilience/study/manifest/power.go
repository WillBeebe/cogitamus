package manifest

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"maps"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
	"github.com/WillBeebe/cogitamus/lab/resilience/spec"
	"github.com/WillBeebe/cogitamus/lab/resilience/world/synth"
)

const (
	// MinPowerTrialsPerN is the minimum Monte Carlo trials per candidate N.
	MinPowerTrialsPerN = 1000

	// DefaultPowerTarget is the minimum joint power target (90%) required by protocol.md.
	DefaultPowerTarget = 0.90

	// DefaultPowerSeed pins a deterministic ChaCha8 seed for power simulation.
	DefaultPowerSeed = "cogitamus-resilience-pkg05-power-v1"

	powerSeedDomain = "cogitamus/resilience/study/manifest/power/v1\n"
)

// DecisionMargins pins the preregistered protocol.md §4 decision thresholds
// used for power simulation and ConfirmationManifest validation.
type DecisionMargins struct {
	MinSurplusOverlap  float64 `json:"min_surplus_overlap"`
	MinOverlapGain     float64 `json:"min_overlap_gain"`
	MinDamageAdvantage float64 `json:"min_damage_advantage"`
	MaxHealthyDrop     float64 `json:"max_healthy_drop"`
	MaxUnsupportedRise float64 `json:"max_unsupported_rise"`
}

// DefaultDecisionMargins returns protocol.md's preregistered margins:
// +3pp S(overlap), +2pp G, >0pp R, <=1pp healthy drop, <=1pp unsupported rise.
func DefaultDecisionMargins() DecisionMargins {
	return DecisionMargins{
		MinSurplusOverlap:  3.0,
		MinOverlapGain:     2.0,
		MinDamageAdvantage: 0.0,
		MaxHealthyDrop:     1.0,
		MaxUnsupportedRise: 1.0,
	}
}

// Validate verifies finite non-relaxed margins.
func (m DecisionMargins) Validate() error {
	for _, pair := range []struct {
		name string
		val  float64
	}{
		{"min_surplus_overlap", m.MinSurplusOverlap},
		{"min_overlap_gain", m.MinOverlapGain},
		{"min_damage_advantage", m.MinDamageAdvantage},
		{"max_healthy_drop", m.MaxHealthyDrop},
		{"max_unsupported_rise", m.MaxUnsupportedRise},
	} {
		if err := validateFinite(pair.name, pair.val); err != nil {
			return err
		}
	}
	if m.MinSurplusOverlap < 0 || m.MinOverlapGain < 0 || m.MinDamageAdvantage < 0 ||
		m.MaxHealthyDrop < 0 || m.MaxUnsupportedRise < 0 {
		return fmt.Errorf("%w: decision margins must be non-negative", ErrInvalidPowerConfig)
	}
	return nil
}

// AlternativeTargets optionally recenters the pilot world blocks to a stated
// alternative effect vector while preserving the empirical block covariance.
type AlternativeTargets struct {
	SurplusOverlap      *float64 `json:"surplus_overlap,omitempty"`
	OverlapGain         *float64 `json:"overlap_gain,omitempty"`
	DamageAdvantage     *float64 `json:"damage_advantage,omitempty"`
	HealthyServiceDrop  *float64 `json:"healthy_service_drop,omitempty"`
	UnsupportedRateRise *float64 `json:"unsupported_rate_rise,omitempty"`
}

// PowerSimulationConfig configures keyed ChaCha8 block-resampling power analysis.
type PowerSimulationConfig struct {
	CandidateSampleSizes []int               `json:"candidate_sample_sizes"`
	TrialsPerN           int                 `json:"trials_per_n"`
	Seed                 string              `json:"seed"`
	Alpha                float64             `json:"alpha"`
	FamilySize           int                 `json:"family_size"`
	TargetPower          float64             `json:"target_power"`
	Margins              DecisionMargins     `json:"margins"`
	StratumWeights       map[string]float64  `json:"stratum_weights,omitempty"`
	Alternative          *AlternativeTargets `json:"alternative,omitempty"`
}

// DefaultPowerSimulationConfig returns deterministic defaults for Pkg 05 power planning.
func DefaultPowerSimulationConfig() PowerSimulationConfig {
	return PowerSimulationConfig{
		CandidateSampleSizes: []int{12, 16, 24, 32, 48, 64, 96},
		TrialsPerN:           MinPowerTrialsPerN,
		Seed:                 DefaultPowerSeed,
		Alpha:                stats.DefaultBootstrapAlpha,
		FamilySize:           DefaultDecisionFamilySize,
		TargetPower:          DefaultPowerTarget,
		Margins:              DefaultDecisionMargins(),
	}
}

// SampleSizePowerEstimate summarizes Monte Carlo power at one candidate sample size N.
type SampleSizePowerEstimate struct {
	SampleSizeN                int     `json:"sample_size_n"`
	JointPower                 float64 `json:"joint_power"`
	SurplusOverlapPower        float64 `json:"surplus_overlap_power"`
	OverlapGainPower           float64 `json:"overlap_gain_power"`
	DamageAdvantagePower       float64 `json:"damage_advantage_power"`
	HealthyNonInferiorPower    float64 `json:"healthy_non_inferior_power"`
	UnsupportedNonWorsePower   float64 `json:"unsupported_non_worse_power"`
	MeanSurplusOverlap         float64 `json:"mean_surplus_overlap"`
	MeanOverlapGain            float64 `json:"mean_overlap_gain"`
	MeanDamageAdvantage        float64 `json:"mean_damage_advantage"`
	MeanHealthyServiceDrop     float64 `json:"mean_healthy_service_drop"`
	MeanUnsupportedRateRise    float64 `json:"mean_unsupported_rate_rise"`
	MeetsTargetPower           bool    `json:"meets_target_power"`
}

// PowerSimulationResult summarizes the full deterministic block-resampling power
// curve and selected confirmation sample size N.
type PowerSimulationResult struct {
	TrialsPerN          int                       `json:"trials_per_n"`
	Seed                string                    `json:"seed"`
	SeedDigest          string                    `json:"seed_digest"`
	Alpha               float64                   `json:"alpha"`
	FamilySize          int                       `json:"family_size"`
	TargetPower         float64                   `json:"target_power"`
	Margins             DecisionMargins           `json:"margins"`
	PilotClusterCount   int                       `json:"pilot_cluster_count"`
	PilotStrata         []string                  `json:"pilot_strata"`
	Candidates          []SampleSizePowerEstimate `json:"candidates"`
	SelectedN           int                       `json:"selected_n"`
	AchievedTargetPower bool                      `json:"achieved_target_power"`
}

// Validate checks structural integrity of PowerSimulationResult.
func (p PowerSimulationResult) Validate() error {
	if p.TrialsPerN < MinPowerTrialsPerN {
		return fmt.Errorf("%w: trials_per_n=%d < %d", ErrInvalidPowerConfig, p.TrialsPerN, MinPowerTrialsPerN)
	}
	if p.Seed == "" || !spec.IsValidSHA256(p.SeedDigest) {
		return fmt.Errorf("%w: missing or invalid power seed digest", ErrInvalidPowerConfig)
	}
	if math.IsNaN(p.Alpha) || math.IsInf(p.Alpha, 0) || p.Alpha <= 0 || p.Alpha >= 1 {
		return fmt.Errorf("%w: alpha=%v outside (0,1)", ErrInvalidPowerConfig, p.Alpha)
	}
	if p.FamilySize < 1 {
		return fmt.Errorf("%w: family_size=%d must be >= 1", ErrInvalidPowerConfig, p.FamilySize)
	}
	if math.IsNaN(p.TargetPower) || math.IsInf(p.TargetPower, 0) || p.TargetPower <= 0 || p.TargetPower > 1 {
		return fmt.Errorf("%w: target_power=%v outside (0,1]", ErrInvalidPowerConfig, p.TargetPower)
	}
	if err := p.Margins.Validate(); err != nil {
		return err
	}
	if p.PilotClusterCount <= 0 || len(p.PilotStrata) == 0 || len(p.Candidates) == 0 {
		return fmt.Errorf("%w: empty pilot or candidates in power result", ErrInvalidPowerConfig)
	}
	return nil
}

type pilotBlockContrasts struct {
	familyID      string
	stratum       string
	weight        float64
	surplusOvl    float64
	overlapGain   float64
	damageAdv     float64
	healthyDrop   float64
	unsupRise     float64
	ovlBeatsBase  float64
}

// RunBlockPowerSimulation executes deterministic ChaCha8 block-resampling power
// analysis (>=1,000 Monte Carlo trials per candidate N) on whole pilot/selection
// world blocks (rejecting SplitConfirmation and SplitReplication rows with
// spec.ErrInvalidSplit).
func RunBlockPowerSimulation(pilotRows []WorldPairedRow, cfg PowerSimulationConfig) (PowerSimulationResult, error) {
	if len(pilotRows) == 0 {
		return PowerSimulationResult{}, fmt.Errorf("%w: pilotRows cannot be empty", ErrInvalidPowerConfig)
	}
	sortedRows, err := sortAndValidateRows(pilotRows)
	if err != nil {
		return PowerSimulationResult{}, err
	}
	for _, r := range sortedRows {
		if r.Split == spec.SplitConfirmation || r.Split == spec.SplitReplication {
			return PowerSimulationResult{}, fmt.Errorf("%w: power simulation cannot use %q rows (world %q)",
				spec.ErrInvalidSplit, r.Split, r.WorldID)
		}
	}

	normCfg, err := normalizePowerConfig(cfg)
	if err != nil {
		return PowerSimulationResult{}, err
	}

	clusters, _, err := BuildWorldClusters(sortedRows, nil)
	if err != nil {
		return PowerSimulationResult{}, err
	}

	blocks, strata, stratumGroups, stratumWeights, err := preparePilotBlocks(clusters, normCfg.StratumWeights, normCfg.Alternative)
	if err != nil {
		return PowerSimulationResult{}, err
	}

	seedRoot := derivePowerSeed(normCfg.Seed, "root")
	seedDigest := hex.EncodeToString(seedRoot[:])

	candidates := make([]SampleSizePowerEstimate, 0, len(normCfg.CandidateSampleSizes))
	selectedN := 0
	achieved := false

	for _, n := range normCfg.CandidateSampleSizes {
		est := simulatePowerForN(blocks, strata, stratumGroups, stratumWeights, n, normCfg)
		candidates = append(candidates, est)
		if !achieved && est.MeetsTargetPower {
			selectedN = n
			achieved = true
		}
	}

	return PowerSimulationResult{
		TrialsPerN:          normCfg.TrialsPerN,
		Seed:                normCfg.Seed,
		SeedDigest:          seedDigest,
		Alpha:               normCfg.Alpha,
		FamilySize:          normCfg.FamilySize,
		TargetPower:         normCfg.TargetPower,
		Margins:             normCfg.Margins,
		PilotClusterCount:   len(blocks),
		PilotStrata:         strata,
		Candidates:          candidates,
		SelectedN:           selectedN,
		AchievedTargetPower: achieved,
	}, nil
}

func normalizePowerConfig(cfg PowerSimulationConfig) (PowerSimulationConfig, error) {
	out := cfg
	if len(out.CandidateSampleSizes) == 0 {
		out.CandidateSampleSizes = []int{12, 16, 24, 32, 48, 64, 96}
	}
	seenN := make(map[int]struct{}, len(out.CandidateSampleSizes))
	cleanedN := make([]int, 0, len(out.CandidateSampleSizes))
	for _, n := range out.CandidateSampleSizes {
		if n <= 1 {
			return PowerSimulationConfig{}, fmt.Errorf("%w: candidate sample size N=%d must be >= 2", ErrInvalidPowerConfig, n)
		}
		if _, dup := seenN[n]; dup {
			continue
		}
		seenN[n] = struct{}{}
		cleanedN = append(cleanedN, n)
	}
	slices.Sort(cleanedN)
	out.CandidateSampleSizes = cleanedN

	if out.TrialsPerN == 0 {
		out.TrialsPerN = MinPowerTrialsPerN
	}
	if out.TrialsPerN < MinPowerTrialsPerN {
		return PowerSimulationConfig{}, fmt.Errorf("%w: trials_per_n=%d must be >= %d", ErrInvalidPowerConfig, out.TrialsPerN, MinPowerTrialsPerN)
	}
	if out.Seed == "" {
		out.Seed = DefaultPowerSeed
	}
	if out.Alpha == 0 {
		out.Alpha = stats.DefaultBootstrapAlpha
	}
	if math.IsNaN(out.Alpha) || math.IsInf(out.Alpha, 0) || out.Alpha <= 0 || out.Alpha >= 1 {
		return PowerSimulationConfig{}, fmt.Errorf("%w: alpha=%v outside (0,1)", ErrInvalidPowerConfig, out.Alpha)
	}
	if out.FamilySize == 0 {
		out.FamilySize = DefaultDecisionFamilySize
	}
	if out.FamilySize < 1 {
		return PowerSimulationConfig{}, fmt.Errorf("%w: family_size=%d must be >= 1", ErrInvalidPowerConfig, out.FamilySize)
	}
	if out.TargetPower == 0 {
		out.TargetPower = DefaultPowerTarget
	}
	if math.IsNaN(out.TargetPower) || math.IsInf(out.TargetPower, 0) || out.TargetPower <= 0 || out.TargetPower > 1 {
		return PowerSimulationConfig{}, fmt.Errorf("%w: target_power=%v outside (0,1]", ErrInvalidPowerConfig, out.TargetPower)
	}
	if out.Margins == (DecisionMargins{}) {
		out.Margins = DefaultDecisionMargins()
	}
	if err := out.Margins.Validate(); err != nil {
		return PowerSimulationConfig{}, err
	}
	for s, w := range out.StratumWeights {
		if math.IsNaN(w) || math.IsInf(w, 0) || w <= 0 {
			return PowerSimulationConfig{}, fmt.Errorf("%w: invalid stratum weight for %q: %v", ErrInvalidPowerConfig, s, w)
		}
	}
	return out, nil
}

func preparePilotBlocks(
	clusters []stats.WorldCluster,
	customWeights map[string]float64,
	alt *AlternativeTargets,
) ([]pilotBlockContrasts, []string, [][]int, []float64, error) {
	blocks := make([]pilotBlockContrasts, len(clusters))
	byStratum := make(map[string][]int)

	for i, c := range clusters {
		ovlDecomp, err := stats.DecomposeMobius(c.DamagedOverlap)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		gDmg := c.DamagedOverlap[0b1111] - c.DamagedPrivate[0b1111]
		gCln := 0.0
		if c.HasClean {
			gCln = c.CleanOverlap[0b1111] - c.CleanPrivate[0b1111]
		}
		w := c.Weight
		if w <= 0 {
			w = 1.0
		}
		blocks[i] = pilotBlockContrasts{
			familyID:     c.FamilyID,
			stratum:      c.Stratum,
			weight:       w,
			surplusOvl:   ovlDecomp.Surplus,
			overlapGain:  gDmg,
			damageAdv:    gDmg - gCln,
			healthyDrop:  c.ExtraMetrics["healthy_service_drop"],
			unsupRise:    c.ExtraMetrics["unsupported_rate_rise"],
			ovlBeatsBase: c.DamagedOverlap[0b1111] - ovlDecomp.Baseline,
		}
		byStratum[c.Stratum] = append(byStratum[c.Stratum], i)
	}

	strata := slices.Sorted(maps.Keys(byStratum))
	if len(customWeights) > 0 {
		for _, s := range strata {
			if _, ok := customWeights[s]; !ok {
				return nil, nil, nil, nil, fmt.Errorf("%w: missing stratum weight for %q", ErrInvalidPowerConfig, s)
			}
		}
		for s := range customWeights {
			if _, ok := byStratum[s]; !ok {
				return nil, nil, nil, nil, fmt.Errorf("%w: unknown stratum %q in stratum_weights", ErrInvalidPowerConfig, s)
			}
		}
	}

	stratumGroups := make([][]int, len(strata))
	stratumWeights := make([]float64, len(strata))
	totalSW := 0.0
	for h, s := range strata {
		idxs := slices.Clone(byStratum[s])
		slices.SortFunc(idxs, func(a, b int) int {
			if blocks[a].familyID < blocks[b].familyID {
				return -1
			}
			if blocks[a].familyID > blocks[b].familyID {
				return 1
			}
			return 0
		})
		stratumGroups[h] = idxs
		if len(customWeights) > 0 {
			stratumWeights[h] = customWeights[s]
		} else {
			stratumWeights[h] = float64(len(idxs))
		}
		totalSW += stratumWeights[h]
	}
	for h := range stratumWeights {
		stratumWeights[h] /= totalSW
	}

	if alt != nil {
		// Compute empirical pilot weighted means and recenter blocks to target alternative.
		var curS, curG, curR, curH, curU float64
		for h, group := range stratumGroups {
			sw := stratumWeights[h]
			localW := 0.0
			for _, idx := range group {
				localW += blocks[idx].weight
			}
			for _, idx := range group {
				frac := sw * (blocks[idx].weight / localW)
				curS += frac * blocks[idx].surplusOvl
				curG += frac * blocks[idx].overlapGain
				curR += frac * blocks[idx].damageAdv
				curH += frac * blocks[idx].healthyDrop
				curU += frac * blocks[idx].unsupRise
			}
		}
		for i := range blocks {
			if alt.SurplusOverlap != nil {
				blocks[i].surplusOvl += *alt.SurplusOverlap - curS
			}
			if alt.OverlapGain != nil {
				blocks[i].overlapGain += *alt.OverlapGain - curG
			}
			if alt.DamageAdvantage != nil {
				blocks[i].damageAdv += *alt.DamageAdvantage - curR
			}
			if alt.HealthyServiceDrop != nil {
				blocks[i].healthyDrop += *alt.HealthyServiceDrop - curH
			}
			if alt.UnsupportedRateRise != nil {
				blocks[i].unsupRise += *alt.UnsupportedRateRise - curU
			}
		}
	}

	return blocks, strata, stratumGroups, stratumWeights, nil
}

func simulatePowerForN(
	blocks []pilotBlockContrasts,
	strata []string,
	stratumGroups [][]int,
	stratumWeights []float64,
	n int,
	cfg PowerSimulationConfig,
) SampleSizePowerEstimate {
	allocs := allocateStratumCounts(n, stratumWeights)
	df := max(1, n-len(strata))
	bonfAlpha := cfg.Alpha / float64(cfg.FamilySize)
	crit := studentTQuantile(1.0-bonfAlpha, df)

	rng := rand.New(rand.NewChaCha8(derivePowerSeed(cfg.Seed, fmt.Sprintf("n=%d", n))))
	trials := cfg.TrialsPerN

	var (
		jointPass, passS, passG, passR, passH, passU int
		sumMeanS, sumMeanG, sumMeanR, sumMeanH, sumMeanU float64
	)

	drawn := make([]pilotBlockContrasts, 0, n)
	for range trials {
		var meanS, meanG, meanR, meanH, meanU, meanBase float64
		var varS, varG, varR, varH, varU float64

		pooledMode := false
		for _, nh := range allocs {
			if nh < 2 {
				pooledMode = true
				break
			}
		}

		drawn = drawn[:0]
		for h, group := range stratumGroups {
			nh := allocs[h]
			if nh == 0 {
				continue
			}
			sw := stratumWeights[h]
			stratumItems := make([]pilotBlockContrasts, nh)
			var wSum, sS, sG, sR, sH, sU, sB float64
			for k := range nh {
				pick := blocks[group[rng.IntN(len(group))]]
				stratumItems[k] = pick
				drawn = append(drawn, pick)
				wSum += pick.weight
			}
			for _, item := range stratumItems {
				wi := item.weight / wSum
				sS += wi * item.surplusOvl
				sG += wi * item.overlapGain
				sR += wi * item.damageAdv
				sH += wi * item.healthyDrop
				sU += wi * item.unsupRise
				sB += wi * item.ovlBeatsBase
			}
			meanS += sw * sS
			meanG += sw * sG
			meanR += sw * sR
			meanH += sw * sH
			meanU += sw * sU
			meanBase += sw * sB

			if !pooledMode {
				var dS2, dG2, dR2, dH2, dU2 float64
				for _, item := range stratumItems {
					dS := item.surplusOvl - sS
					dG := item.overlapGain - sG
					dR := item.damageAdv - sR
					dH := item.healthyDrop - sH
					dU := item.unsupRise - sU
					dS2 += dS * dS
					dG2 += dG * dG
					dR2 += dR * dR
					dH2 += dH * dH
					dU2 += dU * dU
				}
				denom := float64(nh) * float64(nh-1)
				sw2 := sw * sw
				varS += sw2 * (dS2 / denom)
				varG += sw2 * (dG2 / denom)
				varR += sw2 * (dR2 / denom)
				varH += sw2 * (dH2 / denom)
				varU += sw2 * (dU2 / denom)
			}
		}

		if pooledMode && len(drawn) > 1 {
			var dS2, dG2, dR2, dH2, dU2 float64
			for _, item := range drawn {
				dS := item.surplusOvl - meanS
				dG := item.overlapGain - meanG
				dR := item.damageAdv - meanR
				dH := item.healthyDrop - meanH
				dU := item.unsupRise - meanU
				dS2 += dS * dS
				dG2 += dG * dG
				dR2 += dR * dR
				dH2 += dH * dH
				dU2 += dU * dU
			}
			denom := float64(len(drawn)) * float64(len(drawn)-1)
			varS = dS2 / denom
			varG = dG2 / denom
			varR = dR2 / denom
			varH = dH2 / denom
			varU = dU2 / denom
		}

		seS := math.Sqrt(max(0, varS))
		seG := math.Sqrt(max(0, varG))
		seR := math.Sqrt(max(0, varR))
		seH := math.Sqrt(max(0, varH))
		seU := math.Sqrt(max(0, varU))

		okS := (meanS-crit*seS) > cfg.Margins.MinSurplusOverlap && meanBase > 0
		okG := (meanG - crit*seG) > cfg.Margins.MinOverlapGain
		okR := (meanR-crit*seR) > cfg.Margins.MinDamageAdvantage && meanG > 0
		okH := (meanH + crit*seH) <= cfg.Margins.MaxHealthyDrop
		okU := (meanU + crit*seU) <= cfg.Margins.MaxUnsupportedRise

		if okS {
			passS++
		}
		if okG {
			passG++
		}
		if okR {
			passR++
		}
		if okH {
			passH++
		}
		if okU {
			passU++
		}
		if okS && okG && okR && okH && okU {
			jointPass++
		}

		sumMeanS += meanS
		sumMeanG += meanG
		sumMeanR += meanR
		sumMeanH += meanH
		sumMeanU += meanU
	}

	invT := 1.0 / float64(trials)
	jp := float64(jointPass) * invT
	return SampleSizePowerEstimate{
		SampleSizeN:              n,
		JointPower:               jp,
		SurplusOverlapPower:      float64(passS) * invT,
		OverlapGainPower:         float64(passG) * invT,
		DamageAdvantagePower:     float64(passR) * invT,
		HealthyNonInferiorPower:  float64(passH) * invT,
		UnsupportedNonWorsePower: float64(passU) * invT,
		MeanSurplusOverlap:       sumMeanS * invT,
		MeanOverlapGain:          sumMeanG * invT,
		MeanDamageAdvantage:      sumMeanR * invT,
		MeanHealthyServiceDrop:   sumMeanH * invT,
		MeanUnsupportedRateRise:  sumMeanU * invT,
		MeetsTargetPower:         jp >= cfg.TargetPower,
	}
}

func allocateStratumCounts(totalN int, weights []float64) []int {
	H := len(weights)
	alloc := make([]int, H)
	if H == 0 {
		return alloc
	}
	if totalN <= H {
		for i := range totalN {
			alloc[i] = 1
		}
		return alloc
	}

	type remEntry struct {
		idx int
		rem float64
	}
	rems := make([]remEntry, H)
	assigned := 0
	for h, w := range weights {
		exact := float64(totalN) * w
		base := int(math.Floor(exact))
		if base < 1 {
			base = 1
		}
		alloc[h] = base
		assigned += base
		rems[h] = remEntry{idx: h, rem: exact - float64(base)}
	}
	for assigned < totalN {
		bestH := 0
		for h := 1; h < H; h++ {
			if rems[h].rem > rems[bestH].rem {
				bestH = h
			}
		}
		alloc[bestH]++
		rems[bestH].rem -= 1.0
		assigned++
	}
	for assigned > totalN {
		bestH := -1
		for h := range H {
			if alloc[h] > 1 && (bestH == -1 || alloc[h] > alloc[bestH]) {
				bestH = h
			}
		}
		if bestH == -1 {
			break
		}
		alloc[bestH]--
		assigned--
	}
	return alloc
}

func derivePowerSeed(seed, label string) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(powerSeedDomain))
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], uint64(len(seed)))
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte(seed))
	binary.BigEndian.PutUint64(buf[:], uint64(len(label)))
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte(label))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

// studentTQuantile returns the p-quantile of Student's t distribution with df > 0.
func studentTQuantile(p float64, df int) float64 {
	if df >= 500 {
		return normalQuantile(p)
	}
	if p <= 0.5 {
		return -studentTQuantile(1.0-p, df)
	}
	// Find upper bound where CDF >= p, then bisect using regularized incomplete beta.
	lo, hi := 0.0, 20.0
	for studentTCDF(hi, df) < p {
		hi *= 2.0
		if hi > 1e6 {
			break
		}
	}
	for range 80 {
		mid := 0.5 * (lo + hi)
		if studentTCDF(mid, df) < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi)
}

func studentTCDF(t float64, df int) float64 {
	v := float64(df)
	x := v / (v + t*t)
	ib := regIncompleteBeta(0.5*v, 0.5, x)
	if t >= 0 {
		return 1.0 - 0.5*ib
	}
	return 0.5 * ib
}

func normalQuantile(p float64) float64 {
	// Invert 0.5 * erfc(-z / sqrt(2)) = p via bisection for full float64 precision.
	lo, hi := -10.0, 10.0
	for range 80 {
		mid := 0.5 * (lo + hi)
		cdf := 0.5 * math.Erfc(-mid/math.Sqrt2)
		if cdf < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return 0.5 * (lo + hi)
}

func regIncompleteBeta(a, b, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	lgab, _ := math.Lgamma(a + b)
	lga, _ := math.Lgamma(a)
	lgb, _ := math.Lgamma(b)
	bt := math.Exp(lgab - lga - lgb + a*math.Log(x) + b*math.Log1p(-x))
	if x < (a+1.0)/(a+b+2.0) {
		return bt * betaContinuedFraction(a, b, x) / a
	}
	return 1.0 - bt*betaContinuedFraction(b, a, 1.0-x)/b
}

func betaContinuedFraction(a, b, x float64) float64 {
	const (
		maxIter = 500
		eps     = 1e-15
		fpmin   = 1e-300
	)
	qab := a + b
	qap := a + 1.0
	qam := a - 1.0
	c := 1.0
	d := 1.0 - qab*x/qap
	if math.Abs(d) < fpmin {
		d = fpmin
	}
	d = 1.0 / d
	h := d
	for m := 1; m <= maxIter; m++ {
		mf := float64(m)
		m2 := 2.0 * mf
		aa := mf * (b - mf) * x / ((qam + m2) * (a + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpmin {
			d = fpmin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpmin {
			c = fpmin
		}
		d = 1.0 / d
		h *= d * c

		aa = -(a + mf) * (qab + mf) * x / ((a + m2) * (qap + m2))
		d = 1.0 + aa*d
		if math.Abs(d) < fpmin {
			d = fpmin
		}
		c = 1.0 + aa/c
		if math.Abs(c) < fpmin {
			c = fpmin
		}
		d = 1.0 / d
		del := d * c
		h *= del
		if math.Abs(del-1.0) <= eps {
			break
		}
	}
	return h
}

// PaidCallBudgetConfig configures the exact Pkg 08 live paid-call upper bound
// calculator from protocol.md §3.
type PaidCallBudgetConfig struct {
	WorldsN                          int     `json:"worlds_n"`
	ExecutionsPerTrace               int     `json:"executions_per_trace"` // 27 (distinct) or 32 (logical)
	ProbesPerWorld                   int     `json:"probes_per_world"`     // default 10
	PairedTracesPerWorld             int     `json:"paired_traces_per_world"` // default 2 (1 damaged + 1 clean)
	TurnsPerTrace                    int     `json:"turns_per_trace"`      // default 6
	ObserverStreamsPerTrace          int     `json:"observer_streams_per_trace"` // default 2 (P and A)
	ObserversPaid                    bool    `json:"observers_paid"`
	ControlsPaid                     bool    `json:"controls_paid"`
	SparseCompetitorExecutions       int     `json:"sparse_competitor_executions"` // default 1
	RepeatedReaderVotesPerProbe      int     `json:"repeated_reader_votes_per_probe"` // default 3
	ExtraBaselineCallsPerWorld       int     `json:"extra_baseline_calls_per_world"`
	MaxRetries                       int     `json:"max_retries"` // MUST be 0
	MaxInputTokensPerCall            int     `json:"max_input_tokens_per_call"`
	MaxOutputTokensPerCall           int     `json:"max_output_tokens_per_call"`
	MaxPeerBytesPerTurn              int     `json:"max_peer_bytes_per_turn"`
	CostPer1KTokensUSD               float64 `json:"cost_per_1k_tokens_usd,omitempty"`
}

// DefaultPaidCallBudgetConfig returns the protocol.md default Pkg 08 budget
// config for worldsN paired worlds at 27 distinct executions x 10 probes x 2 traces.
func DefaultPaidCallBudgetConfig(worldsN int) PaidCallBudgetConfig {
	b := spec.DefaultBudgets()
	return PaidCallBudgetConfig{
		WorldsN:                     worldsN,
		ExecutionsPerTrace:          stats.DistinctEndpointCount,
		ProbesPerWorld:              synth.NumProbes,
		PairedTracesPerWorld:        2,
		TurnsPerTrace:               synth.NumTurns,
		ObserverStreamsPerTrace:     synth.NumViews,
		ObserversPaid:               false,
		ControlsPaid:                false,
		SparseCompetitorExecutions:  1,
		RepeatedReaderVotesPerProbe: 3,
		ExtraBaselineCallsPerWorld:  0,
		MaxRetries:                  0,
		MaxInputTokensPerCall:       b.MaxInputTokens,
		MaxOutputTokensPerCall:      b.MaxOutputTokens,
		MaxPeerBytesPerTurn:         b.MaxPeerBytes,
	}
}

// PaidCallUpperBound records exact Pkg 08 per-world and study-wide paid request,
// observer/control/baseline, retry, token, and USD upper bounds.
type PaidCallUpperBound struct {
	WorldsN                          int     `json:"worlds_n"`
	ExecutionsPerTrace               int     `json:"executions_per_trace"`
	ProbesPerWorld                   int     `json:"probes_per_world"`
	PairedTracesPerWorld             int     `json:"paired_traces_per_world"`
	TurnsPerTrace                    int     `json:"turns_per_trace"`
	ObserverStreamsPerTrace          int     `json:"observer_streams_per_trace"`
	ObserversPaid                    bool    `json:"observers_paid"`
	ControlsPaid                     bool    `json:"controls_paid"`
	FreshReaderCallsPerWorld         int     `json:"fresh_reader_calls_per_world"`
	TotalFreshReaderCalls            int     `json:"total_fresh_reader_calls"`
	LogicalObserverCallsPerWorld     int     `json:"logical_observer_calls_per_world"`
	PaidObserverCallsPerWorld        int     `json:"paid_observer_calls_per_world"`
	LogicalControlCallsPerWorld      int     `json:"logical_control_calls_per_world"`
	PaidControlCallsPerWorld         int     `json:"paid_control_calls_per_world"`
	SparseCompetitorCallsPerWorld    int     `json:"sparse_competitor_calls_per_world"`
	RepeatedReaderCallsPerWorld      int     `json:"repeated_reader_calls_per_world"`
	ExtraBaselineCallsPerWorld       int     `json:"extra_baseline_calls_per_world"`
	BaselineCallsPerWorld            int     `json:"baseline_calls_per_world"`
	PaidCallsPerWorld                int     `json:"paid_calls_per_world"`
	TotalLogicalInvocationsPerWorld  int     `json:"total_logical_invocations_per_world"`
	TotalCallCeiling                 int     `json:"total_call_ceiling"`
	MaxRetries                       int     `json:"max_retries"`
	MaxInputTokensPerCall            int     `json:"max_input_tokens_per_call"`
	MaxOutputTokensPerCall           int     `json:"max_output_tokens_per_call"`
	MaxPeerBytesPerTurn              int     `json:"max_peer_bytes_per_turn"`
	MaxTotalInputTokens              int64   `json:"max_total_input_tokens"`
	MaxTotalOutputTokens             int64   `json:"max_total_output_tokens"`
	MaxTotalTokens                   int64   `json:"max_total_tokens"`
	EstimatedMaxUSD                  float64 `json:"estimated_max_usd,omitempty"`
}

// CalculatePkg08PaidCallBound computes exact Pkg 08 paid-call upper bounds:
//   - 540 fresh reader calls/world at 27 distinct executions x 10 probes x 2 paired traces
//   - 640 fresh reader calls/world at 32 logical executions x 10 probes x 2 paired traces
//   - Observer, control, sparse competitor, repeated-reader, and extra baseline calls
//   - Enforces MaxRetries == 0 and token/byte caps within spec.DefaultBudgets().
func CalculatePkg08PaidCallBound(cfg PaidCallBudgetConfig) (PaidCallUpperBound, error) {
	caps := spec.DefaultBudgets()
	if cfg.WorldsN <= 0 {
		return PaidCallUpperBound{}, fmt.Errorf("%w: worlds_n=%d must be >= 1", ErrInvalidBudgetConfig, cfg.WorldsN)
	}
	if cfg.ExecutionsPerTrace != stats.DistinctEndpointCount && cfg.ExecutionsPerTrace != stats.LogicalConditionCount {
		return PaidCallUpperBound{}, fmt.Errorf("%w: executions_per_trace=%d must be %d or %d",
			ErrInvalidBudgetConfig, cfg.ExecutionsPerTrace, stats.DistinctEndpointCount, stats.LogicalConditionCount)
	}
	probes := cfg.ProbesPerWorld
	if probes == 0 {
		probes = synth.NumProbes
	}
	if probes <= 0 || probes > caps.MaxProbes {
		return PaidCallUpperBound{}, fmt.Errorf("%w: probes_per_world=%d outside [1..%d]", ErrInvalidBudgetConfig, probes, caps.MaxProbes)
	}
	traces := cfg.PairedTracesPerWorld
	if traces == 0 {
		traces = 2
	}
	if traces < 2 {
		return PaidCallUpperBound{}, fmt.Errorf("%w: paired_traces_per_world=%d must be >= 2", ErrInvalidBudgetConfig, traces)
	}
	turns := cfg.TurnsPerTrace
	if turns == 0 {
		turns = synth.NumTurns
	}
	if turns <= 0 || turns > caps.MaxObservations {
		return PaidCallUpperBound{}, fmt.Errorf("%w: turns_per_trace=%d outside [1..%d]", ErrInvalidBudgetConfig, turns, caps.MaxObservations)
	}
	obsStreams := cfg.ObserverStreamsPerTrace
	if obsStreams == 0 {
		obsStreams = synth.NumViews
	}
	if obsStreams <= 0 || obsStreams > caps.MaxSlots {
		return PaidCallUpperBound{}, fmt.Errorf("%w: observer_streams_per_trace=%d outside [1..%d]", ErrInvalidBudgetConfig, obsStreams, caps.MaxSlots)
	}
	if cfg.MaxRetries != 0 {
		return PaidCallUpperBound{}, fmt.Errorf("%w: max_retries=%d must be 0 (never silently retry)", spec.ErrBudgetExceeded, cfg.MaxRetries)
	}
	if cfg.SparseCompetitorExecutions < 0 || cfg.RepeatedReaderVotesPerProbe < 0 || cfg.ExtraBaselineCallsPerWorld < 0 {
		return PaidCallUpperBound{}, fmt.Errorf("%w: negative baseline execution/vote counts", ErrInvalidBudgetConfig)
	}
	inCap := cfg.MaxInputTokensPerCall
	if inCap == 0 {
		inCap = caps.MaxInputTokens
	}
	outCap := cfg.MaxOutputTokensPerCall
	if outCap == 0 {
		outCap = caps.MaxOutputTokens
	}
	peerCap := cfg.MaxPeerBytesPerTurn
	if peerCap == 0 {
		peerCap = caps.MaxPeerBytes
	}
	if inCap <= 0 || inCap > caps.MaxInputTokens {
		return PaidCallUpperBound{}, fmt.Errorf("%w: max_input_tokens_per_call=%d outside [1..%d]", spec.ErrBudgetExceeded, inCap, caps.MaxInputTokens)
	}
	if outCap <= 0 || outCap > caps.MaxOutputTokens {
		return PaidCallUpperBound{}, fmt.Errorf("%w: max_output_tokens_per_call=%d outside [1..%d]", spec.ErrBudgetExceeded, outCap, caps.MaxOutputTokens)
	}
	if peerCap <= 0 || peerCap > caps.MaxPeerBytes {
		return PaidCallUpperBound{}, fmt.Errorf("%w: max_peer_bytes_per_turn=%d outside [1..%d]", spec.ErrBudgetExceeded, peerCap, caps.MaxPeerBytes)
	}
	if math.IsNaN(cfg.CostPer1KTokensUSD) || math.IsInf(cfg.CostPer1KTokensUSD, 0) || cfg.CostPer1KTokensUSD < 0 {
		return PaidCallUpperBound{}, fmt.Errorf("%w: invalid cost_per_1k_tokens_usd=%v", ErrInvalidBudgetConfig, cfg.CostPer1KTokensUSD)
	}

	collapse, err := stats.EvaluateLogicalCollapse()
	if err != nil {
		return PaidCallUpperBound{}, err
	}
	activeControlSlotsPerTurn := 0
	if cfg.ExecutionsPerTrace == stats.DistinctEndpointCount {
		for _, g := range collapse.DistinctExecutions {
			activeControlSlotsPerTurn += g.ActiveCount
		}
	} else {
		for _, cond := range collapse.Conditions {
			activeControlSlotsPerTurn += countMaskBits(stats.MaskIndex(cond.Mask))
		}
	}

	freshReaderPerWorld := cfg.ExecutionsPerTrace * probes * traces
	totalFreshReader := cfg.WorldsN * freshReaderPerWorld

	logicalObsPerWorld := obsStreams * turns * traces
	paidObsPerWorld := 0
	if cfg.ObserversPaid {
		paidObsPerWorld = logicalObsPerWorld
	}

	// 2 passes per turn (Pass 1 private + Pass 2 exchange/revision) per active control slot.
	logicalCtrlPerWorld := activeControlSlotsPerTurn * 2 * turns * traces
	paidCtrlPerWorld := 0
	if cfg.ControlsPaid {
		paidCtrlPerWorld = logicalCtrlPerWorld
	}

	sparseCallsPerWorld := cfg.SparseCompetitorExecutions * probes * traces
	repReaderCallsPerWorld := cfg.RepeatedReaderVotesPerProbe * probes * traces
	baselinePerWorld := sparseCallsPerWorld + repReaderCallsPerWorld + cfg.ExtraBaselineCallsPerWorld

	paidPerWorld := freshReaderPerWorld + paidObsPerWorld + paidCtrlPerWorld + baselinePerWorld
	logicalPerWorld := freshReaderPerWorld + logicalObsPerWorld + logicalCtrlPerWorld + baselinePerWorld
	totalCallCeiling := cfg.WorldsN * paidPerWorld

	maxInTok := int64(totalCallCeiling) * int64(inCap)
	maxOutTok := int64(totalCallCeiling) * int64(outCap)
	maxTotTok := maxInTok + maxOutTok
	usd := 0.0
	if cfg.CostPer1KTokensUSD > 0 {
		usd = cleanFloat(float64(maxTotTok) / 1000.0 * cfg.CostPer1KTokensUSD)
	}

	return PaidCallUpperBound{
		WorldsN:                         cfg.WorldsN,
		ExecutionsPerTrace:              cfg.ExecutionsPerTrace,
		ProbesPerWorld:                  probes,
		PairedTracesPerWorld:            traces,
		TurnsPerTrace:                   turns,
		ObserverStreamsPerTrace:         obsStreams,
		ObserversPaid:                   cfg.ObserversPaid,
		ControlsPaid:                    cfg.ControlsPaid,
		FreshReaderCallsPerWorld:        freshReaderPerWorld,
		TotalFreshReaderCalls:           totalFreshReader,
		LogicalObserverCallsPerWorld:    logicalObsPerWorld,
		PaidObserverCallsPerWorld:       paidObsPerWorld,
		LogicalControlCallsPerWorld:     logicalCtrlPerWorld,
		PaidControlCallsPerWorld:        paidCtrlPerWorld,
		SparseCompetitorCallsPerWorld:   sparseCallsPerWorld,
		RepeatedReaderCallsPerWorld:     repReaderCallsPerWorld,
		ExtraBaselineCallsPerWorld:      cfg.ExtraBaselineCallsPerWorld,
		BaselineCallsPerWorld:           baselinePerWorld,
		PaidCallsPerWorld:               paidPerWorld,
		TotalLogicalInvocationsPerWorld: logicalPerWorld,
		TotalCallCeiling:                totalCallCeiling,
		MaxRetries:                      0,
		MaxInputTokensPerCall:           inCap,
		MaxOutputTokensPerCall:          outCap,
		MaxPeerBytesPerTurn:             peerCap,
		MaxTotalInputTokens:             maxInTok,
		MaxTotalOutputTokens:            maxOutTok,
		MaxTotalTokens:                  maxTotTok,
		EstimatedMaxUSD:                 usd,
	}, nil
}

// Validate verifies exact mathematical invariants and fail-closed budget limits on b.
func (b PaidCallUpperBound) Validate() error {
	caps := spec.DefaultBudgets()
	if b.WorldsN <= 0 {
		return fmt.Errorf("%w: worlds_n=%d must be >= 1", ErrInvalidManifest, b.WorldsN)
	}
	if b.ExecutionsPerTrace != stats.DistinctEndpointCount && b.ExecutionsPerTrace != stats.LogicalConditionCount {
		return fmt.Errorf("%w: executions_per_trace=%d must be 27 or 32", ErrInvalidManifest, b.ExecutionsPerTrace)
	}
	if b.ProbesPerWorld <= 0 || b.PairedTracesPerWorld < 2 || b.TurnsPerTrace <= 0 || b.ObserverStreamsPerTrace <= 0 {
		return fmt.Errorf("%w: invalid probe/trace/turn/observer dimensions in paid call budget", ErrInvalidManifest)
	}
	wantFresh := b.ExecutionsPerTrace * b.ProbesPerWorld * b.PairedTracesPerWorld
	if b.FreshReaderCallsPerWorld != wantFresh || b.TotalFreshReaderCalls != b.WorldsN*wantFresh {
		return fmt.Errorf("%w: fresh reader call count mismatch (got %d/world, total %d; want %d/world, total %d)",
			ErrInvalidManifest, b.FreshReaderCallsPerWorld, b.TotalFreshReaderCalls, wantFresh, b.WorldsN*wantFresh)
	}
	if b.MaxRetries != 0 {
		return fmt.Errorf("%w: max_retries=%d must be 0", spec.ErrBudgetExceeded, b.MaxRetries)
	}
	if b.MaxInputTokensPerCall <= 0 || b.MaxInputTokensPerCall > caps.MaxInputTokens ||
		b.MaxOutputTokensPerCall <= 0 || b.MaxOutputTokensPerCall > caps.MaxOutputTokens ||
		b.MaxPeerBytesPerTurn <= 0 || b.MaxPeerBytesPerTurn > caps.MaxPeerBytes {
		return fmt.Errorf("%w: token/byte cap exceeds spec.DefaultBudgets()", spec.ErrBudgetExceeded)
	}
	wantBaseline := b.SparseCompetitorCallsPerWorld + b.RepeatedReaderCallsPerWorld + b.ExtraBaselineCallsPerWorld
	if b.BaselineCallsPerWorld != wantBaseline {
		return fmt.Errorf("%w: baseline_calls_per_world %d != sum %d", ErrInvalidManifest, b.BaselineCallsPerWorld, wantBaseline)
	}
	wantPaid := b.FreshReaderCallsPerWorld + b.PaidObserverCallsPerWorld + b.PaidControlCallsPerWorld + b.BaselineCallsPerWorld
	if b.PaidCallsPerWorld != wantPaid || b.TotalCallCeiling != b.WorldsN*wantPaid {
		return fmt.Errorf("%w: total_call_ceiling mismatch", ErrInvalidManifest)
	}
	if b.MaxTotalInputTokens != int64(b.TotalCallCeiling)*int64(b.MaxInputTokensPerCall) ||
		b.MaxTotalOutputTokens != int64(b.TotalCallCeiling)*int64(b.MaxOutputTokensPerCall) ||
		b.MaxTotalTokens != b.MaxTotalInputTokens+b.MaxTotalOutputTokens {
		return fmt.Errorf("%w: total token ceiling mismatch", ErrInvalidManifest)
	}
	return nil
}
