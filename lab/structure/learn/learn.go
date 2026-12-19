// Package learn searches a grammar of sign changes. The learner consumes
// only a batch of standards. It has no imports from the instrument, benchmark
// or task-specific scorer.
package learn

import (
	"cmp"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/structure"
)

const (
	Calibration = 256
	trainSize   = 192
	penalty     = 2
)

type Candidate struct {
	Gate   s.Gate `json:"gate"`
	Errors int    `json:"errors"`
	Cost   int    `json:"cost"`
}

// Gates constructs expressions from terminals and two commutative
// operators. An expression can mention a given object at most once.
func Gates() []s.Gate {
	var atoms []s.Atom
	for slot := 0; slot < 5; slot++ {
		for _, minMass := range []int{0, 12, 16, 20} {
			a := s.Atom{Slot: slot, Min: minMass}
			if a.Valid() {
				atoms = append(atoms, a)
			}
		}
	}
	gs := []s.Gate{{Op: "none"}}
	for _, a := range atoms {
		gs = append(gs, s.Gate{Op: "one", A: a})
	}
	for _, a := range atoms {
		for _, b := range atoms {
			if a.Slot >= b.Slot {
				continue
			}
			for _, op := range []string{"and", "xor"} {
				gs = append(gs, s.Gate{Op: op, A: a, B: b})
			}
		}
	}
	return gs
}

// A candidate's comparator must predict the observed bit before its
// proposed inversion. Each inversion is its own inverse.
func transform(out, rows []d.Sample, g s.Gate) {
	for i, x := range rows {
		if g.Active(x.Mass, x.Action) {
			x.Bit ^= 1
		}
		out[i] = x
	}
}

// Rank is a training diagnostic, never part of the transmitted model.
// Validation rows select the expression, not the probe or key score.
func Rank(rows []d.Sample) []Candidate {
	if len(rows) != Calibration {
		panic("expected 256 standards")
	}
	scratch := make([]d.Sample, len(rows))
	var ranked []Candidate
	for _, g := range Gates() {
		transform(scratch, rows, g)
		w := d.Train(d.Model{}, scratch[:trainSize])
		errors := 0
		for _, x := range scratch[trainSize:] {
			if (w.Score(x.Mass, x.Action) > 0) != (x.Bit == 1) {
				errors++
			}
		}
		terms := 2
		switch g.Op {
		case "none":
			terms = 0
		case "one":
			terms = 1
		}
		ranked = append(ranked, Candidate{g, errors, errors + terms*penalty})
	}
	slices.SortStableFunc(ranked, func(a, b Candidate) int { return cmp.Compare(a.Cost, b.Cost) })
	return ranked
}

// Fit refits only the selected expression, using all calibration rows.
func Fit(rows []d.Sample) s.Model {
	g := Rank(rows)[0].Gate
	scratch := make([]d.Sample, len(rows))
	transform(scratch, rows, g)
	return s.Model{Gate: g, Weights: d.Train(d.Model{}, scratch)}
}
