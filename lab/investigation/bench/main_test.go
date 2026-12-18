package main

import (
	"math/rand/v2"
	"testing"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

func generator() *rand.Rand { return rand.New(rand.NewPCG(90010, 1)) }

func TestMatchedInterventions(t *testing.T) {
	conditions := []string{"mixed", "ambiguous", "correlated", "degraded"}
	var r [4]*rand.Rand
	for i := range r {
		r[i] = generator()
	}
	for range 128 {
		w := draw(r[0], conditions[0])
		for i, name := range conditions {
			other := w
			if i > 0 {
				other = draw(r[i], name)
			}
			b := other.public
			if b.original != w.public.original || b.rival != w.public.rival || other.truth != w.truth {
				t.Fatal("unmatched initial claims", name)
			}
			seen := map[int]int{}
			for j, row := range b.tests {
				base := w.public.tests[j]
				if name == "ambiguous" {
					if row.Yes[b.original] != row.Yes[b.rival] {
						t.Fatal("reported alternatives differ")
					}
					base.Yes = row.Yes
				}
				if base != row || (other.answers[j] < 0) != (w.answers[j] < 0) {
					t.Fatal("intervention changed an unrelated variable", name)
				}
				if k, ok := seen[row.Origin]; ok && (row != b.tests[k] || other.answers[k] != other.answers[j]) {
					t.Fatal("copies must be exact")
				}
				seen[row.Origin] = j
				if name == "correlated" && other.answers[j] >= 0 && row.Yes[other.truth] != (other.answers[j] == 1) {
					for k, s := range b.tests {
						sameSplit := row.Yes == s.Yes || (row.Yes[0] != s.Yes[0] && row.Yes[1] != s.Yes[1] && row.Yes[2] != s.Yes[2])
						if sameSplit && other.answers[k] >= 0 && s.Accuracy <= row.Accuracy && s.Yes[other.truth] == (other.answers[k] == 1) {
							t.Fatal("shared disturbance changed rank within split")
						}
					}
				}
			}
			if len(seen) != probes+1 {
				t.Fatal("wrong origin count")
			}
		}
	}
}

func TestNoTruthOrUnaskedReadings(t *testing.T) {
	r := generator()
	for range 100 {
		w := draw(r, "mixed")
		for _, id := range append(append([]string{}, policies...), "active_fixed", "static_fixed") {
			// The replay has the wrong label and invalid values at every
			// unpurchased index. The test must end at the same decision.
			replay := w
			replay.truth = (w.truth + 1) % 3
			for i := range replay.answers {
				replay.answers[i] = -2
			}
			calls := 0
			seen := map[int]bool{}
			d := investigate(w.public, func(i int) int {
				origin := w.public.tests[i].Origin
				if seen[origin] && id != q.Blind {
					t.Fatal("counted an alias", id)
				}
				seen[origin] = true
				calls++
				replay.answers[i] = w.answers[i]
				return w.answers[i]
			}, id, budget)
			got := investigate(replay.public, func(i int) int { return replay.answers[i] }, id, budget)
			if got != d || calls != d.spent || calls > budget {
				t.Fatal(id, d, got, calls)
			}
		}
		a := draw(r, "ambiguous")
		d := investigate(a.public, func(i int) int { return a.answers[i] }, q.Active, budget)
		if d.pick == a.public.original || d.pick == a.public.rival {
			t.Fatal("resolved indistinguishable pair")
		}
	}
}

func TestAdaptiveChoiceIsEvidenceDependent(t *testing.T) {
	r := generator()
	changes := 0
	for range 64 {
		w := draw(r, "mixed")
		run := func(id string, answer int) decision {
			return investigate(w.public, func(i int) int { return answer }, id, budget)
		}
		a, b := run("active_fixed", 1), run("active_fixed", 0)
		c, d := run("static_fixed", 1), run("static_fixed", 0)
		if a.spent != budget || b.spent != budget || c.spent != budget || d.spent != budget ||
			a.queries[0] != b.queries[0] || a.queries[0] != c.queries[0] || c.queries != d.queries {
			t.Fatal("invalid forced-spend control")
		}
		if a.queries[1] != b.queries[1] {
			changes++
		}
	}
	if changes == 0 {
		t.Fatal("no second choice changed with the first reply")
	}
}

func TestScoreHoldsAndFalseEdits(t *testing.T) {
	var s scores
	for _, row := range [][2]int{{0, -1}, {1, -1}, {0, 0}, {1, 1}, {0, 1}, {2, 1}} {
		s.record(0, 0, row[0], decision{pick: row[1]})
	}
	if s.correct != 3 || s.rescues != 1 || s.falseEdits != 2 || s.harms != 1 || s.retained != 1 ||
		s.deferred != 2 || s.unresolvedWrong != 1 || s.report()["precision"] != .333333 {
		t.Fatal("incorrect treatment of deferral or wrong-to-wrong edit")
	}
}
