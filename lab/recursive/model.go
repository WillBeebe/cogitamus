// Package recursive executes bounded, read-once Fari predicates. It has no
// dependency on calibration data, the instrument, or the search algorithm.
package recursive

import (
	"errors"
	"slices"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	s "github.com/WillBeebe/cogitamus/lab/structure"
)

const (
	Version         = 2
	MaxAtoms        = 4 // version 2 wire limit
	Slots           = 5 // including the loose weight
	Off      uint16 = 1
	Test     uint16 = 2
	And      uint16 = 3
	Xor      uint16 = 4
	end      uint16 = 5
)

type Model struct {
	Program []uint16 `json:"program"`
	Weights d.Model  `json:"weights"`
}

func valid(p []uint16) bool {
	if len(p) == 1 {
		return p[0] == Off
	}
	if len(p) > 4*MaxAtoms-1 {
		return false
	}
	depth, count, seen := 0, 0, 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case Test:
			if i+2 >= len(p) {
				return false
			}
			a := s.Atom{Slot: int(p[i+1]) - 1, Min: int(p[i+2]) - 1}
			if !a.Valid() || seen&(1<<a.Slot) != 0 {
				return false
			}
			seen |= 1 << a.Slot
			count++
			depth++
			i += 2
		case And, Xor:
			if depth < 2 {
				return false
			}
			depth--
		default:
			return false
		}
	}
	return depth == 1 && count <= MaxAtoms
}

// Active executes a previously checked expression. The fixed stack is
// large enough even for a completely right-nested tree.
func (m Model) Active(mass [5]int, a inv.Action) bool {
	var stack [Slots]bool
	top := 0
	p := m.Program
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case Off:
			return false
		case Test:
			j := p[i+1] - 1
			stack[top] = a[j] != 0 && mass[j] >= int(p[i+2])-1
			top++
			i += 2
		case And:
			top--
			stack[top-1] = stack[top-1] && stack[top]
		case Xor:
			top--
			stack[top-1] = stack[top-1] != stack[top]
		}
	}
	return stack[0]
}

func (m Model) Score(mass [5]int, a inv.Action) int {
	v := m.Weights.Score(mass, a)
	if m.Active(mass, a) {
		return 1 - v
	}
	return v
}

var errProgram = errors.New("invalid recursive instrument program")

func (m Model) Tokens() ([]uint16, error) {
	if !valid(m.Program) {
		return nil, errProgram
	}
	w, err := m.Weights.Tokens()
	if err != nil {
		return nil, err
	}
	t := append([]uint16{s.Opcode, Version}, m.Program...)
	return append(append(t, end), w...), nil
}

func Decode(t []uint16) (Model, error) {
	stop := len(t) - len(d.Model{}) - 1
	if stop < 3 || t[0] != s.Opcode || t[1] != Version || t[stop] != end || !valid(t[2:stop]) {
		return Model{}, errProgram
	}
	w, err := d.Decode(t[stop+1:])
	if err != nil {
		return Model{}, err
	}
	return Model{Program: slices.Clone(t[2:stop]), Weights: w}, nil
}

// FromStructure embeds the earlier shallow baseline for matched controls.
func FromStructure(m s.Model) Model {
	t, err := m.Tokens()
	if err != nil {
		panic(err)
	}
	return Model{Program: t[2 : len(t)-len(d.Model{})-1], Weights: m.Weights}
}
