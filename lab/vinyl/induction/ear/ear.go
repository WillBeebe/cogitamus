// Package ear infers acoustic events from the optical reader's sample stream.
// It has no access to a score, onset labels, camera timestamps or tempo.
package ear

import (
	"errors"
	"math"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
)

// Hear accepts at most one minute of complete 20 ms mono blocks at sound.Rate.
// The extractor is offline. Each detected attack closes the previous window.
// Quiet or steady transitions may be merged into one event.
func Hear(pcm []float64) ([]sound.Event, error) {
	if len(pcm) == 0 || len(pcm)%sound.Block != 0 || len(pcm) > 60*sound.Rate {
		return nil, errors.New("ear: expected 1–3000 complete blocks")
	}
	for _, x := range pcm {
		if !(math.Abs(x) <= 8) {
			return nil, errors.New("ear: invalid sample")
		}
	}
	cuts := boundaries(pcm)
	events := make([]sound.Event, 0, len(cuts)-1)
	for i, start := range cuts[:len(cuts)-1] {
		end := cuts[i+1]
		events = append(events, fit(pcm[start*sound.Block:end*sound.Block]))
	}
	return events, nil
}

func power(x []float64) float64 {
	var p float64
	for _, v := range x {
		p += v * v
	}
	return p
}

// Compare local energy across each possible cut, omitting the 4 ms closest
// to it on each side. The floor limits spurious rises in the optical noise.
// Keep the strongest rise in an 80 ms neighborhood.
func boundaries(pcm []float64) []int {
	const gap = sound.Rate / 250
	n := len(pcm) / sound.Block
	rise := make([]float64, n)
	for i := 1; i < n; i++ {
		at := i * sound.Block
		before := power(pcm[at-sound.Block : at-gap])
		after := power(pcm[at+gap : at+sound.Block])
		rise[i] = after / (before + .001*float64(sound.Block-gap))
	}
	cuts := []int{0}
	for i := 1; i < n; i++ {
		if rise[i] < 2.5 {
			continue
		}
		last := len(cuts) - 1
		if last == 0 || i-cuts[last] >= 4 {
			cuts = append(cuts, i)
		} else if rise[i] > rise[cuts[last]] {
			cuts[last] = i
		}
	}
	return append(cuts, n)
}

// fit adds the strongest sinusoid remaining in a segment, using the actual
// quantized instrument for subtraction. Stop when another tone saves less
// than 0.3% of the observed energy, residual power falls to the noise
// floor, or we exhaust six voices.
func fit(pcm []float64) sound.Event {
	event := sound.Event{Blocks: len(pcm) / sound.Block}
	total := power(pcm)
	remaining := total
	residual := append([]float64(nil), pcm...)
	env := make([]float64, len(pcm))
	for i := range env {
		env[i] = sound.Envelope(i, len(pcm))
	}
	for len(event.Tones) < 6 && remaining > .0005*float64(len(pcm)) {
		tone := estimate(residual, env)
		if !tone.Valid() {
			break
		}
		rendered := sound.Render([]sound.Event{{Blocks: event.Blocks, Tones: []sound.Tone{tone}}})
		for i := range residual {
			residual[i] -= rendered[i]
		}
		left := power(residual)
		if remaining-left < .003*total {
			break
		}
		event.Tones = append(event.Tones, tone)
		remaining = left
	}
	return event
}

// Estimate a frequency from a zero-padded spectrum, then refine it and the
// decay on the instrument grid. The phase and level come from regression.
func estimate(x, env []float64) sound.Tone {
	f := peak(x)
	var best sound.Tone
	var gain float64
	try := func(f, d int) {
		if f < 1 || f > 24000 || d < 0 || d > 127 {
			return
		}
		s, c, p := projection(x, env, f, d)
		if p > gain {
			gain = p
			best = sound.Tone{
				Freq: f, Decay: d,
				Amp:   min(255, int(math.Round(256*math.Hypot(s, c)))),
				Phase: int(math.Round(32*math.Atan2(c, s)/math.Pi)) & 63,
			}
		}
	}
	for d := 0; d < 128; d += 16 {
		try(f, d)
	}
	step := max(2, sound.Rate*3/len(x))
	for ds := 8; ds > 0 || step > 0; ds, step = ds/2, step/2 {
		a := best
		if step > 0 {
			try(a.Freq-step, a.Decay)
			try(a.Freq+step, a.Decay)
		}
		a = best
		if ds > 0 {
			try(a.Freq, a.Decay-ds)
			try(a.Freq, a.Decay+ds)
		}
	}
	return best
}

// Least squares on two damped basis functions. Accumulate their Gram
// matrix and projections in one pass, advancing by complex multiplication.
func projection(x, env []float64, f, d int) (s, c, gain float64) {
	angle := 2 * math.Pi * float64(f) / (10 * sound.Rate)
	r := math.Exp(-float64(d) / (4 * sound.Rate))
	a, b := r*math.Sin(angle), r*math.Cos(angle)
	si, co := 0., 1.
	var ss, cc, sc, sx, cx float64
	for i, v := range x {
		u, w := si*env[i], co*env[i]
		ss += u * u
		cc += w * w
		sc += u * w
		sx += u * v
		cx += w * v
		si, co = si*b+co*a, co*b-si*a
	}
	det := ss*cc - sc*sc
	if det <= 0 {
		return 0, 0, 0
	}
	s, c = (sx*cc-cx*sc)/det, (cx*ss-sx*sc)/det
	return s, c, s*sx + c*cx
}

// peak computes the strongest in-band bin using a radix-2 FFT. Cap the
// search window at two seconds. The subsequent fit uses the whole segment.
func peak(x []float64) int {
	x = x[:min(len(x), 2*sound.Rate)]
	n := 1
	for n < 4*len(x) {
		n *= 2
	}
	buf := make([]complex128, n)
	j := 0
	for _, v := range x {
		buf[j] = complex(v, 0)
		bit := n >> 1
		for j&bit != 0 {
			j ^= bit
			bit >>= 1
		}
		j ^= bit
	}
	for span := 2; span <= n; span *= 2 {
		angle := 2 * math.Pi / float64(span)
		root := complex(math.Cos(angle), -math.Sin(angle))
		for i := 0; i < n; i += span {
			w := complex(1., 0)
			for k := 0; k < span/2; k++ {
				l, r := i+k, i+k+span/2
				a, b := buf[l], buf[r]*w
				buf[l], buf[r] = a+b, a-b
				w *= root
			}
		}
	}
	idx, best := 0, 0.
	for i := max(1, n*40/sound.Rate); i <= 2400*n/sound.Rate; i++ {
		v := buf[i]
		p := real(v)*real(v) + imag(v)*imag(v)
		if p > best {
			best = p
			idx = i
		}
	}
	return (idx*10*sound.Rate + n/2) / n
}
