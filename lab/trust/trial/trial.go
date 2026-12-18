// Package trial makes paired synthetic worlds. Only the experiment driver
// sees this package. The learner receives neither outcomes nor unused replies.
package trial

import (
	"math/rand/v2"

	t "github.com/WillBeebe/cogitamus/lab/trust"
)

type Case struct {
	Topic   int                `json:"topic"`
	Truth   int                `json:"truth"`
	Origins [t.Sources]int     `json:"origins"` // disclosed before deciding whom to ask
	Initial t.Pair             `json:"initial"`
	Reports [t.Sources]t.Claim `json:"reports"` // potential replies indexed by speaker
	Actual  [t.Sources]int     `json:"-"`       // scoring only, even when roots are concealed
}

// Each topic gets a new, independent assignment of ranks to source IDs.
// Neither source order nor position in a pair encodes competence.
var rates = [t.Sources]int{94, 80, 66, 48, 37}

func profiles(seed int64) [t.Topics][t.Sources]int {
	r := rand.New(rand.NewPCG(uint64(seed), 1))
	var ranks [t.Topics][t.Sources]int
	for i := range ranks {
		copy(ranks[i][:], r.Perm(t.Sources))
	}
	return ranks
}

// Best returns the true specialist per topic in the mixed condition for
// scoring the learned rankings. No policy has access to the ranks.
func Best(seed int64) [t.Topics]int {
	var best [t.Topics]int
	for i, row := range profiles(seed) {
		for j, rank := range row {
			if rank == 0 {
				best[i] = j
			}
		}
	}
	return best
}

func New(seed int64, condition string, training, heldout int) []Case {
	switch condition {
	case "mixed", "hidden", "shift", "equal":
	default:
		panic("unknown trust condition")
	}
	ranks := profiles(seed)
	// Separate phases so changing calibration length leaves the evaluation
	// worlds identical. Draw all possible replies before any policy runs.
	run := make([]Case, training+heldout)
	for phase, cases := range [][]Case{run[:training], run[training:]} {
		r := rand.New(rand.NewPCG(uint64(seed), uint64(phase)+2))
		for j := range cases {
			w := &cases[j]
			w.Topic, w.Truth = r.IntN(t.Topics), r.IntN(t.Choices)
			order := r.Perm(t.Sources)
			var values [t.Sources]int
			for s, rank := range ranks[w.Topic] {
				w.Actual[s] = s
				if phase == 1 && condition == "shift" {
					rank = t.Sources - 1 - rank
				}
				p := rates[rank]
				if condition == "equal" {
					p = 67
				}
				// Draw a uniform alternative even for a correct speaker so
				// interventions never perturb subsequent random choices.
				wrong := (w.Truth + 1 + r.IntN(t.Choices-1)) % t.Choices
				values[s] = w.Truth
				if r.IntN(100) >= p {
					values[s] = wrong
				}
			}

			// A quote repeats its origin verbatim. The initial pair are
			// distinct speakers. Their order is independent of copy direction.
			switch r.IntN(4) {
			case 0: // two initial speakers, only one original
				k := r.IntN(2)
				w.Actual[order[k]] = order[1-k]
			case 1, 2: // one apparently new speaker quotes an initial source
				w.Actual[order[2]] = order[r.IntN(2)]
			case 3: // five independent sources
			}
			w.Origins = w.Actual
			for s, origin := range w.Actual {
				if phase == 1 && condition == "hidden" {
					w.Origins[s] = s
				}
				w.Reports[s] = t.Claim{Speaker: s, Origin: w.Origins[s], Value: values[origin]}
			}
			for i := range w.Initial {
				w.Initial[i] = w.Reports[order[i]]
			}
		}
	}
	return run
}
