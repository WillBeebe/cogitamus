package main

import (
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

const (
	atlas = iota
	balanced
	random
	reset
	blind
	local
	yoked
	cold
	policies
)

var methods = [policies]struct{ id, label string }{
	{"atlas", "Atlas"}, {"balanced", "Balanced"}, {"random", "Random"}, {"reset", "Reset"},
	{"blind", "Blank planner"}, {"local", "Local"}, {"yoked", "Yoked"}, {"cold", "Cold"},
}

func round(x float64) float64 { return math.Round(x*1e9) / 1e9 }
func display(p c.Prior) c.Prior {
	for i := range p {
		p[i] = round(p[i])
	}
	return p
}

type step struct {
	memoria.Event
	Probability float64             `json:"probability"`
	Information float64             `json:"information"`
	Scores      [c.Settings]float64 `json:"scores"`
	Posterior   c.Prior             `json:"posterior"`
}

type chapter struct {
	Generation int     `json:"generation"`
	Prior      c.Prior `json:"prior"`
	After      c.Prior `json:"after"`
	Room       string  `json:"room"`
	Pin        string  `json:"pin"`
	Steps      []step  `json:"steps"`
}

type schedule [generations][c.Budget]int
type lineage [generations + 1]c.Prior

// train has no test interface. Cross-sensor state is limited to a decoded
// direction distribution. All device-specific posteriors die
// when the generation ends.
func train(f factory, policy int, plan *schedule, trace *[generations]chapter) lineage {
	var out lineage
	out[0] = c.Uniform()
	for g := range generations {
		device := f.practice(g)
		parent := out[g]
		if policy == reset {
			parent = c.Uniform()
		}
		prior := parent
		if policy == blind {
			prior = c.Uniform()
		}
		m, err := c.New(prior)
		if err != nil {
			panic(err)
		}
		rng := rand.New(rand.NewPCG(f.seed, uint64(300+g)))
		var order []int
		if policy == balanced {
			order = append(rng.Perm(9), rng.Perm(9)[:3]...)
		}
		var readings [c.Budget]memoria.Event
		for t := range c.Budget {
			var choice c.Choice
			var cell int
			switch policy {
			case atlas, blind, local, reset:
				choice = m.Plan(policy == local)
				cell = choice.Cell
			case balanced:
				cell = order[t]
			case random, cold:
				cell = rng.IntN(c.Settings)
			case yoked:
				cell = plan[g][t]
			default:
				panic("unknown policy")
			}
			if policy == atlas && plan != nil {
				plan[g][t] = cell
			}
			e := memoria.Event{X: cell / 3, Y: cell % 3, Bit: device[t][cell]}
			if err = m.Observe(e); err != nil {
				panic(err)
			}
			readings[t] = e
			if trace != nil {
				scores := choice.Scores
				for j := range scores {
					scores[j] = round(scores[j])
				}
				trace[g].Steps = append(trace[g].Steps, step{e, round(choice.Probability), round(choice.Information), scores, display(m.Direction())})
			}
		}
		counts, err := memoria.Events(readings[:])
		if err != nil {
			panic(err)
		}
		// The blank planner chooses from its own local history. A separate
		// consolidator still receives its entire batch plus the true parent.
		proposal, err := c.Consolidate(parent, counts)
		if err != nil {
			panic(err)
		}
		tokens, err := proposal.Tokens()
		if err != nil {
			panic(err)
		}
		next, err := c.Decode(tokens)
		if err != nil {
			panic(err)
		}
		if policy == cold {
			next = c.Uniform()
		}
		out[g+1] = next
		if trace != nil {
			ch := &trace[g]
			ch.Generation = g + 1
			ch.Prior = display(parent)
			ch.After = next
			ch.Room = fmt.Sprintf("curriculum-scale-v1-g%d", g+1)
			ch.Pin, err = memoria.PinEvents(ch.Room, "", counts)
			if err != nil {
				panic(err)
			}
		}
	}
	return out
}

type evaluations [worlds][policies][generations + 1]score

// Freeze every training trajectory before generating the assessment set.
// Yoked readers get a donor's choices, never its observations.
func compare(p panel) (table evaluations) {
	var all [worlds][policies]lineage
	var donors [worlds]schedule
	parallel(worlds, func(i int) {
		all[i][atlas] = train(newFactory(p, i), atlas, &donors[i], nil)
	})
	parallel(worlds, func(i int) {
		for mode := 1; mode < policies; mode++ {
			all[i][mode] = train(newFactory(p, i), mode, &donors[i^1], nil)
		}
	})
	parallel(worlds, func(i int) {
		cases := newFactory(p, i).assessments()
		for mode, h := range all[i] {
			for g, prior := range h {
				table[i][mode][g] = evaluate(prior, &cases)
			}
		}
	})
	return table
}

type interval struct {
	Gain float64 `json:"gain"`
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

func paired(diff [worlds]float64, pairedDonor bool) interval {
	n, critical := worlds, 1.97882
	if pairedDonor {
		n, critical = worlds/2, 1.99834054
		for i := range n {
			diff[i] = (diff[2*i] + diff[2*i+1]) / 2
		}
	}
	avg, ss := 0., 0.
	for i, x := range diff[:n] {
		delta := x - avg
		avg += delta / float64(i+1)
		ss += float64(delta * (x - avg))
	}
	w := critical * math.Sqrt(ss/float64(n*(n-1)))
	return interval{round(avg), round(avg - w), round(avg + w)}
}

type row struct {
	ID       string                   `json:"id"`
	Label    string                   `json:"label"`
	Brier    [generations + 1]float64 `json:"brier"`
	Accuracy [generations + 1]float64 `json:"accuracy"`
	interval
	AverageGain float64 `json:"average_gain"`
}
type result struct {
	panel
	Rows []row    `json:"rows"`
	Half interval `json:"half_budget"`
}

func summarize(p panel, v *evaluations) result {
	r := result{panel: p}
	var half [worlds]float64
	for i := range worlds {
		half[i] = v[i][balanced][generations].loss - v[i][atlas][generations/2].loss
	}
	r.Half = paired(half, false)
	for k, method := range methods {
		a := row{ID: method.id, Label: method.label}
		var diff [worlds]float64
		for g := range generations + 1 {
			for i := range worlds {
				x := v[i][k][g]
				a.Brier[g] += x.loss / worlds
				a.Accuracy[g] += float64(x.hits) / (worlds * units * 16)
				diff[i] = x.loss - v[i][atlas][g].loss
				if g > 0 {
					a.AverageGain += diff[i] / (worlds * generations)
				}
			}
			a.Brier[g] = round(a.Brier[g])
			a.Accuracy[g] = round(a.Accuracy[g])
		}
		a.interval = paired(diff, k == yoked)
		a.AverageGain = round(a.AverageGain)
		r.Rows = append(r.Rows, a)
	}
	return r
}
func study(out *json.Encoder) error {
	var trace [generations]chapter
	train(newFactory(conditions[0], 0), atlas, nil, &trace)
	var panels []result
	for _, p := range conditions {
		table := compare(p)
		panels = append(panels, summarize(p, &table))
	}
	return out.Encode(map[string]any{"generations": generations, "budget": c.Budget, "worlds": worlds, "units": units, "calibration": calibration, "panels": panels, "trace": trace})
}
