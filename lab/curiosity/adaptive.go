package curiosity

import "math"

// The detector sees only the relationship it chose and the resulting bit
// of feedback (usable answer or not). It never sees a change notification.
const (
	AlarmNats     = 6.0
	ProbeInterval = 16
	CheckTurns    = 8
	Retain        = 12
)

type evidence struct {
	nats float64
	age  int
}

// A one-sided likelihood-ratio CUSUM against an alternative prediction.
// Reset at zero so long stretches of good predictions do not mask a change.
func (e *evidence) add(prediction, alternative float64, yes bool) {
	if !yes {
		prediction, alternative = 1-prediction, 1-alternative
	}
	e.nats += math.Log(alternative / prediction)
	e.age++
	if e.nats <= 0 {
		*e = evidence{}
	}
}

type belief struct {
	count Count
	last  int
	tests [3]evidence
}

type reply struct {
	role string
	yes  bool
}

type Adaptive struct {
	window          []reply // non-nil only in the separate short-memory comparison
	roles           map[string]*belief
	overall         evidence
	recent          []reply
	turns, checking int
	probes          bool
	// Scope and Surprise describe the last observation, before any reset.
	Scope    string
	Surprise float64
}

func NewAdaptive(prior Model, profile string, probes bool) *Adaptive {
	a := &Adaptive{roles: make(map[string]*belief), probes: probes}
	for role, c := range prior.Counts[profile] {
		a.roles[role] = &belief{count: c}
	}
	return a
}

func (a *Adaptive) Rate(role string) float64 {
	b := a.roles[role]
	if b == nil {
		return .5
	}
	return (float64(b.count.Hits) + 1) / (float64(b.count.Asks) + 2)
}

// Selection is side-effect free. Checking uses exactly the same single
// question as ordinary exploitation. Break recency ties by expected gain.
func (a *Adaptive) Choose(options []Option) (int, bool) {
	probe := a.probes && (a.checking > 0 || (a.turns+1)%ProbeInterval == 0)
	if a.window != nil {
		return a.selectiveChoice(options, probe)
	}
	iBest, oldest, gain := -1, 0, 0.
	for i, o := range options {
		if len(o.Names) < 2 {
			continue
		}
		last := 0
		if b := a.roles[o.Role]; b != nil && probe {
			last = b.last
		}
		value := a.Rate(o.Role) * Bits(o)
		if iBest < 0 || last < oldest || (last == oldest && value > gain) {
			iBest, oldest, gain = i, last, value
		}
	}
	return iBest, probe && iBest >= 0
}

func (a *Adaptive) add(r reply) {
	if a.window != nil {
		a.remember(r)
	}
	b := a.roles[r.role]
	b.count.Asks++
	if r.yes {
		b.count.Hits++
	}
}

func (a *Adaptive) Observe(role string, success bool) bool {
	if a.roles[role] == nil {
		a.roles[role] = &belief{}
	}
	b := a.roles[role]
	a.turns++
	b.last = a.turns
	if a.checking > 0 {
		a.checking--
	}
	// Use the prediction actually available *before* seeing this answer.
	p := min(.95, max(.05, a.Rate(role)))
	a.overall.add(p, .5, success)
	a.Surprise = a.overall.nats
	for j, q := range [...]float64{.15, .5, .85} {
		b.tests[j].add(p, q, success)
		a.Surprise = max(a.Surprise, b.tests[j].nats)
	}
	a.Scope = ""
	if a.overall.nats >= AlarmNats {
		a.Scope = "witness"
	} else if a.Surprise >= AlarmNats {
		a.Scope = "role"
	}
	r := reply{role, success}
	a.recent = append(a.recent, r)
	if len(a.recent) > Retain {
		a.recent = a.recent[1:]
	}
	if a.Scope == "" {
		a.add(r)
		return false
	}

	// For a broad change retain only the recent suspect suffix. A local
	// alarm leaves evidence for other relationships untouched.
	recent := a.recent
	if a.Scope == "witness" {
		recent = recent[len(recent)-min(len(recent), a.overall.age):]
		if a.window != nil {
			a.window = a.window[:0]
		}
		for _, v := range a.roles {
			*v = belief{last: v.last}
		}
	} else {
		if a.window != nil {
			kept := a.window[:0]
			for _, obs := range a.window {
				if obs.role != role {
					kept = append(kept, obs)
				}
			}
			a.window = kept
		}
		*b = belief{last: b.last}
	}
	a.overall = evidence{}
	for _, obs := range recent {
		if a.Scope == "witness" || obs.role == role {
			a.add(obs)
		}
	}
	a.recent = nil
	if a.probes {
		a.checking = CheckTurns
	}
	return true
}
