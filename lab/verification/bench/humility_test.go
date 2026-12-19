package main

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

// The old learner generated the archived decisions independently of Reflect.
func TestReplayBranch(t *testing.T) {
	f := ninthShift()
	r := rand.New(rand.NewPCG(91065, 1))
	ratesHere := rates
	r.Shuffle(len(ratesHere), func(i, j int) { ratesHere[i], ratesHere[j] = ratesHere[j], ratesHere[i] })
	if ratesHere[1] != 50 || len(f.Past) != 8 {
		t.Fatal("wrong world or branch")
	}
	var old, newPolicy observer
	for i := 1; i <= onlineShifts; i++ {
		s := newShift(r, ratesHere, "stable")
		read := func(j int) int { return s.private[j].reference }
		greedy := old.buy("greedy", s.batch, read)
		if i < branchShift {
			if !slices.Equal(f.Past[i-1], old.past[i-1]) || len(old.past[i-1]) != 2 {
				t.Fatal("prefix mismatch", i)
			}
			newPolicy.past = append(newPolicy.past, slices.Clone(f.Past[i-1]))
			continue
		}
		alt := newPolicy.buy("humble", s.batch, read)
		if len(greedy.Order) != 0 || len(alt.Order) != budget {
			t.Fatal("incorrect spend", i)
		}
		switch i {
		case 9:
			if publicTape(s) != f.stationTape || !slices.Equal(alt.Order, []int{2, 4}) || alt.Prior != greedy.Prior {
				t.Fatal("different interventions must begin with identical beliefs and observations")
			}
			for _, j := range alt.Order {
				if alt.Reason[j] != "challenge" || alt.Support[j] != 4 || alt.Prior[j] != 1.0/12 || alt.Value[j] != 0 || read(j) == s.batch[j].Default {
					t.Fatal("expected two challenges met with disagreement")
				}
				_, switchNow, err := v.Decide(alt.Prior[j], s.batch[j].Default, read(j))
				if err != nil || switchNow {
					t.Fatal("one dissent must not change the active setting")
				}
			}
		case 10:
			if publicTape(s) != f.Next || alt.Prior[2] != 0.34375 || alt.Support[2] != 6 || greedy.Prior[2] != 1.0/12 {
				t.Fatal("only purchased receipts can change the next shift")
			}
		}
	}
}

func TestReflectionDisclosure(t *testing.T) {
	for _, mode := range reflectionModes {
		var a, b observer
		var x reflectionScore
		totalCalls := 0
		r, _, odds := world(freshSeed)
		for step := 1; step <= onlineShifts; step++ {
			s := newShift(r, odds, "stable")
			var calls []int
			p := a.buy(mode, s.batch, func(j int) int { calls = append(calls, j); return s.private[j].reference })
			if !slices.Equal(calls, p.Order) || len(calls) > budget || mode != "greedy" && len(calls) != budget {
				t.Fatal("inconsistent expenditure", mode, step)
			}
			totalCalls += len(calls)
			// The scoring inputs may vary arbitrarily once the observable
			// station batch and requested reference bits are fixed.
			var changed [v.Stations]paired
			for i := range s.private {
				s.private[i].alternate = !s.private[i].alternate
				if !slices.Contains(calls, i) {
					s.private[i].reference = -1
				}
				changed[i].good.correct = s.batch[i].Load
			}
			q := x.observe(0, &b, mode, s, changed)
			if !reflect.DeepEqual(p, q) || !reflect.DeepEqual(a.past, b.past) {
				t.Fatal("unpaid data reached observer", mode, step)
			}
		}
		if totalCalls != x.checks || x.direction[0] != x.correct {
			t.Fatal("incorrect matched case scoring")
		}
	}
}

func TestMatchedReflectionWorlds(t *testing.T) {
	for _, name := range []string{"shared", "shift"} {
		r, _, odds := world(freshSeed)
		other, _, _ := world(freshSeed)
		for i := 1; i <= onlineShifts; i++ {
			a := newShift(r, odds, "stable")
			b := newShift(other, odds, conditionAt(name, i))
			if a.batch != b.batch || !slices.Equal(a.random, b.random) {
				t.Fatal("unequal public observations")
			}
			for j, original := range a.private {
				want := original
				if i >= 33 && name == "shared" {
					want.reference = a.batch[j].Default
				}
				if i >= 33 && name == "shift" {
					want.reference ^= 1
					want.alternate = !original.alternate
				}
				if b.private[j] != want {
					t.Fatal("unexpected world change", i, name)
				}
			}
		}
	}
}

func TestUncertaintyDenominators(t *testing.T) {
	if (changeShift-1)%shifts != 0 {
		t.Fatal("intervention must fall on a window boundary")
	}
	// One confidently wrong station per shift is 1/8, independent of
	// the number of cases it serves. Case scores use the 32-case denominator.
	sample := newComparison()
	for i := range seeds {
		sample["greedy"].overconfident[i] = 1
		sample["greedy"].confident += 4
		sample["humble"].final[i] = 1
	}
	row := sample.summary(seeds, true)
	diffs := row["humble_minus_greedy"].(map[string]any)
	for key, want := range map[string]float64{"accuracy": 1.0 / 32, "false_certainty": -1.0 / 8} {
		for _, n := range diffs[key].(map[string]float64) {
			if n != want {
				t.Fatal(key, n, want)
			}
		}
	}
	scores := row["scores"].(map[string]any)["greedy"].(map[string]any)
	if scores["false_certainty"] != 0.125 || scores["confidence"] != 0.5 {
		t.Fatal("incorrect denominator")
	}
}

func TestFailureAndFreshWindows(t *testing.T) {
	replay := replayStall()
	rows := replay["shifts"].([]map[string]any)
	if len(rows) != onlineShifts {
		t.Fatal("missing replay entries")
	}
	for _, row := range rows[:branchShift-1] {
		for _, mode := range reflectionModes {
			if !reflect.DeepEqual(row[mode], row["greedy"]) {
				t.Fatal("different policy before branch")
			}
		}
	}
	scores := replay["scores"].(map[string]any)
	if scores["greedy"].(map[string]any)["checks"] != 0 || scores["humble"].(map[string]any)["checks"] != 112 {
		t.Fatal("replay totals must exclude common prefix")
	}
	all := map[string]series{}
	for _, name := range conditions {
		var bins series
		for i := range bins {
			bins[i] = newComparison()
		}
		all[name] = bins
	}
	freshTrial(0, all)
	for _, name := range conditions {
		total := newComparison()
		for i, bin := range all[name] {
			if name != "flat" && i*shifts+1 < changeShift && !reflect.DeepEqual(bin, all["stable"][i]) {
				t.Fatal("histories diverged before shift 33")
			}
			total.add(bin)
		}
		for _, mode := range reflectionModes {
			x := total[mode]
			if x.questions != onlineShifts*disputes*probes || x.correct != x.final[0] || x.checks > onlineShifts*budget || mode != "greedy" && x.checks != onlineShifts*budget {
				t.Fatal("miscounted shifts", mode)
			}
		}
	}
}

func TestConfidenceDenominators(t *testing.T) {
	table := newComparison()
	table["fill"].confident = 4
	table["fill"].overconfident[0] = 1
	summary := table.summary(seeds, true)
	rows := summary["scores"].(map[string]any)
	row := rows["fill"].(map[string]any)
	if row["error_given_confident"] != 0.25 || row["false_certainty"] != ratio(1, seeds*v.Stations) || rows["greedy"].(map[string]any)["error_given_confident"] != nil {
		t.Fatal("conditional confidence error uses the wrong denominator")
	}
	if summary["challenge_minus_fill"].(map[string]any)["false_certainty"].(map[string]float64)["mean"] != -ratio(1, seeds*v.Stations) {
		t.Fatal("incorrect matched comparison")
	}
}
