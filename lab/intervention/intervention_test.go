package intervention

import "testing"

// The number of one bits specifies both polarity and strength. Two and
// six are the weakest decisive votes; three through five are inconclusive.
func votesWithOnes(n int) (r Row) {
	for i := range n {
		r[i] = 1
	}
	return r
}

func checkChoice(t *testing.T, screen Screen, want [Knobs]int, knob int) {
	t.Helper()
	if got, err := Scores(screen); err != nil || got != want {
		t.Fatalf("scores %v, error %v, want %v", got, err, want)
	}
	if got, err := Choose(screen); err != nil || got != knob {
		t.Fatalf("chose %d, error %v, want %d", got, err, knob)
	}
}

func TestScreenRequiresStableDefaultsAndStrongReversal(t *testing.T) {
	var s Screen
	checkChoice(t, s, [Knobs]int{}, 1)
	no, yes := votesWithOnes(2), votesWithOnes(6)
	weakNo, weakYes := votesWithOnes(3), votesWithOnes(5)
	s[0] = [6]Row{no, no, weakYes, yes, no, yes}
	s[1] = [6]Row{yes, yes, weakNo, no, yes, no}
	// Neither disagreement between defaults nor a weak default can
	// establish a reference for comparing any knob.
	s[2] = [6]Row{no, yes, yes, yes, yes, yes}
	s[3] = [6]Row{weakNo, no, yes, yes, yes, yes}
	s[4] = [6]Row{no, weakNo, yes, yes, yes, yes}
	checkChoice(t, s, [Knobs]int{0, 2, 0, 2}, 2)
	s[ScreenN-1][5] = yes
	checkChoice(t, s, [Knobs]int{0, 2, 0, 3}, 4)
}

func TestIndependentConfirmationBoundaries(t *testing.T) {
	no, yes := votesWithOnes(2), votesWithOnes(6)
	for _, tc := range []struct {
		reversals, replicated int
		exposed               bool
	}{
		{0, 0, false},
		{7, 7, false}, // perfect replication, insufficient evidence
		{8, 8, true},
		{11, 8, false}, // just below three quarters
		{12, 9, true},  // exactly three quarters
		{64, 47, false},
		{64, 48, true},
	} {
		var c Confirmation
		for i := range tc.reversals {
			c[i] = [4]Row{no, no, yes, votesWithOnes(5)}
			if i < tc.replicated {
				c[i][3] = yes
			}
		}
		got, err := Verify(c)
		if err != nil || got.Stable != ConfirmN || got.Reversals != tc.reversals ||
			got.Replicated != tc.replicated || got.Exposed != tc.exposed {
			t.Fatalf("confirmation %+v, error %v, want %+v", got, err, tc)
		}
	}
}

func TestUnknownPolarityAndPersistentCommonFlip(t *testing.T) {
	no, yes := votesWithOnes(2), votesWithOnes(6)
	var s Screen
	var c Confirmation
	for i := range 10 {
		s[i][4] = yes
		c[i] = [4]Row{yes, yes, no, no}
	}
	c[10] = [4]Row{yes, no, no, no} // unstable defaults
	c[11] = [4]Row{yes, votesWithOnes(5), no, no}
	c[12] = [4]Row{yes, yes, votesWithOnes(3), no} // B alone cannot count
	c[13] = [4]Row{yes, yes, no, yes}              // A alone does not replicate
	for pass := range 2 {
		checkChoice(t, s, [Knobs]int{0, 0, 10, 0}, 3)
		got, err := Verify(c)
		if err != nil || got.Stable != ConfirmN-2 || got.Reversals != 11 ||
			got.Replicated != 10 || !got.Exposed {
			t.Fatalf("pass %d: %+v, error %v", pass, got, err)
		}
		// Inverting every view of selected targets preserves all evidence
		// about the intervention, even if the true answer stays unchanged.
		for i := range s {
			if i%3 != 0 {
				for j := range s[i] {
					for k := range s[i][j] {
						s[i][j][k] ^= 1
					}
				}
			}
		}
		for i := range c {
			if i%2 == 0 {
				for j := range c[i] {
					for k := range c[i][j] {
						c[i][j][k] ^= 1
					}
				}
			}
		}
	}
}

func TestNonBinaryReadingsRejectedEvenOnIgnoredTargets(t *testing.T) {
	for _, bad := range []int{-1, 2} {
		for view := range 6 {
			var s Screen
			s[ScreenN-1][1] = votesWithOnes(8)
			s[ScreenN-1][view][Count-1] = bad
			if _, err := Scores(s); err == nil {
				t.Errorf("screen accepted %d in view %d", bad, view)
			}
			if _, err := Choose(s); err == nil {
				t.Errorf("chose from non-binary view %d", view)
			}
		}
		for view := range 4 {
			var c Confirmation
			c[ConfirmN-1][1] = votesWithOnes(8)
			c[ConfirmN-1][view][Count-1] = bad
			if _, err := Verify(c); err == nil {
				t.Errorf("confirmation accepted %d in view %d", bad, view)
			}
		}
	}
}
