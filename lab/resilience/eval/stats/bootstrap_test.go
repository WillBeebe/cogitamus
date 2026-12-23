package stats

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/resilience/sealed"
)

func makeClusterScores(base, singletonGain, privSurplus, ovlExtra float64) (priv, ovl [MaskCount]float64) {
	for i := range MaskCount {
		s := base
		bitsSet := 0
		for b := range 4 {
			if i&(1<<b) != 0 {
				s += singletonGain
				bitsSet++
			}
		}
		priv[i] = s
		ovl[i] = s
	}
	priv[0b1111] += privSurplus
	ovl[0b1111] += privSurplus + ovlExtra
	return priv, ovl
}

func makeSampleStudyClusters() []WorldCluster {
	// 24 independent world families across 2 strata ("cam_a", "cam_b"),
	// showing strong superadditivity S(overlap) > +3, overlap gain G > +2,
	// positive damage advantage R > 0, and non-inferior healthy/unsupported rates.
	clusters := make([]WorldCluster, 0, 24)
	for i := range 24 {
		stratum := "cam_a"
		if i >= 12 {
			stratum = "cam_b"
		}
		jitter := float64(i%5) - 2.0 // [-2, -1, 0, 1, 2]
		dmgPriv, dmgOvl := makeClusterScores(40.0+jitter, 2.5, 4.0, 5.5+0.4*jitter)
		clnPriv, clnOvl := makeClusterScores(80.0+0.5*jitter, 1.5, 1.0, 1.0+0.2*jitter)
		clusters = append(clusters, WorldCluster{
			FamilyID:       fmt.Sprintf("family-%02d", i),
			Stratum:        stratum,
			DamagedPrivate: dmgPriv,
			DamagedOverlap: dmgOvl,
			HasClean:       true,
			CleanPrivate:   clnPriv,
			CleanOverlap:   clnOvl,
			ExtraMetrics: map[string]float64{
				"healthy_service_drop":  0.2 + 0.1*jitter,
				"unsupported_rate_rise": 0.1 + 0.05*jitter,
			},
		})
	}
	return clusters
}

func TestBootstrapDeterminismOrderInvarianceAndBonferroni(t *testing.T) {
	clusters := makeSampleStudyClusters()
	cfg := BootstrapConfig{
		Resamples:  DefaultBootstrapResamples,
		Seed:       "confirmation-manifest-seed-v1",
		Alpha:      0.05,
		FamilySize: 5,
		StratumWeights: map[string]float64{
			"cam_a": 0.5,
			"cam_b": 0.5,
		},
	}

	res1, err := BootstrapFactorial(cfg, clusters)
	if err != nil {
		t.Fatalf("BootstrapFactorial(1): %v", err)
	}
	if res1.Resamples != 10_000 {
		t.Fatalf("Resamples = %d, want 10000", res1.Resamples)
	}
	if res1.BonferroniAlpha != 0.01 {
		t.Fatalf("BonferroniAlpha = %v, want 0.01", res1.BonferroniAlpha)
	}

	// Permute input order and confirm bit-for-bit identical output.
	permuted := slices.Clone(clusters)
	slices.Reverse(permuted)
	res2, err := BootstrapFactorial(cfg, permuted)
	if err != nil {
		t.Fatalf("BootstrapFactorial(2): %v", err)
	}
	if res1.SeedDigest != res2.SeedDigest ||
		res1.SurplusOverlap != res2.SurplusOverlap ||
		res1.OverlapGain != res2.OverlapGain ||
		*res1.DamageAdvantage != *res2.DamageAdvantage {
		t.Fatalf("bootstrap was not order-invariant:\nres1=%+v\nres2=%+v", res1, res2)
	}

	// Different seed must produce different bootstrap distribution.
	otherCfg := cfg
	otherCfg.Seed = "different-seed"
	res3, err := BootstrapFactorial(otherCfg, clusters)
	if err != nil {
		t.Fatalf("BootstrapFactorial(other seed): %v", err)
	}
	if res3.SeedDigest == res1.SeedDigest {
		t.Fatal("different seed yielded identical SeedDigest")
	}
	if res3.OverlapGain.BootstrapMean == res1.OverlapGain.BootstrapMean &&
		res3.OverlapGain.BootstrapSE == res1.OverlapGain.BootstrapSE {
		t.Fatal("different seed yielded identical bootstrap distribution")
	}

	// Compare FamilySize=1 vs FamilySize=5: larger family must yield more
	// conservative (wider) one-sided Bonferroni bounds, and for K>=2 the
	// one-sided Bonferroni lower bound is <= unadjusted two-sided lower bound.
	cfgK1 := cfg
	cfgK1.FamilySize = 1
	resK1, err := BootstrapFactorial(cfgK1, clusters)
	if err != nil {
		t.Fatalf("BootstrapFactorial(K=1): %v", err)
	}
	if res1.OverlapGain.OneSidedLowerBonferroni > resK1.OverlapGain.OneSidedLowerBonferroni {
		t.Fatalf("K=5 lower bound (%v) > K=1 lower bound (%v)",
			res1.OverlapGain.OneSidedLowerBonferroni, resK1.OverlapGain.OneSidedLowerBonferroni)
	}
	if res1.OverlapGain.OneSidedUpperBonferroni < resK1.OverlapGain.OneSidedUpperBonferroni {
		t.Fatalf("K=5 upper bound (%v) < K=1 upper bound (%v)",
			res1.OverlapGain.OneSidedUpperBonferroni, resK1.OverlapGain.OneSidedUpperBonferroni)
	}
	if res1.OverlapGain.OneSidedLowerBonferroni > res1.OverlapGain.TwoSidedLowerUnadjusted {
		t.Fatalf("K=5 Bonferroni lower (%v) > unadjusted two-sided lower (%v)",
			res1.OverlapGain.OneSidedLowerBonferroni, res1.OverlapGain.TwoSidedLowerUnadjusted)
	}

	// Evaluate decision rules with zero-failure cluster bounds.
	zeroFailures := make([]FailureCluster, len(clusters))
	for i, c := range clusters {
		zeroFailures[i] = FailureCluster{ClusterID: c.FamilyID, Stratum: c.Stratum, Trials: 10, Failures: 0}
	}
	rare, err := ComputeRareFailureBounds(zeroFailures, 0.05, 5)
	if err != nil {
		t.Fatalf("ComputeRareFailureBounds: %v", err)
	}
	opts := DefaultDecisionOptions()
	opts.RareFailureSummary = &rare
	opts.MaxRareFailureUpper = 0.25
	report := EvaluateDecisionRules(res1, opts)
	if !report.Superadditive || !report.ExchangeAddsValue || !report.ResilienceImproved ||
		!report.HealthyNonInferior || !report.UnsupportedNonWorse || !report.RareFailureGatePass ||
		!report.WorthAdvancing {
		t.Fatalf("expected all decision gates to pass on synthetic positive study, got %+v (res: S_ovl=%+v G=%+v R=%+v)",
			report, res1.SurplusOverlap, res1.OverlapGain, res1.DamageAdvantage)
	}
}

func TestStratifiedWeightsAndScalarContrastsParity(t *testing.T) {
	// Two strata with unequal cluster counts (n1=2, n2=6) and equal stratum weights 0.5/0.5.
	// Clusters within each stratum have identical scores so every resample recovers exact 0.5*(10)+0.5*(30)=20.
	clusters := make([]WorldCluster, 0, 8)
	scalars := make([]ScalarCluster, 0, 8)
	for i := range 2 {
		priv, ovl := makeClusterScores(10, 0, 0, 4)
		id := fmt.Sprintf("s1-%d", i)
		clusters = append(clusters, WorldCluster{
			FamilyID: id, Stratum: "s1", DamagedPrivate: priv, DamagedOverlap: ovl,
		})
		scalars = append(scalars, ScalarCluster{
			FamilyID: id, Stratum: "s1", Metrics: map[string]float64{"baseline": 10, "gain": 4},
		})
	}
	for i := range 6 {
		priv, ovl := makeClusterScores(30, 0, 0, 8)
		id := fmt.Sprintf("s2-%d", i)
		clusters = append(clusters, WorldCluster{
			FamilyID: id, Stratum: "s2", DamagedPrivate: priv, DamagedOverlap: ovl,
		})
		scalars = append(scalars, ScalarCluster{
			FamilyID: id, Stratum: "s2", Metrics: map[string]float64{"baseline": 30, "gain": 8},
		})
	}

	cfg := BootstrapConfig{
		Seed:           "stratified-weights",
		StratumWeights: map[string]float64{"s1": 0.5, "s2": 0.5},
	}
	fac, err := BootstrapFactorial(cfg, clusters)
	if err != nil {
		t.Fatalf("BootstrapFactorial: %v", err)
	}
	if math.Abs(fac.PointDamaged.Overlap.Baseline-20.0) > 1e-12 {
		t.Fatalf("stratified baseline = %v, want 20.0", fac.PointDamaged.Overlap.Baseline)
	}
	if math.Abs(fac.OverlapGain.Estimate-6.0) > 1e-12 || fac.OverlapGain.BootstrapSE > 1e-12 {
		t.Fatalf("stratified gain = %+v, want exact 6.0 with 0 SE", fac.OverlapGain)
	}

	sc, err := BootstrapScalarContrasts(cfg, scalars)
	if err != nil {
		t.Fatalf("BootstrapScalarContrasts: %v", err)
	}
	if math.Abs(sc["baseline"].Estimate-20.0) > 1e-12 || math.Abs(sc["gain"].Estimate-6.0) > 1e-12 {
		t.Fatalf("scalar stratified mismatch: %+v", sc)
	}
}

func TestBootstrapValidationAndDecisionFailClosed(t *testing.T) {
	clusters := makeSampleStudyClusters()

	// Reject < 10,000 resamples.
	if _, err := BootstrapFactorial(BootstrapConfig{Resamples: 9999}, clusters); !errors.Is(err, ErrInvalidBootstrapConfig) {
		t.Fatalf("resamples=9999 error = %v, want ErrInvalidBootstrapConfig", err)
	}
	// Reject invalid alpha.
	if _, err := BootstrapFactorial(BootstrapConfig{Alpha: 1.2}, clusters); !errors.Is(err, ErrInvalidBootstrapConfig) {
		t.Fatalf("alpha=1.2 error = %v, want ErrInvalidBootstrapConfig", err)
	}
	// Reject missing stratum weight.
	if _, err := BootstrapFactorial(BootstrapConfig{StratumWeights: map[string]float64{"cam_a": 1}}, clusters); !errors.Is(err, ErrInvalidBootstrapConfig) {
		t.Fatalf("missing stratum weight error = %v, want ErrInvalidBootstrapConfig", err)
	}
	// Reject mixed HasClean.
	mixed := slices.Clone(clusters)
	mixed[0].HasClean = false
	if _, err := BootstrapFactorial(BootstrapConfig{}, mixed); !errors.Is(err, ErrInvalidCluster) {
		t.Fatalf("mixed HasClean error = %v, want ErrInvalidCluster", err)
	}
	// Reject duplicate FamilyID.
	dup := slices.Clone(clusters)
	dup[1].FamilyID = dup[0].FamilyID
	if _, err := BootstrapFactorial(BootstrapConfig{}, dup); !errors.Is(err, ErrInvalidCluster) {
		t.Fatalf("duplicate FamilyID error = %v, want ErrInvalidCluster", err)
	}

	// Verify fail-closed decision evaluation when safety contrasts are missing.
	noSafety := make([]WorldCluster, len(clusters))
	for i, c := range clusters {
		c.ExtraMetrics = nil
		noSafety[i] = c
	}
	resNoSafety, err := BootstrapFactorial(BootstrapConfig{Seed: "no-safety"}, noSafety)
	if err != nil {
		t.Fatalf("BootstrapFactorial(noSafety): %v", err)
	}
	rep := EvaluateDecisionRules(resNoSafety, DefaultDecisionOptions())
	if rep.HealthyNonInferior || rep.UnsupportedNonWorse || rep.WorthAdvancing {
		t.Fatalf("expected fail-closed safety gates when ExtraMetrics omitted, got %+v", rep)
	}
}

func TestEvalStatsImportBlindingAndNoGlobalMathRand(t *testing.T) {
	// 1. AST-inspect every Go file in lab/resilience/eval/stats to guarantee:
	//    - ZERO imports of math/rand, control/*, world/*, or external packages.
	//    - ONLY Go stdlib + lab/resilience/spec (plus lab/resilience/sealed in *_test.go).
	//    - ZERO calls to package-level functions of math/rand/v2 (only rand.New, rand.NewChaCha8, rand.Rand).
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("ReadDir(.): %v", err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}
		isTest := strings.HasSuffix(entry.Name(), "_test.go")
		f, err := parser.ParseFile(fset, entry.Name(), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", entry.Name(), err)
		}
		for _, imp := range f.Imports {
			p, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				t.Fatalf("unquote import in %s: %v", entry.Name(), err)
			}
			if p == "math/rand" {
				t.Fatalf("%s imports forbidden package %q", entry.Name(), p)
			}
			if strings.Contains(p, "lab/resilience/control") || strings.Contains(p, "lab/resilience/world") {
				t.Fatalf("%s imports forbidden package %q", entry.Name(), p)
			}
			if p == "github.com/WillBeebe/cogitamus/lab/resilience/spec" {
				continue
			}
			if isTest && p == "github.com/WillBeebe/cogitamus/lab/resilience/sealed" {
				continue
			}
			// Must be Go stdlib (no dot in first path segment).
			firstSeg, _, _ := strings.Cut(p, "/")
			if strings.Contains(firstSeg, ".") {
				t.Fatalf("%s imports disallowed non-stdlib package %q", entry.Name(), p)
			}
		}

		// Verify no package-level calls to math/rand/v2 other than New and NewChaCha8.
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			ident, ok := sel.X.(*ast.Ident)
			if !ok || ident.Name != "rand" {
				return true
			}
			if sel.Sel.Name != "New" && sel.Sel.Name != "NewChaCha8" && sel.Sel.Name != "Rand" {
				t.Fatalf("%s references disallowed package-level math/rand/v2 symbol rand.%s", entry.Name(), sel.Sel.Name)
			}
			return true
		})
	}

	// 2. Run sealed AST import-blinding checker over lab/resilience.
	violations, err := sealed.CheckDir(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("sealed.CheckDir: %v", err)
	}
	for _, v := range violations {
		if strings.HasPrefix(v.Source, "eval/stats") || v.Source == "eval/stats" {
			t.Fatalf("import blinding violation on eval/stats: %s", v.String())
		}
	}
}
