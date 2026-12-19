// Package main simulates a stream of disputes and an independent calibration
// target between consecutive disputes. Only this harness knows the answer.
package main

import (
	"math/rand/v2"

	c "github.com/WillBeebe/cogitamus/lab/calibration"
	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

const (
	budget      = 3
	menu        = c.Count + 1
	sharedError = 40
)

type rates = [c.Count]int

var advertised = rates{95, 90, 90, 85, 80, 80}

// Private error draws are independent. In one stress test an additional
// disturbance flips all channels on 40% of targets independently per target.
type equipment struct {
	private rates
	shared  bool
}

func intervention(condition string, duringFailure bool) equipment {
	e := equipment{private: advertised}
	if duringFailure {
		switch condition {
		case "healthy":
		case "drift":
			e.private = rates{55, 55, 55, 85, 80, 80}
		case "degraded":
			e.private = rates{60, 60, 60, 60, 60, 60}
		case "shared":
			e.shared = true
		default:
			panic("unknown condition")
		}
	}
	return e
}

func (e equipment) actual() rates {
	a := e.private
	if e.shared {
		for j, p := range a {
			a[j] = ((100-sharedError)*p + sharedError*(100-p)) / 100
		}
	}
	return a
}

type survey struct {
	original, rival int
	tests           [menu]q.Test
}

type trial struct {
	public   survey
	truth    int
	readings [menu]int
	row      c.Row
}

// Calls to the random generator are independent of the intervention. Every
// policy sees the same menu. A hidden identity and all potential responses
// are fixed before asking questions. No target labels go into the tracker.
func draw(r *rand.Rand, e equipment) trial {
	var w trial
	names := r.Perm(3)
	w.public.original, w.public.rival = names[0], names[1]
	switch x := r.IntN(100); {
	case x < 45:
		w.truth = names[0]
	case x < 90:
		w.truth = names[1]
	default:
		w.truth = names[2]
	}

	// A common inversion of all six readings is indistinguishable from
	// inverting the secret calibration bit. Couple the two possible worlds
	// by drawing the post-inversion bit directly. It is fair in both and
	// produces byte-identical histories for healthy and shared.
	bit := r.IntN(2)
	inverted := r.IntN(100) < sharedError && e.shared
	layout, groups := r.Perm(menu), r.Perm(c.Count)
	for i, p := range e.private {
		j := layout[i]
		test := q.Test{Origin: i + 1, Availability: 100, Accuracy: advertised[i]}
		flip := r.IntN(2) == 1
		for k := range test.Yes {
			test.Yes[k] = (groups[i]%3 == k) != flip
		}
		w.public.tests[j] = test
		if (test.Yes[w.truth] != inverted) != (r.IntN(100) >= p) {
			w.readings[j] = 1
		}
		w.row[i] = bit
		if r.IntN(100) >= p {
			w.row[i] ^= 1
		}
	}
	src, dst := layout[r.IntN(c.Count)], layout[c.Count]
	w.public.tests[dst], w.readings[dst] = w.public.tests[src], w.readings[src]
	return w
}

type decision struct {
	result  q.Result
	origins [budget]int
}

// Reuse the existing inquiry unchanged. Only the accuracy attached to each
// origin varies across policies. The callback grants one selected reading.
func investigate(s survey, ratings rates, read func(int) int) decision {
	for i, t := range s.tests {
		s.tests[i].Accuracy = ratings[t.Origin-1]
	}
	m, err := q.NewFixed(s.original, s.rival, s.tests[:], budget, q.Active)
	if err != nil {
		panic(err)
	}
	var d decision
	var used [c.Count]bool
	for j := range budget {
		i := m.Next()
		if i < 0 || used[s.tests[i].Origin-1] {
			panic("missing question or reused origin")
		}
		d.origins[j] = s.tests[i].Origin
		used[d.origins[j]-1] = true
		if err = m.Observe(read(i)); err != nil {
			panic(err)
		}
	}
	d.result = m.Result()
	if d.result.Spent != budget || m.Next() != -1 {
		panic("mismatched question budget")
	}
	return d
}
