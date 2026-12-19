package curriculum_test

import (
	"math"
	"slices"
	"testing"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

// Recompute the likelihood of the whole history from scratch, once for
// each of 24 directions × 2 polarities × 3 offsets. This reference uses the
// tanh form of the light response and no learner code or cached posteriors.
func enumerate(p c.Prior, history []memoria.Event) (evidence float64, marginal c.Prior, joint [144]float64) {
	for i := range joint {
		theta := float64(i/6) * math.Pi / 24
		polarity := float64(2*((i/3)%2) - 1)
		offset := .45 * float64(i%3-1)
		mass := p[i/6] / 6
		for _, e := range history {
			dot := float64(e.X-1)*math.Cos(theta) + float64(e.Y-1)*math.Sin(theta)
			q := .5 + .45*math.Tanh(2.5*(polarity*dot+offset))
			if e.Bit == 0 {
				q = 1 - q
			}
			mass *= q
		}
		joint[i] = mass
		evidence += mass
	}
	for i := range joint {
		joint[i] /= evidence
		marginal[i/6] += joint[i]
	}
	return
}

func entropy(weights []float64) float64 {
	var h float64
	for _, p := range weights {
		if p > 0 {
			h -= p * math.Log2(p)
		}
	}
	return h
}

// Expected entropy reduction over the two possible replies.
func referencePlan(t *testing.T, p c.Prior, paid []memoria.Event, got c.Choice, local bool) {
	t.Helper()
	z, family, joint := enumerate(p, paid)
	var probability [9]float64
	best, primary, secondary := -1, -1., -1.
	for cell := range 9 {
		df, dj := entropy(family[:]), entropy(joint[:])
		for bit := range 2 {
			event := memoria.Event{X: cell / 3, Y: cell % 3, Bit: bit}
			jointMass, d, full := enumerate(p, append(paid, event))
			weight := jointMass / z
			df -= weight * entropy(d[:])
			dj -= weight * entropy(full[:])
			if bit == 1 {
				probability[cell] = weight
			}
		}
		if !(math.Abs(got.Scores[cell]-df) < 1e-7) {
			t.Fatalf("step %d cell %d: direction information %g, want %g", len(paid)+1, cell, got.Scores[cell], df)
		}
		a, b := math.Round(df*1e6), math.Round(dj*1e6)
		if local {
			a, b = b, 0
		}
		if a > primary || a == primary && b > secondary {
			best, primary, secondary = cell, a, b
		}
	}
	if got.Cell != best || !(math.Abs(got.Probability-probability[best]) < 1e-7) ||
		!(math.Abs(got.Information-got.Scores[best]) < 1e-7) {
		t.Fatalf("step %d local %t: got %+v, want cell %d with P(light) %g", len(paid)+1, local, got, best, probability[best])
	}
}

func TestPlanningAgainstEnumeration(t *testing.T) {
	if c.Budget != 12 {
		t.Fatal("study requires exactly twelve readings")
	}
	for _, prior := range []c.Prior{c.Uniform(), {0: .1, 4: .25, 13: .2, 20: .45}} {
		for _, local := range []bool{false, true} {
			m, err := c.New(prior)
			if err != nil {
				t.Fatal(err)
			}
			var history []memoria.Event
			for i := range 12 {
				got := m.Plan(local)
				referencePlan(t, prior, history, got, local)
				// A competing plan and a repeated forecast must cost nothing
				// and leave the evidence unchanged.
				m.Plan(!local)
				if again := m.Plan(local); again != got {
					t.Fatal("planning changed the next plan", i)
				}
				e := memoria.Event{X: got.Cell / 3, Y: got.Cell % 3, Bit: int("101101000110"[i] - '0')}
				if err := m.Observe(e); err != nil {
					t.Fatal(err)
				}
				history = append(history, e)
			}
			before := m.Direction()
			if m.Plan(false).Cell != -1 || m.Plan(true).Cell != -1 {
				t.Fatal("planned a thirteenth reading")
			}
			if m.Observe(history[0]) == nil || before != m.Direction() {
				t.Fatal("accepted or learned from thirteenth reading")
			}
		}
	}
}

func TestInteriorPrediction(t *testing.T) {
	// Only the four corner measurements can condition the forecast.
	corners := []memoria.Event{{X: 0, Y: 0}, {X: 0, Y: 2, Bit: 1}, {X: 2, Y: 0}, {X: 2, Y: 2, Bit: 1}}
	p := c.Uniform()
	m, err := c.New(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range corners {
		if err := m.Observe(e); err != nil {
			t.Fatal(err)
		}
	}
	_, _, weights := enumerate(p, corners)
	before := m.Plan(false)
	for i := range 16 {
		x, y := float64(i/4)*.5-.75, float64(i%4)*.5-.75
		want := 0.
		for j, w := range weights {
			theta := float64(j/6) * math.Pi / 24
			dot := x*math.Cos(theta) + y*math.Sin(theta)
			reading := float64(2*((j/3)%2)-1)*dot + .45*float64(j%3-1)
			want += w * (.5 + .45*math.Tanh(2.5*reading))
		}
		l := c.Dials(x, y)
		if got := m.Forecast(&l); !(math.Abs(got-want) < 1e-9) {
			t.Fatalf("forecast at (%g,%g) %g, want %g", x, y, got, want)
		}
	}
	if m.Plan(false) != before {
		t.Fatal("evaluation changed the learner")
	}
}

func TestConsolidationAndLocalReset(t *testing.T) {
	p := c.Prior{0: .25, 1: .05, 10: .35, 15: .15, 23: .20}
	m, err := c.New(p)
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.New(p)
	if err != nil {
		t.Fatal(err)
	}
	original := other.Plan(false)
	for _, bad := range []memoria.Event{{X: -1}, {X: 3}, {Y: -1}, {Y: 3}, {Bit: -1}, {Bit: 2}} {
		if m.Observe(bad) == nil || m.Plan(false) != original {
			t.Fatal("bad reading altered belief", bad)
		}
	}
	// Two different instruments receive opposite observations. The
	// nuisance parameters should remain private to each instance.
	var history []memoria.Event
	for i := range 12 {
		e := memoria.Event{X: (i / 3) % 3, Y: i % 3, Bit: i % 2}
		if err := m.Observe(e); err != nil {
			t.Fatal(err)
		}
		history = append(history, e)
	}
	if other.Plan(false) != original {
		t.Fatal("evidence leaked into a second mind")
	}
	for _, e := range history {
		e.Bit = 1 - e.Bit
		if err := other.Observe(e); err != nil {
			t.Fatal(err)
		}
	}
	_, want, _ := enumerate(p, history)
	for _, mind := range []*c.Mind{m, other} {
		for i, v := range mind.Direction() {
			if !(math.Abs(v-want[i]) < 1e-9) {
				t.Fatalf("direction %d: %g want %g", i, v, want[i])
			}
		}
	}
	slices.Reverse(history)
	counts, err := memoria.Events(history)
	if err != nil {
		t.Fatal(err)
	}
	next, err := c.Consolidate(p, counts)
	if err != nil || next != want.Quantized() {
		t.Fatal("count replay changed direction", next, err)
	}
	child, err := c.New(next)
	if err != nil {
		t.Fatal(err)
	}
	referencePlan(t, next, nil, child.Plan(false), false)
	for _, bad := range []memoria.Counts{{}, {11}, {13}, {24}, {0: 13, 1: -1}, {2: 12}} {
		if _, err := c.Consolidate(p, bad); err == nil {
			t.Fatal("accepted invalid board", bad)
		}
	}
}
