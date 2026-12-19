package recursive

import (
	"reflect"
	"slices"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
)

func TestNestedModel(t *testing.T) {
	// A AND (B XOR (C AND D)), all tested at 16 g.
	p := []uint16{2, 1, 17, 2, 2, 17, 2, 3, 17, 2, 4, 17, 3, 4, 3}
	m := Model{Program: p}
	tokens, err := m.Tokens()
	if err != nil || len(tokens) != 29 {
		t.Fatal(tokens, err)
	}
	got, err := Decode(tokens)
	if err != nil || !reflect.DeepEqual(got, m) {
		t.Fatal(got, err)
	}
	clear(tokens)
	a := inv.Action{1, -1, 1, -1, 0}
	for mask := range 16 {
		var mass [5]int
		for i := range 4 {
			mass[i] = 15 + ((mask >> i) & 1)
		}
		yes := (mask&1 != 0) && ((mask&2 != 0) != (mask&12 == 12))
		if got.Active(mass, a) != yes || (got.Score(mass, a) > 0) != yes {
			t.Fatalf("zero margin, mask %04b", mask)
		}
		a[0] = 0
		if got.Active(mass, a) {
			t.Fatal("counted an absent object")
		}
		a[0] = 1
	}
}

func TestWireBoundaries(t *testing.T) {
	m := Model{Program: []uint16{1}, Weights: d.Model{0: 30000, 10: -30000}}
	ok, _ := m.Tokens()
	for i := 0; i < len(ok); i++ {
		if _, err := Decode(ok[:i]); err == nil {
			t.Fatal("truncated", i)
		}
	}
	for i, v := range map[int]uint16{0: 1, 1: 1, 2: 3, 3: 9, 4: 60002, 14: 0} {
		bad := slices.Clone(ok)
		bad[i] = v
		if _, err := Decode(bad); err == nil {
			t.Fatal("bad token", i)
		}
	}
	for _, p := range [][]uint16{nil, {0}, {2, 1}, {1, 1, 3}, {2, 0, 1}, {2, 5, 13}, {2, 1, 16}, {2, 1, 1, 3}, {2, 1, 1, 2, 2, 1}, {2, 1, 1, 2, 1, 13, 4}, {2, 1, 1, 2, 2, 1, 3, 2, 3, 1, 3, 2, 4, 1, 3, 2, 5, 1, 3}} {
		m.Program = p
		if _, err := m.Tokens(); err == nil {
			t.Fatal("encoded", p)
		}
		if _, err := Decode(slices.Concat(ok[:2], p, ok[3:])); err == nil {
			t.Fatal("decoded", p)
		}
	}
	m.Program = []uint16{Off}
	m.Weights[0]++
	if _, err := m.Tokens(); err == nil {
		t.Fatal("overflow")
	}
	shallow := s.Model{Gate: s.Gate{Op: "none"}}
	a, _ := shallow.Tokens()
	if _, err := Decode(a); err == nil {
		t.Fatal("wrong version")
	}
}
