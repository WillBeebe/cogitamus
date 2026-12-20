package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/memoria"
	lab "github.com/WillBeebe/cogitamus/lab/compiler"
)

func fixture(t *testing.T) table {
	t.Helper()
	data, err := os.ReadFile("../testdata/teacher.json")
	if err != nil {
		t.Fatal(err)
	}
	observations, err := readTable(data)
	if err != nil {
		t.Fatal(err)
	}
	return observations
}

func TestReplay(t *testing.T) {
	all := fixture(t)
	train, events := practice(all)
	if len(train) != 144 {
		t.Fatal(len(train))
	}
	counts, err := memoria.Events(events)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := memoria.PinEvents(room, "", counts)
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := memoria.ReadEvents("../memoria", room, pin); err != nil || saved != counts {
		t.Fatalf("training room %s: %v", pin, err)
	}

	runs := trainRuns(all, train)
	for _, r := range runs {
		for a := 1; a <= 6; a++ {
			for b := 1; b <= 6; b++ {
				if r.Model.RightFirst(a, b) != (a < b) {
					t.Fatalf("seed %d levels %d %d", r.Seed, a, b)
				}
			}
		}
		for _, p := range r.Proposals {
			if len(p.Readings) > 3 {
				t.Fatal("exceeded question budget")
			}
		}
	}
	got := study(all, len(train), pin, runs)
	raw, err := os.ReadFile("../results.json")
	if err != nil {
		t.Fatal(err)
	}
	var want report
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("replay diverged from saved study")
	}
	if got.Fixed != (score{Correct: 4, Questions: 11, CorrectPairs: 101, Unasked: 101}) || got.Inverted.Correct != 0 {
		t.Fatalf("unexpected controls: fixed=%+v inverted=%+v", got.Fixed, got.Inverted)
	}
	for _, r := range got.Runs {
		if r.Results != got.Fixed {
			t.Fatal(r.Results)
		}
	}
}

func TestTrainingAndQuestionIsolation(t *testing.T) {
	all := fixture(t)
	altered := maps.Clone(all)
	for k, bit := range all {
		if known[k.left] == 0 || known[k.right] == 0 {
			altered[k] = !bit
		}
	}
	train, events := practice(all)
	others, control := practice(altered)
	if !slices.Equal(train, others) || !slices.Equal(events, control) {
		t.Fatal("held-out bits entered training")
	}
	// Flip every unasked test answer. The grade must change, but neither
	// the predictions nor the order and number of questions may change.
	model := lab.Fit(train, seeds[0])
	before := propose(all, model.RightFirst, true, false)
	for name, p := range before {
		for _, r := range p.Readings {
			k := pair{r.Anchor, name}
			if r.UnknownFirst {
				k = pair{name, r.Anchor}
			}
			altered[k] = all[k]
		}
	}
	after := propose(altered, model.RightFirst, true, false)
	if !reflect.DeepEqual(before, after) || grade(altered, after).CorrectPairs != 0 {
		t.Fatal("unasked bits influenced search or were not graded")
	}
}

func TestBudgetAndConsensus(t *testing.T) {
	fail := func(lab.Question) bool { t.Fatal("unexpected question"); return false }
	if p := lab.Infer(fixed, anchors(), 0, true, fail); p.Level != 0 {
		t.Fatal(p)
	}
	if p := lab.Infer(lab.Model{}.RightFirst, anchors(), 3, true, fail); p.Level != 0 {
		t.Fatal(p)
	}
	data := fixture(t)
	train, _ := practice(data)
	runs := trainRuns(data, train)
	mask := []byte("\"prefer\" -> ?\n\"-\" -> ?\n\"contains\" -> ?\n\"percent_of\" -> ?\n")
	original := bytes.Clone(mask)
	got, err := recoverRows(mask, runs)
	if err != nil || string(got) != "\"prefer\" -> 3\n\"-\" -> 5\n\"contains\" -> 4\n\"percent_of\" -> 6\n" {
		t.Fatalf("recovery: %q %v", got, err)
	}
	for _, bad := range [][]byte{bytes.ReplaceAll(mask, []byte("prefer"), []byte("mod")), bytes.ReplaceAll(mask, []byte("prefer"), []byte("contains")), append(bytes.Clone(mask), '?')} {
		if _, err := recoverRows(bad, runs); err == nil {
			t.Fatal("accepted invalid holes")
		}
	}
	runs[2].Proposals["percent_of"] = lab.Proposal{Level: 4}
	if _, err := recoverRows(mask, runs); err == nil || !bytes.Equal(mask, original) {
		t.Fatal("partial replacement or disagreement accepted")
	}
}
