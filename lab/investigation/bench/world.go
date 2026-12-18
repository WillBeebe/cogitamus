// Package main evaluates fresh simulated cases. Only this program knows
// the hidden name or generates readings. Each policy gets the same menu and
// access to a single selected reading at a time.
package main

import (
	"math/rand/v2"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

const (
	probes = 9
	menu   = probes + 1 + 2
)

type board struct {
	original, rival int
	tests           [menu]q.Test
}

type world struct {
	public  board
	answers [menu]int
	truth   int
}

// All scenarios consume identical draws in the same order. The three names
// have identical marginal distributions and the order of rows in the menu is
// independent of both target and reliability.
func draw(r *rand.Rand, condition string) world {
	var w world
	names := r.Perm(3)
	w.public.original, w.public.rival = names[0], names[1]
	switch n := r.IntN(100); {
	case n < 45:
		w.truth = names[0]
	case n < 90:
		w.truth = names[1]
	default:
		w.truth = names[2]
	}
	layout := r.Perm(menu)
	groups := r.Perm(probes)
	shared := [3]int{r.IntN(100), r.IntN(100), r.IntN(100)}
	// Three distinct origins per binary split, each with its own polarity,
	// noise and availability. A tenth sensor makes a constant prediction.
	for i, pos := range layout[:probes+1] {
		flip := r.IntN(2) == 1
		test := q.Test{Origin: i + 1, Accuracy: 72 + r.IntN(24), Availability: 80 + r.IntN(21)}
		noise, missing := r.IntN(100), r.IntN(100)
		accuracy := test.Accuracy
		split := -1
		if i < probes {
			split = groups[i] % 3
			switch condition {
			case "mixed":
			case "ambiguous":
				// Both named candidates always predict the same outcome.
				split = names[2]
			case "correlated":
				// A hidden disturbance correlates errors within a split,
				// retaining each sensor's stated marginal reliability.
				noise = shared[split]
			case "degraded":
				accuracy = 60
			default:
				panic("unknown condition")
			}
		}
		for k := range test.Yes {
			test.Yes[k] = (k == split) != flip
		}
		answer := 0
		if missing >= test.Availability {
			answer = -1
		} else if test.Yes[w.truth] != (noise >= accuracy) {
			answer = 1
		}
		w.public.tests[pos], w.answers[pos] = test, answer
	}
	// Two aliases copy the exact readings of two random origins. A policy
	// that treats aliases as fresh sensors may double count their evidence.
	copies := r.Perm(probes)
	for j, pos := range layout[probes+1:] {
		src := layout[copies[j]]
		w.public.tests[pos], w.answers[pos] = w.public.tests[src], w.answers[src]
	}
	return w
}

type decision struct {
	pick    int // -1 means unresolved. The previous plan stays in force.
	spent   int
	queries [maxBudget]int
}

func investigate(b board, read func(int) int, policy string, budget int) decision {
	start := q.New
	switch policy {
	case "original":
		return decision{pick: b.original}
	case "rival":
		return decision{pick: b.rival}
	case "active_fixed":
		start, policy = q.NewFixed, q.Active
	case "static_fixed":
		start, policy = q.NewFixed, q.Static
	}
	m, err := start(b.original, b.rival, b.tests[:], budget, policy)
	if err != nil {
		panic(err)
	}
	var d decision
	var seen [menu]bool
	for index := m.Next(); index != -1; index = m.Next() {
		if index < 0 || index >= len(seen) || seen[index] || d.spent >= budget {
			panic("invalid, repeated or over-budget test")
		}
		seen[index] = true
		d.queries[d.spent] = index
		d.spent++
		if err := m.Observe(read(index)); err != nil {
			panic(err)
		}
	}
	result := m.Result()
	if result.Spent != d.spent || result.Pick < -1 || result.Pick > 2 {
		panic("invalid decision or reading count")
	}
	d.pick = result.Pick
	return d
}
