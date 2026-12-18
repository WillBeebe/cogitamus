package main

import (
	"maps"
	"slices"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

const (
	streamSeeds = 128
	minBefore   = 128
	maxBefore   = 256
	after       = 256
	window      = 64
)

// Role order is brother, cousin, teammate, colleague. Only the simulator
// and the rate oracle see a schedule. The learner receives no switch cue.
var schedules = map[string]map[string][plans]float64{
	"stable":             rates,
	"swap":               {"cedar": rates["birch"], "birch": rates["cedar"]},
	"permutation":        {"cedar": {.34, .90, .66, .10}, "birch": {.10, .66, .90, .34}},
	"silent_improvement": {"cedar": {.90, .66, .34, .90}, "birch": {.90, .34, .66, .90}},
}

type listener interface {
	Choose([]c.Option) (int, bool)
	Observe(string, bool) bool
}

type observation struct {
	role string
	hit  bool
}

type baseline struct {
	model   c.Model
	profile string
	frozen  bool
	recent  []observation
	cursor  int
}

func (b *baseline) Choose(options []c.Option) (int, bool) {
	return b.model.Choose(b.profile, options), false
}

func (b *baseline) Observe(role string, hit bool) bool {
	if b.frozen {
		return false
	}
	if b.recent != nil {
		old := b.recent[b.cursor]
		if old.role != "" {
			counts := b.model.Counts[b.profile]
			count := counts[old.role]
			count.Asks--
			if old.hit {
				count.Hits--
			}
			counts[old.role] = count
		}
		b.recent[b.cursor] = observation{role, hit}
		b.cursor = (b.cursor + 1) % len(b.recent)
	}
	b.model.Observe(b.profile, role, hit)
	return false
}

type oracleRates [plans]float64

func (r *oracleRates) Choose(options []c.Option) (int, bool) {
	pick := maximize(func(_ string, o c.Option) float64 {
		return r[slices.Index(roles[:], o.Role)] * c.Bits(o)
	})
	return pick("", options), false
}

func (*oracleRates) Observe(string, bool) bool { return false }

type witnessTrial struct {
	profile string
	prior   c.Model
	history []observation
	before  int
	turns   []world
}

func newWitnessTrial(seed uint64) witnessTrial {
	t := witnessTrial{profile: "cedar"}
	if seed%2 == 0 {
		t.profile = "birch"
	}
	g, choices := newGenerator(training, seed, 0), stream(seed, 3)
	var trained models
	for range checkpoints[len(checkpoints)-1] {
		w := g.next()
		i := trained.train(&w, usual, choices)
		if w.profile == t.profile {
			t.history = append(t.history, observation{w.options[i].Role, w.answer(i, usual) != ""})
		}
	}
	t.prior = trained.personal
	// Independent streams for options, targets, reply draws, and delay.
	g = newGenerator(holdout, seed, 8)
	t.before = minBefore + stream(seed, 11).IntN(maxBefore-minBefore+1)
	t.turns = make([]world, t.before+after)
	for i := range t.turns {
		w := g.next()
		w.profile = t.profile
		t.turns[i] = w
	}
	return t
}

func (t *witnessTrial) listeners() map[string]listener {
	// Model is a map of maps. Give each listener an independent copy.
	copyPrior := func() c.Model {
		m := c.Model{Counts: maps.Clone(t.prior.Counts)}
		for k, counts := range m.Counts {
			m.Counts[k] = maps.Clone(counts)
		}
		return m
	}
	rolling := &baseline{profile: t.profile, recent: make([]observation, window)}
	for _, o := range t.history[len(t.history)-window:] {
		rolling.Observe(o.role, o.hit)
	}
	return map[string]listener{
		"frozen":     &baseline{profile: t.profile, model: copyPrior(), frozen: true},
		"cumulative": &baseline{profile: t.profile, model: copyPrior()},
		"rolling":    rolling,
		"adaptive":   c.NewAdaptive(copyPrior(), t.profile, true),
		"no_probe":   c.NewAdaptive(copyPrior(), t.profile, false),
	}
}

type streamResult struct {
	reward                                phases
	turns, probes, alarms, preAlarms, lag int
	roleAlarms, witnessAlarms             int
}

// A nonanswer is empty. Every policy gets the same precommitted potential
// replies and pays for exactly one question, including on a probe turn.
func replies(w *world, probabilities [plans]float64) [plans]string {
	var answers [plans]string
	for i, o := range w.options {
		if w.draw[i] < probabilities[slices.Index(roles[:], o.Role)] {
			answers[i] = o.Names[w.target[i]]
		}
	}
	return answers
}

func (s *streamResult) turn(p listener, q prompt, answers [plans]string, before int) {
	i, probe := p.Choose(q.options[:])
	hit := answers[i] != ""
	alarm := p.Observe(q.options[i].Role, hit)
	s.turns++
	lag := s.turns - before
	if probe {
		s.probes++
	}
	if alarm {
		s.alarms++
		if a, ok := p.(*c.Adaptive); ok {
			switch a.Scope {
			case "role":
				s.roleAlarms++
			case "witness":
				s.witnessAlarms++
			}
		}
		if lag <= 0 {
			s.preAlarms++
		} else if s.lag == 0 {
			s.lag = lag
		}
	}
	if !hit {
		return
	}
	b := c.Bits(q.options[i])
	if lag <= 0 {
		s.reward[pre] += b / float64(before)
		return
	}
	s.reward[post] += b / after
	if lag <= 32 {
		s.reward[first32] += b / 32
	}
	if lag > after-64 {
		s.reward[last64] += b / 64
	}
}

func (t *witnessTrial) evaluate(changed [plans]float64) map[string]*streamResult {
	players := t.listeners()
	oracle := oracleRates(rates[t.profile])
	players["oracle"] = &oracle
	results := map[string]*streamResult{}
	for name := range players {
		results[name] = &streamResult{}
	}
	for i := range t.turns {
		if i == t.before {
			oracle = changed
		}
		w := &t.turns[i]
		answers := replies(w, oracle)
		for name, p := range players {
			results[name].turn(p, w.prompt, answers, t.before)
		}
	}
	return results
}
