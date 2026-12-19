package curriculum

import (
	"errors"
	"math"

	"github.com/WillBeebe/cogitamus/base/decision"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

const (
	Budget   = 12
	Settings = 9
	variants = 6 // two polarities times three offsets
)

// Likelihood tabulates the learner's assumed response probabilities at
// one pair of dial values. It contains no readings or hidden sensor state.
type Likelihood [Directions][variants]float64

func entropy(p float64) float64 {
	if p <= 0 || p >= 1 {
		return 0
	}
	return -p*math.Log2(p) - (1-p)*math.Log2(1-p)
}

func Dials(x, y float64) (l Likelihood) {
	for j := range l {
		angle := math.Pi * float64(j) / Directions
		z := x*math.Cos(angle) + y*math.Sin(angle)
		for k := range l[j] {
			signal := float64(2*(k/3)-1)*z + .45*float64(k%3-1)
			// Fix the response table at a common precision across architectures.
			l[j][k] = math.Round((.05+.90/(1+math.Exp(-5*signal)))*1e12) / 1e12
		}
	}
	return l
}

var board, noise [Settings]Likelihood

func init() {
	for cell := range Settings {
		board[cell] = Dials(float64(cell/3-1), float64(cell%3-1))
		for j, row := range board[cell] {
			for k, p := range row {
				noise[cell][j][k] = entropy(p)
			}
		}
	}
}

// Mind models one new instrument. Only Direction can pass to a successor.
type Mind struct {
	weights Likelihood
	spent   int
}

func New(p Prior) (*Mind, error) {
	if _, err := p.apportion(); err != nil {
		return nil, err
	}
	m := new(Mind)
	for j, w := range p {
		for k := range variants {
			m.weights[j][k] = w / variants
		}
	}
	return m, nil
}

func (m *Mind) Direction() (p Prior) {
	for j, row := range m.weights {
		for _, w := range row {
			p[j] += w
		}
	}
	return p
}

func (m *Mind) Forecast(l *Likelihood) float64 {
	p := 0.
	for j, row := range m.weights {
		for k, w := range row {
			p += float64(w * l[j][k])
		}
	}
	return p
}

type Choice struct {
	Cell        int
	Probability float64
	Information float64
	Scores      [Settings]float64
}

// Plan computes mutual information with the shared direction by integrating
// out the six local states within each direction. Joint information instead
// conditions on direction AND local state. Neither requires a trial reading.
// The Fari comparator uses joint information as its secondary key here.
func (m *Mind) Plan(local bool) Choice {
	best := Choice{Cell: -1}
	if m.spent >= Budget {
		return best
	}
	prior := m.Direction()
	var hi, secondary uint64
	for i := range Settings {
		p, conditional, joint := 0., 0., 0.
		for j, mass := range prior {
			if mass == 0 {
				continue
			}
			subtotal := 0.
			for k, w := range m.weights[j] {
				subtotal += float64(w * board[i][j][k])
				joint += float64(w * noise[i][j][k])
			}
			p += subtotal
			conditional += float64(mass * entropy(subtotal/mass))
		}
		h := entropy(p)
		family, all := max(0., h-conditional), max(0., h-joint)
		a, b := uint64(math.Round(family*ppm)), uint64(math.Round(all*ppm))
		if local {
			a, b = b, 0
		}
		best.Scores[i] = family
		if best.Cell < 0 || decision.Prefer(a, hi, b, secondary) {
			hi, secondary = a, b
			best.Cell, best.Probability, best.Information = i, p, family
		}
	}
	return best
}

// Observe admits one paid bit. All hypotheses have positive likelihood.
func (m *Mind) Observe(e memoria.Event) error {
	if m.spent >= Budget || uint(e.X) > 2 || uint(e.Y) > 2 || uint(e.Bit) > 1 {
		return errors.New("curriculum: invalid or over-budget observation")
	}
	l := &board[3*e.X+e.Y]
	norm := 0.
	for j := range m.weights {
		for k, w := range m.weights[j] {
			p := l[j][k]
			if e.Bit == 0 {
				p = 1 - p
			}
			q := float64(w * p)
			norm += q
			m.weights[j][k] = q
		}
	}
	for j := range m.weights {
		for k := range m.weights[j] {
			m.weights[j][k] /= norm
		}
	}
	m.spent++
	return nil
}

// Consolidate replays a complete Memoria room in canonical order. The order
// of purchases affects which settings were chosen. Once measured, the counts
// at each setting suffice for learning under this fixed-sensor likelihood.
func Consolidate(p Prior, counts memoria.Counts) (Prior, error) {
	m, err := New(p)
	if err != nil {
		return Prior{}, err
	}
	for i, n := range counts {
		if n < 0 || n > Budget-m.spent || (i%3 == 2 && n > 0) {
			return Prior{}, errors.New("curriculum: incompatible observation counts")
		}
		for range n {
			if err = m.Observe(memoria.Event{X: i / 9, Y: i / 3 % 3, Bit: i % 3}); err != nil {
				return Prior{}, err
			}
		}
	}
	if m.spent != Budget {
		return Prior{}, errors.New("curriculum: incomplete room")
	}
	return m.Direction().Quantized(), nil
}
