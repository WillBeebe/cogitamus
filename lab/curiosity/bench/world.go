// Command bench trains on one selected answer per world, then freezes the
// policy and compares it to controls on identical held-out potential answers.
package main

import (
	"math/rand/v2"
	"slices"
	"strings"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

const (
	plans       = 4
	budget      = 2
	exploration = 0.20
)

var roles = [plans]string{"brother", "cousin", "teammate", "colleague"}
var rates = map[string][plans]float64{
	"cedar": {.90, .66, .34, .10},
	"birch": {.10, .34, .66, .90},
}

type vocabulary struct {
	counts               [plans]int
	actors, items, names string
}

var training = vocabulary{
	[plans]int{2, 4, 4, 8}, "ben leo nell theo", "book camera atlas umbrella",
	"sam finn maya nora eli ada tara rory jules iris marc nellie june john amy luke " +
		"ezra jade mark kay alex ann lucy lana ursula victor rae eric oscar ethan ava aria",
}
var holdout = vocabulary{
	[plans]int{2, 3, 6, 8}, "ari kim dia jo", "compass sketchbook train raincoat",
	"lena omar paul mia esme tessa maia ruth nico henry lily david ravi noah mila sue " +
		"zara owen gabe eva max nate olga felix reese ivy bella lila otis keith uma anya",
}

type environment int

const (
	usual environment = iota
	reversal
	noSignal
)

func swap(profile string) string {
	if profile == "cedar" {
		return "birch"
	}
	return "cedar"
}

func (e environment) probability(profile, role string) float64 {
	if e == noSignal {
		return .5
	}
	if e == reversal {
		profile = swap(profile)
	}
	return rates[profile][slices.Index(roles[:], role)]
}

type prompt struct {
	profile string
	options [plans]c.Option
}

// A hidden target and an independent uniform draw precommit every answer.
// The same draw is reused when the environment's probabilities change.
type world struct {
	prompt
	target [plans]int
	draw   [plans]float64
}

func (w *world) answer(i int, e environment) string {
	o := w.options[i]
	if w.draw[i] >= e.probability(w.profile, o.Role) {
		return ""
	}
	return o.Names[w.target[i]]
}

type generator struct {
	vocabulary
	visible, identity, knowledge *rand.Rand
	nextProfile                  string
}

func stream(seed, id uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, id))
}

func newGenerator(v vocabulary, seed, base uint64) generator {
	return generator{v, stream(seed, base), stream(seed, base+1), stream(seed, base+2), ""}
}

func shuffle[T any](r *rand.Rand, xs []T) {
	r.Shuffle(len(xs), func(i, j int) { xs[i], xs[j] = xs[j], xs[i] })
}

func (g *generator) next() world {
	var w world
	// Randomize each adjacent pair. Every even checkpoint stays balanced.
	if g.nextProfile == "" {
		w.profile = []string{"cedar", "birch"}[g.visible.IntN(2)]
		g.nextProfile = swap(w.profile)
	} else {
		w.profile, g.nextProfile = g.nextProfile, ""
	}
	order, counts := roles, g.counts
	actors, items, names := strings.Fields(g.actors), strings.Fields(g.items), strings.Fields(g.names)
	shuffle(g.visible, order[:])
	shuffle(g.visible, counts[:])
	shuffle(g.visible, actors)
	shuffle(g.visible, items)
	shuffle(g.visible, names)
	for i, n := range counts {
		w.options[i] = c.Option{Actor: actors[i], Role: order[i], Item: items[i], Names: names[:n:n]}
		names = names[n:]
		w.target[i] = g.identity.IntN(n)
		w.draw[i] = g.knowledge.Float64()
	}
	return w
}

type models struct {
	personal, pooled c.Model
}

func (m *models) train(w *world, e environment, r *rand.Rand) int {
	var i int
	if r.Float64() < exploration {
		i = r.IntN(plans)
	} else {
		i = m.personal.Choose(w.profile, w.options[:])
	}
	role := w.options[i].Role
	success := w.answer(i, e) != ""
	m.personal.Observe(w.profile, role, success)
	m.pooled.Observe("all", role, success)
	return i
}

type policy func(string, []c.Option) int

func maximize(value func(string, c.Option) float64) policy {
	return func(profile string, options []c.Option) int {
		best, maxValue := -1, -1.
		for i, o := range options {
			if v := value(profile, o); v > maxValue {
				best, maxValue = i, v
			}
		}
		return best
	}
}

func (m models) policies(e environment, r *rand.Rand) map[string]policy {
	return map[string]policy{
		"learned":   m.personal.Choose,
		"cold":      maximize(func(_ string, o c.Option) float64 { return c.Bits(o) }),
		"random":    func(_ string, os []c.Option) int { return r.IntN(len(os)) },
		"pooled":    func(_ string, os []c.Option) int { return m.pooled.Choose("all", os) },
		"reversed":  func(p string, os []c.Option) int { return m.personal.Choose(swap(p), os) },
		"rate_only": maximize(func(p string, o c.Option) float64 { return m.personal.Rate(p, o.Role) }),
		"oracle":    maximize(func(p string, o c.Option) float64 { return e.probability(p, o.Role) * c.Bits(o) }),
		"zero":      nil,
	}
}

// Only public fields reach a policy. Plans are independent and models are
// frozen, so the one-question order is a prefix of the two-question order.
func (p prompt) ask(pick policy, k int) []int {
	if pick == nil {
		return nil
	}
	options := p.options[:]
	ids := []int{0, 1, 2, 3}
	asked := make([]int, k)
	for j := range k {
		i := pick(p.profile, options)
		asked[j] = ids[i]
		options = slices.Delete(options, i, i+1)
		ids = slices.Delete(ids, i, i+1)
	}
	return asked
}
