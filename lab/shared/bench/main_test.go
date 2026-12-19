package main

import (
	"math/rand/v2"
	"slices"
	"testing"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
	s "github.com/WillBeebe/cogitamus/lab/shared"
)

func TestMatchedDisputesAndIdenticalPersistentLog(t *testing.T) {
	generator := func() *rand.Rand { return rand.New(rand.NewPCG(firstSeed, 1)) }
	a, b, c, d, e := generator(), generator(), generator(), generator(), generator()
	healthy, h := setup(a, "healthy")
	persistent, p := setup(b, "persistent")
	shared, g := setup(c, "shared")
	independent, i := setup(d, "independent")
	transfer, x := setup(e, "transfer")
	if shared.subset != independent.subset || shared.rate != independent.rate || g.group().size() != blockSize || i.group().size() != 0 {
		t.Fatal("independent control changed membership or marginal fault rate")
	}
	if !slices.Equal(healthy.panels(a), persistent.panels(b)) || !slices.Equal(shared.panels(c), transfer.panels(e)) {
		t.Fatal("control should give identical calibration logs")
	}
	independent.panels(d)
	flips, global, split := 0, 0, 0
	for range disputes {
		base, all, block, apart, clean := h.draw(a), p.draw(b), g.draw(c), i.draw(d), x.draw(e)
		if clean != base {
			t.Fatal("transfer must remove the case fault")
		}
		for _, w := range []dispute{all, block, apart} {
			if base.public != w.public || base.truth != w.truth {
				t.Fatal("unmatched cases")
			}
		}
		k := slices.Index(g.subset[:], true)
		common := block.answers[k] != base.answers[k]
		wide := all.answers[0] != base.answers[0]
		if common {
			flips++
		}
		if wide {
			global++
		}
		for j, v := range base.answers {
			if (all.answers[j] != v) != wide || (block.answers[j] != v) != (common && g.subset[j]) {
				t.Fatal("shared inversion changed the wrong readers")
			}
			if !g.subset[j] && apart.answers[j] != v {
				t.Fatal("changed a private reader")
			}
			if g.subset[j] && (apart.answers[j] != v) != (apart.answers[k] != base.answers[k]) {
				split++
			}
		}
	}
	if flips == 0 || flips == disputes || global == 0 || global == disputes || split == 0 {
		t.Fatal("missing intervention")
	}
}

func TestPaidReadingsOnly(t *testing.T) {
	r := rand.New(rand.NewPCG(firstSeed, 1))
	e, _ := setup(r, "shared")
	fit, err := s.Fit(e.panels(r))
	if err != nil {
		t.Fatal(err)
	}
	for range 64 {
		w := e.draw(r)
		for _, mode := range modes {
			var seen set
			n := 0
			d := investigate(w.public, fit, mode, func(i int) int {
				if seen[i] || n >= budget {
					t.Fatal("invalid query")
				}
				for j, asked := range seen {
					if asked && (mode == s.Active || mode == s.Grouped) && fit.Group[i] == fit.Group[j] {
						t.Fatal("asked the same component twice")
					}
				}
				seen[i] = true
				n++
				return w.answers[i]
			})
			if n != budget {
				t.Fatal("did not spend matched budget")
			}
			again := investigate(w.public, fit, mode, func(i int) int {
				if !seen[i] {
					t.Fatal("consulted an unselected reading")
				}
				return w.answers[i]
			})
			if again != d {
				t.Fatal("changed decision on replay")
			}
		}
	}
}

func TestScoring(t *testing.T) {
	var x scores
	for _, pair := range [][2]int{{0, -1}, {1, -1}, {0, 1}, {1, 1}, {2, 1}} {
		w := dispute{truth: pair[0]}
		d := decision{result: q.Result{Spent: 3, Pick: pair[1], Prob: [3]float64{1, 0, 0}}, origins: [budget]int{0, 2, 3}}
		x.record(0, w, set{true, false, false, true}, d)
	}
	if x.correct != 2 || x.deferred != 2 || x.correctChanges != 1 || x.falseChanges != 2 || x.harms != 1 || x.reuse != 5 || x.outside != 5 || x.brier != 6 {
		t.Fatal("miscounted holds, corrections or reuse")
	}
	if x.report(false)["reuse"] != nil || new(scores).report(true)["precision"] != nil {
		t.Fatal("undefined ratio")
	}
	var det detector
	det.record(set{true, true, true}, s.Report{Group: [s.Count]int{1, 1, 3, 3, 5, 6, 7, 8}})
	if det != (detector{expected: 3, found: 1, links: 2}) {
		t.Fatal("incorrect pair accounting", det)
	}
}

func TestRandomMembershipAndMatchedMarginals(t *testing.T) {
	var counts [s.Count]int
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
		e, _ := setup(r, "shared")
		if e.group().size() != blockSize {
			t.Fatal("wrong group size")
		}
		for i, v := range e.subset {
			if v {
				counts[i]++
			}
		}
	}
	for _, n := range counts {
		if n == 0 || n == seeds {
			t.Fatal("fixed membership by origin", counts)
		}
	}
	// Compare both noise mechanisms against the same theoretical error
	// probability. Private errors and extra flips cancel when both occur.
	for _, condition := range []string{"shared", "independent"} {
		r := rand.New(rand.NewPCG(42, 9))
		e, _ := setup(r, condition)
		var errors [s.Count]int
		const draws = 100000
		for range draws {
			for i, v := range e.expose(r, r.IntN(100), s.Row{}) {
				errors[i] += v
			}
		}
		for i, p := range advertised {
			flip := 0
			if e.subset[i] {
				flip = e.rate
			}
			want := (p*flip + (100-p)*(100-flip)) * draws / 10000
			if delta := errors[i] - want; delta < -draws/100 || delta > draws/100 {
				t.Fatal("wrong marginal", condition, i, delta)
			}
		}
	}
}

func TestExhaustedGroupAndAdvertisedControl(t *testing.T) {
	r := rand.New(rand.NewPCG(firstSeed, 1))
	e, _ := setup(r, "refreshed")
	fit, err := s.Fit(e.panels(r))
	if err != nil {
		t.Fatal(err)
	}
	w := e.draw(r)
	read := func(i int) int { return w.answers[i] }
	d := investigate(w.public, fit, s.Active, read)
	if d.result.Spent != 1 || d.result.Pick != -1 {
		t.Fatal("counted dependent readers as corroboration")
	}
	a := investigate(w.public, fit, factory, read)
	if a.result.Spent != budget || a != investigate(w.public, s.Report{}, factory, read) {
		t.Fatal("advertised baseline used the fit")
	}
}
