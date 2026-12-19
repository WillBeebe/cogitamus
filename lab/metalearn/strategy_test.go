package main

import (
	"encoding/json"
	"math"
	"os"
	"testing"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func TestStrategyExposure(t *testing.T) {
	for env, id := range []string{"persistent", "volatile", "unstructured"} {
		s := newSchool(panel{ID: id, Seed: 49190000}, env)
		set, last := metaPractice(s)
		if len(set) != 8 || len(set[0]) != 6 || units != 24 || prompts != 16 {
			t.Fatal("study budget changed")
		}
		for g, block := range set {
			var counts [3]int
			for _, o := range block {
				counts[o.context]++
			}
			if counts != [3]int{2, 2, 2} {
				t.Fatalf("%s generation %d: unequal exposure", id, g+1)
			}
		}
		var counts [3]int
		for _, task := range metaExam(last) {
			counts[task.context]++
		}
		if counts != [3]int{8, 8, 8} {
			t.Fatal("unbalanced assessment", id)
		}
		if id == "persistent" && s != last {
			t.Fatal("persistent environment drifted")
		}
		if id == "unstructured" {
			for i, v := range s.favorite {
				s.favorite[i] = (v + 1) % 3
			}
			altered, end := metaPractice(s)
			if altered != set || metaExam(last) != metaExam(end) {
				t.Fatal("hidden favorite influences unstructured devices")
			}
		}
	}
}

// Independently select each policy's probe and invert all the unpurchased
// readings. Neither the handoff nor the intermediate weights may change.
func TestStrategyProbeIsolation(t *testing.T) {
	set, _ := metaPractice(newSchool(panel{ID: "volatile", Seed: 49190000}, 1))
	for _, mode := range []int{adaptive, ownEqual, ownKeep, ownCautious, ownFast, ownFresh} {
		b, masked := m.NewBank(), set
		want := progress{b.Weights}
		for g, block := range set {
			for i, o := range block {
				fixed := b
				fixed.Weights = [4]float64{.25, .25, .25, .25}
				policy := map[int]m.Lesson{
					adaptive: b.Mixture(), ownEqual: fixed.Mixture(), ownKeep: b.Rules[0],
					ownCautious: b.Rules[1], ownFast: b.Rules[2], ownFresh: m.Uniform(),
				}[mode]
				probe, _ := policy.Plan(o.context, o.reference)
				for j := range o.replies {
					if j != probe {
						masked[g][i].replies[j] ^= 1
					}
				}
				b = b.Observe(o.context, o.reference, probe, o.replies[probe])
			}
			b = b.Quantized()
			want[g+1] = b.Weights
		}
		original := set
		var got progress
		if learnRules(&original, mode, nil) != b || original != set || learnRules(&masked, mode, &got) != b || got != want {
			t.Fatal("inconsistent training evidence or handoff", strategiesByID[mode].id)
		}
	}
}

func TestStratifiedInterval(t *testing.T) {
	var diffs [environments][worlds]float64
	for g := range diffs {
		for i := range diffs[g] {
			diffs[g][i] = float64(g - 1)
		}
	}
	if got := stratified(&diffs); got != (interval{}) {
		t.Fatal("between-group variation contributed to uncertainty", got)
	}
	// One outlier of size x gives SE x/256 within a stratum.
	diffs[0][0]++
	diffs[1][0] += 2
	diffs[2][0] += 2
	const mean, width = 5. / 768, 1.96931057 / 256
	if got := stratified(&diffs); math.Abs(got.Gain-mean) > 1e-9 || math.Abs(got.Low-mean+width) > 1e-9 || math.Abs(got.High-mean-width) > 1e-9 {
		t.Fatal("wrong stratified uncertainty", got)
	}
}

// Rebuild the primary paired contrast in consecutive seed order. The
// frozen mixture must reuse the adaptive training path, including probes.
func TestStrategyPairs(t *testing.T) {
	var report struct {
		Runs    []runResult
		Schools int `json:"schools_per_group"`
	}
	raw, err := os.ReadFile("strategy.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatal(err)
	}
	if report.Schools != 256 || len(report.Runs) != 2 {
		t.Fatal("missing schools or replications")
	}
	for run, seed := range []int{49190000, 50190000} {
		r := report.Runs[run]
		if r.Seed != seed || r.Rows[adaptive].interval != (interval{}) || r.Rows[fresh].interval != r.Rows[ownFresh].interval {
			t.Fatal("unexpected seed or baseline contrast", seed)
		}
		var diffs [environments][worlds]float64
		for i := range 768 {
			env := i % 3
			id := [3]string{"persistent", "volatile", "unstructured"}[env]
			set, last := metaPractice(newSchool(panel{ID: id, Seed: seed}, i))
			b := learnRules(&set, adaptive, nil)
			cases := metaExam(last)
			learned := assess(b.Mixture(), atlas, &cases).two
			b.Weights = [4]float64{.25, .25, .25, .25}
			diffs[env][i/3] = assess(b.Mixture(), atlas, &cases).two - learned
		}
		if r.Rows[equal].interval != stratified(&diffs) {
			t.Fatal("primary contrast differs from paired replay", seed)
		}
		for k, row := range r.Rows {
			mean := 0.
			for _, g := range r.Groups {
				mean += g.Brier[k] / 3
			}
			if math.Abs(mean-row.Brier) > 1.1e-9 || math.Abs(row.Brier-r.Rows[adaptive].Brier-row.Gain) > 1.6e-9 {
				t.Fatal("group means, aggregate losses and contrasts disagree", seed, row.ID)
			}
		}
	}
}
