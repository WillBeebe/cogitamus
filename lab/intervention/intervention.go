// Package intervention asks which change to an instrument produces a
// reproducible reversal. Its input contains no target labels or case data.
package intervention

import (
	"errors"

	judge "github.com/WillBeebe/cogitamus/review"
)

const (
	Count    = 8
	Knobs    = 4
	ScreenN  = 24
	ConfirmN = 64
	quorum   = 6
)

type Row [Count]int

// Each row of exposures belongs to the same unchanged, anonymous target.
// Screen uses two default views and level A of each of four controls.
// Confirmation uses fresh targets, two default views and levels A and B
// of just the proposed control.
type Screen [ScreenN][2 + Knobs]Row
type Confirmation [ConfirmN][4]Row

type Verdict struct {
	Stable     int  `json:"stable"`
	Reversals  int  `json:"reversals"`
	Replicated int  `json:"replicated"`
	Exposed    bool `json:"exposed"`
}

func vote(r Row) (int, error) {
	ones := 0
	for _, b := range r {
		if b != 0 && b != 1 {
			return 0, errors.New("expected binary readings")
		}
		ones += b
	}
	switch {
	case ones >= quorum:
		return 1, nil
	case Count-ones >= quorum:
		return -1, nil
	default:
		return 0, nil
	}
}

// Scores counts strong reversals relative to two agreeing default views.
// An inconclusive vote is neither confirmation nor a reversal.
func Scores(s Screen) ([Knobs]int, error) {
	var scores [Knobs]int
	for _, views := range s {
		var v [2 + Knobs]int
		for j, view := range views {
			x, err := vote(view)
			if err != nil {
				return [Knobs]int{}, err
			}
			v[j] = x
		}
		if v[0] != 0 && v[0] == v[1] {
			for j, x := range v[2:] {
				if x == -v[0] {
					scores[j]++
				}
			}
		}
	}
	return scores, nil
}

// Choose returns a one-based control. Spend the validation budget on the
// earliest tied control even when no screening reversal was observed.
func Choose(s Screen) (int, error) {
	scores, err := Scores(s)
	if err != nil {
		return 0, err
	}
	best := 0
	for j, x := range scores {
		if x > scores[best] {
			best = j
		}
	}
	return best + 1, nil
}

// Verify detects dependence on a setting, not which setting is correct.
// A persistent distortion affecting both substitutes can pass this test.
func Verify(c Confirmation) (Verdict, error) {
	var d Verdict
	for _, views := range c {
		var v [4]int
		for j, view := range views {
			x, err := vote(view)
			if err != nil {
				return Verdict{}, err
			}
			v[j] = x
		}
		if v[0] == 0 || v[0] != v[1] {
			continue
		}
		d.Stable++
		if v[2] == -v[0] {
			d.Reversals++
			if v[3] == v[2] {
				d.Replicated++
			}
		}
	}
	d.Exposed = judge.Exposed(d.Reversals, d.Replicated)
	return d, nil
}
