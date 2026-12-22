package vinyl

import (
	"errors"
	"image"
	"math"
)

// TraceResult describes one groove in strip-local pixels, with row 0 centered
// at 0. Confidence is mean line contrast divided by 255, not a probability.
// An untraceable strip has Valid false and no centerline.
type TraceResult struct {
	Y          []float64
	Confidence float64
	Valid      bool
}

// Trace follows one dark groove in a rectified, light-background strip. seedY
// is a rough row in the middle column. Search each half independently so an
// error at one end cannot determine which groove is read at the other.
func Trace(img *image.Gray, seedY float64) (TraceResult, error) {
	if img == nil {
		return TraceResult{}, errors.New("missing groove strip")
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w < 3 || h < 15 || img.Stride < w || len(img.Pix) < w || h-1 > (len(img.Pix)-w)/img.Stride {
		return TraceResult{}, errors.New("invalid or undersized groove strip")
	}
	if !(seedY >= 0 && seedY <= float64(h-1)) {
		return TraceResult{}, errors.New("groove seed outside strip")
	}

	mid := w / 2
	y := make([]float64, w)
	var total float64
	y[mid], total = grooveCenter(img, mid, seedY)
	if total == 0 {
		return TraceResult{}, nil
	}
	for _, step := range []int{-1, 1} {
		for x := mid + step; x >= 0 && x < w; x += step {
			center, contrast := grooveCenter(img, x, y[x-step])
			if contrast == 0 {
				// Never splice in an adjacent turn or fill an unreadable gap.
				return TraceResult{}, nil
			}
			y[x] = center
			total += contrast
		}
	}
	return TraceResult{Y: y, Confidence: total / (255 * float64(w)), Valid: true}, nil
}

// Use a symmetric dark-line detector with two light shoulders. Measurements
// are sums of three pixels to reduce sensitivity to isolated pixel noise.
func grooveCenter(img *image.Gray, x int, guess float64) (float64, float64) {
	const radius = 7
	anchor := int(math.Round(guess))
	px, stride := img.Pix[x:], img.Stride
	sum := func(y int) int {
		i := y * stride
		return int(px[i-stride]) + int(px[i]) + int(px[i+stride])
	}
	var scores [2*radius + 1]int
	best, peak := 0, 0
	for y := max(7, anchor-radius); y <= min(img.Rect.Dy()-8, anchor+radius); y++ {
		core := sum(y)
		left, right := sum(y-6)-core, sum(y+6)-core
		if min(left, right) < 3*20 {
			continue
		}
		score := left + right
		scores[y-anchor+radius] = score
		if score > peak {
			best, peak = y, score
		}
	}
	if peak == 0 {
		return 0, 0
	}
	for i, score := range scores {
		d := anchor - radius + i - best
		if (d >= 4 || d <= -4) && score*5 >= peak*4 {
			return 0, 0 // two similarly strong candidates
		}
	}

	// A one-pixel staircase would become sharp clicks after differentiation.
	// Interpolate the zero crossing of the smoothed vertical derivative.
	derivative := func(y int) float64 {
		var d float64
		for k, weight := range slopeWeights {
			offset := (k + 1) * stride
			d += weight * float64(int(px[y*stride+offset])-int(px[y*stride-offset]))
		}
		return d
	}
	d := derivative(best)
	step := 1
	if d > 0 {
		step = -1
	}
	// On a flat-bottomed line, several adjacent rows can tie for the
	// darkest center. Allow one extra row to bracket the minimum.
	for i := 0; i < 2; i++ {
		row := best + step
		if row < len(slopeWeights) || row >= img.Rect.Dy()-len(slopeWeights) {
			break
		}
		next := derivative(row)
		if d*next <= 0 && next != d {
			return float64(best) + float64(step)*d/(d-next), float64(peak) / 6
		}
		best, d = row, next
	}
	return 0, 0
}

// Derivative of a Gaussian matched to a roughly four-pixel line width.
var slopeWeights = func() [6]float64 {
	var weights [6]float64
	const sigma = 1.8
	for i := range weights {
		k := float64(i + 1)
		weights[i] = k * math.Exp(-k*k/(2*sigma*sigma))
	}
	return weights
}()

// Displacement subtracts a least-squares quadratic from a centerline to
// remove the strip's offset, tilt and gentle curvature. Units remain pixels.
func Displacement(y []float64) []float64 {
	n := len(y)
	out := make([]float64, n)
	if n <= 3 {
		return out
	}
	// On this symmetric grid, 1, t and t²-mean(t²) are orthogonal.
	meanSquare := float64(n+1) / (3 * float64(n-1))
	var sum, linear, quadratic, normL, normQ float64
	for i, v := range y {
		t := 2*float64(i)/float64(n-1) - 1
		q := t*t - meanSquare
		sum += v
		linear += t * v
		quadratic += q * v
		normL += t * t
		normQ += q * q
	}
	for i, v := range y {
		t := 2*float64(i)/float64(n-1) - 1
		out[i] = v - sum/float64(n) - t*linear/normL - (t*t-meanSquare)*quadratic/normQ
	}
	return out
}
