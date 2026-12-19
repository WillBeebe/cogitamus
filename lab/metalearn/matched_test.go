package main

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	m "github.com/WillBeebe/cogitamus/base/metalearn"
)

func TestMatchedUniformStart(t *testing.T) {
	for _, panel := range conditions {
		cases := newSchool(panel, 0).assessment(panel.ID == "reversal")
		before := cases
		start := matchedAssessment(m.Uniform(), &cases)
		if before != cases {
			t.Fatal("matched scoring mutated the common assessment")
		}
		for _, pair := range []lossPair{start.one, start.same, start.random, start.misdirected} {
			if pair.atlas != pair.comparator {
				t.Fatal("blank readers differ on identical probes", pair)
			}
		}
	}
}

func TestMatchedProbeIsolation(t *testing.T) {
	// Context 0 favors input 1. The next context favors input 2. The
	// supplied random probe is input 0. Perturb one possible bit at a time.
	l := m.Lesson{{0, 1, 0}, {0, 0, 1}, {1, 0, 0}}
	var cases exam
	for i := range cases {
		cases[i].reference = 1
		for j := range cases[i].inputs {
			cases[i].inputs[j] = [3]float64{.9, .3, -.9}
			cases[i].outcomes[j] = 1
		}
	}
	before := matchedAssessment(l, &cases)
	for probe := range 3 {
		flip := cases
		for i := range flip {
			flip[i].replies[probe] = 1
		}
		after := matchedAssessment(l, &flip)
		if after.one != before.one ||
			(after.random.atlas != before.random.atlas) != (probe == 0) ||
			(after.random.comparator != before.random.comparator) != (probe == 0) ||
			(after.same.atlas != before.same.atlas) != (probe == 1) ||
			(after.same.comparator != before.same.comparator) != (probe == 1) ||
			(after.misdirected.atlas != before.misdirected.atlas) != (probe == 1) ||
			(after.misdirected.comparator != before.misdirected.comparator) != (probe == 2) {
			t.Fatalf("affected the wrong comparison by changing probe %d", probe)
		}
	}
	// Using the rotated probe must leave the inference row untouched.
	for i := range cases {
		cases[i].randomProbe = 2
	}
	if before.misdirected.comparator != assess(l, random, &cases).two {
		t.Fatal("rotated probe changed the inference context")
	}
}

func TestMatchedArtifacts(t *testing.T) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetIndent("", "  ")
	if err := matchedStudy(enc); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("matched.json")
	if err != nil || !bytes.Equal(raw, out.Bytes()) {
		t.Fatal("supplement differs from replay", err)
	}
	var supplement struct{ Panels []matchedPanel }
	var primary struct{ Panels []result }
	main, err := os.ReadFile("results.json")
	if err != nil || json.Unmarshal(raw, &supplement) != nil || json.Unmarshal(main, &primary) != nil ||
		len(supplement.Panels) != 5 || len(primary.Panels) != 5 {
		t.Fatal("expected both reports and all five panels", err)
	}
	for i, s := range supplement.Panels {
		r := primary.Panels[i]
		if r.ID != s.ID || s.One.Atlas != r.Rows[atlas].One[8] || s.One.Comparator != r.Rows[uniform].One[8] ||
			s.Same.Atlas != r.Rows[atlas].Brier[8] || s.Misdirected.Atlas != s.Same.Atlas ||
			s.Random.Atlas != r.Rows[random].Brier[8] {
			t.Fatalf("%s: changed a shared primary endpoint", s.ID)
		}
	}
}
