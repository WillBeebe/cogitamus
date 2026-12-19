// Command bench measures structure selection and transfer on the same
// calibration rows and unknown loads across all policies of an instrument.
package main

import (
	"math/rand/v2"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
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

// The loose group reuses the previous nonlinear stress condition exactly.
var groups = map[string]int{
	"linear":    103001,
	"loose":     96001,
	"threshold": 104001,
	"composite": 105001,
	"triple":    106001,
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

func transfer(m s.Model) s.Model {
	tokens, err := m.Tokens()
	if err != nil {
		panic(err)
	}
	received, err := s.Decode(tokens)
	if err != nil || received != m {
		panic("checkpoint did not survive transfer")
	}
	return received
}

// These policies see the same 256 calibration records. The true switch,
// simulator, public test inventory and key locations are absent here.
func policies(rows []d.Sample, rng *rand.Rand) (s.Model, map[string]d.Scorer) {
	learned := transfer(learn.Fit(rows))
	stripped := learned
	stripped.Gate = s.Gate{Op: "none"}
	permuted := learned
	rng.Shuffle(10, func(i, j int) { permuted.Weights[i], permuted.Weights[j] = permuted.Weights[j], permuted.Weights[i] })
	shuffled := slices.Clone(rows)
	rng.Shuffle(len(rows), func(i, j int) { shuffled[i].Bit, shuffled[j].Bit = shuffled[j].Bit, shuffled[i].Bit })
	// Is simply hard-coding the previous loose-weight challenge enough?
	fixed := slices.Clone(rows)
	for i, x := range rows {
		if x.Action[4] != 0 {
			fixed[i].Bit ^= 1
		}
	}
	none := s.Gate{Op: "none"}
	loose := s.Gate{Op: "one", A: s.Atom{Slot: 4}}
	return learned, map[string]d.Scorer{
		"learned": learned, "disconnected": learned,
		"linear":   transfer(s.Model{Gate: none, Weights: d.Train(d.Model{}, rows)}),
		"stripped": transfer(stripped), "permuted": transfer(permuted),
		"shuffled": transfer(learn.Fit(shuffled)),
		"fixed":    transfer(s.Model{Gate: loose, Weights: d.Train(d.Model{}, fixed)}),
	}
}

// Only the privileged comparator has the simulator parameters, including
// the extra XOR term that cannot be represented in the search grammar.
type oracle struct{ sensor sim.Sensor }

func (o oracle) Score(m [5]int, a inv.Action) int {
	total := o.sensor.Offset
	for i, side := range a {
		switch side {
		case 1:
			total += o.sensor.Left[i] * m[i]
		case -1:
			total += o.sensor.Right[i] * m[i]
		}
	}
	if o.sensor.Flips(m, a) {
		return 1 - 10*total
	}
	return 10 * total
}

// A plan is frozen before the first unknown-load measurement. Only the
// measured first bit decides which of the two second placements to request.
func run(k inv.Kit, m d.Scorer, t inv.Tree, read func(inv.Action) int) ([2]int, inv.Verdict) {
	x := read(t.First)
	pair := [2]int{x, read(t.Next[x])}
	return pair, d.Evaluate(k, m, t, pair)
}

// Every predicate is constant within the four mass intervals delimited
// by 12,16,20. A loose weight only has a presence feature. Thus enumerating
// 54 x 4^4 representatives checks equality on the entire physical domain.
func equivalent(g s.Gate, sensor sim.Sensor) bool {
	for _, a := range d.Actions() {
		for code := range 256 {
			mass := [5]int{4: 1}
			for i := range 4 {
				mass[i] = 8 + 4*((code>>(2*i))&3)
			}
			if g.Active(mass, a) != sensor.Flips(mass, a) {
				return false
			}
		}
	}
	return true
}
