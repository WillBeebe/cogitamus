package learn

import (
	"reflect"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/graph"
	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
)

func note(amp int) sound.Event {
	return sound.Event{Blocks: 9, Tones: []sound.Tone{{Freq: 3711, Amp: amp, Decay: 6, Phase: 8}}}
}

func roundTrip(t *testing.T, input []sound.Event) ([]graph.Node, []sound.Event, []int) {
	t.Helper()
	nodes, err := Build(input)
	if err != nil {
		t.Fatal(err)
	}
	out, ids, err := graph.Expand(nodes)
	if err != nil || len(out) != len(input) {
		t.Fatalf("expanded %d events, err %v", len(out), err)
	}
	return nodes, out, ids
}

func TestNearestImmutablePrototype(t *testing.T) {
	// 110 falls within 1% normalized error of 100. A later observation at
	// 115 must form its own prototype, even though it is close to 110.
	// 109 is near both stored levels and must choose the closer 115.
	longer := note(100)
	longer.Blocks++
	_, got, ids := roundTrip(t, []sound.Event{note(100), note(110), note(115), note(109), longer})
	want := []sound.Event{note(100), note(100), note(115), note(115), longer}
	if !reflect.DeepEqual(got, want) || ids[0] != ids[1] || ids[2] != ids[3] || ids[0] == ids[4] {
		t.Fatalf("got %v, IDs %v", got, ids)
	}
	// A new call cannot draw from the preceding dictionary.
	nodes, got, _ := roundTrip(t, []sound.Event{note(110)})
	if len(nodes) != 2 || !reflect.DeepEqual(got[0], note(110)) {
		t.Fatalf("unexpected initial dictionary %v", nodes)
	}
}

func TestExactVoiceSharingAndSilence(t *testing.T) {
	a := sound.Tone{Freq: 1271, Amp: 76}
	b := sound.Tone{Freq: 2902, Amp: 93}
	c := sound.Tone{Freq: 9188, Amp: 83}
	input := []sound.Event{
		{Blocks: 4, Tones: []sound.Tone{a, b}},
		{Blocks: 8},
		{Blocks: 17, Tones: []sound.Tone{a, b, c}},
		{Blocks: 8},
	}
	nodes, got, ids := roundTrip(t, input)
	counts := make(map[graph.Kind]int)
	for _, n := range nodes {
		counts[n.Kind]++
	}
	if !reflect.DeepEqual(got, input) || ids[1] != ids[3] || counts[graph.Atom] != 3 || counts[graph.Mix] != 2 || counts[graph.Event] != 3 {
		t.Fatalf("nodes %v, IDs %v", nodes, ids)
	}
}

func TestPhraseInductionAndReorderedControl(t *testing.T) {
	a, b, c := note(57), note(124), note(181)
	b.Blocks, c.Blocks = 3, 13
	for _, test := range []struct {
		name  string
		input []sound.Event
		joins int
	}{
		{"repeat", []sound.Event{a, b, c, a, b, c}, 3},
		{"no repeated pair", []sound.Event{a, c, b, a, b, c}, 5},
	} {
		t.Run(test.name, func(t *testing.T) {
			nodes, got, _ := roundTrip(t, test.input)
			joins := 0
			for _, n := range nodes {
				if n.Kind == graph.Join {
					joins++
				}
			}
			if !reflect.DeepEqual(got, test.input) || joins != test.joins {
				t.Fatalf("got %v, joins %d", got, joins)
			}
			root := nodes[len(nodes)-1]
			if test.joins == 3 && root.A != root.B {
				t.Fatalf("root should reuse the whole phrase: %v", root)
			}
			again, err := Build(test.input)
			if err != nil || !slices.Equal(again, nodes) {
				t.Fatalf("induction changed on replay, err %v", err)
			}
		})
	}
}

func TestFrequentPairSelection(t *testing.T) {
	for _, test := range []struct {
		sequence []int
		want     graph.Node
	}{
		{[]int{1, 1, 1}, graph.Node{}}, // overlapping occurrences only
		{[]int{1, 1, 1, 1}, pair(1, 1)},
		{[]int{1, 2, 3, 4, 3, 4, 1, 2}, pair(1, 2)}, // earlier first occurrence wins a tie
		{[]int{1, 2, 1, 2, 3, 4, 3, 4, 3, 4}, pair(3, 4)},
	} {
		got, ok := frequent(test.sequence)
		if got != test.want || ok != (test.want.Kind == graph.Join) {
			t.Errorf("frequent(%v) = %v, %t", test.sequence, got, ok)
		}
	}
}

func TestInvalidEvents(t *testing.T) {
	for i, input := range [][]sound.Event{
		nil, make([]sound.Event, graph.MaxBlocks+1), {{Blocks: 0}}, {{Blocks: -1}},
		{{Blocks: 1}, {Blocks: graph.MaxBlocks}}, {{Blocks: 1, Tones: make([]sound.Tone, 7)}},
		{note(256)}, {note(0)},
	} {
		if nodes, err := Build(input); err == nil || nodes != nil {
			t.Errorf("accepted invalid input %d", i)
		}
	}
}

func TestNodeBudget(t *testing.T) {
	// Distinct six-tone events consume 12 nodes each before phrase joining.
	input := make([]sound.Event, 342)
	for i := range input {
		input[i].Blocks = 1
		for j := range 6 {
			input[i].Tones = append(input[i].Tones, sound.Tone{
				Freq: 700 + (i/16)*100 + 3000*j, Amp: 21, Phase: 4 * (i % 16),
			})
		}
	}
	nodes, err := Build(input[:315])
	if err != nil || len(nodes) != 315*12+314 {
		t.Fatalf("got %d nodes, err %v", len(nodes), err)
	}
	for _, n := range []int{316, 342} {
		if nodes, err := Build(input[:n]); err == nil || nodes != nil {
			t.Errorf("accepted oversized graph from %d events", n)
		}
	}
}
