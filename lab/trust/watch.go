package trust

import "math"

// Watch compares predictions of agreement against a neutral reference.
// This experiment uses no verified outcomes after calibration. Once the
// estimates become suspect, it can suspend them but cannot rank new experts.
type Watch struct {
	evidence  float64
	Suspended bool
}

// Observe runs AFTER the current decision, on the two preassigned reports
// only. Checking the most trusted witness would bias this sample.
func (w *Watch) Observe(m *Model, topic int, pair Pair) error {
	if !valid(topic, pair[:]) {
		return errEvidence
	}
	a, b := pair[0], pair[1]
	if w.Suspended || a.Origin == b.Origin {
		return nil
	}
	p, q := m.Rate(topic, a.Origin), m.Rate(topic, b.Origin)
	// Both correct or both wrong in the same way.
	expected := p*q + (1-p)*(1-q)/(Choices-1)
	if a.Value != b.Value {
		expected = 1 - expected
	}
	// Two sources each 2/3 accurate agree half the time.
	w.evidence = math.Max(0, w.evidence+math.Log(0.5/expected))
	w.Suspended = w.evidence >= 6
	return nil
}
