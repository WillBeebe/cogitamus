// The verifier experiment pays for each source separately, even when both
// check the same target. Only the scorer can tell who was actually wrong.
package main

import (
	"math/rand/v2"
	"slices"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

const (
	verifierSeed = 93001
	holdoutSeed  = 94001
	thirdQuality = 80
	copyPercent  = 75
)

var verifierConditions = []string{"stable", "shared", "partial", "both", "improved"}

type verifierDesign struct {
	first int
	modes []string
}

func designFor(holdout bool) verifierDesign {
	d := verifierDesign{first: verifierSeed, modes: []string{"primary", "third", "split", "streak", "audit"}}
	if holdout {
		d.first = holdoutSeed
		d.modes = append(d.modes, "guarded")
	}
	return d
}

// Use the original family, station and dispute draws unchanged. Separate
// streams prevent any source purchase from advancing another source's tape.
type verifierWorld struct {
	r, cases, noise, copyDraw *rand.Rand
	odds                      [v.Families]int
}

func newVerifierWorld(seed int) verifierWorld {
	r, cr, odds := world(seed)
	return verifierWorld{
		r: r, cases: cr, odds: odds,
		noise:    rand.New(rand.NewPCG(uint64(seed), 3)),
		copyDraw: rand.New(rand.NewPCG(uint64(seed), 4)),
	}
}

type verifierShift struct {
	shift
	third [v.Stations]int
}

func (w *verifierWorld) draw(name string, step int) verifierShift {
	odds := w.odds
	if step < changeShift {
		name = "stable"
	}
	if name == "improved" {
		for i := range odds {
			odds[i] = 5
		}
	}
	s := verifierShift{shift: newShift(w.r, odds, "stable")}
	for j, b := range s.batch {
		// Draw both coins in every condition, including on copied trials.
		s.third[j] = b.Default
		if (w.noise.IntN(100) < thirdQuality) == s.private[j].alternate {
			s.third[j] ^= 1
		}
		copyHere := w.copyDraw.IntN(100) < copyPercent
		if name == "shared" || name == "both" || name == "partial" && copyHere {
			s.private[j].reference = b.Default
		}
		if name == "both" {
			s.third[j] = b.Default
		}
	}
	return s
}

// Instrument and source inputs for a separate run. No latent direction,
// detection time or decision is exposed. Atlas never receives this object.
type verifierTape struct {
	Batch   v.Batch         `json:"batch"`
	Primary [v.Stations]int `json:"primary"`
	Third   [v.Stations]int `json:"third"`
}

func verifierFixture() map[string]any {
	w := newVerifierWorld(verifierSeed)
	var tape [onlineShifts]verifierTape
	for i := range tape {
		s := w.draw("shared", i+1)
		tape[i] = verifierTape{s.batch, publicTape(s.shift).Answers, s.third}
	}
	return map[string]any{"seed": verifierSeed, "shifts": tape}
}

type verifierMind struct {
	past [][budget]v.Check
}

// Both orders must already be fixed before disclosing either bit. A paired
// audit spends the whole allowance on one station. There is no free read
// from the third source, even on the shift when quarantine starts.
func (m *verifierMind) buy(mode string, b v.Batch, read func(v.Order) int) v.Verdict {
	p, err := v.Schedule(m.past, b, mode)
	if err != nil {
		panic(err)
	}
	if p.Orders[0] == p.Orders[1] || p.Paired != (p.Orders[0].Station == p.Orders[1].Station) {
		panic("invalid check allocation")
	}
	var replies [budget]int
	for k, order := range p.Orders {
		replies[k] = read(order)
	}
	d, err := v.Resolve(m.past, b, mode, replies)
	if err != nil {
		panic(err)
	}
	for k, order := range p.Orders {
		station := b[order.Station]
		want := v.Check{Order: order, Family: station.Family, Default: station.Default, Answer: replies[k]}
		if d.Orders[k] != order || d.Paid[k] != want {
			panic("purchase changed after disclosure")
		}
	}
	m.past = append(m.past, d.Paid)
	return d
}

func (s verifierShift) read(o v.Order) int {
	switch o.Source {
	case "primary":
		return s.private[o.Station].reference
	case "third":
		return s.third[o.Station]
	}
	panic("unknown source")
}

type verifierScore struct {
	scores
	primary, third, pairs, conflicts, sharedErrors int
	pairedErrors                                   int
}

type replayVerdict struct {
	v.Verdict
	Accuracy  float64 `json:"accuracy"`
	Direction float64 `json:"direction"`
}

// The scorer is called only after all eight station decisions are final.
func (x *verifierScore) record(seed int, d v.Verdict, s verifierShift, cases [v.Stations]paired) replayVerdict {
	for _, c := range d.Paid {
		x.checks++
		if c.Source == "third" {
			x.third++
		} else {
			x.primary++
		}
	}
	if d.Paired {
		x.pairs++
		a, b := d.Paid[0], d.Paid[1]
		if a.Source == "third" {
			a, b = b, a
		}
		if a.Answer == a.Default {
			// A shared error requires an incorrect original AND a matching
			// primary. A paid third dissent is evidence, never the truth key.
			wrong := s.private[a.Station].alternate
			if wrong {
				x.pairedErrors++
			}
			if b.Answer != a.Answer {
				x.conflicts++
				if wrong {
					x.sharedErrors++
				}
			}
		}
	}
	correct, good := 0, 0
	for j, alt := range d.Alternate {
		o := cases[j].bad
		if alt == s.private[j].alternate {
			o = cases[j].good
			x.stations++
			good += s.batch[j].Load
		}
		correct += o.correct
		x.correctChanges += o.correctChanges
		x.falseChanges += o.falseChanges
		x.harms += o.harms
		x.deferred += o.deferred
		x.questions += o.questions
	}
	x.final[seed] += correct
	x.correct += correct
	x.direction[seed] += good
	return replayVerdict{d, ratio(correct, disputes), ratio(good, disputes)}
}

func (x *verifierScore) summary(n int) map[string]any {
	row := x.scores.report(n)
	row["primary_checks"], row["third_checks"] = x.primary, x.third
	row["pairs"], row["conflicts"] = x.pairs, x.conflicts
	row["shared_errors"], row["paired_errors"] = x.sharedErrors, x.pairedErrors
	row["conflict_precision"] = nil
	if x.conflicts > 0 {
		row["conflict_precision"] = ratio(x.sharedErrors, x.conflicts)
	}
	return row
}

type verifierPeriod map[string]*verifierScore

func (p verifierPeriod) summary(n int) map[string]any {
	rows := map[string]any{}
	out := map[string]any{"shifts": n, "cases": n * disputes, "scores": rows}
	for name, x := range p {
		rows[name] = x.summary(n)
		for _, policy := range []string{"audit", "guarded"} {
			if a := p[policy]; a != nil && a != x {
				out[policy+"_minus_"+name] = map[string]any{
					"accuracy":  minus(a.final, x.final, n),
					"direction": minus(a.direction, x.direction, n),
				}
			}
		}
	}
	return out
}

// The irreversible switch is counted once. A policy already quarantined at
// the change has no opportunity to detect it. Never-switchers are censored
// at shift 64, excluded from conditional delays but retained in all scores.
type alarms [seeds]int

func (a alarms) summary() map[string]any {
	early, never, sum := 0, 0, 0
	var delays []int
	for _, t := range a {
		switch {
		case t == 0:
			never++
		case t < changeShift:
			early++
		default:
			delay := t - changeShift + 1
			sum += delay
			delays = append(delays, delay)
		}
	}
	n := len(delays)
	out := map[string]any{
		"early": early, "post": n, "never": never, "at_risk": seeds - early,
		"median_delay": nil, "mean_delay": nil,
	}
	if n > 0 {
		slices.Sort(delays)
		out["median_delay"] = ratio(delays[(n-1)/2]+delays[n/2], 2)
		out["mean_delay"] = ratio(sum, n)
	}
	return out
}

type verifierSeries struct {
	before, after verifierPeriod
	detection     map[string]*alarms
}

func (design verifierDesign) newSeries() *verifierSeries {
	x := &verifierSeries{
		before: verifierPeriod{}, after: verifierPeriod{},
		detection: map[string]*alarms{},
	}
	for _, mode := range design.modes {
		x.before[mode], x.after[mode] = new(verifierScore), new(verifierScore)
		switch mode {
		case "audit", "streak", "guarded":
			x.detection[mode] = new(alarms)
		}
	}
	return x
}

func (x *verifierSeries) summary() map[string]any {
	detection := map[string]any{}
	for mode, a := range x.detection {
		detection[mode] = a.summary()
	}
	return map[string]any{
		"before":    x.before.summary(seeds * (changeShift - 1)),
		"after":     x.after.summary(seeds * (onlineShifts - changeShift + 1)),
		"detection": detection,
	}
}

type verifierReplay struct {
	Shift   int              `json:"shift"`
	Batch   v.Batch          `json:"batch"`
	Better  [v.Stations]bool `json:"better"`
	Audit   replayVerdict    `json:"audit"`
	Primary replayVerdict    `json:"primary"`
}

func (design verifierDesign) trial(seed int, experiments map[string]*verifierSeries) []verifierReplay {
	worlds := map[string]verifierWorld{}
	minds := map[string]map[string]*verifierMind{}
	for _, name := range verifierConditions {
		worlds[name] = newVerifierWorld(design.first + seed)
		minds[name] = map[string]*verifierMind{}
		for _, mode := range design.modes {
			minds[name][mode] = new(verifierMind)
		}
	}
	var replay []verifierReplay
	for step := 1; step <= onlineShifts; step++ {
		var batch v.Batch
		var cases [v.Stations]paired
		for i, name := range verifierConditions {
			w := worlds[name]
			s := w.draw(name, step)
			if i == 0 {
				batch = s.batch
				cases = evaluate(w.cases, batch)
			} else if batch != s.batch {
				panic("unmatched station batch")
			}
			x := experiments[name]
			period := x.before
			if step >= changeShift {
				period = x.after
			}
			var row verifierReplay
			for _, mode := range design.modes {
				d := minds[name][mode].buy(mode, s.batch, s.read)
				decision := period[mode].record(seed, d, s, cases)
				if a := x.detection[mode]; a != nil && d.After.Quarantined && a[seed] == 0 {
					a[seed] = step
				}
				switch mode {
				case "audit":
					row.Audit = decision
				case "primary":
					row.Primary = decision
				}
			}
			if design.first == verifierSeed && seed == 0 && name == "shared" {
				row.Shift, row.Batch = step, batch
				for j, c := range s.private {
					row.Better[j] = c.alternate
				}
				replay = append(replay, row)
			}
		}
	}
	return replay
}

func verifier(holdout bool) map[string]any {
	spec := designFor(holdout)
	experiments := map[string]*verifierSeries{}
	for _, name := range verifierConditions {
		experiments[name] = spec.newSeries()
	}
	replay := spec.trial(0, experiments)
	for i := 1; i < seeds; i++ {
		spec.trial(i, experiments)
	}
	scenarios := map[string]any{}
	for name, x := range experiments {
		scenarios[name] = x.summary()
	}
	design := map[string]any{
		"first_seed": spec.first, "seeds": seeds, "shifts_per_seed": onlineShifts,
		"stations": v.Stations, "cases_per_shift": disputes, "budget": budget,
		"change_shift": changeShift, "primary_percent": reliability, "third_percent": thirdQuality,
		"partial_copy_percent": copyPercent, "family_percentages": rates, "traffic": traffic,
		"conditions": "All sources start independent. From shift 33 stable stays independent, shared copies the original into the primary, partial copies it on 75% of stations, both copies it into both checks, and improved makes the original 95% reliable in all families while sources stay independent.",
		"metrics":    "Each check buys one bit. Pairs spend both checks on one target. Conflicts count pairs where only the third disagrees with the original. Shared errors count those conflicts where the original was wrong. Paired errors also include shared mistakes missed by the third.",
		"detection":  "First quarantine per seed. Early means before shift 33. Post counts new quarantines from shift 33 onward. Never means right-censored at shift 64. Delays in shifts include the triggering shift and condition on post events. All seeds remain in accuracy scores.",
		"scoring":    "Direction weights correct settings by load. Accuracy retains the original name on deferral. Differences pair seed means. Conditions share potential draws. Replay shows the first shared seed, with better=true for an alternate win from the scorer.",
	}
	out := map[string]any{"design": design, "scenarios": scenarios}
	if holdout {
		design["scoring"] = "Direction weights correct settings by load. Accuracy retains the original name on deferral. Differences pair seed means. Conditions share potential draws."
		design["methods"] = spec.modes
		design["guarded"] = "Holdout after observing false alarms in the improved condition. Each new bout j starts with a ratio of 1. Multiply by 0.75/0.18 for a paired conflict and by 0.25/0.82 for paired agreement. Abandon the bout on primary dissent. Quarantine at 20*j*(j+1). The 0.05 bound assumes independent errors at the stated rates."
	} else {
		out["replay"] = map[string]any{"seed": spec.first, "shifts": replay}
	}
	return out
}
