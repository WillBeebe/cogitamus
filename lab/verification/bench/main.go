package main

import (
	"encoding/json"
	"flag"
	"math"
	"math/rand/v2"
	"os"
	"slices"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

const (
	totalShifts = seeds * shifts
	perSeed     = shifts * disputes
	cases       = seeds * perSeed
)

var (
	modes = []string{"switch", "prior", "random", "traffic", "uncertain", "cold", "learned", "full"}
	sizes = []int{0, 2, 4, 8, 16, 32}
)

func learn(h []v.Receipt, b v.Batch, k int) v.Plan {
	p, err := v.Learn(h, b, k)
	if err != nil {
		panic(err)
	}
	return p
}

// All controls except switch and cold get the same fitted priors. Random,
// traffic and uncertainty spend exactly the number of checks learned did,
// even when its budget was not exhausted.
func allocations(h []v.Receipt, b v.Batch, random []int) map[string]v.Plan {
	p := learn(h, b, budget)
	n := len(p.Order)
	var all, busy []int
	unit := b
	for i := range b {
		all = append(all, i)
		busy = append(busy, i)
		unit[i].Load = 1
	}
	slices.SortStableFunc(busy, func(i, j int) int { return b[j].Load - b[i].Load })
	var always v.Plan
	for i := range always.Prior {
		always.Prior[i] = 1
	}
	return map[string]v.Plan{
		"switch":    always,
		"prior":     {Prior: p.Prior},
		"random":    {Prior: p.Prior, Order: random[:n]},
		"traffic":   {Prior: p.Prior, Order: busy[:n]},
		"uncertain": learn(h, unit, n),
		"cold":      learn(nil, b, budget),
		"learned":   p,
		"full":      {Prior: p.Prior, Order: all},
	}
}

// Decide all settings before the scorer uses a single dispute outcome.
// A callback makes the budgeted read boundary explicit and testable.
func deploy(p v.Plan, b v.Batch, read func(int) int) (alt [v.Stations]bool) {
	var refs [v.Stations]int
	for j := range refs {
		refs[j] = -1
	}
	for _, j := range p.Order {
		if refs[j] != -1 {
			panic("duplicate purchase")
		}
		refs[j] = read(j)
		if refs[j] < 0 {
			panic("missing purchased reference")
		}
	}
	for j, station := range b {
		_, choose, err := v.Decide(p.Prior[j], station.Default, refs[j])
		if err != nil {
			panic(err)
		}
		alt[j] = choose
	}
	return
}

type scores struct {
	outcomes
	stations, checks int
	direction, final [seeds]int
}

func (x *scores) record(seed int, p v.Plan, s shift, pairs [v.Stations]paired) {
	alt := deploy(p, s.batch, func(j int) int { return s.private[j].reference })
	x.checks += len(p.Order)
	for j, choice := range alt {
		o := pairs[j].bad
		if choice == s.private[j].alternate {
			o = pairs[j].good
			x.stations++
			x.direction[seed] += s.batch[j].Load
		}
		x.final[seed] += o.correct
		x.correct += o.correct
		x.correctChanges += o.correctChanges
		x.falseChanges += o.falseChanges
		x.harms += o.harms
		x.deferred += o.deferred
		x.questions += o.questions
	}
}

func round(x float64) float64    { return math.Round(x*1e6) / 1e6 }
func ratio(n, total int) float64 { return round(float64(n) / float64(total)) }

func (x *scores) report(nShifts int) map[string]any {
	n := nShifts * disputes
	var good int
	for _, k := range x.direction {
		good += k
	}
	return map[string]any{
		"checks": x.checks, "checks_per_shift": ratio(x.checks, nShifts),
		"direction": ratio(good, n), "station_accuracy": ratio(x.stations, nShifts*v.Stations),
		"accuracy": ratio(x.correct, n), "correct_changes": x.correctChanges, "false_changes": x.falseChanges,
		"harms": x.harms, "deferrals": ratio(x.deferred, n), "questions": ratio(x.questions, n),
	}
}

// Shifts within a seed share histories. Pair full seed means (Student t, 127 df).
func minus(x, y [seeds]int, nShifts int) map[string]float64 {
	return minusOver(x, y, nShifts*disputes)
}

func minusOver(x, y [seeds]int, total int) map[string]float64 {
	var net int
	for j := range x {
		net += x[j] - y[j]
	}
	n := float64(total)
	mean := float64(net) / n
	var sum float64
	for j := range x {
		d := float64(x[j]-y[j])*seeds/n - mean
		sum += d * d
	}
	width := 1.978819535 * math.Sqrt(sum/(seeds*(seeds-1)))
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

func simulate(scenario string) map[string]any {
	results := map[string]*scores{}
	for _, m := range modes {
		results[m] = new(scores)
	}
	var budgets [v.Stations + 1]scores
	training := make([]scores, len(sizes))
	for seed := range seeds {
		// Use a separate stream for disputes. Controls and budgets never
		// perturb histories, latent directions, reference noise or cases.
		r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
		casesRNG := rand.New(rand.NewPCG(uint64(firstSeed+seed), 2))
		odds := rates
		r.Shuffle(len(odds), func(i, j int) { odds[i], odds[j] = odds[j], odds[i] })
		h := train(r, odds, scenario)
		for range shifts {
			s := newShift(r, odds, scenario)
			plans := allocations(h, s.batch, s.random)
			pairs := evaluate(casesRNG, s.batch)
			for _, m := range modes {
				results[m].record(seed, plans[m], s, pairs)
			}
			if scenario == "stable" {
				for k := range budgets {
					budgets[k].record(seed, learn(h, s.batch, k), s, pairs)
				}
				for j, n := range sizes {
					training[j].record(seed, learn(h[:n*v.Families], s.batch, budget), s, pairs)
				}
			}
		}
	}
	table := map[string]any{}
	out := map[string]any{"cases": cases, "shifts": totalShifts, "scores": table}
	learned := results["learned"]
	for _, mode := range modes {
		x := results[mode]
		table[mode] = x.report(totalShifts)
		if x != learned {
			out["learned_minus_"+mode] = map[string]any{
				"direction": minus(learned.direction, x.direction, totalShifts),
				"accuracy":  minus(learned.final, x.final, totalShifts),
			}
		}
	}
	if scenario == "stable" {
		var byBudget, byHistory []map[string]any
		for k := range budgets {
			row := budgets[k].report(totalShifts)
			row["budget"] = k
			byBudget = append(byBudget, row)
		}
		for j, n := range sizes {
			row := training[j].report(totalShifts)
			row["history_per_family"] = n
			byHistory = append(byHistory, row)
		}
		out["budgets"], out["training"] = byBudget, byHistory
	}
	return out
}

func main() {
	withVerifier := flag.Bool("verifier", false, "compare verifier audits under a shared two-check allowance")
	holdout := flag.Bool("verifier-holdout", false, "evaluate a guarded switch on fresh seeds")
	verifierInputs := flag.Bool("verifier-fixture", false, "emit instrument and source tapes for the verifier replay")
	withHumility := flag.Bool("humility", false, "run the intellectual humility comparison")
	fixtureOnly := flag.Bool("humility-fixture", false, "emit the ninth shift instrument and reference inputs")
	flag.Parse()
	if *verifierInputs {
		if err := json.NewEncoder(os.Stdout).Encode(verifierFixture()); err != nil {
			panic(err)
		}
		return
	}
	if *fixtureOnly {
		if err := json.NewEncoder(os.Stdout).Encode(ninthShift()); err != nil {
			panic(err)
		}
		return
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if *withVerifier || *holdout {
		if err := enc.Encode(verifier(*holdout)); err != nil {
			panic(err)
		}
		return
	}
	if *withHumility {
		if err := enc.Encode(humility()); err != nil {
			panic(err)
		}
		return
	}
	scenarios := map[string]any{}
	for _, s := range []string{"stable", "shift", "flat", "shared", "noisy"} {
		scenarios[s] = simulate(s)
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "shifts_per_seed": shifts, "cases_per_seed": perSeed,
		"stations": v.Stations, "families": v.Families, "budget": budget, "history_per_family": history,
		"traffic": traffic, "family_percentages": rates, "reference_percent": reliability,
		"probe_budget": probes, "reader_percentages": advertised, "shared_inversion_percent": 35,
		"world":    "A station has one replicated disagreement and a fixed better setting. Its direction is sampled from a hidden family rate, permuted each seed. A purchased bit checks a separate contrast target. The bad setting can invert all probes of a later dispute together.",
		"history":  "All shifts share a fixed archive of independent noisy checks. Historical receipts are separate from the deployment budget. No later checks or dispute outcomes enter training.",
		"controls": "Shift reverses each deployment direction. Flat uses 50% for all families in training and deployment. Shared copies the default bit on deployment. Noisy lowers deployment reliability to 60%. All policies assume 90%.",
		"metrics":  "Direction weights good settings by caseload. Station accuracy weights stations equally. Accuracy retains the original decision on deferral. Checks count purchased bits across all shifts. Intervals pair 128 seed means.",
	}
	if err := enc.Encode(map[string]any{"design": design, "scenarios": scenarios, "online": online()}); err != nil {
		panic(err)
	}
}
