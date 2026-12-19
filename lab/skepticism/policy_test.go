package skepticism

import (
	d "github.com/WillBeebe/cogitamus/lab/discovery"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
	"testing"
)

func inputs() ([Teachers]u.Lesson, [Budget]d.Sample) {
	var lessons [Teachers]u.Lesson
	for j := range Teachers {
		lessons[j].Model.Program = []uint16{1}
	}
	row := d.Sample{Mass: [5]int{12, 12, 14, 16, 3}, Action: d.Actions()[0]}
	rows := [Budget]d.Sample{row, row}
	rows[1].Bit = 1
	return lessons, rows
}

func TestRankingUsesOnlyPurchasedHistory(t *testing.T) {
	l, rows := inputs()
	var m Memory
	for j := range Teachers {
		m.Seen[j] = 10
	}
	m.Miss = [Teachers]int{10, 8, 0, 0, 1, 5, 4, 0}
	p := m.Plan("learn", 1, l)
	if p.Picks != [2]int{5, 6} || p.Explore {
		t.Fatal(p)
	}
	if m.Plan("conflict", 1, l).Picks != [2]int{0, 1} {
		t.Fatal("conflict rank")
	}
	l[3].Misses, l[7].Misses = 63, 64
	if m.Plan("count", 1, l).Picks != [2]int{7, 3} || m.Plan("learn", 1, l) != p {
		t.Fatal("report leaked into purchased risk")
	}
	v, err := m.Finish(p, l, rows)
	if err != nil || v.Reverse != [Teachers]bool{true, true, false, false, false, false, true, false} {
		t.Fatal(v, err)
	}
	want := p.Memory
	want.Seen[5]++
	want.Seen[6]++
	want.Miss[6]++
	if m != want {
		t.Fatal("unexpected update", m)
	}
	if _, err = m.Finish(p, l, rows); err == nil || m != want {
		t.Fatal("stale purchase changed state")
	}
}

func TestBadSecondPurchaseIsAtomic(t *testing.T) {
	l, rows := inputs()
	for i := range 5 {
		var m Memory
		p := m.Plan("learn", 0, l)
		x := rows
		switch i {
		case 0:
			p.Picks[1] = p.Picks[0]
		case 1:
			p.Picks[1] = Teachers
		case 2:
			x[1].Mass[3] = 26
		case 3:
			x[1].Bit = 2
		case 4:
			x[1].Action = [5]int{}
		}
		if _, err := m.Finish(p, l, x); err == nil || m != (Memory{}) {
			t.Fatal("invalid purchase charged", i)
		}
	}
}

func TestCoverageAndOverride(t *testing.T) {
	l, rows := inputs()
	var visits [Teachers]int
	var m Memory
	for i := range Rounds {
		p := m.Plan("learn", i, l)
		if p.Explore != (i%2 == 0) || p.Picks[0] == p.Picks[1] {
			t.Fatal(p)
		}
		if p.Explore {
			visits[p.Picks[0]]++
		}
		v, err := m.Finish(p, l, rows)
		if err != nil || v.Reverse[p.Picks[0]] || !v.Reverse[p.Picks[1]] {
			t.Fatal(v, err)
		}
	}
	for _, v := range visits {
		if v != 4 {
			t.Fatal(visits)
		}
	}
}
