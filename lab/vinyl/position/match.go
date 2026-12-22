// Package position compares visual reconstruction with recall at an inferred
// position in a known performance. The optical measurements come from vinyl.
package position

import (
	"math"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

const block = vinyl.Block

var rates = [...]int{312, 320, 328}

type cursor struct {
	start, step, shift int
}

func (c cursor) next() cursor                  { c.start += c.step; return c }
func (c cursor) available(song []float64) bool { return c.start >= 0 && c.start+c.step < len(song) }

// Position stays integral between blocks. Interpolation is confined to a
// block and uses the same time base for the trial generator and the players.
func (c cursor) at(song []float64, j int) float64 {
	p := j * c.step
	i := c.start + p/block
	return song[i] + float64(p%block)/block*(song[i+1]-song[i])
}

func (c cursor) render(song []float64) []float64 {
	pcm := make([]float64, block)
	for i := range pcm {
		pcm[i] = c.at(song, i)
	}
	return pcm
}

func (c cursor) loss(song []float64, r *vinyl.Reading) float64 {
	var cost, energy float64
	for j := 0; j < block; j += 4 {
		x, y := r.Velocity[4+j+c.shift], c.at(song, j)
		cost += (x - y) * (x - y)
		energy += x*x + y*y
	}
	if energy < 1e-6 {
		return 1
	}
	return cost / energy
}

type candidate struct {
	cursor
	costs [9]float64
	best  float64
}

type search struct {
	song            []float64
	remaining       []candidate
	ticks, observed int
	found           bool
	where           cursor
}

func newSearch(song []float64) *search {
	s := &search{song: song}
	for p := 0; p < len(song); p += block {
		for _, step := range rates {
			s.remaining = append(s.remaining, candidate{cursor: cursor{start: p, step: step}})
		}
	}
	return s
}

// An unresolved tie survives to the next frame. A winning registration alone
// cannot distinguish two copies of the same passage.
func (s *search) push(r *vinyl.Reading) {
	s.pushWithLimit(r, .12)
}

func (s *search) pushWithLimit(r *vinyl.Reading, limit float64) {
	if s.found {
		return
	}
	defer func() { s.ticks++ }()
	if !r.Valid {
		return
	}
	s.observed++
	best := math.Inf(1)
	for i := range s.remaining {
		c := &s.remaining[i]
		c.best = math.Inf(1)
		at := c.cursor
		at.start += s.ticks * at.step
		if !at.available(s.song) {
			continue
		}
		for k := range c.costs {
			at.shift = k - 4
			c.costs[k] += at.loss(s.song, r)
			if c.costs[k] < c.best {
				c.shift, c.best = at.shift, c.costs[k]
			}
		}
		best = min(best, c.best)
	}
	keep := s.remaining[:0]
	for _, c := range s.remaining {
		if !math.IsInf(c.best, 1) && c.best <= best+.05 {
			keep = append(keep, c)
		}
	}
	s.remaining = keep
	if len(keep) != 1 || s.observed < 2 || best > limit*float64(s.observed) {
		return
	}
	s.found = true
	s.where = keep[0].cursor
	s.where.start += s.ticks * s.where.step
	s.remaining = nil
}

func follow(song []float64, predicted cursor, r *vinyl.Reading) (cursor, bool) {
	if !r.Valid {
		return predicted, false
	}
	winner, best := predicted, math.Inf(1)
	for _, d := range [...]int{0, -8, 8, -16, 16} {
		for _, rate := range rates {
			c := cursor{predicted.start + d, rate, predicted.shift}
			if !c.available(song) {
				continue
			}
			if loss := c.loss(song, r); loss < best {
				winner, best = c, loss
			}
		}
	}
	if best > .12 {
		return predicted, false
	}
	return winner, true
}
