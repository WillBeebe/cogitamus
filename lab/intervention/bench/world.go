// Command bench holds the latent faults and answers outside the policy.
// The only feedback before deployment is a bounded set of unlabeled panels.
package main

import (
	"math/rand/v2"

	i "github.com/WillBeebe/cogitamus/lab/intervention"
	q "github.com/WillBeebe/cogitamus/lab/investigation"
	s "github.com/WillBeebe/cogitamus/lab/shared"
)

var advertised = [i.Count]int{96, 94, 93, 91, 88, 86, 83, 81}

type equipment struct {
	responsive, decoy int // knobs 1..4, zero means none
	rate              int
	mirror            bool
}

func setup(r *rand.Rand, condition string) equipment {
	order := r.Perm(i.Knobs)
	e := equipment{responsive: order[0] + 1, rate: 35}
	switch condition {
	case "bypassable":
	case "healthy":
		return equipment{}
	case "locked":
		e.responsive = 0
	case "weak":
		e.rate = 10
	case "decoy":
		e.decoy = order[1] + 1
	case "mirror":
		e.mirror = true
	default:
		panic("unknown condition")
	}
	return e
}

// One draw persists across every exposure of the target. Only changing
// the controlling knob bypasses its effect. A decoy adds another fault
// only in position A. In the mirror, the selected knob introduces the
// fault instead of bypassing it.
type fault struct{ common, extra bool }

func (e equipment) drawFault(r *rand.Rand) fault {
	return fault{r.IntN(100) < e.rate, r.IntN(100) < 45}
}

func (e equipment) flip(f fault, knob int, b bool) bool {
	commonPath := knob == 0 || knob != e.responsive
	if e.mirror {
		commonPath = !commonPath
	}
	sharedFlip := f.common && commonPath
	decoyFlip := knob != 0 && knob == e.decoy && !b && f.extra
	return sharedFlip != decoyFlip
}

// The private bit is fair conditional on either fault. Couple worlds by
// first sampling the bit a perfect reader at default would observe. Undo
// the default fault to obtain the latent target. This makes healthy and
// locked panels identical, and bypassable and mirror panels identical
// even for the changed settings. No latent bit enters a policy.
type target struct {
	bit bool
	f   fault
}

func (e equipment) target(r *rand.Rand) target {
	f := e.drawFault(r)
	return target{(r.IntN(2) == 1) != e.flip(f, 0, false), f}
}

func (e equipment) view(r *rand.Rand, t target, knob int, b bool) (row i.Row) {
	bit := t.bit != e.flip(t.f, knob, b)
	for j, p := range advertised {
		if bit != (r.IntN(100) >= p) {
			row[j] = 1
		}
	}
	return
}

type panels struct {
	screen  i.Screen
	check   [i.Knobs]i.Confirmation
	repeats []s.Pair
}

// Precompute all potential readings so choosing a different condition can
// never change future targets, private noise or held-out disputes. Only
// one confirmation panel per policy may leave the harness.
func (e equipment) calibrate(r *rand.Rand) panels {
	p := panels{repeats: make([]s.Pair, s.Samples)}
	for j := range p.screen {
		t := e.target(r)
		p.screen[j][0] = e.view(r, t, 0, false)
		p.screen[j][1] = e.view(r, t, 0, false)
		for k := range i.Knobs {
			p.screen[j][k+2] = e.view(r, t, k+1, false)
		}
	}
	for j := range i.ConfirmN {
		t := e.target(r)
		a, b := e.view(r, t, 0, false), e.view(r, t, 0, false)
		for k := range i.Knobs {
			p.check[k][j] = [4]i.Row{a, b, e.view(r, t, k+1, false), e.view(r, t, k+1, true)}
		}
	}
	for j := range p.repeats {
		t := e.target(r)
		p.repeats[j] = s.Pair{s.Row(e.view(r, t, 0, false)), s.Row(e.view(r, t, 0, false))}
	}
	return p
}

type menu struct {
	original, rival int
	tests           [i.Count]q.Test
}

type dispute struct {
	public menu
	truth  int
	tapes  [i.Knobs + 1]i.Row
}

func (e equipment) draw(r *rand.Rand) dispute {
	var d dispute
	names := r.Perm(3)
	d.public.original, d.public.rival = names[0], names[1]
	switch k := r.IntN(100); {
	case k < 45:
		d.truth = names[0]
	case k < 90:
		d.truth = names[1]
	default:
		d.truth = names[2]
	}
	// The persistent fault is shared by all case probes. Match private
	// errors across actions so that responses differ only by the fault.
	f := e.drawFault(r)
	order, splits := r.Perm(i.Count), r.Perm(i.Count)
	for j, slot := range order {
		test := q.Test{Origin: j + 1, Accuracy: advertised[j], Availability: 100}
		negate := r.IntN(2) == 1
		for k := range test.Yes {
			test.Yes[k] = (names[splits[j]%3] == k) != negate
		}
		d.public.tests[slot] = test
		bit := test.Yes[d.truth] != (r.IntN(100) >= advertised[j])
		for k := range d.tapes {
			if bit != e.flip(f, k, false) {
				d.tapes[k][j] = 1
			}
		}
	}
	return d
}
