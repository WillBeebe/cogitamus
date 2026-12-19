package main

import (
	"math/rand/v2"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

const (
	onlineFirstSeed = 91001
	windows         = 8
	onlineShifts    = windows * shifts
)

var onlineModes = []string{"learned", "traffic", "random", "cold", "uncertain"}

// Each strategy owns an initially empty archive. The order and all priors
// are fixed before the first paid reference for this shift arrives.
type learner struct {
	mode string
	past []v.Receipt
}

func (l *learner) plan(b v.Batch, random []int) v.Plan {
	if l.mode == "uncertain" {
		for i := range b {
			b[i].Load = 1
		}
	}
	p := learn(l.past, b, budget)
	switch l.mode {
	case "random":
		p.Order = random[:budget]
	case "traffic":
		// Flat priors rank by load alone. Retain learned priors for deciding.
		p.Order = learn(nil, b, budget).Order
	case "cold", "uncertain", "learned":
	default:
		panic("unknown online allocation")
	}
	return p
}

// Access to the current reference bits is through this callback only.
// The simulator can therefore replay a paid bit for scoring without
// revealing unpaid bits or training on the disputed outcomes.
func (l *learner) buy(b v.Batch, random []int, read func(int) int) (v.Plan, [v.Stations]int) {
	plan := l.plan(b, random)
	var paid [v.Stations]int
	for j := range paid {
		paid[j] = -1
	}
	if len(plan.Order) > budget {
		panic("exceeded check budget")
	}
	for _, j := range plan.Order {
		if paid[j] != -1 {
			panic("duplicate check")
		}
		paid[j] = read(j)
		if paid[j] != 0 && paid[j] != 1 {
			panic("invalid reference")
		}
		if l.mode != "cold" {
			l.past = append(l.past, v.Receipt{Family: b[j].Family, Default: b[j].Default, Reference: paid[j]})
		}
	}
	return plan, paid
}

type ledger struct {
	scores
	under int
}

func (x *ledger) observe(seed int, l *learner, s shift, pairs [v.Stations]paired) {
	p, paid := l.buy(s.batch, s.random, func(j int) int { return s.private[j].reference })
	if len(p.Order) < budget {
		x.under++
	}
	for j := range s.private {
		s.private[j].reference = paid[j]
	}
	x.record(seed, p, s, pairs)
}

// Keep one whole trajectory per seed for paired differences. The windows
// share their archive, so treating them as independent would overstate
// the number of observations.
func (x *ledger) add(y *ledger) {
	x.under += y.under
	x.stations += y.stations
	x.checks += y.checks
	x.correct += y.correct
	x.correctChanges += y.correctChanges
	x.falseChanges += y.falseChanges
	x.harms += y.harms
	x.deferred += y.deferred
	x.questions += y.questions
	for i := range y.direction {
		x.direction[i] += y.direction[i]
		x.final[i] += y.final[i]
	}
}

type results map[string]*ledger

func newResults() results {
	table := results{}
	for _, mode := range onlineModes {
		table[mode] = new(ledger)
	}
	return table
}

func (r results) summary(nShifts int) map[string]any {
	table := map[string]any{}
	for name, x := range r {
		row := x.report(nShifts)
		row["under_budget_shifts"] = x.under
		table[name] = row
	}
	return map[string]any{"shifts": nShifts, "cases": nShifts * disputes, "scores": table}
}

func trajectory(seed int, bins *[windows]results) {
	r := rand.New(rand.NewPCG(uint64(onlineFirstSeed+seed), 1))
	casesRNG := rand.New(rand.NewPCG(uint64(onlineFirstSeed+seed), 2))
	odds := rates
	r.Shuffle(len(odds), func(i, j int) { odds[i], odds[j] = odds[j], odds[i] })
	policies := map[string]*learner{}
	for _, m := range onlineModes {
		policies[m] = &learner{mode: m}
	}
	for i := range onlineShifts {
		s := newShift(r, odds, "stable")
		pairs := evaluate(casesRNG, s.batch)
		for _, m := range onlineModes {
			bins[i/shifts][m].observe(seed, policies[m], s, pairs)
		}
	}
}

func online() map[string]any {
	var bins [windows]results
	for i := range bins {
		bins[i] = newResults()
	}
	for seed := range seeds {
		trajectory(seed, &bins)
	}
	total := newResults()
	var progress []map[string]any
	for i, bin := range bins {
		for m, x := range bin {
			total[m].add(x)
		}
		row := bin.summary(totalShifts)
		row["first_shift"], row["last_shift"] = 1+i*shifts, (i+1)*shifts
		progress = append(progress, row)
	}
	n := seeds * onlineShifts
	out := total.summary(n)
	out["first_seed"], out["seeds"], out["shifts_per_seed"] = onlineFirstSeed, seeds, onlineShifts
	out["budget"], out["windows"] = budget, progress
	out["history"] = "Every policy starts every seed empty. Only that policy's purchased reference bits from earlier shifts enter its archive. Cold discards them. No outcomes or free checks."
	learned := total["learned"]
	for name, x := range total {
		if x != learned {
			out["learned_minus_"+name] = map[string]any{
				"direction": minus(learned.direction, x.direction, n),
				"accuracy":  minus(learned.final, x.final, n),
			}
		}
	}
	return out
}
