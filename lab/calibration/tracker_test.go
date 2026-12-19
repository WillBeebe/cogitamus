package calibration

import "testing"

func tracker(t *testing.T, ratings [Count]int) *Tracker {
	t.Helper()
	m, err := New(ratings)
	if err != nil {
		t.Fatal(err)
	}
	if m.Ratings() != ratings {
		t.Fatalf("unexpected initial ratings %v", m.Ratings())
	}
	return m
}

func observe(t *testing.T, m *Tracker, row Row) [Count]int {
	t.Helper()
	if err := m.Observe(row); err != nil {
		t.Fatal(err)
	}
	got := m.Ratings()
	for _, rating := range got {
		if rating < 51 || rating > 99 {
			t.Fatalf("unusable ratings %v", got)
		}
	}
	return got
}

func TestInvalidInputDoesNotAdvanceWindow(t *testing.T) {
	prior := [Count]int{51, 99, 75, 75, 75, 75}
	for _, bad := range []int{50, 100} {
		r := prior
		r[Count-1] = bad
		if _, err := New(r); err == nil {
			t.Fatalf("accepted rating %d", bad)
		}
	}
	m, control := tracker(t, prior), tracker(t, prior)
	for i := range 2 * Window {
		before := m.Ratings()
		for _, bad := range []int{-1, 2} {
			if m.Observe(Row{1, 0, 1, 0, 1, bad}) == nil || m.Ratings() != before {
				t.Fatalf("accepted or applied invalid reading %d", bad)
			}
		}
		row := Row{i % 2, i / 2 % 2}
		if observe(t, m, row) != observe(t, control, row) {
			t.Fatalf("invalid inputs affected later ratings at row %d", i+1)
		}
	}
}

func TestSilentFailureAndRecovery(t *testing.T) {
	prior := [Count]int{85, 85, 85, 85, 85, 85}
	for failed := range Count {
		m, fresh := tracker(t, prior), tracker(t, prior)
		for i := range Window {
			got := observe(t, m, Row{})
			if i+1 < 24 && got != prior {
				t.Fatalf("changed advertised ratings after only %d probes", i+1)
			}
			if i+1 == 24 && got[failed] <= prior[failed] {
				t.Fatal("unanimous readings did not raise trust after warmup")
			}
		}
		healthy := m.Ratings()
		for i := range Window {
			var row Row
			row[failed] = i % 2
			observe(t, m, row)
			observe(t, fresh, row)
		}
		bad := m.Ratings()
		if bad != fresh.Ratings() || bad[failed] >= healthy[failed] {
			t.Fatalf("failed to forget old window or detect fault: %v -> %v", healthy, bad)
		}
		for j, rating := range bad {
			if j != failed && rating <= bad[failed] {
				t.Fatalf("failed reader %d was not least trusted: %v", failed, bad)
			}
		}
		for range Window {
			observe(t, m, Row{})
		}
		if m.Ratings() != healthy {
			t.Fatalf("did not restore reader %d: %v -> %v", failed, bad, m.Ratings())
		}
	}
}

func TestPairwiseMomentsAndSharedError(t *testing.T) {
	// Across 64 rows, each two-bit value below is uniform and every
	// pair is independent. A zero means a flip, giving 75% accuracy
	// and pairwise signed agreement (2*.75-1)^2 = .25 exactly.
	prior := [Count]int{51, 60, 70, 80, 90, 99}
	m, inverted, reversed := tracker(t, prior), tracker(t, prior), tracker(t, prior)
	var rows [64]Row
	for i := range rows {
		a, b, c := i&3, i>>2&3, i>>4
		var opposite Row
		for j, v := range [Count]int{a, b, c, a ^ b, a ^ c, b ^ c} {
			if v != 0 {
				rows[i][j] = 1
			}
			opposite[j] = 1 - rows[i][j]
		}
		// Flipping every reader together changes 75% accuracy to
		// 25%, but no pairwise agreement method can see that change.
		if observe(t, m, rows[i]) != observe(t, inverted, opposite) {
			t.Fatalf("common inversion affected estimates at row %d", i+1)
		}
	}
	for i := range rows {
		// Vary both row order and the polarity of individual targets.
		row := rows[len(rows)-1-i]
		for j := range row {
			row[j] ^= i % 2
		}
		observe(t, reversed, row)
	}
	// The weak regularizer leaves all six at 75% after rounding.
	want := [Count]int{75, 75, 75, 75, 75, 75}
	if m.Ratings() != want || reversed.Ratings() != want {
		t.Fatalf("incorrect ratings for exact pair moments: %v, reversed %v", m.Ratings(), reversed.Ratings())
	}
}
