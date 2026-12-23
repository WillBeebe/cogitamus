package manifest

import (
	"fmt"
	"maps"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/resilience/eval/stats"
)

const (
	// DefaultBootstrapSeed pins a reproducible domain seed for cluster bootstrap.
	DefaultBootstrapSeed = "cogitamus-resilience-pkg05-bootstrap-v1"

	// DefaultDecisionFamilySize is the 5-hypothesis preregistered decision family:
	// S(overlap) > +3pp, G > +2pp, R > 0pp, healthy_drop <= 1pp, unsupported_rise <= 1pp.
	DefaultDecisionFamilySize = 5
)

// UncertaintyConfig configures >=10,000-resample stratified cluster bootstrap,
// Bonferroni simultaneous decision rules, and conservative rare/zero failure bounds.
type UncertaintyConfig struct {
	Resamples           int                   `json:"resamples"`
	Seed                string                `json:"seed"`
	Alpha               float64               `json:"alpha"`
	FamilySize          int                   `json:"family_size"`
	StratumWeights      map[string]float64    `json:"stratum_weights,omitempty"`
	DecisionOptions     stats.DecisionOptions `json:"-"`
	UseSimpleCompetitor bool                  `json:"use_simple_competitor"`
	UseServiceDeficit   bool                  `json:"use_service_deficit"`
	MaxRareFailureUpper float64               `json:"max_rare_failure_upper"`
}

// DefaultUncertaintyConfig returns the protocol.md default uncertainty settings
// (>=10,000 resamples, alpha=0.05, Bonferroni family size 5).
func DefaultUncertaintyConfig() UncertaintyConfig {
	return UncertaintyConfig{
		Resamples:       stats.DefaultBootstrapResamples,
		Seed:            DefaultBootstrapSeed,
		Alpha:           stats.DefaultBootstrapAlpha,
		FamilySize:      DefaultDecisionFamilySize,
		DecisionOptions: stats.DefaultDecisionOptions(),
	}
}

// ExploratoryInterval summarizes unadjusted two-sided bootstrap quantiles
// alongside the point estimate and bootstrap standard error.
type ExploratoryInterval struct {
	Name          string  `json:"name"`
	Estimate      float64 `json:"estimate"`
	BootstrapMean float64 `json:"bootstrap_mean"`
	BootstrapSE   float64 `json:"bootstrap_se"`
	TwoSidedLower float64 `json:"two_sided_lower"`
	TwoSidedUpper float64 `json:"two_sided_upper"`
	Alpha         float64 `json:"alpha"`
}

// UncertaintySummary packages the >=10,000-resample stratified cluster bootstrap,
// conservative Clopper-Pearson / Rule-of-3 failure bounds, preregistered decision
// evaluation, and unadjusted two-sided exploratory intervals.
type UncertaintySummary struct {
	Bootstrap            stats.BootstrapResult          `json:"bootstrap"`
	RareFailures         stats.RareFailureSummary       `json:"rare_failures"`
	Decision             stats.DecisionReport           `json:"decision"`
	ExploratoryIntervals map[string]ExploratoryInterval `json:"exploratory_intervals"`
}

// EvaluateStudyUncertainty runs >=10,000-resample stratified cluster bootstrap
// via eval/stats.BootstrapFactorial, evaluates simultaneous one-sided 95%
// Bonferroni bounds via eval/stats.EvaluateDecisionRules, computes conservative
// cluster-level rare/zero failure bounds via eval/stats.ComputeRareFailureBounds,
// and reports unadjusted two-sided intervals for exploration.
func normalizeUncertaintyConfig(cfg UncertaintyConfig) UncertaintyConfig {
	out := cfg
	if out.Resamples == 0 {
		out.Resamples = stats.DefaultBootstrapResamples
	}
	if out.Seed == "" {
		out.Seed = DefaultBootstrapSeed
	}
	if out.Alpha == 0 {
		out.Alpha = stats.DefaultBootstrapAlpha
	}
	if out.FamilySize == 0 {
		out.FamilySize = DefaultDecisionFamilySize
	}
	if out.StratumWeights != nil {
		out.StratumWeights = maps.Clone(out.StratumWeights)
	}
	return out
}

func EvaluateStudyUncertainty(rows []WorldPairedRow, cfg UncertaintyConfig, frozen *FrozenCompetitors) (UncertaintySummary, error) {
	cfg = normalizeUncertaintyConfig(cfg)
	if cfg.Resamples < stats.MinBootstrapResamples {
		return UncertaintySummary{}, fmt.Errorf("%w: resamples=%d must be >= %d",
			stats.ErrInvalidBootstrapConfig, cfg.Resamples, stats.MinBootstrapResamples)
	}

	clusters, failureClusters, err := BuildWorldClusters(rows, frozen)
	if err != nil {
		return UncertaintySummary{}, err
	}

	bootCfg := stats.BootstrapConfig{
		Resamples:      cfg.Resamples,
		Seed:           cfg.Seed,
		Alpha:          cfg.Alpha,
		FamilySize:     cfg.FamilySize,
		StratumWeights: maps.Clone(cfg.StratumWeights),
	}
	bootRes, err := stats.BootstrapFactorial(bootCfg, clusters)
	if err != nil {
		return UncertaintySummary{}, err
	}

	rareSummary, err := stats.ComputeRareFailureBounds(failureClusters, cfg.Alpha, cfg.FamilySize)
	if err != nil {
		return UncertaintySummary{}, err
	}

	decOpts := cfg.DecisionOptions
	if decOpts == (stats.DecisionOptions{}) {
		decOpts = stats.DefaultDecisionOptions()
	}
	if decOpts.HealthyDropKey == "" {
		decOpts.HealthyDropKey = "healthy_service_drop"
	}
	if decOpts.UnsupportedRiseKey == "" {
		decOpts.UnsupportedRiseKey = "unsupported_rate_rise"
	}
	if cfg.UseSimpleCompetitor && decOpts.SimpleCompetitorKey == "" {
		decOpts.SimpleCompetitorKey = "joint_minus_simple_competitor"
	}
	if cfg.UseServiceDeficit && decOpts.ServiceDeficitKey == "" {
		decOpts.ServiceDeficitKey = "service_deficit_delta"
	}
	decOpts.RareFailureSummary = &rareSummary
	if cfg.MaxRareFailureUpper > 0 {
		decOpts.MaxRareFailureUpper = cfg.MaxRareFailureUpper
	}

	decReport := stats.EvaluateDecisionRules(bootRes, decOpts)

	exploratory := make(map[string]ExploratoryInterval, len(bootRes.ExtraContrasts)+5)
	addInterval := func(ci stats.ContrastInterval) {
		exploratory[ci.Name] = ExploratoryInterval{
			Name:          ci.Name,
			Estimate:      ci.Estimate,
			BootstrapMean: ci.BootstrapMean,
			BootstrapSE:   ci.BootstrapSE,
			TwoSidedLower: ci.TwoSidedLowerUnadjusted,
			TwoSidedUpper: ci.TwoSidedUpperUnadjusted,
			Alpha:         ci.Alpha,
		}
	}
	addInterval(bootRes.SurplusPrivate)
	addInterval(bootRes.SurplusOverlap)
	addInterval(bootRes.OverlapGain)
	if bootRes.CleanOverlapGain != nil {
		addInterval(*bootRes.CleanOverlapGain)
	}
	if bootRes.DamageAdvantage != nil {
		addInterval(*bootRes.DamageAdvantage)
	}
	for _, key := range slices.Sorted(maps.Keys(bootRes.ExtraContrasts)) {
		addInterval(bootRes.ExtraContrasts[key])
	}

	return UncertaintySummary{
		Bootstrap:            bootRes,
		RareFailures:         rareSummary,
		Decision:             decReport,
		ExploratoryIntervals: exploratory,
	}, nil
}
