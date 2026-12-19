// Package skepticism remembers only purchased disagreements by teacher.
// There is no simulator, instrument identifier, answer or reward input.
package skepticism

import (
	"errors"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	judge "github.com/WillBeebe/cogitamus/review"
)

const (
	Teachers = 8
	Rounds   = 64
	Budget   = 2
)

type Memory struct {
	Seen [Teachers]int `json:"seen"`
	Miss [Teachers]int `json:"miss"`
}

// Plan is a snapshot taken before either independent reading arrives.
type Plan struct {
	Memory
	Picks   [Budget]int `json:"picks"`
	Explore bool        `json:"explore"`
}

type Verdict struct {
	Plan
	Disagree [Budget]bool   `json:"disagree"`
	Reverse  [Teachers]bool `json:"reverse"`
}

func (m Memory) history(i int) judge.History {
	return judge.History{Checks: m.Seen[i], Conflicts: m.Miss[i]}
}

func (m Memory) Plan(mode string, round int, lessons [Teachers]u.Lesson) Plan {
	p := Plan{Memory: m}
	if round < 0 || round >= Rounds {
		panic("invalid skepticism round")
	}
	switch mode {
	case "rotate":
		p.Picks = [Budget]int{2 * round % Teachers, (2*round + 1) % Teachers}
		return p
	case "learn", "conflict", "count", "greedy":
	default:
		panic("unknown skepticism policy")
	}
	// One of every four purchases revisits a teacher in a round-robin cycle.
	p.Explore = (mode == "learn" || mode == "conflict") && round%2 == 0
	if mode == "learn" || mode == "greedy" {
		var h [Teachers]judge.History
		for i := range h {
			h[i] = m.history(i)
		}
		forced := -1
		if p.Explore {
			forced = round / 2 % Teachers
		}
		picks, err := judge.Allocate(h[:], Budget, forced)
		if err != nil {
			panic(err)
		}
		copy(p.Picks[:], picks)
		return p
	}
	// Retain the original count and raw-conflict controls.
	better := func(i, j int) bool {
		if mode == "count" {
			return lessons[i].Misses > lessons[j].Misses
		}
		a, b := m.Miss[i]+1, m.Seen[i]+3
		c, e := m.Miss[j]+1, m.Seen[j]+3
		if a*e != c*b {
			return a*e > c*b
		}
		return m.Seen[i] < m.Seen[j]
	}
	for k := range p.Picks {
		if k == 0 && p.Explore {
			p.Picks[k] = round / 2 % Teachers
			continue
		}
		best := -1
		for j := range Teachers {
			if k == 1 && p.Picks[0] == j {
				continue
			}
			if best < 0 || better(j, best) {
				best = j
			}
		}
		p.Picks[k] = best
	}
	return p
}

func Disagrees(l u.Lesson, row d.Sample) bool {
	return (l.Model.Score(row.Mass, row.Action) > 0) != (row.Bit == 1)
}

// Finish sees exactly two ordered samples. Other teachers' readings cannot
// enter today's verdict or tomorrow's history. Validate before mutation.
func (m *Memory) Finish(p Plan, lessons [Teachers]u.Lesson, checked [Budget]d.Sample) (Verdict, error) {
	bad := errors.New("invalid skepticism purchase")
	if p.Memory != *m || p.Picks[0] == p.Picks[1] {
		return Verdict{}, bad
	}
	v := Verdict{Plan: p}
	next := *m
	for i := range Teachers {
		reverse, err := m.history(i).Reverse(false, false)
		if err != nil {
			return Verdict{}, bad
		}
		v.Reverse[i] = reverse
	}
	for k, j := range p.Picks {
		row := checked[k]
		if j < 0 || j >= Teachers || !inv.Valid(row.Action) || row.Bit < 0 || row.Bit > 1 {
			return Verdict{}, bad
		}
		for i, mass := range row.Mass {
			if (i < 4 && (mass < 8 || mass > 24)) || (i == 4 && (mass < 1 || mass > 6)) {
				return Verdict{}, bad
			}
		}
		v.Disagree[k] = Disagrees(lessons[j], row)
		reverse, err := m.history(j).Reverse(true, v.Disagree[k])
		if err != nil {
			return Verdict{}, bad
		}
		v.Reverse[j] = reverse
		next.Seen[j]++
		if v.Disagree[k] {
			next.Miss[j]++
		}
	}
	*m = next
	return v, nil
}
