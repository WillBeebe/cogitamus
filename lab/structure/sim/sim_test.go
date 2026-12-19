package sim

import (
	"slices"
	"testing"

	base "github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
)

func TestCalibrationDoesNotDependOnKey(t *testing.T) {
	for _, name := range []string{"linear", "loose", "threshold", "composite", "triple"} {
		b := Bench{Sensor: Instrument(105002, name), Seed: 105002}
		rows := b.Calibration(256)
		b.Masses = [5]int{13, 10, 11, 24, 6}
		if b.Valid() != (name != "triple") {
			t.Fatal(name, "unexpected acceptance")
		}
		if !slices.Equal(rows, b.Calibration(256)) {
			t.Fatal("unknown key affected standards")
		}
		for _, row := range rows {
			if row.Bit != b.Sensor.Read(row.Mass, row.Action) {
				t.Fatal(name, "inconsistent bit")
			}
		}
	}
}

func TestLooseRepeatsDiscoveryStress(t *testing.T) {
	for seed := 96001; seed <= 96128; seed++ {
		earlier := (base.Bench{Sensor: base.Instrument(seed), Seed: seed}).Calibration(256)
		sensor := Instrument(seed, "loose")
		for i, x := range (Bench{Sensor: sensor, Seed: seed}).Calibration(256) {
			want := earlier[i]
			if want.Action[4] != 0 {
				want.Bit = 1 - want.Bit
			}
			if x != want {
				t.Fatal(seed, i)
			}
		}
	}
}

func TestSwitchRequiresPlacement(t *testing.T) {
	sensor := Instrument(105002, "composite")
	sensor.Gate = s.Gate{Op: "xor", A: s.Atom{Slot: 1, Min: 16}, B: s.Atom{Slot: 3, Min: 12}}
	a := inv.Action{-1, 1, 1, -1, 0}
	for mask := range 4 {
		m := [5]int{10, 15 + (mask & 1), 10, 11 + (mask >> 1), 5}
		flipped := sensor.Flips(m, a)
		if flipped != (mask == 1 || mask == 2) {
			t.Fatal("XOR mismatch", mask)
		}
		if sensor.Flips(m, inv.Action{1, 0, -1, 0, 0}) {
			t.Fatal("off-pad objects activated the switch")
		}
		sensor.Gate.Op = "and"
		if sensor.Flips(m, a) != (mask == 3) {
			t.Fatal("AND mismatch", mask)
		}
		sensor.Gate.Op = "xor"
	}
}
