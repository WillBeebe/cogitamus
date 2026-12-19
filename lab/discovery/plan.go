package discovery

import (
	"math/bits"
	"slices"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

// Only the public placement grammar is shared with the older planner.
func Actions() []inv.Action {
	choices := make([]inv.Action, 0, 54)
	for code := 0; code < 243; code++ {
		digits := code
		var a inv.Action
		for i := range a {
			a[i] = digits%3 - 1
			digits /= 3
		}
		if inv.Valid(a) {
			choices = append(choices, a)
		}
	}
	return choices
}

// Scorer supplies a signed prediction without revealing the instrument.
// A score greater than zero predicts bit one.
type Scorer interface {
	Score([5]int, inv.Action) int
}

// Predict evaluates the four candidate gross inventories, each with the
// known 6 g addition in one place. No actual reading is requested here.
func Predict(k inv.Kit, m Scorer, a inv.Action) (scores [4]int) {
	mass := [5]int{4: k.Weight}
	copy(mass[:], k.Tare[:])
	for i := range scores {
		mass[i] += 6
		scores[i] = m.Score(mass, a)
		mass[i] -= 6
	}
	return
}

type merit struct{ leaves, margin int }

func (s merit) better(t merit) bool {
	return s.leaves > t.leaves || s.leaves == t.leaves && s.margin > t.margin
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// For a fixed first test, each second test affects only its own branch.
// Count distinct predicted transcripts (one possible correct pick per
// occupied leaf under a uniform prior). Break ties by the sum of each
// key's smaller absolute margin along its predicted path. This heuristic
// favors readings away from the threshold. It is not a probability.
func Design(k inv.Kit, m Scorer) inv.Tree {
	actions := Actions()
	scores := make([][4]int, len(actions))
	for i, a := range actions {
		scores[i] = Predict(k, m, a)
	}
	var tree inv.Tree
	var best merit
	for i, first := range scores {
		branch := [2]merit{{leaves: -1}, {leaves: -1}}
		var next [2]inv.Action
		for j, second := range scores {
			if i == j {
				continue
			}
			var mask, margin [2]int
			for key, u := range first {
				b := 0
				if u > 0 {
					b = 1
				}
				if second[key] > 0 {
					mask[b] |= 2
				} else {
					mask[b] |= 1
				}
				margin[b] += min(abs(u), abs(second[key]))
			}
			for b := range branch {
				s := merit{bits.OnesCount(uint(mask[b])), margin[b]}
				if s.better(branch[b]) {
					branch[b], next[b] = s, actions[j]
				}
			}
		}
		total := merit{branch[0].leaves + branch[1].leaves, branch[0].margin + branch[1].margin}
		if total.better(best) {
			best = total
			tree = inv.Tree{First: actions[i], Next: next, Score: best.leaves}
		}
	}
	return tree
}

// Evaluate uses the same frozen model for both cuts. With no consistent
// candidate, abstain. The public claim can only break a tie.
func Evaluate(k inv.Kit, m Scorer, t inv.Tree, readings [2]int) inv.Verdict {
	v := inv.Verdict{Pick: -1}
	v.Counts[0] = [4]int{1, 1, 1, 1}
	a := t.First
	for i, bit := range readings {
		if bit < 0 || bit > 1 || !inv.Valid(a) || i == 1 && a == t.First {
			return inv.Verdict{Pick: -1}
		}
		scores := Predict(k, m, a)
		for j, s := range scores {
			if (s > 0) == (bit == 1) {
				v.Counts[i+1][j] = v.Counts[i][j]
			}
		}
		a = t.Next[bit]
	}
	n := v.Counts[2]
	v.Pick = slices.Index(n[:], 1)
	if k.Claim >= 0 && k.Claim < 4 && n[k.Claim] == 1 {
		v.Pick = k.Claim
	}
	return v
}
