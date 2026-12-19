package uncertainty

import (
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	"github.com/WillBeebe/cogitamus/lab/recursive/learn"
	judge "github.com/WillBeebe/cogitamus/review"
)

// Decision records a review, including the challenger even if rejected.
// Before and After both count mistakes on the same untouched 32 loads.
type Decision struct {
	Model    Model `json:"model"`
	Proposal Model `json:"proposal"`
	Before   int   `json:"before"`
	After    int   `json:"after"`
	Accepted bool  `json:"accepted"`
}

func misses(m Model, rows []d.Sample) int {
	n := 0
	for _, x := range rows {
		if (m.Score(x.Mass, x.Action) > 0) != (x.Bit == 1) {
			n++
		}
	}
	return n
}

// A replacement is fitted using only the receiver's own 96 development
// loads. Continue the received weights, including an explicit attempt
// to keep the original program. Break cost ties in favor of that program,
// then the screening rank within the smallest size band.
func propose(start Model, programs [][]uint16, rows []d.Sample) Model {
	var scratch [FitRows]d.Sample
	var best Model
	bestCost := 1 << 30
	try := func(p []uint16) {
		m := Model{Program: p}
		for i, x := range rows {
			if m.Active(x.Mass, x.Action) {
				x.Bit ^= 1
			}
			scratch[i] = x
		}
		m.Weights = d.Train(start.Weights, scratch[:])
		// Off has one token. Every other n-atom program has 4n-1 tokens.
		cost := 2*misses(m, rows) + (len(p)+1)/4
		if cost < bestCost {
			bestCost = cost
			best = m
		}
	}
	if start.Program != nil {
		try(start.Program)
	}
	for _, p := range programs {
		try(p)
	}
	best.Program = slices.Clone(best.Program)
	return best
}

func candidates(rows []d.Sample) [][]uint16 {
	if len(rows) != Standards {
		panic("expected 128 independent calibration rows")
	}
	return learn.Programs(rows[:FitRows:FitRows], r.Slots)
}

func review(l Lesson, rows []d.Sample, programs [][]uint16) Decision {
	original := Keep(l)
	proposal := propose(original, programs, rows[:FitRows:FitRows])
	valid := rows[FitRows:]
	x := Decision{Model: original, Proposal: proposal, Before: misses(original, valid), After: misses(proposal, valid)}
	x.Accepted = judge.Accept(x.Before, x.After, len(valid), MinGain)
	if x.Accepted {
		x.Model = Model{Program: slices.Clone(proposal.Program), Weights: proposal.Weights}
	}
	return x
}

// Repair uses no teacher examples, inventory, simulator settings, key
// labels or independent probes. The caller first decides whether to pay
// for a review. The miss count itself cannot affect the proposed edit.
func Repair(l Lesson, rows []d.Sample) Decision { return review(l, rows, candidates(rows)) }

// Scratch has the same observation allowance and search vocabulary.
// It has neither an inherited starting point nor a fallback checkpoint.
func Scratch(rows []d.Sample) Model {
	ps := candidates(rows)
	return propose(Model{}, ps, rows[:FitRows:FitRows])
}

// Compare reuses only the label projection computed from local data.
func Compare(l Lesson, rows []d.Sample) (Decision, Model) {
	ps := candidates(rows)
	return review(l, rows, ps), propose(Model{}, ps, rows[:FitRows:FitRows])
}

// RepairFour repeats the same receiver algorithm with the teacher's
// original four-slot limit. Only the equal-capacity stress study uses it.
func RepairFour(l Lesson, rows []d.Sample) Decision {
	if len(rows) != Standards {
		panic("expected 128 independent calibration rows")
	}
	return review(l, rows, learn.Programs(rows[:FitRows:FitRows], r.MaxAtoms))
}
