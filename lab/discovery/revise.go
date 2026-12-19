package discovery

import "slices"

// Revise chooses what to do with an inherited checkpoint using only the
// new standards. On each fold the candidate updates exclude that fold.
// Break ties in favor of keeping the original, then a continued update.
// Having chosen the policy, refit on all rows. No task results are used.
func Revise(original Model, rows [32]Sample) (Model, string) {
	var hits [3]int
	for i := 0; i < len(rows); i += 8 {
		train := slices.Concat(rows[:i], rows[i+8:])
		candidates := [3]Model{original, Train(original, train), Train(Model{}, train)}
		for j, m := range candidates {
			for _, s := range rows[i : i+8] {
				if (m.Score(s.Mass, s.Action) > 0) == (s.Bit == 1) {
					hits[j]++
				}
			}
		}
	}
	switch slices.Index(hits[:], slices.Max(hits[:])) {
	case 0:
		return original, "keep"
	case 1:
		return Train(original, rows[:]), "update"
	default:
		return Train(Model{}, rows[:]), "reset"
	}
}
