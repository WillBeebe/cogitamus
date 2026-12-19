package main

import (
	"maps"
	"math/rand/v2"
	"slices"
	"testing"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
	v "github.com/WillBeebe/cogitamus/lab/verification"
)

func TestMatchedConditions(t *testing.T) {
	for seed := range seeds {
		world := func(scenario string, odds [v.Families]int) ([]v.Receipt, shift) {
			r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
			h := train(r, odds, scenario)
			return h, newShift(r, odds, scenario)
		}
		h, stable := world("stable", rates)
		for i, row := range h {
			if row.Family != i%v.Families {
				t.Fatal("unbalanced training prefix")
			}
		}
		for _, scenario := range []string{"shift", "noisy", "shared", "flat"} {
			past, s := world(scenario, rates)
			if stable.batch != s.batch || !slices.Equal(s.random, stable.random) {
				t.Fatal("visible deployment conditions changed", scenario)
			}
			if scenario == "flat" {
				fixed, flat := world("stable", [v.Families]int{50, 50, 50, 50})
				if !slices.Equal(fixed, past) || flat.private != s.private {
					t.Fatal("family signal in flat control")
				}
				continue
			}
			if !slices.Equal(h, past) {
				t.Fatal("deployment stress leaked into training")
			}
			for j, x := range s.private {
				base := stable.private[j]
				bit := s.batch[j].Default
				if scenario == "shift" {
					if base.alternate == x.alternate || base.reference == x.reference {
						t.Fatal("incorrect mirror")
					}
					continue
				}
				if base.alternate != x.alternate {
					t.Fatal("changing the checker changed the world")
				}
				if scenario == "shared" && x.reference != bit {
					t.Fatal("checker escaped shared fault")
				}
				if scenario == "noisy" && base.reference != x.reference && (x.reference != bit) == x.alternate {
					t.Fatal("less reliable checker gained a correct answer")
				}
			}
		}
	}
}

func TestOnlyPurchasedBits(t *testing.T) {
	r := rand.New(rand.NewPCG(4421, 1))
	s := newShift(r, rates, "stable")
	h := train(r, rates, "stable")
	for _, past := range [][]v.Receipt{h, nil, slices.Repeat([]v.Receipt{{Family: 0}, {Family: 1}, {Family: 2}, {Family: 3}}, history)} {
		plans := allocations(past, s.batch, s.random)
		learned := plans["learned"]
		if len(learned.Order) > budget || len(plans["full"].Order) != v.Stations ||
			len(plans["prior"].Order) != 0 || len(plans["switch"].Order) != 0 {
			t.Fatal("invalid budget")
		}
		for _, m := range []string{"random", "traffic", "uncertain"} {
			if len(plans[m].Order) != len(learned.Order) || plans[m].Prior != learned.Prior {
				t.Fatal("unmatched budget or prior", m)
			}
		}
		for mode, p := range plans {
			var read []int
			chosen := deploy(p, s.batch, func(j int) int {
				if slices.Contains(read, j) || !slices.Contains(p.Order, j) {
					t.Fatal("unauthorized reference", mode)
				}
				read = append(read, j)
				return s.private[j].reference
			})
			if !slices.Equal(p.Order, read) {
				t.Fatal("selection mismatch", mode)
			}
			for j, station := range s.batch {
				if !slices.Contains(read, j) && chosen[j] != (p.Prior[j] > .5) {
					t.Fatal("unchecked station used external information", mode)
				}
				if mode == "switch" && !chosen[j] {
					t.Fatal("failed to switch")
				}
				if mode == "cold" && p.Prior[j] != .5 {
					t.Fatal("cold policy used history")
				}
				if mode == "traffic" && slices.Contains(read, j) && station.Load < 8 {
					t.Fatal("missed busiest station")
				}
			}
		}
	}
}

func TestMatchedDisputes(t *testing.T) {
	r := rand.New(rand.NewPCG(263, 2))
	for range perSeed {
		d := newDispute(r)
		var seen []int
		result := d.public.investigate(func(i int) int {
			if slices.Contains(seen, i) {
				t.Fatal("duplicate origin")
			}
			seen = append(seen, i)
			return d.tape[i]
		})
		if len(seen) != probes || result.Spent != probes {
			t.Fatal("unmatched case spend")
		}
		var p paired
		p.add(&d)
		if !d.invert && p.good != p.bad {
			t.Fatal("settings disagreed without shared inversion")
		}
		if d.invert {
			d.invert = false
			for k := range d.tape {
				d.tape[k] ^= 1
			}
			var flipped paired
			flipped.add(&d)
			if p.bad != flipped.good {
				t.Fatal("did not invert complete tape")
			}
		}
	}
}

func TestAccounting(t *testing.T) {
	var x outcomes
	for _, tt := range [][2]int{{0, -1}, {2, -1}, {0, 1}, {2, 1}, {1, 1}} {
		x.record(&dispute{truth: tt[0]}, q.Result{Pick: tt[1], Spent: probes})
	}
	if x != (outcomes{correct: 2, deferred: 2, correctChanges: 1, falseChanges: 2, harms: 1, questions: 5 * probes}) {
		t.Fatal("incorrect dispute accounting", x)
	}
	var s shift
	var pairs [v.Stations]paired
	for i, n := range traffic {
		s.batch[i].Load = n
		s.private[i].alternate = i != 7
		pairs[i].good.correct = n
	}
	var total scores
	total.record(3, v.Plan{}, s, pairs)
	if total.stations != 1 || total.direction[3] != 10 || total.final[3] != 10 || total.correct != 10 {
		t.Fatal("traffic weighting or scorekeeping error")
	}
}

func TestCurveEndpoints(t *testing.T) {
	d := simulate("stable")
	scores := d["scores"].(map[string]any)
	byBudget := d["budgets"].([]map[string]any)
	byHistory := d["training"].([]map[string]any)
	same := func(row map[string]any, mode string) {
		t.Helper()
		x := maps.Clone(row)
		delete(x, "budget")
		delete(x, "history_per_family")
		if !maps.Equal(x, scores[mode].(map[string]any)) {
			t.Fatal("curve disagrees with matched arm", mode)
		}
	}
	same(byBudget[0], "prior")
	same(byBudget[budget], "learned")
	same(byHistory[0], "cold")
	same(byHistory[len(byHistory)-1], "learned")
	for k, row := range byBudget {
		if row["checks"].(int) > totalShifts*k || row["questions"] != float64(probes) {
			t.Fatal("exceeded budget or uneven case probes")
		}
	}
}
