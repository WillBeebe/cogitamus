package main

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

const (
	firstSeed    = 50001
	seeds        = 128
	casesPerSeed = 256
	cases        = seeds * casesPerSeed
	budget       = 3
	maxBudget    = 4
)

var policies = []string{q.Active, q.Static, q.First, q.Blind, "original", "rival"}

type scores struct {
	correct, rescues, falseEdits, harms, retained, deferred, unresolvedWrong, spent int
	perSeed                                                                         [seeds]int
}

// We score the belief actually left in use. Failure to resolve is a hold,
// never a successful confirmation. A wrong-to-wrong edit is counted separately
// from overturning a correct original and from leaving a stale plan unchanged.
func (s *scores) record(seed, original, truth int, d decision) {
	s.spent += d.spent
	final := d.pick
	switch {
	case final < 0:
		final = original
		s.deferred++
		if final != truth {
			s.unresolvedWrong++
		}
	case final == original:
		if final == truth {
			s.retained++
		}
	case final == truth:
		s.rescues++
	default:
		s.falseEdits++
		if original == truth {
			s.harms++
		}
	}
	if final == truth {
		s.correct++
		s.perSeed[seed]++
	}
}

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }
func rate(n int) float64      { return round(float64(n) / cases) }

func (s *scores) report() map[string]any {
	edits := s.rescues + s.falseEdits
	var precision any
	if edits > 0 {
		precision = round(float64(s.rescues) / float64(edits))
	}
	return map[string]any{
		"accuracy": rate(s.correct), "correct_corrections": rate(s.rescues),
		"false_corrections": rate(s.falseEdits), "harms": rate(s.harms),
		"correct_retains": rate(s.retained), "deferrals": rate(s.deferred),
		"questions": rate(s.spent), "precision": precision, "corrections": rate(edits),
		"unresolved_wrong": rate(s.unresolvedWrong),
	}
}

// Paired differences use independent seed blocks, not individual questions.
func (s *scores) minus(b *scores) map[string]float64 {
	mean := float64(s.correct-b.correct) / cases
	var ss float64
	for i, x := range s.perSeed {
		d := float64(x-b.perSeed[i])/casesPerSeed - mean
		ss += d * d
	}
	width := 1.978819535 * math.Sqrt(ss/(seeds*(seeds-1))) // t(.975), 127 df
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

type extras struct {
	curve              [maxBudget + 1]scores
	active, static     scores
	sequence, decision int
}

func (e *extras) fixed() map[string]any {
	return map[string]any{
		"active_fixed": e.active.report(), "static_fixed": e.static.report(),
		"active_minus_static": e.active.minus(&e.static),
		"different_sequence":  rate(e.sequence), "different_decision": rate(e.decision),
	}
}

func simulate(condition string, extra *extras) map[string]any {
	table := map[string]*scores{}
	for _, id := range policies {
		table[id] = new(scores)
	}
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
		for range casesPerSeed {
			w := draw(r, condition)
			run := func(id string, cap int, s *scores) decision {
				d := investigate(w.public, func(i int) int { return w.answers[i] }, id, cap)
				s.record(seed, w.public.original, w.truth, d)
				return d
			}
			for _, id := range policies {
				run(id, budget, table[id])
			}
			if extra != nil {
				for k := range extra.curve {
					if k != budget {
						run(q.Active, k, &extra.curve[k])
					}
				}
				a := run("active_fixed", budget, &extra.active)
				b := run("static_fixed", budget, &extra.static)
				if a.spent != budget || b.spent != budget {
					panic("mismatched fixed spending")
				}
				if a.queries != b.queries {
					extra.sequence++
				}
				if a.pick != b.pick {
					extra.decision++
				}
			}
		}
	}
	if extra != nil {
		extra.curve[budget] = *table[q.Active]
	}
	out, diffs := map[string]any{}, map[string]any{}
	for _, id := range policies {
		out[id] = table[id].report()
		if id != q.Active {
			diffs[id] = table[q.Active].minus(table[id])
		}
	}
	return map[string]any{"scores": out, "active_minus": diffs}
}

func main() {
	var extra extras
	scenarios := map[string]any{"mixed": simulate("mixed", &extra)}
	for _, name := range []string{"ambiguous", "correlated", "degraded"} {
		scenarios[name] = simulate(name, nil)
	}
	var curve []map[string]any
	for k, s := range extra.curve {
		row := s.report()
		row["budget"] = k
		curve = append(curve, row)
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "cases_per_seed": casesPerSeed, "cases": cases, "budget": budget,
		"prior":         "Random names assigned 45% original, 45% rival, 10% other. The simulator selects the true name accordingly.",
		"menu":          "Nine informative origins, three per binary split, one constant test and two exact aliases. Order shuffled per case. Availability 80–100%, nominal accuracy 72–95%.",
		"interventions": "Ambiguous gives the reported pair identical predictions. Correlated shares error draws within splits. Degraded sets real informative accuracy to 60%.",
		"measurement":   "Fractions per case except mean questions and precision among corrections. Holds retain the original. False corrections include wrong-to-wrong edits. Harms count right-to-wrong edits.",
		"comparisons":   "Same potential readings within cases. Paired 95% Student t intervals over seed means. Fixed and budget curves use the mixed cases.",
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"design": design, "scenarios": scenarios, "curve": curve, "fixed": extra.fixed()}); err != nil {
		panic(err)
	}
}
