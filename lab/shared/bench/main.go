package main

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"

	s "github.com/WillBeebe/cogitamus/lab/shared"
)

const (
	firstSeed = 70001
	seeds     = 128
	disputes  = 256
	cases     = seeds * disputes
)

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }

func ratio(x, n int) any {
	if n == 0 {
		return nil
	}
	return round(float64(x) / float64(n))
}

type detector struct{ exact, links, expected, found int }

// Measure the equivalence relation induced by the components, independent
// of numerical group labels. Pool unordered pairs across training panels.
func (d *detector) record(actual set, fit s.Report) {
	match := true
	for i := range actual {
		for j := 0; j < i; j++ {
			same, linked := actual[i] && actual[j], fit.Group[i] == fit.Group[j]
			if linked {
				d.links++
			}
			if same {
				d.expected++
			}
			if linked && same {
				d.found++
			}
			if linked != same {
				match = false
			}
		}
	}
	if match {
		d.exact++
	}
}

func (d detector) report() map[string]any {
	return map[string]any{
		"exact": ratio(d.exact, seeds), "exact_seeds": d.exact,
		"precision": ratio(d.found, d.links), "recall": ratio(d.found, d.expected),
		"links": d.links, "true_links": d.found, "possible_links": d.expected,
	}
}

type scores struct {
	correct, correctChanges, falseChanges, harms, deferred, spent, reuse, outside int
	perSeed                                                                       [seeds]int
	brier                                                                         float64
}

// Retain the original on deferral. Count every case, including deferred
// errors and changes from one wrong choice to another.
func (x *scores) record(seed int, w dispute, g set, d decision) bool {
	final := d.result.Pick
	if final < 0 {
		x.deferred++
		final = w.public.original
	}
	ok := final == w.truth
	if ok {
		x.correct++
		x.perSeed[seed]++
	}
	if final != w.public.original {
		if ok {
			x.correctChanges++
		} else {
			x.falseChanges++
			if w.public.original == w.truth {
				x.harms++
			}
		}
	}
	for j, p := range d.result.Prob {
		if j == w.truth {
			p--
		}
		x.brier += p * p
	}
	x.spent += d.result.Spent
	inside := 0
	for _, i := range d.origins[:d.result.Spent] {
		if g[i] {
			inside++
		} else {
			x.outside++
		}
	}
	if inside > 1 {
		x.reuse++
	}
	return ok
}

func (x *scores) report(hasGroup bool) map[string]any {
	var outside, reuse any
	if hasGroup {
		reuse, outside = ratio(x.reuse, cases), ratio(x.outside, x.spent)
	}
	return map[string]any{
		"accuracy":        ratio(x.correct, cases),
		"correct_changes": x.correctChanges, "false_changes": x.falseChanges, "harms": x.harms,
		"precision": ratio(x.correctChanges, x.correctChanges+x.falseChanges),
		"deferrals": ratio(x.deferred, cases), "brier": round(x.brier / cases),
		"questions": ratio(x.spent, cases), "reuse": reuse, "outside": outside,
	}
}

// Cases with one calibration history are dependent. Pair on seeds instead.
func (x *scores) minus(y *scores) map[string]float64 {
	mean := float64(x.correct-y.correct) / cases
	var sum float64
	for i, n := range x.perSeed {
		d := float64(n-y.perSeed[i])/disputes - mean
		sum += d * d
	}
	width := 1.978819535 * math.Sqrt(sum/(seeds*(seeds-1))) // t(.975), 127 df
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

func simulate(condition string) map[string]any {
	tally := map[string]*scores{}
	for _, mode := range modes {
		tally[mode] = new(scores)
	}
	var det detector
	var train, test equipment
	var rescued, lost int
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
		train, test = setup(r, condition)
		fit, err := s.Fit(train.panels(r))
		if err != nil {
			panic(err)
		}
		det.record(train.group(), fit)
		for range disputes {
			w := test.draw(r)
			var before, after bool
			for _, mode := range modes {
				d := investigate(w.public, fit, mode, func(i int) int { return w.answers[i] })
				ok := tally[mode].record(seed, w, test.group(), d)
				switch mode {
				case s.Single:
					before = ok
				case s.Active:
					after = ok
				}
			}
			if !before && after {
				rescued++
			}
			if before && !after {
				lost++
			}
		}
	}
	table := map[string]any{}
	for mode, x := range tally {
		table[mode] = x.report(test.group().size() > 0)
	}
	return map[string]any{
		"cases": cases, "group_size": train.group().size(), "case_group_size": test.group().size(), "flip_rate": ratio(train.rate, 100),
		"detector": det.report(), "scores": table,
		"active_minus_single": tally[s.Active].minus(tally[s.Single]),
		"active_minus_paired": tally[s.Active].minus(tally[s.Paired]),
		"paired_outcomes":     map[string]int{"rescued": rescued, "lost": lost},
	}
}

func main() {
	scenarios := map[string]any{}
	for _, name := range []string{"shared", "healthy", "independent", "weak", "transfer", "refreshed", "persistent"} {
		scenarios[name] = simulate(name)
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "cases_per_seed": disputes,
		"samples": s.Samples, "readers": s.Count, "budget": budget, "advertised": advertised,
		"cost":       "Every learned policy gets the same two exposures of 192 unlabeled targets before 256 new disputes per seed. Up to three case readings per dispute. Advertised ignores the calibration log.",
		"world":      "Five randomly selected readers share a 35% inversion before independent private errors. Weak uses 10%. Independent draws separate inversions with identical marginal rates. Healthy omits extra noise. Transfer restores readers before disputes. Refreshed and persistent flip all eight together. Only persistent keeps the same flip across both exposures.",
		"metrics":    "Exact means a correct partition of all eight readers on a training panel. Reuse counts disputes drawing twice or more from the actual affected group. Outside is the share of questions beyond that group. Both are null without a shared fault on case readings. Undefined precision and recall are null.",
		"comparison": "Final accuracy retains the original on deferral. Paired 95% intervals use seed means. Rescued and lost count disagreements in final correctness between single and active.",
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"design": design, "scenarios": scenarios}); err != nil {
		panic(err)
	}
}
