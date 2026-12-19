package verification

import (
	"math"
	"reflect"
	"slices"
	"testing"
)

func shiftsOf(records []Receipt) [][]Receipt {
	return slices.Collect(slices.Chunk(records, 2))
}

func TestOneDissentChangesOnlyTheQuestion(t *testing.T) {
	// Family 0 and family 1 both give the alternate a 1/12 chance.
	// Four unanimous checks are more sensitive to a dissent than 16
	// checks with 14 in agreement, even at the quieter station.
	b := Batch{{0, 4, 0}, {1, 10, 1}, {2, 1, 0}, {2, 1, 1}, {3, 1, 0}, {3, 1, 0}, {0, 1, 0}, {1, 1, 1}}
	history := slices.Concat(past(0, 4, 0), past(1, 16, 2))
	saved := slices.Clone(history)
	for _, mode := range []string{"greedy", "fill", "recent", "challenge", "humble"} {
		p, err := Reflect(shiftsOf(history), b, 2, mode)
		if err != nil || p.Support[0] != 4 || p.Support[1] != 16 || p.Prior[0] != 1.0/12 || p.Prior[0] != p.Prior[1] ||
			p.Value[0] != 0 || p.Value[1] != 0 || p.Dissent[0] != 23.0/30 || p.Dissent[1] != 19.0/36 || p.Dissent[2] != 0 {
			t.Fatal(mode, p, err)
		}
		if mode == "humble" || mode == "challenge" {
			if !slices.Equal(p.Order, []int{0, 1}) || p.Reason[0] != "challenge" || p.Reason[1] != "challenge" || p.Priority[0] != p.Dissent[0] {
				t.Fatal("wrong challenge order", p)
			}
		} else if !slices.Equal(p.Order, []int{2, 3}) || p.Reason[2] != "gain" || p.Reason[0] != "skip" || p.Priority != p.Value {
			t.Fatal("changed control", mode, p)
		}
		// Even a genuine dissent cannot overturn this station today.
		q, alt, err := Decide(p.Prior[0], b[0].Default, 1)
		if err != nil || alt || math.Abs(q-.45) > 1e-14 || !slices.Equal(history, saved) {
			t.Fatal("counterfactual contaminated current decision", q, alt, err)
		}
	}
	// A real dissent makes a check useful on the next shift.
	history = append(history, Receipt{0, 0, 1})
	next, err := Reflect(shiftsOf(history), b, 2, "humble")
	if err != nil || next.Support[0] != 5 || next.Dissent[0] != 0 || next.Value[0] <= 0 || next.Reason[0] != "gain" {
		t.Fatal("did not learn from actual receipt", next, err)
	}
}

func TestReflectionTiesAndBudget(t *testing.T) {
	// All stations share repeated evidence. Four votes can be challenged,
	// while ten unanimous votes remain decisive even after one flip.
	b := Batch{{0, 10, 0}, {1, 3, 0}, {0, 10, 0}, {2, 3, 1}, {0, 2, 1}, {0, 1, 0}, {0, 4, 1}, {0, 1, 0}}
	history := shiftsOf(slices.Concat(past(0, 10, 0), past(1, 4, 4), past(2, 4, 0)))
	for _, test := range []struct {
		mode string
		want []int
		why  string
	}{
		{"greedy", []int{}, "skip"},
		{"fill", []int{0, 2}, "fill"},
		{"recent", []int{0, 2}, "fill"},
		{"challenge", []int{1, 3}, "challenge"},
		{"humble", []int{1, 3}, "challenge"},
	} {
		for budget := 0; budget <= 2; budget++ {
			p, err := Reflect(history, b, budget, test.mode)
			if err != nil || p.Order == nil || !slices.Equal(p.Order, test.want[:min(len(test.want), budget)]) {
				t.Fatal(test, budget, p, err)
			}
			for j, why := range p.Reason {
				if slices.Contains(p.Order, j) {
					if why != test.why {
						t.Fatal(j, why, p)
					}
				} else if why != "skip" {
					t.Fatal(j, why, p)
				}
			}
		}
	}
	// Leave only one actionable station. Never buy it twice.
	b[3].Family = 0
	p, err := Reflect(history, b, 2, "humble")
	if err != nil || !slices.Equal(p.Order, []int{1, 0}) || p.Reason[0] != "fill" || p.Reason[1] != "challenge" {
		t.Fatal(p, err)
	}
}

func TestReflectionTieAcrossReasons(t *testing.T) {
	// A hypothetical 1/40 gain on 16 cases ties a real 2/5 gain on one.
	b := Batch{{0, 16, 0}, {1, 1, 1}, {0, 16, 0}, {1, 1, 0}, {1, 1, 0}, {1, 1, 0}, {1, 1, 0}, {1, 1, 0}}
	p, err := Reflect(shiftsOf(past(0, 8, 0)), b, 2, "humble")
	if err != nil || p.Priority[0] != .4 || p.Priority[1] != .4 || !slices.Equal(p.Order, []int{0, 1}) ||
		p.Reason[0] != "challenge" || p.Reason[1] != "gain" {
		t.Fatal(p, err)
	}
}

func TestReflectionWindowTracksTime(t *testing.T) {
	b, _ := sample()
	history := make([][]Receipt, RecentShifts+2)
	history[0] = past(0, 2, 0)
	history[1] = past(0, 2, 0)
	history[2] = past(1, 1, 1)
	for _, mode := range []string{"greedy", "fill", "recent", "challenge", "humble"} {
		p, err := Reflect(history, b, 2, mode)
		if err != nil || p.Support[1] != 1 {
			t.Fatal(mode, p, err)
		}
		if mode == "humble" || mode == "recent" {
			if p.Prior[0] != .5 || p.Support[0] != 0 || p.Reason[0] != "gain" {
				t.Fatal("did not age out", p)
			}
		} else if p.Prior[0] != 1.0/12 || p.Support[0] != 4 {
			t.Fatal("lost old data", mode, p)
		}
	}
	history[0][0].Family = Families
	if _, err := Reflect(history, b, 2, "humble"); err == nil {
		t.Fatal("accepted invalid expired history")
	}
}

func TestReflectionInvariance(t *testing.T) {
	b, _ := sample()
	history := slices.Concat(past(0, 5, 0), past(1, 3, 2), past(2, 11, 1), past(3, 7, 7))
	p, err := Reflect(shiftsOf(history), b, 2, "humble")
	if err != nil {
		t.Fatal(err)
	}
	slices.Reverse(history)
	for i := range history {
		history[i].Family ^= 3
		history[i].Default ^= 1
		history[i].Reference ^= 1
	}
	for i := range b {
		b[i].Family ^= 3
		b[i].Default ^= 1
	}
	renamed, err := Reflect(shiftsOf(history), b, 2, "humble")
	if err != nil || !reflect.DeepEqual(p, renamed) {
		t.Fatal("representation changed plan", p, renamed, err)
	}
	for i := range history {
		history[i].Reference ^= 1
	}
	mirror, err := Reflect(shiftsOf(history), b, 2, "humble")
	if err != nil || p.Priority != mirror.Priority || p.Reason != mirror.Reason || !slices.Equal(p.Order, mirror.Order) {
		t.Fatal("inversion changed ranking", mirror, err)
	}
	for j := range b {
		if math.Abs(p.Prior[j]+mirror.Prior[j]-1) > 1e-14 {
			t.Fatal(j, p, mirror)
		}
	}
}

func TestReflectionValidation(t *testing.T) {
	b, _ := sample()
	if _, err := Reflect(make([][]Receipt, 256), b, 2, "humble"); err != nil {
		t.Fatal(err)
	}
	bad := b
	bad[4].Load = 0
	for i, x := range []struct {
		history [][]Receipt
		batch   Batch
		budget  int
		mode    string
	}{
		{make([][]Receipt, 257), b, 2, "humble"},
		{[][]Receipt{past(1, 3, 0)}, b, 2, "humble"},
		{[][]Receipt{{{0, 0, 2}}}, b, 2, "humble"},
		{[][]Receipt{{{0, -1, 0}}}, b, 2, "humble"},
		{nil, b, -1, "humble"}, {nil, b, 3, "humble"}, {nil, b, 2, "other"}, {nil, bad, 2, "recent"},
	} {
		if _, err := Reflect(x.history, x.batch, x.budget, x.mode); err == nil {
			t.Fatal("accepted invalid input", i)
		}
	}
}
