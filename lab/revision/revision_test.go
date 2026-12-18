package revision

import (
	"slices"
	"testing"
)

func mustMind(t *testing.T, id int, rules []Rule, local ...int) *Mind {
	t.Helper()
	m, err := New(id, rules, local)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func requirePatch(t *testing.T, got []Patch, to, version int, drop, add []int) {
	t.Helper()
	if len(got) != 1 || got[0].To != to || got[0].Version != version || !slices.Equal(got[0].Drop, drop) || !slices.Equal(got[0].Add, add) {
		t.Fatalf("wanted one patch to %d v%d -%v +%v, got %+v", to, version, drop, add, got)
	}
}

func TestConsequenceChain(t *testing.T) {
	// Withdrawing 1 ungrounds the 12↔13 cycle. The second proof of 14
	// survives. Fact 15 is reachable but was never established.
	a := mustMind(t, 1, []Rule{
		{[]int{1, 2}, 10}, {[]int{3, 2}, 11}, {[]int{10}, 12}, {[]int{12}, 13},
		{[]int{13}, 12}, {[]int{13}, 14}, {[]int{4}, 14}, {[]int{12, 99}, 15},
	}, 1, 2, 4, 77)
	b := mustMind(t, 2, []Rule{{[]int{10, 20}, 21}, {[]int{11, 20}, 22}}, 20)
	c := mustMind(t, 3, nil)
	// The observer has heard only unchanged claims.
	if _, err := a.Share(4, []int{14, 77}); err != nil {
		t.Fatal(err)
	}
	ab, err := a.Share(2, []int{10, 11, 14})
	if err != nil {
		t.Fatal(err)
	}
	requirePatch(t, []Patch{ab}, 2, 1, nil, []int{10, 14})
	if _, err = b.Receive(1, ab); err != nil {
		t.Fatal(err)
	}
	bc, err := b.Share(3, []int{21, 22})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Receive(2, bc); err != nil || !slices.Equal(c.Beliefs(), []int{21}) {
		t.Fatal(err, c.Beliefs())
	}

	ch, err := a.Update([]int{1}, []int{3})
	if err != nil || !slices.Equal(ch.Drop, []int{1, 10, 12, 13}) || !slices.Equal(ch.Add, []int{3, 11}) ||
		!slices.Equal(ch.Affected, []int{1, 3, 10, 11, 12, 13, 14, 15}) || !slices.Equal(ch.Preserved, []int{14}) {
		t.Fatalf("wrong local revision: %+v %v", ch, err)
	}
	requirePatch(t, ch.Out, 2, 2, []int{10}, []int{11})
	forwarded, err := b.Receive(1, ch.Out[0])
	if err != nil {
		t.Fatal(err)
	}
	requirePatch(t, forwarded.Out, 3, 2, []int{21}, []int{22})
	final, err := c.Receive(2, forwarded.Out[0])
	if err != nil || len(final.Out) != 0 || !slices.Equal(c.Beliefs(), []int{22}) {
		t.Fatal(err, final, c.Beliefs())
	}
}

func TestLastIndependentSupport(t *testing.T) {
	m := mustMind(t, 3, []Rule{{[]int{7}, 8}}, 7)
	if _, err := m.Share(4, []int{8}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{1, 2} {
		ch, err := m.Receive(id, Patch{To: 3, Version: 1, Add: []int{7}})
		if err != nil || len(ch.Out) != 0 {
			t.Fatal(ch, err)
		}
	}
	ch, err := m.Update([]int{7}, nil)
	if err != nil || len(ch.Out) != 0 || !slices.Equal(ch.Preserved, []int{7, 8}) {
		t.Fatal(ch, err)
	}
	drop := Patch{To: 3, Version: 2, Drop: []int{7}}
	ch, err = m.Receive(1, drop)
	if err != nil || len(ch.Out) != 0 || !slices.Equal(m.Beliefs(), []int{7, 8}) {
		t.Fatal(ch, err)
	}
	ch, err = m.Receive(2, drop)
	if err != nil || len(m.Beliefs()) != 0 {
		t.Fatal(ch, err)
	}
	requirePatch(t, ch.Out, 4, 2, []int{8}, nil)
	ch, err = m.Update(nil, nil)
	if err != nil || len(ch.Affected)+len(ch.Out) != 0 {
		t.Fatal(ch, err)
	}
	ch, err = m.Update(nil, []int{7})
	if err != nil {
		t.Fatal(err)
	}
	requirePatch(t, ch.Out, 4, 3, nil, []int{8})
}

func TestRejectedChangesAreAtomic(t *testing.T) {
	m := mustMind(t, 2, nil, 9)
	p := Patch{To: 2, Version: 1, Add: []int{1}}
	if _, err := m.Receive(1, p); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Share(3, []int{1, 2, 9}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Patch{
		p, {To: 2, Version: 3, Add: []int{2}}, {To: 1, Version: 2, Add: []int{2}},
		{To: 2, Version: 2}, {To: 2, Version: 2, Drop: []int{9}},
		{To: 2, Version: 2, Drop: []int{1}, Add: []int{0}},
		{To: 2, Version: 2, Add: []int{1}}, {To: 2, Version: 2, Add: []int{2, 2}},
	} {
		if _, err := m.Receive(1, bad); err == nil {
			t.Fatal("accepted patch", bad)
		}
	}
	for _, bad := range []Patch{
		{Drop: []int{1}}, {Add: []int{9}}, {Drop: []int{9}, Add: []int{4096}}, {Drop: []int{9}, Add: []int{9}},
	} {
		if _, err := m.Update(bad.Drop, bad.Add); err == nil {
			t.Fatal("accepted local update", bad)
		}
	}
	if !slices.Equal(m.Beliefs(), []int{1, 9}) || !slices.Equal(m.Local(), []int{9}) || !slices.Equal(m.From(1), []int{1}) {
		t.Fatal("mutated support", m.Beliefs(), m.Local(), m.From(1))
	}
	ch, err := m.Receive(1, Patch{To: 2, Version: 2, Drop: []int{1}, Add: []int{2}})
	if err != nil {
		t.Fatal(err)
	}
	requirePatch(t, ch.Out, 3, 2, []int{1}, []int{2})
}

func TestScopeAndPeerBounds(t *testing.T) {
	if _, err := New(0, nil, nil); err == nil {
		t.Fatal("accepted zero peer")
	}
	if _, err := New(2, nil, []int{1, 1}); err == nil {
		t.Fatal("accepted duplicate premise")
	}
	for _, rule := range []Rule{{nil, 2}, {[]int{1}, 4096}, {[]int{-1}, 2}} {
		if _, err := New(2, []Rule{rule}, nil); err == nil {
			t.Fatal("accepted malformed rule", rule)
		}
	}
	m := mustMind(t, 2, nil, 1)
	for _, id := range []int{1, 2, 4096} {
		if _, err := m.Share(id, []int{1}); err == nil {
			t.Fatal("invalid recipient", id)
		}
	}
	for _, id := range []int{0, 2, 3} {
		if _, err := m.Receive(id, Patch{To: 2, Version: 1, Add: []int{2}}); err == nil {
			t.Fatal("invalid sender", id)
		}
	}
	for _, scope := range [][]int{{2}, {1, 0}, {1, 1}} {
		if _, err := m.Share(3, scope); err == nil {
			t.Fatal("accepted empty or malformed disclosure", scope)
		}
	}
	if _, err := m.Share(3, []int{1}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Share(3, []int{1, 2}); err == nil {
		t.Fatal("replaced recipient scope")
	}
}
