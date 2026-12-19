package main

import (
	"encoding/json"
	"math"
	"os"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

const (
	worlds    = 4096
	seedCount = 16
	critical  = 2.131449545559323 // two-sided Student t, 15 degrees of freedom
)

var checkpoints = [...]int{0, 32, 128, 1024}

const (
	bits = iota
	resolved
	accuracy
)

type score [3]float64

func round(x float64) float64 {
	return math.Round(x*1e6) / 1e6
}

func (s score) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]float64{
		"bits": round(s[bits]), "resolved": round(s[resolved]), "accuracy": round(s[accuracy]),
	})
}

// Accuracy is the probability of identifying a uniformly chosen plan's
// recipient. An unanswered plan retains a uniform posterior over its names.
func (w *world) score(asked []int, e environment) [budget]score {
	var result [budget]score
	var s score
	for _, o := range w.options {
		s[accuracy] += 1 / float64(plans*len(o.Names))
	}
	for j := range budget {
		if j < len(asked) {
			i := asked[j]
			if w.answer(i, e) != "" {
				o := w.options[i]
				s[bits] += c.Bits(o)
				s[resolved]++
				s[accuracy] += (1 - 1/float64(len(o.Names))) / plans
			}
		}
		result[j] = s
	}
	return result
}

type evaluation map[string][budget]score

func evaluate(m models, seed uint64, e environment) evaluation {
	// Reset these streams for every checkpoint and environment. Policy RNG
	// cannot perturb the worlds, targets, feedback, or training trajectories.
	g := newGenerator(holdout, seed, 4)
	policies := m.policies(e, stream(seed, 7))
	means := evaluation{}
	for range worlds {
		w := g.next()
		for name, pick := range policies {
			row := w.score(w.ask(pick, budget), e)
			totals := means[name]
			for j, s := range row {
				for k, x := range s {
					totals[j][k] += x / worlds
				}
			}
			means[name] = totals
		}
	}
	return means
}

type interval struct {
	Mean  score `json:"mean"`
	Lower score `json:"lower_95"`
	Upper score `json:"upper_95"`
}

func estimate(values [seedCount]score) interval {
	var ci interval
	for _, s := range values {
		for k, x := range s {
			ci.Mean[k] += x / seedCount
		}
	}
	for k, m := range ci.Mean {
		var ss float64
		for _, s := range values {
			ss += (s[k] - m) * (s[k] - m)
		}
		width := critical * math.Sqrt(ss/(seedCount*(seedCount-1)))
		ci.Lower[k], ci.Upper[k] = m-width, m+width
	}
	return ci
}

type comparison struct {
	Questions int                 `json:"questions"`
	Scores    map[string]score    `json:"scores"`
	Gains     map[string]interval `json:"learned_minus"`
	SeedGains []float64           `json:"learned_minus_cold_bits_by_seed,omitempty"`
}

type report struct {
	Episodes int                `json:"episodes"`
	Budgets  [budget]comparison `json:"budgets"`
}

// Treat independent seeds as replicates. Within a seed, subtract scores
// evaluated on exactly the same held-out worlds before computing an interval.
func summarize(episodes int, runs [seedCount]evaluation) report {
	out := report{Episodes: episodes}
	final := episodes == checkpoints[len(checkpoints)-1]
	for j := range budget {
		row := comparison{Questions: j + 1, Scores: map[string]score{}, Gains: map[string]interval{}}
		for name := range runs[0] {
			var raw, diff [seedCount]score
			for i, run := range runs {
				raw[i] = run[name][j]
				for k, x := range raw[i] {
					diff[i][k] = run["learned"][j][k] - x
				}
				if final && name == "cold" {
					row.SeedGains = append(row.SeedGains, round(diff[i][bits]))
				}
			}
			row.Scores[name] = estimate(raw).Mean
			if name == "cold" || final && name != "learned" {
				row.Gains[name] = estimate(diff)
			}
		}
		out.Budgets[j] = row
	}
	return out
}

func main() {
	if len(os.Args) == 3 && os.Args[1] == "-base-adapt" {
		adaptation(os.Args[2])
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "-base-witness" {
		if err := witness(os.Args[2], os.Args[3], os.Stdout); err != nil {
			panic(err)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "-base" {
		transferBench(os.Args[2])
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-history" {
		trial := newWitnessTrial(1)
		if err := json.NewEncoder(os.Stdout).Encode(trial.recentAnswers()); err != nil {
			panic(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-selective" {
		selectiveBenchmark()
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-adaptive" {
		adaptiveBenchmark()
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "-training-fixtures" {
		// For the independent signed replay, emit the witness's knowledge
		// separately from the public plans. No policy is evaluated here.
		g, choices := newGenerator(training, 1, 0), stream(1, 3)
		encoder := json.NewEncoder(os.Stdout)
		for range checkpoints[len(checkpoints)-1] {
			w := g.next()
			var witness [plans]string
			for i := range plans {
				witness[i] = w.answer(i, usual)
			}
			var explore *int
			if choices.Float64() < exploration {
				i := choices.IntN(plans)
				explore = &i
			}
			if err := encoder.Encode(map[string]any{"profile": w.profile, "options": w.options, "explore": explore, "witness": witness}); err != nil {
				panic(err)
			}
		}
		return
	}
	var seeds [seedCount]uint64
	var curve [len(checkpoints)][seedCount]evaluation
	var reversed, null [seedCount]evaluation
	var first c.Model
	final := checkpoints[len(checkpoints)-1]
	for i := range seeds {
		seed := uint64(i + 1)
		seeds[i] = seed
		g, choices := newGenerator(training, seed, 0), stream(seed, 3)
		var trained models
		seen := 0
		for j, limit := range checkpoints {
			for ; seen < limit; seen++ {
				w := g.next()
				trained.train(&w, usual, choices)
			}
			curve[j][i] = evaluate(trained, seed, usual)
		}
		if i == 0 {
			first = trained.personal
		}
		reversed[i] = evaluate(trained, seed, reversal)

		// The null re-trains from scratch with the same random streams.
		g, choices = newGenerator(training, seed, 0), stream(seed, 3)
		var flat models
		for range final {
			w := g.next()
			flat.train(&w, noSignal, choices)
		}
		null[i] = evaluate(flat, seed, noSignal)
	}

	var rows []report
	for i, episodes := range checkpoints {
		rows = append(rows, summarize(episodes, curve[i]))
	}
	design := map[string]any{
		"seeds": seeds, "model_seed": seeds[0], "holdout_worlds_per_seed": worlds,
		"roles": roles, "answer_probabilities": rates, "profile_balance": "one of each per shuffled pair",
		"training_counts": training.counts, "holdout_counts": holdout.counts,
		"training_questions_per_world": 1, "exploration": exploration,
		"targets":              "independent uniform candidates, independent of whether the speaker knows",
		"scores":               "mean realized bits, plans resolved and expected identification accuracy with uniform guessing on unresolved plans",
		"intervals":            "two-sided paired 95% Student t intervals over seed means",
		"reversed_environment": "swap profile probabilities at evaluation only",
		"no_signal":            "all probabilities 0.5 during both training and evaluation",
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(map[string]any{
		"design": design, "curve": rows, "model": first,
		"reversed_environment": summarize(final, reversed),
		"no_signal":            summarize(final, null),
	}); err != nil {
		panic(err)
	}
}
