// Package sim holds private settings. Neither the search nor the pupil
// imports this package. Only the simulator can combine all five inputs.
package sim

import (
	"math/rand/v2"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	base "github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	old "github.com/WillBeebe/cogitamus/lab/structure/sim"
)

type Sensor struct {
	base.Sensor
	Switch []uint16 `json:"switch"`
}

func Instrument(seed int, family string) Sensor {
	var p []uint16
	atom := func(slot, minimum int) {
		p = append(p, 2, uint16(slot+1), uint16(minimum+1))
	}
	and := func() { p = append(p, 3) }
	xor := func() { p = append(p, 4) }
	switch family {
	case "linear", "composite", "triple":
		// Preserve the previous study's exact settings, including its
		// unrepresentable third input. No learner code generates these switches.
		x := old.Instrument(seed, family)
		g := x.Gate
		if g.Op == "none" {
			p = []uint16{1}
		} else {
			atom(g.A.Slot, g.A.Min)
			atom(g.B.Slot, g.B.Min)
			if g.Op == "and" {
				and()
			} else {
				xor()
			}
			if x.Extra != nil {
				atom(x.Extra.Slot, x.Extra.Min)
				xor()
			}
		}
		return Sensor{x.Sensor, p}
	case "mixed", "four", "five":
		rng := rand.New(rand.NewPCG(uint64(seed), 23))
		ids := rng.Perm(4)
		threshold := func(i int) { atom(ids[i], 12+4*rng.IntN(3)) }
		switch family {
		case "mixed":
			// Vary grouping independently of left/right polarity. Include a
			// presence condition so that a conjunction has ample observations.
			if (seed/2)%2 == 0 {
				atom(ids[0], 0)
				atom(ids[1], 12+4*rng.IntN(2))
				and()
				threshold(2)
				xor()
			} else {
				threshold(0)
				threshold(1)
				xor()
				atom(ids[2], 0)
				and()
			}
		case "four":
			// Half have a conjunction nested inside the parity calculation.
			atom(ids[0], 12)
			atom(ids[1], 12+4*rng.IntN(2))
			if (seed/2)%2 == 0 {
				and()
			} else {
				xor()
			}
			threshold(2)
			threshold(3)
			xor()
			xor()
		case "five":
			for i := range 4 {
				threshold(i)
				if i > 0 {
					xor()
				}
			}
			atom(4, 0)
			xor()
		}
	default:
		panic("unknown instrument family")
	}
	return Sensor{base.Instrument(seed), p}
}

// Valid checks an entire postfix expression on the private instrument.
// No slot can appear twice. A loose mass can only be tested for presence.
func (s Sensor) Valid() bool {
	if !s.Sensor.Valid() {
		return false
	}
	p := s.Switch
	if len(p) == 1 && p[0] == 1 {
		return true
	}
	if len(p) > 19 {
		return false
	}
	var used [5]bool
	depth := 0
	for len(p) > 0 {
		switch p[0] {
		case 2:
			if len(p) < 3 {
				return false
			}
			slot, minimum := int(p[1])-1, int(p[2])-1
			if slot < 0 || slot >= len(used) || used[slot] {
				return false
			}
			if minimum != 0 && (slot == 4 || minimum != 12 && minimum != 16 && minimum != 20) {
				return false
			}
			used[slot] = true
			depth++
			p = p[3:]
		case 3, 4:
			if depth < 2 {
				return false
			}
			depth--
			p = p[1:]
		default:
			return false
		}
	}
	return depth == 1
}

// Flips walks a validated switch backwards, separately from the
// transmitted model's forward interpreter. Only operators can end in 3
// or 4. A leaf ends in 1, 13, 17 or 21 (minimum mass plus one).
func (s Sensor) Flips(m [5]int, a inv.Action) bool {
	if len(s.Switch) == 1 {
		return false
	}
	var load [5]int
	for i, side := range a {
		if side != 0 {
			load[i] = m[i]
		}
	}
	value, _ := backward(s.Switch, load)
	return value
}

func backward(p []uint16, load [5]int) (bool, []uint16) {
	n := len(p)
	op := p[n-1]
	if op != 3 && op != 4 {
		v := load[p[n-2]-1]
		return v > 0 && v >= int(op)-1, p[:n-3]
	}
	right, rest := backward(p[:n-1], load)
	left, rest := backward(rest, load)
	if op == 3 {
		return left && right, rest
	}
	return left != right, rest
}

func (s Sensor) Read(m [5]int, a inv.Action) int {
	bit := s.Sensor.Read(m, a)
	if s.Flips(m, a) {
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
