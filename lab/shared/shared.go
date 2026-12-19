// Package shared compares two exposures of each unknown target to find
// readers whose errors move together. No target label or group is supplied.
package shared

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/lab/calibration"
	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

const (
	Count     = 8
	Samples   = 192
	Threshold = .09
	Single    = "single"
	Paired    = "paired"
	Grouped   = "grouped"
	Active    = "active"
)

type Row [Count]int
type Pair [2]Row

type Report struct {
	Group  [Count]int            `json:"group"`
	Single [Count]int            `json:"single"`
	Paired [Count]int            `json:"paired"`
	Score  [Count][Count]float64 `json:"score"`
}

var errInput = errors.New("invalid capture pair, reader or investigation policy")

// Fit uses the same raw readings in both fits. The single-view control
// pools within-view products. Cross-view products separate a transient
// common flip from the individual readers' marginal error rates, provided
// the shared disturbance refreshes independently between exposures.
func Fit(rows []Pair) (Report, error) {
	var r Report
	if len(rows) != Samples {
		return r, errInput
	}
	for _, pair := range rows {
		for _, row := range pair {
			for _, bit := range row {
				if bit != 0 && bit != 1 {
					return r, errInput
				}
			}
		}
	}
	var same, cross [Count][]int
	for i := range Count {
		r.Group[i] = i + 1
		same[i], cross[i] = make([]int, Count), make([]int, Count)
	}
	for _, pair := range rows {
		a, b := pair[0], pair[1]
		for i := range Count {
			for j := range i {
				same[i][j] += (2*a[i]-1)*(2*a[j]-1) + (2*b[i]-1)*(2*b[j]-1)
				cross[i][j] += (2*a[i]-1)*(2*b[j]-1) + (2*b[i]-1)*(2*a[j]-1)
			}
		}
	}
	for i := range Count {
		for j := range i {
			same[j][i], cross[j][i] = same[i][j], cross[i][j]
			// One vote per target: +1 same direction, -1 opposite,
			// 0 when either channel is unchanged. The target cancels.
			score := float64(same[i][j]-cross[i][j]) / (4 * Samples)
			r.Score[i][j], r.Score[j][i] = score, score
			if score >= Threshold {
				lo, hi := min(r.Group[i], r.Group[j]), max(r.Group[i], r.Group[j])
				for k, g := range r.Group {
					if g == hi {
						r.Group[k] = lo
					}
				}
			}
		}
	}
	r.Single = [Count]int(calibration.FitAgreements(2*Samples, same[:]))
	r.Paired = [Count]int(calibration.FitAgreements(2*Samples, cross[:]))
	return r, nil
}

// Start changes only how accuracy is estimated and whether linked probes
// can both count as support. The candidate prior and decision rule stay fixed.
func (r Report) Start(original, rival int, tests []q.Test, budget int, mode string, fixed bool) (*q.Inquiry, error) {
	if mode != Single && mode != Paired && mode != Grouped && mode != Active {
		return nil, errInput
	}
	menu := slices.Clone(tests)
	groups := make([]int, len(menu))
	for i, t := range menu {
		j := t.Origin - 1
		if j < 0 || j >= Count {
			return nil, errInput
		}
		groups[i] = r.Group[j]
		menu[i].Accuracy = r.Single[j]
		if mode == Paired || mode == Active {
			menu[i].Accuracy = r.Paired[j]
		}
	}
	if mode == Active || mode == Grouped {
		return q.NewGrouped(original, rival, menu, budget, groups, fixed)
	}
	if fixed {
		return q.NewFixed(original, rival, menu, budget, q.Active)
	}
	return q.New(original, rival, menu, budget, q.Active)
}
