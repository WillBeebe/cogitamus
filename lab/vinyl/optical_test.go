package vinyl

import (
	"image"
	"math"
	"math/rand/v2"
	"testing"
)

func TestTraceNoisySubimage(t *testing.T) {
	// Nonzero bounds and row padding occur when a camera adapter supplies a crop.
	const w, h = 640, 80
	strip := image.NewGray(image.Rect(0, 0, 700, 90)).SubImage(image.Rect(20, 5, 20+w, 5+h)).(*image.Gray)
	rng := rand.New(rand.NewPCG(7, 19))
	want := make([]float64, w)
	for x := range w {
		u := float64(x-w/2) / (w / 2)
		want[x] = 40 + 2*u*u + 3.8*math.Cos(27*u)
		for y := range h {
			v := 205 + 12*u + 6*rng.NormFloat64()
			for _, center := range []float64{18 - 3*u, want[x], 62 + 2*u} {
				d := (float64(y) - center) / 1.8
				v -= 165 * math.Exp(-0.5*d*d)
			}
			strip.Pix[y*strip.Stride+x] = uint8(math.Round(max(0, min(255, v))))
		}
	}
	got, err := Trace(strip, 40)
	if err != nil || !got.Valid || len(got.Y) != w || got.Confidence < .50 || got.Confidence > .65 {
		t.Fatalf("valid=%v confidence=%g columns=%d err=%v", got.Valid, got.Confidence, len(got.Y), err)
	}
	var sum float64
	for x, v := range got.Y {
		d := v - want[x]
		sum += d * d
	}
	if rms := math.Sqrt(sum / w); !(rms < .07) {
		t.Fatalf("RMS center error %g pixels", rms)
	}
}

func TestTraceFlatBottom(t *testing.T) {
	// Antialias a five-pixel-wide line by the fraction of each pixel covered.
	const w, h = 640, 80
	img := image.NewGray(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewPCG(23, 8))
	for x := range w {
		center := 36 + 8*float64(x)/w
		for y := range h {
			fill := max(0, min(1, 3-math.Abs(float64(y)-center)))
			img.Pix[y*w+x] = uint8(math.Round(210 - 170*fill + 4*rng.NormFloat64()))
		}
	}
	got, err := Trace(img, 40)
	if err != nil || !got.Valid {
		t.Fatalf("valid=%v err=%v", got.Valid, err)
	}
	for x, v := range got.Y {
		if math.Abs(v-(36+8*float64(x)/w)) > .15 {
			t.Fatalf("center at %d is %g", x, v)
		}
	}
}

func TestTraceAbstains(t *testing.T) {
	const w, h = 48, 80
	for _, tc := range []struct {
		name    string
		centers []int
		gap     int
	}{
		{"flat", nil, -1},
		{"ambiguous", []int{35, 45}, -1},
		{"missing target", []int{18, 62}, -1},
		{"left gap", []int{18, 40, 62}, 2},
		{"right gap", []int{18, 40, 62}, w - 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewGray(image.Rect(0, 0, w, h))
			for i := range img.Pix {
				img.Pix[i] = 200
			}
			for _, center := range tc.centers {
				for y := center - 2; y <= center+2; y++ {
					for x := range w {
						if x != tc.gap {
							img.Pix[y*w+x] = 30
						}
					}
				}
			}
			got, err := Trace(img, 40)
			if err != nil || got.Valid || got.Y != nil || got.Confidence != 0 {
				t.Fatalf("trace=%+v err=%v", got, err)
			}
		})
	}
}

func TestTraceInvalidInput(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 20, 30))
	for _, seed := range []float64{-1, 30, math.NaN(), math.Inf(1)} {
		if _, err := Trace(img, seed); err == nil {
			t.Errorf("accepted seed %v", seed)
		}
	}
	img.Pix = img.Pix[:50]
	for _, bad := range []*image.Gray{nil, {}, img, image.NewGray(image.Rect(0, 0, 100, 14))} {
		if _, err := Trace(bad, 8); err == nil {
			t.Error("accepted malformed input")
		}
	}
}

func TestDisplacement(t *testing.T) {
	// A third finite difference is orthogonal to all quadratic baselines.
	shape := []float64{-1, 3, -3, 1, 0, 0, 0}
	for n := 0; n <= len(shape); n++ {
		y := make([]float64, n)
		for i := range y {
			y[i] = 40 + float64(i*i-3*i)/12 + shape[i]
		}
		got := Displacement(y)
		if len(got) != n {
			t.Fatalf("got %d samples, expected %d", len(got), n)
		}
		for i, v := range got {
			want := 0.0
			if n >= 4 {
				want = shape[i]
			}
			if math.Abs(v-want) > 1e-10 {
				t.Fatalf("n=%d at %d: displacement %g, expected %g", n, i, v, want)
			}
		}
	}
}
