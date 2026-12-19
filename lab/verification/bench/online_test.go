package main

import (
	"math/rand/v2"
	"slices"
	"testing"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

func TestPaidHistoryOnly(t *testing.T) {
	for _, mode := range onlineModes {
		r := rand.New(rand.NewPCG(onlineFirstSeed, 1))
		l := learner{mode: mode}
		var archive []v.Receipt
		for range onlineShifts {
			s := newShift(r, rates, "stable")
			prev := learn(archive, s.batch, budget)
			var seen []int
			p, paid := l.buy(s.batch, s.random, func(j int) int {
				if len(seen) >= budget || slices.Contains(seen, j) {
					t.Fatal("duplicate or excess online check", mode)
				}
				seen = append(seen, j)
				return s.private[j].reference
			})
			if p.Prior != prev.Prior || !slices.Equal(p.Order, seen) {
				t.Fatal("used current or unpaid receipt", mode)
			}
			if mode == "learned" && !slices.Equal(prev.Order, seen) {
				t.Fatal("learned order changed after first reference")
			}
			for j, bit := range paid {
				if !slices.Contains(seen, j) && bit != -1 {
					t.Fatal("received extra reference")
				}
			}
			for _, j := range seen {
				x := s.batch[j]
				if paid[j] != s.private[j].reference {
					t.Fatal("incorrect reference")
				}
				if mode != "cold" {
					archive = append(archive, v.Receipt{Family: x.Family, Default: x.Default, Reference: paid[j]})
				}
			}
			if !slices.Equal(l.past, archive) {
				t.Fatal("incorrect history", mode)
			}
		}
	}
}

// A real failure from the benchmark. Four apparently unanimous checks
// in each family make further checks look worthless. One family is
// genuinely 50:50. No receipt can correct the model once buying stops.
func TestGreedyCanStall(t *testing.T) {
	r := rand.New(rand.NewPCG(91065, 1))
	odds := rates
	r.Shuffle(len(odds), func(i, j int) { odds[i], odds[j] = odds[j], odds[i] })
	l := learner{mode: "learned"}
	for j := range onlineShifts {
		s := newShift(r, odds, "stable")
		p, _ := l.buy(s.batch, s.random, func(k int) int { return s.private[k].reference })
		if j < 8 {
			continue
		}
		if len(p.Order) != 0 || len(l.past) != 16 {
			t.Fatal("expected a stalled archive")
		}
		for k, station := range s.batch {
			if odds[station.Family] == 50 && p.Prior[k] != 1.0/12 {
				t.Fatal("expected overconfidence for a balanced family")
			}
		}
	}
}

func TestNoLearningFromOutcomes(t *testing.T) {
	r := rand.New(rand.NewPCG(91501, 1))
	a, b := learner{mode: "learned"}, learner{mode: "learned"}
	var x, y ledger
	for range onlineShifts {
		s := newShift(r, rates, "stable")
		x.observe(0, &a, s, [v.Stations]paired{})
		// Replace every hidden direction, alter downstream outcomes and
		// poison every reference not in the requested set.
		order := b.plan(s.batch, s.random).Order
		var different [v.Stations]paired
		for j := range s.batch {
			s.private[j].alternate = !s.private[j].alternate
			if !slices.Contains(order, j) {
				s.private[j].reference = -1
			}
			different[j].good.correct = s.batch[j].Load
		}
		y.observe(0, &b, s, different)
		if !slices.Equal(a.past, b.past) {
			t.Fatal("hidden data affected learning")
		}
	}
	if y.correct == x.correct || x.direction[0]+y.direction[0] != onlineShifts*disputes {
		t.Fatal("scores should reflect different worlds")
	}
}

func TestReplayTrajectory(t *testing.T) {
	var first, replay [windows]results
	for i := range first {
		first[i] = newResults()
		replay[i] = newResults()
	}
	trajectory(64, &first)
	trajectory(64, &replay)
	for _, m := range onlineModes {
		var whole ledger
		for i, bin := range first {
			if *bin[m] != *replay[i][m] {
				t.Fatal("trajectory changed on replay", m, i)
			}
			whole.add(bin[m])
		}
		if whole.final[64] != whole.correct || whole.questions != onlineShifts*disputes*probes {
			t.Fatal("window accounting error", m)
		}
		if m == "learned" && (whole.under != 56 || whole.checks != 16) {
			t.Fatal("history was not carried across windows")
		}
		if (m == "cold" || m == "traffic" || m == "random") && whole.checks != onlineShifts*budget {
			t.Fatal("comparison failed to spend its budget", m)
		}
	}
}
