package main

import (
	"math"
	"reflect"
	"testing"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func TestPracticeOnlySeesPurchasedReadings(t *testing.T) {
	set := newSchool(conditions[0], 7).practice()
	if len(set) != 8 || len(set[0]) != 6 {
		t.Fatal("expected eight budgets of twelve readings")
	}
	for _, mode := range []int{atlas, reset, uniform, pooled, practice, sticky} {
		var before, after [generations]chapter
		h := train(&set, mode, &before)
		masked := set
		for g, ch := range before {
			var mix [3]int
			if len(ch.Steps) != 6 {
				t.Fatalf("%s generation %d: wrong task count", methods[mode].id, g+1)
			}
			for i, s := range ch.Steps {
				o := &masked[g][i]
				mix[o.context]++
				if s.Context != o.context || s.Reference != o.reference || s.Bit != o.replies[s.Probe] {
					t.Fatal("trace differs from the two purchased readings")
				}
				if mode == practice && s.Probe != o.randomProbe {
					t.Fatal("random practice did not use the assigned probe")
				}
				for j := range o.replies {
					if j != s.Probe {
						o.replies[j] ^= 1
					}
				}
			}
			if mix != [3]int{2, 2, 2} {
				t.Fatal("unequal practice exposure")
			}
		}
		// Changing every unobserved answer must leave even the intermediate
		// decisions and predictions identical, with or without trace capture.
		if train(&masked, mode, &after) != h || !reflect.DeepEqual(before, after) || train(&masked, mode, nil) != h {
			t.Fatalf("%s used an unpurchased reply", methods[mode].id)
		}
	}
}

func TestMatchedHistories(t *testing.T) {
	set := newSchool(conditions[1], 17).practice()
	saved := set
	h := histories(&set)
	if saved != set {
		t.Fatal("training modified the shared opportunities")
	}
	for _, k := range []int{random, hard, shuffle, oracle} {
		if h[k] != h[atlas] {
			t.Fatalf("%s received different training", methods[k].id)
		}
	}
	for g, row := range h[pooled] {
		if row[0] != row[1] || row[1] != row[2] || h[uniform][g] != m.Uniform() {
			t.Fatal("pooled or uniform control retained context information")
		}
	}
	// Replaying the first block in every generation makes the reset arm's
	// final state invariant. A learner discarding all six tasks also fails.
	for g := range set {
		set[g] = set[0]
	}
	repeat := train(&set, reset, nil)
	for _, l := range repeat[1:] {
		if l != h[atlas][1] || l == m.Uniform() {
			t.Fatal("reset must retain exactly the current generation")
		}
	}
}

func TestFrozenAssessment(t *testing.T) {
	// Identical devices with a disagreement. Under a uniform prior only
	// the inverted input has a nonzero signed mean. Whether the scorer's
	// labels are all ones or all zeros must never affect that estimate.
	var cases exam
	for i := range cases {
		cases[i].opportunity = opportunity{context: i % 3, reference: 1, randomProbe: 1}
		for j := range cases[i].inputs {
			cases[i].inputs[j] = [3]float64{.9, -.9, -.9}
			if i < 3*units/4 {
				cases[i].outcomes[j] = 1
			}
		}
	}
	loss := func(p float64) float64 { return .75*(1-p)*(1-p) + .25*p*p }
	const soft = .9 * .32 / (.82 + .18 + .18)
	for _, tc := range []struct {
		mode, probe int
		shift       float64
		hits        int
	}{
		{atlas, 0, soft, 3 * units * prompts / 4},
		{practice, 0, soft, 3 * units * prompts / 4},
		{random, 1, -soft, units * prompts / 4},
		{hard, 0, .9 * .32 / .82, 3 * units * prompts / 4},
	} {
		saved := cases
		a := assess(m.Uniform(), tc.mode, &cases)
		if cases != saved || math.Abs(a.one-loss(.5-.32*.9/3)) > 1e-9 ||
			math.Abs(a.two-loss(.5+tc.shift)) > 1e-9 || a.hits != tc.hits {
			t.Fatalf("%s failed frozen assessment: %+v", methods[tc.mode].id, a)
		}
		for i := range saved {
			saved[i].replies = [3]int{1, 1, 1}
			saved[i].replies[tc.probe] = 0
		}
		if assess(m.Uniform(), tc.mode, &saved) != a {
			t.Fatal("assessment used an unpurchased reading")
		}
	}
}

func TestReversalTiming(t *testing.T) {
	s := newSchool(conditions[2], 0)
	stable := s
	stable.panel = "stable"
	rotated := stable
	for c, j := range stable.favorite {
		rotated.favorite[c] = (j + 1) % 3
	}
	set, before, after := s.practice(), stable.practice(), rotated.practice()
	for g := range set {
		want := before[g]
		if g >= 4 {
			want = after[g]
		}
		if set[g] != want {
			t.Fatalf("unexpected practice schedule at generation %d", g+1)
		}
	}
	old, fresh := s.assessment(false), s.assessment(true)
	if old != stable.assessment(false) || fresh != rotated.assessment(false) || old == fresh {
		t.Fatal("reversal changed more than the favored input or failed to rotate")
	}
	for i, o := range old {
		if o.inputs != fresh[i].inputs || o.reference != fresh[i].reference || o.randomProbe != fresh[i].randomProbe {
			t.Fatal("reversal changed matched conditions")
		}
	}
	h, v := train(&set, atlas, nil), runSchool(s)
	if v[atlas][4] != assess(h[4], atlas, &old) || v[atlas][shock] != assess(h[4], atlas, &fresh) ||
		v[atlas][5] != assess(h[5], atlas, &fresh) {
		t.Fatal("the immediate shock must reuse generation four before any retraining")
	}
}

func TestIntervalUsesLineages(t *testing.T) {
	// One unit difference in 256 pairs gives mean and standard error 1/256.
	var d [worlds]float64
	d[0] = 1
	got := paired(d)
	const n, critical = 256., 1.96931057
	if math.Abs(got.Gain-1/n) > 1e-9 || math.Abs(got.Low-(1-critical)/n) > 1e-9 || math.Abs(got.High-(1+critical)/n) > 1e-9 {
		t.Fatalf("wrong unit of replication: %+v", got)
	}
}
