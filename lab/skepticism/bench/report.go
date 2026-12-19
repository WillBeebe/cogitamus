package main

import (
	"math"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
)

var policies = []string{"learn", "random", "count", "rotate", "conflict", "reset", "greedy", "local", "trust", "all"}
var scenarios = []string{"stable", "shuffle", "change", "noise", "clean"}

// Even the control policies receive only their two selected rows. The
// uniform and memory-reset arms use the same two purchases. Local reuses
// the learner's choices but discards its correction on unchecked streams.
func buy(memory *s.Memory, mode string, round int, r *scene) s.Verdict {
	rank := mode
	if mode == "random" || mode == "reset" {
		rank = "rotate"
	}
	if mode == "local" {
		rank = "learn"
	}
	if mode == "reset" {
		*memory = s.Memory{}
	}
	plan := memory.Plan(rank, round, r.Lessons)
	if mode == "random" || mode == "reset" {
		plan.Picks = r.Random
	}
	var checked [s.Budget]d.Sample
	for k, j := range plan.Picks {
		checked[k] = r.Checks[j]
	}
	v, err := memory.Finish(plan, r.Lessons, checked)
	if err != nil {
		panic(err)
	}
	if mode == "local" {
		v.Reverse = [n]bool{}
		for k, j := range v.Picks {
			v.Reverse[j] = v.Disagree[k]
		}
	}
	return v
}

type replayRow struct {
	Rates    [n]int    `json:"rates"`
	Inverted [n]bool   `json:"inverted"`
	Disagree [n]bool   `json:"disagree"`
	Keep     [n]int    `json:"keep"`
	Flip     [n]int    `json:"flip"`
	Learn    s.Verdict `json:"learn"`
	Count    s.Verdict `json:"count"`
}

func replay(e *episode) []replayRow {
	var learn, count s.Memory
	var out []replayRow
	for i := range e {
		r := &e[i]
		out = append(out, replayRow{r.Rates, r.Inverted, r.Disagree, r.Keep, r.Flip,
			buy(&learn, "learn", i, r), buy(&count, "count", i, r)})
	}
	return out
}

type tally struct {
	zero, zeroHits, zeroPaid                                          int
	correct, cases, checks, unchecked, off, reversals, helped, harmed int
	quiet, saved, inverted, ordinary, cleanHits                       int
	score, volatile, paid                                             [4]int
}

// No return path from scoring to the pupil. All four possible keys are
// scored under the same orientation selected before seeing the inventory.
func (a *tally) record(i int, r *scene, paid, reverse [n]bool) {
	q := i / (s.Rounds / 4)
	for j := range n {
		hits := r.Keep[j]
		if reverse[j] {
			a.reversals++
			hits = r.Flip[j]
			if hits > r.Keep[j] {
				a.helped++
			}
			if hits < r.Keep[j] {
				a.harmed++
			}
		}
		if paid[j] {
			a.checks++
			a.paid[q]++
			if r.Rates[j] == 50 {
				a.volatile[q]++
			}
		} else {
			a.unchecked += 4
			a.off += hits
		}
		a.correct += hits
		a.cases += 4
		a.score[q] += hits
		if r.Inverted[j] {
			a.inverted += 4
			if r.Lessons[j].Misses == 0 {
				a.zero += 4
				a.zeroHits += hits
				if paid[j] {
					a.zeroPaid++
				}
			}
			if !r.Lessons[j].Review() {
				a.quiet += 4
				a.saved += hits
			}
		} else {
			a.ordinary += 4
			a.cleanHits += hits
		}
	}
}

func score(a *tally, e *episode, mode string) int {
	start := a.correct
	var m s.Memory
	var history window
	for i := range e {
		r := &e[i]
		var paid, reverse [n]bool
		switch mode {
		case "all":
			for j := range n {
				paid[j] = true
				reverse[j] = r.Disagree[j]
			}
		case "trust":
			// Free baseline, accepts every lesson.
		default:
			rank := mode
			if mode == "recent" {
				rank = "learn"
			}
			v := buy(&m, rank, i, r)
			if mode == "recent" {
				history.trim(&m, v)
			}
			for _, j := range v.Picks {
				paid[j] = true
			}
			reverse = v.Reverse
		}
		a.record(i, r, paid, reverse)
	}
	return a.correct - start
}

func round(f float64) float64 { return math.Round(f*1e6) / 1e6 }
func fraction(a, b int) any {
	if b == 0 {
		return nil
	}
	return round(float64(a) / float64(b))
}
func (a *tally) report() map[string]any {
	var curve, allocation [4]any
	total := 0
	for i := range curve {
		curve[i] = fraction(a.score[i], a.cases/4)
		allocation[i] = fraction(a.volatile[i], a.paid[i])
		total += a.volatile[i]
	}
	return map[string]any{
		"cases": a.cases, "correct": a.correct, "accuracy": fraction(a.correct, a.cases),
		"checks": a.checks, "flips": a.reversals, "helped": a.helped, "harmed": a.harmed,
		"early": curve[0], "late": curve[3], "quarters": curve, "volatile_by_quarter": allocation,
		"volatile": fraction(total, a.checks), "unchecked": fraction(a.off, a.unchecked),
		"inverted_lessons": a.inverted / 4, "quiet_inversions": a.quiet / 4,
		"zero_inversions": a.zero / 4, "zero_accuracy": fraction(a.zeroHits, a.zero), "zero_checks": a.zeroPaid,
		"quiet_accuracy": fraction(a.saved, a.quiet), "ordinary_accuracy": fraction(a.cleanHits, a.ordinary),
	}
}

// The schedule, not the individual key, is the unit of comparison. These
// descriptive t intervals condition on the fixed bank of 512 instruments.
func pair(a, b []int) map[string]float64 {
	mean, ss := 0., 0.
	for i, x := range a {
		f := float64(x-b[i]) / float64(4*size)
		delta := f - mean
		mean += delta / float64(i+1)
		ss += delta * (f - mean)
	}
	if len(a) != 128 || len(b) != 128 {
		panic("expected 128 paired schedules")
	}
	w := 1.978819535 * math.Sqrt(ss/(128*127))
	return map[string]float64{"mean": round(mean), "lower": round(mean - w), "upper": round(mean + w)}
}

func compare(b *bank, first int, scenario string, modes []string) map[string]any {
	totals := map[string]*tally{}
	runs := map[string][]int{}
	for _, p := range modes {
		totals[p] = &tally{}
	}
	for i := range schedules {
		e := schedule(b, first+i, scenario)
		for _, p := range modes {
			runs[p] = append(runs[p], score(totals[p], e, p))
		}
	}
	scores, paired := map[string]any{}, map[string]any{}
	for _, p := range modes {
		scores[p] = totals[p].report()
		if p != "learn" {
			paired[p] = pair(runs["learn"], runs[p])
		}
	}
	return map[string]any{"scores": scores, "paired": paired}
}

func benchmark(b *bank, first int) map[string]any {
	results := map[string]any{}
	for _, name := range scenarios {
		results[name] = compare(b, first, name, policies)
	}
	out := map[string]any{"scenarios": results, "design": map[string]any{
		"teachers": n, "rounds": s.Rounds, "checks": s.Budget, "schedules": schedules, "instruments": size,
		"first_seed": first, "sample_offset": sampleOffset, "rates": [n]int{5, 5, 5, 5, 50, 50, 95, 95},
		"allocation": "Each schedule shuffles the same instrument bank without replacement. Hidden rates in percent refer to full training and monitor inversion. Shuffle reassigns them every round. Change swaps low rates with the other rates after round 32. Noise corrupts 10% of independent checks in expectation. Clean has no deliberate inversions.",
		"policies":   "Learn ranks posterior orientation uncertainty. Conflict ranks disagreement. Both force a revisit every other round. Greedy drops forced exploration. Count ranks reported misses. Rotate cycles. Random chooses uniformly. Reset clears random's memory each round. Local uses learned purchases and only corrects audited lessons. Trust buys none. All buys eight.",
		"scoring":    "Strict key accuracy across four locations per lesson, two measurements per key. Unchecked refers to lessons without an independent standard. Quiet inversions are inverted lessons reporting at most 10 misses out of 64. Zero restricts that subset to exactly zero misses. Ordinary accuracy is on non-inverted lessons. Flips, helped and harmed count lessons relative to trust. Volatile is the fraction of checks on teachers with a 50 percent fault rate. Quarters span 16 rounds.",
		"paired":     "Learn minus comparator. Descriptive 95% t intervals over paired schedule means conditional on a fixed pool. No key feedback. Replay is the first original schedule.",
	}}
	if first == base {
		out["replay"] = replay(schedule(b, first, "stable"))
	}
	return out
}
