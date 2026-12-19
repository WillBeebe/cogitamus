package main

import (
	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

// Independent draws can repeat an input in a discrete experiment. Audit
// the primary policy without changing its data, choices or measurements.
// Signed mass identifies both socket and side. Unused objects drop out.
func active(mass [5]int, a inv.Action) [5]int {
	for j, side := range a {
		mass[j] *= side
	}
	return mass
}

type novelty struct {
	seen                                                       map[[5]int]bool
	probeCases, probeCorrect, checksSeen, keyCases, keyCorrect int
}

func (n *novelty) start(seed int, m d.Model, held []d.Sample) {
	b := sim.Bench{Seed: seed, Sensor: sim.Instrument(seed)}
	n.seen = make(map[[5]int]bool)
	for _, s := range b.Calibration(calibration) {
		n.seen[active(s.Mass, s.Action)] = true
	}
	for _, s := range held {
		if !n.seen[active(s.Mass, s.Action)] {
			n.probeCases++
			if (m.Score(s.Mass, s.Action) > 0) == (s.Bit == 1) {
				n.probeCorrect++
			}
		}
	}
}

func (n *novelty) observe(mass [5]int, t inv.Tree, bits [2]int, hit bool) {
	fresh := true
	for _, a := range [2]inv.Action{t.First, t.Next[bits[0]]} {
		if n.seen[active(mass, a)] {
			n.checksSeen++
			fresh = false
		}
	}
	if fresh {
		n.keyCases++
		if hit {
			n.keyCorrect++
		}
	}
}

func (n novelty) summary() map[string]any {
	return map[string]any{
		"scope":     "Learned only. Exclude probes matching a calibration placement and its active masses. Keep a key case only when neither actual check matches. This is a post hoc sensitivity analysis. No repeat is removed from the main scores.",
		"bit_cases": n.probeCases, "bit_correct": n.probeCorrect, "bit_accuracy": round(rate(n.probeCorrect, n.probeCases)),
		"cases": n.keyCases, "correct": n.keyCorrect, "accuracy": round(rate(n.keyCorrect, n.keyCases)), "repeated_checks": n.checksSeen,
	}
}
