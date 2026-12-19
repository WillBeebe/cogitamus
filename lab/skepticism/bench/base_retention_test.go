package main

import (
	"testing"

	cb "github.com/WillBeebe/cogitamus/base"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
)

func TestBaseBlindToUnpurchasedChecks(t *testing.T) {
	model := cb.Model{Contrast: .7, Persistence: .94}
	e := schedule(memoryBank(), retentionSeed, "partial")
	for _, active := range []bool{false, true} {
		a, b := model.New(), model.New()
		for i := range e {
			r := e[i].inputs
			want := baseStep(a, i+1, &r, active)
			if active && i%2 == 0 && want.Picks[0] != (i/2)%n {
				t.Fatal("missed forced visit", i)
			}
			for j := range n {
				if j != want.Picks[0] && j != want.Picks[1] {
					r.Checks[j].Bit ^= 1
				}
			}
			if got := baseStep(b, i+1, &r, active); got != want {
				t.Fatal("read unpurchased sample", active, i)
			}
		}
	}
}

func TestBaseRetentionControls(t *testing.T) {
	pool := memoryBank()
	clean := schedule(pool, retentionSeed, "stable")
	e := schedule(pool, retentionSeed, "transient")
	for _, mode := range []string{"full", "adaptive", "four", "learn", "base_rotate", "base_active"} {
		var a retention
		a.run(cb.Model{Contrast: .7, Persistence: .94}, mode, 0, e, clean)
		if a.checks != s.Budget*s.Rounds || a.cases != 4*size || a.unchecked != 4*(size-a.checks) || a.hits[0] != a.correct {
			t.Fatal("invalid budget", mode, a)
		}
		if mode != "base_active" && mode != "learn" && a.corrupt != n {
			t.Fatal("rotation missed corrupted check", mode)
		}
		switch mode {
		case "full", "adaptive", "four":
			if a.correct != memoryScore(&memoryTotals{}, e, mode, nil) {
				t.Fatal("memory replay drift", mode)
			}
		case "learn":
			if a.correct != score(&tally{}, e, mode) {
				t.Fatal("skepticism replay drift")
			}
		}
	}
}

func TestRetentionInterval(t *testing.T) {
	var a, b retention
	// Every second schedule contributes a full-scale difference.
	// Mean 1/2, sample variance 16/63, standard error 1/(2 sqrt(63)).
	for i := 0; i < retentionRuns; i += 2 {
		a.hits[i] = 4 * size
	}
	d := a.minus(&b)
	if d["mean"] != .5 || d["lower"] != .374116 || d["upper"] != .625884 {
		t.Fatal(d)
	}
}
