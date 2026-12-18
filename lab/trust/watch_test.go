package trust

import "testing"

func TestWatchOnlyUsesDistinctOrigins(t *testing.T) {
	var m Model
	for range 48 {
		if err := m.Learn(1, []Claim{{0, 0, 1}, {1, 1, 1}}, 1); err != nil {
			t.Fatal(err)
		}
	}
	saved := m
	var w Watch
	for range 50 {
		if err := w.Observe(&m, 1, Pair{{0, 0, 2}, {1, 0, 2}}); err != nil || w != (Watch{}) {
			t.Fatal("echo affected monitor")
		}
		if err := w.Observe(&m, 1, Pair{{0, 0, 1}, {1, 1, 1}}); err != nil || w != (Watch{}) {
			t.Fatal("expected agreement triggered alarm")
		}
	}
	conflict := Pair{{0, 0, 1}, {1, 1, 2}}
	if w.Observe(&m, 1, conflict) != nil || w.Suspended || w.evidence <= 0 {
		t.Fatal("single surprise")
	}
	if w.Observe(&m, 1, Pair{{0, 0, 1}, {1, 0, 2}}) == nil {
		t.Fatal("invalid quote")
	}
	for range 5 {
		if err := w.Observe(&m, 1, conflict); err != nil {
			t.Fatal(err)
		}
	}
	if !w.Suspended || m != saved {
		t.Fatal("missed change or altered ratings")
	}
}
