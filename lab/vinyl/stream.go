package vinyl

import (
	"errors"
	"image"
	"math"
)

// Reader has no song, clock or stylus input. Push exactly one frame (or nil
// for a dropped frame) every 20 ms. Only the last overlap survives each call.
type Reader struct {
	previous []float64
	Single   bool // control, use the newest exposure alone
}

type Reading struct {
	// Velocity includes a small guard band for the calibration search.
	Velocity [Block + 8]float64
	Valid    bool
	Trace    TraceResult
}

func (r Reading) Samples(shift int) []float64 {
	return r.Velocity[4+shift : 4+shift+Block]
}

func (r *Reader) Push(img *image.Gray, seedY float64) (Reading, error) {
	var out Reading
	var current []float64
	if img != nil {
		if img.Rect.Dx() != Width || img.Rect.Dy() != Height {
			return out, errors.New("want a rectified 640 by 80 frame")
		}
		t, err := Trace(img, seedY)
		if err != nil {
			return out, err
		}
		out.Trace = t
		var tracked uint64
		if t.Valid {
			tracked = 1
		}
		ok, err := Accept(AcceptInput{Tracked: tracked, Contrast: uint64(t.Confidence * 1000)})
		if err != nil {
			return out, err
		}
		if ok {
			current = velocity(Displacement(t.Y))
		}
	}
	prev := r.previous
	r.previous = current
	if r.Single {
		prev = nil
	}
	if prev == nil && current == nil {
		return out, nil
	}
	out.Valid = true
	for j := range out.Velocity {
		x := j - 4
		switch {
		case prev == nil:
			out.Velocity[j] = current[max(0, x)]
		case current == nil:
			out.Velocity[j] = prev[min(Width-1, Block+x)]
		default:
			// Smoothly favor the view farther from a frame boundary.
			u := min(1.0, max(0.0, float64(x)/Block))
			u = u * u * (3 - 2*u)
			out.Velocity[j] = (1-u)*prev[min(Width-1, Block+x)] + u*current[max(0, x)]
		}
	}
	return out, nil
}

// Differentiate the traced groove. Limit the noise amplified by the
// derivative with a symmetric, Hann-windowed 2.4 kHz low-pass filter.
var kernel = func() [25]float64 {
	var taps [25]float64
	var sum float64
	for i := range taps {
		x := math.Pi * float64(i-12)
		v := 0.30
		if x != 0 {
			v = math.Sin(0.30*x) / x
		}
		taps[i] = v * (.5 + .5*math.Cos(x/12))
		sum += taps[i]
	}
	for i := range taps {
		taps[i] /= sum
	}
	return taps
}()

func velocity(path []float64) []float64 {
	dy := make([]float64, len(path))
	for i := 1; i < len(path); i++ {
		dy[i] = (path[i] - .998*path[i-1]) / .45
	}
	result := make([]float64, len(path))
	for i := range result {
		for j, w := range kernel {
			result[i] += w * dy[min(len(dy)-1, max(1, i+j-12))]
		}
	}
	return result
}
