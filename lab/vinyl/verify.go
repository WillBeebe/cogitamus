package vinyl

import (
	"errors"
	"math"
)

// Verifier compares a stream of advance predictions with a separate, delayed
// reference. Call Commit and Reveal serially on a single clock in seconds.
// Each sequence starts at zero. The zero value is ready to use.
type Verifier struct {
	queue     [128]prediction
	committed int
	now       float64
	lastDue   float64
	scores    Scores
	wave      waveMoments
}

type prediction struct {
	due, leadMS float64
	valid       bool
	samples     [Block]float64
}

type Check struct {
	Corr   float64 `json:"corr"`
	Valid  bool    `json:"valid"`
	LeadMS float64 `json:"leadMs"`
}

type Scores struct {
	Blocks    int     `json:"blocks"`
	Valid     int     `json:"valid"`
	Corr      float64 `json:"corr"`
	SNR       float64 `json:"snr"`
	MinLeadMS float64 `json:"minLeadMs"`
}

// Commit freezes a prediction strictly before playback. An invalid prediction
// can omit its samples. It always contributes silence at its original position.
func (v *Verifier) Commit(index int, seenAt, dueAt float64, samples []float64, valid bool) error {
	if index != v.committed {
		return errors.New("prediction out of sequence")
	}
	if v.committed-v.scores.Blocks == len(v.queue) {
		return errors.New("prediction queue full")
	}
	lead := (dueAt - seenAt) * 1000
	if !(seenAt >= v.now && seenAt < dueAt && dueAt > v.lastDue && lead <= math.MaxFloat64) {
		return errors.New("invalid prediction time or deadline")
	}
	if (valid || len(samples) != 0) && !audioBlock(samples) {
		return errors.New("invalid prediction samples")
	}
	p := &v.queue[index%len(v.queue)]
	*p = prediction{due: dueAt, leadMS: lead, valid: valid}
	if valid {
		copy(p.samples[:], samples)
	}
	v.committed++
	v.now, v.lastDue = seenAt, dueAt
	return nil
}

// Reveal consumes the oldest prediction once, at or after its deadline.
// A rejected call leaves the pending prediction and the clock unchanged.
func (v *Verifier) Reveal(index int, now float64, truth []float64) (Check, error) {
	if index != v.scores.Blocks || index >= v.committed {
		return Check{}, errors.New("reference out of sequence")
	}
	p := &v.queue[index%len(v.queue)]
	if !(now >= v.now && now >= p.due && now <= math.MaxFloat64) {
		return Check{}, errors.New("invalid or early reference time")
	}
	if !audioBlock(truth) {
		return Check{}, errors.New("invalid reference samples")
	}
	var local waveMoments
	for i, y := range truth {
		local.add(p.samples[i], y)
		v.wave.add(p.samples[i], y)
	}
	if v.scores.Blocks == 0 || p.leadMS < v.scores.MinLeadMS {
		v.scores.MinLeadMS = p.leadMS
	}
	v.scores.Blocks++
	if p.valid {
		v.scores.Valid++
	}
	v.now = now
	check := Check{Corr: local.corr(), Valid: p.valid, LeadMS: p.leadMS}
	*p = prediction{}
	return check, nil
}

// Summary scores all revealed samples as one waveform at the original timing.
// With both signals centered, the scale-invariant signal-to-noise ratio is
// r²/(1-r²). Cap it at ±120 dB to keep silence and exact matches finite.
func (v *Verifier) Summary() Scores {
	s := v.scores
	if s.Blocks == 0 {
		return s
	}
	s.Corr = v.wave.corr()
	r2 := s.Corr * s.Corr
	s.SNR = 10 * math.Log10(max(1e-12, r2)/max(1e-12, 1-r2))
	return s
}

func audioBlock(samples []float64) bool {
	if len(samples) != Block {
		return false
	}
	for _, x := range samples {
		// Float32 audio range leaves room for products and sums in float64.
		if !(math.Abs(x) <= math.MaxFloat32) {
			return false
		}
	}
	return true
}

// Online centered sums keep memory independent of the length of the record.
type waveMoments struct {
	n, meanX, meanY float64
	xx, yy, xy      float64
}

func (m *waveMoments) add(x, y float64) {
	m.n++
	dx, dy := x-m.meanX, y-m.meanY
	m.meanX += dx / m.n
	m.meanY += dy / m.n
	m.xx += dx * (x - m.meanX)
	m.yy += dy * (y - m.meanY)
	m.xy += dx * (y - m.meanY)
}

func (m waveMoments) corr() float64 {
	if m.xx <= 0 || m.yy <= 0 {
		return 0
	}
	r := m.xy / (math.Sqrt(m.xx) * math.Sqrt(m.yy))
	return max(-1, min(1, r))
}
