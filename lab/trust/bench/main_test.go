package main

import (
	"testing"

	t "github.com/WillBeebe/cogitamus/lab/trust"
	"github.com/WillBeebe/cogitamus/lab/trust/trial"
)

func TestNoUnchosenOrHeldoutFeedback(tst *testing.T) {
	run := trial.New(77, "mixed", 128, 128)
	for _, policy := range policies {
		model := calibrate(run[:128], policy == t.Blind)
		saved := model
		for _, w := range run[128:] {
			plan, initial, final := predict(&model, &w, policy)
			w.Truth = (w.Truth + 1) % t.Choices
			// The two offered claims already live in Initial. Poison every
			// potential lookup except the sole purchased report.
			for i := range w.Reports {
				if i != plan.Next {
					w.Reports[i].Value = -1
				}
			}
			p, b, a := predict(&model, &w, policy)
			if p != plan || b != initial || a != final || model != saved {
				tst.Fatal("label, unasked reply or feedback leak", policy)
			}
		}
	}
}

func TestPoliciesAndBudget(tst *testing.T) {
	const n = 256
	mixed, hidden := trial.New(78, "mixed", n, n), trial.New(78, "hidden", n, n)
	trained := calibrate(mixed[:n], false)
	evaluate := func(model t.Model, cases []trial.Case, policy string) score {
		var s score
		s.evaluate(model, cases[n:], policy)
		return s
	}
	s := evaluate(trained, mixed, t.Learned)
	plain := evaluate(trained, mixed, t.NoCheck)
	if s.Checks != s.Independent || s.Checks != s.Conflicts+s.Echoes || s.Checks == 0 || s.Checks >= n ||
		plain.Checks != 0 || plain.Accuracy+s.Rescues-s.Harms != s.Accuracy {
		tst.Fatal("check or correction accounting", s, plain)
	}
	for _, p := range []string{t.Global, t.Uniform, t.RandomCheck} {
		u := evaluate(trained, mixed, p)
		if u.Checks != s.Checks || u.Independent != s.Independent {
			tst.Fatal("unmatched follow-up costs", p, u)
		}
	}
	if evaluate(trained, mixed, t.Always).Independent != n || evaluate(t.Model{}, mixed, t.Learned) != evaluate(trained, mixed, t.Uniform) {
		tst.Fatal("always or cold control failed")
	}
	blind := calibrate(mixed[:n], true)
	b, c := evaluate(blind, mixed, t.Blind), evaluate(blind, hidden, t.Blind)
	b.Echoes = 0 // disclosure is a diagnostic only for this policy
	if b != c || c.Checks == c.Independent {
		tst.Fatal("blind control used provenance or miscounted copies", b, c)
	}
}

func TestPairedDifferencesAndTies(tst *testing.T) {
	var a, b accuracies
	for i := range a {
		a[i] = float64(i) / 256
		b[i] = a[i] + 0.25
	}
	if a.minus(b) != (interval{-.25, -.25, -.25}) || topMatch(t.Model{}, trial.Best(42)) != 1.0/t.Sources {
		tst.Fatal("lost pairing or counted ties unfairly")
	}
}
