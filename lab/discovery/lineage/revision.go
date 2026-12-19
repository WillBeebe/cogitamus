package main

import (
	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
)

// New seeds, identical targets across conditions. Paired sources have
// disjoint seeds. Their relation to the target stays hidden from Revise.
func revision() map[string]any {
	const start = 98001
	results := map[string]any{"first_seed": start, "instruments": sensors,
		"prior_rows": 256, "new_rows": 32, "keys_per_condition": sensors * kits * 4}
	for condition, offset := range map[string]int{"matched": 0, "same_polarity": 2000, "opposite_polarity": 4001} {
		var keep, update, reset, chosen counts
		var vsKeep, vsUpdate, vsReset deltas
		decisions := map[string]int{"keep": 0, "update": 0, "reset": 0}
		for seed := start; seed < start+sensors; seed++ {
			donor := sim.Bench{Seed: seed + 100000, Sensor: sim.Instrument(seed + offset)}
			prior := handoff(d.Train(d.Model{}, donor.Calibration(256)))
			target := sim.Bench{Seed: seed, Sensor: sim.Instrument(seed)}
			x := target.Calibration(32)
			selected, action := d.Revise(prior, [32]d.Sample(x))
			decisions[action]++
			e := testSet(seed, target.Sensor)
			a, b, c := e.score(prior), e.score(d.Train(prior, x)), e.score(d.Train(d.Model{}, x))
			best := e.score(selected)
			keep.add(a)
			update.add(b)
			reset.add(c)
			chosen.add(best)
			vsKeep.observe(best.Keys - a.Keys)
			vsUpdate.observe(best.Keys - b.Keys)
			vsReset.observe(best.Keys - c.Keys)
		}
		results[condition] = map[string]any{"keep": keep, "update": update, "reset": reset, "selected": chosen,
			"decisions": decisions, "selected_minus_keep": vsKeep.report(), "selected_minus_update": vsUpdate.report(),
			"selected_minus_reset": vsReset.report()}
	}
	return results
}
