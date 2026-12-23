package spectral

import (
	"math"
	"math/bits"
)

const fftWidth = 2048

// One workspace per analysis stream. The window, FFT and band filters reuse
// the same memory on every hop. Inputs are interleaved stereo at 44100 Hz.
type spectrum struct {
	window [fftWidth]float64
	rev    [fftWidth]int
	roots  [fftWidth / 2]complex128
	data   [fftWidth]complex128
	bands  [24]struct {
		first   int
		weights []float64
	}
}

func newSpectrum() *spectrum {
	s := new(spectrum)
	for k := range s.window {
		s.window[k] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(k)/(fftWidth-1))
		s.rev[k] = int(bits.Reverse16(uint16(k)) >> (16 - 11))
	}
	for k := range s.roots {
		sin, cos := math.Sincos(-2 * math.Pi * float64(k) / fftWidth)
		s.roots[k] = complex(cos, sin)
	}
	var edges [26]float64
	for i := range edges {
		edges[i] = 780*math.Pow(12700./780, float64(i)/25) - 700
	}
	for i := range s.bands {
		b := &s.bands[i]
		lo, mid, hi := edges[i], edges[i+1], edges[i+2]
		sum := 0.
		for k := 1; k < fftWidth/2; k++ {
			f := float64(k) * 44100 / fftWidth
			w := min((f-lo)/(mid-lo), (hi-f)/(hi-mid))
			if w > 0 {
				if len(b.weights) == 0 {
					b.first = k
				}
				b.weights = append(b.weights, w)
				sum += w
			}
		}
		for k := range b.weights {
			b.weights[k] /= sum
		}
	}
	return s
}

// measure returns 24 relative band levels in dB, ordered low to high.
func (s *spectrum) measure(stereo *[fftWidth * 2]float32) (db [24]float64) {
	x := &s.data
	for k, w := range s.window {
		x[s.rev[k]] = complex(float64(stereo[2*k])*w, float64(stereo[2*k+1])*w)
	}
	// Transform left + i*right in one radix-2 FFT.
	for m := 1; m < fftWidth; m *= 2 {
		stride := fftWidth / (2 * m)
		for j := 0; j < fftWidth; j += 2 * m {
			for k := 0; k < m; k++ {
				a, b := x[j+k], x[j+k+m]*s.roots[k*stride]
				x[j+k], x[j+k+m] = a+b, a-b
			}
		}
	}
	// Averaging the powers of opposite bins cancels cross-channel terms.
	// Divide by four to obtain the mean of the two real channel powers.
	var power [fftWidth / 2]float64
	for k := 1; k < len(power); k++ {
		a, b := x[k], x[fftWidth-k]
		power[k] = (real(a)*real(a) + imag(a)*imag(a) + real(b)*real(b) + imag(b)*imag(b)) / 4
	}
	peak := 1e-24
	for k, b := range s.bands {
		var sum float64
		for j, w := range b.weights {
			sum += w * power[b.first+j]
		}
		db[k] = sum
		peak = max(peak, sum)
	}
	for k, p := range db {
		db[k] = 10 * math.Log10(max(1e-6, p/peak))
	}
	return db
}
