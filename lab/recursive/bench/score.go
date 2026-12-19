package main

import (
	"math"
	"math/rand/v2"
	"slices"
)

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }
func ratio(a, b int) float64  { return float64(a) / float64(b) }

type score struct {
	cases, correct, strict, deferred int
	hits, candidates                 int
}

func (s *score) add(pick, key, claim int) {
	s.cases++
	if pick == key {
		s.strict++
	}
	if pick < 0 {
		s.deferred++
		pick = claim
	}
	if pick == key {
		s.correct++
	}
}

func summary(records []record, mode string) map[string]any {
	var s score
	for _, row := range records {
		x := row.scores[mode]
		s.cases += x.cases
		s.correct += x.correct
		s.strict += x.strict
		s.deferred += x.deferred
		s.hits += x.hits
		s.candidates += x.candidates
	}
	out := map[string]any{
		"cases": s.cases, "correct": s.correct, "accuracy": round(ratio(s.correct, s.cases)),
		"strict_correct": s.strict, "strict_accuracy": round(ratio(s.strict, s.cases)),
		"deferred": s.deferred, "checks": budget * s.cases,
		"bit_cases": len(records) * probes, "bit_correct": s.hits, "bit_accuracy": round(ratio(s.hits, len(records)*probes)),
	}
	if s.candidates > 0 {
		out["candidates"] = s.candidates
	}
	return out
}

// A sampling unit is one instrument. Keep all 32 key placements and
// repeated policies together. t(127) for the 128 within-family pairs.
func paired(records []record, mode string) map[string]float64 {
	if len(records) != seeds {
		panic("wrong sample size")
	}
	var diffs [seeds]float64
	mean, ss := 0.0, 0.0
	for i, x := range records {
		a, b := x.scores["adaptive"], x.scores[mode]
		diffs[i] = ratio(a.correct, a.cases) - ratio(b.correct, b.cases)
		mean += diffs[i] / seeds
	}
	for _, d := range diffs {
		ss += (d - mean) * (d - mean)
	}
	w := 1.978819535 * math.Sqrt(ss/(seeds*(seeds-1)))
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - w), "upper_95": round(mean + w)}
}

func growth(records []record) map[string]any {
	var opened3, opened4, accepted3, accepted4, adopted, unresolved, functional, adaptive, always int
	for _, x := range records {
		if x.limit >= 1 {
			opened3++
		}
		if x.limit >= 2 {
			opened4++
		}
		if x.limit >= 1 && x.stages[1].Accepted {
			accepted3++
		}
		if x.limit >= 2 && x.stages[2].Accepted {
			accepted4++
		}
		if x.limit > 0 && (x.stages[1].Accepted || (x.limit == 2 && x.stages[2].Accepted)) {
			adopted++
		}
		if x.unresolved {
			unresolved++
		}
		if x.functional {
			functional++
		}
		adaptive += x.scores["adaptive"].candidates
		always += x.scores["always"].candidates
	}
	out := map[string]any{
		"opened_three": opened3, "opened_four": opened4, "accepted_three": accepted3, "accepted_four": accepted4,
		"adopted": adopted, "unresolved": unresolved, "functional": functional,
		"adaptive_candidates": adaptive,
	}
	if always > 0 {
		out["always_candidates"] = always
		out["saved_fraction"] = round(1 - ratio(adaptive, always))
	}
	return out
}

func family(records []record, first int) map[string]any {
	scores, intervals := map[string]any{}, map[string]any{}
	for _, mode := range []string{"prior", "frozen", "adaptive", "always", "matched", "disconnected"} {
		scores[mode] = summary(records, mode)
		if mode != "adaptive" {
			intervals["adaptive_minus_"+mode] = paired(records, mode)
		}
	}
	return map[string]any{"first_seed": first, "scores": scores, "paired": intervals, "growth": growth(records)}
}

// Reassign the observed search limits across the entire pooled set, not
// separately within known device families. The first draw is the matched
// control reported by family. Repeat to measure allocation variability.
// Each permutation spends exactly the same number of candidates; neither
// the search nor the assigned limit sees any evaluation outcomes.
func reallocate(records []record) map[string]any {
	const permutations = 2000
	rng := rand.New(rand.NewPCG(120001, 27))
	limits := make([]int, len(records))
	candidates, cases := 0, 0
	for i, x := range records {
		limits[i] = x.limit
		candidates += x.scores["adaptive"].candidates
		cases += x.scores["adaptive"].cases
	}
	var accuracy [permutations]float64
	mean := 0.0
	for p := range permutations {
		rng.Shuffle(len(limits), func(i, j int) { limits[i], limits[j] = limits[j], limits[i] })
		spent, correct := 0, 0
		for i, x := range records {
			y := x.scores[caps[limits[i]]]
			if p == 0 {
				x.scores["matched"] = y
			}
			spent += y.candidates
			correct += y.correct
		}
		if spent != candidates {
			panic("allocation changed candidate count")
		}
		accuracy[p] = ratio(correct, cases)
		mean += accuracy[p] / permutations
	}
	slices.Sort(accuracy[:])
	out := map[string]any{
		"permutations": permutations, "mean_permuted_accuracy": round(mean),
		"interval_95": [2]float64{round(accuracy[permutations/40]), round(accuracy[permutations*39/40-1])},
		"growth":      growth(records),
	}
	for _, mode := range []string{"adaptive", "matched", "always", "frozen", "prior"} {
		out[mode] = summary(records, mode)
	}
	return out
}
