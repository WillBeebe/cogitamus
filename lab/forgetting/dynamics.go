package forgetting

import "math"

// Tape records one teacher's 16 paid checks in order. True means the
// independent measurement disagreed with that lesson's prediction.
type Tape [16]bool

// Dynamics is a three-state hidden Markov model. Its states are unlabeled.
// Emission[j] is the probability of disagreement in state j.
type Dynamics struct {
	Initial    [3]float64    `json:"initial"`
	Transition [3][3]float64 `json:"transition"`
	Emission   [3]float64    `json:"emission"`
}

func startingDynamics() Dynamics {
	return Dynamics{
		Initial:    [3]float64{1. / 3, 1. / 3, 1. / 3},
		Transition: [3][3]float64{{.8, .1, .1}, {.1, .8, .1}, {.1, .1, .8}},
		Emission:   [3]float64{.2, .5, .8},
	}
}

func (d *Dynamics) likelihood(j int, disagreement bool) float64 {
	if disagreement {
		return d.Emission[j]
	}
	return 1 - d.Emission[j]
}

func (d *Dynamics) advance(state [3]float64) (next [3]float64) {
	for i, w := range state {
		for j := range next {
			// Round products before adding, including on CPUs with FMA.
			next[j] += float64(w * d.Transition[i][j])
		}
	}
	return next
}

// Forecast filters only the supplied observations, then predicts the
// very next check. Neither future bits nor a training posterior is reused.
func (d Dynamics) Forecast(history []bool) float64 {
	state := d.Initial
	for _, bit := range history {
		for j := range state {
			state[j] *= d.likelihood(j, bit)
		}
		z := state[0] + state[1] + state[2]
		for j := range state {
			state[j] /= z
		}
		state = d.advance(state)
	}
	p := 0.
	for j, w := range state {
		p += float64(w * d.Emission[j])
	}
	return p
}

type expectedCounts struct {
	first   [3]float64
	moves   [3][3]float64
	outcome [3][2]float64
}

// Forward-backward step on a single, independent sequence. The minimum
// probability of a 16-bit tape is at least (1e-9)^16, so one normalizer
// per tape suffices. No transition ever spans two teachers.
func (c *expectedCounts) add(d *Dynamics, bits []bool) {
	var alpha [len(Tape{})][3]float64
	state := d.Initial
	for t, bit := range bits {
		if t > 0 {
			state = d.advance(alpha[t-1])
		}
		for j := range state {
			alpha[t][j] = state[j] * d.likelihood(j, bit)
		}
	}
	last := alpha[len(bits)-1]
	z := last[0] + last[1] + last[2]
	beta := [3]float64{1, 1, 1}
	for t := len(bits) - 1; t >= 0; t-- {
		b := 0
		if bits[t] {
			b = 1
		}
		var prev [3]float64
		for j, w := range beta {
			mass := alpha[t][j] * w / z
			c.outcome[j][b] += mass
			if t == 0 {
				c.first[j] += mass
				continue
			}
			suffix := d.likelihood(j, bits[t]) * w
			for i := range prev {
				edge := float64(d.Transition[i][j] * suffix)
				prev[i] += edge
				c.moves[i][j] += alpha[t-1][i] * edge / z
			}
		}
		beta = prev
	}
}

// Enforce a numerical floor while keeping each row stochastic. The
// largest entry absorbs the tiny adjustment, including at export.
func normalize(row [3]float64, digits float64) [3]float64 {
	sum := row[0] + row[1] + row[2]
	largest := 0
	for i := range row {
		if row[i] > row[largest] {
			largest = i
		}
	}
	rest := 1.
	for i, count := range row {
		if i == largest {
			continue
		}
		if digits == 0 {
			row[i] = max(1e-9, count/sum)
		} else {
			row[i] = max(1, math.Round(count*digits)) / digits
		}
		rest -= row[i]
	}
	if digits != 0 {
		rest = math.Round(rest*digits) / digits
	}
	row[largest] = rest
	return row
}

func (c *expectedCounts) fit() Dynamics {
	d := Dynamics{Initial: normalize(c.first, 0)}
	for i, counts := range c.outcome {
		d.Transition[i] = normalize(c.moves[i], 0)
		d.Emission[i] = max(1e-9, min(1-1e-9, counts[1]/(counts[0]+counts[1])))
	}
	return d
}

// Train runs exactly 40 deterministic Baum-Welch iterations. Input order
// matters within each tape. No switch times, source labels or scores enter.
func Train(tapes []Tape) Dynamics {
	if len(tapes) == 0 {
		panic("training requires at least one tape")
	}
	d := startingDynamics()
	for range 40 {
		var c expectedCounts
		for i := range tapes {
			c.add(&d, tapes[i][:])
		}
		d = c.fit()
	}
	return d
}

// Rounded returns a copy suitable for the eight-decimal study report.
// The model used to make predictions can retain full precision.
func (d Dynamics) Rounded() Dynamics {
	const digits = 1e8
	d.Initial = normalize(d.Initial, digits)
	for i, p := range d.Emission {
		d.Transition[i] = normalize(d.Transition[i], digits)
		d.Emission[i] = max(1, min(digits-1, math.Round(p*digits))) / digits
	}
	return d
}
