package main

import (
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
)

func TestExamples(t *testing.T) {
	trials, answers := fixture()["trials"].([]trial), replay()["trials"].([]answer)
	if len(trials) != 5 || len(answers) != 5 || !reflect.DeepEqual(trials[0].Bench, trials[1].Bench) || trials[0].Kit != trials[1].Kit {
		t.Fatal("mismatched comparison")
	}
	var packets [][]uint16
	for i, x := range trials {
		b, k := x.Bench, x.Kit
		if !b.Valid() || b.Masses != masses(k, answers[i].Key) {
			t.Fatal("invalid load")
		}
		message := transfer(u.Teach(b.Calibration(calibration), x.Mode == "report"))
		packet, err := message.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		packets = append(packets, packet)
		if message.Review() != ([5]bool{false, true, false, true, true}[i]) {
			t.Fatal(i, message)
		}
		m := u.Keep(message)
		if message.Review() {
			fresh := sim.Bench{Seed: b.Seed + u.Offset, Sensor: b.Sensor}
			rows := fresh.Calibration(standards)
			decision := u.Repair(message, rows)
			want := [3]int{29, 16, 5}
			if i == 3 {
				want = [3]int{23, 6, 3}
			}
			if got := [3]int{message.Misses, decision.Before, decision.After}; got != want {
				t.Fatal("monitor changed", i, got)
			}
			if (i == 3) == decision.Accepted {
				t.Fatal("unexpected adoption")
			}
			m = decision.Model
		}
		plan := d.Design(k, m)
		first := b.Sensor.Read(b.Masses, plan.First)
		second := b.Sensor.Read(b.Masses, plan.Next[first])
		v := d.Evaluate(k, m, plan, [2]int{first, second})
		if v.Pick != [5]int{2, 0, 0, 0, 2}[i] || [2]int{first, second} != [5][2]int{{0, 0}, {0, 0}, {0, 0}, {1, 1}, {1, 1}}[i] {
			t.Fatal("fixture outcome changed", i, v.Pick, first, second)
		}
	}
	if !slices.Equal(packets[0][:2], packets[1][:2]) || !slices.Equal(packets[0][3:], packets[1][3:]) || packets[0][2] != 1 || packets[1][2] != 31 {
		t.Fatal("comparison must differ in the monitor count alone")
	}
	if !slices.Equal(packets[1], packets[4]) {
		t.Fatal("hidden load entered the teaching message")
	}
}

// Compare each reusable counterfactual against a fresh learner call.
// Reassign reviews without moving calibration examples between instruments.
func TestControls(t *testing.T) {
	var records []record
	for _, pair := range []struct {
		family string
		seed   int
	}{
		{"five", 113002}, {"five", 113006}, {"linear", 103001}, {"triple", 106001 + holdoutOffset},
	} {
		b := sim.Bench{Sensor: sim.Instrument(pair.seed, pair.family), Seed: pair.seed}
		message := transfer(u.Teach(b.Calibration(calibration), true))
		alt := transfer(u.Teach(b.Calibration(calibration), false))
		if !reflect.DeepEqual(alt.Model, message.Model) || alt.Review() {
			t.Fatal("masked control changed inherited model")
		}
		x := experiment(pair.family, pair.seed)
		records = append(records, x)
		if x.warned != message.Review() || x.misses != message.Misses {
			t.Fatal("wrong review allocation")
		}
		base := evaluate(b, u.Keep(alt), false, false)
		if x.scores["masked"] != base {
			t.Fatal("wrong masked result")
		}
		fresh := sim.Bench{Seed: b.Seed + u.Offset, Sensor: b.Sensor}
		sample := fresh.Calibration(standards)
		update := u.Repair(message, sample)
		if !reflect.DeepEqual(update, u.Repair(alt, sample)) {
			t.Fatal("monitor leaked into replacement model")
		}
		if x.scores["always"] != evaluate(b, update.Model, true, false) {
			t.Fatal("wrong counterfactual")
		}
		if x.scores["ungated"] != evaluate(b, update.Proposal, true, false) {
			t.Fatal("wrong proposal")
		}
		if x.warned {
			if x.scores["report"] != x.scores["always"] || x.scores["forced"] != x.scores["ungated"] {
				t.Fatal("wrong review result")
			}
			scratch := u.Scratch(sample)
			if x.scores["scratch"] != evaluate(b, scratch, true, false) {
				t.Fatal("wrong scratch result")
			}
			var saved int
			for _, z := range sample[u.FitRows:] {
				before := baseMiss(message.Model, z)
				after := baseMiss(scratch, z)
				saved += before - after
			}
			expected := u.Keep(message)
			if saved >= u.MinGain {
				expected = scratch
			}
			if x.scores["restart"] != evaluate(b, expected, true, false) {
				t.Fatal("wrong scratch veto")
			}
		} else {
			for _, mode := range []string{"report", "forced", "scratch", "restart"} {
				if x.scores[mode] != base {
					t.Fatal("unexpected review", mode)
				}
			}
		}
		y := x.scores["disconnected"]
		if y.cases != 16*kitsPerSeed || y.correct*4 != y.cases {
			t.Fatal("decoy revealed the key")
		}
	}
	a := reallocate(records, 130001)
	if !reflect.DeepEqual(a, reallocate(records, 130001)) {
		t.Fatal("non-reproducible assignments")
	}
	for _, mode := range []string{"matched", "report", "forced", "restart", "scratch"} {
		s := summary(records, mode)
		if s["reviews"] != a["reviews"] || s["standards"] != a["standards"] {
			t.Fatal("budget mismatch", mode)
		}
	}
	if subset(nil) != nil {
		t.Fatal("empty group must have no estimated rate")
	}
	var x score
	x.add(-1, 2, 2)
	if x.deferred != 1 || x.strict != 0 || x.correct != 1 {
		t.Fatal("deferral scoring")
	}
}

func baseMiss(m u.Model, row d.Sample) int {
	if (m.Score(row.Mass, row.Action) > 0) != (row.Bit == 1) {
		return 1
	}
	return 0
}
