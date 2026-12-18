package main

import (
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	c "github.com/WillBeebe/cogitamus/lab/curiosity"
)

func TestRandomizedWorlds(t *testing.T) {
	used := map[string]bool{}
	for _, v := range []vocabulary{training, holdout} {
		for _, word := range strings.Fields(v.actors + " " + v.items + " " + v.names) {
			if used[word] {
				t.Fatal("overlapping vocabulary", word)
			}
			used[word] = true
		}
		g := newGenerator(v, 1, 0)
		var balance int
		orders := map[[plans]string]bool{}
		permutations := map[[plans]int]bool{}
		// Count layouts in role order, so simply moving each role with
		// its candidate list fails even when all positions are visited.
		for i := range 1024 {
			w := g.next()
			if w.profile == "cedar" {
				balance++
			} else {
				balance--
			}
			if i%2 == 1 && balance != 0 {
				t.Fatal("unbalanced profiles")
			}
			var order [plans]string
			var counts [plans]int
			for j, o := range w.options {
				order[j] = o.Role
				counts[slices.Index(roles[:], o.Role)] = len(o.Names)
			}
			orders[order], permutations[counts] = true, true
			slices.Sort(counts[:])
			if counts != v.counts {
				t.Fatal("unexpected layout", counts)
			}
		}
		want := 24
		if v == training {
			want = 12
		}
		if len(orders) != 24 || len(permutations) != want {
			t.Fatal("missing permutations")
		}
	}
}

func TestOnlySelectedFeedbackTrains(t *testing.T) {
	g := newGenerator(training, 2, 0)
	left, right := stream(2, 3), stream(2, 3)
	var original, altered, logged models
	for range 1024 {
		w := g.next()
		choice := original.train(&w, usual, left)
		success := w.answer(choice, usual) != ""
		role := w.options[choice].Role
		logged.personal.Observe(w.profile, role, success)
		logged.pooled.Observe("all", role, success)

		// Change all target identities and invert every unobserved answer.
		for i, o := range w.options {
			w.target[i] = (w.target[i] + 1) % len(o.Names)
			if i != choice {
				if w.answer(i, usual) == "" {
					w.draw[i] = 0
				} else {
					w.draw[i] = .99
				}
			}
		}
		if altered.train(&w, usual, right) != choice {
			t.Fatal("hidden outcomes changed the question")
		}
	}
	if !reflect.DeepEqual(original, logged) || !reflect.DeepEqual(altered, logged) {
		t.Fatal("training differs from the one-answer log")
	}
}

func TestBudgetsAndHiddenLabels(t *testing.T) {
	g := newGenerator(holdout, 3, 4)
	var m models
	for range 64 {
		w := g.next()
		changed := w
		for i, o := range w.options {
			changed.target[i] = (w.target[i] + 1) % len(o.Names)
			changed.draw[i] = 1 - w.draw[i]
		}
		one := m.policies(usual, stream(3, 7))
		two := m.policies(usual, stream(3, 7))
		for name, pick := range one {
			short, long := w.ask(pick, 1), changed.ask(two[name], 2)
			if name == "zero" {
				if len(short)+len(long) != 0 {
					t.Fatal("zero policy asked a question")
				}
				continue
			}
			if len(short) != 1 || len(long) != 2 || short[0] != long[0] || long[0] == long[1] {
				t.Fatal(name, short, long)
			}
			if name == "cold" && (len(w.options[long[0]].Names) != 8 || len(w.options[long[1]].Names) != 6) {
				t.Fatal("cold failed to prioritize largest lists")
			}
		}
	}
}

func TestProfileSwap(t *testing.T) {
	var w world
	var m models
	for i, r := range roles {
		w.options[i] = c.Option{Role: r, Names: []string{"a", "b"}}
		m.personal.Observe("cedar", r, i == 0)
		m.personal.Observe("birch", r, i == 3)
	}
	p := m.policies(usual, stream(1, 7))
	flipped := m.policies(reversal, stream(1, 7))
	for profile, want := range map[string]int{"cedar": 0, "birch": 3} {
		w.profile = profile
		if w.ask(p["learned"], 1)[0] != want || w.ask(p["reversed"], 1)[0] != 3-want ||
			w.ask(p["oracle"], 1)[0] != want || w.ask(flipped["oracle"], 1)[0] != 3-want {
			t.Fatal("incorrect profile mapping", profile)
		}
	}
}

func TestScoringAndFreeze(t *testing.T) {
	g := newGenerator(holdout, 4, 4)
	w := g.next()
	var m models
	order := w.ask(m.policies(usual, stream(4, 7))["cold"], 2)
	w.draw[order[0]], w.draw[order[1]] = .99, 0
	result := w.score(order, usual)
	if result[0] != (score{0, 0, .28125}) || result[1][resolved] != 1 ||
		math.Abs(result[1][bits]-math.Log2(6)) > 1e-12 ||
		math.Abs(result[1][accuracy]-(.28125+5./24)) > 1e-12 {
		t.Fatal("unexpected scores", result)
	}
	m.personal.Observe("cedar", "brother", true)
	first := evaluate(m, 4, usual)
	if !reflect.DeepEqual(first, evaluate(m, 4, usual)) ||
		!reflect.DeepEqual(m.personal.Counts, map[string]map[string]c.Count{"cedar": {"brother": {Hits: 1, Asks: 1}}}) {
		t.Fatal("evaluation not frozen and reproducible")
	}
}
