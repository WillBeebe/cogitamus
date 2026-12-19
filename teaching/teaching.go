// Package teaching implements the deterministic baselines that matched the
// frozen listener and patch scorer. Inputs are decoded observations only.
// Applications verify the enclosing Fari frames before calling this code.
package teaching

import (
	"errors"
	"math/bits"
)

// Boundaries uses the four (x,y,label) triples of the Fari lessons v1
// exchange, an adjacent pair bracketing each axis change, x first.
type Boundaries [4][3]uint16

// Route applies the additive, modulo-three rule on the 7 by 7 grid.
// When interactions are possible, supply the owner's literal route at
// (7,7) as joint. Only queries crossing both boundaries depend on it.
// The four examples alone cannot distinguish those possible worlds.
func (b Boundaries) Route(q [2]uint16, joint *uint16) (uint16, error) {
	if q[0] < 1 || q[0] > 7 || q[1] < 1 || q[1] > 7 || joint != nil && *joint > 2 {
		return 0, errors.New("invalid routing question or joint answer")
	}
	base := int(b[0][2])
	route, crossings := base, 0
	for axis, x := range q {
		lo, hi := b[2*axis], b[2*axis+1]
		if lo[1-axis] != 0 || hi[1-axis] != 0 || hi[axis] < 2 || hi[axis] > 7 || lo[axis] != hi[axis]-1 ||
			int(lo[2]) != base || lo[2] > 2 || hi[2] > 2 || lo[2] == hi[2] {
			return 0, errors.New("expected two adjacent route changes with shared baseline")
		}
		if x >= hi[axis] {
			crossings++
			route += int(hi[2]) - base
		}
	}
	if crossings == 2 && joint != nil {
		return *joint, nil
	}
	return uint16((route + 3) % 3), nil
}

// Coverage packs outcomes on the eight public probes into one byte per
// candidate or hypothetical answer. No private grade participates.
type Coverage struct {
	Candidates [3]uint8
	Replies    [2][2]uint8
}

// Ask chooses the field with more replies exactly supported by at least
// one candidate. Equal coverage gives no preference. Return the first
// index in that case, preserving the masked-cue control.
func (c Coverage) Ask() int {
	var score [2]int
	for i, field := range c.Replies {
		for _, reply := range field {
			for _, candidate := range c.Candidates {
				if candidate == reply {
					score[i]++
					break
				}
			}
		}
	}
	if score[1] > score[0] {
		return 1
	}
	return 0
}

// Refer chooses the closest behavior to the owner's response in Hamming
// distance, resolving ties by candidate index.
func (c Coverage) Refer(field, answer int) (int, error) {
	if field < 0 || field >= len(c.Replies) || answer < 0 || answer > 1 {
		return 0, errors.New("expected binary field and answer")
	}
	reply := c.Replies[field][answer]
	index, best := 0, 9
	for i, candidate := range c.Candidates {
		if d := bits.OnesCount8(candidate ^ reply); d < best {
			index, best = i, d
		}
	}
	return index, nil
}
