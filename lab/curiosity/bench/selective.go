package main

import (
	"encoding/json"
	"os"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

const selectiveFirstSeed = 10001

func (t *witnessTrial) recentAnswers() []c.Answer {
	history := make([]c.Answer, window)
	for i, o := range t.history[len(t.history)-window:] {
		history[i] = c.Answer{Role: o.role, Success: o.hit}
	}
	return history
}

func (t *witnessTrial) evaluateSelective(changed [plans]float64) map[string]*streamResult {
	// Preserve the original six controls and replay their precommitted
	// options and potential replies independently for the new variants.
	results := t.evaluate(changed)
	for _, name := range []string{"selective", "reset_only"} {
		player := c.NewSelective(t.profile, t.recentAnswers(), name == "selective")
		s := &streamResult{}
		current := rates[t.profile]
		for i := range t.turns {
			if i == t.before {
				current = changed
			}
			w := &t.turns[i]
			s.turn(player, w.prompt, replies(w, current), t.before)
		}
		results[name] = s
	}
	return results
}

// The original paired estimator takes the left member from "adaptive".
// Project into a new map so the old adaptive control remains available.
func (runs *streamRuns) selectiveMinus(name string) map[string]phases {
	var pair streamRuns
	for i, r := range runs {
		pair[i] = map[string]*streamResult{"adaptive": r["selective"], "other": r[name]}
	}
	return pair.paired("other")
}

func (runs *streamRuns) selectiveSummary(stable bool) map[string]any {
	scores := map[string]phases{}
	for name := range runs[0] {
		scores[name] = runs.mean(name)
	}
	gains := map[string]map[string]phases{}
	for _, name := range []string{"rolling", "reset_only", "adaptive", "frozen"} {
		gains[name] = runs.selectiveMinus(name)
	}
	diagnostics := map[string]any{}
	for _, name := range []string{"adaptive", "no_probe", "selective", "reset_only"} {
		diagnostics[name] = runs.diagnostics(name, stable)
	}
	return map[string]any{"scores": scores, "diagnostics": diagnostics, "selective_minus": gains}
}

func selectiveBenchmark() {
	results := map[string]*streamRuns{}
	for name := range schedules {
		results[name] = new(streamRuns)
	}
	for i := range streamSeeds {
		trial := newWitnessTrial(uint64(selectiveFirstSeed + i))
		for name, schedule := range schedules {
			results[name][i] = trial.evaluateSelective(schedule[trial.profile])
		}
	}
	scenarios := map[string]any{}
	for name, runs := range results {
		scenarios[name] = runs.selectiveSummary(name == "stable")
	}
	design := map[string]any{
		"seeds": streamSeeds, "profiles": "seeds 10001 through 10128, odd cedar, even birch",
		"training_worlds": checkpoints[len(checkpoints)-1], "questions_per_turn": 1,
		"holdout_counts": holdout.counts, "roles": roles, "post_probabilities": schedules,
		"before": "unchanged rates for a hidden uniform 128 to 256 turns inclusive",
		"after":  after, "rolling": "last 64 chosen answers for this witness including training",
		"initial_history": "selective and reset_only receive the last 64 chosen training answers for this witness",
		"scores":          "mean realized bits per turn, equal weight per stream",
		"intervals":       "paired 95% Student t over seed differences",
		"detection":       "fraction of streams with an alarm within the given number of turns after the change",
		"median_lag":      "first post-change alarm, conditional on detection within 256 turns, starting at 1",
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(map[string]any{"design": design, "scenarios": scenarios}); err != nil {
		panic(err)
	}
}
