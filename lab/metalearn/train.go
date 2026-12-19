package main

import (
	"fmt"
	"math"

	"github.com/WillBeebe/cogitamus/base/memoria"
	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

const (
	atlas = iota
	reset
	uniform
	pooled
	random
	practice
	shuffle
	hard
	sticky
	oracle
	policies
)

var methods = [policies]struct{ id, label string }{
	{"atlas", "Atlas"}, {"reset", "Reset"}, {"uniform", "Uniform"}, {"pooled", "Pooled"},
	{"random", "Random probe"}, {"practice", "Random practice"}, {"shuffle", "Shuffled"},
	{"hard", "Hard"}, {"sticky", "Sticky"}, {"oracle", "Informed"},
}

func round(x float64) float64 { return math.Round(x*1e9) / 1e9 }
func display(v [3]float64) [3]float64 {
	for i := range v {
		v[i] = round(v[i])
	}
	return v
}

type step struct {
	Context     int        `json:"context"`
	Reference   int        `json:"reference"`
	Probe       int        `json:"probe"`
	Probability float64    `json:"probability"`
	Bit         int        `json:"bit"`
	Forecast    [3]float64 `json:"forecast"`
	Before      [3]float64 `json:"before"`
	After       [3]float64 `json:"after"`
	Trust       [3]float64 `json:"trust"`
}
type chapter struct {
	Generation int      `json:"generation"`
	Prior      m.Lesson `json:"prior"`
	After      m.Lesson `json:"after"`
	Steps      []step   `json:"steps"`
	Room       string   `json:"room"`
	Pin        string   `json:"pin"`
}
type lineage [generations + 1]m.Lesson

func handoffLesson(l m.Lesson) m.Lesson {
	t, err := l.Tokens()
	if err != nil {
		panic(err)
	}
	next, err := m.Decode(t)
	if err != nil {
		panic(err)
	}
	return next
}

// Every trainee uses only the current context, prior, reference and the
// purchased contrast. Decisions are made before indexing the reply table.
func train(set *practiceSet, mode int, trace *[generations]chapter) (h lineage) {
	h[0] = m.Uniform()
	for g, block := range set {
		l := h[g]
		if mode == reset {
			l = m.Uniform()
		}
		var ch chapter
		var events []memoria.Event
		if trace != nil {
			ch.Generation = g + 1
			ch.Prior = l
			ch.Room = fmt.Sprintf("learning-to-learn-v1-g%d", g+1)
		}
		for _, o := range block {
			c, ref := o.context, o.reference
			probe, prob := l.Plan(c, ref)
			if mode == practice {
				probe = o.randomProbe
				prob = .18 + .64*l.Trust(c)[probe]
				if ref == 1 {
					prob = 1 - prob
				}
			}
			bit := o.replies[probe]
			next := l.Update(c, ref, probe, bit, mode == sticky)
			if mode == pooled {
				next = m.Lesson{next[c], next[c], next[c]}
			}
			if mode == uniform {
				next = m.Uniform()
			}
			if trace != nil {
				prediction := l.Predict(c, ref, probe, bit, false)
				ch.Steps = append(ch.Steps, step{c, ref, probe, round(prob), bit, display(prediction), display(l[c]), display(next[c]), display(l.Trust(c))})
				events = append(events, memoria.Event{X: c, Y: probe, Bit: ref}, memoria.Event{X: c, Y: probe, Bit: bit})
			}
			l = next
		}
		h[g+1] = handoffLesson(l)
		if mode == uniform {
			h[g+1] = m.Uniform()
		}
		if trace != nil {
			counts, err := memoria.Events(events)
			if err != nil {
				panic(err)
			}
			ch.After = h[g+1]
			ch.Pin, err = memoria.PinEvents(ch.Room, "", counts)
			if err != nil {
				panic(err)
			}
			trace[g] = ch
		}
	}
	return
}

func example() (trace [generations]chapter) {
	set := newSchool(conditions[2], 0).practice()
	train(&set, atlas, &trace)
	return
}
