// Package picture describes and filters sequential BT.709 limited-range
// 1280×720 YUV420p frames. It preserves resolution, timing and chroma.
package picture

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"sync"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	width  = 1280
	height = 720
	pixels = width * height
	side   = 80
	tilesX = width / side
	tilesY = height / side
	// FrameBytes includes full-resolution Y followed by quarter-size U and V.
	FrameBytes = pixels * 3 / 2
	// Tiles counts the 80×80 tiles in one frame, in row-major order.
	Tiles = tilesX * tilesY
)

// Words holds one word per tile. Lanes represent shadows, highlights, edges,
// flatness, texture, isolated detail, chroma and motion in that order.
type Words [Tiles]million.Word

type zone struct {
	name     string
	x, y     int
	prevMean float64
}

// Filter holds the predictor state of one stream. Use New for each stream
// and call Apply or Analyze once per frame in order. Do not copy or share a
// Filter across simultaneous calls.
type Filter struct {
	mind [13]*base.Mind
	zone [Tiles]zone
	step int
	prev []byte
	gain [Tiles]int
	work *workspace
}

// Analysis-only streams never need these rendering buffers.
type workspace struct {
	grade   [256]int
	out     [pixels]byte
	h5, h21 [pixels]uint16
}

// New creates a fresh frame history with twelve predictors and a coordinator.
func New(model base.Model) (*Filter, error) {
	if !(model.Contrast >= 0 && model.Contrast <= .999 && model.Persistence >= 0 && model.Persistence <= 1) {
		return nil, errors.New("picture: invalid Base model")
	}
	l := &Filter{prev: make([]byte, pixels)}
	for j := range l.mind {
		l.mind[j] = model.New()
	}
	for j := range l.zone {
		l.zone[j] = zone{name: strconv.Itoa(j), x: j % tilesX * side, y: j / tilesX * side}
	}
	return l, nil
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
func sat(x float64) float64 { return min(1., max(0., x)) }
func (l *Filter) estimate(a []byte, j int, word *million.Word) error {
	z := &l.zone[j]
	var sum, dx, dy, detail, light, dark, move, absY, absU, absV, flat, spread, edges int
	for y := z.y + 2; y < z.y+side; y += 4 {
		for x := z.x + 2; x < z.x+side; x += 4 {
			i := y*width + x
			k := (y/2)*(width/2) + x/2
			c := int(a[i])
			sum += c
			u := int(a[pixels+k]) - 128
			v := int(a[pixels+pixels/4+k]) - 128
			absU += abs(u)
			absV += abs(v)
			if c < 42 {
				dark++
			}
			if c > 217 {
				light++
			}
			gx := abs(int(a[i-1]) - int(a[i+1]))
			gy := abs(int(a[i-width]) - int(a[i+width]))
			dx += gx
			dy += gy
			if gx+gy < 5 {
				flat++
			}
			if gx+gy > 28 {
				edges++
			}
			lap := abs(4*c - int(a[i-1]) - int(a[i+1]) - int(a[i-width]) - int(a[i+width]))
			detail += lap
			if lap > 25 && gx+gy < 12 {
				spread++
			}
			d := abs(c - int(l.prev[i]))
			absY += d
			if d > 12 {
				move++
			}
		}
	}
	const N = (side / 4) * (side / 4)
	mean := float64(sum) / N
	hits := [12]bool{dark > N/5, light > N/12, dx > 5*N, dy > 5*N, flat > N/2, detail > 6*N,
		spread > N/60, absU > 15*N, absV > 15*N, l.step > 1 && move > N/5, l.step > 1 && absY > 16*N,
		l.step > 1 && math.Abs(mean-z.prevMean) > 8}
	if l.step == 1 {
		absY = 0
	}
	z.prevMean = mean
	var p [12]float64
	for i, h := range hits {
		m := l.mind[i]
		if err := m.Observe(z.name, l.step, h); err != nil {
			return err
		}
		p[i] = m.Forecast(z.name, l.step+1)
	}
	// Each normalized measurement is rounded to the nearest ID, ties upward.
	v := [8]float64{
		.5*p[0] + .5*float64(dark)/N,
		.5*p[1] + .5*float64(light)/N,
		.25*(p[2]+p[3]) + .5*sat(float64(edges)/(N*.16)),
		.5*p[4] + .5*float64(flat)/N,
		.5*p[5] + .5*sat(float64(detail)/(12*N)),
		.5*p[6] + .5*sat(float64(spread)/(N*.04)),
		.25*(p[7]+p[8]) + .5*sat(float64(absU+absV)/(N*50)),
		(p[9]+p[10]+p[11])/6 + .5*sat(float64(absY)/(24*N)),
	}
	const count = float64(million.Count - 1)
	for k := range v {
		id := million.ID(math.Round(sat(v[k]) * count))
		word[k] = id
		v[k] = float64(id) / count
	}
	benefit := .26 + .43*v[2] + .26*v[4]
	risk := .09 + .16*v[0] + .15*v[1] + .23*v[3] + .23*v[5] + .09*v[6] + .13*v[7]
	m := l.mind[12]
	if err := m.Observe(z.name, l.step, base.Prefer(benefit, risk, 0, 0)); err != nil {
		return err
	}
	trust := m.Forecast(z.name, l.step+1)
	gain := sat(.33 + .62*(benefit-risk) + .31*trust)
	l.gain[j] = int(math.Round(256 * gain))
	return nil
}

// Project-specific monotone luma curve, neutral at black and white.
func lumaCurve() (out [256]int) {
	for i := range out {
		x := sat((float64(i) - 16) / 219.)
		delta := math.Sin(math.Pi*x) * (15.5 - 32*math.Pow(1.-x, 4.6))
		out[i] = int(math.Round(256 * delta))
	}
	return
}

func axis(i, n int) (int, int) {
	// blend between adjacent centers, extending values at the outer border.
	a := min((n-1)*side, max(0, i-side/2))
	j := min(n-2, a/side)
	return j, a - j*side
}
func (l *Filter) rows(a []byte, y0, y1 int) {
	// Running sums of horizontal strips at 5 and 21 samples.
	var box5, box21 [width]int
	for k := y0 - 10; k <= y0+10; k++ {
		p := min(height-1, max(0, k)) * width
		for x := 0; x < width; x++ {
			box21[x] += int(l.work.h21[p+x])
		}
		if abs(k-y0) <= 2 {
			for x := 0; x < width; x++ {
				box5[x] += int(l.work.h5[p+x])
			}
		}
	}
	for y := y0; y < y1; y++ {
		iy, dy := axis(y, tilesY)
		var g [tilesX]int
		for j := range g {
			z := iy*tilesX + j
			g[j] = ((side-dy)*l.gain[z] + dy*l.gain[z+tilesX] + 40) / side
		}
		n1 := min(y+3, height-1) * width
		n2 := max(y-2, 0) * width
		n3 := min(y+11, height-1) * width
		n4 := max(y-10, 0) * width
		for x := 0; x < width; x++ {
			i := y*width + x
			c := int(a[i])
			ix, dx := axis(x, tilesX)
			trust := ((side-dx)*g[ix] + dx*g[ix+1] + 40) / side
			// Residuals in 1/16 code units. Restrain the largest edge responses.
			near := (box5[x]*16 + 12) / 25
			wide := (box21[x]*16 + 220) / 441
			small := min(192, max(-192, (c<<4)-near))
			mid := min(424, max(-424, near-wide))
			boost := (small*(48+trust*3/8) + mid*(20+trust/8)) >> 4
			// Taper correction in deep shadows, highlights and on smooth surfaces.
			guard := min(32, max(0, min(c-18, 235-c)), (abs(small)*2+abs(mid)+8)/2)
			boost = boost * guard >> 5
			// Very small temporal changes only, never more than a code of drag.
			if l.step > 1 {
				d := int(l.prev[i]) - c
				if d > -6 && d < 6 {
					boost += d * (6 - abs(d)) * (40 - trust/9)
				}
			}
			v := c + ((l.work.grade[c] + boost + 128) >> 8)
			l.work.out[i] = byte(min(max(c, 235), max(min(c, 16), v)))
			box5[x] += int(l.work.h5[n1+x]) - int(l.work.h5[n2+x])
			box21[x] += int(l.work.h21[n3+x]) - int(l.work.h21[n4+x])
		}
	}
}
func parallel(fn func(int, int)) {
	const p = 3
	var wait sync.WaitGroup
	wait.Add(p - 1)
	for j := 1; j < p; j++ {
		go func() { defer wait.Done(); fn(j*height/p, (j+1)*height/p) }()
	}
	fn(0, height/p)
	wait.Wait()
}

// Analyze advances exactly the same history as Apply without modifying the
// input or rendering a picture. Alternate the two methods on distinct frames.
func (l *Filter) Analyze(src []byte) (Words, error) {
	return l.process(src, nil)
}

// Apply describes src and writes a luma-enhanced frame to dst. Both buffers
// must be exactly FrameBytes long. They may overlap. The caller supplies
// planar BT.709 YUV420p without row padding or headers.
func (l *Filter) Apply(src, dst []byte) (Words, error) {
	if len(dst) != FrameBytes {
		return Words{}, fmt.Errorf("picture: expected %d destination bytes, got %d", FrameBytes, len(dst))
	}
	return l.process(src, dst)
}

func (l *Filter) process(a, dst []byte) (words Words, err error) {
	if l == nil || len(l.prev) != pixels {
		return words, errors.New("picture: uninitialized filter")
	}
	if len(a) != FrameBytes {
		return words, fmt.Errorf("picture: expected %d input bytes, got %d", FrameBytes, len(a))
	}
	if l.step >= math.MaxInt-1 {
		return words, errors.New("picture: frame counter exhausted")
	}
	l.step++
	for j := range l.zone {
		if err := l.estimate(a, j, &words[j]); err != nil {
			return Words{}, fmt.Errorf("picture: tile %d: %w", j, err)
		}
	}
	if dst != nil {
		if l.work == nil {
			l.work = &workspace{grade: lumaCurve()}
		}
		l.render(a)
	}
	copy(l.prev, a[:pixels])
	if dst != nil {
		copy(dst[pixels:], a[pixels:])
		copy(dst[:pixels], l.work.out[:])
	}
	return words, nil
}

func (l *Filter) render(a []byte) {
	parallel(func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			p := y * width
			b := a[p : p+width]
			u, v := 0, 0
			for k := -10; k <= 10; k++ {
				val := int(b[max(k, 0)])
				v += val
				if abs(k) <= 2 {
					u += val
				}
			}
			for x := 0; x < width; x++ {
				l.work.h5[p+x] = uint16(u)
				l.work.h21[p+x] = uint16(v)
				u += int(b[min(width-1, x+3)]) - int(b[max(x-2, 0)])
				v += int(b[min(width-1, x+11)]) - int(b[max(x-10, 0)])
			}
		}
	})
	parallel(func(y0, y1 int) { l.rows(a, y0, y1) })
}
