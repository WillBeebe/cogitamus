package verification

import (
	"math"
	"math/bits"
	"slices"
	"testing"
)

func past(family, checks, support int) []Receipt {
	history := make([]Receipt, checks)
	for i := range history {
		r := Receipt{family, i % 2, i % 2}
		if i < support {
			r.Reference ^= 1
		}
		history[i] = r
	}
	return history
}

func sample() (Batch, []Receipt) {
	batch := Batch{
		{0, 1000, 0}, {1, 2, 1}, {2, 1, 1}, {3, 8, 0},
		{2, 5, 1}, {1, 6, 0}, {2, 3, 0}, {3, 2, 1},
	}
	// Smoothed support rates of .14, .34, .50 (unseen), .86
	// correspond to estimated alternate probabilities .05, .30, .50, .95.
	history := slices.Concat(past(0, 48, 6), past(1, 48, 16), past(3, 48, 42))
	return batch, history
}

func TestAllocation(t *testing.T) {
	batch, history := sample()
	p, err := Learn(history, batch, Stations)
	if err != nil || p.Prior != [Stations]float64{.05, .3, .5, .95, .5, .3, .5, .95} ||
		p.Value != [Stations]float64{0, .4, .4, 0, 2, 1.2, 1.2, 0} ||
		!slices.Equal(p.Order, []int{4, 5, 6, 1, 2}) {
		t.Fatal(p, err)
	}
	// The busiest station would have been checked without history.
	cold, err := Learn(nil, batch, 2)
	if err != nil || !slices.Equal(cold.Order, []int{0, 3}) {
		t.Fatal(cold, err)
	}
	// Equality at the value threshold must not consume budget.
	history = slices.Concat(past(0, 48, 8), past(1, 48, 40), past(2, 48, 0), past(3, 48, 48))
	zero, err := Learn(history, batch, Stations)
	if err != nil || zero.Prior != [Stations]float64{.1, .9, 0, 1, 0, .9, 0, 1} ||
		zero.Order == nil || len(zero.Order) != 0 || zero.Value != [Stations]float64{} {
		t.Fatal(zero, err)
	}
}

func TestMirrorAndRenaming(t *testing.T) {
	batch, history := sample()
	p, _ := Learn(history, batch, 3)
	// A change in bit convention or family names carries no information.
	for i := range history {
		history[i].Family ^= 3
		history[i].Default ^= 1
		history[i].Reference ^= 1
	}
	slices.Reverse(history)
	for i := range batch {
		batch[i].Family ^= 3
		batch[i].Default ^= 1
	}
	renamed, err := Learn(history, batch, 3)
	if err != nil || p.Prior != renamed.Prior || p.Value != renamed.Value ||
		!slices.Equal(p.Order, renamed.Order) {
		t.Fatal(renamed, err)
	}
	// Inverting only reference support reverses learned trust while
	// retaining exactly the same need for an independent observation.
	for i := range history {
		history[i].Reference ^= 1
	}
	q, err := Learn(history, batch, 3)
	if err != nil || p.Value != q.Value || !slices.Equal(p.Order, q.Order) {
		t.Fatal(q, err)
	}
	for i, s := range batch {
		if math.Abs(p.Prior[i]+q.Prior[i]-1) > 1e-14 {
			t.Fatal(i, p, q)
		}
		for ref := 0; ref < 2; ref++ {
			x, a, _ := Decide(p.Prior[i], s.Default, ref)
			y, b, _ := Decide(q.Prior[i], s.Default, ref^1)
			if math.Abs(x+y-1) > 1e-14 || a == b {
				t.Fatal(i, ref, x, y)
			}
		}
	}
}

// Enumerate the joint possibilities of the good setting and the independent
// observation. Directly maximize the probability mass of correct decisions
// for each possible response, including the no-observation response.
func expected(t *testing.T, p float64, s Station, checked bool) float64 {
	t.Helper()
	responses := []int{-1}
	if checked {
		responses = []int{0, 1}
	}
	var optimal float64
	for _, ref := range responses {
		joint := [2]float64{1 - p, p}
		if checked {
			for side := range joint {
				if ref == s.Default^side {
					joint[side] *= .9
				} else {
					joint[side] *= .1
				}
			}
		}
		want := max(joint[0], joint[1])
		post, alt, err := Decide(p, s.Default, ref)
		got := joint[0]
		if alt {
			got = joint[1]
		}
		if err != nil || math.Abs(post-joint[1]/(joint[0]+joint[1])) > 1e-14 ||
			math.Abs(got-want) > 1e-14 || alt != (post > .5) {
			t.Fatal(p, s, ref, post, alt, err)
		}
		optimal += want
	}
	return optimal * float64(s.Load)
}

func TestOptimalUnderFittedModel(t *testing.T) {
	batch, history := sample()
	for budget := 0; budget <= Stations; budget++ {
		plan, err := Learn(history, batch, budget)
		if err != nil || plan.Order == nil || len(plan.Order) > budget {
			t.Fatal(plan, err)
		}
		var gain [Stations]float64
		for i, s := range batch {
			gain[i] = expected(t, plan.Prior[i], s, true) - expected(t, plan.Prior[i], s, false)
			if math.Abs(gain[i]-plan.Value[i]) > 1e-12 {
				t.Fatal(i, gain[i], plan.Value[i])
			}
		}
		var got float64
		var seen [Stations]bool
		for _, i := range plan.Order {
			if seen[i] || plan.Value[i] <= 0 {
				t.Fatal(plan)
			}
			got += gain[i]
			seen[i] = true
		}
		for mask := 0; mask < 1<<Stations; mask++ {
			if bits.OnesCount(uint(mask)) > budget {
				continue
			}
			var candidate float64
			for i, v := range gain {
				if mask&(1<<i) != 0 {
					candidate += v
				}
			}
			if candidate > got+1e-12 {
				t.Fatal(budget, plan.Order, mask, got, candidate)
			}
		}
	}
}

func TestDecisionBoundary(t *testing.T) {
	for _, original := range []int{0, 1} {
		for ref, threshold := range map[int]float64{-1: .5, original: .9, original ^ 1: .1} {
			p, alt, err := Decide(threshold, original, ref)
			if err != nil || alt || p != .5 {
				t.Fatal(original, ref, p, alt, err)
			}
		}
		for i := 0; i <= 100; i++ {
			for _, checked := range []bool{false, true} {
				expected(t, float64(i)/100, Station{0, 1, original}, checked)
			}
		}
	}
}

func TestInvalidInputs(t *testing.T) {
	batch, _ := sample()
	if _, err := Learn(past(0, 4096, 2048), batch, Stations); err != nil {
		t.Fatal(err)
	}
	if _, err := Learn(past(0, 4097, 2048), batch, 1); err == nil {
		t.Fatal("oversized history")
	}
	for _, k := range []int{-1, Stations + 1} {
		if _, err := Learn(nil, batch, k); err == nil {
			t.Fatal(k)
		}
	}
	for _, r := range []Receipt{{-1, 0, 0}, {Families, 0, 0}, {0, -1, 1}, {0, 1, 2}} {
		if _, err := Learn([]Receipt{r}, batch, 1); err == nil {
			t.Fatal(r)
		}
	}
	for _, s := range []Station{{-1, 1, 0}, {Families, 1, 0}, {0, 0, 0}, {0, 1001, 0}, {0, 1, -1}, {0, 1, 2}} {
		batch[7] = s
		if _, err := Learn(nil, batch, 0); err == nil {
			t.Fatal(s)
		}
	}
	for _, p := range []float64{math.NaN(), math.Inf(1), -.1, 1.1} {
		if _, _, err := Decide(p, 1, 0); err == nil {
			t.Fatal(p)
		}
	}
	for _, r := range [][2]int{{-1, 0}, {2, 1}, {0, -2}, {1, 2}} {
		if _, _, err := Decide(.5, r[0], r[1]); err == nil {
			t.Fatal(r)
		}
	}
}
