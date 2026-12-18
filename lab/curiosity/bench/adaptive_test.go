package main

import (
	"reflect"
	"slices"
	"testing"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

func TestWitnessSchedules(t *testing.T) {
	delays := map[int]bool{}
	for seed := uint64(1); seed <= 8; seed++ {
		trial := newWitnessTrial(seed)
		if (trial.profile == "cedar") != (seed%2 == 1) || trial.before < 128 || trial.before > 256 ||
			len(trial.turns) != trial.before+256 || len(trial.history) != 512 {
			t.Fatal("invalid stream", seed)
		}
		delays[trial.before] = true
		for i := range trial.turns {
			w := &trial.turns[i]
			if w.profile != trial.profile {
				t.Fatal("witness changed")
			}
			stable := replies(w, schedules["stable"][w.profile])
			swap := replies(w, schedules["swap"][w.profile])
			silent := replies(w, schedules["silent_improvement"][w.profile])
			for j, o := range w.options {
				if stable[j] != w.answer(j, usual) || swap[j] != w.answer(j, reversal) {
					t.Fatal("schedule changed underlying replies", seed, i)
				}
				if silent[j] != stable[j] && (usual.probability(w.profile, o.Role) != .1 || silent[j] == "") {
					t.Fatal("silent improvement changed an unrelated reply")
				}
			}
		}
		r := schedules["permutation"][trial.profile]
		if r == rates[trial.profile] || r == rates[swap(trial.profile)] {
			t.Fatal("degenerate permutation")
		}
		slices.Sort(r[:])
		if r != ([plans]float64{.1, .34, .66, .9}) {
			t.Fatal("not a permutation")
		}
	}
	if len(delays) < 2 {
		t.Fatal("constant switch cue")
	}
}

type trialSpy struct {
	choices, updates int
	last             observation
}

func (s *trialSpy) Choose(_ []c.Option) (int, bool) {
	s.choices++
	return 2, true
}

func (s *trialSpy) Observe(role string, hit bool) bool {
	s.updates++
	s.last = observation{role, hit}
	return false
}

func TestNoUnchosenFeedback(t *testing.T) {
	g := newGenerator(holdout, 1, 8)
	w := g.next()
	var a, b trialSpy
	var left, right streamResult
	var original, changed [plans]string
	for i, o := range w.options {
		if i != 2 {
			changed[i] = o.Names[0]
		}
	}
	left.turn(&a, w.prompt, original, 1)
	right.turn(&b, w.prompt, changed, 1)
	if a != b || left != right || a.choices != 1 || a.updates != 1 || a.last != (observation{w.options[2].Role, false}) ||
		left.probes != 1 || left.reward != (phases{}) {
		t.Fatal("unchosen labels or extra questions affected paid probe", a, b, left, right)
	}
	changed[2] = w.options[2].Names[1]
	right.turn(&b, w.prompt, changed, 1)
	if !b.last.hit || b.updates != 2 || right.reward[first32] != c.Bits(w.options[2])/32 {
		t.Fatal("chosen answer missing from feedback")
	}
}

func TestPairedStreams(t *testing.T) {
	trial := newWitnessTrial(5)
	stable := trial.evaluate(rates[trial.profile])
	changed := trial.evaluate(rates[swap(trial.profile)])
	if len(stable) != 6 || !reflect.DeepEqual(trial, newWitnessTrial(5)) ||
		!reflect.DeepEqual(stable, trial.evaluate(rates[trial.profile])) {
		t.Fatal("a run changed the starting model, worlds or subsequent policies")
	}
	for name, x := range stable {
		y := changed[name]
		if x.turns != len(trial.turns) || x.turns != y.turns || x.reward[pre] != y.reward[pre] || x.preAlarms != y.preAlarms {
			t.Fatal("unequal budget or pre-switch leakage", name)
		}
		if name != "adaptive" && (x.probes != 0 || y.probes != 0) {
			t.Fatal("unexpected probes", name)
		}
	}
}

func TestRollingWindowAndIsolation(t *testing.T) {
	trial := newWitnessTrial(1)
	players := trial.listeners()
	rolling := players["rolling"].(*baseline)
	for range 64 {
		rolling.Observe("cousin", true)
		players["cumulative"].Observe("brother", false)
	}
	for _, role := range roles {
		var want c.Count
		if role == "cousin" {
			want = c.Count{Hits: 64, Asks: 64}
		}
		if rolling.model.Counts[trial.profile][role] != want {
			t.Fatal("rolling did not evict old reports", role)
		}
	}
	if !reflect.DeepEqual(trial.prior, players["frozen"].(*baseline).model) ||
		!reflect.DeepEqual(trial.prior, newWitnessTrial(1).prior) {
		t.Fatal("shared mutable prior")
	}
}

func TestConditionalDetection(t *testing.T) {
	var runs streamRuns
	for i := range runs {
		runs[i] = map[string]*streamResult{"adaptive": {turns: 400}}
	}
	if runs.diagnostics("adaptive", false)["median_lag"] != nil {
		t.Fatal("invented detection")
	}
	for i, lag := range []int{1, 64, 65, 256} {
		s := runs[i]["adaptive"]
		s.lag, s.alarms = lag, 1
	}
	d := runs.diagnostics("adaptive", false)
	if d["median_lag"] != 64.5 || d["within_64"] != float64(2)/streamSeeds || d["within_256"] != float64(4)/streamSeeds {
		t.Fatal("incorrect detection denominator or median", d)
	}
	if _, ok := runs.diagnostics("adaptive", true)["within_64"]; ok {
		t.Fatal("stable control has no switch")
	}
}
