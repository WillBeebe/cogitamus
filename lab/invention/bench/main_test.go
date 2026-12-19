package main

import (
	"math/rand/v2"
	"testing"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

func TestPhysicalReading(t *testing.T) {
	b := bench{Masses: [4]int{10, 12, 16, 20}, Weight: 1, Bias: 2, Flip: [2]int{0, 1}}
	ab := inv.Action{1, -1, 0, 0, 0}
	if b.weigh(ab, 0) != 0 || b.weigh(ab, 1) != 1 {
		t.Fatal("a tie reports right before the slot flip")
	}
	ab[4] = 1
	if b.weigh(ab, 0) != 1 || b.weigh(ab, 1) != 0 {
		t.Fatal("the loose weight changed neither reading")
	}
}

func TestPurchasesFollowActualReading(t *testing.T) {
	k := kits(firstSeed)[6]
	for _, mode := range modes {
		p := plan(k, mode)
		for first := 0; first < 2; first++ {
			var calls []inv.Action
			p.observe(func(a inv.Action) int {
				calls = append(calls, a)
				return first
			})
			if len(calls) != budget || calls[0] != p.tree.First || calls[1] != p.tree.Next[first] {
				t.Fatal("unexpected purchases", mode, first, calls)
			}
		}
	}
}

// Check the planner's stated score against the independent physical bench
// and its actual picks in every hidden world of the first eight kits.
func TestWorkingWorlds(t *testing.T) {
	for i, k := range kits(firstSeed) {
		for _, mode := range modes {
			p := plan(k, mode)
			var x score
			var table paths
			for key := range k.Tare {
				for _, bias := range biases {
					r := p.run(load(k, key, bias), false)
					x.add(r, key, k.Claim)
					table.add(key, r.bits, 1)
				}
			}
			if x.cases != 12 || x.wrong != 9 || x.uniqueFalse != 0 || x.deferred != 0 {
				t.Fatal("working mass fell outside predicted worlds", i, mode, x)
			}
			if mode == "repeat" {
				if x.correct != 3 || x.wrongCorrect != 0 || x.reads != 0 || table.information() != 0 {
					t.Fatal("repeating copies should identify no key", x)
				}
				continue
			}
			if x.reads != 24 || x.correct != p.tree.Score || (x.correct == 12) != (table.information() == 2) {
				t.Fatal("predictions disagree with measurements", i, mode, x, p.tree)
			}
		}
	}
}

func TestSelectiveExamples(t *testing.T) {
	f := fixture()["trials"].([]trial)
	labels := replay()["trials"].([]answer)
	if len(f) != 5 || len(labels) != 5 || f[0].Bench != f[1].Bench || f[1].Kit != f[2].Kit ||
		f[2] != f[3] || labels[2].Key == labels[3].Key || labels[3].Channel != "disconnected" {
		t.Fatal("unmatched fixture")
	}
	if plan(f[1].Kit, "static").tree.Score != 10 || plan(f[1].Kit, "adaptive").tree.Score != 12 {
		t.Fatal("seventh kit should distinguish branching from the best fixed pair")
	}
	want := []result{
		{[2]int{0, 1}, 0, 4, 2},
		{[2]int{0, 1}, 3, 1, 2},
		{[2]int{1, 0}, 0, 1, 2},
		{[2]int{1, 0}, 0, 1, 2},
		{[2]int{1, 0}, 3, 3, 2},
	}
	for i, x := range f {
		if labels[i].Channel == "working" && load(x.Kit, labels[i].Key, x.Bench.Bias) != x.Bench {
			t.Fatal("wrong physical masses", i)
		}
		if got := plan(x.Kit, x.Mode).run(x.Bench, false); got != want[i] {
			t.Fatal("fixture changed", i, got, want[i])
		}
	}
}

func TestNoisyInformationUsesActualBranch(t *testing.T) {
	k := kits(firstSeed)[6]
	p := plan(k, "adaptive")
	var x paths
	x.noisy(0, p, load(k, 0, 2))
	// Normally left then right. A flipped first reading instead selects
	// a different second placement, whose unflipped response is left.
	if x[0] != [4]int{100, 900, 8100, 900} {
		t.Fatal(x)
	}
}

func TestIndependentControls(t *testing.T) {
	study := map[string]scenario{}
	designs := map[string]*plans{}
	for _, c := range channels {
		study[c] = scenario{}
		for _, mode := range modes {
			study[c][mode] = new(ledger)
			designs[mode] = new(plans)
		}
	}
	evaluate(0, kits(firstSeed)[6], rand.New(rand.NewPCG(firstSeed, 2)), designs, study)
	for _, mode := range modes {
		for _, c := range channels {
			x := study[c][mode]
			n := 12
			if c == "disconnected" {
				n *= 4
			}
			if x.cases != n || x.wrong*4 != 3*n || x.perSeed[0] != x.score {
				t.Fatal("wrong denominators", mode, c, x.score)
			}
			if c == "disconnected" || c == "stuck" {
				if x.info != 0 || x.correct*4 != n || x.uniqueFalse*4 != 3*x.unique {
					t.Fatal("null channel leaked key information", mode, c, x.score, x.info)
				}
			}
		}
	}
}

func TestScoringAndIntervals(t *testing.T) {
	var a, b ledger
	for seed := range seeds {
		for key := 0; key < 4; key++ {
			a.record(seed, result{pick: key, supported: 1}, key, 0)
			b.record(seed, result{pick: -1}, key, 0)
		}
	}
	if b.deferred != 4*seeds || b.correct != seeds || b.wrongCorrect != 0 || b.rates()["accuracy_if_claim_90"] != .9 {
		t.Fatal("deferral must retain the claim", b.score)
	}
	d := a.minus(&b)["accuracy"].(map[string]float64)
	if d["mean"] != .75 || d["lower_95"] != .75 || d["upper_95"] != .75 {
		t.Fatal("constant paired gain should have zero width", d)
	}
}
