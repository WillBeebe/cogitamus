package trust

import (
	"math"
	"testing"
)

func TestOnlyVerifiedOriginsLearn(t *testing.T) {
	var m Model
	claims := []Claim{{1, 0, 2}, {0, 0, 2}, {2, 2, 1}}
	if err := m.Learn(1, claims, 2); err != nil {
		t.Fatal(err)
	}
	if m.Rate(1, 0) != 0.75 || m.Rate(1, 2) != 0.50 || m.Rate(1, 1) != 2.0/3 || m.Rate(0, 0) != 2.0/3 {
		t.Fatalf("expected one hit for the origin, one miss, no credit for the relay or other topics: %+v", m)
	}
	saved := m
	for _, strategy := range []string{Learned, Uniform, Global, RandomCheck, Always, Blind, Majority, First, NoCheck} {
		v, err := m.Resolve(1, claims, strategy)
		if err != nil || v.Pick < 0 || v.Pick >= Choices || v.Confidence != v.Prob[v.Pick] {
			t.Fatalf("%s: %+v, %v", strategy, v, err)
		}
		sum := 0.0
		for _, p := range v.Prob {
			if !(0 <= p && p <= v.Confidence) {
				t.Fatalf("%s: invalid posterior %+v", strategy, v)
			}
			sum += p
		}
		if math.Abs(sum-1) > 1e-12 {
			t.Fatalf("%s: probability mass %g", strategy, sum)
		}
	}
	if m != saved {
		t.Fatal("inferring a verdict changed trust")
	}
}

func TestAnEchoIsOneObservation(t *testing.T) {
	var m Model
	pair := Pair{{0, 0, 1}, {1, 0, 1}}
	one, _ := m.Resolve(0, pair[:1], Learned)
	echo, err := m.Resolve(0, pair[:], Learned)
	if err != nil || echo != one || math.Abs(one.Confidence-2.0/3) > 1e-12 {
		t.Fatalf("echo %+v vs one %+v", echo, one)
	}
	blind, _ := m.Resolve(0, pair[:], Blind)
	pair[1].Origin = 1
	independent, _ := m.Resolve(0, pair[:], Learned)
	if independent != blind || math.Abs(independent.Confidence-8.0/9) > 1e-12 {
		t.Fatalf("independent %+v vs blind %+v", independent, blind)
	}
}

func TestFollowupDependsOnTopicAndProvenance(t *testing.T) {
	var m Model
	for range 4 {
		if err := m.Learn(0, []Claim{{0, 0, 2}, {4, 4, 1}}, 1); err != nil {
			t.Fatal(err)
		}
	}
	saved := m
	conflict := Pair{{0, 0, 2}, {1, 1, 1}}
	agreement := Pair{{0, 0, 2}, {1, 1, 2}}
	echo := Pair{{0, 0, 2}, {1, 0, 2}}
	origins := [Sources]int{0, 1, 0, 3, 4}
	for _, tc := range []struct {
		topic    int
		pair     Pair
		strategy string
		want     Plan
	}{
		{0, conflict, Learned, Plan{4, true, false}},
		{1, conflict, Learned, Plan{3, true, false}},
		{1, conflict, Global, Plan{4, true, false}},
		{0, conflict, RandomCheck, Plan{3, true, false}},
		{0, conflict, NoCheck, Plan{-1, true, false}},
		{0, conflict, Majority, Plan{2, true, false}},
		{0, agreement, Learned, Plan{-1, false, false}},
		{0, agreement, Always, Plan{4, false, false}},
		{0, echo, Learned, Plan{4, false, true}},
		{0, echo, Blind, Plan{-1, false, true}},
	} {
		directory := origins
		directory[1] = tc.pair[1].Origin
		got, err := m.Decide(tc.topic, directory, tc.pair, tc.strategy)
		if err != nil || got != tc.want {
			t.Errorf("%+v: got %+v, %v", tc, got, err)
		}
	}
	first, _ := m.Resolve(0, conflict[:], First)
	learned, _ := m.Resolve(0, conflict[:], Learned)
	if first.Pick != 2 || learned.Pick != 1 {
		t.Fatalf("first %+v, learned %+v", first, learned)
	}
	if saved != m {
		t.Fatal("planning changed trust")
	}
}

func TestRejectInconsistentEvidenceAtomically(t *testing.T) {
	var m Model
	for _, reports := range [][]Claim{
		nil, {{0, 0, Choices}}, {{0, -1, 0}}, {{Sources, 0, 0}},
		{{0, 0, 0}, {0, 0, 0}}, {{0, 0, 0}, {1, 0, 1}},
		{{0, 1, 1}, {1, 2, 1}}, {{1, 2, 1}, {0, 1, 1}},
		{{0, 0, 0}, {1, 1, 0}, {2, 2, 0}, {3, 3, 0}},
	} {
		if m.Learn(0, reports, 0) == nil {
			t.Errorf("learned from %+v", reports)
		}
		if _, err := m.Resolve(0, reports, Learned); err == nil {
			t.Errorf("accepted %+v", reports)
		}
	}
	pair := Pair{{0, 0, 1}, {1, 1, 2}}
	if _, err := m.Decide(0, [Sources]int{0, 1, 2, 3, 4}, pair, "unknown"); err == nil {
		t.Error("accepted unknown policy")
	}
	for _, directory := range [][Sources]int{{0, 1, 3, 2, 4}, {0, 0, 2, 3, 4}, {0, 1, 2, 3, Sources}} {
		if _, err := m.Decide(0, directory, pair, Learned); err == nil {
			t.Errorf("accepted %v", directory)
		}
	}
	if m.Learn(Topics, pair[:], 0) == nil || m.Learn(0, pair[:], Choices) == nil || m != (Model{}) {
		t.Fatal("invalid calibration changed trust")
	}
}
