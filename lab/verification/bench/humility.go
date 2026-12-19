// Independent verification follow-up. Replay the failure on its original
// observations, then evaluate policies from scratch on separate seeds.
package main

import (
	"math/rand/v2"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

const (
	stallSeed   = 91065
	branchShift = 9
	freshSeed   = 92001
	changeShift = 33
)

type stationTape struct {
	Batch   v.Batch         `json:"batch"`
	Answers [v.Stations]int `json:"answers"`
}

type fixture struct {
	Past [][]v.Receipt `json:"past"`
	stationTape
	Next stationTape `json:"next"`
}

func publicTape(s shift) stationTape {
	t := stationTape{Batch: s.batch}
	for i, c := range s.private {
		t.Answers[i] = c.reference
	}
	return t
}

func world(seed int) (*rand.Rand, *rand.Rand, [v.Families]int) {
	r := rand.New(rand.NewPCG(uint64(seed), 1))
	odds := rates
	r.Shuffle(len(odds), func(i, j int) { odds[i], odds[j] = odds[j], odds[i] })
	return r, rand.New(rand.NewPCG(uint64(seed), 2)), odds
}

// The two-device fixture uses the real receipts of the old greedy policy
// and the potential reference answers on the next two shifts. It never exports
// the hidden family probabilities, better sides or case outcomes.
func ninthShift() fixture {
	r, _, odds := world(stallSeed)
	var f fixture
	old := learner{mode: "learned"}
	for j := 1; j < branchShift; j++ {
		s := newShift(r, odds, "stable")
		before := len(old.past)
		old.buy(s.batch, s.random, func(k int) int { return s.private[k].reference })
		f.Past = append(f.Past, old.past[before:])
	}
	f.stationTape = publicTape(newShift(r, odds, "stable"))
	f.Next = publicTape(newShift(r, odds, "stable"))
	return f
}

var reflectionModes = []string{"greedy", "fill", "challenge", "recent", "humble", "traffic"}
var conditions = []string{"stable", "shift", "shared", "flat"}

type observer struct {
	past [][]v.Receipt
}

// All planning happens before reading any current replies. The callback
// is the only route by which the observer learns reference bits.
func (o *observer) buy(mode string, b v.Batch, read func(int) int) v.Reflection {
	policy := mode
	if mode == "traffic" {
		policy = "greedy"
	}
	p, err := v.Reflect(o.past, b, budget, policy)
	if err != nil {
		panic(err)
	}
	if mode == "traffic" {
		// Same as the earlier busiest-first baseline: use the actual
		// priors for decisions and neutral priors for ranking only.
		p.Order = learn(nil, b, budget).Order
		for i := range p.Reason {
			p.Reason[i] = "skip"
		}
		for _, j := range p.Order {
			p.Reason[j] = "traffic"
		}
	}
	if len(p.Order) > budget {
		panic("over budget")
	}
	var seen [v.Stations]bool
	paid := make([]v.Receipt, 0, len(p.Order))
	for _, j := range p.Order {
		if seen[j] {
			panic("duplicate purchase")
		}
		seen[j] = true
		bit := read(j)
		if bit < 0 || bit > 1 {
			panic("invalid reference")
		}
		paid = append(paid, v.Receipt{Family: b[j].Family, Default: b[j].Default, Reference: bit})
	}
	// An empty shift still advances the clock for the recent policies.
	o.past = append(o.past, paid)
	return p
}

type reflectionScore struct {
	ledger
	challenges, fills, zero, confident int
	overconfident                      [seeds]int
	brier                              float64
}

func (x *reflectionScore) observe(seed int, o *observer, mode string, s shift, pairs [v.Stations]paired) v.Reflection {
	p := o.buy(mode, s.batch, func(j int) int { return s.private[j].reference })
	if len(p.Order) == 0 {
		x.zero++
	}
	for _, j := range p.Order {
		switch p.Reason[j] {
		case "challenge":
			x.challenges++
		case "fill":
			x.fills++
		}
	}
	for j, prior := range p.Prior {
		// The scorer alone sees whether the private side contradicted
		// the actual pre-purchase prior. Every station counts equally.
		if prior <= .1 || prior >= .9 {
			x.confident++
			if (prior > .5) != s.private[j].alternate {
				x.overconfident[seed]++
			}
		}
		delta := prior
		if s.private[j].alternate {
			delta--
		}
		x.brier += delta * delta
		s.private[j].reference = -1
	}
	// Score decisions with only the replies already paid for.
	paid := o.past[len(o.past)-1]
	for k, j := range p.Order {
		s.private[j].reference = paid[k].Reference
	}
	x.record(seed, p.Plan, s, pairs)
	return p
}

type comparison map[string]*reflectionScore

func newComparison() comparison {
	c := comparison{}
	for _, m := range reflectionModes {
		c[m] = new(reflectionScore)
	}
	return c
}

func (c comparison) add(other comparison) {
	for _, m := range reflectionModes {
		x, y := c[m], other[m]
		x.ledger.add(&y.ledger)
		x.zero += y.zero
		x.fills += y.fills
		x.challenges += y.challenges
		x.confident += y.confident
		x.brier += y.brier
		for j, n := range y.overconfident {
			x.overconfident[j] += n
		}
	}
}

func (x *reflectionScore) minus(y *reflectionScore, n int) map[string]any {
	return map[string]any{
		"accuracy":        minus(x.final, y.final, n),
		"direction":       minus(x.direction, y.direction, n),
		"false_certainty": minusOver(x.overconfident, y.overconfident, n*v.Stations),
	}
}

func (c comparison) summary(n int, intervals bool) map[string]any {
	scores := map[string]any{}
	out := map[string]any{"cases": n * disputes, "shifts": n, "scores": scores}
	h := c["humble"]
	for _, m := range reflectionModes {
		x := c[m]
		s := x.report(n)
		s["challenges"], s["fills"], s["zero_shifts"] = x.challenges, x.fills, x.zero
		wrong := 0
		for _, a := range x.overconfident {
			wrong += a
		}
		s["false_certainty"] = ratio(wrong, n*v.Stations)
		// A smaller error count alone might just mean less confidence.
		s["confident_stations"], s["confident_errors"] = x.confident, wrong
		s["error_given_confident"] = nil
		if x.confident > 0 {
			s["error_given_confident"] = ratio(wrong, x.confident)
		}
		s["confidence"] = ratio(x.confident, n*v.Stations)
		s["brier"] = round(x.brier / float64(n*v.Stations))
		scores[m] = s
		if intervals && x != h {
			out["humble_minus_"+m] = h.minus(x, n)
		}
	}
	if intervals {
		// Isolate the scheduling effect with full history, then isolate
		// the shorter history without changing the scheduling rule.
		out["challenge_minus_fill"] = c["challenge"].minus(c["fill"], n)
		out["recent_minus_fill"] = c["recent"].minus(c["fill"], n)
	}
	return out
}

// Record the original failure separately. Branch after the prior eight
// shifts, so every comparison starts on the same sixteen paid receipts.
func replayStall() map[string]any {
	r, cr, odds := world(stallSeed)
	family := 0
	for f, p := range odds {
		if p == 50 {
			family = f
		}
	}
	observers := map[string]*observer{}
	for _, m := range reflectionModes {
		observers[m] = new(observer)
	}
	total := newComparison()
	var rows []map[string]any
	for i := 1; i <= onlineShifts; i++ {
		s := newShift(r, odds, "stable")
		pairs := evaluate(cr, s.batch)
		row := map[string]any{"shift": i}
		bin := newComparison()
		for _, m := range reflectionModes {
			policy := m
			if i < branchShift {
				policy = "greedy"
			}
			x := bin[m]
			p := x.observe(0, observers[m], policy, s, pairs)
			reasons := []string{}
			families := []int{}
			dissent := []bool{}
			for _, j := range p.Order {
				reasons = append(reasons, p.Reason[j])
				families = append(families, s.batch[j].Family)
				refAlt := s.private[j].reference != s.batch[j].Default
				dissent = append(dissent, p.Prior[j] != .5 && (p.Prior[j] > .5) != refAlt)
			}
			for j, b := range s.batch {
				if b.Family == family {
					row[m] = map[string]any{
						"prior": round(p.Prior[j]), "support": p.Support[j],
						"order": p.Order, "checks": len(p.Order), "families": families,
						"reasons": reasons, "dissent": dissent,
						"accuracy": ratio(x.correct, disputes), "direction": ratio(x.direction[0], disputes),
					}
					break
				}
			}
		}
		rows = append(rows, row)
		if i >= branchShift {
			total.add(bin)
		}
	}
	return map[string]any{
		"seed": stallSeed, "family": family, "rate": ratio(odds[family], 100),
		"shifts": rows, "scores": total.summary(onlineShifts-branchShift+1, false)["scores"],
	}
}

type series [windows]comparison

func (s series) summary() map[string]any {
	all, after := newComparison(), newComparison()
	var bins []map[string]any
	for i, b := range s {
		all.add(b)
		first := 1 + i*shifts
		if first >= changeShift {
			after.add(b)
		}
		row := b.summary(totalShifts, false)
		row["first_shift"], row["last_shift"] = first, first+shifts-1
		bins = append(bins, row)
	}
	out := all.summary(seeds*onlineShifts, true)
	out["windows"] = bins
	out["after"] = after.summary(seeds*(onlineShifts-changeShift+1), true)
	return out
}

func conditionAt(name string, step int) string {
	if step < changeShift && name != "flat" {
		return "stable"
	}
	return name
}

// Same stream order as the online benchmark. All conditions share the
// menus, traffic, private errors and potential case outcomes. Each has
// separate observers with independent, initially empty histories.
func freshTrial(seed int, experiments map[string]series) {
	streams := map[string]*rand.Rand{}
	minds := map[string]map[string]*observer{}
	_, cr, odds := world(freshSeed + seed)
	for _, name := range conditions {
		streams[name], _, _ = world(freshSeed + seed)
		minds[name] = map[string]*observer{}
		for _, m := range reflectionModes {
			minds[name][m] = new(observer)
		}
	}
	for i := 0; i < onlineShifts; i++ {
		var b v.Batch
		var pairs [v.Stations]paired
		for k, name := range conditions {
			s := newShift(streams[name], odds, conditionAt(name, i+1))
			if k == 0 {
				b = s.batch
				pairs = evaluate(cr, b)
			} else if s.batch != b {
				panic("unmatched station batch")
			}
			for _, m := range reflectionModes {
				experiments[name][i/shifts][m].observe(seed, minds[name][m], m, s, pairs)
			}
		}
	}
}

func humility() map[string]any {
	experiments := map[string]series{}
	for _, name := range conditions {
		var bins series
		for i := range bins {
			bins[i] = newComparison()
		}
		experiments[name] = bins
	}
	for seed := range seeds {
		freshTrial(seed, experiments)
	}
	scenarios := map[string]any{}
	for name, bins := range experiments {
		scenarios[name] = bins.summary()
	}
	design := map[string]any{
		"first_seed": freshSeed, "seeds": seeds, "shifts_per_seed": onlineShifts,
		"cases_per_seed": onlineShifts * disputes, "stations": v.Stations,
		"budget": budget, "branch_shift": branchShift, "change_shift": changeShift,
		"recent_shifts": v.RecentShifts, "reference_percent": reliability,
		"family_percentages": rates, "traffic": traffic,
		"conditions": "Stable keeps hidden family rates fixed. Shift reverses better settings from shift 33. Shared makes every reference copy the original from shift 33. Flat has a 50% alternate chance in all families throughout.",
		"metrics":    "Direction counts cases on the better setting. Accuracy retains the original name on deferral. Confidence and false certainty divide pre-check priors at least 90% confident, and those confidently wrong, by all stations. Error given confident uses only confident stations and is null when none qualify. Brier averages squared prior errors over all stations. Intervals pair seed means.",
		"replay":     "All policies use the original greedy decisions for shifts 1–8. Scores cover shifts 9–64 only. Prior and support refer to the genuinely balanced family before each shift. Dissent flags a purchased bit opposing the more likely side.",
	}
	return map[string]any{"design": design, "replay": replayStall(), "scenarios": scenarios}
}
