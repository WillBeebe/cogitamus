// Package learn grows expressions from calibration rows alone. None of
// the search, expansion or stopping code has access to the instrument.
package learn

import (
	"math"
	"math/bits"
	"slices"
	"sync"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	r "github.com/WillBeebe/cogitamus/lab/recursive"
)

type expr struct {
	code        []uint16
	slots       uint
	op          uint16
	left, right int
}

// Index children in earlier layers. Operators are associative and
// commutative. Sort siblings by first slot and flatten equal operators
// to the right, so e.g. the six orderings of A xor B xor C occur once.
type layer struct {
	nodes []expr
	start int
}

var layers [r.Slots + 1]struct {
	once sync.Once
	layer
}

func grammar(n int) layer {
	x := &layers[n]
	x.once.Do(func() {
		if n == 1 {
			x.nodes = []expr{{code: []uint16{r.Off}, op: r.Off}}
			for slot := range 5 {
				for _, min := range []uint16{0, 12, 16, 20} {
					if slot != 4 || min == 0 {
						x.nodes = append(x.nodes, expr{code: []uint16{r.Test, uint16(slot + 1), min + 1}, slots: 1 << slot, op: r.Test})
					}
				}
			}
			return
		}
		old := grammar(n - 1).nodes
		x.start = len(old)
		x.nodes = slices.Clone(old)
		for k := 1; k < n; k++ {
			a, b := grammar(k), grammar(n-k)
			for i := max(1, a.start); i < len(a.nodes); i++ {
				l := a.nodes[i]
				for j := max(1, b.start); j < len(b.nodes); j++ {
					h := b.nodes[j]
					if l.slots&h.slots != 0 || bits.TrailingZeros(l.slots) >= bits.TrailingZeros(h.slots) {
						continue
					}
					for _, op := range []uint16{r.And, r.Xor} {
						if l.op == op {
							continue
						}
						code := slices.Concat(l.code, h.code, []uint16{op})
						x.nodes = append(x.nodes, expr{code, l.slots | h.slots, op, i, j})
					}
				}
			}
		}
	})
	return x.layer
}

// The screen ranks corrected labels by squared projection onto the
// feature space of the linear comparator. Orthonormalize the 11 columns
// just once per instrument. Quantize the basis before comparing scores.
// Block tables sum 8 signed contributions at once, for any pattern of
// flip bits. No operation here depends on the monitoring rows.
const train = 144

type block [11]int32
type screen [][256]block

func projections(rows []d.Sample) screen {
	if len(rows) == 0 || len(rows) > train || len(rows)%8 != 0 {
		panic("expected complete blocks of up to 144 standards")
	}
	var q [11][train]float64
	for i, x := range rows {
		for j, v := range x.Action {
			if v == 1 {
				q[2*j][i] = float64(x.Mass[j])
			}
			if v == -1 {
				q[2*j+1][i] = float64(x.Mass[j])
			}
		}
		q[10][i] = 10
	}
	tab := make(screen, len(rows)/8)
	for j := range q {
		for k := 0; k < j; k++ {
			dot := 0.0
			for i, v := range q[j] {
				dot += float64(v * q[k][i])
			}
			for i := range q[j] {
				q[j][i] -= float64(dot * q[k][i])
			}
		}
		norm := 0.0
		for _, v := range q[j] {
			norm += float64(v * v)
		}
		if norm < 1e-12 {
			clear(q[j][:])
			continue
		}
		norm = math.Sqrt(norm)
		for i := range q[j] {
			q[j][i] /= norm
		}
		for b := range tab {
			var chunk [8]int32
			for z := range chunk {
				i := b*8 + z
				chunk[z] = int32(math.Round(q[j][i]*100000)) * int32(2*rows[i].Bit-1)
				tab[b][0][j] += chunk[z]
			}
			for mask := 1; mask < 256; mask++ {
				tab[b][mask][j] = tab[b][mask&(mask-1)][j] - 2*chunk[bits.TrailingZeros(uint(mask))]
			}
		}
	}
	return tab
}

type flips [3]uint64

func (tab screen) score(f flips) int64 {
	var sums block
	for i := range tab {
		terms := &tab[i][byte(f[i/8]>>(8*(i%8)))]
		for j := range sums {
			sums[j] += terms[j]
		}
	}
	var fit int64
	for _, v := range sums {
		fit += int64(v) * int64(v)
	}
	return fit
}

type candidate struct {
	index int
	score int64
}

const finalists = 40

// Reuse the truth vectors of the two smaller subtrees. The shortlist
// keeps earlier candidates on ties. Every stage is opened on demand.
func shortlist(g layer, mask []flips, tab screen, rows []d.Sample) ([]candidate, []flips) {
	start := len(mask)
	mask = append(mask, make([]flips, len(g.nodes)-start)...)
	best := make([]candidate, 0, finalists)
	for i := start; i < len(mask); i++ {
		x := g.nodes[i]
		f := &mask[i]
		switch x.op {
		case r.Test:
			m := r.Model{Program: x.code}
			for j, s := range rows {
				if m.Active(s.Mass, s.Action) {
					f[j/64] |= 1 << (j % 64)
				}
			}
		case r.And:
			for j := range f {
				f[j] = mask[x.left][j] & mask[x.right][j]
			}
		case r.Xor:
			for j := range f {
				f[j] = mask[x.left][j] ^ mask[x.right][j]
			}
		}
		score := tab.score(*f)
		if len(best) == finalists {
			if score <= best[finalists-1].score {
				continue
			}
			best = best[:finalists-1]
		}
		j := len(best)
		for j > 0 && score > best[j-1].score {
			j--
		}
		best = slices.Insert(best, j, candidate{i, score})
	}
	return best, mask
}

// Programs returns the top forty reversal expressions in each size band.
// The independent receiver can use all five slots locally. The original
// four-slot teacher and its version 2 payload retain their existing limit.
func Programs(rows []d.Sample, limit int) [][]uint16 {
	if limit < 2 || limit > r.Slots {
		panic("unsupported expression size")
	}
	tab := projections(rows)
	masks := make([]flips, 0, len(grammar(limit).nodes))
	out := make([][]uint16, 0, (limit-1)*finalists)
	for n := 2; n <= limit; n++ {
		g := grammar(n)
		best, next := shortlist(g, masks, tab, rows)
		masks = next
		for _, c := range best {
			out = append(out, slices.Clone(g.nodes[c.index].code))
		}
	}
	return out
}
