package main

import (
	"encoding/json"
	"flag"
	"os"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
)

const replaySeed = 105002

type trial struct {
	Kit   inv.Kit   `json:"kit"`
	Mode  string    `json:"mode"`
	Bench sim.Bench `json:"bench"`
}

type answer struct {
	Key     int    `json:"key"`
	Channel string `json:"channel"`
}

// Five illustrations chosen from the composite evaluation. The board
// never gets the key. Trials 3 and 4 have identical simulator inputs.
func fixture() map[string]any {
	bank := kits(replaySeed)
	k, hard := bank[5], bank[0]
	bench := func(kit inv.Kit, key int) sim.Bench {
		return sim.Bench{Sensor: sim.Instrument(replaySeed, "composite"), Seed: replaySeed, Masses: masses(kit, key)}
	}
	return map[string]any{"seed": replaySeed, "trials": []trial{
		{k, "linear", bench(k, 3)}, {k, "search", bench(k, 3)},
		{k, "search", bench(k, 0)}, {k, "search", bench(k, 0)},
		{hard, "search", bench(hard, 3)},
	}}
}

func replay() map[string]any {
	b := sim.Bench{Seed: replaySeed, Sensor: sim.Instrument(replaySeed, "composite")}
	return map[string]any{"seed": replaySeed, "sensor": b.Sensor, "calibration": b.Calibration(calibration),
		"trials": []answer{{3, "working"}, {3, "working"}, {0, "working"}, {3, "disconnected"}, {3, "working"}}}
}

func main() {
	emit := flag.Bool("fixture", false, "emit device inputs only")
	flag.Parse()
	generate := benchmark
	if *emit {
		generate = fixture
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(generate()); err != nil {
		panic(err)
	}
}
