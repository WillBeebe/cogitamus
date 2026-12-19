package main

import "testing"

func TestPriorityTies(t *testing.T) {
	// 63 certain reviews and one remaining place among four tied
	// instruments. Only two of those four benefit from a review.
	records := make([]record, 68)
	for i := range records {
		x := &records[i]
		x.warned = i < 67
		if i < 63 {
			x.misses = 20
		} else if x.warned {
			x.misses = 12
		}
		x.scores = map[string]score{"masked": {cases: 1}, "always": {cases: 1}}
		if i == 63 || i == 64 {
			x.scores["always"] = score{correct: 1, cases: 1}
		}
	}
	p := priority(records)
	if p["count"] != round(.5/68) || p["random"] != round(2.0*64/(68*68)) || p["binary"] != round(2.0*64/(67*68)) || p["cutoff"] != 12 || p["tied"] != 4 || p["taken_at_cutoff"] != 1 {
		t.Fatal(p)
	}
}
