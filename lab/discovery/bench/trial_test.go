package main

import (
	"testing"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/cogitamus/lab/discovery/sim"
	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

func TestReplay(t *testing.T) {
	trials := fixture()["trials"].([]trial)
	answers := replay()["trials"].([]answer)
	if len(trials) != 5 || len(trials) != len(answers) || trials[0].Bench != trials[1].Bench || trials[2] != trials[3] {
		t.Fatal("missing paired examples")
	}
	for i, x := range trials {
		b := x.Bench
		if !b.Valid() || answers[i].N != x.N {
			t.Fatal(i, "invalid inputs")
		}
		m := d.Train(d.Model{}, b.Calibration(x.N))
		tree := d.Design(x.Kit, m)
		calls := 0
		bits, v := run("learned", x.Kit, m, tree, func(a inv.Action) int {
			calls++
			return b.Sensor.Read(b.Masses, a)
		})
		if calls != 2 || bits != [5][2]int{{1, 0}, {1, 1}, {0, 1}, {0, 1}, {1, 1}}[i] || v.Pick != [5]int{3, 2, 3, 3, 3}[i] {
			t.Fatalf("trial %d: %d reads, %v, picked %d", i+1, calls, bits, v.Pick)
		}
		if (v.Pick == answers[i].Key) != (i == 1 || i == 2) {
			t.Fatal(i, "wrong scoring target")
		}
		same := load(b.Seed, x.Kit, answers[i].Key) == b
		if same != (answers[i].Channel == "working") {
			t.Fatal(i, "wrong measurement target")
		}
	}
}

func TestOracle(t *testing.T) {
	for i := range seeds {
		seed := firstSeed + i
		w := oracle(sim.Instrument(seed))
		for _, k := range kits(seed) {
			for j := range k.Tare {
				b := load(seed, k, j)
				for _, a := range d.Actions() {
					if (w.Score(b.Masses, a) > 0) != (b.Sensor.Read(b.Masses, a) == 1) {
						t.Fatal("privileged predictor disagrees")
					}
				}
			}
		}
	}
}

func TestDisconnectedAndDeferral(t *testing.T) {
	var x ledger
	x.trees = make(map[[3]inv.Action]bool)
	m := models(firstSeed)["learned"]
	for _, k := range kits(firstSeed) {
		x.measure(0, k, "disconnected", m)
	}
	if x.information != 0 || x.cases != kitsPerSeed*16 || 4*x.correct != x.cases || x.checks != 2*x.cases {
		t.Fatalf("decoy leak: %+v", x.counts)
	}
	var c counts
	c.add(inv.Verdict{Pick: -1}, 1, 1, budget)
	if c.correct != 1 || c.strictCorrect != 0 || c.deferred != 1 || c.unique != 0 {
		t.Fatal("incorrect fallback")
	}
}

func TestAveraging(t *testing.T) {
	if average(d.Model{-7, 8, 0}, d.Model{2, 3, -1}) != (d.Model{-2, 5, 0}) {
		t.Fatal("integer truncation")
	}
	m := models(firstSeed)
	if m["averaged"] != average(m["learned"], m["donor"]) || m["averaged"] == m["opposed"] || m["learned"] == m["donor"] {
		t.Fatal("misaligned checkpoints")
	}
}

func TestNovelty(t *testing.T) {
	x := sim.Bench{Sensor: sim.Instrument(firstSeed), Seed: firstSeed}.Calibration(1)[0]
	var audit novelty
	audit.start(firstSeed, d.Model{}, []d.Sample{x})
	if audit.probeCases != 0 {
		t.Fatal("missed exact duplicate")
	}
	m := [5]int{8, 9, 10, 13, 4}
	first, second := inv.Action{1, -1, 0, 0, 0}, inv.Action{0, 0, 1, -1, 0}
	tree := inv.Tree{First: first, Next: [2]inv.Action{{0, 0, -1, 1, 0}, second}}
	audit.seen = map[[5]int]bool{active(m, second): true}
	m[0]++
	audit.observe(m, tree, [2]int{1, 0}, true)
	if audit.keyCases != 0 || audit.checksSeen != 1 {
		t.Fatal("missed active duplicate on actual branch")
	}
	audit.observe(m, tree, [2]int{0, 0}, true)
	if audit.keyCases != 1 || audit.keyCorrect != 1 {
		t.Fatal("counted a hypothetical measurement")
	}
	audit.seen[active(m, first)] = true
	audit.observe(m, tree, [2]int{1, 0}, true)
	if audit.keyCases != 1 || audit.checksSeen != 3 {
		t.Fatal("failed to detect first or second repeat")
	}
}
