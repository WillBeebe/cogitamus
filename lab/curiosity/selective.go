package curiosity

import "math"

const historyLimit = 64

type Answer struct {
	Role    string `json:"role"`
	Success bool   `json:"success"`
}

// NewSelective receives only the chosen answers for a single witness.
// Do not run the detector or spend probe turns while loading the history.
func NewSelective(_ string, history []Answer, probes bool) *Adaptive {
	a := &Adaptive{roles: make(map[string]*belief), probes: probes, window: make([]reply, 0, historyLimit)}
	for i, h := range history {
		if a.roles[h.Role] == nil {
			a.roles[h.Role] = &belief{}
		}
		a.roles[h.Role].last = i - len(history) + 1
		a.add(reply{h.Role, h.Success})
	}
	return a
}

func (a *Adaptive) remember(r reply) {
	if len(a.window) == historyLimit {
		old := a.window[0]
		c := &a.roles[old.role].count
		c.Asks--
		if old.yes {
			c.Hits--
		}
		a.window = a.window[1:]
	}
	a.window = append(a.window, r)
}

// At each check opportunity, give a neglected role an optimistic estimate.
// Only spend a probe when that changes the winning question. Two posterior
// standard deviations are a heuristic, not a calibrated probability bound.
func (a *Adaptive) selectiveChoice(options []Option, check bool) (int, bool) {
	greedy, optimistic := -1, -1
	best, upper := 0., 0.
	for i, o := range options {
		p := a.Rate(o.Role)
		bits := Bits(o)
		if p*bits > best {
			greedy, best = i, p*bits
		}
		if check {
			n, last := 0, -historyLimit
			if b := a.roles[o.Role]; b != nil {
				n, last = b.count.Asks, b.last
			}
			if a.checking > 0 || a.turns-last >= ProbeInterval {
				p = min(1., p+2*math.Sqrt(p*(1-p)/float64(n+3)))
			}
		}
		if p*bits > upper {
			optimistic, upper = i, p*bits
		}
	}
	return optimistic, optimistic != greedy
}
