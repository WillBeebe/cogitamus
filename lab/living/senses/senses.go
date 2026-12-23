// Package senses emits eight-lane observations from one decoded stream.
// Callbacks run synchronously and own the ID slice they receive.
// Discard partial output if extraction fails.
package senses

import (
	"encoding/binary"
	"errors"
	"io"
	"math"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/media/picture"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
)

const (
	window      = 2048
	hopSize     = 512
	stereoBytes = 8
	width       = 1280
	height      = 720
	stride      = 4
	sampleCount = (width / stride) * (height / stride)
	// StillInterval counts decoded frames, independent of the source frame rate.
	StillInterval = 30
)

func flatten(words []million.Word) []uint32 {
	ids := make([]uint32, 0, len(words)*million.Lanes)
	for _, w := range words {
		for _, id := range w {
			ids = append(ids, uint32(id))
		}
	}
	return ids
}

func quantize(x [million.Lanes]float64) []uint32 {
	q := make([]uint32, million.Lanes)
	for i, v := range x {
		q[i] = uint32(math.Round(max(0., min(v, 1.)) * (million.Count - 1)))
	}
	return q
}

// pcmTap retains only the real samples in the spectral analyzer's current
// centered window. The FFT's zero padding must not depress the noise floor.
type pcmTap struct {
	b [window * stereoBytes]byte
	n int
}

func (p *pcmTap) Write(b []byte) (int, error) {
	if len(b) > len(p.b)-p.n {
		return 0, errors.New("senses: spectral lookahead exceeded window")
	}
	p.n += copy(p.b[p.n:], b)
	return len(b), nil
}
func (p *pcmTap) observe(hop uint64) []uint32 {
	left := 0
	if hop < 2 {
		left = window/2 - int(hop)*hopSize
	}
	result := texture(p.b[:p.n], left)
	if hop >= 2 {
		p.n = copy(p.b[:], p.b[min(p.n, hopSize*stereoBytes):p.n])
	}
	return result
}

func texture(raw []byte, left int) []uint32 {
	frames := len(raw) / stereoBytes
	if frames == 0 {
		return make([]uint32, million.Lanes)
	}
	var energy, peak, side, d1, d2 float64
	var changes, rail int
	var prev, prevD [2]float64
	var block [8]float64
	var samples [8]int
	for i := range frames {
		var pair [2]float64
		for c := range pair {
			off := i*stereoBytes + c*4
			x := float64(math.Float32frombits(binary.LittleEndian.Uint32(raw[off:])))
			pair[c] = x
			peak = max(peak, math.Abs(x))
			if math.Abs(x) >= .999 {
				rail++
			}
			energy += x * x
			b := (i + left) / (window / len(block))
			block[b] += x * x
			samples[b]++
			if i > 0 {
				delta := x - prev[c]
				d1 += delta * delta
				if (x < 0) != (prev[c] < 0) {
					changes++
				}
				if i > 1 {
					change := delta - prevD[c]
					d2 += change * change
				}
				prevD[c] = delta
			}
			prev[c] = x
		}
		halfDiff := (pair[0] - pair[1]) * .5
		side += halfDiff * halfDiff
	}
	floor := math.Inf(1)
	for i, n := range samples {
		if n > 0 {
			floor = min(floor, block[i]/float64(n))
		}
	}
	pairs := float64(2 * max(1, frames-1))
	return quantize([8]float64{
		math.Sqrt(energy / float64(2*frames)), peak,
		math.Sqrt(side / float64(frames)), math.Sqrt(d1/pairs) * .5,
		math.Sqrt(d2/float64(2*max(1, frames-2))) * .25,
		float64(changes) / pairs, float64(rail) / float64(2*frames), math.Sqrt(floor),
	})
}

// Audio reads 44,100 Hz interleaved stereo float32 little-endian PCM.
// It emits one audio word and one independent noise word per 512-frame hop.
func Audio(r io.Reader, model base.Model, emit func(kind string, ids []uint32) error) error {
	if r == nil || emit == nil {
		return errors.New("senses: missing audio input or callback")
	}
	listener, err := spectral.NewListener(model)
	if err != nil {
		return err
	}
	tap := new(pcmTap)
	return spectral.Analyze(io.TeeReader(r, tap), func(hop uint64, w million.Word) error {
		// Advance the existing listener. The controls are not glyph IDs.
		if _, err := listener.Consume(hop, w); err != nil {
			return err
		}
		if err := emit("audio", flatten([]million.Word{w})); err != nil {
			return err
		}
		return emit("noise", tap.observe(hop))
	})
}

type lumaHistory struct {
	last  [sampleCount]byte
	ready bool
}

func (h *lumaHistory) observe(frame []byte) []uint32 {
	var sum, sumSq, dark, light, positive, negative, moved int64
	i := 0
	for y := stride / 2; y < height; y += stride {
		for x := stride / 2; x < width; x += stride {
			l := min(byte(235), max(byte(16), frame[y*width+x]))
			v := int64(l) - 16
			sum += v
			sumSq += v * v
			if l < 42 {
				dark++
			}
			if l > 217 {
				light++
			}
			if h.ready {
				d := int64(l) - int64(h.last[i])
				positive += max(0, d)
				negative += max(0, -d)
				if d > 12 || d < -12 {
					moved++
				}
			}
			h.last[i] = l
			i++
		}
	}
	h.ready = true
	const total = sampleCount * 219.
	mean := float64(sum) / total
	variance := max(0., float64(sumSq)/(total*219.)-mean*mean)
	return quantize([8]float64{
		mean, 2 * math.Sqrt(variance), float64(dark) / sampleCount, float64(light) / sampleCount,
		float64(positive+negative) / total, float64(moved) / sampleCount,
		float64(positive) / total, float64(negative) / total,
	})
}

// Keep a non-EOF read error even if it accompanies a complete frame.
func readFrame(r io.Reader, frame []byte) (int, error) {
	for n, stalls := 0, 0; n < len(frame); {
		count, err := r.Read(frame[n:])
		n += count
		if err == io.EOF {
			if n > 0 && n < len(frame) {
				return n, io.ErrUnexpectedEOF
			}
			return n, io.EOF
		}
		if err != nil {
			return n, err
		}
		if count == 0 {
			stalls++
			if stalls >= 100 {
				return n, io.ErrNoProgress
			}
		} else {
			stalls = 0
		}
	}
	return len(frame), nil
}

// Video reads unpadded 1280x720, 8-bit, limited-range BT.709 YUV420p.
// Each frame gives 144 video words, one motion word, and on frame zero and
// every StillInterval frames thereafter 144 still words from fresh history.
func Video(r io.Reader, model base.Model, emit func(kind string, ids []uint32) error) error {
	if r == nil || emit == nil {
		return errors.New("senses: missing video input or callback")
	}
	film, err := picture.New(model)
	if err != nil {
		return err
	}
	frame := make([]byte, picture.FrameBytes)
	h := new(lumaHistory)
	for i := 0; ; i++ {
		n, status := readFrame(r, frame)
		if n == 0 && status == io.EOF {
			if i == 0 {
				return errors.New("senses: empty video input")
			}
			return nil
		} else if status != nil && status != io.EOF {
			return status
		}
		words, err := film.Analyze(frame)
		if err != nil {
			return err
		}
		if err := emit("video", flatten(words[:])); err != nil {
			return err
		}
		if err := emit("motion", h.observe(frame)); err != nil {
			return err
		}
		if i%StillInterval == 0 {
			snapshot, err := picture.New(model)
			if err != nil {
				return err
			}
			words, err = snapshot.Analyze(frame)
			if err != nil {
				return err
			}
			if err := emit("still", flatten(words[:])); err != nil {
				return err
			}
		}
		if status == io.EOF {
			return nil
		}
	}
}
