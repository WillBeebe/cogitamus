package main

import (
	"encoding/json"
	"math"
	"math/rand/v2"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

const (
	adaptive = iota
	equal
	keep
	cautious
	fast
	fresh
	ownEqual
	ownKeep
	ownCautious
	ownFast
	ownFresh
	strategies
)

var strategiesByID = [strategies]struct{ id, label string }{
	{"adaptive", "Earned weights"}, {"equal", "Equal weights"},
	{"keep", "Keep all"}, {"cautious", "Cautious"}, {"fast", "Fast"}, {"fresh", "Uniform"},
	{"own_equal", "Equal weights · own probes"}, {"own_keep", "Keep all · own probes"},
	{"own_cautious", "Cautious · own probes"}, {"own_fast", "Fast · own probes"}, {"own_fresh", "Uniform · own probes"},
}

const environments = 3

var regimes = [environments]string{"persistent", "volatile", "unstructured"}

// Only the simulator sees the assignment, active input and volatility.
func metaDevice(s school, c int, r *rand.Rand) device {
	a := s.favorite[c]
	if s.panel == "unstructured" {
		a = r.IntN(3)
	} else {
		n := r.IntN(40)
		if n >= 37 {
			a = (a + 2) % 3
		} else if n >= 34 {
			a = (a + 1) % 3
		}
	}
	return device{a, float64(2*r.IntN(2) - 1), .1}
}

func metaPractice(s school) (set practiceSet, final school) {
	drift := stream(s.seed, 400)
	for g := range set {
		r := stream(s.seed, 100+g)
		for i, k := range stream(s.seed, 200+g).Perm(m.Tasks) {
			c := k % 3
			set[g][i] = metaDevice(s, c, r).offer(c, r, 0)
			if s.panel == "volatile" && drift.Float64() < .35 {
				s.favorite[c] = drift.IntN(3)
			}
		}
	}
	return set, s
}

func metaExam(s school) (e exam) {
	r, q := stream(s.seed, 1000), stream(s.seed, 3000)
	for i := range e {
		c := i % 3
		d := metaDevice(s, c, r)
		t := &e[i]
		t.opportunity = d.offer(c, r, 0)
		for j := range t.inputs {
			for k := range t.inputs[j] {
				t.inputs[j][k] = [4]float64{-.9, -.3, .3, .9}[q.IntN(4)]
			}
			t.outcomes[j] = d.light(t.inputs[j], q)
		}
	}
	return
}

func strategy(b m.Bank, mode int) m.Lesson {
	if mode >= ownEqual {
		mode -= ownEqual - equal
	}
	switch mode {
	case adaptive:
		return b.Mixture()
	case equal:
		b.Weights = m.NewBank().Weights
		return b.Mixture()
	case fresh:
		return m.Uniform()
	default:
		return b.Rules[mode-keep]
	}
}

type progress [generations + 1][4]float64

// For the independent-practice controls, unused strategies are observers.
// Neither their state nor their influence can affect the designated policy.
func learnRules(set *practiceSet, mode int, curve *progress) m.Bank {
	b := m.NewBank()
	if curve != nil {
		curve[0] = b.Weights
	}
	for g, block := range set {
		for _, o := range block {
			l := strategy(b, mode)
			probe, _ := l.Plan(o.context, o.reference)
			b = b.Observe(o.context, o.reference, probe, o.replies[probe])
		}
		tokens, err := b.Tokens()
		if err != nil {
			panic(err)
		}
		b, err = m.DecodeBank(tokens)
		if err != nil {
			panic(err)
		}
		if curve != nil {
			curve[g+1] = b.Weights
		}
	}
	return b
}

type group struct {
	ID      string              `json:"id"`
	Weights progress            `json:"weights"`
	Brier   [strategies]float64 `json:"brier"`
}

type comparison struct {
	ID    string  `json:"id"`
	Label string  `json:"label"`
	Brier float64 `json:"brier"`
	interval
}
type runResult struct {
	Seed   int                    `json:"seed"`
	Groups [environments]group    `json:"groups"`
	Rows   [strategies]comparison `json:"rows"`
}

// Equally weight the three independent strata. paired() uses 255 degrees
// of freedom within each. Combine independent standard errors in quadrature.
func stratified(d *[environments][worlds]float64) interval {
	mean, ss := 0., 0.
	for _, group := range d {
		mu := 0.
		for _, x := range group {
			mu += x / worlds
		}
		mean += mu / environments
		for _, x := range group {
			delta := x - mu
			ss += float64(delta * delta)
		}
	}
	width := 1.96931057 * math.Sqrt(ss/(worlds*(worlds-1))) / environments
	return interval{round(mean), round(mean - width), round(mean + width)}
}

func strategiesRun(seed int) (report runResult) {
	report.Seed = seed
	var diffs [strategies][environments][worlds]float64
	for env, id := range regimes {
		g := &report.Groups[env]
		g.ID = id
		for i := range worlds {
			s := newSchool(panel{ID: id, Seed: seed}, i*environments+env)
			set, last := metaPractice(s)
			var curve progress
			shared := learnRules(&set, adaptive, &curve)
			var frozen [strategies]m.Lesson
			for k := range strategies {
				b := shared
				if k >= ownEqual {
					b = learnRules(&set, k, nil)
				}
				frozen[k] = strategy(b, k)
			}
			cases := metaExam(last)
			primary := 0.
			for k, l := range frozen {
				loss := assess(l, atlas, &cases).two
				if k == adaptive {
					primary = loss
				}
				diffs[k][env][i] = loss - primary
				g.Brier[k] += loss / worlds
				report.Rows[k].Brier += loss / (worlds * environments)
			}
			for j, weights := range curve {
				for k, w := range weights {
					g.Weights[j][k] += w / worlds
				}
			}
		}
		for k, x := range g.Brier {
			g.Brier[k] = round(x)
		}
		for j, weights := range g.Weights {
			for k, w := range weights {
				g.Weights[j][k] = round(w)
			}
		}
	}
	for k, policy := range strategiesByID {
		r := &report.Rows[k]
		r.ID, r.Label = policy.id, policy.label
		r.Brier = round(r.Brier)
		r.interval = stratified(&diffs[k])
	}
	return
}
func strategyStudy(out *json.Encoder) error {
	runs := []runResult{strategiesRun(49190000), strategiesRun(50190000)}
	return out.Encode(map[string]any{"runs": runs, "schools_per_group": worlds})
}
