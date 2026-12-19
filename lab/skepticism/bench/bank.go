// The benchmark alone sees unpurchased samples, faults and key locations.
// Each instrument gets two fits, one on clean bits and one on their inverse.
// Schedule replay selects between cached potential outcomes after fitting.
package main

import (
	"math/rand/v2"
	"runtime"
	"sync"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
)

const (
	n            = s.Teachers
	size         = n * s.Rounds
	schedules    = 128
	base         = 3_170_000
	fresh        = 4_170_000
	sampleOffset = 200_000
)

type instrument struct {
	lessons [2]u.Lesson
	row     d.Sample
	// [training orientation][receiver reversal] -> hits out of four
	hits [2][2]int
}
type bank [size]instrument

// Correct the response orientation, preserving the predicate and all
// eleven coefficients, including the convention that a zero score means 0.
type corrected struct{ u.Model }

func (m corrected) Score(masses [5]int, a inv.Action) int { return 1 - m.Model.Score(masses, a) }

func keys(sensor sim.Sensor, kit inv.Kit, m d.Scorer) int {
	plan := d.Design(kit, m)
	correct := 0
	for key := range kit.Tare {
		mass := [5]int{4: kit.Weight}
		copy(mass[:], kit.Tare[:])
		mass[key] += 6
		first := sensor.Read(mass, plan.First)
		second := sensor.Read(mass, plan.Next[first])
		v := d.Evaluate(kit, m, plan, [2]int{first, second})
		if v.Pick == key {
			correct++
		} // including no credit for deferral
	}
	return correct
}

func fit(seed int) instrument {
	b := sim.Bench{Sensor: sim.Instrument(seed, "four"), Seed: seed}
	rows := b.Calibration(256)
	var x instrument
	b.Seed += sampleOffset
	x.row = b.Calibration(1)[0]
	for _, r := range rows {
		if r.Mass == x.row.Mass && r.Action == x.row.Action {
			panic("duplicate calibration input")
		}
	}
	rng := rand.New(rand.NewPCG(uint64(seed), 3))
	var kit inv.Kit
	for j := range kit.Tare {
		kit.Tare[j] = 8 + rng.IntN(11)
	}
	kit.Weight = 1 + rng.IntN(6)
	kit.Claim = rng.IntN(4)
	for flip := range 2 {
		if flip == 1 {
			for j := range rows {
				rows[j].Bit ^= 1
			}
		}
		teacher := u.Teach(rows, true)
		t, err := teacher.Tokens()
		if err != nil {
			panic(err)
		}
		l, err := u.Decode(t)
		if err != nil {
			panic(err)
		}
		x.lessons[flip] = l
		x.hits[flip] = [2]int{keys(b.Sensor, kit, l.Model), keys(b.Sensor, kit, corrected{l.Model})}
	}
	return x
}

func prepare(first int) *bank {
	pool := new(bank)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 10) {
		workers.Go(func() {
			for j := range jobs {
				pool[j] = fit(first + j)
			}
		})
	}
	for j := range pool {
		jobs <- j
	}
	close(jobs)
	workers.Wait()
	return pool
}

// The board and the independent balance get disjoint parts of this fixture.
// It has no fault flags, latent rates, future rewards or random seeds.
type inputs struct {
	Lessons [n]u.Lesson `json:"lessons"`
	Checks  [n]d.Sample `json:"checks"`
}
type scene struct {
	inputs
	Rates    [n]int        `json:"rates"`
	Inverted [n]bool       `json:"inverted"`
	Disagree [n]bool       `json:"disagree"`
	Keep     [n]int        `json:"keep"`
	Flip     [n]int        `json:"flip"`
	Random   [s.Budget]int `json:"-"`
}
type episode [s.Rounds]scene

// Position in the shuffled pool is unrelated to teacher identity. Separate
// streams preserve instruments, fault draws and control purchases across
// scenarios, even when identities change. Cases never repeat in one episode.
func schedule(pool *bank, seed int, scenario string) *episode {
	rng := func(stream uint64) *rand.Rand { return rand.New(rand.NewPCG(uint64(seed), stream)) }
	order := rng(71).Perm(size)
	ids, errors, noise, random := rng(72), rng(73), rng(74), rng(75)
	slot := ids.Perm(n)
	rates := [n]int{5, 5, 5, 5, 50, 50, 95, 95}
	// Independent schedule streams keep old studies and paired fault
	// draws unchanged. Slot IDs are randomly permuted among teachers.
	drift := rng(77)
	onset := [2]int{16 + drift.IntN(8), 32 + drift.IntN(8)}
	if drift.IntN(2) == 1 {
		onset[0], onset[1] = onset[1], onset[0]
	}
	var spike [n]int
	for j := range n {
		spike[j] = j/2 + 4*(4+drift.IntN(8))
	}
	// The transfer test has off-grid rates and four independent onsets.
	var starts [n]int
	if scenario == "unfamiliar" {
		rates = [n]int{8, 12, 16, 22, 38, 61, 79, 88}
		for j := range starts {
			starts[j] = 12 + drift.IntN(28)
		}
	}
	sceneList := new(episode)
	for i := range sceneList {
		if scenario == "shuffle" && i > 0 {
			slot = ids.Perm(n)
		}
		perm := random.Perm(n)
		r := &sceneList[i]
		copy(r.Random[:], perm)
		for j := range n {
			id := slot[j]
			if scenario == "change" && i >= s.Rounds/2 {
				id = (id + n/2) % n
			}
			rate := rates[id]
			if (scenario == "partial" || scenario == "repeat") && (id == 0 || id == 6) {
				age := i - onset[id/6]
				if age >= 0 && (scenario == "partial" || age < 20) {
					rate = 100 - rate
				}
			}
			if scenario == "unfamiliar" && (id == 0 || id == 2 || id == 6 || id == 7) && i >= starts[id] {
				rate = 100 - rate
			}
			if scenario == "clean" {
				rate = 0
			}
			r.Rates[j] = rate
			x := &pool[order[i*n+j]]
			v := 0
			if errors.IntN(100) < rate {
				v = 1
			}
			r.Inverted[j] = v == 1
			r.Lessons[j] = x.lessons[v]
			r.Checks[j] = x.row
			if (scenario == "noise" && noise.IntN(100) < 10) || (scenario == "transient" && i == spike[j]) {
				r.Checks[j].Bit ^= 1
			}
			r.Disagree[j] = s.Disagrees(r.Lessons[j], r.Checks[j])
			r.Keep[j], r.Flip[j] = x.hits[v][0], x.hits[v][1]
		}
	}
	return sceneList
}
