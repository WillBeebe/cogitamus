// The simulator precommits all five replies. The policy only sees two
// reports and, after choosing, at most one more. No test labels are fed back.
package main

import (
	"encoding/json"
	"math"
	"os"

	t "github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/cogitamus/lab/trust/trial"
)

const (
	firstSeed = 20001
	seeds     = 128
	training  = 512
	holdout   = 512
)

var policies = [...]string{t.Learned, t.NoCheck, t.Global, t.Uniform, t.Majority, t.Blind, t.First, t.RandomCheck, t.Always}
var checkpoints = [...]int{0, 32, 128, training}

func calibrate(cases []trial.Case, blind bool) t.Model {
	var m t.Model
	for _, w := range cases {
		initial := w.Initial
		if blind {
			// Same speakers, values, and verifications, with quotes unmarked.
			for i := range initial {
				initial[i].Origin = initial[i].Speaker
			}
		}
		if err := m.Learn(w.Topic, initial[:], w.Truth); err != nil {
			panic(err)
		}
	}
	return m
}

func predict(m *t.Model, w *trial.Case, policy string) (t.Plan, t.Verdict, t.Verdict) {
	plan, err := m.Decide(w.Topic, w.Origins, w.Initial, policy)
	if err != nil {
		panic(err)
	}
	reports := [3]t.Claim{w.Initial[0], w.Initial[1]}
	before, err := m.Resolve(w.Topic, reports[:2], policy)
	if err != nil {
		panic(err)
	}
	if plan.Next == -1 {
		return plan, before, before
	}
	if plan.Next == reports[0].Speaker || plan.Next == reports[1].Speaker {
		panic("duplicate follow-up")
	}
	reports[2] = w.Reports[plan.Next]
	after, err := m.Resolve(w.Topic, reports[:], policy)
	if err != nil {
		panic(err)
	}
	return plan, before, after
}

// All rates, including rescues and harms, use all held-out cases as the
// denominator. Count a fresh check using actual lineage, even when invisible.
type score struct {
	Accuracy    float64 `json:"accuracy"`
	Brier       float64 `json:"brier"`
	Checks      float64 `json:"checks"`
	Independent float64 `json:"independent"`
	Conflicts   float64 `json:"conflicts"`
	Echoes      float64 `json:"echoes"`
	Rescues     float64 `json:"rescues"`
	Harms       float64 `json:"harms"`
	EchoRescues float64 `json:"echo_rescues"`
	HighErrors  float64 `json:"high_confidence_errors"`
}

func (s *score) evaluate(m t.Model, cases []trial.Case, policy string) float64 {
	correct := 0
	for i := range cases {
		w := &cases[i]
		plan, before, v := predict(&m, w, policy)
		if plan.Conflict {
			s.Conflicts++
		}
		if plan.Echo {
			s.Echoes++
		}
		if plan.Next != -1 {
			s.Checks++
			a, b, q := w.Actual[w.Initial[0].Speaker], w.Actual[w.Initial[1].Speaker], w.Actual[plan.Next]
			if q != a && q != b {
				s.Independent++
			}
		}
		if v.Pick == w.Truth {
			correct++
			if before.Pick != w.Truth {
				s.Rescues++
				if plan.Echo {
					s.EchoRescues++
				}
			}
		} else {
			if before.Pick == w.Truth {
				s.Harms++
			}
			if v.Confidence >= 0.9-1e-12 {
				s.HighErrors++
			}
		}
		for j, p := range v.Prob {
			if j == w.Truth {
				p--
			}
			s.Brier += p * p
		}
	}
	s.Accuracy += float64(correct)
	return float64(correct) / float64(len(cases))
}

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }
func (s *score) normalize() {
	for _, p := range []*float64{&s.Accuracy, &s.Brier, &s.Checks, &s.Independent, &s.Conflicts, &s.Echoes, &s.Rescues, &s.Harms, &s.EchoRescues, &s.HighErrors} {
		*p = round(*p / (seeds * holdout))
	}
}

type interval struct {
	Mean  float64 `json:"mean"`
	Lower float64 `json:"lower_95"`
	Upper float64 `json:"upper_95"`
}

type accuracies [seeds]float64

func (a accuracies) minus(b accuracies) interval {
	const t975 = 1.978819535 // 127 degrees of freedom
	var mean, ss float64
	for i := range a {
		mean += (a[i] - b[i]) / seeds
	}
	for i := range a {
		d := a[i] - b[i] - mean
		ss += d * d
	}
	width := t975 * math.Sqrt(ss/(seeds*(seeds-1)))
	return interval{round(mean), round(mean - width), round(mean + width)}
}

type checkpoint struct {
	Training int     `json:"training"`
	Top      float64 `json:"top_source_match"`
	score
}

// Fractional credit for tied maxima avoids inventing a preference when cold.
func topMatch(m t.Model, best [t.Topics]int) float64 {
	var matches float64
	for topic, specialist := range best {
		top, ties := m.Rate(topic, specialist), 0
		for s := range t.Sources {
			v := m.Rate(topic, s)
			if v > top {
				ties = 0
				break
			}
			if v == top {
				ties++
			}
		}
		if ties > 0 {
			matches += 1 / float64(ties)
		}
	}
	return matches / t.Topics
}

func benchmark(name string, curve []checkpoint) map[string]any {
	totals, scores := map[string]*score{}, map[string]*accuracies{}
	for _, policy := range policies {
		totals[policy], scores[policy] = new(score), new(accuracies)
	}
	for i := range seeds {
		seed := int64(firstSeed + i)
		run := trial.New(seed, name, training, holdout)
		model, blind := calibrate(run[:training], false), calibrate(run[:training], true)
		for _, policy := range policies {
			m := model
			if policy == t.Blind {
				m = blind
			}
			scores[policy][i] = totals[policy].evaluate(m, run[training:], policy)
		}
		if name == "mixed" {
			best := trial.Best(seed)
			for j, n := range checkpoints {
				m := calibrate(run[:n], false)
				curve[j].Training = n
				curve[j].Top += topMatch(m, best) / seeds
				curve[j].evaluate(m, run[training:], t.Learned)
			}
		}
	}
	diffs := map[string]interval{}
	for _, policy := range policies {
		totals[policy].normalize()
		if policy != t.Learned {
			diffs[policy] = scores[t.Learned].minus(*scores[policy])
		}
	}
	return map[string]any{"scores": totals, "learned_minus": diffs}
}

func main() {
	curve := make([]checkpoint, len(checkpoints))
	scenarios := map[string]any{}
	for _, name := range []string{"mixed", "hidden", "shift", "equal"} {
		scenarios[name] = benchmark(name, curve)
	}
	for i := range curve {
		curve[i].normalize()
		curve[i].Top = round(curve[i].Top)
	}
	design := map[string]any{
		"seeds": seeds, "first_seed": firstSeed, "training": training, "holdout": holdout,
		"calibration":   "two initial reports per case, then independently verified truth, no labels during holdout",
		"budget":        "two initial reports plus at most one follow-up",
		"specialists":   "94%, 80%, 66%, 48%, 37% correct randomly permuted per topic and seed, uniform wrong alternatives",
		"copies":        "25% initial pair quotes one source, 50% one remaining speaker quotes an initial source, 25% all independent",
		"interventions": "hidden masks origin in holdout, shift reverses ranks in holdout, equal fixes all rates at 67% throughout",
		"scores":        "rates per held-out case, independent counts truly fresh follow-ups, rescues/harms versus own pre-check pick, high confidence at least 90%, multiclass Brier summed across choices",
		"learning":      "same mixed holdout at every checkpoint, top source match gives fractional credit for ties",
		"intervals":     "pointwise paired 95% Student t intervals for accuracy differences across seeds",
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(map[string]any{"design": design, "scenarios": scenarios, "learning": curve, "followup": followup()}); err != nil {
		panic(err)
	}
}
