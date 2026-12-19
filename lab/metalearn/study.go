package main

import (
	"encoding/json"
	"math"
	"sync"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

type score struct {
	one, two float64
	hits     int
}

func predict(coef, x [3]float64) float64 {
	p := .5
	for j, w := range coef {
		p += float64(w * x[j])
	}
	return round(p)
}

// Neither the assessor's targets nor its actions update any inherited row.
// Each device starts with the same frozen lesson at this checkpoint.
func assess(l m.Lesson, mode int, cases *exam) (a score) {
	if mode == shuffle {
		l = m.Lesson{l[1], l[2], l[0]}
	}
	for i := range cases {
		t := &cases[i]
		c, ref := t.context, t.reference
		first := l.First(c, ref)
		probe, _ := l.Plan(c, ref)
		if mode == random {
			probe = t.randomProbe
		}
		second := l.Predict(c, ref, probe, t.replies[probe], mode == hard)
		for j, x := range t.inputs {
			p, q := predict(first, x), predict(second, x)
			b := t.outcomes[j]
			if (q >= .5) == (b == 1) {
				a.hits++
			}
			d, e := p-float64(b), q-float64(b)
			a.one += float64(d * d)
			a.two += float64(e * e)
		}
	}
	a.one /= units * prompts
	a.two /= units * prompts
	return
}

func (s school) informed(changed bool) (l m.Lesson) {
	if s.panel == "null" {
		return m.Uniform()
	}
	for c := range l {
		l[c][s.leader(c, changed)] = 1
	}
	return
}

// These controls use the very same Atlas training evidence and handoffs.
// The informed row bypasses the learner at evaluation only.
func histories(set *practiceSet) (h [policies]lineage) {
	for k := range policies {
		switch k {
		case random, shuffle, hard, oracle:
			h[k] = h[atlas]
		default:
			h[k] = train(set, k, nil)
		}
	}
	return
}

const shock = generations + 1

type scores [policies][generations + 2]score

func runSchool(s school) (v scores) {
	set := s.practice()
	h := histories(&set)
	old := s.assessment(false)
	changed := s.panel == "reversal"
	fresh := old
	if changed {
		fresh = s.assessment(true)
	}
	for mode, hist := range h {
		for g, l := range hist {
			now := changed && g > generations/2
			cases := &old
			if now {
				cases = &fresh
			}
			if mode == oracle {
				l = s.informed(now)
			}
			v[mode][g] = assess(l, mode, cases)
		}
		if changed {
			l := hist[generations/2]
			if mode == oracle {
				l = s.informed(true)
			}
			v[mode][shock] = assess(l, mode, &fresh)
		}
	}
	return
}

type interval struct {
	Gain float64 `json:"gain"`
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

func paired(d [worlds]float64) interval {
	mean, ss := 0., 0.
	for i, x := range d {
		delta := x - mean
		mean += delta / float64(i+1)
		ss += float64(delta * (x - mean))
	}
	w := 1.96931057 * math.Sqrt(ss/(worlds*(worlds-1)))
	return interval{round(mean), round(mean - w), round(mean + w)}
}

type curve [generations + 1]float64
type row struct {
	ID       string  `json:"id"`
	Label    string  `json:"label"`
	Brier    curve   `json:"brier"`
	One      curve   `json:"one"`
	Accuracy curve   `json:"accuracy"`
	Shock    float64 `json:"shock,omitempty"`
	interval
}
type result struct {
	panel
	Zero float64 `json:"zero"`
	Rows []row   `json:"rows"`
}

func compare(p panel) result {
	var experiments [worlds]scores
	var wg sync.WaitGroup
	slots := make(chan int, 6)
	for i := range worlds {
		slots <- i
		wg.Go(func() {
			defer func() { <-slots }()
			experiments[i] = runSchool(newSchool(p, i))
		})
	}
	wg.Wait()
	r := result{panel: p, Zero: .25}
	for mode, policy := range methods {
		a := row{ID: policy.id, Label: policy.label}
		var diff [worlds]float64
		for i := range experiments {
			cases := &experiments[i]
			for g := range generations + 1 {
				x := cases[mode][g]
				a.Brier[g] += x.two / worlds
				a.One[g] += x.one / worlds
				a.Accuracy[g] += float64(x.hits) / (worlds * units * prompts)
			}
			a.Shock += cases[mode][shock].two / worlds
			diff[i] = cases[mode][generations].two - cases[atlas][generations].two
		}
		for g := range generations + 1 {
			a.Brier[g] = round(a.Brier[g])
			a.One[g] = round(a.One[g])
			a.Accuracy[g] = round(a.Accuracy[g])
		}
		a.Shock = round(a.Shock)
		a.interval = paired(diff)
		r.Rows = append(r.Rows, a)
	}
	return r
}

func study(out *json.Encoder) error {
	var panels []result
	for _, p := range conditions {
		panels = append(panels, compare(p))
	}
	return out.Encode(map[string]any{"generations": generations, "tasks": m.Tasks, "worlds": worlds, "units": units, "prompts": prompts, "trace": example(), "panels": panels})
}
