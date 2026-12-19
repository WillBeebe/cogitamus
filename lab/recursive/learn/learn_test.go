package learn

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
)

func standards() []d.Sample {
	b := sim.Bench{Seed: 112001, Sensor: sim.Instrument(112001, "four")}
	return b.Calibration(Calibration)
}

func TestRecursiveGrammar(t *testing.T) {
	rows := standards()
	tab := projections(rows[:train])
	var masks []flips
	seen := map[string]bool{}
	for n, count := range []int{242, 2816, 26624} {
		g := grammar(n + 2)
		start := len(masks)
		if len(g.nodes)-start != count {
			t.Fatal("incorrect new layer size", n+2)
		}
		best, next := shortlist(g, masks, tab, rows[:train])
		masks = next
		if len(best) != finalists {
			t.Fatal(len(best))
		}
		for i := start; i < len(g.nodes); i++ {
			x := g.nodes[i]
			key := fmt.Sprint(x.code)
			m := r.Model{Program: x.code}
			if _, err := m.Tokens(); err != nil || seen[key] {
				t.Fatal("malformed or repeated node", x)
			}
			seen[key] = true
			// Check the accelerated search against the standalone interpreter.
			for _, j := range []int{0, 37, 63, 64, 88, 127, 128, 143} {
				want := m.Active(rows[j].Mass, rows[j].Action)
				if (masks[i][j/64]>>(j%64)&1 == 1) != want {
					t.Fatal(i, j)
				}
			}
		}
	}
}

func TestOneMonitorBitChangesSearch(t *testing.T) {
	rows := standards()
	before := slices.Clone(rows)
	all := Compare(rows)
	if !slices.Equal(rows, before) {
		t.Fatal("rewrote calibration bits")
	}
	for mode, want := range all {
		if got := Fit(rows, mode); !reflect.DeepEqual(got, want) {
			t.Fatal(mode, got, want)
		}
	}
	// Freeze development. Program selection at each size must be invariant
	// when only the monitor is edited. Recreate the shallow monitor predictor.
	p := all["frozen"].Model.Program
	corrected := make([]d.Sample, development)
	correct(corrected, rows[:development], p)
	m := r.Model{Program: p, Weights: d.Train(d.Model{}, corrected)}
	for i, x := range rows[development:] {
		bit := 0
		if m.Score(x.Mass, x.Action) > 0 {
			bit = 1
		}
		if i < Tolerance {
			bit ^= 1
		}
		rows[development+i].Bit = bit
	}
	a := Fit(rows, "adaptive")
	rows[development+Tolerance].Bit ^= 1
	b := Fit(rows, "adaptive")
	if len(a.Stages) != 1 || len(b.Stages) < 2 || a.Stages[0].Errors != 10 || b.Stages[0].Errors != 11 {
		t.Fatal(a.Stages, b.Stages)
	}
	for i, x := range Fit(rows, "always").Stages {
		if !slices.Equal(x.Program, all["always"].Stages[i].Program) {
			t.Fatal("monitor leaked into proposed expression")
		}
	}
	// A caller cannot mutate the shared grammar through a returned program.
	clear(a.Model.Program)
	clear(a.Stages[0].Program)
	if !reflect.DeepEqual(Compare(before), all) {
		t.Fatal("shared search state")
	}
}

func TestConstantInputDoesNotForceGrowth(t *testing.T) {
	rows := standards()
	for i := 1; i < len(rows); i++ {
		rows[i] = rows[0]
	}
	got := Fit(rows, "adaptive")
	if got.Unresolved || len(got.Stages) != 1 || got.Stages[0].Errors != 0 || !slices.Equal(got.Model.Program, []uint16{r.Off}) {
		t.Fatal(got)
	}
}
