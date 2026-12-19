// Package structure interprets a small Fari expression and a learned
// comparator. The interpreter needs no training routine or sensor settings.
package structure

import (
	"errors"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

// An Atom tests a placed object. Min zero tests presence alone.
type Atom struct {
	Slot int `json:"slot"`
	Min  int `json:"min"`
}

func (x Atom) Valid() bool {
	return x.Slot >= 0 && x.Slot <= 4 && (x.Min == 0 || x.Slot < 4 && (x.Min == 12 || x.Min == 16 || x.Min == 20))
}

func (x Atom) Active(mass [5]int, placement inv.Action) bool {
	return placement[x.Slot] != 0 && mass[x.Slot] >= x.Min
}

// Gate is a predicate over the hypothetical load. A second test can use a
// different predicate value even when the hidden key stays put.
type Gate struct {
	Op string `json:"op"`
	A  Atom   `json:"a"`
	B  Atom   `json:"b"`
}

func (g Gate) Valid() bool {
	switch g.Op {
	case "none":
		return g.A == (Atom{}) && g.B == (Atom{})
	case "one":
		return g.A.Valid() && g.B == (Atom{})
	case "and", "xor":
		return g.A.Valid() && g.B.Valid() && g.A.Slot < g.B.Slot
	}
	return false
}

func (g Gate) Active(mass [5]int, placement inv.Action) bool {
	switch g.Op {
	case "none":
		return false
	case "one":
		return g.A.Active(mass, placement)
	case "and":
		return g.A.Active(mass, placement) && g.B.Active(mass, placement)
	case "xor":
		return g.A.Active(mass, placement) != g.B.Active(mass, placement)
	}
	panic("invalid gate")
}

type Model struct {
	Gate    Gate    `json:"gate"`
	Weights d.Model `json:"weights"`
}

func (m Model) Score(mass [5]int, a inv.Action) int {
	v := m.Weights.Score(mass, a)
	// Integers put the boundary between 0 and 1. Plain negation would
	// leave zero predicting the original bit.
	if m.Gate.Active(mass, a) {
		return 1 - v
	}
	return v
}

const (
	Opcode  = 524
	version = 1
	off     = 1
	test    = 2
	both    = 3
	either  = 4
	end     = 5
)

var errProgram = errors.New("invalid Fari instrument program")

// Tokens includes the reply opcode, dialect version, postfix expression,
// end marker and all eleven weights. No external sensor identifier is needed.
func (m Model) Tokens() ([]uint16, error) {
	if !m.Gate.Valid() {
		return nil, errProgram
	}
	ws, err := m.Weights.Tokens()
	if err != nil {
		return nil, err
	}
	t := []uint16{Opcode, version}
	emit := func(a Atom) { t = append(t, test, uint16(a.Slot+1), uint16(a.Min+1)) }
	switch m.Gate.Op {
	case "none":
		t = append(t, off)
	case "one":
		emit(m.Gate.A)
	case "and", "xor":
		emit(m.Gate.A)
		emit(m.Gate.B)
		if m.Gate.Op == "and" {
			t = append(t, both)
		} else {
			t = append(t, either)
		}
	}
	return append(append(t, end), ws...), nil
}

// Decode accepts only canonical, bounded expressions. Position tests are
// data, never host-language instructions. No jumps or recursive evaluation.
func Decode(t []uint16) (Model, error) {
	const n = len(d.Model{})
	if len(t) < n+4 || t[0] != Opcode || t[1] != version || t[len(t)-n-1] != end {
		return Model{}, errProgram
	}
	p := t[2 : len(t)-n-1]
	atom := func(x []uint16) Atom { return Atom{int(x[1]) - 1, int(x[2]) - 1} }
	var g Gate
	switch {
	case slices.Equal(p, []uint16{off}):
		g.Op = "none"
	case len(p) == 3 && p[0] == test:
		g.Op, g.A = "one", atom(p)
	case len(p) == 7 && p[0] == test && p[3] == test && (p[6] == both || p[6] == either):
		g.Op, g.A, g.B = "and", atom(p), atom(p[3:])
		if p[6] == either {
			g.Op = "xor"
		}
	default:
		return Model{}, errProgram
	}
	if !g.Valid() {
		return Model{}, errProgram
	}
	w, err := d.Decode(t[len(t)-n:])
	if err != nil {
		return Model{}, err
	}
	return Model{g, w}, nil
}
