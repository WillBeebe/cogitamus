package sim

import (
	"slices"
	"testing"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
	old "github.com/WillBeebe/cogitamus/lab/structure/sim"
)

func TestIdenticalCalibration(t *testing.T) {
	for family, first := range map[string]int{"linear": 103001, "composite": 105001, "triple": 106001} {
		for seed := first; seed < first+128; seed++ {
			x := old.Bench{Sensor: old.Instrument(seed, family), Seed: seed}
			y := Bench{Sensor: Instrument(seed, family), Seed: seed}
			if !y.Sensor.Valid() || !slices.Equal(x.Calibration(256), y.Calibration(256)) {
				t.Fatal("old calibration changed", family, seed)
			}
		}
	}
}

func TestSwitchBoundaries(t *testing.T) {
	sensor := Instrument(1, "four")
	for _, p := range [][]uint16{nil, {2, 1}, {2, 0, 1}, {2, 6, 1}, {2, 1, 0}, {2, 1, 12}, {2, 5, 13}, {3}, {4}, {2, 1, 1, 2, 1, 13, 3}, {2, 1, 13, 2, 2, 13}, {2, 1, 1, 3}, {1, 1}, {5}} {
		sensor.Switch = p
		if sensor.Valid() {
			t.Fatal("accepted malformed program", p)
		}
	}
	sensor.Switch = []uint16{2, 1, 13, 2, 2, 17, 4, 2, 3, 1, 3}
	if !sensor.Valid() {
		t.Fatal("valid switch rejected")
	}
	mass := [5]int{12, 15, 18, 9, 1}
	both := inv.Action{1, -1, 1, -1, 1}
	if !sensor.Flips(mass, both) || sensor.Flips(mass, inv.Action{1, -1, 0, 0, 1}) {
		t.Fatal("presence check")
	}
	mass[1]++
	if sensor.Flips(mass, both) {
		t.Fatal("threshold equality")
	}
}

func TestFifthInputNecessary(t *testing.T) {
	// Hold all pads occupied while toggling one threshold at a time.
	// Each feature independently changes the answer, so omitting any one
	// object from a reversal program cannot reproduce this switch.
	for seed := 1; seed <= 128; seed++ {
		sensor := Instrument(seed, "five")
		a := inv.Action{1, -1, 1, -1, 1}
		m := [5]int{8, 8, 8, 8, 1}
		if !sensor.Valid() || !sensor.Flips(m, a) {
			t.Fatal("missing loose mass", seed)
		}
		for j := range 4 {
			n := m
			n[j] = 24
			if sensor.Flips(n, a) {
				t.Fatal("ignored parcel", j, seed)
			}
		}
		a[4] = 0
		if sensor.Flips(m, a) {
			t.Fatal("ignored loose mass", seed)
		}
	}
}
