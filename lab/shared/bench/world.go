// Command bench compares detectors on anonymous paired exposures and then
// evaluates their choices on fresh three-name disputes. No scorer feedback.
package main

import (
	"math/rand/v2"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
	s "github.com/WillBeebe/cogitamus/lab/shared"
)

const (
	budget    = 3
	blockSize = 5
)

var advertised = [s.Count]int{96, 94, 93, 91, 88, 86, 83, 81}

type set [s.Count]bool

type equipment struct {
	subset      set
	rate        int // chance of an extra flip, on top of independent private errors
	independent bool
	persistent  bool
}

func (e equipment) group() set {
	if e.independent {
		return set{}
	}
	return e.subset
}

func (g set) size() int {
	n := 0
	for _, v := range g {
		if v {
			n++
		}
	}
	return n
}

// Uniform over subsets of readers, independently of advertised ratings.
// Reset the nuisance between views except in the persistent control.
func setup(r *rand.Rand, condition string) (calibration, cases equipment) {
	subset := r.Perm(s.Count)
	var e equipment
	for _, j := range subset[:blockSize] {
		e.subset[j] = true
	}
	e.rate = 35
	switch condition {
	case "shared":
	case "independent":
		e.independent = true
	case "weak":
		e.rate = 10
	case "persistent", "refreshed":
		e.persistent = condition == "persistent"
		for i := range e.subset {
			e.subset[i] = true
		}
	case "healthy":
		e = equipment{}
	case "transfer":
		return e, equipment{}
	default:
		panic("unknown condition")
	}
	return e, e
}

// Draw all random numbers unconditionally to pair cases across conditions.
// The independent control has the same per-reader probabilities as the
// shared block, but draws a separate nuisance for each member.
func (e equipment) expose(r *rand.Rand, common int, signal s.Row) s.Row {
	for i, p := range advertised {
		nuisance, private := r.IntN(100), r.IntN(100)
		if !e.independent {
			nuisance = common
		}
		if e.subset[i] && nuisance < e.rate {
			signal[i] ^= 1
		}
		if private >= p {
			signal[i] ^= 1
		}
	}
	return signal
}

func (e equipment) panels(r *rand.Rand) []s.Pair {
	rows := make([]s.Pair, s.Samples)
	for i := range rows {
		bit := r.IntN(2)
		left, right := r.IntN(100), r.IntN(100)
		if e.persistent {
			right = left
			// Couple the unobserved fair bit to the healthy world by
			// inverting it too. It remains fair and independent of the
			// disturbance. All eight outputs now match healthy exactly.
			if left < e.rate {
				bit ^= 1
			}
		}
		var target s.Row
		for j := range target {
			target[j] = bit
		}
		rows[i] = s.Pair{e.expose(r, left, target), e.expose(r, right, target)}
	}
	return rows
}

type menu struct {
	original, rival int
	tests           [s.Count]q.Test
}

type dispute struct {
	public  menu
	truth   int
	answers s.Row // indexed by origin, not menu position
}

func (e equipment) draw(r *rand.Rand) dispute {
	var w dispute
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
	// Shuffle menu position and the 3/3/2 allocation of distinguishing
	// features so that neither detector role nor polarity predicts truth.
	order, splits := r.Perm(s.Count), r.Perm(s.Count)
	var signal s.Row
	for i, j := range order {
		test := q.Test{Origin: i + 1, Availability: 100, Accuracy: advertised[i]}
		negate := r.IntN(2) == 1
		for k := range test.Yes {
			test.Yes[k] = (names[splits[i]%3] == k) != negate
		}
		if test.Yes[w.truth] {
			signal[i] = 1
		}
		w.public.tests[j] = test
	}
	w.answers = e.expose(r, r.IntN(100), signal)
	return w
}

const factory = "advertised"

var modes = [...]string{factory, s.Single, s.Paired, s.Grouped, s.Active}

type decision struct {
	result  q.Result
	origins [budget]int
}

// Grant access to one selected observation at a time. Use the whole budget
// unless the policy has exhausted all distinct groups it can ask.
func investigate(m menu, fit s.Report, mode string, read func(int) int) decision {
	var query *q.Inquiry
	var err error
	if mode == factory {
		query, err = q.NewFixed(m.original, m.rival, m.tests[:], budget, q.Active)
	} else {
		query, err = fit.Start(m.original, m.rival, m.tests[:], budget, mode, true)
	}
	if err != nil {
		panic(err)
	}
	var d decision
	var seen set
	n := 0
	for j := query.Next(); j >= 0; j = query.Next() {
		i := m.tests[j].Origin - 1
		if seen[i] || n >= budget {
			panic("repeated or excess reading")
		}
		seen[i] = true
		d.origins[n] = i
		n++
		if err := query.Observe(read(i)); err != nil {
			panic(err)
		}
	}
	d.result = query.Result()
	if n != d.result.Spent {
		panic("inconsistent question count")
	}
	return d
}
