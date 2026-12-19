package main

import (
	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"testing"
)

func TestIllustrations(t *testing.T) {
	trials := fixture()["trials"].([]trial)
	answers := replay()["trials"].([]answer)
	if len(trials) != 5 || len(answers) != 5 || trials[0].Bench != trials[1].Bench || trials[2] != trials[3] {
		t.Fatal("paired trials differ")
	}
	for i, x := range trials {
		b, k := x.Bench, x.Kit
		if !b.Valid() || (b.Masses == masses(k, answers[i].Key)) != (answers[i].Channel == "working") {
			t.Fatal(i, "bad load")
		}
		rows := b.Calibration(calibration)
		m := s.Model{Gate: s.Gate{Op: "none"}, Weights: d.Train(d.Model{}, rows)}
		if x.Mode == "search" {
			m = learn.Fit(rows)
			if m.Gate != b.Sensor.Gate {
				t.Fatal("wrong gate")
			}
		}
		teacher := d.Design(k, m)
		received := transfer(m)
		plan := d.Design(k, received)
		if plan != teacher || plan.Score != 4 {
			t.Fatal(i, "wrong plan")
		}
		calls := 0
		bits, v := run(k, received, plan, func(a inv.Action) int { calls++; return b.Sensor.Read(b.Masses, a) })
		if calls != 2 || bits != [5][2]int{{0, 0}, {0, 1}, {1, 1}, {1, 1}, {1, 0}}[i] || v.Pick != [5]int{0, 3, 0, 0, 2}[i] {
			t.Fatal(i, calls, bits, v)
		}
		if (v.Pick == answers[i].Key) != (i == 1 || i == 2) {
			t.Fatal("unexpected verdict")
		}
	}
}
