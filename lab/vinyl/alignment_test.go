package vinyl

import "testing"

func TestAlignmentRollingVotes(t *testing.T) {
	a := NewAlignment(3, 2)
	winners := []int{3, -3, 5, -5, -3, 1, 1}
	for i, want := range []int{3, 3, 3, 3, -3, -3, 1} {
		a.Observe(winners[i])
		if got := a.Shift(); got != want {
			t.Fatalf("after vote %d, selected %d, want %d", i, got, want)
		}
	}
}

func TestAlignmentBreaksTieAfterIncumbentExpires(t *testing.T) {
	a := NewAlignment(0, 3)
	for _, winner := range []int{1, 4, -4, 2} {
		a.Observe(winner)
	}
	if got := a.Shift(); got != -4 {
		t.Fatalf("selected %d, want lowest surviving tied shift", got)
	}
}

func TestAlignmentFrozenAndAdaptive(t *testing.T) {
	fixed, adaptive := NewAlignment(3, 0), NewAlignment(0, 15)
	if fixed.Shift() != 3 || adaptive.Shift() != 0 {
		t.Fatal("wrong initial shift")
	}
	for i := range 23 {
		winner := 3
		if i >= 15 {
			winner = -3
		}
		fixed.Observe(winner)
		adaptive.Observe(winner)
		want := 3
		if i == 22 {
			want = -3
		}
		if fixed.Shift() != 3 || adaptive.Shift() != want {
			t.Fatalf("vote %d: fixed %d, adaptive %d", i, fixed.Shift(), adaptive.Shift())
		}
	}
}
