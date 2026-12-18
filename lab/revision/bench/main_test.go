package main

import (
	"maps"
	"slices"
	"testing"
)

func TestOracleOnlyAcceptsGroundedProofs(t *testing.T) {
	var g graph
	g.infer(5, 4)
	g.infer(4, 5)
	g.infer(4, 2, 3)
	g.infer(2, 1)
	for _, base := range [][]int{{1}, {3}, {1, 3}} {
		x := set(base)
		g.close(x, nil)
		if x[4] != (x[1] && x[3]) || x[4] != x[5] || x[2] != x[1] {
			t.Fatalf("bad proof from %v: %v", base, x)
		}
	}
}

func TestScopeAndBackups(t *testing.T) {
	for _, mode := range conditions {
		w := makeWorld(50001, 16, mode)
		before, after := w.rebuild(false), w.rebuild(true)
		var stats evidence
		got := w.revise(before, after, &stats)
		for i := range got {
			if !maps.Equal(got[i], after[i]) {
				t.Fatal(mode, i)
			}
		}
		// Endpoint 316 of the third old chain survives either backup. Its
		// replacement 336 can arise only after the new root is asserted.
		backup := mode == "listener_backup" || mode == "sender_backup"
		if !before[2][316] || got[2][316] != backup || got[2][336] != (mode == "replace") || !got[3][401] {
			t.Fatal("unexpected consequences", mode)
		}
		if stats.Observer != 0 || (stats.First == 0) != (mode == "sender_backup") || (stats.Second == 0) != backup ||
			stats.Preserved == 0 || stats.Cycles == 0 {
			t.Fatal(mode, stats)
		}
	}
}

func TestControls(t *testing.T) {
	w := makeWorld(50002, 8, "replace")
	withdraw := makeWorld(50002, 8, "withdraw")
	// Replacement and withdrawal are paired on the same graph.
	for i, g := range w.minds {
		slices.Reverse(g.rules)
		if !maps.Equal(w.rebuild(false)[i], withdraw.rebuild(false)[i]) {
			t.Fatal("unmatched world", i)
		}
	}
	before, want := w.rebuild(false), w.rebuild(true)
	var direct, blanket score
	local := before
	local[0], local[1] = want[0], want[1]
	direct.record(before, want, local)
	blanket.record(before, want, w.overdelete(before))
	if direct.Stale == 0 || direct.Missed == 0 || direct.Lost != 0 || blanket.Lost == 0 || blanket.Missed != 0 ||
		blanket.Stale != 0 || direct.Exact != 0 || blanket.Exact != 0 {
		t.Fatal("controls failed to separate stale claims and unjustified erasure", direct, blanket)
	}
}
