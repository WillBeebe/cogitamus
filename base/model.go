// Package base learns how predictive a source's recent behavior is.
// A Mind only sees the options and the observations it buys. The adapters
// define the bit (scale disagreement or usable answer) and its utility.
package base

import (
	"errors"
	"math"

	"github.com/WillBeebe/cogitamus/base/decision"
	"github.com/WillBeebe/cogitamus/base/memoria"
	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

const unit = 1_000_000
const stride = 4

// Model has a symmetric high and low state. Contrast is the difference
// in their emission probabilities. Persistence is the correlation of the
// hidden state over four steps. Values on the wire are in millionths.
type Model struct {
	Contrast    float64 `json:"contrast"`
	Persistence float64 `json:"persistence"`
}

func rounded(x float64) float64 { return math.Round(x*unit) / unit }

// Fit estimates two moments from overlapping triples in the Memoria bank.
// With bits recoded as +/-1, E[x(t)x(t+k)] = contrast² * persistence^k
// for a symmetric two-state Markov source sampled every fourth turn.
// Project out-of-range estimates and abstain from learning negative
// persistence. This approximation does not assume actual sources are Markov.
func Fit(counts memoria.Counts) Model {
	n, near, far := 0, 0, 0
	for i, k := range counts {
		a, b, d := 2*(i/9)-1, 2*((i/3)%3)-1, 2*(i%3)-1
		n += k
		near += k * (a*b + b*d)
		far += k * a * d
	}
	if n == 0 || near <= 0 || far <= 0 {
		return Model{}
	}
	r := min(1., 2*float64(far)/float64(near))
	s := math.Sqrt(float64(near) / (2 * float64(n) * r))
	// Keep both outcomes possible even after a perfectly consistent block.
	return Model{rounded(min(.999, s)), rounded(r)}
}

// Tokens version 1 defines the bit convention and a four-turn time unit.
// Each field uses two base-1001 limbs with a +1 offset for Fari.
func (m Model) Tokens() []uint16 {
	t := []uint16{529, 1, stride}
	for _, x := range []float64{m.Contrast, m.Persistence} {
		u := int(math.Round(x * unit))
		t = append(t, uint16(1+u/1001), uint16(1+u%1001))
	}
	return t
}
func Decode(t []uint16) (Model, error) {
	bad := errors.New("base: incompatible Fari memory lesson")
	if len(t) != 7 || t[0] != 529 || t[1] != 1 || t[2] != stride {
		return Model{}, bad
	}
	var x [2]float64
	for i := range x {
		a, b := int(t[3+2*i])-1, int(t[4+2*i])-1
		if a < 0 || b < 0 || b >= 1001 || a*1001+b > unit {
			return Model{}, bad
		}
		x[i] = float64(a*1001+b) / unit
	}
	if x[0] > .999 {
		return Model{}, bad
	}
	return Model{x[0], x[1]}, nil
}

type belief struct {
	balance int
	mean    float64
	last    int
}
type Mind struct {
	mix   *mixture
	model Model
	state map[string]belief
	// Decay per elapsed turn. New sources start at equal odds.
	decay float64
}

func (m Model) New() *Mind {
	return &Mind{model: m, state: make(map[string]belief), decay: math.Sqrt(math.Sqrt(m.Persistence))}
}
func (m *Mind) prior(id string, turn int) float64 {
	b := m.state[id]
	if b.last == 0 {
		return 0
	}
	return b.mean * math.Pow(m.decay, float64(turn-b.last))
}

// Forecast is read-only. The caller must supply a positive chronological turn.
func (m *Mind) Forecast(id string, turn int) float64 {
	inherited := rounded((1 + m.model.Contrast*m.prior(id, turn)) / 2)
	if m.mix != nil {
		return m.mix.average(id, inherited)
	}
	return inherited
}

// Observe updates a single recipient's posterior. Missing readings
// contribute elapsed time alone. A source can supply one bit per turn.
func (m *Mind) Observe(id string, turn int, hit bool) error {
	if id == "" || turn <= m.state[id].last {
		return errors.New("base: invalid source or repeated observation")
	}
	x := m.prior(id, turn)
	if m.mix != nil {
		if err := m.mix.update(id, turn, hit, rounded((1+m.model.Contrast*x)/2)); err != nil {
			return err
		}
	}
	y := m.model.Contrast
	if !hit {
		y = -y
	}
	next := belief{mean: (x + y) / (1 + x*y), last: turn}
	// A fixed state has additive log odds. Accumulating a rounded
	// posterior instead would make long runs of successes irreversible.
	if m.model.Persistence == 1 {
		next.balance = m.state[id].balance
		if hit {
			next.balance++
		} else {
			next.balance--
		}
		next.mean = math.Tanh(float64(next.balance) * math.Atanh(m.model.Contrast))
	}
	m.state[id] = next
	return nil
}

// Prefer uses a Fari rule for both domains. Expected payoffs are compared
// at microbit precision. Deterministic ties favor the less recent source.
func Prefer(value, best float64, age, other int) bool {
	return decision.Prefer(uint64(math.Round(value*unit)), uint64(math.Round(best*unit)), uint64(age), uint64(other))
}

// Ask picks one role. A usable name resolves one uniform candidate set.
func (m *Mind) Ask(options []c.Option, turn int) int {
	pick, old, best := -1, 0, 0.
	for i, v := range options {
		if len(v.Names) < 2 || v.Role == "" {
			continue
		}
		score, age := m.Forecast(v.Role, turn)*c.Bits(v), turn-m.state[v.Role].last
		if pick < 0 || Prefer(score, best, age, old) {
			pick, best, old = i, score, age
		}
	}
	return pick
}

// Checks revisits teachers with high decision risk. Reserve one slot on
// odd rounds for a rotating check as in the original skepticism study.
func (m *Mind) Checks(ids []string, turn, budget int) []int {
	if budget < 1 || budget > len(ids) || turn < 1 {
		return nil
	}
	for i, id := range ids {
		if id == "" {
			return nil
		}
		for _, other := range ids[:i] {
			if other == id {
				return nil
			}
		}
	}
	picked := make([]bool, len(ids))
	out := make([]int, 0, budget)
	if turn%2 == 1 {
		j := (turn / 2) % len(ids)
		out = append(out, j)
		picked[j] = true
	}
	for len(out) < budget {
		pick, old, best := -1, 0, 0.
		for i, id := range ids {
			if picked[i] {
				continue
			}
			p := m.Forecast(id, turn)
			score, age := min(p, 1-p), turn-m.state[id].last
			if pick < 0 || Prefer(score, best, age, old) {
				pick, best, old = i, score, age
			}
		}
		out = append(out, pick)
		picked[pick] = true
	}
	return out
}
