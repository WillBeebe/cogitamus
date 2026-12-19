package main

import (
	"math/rand/v2"
	"slices"
	"testing"

	c "github.com/WillBeebe/cogitamus/lab/calibration"
	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

func TestIdenticalMenusAndHiddenCommonError(t *testing.T) {
	if intervention("shared", true).actual() != (rates{59, 58, 58, 57, 56, 56}) {
		t.Fatal("incorrect marginal oracle")
	}
	rng := func() *rand.Rand { return rand.New(rand.NewPCG(570, 1)) }
	h, d, s := rng(), rng(), rng()
	flips := 0
	for range 512 {
		w := draw(h, intervention("healthy", true))
		a := draw(d, intervention("drift", true))
		b := draw(s, intervention("shared", true))
		if w.public != a.public || w.public != b.public || w.truth != a.truth || w.truth != b.truth || w.row != b.row {
			t.Fatal("unmatched trial or visible common inversion")
		}
		flip := w.readings[0] != b.readings[0]
		if flip {
			flips++
		}
		seen := make(map[int]int)
		for i, test := range w.public.tests {
			if (w.readings[i] != b.readings[i]) != flip {
				t.Fatal("expected either all or no channels to invert")
			}
			if test.Origin > 3 && (a.readings[i] != w.readings[i] || a.row[test.Origin-1] != w.row[test.Origin-1]) {
				t.Fatal("drift affected the wrong readers")
			}
			if j, ok := seen[test.Origin]; ok && (test != w.public.tests[j] || w.readings[i] != w.readings[j] || a.readings[i] != a.readings[j]) {
				t.Fatal("inconsistent alias")
			}
			seen[test.Origin] = i
		}
		if len(seen) != c.Count {
			t.Fatal("missing reader")
		}
	}
	if flips == 0 || flips == 512 {
		t.Fatal("missing shared error control")
	}
}

func TestUsePreviousRowsAndOnlyPaidReadings(t *testing.T) {
	var rows []c.Row
	runStream("drift", 0, func(i int, w trial, ratings [policies]rates, decisions [policies]decision) {
		// Independently rebuild each fit from scratch without current or
		// future rows, question readings, truth, or phase boundaries.
		fresh, err := c.New(advertised)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range rows[max(0, i-c.Window):] {
			if err := fresh.Observe(row); err != nil {
				t.Fatal(err)
			}
		}
		if ratings[rolling] != fresh.Ratings() || ratings[nominal] != advertised ||
			ratings[oracle] != intervention("drift", i/phaseLength == 1).actual() {
			t.Fatalf("incorrect information at case %d", i)
		}
		x, y := ratings[rolling], ratings[shuffled]
		slices.Sort(x[:])
		slices.Sort(y[:])
		if x != y {
			t.Fatal("shuffling changed the distribution")
		}
		rows = append(rows, w.row)
		for j, d := range decisions {
			n := 0
			seen := map[int]bool{}
			got := investigate(w.public, ratings[j], func(k int) int {
				origin := w.public.tests[k].Origin
				if n >= budget || origin != d.origins[n] || seen[origin] {
					t.Fatal("used a repeated or unpurchased reading")
				}
				seen[origin] = true
				n++
				return w.readings[k]
			})
			if n != budget || got != d {
				t.Fatal("decision changed without unrequested readings")
			}
		}
	})
	if len(rows) != 3*phaseLength {
		t.Fatal("incomplete stream")
	}
}

func TestScoreHoldsAndChanges(t *testing.T) {
	var s scores
	for _, v := range [][2]int{{0, -1}, {1, -1}, {0, 1}, {1, 1}, {2, 1}} {
		d := decision{result: q.Result{Pick: v[1], Prob: [3]float64{1, 0, 0}}, origins: [budget]int{1, 4, 5}}
		s.record(0, 0, v[0], d, advertised, advertised)
	}
	r := s.report(5)
	if r["accuracy"] != .4 || r["deferrals"] != .4 || r["precision"] != .333333 || r["harms"] != 1 ||
		r["correct_changes"] != 1 || r["false_changes"] != 2 || r["brier"] != 1.2 || r["top_three_share"] != .333333 {
		t.Fatal("incorrect score", r)
	}
	if new(scores).report(1)["precision"] != nil {
		t.Fatal("precision is undefined without edits")
	}
}
