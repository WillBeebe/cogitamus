package main

import (
	"testing"

	f "github.com/WillBeebe/cogitamus/lab/forgetting"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
)

func memoryBank() *bank {
	pool := new(bank)
	x := fit(forgetBase)
	for j := range pool {
		pool[j] = x
	}
	return pool
}

func TestMatchedEvidenceAndHiddenTiming(t *testing.T) {
	b := memoryBank()
	fixed := schedule(b, forgetBase, "stable")
	for _, tc := range []struct {
		name               string
		changes, badChecks int
	}{
		{"stable", 0, 0}, {"partial", 2, 0}, {"repeat", 4, 0}, {"change", 8, 0}, {"transient", 0, 8}, {"unfamiliar", 4, 0},
	} {
		e := schedule(b, forgetBase, tc.name)
		changes, bad := 0, 0
		var corrupt [n]int
		for i := range e {
			for j := range n {
				if i > 0 && e[i].Rates[j] != e[i-1].Rates[j] {
					changes++
				}
				if e[i].Checks[j] != fixed[i].Checks[j] {
					if j/2 != i%4 {
						t.Fatal("damaged a sample that was never purchased")
					}
					corrupt[j]++
					bad++
				}
			}
		}
		if changes != tc.changes || bad != tc.badChecks {
			t.Fatal(tc.name, changes, bad)
		}
		if bad > 0 {
			for _, k := range corrupt {
				if k != 1 {
					t.Fatal(corrupt)
				}
			}
		}
		for _, mode := range memoryModes {
			var score memoryTotals
			memoryScore(&score, e, mode, nil)
			if score.checks != s.Rounds*s.Budget || score.off.cases != 6*s.Rounds*4 {
				t.Fatal(tc.name, mode, score)
			}
		}
	}
}

func TestOnlyPurchasedBitsEnterMemory(t *testing.T) {
	e := schedule(memoryBank(), forgetBase, "partial")
	alt := *e
	for i := range alt {
		for j := range n {
			alt[i].Inverted[j] = !alt[i].Inverted[j]
			alt[i].Rates[j] = 0
			alt[i].Keep[j], alt[i].Flip[j] = 0, 4
			if j/2 != i%4 {
				alt[i].Checks[j].Bit ^= 1
			}
		}
	}
	if collectPaid(e) != collectPaid(&alt) {
		t.Fatal("training observed private evidence")
	}
	var a, b f.Memory
	for i := range alt {
		x, y := memoryStep(&a, "adaptive", i, &e[i]), memoryStep(&b, "adaptive", i, &alt[i])
		if x != y {
			t.Fatal(i, "state changed from an unpaid reading or score")
		}
	}
	// The test has power to detect a change to the training tapes.
	alt[0].Checks[0].Bit ^= 1
	if collectPaid(e) == collectPaid(&alt) {
		t.Fatal("training ignored a purchased check")
	}
}

func TestStaticOracleNeverResets(t *testing.T) {
	e := schedule(memoryBank(), forgetBase, "stable")
	var oracle, full memoryTotals
	memoryScore(&oracle, e, "oracle", nil)
	memoryScore(&full, e, "full", nil)
	if oracle != full {
		t.Fatal("static oracle differs from full history")
	}
}
