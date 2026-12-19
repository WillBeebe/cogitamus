package structure_test

import (
	"bytes"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/cogitamus/lab/structure/learn"
	"github.com/WillBeebe/cogitamus/lab/structure/scorefile"
)

func TestWholeGrammar(t *testing.T) {
	seen := map[s.Gate]bool{}
	for _, g := range learn.Gates() {
		if seen[g] || !g.Valid() {
			t.Fatal("duplicate or invalid expression", g)
		}
		seen[g] = true
		m := s.Model{Gate: g, Weights: d.Model{-30000, 30000, 0, 1, -1, -10, 89, 7, -20, 201, -2}}
		tokens, err := m.Tokens()
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]int{"none": 15, "one": 17, "and": 21, "xor": 21}[g.Op]
		if len(tokens) != want {
			t.Fatal(g, tokens)
		}
		var wav bytes.Buffer
		if err := scorefile.Write(&wav, m); err != nil {
			t.Fatal(err)
		}
		got, err := scorefile.Read(&wav)
		if err != nil || got != m {
			t.Fatal(err, got)
		}
		for i := range tokens {
			if _, err := s.Decode(tokens[:i]); err == nil {
				t.Fatal("accepted prefix", tokens[:i])
			}
		}
	}
	if len(seen) != 242 {
		t.Fatal("unexpected grammar size", len(seen))
	}
}

func TestInterpreter(t *testing.T) {
	g := s.Gate{Op: "xor", A: s.Atom{Slot: 1, Min: 16}, B: s.Atom{Slot: 3, Min: 12}}
	m := s.Model{Gate: g}
	tks, err := m.Tokens()
	if err != nil || !slices.Equal(tks[:10], []uint16{524, 1, 2, 2, 17, 2, 4, 13, 4, 5}) {
		t.Fatal(tks, err)
	}
	// A zero comparator predicts 0. The gate alone must flip zero to 1.
	for _, a := range d.Actions() {
		for _, b := range []int{15, 16, 17} {
			for _, q := range []int{11, 12, 13} {
				mass := [5]int{10, b, 10, q, 3}
				left, right := a[1] != 0 && b >= 16, a[3] != 0 && q >= 12
				for op, expected := range map[string]bool{"and": left && right, "xor": left != right} {
					m.Gate.Op = op
					if (m.Score(mass, a) > 0) != expected {
						t.Fatal(op, a, mass)
					}
				}
			}
		}
	}
	for i, bad := range map[int]uint16{0: 514, 1: 2, 2: 999, 3: 0, 4: 18, 5: 1, 6: 1, 7: 20, 8: 5, 9: 2, 10: 0, 20: 60002} {
		b := slices.Clone(tks)
		b[i] = bad
		if _, err := s.Decode(b); err == nil {
			t.Fatal("accepted", b)
		}
	}
	if _, err := s.Decode(append(tks, 1)); err == nil {
		t.Fatal("trailing token accepted")
	}
	for _, g := range []s.Gate{{Op: "call"}, {Op: "one", A: s.Atom{Slot: 4, Min: 12}}, {Op: "xor", A: s.Atom{Slot: 2}, B: s.Atom{Slot: 2}}} {
		if _, err := (s.Model{Gate: g}).Tokens(); err == nil {
			t.Fatal("encoded invalid predicate", g)
		}
	}
}

func TestNonlinearDecision(t *testing.T) {
	// At these four corners no single linear threshold can label both
	// off-diagonal points positive and both diagonal points negative.
	m := s.Model{Gate: s.Gate{Op: "xor", A: s.Atom{Slot: 1, Min: 16}, B: s.Atom{Slot: 3, Min: 12}}, Weights: d.Model{10: -1}}
	a := inv.Action{-1, 1, 1, -1, 0}
	for i, b := range []int{13, 19} {
		for j, q := range []int{10, 16} {
			if (m.Score([5]int{10, b, 10, q, 5}, a) > 0) != (i != j) {
				t.Fatal(b, q)
			}
		}
	}
}
