// Package sound defines the instrument shared by the two Cogitos. It has
// no song vocabulary, temporal grid beyond a 20 ms tick, or fitted weights.
package sound

import "math"

const (
	Rate  = 16000
	Block = 320
)

// A Tone is a decaying sinusoid. The four measurements are tenths of a Hz,
// 1/256 amplitude, quarter inverse seconds, and 1/64 of a turn.
type Tone struct{ Freq, Amp, Decay, Phase int }

// Event groups simultaneous tones under a common attack and release.
// An empty tone set plays silence.
type Event struct {
	Blocks int
	Tones  []Tone
}

func (t Tone) Valid() bool {
	return t.Freq >= 1 && t.Freq <= 24000 && t.Amp >= 1 && t.Amp <= 255 &&
		t.Decay >= 0 && t.Decay <= 127 && t.Phase >= 0 && t.Phase <= 63
}

// Envelope applies the common attack and release of the instrument.
func Envelope(i, length int) float64 {
	return min(1, float64(i)/64) * min(1, float64(length-1-i)/240)
}

// Render assumes an already validated duration and tone count.
func Render(events []Event) []float64 {
	var n int
	for _, e := range events {
		n += e.Blocks * Block
	}
	out := make([]float64, n)
	start := 0
	for _, e := range events {
		m := e.Blocks * Block
		for i := range m {
			t := float64(i) / Rate
			var value float64
			for _, a := range e.Tones {
				value += float64(a.Amp) / 256 * math.Exp(-float64(a.Decay)*t/4) * math.Sin(2*math.Pi*(float64(a.Freq)*t/10+float64(a.Phase)/64))
			}
			out[start+i] = value * Envelope(i, m)
		}
		start += m
	}
	return out
}
