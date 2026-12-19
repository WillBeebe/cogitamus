package verification

import (
	"math"
	"slices"
	"testing"
)

func panel() Batch {
	var b Batch
	for j := range b {
		b[j] = Station{Family: j % Families, Load: j + 1}
	}
	return b
}

func stepAudit(t *testing.T, past *[][2]Check, mode string, a, b int) Verdict {
	t.Helper()
	before := slices.Clone(*past)
	p, err := Schedule(*past, panel(), mode)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Resolve(*past, panel(), mode, [2]int{a, b})
	if err != nil || p != d.SchedulePlan || p.Orders[0] == p.Orders[1] || !slices.Equal(before, *past) {
		t.Fatalf("purchases or history changed: %v %+v", err, d)
	}
	*past = append(*past, d.Paid)
	return d
}

func TestSeekThirdAndSwitch(t *testing.T) {
	var h [][2]Check
	// First disagreement favors family 3. Five subsequent matches
	// are withheld while the probe asks where agreement is least likely.
	stepAudit(t, &h, "audit", 1, 0)
	stepAudit(t, &h, "audit", 0, 0)
	ready := stepAudit(t, &h, "audit", 0, 0)
	if ready.Paired || ready.After.Streak != 5 {
		t.Fatal(ready)
	}
	a := stepAudit(t, &h, "audit", 0, 1)
	if !a.Paired || a.Orders != [2]Order{{7, primary}, {7, third}} || a.After.Quarantined || a.After.Conflicts != 1 ||
		a.Prior[7] != 17./24 || !a.Alternate[7] || math.Abs(a.Posterior[7]-68./75) > 1e-12 {
		t.Fatal(a)
	}
	stepAudit(t, &h, "audit", 0, 0)
	b := stepAudit(t, &h, "audit", 0, 1)
	if b.Quarantined || !b.After.Quarantined {
		t.Fatal(b)
	}
	c := stepAudit(t, &h, "audit", 1, 0)
	if !c.Quarantined || c.Paired || c.Orders != [2]Order{{7, third}, {6, third}} || c.Prior[6] != .5 {
		t.Fatal(c)
	}
}

func TestDissentAndExpiringEvidence(t *testing.T) {
	var h [][2]Check
	for range 3 {
		stepAudit(t, &h, "audit", 0, 0)
	}
	for _, y := range []int{1, 0, 0, 1} {
		if stepAudit(t, &h, "audit", 0, y).After.Quarantined {
			t.Fatal("counted an expired conflict")
		}
	}
	if d := stepAudit(t, &h, "audit", 1, 0); d.After != (Signal{}) {
		t.Fatal(d)
	}
	if d := stepAudit(t, &h, "audit", 0, 0); d.Paired || d.Streak != 0 {
		t.Fatal(d)
	}
}

func TestGuardedEvidenceAndRestart(t *testing.T) {
	var h [][2]Check
	for range 3 {
		stepAudit(t, &h, "guarded", 0, 0)
	}
	for range 2 {
		if stepAudit(t, &h, "guarded", 0, 1).After.Quarantined {
			t.Fatal("two conflicts are insufficient")
		}
	}
	stepAudit(t, &h, "guarded", 1, 1)
	for range 3 {
		stepAudit(t, &h, "guarded", 0, 0)
	}
	// (75/18)^3 > 40 but < 120, the second test's threshold.
	for range 3 {
		if stepAudit(t, &h, "guarded", 0, 1).After.Quarantined {
			t.Fatal("reused the first test's risk allowance")
		}
	}
	if !stepAudit(t, &h, "guarded", 0, 1).After.Quarantined {
		t.Fatal("failed to switch")
	}
}

func TestIdenticalAnswersCannotRevealSharedTruth(t *testing.T) {
	for _, mode := range []string{"audit", "guarded"} {
		var h [][2]Check
		// These observations arise both when the default is always
		// right and when both channels copy a faulty default.
		for i := range 64 {
			d := stepAudit(t, &h, mode, 0, 0)
			if d.Paired != (i >= 3) || d.After.Quarantined || d.Alternate != [Stations]bool{} {
				t.Fatal("invented evidence when every bit matched", i, d)
			}
		}
	}
}

func TestAuditRejectsInvalidEvidence(t *testing.T) {
	b := panel()
	if _, err := Schedule(nil, b, "unknown"); err == nil {
		t.Fatal("unknown policy")
	}
	if _, err := Resolve(nil, b, "audit", [2]int{0, 2}); err == nil {
		t.Fatal("invalid bit")
	}
	var h [][2]Check
	for range 4 {
		stepAudit(t, &h, "audit", 0, 0)
	}
	for _, change := range []func([][2]Check){
		func(p [][2]Check) { p[0][0].Station = p[0][1].Station },
		func(p [][2]Check) { p[0][1].Source = third },
		func(p [][2]Check) { p[3][1].Default = 1 },
		func(p [][2]Check) { p[3][1].Family = Families },
		func(p [][2]Check) { p[3][0].Station = -1 },
		func(p [][2]Check) { p[3][0].Answer = -1 },
	} {
		bad := slices.Clone(h)
		change(bad)
		if _, err := Schedule(bad, b, "audit"); err == nil {
			t.Fatal("accepted malformed purchase")
		}
	}
	b[0].Load = 0
	if _, err := Schedule(h, b, "audit"); err == nil {
		t.Fatal("invalid batch")
	}
}
