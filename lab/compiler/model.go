// Package compiler runs a bounded Cogito experiment on infix parsing.
// Training consumes measurements, with no access to the parser or its code.
package compiler

import (
	"math"
	"math/rand/v2"
)

// Sample is an AST measurement for "a left b right c". The operators'
// known binding levels are inputs. Right is true for "a left (b right c)".
type Sample struct {
	LeftLevel, RightLevel int
	Right                 bool
}

// Model uses the patch pilot's shared 1→8→1 tanh scorer. Its input is the
// signed difference between the proposed levels. We learn its orientation
// and the equality convention from ASTs. Weights are in millionths.
type Model [25]int64

func logit(w [25]float64, x float64) (float64, [8]float64) {
	var h [8]float64
	v := w[24]
	for i := range h {
		h[i] = math.Tanh(w[i]*x + w[i+8])
		v += w[i+16] * h[i]
	}
	return v, h
}

// Fit uses 400 full-batch binary cross-entropy updates. No test selection.
func Fit(samples []Sample, seed uint64) Model {
	if len(samples) == 0 {
		return Model{}
	}
	rng := rand.New(rand.NewPCG(seed, 1))
	var w [25]float64
	for i := range w {
		w[i] = rng.Float64() - .5
	}
	for range 400 {
		var grad [25]float64
		for _, s := range samples {
			x := float64(s.RightLevel - s.LeftLevel)
			v, h := logit(w, x)
			d := 1 / (1 + math.Exp(-v))
			if s.Right {
				d--
			}
			grad[24] += d
			for i, y := range h {
				grad[i+16] += d * y
				dh := d * w[i+16] * (1 - y*y)
				grad[i] += dh * x
				grad[i+8] += dh
			}
		}
		for i := range w {
			w[i] -= .2 * grad[i] / float64(len(samples))
		}
	}
	var m Model
	for i := range w {
		m[i] = int64(math.Round(1e6 * w[i]))
	}
	return m
}

func (m Model) RightFirst(left, right int) bool {
	var w [25]float64
	for i := range m {
		w[i] = float64(m[i]) / 1e6
	}
	v, _ := logit(w, float64(right-left))
	return v > 0
}
