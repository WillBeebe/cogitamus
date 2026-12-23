package stats

import (
	"errors"
	"fmt"
	"math"
	"testing"
)

func binomialCDF(k, n int, p float64) float64 {
	// Exact log-space summation of sum_{j=0}^k C(n,j) p^j (1-p)^(n-j).
	if p <= 0 {
		return 1.0
	}
	if p >= 1 {
		if k >= n {
			return 1.0
		}
		return 0.0
	}
	lgN, _ := math.Lgamma(float64(n + 1))
	logP := math.Log(p)
	logQ := math.Log1p(-p)
	sum := 0.0
	for j := 0; j <= k; j++ {
		lgJ, _ := math.Lgamma(float64(j + 1))
		lgNJ, _ := math.Lgamma(float64(n - j + 1))
		sum += math.Exp(lgN - lgJ - lgNJ + float64(j)*logP + float64(n-j)*logQ)
	}
	return sum
}

func binomialSurvival(k, n int, p float64) float64 {
	if k == 0 {
		return 1.0
	}
	return 1.0 - binomialCDF(k-1, n, p)
}

func TestClopperPearsonExactBinomialInversion(t *testing.T) {
	alphas := []float64{0.05, 0.01, 0.005}
	sizes := []int{1, 5, 10, 25, 60}

	for _, alpha := range alphas {
		for _, n := range sizes {
			for k := 0; k <= n; k++ {
				u, err := ClopperPearsonOneSidedUpper(k, n, alpha)
				if err != nil {
					t.Fatalf("ClopperPearsonOneSidedUpper(%d,%d,%v): %v", k, n, alpha, err)
				}
				l, err := ClopperPearsonOneSidedLower(k, n, alpha)
				if err != nil {
					t.Fatalf("ClopperPearsonOneSidedLower(%d,%d,%v): %v", k, n, alpha, err)
				}
				if l < 0 || u > 1 || l > u {
					t.Fatalf("invalid interval [%v, %v] for k=%d n=%d alpha=%v", l, u, k, n, alpha)
				}
				pHat := float64(k) / float64(n)
				if l > pHat+1e-12 || u < pHat-1e-12 {
					t.Fatalf("interval [%v, %v] does not cover pHat=%v", l, u, pHat)
				}

				if k < n {
					cdf := binomialCDF(k, n, u)
					if math.Abs(cdf-alpha) > 1e-10 {
						t.Fatalf("P(Bin(%d,%v)<=%d)=%v, want %v", n, u, k, cdf, alpha)
					}
				}
				if k > 0 {
					surv := binomialSurvival(k, n, l)
					if math.Abs(surv-alpha) > 1e-10 {
						t.Fatalf("P(Bin(%d,%v)>=%d)=%v, want %v", n, l, k, surv, alpha)
					}
				}

				// Exact symmetry: Lower(k, n, alpha) == 1 - Upper(n-k, n, alpha).
				uMirror, err := ClopperPearsonOneSidedUpper(n-k, n, alpha)
				if err != nil {
					t.Fatal(err)
				}
				if math.Abs(l-(1.0-uMirror)) > 1e-11 {
					t.Fatalf("duality mismatch k=%d n=%d: l=%v vs 1-uMirror=%v", k, n, l, 1.0-uMirror)
				}
			}
		}
	}

	// Textbook two-sided 95% zero-failure bound for k=0, n=100: [0, 1 - 0.025^(1/100)].
	lo, hi, err := ClopperPearsonTwoSided(0, 100, 0.05)
	if err != nil {
		t.Fatalf("ClopperPearsonTwoSided: %v", err)
	}
	wantHi := 1.0 - math.Pow(0.025, 0.01)
	if lo != 0 || math.Abs(hi-wantHi) > 1e-12 {
		t.Fatalf("k=0 n=100 two-sided = [%v, %v], want [0, %v]", lo, hi, wantHi)
	}
}

func TestRuleOfThreeAndRareFailureClusters(t *testing.T) {
	// Zero-failure dominance: RuleOfThreeAlphaUpper(n, alpha) >= ClopperPearsonOneSidedUpper(0, n, alpha).
	for _, n := range []int{1, 3, 10, 20, 100, 1000} {
		r3, err := RuleOfThreeUpper(n)
		if err != nil {
			t.Fatal(err)
		}
		cp95, err := ClopperPearsonOneSidedUpper(0, n, 0.05)
		if err != nil {
			t.Fatal(err)
		}
		if r3 < cp95 {
			t.Fatalf("RuleOfThreeUpper(%d)=%v < ClopperPearson(0,%d,0.05)=%v", n, r3, n, cp95)
		}
		for _, alpha := range []float64{0.05, 0.01, 0.002} {
			rAlpha, err := RuleOfThreeAlphaUpper(n, alpha)
			if err != nil {
				t.Fatal(err)
			}
			cp, err := ClopperPearsonOneSidedUpper(0, n, alpha)
			if err != nil {
				t.Fatal(err)
			}
			if rAlpha+1e-15 < cp {
				t.Fatalf("RuleOfThreeAlphaUpper(%d,%v)=%v < CP=%v", n, alpha, rAlpha, cp)
			}
		}
	}

	// All-zero failures across 20 independent world clusters (200 trials total):
	// never treat all-zero observations as zero risk; Bonferroni familySize=5.
	zeroClusters := make([]FailureCluster, 20)
	for i := range zeroClusters {
		zeroClusters[i] = FailureCluster{
			ClusterID: fmt.Sprintf("world-%02d", i),
			Trials:    10,
			Failures:  0,
		}
	}
	zeroSummary, err := ComputeRareFailureBounds(zeroClusters, 0.05, 5)
	if err != nil {
		t.Fatalf("ComputeRareFailureBounds(zero): %v", err)
	}
	if !zeroSummary.AllZeroFailures || !zeroSummary.RuleOfThreeApplicable {
		t.Fatalf("expected AllZeroFailures and RuleOfThreeApplicable, got %+v", zeroSummary)
	}
	if zeroSummary.ClusterCount != 20 || zeroSummary.TotalTrials != 200 {
		t.Fatalf("unexpected counts: %+v", zeroSummary)
	}
	wantCP := 1.0 - math.Pow(0.05, 1.0/20.0)
	wantCPBonf := 1.0 - math.Pow(0.01, 1.0/20.0)
	if math.Abs(zeroSummary.ClusterClopperPearsonUpper-wantCP) > 1e-12 {
		t.Fatalf("ClusterCP=%v, want %v", zeroSummary.ClusterClopperPearsonUpper, wantCP)
	}
	if math.Abs(zeroSummary.ClusterClopperPearsonBonferroni-wantCPBonf) > 1e-12 {
		t.Fatalf("ClusterCPBonf=%v, want %v", zeroSummary.ClusterClopperPearsonBonferroni, wantCPBonf)
	}
	if math.Abs(zeroSummary.RuleOfThreeClusterUpper-0.15) > 1e-12 {
		t.Fatalf("RuleOfThreeClusterUpper=%v, want 0.15", zeroSummary.RuleOfThreeClusterUpper)
	}
	if zeroSummary.ConservativeUpper <= zeroSummary.ClusterClopperPearsonBonferroni {
		t.Fatalf("expected ConservativeUpper (%v) >= ClusterCPBonf (%v)", zeroSummary.ConservativeUpper, zeroSummary.ClusterClopperPearsonBonferroni)
	}

	// Rare correlated failure cell: 1 cluster has 1/10 failure, 19 have 0/10.
	// Cluster-level bound (~0.214 at alpha=0.05) must exceed naive trial-level (~0.0235).
	rareClusters := append([]FailureCluster(nil), zeroClusters...)
	rareClusters[0].Failures = 1
	rareSummary, err := ComputeRareFailureBounds(rareClusters, 0.05, 1)
	if err != nil {
		t.Fatalf("ComputeRareFailureBounds(rare): %v", err)
	}
	if rareSummary.AllZeroFailures || rareSummary.RuleOfThreeApplicable {
		t.Fatalf("did not expect AllZeroFailures on rare failure summary: %+v", rareSummary)
	}
	if rareSummary.AffectedClusters != 1 || rareSummary.TotalFailures != 1 {
		t.Fatalf("unexpected affected/failure counts: %+v", rareSummary)
	}
	if rareSummary.ClusterClopperPearsonUpper <= rareSummary.TrialClopperPearsonUpper*5 {
		t.Fatalf("expected cluster CP (%v) to strongly exceed naive trial CP (%v)",
			rareSummary.ClusterClopperPearsonUpper, rareSummary.TrialClopperPearsonUpper)
	}
}

func TestBoundsValidationErrors(t *testing.T) {
	if _, err := ClopperPearsonOneSidedUpper(0, 0, 0.05); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("n=0 error = %v", err)
	}
	if _, err := ClopperPearsonOneSidedLower(3, 2, 0.05); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("k>n error = %v", err)
	}
	if _, _, err := ClopperPearsonTwoSided(1, 5, 1.0); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("alpha=1 error = %v", err)
	}
	if _, err := RuleOfThreeUpper(0); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("RuleOfThree(0) error = %v", err)
	}
	if _, err := RuleOfThreeAlphaUpper(10, math.NaN()); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("RuleOfThreeAlpha NaN error = %v", err)
	}
	if _, err := ComputeRareFailureBounds(nil, 0.05, 1); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("empty clusters error = %v", err)
	}
	if _, err := ComputeRareFailureBounds([]FailureCluster{{ClusterID: "c1", Trials: 5, Failures: 6}}, 0.05, 1); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("failures>trials error = %v", err)
	}
	if _, err := ComputeRareFailureBounds([]FailureCluster{
		{ClusterID: "c1", Trials: 5, Failures: 0},
		{ClusterID: "c1", Trials: 5, Failures: 0},
	}, 0.05, 1); !errors.Is(err, ErrInvalidBoundInput) {
		t.Fatalf("duplicate cluster error = %v", err)
	}
}
