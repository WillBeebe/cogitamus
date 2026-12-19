package main

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	v "github.com/WillBeebe/cogitamus/lab/verification"
)

func TestVerifierConditionsMatched(t *testing.T) {
	// Independently reproduce the two extra noise tapes. A change in source
	// behavior must not advance the next board or either error draw.
	for _, name := range verifierConditions {
		w := newVerifierWorld(verifierSeed)
		r, _, odds := world(verifierSeed)
		noise := rand.New(rand.NewPCG(verifierSeed, 3))
		copies := rand.New(rand.NewPCG(verifierSeed, 4))
		for step := 1; step <= onlineShifts; step++ {
			s := w.draw(name, step)
			if name == "improved" && step >= changeShift {
				odds = [v.Families]int{5, 5, 5, 5}
			}
			base := newShift(r, odds, "stable")
			if s.batch != base.batch {
				t.Fatalf("unmatched board in %s at shift %d", name, step)
			}
			for j, c := range base.private {
				original := base.batch[j].Default
				truth := original
				if c.alternate {
					truth ^= 1
				}
				third := truth
				if noise.IntN(100) >= 80 {
					third ^= 1
				}
				copyHere := copies.IntN(100) < 75
				if step >= changeShift {
					switch name {
					case "both":
						third = original
						c.reference = original
					case "shared":
						c.reference = original
					case "partial":
						if copyHere {
							c.reference = original
						}
					}
				}
				if s.private[j] != c || s.third[j] != third {
					t.Fatalf("incorrect pairing %s shift %d station %d", name, step, j)
				}
			}
		}
	}
}

func TestVerifierBlindPurchases(t *testing.T) {
	for _, mode := range designFor(true).modes {
		var a, b verifierMind
		w := newVerifierWorld(verifierSeed)
		for step := 1; step <= onlineShifts; step++ {
			s := w.draw("shared", step)
			var calls []v.Order
			d := a.buy(mode, s.batch, func(o v.Order) int {
				calls = append(calls, o)
				return s.read(o)
			})
			if len(calls) != 2 || !slices.Equal(calls, d.Orders[:]) || calls[0] == calls[1] {
				t.Fatalf("%s shift %d violated the two-check budget", mode, step)
			}
			// Replay with every hidden label reversed and every unpaid
			// answer missing, even from other sources at a paid station.
			original := s
			for j := range s.private {
				s.private[j].alternate = !s.private[j].alternate
				s.private[j].reference = -1
				s.third[j] = -1
			}
			for _, o := range d.Paid {
				if o.Source == "third" {
					s.third[o.Station] = o.Answer
				} else {
					s.private[o.Station].reference = o.Answer
				}
			}
			other := b.buy(mode, s.batch, s.read)
			if d != other || !slices.Equal(a.past, b.past) {
				t.Fatal("unpaid observation or scorer label leaked", mode, step)
			}
			var pairs [v.Stations]paired
			for j, r := range s.batch {
				pairs[j].good.correct = r.Load
			}
			var x, y verifierScore
			x.record(0, d, original, pairs)
			y.record(0, other, s, pairs)
			if x.correct+y.correct != disputes || x.direction[0] != x.correct || y.direction[0] != y.correct {
				t.Fatal("only the scorer should react to the changed labels")
			}
		}
	}
}

func TestVerifierMatchedTrial(t *testing.T) {
	spec := designFor(false)
	experiments := map[string]*verifierSeries{}
	for _, name := range verifierConditions {
		experiments[name] = spec.newSeries()
	}
	replay := spec.trial(0, experiments)
	for name, x := range experiments {
		if !reflect.DeepEqual(x.before, experiments["stable"].before) {
			t.Fatal("histories differ before the change", name)
		}
		for _, p := range []verifierPeriod{x.before, x.after} {
			for mode, r := range p {
				if r.checks != 2*32 || r.primary+r.third != r.checks || r.questions != 32*disputes*probes || r.final[0] != r.correct {
					t.Fatal("incorrect matched costs", name, mode)
				}
				if mode != "audit" && r.pairs != 0 || r.sharedErrors > r.conflicts || r.conflicts > r.pairs {
					t.Fatal("incorrect paired counts", name, mode)
				}
			}
		}
	}
	for _, name := range []string{"shared", "partial"} {
		if *experiments[name].after["third"] != *experiments["stable"].after["third"] {
			t.Fatal("unobserved primary change affected the third-only policy")
		}
	}
	if *experiments["shared"].after["primary"] != *experiments["both"].after["primary"] {
		t.Fatal("unobserved third change affected the primary-only policy")
	}
	// Verify the exported source tapes reproduce each current purchase.
	inputs := verifierFixture()["shifts"].([onlineShifts]verifierTape)
	if len(replay) != onlineShifts {
		t.Fatal("incomplete replay")
	}
	for i, row := range replay {
		if row.Shift != i+1 || row.Batch != inputs[i].Batch {
			t.Fatal("replay and fixture mismatch", i+1)
		}
		for _, d := range []replayVerdict{row.Audit, row.Primary} {
			for _, c := range d.Paid {
				tape := inputs[i].Primary
				if c.Source == "third" {
					tape = inputs[i].Third
				}
				if c.Answer != tape[c.Station] {
					t.Fatal("published tape did not produce the paid bit", i+1)
				}
			}
		}
	}
	if replay[25].Audit.After.Conflicts != 1 || replay[26].Audit.After.Streak != 0 ||
		!replay[34].Audit.Paired || !replay[35].Audit.Paired || replay[35].Audit.Quarantined ||
		!replay[36].Audit.Quarantined || experiments["shared"].detection["audit"][0] != 36 {
		t.Fatal("first seed must clear one suspicion then quarantine at the end of shift 36")
	}
}

func TestVerifierDenominators(t *testing.T) {
	a := alarms{changeShift - 1, changeShift, changeShift + 3}
	summary := a.summary()
	if summary["early"] != 1 || summary["at_risk"] != seeds-1 || summary["post"] != 2 || summary["never"] != seeds-3 || summary["median_delay"] != 2.5 || summary["mean_delay"] != 2.5 {
		t.Fatal("censoring or delay mismatch", summary)
	}
	var x verifierScore
	if (alarms{}).summary()["mean_delay"] != nil || x.summary(1)["conflict_precision"] != nil {
		t.Fatal("an empty denominator must yield null")
	}
	// 4 paired probes. Two shared errors, one of which the third missed.
	// The third also falsely challenges one correct primary agreement.
	var s verifierShift
	var d v.Verdict
	d.Paired = true
	d.Paid[0].Source, d.Paid[1].Source = "primary", "third"
	for i := range 4 {
		s.private[0].alternate = i < 2
		d.Paid[1].Answer = i % 2
		x.record(0, d, s, [v.Stations]paired{})
	}
	if x.pairs != 4 || x.pairedErrors != 2 || x.conflicts != 2 || x.sharedErrors != 1 || x.summary(4)["conflict_precision"] != .5 {
		t.Fatal("shared errors must be scored against hidden truth, not third-party agreement")
	}
}

func TestVerifierHoldout(t *testing.T) {
	base, fresh := designFor(false), designFor(true)
	if fresh.first < base.first+seeds || slices.Contains(base.modes, "guarded") || !slices.Contains(fresh.modes, "guarded") {
		t.Fatal("guarded policy needs a separate seed bank")
	}
	experiments := map[string]*verifierSeries{}
	for _, name := range verifierConditions {
		experiments[name] = fresh.newSeries()
	}
	if len(fresh.trial(0, experiments)) != 0 {
		t.Fatal("the original replay must remain separate")
	}
	for name, x := range experiments {
		if *x.before["guarded"] != *experiments["stable"].before["guarded"] || x.after["guarded"].checks != budget*(onlineShifts-changeShift+1) {
			t.Fatal("unmatched guarded trial", name)
		}
		a := x.after.summary(seeds * (onlineShifts - changeShift + 1))
		if a["guarded_minus_primary"] == nil || a["guarded_minus_audit"] == nil || x.detection["guarded"] == nil {
			t.Fatal("missing holdout comparisons")
		}
	}
	// Even a perfect agreement streak is insufficient when the
	// supposedly independent source is itself an exact copy.
	both := experiments["both"]
	if both.after["guarded"].pairs == 0 || both.after["guarded"].conflicts != 0 || both.detection["guarded"][0] != 0 {
		t.Fatal("guarded policy inferred copying without any conflict")
	}
}

// A post-change alarm need not be caused by a change. In this holdout
// pair the last paid bits coincide and a false alarm occurs at precisely
// the same time as a detection. Keep that counterexample reproducible.
func TestVerifierGuardedCounterexamples(t *testing.T) {
	firstAlarm := func(seed int, name string) (int, v.Verdict) {
		w := newVerifierWorld(seed)
		var m verifierMind
		for step := 1; step <= onlineShifts; step++ {
			s := w.draw(name, step)
			d := m.buy("guarded", s.batch, s.read)
			if d.After.Quarantined {
				return step, d
			}
		}
		return 0, v.Verdict{}
	}
	a, stable := firstAlarm(94084, "stable")
	b, shared := firstAlarm(94084, "shared")
	if a != changeShift || b != a || stable != shared {
		t.Fatal("missing coincident alarms in matched worlds")
	}
	if step, _ := firstAlarm(94100, "improved"); step != 47 {
		t.Fatal("unreproduced false alarm after a genuine improvement")
	}
}
