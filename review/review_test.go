package review_test

import (
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/review"
	"github.com/WillBeebe/cogitamus/review/internal/policy"
)

func TestFariSource(t *testing.T) {
	src, err := os.ReadFile("policy.fari")
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprintf("%x", sha256.Sum256(src)) != policy.SourceSHA256 {
		t.Fatal("refresh the compiled rules with go generate ./review")
	}
}

// The pre-extraction Go rules are the oracle, including equality at
// thresholds, rejected challengers, withheld reports and dissent resets.
func TestOriginalRules(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		for _, echo := range []bool{false, true} {
			if review.ShouldConsult(conflict, echo) != (conflict || echo) {
				t.Fatal(conflict, echo)
			}
		}
	}
	for _, p := range []float64{0, math.Nextafter(.9, 0), .9, 1} {
		for support := range 4 {
			if review.Supported(p, support) != (p >= .9 && support >= 2) {
				t.Fatal(p, support)
			}
		}
	}
	for streak := range 12 {
		for conflicts := range 4 {
			if review.Pair(streak) != (streak >= 5) || review.Quarantine(streak, conflicts) != (streak >= 5 && conflicts >= 2) {
				t.Fatal(streak, conflicts)
			}
		}
	}
	for reversals := range 65 {
		for repeats := 0; repeats <= reversals; repeats++ {
			if review.Exposed(reversals, repeats) != (repeats >= 8 && 4*repeats >= 3*reversals) {
				t.Fatal(reversals, repeats)
			}
		}
	}
	for n := -1; n <= 64; n++ {
		if review.Unresolved(n, 10) != (n > 10) {
			t.Fatal(n)
		}
	}
	for _, panel := range []int{32, 64} {
		for before := range panel + 1 {
			for after := range panel + 1 {
				if review.Accept(before, after, panel, 4) != (before-after >= 4) {
					t.Fatal(panel, before, after)
				}
			}
		}
	}
	for n := range 65 {
		for conflicts := 0; conflicts <= n; conflicts++ {
			h := review.History{Checks: n, Conflicts: conflicts}
			rev, err := h.Reverse(false, false)
			if err != nil || rev != (2*(conflicts+1) > n+3) {
				t.Fatal(h, err)
			}
			for _, dissent := range []bool{true, false} {
				rev, err = h.Reverse(true, dissent)
				if err != nil || rev != dissent {
					t.Fatal(h, dissent, err)
				}
			}
		}
	}
}

func TestPurchaseBeforeObservation(t *testing.T) {
	// A nearly certain inverter loses to a new teacher. Teachers 2 and 3
	// have the same risk as 1 but less evidence, then tie by index.
	h := []review.History{{100, 100}, {6, 2}, {}, {}}
	for _, tc := range []struct {
		forced int
		want   []int
	}{{-1, []int{2, 3, 1}}, {0, []int{0, 2, 3}}} {
		got, err := review.Allocate(h, 3, tc.forced)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Fatal(got, err)
		}
	}
}

func TestInvalidEvidence(t *testing.T) {
	if review.Supported(math.NaN(), 2) || review.Supported(1.2, 3) || review.Supported(1, -1) ||
		review.Pair(-1) || review.Quarantine(6, 4) || review.Exposed(8, 9) ||
		review.Accept(33, 0, 32, 4) || review.Accept(1, 0, 32, 0) || review.Accept(5, -1, 32, 4) ||
		review.Unresolved(1, -1) {
		t.Fatal("invalid evidence authorized action")
	}
	var h review.History
	if _, err := h.Reverse(false, true); err == nil {
		t.Fatal("accepted unpurchased reading")
	}
	for _, bad := range []review.History{{0, 1}, {2, -1}, {1_000_000_000, 0}} {
		if _, err := review.Allocate([]review.History{bad}, 1, -1); err == nil {
			t.Fatal(bad)
		}
	}
	for _, p := range [][2]int{{-1, -1}, {1, -2}, {0, 0}, {1, 1}, {2, -1}} {
		if _, err := review.Allocate([]review.History{h}, p[0], p[1]); err == nil {
			t.Fatal(p)
		}
	}
}

func TestForecastBoundary(t *testing.T) {
	for _, p := range []int{-1, 0, 1, 499999, 500000, 500001, 999999, 1000000, 1000001} {
		if review.LikelyDisagreement(p) != (p > 500000 && p <= 1000000) {
			t.Fatal(p)
		}
	}
}
