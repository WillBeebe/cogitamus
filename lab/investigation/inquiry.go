// Package investigation selects indirect observations from competing
// predictions. It never receives an outcome, the other readings, or a case ID.
package investigation

import (
	"errors"
	"math"
	"slices"

	judge "github.com/WillBeebe/cogitamus/review"
)

const (
	Active    = "active"
	Static    = "static"
	First     = "first"
	Blind     = "blind"
	Threshold = judge.Confidence
)

type Test struct {
	Origin       int     `json:"origin"`
	Yes          [3]bool `json:"yes"`
	Accuracy     int     `json:"accuracy"`
	Availability int     `json:"availability"`
}

type Result struct {
	Best    int        `json:"best"`
	Pick    int        `json:"pick"` // -1 leaves the old plan unconfirmed
	Prob    [3]float64 `json:"prob"`
	Spent   int        `json:"spent"`
	Support int        `json:"support"`
}

type Inquiry struct {
	tests       []Test
	policy      string
	budget      int
	fixed       bool
	prior, prob [3]float64
	used        []bool
	groups      []int
	spent       int
	backing     [3][3]int
	next        int
}

var errInvalid = errors.New("invalid investigation, exhausted budget or invalid reading")

// The two conflicting reports have the same weight. The remaining candidate
// stays live. No new identity can be introduced through the reading channel.
func New(original, rival int, tests []Test, budget int, policy string) (*Inquiry, error) {
	return build(original, rival, tests, budget, policy, false)
}

// NewFixed is a comparison control. Spend the full budget if possible even
// when enough support was already available for a decision.
func NewFixed(original, rival int, tests []Test, budget int, policy string) (*Inquiry, error) {
	return build(original, rival, tests, budget, policy, true)
}

// NewGrouped applies a conservative one-check limit to each inferred
// component, even when its readers make different predictions. A failed
// check spends the same allowance as a successful one.
func NewGrouped(original, rival int, tests []Test, budget int, groups []int, fixed bool) (*Inquiry, error) {
	if len(groups) != len(tests) {
		return nil, errInvalid
	}
	for i, g := range groups {
		if g <= 0 {
			return nil, errInvalid
		}
		for j := range i {
			if tests[i].Origin == tests[j].Origin && groups[j] != g {
				return nil, errInvalid
			}
		}
	}
	m, err := build(original, rival, tests, budget, Active, fixed)
	if err != nil {
		return nil, err
	}
	m.groups = slices.Clone(groups)
	return m, nil
}

func build(original, rival int, tests []Test, budget int, policy string, fixed bool) (*Inquiry, error) {
	if original < 0 || original >= 3 || rival < 0 || rival >= 3 || original == rival ||
		budget < 0 || budget > len(tests) || len(tests) == 0 {
		return nil, errInvalid
	}
	switch policy {
	case Active, Static, First, Blind:
	default:
		return nil, errInvalid
	}
	for i, t := range tests {
		if t.Origin <= 0 || t.Accuracy < 51 || t.Accuracy > 99 || t.Availability < 0 || t.Availability > 100 {
			return nil, errInvalid
		}
		for _, other := range tests[:i] {
			if t.Origin == other.Origin && other != t {
				return nil, errInvalid
			}
		}
	}
	m := &Inquiry{tests: slices.Clone(tests), used: make([]bool, len(tests)), policy: policy, budget: budget, fixed: fixed}
	m.prior = [3]float64{.1, .1, .1}
	m.prior[original], m.prior[rival] = .45, .45
	m.prob = m.prior
	m.choose()
	return m, nil
}

func entropy(p float64) float64 {
	if p <= 0 || p >= 1 {
		return 0
	}
	return -p*math.Log2(p) - (1-p)*math.Log2(1-p)
}

// Conditional on a successful reading, I(H;Y) = H(Y) - H(Y|H).
// Missingness is independent of the candidate, so silence buys no information.
func gain(t Test, p [3]float64) float64 {
	if t.Availability == 0 || t.Yes[0] == t.Yes[1] && t.Yes[1] == t.Yes[2] {
		return 0
	}
	a := float64(t.Accuracy) / 100
	var yes float64
	for h, pred := range t.Yes {
		if pred {
			yes += p[h] * a
		} else {
			yes += p[h] * (1 - a)
		}
	}
	return math.Max(0, (entropy(yes)-entropy(a))*float64(t.Availability)/100)
}

func (m *Inquiry) Gains() []float64 {
	out := make([]float64, len(m.tests))
	if m.next >= 0 {
		for i, t := range m.tests {
			if !m.used[i] {
				out[i] = gain(t, m.prob)
			}
		}
	}
	return out
}

func (m *Inquiry) Result() Result {
	r := Result{Pick: -1, Prob: m.prob, Spent: m.spent}
	for i, p := range m.prob {
		if p > m.prob[r.Best] {
			r.Best = i
		}
	}
	// At a tie for runner-up require support against both tied candidates.
	runner := -1.0
	for i, p := range m.prob {
		if i == r.Best {
			continue
		}
		n := m.backing[r.Best][i]
		if p > runner || p == runner && n < r.Support {
			runner, r.Support = p, n
		}
	}
	if judge.Supported(r.Prob[r.Best], r.Support) {
		r.Pick = r.Best
	}
	return r
}

func (m *Inquiry) Next() int { return m.next }

func (m *Inquiry) choose() {
	m.next = -1
	if m.spent >= m.budget || (!m.fixed && m.Result().Pick >= 0) {
		return
	}
	p := m.prob
	if m.policy == Static {
		p = m.prior
	}
	best := 0.0
	for i, t := range m.tests {
		if m.used[i] {
			continue
		}
		score := gain(t, p)
		if score > best+1e-12 {
			m.next, best = i, score
			if m.policy == First {
				return
			}
		}
	}
}

// Observe consumes only the reading of the selected test. A missing result
// costs a question and also closes any aliases of that same observation.
func (m *Inquiry) Observe(answer int) error {
	i := m.next
	if i < 0 || answer < -1 || answer > 1 {
		return errInvalid
	}
	test := m.tests[i]
	m.spent++
	for j, t := range m.tests {
		if j == i || (m.policy != Blind && t.Origin == test.Origin) || (m.groups != nil && m.groups[i] == m.groups[j]) {
			m.used[j] = true
		}
	}
	if answer != -1 {
		a := float64(test.Accuracy) / 100
		var total float64
		for h, pred := range test.Yes {
			if pred == (answer == 1) {
				m.prob[h] *= a
				for k, other := range test.Yes {
					if other != pred {
						m.backing[h][k]++
					}
				}
			} else {
				m.prob[h] *= 1 - a
			}
			total += m.prob[h]
		}
		for i := range m.prob {
			m.prob[i] /= total
		}
	}
	m.choose()
	return nil
}
