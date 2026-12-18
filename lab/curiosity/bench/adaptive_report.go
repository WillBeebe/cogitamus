package main

import (
	"encoding/json"
	"math"
	"os"
	"slices"
)

const (
	pre = iota
	first32
	last64
	post
)

type phases [4]float64

func (p phases) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]float64{
		"pre": round(p[pre]), "first_32": round(p[first32]),
		"last_64": round(p[last64]), "post": round(p[post]),
	})
}

type streamRuns [streamSeeds]map[string]*streamResult

func (runs *streamRuns) mean(name string) phases {
	var mean phases
	for _, r := range runs {
		for k, v := range r[name].reward {
			mean[k] += v / streamSeeds
		}
	}
	return mean
}

// Pair within seed and scenario. Each witness is one independent replicate,
// regardless of how long its hidden pre-change period lasted.
func (runs *streamRuns) paired(name string) map[string]phases {
	const t975 = 1.978819535 // 127 degrees of freedom
	var mean, lower, upper phases
	for k := range mean {
		for _, r := range runs {
			mean[k] += (r["adaptive"].reward[k] - r[name].reward[k]) / streamSeeds
		}
		var ss float64
		for _, r := range runs {
			d := r["adaptive"].reward[k] - r[name].reward[k] - mean[k]
			ss += d * d
		}
		width := t975 * math.Sqrt(ss/(streamSeeds*(streamSeeds-1)))
		lower[k], upper[k] = mean[k]-width, mean[k]+width
	}
	return map[string]phases{"mean": mean, "lower_95": lower, "upper_95": upper}
}

func (runs *streamRuns) diagnostics(name string, stable bool) map[string]any {
	var turns, probes, alarms, withAlarm, early, preAlarms, role, witness, fast int
	var detected []int
	for _, r := range runs {
		s := r[name]
		turns += s.turns
		probes += s.probes
		alarms += s.alarms
		preAlarms += s.preAlarms
		role += s.roleAlarms
		witness += s.witnessAlarms
		if s.alarms > 0 {
			withAlarm++
		}
		if s.preAlarms > 0 {
			early++
		}
		if s.lag > 0 {
			detected = append(detected, s.lag)
			if s.lag <= 64 {
				fast++
			}
		}
	}
	d := map[string]any{
		"turns": turns, "probes": probes, "alarms": alarms, "pre_alarms": preAlarms,
		"role_alarms": role, "witness_alarms": witness, "pre_alarm_streams": early,
		"fraction_ever_alarming": round(float64(withAlarm) / streamSeeds),
		"alarms_per_1000_turns":  round(1000 * float64(alarms) / float64(turns)),
	}
	if !stable {
		n := len(detected)
		d["detected_streams"] = n
		d["within_64"] = round(float64(fast) / streamSeeds)
		d["within_256"] = round(float64(n) / streamSeeds)
		d["median_lag"] = nil
		if n > 0 {
			slices.Sort(detected)
			d["median_lag"] = float64(detected[(n-1)/2]+detected[n/2]) / 2
		}
	}
	return d
}

func (runs *streamRuns) summary(stable bool) map[string]any {
	scores := map[string]phases{}
	for name := range runs[0] {
		scores[name] = runs.mean(name)
	}
	gains := map[string]map[string]phases{}
	for _, name := range []string{"frozen", "rolling", "no_probe", "cumulative"} {
		gains[name] = runs.paired(name)
	}
	return map[string]any{
		"scores": scores, "adaptive_minus": gains,
		"diagnostics": map[string]any{
			"adaptive": runs.diagnostics("adaptive", stable),
			"no_probe": runs.diagnostics("no_probe", stable),
		},
	}
}

func adaptiveBenchmark() {
	results := map[string]*streamRuns{}
	for name := range schedules {
		results[name] = new(streamRuns)
	}
	for i := range streamSeeds {
		trial := newWitnessTrial(uint64(i + 1))
		for name, schedule := range schedules {
			results[name][i] = trial.evaluate(schedule[trial.profile])
		}
	}
	scenarios := map[string]any{}
	for name, runs := range results {
		scenarios[name] = runs.summary(name == "stable")
	}
	design := map[string]any{
		"seeds": streamSeeds, "profiles": "seeds 1 through 128, odd cedar, even birch",
		"training_worlds": checkpoints[len(checkpoints)-1], "questions_per_turn": 1,
		"holdout_counts": holdout.counts, "roles": roles, "post_probabilities": schedules,
		"before": "unchanged rates for a hidden uniform 128 to 256 turns inclusive",
		"after":  after, "rolling": "last 64 chosen answers for this witness including training",
		"scores":     "mean realized bits per turn, equal weight per stream",
		"intervals":  "paired 95% Student t over seed differences",
		"detection":  "fraction of streams with an alarm within the given number of turns after the change",
		"median_lag": "first post-change alarm, conditional on detection within 256 turns, starting at 1",
	}
	out := json.NewEncoder(os.Stdout)
	out.SetIndent("", "  ")
	if err := out.Encode(map[string]any{"design": design, "scenarios": scenarios}); err != nil {
		panic(err)
	}
}
