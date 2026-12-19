// Package sim is the private instrument. Only the evaluator and the
// scale receive its settings. No gate or gain is in a calibration row.
package sim

import (
	"math/rand/v2"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	base "github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
)

type Sensor struct {
	base.Sensor
	Gate s.Gate `json:"gate"`
	// One more XOR input, outside the search space. Stress tests only.
	Extra *s.Atom `json:"extra,omitempty"`
}

func Instrument(seed int, family string) Sensor {
	sensor := Sensor{Sensor: base.Instrument(seed)}
	rng := rand.New(rand.NewPCG(uint64(seed), 17))
	slots := rng.Perm(5)
	g := s.Gate{}
	switch family {
	case "linear":
		g.Op = "none"
	case "loose":
		g.Op = "one"
		g.A.Slot = 4
	case "threshold":
		g.Op = "one"
		g.A = s.Atom{Slot: rng.IntN(4), Min: 12 + 4*rng.IntN(3)}
	case "composite":
		g.A.Slot, g.B.Slot = min(slots[0], slots[1]), max(slots[0], slots[1])
		// Alternate operators independently of the comparator's polarity.
		// AND with two rare predicates would almost never fire. Use one
		// threshold and one presence check for this condition.
		if (seed/2)%2 == 0 {
			g.Op = "and"
			g.A.Min = 12 + 4*rng.IntN(2)
			if g.B.Slot < 4 && rng.IntN(2) == 0 {
				g.A.Min, g.B.Min = 0, g.A.Min
			}
		} else {
			g.Op = "xor"
			g.A.Min = 12 + 4*rng.IntN(3)
			if g.B.Slot < 4 {
				g.B.Min = 12 + 4*rng.IntN(3)
			}
		}
	case "triple":
		g.Op = "xor"
		p := rng.Perm(4)
		g.A = s.Atom{Slot: min(p[0], p[1]), Min: 16}
		g.B = s.Atom{Slot: max(p[0], p[1]), Min: 16}
		sensor.Extra = &s.Atom{Slot: p[2], Min: 16}
	default:
		panic("unknown family")
	}
	sensor.Gate = g
	return sensor
}

// Signed demonstrations accept ordinary devices only.
func (sensor Sensor) Valid() bool {
	return sensor.Sensor.Valid() && sensor.Extra == nil && sensor.Gate.Valid()
}

// Compute the physical switch directly, independently of the learner,
// bytecode decoder and predictor. Zero denotes an unoccupied socket.
func (sensor Sensor) Flips(m [5]int, a inv.Action) bool {
	var load [5]int
	for i, side := range a {
		if side != 0 {
			load[i] = m[i]
		}
	}
	g := sensor.Gate
	x := load[g.A.Slot] > 0 && load[g.A.Slot] >= g.A.Min
	y := load[g.B.Slot] > 0 && load[g.B.Slot] >= g.B.Min
	switch g.Op {
	case "none":
		return false
	case "one":
		return x
	case "and":
		return x && y
	case "xor":
		flipped := x != y
		if z := sensor.Extra; z != nil && load[z.Slot] >= z.Min {
			flipped = !flipped
		}
		return flipped
	}
	panic("unknown switch")
}

func (sensor Sensor) Read(m [5]int, a inv.Action) int {
	bit := sensor.Sensor.Read(m, a)
	if sensor.Flips(m, a) {
		return 1 - bit
	}
	return bit
}

type Bench struct {
	Sensor Sensor `json:"sensor"`
	Masses [5]int `json:"masses"`
	Seed   int    `json:"seed"`
}

func (b Bench) Valid() bool {
	return b.Sensor.Valid() && (base.Bench{Sensor: b.Sensor.Sensor, Masses: b.Masses, Seed: b.Seed}).Valid()
}

func (b Bench) Calibration(n int) []d.Sample {
	rows := (base.Bench{Sensor: b.Sensor.Sensor, Seed: b.Seed}).Calibration(n)
	for i, row := range rows {
		if b.Sensor.Flips(row.Mass, row.Action) {
			rows[i].Bit ^= 1
		}
	}
	return rows
}
