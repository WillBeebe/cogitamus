package main

import (
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
)

func TestIllustrations(t *testing.T) {
	trials := fixture()["trials"].([]trial)
	answers := replay()["trials"].([]answer)
	if len(trials) != 5 || len(answers) != 5 || !reflect.DeepEqual(trials[0].Bench, trials[1].Bench) || trials[0].Kit != trials[1].Kit {
		t.Fatal("paired inputs differ")
	}
	for i, x := range trials {
		b, k := x.Bench, x.Kit
		if !b.Valid() || b.Masses != masses(k, answers[i].Key) {
			t.Fatal(i, "wrong test load")
		}
		rows := b.Calibration(calibration)
		result := learn.Fit(rows, x.Mode)
		if !reflect.DeepEqual(result, learn.Compare(rows)[x.Mode]) {
			t.Fatal(i, "capped search differs from device path")
		}
		var errors []int
		for _, stage := range result.Stages {
			errors = append(errors, stage.Errors)
		}
		if !slices.Equal(errors, [][]int{{19}, {19, 6}, {26, 18, 1}, {1}, {29, 27, 29}}[i]) {
			t.Fatal(i, "monitor changed", errors)
		}
		failed := i == 0 || i == 4
		if result.Unresolved != failed || equivalent(result.Model, b.Sensor) == failed {
			t.Fatal(i, "unexpected recovery")
		}
		m := transfer(result.Model)
		plan := d.Design(k, m)
		if plan != d.Design(k, result.Model) {
			t.Fatal(i, "transfer changed plan")
		}
		calls := 0
		bits, v := run(k, m, plan, func(a inv.Action) int { calls++; return b.Sensor.Read(b.Masses, a) })
		if calls != 2 || bits != [5][2]int{{1, 1}, {1, 1}, {1, 1}, {0, 0}, {0, 0}}[i] || v.Pick != [5]int{3, 2, 0, 0, 2}[i] {
			t.Fatal(i, calls, bits, v)
		}
		if (v.Pick == answers[i].Key) == failed {
			t.Fatal(i, "wrong verdict")
		}
	}
}

func TestProgramDomain(t *testing.T) {
	for _, g := range groups {
		for i := range seeds {
			sensor := sim.Instrument(g.first+i, g.name)
			if !sensor.Valid() {
				t.Fatal("invalid sensor", g.name, i)
			}
			m := r.Model{Program: sensor.Switch}
			_, err := m.Tokens()
			if (err != nil) != (g.name == "five") {
				t.Fatal("unexpected grammar boundary", g.name, i)
			}
			if i == 0 && err == nil && !equivalent(m, sensor) {
				t.Fatal("simulator and recipient disagree", g.name)
			}
		}
	}
}

func TestControls(t *testing.T) {
	var records []record
	for _, g := range groups {
		x := experiment(g.name, g.first)
		if x.scores["adaptive"] != x.scores[caps[x.limit]] {
			t.Fatal("cap differs")
		}
		y := x.scores["disconnected"]
		if y.cases != 16*kitsPerSeed || y.correct*4 != y.cases {
			t.Fatal("decoy leaked the key")
		}
		records = append(records, x)
	}
	a := reallocate(records)
	if !reflect.DeepEqual(a, reallocate(records)) {
		t.Fatal("permutation not reproducible")
	}
	var costs, matched []int
	for _, x := range records {
		costs = append(costs, x.scores["adaptive"].candidates)
		matched = append(matched, x.scores["matched"].candidates)
	}
	slices.Sort(costs)
	slices.Sort(matched)
	if !slices.Equal(costs, matched) || costs[0] == costs[len(costs)-1] {
		t.Fatal("budget or search caps changed")
	}
	var s score
	s.add(-1, 2, 2)
	if s.correct != 1 || s.strict != 0 || s.deferred != 1 {
		t.Fatal("incorrect handling of abstention")
	}
}
