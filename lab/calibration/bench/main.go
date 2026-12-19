package main

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"

	c "github.com/WillBeebe/cogitamus/lab/calibration"
)

const (
	firstSeed   = 60001
	seeds       = 128
	phaseLength = 192
)

const (
	rolling = iota
	nominal
	shuffled
	oracle
	policies
)

var names = [policies]string{"rolling", "advertised", "shuffled", "oracle"}

type scores struct {
	correct, correctChanges, falseChanges, harms, deferred, topThree, absoluteError int
	brier                                                                           float64
	perSeed                                                                         [seeds]int
}

// A hold leaves the original plan in force and can be wrong. The Brier
// score evaluates the entire posterior, even on cases that end in a hold.
func (s *scores) record(seed, original, truth int, d decision, rating, actual rates) {
	final := d.result.Pick
	if final < 0 {
		s.deferred++
		final = original
	}
	if final == truth {
		s.correct++
		s.perSeed[seed]++
	}
	if final != original {
		if final == truth {
			s.correctChanges++
		} else {
			s.falseChanges++
			if original == truth {
				s.harms++
			}
		}
	}
	for j, x := range d.result.Prob {
		if j == truth {
			x -= 1
		}
		s.brier += x * x
	}
	for j, x := range rating {
		s.absoluteError += max(x-actual[j], actual[j]-x)
	}
	for _, origin := range d.origins {
		if origin <= 3 {
			s.topThree++
		}
	}
}

func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }

func (s *scores) report(n int) map[string]any {
	var precision any
	if edits := s.correctChanges + s.falseChanges; edits > 0 {
		precision = round(float64(s.correctChanges) / float64(edits))
	}
	return map[string]any{
		"accuracy":        round(float64(s.correct) / float64(n)),
		"correct_changes": s.correctChanges, "false_changes": s.falseChanges, "harms": s.harms,
		"precision": precision, "deferrals": round(float64(s.deferred) / float64(n)),
		"brier":           round(s.brier / float64(n)),
		"mae":             round(float64(s.absoluteError) / float64(n*c.Count*100)),
		"top_three_share": round(float64(s.topThree) / float64(n*budget)),
	}
}

// Investigations sharing a history are dependent. Pair seed means instead.
func (s *scores) minus(other *scores, n int) map[string]float64 {
	mean := float64(s.correct-other.correct) / float64(n)
	var sum float64
	for seed, x := range s.perSeed {
		d := float64(x-other.perSeed[seed])/float64(n/seeds) - mean
		sum += d * d
	}
	width := 1.978819535 * math.Sqrt(sum/(seeds*(seeds-1))) // t(.975), 127 df
	return map[string]float64{"mean": round(mean), "lower_95": round(mean - width), "upper_95": round(mean + width)}
}

type block struct {
	n      int
	total  rates
	scores [policies]scores
}

func (b *block) record(seed int, w trial, ratings [policies]rates, decisions [policies]decision) {
	b.n++
	for j, x := range ratings[rolling] {
		b.total[j] += x
	}
	for j, d := range decisions {
		b.scores[j].record(seed, w.public.original, w.truth, d, ratings[j], ratings[oracle])
	}
}

func (b *block) report(e equipment) map[string]any {
	var mean [c.Count]float64
	for j, v := range b.total {
		mean[j] = round(float64(v) / float64(b.n))
	}
	table := map[string]any{}
	for j, name := range names {
		table[name] = b.scores[j].report(b.n)
	}
	return map[string]any{
		"actual": e.actual(), "learned": mean, "scores": table, "cases": b.n,
		"rolling_minus_advertised": b.scores[rolling].minus(&b.scores[nominal], b.n),
	}
}

// One tracker per uninterrupted stream, with no reset on failure or repair.
// Use the rolling ratings BEFORE the current row is collected. A shuffled
// control permutes those ratings each time to break reader identification.
func runStream(condition string, seed int, score func(int, trial, [policies]rates, [policies]decision)) {
	r := rand.New(rand.NewPCG(uint64(firstSeed+seed), 1))
	tracker, err := c.New(advertised)
	if err != nil {
		panic(err)
	}
	for i := range 3 * phaseLength {
		during := i/phaseLength == 1
		e := intervention(condition, during)
		w := draw(r, e)
		ratings := [policies]rates{rolling: tracker.Ratings(), nominal: advertised, oracle: e.actual()}
		for j, k := range r.Perm(c.Count) {
			ratings[shuffled][j] = ratings[rolling][k]
		}
		var decisions [policies]decision
		for j, accuracy := range ratings {
			decisions[j] = investigate(w.public, accuracy, func(k int) int { return w.readings[k] })
		}
		score(i, w, ratings, decisions)
		if err := tracker.Observe(w.row); err != nil {
			panic(err)
		}
	}
}

func simulate(condition string, stream *block) map[string]any {
	var halves [6]block
	var failure block
	for seed := range seeds {
		runStream(condition, seed, func(i int, w trial, ratings [policies]rates, decisions [policies]decision) {
			halves[i/(phaseLength/2)].record(seed, w, ratings, decisions)
			if stream != nil {
				stream.record(seed, w, ratings, decisions)
			}
			if i/phaseLength == 1 {
				failure.record(seed, w, ratings, decisions)
			}
		})
	}
	healthy, changed := intervention(condition, false), intervention(condition, true)
	out := map[string]any{"late": halves[3].report(changed)}
	if condition == "drift" {
		out["baseline"] = halves[1].report(healthy)
		out["early"] = halves[2].report(changed)
		out["failure"] = failure.report(changed)
		out["repair_early"] = halves[4].report(healthy)
		out["restored"] = halves[5].report(healthy)
	}
	return out
}

func main() {
	var stream block
	scenarios := map[string]any{"drift": simulate("drift", &stream)}
	for _, name := range []string{"healthy", "degraded", "shared"} {
		scenarios[name] = simulate(name, nil)
	}
	a, b := &stream.scores[rolling], &stream.scores[nominal]
	net := map[string]any{
		"cases":                    stream.n,
		"rolling_accuracy":         round(float64(a.correct) / float64(stream.n)),
		"advertised_accuracy":      round(float64(b.correct) / float64(stream.n)),
		"rolling_minus_advertised": a.minus(b, stream.n),
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "phase_length": phaseLength, "window": c.Window,
		"cases_per_scenario": seeds * 3 * phaseLength, "budget": budget, "readers": c.Count, "advertised": advertised,
		"cost":       "All policies spend three distinct case probes. One extra anonymous target per case costs six readings. Advertised and oracle ignore this calibration stream.",
		"stream":     "Three phases of 192 disputes per seed, no resets. Each dispute shuffles identities with prior 45/45/10, six binary probes (two per split) and one exact alias. Prior observations only.",
		"conditions": "Middle phase only. Drift drops the top three to 55%. Degraded sets all to 60%. Shared flips all channels together on 40% of targets. Healthy is unchanged. Oracle uses true marginal accuracies only.",
		"blocks":     "Baseline, late and restored cover the last 96 cases of their phase. Early and repair_early cover the first 96. Failure covers all 192 affected cases.",
		"metrics":    "Final accuracy includes holds. Precision is null without changes. Brier is summed over three candidates per case. MAE averages absolute rating errors across readers. Top three share counts probes of origins 1–3. Paired 95% t intervals use seed means.",
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(map[string]any{"design": design, "scenarios": scenarios, "drift_stream": net}); err != nil {
		panic(err)
	}
}
