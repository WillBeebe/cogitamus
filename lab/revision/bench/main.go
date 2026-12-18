// Simulated, in-memory benchmark. The signed physical experiment is separate.
package main

import (
	"encoding/json"
	"os"
)

const firstSeed, seeds = 40001, 128

var depths = []int{2, 4, 8, 16}
var conditions = []string{"withdraw", "replace", "listener_backup", "sender_backup"}

type score struct {
	Exact  int `json:"exact_worlds"`
	Stale  int `json:"stale_beliefs"`
	Lost   int `json:"lost_beliefs"`
	Missed int `json:"missed_new"`
}

// Count errors per (mind, proposition). A lost belief had valid support both
// before and after the edit. Missing a newly grounded belief is separate.
func (s *score) record(before, want, got snapshot) {
	exact := true
	for i, x := range got {
		for v := range x {
			if !want[i][v] {
				s.Stale++
				exact = false
			}
		}
		for v := range want[i] {
			if !x[v] {
				exact = false
				if before[i][v] {
					s.Lost++
				} else {
					s.Missed++
				}
			}
		}
	}
	if exact {
		s.Exact++
	}
}

// Silent and one-hop controls grant perfect revision to minds that received
// the correction. They isolate the cost of missing communication alone.
func (w world) evaluate(stats *evidence, scores map[string]*score) {
	before, want := w.rebuild(false), w.rebuild(true)
	got := w.revise(before, want, stats)
	silent := before
	silent[0] = want[0]
	direct := silent
	direct[1] = want[1]
	scores["local_only"].record(before, want, silent)
	scores["one_hop"].record(before, want, direct)
	scores["overdelete"].record(before, want, w.overdelete(before))
	scores["revision"].record(before, want, got)
}

func benchmark() map[string]any {
	scores := map[string]*score{"local_only": {}, "one_hop": {}, "overdelete": {}, "revision": {}}
	groups := map[string]evidence{}
	var totals evidence
	for _, mode := range conditions {
		var group evidence
		for _, d := range depths {
			for seed := firstSeed; seed < firstSeed+seeds; seed++ {
				makeWorld(seed, d, mode).evaluate(&group, scores)
			}
		}
		groups[mode] = group
		totals.Worlds += group.Worlds
		totals.Corrections += group.Corrections
		totals.First += group.First
		totals.Second += group.Second
		totals.Observer += group.Observer
		totals.Preserved += group.Preserved
		totals.Dropped += group.Dropped
		totals.Added += group.Added
		totals.Cycles += group.Cycles
	}
	if scores["revision"].Exact != totals.Worlds {
		panic("beliefs differ from rebuild")
	}
	design := map[string]any{
		"first_seed": firstSeed, "seeds": seeds, "depths": depths, "conditions": conditions, "worlds": totals.Worlds,
		"topology":  "A to B to C plus observer D hearing a different subset from A. Each depth is per reasoning stage.",
		"reference": "Rebuild every mind from current premises and declared scopes by repeatedly scanning all Horn rules.",
		"counts":    "Exact requires all four belief sets. Errors are counts per mind and proposition. Lost counts supported old beliefs removed, missed_new counts absent newly grounded beliefs.",
		"controls":  "local_only revises A, one_hop revises A and B, overdelete erases all descendants of withdrawals and forwards scope differences.",
	}
	return map[string]any{"design": design, "scores": scores, "evidence": totals, "by_condition": groups}
}

func main() {
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(benchmark()); err != nil {
		panic(err)
	}
}
