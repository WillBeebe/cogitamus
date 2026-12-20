package compiler

import "github.com/WillBeebe/cogitamus/lab/compiler/internal/policy"

// Question pairs a known anchor and an unknown operator in one expression.
type Question struct {
	Anchor       string `json:"anchor"`
	Level        int    `json:"anchor_level"`
	UnknownFirst bool   `json:"unknown_first"`
}

type Reading struct {
	Question
	Right bool `json:"right_grouped"`
}

type Proposal struct {
	// Level zero represents abstention, never an operator to install.
	Level    int       `json:"level"`
	Readings []Reading `json:"readings,omitempty"`
}

type Predictor func(left, right int) bool

func (q Question) predicts(p Predictor, level int) bool {
	if q.UnknownFirst {
		return p(level, q.Level)
	}
	return p(q.Level, level)
}

// Infer can acquire one bit per question and can only suggest levels 1–6.
// The teacher owns the hidden spelling and withholds all unasked answers.
// Balanced chooses the largest worst-case elimination. The sequential
// control uses the first question whose predicted answers differ.
func Infer(p Predictor, anchors []Question, budget uint64, balanced bool, ask func(Question) bool) Proposal {
	var out Proposal
	levels := []int{1, 2, 3, 4, 5, 6}
	for {
		var best Question
		split := 0
		for _, q := range anchors {
			yes := 0
			for _, level := range levels {
				if q.predicts(p, level) {
					yes++
				}
			}
			if gain := min(yes, len(levels)-yes); gain > split {
				best, split = q, gain
				if !balanced {
					break
				}
			}
		}
		step, err := policy.NextStep(uint64(len(levels)), uint64(len(out.Readings)), budget, split > 0)
		if err != nil {
			return out
		}
		switch step {
		case policy.StepPropose:
			out.Level = levels[0]
			return out
		case policy.StepAsk:
			answer := ask(best)
			out.Readings = append(out.Readings, Reading{best, answer})
			kept := levels[:0]
			for _, level := range levels {
				if best.predicts(p, level) == answer {
					kept = append(kept, level)
				}
			}
			levels = kept
		default:
			return out
		}
	}
}
