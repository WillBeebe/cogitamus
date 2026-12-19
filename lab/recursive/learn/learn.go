package learn

import (
	"math/bits"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
	judge "github.com/WillBeebe/cogitamus/review"
)

const (
	Calibration = 256
	development = 192
	Tolerance   = 10
	MinGain     = 4
)

type Stage struct {
	Size       int      `json:"size"`
	Candidates int      `json:"candidates"`
	Errors     int      `json:"errors"`
	Accepted   bool     `json:"accepted"`
	Program    []uint16 `json:"program"`
}

type Result struct {
	Model      r.Model `json:"model"`
	Stages     []Stage `json:"stages"`
	Unresolved bool    `json:"unresolved"`
}

func correct(dst, src []d.Sample, p []uint16) {
	m := r.Model{Program: p}
	for i, x := range src {
		if m.Active(x.Mass, x.Action) {
			x.Bit ^= 1
		}
		dst[i] = x
	}
}

func errors(weights d.Model, corrected []d.Sample) int {
	n := 0
	for _, x := range corrected {
		if (weights.Score(x.Mass, x.Action) > 0) != (x.Bit == 1) {
			n++
		}
	}
	return n
}

// Propose one stage winner using only the development set. Its program
// and weights are fixed before the caller scores it on the monitor.
func propose(g layer, best []candidate, dev []d.Sample) r.Model {
	var scratch [development]d.Sample
	minCost := 1 << 30
	var m r.Model
	for _, c := range best {
		x := g.nodes[c.index]
		correct(scratch[:], dev, x.code)
		w := d.Train(d.Model{}, scratch[:train])
		cost := errors(w, scratch[:train]) + 3*errors(w, scratch[train:]) + 2*bits.OnesCount(x.slots)
		if cost < minCost {
			minCost = cost
			m.Program = slices.Clone(x.code)
		}
	}
	correct(scratch[:], dev, m.Program)
	m.Weights = d.Train(d.Model{}, scratch[:])
	return m
}

func search(rows []d.Sample, limit int, stop bool) []Stage {
	if len(rows) != Calibration {
		panic("expected 256 calibration rows")
	}
	dev := rows[:development:development]
	tab := projections(dev[:train])
	var mask []flips
	var stages []Stage
	var incumbent int
	var monitor [Calibration - development]d.Sample
	for n := 2; n <= limit; n++ {
		g := grammar(n)
		var best []candidate
		start := len(mask)
		best, mask = shortlist(g, mask, tab, dev[:train])
		m := propose(g, best, dev)
		correct(monitor[:], rows[development:], m.Program)
		misses := errors(m.Weights, monitor[:])
		take := len(stages) == 0 || judge.Accept(incumbent, misses, len(monitor), MinGain)
		stages = append(stages, Stage{n, len(mask) - start, misses, take, m.Program})
		if take {
			incumbent = misses
		}
		if stop && !judge.Unresolved(incumbent, Tolerance) {
			break
		}
	}
	return stages
}

func refit(rows []d.Sample, stages []Stage) Result {
	var fit Result
	for _, s := range stages {
		s.Program = slices.Clone(s.Program)
		fit.Stages = append(fit.Stages, s)
		if s.Accepted {
			fit.Model.Program = slices.Clone(s.Program)
			fit.Unresolved = judge.Unresolved(s.Errors, Tolerance)
		}
	}
	var scratch [Calibration]d.Sample
	correct(scratch[:], rows, fit.Model.Program)
	fit.Model.Weights = d.Train(d.Model{}, scratch[:])
	return fit
}

// Fit is the device path. Adaptive mode stops opening new layers once
// the monitor is satisfied, even if a larger grammar would fit better.
func Fit(rows []d.Sample, mode string) Result {
	switch mode {
	case "adaptive":
		return refit(rows, search(rows, 4, true))
	case "frozen":
		return refit(rows, search(rows, 2, false))
	case "through_three":
		return refit(rows, search(rows, 3, false))
	case "always":
		return refit(rows, search(rows, 4, false))
	}
	panic("unknown search policy")
}

// Compare shares the identical search prefixes for paired simulations.
// Every policy, including always, requires the same margin for adoption.
func Compare(rows []d.Sample) map[string]Result {
	all := search(rows, 4, false)
	k := len(all)
	for i, s := range all {
		if s.Accepted && !judge.Unresolved(s.Errors, Tolerance) {
			k = i + 1
			break
		}
	}
	return map[string]Result{
		"frozen": refit(rows, all[:1]), "through_three": refit(rows, all[:2]),
		"always": refit(rows, all), "adaptive": refit(rows, all[:k]),
	}
}
