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
	hits, reviews                    int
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

var policies = []string{"masked", "report", "always", "scratch", "restart", "forced", "ungated", "matched", "disconnected"}

func summary(records []record, mode string) map[string]any {
	var s score
	for _, row := range records {
		x := row.scores[mode]
		s.cases += x.cases
		s.correct += x.correct
		s.strict += x.strict
		s.deferred += x.deferred
		s.hits += x.hits
		s.reviews += x.reviews
	}
	return map[string]any{
		"cases": s.cases, "correct": s.correct, "accuracy": round(ratio(s.correct, s.cases)),
		"strict_correct": s.strict, "strict_accuracy": round(ratio(s.strict, s.cases)),
		"deferred": s.deferred, "checks": budget * s.cases,
		"bit_cases": len(records) * probes, "bit_correct": s.hits, "bit_accuracy": round(ratio(s.hits, len(records)*probes)),
		"reviews": s.reviews, "standards": s.reviews * standards,
	}
}

// Descriptive paired t intervals, with the instrument as the unit.
// Each pair keeps its eight inventories and all four possible keys.
func paired(records []record, mode string) map[string]float64 {
	n := len(records)
	critical := 1.978819535 // t(127)
	if n == 768 {
		critical = 1.963061710 // t(767)
	} else if n != 128 {
		panic("unsupported sample size")
	}
	diffs := make([]float64, n)
	mean, ss := 0.0, 0.0
	for i, x := range records {
		a, b := x.scores["report"], x.scores[mode]
		diffs[i] = ratio(a.correct, a.cases) - ratio(b.correct, b.cases)
		mean += diffs[i] / float64(n)
	}
	for _, d := range diffs {
		ss += (d - mean) * (d - mean)
	}
	w := critical * math.Sqrt(ss/float64(n*(n-1)))
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - w), "upper_95": round(mean + w)}
}

type change struct {
	Better int `json:"better"`
	Same   int `json:"same"`
	Worse  int `json:"worse"`
}

func (x *change) add(d int) {
	switch {
	case d > 0:
		x.Better++
	case d < 0:
		x.Worse++
	default:
		x.Same++
	}
}

// Each comparison is across independent test cases on the same
// instrument. The 32 standards used to decide acceptance are absent.
func impact(records []record, mode string) map[string]any {
	var keys, bits change
	for _, x := range records {
		before, after := x.scores["masked"], x.scores[mode]
		keys.add(after.correct - before.correct)
		bits.add(after.hits - before.hits)
	}
	return map[string]any{"keys": keys, "probes": bits}
}

func scores(records []record) map[string]any {
	result := map[string]any{}
	for _, mode := range policies {
		result[mode] = summary(records, mode)
	}
	return result
}

func subset(records []record) any {
	if len(records) == 0 {
		return nil
	}
	return map[string]any{
		"instruments": len(records), "scores": scores(records),
		"proposal": impact(records, "ungated"), "after_veto": impact(records, "always"),
	}
}

func summarize(records []record) map[string]any {
	var warned, clear, accepted []record
	program, weights := 0, 0
	for _, x := range records {
		if x.warned {
			warned = append(warned, x)
		} else {
			clear = append(clear, x)
		}
		if x.accepted {
			accepted = append(accepted, x)
		}
		if x.programChanged {
			program++
		}
		if x.weightsChanged {
			weights++
		}
	}
	review := impact(accepted, "report")
	review["warned"], review["accepted"], review["rejected"] = len(warned), len(accepted), len(warned)-len(accepted)
	review["program_changed"], review["weights_changed"] = program, weights
	intervals := map[string]any{}
	for _, mode := range policies {
		if mode != "report" {
			intervals["report_minus_"+mode] = paired(records, mode)
		}
	}
	return map[string]any{
		"instruments": len(records), "scores": scores(records), "paired": intervals,
		"review": review, "warned": subset(warned), "clear": subset(clear),
	}
}

// Randomly allocate exactly the observed number of reviews across the
// entire population. Never permute the model, sensor or student data.
// A student's response to a review has no dependence on the error count
// after the decision to inspect. Thus each reassignment can use the
// frozen scores of the same instrument under the two test policies.
func reallocate(records []record, seed int) map[string]any {
	const permutations = 2000
	rng := rand.New(rand.NewPCG(uint64(seed), 31))
	flags := make([]bool, len(records))
	reviews, cases := 0, 0
	for i, x := range records {
		flags[i] = x.warned
		reviews += x.scores["report"].reviews
		cases += x.scores["report"].cases
	}
	var accuracy [permutations]float64
	mean := 0.0
	for p := range permutations {
		rng.Shuffle(len(flags), func(i, j int) { flags[i], flags[j] = flags[j], flags[i] })
		spent, correct := 0, 0
		for i, x := range records {
			mode := "masked"
			if flags[i] {
				mode = "always"
			}
			y := x.scores[mode]
			if p == 0 {
				x.scores["matched"] = y
			}
			spent += y.reviews
			correct += y.correct
		}
		if spent != reviews {
			panic("review budget changed")
		}
		accuracy[p] = ratio(correct, cases)
		mean += accuracy[p] / permutations
	}
	slices.Sort(accuracy[:])
	return map[string]any{
		"permutations": permutations, "mean_permuted_accuracy": round(mean),
		"interval_95": [2]float64{round(accuracy[permutations/40]), round(accuracy[permutations*39/40-1])},
		"reviews":     reviews, "standards": reviews * standards, "first_seed": seed,
	}
}
