package main

import (
	"reflect"
	"testing"
)

func TestSelectiveWarmStart(t *testing.T) {
	if selectiveFirstSeed != 10001 || selectiveFirstSeed+streamSeeds-1 != 10128 {
		t.Fatal("unexpected replication seed range")
	}
	trial := newWitnessTrial(1)
	got := trial.recentAnswers()
	if len(got) != 64 {
		t.Fatal("wrong history length")
	}
	for i, want := range trial.history[len(trial.history)-64:] {
		if got[i].Role != want.role || got[i].Success != want.hit {
			t.Fatal("history mismatch", i)
		}
	}
	got[0].Role = ""
	if trial.recentAnswers()[0].Role == "" {
		t.Fatal("shared mutable history")
	}
}

func TestSelectivePairedReplay(t *testing.T) {
	// Use development seeds for invariants, reserving the new seeds for
	// the independent report.
	for _, seed := range []uint64{1, 2} {
		trial := newWitnessTrial(seed)
		controls := trial.evaluate(rates[trial.profile])
		stable := trial.evaluateSelective(rates[trial.profile])
		reversed := trial.evaluateSelective(rates[swap(trial.profile)])
		if len(stable) != 8 || len(reversed) != 8 {
			t.Fatal("missing comparison")
		}
		for name, want := range controls {
			if !reflect.DeepEqual(want, stable[name]) {
				t.Fatal("altered control", name)
			}
		}
		for _, name := range []string{"selective", "reset_only"} {
			a, b := stable[name], reversed[name]
			if a.turns != len(trial.turns) || a.turns != b.turns || a.reward[pre] != b.reward[pre] || a.preAlarms != b.preAlarms {
				t.Fatal("unequal budgets or leaked future schedule", name)
			}
			if name == "reset_only" && (a.probes != 0 || b.probes != 0) {
				t.Fatal("reset_only probed")
			}
		}
	}
}

func TestSelectivePairedDifferences(t *testing.T) {
	var runs streamRuns
	for i := range runs {
		x := float64(i % 2)
		runs[i] = map[string]*streamResult{
			"selective": {reward: phases{x + 1, x, x, x + 1}},
			"adaptive":  {reward: phases{x, x + 1, x, x}},
		}
	}
	// Per-seed differences are constant, so the paired interval has zero width.
	diff := runs.selectiveMinus("adaptive")
	for _, label := range []string{"mean", "lower_95", "upper_95"} {
		if diff[label] != (phases{1, -1, 0, 1}) {
			t.Fatal("incorrect contrast", label)
		}
	}
	if runs.mean("adaptive") != (phases{.5, 1.5, .5, .5}) {
		t.Fatal("overwrote adaptive control")
	}
}
