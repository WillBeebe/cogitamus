// Package metalearn carries a learned prior over ways of interpreting
// new measurements. Each device has an independent, unknown polarity.
package metalearn

import (
	"math"

	"github.com/WillBeebe/cogitamus/base/decision"
)

const Tasks = 6

// Explicit float64 rounding of products prevents fused multiply-add on
// some architectures from breaking a tie when lessons are quantized.
// A single millionth can change which probe a successor buys.
func changeProbability(mass float64) float64 {
	return .18 + float64(.64*mass)
}

// Trust marginalizes the unknown favorite. A favorite is active 80% of
// the time. Either other input can still drive this particular device.
func (l Lesson) Trust(context int) (p [3]float64) {
	for i, w := range l[context] {
		p[i] = .1 + float64(.7*w)
	}
	return
}

// Plan selects the contrast with greatest mutual information about the
// active input. Given that input, the noise entropy is the same for all
// probes, so the closest predictive probability to 1/2 wins.
func (l Lesson) Plan(context, reference int) (probe int, probability float64) {
	var best uint64
	for i, mass := range l.Trust(context) {
		change := changeProbability(mass)
		score := uint64(math.Round(1e6 * min(change, 1-change)))
		if i == 0 || decision.Prefer(score, best, 0, 0) {
			best, probe, probability = score, i, change
		}
	}
	if reference == 1 {
		probability = 1 - probability
	}
	return
}

// First computes coefficients after the common reference. The reference
// informs the sign but leaves the relative input probabilities unchanged.
func (l Lesson) First(context, reference int) (coef [3]float64) {
	for i, w := range l.Trust(context) {
		coef[i] = .4 * float64(2*reference-1) * .8 * w
	}
	return
}

// Predict integrates the active input and polarity for this device only.
// An observation is consistent when it agrees with the reference after
// accounting for the chosen inversion. Two consistent readings have
// likelihood .82 and conditional signed mean ±(.81-.01)/.82. Conflicting
// readings have likelihood .18 and leave the sign completely uncertain.
func (l Lesson) Predict(context, reference, probe, bit int, hard bool) (coef [3]float64) {
	var mass [3]float64
	var consistent [3]bool
	total, best := 0., 0
	for i, w := range l.Trust(context) {
		consistent[i] = (reference != bit) == (i == probe)
		mass[i] = .18 * w
		if consistent[i] {
			mass[i] = .82 * w
		}
		total += mass[i]
		if mass[i] > mass[best] {
			best = i
		}
	}
	for i, ok := range consistent {
		if !ok || (hard && i != best) {
			continue
		}
		weight := mass[i] / total
		if hard {
			weight = 1
		}
		coef[i] = weight * .4 * float64(2*reference-1) * (.8 / .82)
	}
	return
}

// Update applies Bayes' rule to the context's three competing favorites.
// Reserve 5% for future disagreement unless running the sticky control.
func (l Lesson) Update(context, reference, probe, bit int, sticky bool) Lesson {
	sum := 0.
	for i := range l[context] {
		active := .1
		if i == probe {
			active = .8
		}
		prob := changeProbability(active)
		if reference == bit {
			prob = 1 - prob
		}
		l[context][i] = float64(l[context][i] * prob)
		sum += l[context][i]
	}
	for i := range l[context] {
		l[context][i] /= sum
		if !sticky {
			l[context][i] = float64(.95*l[context][i]) + .05/3
		}
	}
	return l
}

// Learn returns the current task prediction and the prior for the next
// task separately. Feeding the updated prior back here would double-count
// the same pair of readings.
func (l Lesson) Learn(context, reference, probe, bit int) (forecast [3]float64, next Lesson) {
	return l.Predict(context, reference, probe, bit, false), l.Update(context, reference, probe, bit, false)
}
