package metalearn_test

import (
	"math"
	"testing"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

// Each rule must earn its weight using the prediction it could have made
// when the contrast was purchased. Recompute the likelihood from all latent
// states, independent of the implementation of Bank.Predictions.
func TestEarningInfluence(t *testing.T) {
	b := m.NewBank()
	for i := range 48 {
		c, ref, probe, bit := i%3, (i/2)%2, (i/5)%3, (i/7)%2
		old := b
		next := b.Observe(c, ref, probe, bit)
		var raw [4]float64
		sum := 0.
		for j := range raw {
			rule := m.Uniform()
			if j < 3 {
				rule = old.Rules[j]
			}
			post := enumerate(rule[c], ref, probe, bit)
			raw[j] = post.mass * old.Weights[j]
			sum += raw[j]
			if j == 3 {
				continue
			}
			for ctx := range rule {
				for k, p := range rule[ctx] {
					if ctx == c {
						rate := [3]float64{0, .05, .50}[j]
						p = post.favorite[k]*(1-rate) + rate/3
					}
					if math.Abs(next.Rules[j][ctx][k]-p) > 1e-12 {
						t.Fatalf("unexpected rule %d at task %d", j, i)
					}
				}
			}
		}
		for j, v := range raw {
			if math.Abs(next.Weights[j]-v/sum) > 1e-12 {
				t.Fatalf("strategy %d used the wrong evidence at task %d", j, i)
			}
		}
		for ctx, row := range next.Mixture() {
			for k, p := range row {
				expected := next.Weights[3] / 3
				for j, r := range next.Rules {
					expected += next.Weights[j] * r[ctx][k]
				}
				if math.Abs(p-expected) > 1e-12 {
					t.Fatalf("mixture ignored learned weights at task %d", i)
				}
			}
		}
		b = next
	}
}
