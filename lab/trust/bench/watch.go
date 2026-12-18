package main

import (
	"math/rand/v2"
	"slices"

	t "github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/cogitamus/lab/trust/trial"
)

const followupSeed = 30001

// On fresh seeds an unannounced intervention may occur after a stable prefix.
// No policy sees this boundary. The calibrated model, the uniform baseline
// and the watch use identical cases and exactly the same follow-up counts.
func watchStudy(name string) map[string]any {
	var fixed, uniform, guarded accuracies
	var delays []int
	var early int
	for i := range seeds {
		seed := int64(followupSeed + i)
		prefix := 128 + rand.New(rand.NewPCG(uint64(seed), 4)).IntN(129)
		cases := trial.New(seed, "mixed", training, prefix+holdout)
		if name != "mixed" {
			other := trial.New(seed, name, training, prefix+holdout)
			copy(cases[training+prefix:], other[training+prefix:])
		}
		m := calibrate(cases[:training], false)
		var watch t.Watch
		for j, w := range cases[training:] {
			if j >= prefix {
				pa, _, a := predict(&m, &w, t.Learned)
				pb, _, b := predict(&m, &w, t.Uniform)
				if (pa.Next >= 0) != (pb.Next >= 0) {
					panic("unequal budgets")
				}
				choice := a
				if watch.Suspended {
					choice = b
				}
				for _, v := range []struct {
					p      int
					scores *accuracies
				}{{a.Pick, &fixed}, {b.Pick, &uniform}, {choice.Pick, &guarded}} {
					if v.p == w.Truth {
						v.scores[i] += 1.0 / holdout
					}
				}
			}
			if !watch.Suspended {
				if err := watch.Observe(&m, w.Topic, w.Initial); err != nil {
					panic(err)
				}
				if watch.Suspended {
					if j < prefix {
						early++
					} else {
						delays = append(delays, j-prefix+1)
					}
				}
			}
		}
	}
	mean := func(scores accuracies) float64 {
		var total float64
		for _, x := range scores {
			total += x
		}
		return round(total / seeds)
	}
	var median any
	if n := len(delays); n > 0 {
		slices.Sort(delays)
		median = float64(delays[(n-1)/2]+delays[n/2]) / 2
	}
	return map[string]any{"fixed": mean(fixed), "uniform": mean(uniform), "guarded": mean(guarded),
		"guarded_minus_fixed": guarded.minus(fixed), "early_alarms": early, "later_alarms": len(delays),
		"median_later_delay": median}
}

func followup() map[string]any {
	return map[string]any{"first_seed": followupSeed, "seeds": seeds, "scored": holdout,
		"prefix": "128 to 256 stable cases after calibration, no test labels",
		"mixed":  watchStudy("mixed"), "shift": watchStudy("shift"), "hidden": watchStudy("hidden")}
}
