package discovery_test

import (
	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"slices"
	"testing"
)

func TestCheckpoint(t *testing.T) {
	source := d.Model{-30000, 30000, -1, 1, 0, 3, 4, -5, 6, 7, -8}
	tok, err := source.Tokens()
	if err != nil || !slices.Equal(tok, []uint16{1, 60001, 30000, 30002, 30001, 30004, 30005, 29996, 30007, 30008, 29993}) {
		t.Fatal(tok, err)
	}
	if got, err := d.Decode(tok); err != nil || got != source {
		t.Fatal(got, err)
	}
	for _, bad := range [][]uint16{nil, tok[:10], append(slices.Clone(tok), 1), append([]uint16{0}, tok[1:]...), append([]uint16{60002}, tok[1:]...)} {
		if _, err := d.Decode(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	for _, x := range []int{-30001, 30001} {
		if _, err := (d.Model{x}).Tokens(); err == nil {
			t.Fatal("encoded", x)
		}
	}
}

func TestLearningUsesOnlyStandards(t *testing.T) {
	b := sim.Bench{Seed: 123, Sensor: sim.Instrument(123)}
	data := b.Calibration(256)
	b.Masses = [5]int{10, 11, 12, 19, 2}
	if !slices.Equal(data, b.Calibration(256)) {
		t.Fatal("calibration depends on the unknown load")
	}
	original := slices.Clone(data)
	m := d.Train(d.Model{}, data)
	if !slices.Equal(data, original) || m == (d.Model{}) || m != d.Train(m, nil) {
		t.Fatal("bad update")
	}
	for i := range data {
		data[i].Bit ^= 1
	}
	reversed := d.Train(d.Model{}, data)
	for i := range m {
		if reversed[i] != -m[i] {
			t.Fatal("flipping all bits should negate the learned weights")
		}
	}
	b.Seed++
	correct := 0
	for _, s := range b.Calibration(256) {
		if (m.Score(s.Mass, s.Action) > 0) == (s.Bit == 1) {
			correct++
		}
	}
	if correct < 220 {
		t.Fatal("failed on independent standards", correct)
	}
}

// Compare the optimized search with explicit enumeration of all 151,686
// conditional experiments. Independently simulate the four transcripts.
func TestPlanAgainstEnumeration(t *testing.T) {
	actions := d.Actions()
	if len(actions) != 54 {
		t.Fatal(len(actions))
	}
	k := inv.Kit{Tare: [4]int{10, 12, 16, 9}, Weight: 4, Claim: 2}
	b := sim.Bench{Sensor: sim.Instrument(193), Seed: 84}
	for _, m := range []d.Model{{}, d.Train(d.Model{}, b.Calibration(32)), d.Train(d.Model{}, b.Calibration(256))} {
		scores := make(map[inv.Action][4]int)
		for _, a := range actions {
			scores[a] = d.Predict(k, m, a)
		}
		best := inv.Tree{}
		margin := -1
		for _, a := range actions {
			for _, b := range actions {
				if a == b {
					continue
				}
				for _, c := range actions {
					if a == c {
						continue
					}
					next := [2]inv.Action{b, c}
					var used [4]bool
					count, total := 0, 0
					for key, u := range scores[a] {
						bit := 0
						if u > 0 {
							bit = 1
						} else {
							u = -u
						}
						v := scores[next[bit]][key]
						idx := bit * 2
						if v > 0 {
							idx++
						} else {
							v = -v
						}
						if !used[idx] {
							count++
							used[idx] = true
						}
						total += min(u, v)
					}
					if count > best.Score || count == best.Score && total > margin {
						best = inv.Tree{First: a, Next: next, Score: count}
						margin = total
					}
				}
			}
		}
		got := d.Design(k, m)
		if got != best {
			t.Fatal(got, best)
		}
		correct := 0
		for key, u := range scores[got.First] {
			var readings [2]int
			if u > 0 {
				readings[0] = 1
			}
			if scores[got.Next[readings[0]]][key] > 0 {
				readings[1] = 1
			}
			v := d.Evaluate(k, m, got, readings)
			if v.Counts[2][key] != 1 {
				t.Fatal("excluded possible key")
			}
			if v.Pick == key {
				correct++
			}
		}
		if correct != best.Score {
			t.Fatal(correct, best)
		}
		if m == (d.Model{}) {
			if d.Evaluate(k, m, got, [2]int{}).Pick != k.Claim || d.Evaluate(k, m, got, [2]int{1, 0}).Pick != -1 {
				t.Fatal("bad tie or impossible result")
			}
		}
	}
}

// A compatible checkpoint predicts every standard correctly. With the
// opposite sign and a large margin, no short continuation can repair it.
func TestRevise(t *testing.T) {
	var rows [32]d.Sample
	for i := range rows {
		rows[i] = d.Sample{Mass: [5]int{8, 9, 10, 11, 4}, Action: inv.Action{1, -1, 0, 0, 0}, Bit: 1}
	}
	for _, tc := range []struct {
		src  d.Model
		want string
	}{
		{d.Model{10000}, "keep"}, {d.Model{}, "update"}, {d.Model{-10000}, "reset"},
	} {
		got, how := d.Revise(tc.src, rows)
		if how != tc.want || got.Score(rows[0].Mass, rows[0].Action) <= 0 {
			t.Fatal(got, how)
		}
		if how == "keep" && got != tc.src {
			t.Fatal("changed a perfect prior")
		}
		if how == "reset" && got != d.Train(d.Model{}, rows[:]) {
			t.Fatal("failed to discard prior")
		}
	}
}
