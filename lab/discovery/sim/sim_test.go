package sim

import (
	"slices"
	"testing"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

func TestKnownStandards(t *testing.T) {
	b := Bench{Seed: 96009, Sensor: Instrument(96009)}
	short := b.Calibration(32)
	b.Masses = [5]int{8, 12, 19, 14, 6}
	if !b.Valid() {
		t.Fatal("unexpected instrument")
	}
	data := b.Calibration(256)
	if !slices.Equal(short, data[:len(short)]) {
		t.Fatal("calibration depends on unknown load or sample count")
	}
	for _, x := range data {
		b.Masses = x.Mass
		if !b.Valid() || !inv.Valid(x.Action) || b.Sensor.Read(x.Mass, x.Action) != x.Bit {
			t.Fatal("invalid standard")
		}
	}
}

func TestBoundary(t *testing.T) {
	s := Sensor{Left: [5]int{8, 8, 8, 8, 8}, Right: [5]int{-8, -8, -8, -8, -8}}
	m, a := [5]int{12, 12, 9, 18, 5}, inv.Action{1, -1, 0, 0, 0}
	if !s.Valid() || s.Read(m, a) != 0 {
		t.Fatal("a tie must read zero")
	}
	s.Offset = 1
	if s.Read(m, a) != 1 {
		t.Fatal("ignored offset")
	}
	s.Right[1] = 8
	if s.Valid() {
		t.Fatal("accepted inconsistent polarity")
	}
}
