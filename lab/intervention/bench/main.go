package main

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"

	i "github.com/WillBeebe/cogitamus/lab/intervention"
	q "github.com/WillBeebe/cogitamus/lab/investigation"
	s "github.com/WillBeebe/cogitamus/lab/shared"
)

const (
	firstSeed  = 80001
	seeds      = 128
	disputes   = 256
	cases      = seeds * disputes
	budget     = 3
	screenCost = i.ScreenN * (2 + i.Knobs) * i.Count
	fullCost   = screenCost + i.ConfirmN*4*i.Count
)

var modes = [...]string{"passive", "repeat", "blind", "fixed", "screen", "active"}

type policy struct {
	knob, readings int
	fit            *s.Report
}

func confirmed(knob int, read func(int) i.Confirmation) policy {
	v, err := i.Verify(read(knob))
	if err != nil {
		panic(err)
	}
	if !v.Exposed {
		knob = 0
	}
	return policy{knob: knob, readings: fullCost}
}

// The fixed control receives the same screening allocation as active
// but is committed to confirming knob 1. Neither sees other confirmations.
func selectPolicies(p *panels) map[string]policy {
	read := func(k int) i.Confirmation { return p.check[k-1] }
	chosen, err := i.Choose(p.screen)
	if err != nil {
		panic(err)
	}
	fit, err := s.Fit(p.repeats)
	if err != nil {
		panic(err)
	}
	return map[string]policy{
		"passive": {},
		"repeat":  {fit: &fit, readings: 2 * s.Samples * s.Count},
		"blind":   {knob: 1},
		"fixed":   confirmed(1, read),
		"screen":  {knob: chosen, readings: screenCost},
		"active":  confirmed(chosen, read),
	}
}

func (p policy) investigate(m menu, read func(int) int) q.Result {
	var query *q.Inquiry
	var err error
	if p.fit != nil {
		query, err = p.fit.Start(m.original, m.rival, m.tests[:], budget, s.Active, true)
	} else {
		query, err = q.NewFixed(m.original, m.rival, m.tests[:], budget, q.Active)
	}
	if err != nil {
		panic(err)
	}
	for j := query.Next(); j >= 0; j = query.Next() {
		if err := query.Observe(read(m.tests[j].Origin - 1)); err != nil {
			panic(err)
		}
	}
	return query.Result()
}

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }
func ratio(x, n int) any {
	if n == 0 {
		return nil
	}
	return round(float64(x) / float64(n))
}

type scores struct {
	correct, correctChanges, falseChanges, harms, deferred, spent int
	readings, switches, beneficial, harmful                       int
	perSeed                                                       [seeds]int
	brier                                                         float64
}

// These counts are scored once per calibration history from the generator.
// They describe expected error, regardless of luck on individual cases.
func (x *scores) deploy(e equipment, p policy) {
	x.readings = p.readings
	if p.knob == 0 {
		return
	}
	x.switches++
	if p.knob == e.responsive {
		if e.mirror {
			x.harmful++
		} else {
			x.beneficial++
		}
	} else if p.knob == e.decoy {
		x.harmful++
	}
}

func (x *scores) record(seed int, w *dispute, d q.Result) bool {
	final := d.Pick
	if final < 0 {
		x.deferred++
		final = w.public.original
	}
	ok := final == w.truth
	if ok {
		x.correct++
		x.perSeed[seed]++
	}
	if final != w.public.original {
		if ok {
			x.correctChanges++
		} else {
			x.falseChanges++
			if w.public.original == w.truth {
				x.harms++
			}
		}
	}
	for j, v := range d.Prob {
		if j == w.truth {
			v--
		}
		x.brier += v * v
	}
	x.spent += d.Spent
	return ok
}

func (x *scores) report() map[string]any {
	return map[string]any{
		"accuracy": ratio(x.correct, cases), "brier": round(x.brier / cases),
		"correct_changes": x.correctChanges, "false_changes": x.falseChanges, "harms": x.harms,
		"precision": ratio(x.correctChanges, x.correctChanges+x.falseChanges), "deferrals": ratio(x.deferred, cases),
		"questions": ratio(x.spent, cases), "calibration_readings": x.readings,
		"switches": x.switches, "beneficial_switches": x.beneficial, "harmful_switches": x.harmful,
	}
}

// All disputes sharing a calibration history are dependent. Pair seed means.
func (x *scores) minus(y *scores) map[string]float64 {
	mean := float64(x.correct-y.correct) / cases
	var sum float64
	for k, n := range x.perSeed {
		d := float64(n-y.perSeed[k])/disputes - mean
		sum += d * d
	}
	width := 1.978819535 * math.Sqrt(sum/(seeds*(seeds-1)))
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

func simulate(condition string) map[string]any {
	tally := map[string]*scores{}
	for _, m := range modes {
		tally[m] = new(scores)
	}
	var ranked, identified, rescued, lost int
	var changed [i.Knobs + 1]int
	var hasControl bool
	for seed := range seeds {
		r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
		e := setup(r, condition)
		panels := e.calibrate(r)
		policies := selectPolicies(&panels)
		for name, p := range policies {
			tally[name].deploy(e, p)
		}
		chosen := policies["active"].knob
		changed[chosen]++
		hasControl = e.responsive != 0
		if hasControl && policies["screen"].knob == e.responsive {
			ranked++
			if chosen == e.responsive {
				identified++
			}
		}
		for range disputes {
			w := e.draw(r)
			var before, after bool
			for _, name := range modes {
				p := policies[name]
				tape := w.tapes[p.knob]
				result := p.investigate(w.public, func(origin int) int { return tape[origin] })
				ok := tally[name].record(seed, &w, result)
				switch name {
				case "passive":
					before = ok
				case "active":
					after = ok
				}
			}
			if !before && after {
				rescued++
			}
			if before && !after {
				lost++
			}
		}
	}
	active := tally["active"]
	diagnosis := map[string]any{
		"ranked": nil, "identified": nil, "missed_after_rank": nil, "confirmed": active.switches,
		"wrong_switches": active.switches - identified, "changed_counts": changed,
	}
	if hasControl {
		diagnosis["ranked"], diagnosis["identified"], diagnosis["missed_after_rank"] = ranked, identified, ranked-identified
	}
	table := map[string]any{}
	out := map[string]any{
		"cases": cases, "diagnosis": diagnosis, "scores": table,
		"paired_outcomes": map[string]int{"rescued": rescued, "lost": lost},
	}
	for mode, x := range tally {
		table[mode] = x.report()
		if mode != "active" {
			out["active_minus_"+mode] = active.minus(x)
		}
	}
	return out
}

func main() {
	scenarios := map[string]any{}
	for _, name := range []string{"bypassable", "healthy", "locked", "weak", "decoy", "mirror"} {
		scenarios[name] = simulate(name)
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "cases_per_seed": disputes, "screen": i.ScreenN, "confirm": i.ConfirmN, "readers": i.Count, "knobs": i.Knobs, "budget": budget, "advertised": advertised,
		"world":     "One random control bypasses a persistent common inversion on 35% of targets. Weak uses 10%. Decoy adds an independent 45% inversion only on another control's A setting. Locked preserves the fault everywhere. Healthy omits it. Mirror moves the common inversion onto both alternatives of the responsive control, preserving all calibration observations.",
		"cost":      "Calibration readings count individual reader outputs per seed. Questions are mean case probes. Fixed pays for the same screen as active but always validates control 1. Screen changes to the highest-ranked control without validation. Repeat uses the previous paired method on 192 unchanged pairs.",
		"diagnosis": "Counts by seed. Ranked and identified measure selection and confirmed use of the responsive control, which is harmful in mirror. Wrong switches target another control. Changed counts start at default, followed by controls 1 through 4. Beneficial and harmful switches compare expected error with default.",
		"metrics":   "Final accuracy retains the original on deferral. Rescued and lost compare active to passive. Changes compare final and original names. Harms replace correct names. Intervals pair seed means. Undefined comparisons are null.",
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"design": design, "scenarios": scenarios}); err != nil {
		panic(err)
	}
}
