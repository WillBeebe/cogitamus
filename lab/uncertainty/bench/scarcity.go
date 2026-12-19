package main

// Price the count separately from the yes/no warning. Each policy has
// exactly the same number of reviews. At a tied cutoff, evaluate the
// expectation under uniform sampling without replacement within that tie.
// Outcomes are used only to score allocations specified by the reports.
func priority(records []record) map[string]any {
	const cap = 64
	var tally, gains [65]int
	var cases, base, totalGain, warned, warnedGain int
	for _, x := range records {
		a, b := x.scores["masked"], x.scores["always"]
		base += a.correct
		cases += a.cases
		delta := b.correct - a.correct
		totalGain += delta
		tally[x.misses]++
		gains[x.misses] += delta
		if x.warned {
			warned++
			warnedGain += delta
		}
	}
	if warned < cap {
		panic("insufficient warnings for binary comparison")
	}
	remain := cap
	gain, cut := 0.0, 64
	for ; cut >= 0; cut-- {
		n := tally[cut]
		if n >= remain {
			gain += float64(gains[cut]) * ratio(remain, n)
			break
		}
		gain += float64(gains[cut])
		remain -= n
	}
	accuracy := func(add float64) float64 { return round((float64(base) + add) / float64(cases)) }
	return map[string]any{
		"reviews": cap, "standards": cap * standards, "cases": cases,
		"count": accuracy(gain), "binary": accuracy(float64(warnedGain) * ratio(cap, warned)),
		"random": accuracy(float64(totalGain) * ratio(cap, len(records))),
		"cutoff": cut, "taken_at_cutoff": remain, "tied": tally[cut],
		"method": "Review 64 instruments. Rank by reported misses, sample among warnings, or sample across all. Values are expected key accuracy across all instruments, averaging uniformly over ties at the cutoff.",
	}
}
