package main

import (
	"math/rand/v2"
	"runtime"
	"slices"
	"sync"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/recursive/sim"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
)

const stressFirst = 2_112_001

var stressLevels = []struct {
	name    string
	percent int
}{
	{"clean", 0}, {"noise10", 10}, {"noise20", 20}, {"noise30", 30}, {"inverted", 100},
}

// The same draws apply to each rate. Ten percent corruption is a
// subset of the twenty percent corruption on exactly the same inputs.
// The inverted control changes every label, including the monitor.
func corrupt(clean []d.Sample, seed, percent int) ([]d.Sample, int) {
	rows := slices.Clone(clean)
	rng := rand.New(rand.NewPCG(uint64(seed), 37))
	changed := 0
	for i := range rows {
		if rng.IntN(100) < percent {
			rows[i].Bit ^= 1
			changed++
		}
	}
	return rows, changed
}

func stressed(seed, percent int) (record, int) {
	b := sim.Bench{Sensor: sim.Instrument(seed, "four"), Seed: seed}
	rows, changed := corrupt(b.Calibration(calibration), seed, percent)
	lesson := u.Teach(rows, true)
	report := transfer(lesson)
	lesson.Misses = u.Masked
	masked := transfer(lesson)
	inherited := u.Keep(masked)
	warned := report.Review()
	// Compute the always-review counterfactual on every instrument. Its
	// scores are available to the report policy only when flagged.
	fresh := sim.Bench{Sensor: b.Sensor, Seed: seed + u.Offset}
	update := u.RepairFour(report, fresh.Calibration(standards))
	x := record{misses: report.Misses, warned: warned, accepted: warned && update.Accepted,
		scores: map[string]score{
			"masked": evaluate(b, inherited, false, false),
			"always": evaluate(b, update.Model, true, false),
		},
	}
	x.scores["report"] = x.scores["masked"]
	if warned {
		x.scores["report"] = x.scores["always"]
		x.programChanged = !slices.Equal(inherited.Program, update.Model.Program)
		x.weightsChanged = inherited.Weights != update.Model.Weights
	}
	return x, changed
}

// Under uniform selection without replacement, every instrument gets
// reviewed with the same marginal probability. This gives the exact
// expected aggregate accuracy for a matched number of reviews.
func randomExpectation(records []record) map[string]any {
	reviews, cases := 0, 0
	base, bits, delta, bitDelta := 0, 0, 0, 0
	for _, r := range records {
		a, b := r.scores["masked"], r.scores["always"]
		cases += a.cases
		reviews += r.scores["report"].reviews
		base += a.correct
		bits += a.hits
		delta += b.correct - a.correct
		bitDelta += b.hits - a.hits
	}
	n := len(records)
	return map[string]any{
		"reviews": reviews, "standards": reviews * standards,
		"accuracy":     round(ratio(n*base+reviews*delta, n*cases)),
		"bit_accuracy": round(ratio(n*bits+reviews*bitDelta, n*n*probes)),
	}
}

func stressCondition(records []record, changed int) map[string]any {
	var accepted []record
	var warned, p, w int
	for _, x := range records {
		if x.warned {
			warned++
		}
		if x.accepted {
			accepted = append(accepted, x)
		}
		if x.programChanged {
			p++
		}
		if x.weightsChanged {
			w++
		}
	}
	review := impact(accepted, "report")
	review["warned"], review["accepted"], review["rejected"] = warned, len(accepted), warned-len(accepted)
	review["program_changed"], review["weights_changed"] = p, w
	scores := map[string]any{}
	for _, mode := range []string{"masked", "report", "always"} {
		scores[mode] = summary(records, mode)
	}
	return map[string]any{
		"instruments": len(records), "flipped": changed, "total_bits": len(records) * calibration,
		"review": review, "scores": scores, "random": randomExpectation(records),
		"paired": map[string]any{
			"report_minus_masked": paired(records, "masked"),
			"report_minus_always": paired(records, "always"),
		},
	}
}

func stress() map[string]any {
	// Each condition reuses instrument settings, policy, inventories,
	// standards, and probes. Only the teacher's calibration bits vary.
	type result struct {
		record  record
		changed int
	}
	all := make([]result, len(stressLevels)*seeds)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), 12) {
		workers.Go(func() {
			for i := range jobs {
				all[i].record, all[i].changed = stressed(stressFirst+i%seeds, stressLevels[i/seeds].percent)
			}
		})
	}
	for i := range all {
		jobs <- i
	}
	close(jobs)
	workers.Wait()

	conditions := map[string]any{}
	for i, level := range stressLevels {
		total := 0
		records := make([]record, seeds)
		for j, v := range all[i*seeds : (i+1)*seeds] {
			records[j] = v.record
			total += v.changed
		}
		conditions[level.name] = stressCondition(records, total)
	}
	return map[string]any{
		"conditions": conditions,
		"design": map[string]any{
			"first_seed": stressFirst, "seeds": seeds, "family": "four", "max_slots": 4,
			"calibration": calibration, "standards": standards, "bit_probes": probes,
			"kits_per_seed": kitsPerSeed, "budget": budget,
			"corruption": "For each teacher calibration row draw PCG(seed,37).IntN(100). Flip that bit below the specified rate in percent. Clean flips none. Inverted flips all 256, including the 64 monitor labels. All other streams stay clean.",
			"controls":   "Both minds can use at most four slots. Masked never reviews. Report reviews on more than ten misses. Always reviews all instruments. Random averages exactly over uniform subsets matching the number of report reviews in that condition.",
			"scoring":    "Two checks per unknown key. Accuracy retains the public claim on deferral. Strict accuracy counts deferral as failure. Each accepted instrument contributes one comparison with its own inherited model on probes and keys.",
		},
	}
}
