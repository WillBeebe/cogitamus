// Command bench compares frozen two-reading policies after calibration.
// Inputs are paired across policies. Only the scorer receives the true key.
package main

import (
	"math/rand/v2"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

const (
	firstSeed   = 96001
	seeds       = 128
	kitsPerSeed = 8
	calibration = 256
	probes      = 256
	keyMass     = 6
	budget      = 2
	donorOffset = 100000
	probeOffset = 200000
)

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

func load(seed int, k inv.Kit, parcel int) sim.Bench {
	b := sim.Bench{Sensor: sim.Instrument(seed), Seed: seed}
	copy(b.Masses[:], k.Tare[:])
	b.Masses[parcel] += keyMass
	b.Masses[4] = k.Weight
	return b
}

// Translate the simulator settings only for the privileged reference.
func oracle(s sim.Sensor) (w d.Model) {
	for i := range s.Left {
		w[2*i], w[2*i+1] = 10*s.Left[i], 10*s.Right[i]
	}
	w[10] = s.Offset
	return w
}

func restore(m d.Model) d.Model {
	t, err := m.Tokens()
	if err != nil {
		panic(err)
	}
	w, err := d.Decode(t)
	if err != nil || w != m {
		panic("invalid transfer")
	}
	return w
}

// Both checkpoints share a feature convention. Integer division truncates
// toward zero. Opposite sensor polarity deliberately violates alignment.
func average(a, b d.Model) (m d.Model) {
	for i := range m {
		m[i] = (a[i] + b[i]) / 2
	}
	return m
}

func reverse(s sim.Sensor) sim.Sensor {
	for i := range s.Left {
		s.Left[i], s.Right[i] = -s.Left[i], -s.Right[i]
	}
	s.Offset = -s.Offset
	return s
}

// The out-of-class instrument reverses its bit when the loose weight
// is mounted. Apply the same interaction during training and testing.
func reading(bit int, a inv.Action, nonlinear bool) int {
	if nonlinear && a[4] != 0 {
		return 1 - bit
	}
	return bit
}

func probe(m d.Model, samples []d.Sample, nonlinear bool) int {
	hits := 0
	for _, s := range samples {
		if (m.Score(s.Mass, s.Action) > 0) == (reading(s.Bit, s.Action, nonlinear) == 1) {
			hits++
		}
	}
	return hits
}

func models(seed int) map[string]d.Model {
	b := sim.Bench{Seed: seed, Sensor: sim.Instrument(seed)}
	x := b.Calibration(calibration)
	var cold d.Model
	learned := restore(d.Train(cold, x))

	shuffled, interaction := slices.Clone(x), slices.Clone(x)
	rng := rand.New(rand.NewPCG(uint64(seed), 4))
	rng.Shuffle(len(x), func(i, j int) { shuffled[i].Bit, shuffled[j].Bit = shuffled[j].Bit, shuffled[i].Bit })
	for i, s := range x {
		interaction[i].Bit = reading(s.Bit, s.Action, true)
	}

	// Check whether simply learning the global polarity would suffice.
	// For the earlier rule, the median of the three bias predictions
	// equals the sign of the difference at zero bias.
	equal := d.Model{1, -1, 1, -1, 1, -1, 1, -1, 1, -1, 0}
	opposite := d.Model{-1, 1, -1, 1, -1, 1, -1, 1, -1, 1, 0}
	oriented := equal
	if probe(opposite, x, false) > probe(equal, x, false) {
		oriented = opposite
	}

	// No examples cross the transfer boundary. A separate stream supplies
	// donor observations. Every adapted checkpoint sees the same 32 fresh
	// readings, including the control initialized at zero.
	b.Seed += donorOffset
	previous := b.Calibration(calibration)
	donor := restore(d.Train(cold, previous))
	b.Sensor = reverse(b.Sensor)
	reversed := restore(d.Train(cold, b.Calibration(calibration)))
	permuted := donor
	rng.Shuffle(10, func(i, j int) { permuted[i], permuted[j] = permuted[j], permuted[i] })
	return map[string]d.Model{
		"zero": cold, "learn8": d.Train(cold, x[:8]), "learn32": d.Train(cold, x[:32]),
		"learn64": d.Train(cold, x[:64]), "learn128": d.Train(cold, x[:128]), "learned": learned,
		"shuffled": d.Train(cold, shuffled), "fixed": learned, "old": equal, "oriented": oriented,
		"oracle": oracle(sim.Instrument(seed)), "nonlinear": d.Train(cold, interaction), "disconnected": learned,
		"donor": donor, "warm": d.Train(donor, x[:32]), "permuted": d.Train(permuted, x[:32]),
		"reversed": d.Train(reversed, x[:32]),
		"averaged": restore(average(learned, donor)), "opposed": restore(average(learned, reversed)),
		"pooled": d.Train(cold, slices.Concat(previous, x)),
	}
}

func plan(mode string, k inv.Kit, m d.Model) inv.Tree {
	switch mode {
	case "old":
		t, err := inv.Design(k, "adaptive")
		if err != nil {
			panic(err)
		}
		return t
	case "fixed":
		second := inv.Action{1, -1, 1, -1, 0}
		return inv.Tree{First: inv.Action{1, 1, -1, -1, 0}, Next: [2]inv.Action{second, second}}
	default:
		return d.Design(k, m)
	}
}

// The planner receives a function of placement alone. A branch is
// selected with the actual first bit, before the second is available.
func run(mode string, k inv.Kit, m d.Model, t inv.Tree, read func(inv.Action) int) ([2]int, inv.Verdict) {
	first := read(t.First)
	bits := [2]int{first, read(t.Next[first])}
	if mode == "old" {
		v, err := inv.Evaluate(k, t, bits)
		if err != nil {
			panic(err)
		}
		return bits, v
	}
	return bits, d.Evaluate(k, m, t, bits)
}
