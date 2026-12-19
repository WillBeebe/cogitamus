// Package discovery learns a binary instrument response and designs a
// two-reading experiment. Only the simulator and scorer know the device.
package discovery

import (
	"errors"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

// Sample is one calibration with known standards. No parcel claim, test
// inventory, location label or instrument identity enters the update.
type Sample struct {
	Mass   [5]int     `json:"mass"`
	Action inv.Action `json:"action"`
	Bit    int        `json:"bit"`
}

// Model is a linear threshold unit. Each of the five objects has separate
// left and right mass features. We supply no relationship between the two.
// The final constant feature allows the boundary to miss the origin.
type Model [11]int

func features(mass [5]int, a inv.Action) (x Model) {
	for i, side := range a {
		switch side {
		case 1:
			x[2*i] = mass[i]
		case -1:
			x[2*i+1] = mass[i]
		}
	}
	x[10] = 10
	return
}

func (m Model) dot(x Model) int {
	s := 0
	for i, v := range x {
		s += m[i] * v
	}
	return s
}

// Score is a signed margin in arbitrary units. A positive value predicts 1.
func (m Model) Score(mass [5]int, a inv.Action) int {
	return m.dot(features(mass, a))
}

// Train continues from a value copy, so the initial checkpoint can be
// restored exactly. Use an averaged margin perceptron. Eight passes reuse
// the same observations; only the last four contribute to the average.
// Input samples are decoded and validated by the caller.
func Train(start Model, samples []Sample) Model {
	if len(samples) == 0 {
		return start
	}
	w := start
	var sum [11]int64
	for pass := 0; pass < 8; pass++ {
		for _, s := range samples {
			x, y := features(s.Mass, s.Action), 2*s.Bit-1
			if y*w.dot(x) <= 512 {
				for i, v := range x {
					w[i] += y * v
				}
			}
			if pass >= 4 {
				for i, v := range w {
					sum[i] += int64(v)
				}
			}
		}
	}
	for i, v := range sum {
		w[i] = int(v / (4 * int64(len(samples))))
	}
	return w
}

// One positive Fari token per coefficient, in fixed feature order. The
// signed exchange binds the feature schema and version to the stream.
const zero = 30001

var errCheckpoint = errors.New("invalid instrument checkpoint")

func (m Model) Tokens() ([]uint16, error) {
	t := make([]uint16, len(m))
	for i, v := range m {
		if v <= -zero || v >= zero {
			return nil, errCheckpoint
		}
		t[i] = uint16(v + zero)
	}
	return t, nil
}

func Decode(tokens []uint16) (Model, error) {
	var m Model
	if len(tokens) != len(m) {
		return Model{}, errCheckpoint
	}
	for i, t := range tokens {
		if t == 0 || t >= 2*zero {
			return Model{}, errCheckpoint
		}
		m[i] = int(t) - zero
	}
	return m, nil
}
