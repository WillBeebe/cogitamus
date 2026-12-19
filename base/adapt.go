package base

import (
	"errors"
	"math"
)

// Adapt lets a mind question its own inheritance. The three forecasts
// share just the answers actually observed by this mind. The weights
// are private to one conversation and never enter a training room.
func (m Model) Adapt() *Mind {
	a := m.New()
	a.mix = &mixture{weight: [3]float64{1. / 3, 1. / 3, 1. / 3}, counts: make(map[string]count)}
	return a
}

type count struct{ hits, n int }
type mixture struct {
	weight [3]float64
	counts map[string]count
	turn   int
}

// Reliance returns the weight on the learned predictor, before the next
// question. The remaining weight is shared by lifetime counts and chance.
func (m *Mind) Reliance() float64 {
	if m.mix == nil {
		return 1
	}
	return m.mix.weight[0]
}

func (b *mixture) estimates(id string, inherited float64) [3]float64 {
	c := b.counts[id]
	return [3]float64{inherited, float64(c.hits+1) / float64(c.n+2), .5}
}
func (b *mixture) average(id string, inherited float64) float64 {
	total := 0.
	for i, p := range b.estimates(id, inherited) {
		total += float64(p * b.weight[i])
	}
	return rounded(total)
}

// Update by the likelihood of this one reply, then share 1/(n+1) of
// the mass equally so a mistaken early preference remains reversible.
func (b *mixture) update(id string, turn int, hit bool, inherited float64) error {
	if turn != b.turn+1 {
		return errors.New("base: adaptation expects one answer per turn")
	}
	sum := 0.
	for i, p := range b.estimates(id, inherited) {
		if !hit {
			p = 1 - p
		}
		b.weight[i] *= p
		sum += b.weight[i]
	}
	share := 1 / float64(turn+1)
	for i, w := range b.weight {
		// Fix the representation at the update boundary for cross-CPU replay.
		b.weight[i] = math.Round((float64((1-share)*(w/sum))+share/3)*1e12) / 1e12
	}
	c := b.counts[id]
	c.n++
	if hit {
		c.hits++
	}
	b.counts[id] = c
	b.turn = turn
	return nil
}
