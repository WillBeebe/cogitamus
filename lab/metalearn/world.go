// Command metalearn tests transfer of a prior over which experiments to
// run and how to use the answers. All latent causes live in this lab.
package main

import (
	"math/rand/v2"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

const (
	generations = 8
	worlds      = 256
	units       = 24
	prompts     = 16
)

type panel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Seed        int    `json:"seed"`
}

var conditions = []panel{
	{"stable", "Stable", "Each context has a different favorite. It drives 80% of new devices.", 34190000},
	{"replication", "Replication", "A new population with the same rules, fresh practice and fresh assessments.", 35190000},
	{"reversal", "Reversal", "After generation four, every context changes its favorite. Atlas gets no warning.", 36190000},
	{"shift", "Shift", "The three inputs matter 60%, 30% and 10% of the time. Readings are noisier than Atlas expects.", 37190000},
	{"null", "No pattern", "Every device draws its input independently and uniformly. Context is useless.", 38190000},
}

type school struct {
	seed     uint64
	panel    string
	favorite [3]int
}

func stream(seed uint64, n int) *rand.Rand { return rand.New(rand.NewPCG(seed, uint64(n))) }
func newSchool(p panel, i int) school {
	seed := uint64(p.Seed + i)
	order := stream(seed, 1).Perm(3)
	return school{seed, p.ID, [3]int(order)}
}

func (s school) leader(c int, changed bool) int {
	favorite := s.favorite[c]
	if changed && s.panel == "reversal" {
		favorite = (favorite + 1) % 3
	}
	return favorite
}

type device struct {
	active int
	sign   float64
	noise  float64
}

func (s school) device(c int, changed bool, r *rand.Rand) device {
	a := s.leader(c, changed)
	noise := .1
	if s.panel == "null" {
		a = r.IntN(3)
	} else {
		p := r.IntN(10)
		threshold := 8
		if s.panel == "shift" {
			threshold, noise = 6, .15
		}
		if p == 9 {
			a = (a + 2) % 3
		} else if p >= threshold {
			a = (a + 1) % 3
		}
	}
	return device{a, float64(2*r.IntN(2) - 1), noise}
}

func (d device) light(x [3]float64, r *rand.Rand) int {
	if r.Float64() < .5+(.5-d.noise)*d.sign*x[d.active] {
		return 1
	}
	return 0
}

// Every action has an independent noise draw. Policies that make the same
// choice get exactly the same bit. The learner never receives this table.
type opportunity struct {
	context, reference int
	replies            [3]int
	randomProbe        int
}

func (d device) offer(c int, r *rand.Rand, randomProbe int) opportunity {
	x := [3]float64{1, 1, 1}
	o := opportunity{context: c, reference: d.light(x, r), randomProbe: randomProbe}
	for j := range o.replies {
		x[j] = -1
		o.replies[j] = d.light(x, r)
		x[j] = 1
	}
	return o
}

type practiceSet [generations][m.Tasks]opportunity

func (s school) practice() (set practiceSet) {
	for g := range set {
		r := stream(s.seed, 100+g)
		ids := stream(s.seed, 200+g).Perm(m.Tasks)
		fallback := stream(s.seed, 300+g)
		for i, id := range ids {
			c := id % 3
			set[g][i] = s.device(c, g >= generations/2, r).offer(c, r, fallback.IntN(3))
		}
	}
	return
}

type testCase struct {
	opportunity
	inputs   [prompts][3]float64
	outcomes [prompts]int
}
type exam [units]testCase

func (s school) assessment(changed bool) (cases exam) {
	// Reuse context, polarity, noise and prompts across a reversal.
	// Only the favored channel changes.
	r := stream(s.seed, 1000)
	fallback := stream(s.seed, 2000)
	questions := stream(s.seed, 3000)
	for i := range cases {
		c := i % 3
		d := s.device(c, changed, r)
		t := &cases[i]
		t.opportunity = d.offer(c, r, fallback.IntN(3))
		for j := range t.inputs {
			for k := range t.inputs[j] {
				t.inputs[j][k] = [4]float64{-.9, -.3, .3, .9}[questions.IntN(4)]
			}
			t.outcomes[j] = d.light(t.inputs[j], questions)
		}
	}
	return
}
