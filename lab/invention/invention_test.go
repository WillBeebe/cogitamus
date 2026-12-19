package invention

import (
	"slices"
	"testing"
)

// Directly enumerate the possible states and all complete decision trees.
// This oracle builds actual pan masses and never uses the planner's masks,
// branch optimization, or tie-breaking logic.
func oracle(k Kit, mode string) int {
	var readings [][12]int
	for _, p := range generate(k, mode == "bare") {
		var row [12]int
		for i := range row {
			masses := k.Tare
			masses[i/3] += 6
			left, right := 0, 0
			for j, x := range [5]int{masses[0], masses[1], masses[2], masses[3], k.Weight} {
				switch p.action[j] {
				case 1:
					left += x
				case -1:
					right += x
				}
			}
			if left+2*(i%3-1) > right {
				row[i] = 1
			}
		}
		readings = append(readings, row)
	}
	best := 0
	for i, first := range readings {
		for j, right := range readings {
			if i == j {
				continue
			}
			for h, left := range readings {
				if i == h || mode == "static" && j != h {
					continue
				}
				var votes [4][4]int
				for w, b := range first {
					second := right[w]
					if b == 1 {
						second = left[w]
					}
					votes[2*b+second][w/3]++
				}
				n := 0
				for _, leaf := range votes {
					n += slices.Max(leaf[:])
				}
				best = max(best, n)
			}
		}
	}
	return best
}

func TestOptimalDecisionTree(t *testing.T) {
	for _, kit := range []Kit{
		{[4]int{14, 8, 16, 17}, 2, 0},
		{[4]int{9, 11, 9, 17}, 1, 0},
		{[4]int{10, 10, 10, 10}, 3, 3},
	} {
		for _, m := range []string{"adaptive", "bare", "static"} {
			tree, err := Design(kit, m)
			if err != nil || tree.Score != oracle(kit, m) {
				t.Fatalf("%s: %+v %v", m, tree, err)
			}
			if m == "static" && tree.Next[0] != tree.Next[1] {
				t.Fatal("second test depends on the first result")
			}
			if m == "bare" && (tree.First[4] != 0 || tree.Next[0][4] != 0 || tree.Next[1][4] != 0) {
				t.Fatal("unexpected weight")
			}
			for claim := range 4 {
				twin := kit
				twin.Claim = claim
				if got, err := Design(twin, m); err != nil || got != tree {
					t.Fatal("claim leaked into design")
				}
			}
			total, correct := 0, 0
			for a := range 2 {
				for b := range 2 {
					v, err := Evaluate(kit, tree, [2]int{a, b})
					if err != nil || v.Counts[0] != [4]int{3, 3, 3, 3} {
						t.Fatal(v, err)
					}
					for i, n := range v.Counts[2] {
						total += n
						if n > v.Counts[1][i] || v.Counts[1][i] > 3 {
							t.Fatal("reintroduced eliminated world")
						}
					}
					if v.Pick >= 0 {
						correct += v.Counts[2][v.Pick]
					}
				}
			}
			if total != 12 || correct != tree.Score {
				t.Fatal(total, correct, tree)
			}
		}
	}
}

func TestPlacementAndContradiction(t *testing.T) {
	kit := Kit{[4]int{10, 10, 10, 10}, 2, 3}
	for _, bare := range []bool{true, false} {
		seen := map[Action]bool{}
		for _, p := range generate(kit, bare) {
			if !Valid(p.action) || seen[p.action] {
				t.Fatal(p)
			}
			seen[p.action] = true
		}
		if bare && len(seen) != 18 || !bare && len(seen) != 54 {
			t.Fatal(len(seen))
		}
	}
	// With equal empty masses, observing two left tilts after a pan
	// swap is possible for an unweighed key with positive bias.
	tree := Tree{First: Action{1, -1, 0, 0}, Next: [2]Action{{-1, 1, 0, 0}, {-1, 1, 0, 0}}}
	v, err := Evaluate(kit, tree, [2]int{1, 1})
	if err != nil || v.Pick != 3 || v.Counts[2] != [4]int{0, 0, 1, 1} {
		t.Fatal(v, err)
	}
	kit.Claim = 1
	v, err = Evaluate(kit, tree, [2]int{1, 1})
	if err != nil || v.Pick != 2 {
		t.Fatal(v, err)
	}
	kit.Tare = [4]int{90, 10, 10, 10}
	v, err = Evaluate(kit, tree, [2]int{0, 0})
	if err != nil || v.Pick != -1 || v.Counts[2] != [4]int{} {
		t.Fatal(v, err)
	}
	if _, err := Evaluate(kit, tree, [2]int{1, 2}); err == nil {
		t.Fatal("nonbinary observation")
	}
	tree.Next[1] = tree.First
	if _, err := Evaluate(kit, tree, [2]int{}); err == nil {
		t.Fatal("repeated placement in the unused branch")
	}
	for _, a := range []Action{{}, {1, 0, 0, 0, -1}, {1, 1, -1, 0, 0}, {1, -1, 0, 0, 2}} {
		if Valid(a) {
			t.Fatal(a)
		}
	}
	if _, err := Design(kit, "invalid"); err == nil {
		t.Fatal("unknown policy")
	}
	if _, err := Design(Kit{}, "adaptive"); err == nil {
		t.Fatal("missing kit")
	}
}
