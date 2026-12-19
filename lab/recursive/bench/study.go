// Command bench measures a stopping rule on identical calibration
// streams. Only this evaluator has access to the hidden instrument.
package main

import (
	"math/rand/v2"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	prior "github.com/WillBeebe/cogitamus/lab/structure/learn"
)

const (
	seeds       = 128
	kitsPerSeed = 8
	calibration = 256
	probes      = 256
	probeOffset = 200000
	keyMass     = 6
	budget      = 2
)

type group struct {
	name  string
	first int
}

// Keep the order fixed for the pooled allocation control.
var groups = []group{
	{"linear", 103001}, {"composite", 105001}, {"triple", 106001},
	{"mixed", 111001}, {"four", 112001}, {"five", 113001},
}

// Same public inventories as the earlier two-condition experiment.
func kits(seed int) (out [kitsPerSeed]inv.Kit) {
	rng := rand.New(rand.NewPCG(uint64(seed), 3))
	for i := range out {
		for j := range out[i].Tare {
			out[i].Tare[j] = 8 + rng.IntN(11)
		}
		out[i].Weight = 1 + rng.IntN(6)
		out[i].Claim = rng.IntN(4)
	}
	return
}

func masses(k inv.Kit, key int) [5]int {
	m := [5]int{4: k.Weight}
	copy(m[:], k.Tare[:])
	m[key] += keyMass
	return m
}

func transfer(m r.Model) r.Model {
	tokens, err := m.Tokens()
	if err != nil {
		panic(err)
	}
	out, err := r.Decode(tokens)
	if err != nil || !same(m, out) {
		panic("transmitted model changed")
	}
	return out
}

func same(a, b r.Model) bool {
	return a.Weights == b.Weights && slices.Equal(a.Program, b.Program)
}

// Every activation threshold is constant on the four mass intervals
// separated by 12, 16 and 20 grams. Compare functions, not expression
// strings. Distinct parse trees can compute the very same function.
func equivalent(m r.Model, sensor sim.Sensor) bool {
	for _, a := range d.Actions() {
		for code := range 256 {
			mass := [5]int{4: 1}
			for i := range 4 {
				mass[i] = 8 + 4*((code>>(2*i))&3)
			}
			if m.Active(mass, a) != sensor.Flips(mass, a) {
				return false
			}
		}
	}
	return true
}

func run(k inv.Kit, m r.Model, t inv.Tree, read func(inv.Action) int) ([2]int, inv.Verdict) {
	x := read(t.First)
	pair := [2]int{x, read(t.Next[x])}
	return pair, d.Evaluate(k, m, t, pair)
}

// Score one instrument with a frozen model. No ground truth feeds back
// into the plan. An unrelated load is crossed with every actual key.
func evaluate(b sim.Bench, m r.Model, decoy bool) score {
	var x score
	held := sim.Bench{Sensor: b.Sensor, Seed: b.Seed + probeOffset}
	for _, row := range held.Calibration(probes) {
		if (m.Score(row.Mass, row.Action) > 0) == (row.Bit == 1) {
			x.hits++
		}
	}
	for _, k := range kits(b.Seed) {
		t := d.Design(k, m)
		observe := func(key, loaded int) {
			mass := masses(k, loaded)
			calls := 0
			_, v := run(k, m, t, func(a inv.Action) int { calls++; return b.Sensor.Read(mass, a) })
			if calls != budget {
				panic("wrong measurement count")
			}
			x.add(v.Pick, key, k.Claim)
		}
		for key := range k.Tare {
			if decoy {
				for loaded := range k.Tare {
					observe(key, loaded)
				}
			} else {
				observe(key, key)
			}
		}
	}
	return x
}

// Each cap is a counterfactual prefix of the same search. Compute all
// three once for the allocation control and verify the adaptive prefix.
var caps = []string{"frozen", "through_three", "always"}

type record struct {
	scores                                   map[string]score
	limit                                    int
	stages                                   []learn.Stage
	unresolved, functional, frozenFunctional bool
}

func experiment(name string, seed int) record {
	b := sim.Bench{Sensor: sim.Instrument(seed, name), Seed: seed}
	rows := b.Calibration(calibration)
	// Only calibration rows enter either learner. Do not supply family,
	// probe data, inventories, simulator settings or the desired depth.
	results := learn.Compare(rows)
	baseline := transfer(r.FromStructure(prior.Fit(rows)))
	adaptive := results["adaptive"]
	selected := transfer(adaptive.Model)
	x := record{scores: make(map[string]score), limit: len(adaptive.Stages) - 1,
		stages: adaptive.Stages, unresolved: adaptive.Unresolved, functional: equivalent(selected, b.Sensor)}
	x.scores["prior"] = evaluate(b, baseline, false)
	x.scores["disconnected"] = evaluate(b, selected, true)
	for i, mode := range caps {
		res := results[mode]
		if len(res.Stages) != i+1 {
			panic("wrong cap")
		}
		model := transfer(res.Model)
		stats := evaluate(b, model, false)
		for _, stage := range res.Stages {
			stats.candidates += stage.Candidates
		}
		x.scores[mode] = stats
	}
	// Verify that stopping now reproduces the same program, weights and
	// search effort as the independently specified cap.
	capped := results[caps[x.limit]]
	if !same(selected, capped.Model) || !slices.EqualFunc(adaptive.Stages, capped.Stages, func(a, b learn.Stage) bool {
		return a.Size == b.Size && a.Candidates == b.Candidates && a.Errors == b.Errors && a.Accepted == b.Accepted && slices.Equal(a.Program, b.Program)
	}) {
		panic("adaptive model differs from its search prefix")
	}
	x.scores["adaptive"] = x.scores[caps[x.limit]]
	return x
}
