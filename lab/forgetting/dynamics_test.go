package forgetting

import (
	"math"
	"slices"
	"testing"
)

func closeProbability(t *testing.T, got, want float64) {
	t.Helper()
	if !(math.Abs(got-want) < 1e-12) {
		t.Fatalf("got %.17g want %.17g", got, want)
	}
}

// Sum complete path probabilities under an asymmetric model. This oracle
// uses neither forward-backward recursion nor the production forecast.
func TestDynamicsExhaustive(t *testing.T) {
	d := Dynamics{
		Initial:    [3]float64{.1, .3, .6},
		Transition: [3][3]float64{{.2, .1, .7}, {.4, .5, .1}, {.6, .1, .3}},
		Emission:   [3]float64{.15, .55, .9},
	}
	closeProbability(t, d.Forecast(nil), .72)
	for n := 1; n <= 5; n++ {
		for record := 0; record < 1<<n; record++ {
			row := make([]bool, n)
			paths := 1
			for i := range row {
				row[i] = record&(1<<i) != 0
				paths *= 3
			}
			var want, got expectedCounts
			var z, next float64
			for path := 0; path < paths; path++ {
				var states [5]int
				weight := d.Initial[path%3]
				x := path
				for i, bit := range row {
					j := x % 3
					states[i] = j
					x /= 3
					if i > 0 {
						weight *= d.Transition[states[i-1]][j]
					}
					if bit {
						weight *= d.Emission[j]
					} else {
						weight *= 1 - d.Emission[j]
					}
				}
				z += weight
				want.first[states[0]] += weight
				for i, j := range states[:n] {
					want.outcome[j][(record>>i)&1] += weight
					if i > 0 {
						want.moves[states[i-1]][j] += weight
					}
				}
				for j, q := range d.Emission {
					next += weight * d.Transition[states[n-1]][j] * q
				}
			}
			closeProbability(t, d.Forecast(row), next/z)
			got.add(&d, row)
			for i := range got.first {
				closeProbability(t, got.first[i], want.first[i]/z)
				for j := range got.moves[i] {
					closeProbability(t, got.moves[i][j], want.moves[i][j]/z)
				}
				for b := range got.outcome[i] {
					closeProbability(t, got.outcome[i][b], want.outcome[i][b]/z)
				}
			}
		}
	}
}

func logLikelihood(d Dynamics, tapes []Tape) float64 {
	score := 0.
	for _, tape := range tapes {
		for k, b := range tape {
			p := d.Forecast(tape[:k])
			if !b {
				p = 1 - p
			}
			score += math.Log(p)
		}
	}
	return score
}

func TestDynamicsLearning(t *testing.T) {
	// Six plain observation tapes, with no state annotations.
	tapes := make([]Tape, 6)
	for i := range tapes[0] {
		tapes[1][i] = true
		tapes[2][i] = i%2 == 0
		tapes[3][i] = i < 7
		tapes[4][i] = i >= 10
		tapes[5][i] = i == 3 || i == 9
	}
	input := slices.Clone(tapes)
	d := startingDynamics()
	initial := logLikelihood(d, tapes)
	prev := initial
	for step := range 40 {
		var c expectedCounts
		for i := range tapes {
			c.add(&d, tapes[i][:])
		}
		d = c.fit()
		current := logLikelihood(d, tapes)
		if !(current >= prev-1e-8) {
			t.Fatalf("likelihood fell at step %d: %g to %g", step, prev, current)
		}
		prev = current
	}
	if prev <= initial || Train(tapes) != d || !slices.Equal(tapes, input) {
		t.Fatal("training failed to reproduce 40 iterations on unchanged observations")
	}
	if d.Forecast(tapes[0][:]) >= d.Forecast(tapes[1][:]) {
		t.Fatal("did not distinguish opposite histories")
	}
	slices.Reverse(tapes)
	if d.Rounded() != Train(tapes).Rounded() {
		t.Fatal("linked independent tapes in input order")
	}
}

func TestDynamicsInterior(t *testing.T) {
	var one Tape
	for i := range one {
		one[i] = true
	}
	for _, tape := range []Tape{{}, one} {
		trained := Train([]Tape{tape})
		for _, d := range []Dynamics{trained, trained.Rounded()} {
			for _, row := range [][3]float64{d.Initial, d.Transition[0], d.Transition[1], d.Transition[2]} {
				closeProbability(t, row[0]+row[1]+row[2], 1)
				for _, p := range row {
					if !(p > 0 && p < 1) {
						t.Fatal(row)
					}
				}
			}
			for _, p := range d.Emission {
				if !(p > 0 && p < 1) {
					t.Fatal(d)
				}
			}
			for n := range len(tape) + 1 {
				if p := d.Forecast(tape[:n]); !(p > 0 && p < 1) {
					t.Fatal(n, p)
				}
			}
			if d.Rounded() != trained.Rounded() {
				t.Fatal("unstable precision on export")
			}
		}
	}
}
