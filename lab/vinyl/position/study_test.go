package position

import (
	"encoding/json"
	"math"
	"os"
	"reflect"
	"slices"
	"testing"
)

func TestPositionReplay(t *testing.T) {
	raw, err := os.ReadFile("results.json")
	if err != nil {
		t.Fatal(err)
	}
	var saved []Result
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	got, err := Study("score/memoria")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 || len(saved) != 6 {
		t.Fatalf("want six trials, got %d live and %d saved", len(got), len(saved))
	}
	for i, r := range got {
		want := saved[i]
		if len(r.Arms) != 3 || len(want.Arms) != 3 || len(r.Reference) != frames*block {
			t.Fatalf("trial %d has incomplete audio or missing arms", i)
		}
		if r.Scenario != want.Scenario || r.StartMS != want.StartMS || r.Speed != want.Speed ||
			r.LaterSpeed != want.LaterSpeed || r.FirstCorrect != want.FirstCorrect ||
			!reflect.DeepEqual(r.Lock, want.Lock) || !reflect.DeepEqual(r.Stylus, want.Stylus) {
			t.Errorf("trial %d disagrees with saved scenario or lock timing", i)
		}
		if r.Lock == nil || r.Stylus == nil || r.FirstCorrect != (i < 5) {
			t.Fatalf("unexpected first lock on %s", r.Scenario)
		}
		if i < 5 && *r.Stylus-*r.Lock != 900 {
			t.Errorf("%s: expected a 900 ms difference between searches", r.Scenario)
		}
		for k, a := range r.Arms {
			w := want.Arms[k]
			if len(a.Output) != len(r.Reference) {
				t.Fatalf("%s %s: truncated output", r.Scenario, a.Name)
			}
			// Keep the discrete evidence exact across floating-point implementations.
			if a.Name != w.Name || a.Located != w.Located || a.ExactPosition != w.ExactPosition ||
				a.Identical != w.Identical || !(math.Abs(a.Corr-w.Corr) <= 1e-8 && math.Abs(a.Later-w.Later) <= 1e-8) {
				t.Errorf("%s %s: got %d recalled, %d exact positions, %d identical blocks, r=%g, later r=%g",
					r.Scenario, a.Name, a.Located, a.ExactPosition, a.Identical, a.Corr, a.Later)
			}
			if k == 0 && (a.Located != 0 || a.ExactPosition != 0) {
				t.Errorf("%s: reader without memory claimed a song position", r.Scenario)
			}
			// Until a unique decision, all three readers must emit the same optical fallback.
			n := *r.Lock / 20 * block
			if !slices.Equal(a.Output[:n], r.Arms[0].Output[:n]) {
				t.Errorf("%s %s: used recall during search", r.Scenario, a.Name)
			}
		}
	}
	t.Run("ambiguous passage", func(t *testing.T) {
		a, b := got[2], got[3]
		n := 75 * block
		if a.StartMS == b.StartMS || !slices.Equal(a.Reference[:n], b.Reference[:n]) ||
			slices.Equal(a.Reference[n:n+block], b.Reference[n:n+block]) {
			t.Fatal("fixture must have two addresses with exactly 75 shared blocks")
		}
		if *a.Lock != 1500 || *b.Lock != 1500 {
			t.Fatal("reader must wait for the first distinguishing block")
		}
	})
	t.Run("speed change", func(t *testing.T) {
		r := got[4]
		fixed, tracking := r.Arms[1], r.Arms[2]
		if *r.Lock != 20 || r.Speed != 1 || r.LaterSpeed != .975 || fixed.ExactPosition != 99 ||
			math.Abs(fixed.Later) > .01 || tracking.Later < .999 || tracking.ExactPosition != tracking.Located {
			t.Fatal("expected the fixed clock to drift and video to follow the slower score")
		}
	})
	t.Run("wrong record", func(t *testing.T) {
		r := got[5]
		learn, fixed, tracking := r.Arms[0], r.Arms[1], r.Arms[2]
		if *r.Lock != 380 || r.FirstCorrect || fixed.Located != 181 || tracking.Located != 1 {
			t.Fatal("expected the original false lock and exactly one wrong block with tracking")
		}
		firstFallback := (*r.Lock/20 + 1) * block
		if !slices.Equal(tracking.Output[firstFallback:], learn.Output[firstFallback:]) {
			t.Fatal("video reader did not return to the optical fallback")
		}
	})
}
