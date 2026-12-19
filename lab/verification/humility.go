package verification

import (
	"errors"
	"slices"
)

const RecentShifts = 16

// Reflection keeps the belief used to decide separate from the hypothetical
// evidence used to rank checks. Support counts receipts in the active window.
type Reflection struct {
	Plan
	Support  [Stations]int     `json:"support"`
	Dissent  [Stations]float64 `json:"dissent"`
	Priority [Stations]float64 `json:"priority"`
	Reason   [Stations]string  `json:"reason"`
}

// Reflect asks if a station with no immediate gain would be worth checking
// if one historical majority reply had gone the other way. Only the order
// can change. Decide still receives the prior learned from actual replies.
func Reflect(past [][]Receipt, b Batch, budget int, mode string) (Reflection, error) {
	if len(past) > 256 || budget < 0 || budget > 2 {
		return Reflection{}, errors.New("invalid number of shifts or check budget")
	}
	switch mode {
	case "greedy", "fill", "recent", "challenge", "humble":
	default:
		return Reflection{}, errors.New("unknown reflection policy")
	}
	start := 0
	if mode == "humble" || mode == "recent" {
		start = max(0, len(past)-RecentShifts)
	}
	var count [Families]int
	history := make([]Receipt, 0, 2*(len(past)-start))
	for i, shift := range past {
		if len(shift) > 2 {
			return Reflection{}, errors.New("too many checks in a shift")
		}
		for _, r := range shift {
			if r.Family < 0 || r.Family >= Families || !bit(r.Default) || !bit(r.Reference) {
				return Reflection{}, errors.New("invalid historical check")
			}
			if i >= start {
				count[r.Family]++
				history = append(history, r)
			}
		}
	}
	plan, err := Learn(history, b, budget)
	if err != nil {
		return Reflection{}, err
	}
	out := Reflection{Plan: plan, Priority: plan.Value}
	// Learn fits each family independently. A single extra fit therefore
	// suffices for every one-reply perturbation, with exact tie breaking.
	var challenged [Families]bool
	for i, s := range b {
		out.Support[i] = count[s.Family]
		if plan.Value[i] > 0 || challenged[s.Family] {
			continue
		}
		for j, r := range history {
			if r.Family == s.Family && (r.Default != r.Reference) == (plan.Prior[i] > .5) {
				history[j].Reference ^= 1
				challenged[s.Family] = true
				break
			}
		}
	}
	if challenged != [Families]bool{} {
		probe, err := Learn(history, b, budget)
		if err != nil {
			return Reflection{}, err
		}
		for i, s := range b {
			if challenged[s.Family] {
				out.Dissent[i] = probe.Value[i]
			}
		}
		if mode == "challenge" || mode == "humble" {
			out.Priority = probe.Value
			out.Order = probe.Order
		}
	}
	for i := range b {
		out.Reason[i] = "skip"
	}
	for _, i := range out.Order {
		if plan.Value[i] > 0 {
			out.Reason[i] = "gain"
		} else {
			out.Reason[i] = "challenge"
		}
	}
	// Match the allowance across controls even when positive gains run
	// out. The original greedy policy alone may leave budget unused.
	for mode != "greedy" && len(out.Order) < budget {
		best := -1
		for j, s := range b {
			if !slices.Contains(out.Order, j) && (best < 0 || s.Load > b[best].Load) {
				best = j
			}
		}
		out.Order = append(out.Order, best)
		out.Reason[best] = "fill"
	}
	return out, nil
}
