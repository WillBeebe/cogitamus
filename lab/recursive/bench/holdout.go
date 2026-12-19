package main

import (
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
)

const holdoutOffset = 1_000_000

// Run two independent fits. Only the adaptive fit decides whether to open
// a larger grammar. Neither search receives the other's intermediate work.
func confirm(name string, seed int) record {
	b := sim.Bench{Sensor: sim.Instrument(seed, name), Seed: seed}
	rows := b.Calibration(calibration)
	a := learn.Fit(rows, "adaptive")
	f := learn.Fit(rows, "frozen")
	x := record{scores: make(map[string]score), limit: len(a.Stages) - 1, stages: a.Stages, unresolved: a.Unresolved}
	for mode, fit := range map[string]learn.Result{"adaptive": a, "frozen": f} {
		model := transfer(fit.Model)
		y := evaluate(b, model, false)
		for _, s := range fit.Stages {
			y.candidates += s.Candidates
		}
		if mode == "adaptive" {
			x.functional = equivalent(model, b.Sensor)
		} else {
			x.frozenFunctional = equivalent(model, b.Sensor)
		}
		x.scores[mode] = y
	}
	return x
}

func confirmation(records []record) map[string]any {
	var clear, flagged []record
	frozen := summary(records, "frozen")
	recovered := 0
	for _, x := range records {
		if x.frozenFunctional {
			recovered++
		}
		if x.unresolved {
			flagged = append(flagged, x)
		} else {
			clear = append(clear, x)
		}
	}
	frozen["functional"] = recovered
	frozen["instruments"] = len(records)
	split := func(rows []record) map[string]any {
		if len(rows) == 0 {
			return map[string]any{"instruments": 0}
		}
		out := summary(rows, "adaptive")
		out["instruments"] = len(rows)
		out["functional"] = growth(rows)["functional"]
		return out
	}
	return map[string]any{
		"instruments": len(records), "growth": growth(records),
		"adaptive": split(records), "frozen": frozen,
		"by_warning": map[string]any{"unresolved": split(flagged), "clear": split(clear)},
	}
}

func holdout() map[string]any {
	records := collect(confirm, holdoutOffset)
	families := map[string]any{}
	for i, g := range groups {
		result := confirmation(records[i*seeds : (i+1)*seeds])
		result["first_seed"] = g.first + holdoutOffset
		families[g.name] = result
	}
	return map[string]any{
		"seed_offset": holdoutOffset, "families": families, "aggregate": confirmation(records),
		"design": "Fresh runs of the adaptive and frozen learners with separate fits on identical standards. All settings and case counts match the main study. Growth and warning splits refer to the adaptive model. The warning precedes all probe and key measurements. Empty groups have no rate.",
	}
}
