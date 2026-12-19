package main

import (
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"testing"
)

func TestUnpaidReadingsAndScoresCannotChangeChoices(t *testing.T) {
	x := fit(base)
	var r scene
	for j := range n {
		r.Lessons[j] = x.lessons[0]
		r.Checks[j] = x.row
	}
	var a, b s.Memory
	for i := range s.Rounds {
		want := buy(&a, "learn", i, &r)
		alt := r
		for j := range n {
			if j != want.Picks[0] && j != want.Picks[1] {
				alt.Checks[j].Bit ^= 1
			}
			alt.Rates[j] = 95
			alt.Inverted[j] = true
			alt.Keep[j], alt.Flip[j] = 4, 1
			alt.Disagree[j] = !r.Disagree[j]
		}
		got := buy(&b, "learn", i, &alt)
		if want != got || a != b {
			t.Fatal(i, "used unpurchased evidence")
		}
	}
}

func TestScheduleAndPairedBudgets(t *testing.T) {
	b := new(bank)
	model := fit(base + 9)
	for j := range b {
		b[j] = model
	}
	stable := schedule(b, base, "stable")
	change := schedule(b, base, "change")
	if stable[0].Rates != stable[63].Rates {
		t.Fatal("rates drifted")
	}
	for i := range stable {
		a, c := &stable[i], &change[i]
		for j := range n {
			if (a.Rates[j] == c.Rates[j]) != (i < 32) || a.Random != c.Random || a.Checks[j] != c.Checks[j] {
				t.Fatal(i, j)
			}
		}
	}
	for _, mode := range append([]string{"recent"}, policies...) {
		var a tally
		score(&a, stable, mode)
		expected := s.Budget
		if mode == "trust" {
			expected = 0
		}
		if mode == "all" {
			expected = n
		}
		if a.checks != expected*s.Rounds || a.unchecked != 4*(size-a.checks) || a.cases != 4*size {
			t.Fatal(mode, a)
		}
	}
	var a, bm, c, d s.Memory
	for i := range stable {
		learned := buy(&a, "learn", i, &stable[i])
		local := buy(&bm, "local", i, &stable[i])
		random := buy(&c, "random", i, &stable[i])
		reset := buy(&d, "reset", i, &stable[i])
		if learned.Picks != local.Picks || a != bm || random.Picks != reset.Picks {
			t.Fatal("unmatched purchases", i)
		}
	}
}

func TestRollingWindowOnlyForgetsPaidSamples(t *testing.T) {
	var w window
	var m s.Memory
	for i := range 6 {
		v := s.Verdict{Plan: s.Plan{Picks: [2]int{0, 1}}, Disagree: [2]bool{i < 2, true}}
		for k, j := range v.Picks {
			m.Seen[j]++
			if v.Disagree[k] {
				m.Miss[j]++
			}
		}
		w.trim(&m, v)
	}
	if m.Seen != [n]int{4, 4} || m.Miss != [n]int{0, 4} {
		t.Fatal(m)
	}
}

func TestReversalIncludesZeroMargin(t *testing.T) {
	model := u.Model{Program: []uint16{1}}
	row := fit(base).row
	if (corrected{model}).Score(row.Mass, row.Action) != 1 {
		t.Fatal("zero margin must reverse to one")
	}
}
