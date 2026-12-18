package investigation

import (
	"math"
	"slices"
	"testing"
)

func probe(origin, candidate, accuracy int) Test {
	p := Test{Origin: origin, Accuracy: accuracy, Availability: 100}
	p.Yes[candidate] = true
	return p
}

func mustInquiry(t *testing.T, policy string, budget int, tests ...Test) *Inquiry {
	t.Helper()
	m, err := New(0, 1, tests, budget, policy)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func observe(t *testing.T, m *Inquiry, index, answer int) Result {
	t.Helper()
	if n := m.Next(); n != index {
		t.Fatalf("expected test %d, chose %d, state %+v", index, n, m.Result())
	}
	if err := m.Observe(answer); err != nil {
		t.Fatal(err)
	}
	return m.Result()
}

func TestNextQuestionDependsOnEvidence(t *testing.T) {
	// Prior and menu are identical. Only the first reading differs.
	menu := []Test{probe(1, 0, 95), probe(2, 1, 86), probe(3, 0, 85)}
	for _, tc := range []struct {
		policy       string
		answer, want int
	}{
		{Active, 0, 1}, {Active, 1, 2}, {Static, 0, 1}, {Static, 1, 1},
	} {
		m := mustInquiry(t, tc.policy, 2, menu...)
		got := observe(t, m, 0, tc.answer)
		if m.Next() != tc.want || got.Pick != -1 {
			t.Errorf("%+v next=%d result=%+v", tc, m.Next(), got)
		}
		if tc.answer == 1 && math.Abs(got.Prob[0]-.4275/.455) > 1e-8 {
			t.Errorf("one highly convincing reading: %+v", got)
		}
	}
}

func TestSharedOriginAndBudget(t *testing.T) {
	p, q := probe(1, 1, 95), probe(2, 1, 90)
	m := mustInquiry(t, Active, 3, p, p, q)
	a := observe(t, m, 0, 1)
	if a.Pick != -1 || a.Support != 1 || m.Gains()[1] != 0 {
		t.Fatal("copy counted", a)
	}
	b := observe(t, m, 2, 1)
	if b.Support != 2 || b.Pick != 1 || b.Spent != 2 || m.Next() != -1 {
		t.Fatal("independent confirmation", b)
	}
	blind := mustInquiry(t, Blind, 3, p, p, q)
	observe(t, blind, 0, 1)
	if blind.Next() != 1 {
		t.Fatal("blind control used provenance")
	}

	p.Availability = 95
	m = mustInquiry(t, Active, 1, p, p, q)
	prior := m.Result()
	missed := observe(t, m, 0, -1)
	if missed.Prob != prior.Prob || missed.Spent != 1 || missed.Support != 0 || m.Next() != -1 || m.Observe(1) == nil {
		t.Fatal("silence should cost one test without changing the odds", missed)
	}
}

func TestUnresolvedAndUnexpectedOutcomes(t *testing.T) {
	// The test only separates the third hypothesis from the original pair.
	for _, tc := range []struct{ a, b, want int }{
		{0, 0, -1}, {0, 1, -1}, {1, 1, 2},
	} {
		m := mustInquiry(t, Active, 2, probe(1, 2, 95), probe(2, 2, 95))
		observe(t, m, 0, tc.a)
		r := observe(t, m, 1, tc.b)
		if r.Pick != tc.want || r.Prob[0] != r.Prob[1] {
			t.Fatal(tc, r)
		}
	}
	// Two weak readings are insufficient even if both favor the same name.
	m := mustInquiry(t, Active, 2, probe(1, 1, 60), probe(2, 1, 60))
	observe(t, m, 0, 1)
	if r := observe(t, m, 1, 1); r.Support != 2 || r.Pick != -1 {
		t.Fatal(r)
	}
}

func TestFixedBudgetCanOverturnEarlyVerdict(t *testing.T) {
	// Two noisy readings favor the wrong name. Only the fixed control
	// spends the last question, which exposes the conflict.
	menu := []Test{probe(1, 1, 90), probe(2, 1, 90), probe(3, 1, 90)}
	m, err := NewFixed(0, 1, menu, 3, Active)
	if err != nil {
		t.Fatal(err)
	}
	early := mustInquiry(t, Active, 3, menu...)
	for _, model := range []*Inquiry{m, early} {
		observe(t, model, 0, 1)
		if r := observe(t, model, 1, 1); r.Pick != 1 {
			t.Fatal(r)
		}
	}
	if early.Next() != -1 {
		t.Fatal("active policy ignored stop condition")
	}
	if r := observe(t, m, 2, 0); r.Pick != -1 || r.Spent != 3 {
		t.Fatal(r)
	}
}

func TestSkipImpossibleOrRepeatedEvidence(t *testing.T) {
	p := probe(1, 0, 95)
	p.Availability = 90
	absent := probe(2, 0, 99)
	absent.Availability = 0
	constant := Test{Origin: 3, Accuracy: 99, Availability: 100}
	m := mustInquiry(t, Active, 5, absent, constant, p, p, probe(4, 1, 80))
	observe(t, m, 2, -1)
	if m.Next() != 4 || !slices.Equal(m.Gains()[:4], []float64{0, 0, 0, 0}) {
		t.Fatal("a missing observation left a duplicate or uninformative test eligible")
	}
}

func TestExpectedGainAndInvalidObservations(t *testing.T) {
	p, q := probe(1, 0, 90), probe(2, 0, 90)
	p.Availability = 50
	m := mustInquiry(t, Active, 2, p, q)
	gains := m.Gains()
	h := func(x float64) float64 { return -x*math.Log2(x) - (1-x)*math.Log2(1-x) }
	// With P(H0)=.45 and a symmetric 10% error rate, P(yes)=.46.
	if math.Abs(gains[1]-(h(.46)-h(.1))) > 1e-8 || math.Abs(gains[0]*2-gains[1]) > 1e-8 || m.Next() != 1 {
		t.Fatal(gains)
	}
	if mustInquiry(t, First, 1, p, q).Next() != 0 {
		t.Fatal("first eligible control")
	}
	saved := m.Result()
	for _, bad := range []int{-2, 2} {
		if m.Observe(bad) == nil || m.Result() != saved || !slices.Equal(m.Gains(), gains) {
			t.Fatal("invalid reading changed state", bad)
		}
	}
	if m := mustInquiry(t, Active, 0, p); m.Next() != -1 || m.Observe(1) == nil {
		t.Fatal("zero budget")
	}
}

func TestRejectInvalidMenus(t *testing.T) {
	p := probe(1, 1, 90)
	for _, bad := range []Test{probe(0, 1, 90), probe(2, 1, 50), probe(2, 1, 100), probe(1, 0, 90), probe(1, 1, 85), {Origin: 2, Accuracy: 95, Availability: 101}} {
		if _, err := New(0, 1, []Test{p, bad}, 2, Active); err == nil {
			t.Errorf("accepted invalid test %+v", bad)
		}
	}
	for _, tc := range []struct {
		a, b, budget int
		policy       string
	}{
		{0, 0, 1, First}, {-1, 1, 1, Active}, {0, 3, 1, Active}, {0, 1, -1, Active}, {0, 1, 2, Active}, {0, 1, 1, "unknown"},
	} {
		if _, err := New(tc.a, tc.b, []Test{p}, tc.budget, tc.policy); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
}
