package verification

import (
	"errors"

	judge "github.com/WillBeebe/cogitamus/review"
)

// A paid reply is for one station and one source. In an audit the two
// purchases address the same station, using the entire shift's allowance.
type Order struct {
	Station int    `json:"station"`
	Source  string `json:"source"`
}

type Check struct {
	Order
	Family  int `json:"family"`
	Default int `json:"default"`
	Answer  int `json:"answer"`
}

type Signal struct {
	Streak      int  `json:"streak"`
	Conflicts   int  `json:"conflicts"`
	Quarantined bool `json:"quarantined"`
}

type SchedulePlan struct {
	Signal
	Prior  [Stations]float64 `json:"prior"`
	Orders [2]Order          `json:"orders"`
	Paired bool              `json:"paired"`
}

type Verdict struct {
	SchedulePlan
	Paid      [2]Check          `json:"paid"`
	Posterior [Stations]float64 `json:"posterior"`
	Alternate [Stations]bool    `json:"alternate"`
	After     Signal            `json:"after"`
}

const (
	primary = "primary"
	third   = "third"
)

var errSchedule = errors.New("invalid verification schedule or evidence")

type monitor struct {
	Signal
	window [3]int
	bouts  int
	ratio  float64
}

// Count primary agreements in purchase order. A primary dissent ends the
// streak, including any evidence collected by pairing within it. A switch
// is latched at the end of a shift. It never authorizes an extra purchase.
func (m *monitor) observe(row [2]Check, mode string) {
	if m.Quarantined {
		return
	}
	paired := row[0].Station == row[1].Station
	if mode == "guarded" && paired && m.ratio == 0 {
		m.bouts++
		m.ratio = 1
	}
	for _, r := range row {
		if r.Source == primary {
			if r.Answer != r.Default {
				*m = monitor{bouts: m.bouts}
			} else {
				m.Streak++
			}
		}
	}
	if paired && m.Streak > 0 {
		x := 0
		if row[1].Answer != row[0].Default {
			x = 1
		}
		// Under independent errors, the event (primary matches, third
		// dissents) has probability .9*.2 or .1*.8, at most .18.
		// Compare to a .75 alternative only on precommitted pairs.
		// Resetting on primary dissent abandons the current test.
		if mode == "guarded" {
			if x == 1 {
				m.ratio *= .75 / .18
			} else {
				m.ratio *= .25 / .82
			}
			// Bout j receives 0.05/(j*(j+1)) of false alarm risk.
			m.Quarantined = m.ratio >= 20*float64(m.bouts*(m.bouts+1))
		}
		m.Conflicts += x - m.window[0]
		m.window = [3]int{m.window[1], m.window[2], x}
	}
	if mode != "guarded" {
		m.Quarantined = mode == "streak" && judge.Pair(m.Streak) || mode == "audit" && judge.Quarantine(m.Streak, m.Conflicts)
	}
}

func (m monitor) sources(mode string) [2]string {
	switch {
	case m.Quarantined || mode == third:
		return [2]string{third, third}
	case mode == "split" || (mode == "audit" || mode == "guarded") && judge.Pair(m.Streak):
		return [2]string{primary, third}
	default:
		return [2]string{primary, primary}
	}
}

type counts struct{ num, den int }

// One count on either side at the primary's nominal reliability. For
// error e, P(dissent) = e + (1-2e) P(alternate). Accumulate in tenths.
func (c *counts) add(r Check) {
	e := 1
	if r.Source == third {
		e = 2
	}
	c.den += 10 - 2*e
	c.num -= e
	if r.Answer != r.Default {
		c.num += 10
	}
}

func (c counts) prior() float64 {
	// A finite archive cannot rule out either side entirely.
	return max(.05, min(.95, float64(8+c.num)/float64(16+c.den)))
}

func schedule(past [][2]Check, b Batch, mode string) (SchedulePlan, monitor, error) {
	var m monitor
	var p SchedulePlan
	if len(past) > 256 {
		return p, m, errSchedule
	}
	switch mode {
	case primary, third, "split", "streak", "audit", "guarded":
	default:
		return p, m, errSchedule
	}
	for _, row := range past {
		src := m.sources(mode)
		paired := mode != "split" && src == [2]string{primary, third}
		a, c := row[0], row[1]
		if paired != (a.Station == c.Station) || paired && (a.Family != c.Family || a.Default != c.Default) {
			return p, m, errSchedule
		}
		for k, r := range row {
			if r.Source != src[k] || r.Station < 0 || r.Station >= Stations || r.Family < 0 || r.Family >= Families || !bit(r.Default) || !bit(r.Answer) {
				return p, m, errSchedule
			}
		}
		m.observe(row, mode)
	}
	p.Signal = m.Signal
	src := m.sources(mode)
	p.Paired = mode != "split" && src == [2]string{primary, third}
	// Set aside the suspect run of primary matches during diagnosis and
	// after a switch. If suspicion clears, those receipts count again.
	skip := 0
	if p.Paired || m.Quarantined {
		skip = m.Streak
	}
	var f [Families]counts
	for i := len(past) - 1; i >= 0; i-- {
		for j := 1; j >= 0; j-- {
			r := past[i][j]
			if r.Source == primary && skip > 0 {
				skip--
				continue
			}
			f[r.Family].add(r)
		}
	}
	// Common coverage control: take the two busiest stations. A paired
	// probe instead tests where agreement would be most surprising.
	first, second := -1, -1
	for i, s := range b {
		if s.Family < 0 || s.Family >= Families || !bit(s.Default) || s.Load < 1 || s.Load > 1000 {
			return p, m, errSchedule
		}
		p.Prior[i] = f[s.Family].prior()
		if first < 0 || s.Load > b[first].Load {
			second, first = first, i
		} else if second < 0 || s.Load > b[second].Load {
			second = i
		}
	}
	if p.Paired {
		first = 0
		for i, x := range p.Prior {
			if x > p.Prior[first] || x == p.Prior[first] && b[i].Load > b[first].Load {
				first = i
			}
		}
		second = first
	}
	p.Orders = [2]Order{{first, src[0]}, {second, src[1]}}
	return p, m, nil
}

// Schedule has no input for the current answers or for the true setting.
func Schedule(past [][2]Check, b Batch, mode string) (SchedulePlan, error) {
	p, _, err := schedule(past, b, mode)
	return p, err
}

// Resolve accepts exactly the two purchased bits, in the precommitted
// order. A suspect primary match in a pair gets no vote. A dissent from
// the primary resets suspicion and both independent odds factors apply.
func Resolve(past [][2]Check, b Batch, mode string, replies [2]int) (Verdict, error) {
	p, m, err := schedule(past, b, mode)
	if err != nil {
		return Verdict{}, err
	}
	out := Verdict{SchedulePlan: p, Posterior: p.Prior}
	for i, o := range p.Orders {
		s := b[o.Station]
		if !bit(replies[i]) {
			return Verdict{}, errSchedule
		}
		out.Paid[i] = Check{o, s.Family, s.Default, replies[i]}
		if p.Paired && i == 0 && replies[i] == s.Default {
			continue
		}
		odds := 9.
		if o.Source == third {
			odds = 4
		}
		a := out.Posterior[o.Station]
		z := 1 - a
		if replies[i] == s.Default {
			z *= odds
		} else {
			a *= odds
		}
		out.Posterior[o.Station] = a / (a + z)
	}
	for i, x := range out.Posterior {
		// Tie stays with the original, including floating-point roundoff.
		out.Alternate[i] = x > .5+1e-12
	}
	m.observe(out.Paid, mode)
	out.After = m.Signal
	return out, nil
}
