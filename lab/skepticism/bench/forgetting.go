package main

import (
	"math"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	f "github.com/WillBeebe/cogitamus/lab/forgetting"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	"github.com/WillBeebe/cogitamus/review"
)

const (
	forgetBase  = 6_170_000
	forgetFresh = 7_170_000
)

var memoryModes = []string{"adaptive", "full", "four", "two", "eight", "decay", "oracle"}
var memoryScenarios = []string{"partial", "stable", "switch", "repeat", "transient"}

// No simulator data is passed to the receiver. All three live policies
// receive the same two rows. The remaining controls replay exactly those
// purchases. Only the oracle gets a signal on the first round of a new rate.
func memoryStep(m *f.Memory, mode string, i int, r *scene) f.Verdict {
	p := m.Plan(i, r.Lessons)
	rows := [s.Budget]d.Sample{}
	for k, j := range p.Picks {
		rows[k] = r.Checks[j]
	}
	v, err := m.Finish(mode, p, r.Lessons, rows)
	if err != nil {
		panic(err)
	}
	return v
}

type memoryRow struct {
	Rates    [n]int    `json:"rates"`
	Disagree [n]bool   `json:"disagree"`
	Inverted [n]bool   `json:"inverted"`
	Keep     [n]int    `json:"keep"`
	Flip     [n]int    `json:"flip"`
	Adaptive f.Verdict `json:"adaptive"`
	Full     f.Verdict `json:"full"`
	Four     f.Verdict `json:"four"`
}

func memoryReplay(e *episode) []memoryRow {
	var a, b, c f.Memory
	var rows []memoryRow
	for i := range e {
		r := &e[i]
		rows = append(rows, memoryRow{r.Rates, r.Disagree, r.Inverted, r.Keep, r.Flip,
			memoryStep(&a, "adaptive", i, r), memoryStep(&b, "full", i, r), memoryStep(&c, "four", i, r)})
	}
	return rows
}

type keyCount struct{ hits, cases int }

func (k *keyCount) add(hits int) { k.hits += hits; k.cases += 4 }
func (k keyCount) accuracy() any { return fraction(k.hits, k.cases) }

type memoryTotals struct {
	total, off, changed, stable keyCount
	post                        [3]keyCount
	checks                      int
	loss                        float64
}

func (a *memoryTotals) report() map[string]any {
	var post [3]any
	for k, x := range a.post {
		post[k] = x.accuracy()
	}
	return map[string]any{"accuracy": a.total.accuracy(), "cases": a.total.cases, "correct": a.total.hits, "checks": a.checks, "unchecked": a.off.accuracy(), "changed": a.changed.accuracy(), "changed_cases": a.changed.cases, "stable": a.stable.accuracy(), "stable_cases": a.stable.cases, "post": post, "brier": round(a.loss / float64(a.checks))}
}

// Fixed windows and a fixed exponential decay are alternative ways to
// downweight old evidence. The common prior always has its original mass.
type control [n][]bool

func (c *control) decide(mode string, i int, r *scene, previous [n]int, predictor *f.Dynamics) f.Verdict {
	var v f.Verdict
	for j, hist := range c {
		if predictor != nil {
			v.Probability[j] = int(math.Floor(predictor.Forecast(hist)*1e6 + 0.5))
			v.Reverse[j] = review.LikelyDisagreement(v.Probability[j])
			continue
		}
		if mode == "oracle" && previous[j] != r.Rates[j] {
			hist = nil
			c[j] = nil
		}
		limit := len(hist)
		switch mode {
		case "two":
			limit = min(2, limit)
		case "eight":
			limit = min(8, limit)
		case "oracle", "decay":
		default:
			panic("unknown memory control")
		}
		num, den := 1., 3.
		for k := range limit {
			w := 1.
			if mode == "decay" {
				w = math.Exp2(-float64(k) / 4)
			}
			den += w
			if hist[len(hist)-1-k] {
				num += w
			}
		}
		v.Probability[j] = int(math.Floor(1e6*num/den + 0.5))
		v.Reverse[j] = review.LikelyDisagreement(v.Probability[j])
	}
	for k := range s.Budget {
		j := (i*s.Budget + k) % n
		v.Picks[k] = j
		b := s.Disagrees(r.Lessons[j], r.Checks[j])
		v.Reverse[j], v.Disagree[k] = b, b
		c[j] = append(c[j], b)
	}
	return v
}

// The event times below are evaluator-only. A changing teacher enters the
// changed group on its first new-rate lesson. A teacher that never changes
// contributes all 64 lessons to the preservation score.
func transitions(e *episode) (when [n]int) {
	for j := range n {
		when[j] = s.Rounds
		for i := 1; i < s.Rounds; i++ {
			if e[i].Rates[j] != e[i-1].Rates[j] {
				when[j] = i
				break
			}
		}
	}
	return
}

func memoryScore(a *memoryTotals, e *episode, mode string, predictor *f.Dynamics) int {
	var m f.Memory
	var c control
	start := a.total.hits
	first := transitions(e)
	for i := range e {
		r := &e[i]
		var v f.Verdict
		switch mode {
		case "adaptive", "four", "full":
			v = memoryStep(&m, mode, i, r)
		default:
			v = c.decide(mode, i, r, e[max(0, i-1)].Rates, predictor)
		}
		for slot, j := range v.Picks {
			if j != (i*s.Budget+slot)%n || v.Disagree[slot] != r.Disagree[j] || v.Reverse[j] != r.Disagree[j] {
				panic("mismatched audit")
			}
			err := float64(v.Probability[j]) / 1e6
			if v.Disagree[slot] {
				err--
			}
			a.loss += err * err
			a.checks++
		}
		for j := range n {
			hits := r.Keep[j]
			if v.Reverse[j] {
				hits = r.Flip[j]
			}
			a.total.add(hits)
			if j != v.Picks[0] && j != v.Picks[1] {
				a.off.add(hits)
			}
			if first[j] == s.Rounds {
				a.stable.add(hits)
			}
			if age := i - first[j]; age >= 0 {
				a.changed.add(hits)
				if age < 24 {
					a.post[age/8].add(hits)
				}
			}
		}
	}
	return a.total.hits - start
}

func memoryCompare(b *bank, first int, scenario string, modes []string, reference string, estimators map[string]*f.Dynamics) map[string]any {
	totals := map[string]*memoryTotals{}
	results := map[string][]int{}
	for _, mode := range modes {
		totals[mode] = &memoryTotals{}
	}
	if scenario == "switch" {
		scenario = "change"
	}
	for i := range schedules {
		e := schedule(b, first+i, scenario)
		for _, mode := range modes {
			results[mode] = append(results[mode], memoryScore(totals[mode], e, mode, estimators[mode]))
		}
	}
	scores, paired := map[string]any{}, map[string]any{}
	for _, mode := range modes {
		scores[mode] = totals[mode].report()
		if mode != reference {
			paired[mode] = pair(results[reference], results[mode])
		}
	}
	return map[string]any{"scores": scores, "paired": paired}
}

func forgetStudy(b *bank, first int) map[string]any {
	blocks := map[string]any{}
	for _, scenario := range memoryScenarios {
		blocks[scenario] = memoryCompare(b, first, scenario, memoryModes, "adaptive", nil)
	}
	result := map[string]any{"scenarios": blocks, "design": map[string]any{
		"teachers": n, "rounds": s.Rounds, "checks": s.Budget, "schedules": schedules, "instruments": size,
		"first_seed": first, "sample_offset": sampleOffset, "hazard": 0.1, "prior": []int{1, 2},
		"rates":      [n]int{5, 5, 5, 5, 50, 50, 95, 95},
		"assignment": "Each schedule permutes all 512 instruments and assigns eight persistent teacher slots. Every policy checks two slots in the same fixed rotation. No outcomes or rate labels reach a learner.",
		"scenarios":  "Partial changes one 5% rate to 95% and vice versa at separate rounds drawn from 17–24 and 33–40. Repeat restores both after 20 rounds each. Switch swaps all four 5% slots with the others at round 33. Stable has no changes. Transient corrupts exactly one independent check per teacher in an otherwise stable schedule.",
		"memory":     "Adaptive averages over possible run lengths with a 10% prior chance of a fresh regime between successive paid checks of that teacher. Full, two, four and eight count all or the last k checks. Decay halves likelihood weights every four paid checks. Oracle resets exactly when a hidden rate changes. All use Beta(1,2) priors and the same current check override.",
		"scores":     "Strict accuracy over four key positions per lesson. Changed starts at each affected teacher's first rate switch. Post shows three successive eight-round blocks from that point. Stable uses never-changing teachers. Unchecked excludes paid lessons. Brier is mean squared disagreement prediction error on checks before observing them. Absent strata are null.",
		"paired":     "Adaptive minus comparator in overall accuracy. Descriptive 95% paired t intervals across schedules conditional on a fixed instrument bank. Each schedule is one unit. Replay uses the first original partial schedule.",
	}}
	if first == forgetBase {
		result["replay"] = memoryReplay(schedule(b, first, "partial"))
	}
	return result
}
