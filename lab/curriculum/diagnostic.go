package main

import (
	"encoding/json"
	"errors"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
)

// Exploratory analysis after the fixed benchmark. Ask a fresh mind what
// it would choose given exactly Atlas's history on the current instrument.
// Do not buy that reading. Feed the fresh mind Atlas's actual observation.
func withoutPrior(ch chapter) ([c.Budget]int, int) {
	m, err := c.New(c.Uniform())
	if err != nil {
		panic(err)
	}
	var choices [c.Budget]int
	changed := 0
	for i, s := range ch.Steps {
		choices[i] = m.Plan(false).Cell
		if choices[i] != s.X*3+s.Y {
			changed++
		}
		if err := m.Observe(s.Event); err != nil {
			panic(err)
		}
	}
	return choices, changed
}

type diagnostic struct {
	ID            string           `json:"id"`
	Changed       [generations]int `json:"changed"`
	PerGeneration int              `json:"decisions_per_generation"`
	Pooling       interval         `json:"reset_minus_blank"`
}

func diagnose(out *json.Encoder) error {
	var panels []diagnostic
	var replay [generations][c.Budget]int
	for _, p := range conditions {
		var changed [worlds][generations]int
		var pooling [worlds]float64
		parallel(worlds, func(i int) {
			f := newFactory(p, i)
			var trace [generations]chapter
			train(f, atlas, nil, &trace)
			for g, ch := range trace {
				choices, n := withoutPrior(ch)
				changed[i][g] = n
				if i == 0 && p.ID == "shared" {
					replay[g] = choices
				}
			}

			// Reset and Blank make identical purchases. Only Blank pools
			// the retained evidence when computing its final forecast.
			last := train(f, reset, nil, nil)[generations]
			pooled := train(f, blind, nil, nil)[generations]
			test := f.assessments()
			pooling[i] = evaluate(last, &test).loss - evaluate(pooled, &test).loss
		})
		d := diagnostic{ID: p.ID, PerGeneration: worlds * c.Budget, Pooling: paired(pooling, false)}
		for _, row := range changed {
			for g, n := range row {
				d.Changed[g] += n
			}
		}
		if d.Changed[0] != 0 {
			return errors.New("first generation had no prior lesson")
		}
		panels = append(panels, d)
	}
	return out.Encode(map[string]any{"panels": panels, "replay_without_prior": replay})
}
