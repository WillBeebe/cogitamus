package learn_test

import (
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
)

func TestSelectionAndRefit(t *testing.T) {
	for _, kind := range []string{"linear", "loose", "composite"} {
		sensor := sim.Instrument(105002, kind)
		rows := sim.Bench{Sensor: sensor, Seed: 105002}.Calibration(256)
		original := slices.Clone(rows)
		ranking := learn.Rank(rows)
		m := learn.Fit(rows)
		if len(ranking) != 242 || m.Gate != ranking[0].Gate || !slices.Equal(rows, original) {
			t.Fatal(kind, "invalid fit")
		}
		if m.Gate != sensor.Gate {
			t.Fatal(kind, "unexpected expression", m.Gate)
		}
		for i, x := range rows {
			if m.Gate.Active(x.Mass, x.Action) {
				rows[i].Bit ^= 1
			}
		}
		if m.Weights != d.Train(d.Model{}, rows) {
			t.Fatal("winner not refitted")
		}
		// Independent recount on 64 held-out standards for the winning
		// candidate. Their labels have no part in the provisional weights.
		w := d.Train(d.Model{}, rows[:192])
		n := 0
		for _, s := range rows[192:] {
			if (w.Score(s.Mass, s.Action) > 0) != (s.Bit == 1) {
				n++
			}
		}
		if n != ranking[0].Errors {
			t.Fatal(kind, n, ranking[0])
		}
		for i, r := range ranking {
			terms := map[string]int{"none": 0, "one": 1, "and": 2, "xor": 2}[r.Gate.Op]
			if r.Cost != r.Errors+2*terms || i > 0 && ranking[i-1].Cost > r.Cost {
				t.Fatal("invalid ranking", r)
			}
		}
	}
}
