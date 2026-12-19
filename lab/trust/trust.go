// Package trust tracks the accuracy of original sources by relationship.
// Only verified outcomes change those estimates. Agreement alone cannot.
package trust

import (
	"errors"

	judge "github.com/WillBeebe/cogitamus/review"
)

const (
	Sources     = 5
	Topics      = 4
	Choices     = 3
	Learned     = "learned"
	NoCheck     = "no_check"
	Global      = "global"
	Uniform     = "uniform"
	Majority    = "majority"
	Blind       = "blind"
	First       = "first"
	RandomCheck = "random_check"
	Always      = "always"
)

type Claim struct {
	Speaker int `json:"speaker"`
	Origin  int `json:"origin"`
	Value   int `json:"value"`
}
type Pair [2]Claim
type Plan struct {
	Next     int  `json:"next"`
	Conflict bool `json:"conflict"`
	Echo     bool `json:"echo"`
}
type Verdict struct {
	Pick       int              `json:"pick"`
	Confidence float64          `json:"confidence"`
	Prob       [Choices]float64 `json:"prob"`
}

type counts struct{ right, total int }
type Model struct{ byTopic [Topics][Sources]counts }

var errEvidence = errors.New("invalid trust evidence or policy")

func valid(topic int, reports []Claim) bool {
	if topic < 0 || topic >= Topics || len(reports) < 1 || len(reports) > 3 {
		return false
	}
	for i, r := range reports {
		if r.Value < 0 || r.Value >= Choices || r.Speaker < 0 || r.Speaker >= Sources || r.Origin < 0 || r.Origin >= Sources {
			return false
		}
		for _, p := range reports[:i] {
			if p.Speaker == r.Speaker || p.Origin == r.Origin && p.Value != r.Value ||
				p.Origin == r.Speaker && r.Origin != r.Speaker || r.Origin == p.Speaker && p.Origin != p.Speaker {
				return false
			}
		}
	}
	return true
}

// Learn records each independent observation at most once per verified case.
func (m *Model) Learn(topic int, reports []Claim, truth int) error {
	if !valid(topic, reports) || truth < 0 || truth >= Choices {
		return errEvidence
	}
	var seen [Sources]bool
	for _, r := range reports {
		if seen[r.Origin] {
			continue
		}
		seen[r.Origin] = true
		c := &m.byTopic[topic][r.Origin]
		c.total++
		if r.Value == truth {
			c.right++
		}
	}
	return nil
}

func (m *Model) Rate(topic, source int) float64 {
	return estimate(m.byTopic[topic][source])
}

// Beta(2,1) gives an unobserved source the same weight as the uniform control.
func estimate(c counts) float64 { return float64(c.right+2) / float64(c.total+3) }

func (m *Model) rate(topic, source int, strategy string) float64 {
	switch strategy {
	case Global:
		var sum counts
		for _, row := range m.byTopic {
			sum.right += row[source].right
			sum.total += row[source].total
		}
		return estimate(sum)
	case Uniform, Majority, First:
		return estimate(counts{})
	default:
		return m.Rate(topic, source)
	}
}

func known(strategy string) bool {
	switch strategy {
	case Learned, NoCheck, Global, Uniform, Majority, Blind, First, RandomCheck, Always:
		return true
	}
	return false
}

// Decide has no access to unasked answers, truth, or the simulator's actual
// dependencies. Origins is a declared directory of source IDs for this case.
func (m *Model) Decide(topic int, origins [Sources]int, initial Pair, strategy string) (Plan, error) {
	if !known(strategy) || !valid(topic, initial[:]) {
		return Plan{}, errEvidence
	}
	for _, id := range origins {
		if id < 0 || id >= Sources || origins[id] != id {
			return Plan{}, errEvidence
		}
	}
	var used [Sources]bool
	blind := strategy == Blind || strategy == Majority
	for _, r := range initial {
		if origins[r.Speaker] != r.Origin {
			return Plan{}, errEvidence
		}
		used[r.Speaker] = true
		if !blind {
			used[r.Origin] = true
		}
	}
	p := Plan{Next: -1, Conflict: initial[0].Value != initial[1].Value, Echo: initial[0].Origin == initial[1].Origin}
	if strategy == First || strategy == NoCheck || strategy != Always && !judge.ShouldConsult(p.Conflict, !blind && p.Echo) {
		return p, nil
	}
	best := -1.0
	for i, origin := range origins {
		// Ask a direct source, never a known relay of an existing report.
		if used[i] || (!blind && origin != i) {
			continue
		}
		score := m.rate(topic, i, strategy)
		if strategy == RandomCheck {
			score = 0
		}
		if score > best {
			best, p.Next = score, i
		}
	}
	return p, nil
}

// Resolve uses a uniform prior on names. Independent sources are assumed
// equally likely to give either of the two wrong names when mistaken.
func (m *Model) Resolve(topic int, reports []Claim, strategy string) (Verdict, error) {
	if !known(strategy) || !valid(topic, reports) {
		return Verdict{}, errEvidence
	}
	if strategy == First {
		reports = reports[:1]
	}
	v := Verdict{Pick: reports[0].Value, Prob: [Choices]float64{1, 1, 1}}
	var seen [Sources]bool
	for _, r := range reports {
		id := r.Origin
		if strategy == Blind || strategy == Majority {
			id = r.Speaker
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		rate := m.rate(topic, id, strategy)
		for n := range v.Prob {
			if n == r.Value {
				v.Prob[n] *= rate
			} else {
				v.Prob[n] *= (1 - rate) / (Choices - 1)
			}
		}
	}
	var total float64
	for i, weight := range v.Prob {
		total += weight
		if weight > v.Prob[v.Pick] {
			v.Pick = i
		}
	}
	for i := range v.Prob {
		v.Prob[i] /= total
	}
	v.Confidence = v.Prob[v.Pick]
	return v, nil
}
