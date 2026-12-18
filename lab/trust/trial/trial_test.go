package trial

import (
	"slices"
	"testing"

	t "github.com/WillBeebe/cogitamus/lab/trust"
)

func TestMatchedWorlds(tst *testing.T) {
	const n, h = 80, 128
	for seed := int64(1); seed <= 4; seed++ {
		run := New(seed, "mixed", n, h)
		if !slices.Equal(run, New(seed, "mixed", n, h)) ||
			!slices.Equal(run[n:], New(seed, "mixed", 0, h)) ||
			!slices.Equal(run[:n], New(seed, "mixed", n, 0)) {
			tst.Fatal("training and holdout streams are coupled")
		}
		for _, condition := range []string{"hidden", "equal", "shift"} {
			other := New(seed, condition, n, h)
			if condition != "equal" && !slices.Equal(run[:n], other[:n]) {
				tst.Fatal("holdout intervention leaked into calibration", condition)
			}
			for i, w := range other {
				base := run[i]
				if base.Topic != w.Topic || base.Truth != w.Truth || base.Actual != w.Actual || w.Initial[0].Speaker == w.Initial[1].Speaker {
					tst.Fatal("unmatched world", condition, i)
				}
				for j, c := range w.Initial {
					if c.Speaker != base.Initial[j].Speaker || c != w.Reports[c.Speaker] {
						tst.Fatal("initial pair mismatch", condition, i)
					}
				}
				for s, c := range w.Reports {
					origin := w.Actual[s]
					if w.Actual[origin] != origin || c.Value != w.Reports[origin].Value || c.Speaker != s || c.Origin != w.Origins[s] {
						tst.Fatal("invalid report or quote", condition, i)
					}
					if condition == "hidden" && i >= n {
						if c.Origin != s || c.Value != base.Reports[s].Value {
							tst.Fatal("mask changed a value", i)
						}
					} else if c.Origin != origin {
						tst.Fatal("unexpected mask", condition, i)
					}
				}
			}
		}
	}
}

func TestSpecialistAssignments(tst *testing.T) {
	variants := map[[t.Topics]int]bool{}
	for seed := int64(1); seed <= 12; seed++ {
		best := Best(seed)
		variants[best] = true
		for i, row := range profiles(seed) {
			if row[best[i]] != 0 {
				tst.Fatal("specialist mismatch")
			}
			slices.Sort(row[:])
			for j, rank := range row {
				if j != rank {
					tst.Fatal("duplicate rank", seed, i)
				}
			}
		}
	}
	if len(variants) < 2 {
		tst.Fatal("fixed source IDs")
	}
}
