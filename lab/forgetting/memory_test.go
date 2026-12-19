package forgetting

import (
	"math/big"
	"math/bits"
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	s "github.com/WillBeebe/cogitamus/lab/skepticism"
	u "github.com/WillBeebe/cogitamus/lab/uncertainty"
)

func example() ([s.Teachers]u.Lesson, [s.Budget]d.Sample) {
	var lessons [s.Teachers]u.Lesson
	for i := range lessons {
		lessons[i].Model.Program = []uint16{1}
	}
	row := d.Sample{Mass: [5]int{16, 12, 14, 18, 3}, Action: d.Actions()[0]}
	return lessons, [s.Budget]d.Sample{row, row}
}

// Independent oracle for short histories, oldest bit first. Enumerate every
// partition into runs. A particular ordered run with a disagreements and
// b agreements has integrated probability 2 a! (b+1)! / (a+b+2)! under
// Beta(1,2). There is no binomial coefficient for this observed ordering.
func enumerate(history, n int) [3]int {
	if n == 0 {
		return [3]int{333333, 0, 0}
	}
	fact := func(x int) int64 {
		p := int64(1)
		for i := 2; i <= x; i++ {
			p *= int64(i)
		}
		return p
	}
	total, pred, kept, length := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	for cuts := 0; cuts < 1<<(n-1); cuts++ {
		// Ignore the common denominator 10^(n-1) of the boundary priors.
		weight := big.NewRat(1, 1)
		start := 0
		for end := 1; end <= n; end++ {
			if end < n && cuts&(1<<(end-1)) == 0 {
				weight.Mul(weight, big.NewRat(9, 1))
				continue
			}
			k := end - start
			a := bits.OnesCount(uint((history >> start) & ((1 << k) - 1)))
			weight.Mul(weight, big.NewRat(2*fact(a)*fact(k-a+1), fact(k+2)))
			if end == n {
				total.Add(total, weight)
				if cuts == 0 {
					kept.Set(weight)
				}
				length.Add(length, new(big.Rat).Mul(weight, big.NewRat(int64(k), 1)))
				// A fresh run predicts 1/3. A continuation predicts (a+1)/(k+3).
				next := big.NewRat(int64(k+3+27*(a+1)), int64(30*(k+3)))
				pred.Add(pred, new(big.Rat).Mul(weight, next))
			}
			start = end
		}
	}
	ppm := func(x *big.Rat) int {
		r := new(big.Rat).Quo(x, total)
		r.Mul(r, big.NewRat(1000000, 1))
		r.Add(r, big.NewRat(1, 2))
		return int(new(big.Int).Quo(r.Num(), r.Denom()).Int64())
	}
	return [3]int{ppm(pred), ppm(kept), ppm(length)}
}

func TestAllShortHistoriesAgainstExactPartitionSum(t *testing.T) {
	lessons, rows := example()
	for n := 0; n <= 7; n++ {
		for history := 0; history < 1<<n; history++ {
			var m Memory
			for i := 0; i <= 4*n; i++ {
				// T1 is checked every four rounds. Inspect the prior just
				// before its next purchase, with the new observation withheld.
				rows[0].Bit = (history >> (i / 4)) & 1
				p := m.Plan(i, lessons)
				v, err := m.Finish("adaptive", p, lessons, rows)
				if err != nil {
					t.Fatal(i, err)
				}
				if i != 4*n {
					continue
				}
				got := [3]int{v.Probability[0], v.Retained[0], v.Length[0]}
				if want := enumerate(history, n); got != want {
					t.Fatalf("n=%d history=%b probability, retention, length: got %v, want %v", n, history, got, want)
				}
			}
		}
	}
}

// Only T1's purchased bits differ. Alter every teacher's reported errors
// and every unchecked model in the second stream as well. The other seven
// histories and their decisions must stay identical for all 64 rounds.
func TestPaidHistoryIsLocalToEachTeacher(t *testing.T) {
	lessons, rows := example()
	for _, mode := range []string{"adaptive", "full", "four"} {
		var a, b Memory
		for i := range s.Rounds {
			p := a.Plan(i, lessons)
			picks := [2]int{2 * i % 8, (2*i + 1) % 8}
			if p.Picks != picks || p.Explore {
				t.Fatal(i, p)
			}
			other, changed := lessons, rows
			for j := range other {
				other[j].Misses = 64
				if j != picks[0] && j != picks[1] {
					other[j].Model.Weights[10] = 20
				}
			}
			if picks[0] == 0 {
				changed[0].Bit = 1
			}
			q := b.Plan(i, other)
			if q.Picks != picks {
				t.Fatal(i, q)
			}
			v, err := a.Finish(mode, p, lessons, rows)
			if err != nil {
				t.Fatal(i, err)
			}
			w, err := b.Finish(mode, q, other, changed)
			if err != nil {
				t.Fatal(i, err)
			}
			for j := 1; j < s.Teachers; j++ {
				if v.Probability[j] != w.Probability[j] ||
					v.Length[j] != w.Length[j] || v.Retained[j] != w.Retained[j] ||
					v.Reverse[j] != w.Reverse[j] || v.Seen[j] != w.Seen[j] ||
					v.Miss[j] != w.Miss[j] {
					t.Fatal(mode, i, j, "unrelated history changed")
				}
			}
			n := (i + 3) / 4
			if v.Seen[0] != n || w.Seen[0] != n || v.Miss[0] != 0 || w.Miss[0] != n {
				t.Fatal(mode, i, "wrong lifetime counts")
			}
			if picks[0] == 0 {
				if v.Reverse[0] || !w.Reverse[0] || (i == 0 && v.Probability[0] != w.Probability[0]) {
					t.Fatal(mode, i, "checked override or prior")
				}
			} else if w.Reverse[0] != (w.Probability[0] > 500000) {
				t.Fatal(mode, i, "unchecked reversal")
			}
			if mode == "adaptive" {
				continue
			}
			k := n
			if mode == "four" {
				k = min(n, 4)
			}
			retained := 0
			if k == n && n != 0 {
				retained = 1000000
			}
			if w.Length[0] != k*1000000 || w.Retained[0] != retained || w.Probability[0] != ((k+1)*1000000+(k+3)/2)/(k+3) {
				t.Fatal(mode, i, "wrong fixed memory window")
			}
		}
	}
}

// Same lifetime counts and identical last four bits. The intervening
// order alone should change the adaptive choice on an unchecked lesson.
func TestOrderDistinguishesOtherwiseIdenticalRecords(t *testing.T) {
	histories := [2]string{"000011111011", "111100001011"}
	lessons, rows := example()
	for _, mode := range []string{"adaptive", "full", "four"} {
		var m Memory
		var v Verdict
		for i := range 46 {
			p := m.Plan(i, lessons)
			if p.Picks[0] == 0 {
				for k, h := range histories {
					rows[k].Bit = int(h[i/4] - '0')
				}
			}
			var err error
			v, err = m.Finish(mode, p, lessons, rows)
			if err != nil {
				t.Fatal(i, err)
			}
		}
		if v.Seen[0] != 12 || v.Seen[1] != 12 || v.Miss[0] != 7 || v.Miss[1] != 7 {
			t.Fatal(mode, "unmatched histories")
		}
		if mode == "adaptive" {
			if !v.Reverse[0] || v.Reverse[1] {
				t.Fatal("order lost", v.Probability)
			}
		} else if v.Probability[0] != v.Probability[1] || v.Reverse[0] != v.Reverse[1] {
			t.Fatal(mode, "counts should agree")
		}
	}
}

func TestFailedPurchaseCannotChangeMemory(t *testing.T) {
	lessons, rows := example()
	rows[0].Bit = 1
	var m, clean Memory
	p := m.Plan(0, lessons)
	if _, err := m.Finish("adaptive", m.Plan(1, lessons), lessons, rows); err == nil {
		t.Fatal("accepted an out-of-turn purchase")
	}
	invalid := rows
	invalid[1].Bit = 2
	if _, err := m.Finish("adaptive", p, lessons, invalid); err == nil {
		t.Fatal("accepted invalid second observation")
	}
	for i := range 9 {
		got, err := m.Finish("adaptive", m.Plan(i, lessons), lessons, rows)
		if err != nil {
			t.Fatal(i, err)
		}
		want, err := clean.Finish("adaptive", clean.Plan(i, lessons), lessons, rows)
		if err != nil || got != want {
			t.Fatal(i, "invalid attempt changed a later decision", err)
		}
		if _, err := m.Finish("adaptive", p, lessons, rows); err == nil {
			t.Fatal("accepted a stale purchase")
		}
	}
}
