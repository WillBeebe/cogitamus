package main

import (
	"encoding/json"
	"flag"
	"os"

	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

const replaySeed = 96009

type trial struct {
	Kit   inv.Kit   `json:"kit"`
	N     int       `json:"n"`
	Bench sim.Bench `json:"bench"`
}

type answer struct {
	Key     int    `json:"key"`
	Channel string `json:"channel"`
	N       int    `json:"n"`
}

// Deliberately selected from the full evaluation. Trials 1 and 2 measure
// the same unknown load. Trials 3 and 4 measure a different load, with the
// true target switched only in the scorer. Trial 5 is a real model miss.
func fixture() map[string]any {
	bank := kits(replaySeed)
	k, hard := bank[0], bank[4]
	c, d := load(replaySeed, k, 2), load(replaySeed, k, 3)
	return map[string]any{"seed": replaySeed, "trials": []trial{
		{k, 32, c}, {k, 256, c}, {k, 256, d}, {k, 256, d}, {hard, 256, load(replaySeed, hard, 2)},
	}}
}

func replay() map[string]any {
	b := sim.Bench{Seed: replaySeed, Sensor: sim.Instrument(replaySeed)}
	return map[string]any{"seed": replaySeed, "sensor": b.Sensor, "calibration": b.Calibration(calibration), "trials": []answer{
		{2, "working", 32}, {2, "working", 256}, {3, "working", 256}, {2, "disconnected", 256}, {2, "working", 256},
	}}
}

func main() {
	emit := flag.Bool("fixture", false, "emit public kits and isolated instrument inputs for the signed runs")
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
