package main

import (
	"math"

	cb "github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/base/decision"
	f "github.com/WillBeebe/cogitamus/lab/forgetting"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
)

const (
	retentionSeed = 14_170_000
	retentionRuns = 64
)

// Fix both purchases before observing either result. A receiver sees only
// the two disagreement bits. Each teacher has its own clock and history.
func baseStep(m *cb.Mind, turn int, r *inputs, active bool) s.Verdict {
	ids := [n]string{"T1", "T2", "T3", "T4", "T5", "T6", "T7", "T8"}
	var v s.Verdict
	if active {
		picks := m.Checks(ids[:], turn, s.Budget)
		if len(picks) != s.Budget || picks[0] == picks[1] {
			panic("Base check budget")
		}
		v.Picks = [s.Budget]int(picks)
	} else {
		v.Picks = (s.Memory{}).Plan("rotate", turn-1, r.Lessons).Picks
	}
	for j, id := range ids {
		if j != v.Picks[0] && j != v.Picks[1] {
			p := m.Forecast(id, turn)
			v.Reverse[j] = decision.Reverse(uint64(math.Round(p * 1e6)))
		}
	}
	for slot, j := range v.Picks {
		disagree := s.Disagrees(r.Lessons[j], r.Checks[j])
		v.Disagree[slot], v.Reverse[j] = disagree, disagree
		if err := m.Observe(ids[j], turn, disagree); err != nil {
			panic(err)
		}
	}
	return v
}

type retention struct {
	tally
	corrupt int
	hits    [retentionRuns]int
}

// Only the evaluator receives the clean comparison scene. Corruption is
// attached to a potential observation, so active policies may miss it.
func (a *retention) run(model cb.Model, mode string, k int, e, clean *episode) {
	var fixed f.Memory
	var lifetime s.Memory
	mind := model.New()
	start := a.correct
	for i := range e {
		r := &e[i]
		var v s.Verdict
		switch mode {
		case "full", "adaptive", "four":
			v = memoryStep(&fixed, mode, i, r).Verdict
		case "learn":
			v = buy(&lifetime, mode, i, r)
		case "base_rotate", "base_active":
			v = baseStep(mind, i+1, &r.inputs, mode == "base_active")
		default:
			panic("unknown retention policy")
		}
		var paid [n]bool
		for slot, j := range v.Picks {
			if paid[j] || v.Disagree[slot] != r.Disagree[j] || v.Reverse[j] != v.Disagree[slot] {
				panic("invalid retention check")
			}
			paid[j] = true
			if clean != nil && clean[i].Checks[j].Bit != r.Checks[j].Bit {
				a.corrupt++
			}
		}
		a.record(i, r, paid, v.Reverse)
	}
	a.hits[k] = a.correct - start
}

// The paired unit is a complete schedule on one shared instrument bank.
// t(.975, 63) is for this panel of 64, unlike the older 128-schedule study.
func (a *retention) minus(b *retention) map[string]float64 {
	var mean, ss float64
	for i, hits := range a.hits {
		diff := float64(hits-b.hits[i]) / (4 * size)
		delta := diff - mean
		mean += delta / float64(i+1)
		ss += delta * (diff - mean)
	}
	w := 1.99834054252 * math.Sqrt(ss/(retentionRuns*(retentionRuns-1)))
	return map[string]float64{"mean": round(mean), "lower": round(mean - w), "upper": round(mean + w)}
}

func baseRetention(model cb.Model) any {
	pool := prepare(retentionSeed)
	blocks := map[string]any{}
	for _, scenario := range []string{"partial", "stable", "transient"} {
		totals := map[string]*retention{}
		for _, mode := range []string{"full", "adaptive", "four", "learn", "base_rotate", "base_active"} {
			totals[mode] = new(retention)
		}
		for k := range retentionRuns {
			e := schedule(pool, retentionSeed+k, scenario)
			var clean *episode
			if scenario == "transient" {
				clean = schedule(pool, retentionSeed+k, "stable")
			}
			for mode, a := range totals {
				a.run(model, mode, k, e, clean)
			}
		}
		scores, paired := map[string]any{}, map[string]any{}
		for mode, a := range totals {
			scores[mode] = map[string]any{
				"accuracy": fraction(a.correct, a.cases), "cases": a.cases, "correct": a.correct,
				"checks": a.checks, "corrupt_checks": a.corrupt, "unchecked": fraction(a.off, a.unchecked),
			}
			if mode != "base_active" {
				paired["base_active_minus_"+mode] = totals["base_active"].minus(a)
			}
			if mode != "base_rotate" && mode != "base_active" && mode != "learn" {
				paired["base_rotate_minus_"+mode] = totals["base_rotate"].minus(a)
			}
		}
		blocks[scenario] = map[string]any{"scores": scores, "paired": paired}
	}
	return map[string]any{"scenarios": blocks, "design": map[string]any{
		"first_seed": retentionSeed, "instruments": size, "schedules": retentionRuns, "rounds": s.Rounds, "teachers": n, "checks": s.Budget,
		"policies": "Every policy buys two checks each round. Full, adaptive, four and base_rotate share a fixed rotation. Learn directs checks with lifetime counts. Base_active uses the inherited model for both purchases and reversals.",
		"scoring":  "Each schedule scores all four key positions for every lesson, withholding results from the learner. Transient corrupts one potential reading per teacher on the rotation calendar. Active policies can encounter fewer corrupt checks.",
		"paired":   "Accuracy differences and descriptive 95% paired t intervals across 64 schedules conditional on the fresh instrument bank.",
	}}
}
