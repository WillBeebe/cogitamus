package curiosity

import (
	"math"
	"testing"
)

func warm() Model {
	return Model{Counts: map[string]map[string]Count{"w": {"friend": {89, 98}, "sister": {9, 98}}}}
}

func TestSurpriseUsesOnlyChosenFeedback(t *testing.T) {
	m := warm()
	a := NewAdaptive(m, "w", true)
	if a.Observe("friend", false) {
		t.Fatal("single miss raised alarm")
	}
	if math.Abs(a.Surprise-math.Log(.85/.1)) > 1e-12 {
		t.Fatal("used post-answer estimate")
	}
	if a.Rate("friend") >= .9 || a.Rate("sister") != .1 || m.Rate("w", "friend") != .9 {
		t.Fatal("unrelated state changed")
	}
	for range 2 {
		a.Observe("friend", false)
	}
	if a.Scope != "role" || a.Rate("sister") != .1 || a.Rate("friend") != .2 {
		t.Fatalf("unexpected selective reset: %#v", a)
	}
	options := []Option{{Role: "friend", Names: []string{"a", "b", "c", "d"}}, {Role: "sister", Names: []string{"e", "f"}}}
	for range 3 {
		if i, probe := a.Choose(options); i != 1 || !probe {
			t.Fatal("repeated preview spent a probe")
		}
	}
	if a.turns != 3 {
		t.Fatal("unpaid observation")
	}
}

func TestCrossRoleAlarmAndStaleness(t *testing.T) {
	a := NewAdaptive(warm(), "w", true)
	for _, role := range []string{"friend", "sister", "friend", "sister"} {
		a.Observe(role, role == "sister")
	}
	if a.Scope != "witness" || a.Rate("friend") != .25 || a.Rate("sister") != .75 {
		t.Fatal("cross-topic drift was not isolated to the recent observations")
	}
	options := []Option{{Role: "friend", Names: []string{"a", "b"}}, {Role: "sister", Names: []string{"c", "d"}}}
	for _, enabled := range []bool{false, true} {
		p := NewAdaptive(warm(), "w", enabled)
		for range ProbeInterval - 1 {
			p.Observe("friend", true)
		}
		i, probe := p.Choose(options)
		if probe != enabled || (i == 1) != enabled {
			t.Fatal("wrong inspection schedule")
		}
	}
}

func TestSelectiveWindowAndProbeCosts(t *testing.T) {
	history := []Answer{{"friend", true}}
	for range 64 {
		history = append(history, Answer{"sister", true})
	}
	a := NewSelective("w", history, true)
	if a.Rate("friend") != .5 || len(a.window) != 64 {
		t.Fatal("retained expired training observation")
	}
	for range 15 {
		a.Observe("sister", true)
	}
	choices := []Option{{Role: "friend", Names: []string{"a", "b", "c", "d"}}, {Role: "sister", Names: []string{"a", "b", "c"}}}
	if i, probe := a.Choose(choices); i != 0 || !probe {
		t.Fatal("missed plausible neglected role")
	}
	choices[0].Names = choices[0].Names[:2]
	if i, probe := a.Choose(choices); i != 1 || probe {
		t.Fatal("paid for a low-value probe")
	}
	for i := range 600 {
		role := []string{"friend", "sister"}[i%2]
		a.Observe(role, i%43 < 15)
		counts := map[string]Count{}
		for _, r := range a.window {
			c := counts[r.role]
			c.Asks++
			if r.yes {
				c.Hits++
			}
			counts[r.role] = c
		}
		if len(a.window) > 64 {
			t.Fatal("unbounded history")
		}
		for role, b := range a.roles {
			if counts[role] != b.count {
				t.Fatal("count history diverged", role, i)
			}
		}
	}
}
