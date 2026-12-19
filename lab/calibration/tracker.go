// Package calibration estimates six readers' reliability from unlabeled
// measurements of shared targets. A row is one reading per physical origin.
package calibration

import (
	"errors"
	"math"
)

const (
	Count  = 6
	Window = 96
	warmup = 24
)

// Row contains neither a reference bit nor an outcome from an investigation.
type Row [Count]int

type Tracker struct {
	advertised [Count]int
	rows       [Window]Row
	n, next    int
	products   [Count][Count]int
}

var errInput = errors.New("invalid reader rating or non-binary calibration row")

func New(ratings [Count]int) (*Tracker, error) {
	for _, v := range ratings {
		if v < 51 || v > 99 {
			return nil, errInput
		}
	}
	return &Tracker{advertised: ratings}, nil
}

func (t *Tracker) Observe(row Row) error {
	for _, bit := range row {
		if bit != 0 && bit != 1 {
			return errInput
		}
	}
	if t.n == Window {
		t.add(t.rows[t.next], -1)
	} else {
		t.n++
	}
	t.rows[t.next] = row
	t.next = (t.next + 1) % Window
	t.add(row, 1)
	return nil
}

func (t *Tracker) add(row Row, direction int) {
	for i, x := range row {
		for j := 0; j < i; j++ {
			t.products[i][j] += direction * (2*x - 1) * (2*row[j] - 1)
			t.products[j][i] = t.products[i][j]
		}
	}
}

// Ratings estimates skill s = 2*accuracy-1. With independent symmetric
// errors the expected signed agreement of i and j is s_i*s_j. The unknown
// target cancels. This cannot detect all readers flipping together.
//
// Minimize n*sum_{i<j}(agreement_ij-s_i*s_j)^2 + 4*sum_i(s_i-.4)^2.
// Use simultaneous, half-damped coordinate updates so reader order does
// not choose a privileged anchor. The weak common prior stabilizes small
// denominators. No change point, training labels or sensor-specific priors
// are supplied to the fit. Round only for the investigation's percent API.
func (t *Tracker) Ratings() [Count]int {
	if t.n < warmup {
		return t.advertised
	}
	var matrix [Count][]int
	for i := range matrix {
		matrix[i] = t.products[i][:]
	}
	return [Count]int(FitAgreements(t.n, matrix[:]))
}

// FitAgreements is the common estimator for both self-calibration and
// paired captures. Each off-diagonal entry sums n signed agreements.
// The caller supplies a square, symmetric matrix in physical reader order.
func FitAgreements(n int, products [][]int) []int {
	skill := make([]float64, len(products))
	old := make([]float64, len(products))

	for i := range skill {
		skill[i] = .5
	}
	for range 24 {
		copy(old, skill)
		for i := range skill {
			a, b := 4*.4, 4.0
			for j, x := range old {
				if i != j {
					a += float64(products[i][j]) * x
					b += float64(n) * x * x
				}
			}
			skill[i] = (old[i] + min(.98, max(.02, a/b))) / 2
		}
	}
	out := make([]int, len(skill))
	for i, x := range skill {
		out[i] = int(math.Round(50 * (1 + x)))
	}
	return out
}
