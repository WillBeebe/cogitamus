package review

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/review/internal/policy"
)

// History records only comparisons actually purchased for one teacher
// against an independent binary measurement, in one stable setting.
type History struct {
	Checks, Conflicts int
}

func (h History) valid() bool {
	return h.Conflicts >= 0 && h.Conflicts <= h.Checks && h.Checks <= 1_000_000_000-3
}

var errHistory = errors.New("invalid comparison history")

// Reverse applies to tasks where a teacher may invert every binary answer.
// A purchased reading overrides prior experience. Otherwise the Beta(1,2)
// prior favors keeping a new lesson and ties preserve the original.
func (h History) Reverse(checked, disagrees bool) (bool, error) {
	if !h.valid() || (!checked && disagrees) {
		return false, errHistory
	}
	return policy.Reverse(checked, disagrees, uint64(h.Conflicts+1), uint64(h.Checks-h.Conflicts+2))
}

// Allocate selects distinct teachers before seeing this round's readings.
// Pass -1 for forced, or a teacher index to reserve the first slot for
// exploration within budget. Rank uncertainty about orientation, not raw
// disagreement. A consistent inverter can be just as predictable as a
// consistent supporter. Break ties by fewer prior checks then input order.
func Allocate(histories []History, budget, forced int) ([]int, error) {
	if budget < 0 || budget > len(histories) || forced < -1 || forced >= len(histories) || forced >= 0 && budget == 0 {
		return nil, errors.New("invalid independent check budget or forced index")
	}
	order := make([]int, len(histories))
	for i, h := range histories {
		if !h.valid() {
			return nil, errHistory
		}
		order[i] = i
	}
	// Compare min(p, 1-p) for p = (conflicts+1)/(checks+3) exactly.
	risk := func(h History) int64 {
		return int64(min(h.Conflicts+1, h.Checks-h.Conflicts+2))
	}
	slices.SortStableFunc(order, func(i, j int) int {
		if i != j && i == forced {
			return -1
		}
		if i != j && j == forced {
			return 1
		}
		a, b := histories[i], histories[j]
		left, right := risk(a)*int64(b.Checks+3), risk(b)*int64(a.Checks+3)
		if left > right {
			return -1
		}
		if left < right {
			return 1
		}
		return a.Checks - b.Checks
	})
	return order[:budget:budget], nil
}

// LikelyDisagreement compares the two complementary probabilities from
// a binary forecast in millionths. Preserve the original choice on a
// tie or invalid input. These values never enter an observed History.
func LikelyDisagreement(ppm int) bool {
	if ppm < 0 || ppm > 1_000_000 {
		return false
	}
	return approved(policy.Reverse(false, false, uint64(ppm), uint64(1_000_000-ppm)))
}
