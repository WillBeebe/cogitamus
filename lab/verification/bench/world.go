// Command bench compares check allocation on matched banks of instruments.
// It conditions on a replicated reversal and tests which side to trust.
// Only the scorer has access to healthy settings and downstream truth.
package main

import (
	"math/rand/v2"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
	v "github.com/WillBeebe/cogitamus/lab/verification"
)

const (
	firstSeed   = 90001
	seeds       = 128
	shifts      = 8
	disputes    = 32
	history     = 32
	budget      = 2
	probes      = 3
	reliability = 90
)

var (
	// The assignment of these percentages to family IDs is hidden and
	// redrawn per seed. Each shift has two new stations per family.
	rates      = [v.Families]int{5, 30, 50, 95}
	traffic    = [v.Stations]int{1, 1, 2, 2, 4, 4, 8, 10}
	advertised = [...]int{96, 94, 93, 91, 88, 86, 83, 81}
)

// An anonymous contrast target is separate from the later disputes.
// Its default observation is an unbiased bit. Changing the setting
// yields the opposite bit. The good setting reads this target correctly.
type contrast struct {
	alternate bool // private
	reference int  // revealed only if purchased
}

func draw(r *rand.Rand, rate, original int, scenario string) contrast {
	if scenario == "flat" {
		rate = 50
	}
	alternate := r.IntN(100) < rate
	if scenario == "shift" {
		alternate = !alternate
	}
	quality := reliability
	if scenario == "noisy" {
		quality = 60
	}
	// Keep the same error draw even if the reference copies default.
	bit := original
	if (r.IntN(100) < quality) == alternate && scenario != "shared" {
		bit ^= 1
	}
	return contrast{alternate, bit}
}

// All histories come from the original regime. Only flat lacks a family
// signal even in the historical data. Prefixes give equal coverage per
// family at every size on the learning curve.
func train(r *rand.Rand, odds [v.Families]int, scenario string) []v.Receipt {
	if scenario != "flat" {
		scenario = "stable"
	}
	past := make([]v.Receipt, 0, history*v.Families)
	for range history {
		for f, rate := range odds {
			bit := r.IntN(2)
			x := draw(r, rate, bit, scenario)
			past = append(past, v.Receipt{Family: f, Default: bit, Reference: x.reference})
		}
	}
	return past
}

// The policy sees only batch. Random order is fixed independently of
// the latent state and all readings for the allocation control.
type shift struct {
	batch   v.Batch
	private [v.Stations]contrast
	random  []int
}

func newShift(r *rand.Rand, odds [v.Families]int, scenario string) shift {
	s := shift{random: r.Perm(v.Stations)}
	families, loads := r.Perm(v.Stations), r.Perm(v.Stations)
	for j := range s.batch {
		f, bit := families[j]%v.Families, r.IntN(2)
		s.batch[j] = v.Station{Family: f, Load: traffic[loads[j]], Default: bit}
		s.private[j] = draw(r, odds[f], bit, scenario)
	}
	return s
}

// Reuse the intervention lab's three-question dispute model. The policy
// can see the test menu and only the probe answers it asks for.
type menu struct {
	original, rival int
	tests           [len(advertised)]q.Test
}

func (m *menu) investigate(read func(int) int) q.Result {
	a, err := q.NewFixed(m.original, m.rival, m.tests[:], probes, q.Active)
	if err != nil {
		panic(err)
	}
	for j := a.Next(); j >= 0; j = a.Next() {
		if err := a.Observe(read(m.tests[j].Origin - 1)); err != nil {
			panic(err)
		}
	}
	return a.Result()
}

type dispute struct {
	public menu
	truth  int
	tape   [len(advertised)]int
	invert bool
}

func newDispute(r *rand.Rand) dispute {
	var d dispute
	names := r.Perm(3)
	d.public.original, d.public.rival = names[0], names[1]
	switch u := r.IntN(100); {
	case u < 45:
		d.truth = names[0]
	case u < 90:
		d.truth = names[1]
	default:
		d.truth = names[2]
	}
	d.invert = r.IntN(100) < 35
	order, splits := r.Perm(len(advertised)), r.Perm(len(advertised))
	for j, slot := range order {
		test := q.Test{Origin: j + 1, Accuracy: advertised[j], Availability: 100}
		negate := r.IntN(2) == 1
		for k := range test.Yes {
			test.Yes[k] = (names[splits[j]%3] == k) != negate
		}
		d.public.tests[slot] = test
		if test.Yes[d.truth] != (r.IntN(100) >= advertised[j]) {
			d.tape[j] = 1
		}
	}
	return d
}

type outcomes struct {
	correct, correctChanges, falseChanges, harms, deferred, questions int
}

func (o *outcomes) record(d *dispute, a q.Result) {
	final := a.Pick
	o.questions += a.Spent
	if final < 0 {
		o.deferred++
		final = d.public.original
	}
	if final == d.truth {
		o.correct++
	}
	if final == d.public.original {
		return
	}
	if final == d.truth {
		o.correctChanges++
		return
	}
	o.falseChanges++
	if d.truth == d.public.original {
		o.harms++
	}
}

// Simulate both potential outcomes once. The bad path inverts all probes
// together on 35% of disputes. Private errors and menus are identical.
type paired struct{ good, bad outcomes }

func (p *paired) add(d *dispute) {
	good := d.public.investigate(func(i int) int { return d.tape[i] })
	bad := good
	if d.invert {
		bad = d.public.investigate(func(i int) int { return d.tape[i] ^ 1 })
	}
	p.good.record(d, good)
	p.bad.record(d, bad)
}

func evaluate(r *rand.Rand, batch v.Batch) (pairs [v.Stations]paired) {
	for i, station := range batch {
		for range station.Load {
			d := newDispute(r)
			pairs[i].add(&d)
		}
	}
	return
}
