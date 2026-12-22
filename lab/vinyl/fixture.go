package vinyl

import (
	"image"
	"math"
	"math/rand/v2"
)

// Camera renders the unwrapped lateral centerline of a simulated mono disc.
// It is the only part of the image pipeline that sees the cutting signal.
type Camera struct {
	cut    []float64
	noise  uint64
	Second bool // changed contrast, point spread and tilt
	Offset int  // crop error, in along-groove pixels
}

func Cut(audio []float64, seed uint64) *Camera {
	c := &Camera{cut: make([]float64, len(audio)), noise: seed}
	var d float64
	for i, x := range audio {
		d = .998*d + .45*x
		c.cut[i] = max(-5, min(5, d))
	}
	return c
}

var dark = func() [801]float64 {
	var lut [801]float64
	for i := range lut {
		z := float64(i) / 180
		lut[i] = math.Exp(-.5 * z * z)
	}
	return lut
}()

func (c *Camera) Frame(i int) *image.Gray {
	rng := rand.New(rand.NewPCG(c.noise, uint64(i)))
	img := image.NewGray(image.Rect(0, 0, Width, Height))
	shadow := 40 + 1.6*math.Sin(float64(i)*.07)
	depth := 165 + 10*rng.Float64()
	offset := i*Block - c.Offset
	tilt, scale, light := 0., 100., 204.
	if c.Second {
		tilt, scale, light = 8, 87, 181
		depth -= 19
	}
	// The adjacent turns differ by one full rotation of the disc.
	for x := range Width {
		u := float64(x)/Width - .5
		baseline := shadow + 6*u*u + tilt*u
		var centers [3]float64
		for k := range centers {
			j := offset + x + (k-1)*2*HalfTurn*Block
			centers[k] = baseline + float64(k-1)*22
			if j >= 0 && j < len(c.cut) {
				centers[k] += c.cut[j]
			}
		}
		for y := range Height {
			level := light + 12*u + .09*float64(y-40)
			for _, center := range centers {
				dist := int(math.Abs(center-float64(y))*scale + .5)
				if dist < len(dark) {
					level -= depth * dark[dist]
				}
			}
			// Triangular read noise with an RMS of approximately six levels.
			v := rng.Uint32()
			level += float64(int(v&255)-int((v>>8)&255)) * .0575
			img.Pix[y*Width+x] = uint8(max(0, min(255, level+.5)))
		}
	}
	return img
}
