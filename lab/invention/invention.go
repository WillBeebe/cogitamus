// Package invention constructs two-step balance experiments. Its only input
// before the first weighing is a public inventory and a unanimous report.
package invention

import (
	"errors"
	"math/bits"
	"slices"
)

type Kit struct {
	Tare   [4]int `json:"tare"`
	Weight int    `json:"weight"`
	Claim  int    `json:"claim"`
}

// Action gives the positions of A, B, C, D and the loose weight, in order.
// Left = +1, unused = 0, right = -1. Neither pan can be empty.
type Action [5]int

type Tree struct {
	First Action    `json:"first"`
	Next  [2]Action `json:"next"`  // indexed by the first observed bit
	Score int       `json:"score"` // ideal correct identifications out of 12
}

type Verdict struct {
	Counts [3][4]int `json:"counts"`
	Pick   int       `json:"pick"` // -1 when neither the bias nor key explains both observations
}

var errInvalid = errors.New("invalid inventory, placement or reading")

func (k Kit) valid() bool {
	for _, t := range k.Tare {
		if t < 1 || t > 100 {
			return false
		}
	}
	return k.Weight >= 1 && k.Weight <= 100 && k.Claim >= 0 && k.Claim < 4
}

func Valid(a Action) bool {
	net, n := 0, 0
	for i, x := range a {
		if x < -1 || x > 1 {
			return false
		}
		if i < 4 && x != 0 {
			net += x
			n++
		}
	}
	return net == 0 && n > 0
}

// Three neighboring bits per parcel encode the possible constant offsets
// -2, 0, +2. Intersecting masks preserves the SAME offset on both uses.
type worlds uint16

const all worlds = (1 << 12) - 1

func (w worlds) counts() (n [4]int) {
	for i := range n {
		n[i] = bits.OnesCount16(uint16(w>>(3*i)) & 7)
	}
	return
}

func (w worlds) split(left worlds) [2]worlds {
	return [2]worlds{w &^ left, w & left}
}

func predictsLeft(k Kit, a Action) worlds {
	base := a[4] * k.Weight
	for j, t := range k.Tare {
		base += a[j] * t
	}
	var mask worlds
	for key := range k.Tare {
		for j, bias := range []int{-2, 0, 2} {
			if base+6*a[key]+bias > 0 {
				mask |= 1 << (3*key + j)
			}
		}
	}
	return mask
}

type placement struct {
	action Action
	left   worlds
}

func generate(k Kit, bare bool) []placement {
	var choices []placement
	for code := 0; code < 243; code++ {
		var a Action
		digits := code
		for j := range a {
			a[j] = digits%3 - 1
			digits /= 3
		}
		if !Valid(a) || bare && a[4] != 0 {
			continue
		}
		choices = append(choices, placement{a, predictsLeft(k, a)})
	}
	return choices
}

// The best choice at a leaf is the parcel supported by the most surviving
// worlds. Secondary scores prefer more uniquely identified worlds, then
// fewer pairs of worlds with different keys but identical observations.
type merit struct{ correct, unique, collisions int }

func leaf(w worlds) merit {
	n := w.counts()
	m := merit{correct: slices.Max(n[:])}
	total := 0
	for _, x := range n {
		m.collisions += total * x
		total += x
	}
	if m.correct == total {
		m.unique = total
	}
	return m
}

func (m merit) add(b merit) merit {
	return merit{m.correct + b.correct, m.unique + b.unique, m.collisions + b.collisions}
}

func (m merit) better(b merit) bool {
	if m.correct != b.correct {
		return m.correct > b.correct
	}
	if m.unique != b.unique {
		return m.unique > b.unique
	}
	return m.collisions < b.collisions
}

func finish(w worlds, second placement) merit {
	leaves := w.split(second.left)
	return leaf(leaves[0]).add(leaf(leaves[1]))
}

// Design enumerates arrangements, not queries about hidden answers.
// With the first placement fixed, the two branches are disjoint and their
// objectives add, so optimizing each independently gives the best tree.
// The static control must use the same second placement on both branches.
func Design(k Kit, mode string) (Tree, error) {
	if !k.valid() {
		return Tree{}, errInvalid
	}
	switch mode {
	case "textbook":
		t := Tree{First: Action{1, 1, -1, -1, 0}}
		for i, w := range all.split(predictsLeft(k, t.First)) {
			t.Next[i] = Action{1, -1, 1, -1, 0}
			t.Score += finish(w, placement{t.Next[i], predictsLeft(k, t.Next[i])}).correct
		}
		return t, nil
	case "adaptive", "static", "bare":
	default:
		return Tree{}, errInvalid
	}
	choices := generate(k, mode == "bare")
	best := merit{correct: -1}
	var tree Tree
	for _, first := range choices {
		rows := all.split(first.left)
		var next [2]Action
		scores := [2]merit{{correct: -1}, {correct: -1}}
		for _, second := range choices {
			if second.action == first.action {
				continue
			}
			a, b := finish(rows[0], second), finish(rows[1], second)
			if mode == "static" {
				if a.add(b).better(scores[0].add(scores[1])) {
					scores = [2]merit{a, b}
					next = [2]Action{second.action, second.action}
				}
				continue
			}
			for j, s := range [2]merit{a, b} {
				if s.better(scores[j]) {
					scores[j], next[j] = s, second.action
				}
			}
		}
		if m := scores[0].add(scores[1]); m.better(best) {
			best = m
			tree = Tree{First: first.action, Next: next, Score: m.correct}
		}
	}
	return tree, nil
}

// Evaluate sees the two signed bits only. It uses the reported parcel
// solely to break a tie between equally well supported hypotheses.
func Evaluate(k Kit, t Tree, readings [2]int) (Verdict, error) {
	if !k.valid() || !Valid(t.First) {
		return Verdict{}, errInvalid
	}
	for i, x := range readings {
		if x < 0 || x > 1 || !Valid(t.Next[i]) || t.Next[i] == t.First {
			return Verdict{}, errInvalid
		}
	}
	v := Verdict{Pick: -1}
	w := all
	v.Counts[0] = w.counts()
	for i, a := range [2]Action{t.First, t.Next[readings[0]]} {
		w = w.split(predictsLeft(k, a))[readings[i]]
		v.Counts[i+1] = w.counts()
	}
	if w != 0 {
		n := v.Counts[2]
		v.Pick = slices.Index(n[:], slices.Max(n[:]))
		if n[k.Claim] == n[v.Pick] {
			v.Pick = k.Claim
		}
	}
	return v, nil
}
