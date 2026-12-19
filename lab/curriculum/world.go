// Command curriculum runs a fixed-budget study of experiment selection.
// Hidden sensors, potential measurements and assessment worlds live only
// in this lab. The exported learner owns neither a simulator nor a scorer.
package main

import (
	"math"
	"math/rand/v2"
	"sync"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

const (
	generations = 8
	worlds      = 128
	units       = 8
	calibration = 4
)

type panel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Seed        int    `json:"seed"`
}

var conditions = []panel{
	{"shared", "Shared direction", "Each family shares one direction. Polarity and offset vary between sensors.", 23170000},
	{"replication", "Replication", "Fresh training families and unseen sensors drawn under the same rules.", 24170000},
	{"shift", "Unfamiliar sensors", "Directions fall between model bins. Offsets vary continuously and the light is noisier.", 25170000},
	{"unrelated", "Unrelated sensors", "Every sensor draws an independent direction, including those used for assessment.", 26170000},
}

type sensor struct{ x, y, offset, slope, noise float64 }
type factory struct {
	angle float64
	mode  string
	seed  uint64
}

func newFactory(p panel, i int) factory {
	seed := uint64(p.Seed + i)
	angle := float64(rand.New(rand.NewPCG(seed, 1)).IntN(c.Directions))
	if p.ID == "shift" {
		angle += .5
	}
	return factory{math.Pi * angle / c.Directions, p.ID, seed}
}

// Sensor identities use streams distinct from their reading noise and
// the two random practice policies. Calibration never advances training.
func (f factory) unit(stream int) sensor {
	r := rand.New(rand.NewPCG(f.seed, uint64(stream)))
	angle := f.angle
	if f.mode == "unrelated" {
		angle = math.Pi * float64(r.IntN(c.Directions)) / c.Directions
	}
	sign := float64(r.IntN(2)*2 - 1)
	s := sensor{sign * math.Cos(angle), sign * math.Sin(angle), float64(r.IntN(3)-1) * .45, 5, .05}
	if f.mode == "shift" {
		s.offset = 1.4*r.Float64() - .7
		s.slope = 4
		s.noise = .1
	}
	return s
}

func (s sensor) read(x, y, u float64) int {
	z := s.x*x + s.y*y + s.offset
	if u < s.noise+(1-2*s.noise)/(1+math.Exp(-s.slope*z)) {
		return 1
	}
	return 0
}

// Each policy sees exactly one potential outcome per row. A repeated
// setting on a later row always costs another reading.
type instrument [c.Budget][c.Settings]int

func (f factory) practice(g int) (a instrument) {
	s := f.unit(100 + g)
	r := rand.New(rand.NewPCG(f.seed, uint64(200+g)))
	for t := range a {
		for j := range a[t] {
			a[t][j] = s.read(float64(j/3-1), float64(j%3-1), r.Float64())
		}
	}
	return a
}

type assessment struct {
	corners  [calibration]memoria.Event
	outcomes [16]int
}

func interior(i int) (float64, float64) {
	return float64(i/4)*.5 - .75, float64(i%4)*.5 - .75
}

var tests [16]c.Likelihood

func init() {
	for i := range tests {
		x, y := interior(i)
		tests[i] = c.Dials(x, y)
	}
}

func (f factory) assessments() (all [units]assessment) {
	for i := range all {
		s := f.unit(1000 + i)
		r := rand.New(rand.NewPCG(f.seed, uint64(2000+i)))
		for j, cell := range []int{0, 2, 6, 8} {
			x, y := cell/3, cell%3
			all[i].corners[j] = memoria.Event{X: x, Y: y, Bit: s.read(float64(x-1), float64(y-1), r.Float64())}
		}
		for j := range tests {
			x, y := interior(j)
			all[i].outcomes[j] = s.read(x, y, r.Float64())
		}
	}
	return all
}

type score struct {
	loss float64
	hits int
}

func evaluate(p c.Prior, all *[units]assessment) score {
	var a score
	for _, test := range all {
		m, err := c.New(p)
		if err != nil {
			panic(err)
		}
		for _, e := range test.corners {
			if err := m.Observe(e); err != nil {
				panic(err)
			}
		}
		for j, bit := range test.outcomes {
			prob := round(m.Forecast(&tests[j]))
			if (prob >= .5) == (bit == 1) {
				a.hits++
			}
			d := prob - float64(bit)
			a.loss += float64(d * d)
		}
	}
	a.loss /= units * 16
	return a
}

func parallel(n int, run func(int)) {
	var group sync.WaitGroup
	slots := make(chan int, 6)
	for i := range n {
		slots <- i
		group.Go(func() { defer func() { <-slots }(); run(i) })
	}
	group.Wait()
}
