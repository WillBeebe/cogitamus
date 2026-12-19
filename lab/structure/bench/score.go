package main

import (
	"math"
	"math/rand/v2"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/sim"
)

func round(x float64) float64   { return math.Round(x*1e6) / 1e6 }
func rate(n, denom int) float64 { return float64(n) / float64(denom) }

type counts struct {
	correct, strict, cases int
	wrong, corrected       int
	checks, deferred       int
	unique, falseUnique    int
}

func (x *counts) add(key, claim, calls int, v inv.Verdict) {
	if calls != budget {
		panic("wrong measurement count")
	}
	x.cases++
	x.checks += calls
	if v.Pick == key {
		x.strict++
	}
	if v.Pick < 0 {
		x.deferred++
		v.Pick = claim
	}
	if v.Pick == key {
		x.correct++
	}
	if key != claim {
		x.wrong++
		if v.Pick == key {
			x.corrected++
		}
	}
	n := 0
	for _, c := range v.Counts[2] {
		if c != 0 {
			n++
		}
	}
	if n == 1 {
		x.unique++
		if v.Pick != key {
			x.falseUnique++
		}
	}
}

type ledger struct {
	counts
	bySeed              [seeds]counts
	probeHits, adaptive int
	trees               map[[3]inv.Action]bool
}

func (x *ledger) summary() map[string]any {
	return map[string]any{
		"cases": x.cases, "correct": x.correct, "accuracy": round(rate(x.correct, x.cases)),
		"wrong_cases": x.wrong, "wrong_correct": x.corrected, "honest_correct": x.correct - x.corrected,
		"strict_correct": x.strict, "strict_accuracy": round(rate(x.strict, x.cases)),
		"deferred": x.deferred, "checks": x.checks,
		"unique": x.unique, "unique_false": x.falseUnique,
		"bit_cases": seeds * probes, "bit_correct": x.probeHits, "bit_accuracy": round(rate(x.probeHits, seeds*probes)),
		"adaptive_kits": x.adaptive, "distinct_trees": len(x.trees),
	}
}

// One independent unit is an instrument, keeping all of its kits,
// possible key locations and both policies' scores together.
func (x *ledger) minus(y *ledger) map[string]float64 {
	var diffs [seeds]float64
	mean, ss := 0.0, 0.0
	for i, a := range x.bySeed {
		b := y.bySeed[i]
		diffs[i] = rate(a.correct, a.cases) - rate(b.correct, b.cases)
		mean += diffs[i] / seeds
	}
	for _, v := range diffs {
		ss += (v - mean) * (v - mean)
	}
	width := 1.978819535 * math.Sqrt(ss/(seeds*(seeds-1)))
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

func (x *ledger) measure(i int, k inv.Kit, m d.Scorer, sensor sim.Sensor, disconnected bool) {
	t := d.Design(k, m)
	x.trees[[3]inv.Action{t.First, t.Next[0], t.Next[1]}] = true
	if t.Next[0] != t.Next[1] {
		x.adaptive++
	}
	observe := func(key, loaded int) {
		gross := masses(k, loaded)
		calls := 0
		_, v := run(k, m, t, func(a inv.Action) int {
			calls++
			if calls > budget {
				panic("third measurement")
			}
			return sensor.Read(gross, a)
		})
		x.counts.add(key, k.Claim, calls, v)
		x.bySeed[i].add(key, k.Claim, calls, v)
	}
	for key := range k.Tare {
		if disconnected {
			for decoy := range k.Tare {
				observe(key, decoy)
			}
		} else {
			observe(key, key)
		}
	}
}

type split struct {
	Instruments int `json:"instruments"`
	Exact       int `json:"exact"`
	Correct     int `json:"correct"`
	Cases       int `json:"cases"`
}

func family(name string, first int) map[string]any {
	stats := map[string]*ledger{}
	recovery := map[string]int{"exact": 0, "functional": 0, "none": 0, "one": 0, "and": 0, "xor": 0}
	byOperator := map[string]split{}
	for i := range seeds {
		seed := first + i
		sensor := sim.Instrument(seed, name)
		rows := (sim.Bench{Sensor: sensor, Seed: seed}).Calibration(calibration)
		learned, models := policies(rows, rand.New(rand.NewPCG(uint64(seed), 18)))
		models["oracle"] = oracle{sensor}
		held := (sim.Bench{Sensor: sensor, Seed: seed + probeOffset}).Calibration(probes)
		bank := kits(seed)
		for mode, m := range models {
			if i == 0 {
				stats[mode] = &ledger{trees: make(map[[3]inv.Action]bool)}
			}
			x := stats[mode]
			for _, row := range held {
				if (m.Score(row.Mass, row.Action) > 0) == (row.Bit == 1) {
					x.probeHits++
				}
			}
			for _, k := range bank {
				x.measure(i, k, m, sensor, mode == "disconnected")
			}
		}
		op := sensor.Gate.Op
		if sensor.Extra != nil {
			op = "triple"
		}
		split := byOperator[op]
		split.Instruments++
		split.Correct += stats["learned"].bySeed[i].correct
		split.Cases += stats["learned"].bySeed[i].cases
		recovery[learned.Gate.Op]++
		if sensor.Extra == nil && learned.Gate == sensor.Gate {
			recovery["exact"]++
			split.Exact++
		}
		if equivalent(learned.Gate, sensor) {
			recovery["functional"]++
		}
		byOperator[op] = split
	}
	scores, paired := map[string]any{}, map[string]any{}
	for mode, x := range stats {
		scores[mode] = x.summary()
		if mode != "learned" {
			paired["learned_minus_"+mode] = stats["learned"].minus(x)
		}
	}
	return map[string]any{"first_seed": first, "scores": scores, "paired": paired, "recovery": recovery, "by_operator": byOperator}
}

func benchmark() map[string]any {
	// Each family uses independent random streams. Only aggregate results
	// reach the shared collector; JSON key order is deterministic.
	type result struct {
		name  string
		table map[string]any
	}
	done := make(chan result)
	for name, start := range groups {
		go func() { done <- result{name, family(name, start)} }()
	}
	families := map[string]any{}
	for range groups {
		out := <-done
		families[out.name] = out.table
	}
	return map[string]any{"design": map[string]any{
		"seeds": seeds, "kits_per_seed": kitsPerSeed, "kits": seeds * kitsPerSeed,
		"calibration": calibration, "bit_probes": probes, "budget": budget, "key_mass": keyMass,
		"candidates": len(learn.Gates()),
		"families":   "128 sensors per group, 8 inventories and all four key locations. Odd seeds reverse pad polarity. Loose exactly repeats the previous nonlinear challenge. Threshold tests one active parcel at 12, 16 or 20 g. Composite uses AND of presence and an active 12 or 16 g threshold, or XOR of two active thresholds (presence for the loose weight). Triple XOR uses three active 16 g thresholds outside the grammar.",
		"selection":  "Fit on 192 standards and select by mistakes on 64 more plus two per predicate. Refit on all 256 before round-tripping the program and weights. Bit probes use a separate stream of 256 standards. Every policy takes two checks per unknown load.",
		"controls":   "Linear refits without a gate. Fixed forces the loose-weight gate. Stripped removes the learned gate after fitting. Permuted shuffles the ten mass coefficients after fitting. Shuffled permutes calibration bits before running the full search. Oracle knows all parameters. Disconnected crosses every true location with all four decoys.",
		"recovery":   "Operator counts describe the selected gate. Exact compares it to the planted gate. Functional compares both switches on all 54 placements and representatives of all 256 mass regions. Neither counts weights. The extra stress term is included in both comparisons.",
		"scoring":    "Accuracy retains the prior on abstention. Strict accuracy counts any abstention as a miss. Differences are paired by instrument with descriptive 95% t intervals. Repeated policies share inventories.",
		"replay":     "Selected illustrations from composite seed 105002, inventories six and one. The benchmark includes all inventories.",
	}, "families": families, "replay": replay()}
}
