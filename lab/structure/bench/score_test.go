package main

import (
	"math/rand/v2"
	"slices"
	"testing"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
)

func TestControls(t *testing.T) {
	b := sim.Bench{Sensor: sim.Instrument(replaySeed, "composite"), Seed: replaySeed}
	rows := b.Calibration(calibration)
	original := slices.Clone(rows)
	full, models := policies(rows, rand.New(rand.NewPCG(1, 18)))
	if !slices.Equal(original, rows) {
		t.Fatal("control changed the calibration data")
	}
	stripped, permuted := models["stripped"].(s.Model), models["permuted"].(s.Model)
	if stripped.Gate.Op != "none" || stripped.Weights != full.Weights {
		t.Fatal("structure ablation")
	}
	if permuted.Gate != full.Gate || permuted.Weights == full.Weights || permuted.Weights[10] != full.Weights[10] {
		t.Fatal("gain ablation")
	}
	slices.Sort(permuted.Weights[:10])
	slices.Sort(full.Weights[:10])
	if permuted.Weights != full.Weights {
		t.Fatal("not a permutation")
	}
	x := ledger{trees: map[[3]inv.Action]bool{}}
	for _, k := range kits(replaySeed) {
		x.measure(0, k, models["disconnected"], b.Sensor, true)
	}
	if x.cases != kitsPerSeed*16 || x.checks != 2*x.cases || x.correct*4 != x.cases {
		t.Fatal("decoy leaked the key")
	}
	var c counts
	c.add(1, 1, 2, inv.Verdict{Pick: -1})
	if c.correct != 1 || c.strict != 0 || c.deferred != 1 || c.unique != 0 {
		t.Fatal("incorrect deferral")
	}
}

func TestPlantedSwitches(t *testing.T) {
	gates := learn.Gates()
	for family, first := range groups {
		for seed := first; seed < first+seeds; seed++ {
			sensor := sim.Instrument(seed, family)
			if !slices.Contains(gates, sensor.Gate) {
				t.Fatal("missing ordinary switch", sensor.Gate)
			}
			if seed == first && family == "triple" {
				for _, g := range gates {
					if equivalent(g, sensor) {
						t.Fatal("stress sensor within search grammar")
					}
				}
			}
			oracle := oracle{sensor}
			for _, row := range (sim.Bench{Sensor: sensor, Seed: seed + probeOffset}).Calibration(probes) {
				if (oracle.Score(row.Mass, row.Action) > 0) != (row.Bit == 1) {
					t.Fatal("oracle disagrees", family, seed)
				}
			}
		}
	}
}
