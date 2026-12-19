// Package sim provides private instruments for the discovery lab. Neither
// the classifier nor the planner imports it.
package sim

import (
	"math/rand/v2"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

// Sensor is a comparator with a separate response for every socket.
// Zero is a reading of 0, even when the polarity is reversed.
type Sensor struct {
	Left   [5]int `json:"left"`
	Right  [5]int `json:"right"`
	Offset int    `json:"offset"`
}

func Instrument(seed int) Sensor {
	rng := rand.New(rand.NewPCG(uint64(seed), 1))
	sign := 1 - 2*(seed%2)
	var s Sensor
	for i := range s.Left {
		s.Left[i] = sign * (6 + rng.IntN(9))
		s.Right[i] = -sign * (6 + rng.IntN(9))
	}
	s.Offset = rng.IntN(49) - 24
	return s
}

func (s Sensor) Valid() bool {
	sign := 1
	if s.Left[0] < 0 {
		sign = -1
	}
	for i := range s.Left {
		l, r := sign*s.Left[i], -sign*s.Right[i]
		if l < 6 || l > 14 || r < 6 || r > 14 {
			return false
		}
	}
	return s.Offset >= -24 && s.Offset <= 24
}

func (s Sensor) Read(m [5]int, a inv.Action) int {
	if !inv.Valid(a) {
		panic("invalid placement")
	}
	total := s.Offset
	for i, mass := range m {
		switch a[i] {
		case 1:
			total += mass * s.Left[i]
		case -1:
			total += mass * s.Right[i]
		}
	}
	if total > 0 {
		return 1
	}
	return 0
}

// Bench is local to the instrument. The unknown load does not enter the
// calibration routine. The seed selects a sequence of known standards.
type Bench struct {
	Sensor Sensor `json:"sensor"`
	Masses [5]int `json:"masses"`
	Seed   int    `json:"seed"`
}

func (b Bench) Valid() bool {
	for _, mass := range b.Masses[:4] {
		if mass < 8 || mass > 24 {
			return false
		}
	}
	return b.Sensor.Valid() && b.Masses[4] >= 1 && b.Masses[4] <= 6 && b.Seed > 0 && b.Seed <= 1<<31-1
}

func (b Bench) Calibration(n int) []d.Sample {
	if n < 0 || n > 256 {
		panic("invalid calibration size")
	}
	rng := rand.New(rand.NewPCG(uint64(b.Seed), 2))
	placements := d.Actions()
	data := make([]d.Sample, n)
	for i := range data {
		s := &data[i]
		for j := range s.Mass[:4] {
			s.Mass[j] = 8 + rng.IntN(17)
		}
		s.Mass[4] = 1 + rng.IntN(6)
		s.Action = placements[rng.IntN(len(placements))]
		s.Bit = b.Sensor.Read(s.Mass, s.Action)
	}
	return data
}
