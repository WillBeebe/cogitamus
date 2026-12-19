// Package verification allocates independent checks among stations where
// the original and alternate settings gave opposite, repeatable readings.
package verification

import (
	"cmp"
	"errors"
	"slices"
)

const (
	Families = 4
	Stations = 8
)

// Receipt is one past check on a disagreement. A reference that differs
// from the default supports the alternate setting.
type Receipt struct {
	Family    int `json:"family"`
	Default   int `json:"default"`
	Reference int `json:"reference"`
}

// Station describes a fresh disagreement and the number of later cases
// that will use this station's setting. Families and stations are zero-based.
type Station struct {
	Family  int `json:"family"`
	Load    int `json:"load"`
	Default int `json:"default"`
}

type Batch [Stations]Station

type Plan struct {
	Prior [Stations]float64 `json:"prior"` // Estimated probability the alternate is better.
	Value [Stations]float64 `json:"value"` // Expected extra cases using the better setting.
	Order []int             `json:"order"` // Station indices to check, highest value first.
}

func bit(x int) bool { return x == 0 || x == 1 }

// Learn fits a family prior using only historical receipts. It plans at
// most one check per station, before any current references are available.
// The model assumes independent 90% reliable checks and a fixed prior
// within the batch. All checks have the same cost.
func Learn(history []Receipt, batch Batch, budget int) (Plan, error) {
	if len(history) > 4096 || budget < 0 || budget > Stations {
		return Plan{}, errors.New("invalid history length or check budget")
	}
	var total, alt [Families]int64
	for _, r := range history {
		if r.Family < 0 || r.Family >= Families || !bit(r.Default) || !bit(r.Reference) {
			return Plan{}, errors.New("invalid historical check")
		}
		total[r.Family]++
		if r.Default != r.Reference {
			alt[r.Family]++
		}
	}

	plan := Plan{Order: []int{}}
	// Rank exact fractions so ties retain input order, including ties
	// across families with different amounts of history.
	var num, den [Stations]int64
	for i, s := range batch {
		f := s.Family
		if f < 0 || f >= Families || !bit(s.Default) || s.Load < 1 || s.Load > 1000 {
			return Plan{}, errors.New("invalid station")
		}
		// Smooth the observed frequency with one count on each side.
		// Undo P(reference favors alternate) = 0.1 + 0.8 * P(alternate better).
		n := total[f] + 2
		d := 8 * n
		a := max(0, min(d, 10*(alt[f]+1)-n))
		plan.Prior[i] = float64(a) / float64(d)

		// Without a check the error is min(p, 1-p). With one check it
		// falls to 0.1 unless the prior already does at least as well.
		num[i] = int64(s.Load) * max(0, 10*min(a, d-a)-d)
		den[i] = 10 * d
		plan.Value[i] = float64(num[i]) / float64(den[i])
		if num[i] > 0 {
			plan.Order = append(plan.Order, i)
		}
	}
	slices.SortStableFunc(plan.Order, func(i, j int) int {
		return cmp.Compare(num[j]*den[i], num[i]*den[j])
	})
	plan.Order = plan.Order[:min(budget, len(plan.Order))]
	return plan, nil
}

// Decide updates the chance that the alternate is better on receipt of a
// single reference bit. Pass -1 for an unchecked station. Ties keep the
// original setting.
func Decide(prior float64, original, reference int) (posterior float64, alternate bool, err error) {
	if !(prior >= 0 && prior <= 1) || !bit(original) || (reference != -1 && !bit(reference)) {
		return 0, false, errors.New("invalid verification evidence")
	}
	if reference == -1 {
		return prior, prior > 0.5, nil
	}
	// A check multiplies the odds for the supported side by nine.
	// Handle exact odds ties before floating-point multiplication.
	a, b := prior, 1-prior
	if reference == original {
		if prior == 0.9 {
			return 0.5, false, nil
		}
		b *= 9
	} else {
		if prior == 0.1 {
			return 0.5, false, nil
		}
		a *= 9
	}
	posterior = a / (a + b)
	return posterior, posterior > 0.5, nil
}
