// Package forgetting estimates how much of a teacher's paid history
// still describes the next lesson. The archive is append-only. Relevance
// is a distribution over suffixes, maintained independently per teacher.
package forgetting

import (
	"errors"
	"math"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"github.com/WillBeebe/cogitamus/review"
)

const (
	visits = s.Rounds * s.Budget / s.Teachers
	hazard = 0.10
	scale  = 1_000_000
)

// Slot k describes a current run of k paid observations. A run starts
// with a Beta(1,2) prior on model vs balance disagreement.
type history struct {
	size   int
	mass   [visits + 1]float64
	misses [visits + 1]int
}

type Memory struct {
	archive s.Memory
	records [s.Teachers]history
	round   int
}

type Verdict struct {
	s.Verdict
	// Forecast before this round. Store probabilities and expected
	// lengths in millionths, so both machines log comparable integers.
	Probability [s.Teachers]int `json:"probability"`
	Retained    [s.Teachers]int `json:"retained"`
	Length      [s.Teachers]int `json:"length"`
}

func (h *history) mean(k int) float64 {
	return float64(1+h.misses[k]) / float64(3+k)
}

// Each candidate continuation pays its own one-step prediction loss.
// A new run can start at this observation. Marginalize all possible
// previous lengths into that one branch. No wall clock or switch label.
func (m *Memory) observe(teacher int, bit bool) {
	h := &m.records[teacher]
	value := 0
	if bit {
		value = 1
	}
	if h.size == 0 {
		h.size, h.mass[1], h.misses[1] = 1, 1, value
		return
	}
	likelihood := func(k int) float64 {
		p := h.mean(k)
		if bit {
			return p
		}
		return 1 - p
	}
	start := hazard * likelihood(0)
	total := start
	for k := h.size; k >= 1; k-- {
		w := (1 - hazard) * h.mass[k] * likelihood(k)
		h.mass[k+1], h.misses[k+1] = w, h.misses[k]+value
		total += w
	}
	h.mass[1], h.misses[1] = start, value
	h.size++
	for k := 1; k <= h.size; k++ {
		h.mass[k] /= total
	}
}

func units(x float64) int { return int(math.Floor(scale*x + 0.5)) }

func (m *Memory) forecast(mode string, teacher int) (probability, retained, length int) {
	h := &m.records[teacher]
	if h.size == 0 {
		return units(h.mean(0)), 0, 0
	}
	if mode == "adaptive" {
		p, expected := hazard*h.mean(0), 0.
		for k := 1; k <= h.size; k++ {
			p += (1 - hazard) * h.mass[k] * h.mean(k)
			expected += float64(k) * h.mass[k]
		}
		return units(p), units(h.mass[h.size]), units(expected)
	}
	k := h.size
	if mode == "four" {
		k = min(4, k)
	}
	if k == h.size {
		retained = scale
	}
	return units(h.mean(k)), retained, k * scale
}

// Hold spending fixed across policies, isolating the effect of memory.
// The earlier lab's round robin guarantees sixteen checks per teacher.
func (m *Memory) Plan(round int, lessons [s.Teachers]u.Lesson) s.Plan {
	return m.archive.Plan("rotate", round, lessons)
}

func (m *Memory) Finish(mode string, p s.Plan, lessons [s.Teachers]u.Lesson, checked [s.Budget]d.Sample) (Verdict, error) {
	if (mode != "full" && mode != "four" && mode != "adaptive") || m.round >= s.Rounds || p != m.Plan(m.round, lessons) {
		return Verdict{}, errors.New("invalid forgetting policy or out-of-order plan")
	}
	// Reuse the original learner's validation and score computation for
	// the two known loads. It mutates only the lifetime counts on success.
	base, err := m.archive.Finish(p, lessons, checked)
	if err != nil {
		return Verdict{}, err
	}
	v := Verdict{Verdict: base}
	for j := range s.Teachers {
		v.Probability[j], v.Retained[j], v.Length[j] = m.forecast(mode, j)
		v.Reverse[j] = review.LikelyDisagreement(v.Probability[j])
	}
	for k, j := range p.Picks {
		v.Reverse[j] = v.Disagree[k]
		m.observe(j, v.Disagree[k])
	}
	m.round++
	return v, nil
}
