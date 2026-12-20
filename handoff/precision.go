package handoff

import (
	"fmt"
	"strings"

	"github.com/WillBeebe/cogitamus/handoff/internal/policy"
)

const (
	// Auto requests the minimum decimal precision (0..5) preserving a unique leader.
	Auto = -1
	// MaxDecimals is the highest percentage precision supported by precision/policy.fari.
	MaxDecimals = 5
)

// PrecisionResult records adaptive or fixed-width percentage formatting for one
// TeacherVotes cell, using exact integer half-up arithmetic matching
// memoria/precision/policy.fari and memoria/bank/precision.go.
type PrecisionResult struct {
	Counts    TeacherVotes
	Support   uint64
	Places    int       // 0..5, or Auto (-1) on abstention
	Leader    int       // 0..2, or -1 on unseen context or tie
	Labels    [3]string // formatted percentages without trailing '%' when !Abstained
	Abstained bool
}

// Context validates a 2..6 symbol history from alphabet {A, B, C} and returns
// its trailing two coordinates (a, b) in 0..2.
func Context(history string) (a, b int, err error) {
	if len(history) < 2 || len(history) > 6 || strings.Trim(history, "ABC") != "" {
		return 0, 0, fmt.Errorf("%w: expected 2 to 6 symbols from ABC", ErrInvalidInput)
	}
	n := len(history)
	return int(history[n-2] - 'A'), int(history[n-1] - 'A'), nil
}

func roundedLeader(values [3]uint64) int {
	for k, n := range values {
		if n > values[(k+1)%3] && n > values[(k+2)%3] {
			return k
		}
	}
	return -1
}

// FormatPrecision computes unsmoothed percentage labels using exact integer
// half-up rounding. With digits == Auto (-1), it chooses the minimum decimal
// width in 0..5 that preserves a unique leader and abstains if the cell is
// unseen or remains tied through 5 decimal places. With fixed digits in 0..5,
// it formats that exact width and abstains only when support == 0.
func FormatPrecision(votes TeacherVotes, digits int) (PrecisionResult, error) {
	if digits < Auto || digits > MaxDecimals {
		return PrecisionResult{}, fmt.Errorf("%w: expected Auto or 0..5 decimals", ErrInvalidInput)
	}
	if !votes.Valid() {
		return PrecisionResult{}, fmt.Errorf("%w: vote cell exceeds %d", ErrCellLimit, MaxCellVotes)
	}
	total := votes.Support()
	res := PrecisionResult{
		Counts:    votes,
		Support:   total,
		Places:    Auto,
		Leader:    -1,
		Abstained: true,
	}
	if total == 0 {
		abstain, err := policy.AbstainPrecision(0, false)
		if err != nil {
			return PrecisionResult{}, err
		}
		res.Abstained = abstain
		return res, nil
	}

	var values [3]uint64
	chosen := Auto
	lead := -1
	scale := uint64(1)
	for d := 0; d <= MaxDecimals; d++ {
		for k, n := range votes {
			// Numerator stays well below 2^46 at MaxCellVotes=1_000_000 and scale=10^5.
			values[k] = (200*uint64(n)*scale + total) / (2 * total)
		}
		curLead := roundedLeader(values)
		if d == digits || (digits == Auto && curLead >= 0) {
			chosen = d
			lead = curLead
			break
		}
		scale *= 10
	}

	leaderOK := chosen >= 0 && (digits != Auto || lead >= 0)
	abstain, err := policy.AbstainPrecision(total, leaderOK)
	if err != nil {
		return PrecisionResult{}, err
	}
	if abstain {
		return res, nil
	}

	var labels [3]string
	for k, v := range values {
		s := fmt.Sprintf("%0*d", chosen+1, v)
		if chosen != 0 {
			split := len(s) - chosen
			s = s[:split] + "." + s[split:]
		}
		labels[k] = s
	}
	res.Places = chosen
	res.Leader = lead
	res.Labels = labels
	res.Abstained = false
	return res, nil
}

// FormatPrompt formats an advisory percentage prompt strictly from a bounded
// 2..6 symbol ABC history and discrete TeacherVotes counts. Returns "" on
// abstention. Raw transcripts, free text, and test labels are never accepted.
func FormatPrompt(history string, votes TeacherVotes, digits int) (string, PrecisionResult, error) {
	if _, _, err := Context(history); err != nil {
		return "", PrecisionResult{}, err
	}
	res, err := FormatPrecision(votes, digits)
	if err != nil || res.Abstained {
		return "", res, err
	}
	prefix := "Recent symbols: "
	if len(history) == 6 {
		prefix = "Last six: "
	}
	msg := prefix + strings.Join(strings.Split(history, ""), " ") +
		". For this context advisory teacher vote shares were A " + res.Labels[0] +
		"%, B " + res.Labels[1] + "%, C " + res.Labels[2] +
		"%. Which symbol has the highest probability of occurring next? Answer with one letter only: A, B or C."
	return msg, res, nil
}
