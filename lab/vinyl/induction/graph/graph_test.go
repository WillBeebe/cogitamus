package graph

import (
	"reflect"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/lab/vinyl/induction/sound"
)

func TestWireAndPlayback(t *testing.T) {
	a := sound.Tone{Freq: 24000, Amp: 255, Decay: 127, Phase: 63}
	b := sound.Tone{Freq: 1, Amp: 1}
	nodes := []Node{
		{Kind: Atom, Tone: a}, {Kind: Atom, Tone: b},
		{Kind: Mix, A: 2, B: 1}, {Kind: Event, A: 17, B: 3},
		{Kind: Event, A: 2}, {Kind: Join, A: 4, B: 5}, {Kind: Join, A: 6, B: 4},
	}
	wantWords := []uint64{
		1<<36 | 24000<<21 | 255<<13 | 127<<6 | 63,
		1<<36 | 1<<21 | 1<<13,
		2<<36 | 2<<16 | 1, 3<<36 | 17<<16 | 3,
		3<<36 | 2<<16, 4<<36 | 4<<16 | 5, 4<<36 | 6<<16 | 4,
	}
	words, err := Encode(nodes)
	if err != nil || !slices.Equal(words, wantWords) {
		t.Fatalf("wire %x, err %v", words, err)
	}
	decoded, err := Decode(words)
	if err != nil || !slices.Equal(decoded, nodes) {
		t.Fatalf("decoded %v, err %v", decoded, err)
	}
	events, ids, err := Expand(decoded)
	chord := sound.Event{Blocks: 17, Tones: []sound.Tone{b, a}}
	wantEvents := []sound.Event{chord, {Blocks: 2}, chord}
	if err != nil || !reflect.DeepEqual(events, wantEvents) || !slices.Equal(ids, []int{4, 5, 4}) {
		t.Fatalf("events %v, ids %v, err %v", events, ids, err)
	}
	events[0].Tones[0].Freq++
	if events[2].Tones[0] != b {
		t.Error("repeated occurrences share mutable tones")
	}
}

func TestRejectMalformedNodes(t *testing.T) {
	tone := sound.Tone{Freq: 1, Amp: 1}
	atom := Node{Kind: Atom, Tone: tone}
	event := Node{Kind: Event, A: 1}
	for name, nodes := range map[string][]Node{
		"empty":            nil,
		"too many":         make([]Node, MaxNodes+1),
		"bare voice":       {atom},
		"orphan":           {atom, event},
		"missing kind":     {{}},
		"zero duration":    {{Kind: Event}},
		"long event":       {{Kind: Event, A: MaxBlocks + 1}},
		"long join":        {{Kind: Event, A: MaxBlocks}, {Kind: Join, A: 1, B: 1}},
		"negative ref":     {{Kind: Event, A: 1, B: -1}},
		"self":             {{Kind: Event, A: 1, B: 1}},
		"forward":          {{Kind: Join, A: 2, B: 2}, event},
		"invalid atom":     {{Kind: Atom}, {Kind: Event, A: 1, B: 1}},
		"extra field":      {{Kind: Atom, A: 1, Tone: tone}, {Kind: Event, A: 1, B: 1}},
		"extra tone":       {{Kind: Event, A: 1, Tone: tone}},
		"silent mix child": {atom, {Kind: Mix, A: 1}, {Kind: Event, A: 1, B: 2}},
		"mixed event":      {event, {Kind: Mix, A: 1, B: 1}, {Kind: Event, A: 1, B: 2}},
		"joined atom":      {atom, event, {Kind: Join, A: 1, B: 2}},
		"nested event":     {event, {Kind: Event, A: 1, B: 1}},
		"excess voices": {atom, {Kind: Mix, A: 1, B: 1}, {Kind: Mix, A: 2, B: 2},
			{Kind: Mix, A: 3, B: 3}, {Kind: Event, A: 1, B: 4}},
	} {
		t.Run(name, func(t *testing.T) {
			if words, err := Encode(nodes); err == nil || words != nil {
				t.Error("Encode accepted malformed graph")
			}
			if events, ids, err := Expand(nodes); err == nil || events != nil || ids != nil {
				t.Error("Expand accepted malformed graph")
			}
		})
	}
}

func TestRejectMalformedWire(t *testing.T) {
	const silence = 3<<36 | 1<<16
	for i, words := range [][]uint64{
		nil, make([]uint64, MaxNodes+1), {silence | 1<<40}, {silence | 1<<63},
		{silence | 1<<32}, {silence | 1<<35}, {silence | 1}, {silence, silence},
		{7<<36 | 1<<16}, {1<<36 | 32767<<21 | 1<<13, silence | 1},
	} {
		if nodes, err := Decode(words); err == nil || nodes != nil {
			t.Errorf("accepted invalid wire case %d", i)
		}
	}
}

func TestMaximumGraph(t *testing.T) {
	// A deep chain which reaches both the node and playback limits.
	nodes := []Node{{Kind: Atom, Tone: sound.Tone{Freq: 10, Amp: 5}},
		{Kind: Event, A: MaxBlocks - 2047, B: 1}}
	for len(nodes) < MaxNodes {
		nodes = append(nodes, Node{Kind: Event, A: 1, B: 1})
		nodes = append(nodes, Node{Kind: Join, A: len(nodes) - 1, B: len(nodes)})
	}
	words, err := Encode(nodes)
	if err != nil {
		t.Fatal(err)
	}
	back, err := Decode(words)
	if err != nil {
		t.Fatal(err)
	}
	events, _, err := Expand(back)
	if err != nil || len(events) != 2048 {
		t.Fatalf("maximum graph expanded to %d events, err %v", len(events), err)
	}
}
