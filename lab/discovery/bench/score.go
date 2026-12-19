package main

import (
	"math"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

type counts struct {
	cases, correct, wrong, wrongCorrect, strictCorrect int
	deferred, unique, uniqueFalse, checks              int
}

func (x *counts) add(v inv.Verdict, key, claim, checks int) {
	if checks != budget {
		panic("incorrect check count")
	}
	x.checks += checks
	x.cases++
	if key != claim {
		x.wrong++
	}
	if v.Pick == key {
		x.strictCorrect++
	}
	if v.Pick < 0 {
		x.deferred++
		v.Pick = claim
	}
	if v.Pick == key {
		x.correct++
		if key != claim {
			x.wrongCorrect++
		}
	}
	supported := 0
	for _, n := range v.Counts[2] {
		if n > 0 {
			supported++
		}
	}
	if supported == 1 {
		x.unique++
		if v.Pick != key {
			x.uniqueFalse++
		}
	}
}

func rate(n, denom int) float64 { return float64(n) / float64(denom) }
func round(x float64) float64   { return math.Round(1e6*x) / 1e6 }

type ledger struct {
	audit novelty
	counts
	perSeed           [seeds]counts
	bitHits, adaptive int
	trees             map[[3]inv.Action]bool
	information       float64
}

func (x *ledger) summary() map[string]any {
	return map[string]any{
		"cases": x.cases, "correct": x.correct, "accuracy": round(rate(x.correct, x.cases)),
		"wrong_cases": x.wrong, "wrong_correct": x.wrongCorrect, "honest_correct": x.correct - x.wrongCorrect,
		"strict_correct": x.strictCorrect, "strict_accuracy": round(rate(x.strictCorrect, x.cases)),
		"checks": x.checks, "deferred": x.deferred, "unique": x.unique, "unique_false": x.uniqueFalse,
		"bit_correct": x.bitHits, "bit_cases": seeds * probes, "bit_accuracy": round(rate(x.bitHits, seeds*probes)),
		"distinct_trees": len(x.trees), "adaptive_kits": x.adaptive, "information_bits": round(x.information / (seeds * kitsPerSeed)),
	}
}

// Paired differences in mean accuracy across independent instruments.
// All inventories, key locations and decoys of a seed stay together.
func (x *ledger) minus(y *ledger) map[string]float64 {
	var diff [seeds]float64
	var mean, ss float64
	for i, a := range x.perSeed {
		b := y.perSeed[i]
		diff[i] = rate(a.correct, a.cases) - rate(b.correct, b.cases)
		mean += diff[i] / seeds
	}
	for _, u := range diff {
		ss += (u - mean) * (u - mean)
	}
	width := 1.978819535 * math.Sqrt(ss/(seeds*(seeds-1)))
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

// A fixed connected sensor has no measurement noise. Conditional on this
// kit and sensor, each key determines a path uniquely. Information is thus
// path entropy. With a decoy we observe the entire key x decoy product, so
// the recorded paths instead have identical frequencies for each real key.
type histogram [4][4]int

func (h histogram) information() float64 {
	var marginals [4]int
	total := 0
	for _, row := range h {
		for i, n := range row {
			marginals[i] += n
			total += n
		}
	}
	var info float64
	for _, row := range h {
		rowSum := row[0] + row[1] + row[2] + row[3]
		for i, n := range row {
			if n > 0 {
				info += rate(n, total) * math.Log2(rate(n*total, rowSum*marginals[i]))
			}
		}
	}
	return info
}

func (x *ledger) measure(i int, k inv.Kit, mode string, m d.Model) {
	t := plan(mode, k, m)
	x.trees[[3]inv.Action{t.First, t.Next[0], t.Next[1]}] = true
	if t.Next[0] != t.Next[1] {
		x.adaptive++
	}
	var paths histogram
	observe := func(key, loaded int) {
		b := load(firstSeed+i, k, loaded)
		checks := 0
		bits, v := run(mode, k, m, t, func(a inv.Action) int {
			checks++
			if checks > budget {
				panic("third measurement")
			}
			return reading(b.Sensor.Read(b.Masses, a), a, mode == "nonlinear")
		})
		if mode == "learned" {
			x.audit.observe(b.Masses, t, bits, v.Pick == key || v.Pick < 0 && k.Claim == key)
		}
		x.counts.add(v, key, k.Claim, checks)
		x.perSeed[i].add(v, key, k.Claim, checks)
		paths[key][2*bits[0]+bits[1]]++
	}
	for key := range k.Tare {
		if mode == "disconnected" {
			for decoy := range k.Tare {
				observe(key, decoy)
			}
		} else {
			observe(key, key)
		}
	}
	x.information += paths.information()
}

func benchmark() map[string]any {
	logs := map[string]*ledger{}
	for i := range seeds {
		seed := firstSeed + i
		trained := models(seed)
		held := sim.Bench{Seed: seed + probeOffset, Sensor: sim.Instrument(seed)}.Calibration(probes)
		bank := kits(seed)
		for mode, m := range trained {
			if i == 0 {
				logs[mode] = &ledger{trees: make(map[[3]inv.Action]bool)}
			}
			x := logs[mode]
			if mode == "learned" {
				x.audit.start(seed, m, held)
			}
			x.bitHits += probe(m, held, mode == "nonlinear")
			for _, k := range bank {
				x.measure(i, k, mode, m)
			}
		}
	}
	scores, paired := map[string]any{}, map[string]any{}
	for name, x := range logs {
		scores[name] = x.summary()
	}
	for _, pair := range [][2]string{
		{"learned", "old"}, {"learned", "zero"}, {"learned", "shuffled"}, {"learned", "oriented"},
		{"learned", "fixed"}, {"oracle", "learned"}, {"learned", "learn32"},
		{"warm", "learn32"}, {"warm", "donor"}, {"warm", "reversed"}, {"warm", "permuted"},
		{"reversed", "learn32"}, {"permuted", "learn32"},
		{"averaged", "learned"}, {"averaged", "donor"}, {"pooled", "averaged"}, {"averaged", "opposed"},
	} {
		a, b := pair[0], pair[1]
		paired[a+"_minus_"+b] = logs[a].minus(logs[b])
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "kits_per_seed": kitsPerSeed, "kits": seeds * kitsPerSeed,
		"key_mass": keyMass, "budget": budget, "calibration": calibration, "bit_probes": probes,
		"instrument":  "Each seed has ten independently drawn gain magnitudes (6 to 14), opposite signs on the two sides and a fixed offset from -24 to +24. Odd seeds reverse the side signs. The device reports one if the adjusted sum exceeds zero.",
		"standards":   "Uniform random legal placements, four known masses from 8 to 24 g and one loose weight from 1 to 6 g. Learn from the first 8, 32, 64, 128 or all 256 observed bits. Zero freezes every coefficient at zero. Shuffled permutes just the calibration bits.",
		"tests":       "Every policy gets the same public tare masses (8 to 18 g), loose weight (1 to 6 g) and uniform claim. Cross each kit with all four keys. Bit accuracy uses a separate stream of known standards after freezing, independently of the two unknown-load readings per case.",
		"controls":    "Old uses the previous planner and decoder with the median bias for bit prediction. Oriented fits only the global sign of an equal-gain comparator. Fixed evaluates AB versus CD then AC versus BD using the learned decoder. Oracle receives the exact coefficients.",
		"transfer":    "Donor learns on an independent 256 standards from the same instrument. Warm starts from those eleven encoded coefficients and trains on the same 32 new observations as learn32. Permuted shuffles the ten donor gains first. Reversed uses an independently trained donor from the sign-reversed instrument.",
		"combination": "Averaged takes the mean of corresponding coefficients in learned and donor, truncating toward zero. Opposed uses a donor from the reversed sensor. Pooled starts from zero on all 512 observations in donor then target order.",
		"stress":      "Nonlinear inverts the output when the loose weight is present throughout calibration, probes and trials. Disconnected uses the learned model and working probes, then measures a decoy load independently crossed with every true key.",
		"scoring":     "Accuracy retains the public claim on deferral. Strict accuracy counts deferrals as failures. Unique counts a single predicted survivor. Information is mean mutual information between key and both observed bits conditional on instrument and kit. Paired accuracy differences use t intervals across 128 seed means.",
		"replay":      "Five selected illustrations from seed 96009, using inventories one and five. The complete benchmark includes all sampled kits.",
	}
	return map[string]any{"design": design, "scores": scores, "paired": paired, "replay": replay(), "novelty": logs["learned"].audit.summary()}
}
