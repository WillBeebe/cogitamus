package shared

import (
	"slices"
	"testing"

	q "github.com/WillBeebe/cogitamus/lab/investigation"
)

func fitPairs(t *testing.T, rows []Pair) Report {
	t.Helper()
	r, err := Fit(rows)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRequireCompleteBinaryPairs(t *testing.T) {
	for _, n := range []int{0, Samples - 1, Samples + 1} {
		if _, err := Fit(make([]Pair, n)); err == nil {
			t.Errorf("accepted %d pairs", n)
		}
	}
	for view, bad := range []int{-1, 2} {
		rows := make([]Pair, Samples)
		rows[Samples-1][view][Count-1] = bad
		if _, err := Fit(rows); err == nil {
			t.Errorf("accepted reading %d in view %d", bad, view)
		}
	}
}

func TestFreshAndPersistentSharedErrors(t *testing.T) {
	fresh, clean := make([]Pair, Samples), make([]Pair, Samples)
	for n := range fresh {
		for view := range fresh[n] {
			for i := range Count {
				target := n / 4 % 2
				clean[n][view][i] = target
				fresh[n][view][i] = target
				// Five readers flip together. Across the two exposures,
				// each of the four possible flip patterns occurs equally often.
				if i < 5 {
					fresh[n][view][i] ^= n >> view & 1
				}
			}
		}
	}
	r := fitPairs(t, fresh)
	if r.Group != [Count]int{1, 1, 1, 1, 1, 6, 7, 8} || r.Score[0][4] != .5 || r.Score[5][0] != 0 {
		t.Fatal("incorrect visible dependency", r.Group, r.Score[0])
	}
	if r.Single[0] <= r.Single[5] || r.Paired[0] >= r.Paired[5] {
		t.Fatal("did not escape a misleading majority", r.Single, r.Paired)
	}
	if got := fitPairs(t, clean); got.Group != [Count]int{1, 2, 3, 4, 5, 6, 7, 8} || got.Single != got.Paired {
		t.Fatal("the stable panel produced spurious dependencies or changed ratings", got)
	}
	for _, rows := range [][]Pair{clean, fresh} {
		before := fitPairs(t, rows)
		// A common inversion that persists across both exposures is
		// indistinguishable from changing the hidden target itself.
		for n := range rows {
			if n%3 == 0 {
				for view := range rows[n] {
					for i := range Count {
						rows[n][view][i] ^= 1
					}
				}
			}
		}
		if fitPairs(t, rows) != before {
			t.Fatal("a target-wide persistent inversion changed the fit")
		}
		for n := range rows {
			if n%5 == 0 {
				rows[n][0], rows[n][1] = rows[n][1], rows[n][0]
			}
		}
		if fitPairs(t, rows) != before {
			t.Fatal("arbitrary view order changed the fit")
		}
	}
}

func TestInvalidGroupsAndOrigins(t *testing.T) {
	r := fitPairs(t, make([]Pair, Samples))
	p := q.Test{Origin: 1, Yes: [3]bool{true}, Accuracy: 90, Availability: 100}
	if _, err := r.Start(0, 1, []q.Test{p}, 1, "unknown", false); err == nil {
		t.Fatal("accepted an unknown policy")
	}
	for _, groups := range [][]int{{1}, {1, 0}, {1, 2}} {
		if _, err := q.NewGrouped(0, 1, []q.Test{p, p}, 2, groups, false); err == nil {
			t.Fatal("accepted malformed or inconsistent alias groups", groups)
		}
	}
	for _, origin := range []int{0, Count + 1} {
		p.Origin = origin
		if _, err := r.Start(0, 1, []q.Test{p}, 1, Active, false); err == nil {
			t.Fatal("accepted out-of-range reader", origin)
		}
	}
}

func TestSignedThresholdAndTransitiveClosure(t *testing.T) {
	// At 192 pairs, 17 same-direction changes fall below .09 and 18 exceed it.
	// Origins 2 and 4 each move with 6 on disjoint rows.
	rows := make([]Pair, Samples)
	for n := range 18 {
		rows[n][0][3], rows[n][0][5] = 1, 1
		rows[n+18][1][1], rows[n+18][1][5] = 1, 1
		rows[n+36][0][0], rows[n+36][1][7] = 1, 1
		if n < 17 {
			rows[n+54][0][2], rows[n+54][0][4] = 1, 1
		}
	}
	r := fitPairs(t, rows)
	if r.Score[1][3] != 0 || r.Score[0][7] != -18.0/Samples || r.Score[7][0] != r.Score[0][7] ||
		r.Group != [Count]int{1, 2, 3, 2, 5, 2, 7, 8} {
		t.Fatal("wrong edge sign, threshold or component", r)
	}
}

func TestPolicyAblationsAndMissingAlias(t *testing.T) {
	// The menu contains one duplicate and two different questions sharing
	// a fault. Reader 7 wins only when using cross-view ratings.
	r := Report{
		Group:  [Count]int{1, 2, 3, 4, 5, 3, 7, 8},
		Single: [Count]int{80, 80, 95, 80, 80, 94, 80, 80},
		Paired: [Count]int{80, 80, 61, 80, 80, 55, 88, 80},
	}
	probe := func(origin, candidate int) q.Test {
		p := q.Test{Origin: origin, Accuracy: 85, Availability: 100}
		p.Yes[candidate] = true
		return p
	}
	tests := []q.Test{probe(3, 0), probe(3, 0), probe(6, 1), probe(7, 0)}
	saved := slices.Clone(tests)
	for _, c := range []struct {
		mode  string
		fixed bool
		want  []int
	}{
		{Single, false, []int{0, 2, 3}}, {Paired, true, []int{3, 0, 2}},
		{Grouped, false, []int{0, 3}}, {Active, true, []int{3, 0}},
	} {
		m, err := r.Start(0, 1, tests, 3, c.mode, c.fixed)
		if err != nil {
			t.Fatal(err)
		}
		for j, want := range c.want {
			if m.Next() != want {
				t.Fatalf("%s check %d chose %d, want %d", c.mode, j, m.Next(), want)
			}
			if err := m.Observe(-1); err != nil {
				t.Fatal(err)
			}
			if want == 0 && (m.Gains()[1] != 0 || (c.mode == Grouped || c.mode == Active) && m.Gains()[2] != 0) {
				t.Fatal("alias or blocked group still offers gain", c.mode)
			}
		}
		if got := m.Result(); m.Next() != -1 || got.Spent != len(c.want) || got.Pick != -1 || got.Support != 0 || !slices.Equal(saved, tests) {
			t.Fatal("reused evidence, changed the menu or learned from silence", c.mode, got)
		}
	}
	// A highly persuasive reading cannot be its own confirmation, even
	// when another question with a distinct physical ID remains in the menu.
	m, err := r.Start(0, 1, tests[:3], 3, Grouped, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Observe(1); err != nil {
		t.Fatal(err)
	}
	if got := m.Result(); m.Next() != -1 || got.Prob[0] < q.Threshold || got.Support != 1 || got.Pick != -1 {
		t.Fatal("an apparent consensus should still be unresolved", got)
	}
}
