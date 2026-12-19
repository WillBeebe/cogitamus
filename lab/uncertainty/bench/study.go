// Command bench compares two teaching messages on identical private
// instruments. Only this evaluator knows the sensor or key locations.
package main

import (
	"math/rand/v2"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
)

const (
	seeds         = 128
	kitsPerSeed   = 8
	calibration   = 256
	standards     = u.Standards
	probes        = 256
	probeOffset   = 200000
	holdoutOffset = 1_000_000
	keyMass       = 6
	budget        = 2
)

type group struct {
	name  string
	first int
}

// Keep the exact populations, placements and probe streams of the
// recursive study so the masked branch can reproduce its decisions.
var groups = []group{
	{"linear", 103001}, {"composite", 105001}, {"triple", 106001},
	{"mixed", 111001}, {"four", 112001}, {"five", 113001},
}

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

func transfer(l u.Lesson) u.Lesson {
	tokens, err := l.Tokens()
	if err != nil {
		panic(err)
	}
	received, err := u.Decode(tokens)
	if err != nil || received.Misses != l.Misses || received.Model.Weights != l.Model.Weights || !slices.Equal(received.Model.Program, l.Model.Program) {
		panic("model or monitor changed in transfer")
	}
	return received
}

// Freeze the receiver before drawing the probe set or showing it the
// inventory. The measurement budget concerns unknown loads exclusively.
func evaluate(b sim.Bench, m u.Model, review, decoy bool) score {
	var x score
	if review {
		x.reviews = 1
	}
	held := sim.Bench{Sensor: b.Sensor, Seed: b.Seed + probeOffset}
	for _, row := range held.Calibration(probes) {
		if (m.Score(row.Mass, row.Action) > 0) == (row.Bit == 1) {
			x.hits++
		}
	}
	for _, k := range kits(b.Seed) {
		tree := d.Design(k, m)
		observe := func(key, loaded int) {
			gross := masses(k, loaded)
			first := b.Sensor.Read(gross, tree.First)
			second := b.Sensor.Read(gross, tree.Next[first])
			v := d.Evaluate(k, m, tree, [2]int{first, second})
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

type record struct {
	misses                                           int
	scores                                           map[string]score
	warned, accepted, programChanged, weightsChanged bool
}

// One fit supplies both messages. The teacher can alter only the monitor
// field. Both messages round-trip through the shared Fari codec.
// The always-review arm supplies the counterfactual for the permutations.
func experiment(name string, seed int) record {
	b := sim.Bench{Sensor: sim.Instrument(seed, name), Seed: seed}
	original := u.Teach(b.Calibration(calibration), true)
	report := transfer(original)
	original.Misses = u.Masked
	masked := transfer(original)
	if masked.Review() {
		panic("masked message ordered a review")
	}
	inherited := u.Keep(masked)
	warned := report.Review()
	fresh := sim.Bench{Sensor: b.Sensor, Seed: seed + u.Offset}
	rows := fresh.Calibration(standards)
	decision, scratch := u.Compare(report, rows)
	active := inherited
	if warned {
		active = decision.Model
	}
	x := record{
		misses: report.Misses,
		scores: make(map[string]score), warned: warned, accepted: warned && decision.Accepted,
		programChanged: !slices.Equal(inherited.Program, active.Program), weightsChanged: inherited.Weights != active.Weights,
	}
	x.scores["masked"] = evaluate(b, inherited, false, false)
	x.scores["always"] = evaluate(b, decision.Model, true, false)
	x.scores["ungated"] = evaluate(b, decision.Proposal, true, false)
	x.scores["disconnected"] = evaluate(b, active, warned, true)
	if warned {
		x.scores["report"] = x.scores["always"]
		x.scores["forced"] = x.scores["ungated"]
		x.scores["scratch"] = evaluate(b, scratch, true, false)
		// Match the veto policy to isolate the effect of initialization.
		misses := 0
		for _, row := range rows[u.FitRows:] {
			if (scratch.Score(row.Mass, row.Action) > 0) != (row.Bit == 1) {
				misses++
			}
		}
		fallback := x.scores["masked"]
		fallback.reviews = 1
		if decision.Before-misses >= u.MinGain {
			fallback = x.scores["scratch"]
		}
		x.scores["restart"] = fallback
	} else {
		for _, mode := range []string{"report", "forced", "scratch", "restart"} {
			x.scores[mode] = x.scores["masked"]
		}
	}
	return x
}
