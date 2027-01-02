package deliberation

import "testing"

func TestPolicy(t *testing.T) {
	for n := uint64(0); n <= 100; n++ {
		for v := uint64(0); v <= n+1; v++ {
			if (Sample{n, v}).Ask() != (n < 10 || v > n/2) {
				t.Fatal(n, v)
			}
		}
	}
	for _, a := range []Finding{Missing, Clear, Protected, Unresolved} {
		for _, b := range []Finding{Missing, Clear, Protected, Unresolved} {
			probe := func(q Question) Finding {
				if q == Exact {
					return a
				}
				return b
			}
			x, y := Inspect(Adaptive, Sample{}, probe), Inspect(Both, Sample{}, probe)
			if x.Advice != y.Advice || y.Lookups != 2 || x.Lookups != 1 && a != Missing || x.Lookups != 2 && a == Missing {
				t.Fatal(x, y)
			}
			if a == Clear && x.Advice != Preserve || a == Missing && x.Advice != Preserve && x.Advice != CheckChangedScope {
				t.Fatal(x)
			}
		}
	}
	if !Inspect(Learned, Sample{20, 1}, func(Question) Finding { panic("unexpected probe") }).Skipped {
		t.Fatal("gate")
	}
}
