package vinyl

import (
	"github.com/WillBeebe/cogitamus/lab/vinyl/pcm"

	"encoding/binary"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"strconv"
)

// Song plays an original four-bar phrase at 80 bpm. The seed varies the key,
// melodic answers and touch. Nothing in the optical reader receives this score.
func Song(seed int64, seconds int) []float64 {
	if seconds <= 0 {
		return nil
	}
	// MIDI pitches in eighth notes. A zero lets the last key ring.
	phrases := [4][2][8]int{
		{{69, 0, 72, 74, 0, 69, 65, 0}, {74, 0, 72, 69, 0, 67, 65, 0}},
		{{65, 0, 67, 69, 0, 65, 62, 0}, {62, 0, 65, 69, 70, 0, 65, 0}},
		{{60, 0, 65, 69, 0, 72, 74, 0}, {69, 0, 67, 65, 0, 69, 72, 0}},
		{{76, 0, 72, 67, 0, 64, 62, 0}, {72, 0, 67, 64, 0, 67, 69, 0}},
	}
	broken := [4][4]int{{53, 57, 60, 57}, {53, 58, 62, 58}, {53, 57, 60, 64}, {55, 60, 64, 60}}
	const eighth = 3 * Rate / 8
	rng := rand.New(rand.NewPCG(uint64(seed), 1))
	key := int(uint64(seed)%6) - 2
	out := make([]float64, seconds*Rate)
	for bar, start := 0, 0; start < len(out); bar, start = bar+1, start+8*eighth {
		line := phrases[bar%4][rng.IntN(2)]
		for i, note := range line {
			at := start + i*eighth
			if at >= len(out) {
				break
			}
			if i%2 == 0 {
				pluck(out[at:min(at+3*eighth, len(out))], broken[bar%4][i/2]+key, .11)
			}
			if note != 0 {
				end := at + eighth
				for j := i + 1; j < len(line) && line[j] == 0; j++ {
					end += eighth
				}
				pluck(out[at:min(end, len(out))], note+key, .82+.18*rng.Float64())
			}
		}
	}
	var peak float64
	for _, x := range out {
		peak = max(peak, math.Abs(x))
	}
	for i := range out {
		out[i] *= .8 / peak
	}
	return out
}

// The higher partials decay faster than the fundamental. Each voice tapers
// at both ends, even when the requested excerpt ends mid-note.
func pluck(dst []float64, midi int, gain float64) {
	step := 2 * math.Pi * 440 * math.Exp2(float64(midi-69)/12) / Rate
	for i := range dst {
		t := float64(i) / Rate
		phase := float64(i) * step
		attack := 1 - math.Exp(-450*t)
		release := min(1, float64(len(dst)-1-i)/(.025*Rate))
		v := math.Sin(phase) + .26*math.Exp(-4*t)*math.Sin(2*phase) + .14*math.Exp(-8*t)*math.Sin(3*phase)
		dst[i] += gain * attack * release * math.Exp(-2.5*t) * v
	}
}

// Note estimates a single dominant pitch from the most recent 10–80 ms.
// Silence and weak periodicity produce an em dash. This is a display aid.
func Note(samples []float64) string {
	const maxLag = Rate / 100
	if len(samples) < maxLag {
		return "—"
	}
	x := samples[max(0, len(samples)-Rate*80/1000):]
	var mean, energy float64
	for _, s := range x {
		mean += s
	}
	mean /= float64(len(x))
	for _, s := range x {
		energy += (s - mean) * (s - mean)
	}
	if !(energy > 1e-6*float64(len(x))) {
		return "—"
	}
	// Prefer the shortest strong period over nearly identical multiples.
	var ac [maxLag + 2]float64
	var best float64
	limit := min(maxLag, len(x)/2)
	for lag := Rate/1200 - 1; lag <= limit+1; lag++ {
		var xx, xy, yy float64
		for i, v := range x[lag:] {
			a, b := x[i]-mean, v-mean
			xx += a * a
			xy += a * b
			yy += b * b
		}
		if xx*yy > 0 {
			ac[lag] = xy / math.Sqrt(xx*yy)
			best = max(best, ac[lag])
		}
	}
	for lag := Rate / 1200; lag <= limit; lag++ {
		l, c, r := ac[lag-1], ac[lag], ac[lag+1]
		if c >= max(.68, .9*best) && c > l && c >= r {
			period := float64(lag) + .5*(l-r)/(l-2*c+r)
			midi := int(math.Round(69 + 12*math.Log2(Rate/period/440)))
			names := [...]string{"C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"}
			return names[midi%12] + strconv.Itoa(midi/12-1)
		}
	}
	return "—"
}

// WriteWAV emits mono PCM16 at Rate Hz.
func WriteWAV(w io.Writer, samples []float64) error {
	return pcm.WriteWAV(w, samples, Rate)
}

// ReadWAV accepts RIFF PCM16 mono or stereo at 8–96 kHz, up to 60 seconds
// and 32 MiB. It mixes channels equally, then resamples to Rate Hz.
func ReadWAV(r io.Reader) ([]float64, error) {
	le := binary.LittleEndian
	var h [12]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	size := le.Uint32(h[4:])
	if string(h[:4]) != "RIFF" || string(h[8:]) != "WAVE" || size < 4 || size > (32<<20)-8 {
		return nil, errors.New("expected a RIFF WAV up to 32 MiB")
	}
	body := make([]byte, size-4)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	var format, data []byte
	for len(body) != 0 {
		if len(body) < 8 {
			return nil, io.ErrUnexpectedEOF
		}
		n := int64(le.Uint32(body[4:]))
		padded := n + n%2
		if padded > int64(len(body)-8) {
			return nil, io.ErrUnexpectedEOF
		}
		switch string(body[:4]) {
		case "fmt ":
			if format != nil {
				return nil, errors.New("duplicate WAV format")
			}
			format = body[8 : 8+n]
		case "data":
			if data != nil {
				return nil, errors.New("duplicate WAV data")
			}
			data = body[8 : 8+n]
		}
		body = body[8+padded:]
	}
	if len(format) < 16 || le.Uint16(format) != 1 || le.Uint16(format[14:]) != 16 {
		return nil, errors.New("expected PCM16 WAV")
	}
	channels, rate := int(le.Uint16(format[2:])), int(le.Uint32(format[4:]))
	if channels < 1 || channels > 2 || rate < 8000 || rate > 96000 ||
		int(le.Uint16(format[12:])) != channels*2 || int(le.Uint32(format[8:])) != rate*channels*2 {
		return nil, errors.New("expected mono or stereo PCM at 8–96 kHz")
	}
	frame := channels * 2
	if len(data) < frame || len(data)%frame != 0 || len(data)/frame > 60*rate {
		return nil, errors.New("expected complete WAV frames up to 60 seconds")
	}
	return resample(data, rate, channels), nil
}

func resample(data []byte, rate, channels int) []float64 {
	at := func(i int) float64 {
		p := data[2*channels*i:]
		l := float64(int16(binary.LittleEndian.Uint16(p))) / 32768
		if channels == 1 {
			return l
		}
		r := float64(int16(binary.LittleEndian.Uint16(p[2:]))) / 32768
		return .5 * (l + r)
	}
	n := len(data) / (2 * channels)
	count := (int64(n)*Rate + int64(rate)/2) / int64(rate)
	out := make([]float64, max(1, count))
	if rate == Rate {
		for i := range out {
			out[i] = at(i)
		}
		return out
	}
	// Windowed sinc with eight lobes. Widen the filter for downsampling so
	// input above the new Nyquist frequency does not masquerade as a note.
	const phases = 1024
	var weights [8*phases + 1]float64
	weights[0] = 1
	for i := 1; i < len(weights); i++ {
		x := math.Pi * float64(i) / phases
		weights[i] = math.Sin(x) / x * math.Sin(x/8) / (x / 8)
	}
	width := max(1, float64(rate)/Rate)
	for i := range out {
		x := float64(i) * float64(rate) / Rate
		lo := max(0, int(math.Ceil(x-8*width)))
		hi := min(n-1, int(math.Floor(x+8*width)))
		var sum, total float64
		for j := lo; j <= hi; j++ {
			w := weights[int(math.Round(math.Abs(x-float64(j))*phases/width))]
			sum += at(j) * w
			total += w
		}
		out[i] = max(-1, min(1, sum/total))
	}
	return out
}
