package main

import s "github.com/WillBeebe/cogitamus/lab/skepticism"

// Exploratory follow-up, kept separate from the two original populations.
// Expire the oldest paid check for that teacher after adding a fifth.
// Time alone cannot reveal if a teacher changed. No reset at the shift.
const recencySeed = 5_170_000
const horizon = 4

type window [n][horizon]bool

func (w *window) trim(m *s.Memory, v s.Verdict) {
	for k, j := range v.Picks {
		if m.Seen[j] > horizon {
			m.Seen[j]--
			if w[j][0] {
				m.Miss[j]--
			}
			copy(w[j][:], w[j][1:])
		}
		w[j][m.Seen[j]-1] = v.Disagree[k]
	}
}

func recency(b *bank) map[string]any {
	results := map[string]any{}
	for _, name := range []string{"stable", "change"} {
		results[name] = compare(b, recencySeed, name, []string{"learn", "recent"})
	}
	return map[string]any{"scenarios": results, "design": map[string]any{
		"first_seed": recencySeed, "teachers": n, "rounds": s.Rounds, "checks": s.Budget, "schedules": schedules, "instruments": size,
		"window": horizon, "comparison": "Exploratory third pool. Same stable and change regimes as the original. Learn keeps all paid disagreements. Recent keeps the last four checks per teacher for both ranking and correction. Neither knows when rates change. Intervals are learn minus recent.",
	}}
}
