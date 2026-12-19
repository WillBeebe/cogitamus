package main

import (
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
)

func TestNestedTeacherNoise(t *testing.T) {
	b := sim.Bench{Sensor: sim.Instrument(stressFirst, "four"), Seed: stressFirst}
	clean := b.Calibration(calibration)
	previous := slices.Clone(clean)
	for _, level := range stressLevels {
		rows, changed := corrupt(clean, b.Seed, level.percent)
		count := 0
		for i, x := range rows {
			if x.Mass != clean[i].Mass || x.Action != clean[i].Action {
				t.Fatal("changed a physical input")
			}
			if x.Bit != clean[i].Bit {
				count++
			} else if previous[i].Bit != x.Bit {
				t.Fatal("non-nested noise")
			}
		}
		if count != changed || level.percent == 0 && count != 0 || level.percent == 100 && count != calibration {
			t.Fatal(level.name, count)
		}
		previous = rows
	}
	if !slices.Equal(clean, b.Calibration(calibration)) {
		t.Fatal("changed the clean calibration data")
	}
}

func TestStressIndependence(t *testing.T) {
	b := sim.Bench{Sensor: sim.Instrument(stressFirst, "four"), Seed: stressFirst}
	fresh := sim.Bench{Sensor: b.Sensor, Seed: b.Seed + u.Offset}
	for _, level := range stressLevels {
		row, n := stressed(b.Seed, level.percent)
		noisy, count := corrupt(b.Calibration(calibration), b.Seed, level.percent)
		l := transfer(u.Teach(noisy, true))
		incumbent := u.Keep(l)
		update := u.RepairFour(l, fresh.Calibration(standards))
		if count != n || row.warned != l.Review() || len(update.Proposal.Program) > 15 {
			t.Fatal("wrong condition", level.name)
		}
		if row.scores["masked"] != evaluate(b, incumbent, false, false) || row.scores["always"] != evaluate(b, update.Model, true, false) {
			t.Fatal("evaluation did not use clean loads", level.name)
		}
		expected := row.scores["masked"]
		if row.warned {
			expected = row.scores["always"]
		}
		if row.scores["report"] != expected {
			t.Fatal("unexpected review", level.name)
		}
	}
}

func TestMatchedRandom(t *testing.T) {
	// Two instruments and one review. Enumerating both possible allocations
	// averages (5+2) and (3+1) correct out of eight. Probe gains cancel.
	records := []record{
		{scores: map[string]score{"masked": {cases: 6, correct: 3, hits: 20}, "always": {cases: 6, correct: 5, hits: 23}, "report": {reviews: 1}}},
		{scores: map[string]score{"masked": {cases: 2, correct: 2, hits: 8}, "always": {cases: 2, correct: 1, hits: 5}, "report": {}}},
	}
	expected := randomExpectation(records)
	if expected["reviews"] != 1 || expected["standards"] != standards || expected["accuracy"] != round(11.0/16) || expected["bit_accuracy"] != round(28.0/(2*probes)) {
		t.Fatal(expected)
	}
}
