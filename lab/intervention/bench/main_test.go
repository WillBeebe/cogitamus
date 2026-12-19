package main

import (
	"math/rand/v2"
	"slices"
	"testing"

	i "github.com/WillBeebe/cogitamus/lab/intervention"
	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

func TestSameObservationsOppositeEffect(t *testing.T) {
	seen := [i.Knobs]bool{}
	for seed := range seeds {
		world := func(name string) (equipment, panels, *rand.Rand) {
			r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
			e := setup(r, name)
			return e, e.calibrate(r), r
		}
		b, bp, br := world("bypassable")
		m, mp, mr := world("mirror")
		h, hp, hr := world("healthy")
		l, lp, lr := world("locked")
		seen[b.responsive-1] = true
		if b.responsive != m.responsive || bp.screen != mp.screen || bp.check != mp.check ||
			hp.screen != lp.screen || hp.check != lp.check ||
			!slices.Equal(bp.repeats, mp.repeats) || !slices.Equal(bp.repeats, hp.repeats) ||
			!slices.Equal(bp.repeats, lp.repeats) {
			t.Fatal("observable calibration leak", seed)
		}
		// All default case tapes under a locked or bypassable fault are
		// identical. The controlling switch interchanges the two worlds.
		for range 16 {
			x, y, a, z := b.draw(br), m.draw(mr), h.draw(hr), l.draw(lr)
			k := b.responsive
			if x.public != y.public || x.public != a.public || x.public != z.public ||
				x.truth != y.truth || x.truth != a.truth || x.truth != z.truth ||
				x.tapes[k] != a.tapes[0] || x.tapes[0] != z.tapes[0] ||
				x.tapes[k] != y.tapes[0] || x.tapes[0] != y.tapes[k] {
				t.Fatal("unmatched dispute or wrong intervention", seed)
			}
			for j := range x.tapes {
				if z.tapes[j] != z.tapes[0] || a.tapes[j] != a.tapes[0] ||
					(j != k && (x.tapes[j] != x.tapes[0] || y.tapes[j] != y.tapes[0])) {
					t.Fatal("a neutral setting changed the tape")
				}
			}
			for j, v := range x.tapes[0] {
				if (v != x.tapes[k][j]) != (x.tapes[0][0] != x.tapes[k][0]) {
					t.Fatal("partial common inversion")
				}
			}
		}
	}
	if slices.Contains(seen[:], false) {
		t.Fatal("missing knob assignment")
	}
}

func TestDecoyAndIndependentValidation(t *testing.T) {
	e := equipment{responsive: 3, decoy: 2, rate: 35}
	for _, common := range []bool{false, true} {
		f := fault{common, true}
		for _, levelB := range []bool{false, true} {
			if e.flip(f, 0, levelB) != common || e.flip(f, 1, levelB) != common ||
				e.flip(f, 3, levelB) || e.flip(f, 2, levelB) != (common == levelB) {
				t.Fatal("decoy must affect A only")
			}
		}
	}
	r := rand.New(rand.NewPCG(666, 7))
	p := e.calibrate(r)
	before := selectPolicies(&p)
	chosen, err := i.Choose(p.screen)
	if err != nil {
		t.Fatal(err)
	}
	// Invalidating every panel except the allowed ones must leave all
	// settings unchanged. The two validators only get one request each.
	for j := range p.check {
		if j != 0 && j+1 != chosen {
			p.check[j][0][0][0] = 2
		}
	}
	after := selectPolicies(&p)
	for _, mode := range modes {
		if before[mode].knob != after[mode].knob {
			t.Fatal("unrequested confirmation used")
		}
	}
	if after["active"].readings != 3200 || after["fixed"].readings != 3200 ||
		after["repeat"].readings != 3072 || after["screen"].readings != 1152 ||
		after["passive"].readings != 0 || after["blind"].readings != 0 {
		t.Fatal("incorrect calibration spend")
	}
}

func TestOnlySelectedProbes(t *testing.T) {
	r := rand.New(rand.NewPCG(firstSeed, 1))
	e := setup(r, "bypassable")
	panels := e.calibrate(r)
	policies := selectPolicies(&panels)
	for range disputes {
		w := e.draw(r)
		for _, p := range policies {
			var seen [i.Count]bool
			n := 0
			result := p.investigate(w.public, func(j int) int {
				if seen[j] || n >= budget {
					t.Fatal("duplicate or excess question")
				}
				seen[j] = true
				n++
				return w.tapes[p.knob][j]
			})
			if result.Spent != budget || n != budget {
				t.Fatal("mismatched question budget")
			}
		}
	}
}

func TestScoring(t *testing.T) {
	var x scores
	for _, c := range [][2]int{{0, -1}, {2, -1}, {0, 1}, {1, 1}, {2, 1}} {
		x.record(0, &dispute{truth: c[0]}, q.Result{Spent: 3, Pick: c[1], Prob: [3]float64{1, 0, 0}})
	}
	if x.correct != 2 || x.deferred != 2 || x.harms != 1 || x.correctChanges != 1 || x.falseChanges != 2 || x.spent != 15 || x.brier != 6 {
		t.Fatal("incorrect hold or switch accounting", x)
	}
	for _, e := range []equipment{{responsive: 2}, {responsive: 2, mirror: true}, {responsive: 3, decoy: 2}, {}} {
		x.deploy(e, policy{knob: 2})
	}
	if x.switches != 4 || x.beneficial != 1 || x.harmful != 2 {
		t.Fatal("incorrect direction counts")
	}
}
