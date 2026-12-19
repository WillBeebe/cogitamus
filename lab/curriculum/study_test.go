package main

import (
	"math"
	"testing"

	c "github.com/WillBeebe/cogitamus/base/curriculum"
	"github.com/WillBeebe/cogitamus/base/memoria"
)

// Reconstruct each handoff from just the purchased events. In particular,
// the blank planner and the consolidator start from different priors.
func TestMatchedPractice(t *testing.T) {
	if generations != 8 || c.Budget != 12 {
		t.Fatal("changed the 96-reading budget")
	}
	f := newFactory(conditions[0], 0)
	donor := newFactory(conditions[0], 1)
	var borrowed schedule
	train(donor, atlas, &borrowed, nil)
	var logs [policies][generations]chapter
	var histories [policies]lineage
	differentBit := false
	for policy := range policies {
		var plan schedule
		if policy == yoked {
			plan = borrowed
		}
		h := train(f, policy, &plan, &logs[policy])
		histories[policy] = h
		if h[0] != c.Uniform() {
			t.Fatal("nonuniform initial knowledge", policy)
		}
		for g, ch := range logs[policy] {
			if ch.Generation != g+1 || len(ch.Steps) != 12 {
				t.Fatalf("wrong budget at policy %d generation %d", policy, g)
			}
			parent := h[g]
			if policy == reset {
				parent = c.Uniform()
			}
			// At handoff, only the prior and the recipient's evidence
			// are available. The policy's private sensor state is gone.
			tape, other := f.practice(g), donor.practice(g)
			var paid [12]memoria.Event
			var seen [2][9]bool
			for i, s := range ch.Steps {
				cell := 3*s.X + s.Y
				if uint(s.X) >= 3 || uint(s.Y) >= 3 || s.Bit != tape[i][cell] {
					t.Fatalf("nonlocal measurement at policy %d generation %d step %d", policy, g, i)
				}
				paid[i] = s.Event
				switch policy {
				case balanced:
					if seen[i/9][cell] {
						t.Fatal("balanced practice repeated a cell within a permutation")
					}
					seen[i/9][cell] = true
				case yoked:
					if cell != borrowed[g][i] {
						t.Fatal("recipient deviated from donor's planned settings")
					}
					differentBit = differentBit || s.Bit != other[i][cell]
				case atlas:
					if plan[g][i] != cell {
						t.Fatal("the donor tape disagrees with its actual settings")
					}
				case blind:
					if s != logs[reset][g].Steps[i] {
						t.Fatal("inherited state affected the blank planner")
					}
				case cold:
					if s.Event != logs[random][g].Steps[i].Event {
						t.Fatal("discarded training had a different random schedule")
					}
				}
			}
			counts, err := memoria.Events(paid[:])
			if err != nil {
				t.Fatal(err)
			}
			pin, err := memoria.PinEvents(ch.Room, "", counts)
			if err != nil || pin != ch.Pin {
				t.Fatal("room does not describe exactly the twelve observations")
			}
			want, err := c.Consolidate(parent, counts)
			if policy == cold {
				want = c.Uniform()
			}
			if err != nil || ch.Prior != display(parent) || ch.After != want || h[g+1] != want {
				t.Fatalf("handoff includes information beyond the measurements at policy %d generation %d", policy, g)
			}
		}
	}
	if !differentBit || histories[blind] == histories[reset] || histories[atlas][1] != histories[blind][1] {
		t.Fatal("control cases failed to isolate inherited information from acquisition")
	}
}

// Flip a single held-out answer. Only that prediction's squared error and
// hit may change. Recover the probability from the change in total error
// and compare with a fresh reader that saw just the four corner readings.
func TestScoringIsolation(t *testing.T) {
	if units != 8 || calibration != 4 || len(tests) != 16 {
		t.Fatal("unexpected assessment budget")
	}
	f := newFactory(conditions[2], 7)
	prior := train(f, atlas, nil, nil)[generations]
	set := f.assessments()
	for i := range set {
		set[i].outcomes = [16]int{}
	}
	before := set
	zero := evaluate(prior, &set)
	var expected score
	for i, test := range set {
		m, err := c.New(prior)
		if err != nil {
			t.Fatal(err)
		}
		for j, e := range test.corners {
			if 3*e.X+e.Y != [4]int{0, 2, 6, 8}[j] || m.Observe(e) != nil {
				t.Fatal("calibration used a noncorner or invalid observation")
			}
		}
		for j := range test.outcomes {
			x, y := float64(j/4)*.5-.75, float64(j%4)*.5-.75
			l := c.Dials(x, y)
			p := math.Round(m.Forecast(&l)*1e9) / 1e9
			expected.loss += p * p / (units * 16)
			delta := -1
			if p >= .5 {
				delta = 1
			} else {
				expected.hits++
			}
			flip := set
			flip[i].outcomes[j] = 1
			one := evaluate(prior, &flip)
			got := (1 + (zero.loss-one.loss)*(units*16)) / 2
			if !(math.Abs(got-p) < 1e-10) || one.hits-zero.hits != delta {
				t.Fatalf("unit %d cell %d recovered probability %g, want %g", i, j, got, p)
			}
		}
	}
	if set != before || zero.hits != expected.hits || !(math.Abs(zero.loss-expected.loss) < 1e-12) {
		t.Fatal("assessment mutated inputs or did not equally weight every forecast")
	}
}

func TestPairedDonorInterval(t *testing.T) {
	var diff [worlds]float64
	for i := range diff {
		if i%2 == 0 {
			diff[i] = .5
		} else {
			diff[i] = -.25
		}
	}
	// Every reciprocal donor pair has the same mean, while the marginal
	// families differ. Treating donors as independent would give a width.
	if paired(diff, true) != (interval{.125, .125, .125}) || paired(diff, false).Low >= .125 {
		t.Fatal("reciprocal donor dependence lost")
	}
}
